package pdf

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

const defaultProducer = "laravel-go-pdf"

type pdfWriter struct {
	encryption *pdfEncryption
	buf        bytes.Buffer
	offsets    map[int]int
	maxObjID   int
	maxBytes   int
}

func newPDFWriter(maxBytes int, p *protection) *pdfWriter {
	w := &pdfWriter{
		offsets:  make(map[int]int),
		maxBytes: maxBytes,
	}
	if p != nil {
		w.encryption = newEncryption(p)
		w.buf.WriteString("%PDF-2.0")
	} else {
		w.buf.WriteString("%PDF-1.7")
	}
	w.buf.WriteString("\n%\xE2\xE3\xCF\xD3\n")
	return w
}

func (w *pdfWriter) alloc() int {
	w.maxObjID++
	return w.maxObjID
}

func (w *pdfWriter) checkLimit(extra int) error {
	if extra < 0 || w.buf.Len() > w.maxBytes || extra > w.maxBytes-w.buf.Len() {
		return newError(ErrLimitExceeded, "PDF output bytes exceeded limit")
	}
	return nil
}

func (w *pdfWriter) remaining() (int, error) {
	if w.buf.Len() > w.maxBytes {
		return 0, newError(ErrLimitExceeded, "PDF output bytes exceeded limit")
	}
	return w.maxBytes - w.buf.Len(), nil
}

func (w *pdfWriter) writeObj(id int, body string) error {
	if err := w.checkLimit(len(body) + 32); err != nil {
		return err
	}
	w.offsets[id] = w.buf.Len()
	fmt.Fprintf(&w.buf, "%d 0 obj\n%s\nendobj\n", id, body)
	return w.checkLimit(0)
}

func (w *pdfWriter) writeStreamObj(id int, dictEntries string, streamData []byte) error {
	if w.encryption != nil {
		if err := w.checkLimit(len(streamData) + 32); err != nil {
			return err
		}
		streamData = w.encryption.encrypt(streamData)
	}
	if err := w.checkLimit(len(dictEntries) + len(streamData) + 64); err != nil {
		return err
	}
	w.offsets[id] = w.buf.Len()
	fmt.Fprintf(&w.buf, "%d 0 obj\n<< %s /Length %d >>\nstream\n", id, dictEntries, len(streamData))
	w.buf.Write(streamData)
	w.buf.WriteString("\nendstream\nendobj\n")
	return w.checkLimit(0)
}

func (w *pdfWriter) finish(catalogID, infoID int) ([]byte, error) {
	extra := ""
	if e := w.encryption; e != nil {
		ref := w.alloc()
		if err := w.writeObj(ref, e.dictionary); err != nil {
			return nil, err
		}
		extra = fmt.Sprintf(" /Encrypt %d 0 R /ID [<%X><%X>]", ref, e.id, e.id)
	}
	xrefOff := w.buf.Len()
	count := w.maxObjID + 1
	if err := w.checkLimit(count*20 + 128); err != nil {
		return nil, err
	}
	fmt.Fprintf(&w.buf, "xref\n0 %d\n", count)
	w.buf.WriteString("0000000000 65535 f \n")
	for id := 1; id <= w.maxObjID; id++ {
		off := w.offsets[id]
		fmt.Fprintf(&w.buf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&w.buf, "trailer\n<< /Size %d /Root %d 0 R /Info %d 0 R%s >>\nstartxref\n%d\n%%%%EOF\n",
		count, catalogID, infoID, extra, xrefOff)
	if err := w.checkLimit(0); err != nil {
		return nil, err
	}
	out := make([]byte, w.buf.Len())
	copy(out, w.buf.Bytes())
	return out, nil
}

type limitedWriter struct {
	buf   bytes.Buffer
	limit int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if len(p) > l.limit-l.buf.Len() {
		return 0, newError(ErrLimitExceeded, "PDF output bytes exceeded limit")
	}
	return l.buf.Write(p)
}

func zlibCompressBounded(src []byte, limit int) ([]byte, error) {
	lw := &limitedWriter{limit: limit}
	zw := zlib.NewWriter(lw)
	if _, err := zw.Write(src); err != nil {
		_ = zw.Close()
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return lw.buf.Bytes(), nil
}

func (w *pdfWriter) stringBytes(data []byte) string {
	if w.encryption != nil {
		return encodePDFHexString(w.encryption.encrypt(data))
	}
	return encodePDFLiteralString(data)
}

func (w *pdfWriter) textString(s string) string {
	allASCII := true
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7E {
			allASCII = false
			break
		}
	}
	if allASCII {
		return w.stringBytes([]byte(s))
	}
	// UTF-16BE with BOM as hex string per ISO 32000-1 §7.9.2.2.
	u16s := utf16.Encode([]rune(s))
	data := []byte{0xfe, 0xff}
	for _, u := range u16s {
		data = append(data, byte(u>>8), byte(u))
	}
	if w.encryption != nil {
		return w.stringBytes(data)
	}
	return encodePDFHexString(data)
}

func encodePDFLiteralString(data []byte) string {
	var b strings.Builder
	b.Grow(len(data) + 4)
	b.WriteByte('(')
	for _, c := range data {
		switch c {
		case '(', ')', '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if c >= 0x20 && c <= 0x7E {
				b.WriteByte(c)
			} else {
				fmt.Fprintf(&b, "\\%03o", c)
			}
		}
	}
	b.WriteByte(')')
	return b.String()
}

