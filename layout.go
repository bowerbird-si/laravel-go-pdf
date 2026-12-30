package pdf

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

const (
	maxTableSpan        = 128
	maxTableCols        = 1024
	maxTableCells       = 100_000
	maxTilesPerFragment = 4096
	maxTilesPerDocument = 16384
	minTileDimensionPt  = 0.01
	lineWorkPerDrawOp   = 8
	lineWorkPerPage     = 4096 * lineWorkPerDrawOp
)

type paintOpKind int

const (
	paintRect paintOpKind = iota
	paintLine
	paintImage
	paintSVG
	paintText
	paintClip
	paintEndClip
	paintGroup
)

type paintOp struct {
	kind paintOpKind

	// Rect / Clip / Image / SVG geometry (top-down points)
	x, y, w, h float64
	// Line geometry
	x1, y1, x2, y2 float64
	lineWidth      float64
	color          cssColor

	// Image
	imageIndex int

	// SVG
	svg        *parsedSVG
	clipToTile bool

	// Text
	baselineY   float64
	font        fontID
	fontSize    float64
	text        string
	underline   bool
	lineThrough bool

	// Group (for deferred box backgrounds/borders inserted behind children)
	group []paintOp
}

type linkTargetKind int

const (
	linkExternalURI linkTargetKind = iota
	linkInternalAnchor
)

type linkAnnotation struct {
	x, y, w, h float64
	kind       linkTargetKind
	target     string
}

type outlineEntry struct {
	level     uint8
	title     string
	pageIndex int
	yTop      float64
}

type laidOutPage struct {
	style effectivePageStyle
	ops   []paintOp
	links []linkAnnotation
}

type laidOutDocument struct {
	pages                   []laidOutPage
	images                  []decodedImage
	anchors                 map[string]anchorTarget
	outlines                []outlineEntry
	fonts                   *fontRegistry
	diagnostics             []Diagnostic
	backgroundIdentityCount int
}

type anchorTarget struct {
	pageIndex int
	yTop      float64
}

type cachedAssetKind int

const (
	assetFailed cachedAssetKind = iota
	assetRaster
	assetSVG
)

type cachedAsset struct {
	kind       cachedAssetKind
	imageIndex int
	svg        *parsedSVG
}

type assetCacheKey struct {
	ref      string
	protocol string
	host     string
	path     string
}

// loadAuthorStylesheets loads inline <style>, linked <link rel="stylesheet">,
// and recursive @import stylesheets in cascade order under policy and quotas.
func loadAuthorStylesheets(
	sheets []authorSheet,
	base BaseContext,
	options *EngineOptions,
	resolver ResourceResolver,
	budget *resourceBudget,
	diagnostics *[]Diagnostic,
) (*stylesheet, error) {
	ss := &stylesheet{}
	visited := make(map[string]bool)

	var loadImport func(curBase BaseContext, s *stylesheet, href string) error
	loadImport = func(curBase BaseContext, s *stylesheet, href string) error {
		trimmed := strings.TrimSpace(href)
		if trimmed == "" {
			return nil
		}
		if err := budget.chargeRequest(); err != nil {
			return err
		}
		res, err := resolver.Resolve(trimmed, curBase, options)
		if err != nil {
			if errors.Is(err, ErrLimitExceeded) {
				return err
			}
			*diagnostics = append(*diagnostics, Diagnostic{
				Kind:    DiagnosticResource,
				Message: fmt.Sprintf("failed to load stylesheet %q: %v", trimmed, err),
			})
			return nil
		}
		if err := budget.checkAssetSize(len(res.Bytes)); err != nil {
			return err
		}
		id, nextBase := stylesheetBase(trimmed, res.ResolvedPath, curBase)
		if visited[id] {
			return nil
		}
		visited[id] = true
		return s.parseInto(string(res.Bytes), options, nextBase, func(inner *stylesheet, imp string) error {
			return loadImport(nextBase, inner, imp)
		})
	}

	for _, sh := range sheets {
		if sh.inline {
			if err := ss.parseInto(sh.value, options, base, func(inner *stylesheet, imp string) error {
				return loadImport(base, inner, imp)
			}); err != nil {
				return nil, err
			}
		} else {
			if err := loadImport(base, ss, sh.value); err != nil {
				return nil, err
			}
		}
	}
	return ss, nil
}

type layoutEngine struct {
	dom         *domTree
	stylesheet  *stylesheet
	apiRect     PaperRect
	options     *EngineOptions
	base        BaseContext
	resolver    ResourceResolver
	fonts       *fontRegistry
	budget      *resourceBudget
	diagnostics *[]Diagnostic

	pages            []laidOutPage
	images           []decodedImage
	assetCache       map[assetCacheKey]cachedAsset
	bgIdentities     map[assetCacheKey]bool
	bgTilesUsed      int
	anchors          map[string]anchorTarget
	outlines         []outlineEntry
	curPage          int
	curY             float64
	pageHasContent   bool
	pendingBreak     bool
	selectorWork     *selectorWork
	layoutLinesLeft  int
	inlinePiecesLeft int
	drawOps          int
	drawTextBytes    int
}

func layoutDocument(
	dom *domTree,
	ss *stylesheet,
	apiRect PaperRect,
	options *EngineOptions,
	base BaseContext,
	resolver ResourceResolver,
	fonts *fontRegistry,
	budget *resourceBudget,
	diagnostics []Diagnostic,
) (*laidOutDocument, error) {
	lineBudget := options.Limits.MaxDrawOps * lineWorkPerDrawOp
	pageLineBudget := options.Limits.MaxPages * lineWorkPerPage
	if pageLineBudget > 0 && (lineBudget <= 0 || pageLineBudget < lineBudget) {
		lineBudget = pageLineBudget
	}
	if lineBudget < 1000 {
		lineBudget = 1000
	}
	pieceBudget := options.Limits.MaxDrawOps * 4
	if pieceBudget < 4096 {
		pieceBudget = 4096
	}
	if pieceBudget > 2_000_000 {
		pieceBudget = 2_000_000
	}

	eng := &layoutEngine{
		dom:              dom,
		stylesheet:       ss,
		apiRect:          apiRect,
		options:          options,
		base:             base,
		resolver:         resolver,
		fonts:            fonts,
		budget:           budget,
		diagnostics:      &diagnostics,
		assetCache:       make(map[assetCacheKey]cachedAsset),
		bgIdentities:     make(map[assetCacheKey]bool),
		anchors:          make(map[string]anchorTarget),
		selectorWork:     newSelectorWork(),
		layoutLinesLeft:  lineBudget,
		inlinePiecesLeft: pieceBudget,
	}

	if err := eng.initFirstPage(); err != nil {
		return nil, err
	}

	rootStyle := rootDefaultStyle(options.DefaultFont)
	bodyID := dom.bodyOrRoot()
	var bodyStyle computedStyle
	var err error
	if dom.tagName(bodyID) == "body" {
		bodyStyle, err = eng.computeStyle(bodyID, rootStyle)
		if err != nil {
			return nil, err
		}
	} else {
		bodyStyle = rootStyle
	}

	if bodyStyle.display != displayNone {
		contentX := eng.pageMarginLeft() + bodyStyle.margin.left + bodyStyle.padding.left
		contentW := math.Max(1.0, eng.pageContentWidth()-bodyStyle.margin.left-bodyStyle.margin.right-bodyStyle.padding.left-bodyStyle.padding.right)
		eng.curY += bodyStyle.margin.top
		startY := eng.curY
		hasDec := bodyStyle.backgroundColor.isVisible() || (bodyStyle.background != nil && bodyStyle.background.image != nil)
		decIdx := -1
		if hasDec {
			decIdx = eng.reserveGroup()
		}
		eng.curY += bodyStyle.padding.top
		if err := eng.layoutChildren(bodyID, bodyStyle, contentX, contentW, nil); err != nil {
			return nil, err
		}
		if decIdx >= 0 {
			if eng.curPage == 0 && bodyStyle.height.kind == lengthPt {
				eng.curY = math.Max(eng.curY, startY+bodyStyle.padding.top+bodyStyle.height.value)
			}
			boxX := contentX - bodyStyle.padding.left
			boxW := contentW + bodyStyle.padding.left + bodyStyle.padding.right
			if err := eng.finishBoxDecoration(0, decIdx, boxX, startY, boxW, bodyStyle, bodyStyle.padding.bottom, false); err != nil {
				return nil, err
			}
		}
	}

	if err := eng.renderMarginBoxes(); err != nil {
		return nil, err
	}

	return &laidOutDocument{
		pages:                   eng.pages,
		images:                  eng.images,
		anchors:                 eng.anchors,
		outlines:                eng.outlines,
		fonts:                   eng.fonts,
		diagnostics:             *eng.diagnostics,
		backgroundIdentityCount: len(eng.bgIdentities),
	}, nil
}

