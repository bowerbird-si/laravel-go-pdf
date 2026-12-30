package pdf

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf16"
)

type fontKind int

const (
	fontKindBase14 fontKind = iota
	fontKindTrueType
)

type fontID struct {
	kind   fontKind
	base14 base14Font
	ttIdx  int
}

type base14Font int

const (
	base14Helvetica base14Font = iota
	base14HelveticaBold
	base14HelveticaOblique
	base14HelveticaBoldOblique
	base14TimesRoman
	base14TimesBold
	base14TimesItalic
	base14TimesBoldItalic
	base14Courier
	base14CourierBold
	base14CourierOblique
	base14CourierBoldOblique
)

func (b base14Font) pdfName() string {
	switch b {
	case base14Helvetica:
		return "Helvetica"
	case base14HelveticaBold:
		return "Helvetica-Bold"
	case base14HelveticaOblique:
		return "Helvetica-Oblique"
	case base14HelveticaBoldOblique:
		return "Helvetica-BoldOblique"
	case base14TimesRoman:
		return "Times-Roman"
	case base14TimesBold:
		return "Times-Bold"
	case base14TimesItalic:
		return "Times-Italic"
	case base14TimesBoldItalic:
		return "Times-BoldItalic"
	case base14Courier:
		return "Courier"
	case base14CourierBold:
		return "Courier-Bold"
	case base14CourierOblique:
		return "Courier-Oblique"
	case base14CourierBoldOblique:
		return "Courier-BoldOblique"
	default:
		return "Times-Roman"
	}
}

func (b base14Font) resourceKey() string {
	return fmt.Sprintf("F%d", int(b)+1)
}

func selectBase14(family string, bold, italic bool) base14Font {
	lower := strings.ToLower(strings.TrimSpace(family))
	isMono := strings.Contains(lower, "mono") ||
		strings.Contains(lower, "courier") ||
		strings.Contains(lower, "consolas") ||
		strings.Contains(lower, "menlo")
	isSans := strings.Contains(lower, "sans") ||
		strings.Contains(lower, "helvetica") ||
		strings.Contains(lower, "arial") ||
		strings.Contains(lower, "inter") ||
		strings.Contains(lower, "system-ui")

	if isMono {
		switch {
		case bold && italic:
			return base14CourierBoldOblique
		case bold:
			return base14CourierBold
		case italic:
			return base14CourierOblique
		default:
			return base14Courier
		}
	}
	if isSans {
		switch {
		case bold && italic:
			return base14HelveticaBoldOblique
		case bold:
			return base14HelveticaBold
		case italic:
			return base14HelveticaOblique
		default:
			return base14Helvetica
		}
	}
	switch {
	case bold && italic:
		return base14TimesBoldItalic
	case bold:
		return base14TimesBold
	case italic:
		return base14TimesItalic
	default:
		return base14TimesRoman
	}
}

func (b base14Font) ascenderRatio() float64 {
	switch b {
	case base14Helvetica, base14HelveticaBold, base14HelveticaOblique, base14HelveticaBoldOblique:
		return 0.718
	case base14Courier, base14CourierBold, base14CourierOblique, base14CourierBoldOblique:
		return 0.629
	default:
		return 0.683
	}
}

func (b base14Font) charWidth1000(winansiByte byte) float64 {
	switch b {
	case base14Courier, base14CourierBold, base14CourierOblique, base14CourierBoldOblique:
		return 600.0
	case base14Helvetica, base14HelveticaBold, base14HelveticaOblique, base14HelveticaBoldOblique:
		base := helveticaWidth(winansiByte)
		if b == base14HelveticaBold || b == base14HelveticaBoldOblique {
			return math.Min(base*1.05, 1000.0)
		}
		return base
	default:
		base := timesWidth(winansiByte)
		if b == base14TimesBold || b == base14TimesBoldItalic {
			return math.Min(base*1.04, 1000.0)
		}
		return base
	}
}

type usedGlyph struct {
	ch    rune
	w1000 uint16
}

type embeddedFont struct {
	family         string
	postscriptName string
	bold           bool
	italic         bool
	data           []byte
	parsed         *sfntFont
	unitsPerEm     uint16
	ascender       int16
	descender      int16
	capHeight      int16
	bbox           [4]int16
	usedGlyphs     map[uint16]usedGlyph
}

