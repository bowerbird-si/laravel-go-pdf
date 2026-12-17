# laravel-go-pdf

Render HTML5, CSS Paged Media, and SVG into PDF 1.7 in Laravel for Go, matching `barryvdh/laravel-dompdf` v3.1.2 across 119 PHP fixtures.

`github.com/bowerbird-si/laravel-go-pdf` (package `pdf`) is an independent pure-Go MIT renderer with no Laravel, cgo, or browser dependency. `github.com/bowerbird-si/laravel-go-pdf/laravelpdf` wraps it for `go.laravel.com` with package registration, typed configuration, view rendering, storage disk saving, and HTTP download and stream responses.

Community package, not affiliated with Laravel.

## Start here

| If you want to… | Read |
| --- | --- |
| Install the module, register `laravelpdf.New()`, and render your first PDF | [Getting started](getting-started.md) |

## Guides

| If you want to… | Read |
| --- | --- |
| Configure paper sizes, `@page` margins, fonts, CSS background images, SVG, metadata, and bookmarks | [Layout and styling](layout-and-styling.md) |
| Render Laravel views, return HTTP responses, and save to storage disks | [Laravel integration](laravel.md) |
| Configure `Chroot`, SSRF-safe resolvers, `ResourceLimits`, and background tile caps | [Security and resource limits](security.md) |

## Recipes and troubleshooting

| If you want to… | Read |
| --- | --- |
| Follow complete, tested patterns for invoices, background banners, reports, and custom resolvers | [Cookbook](cookbook.md) |
| Diagnose `pdf.Err*` sentinels, missing assets, skipped backgrounds, font fallbacks, and paper defaults | [Troubleshooting](troubleshooting.md) |

## Migration

| If you want to… | Read |
| --- | --- |
| Map `barryvdh/laravel-dompdf` to Go and review deliberate PHP differences | [Migrating from PHP](migrating-from-php.md) |

## Packages, dependencies, and design documents

- `github.com/bowerbird-si/laravel-go-pdf` (`pdf`) provides the framework-free HTML5/CSS/SVG/image to PDF 1.7 engine (`Document`, `EngineOptions`, `ResourceLimits`, `ResourceResolver`). Its only non-stdlib dependencies are `golang.org/x/net` (BSD-3-Clause, HTML5 parser) and `golang.org/x/text` (BSD-3-Clause, input character encodings), with zero cgo.
- `github.com/bowerbird-si/laravel-go-pdf/laravelpdf` provides `Package`, `Config`, `Factory`, `Pdf`, `ViewRenderer`, Laravel storage disk saving, and `*web.Response` download/stream helpers built on `go.laravel.com` v0.4.0 (MIT).
- Detailed specification, threat analysis, and parity tracking live in [design/SPEC.md](../design/SPEC.md), [design/threat-model.md](../design/threat-model.md), [parity.toml](../parity.toml), and [SECURITY.md](../SECURITY.md).