func (e *layoutEngine) initFirstPage() error {
	if e.options.Limits.MaxPages <= 0 {
		return newError(ErrLimitExceeded, "page count exceeded limit of 0")
	}
	st := e.stylesheet.effectivePageStyle(e.apiRect, 0)
	e.pages = append(e.pages, laidOutPage{style: st})
	e.curPage = 0
	e.curY = st.margin.top
	e.pageHasContent = false
	e.pendingBreak = false
	return nil
}

func (e *layoutEngine) advancePage() error {
	if len(e.pages) >= e.options.Limits.MaxPages {
		return newError(ErrLimitExceeded, fmt.Sprintf("page count exceeded limit of %d", e.options.Limits.MaxPages))
	}
	nextIdx := len(e.pages)
	st := e.stylesheet.effectivePageStyle(e.apiRect, nextIdx)
	e.pages = append(e.pages, laidOutPage{style: st})
	e.curPage = nextIdx
	e.curY = st.margin.top
	e.pageHasContent = false
	e.pendingBreak = false
	return nil
}

func (e *layoutEngine) flushPendingBreak() error {
	if e.pendingBreak && e.pageHasContent {
		return e.advancePage()
	}
	e.pendingBreak = false
	return nil
}

func (e *layoutEngine) pageMarginLeft() float64 {
	return e.pages[e.curPage].style.margin.left
}

func (e *layoutEngine) pageContentWidth() float64 {
	st := e.pages[e.curPage].style
	return math.Max(1.0, st.mediaBox.Width()-st.margin.left-st.margin.right)
}

func (e *layoutEngine) pageContentTop() float64 {
	return e.pages[e.curPage].style.margin.top
}

func (e *layoutEngine) pageContentBottom() float64 {
	st := e.pages[e.curPage].style
	return math.Max(st.margin.top+1.0, st.mediaBox.Height()-st.margin.bottom)
}

func (e *layoutEngine) pageContentHeight() float64 {
	return math.Max(1.0, e.pageContentBottom()-e.pageContentTop())
}

func (e *layoutEngine) ensureSpace(needed float64) error {
	if err := e.flushPendingBreak(); err != nil {
		return err
	}
	if e.pageHasContent && e.curY+needed > e.pageContentBottom()+0.5 {
		return e.advancePage()
	}
	return nil
}

func (e *layoutEngine) chargeDrawOps(n int) error {
	if n > e.options.Limits.MaxDrawOps-e.drawOps {
		return newError(ErrLimitExceeded, "drawing operation count exceeded limit")
	}
	e.drawOps += n
	return nil
}

func (e *layoutEngine) chargeLineWork() error {
	if e.layoutLinesLeft <= 0 {
		return newError(ErrLimitExceeded, "layout line work exceeded limit")
	}
	e.layoutLinesLeft--
	return nil
}

func (e *layoutEngine) chargeInlinePiece() error {
	if e.inlinePiecesLeft <= 0 {
		return newError(ErrLimitExceeded, "inline layout piece budget exceeded limit")
	}
	e.inlinePiecesLeft--
	return nil
}

func (e *layoutEngine) pushOp(op paintOp) error {
	cost := 1
	if op.kind == paintSVG && op.svg != nil {
		cost = 2 + len(op.svg.commands) + op.svg.pathOps
	}
	if err := e.chargeDrawOps(cost); err != nil {
		return err
	}
	if op.kind == paintText {
		if len(op.text) > e.options.Limits.MaxOutputBytes-e.drawTextBytes {
			return newError(ErrLimitExceeded, "laid-out text bytes exceeded output limit")
		}
		e.drawTextBytes += len(op.text)
	}
	e.pages[e.curPage].ops = append(e.pages[e.curPage].ops, op)
	e.pageHasContent = true
	return nil
}

func (e *layoutEngine) reserveGroup() int {
	idx := len(e.pages[e.curPage].ops)
	e.pages[e.curPage].ops = append(e.pages[e.curPage].ops, paintOp{kind: paintGroup})
	return idx
}

func (e *layoutEngine) computeStyle(nodeID int, parent computedStyle) (computedStyle, error) {
	return e.stylesheet.computeStyle(e.dom, nodeID, parent, e.options.DPI, 12.0, e.selectorWork)
}

func (e *layoutEngine) recordAnchor(nodeID int) {
	if id, ok := e.dom.attr(nodeID, "id"); ok {
		id = strings.TrimSpace(id)
		if id != "" {
			if _, exists := e.anchors[id]; !exists {
				e.anchors[id] = anchorTarget{pageIndex: e.curPage, yTop: e.curY}
			}
		}
	}
	if e.dom.tagName(nodeID) == "a" {
		if name, ok := e.dom.attr(nodeID, "name"); ok {
			name = strings.TrimSpace(name)
			if name != "" {
				if _, exists := e.anchors[name]; !exists {
					e.anchors[name] = anchorTarget{pageIndex: e.curPage, yTop: e.curY}
				}
			}
		}
	}
}

type listContext struct {
	ordered   bool
	style     listStyleType
	nextIndex int
	depth     int
}

type inlineKind int

const (
	inlineText inlineKind = iota
	inlineLineBreak
	inlineImage
	inlineSVG
)

type inlineItem struct {
	kind        inlineKind
	text        string
	font        fontID
	fontSize    float64
	lineHeight  float64
	color       cssColor
	bgColor     cssColor
	bg          *cssBackground
	underline   bool
	lineThrough bool
	whiteSpace  whiteSpace
	link        *linkAnnotation // only kind & target used here
	imgIndex    int
	svg         *parsedSVG
	w, h        float64
}

func (e *layoutEngine) layoutChildren(parentID int, parentStyle computedStyle, x, w float64, listCtx *listContext) error {
	var inlineBuf []inlineItem
	flushInline := func() error {
		if len(inlineBuf) == 0 {
			return nil
		}
		err := e.layoutInlineItems(inlineBuf, parentStyle, x, w, false, nil)
		inlineBuf = inlineBuf[:0]
		return err
	}

	children := e.dom.nodes[parentID].children
	for _, childID := range children {
		n := &e.dom.nodes[childID]
		switch n.kind {
		case domText:
			e.appendTextItems(n.text, parentStyle, nil, &inlineBuf)
		case domElement:
			tag := n.tag
			if tag == "script" || tag == "noscript" || tag == "template" || tag == "style" || tag == "head" || tag == "meta" || tag == "link" || tag == "title" {
				continue
			}
			childStyle, err := e.computeStyle(childID, parentStyle)
			if err != nil {
				return err
			}
			if childStyle.display == displayNone {
				continue
			}
			if isBlockLevel(childStyle.display, tag) {
				if err := flushInline(); err != nil {
					return err
				}
				if err := e.layoutBlock(childID, childStyle, x, w, listCtx); err != nil {
					return err
				}
			} else {
				if err := e.collectInlineNode(childID, childStyle, nil, &inlineBuf); err != nil {
					return err
				}
			}
		}
	}
	return flushInline()
}

func isBlockLevel(d cssDisplay, tag string) bool {
	if tag == "img" || tag == "svg" || tag == "br" {
		return false
	}
	switch d {
	case displayBlock, displayListItem, displayTable, displayTableHeaderGroup, displayTableRowGroup, displayTableFooterGroup, displayTableRow:
		return true
	default:
		return false
	}
}

func (e *layoutEngine) appendTextItems(raw string, style computedStyle, link *linkAnnotation, out *[]inlineItem) {
	if raw == "" {
		return
	}
	primaryFont := e.fonts.resolve(style.fontFamilies, style.fontBold, style.fontItalic, e.options.DefaultFont)
	lh := style.effectiveLineHeight(e.options.FontHeightRatio)

	// Split text into segments if Base14 needs a Unicode TrueType fallback for specific runes.
	emitSegment := func(seg string, f fontID) {
		if seg == "" {
			return
		}
		*out = append(*out, inlineItem{
			kind:        inlineText,
			text:        seg,
			font:        f,
			fontSize:    style.fontSize,
			lineHeight:  lh,
			color:       style.color,
			bgColor:     style.backgroundColor,
			bg:          style.background,
			underline:   style.underline,
			lineThrough: style.lineThrough,
			whiteSpace:  style.whiteSpace,
			link:        link,
		})
	}

	if primaryFont.kind == fontKindTrueType || len(e.fonts.embedded) == 0 {
		emitSegment(raw, primaryFont)
		return
	}

	var buf strings.Builder
	curFont := primaryFont
	for _, ch := range raw {
		targetFont := primaryFont
		if _, ok := charToWinAnsi(ch); !ok && ch != '\n' && ch != '\r' && ch != '\t' {
			if fb, ok := e.fonts.findUnicodeFallback(ch, style.fontBold, style.fontItalic); ok {
				targetFont = fb
			}
		}
		if targetFont != curFont && buf.Len() > 0 {
			emitSegment(buf.String(), curFont)
			buf.Reset()
		}
		curFont = targetFont
		buf.WriteRune(ch)
	}
	if buf.Len() > 0 {
		emitSegment(buf.String(), curFont)
	}
}

