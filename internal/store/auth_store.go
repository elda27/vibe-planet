package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type User struct {
	ID           string    `json:"id"`
	Username     string    `json:"username"`
	Email        string    `json:"email"`
	DisplayName  string    `json:"display_name"`
	PasswordHash string    `json:"-"`
	Role         string    `json:"role"`
	OIDCIssuer   string    `json:"oidc_issuer,omitempty"`
	OIDCSubject  string    `json:"oidc_subject,omitempty"`
	Disabled     bool      `json:"disabled"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type PasskeyRecord struct {
	ID             string          `json:"id"`
	UserID         string          `json:"user_id"`
	CredentialID   []byte          `json:"-"`
	Name           string          `json:"name"`
	CredentialJSON json.RawMessage `json:"-"`
	CreatedAt      time.Time       `json:"created_at"`
	LastUsedAt     *time.Time      `json:"last_used_at,omitempty"`
}

type Session struct {
	ID         string    `json:"id"`
	UserID     string    `json:"user_id"`
	TokenHash  string    `json:"-"`
	UserAgent  string    `json:"user_agent"`
	IPAddr     string    `json:"ip_addr"`
	AuthMethod string    `json:"auth_method"`
	ExpiresAt  time.Time `json:"expires_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	CreatedAt  time.Time `json:"created_at"`
}

type AuthFlow struct {
	ID        string          `json:"id"`
	Kind      string          `json:"kind"`
	UserID    string          `json:"user_id"`
	Payload   json.RawMessage `json:"payload"`
	ExpiresAt time.Time       `json:"expires_at"`
}

