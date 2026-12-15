package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type PKICARecord struct {
	ID           string
	TrustDomain  string
	CertPEM      string
	EncryptedKey []byte
	CreatedAt    time.Time
}

type Agent struct {
	ID             string     `json:"id"`
	OwnerUserID    string     `json:"owner_user_id"`
	Name           string     `json:"name"`
	Hostname       string     `json:"hostname"`
	OS             string     `json:"os"`
	Arch           string     `json:"arch"`
	Version        string     `json:"version"`
	BinarySHA256   string     `json:"binary_sha256,omitempty"`
	Providers      []string   `json:"providers"`
	AllowedRoots   []string   `json:"allowed_roots"`
	Status         string     `json:"status"`
	ConnectionMode string     `json:"connection_mode"`
	LastSeenAt     *time.Time `json:"last_seen_at,omitempty"`
	LastIP         string     `json:"last_ip,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	// ActiveCert summary populated on list/get
	ActiveCert *AgentCertificate `json:"active_cert,omitempty"`
	// Server-computed update metadata (not stored in DB)
	UpdateAvailable bool   `json:"update_available"`
	BinaryAvailable bool   `json:"binary_available"`
	LatestVersion   string `json:"latest_version,omitempty"`
	LatestSHA256    string `json:"latest_sha256,omitempty"`
}

type AgentCertificate struct {
	ID            string     `json:"id"`
	OwnerUserID   string     `json:"owner_user_id"`
	AgentID       string     `json:"agent_id"`
	SerialHex     string     `json:"serial_hex"`
	SPIFFEID      string     `json:"spiffe_id"`
	Fingerprint   string     `json:"fingerprint"`
	CertPEM       string     `json:"cert_pem,omitempty"`
	NotBefore     time.Time  `json:"not_before"`
	NotAfter      time.Time  `json:"not_after"`
	RevokedAt     *time.Time `json:"revoked_at,omitempty"`
	RevokedReason string     `json:"revoked_reason,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
}

type EnrollmentToken struct {
	ID           string     `json:"id"`
	OwnerUserID  string     `json:"owner_user_id"`
	Name         string     `json:"name"`
	AllowedRoots []string   `json:"allowed_roots"`
	ExpiresAt    time.Time  `json:"expires_at"`
	UsedAt       *time.Time `json:"used_at,omitempty"`
	UsedAgentID  string     `json:"used_agent_id,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
}

// Internal CA persistence

func (s *Store) LoadPKICA(ctx context.Context) (PKICARecord, error) {
	var rec PKICARecord
	err := s.pool.QueryRow(ctx, `
		SELECT id, trust_domain, cert_pem, encrypted_key, created_at FROM pki_ca WHERE id = 'root'
	`).Scan(&rec.ID, &rec.TrustDomain, &rec.CertPEM, &rec.EncryptedKey, &rec.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return PKICARecord{}, ErrNotFound
	}
	return rec, err
}

func (s *Store) SavePKICA(ctx context.Context, trustDomain, certPEM string, encryptedKey []byte) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO pki_ca (id, trust_domain, cert_pem, encrypted_key)
		VALUES ('root', $1, $2, $3)
		ON CONFLICT (id) DO UPDATE
		SET trust_domain = EXCLUDED.trust_domain,
		    cert_pem = EXCLUDED.cert_pem,
		    encrypted_key = EXCLUDED.encrypted_key,
		    created_at = NOW()
	`, trustDomain, certPEM, encryptedKey)
	return err
}

// Enrollment Tokens (zero-friction mTLS bootstrap)

