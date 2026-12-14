package pdf

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// MediaType selects the CSS media type evaluated for @media rules.
//
// PHP equivalent: options.default_media_type.
type MediaType string

const (
	// MediaScreen evaluates CSS screen media rules (the published PHP default).
	MediaScreen MediaType = "screen"

	// MediaPrint evaluates CSS print media rules.
	MediaPrint MediaType = "print"
)

// ParseMediaType parses "screen" or "print" case-insensitively.
func ParseMediaType(value string) (MediaType, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "screen":
		return MediaScreen, nil
	case "print":
		return MediaPrint, nil
	default:
		return "", newError(ErrInvalidConfig, fmt.Sprintf("unsupported media type %q; expected \"screen\" or \"print\"", value))
	}
}

// ResourceLimits bounds CPU, memory, and parser amplification during HTML parsing,
// CSS evaluation, SVG vector translation, image decoding, and PDF serialization.
type ResourceLimits struct {
	// MaxHTMLBytes caps source HTML input length in bytes. Default: 16 MiB.
	MaxHTMLBytes int
	// MaxNestingDepth caps DOM element nesting depth (hard ceiling: 256). Default: 128.
	MaxNestingDepth int
	// MaxPages caps output PDF page count. Default: 10,000.
	MaxPages int
	// MaxAssetBytes caps compressed size of any single asset in bytes. Default: 8 MiB.
	MaxAssetBytes int
	// MaxDecodedImageBytes caps aggregate decoded image and conversion memory. Default: 64 MiB.
	MaxDecodedImageBytes int
	// MaxAssetRequests caps external/local/data/stylesheet/font asset loads per document. Default: 128.
	MaxAssetRequests int
	// MaxHTMLNodes caps HTML arena nodes including parser-created nodes. Default: 100,000.
	MaxHTMLNodes int
	// MaxHTMLAttributes caps attributes on an individual HTML element. Default: 128.
	MaxHTMLAttributes int
	// MaxHTMLPayloadBytes caps combined bytes of HTML text and attribute names/values. Default: 16 MiB.
	MaxHTMLPayloadBytes int
	// MaxCSSBytes caps combined CSS source bytes across inline and external sheets. Default: 16 MiB.
	MaxCSSBytes int
	// MaxCSSRules caps combined CSS rules across inline and external sheets. Default: 10,000.
	MaxCSSRules int
	// MaxCSSDepth caps nested CSS blocks including nested @media rules (hard ceiling: 64). Default: 32.
	MaxCSSDepth int
	// MaxSVGNodes caps XML nodes in one SVG. Default: 50,000.
	MaxSVGNodes int
	// MaxSVGDim caps maximum SVG intrinsic width/height or viewBox dimension. Default: 100,000.
	MaxSVGDim int
	// MaxPathOps caps path operations across all shapes in one SVG. Default: 100,000.
	MaxPathOps int
	// MaxDrawOps caps drawing operations in a document, including placed SVG path ops. Default: 500,000.
	MaxDrawOps int
	// MaxOutputBytes caps laid-out text bytes, aggregate raw page streams, and final PDF bytes. Default: 64 MiB.
	MaxOutputBytes int
	// MaxFontDirEntries caps total directory entries inspected across configured FontDirs. Default: 128.
	MaxFontDirEntries int
	// MaxFontDirBytes caps aggregate bytes of loaded directory fonts. Default: 32 MiB.
	MaxFontDirBytes int
}

// DefaultResourceLimits returns the conservative default [ResourceLimits].
func DefaultResourceLimits() ResourceLimits {
	return ResourceLimits{
		MaxHTMLBytes:         16 * 1024 * 1024,
		MaxNestingDepth:      128,
		MaxPages:             10_000,
		MaxAssetBytes:        8 * 1024 * 1024,
		MaxDecodedImageBytes: 64 * 1024 * 1024,
		MaxAssetRequests:     128,
		MaxHTMLNodes:         100_000,
		MaxHTMLAttributes:    128,
		MaxHTMLPayloadBytes:  16 * 1024 * 1024,
		MaxCSSBytes:          16 * 1024 * 1024,
		MaxCSSRules:          10_000,
		MaxCSSDepth:          32,
		MaxSVGNodes:          50_000,
		MaxSVGDim:            100_000,
		MaxPathOps:           100_000,
		MaxDrawOps:           500_000,
		MaxOutputBytes:       64 * 1024 * 1024,
		MaxFontDirEntries:    128,
		MaxFontDirBytes:      32 * 1024 * 1024,
	}
}

