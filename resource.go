package pdf

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// ResolvedResource is a loaded asset payload with optional media type and effective source path.
type ResolvedResource struct {
	// Bytes holds the raw asset bytes.
	Bytes []byte
	// MIMEType is an optional media type (for example "image/png", "image/svg+xml", "text/css").
	MIMEType string
	// ResolvedPath is an optional local path or final URL used to resolve relative sub-resources.
	ResolvedPath string
}

// ResourceResolver loads local files, stylesheets, images, and fonts under policy checks.
type ResourceResolver interface {
	// Resolve fetches reference relative to base under the security policy in options.
	Resolve(reference string, base BaseContext, options *EngineOptions) (ResolvedResource, error)
}

// resourceBudget tracks per-document resource quotas (requests, decoded image memory,
// and aggregate retained compressed/font asset bytes).
type resourceBudget struct {
	limits                 ResourceLimits
	requestsUsed           int
	decodedImageBytesUsed  int64
	retainedAssetBytesUsed int64
}

func newResourceBudget(limits ResourceLimits) *resourceBudget {
	return &resourceBudget{limits: limits}
}

func (b *resourceBudget) maxRetainedAssetBytes() int64 {
	m := int64(b.limits.MaxOutputBytes)
	if int64(b.limits.MaxDecodedImageBytes) > m {
		m = int64(b.limits.MaxDecodedImageBytes)
	}
	if m < 0 {
		return 0
	}
	return m
}

func (b *resourceBudget) chargeRetainedAsset(size int) error {
	if size <= 0 {
		return nil
	}
	maxBytes := b.maxRetainedAssetBytes()
	n := int64(size)
	if n > maxBytes-b.retainedAssetBytesUsed {
		return newError(ErrLimitExceeded, fmt.Sprintf("aggregate retained asset memory (%d bytes) exceeds limit of %d bytes", b.retainedAssetBytesUsed+n, maxBytes))
	}
	b.retainedAssetBytesUsed += n
	return nil
}

func (b *resourceBudget) chargeRequest() error {
	if b.requestsUsed >= b.limits.MaxAssetRequests {
		return newError(ErrLimitExceeded, fmt.Sprintf("asset request count exceeded limit of %d", b.limits.MaxAssetRequests))
	}
	b.requestsUsed++
	return nil
}

func (b *resourceBudget) checkAssetSize(size int) error {
	if size > b.limits.MaxAssetBytes {
		return newError(ErrLimitExceeded, fmt.Sprintf("asset size %d bytes exceeds limit of %d bytes", size, b.limits.MaxAssetBytes))
	}
	return nil
}

func (b *resourceBudget) chargeDecodedImage(width, height, bytesPerPixel int) error {
	if width <= 0 || height <= 0 || bytesPerPixel <= 0 {
		return newError(ErrLimitExceeded, "invalid decoded image dimensions")
	}
	pixels := int64(width) * int64(height)
	if pixels/int64(width) != int64(height) {
		return newError(ErrLimitExceeded, "decoded image dimensions overflow")
	}
	needed := pixels * int64(bytesPerPixel)
	if needed/pixels != int64(bytesPerPixel) {
		return newError(ErrLimitExceeded, "decoded image byte count overflow")
	}
	maxBytes := int64(b.limits.MaxDecodedImageBytes)
	if needed > maxBytes-b.decodedImageBytesUsed {
		return newError(ErrLimitExceeded, fmt.Sprintf("decoded image memory (%d bytes) exceeds limit of %d bytes", b.decodedImageBytesUsed+needed, maxBytes))
	}
	b.decodedImageBytesUsed += needed
	return nil
}

// LocalResourceResolver is the default offline resource resolver.
//
// Local reads are confined to options.Chroot (empty denies all local reads) via
// [os.OpenRoot] handle-relative opens. Remote http:// and https:// URLs are
// validated and rejected because this resolver never opens outbound network
// connections. data: URIs are decoded under options.Limits.MaxAssetBytes.
type LocalResourceResolver struct{}

