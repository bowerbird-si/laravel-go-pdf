package pdf

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/text/encoding/htmlindex"
	"golang.org/x/text/transform"
)

type domNodeKind int

const (
	domDocument domNodeKind = iota
	domElement
	domText
	domComment
)

type domAttr struct {
	key   string
	value string
}

type domNode struct {
	parent   int
	depth    int
	children []int
	kind     domNodeKind
	tag      string // lowercased local tag name
	rawTag   string // original casing for SVG XML serialization
	attrs    []domAttr
	text     string
}

type authorSheet struct {
	inline bool
	value  string // inline CSS text or linked href
}

type domTree struct {
	nodes []domNode
}

func (d *domTree) root() int {
	return 0
}

func (d *domTree) tagName(id int) string {
	if id < 0 || id >= len(d.nodes) {
		return ""
	}
	if d.nodes[id].kind == domElement {
		return d.nodes[id].tag
	}
	return ""
}

func (d *domTree) attr(id int, name string) (string, bool) {
	if id < 0 || id >= len(d.nodes) || d.nodes[id].kind != domElement {
		return "", false
	}
	for _, a := range d.nodes[id].attrs {
		if strings.EqualFold(a.key, name) {
			return a.value, true
		}
	}
	return "", false
}

func (d *domTree) textContent(id int) string {
	var b strings.Builder
	d.collectText(id, &b)
	return b.String()
}

func (d *domTree) collectText(id int, b *strings.Builder) {
	n := &d.nodes[id]
	switch n.kind {
	case domText:
		b.WriteString(n.text)
	case domDocument, domElement:
		for _, child := range n.children {
			d.collectText(child, b)
		}
	}
}

func (d *domTree) serializeXML(id int) string {
	var b strings.Builder
	d.writeXML(id, &b)
	return b.String()
}

func (d *domTree) writeXML(id int, b *strings.Builder) {
	n := &d.nodes[id]
	switch n.kind {
	case domElement:
		name := n.rawTag
		if name == "" {
			name = n.tag
		}
		b.WriteByte('<')
		b.WriteString(name)
		for _, a := range n.attrs {
			b.WriteByte(' ')
			b.WriteString(a.key)
			b.WriteString(`="`)
			writeXMLEscaped(b, a.value, true)
			b.WriteByte('"')
		}
		if len(n.children) == 0 {
			b.WriteString("/>")
		} else {
			b.WriteByte('>')
			for _, child := range n.children {
				d.writeXML(child, b)
			}
			b.WriteString("</")
			b.WriteString(name)
			b.WriteByte('>')
		}
	case domText:
		writeXMLEscaped(b, n.text, false)
	case domDocument:
		for _, child := range n.children {
			d.writeXML(child, b)
		}
	}
}

func writeXMLEscaped(b *strings.Builder, s string, attr bool) {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			if attr {
				b.WriteString("&quot;")
			} else {
				b.WriteByte('"')
			}
		default:
			b.WriteByte(s[i])
		}
	}
}

func (d *domTree) extractHeadAssets() (DocumentInfo, []authorSheet) {
	var info DocumentInfo
	var sheets []authorSheet
	seenTitle := false

	stack := []int{d.root()}
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n := &d.nodes[id]
		if n.kind == domElement {
			switch n.tag {
			case "title":
				if !seenTitle {
					text := strings.TrimSpace(d.textContent(id))
					if text != "" {
						info.Title = text
						seenTitle = true
					}
				}
			case "meta":
				name, ok1 := d.attr(id, "name")
				content, ok2 := d.attr(id, "content")
				if ok1 && ok2 {
					val := strings.TrimSpace(content)
					if val != "" {
						switch strings.ToLower(strings.TrimSpace(name)) {
						case "author":
							info.Author = val
						case "description":
							info.Subject = val
						case "keywords":
							info.Keywords = val
						}
					}
				}
			case "style":
				sheets = append(sheets, authorSheet{inline: true, value: d.textContent(id)})
			case "link":
				if rel, ok := d.attr(id, "rel"); ok {
					isStylesheet := false
					for _, tok := range strings.Fields(rel) {
						if strings.EqualFold(tok, "stylesheet") {
							isStylesheet = true
							break
						}
					}
					if isStylesheet {
						if href, ok := d.attr(id, "href"); ok {
							h := strings.TrimSpace(href)
							if h != "" {
								sheets = append(sheets, authorSheet{inline: false, value: h})
							}
						}
					}
				}
			case "script", "noscript", "template":
				continue
			}
		}
		for i := len(n.children) - 1; i >= 0; i-- {
			stack = append(stack, n.children[i])
		}
	}
	return info, sheets
}

