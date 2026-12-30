# Threat model: laravel-go-pdf

This document identifies the security boundaries, trust assumptions, threats, and mitigations for
`github.com/bowerbird-si/laravel-go-pdf` and its Laravel adapter `laravelpdf`.

## Assets and trust boundaries

- **Untrusted or semi-trusted inputs:** HTML strings and raw byte streams, inline and external
  CSS, SVG markup, raster image bytes (PNG, JPEG, `data:` URIs), TrueType fonts, and response
  filenames passed to `Download` / `Stream` / `ContentDisposition`.
- **Trusted application configuration:** `laravelpdf.Config`, `EngineOptions.Chroot`,
  `EngineOptions.FontDirs`, `EngineOptions.AllowedRemoteHosts`, `ResourceLimits`, view template
  names, and storage disk output paths.
- **Protected host resources:** Local filesystem outside `Chroot` and `FontDirs`, internal
  network endpoints (loopback, RFC 1918, ULA, CGNAT, link-local / cloud metadata), host CPU and
  RAM, and HTTP response headers.

## Threats and mitigations

### 1. Local file disclosure via `chroot` escape, symlink traversal, or TOCTOU races

- **Threat:** `<img src>`, CSS `background-image`, `<link rel="stylesheet">`, `@import`,
  `@font-face`, or `LoadFile` references using `..` segments, sibling prefix collisions
  (`/srv/app-secret` vs `/srv/app`), `file://` URIs, symlinks pointing outside the configured root,
  blocking FIFOs, or validate-then-open symlink swaps.
- **Mitigation:**
  - Local reads are denied when `EngineOptions.Chroot` is empty.
  - `ReadConfinedFile` opens each candidate root with Go's kernel-enforced `os.OpenRoot`
    (`*os.Root`) and performs handle-relative opens (`openRegularInRoot`), eliminating symlink
    escapes, `..` traversal, and validate-then-open TOCTOU races.
  - On Unix, handle-relative opens pass `syscall.O_NONBLOCK` before checking `Mode().IsRegular()`,
    rejecting directories, FIFOs, sockets, and device nodes without blocking.
  - `readBoundedFile` enforces `MaxAssetBytes` on both `FileInfo.Size()` and `io.LimitReader`.
  - Configured `FontDirs` scans use the same `os.OpenRoot` + `openRegularInRoot` path.
  - Unsupported URI schemes outside `data:`, `file:`, and explicitly permitted `http:`/`https:` are
    rejected with `ErrResourceDenied`.

### 2. Server-Side Request Forgery (SSRF) via `enable_remote`

- **Threat:** Enabling remote asset loading could probe loopback, RFC 1918, ULA, CGNAT, or cloud
  metadata endpoints, bypass checks via DNS rebinding, or reach arbitrary ports.
- **Mitigation:**
  - `EnableRemote` defaults to `false`; `SetHTTPContext` never enables remote fetching.
  - `LocalResourceResolver` and `MemoryResourceResolver` are offline by default and never open
    outbound network connections.
  - `ValidateRemoteURLWithAddresses` fails closed: requires `EnableRemote == true`, a non-empty
    exact-host `AllowedRemoteHosts` allowlist, `http`/`https` schemes, ports `80`/`443`, no
    embedded URL credentials, non-empty DNS resolution, and globally routable unicast IPs via
    `IsPublicIP` (excluding loopback, RFC 1918, ULA, CGNAT, link-local, multicast, documentation,
    benchmarking, reserved, and IPv4-mapped IPv6 `::ffff:0:0/96`).
  - Custom resolvers connect directly to a returned `netip.AddrPort` while preserving the hostname
    for `Host` and TLS SNI, keep redirects disabled by default (`HTTPContext.MaxRedirects == 0`) or
    revalidate every redirect, and bound timeout and response bytes.

### 3. Denial of Service via bombs, amplification, or infinite pagination

- **Threat:** Deeply nested HTML/CSS/SVG trees, large `data:` URIs, 8-bit/16-bit PNG decompression
  bombs, malformed SVG paths, repeated SVG placements, CSS background tile bombs, recursive
  `@import` loops, giant table spans, oversized unbreakable blocks, or huge PDF streams.
