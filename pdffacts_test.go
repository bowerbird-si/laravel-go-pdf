package pdf_test

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
)

type pdfObject struct {
	dict   string
	stream []byte
}

func (o *pdfObject) decodedStream() []byte {
	if len(o.stream) == 0 {
		return nil
	}
	if strings.Contains(o.dict, "/FlateDecode") {
		r, err := zlib.NewReader(bytes.NewReader(o.stream))
		if err == nil {
			defer func() { _ = r.Close() }()
			if out, err := io.ReadAll(r); err == nil {
				return out
			}
		}
	}
	return o.stream
}

type textPosition struct {
	text string
	left float64
	top  float64
}

type outlineFact struct {
	title           string
	parentTitle     string
	firstChildTitle string
	nextTitle       string
	destPage        int
	isRootChild     bool
}

type pdfFacts struct {
	headerValid         bool
	pdfVersion          string
	pageCount           int
	mediaBoxesPt        [][4]float64
	info                map[string]string
	pageTexts           []string
	pageTextPositions   [][]textPosition
	pageRGBColors       [][][3]uint8
	pageGraphics        [][]string
	imageCount          int
	imageXObjectCount   int
	annotationURLs      []string
	internalGoToCount   int
	outlineTitles       []string
	outlines            []outlineFact
	embeddedUnicodeFont bool
	hasUncompressed     bool
	rawStreams          [][]byte
}

func parsePDFFacts(data []byte) pdfFacts {
	headerValid, version := parsePDFHeader(data)
	objects := parsePDFObjects(data)
	info := parsePDFInfoDict(objects)
	fontCMaps := parsePDFFontCMaps(objects)

	hasType0ToUnicode := false
	hasFontFile2 := false
	imgXObjCount := 0
	for _, obj := range objects {
		if strings.Contains(obj.dict, "/Subtype /Type0") && strings.Contains(obj.dict, "/ToUnicode") {
			hasType0ToUnicode = true
		}
		if strings.Contains(obj.dict, "/FontFile2") {
			hasFontFile2 = true
		}
		if strings.Contains(obj.dict, "/Subtype /Image") && !strings.Contains(obj.dict, "/ColorSpace /DeviceGray") {
			imgXObjCount++
		}
	}
	if imgXObjCount == 0 {
		for _, obj := range objects {
			if strings.Contains(obj.dict, "/Subtype /Image") {
				imgXObjCount++
			}
		}
	}

	pageIDs := findOrderedPageIDs(objects)
	facts := pdfFacts{
		headerValid:         headerValid,
		pdfVersion:          version,
		pageCount:           len(pageIDs),
		info:                info,
		imageXObjectCount:   imgXObjCount,
		embeddedUnicodeFont: hasType0ToUnicode && hasFontFile2,
	}

	for _, pid := range pageIDs {
		pobj, ok := objects[pid]
		if !ok {
			continue
		}
		mb, _ := parseMediaBox(pobj.dict)
		facts.mediaBoxesPt = append(facts.mediaBoxesPt, mb)
		fontMap := parsePageFontMap(pobj.dict)

		var textOut strings.Builder
		var positions []textPosition
		var colors [][3]uint8
		var graphics []string
		var rawStream []byte

		if cid, ok := extractRef(pobj.dict, "/Contents"); ok {
			if cobj, ok := objects[cid]; ok {
				if !strings.Contains(cobj.dict, "/FlateDecode") {
					facts.hasUncompressed = true
				}
				rawStream = cobj.decodedStream()
				for _, line := range strings.Split(string(rawStream), "\n") {
					trimmed := strings.TrimSpace(line)
					fields := strings.Fields(trimmed)
					if len(fields) > 0 {
						op := fields[len(fields)-1]
						switch op {
						case "re", "rg", "RG", "w", "m", "l", "f", "S", "B", "Do", "W":
							graphics = append(graphics, trimmed)
						}
					}
				}
				parseContentStream(rawStream, mb, fontMap, fontCMaps, &textOut, &positions, &colors, &facts.imageCount)
			}
		}
		facts.pageTexts = append(facts.pageTexts, collapseWS(textOut.String()))
		facts.pageTextPositions = append(facts.pageTextPositions, positions)
		facts.pageRGBColors = append(facts.pageRGBColors, colors)
		facts.pageGraphics = append(facts.pageGraphics, graphics)
		facts.rawStreams = append(facts.rawStreams, rawStream)

		for _, aid := range extractRefArray(pobj.dict, "/Annots") {
			if aobj, ok := objects[aid]; ok {
				if uri, ok := extractPDFString(aobj.dict, "/URI"); ok {
					facts.annotationURLs = append(facts.annotationURLs, uri)
				}
				if strings.Contains(aobj.dict, "/S /GoTo") || strings.Contains(aobj.dict, "/Dest") {
					facts.internalGoToCount++
				}
			}
		}
	}

	// Outlines
	var outlineRoot int
	for _, obj := range objects {
		if strings.Contains(obj.dict, "/Type /Catalog") {
			if r, ok := extractRef(obj.dict, "/Outlines"); ok {
				outlineRoot = r
			}
		}
	}
	titles := make(map[int]string)
	for id, obj := range objects {
		if strings.Contains(obj.dict, "/Parent") {
			if t, ok := extractPDFString(obj.dict, "/Title"); ok {
				titles[id] = t
				facts.outlineTitles = append(facts.outlineTitles, t)
			}
		}
	}
	for id, title := range titles {
		dict := objects[id].dict
		pRef, _ := extractRef(dict, "/Parent")
		fRef, _ := extractRef(dict, "/First")
		nRef, _ := extractRef(dict, "/Next")
		destPage := 0
		if idx := strings.Index(dict, "/Dest"); idx >= 0 {
			rest := dict[idx+5:]
			if open := strings.IndexByte(rest, '['); open >= 0 {
				if closeIdx := strings.IndexByte(rest[open+1:], ']'); closeIdx >= 0 {
					parts := strings.Fields(rest[open+1 : open+1+closeIdx])
					if len(parts) >= 3 && parts[1] == "0" && parts[2] == "R" {
						if targetID, err := strconv.Atoi(parts[0]); err == nil {
							for pi, pid := range pageIDs {
								if pid == targetID {
									destPage = pi + 1
									break
								}
							}
						}
					}
				}
			}
		}
		facts.outlines = append(facts.outlines, outlineFact{
			title:           title,
			parentTitle:     titles[pRef],
			firstChildTitle: titles[fRef],
			nextTitle:       titles[nRef],
			destPage:        destPage,
			isRootChild:     outlineRoot > 0 && pRef == outlineRoot,
		})
	}

	return facts
}

