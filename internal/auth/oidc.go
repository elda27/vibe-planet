package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/elda27/vibe-planet/internal/config"
	vpcrypto "github.com/elda27/vibe-planet/internal/crypto"
	"github.com/elda27/vibe-planet/internal/netproxy"
	"github.com/elda27/vibe-planet/internal/store"
	"golang.org/x/oauth2"
)

const oidcFlowKind = "oidc"

// OIDCProvider implements OpenID Connect Authorization Code + PKCE (S256) + Nonce verification.
type OIDCProvider struct {
	cfg      config.OIDCConfig
	provider *oidc.Provider
	verifier *oidc.IDTokenVerifier
	oauth2   oauth2.Config
}

type oidcChallenge struct {
	Verifier string `json:"verifier"`
	Nonce    string `json:"nonce"`
	State    string `json:"state"`
}

var (
	awsIPv6Metadata = net.ParseIP("fd00:ec2::254")
	alibabaMetadata = net.ParseIP("100.100.100.200")
)

func isBlockedSSRFIP(ip net.IP, allowLoopback bool) bool {
	if ip == nil {
		return true
	}
	if ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsInterfaceLocalMulticast() {
		return true
	}
	if ip.Equal(awsIPv6Metadata) || ip.Equal(alibabaMetadata) {
		return true
	}
	if ip.IsLoopback() && !allowLoopback {
		return true
	}
	return false
}

// ValidateOIDCIssuerURL validates an OIDC issuer URL against SSRF targets (cloud metadata,
// link-local, unspecified, and loopback/plaintext HTTP unless allowInsecure is explicitly enabled).
func ValidateOIDCIssuerURL(rawURL string, allowInsecure bool) error {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return errors.New("issuer_url is required")
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return errors.New("issuer_url must be a valid URL")
	}
	if u.User != nil {
		return errors.New("issuer_url must not contain credentials")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" {
		if !allowInsecure || scheme != "http" {
			return errors.New("issuer_url must use https://")
		}
	}
	host := u.Hostname()
	if host == "" {
		return errors.New("issuer_url host is empty")
	}
	if ip := net.ParseIP(host); ip != nil {
		if isBlockedSSRFIP(ip, allowInsecure) {
			return fmt.Errorf("issuer_url target IP %s is blocked", ip.String())
		}
	} else if strings.EqualFold(host, "localhost") && !allowInsecure {
		return errors.New("issuer_url cannot target localhost")
	}
	return nil
}

func newSafeOIDCHTTPClient(allowInsecure bool, proxyMgr *netproxy.Manager, svc netproxy.Service) *http.Client {
	tr := netproxy.NewSafeTransport(netproxy.SafeTransportOptions{
		Service:     svc,
		Manager:     proxyMgr,
		Policy:      netproxy.OIDCPolicy(allowInsecure),
		DialTimeout: 8 * time.Second,
	})
	return &http.Client{
		Timeout:   15 * time.Second,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("too many redirects")
			}
			return ValidateOIDCIssuerURL(req.URL.String(), allowInsecure)
		},
	}
}

func NewOIDCProvider(ctx context.Context, baseURL string, cfg config.OIDCConfig) (*OIDCProvider, error) {
	return NewOIDCProviderWithProxy(ctx, baseURL, cfg, false, nil)
}

func NewOIDCProviderWithOptions(ctx context.Context, baseURL string, cfg config.OIDCConfig, allowInsecure bool) (*OIDCProvider, error) {
	return NewOIDCProviderWithProxy(ctx, baseURL, cfg, allowInsecure, nil)
}

