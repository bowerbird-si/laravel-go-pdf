package pdf

import (
	"math"
	"slices"
	"strconv"
	"strings"
)

type cssColor struct {
	r, g, b, a uint8
}

var (
	colorBlack       = cssColor{0, 0, 0, 255}
	colorTransparent = cssColor{0, 0, 0, 0}
)

func (c cssColor) rgbF64() (float64, float64, float64) {
	return float64(c.r) / 255.0, float64(c.g) / 255.0, float64(c.b) / 255.0
}

func (c cssColor) isVisible() bool {
	return c.a > 0
}

type edges struct {
	top, right, bottom, left float64
}

type borderEdge struct {
	width   float64
	color   cssColor
	visible bool
}

type cssDisplay int

const (
	displayInline cssDisplay = iota
	displayBlock
	displayInlineBlock
	displayListItem
	displayTable
	displayTableHeaderGroup
	displayTableRowGroup
	displayTableFooterGroup
	displayTableRow
	displayTableCell
	displayTableColumn
	displayTableColumnGroup
	displayNone
)

type textAlign int

const (
	alignLeft textAlign = iota
	alignCenter
	alignRight
	alignJustify
)

type whiteSpace int

const (
	wsNormal whiteSpace = iota
	wsPre
	wsPreWrap
	wsNoWrap
)

type pageBreak int

const (
	breakAuto pageBreak = iota
	breakAlways
	breakAvoid
)

type lengthKind int

const (
	lengthAuto lengthKind = iota
	lengthPt
	lengthPercent
)

type cssLength struct {
	kind  lengthKind
	value float64
}

type bgRepeat int

const (
	bgRepeatBoth bgRepeat = iota
	bgRepeatX
	bgRepeatY
	bgRepeatNeither
)

type bgSizeKind int

const (
	bgSizeExplicit bgSizeKind = iota
	bgSizeCover
	bgSizeContain
)

type bgSize struct {
	kind bgSizeKind
	w, h cssLength
}

type bgImage struct {
	src  string
	base *BaseContext
}

type cssBackground struct {
	image  *bgImage
	repeat bgRepeat
	posX   cssLength
	posY   cssLength
	size   bgSize
}

func defaultBackground() *cssBackground {
	return &cssBackground{
		repeat: bgRepeatBoth,
		posX:   cssLength{kind: lengthPercent, value: 0},
		posY:   cssLength{kind: lengthPercent, value: 0},
		size:   bgSize{kind: bgSizeExplicit},
	}
}

func cloneBackground(b *cssBackground) *cssBackground {
	if b == nil {
		return defaultBackground()
	}
	cp := *b
	if b.image != nil {
		img := *b.image
		cp.image = &img
	}
	return &cp
}

type listStyleType int

const (
	listDisc listStyleType = iota
	listCircle
	listSquare
	listDecimal
	listLowerAlpha
	listUpperAlpha
	listLowerRoman
	listUpperRoman
	listNone
)

type computedStyle struct {
	boxSizing       string
	display         cssDisplay
	margin          edges
	padding         edges
	borderTop       borderEdge
	borderRight     borderEdge
	borderBottom    borderEdge
	borderLeft      borderEdge
	borderCollapse  bool
	width           cssLength
	height          cssLength
	color           cssColor
	backgroundColor cssColor
	background      *cssBackground
	fontFamilies    []string
	fontSize        float64
	fontBold        bool
	fontItalic      bool
	hasLineHeight   bool
	lineHeight      float64
	textAlign       textAlign
	underline       bool
	lineThrough     bool
	whiteSpace      whiteSpace
	listStyleType   listStyleType
	pageBreakBefore pageBreak
	pageBreakAfter  pageBreak
	pageBreakInside pageBreak
}

func rootDefaultStyle(defaultFont string) computedStyle {
	if defaultFont == "" {
		defaultFont = "serif"
	}
	return computedStyle{
		display:         displayBlock,
		color:           colorBlack,
		backgroundColor: colorTransparent,
		background:      defaultBackground(),
		fontFamilies:    []string{defaultFont},
		fontSize:        12.0,
		textAlign:       alignLeft,
		whiteSpace:      wsNormal,
		listStyleType:   listDisc,
	}
}

func inheritStyle(parent computedStyle) computedStyle {
	return computedStyle{
		display:         displayInline,
		borderCollapse:  parent.borderCollapse,
		color:           parent.color,
		backgroundColor: colorTransparent,
		background:      defaultBackground(),
		fontFamilies:    slices.Clone(parent.fontFamilies),
		fontSize:        parent.fontSize,
		fontBold:        parent.fontBold,
		fontItalic:      parent.fontItalic,
		hasLineHeight:   parent.hasLineHeight,
		lineHeight:      parent.lineHeight,
		textAlign:       parent.textAlign,
		underline:       parent.underline,
		lineThrough:     parent.lineThrough,
		whiteSpace:      parent.whiteSpace,
		listStyleType:   parent.listStyleType,
	}
}

func (s computedStyle) effectiveLineHeight(fontHeightRatio float64) float64 {
	if s.hasLineHeight {
		return s.lineHeight
	}
	r := fontHeightRatio
	if r < 1.0 {
		r = 1.0
	}
	return s.fontSize * r
}

type marginTokenKind int

const (
	marginTokenLiteral marginTokenKind = iota
	marginTokenPage
	marginTokenPages
)

type marginContentToken struct {
	kind    marginTokenKind
	literal string
}

type marginBoxPosition int

const (
	marginTopLeft marginBoxPosition = iota
	marginTopCenter
	marginTopRight
	marginBottomLeft
	marginBottomCenter
	marginBottomRight
)

type marginBoxRule struct {
	position   marginBoxPosition
	content    []marginContentToken
	fontSize   float64
	fontFamily string
	color      cssColor
}

type pagePseudo int

const (
	pagePseudoAll pagePseudo = iota
	pagePseudoFirst
	pagePseudoLeft
	pagePseudoRight
)

type pageRule struct {
	pseudo       pagePseudo
	hasSize      bool
	size         PaperRect
	hasTop       bool
	marginTop    float64
	hasRight     bool
	marginRight  float64
	hasBottom    bool
	marginBottom float64
	hasLeft      bool
	marginLeft   float64
	marginBoxes  []marginBoxRule
}

type effectivePageStyle struct {
	mediaBox    PaperRect
	margin      edges
	marginBoxes []marginBoxRule
}

type fontFaceRule struct {
	family string
	srcURL string
	base   BaseContext
	bold   bool
	italic bool
}

type cssDeclaration struct {
	property     string
	value        string
	important    bool
	bgImage      *bgDeclImage
	bgShort      []bgToken
	fontFamilies []string
}

type bgDeclImage struct {
	isNone bool
	url    string
}

type bgTokenKind int

const (
	bgTokImage bgTokenKind = iota
	bgTokRepeat
	bgTokColor
	bgTokGeometry
	bgTokSlash
)

type bgToken struct {
	kind     bgTokenKind
	img      bgDeclImage
	repeat   bgRepeat
	color    cssColor
	geometry string
}

type simpleSelector struct {
	tag     string
	id      string
	classes []string
	attrs   []string
}

type specificity [3]uint16

func (a specificity) greater(b specificity) bool {
	if a[0] != b[0] {
		return a[0] > b[0]
	}
	if a[1] != b[1] {
		return a[1] > b[1]
	}
	return a[2] > b[2]
}

func (s *simpleSelector) spec() specificity {
	var a, b, c uint16
	if s.id != "" {
		a = 1
	}
	n := len(s.classes) + len(s.attrs)
	if n > 0xFFFF {
		n = 0xFFFF
	}
	b = uint16(n)
	if s.tag != "" && s.tag != "*" {
		c = 1
	}
	return specificity{a, b, c}
}

func (s *simpleSelector) matches(dom *domTree, nodeID int, work *selectorWork) (bool, error) {
	node := &dom.nodes[nodeID]
	if node.kind != domElement {
		return false, nil
	}
	if s.tag != "" && s.tag != "*" && !strings.EqualFold(node.tag, s.tag) {
		return false, nil
	}
	if s.id != "" {
		if err := work.charge(len(node.attrs)); err != nil {
			return false, err
		}
		idVal, ok := dom.attr(nodeID, "id")
		if !ok {
			return false, nil
		}
		if err := work.charge(1 + len(idVal)/16); err != nil {
			return false, err
		}
		if strings.TrimSpace(idVal) != s.id {
			return false, nil
		}
	}
	if len(s.classes) > 0 {
		if err := work.charge(len(node.attrs)); err != nil {
			return false, err
		}
		classAttr, _ := dom.attr(nodeID, "class")
		if err := work.charge(len(s.classes) * (1 + len(classAttr)/16)); err != nil {
			return false, err
		}
		fields := strings.Fields(classAttr)
		for _, req := range s.classes {
			found := false
			for _, f := range fields {
				if f == req {
					found = true
					break
				}
			}
			if !found {
				return false, nil
			}
		}
	}
	if len(s.attrs) > 0 {
		if err := work.charge(len(s.attrs) * (1 + len(node.attrs))); err != nil {
			return false, err
		}
		for _, req := range s.attrs {
			if _, ok := dom.attr(nodeID, req); !ok {
				return false, nil
			}
		}
	}
	return true, nil
}

type combinator int

const (
	combDescendant combinator = iota
	combChild
)

type complexSelector struct {
	// Stored right-to-left: parts[0] is subject; combinators[i] is between parts[i+1] and parts[i].
	parts       []simpleSelector
	combinators []combinator
}

func (c *complexSelector) spec() specificity {
	var total specificity
	for i := range c.parts {
		s := c.parts[i].spec()
		for k := 0; k < 3; k++ {
			sum := uint32(total[k]) + uint32(s[k])
			if sum > 0xFFFF {
				sum = 0xFFFF
			}
			total[k] = uint16(sum)
		}
	}
	return total
}

func (c *complexSelector) matches(dom *domTree, nodeID int, work *selectorWork) (bool, error) {
	if err := work.charge(1); err != nil {
		return false, err
	}
	if len(c.parts) == 0 {
		return false, nil
	}
	ok, err := c.parts[0].matches(dom, nodeID, work)
	if err != nil || !ok {
		return false, err
	}
	if len(c.parts) == 1 {
		return true, nil
	}

	chain := []int{nodeID}
	for {
		parent := dom.nodes[chain[len(chain)-1]].parent
		if parent < 0 {
			break
		}
		if err := work.charge(1); err != nil {
			return false, err
		}
		chain = append(chain, parent)
	}
	if len(c.parts) > len(chain) {
		return false, nil
	}

	prev := make([]bool, len(chain))
	curr := make([]bool, len(chain))
	prev[0] = true
	for i := 1; i < len(c.parts); i++ {
		if err := work.charge(len(chain) - 1); err != nil {
			return false, err
		}
		reachable := false
		anyMatch := false
		for j := 1; j < len(chain); j++ {
			reachable = prev[j-1] || (reachable && c.combinators[i-1] == combDescendant)
			if reachable {
				m, err := c.parts[i].matches(dom, chain[j], work)
				if err != nil {
					return false, err
				}
				curr[j] = m
				if m {
					anyMatch = true
				}
			} else {
				curr[j] = false
			}
		}
		if !anyMatch {
			return false, nil
		}
		prev, curr = curr, prev
		curr[0] = false
	}
	return true, nil
}