func (e *embeddedFont) ascenderRatio() float64 {
	upm := float64(e.unitsPerEm)
	if upm < 1 {
		upm = 1
	}
	asc := float64(e.ascender)
	if asc < 0 {
		asc = 0
	}
	return asc / upm
}

func embeddedFontResourceKey(index int) string {
	return fmt.Sprintf("FT%d", index+1)
}

const maxEmbeddedFontsPerDoc = 64

type sharedFontPayload struct {
	data   []byte
	parsed *sfntFont
}

type fontRegistry struct {
	embedded           []*embeddedFont
	byHash             map[[32]byte]*sharedFontPayload
	usedBase14         map[base14Font]bool
	missingGlyphWarned map[rune]bool
}

func newFontRegistry() *fontRegistry {
	return &fontRegistry{
		byHash:             make(map[[32]byte]*sharedFontPayload),
		usedBase14:         make(map[base14Font]bool),
		missingGlyphWarned: make(map[rune]bool),
	}
}

func (r *fontRegistry) registerFaceWithBudget(reg FontRegistration, budget *resourceBudget, diagnostics *[]Diagnostic) error {
	return r.registerRawWithBudget(reg.Family, reg.Bold, reg.Italic, reg.Data, budget, diagnostics)
}

func (r *fontRegistry) registerRawWithBudget(family string, bold, italic bool, data []byte, budget *resourceBudget, diagnostics *[]Diagnostic) error {
	if len(r.embedded) >= maxEmbeddedFontsPerDoc {
		*diagnostics = append(*diagnostics, Diagnostic{
			Kind:    DiagnosticFont,
			Message: fmt.Sprintf("font %q skipped: exceeded maximum of %d embedded fonts per document", family, maxEmbeddedFontsPerDoc),
		})
		return nil
	}

	sum := sha256.Sum256(data)
	shared, cached := r.byHash[sum]
	if !cached {
		if budget != nil {
			if err := budget.chargeRetainedAsset(len(data)); err != nil {
				return err
			}
		}
		// Clone once BEFORE parsing so all parsed table slices (hmtx, cmap) reference
		// the owned immutable buffer rather than retaining the caller/resolver buffer.
		owned := slices.Clone(data)
		parsed, errMsg := parseSFNT(owned)
		if errMsg != "" {
			*diagnostics = append(*diagnostics, Diagnostic{
				Kind:    DiagnosticFont,
				Message: fmt.Sprintf("font %q rejected: %s", family, errMsg),
			})
			return nil
		}
		shared = &sharedFontPayload{
			data:   owned,
			parsed: parsed,
		}
		r.byHash[sum] = shared
	}

	parsed := shared.parsed
	psName := parsed.postscriptName
	if psName == "" {
		psName = sanitizePSName(family)
	} else {
		psName = sanitizePSName(psName)
	}

	r.embedded = append(r.embedded, &embeddedFont{
		family:         strings.TrimSpace(family),
		postscriptName: psName,
		bold:           bold,
		italic:         italic,
		data:           shared.data,
		parsed:         parsed,
		unitsPerEm:     parsed.unitsPerEm,
		ascender:       parsed.ascender,
		descender:      parsed.descender,
		capHeight:      parsed.capHeight,
		bbox:           parsed.bbox,
		usedGlyphs:     make(map[uint16]usedGlyph),
	})
	return nil
}

func (r *fontRegistry) registerDirectoryFace(name string, data []byte, budget *resourceBudget, diagnostics *[]Diagnostic) error {
	sum := sha256.Sum256(data)
	var parsed *sfntFont
	if shared, ok := r.byHash[sum]; ok {
		parsed = shared.parsed
	} else {
		var errMsg string
		parsed, errMsg = parseSFNT(data)
		if errMsg != "" {
			*diagnostics = append(*diagnostics, Diagnostic{
				Kind:    DiagnosticFont,
				Message: fmt.Sprintf("font %q rejected: %s", name, errMsg),
			})
			return nil
		}
	}
	family := parsed.familyName
	if family == "" {
		base := filepath.Base(name)
		family = strings.TrimSuffix(base, filepath.Ext(base))
		if family == "" {
			family = "Unknown"
		}
	}
	bold := parsed.isBold
	italic := parsed.isItalic
	for _, existing := range r.embedded {
		if strings.EqualFold(existing.family, family) && existing.bold == bold && existing.italic == italic {
			return nil
		}
	}
	return r.registerRawWithBudget(family, bold, italic, data, budget, diagnostics)
}