func (d *domTree) bodyOrRoot() int {
	stack := []int{d.root()}
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if d.tagName(id) == "body" {
			return id
		}
		children := d.nodes[id].children
		for i := len(children) - 1; i >= 0; i-- {
			stack = append(stack, children[i])
		}
	}
	return d.root()
}

func decodeHTMLBytes(data []byte, encodingLabel string, maxBytes int) (string, error) {
	if maxBytes <= 0 {
		return "", newError(ErrLimitExceeded, "HTML input size limit must be positive")
	}
	if len(data) > maxBytes {
		return "", newError(ErrLimitExceeded, fmt.Sprintf("HTML input size (%d bytes) exceeds limit of %d bytes", len(data), maxBytes))
	}
	label := strings.TrimSpace(encodingLabel)
	if label == "" {
		label = "utf-8"
	}
	enc, err := htmlindex.Get(label)
	if err != nil {
		return "", newError(ErrUnsupportedEncoding, fmt.Sprintf("unsupported encoding %q", label))
	}
	readLimit := int64(maxBytes)
	if readLimit < math.MaxInt64 {
		readLimit++
	}
	tr := transform.NewReader(bytes.NewReader(data), enc.NewDecoder())
	decoded, err := io.ReadAll(io.LimitReader(tr, readLimit))
	if err != nil {
		return "", wrapError(ErrUnsupportedEncoding, fmt.Sprintf("failed to decode input as %q", label), err)
	}
	if len(decoded) > maxBytes {
		return "", newError(ErrLimitExceeded, fmt.Sprintf("decoded HTML size exceeds limit of %d bytes", maxBytes))
	}
	return string(decoded), nil
}

func preprocessHTML(src string, convertEntities bool) string {
	if !convertEntities || (!strings.Contains(src, "&euro;") && !strings.Contains(src, "&pound;")) {
		return src
	}
	r := strings.NewReplacer("&euro;", "&#8364;", "&pound;", "&#163;")
	return r.Replace(src)
}