func (e *layoutEngine) collectInlineNode(nodeID int, style computedStyle, inheritedLink *linkAnnotation, out *[]inlineItem) error {
	e.recordAnchor(nodeID)
	tag := e.dom.tagName(nodeID)
	switch tag {
	case "br":
		*out = append(*out, inlineItem{
			kind:       inlineLineBreak,
			lineHeight: style.effectiveLineHeight(e.options.FontHeightRatio),
		})
		return nil
	case "img":
		return e.collectImgElement(nodeID, style, inheritedLink, out)
	case "svg":
		return e.collectInlineSVGElement(nodeID, style, inheritedLink, out)
	}

	activeLink := inheritedLink
	if tag == "a" {
		if href, ok := e.dom.attr(nodeID, "href"); ok {
			if parsed := parseSafeLinkTarget(href); parsed != nil {
				activeLink = parsed
			}
		}
	}

	for _, childID := range e.dom.nodes[nodeID].children {
		n := &e.dom.nodes[childID]
		switch n.kind {
		case domText:
			e.appendTextItems(n.text, style, activeLink, out)
		case domElement:
			ctag := n.tag
			if ctag == "script" || ctag == "noscript" || ctag == "template" || ctag == "style" {
				continue
			}
			childStyle, err := e.computeStyle(childID, style)
			if err != nil {
				return err
			}
			if childStyle.display == displayNone {
				continue
			}
			if err := e.collectInlineNode(childID, childStyle, activeLink, out); err != nil {
				return err
			}
		}
	}
	return nil
}

func parseSafeLinkTarget(href string) *linkAnnotation {
	trimmed := strings.TrimSpace(href)
	if trimmed == "" {
		return nil
	}
	if strings.HasPrefix(trimmed, "#") && len(trimmed) > 1 {
		return &linkAnnotation{kind: linkInternalAnchor, target: trimmed}
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
		return &linkAnnotation{kind: linkExternalURI, target: trimmed}
	}
	return nil
}

func (e *layoutEngine) loadImageAsset(ref string, base BaseContext) (cachedAsset, error) {
	key := assetCacheKey{ref: ref, protocol: base.Protocol, host: base.Host, path: base.Path}
	if cached, ok := e.assetCache[key]; ok {
		return cached, nil
	}
	if err := e.budget.chargeRequest(); err != nil {
		return cachedAsset{}, err
	}
	res, err := e.resolver.Resolve(ref, base, e.options)
	if err != nil {
		if errors.Is(err, ErrLimitExceeded) {
			return cachedAsset{}, err
		}
		*e.diagnostics = append(*e.diagnostics, Diagnostic{
			Kind:    DiagnosticResource,
			Message: fmt.Sprintf("failed to load image %q: %v", ref, err),
		})
		failed := cachedAsset{kind: assetFailed}
		e.assetCache[key] = failed
		return failed, nil
	}
	if err := e.budget.checkAssetSize(len(res.Bytes)); err != nil {
		return cachedAsset{}, err
	}

	isSVG := strings.Contains(strings.ToLower(res.MIMEType), "svg") ||
		strings.HasSuffix(strings.ToLower(strings.Split(ref, "?")[0]), ".svg") ||
		bytes.Contains(bytes.TrimSpace(res.Bytes[:min(len(res.Bytes), 256)]), []byte("<svg"))

	if isSVG {
		parsed, err := parseSVG(res.Bytes, e.options.DPI, e.options.Limits)
		if err != nil {
			if errors.Is(err, ErrLimitExceeded) {
				return cachedAsset{}, err
			}
			*e.diagnostics = append(*e.diagnostics, Diagnostic{
				Kind:    DiagnosticResource,
				Message: fmt.Sprintf("failed to parse SVG %q: %v", ref, err),
			})
			failed := cachedAsset{kind: assetFailed}
			e.assetCache[key] = failed
			return failed, nil
		}
		entry := cachedAsset{kind: assetSVG, svg: parsed}
		e.assetCache[key] = entry
		return entry, nil
	}

	decoded, err := decodeRasterImage(res.Bytes, e.budget)
	if err != nil {
		if errors.Is(err, ErrLimitExceeded) {
			return cachedAsset{}, err
		}
		*e.diagnostics = append(*e.diagnostics, Diagnostic{
			Kind:    DiagnosticResource,
			Message: fmt.Sprintf("failed to decode image %q: %v", ref, err),
		})
		failed := cachedAsset{kind: assetFailed}
		e.assetCache[key] = failed
		return failed, nil
	}
	idx := len(e.images)
	e.images = append(e.images, decoded)
	entry := cachedAsset{kind: assetRaster, imageIndex: idx}
	e.assetCache[key] = entry
	return entry, nil
}

func (e *layoutEngine) resolveImageDims(intrinsicW, intrinsicH float64, style computedStyle) (float64, float64) {
	if intrinsicW <= 0 {
		intrinsicW = 1
	}
	if intrinsicH <= 0 {
		intrinsicH = 1
	}
	var w, h float64
	hasW := style.width.kind == lengthPt && style.width.value > 0
	hasH := style.height.kind == lengthPt && style.height.value > 0
	switch {
	case hasW && hasH:
		w, h = style.width.value, style.height.value
	case hasW:
		w = style.width.value
		h = w * intrinsicH / intrinsicW
	case hasH:
		h = style.height.value
		w = h * intrinsicW / intrinsicH
	default:
		w, h = intrinsicW, intrinsicH
	}
	return w, h
}

func (e *layoutEngine) collectImgElement(nodeID int, style computedStyle, link *linkAnnotation, out *[]inlineItem) error {
	src, ok := e.dom.attr(nodeID, "src")
	if !ok || strings.TrimSpace(src) == "" {
		return nil
	}
	asset, err := e.loadImageAsset(src, e.base)
	if err != nil {
		return err
	}
	pxToPt := 72.0 / math.Max(e.options.DPI, 1.0)
	switch asset.kind {
	case assetRaster:
		img := &e.images[asset.imageIndex]
		w, h := e.resolveImageDims(float64(img.width)*pxToPt, float64(img.height)*pxToPt, style)
		*out = append(*out, inlineItem{
			kind:     inlineImage,
			imgIndex: asset.imageIndex,
			w:        w,
			h:        h,
			link:     link,
		})
	case assetSVG:
		w, h := e.resolveImageDims(asset.svg.widthPt, asset.svg.heightPt, style)
		*out = append(*out, inlineItem{
			kind: inlineSVG,
			svg:  asset.svg,
			w:    w,
			h:    h,
			link: link,
		})
	default:
		if alt, ok := e.dom.attr(nodeID, "alt"); ok && strings.TrimSpace(alt) != "" {
			e.appendTextItems(alt, style, link, out)
		}
	}
	return nil
}

func (e *layoutEngine) collectInlineSVGElement(nodeID int, style computedStyle, link *linkAnnotation, out *[]inlineItem) error {
	xmlStr := e.dom.serializeXML(nodeID)
	parsed, err := parseSVG([]byte(xmlStr), e.options.DPI, e.options.Limits)
	if err != nil {
		if errors.Is(err, ErrLimitExceeded) {
			return err
		}
		*e.diagnostics = append(*e.diagnostics, Diagnostic{
			Kind:    DiagnosticResource,
			Message: fmt.Sprintf("failed to parse inline <svg>: %v", err),
		})
		return nil
	}
	w, h := e.resolveImageDims(parsed.widthPt, parsed.heightPt, style)
	*out = append(*out, inlineItem{
		kind: inlineSVG,
		svg:  parsed,
		w:    w,
		h:    h,
		link: link,
	})
	return nil
}

// --- Inline line breaking and painting ---

type linePieceKind int

const (
	pieceText linePieceKind = iota
	pieceImage
	pieceSVG
)

type linePiece struct {
	kind        linePieceKind
	text        string
	font        fontID
	fontSize    float64
	lineHeight  float64
	color       cssColor
	bgColor     cssColor
	underline   bool
	lineThrough bool
	link        *linkAnnotation
	imgIndex    int
	svg         *parsedSVG
	w, h        float64
}

type layoutLine struct {
	pieces []linePiece
	width  float64
	height float64
}

const maxPiecesPerLine = 4096