func (r *fontRegistry) resolve(families []string, bold, italic bool, defaultFont string) fontID {
	for _, fam := range families {
		if idx, ok := r.findEmbedded(fam, bold, italic); ok {
			return fontID{kind: fontKindTrueType, ttIdx: idx}
		}
		if isExplicitBase14Name(fam) {
			b := selectBase14(fam, bold, italic)
			r.usedBase14[b] = true
			return fontID{kind: fontKindBase14, base14: b}
		}
	}
	if idx, ok := r.findEmbedded(defaultFont, bold, italic); ok {
		return fontID{kind: fontKindTrueType, ttIdx: idx}
	}
	primary := defaultFont
	if len(families) > 0 && families[0] != "" {
		primary = families[0]
	}
	b := selectBase14(primary, bold, italic)
	r.usedBase14[b] = true
	return fontID{kind: fontKindBase14, base14: b}
}

func (r *fontRegistry) findEmbedded(family string, bold, italic bool) (int, bool) {
	needle := strings.TrimSpace(family)
	for i, f := range r.embedded {
		if strings.EqualFold(f.family, needle) && f.bold == bold && f.italic == italic {
			return i, true
		}
	}
	for i, f := range r.embedded {
		if strings.EqualFold(f.family, needle) {
			return i, true
		}
	}
	return 0, false
}

func (r *fontRegistry) ascenderRatio(f fontID) float64 {
	if f.kind == fontKindTrueType && f.ttIdx >= 0 && f.ttIdx < len(r.embedded) {
		return r.embedded[f.ttIdx].ascenderRatio()
	}
	return f.base14.ascenderRatio()
}

func (r *fontRegistry) measureText(f fontID, fontSize float64, text string, diagnostics *[]Diagnostic) float64 {
	if f.kind == fontKindBase14 {
		r.usedBase14[f.base14] = true
		total := 0.0
		for _, ch := range text {
			if b, ok := charToWinAnsi(ch); ok {
				total += f.base14.charWidth1000(b)
			} else {
				r.warnMissingGlyph(ch, diagnostics)
				total += f.base14.charWidth1000('?')
			}
		}
		return total * fontSize / 1000.0
	}

	ef := r.embedded[f.ttIdx]
	upm := float64(ef.unitsPerEm)
	if upm < 1 {
		upm = 1
	}
	total := 0.0
	for _, ch := range text {
		if gid, ok := ef.parsed.mapCodepoint(ch); ok {
			adv := ef.parsed.advanceWidth(gid)
			w1000 := uint16(math.Round(float64(adv) * 1000.0 / upm))
			if _, exists := ef.usedGlyphs[gid]; !exists {
				ef.usedGlyphs[gid] = usedGlyph{ch: ch, w1000: w1000}
			}
			total += float64(adv) / upm
		} else {
			r.warnMissingGlyph(ch, diagnostics)
			total += 0.5
		}
	}
	return total * fontSize
}

func (r *fontRegistry) encodeForPDF(f fontID, text string, diagnostics *[]Diagnostic) []byte {
	if f.kind == fontKindBase14 {
		r.usedBase14[f.base14] = true
		out := make([]byte, 0, len(text))
		for _, ch := range text {
			if b, ok := charToWinAnsi(ch); ok {
				out = append(out, b)
			} else {
				r.warnMissingGlyph(ch, diagnostics)
			}
		}
		return out
	}

	ef := r.embedded[f.ttIdx]
	upm := float64(ef.unitsPerEm)
	if upm < 1 {
		upm = 1
	}
	out := make([]byte, 0, len(text)*2)
	for _, ch := range text {
		if gid, ok := ef.parsed.mapCodepoint(ch); ok {
			adv := ef.parsed.advanceWidth(gid)
			w1000 := uint16(math.Round(float64(adv) * 1000.0 / upm))
			if _, exists := ef.usedGlyphs[gid]; !exists {
				ef.usedGlyphs[gid] = usedGlyph{ch: ch, w1000: w1000}
			}
			out = append(out, byte(gid>>8), byte(gid))
		} else {
			r.warnMissingGlyph(ch, diagnostics)
		}
	}
	return out
}

func (r *fontRegistry) warnMissingGlyph(ch rune, diagnostics *[]Diagnostic) {
	if !r.missingGlyphWarned[ch] {
		r.missingGlyphWarned[ch] = true
		*diagnostics = append(*diagnostics, Diagnostic{
			Kind:    DiagnosticMissingGlyph,
			Message: fmt.Sprintf("character U+%04X has no glyph in the active font", ch),
		})
	}
}