// parseHTML parses an HTML5 document into a bounded arena [domTree], enforcing
// byte, node count, attribute count, payload, and nesting depth quotas.
func parseHTML(src string, limits ResourceLimits, convertEntities bool) (*domTree, error) {
	if len(src) > limits.MaxHTMLBytes {
		return nil, newError(ErrLimitExceeded, fmt.Sprintf("HTML input size (%d bytes) exceeds limit of %d bytes", len(src), limits.MaxHTMLBytes))
	}
	if limits.MaxHTMLNodes <= 0 {
		return nil, newError(ErrLimitExceeded, "HTML node count exceeded limit")
	}

	prepared := preprocessHTML(src, convertEntities)

	// Preflight token scan to bound nesting depth, node count, attributes, and
	// payload BEFORE invoking golang.org/x/net/html's tree builder.
	prepared, err := preflightHTMLTokens(prepared, limits)
	if err != nil {
		return nil, err
	}

	rootNode, err := html.Parse(strings.NewReader(prepared))
	if err != nil {
		return nil, wrapError(ErrRender, "failed to parse HTML", err)
	}

	// Flatten into bounded arena while enforcing final tree depth, node count,
	// attributes per element, and combined text+attribute payload.
	maxDepth := limits.MaxNestingDepth
	if maxDepth > 256 {
		maxDepth = 256
	}
	tree := &domTree{
		nodes: make([]domNode, 0, 64),
	}
	tree.nodes = append(tree.nodes, domNode{
		parent: -1,
		depth:  0,
		kind:   domDocument,
	})
	payloadUsed := 0

	type frame struct {
		src      *html.Node
		parentID int
		depth    int
	}
	// Iterative traversal (no Go call-stack overflow on adversarial trees).
	stack := make([]frame, 0, 64)
	pushChildren := func(parent *html.Node, parentID, depth int) {
		var kids []*html.Node
		for c := parent.FirstChild; c != nil; c = c.NextSibling {
			kids = append(kids, c)
		}
		for i := len(kids) - 1; i >= 0; i-- {
			stack = append(stack, frame{src: kids[i], parentID: parentID, depth: depth})
		}
	}
	pushChildren(rootNode, 0, 0)

	for len(stack) > 0 {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]

		switch f.src.Type {
		case html.ElementNode:
			elemDepth := f.depth + 1
			if elemDepth > maxDepth {
				return nil, newError(ErrLimitExceeded, "HTML element nesting depth exceeded limit")
			}
			if len(f.src.Attr) > limits.MaxHTMLAttributes {
				return nil, newError(ErrLimitExceeded, "HTML per-element attribute count exceeded limit")
			}
			if len(tree.nodes) >= limits.MaxHTMLNodes {
				return nil, newError(ErrLimitExceeded, "HTML node count exceeded limit")
			}
			attrs := make([]domAttr, 0, len(f.src.Attr))
			for _, a := range f.src.Attr {
				add := len(a.Key) + len(a.Val)
				if add > limits.MaxHTMLPayloadBytes-payloadUsed {
					return nil, newError(ErrLimitExceeded, "HTML text and attribute payload exceeded limit")
				}
				payloadUsed += add
				attrs = append(attrs, domAttr{key: a.Key, value: a.Val})
			}
			id := len(tree.nodes)
			tree.nodes = append(tree.nodes, domNode{
				parent: f.parentID,
				depth:  elemDepth,
				kind:   domElement,
				tag:    strings.ToLower(f.src.Data),
				rawTag: f.src.Data,
				attrs:  attrs,
			})
			tree.nodes[f.parentID].children = append(tree.nodes[f.parentID].children, id)
			pushChildren(f.src, id, elemDepth)

		case html.TextNode:
			if len(f.src.Data) > limits.MaxHTMLPayloadBytes-payloadUsed {
				return nil, newError(ErrLimitExceeded, "HTML text and attribute payload exceeded limit")
			}
			payloadUsed += len(f.src.Data)
			// Coalesce adjacent text nodes just like html5ever.
			parentKids := tree.nodes[f.parentID].children
			if len(parentKids) > 0 {
				lastID := parentKids[len(parentKids)-1]
				if tree.nodes[lastID].kind == domText {
					tree.nodes[lastID].text += f.src.Data
					continue
				}
			}
			if len(tree.nodes) >= limits.MaxHTMLNodes {
				return nil, newError(ErrLimitExceeded, "HTML node count exceeded limit")
			}
			id := len(tree.nodes)
			tree.nodes = append(tree.nodes, domNode{
				parent: f.parentID,
				depth:  f.depth,
				kind:   domText,
				text:   f.src.Data,
			})
			tree.nodes[f.parentID].children = append(tree.nodes[f.parentID].children, id)

		case html.CommentNode:
			if len(tree.nodes) >= limits.MaxHTMLNodes {
				return nil, newError(ErrLimitExceeded, "HTML node count exceeded limit")
			}
			id := len(tree.nodes)
			tree.nodes = append(tree.nodes, domNode{
				parent: f.parentID,
				depth:  f.depth,
				kind:   domComment,
			})
			tree.nodes[f.parentID].children = append(tree.nodes[f.parentID].children, id)

		case html.DocumentNode:
			pushChildren(f.src, f.parentID, f.depth)
		}
	}

	return tree, nil
}

