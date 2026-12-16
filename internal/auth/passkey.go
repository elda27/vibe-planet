package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/elda27/vibe-planet/internal/config"
	vpcrypto "github.com/elda27/vibe-planet/internal/crypto"
	"github.com/elda27/vibe-planet/internal/store"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

const (
	passkeyRegFlowKind   = "passkey_register"
	passkeyLoginFlowKind = "passkey_login"
)

type PasskeyManager struct {
	wa *webauthn.WebAuthn
}

func NewPasskeyManager(cfg config.ServerConfig) (*PasskeyManager, error) {
	wa, err := webauthn.New(&webauthn.Config{
		RPDisplayName: "Vibe Planet",
		RPID:          cfg.RPID(),
		RPOrigins:     []string{cfg.BaseURL},
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey:        protocol.ResidentKeyRequirementPreferred,
			RequireResidentKey: protocol.ResidentKeyNotRequired(),
			UserVerification:   protocol.VerificationPreferred,
		},
		AttestationPreference: protocol.PreferNoAttestation,
	})
	if err != nil {
		return nil, err
	}
	return &PasskeyManager{wa: wa}, nil
}

type webauthnUser struct {
	user        store.User
	credentials []webauthn.Credential
	rawByID     map[string]json.RawMessage
}

func (u webauthnUser) WebAuthnID() []byte                         { return []byte(u.user.ID) }
func (u webauthnUser) WebAuthnName() string                       { return u.user.Username }
func (u webauthnUser) WebAuthnDisplayName() string                { return u.user.DisplayName }
func (u webauthnUser) WebAuthnCredentials() []webauthn.Credential { return u.credentials }

func (s *Service) loadWebAuthnUser(ctx context.Context, userID string) (webauthnUser, error) {
	u, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return webauthnUser{}, err
	}
	if u.Disabled {
		return webauthnUser{}, store.ErrUnauthorized
	}
	recs, err := s.store.ListPasskeys(ctx, u.ID)
	if err != nil {
		return webauthnUser{}, err
	}
	wu := webauthnUser{
		user:    u,
		rawByID: make(map[string]json.RawMessage, len(recs)),
	}
	for _, r := range recs {
		var cred webauthn.Credential
		if err := json.Unmarshal(r.CredentialJSON, &cred); err != nil {
			return webauthnUser{}, err
		}
		wu.credentials = append(wu.credentials, cred)
		wu.rawByID[string(cred.ID)] = r.CredentialJSON
	}
	return wu, nil
}

type passkeyRegChallenge struct {
	Session webauthn.SessionData `json:"session"`
	Name    string               `json:"name"`
}

type passkeyLoginChallenge struct {
	Session  webauthn.SessionData `json:"session"`
	Username string               `json:"username,omitempty"`
}

func (s *Service) BeginPasskeyRegistration(w http.ResponseWriter, r *http.Request, userID, label string) (*protocol.CredentialCreation, error) {
	wu, err := s.loadWebAuthnUser(r.Context(), userID)
	if err != nil {
		return nil, err
	}
	opts, sessionData, err := s.passkeys.wa.BeginRegistration(wu,
		webauthn.WithExclusions(webauthn.Credentials(wu.credentials).CredentialDescriptors()),
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
	)
	if err != nil {
		return nil, err
	}
	flowTok, err := vpcrypto.RandomToken("", 32)
	if err != nil {
		return nil, err
	}
	payload, _ := json.Marshal(passkeyRegChallenge{Session: *sessionData, Name: label})
	if err := s.store.CreateAuthFlow(r.Context(), passkeyRegFlowKind, vpcrypto.SHA256Hex(flowTok), userID, payload, 5*time.Minute); err != nil {
		return nil, err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     s.FlowCookieName(),
		Value:    flowTok,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cfg.IsHTTPS(),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   300,
	})
	return opts, nil
}

