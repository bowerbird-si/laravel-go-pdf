package pdf

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"
)

func TestPreflightHTMLTokens(t *testing.T) {
	limits := DefaultResourceLimits()
	limits.MaxNestingDepth = 4
	limits.MaxHTMLNodes = 32
	for _, input := range []string{strings.Repeat("<div/>", 9), strings.Repeat("x<br>", 17)} {
		if _, err := preflightHTMLTokens(input, limits); !errors.Is(err, ErrLimitExceeded) {
			t.Fatalf("preflight: %v", err)
		}
	}
}

func TestRevision6Output(t *testing.T) {
	doc := NewDocument().LoadHTML(`<title>Private title</title><h1>Private heading</h1><a href="https://example.com/private">Private text</a>`)
	doc.SetOutline(true)
	if _, err := doc.Output(); err != nil {
		t.Fatal(err)
	}
	for _, alg := range []string{"RC4", "AES-128"} {
		if err := doc.SetEncryption("user", "owner", []string{alg}); !errors.Is(err, ErrUnsupported) {
			t.Fatal(err)
		}
		if data, err := doc.Output(); data != nil || !errors.Is(err, ErrUnsupported) {
			t.Fatalf("output after %s: %v", alg, err)
		}
	}
	for _, args := range [][2]string{{"", "owner"}, {"user", ""}, {"same", "same"}, {strings.Repeat("a", 128), "owner"}} {
		if err := doc.SetEncryption(args[0], args[1], nil); !errors.Is(err, ErrInvalidConfig) {
			t.Fatal(err)
		}
	}
	if err := doc.SetEncryption("user", "owner", []string{"unknown"}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatal(err)
	}
	if err := doc.SetEncryption("user", "owner", []string{"print", "copy"}); err != nil {
		t.Fatal(err)
	}
	first, err := doc.OutputWithOptions(OutputOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{"%PDF-2.0", "/Encrypt ", "/CFM /AESV3", "/R 6", "/P -3372 ", "/Perms <", "/ID ["} {
		if !bytes.Contains(first, []byte(marker)) {
			t.Errorf("missing %s", marker)
		}
	}
	for _, plain := range []string{"Private", "example.com", "laravel-go-pdf"} {
		if bytes.Contains(first, []byte(plain)) {
			t.Errorf("found %s", plain)
		}
	}
	if err = doc.SetEncryption("user", "owner", []string{"print", "copy"}); err != nil {
		t.Fatal(err)
	}
	second, err := doc.OutputWithOptions(OutputOptions{})
	if err != nil || bytes.Equal(first, second) {
		t.Fatalf("fresh output: %v", err)
	}
	if err = doc.SetEncryption("user", "owner", []string{"bad"}); err == nil {
		t.Fatal("accepted permission")
	}
	doc.LoadHTML("<p>Replacement</p>")
	if data, err := doc.Output(); data != nil || !errors.Is(err, ErrInvalidConfig) {
		t.Fatal(err)
	}
}

func TestSubsetCompositeGlyphs(t *testing.T) {
	be := binary.BigEndian
	for _, format := range []uint16{0, 1} {
		// Glyph 3 references 2 and 1. Only glyph 4 should disappear.
		tables := map[string][]byte{"head": make([]byte, 54), "maxp": make([]byte, 6), "loca": make([]byte, 24), "glyf": make([]byte, 62), "OS/2": make([]byte, 10)}
		be.PutUint16(tables["head"][50:], format)
		be.PutUint16(tables["maxp"][4:], 5)
		for i, offset := range []int{0, 10, 20, 30, 52, 62} {
			if format == 0 {
				be.PutUint16(tables["loca"][2*i:], uint16(offset/2))
			} else {
				be.PutUint32(tables["loca"][4*i:], uint32(offset))
			}
		}
		g := tables["glyf"][30:]
		be.PutUint16(g, 65535)
		be.PutUint16(g[10:], 32)
		be.PutUint16(g[12:], 2)
		be.PutUint16(g[18:], 1)
		font := &embeddedFont{parsed: &sfntFont{tables: tables}, data: make([]byte, 512), usedGlyphs: map[uint16]usedGlyph{3: {}}}
		out, ok := subsetTrueType(font)
		if !ok || fontChecksum(out) != 0xb1b0afba {
			t.Fatal("invalid font checksum")
		}
		for i := 0; i < len(tables); i++ {
			rec := out[12+16*i:]
			if string(rec[:4]) == "glyf" {
				start := be.Uint32(rec[8:])
				size := be.Uint32(rec[12:])
				if size != 52 || !bytes.Equal(out[start:start+size], tables["glyf"][:52]) {
					t.Fatal("unexpected glyph data")
				}
			}
		}
		be.PutUint16(tables["OS/2"][8:], 0x100)
		if _, ok := subsetTrueType(font); ok {
			t.Fatal("fsType forbids subsetting")
		}
		be.PutUint16(tables["OS/2"][8:], 0)
		be.PutUint16(g[18:], 5)
		if _, ok := subsetTrueType(font); ok {
			t.Fatal("component outside maxp")
		}
	}
}

func TestBlockBoxSizing(t *testing.T) {
	for _, tc := range []struct {
		mode string
		w, h float64
	}{{"border-box", 100, 60}, {"content-box", 124, 84}} {
		doc := NewDocument().LoadHTML(`<div style="width:100pt;height:60pt;padding:10pt;border:2pt solid black;background-color:red;box-sizing:` + tc.mode + `">x</div>`)
		if err := doc.Render(); err != nil {
			t.Fatal(err)
		}
		found := false
		for _, op := range doc.laidOut.pages[0].ops {
			for _, part := range op.group {
				if part.kind == paintRect && part.w == tc.w && part.h == tc.h {
					found = true
				}
			}
		}
		if !found {
			t.Errorf("%s: expected %g by %g background", tc.mode, tc.w, tc.h)
		}
	}
}

func TestRevision6Permissions(t *testing.T) {
	for _, tc := range []struct {
		name string
		bits int32
	}{
		{"print", 4}, {"modify", 8}, {"copy", 16}, {"add", 32}, {"annotate", 32}, {"fill-forms", 256}, {"accessibility", 0}, {"assemble", 1024}, {"print-high-resolution", 2052},
	} {
		p, err := protectionFor("user", "owner", []string{tc.name})
		if err != nil || p.permissions != (-3392|tc.bits) {
			t.Errorf("permission %s: %v", tc.name, err)
		}
	}
}
