package pdf

import (
	"fmt"
	"math"
	"strings"
)

// Orientation represents page orientation (portrait or landscape).
//
// PHP equivalent: the orientation argument of Pdf::setPaper and Pdf::getPaperOrientation.
type Orientation string

const (
	// OrientationPortrait preserves the paper axes as defined, even for naturally wide sizes like Ledger.
	OrientationPortrait Orientation = "portrait"

	// OrientationLandscape rotates the page by swapping width and height once about the retained origin.
	OrientationLandscape Orientation = "landscape"
)

// ParseOrientation parses a case-insensitive orientation name ("portrait" or "landscape").
func ParseOrientation(name string) (Orientation, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "portrait":
		return OrientationPortrait, nil
	case "landscape":
		return OrientationLandscape, nil
	default:
		return "", newError(ErrInvalidConfig, fmt.Sprintf("unsupported orientation %q; expected \"portrait\" or \"landscape\"", name))
	}
}

// String returns the canonical lowercase orientation name.
func (o Orientation) String() string {
	if o == OrientationLandscape {
		return "landscape"
	}
	return "portrait"
}

// PaperRect is a PDF MediaBox rectangle in PostScript points [X1, Y1, X2, Y2]
// (lower-left and upper-right corners).
type PaperRect struct {
	X1 float64
	Y1 float64
	X2 float64
	Y2 float64
}

// NewPaperRect validates and constructs a [PaperRect].
// Rejects non-finite, zero-size, or inverted coordinates.
func NewPaperRect(x1, y1, x2, y2 float64) (PaperRect, error) {
	if math.IsNaN(x1) || math.IsInf(x1, 0) ||
		math.IsNaN(y1) || math.IsInf(y1, 0) ||
		math.IsNaN(x2) || math.IsInf(x2, 0) ||
		math.IsNaN(y2) || math.IsInf(y2, 0) {
		return PaperRect{}, newError(ErrInvalidConfig, "paper rectangle coordinates must be finite numbers")
	}
	if x2 <= x1 || y2 <= y1 {
		return PaperRect{}, newError(ErrInvalidConfig, fmt.Sprintf("paper rectangle must have positive width and height, got [%v, %v, %v, %v]", x1, y1, x2, y2))
	}
	return PaperRect{X1: x1, Y1: y1, X2: x2, Y2: y2}, nil
}

// PaperRectFromDimensions constructs a [PaperRect] starting at the origin [0, 0, width, height].
func PaperRectFromDimensions(width, height float64) (PaperRect, error) {
	return NewPaperRect(0, 0, width, height)
}

// Width returns the rectangle width in PostScript points (X2 - X1).
func (r PaperRect) Width() float64 {
	return r.X2 - r.X1
}

// Height returns the rectangle height in PostScript points (Y2 - Y1).
func (r PaperRect) Height() float64 {
	return r.Y2 - r.Y1
}

// WithOrientation returns r adjusted for orientation.
// In Portrait, r is unchanged. In Landscape, width and height are swapped about
// the retained lower-left origin (X1, Y1).
func (r PaperRect) WithOrientation(orientation Orientation) PaperRect {
	if orientation != OrientationLandscape {
		return r
	}
	return PaperRect{
		X1: r.X1,
		Y1: r.Y1,
		X2: r.X1 + r.Height(),
		Y2: r.Y1 + r.Width(),
	}
}

// Array returns the coordinates as [4]float64{X1, Y1, X2, Y2}.
func (r PaperRect) Array() [4]float64 {
	return [4]float64{r.X1, r.Y1, r.X2, r.Y2}
}

// PaperSize specifies a paper size by name or custom rectangle.
//
// PHP equivalent: the first parameter of Pdf::setPaper and the return value of Pdf::getPaperSize.
type PaperSize struct {
	named  bool
	name   string
	custom PaperRect
}

// NamedPaper returns a [PaperSize] referring to a case-insensitive paper name
// (such as "a4", "letter", "legal", or "statement").
func NamedPaper(name string) PaperSize {
	return PaperSize{named: true, name: name}
}

// CustomPaper validates and returns a custom [PaperSize] from [x1, y1, x2, y2] in PostScript points.
func CustomPaper(coords [4]float64) (PaperSize, error) {
	rect, err := NewPaperRect(coords[0], coords[1], coords[2], coords[3])
	if err != nil {
		return PaperSize{}, err
	}
	return PaperSize{named: false, custom: rect}, nil
}

// Name returns the requested paper name and true if p is a named paper size.
func (p PaperSize) Name() (string, bool) {
	if !p.named {
		return "", false
	}
	return p.name, true
}

// IsCustom reports whether p is a custom rectangle rather than a named paper size.
func (p PaperSize) IsCustom() bool {
	return !p.named && (p.custom.X2 > p.custom.X1 && p.custom.Y2 > p.custom.Y1)
}

