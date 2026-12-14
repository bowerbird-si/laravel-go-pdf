package pdf_test

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"github.com/bowerbird-si/laravel-go-pdf"
)

func tightFuzzLimits() pdf.ResourceLimits {
	l := pdf.DefaultResourceLimits()
	l.MaxHTMLBytes = 64 * 1024
	l.MaxHTMLNodes = 512
	l.MaxHTMLAttributes = 32
	l.MaxHTMLPayloadBytes = 64 * 1024
	l.MaxNestingDepth = 32
	l.MaxCSSBytes = 64 * 1024
	l.MaxCSSRules = 256
	l.MaxCSSDepth = 8
	l.MaxPages = 16
	l.MaxAssetBytes = 64 * 1024
	l.MaxDecodedImageBytes = 512 * 1024
	l.MaxAssetRequests = 16
	l.MaxSVGNodes = 256
	l.MaxSVGDim = 2000
	l.MaxPathOps = 512
	l.MaxDrawOps = 4096
	l.MaxOutputBytes = 512 * 1024
	return l
}

// FuzzHTMLToPDF exercises UTF-8 and raw byte HTML5 parsing, CSS layout, pagination, and PDF 1.7 serialization.
func FuzzHTMLToPDF(f *testing.F) {
	f.Add([]byte("<h1>Title</h1><p>Hello &euro; &pound;</p>"), "utf-8")
	f.Add([]byte("<table><thead><tr><th>A</th></tr></thead><tbody><tr><td>1</td></tr></tbody></table>"), "iso-8859-1")
	f.Add([]byte("<p>Unclosed<div>Nested<ul><li>Item</li></ul>"), "")
	f.Add([]byte("<div style=\"background: url('data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+ip1sAAAAASUVORK5CYII=')\">Hi</div>"), "utf-8")

	f.Fuzz(func(t *testing.T, data []byte, enc string) {
		opts := pdf.DefaultEngineOptions()
		opts.Limits = tightFuzzLimits()
		doc := pdf.NewDocumentWithOptions(opts)
		if err := doc.LoadHTMLBytes(data, enc); err != nil {
			return
		}
		out, err := doc.Output()
		if err == nil && !bytes.HasPrefix(out, []byte("%PDF-1.7")) {
			t.Fatalf("successful output missing PDF 1.7 header")
		}
	})
}

// FuzzCSSAndSVG exercises CSS 2.1, CSS Paged Media, background declarations, inline SVG, and data URIs.
func FuzzCSSAndSVG(f *testing.F) {
	f.Add("@page { size: a4; margin: 20pt; @bottom-center { content: 'P ' counter(page) '/' counter(pages); } } p { color: #123; }", `<svg width="20" height="20" viewBox="0 0 20 20"><path d="M1 1 L19 19 Z" fill="red"/></svg>`)
	f.Add("div { background: #fff url(a.svg) repeat 10% 20% / 12pt 8pt; }", `<svg><circle cx="5" cy="5" r="4"/></svg>`)
	f.Add("@media screen { .a > .b { border: 1pt solid rgb(10,20,30); } }", `<!DOCTYPE svg><svg/>`)
	f.Add("div{background:#000 url(a.svg) repeat 00% 00%/00pc 0pC", `<svg/><A>`)

	f.Fuzz(func(t *testing.T, cssText, svgText string) {
		opts := pdf.DefaultEngineOptions()
		opts.Limits = tightFuzzLimits()
		mem := pdf.NewMemoryResourceResolver()
		mem.Insert("a.svg", []byte(svgText))
		doc := pdf.NewDocumentWithOptions(opts).SetResolver(mem)
		doc.LoadHTML("<style>" + cssText + "</style><div class=\"a\"><div class=\"b\">Text" + svgText + "</div></div>")
		_, _ = doc.Output()
	})
}

// FuzzPaperAndHeaders exercises Content-Disposition filename validation, paper specs, metadata, and security options.
func FuzzPaperAndHeaders(f *testing.F) {
	f.Add("report.pdf", "a4", "portrait", 0.0, 0.0, 300.0, 400.0)
	f.Add("Résumé 2026.pdf", "letter", "landscape", 10.0, 20.0, 210.0, 320.0)
	f.Add("bad\r\nname.pdf", "statement", "invalid", -1.0, 0.0, 0.0, 0.0)
	f.Add("../escape.pdf", "commercial #10 envelope", "portrait", 0.0, 0.0, 100.0, 100.0)

	f.Fuzz(func(t *testing.T, filename, paperName, orient string, x1, y1, x2, y2 float64) {
		disp, err := pdf.ContentDisposition(pdf.DispositionAttachment, filename)
		if err == nil {
			if strings.ContainsAny(disp, "\r\n\x00") {
				t.Fatalf("ContentDisposition leaked control char in %q", disp)
			}
		}
		_, _ = pdf.ParseOrientation(orient)
		_, _ = pdf.NamedPaperRect(paperName)
		_, _ = pdf.NewPaperRect(x1, y1, x2, y2)
		_, _ = pdf.DecodeDataURI(filename, 4096)
	})
}

// FuzzFontAndImage exercises raw TrueType font parsing (including OS/2 validation) and PNG/JPEG raster decoding.
func FuzzFontAndImage(f *testing.F) {
	var pngBuf, jpgBuf bytes.Buffer
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.SetNRGBA(0, 0, color.NRGBA{R: 12, G: 34, B: 56, A: 200})
	_ = png.Encode(&pngBuf, img)
	_ = jpeg.Encode(&jpgBuf, img, nil)

	f.Add(syntheticTestFont(), pngBuf.Bytes())
	f.Add([]byte("not-a-font"), jpgBuf.Bytes())
	f.Add([]byte{0, 1, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0}, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})

	f.Fuzz(func(t *testing.T, fontData, imgData []byte) {
		opts := pdf.DefaultEngineOptions()
		opts.Limits = tightFuzzLimits()
		mem := pdf.NewMemoryResourceResolver()
		mem.Insert("img.bin", imgData)
		doc := pdf.NewDocumentWithOptions(opts).SetResolver(mem)
		doc.RegisterFont(pdf.FontRegistration{Family: "FuzzFont", Data: fontData})
		doc.LoadHTML(`<p style="font-family: FuzzFont">Café € £</p><img src="img.bin">`)
		_, _ = doc.Output()
	})
}