func (s *Store) CreateEnrollmentToken(ctx context.Context, userID, name, tokenHash string, allowedRoots []string, ttl time.Duration) (EnrollmentToken, error) {
	if allowedRoots == nil {
		allowedRoots = []string{}
	}
	tok := EnrollmentToken{
		ID:           uuid.NewString(),
		OwnerUserID:  userID,
		Name:         name,
		AllowedRoots: allowedRoots,
		ExpiresAt:    time.Now().UTC().Add(ttl),
	}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			INSERT INTO agent_enrollment_tokens (id, owner_user_id, name, token_hash, allowed_roots, expires_at)
			VALUES ($1, $2, $3, $4, $5, $6)
			RETURNING created_at
		`, tok.ID, userID, name, tokenHash, allowedRoots, tok.ExpiresAt).Scan(&tok.CreatedAt)
	})
	return tok, err
}

func (s *Store) ListEnrollmentTokens(ctx context.Context, userID string) ([]EnrollmentToken, error) {
	out := []EnrollmentToken{}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, owner_user_id, name, allowed_roots, expires_at, used_at, used_agent_id, created_at
			FROM agent_enrollment_tokens WHERE owner_user_id = $1 ORDER BY created_at DESC LIMIT 30
		`, userID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var t EnrollmentToken
			if err := rows.Scan(&t.ID, &t.OwnerUserID, &t.Name, &t.AllowedRoots, &t.ExpiresAt, &t.UsedAt, &t.UsedAgentID, &t.CreatedAt); err != nil {
				return err
			}
			out = append(out, t)
		}
		return rows.Err()
	})
	return out, err
}

// ConsumeEnrollmentToken atomically marks a single-use enrollment token consumed and returns it.
func (s *Store) ConsumeEnrollmentToken(ctx context.Context, tokenHash, agentID string) (EnrollmentToken, error) {
	var tok EnrollmentToken
	err := s.WithSystemTx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			UPDATE agent_enrollment_tokens
			SET used_at = NOW(), used_agent_id = $2
			WHERE token_hash = $1 AND used_at IS NULL AND expires_at > NOW()
			RETURNING id, owner_user_id, name, allowed_roots, expires_at, used_at, used_agent_id, created_at
		`, tokenHash, agentID).Scan(&tok.ID, &tok.OwnerUserID, &tok.Name, &tok.AllowedRoots, &tok.ExpiresAt, &tok.UsedAt, &tok.UsedAgentID, &tok.CreatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	return tok, err
}

// Agents & Certificates

func (s *Store) CreateEnrolledAgent(ctx context.Context, a Agent, cert AgentCertificate) (Agent, AgentCertificate, error) {
	if a.Providers == nil {
		a.Providers = []string{}
	}
	if a.AllowedRoots == nil {
		a.AllowedRoots = []string{}
	}
	if cert.ID == "" {
		cert.ID = uuid.NewString()
	}
	err := s.WithUserTx(ctx, a.OwnerUserID, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			INSERT INTO agents (id, owner_user_id, name, hostname, os, arch, version, binary_sha256, providers, allowed_roots, status, connection_mode, last_ip)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
			RETURNING created_at, updated_at
		`, a.ID, a.OwnerUserID, a.Name, a.Hostname, a.OS, a.Arch, a.Version, a.BinarySHA256, a.Providers, a.AllowedRoots, a.Status, a.ConnectionMode, a.LastIP).
			Scan(&a.CreatedAt, &a.UpdatedAt)
		if err != nil {
			return err
		}
		return tx.QueryRow(ctx, `
			INSERT INTO agent_certificates (id, owner_user_id, agent_id, serial_hex, spiffe_id, fingerprint, cert_pem, not_before, not_after)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			RETURNING created_at
		`, cert.ID, a.OwnerUserID, a.ID, cert.SerialHex, cert.SPIFFEID, cert.Fingerprint, cert.CertPEM, cert.NotBefore, cert.NotAfter).
			Scan(&cert.CreatedAt)
	})
	return a, cert, err
}