func NewOIDCProviderWithProxy(ctx context.Context, baseURL string, cfg config.OIDCConfig, allowInsecure bool, proxyMgr *netproxy.Manager) (*OIDCProvider, error) {
	if err := ValidateOIDCIssuerURL(cfg.IssuerURL, allowInsecure); err != nil {
		return nil, err
	}
	httpClient := newSafeOIDCHTTPClient(allowInsecure, proxyMgr, netproxy.ServiceOIDC)
	ctx = oidc.ClientContext(ctx, httpClient)
	provider, err := oidc.NewProvider(ctx, cfg.IssuerURL)
	if err != nil {
		return nil, fmt.Errorf("discover oidc issuer %s: %s", cfg.IssuerURL, netproxy.RedactError(err))
	}
	scopes := cfg.Scopes
	if len(scopes) == 0 {
		scopes = []string{oidc.ScopeOpenID, "profile", "email"}
	}
	if cfg.GroupsClaim == "" {
		cfg.GroupsClaim = "groups"
	}
	oauthCfg := oauth2.Config{
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		RedirectURL:  strings.TrimRight(baseURL, "/") + "/api/v1/auth/oidc/callback",
		Endpoint:     provider.Endpoint(),
		Scopes:       scopes,
	}
	verifier := provider.Verifier(&oidc.Config{ClientID: cfg.ClientID})
	return &OIDCProvider{
		cfg:      cfg,
		provider: provider,
		verifier: verifier,
		oauth2:   oauthCfg,
	}, nil
}

// OIDCDiscoveryInfo summarizes metadata discovered from an OIDC issuer's .well-known endpoint.
type OIDCDiscoveryInfo struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	UserinfoEndpoint      string   `json:"userinfo_endpoint,omitempty"`
	JWKSURI               string   `json:"jwks_uri,omitempty"`
	ScopesSupported       []string `json:"scopes_supported,omitempty"`
}

// DiscoverOIDC probes an issuer URL's OpenID Connect Discovery document without mutating live config.
func DiscoverOIDC(ctx context.Context, issuerURL string) (*OIDCDiscoveryInfo, error) {
	return DiscoverOIDCWithProxy(ctx, issuerURL, false, nil)
}

// DiscoverOIDCWithOptions probes an OIDC issuer with SSRF protection (allowInsecure should only be true in local dev/tests).
func DiscoverOIDCWithOptions(ctx context.Context, issuerURL string, allowInsecure bool) (*OIDCDiscoveryInfo, error) {
	return DiscoverOIDCWithProxy(ctx, issuerURL, allowInsecure, nil)
}

// DiscoverOIDCWithProxy probes an OIDC issuer using the supplied enterprise outbound proxy manager.
func DiscoverOIDCWithProxy(ctx context.Context, issuerURL string, allowInsecure bool, proxyMgr *netproxy.Manager) (*OIDCDiscoveryInfo, error) {
	issuerURL = strings.TrimRight(strings.TrimSpace(issuerURL), "/")
	if err := ValidateOIDCIssuerURL(issuerURL, allowInsecure); err != nil {
		return nil, err
	}
	ctx = oidc.ClientContext(ctx, newSafeOIDCHTTPClient(allowInsecure, proxyMgr, netproxy.ServiceOIDC))
	provider, err := oidc.NewProvider(ctx, issuerURL)
	if err != nil {
		return nil, fmt.Errorf("discover oidc issuer %s: %s", issuerURL, netproxy.RedactError(err))
	}
	var claims struct {
		Issuer                string   `json:"issuer"`
		AuthorizationEndpoint string   `json:"authorization_endpoint"`
		TokenEndpoint         string   `json:"token_endpoint"`
		UserinfoEndpoint      string   `json:"userinfo_endpoint"`
		JWKSURI               string   `json:"jwks_uri"`
		ScopesSupported       []string `json:"scopes_supported"`
	}
	_ = provider.Claims(&claims)
	info := &OIDCDiscoveryInfo{
		Issuer:                claims.Issuer,
		AuthorizationEndpoint: provider.Endpoint().AuthURL,
		TokenEndpoint:         provider.Endpoint().TokenURL,
		UserinfoEndpoint:      claims.UserinfoEndpoint,
		JWKSURI:               claims.JWKSURI,
		ScopesSupported:       claims.ScopesSupported,
	}
	if info.Issuer == "" {
		info.Issuer = issuerURL
	}
	return info, nil
}