// Resolve resolves reference under base and options without making outbound network requests.
func (LocalResourceResolver) Resolve(reference string, base BaseContext, options *EngineOptions) (ResolvedResource, error) {
	if options == nil {
		def := DefaultEngineOptions()
		options = &def
	}
	trimmed := strings.TrimSpace(reference)
	if trimmed == "" {
		return ResolvedResource{}, newError(ErrResourceDenied, "empty resource reference")
	}

	if len(trimmed) >= 5 && strings.EqualFold(trimmed[:5], "data:") {
		return DecodeDataURI(trimmed, options.Limits.MaxAssetBytes)
	}

	if scheme, ok := extractScheme(trimmed); ok {
		switch scheme {
		case "http", "https":
			if _, _, _, err := validateRemoteURLSyntax(trimmed, options); err != nil {
				return ResolvedResource{}, err
			}
			return ResolvedResource{}, newError(ErrResourceDenied, fmt.Sprintf("no remote HTTP fetcher configured for allowed URL %q", trimmed))
		case "file":
			localPath, err := fileURIToPath(trimmed)
			if err != nil {
				return ResolvedResource{}, err
			}
			return ReadConfinedFile(localPath, options.Chroot, options.Limits.MaxAssetBytes)
		default:
			return ResolvedResource{}, newError(ErrResourceDenied, fmt.Sprintf("unsupported URI scheme %q", scheme))
		}
	}

	// Check if base context specifies a remote protocol.
	if base.Protocol != "" {
		p := strings.ToLower(strings.TrimSpace(base.Protocol))
		if strings.HasPrefix(p, "http://") || strings.HasPrefix(p, "https://") {
			basePath := base.Path
			if basePath == "" {
				basePath = "/"
			}
			combined := base.Protocol + base.Host + basePath
			if baseURL, err := url.Parse(combined); err == nil {
				if joined, err := baseURL.Parse(trimmed); err == nil {
					if _, _, _, err := validateRemoteURLSyntax(joined.String(), options); err != nil {
						return ResolvedResource{}, err
					}
					return ResolvedResource{}, newError(ErrResourceDenied, fmt.Sprintf("no remote HTTP fetcher configured for allowed URL %q", joined.String()))
				}
			}
			return ResolvedResource{}, newError(ErrResourceDenied, fmt.Sprintf("remote resource access is disabled for %q", trimmed))
		}
	}

	candidate := resolveLocalCandidate(trimmed, base)
	return ReadConfinedFile(candidate, options.Chroot, options.Limits.MaxAssetBytes)
}

// MemoryResourceResolver is an in-memory asset resolver useful for tests and bundled assets.
//
// It enforces data: URI size limits, rejects remote HTTP(S) URLs, normalizes paths
// to prevent traversal escapes, and falls back to [LocalResourceResolver] when an
// asset is not found in memory and chroot is configured.
type MemoryResourceResolver struct {
	mu     sync.RWMutex
	assets map[string][]byte
}

// NewMemoryResourceResolver creates an empty [MemoryResourceResolver].
func NewMemoryResourceResolver() *MemoryResourceResolver {
	return &MemoryResourceResolver{assets: make(map[string][]byte)}
}

