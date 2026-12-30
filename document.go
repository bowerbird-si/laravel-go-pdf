package pdf

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

// RenderResult holds the complete rendered PDF bytes, page summary, and diagnostics.
type RenderResult struct {
	// Bytes holds the complete ISO 32000-1 PDF 1.7 document.
	Bytes []byte
	// PageCount is the number of rendered pages.
	PageCount int
	// MediaBoxes holds the MediaBox rectangle (in PostScript points) for each page in order.
	MediaBoxes []PaperRect
	// Diagnostics holds recoverable warnings collected during this render.
	Diagnostics []Diagnostic
}

// Document is a framework-free HTML-to-PDF document builder and renderer.
//
// PHP equivalent: the core rendering lifecycle of Barryvdh\DomPDF\PDF without
// Laravel views, storage disks, or HTTP responses.
type Document struct {
	protection          *protection
	protectionErr       error
	hasSource           bool
	sourceHTML          string
	options             EngineOptions
	appDefaultOptions   EngineOptions
	base                BaseContext
	explicitProtocol    string
	hasExplicitProtocol bool
	explicitHost        string
	hasExplicitHost     bool
	explicitBasePath    string
	hasExplicitBase     bool
	fontDirCache        fontDirectoryCache
	hasExplicitPaper    bool
	explicitPaper       PaperSize
	explicitOrient      Orientation
	info                DocumentInfo
	resolver            ResourceResolver
	laidOut             *laidOutDocument
	effectiveInfo       *DocumentInfo
	lastDiagnostics     []Diagnostic
	hasCachedOutput     bool
	cachedOpts          OutputOptions
	cachedOutput        []byte
}

// NewDocument creates an empty [Document] with core engine defaults
// (US Letter paper, 96 DPI, serif, screen media, remote disabled, empty chroot).
func NewDocument() *Document {
	return NewDocumentWithOptions(DefaultEngineOptions())
}

// NewDocumentWithOptions creates an empty [Document] with the supplied
// application default [EngineOptions]. These defaults also serve as the base
// when [Document.SetOptions] is called with mergeWithDefaults = true.
func NewDocumentWithOptions(options EngineOptions) *Document {
	return &Document{
		options:           options.Clone(),
		appDefaultOptions: options.Clone(),
		resolver:          LocalResourceResolver{},
	}
}

// SetResolver replaces the [ResourceResolver] used for local files, stylesheets, images, and fonts.
func (d *Document) SetResolver(resolver ResourceResolver) *Document {
	if resolver == nil {
		resolver = LocalResourceResolver{}
	}
	d.resolver = resolver
	d.invalidate()
	return d
}

func (d *Document) resetInferredBase() {
	if d.hasExplicitProtocol {
		d.base.Protocol = d.explicitProtocol
	} else {
		d.base.Protocol = ""
	}
	if d.hasExplicitHost {
		d.base.Host = d.explicitHost
	} else {
		d.base.Host = ""
	}
	if d.hasExplicitBase {
		d.base.Path = d.explicitBasePath
	} else {
		d.base.Path = ""
	}
}

// LoadHTML loads UTF-8 HTML text, replacing any previous source.
//
// PHP equivalent: Pdf::loadHTML.
func (d *Document) LoadHTML(html string) *Document {
	d.resetInferredBase()
	d.sourceHTML = html
	d.hasSource = true
	d.invalidate()
	return d
}

// LoadHTMLBytes decodes raw HTML bytes with an optional character encoding label
// (empty defaults to UTF-8), replacing any previous source.
// Rejects unknown encoding labels with [ErrUnsupportedEncoding].
//
// PHP equivalent: Pdf::loadHTML($str, $encoding).
func (d *Document) LoadHTMLBytes(data []byte, encoding string) error {
	decoded, err := decodeHTMLBytes(data, encoding, d.options.Limits.MaxHTMLBytes)
	if err != nil {
		return err
	}
	d.LoadHTML(decoded)
	return nil
}

