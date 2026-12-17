package store

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type Project struct {
	ID              string    `json:"id"`
	OwnerUserID     string    `json:"owner_user_id"`
	AgentID         string    `json:"agent_id,omitempty"`
	Name            string    `json:"name"`
	Description     string    `json:"description"`
	RepoPath        string    `json:"repo_path"`
	RepoURL         string    `json:"repo_url"`
	DefaultBranch   string    `json:"default_branch"`
	SetupScript     string    `json:"setup_script"`
	DefaultProvider string    `json:"default_provider"`
	ImportSource    string    `json:"import_source,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type Workspace struct {
	ID           string    `json:"id"`
	OwnerUserID  string    `json:"owner_user_id"`
	ProjectID    string    `json:"project_id"`
	AgentID      string    `json:"agent_id"`
	Name         string    `json:"name"`
	Branch       string    `json:"branch"`
	BaseBranch   string    `json:"base_branch"`
	WorktreePath string    `json:"worktree_path"`
	Status       string    `json:"status"`
	LastError    string    `json:"last_error,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type AgentSession struct {
	ID                string    `json:"id"`
	OwnerUserID       string    `json:"owner_user_id"`
	WorkspaceID       string    `json:"workspace_id,omitempty"`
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

type SessionEvent struct {
	ID          int64           `json:"id"`
	OwnerUserID string          `json:"owner_user_id"`
	SessionID   string          `json:"session_id"`
	Kind        string          `json:"kind"`
	Payload     json.RawMessage `json:"payload"`
	CreatedAt   time.Time       `json:"created_at"`
}

// Projects

func normalizeProjectRepoPath(p string) string {
	s := strings.TrimSpace(p)
	if s == "" {
		return ""
	}
	return filepath.Clean(s)
}

func (s *Store) CreateProject(ctx context.Context, userID string, p Project) (Project, error) {
	p.ID = uuid.NewString()
	p.OwnerUserID = userID
	p.RepoPath = normalizeProjectRepoPath(p.RepoPath)
	if p.DefaultBranch == "" {
		p.DefaultBranch = "main"
	}
	if p.DefaultProvider == "" {
		p.DefaultProvider = "claude"
	}
	var agentArg any
	if p.AgentID != "" {
		agentArg = p.AgentID
	}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		if p.AgentID != "" {
			if err := ensureOwnedAgent(ctx, tx, p.AgentID, userID); err != nil {
				return err
			}
		}
		if p.AgentID != "" && p.RepoPath != "" {
			_, _ = tx.Exec(ctx, `
				DELETE FROM dismissed_project_imports
				WHERE owner_user_id = $1 AND agent_id = $2 AND repo_path = $3
			`, userID, p.AgentID, p.RepoPath)
		}
		return tx.QueryRow(ctx, `
			INSERT INTO projects (id, owner_user_id, agent_id, name, description, repo_path, repo_url, default_branch, setup_script, default_provider, import_source)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
			RETURNING created_at, updated_at
		`, p.ID, userID, agentArg, p.Name, p.Description, p.RepoPath, p.RepoURL, p.DefaultBranch, p.SetupScript, p.DefaultProvider, p.ImportSource).
			Scan(&p.CreatedAt, &p.UpdatedAt)
	})
	return p, err
}

func (s *Store) ListProjects(ctx context.Context, userID string) ([]Project, error) {
	out := []Project{}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, owner_user_id, COALESCE(agent_id, ''), name, description, repo_path, repo_url, default_branch, setup_script, default_provider, import_source, created_at, updated_at
			FROM projects WHERE owner_user_id = $1 ORDER BY updated_at DESC
		`, userID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p Project
			if err := rows.Scan(&p.ID, &p.OwnerUserID, &p.AgentID, &p.Name, &p.Description, &p.RepoPath, &p.RepoURL, &p.DefaultBranch, &p.SetupScript, &p.DefaultProvider, &p.ImportSource, &p.CreatedAt, &p.UpdatedAt); err != nil {
				return err
			}
			out = append(out, p)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) GetProject(ctx context.Context, userID, projectID string) (Project, error) {
	var p Project
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			SELECT id, owner_user_id, COALESCE(agent_id, ''), name, description, repo_path, repo_url, default_branch, setup_script, default_provider, import_source, created_at, updated_at
			FROM projects WHERE id = $1 AND owner_user_id = $2
		`, projectID, userID).Scan(&p.ID, &p.OwnerUserID, &p.AgentID, &p.Name, &p.Description, &p.RepoPath, &p.RepoURL, &p.DefaultBranch, &p.SetupScript, &p.DefaultProvider, &p.ImportSource, &p.CreatedAt, &p.UpdatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	return p, err
}