// Insert stores bytes under its normalized path key. Paths escaping the memory root are ignored.
func (m *MemoryResourceResolver) Insert(name string, data []byte) {
	key, ok := memoryKey(name)
	if !ok {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.assets == nil {
		m.assets = make(map[string][]byte)
	}
	m.assets[key] = slices.Clone(data)
}

// Resolve serves matching in-memory assets or falls back to [LocalResourceResolver].
func (m *MemoryResourceResolver) Resolve(reference string, base BaseContext, options *EngineOptions) (ResolvedResource, error) {
	if options == nil {
		def := DefaultEngineOptions()
		options = &def
	}
	trimmed := strings.TrimSpace(reference)
	if len(trimmed) >= 5 && strings.EqualFold(trimmed[:5], "data:") {
		return DecodeDataURI(trimmed, options.Limits.MaxAssetBytes)
	}
	if scheme, ok := extractScheme(trimmed); ok && (scheme == "http" || scheme == "https") {
		if _, _, _, err := validateRemoteURLSyntax(trimmed, options); err != nil {
			return ResolvedResource{}, err
		}
		return ResolvedResource{}, newError(ErrResourceDenied, fmt.Sprintf("no remote HTTP fetcher configured for %q", trimmed))
	}

	candidate := resolveLocalCandidate(trimmed, base)
	key, ok := memoryKey(candidate)
	if !ok {
		return ResolvedResource{}, newError(ErrResourceDenied, fmt.Sprintf("asset %q escapes the memory root", trimmed))
	}

	m.mu.RLock()
	data, found := m.assets[key]
	m.mu.RUnlock()
	if found {
		if len(data) > options.Limits.MaxAssetBytes {
			return ResolvedResource{}, newError(ErrLimitExceeded, fmt.Sprintf("asset %q exceeds limit of %d bytes", trimmed, options.Limits.MaxAssetBytes))
		}
		return ResolvedResource{
			Bytes:        slices.Clone(data),
			MIMEType:     guessMIMEFromName(trimmed),
			ResolvedPath: key,
		}, nil
	}

	return LocalResourceResolver{}.Resolve(reference, base, options)
}

func memoryKey(raw string) (string, bool) {
	raw = strings.ReplaceAll(raw, "\\", "/")
	parts := strings.Split(raw, "/")
	stack := make([]string, 0, len(parts))
	for _, seg := range parts {
		switch seg {
		case "", ".":
			continue
		case "..":
			if len(stack) == 0 {
				return "", false
			}
			stack = stack[:len(stack)-1]
		default:
			stack = append(stack, seg)
		}
	}
	return strings.Join(stack, "/"), true
}

func extractScheme(ref string) (string, bool) {
	idx := strings.IndexByte(ref, ':')
	if idx <= 0 {
		return "", false
	}
	prefix := ref[:idx]
	first := prefix[0]
	if !((first >= 'A' && first <= 'Z') || (first >= 'a' && first <= 'z')) {
		return "", false
	}
	// On Windows a single-letter drive prefix like C:\ is not a URI scheme.
	if idx == 1 && len(ref) > 2 && (ref[2] == '\\' || ref[2] == '/') {
		return "", false
	}
	for i := 1; i < len(prefix); i++ {
		c := prefix[i]
		isValid := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '-' || c == '.'
		if !isValid {
			return "", false
		}
	}
	return strings.ToLower(prefix), true
}

func fileURIToPath(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", newError(ErrResourceDenied, fmt.Sprintf("invalid file URI %q: %v", raw, err))
	}
	if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		return "", newError(ErrResourceDenied, fmt.Sprintf("file URI %q specifies remote host %q", raw, u.Host))
	}
	if u.Path == "" {
		return "", newError(ErrResourceDenied, fmt.Sprintf("file URI %q does not map to a local path", raw))
	}
	return filepath.FromSlash(u.Path), nil
}

func resolveLocalCandidate(reference string, base BaseContext) string {
	clean := reference
	if idx := strings.IndexAny(clean, "?#"); idx >= 0 {
		clean = clean[:idx]
	}
	if filepath.IsAbs(clean) {
		return clean
	}
	if base.Path != "" {
		return filepath.Join(base.Path, clean)
	}
	return clean
}

func stylesheetBase(reference, resolved string, base BaseContext) (string, BaseContext) {
	source := reference
	if resolved != "" {
		source = resolved
	}
	var remote *url.URL
	if u, err := url.Parse(source); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
		remote = u
	} else if base.Protocol == "http://" || base.Protocol == "https://" {
		bp := base.Path
		if bp == "" {
			bp = "/"
		}
		if baseURL, err := url.Parse(base.Protocol + base.Host + bp); err == nil {
			if joined, err := baseURL.Parse(source); err == nil && (joined.Scheme == "http" || joined.Scheme == "https") {
				remote = joined
			}
		}
	}
	if remote != nil && remote.Host != "" {
		if dirURL, err := remote.Parse("."); err == nil {
			next := base
			next.Protocol = remote.Scheme + "://"
			next.Host = remote.Host
			next.Path = dirURL.Path
			return remote.String(), next
		}
	}

	localPath := resolved
	if localPath == "" {
		localPath = resolveLocalCandidate(reference, base)
	}
	next := base
	dir := filepath.Dir(localPath)
	if dir != "." || strings.Contains(localPath, string(filepath.Separator)) || strings.Contains(localPath, "/") {
		next.Path = dir
	} else {
		next.Path = ""
	}
	return localPath, next
}