func (f *pdfFacts) textPages(probe string) []int {
	needle := collapseWS(probe)
	var pages []int
	for i, text := range f.pageTexts {
		if strings.Contains(text, needle) {
			pages = append(pages, i+1)
		}
	}
	return pages
}

func (f *pdfFacts) firstPositionPt(probe string) (float64, float64, bool) {
	if len(f.pageTextPositions) == 0 {
		return 0, 0, false
	}
	for _, tp := range f.pageTextPositions[0] {
		if strings.Contains(tp.text, probe) {
			return tp.left, tp.top, true
		}
	}
	return 0, 0, false
}

func (f *pdfFacts) rgbPresent(target [3]uint8) bool {
	if len(f.pageRGBColors) == 0 {
		return false
	}
	absDiff := func(a, b uint8) uint8 {
		if a > b {
			return a - b
		}
		return b - a
	}
	for _, c := range f.pageRGBColors[0] {
		if absDiff(c[0], target[0]) <= 2 && absDiff(c[1], target[1]) <= 2 && absDiff(c[2], target[2]) <= 2 {
			return true
		}
	}
	return false
}

func parsePDFHeader(data []byte) (bool, string) {
	end := bytes.IndexAny(data, "\r\n")
	if end < 0 {
		end = min(len(data), 16)
	}
	hdr := string(data[:end])
	if strings.HasPrefix(hdr, "%PDF-") {
		return true, strings.TrimSpace(strings.TrimPrefix(hdr, "%PDF-"))
	}
	return false, ""
}

