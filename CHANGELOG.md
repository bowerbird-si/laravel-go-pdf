# Changelog

All notable changes to this package. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow the package standards'
versioning rules: while the version is `0.x`, a minor release may break, a patch never does.

## [Unreleased]

### Deprecated

- `Version` retains its current value. Read the module version from `runtime/debug.ReadBuildInfo` instead.

## [0.5.0] - 2026-12-30

### Changed

- **Breaking:** `SetEncryption` now writes PDF 2.0 with AES-256 revision 6. A rejected request blocks output.
- **Breaking:** `EnableFontSubsetting` now removes unused TrueType outlines where permitted.
- **Breaking:** Explicit `box-sizing` affects block layout.

### Migration from 0.4

Replace checks for `ErrUnsupported` with normal error handling on `SetEncryption`.
Supply two distinct nonempty printable ASCII passwords. Create a separate document for plaintext.
Keep `EnableFontSubsetting` false for full fonts. Remove `box-sizing` declarations to retain prior block sizing.

## [0.4.0] - 2026-12-30

### Changed

- **Breaking:** Preserve a line break after an ignored table start tag in `pre` or `listing`. Correct the exported `Version` constant to match the release.

### Migration from 0.3

Before, `<pre><caption>` followed by a newline and text placed the text on the first line. Now the text starts on the second line. Remove the stray table tag to keep the first-line layout. Update comparisons with the old `Version` value of `"0.1.0"` to use `"0.4.0"`.

## [0.3.0] - 2026-12-28

Requires `go.laravel.com` v0.7.0 (was v0.4.0).

### Changed

- **Breaking:** requires `go.laravel.com` v0.7.0 (was v0.4.0).

### Migration from 0.2

Before, your application's `go.mod` listed:

```go
require (
    github.com/bowerbird-si/laravel-go-pdf v0.2.0
    go.laravel.com v0.4.0
)
```

Update both dependencies:

```sh
go get go.laravel.com@v0.7.0 github.com/bowerbird-si/laravel-go-pdf@v0.3.0
go mod tidy
```

After, your `go.mod` should list:

```go
require (
    github.com/bowerbird-si/laravel-go-pdf v0.3.0
    go.laravel.com v0.7.0
)
```

No package API changes are needed.

## [0.2.0] - 2026-12-17

Requires `go.laravel.com` v0.4.0 (was v0.3.0).

### Changed

- **Breaking:** requires `go.laravel.com` v0.4.0 (was v0.3.0).

### Migration from 0.1

Before, your application's `go.mod` listed:

```go
require (
    github.com/bowerbird-si/laravel-go-pdf v0.1.0
    go.laravel.com v0.3.0
)
```

Update both dependencies:

```sh
go get go.laravel.com@v0.4.0 github.com/bowerbird-si/laravel-go-pdf@v0.2.0
go mod tidy
```

After, your `go.mod` should list:

```go
require (
    github.com/bowerbird-si/laravel-go-pdf v0.2.0
    go.laravel.com v0.4.0
)
```

No package API changes are needed.

## [0.1.0] - 2026-12-15

### Added

- Independent pure-Go HTML5, CSS 2.1, CSS Paged Media, PNG/JPEG, SVG 1.1, and TrueType to ISO 32000-1 PDF 1.7 engine (`github.com/bowerbird-si/laravel-go-pdf`) with zero cgo and only `golang.org/x/net` and `golang.org/x/text` (BSD-3-Clause) beyond the Go standard library.
- Paper geometry matching ISO 216/269/217, North American, envelope, and custom `[x1, y1, x2, y2]` sizes, CSS `@page` rules (`:first`, `:left`, `:right`), six page-margin boxes with `counter(page)` and `counter(pages)`, repeating table `<thead>` headers, inline and external `<svg>`, CSS `background-image: url(...)` / `background` shorthand, TrueType Type0/CIDFontType2 embedding with `/ToUnicode` CMaps, and opt-in heading bookmarks (`SetOutline(true)`).
- Laravel for Go v0.3.0 adapter (`github.com/bowerbird-si/laravel-go-pdf/laravelpdf`) with `Package` registration, eager `PDF_*` environment and `Config` validation, concurrent-safe `Factory`, `view.Render` integration, `storage.Disk` saving, and RFC 6266 / RFC 8187 `*web.Response` `Download` and `Stream` helpers.
- Fail-closed security controls: default-deny empty `Chroot` with `os.OpenRoot` handle-relative regular-file opens, offline built-in resolvers that never perform DNS or HTTP(S) I/O, `ValidateRemoteURLWithAddressesContext` / `IsPublicIP` SSRF validation for custom resolvers, strict OS/2 `fsType` font permission checks, header-injection-safe filename validation, explicit `ErrUnsupported` for `SetEncryption` and `enable_php`, and comprehensive `ResourceLimits` quotas across HTML, CSS, SVG, images, fonts, tiling, pagination, and output size.
- Conformance suite verifying all 119 shared PHP fixtures from `barryvdh/laravel-dompdf` v3.1.2 (38 abilities: 27 covered, 11 deliberately diverged, 0 planned), four Go fuzz targets, and full user documentation under `docs/`.
