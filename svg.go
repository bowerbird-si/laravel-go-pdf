package pdf

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

type parsedSVG struct {
	widthPt  float64
	heightPt float64
	viewBox  [4]float64
	commands []svgDrawCmd
	pathOps  int
}

type transform2D [6]float64

func identityTransform() transform2D {
	return transform2D{1, 0, 0, 1, 0, 0}
}

func (t transform2D) multiply(rhs transform2D) transform2D {
	a1, b1, c1, d1, e1, f1 := t[0], t[1], t[2], t[3], t[4], t[5]
	a2, b2, c2, d2, e2, f2 := rhs[0], rhs[1], rhs[2], rhs[3], rhs[4], rhs[5]
	return transform2D{
		a1*a2 + c1*b2,
		b1*a2 + d1*b2,
		a1*c2 + c1*d2,
		b1*c2 + d1*d2,
		a1*e2 + c1*f2 + e1,
		b1*e2 + d1*f2 + f1,
	}
}

func pdfOperandsFinite(values ...float64) bool {
	for _, v := range values {
		f := float32(v)
		if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
			return false
		}
	}
	return true
}

type pathOpKind int

const (
	pathMoveTo pathOpKind = iota
	pathLineTo
	pathCubicTo
	pathClose
)

type pathOp struct {
	kind   pathOpKind
	coords [6]float64
}

type svgDrawCmd struct {
	transform   transform2D
	ops         []pathOp
	hasFill     bool
	fill        cssColor
	hasStroke   bool
	stroke      cssColor
	strokeWidth float64
}

type svgPaintState struct {
	hasFill     bool
	fill        cssColor
	hasStroke   bool
	stroke      cssColor
	strokeWidth float64
	transform   transform2D
}

func defaultSVGPaintState() svgPaintState {
	return svgPaintState{
		hasFill:     true,
		fill:        colorBlack,
		hasStroke:   false,
		strokeWidth: 1.0,
		transform:   identityTransform(),
	}
}