func encodePDFHexString(data []byte) string {
	var b strings.Builder
	b.Grow(len(data)*2 + 2)
	b.WriteByte('<')
	for _, c := range data {
		fmt.Fprintf(&b, "%02X", c)
	}
	b.WriteByte('>')
	return b.String()
}

func fmtPDFNum(v float64) string {
	f := float64(float32(v))
	if math.IsNaN(f) || math.IsInf(f, 0) || math.Abs(f) < 1e-6 {
		return "0"
	}
	s := strconv.FormatFloat(f, 'f', 4, 64)
	s = strings.TrimRight(s, "0")
	s = strings.TrimRight(s, ".")
	if s == "" || s == "-0" {
		return "0"
	}
	return s
}

func writePDF(doc *laidOutDocument, info DocumentInfo, enableOutline bool, outputOpts OutputOptions, maxBytes int, p *protection, subset bool) ([]byte, error) {
	w := newPDFWriter(maxBytes, p)

	catalogID := w.alloc()
	pagesID := w.alloc()
	infoID := w.alloc()

	pageCount := len(doc.pages)
	pageIDs := make([]int, pageCount)
	contentIDs := make([]int, pageCount)
	for i := 0; i < pageCount; i++ {
		pageIDs[i] = w.alloc()
		contentIDs[i] = w.alloc()
	}

	// Pre-encode content streams so doc.fonts records all used glyphs and Base14 fonts.
	encodedStreams := make([][]byte, pageCount)
	pageImages := make([]map[int]bool, pageCount)
	unencodedBudget := maxBytes

	for pIdx := range doc.pages {
		page := &doc.pages[pIdx]
		usedImages := make(map[int]bool)
		var content bytes.Buffer
		mb := page.style.mediaBox

		emitOp := func(op *paintOp) error {
			switch op.kind {
			case paintClip:
				fmt.Fprintf(&content, "q\n%s %s %s %s re W n\n",
					fmtPDFNum(mb.X1+op.x), fmtPDFNum(mb.Y2-(op.y+op.h)),
					fmtPDFNum(op.w), fmtPDFNum(op.h))
			case paintEndClip:
				content.WriteString("Q\n")
			case paintRect:
				cr, cg, cb := op.color.rgbF64()
				fmt.Fprintf(&content, "q\n%s %s %s rg\n%s %s %s %s re f\nQ\n",
					fmtPDFNum(cr), fmtPDFNum(cg), fmtPDFNum(cb),
					fmtPDFNum(mb.X1+op.x), fmtPDFNum(mb.Y2-(op.y+op.h)),
					fmtPDFNum(op.w), fmtPDFNum(op.h))
			case paintLine:
				cr, cg, cb := op.color.rgbF64()
				fmt.Fprintf(&content, "q\n%s %s %s RG\n%s w\n%s %s m\n%s %s l\nS\nQ\n",
					fmtPDFNum(cr), fmtPDFNum(cg), fmtPDFNum(cb),
					fmtPDFNum(op.lineWidth),
					fmtPDFNum(mb.X1+op.x1), fmtPDFNum(mb.Y2-op.y1),
					fmtPDFNum(mb.X1+op.x2), fmtPDFNum(mb.Y2-op.y2))
			case paintImage:
				usedImages[op.imageIndex] = true
				fmt.Fprintf(&content, "q\n%s 0 0 %s %s %s cm\n/Im%d Do\nQ\n",
					fmtPDFNum(op.w), fmtPDFNum(op.h),
					fmtPDFNum(mb.X1+op.x), fmtPDFNum(mb.Y2-(op.y+op.h)),
					op.imageIndex+1)
			case paintSVG:
				if op.svg == nil {
					return nil
				}
				vb := op.svg.viewBox
				vbW := math.Max(vb[2], 1e-6)
				vbH := math.Max(vb[3], 1e-6)
				sx := op.w / vbW
				sy := op.h / vbH
				tx := mb.X1 + op.x - vb[0]*sx
				ty := mb.Y2 - op.y + vb[1]*sy
				tileX, tileY := mb.X1+op.x, mb.Y2-(op.y+op.h)
				if !pdfOperandsFinite(sx, sy, tx, ty) || (op.clipToTile && !pdfOperandsFinite(tileX, tileY, op.w, op.h)) {
					doc.diagnostics = append(doc.diagnostics, Diagnostic{
						Kind:    DiagnosticResource,
						Message: "SVG placement exceeds PDF numeric range",
					})
					return nil
				}
				content.WriteString("q\n")
				if op.clipToTile {
					fmt.Fprintf(&content, "%s %s %s %s re W n\n",
						fmtPDFNum(tileX), fmtPDFNum(tileY), fmtPDFNum(op.w), fmtPDFNum(op.h))
				}
				fmt.Fprintf(&content, "%s 0 0 %s %s %s cm\n",
					fmtPDFNum(sx), fmtPDFNum(-sy), fmtPDFNum(tx), fmtPDFNum(ty))
				for _, cmd := range op.svg.commands {
					content.WriteString("q\n")
					t := cmd.transform
					fmt.Fprintf(&content, "%s %s %s %s %s %s cm\n",
						fmtPDFNum(t[0]), fmtPDFNum(t[1]), fmtPDFNum(t[2]),
						fmtPDFNum(t[3]), fmtPDFNum(t[4]), fmtPDFNum(t[5]))
					if cmd.hasFill {
						cr, cg, cb := cmd.fill.rgbF64()
						fmt.Fprintf(&content, "%s %s %s rg\n", fmtPDFNum(cr), fmtPDFNum(cg), fmtPDFNum(cb))
					}
					if cmd.hasStroke {
						cr, cg, cb := cmd.stroke.rgbF64()
						fmt.Fprintf(&content, "%s %s %s RG\n%s w\n",
							fmtPDFNum(cr), fmtPDFNum(cg), fmtPDFNum(cb), fmtPDFNum(cmd.strokeWidth))
					}
					for _, pop := range cmd.ops {
						switch pop.kind {
						case pathMoveTo:
							fmt.Fprintf(&content, "%s %s m\n", fmtPDFNum(pop.coords[0]), fmtPDFNum(pop.coords[1]))
						case pathLineTo:
							fmt.Fprintf(&content, "%s %s l\n", fmtPDFNum(pop.coords[0]), fmtPDFNum(pop.coords[1]))
						case pathCubicTo:
							fmt.Fprintf(&content, "%s %s %s %s %s %s c\n",
								fmtPDFNum(pop.coords[0]), fmtPDFNum(pop.coords[1]),
								fmtPDFNum(pop.coords[2]), fmtPDFNum(pop.coords[3]),
								fmtPDFNum(pop.coords[4]), fmtPDFNum(pop.coords[5]))
						case pathClose:
							content.WriteString("h\n")
						}
						if content.Len() > unencodedBudget {
							return newError(ErrLimitExceeded, "PDF output bytes exceeded limit")
						}
					}
					doFill := cmd.hasFill
					doStroke := cmd.hasStroke && cmd.strokeWidth > 0
					switch {
					case doFill && doStroke:
						content.WriteString("B\n")
					case doFill:
						content.WriteString("f\n")
					case doStroke:
						content.WriteString("S\n")
					default:
						content.WriteString("n\n")
					}
					content.WriteString("Q\n")
				}
				content.WriteString("Q\n")
			case paintText:
				encoded := doc.fonts.encodeForPDF(op.font, op.text, &doc.diagnostics)
				if len(encoded) == 0 {
					return nil
				}
				cr, cg, cb := op.color.rgbF64()
				px := mb.X1 + op.x
				py := mb.Y2 - op.baselineY
				var fontKey, textLit string
				if op.font.kind == fontKindBase14 {
					fontKey = op.font.base14.resourceKey()
					textLit = encodePDFLiteralString(encoded)
				} else {
					fontKey = embeddedFontResourceKey(op.font.ttIdx)
					textLit = encodePDFHexString(encoded)
				}
				fmt.Fprintf(&content, "q\n%s %s %s rg\nBT\n/%s %s Tf\n%s %s Td\n%s Tj\nET\nQ\n",
					fmtPDFNum(cr), fmtPDFNum(cg), fmtPDFNum(cb),
					fontKey, fmtPDFNum(op.fontSize),
					fmtPDFNum(px), fmtPDFNum(py),
					textLit)

				lineW := math.Max(op.fontSize*0.06, 0.5)
				if op.underline {
					uy := py - op.fontSize*0.14
					fmt.Fprintf(&content, "q\n%s %s %s RG\n%s w\n%s %s m\n%s %s l\nS\nQ\n",
						fmtPDFNum(cr), fmtPDFNum(cg), fmtPDFNum(cb), fmtPDFNum(lineW),
						fmtPDFNum(px), fmtPDFNum(uy), fmtPDFNum(px+op.w), fmtPDFNum(uy))
				}
				if op.lineThrough {
					sy := py + op.fontSize*0.30
					fmt.Fprintf(&content, "q\n%s %s %s RG\n%s w\n%s %s m\n%s %s l\nS\nQ\n",
						fmtPDFNum(cr), fmtPDFNum(cg), fmtPDFNum(cb), fmtPDFNum(lineW),
						fmtPDFNum(px), fmtPDFNum(sy), fmtPDFNum(px+op.w), fmtPDFNum(sy))
				}
			}
			if content.Len() > unencodedBudget {
				return newError(ErrLimitExceeded, "PDF output bytes exceeded limit")
			}
			return nil
		}

		for i := range page.ops {
			if page.ops[i].kind == paintGroup {
				for j := range page.ops[i].group {
					if err := emitOp(&page.ops[i].group[j]); err != nil {
						return nil, err
					}
				}
			} else {
				if err := emitOp(&page.ops[i]); err != nil {
					return nil, err
				}
			}
		}

		raw := content.Bytes()
		if len(raw) > unencodedBudget {
			return nil, newError(ErrLimitExceeded, "PDF output bytes exceeded limit")
		}
		unencodedBudget -= len(raw)
		streamCopy := make([]byte, len(raw))
		copy(streamCopy, raw)
		encodedStreams[pIdx] = streamCopy
		pageImages[pIdx] = usedImages
	}

	// Allocate Base14 font object IDs in deterministic order.
	base14Keys := make([]base14Font, 0, len(doc.fonts.usedBase14))
	for b := range doc.fonts.usedBase14 {
		base14Keys = append(base14Keys, b)
	}
	slices.Sort(base14Keys)
	base14Refs := make(map[base14Font]int, len(base14Keys))
	for _, b := range base14Keys {
		base14Refs[b] = w.alloc()
	}

	// Allocate TrueType embedded font object IDs.
	type ttFontRefs struct {
		type0      int
		cid        int
		descriptor int
		fontFile2  int
		toUnicode  int
	}
	ttRefs := make([]*ttFontRefs, len(doc.fonts.embedded))
	for idx, ef := range doc.fonts.embedded {
		if len(ef.usedGlyphs) == 0 {
			continue
		}
		ttRefs[idx] = &ttFontRefs{
			type0:      w.alloc(),
			cid:        w.alloc(),
			descriptor: w.alloc(),
			fontFile2:  w.alloc(),
			toUnicode:  w.alloc(),
		}
	}

	// Allocate image XObject IDs (+ optional SMask IDs) in deterministic index order.
	allImageIndices := make(map[int]bool)
	for _, m := range pageImages {
		for idx := range m {
			allImageIndices[idx] = true
		}
	}
	sortedImgIndices := make([]int, 0, len(allImageIndices))
	for idx := range allImageIndices {
		sortedImgIndices = append(sortedImgIndices, idx)
	}
	slices.Sort(sortedImgIndices)

	type imgRefPair struct {
		imgRef   int
		smaskRef int
	}
	imageRefs := make(map[int]imgRefPair, len(sortedImgIndices))
	for _, idx := range sortedImgIndices {
		ir := w.alloc()
		sr := 0
		if doc.images[idx].kind == imageKindRGB && len(doc.images[idx].alpha) > 0 {
			sr = w.alloc()
		}
		imageRefs[idx] = imgRefPair{imgRef: ir, smaskRef: sr}
	}

	// Allocate link annotation IDs per page.
	type resolvedAnnot struct {
		ref      int
		rect     [4]float64
		isURI    bool
		uri      string
		destPage int
		destX    float64
		destY    float64
	}
	pageAnnots := make([][]resolvedAnnot, pageCount)
	for pIdx, page := range doc.pages {
		mb := page.style.mediaBox
		var list []resolvedAnnot
		for _, lnk := range page.links {
			rect := [4]float64{
				mb.X1 + lnk.x,
				mb.Y2 - (lnk.y + lnk.h),
				mb.X1 + lnk.x + lnk.w,
				mb.Y2 - lnk.y,
			}
			if lnk.kind == linkExternalURI {
				list = append(list, resolvedAnnot{ref: w.alloc(), rect: rect, isURI: true, uri: lnk.target})
			} else if lnk.kind == linkInternalAnchor && len(lnk.target) > 1 {
				anchorName := strings.TrimSpace(lnk.target[1:])
				if tgt, ok := doc.anchors[anchorName]; ok && tgt.pageIndex < pageCount {
					tmb := doc.pages[tgt.pageIndex].style.mediaBox
					list = append(list, resolvedAnnot{
						ref:      w.alloc(),
						rect:     rect,
						isURI:    false,
						destPage: pageIDs[tgt.pageIndex],
						destX:    tmb.X1,
						destY:    tmb.Y2 - tgt.yTop,
					})
				}
			}
		}
		pageAnnots[pIdx] = list
	}

	outlineRootID := 0
	if enableOutline && len(doc.outlines) > 0 {
		outlineRootID = w.alloc()
	}

	// Write Catalog.
	var catBuf strings.Builder
	fmt.Fprintf(&catBuf, "<< /Type /Catalog /Pages %d 0 R", pagesID)
	if outlineRootID > 0 {
		fmt.Fprintf(&catBuf, " /Outlines %d 0 R", outlineRootID)
	}
	catBuf.WriteString(" >>")
	if err := w.writeObj(catalogID, catBuf.String()); err != nil {
		return nil, err
	}

	// Write Pages tree.
	var kidsBuf strings.Builder
	for i, pid := range pageIDs {
		if i > 0 {
			kidsBuf.WriteByte(' ')
		}
		fmt.Fprintf(&kidsBuf, "%d 0 R", pid)
	}
	if err := w.writeObj(pagesID, fmt.Sprintf("<< /Type /Pages /Kids [ %s ] /Count %d >>", kidsBuf.String(), pageCount)); err != nil {
		return nil, err
	}

	// Write Info dictionary.
	var infoBuf strings.Builder
	infoBuf.WriteString("<<")
	if info.Title != "" {
		fmt.Fprintf(&infoBuf, " /Title %s", w.textString(info.Title))
	}
	if info.Author != "" {
		fmt.Fprintf(&infoBuf, " /Author %s", w.textString(info.Author))
	}
	if info.Subject != "" {
		fmt.Fprintf(&infoBuf, " /Subject %s", w.textString(info.Subject))
	}
	if info.Keywords != "" {
		fmt.Fprintf(&infoBuf, " /Keywords %s", w.textString(info.Keywords))
	}
	if info.Creator != "" {
		fmt.Fprintf(&infoBuf, " /Creator %s", w.textString(info.Creator))
	}
	producer := info.Producer
	if producer == "" {
		producer = defaultProducer
	}
	fmt.Fprintf(&infoBuf, " /Producer %s >>", w.textString(producer))
	if err := w.writeObj(infoID, infoBuf.String()); err != nil {
		return nil, err
	}

	// Build shared Font resources snippet.
	var fontResBuf strings.Builder
	for _, b := range base14Keys {
		fmt.Fprintf(&fontResBuf, " /%s %d 0 R", b.resourceKey(), base14Refs[b])
	}
	for idx, refs := range ttRefs {
		if refs != nil {
			fmt.Fprintf(&fontResBuf, " /%s %d 0 R", embeddedFontResourceKey(idx), refs.type0)
		}
	}
	fontResStr := fontResBuf.String()

	// Write Pages, Content streams, and Annotations.
	for pIdx := 0; pIdx < pageCount; pIdx++ {
		mb := doc.pages[pIdx].style.mediaBox
		var pageBuf strings.Builder
		fmt.Fprintf(&pageBuf, "<< /Type /Page /Parent %d 0 R /MediaBox [ %s %s %s %s ] /Contents %d 0 R",
			pagesID,
			fmtPDFNum(mb.X1), fmtPDFNum(mb.Y1), fmtPDFNum(mb.X2), fmtPDFNum(mb.Y2),
			contentIDs[pIdx])

		if len(pageAnnots[pIdx]) > 0 {
			pageBuf.WriteString(" /Annots [")
			for _, a := range pageAnnots[pIdx] {
				fmt.Fprintf(&pageBuf, " %d 0 R", a.ref)
			}
			pageBuf.WriteString(" ]")
		}

		pageBuf.WriteString(" /Resources <<")
		if fontResStr != "" {
			fmt.Fprintf(&pageBuf, " /Font <<%s >>", fontResStr)
		}
		if len(pageImages[pIdx]) > 0 {
			pImgs := make([]int, 0, len(pageImages[pIdx]))
			for idx := range pageImages[pIdx] {
				pImgs = append(pImgs, idx)
			}
			slices.Sort(pImgs)
			pageBuf.WriteString(" /XObject <<")
			for _, idx := range pImgs {
				fmt.Fprintf(&pageBuf, " /Im%d %d 0 R", idx+1, imageRefs[idx].imgRef)
			}
			pageBuf.WriteString(" >>")
		}
		pageBuf.WriteString(" >> >>")

		if err := w.writeObj(pageIDs[pIdx], pageBuf.String()); err != nil {
			return nil, err
		}

		rem, err := w.remaining()
		if err != nil {
			return nil, err
		}
		if outputOpts.Compress {
			compressed, err := zlibCompressBounded(encodedStreams[pIdx], rem)
			if err != nil {
				return nil, err
			}
			if err := w.writeStreamObj(contentIDs[pIdx], "/Filter /FlateDecode", compressed); err != nil {
				return nil, err
			}
		} else {
			if err := w.writeStreamObj(contentIDs[pIdx], "", encodedStreams[pIdx]); err != nil {
				return nil, err
			}
		}

		for _, a := range pageAnnots[pIdx] {
			var ab strings.Builder
			fmt.Fprintf(&ab, "<< /Type /Annot /Subtype /Link /Rect [ %s %s %s %s ] /Border [ 0 0 0 ]",
				fmtPDFNum(a.rect[0]), fmtPDFNum(a.rect[1]), fmtPDFNum(a.rect[2]), fmtPDFNum(a.rect[3]))
			if a.isURI {
				fmt.Fprintf(&ab, " /A << /Type /Action /S /URI /URI %s >> >>", w.stringBytes([]byte(a.uri)))
			} else {
				fmt.Fprintf(&ab, " /A << /Type /Action /S /GoTo /D [ %d 0 R /XYZ %s %s null ] >> >>",
					a.destPage, fmtPDFNum(a.destX), fmtPDFNum(a.destY))
			}
			if err := w.writeObj(a.ref, ab.String()); err != nil {
				return nil, err
			}
		}
	}

	// Write Base 14 Type 1 fonts.
	for _, b := range base14Keys {
		body := fmt.Sprintf("<< /Type /Font /Subtype /Type1 /BaseFont /%s /Encoding /WinAnsiEncoding >>", b.pdfName())
		if err := w.writeObj(base14Refs[b], body); err != nil {
			return nil, err
		}
	}

	// Write embedded TrueType Type0 / CIDFontType2 fonts + ToUnicode CMaps.
	for idx, refs := range ttRefs {
		if refs == nil {
			continue
		}
		ef := doc.fonts.embedded[idx]
		fontData, name := ef.data, ef.postscriptName
		if subset {
			if compact, ok := subsetTrueType(ef); ok {
				fontData = compact
				name = subsetTag(idx) + name
			}
		}
		upm := float64(ef.unitsPerEm)
		if upm < 1 {
			upm = 1
		}
		scale := 1000.0 / upm

		type0Body := fmt.Sprintf("<< /Type /Font /Subtype /Type0 /BaseFont /%s /Encoding /Identity-H /DescendantFonts [ %d 0 R ] /ToUnicode %d 0 R >>",
			name, refs.cid, refs.toUnicode)
		if err := w.writeObj(refs.type0, type0Body); err != nil {
			return nil, err
		}

		gids := make([]uint16, 0, len(ef.usedGlyphs))
		for gid := range ef.usedGlyphs {
			gids = append(gids, gid)
		}
		slices.Sort(gids)
		var widthsBuf strings.Builder
		for _, gid := range gids {
			fmt.Fprintf(&widthsBuf, "%d [ %d ] ", gid, ef.usedGlyphs[gid].w1000)
		}
		cidBody := fmt.Sprintf("<< /Type /Font /Subtype /CIDFontType2 /BaseFont /%s /CIDSystemInfo << /Registry %s /Ordering %s /Supplement 0 >> /FontDescriptor %d 0 R /DW 500 /CIDToGIDMap /Identity /W [ %s] >>",
			name, w.stringBytes([]byte("Adobe")), w.stringBytes([]byte("Identity")), refs.descriptor, widthsBuf.String())
		if err := w.writeObj(refs.cid, cidBody); err != nil {
			return nil, err
		}

		flags := 32 // NON_SYMBOLIC
		italicAngle := "0"
		if ef.italic {
			flags |= 64 // ITALIC
			italicAngle = "-12"
		}
		stemV := 80
		if ef.bold {
			stemV = 120
		}
		descBody := fmt.Sprintf("<< /Type /FontDescriptor /FontName /%s /Flags %d /FontBBox [ %s %s %s %s ] /ItalicAngle %s /Ascent %s /Descent %s /CapHeight %s /StemV %d /FontFile2 %d 0 R >>",
			name, flags,
			fmtPDFNum(float64(ef.bbox[0])*scale),
			fmtPDFNum(float64(ef.bbox[1])*scale),
			fmtPDFNum(float64(ef.bbox[2])*scale),
			fmtPDFNum(float64(ef.bbox[3])*scale),
			italicAngle,
			fmtPDFNum(float64(ef.ascender)*scale),
			fmtPDFNum(float64(ef.descender)*scale),
			fmtPDFNum(float64(ef.capHeight)*scale),
			stemV, refs.fontFile2)
		if err := w.writeObj(refs.descriptor, descBody); err != nil {
			return nil, err
		}

		rem, err := w.remaining()
		if err != nil {
			return nil, err
		}
		compFont, err := zlibCompressBounded(fontData, rem)
		if err != nil {
			return nil, err
		}
		if err := w.writeStreamObj(refs.fontFile2, fmt.Sprintf("/Filter /FlateDecode /Length1 %d", len(fontData)), compFont); err != nil {
			return nil, err
		}

		cmapStr := buildToUnicodeCMap(gids, ef.usedGlyphs)
		rem, err = w.remaining()
		if err != nil {
			return nil, err
		}
		compCMap, err := zlibCompressBounded([]byte(cmapStr), rem)
		if err != nil {
			return nil, err
		}
		if err := w.writeStreamObj(refs.toUnicode, "/Filter /FlateDecode", compCMap); err != nil {
			return nil, err
		}
	}

	// Write Image XObjects.
	for _, idx := range sortedImgIndices {
		img := &doc.images[idx]
		pair := imageRefs[idx]
		rem, err := w.remaining()
		if err != nil {
			return nil, err
		}
		switch img.kind {
		case imageKindJPEGRGB:
			dict := fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /BitsPerComponent 8 /ColorSpace /DeviceRGB /Filter /DCTDecode",
				img.width, img.height)
			if err := w.writeStreamObj(pair.imgRef, dict, img.data); err != nil {
				return nil, err
			}
		case imageKindJPEGGray:
			dict := fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /BitsPerComponent 8 /ColorSpace /DeviceGray /Filter /DCTDecode",
				img.width, img.height)
			if err := w.writeStreamObj(pair.imgRef, dict, img.data); err != nil {
				return nil, err
			}
		case imageKindRGB:
			compRGB, err := zlibCompressBounded(img.data, rem)
			if err != nil {
				return nil, err
			}
			dict := fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /BitsPerComponent 8 /ColorSpace /DeviceRGB /Filter /FlateDecode",
				img.width, img.height)
			if pair.smaskRef > 0 {
				dict += fmt.Sprintf(" /SMask %d 0 R", pair.smaskRef)
			}
			if err := w.writeStreamObj(pair.imgRef, dict, compRGB); err != nil {
				return nil, err
			}
			if pair.smaskRef > 0 && len(img.alpha) > 0 {
				rem, err := w.remaining()
				if err != nil {
					return nil, err
				}
				compAlpha, err := zlibCompressBounded(img.alpha, rem)
				if err != nil {
					return nil, err
				}
				mDict := fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /BitsPerComponent 8 /ColorSpace /DeviceGray /Filter /FlateDecode",
					img.width, img.height)
				if err := w.writeStreamObj(pair.smaskRef, mDict, compAlpha); err != nil {
					return nil, err
				}
			}
		}
	}

	// Write Outlines if enabled.
	if outlineRootID > 0 {
		if err := writeOutlines(w, outlineRootID, doc.outlines, pageIDs, doc.pages); err != nil {
			return nil, err
		}
	}

	return w.finish(catalogID, infoID)
}