func (r *fontRegistry) findUnicodeFallback(ch rune, bold, italic bool) (fontID, bool) {
	for pass := 0; pass < 2; pass++ {
		for i, ef := range r.embedded {
			if pass == 0 && (ef.bold != bold || ef.italic != italic) {
				continue
			}
			if _, ok := ef.parsed.mapCodepoint(ch); ok {
				return fontID{kind: fontKindTrueType, ttIdx: i}, true
			}
		}
	}
	return fontID{}, false
}

// fontDirectoryCache caches only raw font bytes across renders, never per-document glyph state.
type fontDirectoryCache struct {
	entries map[string]cachedFontFile
}

type cachedFontFile struct {
	size    int64
	modTime time.Time
	data    []byte
}

func (c *fontDirectoryCache) registerFonts(options *EngineOptions, fonts *fontRegistry, budget *resourceBudget, diagnostics *[]Diagnostic) error {
	limits := options.Limits
	entriesLeft := limits.MaxFontDirEntries
	bytesLeft := limits.MaxFontDirBytes
	oldCache := c.entries
	c.entries = make(map[string]cachedFontFile)

	for _, dirPath := range options.FontDirs {
		if strings.TrimSpace(dirPath) == "" {
			continue
		}
		root, err := os.OpenRoot(dirPath)
		if err != nil {
			continue
		}
		// Enumerate through the open root handle in bounded chunks so large directories
		// fail MaxFontDirEntries without reading or sorting unbounded entries or re-resolving dirPath.
		dirFile, err := root.Open(".")
		if err != nil {
			_ = root.Close()
			continue
		}
		var candidates []string
		for {
			chunkSize := 256
			if entriesLeft < 256 {
				chunkSize = entriesLeft + 1
			}
			dirEntries, readErr := dirFile.ReadDir(chunkSize)
			for _, ent := range dirEntries {
				if entriesLeft <= 0 {
					_ = dirFile.Close()
					_ = root.Close()
					return newError(ErrLimitExceeded, "font directory entry count exceeded limit")
				}
				entriesLeft--
				name := ent.Name()
				if strings.EqualFold(filepath.Ext(name), ".ttf") {
					candidates = append(candidates, name)
				}
			}
			if errors.Is(readErr, io.EOF) {
				break
			}
			if readErr != nil {
				break
			}
		}
		_ = dirFile.Close()
		slices.Sort(candidates)
		for _, name := range candidates {
			f, info, err := openRegularInRoot(root, name)
			if err != nil {
				continue
			}
			maxSize := bytesLeft
			if limits.MaxAssetBytes < maxSize {
				maxSize = limits.MaxAssetBytes
			}
			key := filepath.Join(dirPath, name)
			if info.Size() > int64(maxSize) {
				_ = f.Close()
				_ = root.Close()
				return newError(ErrLimitExceeded, fmt.Sprintf("directory font %q exceeds byte limit", key))
			}
			var raw []byte
			if prev, ok := oldCache[key]; ok && prev.size == info.Size() && prev.modTime.Equal(info.ModTime()) {
				_ = f.Close()
				raw = prev.data
			} else {
				raw, err = readBoundedFile(f, info.Size(), maxSize)
				_ = f.Close()
				if err != nil {
					_ = root.Close()
					return err
				}
			}
			if len(raw) > bytesLeft {
				_ = root.Close()
				return newError(ErrLimitExceeded, "aggregate font directory bytes exceeded limit")
			}
			bytesLeft -= len(raw)
			if int64(len(raw)) == info.Size() {
				c.entries[key] = cachedFontFile{size: info.Size(), modTime: info.ModTime(), data: raw}
			}
			if err := fonts.registerDirectoryFace(name, raw, budget, diagnostics); err != nil {
				_ = root.Close()
				return err
			}
		}
		_ = root.Close()
	}
	return nil
}

// --- Pure-Go minimal SFNT / TrueType parser with fail-closed OS/2 checks ---

type sfntFont struct {
	tables         map[string][]byte
	unitsPerEm     uint16
	ascender       int16
	descender      int16
	capHeight      int16
	bbox           [4]int16
	numHMetrics    uint16
	hmtx           []byte
	cmapFormat12   []cmapGroup12
	cmapFormat4    *cmapSubtable4
	familyName     string
	postscriptName string
	isBold         bool
	isItalic       bool
}