type inlineURLKey struct {
	nodeID int
	decl   int
	tok    int
}

type selectorWork struct {
	remaining  int
	inlineURLs map[inlineURLKey]string
}

func newSelectorWork() *selectorWork {
	return &selectorWork{
		remaining:  10_000_000,
		inlineURLs: make(map[inlineURLKey]string),
	}
}

func (w *selectorWork) charge(n int) error {
	if n > w.remaining {
		return newError(ErrLimitExceeded, "CSS selector matching work exceeded limit")
	}
	w.remaining -= n
	return nil
}

type styleRule struct {
	selectors    []complexSelector
	declarations []cssDeclaration
	order        int
	base         *BaseContext
}

type stylesheet struct {
	rules         []styleRule
	pageRules     []pageRule
	fontFaces     []fontFaceRule
	ruleCount     int
	selectorCount int
	declCount     int
	sourceBytes   int
}

const maxCSSSelectorParts = 64

func (s *stylesheet) parseInto(css string, options *EngineOptions, base BaseContext, loadImport func(*stylesheet, string) error) error {
	if len(css) > options.Limits.MaxCSSBytes-s.sourceBytes {
		return newError(ErrLimitExceeded, "aggregate CSS bytes exceeded limit")
	}
	s.sourceBytes += len(css)
	cleaned := stripCSSComments(css)
	baseCopy := base
	return s.parseBlock(cleaned, options, &baseCopy, 0, loadImport)
}

func (s *stylesheet) chargeRule(maxRules int) error {
	if s.ruleCount >= maxRules {
		return newError(ErrLimitExceeded, "CSS rule count exceeded limit")
	}
	s.ruleCount++
	return nil
}

func (s *stylesheet) maxSelectors(maxRules int) int {
	if maxRules <= 0 {
		return 0
	}
	lim := maxRules * 4
	if lim < 64 {
		lim = 64
	}
	return lim
}

func (s *stylesheet) maxDeclarations(maxRules int) int {
	if maxRules <= 0 {
		return 0
	}
	lim := maxRules * 16
	if lim < 256 {
		lim = 256
	}
	return lim
}

func (s *stylesheet) parseBlock(input string, options *EngineOptions, base *BaseContext, depth int, loadImport func(*stylesheet, string) error) error {
	maxDepth := options.Limits.MaxCSSDepth
	if maxDepth > 64 {
		maxDepth = 64
	}
	maxRules := options.Limits.MaxCSSRules
	dpi := options.DPI

	i := 0
	for i < len(input) {
		skipCSSWS(input, &i)
		if i >= len(input) {
			break
		}
		if err := s.chargeRule(maxRules); err != nil {
			return err
		}
		if input[i] == '@' {
			start := i
			for i < len(input) && input[i] != '{' && input[i] != ';' {
				if input[i] == '"' || input[i] == '\'' {
					skipCSSQuoted(input, &i)
					continue
				}
				i++
			}
			prelude := strings.TrimSpace(input[start:i])
			if i < len(input) && input[i] == ';' {
				i++
				if depth == 0 {
					if importURL, media, ok := parseImportPrelude(prelude); ok {
						if media == "" || mediaMatches(media, options.DefaultMediaType) {
							if err := loadImport(s, importURL); err != nil {
								return err
							}
						}
					}
				}
				continue
			}
			if i < len(input) && input[i] == '{' {
				body, err := extractBracedBlock(input, &i, maxDepth-depth)
				if err != nil {
					return err
				}
				lower := strings.ToLower(prelude)
				switch {
				case strings.HasPrefix(lower, "@media"):
					query := strings.TrimSpace(prelude[6:])
					if mediaMatches(query, options.DefaultMediaType) {
						if err := s.parseBlock(body, options, base, depth+1, loadImport); err != nil {
							return err
						}
					}
				case strings.HasPrefix(lower, "@page"):
					pseudo := parsePagePseudo(strings.TrimSpace(prelude[5:]))
					declLeft := s.maxDeclarations(maxRules) - s.declCount
					pr, err := parsePageRule(pseudo, body, dpi, func() error { return s.chargeRule(maxRules) }, &declLeft)
					if err != nil {
						return err
					}
					s.declCount = s.maxDeclarations(maxRules) - declLeft
					s.pageRules = append(s.pageRules, pr)
				case strings.HasPrefix(lower, "@font-face"):
					declLeft := s.maxDeclarations(maxRules) - s.declCount
					ff, ok, err := parseFontFace(body, *base, &declLeft)
					if err != nil {
						return err
					}
					s.declCount = s.maxDeclarations(maxRules) - declLeft
					if ok {
						s.fontFaces = append(s.fontFaces, ff)
					}
				}
			}
		} else {
			selStart := i
			for i < len(input) && input[i] != '{' {
				if input[i] == '"' || input[i] == '\'' {
					skipCSSQuoted(input, &i)
					continue
				}
				i++
			}
			if i >= len(input) {
				break
			}
			selectorText := strings.TrimSpace(input[selStart:i])
			body, err := extractBracedBlock(input, &i, maxDepth-depth)
			if err != nil {
				return err
			}
			selLeft := s.maxSelectors(maxRules) - s.selectorCount
			sels, err := parseSelectorListBounded(selectorText, &selLeft)
			if err != nil {
				return err
			}
			s.selectorCount = s.maxSelectors(maxRules) - selLeft

			declLeft := s.maxDeclarations(maxRules) - s.declCount
			decls, err := parseDeclarationsBounded(body, &declLeft, nil)
			if err != nil {
				return err
			}
			s.declCount = s.maxDeclarations(maxRules) - declLeft
			if len(sels) > 0 && len(decls) > 0 {
				s.rules = append(s.rules, styleRule{
					selectors:    sels,
					declarations: decls,
					order:        len(s.rules),
					base:         base,
				})
			}
		}
	}
	return nil
}

func (s *stylesheet) effectivePageStyle(apiRect PaperRect, pageIndex int) effectivePageStyle {
	mb := apiRect
	margin := edges{top: 36, right: 36, bottom: 36, left: 36}
	var mboxes []marginBoxRule

	for _, r := range s.pageRules {
		applies := false
		switch r.pseudo {
		case pagePseudoAll:
			applies = true
		case pagePseudoFirst:
			applies = pageIndex == 0
		case pagePseudoRight:
			applies = pageIndex%2 == 0
		case pagePseudoLeft:
			applies = pageIndex%2 == 1
		}
		if !applies {
			continue
		}
		if r.hasSize {
			mb = r.size
		}
		if r.hasTop {
			margin.top = r.marginTop
		}
		if r.hasRight {
			margin.right = r.marginRight
		}
		if r.hasBottom {
			margin.bottom = r.marginBottom
		}
		if r.hasLeft {
			margin.left = r.marginLeft
		}
		for _, box := range r.marginBoxes {
			filtered := mboxes[:0]
			for _, ex := range mboxes {
				if ex.position != box.position {
					filtered = append(filtered, ex)
				}
			}
			mboxes = append(filtered, box)
		}
	}
	return effectivePageStyle{
		mediaBox:    mb,
		margin:      margin,
		marginBoxes: mboxes,
	}
}

type matchedDecl struct {
	important bool
	origin    uint8
	spec      specificity
	order     int
	decl      cssDeclaration
	base      *BaseContext
}

func (s *stylesheet) computeStyle(dom *domTree, nodeID int, parent computedStyle, dpi, rootFontSize float64, work *selectorWork) (computedStyle, error) {
	style := inheritStyle(parent)
	if tag := dom.tagName(nodeID); tag != "" {
		applyUADefaults(tag, &style)
		applyPresentationalAttrs(dom, nodeID, &style, dpi)
	}

	var matched []matchedDecl
	for i := range s.rules {
		rule := &s.rules[i]
		hasSpec := false
		var bestSpec specificity
		for j := range rule.selectors {
			ok, err := rule.selectors[j].matches(dom, nodeID, work)
			if err != nil {
				return computedStyle{}, err
			}
			if ok {
				sp := rule.selectors[j].spec()
				if !hasSpec || sp.greater(bestSpec) {
					bestSpec = sp
					hasSpec = true
				}
			}
		}
		if hasSpec {
			if err := work.charge(len(rule.declarations) + 1); err != nil {
				return computedStyle{}, err
			}
			for _, decl := range rule.declarations {
				matched = append(matched, matchedDecl{
					important: decl.important,
					origin:    0,
					spec:      bestSpec,
					order:     rule.order,
					decl:      decl,
					base:      rule.base,
				})
			}
		}
	}

	if rawStyle, ok := dom.attr(nodeID, "style"); ok {
		cleaned := stripCSSComments(rawStyle)
		const maxInlineStyleDecls = 256
		inlineBudget := maxInlineStyleDecls
		if work.remaining < inlineBudget {
			inlineBudget = work.remaining
		}
		startBudget := inlineBudget
		decls, err := parseDeclarationsBounded(cleaned, &inlineBudget, func(declIdx, tokIdx int, raw string) (bgDeclImage, bool) {
			key := inlineURLKey{nodeID: nodeID, decl: declIdx, tok: tokIdx}
			if cached, found := work.inlineURLs[key]; found {
				if cached == "" {
					return bgDeclImage{isNone: true}, true
				}
				return bgDeclImage{url: cached}, true
			}
			img, ok := parseBackgroundImageValue(raw)
			if !ok {
				return bgDeclImage{}, false
			}
			if img.isNone {
				work.inlineURLs[key] = ""
			} else {
				work.inlineURLs[key] = img.url
			}
			return img, true
		})
		if err != nil {
			return computedStyle{}, err
		}
		used := startBudget - inlineBudget
		if err := work.charge(used + len(decls)); err != nil {
			return computedStyle{}, err
		}
		for idx, decl := range decls {
			matched = append(matched, matchedDecl{
				important: decl.important,
				origin:    1,
				spec:      specificity{0xFFFF, 0, 0},
				order:     idx,
				decl:      decl,
				base:      nil,
			})
		}
	}

	if len(matched) > 1 {
		if err := work.charge(len(matched)); err != nil {
			return computedStyle{}, err
		}
	}

	slices.SortStableFunc(matched, func(a, b matchedDecl) int {
		if a.important != b.important {
			if !a.important {
				return -1
			}
			return 1
		}
		if a.origin != b.origin {
			if a.origin < b.origin {
				return -1
			}
			return 1
		}
		for k := 0; k < 3; k++ {
			if a.spec[k] != b.spec[k] {
				if a.spec[k] < b.spec[k] {
					return -1
				}
				return 1
			}
		}
		if a.order < b.order {
			return -1
		}
		if a.order > b.order {
			return 1
		}
		return 0
	})

	// Apply font-size and font shorthand first so em units in other properties use the resolved font-size.
	for i := range matched {
		d := &matched[i].decl
		if d.property == "font-size" {
			applyDeclaration(d, &style, parent.fontSize, rootFontSize, dpi, matched[i].base)
		} else if d.property == "font" {
			applyFontShorthand(d.value, &style, parent.fontSize, rootFontSize, dpi)
		}
	}
	curEm := style.fontSize
	for i := range matched {
		d := &matched[i].decl
		if d.property != "font-size" && d.property != "font" {
			applyDeclaration(d, &style, curEm, rootFontSize, dpi, matched[i].base)
		}
	}

	return style, nil
}

