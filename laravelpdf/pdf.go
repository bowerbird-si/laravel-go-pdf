package laravelpdf

import (
	"context"
	"maps"
	"net/http"
	"os"
	"strconv"
	"strings"

	"go.laravel.com/storage"
	"go.laravel.com/view"
	"go.laravel.com/web"

	"github.com/bowerbird-si/laravel-go-pdf"
)

// ViewRenderer renders a named view template with merged data outside a booted Laravel app.
type ViewRenderer interface {
	RenderView(name string, data map[string]any) (string, error)
}

// Factory mints fresh, independent [*Pdf] documents sharing one immutable [Config].
// Factory is safe for concurrent use by multiple goroutines (any custom
// [Config.Resolver] must likewise be safe for concurrent calls); each minted [*Pdf]
// is request-local and must not be shared across goroutines without synchronization.
//
// PHP equivalent: resolving the dompdf.wrapper binding or calling methods on the Pdf facade.
type Factory struct {
	config Config
}

// NewFactory creates a [Factory] backed by cfg.
func NewFactory(cfg Config) *Factory {
	return &Factory{config: cfg.Clone()}
}

// Config returns a copy of the factory's [Config].
func (f *Factory) Config() Config {
	return f.config.Clone()
}

// Make creates a fresh, empty, independent [*Pdf] configured from f.
func (f *Factory) Make() *Pdf {
	return NewPdfWithConfig(f.config)
}

// LoadHTML creates a fresh [*Pdf] loaded with UTF-8 HTML.
func (f *Factory) LoadHTML(html string) *Pdf {
	p := f.Make()
	p.ReplaceHTML(html)
	return p
}

// LoadHTMLBytes creates a fresh [*Pdf] decoded from raw HTML bytes with an optional encoding label.
func (f *Factory) LoadHTMLBytes(data []byte, encoding string) (*Pdf, error) {
	p := f.Make()
	if err := p.ReplaceHTMLBytes(data, encoding); err != nil {
		return nil, err
	}
	return p, nil
}

// LoadFile creates a fresh [*Pdf] loaded from a confined local path or permitted URL.
func (f *Factory) LoadFile(path string) (*Pdf, error) {
	p := f.Make()
	if err := p.ReplaceFile(path); err != nil {
		return nil, err
	}
	return p, nil
}

// LoadView renders a registered Laravel view via [view.Render] and loads it into a fresh [*Pdf].
func (f *Factory) LoadView(ctx context.Context, name string, data any) (*Pdf, error) {
	p := f.Make()
	if err := p.ReplaceView(ctx, name, data); err != nil {
		return nil, err
	}
	return p, nil
}

// LoadViewWithMerge renders a registered Laravel view where data overrides mergeData.
func (f *Factory) LoadViewWithMerge(ctx context.Context, name string, data, mergeData map[string]any) (*Pdf, error) {
	p := f.Make()
	if err := p.ReplaceViewWithMerge(ctx, name, data, mergeData); err != nil {
		return nil, err
	}
	return p, nil
}

// LoadViewWithRenderer renders a view through a custom [ViewRenderer], merging mergeData under data.
func (f *Factory) LoadViewWithRenderer(name string, data, mergeData map[string]any, renderer ViewRenderer) (*Pdf, error) {
	p := f.Make()
	if err := p.ReplaceViewWithRenderer(name, data, mergeData, renderer); err != nil {
		return nil, err
	}
	return p, nil
}

// Pdf is the Laravel HTML-to-PDF document wrapper.
//
// PHP equivalent: Barryvdh\DomPDF\PDF.
type Pdf struct {
	doc       *pdf.Document
	config    Config
	configErr error
}

// NewPdf creates a fresh empty [*Pdf] with published Laravel defaults (A4 portrait, 96 DPI, offline).
func NewPdf() *Pdf {
	return NewPdfWithConfig(DefaultConfig())
}

// NewPdfWithConfig creates a fresh empty [*Pdf] configured from cfg.
// Invalid settings are deferred until ReplaceFile, Render, or Output; use
// [TryNewPdfWithConfig] to validate immediately.
func NewPdfWithConfig(cfg Config) *Pdf {
	opts, err := cfg.ToEngineOptions()
	if err != nil {
		return configuredPdf(cfg, pdf.DefaultEngineOptions(), err)
	}
	return configuredPdf(cfg, opts, nil)
}

// TryNewPdfWithConfig validates cfg immediately and returns a configured [*Pdf].
func TryNewPdfWithConfig(cfg Config) (*Pdf, error) {
	opts, err := cfg.ToEngineOptions()
	if err != nil {
		return nil, err
	}
	return configuredPdf(cfg, opts, nil), nil
}

