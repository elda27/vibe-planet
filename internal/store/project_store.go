package store

import (
	"context"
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
			SELECT p.id, p.owner_user_id, COALESCE(p.agent_id, ''), p.name, p.description, p.repo_path, p.repo_url, p.default_branch, p.setup_script, p.default_provider, p.import_source, p.created_at, p.updated_at
			FROM projects p
			LEFT JOIN (
				SELECT project_id, MAX(used_at) AS last_used_at
				FROM (
					SELECT project_id, updated_at AS used_at
					FROM tasks
					WHERE owner_user_id = $1
					UNION ALL
					SELECT project_id, updated_at AS used_at
					FROM workspaces
					WHERE owner_user_id = $1
					UNION ALL
					SELECT w.project_id, s.updated_at AS used_at
					FROM agent_sessions s
					JOIN workspaces w ON w.id = s.workspace_id AND w.owner_user_id = $1
					WHERE s.owner_user_id = $1
					UNION ALL
					SELECT t.project_id, s.updated_at AS used_at
					FROM agent_sessions s
					JOIN tasks t ON t.id = s.task_id AND t.owner_user_id = $1
					WHERE s.owner_user_id = $1 AND s.task_id <> ''
				) usage_events
				GROUP BY project_id
			) u ON u.project_id = p.id
			WHERE p.owner_user_id = $1
			ORDER BY (u.last_used_at IS NULL) ASC, u.last_used_at DESC, p.updated_at DESC, p.name ASC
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