// IssueRenewedAgentCert inserts the newly signed certificate and revokes superseded active
// certificates for the same agent so rotated/compromised keys cannot continue to authenticate.
func (s *Store) IssueRenewedAgentCert(ctx context.Context, userID string, cert AgentCertificate) (AgentCertificate, error) {
	if cert.ID == "" {
		cert.ID = uuid.NewString()
	}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
			INSERT INTO agent_certificates (id, owner_user_id, agent_id, serial_hex, spiffe_id, fingerprint, cert_pem, not_before, not_after)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			RETURNING created_at
		`, cert.ID, userID, cert.AgentID, cert.SerialHex, cert.SPIFFEID, cert.Fingerprint, cert.CertPEM, cert.NotBefore, cert.NotAfter).
			Scan(&cert.CreatedAt); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			UPDATE agent_certificates
			SET revoked_at = NOW(), revoked_reason = 'superseded by certificate rotation'
			WHERE owner_user_id = $1 AND agent_id = $2 AND serial_hex <> $3 AND revoked_at IS NULL
		`, userID, cert.AgentID, cert.SerialHex)
		return err
	})
	return cert, err
}

// CheckActiveCertificate verifies that the certificate serial belongs to (userID, agentID),
// is not revoked, is within validity window, and the agent itself is not revoked.
func (s *Store) CheckActiveCertificate(ctx context.Context, userID, agentID, serialHex string) error {
	return s.WithSystemTx(ctx, func(tx pgx.Tx) error {
		var ok bool
		err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1
				FROM agent_certificates c
				JOIN agents a ON a.id = c.agent_id
				WHERE c.serial_hex = $1
				  AND c.owner_user_id = $2
				  AND c.agent_id = $3
				  AND c.revoked_at IS NULL
				  AND c.not_after > NOW()
				  AND a.status <> 'revoked'
			)
		`, serialHex, userID, agentID).Scan(&ok)
		if err != nil {
			return err
		}
		if !ok {
			return ErrUnauthorized
		}
		return nil
	})
}

func (s *Store) UpdateAgentOnlineState(ctx context.Context, userID, agentID, status, mode, hostname, osName, arch, version, binarySHA256, ip string, providers, allowedRoots []string) error {
	return s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			UPDATE agents
			SET status = CASE WHEN status = 'revoked' THEN 'revoked' ELSE $3 END,
			    connection_mode = COALESCE(NULLIF($4, ''), connection_mode),
			    hostname = COALESCE(NULLIF($5, ''), hostname),
			    os = COALESCE(NULLIF($6, ''), os),
			    arch = COALESCE(NULLIF($7, ''), arch),
			    version = COALESCE(NULLIF($8, ''), version),
			    binary_sha256 = COALESCE(NULLIF($9, ''), binary_sha256),
			    last_ip = COALESCE(NULLIF($10, ''), last_ip),
			    providers = CASE WHEN cardinality($11::TEXT[]) > 0 THEN $11 ELSE providers END,
			    allowed_roots = CASE WHEN cardinality($12::TEXT[]) > 0 THEN $12 ELSE allowed_roots END,
			    last_seen_at = NOW(),
			    updated_at = NOW()
			WHERE id = $1 AND owner_user_id = $2
		`, agentID, userID, status, mode, hostname, osName, arch, version, binarySHA256, ip, providers, allowedRoots)
		return err
	})
}

