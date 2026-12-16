package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/elda27/vibe-planet/internal/config"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"golang.org/x/oauth2"
)

// @owasp OWASP-A07-01, ASVS-V09-01, ASVS-V10-01, ASVS-V10-04
func TestOIDCProviderDiscoveryAndIDTokenVerification(t *testing.T) {
	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa key: %v", err)
	}
	pubJWK := jose.JSONWebKey{
		Key:       &privKey.PublicKey,
		KeyID:     "test-kid-1",
		Algorithm: string(jose.RS256),
		Use:       "sig",
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: privKey}, (&jose.SignerOptions{}).WithHeader("kid", "test-kid-1"))
	if err != nil {
		t.Fatalf("signer: %v", err)
	}

	var issuerURL string
	expectedNonce := "nonce-xyz-123"
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                 issuerURL,
			"authorization_endpoint": issuerURL + "/auth",
			"token_endpoint":         issuerURL + "/token",
			"jwks_uri":               issuerURL + "/jwks",
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{pubJWK}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.FormValue("code_verifier") == "" {
			http.Error(w, "missing PKCE code_verifier", http.StatusBadRequest)
			return
		}
		now := time.Now()
		rawID, _ := jwt.Signed(signer).Claims(map[string]any{
			"iss":                issuerURL,
			"sub":                "oidc-sub-42",
			"aud":                "vibe-planet-client",
			"exp":                now.Add(10 * time.Minute).Unix(),
			"iat":                now.Unix(),
			"nonce":              expectedNonce,
			"email":              "alice@example.com",
			"preferred_username": "alice",
			"groups":             []string{"vibe-admins"},
		}).Serialize()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "mock-access-token",
			"token_type":   "Bearer",
			"id_token":     rawID,
			"expires_in":   600,
		})
	})

	ts := httptest.NewServer(mux)
	defer ts.Close()
	issuerURL = ts.URL

	op, err := NewOIDCProviderWithOptions(context.Background(), "https://vibe-planet.example.com", config.OIDCConfig{
		Enabled:       true,
		IssuerURL:     issuerURL,
		ClientID:      "vibe-planet-client",
		ClientSecret:  "secret",
		AdminGroups:   []string{"vibe-admins"},
		AllowedGroups: []string{"vibe-admins", "vibe-users"},
		GroupsClaim:   "groups",
	}, true)
	if err != nil {
		t.Fatalf("NewOIDCProvider: %v", err)
	}

	verifier := oauth2.GenerateVerifier()
	authURL := op.oauth2.AuthCodeURL("state-1", oauth2.S256ChallengeOption(verifier))
	parsed, err := url.Parse(authURL)
	if err != nil || parsed.Query().Get("code_challenge_method") != "S256" {
		t.Fatalf("expected PKCE S256 challenge in auth URL: %s", authURL)
	}

	tok, err := op.oauth2.Exchange(context.Background(), "auth-code-1", oauth2.VerifierOption(verifier))
	if err != nil {
		t.Fatalf("token exchange failed: %v", err)
	}
	rawIDToken, _ := tok.Extra("id_token").(string)
	idTok, err := op.verifier.Verify(context.Background(), rawIDToken)
	if err != nil {
		t.Fatalf("ID token verify failed: %v", err)
	}
	if idTok.Nonce != expectedNonce || idTok.Subject != "oidc-sub-42" {
		t.Fatalf("unexpected ID token claims: sub=%s nonce=%s", idTok.Subject, idTok.Nonce)
	}

	// Test DiscoverOIDC helper
	info, err := DiscoverOIDCWithOptions(context.Background(), issuerURL, true)
	if err != nil {
		t.Fatalf("DiscoverOIDC failed: %v", err)
	}
	if info.AuthorizationEndpoint != issuerURL+"/auth" || info.TokenEndpoint != issuerURL+"/token" {
		t.Fatalf("unexpected discovery endpoints: %+v", info)
	}

	// Test dynamic runtime settings hot-reload without DB
	svc, err := NewService(context.Background(), config.ServerConfig{
		BaseURL:           "https://vibe-planet.example.com",
		AllowRegistration: true,
		AllowInsecureOIDC: true,
		SessionTTLHours:   168,
		AgentCertTTLDays:  14,
	}, nil)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	if svc.OIDCEnabled() {
		t.Fatal("expected OIDC to start disabled")
	}
	err = svc.ApplyRuntimeSettings(context.Background(), config.RuntimeSettings{
		AllowRegistration: false,
		SessionTTLHours:   24,
		AgentCertTTLDays:  7,
		OIDC: config.OIDCConfig{
			Enabled:      true,
			DisplayName:  "Keycloak Test",
			IssuerURL:    issuerURL,
			ClientID:     "vibe-planet-client",
			ClientSecret: "secret",
			AutoCreate:   true,
		},
	}, "admin")
	if err != nil {
		t.Fatalf("ApplyRuntimeSettings failed: %v", err)
	}
	if !svc.OIDCEnabled() || svc.OIDCDisplayName() != "Keycloak Test" {
		t.Fatalf("expected OIDC hot-reload to activate provider")
	}
	if svc.AllowRegistration() {
		t.Fatalf("expected AllowRegistration to update to false")
	}
	if err := svc.ResetRuntimeSettings(context.Background()); err != nil {
		t.Fatalf("ResetRuntimeSettings failed: %v", err)
	}
	if svc.OIDCEnabled() || !svc.AllowRegistration() {
		t.Fatalf("expected ResetRuntimeSettings to restore startup config")
	}
}