func applyUADefaults(tag string, style *computedStyle) {
	switch tag {
	case "html":
		style.display = displayBlock
	case "body":
		style.display = displayBlock
		style.margin = edges{top: 6, right: 6, bottom: 6, left: 6}
	case "div", "section", "article", "header", "footer", "main", "nav", "aside", "figure", "figcaption", "address":
		style.display = displayBlock
	case "p":
		style.display = displayBlock
		style.margin.top = 6
		style.margin.bottom = 6
	case "h1":
		style.display = displayBlock
		style.fontSize = 24
		style.fontBold = true
		style.margin.top = 12
		style.margin.bottom = 8
	case "h2":
		style.display = displayBlock
		style.fontSize = 18
		style.fontBold = true
		style.margin.top = 10
		style.margin.bottom = 6
	case "h3":
		style.display = displayBlock
		style.fontSize = 14
		style.fontBold = true
		style.margin.top = 8
		style.margin.bottom = 5
	case "h4":
		style.display = displayBlock
		style.fontSize = 12
		style.fontBold = true
		style.margin.top = 6
		style.margin.bottom = 4
	case "h5":
		style.display = displayBlock
		style.fontSize = 10
		style.fontBold = true
		style.margin.top = 5
		style.margin.bottom = 4
	case "h6":
		style.display = displayBlock
		style.fontSize = 9
		style.fontBold = true
		style.margin.top = 4
		style.margin.bottom = 4
	case "strong", "b":
		style.fontBold = true
	case "em", "i", "cite", "var":
		style.fontItalic = true
	case "u", "ins":
		style.underline = true
	case "s", "strike", "del":
		style.lineThrough = true
	case "small":
		style.fontSize = math.Max(style.fontSize*0.85, 6.0)
	case "code", "tt", "kbd", "samp":
		style.fontFamilies = []string{"monospace"}
	case "pre":
		style.display = displayBlock
		style.fontFamilies = []string{"monospace"}
		style.whiteSpace = wsPre
		style.margin.top = 6
		style.margin.bottom = 6
	case "blockquote":
		style.display = displayBlock
		style.margin = edges{top: 8, right: 24, bottom: 8, left: 24}
	case "hr":
		style.display = displayBlock
		style.margin.top = 6
		style.margin.bottom = 6
		style.borderTop = borderEdge{width: 0.75, color: cssColor{128, 128, 128, 255}, visible: true}
	case "ul":
		style.display = displayBlock
		style.margin.top = 4
		style.margin.bottom = 4
		style.padding.left = 20
		style.listStyleType = listDisc
	case "ol":
		style.display = displayBlock
		style.margin.top = 4
		style.margin.bottom = 4
		style.padding.left = 20
		style.listStyleType = listDecimal
	case "li":
		style.display = displayListItem
		style.margin.bottom = 2
	case "table":
		style.display = displayTable
		style.margin.top = 6
		style.margin.bottom = 6
	case "thead":
		style.display = displayTableHeaderGroup
	case "tbody":
		style.display = displayTableRowGroup
	case "tfoot":
		style.display = displayTableFooterGroup
	case "tr":
		style.display = displayTableRow
	case "td":
		style.display = displayTableCell
		style.padding = edges{top: 3, right: 4, bottom: 3, left: 4}
	case "th":
		style.display = displayTableCell
		style.fontBold = true
		style.padding = edges{top: 3, right: 4, bottom: 3, left: 4}
	case "col":
		style.display = displayTableColumn
	case "colgroup":
		style.display = displayTableColumnGroup
	case "a":
		style.color = cssColor{0, 0, 238, 255}
		style.underline = true
	case "head", "title", "meta", "link", "style", "script", "noscript", "template":
		style.display = displayNone
	}
}

func applyPresentationalAttrs(dom *domTree, nodeID int, style *computedStyle, dpi float64) {
	if w, ok := dom.attr(nodeID, "width"); ok {
		if l, ok := parseCSSLength(w, style.fontSize, 12.0, dpi, true); ok {
			style.width = l
		}
	}
	if h, ok := dom.attr(nodeID, "height"); ok {
		if l, ok := parseCSSLength(h, style.fontSize, 12.0, dpi, true); ok {
			style.height = l
		}
	}
	if align, ok := dom.attr(nodeID, "align"); ok {
		switch strings.ToLower(strings.TrimSpace(align)) {
		case "left":
			style.textAlign = alignLeft
		case "center":
			style.textAlign = alignCenter
		case "right":
			style.textAlign = alignRight
		case "justify":
			style.textAlign = alignJustify
		}
	}
	if bg, ok := dom.attr(nodeID, "bgcolor"); ok {
		if c, ok := parseCSSColor(bg); ok {
			style.backgroundColor = c
		}
	}
	if b, ok := dom.attr(nodeID, "border"); ok {
		if v, err := strconv.ParseFloat(strings.TrimSpace(b), 64); err == nil && v > 0 {
			pt := v * 72.0 / math.Max(dpi, 1.0)
			edge := borderEdge{width: pt, color: cssColor{128, 128, 128, 255}, visible: true}
			style.borderTop = edge
			style.borderRight = edge
			style.borderBottom = edge
			style.borderLeft = edge
		}
	}
}

