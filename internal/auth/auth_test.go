package auth

import (
	"crypto/tls"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/elda27/vibe-planet/internal/config"
)

// @owasp OWASP-A04-01, ASVS-V06-04, ASVS-V11-04
func TestArgon2idPasswordHashing(t *testing.T) {
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("expected short password to be rejected")
	}
	hash, err := HashPassword("correct-horse-battery-staple!")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if !VerifyPassword(hash, "correct-horse-battery-staple!") {
		t.Fatal("expected valid password to verify")
	}
	if VerifyPassword(hash, "wrong-password-attempt!") {
		t.Fatal("expected wrong password to fail")
	}
}

// @owasp OWASP-A06-01, ASVS-V02-08
func TestRateLimiter(t *testing.T) {
	rl := NewRateLimiter()
	for i := 0; i < 3; i++ {
		if !rl.Allow("ip:1.2.3.4", 3, time.Minute) {
			t.Fatalf("attempt %d should be allowed", i)
		}
	}
	if rl.Allow("ip:1.2.3.4", 3, time.Minute) {
		t.Fatal("4th attempt should be rate-limited")
	}
	if !rl.Allow("ip:5.6.7.8", 3, time.Minute) {
		t.Fatal("different key should be allowed")
	}
}

// @owasp OWASP-A01-12, OWASP-A02-01, ASVS-V03-03, ASVS-V03-04, ASVS-V03-05
func TestSecurityHeadersAndCSRF(t *testing.T) {
	h := SecurityHeaders(true)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://vibe-planet.example.com/", nil))

	if rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("missing X-Frame-Options: DENY")
	}
	if rec.Header().Get("Strict-Transport-Security") == "" {
		t.Fatalf("missing HSTS header")
	}
	if rec.Header().Get("Content-Security-Policy") == "" {
		t.Fatalf("missing CSP header")
	}

	svc := &Service{cfg: config.ServerConfig{BaseURL: "https://vibe-planet.example.com"}}
	goodReq := httptest.NewRequest(http.MethodPost, "https://vibe-planet.example.com/api/v1/tasks", nil)
	goodReq.Header.Set("Origin", "https://vibe-planet.example.com")
	goodReq.Header.Set("Sec-Fetch-Site", "same-origin")
	if !svc.validSameOrigin(goodReq) {
		t.Fatal("expected same-origin request to pass CSRF check")
	}

	evilReq := httptest.NewRequest(http.MethodPost, "https://vibe-planet.example.com/api/v1/tasks", nil)
	evilReq.Header.Set("Origin", "https://evil.example")
	evilReq.Header.Set("Sec-Fetch-Site", "cross-site")
	if svc.validSameOrigin(evilReq) {
		t.Fatal("expected cross-origin request to be blocked")
	}
}

// @owasp OWASP-A06-03, ASVS-V04-04
func TestClientIPTrustedProxiesAndSpoofing(t *testing.T) {
	svc := &Service{
		trustedProxies: parseTrustedProxies([]string{"10.0.0.0/8", "127.0.0.1/32"}),
	}

	// 1. Untrusted peer cannot spoof CF-Connecting-IP or X-Forwarded-For
	untrusted := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	untrusted.RemoteAddr = "203.0.113.50:54321"
	untrusted.Header.Set("CF-Connecting-IP", "198.51.100.1")
	untrusted.Header.Set("X-Forwarded-For", "198.51.100.2")
	if got := svc.ClientIP(untrusted); got != "203.0.113.50" {
		t.Fatalf("expected untrusted peer IP 203.0.113.50, got %s", got)
	}

	// 2. Trusted proxy (e.g. cloudflared Pod) honors CF-Connecting-IP over non-TLS hop
	trusted := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	trusted.RemoteAddr = "10.42.0.15:44444"
	trusted.Header.Set("CF-Connecting-IP", "198.51.100.9")
	if got := svc.ClientIP(trusted); got != "198.51.100.9" {
		t.Fatalf("expected CF-Connecting-IP 198.51.100.9 from trusted proxy, got %s", got)
	}

	// 3. Direct TLS listener (:8443) NEVER trusts CF-Connecting-IP even from internal IP
	directTLS := httptest.NewRequest(http.MethodPost, "/api/v1/agent/challenge", nil)
	directTLS.RemoteAddr = "10.42.0.15:44444"
	directTLS.TLS = &tls.ConnectionState{}
	directTLS.Header.Set("CF-Connecting-IP", "198.51.100.99")
	if got := svc.ClientIP(directTLS); got != "10.42.0.15" {
		t.Fatalf("expected direct TLS request to ignore CF-Connecting-IP, got %s", got)
	}
}