// LoadFile loads an HTML file or permitted URL through the configured [ResourceResolver].
//
// Local files are subject to chroot confinement. When loaded from a local file,
// its parent directory becomes the default base path for relative references
// unless an explicit base path was already set via [Document.SetBasePath].
//
// PHP equivalent: Pdf::loadFile.
func (d *Document) LoadFile(reference string) error {
	explicitBase := BaseContext{HTTPContext: d.base.HTTPContext}
	if d.hasExplicitProtocol {
		explicitBase.Protocol = d.explicitProtocol
	}
	if d.hasExplicitHost {
		explicitBase.Host = d.explicitHost
	}
	if d.hasExplicitBase {
		explicitBase.Path = d.explicitBasePath
	}
	res, err := d.resolver.Resolve(reference, explicitBase, &d.options)
	if err != nil {
		return err
	}
	if len(res.Bytes) > d.options.Limits.MaxHTMLBytes {
		return newError(ErrLimitExceeded, fmt.Sprintf("HTML file size (%d bytes) exceeds limit of %d bytes", len(res.Bytes), d.options.Limits.MaxHTMLBytes))
	}
	if !utf8.Valid(res.Bytes) {
		return newError(ErrUnsupportedEncoding, "HTML file is not valid UTF-8")
	}
	d.LoadHTML(string(res.Bytes))
	if res.ResolvedPath != "" {
		if u, err := url.Parse(res.ResolvedPath); err == nil && (strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")) && u.Host != "" {
			if dirURL, err := u.Parse("."); err == nil {
				if !d.hasExplicitProtocol {
					d.base.Protocol = strings.ToLower(u.Scheme) + "://"
				}
				if !d.hasExplicitHost {
					d.base.Host = u.Host
				}
				if !d.hasExplicitBase {
					d.base.Path = dirURL.EscapedPath()
				}
			}
		} else if !d.hasExplicitBase {
			dir := filepath.Dir(res.ResolvedPath)
			if dir != "." {
				d.base.Path = dir
			}
		}
	}
	return nil
}

// SetPaper sets a named or custom paper size and orientation.
//
// PHP equivalent: Pdf::setPaper.
func (d *Document) SetPaper(paper PaperSize, orientation Orientation) *Document {
	d.hasExplicitPaper = true
	d.explicitPaper = paper
	d.explicitOrient = orientation
	d.invalidate()
	return d
}

// SetPaperNamed sets a case-insensitive named paper size (such as "a4") and orientation.
//
// PHP equivalent: Pdf::setPaper('a4', 'portrait').
func (d *Document) SetPaperNamed(name string, orientation Orientation) *Document {
	return d.SetPaper(NamedPaper(name), orientation)
}

// SetPaperRect validates and sets a custom [x1, y1, x2, y2] paper rectangle and orientation.
//
// PHP equivalent: Pdf::setPaper([$x1, $y1, $x2, $y2], $orientation).
func (d *Document) SetPaperRect(coords [4]float64, orientation Orientation) error {
	p, err := CustomPaper(coords)
	if err != nil {
		return err
	}
	d.SetPaper(p, orientation)
	return nil
}

// PaperSize returns the requested paper size (explicit override or default).
//
// PHP equivalent: Pdf::getPaperSize.
func (d *Document) PaperSize() PaperSize {
	if d.hasExplicitPaper {
		return d.explicitPaper
	}
	return d.options.DefaultPaperSize
}

// PaperOrientation returns the requested paper orientation.
//
// PHP equivalent: Pdf::getPaperOrientation.
func (d *Document) PaperOrientation() Orientation {
	if d.hasExplicitPaper {
		return d.explicitOrient
	}
	return d.options.DefaultPaperOrientation
}

// EffectivePaperRect returns the resolved API paper rectangle in PostScript points
// (before any CSS @page size override).
func (d *Document) EffectivePaperRect() PaperRect {
	return d.PaperSize().Resolve(d.PaperOrientation())
}