func (s *Store) ListAgents(ctx context.Context, userID string) ([]Agent, error) {
	out := []Agent{}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, owner_user_id, name, hostname, os, arch, version, binary_sha256, providers, allowed_roots, status, connection_mode, last_seen_at, last_ip, created_at, updated_at
			FROM agents WHERE owner_user_id = $1 ORDER BY created_at DESC
		`, userID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a Agent
			if err := rows.Scan(&a.ID, &a.OwnerUserID, &a.Name, &a.Hostname, &a.OS, &a.Arch, &a.Version, &a.BinarySHA256, &a.Providers, &a.AllowedRoots, &a.Status, &a.ConnectionMode, &a.LastSeenAt, &a.LastIP, &a.CreatedAt, &a.UpdatedAt); err != nil {
				return err
			}
			out = append(out, a)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for i := range out {
			var c AgentCertificate
			err := tx.QueryRow(ctx, `
				SELECT id, owner_user_id, agent_id, serial_hex, spiffe_id, fingerprint, not_before, not_after, revoked_at, revoked_reason, created_at
				FROM agent_certificates
				WHERE owner_user_id = $1 AND agent_id = $2
				ORDER BY created_at DESC LIMIT 1
			`, userID, out[i].ID).Scan(&c.ID, &c.OwnerUserID, &c.AgentID, &c.SerialHex, &c.SPIFFEID, &c.Fingerprint, &c.NotBefore, &c.NotAfter, &c.RevokedAt, &c.RevokedReason, &c.CreatedAt)
			if err == nil {
				out[i].ActiveCert = &c
			}
		}
		return nil
	})
	return out, err
}

func (s *Store) GetAgent(ctx context.Context, userID, agentID string) (Agent, error) {
	var a Agent
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			SELECT id, owner_user_id, name, hostname, os, arch, version, binary_sha256, providers, allowed_roots, status, connection_mode, last_seen_at, last_ip, created_at, updated_at
			FROM agents WHERE id = $1 AND owner_user_id = $2
		`, agentID, userID).Scan(&a.ID, &a.OwnerUserID, &a.Name, &a.Hostname, &a.OS, &a.Arch, &a.Version, &a.BinarySHA256, &a.Providers, &a.AllowedRoots, &a.Status, &a.ConnectionMode, &a.LastSeenAt, &a.LastIP, &a.CreatedAt, &a.UpdatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var c AgentCertificate
		if err := tx.QueryRow(ctx, `
			SELECT id, owner_user_id, agent_id, serial_hex, spiffe_id, fingerprint, not_before, not_after, revoked_at, revoked_reason, created_at
			FROM agent_certificates
			WHERE owner_user_id = $1 AND agent_id = $2
			ORDER BY created_at DESC LIMIT 1
		`, userID, a.ID).Scan(&c.ID, &c.OwnerUserID, &c.AgentID, &c.SerialHex, &c.SPIFFEID, &c.Fingerprint, &c.NotBefore, &c.NotAfter, &c.RevokedAt, &c.RevokedReason, &c.CreatedAt); err == nil {
			a.ActiveCert = &c
		}
		return nil
	})
	return a, err
}

func (s *Store) ListAgentCertificates(ctx context.Context, userID, agentID string) ([]AgentCertificate, error) {
	out := []AgentCertificate{}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, owner_user_id, agent_id, serial_hex, spiffe_id, fingerprint, not_before, not_after, revoked_at, revoked_reason, created_at
			FROM agent_certificates
			WHERE owner_user_id = $1 AND agent_id = $2
			ORDER BY created_at DESC
		`, userID, agentID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c AgentCertificate
			if err := rows.Scan(&c.ID, &c.OwnerUserID, &c.AgentID, &c.SerialHex, &c.SPIFFEID, &c.Fingerprint, &c.NotBefore, &c.NotAfter, &c.RevokedAt, &c.RevokedReason, &c.CreatedAt); err != nil {
				return err
			}
			out = append(out, c)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) RevokeAgent(ctx context.Context, userID, agentID, reason string) error {
	if reason == "" {
		reason = "revoked by owner"
	}
	return s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE agents SET status = 'revoked', updated_at = NOW() WHERE id = $1 AND owner_user_id = $2`, agentID, userID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		_, err = tx.Exec(ctx, `
			UPDATE agent_certificates
			SET revoked_at = NOW(), revoked_reason = $3
			WHERE agent_id = $1 AND owner_user_id = $2 AND revoked_at IS NULL
		`, agentID, userID, reason)
		return err
	})
}

func (s *Store) DeleteAgent(ctx context.Context, userID, agentID string) error {
	return s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM agents WHERE id = $1 AND owner_user_id = $2`, agentID, userID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
}