type cmapGroup12 struct {
	startChar  uint32
	endChar    uint32
	startGlyph uint32
}

type cmapSubtable4 struct {
	data          []byte
	segCount      int
	endCodesOff   int
	startCodesOff int
	idDeltaOff    int
	idRangeOff    int
}

func parseSFNT(data []byte) (*sfntFont, string) {
	if len(data) < 12 {
		return nil, "could not be parsed as TrueType/OpenType"
	}
	sfntVer := binary.BigEndian.Uint32(data[0:4])
	if sfntVer != 0x00010000 && sfntVer != 0x74727565 && sfntVer != 0x4F54544F {
		return nil, "could not be parsed as TrueType/OpenType"
	}
	numTables := int(binary.BigEndian.Uint16(data[4:6]))
	if numTables == 0 || 12+numTables*16 > len(data) {
		return nil, "could not be parsed as TrueType/OpenType"
	}

	tables := make(map[string][]byte, numTables)
	os2Count := 0
	os2Valid := false
	var os2Data []byte

	for i := 0; i < numTables; i++ {
		rec := 12 + i*16
		tag := string(data[rec : rec+4])
		off := uint64(binary.BigEndian.Uint32(data[rec+8 : rec+12]))
		length := uint64(binary.BigEndian.Uint32(data[rec+12 : rec+16]))
		inBounds := off <= uint64(len(data)) && length <= uint64(len(data))-off
		if tag == "OS/2" {
			os2Count++
			if inBounds {
				os2Data = data[off : off+length]
				os2Valid = true
			} else {
				os2Valid = false
			}
		}
		if inBounds {
			if _, exists := tables[tag]; !exists {
				tables[tag] = data[off : off+length]
			}
		}
	}

	// Fail-closed OS/2 validation: exactly one in-bounds OS/2 record, version <= 5,
	// full version length present, and embedding permitted (fsType).
	if os2Count == 0 {
		return nil, "missing OS/2 table"
	}
	if os2Count != 1 || !os2Valid || len(os2Data) < 78 {
		return nil, "unreadable OS/2 table"
	}
	os2Ver := binary.BigEndian.Uint16(os2Data[0:2])
	if os2Ver > 5 {
		return nil, "unreadable OS/2 table"
	}
	minOS2Len := 78
	switch os2Ver {
	case 1:
		minOS2Len = 86
	case 2, 3, 4:
		minOS2Len = 96
	case 5:
		minOS2Len = 100
	}
	if len(os2Data) < minOS2Len {
		return nil, "unreadable OS/2 table"
	}
	fsType := binary.BigEndian.Uint16(os2Data[8:10])
	if (fsType & (0x0002 | 0x0200)) != 0 {
		return nil, "restricts embedding (OS/2 fsType)"
	}

	// Only TrueType outlines (glyf) are supported for CIDFontType2 /FontFile2.
	if _, ok := tables["glyf"]; !ok {
		return nil, "has no TrueType glyf table for PDF CIDFontType2 embedding"
	}

	unitsPerEm := uint16(1000)
	ascender := int16(800)
	descender := int16(-200)
	bbox := [4]int16{0, descender, 1000, ascender}
	var numHMetrics uint16

	if head, ok := tables["head"]; ok && len(head) >= 54 {
		upm := binary.BigEndian.Uint16(head[18:20])
		if upm == 0 {
			return nil, "invalid unitsPerEm=0 in head table"
		}
		unitsPerEm = upm
		bbox = [4]int16{
			int16(binary.BigEndian.Uint16(head[36:38])),
			int16(binary.BigEndian.Uint16(head[38:40])),
			int16(binary.BigEndian.Uint16(head[40:42])),
			int16(binary.BigEndian.Uint16(head[42:44])),
		}
	}
	if hhea, ok := tables["hhea"]; ok && len(hhea) >= 36 {
		ascender = int16(binary.BigEndian.Uint16(hhea[4:6]))
		descender = int16(binary.BigEndian.Uint16(hhea[6:8]))
		numHMetrics = binary.BigEndian.Uint16(hhea[34:36])
	}

	capHeight := ascender
	if os2Ver >= 2 && len(os2Data) >= 90 {
		capHeight = int16(binary.BigEndian.Uint16(os2Data[88:90]))
	}
	usWeightClass := binary.BigEndian.Uint16(os2Data[4:6])
	fsSelection := binary.BigEndian.Uint16(os2Data[62:64])
	isBold := (fsSelection&0x0020) != 0 || usWeightClass >= 600
	isItalic := (fsSelection & (0x0001 | 0x0200)) != 0

	f := &sfntFont{
		tables:      tables,
		unitsPerEm:  unitsPerEm,
		ascender:    ascender,
		descender:   descender,
		capHeight:   capHeight,
		bbox:        bbox,
		numHMetrics: numHMetrics,
		hmtx:        tables["hmtx"],
		isBold:      isBold,
		isItalic:    isItalic,
	}

	if cmapData, ok := tables["cmap"]; ok {
		f.parseCmap(cmapData)
	}
	if nameData, ok := tables["name"]; ok {
		f.familyName = readSFNTName(nameData, 1)
		f.postscriptName = readSFNTName(nameData, 6)
	}
	return f, ""
}

