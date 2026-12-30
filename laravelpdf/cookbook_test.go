package laravelpdf_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"testing"

	"github.com/bowerbird-si/laravel-go-pdf"
	"github.com/bowerbird-si/laravel-go-pdf/laravelpdf"
)

func TestCookbookInvoiceWithPageNumbersAndMetadata(t *testing.T) {
	html := `
<style>
  @page {
    size: A4 portrait;
    margin: 56pt 42pt;
    @bottom-center { content: "Page " counter(page) " of " counter(pages); font-size: 9pt; }
  }
</style>
<h1>Invoice 2026-0042</h1>
<p>Total due: &euro;1,250.00</p>
<div style="page-break-before: always"><h2>Payment Terms</h2><p>Net 30 days.</p></div>
`
	doc := laravelpdf.LoadHTML(html)
	doc.SetPaperNamed("a4", pdf.OrientationPortrait)
	if err := doc.AddInfo("Title", "Invoice 2026-0042"); err != nil {
		t.Fatal(err)
	}
	res, err := doc.RenderResult(pdf.DefaultOutputOptions())
	if err != nil {
		t.Fatal(err)
	}
	if res.PageCount != 2 || !bytes.HasPrefix(res.Bytes, []byte("%PDF-1.7")) {
		t.Fatalf("expected 2-page PDF 1.7, got pages=%d", res.PageCount)
	}
}

func TestCookbookBackgroundImageBannerAndMemoryResolver(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 4, 2))
	img.SetNRGBA(0, 0, color.NRGBA{R: 30, G: 90, B: 160, A: 255})
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	assets := pdf.NewMemoryResourceResolver()
	assets.Insert("banner.png", pngBuf.Bytes())

	doc := laravelpdf.LoadHTML(`<div style="height: 80pt; background: #e8eff5 url(banner.png) no-repeat center / cover">Header</div>`)
	doc.SetResolver(assets)
	out, err := doc.Output()
	if err != nil || !bytes.HasPrefix(out, []byte("%PDF-1.7")) {
		t.Fatalf("background banner render failed: %v", err)
	}
}

func TestCookbookConfinedAssetsStrictWarningsAndLimits(t *testing.T) {
	cfg := laravelpdf.DefaultConfig()
	cfg.ShowWarnings = true
	doc, err := laravelpdf.TryNewPdfWithConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	doc.ReplaceHTML("<p>Bounded report</p>")
	doc.UpdateOptions(func(o *pdf.EngineOptions) { o.Limits.MaxPages = 50 })

	resp, err := doc.Download("Résumé 2026.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != http.StatusOK || resp.Header.Get("Content-Type") != "application/pdf" {
		t.Fatalf("unexpected response status=%d ct=%q", resp.Status, resp.Header.Get("Content-Type"))
	}

	if err := doc.SetEncryption("user", "owner", nil); err != nil {
		t.Fatal(err)
	}
	if data, err := doc.Output(); err != nil || !bytes.Contains(data, []byte("/Encrypt ")) {
		t.Fatalf("encrypted output: %v", err)
	}
}