// SetBaseHost sets the base host used to resolve relative references.
//
// PHP equivalent: Pdf::setBaseHost.
func (d *Document) SetBaseHost(host string) *Document {
	d.explicitHost = host
	d.hasExplicitHost = true
	d.base.Host = host
	d.invalidate()
	return d
}

// BaseHost returns the configured base host (PHP: getBaseHost).
func (d *Document) BaseHost() string {
	return d.base.Host
}

// SetBasePath sets the base path used to resolve relative references.
//
// PHP equivalent: Pdf::setBasePath.
func (d *Document) SetBasePath(path string) *Document {
	d.explicitBasePath = path
	d.hasExplicitBase = true
	d.base.Path = path
	d.invalidate()
	return d
}

// BasePath returns the configured base path (PHP: getBasePath).
func (d *Document) BasePath() string {
	return d.base.Path
}

// SetProtocol sets the URL protocol used to resolve relative references.
//
// PHP equivalent: Pdf::setProtocol.
func (d *Document) SetProtocol(protocol string) *Document {
	d.explicitProtocol = protocol
	d.hasExplicitProtocol = true
	d.base.Protocol = protocol
	d.invalidate()
	return d
}

// Protocol returns the configured URL protocol (PHP: getProtocol).
func (d *Document) Protocol() string {
	return d.base.Protocol
}

// SetHTTPContext sets typed HTTP fetch settings (never enables remote fetching).
//
// PHP equivalent: Pdf::setHttpContext.
func (d *Document) SetHTTPContext(ctx HTTPContext) *Document {
	d.base.HTTPContext = ctx
	d.invalidate()
	return d
}

// HTTPContext returns the configured [HTTPContext] (PHP: getHttpContext).
func (d *Document) HTTPContext() HTTPContext {
	return d.base.HTTPContext
}

// BaseContext returns the current [BaseContext].
func (d *Document) BaseContext() BaseContext {
	return d.base
}

// SetOption patches a single named option key in place.
//
// PHP equivalent: Pdf::setOption.
func (d *Document) SetOption(key string, value any) error {
	if err := d.options.ApplyOption(key, value); err != nil {
		return err
	}
	d.invalidate()
	return nil
}

// SetOptions replaces options from engine defaults (mergeWithDefaults=false) or
// application defaults (mergeWithDefaults=true), then applies overrides.
// Prior per-document option overrides are discarded in either mode.
//
// PHP equivalent: Pdf::setOptions.
func (d *Document) SetOptions(overrides map[string]any, mergeWithDefaults bool) error {
	var next EngineOptions
	if mergeWithDefaults {
		next = d.appDefaultOptions.Clone()
	} else {
		next = DefaultEngineOptions()
	}
	if err := next.ApplyOptions(overrides); err != nil {
		return err
	}
	d.options = next
	d.invalidate()
	return nil
}

// Options returns a copy of the active [EngineOptions] (PHP: getOptions).
func (d *Document) Options() EngineOptions {
	return d.options.Clone()
}

// UpdateOptions invokes fn on the document's [EngineOptions] and invalidates cached output.
func (d *Document) UpdateOptions(fn func(*EngineOptions)) *Document {
	if fn != nil {
		fn(&d.options)
		d.invalidate()
	}
	return d
}

// RegisterFont registers an in-memory TrueType font face for embedding.
func (d *Document) RegisterFont(reg FontRegistration) *Document {
	reg.Data = slices.Clone(reg.Data)
	d.options.RegisteredFonts = append(d.options.RegisteredFonts, reg)
	d.invalidate()
	return d
}

// SetWarnings enables or disables escalating warnings into [ErrWarnings].
//
// PHP equivalent: Pdf::setWarnings.
func (d *Document) SetWarnings(show bool) *Document {
	d.options.ShowWarnings = show
	d.invalidate()
	return d
}

