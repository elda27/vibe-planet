package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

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