func (s *Service) FinishPasskeyRegistration(w http.ResponseWriter, r *http.Request, userID string) (store.PasskeyRecord, error) {
	cookie, err := r.Cookie(s.FlowCookieName())
	if err != nil || cookie.Value == "" {
		return store.PasskeyRecord{}, errors.New("missing passkey registration flow")
	}
	http.SetCookie(w, &http.Cookie{Name: s.FlowCookieName(), Value: "", Path: "/", HttpOnly: true, Secure: s.cfg.IsHTTPS(), SameSite: http.SameSiteLaxMode, MaxAge: -1})

	flow, err := s.store.ConsumeAuthFlow(r.Context(), passkeyRegFlowKind, vpcrypto.SHA256Hex(cookie.Value))
	if err != nil || flow.UserID != userID {
		return store.PasskeyRecord{}, errors.New("passkey registration challenge expired")
	}
	var ch passkeyRegChallenge
	if err := json.Unmarshal(flow.Payload, &ch); err != nil {
		return store.PasskeyRecord{}, err
	}
	wu, err := s.loadWebAuthnUser(r.Context(), userID)
	if err != nil {
		return store.PasskeyRecord{}, err
	}
	cred, err := s.passkeys.wa.FinishRegistration(wu, ch.Session, r)
	if err != nil {
		return store.PasskeyRecord{}, fmt.Errorf("verify passkey registration: %w", err)
	}
	raw, err := json.Marshal(cred)
	if err != nil {
		return store.PasskeyRecord{}, err
	}
	label := ch.Name
	if label == "" {
		label = "Passkey " + time.Now().UTC().Format("2006-01-02")
	}
	rec, err := s.store.CreatePasskey(r.Context(), userID, label, cred.ID, raw)
	if err != nil {
		return store.PasskeyRecord{}, err
	}
	s.store.RecordAudit(r.Context(), userID, "user", "passkey.register", "passkey", rec.ID, s.ClientIP(r), map[string]any{"name": label})
	return rec, nil
}

func (s *Service) BeginPasskeyLogin(w http.ResponseWriter, r *http.Request, username string) (*protocol.CredentialAssertion, error) {
	username = NormalizeUsername(username)
	// Always issue a discoverable login challenge to prevent username and credential ID enumeration.
	// FinishPasskeyLogin still enforces username ownership when a username was supplied.
	opts, sessionData, err := s.passkeys.wa.BeginDiscoverableLogin()
	if err != nil {
		return nil, err
	}
	flowTok, err := vpcrypto.RandomToken("", 32)
	if err != nil {
		return nil, err
	}
	payload, _ := json.Marshal(passkeyLoginChallenge{Session: *sessionData, Username: username})
	if err := s.store.CreateAuthFlow(r.Context(), passkeyLoginFlowKind, vpcrypto.SHA256Hex(flowTok), "", payload, 5*time.Minute); err != nil {
		return nil, err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     s.FlowCookieName(),
		Value:    flowTok,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cfg.IsHTTPS(),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   300,
	})
	return opts, nil
}

func (s *Service) FinishPasskeyLogin(w http.ResponseWriter, r *http.Request) (store.User, error) {
	cookie, err := r.Cookie(s.FlowCookieName())
	if err != nil || cookie.Value == "" {
		return store.User{}, errors.New("missing passkey login challenge")
	}
	http.SetCookie(w, &http.Cookie{Name: s.FlowCookieName(), Value: "", Path: "/", HttpOnly: true, Secure: s.cfg.IsHTTPS(), SameSite: http.SameSiteLaxMode, MaxAge: -1})

	flow, err := s.store.ConsumeAuthFlow(r.Context(), passkeyLoginFlowKind, vpcrypto.SHA256Hex(cookie.Value))
	if err != nil {
		return store.User{}, errors.New("passkey login challenge expired")
	}
	var ch passkeyLoginChallenge
	if err := json.Unmarshal(flow.Payload, &ch); err != nil {
		return store.User{}, err
	}

	var matchedUser webauthnUser
	handler := func(rawID, userHandle []byte) (webauthn.User, error) {
		wu, err := s.loadWebAuthnUser(r.Context(), string(userHandle))
		if err != nil {
			return nil, err
		}
		matchedUser = wu
		return wu, nil
	}

	var cred *webauthn.Credential
	if len(ch.Session.AllowedCredentialIDs) > 0 && len(ch.Session.UserID) > 0 {
		wu, lerr := s.loadWebAuthnUser(r.Context(), string(ch.Session.UserID))
		if lerr != nil {
			return store.User{}, errors.New("passkey verification failed")
		}
		matchedUser = wu
		cred, err = s.passkeys.wa.FinishLogin(wu, ch.Session, r)
	} else {
		cred, err = s.passkeys.wa.FinishDiscoverableLogin(handler, ch.Session, r)
	}
	if err != nil || cred == nil || cred.Authenticator.CloneWarning {
		return store.User{}, errors.New("passkey verification failed")
	}
	if ch.Username != "" && matchedUser.user.Username != ch.Username {
		return store.User{}, errors.New("passkey verification failed")
	}

	updatedJSON, err := json.Marshal(cred)
	if err != nil {
		return store.User{}, err
	}
	prevJSON := matchedUser.rawByID[string(cred.ID)]
	if err := s.store.UpdatePasskeyCAS(r.Context(), matchedUser.user.ID, cred.ID, prevJSON, updatedJSON); err != nil {
		return store.User{}, errors.New("passkey sign counter conflict; try again")
	}

	if _, err := s.IssueSession(w, r, matchedUser.user, "passkey"); err != nil {
		return store.User{}, err
	}
	return matchedUser.user, nil
}
