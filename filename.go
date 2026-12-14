package pdf

import (
	"fmt"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// DefaultFilename is the fallback filename used when download or stream is called with an empty name.
const DefaultFilename = "document.pdf"

// DispositionKind selects inline or attachment HTTP Content-Disposition.
type DispositionKind string

const (
	// DispositionInline displays the PDF inline in the browser (PHP's stream()).
	DispositionInline DispositionKind = "inline"

	// DispositionAttachment prompts the browser to download the PDF (PHP's download()).
	DispositionAttachment DispositionKind = "attachment"
)

// ValidateFilename rejects empty strings, dot path components ("." and ".."),
// path separators ('/' and '\'), and Unicode control characters (including CR, LF, and NUL).
//
// PHP equivalent: filename validation in Pdf::download and Pdf::stream.
func ValidateFilename(filename string) error {
	if filename == "" || filename == "." || filename == ".." {
		return newError(ErrInvalidFilename, fmt.Sprintf("filename %q must not be empty or a dot path component", filename))
	}
	if strings.ContainsAny(filename, `/\`) {
		return newError(ErrInvalidFilename, fmt.Sprintf("filename %q must not contain path separators", filename))
	}
	for _, r := range filename {
		if unicode.IsControl(r) {
			return newError(ErrInvalidFilename, "filename must not contain control characters")
		}
	}
	return nil
}

// ContentDisposition validates filename and builds a safe RFC 6266 / RFC 8187
// Content-Disposition header value.
//
// PHP equivalent: Content-Disposition generation in Pdf::download and Pdf::stream.
func ContentDisposition(kind DispositionKind, filename string) (string, error) {
	if err := ValidateFilename(filename); err != nil {
		return "", err
	}
	kindStr := string(kind)
	if kind != DispositionInline && kind != DispositionAttachment {
		return "", newError(ErrInvalidConfig, fmt.Sprintf("unsupported disposition kind %q", kind))
	}

	fallback := asciiFallback(filename)
	needsExtended := fallback != filename

	var b strings.Builder
	b.Grow(len(filename)*2 + 32)
	b.WriteString(kindStr)
	b.WriteString("; filename=")
	if isHTTPToken(fallback) {
		b.WriteString(fallback)
	} else {
		b.WriteByte('"')
		for i := 0; i < len(fallback); i++ {
			ch := fallback[i]
			if ch == '"' || ch == '\\' {
				b.WriteByte('\\')
			}
			b.WriteByte(ch)
		}
		b.WriteByte('"')
	}

	if needsExtended {
		b.WriteString("; filename*=utf-8''")
		percentEncodeRFC8187(filename, &b)
	}
	return b.String(), nil
}

func asciiFallback(input string) string {
	var b strings.Builder
	b.Grow(len(input))
	for _, r := range input {
		switch r {
		case '%':
			continue
		case 'ß':
			b.WriteString("ss")
		case 'Æ':
			b.WriteString("AE")
		case 'æ':
			b.WriteString("ae")
		case 'Œ':
			b.WriteString("OE")
		case 'œ':
			b.WriteString("oe")
		case 'Ø':
			b.WriteByte('O')
		case 'ø':
			b.WriteByte('o')
		case 'Ł':
			b.WriteByte('L')
		case 'ł':
			b.WriteByte('l')
		case 'Đ':
			b.WriteByte('D')
		case 'đ':
			b.WriteByte('d')
		default:
			if r < 0x80 {
				b.WriteByte(byte(r))
			} else {
				decomposed := norm.NFD.String(string(r))
				for _, dr := range decomposed {
					if dr < 0x80 && !unicode.IsControl(dr) && dr != '%' {
						b.WriteByte(byte(dr))
					}
				}
			}
		}
	}
	out := b.String()
	trimmed := strings.TrimSpace(out)
	if trimmed == "" || trimmed == "." || trimmed == ".." {
		return DefaultFilename
	}
	return out
}

func isHTTPToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		isAlphaNum := (b >= '0' && b <= '9') || (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
		if isAlphaNum {
			continue
		}
		switch b {
		case '!', '#', '$', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
			continue
		default:
			return false
		}
	}
	return true
}

func percentEncodeRFC8187(input string, b *strings.Builder) {
	const hexDigits = "0123456789ABCDEF"
	for i := 0; i < len(input); i++ {
		c := input[i]
		isAlphaNum := (c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
		isAttr := isAlphaNum
		if !isAttr {
			switch c {
			case '!', '#', '$', '&', '+', '-', '.', '^', '_', '`', '|', '~':
				isAttr = true
			}
		}
		if isAttr {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hexDigits[c>>4])
			b.WriteByte(hexDigits[c&0x0F])
		}
	}
}