// SetOutline enables or disables opt-in heading-based PDF outline generation.
func (d *Document) SetOutline(enabled bool) *Document {
	d.options.EnableOutline = enabled
	d.invalidate()
	return d
}

// AddInfo sets one of the six standard PDF Info dictionary fields.
// If called after [Document.Render], overrides HTML-derived metadata for
// serialization without re-running layout.
//
// PHP equivalent: Pdf::addInfo.
func (d *Document) AddInfo(key, value string) error {
	if err := d.info.SetField(key, value); err != nil {
		return err
	}
	if d.effectiveInfo != nil {
		if err := d.effectiveInfo.SetField(key, value); err != nil {
			return err
		}
	}
	d.hasCachedOutput = false
	d.cachedOutput = nil
	return nil
}

// AddInfoMap merges multiple PDF Info fields atomically.
// If any key is unsupported, existing metadata and caches are left unchanged.
//
// PHP equivalent: Pdf::addInfo($array).
func (d *Document) AddInfoMap(fields map[string]string) error {
	nextInfo := d.info
	if err := nextInfo.MergeMap(fields); err != nil {
		return err
	}
	var nextEff *DocumentInfo
	if d.effectiveInfo != nil {
		effCopy := *d.effectiveInfo
		if err := effCopy.MergeMap(fields); err != nil {
			return err
		}
		nextEff = &effCopy
	}
	d.info = nextInfo
	if nextEff != nil {
		d.effectiveInfo = nextEff
	}
	d.hasCachedOutput = false
	d.cachedOutput = nil
	return nil
}

// Info returns the effective [DocumentInfo] metadata.
func (d *Document) Info() DocumentInfo {
	if d.effectiveInfo != nil {
		return *d.effectiveInfo
	}
	return d.info
}

// SetEncryption requests PDF 2.0 AES-256 revision 6 (PHP: Pdf::setEncryption).
// Supply distinct nonempty printable ASCII passwords of at most 127 bytes.
// For example, []string{"print", "copy"} grants low-resolution printing and copying.
// An invalid request blocks output until a valid request replaces it.
func (d *Document) SetEncryption(userPassword, ownerPassword string, permissions []string) error {
	d.hasCachedOutput = false
	d.cachedOutput = nil
	d.protection, d.protectionErr = protectionFor(userPassword, ownerPassword, permissions)
	return d.protectionErr
}

// Diagnostics returns a copy of the warnings recorded during the most recent render.
func (d *Document) Diagnostics() []Diagnostic {
	return slices.Clone(d.lastDiagnostics)
}