// parseSVG parses a safe SVG 1.1 subset into vector draw commands.
// Rejects DTD declarations/entities (XXE defense), scripts, foreignObject,
// excessive XML nodes, excessive depth, out-of-bounds dimensions, and path-op floods.
func parseSVG(xmlBytes []byte, dpi float64, limits ResourceLimits) (*parsedSVG, error) {
	if len(xmlBytes) > limits.MaxAssetBytes {
		return nil, newError(ErrLimitExceeded, "SVG input bytes exceeded limit")
	}
	if !utf8.Valid(xmlBytes) {
		return nil, newError(ErrRender, "SVG is not valid UTF-8")
	}

	maxDepth := limits.MaxNestingDepth
	if maxDepth > 64 {
		maxDepth = 64
	}
	maxNodes := limits.MaxSVGNodes
	if maxNodes <= 0 {
		return nil, newError(ErrLimitExceeded, "SVG XML node count exceeded limit")
	}

	dec := xml.NewDecoder(bytes.NewReader(xmlBytes))
	dec.Strict = true
	dec.Entity = map[string]string{} // disable custom XML entities

	var (
		depth        int
		nodeCount    int
		sawRoot      bool
		rootClosed   bool
		skipDepth    int
		rootAttrs    []xml.Attr
		commands     []svgDrawCmd
		remainingOps = limits.MaxPathOps
		stateStack   []svgPaintState
	)

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, newError(ErrRender, fmt.Sprintf("invalid SVG XML: %v", err))
		}

		switch t := tok.(type) {
		case xml.Directive:
			// Reject DOCTYPE / DTD declarations outright to prevent entity expansion.
			return nil, newError(ErrRender, "DTD directives are not permitted in SVG")
		case xml.StartElement:
			nodeCount++
			if nodeCount > maxNodes {
				return nil, newError(ErrLimitExceeded, "SVG XML node count exceeded limit")
			}
			depth++
			if depth > maxDepth {
				return nil, newError(ErrLimitExceeded, "SVG XML nesting depth exceeded limit")
			}
			tag := strings.ToLower(t.Name.Local)
			if rootClosed {
				return nil, newError(ErrRender, "unexpected trailing element after SVG root")
			}
			if !sawRoot {
				if tag != "svg" {
					return nil, newError(ErrRender, "SVG root element must be <svg>")
				}
				sawRoot = true
				rootAttrs = append([]xml.Attr(nil), t.Attr...)
				state := applySVGPaintAttrs(t.Attr, defaultSVGPaintState())
				if !pdfOperandsFinite(state.transform[:]...) || !pdfOperandsFinite(state.strokeWidth) {
					return nil, newError(ErrRender, "SVG drawing operands exceed PDF numeric range")
				}
				stateStack = append(stateStack, state)
				continue
			}

			if skipDepth > 0 {
				skipDepth++
				continue
			}

			switch tag {
			case "script", "foreignobject", "defs", "title", "desc", "metadata", "filter", "animate":
				skipDepth = 1
				continue
			}

			if len(stateStack) == 0 {
				return nil, newError(ErrRender, "unexpected SVG element outside root")
			}
			parentState := stateStack[len(stateStack)-1]
			state := applySVGPaintAttrs(t.Attr, parentState)
			if !pdfOperandsFinite(state.transform[:]...) || !pdfOperandsFinite(state.strokeWidth) {
				return nil, newError(ErrRender, "SVG drawing operands exceed PDF numeric range")
			}
			stateStack = append(stateStack, state)

			if err := handleSVGShape(tag, t.Attr, state, &commands, &remainingOps); err != nil {
				return nil, err
			}

		case xml.EndElement:
			depth--
			if skipDepth > 0 {
				skipDepth--
			} else if len(stateStack) > 0 {
				stateStack = stateStack[:len(stateStack)-1]
				if sawRoot && len(stateStack) == 0 {
					rootClosed = true
				}
			}
		case xml.CharData, xml.Comment, xml.ProcInst:
			nodeCount++
			if nodeCount > maxNodes {
				return nil, newError(ErrLimitExceeded, "SVG XML node count exceeded limit")
			}
		}
	}

	if !sawRoot {
		return nil, newError(ErrRender, "SVG document has no root element")
	}

	if dpi < 1 {
		dpi = 96
	}
	pxToPt := 72.0 / dpi

	var (
		hasVB   bool
		viewBox [4]float64
		hasW    bool
		attrW   float64
		hasH    bool
		attrH   float64
	)
	for _, a := range rootAttrs {
		switch strings.ToLower(a.Name.Local) {
		case "viewbox":
			vb, err := parseSVGViewBox(a.Value)
			if err != nil {
				return nil, err
			}
			viewBox = vb
			hasVB = true
		case "width":
			if w, ok := parseSVGLength(a.Value, pxToPt); ok {
				attrW = w
				hasW = true
			}
		case "height":
			if h, ok := parseSVGLength(a.Value, pxToPt); ok {
				attrH = h
				hasH = true
			}
		}
	}

	var widthPt, heightPt float64
	switch {
	case hasW && hasH && hasVB:
		widthPt, heightPt = attrW, attrH
	case hasW && hasH && !hasVB:
		widthPt, heightPt = attrW, attrH
		viewBox = [4]float64{0, 0, attrW / pxToPt, attrH / pxToPt}
	case hasW && !hasH && hasVB:
		widthPt = attrW
		if viewBox[2] > 0 {
			heightPt = attrW * viewBox[3] / viewBox[2]
		} else {
			heightPt = attrW
		}
	case !hasW && hasH && hasVB:
		heightPt = attrH
		if viewBox[3] > 0 {
			widthPt = attrH * viewBox[2] / viewBox[3]
		} else {
			widthPt = attrH
		}
	case !hasW && !hasH && hasVB:
		widthPt = viewBox[2] * pxToPt
		heightPt = viewBox[3] * pxToPt
	case hasW && !hasH && !hasVB:
		widthPt, heightPt = attrW, attrW
		viewBox = [4]float64{0, 0, attrW / pxToPt, attrW / pxToPt}
	case !hasW && hasH && !hasVB:
		widthPt, heightPt = attrH, attrH
		viewBox = [4]float64{0, 0, attrH / pxToPt, attrH / pxToPt}
	default:
		widthPt = 300.0 * pxToPt
		heightPt = 150.0 * pxToPt
		viewBox = [4]float64{0, 0, 300.0, 150.0}
	}

	maxDim := float64(limits.MaxSVGDim)
	for _, dim := range []float64{widthPt, heightPt, viewBox[2], viewBox[3]} {
		if math.IsNaN(dim) || math.IsInf(dim, 0) || dim <= 0 || dim > maxDim {
			return nil, newError(ErrLimitExceeded, "SVG dimensions or viewBox outside allowed bounds")
		}
	}
	if math.IsNaN(viewBox[0]) || math.IsInf(viewBox[0], 0) || math.Abs(viewBox[0]) > maxDim ||
		math.IsNaN(viewBox[1]) || math.IsInf(viewBox[1], 0) || math.Abs(viewBox[1]) > maxDim {
		return nil, newError(ErrLimitExceeded, "SVG dimensions or viewBox outside allowed bounds")
	}

	return &parsedSVG{
		widthPt:  widthPt,
		heightPt: heightPt,
		viewBox:  viewBox,
		commands: commands,
		pathOps:  limits.MaxPathOps - remainingOps,
	}, nil
}