// ReadConfinedFile opens and reads candidate only if it resolves to a regular file
// inside one of the configured chroot directories, enforcing maxBytes before and
// during the read.
//
// Uses [os.OpenRoot] handle-relative opens so "..", sibling prefix collisions,
// symlinks targeting outside the root, directories, FIFOs, and validate-then-open
// symlink swaps are all rejected. Empty chroot denies every local read.
func ReadConfinedFile(candidate string, chroot []string, maxBytes int) (ResolvedResource, error) {
	if len(chroot) == 0 {
		return ResolvedResource{}, newError(ErrResourceDenied, "local resource reads are denied when chroot is empty")
	}
	candAbs, err := filepath.Abs(candidate)
	if err != nil {
		return ResolvedResource{}, wrapError(ErrResourceDenied, fmt.Sprintf("cannot resolve candidate path %q", candidate), err)
	}
	for _, rootPath := range chroot {
		if strings.TrimSpace(rootPath) == "" {
			continue
		}
		rootAbs, err := filepath.Abs(rootPath)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(rootAbs, candAbs)
		if err != nil || rel == "." || rel == "" || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			continue
		}
		root, err := os.OpenRoot(rootAbs)
		if err != nil {
			continue
		}
		data, readErr := readFromRoot(root, rel, maxBytes)
		_ = root.Close()
		if readErr == nil {
			return ResolvedResource{
				Bytes:        data,
				MIMEType:     guessMIMEFromName(candAbs),
				ResolvedPath: candAbs,
			}, nil
		}
		if errors.Is(readErr, ErrLimitExceeded) {
			return ResolvedResource{}, readErr
		}
	}
	return ResolvedResource{}, newError(ErrResourceDenied, fmt.Sprintf("local resource %q is not a readable regular file inside chroot", candAbs))
}

func readFromRoot(root *os.Root, rel string, maxBytes int) ([]byte, error) {
	f, info, err := openRegularInRoot(root, rel)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return readBoundedFile(f, info.Size(), maxBytes)
}

func readBoundedFile(r io.Reader, size int64, maxBytes int) ([]byte, error) {
	if maxBytes < 0 {
		maxBytes = 0
	}
	if size > int64(maxBytes) {
		return nil, newError(ErrLimitExceeded, fmt.Sprintf("file (%d bytes) exceeds limit of %d bytes", size, maxBytes))
	}
	data, err := io.ReadAll(io.LimitReader(r, int64(maxBytes)+1))
	if err != nil {
		return nil, wrapError(ErrIO, "failed reading confined file", err)
	}
	if len(data) > maxBytes {
		return nil, newError(ErrLimitExceeded, fmt.Sprintf("file exceeds limit of %d bytes", maxBytes))
	}
	return data, nil
}

// VerifyConfinedPath resolves symlinks and checks whether candidate lies within one
// of the canonical chroot directories.
//
// This is a path-query helper only, not authorization for a subsequent os.ReadFile
// call. Always use [ReadConfinedFile] to open confined files safely.
func VerifyConfinedPath(candidate string, chroot []string) (string, error) {
	if len(chroot) == 0 {
		return "", newError(ErrResourceDenied, "local resource reads are denied when chroot is empty")
	}
	canonicalTarget, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", newError(ErrResourceDenied, fmt.Sprintf("local resource %q could not be resolved", candidate))
	}
	canonicalTarget, err = filepath.Abs(canonicalTarget)
	if err != nil {
		return "", newError(ErrResourceDenied, fmt.Sprintf("local resource %q could not be resolved", candidate))
	}

	for _, rootPath := range chroot {
		if strings.TrimSpace(rootPath) == "" {
			continue
		}
		canonicalRoot, err := filepath.EvalSymlinks(rootPath)
		if err != nil {
			continue
		}
		canonicalRoot, err = filepath.Abs(canonicalRoot)
		if err != nil {
			continue
		}
		if pathWithinRoot(canonicalTarget, canonicalRoot) {
			return canonicalTarget, nil
		}
	}
	return "", newError(ErrResourceDenied, fmt.Sprintf("local path %q is outside configured chroot", candidate))
}