func (f *sfntFont) parseCmap(cmap []byte) {
	if len(cmap) < 4 {
		return
	}
	cmapLen := uint64(len(cmap))
	numSubtables := uint64(binary.BigEndian.Uint16(cmap[2:4]))
	if 4+numSubtables*8 > cmapLen {
		return
	}
	visited := make(map[uint64]bool)
	validationBudget := 100_000
	for i := uint64(0); i < numSubtables; i++ {
		if validationBudget <= 0 {
			break
		}
		rec := int(4 + i*8)
		off := uint64(binary.BigEndian.Uint32(cmap[rec+4 : rec+8]))
		if visited[off] {
			continue
		}
		visited[off] = true
		if off >= cmapLen || cmapLen-off < 2 {
			continue
		}
		sub := cmap[int(off):]
		subLen := uint64(len(sub))
		format := binary.BigEndian.Uint16(sub[0:2])
		if format == 12 && subLen >= 16 && len(f.cmapFormat12) == 0 {
			numGroupsU := uint64(binary.BigEndian.Uint32(sub[12:16]))
			maxGroups := (subLen - 16) / 12
			if numGroupsU == 0 || numGroupsU > maxGroups || numGroupsU > uint64(validationBudget) {
				continue
			}
			numGroups := int(numGroupsU)
			validationBudget -= numGroups
			groups := make([]cmapGroup12, 0, numGroups)
			valid := true
			for g := 0; g < numGroups; g++ {
				goff := 16 + g*12
				grp := cmapGroup12{
					startChar:  binary.BigEndian.Uint32(sub[goff : goff+4]),
					endChar:    binary.BigEndian.Uint32(sub[goff+4 : goff+8]),
					startGlyph: binary.BigEndian.Uint32(sub[goff+8 : goff+12]),
				}
				if grp.startChar > grp.endChar {
					valid = false
					break
				}
				if g > 0 && grp.startChar <= groups[g-1].endChar {
					valid = false
					break
				}
				groups = append(groups, grp)
			}
			if valid && len(groups) > 0 {
				f.cmapFormat12 = groups
			}
		} else if format == 4 && subLen >= 14 && f.cmapFormat4 == nil {
			segCountX2 := uint64(binary.BigEndian.Uint16(sub[6:8]))
			if segCountX2 == 0 || segCountX2%2 != 0 {
				continue
			}
			segCount := int(segCountX2 / 2)
			if segCount > validationBudget {
				continue
			}
			endCodesOff := uint64(14)
			startCodesOff := endCodesOff + segCountX2 + 2
			idDeltaOff := startCodesOff + segCountX2
			idRangeOff := idDeltaOff + segCountX2
			if idRangeOff+segCountX2 > subLen {
				continue
			}
			validationBudget -= segCount
			// Validate monotonic endCodes and startCode <= endCode once so mapCodepoint can binary-search safely.
			valid := true
			var prevEnd uint16
			for i := 0; i < segCount; i++ {
				endCode := binary.BigEndian.Uint16(sub[int(endCodesOff)+i*2 : int(endCodesOff)+i*2+2])
				startCode := binary.BigEndian.Uint16(sub[int(startCodesOff)+i*2 : int(startCodesOff)+i*2+2])
				if startCode > endCode || (i > 0 && endCode < prevEnd) {
					valid = false
					break
				}
				prevEnd = endCode
			}
			if valid {
				f.cmapFormat4 = &cmapSubtable4{
					data:          sub,
					segCount:      segCount,
					endCodesOff:   int(endCodesOff),
					startCodesOff: int(startCodesOff),
					idDeltaOff:    int(idDeltaOff),
					idRangeOff:    int(idRangeOff),
				}
			}
		}
	}
}