func svgAttr(attrs []xml.Attr, name string) (string, bool) {
	for _, a := range attrs {
		if strings.EqualFold(a.Name.Local, name) {
			return a.Value, true
		}
	}
	return "", false
}

func svgAttrFloat(attrs []xml.Attr, name string) (float64, bool) {
	raw, ok := svgAttr(attrs, name)
	if !ok {
		return 0, false
	}
	trimmed := strings.TrimSuffix(strings.TrimSpace(raw), "px")
	v, err := strconv.ParseFloat(strings.TrimSpace(trimmed), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func handleSVGShape(tag string, attrs []xml.Attr, state svgPaintState, commands *[]svgDrawCmd, remaining *int) error {
	switch tag {
	case "rect":
		x, _ := svgAttrFloat(attrs, "x")
		y, _ := svgAttrFloat(attrs, "y")
		w, _ := svgAttrFloat(attrs, "width")
		h, _ := svgAttrFloat(attrs, "height")
		if w > 0 && h > 0 {
			ops := []pathOp{
				{kind: pathMoveTo, coords: [6]float64{x, y}},
				{kind: pathLineTo, coords: [6]float64{x + w, y}},
				{kind: pathLineTo, coords: [6]float64{x + w, y + h}},
				{kind: pathLineTo, coords: [6]float64{x, y + h}},
				{kind: pathClose},
			}
			return pushSVGShape(state, ops, commands, remaining)
		}
	case "circle":
		cx, _ := svgAttrFloat(attrs, "cx")
		cy, _ := svgAttrFloat(attrs, "cy")
		r, _ := svgAttrFloat(attrs, "r")
		if r > 0 {
			return pushSVGShape(state, ellipsePathOps(cx, cy, r, r), commands, remaining)
		}
	case "ellipse":
		cx, _ := svgAttrFloat(attrs, "cx")
		cy, _ := svgAttrFloat(attrs, "cy")
		rx, _ := svgAttrFloat(attrs, "rx")
		ry, _ := svgAttrFloat(attrs, "ry")
		if rx > 0 && ry > 0 {
			return pushSVGShape(state, ellipsePathOps(cx, cy, rx, ry), commands, remaining)
		}
	case "line":
		x1, _ := svgAttrFloat(attrs, "x1")
		y1, _ := svgAttrFloat(attrs, "y1")
		x2, _ := svgAttrFloat(attrs, "x2")
		y2, _ := svgAttrFloat(attrs, "y2")
		lineState := state
		lineState.hasFill = false
		ops := []pathOp{
			{kind: pathMoveTo, coords: [6]float64{x1, y1}},
			{kind: pathLineTo, coords: [6]float64{x2, y2}},
		}
		return pushSVGShape(lineState, ops, commands, remaining)
	case "polyline", "polygon":
		if pts, ok := svgAttr(attrs, "points"); ok {
			nums := parseSVGNumberList(pts, (*remaining)*2+2)
			if len(nums)/2 > *remaining {
				return newError(ErrLimitExceeded, "SVG path operation count exceeded limit")
			}
			if len(nums) >= 4 {
				ops := make([]pathOp, 0, len(nums)/2+1)
				ops = append(ops, pathOp{kind: pathMoveTo, coords: [6]float64{nums[0], nums[1]}})
				for i := 2; i+1 < len(nums); i += 2 {
					ops = append(ops, pathOp{kind: pathLineTo, coords: [6]float64{nums[i], nums[i+1]}})
				}
				if tag == "polygon" {
					ops = append(ops, pathOp{kind: pathClose})
				}
				return pushSVGShape(state, ops, commands, remaining)
			}
		}
	case "path":
		if d, ok := svgAttr(attrs, "d"); ok {
			ops, err := parseSVGPath(d, *remaining)
			if err != nil {
				return err
			}
			if len(ops) > 0 {
				return pushSVGShape(state, ops, commands, remaining)
			}
		}
	}
	return nil
}

func pushSVGShape(state svgPaintState, ops []pathOp, commands *[]svgDrawCmd, remaining *int) error {
	if len(ops) > *remaining {
		return newError(ErrLimitExceeded, "SVG path operation count exceeded limit")
	}
	*remaining -= len(ops)
	for _, op := range ops {
		switch op.kind {
		case pathMoveTo, pathLineTo:
			if !pdfOperandsFinite(op.coords[0], op.coords[1]) {
				return newError(ErrRender, "SVG drawing operands exceed PDF numeric range")
			}
		case pathCubicTo:
			if !pdfOperandsFinite(op.coords[:]...) {
				return newError(ErrRender, "SVG drawing operands exceed PDF numeric range")
			}
		}
	}
	if state.hasFill || (state.hasStroke && state.strokeWidth > 0) {
		*commands = append(*commands, svgDrawCmd{
			transform:   state.transform,
			ops:         ops,
			hasFill:     state.hasFill,
			fill:        state.fill,
			hasStroke:   state.hasStroke,
			stroke:      state.stroke,
			strokeWidth: state.strokeWidth,
		})
	}
	return nil
}

func ellipsePathOps(cx, cy, rx, ry float64) []pathOp {
	const k = 0.5522847498307936
	kx := rx * k
	ky := ry * k
	return []pathOp{
		{kind: pathMoveTo, coords: [6]float64{cx + rx, cy}},
		{kind: pathCubicTo, coords: [6]float64{cx + rx, cy + ky, cx + kx, cy + ry, cx, cy + ry}},
		{kind: pathCubicTo, coords: [6]float64{cx - kx, cy + ry, cx - rx, cy + ky, cx - rx, cy}},
		{kind: pathCubicTo, coords: [6]float64{cx - rx, cy - ky, cx - kx, cy - ry, cx, cy - ry}},
		{kind: pathCubicTo, coords: [6]float64{cx + kx, cy - ry, cx + rx, cy - ky, cx + rx, cy}},
		{kind: pathClose},
	}
}

func applySVGPaintAttrs(attrs []xml.Attr, state svgPaintState) svgPaintState {
	if t, ok := svgAttr(attrs, "transform"); ok {
		state.transform = state.transform.multiply(parseSVGTransform(t))
	}
	if fill, ok := svgAttr(attrs, "fill"); ok {
		applySVGPaintProp("fill", fill, &state)
	}
	if stroke, ok := svgAttr(attrs, "stroke"); ok {
		applySVGPaintProp("stroke", stroke, &state)
	}
	if sw, ok := svgAttr(attrs, "stroke-width"); ok {
		applySVGPaintProp("stroke-width", sw, &state)
	}
	if style, ok := svgAttr(attrs, "style"); ok {
		for _, decl := range strings.Split(style, ";") {
			if k, v, ok := strings.Cut(decl, ":"); ok {
				applySVGPaintProp(strings.TrimSpace(k), strings.TrimSpace(v), &state)
			}
		}
	}
	return state
}

func applySVGPaintProp(prop, val string, state *svgPaintState) {
	switch strings.ToLower(prop) {
	case "fill":
		if strings.EqualFold(val, "none") {
			state.hasFill = false
		} else if c, ok := parseCSSColor(val); ok {
			state.hasFill = true
			state.fill = c
		}
	case "stroke":
		if strings.EqualFold(val, "none") {
			state.hasStroke = false
		} else if c, ok := parseCSSColor(val); ok {
			state.hasStroke = true
			state.stroke = c
		}
	case "stroke-width":
		trimmed := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(val), "px"), "pt")
		if v, err := strconv.ParseFloat(strings.TrimSpace(trimmed), 64); err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 {
			state.strokeWidth = v
		}
	}
}