func pathWithinRoot(target, root string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// ValidateRemoteURL checks rawURL against options.EnableRemote, options.AllowedRemoteHosts,
// allowed schemes (http/https), allowed ports (80/443), no embedded credentials,
// and public resolved IP addresses.
func ValidateRemoteURL(rawURL string, options *EngineOptions) (*url.URL, error) {
	u, _, err := ValidateRemoteURLWithAddresses(rawURL, options)
	return u, err
}

// ValidateRemoteURLWithAddresses validates rawURL and returns the checked public
// IP:port endpoints for a custom [ResourceResolver].
//
// Custom resolvers should connect directly to a returned [netip.AddrPort] while
// preserving the original hostname for the HTTP Host header and TLS SNI, never
// letting an HTTP client resolve DNS a second time. Revalidate every redirect
// and enforce time and byte limits.
//
// To bound DNS lookup with a deadline or cancellation signal, use
// [ValidateRemoteURLWithAddressesContext].
func ValidateRemoteURLWithAddresses(rawURL string, options *EngineOptions) (*url.URL, []netip.AddrPort, error) {
	return ValidateRemoteURLWithAddressesContext(context.Background(), rawURL, options)
}

// ValidateRemoteURLWithAddressesContext validates rawURL using ctx for DNS resolution
// and returns the checked public IP:port endpoints for a custom [ResourceResolver].
func ValidateRemoteURLWithAddressesContext(ctx context.Context, rawURL string, options *EngineOptions) (*url.URL, []netip.AddrPort, error) {
	parsed, host, port, err := validateRemoteURLSyntax(rawURL, options)
	if err != nil {
		return nil, nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}

	var ips []netip.Addr
	if literalIP, err := netip.ParseAddr(host); err == nil {
		ips = []netip.Addr{literalIP}
	} else {
		if err := ctx.Err(); err != nil {
			return nil, nil, wrapError(ErrResourceDenied, fmt.Sprintf("remote host %q resolution cancelled", host), err)
		}
		resolved, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, nil, wrapError(ErrResourceDenied, fmt.Sprintf("remote host %q resolution cancelled", host), ctxErr)
			}
			return nil, nil, newError(ErrResourceDenied, fmt.Sprintf("remote host %q could not be resolved", host))
		}
		ips = resolved
	}
	if len(ips) == 0 {
		return nil, nil, newError(ErrResourceDenied, fmt.Sprintf("remote host %q returned no addresses", host))
	}
	validated := make([]netip.AddrPort, 0, len(ips))
	for _, ip := range ips {
		if !IsPublicIP(ip) {
			return nil, nil, newError(ErrResourceDenied, fmt.Sprintf("remote host %q resolved to non-public address %s", host, ip))
		}
		validated = append(validated, netip.AddrPortFrom(ip, port))
	}
	return parsed, validated, nil
}

