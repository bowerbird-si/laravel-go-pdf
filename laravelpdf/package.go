package laravelpdf

import (
	"context"
	"errors"
	"fmt"
	"slices"

	laravel "go.laravel.com"
)

// Package installs HTML-to-PDF rendering into a Laravel for Go application.
// Its zero value installs the defaults. Register builds fresh immutable state
// per application, so one Package value can be shared across parallel tests.
//
// PHP equivalent: Barryvdh\DomPDF\ServiceProvider.
type Package struct {
	configure []func(cfg *Config)
}

// New returns a [*Package]. Each configure callback runs after PDF_*
// environment variables have been read:
//
//	laravel.Options{
//		Packages: []laravel.Package{
//			laravelpdf.New(func(cfg *laravelpdf.Config) {
//				cfg.Chroot = []string{"/srv/app/public"}
//			}),
//		},
//	}
func New(configure ...func(cfg *Config)) *Package {
	return &Package{configure: slices.Clone(configure)}
}

// Register reads PDF_* environment variables, validates [Config], and installs
// the PDF factory service in app. Returns an error on invalid configuration so
// application boot fails closed.
func (p *Package) Register(app *laravel.Registrar) error {
	if p == nil {
		return errors.New("laravelpdf: package is nil; construct it with New")
	}
	cfg := DefaultConfig()
	cfg.readFrom(app.Env())
	if err := app.Env().Err(); err != nil {
		return fmt.Errorf("laravelpdf: %w", err)
	}
	for _, change := range p.configure {
		if change != nil {
			change(&cfg)
		}
	}
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("laravelpdf: %w", err)
	}
	app.Services(&service{factory: NewFactory(cfg)})
	return nil
}

type service struct {
	factory *Factory
}

func serviceFrom(ctx context.Context) *service {
	return laravel.ServicesOf[*service](ctx)
}

// FactoryFrom returns the application's registered [*Factory].
// Panics if ctx carries no application that registered [Package].
func FactoryFrom(ctx context.Context) *Factory {
	return serviceFrom(ctx).factory
}

// ConfigFrom returns a copy of the application's validated [Config].
func ConfigFrom(ctx context.Context) Config {
	return FactoryFrom(ctx).Config()
}

// From mints a fresh, independent [*Pdf] using the application's registered [Config].
//
// PHP equivalent: app('dompdf.wrapper').
func From(ctx context.Context) *Pdf {
	return FactoryFrom(ctx).Make()
}

// LoadHTML creates a fresh [*Pdf] loaded with UTF-8 HTML using default Laravel A4 settings.
//
// PHP equivalent: Pdf::loadHTML($html).
func LoadHTML(html string) *Pdf {
	p := NewPdf()
	p.ReplaceHTML(html)
	return p
}

// LoadHTMLFrom creates a fresh [*Pdf] from the application's registered config loaded with HTML.
func LoadHTMLFrom(ctx context.Context, html string) *Pdf {
	return FactoryFrom(ctx).LoadHTML(html)
}

// LoadHTMLBytes creates a fresh [*Pdf] from raw bytes with an optional character encoding label.
//
// PHP equivalent: Pdf::loadHTML($bytes, $encoding).
func LoadHTMLBytes(data []byte, encoding string) (*Pdf, error) {
	p := NewPdf()
	if err := p.ReplaceHTMLBytes(data, encoding); err != nil {
		return nil, err
	}
	return p, nil
}

// LoadFile creates a fresh [*Pdf] loaded from a local file or permitted URL using default config.
//
// PHP equivalent: Pdf::loadFile($path).
func LoadFile(path string) (*Pdf, error) {
	p := NewPdf()
	if err := p.ReplaceFile(path); err != nil {
		return nil, err
	}
	return p, nil
}

// LoadView renders a registered Laravel view using ctx and returns a fresh [*Pdf].
//
// PHP equivalent: Pdf::loadView($view, $data).
func LoadView(ctx context.Context, name string, data any) (*Pdf, error) {
	return FactoryFrom(ctx).LoadView(ctx, name, data)
}

// LoadViewWithMerge renders a registered Laravel view with mergeData defaults
// overridden by data and returns a fresh [*Pdf].
//
// PHP equivalent: Pdf::loadView($view, $data, $mergeData).
func LoadViewWithMerge(ctx context.Context, name string, data, mergeData map[string]any) (*Pdf, error) {
	return FactoryFrom(ctx).LoadViewWithMerge(ctx, name, data, mergeData)
}
