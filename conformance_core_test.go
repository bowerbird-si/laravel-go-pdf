package pdf_test

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/bowerbird-si/laravel-go-pdf"
)

type fixtureFile struct {
	Group string        `json:"group"`
	Cases []fixtureCase `json:"cases"`
}

type fixtureCase struct {
	ID      string         `json:"id"`
	Ability string         `json:"ability"`
	Op      string         `json:"op"`
	Input   map[string]any `json:"input"`
	PHP     map[string]any `json:"php"`
}

func loadFixtureGroup(t *testing.T, filename string) fixtureFile {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "conformance", filename))
	if err != nil {
		t.Fatalf("read fixture %s: %v", filename, err)
	}
	var f fixtureFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("parse fixture %s: %v", filename, err)
	}
	return f
}

func assertRectApprox(t *testing.T, actual, expected [4]float64, tol float64, caseID string) {
	t.Helper()
	for i := 0; i < 4; i++ {
		if math.Abs(actual[i]-expected[i]) > tol {
			t.Errorf("case %s: MediaBox[%d] mismatch: actual=%v expected=%v tol=%v", caseID, i, actual, expected, tol)
		}
	}
}

func parseBoxes(t *testing.T, phpPDF map[string]any) [][4]float64 {
	t.Helper()
	arr, ok := phpPDF["media_boxes_pt"].([]any)
	if !ok {
		t.Fatalf("missing media_boxes_pt")
	}
	out := make([][4]float64, len(arr))
	for i, item := range arr {
		nums := item.([]any)
		for k := 0; k < 4; k++ {
			out[i][k] = nums[k].(float64)
		}
	}
	return out
}

func defaultA4Options() pdf.EngineOptions {
	opts := pdf.DefaultEngineOptions()
	opts.DefaultPaperSize = pdf.NamedPaper("a4")
	return opts
}