func parseSVGViewBox(s string) ([4]float64, error) {
	var vals [4]float64
	i := 0
	for k := 0; k < 4; k++ {
		v, ok := nextSVGNum(s, &i)
		if !ok {
			return vals, newError(ErrLimitExceeded, "invalid SVG viewBox dimensions")
		}
		vals[k] = v
	}
	if strings.TrimSpace(s[i:]) != "" {
		return vals, newError(ErrLimitExceeded, "invalid SVG viewBox dimensions")
	}
	return vals, nil
}

func parseSVGLength(s string, pxToPt float64) (float64, bool) {
	t := strings.TrimSpace(s)
	parseNum := func(raw string, mult float64) (float64, bool) {
		v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, false
		}
		return v * mult, true
	}
	switch {
	case strings.HasSuffix(t, "pt"):
		return parseNum(strings.TrimSuffix(t, "pt"), 1.0)
	case strings.HasSuffix(t, "px"):
		return parseNum(strings.TrimSuffix(t, "px"), pxToPt)
	case strings.HasSuffix(t, "in"):
		return parseNum(strings.TrimSuffix(t, "in"), 72.0)
	case strings.HasSuffix(t, "cm"):
		return parseNum(strings.TrimSuffix(t, "cm"), 72.0/2.54)
	case strings.HasSuffix(t, "mm"):
		return parseNum(strings.TrimSuffix(t, "mm"), 72.0/25.4)
	default:
		return parseNum(t, pxToPt)
	}
}