// validateRemoteURLSyntax checks remote policy, scheme, credentials, host allowlist,
// and port without performing DNS or network I/O.
func validateRemoteURLSyntax(rawURL string, options *EngineOptions) (*url.URL, string, uint16, error) {
	if options == nil || !options.EnableRemote {
		return nil, "", 0, newError(ErrResourceDenied, fmt.Sprintf("remote resource fetching is disabled for %q", rawURL))
	}
	if len(options.AllowedRemoteHosts) == 0 {
		return nil, "", 0, newError(ErrResourceDenied, "remote fetching requires a non-empty allowed_remote_hosts allowlist")
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return nil, "", 0, newError(ErrResourceDenied, fmt.Sprintf("invalid remote URL %q: %v", rawURL, err))
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, "", 0, newError(ErrResourceDenied, fmt.Sprintf("disallowed remote scheme %q", parsed.Scheme))
	}
	if parsed.User != nil {
		return nil, "", 0, newError(ErrResourceDenied, "remote URLs with embedded credentials are not allowed")
	}
	host := parsed.Hostname()
	if host == "" {
		return nil, "", 0, newError(ErrResourceDenied, fmt.Sprintf("remote URL %q has no host", rawURL))
	}
	hostLower := strings.ToLower(host)
	allowed := false
	for _, entry := range options.AllowedRemoteHosts {
		trimmed := strings.ToLower(strings.TrimSpace(entry))
		if trimmed != "" && trimmed == hostLower {
			allowed = true
			break
		}
	}
	if !allowed {
		return nil, "", 0, newError(ErrResourceDenied, fmt.Sprintf("host %q is not in allowed_remote_hosts", host))
	}

	port := uint16(80)
	if scheme == "https" {
		port = 443
	}
	if rawPort := parsed.Port(); rawPort != "" {
		p, err := strconv.ParseUint(rawPort, 10, 16)
		if err != nil {
			return nil, "", 0, newError(ErrResourceDenied, fmt.Sprintf("invalid remote port %q", rawPort))
		}
		port = uint16(p)
	}
	if port != 80 && port != 443 {
		return nil, "", 0, newError(ErrResourceDenied, fmt.Sprintf("remote port %d is not allowed (only 80 and 443)", port))
	}
	return parsed, host, port, nil
}

// IsPublicIP reports whether ip is a globally routable unicast IP address.
//
// Excludes loopback, private RFC 1918 / ULA, CGNAT, link-local / cloud metadata,
// multicast, documentation, benchmarking, reserved ranges, IPv6 zone IDs, and
// IPv4-mapped IPv6 addresses (::ffff:0:0/96).
func IsPublicIP(ip netip.Addr) bool {
	if !ip.IsValid() || ip.Zone() != "" {
		return false
	}
	if ip.Is4() {
		return isPublicIPv4(ip.As4())
	}
	if ip.Is6() {
		return isPublicIPv6(ip.As16())
	}
	return false
}

func isPublicIPv4(b [4]byte) bool {
	a, b1, c := b[0], b[1], b[2]
	switch {
	case a == 0 || a == 10 || a == 127 || a >= 224:
		return false
	case a == 100 && b1 >= 64 && b1 <= 127:
		return false
	case a == 169 && b1 == 254:
		return false
	case a == 172 && b1 >= 16 && b1 <= 31:
		return false
	case a == 192 && b1 == 168:
		return false
	case a == 192 && b1 == 0 && (c == 0 || c == 2):
		return false
	case a == 192 && b1 == 88 && c == 99:
		return false
	case a == 192 && b1 == 31 && c == 196:
		return false
	case a == 192 && b1 == 52 && c == 193:
		return false
	case a == 192 && b1 == 175 && c == 48:
		return false
	case a == 198 && (b1 == 18 || b1 == 19):
		return false
	case a == 198 && b1 == 51 && c == 100:
		return false
	case a == 203 && b1 == 0 && c == 113:
		return false
	default:
		return true
	}
}

func isPublicIPv6(b [16]byte) bool {
	s0 := uint16(b[0])<<8 | uint16(b[1])
	s1 := uint16(b[2])<<8 | uint16(b[3])
	s2 := uint16(b[4])<<8 | uint16(b[5])
	// Global unicast 2000::/3 only (automatically excludes ::ffff:0:0/96, loopback, ULA, link-local, multicast).
	if s0 < 0x2000 || s0 > 0x3fff {
		return false
	}
	switch {
	case s0 == 0x2001 && (s1 <= 0x01ff || s1 == 0x0db8):
		return false
	case s0 == 0x2002:
		return false
	case s0 == 0x2620 && s1 == 0x004f && s2 == 0x8000:
		return false
	case s0 == 0x3fff && s1 <= 0x0fff:
		return false
	default:
		return true
	}
}