// Render explicitly parses, lays out, and prepares the loaded HTML document.
//
// PHP equivalent: Pdf::render.
func (d *Document) Render() error {
	if !d.hasSource {
		return newError(ErrNoSourceLoaded, "call LoadHTML, LoadHTMLBytes, or LoadFile before Render")
	}
	if err := d.options.Validate(); err != nil {
		return err
	}

	dom, err := parseHTML(d.sourceHTML, d.options.Limits, d.options.ConvertEntities)
	if err != nil {
		return err
	}

	htmlMeta, sheets := dom.extractHeadAssets()
	effInfo := d.info
	effInfo.ApplyHTMLMetadata(htmlMeta)

	budget := newResourceBudget(d.options.Limits)
	var diagnostics []Diagnostic

	ss, err := loadAuthorStylesheets(sheets, d.base, &d.options, d.resolver, budget, &diagnostics)
	if err != nil {
		return err
	}

	fonts := newFontRegistry()
	for _, reg := range d.options.RegisteredFonts {
		if err := fonts.registerFaceWithBudget(reg, budget, &diagnostics); err != nil {
			return err
		}
	}
	if err := d.fontDirCache.registerFonts(&d.options, fonts, budget, &diagnostics); err != nil {
		return err
	}
	for _, ff := range ss.fontFaces {
		if err := budget.chargeRequest(); err != nil {
			return err
		}
		res, err := d.resolver.Resolve(ff.srcURL, ff.base, &d.options)
		if err != nil {
			if errors.Is(err, ErrLimitExceeded) {
				return err
			}
			diagnostics = append(diagnostics, Diagnostic{
				Kind:    DiagnosticFont,
				Message: fmt.Sprintf("failed to load @font-face %q: %v", ff.srcURL, err),
			})
			continue
		}
		if err := budget.checkAssetSize(len(res.Bytes)); err != nil {
			return err
		}
		if err := fonts.registerRawWithBudget(ff.family, ff.bold, ff.italic, res.Bytes, budget, &diagnostics); err != nil {
			return err
		}
	}

	apiRect := d.EffectivePaperRect()
	laidOut, err := layoutDocument(dom, ss, apiRect, &d.options, d.base, d.resolver, fonts, budget, diagnostics)
	if err != nil {
		return err
	}

	d.lastDiagnostics = slices.Clone(laidOut.diagnostics)
	d.effectiveInfo = &effInfo
	d.laidOut = laidOut
	d.hasCachedOutput = false
	d.cachedOutput = nil

	if d.options.ShowWarnings && len(d.lastDiagnostics) > 0 {
		return warningsError(d.lastDiagnostics)
	}
	return nil
}

// Output renders on demand and returns the complete PDF bytes using the document's compression setting.
//
// PHP equivalent: Pdf::output.
func (d *Document) Output() ([]byte, error) {
	return d.OutputWithOptions(OutputOptions{Compress: d.options.Compress})
}

// OutputWithOptions renders on demand and returns the complete PDF bytes with explicit [OutputOptions].
//
// PHP equivalent: Pdf::output(['compress' => ...]).
func (d *Document) OutputWithOptions(outputOpts OutputOptions) ([]byte, error) {
	if d.protectionErr != nil {
		return nil, d.protectionErr
	}
	if d.laidOut == nil {
		if err := d.Render(); err != nil {
			return nil, err
		}
	} else if d.options.ShowWarnings && len(d.lastDiagnostics) > 0 {
		return nil, warningsError(d.lastDiagnostics)
	}

	if d.hasCachedOutput && d.cachedOpts == outputOpts {
		return slices.Clone(d.cachedOutput), nil
	}

	info := d.Info()
	data, err := writePDF(d.laidOut, info, d.options.EnableOutline, outputOpts, d.options.Limits.MaxOutputBytes, d.protection, d.options.EnableFontSubsetting)
	if err != nil {
		return nil, err
	}
	d.lastDiagnostics = slices.Clone(d.laidOut.diagnostics)
	if d.options.ShowWarnings && len(d.lastDiagnostics) > 0 {
		return nil, warningsError(d.lastDiagnostics)
	}

	d.hasCachedOutput = true
	d.cachedOpts = outputOpts
	d.cachedOutput = slices.Clone(data)
	return data, nil
}

// RenderResult renders on demand and returns a full [RenderResult] alongside the PDF bytes.
func (d *Document) RenderResult(outputOpts OutputOptions) (RenderResult, error) {
	data, err := d.OutputWithOptions(outputOpts)
	if err != nil {
		return RenderResult{}, err
	}
	boxes := make([]PaperRect, len(d.laidOut.pages))
	for i, p := range d.laidOut.pages {
		boxes[i] = p.style.mediaBox
	}
	return RenderResult{
		Bytes:       data,
		PageCount:   len(d.laidOut.pages),
		MediaBoxes:  boxes,
		Diagnostics: slices.Clone(d.lastDiagnostics),
	}, nil
}

func (d *Document) invalidate() {
	d.laidOut = nil
	d.effectiveInfo = nil
	d.lastDiagnostics = nil
	d.hasCachedOutput = false
	d.cachedOutput = nil
}