func (s *Store) UpdateProject(ctx context.Context, userID string, p Project) (Project, error) {
	p.RepoPath = normalizeProjectRepoPath(p.RepoPath)
	if strings.TrimSpace(p.DefaultBranch) == "" {
		p.DefaultBranch = "main"
	}
	if strings.TrimSpace(p.DefaultProvider) == "" {
		p.DefaultProvider = "claude"
	}
	var agentArg any
	if p.AgentID != "" {
		agentArg = p.AgentID
	}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		if p.AgentID != "" {
			if err := ensureOwnedAgent(ctx, tx, p.AgentID, userID); err != nil {
				return err
			}
		}
		err := tx.QueryRow(ctx, `
			UPDATE projects
			SET agent_id = $3, name = $4, description = $5, repo_path = $6, repo_url = $7,
			    default_branch = $8, setup_script = $9, default_provider = $10, updated_at = NOW()
			WHERE id = $1 AND owner_user_id = $2
			RETURNING import_source, created_at, updated_at
		`, p.ID, userID, agentArg, p.Name, p.Description, p.RepoPath, p.RepoURL, p.DefaultBranch, p.SetupScript, p.DefaultProvider).
			Scan(&p.ImportSource, &p.CreatedAt, &p.UpdatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	p.OwnerUserID = userID
	return p, err
}

func (s *Store) DeleteProject(ctx context.Context, userID, projectID string) error {
	return s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		var agentID, repoPath, importSource string
		err := tx.QueryRow(ctx, `
			DELETE FROM projects
			WHERE id = $1 AND owner_user_id = $2
			RETURNING COALESCE(agent_id, ''), repo_path, import_source
		`, projectID, userID).Scan(&agentID, &repoPath, &importSource)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		repoPath = normalizeProjectRepoPath(repoPath)
		if importSource != "" && agentID != "" && repoPath != "" {
			_, _ = tx.Exec(ctx, `
				INSERT INTO dismissed_project_imports (owner_user_id, agent_id, repo_path)
				VALUES ($1, $2, $3)
				ON CONFLICT (owner_user_id, agent_id, repo_path) DO UPDATE SET dismissed_at = NOW()
			`, userID, agentID, repoPath)
		}
		return nil
	})
}