func (f *sfntFont) mapCodepoint(ch rune) (uint16, bool) {
	if ch < 0 {
		return 0, false
	}
	cp := uint32(ch)
	if len(f.cmapFormat12) > 0 {
		idx := sort.Search(len(f.cmapFormat12), func(i int) bool {
			return f.cmapFormat12[i].endChar >= cp
		})
		if idx < len(f.cmapFormat12) {
			g := f.cmapFormat12[idx]
			if cp >= g.startChar && cp <= g.endChar {
				gid := g.startGlyph + (cp - g.startChar)
				if gid > 0 && gid <= 0xFFFF {
					return uint16(gid), true
				}
			}
		}
		return 0, false
	}
	if f.cmapFormat4 != nil && cp <= 0xFFFF {
		c4 := f.cmapFormat4
		u := uint16(cp)
		i := sort.Search(c4.segCount, func(k int) bool {
			endCode := binary.BigEndian.Uint16(c4.data[c4.endCodesOff+k*2 : c4.endCodesOff+k*2+2])
			return endCode >= u
		})
		if i < c4.segCount {
			startCode := binary.BigEndian.Uint16(c4.data[c4.startCodesOff+i*2 : c4.startCodesOff+i*2+2])
			if u < startCode {
				return 0, false
			}
			idDelta := int16(binary.BigEndian.Uint16(c4.data[c4.idDeltaOff+i*2 : c4.idDeltaOff+i*2+2]))
			rangeOffPos := c4.idRangeOff + i*2
			idRangeOffset := int(binary.BigEndian.Uint16(c4.data[rangeOffPos : rangeOffPos+2]))
			var gid uint16
			if idRangeOffset == 0 {
				gid = uint16(int(u) + int(idDelta))
			} else {
				glyphAddr := rangeOffPos + idRangeOffset + int(u-startCode)*2
				if glyphAddr < 0 || glyphAddr+2 > len(c4.data) {
					return 0, false
				}
				gid = binary.BigEndian.Uint16(c4.data[glyphAddr : glyphAddr+2])
				if gid != 0 {
					gid = uint16(int(gid) + int(idDelta))
				}
			}
			if gid == 0 {
				return 0, false
			}
			return gid, true
		}
	}
	return 0, false
}

func (f *sfntFont) advanceWidth(gid uint16) uint16 {
	if len(f.hmtx) < 2 || f.numHMetrics == 0 {
		return 500
	}
	idx := int(gid)
	if idx >= int(f.numHMetrics) {
		idx = int(f.numHMetrics) - 1
	}
	off := idx * 4
	if off+2 > len(f.hmtx) {
		return 500
	}
	return binary.BigEndian.Uint16(f.hmtx[off : off+2])
}

func readSFNTName(name []byte, targetID uint16) string {
	if len(name) < 6 {
		return ""
	}
	count := int(binary.BigEndian.Uint16(name[2:4]))
	strOff := int(binary.BigEndian.Uint16(name[4:6]))
	if 6+count*12 > len(name) || strOff > len(name) {
		return ""
	}
	for i := 0; i < count; i++ {
		rec := 6 + i*12
		platformID := binary.BigEndian.Uint16(name[rec : rec+2])
		nameID := binary.BigEndian.Uint16(name[rec+6 : rec+8])
		length := int(binary.BigEndian.Uint16(name[rec+8 : rec+10]))
		offset := int(binary.BigEndian.Uint16(name[rec+10 : rec+12]))
		if nameID != targetID || length == 0 {
			continue
		}
		start := strOff + offset
		if start < 0 || start+length > len(name) {
			continue
		}
		raw := name[start : start+length]
		if platformID == 3 || platformID == 0 {
			if len(raw)%2 == 0 {
				u16s := make([]uint16, len(raw)/2)
				for j := range u16s {
					u16s[j] = binary.BigEndian.Uint16(raw[j*2 : j*2+2])
				}
				if s := string(utf16.Decode(u16s)); s != "" {
					return s
				}
			}
		} else if platformID == 1 {
			if s := string(raw); s != "" {
				return s
			}
		}
	}
	return ""
}

func isExplicitBase14Name(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "helvetica", "times", "times-roman", "times new roman", "courier", "courier new", "arial":
		return true
	default:
		return false
	}
}

func sanitizePSName(name string) string {
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			b.WriteByte(c)
		}
	}
	if b.Len() == 0 {
		return "EmbeddedFont"
	}
	return b.String()
}