type PersonalAccessToken struct {
	ID          string     `json:"id"`
	OwnerUserID string     `json:"owner_user_id"`
	Name        string     `json:"name"`
	Prefix      string     `json:"prefix"`
	Scopes      []string   `json:"scopes"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

type AuditLog struct {
	ID           int64           `json:"id"`
	OwnerUserID  string          `json:"owner_user_id"`
	ActorType    string          `json:"actor_type"`
	Action       string          `json:"action"`
	ResourceType string          `json:"resource_type"`
	ResourceID   string          `json:"resource_id"`
	IPAddr       string          `json:"ip_addr"`
	Metadata     json.RawMessage `json:"metadata"`
	CreatedAt    time.Time       `json:"created_at"`
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func (s *Store) CreateUser(ctx context.Context, u User) (User, error) {
	if u.ID == "" {
		u.ID = uuid.NewString()
	}
	if u.Role == "" {
		u.Role = "member"
	}
	if u.DisplayName == "" {
		u.DisplayName = u.Username
	}
	err := s.pool.QueryRow(ctx, `
		INSERT INTO users (id, username, email, display_name, password_hash, role, oidc_issuer, oidc_subject, disabled)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING created_at, updated_at
	`, u.ID, strings.ToLower(u.Username), strings.ToLower(u.Email), u.DisplayName, u.PasswordHash, u.Role, u.OIDCIssuer, u.OIDCSubject, u.Disabled).
		Scan(&u.CreatedAt, &u.UpdatedAt)
	if isUniqueViolation(err) {
		return User{}, ErrConflict
	}
	return u, err
}

func (s *Store) UpsertBootstrapAdmin(ctx context.Context, username, email, passwordHash string) (User, error) {
	u, err := s.GetUserByUsername(ctx, username)
	if err == nil {
		return u, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return User{}, err
	}
	return s.CreateUser(ctx, User{
		Username:     username,
		Email:        email,
		DisplayName:  username,
		PasswordHash: passwordHash,
		Role:         "admin",
	})
}

func (s *Store) GetUserByID(ctx context.Context, id string) (User, error) {
	var u User
	err := s.pool.QueryRow(ctx, `
		SELECT id, username, email, display_name, password_hash, role, oidc_issuer, oidc_subject, disabled, created_at, updated_at
		FROM users WHERE id = $1
	`, id).Scan(&u.ID, &u.Username, &u.Email, &u.DisplayName, &u.PasswordHash, &u.Role, &u.OIDCIssuer, &u.OIDCSubject, &u.Disabled, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

func (s *Store) GetUserByUsername(ctx context.Context, username string) (User, error) {
	var u User
	err := s.pool.QueryRow(ctx, `
		SELECT id, username, email, display_name, password_hash, role, oidc_issuer, oidc_subject, disabled, created_at, updated_at
		FROM users WHERE username = $1
	`, strings.ToLower(username)).Scan(&u.ID, &u.Username, &u.Email, &u.DisplayName, &u.PasswordHash, &u.Role, &u.OIDCIssuer, &u.OIDCSubject, &u.Disabled, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

func (s *Store) GetUserByEmail(ctx context.Context, email string) (User, error) {
	var u User
	err := s.pool.QueryRow(ctx, `
		SELECT id, username, email, display_name, password_hash, role, oidc_issuer, oidc_subject, disabled, created_at, updated_at
		FROM users WHERE email = $1 AND email <> ''
	`, strings.ToLower(email)).Scan(&u.ID, &u.Username, &u.Email, &u.DisplayName, &u.PasswordHash, &u.Role, &u.OIDCIssuer, &u.OIDCSubject, &u.Disabled, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

func (s *Store) UpsertOIDCUser(ctx context.Context, issuer, subject, username, email, displayName, role string) (User, error) {
	var u User
	err := s.pool.QueryRow(ctx, `
		SELECT id, username, email, display_name, password_hash, role, oidc_issuer, oidc_subject, disabled, created_at, updated_at
		FROM users WHERE oidc_issuer = $1 AND oidc_subject = $2
	`, issuer, subject).Scan(&u.ID, &u.Username, &u.Email, &u.DisplayName, &u.PasswordHash, &u.Role, &u.OIDCIssuer, &u.OIDCSubject, &u.Disabled, &u.CreatedAt, &u.UpdatedAt)
	if err == nil {
		// Sync email/display name and IdP-managed role (promotions & demotions when role != "")
		_, _ = s.pool.Exec(ctx, `
			UPDATE users SET email = COALESCE(NULLIF($2, ''), email),
			                 display_name = COALESCE(NULLIF($3, ''), display_name),
			                 role = CASE WHEN $4 <> '' THEN $4 ELSE role END,
			                 updated_at = NOW()
			WHERE id = $1
		`, u.ID, strings.ToLower(email), displayName, role)
		return s.GetUserByID(ctx, u.ID)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return User{}, err
	}
	if role == "" {
		role = "member"
	}
	return s.CreateUser(ctx, User{
		Username:    username,
		Email:       email,
		DisplayName: displayName,
		Role:        role,
		OIDCIssuer:  issuer,
		OIDCSubject: subject,
	})
}

func (s *Store) GetUserByOIDC(ctx context.Context, issuer, subject string) (User, error) {
	var u User
	err := s.pool.QueryRow(ctx, `
		SELECT id, username, email, display_name, password_hash, role, oidc_issuer, oidc_subject, disabled, created_at, updated_at
		FROM users WHERE oidc_issuer = $1 AND oidc_subject = $2
	`, issuer, subject).Scan(&u.ID, &u.Username, &u.Email, &u.DisplayName, &u.PasswordHash, &u.Role, &u.OIDCIssuer, &u.OIDCSubject, &u.Disabled, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

func (s *Store) UpdateUserProfile(ctx context.Context, userID, displayName, email string) (User, error) {
	_, err := s.pool.Exec(ctx, `
		UPDATE users
		SET display_name = $2,
		    email = $3,
		    updated_at = NOW()
		WHERE id = $1
	`, userID, strings.TrimSpace(displayName), strings.ToLower(strings.TrimSpace(email)))
	if err != nil {
		return User{}, err
	}
	return s.GetUserByID(ctx, userID)
}

func (s *Store) UpdateUserPassword(ctx context.Context, userID, passwordHash string) error {
	_, err := s.pool.Exec(ctx, `UPDATE users SET password_hash = $2, updated_at = NOW() WHERE id = $1`, userID, passwordHash)
	return err
}

// Passkeys

func (s *Store) ListPasskeys(ctx context.Context, userID string) ([]PasskeyRecord, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, user_id, credential_id, name, credential_json, created_at, last_used_at
		FROM user_passkeys WHERE user_id = $1 ORDER BY created_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PasskeyRecord{}
	for rows.Next() {
		var r PasskeyRecord
		if err := rows.Scan(&r.ID, &r.UserID, &r.CredentialID, &r.Name, &r.CredentialJSON, &r.CreatedAt, &r.LastUsedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) CreatePasskey(ctx context.Context, userID, name string, credentialID []byte, credentialJSON json.RawMessage) (PasskeyRecord, error) {
	id := uuid.NewString()
	if name == "" {
		name = "Passkey"
	}
	var rec PasskeyRecord
	rec.ID = id
	rec.UserID = userID
	rec.CredentialID = credentialID
	rec.Name = name
	rec.CredentialJSON = credentialJSON
	err := s.pool.QueryRow(ctx, `
		INSERT INTO user_passkeys (id, user_id, credential_id, name, credential_json)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING created_at
	`, id, userID, credentialID, name, credentialJSON).Scan(&rec.CreatedAt)
	if isUniqueViolation(err) {
		return PasskeyRecord{}, ErrConflict
	}
	return rec, err
}

func (s *Store) UpdatePasskeyCAS(ctx context.Context, userID string, credentialID []byte, prevJSON, nextJSON json.RawMessage) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE user_passkeys
		SET credential_json = $4, last_used_at = NOW()
		WHERE user_id = $1 AND credential_id = $2 AND credential_json = $3
	`, userID, credentialID, prevJSON, nextJSON)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	return nil
}