func (e *layoutEngine) emitInlineLines(items []inlineItem, maxW float64, onLine func(layoutLine) error) error {
	var cur layoutLine
	lastWasSpace := true

	flushLine := func(minH float64, resetSpace bool) error {
		if err := e.chargeLineWork(); err != nil {
			return err
		}
		// Trim trailing whitespace on normal lines.
		for len(cur.pieces) > 0 {
			last := &cur.pieces[len(cur.pieces)-1]
			if last.kind == pieceText && strings.TrimSpace(last.text) == "" {
				cur.width -= last.w
				cur.pieces = cur.pieces[:len(cur.pieces)-1]
			} else {
				break
			}
		}
		if cur.height < minH {
			cur.height = minH
		}
		if err := onLine(cur); err != nil {
			return err
		}
		cur.pieces = cur.pieces[:0]
		cur.width = 0
		cur.height = 0
		if resetSpace {
			lastWasSpace = true
		}
		return nil
	}

	addPiece := func(p linePiece, allowWrap bool) error {
		if err := e.chargeInlinePiece(); err != nil {
			return err
		}
		if allowWrap && len(cur.pieces) > 0 && cur.width+p.w > maxW+0.5 {
			// Preserve lastWasSpace when wrapping a non-space token so whitespace
			// following this wrapped word is not suppressed on the new line.
			isSpace := p.kind == pieceText && strings.TrimSpace(p.text) == ""
			if err := flushLine(p.lineHeight, isSpace); err != nil {
				return err
			}
			// Skip leading space on wrapped line.
			if isSpace {
				return nil
			}
		}
		if len(cur.pieces) >= maxPiecesPerLine {
			return newError(ErrLimitExceeded, "single line inline piece count exceeded limit")
		}
		cur.pieces = append(cur.pieces, p)
		cur.width += p.w
		if p.h > cur.height {
			cur.height = p.h
		}
		if p.lineHeight > cur.height {
			cur.height = p.lineHeight
		}
		return nil
	}

	for _, it := range items {
		switch it.kind {
		case inlineLineBreak:
			if err := flushLine(it.lineHeight, true); err != nil {
				return err
			}
		case inlineImage:
			lastWasSpace = false
			p := linePiece{kind: pieceImage, imgIndex: it.imgIndex, w: it.w, h: it.h, lineHeight: it.h, link: it.link}
			if err := addPiece(p, true); err != nil {
				return err
			}
		case inlineSVG:
			lastWasSpace = false
			p := linePiece{kind: pieceSVG, svg: it.svg, w: it.w, h: it.h, lineHeight: it.h, link: it.link}
			if err := addPiece(p, true); err != nil {
				return err
			}
		case inlineText:
			if it.whiteSpace == wsPre || it.whiteSpace == wsPreWrap {
				src := it.text
				first := true
				for {
					var seg string
					var hasMore bool
					if idx := strings.IndexByte(src, '\n'); idx >= 0 {
						seg = strings.TrimSuffix(src[:idx], "\r")
						src = src[idx+1:]
						hasMore = true
					} else {
						seg = strings.TrimSuffix(src, "\r")
						hasMore = false
					}
					if !first {
						if err := flushLine(it.lineHeight, true); err != nil {
							return err
						}
					}
					first = false
					if seg != "" {
						w := e.fonts.measureText(it.font, it.fontSize, seg, e.diagnostics)
						p := linePiece{
							kind: pieceText, text: seg, font: it.font, fontSize: it.fontSize,
							lineHeight: it.lineHeight, color: it.color, bgColor: it.bgColor,
							underline: it.underline, lineThrough: it.lineThrough, link: it.link,
							w: w, h: it.lineHeight,
						}
						if err := addPiece(p, it.whiteSpace == wsPreWrap); err != nil {
							return err
						}
						lastWasSpace = false
					}
					if !hasMore {
						break
					}
				}
				continue
			}

			// Incremental normal/nowrap whitespace collapsing without materializing a full slice.
			allowWrap := it.whiteSpace != wsNoWrap
			err := forEachNormalToken(it.text, &lastWasSpace, func(tok string) error {
				if tok == " " && len(cur.pieces) == 0 {
					return nil
				}
				w := e.fonts.measureText(it.font, it.fontSize, tok, e.diagnostics)
				p := linePiece{
					kind: pieceText, text: tok, font: it.font, fontSize: it.fontSize,
					lineHeight: it.lineHeight, color: it.color, bgColor: it.bgColor,
					underline: it.underline, lineThrough: it.lineThrough, link: it.link,
					w: w, h: it.lineHeight,
				}
				return addPiece(p, allowWrap)
			})
			if err != nil {
				return err
			}
		}
	}

	if len(cur.pieces) > 0 {
		if err := flushLine(0, true); err != nil {
			return err
		}
	}
	return nil
}

func forEachNormalToken(text string, lastWasSpace *bool, visit func(string) error) error {
	wordStart := -1
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' {
			if wordStart >= 0 {
				if err := visit(text[wordStart:i]); err != nil {
					return err
				}
				wordStart = -1
			}
			if !*lastWasSpace {
				*lastWasSpace = true
				if err := visit(" "); err != nil {
					return err
				}
			}
		} else {
			if wordStart < 0 {
				wordStart = i
			}
			*lastWasSpace = false
		}
	}
	if wordStart >= 0 {
		return visit(text[wordStart:])
	}
	return nil
}

func (e *layoutEngine) layoutInlineItems(items []inlineItem, style computedStyle, x, w float64, dryRun bool, totalHeightOut *float64) error {
	totalH := 0.0
	err := e.emitInlineLines(items, w, func(ln layoutLine) error {
		totalH += ln.height
		if dryRun {
			return nil
		}
		if err := e.ensureSpace(ln.height); err != nil {
			return err
		}
		offsetX := x
		switch style.textAlign {
		case alignCenter:
			if w > ln.width {
				offsetX = x + (w-ln.width)/2.0
			}
		case alignRight:
			if w > ln.width {
				offsetX = x + (w - ln.width)
			}
		}
		cx := offsetX
		lineTop := e.curY
		// Merge adjacent text runs with identical styling & link for cleaner PDF extraction.
		for i := 0; i < len(ln.pieces); {
			p := ln.pieces[i]
			switch p.kind {
			case pieceImage:
				py := lineTop + (ln.height - p.h)
				if err := e.pushOp(paintOp{kind: paintImage, imageIndex: p.imgIndex, x: cx, y: py, w: p.w, h: p.h}); err != nil {
					return err
				}
				if p.link != nil {
					e.pages[e.curPage].links = append(e.pages[e.curPage].links, linkAnnotation{
						x: cx, y: py, w: p.w, h: p.h, kind: p.link.kind, target: p.link.target,
					})
				}
				cx += p.w
				i++
			case pieceSVG:
				py := lineTop + (ln.height - p.h)
				if err := e.pushOp(paintOp{kind: paintSVG, svg: p.svg, x: cx, y: py, w: p.w, h: p.h}); err != nil {
					return err
				}
				if p.link != nil {
					e.pages[e.curPage].links = append(e.pages[e.curPage].links, linkAnnotation{
						x: cx, y: py, w: p.w, h: p.h, kind: p.link.kind, target: p.link.target,
					})
				}
				cx += p.w
				i++
			case pieceText:
				var sb strings.Builder
				sb.WriteString(p.text)
				runW := p.w
				j := i + 1
				for j < len(ln.pieces) {
					nx := ln.pieces[j]
					if nx.kind == pieceText && nx.font == p.font && nx.fontSize == p.fontSize &&
						nx.color == p.color && nx.bgColor == p.bgColor &&
						nx.underline == p.underline && nx.lineThrough == p.lineThrough &&
						linksEqual(nx.link, p.link) {
						sb.WriteString(nx.text)
						runW += nx.w
						j++
					} else {
						break
					}
				}
				if p.bgColor.isVisible() {
					if err := e.pushOp(paintOp{kind: paintRect, x: cx, y: lineTop, w: runW, h: ln.height, color: p.bgColor}); err != nil {
						return err
					}
				}
				asc := e.fonts.ascenderRatio(p.font) * p.fontSize
				baselineY := lineTop + math.Max(asc, (ln.height-p.fontSize)/2.0+asc)
				if err := e.pushOp(paintOp{
					kind:        paintText,
					x:           cx,
					baselineY:   baselineY,
					font:        p.font,
					fontSize:    p.fontSize,
					color:       p.color,
					text:        sb.String(),
					w:           runW,
					underline:   p.underline,
					lineThrough: p.lineThrough,
				}); err != nil {
					return err
				}
				if p.link != nil {
					e.pages[e.curPage].links = append(e.pages[e.curPage].links, linkAnnotation{
						x: cx, y: lineTop, w: runW, h: ln.height, kind: p.link.kind, target: p.link.target,
					})
				}
				cx += runW
				i = j
			}
		}
		e.curY += ln.height
		return nil
	})
	if err != nil {
		return err
	}
	if totalHeightOut != nil {
		*totalHeightOut = totalH
	}
	return nil
}

