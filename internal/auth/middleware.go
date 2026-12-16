package auth

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
)

type ctxKey struct{}

func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(Principal)
	return p, ok
}

// SecurityHeaders adds defense-in-depth HTTP headers to every response.
func SecurityHeaders(isHTTPS bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("X-Frame-Options", "DENY")
			h.Set("Referrer-Policy", "no-referrer")
			h.Set("Permissions-Policy", "camera=(), microphone=(self), geolocation=(), payment=()")
			h.Set("Content-Security-Policy",
				"default-src 'self'; "+
					"script-src 'self'; "+
					"style-src 'self' 'unsafe-inline'; "+
					"img-src 'self' data:; "+
					"font-src 'self' data:; "+
					"connect-src 'self'; "+
					"frame-ancestors 'none'; "+
					"base-uri 'self'; "+
					"form-action 'self'")
			if isHTTPS {
				h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
			}
			if strings.HasPrefix(r.URL.Path, "/api/") {
				h.Set("Cache-Control", "no-store")
				h.Set("Pragma", "no-cache")
			}
			next.ServeHTTP(w, r)
		})
	}
}

// SanitizePostAuthRedirect restricts post-authentication redirects to safe,
// same-origin relative paths and rejects external URLs, protocol-relative URLs,
// backslash tricks, and header injection characters.
func SanitizePostAuthRedirect(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || !strings.HasPrefix(s, "/") {
		return "/"
	}
	if strings.HasPrefix(s, "//") || strings.HasPrefix(s, `/\`) || strings.Contains(s, `\`) {
		return "/"
	}
	if strings.ContainsAny(s, "\r\n\x00") {
		return "/"
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return "/"
	}
	return s
}

// RequireAuth enforces user authentication and CSRF protection on state-changing cookie requests.
func (s *Service) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := s.AuthenticateRequest(r)
		if !ok {
			http.Error(w, `{"error":"authentication required"}`, http.StatusUnauthorized)
			return
		}
		// CSRF origin verification for cookie/browser-authenticated mutations (session & Cloudflare Access)
		if (p.AuthMethod == "session" || p.AuthMethod == "cf_access") && isStateChanging(r.Method) {
			if !s.validSameOrigin(r) {
				slog.Warn("security: csrf origin check failed",
					"method", r.Method,
					"path", r.URL.Path,
					"ip", s.ClientIP(r),
					"user_id", p.User.ID,
					"origin", r.Header.Get("Origin"),
					"sec_fetch_site", r.Header.Get("Sec-Fetch-Site"),
				)
				http.Error(w, `{"error":"cross-origin request blocked"}`, http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), p)))
	})
}

func isStateChanging(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

// ValidSameOrigin checks Sec-Fetch-Site / Origin / Referer for CSRF protection.
func (s *Service) ValidSameOrigin(r *http.Request) bool {
	return s.validSameOrigin(r)
}

func (s *Service) validSameOrigin(r *http.Request) bool {
	if sfs := r.Header.Get("Sec-Fetch-Site"); sfs != "" && sfs != "same-origin" && sfs != "none" {
		return false
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		// Non-browser or same-origin requests without Origin header; check Referer if present
		ref := strings.TrimSpace(r.Header.Get("Referer"))
		if ref == "" {
			return true
		}
		u, err := url.Parse(ref)
		if err != nil {
			return false
		}
		origin = u.Scheme + "://" + u.Host
	}
	if strings.EqualFold(strings.TrimRight(origin, "/"), s.cfg.BaseURL) {
		return true
	}
	// Also allow exact Host header match (e.g. local port-forward), while rejecting scheme downgrade for configured HTTPS BaseURL host.
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if baseURL, err := url.Parse(s.cfg.BaseURL); err == nil && baseURL.Host != "" && strings.EqualFold(u.Host, baseURL.Host) {
		return strings.EqualFold(u.Scheme, baseURL.Scheme)
	}
	return strings.EqualFold(u.Host, r.Host)
}
