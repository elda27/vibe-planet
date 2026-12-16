package api

import (
	"context"
	"time"

	"github.com/elda27/vibe-planet/internal/store"
)

// securityStore abstracts persistence operations for auth, sessions, PATs, enrollment,
// agent revocation, PTY authorization, and audit logs. *store.Store satisfies this directly.
type securityStore interface {
	GetUserByID(ctx context.Context, id string) (store.User, error)
	GetUserByUsername(ctx context.Context, username string) (store.User, error)
	CreateUser(ctx context.Context, u store.User) (store.User, error)
	UpdateUserPassword(ctx context.Context, userID, passwordHash string) error
	ListSessions(ctx context.Context, userID string) ([]store.Session, error)
	DeleteSessionByID(ctx context.Context, userID, sessionID string) error
	DeleteAllUserSessions(ctx context.Context, userID string) error
	CreatePAT(ctx context.Context, userID, name, tokenHash, prefix string, scopes []string, expiresAt *time.Time) (store.PersonalAccessToken, error)
	ListPATs(ctx context.Context, userID string) ([]store.PersonalAccessToken, error)
	DeletePAT(ctx context.Context, userID, patID string) error
	CreateEnrollmentToken(ctx context.Context, userID, name, tokenHash string, allowedRoots []string, ttl time.Duration) (store.EnrollmentToken, error)
	ListEnrollmentTokens(ctx context.Context, userID string) ([]store.EnrollmentToken, error)
	ConsumeEnrollmentToken(ctx context.Context, tokenHash, agentID string) (store.EnrollmentToken, error)
	CreateEnrolledAgent(ctx context.Context, a store.Agent, cert store.AgentCertificate) (store.Agent, store.AgentCertificate, error)
	CheckActiveCertificate(ctx context.Context, userID, agentID, serialHex string) error
	RevokeAgent(ctx context.Context, userID, agentID, reason string) error
	DeleteAgent(ctx context.Context, userID, agentID string) error
	GetAgent(ctx context.Context, userID, agentID string) (store.Agent, error)
	GetWorkspace(ctx context.Context, userID, workspaceID string) (store.Workspace, error)
	GetAgentSession(ctx context.Context, userID, sessionID string) (store.AgentSession, error)
	RecordAudit(ctx context.Context, userID, actorType, action, resourceType, resourceID, ipAddr string, metadata any)
	ListAuditLogs(ctx context.Context, userID string, limit int) ([]store.AuditLog, error)
}

var _ securityStore = (*store.Store)(nil)

func (s *Server) recordAudit(ctx context.Context, userID, actorType, action, resourceType, resourceID, ipAddr string, metadata any) {
	if s.sec != nil {
		s.sec.RecordAudit(ctx, userID, actorType, action, resourceType, resourceID, ipAddr, metadata)
	} else if s.store != nil {
		s.store.RecordAudit(ctx, userID, actorType, action, resourceType, resourceID, ipAddr, metadata)
	}
}