func linksEqual(a, b *linkAnnotation) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.kind == b.kind && a.target == b.target
}

// --- Block, list, and table layout ---

func (e *layoutEngine) layoutBlock(nodeID int, style computedStyle, availX, availW float64, listCtx *listContext) error {
	if style.pageBreakBefore == breakAlways {
		if e.pageHasContent {
			if err := e.advancePage(); err != nil {
				return err
			}
		}
		e.pendingBreak = false
	} else {
		if err := e.flushPendingBreak(); err != nil {
			return err
		}
	}

	tag := e.dom.tagName(nodeID)
	if style.display == displayTable || tag == "table" {
		if err := e.layoutTable(nodeID, style, availX, availW); err != nil {
			return err
		}
		if style.pageBreakAfter == breakAlways {
			e.pendingBreak = true
		}
		return nil
	}

	if tag == "hr" {
		e.curY += style.margin.top
		if err := e.ensureSpace(math.Max(1.0, style.borderTop.width)); err != nil {
			return err
		}
		e.recordAnchor(nodeID)
		lw := style.borderTop.width
		if lw <= 0 {
			lw = 0.75
		}
		col := style.borderTop.color
		if !col.isVisible() {
			col = cssColor{128, 128, 128, 255}
		}
		if err := e.pushOp(paintOp{
			kind: paintLine, x1: availX + style.margin.left, y1: e.curY,
			x2: availX + availW - style.margin.right, y2: e.curY,
			lineWidth: lw, color: col,
		}); err != nil {
			return err
		}
		e.curY += lw + style.margin.bottom
		if style.pageBreakAfter == breakAlways {
			e.pendingBreak = true
		}
		return nil
	}

	outerW := style.blockWidth(availW)
	boxX := availX + style.margin.left
	contentX := boxX + style.borderLeft.width + style.padding.left
	contentW := math.Max(1.0, outerW-style.borderLeft.width-style.borderRight.width-style.padding.left-style.padding.right)

	// break-inside: avoid — estimate height; if it doesn't fit on current page but fits on a fresh page, advance first.
	if style.pageBreakInside == breakAvoid && e.pageHasContent {
		estH, err := e.estimateBlockHeight(nodeID, style, contentW)
		if err != nil {
			return err
		}
		remaining := e.pageContentBottom() - (e.curY + style.margin.top)
		if estH > remaining+0.5 && estH <= e.pageContentHeight()+0.5 {
			if err := e.advancePage(); err != nil {
				return err
			}
		}
	}

	e.curY += style.margin.top
	if style.height.kind == lengthPt && style.height.value > 0 && e.pageHasContent {
		totalH := style.blockHeight()
		if totalH <= e.pageContentHeight() && e.curY+totalH > e.pageContentBottom()+0.5 {
			if err := e.advancePage(); err != nil {
				return err
			}
		}
	}

	startPage := e.curPage
	startY := e.curY
	e.recordAnchor(nodeID)

	// Record heading outline entry if h1..h6.
	if len(tag) == 2 && tag[0] == 'h' && tag[1] >= '1' && tag[1] <= '6' {
		title := strings.TrimSpace(collapseWhitespace(e.dom.textContent(nodeID)))
		if title != "" {
			e.outlines = append(e.outlines, outlineEntry{
				level:     tag[1] - '0',
				title:     title,
				pageIndex: e.curPage,
				yTop:      e.curY,
			})
		}
	}

	// Reserve background/border group slot behind children.
	needsDec := style.backgroundColor.isVisible() ||
		(style.background != nil && style.background.image != nil) ||
		style.borderTop.visible || style.borderRight.visible || style.borderBottom.visible || style.borderLeft.visible
	decIdx := -1
	if needsDec {
		decIdx = e.reserveGroup()
	}

	e.curY += style.borderTop.width + style.padding.top

	// Handle list containers & items.
	var childListCtx *listContext
	if tag == "ul" || tag == "ol" {
		depth := 0
		if listCtx != nil {
			depth = listCtx.depth + 1
		}
		startNum := 1
		if tag == "ol" {
			if stAttr, ok := e.dom.attr(nodeID, "start"); ok {
				if parsed, err := strconv.Atoi(strings.TrimSpace(stAttr)); err == nil {
					startNum = parsed
				}
			}
		}
		lst := style.listStyleType
		if tag == "ul" && depth == 1 && lst == listDisc {
			lst = listCircle
		} else if tag == "ul" && depth >= 2 && lst == listDisc {
			lst = listSquare
		}
		childListCtx = &listContext{
			ordered:   tag == "ol",
			style:     lst,
			nextIndex: startNum,
			depth:     depth,
		}
	}

	if style.display == displayListItem && listCtx != nil && listCtx.style != listNone {
		marker := formatListMarker(listCtx.style, listCtx.nextIndex)
		listCtx.nextIndex++
		if marker != "" {
			// Prepend marker to first inline line or paint directly in the left gutter.
			markerFont := e.fonts.resolve(style.fontFamilies, style.fontBold, style.fontItalic, e.options.DefaultFont)
			markerW := e.fonts.measureText(markerFont, style.fontSize, marker+" ", e.diagnostics)
			lh := style.effectiveLineHeight(e.options.FontHeightRatio)
			if err := e.ensureSpace(lh); err != nil {
				return err
			}
			asc := e.fonts.ascenderRatio(markerFont) * style.fontSize
			baselineY := e.curY + math.Max(asc, (lh-style.fontSize)/2.0+asc)
			mx := math.Max(e.pageMarginLeft(), contentX-markerW)
			if err := e.pushOp(paintOp{
				kind: paintText, x: mx, baselineY: baselineY,
				font: markerFont, fontSize: style.fontSize, color: style.color,
				text: marker, w: markerW,
			}); err != nil {
				return err
			}
		}
	}

	if err := e.layoutChildren(nodeID, style, contentX, contentW, childListCtx); err != nil {
		return err
	}

	if style.height.kind == lengthPt && style.height.value > 0 && e.curPage == startPage {
		minEnd := startY + style.blockHeight() - style.padding.bottom - style.borderBottom.width
		if e.curY < minEnd {
			e.curY = minEnd
		}
	}

	if decIdx >= 0 {
		if err := e.finishBoxDecoration(startPage, decIdx, boxX, startY, outerW, style, style.padding.bottom+style.borderBottom.width, true); err != nil {
			return err
		}
	}

	e.curY += style.padding.bottom + style.borderBottom.width + style.margin.bottom

	if style.pageBreakAfter == breakAlways {
		e.pendingBreak = true
	}
	return nil
}

func (s computedStyle) blockWidth(available float64) float64 {
	edges := s.padding.left + s.padding.right + s.borderLeft.width + s.borderRight.width
	width := available - s.margin.left - s.margin.right
	if s.width.value > 0 {
		switch s.width.kind {
		case lengthPt:
			width = s.width.value
			if s.boxSizing != "border-box" {
				width += edges
			}
		case lengthPercent:
			width = available * s.width.value / 100
			// Preserve the existing percentage layout when box-sizing is omitted.
			if s.boxSizing == "content-box" {
				width += edges
			}
		}
	}
	if s.boxSizing == "border-box" {
		width = math.Max(edges, width)
	}
	return math.Max(1, width)
}

func (s computedStyle) blockHeight() float64 {
	edges := s.padding.top + s.padding.bottom + s.borderTop.width + s.borderBottom.width
	if s.boxSizing == "border-box" {
		return math.Max(edges, s.height.value)
	}
	return s.height.value + edges
}

func (e *layoutEngine) estimateBlockHeight(nodeID int, style computedStyle, contentW float64) (float64, error) {
	if style.height.kind == lengthPt && style.height.value > 0 {
		return style.blockHeight(), nil
	}
	h := style.padding.top + style.padding.bottom + style.borderTop.width + style.borderBottom.width
	var inlineBuf []inlineItem
	flushDry := func() error {
		if len(inlineBuf) == 0 {
			return nil
		}
		var lh float64
		if err := e.layoutInlineItems(inlineBuf, style, 0, contentW, true, &lh); err != nil {
			return err
		}
		h += lh
		inlineBuf = inlineBuf[:0]
		return nil
	}
	for _, childID := range e.dom.nodes[nodeID].children {
		n := &e.dom.nodes[childID]
		switch n.kind {
		case domText:
			e.appendTextItems(n.text, style, nil, &inlineBuf)
		case domElement:
			if n.tag == "script" || n.tag == "noscript" || n.tag == "template" || n.tag == "style" {
				continue
			}
			cs, err := e.computeStyle(childID, style)
			if err != nil {
				return 0, err
			}
			if cs.display == displayNone {
				continue
			}
			if isBlockLevel(cs.display, n.tag) {
				if err := flushDry(); err != nil {
					return 0, err
				}
				cw := math.Max(1.0, cs.blockWidth(contentW)-cs.padding.left-cs.padding.right-cs.borderLeft.width-cs.borderRight.width)
				ch, err := e.estimateBlockHeight(childID, cs, cw)
				if err != nil {
					return 0, err
				}
				h += cs.margin.top + ch + cs.margin.bottom
			} else {
				if err := e.collectInlineNode(childID, cs, nil, &inlineBuf); err != nil {
					return 0, err
				}
			}
		}
	}
	if err := flushDry(); err != nil {
		return 0, err
	}
	return h, nil
}

