# Migrating from PHP

Map `barryvdh/laravel-dompdf` v3.1.2 methods and `config/dompdf.php` keys to Go and review deliberate differences.

## Side-by-side example

In PHP (`barryvdh/laravel-dompdf`):

```php
use Barryvdh\DomPDF\Facade\Pdf;

$pdf = Pdf::loadView('billing.invoice', ['id' => '2026-0042'], ['status' => 'final'])
    ->setPaper('a4', 'portrait')
    ->addInfo(['Title' => 'Invoice 2026-0042']);

$pdf->save('invoices/2026-0042.pdf', 'public');
return $pdf->download('invoice-2026-0042.pdf');
```

In Go (`laravel-go-pdf`):

```go
func downloadInvoice(r *web.Request) *web.Response {
	doc, err := laravelpdf.LoadViewWithMerge(
		r,
		"billing.invoice",
		map[string]any{"id": "2026-0042"},
		map[string]any{"status": "final"},
	)
	if err != nil {
		return web.Fail(err)
	}
	doc.SetPaperNamed("a4", pdf.OrientationPortrait)
	if err := doc.AddInfo("Title", "Invoice 2026-0042"); err != nil {
		return web.Fail(err)
	}
	if _, err := doc.SaveContext(r, "invoices/2026-0042.pdf", "public"); err != nil {
		return web.Fail(err)
	}
	resp, err := doc.Download("invoice-2026-0042.pdf")
	if err != nil {
		return web.Fail(err)
	}
	return resp
}
```

## API mapping

| PHP (`barryvdh/laravel-dompdf`) | Go (`laravelpdf`) |
| --- | --- |
| `Pdf::loadHTML($html)` | `laravelpdf.LoadHTML(html)` or `factory.LoadHTML(html)` |
| `Pdf::loadHTML($bytes, $encoding)` | `laravelpdf.LoadHTMLBytes(bytes, encoding)` |
| `Pdf::loadFile($path)` | `factory.LoadFile(path)` or `laravelpdf.LoadFile(path)` |
| `Pdf::loadView($view, $data)` | `laravelpdf.LoadView(ctx, name, data)` or `factory.LoadView(ctx, name, data)` |
| `Pdf::loadView($view, $data, $mergeData)` | `laravelpdf.LoadViewWithMerge(ctx, name, data, mergeData)` |
| `app('dompdf.wrapper')` | `laravelpdf.From(ctx)` or `laravelpdf.FactoryFrom(ctx).Make()` |
| `$pdf->setPaper('a4', 'landscape')` | `doc.SetPaperNamed("a4", pdf.OrientationLandscape)` |
| `$pdf->setPaper([0, 0, 300, 400])` | `doc.SetPaperRect([4]float64{0, 0, 300, 400}, pdf.OrientationPortrait)` |
| `$pdf->setOption('dpi', 120)` | `doc.SetOption("dpi", 120)` |
| `$pdf->setOptions($opts, $merge)` | `doc.SetOptions(opts, merge)` |
| `$pdf->setBaseHost($host)` | `doc.SetBaseHost(host)` |
| `$pdf->setBasePath($path)` | `doc.SetBasePath(path)` |
| `$pdf->setProtocol($proto)` | `doc.SetProtocol(proto)` |
| `$pdf->setHttpContext($ctx)` | `doc.SetHTTPContext(pdf.HTTPContextWithTimeout(d))` |
| `$pdf->setWarnings(true)` | `doc.SetWarnings(true)` |
| `$pdf->addInfo(['Title' => '...'])` | `doc.AddInfo("Title", "...")` or `doc.AddInfoMap(fields)` |
| `$pdf->render()` | `doc.Render()` |
| `$pdf->output()` | `doc.Output()` |
| `$pdf->output(['compress' => 0])` | `doc.OutputWithOptions(pdf.OutputOptions{Compress: false})` |
| `$pdf->save($path)` | `doc.Save(path)` |
| `$pdf->save($path, $disk)` | `doc.SaveContext(ctx, path, disk)` or `doc.SaveToDisk(ctx, disk, path)` |
| `$pdf->download('report.pdf')` | `doc.Download("report.pdf")` |
| `$pdf->stream('report.pdf')` | `doc.Stream("report.pdf")` |
| `$pdf->setEncryption(...)` | Returns `pdf.ErrUnsupported` |
| `$pdf->getDomPDF()` | Not provided; use typed `Pdf` / `pdf.Document` APIs directly |