// charToWinAnsi maps a Unicode scalar to PDF WinAnsiEncoding (Windows-1252) byte.
func charToWinAnsi(ch rune) (byte, bool) {
	if (ch >= 0x20 && ch <= 0x7E) || (ch >= 0xA0 && ch <= 0xFF) {
		return byte(ch), true
	}
	switch ch {
	case '\u20AC':
		return 0x80, true
	case '\u201A':
		return 0x82, true
	case '\u0192':
		return 0x83, true
	case '\u201E':
		return 0x84, true
	case '\u2026':
		return 0x85, true
	case '\u2020':
		return 0x86, true
	case '\u2021':
		return 0x87, true
	case '\u02C6':
		return 0x88, true
	case '\u2030':
		return 0x89, true
	case '\u0160':
		return 0x8A, true
	case '\u2039':
		return 0x8B, true
	case '\u0152':
		return 0x8C, true
	case '\u017D':
		return 0x8E, true
	case '\u2018':
		return 0x91, true
	case '\u2019':
		return 0x92, true
	case '\u201C':
		return 0x93, true
	case '\u201D':
		return 0x94, true
	case '\u2022':
		return 0x95, true
	case '\u2013':
		return 0x96, true
	case '\u2014':
		return 0x97, true
	case '\u02DC':
		return 0x98, true
	case '\u2122':
		return 0x99, true
	case '\u0161':
		return 0x9A, true
	case '\u203A':
		return 0x9B, true
	case '\u0153':
		return 0x9C, true
	case '\u017E':
		return 0x9E, true
	case '\u0178':
		return 0x9F, true
	default:
		return 0, false
	}
}

// Source: Adobe PostScript Core 14 AFMs (Core14_AFMs.zip), using WX advances in
// 1/1000 em (Adobe Technical Note #5004, Adobe Font Metrics File Format
// Specification v4.1). ISO 32000-1:2008 §9.6.2.2 defines the standard 14 fonts.
// These compact WinAnsi tables approximate widths outside the covered subset.
func helveticaWidth(b byte) float64 {
	switch b {
	case ' ', '!', ',', '.', ':', ';', 'I', 'i', 'l', '/', '\\', '[', ']':
		return 278.0
	case '\'':
		return 191.0
	case '"', '(', ')', '-', 'r', 't', 'f':
		return 333.0
	case 'j':
		return 222.0
	case 'J', 'c', 'k', 's', 'v', 'x', 'y', 'z':
		return 500.0
	case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9',
		'a', 'b', 'd', 'e', 'g', 'h', 'n', 'o', 'p', 'q', 'u',
		'$', '?', 0x80, 0xA3:
		return 556.0
	case 'A', 'B', 'E', 'K', 'P', 'S', 'V', 'X', 'Y':
		return 667.0
	case 'C', 'D', 'H', 'N', 'R', 'U', 'w':
		return 722.0
	case 'F', 'T', 'Z', 'L':
		return 611.0
	case 'G', 'O', 'Q':
		return 778.0
	case 'M', 'm':
		return 833.0
	case 'W':
		return 944.0
	case 0x97:
		return 1000.0
	case 0x95:
		return 350.0
	default:
		return 556.0
	}
}

func timesWidth(b byte) float64 {
	switch b {
	case ' ', ',', '.', ';':
		return 250.0
	case '!', ':', '(', ')', '-', 'I', 'r', '[', ']', 'f':
		return 333.0
	case '\'':
		return 180.0
	case 'i', 'j', 'l', 't', '/', '\\':
		return 278.0
	case 'a', 'c', 'e', 'z':
		return 444.0
	case 's', 'J':
		return 389.0
	case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9',
		'b', 'd', 'g', 'h', 'k', 'n', 'o', 'p', 'q', 'u', 'v', 'x', 'y',
		'$', 0x80, 0xA3:
		return 500.0
	case 'm':
		return 778.0
	case 'w', 'A', 'D', 'G', 'H', 'K', 'N', 'O', 'Q', 'U', 'V', 'X', 'Y':
		return 722.0
	case 'B', 'C', 'R':
		return 667.0
	case 'E', 'L', 'T', 'Z':
		return 611.0
	case 'F', 'P', 'S':
		return 556.0
	case 'M':
		return 889.0
	case 'W':
		return 944.0
	case 0x97:
		return 1000.0
	case 0x95:
		return 350.0
	default:
		return 500.0
	}
}