func (e *layoutEngine) finishBoxDecoration(startPage, decIdx int, boxX, startY, boxW float64, style computedStyle, bottomExtra float64, drawBorders bool) error {
	var boxH float64
	if e.curPage == startPage {
		boxH = math.Max(0, e.curY+bottomExtra-startY)
	} else {
		boxH = math.Max(0, e.pages[startPage].style.mediaBox.Height()-e.pages[startPage].style.margin.bottom-startY)
	}
	if boxW <= 0 || boxH <= 0 {
		return nil
	}
	var ops []paintOp
	if style.backgroundColor.isVisible() {
		if err := e.chargeDrawOps(1); err != nil {
			return err
		}
		ops = append(ops, paintOp{kind: paintRect, x: boxX, y: startY, w: boxW, h: boxH, color: style.backgroundColor})
	}
	if style.background != nil && style.background.image != nil {
		bgOps, err := e.buildBackgroundImageOps(style.background, boxX, startY, boxW, boxH)
		if err != nil {
			return err
		}
		ops = append(ops, bgOps...)
	}
	if drawBorders {
		borderOps, err := e.buildBorderOps(boxX, startY, boxW, boxH, style)
		if err != nil {
			return err
		}
		ops = append(ops, borderOps...)
	}
	if len(ops) > 0 {
		e.pages[startPage].ops[decIdx].group = ops
		e.pageHasContent = true
	}
	return nil
}

func (e *layoutEngine) buildBorderOps(x, y, w, h float64, style computedStyle) ([]paintOp, error) {
	var ops []paintOp
	addEdge := func(edge borderEdge, x1, y1, x2, y2 float64) error {
		if !edge.visible || edge.width <= 0 || !edge.color.isVisible() {
			return nil
		}
		if err := e.chargeDrawOps(1); err != nil {
			return err
		}
		ops = append(ops, paintOp{kind: paintLine, x1: x1, y1: y1, x2: x2, y2: y2, lineWidth: edge.width, color: edge.color})
		return nil
	}
	if err := addEdge(style.borderTop, x, y+style.borderTop.width/2, x+w, y+style.borderTop.width/2); err != nil {
		return nil, err
	}
	if err := addEdge(style.borderBottom, x, y+h-style.borderBottom.width/2, x+w, y+h-style.borderBottom.width/2); err != nil {
		return nil, err
	}
	if err := addEdge(style.borderLeft, x+style.borderLeft.width/2, y, x+style.borderLeft.width/2, y+h); err != nil {
		return nil, err
	}
	if err := addEdge(style.borderRight, x+w-style.borderRight.width/2, y, x+w-style.borderRight.width/2, y+h); err != nil {
		return nil, err
	}
	return ops, nil
}

func (e *layoutEngine) buildBackgroundImageOps(bg *cssBackground, boxX, boxY, boxW, boxH float64) ([]paintOp, error) {
	if bg == nil || bg.image == nil || bg.image.src == "" || boxW <= 0 || boxH <= 0 {
		return nil, nil
	}
	base := e.base
	if bg.image.base != nil {
		base = *bg.image.base
	}
	key := assetCacheKey{ref: bg.image.src, protocol: base.Protocol, host: base.Host, path: base.Path}
	e.bgIdentities[key] = true

	asset, err := e.loadImageAsset(bg.image.src, base)
	if err != nil {
		return nil, err
	}
	if asset.kind == assetFailed {
		return nil, nil
	}

	pxToPt := 72.0 / math.Max(e.options.DPI, 1.0)
	var intrW, intrH float64
	if asset.kind == assetRaster {
		img := &e.images[asset.imageIndex]
		intrW = float64(img.width) * pxToPt
		intrH = float64(img.height) * pxToPt
	} else {
		intrW = asset.svg.widthPt
		intrH = asset.svg.heightPt
	}
	if intrW <= 0 || intrH <= 0 {
		return nil, nil
	}

	// Resolve tile size.
	var tileW, tileH float64
	switch bg.size.kind {
	case bgSizeCover:
		scale := math.Max(boxW/intrW, boxH/intrH)
		tileW, tileH = intrW*scale, intrH*scale
	case bgSizeContain:
		scale := math.Min(boxW/intrW, boxH/intrH)
		tileW, tileH = intrW*scale, intrH*scale
	default:
		resolveLen := func(l cssLength, ref float64) (float64, bool) {
			switch l.kind {
			case lengthPt:
				return l.value, true
			case lengthPercent:
				return ref * (l.value / 100.0), true
			default:
				return 0, false
			}
		}
		rw, okW := resolveLen(bg.size.w, boxW)
		rh, okH := resolveLen(bg.size.h, boxH)
		switch {
		case okW && okH:
			tileW, tileH = rw, rh
		case okW:
			tileW = rw
			tileH = rw * intrH / intrW
		case okH:
			tileH = rh
			tileW = rh * intrW / intrH
		default:
			tileW, tileH = intrW, intrH
		}
	}

	// Skip degenerate tiles silently per threat model.
	if math.IsNaN(tileW) || math.IsInf(tileW, 0) || math.IsNaN(tileH) || math.IsInf(tileH, 0) ||
		tileW < minTileDimensionPt || tileH < minTileDimensionPt {
		return nil, nil
	}

	resolvePos := func(l cssLength, boxDim, tileDim float64) float64 {
		switch l.kind {
		case lengthPt:
			return l.value
		case lengthPercent:
			return (boxDim - tileDim) * (l.value / 100.0)
		default:
			return 0
		}
	}
	originX := boxX + resolvePos(bg.posX, boxW, tileW)
	originY := boxY + resolvePos(bg.posY, boxH, tileH)
	if !pdfOperandsFinite(boxX, boxY, boxW, boxH, tileW, tileH, originX, originY) {
		return nil, nil
	}

	// Compute tile range in float64 BEFORE any integer conversion so extreme CSS lengths
	// can never overflow signed int or pass a negative capacity to make.
	calcAxis := func(origin, tileDim, boxStart, boxEnd float64, repeat bool) (float64, int, bool) {
		if !repeat {
			return 0, 1, true
		}
		firstF := math.Floor((boxStart - origin) / tileDim)
		lastF := math.Ceil((boxEnd-origin)/tileDim) - 1
		if math.IsNaN(firstF) || math.IsInf(firstF, 0) || math.IsNaN(lastF) || math.IsInf(lastF, 0) {
			return 0, 0, false
		}
		if math.Abs(firstF) > 1e12 || math.Abs(lastF) > 1e12 {
			return 0, 0, false
		}
		if lastF < firstF {
			return 0, 0, false
		}
		spanF := lastF - firstF + 1
		if math.IsNaN(spanF) || math.IsInf(spanF, 0) || spanF > float64(maxTilesPerFragment) {
			return 0, 0, false
		}
		return firstF, int(spanF), true
	}
	startX, countX, okX := calcAxis(originX, tileW, boxX, boxX+boxW, bg.repeat == bgRepeatBoth || bg.repeat == bgRepeatX)
	startY, countY, okY := calcAxis(originY, tileH, boxY, boxY+boxH, bg.repeat == bgRepeatBoth || bg.repeat == bgRepeatY)
	if !okX || !okY || countX <= 0 || countY <= 0 {
		return nil, nil
	}
	if countX > maxTilesPerFragment/countY {
		// Skip oversized tile grid silently per threat model.
		return nil, nil
	}
	totalTiles := countX * countY
	if totalTiles > maxTilesPerDocument-e.bgTilesUsed {
		return nil, nil
	}
	e.bgTilesUsed += totalTiles

	if err := e.chargeDrawOps(2); err != nil {
		return nil, err
	}
	ops := make([]paintOp, 0, totalTiles+2)
	ops = append(ops, paintOp{kind: paintClip, x: boxX, y: boxY, w: boxW, h: boxH})
	for ry := 0; ry < countY; ry++ {
		ty := originY + (startY+float64(ry))*tileH
		for rx := 0; rx < countX; rx++ {
			tx := originX + (startX+float64(rx))*tileW
			if !pdfOperandsFinite(tx, ty) {
				continue
			}
			if asset.kind == assetRaster {
				if err := e.chargeDrawOps(1); err != nil {
					return nil, err
				}
				ops = append(ops, paintOp{kind: paintImage, imageIndex: asset.imageIndex, x: tx, y: ty, w: tileW, h: tileH})
			} else {
				cost := 2 + len(asset.svg.commands) + asset.svg.pathOps
				if err := e.chargeDrawOps(cost); err != nil {
					return nil, err
				}
				ops = append(ops, paintOp{kind: paintSVG, svg: asset.svg, clipToTile: true, x: tx, y: ty, w: tileW, h: tileH})
			}
		}
	}
	ops = append(ops, paintOp{kind: paintEndClip})
	return ops, nil
}

