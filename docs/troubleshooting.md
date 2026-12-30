# Troubleshooting

Diagnose `pdf.Err*` sentinels, blocked assets, paper-size mismatches, font fallbacks, metadata precedence, and quota failures in `laravel-go-pdf`.

## Sentinel errors reference

Match error categories with `errors.Is(err, pdf.Err...)`, and unwrap `*pdf.Error` with `errors.As` to inspect `Message`, `Cause`, or `Diagnostics`:

| Sentinel | Trigger | Typical fix |
| --- | --- | --- |
| `pdf.ErrNoSourceLoaded` | Calling `Render()`, `Output()`, `Save*()`, `Download()`, or `Stream()` before loading HTML, a file, or a view. | Call `LoadHTML`, `LoadHTMLBytes`, `LoadFile`, `LoadView`, or `Replace*` first. |
| `pdf.ErrInvalidConfig` | Invalid orientation, media type, non-positive/NaN `DPI` or `FontHeightRatio`, inverted/non-finite `PaperRect`, unknown `SetOption` key, or unknown `AddInfo` key. | Validate inputs with `laravelpdf.TryNewPdfWithConfig` and check `PDF_*` environment values. |
| `pdf.ErrInvalidFilename` | Empty filename (in `ValidateFilename`), `.`, `..`, `/`, `\`, or any control character (`\r`, `\n`, `\0`) passed to `Download`, `Stream`, or `ValidateFilename`. | Sanitize user-derived names or pass `""` to `Download`/`Stream` to default to `document.pdf`. |
| `pdf.ErrUnsupportedEncoding` | Unrecognized charset label in `LoadHTMLBytes`, or non-UTF-8 file in `LoadFile`. | Pass a standard encoding label (such as `"ISO-8859-1"` or `"UTF-8"`) or decode to UTF-8 first. |
| `pdf.ErrUnsupported` | Requesting RC4 or AES-128, enabling `enable_php`, disabling `enable_html5_parser`, or setting a non-native `pdf_backend`. | Remove the unsupported option; see [Migrating from PHP](migrating-from-php.md). |
| `pdf.ErrResourceDenied` | Top-level `LoadFile` outside `Chroot` or empty `Chroot`, disallowed URI scheme, or blocked remote URL. | Configure `PDF_CHROOT` / `Config.Chroot`, or attach a custom `pdf.ResourceResolver` for remote URLs. |
| `pdf.ErrLimitExceeded` | HTML size, nesting depth, nodes, CSS rules, SVG nodes/dims/paths, image bytes, asset requests, pages, draw ops, table size, or output bytes exceeded `pdf.ResourceLimits`. | Reduce input size or raise the specific `ResourceLimits` field via `doc.UpdateOptions`. |
| `pdf.ErrIO` | Filesystem or Laravel storage disk write/read failure in `Save`, `SaveContext`, or `SaveToDisk`. | Check destination directory permissions and Laravel storage disk configuration. |
| `pdf.ErrWarnings` | One or more recoverable `pdf.Diagnostic` items were recorded while `ShowWarnings = true`. | Unwrap `*pdf.Error` to inspect `Diagnostics`, fix the missing asset/font, or disable `ShowWarnings`. |
| `pdf.ErrView` | Laravel view engine (`view.Render`) or custom `ViewRenderer` returned an error. | Check the view name, registered view filesystem, and template variables. |
| `pdf.ErrRender` | Invalid base64 in a `data:` URI or an internal layout/PDF serialization failure. | Verify `data:` URI payloads and inspect the error message. |

## Common symptoms and fixes

### Local stylesheets, images, CSS backgrounds, or `LoadFile` fail with `pdf.ErrResourceDenied`

- **Cause:** `Chroot` is empty by default (denying all local reads), the resolved path escapes `Chroot` via `..` or a symlink, or the file sits in a sibling directory whose name shares a string prefix (for example `/srv/app-assets` when `Chroot` is `/srv/app`).
- **Fix:** Add the canonical asset root directory to `PDF_CHROOT` or `Config.Chroot` and set `SetBasePath` (or `PDF_PUBLIC_PATH`) when HTML uses relative asset URLs. Keep symlinks pointing inside the same root, or use `pdf.MemoryResourceResolver` for static assets embedded in your binary.

### CSS `background-image` does not appear (or triggers `pdf.ErrWarnings`)

- **Cause:** Four common reasons:
  1. The URL was blocked by an empty `Chroot`, a path outside `Chroot`, or the offline built-in resolver (`https://...` without a custom `pdf.ResourceResolver`), or the image failed decoding. The engine keeps the fallback `background-color` and foreground content and records a `pdf.DiagnosticResource` diagnostic (which fails with `pdf.ErrWarnings` when `ShowWarnings = true`).
  2. The declaration used unsupported syntax (multiple comma-separated layers, CSS gradients, `background-attachment`, `background-clip`, or `background-origin`), so the declaration was ignored.
  3. A tile-grid safety cap skipped the background silently (no diagnostic emitted): either a resolved tile dimension was `< 0.01 pt`, or the grid exceeded **4,096 tiles per box fragment** or **16,384 tiles across the document**.
  4. The element had zero width or height (for example an empty banner `<div>` without an explicit `height`).
- **Fix:** Inspect `doc.Diagnostics()` for `pdf.DiagnosticResource`; add local roots to `PDF_CHROOT` or bundle static art in `pdf.MemoryResourceResolver`; use a single `url(...)` layer; raise `background-size` or switch to `no-repeat` when tiling a tiny image across a large box; and set an explicit height on empty banner boxes.

