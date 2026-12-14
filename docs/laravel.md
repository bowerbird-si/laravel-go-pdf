# Laravel integration

Wire `laravelpdf.Package`, `Factory`, Laravel views, RFC 8187 HTTP responses, and storage disk saving in Laravel for Go applications.

## Package registration and eager validation

Register `laravelpdf.New()` in `laravel.Options.Packages`:

```go
app, err := laravel.New(laravel.Options{
	Packages: []laravel.Package{
		laravelpdf.New(func(cfg *laravelpdf.Config) {
			cfg.Chroot = []string{"/srv/app/public"}
		}),
	},
})
```

During `Register`, `laravelpdf.Package` populates `Config` from `PDF_*` environment variables, runs each configure callback in order, and validates `Config.ToEngineOptions()`. Invalid settings (for example an unrecognized orientation, unsupported media type, or non-positive `PDF_DPI` / `PDF_FONT_HEIGHT_RATIO`) fail `laravel.New` eagerly rather than failing at request time.

When constructing a `*laravelpdf.Pdf` manually from a `Config`, prefer `laravelpdf.TryNewPdfWithConfig(cfg)` over `laravelpdf.NewPdfWithConfig(cfg)` so invalid settings return an error matching `pdf.ErrInvalidConfig` immediately instead of deferring the error until `ReplaceFile`, `Render`, or `Output`.

## Document isolation with `Factory`

Each rendered PDF holds mutable state (HTML source, paper overrides, base context, metadata, diagnostics, and cached bytes). Use `Factory` to mint an independent `*Pdf` per request while sharing one immutable `Config`:

```go
factory := laravelpdf.NewFactory(laravelpdf.DefaultConfig())

wide := factory.Make()
wide.SetPaperNamed("a4", pdf.OrientationLandscape)

next := factory.Make()
// next.PaperOrientation() == pdf.OrientationPortrait
```

Inside a booted Laravel request or command context, resolve the registered factory with `laravelpdf.FactoryFrom(ctx)` or mint a document directly with `laravelpdf.From(ctx)`.

Available factory constructors:

- `factory.Make()` — empty `*Pdf` using the factory's `Config`.
- `factory.LoadHTML(html)` — UTF-8 HTML string.
- `factory.LoadHTMLBytes(data, encoding)` — raw bytes decoded using an optional character encoding label (rejects unknown labels with `pdf.ErrUnsupportedEncoding`).
- `factory.LoadFile(path)` — local HTML file inside `Chroot` (no `file://` prefix required) or permitted URL through a custom resolver.
- `factory.LoadView(ctx, name, data)` — renders a registered Laravel view via `view.Render`.
- `factory.LoadViewWithMerge(ctx, name, data, mergeData)` — renders a view where keys in `data` override matching keys in `mergeData`.
- `factory.LoadViewWithRenderer(name, data, mergeData, renderer)` — renders through a custom `ViewRenderer` without requiring a booted Laravel view registry.

Package-level helpers (`laravelpdf.LoadHTML`, `laravelpdf.LoadHTMLFrom`, `laravelpdf.LoadHTMLBytes`, `laravelpdf.LoadFile`, `laravelpdf.LoadView`, `laravelpdf.LoadViewWithMerge`) mirror the PHP `Pdf` facade.

## Rendering Laravel views

`LoadView` and `LoadViewWithMerge` delegate to `go.laravel.com/view.Render`, so they work with standard Go HTML templates, `goblade`, or any view engine configured on `laravel.Options.Views`:

```go
route.Get("/invoices/{id}", func(r *web.Request) *web.Response {
	doc, err := laravelpdf.LoadViewWithMerge(
		r,
		"billing.invoice",
		map[string]any{"id": r.Param("id")},
		map[string]any{"id": "draft", "status": "final"},
	)
	if err != nil {
		return web.Fail(err)
	}
	resp, err := doc.Download("invoice.pdf")
	if err != nil {
		return web.Fail(err)
	}
	return resp
})
```

View errors surface as `pdf.ErrView` before any PDF parsing or layout runs. Always pass trusted application template names to `LoadView`; never pass user-supplied strings as template names.

### Standalone or custom view engines

Implement `laravelpdf.ViewRenderer` to render templates outside a booted Laravel app or bridge a custom template engine:

```go
type PlainRenderer struct{}

func (PlainRenderer) RenderView(name string, data map[string]any) (string, error) {
	heading, _ := data["heading"].(string)
	if heading == "" {
		heading = "Untitled"
	}
	return fmt.Sprintf("<h1>%s</h1><p>Template: %s</p>", html.EscapeString(heading), html.EscapeString(name)), nil
}
```

`LoadViewWithRenderer` and `ReplaceViewWithRenderer` merge `mergeData` under `data` before calling `RenderView`.

## HTTP responses: `Download` and `Stream`

Both response helpers render the PDF on demand and return HTTP `200 OK` `*web.Response` with `Content-Type: application/pdf`. If you pass an empty string `""` for the filename, both use `pdf.DefaultFilename` (`"document.pdf"`).

| Method | `Content-Disposition` | `Content-Length` | Typical use |
| --- | --- | --- | --- |
| `doc.Download("invoice.pdf")` | `attachment; ...` | Exact byte length | Prompt browser to save the PDF file. |
| `doc.Stream("invoice.pdf")` | `inline; ...` | Omitted | Display inline in the browser's PDF viewer. |

### Safe Unicode filenames (RFC 6266 and RFC 8187)

Both methods call `pdf.ContentDisposition` / `pdf.ValidateFilename`:

- Rejects empty names (when calling `ValidateFilename` directly), `.`, `..`, `/`, `\`, and all control characters (`\r`, `\n`, `\0`, etc.) with `pdf.ErrInvalidFilename`.
- Transliterates Latin accents into an ASCII `filename=` fallback, strips `%`, quotes and escapes characters outside HTTP token syntax, and falls back to `"document.pdf"` if stripping collapses the fallback to empty, `.`, or `..`.
- Appends `filename*=utf-8''...` percent-encoded per RFC 8187 whenever the original name differs from the ASCII fallback (for example `"Résumé 2026.pdf"` becomes `attachment; filename="Resume 2026.pdf"; filename*=utf-8''R%C3%A9sum%C3%A9%202026.pdf`).

## Saving to local paths and Laravel storage disks

Three save helpers render on demand and return `*Pdf` for chaining:

- `doc.Save(path)` — writes to a local filesystem path via `os.WriteFile`.
- `doc.SaveContext(ctx, path, diskName)` — writes to a Laravel storage disk via `storage.From(ctx).Disk(...).Put(...)` or falls back to the local filesystem, following PHP's precedence:
  1. Explicit non-empty `diskName` argument (for example `"s3"` or `"public"`).
  2. Configured default `Config.Disk` (`PDF_DISK`).
  3. Local filesystem path when neither is set.
- `doc.SaveToDisk(ctx, disk, path)` — writes directly to an existing `*storage.Disk` handle.

Storage or filesystem errors return `pdf.ErrIO`. Output destinations passed to `Save*` are controlled by your application and are separate from `Chroot` (which confines HTML input and asset reads).

## Runtime option overrides (`SetOption` and `SetOptions`)

You can mutate `pdf.EngineOptions` directly via `doc.UpdateOptions(func(o *pdf.EngineOptions) { ... })`, or use PHP-compatible string-keyed setters:

- `doc.SetOption(key, value)` patches one option in place (accepting snake_case keys and documented camelCase aliases such as `"dpi"`, `"default_font"` / `"defaultFont"`, `"default_media_type"` / `"defaultMediaType"`, `"enable_remote"` / `"isRemoteEnabled"`, `"allowed_remote_hosts"` / `"allowedRemoteHosts"`, `"chroot"`, `"font_dir"`, `"enable_outline"`, `"show_warnings"`, `"compress"`).
- `doc.SetOptions(overrides, true)` resets to the document's application defaults (`Config`) and applies `overrides`, discarding earlier per-document overrides.
- `doc.SetOptions(overrides, false)` resets to core `pdf.DefaultEngineOptions()` (which uses **US Letter**, not A4) before applying `overrides`.

Unknown option keys return `pdf.ErrInvalidConfig`. Disabling HTML5 parsing, enabling `enable_php`, or choosing a custom `pdf_backend` other than `"native"` or `"cpdf"` returns `pdf.ErrUnsupported`.