func parseSVGTransform(input string) transform2D {
	acc := identityTransform()
	rest := input
	for {
		open := strings.IndexByte(rest, '(')
		if open < 0 {
			break
		}
		name := strings.ToLower(strings.TrimSpace(rest[:open]))
		after := rest[open+1:]
		closeIdx := strings.IndexByte(after, ')')
		if closeIdx < 0 {
			break
		}
		args := parseSVGNumberList(after[:closeIdx], 7)
		next := identityTransform()
		switch name {
		case "translate":
			if len(args) >= 1 {
				tx := args[0]
				ty := 0.0
				if len(args) >= 2 {
					ty = args[1]
				}
				next = transform2D{1, 0, 0, 1, tx, ty}
			}
		case "scale":
			if len(args) >= 1 {
				sx := args[0]
				sy := sx
				if len(args) >= 2 {
					sy = args[1]
				}
				next = transform2D{sx, 0, 0, sy, 0, 0}
			}
		case "rotate":
			if len(args) >= 1 {
				rad := args[0] * math.Pi / 180.0
				sin, cos := math.Sin(rad), math.Cos(rad)
				rot := transform2D{cos, sin, -sin, cos, 0, 0}
				if len(args) >= 3 {
					cx, cy := args[1], args[2]
					next = transform2D{1, 0, 0, 1, cx, cy}.multiply(rot).multiply(transform2D{1, 0, 0, 1, -cx, -cy})
				} else {
					next = rot
				}
			}
		case "matrix":
			if len(args) >= 6 {
				next = transform2D{args[0], args[1], args[2], args[3], args[4], args[5]}
			}
		}
		acc = acc.multiply(next)
		rest = after[closeIdx+1:]
	}
	return acc
}

func parseSVGNumberList(s string, maxNumbers int) []float64 {
	var out []float64
	i := 0
	for i < len(s) && len(out) < maxNumbers {
		v, ok := nextSVGNum(s, &i)
		if !ok {
			if i < len(s) {
				i++
				continue
			}
			break
		}
		out = append(out, v)
	}
	return out
}