// @owasp OWASP-A06-01, ASVS-V02-08
func TestRateLimiterPrunesExpiredBuckets(t *testing.T) {
	rl := NewRateLimiter()
	for i := 0; i < 50; i++ {
		rl.Allow(fmt.Sprintf("k:%d", i), 5, 5*time.Millisecond)
	}
	time.Sleep(15 * time.Millisecond)
	rl.mu.Lock()
	rl.pruneLocked(time.Now())
	remaining := len(rl.buckets)
	rl.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected expired rate limiter buckets to be pruned, %d remained", remaining)
	}
}

// @owasp OWASP-A01-15, ASVS-V12-02, ASVS-V13-01
func TestOIDCSSRFValidation(t *testing.T) {
	blocked := []string{
		"http://sso.example.com",
		"http://127.0.0.1:8080/realms/test",
		"https://127.0.0.1/realms/test",
		"https://localhost/realms/test",
		"https://169.254.169.254/latest/meta-data/",
		"http://169.254.169.254/latest/meta-data/",
		"https://[fe80::1]/",
		"https://[fd00:ec2::254]/",
		"https://0.0.0.0/",
		"https://user:pass@sso.example.com",
	}
	for _, u := range blocked {
		if err := ValidateOIDCIssuerURL(u, false); err == nil {
			t.Fatalf("expected ValidateOIDCIssuerURL(%q, false) to fail", u)
		}
	}

	allowed := []string{
		"https://sso.example.com/realms/example",
		"https://accounts.google.com",
	}
	for _, u := range allowed {
		if err := ValidateOIDCIssuerURL(u, false); err != nil {
			t.Fatalf("expected ValidateOIDCIssuerURL(%q, false) to succeed, got %v", u, err)
		}
	}
}

// @owasp OWASP-A02-01, ASVS-V03-01, ASVS-V03-03, ASVS-V03-04
func TestSecurityHeadersHTTPvsHTTPS(t *testing.T) {
	noop := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	// HTTP mode should still include all defense-in-depth headers except HSTS
	recHTTP := httptest.NewRecorder()
	SecurityHeaders(false)(noop).ServeHTTP(recHTTP, httptest.NewRequest(http.MethodGet, "http://localhost:8080/", nil))
	if recHTTP.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("expected X-Content-Type-Options: nosniff, got %q", recHTTP.Header().Get("X-Content-Type-Options"))
	}
	if recHTTP.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("expected X-Frame-Options: DENY, got %q", recHTTP.Header().Get("X-Frame-Options"))
	}
	if recHTTP.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("expected Referrer-Policy: no-referrer, got %q", recHTTP.Header().Get("Referrer-Policy"))
	}
	if recHTTP.Header().Get("Strict-Transport-Security") != "" {
		t.Fatalf("expected no HSTS header on non-HTTPS listener, got %q", recHTTP.Header().Get("Strict-Transport-Security"))
	}
	csp := recHTTP.Header().Get("Content-Security-Policy")
	for _, directive := range []string{"default-src 'self'", "script-src 'self'", "frame-ancestors 'none'", "base-uri 'self'", "form-action 'self'"} {
		if !containsSubstring(csp, directive) {
			t.Fatalf("expected CSP to contain %q, got %q", directive, csp)
		}
	}
}