// HTTPContext holds typed transport settings for permitted remote asset fetches.
//
// PHP equivalent: Pdf::setHttpContext. Changing HTTPContext never enables remote fetching.
type HTTPContext struct {
	// Timeout bounds an individual remote asset request when non-zero.
	Timeout time.Duration
	// MaxRedirects caps HTTP redirects (0 disables redirects, the default).
	MaxRedirects int
}

// HTTPContextWithTimeout returns an [HTTPContext] with the given timeout and redirects disabled.
func HTTPContextWithTimeout(d time.Duration) HTTPContext {
	return HTTPContext{Timeout: d, MaxRedirects: 0}
}

// BaseContext specifies URL and filesystem path context used to resolve relative references.
//
// PHP equivalent: setBaseHost, setBasePath, setProtocol, and setHttpContext.
// Setting these fields controls reference resolution only, never security permissions.
type BaseContext struct {
	// Protocol is the URL scheme prefix (for example "https://" or "file://").
	Protocol string
	// Host is the base hostname (for example "example.invalid").
	Host string
	// Path is the base path or local directory for resolving relative references.
	Path string
	// HTTPContext holds typed remote fetch settings (never enables remote fetching).
	HTTPContext HTTPContext
}

// FontRegistration registers an in-memory TrueType font face for Unicode PDF embedding.
type FontRegistration struct {
	// Family is the CSS font family name (matched case-insensitively).
	Family string
	// Bold marks this face as bold (font-weight >= 600).
	Bold bool
	// Italic marks this face as italic or oblique.
	Italic bool
	// Data holds the raw TrueType font bytes.
	Data []byte
}

// EngineOptions controls layout, typography, media evaluation, and security boundaries.
//
// [DefaultEngineOptions] mirrors the core engine defaults (US Letter paper, 96 DPI,
// serif, screen media, remote fetching disabled, empty chroot denying all local reads).
// The Laravel adapter applies its own application defaults (A4 paper) on top.
type EngineOptions struct {
	// DPI converts CSS px to PostScript points (72 / DPI). Default: 96.
	DPI float64
	// DefaultFont is the default CSS font family (options.default_font). Default: "serif".
	DefaultFont string
	// DefaultMediaType evaluates @media rules (options.default_media_type). Default: MediaScreen.
	DefaultMediaType MediaType
	// DefaultPaperSize is used when not overridden by SetPaper or @page size. Engine default: Letter.
	DefaultPaperSize PaperSize
	// DefaultPaperOrientation is the default page orientation. Default: OrientationPortrait.
	DefaultPaperOrientation Orientation
	// FontHeightRatio is the normal line-height multiplier (options.font_height_ratio). Default: 1.1.
	FontHeightRatio float64
	// EnableFontSubsetting is accepted for configuration compatibility; embeddable TrueType fonts are included in full.
	EnableFontSubsetting bool
	// ConvertEntities enables compatibility substitution for &euro; and &pound;. Default: true.
	ConvertEntities bool
	// EnableRemote opts into remote HTTP(S) validation (options.enable_remote / isRemoteEnabled). Default: false.
	EnableRemote bool
	// AllowedRemoteHosts is the case-insensitive exact host allowlist required for remote fetching.
	AllowedRemoteHosts []string
	// Chroot lists directory roots permitted for local reads. Empty denies all local reads.
	Chroot []string
	// FontDirs lists directories scanned for TrueType (.ttf) font files (options.font_dir).
	FontDirs []string
	// RegisteredFonts holds caller-supplied in-memory TrueType fonts.
	RegisteredFonts []FontRegistration
	// EnableOutline enables opt-in heading-based PDF outlines (bookmarks). Default: false.
	EnableOutline bool
	// ShowWarnings escalates recorded diagnostics to [ErrWarnings] (show_warnings / setWarnings). Default: false.
	ShowWarnings bool
	// Compress compresses PDF content streams with FlateDecode by default. Default: true.
	Compress bool
	// Limits holds the per-document resource quotas.
	Limits ResourceLimits
}

