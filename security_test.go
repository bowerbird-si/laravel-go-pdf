package pdf_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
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