func parsePDFObjects(data []byte) map[int]*pdfObject {
	objs := make(map[int]*pdfObject)
	i := 0
	for i < len(data) {
		id, bodyStart, ok := matchObjHeader(data, i)
		if !ok {
			i++
			continue
		}
		search := data[bodyStart:]
		endOff := bytes.Index(search, []byte("endobj"))
		if endOff < 0 {
			endOff = len(search)
		}
		slice := search[:endOff]
		if spos := bytes.Index(slice, []byte("stream")); spos >= 0 {
			dictStr := string(slice[:spos])
			dStart := spos + len("stream")
			if dStart < len(slice) && slice[dStart] == '\r' {
				dStart++
			}
			if dStart < len(slice) && slice[dStart] == '\n' {
				dStart++
			}
			dEnd := bytes.Index(slice[dStart:], []byte("endstream"))
			if dEnd < 0 {
				dEnd = len(slice) - dStart
			}
			raw := make([]byte, dEnd)
			copy(raw, slice[dStart:dStart+dEnd])
			length, hasLen := extractInt(dictStr, "/Length")
			for len(raw) > 0 && (raw[len(raw)-1] == '\n' || raw[len(raw)-1] == '\r') {
				if hasLen && len(raw) <= length {
					break
				}
				raw = raw[:len(raw)-1]
			}
			objs[id] = &pdfObject{dict: dictStr, stream: raw}
		} else {
			objs[id] = &pdfObject{dict: string(slice)}
		}
		i = bodyStart + endOff + len("endobj")
	}
	return objs
}

func matchObjHeader(data []byte, pos int) (int, int, bool) {
	if pos > 0 && data[pos-1] != '\n' && data[pos-1] != '\r' {
		return 0, 0, false
	}
	if pos >= len(data) || data[pos] < '0' || data[pos] > '9' {
		return 0, 0, false
	}
	i := pos
	for i < len(data) && data[i] >= '0' && data[i] <= '9' {
		i++
	}
	id, err := strconv.Atoi(string(data[pos:i]))
	if err != nil || i >= len(data) || data[i] != ' ' {
		return 0, 0, false
	}
	i++
	genStart := i
	for i < len(data) && data[i] >= '0' && data[i] <= '9' {
		i++
	}
	if i == genStart || i+4 > len(data) || string(data[i:i+4]) != " obj" {
		return 0, 0, false
	}
	after := i + 4
	if after < len(data) && (data[after] == '\n' || data[after] == '\r' || data[after] == ' ' || data[after] == '\t') {
		return id, after, true
	}
	return 0, 0, false
}

func findOrderedPageIDs(objects map[int]*pdfObject) []int {
	for _, obj := range objects {
		if strings.Contains(obj.dict, "/Type /Pages") {
			return extractRefArray(obj.dict, "/Kids")
		}
	}
	return nil
}

func parseMediaBox(dict string) ([4]float64, bool) {
	pos := strings.Index(dict, "/MediaBox")
	if pos < 0 {
		return [4]float64{}, false
	}
	rest := dict[pos+len("/MediaBox"):]
	open := strings.IndexByte(rest, '[')
	if open < 0 {
		return [4]float64{}, false
	}
	closeIdx := strings.IndexByte(rest[open+1:], ']')
	if closeIdx < 0 {
		return [4]float64{}, false
	}
	fields := strings.Fields(rest[open+1 : open+1+closeIdx])
	if len(fields) != 4 {
		return [4]float64{}, false
	}
	var mb [4]float64
	for i := 0; i < 4; i++ {
		v, err := strconv.ParseFloat(fields[i], 64)
		if err != nil {
			return [4]float64{}, false
		}
		mb[i] = v
	}
	return mb, true
}

func parsePDFInfoDict(objects map[int]*pdfObject) map[string]string {
	info := make(map[string]string)
	keys := []string{"Title", "Author", "Subject", "Keywords", "Creator", "Producer"}
	for _, obj := range objects {
		if strings.Contains(obj.dict, "/Producer") && !strings.Contains(obj.dict, "/Type /") {
			for _, k := range keys {
				if val, ok := extractPDFString(obj.dict, "/"+k); ok {
					info[k] = val
				}
			}
		}
	}
	return info
}

