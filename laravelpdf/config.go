package laravelpdf

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/config"

	"github.com/bowerbird-si/laravel-go-pdf"
)

// Config holds the Laravel for Go PDF settings. [New] populates it from PDF_*
// environment variables first and then runs each configure callback in order.
//
// PHP equivalent: config/dompdf.php in barryvdh/laravel-dompdf.
// Defaults match the published PHP wrapper (A4 portrait, 96 DPI, serif, screen,
// convert_entities=true, show_warnings=false, enable_remote=false) while keeping
// Chroot empty (denying all local reads until configured).
type Config struct {
	// ShowWarnings escalates recoverable diagnostics to pdf.ErrWarnings (PDF_SHOW_WARNINGS, default false).
	// PHP equivalent: config('dompdf.show_warnings').
	ShowWarnings bool

	// PublicPath is the default base path for relative asset references (PDF_PUBLIC_PATH, default "").
	// PHP equivalent: config('dompdf.public_path').
	PublicPath string

	// ConvertEntities enables named euro/pound compatibility handling (PDF_CONVERT_ENTITIES, default true).
	// PHP equivalent: config('dompdf.convert_entities').
	ConvertEntities bool

	// Disk is the optional default Laravel storage disk name for SaveContext (PDF_DISK, default "").
	// PHP equivalent: config('dompdf.disk').
	Disk string

	// DefaultPaperSize is the default paper name (PDF_PAPER_SIZE, default "a4").
	// PHP equivalent: config('dompdf.options.default_paper_size').
	DefaultPaperSize string

	// DefaultPaperOrientation is the default page orientation (PDF_PAPER_ORIENTATION, default "portrait").
	// PHP equivalent: config('dompdf.options.default_paper_orientation').
	DefaultPaperOrientation string

	// DefaultFont is the default CSS font family (PDF_DEFAULT_FONT, default "serif").
	// PHP equivalent: config('dompdf.options.default_font').
	DefaultFont string

	// DefaultMediaType is the CSS media type for @media rules (PDF_MEDIA_TYPE, default "screen").
	// PHP equivalent: config('dompdf.options.default_media_type').
	DefaultMediaType string

	// DPI converts CSS px to points (PDF_DPI, default 96.0).
	// PHP equivalent: config('dompdf.options.dpi').
	DPI float64

	// FontHeightRatio is the normal line-height multiplier (PDF_FONT_HEIGHT_RATIO, default 1.1).
	// PHP equivalent: config('dompdf.options.font_height_ratio').
	FontHeightRatio float64

	// EnableFontSubsetting removes unused TrueType outlines when permitted (PDF_FONT_SUBSETTING, default false).
	// PHP equivalent: config('dompdf.options.enable_font_subsetting').
	EnableFontSubsetting bool

	// EnableRemote opts into remote HTTP(S) URL validation (PDF_ENABLE_REMOTE, default false).
	// PHP equivalent: config('dompdf.options.enable_remote').
	EnableRemote bool

	// AllowedRemoteHosts is the exact-host allowlist for remote URLs (PDF_ALLOWED_REMOTE_HOSTS).
	// PHP equivalent: config('dompdf.options.allowed_remote_hosts').
	AllowedRemoteHosts []string

	// Chroot lists directory roots permitted for local reads (PDF_CHROOT). Empty denies all local reads.
	// PHP equivalent: config('dompdf.options.chroot').
	Chroot []string

	// FontDirs lists directories scanned for TrueType fonts (PDF_FONT_DIRS).
	// PHP equivalent: config('dompdf.options.font_dir').
	FontDirs []string

	// EnableOutline enables opt-in heading-based PDF bookmarks (PDF_ENABLE_OUTLINE, default false).
	EnableOutline bool

	// Limits overrides the default resource quotas. Any zero-valued field inherits
	// its default from [pdf.DefaultResourceLimits]; negative values fail validation
	// with [pdf.ErrInvalidConfig].
	Limits pdf.ResourceLimits

	// Resolver optionally replaces the default offline LocalResourceResolver for minted documents.
	// Because one [Factory] shares Resolver across every minted [*Pdf] document, custom
	// resolvers supplied here must be safe for concurrent calls from multiple goroutines.
	Resolver pdf.ResourceResolver
}

// DefaultConfig returns a [Config] with defaults matching barryvdh/laravel-dompdf
// (A4 portrait, 96 DPI, serif, screen, offline, empty chroot).
func DefaultConfig() Config {
	return Config{
		ShowWarnings:            false,
		PublicPath:              "",
		ConvertEntities:         true,
		Disk:                    "",
		DefaultPaperSize:        "a4",
		DefaultPaperOrientation: "portrait",
		DefaultFont:             "serif",
		DefaultMediaType:        "screen",
		DPI:                     96.0,
		FontHeightRatio:         1.1,
		EnableFontSubsetting:    false,
		EnableRemote:            false,
		EnableOutline:           false,
		Limits:                  pdf.DefaultResourceLimits(),
	}
}

// Clone returns a copy of c with independent slice copies.
func (c Config) Clone() Config {
	cp := c
	cp.AllowedRemoteHosts = slices.Clone(c.AllowedRemoteHosts)
	cp.Chroot = slices.Clone(c.Chroot)
	cp.FontDirs = slices.Clone(c.FontDirs)
	return cp
}