// SyncDiscoveredProjects idempotently imports discovered local projects for a user's agent.
// Existing projects matching the same repo_path (for this agent or unassigned) are skipped.
// When force is false (automatic sync on agent connect), previously deleted auto-imported
// projects remain suppressed; when force is true (explicit user import), dismissals are cleared.
func (s *Store) SyncDiscoveredProjects(ctx context.Context, userID, agentID string, candidates []Project, force bool) ([]Project, int, error) {
	imported := []Project{}
	skipped := 0
	if len(candidates) == 0 {
		return imported, 0, nil
	}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		if agentID != "" {
			if err := ensureOwnedAgent(ctx, tx, agentID, userID); err != nil {
				return err
			}
		}
		existingPaths := make(map[string]bool)
		rows, err := tx.Query(ctx, `
			SELECT COALESCE(agent_id, ''), repo_path
			FROM projects
			WHERE owner_user_id = $1 AND repo_path <> ''
		`, userID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var agID, rp string
			if err := rows.Scan(&agID, &rp); err != nil {
				rows.Close()
				return err
			}
			norm := normalizeProjectRepoPath(rp)
			if norm == "" {
				continue
			}
			if agID == "" || agID == agentID {
				existingPaths[norm] = true
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}

		dismissed := make(map[string]bool)
		if !force && agentID != "" {
			drows, err := tx.Query(ctx, `
				SELECT repo_path
				FROM dismissed_project_imports
				WHERE owner_user_id = $1 AND agent_id = $2
			`, userID, agentID)
			if err != nil {
				return err
			}
			for drows.Next() {
				var rp string
				if err := drows.Scan(&rp); err != nil {
					drows.Close()
					return err
				}
				if norm := normalizeProjectRepoPath(rp); norm != "" {
					dismissed[norm] = true
				}
			}
			drows.Close()
			if err := drows.Err(); err != nil {
				return err
			}
		}

		for _, c := range candidates {
			normPath := normalizeProjectRepoPath(c.RepoPath)
			if normPath == "" {
				skipped++
				continue
			}
			if existingPaths[normPath] {
				skipped++
				continue
			}
			if !force && dismissed[normPath] {
				skipped++
				continue
			}

			name := strings.TrimSpace(c.Name)
			if name == "" {
				name = filepath.Base(normPath)
			}
			if name == "" || name == "." || name == "/" {
				name = "project"
			}
			defBranch := strings.TrimSpace(c.DefaultBranch)
			if defBranch == "" {
				defBranch = "main"
			}
			defProvider := strings.TrimSpace(c.DefaultProvider)
			if defProvider == "" {
				defProvider = "agy"
			}
			importSrc := strings.TrimSpace(c.ImportSource)
			if importSrc == "" {
				importSrc = "auto"
			}

			proj := Project{
				ID:              uuid.NewString(),
				OwnerUserID:     userID,
				AgentID:         agentID,
				Name:            name,
				Description:     strings.TrimSpace(c.Description),
				RepoPath:        normPath,
				RepoURL:         strings.TrimSpace(c.RepoURL),
				DefaultBranch:   defBranch,
				SetupScript:     c.SetupScript,
				DefaultProvider: defProvider,
				ImportSource:    importSrc,
			}

			var agentArg any
			if agentID != "" {
				agentArg = agentID
			}
			if force && agentID != "" {
				_, _ = tx.Exec(ctx, `
					DELETE FROM dismissed_project_imports
					WHERE owner_user_id = $1 AND agent_id = $2 AND repo_path = $3
				`, userID, agentID, normPath)
			}
			if err := tx.QueryRow(ctx, `
				INSERT INTO projects (id, owner_user_id, agent_id, name, description, repo_path, repo_url, default_branch, setup_script, default_provider, import_source)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
				RETURNING created_at, updated_at
			`, proj.ID, userID, agentArg, proj.Name, proj.Description, proj.RepoPath, proj.RepoURL, proj.DefaultBranch, proj.SetupScript, proj.DefaultProvider, proj.ImportSource).
				Scan(&proj.CreatedAt, &proj.UpdatedAt); err != nil {
				return err
			}
			existingPaths[normPath] = true
			imported = append(imported, proj)
		}
		return nil
	})
	return imported, skipped, err
}

// Workspaces (Git Worktrees)

func (s *Store) CreateWorkspace(ctx context.Context, userID string, w Workspace) (Workspace, error) {
	if w.ID == "" {
		w.ID = uuid.NewString()
	}
	w.OwnerUserID = userID
	if w.Status == "" {
		w.Status = "creating"
	}
	if w.BaseBranch == "" {
		w.BaseBranch = "main"
	}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		if err := ensureOwnedProject(ctx, tx, w.ProjectID, userID); err != nil {
			return err
		}
		if err := ensureOwnedAgent(ctx, tx, w.AgentID, userID); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `
			INSERT INTO workspaces (id, owner_user_id, project_id, agent_id, name, branch, base_branch, worktree_path, status, last_error)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
			RETURNING created_at, updated_at
		`, w.ID, userID, w.ProjectID, w.AgentID, w.Name, w.Branch, w.BaseBranch, w.WorktreePath, w.Status, w.LastError).
			Scan(&w.CreatedAt, &w.UpdatedAt)
	})
	return w, err
}