func parsePDFFontCMaps(objects map[int]*pdfObject) map[int]map[uint16]string {
	out := make(map[int]map[uint16]string)
	for id, obj := range objects {
		cmapRef, ok := extractRef(obj.dict, "/ToUnicode")
		if !ok {
			continue
		}
		cobj, ok := objects[cmapRef]
		if !ok {
			continue
		}
		raw := string(cobj.decodedStream())
		m := make(map[uint16]string)
		for _, line := range strings.Split(raw, "\n") {
			t := strings.TrimSpace(line)
			if !strings.HasPrefix(t, "<") {
				continue
			}
			gidHex, after, ok := strings.Cut(t[1:], ">")
			if !ok {
				continue
			}
			uniStart := strings.IndexByte(after, '<')
			if uniStart < 0 {
				continue
			}
			uniHex, _, ok := strings.Cut(after[uniStart+1:], ">")
			if !ok {
				continue
			}
			gid, err := strconv.ParseUint(gidHex, 16, 16)
			if err != nil {
				continue
			}
			var u16s []uint16
			for j := 0; j+4 <= len(uniHex); j += 4 {
				u, err := strconv.ParseUint(uniHex[j:j+4], 16, 16)
				if err == nil {
					u16s = append(u16s, uint16(u))
				}
			}
			m[uint16(gid)] = string(utf16.Decode(u16s))
		}
		out[id] = m
	}
	return out
}

func parsePageFontMap(dict string) map[string]int {
	m := make(map[string]int)
	idx := strings.Index(dict, "/Font")
	if idx < 0 {
		return m
	}
	rest := dict[idx+5:]
	open := strings.Index(rest, "<<")
	if open < 0 {
		return m
	}
	closeIdx := strings.Index(rest[open+2:], ">>")
	if closeIdx < 0 {
		return m
	}
	fields := strings.Fields(rest[open+2 : open+2+closeIdx])
	for i := 0; i+3 < len(fields); {
		if strings.HasPrefix(fields[i], "/") && fields[i+2] == "0" && fields[i+3] == "R" {
			if ref, err := strconv.Atoi(fields[i+1]); err == nil {
				m[fields[i][1:]] = ref
				i += 4
				continue
			}
		}
		i++
	}
	return m
}

func parseContentStream(
	raw []byte,
	mb [4]float64,
	fontMap map[string]int,
	fontCMaps map[int]map[uint16]string,
	textOut *strings.Builder,
	positions *[]textPosition,
	colors *[][3]uint8,
	imageCount *int,
) {
	curFont := ""
	curX, curY := 0.0, 0.0
	for _, line := range strings.Split(string(raw), "\n") {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		fields := strings.Fields(t)
		if len(fields) == 0 {
			continue
		}
		op := fields[len(fields)-1]
		switch op {
		case "rg", "RG":
			if len(fields) >= 4 {
				r, err1 := strconv.ParseFloat(fields[0], 64)
				g, err2 := strconv.ParseFloat(fields[1], 64)
				b, err3 := strconv.ParseFloat(fields[2], 64)
				if err1 == nil && err2 == nil && err3 == nil {
					*colors = append(*colors, [3]uint8{
						uint8(math.Round(r * 255)),
						uint8(math.Round(g * 255)),
						uint8(math.Round(b * 255)),
					})
				}
			}
		case "Tf":
			if len(fields) >= 3 && strings.HasPrefix(fields[0], "/") {
				curFont = fields[0][1:]
			}
		case "Td":
			if len(fields) >= 3 {
				if x, err := strconv.ParseFloat(fields[0], 64); err == nil {
					curX = x
				}
				if y, err := strconv.ParseFloat(fields[1], 64); err == nil {
					curY = y
				}
			}
		case "Do":
			if len(fields) >= 2 && strings.HasPrefix(fields[0], "/Im") {
				*imageCount++
			}
		case "Tj":
			lit := strings.TrimSpace(strings.TrimSuffix(t, "Tj"))
			var decoded string
			if strings.HasPrefix(lit, "(") && strings.HasSuffix(lit, ")") {
				rawBytes := unescapePDFLiteral(lit[1 : len(lit)-1])
				decoded = winAnsiToUTF8(rawBytes)
			} else if strings.HasPrefix(lit, "<") && strings.HasSuffix(lit, ">") {
				hexStr := lit[1 : len(lit)-1]
				cmap := fontCMaps[fontMap[curFont]]
				var sb strings.Builder
				for j := 0; j+4 <= len(hexStr); j += 4 {
					if gid, err := strconv.ParseUint(hexStr[j:j+4], 16, 16); err == nil {
						if s, ok := cmap[uint16(gid)]; ok {
							sb.WriteString(s)
						}
					}
				}
				decoded = sb.String()
			}
			if decoded != "" {
				if textOut.Len() > 0 {
					textOut.WriteByte(' ')
				}
				textOut.WriteString(decoded)
				*positions = append(*positions, textPosition{
					text: decoded,
					left: curX - mb[0],
					top:  mb[3] - curY,
				})
			}
		}
	}
}

