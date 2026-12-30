# HTML to PDF for Laravel for Go

## 1. Scope and evidence

This document specifies the independent Go implementation of the published behaviour of
`barryvdh/laravel-dompdf` v3.1.2, matching the contract and 119 shared PHP conformance fixtures
owned by `bowerbird-si/laravel-rust-pdf` v0.3.0.

The package targets paginated application reports, invoices, and document exports: headings,
paragraphs, callouts, code blocks, raster images, CSS background images, lists, multi-page tables
with repeated headers, inline and external SVG vectors, links, and opt-in heading outlines.
Compatibility means matching observed document structure, MediaBox geometry, extracted text,
image presence, link annotations, and HTTP response semantics — not matching compressed bytes,
object order, font metrics, or exact line wrapping.

This implementation was written exclusively from `bowerbird-si/laravel-rust-pdf`'s `design/SPEC.md`,
`design/threat-model.md`, `design/decisions/`, `docs/`, MIT-licensed Rust source, shared JSON
conformance fixtures, and public specifications:
[HTML5](https://www.w3.org/TR/2014/REC-html5-20141028/),
[CSS 2.1](https://www.w3.org/TR/CSS21/),
[CSS Paged Media Level 3](https://www.w3.org/TR/css-page-3/),
[CSS Fragmentation Level 3](https://www.w3.org/TR/css-break-3/),
[SVG 1.1](https://www.w3.org/TR/SVG11/),
[ISO 32000-1 (PDF 1.7)](https://pdfa.org/resource/iso-32000-1/),
ISO 216 / ISO 269 / ISO 217 paper sizes,
[RFC 6266](https://www.rfc-editor.org/rfc/rfc6266), and
[RFC 8187](https://www.rfc-editor.org/rfc/rfc8187).
No upstream PHP source, tests, vendor packages, or LGPL dependencies (`dompdf/dompdf`,
`dompdf/php-font-lib`, `dompdf/php-svg-lib`) were read or consulted.

## 2. Module layout and document lifecycle

- Root package `pdf` (`github.com/bowerbird-si/laravel-go-pdf`): framework-free pure-Go core
  using only the Go standard library, `golang.org/x/net/html` (BSD-3-Clause), and
  `golang.org/x/text` (BSD-3-Clause). Zero cgo, zero external binaries, zero `go.laravel.com`
  imports; builds and passes tests on `GOARCH=386`.
- Adapter subpackage `laravelpdf` (`github.com/bowerbird-si/laravel-go-pdf/laravelpdf`):
  Laravel for Go `v0.3.0` integration providing `Package` (`laravel.Package`), `Config`
  (`PDF_*` environment variables), `Factory`, `Pdf`, `view.Render` integration, `storage.Disk`
  saving, and RFC 6266 / RFC 8187 `*web.Response` (`Download` / `Stream`).

Every `Factory.Make()` / `NewDocument()` call creates an independent document. Changing source
HTML, paper settings, options, base context, or resolver invalidates cached layout and PDF bytes.
Calling `AddInfo` after `Render` overrides HTML-derived metadata for serialization without
re-running layout.

## 3. Resource boundaries and security defaults

- **Empty `Chroot` denies all local reads.** Local reads for `LoadFile`, `<link rel="stylesheet">`,
  `@import`, `<img src>`, CSS `background-image`, and `@font-face` open directories via Go's
  kernel-enforced `os.OpenRoot` (`*os.Root`), preventing `..` traversal, sibling prefix collisions,
  symlink escapes, and TOCTOU swaps. On Unix, handle-relative opens pass `O_NONBLOCK` before
  verifying `Mode().IsRegular()`, rejecting FIFOs, sockets, directories, and device nodes.
- **Offline by default:** `EnableRemote` defaults to `false`. The built-in `LocalResourceResolver`
  and `MemoryResourceResolver` never open outbound network connections. Custom resolvers validate
  URLs with `ValidateRemoteURLWithAddresses`, which requires `EnableRemote == true`, a non-empty
  `AllowedRemoteHosts` exact-host allowlist, `http`/`https` on ports `80`/`443`, no embedded
  credentials, and globally routable unicast IPs (excluding private, loopback, link-local,
  CGNAT, multicast, reserved, and IPv4-mapped IPv6 addresses).
- **Explicit budgets (`ResourceLimits`):** 16 MiB HTML, 128 nesting depth (hard cap 256),
  100,000 HTML nodes, 128 attributes/element, 16 MiB HTML payload, 16 MiB CSS, 10,000 CSS rules,
  32 CSS block depth (hard cap 64), 128 asset requests, 8 MiB/asset, 64 MiB aggregate decoded
  image memory (checked from headers before pixel decoding), 50,000 SVG XML nodes, 100,000 SVG
  dimensions, 100,000 SVG path ops, 10,000 pages, 500,000 draw ops, 64 MiB output bytes, 128
  font dir entries, and 32 MiB font dir bytes.
- **Background tiling quota:** Degenerate tiles (`< 0.01 pt`) and grids exceeding 4,096 tiles per
  box fragment or 16,384 document-wide are skipped silently.
- **Active content and encryption:** `enable_php = true` returns `ErrUnsupported`.
  `SetEncryption` selects AES-256 revision 6. PDF `/JavaScript` and `/Launch` actions are never emitted. SVG DTD directives
  are rejected.

## Provenance / Session Log

| Date | Role | Work |
| --- | --- | --- |
| 2026-12-06 | Rust Twin Session 1 (Spec Writer) | Produced the behaviour specification and 119 synthetic PHP conformance fixtures in `bowerbird-si/laravel-rust-pdf` (`barryvdh/laravel-dompdf v3.1.2`, commit `ee3b72b19ccdf57d0243116ecb2b90261344dedc`). |
| 2026-12-14 | Go Twin Implementer | Implemented `github.com/bowerbird-si/laravel-go-pdf` and `laravelpdf` in pure Go exclusively from `laravel-rust-pdf`'s `design/SPEC.md`, `design/threat-model.md`, `docs/`, MIT Rust source, synced JSON fixtures (`11d98b617b28`), and public W3C / ISO / RFC standards, without reading or inspecting `dompdf/dompdf`, `barryvdh/laravel-dompdf`, `php-font-lib`, `php-svg-lib`, or PHP harness code. Public width references: Adobe PostScript Core 14 AFMs (`Core14_AFMs.zip`) and Adobe Technical Note #5004. Unicode test font generated synthetically in Go test code. |
