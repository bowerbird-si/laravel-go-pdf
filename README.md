# laravel-go-pdf

<!-- kit:badges -->
[![CI](https://img.shields.io/github/actions/workflow/status/bowerbird-si/laravel-go-pdf/ci.yml?branch=main&style=flat&logo=githubactions&logoColor=white&label=CI)](https://github.com/bowerbird-si/laravel-go-pdf/actions/workflows/ci.yml) [![status: pre-release](https://img.shields.io/badge/status-pre--release-orange?style=flat)](#status-and-licence) [![docs](https://img.shields.io/badge/docs-guide-blue?style=flat&logo=readthedocs)](https://github.com/bowerbird-si/laravel-go-pdf/blob/main/docs/index.md) [![PHP parity: full](https://img.shields.io/badge/parity-full%20%C2%B7%20119%20fixtures-brightgreen?style=flat&logo=php)](#php-parity) [![Go 1.27](https://img.shields.io/badge/Go-1.27-blue?style=flat&logo=go)](#compatibility) [![Licence: MIT](https://img.shields.io/badge/licence-MIT-blue?style=flat)](LICENSE)
<!-- /kit:badges -->

Go port of [`barryvdh/laravel-dompdf`](https://github.com/barryvdh/laravel-dompdf): render HTML to PDF 1.7 in Laravel for Go. Community package, not affiliated with Laravel.

It aims to produce the same output as the PHP package on Laravel for Go, and is tested against fixtures
that PHP itself generates.

**Status:** in development, not released yet.

## Quick start

```sh
go get github.com/bowerbird-si/laravel-go-pdf
```

```go
package pdf_test

import (
	"fmt"

	"github.com/bowerbird-si/laravel-go-pdf"
)

// The quick start: the README shows this example, and CI runs it.
func Example() {
	fmt.Println(pdf.Version != "")
	// Output: true
}
```

The same code is in [`example_test.go`](example_test.go); CI compiles it, and runs it when it has an `// Output:` line.

## PHP parity

<!-- kit:parity -->
Follows [barryvdh/laravel-dompdf](https://github.com/barryvdh/laravel-dompdf) 3.1.2 (commit `ee3b72b19ccd`).

| Parity level | Abilities | Covered | Diverged | Planned | PHP fixtures | Last verified |
| --- | --- | --- | --- | --- | --- | --- |
| full | 38 | 30 | 8 | 0 | 119 | 2026-12-14 |

Every ability is listed in [`parity.toml`](https://github.com/bowerbird-si/laravel-go-pdf/blob/main/parity.toml), with the tests that cover it or the reason it differs.
<!-- /kit:parity -->

## Differences from PHP

None yet. Every deliberate difference is listed here, with its reason.

## Installation and configuration

See the [guide](https://github.com/bowerbird-si/laravel-go-pdf/blob/main/docs/index.md).

## Compatibility

<!-- kit:compatibility -->
| Module | Framework | Lowest supported | Latest tested | Go |
| --- | --- | --- | --- | --- |
| `github.com/bowerbird-si/laravel-go-pdf` | `go.laravel.com` v0.3.0 | v0.3.0 | v0.3.0 | 1.27 |
<!-- /kit:compatibility -->

<!-- kit:counts -->
22 tests · 119 PHP fixtures · 4 fuzz targets (counted by `kit readme`)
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
