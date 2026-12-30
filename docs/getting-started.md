# Getting started

Install `laravel-go-pdf`, register `laravelpdf.New()`, configure `PDF_*` settings, and render HTML or Laravel views into PDF 1.7 bytes and HTTP responses.

## Choose a package

| Import path | Framework dependency | Default paper | Use when |
| --- | --- | --- | --- |
| `github.com/bowerbird-si/laravel-go-pdf/laravelpdf` | `go.laravel.com` v0.7.0 | A4 portrait | Rendering views, saving to Laravel storage disks, or returning `*web.Response` HTTP downloads/streams. |
| `github.com/bowerbird-si/laravel-go-pdf` (`pdf`) | none | Letter portrait | Generating PDFs from HTML in a CLI, worker, or non-Laravel service (32-bit clean, zero cgo). |

Both packages produce PDF 1.7 by default and encrypted PDF 2.0 on request in memory with zero cgo, no PHP runtime, and no headless browser. The core engine depends only on the Go standard library, `golang.org/x/net` (BSD-3-Clause, HTML5 parsing), and `golang.org/x/text` (BSD-3-Clause, legacy character encodings).

## Install

Add the module to your Go project:

```sh
go get github.com/bowerbird-si/laravel-go-pdf
```

Import the root `pdf` package for framework-free usage, or `laravelpdf` for Laravel for Go applications:

```go
import (
	"github.com/bowerbird-si/laravel-go-pdf"
	"github.com/bowerbird-si/laravel-go-pdf/laravelpdf"
)
```

## Render your first PDF

The quickstart example below is compiled and run in CI as [`example_test.go`](../example_test.go):

```go
package main

import (
	"fmt"
	"log"

	"github.com/bowerbird-si/laravel-go-pdf"
)

func main() {
	doc := pdf.NewDocument()
	doc.SetPaperNamed("a4", pdf.OrientationPortrait).
		LoadHTML("<h1>Quarterly Report</h1><p>Summary paragraph.</p>")
	if err := doc.AddInfo("Title", "Quarterly Report"); err != nil {
		log.Fatal(err)
	}

	out, err := doc.Output()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("rendered %d bytes of PDF 1.7\n", len(out))
}
```

With the Laravel adapter (`laravelpdf`), you can return an attachment download or inline browser response from the same `*laravelpdf.Pdf` instance:

```go
doc := laravelpdf.LoadHTML("<h1>Invoice</h1><p>Total: &euro;42.00</p>")
doc.SetPaperNamed("a4", pdf.OrientationPortrait)
if err := doc.AddInfo("Title", "Invoice"); err != nil {
	return web.Fail(err)
}

download, err := doc.Download("invoice.pdf")
inline, err := doc.Stream("invoice.pdf")
```

`Download` sets `Content-Disposition: attachment; ...` and an exact `Content-Length` header. `Stream` sets `Content-Disposition: inline; ...` without setting `Content-Length`. Both validate the filename and reject path separators and control characters.

## Register the Laravel package

In a Laravel for Go application, register `laravelpdf.New()` in `laravel.Options.Packages`:

```go
app, err := laravel.New(laravel.Options{
	Packages: []laravel.Package{
		laravelpdf.New(func(cfg *laravelpdf.Config) {
			cfg.Chroot = []string{"/srv/app/public"}
		}),
	},
})
```

During `Register`, `laravelpdf.Package` reads `PDF_*` environment variables, runs each optional configure callback, and validates `Config.ToEngineOptions()`. Invalid values (such as a non-positive `PDF_DPI` or an unknown orientation) fail application boot immediately rather than failing at request time.

Once booted, mint an independent document per request using `laravelpdf.From(ctx)`, `laravelpdf.FactoryFrom(ctx)`, `laravelpdf.LoadView(ctx, ...)`, or `laravelpdf.LoadHTMLFrom(ctx, ...)`.

## Environment configuration

`laravelpdf.Config` mirrors the published defaults of `barryvdh/laravel-dompdf` while keeping local filesystem access and remote fetching closed by default:

| Variable | Default | Effect |
| --- | --- | --- |
| `PDF_PAPER_SIZE` | `a4` | Default paper size when not set by `SetPaper` or CSS `@page size`. |
| `PDF_PAPER_ORIENTATION` | `portrait` | Default orientation (`portrait` or `landscape`). |
| `PDF_DEFAULT_FONT` | `serif` | Default CSS font family. |
| `PDF_MEDIA_TYPE` | `screen` | CSS media type evaluated for `@media` rules (`screen` or `print`). |
| `PDF_DPI` | `96` | CSS pixel-to-point ratio (`72 / dpi`). Must be positive and finite. |
| `PDF_FONT_HEIGHT_RATIO` | `1.1` | Normal line-height multiplier. Must be positive and finite. |
| `PDF_SHOW_WARNINGS` | `false` | Escalate recoverable render diagnostics into `pdf.ErrWarnings`. |
| `PDF_CONVERT_ENTITIES` | `true` | Compatibility handling for named euro and pound entities in raw HTML and views. |
| `PDF_PUBLIC_PATH` | unset | Default base path for relative asset references when configured. |
| `PDF_DISK` | unset | Default Laravel storage disk name for `SaveContext(ctx, path, "")`. |
| `PDF_CHROOT` | empty | OS path-list (`:` on Unix, `;` on Windows) of directory roots permitted for local file reads. Empty denies all local reads. |
| `PDF_FONT_DIRS` | empty | OS path-list of directories scanned for `.ttf` fonts. |
| `PDF_FONT_SUBSETTING` | `false` | Accepted for config parity; permitted TrueType fonts are currently embedded in full. |
| `PDF_ENABLE_REMOTE` | `false` | Opt in to remote HTTP(S) URL validation. Requires `PDF_ALLOWED_REMOTE_HOSTS`. |
| `PDF_ALLOWED_REMOTE_HOSTS` | empty | Comma-separated exact hostnames permitted for remote URLs. |
| `PDF_ENABLE_OUTLINE` | `false` | Emit a heading-based PDF bookmark tree from `h1`–`h6`. |

## Security defaults at a glance

- **Local files:** Empty `Chroot` denies every local read (`LoadFile`, `<link rel="stylesheet">`, `@import`, `<img src>`, CSS background URLs, and `@font-face`). Configure `PDF_CHROOT` or `Config.Chroot` explicitly.
- **Remote HTTP(S):** The built-in `pdf.LocalResourceResolver` never opens network sockets. To fetch remote assets, implement `pdf.ResourceResolver` and validate every URL with `pdf.ValidateRemoteURLWithAddresses`.
- **Quotas:** `pdf.ResourceLimits` caps source HTML (16 MiB), DOM nesting depth (128), pages (10,000), single assets (8 MiB), aggregate decoded image memory (64 MiB), asset requests (128), and PDF output (64 MiB), returning `pdf.ErrLimitExceeded` before runaway allocation.

## Next steps

- Learn how paper sizes, `@page` margin boxes, fonts, CSS background images, inline SVG, and metadata work in [Layout and styling](layout-and-styling.md).
- Wire views, HTTP responses, and storage disks in [Laravel integration](laravel.md).
- Review confinement, SSRF validation, and every quota field in [Security and resource limits](security.md).
- Copy complete, tested recipes from the [Cookbook](cookbook.md).
- Port an existing PHP integration with [Migrating from PHP](migrating-from-php.md).