func applyDeclaration(decl *cssDeclaration, style *computedStyle, em, rootEm, dpi float64, base *BaseContext) {
	val := strings.TrimSpace(decl.value)
	switch decl.property {
	case "display":
		switch strings.ToLower(val) {
		case "none":
			style.display = displayNone
		case "block":
			style.display = displayBlock
		case "inline":
			style.display = displayInline
		case "inline-block":
			style.display = displayInlineBlock
		case "list-item":
			style.display = displayListItem
		case "table":
			style.display = displayTable
		case "table-header-group":
			style.display = displayTableHeaderGroup
		case "table-row-group":
			style.display = displayTableRowGroup
		case "table-footer-group":
			style.display = displayTableFooterGroup
		case "table-row":
			style.display = displayTableRow
		case "table-cell":
			style.display = displayTableCell
		case "table-column":
			style.display = displayTableColumn
		case "table-column-group":
			style.display = displayTableColumnGroup
		}
	case "color":
		if c, ok := parseCSSColor(val); ok {
			style.color = c
		}
	case "background-color":
		if c, ok := parseCSSColor(val); ok {
			style.backgroundColor = c
		}
	case "background-image":
		if decl.bgImage != nil {
			bg := cloneBackground(style.background)
			if decl.bgImage.isNone {
				bg.image = nil
			} else {
				bg.image = &bgImage{src: decl.bgImage.url, base: base}
			}
			style.background = bg
		}
	case "background-repeat":
		if r, ok := parseBGRepeat(val); ok {
			bg := cloneBackground(style.background)
			bg.repeat = r
			style.background = bg
		}
	case "background-position":
		if px, py, ok := parseBGPosition(val, em, rootEm, dpi); ok {
			bg := cloneBackground(style.background)
			bg.posX, bg.posY = px, py
			style.background = bg
		}
	case "background-size":
		if sz, ok := parseBGSize(val, em, rootEm, dpi); ok {
			bg := cloneBackground(style.background)
			bg.size = sz
			style.background = bg
		}
	case "background":
		if decl.bgShort != nil {
			applyBackgroundShorthand(decl.bgShort, style, em, rootEm, dpi, base)
		}
	case "box-sizing":
		switch v := strings.ToLower(val); v {
		case "border-box", "content-box":
			style.boxSizing = v
		}
	case "width":
		if l, ok := parseCSSLength(val, em, rootEm, dpi, false); ok {
			style.width = l
		}
	case "height":
		if l, ok := parseCSSLength(val, em, rootEm, dpi, false); ok {
			style.height = l
		}
	case "margin":
		if t, r, b, l, ok := parseBoxEdges(val, em, rootEm, dpi); ok {
			style.margin = edges{top: t, right: r, bottom: b, left: l}
		}
	case "margin-top":
		if v, ok := parseLengthPt(val, em, rootEm, dpi); ok {
			style.margin.top = v
		}
	case "margin-right":
		if v, ok := parseLengthPt(val, em, rootEm, dpi); ok {
			style.margin.right = v
		}
	case "margin-bottom":
		if v, ok := parseLengthPt(val, em, rootEm, dpi); ok {
			style.margin.bottom = v
		}
	case "margin-left":
		if v, ok := parseLengthPt(val, em, rootEm, dpi); ok {
			style.margin.left = v
		}
	case "padding":
		if t, r, b, l, ok := parseBoxEdges(val, em, rootEm, dpi); ok {
			style.padding = edges{top: math.Max(0, t), right: math.Max(0, r), bottom: math.Max(0, b), left: math.Max(0, l)}
		}
	case "padding-top":
		if v, ok := parseLengthPt(val, em, rootEm, dpi); ok {
			style.padding.top = math.Max(0, v)
		}
	case "padding-right":
		if v, ok := parseLengthPt(val, em, rootEm, dpi); ok {
			style.padding.right = math.Max(0, v)
		}
	case "padding-bottom":
		if v, ok := parseLengthPt(val, em, rootEm, dpi); ok {
			style.padding.bottom = math.Max(0, v)
		}
	case "padding-left":
		if v, ok := parseLengthPt(val, em, rootEm, dpi); ok {
			style.padding.left = math.Max(0, v)
		}
	case "border":
		edge := parseBorderShorthand(val, style.color, em, rootEm, dpi)
		style.borderTop = edge
		style.borderRight = edge
		style.borderBottom = edge
		style.borderLeft = edge
	case "border-top":
		style.borderTop = parseBorderShorthand(val, style.color, em, rootEm, dpi)
	case "border-right":
		style.borderRight = parseBorderShorthand(val, style.color, em, rootEm, dpi)
	case "border-bottom":
		style.borderBottom = parseBorderShorthand(val, style.color, em, rootEm, dpi)
	case "border-left":
		style.borderLeft = parseBorderShorthand(val, style.color, em, rootEm, dpi)
	case "border-color":
		if c, ok := parseCSSColor(val); ok {
			style.borderTop.color = c
			style.borderRight.color = c
			style.borderBottom.color = c
			style.borderLeft.color = c
		}
	case "border-width":
		if w, ok := parseBorderWidth(val, em, rootEm, dpi); ok {
			style.borderTop.width = w
			style.borderRight.width = w
			style.borderBottom.width = w
			style.borderLeft.width = w
		}
	case "border-style":
		vis := !strings.EqualFold(val, "none") && !strings.EqualFold(val, "hidden")
		style.borderTop.visible = vis
		style.borderRight.visible = vis
		style.borderBottom.visible = vis
		style.borderLeft.visible = vis
	case "border-collapse":
		switch strings.ToLower(val) {
		case "collapse":
			style.borderCollapse = true
		case "separate":
			style.borderCollapse = false
		}
	case "font-family":
		fams := decl.fontFamilies
		if len(fams) == 0 {
			fams = parseFontFamilies(val)
		}
		if len(fams) > 0 {
			style.fontFamilies = fams
		}
	case "font-size":
		if sz, ok := parseFontSize(val, em, rootEm, dpi); ok {
			style.fontSize = sz
		}
	case "font-weight":
		lower := strings.ToLower(val)
		if lower == "bold" || lower == "bolder" {
			style.fontBold = true
		} else if lower == "normal" || lower == "lighter" {
			style.fontBold = false
		} else if n, err := strconv.Atoi(lower); err == nil {
			style.fontBold = n >= 600
		}
	case "font-style":
		switch strings.ToLower(val) {
		case "italic", "oblique":
			style.fontItalic = true
		case "normal":
			style.fontItalic = false
		}
	case "line-height":
		if strings.EqualFold(val, "normal") {
			style.hasLineHeight = false
		} else if n, err := strconv.ParseFloat(val, 64); err == nil && n > 0 && !math.IsNaN(n) && !math.IsInf(n, 0) {
			style.hasLineHeight = true
			style.lineHeight = style.fontSize * n
		} else if strings.HasSuffix(val, "%") {
			if p, err := strconv.ParseFloat(strings.TrimSuffix(val, "%"), 64); err == nil && p > 0 {
				style.hasLineHeight = true
				style.lineHeight = style.fontSize * (p / 100.0)
			}
		} else if v, ok := parseLengthPt(val, em, rootEm, dpi); ok && v > 0 {
			style.hasLineHeight = true
			style.lineHeight = v
		}
	case "text-align":
		switch strings.ToLower(val) {
		case "left", "start":
			style.textAlign = alignLeft
		case "center":
			style.textAlign = alignCenter
		case "right", "end":
			style.textAlign = alignRight
		case "justify":
			style.textAlign = alignJustify
		}
	case "text-decoration", "text-decoration-line":
		lower := strings.ToLower(val)
		if strings.Contains(lower, "none") {
			style.underline = false
			style.lineThrough = false
		} else {
			if strings.Contains(lower, "underline") {
				style.underline = true
			}
			if strings.Contains(lower, "line-through") {
				style.lineThrough = true
			}
		}
	case "white-space":
		switch strings.ToLower(val) {
		case "normal":
			style.whiteSpace = wsNormal
		case "pre":
			style.whiteSpace = wsPre
		case "pre-wrap", "pre-line":
			style.whiteSpace = wsPreWrap
		case "nowrap":
			style.whiteSpace = wsNoWrap
		}
	case "list-style-type", "list-style":
		for _, tok := range strings.Fields(strings.ToLower(val)) {
			switch tok {
			case "disc":
				style.listStyleType = listDisc
			case "circle":
				style.listStyleType = listCircle
			case "square":
				style.listStyleType = listSquare
			case "decimal":
				style.listStyleType = listDecimal
			case "lower-alpha", "lower-latin":
				style.listStyleType = listLowerAlpha
			case "upper-alpha", "upper-latin":
				style.listStyleType = listUpperAlpha
			case "lower-roman":
				style.listStyleType = listLowerRoman
			case "upper-roman":
				style.listStyleType = listUpperRoman
			case "none":
				style.listStyleType = listNone
			}
		}
	case "page-break-before", "break-before":
		style.pageBreakBefore = parsePageBreakValue(val)
	case "page-break-after", "break-after":
		style.pageBreakAfter = parsePageBreakValue(val)
	case "page-break-inside", "break-inside":
		style.pageBreakInside = parsePageBreakValue(val)
	}
}

func parsePageBreakValue(val string) pageBreak {
	switch strings.ToLower(strings.TrimSpace(val)) {
	case "always", "page", "left", "right":
		return breakAlways
	case "avoid", "avoid-page":
		return breakAvoid
	default:
		return breakAuto
	}
}

func applyFontShorthand(val string, style *computedStyle, em, rootEm, dpi float64) {
	tokens := splitCSSValueTokens(val)
	sizeIdx := -1
	for i, tok := range tokens {
		mainTok, lhTok, hasSlash := strings.Cut(tok, "/")
		if sz, ok := parseFontSize(mainTok, em, rootEm, dpi); ok {
			style.fontSize = sz
			if hasSlash && lhTok != "" {
				if n, err := strconv.ParseFloat(lhTok, 64); err == nil && n > 0 {
					style.hasLineHeight = true
					style.lineHeight = sz * n
				} else if v, ok := parseLengthPt(lhTok, sz, rootEm, dpi); ok && v > 0 {
					style.hasLineHeight = true
					style.lineHeight = v
				}
			}
			sizeIdx = i
			break
		}
		lower := strings.ToLower(tok)
		if lower == "italic" || lower == "oblique" {
			style.fontItalic = true
		} else if lower == "bold" || lower == "bolder" {
			style.fontBold = true
		} else if n, err := strconv.Atoi(lower); err == nil && n >= 100 && n <= 900 {
			style.fontBold = n >= 600
		}
	}
	if sizeIdx >= 0 && sizeIdx+1 < len(tokens) {
		rest := strings.Join(tokens[sizeIdx+1:], " ")
		if fams := parseFontFamilies(rest); len(fams) > 0 {
			style.fontFamilies = fams
		}
	}
}

func applyBackgroundShorthand(tokens []bgToken, style *computedStyle, em, rootEm, dpi float64, base *BaseContext) {
	// Parse geometry tokens (position [ / size ]) first; if invalid, ignore whole shorthand.
	var posToks []string
	var sizeToks []string
	sawSlash := false
	for _, t := range tokens {
		switch t.kind {
		case bgTokSlash:
			if sawSlash || len(posToks) == 0 {
				return
			}
			sawSlash = true
		case bgTokGeometry:
			if sawSlash {
				sizeToks = append(sizeToks, t.geometry)
			} else {
				posToks = append(posToks, t.geometry)
			}
		}
	}
	if sawSlash && len(sizeToks) == 0 {
		return
	}

	nextBG := defaultBackground()
	nextColor := colorTransparent

	if len(posToks) > 0 {
		px, py, ok := parseBGPosition(strings.Join(posToks, " "), em, rootEm, dpi)
		if !ok {
			return
		}
		nextBG.posX, nextBG.posY = px, py
	}
	if len(sizeToks) > 0 {
		sz, ok := parseBGSize(strings.Join(sizeToks, " "), em, rootEm, dpi)
		if !ok {
			return
		}
		nextBG.size = sz
	}

	for _, t := range tokens {
		switch t.kind {
		case bgTokImage:
			if t.img.isNone {
				nextBG.image = nil
			} else {
				nextBG.image = &bgImage{src: t.img.url, base: base}
			}
		case bgTokRepeat:
			nextBG.repeat = t.repeat
		case bgTokColor:
			nextColor = t.color
		}
	}
	style.backgroundColor = nextColor
	style.background = nextBG
}

func parseDeclarationsBounded(body string, remaining *int, urlHook func(declIdx, tokIdx int, raw string) (bgDeclImage, bool)) ([]cssDeclaration, error) {
	var decls []cssDeclaration
	declIdx := 0
	start := 0
	parenDepth := 0
	handlePart := func(raw string) error {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return nil
		}
		if remaining != nil {
			if *remaining <= 0 {
				return newError(ErrLimitExceeded, "CSS declaration count exceeded limit")
			}
			*remaining--
		}
		colon := findTopLevelChar(trimmed, ':')
		if colon < 0 {
			declIdx++
			return nil
		}
		prop := strings.ToLower(strings.TrimSpace(trimmed[:colon]))
		val := strings.TrimSpace(trimmed[colon+1:])
		if prop == "" || val == "" {
			declIdx++
			return nil
		}
		important := false
		if idx := findImportantSuffix(val); idx >= 0 {
			important = true
			val = strings.TrimSpace(val[:idx])
		}
		decl := cssDeclaration{
			property:  prop,
			value:     val,
			important: important,
		}
		if prop == "background-image" {
			var img bgDeclImage
			var ok bool
			if urlHook != nil {
				img, ok = urlHook(declIdx, 0, val)
			} else {
				img, ok = parseBackgroundImageValue(val)
			}
			if ok {
				decl.bgImage = &img
			}
		} else if prop == "background" {
			if toks, ok := parseBackgroundShorthandTokens(val, declIdx, urlHook); ok {
				decl.bgShort = toks
			}
		} else if prop == "font-family" {
			decl.fontFamilies = parseFontFamilies(val)
		}
		decls = append(decls, decl)
		declIdx++
		return nil
	}

	for i := 0; i < len(body); i++ {
		c := body[i]
		if c == '"' || c == '\'' {
			skipCSSQuoted(body, &i)
			i--
			continue
		}
		if c == '(' {
			parenDepth++
		} else if c == ')' && parenDepth > 0 {
			parenDepth--
		} else if c == ';' && parenDepth == 0 {
			if err := handlePart(body[start:i]); err != nil {
				return nil, err
			}
			start = i + 1
		}
	}
	if err := handlePart(body[start:]); err != nil {
		return nil, err
	}
	return decls, nil
}