// DefaultEngineOptions returns the core engine defaults (US Letter, 96 DPI, serif, screen, offline).
func DefaultEngineOptions() EngineOptions {
	return EngineOptions{
		DPI:                     96.0,
		DefaultFont:             "serif",
		DefaultMediaType:        MediaScreen,
		DefaultPaperSize:        NamedPaper("letter"),
		DefaultPaperOrientation: OrientationPortrait,
		FontHeightRatio:         1.1,
		EnableFontSubsetting:    false,
		ConvertEntities:         true,
		EnableRemote:            false,
		EnableOutline:           false,
		ShowWarnings:            false,
		Compress:                true,
		Limits:                  DefaultResourceLimits(),
	}
}

// Clone returns a deep copy of o so mutations do not alias slices.
func (o EngineOptions) Clone() EngineOptions {
	cp := o
	cp.AllowedRemoteHosts = slices.Clone(o.AllowedRemoteHosts)
	cp.Chroot = slices.Clone(o.Chroot)
	cp.FontDirs = slices.Clone(o.FontDirs)
	if len(o.RegisteredFonts) > 0 {
		cp.RegisteredFonts = make([]FontRegistration, len(o.RegisteredFonts))
		for i, f := range o.RegisteredFonts {
			f.Data = slices.Clone(f.Data)
			cp.RegisteredFonts[i] = f
		}
	}
	return cp
}

// WithDefaults returns a copy of l where any zero-valued field is filled from
// [DefaultResourceLimits]. Negative fields are preserved so [ResourceLimits.Validate]
// rejects them explicitly.
func (l ResourceLimits) WithDefaults() ResourceLimits {
	d := DefaultResourceLimits()
	if l.MaxHTMLBytes == 0 {
		l.MaxHTMLBytes = d.MaxHTMLBytes
	}
	if l.MaxNestingDepth == 0 {
		l.MaxNestingDepth = d.MaxNestingDepth
	}
	if l.MaxPages == 0 {
		l.MaxPages = d.MaxPages
	}
	if l.MaxAssetBytes == 0 {
		l.MaxAssetBytes = d.MaxAssetBytes
	}
	if l.MaxDecodedImageBytes == 0 {
		l.MaxDecodedImageBytes = d.MaxDecodedImageBytes
	}
	if l.MaxAssetRequests == 0 {
		l.MaxAssetRequests = d.MaxAssetRequests
	}
	if l.MaxHTMLNodes == 0 {
		l.MaxHTMLNodes = d.MaxHTMLNodes
	}
	if l.MaxHTMLAttributes == 0 {
		l.MaxHTMLAttributes = d.MaxHTMLAttributes
	}
	if l.MaxHTMLPayloadBytes == 0 {
		l.MaxHTMLPayloadBytes = d.MaxHTMLPayloadBytes
	}
	if l.MaxCSSBytes == 0 {
		l.MaxCSSBytes = d.MaxCSSBytes
	}
	if l.MaxCSSRules == 0 {
		l.MaxCSSRules = d.MaxCSSRules
	}
	if l.MaxCSSDepth == 0 {
		l.MaxCSSDepth = d.MaxCSSDepth
	}
	if l.MaxSVGNodes == 0 {
		l.MaxSVGNodes = d.MaxSVGNodes
	}
	if l.MaxSVGDim == 0 {
		l.MaxSVGDim = d.MaxSVGDim
	}
	if l.MaxPathOps == 0 {
		l.MaxPathOps = d.MaxPathOps
	}
	if l.MaxDrawOps == 0 {
		l.MaxDrawOps = d.MaxDrawOps
	}
	if l.MaxOutputBytes == 0 {
		l.MaxOutputBytes = d.MaxOutputBytes
	}
	if l.MaxFontDirEntries == 0 {
		l.MaxFontDirEntries = d.MaxFontDirEntries
	}
	if l.MaxFontDirBytes == 0 {
		l.MaxFontDirBytes = d.MaxFontDirBytes
	}
	return l
}