// Resolve resolves p and orientation to a concrete [PaperRect] in PostScript points.
// Unknown named sizes fall back to US Letter (612 x 792 pt).
func (p PaperSize) Resolve(orientation Orientation) PaperRect {
	if p.named {
		if rect, ok := NamedPaperRect(p.name); ok {
			return rect.WithOrientation(orientation)
		}
		return letterRect.WithOrientation(orientation)
	}
	if p.custom.X2 > p.custom.X1 && p.custom.Y2 > p.custom.Y1 {
		return p.custom.WithOrientation(orientation)
	}
	return letterRect.WithOrientation(orientation)
}

var letterRect = PaperRect{X1: 0, Y1: 0, X2: 612, Y2: 792}

func mmToPt(mm float64) float64 {
	return mm * 72.0 / 25.4
}

func mmRect(wMM, hMM float64) PaperRect {
	return PaperRect{X1: 0, Y1: 0, X2: mmToPt(wMM), Y2: mmToPt(hMM)}
}

func ptRect(w, h float64) PaperRect {
	return PaperRect{X1: 0, Y1: 0, X2: w, Y2: h}
}

// NamedPaperRect resolves a standard named paper size (case-insensitive) to its
// portrait [PaperRect] in PostScript points. Returns false for unrecognized names.
//
// Standard dimensions follow ISO 216 (A and B), ISO 269 (C), ISO 217 (RA and SRA),
// and North American inch standards converted to PostScript points (72 pt = 1 in = 25.4 mm).
func NamedPaperRect(name string) (PaperRect, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	// ISO 216 A series (including 4A0 and 2A0)
	case "4a0":
		return mmRect(1682, 2378), true
	case "2a0":
		return mmRect(1189, 1682), true
	case "a0":
		return mmRect(841, 1189), true
	case "a1":
		return mmRect(594, 841), true
	case "a2":
		return mmRect(420, 594), true
	case "a3":
		return mmRect(297, 420), true
	case "a4":
		return mmRect(210, 297), true
	case "a5":
		return mmRect(148, 210), true
	case "a6":
		return mmRect(105, 148), true
	case "a7":
		return mmRect(74, 105), true
	case "a8":
		return mmRect(52, 74), true
	case "a9":
		return mmRect(37, 52), true
	case "a10":
		return mmRect(26, 37), true

	// ISO 216 B series
	case "b0":
		return mmRect(1000, 1414), true
	case "b1":
		return mmRect(707, 1000), true
	case "b2":
		return mmRect(500, 707), true
	case "b3":
		return mmRect(353, 500), true
	case "b4":
		return mmRect(250, 353), true
	case "b5":
		return mmRect(176, 250), true
	case "b6":
		return mmRect(125, 176), true
	case "b7":
		return mmRect(88, 125), true
	case "b8":
		return mmRect(62, 88), true
	case "b9":
		return mmRect(44, 62), true
	case "b10":
		return mmRect(31, 44), true

	// ISO 269 C series
	case "c0":
		return mmRect(917, 1297), true
	case "c1":
		return mmRect(648, 917), true
	case "c2":
		return mmRect(458, 648), true
	case "c3":
		return mmRect(324, 458), true
	case "c4":
		return mmRect(229, 324), true
	case "c5":
		return mmRect(162, 229), true
	case "c6":
		return mmRect(114, 162), true
	case "c7":
		return mmRect(81, 114), true
	case "c8":
		return mmRect(57, 81), true
	case "c9":
		return mmRect(40, 57), true
	case "c10":
		return mmRect(28, 40), true

	// ISO 217 RA and SRA series
	case "ra0":
		return mmRect(860, 1220), true
	case "ra1":
		return mmRect(610, 860), true
	case "ra2":
		return mmRect(430, 610), true
	case "ra3":
		return mmRect(305, 430), true
	case "ra4":
		return mmRect(215, 305), true
	case "sra0":
		return mmRect(900, 1280), true
	case "sra1":
		return mmRect(640, 900), true
	case "sra2":
		return mmRect(450, 640), true
	case "sra3":
		return mmRect(320, 450), true
	case "sra4":
		return mmRect(225, 320), true

	// North American and envelope sizes
	case "letter", "8.5x11":
		return ptRect(612, 792), true
	case "legal", "8.5x14":
		return ptRect(612, 1008), true
	case "ledger":
		return ptRect(1224, 792), true
	case "tabloid", "11x17":
		return ptRect(792, 1224), true
	// Observed PHP compatibility width for Executive (521.86 x 756 pt).
	case "executive":
		return ptRect(521.86, 756), true
	case "folio":
		return ptRect(612, 936), true
	// Statement / half-letter (5.5 x 8.5 in).
	case "half-letter", "statement":
		return ptRect(396, 612), true
	// Commercial #10 envelope (9.5 x 4.125 in).
	case "commercial #10 envelope":
		return ptRect(684, 297), true
	// Catalog #10 1/2 envelope (9 x 12 in).
	case "catalog #10 1/2 envelope":
		return ptRect(648, 864), true
	default:
		return PaperRect{}, false
	}
}