func parseBackgroundImageValue(val string) (bgDeclImage, bool) {
	// Reject multi-layer comma-separated values or gradients.
	if hasTopLevelChar(val, ',') {
		return bgDeclImage{}, false
	}
	t := strings.TrimSpace(val)
	if strings.EqualFold(t, "none") {
		return bgDeclImage{isNone: true}, true
	}
	if u, ok := parseCSSURL(t); ok {
		return bgDeclImage{url: u}, true
	}
	return bgDeclImage{}, false
}

func parseBackgroundShorthandTokens(val string, declIdx int, urlHook func(declIdx, tokIdx int, raw string) (bgDeclImage, bool)) ([]bgToken, bool) {
	if hasTopLevelChar(val, ',') {
		return nil, false
	}
	rawTokens := splitBackgroundTokens(val)
	if len(rawTokens) == 0 {
		return nil, false
	}
	var out []bgToken
	seenImage := false
	seenRepeat := false
	seenColor := false
	seenSlash := false
	for tokIdx, tok := range rawTokens {
		if tok == "/" {
			if seenSlash {
				return nil, false
			}
			seenSlash = true
			out = append(out, bgToken{kind: bgTokSlash})
			continue
		}
		lower := strings.ToLower(tok)
		// Reject unsupported attachment/box keywords so we don't partially apply.
		switch lower {
		case "scroll", "fixed", "local", "border-box", "padding-box", "content-box":
			return nil, false
		}
		if strings.HasPrefix(lower, "url(") || lower == "none" {
			if seenImage {
				return nil, false
			}
			var img bgDeclImage
			var ok bool
			if urlHook != nil {
				img, ok = urlHook(declIdx, tokIdx, tok)
			} else {
				img, ok = parseBackgroundImageValue(tok)
			}
			if !ok {
				return nil, false
			}
			seenImage = true
			out = append(out, bgToken{kind: bgTokImage, img: img})
			continue
		}
		if r, ok := parseBGRepeat(tok); ok {
			if seenRepeat {
				return nil, false
			}
			seenRepeat = true
			out = append(out, bgToken{kind: bgTokRepeat, repeat: r})
			continue
		}
		if c, ok := parseCSSColor(tok); ok {
			if seenColor {
				return nil, false
			}
			seenColor = true
			out = append(out, bgToken{kind: bgTokColor, color: c})
			continue
		}
		if isBGGeometryToken(lower) {
			out = append(out, bgToken{kind: bgTokGeometry, geometry: tok})
			continue
		}
		return nil, false
	}
	return out, true
}

func isBGGeometryToken(lower string) bool {
	switch lower {
	case "left", "right", "top", "bottom", "center", "cover", "contain", "auto":
		return true
	}
	if lower == "0" {
		return true
	}
	for _, suf := range []string{"%", "pt", "px", "in", "cm", "mm", "pc", "em", "rem"} {
		if strings.HasSuffix(lower, suf) {
			num := strings.TrimSuffix(lower, suf)
			if _, err := strconv.ParseFloat(num, 64); err == nil {
				return true
			}
		}
	}
	return false
}

func parseBGRepeat(val string) (bgRepeat, bool) {
	if hasTopLevelChar(val, ',') {
		return bgRepeatBoth, false
	}
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(val)))
	if len(fields) == 1 {
		switch fields[0] {
		case "repeat":
			return bgRepeatBoth, true
		case "repeat-x":
			return bgRepeatX, true
		case "repeat-y":
			return bgRepeatY, true
		case "no-repeat":
			return bgRepeatNeither, true
		}
	} else if len(fields) == 2 {
		xRep, ok1 := fields[0] == "repeat", fields[0] == "repeat" || fields[0] == "no-repeat"
		yRep, ok2 := fields[1] == "repeat", fields[1] == "repeat" || fields[1] == "no-repeat"
		if ok1 && ok2 {
			switch {
			case xRep && yRep:
				return bgRepeatBoth, true
			case xRep:
				return bgRepeatX, true
			case yRep:
				return bgRepeatY, true
			default:
				return bgRepeatNeither, true
			}
		}
	}
	return bgRepeatBoth, false
}

func parseBGPosition(val string, em, rootEm, dpi float64) (cssLength, cssLength, bool) {
	if hasTopLevelChar(val, ',') {
		return cssLength{}, cssLength{}, false
	}
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(val)))
	if len(fields) == 0 || len(fields) > 2 {
		return cssLength{}, cssLength{}, false
	}
	parsePosTok := func(tok string) (cssLength, string, bool) {
		switch tok {
		case "left":
			return cssLength{kind: lengthPercent, value: 0}, "x", true
		case "right":
			return cssLength{kind: lengthPercent, value: 100}, "x", true
		case "top":
			return cssLength{kind: lengthPercent, value: 0}, "y", true
		case "bottom":
			return cssLength{kind: lengthPercent, value: 100}, "y", true
		case "center":
			return cssLength{kind: lengthPercent, value: 50}, "any", true
		default:
			if l, ok := parseCSSLength(tok, em, rootEm, dpi, false); ok && l.kind != lengthAuto {
				return l, "any", true
			}
			return cssLength{}, "", false
		}
	}
	if len(fields) == 1 {
		l, axis, ok := parsePosTok(fields[0])
		if !ok {
			return cssLength{}, cssLength{}, false
		}
		if axis == "y" {
			return cssLength{kind: lengthPercent, value: 50}, l, true
		}
		return l, cssLength{kind: lengthPercent, value: 50}, true
	}
	l1, ax1, ok1 := parsePosTok(fields[0])
	l2, ax2, ok2 := parsePosTok(fields[1])
	if !ok1 || !ok2 {
		return cssLength{}, cssLength{}, false
	}
	if (ax1 == "x" && ax2 == "x") || (ax1 == "y" && ax2 == "y") {
		return cssLength{}, cssLength{}, false
	}
	if ax1 == "y" || ax2 == "x" {
		// Keyword order swapped (e.g. "top left").
		if (ax1 == "y" && ax2 == "any" && fields[1] != "center") || (ax2 == "x" && ax1 == "any" && fields[0] != "center") {
			return cssLength{}, cssLength{}, false
		}
		return l2, l1, true
	}
	return l1, l2, true
}

func parseBGSize(val string, em, rootEm, dpi float64) (bgSize, bool) {
	if hasTopLevelChar(val, ',') {
		return bgSize{}, false
	}
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(val)))
	if len(fields) == 0 || len(fields) > 2 {
		return bgSize{}, false
	}
	if len(fields) == 1 {
		switch fields[0] {
		case "cover":
			return bgSize{kind: bgSizeCover}, true
		case "contain":
			return bgSize{kind: bgSizeContain}, true
		case "auto":
			return bgSize{kind: bgSizeExplicit, w: cssLength{kind: lengthAuto}, h: cssLength{kind: lengthAuto}}, true
		default:
			if l, ok := parseCSSLength(fields[0], em, rootEm, dpi, false); ok && l.value >= 0 {
				return bgSize{kind: bgSizeExplicit, w: l, h: cssLength{kind: lengthAuto}}, true
			}
			return bgSize{}, false
		}
	}
	l1, ok1 := parseCSSLength(fields[0], em, rootEm, dpi, false)
	l2, ok2 := parseCSSLength(fields[1], em, rootEm, dpi, false)
	if !ok1 || !ok2 || (l1.kind != lengthAuto && l1.value < 0) || (l2.kind != lengthAuto && l2.value < 0) {
		return bgSize{}, false
	}
	return bgSize{kind: bgSizeExplicit, w: l1, h: l2}, true
}

func parseCSSURL(val string) (string, bool) {
	t := strings.TrimSpace(val)
	if len(t) < 5 || !strings.EqualFold(t[:4], "url(") || t[len(t)-1] != ')' {
		return "", false
	}
	inner := strings.TrimSpace(t[4 : len(t)-1])
	if inner == "" {
		return "", false
	}
	if (inner[0] == '"' && inner[len(inner)-1] == '"') || (inner[0] == '\'' && inner[len(inner)-1] == '\'') {
		if len(inner) < 2 {
			return "", false
		}
		q := inner[0]
		body := inner[1 : len(inner)-1]
		decoded, ok := decodeCSSString(body, q)
		if !ok || decoded == "" {
			return "", false
		}
		return decoded, true
	}
	// Unquoted URL must not contain unescaped quotes, parens, or whitespace.
	decoded, ok := decodeCSSUnquotedURL(inner)
	if !ok || decoded == "" {
		return "", false
	}
	return decoded, true
}

func decodeCSSString(body string, quote byte) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(body); {
		c := body[i]
		if c == quote || c == '\n' || c == '\r' || c == '\f' {
			return "", false
		}
		if c == '\\' {
			i++
			if i >= len(body) {
				return "", false
			}
			if body[i] == '\n' {
				i++
				continue
			}
			if body[i] == '\r' {
				i++
				if i < len(body) && body[i] == '\n' {
					i++
				}
				continue
			}
			r, next := decodeCSSEscape(body, i)
			b.WriteRune(r)
			i = next
			continue
		}
		b.WriteByte(c)
		i++
	}
	return b.String(), true
}

func decodeCSSUnquotedURL(body string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(body); {
		c := body[i]
		if isASCIIWhitespace(c) || c == '"' || c == '\'' || c == '(' || c == ')' {
			return "", false
		}
		if c == '\\' {
			i++
			if i >= len(body) || body[i] == '\n' || body[i] == '\r' {
				return "", false
			}
			r, next := decodeCSSEscape(body, i)
			b.WriteRune(r)
			i = next
			continue
		}
		b.WriteByte(c)
		i++
	}
	return b.String(), true
}

func decodeCSSEscape(s string, i int) (rune, int) {
	if _, ok := hexVal(s[i]); ok {
		var val uint32
		count := 0
		for i < len(s) && count < 6 {
			hv, ok := hexVal(s[i])
			if !ok {
				break
			}
			val = (val << 4) | uint32(hv)
			i++
			count++
		}
		if i < len(s) && isASCIIWhitespace(s[i]) {
			if s[i] == '\r' && i+1 < len(s) && s[i+1] == '\n' {
				i += 2
			} else {
				i++
			}
		}
		if val == 0 || val > 0x10FFFF || (val >= 0xD800 && val <= 0xDFFF) {
			return '\uFFFD', i
		}
		return rune(val), i
	}
	return rune(s[i]), i + 1
}

// --- CSS parsing utilities ---