## Configuration mapping (`config/dompdf.php` -> `laravelpdf.Config`)

Instead of publishing `config/dompdf.php` or setting legacy `DOMPDF_*` defines, register `laravelpdf.New()` and configure `PDF_*` environment variables (or configure `laravelpdf.Config` in code):

| `config/dompdf.php` key | `laravelpdf.Config` field | Environment variable | Default |
| --- | --- | --- | --- |
| `show_warnings` | `ShowWarnings` | `PDF_SHOW_WARNINGS` | `false` |
| `public_path` | `PublicPath` | `PDF_PUBLIC_PATH` | `""` |
| `convert_entities` | `ConvertEntities` | `PDF_CONVERT_ENTITIES` | `true` |
| `disk` | `Disk` | `PDF_DISK` | `""` |
| `options.default_paper_size` | `DefaultPaperSize` | `PDF_PAPER_SIZE` | `"a4"` |
| `options.default_paper_orientation` | `DefaultPaperOrientation` | `PDF_PAPER_ORIENTATION` | `"portrait"` |
| `options.default_font` | `DefaultFont` | `PDF_DEFAULT_FONT` | `"serif"` |
| `options.default_media_type` | `DefaultMediaType` | `PDF_MEDIA_TYPE` | `"screen"` |
| `options.dpi` | `DPI` | `PDF_DPI` | `96.0` |
| `options.font_height_ratio` | `FontHeightRatio` | `PDF_FONT_HEIGHT_RATIO` | `1.1` |
| `options.enable_font_subsetting` | `EnableFontSubsetting` | `PDF_FONT_SUBSETTING` | `false` |
| `options.enable_remote` | `EnableRemote` | `PDF_ENABLE_REMOTE` | `false` |
| `options.allowed_remote_hosts` | `AllowedRemoteHosts` | `PDF_ALLOWED_REMOTE_HOSTS` | empty |
| `options.chroot` | `Chroot` | `PDF_CHROOT` | empty (denies all local reads) |
| `options.font_dir` | `FontDirs` | `PDF_FONT_DIRS` | empty |
| *(Go/Rust extension)* | `EnableOutline` | `PDF_ENABLE_OUTLINE` | `false` |

`options.temp_dir`, `options.font_cache`, and `options.log_output_file` are accepted by `SetOption` for compatibility, but the Go engine renders in memory and returns structured `pdf.Diagnostic` values rather than writing temp or log files.

## Intentional differences from PHP

Every diverged ability is also tracked in [`parity.toml`](../parity.toml) alongside the 119 PHP fixtures.

