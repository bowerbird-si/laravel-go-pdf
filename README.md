# laravel-go-pdf

<!-- kit:badges -->
[![CI](https://img.shields.io/github/actions/workflow/status/bowerbird-si/laravel-go-pdf/ci.yml?branch=main&style=flat&logo=githubactions&logoColor=white&label=CI)](https://github.com/bowerbird-si/laravel-go-pdf/actions/workflows/ci.yml) [![status: alpha](https://img.shields.io/badge/status-alpha-orange?style=flat)](#status-and-licence) [![Go reference](https://img.shields.io/badge/pkg.go.dev-reference-blue?style=flat&logo=go)](https://pkg.go.dev/github.com/bowerbird-si/laravel-go-pdf) [![docs](https://img.shields.io/badge/docs-guide-blue?style=flat&logo=readthedocs)](https://oss.bowerbird.si/go-pdf/) [![PHP parity: full](https://img.shields.io/badge/parity-full%20%C2%B7%20119%20fixtures-brightgreen?style=flat&logo=php)](#php-parity) [![Go 1.27](https://img.shields.io/badge/Go-1.27-blue?style=flat&logo=go)](#compatibility) [![Licence: MIT](https://img.shields.io/badge/licence-MIT-blue?style=flat)](LICENSE) [![Discord](https://img.shields.io/badge/community-Discord-5865F2?style=flat&logo=discord)](https://bowerbird.si/community)
<!-- /kit:badges -->

Go port of [`barryvdh/laravel-dompdf`](https://github.com/barryvdh/laravel-dompdf): render HTML to PDF in Laravel for Go. Community package, not affiliated with Laravel.

It aims to produce the same output as the PHP package on Laravel for Go, and is tested against fixtures
that PHP itself generates.

**Status:** alpha.

## Quick start

```sh
go get github.com/bowerbird-si/laravel-go-pdf
```

```go
package pdf_test

import (
	"bytes"
	"fmt"

	"github.com/bowerbird-si/laravel-go-pdf"
)

// The quick start: the README shows this example, and CI runs it.
func Example() {
	doc := pdf.NewDocument()
	doc.SetPaperNamed("a4", pdf.OrientationPortrait).
		LoadHTML("<h1>Quarterly Report</h1><p>Summary paragraph.</p>")
	if err := doc.AddInfo("Title", "Quarterly Report"); err != nil {
		panic(err)
	}

	out, err := doc.Output()
	if err != nil {
		panic(err)
	}
	fmt.Println(bytes.HasPrefix(out, []byte("%PDF-1.7")))
	// Output: true
}
```

The same code is in [`example_test.go`](example_test.go); CI compiles it, and runs it when it has an `// Output:` line.

## PHP parity

<!-- kit:parity -->
Follows [barryvdh/laravel-dompdf](https://github.com/barryvdh/laravel-dompdf) 3.1.2 (commit `ee3b72b19ccd`).

| Parity level | Abilities | Covered | Diverged | Planned | PHP fixtures | Last verified |
| --- | --- | --- | --- | --- | --- | --- |
| full | 38 | 27 | 11 | 0 | 119 | 2026-12-14 |

Every ability is listed in [`parity.toml`](https://github.com/bowerbird-si/laravel-go-pdf/blob/main/parity.toml), with the tests that cover it or the reason it differs.
<!-- /kit:parity -->

## Differences from PHP

Every deliberate difference is tracked in [`parity.toml`](parity.toml) alongside the 119 shared PHP fixtures and explained in [Migrating from PHP](docs/migrating-from-php.md):

- **PDF encryption (`SetEncryption`)**: writes PDF 2.0 with AES-256 revision 6. See [passwords and permissions](docs/security.md#active-content-headers-and-encryption).
- **Embedded scripting (`enable_php`, `enable_javascript`)**: enabling `enable_php` returns `pdf.ErrUnsupported`; the serializer never emits PDF `/JavaScript` or `/Launch` actions.
- **Engine escape hatches and PDF/A**: `getDomPDF()`, PHP DOM/canvas callbacks, custom PHP `pdf_backend` classes, and PDF/A conformance mode are not exposed; unencrypted output uses PDF 1.7.
- **Local `Chroot` and remote fetching**: an empty `Chroot` denies all local file reads (`os.OpenRoot` confinement), and the built-in `LocalResourceResolver` never opens outbound network sockets (wire a custom `ResourceResolver` backed by `ValidateRemoteURLWithAddresses`).
- **Filename control characters**: `Download` and `Stream` reject `\r`, `\n`, `\0`, `/`, and `\` with `pdf.ErrInvalidFilename` rather than percent-encoding control characters.
- **Legacy `DOMPDF_*` defines and font subsetting**: use typed `laravelpdf.Config` / `PDF_*` env vars instead of PHP defines; set `EnableFontSubsetting` to remove unused TrueType outlines while retaining composite components and the `/ToUnicode` map.
- **CSS background-image safety caps**: degenerate tiles (`< 0.01 pt`) and grids exceeding 4,096 tiles per box fragment or 16,384 tiles per document are skipped silently; multiple layers, CSS gradients, `background-attachment`, `background-clip`, and `background-origin` are ignored.
- **Paper geometry (`statement` and custom landscape origin)**: `statement` resolves to `396 × 612 pt` (half-letter) rather than falling back to Letter, and non-zero-origin custom landscape rectangles rotate around their retained lower-left origin `(x1, y1)`.
- **Extensions over PHP**: supports plain confined paths in `LoadFile` without `file://`, CSS `@page` margin boxes (`counter(page)` / `counter(pages)`), inline `<svg>`, and opt-in heading bookmarks (`SetOutline(true)`).

## Installation and configuration

See the [guide](https://github.com/bowerbird-si/laravel-go-pdf/blob/main/docs/index.md).

## Compatibility

<!-- kit:compatibility -->
| Module | Framework | Lowest supported | Latest tested | Go |
| --- | --- | --- | --- | --- |
| `github.com/bowerbird-si/laravel-go-pdf` | `go.laravel.com` v0.7.0 | v0.7.0 | v0.7.0 | 1.27 |
<!-- /kit:compatibility -->

<!-- kit:counts -->
31 tests · 119 PHP fixtures · 4 fuzz targets (counted by `kit readme`)
<!-- /kit:counts -->

<!-- kit:related -->
## Related packages

- [`laravel-rust-pdf`](https://github.com/bowerbird-si/laravel-rust-pdf): the Rust version of this package.
<!-- /kit:related -->

## Contributing

Issues and pull requests are welcome, of any size: bug reports, failing test cases, docs fixes, new
features. Contributions written with AI coding agents are welcome too; please say what you checked. Run
`scripts/kit ci` before opening a pull request, and see [CONTRIBUTING.md](CONTRIBUTING.md). If you aren't
sure, open an issue first.

## Credits

Based on [barryvdh/laravel-dompdf](https://github.com/barryvdh/laravel-dompdf). Its licence notice is in [NOTICE](NOTICE).

## Provenance

The framework-free renderer (`github.com/bowerbird-si/laravel-go-pdf`) is an independent Go implementation. The Laravel adapter (`github.com/bowerbird-si/laravel-go-pdf/laravelpdf`) uses `go.laravel.com` and its normal dependencies. The project is licensed under MIT and written from public specifications and observed behaviour. It contains no code from [barryvdh/laravel-dompdf](https://github.com/barryvdh/laravel-dompdf), [dompdf/dompdf](https://github.com/dompdf/dompdf), [dompdf/php-font-lib](https://github.com/dompdf/php-font-lib), or [dompdf/php-svg-lib](https://github.com/dompdf/php-svg-lib). The shared PHP fixtures from `bowerbird-si/laravel-rust-pdf` are used only as observable test facts.

## Status and licence

Maintenance status: active.

<!-- kit:licence -->
Licence: [MIT](LICENSE).
<!-- /kit:licence -->

Community package, not affiliated with Laravel.