// Validate checks that every quota field in l is strictly positive.
func (l ResourceLimits) Validate() error {
	checks := []struct {
		name string
		val  int
	}{
		{"max_html_bytes", l.MaxHTMLBytes},
		{"max_nesting_depth", l.MaxNestingDepth},
		{"max_pages", l.MaxPages},
		{"max_asset_bytes", l.MaxAssetBytes},
		{"max_decoded_image_bytes", l.MaxDecodedImageBytes},
		{"max_asset_requests", l.MaxAssetRequests},
		{"max_html_nodes", l.MaxHTMLNodes},
		{"max_html_attributes", l.MaxHTMLAttributes},
		{"max_html_payload_bytes", l.MaxHTMLPayloadBytes},
		{"max_css_bytes", l.MaxCSSBytes},
		{"max_css_rules", l.MaxCSSRules},
		{"max_css_depth", l.MaxCSSDepth},
		{"max_svg_nodes", l.MaxSVGNodes},
		{"max_svg_dim", l.MaxSVGDim},
		{"max_path_ops", l.MaxPathOps},
		{"max_draw_ops", l.MaxDrawOps},
		{"max_output_bytes", l.MaxOutputBytes},
		{"max_font_dir_entries", l.MaxFontDirEntries},
		{"max_font_dir_bytes", l.MaxFontDirBytes},
	}
	for _, c := range checks {
		if c.val <= 0 {
			return newError(ErrInvalidConfig, fmt.Sprintf("resource limit %s must be positive, got %d", c.name, c.val))
		}
	}
	return nil
}

// Validate checks that numeric, enum, and resource-limit fields in o are valid.
func (o EngineOptions) Validate() error {
	if math.IsNaN(o.DPI) || math.IsInf(o.DPI, 0) || o.DPI <= 0 {
		return newError(ErrInvalidConfig, fmt.Sprintf("dpi must be a positive finite number, got %v", o.DPI))
	}
	if math.IsNaN(o.FontHeightRatio) || math.IsInf(o.FontHeightRatio, 0) || o.FontHeightRatio <= 0 {
		return newError(ErrInvalidConfig, fmt.Sprintf("font_height_ratio must be positive, got %v", o.FontHeightRatio))
	}
	if o.DefaultMediaType != MediaScreen && o.DefaultMediaType != MediaPrint {
		return newError(ErrInvalidConfig, fmt.Sprintf("unsupported media type %q", o.DefaultMediaType))
	}
	if o.DefaultPaperOrientation != OrientationPortrait && o.DefaultPaperOrientation != OrientationLandscape {
		return newError(ErrInvalidConfig, fmt.Sprintf("unsupported orientation %q", o.DefaultPaperOrientation))
	}
	if err := o.Limits.Validate(); err != nil {
		return err
	}
	return nil
}

