package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// IsAutomatedSessionRole reports whether a session_role represents an automated
// background execution (such as scheduled tasks, workspace autopilot, or kanban hooks)
// rather than a direct user-initiated conversation ("", "user", "workspace_chat").
func IsAutomatedSessionRole(role string) bool {
	normalized := strings.ToLower(strings.TrimSpace(role))
	if normalized == "" || normalized == "workspace_chat" || normalized == "user" {
		return false
	}
	return true
}

type AgentSession struct {
	ID                string    `json:"id"`
	OwnerUserID       string    `json:"owner_user_id"`
	WorkspaceID       string    `json:"workspace_id,omitempty"`
	ProjectID         string    `json:"project_id,omitempty"`
	KanbanWorkspaceID string    `json:"kanban_workspace_id,omitempty"`
	SessionRole       string    `json:"session_role,omitempty"`
	AgentID           string    `json:"agent_id"`
	TaskID            string    `json:"task_id,omitempty"`
	WorkDir           string    `json:"work_dir,omitempty"`
	ExternalSessionID string    `json:"external_session_id,omitempty"`
	PermissionMode    string    `json:"permission_mode,omitempty"`
	Provider          string    `json:"provider"`
	Model             string    `json:"model,omitempty"`
	ReasoningEffort   string    `json:"reasoning_effort,omitempty"`
	Title             string    `json:"title"`
	Status            string    `json:"status"`
	Prompt            string    `json:"prompt"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

func (s AgentSession) IsAutomated() bool {
	return IsAutomatedSessionRole(s.SessionRole)
}

const agentSessionSelectCols = `id, owner_user_id, COALESCE(workspace_id, ''), project_id, kanban_workspace_id, session_role, agent_id, task_id, work_dir, external_session_id, permission_mode, provider, model, reasoning_effort, title, status, prompt, created_at, updated_at`

func scanAgentSession(row pgx.Row, as *AgentSession) error {
	return row.Scan(
		&as.ID, &as.OwnerUserID, &as.WorkspaceID, &as.ProjectID, &as.KanbanWorkspaceID, &as.SessionRole,
		&as.AgentID, &as.TaskID, &as.WorkDir, &as.ExternalSessionID, &as.PermissionMode,
		&as.Provider, &as.Model, &as.ReasoningEffort, &as.Title, &as.Status, &as.Prompt,
		&as.CreatedAt, &as.UpdatedAt,
	)
}

type SessionEvent struct {
	ID          int64           `json:"id"`
	OwnerUserID string          `json:"owner_user_id"`
	SessionID   string          `json:"session_id"`
	Kind        string          `json:"kind"`
	Payload     json.RawMessage `json:"payload"`
	CreatedAt   time.Time       `json:"created_at"`
}

func (s *Store) CreateAgentSession(ctx context.Context, userID string, sess AgentSession) (AgentSession, error) {
	if sess.ID == "" {
		sess.ID = uuid.NewString()
	}
	sess.OwnerUserID = userID
	if sess.Status == "" {
		sess.Status = "running"
	}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		if err := ensureOwnedAgent(ctx, tx, sess.AgentID, userID); err != nil {
			return err
		}
		if sess.WorkspaceID != "" {
			if err := ensureOwnedWorkspace(ctx, tx, sess.WorkspaceID, userID); err != nil {
				return err
			}
		}
		if sess.ProjectID != "" {
			if err := ensureOwnedProject(ctx, tx, sess.ProjectID, userID); err != nil {
				return err
			}
		}
		return tx.QueryRow(ctx, `
			INSERT INTO agent_sessions (id, owner_user_id, workspace_id, project_id, kanban_workspace_id, session_role, agent_id, task_id, work_dir, external_session_id, permission_mode, provider, model, reasoning_effort, title, status, prompt)
			VALUES ($1, $2, NULLIF($3, ''), $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)
			RETURNING created_at, updated_at
		`, sess.ID, userID, sess.WorkspaceID, sess.ProjectID, sess.KanbanWorkspaceID, sess.SessionRole, sess.AgentID, sess.TaskID, sess.WorkDir, sess.ExternalSessionID, sess.PermissionMode, sess.Provider, sess.Model, sess.ReasoningEffort, sess.Title, sess.Status, sess.Prompt).
			Scan(&sess.CreatedAt, &sess.UpdatedAt)
	})
	return sess, err
}

func (s *Store) ListAgentSessions(ctx context.Context, userID, workspaceID string) ([]AgentSession, error) {
	out := []AgentSession{}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		var rows pgx.Rows
		var err error
		if workspaceID != "" {
			rows, err = tx.Query(ctx, `
				SELECT `+agentSessionSelectCols+`
				FROM agent_sessions WHERE owner_user_id = $1 AND workspace_id = $2 ORDER BY created_at DESC
			`, userID, workspaceID)
		} else {
			rows, err = tx.Query(ctx, `
				SELECT `+agentSessionSelectCols+`
				FROM agent_sessions WHERE owner_user_id = $1 ORDER BY created_at DESC LIMIT 100
			`, userID)
		}
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var as AgentSession
			if err := scanAgentSession(rows, &as); err != nil {
				return err
			}
			out = append(out, as)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) ListAgentSessionsByTask(ctx context.Context, userID, taskID string) ([]AgentSession, error) {
	out := []AgentSession{}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT `+agentSessionSelectCols+`
			FROM agent_sessions
			WHERE owner_user_id = $1 AND task_id = $2
			ORDER BY updated_at DESC
			LIMIT 50
		`, userID, taskID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var as AgentSession
			if err := scanAgentSession(rows, &as); err != nil {
				return err
			}
			out = append(out, as)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) ListAgentSessionsByKanbanWorkspace(ctx context.Context, userID, kanbanWorkspaceID string, limit int) ([]AgentSession, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	out := []AgentSession{}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT `+agentSessionSelectCols+`
			FROM agent_sessions
			WHERE owner_user_id = $1 AND kanban_workspace_id = $2
			ORDER BY updated_at DESC
			LIMIT $3
		`, userID, kanbanWorkspaceID, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var as AgentSession
			if err := scanAgentSession(rows, &as); err != nil {
				return err
			}
			out = append(out, as)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) ListActiveAgentSessionsByAgent(ctx context.Context, userID, agentID string) ([]AgentSession, error) {
	out := []AgentSession{}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT `+agentSessionSelectCols+`
			FROM agent_sessions
			WHERE owner_user_id = $1 AND agent_id = $2 AND status IN ('running', 'waiting_permission')
			ORDER BY updated_at ASC
		`, userID, agentID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var as AgentSession
			if err := scanAgentSession(rows, &as); err != nil {
				return err
			}
			out = append(out, as)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) GetAgentSession(ctx context.Context, userID, sessionID string) (AgentSession, error) {
	var as AgentSession
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		err := scanAgentSession(tx.QueryRow(ctx, `
			SELECT `+agentSessionSelectCols+`
			FROM agent_sessions WHERE id = $1 AND owner_user_id = $2
		`, sessionID, userID), &as)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	return as, err
}