func configuredPdf(cfg Config, opts pdf.EngineOptions, cfgErr error) *Pdf {
	doc := pdf.NewDocumentWithOptions(opts)
	if cfg.PublicPath != "" {
		doc.SetBasePath(cfg.PublicPath)
	}
	if cfg.Resolver != nil {
		doc.SetResolver(cfg.Resolver)
	}
	return &Pdf{
		doc:       doc,
		config:    cfg.Clone(),
		configErr: cfgErr,
	}
}

func (p *Pdf) checkConfig() error {
	return p.configErr
}

// ReplaceHTML replaces the document's HTML source (PHP: $pdf->loadHTML($html)).
func (p *Pdf) ReplaceHTML(html string) *Pdf {
	p.doc.LoadHTML(html)
	return p
}

// ReplaceHTMLBytes replaces the document's source from encoded HTML bytes (PHP: $pdf->loadHTML($bytes, $encoding)).
func (p *Pdf) ReplaceHTMLBytes(data []byte, encoding string) error {
	return p.doc.LoadHTMLBytes(data, encoding)
}

// ReplaceFile replaces the document's source from a confined local file or permitted URL (PHP: $pdf->loadFile($path)).
func (p *Pdf) ReplaceFile(path string) error {
	if err := p.checkConfig(); err != nil {
		return err
	}
	return p.doc.LoadFile(path)
}

// ReplaceView renders a registered Laravel view via [view.Render] and loads the HTML (PHP: $pdf->loadView).
func (p *Pdf) ReplaceView(ctx context.Context, name string, data any) error {
	rendered, err := view.Render(ctx, name, data)
	if err != nil {
		return &pdf.Error{Kind: pdf.ErrView, Message: err.Error(), Cause: err}
	}
	p.doc.LoadHTML(string(rendered))
	return nil
}

// ReplaceViewWithMerge merges mergeData under data and renders the named Laravel view.
func (p *Pdf) ReplaceViewWithMerge(ctx context.Context, name string, data, mergeData map[string]any) error {
	merged := mergeMaps(data, mergeData)
	return p.ReplaceView(ctx, name, merged)
}

// ReplaceViewWithRenderer renders a view with a custom [ViewRenderer], merging mergeData under data.
func (p *Pdf) ReplaceViewWithRenderer(name string, data, mergeData map[string]any, renderer ViewRenderer) error {
	if renderer == nil {
		return &pdf.Error{Kind: pdf.ErrView, Message: "view renderer is nil"}
	}
	merged := mergeMaps(data, mergeData)
	html, err := renderer.RenderView(name, merged)
	if err != nil {
		return &pdf.Error{Kind: pdf.ErrView, Message: err.Error(), Cause: err}
	}
	p.doc.LoadHTML(html)
	return nil
}

func mergeMaps(data, mergeData map[string]any) map[string]any {
	out := make(map[string]any, len(data)+len(mergeData))
	maps.Copy(out, mergeData)
	maps.Copy(out, data)
	return out
}

// SetPaper sets the paper size and orientation (PHP: $pdf->setPaper).
func (p *Pdf) SetPaper(paper pdf.PaperSize, orientation pdf.Orientation) *Pdf {
	p.doc.SetPaper(paper, orientation)
	return p
}

// SetPaperNamed sets a named paper size (such as "a4") and orientation.
func (p *Pdf) SetPaperNamed(name string, orientation pdf.Orientation) *Pdf {
	p.doc.SetPaperNamed(name, orientation)
	return p
}

// SetPaperRect validates and sets a custom [x1, y1, x2, y2] paper rectangle and orientation.
func (p *Pdf) SetPaperRect(coords [4]float64, orientation pdf.Orientation) error {
	return p.doc.SetPaperRect(coords, orientation)
}

// PaperSize returns the requested paper size (PHP: getPaperSize).
func (p *Pdf) PaperSize() pdf.PaperSize { return p.doc.PaperSize() }

// PaperOrientation returns the requested orientation (PHP: getPaperOrientation).
func (p *Pdf) PaperOrientation() pdf.Orientation { return p.doc.PaperOrientation() }

// EffectivePaperRect returns the resolved API paper rectangle before CSS @page overrides.
func (p *Pdf) EffectivePaperRect() pdf.PaperRect { return p.doc.EffectivePaperRect() }

// SetBaseHost sets the base host (PHP: setBaseHost).
func (p *Pdf) SetBaseHost(host string) *Pdf {
	p.doc.SetBaseHost(host)
	return p
}