// ApplyOption applies a single named PHP-compatible option key (snake_case or camelCase alias).
//
// Unknown keys, invalid types/values, or security-downgrading options (enable_php=true,
// enable_html5_parser=false, custom pdf_backend) return [ErrInvalidConfig] or [ErrUnsupported].
//
// PHP equivalent: Pdf::setOption.
func (o *EngineOptions) ApplyOption(key string, value any) error {
	switch key {
	case "dpi":
		v, err := asFloat64(key, value)
		if err != nil {
			return err
		}
		if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
			return newError(ErrInvalidConfig, fmt.Sprintf("dpi must be a positive finite number, got %v", v))
		}
		o.DPI = v
	case "default_font", "defaultFont":
		s, err := asString(key, value)
		if err != nil {
			return err
		}
		o.DefaultFont = s
	case "default_media_type", "defaultMediaType":
		s, err := asString(key, value)
		if err != nil {
			return err
		}
		mt, err := ParseMediaType(s)
		if err != nil {
			return err
		}
		o.DefaultMediaType = mt
	case "default_paper_size", "defaultPaperSize":
		s, err := asString(key, value)
		if err != nil {
			return err
		}
		o.DefaultPaperSize = NamedPaper(s)
	case "default_paper_orientation", "defaultPaperOrientation":
		s, err := asString(key, value)
		if err != nil {
			return err
		}
		ori, err := ParseOrientation(s)
		if err != nil {
			return err
		}
		o.DefaultPaperOrientation = ori
	case "font_height_ratio", "fontHeightRatio":
		v, err := asFloat64(key, value)
		if err != nil {
			return err
		}
		if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
			return newError(ErrInvalidConfig, fmt.Sprintf("font_height_ratio must be positive, got %v", v))
		}
		o.FontHeightRatio = v
	case "enable_font_subsetting", "isFontSubsettingEnabled":
		b, err := asBool(key, value)
		if err != nil {
			return err
		}
		o.EnableFontSubsetting = b
	case "convert_entities":
		b, err := asBool(key, value)
		if err != nil {
			return err
		}
		o.ConvertEntities = b
	case "enable_remote", "isRemoteEnabled":
		b, err := asBool(key, value)
		if err != nil {
			return err
		}
		o.EnableRemote = b
	case "allowed_remote_hosts", "allowedRemoteHosts":
		list, err := asStringList(key, value)
		if err != nil {
			return err
		}
		o.AllowedRemoteHosts = list
	case "chroot":
		list, err := asStringList(key, value)
		if err != nil {
			return err
		}
		o.Chroot = list
	case "font_dir", "fontDir":
		list, err := asStringList(key, value)
		if err != nil {
			return err
		}
		o.FontDirs = list
	case "font_cache", "fontCache", "temp_dir", "tempDir", "log_output_file":
		// Accepted for configuration compatibility; Go engine renders in memory.
		if _, err := asString(key, value); err != nil {
			return err
		}
	case "enable_html5_parser", "isHtml5ParserEnabled":
		b, err := asBool(key, value)
		if err != nil {
			return err
		}
		if !b {
			return newError(ErrUnsupported, "disabling the HTML5 parser is not supported")
		}
	case "enable_php", "isPhpEnabled":
		b, err := asBool(key, value)
		if err != nil {
			return err
		}
		if b {
			return newError(ErrUnsupported, "embedded PHP execution is never supported")
		}
	case "enable_javascript", "isJavascriptEnabled":
		// Accepted as a boolean for compatibility; the serializer never emits PDF JavaScript.
		if _, err := asBool(key, value); err != nil {
			return err
		}
	case "pdf_backend", "pdfBackend":
		s, err := asString(key, value)
		if err != nil {
			return err
		}
		if !strings.EqualFold(s, "native") && !strings.EqualFold(s, "cpdf") {
			return newError(ErrUnsupported, fmt.Sprintf("custom pdf_backend %q is not supported", s))
		}
	case "enable_outline":
		b, err := asBool(key, value)
		if err != nil {
			return err
		}
		o.EnableOutline = b
	case "show_warnings":
		b, err := asBool(key, value)
		if err != nil {
			return err
		}
		o.ShowWarnings = b
	case "compress":
		b, err := asBool(key, value)
		if err != nil {
			return err
		}
		o.Compress = b
	default:
		return newError(ErrInvalidConfig, fmt.Sprintf("unknown or unsupported option %q", key))
	}
	return nil
}

// ApplyOptions applies a map of named options in deterministic sorted key order.
func (o *EngineOptions) ApplyOptions(opts map[string]any) error {
	keys := make([]string, 0, len(opts))
	for k := range opts {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if err := o.ApplyOption(k, opts[k]); err != nil {
			return err
		}
	}
	return nil
}