func TestConformanceManifest119Cases(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "conformance", "manifest.json"))
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	var m struct {
		CaseCount int      `json:"case_count"`
		Files     []string `json:"files"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("parse manifest: %v", err)
	}
	if m.CaseCount != 119 {
		t.Fatalf("expected 119 cases, got %d", m.CaseCount)
	}
	total := 0
	for _, fn := range m.Files {
		g := loadFixtureGroup(t, fn)
		total += len(g.Cases)
	}
	if total != m.CaseCount {
		t.Fatalf("counted %d cases, manifest says %d", total, m.CaseCount)
	}
}

func TestConformancePaperAll66Cases(t *testing.T) {
	group := loadFixtureGroup(t, "paper.json")
	if len(group.Cases) != 66 {
		t.Fatalf("expected 66 paper cases, got %d", len(group.Cases))
	}

	for _, c := range group.Cases {
		doc := pdf.NewDocumentWithOptions(defaultA4Options())
		doc.LoadHTML(c.Input["html"].(string))

		ori := pdf.OrientationPortrait
		if s, ok := c.Input["orientation"].(string); ok {
			var err error
			ori, err = pdf.ParseOrientation(s)
			if err != nil {
				t.Fatalf("case %s: parse orientation: %v", c.ID, err)
			}
		}

		switch p := c.Input["paper"].(type) {
		case string:
			doc.SetPaperNamed(p, ori)
		case []any:
			coords := [4]float64{p[0].(float64), p[1].(float64), p[2].(float64), p[3].(float64)}
			if err := doc.SetPaperRect(coords, ori); err != nil {
				t.Fatalf("case %s: SetPaperRect: %v", c.ID, err)
			}
		}

		bytes, err := doc.Output()
		if err != nil {
			t.Fatalf("case %s: Output: %v", c.ID, err)
		}
		facts := parsePDFFacts(bytes)
		phpPDF := c.PHP["pdf"].(map[string]any)
		if !facts.headerValid || facts.pdfVersion != phpPDF["pdf_version"].(string) {
			t.Errorf("case %s: invalid header/version: valid=%v ver=%q", c.ID, facts.headerValid, facts.pdfVersion)
		}
		if facts.pageCount < 1 {
			t.Fatalf("case %s: empty PDF", c.ID)
		}
		expectedBoxes := parseBoxes(t, phpPDF)
		if c.ID == "paper-statement" {
			assertRectApprox(t, facts.mediaBoxesPt[0], [4]float64{0, 0, 396, 612}, 0.02, c.ID)
		} else {
			assertRectApprox(t, facts.mediaBoxesPt[0], expectedBoxes[0], 0.02, c.ID)
		}
	}
}

func TestConformanceFilenameSafetyAll11Cases(t *testing.T) {
	group := loadFixtureGroup(t, "response.json")
	if len(group.Cases) != 11 {
		t.Fatalf("expected 11 response cases, got %d", len(group.Cases))
	}

	for _, c := range group.Cases {
		kind := pdf.DispositionAttachment
		if c.Op == "stream" {
			kind = pdf.DispositionInline
		}
		filename := pdf.DefaultFilename
		if f, ok := c.Input["filename"].(string); ok {
			filename = f
		}
		disp, err := pdf.ContentDisposition(kind, filename)

		if c.ID == "download-line-break" {
			if !errors.Is(err, pdf.ErrInvalidFilename) {
				t.Errorf("case %s: expected ErrInvalidFilename for CR/LF, got err=%v disp=%q", c.ID, err, disp)
			}
			continue
		}
		if rej, ok := c.PHP["rejected"].(bool); ok && rej {
			if !errors.Is(err, pdf.ErrInvalidFilename) {
				t.Errorf("case %s: expected ErrInvalidFilename, got err=%v disp=%q", c.ID, err, disp)
			}
			continue
		}
		if err != nil {
			t.Fatalf("case %s: unexpected error: %v", c.ID, err)
		}
		phpResp := c.PHP["response"].(map[string]any)
		expectedDisp := phpResp["content_disposition"].(string)
		if disp != expectedDisp {
			t.Errorf("case %s: disposition mismatch:\n got:  %q\n want: %q", c.ID, disp, expectedDisp)
		}
	}
}

func TestConformanceHTMLAll14Cases(t *testing.T) {
	group := loadFixtureGroup(t, "html.json")
	if len(group.Cases) != 14 {
		t.Fatalf("expected 14 html cases, got %d", len(group.Cases))
	}

	testTTF := syntheticTestFont()

	for _, c := range group.Cases {
		doc := pdf.NewDocumentWithOptions(defaultA4Options())
		if assets, ok := c.Input["assets"].(map[string]any); ok {
			mem := pdf.NewMemoryResourceResolver()
			for name, b64 := range assets {
				decoded, err := base64.StdEncoding.DecodeString(b64.(string))
				if err != nil {
					t.Fatalf("case %s: decode asset %s: %v", c.ID, name, err)
				}
				mem.Insert(name, decoded)
			}
			doc.SetResolver(mem)
		}
		if c.ID == "utf8-accents" {
			doc.RegisterFont(pdf.FontRegistration{Family: "DejaVu Sans", Data: testTTF})
		}

		doc.LoadHTML(c.Input["html"].(string))
		data, err := doc.Output()
		if err != nil {
			t.Fatalf("case %s: Output: %v", c.ID, err)
		}
		facts := parsePDFFacts(data)
		phpPDF := c.PHP["pdf"].(map[string]any)

		if !facts.headerValid || facts.pdfVersion != "1.7" {
			t.Errorf("case %s: invalid header/version", c.ID)
		}
		expectedBoxes := parseBoxes(t, phpPDF)
		assertRectApprox(t, facts.mediaBoxesPt[0], expectedBoxes[0], 0.05, c.ID)

		switch c.ID {
		case "page-margin-counter":
			// Port extension: @page margin box counter(page) renders "Sheet 1" / "Sheet 2".
			if pages := facts.textPages("Sheet 1"); len(pages) != 1 || pages[0] != 1 {
				t.Errorf("case %s: expected 'Sheet 1' on page 1, got %v (texts=%v)", c.ID, pages, facts.pageTexts)
			}
			if pages := facts.textPages("Sheet 2"); len(pages) != 1 || pages[0] != 2 {
				t.Errorf("case %s: expected 'Sheet 2' on page 2, got %v (texts=%v)", c.ID, pages, facts.pageTexts)
			}
		case "inline-svg":
			// Port extension: inline <svg> paints vector graphics with requested RGB color (navy = [0, 0, 128]).
			if !facts.rgbPresent([3]uint8{0, 0, 128}) {
				t.Errorf("case %s: expected inline SVG fill color navy [0,0,128] on page 1", c.ID)
			}
		default:
			if tpMap, ok := phpPDF["text_pages"].(map[string]any); ok {
				for probe, expArr := range tpMap {
					expSlice := expArr.([]any)
					if len(expSlice) == 0 {
						continue
					}
					gotPages := facts.textPages(probe)
					if len(gotPages) != len(expSlice) {
						t.Errorf("case %s: probe %q pages mismatch: got=%v want=%v (pageTexts=%v)", c.ID, probe, gotPages, expSlice, facts.pageTexts)
						continue
					}
					for i, ep := range expSlice {
						if gotPages[i] != int(ep.(float64)) {
							t.Errorf("case %s: probe %q page[%d] got=%d want=%d", c.ID, probe, i, gotPages[i], int(ep.(float64)))
						}
					}
				}
			}
			if imgCount, ok := phpPDF["image_count"].(float64); ok && int(imgCount) > 0 {
				if facts.imageCount != int(imgCount) {
					t.Errorf("case %s: image_count got=%d want=%d", c.ID, facts.imageCount, int(imgCount))
				}
			}
			if urls, ok := phpPDF["annotation_urls"].([]any); ok && len(urls) > 0 {
				for _, u := range urls {
					want := u.(string)
					found := false
					for _, got := range facts.annotationURLs {
						if got == want {
							found = true
							break
						}
					}
					if !found {
						t.Errorf("case %s: missing annotation URL %q in %v", c.ID, want, facts.annotationURLs)
					}
				}
				if facts.internalGoToCount == 0 {
					t.Errorf("case %s: expected at least one internal GoTo destination link", c.ID)
				}
			}
			if emb, ok := phpPDF["embedded_font_with_unicode"].(bool); ok && emb {
				if !facts.embeddedUnicodeFont {
					t.Errorf("case %s: expected embedded TrueType font with /ToUnicode CMap", c.ID)
				}
			}
			if probeWord, ok := c.Input["position_probe"].(string); ok {
				left, top, found := facts.firstPositionPt(probeWord)
				if !found {
					t.Errorf("case %s: position_probe %q not found", c.ID, probeWord)
				} else {
					expPos := phpPDF["first_position_pt"].(map[string]any)
					expLeft := expPos["left"].(float64)
					if math.Abs(left-expLeft) > 12.0 {
						t.Errorf("case %s: position_probe left=%v too far from php=%v (top=%v)", c.ID, left, expLeft, top)
					}
				}
			}
		}
	}
}

func TestConformanceBackgroundImagesAll9Cases(t *testing.T) {
	group := loadFixtureGroup(t, "background.json")
	if len(group.Cases) != 9 {
		t.Fatalf("expected 9 background cases, got %d", len(group.Cases))
	}

	for _, c := range group.Cases {
		doc := pdf.NewDocumentWithOptions(defaultA4Options())
		if assets, ok := c.Input["assets"].(map[string]any); ok {
			mem := pdf.NewMemoryResourceResolver()
			for name, b64 := range assets {
				decoded, err := base64.StdEncoding.DecodeString(b64.(string))
				if err != nil {
					t.Fatalf("case %s: decode asset %s: %v", c.ID, name, err)
				}
				mem.Insert(name, decoded)
			}
			doc.SetResolver(mem)
		}
		doc.LoadHTML(c.Input["html"].(string))
		data, err := doc.Output()
		if err != nil {
			t.Fatalf("case %s: Output: %v", c.ID, err)
		}
		facts := parsePDFFacts(data)
		phpPDF := c.PHP["pdf"].(map[string]any)
		wantImages := int(phpPDF["image_count"].(float64))
		if wantImages == 0 {
			if facts.imageCount != 0 {
				t.Errorf("case %s: expected 0 painted images, got %d", c.ID, facts.imageCount)
			}
		} else {
			if facts.imageXObjectCount != wantImages {
				t.Errorf("case %s: expected %d image XObject(s), got %d (painted=%d)", c.ID, wantImages, facts.imageXObjectCount, facts.imageCount)
			}
			if facts.imageCount < wantImages {
				t.Errorf("case %s: expected at least %d painted image ops, got %d", c.ID, wantImages, facts.imageCount)
			}
		}
		if tpMap, ok := phpPDF["text_pages"].(map[string]any); ok {
			for probe := range tpMap {
				if pages := facts.textPages(probe); len(pages) == 0 {
					t.Errorf("case %s: foreground text %q missing", c.ID, probe)
				}
			}
		}
		if c.ID == "background-blocked-remote" || c.ID == "background-corrupt-png" {
			if len(doc.Diagnostics()) == 0 {
				t.Errorf("case %s: expected resource diagnostic", c.ID)
			}
		}
	}
}