func (s *Service) BeginOIDCLogin(w http.ResponseWriter, r *http.Request) (string, error) {
	op := s.getOIDC()
	if op == nil {
		return "", errors.New("oidc is disabled")
	}
	state, err := vpcrypto.RandomToken("", 32)
	if err != nil {
		return "", err
	}
	nonce, err := vpcrypto.RandomToken("", 24)
	if err != nil {
		return "", err
	}
	pkceVerifier := oauth2.GenerateVerifier()
	payload, _ := json.Marshal(oidcChallenge{
		Verifier: pkceVerifier,
		Nonce:    nonce,
		State:    state,
	})
	if err := s.store.CreateAuthFlow(r.Context(), oidcFlowKind, vpcrypto.SHA256Hex(state), "", payload, 10*time.Minute); err != nil {
		return "", err
	}
	// Bind state to browser via HttpOnly cookie to stop login CSRF
	http.SetCookie(w, &http.Cookie{
		Name:     s.FlowCookieName(),
		Value:    state,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cfg.IsHTTPS(),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   600,
	})
	authURL := op.oauth2.AuthCodeURL(
		state,
		oidc.Nonce(nonce),
		oauth2.S256ChallengeOption(pkceVerifier),
	)
	return authURL, nil
}

func (s *Service) CompleteOIDCLogin(w http.ResponseWriter, r *http.Request) (store.User, error) {
	op := s.getOIDC()
	if op == nil {
		return store.User{}, errors.New("oidc is disabled")
	}
	q := r.URL.Query()
	if q.Get("error") != "" {
		return store.User{}, errors.New("oidc authorization denied")
	}
	state := q.Get("state")
	code := q.Get("code")
	if state == "" || code == "" {
		return store.User{}, errors.New("missing oidc state or code")
	}

	// Verify browser-bound flow cookie matches state
	cookie, err := r.Cookie(s.FlowCookieName())
	http.SetCookie(w, &http.Cookie{
		Name:     s.FlowCookieName(),
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cfg.IsHTTPS(),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	if err != nil || !vpcrypto.EqualDigest(cookie.Value, state) {
		return store.User{}, errors.New("oidc state cookie mismatch")
	}

	flow, err := s.store.ConsumeAuthFlow(r.Context(), oidcFlowKind, vpcrypto.SHA256Hex(state))
	if err != nil {
		return store.User{}, errors.New("oidc flow expired or already consumed")
	}
	var ch oidcChallenge
	if err := json.Unmarshal(flow.Payload, &ch); err != nil {
		return store.User{}, err
	}

	safeClient := newSafeOIDCHTTPClient(s.cfg.AllowInsecureOIDC, s.proxyMgr, netproxy.ServiceOIDC)
	exCtx := context.WithValue(r.Context(), oauth2.HTTPClient, safeClient)
	token, err := op.oauth2.Exchange(exCtx, code, oauth2.VerifierOption(ch.Verifier))
	if err != nil {
		return store.User{}, fmt.Errorf("oidc token exchange: %s", netproxy.RedactError(err))
	}
	rawIDToken, ok := token.Extra("id_token").(string)
	if !ok || rawIDToken == "" {
		return store.User{}, errors.New("oidc provider did not return id_token")
	}
	verifyCtx := oidc.ClientContext(r.Context(), safeClient)
	idToken, err := op.verifier.Verify(verifyCtx, rawIDToken)
	if err != nil {
		return store.User{}, fmt.Errorf("verify id_token: %w", err)
	}
	if strings.TrimSpace(idToken.Subject) == "" {
		return store.User{}, errors.New("oidc id_token missing required sub claim")
	}
	if !vpcrypto.EqualDigest(idToken.Nonce, ch.Nonce) {
		return store.User{}, errors.New("oidc nonce mismatch")
	}

	var claims map[string]any
	if err := idToken.Claims(&claims); err != nil {
		return store.User{}, fmt.Errorf("decode id_token claims: %w", err)
	}

	email, _ := claims["email"].(string)
	if ev, exists := claims["email_verified"]; exists {
		if verified, ok := ev.(bool); ok && !verified {
			email = ""
		}
	}
	preferred, _ := claims["preferred_username"].(string)
	name, _ := claims["name"].(string)
	groups := extractStringSlice(claims[op.cfg.GroupsClaim])

	if len(op.cfg.AllowedGroups) > 0 && !intersects(groups, op.cfg.AllowedGroups) {
		return store.User{}, errors.New("oidc user is not in an allowed group")
	}

	role := ""
	if len(op.cfg.AdminGroups) > 0 {
		if intersects(groups, op.cfg.AdminGroups) {
			role = "admin"
		} else {
			role = "member"
		}
	}

	usernameBase := preferred
	if usernameBase == "" {
		usernameBase = email
	}
	username := deriveSafeUsername(usernameBase, idToken.Issuer+"\x00"+idToken.Subject)
	if name == "" {
		name = preferred
		if name == "" {
			name = email
		}
	}

	existing, lookupErr := s.store.GetUserByOIDC(r.Context(), idToken.Issuer, idToken.Subject)
	if lookupErr == nil {
		if existing.Disabled {
			return store.User{}, errors.New("account disabled")
		}
	} else if !errors.Is(lookupErr, store.ErrNotFound) {
		return store.User{}, lookupErr
	} else if !op.cfg.AutoCreate {
		return store.User{}, errors.New("oidc auto-provisioning is disabled")
	}

	user, err := s.store.UpsertOIDCUser(r.Context(), idToken.Issuer, idToken.Subject, username, email, name, role)
	if err != nil {
		return store.User{}, err
	}
	if user.Disabled {
		return store.User{}, errors.New("account disabled")
	}
	if _, err := s.IssueSession(w, r, user, "oidc"); err != nil {
		return store.User{}, err
	}
	return user, nil
}

// CFAccessVerifier validates Cloudflare Access JWTs (Cf-Access-Jwt-Assertion) against Cloudflare's JWKS.
type CFAccessVerifier struct {
	verifier      *oidc.IDTokenVerifier
	allowInsecure bool
	proxyMgr      *netproxy.Manager
}

func NewCFAccessVerifier(ctx context.Context, cfg config.CFAccessCfg) (*CFAccessVerifier, error) {
	return NewCFAccessVerifierWithProxy(ctx, cfg, false, nil)
}

func NewCFAccessVerifierWithOptions(ctx context.Context, cfg config.CFAccessCfg, allowInsecure bool) (*CFAccessVerifier, error) {
	return NewCFAccessVerifierWithProxy(ctx, cfg, allowInsecure, nil)
}

func NewCFAccessVerifierWithProxy(ctx context.Context, cfg config.CFAccessCfg, allowInsecure bool, proxyMgr *netproxy.Manager) (*CFAccessVerifier, error) {
	teamURL := strings.TrimRight(strings.TrimSpace(cfg.TeamDomain), "/")
	if err := ValidateOIDCIssuerURL(teamURL, allowInsecure); err != nil {
		return nil, fmt.Errorf("cloudflare access team_domain: %w", err)
	}
	jwksURL := teamURL + "/cdn-cgi/access/certs"
	safeCtx := oidc.ClientContext(ctx, newSafeOIDCHTTPClient(allowInsecure, proxyMgr, netproxy.ServiceCFAccess))
	keySet := oidc.NewRemoteKeySet(safeCtx, jwksURL)
	verifier := oidc.NewVerifier(teamURL, keySet, &oidc.Config{
		ClientID: cfg.Audience,
	})
	return &CFAccessVerifier{verifier: verifier, allowInsecure: allowInsecure, proxyMgr: proxyMgr}, nil
}

func (v *CFAccessVerifier) Verify(ctx context.Context, rawJWT string) (email, sub string, err error) {
	verifyCtx := oidc.ClientContext(ctx, newSafeOIDCHTTPClient(v.allowInsecure, v.proxyMgr, netproxy.ServiceCFAccess))
	tok, err := v.verifier.Verify(verifyCtx, rawJWT)
	if err != nil {
		return "", "", err
	}
	var claims struct {
		Email string `json:"email"`
		Sub   string `json:"sub"`
	}
	if err := tok.Claims(&claims); err != nil {
		return "", "", err
	}
	if claims.Sub == "" {
		claims.Sub = tok.Subject
	}
	if strings.TrimSpace(claims.Sub) == "" {
		return "", "", errors.New("cloudflare access jwt missing required sub claim")
	}
	return strings.ToLower(strings.TrimSpace(claims.Email)), claims.Sub, nil
}

func extractStringSlice(v any) []string {
	raw, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func intersects(a, b []string) bool {
	for _, x := range a {
		if slices.Contains(b, x) {
			return true
		}
	}
	return false
}