// --- Table layout with repeated thead ---

type tableCell struct {
	nodeID  int
	style   computedStyle
	col     int
	colspan int
	rowspan int
}

type tableRow struct {
	nodeID int
	style  computedStyle
	cells  []tableCell
}

func (e *layoutEngine) layoutTable(tableID int, tableStyle computedStyle, availX, availW float64) error {
	e.curY += tableStyle.margin.top
	e.recordAnchor(tableID)

	var colSpecs []cssLength
	var headRows, bodyRows, footRows []tableRow

	parseSpan := func(id int, attr string) int {
		v := 1
		if raw, ok := e.dom.attr(id, attr); ok {
			if n, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && n > 1 {
				v = n
			}
		}
		if v > maxTableSpan {
			v = maxTableSpan
		}
		return v
	}

	collectRow := func(trID int, parentStyle computedStyle, target *[]tableRow) error {
		trStyle, err := e.computeStyle(trID, parentStyle)
		if err != nil {
			return err
		}
		if trStyle.display == displayNone {
			return nil
		}
		var cells []tableCell
		for _, cid := range e.dom.nodes[trID].children {
			if e.dom.nodes[cid].kind != domElement {
				continue
			}
			ctag := e.dom.tagName(cid)
			if ctag != "td" && ctag != "th" {
				continue
			}
			cstyle, err := e.computeStyle(cid, trStyle)
			if err != nil {
				return err
			}
			if cstyle.display == displayNone {
				continue
			}
			cells = append(cells, tableCell{
				nodeID:  cid,
				style:   cstyle,
				colspan: parseSpan(cid, "colspan"),
				rowspan: parseSpan(cid, "rowspan"),
			})
		}
		if len(cells) > 0 {
			*target = append(*target, tableRow{nodeID: trID, style: trStyle, cells: cells})
		}
		return nil
	}

	for _, cid := range e.dom.nodes[tableID].children {
		if e.dom.nodes[cid].kind != domElement {
			continue
		}
		tag := e.dom.tagName(cid)
		cs, err := e.computeStyle(cid, tableStyle)
		if err != nil {
			return err
		}
		if cs.display == displayNone {
			continue
		}
		switch tag {
		case "colgroup":
			for _, colID := range e.dom.nodes[cid].children {
				if e.dom.tagName(colID) == "col" {
					colStyle, err := e.computeStyle(colID, cs)
					if err != nil {
						return err
					}
					span := parseSpan(colID, "span")
					for k := 0; k < span && len(colSpecs) < maxTableCols; k++ {
						colSpecs = append(colSpecs, colStyle.width)
					}
				}
			}
		case "col":
			span := parseSpan(cid, "span")
			for k := 0; k < span && len(colSpecs) < maxTableCols; k++ {
				colSpecs = append(colSpecs, cs.width)
			}
		case "thead":
			for _, trID := range e.dom.nodes[cid].children {
				if e.dom.tagName(trID) == "tr" {
					if err := collectRow(trID, cs, &headRows); err != nil {
						return err
					}
				}
			}
		case "tfoot":
			for _, trID := range e.dom.nodes[cid].children {
				if e.dom.tagName(trID) == "tr" {
					if err := collectRow(trID, cs, &footRows); err != nil {
						return err
					}
				}
			}
		case "tbody":
			for _, trID := range e.dom.nodes[cid].children {
				if e.dom.tagName(trID) == "tr" {
					if err := collectRow(trID, cs, &bodyRows); err != nil {
						return err
					}
				}
			}
		case "tr":
			if err := collectRow(cid, tableStyle, &bodyRows); err != nil {
				return err
			}
		}
	}

	// Assign column indices accounting for colspans and rowspans, checking limits.
	numCols := len(colSpecs)
	totalCells := 0
	assignCols := func(rows []tableRow) error {
		occupied := make(map[int]int) // col -> remaining rows occupied
		for rIdx := range rows {
			col := 0
			for cIdx := range rows[rIdx].cells {
				for occupied[col] > 0 {
					col++
				}
				span := rows[rIdx].cells[cIdx].colspan
				rspan := rows[rIdx].cells[cIdx].rowspan
				if col+span > maxTableCols {
					return newError(ErrLimitExceeded, "table column count exceeded limit")
				}
				totalCells += span * rspan
				if totalCells > maxTableCells {
					return newError(ErrLimitExceeded, "table cell count exceeded limit")
				}
				rows[rIdx].cells[cIdx].col = col
				if rspan > 1 {
					for k := 0; k < span; k++ {
						occupied[col+k] = rspan
					}
				}
				col += span
				if col > numCols {
					numCols = col
				}
			}
			for k, rem := range occupied {
				if rem <= 1 {
					delete(occupied, k)
				} else {
					occupied[k] = rem - 1
				}
			}
		}
		return nil
	}
	if err := assignCols(headRows); err != nil {
		return err
	}
	if err := assignCols(bodyRows); err != nil {
		return err
	}
	if err := assignCols(footRows); err != nil {
		return err
	}
	if numCols == 0 {
		return nil
	}

	// Determine table width and column widths.
	tableW := availW - tableStyle.margin.left - tableStyle.margin.right
	if tableStyle.width.kind == lengthPt && tableStyle.width.value > 0 {
		tableW = math.Min(tableW, tableStyle.width.value)
	} else if tableStyle.width.kind == lengthPercent && tableStyle.width.value > 0 {
		tableW = tableW * (tableStyle.width.value / 100.0)
	}
	if tableW < float64(numCols) {
		tableW = float64(numCols)
	}
	tableX := availX + tableStyle.margin.left

	colWidths := make([]float64, numCols)
	assignedW := 0.0
	unassigned := 0
	for i := 0; i < numCols; i++ {
		var spec cssLength
		if i < len(colSpecs) {
			spec = colSpecs[i]
		}
		// Check explicit single-col cell widths if col spec is auto.
		if spec.kind == lengthAuto {
			for _, group := range [][]tableRow{headRows, bodyRows, footRows} {
				for _, r := range group {
					for _, cell := range r.cells {
						if cell.col == i && cell.colspan == 1 && cell.style.width.kind != lengthAuto {
							spec = cell.style.width
							break
						}
					}
				}
			}
		}
		switch spec.kind {
		case lengthPt:
			colWidths[i] = math.Max(1.0, spec.value)
			assignedW += colWidths[i]
		case lengthPercent:
			colWidths[i] = math.Max(1.0, tableW*(spec.value/100.0))
			assignedW += colWidths[i]
		default:
			unassigned++
		}
	}
	if unassigned > 0 {
		rem := math.Max(float64(unassigned)*10.0, tableW-assignedW)
		perCol := rem / float64(unassigned)
		for i := range colWidths {
			if colWidths[i] == 0 {
				colWidths[i] = perCol
			}
		}
	}
	// Normalize if sum exceeds tableW.
	sumW := 0.0
	for _, cw := range colWidths {
		sumW += cw
	}
	if sumW > 0 && math.Abs(sumW-tableW) > 0.5 && unassigned == 0 && tableStyle.width.kind != lengthAuto {
		scale := tableW / sumW
		for i := range colWidths {
			colWidths[i] *= scale
		}
	}

	colX := make([]float64, numCols)
	accX := tableX
	for i := 0; i < numCols; i++ {
		colX[i] = accX
		accX += colWidths[i]
	}

	measureRowHeight := func(row tableRow) (float64, error) {
		maxH := 0.0
		for _, cell := range row.cells {
			cw := 0.0
			for k := 0; k < cell.colspan && cell.col+k < numCols; k++ {
				cw += colWidths[cell.col+k]
			}
			innerW := math.Max(1.0, cw-cell.style.padding.left-cell.style.padding.right-cell.style.borderLeft.width-cell.style.borderRight.width)
			h, err := e.estimateBlockHeight(cell.nodeID, cell.style, innerW)
			if err != nil {
				return 0, err
			}
			if h > maxH {
				maxH = h
			}
		}
		if maxH < 10.0 {
			maxH = 10.0
		}
		return maxH, nil
	}

	paintRow := func(row tableRow, rowH float64) error {
		rowStartPage := e.curPage
		rowStartY := e.curY
		maxEndPage := rowStartPage
		maxEndY := rowStartY + rowH

		for _, cell := range row.cells {
			cx := colX[cell.col]
			cw := 0.0
			for k := 0; k < cell.colspan && cell.col+k < numCols; k++ {
				cw += colWidths[cell.col+k]
			}
			e.curPage = rowStartPage
			e.curY = rowStartY

			// Paint cell background & borders behind cell content (only reserve a group when needed).
			cellNeedsDec := cell.style.backgroundColor.isVisible() ||
				(cell.style.background != nil && cell.style.background.image != nil) ||
				(cell.style.borderTop.visible && cell.style.borderTop.width > 0) ||
				(cell.style.borderRight.visible && cell.style.borderRight.width > 0) ||
				(cell.style.borderBottom.visible && cell.style.borderBottom.width > 0) ||
				(cell.style.borderLeft.visible && cell.style.borderLeft.width > 0)
			decIdx := -1
			if cellNeedsDec {
				decIdx = e.reserveGroup()
			}
			e.curY = rowStartY + cell.style.borderTop.width + cell.style.padding.top
			innerX := cx + cell.style.borderLeft.width + cell.style.padding.left
			innerW := math.Max(1.0, cw-cell.style.borderLeft.width-cell.style.borderRight.width-cell.style.padding.left-cell.style.padding.right)

			if err := e.layoutChildren(cell.nodeID, cell.style, innerX, innerW, nil); err != nil {
				return err
			}

			cellEndY := e.curY + cell.style.padding.bottom + cell.style.borderBottom.width
			if e.curPage > maxEndPage || (e.curPage == maxEndPage && cellEndY > maxEndY) {
				maxEndPage = e.curPage
				maxEndY = cellEndY
			}
			if decIdx >= 0 {
				actualH := rowH
				if e.curPage == rowStartPage && cellEndY-rowStartY > actualH {
					actualH = cellEndY - rowStartY
				}
				var decOps []paintOp
				if cell.style.backgroundColor.isVisible() {
					if err := e.chargeDrawOps(1); err != nil {
						return err
					}
					decOps = append(decOps, paintOp{kind: paintRect, x: cx, y: rowStartY, w: cw, h: actualH, color: cell.style.backgroundColor})
				}
				if cell.style.background != nil && cell.style.background.image != nil {
					bgOps, err := e.buildBackgroundImageOps(cell.style.background, cx, rowStartY, cw, actualH)
					if err != nil {
						return err
					}
					decOps = append(decOps, bgOps...)
				}
				bOps, err := e.buildBorderOps(cx, rowStartY, cw, actualH, cell.style)
				if err != nil {
					return err
				}
				decOps = append(decOps, bOps...)
				if len(decOps) > 0 {
					e.pages[rowStartPage].ops[decIdx].group = decOps
					e.pageHasContent = true
				}
			}
		}

		e.curPage = maxEndPage
		e.curY = maxEndY
		return nil
	}

	// Measure total thead height once.
	headHeights := make([]float64, len(headRows))
	totalHeadH := 0.0
	for i, hr := range headRows {
		h, err := measureRowHeight(hr)
		if err != nil {
			return err
		}
		headHeights[i] = h
		totalHeadH += h
	}

	paintHead := func() error {
		for i, hr := range headRows {
			if err := paintRow(hr, headHeights[i]); err != nil {
				return err
			}
		}
		return nil
	}

	// Paint initial thead.
	if len(headRows) > 0 {
		if e.pageHasContent && e.curY+totalHeadH > e.pageContentBottom()+0.5 && totalHeadH <= e.pageContentHeight() {
			if err := e.advancePage(); err != nil {
				return err
			}
		}
		if err := paintHead(); err != nil {
			return err
		}
	}

	// Paint body rows, repeating thead on new pages when there is room for header + row.
	for _, br := range bodyRows {
		rh, err := measureRowHeight(br)
		if err != nil {
			return err
		}
		if e.pageHasContent && e.curY+rh > e.pageContentBottom()+0.5 {
			if err := e.advancePage(); err != nil {
				return err
			}
			if len(headRows) > 0 && totalHeadH+rh <= e.pageContentHeight()+0.5 {
				if err := paintHead(); err != nil {
					return err
				}
			}
		}
		if err := paintRow(br, rh); err != nil {
			return err
		}
	}

	// Paint tfoot rows.
	for _, fr := range footRows {
		rh, err := measureRowHeight(fr)
		if err != nil {
			return err
		}
		if e.pageHasContent && e.curY+rh > e.pageContentBottom()+0.5 {
			if err := e.advancePage(); err != nil {
				return err
			}
		}
		if err := paintRow(fr, rh); err != nil {
			return err
		}
	}

	e.curY += tableStyle.margin.bottom
	return nil
}