### A `background` shorthand wipes out an earlier `background-image`, repeat, or size

- **Cause:** Following CSS rules, a valid `background` shorthand (for example `background: #ffffff;`) resets every omitted longhand property to its default (`background-image: none`, `background-repeat: repeat`, `background-position: 0% 0%`, `background-size: auto auto`).
- **Fix:** Place the `background` shorthand before longhand overrides, or set `background-color` when you only want to change the fallback color without clearing `background-image`.

### Page size switches from A4 to US Letter unexpectedly

- **Cause:** The root `pdf` package (`pdf.NewDocument()`) defaults to US Letter (`612 × 792 pt`), whereas `laravelpdf.NewPdf()` defaults to A4 (`595.28 × 841.89 pt`). Calling `doc.SetOptions(overrides, false)` also resets to core `pdf.DefaultEngineOptions()` (US Letter).
- **Fix:** Pass `mergeWithDefaults = true` to `doc.SetOptions(overrides, true)` to keep your `laravelpdf.Config` defaults, or set `doc.SetPaperNamed("a4", pdf.OrientationPortrait)` / CSS `@page { size: A4; }` explicitly.

### Remote `https://` images fail even with `PDF_ENABLE_REMOTE=true`

- **Cause:** Two separate safeguards apply:
  1. The built-in `pdf.LocalResourceResolver` never performs outbound HTTP(S) network I/O.
  2. Even with a custom `pdf.ResourceResolver`, `pdf.ValidateRemoteURLWithAddresses` rejects empty `AllowedRemoteHosts`, non-80/443 ports, URL credentials, failed DNS lookups, and any private/loopback/link-local/special IP address (including `127.0.0.1` and `169.254.169.254`).
- **Fix:** Set `PDF_ALLOWED_REMOTE_HOSTS` to the exact public asset hostnames, implement `pdf.ResourceResolver` using `pdf.ValidateRemoteURLWithAddresses`, and attach it with `doc.SetResolver(...)`. See [Security and resource limits](security.md#remote-assets-and-ssrf-protection).

### Unicode characters are missing or fall back to Base 14 fonts

- **Cause:** Built-in PDF Base 14 fonts (`Helvetica`, `Times-Roman`, `Courier`) only cover WinAnsi (`cp1252`). Alternatively, a supplied `.ttf` font had a missing, truncated, or restricted OS/2 `fsType` table, causing the engine to refuse embedding and record a `pdf.DiagnosticFont` warning.
- **Fix:** Register a permissive TrueType font covering your character set via `doc.RegisterFont(...)`, `PDF_FONT_DIRS`, or `@font-face`, and check `doc.Diagnostics()` for `pdf.DiagnosticFont` or `pdf.DiagnosticMissingGlyph`.

### `AddInfo("Title", ...)` is overwritten by the HTML `<title>` tag

- **Cause:** Matching PHP behavior, `Render()` applies HTML `<title>` and `<meta name="author|description|keywords">` tags on top of metadata supplied before rendering.
- **Fix:** Call `doc.Render()` first, then call `doc.AddInfo("Title", "Override")` before `doc.Output()` (or omit `<title>` from the HTML template).

### `Download()` or `Stream()` returns `pdf.ErrInvalidFilename`

- **Cause:** The filename is `.`, `..`, contains `/` or `\`, or contains control characters such as `\r`, `\n`, or `\0`. Unlike PHP, `laravel-go-pdf` rejects control characters instead of percent-encoding them.
- **Fix:** Pass only a bare filename (no directory segments) with control characters stripped, or pass `""` to default to `"document.pdf"`.

### `Output()` fails with `pdf.ErrWarnings` on a missing image or background

- **Cause:** `PDF_SHOW_WARNINGS=true` or `doc.SetWarnings(true)` escalates any recoverable diagnostic (such as a missing optional `<img>`, a blocked or corrupt CSS `background-image`, or a denied stylesheet) into `pdf.ErrWarnings`.
- **Fix:** Unwrap `*pdf.Error` with `errors.As` to inspect `pdfErr.Diagnostics`, fix the underlying path/`Chroot`/font, or keep `ShowWarnings = false` if partial fallback rendering is acceptable.

### Application boot fails after adding `laravelpdf.New()`

- **Cause:** `laravelpdf.Package.Register` validates `PDF_*` environment variables and `Config.ToEngineOptions()` eagerly. An invalid `PDF_PAPER_ORIENTATION` (must be `portrait` or `landscape`), invalid `PDF_MEDIA_TYPE` (`screen` or `print`), or non-positive `PDF_DPI` / `PDF_FONT_HEIGHT_RATIO` aborts `laravel.New`.
- **Fix:** Check the boot error message and fix the offending `PDF_*` environment variable or configure callback.

### `pdf.ErrLimitExceeded` on large reports or high-resolution images

- **Cause:** One of the conservative defaults in `pdf.ResourceLimits` was reached (for example `MaxDecodedImageBytes = 64 MiB` across all images, `MaxAssetRequests = 128`, `MaxDrawOps = 500,000`, or `MaxOutputBytes = 64 MiB`). Note that image memory is budgeted before pixel decoding from image headers.
- **Fix:** Downscale oversized images before embedding or raise only the specific field you need via `doc.UpdateOptions` for trusted internal reports.

## Next steps

- Review chroot, remote-fetch, and resource limit defaults in [Security and resource limits](security.md).
- Compare PHP behavior and traps in [Migrating from PHP](migrating-from-php.md).
- Copy tested rendering workflows from the [Cookbook](cookbook.md).