func extractRef(dict, key string) (int, bool) {
	pos := strings.Index(dict, key)
	if pos < 0 {
		return 0, false
	}
	fields := strings.Fields(dict[pos+len(key):])
	if len(fields) >= 3 && fields[1] == "0" && fields[2] == "R" {
		if n, err := strconv.Atoi(fields[0]); err == nil {
			return n, true
		}
	}
	return 0, false
}

func extractInt(dict, key string) (int, bool) {
	pos := strings.Index(dict, key)
	if pos < 0 {
		return 0, false
	}
	fields := strings.Fields(dict[pos+len(key):])
	if len(fields) >= 1 {
		if n, err := strconv.Atoi(fields[0]); err == nil {
			return n, true
		}
	}
	return 0, false
}

func extractRefArray(dict, key string) []int {
	pos := strings.Index(dict, key)
	if pos < 0 {
		return nil
	}
	rest := dict[pos+len(key):]
	open := strings.IndexByte(rest, '[')
	if open < 0 {
		return nil
	}
	closeIdx := strings.IndexByte(rest[open+1:], ']')
	if closeIdx < 0 {
		return nil
	}
	fields := strings.Fields(rest[open+1 : open+1+closeIdx])
	var out []int
	for i := 0; i+2 < len(fields); {
		if fields[i+1] == "0" && fields[i+2] == "R" {
			if n, err := strconv.Atoi(fields[i]); err == nil {
				out = append(out, n)
				i += 3
				continue
			}
		}
		i++
	}
	return out
}

func extractPDFString(dict, key string) (string, bool) {
	search := dict
	for {
		pos := strings.Index(search, key)
		if pos < 0 {
			return "", false
		}
		after := search[pos+len(key):]
		rest := strings.TrimSpace(after)
		if len(rest) > 0 && (rest[0] == '(' || rest[0] == '<') {
			if rest[0] == '(' {
				depth := 0
				for i := 0; i < len(rest); i++ {
					if rest[i] == '\\' {
						i++
						continue
					}
					if rest[i] == '(' {
						depth++
					} else if rest[i] == ')' {
						depth--
						if depth == 0 {
							return string(unescapePDFLiteral(rest[1:i])), true
						}
					}
				}
			} else if rest[0] == '<' {
				closeIdx := strings.IndexByte(rest[1:], '>')
				if closeIdx >= 0 {
					hexStr := rest[1 : 1+closeIdx]
					if strings.HasPrefix(strings.ToUpper(hexStr), "FEFF") {
						hexStr = hexStr[4:]
						var u16s []uint16
						for j := 0; j+4 <= len(hexStr); j += 4 {
							if u, err := strconv.ParseUint(hexStr[j:j+4], 16, 16); err == nil {
								u16s = append(u16s, uint16(u))
							}
						}
						return string(utf16.Decode(u16s)), true
					}
				}
			}
		}
		search = after
	}
}

func unescapePDFLiteral(s string) []byte {
	var out []byte
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case 'n':
				out = append(out, '\n')
			case 'r':
				out = append(out, '\r')
			case 't':
				out = append(out, '\t')
			case '(', ')', '\\':
				out = append(out, s[i])
			default:
				if s[i] >= '0' && s[i] <= '7' {
					val := int(s[i] - '0')
					for k := 0; k < 2 && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '7'; k++ {
						i++
						val = val*8 + int(s[i]-'0')
					}
					out = append(out, byte(val))
				} else {
					out = append(out, s[i])
				}
			}
		} else {
			out = append(out, s[i])
		}
	}
	return out
}