// preflightHTMLTokens scans raw HTML tokens to reject extreme node counts,
// nesting depth, attribute floods, and runaway payloads BEFORE building the DOM tree.
func preflightHTMLTokens(src string, limits ResourceLimits) (string, error) {
	// x/net/html drops a leading newline even when an ignored table tag
	// intervenes after pre or listing. Supply a disposable LF only there.
	var fixed strings.Builder
	var offset, start int
	var pre, ignored bool
	z := html.NewTokenizer(strings.NewReader(src))
	tokens := 0
	payload := 0
	lastWasText := false
	maxTokens := limits.MaxHTMLNodes
	maxDepth := limits.MaxNestingDepth
	if maxDepth > 256 {
		maxDepth = 256
	}
	// Track open elements with HTML5 void-element and common implicit-closure rules
	// so valid documents with unclosed <p>/<li>/<td> pass while adversarial nesting
	// fails before html.Parse builds its tree.
	openTags := make([]string, 0, 32)
	// Allow slight slack (+4) for explicit <html>/<head>/<body> differences; final arena enforces exact depth.
	preflightMaxDepth := maxDepth + 4

	for {
		tt := z.Next()
		pos := offset
		offset += len(z.Raw())
		switch tt {
		case html.ErrorToken:
			if start == 0 {
				return src, nil
			}
			fixed.WriteString(src[start:])
			return fixed.String(), nil
		case html.StartTagToken, html.SelfClosingTagToken:
			lastWasText = false
			tokens++
			if tokens > maxTokens {
				return "", newError(ErrLimitExceeded, "HTML node count exceeded limit")
			}
			rawTag, hasAttr := z.TagName()
			tag := strings.ToLower(string(rawTag))
			attrCount := 0
			for hasAttr {
				var k, v []byte
				k, v, hasAttr = z.TagAttr()
				attrCount++
				if attrCount > limits.MaxHTMLAttributes {
					return "", newError(ErrLimitExceeded, "HTML per-element attribute count exceeded limit")
				}
				add := len(k) + len(v)
				if add > limits.MaxHTMLPayloadBytes-payload {
					return "", newError(ErrLimitExceeded, "HTML text and attribute payload exceeded limit")
				}
				payload += add
			}
			// In HTML5, non-void HTML elements ignore self-closing syntax ("<div/>" opens "<div>"),
			// whereas foreign elements inside <svg> or <math> honor self-closing syntax.
			inForeign := false
			for _, open := range openTags {
				if open == "svg" || open == "math" {
					inForeign = true
					break
				}
			}
			switch tag {
			case "pre", "listing":
				pre, ignored = !inForeign && !slices.Contains(openTags, "table"), false
			case "caption", "col", "colgroup", "thead", "tbody", "tfoot", "tr", "td", "th":
				ignored = pre
			default:
				pre, ignored = false, false
			}
			shouldPush := !isHTMLVoidTag(tag) && (tt == html.StartTagToken || !inForeign)
			if shouldPush {
				openTags = applyHTMLImplicitClose(openTags, tag)
				openTags = append(openTags, tag)
				if len(openTags) > preflightMaxDepth {
					return "", newError(ErrLimitExceeded, "HTML element nesting depth exceeded limit")
				}
			}
		case html.EndTagToken:
			pre, ignored = false, false
			lastWasText = false
			rawTag, _ := z.TagName()
			tag := strings.ToLower(string(rawTag))
			for idx := len(openTags) - 1; idx >= 0; idx-- {
				if openTags[idx] == tag {
					openTags = openTags[:idx]
					break
				}
			}
		case html.TextToken:
			t := z.Text()
			if ignored && len(t) > 0 && t[0] == '\n' {
				fixed.WriteString(src[start:pos])
				fixed.WriteByte('\n')
				start = pos
			}
			pre, ignored = false, false
			if len(t) > limits.MaxHTMLPayloadBytes-payload {
				return "", newError(ErrLimitExceeded, "HTML text and attribute payload exceeded limit")
			}
			payload += len(t)
			if len(t) > 0 && !lastWasText {
				tokens++
				if tokens > maxTokens {
					return "", newError(ErrLimitExceeded, "HTML node count exceeded limit")
				}
				lastWasText = true
			}
		case html.DoctypeToken:
			pre, ignored = false, false
		case html.CommentToken:
			pre, ignored = false, false
			lastWasText = false
			tokens++
			if tokens > maxTokens {
				return "", newError(ErrLimitExceeded, "HTML node count exceeded limit")
			}
		}
	}
}

func isHTMLVoidTag(tag string) bool {
	switch tag {
	case "area", "base", "br", "col", "embed", "hr", "img", "input",
		"link", "meta", "param", "source", "track", "wbr":
		return true
	}
	return false
}

func applyHTMLImplicitClose(stack []string, nextTag string) []string {
	if len(stack) == 0 {
		return stack
	}
	top := stack[len(stack)-1]
	switch nextTag {
	case "p", "div", "section", "article", "aside", "nav", "header", "footer", "main",
		"h1", "h2", "h3", "h4", "h5", "h6", "ul", "ol", "table", "blockquote", "pre", "hr", "dl", "form":
		if top == "p" {
			return stack[:len(stack)-1]
		}
	case "li":
		if top == "li" {
			return stack[:len(stack)-1]
		}
	case "dt", "dd":
		if top == "dt" || top == "dd" {
			return stack[:len(stack)-1]
		}
	case "option":
		if top == "option" {
			return stack[:len(stack)-1]
		}
	case "td", "th":
		if top == "td" || top == "th" {
			return stack[:len(stack)-1]
		}
	case "tr":
		for len(stack) > 0 {
			t := stack[len(stack)-1]
			if t == "td" || t == "th" || t == "tr" {
				stack = stack[:len(stack)-1]
				continue
			}
			break
		}
		return stack
	case "thead", "tbody", "tfoot":
		for len(stack) > 0 {
			t := stack[len(stack)-1]
			if t == "td" || t == "th" || t == "tr" || t == "thead" || t == "tbody" || t == "tfoot" {
				stack = stack[:len(stack)-1]
				continue
			}
			break
		}
		return stack
	}
	return stack
}