func stripCSSComments(input string) string {
	var b strings.Builder
	b.Grow(len(input))
	for i := 0; i < len(input); {
		c := input[i]
		if c == '"' || c == '\'' {
			q := c
			b.WriteByte(c)
			i++
			for i < len(input) {
				ch := input[i]
				b.WriteByte(ch)
				i++
				if ch == '\\' && i < len(input) {
					b.WriteByte(input[i])
					i++
					continue
				}
				if ch == q || ch == '\n' || ch == '\r' {
					break
				}
			}
			continue
		}
		if c == '/' && i+1 < len(input) && input[i+1] == '*' {
			i += 2
			for i+1 < len(input) && !(input[i] == '*' && input[i+1] == '/') {
				i++
			}
			if i+1 < len(input) {
				i += 2
			} else {
				i = len(input)
			}
			b.WriteByte(' ')
			continue
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}

func skipCSSWS(s string, i *int) {
	for *i < len(s) && isASCIIWhitespace(s[*i]) {
		*i++
	}
}

func skipCSSQuoted(s string, i *int) {
	if *i >= len(s) {
		return
	}
	q := s[*i]
	*i++
	for *i < len(s) {
		c := s[*i]
		*i++
		if c == '\\' && *i < len(s) {
			*i++
			continue
		}
		if c == q || c == '\n' || c == '\r' {
			break
		}
	}
}

func extractBracedBlock(s string, i *int, maxRemainingDepth int) (string, error) {
	if *i >= len(s) || s[*i] != '{' {
		return "", nil
	}
	if maxRemainingDepth <= 0 {
		return "", newError(ErrLimitExceeded, "CSS block nesting depth exceeded limit")
	}
	*i++
	start := *i
	depth := 1
	for *i < len(s) && depth > 0 {
		c := s[*i]
		if c == '"' || c == '\'' {
			skipCSSQuoted(s, i)
			continue
		}
		if c == '{' {
			depth++
			if depth > maxRemainingDepth {
				return "", newError(ErrLimitExceeded, "CSS block nesting depth exceeded limit")
			}
		} else if c == '}' {
			depth--
			if depth == 0 {
				body := s[start:*i]
				*i++
				return body, nil
			}
		}
		*i++
	}
	return s[start:*i], nil
}

func parseImportPrelude(prelude string) (string, string, bool) {
	if len(prelude) < 7 || !strings.EqualFold(prelude[:7], "@import") {
		return "", "", false
	}
	rest := strings.TrimSpace(prelude[7:])
	if rest == "" {
		return "", "", false
	}
	if strings.HasPrefix(strings.ToLower(rest), "url(") {
		end := findMatchingParen(rest, 3)
		if end < 0 {
			return "", "", false
		}
		u, ok := parseCSSURL(rest[:end+1])
		if !ok {
			return "", "", false
		}
		return u, strings.TrimSpace(rest[end+1:]), true
	}
	if rest[0] == '"' || rest[0] == '\'' {
		q := rest[0]
		idx := 0
		skipCSSQuoted(rest, &idx)
		if idx < 2 || rest[idx-1] != q {
			return "", "", false
		}
		decoded, ok := decodeCSSString(rest[1:idx-1], q)
		if !ok {
			return "", "", false
		}
		return decoded, strings.TrimSpace(rest[idx:]), true
	}
	return "", "", false
}

func findMatchingParen(s string, openIdx int) int {
	depth := 0
	for i := openIdx; i < len(s); i++ {
		if s[i] == '"' || s[i] == '\'' {
			skipCSSQuoted(s, &i)
			i--
			continue
		}
		if s[i] == '(' {
			depth++
		} else if s[i] == ')' {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func mediaMatches(query string, active MediaType) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	for _, branch := range strings.Split(q, ",") {
		b := strings.TrimSpace(branch)
		negated := false
		if strings.HasPrefix(b, "not ") {
			negated = true
			b = strings.TrimSpace(b[4:])
		} else if strings.HasPrefix(b, "only ") {
			b = strings.TrimSpace(b[5:])
		}
		first := b
		if sp := strings.IndexAny(b, " \t\r\n("); sp >= 0 {
			first = b[:sp]
		}
		matched := first == "" || first == "all" || first == string(active)
		if negated {
			matched = !matched
		}
		if matched {
			return true
		}
	}
	return false
}

func parsePagePseudo(sel string) pagePseudo {
	switch strings.ToLower(strings.TrimSpace(sel)) {
	case ":first":
		return pagePseudoFirst
	case ":left":
		return pagePseudoLeft
	case ":right":
		return pagePseudoRight
	default:
		return pagePseudoAll
	}
}

func parsePageRule(pseudo pagePseudo, body string, dpi float64, chargeRule func() error, declLeft *int) (pageRule, error) {
	rule := pageRule{pseudo: pseudo}
	i := 0
	var declBuf strings.Builder
	for i < len(body) {
		skipCSSWS(body, &i)
		if i >= len(body) {
			break
		}
		if body[i] == '@' {
			if err := chargeRule(); err != nil {
				return pageRule{}, err
			}
			start := i
			for i < len(body) && body[i] != '{' && body[i] != ';' {
				i++
			}
			atName := strings.ToLower(strings.TrimSpace(body[start:i]))
			if i < len(body) && body[i] == '{' {
				subBody, err := extractBracedBlock(body, &i, 4)
				if err != nil {
					return pageRule{}, err
				}
				if pos, ok := parseMarginBoxPosition(atName); ok {
					mb, err := parseMarginBoxRule(pos, subBody, dpi, declLeft)
					if err != nil {
						return pageRule{}, err
					}
					rule.marginBoxes = append(rule.marginBoxes, mb)
				}
			} else if i < len(body) && body[i] == ';' {
				i++
			}
		} else {
			start := i
			for i < len(body) && body[i] != ';' && body[i] != '@' {
				if body[i] == '"' || body[i] == '\'' {
					skipCSSQuoted(body, &i)
					continue
				}
				i++
			}
			declBuf.WriteString(body[start:i])
			declBuf.WriteByte(';')
			if i < len(body) && body[i] == ';' {
				i++
			}
		}
	}

	pageDecls, err := parseDeclarationsBounded(declBuf.String(), declLeft, nil)
	if err != nil {
		return pageRule{}, err
	}
	for _, d := range pageDecls {
		switch d.property {
		case "size":
			if rect, ok := parsePageSizeDecl(d.value, dpi); ok {
				rule.hasSize = true
				rule.size = rect
			}
		case "margin":
			if t, r, b, l, ok := parseBoxEdges(d.value, 12, 12, dpi); ok {
				rule.hasTop, rule.marginTop = true, math.Max(0, t)
				rule.hasRight, rule.marginRight = true, math.Max(0, r)
				rule.hasBottom, rule.marginBottom = true, math.Max(0, b)
				rule.hasLeft, rule.marginLeft = true, math.Max(0, l)
			}
		case "margin-top":
			if v, ok := parseLengthPt(d.value, 12, 12, dpi); ok {
				rule.hasTop, rule.marginTop = true, math.Max(0, v)
			}
		case "margin-right":
			if v, ok := parseLengthPt(d.value, 12, 12, dpi); ok {
				rule.hasRight, rule.marginRight = true, math.Max(0, v)
			}
		case "margin-bottom":
			if v, ok := parseLengthPt(d.value, 12, 12, dpi); ok {
				rule.hasBottom, rule.marginBottom = true, math.Max(0, v)
			}
		case "margin-left":
			if v, ok := parseLengthPt(d.value, 12, 12, dpi); ok {
				rule.hasLeft, rule.marginLeft = true, math.Max(0, v)
			}
		}
	}
	return rule, nil
}

func parsePageSizeDecl(val string, dpi float64) (PaperRect, bool) {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(val)))
	if len(fields) == 0 {
		return PaperRect{}, false
	}
	if len(fields) == 1 {
		if rect, ok := NamedPaperRect(fields[0]); ok {
			return rect, true
		}
		if l, ok := parseLengthPt(fields[0], 12, 12, dpi); ok && l > 0 {
			return ptRect(l, l), true
		}
		return PaperRect{}, false
	}
	// Check named + orientation (in either order).
	if fields[1] == "landscape" || fields[1] == "portrait" {
		if rect, ok := NamedPaperRect(fields[0]); ok {
			ori := OrientationPortrait
			if fields[1] == "landscape" {
				ori = OrientationLandscape
			}
			return rect.WithOrientation(ori), true
		}
	}
	if fields[0] == "landscape" || fields[0] == "portrait" {
		if rect, ok := NamedPaperRect(fields[1]); ok {
			ori := OrientationPortrait
			if fields[0] == "landscape" {
				ori = OrientationLandscape
			}
			return rect.WithOrientation(ori), true
		}
	}
	// Two lengths: width height.
	w, ok1 := parseLengthPt(fields[0], 12, 12, dpi)
	h, ok2 := parseLengthPt(fields[1], 12, 12, dpi)
	if ok1 && ok2 && w > 0 && h > 0 {
		return ptRect(w, h), true
	}
	return PaperRect{}, false
}

func parseMarginBoxPosition(name string) (marginBoxPosition, bool) {
	switch name {
	case "@top-left":
		return marginTopLeft, true
	case "@top-center":
		return marginTopCenter, true
	case "@top-right":
		return marginTopRight, true
	case "@bottom-left":
		return marginBottomLeft, true
	case "@bottom-center":
		return marginBottomCenter, true
	case "@bottom-right":
		return marginBottomRight, true
	default:
		return 0, false
	}
}

func parseMarginBoxRule(pos marginBoxPosition, body string, dpi float64, declLeft *int) (marginBoxRule, error) {
	mb := marginBoxRule{
		position: pos,
		fontSize: 9.0,
		color:    colorBlack,
	}
	decls, err := parseDeclarationsBounded(body, declLeft, nil)
	if err != nil {
		return marginBoxRule{}, err
	}
	for _, d := range decls {
		switch d.property {
		case "content":
			mb.content = parseMarginContent(d.value)
		case "font-size":
			if sz, ok := parseFontSize(d.value, 9, 12, dpi); ok {
				mb.fontSize = sz
			}
		case "font-family":
			if fams := parseFontFamilies(d.value); len(fams) > 0 {
				mb.fontFamily = fams[0]
			}
		case "color":
			if c, ok := parseCSSColor(d.value); ok {
				mb.color = c
			}
		}
	}
	return mb, nil
}

func parseMarginContent(val string) []marginContentToken {
	var tokens []marginContentToken
	i := 0
	for i < len(val) {
		skipCSSWS(val, &i)
		if i >= len(val) {
			break
		}
		if val[i] == '"' || val[i] == '\'' {
			q := val[i]
			start := i
			skipCSSQuoted(val, &i)
			if i >= start+2 && val[i-1] == q {
				if lit, ok := decodeCSSString(val[start+1:i-1], q); ok {
					tokens = append(tokens, marginContentToken{kind: marginTokenLiteral, literal: lit})
				}
			}
			continue
		}
		if len(val)-i >= 8 && strings.EqualFold(val[i:i+8], "counter(") {
			end := findMatchingParen(val, i+7)
			if end < 0 {
				break
			}
			arg := strings.ToLower(strings.TrimSpace(val[i+8 : end]))
			if arg == "page" {
				tokens = append(tokens, marginContentToken{kind: marginTokenPage})
			} else if arg == "pages" {
				tokens = append(tokens, marginContentToken{kind: marginTokenPages})
			}
			i = end + 1
			continue
		}
		i++
	}
	return tokens
}

func parseFontFace(body string, base BaseContext, declLeft *int) (fontFaceRule, bool, error) {
	var ff fontFaceRule
	ff.base = base
	decls, err := parseDeclarationsBounded(body, declLeft, nil)
	if err != nil {
		return fontFaceRule{}, false, err
	}
	for _, d := range decls {
		switch d.property {
		case "font-family":
			if fams := parseFontFamilies(d.value); len(fams) > 0 {
				ff.family = fams[0]
			}
		case "font-weight":
			lower := strings.ToLower(strings.TrimSpace(d.value))
			if lower == "bold" {
				ff.bold = true
			} else if n, err := strconv.Atoi(lower); err == nil && n >= 600 {
				ff.bold = true
			}
		case "font-style":
			lower := strings.ToLower(strings.TrimSpace(d.value))
			if lower == "italic" || lower == "oblique" {
				ff.italic = true
			}
		case "src":
			// Extract first url(...) from src list.
			for _, part := range splitTopLevel(d.value, ',') {
				idx := strings.Index(strings.ToLower(part), "url(")
				if idx < 0 {
					continue
				}
				end := findMatchingParen(part, idx+3)
				if end < 0 {
					continue
				}
				if u, ok := parseCSSURL(part[idx : end+1]); ok {
					ff.srcURL = u
					break
				}
			}
		}
	}
	if ff.family == "" || ff.srcURL == "" {
		return fontFaceRule{}, false, nil
	}
	return ff, true, nil
}

func parseSelectorListBounded(input string, remaining *int) ([]complexSelector, error) {
	var out []complexSelector
	start := 0
	parenDepth := 0
	handleRaw := func(raw string) error {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return nil
		}
		if remaining != nil {
			if *remaining <= 0 {
				return newError(ErrLimitExceeded, "CSS selector count exceeded limit")
			}
			*remaining--
		}
		sel, ok, err := parseComplexSelectorBounded(trimmed)
		if err != nil {
			return err
		}
		if ok {
			out = append(out, sel)
		}
		return nil
	}
	for i := 0; i < len(input); i++ {
		c := input[i]
		if c == '"' || c == '\'' {
			skipCSSQuoted(input, &i)
			i--
			continue
		}
		if c == '(' {
			parenDepth++
		} else if c == ')' && parenDepth > 0 {
			parenDepth--
		} else if c == ',' && parenDepth == 0 {
			if err := handleRaw(input[start:i]); err != nil {
				return nil, err
			}
			start = i + 1
		}
	}
	if err := handleRaw(input[start:]); err != nil {
		return nil, err
	}
	return out, nil
}

func parseComplexSelectorBounded(input string) (complexSelector, bool, error) {
	if input == "" {
		return complexSelector{}, false, nil
	}
	var parts []simpleSelector
	var combs []combinator
	i := 0
	for i < len(input) {
		skipCSSWS(input, &i)
		if i >= len(input) {
			break
		}
		if len(parts) > 0 {
			comb := combDescendant
			if input[i] == '>' {
				comb = combChild
				i++
				skipCSSWS(input, &i)
			}
			combs = append(combs, comb)
		}
		start := i
		inBracket := false
		for i < len(input) {
			c := input[i]
			if c == '[' {
				inBracket = true
			} else if c == ']' {
				inBracket = false
			} else if !inBracket && (isASCIIWhitespace(c) || c == '>') {
				break
			}
			i++
		}
		seg := input[start:i]
		if seg == "" {
			return complexSelector{}, false, nil
		}
		if len(parts) >= maxCSSSelectorParts {
			return complexSelector{}, false, newError(ErrLimitExceeded, "CSS selector complexity exceeded limit")
		}
		simp, ok, err := parseSimpleSelectorBounded(seg)
		if err != nil {
			return complexSelector{}, false, err
		}
		if !ok {
			return complexSelector{}, false, nil
		}
		parts = append(parts, simp)
		skipCSSWS(input, &i)
	}
	if len(parts) == 0 {
		return complexSelector{}, false, nil
	}
	// Reverse to right-to-left order.
	slices.Reverse(parts)
	slices.Reverse(combs)
	return complexSelector{parts: parts, combinators: combs}, true, nil
}

func parseSimpleSelectorBounded(seg string) (simpleSelector, bool, error) {
	var s simpleSelector
	subParts := 0
	i := 0
	for i < len(seg) {
		subParts++
		if subParts > maxCSSSelectorParts {
			return simpleSelector{}, false, newError(ErrLimitExceeded, "CSS simple selector complexity exceeded limit")
		}
		switch seg[i] {
		case '#':
			i++
			start := i
			for i < len(seg) && !isSelectorDelim(seg[i]) {
				i++
			}
			if i == start {
				return simpleSelector{}, false, nil
			}
			s.id = seg[start:i]
		case '.':
			i++
			start := i
			for i < len(seg) && !isSelectorDelim(seg[i]) {
				i++
			}
			if i == start {
				return simpleSelector{}, false, nil
			}
			s.classes = append(s.classes, seg[start:i])
		case '[':
			i++
			end := strings.IndexByte(seg[i:], ']')
			if end < 0 {
				return simpleSelector{}, false, nil
			}
			inner := strings.TrimSpace(seg[i : i+end])
			if eq := strings.IndexAny(inner, "=~|^$*"); eq >= 0 {
				inner = strings.TrimSpace(inner[:eq])
			}
			if inner != "" {
				s.attrs = append(s.attrs, inner)
			}
			i += end + 1
		case ':':
			// Pseudo-classes/elements are not matched against static elements (except ignoring gracefully).
			return simpleSelector{}, false, nil
		default:
			start := i
			for i < len(seg) && !isSelectorDelim(seg[i]) {
				i++
			}
			if i == start {
				return simpleSelector{}, false, nil
			}
			s.tag = strings.ToLower(seg[start:i])
		}
	}
	return s, true, nil
}

func isSelectorDelim(b byte) bool {
	return b == '#' || b == '.' || b == '[' || b == ':'
}

func splitTopLevel(s string, sep byte) []string {
	var out []string
	start := 0
	parenDepth := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '"' || c == '\'' {
			skipCSSQuoted(s, &i)
			i--
			continue
		}
		if c == '(' {
			parenDepth++
		} else if c == ')' && parenDepth > 0 {
			parenDepth--
		} else if c == sep && parenDepth == 0 {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	out = append(out, s[start:])
	return out
}

func findTopLevelChar(s string, target byte) int {
	parenDepth := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '"' || c == '\'' {
			skipCSSQuoted(s, &i)
			i--
			continue
		}
		if c == '(' {
			parenDepth++
		} else if c == ')' && parenDepth > 0 {
			parenDepth--
		} else if c == target && parenDepth == 0 {
			return i
		}
	}
	return -1
}

func hasTopLevelChar(s string, target byte) bool {
	return findTopLevelChar(s, target) >= 0
}

func findImportantSuffix(val string) int {
	trimmed := strings.TrimRight(val, " \t\r\n\f")
	lower := strings.ToLower(trimmed)
	if !strings.HasSuffix(lower, "important") {
		return -1
	}
	before := strings.TrimRight(trimmed[:len(trimmed)-len("important")], " \t\r\n\f")
	if strings.HasSuffix(before, "!") {
		return len(before) - 1
	}
	return -1
}

func splitCSSValueTokens(val string) []string {
	var tokens []string
	i := 0
	for i < len(val) {
		skipCSSWS(val, &i)
		if i >= len(val) {
			break
		}
		start := i
		parenDepth := 0
		for i < len(val) {
			c := val[i]
			if c == '"' || c == '\'' {
				skipCSSQuoted(val, &i)
				continue
			}
			if c == '(' {
				parenDepth++
			} else if c == ')' && parenDepth > 0 {
				parenDepth--
			} else if isASCIIWhitespace(c) && parenDepth == 0 {
				break
			}
			i++
		}
		tokens = append(tokens, val[start:i])
	}
	return tokens
}

func splitBackgroundTokens(val string) []string {
	var tokens []string
	i := 0
	for i < len(val) {
		skipCSSWS(val, &i)
		if i >= len(val) {
			break
		}
		if val[i] == '/' {
			tokens = append(tokens, "/")
			i++
			continue
		}
		start := i
		parenDepth := 0
		for i < len(val) {
			c := val[i]
			if c == '"' || c == '\'' {
				skipCSSQuoted(val, &i)
				continue
			}
			if c == '(' {
				parenDepth++
			} else if c == ')' && parenDepth > 0 {
				parenDepth--
			} else if (isASCIIWhitespace(c) || c == '/') && parenDepth == 0 {
				break
			}
			i++
		}
		tokens = append(tokens, val[start:i])
	}
	return tokens
}

const maxCSSFontFamilies = 16

func parseFontFamilies(val string) []string {
	var out []string
	start := 0
	parenDepth := 0
	emit := func(part string) bool {
		t := strings.TrimSpace(part)
		if len(t) >= 2 && ((t[0] == '"' && t[len(t)-1] == '"') || (t[0] == '\'' && t[len(t)-1] == '\'')) {
			t = t[1 : len(t)-1]
		}
		t = strings.TrimSpace(t)
		if t != "" {
			out = append(out, t)
			if len(out) >= maxCSSFontFamilies {
				return false
			}
		}
		return true
	}
	for i := 0; i < len(val); i++ {
		c := val[i]
		if c == '"' || c == '\'' {
			skipCSSQuoted(val, &i)
			i--
			continue
		}
		if c == '(' {
			parenDepth++
		} else if c == ')' && parenDepth > 0 {
			parenDepth--
		} else if c == ',' && parenDepth == 0 {
			if !emit(val[start:i]) {
				return out
			}
			start = i + 1
		}
	}
	emit(val[start:])
	return out
}

func parseFontSize(val string, em, rootEm, dpi float64) (float64, bool) {
	switch strings.ToLower(strings.TrimSpace(val)) {
	case "xx-small":
		return 7.0, true
	case "x-small":
		return 8.5, true
	case "small":
		return 10.0, true
	case "medium":
		return 12.0, true
	case "large":
		return 14.0, true
	case "x-large":
		return 18.0, true
	case "xx-large":
		return 24.0, true
	case "smaller":
		return math.Max(em*0.85, 6.0), true
	case "larger":
		return em * 1.2, true
	}
	t := strings.TrimSpace(val)
	if strings.HasSuffix(t, "%") {
		if p, err := strconv.ParseFloat(strings.TrimSuffix(t, "%"), 64); err == nil && p > 0 && !math.IsNaN(p) && !math.IsInf(p, 0) {
			return math.Max(em*(p/100.0), 1.0), true
		}
		return 0, false
	}
	if v, ok := parseLengthPt(t, em, rootEm, dpi); ok && v > 0 {
		return v, true
	}
	return 0, false
}

func parseCSSLength(val string, em, rootEm, dpi float64, unitlessIsPx bool) (cssLength, bool) {
	t := strings.ToLower(strings.TrimSpace(val))
	if t == "auto" {
		return cssLength{kind: lengthAuto}, true
	}
	if strings.HasSuffix(t, "%") {
		if p, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(t, "%")), 64); err == nil && !math.IsNaN(p) && !math.IsInf(p, 0) {
			return cssLength{kind: lengthPercent, value: p}, true
		}
		return cssLength{}, false
	}
	if v, ok := parseLengthPt(t, em, rootEm, dpi); ok {
		return cssLength{kind: lengthPt, value: v}, true
	}
	if unitlessIsPx {
		if v, err := strconv.ParseFloat(t, 64); err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) {
			return cssLength{kind: lengthPt, value: v * 72.0 / math.Max(dpi, 1.0)}, true
		}
	}
	return cssLength{}, false
}