func (s *Store) DeletePasskey(ctx context.Context, userID, passkeyID string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM user_passkeys WHERE id = $1 AND user_id = $2`, passkeyID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// Sessions

func (s *Store) CreateSession(ctx context.Context, sess Session) (Session, error) {
	if sess.ID == "" {
		sess.ID = uuid.NewString()
	}
	err := s.pool.QueryRow(ctx, `
		INSERT INTO sessions (id, user_id, token_hash, user_agent, ip_addr, auth_method, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING last_seen_at, created_at
	`, sess.ID, sess.UserID, sess.TokenHash, sess.UserAgent, sess.IPAddr, sess.AuthMethod, sess.ExpiresAt).
		Scan(&sess.LastSeenAt, &sess.CreatedAt)
	return sess, err
}

func (s *Store) GetSessionByTokenHash(ctx context.Context, tokenHash string) (Session, User, error) {
	var sess Session
	var u User
	err := s.pool.QueryRow(ctx, `
		SELECT s.id, s.user_id, s.token_hash, s.user_agent, s.ip_addr, s.auth_method, s.expires_at, s.last_seen_at, s.created_at,
		       u.id, u.username, u.email, u.display_name, u.role, u.oidc_issuer, u.oidc_subject, u.disabled, u.created_at, u.updated_at
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1 AND s.expires_at > NOW() AND u.disabled = FALSE
	`, tokenHash).Scan(
		&sess.ID, &sess.UserID, &sess.TokenHash, &sess.UserAgent, &sess.IPAddr, &sess.AuthMethod, &sess.ExpiresAt, &sess.LastSeenAt, &sess.CreatedAt,
		&u.ID, &u.Username, &u.Email, &u.DisplayName, &u.Role, &u.OIDCIssuer, &u.OIDCSubject, &u.Disabled, &u.CreatedAt, &u.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, User{}, ErrNotFound
	}
	if err == nil {
		_, _ = s.pool.Exec(ctx, `UPDATE sessions SET last_seen_at = NOW() WHERE id = $1`, sess.ID)
	}
	return sess, u, err
}

func (s *Store) ListSessions(ctx context.Context, userID string) ([]Session, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, user_id, user_agent, ip_addr, auth_method, expires_at, last_seen_at, created_at
		FROM sessions WHERE user_id = $1 AND expires_at > NOW() ORDER BY last_seen_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		var sess Session
		if err := rows.Scan(&sess.ID, &sess.UserID, &sess.UserAgent, &sess.IPAddr, &sess.AuthMethod, &sess.ExpiresAt, &sess.LastSeenAt, &sess.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

func (s *Store) DeleteSessionByTokenHash(ctx context.Context, tokenHash string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, tokenHash)
	return err
}

func (s *Store) DeleteSessionByID(ctx context.Context, userID, sessionID string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE id = $1 AND user_id = $2`, sessionID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteAllUserSessions(ctx context.Context, userID string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, userID)
	return err
}

// Auth Flows (OIDC state/PKCE & WebAuthn challenges)

func (s *Store) CreateAuthFlow(ctx context.Context, kind, tokenHash, userID string, payload json.RawMessage, ttl time.Duration) error {
	_, _ = s.pool.Exec(ctx, `DELETE FROM auth_flows WHERE expires_at < NOW()`)
	_, err := s.pool.Exec(ctx, `
		INSERT INTO auth_flows (id, kind, token_hash, user_id, payload, expires_at)
		VALUES ($1, $2, $3, $4, $5, NOW() + $6::INTERVAL)
	`, uuid.NewString(), kind, tokenHash, userID, payload, ttl.String())
	return err
}

func (s *Store) ConsumeAuthFlow(ctx context.Context, kind, tokenHash string) (AuthFlow, error) {
	var f AuthFlow
	err := s.pool.QueryRow(ctx, `
		DELETE FROM auth_flows
		WHERE kind = $1 AND token_hash = $2 AND expires_at > NOW()
		RETURNING id, kind, user_id, payload, expires_at
	`, kind, tokenHash).Scan(&f.ID, &f.Kind, &f.UserID, &f.Payload, &f.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return AuthFlow{}, ErrNotFound
	}
	return f, err
}

// Personal Access Tokens (RLS enforced)

func (s *Store) CreatePAT(ctx context.Context, userID, name, tokenHash, prefix string, scopes []string, expiresAt *time.Time) (PersonalAccessToken, error) {
	pat := PersonalAccessToken{
		ID:          uuid.NewString(),
		OwnerUserID: userID,
		Name:        name,
		Prefix:      prefix,
		Scopes:      scopes,
		ExpiresAt:   expiresAt,
	}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			INSERT INTO personal_access_tokens (id, owner_user_id, name, token_hash, prefix, scopes, expires_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			RETURNING created_at
		`, pat.ID, userID, name, tokenHash, prefix, scopes, expiresAt).Scan(&pat.CreatedAt)
	})
	return pat, err
}

func (s *Store) ListPATs(ctx context.Context, userID string) ([]PersonalAccessToken, error) {
	out := []PersonalAccessToken{}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, owner_user_id, name, prefix, scopes, expires_at, last_used_at, created_at
			FROM personal_access_tokens WHERE owner_user_id = $1 ORDER BY created_at DESC
		`, userID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p PersonalAccessToken
			if err := rows.Scan(&p.ID, &p.OwnerUserID, &p.Name, &p.Prefix, &p.Scopes, &p.ExpiresAt, &p.LastUsedAt, &p.CreatedAt); err != nil {
				return err
			}
			out = append(out, p)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) DeletePAT(ctx context.Context, userID, patID string) error {
	return s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM personal_access_tokens WHERE id = $1 AND owner_user_id = $2`, patID, userID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func (s *Store) VerifyPAT(ctx context.Context, tokenHash string) (PersonalAccessToken, User, error) {
	var pat PersonalAccessToken
	var u User
	err := s.WithSystemTx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			SELECT p.id, p.owner_user_id, p.name, p.prefix, p.scopes, p.expires_at, p.last_used_at, p.created_at,
			       u.id, u.username, u.email, u.display_name, u.role, u.oidc_issuer, u.oidc_subject, u.disabled, u.created_at, u.updated_at
			FROM personal_access_tokens p
			JOIN users u ON u.id = p.owner_user_id
			WHERE p.token_hash = $1 AND (p.expires_at IS NULL OR p.expires_at > NOW()) AND u.disabled = FALSE
		`, tokenHash).Scan(
			&pat.ID, &pat.OwnerUserID, &pat.Name, &pat.Prefix, &pat.Scopes, &pat.ExpiresAt, &pat.LastUsedAt, &pat.CreatedAt,
			&u.ID, &u.Username, &u.Email, &u.DisplayName, &u.Role, &u.OIDCIssuer, &u.OIDCSubject, &u.Disabled, &u.CreatedAt, &u.UpdatedAt,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		_, _ = tx.Exec(ctx, `UPDATE personal_access_tokens SET last_used_at = NOW() WHERE id = $1`, pat.ID)
		return nil
	})
	return pat, u, err
}

