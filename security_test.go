package pdf_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/bowerbird-si/laravel-go-pdf"
)

func TestChrootBlocksTraversalPrefixCollisionSymlinksAndEmpty(t *testing.T) {
	tmp := t.TempDir()
	allowedDir := filepath.Join(tmp, "app")
	siblingDir := filepath.Join(tmp, "app-secret")
	if err := os.MkdirAll(allowedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(siblingDir, 0o755); err != nil {
		t.Fatal(err)
	}
	okFile := filepath.Join(allowedDir, "ok.html")
	secretFile := filepath.Join(siblingDir, "secret.html")
	if err := os.WriteFile(okFile, []byte("<p>Allowed</p>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secretFile, []byte("<p>Secret</p>"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Empty chroot denies everything.
	if _, err := pdf.ReadConfinedFile(okFile, nil, 1024); !errors.Is(err, pdf.ErrResourceDenied) {
		t.Fatalf("empty chroot must deny local reads, got %v", err)
	}

	// Valid file inside chroot succeeds.
	res, err := pdf.ReadConfinedFile(okFile, []string{allowedDir}, 1024)
	if err != nil || !strings.Contains(string(res.Bytes), "Allowed") {
		t.Fatalf("expected allowed read, got bytes=%q err=%v", res.Bytes, err)
	}

	// Sibling prefix collision (/app-secret vs /app) must fail.
	if _, err := pdf.ReadConfinedFile(secretFile, []string{allowedDir}, 1024); !errors.Is(err, pdf.ErrResourceDenied) {
		t.Fatalf("sibling prefix collision must be denied, got %v", err)
	}

	// Dot-dot traversal must fail.
	trav := filepath.Join(allowedDir, "..", "app-secret", "secret.html")
	if _, err := pdf.ReadConfinedFile(trav, []string{allowedDir}, 1024); !errors.Is(err, pdf.ErrResourceDenied) {
		t.Fatalf("traversal must be denied, got %v", err)
	}

	// Symlink escaping chroot must fail.
	if runtime.GOOS != "windows" {
		linkPath := filepath.Join(allowedDir, "escape.html")
		if err := os.Symlink(secretFile, linkPath); err != nil {
			t.Fatal(err)
		}
		if _, err := pdf.ReadConfinedFile(linkPath, []string{allowedDir}, 1024); !errors.Is(err, pdf.ErrResourceDenied) {
			t.Fatalf("escaping symlink must be denied, got %v", err)
		}
		if _, err := pdf.VerifyConfinedPath(linkPath, []string{allowedDir}); !errors.Is(err, pdf.ErrResourceDenied) {
			t.Fatalf("VerifyConfinedPath must deny escaping symlink, got %v", err)
		}

		// FIFO inside chroot must fail without blocking.
		fifoPath := filepath.Join(allowedDir, "pipe.html")
		if err := syscall.Mkfifo(fifoPath, 0o600); err == nil {
			if _, err := pdf.ReadConfinedFile(fifoPath, []string{allowedDir}, 1024); !errors.Is(err, pdf.ErrResourceDenied) {
				t.Fatalf("FIFO must be rejected as non-regular file, got %v", err)
			}
		}
	}

	// Size limit enforced before reading.
	if _, err := pdf.ReadConfinedFile(okFile, []string{allowedDir}, 4); !errors.Is(err, pdf.ErrLimitExceeded) {
		t.Fatalf("expected ErrLimitExceeded for oversized local file, got %v", err)
	}
}

func TestRemotePolicyEnforcesOptInAllowlistPortsAndPublicIPs(t *testing.T) {
	opts := pdf.DefaultEngineOptions()

	// Disabled by default.
	if _, err := pdf.ValidateRemoteURL("https://example.invalid/a.png", &opts); !errors.Is(err, pdf.ErrResourceDenied) {
		t.Fatalf("expected denied when EnableRemote=false, got %v", err)
	}

	// Enabled without allowlist still fails closed.
	opts.EnableRemote = true
	if _, err := pdf.ValidateRemoteURL("https://example.invalid/a.png", &opts); !errors.Is(err, pdf.ErrResourceDenied) {
		t.Fatalf("expected denied with empty allowlist, got %v", err)
	}

	// Non-allowed host rejected.
	opts.AllowedRemoteHosts = []string{"assets.example.invalid"}
	if _, err := pdf.ValidateRemoteURL("https://other.example.invalid/a.png", &opts); !errors.Is(err, pdf.ErrResourceDenied) {
		t.Fatalf("expected denied for non-allowlisted host, got %v", err)
	}

	// Non-80/443 port rejected.
	if _, err := pdf.ValidateRemoteURL("https://assets.example.invalid:8443/a.png", &opts); !errors.Is(err, pdf.ErrResourceDenied) {
		t.Fatalf("expected denied for port 8443, got %v", err)
	}

	// Embedded credentials rejected.
	if _, err := pdf.ValidateRemoteURL("https://user:pass@assets.example.invalid/a.png", &opts); !errors.Is(err, pdf.ErrResourceDenied) {
		t.Fatalf("expected denied for embedded credentials, got %v", err)
	}

	// Non-public literal IP rejected even if allowlisted.
	opts.AllowedRemoteHosts = []string{"127.0.0.1", "169.254.169.254", "::1", "::ffff:93.184.216.34", "93.184.216.34"}
	for _, blocked := range []string{
		"http://127.0.0.1/secret",
		"http://169.254.169.254/latest/meta-data/",
		"http://[::1]/secret",
		"http://[::ffff:93.184.216.34]/mapped",
	} {
		if _, _, err := pdf.ValidateRemoteURLWithAddresses(blocked, &opts); !errors.Is(err, pdf.ErrResourceDenied) {
			t.Errorf("expected denied for non-public %s, got %v", blocked, err)
		}
	}

	// Public IPv4 passes validation (and LocalResourceResolver still stays offline).
	u, addrs, err := pdf.ValidateRemoteURLWithAddresses("https://93.184.216.34/logo.png", &opts)
	if err != nil || u.Hostname() != "93.184.216.34" || len(addrs) != 1 || addrs[0].Port() != 443 {
		t.Fatalf("expected valid public IP, got u=%v addrs=%v err=%v", u, addrs, err)
	}
	if _, err := (pdf.LocalResourceResolver{}).Resolve("https://93.184.216.34/logo.png", pdf.BaseContext{}, &opts); !errors.Is(err, pdf.ErrResourceDenied) {
		t.Fatalf("LocalResourceResolver must stay offline even for validated remote URL, got %v", err)
	}

	// Direct IsPublicIP matrix check.
	nonPublic := []string{
		"0.0.0.0", "10.0.0.1", "100.64.0.1", "127.0.0.1", "169.254.169.254",
		"172.16.0.1", "192.0.2.1", "192.168.1.1", "198.18.0.1", "224.0.0.1",
		"::", "::1", "fe80::1", "fc00::1", "ff02::1", "2001:db8::1", "2002::1",
		"::ffff:127.0.0.1", "::ffff:93.184.216.34",
	}
	for _, s := range nonPublic {
		ip := netip.MustParseAddr(s)
		if pdf.IsPublicIP(ip) {
			t.Errorf("IsPublicIP(%s) = true, want false", s)
		}
	}
	for _, s := range []string{"93.184.216.34", "1.1.1.1", "2606:2800:220:1:248:1893:25c8:1946"} {
		ip := netip.MustParseAddr(s)
		if !pdf.IsPublicIP(ip) {
			t.Errorf("IsPublicIP(%s) = false, want true", s)
		}
	}
}

func TestUnsupportedFeaturesAndLifecycle(t *testing.T) {
	// No source loaded returns ErrNoSourceLoaded.
	doc := pdf.NewDocument()
	if _, err := doc.Output(); !errors.Is(err, pdf.ErrNoSourceLoaded) {
		t.Fatalf("expected ErrNoSourceLoaded, got %v", err)
	}

	// setEncryption returns ErrUnsupported.
	if err := doc.SetEncryption("user", "owner", []string{"print"}); !errors.Is(err, pdf.ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported for SetEncryption, got %v", err)
	}

	// enable_php = true returns ErrUnsupported.
	if err := doc.SetOption("enable_php", true); !errors.Is(err, pdf.ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported for enable_php=true, got %v", err)
	}

	// enable_html5_parser = false returns ErrUnsupported.
	if err := doc.SetOption("enable_html5_parser", false); !errors.Is(err, pdf.ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported for enable_html5_parser=false, got %v", err)
	}

	// Unknown option returns ErrInvalidConfig.
	if err := doc.SetOption("unknown_security_knob", true); !errors.Is(err, pdf.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for unknown option, got %v", err)
	}

	// Unsupported encoding returns ErrUnsupportedEncoding.
	if err := doc.LoadHTMLBytes([]byte("hi"), "not-a-real-charset"); !errors.Is(err, pdf.ErrUnsupportedEncoding) {
		t.Fatalf("expected ErrUnsupportedEncoding, got %v", err)
	}

	// Empty HTML renders valid 1-page blank PDF.
	doc.LoadHTML("")
	data, err := doc.Output()
	if err != nil {
		t.Fatalf("empty HTML failed: %v", err)
	}
	facts := parsePDFFacts(data)
	if !facts.headerValid || facts.pageCount != 1 {
		t.Fatalf("expected valid 1-page PDF for empty HTML, got valid=%v pages=%d", facts.headerValid, facts.pageCount)
	}
}

func TestHTMLMetadataAndPostRenderOverridePrecedence(t *testing.T) {
	doc := pdf.NewDocument()
	doc.LoadHTML(`<html><head><title>HTML Title</title><meta name="author" content="HTML Author"><meta name="description" content="HTML Desc"><meta name="keywords" content="go,pdf"></head><body><p>Body</p></body></html>`)
	if err := doc.AddInfo("Title", "Pre-Render Title"); err != nil {
		t.Fatal(err)
	}
	if err := doc.AddInfo("Creator", "App Creator"); err != nil {
		t.Fatal(err)
	}
	if err := doc.Render(); err != nil {
		t.Fatal(err)
	}
	data1, err := doc.Output()
	if err != nil {
		t.Fatal(err)
	}
	f1 := parsePDFFacts(data1)
	if f1.info["Title"] != "HTML Title" || f1.info["Author"] != "HTML Author" || f1.info["Subject"] != "HTML Desc" || f1.info["Keywords"] != "go,pdf" || f1.info["Creator"] != "App Creator" {
		t.Fatalf("unexpected pre-override info: %v", f1.info)
	}

	// Post-render AddInfo overrides HTML title for serialization without re-layout.
	if err := doc.AddInfo("Title", "Post-Render Title"); err != nil {
		t.Fatal(err)
	}
	data2, err := doc.Output()
	if err != nil {
		t.Fatal(err)
	}
	f2 := parsePDFFacts(data2)
	if f2.info["Title"] != "Post-Render Title" {
		t.Fatalf("expected post-render override 'Post-Render Title', got %q", f2.info["Title"])
	}
}

func TestCustomNonZeroOriginLandscapeRotatesAroundOrigin(t *testing.T) {
	rect, err := pdf.NewPaperRect(12, 24, 312, 424)
	if err != nil {
		t.Fatal(err)
	}
	rot := rect.WithOrientation(pdf.OrientationLandscape)
	if rot.Array() != [4]float64{12, 24, 412, 324} {
		t.Fatalf("expected [12 24 412 324], got %v", rot.Array())
	}
}

func TestHeadingOutlinesOptInExtension(t *testing.T) {
	doc := pdf.NewDocument()
	doc.SetOutline(true)
	doc.LoadHTML(`<h1>Chapter 1</h1><h2>Section 1.1</h2><p style="page-break-before:always">p2</p><h1>Chapter 2</h1>`)
	data, err := doc.Output()
	if err != nil {
		t.Fatal(err)
	}
	facts := parsePDFFacts(data)
	if len(facts.outlines) != 3 {
		t.Fatalf("expected 3 outline entries, got %d (%+v)", len(facts.outlines), facts.outlines)
	}
	byTitle := make(map[string]outlineFact)
	for _, o := range facts.outlines {
		byTitle[o.title] = o
	}
	if !byTitle["Chapter 1"].isRootChild || byTitle["Chapter 1"].firstChildTitle != "Section 1.1" || byTitle["Chapter 1"].nextTitle != "Chapter 2" {
		t.Errorf("unexpected Chapter 1 outline: %+v", byTitle["Chapter 1"])
	}
	if byTitle["Section 1.1"].parentTitle != "Chapter 1" || byTitle["Section 1.1"].destPage != 1 {
		t.Errorf("unexpected Section 1.1 outline: %+v", byTitle["Section 1.1"])
	}
	if !byTitle["Chapter 2"].isRootChild || byTitle["Chapter 2"].destPage != 2 {
		t.Errorf("unexpected Chapter 2 outline: %+v", byTitle["Chapter 2"])
	}
}

func TestResourceLimitsAndFailClosedFontOS2(t *testing.T) {
	// HTML depth limit
	doc := pdf.NewDocument()
	doc.UpdateOptions(func(o *pdf.EngineOptions) { o.Limits.MaxNestingDepth = 10 })
	doc.LoadHTML(strings.Repeat("<div>", 15) + "deep" + strings.Repeat("</div>", 15))
	if _, err := doc.Output(); !errors.Is(err, pdf.ErrLimitExceeded) {
		t.Fatalf("expected ErrLimitExceeded for deep HTML, got %v", err)
	}

	// SVG XXE / DTD rejection
	doc = pdf.NewDocument()
	doc.SetWarnings(true)
	mem := pdf.NewMemoryResourceResolver()
	mem.Insert("xxe.svg", []byte(`<!DOCTYPE svg [<!ENTITY xxe "secret">]><svg width="10" height="10"><rect width="10" height="10"/></svg>`))
	doc.SetResolver(mem)
	doc.LoadHTML(`<img src="xxe.svg">`)
	if _, err := doc.Output(); !errors.Is(err, pdf.ErrWarnings) {
		t.Fatalf("expected DTD SVG to be rejected and surface diagnostic warning, got %v", err)
	}

	// 16-bit PNG pre-decode memory budget check
	img16 := image.NewNRGBA64(image.Rect(0, 0, 2, 2))
	img16.SetNRGBA64(0, 0, color.NRGBA64{R: 0xffff, A: 0xffff})
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img16); err != nil {
		t.Fatal(err)
	}
	doc = pdf.NewDocument()
	doc.UpdateOptions(func(o *pdf.EngineOptions) { o.Limits.MaxDecodedImageBytes = 63 })
	mem = pdf.NewMemoryResourceResolver()
	mem.Insert("16bit.png", pngBuf.Bytes())
	doc.SetResolver(mem)
	doc.LoadHTML(`<img src="16bit.png">`)
	if _, err := doc.Output(); !errors.Is(err, pdf.ErrLimitExceeded) {
		t.Fatalf("expected ErrLimitExceeded for 16-bit PNG exceeding 63-byte budget, got %v", err)
	}

	// Fail-closed OS/2 font checks: missing OS/2, restricted fsType, version > 5, truncated OS/2
	restrictedOS2 := make([]byte, 78)
	binary.BigEndian.PutUint16(restrictedOS2[8:10], 0x0002) // restricted license embedding
	badVerOS2 := make([]byte, 100)
	binary.BigEndian.PutUint16(badVerOS2[0:2], 6) // unsupported version 6
	truncV5OS2 := make([]byte, 96)
	binary.BigEndian.PutUint16(truncV5OS2[0:2], 5) // v5 requires 100 bytes

	for _, tc := range []struct {
		name string
		font []byte
	}{
		{"missing-os2", buildSyntheticFont(nil)},
		{"restricted-fstype", buildSyntheticFont(restrictedOS2)},
		{"unsupported-version", buildSyntheticFont(badVerOS2)},
		{"truncated-v5", buildSyntheticFont(truncV5OS2)},
	} {
		d := pdf.NewDocument()
		d.RegisterFont(pdf.FontRegistration{Family: "BadFont", Data: tc.font})
		d.SetWarnings(true)
		d.LoadHTML(`<p style="font-family: BadFont">Hello</p>`)
		if _, err := d.Output(); !errors.Is(err, pdf.ErrWarnings) {
			t.Errorf("%s: expected ErrWarnings from rejected font, got %v", tc.name, err)
		}
	}

	// Background tile bomb (> 4096 tiles) skipped safely without hanging or crashing.
	img1 := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	img1.SetNRGBA(0, 0, color.NRGBA{R: 255, A: 255})
	var tinyPNG bytes.Buffer
	if err := png.Encode(&tinyPNG, img1); err != nil {
		t.Fatal(err)
	}
	mem = pdf.NewMemoryResourceResolver()
	mem.Insert("dot.png", tinyPNG.Bytes())
	doc = pdf.NewDocument()
	doc.SetResolver(mem)
	doc.LoadHTML(`<div style="width: 400pt; height: 400pt; background-image: url(dot.png); background-size: 1pt 1pt">Safe</div>`)
	data, err := doc.Output()
	if err != nil {
		t.Fatalf("tile bomb should skip tiles safely, got %v", err)
	}
	facts := parsePDFFacts(data)
	if facts.imageCount != 0 || len(facts.textPages("Safe")) != 1 {
		t.Fatalf("expected 0 painted tiles and intact foreground text, got images=%d texts=%v", facts.imageCount, facts.pageTexts)
	}
}

func TestFilenameDotCollapseFallback(t *testing.T) {
	disp, err := pdf.ContentDisposition(pdf.DispositionAttachment, "..%")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(disp, "filename=document.pdf;") || !strings.Contains(disp, "filename*=utf-8''..%25") {
		t.Fatalf("expected dot-collapse fallback to document.pdf, got %q", disp)
	}
}

type staticRemoteHTMLResolver struct {
	resolvedURL string
	seenBase    pdf.BaseContext
	calls       int
}

func (r *staticRemoteHTMLResolver) Resolve(ref string, base pdf.BaseContext, _ *pdf.EngineOptions) (pdf.ResolvedResource, error) {
	r.calls++
	if r.calls == 1 {
		return pdf.ResolvedResource{
			Bytes:        []byte(`<link rel="stylesheet" href="sub/style.css"><p>Remote Doc</p>`),
			MIMEType:     "text/html",
			ResolvedPath: r.resolvedURL,
		}, nil
	}
	r.seenBase = base
	return pdf.ResolvedResource{
		Bytes:    []byte("p { color: #004488; }"),
		MIMEType: "text/css",
	}, nil
}

func TestSecurityGateHardeningRegressions(t *testing.T) {
	// 1. Malformed SVG with trailing root element (<svg/><A>) must not panic.
	mem := pdf.NewMemoryResourceResolver()
	mem.Insert("a.svg", []byte("<svg/><A>"))
	doc := pdf.NewDocument().SetResolver(mem)
	doc.LoadHTML(`<div style="width: 40pt; height: 20pt; background: #000 url(a.svg) no-repeat">Safe</div><svg/><A>`)
	if out, err := doc.Output(); err != nil || !bytes.HasPrefix(out, []byte("%PDF-1.7")) {
		t.Fatalf("malformed trailing SVG root should degrade cleanly without panic, err=%v", err)
	}

	// 2. Extreme CSS background position/size must never overflow tile index conversion or panic.
	img1 := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	img1.SetNRGBA(0, 0, color.NRGBA{R: 10, G: 20, B: 30, A: 255})
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img1); err != nil {
		t.Fatal(err)
	}
	mem = pdf.NewMemoryResourceResolver()
	mem.Insert("t.png", pngBuf.Bytes())
	doc = pdf.NewDocument().SetResolver(mem)
	doc.LoadHTML(`<div style="width: 200pt; height: 100pt; background: #eee url(t.png) repeat -1e30pt -1e30pt / 1pt 1pt">Safe</div>`)
	if out, err := doc.Output(); err != nil || !bytes.HasPrefix(out, []byte("%PDF-1.7")) {
		t.Fatalf("extreme background-position should skip safely without overflow/panic, err=%v", err)
	}

	// 3. Inline nowrap token flood must fail ErrLimitExceeded without unbounded allocation.
	opts := pdf.DefaultEngineOptions()
	opts.Limits.MaxDrawOps = 500
	doc = pdf.NewDocumentWithOptions(opts)
	doc.LoadHTML(`<p style="white-space: nowrap">` + strings.Repeat("a ", 10000) + `</p>`)
	if _, err := doc.Output(); !errors.Is(err, pdf.ErrLimitExceeded) {
		t.Fatalf("expected ErrLimitExceeded for inline nowrap flood, got %v", err)
	}

	// 4. CSS selector/declaration budgets and non-quadratic margin-box content parsing.
	opts = pdf.DefaultEngineOptions()
	opts.Limits.MaxCSSRules = 2
	doc = pdf.NewDocumentWithOptions(opts)
	doc.LoadHTML(`<style>p { ` + strings.Repeat("color: red; ", 400) + ` }</style><p>x</p>`)
	if _, err := doc.Output(); !errors.Is(err, pdf.ErrLimitExceeded) {
		t.Fatalf("expected ErrLimitExceeded for declaration flood inside single rule, got %v", err)
	}
	doc = pdf.NewDocument()
	doc.LoadHTML(`<p style="` + strings.Repeat("color: red; ", 300) + `">inline flood</p>`)
	if _, err := doc.Output(); !errors.Is(err, pdf.ErrLimitExceeded) {
		t.Fatalf("expected ErrLimitExceeded for inline style > 256 declarations, got %v", err)
	}
	doc = pdf.NewDocument()
	doc.LoadHTML(`<style>@page { @bottom-center { content: ` + strings.Repeat("x", 8000) + ` "ok"; } }</style><p>Fast</p>`)
	if _, err := doc.Output(); err != nil {
		t.Fatalf("unrecognized margin content tokens should parse linearly, got %v", err)
	}

	// 5. Malformed SFNT cmap with 32-bit-overflow offset and huge format-12 numGroups rejected safely.
	malformedCmap := make([]byte, 32)
	binary.BigEndian.PutUint16(malformedCmap[2:4], 2) // 2 subtables
	// Subtable 0: offset 0xFFFFFFFF (wraps negative on 32-bit int)
	binary.BigEndian.PutUint32(malformedCmap[8:12], 0xFFFFFFFF)
	// Subtable 1: offset 20, format 12 with numGroups = 0x80000000
	binary.BigEndian.PutUint32(malformedCmap[16:20], 20)
	binary.BigEndian.PutUint16(malformedCmap[20:22], 12)
	binary.BigEndian.PutUint32(malformedCmap[32-12+12-12:32-12+16-12], 0) // keep bounds safe
	// Build a valid OS/2 font with malformed cmap table directly.
	badCmapFont := buildFontWithCustomCmap(t, []byte{
		0, 0, 0, 2, // version=0, numTables=2
		0, 3, 0, 10, 0xFF, 0xFF, 0xFF, 0xFF, // subtable 0: offset 0xFFFFFFFF
		0, 3, 0, 10, 0, 0, 0, 20, // subtable 1: offset 20
		0, 12, 0, 0, 0, 0, 0, 16, 0, 0, 0, 0, 0x80, 0x00, 0x00, 0x00, // format 12, numGroups=0x80000000
	})
	doc = pdf.NewDocument()
	doc.RegisterFont(pdf.FontRegistration{Family: "BadCmap", Data: badCmapFont})
	doc.LoadHTML(`<p style="font-family: BadCmap">Hello</p>`)
	if _, err := doc.Output(); err != nil {
		t.Fatalf("malformed cmap should fail gracefully without panic, got %v", err)
	}

	// 6. LoadHTMLBytes rejects oversized input before decoding AND decoded expansion over MaxHTMLBytes.
	opts = pdf.DefaultEngineOptions()
	opts.Limits.MaxHTMLBytes = 32
	doc = pdf.NewDocumentWithOptions(opts)
	if err := doc.LoadHTMLBytes(bytes.Repeat([]byte("a"), 33), "utf-8"); !errors.Is(err, pdf.ErrLimitExceeded) {
		t.Fatalf("expected LoadHTMLBytes to reject raw > MaxHTMLBytes, got %v", err)
	}
	// 25 bytes of ISO-8859-1 0xE9 ('é') decodes to 50 UTF-8 bytes (> 32).
	if err := doc.LoadHTMLBytes(bytes.Repeat([]byte{0xE9}, 25), "ISO-8859-1"); !errors.Is(err, pdf.ErrLimitExceeded) {
		t.Fatalf("expected LoadHTMLBytes to reject decoded expansion > MaxHTMLBytes, got %v", err)
	}

	// 7. Preflight HTML depth rejects deep nesting (including HTML5 self-closing non-void tags) before tree construction.
	opts = pdf.DefaultEngineOptions()
	opts.Limits.MaxNestingDepth = 16
	doc = pdf.NewDocumentWithOptions(opts)
	doc.LoadHTML(strings.Repeat("<div>", 40) + "deep" + strings.Repeat("</div>", 40))
	if _, err := doc.Output(); !errors.Is(err, pdf.ErrLimitExceeded) {
		t.Fatalf("expected ErrLimitExceeded for deep HTML nesting, got %v", err)
	}
	doc.LoadHTML(strings.Repeat("<div/>", 40) + "deep")
	if _, err := doc.Output(); !errors.Is(err, pdf.ErrLimitExceeded) {
		t.Fatalf("expected ErrLimitExceeded for self-closing non-void HTML5 nesting, got %v", err)
	}

	// 8. Retained asset byte budget bounds repeated JPEGs (isolated from decoded pixel budget)
	// and deduplicates repeated @font-face registrations by SHA-256 hash.
	var jpgBuf bytes.Buffer
	img2 := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	if err := jpeg.Encode(&jpgBuf, img2, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	// Make a padded JPEG (COM marker comment) whose compressed bytes exceed retained budget
	// while 8x8 decoded pixels (8*8*(3+8) = 704 bytes) stay well under MaxDecodedImageBytes.
	paddedJPEG := make([]byte, 0, len(jpgBuf.Bytes())+4096)
	paddedJPEG = append(paddedJPEG, jpgBuf.Bytes()[:2]...)
	paddedJPEG = append(paddedJPEG, 0xFF, 0xFE, 0x0F, 0xFA) // COM segment length 4090
	paddedJPEG = append(paddedJPEG, bytes.Repeat([]byte{'A'}, 4088)...)
	paddedJPEG = append(paddedJPEG, jpgBuf.Bytes()[2:]...)

	opts = pdf.DefaultEngineOptions()
	opts.Limits.MaxDecodedImageBytes = 6000
	opts.Limits.MaxOutputBytes = 6000
	mem = pdf.NewMemoryResourceResolver()
	mem.Insert("a.jpg", paddedJPEG)
	mem.Insert("b.jpg", paddedJPEG)
	doc = pdf.NewDocumentWithOptions(opts).SetResolver(mem)
	doc.LoadHTML(`<img src="a.jpg"><img src="b.jpg">`)
	if _, err := doc.Output(); !errors.Is(err, pdf.ErrLimitExceeded) || !strings.Contains(err.Error(), "retained asset") {
		t.Fatalf("expected retained-asset ErrLimitExceeded for padded JPEGs, got %v", err)
	}

	// Identical @font-face payloads share one retained buffer via SHA-256 deduplication.
	ttf := syntheticTestFont()
	opts = pdf.DefaultEngineOptions()
	opts.Limits.MaxDecodedImageBytes = len(ttf) + 4096
	opts.Limits.MaxOutputBytes = len(ttf) + 4096
	mem = pdf.NewMemoryResourceResolver()
	mem.Insert("a.ttf", ttf)
	mem.Insert("b.ttf", ttf)
	doc = pdf.NewDocumentWithOptions(opts).SetResolver(mem)
	doc.LoadHTML(`<style>@font-face{font-family:F1;src:url(a.ttf)} @font-face{font-family:F2;src:url(b.ttf)}</style><p style="font-family:F1">Dedup</p>`)
	if _, err := doc.Output(); err != nil {
		t.Fatalf("duplicate identical @font-face payloads should deduplicate under budget, got %v", err)
	}

	// 9. Built-in resolvers reject allowlisted remote URLs offline without DNS lookup; IPv6 zones rejected; cancelled ctx distinguished.
	opts = pdf.DefaultEngineOptions()
	opts.EnableRemote = true
	opts.AllowedRemoteHosts = []string{"nonexistent.example.invalid"}
	if _, err := (pdf.LocalResourceResolver{}).Resolve("https://nonexistent.example.invalid/a.png", pdf.BaseContext{}, &opts); !errors.Is(err, pdf.ErrResourceDenied) || !strings.Contains(err.Error(), "no remote HTTP fetcher") {
		t.Fatalf("LocalResourceResolver must fail offline without DNS lookup, got %v", err)
	}
	if _, err := pdf.NewMemoryResourceResolver().Resolve("https://nonexistent.example.invalid/a.png", pdf.BaseContext{}, &opts); !errors.Is(err, pdf.ErrResourceDenied) || !strings.Contains(err.Error(), "no remote HTTP fetcher") {
		t.Fatalf("MemoryResourceResolver must fail offline without DNS lookup, got %v", err)
	}
	if pdf.IsPublicIP(netip.MustParseAddr("2001:4860:4860::8888%eth0")) {
		t.Fatalf("IsPublicIP must reject IPv6 addresses with zone IDs")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := pdf.ValidateRemoteURLWithAddressesContext(cancelled, "https://nonexistent.example.invalid/a.png", &opts); !errors.Is(err, pdf.ErrResourceDenied) || !errors.Is(err, context.Canceled) {
		t.Fatalf("ValidateRemoteURLWithAddressesContext with cancelled ctx must wrap context.Canceled, got %v", err)
	}

	// 10. LoadFile preserves escaped remote base and resets inferred origin when replaced with LoadHTML.
	remoteRes := &staticRemoteHTMLResolver{resolvedURL: "https://assets.example.invalid/team%2Fdocs/report.html"}
	doc = pdf.NewDocument().SetResolver(remoteRes)
	if err := doc.LoadFile("https://assets.example.invalid/team%2Fdocs/report.html"); err != nil {
		t.Fatalf("LoadFile with custom remote resolver failed: %v", err)
	}
	if _, err := doc.Output(); err != nil {
		t.Fatalf("Output after remote LoadFile failed: %v", err)
	}
	if remoteRes.seenBase.Protocol != "https://" || remoteRes.seenBase.Host != "assets.example.invalid" || remoteRes.seenBase.Path != "/team%2Fdocs/" {
		t.Fatalf("LoadFile lost escaped remote base context: got %+v", remoteRes.seenBase)
	}
	doc.LoadHTML("<p>Local replacement</p>")
	if doc.Protocol() != "" || doc.BaseHost() != "" || doc.BasePath() != "" {
		t.Fatalf("LoadHTML must clear inferred remote origin: got proto=%q host=%q path=%q", doc.Protocol(), doc.BaseHost(), doc.BasePath())
	}

	// 10b. Line wrapping preserves whitespace after a wrapped word (no word joining).
	doc = pdf.NewDocument()
	doc.LoadHTML(`<style>@page { size: 120pt 200pt; margin: 10pt; }</style><p>Alpha Superlongword Beta Gamma</p>`)
	outWrap, err := doc.Output()
	if err != nil {
		t.Fatalf("wrapped line render failed: %v", err)
	}
	wrapFacts := parsePDFFacts(outWrap)
	if len(wrapFacts.pageTexts) == 0 || !strings.Contains(wrapFacts.pageTexts[0], "Superlongword Beta") {
		t.Fatalf("expected space preserved after wrapped word, got %v", wrapFacts.pageTexts)
	}

	// 11. AddInfoMap is atomic when an invalid key appears alongside a valid key.
	doc = pdf.NewDocument()
	doc.LoadHTML("<p>Atomic info</p>")
	if err := doc.AddInfo("Author", "Original"); err != nil {
		t.Fatal(err)
	}
	if err := doc.Render(); err != nil {
		t.Fatal(err)
	}
	if err := doc.AddInfoMap(map[string]string{"Author": "Changed", "UnknownKey": "Bad"}); !errors.Is(err, pdf.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for unknown key, got %v", err)
	}
	if got := doc.Info().Author; got != "Original" {
		t.Fatalf("AddInfoMap mutated Author on error: got %q want Original", got)
	}

	// 12. MaxFontDirEntries stops directory enumeration cleanly through open root handle.
	fontDir := t.TempDir()
	for i := 0; i < 6; i++ {
		if err := os.WriteFile(filepath.Join(fontDir, fmt.Sprintf("f%d.txt", i)), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	opts = pdf.DefaultEngineOptions()
	opts.FontDirs = []string{fontDir}
	opts.Limits.MaxFontDirEntries = 3
	doc = pdf.NewDocumentWithOptions(opts)
	doc.LoadHTML("<p>Font dir cap</p>")
	if _, err := doc.Output(); !errors.Is(err, pdf.ErrLimitExceeded) {
		t.Fatalf("expected ErrLimitExceeded for font dir entries > 3, got %v", err)
	}
}

func buildFontWithCustomCmap(t *testing.T, cmap []byte) []byte {
	t.Helper()
	os2 := make([]byte, 96)
	binary.BigEndian.PutUint16(os2[0:2], 4)
	head := make([]byte, 54)
	binary.BigEndian.PutUint16(head[18:20], 1000)
	hhea := make([]byte, 36)
	binary.BigEndian.PutUint16(hhea[34:36], 1)
	hmtx := []byte{0x02, 0x58, 0, 0}
	glyf := []byte{0, 0, 0, 0}

	type tbl struct {
		tag  string
		data []byte
	}
	tables := []tbl{
		{"OS/2", os2},
		{"cmap", cmap},
		{"glyf", glyf},
		{"head", head},
		{"hhea", hhea},
		{"hmtx", hmtx},
	}
	headerLen := 12 + len(tables)*16
	var out bytes.Buffer
	out.Write([]byte{0, 1, 0, 0})
	_ = binary.Write(&out, binary.BigEndian, uint16(len(tables)))
	out.Write([]byte{0, 0, 0, 0, 0, 0})
	offset := headerLen
	for _, tb := range tables {
		out.WriteString(tb.tag)
		_ = binary.Write(&out, binary.BigEndian, uint32(0))
		_ = binary.Write(&out, binary.BigEndian, uint32(offset))
		_ = binary.Write(&out, binary.BigEndian, uint32(len(tb.data)))
		offset += len(tb.data)
	}
	for _, tb := range tables {
		out.Write(tb.data)
	}
	return out.Bytes()
}
