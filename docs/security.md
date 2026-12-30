# Security and resource limits

Review trust boundaries, `Chroot` confinement, SSRF-safe remote URL validation, `ResourceLimits` quotas, and fail-closed policies in `laravel-go-pdf`.

## Trust boundaries

`laravel-go-pdf` treats the following inputs as **untrusted or semi-trusted**:

- HTML strings and raw HTML byte streams
- Inline CSS, `<link rel="stylesheet">`, and `@import` rules
- Inline `<svg>` and external SVG, PNG, JPEG, and `data:` URI assets
- TrueType font files
- Filenames passed to `Download` and `Stream`

The following values are **trusted application configuration** and must never be populated from untrusted user input:

- `laravelpdf.Config` and `pdf.EngineOptions` (`Chroot`, `FontDirs`, `AllowedRemoteHosts`, `EnableRemote`, `Limits`)
- Laravel view template names passed to `LoadView`
- Output paths and disk names passed to `Save`, `SaveContext`, and `SaveToDisk`

Both `pdf` and `laravelpdf` are pure Go with zero cgo.

## Local filesystem confinement (`Chroot`)

Local reads for `LoadFile`, `<link rel="stylesheet">`, `@import`, `<img src>`, CSS background URLs, and `@font-face` all share `pdf.ReadConfinedFile`:

- **Default deny:** When `options.Chroot` is empty (the default), every local filesystem read fails with `pdf.ErrResourceDenied`.
- **Handle-relative opens (`os.OpenRoot`):** `ReadConfinedFile` opens each configured root directory via Go's `os.OpenRoot` and resolves relative paths beneath that directory handle, stopping `..` path traversal, symlink escapes pointing outside the root, sibling directory prefix collisions (`/srv/app-secret` vs `/srv/app`), and validate-then-open (TOCTOU) symlink races.
- **Regular files only:** On Unix, opens pass `O_NONBLOCK` and verify `info.Mode().IsRegular()` before reading, rejecting directories, FIFOs, sockets, and device nodes without blocking a goroutine.
- **Bounded reads:** Every local file read checks both file metadata length and actual bytes read against `Limits.MaxAssetBytes` using `io.LimitReader`.
- **No implicit vendor roots:** Unlike PHP setups that read bundled engine directories implicitly, the Go renderer reads only paths inside your configured `Chroot` or `FontDirs`.

`pdf.VerifyConfinedPath` is a path-query helper only; never use it to authorize a separate `os.ReadFile` call. Always use `pdf.ReadConfinedFile` when opening confined files directly.

For static application assets that do not need filesystem access at all, attach a `*pdf.MemoryResourceResolver` via `doc.SetResolver(assets)`.

## Remote assets and SSRF protection

The built-in `pdf.LocalResourceResolver` and `pdf.MemoryResourceResolver` are **offline by default** and never open outbound HTTP(S) connections or perform DNS lookups. Setting `EnableRemote = true` or configuring `HTTPContext` alone does not perform network requests; the built-in resolvers validate policy syntax and return `pdf.ErrResourceDenied`.

To allow controlled remote asset fetching, implement `pdf.ResourceResolver` and validate every URL with `pdf.ValidateRemoteURLWithAddressesContext` (or `pdf.ValidateRemoteURLWithAddresses`):

```go
type AllowlistedHTTPResolver struct{}

func (AllowlistedHTTPResolver) Resolve(reference string, base pdf.BaseContext, options *pdf.EngineOptions) (pdf.ResolvedResource, error) {
	u, addrs, err := pdf.ValidateRemoteURLWithAddresses(reference, options)
	if err != nil {
		return pdf.ResolvedResource{}, err
	}

	// Connect ONLY to an endpoint in addrs (via net.Dialer.DialContext in a custom
	// http.Transport) while preserving u.Hostname() for the HTTP Host header and TLS SNI.
	// Do not let http.Client re-resolve DNS. Respect base.HTTPContext.Timeout and
	// base.HTTPContext.MaxRedirects (default 0), revalidate every redirect target,
	// and cap response bytes at options.Limits.MaxAssetBytes.
	_, _ = u, addrs
	return pdf.ResolvedResource{}, &pdf.Error{
		Kind:    pdf.ErrResourceDenied,
		Message: "wire your pinned HTTP client here",
	}
}
```