func winAnsiToUTF8(b []byte) string {
	var sb strings.Builder
	for _, c := range b {
		switch c {
		case 0x80:
			sb.WriteRune('\u20AC')
		case 0x82:
			sb.WriteRune('\u201A')
		case 0x83:
			sb.WriteRune('\u0192')
		case 0x84:
			sb.WriteRune('\u201E')
		case 0x85:
			sb.WriteRune('\u2026')
		case 0x86:
			sb.WriteRune('\u2020')
		case 0x87:
			sb.WriteRune('\u2021')
		case 0x88:
			sb.WriteRune('\u02C6')
		case 0x89:
			sb.WriteRune('\u2030')
		case 0x8A:
			sb.WriteRune('\u0160')
		case 0x8B:
			sb.WriteRune('\u2039')
		case 0x8C:
			sb.WriteRune('\u0152')
		case 0x8E:
			sb.WriteRune('\u017D')
		case 0x91:
			sb.WriteRune('\u2018')
		case 0x92:
			sb.WriteRune('\u2019')
		case 0x93:
			sb.WriteRune('\u201C')
		case 0x94:
			sb.WriteRune('\u201D')
		case 0x95:
			sb.WriteRune('\u2022')
		case 0x96:
			sb.WriteRune('\u2013')
		case 0x97:
			sb.WriteRune('\u2014')
		case 0x98:
			sb.WriteRune('\u02DC')
		case 0x99:
			sb.WriteRune('\u2122')
		case 0x9A:
			sb.WriteRune('\u0161')
		case 0x9B:
			sb.WriteRune('\u203A')
		case 0x9C:
			sb.WriteRune('\u0153')
		case 0x9E:
			sb.WriteRune('\u017E')
		case 0x9F:
			sb.WriteRune('\u0178')
		default:
			sb.WriteRune(rune(c))
		}
	}
	return sb.String()
}