- **Encryption (`SetEncryption`):** Only PDF 2.0 AES-256 revision 6 is available. See [passwords and permissions](security.md#active-content-headers-and-encryption).
- **Embedded scripting (`enable_php`, `enable_javascript`):** Setting `enable_php` to `true` returns `pdf.ErrUnsupported`. `enable_javascript` is accepted as a boolean for config compatibility, but the serializer never emits PDF `/JavaScript` or `/Launch` actions.
- **Engine escape hatches and PDF/A:** `getDomPDF()`, PHP DOM/canvas/event callbacks, custom PHP `pdf_backend` classes, and PDF/A conformance mode are not exposed. Unencrypted files use PDF 1.7.
- **CSS background images and tiling:** Single `url(...)` layers, `background` shorthand, `background-repeat`, `background-position`, `background-size` (`cover`, `contain`, lengths, percentages, `auto`), and box clipping match the conformance suite. Intentionally diverged: degenerate tiles (`< 0.01 pt`) and tile grids exceeding **4,096 tiles per box fragment** or **16,384 tiles across the document** are skipped silently (keeping `background-color` and foreground content intact) to bound PDF size and render time; multiple comma-separated layers, CSS gradients, `background-attachment`, `background-clip`, and `background-origin` are unsupported and ignored without overriding earlier supported declarations. See [CSS background-image and tile limits](security.md#css-background-image-and-tile-limits).
- **Stricter local `Chroot` default:** An empty `Chroot` denies every local read (`LoadFile`, external CSS, images, and `@font-face`). Configure `PDF_CHROOT` explicitly; see [Security and resource limits](security.md#local-filesystem-confinement-chroot).
- **Offline built-in resolver for remote HTTP(S):** Enabling `EnableRemote` does not make the built-in resolver open outbound connections. Supply a custom `pdf.ResourceResolver` backed by `pdf.ValidateRemoteURLWithAddresses` with a non-empty `AllowedRemoteHosts` list, pinned public socket addresses, and timeout/redirect/byte limits.
- **Filename control characters:** `Download` and `Stream` reject control characters such as `\r`, `\n`, and `\0` with `pdf.ErrInvalidFilename` rather than percent-encoding them.
- **Legacy defines:** `DOMPDF_*` compatibility constants are not read. Use typed `laravelpdf.Config` and `PDF_*` environment variables, validated eagerly during `laravel.New` or `TryNewPdfWithConfig`.
- **Font subsetting:** Set `EnableFontSubsetting` to keep only used outlines and their composite components. Glyph IDs and the Unicode map stay intact. The writer embeds the full permitted font when its licence forbids subsetting or the tables cannot be subset, including variable and colour fonts.
- **Block layout:** Explicit `box-sizing: border-box` includes padding and borders in the declared block width and height. Use `content-box` to size the content alone. Rounded corners, group opacity and multiple background layers are unsupported.
- **Plain local paths in `LoadFile`:** Unlike the pinned PHP wrapper when no protocol is set, `LoadFile` accepts plain confined local paths inside `Chroot` without requiring a `file://` prefix.
- **Paper geometry improvements:** Both `statement` and `half-letter` resolve to `396 × 612 pt` (PHP falls back to Letter for `statement`), and non-zero-origin landscape rectangles rotate around their retained lower-left origin `(x1, y1)`.
- **Standards extensions:** Adds CSS `@page` margin boxes with `counter(page)` and `counter(pages)`, inline `<svg>` vector rendering, and opt-in heading-based PDF outlines (`SetOutline(true)`). See [Layout and styling](layout-and-styling.md).

## Common migration traps

1. **`SetOptions(..., false)` switches A4 back to Letter:** Just like PHP, replacing options without `mergeWithDefaults = true` resets defaults to the core engine's Letter paper size. Pass `true` to preserve `laravelpdf.Config` defaults.
2. **Pre-render vs post-render `AddInfo`:** Calling `AddInfo("Title", ...)` before `Render()` is overridden if the HTML contains `<title>`. Call `AddInfo` after `Render()` to force an override.
3. **Relative assets require both `Chroot` and base path:** Setting `SetBasePath` (or `PDF_PUBLIC_PATH`) controls URL resolution only; it does not grant permission. Also include that directory in `PDF_CHROOT`.

## Next steps

- Review CSS Paged Media, `@page` margin boxes, and fonts in [Layout and styling](layout-and-styling.md).
- Configure `laravelpdf.New()`, storage disks, and HTTP responses in [Laravel integration](laravel.md).
- Copy tested rendering workflows from the [Cookbook](cookbook.md) or diagnose errors in [Troubleshooting](troubleshooting.md).