// --- @page margin boxes ---

func (e *layoutEngine) renderMarginBoxes() error {
	totalPages := len(e.pages)
	for pIdx := 0; pIdx < totalPages; pIdx++ {
		st := e.pages[pIdx].style
		if len(st.marginBoxes) == 0 {
			continue
		}
		pageW := st.mediaBox.Width()
		pageH := st.mediaBox.Height()
		for _, mb := range st.marginBoxes {
			var sb strings.Builder
			for _, tok := range mb.content {
				switch tok.kind {
				case marginTokenLiteral:
					sb.WriteString(tok.literal)
				case marginTokenPage:
					sb.WriteString(strconv.Itoa(pIdx + 1))
				case marginTokenPages:
					sb.WriteString(strconv.Itoa(totalPages))
				}
			}
			text := sb.String()
			if text == "" {
				continue
			}
			var fams []string
			if mb.fontFamily != "" {
				fams = []string{mb.fontFamily}
			}
			font := e.fonts.resolve(fams, false, false, e.options.DefaultFont)
			tw := e.fonts.measureText(font, mb.fontSize, text, e.diagnostics)
			asc := e.fonts.ascenderRatio(font) * mb.fontSize

			var tx, baselineY float64
			switch mb.position {
			case marginTopLeft, marginBottomLeft:
				tx = st.margin.left
			case marginTopCenter, marginBottomCenter:
				tx = (pageW - tw) / 2.0
			case marginTopRight, marginBottomRight:
				tx = pageW - st.margin.right - tw
			}
			switch mb.position {
			case marginTopLeft, marginTopCenter, marginTopRight:
				baselineY = st.margin.top/2.0 + asc/2.0
			case marginBottomLeft, marginBottomCenter, marginBottomRight:
				baselineY = pageH - st.margin.bottom/2.0 + asc/2.0
			}

			if err := e.chargeDrawOps(1); err != nil {
				return err
			}
			if len(text) > e.options.Limits.MaxOutputBytes-e.drawTextBytes {
				return newError(ErrLimitExceeded, "laid-out text bytes exceeded output limit")
			}
			e.drawTextBytes += len(text)
			e.pages[pIdx].ops = append(e.pages[pIdx].ops, paintOp{
				kind:      paintText,
				x:         tx,
				baselineY: baselineY,
				font:      font,
				fontSize:  mb.fontSize,
				color:     mb.color,
				text:      text,
				w:         tw,
			})
		}
	}
	return nil
}

func formatListMarker(style listStyleType, index int) string {
	switch style {
	case listDisc:
		return "\u2022"
	case listCircle:
		return "o"
	case listSquare:
		return "-"
	case listDecimal:
		return fmt.Sprintf("%d.", index)
	case listLowerAlpha:
		return toAlpha(index, false) + "."
	case listUpperAlpha:
		return toAlpha(index, true) + "."
	case listLowerRoman:
		return strings.ToLower(toRoman(index)) + "."
	case listUpperRoman:
		return toRoman(index) + "."
	default:
		return ""
	}
}

func toAlpha(n int, upper bool) string {
	if n <= 0 {
		return strconv.Itoa(n)
	}
	var digits []byte
	base := byte('a')
	if upper {
		base = 'A'
	}
	for n > 0 {
		n--
		digits = append(digits, base+byte(n%26))
		n /= 26
	}
	slices.Reverse(digits)
	return string(digits)
}

func toRoman(n int) string {
	if n <= 0 || n > 3999 {
		return strconv.Itoa(n)
	}
	vals := []int{1000, 900, 500, 400, 100, 90, 50, 40, 10, 9, 5, 4, 1}
	syms := []string{"M", "CM", "D", "CD", "C", "XC", "L", "XL", "X", "IX", "V", "IV", "I"}
	var b strings.Builder
	for i, v := range vals {
		for n >= v {
			b.WriteString(syms[i])
			n -= v
		}
	}
	return b.String()
}

func collapseWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