func collapseWS(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// --- Synthetic TrueType font generator for Unicode embedding tests (pure MIT) ---

func syntheticTestFont() []byte {
	os2 := make([]byte, 78) // OS/2 v0, installable embedding
	binary.BigEndian.PutUint16(os2[4:6], 400)
	binary.BigEndian.PutUint16(os2[6:8], 5)
	return buildSyntheticFont(os2)
}

type sfntTable struct {
	tag  [4]byte
	data []byte
}

func buildSyntheticFont(os2 []byte) []byte {
	var chars []uint32
	for r := rune(' '); r <= '~'; r++ {
		chars = append(chars, uint32(r))
	}
	for _, r := range "£àéûČŁ—€" {
		chars = append(chars, uint32(r))
	}
	// Sort ascending for cmap format 12.
	for i := 1; i < len(chars); i++ {
		for j := i; j > 0 && chars[j] < chars[j-1]; j-- {
			chars[j], chars[j-1] = chars[j-1], chars[j]
		}
	}
	glyphCount := uint16(len(chars) + 1)

	var cmap bytes.Buffer
	writeU16 := func(b *bytes.Buffer, v uint16) {
		var tmp [2]byte
		binary.BigEndian.PutUint16(tmp[:], v)
		b.Write(tmp[:])
	}
	writeU32 := func(b *bytes.Buffer, v uint32) {
		var tmp [4]byte
		binary.BigEndian.PutUint32(tmp[:], v)
		b.Write(tmp[:])
	}
	writeU16(&cmap, 0)
	writeU16(&cmap, 1)
	writeU16(&cmap, 3)
	writeU16(&cmap, 10)
	writeU32(&cmap, 12)
	writeU16(&cmap, 12)
	writeU16(&cmap, 0)
	writeU32(&cmap, uint32(16+len(chars)*12))
	writeU32(&cmap, 0)
	writeU32(&cmap, uint32(len(chars)))
	for idx, cp := range chars {
		writeU32(&cmap, cp)
		writeU32(&cmap, cp)
		writeU32(&cmap, uint32(idx+1))
	}

	head := make([]byte, 54)
	binary.BigEndian.PutUint32(head[0:4], 0x00010000)
	binary.BigEndian.PutUint32(head[4:8], 0x00010000)
	binary.BigEndian.PutUint32(head[12:16], 0x5F0F3CF5)
	binary.BigEndian.PutUint16(head[18:20], 1000)
	binary.BigEndian.PutUint16(head[40:42], 500)
	binary.BigEndian.PutUint16(head[42:44], 650)
	binary.BigEndian.PutUint16(head[46:48], 8)
	binary.BigEndian.PutUint16(head[48:50], 2)
	binary.BigEndian.PutUint16(head[50:52], 1)

	hhea := make([]byte, 36)
	binary.BigEndian.PutUint32(hhea[0:4], 0x00010000)
	binary.BigEndian.PutUint16(hhea[4:6], 800)
	neg200 := int16(-200)
	binary.BigEndian.PutUint16(hhea[6:8], uint16(neg200))
	binary.BigEndian.PutUint16(hhea[10:12], 600)
	binary.BigEndian.PutUint16(hhea[16:18], 500)
	binary.BigEndian.PutUint16(hhea[18:20], 1)
	binary.BigEndian.PutUint16(hhea[34:36], 1)

	hmtx := make([]byte, int(glyphCount)*2+2)
	binary.BigEndian.PutUint16(hmtx[0:2], 600)

	maxp := make([]byte, 32)
	binary.BigEndian.PutUint32(maxp[0:4], 0x00010000)
	binary.BigEndian.PutUint16(maxp[4:6], glyphCount)
	binary.BigEndian.PutUint16(maxp[6:8], 3)
	binary.BigEndian.PutUint16(maxp[8:10], 1)
	binary.BigEndian.PutUint16(maxp[14:16], 1)

	post := make([]byte, 32)
	binary.BigEndian.PutUint32(post[0:4], 0x00030000)

	nameText := "Synthetic Export"
	var name bytes.Buffer
	for _, f := range []uint16{0, 1, 18, 3, 1, 0x0409, 1, uint16(len(nameText) * 2), 0} {
		writeU16(&name, f)
	}
	for _, u := range utf16.Encode([]rune(nameText)) {
		writeU16(&name, u)
	}

	var tri bytes.Buffer
	for _, f := range []int16{1, 0, 0, 500, 650, 2, 0} {
		writeU16(&tri, uint16(f))
	}
	tri.Write([]byte{1, 1, 1})
	for _, d := range []int16{0, 250, 250, 0, 650, -650} {
		writeU16(&tri, uint16(d))
	}
	for tri.Len()%4 != 0 {
		tri.WriteByte(0)
	}
	triBytes := tri.Bytes()
	glyf := bytes.Repeat(triBytes, int(glyphCount))

	var loca bytes.Buffer
	for gid := uint32(0); gid <= uint32(glyphCount); gid++ {
		writeU32(&loca, gid*uint32(len(triBytes)))
	}

	var tables []sfntTable
	if os2 != nil {
		tables = append(tables, sfntTable{[4]byte{'O', 'S', '/', '2'}, os2})
	}
	tables = append(tables,
		sfntTable{[4]byte{'c', 'm', 'a', 'p'}, cmap.Bytes()},
		sfntTable{[4]byte{'g', 'l', 'y', 'f'}, glyf},
		sfntTable{[4]byte{'h', 'e', 'a', 'd'}, head},
		sfntTable{[4]byte{'h', 'h', 'e', 'a'}, hhea},
		sfntTable{[4]byte{'h', 'm', 't', 'x'}, hmtx},
		sfntTable{[4]byte{'l', 'o', 'c', 'a'}, loca.Bytes()},
		sfntTable{[4]byte{'m', 'a', 'x', 'p'}, maxp},
		sfntTable{[4]byte{'n', 'a', 'm', 'e'}, name.Bytes()},
		sfntTable{[4]byte{'p', 'o', 's', 't'}, post},
	)
	return assembleSFNT(tables)
}

func assembleSFNT(tables []sfntTable) []byte {
	count := len(tables)
	out := make([]byte, 12+count*16)
	binary.BigEndian.PutUint32(out[0:4], 0x00010000)
	binary.BigEndian.PutUint16(out[4:6], uint16(count))

	headOff := 0
	for i, t := range tables {
		start := len(out)
		if t.tag == [4]byte{'h', 'e', 'a', 'd'} {
			headOff = start
		}
		rec := 12 + i*16
		copy(out[rec:rec+4], t.tag[:])
		binary.BigEndian.PutUint32(out[rec+8:rec+12], uint32(start))
		binary.BigEndian.PutUint32(out[rec+12:rec+16], uint32(len(t.data)))
		padded := append([]byte(nil), t.data...)
		for len(padded)%4 != 0 {
			padded = append(padded, 0)
		}
		binary.BigEndian.PutUint32(out[rec+4:rec+8], sfntChecksum(padded))
		out = append(out, padded...)
	}
	if headOff > 0 {
		adj := 0xB1B0AFBA - sfntChecksum(out)
		binary.BigEndian.PutUint32(out[headOff+8:headOff+12], adj)
	}
	return out
}

func sfntChecksum(data []byte) uint32 {
	var sum uint32
	for i := 0; i+4 <= len(data); i += 4 {
		sum += binary.BigEndian.Uint32(data[i : i+4])
	}
	return sum
}
