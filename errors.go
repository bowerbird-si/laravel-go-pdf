package pdf

import (
	"errors"
	"fmt"
)

// Sentinel errors returned by the HTML-to-PDF engine.
// Callers match them with [errors.Is], and can inspect [*Error] with [errors.As].
var (
	// ErrNoSourceLoaded reports that rendering was requested before any HTML, file, or view was loaded.
	ErrNoSourceLoaded = errors.New("pdf: no HTML source has been loaded")

	// ErrInvalidConfig reports an invalid configuration, option name, option value, paper rectangle, or orientation.
	ErrInvalidConfig = errors.New("pdf: invalid configuration")

	// ErrInvalidFilename reports an unsafe or invalid filename passed to download or stream.
	ErrInvalidFilename = errors.New("pdf: invalid filename")

	// ErrUnsupportedEncoding reports an unrecognized or unsupported input character encoding.
	ErrUnsupportedEncoding = errors.New("pdf: unsupported input encoding")

	// ErrUnsupported reports a feature intentionally unsupported in this release (for example encryption or embedded PHP).
	ErrUnsupported = errors.New("pdf: unsupported feature")

	// ErrResourceDenied reports that local file or remote resource access was blocked by chroot, scheme, or remote policy.
	ErrResourceDenied = errors.New("pdf: resource access denied")

	// ErrLimitExceeded reports that a configured resource quota (HTML size, nesting depth, pages, image bytes, or requests) was exceeded.
	ErrLimitExceeded = errors.New("pdf: resource limit exceeded")

	// ErrIO reports a local file or storage I/O failure.
	ErrIO = errors.New("pdf: I/O error")

	// ErrWarnings reports that rendering produced one or more warnings while show_warnings was enabled.
	ErrWarnings = errors.New("pdf: rendering failed with warnings")

	// ErrView reports a failure while rendering a view template.
	ErrView = errors.New("pdf: view rendering error")

	// ErrRender reports an internal layout or PDF serialization error.
	ErrRender = errors.New("pdf: render error")
)

// DiagnosticKind classifies a recoverable warning recorded during rendering.
type DiagnosticKind string

const (
	// DiagnosticResource indicates an optional external or local resource (image, stylesheet, font) could not be loaded or was denied.
	DiagnosticResource DiagnosticKind = "resource"

	// DiagnosticMissingGlyph indicates a character had no glyph in the resolved font or fallback font.
	DiagnosticMissingGlyph DiagnosticKind = "missing_glyph"

	// DiagnosticLayout indicates a CSS rule, SVG construct, or layout hint could not be applied as written.
	DiagnosticLayout DiagnosticKind = "layout"

	// DiagnosticFont indicates a font could not be embedded due to format or permission restrictions.
	DiagnosticFont DiagnosticKind = "font"
)

// Diagnostic is a recoverable warning produced while laying out or rendering a document.
//
// When show_warnings (PHP's setWarnings(true)) is enabled, recorded diagnostics
// escalate to an [*Error] matching [ErrWarnings].
type Diagnostic struct {
	// Kind classifies the diagnostic.
	Kind DiagnosticKind
	// Message describes the issue.
	Message string
}

// String formats d as "<kind>: <message>".
func (d Diagnostic) String() string {
	return fmt.Sprintf("%s: %s", d.Kind, d.Message)
}

// Error is a typed error returned by the HTML-to-PDF engine.
//
// Match categories with [errors.Is] against the sentinel errors (such as
// [ErrLimitExceeded] or [ErrResourceDenied]), or unwrap to [*Error] with
// [errors.As] to inspect Diagnostics and Cause.
type Error struct {
	// Kind is one of the Err* sentinel errors.
	Kind error
	// Message provides human-readable context.
	Message string
	// Cause is the optional underlying error.
	Cause error
	// Diagnostics holds the recorded warnings when Kind is [ErrWarnings].
	Diagnostics []Diagnostic
}

// Error implements the error interface.
func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Kind == ErrWarnings {
		return fmt.Sprintf("pdf: rendering failed with %d warning(s)", len(e.Diagnostics))
	}
	if e.Message != "" && e.Cause != nil {
		return fmt.Sprintf("%s: %s: %v", e.Kind, e.Message, e.Cause)
	}
	if e.Message != "" {
		return fmt.Sprintf("%s: %s", e.Kind, e.Message)
	}
	if e.Cause != nil {
		return fmt.Sprintf("%s: %v", e.Kind, e.Cause)
	}
	if e.Kind != nil {
		return e.Kind.Error()
	}
	return "pdf: unknown error"
}

// Unwrap exposes Kind and Cause for [errors.Is] and [errors.As].
func (e *Error) Unwrap() []error {
	if e == nil {
		return nil
	}
	if e.Cause != nil {
		return []error{e.Kind, e.Cause}
	}
	return []error{e.Kind}
}

func newError(kind error, msg string) *Error {
	return &Error{Kind: kind, Message: msg}
}

func wrapError(kind error, msg string, cause error) *Error {
	return &Error{Kind: kind, Message: msg, Cause: cause}
}

func warningsError(diags []Diagnostic) *Error {
	cp := make([]Diagnostic, len(diags))
	copy(cp, diags)
	return &Error{Kind: ErrWarnings, Diagnostics: cp}
}