func (s *Store) UpdateWorkspaceState(ctx context.Context, userID, workspaceID, status, worktreePath, lastError string) error {
	return s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			UPDATE workspaces
			SET status = $3,
			    worktree_path = COALESCE(NULLIF($4, ''), worktree_path),
			    last_error = $5,
			    updated_at = NOW()
			WHERE id = $1 AND owner_user_id = $2
		`, workspaceID, userID, status, worktreePath, lastError)
		return err
	})
}

func (s *Store) ListWorkspaces(ctx context.Context, userID, projectID string) ([]Workspace, error) {
	out := []Workspace{}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		var rows pgx.Rows
		var err error
		if projectID != "" {
			rows, err = tx.Query(ctx, `
				SELECT id, owner_user_id, project_id, agent_id, name, branch, base_branch, worktree_path, status, last_error, created_at, updated_at
				FROM workspaces WHERE owner_user_id = $1 AND project_id = $2 ORDER BY created_at DESC
			`, userID, projectID)
		} else {
			rows, err = tx.Query(ctx, `
				SELECT id, owner_user_id, project_id, agent_id, name, branch, base_branch, worktree_path, status, last_error, created_at, updated_at
				FROM workspaces WHERE owner_user_id = $1 ORDER BY created_at DESC
			`, userID)
		}
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var w Workspace
			if err := rows.Scan(&w.ID, &w.OwnerUserID, &w.ProjectID, &w.AgentID, &w.Name, &w.Branch, &w.BaseBranch, &w.WorktreePath, &w.Status, &w.LastError, &w.CreatedAt, &w.UpdatedAt); err != nil {
				return err
			}
			out = append(out, w)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) GetWorkspace(ctx context.Context, userID, workspaceID string) (Workspace, error) {
	var w Workspace
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			SELECT id, owner_user_id, project_id, agent_id, name, branch, base_branch, worktree_path, status, last_error, created_at, updated_at
			FROM workspaces WHERE id = $1 AND owner_user_id = $2
		`, workspaceID, userID).Scan(&w.ID, &w.OwnerUserID, &w.ProjectID, &w.AgentID, &w.Name, &w.Branch, &w.BaseBranch, &w.WorktreePath, &w.Status, &w.LastError, &w.CreatedAt, &w.UpdatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	return w, err
}

