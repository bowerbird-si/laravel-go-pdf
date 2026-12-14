package laravelpdf_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/storage"
	"go.laravel.com/web"

	"github.com/bowerbird-si/laravel-go-pdf"
	"github.com/bowerbird-si/laravel-go-pdf/laravelpdf"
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
	raw, err := os.ReadFile(filepath.Join("..", "testdata", "conformance", filename))
	if err != nil {
		t.Fatalf("read fixture %s: %v", filename, err)
	}
	var f fixtureFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("parse fixture %s: %v", filename, err)
	}
	return f
}

type simpleTemplateRenderer struct {
	template string
}

func (r simpleTemplateRenderer) RenderView(_ string, data map[string]any) (string, error) {
	out := r.template
	for k, v := range data {
		out = strings.ReplaceAll(out, "{{ $"+k+" }}", fmt.Sprint(v))
	}
	return out, nil
}

func newTestApp(t *testing.T, pkg *laravelpdf.Package, env map[string]string, views fstest.MapFS, disks map[string]config.Disk) (*laraveltest.Client, context.Context) {
	t.Helper()
	opts := laravel.Options{
		Packages: []laravel.Package{pkg},
		Views:    views,
	}
	if len(disks) > 0 {
		opts.Configure = func(cfg *config.Config, _ *config.Env) {
			if cfg.Filesystems.Disks == nil {
				cfg.Filesystems.Disks = make(map[string]config.Disk)
			}
			for name, d := range disks {
				cfg.Filesystems.Disks[name] = d
			}
		}
	}
	var testOpts []laraveltest.Option
	if len(env) > 0 {
		testOpts = append(testOpts, laraveltest.Env(env))
	}
	client := laraveltest.New(t, opts, testOpts...)
	return client, client.Context()
}