// BaseHost returns the configured base host (PHP: getBaseHost).
func (p *Pdf) BaseHost() string { return p.doc.BaseHost() }

// SetBasePath sets the base path (PHP: setBasePath).
func (p *Pdf) SetBasePath(path string) *Pdf {
	p.doc.SetBasePath(path)
	return p
}

// BasePath returns the configured base path (PHP: getBasePath).
func (p *Pdf) BasePath() string { return p.doc.BasePath() }

// SetProtocol sets the base URL protocol (PHP: setProtocol).
func (p *Pdf) SetProtocol(protocol string) *Pdf {
	p.doc.SetProtocol(protocol)
	return p
}

// Protocol returns the configured protocol (PHP: getProtocol).
func (p *Pdf) Protocol() string { return p.doc.Protocol() }

// SetHTTPContext sets typed HTTP fetch settings (PHP: setHttpContext). Never enables remote fetching.
func (p *Pdf) SetHTTPContext(ctx pdf.HTTPContext) *Pdf {
	p.doc.SetHTTPContext(ctx)
	return p
}

// HTTPContext returns the configured HTTP fetch settings (PHP: getHttpContext).
func (p *Pdf) HTTPContext() pdf.HTTPContext { return p.doc.HTTPContext() }

// BaseContext returns the complete [pdf.BaseContext].
func (p *Pdf) BaseContext() pdf.BaseContext { return p.doc.BaseContext() }

// SetOption patches one named option key (PHP: $pdf->setOption).
func (p *Pdf) SetOption(key string, value any) error { return p.doc.SetOption(key, value) }

// SetOptions replaces options from engine defaults or Laravel app defaults (PHP: $pdf->setOptions).
func (p *Pdf) SetOptions(overrides map[string]any, mergeWithDefaults bool) error {
	return p.doc.SetOptions(overrides, mergeWithDefaults)
}

// Options returns a copy of the active [pdf.EngineOptions] (PHP: getOptions).
func (p *Pdf) Options() pdf.EngineOptions { return p.doc.Options() }

// UpdateOptions mutates [pdf.EngineOptions] directly and invalidates cached output.
func (p *Pdf) UpdateOptions(fn func(*pdf.EngineOptions)) *Pdf {
	p.doc.UpdateOptions(fn)
	return p
}

// RegisterFont registers an in-memory TrueType font face.
func (p *Pdf) RegisterFont(reg pdf.FontRegistration) *Pdf {
	p.doc.RegisterFont(reg)
	return p
}

// SetResolver replaces the document's [pdf.ResourceResolver].
func (p *Pdf) SetResolver(resolver pdf.ResourceResolver) *Pdf {
	p.doc.SetResolver(resolver)
	return p
}

// SetWarnings enables or disables escalating warnings to [pdf.ErrWarnings] (PHP: setWarnings).
func (p *Pdf) SetWarnings(show bool) *Pdf {
	p.doc.SetWarnings(show)
	return p
}

// SetOutline enables or disables opt-in heading bookmarks.
func (p *Pdf) SetOutline(enabled bool) *Pdf {
	p.doc.SetOutline(enabled)
	return p
}

// AddInfo sets a PDF Info dictionary field (PHP: addInfo).
func (p *Pdf) AddInfo(key, value string) error { return p.doc.AddInfo(key, value) }

// AddInfoMap merges multiple PDF Info dictionary fields (PHP: addInfo($array)).
func (p *Pdf) AddInfoMap(fields map[string]string) error { return p.doc.AddInfoMap(fields) }

// Info returns the effective [pdf.DocumentInfo].
func (p *Pdf) Info() pdf.DocumentInfo { return p.doc.Info() }

// SetEncryption is intentionally unsupported in v0.1 and always returns [pdf.ErrUnsupported] (PHP: setEncryption).
func (p *Pdf) SetEncryption(userPassword, ownerPassword string, permissions []string) error {
	return p.doc.SetEncryption(userPassword, ownerPassword, permissions)
}

// Render explicitly parses and lays out the document (PHP: render).
func (p *Pdf) Render() error {
	if err := p.checkConfig(); err != nil {
		return err
	}
	return p.doc.Render()
}

// Diagnostics returns recoverable warnings recorded by the most recent render.
func (p *Pdf) Diagnostics() []pdf.Diagnostic { return p.doc.Diagnostics() }

// Output renders on demand and returns the raw PDF 1.7 bytes (PHP: output).
func (p *Pdf) Output() ([]byte, error) {
	if err := p.checkConfig(); err != nil {
		return nil, err
	}
	return p.doc.Output()
}

