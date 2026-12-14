# ADR 0001: Independent pure-Go HTML5/CSS to PDF 1.7 engine

## Status

Accepted (2026-12-14)

## Context

`barryvdh/laravel-dompdf` (MIT) wraps `dompdf/dompdf` (LGPL-2.1+), `dompdf/php-font-lib`
(LGPL-2.1+), and `dompdf/php-svg-lib` (LGPL-3.0+). Shipping a plain MIT Go package requires an
independent implementation written solely from `bowerbird-si/laravel-rust-pdf`'s specification,
shared JSON conformance fixtures, MIT Rust source, and public standards, with zero cgo, zero
browser subprocesses, and no LGPL dependencies.

## Decision

1. Keep the root package (`github.com/bowerbird-si/laravel-go-pdf`) framework-free and pure Go
   with only two direct non-stdlib dependencies, both BSD-3-Clause:
   - `golang.org/x/net/html` for W3C HTML5 tokenization and parsing.
   - `golang.org/x/text` for NFD filename transliteration and HTML input charset decoding.
   All remaining subsystems (CSS 2.1 + Paged Media cascade, SVG 1.1 subset parser via
   `encoding/xml`, PNG/JPEG pre-decode budgeted decoding via `image/png` & `image/jpeg`, TrueType
   SFNT/OS/2 parser, `os.OpenRoot` chroot confinement, and ISO 32000-1 PDF 1.7 writer via
   `compress/zlib`) are implemented directly in pure Go.
2. Place the Laravel for Go `v0.3.0` adapter in the `laravelpdf` subpackage so the core remains
   independently usable and passes 32-bit `GOARCH=386` builds cleanly.
3. Mirror the Rust twin's fail-closed security defaults: empty `Chroot` denies local reads,
   `EnableRemote` defaults to `false` with offline built-in resolvers, `SetEncryption` and
   `enable_php = true` return `ErrUnsupported`, and `ResourceLimits` bounds all parser, decoder,
   layout, and PDF output work.

## Consequences

- The module stays plain MIT with minimal permissive dependencies and zero cgo.
- Full conformance against all 119 shared PHP fixtures from `bowerbird-si/laravel-rust-pdf` v0.3.0.
- Browser-only layout features (JavaScript, forms, CSS flexbox/grid), PDF/A, and PDF encryption
  remain explicitly out of scope for v0.1 and are documented in `parity.toml`.
