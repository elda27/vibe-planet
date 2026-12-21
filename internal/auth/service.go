package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/elda27/vibe-planet/internal/config"
	vpcrypto "github.com/elda27/vibe-planet/internal/crypto"
	"github.com/elda27/vibe-planet/internal/netproxy"
	"github.com/elda27/vibe-planet/internal/store"
	"golang.org/x/crypto/argon2"
)

var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,48}$`)

// Principal represents the authenticated tenant user for the current request.
type Principal struct {
	User              store.User
	AuthMethod        string    // session, pat, cf_access
	SessionAuthMethod string    // password, passkey, oidc, cf_access
	SessionID         string
	SessionCreatedAt  time.Time
	ReauthAt          time.Time
	Scopes            []string
}

func (p Principal) HasScope(scope string) bool {
	if p.AuthMethod != "pat" {
		return true
	}
	for _, s := range p.Scopes {
		if s == scope {
			return true
		}
	}
	return false
}

const runtimeSettingsKey = "runtime_settings"

// Service coordinates local passwords, sessions, OIDC, Cloudflare Access JWTs, Passkeys, and PATs.
type Service struct {
	cfg            config.ServerConfig
	baseRuntime    config.RuntimeSettings
	encKey         [32]byte
	store          AuthStore
	passkeys       *PasskeyManager
	limiter        *RateLimiter
	trustedProxies []*net.IPNet
	proxyMgr       *netproxy.Manager

	mu               sync.RWMutex
	runtime          config.RuntimeSettings
	dbOverride       bool
	oidc             *OIDCProvider
	oidcInitErr      string
	cfAccess         *CFAccessVerifier
	reauthAt         map[string]time.Time
	onSessionRevoked func(userID, sessionID string)
}

func NewService(ctx context.Context, cfg config.ServerConfig, st AuthStore) (*Service, error) {
	if isNilAuthStore(st) {
		st = nil
	}
	baseRS := cfg.RuntimeSettings()
	svc := &Service{
		cfg:            cfg,
		baseRuntime:    baseRS,
		runtime:        baseRS,
		encKey:         vpcrypto.DeriveKey(cfg.MasterSecret()),
		store:          st,
		limiter:        NewRateLimiter(),
		trustedProxies: parseTrustedProxies(cfg.TrustedProxyCIDRs),
		proxyMgr:       netproxy.NewManager(baseRS.OutboundProxy),
		reauthAt:       make(map[string]time.Time),
	}

	pm, err := NewPasskeyManager(cfg)
	if err != nil {
		return nil, fmt.Errorf("init passkeys: %w", err)
	}
	svc.passkeys = pm

	// Load persisted runtime settings override from PostgreSQL if present.
	activeRS := baseRS
	fromDB := false
	if st != nil {
		if rec, err := st.GetSystemSetting(ctx, runtimeSettingsKey); err == nil && len(rec.EncryptedBlob) > 0 {
			if plain, decErr := vpcrypto.Decrypt(svc.encKey, rec.EncryptedBlob); decErr == nil {
				var saved config.RuntimeSettings
				if unmErr := json.Unmarshal(plain, &saved); unmErr == nil {
					activeRS = normalizeRuntimeSettings(saved)
					fromDB = true
				} else {
					slog.Warn("failed to parse persisted runtime settings; using startup config", "err", unmErr)
				}
			} else {
				slog.Warn("failed to decrypt persisted runtime settings; using startup config", "err", decErr)
			}
		} else if err != nil && !errors.Is(err, store.ErrNotFound) {
			slog.Warn("failed to read persisted runtime settings; using startup config", "err", err)
		}
	}
	svc.runtime = activeRS
	svc.dbOverride = fromDB
	svc.proxyMgr.Update(activeRS.OutboundProxy)

	if activeRS.OIDC.Enabled {
		op, err := NewOIDCProviderWithProxy(ctx, cfg.BaseURL, activeRS.OIDC, cfg.AllowInsecureOIDC, svc.proxyMgr)
		if err != nil {
			if fromDB {
				slog.Warn("persisted OIDC settings failed to initialize; keeping server up so admin can fix in Settings", "err", err)
				svc.oidcInitErr = err.Error()
			} else {
				return nil, fmt.Errorf("init oidc: %w", err)
			}
		} else {
			svc.oidc = op
		}
	}

	if activeRS.CloudflareAccess.Enabled {
		cf, err := NewCFAccessVerifierWithProxy(ctx, activeRS.CloudflareAccess, cfg.AllowInsecureOIDC, svc.proxyMgr)
		if err != nil {
			if fromDB {
				slog.Warn("persisted Cloudflare Access verifier failed to initialize", "err", err)
			} else {
				return nil, fmt.Errorf("init cloudflare access verifier: %w", err)
			}
		} else {
			svc.cfAccess = cf
		}
	}

	if cfg.BootstrapUsername != "" && cfg.BootstrapPassword != "" && st != nil {
		hash, err := HashPassword(cfg.BootstrapPassword)
		if err != nil {
			return nil, fmt.Errorf("hash bootstrap password: %w", err)
		}
		if _, err := st.UpsertBootstrapAdmin(ctx, cfg.BootstrapUsername, cfg.BootstrapEmail, hash); err != nil {
			return nil, fmt.Errorf("bootstrap admin: %w", err)
		}
	}

	return svc, nil
}

func normalizeRuntimeSettings(rs config.RuntimeSettings) config.RuntimeSettings {
	if rs.SessionTTLHours <= 0 {
		rs.SessionTTLHours = 168
	}
	if rs.AgentCertTTLDays <= 0 {
		rs.AgentCertTTLDays = 14
	}
	rs.OIDC.DisplayName = strings.TrimSpace(rs.OIDC.DisplayName)
	if rs.OIDC.DisplayName == "" {
		rs.OIDC.DisplayName = "SSO (OIDC)"
	}
	rs.OIDC.IssuerURL = strings.TrimRight(strings.TrimSpace(rs.OIDC.IssuerURL), "/")
	rs.OIDC.ClientID = strings.TrimSpace(rs.OIDC.ClientID)
	rs.OIDC.ClientSecret = strings.TrimSpace(rs.OIDC.ClientSecret)
	rs.OIDC.GroupsClaim = strings.TrimSpace(rs.OIDC.GroupsClaim)
	if rs.OIDC.GroupsClaim == "" {
		rs.OIDC.GroupsClaim = "groups"
	}
	rs.OIDC.Scopes = cleanStringList(rs.OIDC.Scopes)
	if len(rs.OIDC.Scopes) == 0 {
		rs.OIDC.Scopes = []string{"openid", "profile", "email"}
	}
	rs.OIDC.AdminGroups = cleanStringList(rs.OIDC.AdminGroups)
	rs.OIDC.AllowedGroups = cleanStringList(rs.OIDC.AllowedGroups)

	rs.CloudflareAccess.TeamDomain = strings.TrimRight(strings.TrimSpace(rs.CloudflareAccess.TeamDomain), "/")
	rs.CloudflareAccess.Audience = strings.TrimSpace(rs.CloudflareAccess.Audience)
	rs.OutboundProxy = config.NormalizeOutboundProxyConfig(rs.OutboundProxy)
	return rs
}

func validateRuntimeSettings(rs config.RuntimeSettings, allowInsecureOIDC bool) error {
	if rs.SessionTTLHours < 1 || rs.SessionTTLHours > 8760 {
		return errors.New("session_ttl_hours must be between 1 and 8760")
	}
	if rs.AgentCertTTLDays < 1 || rs.AgentCertTTLDays > 365 {
		return errors.New("agent_cert_ttl_days must be between 1 and 365")
	}
	if err := config.ValidateOutboundProxyConfig(rs.OutboundProxy); err != nil {
		return err
	}
	if rs.OIDC.Enabled {
		if err := ValidateOIDCIssuerURL(rs.OIDC.IssuerURL, allowInsecureOIDC); err != nil {
			return fmt.Errorf("OIDC %w", err)
		}
		if rs.OIDC.ClientID == "" {
			return errors.New("OIDC client_id is required when OIDC is enabled")
		}
	}
	if rs.CloudflareAccess.Enabled {
		if rs.CloudflareAccess.TeamDomain == "" {
			return errors.New("Cloudflare Access team_domain is required when enabled")
		}
		if err := ValidateOIDCIssuerURL(rs.CloudflareAccess.TeamDomain, false); err != nil {
			return fmt.Errorf("Cloudflare Access team_domain: %w", err)
		}
		if rs.CloudflareAccess.Audience == "" {
			return errors.New("Cloudflare Access audience (AUD) is required when enabled")
		}
	}
	return nil
}

func cleanStringList(items []string) []string {
	out := make([]string, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, raw := range items {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func (s *Service) Config() config.ServerConfig    { return s.cfg }
func (s *Service) Store() AuthStore               { return s.store }
func (s *Service) ProxyManager() *netproxy.Manager { return s.proxyMgr }

func (s *Service) SetSessionRevokedHook(fn func(userID, sessionID string)) {
	s.mu.Lock()
	s.onSessionRevoked = fn
	s.mu.Unlock()
}

func (s *Service) NotifySessionRevoked(userID, sessionID string) {
	s.mu.Lock()
	if sessionID != "" {
		delete(s.reauthAt, sessionID)
	}
	fn := s.onSessionRevoked
	s.mu.Unlock()
	if fn != nil {
		fn(userID, sessionID)
	}
}

func (s *Service) MarkSessionReauthenticated(sessionID string) {
	if sessionID == "" {
		return
	}
	s.mu.Lock()
	s.reauthAt[sessionID] = time.Now().UTC()
	s.mu.Unlock()
}

func (s *Service) SessionIdleTimeout() time.Duration {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m := s.runtime.SessionIdleTimeoutMinutes
	if m <= 0 {
		m = 24 * 60 // default 24 hours idle timeout independent of 7-day absolute TTL
	}
	return time.Duration(m) * time.Minute
}

func (s *Service) StepUpWindow() time.Duration {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m := s.runtime.StepUpWindowMinutes
	if m <= 0 {
		m = 15
	}
	return time.Duration(m) * time.Minute
}

func (s *Service) RequireStepUpEnabled() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.runtime.RequireStepUpAuth
}

func (s *Service) RequireMFAEnabled() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.runtime.RequireMFAForPrivileged
}

func (s *Service) RequireInteractivePTY() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.runtime.RequireInteractivePTY
}

func (s *Service) MaxPTYsPerUser() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.runtime.MaxPTYsPerUser <= 0 {
		return 8
	}
	return s.runtime.MaxPTYsPerUser
}

func (s *Service) PTYIdleTimeout() time.Duration {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m := s.runtime.PTYIdleTimeoutMinutes
	if m <= 0 {
		return 30 * time.Minute
	}
	return time.Duration(m) * time.Minute
}

// RequirePrivilegedMFA verifies that the principal authenticated using a phishing-resistant
// or multi-factor method (Passkey/WebAuthn, OIDC MFA, or Cloudflare Access) when enforced.
func (s *Service) RequirePrivilegedMFA(p Principal) error {
	if !s.RequireMFAEnabled() {
		return nil
	}
	if p.AuthMethod == "cf_access" {
		return nil
	}
	if p.AuthMethod == "session" {
		switch p.SessionAuthMethod {
		case "passkey", "oidc", "cf_access":
			return nil
		}
	}
	return errors.New("passkey or MFA authentication is required for privileged operations")
}

// RequireRecentReauth enforces step-up re-authentication within the configured StepUpWindow.
func (s *Service) RequireRecentReauth(p Principal) error {
	if !s.RequireStepUpEnabled() {
		return nil
	}
	if p.AuthMethod != "session" {
		return errors.New("interactive re-authentication required")
	}
	reauth := p.ReauthAt
	if reauth.IsZero() {
		reauth = p.SessionCreatedAt
	}
	if reauth.IsZero() || time.Since(reauth) > s.StepUpWindow() {
		return errors.New("recent re-authentication required (step-up)")
	}
	return nil
}

func (s *Service) RuntimeSettings() (config.RuntimeSettings, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.runtime, s.dbOverride
}

func (s *Service) OIDCEnabled() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.oidc != nil
}

func (s *Service) OIDCInitError() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.oidcInitErr
}

func (s *Service) OIDCDisplayName() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.runtime.OIDC.DisplayName != "" {
		return s.runtime.OIDC.DisplayName
	}
	return "SSO (OIDC)"
}

func (s *Service) CFAccessEnabled() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfAccess != nil
}

func (s *Service) AllowRegistration() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.runtime.AllowRegistration
}

func (s *Service) SessionTTL() time.Duration {
	s.mu.RLock()
	defer s.mu.RUnlock()
	h := s.runtime.SessionTTLHours
	if h <= 0 {
		h = 168
	}
	return time.Duration(h) * time.Hour
}

func (s *Service) AgentCertTTL() time.Duration {
	s.mu.RLock()
	defer s.mu.RUnlock()
	d := s.runtime.AgentCertTTLDays
	if d <= 0 {
		d = 14
	}
	return time.Duration(d) * 24 * time.Hour
}

func (s *Service) getOIDC() *OIDCProvider {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.oidc
}

func (s *Service) getCFAccess() (*CFAccessVerifier, config.CFAccessCfg) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfAccess, s.runtime.CloudflareAccess
}

// ApplyRuntimeSettings validates, tests OIDC discovery when enabled, persists encrypted settings to PostgreSQL,
// and hot-reloads the live auth service without requiring a server restart.
func (s *Service) ApplyRuntimeSettings(ctx context.Context, next config.RuntimeSettings, updatedBy string) error {
	next = normalizeRuntimeSettings(next)
	if err := validateRuntimeSettings(next, s.cfg.AllowInsecureOIDC); err != nil {
		return err
	}

	candidateProxyMgr := netproxy.NewManager(next.OutboundProxy)

	var newOIDC *OIDCProvider
	if next.OIDC.Enabled {
		discCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		op, err := NewOIDCProviderWithProxy(discCtx, s.cfg.BaseURL, next.OIDC, s.cfg.AllowInsecureOIDC, candidateProxyMgr)
		if err != nil {
			return fmt.Errorf("OIDC provider validation failed: %w", err)
		}
		newOIDC = op
	}

	var newCF *CFAccessVerifier
	if next.CloudflareAccess.Enabled {
		cf, err := NewCFAccessVerifierWithProxy(context.Background(), next.CloudflareAccess, s.cfg.AllowInsecureOIDC, s.proxyMgr)
		if err != nil {
			return fmt.Errorf("Cloudflare Access initialization failed: %w", err)
		}
		newCF = cf
	}

	if s.store != nil {
		raw, err := json.Marshal(next)
		if err != nil {
			return fmt.Errorf("encode runtime settings: %w", err)
		}
		enc, err := vpcrypto.Encrypt(s.encKey, raw)
		if err != nil {
			return fmt.Errorf("encrypt runtime settings: %w", err)
		}
		meta, _ := json.Marshal(map[string]any{
			"version":             1,
			"oidc_enabled":        next.OIDC.Enabled,
			"cf_access_enabled":   next.CloudflareAccess.Enabled,
			"allow_registration":  next.AllowRegistration,
			"outbound_proxy_mode": next.OutboundProxy.Mode,
		})
		if err := s.store.PutSystemSetting(ctx, runtimeSettingsKey, meta, enc, updatedBy); err != nil {
			return fmt.Errorf("persist runtime settings: %w", err)
		}
	}

	s.proxyMgr.Update(next.OutboundProxy)
	s.mu.Lock()
	s.runtime = next
	s.dbOverride = true
	s.oidc = newOIDC
	s.oidcInitErr = ""
	s.cfAccess = newCF
	s.mu.Unlock()
	return nil
}

// ResetRuntimeSettings clears the database override and restores the startup file/env configuration.
func (s *Service) ResetRuntimeSettings(ctx context.Context) error {
	if s.store != nil {
		if err := s.store.DeleteSystemSetting(ctx, runtimeSettingsKey); err != nil {
			return fmt.Errorf("delete persisted settings: %w", err)
		}
	}
	base := normalizeRuntimeSettings(s.baseRuntime)
	s.proxyMgr.Update(base.OutboundProxy)

	var newOIDC *OIDCProvider
	var oidcErr string
	if base.OIDC.Enabled {
		discCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		op, err := NewOIDCProviderWithProxy(discCtx, s.cfg.BaseURL, base.OIDC, s.cfg.AllowInsecureOIDC, s.proxyMgr)
		if err != nil {
			oidcErr = err.Error()
		} else {
			newOIDC = op
		}
	}

	var newCF *CFAccessVerifier
	if base.CloudflareAccess.Enabled {
		if cf, err := NewCFAccessVerifierWithProxy(context.Background(), base.CloudflareAccess, s.cfg.AllowInsecureOIDC, s.proxyMgr); err == nil {
			newCF = cf
		}
	}

	s.mu.Lock()
	s.runtime = base
	s.dbOverride = false
	s.oidc = newOIDC
	s.oidcInitErr = oidcErr
	s.cfAccess = newCF
	s.mu.Unlock()
	return nil
}

func (s *Service) SessionCookieName() string {
	if s.cfg.IsHTTPS() {
		return "__Host-vp_session"
	}
	return "vp_session"
}

func (s *Service) FlowCookieName() string {
	if s.cfg.IsHTTPS() {
		return "__Host-vp_flow"
	}
	return "vp_flow"
}

// Argon2id password hashing (RFC 9106 recommended interactive parameters)
const (
	argonTime    = 2
	argonMemory  = 64 * 1024
	argonThreads = 4
	argonKeyLen  = 32
	argonSaltLen = 16
)

var commonWeakPasswords = map[string]struct{}{
	"password123":  {},
	"password1234": {},
	"1234567890":   {},
	"123456789012": {},
	"qwerty1234":   {},
	"qwertyuiop":   {},
	"qwertyuiop12": {},
	"admin12345":   {},
	"letmein123":   {},
	"welcome123":   {},
	"changeme123":  {},
	"vibeplanet":   {},
	"vibe-planet":  {},
	"iloveyou12":   {},
}

// ValidatePasswordPolicy enforces minimum/maximum length, rejects passwords matching/containing
// username or email, and rejects common/trivially weak passwords.
func ValidatePasswordPolicy(password, username, email string) error {
	if len(password) < 10 || len(password) > 128 {
		return errors.New("password must be between 10 and 128 characters")
	}
	lower := strings.ToLower(strings.TrimSpace(password))
	if _, weak := commonWeakPasswords[lower]; weak {
		return errors.New("password is too common; choose a stronger passphrase")
	}
	// Reject single repeated character (e.g. "aaaaaaaaaaaa")
	allSame := true
	first := password[0]
	for i := 1; i < len(password); i++ {
		if password[i] != first {
			allSame = false
			break
		}
	}
	if allSame {
		return errors.New("password must not consist of a single repeated character")
	}
	if u := strings.ToLower(strings.TrimSpace(username)); len(u) >= 3 {
		if lower == u || strings.Contains(lower, u) {
			return errors.New("password must not match or contain your username")
		}
	}
	if e := strings.ToLower(strings.TrimSpace(email)); e != "" {
		if lower == e {
			return errors.New("password must not match your email address")
		}
		if at := strings.IndexByte(e, '@'); at >= 4 {
			if local := e[:at]; strings.Contains(lower, local) {
				return errors.New("password must not contain your email identifier")
			}
		}
	}
	return nil
}

// DummyPasswordHash is used to equalize Argon2id verification timing when an account does not exist.
var DummyPasswordHash = func() string {
	h, _ := HashPassword("dummy-timing-equalization-passphrase-2026!")
	return h
}()

func HashPassword(password string) (string, error) {
	if len(password) < 10 || len(password) > 128 {
		return "", errors.New("password must be between 10 and 128 characters")
	}
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	dk := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(dk),
	), nil
}

func VerifyPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false
	}
	var mem, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &mem, &t, &p); err != nil {
		return false
	}
	if t < 1 || p < 1 || mem < 8*uint32(p) {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) == 0 {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(want) == 0 {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, t, mem, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

func NormalizeUsername(u string) string {
	return strings.ToLower(strings.TrimSpace(u))
}

func ValidUsername(u string) bool {
	return usernamePattern.MatchString(u)
}

func (s *Service) IssueSession(w http.ResponseWriter, r *http.Request, user store.User, method string) (store.Session, error) {
	rawToken, err := vpcrypto.RandomToken("vps_", 32)
	if err != nil {
		return store.Session{}, err
	}
	ttl := s.SessionTTL()
	sess, err := s.store.CreateSession(r.Context(), store.Session{
		UserID:     user.ID,
		TokenHash:  vpcrypto.SHA256Hex(rawToken),
		UserAgent:  truncate(r.UserAgent(), 250),
		IPAddr:     s.ClientIP(r),
		AuthMethod: method,
		ExpiresAt:  time.Now().UTC().Add(ttl),
	})
	if err != nil {
		return store.Session{}, err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     s.SessionCookieName(),
		Value:    rawToken,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cfg.IsHTTPS(),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(ttl.Seconds()),
	})
	s.MarkSessionReauthenticated(sess.ID)
	s.store.RecordAudit(r.Context(), user.ID, "user", "auth.login", "session", sess.ID, s.ClientIP(r), map[string]any{"method": method})
	return sess, nil
}

func (s *Service) ClearSession(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(s.SessionCookieName()); err == nil && c.Value != "" && s.store != nil {
		tokenHash := vpcrypto.SHA256Hex(c.Value)
		if sess, u, err := s.store.GetSessionByTokenHash(r.Context(), tokenHash); err == nil {
			_ = s.store.DeleteSessionByTokenHash(r.Context(), tokenHash)
			s.NotifySessionRevoked(u.ID, sess.ID)
		} else {
			_ = s.store.DeleteSessionByTokenHash(r.Context(), tokenHash)
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name:     s.SessionCookieName(),
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cfg.IsHTTPS(),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

func (s *Service) AuthenticateRequest(r *http.Request) (Principal, bool) {
	if s.store == nil {
		return Principal{}, false
	}
	// 1. Bearer PAT (for CLI / MCP / API automation)
	if authz := r.Header.Get("Authorization"); strings.HasPrefix(authz, "Bearer ") {
		raw := strings.TrimSpace(strings.TrimPrefix(authz, "Bearer "))
		if strings.HasPrefix(raw, "vpt_") {
			pat, u, err := s.store.VerifyPAT(r.Context(), vpcrypto.SHA256Hex(raw))
			if err == nil && !u.Disabled {
				return Principal{User: u, AuthMethod: "pat", Scopes: pat.Scopes}, true
			}
		}
		return Principal{}, false
	}

	// 2. Hardened Session Cookie
	if c, err := r.Cookie(s.SessionCookieName()); err == nil && c.Value != "" {
		sess, u, err := s.store.GetSessionByTokenHash(r.Context(), vpcrypto.SHA256Hex(c.Value))
		if err == nil && !u.Disabled {
			// Enforce idle timeout independently of absolute session TTL (ASVS-V07-07)
			if idleTTL := s.SessionIdleTimeout(); idleTTL > 0 && !sess.LastSeenAt.IsZero() && time.Since(sess.LastSeenAt) > idleTTL {
				slog.Warn("security: session idle timeout exceeded",
					"user_id", u.ID,
					"session_id", sess.ID,
					"ip", s.ClientIP(r),
				)
				_ = s.store.DeleteSessionByID(r.Context(), u.ID, sess.ID)
				s.NotifySessionRevoked(u.ID, sess.ID)
				return Principal{}, false
			}

			// Detect abnormal IP / User-Agent changes on the same session (ASVS-V07-10)
			curIP := s.ClientIP(r)
			curUA := truncate(r.UserAgent(), 250)
			ipChanged := sess.IPAddr != "" && curIP != "" && sess.IPAddr != curIP
			uaChanged := sess.UserAgent != "" && curUA != "" && sess.UserAgent != curUA
			if ipChanged || uaChanged {
				slog.Warn("security: session anomaly detected",
					"user_id", u.ID,
					"session_id", sess.ID,
					"prev_ip", sess.IPAddr,
					"curr_ip", curIP,
					"ip_changed", ipChanged,
					"ua_changed", uaChanged,
				)
				s.mu.RLock()
				strict := s.runtime.StrictSessionBinding
				s.mu.RUnlock()
				if strict && (uaChanged && ipChanged) {
					_ = s.store.DeleteSessionByID(r.Context(), u.ID, sess.ID)
					s.NotifySessionRevoked(u.ID, sess.ID)
					return Principal{}, false
				}
			}

			s.mu.RLock()
			reauth := s.reauthAt[sess.ID]
			s.mu.RUnlock()
			if reauth.IsZero() {
				reauth = sess.CreatedAt
			}
			return Principal{
				User:              u,
				AuthMethod:        "session",
				SessionAuthMethod: sess.AuthMethod,
				SessionID:         sess.ID,
				SessionCreatedAt:  sess.CreatedAt,
				ReauthAt:          reauth,
			}, true
		}
	}

	// 3. Optional Cloudflare Access verified JWT (when AutoLogin is explicitly enabled).
	// Strictly bind accounts by immutable (TeamDomain, sub) identity instead of unverified email lookup
	// to prevent pre-account takeover via user-editable profile emails.
	if cfVerifier, cfCfg := s.getCFAccess(); cfVerifier != nil && cfCfg.Enabled && cfCfg.AutoLogin {
		if jwtToken := r.Header.Get("Cf-Access-Jwt-Assertion"); jwtToken != "" {
			if email, sub, err := cfVerifier.Verify(r.Context(), jwtToken); err == nil && email != "" && sub != "" {
				u, err := s.store.GetUserByOIDC(r.Context(), cfCfg.TeamDomain, sub)
				if errors.Is(err, store.ErrNotFound) {
					uname := deriveSafeUsername(email, cfCfg.TeamDomain+"\x00"+sub)
					u, err = s.store.UpsertOIDCUser(r.Context(), cfCfg.TeamDomain, sub, uname, email, email, "")
				}
				if err == nil && !u.Disabled {
					return Principal{User: u, AuthMethod: "cf_access", SessionAuthMethod: "cf_access"}, true
				}
			}
		}
	}

	return Principal{}, false
}

func (s *Service) AllowAttempt(key string, limit int, window time.Duration) bool {
	return s.limiter.Allow(key, limit, window)
}

func parseTrustedProxies(cidrs []string) []*net.IPNet {
	out := make([]*net.IPNet, 0, len(cidrs))
	for _, raw := range cidrs {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if strings.Contains(raw, "/") {
			if _, ipnet, err := net.ParseCIDR(raw); err == nil {
				out = append(out, ipnet)
			}
		} else if ip := net.ParseIP(raw); ip != nil {
			bits := 32
			if ip.To4() == nil {
				bits = 128
			}
			out = append(out, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
		}
	}
	return out
}

func (s *Service) isTrustedProxy(ip net.IP) bool {
	if ip == nil || len(s.trustedProxies) == 0 {
		return false
	}
	for _, cidr := range s.trustedProxies {
		if cidr.Contains(ip) {
			return true
		}
	}
	return false
}

// ClientIP extracts the normalized client IP, honoring CF-Connecting-IP / X-Forwarded-For
// ONLY when the request arrived over a non-TLS backend hop from a configured TrustedProxyCIDR.
func (s *Service) ClientIP(r *http.Request) string {
	peer := ClientIP(r)
	peerIP := net.ParseIP(peer)
	if r.TLS != nil || !s.isTrustedProxy(peerIP) {
		return peer
	}
	if cf := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cf != "" {
		if ip := net.ParseIP(cf); ip != nil {
			return ip.String()
		}
	}
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		parts := strings.Split(xff, ",")
		// Walk from right-most hop to find the first non-trusted-proxy IP
		for i := len(parts) - 1; i >= 0; i-- {
			cand := strings.TrimSpace(parts[i])
			if ip := net.ParseIP(cand); ip != nil {
				if !s.isTrustedProxy(ip) {
					return ip.String()
				}
			}
		}
		if first := strings.TrimSpace(parts[0]); first != "" {
			if ip := net.ParseIP(first); ip != nil {
				return ip.String()
			}
		}
	}
	return peer
}

// ClientIP extracts the normalized peer IP directly from RemoteAddr without trusting
// spoofable proxy headers. Use Service.ClientIP when TrustedProxyCIDRs should be honored.
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		if ip := net.ParseIP(host); ip != nil {
			return ip.String()
		}
		return host
	}
	if ip := net.ParseIP(strings.TrimSpace(r.RemoteAddr)); ip != nil {
		return ip.String()
	}
	return r.RemoteAddr
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

func deriveSafeUsername(preferred, seed string) string {
	base := strings.ToLower(strings.TrimSpace(preferred))
	if at := strings.Index(base, "@"); at > 0 {
		base = base[:at]
	}
	var b strings.Builder
	for _, r := range base {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
		}
	}
	clean := strings.Trim(b.String(), "._-")
	suffix := vpcrypto.SHA256Hex(seed)[:8]
	if clean == "" {
		return "user-" + suffix
	}
	if len(clean) > 32 {
		clean = clean[:32]
	}
	return clean + "-" + suffix
}

// RateLimiter provides a bounded in-memory sliding-window rate limiter for auth endpoints.
type rateBucket struct {
	hits      []time.Time
	expiresAt time.Time
}

const maxRateLimiterBuckets = 16384

type RateLimiter struct {
	mu          sync.Mutex
	buckets     map[string]*rateBucket
	lastCleanup time.Time
}

func NewRateLimiter() *RateLimiter {
	return &RateLimiter{
		buckets:     make(map[string]*rateBucket),
		lastCleanup: time.Now(),
	}
}

func (rl *RateLimiter) pruneLocked(now time.Time) {
	for k, b := range rl.buckets {
		if now.After(b.expiresAt) {
			delete(rl.buckets, k)
		}
	}
	rl.lastCleanup = now
}

func (rl *RateLimiter) Allow(key string, limit int, window time.Duration) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	now := time.Now()
	if now.Sub(rl.lastCleanup) >= time.Minute || len(rl.buckets) >= maxRateLimiterBuckets {
		rl.pruneLocked(now)
	}
	cutoff := now.Add(-window)
	b, exists := rl.buckets[key]
	if !exists {
		if len(rl.buckets) >= maxRateLimiterBuckets {
			// Bounded memory protection under distributed key-flood attacks: fail closed.
			return false
		}
		b = &rateBucket{}
		rl.buckets[key] = b
	}
	kept := b.hits[:0]
	for _, ts := range b.hits {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= limit {
		b.hits = kept
		if len(kept) > 0 {
			b.expiresAt = kept[len(kept)-1].Add(window)
		} else {
			delete(rl.buckets, key)
		}
		return false
	}
	kept = append(kept, now)
	b.hits = kept
	b.expiresAt = now.Add(window)
	return true
}