// OutputWithOptions renders on demand with explicit [pdf.OutputOptions].
func (p *Pdf) OutputWithOptions(opts pdf.OutputOptions) ([]byte, error) {
	if err := p.checkConfig(); err != nil {
		return nil, err
	}
	return p.doc.OutputWithOptions(opts)
}

// RenderResult renders on demand and returns a full [pdf.RenderResult].
func (p *Pdf) RenderResult(opts pdf.OutputOptions) (pdf.RenderResult, error) {
	if err := p.checkConfig(); err != nil {
		return pdf.RenderResult{}, err
	}
	return p.doc.RenderResult(opts)
}

// Save writes the rendered PDF bytes to a local filesystem path and returns p for chaining.
//
// PHP equivalent: $pdf->save($filename).
func (p *Pdf) Save(path string) (*Pdf, error) {
	data, err := p.Output()
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return nil, &pdf.Error{Kind: pdf.ErrIO, Message: "failed writing PDF file", Cause: err}
	}
	return p, nil
}

// SaveContext writes the rendered PDF bytes to an explicit Laravel storage disk,
// the configured default [Config.Disk], or the local filesystem (matching PHP's
// precedence: explicit non-empty diskName -> config.Disk -> local file).
//
// PHP equivalent: $pdf->save($filename, $disk).
func (p *Pdf) SaveContext(ctx context.Context, path, diskName string) (*Pdf, error) {
	data, err := p.Output()
	if err != nil {
		return nil, err
	}
	effectiveDisk := strings.TrimSpace(diskName)
	if effectiveDisk == "" {
		effectiveDisk = strings.TrimSpace(p.config.Disk)
	}
	if effectiveDisk != "" {
		disk := storage.From(ctx).Disk(effectiveDisk)
		if err := disk.Put(ctx, path, data); err != nil {
			return nil, &pdf.Error{Kind: pdf.ErrIO, Message: "failed writing PDF to storage disk", Cause: err}
		}
		return p, nil
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return nil, &pdf.Error{Kind: pdf.ErrIO, Message: "failed writing PDF file", Cause: err}
	}
	return p, nil
}

// SaveToDisk writes the rendered PDF bytes directly to disk and returns p for chaining.
func (p *Pdf) SaveToDisk(ctx context.Context, disk *storage.Disk, path string) (*Pdf, error) {
	if disk == nil {
		return nil, &pdf.Error{Kind: pdf.ErrIO, Message: "storage disk is nil"}
	}
	data, err := p.Output()
	if err != nil {
		return nil, err
	}
	if err := disk.Put(ctx, path, data); err != nil {
		return nil, &pdf.Error{Kind: pdf.ErrIO, Message: "failed writing PDF to storage disk", Cause: err}
	}
	return p, nil
}

// Download builds an HTTP 200 attachment [*web.Response] with Content-Type
// application/pdf, RFC 6266 / RFC 8187 Content-Disposition, and exact Content-Length.
// Empty filename defaults to [pdf.DefaultFilename] ("document.pdf").
//
// PHP equivalent: $pdf->download($filename).
func (p *Pdf) Download(filename string) (*web.Response, error) {
	if filename == "" {
		filename = pdf.DefaultFilename
	}
	disp, err := pdf.ContentDisposition(pdf.DispositionAttachment, filename)
	if err != nil {
		return nil, err
	}
	data, err := p.Output()
	if err != nil {
		return nil, err
	}
	hdr := http.Header{}
	hdr.Set("Content-Type", "application/pdf")
	hdr.Set("Content-Disposition", disp)
	hdr.Set("Content-Length", strconv.Itoa(len(data)))
	return &web.Response{
		Status: http.StatusOK,
		Header: hdr,
		Body:   data,
	}, nil
}

// Stream builds an HTTP 200 inline [*web.Response] with Content-Type
// application/pdf and RFC 6266 / RFC 8187 Content-Disposition without setting
// an explicit Content-Length header. Empty filename defaults to [pdf.DefaultFilename].
//
// PHP equivalent: $pdf->stream($filename).
func (p *Pdf) Stream(filename string) (*web.Response, error) {
	if filename == "" {
		filename = pdf.DefaultFilename
	}
	disp, err := pdf.ContentDisposition(pdf.DispositionInline, filename)
	if err != nil {
		return nil, err
	}
	data, err := p.Output()
	if err != nil {
		return nil, err
	}
	hdr := http.Header{}
	hdr.Set("Content-Type", "application/pdf")
	hdr.Set("Content-Disposition", disp)
	return &web.Response{
		Status: http.StatusOK,
		Header: hdr,
		Body:   data,
	}, nil
}
