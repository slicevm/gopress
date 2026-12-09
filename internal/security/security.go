package security

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
)

var (
	ErrPathTraversal  = errors.New("security: path escapes allowed root directory")
	ErrNullByte       = errors.New("security: path contains null byte")
	ErrSSRFBlocked    = errors.New("security: outbound request blocked by SSRF policy")
	ErrHostNotAllowed = errors.New("security: outbound host not in capability allowlist")
	ErrInvalidIdent   = errors.New("security: invalid SQL identifier")
)

// SafeJoin resolves rel inside root and guarantees the cleaned path cannot escape root.
func SafeJoin(root, rel string) (string, error) {
	if strings.ContainsRune(rel, 0) || strings.ContainsRune(root, 0) {
		return "", ErrNullByte
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("security: resolve root: %w", err)
	}
	absRoot = filepath.Clean(absRoot)

	// Normalize slash style and strip leading slashes so rel is always relative.
	normRel := strings.ReplaceAll(rel, "\\", "/")
	if strings.Contains(normRel, ":") {
		// Reject Windows drive-letter or ADS tricks inside relative path.
		return "", ErrPathTraversal
	}
	normRel = strings.TrimLeft(normRel, "/")

	joined := filepath.Clean(filepath.Join(absRoot, filepath.FromSlash(normRel)))

	// Verify joined is equal to absRoot or strictly inside absRoot + separator.
	if joined != absRoot && !strings.HasPrefix(joined, absRoot+string(filepath.Separator)) {
		return "", ErrPathTraversal
	}
	return joined, nil
}

// ValidateSQLIdentifier strictly validates table/column identifiers ([A-Za-z_][A-Za-z0-9_]*).
func ValidateSQLIdentifier(ident string) error {
	if len(ident) == 0 || len(ident) > 64 {
		return ErrInvalidIdent
	}
	for i, r := range ident {
		isLetter := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_'
		isDigit := r >= '0' && r <= '9'
		if i == 0 && !isLetter {
			return ErrInvalidIdent
		}
		if !isLetter && !isDigit {
			return ErrInvalidIdent
		}
	}
	return nil
}

// ConstantTimeEqual compares two strings in constant time to prevent timing attacks.
func ConstantTimeEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// OutboundPolicy defines SSRF and capability-allowlist controls for outbound HTTP (wp_remote_*).
type OutboundPolicy struct {
	AllowPrivateNetworks bool
	AllowedHosts         []string // Exact host or "*.example.com"; empty means any public host if AllowAnyPublic=true
	AllowAnyPublic       bool
}

// ValidateOutboundURL verifies scheme, host capability allowlist, and blocks private/loopback/metadata IPs.
func ValidateOutboundURL(rawURL string, policy OutboundPolicy) (*url.URL, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("security: invalid url: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("%w: unsupported scheme %q", ErrSSRFBlocked, u.Scheme)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return nil, fmt.Errorf("%w: empty host", ErrSSRFBlocked)
	}

	if !policy.AllowPrivateNetworks {
		if host == "localhost" || strings.HasSuffix(host, ".localhost") || host == "metadata.google.internal" {
			return nil, fmt.Errorf("%w: blocked host %q", ErrSSRFBlocked, host)
		}
		if ip := net.ParseIP(host); ip != nil {
			if isPrivateOrSpecialIP(ip) {
				return nil, fmt.Errorf("%w: private/special IP %s", ErrSSRFBlocked, ip.String())
			}
		} else {
			ips, err := net.LookupIP(host)
			if err == nil {
				for _, ip := range ips {
					if isPrivateOrSpecialIP(ip) {
						return nil, fmt.Errorf("%w: host %q resolved to private IP %s", ErrSSRFBlocked, host, ip.String())
					}
				}
			}
		}
	}

	if len(policy.AllowedHosts) > 0 {
		if !hostMatchesAllowlist(host, policy.AllowedHosts) {
			return nil, fmt.Errorf("%w: %q", ErrHostNotAllowed, host)
		}
	} else if !policy.AllowAnyPublic {
		return nil, fmt.Errorf("%w: default-deny outbound policy", ErrHostNotAllowed)
	}

	return u, nil
}

func isPrivateOrSpecialIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	return ip.IsLoopback() ||
		ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsUnspecified()
}

func hostMatchesAllowlist(host string, patterns []string) bool {
	for _, pat := range patterns {
		p := strings.ToLower(strings.TrimSpace(pat))
		if p == "" {
			continue
		}
		if p == host {
			return true
		}
		if strings.HasPrefix(p, "*.") {
			suffix := p[1:] // ".example.com"
			if strings.HasSuffix(host, suffix) && len(host) > len(suffix) {
				return true
			}
		}
	}
	return false
}

// RedactSecrets replaces any known secret values in output text with [REDACTED].
func RedactSecrets(text string, secrets []string) string {
	out := text
	for _, s := range secrets {
		if len(s) >= 6 {
			out = strings.ReplaceAll(out, s, "[REDACTED]")
		}
	}
	return out
}

// HeadersMiddleware attaches baseline defensive HTTP headers and blocks raw path traversal probes.
func HeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("X-Powered-By", "GoPress")
		rawPath := r.URL.Path
		if r.RequestURI != "" {
			if idx := strings.IndexByte(r.RequestURI, '?'); idx >= 0 {
				rawPath = r.RequestURI[:idx]
			} else {
				rawPath = r.RequestURI
			}
		}
		lowPath := strings.ToLower(rawPath)
		if strings.Contains(lowPath, "/../") || strings.HasSuffix(lowPath, "/..") ||
			strings.Contains(lowPath, "\\..") || strings.Contains(lowPath, "%2e%2e") {
			http.Error(w, "400 Bad Request: path traversal blocked", http.StatusBadRequest)
			return
		}
		next.ServeHTTP(w, r)
	})
}