// @owasp OWASP-A01-12, OWASP-A10-03, ASVS-V03-05
func TestCSRFValidSameOriginEdgeCases(t *testing.T) {
	svc := &Service{cfg: config.ServerConfig{BaseURL: "https://vibe-planet.example.com"}}

	cases := []struct {
		name         string
		host         string
		origin       string
		referer      string
		secFetchSite string
		want         bool
	}{
		{
			name:         "same-origin Origin and Sec-Fetch-Site",
			host:         "vibe-planet.example.com",
			origin:       "https://vibe-planet.example.com",
			secFetchSite: "same-origin",
			want:         true,
		},
		{
			name:         "subdomain spoofing Origin blocked",
			host:         "vibe-planet.example.com",
			origin:       "https://vibe-planet.example.com.evil.com",
			secFetchSite: "cross-site",
			want:         false,
		},
		{
			name:         "same-site cross-subdomain Sec-Fetch-Site blocked",
			host:         "vibe-planet.example.com",
			origin:       "https://vibe-planet.example.com",
			secFetchSite: "same-site",
			want:         false,
		},
		{
			name:    "cross-origin Referer without Origin blocked",
			host:    "vibe-planet.example.com",
			referer: "https://attacker.example/csrf.html",
			want:    false,
		},
		{
			name:    "same-origin Referer without Origin allowed",
			host:    "vibe-planet.example.com",
			referer: "https://vibe-planet.example.com/settings",
			want:    true,
		},
		{
			name:   "malformed Origin blocked",
			host:   "vibe-planet.example.com",
			origin: "://bad-origin",
			want:   false,
		},
		{
			name:   "local port-forward Host match allowed",
			host:   "127.0.0.1:8080",
			origin: "http://127.0.0.1:8080",
			want:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "https://vibe-planet.example.com/api/v1/tasks", nil)
			req.Host = tc.host
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.referer != "" {
				req.Header.Set("Referer", tc.referer)
			}
			if tc.secFetchSite != "" {
				req.Header.Set("Sec-Fetch-Site", tc.secFetchSite)
			}
			if got := svc.ValidSameOrigin(req); got != tc.want {
				t.Fatalf("ValidSameOrigin() = %v, want %v", got, tc.want)
			}
		})
	}
}

// @owasp OWASP-A04-01, OWASP-A10-03, ASVS-V06-04
func TestVerifyPasswordRejectsMalformedHashes(t *testing.T) {
	malformed := []string{
		"",
		"not-a-hash",
		"$argon2id$v=19$m=65536,t=3,p=2$invalid-b64$invalid-b64",
		"$bcrypt$v=19$m=65536,t=3,p=2$AAAA$BBBB",
		"$argon2id$v=99$m=65536,t=3,p=2$AAAA$BBBB",
		"$argon2id$v=19$m=0,t=0,p=0$AAAA$BBBB",
	}
	for _, h := range malformed {
		if VerifyPassword(h, "correct-horse-battery-staple!") {
			t.Fatalf("expected malformed hash %q to fail verification", h)
		}
	}
}

// @owasp OWASP-A05-04, ASVS-V02-01
func TestUsernameValidationRejectsInjectionAndTraversal(t *testing.T) {
	invalid := []string{
		"",
		"a",
		"-leading-dash",
		"../etc/passwd",
		"admin; DROP TABLE users;--",
		"<script>alert(1)</script>",
		"admin user",
		"UpperCaseNotNormalized",
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", // 50 chars > 49
	}
	for _, u := range invalid {
		if ValidUsername(u) {
			t.Fatalf("expected ValidUsername(%q) to be false", u)
		}
	}

	valid := []string{"ab", "alice", "dev.user-01_test"}
	for _, u := range valid {
		if !ValidUsername(u) {
			t.Fatalf("expected ValidUsername(%q) to be true", u)
		}
	}
}

func containsSubstring(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
