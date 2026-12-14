package pdf

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
)

type imagePixelKind int

const (
	imageKindJPEGRGB imagePixelKind = iota
	imageKindJPEGGray
	imageKindRGB
)

type decodedImage struct {
	width  int
	height int
	kind   imagePixelKind
	data   []byte // raw JPEG bytes or 24-bit RGB bytes
	alpha  []byte // optional 8-bit alpha mask for SMask (nil when opaque)
}

var (
	pngSignature  = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	jpegSignature = []byte{0xFF, 0xD8, 0xFF}
)

// decodeRasterImage decodes PNG or JPEG bytes while charging native + conversion
// memory against budget BEFORE allocating pixel buffers.
func decodeRasterImage(raw []byte, budget *resourceBudget) (decodedImage, error) {
	if err := budget.checkAssetSize(len(raw)); err != nil {
		return decodedImage{}, err
	}

	isPNG := bytes.HasPrefix(raw, pngSignature)
	isJPEG := bytes.HasPrefix(raw, jpegSignature)
	if !isPNG && !isJPEG {
		return decodedImage{}, newError(ErrRender, "unsupported or unrecognized image format; only PNG and JPEG are supported")
	}

	var cfg image.Config
	var err error
	if isPNG {
		cfg, err = png.DecodeConfig(bytes.NewReader(raw))
	} else {
		cfg, err = jpeg.DecodeConfig(bytes.NewReader(raw))
	}
	if err != nil {
		return decodedImage{}, newError(ErrRender, fmt.Sprintf("invalid image header: %v", err))
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return decodedImage{}, newError(ErrRender, "image has zero width or height")
	}

	// Account for native decoder output plus RGBA conversion and split RGB/alpha buffers.
	nativeBpp := nativeBytesPerPixel(cfg.ColorModel)
	if err := budget.chargeDecodedImage(cfg.Width, cfg.Height, nativeBpp+8); err != nil {
		return decodedImage{}, err
	}

	var img image.Image
	if isPNG {
		img, err = png.Decode(bytes.NewReader(raw))
	} else {
		img, err = jpeg.Decode(bytes.NewReader(raw))
	}
	if err != nil {
		return decodedImage{}, newError(ErrRender, fmt.Sprintf("failed to decode image: %v", err))
	}

	if isJPEG {
		switch cfg.ColorModel {
		case color.GrayModel:
			if err := budget.chargeRetainedAsset(len(raw)); err != nil {
				return decodedImage{}, err
			}
			cp := make([]byte, len(raw))
			copy(cp, raw)
			return decodedImage{width: cfg.Width, height: cfg.Height, kind: imageKindJPEGGray, data: cp}, nil
		case color.YCbCrModel:
			if err := budget.chargeRetainedAsset(len(raw)); err != nil {
				return decodedImage{}, err
			}
			cp := make([]byte, len(raw))
			copy(cp, raw)
			return decodedImage{width: cfg.Width, height: cfg.Height, kind: imageKindJPEGRGB, data: cp}, nil
		}
	}

	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	rgb := make([]byte, w*h*3)
	var alpha []byte
	hasAlpha := false

	// Check if image could have transparency.
	mayHaveAlpha := false
	switch cfg.ColorModel {
	case color.NRGBAModel, color.NRGBA64Model, color.RGBAModel, color.RGBA64Model:
		mayHaveAlpha = true
	default:
		if _, ok := cfg.ColorModel.(color.Palette); ok {
			mayHaveAlpha = true
		}
	}
	if mayHaveAlpha {
		alpha = make([]byte, w*h)
	}

	rgbOff := 0
	alphaOff := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			rgb[rgbOff] = c.R
			rgb[rgbOff+1] = c.G
			rgb[rgbOff+2] = c.B
			rgbOff += 3
			if mayHaveAlpha {
				alpha[alphaOff] = c.A
				if c.A != 255 {
					hasAlpha = true
				}
				alphaOff++
			}
		}
	}
	if !hasAlpha {
		alpha = nil
	}

	return decodedImage{
		width:  w,
		height: h,
		kind:   imageKindRGB,
		data:   rgb,
		alpha:  alpha,
	}, nil
}

func nativeBytesPerPixel(cm color.Model) int {
	switch cm {
	case color.RGBA64Model, color.NRGBA64Model:
		return 8
	case color.RGBAModel, color.NRGBAModel, color.CMYKModel:
		return 4
	case color.YCbCrModel:
		return 3
	case color.Gray16Model:
		return 2
	case color.GrayModel:
		return 1
	default:
		return 4
	}
}