- **Mitigation:**
  - `ResourceLimits` enforces explicit budgets before or during construction, returning
    `ErrLimitExceeded`:
    - HTML: `MaxHTMLBytes` (16 MiB), `MaxNestingDepth` (128, hard cap 256), `MaxHTMLNodes`
      (100,000), `MaxHTMLAttributes` (128), `MaxHTMLPayloadBytes` (16 MiB), enforced via token
      preflight and iterative DOM arena construction.
    - CSS: `MaxCSSBytes` (16 MiB), `MaxCSSRules` (10,000), `MaxCSSDepth` (32, hard cap 64),
      10,000,000 selector work budget, and visited-URL deduplication for `@import`.
    - SVG: `MaxAssetBytes` (8 MiB), `MaxSVGNodes` (50,000), depth capped at
      `min(MaxNestingDepth, 64)`, `MaxSVGDim` (100,000), `MaxPathOps` (100,000), finite `float32`
      PDF operand checks, and shared `*parsedSVG` pointers across repeated placements.
    - Tables: `colspan`/`rowspan`/`<col span>` capped at 128, columns at 1,024, expanded cell area
      at 100,000.
    - Raster images: `DecodeConfig` inspects dimensions and color model before pixel decoding and
      charges `width * height * (nativeBpp + 8)` against `MaxDecodedImageBytes` (64 MiB).
    - CSS backgrounds: degenerate tiles (`< 0.01 pt`) and grids exceeding 4,096 tiles per fragment
      or 16,384 document-wide are skipped silently.
    - Pagination & output: `MaxPages` (10,000), `MaxDrawOps` (500,000), and `MaxOutputBytes`
      (64 MiB) enforced across text, unencoded page streams, bounded `zlib` compression, and final
      PDF bytes. `break-inside: avoid` and repeating table headers check fresh-page fit before
      advancing pages.
    - Font directory scanning: `MaxFontDirEntries` (128), `MaxFontDirBytes` (32 MiB), and
      fail-closed OS/2 validation (exactly one OS/2 record, `version <= 5`, full version length,
      and `fsType & (0x0002 | 0x0200) == 0`).

### 4. HTTP header injection via `Content-Disposition` filenames

- **Threat:** Unvalidated filenames containing CR/LF, NUL, slashes, or non-ASCII/percent sequences
  collapsing to `.` or `..`.
- **Mitigation:** `ValidateFilename` rejects empty names, `.`, `..`, `/`, `\`, and all Unicode
  control characters (`ErrInvalidFilename`). `ContentDisposition` transliterates via NFD, strips
  `%`, replaces dot-collapsed fallbacks with `document.pdf`, escapes `"` and `\`, and appends
  RFC 8187 `filename*=utf-8''...` when needed.

### 5. Active content, XXE, and script injection

- **Threat:** Embedded PHP, PDF `/JavaScript` or `/Launch` actions, `javascript:` URIs, or SVG
  DTD/XXE and `<script>`/`<foreignObject>`.
- **Mitigation:** `enable_php = true` returns `ErrUnsupported`; external links permit only
  `http://`, `https://`, and `mailto:`; PDF `/JavaScript` and `/Launch` are never emitted; HTML
  `<script>`, `<noscript>`, and `<template>` are skipped; SVG rejects all `xml.Directive` (DTD)
  tokens and skips `<script>` and `<foreignObject>`.

### 6. Unencrypted output presented as encrypted

- **Threat:** Returning plaintext PDF bytes when encryption was requested.
- **Mitigation:** A request clears the output cache. An invalid request blocks serialization until replaced. Each serialization generates a file key and salts with `crypto/rand`. Streams and strings have independent IVs. The PDF key wrapping step alone uses the specified zero IV with a new salted key.

## Fuzzing coverage

Four Go native fuzz targets in `fuzz_test.go` exercise all untrusted input surfaces under tight
`ResourceLimits`:

- `FuzzHTMLToPDF` — UTF-8/charset HTML5 parsing, layout, pagination, and PDF 1.7 writing.
- `FuzzCSSAndSVG` — CSS 2.1, `@page`, background declarations, inline/external SVG, and DTD rejection.
- `FuzzPaperAndHeaders` — `Content-Disposition` validation, paper rectangles, and `data:` URIs.
- `FuzzFontAndImage` — raw TrueType SFNT/OS/2 parsing and PNG/JPEG image decoding.