func (s *Store) UpdateAgentSessionStatus(ctx context.Context, userID, sessionID, status string) error {
	return s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			UPDATE agent_sessions SET status = $3, updated_at = NOW()
			WHERE id = $1 AND owner_user_id = $2
		`, sessionID, userID, status)
		return err
	})
}

func (s *Store) UpdateAgentSessionConfig(ctx context.Context, userID, sessionID, model, reasoningEffort, permissionMode string) (AgentSession, error) {
	var as AgentSession
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		err := scanAgentSession(tx.QueryRow(ctx, `
			UPDATE agent_sessions
			SET model = $3, reasoning_effort = $4, permission_mode = $5, updated_at = NOW()
			WHERE id = $1 AND owner_user_id = $2
			RETURNING `+agentSessionSelectCols+`
		`, sessionID, userID, model, reasoningEffort, permissionMode), &as)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	return as, err
}

func (s *Store) UpdateAgentSessionExternalID(ctx context.Context, userID, sessionID, externalSessionID string) (AgentSession, error) {
	var as AgentSession
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		err := scanAgentSession(tx.QueryRow(ctx, `
			UPDATE agent_sessions
			SET external_session_id = $3, updated_at = NOW()
			WHERE id = $1 AND owner_user_id = $2
			RETURNING `+agentSessionSelectCols+`
		`, sessionID, userID, externalSessionID), &as)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	return as, err
}

func (s *Store) UpdateAgentSessionProject(ctx context.Context, userID, sessionID, projectID string) (AgentSession, error) {
	var as AgentSession
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		if projectID != "" {
			if err := ensureOwnedProject(ctx, tx, projectID, userID); err != nil {
				return err
			}
		}
		err := scanAgentSession(tx.QueryRow(ctx, `
			UPDATE agent_sessions
			SET project_id = $3, updated_at = NOW()
			WHERE id = $1 AND owner_user_id = $2
			RETURNING `+agentSessionSelectCols+`
		`, sessionID, userID, projectID), &as)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	return as, err
}

func (s *Store) FindAgentSessionByExternalID(ctx context.Context, userID, agentID, externalSessionID string) (AgentSession, error) {
	var as AgentSession
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		err := scanAgentSession(tx.QueryRow(ctx, `
			SELECT `+agentSessionSelectCols+`
			FROM agent_sessions
			WHERE owner_user_id = $1 AND agent_id = $2 AND external_session_id = $3
			ORDER BY updated_at DESC
			LIMIT 1
		`, userID, agentID, externalSessionID), &as)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	return as, err
}

func (s *Store) AppendSessionEvent(ctx context.Context, userID, sessionID, kind string, payload any) (SessionEvent, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return SessionEvent{}, err
	}
	ev := SessionEvent{
		OwnerUserID: userID,
		SessionID:   sessionID,
		Kind:        kind,
		Payload:     raw,
	}
	err = s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			INSERT INTO session_events (owner_user_id, session_id, kind, payload)
			VALUES ($1, $2, $3, $4)
			RETURNING id, created_at
		`, userID, sessionID, kind, raw).Scan(&ev.ID, &ev.CreatedAt)
	})
	return ev, err
}