func parseLengthPt(val string, em, rootEm, dpi float64) (float64, bool) {
	t := strings.ToLower(strings.TrimSpace(val))
	if t == "0" {
		return 0, true
	}
	parseNum := func(s string, mult float64) (float64, bool) {
		v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, false
		}
		return v * mult, true
	}
	switch {
	case strings.HasSuffix(t, "pt"):
		return parseNum(strings.TrimSuffix(t, "pt"), 1.0)
	case strings.HasSuffix(t, "px"):
		return parseNum(strings.TrimSuffix(t, "px"), 72.0/math.Max(dpi, 1.0))
	case strings.HasSuffix(t, "in"):
		return parseNum(strings.TrimSuffix(t, "in"), 72.0)
	case strings.HasSuffix(t, "cm"):
		return parseNum(strings.TrimSuffix(t, "cm"), 72.0/2.54)
	case strings.HasSuffix(t, "mm"):
		return parseNum(strings.TrimSuffix(t, "mm"), 72.0/25.4)
	case strings.HasSuffix(t, "pc"):
		return parseNum(strings.TrimSuffix(t, "pc"), 12.0)
	case strings.HasSuffix(t, "rem"):
		return parseNum(strings.TrimSuffix(t, "rem"), rootEm)
	case strings.HasSuffix(t, "em"):
		return parseNum(strings.TrimSuffix(t, "em"), em)
	default:
		return 0, false
	}
}