func TestConformanceResponseAll11Cases(t *testing.T) {
	group := loadFixtureGroup(t, "response.json")
	if len(group.Cases) != 11 {
		t.Fatalf("expected 11 response cases, got %d", len(group.Cases))
	}

	for _, c := range group.Cases {
		p := laravelpdf.LoadHTML("<p>Response specimen</p>")
		filename, _ := c.Input["filename"].(string)

		var resp *web.Response
		var err error
		switch c.Op {
		case "download":
			resp, err = p.Download(filename)
		case "stream":
			resp, err = p.Stream(filename)
		default:
			t.Fatalf("unexpected op %q", c.Op)
		}

		if c.ID == "download-line-break" {
			if !errors.Is(err, pdf.ErrInvalidFilename) {
				t.Errorf("case %s: expected ErrInvalidFilename for CR/LF, got %v", c.ID, err)
			}
			continue
		}
		if rej, ok := c.PHP["rejected"].(bool); ok && rej {
			if !errors.Is(err, pdf.ErrInvalidFilename) {
				t.Errorf("case %s: expected ErrInvalidFilename, got %v", c.ID, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("case %s: unexpected error: %v", c.ID, err)
		}

		phpResp := c.PHP["response"].(map[string]any)
		if resp.Status != int(phpResp["status"].(float64)) {
			t.Errorf("case %s: status got=%d want=%d", c.ID, resp.Status, int(phpResp["status"].(float64)))
		}
		if got := resp.Header.Get("Content-Type"); got != phpResp["content_type"].(string) {
			t.Errorf("case %s: Content-Type got=%q want=%q", c.ID, got, phpResp["content_type"].(string))
		}
		if got := resp.Header.Get("Content-Disposition"); got != phpResp["content_disposition"].(string) {
			t.Errorf("case %s: Content-Disposition got=%q want=%q", c.ID, got, phpResp["content_disposition"].(string))
		}
		clHeader := resp.Header.Get("Content-Length")
		if phpResp["content_length"] == nil {
			if clHeader != "" {
				t.Errorf("case %s: stream must omit Content-Length, got %q", c.ID, clHeader)
			}
		} else {
			wantLen := strconv.Itoa(len(resp.Body))
			if clHeader != wantLen {
				t.Errorf("case %s: Content-Length got=%q want=%q", c.ID, clHeader, wantLen)
			}
		}
		if !bytes.HasPrefix(resp.Body, []byte("%PDF-1.7")) {
			t.Errorf("case %s: response body missing PDF 1.7 header", c.ID)
		}
	}
}

func TestConformanceAdapterAll19Cases(t *testing.T) {
	group := loadFixtureGroup(t, "adapter.json")
	if len(group.Cases) != 19 {
		t.Fatalf("expected 19 adapter cases, got %d", len(group.Cases))
	}

	tmp := t.TempDir()
	chrootDir := filepath.Join(tmp, "app")
	outsideDir := filepath.Join(tmp, "outside")
	diskExplicitDir := filepath.Join(tmp, "disk-explicit")
	diskDefaultDir := filepath.Join(tmp, "disk-default")
	for _, dir := range []string{chrootDir, outsideDir, diskExplicitDir, diskDefaultDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	_, appCtx := newTestApp(t, laravelpdf.New(), nil, nil, map[string]config.Disk{
		"reports": config.LocalDisk{Root: diskExplicitDir},
		"default": config.LocalDisk{Root: diskDefaultDir},
	})

	for _, c := range group.Cases {
		switch c.ID {
		case "published-config":
			cfg := laravelpdf.DefaultConfig()
			pub := c.PHP["published"].(map[string]any)
			opts := pub["options"].(map[string]any)
			if cfg.ShowWarnings != pub["show_warnings"].(bool) ||
				cfg.PublicPath != "" ||
				cfg.ConvertEntities != pub["convert_entities"].(bool) ||
				cfg.DefaultMediaType != opts["default_media_type"].(string) ||
				cfg.DefaultPaperSize != opts["default_paper_size"].(string) ||
				cfg.DefaultPaperOrientation != opts["default_paper_orientation"].(string) ||
				cfg.DefaultFont != opts["default_font"].(string) ||
				cfg.DPI != opts["dpi"].(float64) ||
				cfg.FontHeightRatio != opts["font_height_ratio"].(float64) ||
				cfg.EnableFontSubsetting != opts["enable_font_subsetting"].(bool) ||
				cfg.EnableRemote != c.PHP["effective_remote_enabled"].(bool) {
				t.Errorf("case %s: DefaultConfig does not match published PHP defaults", c.ID)
			}

		case "facade-fresh-document":
			f := laravelpdf.NewFactory(laravelpdf.DefaultConfig())
			first := f.Make()
			first.SetPaperNamed("a4", pdf.OrientationLandscape)
			second := f.Make()
			if first == second {
				t.Errorf("case %s: Factory.Make returned same instance", c.ID)
			}
			if string(second.PaperOrientation()) != c.PHP["second_orientation"].(string) {
				t.Errorf("case %s: second orientation got=%q want=%q", c.ID, second.PaperOrientation(), c.PHP["second_orientation"].(string))
			}

		case "base-settings":
			p := laravelpdf.NewPdf()
			p.SetBaseHost(c.Input["host"].(string)).
				SetProtocol(c.Input["protocol"].(string)).
				SetBasePath(c.Input["path"].(string)).
				SetHTTPContext(pdf.HTTPContextWithTimeout(time.Duration(c.Input["timeout"].(float64)) * time.Second))
			if p.BaseHost() != c.PHP["host"].(string) ||
				p.Protocol() != c.PHP["protocol"].(string) ||
				p.BasePath() != c.PHP["path"].(string) ||
				p.HTTPContext().Timeout != 2*time.Second ||
				p.Options().EnableRemote != c.PHP["remote_enabled"].(bool) {
				t.Errorf("case %s: base settings mismatch", c.ID)
			}

		case "load-raw":
			p := laravelpdf.LoadHTML(c.Input["html"].(string))
			data, err := p.OutputWithOptions(pdf.OutputOptions{Compress: false})
			if err != nil || !bytes.HasPrefix(data, []byte("%PDF-1.7")) {
				t.Fatalf("case %s: output failed: %v", c.ID, err)
			}
			for _, probe := range c.Input["text_probes"].([]any) {
				if !bytes.Contains(data, []byte(probe.(string))) {
					t.Errorf("case %s: rendered PDF missing probe %q", c.ID, probe.(string))
				}
			}

		case "load-from-file":
			filePath := filepath.Join(chrootDir, "local.html")
			if err := os.WriteFile(filePath, []byte(c.Input["html"].(string)), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg := laravelpdf.DefaultConfig()
			cfg.Chroot = []string{chrootDir}
			p, err := laravelpdf.NewFactory(cfg).LoadFile("file://" + filePath)
			if err != nil {
				t.Fatalf("case %s: LoadFile failed: %v", c.ID, err)
			}
			data, err := p.OutputWithOptions(pdf.OutputOptions{Compress: false})
			if err != nil || !bytes.HasPrefix(data, []byte("%PDF-1.7")) {
				t.Fatalf("case %s: Output failed: %v", c.ID, err)
			}
			for _, probe := range c.Input["text_probes"].([]any) {
				if !bytes.Contains(data, []byte(probe.(string))) {
					t.Errorf("case %s: rendered PDF missing probe %q", c.ID, probe.(string))
				}
			}

		case "load-file-default-protocol":
			// Documented Go/Rust improvement: plain confined local path succeeds without file:// prefix.
			filePath := filepath.Join(chrootDir, "plain.html")
			if err := os.WriteFile(filePath, []byte(c.Input["html"].(string)), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg := laravelpdf.DefaultConfig()
			cfg.Chroot = []string{chrootDir}
			p, err := laravelpdf.NewFactory(cfg).LoadFile(filePath)
			if err != nil {
				t.Fatalf("case %s: plain confined path should succeed, got %v", c.ID, err)
			}
			data, err := p.OutputWithOptions(pdf.OutputOptions{Compress: false})
			if err != nil {
				t.Fatalf("case %s: Output failed: %v", c.ID, err)
			}
			if !bytes.Contains(data, []byte("Plain file")) && !bytes.Contains(data, []byte("Local")) {
				if rawProbes, ok := c.Input["text_probes"].([]any); ok {
					for _, probe := range rawProbes {
						if !bytes.Contains(data, []byte(probe.(string))) {
							t.Errorf("case %s: rendered PDF missing probe %q", c.ID, probe.(string))
						}
					}
				}
			}

		case "load-from-view":
			renderer := simpleTemplateRenderer{template: c.Input["template"].(string)}
			dataMap := c.Input["data"].(map[string]any)
			mergeMap := c.Input["merge_data"].(map[string]any)
			p, err := laravelpdf.NewFactory(laravelpdf.DefaultConfig()).LoadViewWithRenderer("report", dataMap, mergeMap, renderer)
			if err != nil {
				t.Fatalf("case %s: LoadViewWithRenderer failed: %v", c.ID, err)
			}
			out, err := p.OutputWithOptions(pdf.OutputOptions{Compress: false})
			if err != nil {
				t.Fatalf("case %s: Output failed: %v", c.ID, err)
			}
			if !bytes.Contains(out, []byte("Report Sample record")) {
				t.Errorf("case %s: rendered PDF missing merged view text", c.ID)
			}

		case "remote-disabled":
			p := laravelpdf.NewPdf()
			if err := p.ReplaceFile("https://example.invalid/doc.html"); !errors.Is(err, pdf.ErrResourceDenied) {
				t.Errorf("case %s: expected ErrResourceDenied, got %v", c.ID, err)
			}

		case "file-outside-chroot":
			outside := filepath.Join(outsideDir, "secret.html")
			if err := os.WriteFile(outside, []byte("<p>Secret</p>"), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg := laravelpdf.DefaultConfig()
			cfg.Chroot = []string{chrootDir}
			if _, err := laravelpdf.NewFactory(cfg).LoadFile(outside); !errors.Is(err, pdf.ErrResourceDenied) {
				t.Errorf("case %s: expected ErrResourceDenied outside chroot, got %v", c.ID, err)
			}

		case "options-patch":
			p := laravelpdf.NewPdf()
			for k, v := range c.Input["options"].(map[string]any) {
				if err := p.SetOption(k, v); err != nil {
					t.Fatalf("case %s: SetOption(%s): %v", c.ID, k, err)
				}
			}
			opts := p.Options()
			name, _ := opts.DefaultPaperSize.Name()
			if opts.DPI != c.PHP["dpi"].(float64) || opts.DefaultFont != c.PHP["font"].(string) || name != c.PHP["default_paper"].(string) {
				t.Errorf("case %s: options mismatch: dpi=%v font=%q paper=%q", c.ID, opts.DPI, opts.DefaultFont, name)
			}

		case "options-replace", "options-merge-config":
			p := laravelpdf.NewPdf()
			for k, v := range c.Input["options"].(map[string]any) {
				if err := p.SetOption(k, v); err != nil {
					t.Fatal(err)
				}
			}
			mergeDefaults, _ := c.Input["merge_defaults"].(bool)
			if err := p.SetOptions(c.Input["replace_options"].(map[string]any), mergeDefaults); err != nil {
				t.Fatalf("case %s: SetOptions: %v", c.ID, err)
			}
			opts := p.Options()
			name, _ := opts.DefaultPaperSize.Name()
			if opts.DPI != c.PHP["dpi"].(float64) || opts.DefaultFont != c.PHP["font"].(string) || name != c.PHP["default_paper"].(string) {
				t.Errorf("case %s: options mismatch: dpi=%v font=%q paper=%q", c.ID, opts.DPI, opts.DefaultFont, name)
			}
			if c.ID == "options-merge-config" {
				// Also verify merging preserves non-default application config settings.
				customCfg := laravelpdf.DefaultConfig()
				customCfg.DefaultPaperSize = "legal"
				customCfg.DPI = 120
				customDoc, err := laravelpdf.TryNewPdfWithConfig(customCfg)
				if err != nil {
					t.Fatal(err)
				}
				if err := customDoc.SetOptions(map[string]any{"default_font": "sans-serif"}, true); err != nil {
					t.Fatal(err)
				}
				got := customDoc.Options()
				gotPaper, _ := got.DefaultPaperSize.Name()
				if got.DPI != 120 || gotPaper != "legal" || got.DefaultFont != "sans-serif" {
					t.Errorf("merge_defaults=true failed to keep non-default app config: dpi=%v paper=%q font=%q", got.DPI, gotPaper, got.DefaultFont)
				}
				if err := customDoc.SetOptions(map[string]any{"default_font": "monospace"}, false); err != nil {
					t.Fatal(err)
				}
				reset := customDoc.Options()
				resetPaper, _ := reset.DefaultPaperSize.Name()
				if reset.DPI != 96 || resetPaper != "letter" || reset.DefaultFont != "monospace" {
					t.Errorf("merge_defaults=false failed to reset to core defaults: dpi=%v paper=%q font=%q", reset.DPI, resetPaper, reset.DefaultFont)
				}
			}

		case "info-caller-fields":
			p := laravelpdf.LoadHTML(c.Input["html"].(string))
			infoMap := make(map[string]string)
			for k, v := range c.Input["info"].(map[string]any) {
				infoMap[k] = v.(string)
			}
			if err := p.AddInfoMap(infoMap); err != nil {
				t.Fatal(err)
			}
			out, err := p.Output()
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.HasPrefix(out, []byte("%PDF-1.7")) {
				t.Fatalf("case %s: invalid PDF", c.ID)
			}
			got := p.Info()
			if got.Title != infoMap["Title"] || got.Author != infoMap["Author"] || got.Subject != infoMap["Subject"] ||
				got.Keywords != infoMap["Keywords"] || got.Creator != infoMap["Creator"] || got.Producer != infoMap["Producer"] {
				t.Errorf("case %s: info mismatch: %+v", c.ID, got)
			}

		case "save-local":
			dest := filepath.Join(tmp, "saved.pdf")
			p := laravelpdf.LoadHTML("<p>Saved local</p>")
			chained, err := p.Save(dest)
			if err != nil || chained != p {
				t.Fatalf("case %s: Save failed: chained=%v err=%v", c.ID, chained == p, err)
			}
			raw, err := os.ReadFile(dest)
			if err != nil || !bytes.HasPrefix(raw, []byte("%PDF-1.7")) {
				t.Fatalf("case %s: saved file invalid: %v", c.ID, err)
			}

		case "save-explicit-disk":
			p := laravelpdf.LoadHTML("<p>Saved explicit disk</p>")
			chained, err := p.SaveContext(appCtx, "out/explicit.pdf", "reports")
			if err != nil || chained != p {
				t.Fatalf("case %s: SaveContext explicit disk failed: %v", c.ID, err)
			}
			raw, err := storage.From(appCtx).Disk("reports").Get(appCtx, "out/explicit.pdf")
			if err != nil || !bytes.HasPrefix(raw, []byte("%PDF-1.7")) {
				t.Fatalf("case %s: explicit disk file invalid: %v", c.ID, err)
			}

		case "save-default-disk":
			cfg := laravelpdf.DefaultConfig()
			cfg.Disk = "default"
			p := laravelpdf.NewFactory(cfg).LoadHTML("<p>Saved default disk</p>")
			chained, err := p.SaveContext(appCtx, "out/default.pdf", "")
			if err != nil || chained != p {
				t.Fatalf("case %s: SaveContext default disk failed: %v", c.ID, err)
			}
			raw, err := storage.From(appCtx).Disk("default").Get(appCtx, "out/default.pdf")
			if err != nil || !bytes.HasPrefix(raw, []byte("%PDF-1.7")) {
				t.Fatalf("case %s: default disk file invalid: %v", c.ID, err)
			}

		case "warnings-off":
			p := laravelpdf.LoadHTML(c.Input["html"].(string))
			p.SetWarnings(false)
			out, err := p.Output()
			if err != nil || !bytes.HasPrefix(out, []byte("%PDF-1.7")) || len(p.Diagnostics()) == 0 {
				t.Fatalf("case %s: expected success with recorded diagnostic, err=%v diags=%v", c.ID, err, p.Diagnostics())
			}

		case "warnings-on":
			p := laravelpdf.LoadHTML(c.Input["html"].(string))
			p.SetWarnings(true)
			if _, err := p.Output(); !errors.Is(err, pdf.ErrWarnings) {
				t.Fatalf("case %s: expected ErrWarnings, got %v", c.ID, err)
			}

		case "output-uncompressed":
			p := laravelpdf.LoadHTML("<p>Paper specimen</p>")
			out, err := p.OutputWithOptions(pdf.OutputOptions{Compress: false})
			if err != nil {
				t.Fatalf("case %s: OutputWithOptions failed: %v", c.ID, err)
			}
			if !bytes.Contains(out, []byte("Paper specimen")) {
				t.Errorf("case %s: uncompressed PDF should contain literal text stream", c.ID)
			}

		default:
			t.Fatalf("unhandled adapter case %q", c.ID)
		}
	}
}

func TestServiceProviderBootViewsRoutesAndInvalidConfig(t *testing.T) {
	// Valid app with PDF_* env vars, embedded view template, and HTTP route returning Download.
	views := fstest.MapFS{
		"billing/invoice.html": &fstest.MapFile{
			Data: []byte("<h1>Invoice {{.id}}</h1><p>Status: {{.status}}</p>"),
		},
	}
	client := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{laravelpdf.New()},
		Views:    views,
		Routes: laravel.Routes{
			Web: func(route *routing.Router, _ *config.Config) {
				route.Get("/invoice", func(r *web.Request) *web.Response {
					doc, err := laravelpdf.LoadViewWithMerge(r, "billing.invoice",
						map[string]any{"id": "2026-0042"},
						map[string]any{"id": "draft", "status": "final"},
					)
					if err != nil {
						return web.Fail(err)
					}
					resp, err := doc.Download("Résumé 2026.pdf")
					if err != nil {
						return web.Fail(err)
					}
					return resp
				})
			},
		},
	}, laraveltest.Env(map[string]string{
		"PDF_PAPER_SIZE":        "a4",
		"PDF_PAPER_ORIENTATION": "portrait",
		"PDF_DPI":               "96",
		"PDF_ENABLE_OUTLINE":    "true",
	}))

	resp := client.Get("/invoice")
	if resp.Status != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.Status)
	}
	if got := resp.Header.Get("Content-Type"); got != "application/pdf" {
		t.Errorf("Content-Type got=%q want=application/pdf", got)
	}
	if got := resp.Header.Get("Content-Disposition"); !strings.Contains(got, `filename="Resume 2026.pdf"`) {
		t.Errorf("unexpected Content-Disposition: %q", got)
	}
	if !strings.HasPrefix(resp.Body, "%PDF-1.7") {
		t.Fatalf("expected PDF 1.7 response body")
	}

	// Invalid PDF_DPI fails application boot eagerly.
	_, err := laravel.New(laravel.Options{
		Packages: []laravel.Package{laravelpdf.New()},
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Env: config.NewEnv(map[string]string{
			"APP_ENV":          "testing",
			"APP_KEY":          "base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
			"APP_URL":          "https://example.com",
			"SESSION_DRIVER":   "memory",
			"CACHE_STORE":      "memory",
			"QUEUE_CONNECTION": "sync",
			"PDF_DPI":          "-10",
		}),
	})
	if err == nil {
		t.Fatalf("expected invalid PDF_DPI to fail application boot")
	}
}

func TestPartialLimitsConfigNegativeLimitValidationAndConcurrentFactory(t *testing.T) {
	// 1. Partial Config.Limits override inherits defaults for zero-valued fields.
	cfg := laravelpdf.DefaultConfig()
	cfg.Limits = pdf.ResourceLimits{MaxPages: 2}
	doc, err := laravelpdf.TryNewPdfWithConfig(cfg)
	if err != nil {
		t.Fatalf("partial limits should inherit defaults, got %v", err)
	}
	doc.ReplaceHTML("<p>Fits on one page</p>")
	if out, err := doc.Output(); err != nil || !bytes.HasPrefix(out, []byte("%PDF-1.7")) {
		t.Fatalf("expected render to succeed with partial limits, got err=%v", err)
	}
	doc.ReplaceHTML("<p>1</p><p style='page-break-before:always'>2</p><p style='page-break-before:always'>3</p>")
	if _, err := doc.Output(); !errors.Is(err, pdf.ErrLimitExceeded) {
		t.Fatalf("expected MaxPages=2 override to reject 3-page doc, got %v", err)
	}

	// 2. Negative resource limits fail validation and application boot with ErrInvalidConfig.
	badCfg := laravelpdf.DefaultConfig()
	badCfg.Limits.MaxPages = -5
	if err := badCfg.Validate(); !errors.Is(err, pdf.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for negative limit, got %v", err)
	}
	_, err = laravel.New(laravel.Options{
		Packages: []laravel.Package{laravelpdf.New(func(c *laravelpdf.Config) {
			c.Limits.MaxHTMLBytes = -1
		})},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Env: config.NewEnv(map[string]string{
			"APP_ENV":          "testing",
			"APP_KEY":          "base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
			"APP_URL":          "https://example.com",
			"SESSION_DRIVER":   "memory",
			"CACHE_STORE":      "memory",
			"QUEUE_CONNECTION": "sync",
		}),
	})
	if !errors.Is(err, pdf.ErrInvalidConfig) {
		t.Fatalf("expected boot failure wrapping ErrInvalidConfig, got %v", err)
	}

	// 3. Concurrent Factory usage with shared MemoryResourceResolver is race-free.
	mem := pdf.NewMemoryResourceResolver()
	mem.Insert("theme.css", []byte("p { color: #123456; }"))
	sharedCfg := laravelpdf.DefaultConfig()
	sharedCfg.Resolver = mem
	sharedCfg.Chroot = []string{"/nonexistent-a"}
	factory := laravelpdf.NewFactory(sharedCfg)
	// Mutating caller slice after NewFactory must not affect factory config.
	sharedCfg.Chroot[0] = "/mutated"
	if got := factory.Config().Chroot[0]; got != "/nonexistent-a" {
		t.Fatalf("factory config aliased caller slice: got %q", got)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			d := factory.LoadHTML(fmt.Sprintf(`<link rel="stylesheet" href="theme.css"><p>Worker %d</p>`, id))
			if id%2 == 0 {
				d.SetPaperNamed("letter", pdf.OrientationLandscape)
			}
			out, err := d.OutputWithOptions(pdf.OutputOptions{Compress: false})
			if err != nil {
				errCh <- err
				return
			}
			if !bytes.Contains(out, []byte(fmt.Sprintf("Worker %d", id))) {
				errCh <- fmt.Errorf("worker %d output missing its text", id)
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent factory error: %v", err)
	}
}