// DecodeDataURI decodes a base64 or percent-encoded data: URI while enforcing maxBytes.
func DecodeDataURI(uri string, maxBytes int) (ResolvedResource, error) {
	if len(uri) < 5 || !strings.EqualFold(uri[:5], "data:") {
		return ResolvedResource{}, newError(ErrResourceDenied, "malformed data URI")
	}
	rest := uri[5:]
	comma := strings.IndexByte(rest, ',')
	if comma < 0 {
		return ResolvedResource{}, newError(ErrResourceDenied, "data URI missing comma separator")
	}
	meta := rest[:comma]
	payload := rest[comma+1:]

	isBase64 := false
	mimeType := ""
	for idx, part := range strings.Split(meta, ";") {
		p := strings.TrimSpace(part)
		if idx == 0 && p != "" && strings.Contains(p, "/") {
			mimeType = strings.ToLower(p)
		} else if strings.EqualFold(p, "base64") {
			isBase64 = true
		}
	}

	if maxBytes < 0 {
		maxBytes = 0
	}

	var decoded []byte
	if isBase64 {
		var cleaned strings.Builder
		cleaned.Grow(len(payload))
		for i := 0; i < len(payload); i++ {
			c := payload[i]
			if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f' {
				continue
			}
			cleaned.WriteByte(c)
		}
		cleanStr := cleaned.String()
		estimated := (len(cleanStr) / 4) * 3
		if estimated > maxBytes+3 {
			return ResolvedResource{}, newError(ErrLimitExceeded, fmt.Sprintf("data URI decoded size exceeds limit of %d bytes", maxBytes))
		}
		var err error
		if len(cleanStr)%4 == 0 {
			decoded, err = base64.StdEncoding.DecodeString(cleanStr)
		} else {
			decoded, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(cleanStr, "="))
		}
		if err != nil {
			return ResolvedResource{}, newError(ErrRender, fmt.Sprintf("invalid base64 in data URI: %v", err))
		}
		if len(decoded) > maxBytes {
			return ResolvedResource{}, newError(ErrLimitExceeded, fmt.Sprintf("data URI decoded size %d exceeds limit of %d bytes", len(decoded), maxBytes))
		}
	} else {
		decoded = percentDecodeBytes(payload)
		if len(decoded) > maxBytes {
			return ResolvedResource{}, newError(ErrLimitExceeded, fmt.Sprintf("data URI payload %d exceeds limit of %d bytes", len(decoded), maxBytes))
		}
	}

	return ResolvedResource{
		Bytes:    decoded,
		MIMEType: mimeType,
	}, nil
}

func percentDecodeBytes(input string) []byte {
	out := make([]byte, 0, len(input))
	for i := 0; i < len(input); {
		if input[i] == '%' && i+2 < len(input) {
			hi, ok1 := hexVal(input[i+1])
			lo, ok2 := hexVal(input[i+2])
			if ok1 && ok2 {
				out = append(out, (hi<<4)|lo)
				i += 3
				continue
			}
		}
		out = append(out, input[i])
		i++
	}
	return out
}

func hexVal(b byte) (byte, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	case b >= 'A' && b <= 'F':
		return b - 'A' + 10, true
	default:
		return 0, false
	}
}

func guessMIMEFromName(name string) string {
	clean := name
	if idx := strings.IndexAny(clean, "?#"); idx >= 0 {
		clean = clean[:idx]
	}
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(strings.ReplaceAll(clean, "\\", "/")), "."))
	switch ext {
	case "png":
		return "image/png"
	case "jpg", "jpeg":
		return "image/jpeg"
	case "svg":
		return "image/svg+xml"
	case "css":
		return "text/css"
	case "html", "htm":
		return "text/html"
	case "ttf":
		return "font/ttf"
	case "otf":
		return "font/otf"
	default:
		return ""
	}
}