func parseBoxEdges(val string, em, rootEm, dpi float64) (t, r, b, l float64, ok bool) {
	fields := strings.Fields(val)
	var nums []float64
	for _, f := range fields {
		if strings.EqualFold(f, "auto") {
			nums = append(nums, 0)
		} else if v, valid := parseLengthPt(f, em, rootEm, dpi); valid {
			nums = append(nums, v)
		} else {
			return 0, 0, 0, 0, false
		}
	}
	switch len(nums) {
	case 1:
		return nums[0], nums[0], nums[0], nums[0], true
	case 2:
		return nums[0], nums[1], nums[0], nums[1], true
	case 3:
		return nums[0], nums[1], nums[2], nums[1], true
	case 4:
		return nums[0], nums[1], nums[2], nums[3], true
	default:
		return 0, 0, 0, 0, false
	}
}

func parseBorderWidth(val string, em, rootEm, dpi float64) (float64, bool) {
	switch strings.ToLower(strings.TrimSpace(val)) {
	case "thin":
		return 0.75, true
	case "medium":
		return 1.5, true
	case "thick":
		return 2.5, true
	default:
		v, ok := parseLengthPt(val, em, rootEm, dpi)
		if !ok || v < 0 {
			return 0, false
		}
		return v, true
	}
}

func parseBorderShorthand(val string, currentColor cssColor, em, rootEm, dpi float64) borderEdge {
	edge := borderEdge{width: 1.0, color: currentColor, visible: false}
	for _, tok := range splitCSSValueTokens(val) {
		lower := strings.ToLower(tok)
		if lower == "none" || lower == "hidden" {
			return borderEdge{width: 0, color: currentColor, visible: false}
		}
		switch lower {
		case "solid", "dashed", "dotted", "double", "groove", "ridge", "inset", "outset":
			edge.visible = true
			continue
		}
		if w, ok := parseBorderWidth(tok, em, rootEm, dpi); ok {
			edge.width = w
			continue
		}
		if c, ok := parseCSSColor(tok); ok {
			edge.color = c
			continue
		}
	}
	if edge.width <= 0 {
		edge.visible = false
	}
	return edge
}

func parseCSSColor(raw string) (cssColor, bool) {
	t := strings.ToLower(strings.TrimSpace(raw))
	if t == "" {
		return cssColor{}, false
	}
	if t == "transparent" {
		return colorTransparent, true
	}
	if strings.HasPrefix(t, "#") {
		hex := t[1:]
		switch len(hex) {
		case 3:
			r, ok1 := parseHexByte(hex[0], hex[0])
			g, ok2 := parseHexByte(hex[1], hex[1])
			b, ok3 := parseHexByte(hex[2], hex[2])
			if ok1 && ok2 && ok3 {
				return cssColor{r, g, b, 255}, true
			}
		case 4:
			r, ok1 := parseHexByte(hex[0], hex[0])
			g, ok2 := parseHexByte(hex[1], hex[1])
			b, ok3 := parseHexByte(hex[2], hex[2])
			a, ok4 := parseHexByte(hex[3], hex[3])
			if ok1 && ok2 && ok3 && ok4 {
				return cssColor{r, g, b, a}, true
			}
		case 6:
			r, ok1 := parseHexByte(hex[0], hex[1])
			g, ok2 := parseHexByte(hex[2], hex[3])
			b, ok3 := parseHexByte(hex[4], hex[5])
			if ok1 && ok2 && ok3 {
				return cssColor{r, g, b, 255}, true
			}
		case 8:
			r, ok1 := parseHexByte(hex[0], hex[1])
			g, ok2 := parseHexByte(hex[2], hex[3])
			b, ok3 := parseHexByte(hex[4], hex[5])
			a, ok4 := parseHexByte(hex[6], hex[7])
			if ok1 && ok2 && ok3 && ok4 {
				return cssColor{r, g, b, a}, true
			}
		}
		return cssColor{}, false
	}
	if (strings.HasPrefix(t, "rgb(") || strings.HasPrefix(t, "rgba(")) && strings.HasSuffix(t, ")") {
		inner := t[strings.IndexByte(t, '(')+1 : len(t)-1]
		inner = strings.ReplaceAll(inner, "/", " ")
		inner = strings.ReplaceAll(inner, ",", " ")
		parts := strings.Fields(inner)
		if len(parts) == 3 || len(parts) == 4 {
			r, ok1 := parseRGBChannel(parts[0])
			g, ok2 := parseRGBChannel(parts[1])
			b, ok3 := parseRGBChannel(parts[2])
			a := uint8(255)
			ok4 := true
			if len(parts) == 4 {
				a, ok4 = parseAlphaChannel(parts[3])
			}
			if ok1 && ok2 && ok3 && ok4 {
				return cssColor{r, g, b, a}, true
			}
		}
		return cssColor{}, false
	}
	if c, ok := namedCSSColors[t]; ok {
		return c, true
	}
	return cssColor{}, false
}

func parseHexByte(hi, lo byte) (uint8, bool) {
	h, ok1 := hexVal(hi)
	l, ok2 := hexVal(lo)
	if !ok1 || !ok2 {
		return 0, false
	}
	return (h << 4) | l, true
}

func parseRGBChannel(s string) (uint8, bool) {
	if strings.HasSuffix(s, "%") {
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, false
		}
		v = math.Round(math.Max(0, math.Min(100, v)) * 255.0 / 100.0)
		return uint8(v), true
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	v = math.Round(math.Max(0, math.Min(255, v)))
	return uint8(v), true
}

func parseAlphaChannel(s string) (uint8, bool) {
	if strings.HasSuffix(s, "%") {
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, false
		}
		return uint8(math.Round(math.Max(0, math.Min(100, v)) * 255.0 / 100.0)), true
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return uint8(math.Round(math.Max(0, math.Min(1, v)) * 255.0)), true
}

var namedCSSColors = map[string]cssColor{
	"black":     {0, 0, 0, 255},
	"white":     {255, 255, 255, 255},
	"red":       {255, 0, 0, 255},
	"green":     {0, 128, 0, 255},
	"lime":      {0, 255, 0, 255},
	"blue":      {0, 0, 255, 255},
	"yellow":    {255, 255, 0, 255},
	"cyan":      {0, 255, 255, 255},
	"aqua":      {0, 255, 255, 255},
	"magenta":   {255, 0, 255, 255},
	"fuchsia":   {255, 0, 255, 255},
	"silver":    {192, 192, 192, 255},
	"gray":      {128, 128, 128, 255},
	"grey":      {128, 128, 128, 255},
	"maroon":    {128, 0, 0, 255},
	"olive":     {128, 128, 0, 255},
	"purple":    {128, 0, 128, 255},
	"teal":      {0, 128, 128, 255},
	"navy":      {0, 0, 128, 255},
	"orange":    {255, 165, 0, 255},
	"pink":      {255, 192, 203, 255},
	"brown":     {165, 42, 42, 255},
	"lightgray": {211, 211, 211, 255},
	"lightgrey": {211, 211, 211, 255},
	"darkgray":  {169, 169, 169, 255},
	"darkgrey":  {169, 169, 169, 255},
	"steelblue": {70, 130, 180, 255},
	"crimson":   {220, 20, 60, 255},
	"indigo":    {75, 0, 130, 255},
	"gold":      {255, 215, 0, 255},
	"coral":     {255, 127, 80, 255},
	"tomato":    {255, 99, 71, 255},
	"slateblue": {106, 90, 205, 255},
}