// ToEngineOptions validates c and converts it into core [pdf.EngineOptions].
func (c Config) ToEngineOptions() (pdf.EngineOptions, error) {
	ori, err := pdf.ParseOrientation(c.DefaultPaperOrientation)
	if err != nil {
		return pdf.EngineOptions{}, err
	}
	media, err := pdf.ParseMediaType(c.DefaultMediaType)
	if err != nil {
		return pdf.EngineOptions{}, err
	}
	if math.IsNaN(c.DPI) || math.IsInf(c.DPI, 0) || c.DPI <= 0 {
		return pdf.EngineOptions{}, &pdf.Error{
			Kind:    pdf.ErrInvalidConfig,
			Message: fmt.Sprintf("PDF_DPI must be positive, got %v", c.DPI),
		}
	}
	if math.IsNaN(c.FontHeightRatio) || math.IsInf(c.FontHeightRatio, 0) || c.FontHeightRatio <= 0 {
		return pdf.EngineOptions{}, &pdf.Error{
			Kind:    pdf.ErrInvalidConfig,
			Message: fmt.Sprintf("PDF_FONT_HEIGHT_RATIO must be positive, got %v", c.FontHeightRatio),
		}
	}

	opts := pdf.DefaultEngineOptions()
	opts.DPI = c.DPI
	opts.DefaultFont = c.DefaultFont
	opts.DefaultMediaType = media
	opts.DefaultPaperSize = pdf.NamedPaper(c.DefaultPaperSize)
	opts.DefaultPaperOrientation = ori
	opts.FontHeightRatio = c.FontHeightRatio
	opts.EnableFontSubsetting = c.EnableFontSubsetting
	opts.ConvertEntities = c.ConvertEntities
	opts.EnableRemote = c.EnableRemote
	opts.AllowedRemoteHosts = slices.Clone(c.AllowedRemoteHosts)
	opts.Chroot = slices.Clone(c.Chroot)
	opts.FontDirs = slices.Clone(c.FontDirs)
	opts.EnableOutline = c.EnableOutline
	opts.ShowWarnings = c.ShowWarnings
	opts.Limits = c.Limits.WithDefaults()
	if err := opts.Validate(); err != nil {
		return pdf.EngineOptions{}, err
	}
	return opts, nil
}

// Validate checks every field of c and returns an error matching [pdf.ErrInvalidConfig] if invalid.
func (c Config) Validate() error {
	_, err := c.ToEngineOptions()
	return err
}

func (c *Config) readFrom(env *config.Env) {
	if env == nil {
		return
	}
	c.ShowWarnings = env.Value("PDF_SHOW_WARNINGS", c.ShowWarnings, parseEnvBool)
	c.PublicPath = env.String("PDF_PUBLIC_PATH", c.PublicPath)
	c.ConvertEntities = env.Value("PDF_CONVERT_ENTITIES", c.ConvertEntities, parseEnvBool)
	c.Disk = env.String("PDF_DISK", c.Disk)
	c.DefaultPaperSize = env.String("PDF_PAPER_SIZE", c.DefaultPaperSize)
	c.DefaultPaperOrientation = env.String("PDF_PAPER_ORIENTATION", c.DefaultPaperOrientation)
	c.DefaultFont = env.String("PDF_DEFAULT_FONT", c.DefaultFont)
	c.DefaultMediaType = env.String("PDF_MEDIA_TYPE", c.DefaultMediaType)
	c.DPI = env.Value("PDF_DPI", c.DPI, parseEnvPositiveFloat)
	c.FontHeightRatio = env.Value("PDF_FONT_HEIGHT_RATIO", c.FontHeightRatio, parseEnvPositiveFloat)
	c.EnableFontSubsetting = env.Value("PDF_FONT_SUBSETTING", c.EnableFontSubsetting, parseEnvBool)
	c.EnableRemote = env.Value("PDF_ENABLE_REMOTE", c.EnableRemote, parseEnvBool)
	c.EnableOutline = env.Value("PDF_ENABLE_OUTLINE", c.EnableOutline, parseEnvBool)
	if rawHosts, ok := env.Lookup("PDF_ALLOWED_REMOTE_HOSTS"); ok {
		var hosts []string
		for _, part := range strings.Split(rawHosts, ",") {
			if h := strings.TrimSpace(part); h != "" {
				hosts = append(hosts, h)
			}
		}
		c.AllowedRemoteHosts = hosts
	}
	if rawChroot, ok := env.Lookup("PDF_CHROOT"); ok {
		c.Chroot = splitNonEmptyPaths(rawChroot)
	}
	if rawFonts, ok := env.Lookup("PDF_FONT_DIRS"); ok {
		c.FontDirs = splitNonEmptyPaths(rawFonts)
	}
}

func splitNonEmptyPaths(raw string) []string {
	var out []string
	for _, p := range filepath.SplitList(raw) {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func parseEnvBool(raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	default:
		return false, errors.New("isn't a boolean ('true'/'false'/'1'/'0'/'on'/'off'/'yes'/'no')")
	}
}

func parseEnvPositiveFloat(raw string) (float64, error) {
	v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 0, errors.New("isn't a positive finite number")
	}
	return v, nil
}
