# Cookbook

Complete, tested recipes for invoices, bookmarked reports, CSS background banners, confined assets, SSRF-safe resolvers, views, and standalone core usage.

The recipes below are compiled and asserted in [`laravelpdf/cookbook_test.go`](../laravelpdf/cookbook_test.go) and [`security_test.go`](../security_test.go).

## 1. Multi-page invoice with `@page` page numbers and metadata

**Goal:** Render an A4 invoice with running top-right headers, `Page X of Y` footer counters, a repeating table header, and a post-render PDF `Title` override.

```go
func renderInvoice() ([]byte, error) {
	html := `
<!doctype html>
<html>
  <head>
    <title>Invoice 2026-0042</title>
    <meta name="author" content="Billing Service">
    <style>
      @page {
        size: A4 portrait;
        margin: 56pt 42pt 56pt 42pt;
        @top-right {
          content: "Invoice 2026-0042";
          font-size: 9pt;
          color: #555555;
        }
        @bottom-center {
          content: "Page " counter(page) " of " counter(pages);
          font-size: 9pt;
          color: #555555;
        }
      }
      body { font-family: sans-serif; font-size: 10pt; }
      table { width: 100%; border-collapse: collapse; }
      th, td { border: 1pt solid #cccccc; padding: 6pt; text-align: left; }
      .page-break { page-break-before: always; }
    </style>
  </head>
  <body>
    <h1>Invoice 2026-0042</h1>
    <p>Total due: &euro;1,250.00</p>
    <table>
      <thead>
        <tr><th>Item</th><th>Qty</th><th>Amount</th></tr>
      </thead>
      <tbody>
        <tr><td>Hosting cluster</td><td>1</td><td>&euro;800.00</td></tr>
        <tr><td>Backup storage</td><td>3</td><td>&euro;450.00</td></tr>
      </tbody>
    </table>
    <div class="page-break">
      <h2>Payment Terms</h2>
      <p>Net 30 days from invoice date.</p>
    </div>
  </body>
</html>`

	doc := laravelpdf.LoadHTML(html)
	doc.SetPaperNamed("a4", pdf.OrientationPortrait)
	if err := doc.AddInfo("Creator", "Billing Worker"); err != nil {
		return nil, err
	}

	res, err := doc.RenderResult(pdf.DefaultOutputOptions())
	if err != nil {
		return nil, err
	}
	if res.PageCount != 2 {
		return nil, fmt.Errorf("expected 2 pages, got %d", res.PageCount)
	}

	// Override HTML <title> after render without re-running layout.
	if err := doc.AddInfo("Title", "Invoice 2026-0042 (Final)"); err != nil {
		return nil, err
	}
	return doc.Output()
}
```

**How it works and pitfalls:**
- `@bottom-center` and `@top-right` sit inside the `56 pt` top and bottom `@page` margins; give top/bottom margins enough space so margin text does not collide with body content.
- HTML `<title>` and `<meta>` tags override `AddInfo` calls made *before* `Render()`. Call `AddInfo` *after* `Render()` or `RenderResult()` when you want Go code to override HTML metadata without triggering a second layout pass.

## 2. Report with heading bookmarks, inline SVG, and custom landscape paper

**Goal:** Build a compact landscape report with nested PDF viewer bookmarks from `<h1>` / `<h2>` headings and an inline `<svg>` bar chart.

```go
func renderOpsReport() ([]byte, error) {
	html := `
<h1>Operations Overview</h1>
<p>Quarterly uptime and throughput summary.</p>
<svg width="160" height="40" viewBox="0 0 160 40">
  <rect x="0" y="0" width="160" height="40" fill="#eef6ff"/>
  <rect x="8" y="10" width="120" height="20" fill="#2563eb"/>
</svg>
<h2>Service Latency</h2>
<p>Median response time stayed under 18 ms.</p>
<h1 style="page-break-before: always">Appendix</h1>
<p>Measurement methodology.</p>`

	doc := laravelpdf.LoadHTML(html)
	if err := doc.SetPaperRect([4]float64{0, 0, 420, 595}, pdf.OrientationLandscape); err != nil {
		return nil, err
	}
	doc.SetOutline(true)

	res, err := doc.RenderResult(pdf.DefaultOutputOptions())
	if err != nil {
		return nil, err
	}
	// res.PageCount == 2 and res.MediaBoxes[0].Array() == [4]float64{0, 0, 595, 420}
	return res.Bytes, nil
}
```

**How it works and pitfalls:**
- `SetOutline(true)` nests `<h2>` under the nearest preceding `<h1>` and records the exact rendered page and coordinates for each heading. Outlines are opt-in (`false` by default).
- `SetPaperRect` validates that coordinates are finite and strictly increasing (`x2 > x1`, `y2 > y1`), returning `pdf.ErrInvalidConfig` otherwise.

## 3. Confined local stylesheets, embedded fonts, in-memory assets, and strict warnings

**Goal:** Load an HTML file and its relative CSS inside an explicit `Chroot`, register a TrueType font for Unicode glyphs (`ČŁ€`), bundle in-memory stylesheets via `pdf.MemoryResourceResolver`, and escalate missing assets to errors.

```go
func renderWithAssets(assetsDir string, fontBytes []byte) ([]byte, error) {
	// 1. Confined local file + relative stylesheet + embedded Unicode font.
	cfg := laravelpdf.DefaultConfig()
	cfg.Chroot = []string{assetsDir}

	factory := laravelpdf.NewFactory(cfg)
	doc, err := factory.LoadFile(filepath.Join(assetsDir, "report.html"))
	if err != nil {
		return nil, err
	}
	doc.RegisterFont(pdf.FontRegistration{Family: "BrandSans", Data: fontBytes})
	out, err := doc.Output()
	if err != nil {
		return nil, err
	}

	// 2. Optional asset diagnostics vs strict mode.
	strict := laravelpdf.LoadHTML(`<p>Doc</p><img src="missing.png" alt="Logo">`)
	if _, err := strict.Output(); err != nil {
		return nil, err
	}
	// strict.Diagnostics() contains a pdf.DiagnosticResource entry.
	strict.SetWarnings(true)
	_, err = strict.Output() // errors.Is(err, pdf.ErrWarnings) == true

	// 3. In-memory assets without touching disk.
	mem := pdf.NewMemoryResourceResolver()
	mem.Insert("theme.css", []byte("p { color: #0b5394; }"))
	embedded := laravelpdf.LoadHTML(`<link rel="stylesheet" href="theme.css"><p>In memory</p>`)
	embedded.SetResolver(mem)
	if _, err := embedded.Output(); err != nil {
		return nil, err
	}
	return out, nil
}
```

**How it works and pitfalls:**
- Without `cfg.Chroot`, `LoadFile` fails immediately with `pdf.ErrResourceDenied`, and optional external `<link rel="stylesheet">` assets are denied and recorded as `pdf.DiagnosticResource` diagnostics (which escalate to `pdf.ErrWarnings` when `SetWarnings(true)` is enabled).
- `LoadFile` automatically uses the loaded file's parent directory as the base path for relative references unless an explicit `SetBasePath` or `PDF_PUBLIC_PATH` is set.
- `FontRegistration` embeds the font as PDF Type0 / CIDFontType2 with `/ToUnicode` so non-WinAnsi characters stay selectable and extractable.

## 4. SSRF-safe custom `ResourceResolver` and `ResourceLimits` budgets

**Goal:** Gate remote HTTP(S) references through `pdf.ValidateRemoteURLWithAddresses` so private, loopback, and unlisted hosts are rejected, and enforce explicit page budgets with `pdf.ResourceLimits`.

```go
type policyCheckedResolver struct{}

func (policyCheckedResolver) Resolve(reference string, base pdf.BaseContext, options *pdf.EngineOptions) (pdf.ResolvedResource, error) {
	u, addrs, err := pdf.ValidateRemoteURLWithAddresses(reference, options)
	if err != nil {
		return pdf.ResolvedResource{}, err
	}
	// In production: dial one of addrs directly via a custom http.Transport.DialContext,
	// preserve u.Hostname() for HTTP Host and TLS SNI, apply base.HTTPContext.Timeout,
	// enforce base.HTTPContext.MaxRedirects (revalidating each hop), and cap response
	// bytes at options.Limits.MaxAssetBytes.
	_, _ = u, addrs
	return pdf.ResolvedResource{}, &pdf.Error{
		Kind:    pdf.ErrResourceDenied,
		Message: "replace with pinned HTTP client fetch",
	}
}

func checkPolicyAndLimits() error {
	cfg := laravelpdf.DefaultConfig()
	cfg.EnableRemote = true
	cfg.AllowedRemoteHosts = []string{"127.0.0.1", "assets.example.invalid"}

	doc, err := laravelpdf.TryNewPdfWithConfig(cfg)
	if err != nil {
		return err
	}
	doc.SetHTTPContext(pdf.HTTPContextWithTimeout(3 * time.Second)).
		SetResolver(policyCheckedResolver{}).
		SetWarnings(true).
		ReplaceHTML(`<img src="http://127.0.0.1/internal.png">`)

	// Loopback is blocked even if mistakenly added to AllowedRemoteHosts.
	if _, err := doc.Output(); !errors.Is(err, pdf.ErrWarnings) {
		return fmt.Errorf("expected ErrWarnings, got %v", err)
	}

	bounded := laravelpdf.LoadHTML(`<p>Page 1</p><p style="page-break-before:always">Page 2</p><p style="page-break-before:always">Page 3</p>`)
	bounded.UpdateOptions(func(o *pdf.EngineOptions) { o.Limits.MaxPages = 2 })
	if _, err := bounded.Output(); !errors.Is(err, pdf.ErrLimitExceeded) {
		return fmt.Errorf("expected ErrLimitExceeded, got %v", err)
	}
	return nil
}
```

## 5. Laravel views, HTTP responses, and storage disks

**Goal:** Boot a Laravel for Go application with `laravelpdf.New()`, render a view with merge defaults, produce an RFC 8187 `Download` response, and save the PDF to a Laravel storage disk.

```go
func exportInvoice(r *web.Request) *web.Response {
	doc, err := laravelpdf.LoadViewWithMerge(
		r,
		"billing.invoice",
		map[string]any{"id": "2026-0042"},
		map[string]any{"id": "draft", "status": "final"},
	)
	if err != nil {
		return web.Fail(err)
	}

	// Save to the default configured disk (PDF_DISK) or an explicit disk name.
	if _, err := doc.SaveContext(r, "invoices/2026-0042.pdf", "public"); err != nil {
		return web.Fail(err)
	}

	// Attachment response with RFC 6266 + RFC 8187 UTF-8 filename and exact Content-Length.
	resp, err := doc.Download("Résumé 2026.pdf")
	if err != nil {
		return web.Fail(err)
	}
	return resp
}
```

**How it works and pitfalls:**
- `data` keys override matching keys in `mergeData`.
- `SaveContext` and `Download` reuse the cached rendered bytes on the same `*Pdf` instance so layout runs only once.

## 6. Custom `ViewRenderer` outside a booted Laravel app

**Goal:** Render named templates through your own `laravelpdf.ViewRenderer` implementation in a CLI tool, worker, or test without booting a full Laravel application.

```go
type simpleTemplateRenderer struct{}

func (simpleTemplateRenderer) RenderView(name string, data map[string]any) (string, error) {
	heading, _ := data["heading"].(string)
	status, _ := data["status"].(string)
	return fmt.Sprintf("<h1>%s</h1><p>Template: %s (%s)</p>",
		html.EscapeString(heading), html.EscapeString(name), html.EscapeString(status)), nil
}

func renderReleaseNotes() ([]byte, error) {
	factory := laravelpdf.NewFactory(laravelpdf.DefaultConfig())
	doc, err := factory.LoadViewWithRenderer(
		"notes.release",
		map[string]any{"heading": "Release Notes"},
		map[string]any{"heading": "Fallback", "status": "published"},
		simpleTemplateRenderer{},
	)
	if err != nil {
		return nil, err
	}
	doc.SetPaperNamed("a4", pdf.OrientationLandscape)

	// Other documents from the same factory keep the factory defaults.
	next := factory.Make()
	_ = next.PaperOrientation() // pdf.OrientationPortrait

	return doc.Output()
}
```

## 7. Standalone `pdf` package with legacy encoding and uncompressed output

**Goal:** Use `github.com/bowerbird-si/laravel-go-pdf` (`pdf.Document`) without `go.laravel.com`, decode `ISO-8859-1` HTML bytes, set multiple Info fields at once, and produce uncompressed PDF streams for inspection.

```go
func renderLegacyMenu() ([]byte, error) {
	// pdf.NewDocument() defaults to US Letter (612 x 792 pt).
	doc := pdf.NewDocument()
	if err := doc.LoadHTMLBytes([]byte("<p>Caf\xe9 menu</p>"), "ISO-8859-1"); err != nil {
		return nil, err
	}
	if err := doc.AddInfoMap(map[string]string{
		"Title":   "Menu",
		"Subject": "Seasonal items",
	}); err != nil {
		return nil, err
	}

	compressed, err := doc.Output()
	if err != nil {
		return nil, err
	}
	uncompressed, err := doc.OutputWithOptions(pdf.OutputOptions{Compress: false})
	if err != nil {
		return nil, err
	}
	_ = uncompressed // contains literal PDF operators without /FlateDecode

	// Unsupported features fail explicitly rather than degrading silently.
	if err := doc.SetEncryption("user", "owner", []string{"print"}); !errors.Is(err, pdf.ErrUnsupported) {
		return nil, fmt.Errorf("expected ErrUnsupported, got %v", err)
	}
	return compressed, nil
}
```

## 8. CSS background-image banner with confined assets and fallback

**Goal:** Paint a CSS `background` shorthand banner (`#e8eff5 url(banner.png) no-repeat center / cover`) from `pdf.MemoryResourceResolver`, and verify how blocked remote background URLs keep fallback color and foreground text while recording `pdf.DiagnosticResource`.

```go
func renderBanner(bannerPNG []byte) ([]byte, error) {
	assets := pdf.NewMemoryResourceResolver()
	assets.Insert("banner.png", bannerPNG)

	doc := laravelpdf.LoadHTML(`<div style="height: 80pt; background: #e8eff5 url(banner.png) no-repeat center / cover"><h1>Quarterly Report</h1></div>`)
	doc.SetResolver(assets)
	out, err := doc.Output()
	if err != nil {
		return nil, err
	}

	// Blocked remote background keeps fallback color and foreground text, recording a diagnostic.
	blocked := laravelpdf.LoadHTML(`<div style="height: 60pt; background: #e8eff5 url(https://example.invalid/banner.png) no-repeat">Fallback</div>`)
	if _, err := blocked.Output(); err != nil {
		return nil, err
	}
	blocked.SetWarnings(true)
	_, err = blocked.Output() // errors.Is(err, pdf.ErrWarnings) == true
	return out, nil
}
```