// Audit Logs (RLS enforced)

func (s *Store) RecordAudit(ctx context.Context, userID, actorType, action, resourceType, resourceID, ipAddr string, metadata any) {
	if userID == "" {
		return
	}
	raw, _ := json.Marshal(metadata)
	if len(raw) == 0 || string(raw) == "null" {
		raw = []byte("{}")
	}
	_ = s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO audit_logs (owner_user_id, actor_type, action, resource_type, resource_id, ip_addr, metadata)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
		`, userID, actorType, action, resourceType, resourceID, ipAddr, raw)
		return err
	})
}

func (s *Store) ListAuditLogs(ctx context.Context, userID string, limit int) ([]AuditLog, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	out := []AuditLog{}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, owner_user_id, actor_type, action, resource_type, resource_id, ip_addr, metadata, created_at
			FROM audit_logs WHERE owner_user_id = $1 ORDER BY created_at DESC LIMIT $2
		`, userID, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a AuditLog
			if err := rows.Scan(&a.ID, &a.OwnerUserID, &a.ActorType, &a.Action, &a.ResourceType, &a.ResourceID, &a.IPAddr, &a.Metadata, &a.CreatedAt); err != nil {
				return err
			}
			out = append(out, a)
		}
		return rows.Err()
	})
	return out, err
}