### What `ValidateRemoteURLWithAddresses` enforces

1. `options.EnableRemote` must be `true`.
2. `options.AllowedRemoteHosts` must be non-empty, and the URL host must match an entry case-insensitively.
3. Only `http` and `https` schemes on ports `80` and `443` are accepted.
4. Embedded URL credentials (`user:pass@host`) are rejected.
5. DNS resolution fails closed when lookup fails or returns no addresses.
6. Every resolved IP must pass `pdf.IsPublicIP`, which rejects loopback (`127.0.0.0/8`, `::1`), RFC 1918 private networks (`10/8`, `172.16/12`, `192.168/16`), CGNAT (`100.64/10`), link-local / cloud metadata (`169.254/16`, `fe80::/10`), IPv6 ULA (`fc00::/7`), IPv4-mapped IPv6 (`::ffff:0:0/96`), multicast, documentation, benchmarking, and reserved ranges.

### What your custom resolver must still enforce

- **Pin the validated socket address:** Dial a returned `netip.AddrPort` inside a custom `http.Transport.DialContext` instead of letting `http.Client` perform a second DNS lookup (prevents DNS rebinding).
- **Disable or revalidate redirects:** `HTTPContext.MaxRedirects` defaults to `0`. If you allow redirects, revalidate every `Location` URL through `ValidateRemoteURLWithAddresses` inside `http.Client.CheckRedirect` before following it.
- **Bound time and body size:** Apply `base.HTTPContext.Timeout` and wrap `resp.Body` in `io.LimitReader(resp.Body, int64(options.Limits.MaxAssetBytes)+1)`.
- **No ambient credentials:** Never attach session cookies, bearer tokens, or internal authorization headers to renderer fetches.

## Resource quotas (`ResourceLimits`)

`pdf.ResourceLimits` bounds CPU, memory, and parser amplification during construction and before pixel decoding. Any breach returns an error matching `pdf.ErrLimitExceeded` rather than truncating output silently.

| Field | Default | Enforced against |
| --- | --- | --- |
| `MaxHTMLBytes` | `16 MiB` | Source HTML input length. |
| `MaxNestingDepth` | `128` | DOM nesting depth (hard ceiling `256`; SVG XML depth capped at `min(MaxNestingDepth, 64)`). |
| `MaxHTMLNodes` | `100,000` | Total HTML nodes during tree construction. |
| `MaxHTMLAttributes` | `128` | Attributes per HTML element. |
| `MaxHTMLPayloadBytes` | `16 MiB` | Combined HTML text and attribute bytes. |
| `MaxCSSBytes` | `16 MiB` | Combined CSS source bytes across inline and external sheets. |
| `MaxCSSRules` | `10,000` | Combined CSS rules across all loaded sheets. |
| `MaxCSSDepth` | `32` | Nested CSS blocks including nested `@media` rules (hard ceiling `64`). |
| `MaxAssetRequests` | `128` | External, local, `data:`, stylesheet `@import`, CSS background URL, and `@font-face` loads per document. |
| `MaxAssetBytes` | `8 MiB` | Maximum raw bytes per compressed image, stylesheet, font, SVG, or `data:` URI. |
| `MaxDecodedImageBytes` | `64 MiB` | Aggregate decoded image memory, checked from image headers (`image.DecodeConfig`) before full pixel decoding. |
| `MaxSVGNodes` | `50,000` | XML elements in one SVG. |
| `MaxSVGDim` | `100,000` | Maximum SVG intrinsic width/height or `viewBox` dimension. |
| `MaxPathOps` | `100,000` | Total path operations across shapes in one SVG. |
| `MaxPages` | `10,000` | Output PDF page count. |
| `MaxDrawOps` | `500,000` | Total drawing operations across the document, including each placed SVG's path ops. |
| `MaxOutputBytes` | `64 MiB` | Laid-out text bytes, aggregate unencoded page streams, and final serialized PDF bytes. |
| `MaxFontDirEntries` | `128` | Total directory entries inspected across `FontDirs`. |
| `MaxFontDirBytes` | `32 MiB` | Aggregate bytes of loaded font files across `FontDirs`. |