func (s *Store) DeleteWorkspace(ctx context.Context, userID, workspaceID string) error {
	return s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM workspaces WHERE id = $1 AND owner_user_id = $2`, workspaceID, userID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// Agent Sessions & Timeline Events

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
		return tx.QueryRow(ctx, `
			INSERT INTO agent_sessions (id, owner_user_id, workspace_id, agent_id, task_id, work_dir, external_session_id, permission_mode, provider, model, reasoning_effort, title, status, prompt)
			VALUES ($1, $2, NULLIF($3, ''), $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
			RETURNING created_at, updated_at
		`, sess.ID, userID, sess.WorkspaceID, sess.AgentID, sess.TaskID, sess.WorkDir, sess.ExternalSessionID, sess.PermissionMode, sess.Provider, sess.Model, sess.ReasoningEffort, sess.Title, sess.Status, sess.Prompt).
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
				SELECT id, owner_user_id, COALESCE(workspace_id, ''), agent_id, task_id, work_dir, external_session_id, permission_mode, provider, model, reasoning_effort, title, status, prompt, created_at, updated_at
				FROM agent_sessions WHERE owner_user_id = $1 AND workspace_id = $2 ORDER BY created_at DESC
			`, userID, workspaceID)
		} else {
			rows, err = tx.Query(ctx, `
				SELECT id, owner_user_id, COALESCE(workspace_id, ''), agent_id, task_id, work_dir, external_session_id, permission_mode, provider, model, reasoning_effort, title, status, prompt, created_at, updated_at
				FROM agent_sessions WHERE owner_user_id = $1 ORDER BY created_at DESC LIMIT 100
			`, userID)
		}
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var as AgentSession
			if err := rows.Scan(&as.ID, &as.OwnerUserID, &as.WorkspaceID, &as.AgentID, &as.TaskID, &as.WorkDir, &as.ExternalSessionID, &as.PermissionMode, &as.Provider, &as.Model, &as.ReasoningEffort, &as.Title, &as.Status, &as.Prompt, &as.CreatedAt, &as.UpdatedAt); err != nil {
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
		err := tx.QueryRow(ctx, `
			SELECT id, owner_user_id, COALESCE(workspace_id, ''), agent_id, task_id, work_dir, external_session_id, permission_mode, provider, model, reasoning_effort, title, status, prompt, created_at, updated_at
			FROM agent_sessions WHERE id = $1 AND owner_user_id = $2
		`, sessionID, userID).Scan(&as.ID, &as.OwnerUserID, &as.WorkspaceID, &as.AgentID, &as.TaskID, &as.WorkDir, &as.ExternalSessionID, &as.PermissionMode, &as.Provider, &as.Model, &as.ReasoningEffort, &as.Title, &as.Status, &as.Prompt, &as.CreatedAt, &as.UpdatedAt)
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
		err := tx.QueryRow(ctx, `
			UPDATE agent_sessions
			SET model = $3, reasoning_effort = $4, permission_mode = $5, updated_at = NOW()
			WHERE id = $1 AND owner_user_id = $2
			RETURNING id, owner_user_id, COALESCE(workspace_id, ''), agent_id, task_id, work_dir, external_session_id, permission_mode, provider, model, reasoning_effort, title, status, prompt, created_at, updated_at
		`, sessionID, userID, model, reasoningEffort, permissionMode).Scan(
			&as.ID, &as.OwnerUserID, &as.WorkspaceID, &as.AgentID, &as.TaskID, &as.WorkDir, &as.ExternalSessionID,
			&as.PermissionMode, &as.Provider, &as.Model, &as.ReasoningEffort, &as.Title, &as.Status, &as.Prompt, &as.CreatedAt, &as.UpdatedAt,
		)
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
		err := tx.QueryRow(ctx, `
			UPDATE agent_sessions
			SET external_session_id = $3, updated_at = NOW()
			WHERE id = $1 AND owner_user_id = $2
			RETURNING id, owner_user_id, COALESCE(workspace_id, ''), agent_id, task_id, work_dir, external_session_id, permission_mode, provider, model, reasoning_effort, title, status, prompt, created_at, updated_at
		`, sessionID, userID, externalSessionID).Scan(
			&as.ID, &as.OwnerUserID, &as.WorkspaceID, &as.AgentID, &as.TaskID, &as.WorkDir, &as.ExternalSessionID,
			&as.PermissionMode, &as.Provider, &as.Model, &as.ReasoningEffort, &as.Title, &as.Status, &as.Prompt, &as.CreatedAt, &as.UpdatedAt,
		)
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
		err := tx.QueryRow(ctx, `
			SELECT id, owner_user_id, COALESCE(workspace_id, ''), agent_id, task_id, work_dir, external_session_id, permission_mode, provider, model, reasoning_effort, title, status, prompt, created_at, updated_at
			FROM agent_sessions
			WHERE owner_user_id = $1 AND agent_id = $2 AND external_session_id = $3
			ORDER BY updated_at DESC
			LIMIT 1
		`, userID, agentID, externalSessionID).Scan(
			&as.ID, &as.OwnerUserID, &as.WorkspaceID, &as.AgentID, &as.TaskID, &as.WorkDir, &as.ExternalSessionID,
			&as.PermissionMode, &as.Provider, &as.Model, &as.ReasoningEffort, &as.Title, &as.Status, &as.Prompt, &as.CreatedAt, &as.UpdatedAt,
		)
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