func asBool(key string, value any) (bool, error) {
	switch v := value.(type) {
	case bool:
		return v, nil
	case int:
		if v == 0 {
			return false, nil
		}
		if v == 1 {
			return true, nil
		}
	case int64:
		if v == 0 {
			return false, nil
		}
		if v == 1 {
			return true, nil
		}
	case float64:
		if v == 0 {
			return false, nil
		}
		if v == 1 {
			return true, nil
		}
	}
	return false, newError(ErrInvalidConfig, fmt.Sprintf("option %q expects a boolean value", key))
}

func asFloat64(key string, value any) (float64, error) {
	switch v := value.(type) {
	case float64:
		return v, nil
	case float32:
		return float64(v), nil
	case int:
		return float64(v), nil
	case int64:
		return float64(v), nil
	case uint:
		return float64(v), nil
	case uint32:
		return float64(v), nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return 0, newError(ErrInvalidConfig, fmt.Sprintf("option %q expects a numeric value, got %q", key, v))
		}
		return f, nil
	default:
		return 0, newError(ErrInvalidConfig, fmt.Sprintf("option %q expects a numeric value", key))
	}
}

func asString(key string, value any) (string, error) {
	if s, ok := value.(string); ok {
		return s, nil
	}
	return "", newError(ErrInvalidConfig, fmt.Sprintf("option %q expects a string value", key))
}

func asStringList(key string, value any) ([]string, error) {
	switch v := value.(type) {
	case []string:
		return slices.Clone(v), nil
	case string:
		return []string{v}, nil
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, newError(ErrInvalidConfig, fmt.Sprintf("option %q expects a string or list of strings", key))
			}
			out = append(out, s)
		}
		return out, nil
	default:
		return nil, newError(ErrInvalidConfig, fmt.Sprintf("option %q expects a string or list of strings", key))
	}
}

// OutputOptions controls PDF serialization.
//
// PHP equivalent: the options array passed to Pdf::output.
type OutputOptions struct {
	// Compress compresses PDF content streams with FlateDecode when true. Default: true.
	Compress bool
}

// DefaultOutputOptions returns [OutputOptions] with stream compression enabled.
func DefaultOutputOptions() OutputOptions {
	return OutputOptions{Compress: true}
}

// DocumentInfo holds the six standard PDF Info dictionary text fields.
//
// PHP equivalent: Pdf::addInfo.
type DocumentInfo struct {
	Title    string
	Author   string
	Subject  string
	Keywords string
	Creator  string
	Producer string
}

// SetField sets one of the six standard PDF Info fields (case-insensitive).
func (d *DocumentInfo) SetField(key, value string) error {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "title":
		d.Title = value
	case "author":
		d.Author = value
	case "subject":
		d.Subject = value
	case "keywords":
		d.Keywords = value
	case "creator":
		d.Creator = value
	case "producer":
		d.Producer = value
	default:
		return newError(ErrInvalidConfig, fmt.Sprintf("unsupported PDF Info field %q", key))
	}
	return nil
}

// MergeMap applies key-value pairs atomically in deterministic key order.
// If any key is unsupported, d is left unchanged.
func (d *DocumentInfo) MergeMap(fields map[string]string) error {
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	next := *d
	for _, k := range keys {
		if err := next.SetField(k, fields[k]); err != nil {
			return err
		}
	}
	*d = next
	return nil
}

// ApplyHTMLMetadata overlays HTML-derived <title> and <meta> values onto d.
// HTML values take precedence over pre-render AddInfo calls per SPEC §4.
func (d *DocumentInfo) ApplyHTMLMetadata(htmlMeta DocumentInfo) {
	if htmlMeta.Title != "" {
		d.Title = htmlMeta.Title
	}
	if htmlMeta.Author != "" {
		d.Author = htmlMeta.Author
	}
	if htmlMeta.Subject != "" {
		d.Subject = htmlMeta.Subject
	}
	if htmlMeta.Keywords != "" {
		d.Keywords = htmlMeta.Keywords
	}
}