func (s *Store) ListSessionEvents(ctx context.Context, userID, sessionID string, afterID int64, limit int) ([]SessionEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	out := []SessionEvent{}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		var (
			rows pgx.Rows
			err  error
		)
		if afterID > 0 {
			rows, err = tx.Query(ctx, `
				SELECT id, owner_user_id, session_id, kind, payload, created_at
				FROM session_events
				WHERE owner_user_id = $1 AND session_id = $2 AND id > $3
				ORDER BY id ASC LIMIT $4
			`, userID, sessionID, afterID, limit)
		} else {
			// Without an after_id cursor, return the most recent events in chronological
			// order so long sessions never drop recent messages or pending permission_request cards.
			rows, err = tx.Query(ctx, `
				SELECT id, owner_user_id, session_id, kind, payload, created_at
				FROM (
					SELECT id, owner_user_id, session_id, kind, payload, created_at
					FROM session_events
					WHERE owner_user_id = $1 AND session_id = $2
					ORDER BY id DESC LIMIT $3
				) recent
				ORDER BY id ASC
			`, userID, sessionID, limit)
		}
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e SessionEvent
			if err := rows.Scan(&e.ID, &e.OwnerUserID, &e.SessionID, &e.Kind, &e.Payload, &e.CreatedAt); err != nil {
				return err
			}
			out = append(out, e)
		}
		return rows.Err()
	})
	return out, err
}