func buildToUnicodeCMap(gids []uint16, used map[uint16]usedGlyph) string {
	var b strings.Builder
	b.WriteString("/CIDInit /ProcSet findresource begin\n")
	b.WriteString("12 dict begin\n")
	b.WriteString("begincmap\n")
	b.WriteString("/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def\n")
	b.WriteString("/CMapName /Adobe-Identity-UCS def\n")
	b.WriteString("/CMapType 2 def\n")
	b.WriteString("1 begincodespacerange\n<0000> <FFFF>\nendcodespacerange\n")

	for start := 0; start < len(gids); start += 100 {
		end := start + 100
		if end > len(gids) {
			end = len(gids)
		}
		chunk := gids[start:end]
		fmt.Fprintf(&b, "%d beginbfchar\n", len(chunk))
		for _, gid := range chunk {
			ch := used[gid].ch
			u16s := utf16.Encode([]rune{ch})
			fmt.Fprintf(&b, "<%04X> <", gid)
			for _, u := range u16s {
				fmt.Fprintf(&b, "%04X", u)
			}
			b.WriteString(">\n")
		}
		b.WriteString("endbfchar\n")
	}
	b.WriteString("endcmap\n")
	b.WriteString("CMapName currentdict /CMap defineresource pop\n")
	b.WriteString("end\nend\n")
	return b.String()
}