func nextSVGNum(s string, idx *int) (float64, bool) {
	i := *idx
	for i < len(s) && (isASCIIWhitespace(s[i]) || s[i] == ',') {
		i++
	}
	if i >= len(s) {
		*idx = i
		return 0, false
	}
	start := i
	if s[i] == '+' || s[i] == '-' {
		i++
	}
	sawDigit := false
	sawDot := false
	for i < len(s) {
		b := s[i]
		if b >= '0' && b <= '9' {
			sawDigit = true
			i++
		} else if b == '.' && !sawDot {
			sawDot = true
			i++
		} else if (b == 'e' || b == 'E') && sawDigit {
			i++
			if i < len(s) && (s[i] == '+' || s[i] == '-') {
				i++
			}
		} else {
			break
		}
	}
	if !sawDigit || i == start {
		*idx = start
		return 0, false
	}
	v, err := strconv.ParseFloat(s[start:i], 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		*idx = i
		return 0, false
	}
	*idx = i
	return v, true
}

func parseSVGPath(d string, maxOps int) ([]pathOp, error) {
	var ops []pathOp
	emit := func(op pathOp) error {
		if len(ops) >= maxOps {
			return newError(ErrLimitExceeded, "SVG path operation count exceeded limit")
		}
		ops = append(ops, op)
		return nil
	}
	i := 0
	var cx, cy, sx, sy float64
	hasLastCtrl := false
	var lastCtrlX, lastCtrlY float64
	cmd := byte('M')

	for i < len(d) {
		for i < len(d) && (isASCIIWhitespace(d[i]) || d[i] == ',') {
			i++
		}
		if i >= len(d) {
			break
		}
		start := i
		if (d[i] >= 'A' && d[i] <= 'Z') || (d[i] >= 'a' && d[i] <= 'z') {
			cmd = d[i]
			i++
		}
		switch cmd {
		case 'Z', 'z':
			if i == start {
				return ops, nil
			}
			if err := emit(pathOp{kind: pathClose}); err != nil {
				return nil, err
			}
			cx, cy = sx, sy
			hasLastCtrl = false
		case 'M', 'm':
			x, ok1 := nextSVGNum(d, &i)
			y, ok2 := nextSVGNum(d, &i)
			if !ok1 || !ok2 {
				return ops, nil
			}
			nx, ny := x, y
			if cmd == 'm' {
				nx, ny = cx+x, cy+y
			}
			if err := emit(pathOp{kind: pathMoveTo, coords: [6]float64{nx, ny}}); err != nil {
				return nil, err
			}
			cx, cy = nx, ny
			sx, sy = nx, ny
			hasLastCtrl = false
			if cmd == 'm' {
				cmd = 'l'
			} else {
				cmd = 'L'
			}
		case 'L', 'l':
			x, ok1 := nextSVGNum(d, &i)
			y, ok2 := nextSVGNum(d, &i)
			if !ok1 || !ok2 {
				return ops, nil
			}
			nx, ny := x, y
			if cmd == 'l' {
				nx, ny = cx+x, cy+y
			}
			if err := emit(pathOp{kind: pathLineTo, coords: [6]float64{nx, ny}}); err != nil {
				return nil, err
			}
			cx, cy = nx, ny
			hasLastCtrl = false
		case 'H', 'h':
			x, ok := nextSVGNum(d, &i)
			if !ok {
				return ops, nil
			}
			nx := x
			if cmd == 'h' {
				nx = cx + x
			}
			if err := emit(pathOp{kind: pathLineTo, coords: [6]float64{nx, cy}}); err != nil {
				return nil, err
			}
			cx = nx
			hasLastCtrl = false
		case 'V', 'v':
			y, ok := nextSVGNum(d, &i)
			if !ok {
				return ops, nil
			}
			ny := y
			if cmd == 'v' {
				ny = cy + y
			}
			if err := emit(pathOp{kind: pathLineTo, coords: [6]float64{cx, ny}}); err != nil {
				return nil, err
			}
			cy = ny
			hasLastCtrl = false
		case 'C', 'c':
			x1, ok1 := nextSVGNum(d, &i)
			y1, ok2 := nextSVGNum(d, &i)
			x2, ok3 := nextSVGNum(d, &i)
			y2, ok4 := nextSVGNum(d, &i)
			x, ok5 := nextSVGNum(d, &i)
			y, ok6 := nextSVGNum(d, &i)
			if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 {
				return ops, nil
			}
			if cmd == 'c' {
				x1, y1, x2, y2, x, y = cx+x1, cy+y1, cx+x2, cy+y2, cx+x, cy+y
			}
			if err := emit(pathOp{kind: pathCubicTo, coords: [6]float64{x1, y1, x2, y2, x, y}}); err != nil {
				return nil, err
			}
			lastCtrlX, lastCtrlY, hasLastCtrl = x2, y2, true
			cx, cy = x, y
		case 'S', 's':
			x2, ok1 := nextSVGNum(d, &i)
			y2, ok2 := nextSVGNum(d, &i)
			x, ok3 := nextSVGNum(d, &i)
			y, ok4 := nextSVGNum(d, &i)
			if !ok1 || !ok2 || !ok3 || !ok4 {
				return ops, nil
			}
			x1, y1 := cx, cy
			if hasLastCtrl {
				x1, y1 = 2*cx-lastCtrlX, 2*cy-lastCtrlY
			}
			if cmd == 's' {
				x2, y2, x, y = cx+x2, cy+y2, cx+x, cy+y
			}
			if err := emit(pathOp{kind: pathCubicTo, coords: [6]float64{x1, y1, x2, y2, x, y}}); err != nil {
				return nil, err
			}
			lastCtrlX, lastCtrlY, hasLastCtrl = x2, y2, true
			cx, cy = x, y
		case 'Q', 'q':
			qx, ok1 := nextSVGNum(d, &i)
			qy, ok2 := nextSVGNum(d, &i)
			ax, ok3 := nextSVGNum(d, &i)
			ay, ok4 := nextSVGNum(d, &i)
			if !ok1 || !ok2 || !ok3 || !ok4 {
				return ops, nil
			}
			if cmd == 'q' {
				qx, qy, ax, ay = cx+qx, cy+qy, cx+ax, cy+ay
			}
			c1x := cx + (2.0/3.0)*(qx-cx)
			c1y := cy + (2.0/3.0)*(qy-cy)
			c2x := ax + (2.0/3.0)*(qx-ax)
			c2y := ay + (2.0/3.0)*(qy-ay)
			if err := emit(pathOp{kind: pathCubicTo, coords: [6]float64{c1x, c1y, c2x, c2y, ax, ay}}); err != nil {
				return nil, err
			}
			lastCtrlX, lastCtrlY, hasLastCtrl = qx, qy, true
			cx, cy = ax, ay
		case 'T', 't':
			ax, ok1 := nextSVGNum(d, &i)
			ay, ok2 := nextSVGNum(d, &i)
			if !ok1 || !ok2 {
				return ops, nil
			}
			qx, qy := cx, cy
			if hasLastCtrl {
				qx, qy = 2*cx-lastCtrlX, 2*cy-lastCtrlY
			}
			if cmd == 't' {
				ax, ay = cx+ax, cy+ay
			}
			c1x := cx + (2.0/3.0)*(qx-cx)
			c1y := cy + (2.0/3.0)*(qy-cy)
			c2x := ax + (2.0/3.0)*(qx-ax)
			c2y := ay + (2.0/3.0)*(qy-ay)
			if err := emit(pathOp{kind: pathCubicTo, coords: [6]float64{c1x, c1y, c2x, c2y, ax, ay}}); err != nil {
				return nil, err
			}
			lastCtrlX, lastCtrlY, hasLastCtrl = qx, qy, true
			cx, cy = ax, ay
		case 'A', 'a':
			_, ok1 := nextSVGNum(d, &i)
			_, ok2 := nextSVGNum(d, &i)
			_, ok3 := nextSVGNum(d, &i)
			_, ok4 := nextSVGNum(d, &i)
			_, ok5 := nextSVGNum(d, &i)
			ax, ok6 := nextSVGNum(d, &i)
			ay, ok7 := nextSVGNum(d, &i)
			if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 || !ok7 {
				return ops, nil
			}
			if cmd == 'a' {
				ax, ay = cx+ax, cy+ay
			}
			if err := emit(pathOp{kind: pathLineTo, coords: [6]float64{ax, ay}}); err != nil {
				return nil, err
			}
			cx, cy = ax, ay
			hasLastCtrl = false
		default:
			return ops, nil
		}
		if i <= start {
			break
		}
	}
	return ops, nil
}

func isASCIIWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n' || b == '\f'
}