Table layout also caps individual `colspan`, `rowspan`, and `<col span>` values at `128`, table columns at `1,024`, and expanded table cell area at `100,000`.

Tune quotas per document for untrusted inputs:

```go
doc := laravelpdf.LoadHTML("<p>User content</p>")
doc.UpdateOptions(func(o *pdf.EngineOptions) {
	o.Limits.MaxPages = 25
	o.Limits.MaxAssetRequests = 16
	o.Limits.MaxOutputBytes = 8 * 1024 * 1024
})
```

### CSS background-image and tile limits

CSS `background-image` and `background: url(...)` share the `ResourceResolver`, `Chroot`, `EnableRemote`, `AllowedRemoteHosts`, asset cache, and image/SVG budgets (`MaxAssetRequests`, `MaxAssetBytes`, `MaxDecodedImageBytes`, `MaxSVGNodes`, `MaxSVGDim`, `MaxPathOps`, `MaxDrawOps`) with `<img>`. A missing, blocked, or corrupt background leaves the fallback `background-color` and foreground content intact and records a `pdf.DiagnosticResource` diagnostic (which fails with `pdf.ErrWarnings` when `ShowWarnings = true`). Exceeding a `ResourceLimits` quota fails immediately with `pdf.ErrLimitExceeded`.

To stop tile bombs, a background image is skipped before emitting paint operations (without recording a diagnostic, keeping `background-color` and foreground content intact) when either resolved tile dimension is below `0.01 pt` or when the full tile grid would exceed **4,096 tiles per box fragment** or **16,384 tiles across the document** (checked per grid before painting). Every painted tile still charges `MaxDrawOps`.

## Diagnostics and strict warning mode

Recoverable issues during rendering (missing or denied optional images/stylesheets, missing font glyphs, unreadable or restricted font OS/2 tables, unsupported CSS/SVG hints) are recorded as `pdf.Diagnostic` entries (`DiagnosticResource`, `DiagnosticMissingGlyph`, `DiagnosticLayout`, `DiagnosticFont`).

- With `ShowWarnings = false` (default), rendering still produces a PDF and you can inspect `doc.Diagnostics()` afterward.
- With `doc.SetWarnings(true)` (or `PDF_SHOW_WARNINGS=true`), any recorded diagnostic fails `Render()` / `Output()` with an error matching `pdf.ErrWarnings`. Unwrap `*pdf.Error` via `errors.As` to read `pdfErr.Diagnostics`.

## Active content, headers, and encryption

- **No embedded scripting:** `enable_php = true` returns `pdf.ErrUnsupported`. The PDF serializer never emits `/JavaScript` or `/Launch` actions, and external URI annotations permit only `http://`, `https://`, and `mailto:` link schemes.
- **No XXE or SVG scripts:** SVG XML parsing runs with `Strict: true` and `Entity: map[string]string{}` (rejecting custom DTD entity expansion and external entities) and ignores `<script>` and `<foreignObject>`.
- **Header-injection defense:** `Download` and `Stream` validate filenames via `pdf.ValidateFilename`, rejecting `\r`, `\n`, `\0`, `/`, `\`, empty names, `.`, and `..` with `pdf.ErrInvalidFilename`.
- Call `SetEncryption(userPassword, ownerPassword, []string{"print", "copy"})` before output.
  Use two different passwords, each 1–127 printable ASCII bytes. Keep the owner password private.
  The user password opens the file with the requested permissions. Reader software enforces
  permissions. They cannot prevent someone who can view the document from copying its contents.
- The permission names are `print` (low resolution), `print-high-resolution`, `modify`, `copy`,
  `annotate` (also `add`), `fill-forms`, `assemble`, and `accessibility` (always enabled).
  A nil list grants only accessibility. RC4 and AES-128 are unsupported.
- The encrypted file uses PDF 2.0 AES-256 revision 6. A failed request blocks output until
  replaced with a valid request, including after loading new HTML. Create a fresh document for
  plaintext output. Separate serializations use independent file keys. An unchanged document
  can return a cached copy of the same encrypted file.

## Reporting security issues

See [SECURITY.md](../SECURITY.md) for responsible vulnerability disclosure instructions and [design/threat-model.md](../design/threat-model.md) for the full threat model and fuzz targets.