type outlineNode struct {
	refID        int
	entryIdx     int
	parent       int // -1 for root
	siblingIndex int
	children     []int
}

func writeOutlines(w *pdfWriter, rootRef int, entries []outlineEntry, pageIDs []int, pages []laidOutPage) error {
	if len(entries) == 0 {
		return nil
	}
	nodes := make([]outlineNode, len(entries))
	for i := range entries {
		nodes[i] = outlineNode{refID: w.alloc(), entryIdx: i, parent: -1}
	}

	var topLevel []int
	type stackItem struct {
		idx   int
		level uint8
	}
	var stack []stackItem

	for idx, ent := range entries {
		for len(stack) > 0 && stack[len(stack)-1].level >= ent.level {
			stack = stack[:len(stack)-1]
		}
		if len(stack) > 0 {
			p := stack[len(stack)-1].idx
			nodes[idx].parent = p
			nodes[idx].siblingIndex = len(nodes[p].children)
			nodes[p].children = append(nodes[p].children, idx)
		} else {
			nodes[idx].siblingIndex = len(topLevel)
			topLevel = append(topLevel, idx)
		}
		stack = append(stack, stackItem{idx: idx, level: ent.level})
	}

	if len(topLevel) > 0 {
		rootBody := fmt.Sprintf("<< /Type /Outlines /First %d 0 R /Last %d 0 R /Count %d >>",
			nodes[topLevel[0]].refID, nodes[topLevel[len(topLevel)-1]].refID, len(entries))
		if err := w.writeObj(rootRef, rootBody); err != nil {
			return err
		}
	}

	var countDesc func(idx int) int
	countDesc = func(idx int) int {
		total := 0
		for _, c := range nodes[idx].children {
			total += 1 + countDesc(c)
		}
		return total
	}

	for i := range nodes {
		ent := entries[nodes[i].entryIdx]
		parentRef := rootRef
		siblings := topLevel
		if nodes[i].parent >= 0 {
			parentRef = nodes[nodes[i].parent].refID
			siblings = nodes[nodes[i].parent].children
		}
		var b strings.Builder
		fmt.Fprintf(&b, "<< /Title %s /Parent %d 0 R", w.textString(ent.title), parentRef)
		pos := nodes[i].siblingIndex
		if pos > 0 {
			fmt.Fprintf(&b, " /Prev %d 0 R", nodes[siblings[pos-1]].refID)
		}
		if pos+1 < len(siblings) {
			fmt.Fprintf(&b, " /Next %d 0 R", nodes[siblings[pos+1]].refID)
		}
		if len(nodes[i].children) > 0 {
			firstC := nodes[nodes[i].children[0]].refID
			lastC := nodes[nodes[i].children[len(nodes[i].children)-1]].refID
			fmt.Fprintf(&b, " /First %d 0 R /Last %d 0 R /Count %d", firstC, lastC, countDesc(i))
		}
		if ent.pageIndex >= 0 && ent.pageIndex < len(pageIDs) {
			mb := pages[ent.pageIndex].style.mediaBox
			fmt.Fprintf(&b, " /Dest [ %d 0 R /XYZ %s %s null ]",
				pageIDs[ent.pageIndex], fmtPDFNum(mb.X1), fmtPDFNum(mb.Y2-ent.yTop))
		}
		b.WriteString(" >>")
		if err := w.writeObj(nodes[i].refID, b.String()); err != nil {
			return err
		}
	}
	return nil
}
