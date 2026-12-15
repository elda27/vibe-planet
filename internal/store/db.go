package store

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations.sql
var migrationsSQL string

var (
	ErrNotFound     = errors.New("not found")
	ErrConflict     = errors.New("conflict")
	ErrUnauthorized = errors.New("unauthorized")
)

// Store provides PostgreSQL persistence with enforced per-user Row-Level Security (RLS).
type Store struct {
	pool *pgxpool.Pool
}

// Open connects to PostgreSQL and applies idempotent schema + RLS migrations.
func Open(ctx context.Context, databaseURL string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	cfg.MaxConns = 25
	cfg.MinConns = 2
	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.MaxConnIdleTime = 5 * time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect database: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	s := &Store{pool: pool}
	if err := s.Migrate(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("migrate database: %w", err)
	}
	return s, nil
}

func (s *Store) Close() {
	if s.pool != nil {
		s.pool.Close()
	}
}

func (s *Store) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

func (s *Store) Migrate(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, migrationsSQL)
	return err
}

// WithUserTx executes fn inside a transaction pinned to a single tenant user via PostgreSQL RLS.
// Even if a SQL query omitted a WHERE clause, PostgreSQL enforces owner_user_id = userID.
func (s *Store) WithUserTx(ctx context.Context, userID string, fn func(tx pgx.Tx) error) error {
	if userID == "" {
		return ErrUnauthorized
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	if _, err := tx.Exec(ctx, `SELECT set_config('app.bypass_rls', 'off', true), set_config('app.current_user_id', $1, true)`, userID); err != nil {
		return fmt.Errorf("set rls tenant context: %w", err)
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// WithSystemTx executes fn inside a privileged system transaction (used strictly for
// non-tenant operations such as CA bootstrap, enrollment token verification, and cert revocation checks).
func (s *Store) WithSystemTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	if _, err := tx.Exec(ctx, `SELECT set_config('app.bypass_rls', 'on', true)`); err != nil {
		return fmt.Errorf("set system rls context: %w", err)
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func ensureOwnedRow(ctx context.Context, q rowQuerier, query, id, userID string) error {
	if id == "" || userID == "" {
		return ErrNotFound
	}
	var exists bool
	if err := q.QueryRow(ctx, query, id, userID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}
	return nil
}

func ensureOwnedAgent(ctx context.Context, q rowQuerier, agentID, userID string) error {
	return ensureOwnedRow(ctx, q, `SELECT EXISTS (SELECT 1 FROM agents WHERE id = $1 AND owner_user_id = $2)`, agentID, userID)
}

func ensureOwnedProject(ctx context.Context, q rowQuerier, projectID, userID string) error {
	return ensureOwnedRow(ctx, q, `SELECT EXISTS (SELECT 1 FROM projects WHERE id = $1 AND owner_user_id = $2)`, projectID, userID)
}

func ensureOwnedWorkspace(ctx context.Context, q rowQuerier, workspaceID, userID string) error {
	return ensureOwnedRow(ctx, q, `SELECT EXISTS (SELECT 1 FROM workspaces WHERE id = $1 AND owner_user_id = $2)`, workspaceID, userID)
}

func ensureOwnedTask(ctx context.Context, q rowQuerier, taskID, userID string) error {
	return ensureOwnedRow(ctx, q, `SELECT EXISTS (SELECT 1 FROM tasks WHERE id = $1 AND owner_user_id = $2)`, taskID, userID)
}
