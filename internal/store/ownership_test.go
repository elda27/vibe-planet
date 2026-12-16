package store

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

type fakeRow struct {
	exists bool
	err    error
}

func (r fakeRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	if len(dest) == 1 {
		if b, ok := dest[0].(*bool); ok {
			*b = r.exists
			return nil
		}
	}
	return errors.New("unexpected scan destination")
}

type fakeOwnershipQuerier struct {
	owned map[string]map[string]string // table -> id -> owner_user_id
	calls []string
}

func (q *fakeOwnershipQuerier) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	q.calls = append(q.calls, sql)
	if len(args) != 2 {
		return fakeRow{err: errors.New("expected 2 args (id, owner_user_id)")}
	}
	id, _ := args[0].(string)
	userID, _ := args[1].(string)
	for table, rows := range q.owned {
		if strings.Contains(sql, "FROM "+table+" ") && strings.Contains(sql, "owner_user_id") {
			owner, ok := rows[id]
			return fakeRow{exists: ok && owner == userID}
		}
	}
	return fakeRow{exists: false}
}

// @owasp OWASP-A01-02, ASVS-V08-05
func TestEnsureOwnedResourceHelpers(t *testing.T) {
	q := &fakeOwnershipQuerier{
		owned: map[string]map[string]string{
			"agents":     {"ag-alice": "user-alice", "ag-bob": "user-bob"},
			"projects":   {"pr-alice": "user-alice", "pr-bob": "user-bob"},
			"workspaces": {"ws-alice": "user-alice", "ws-bob": "user-bob"},
			"tasks":      {"tk-alice": "user-alice", "tk-bob": "user-bob"},
		},
	}

	ctx := context.Background()

	cases := []struct {
		name    string
		fn      func() error
		wantErr error
	}{
		{"own agent allowed", func() error { return ensureOwnedAgent(ctx, q, "ag-alice", "user-alice") }, nil},
		{"cross-tenant agent rejected", func() error { return ensureOwnedAgent(ctx, q, "ag-bob", "user-alice") }, ErrNotFound},
		{"empty agent rejected", func() error { return ensureOwnedAgent(ctx, q, "", "user-alice") }, ErrNotFound},

		{"own project allowed", func() error { return ensureOwnedProject(ctx, q, "pr-alice", "user-alice") }, nil},
		{"cross-tenant project rejected", func() error { return ensureOwnedProject(ctx, q, "pr-bob", "user-alice") }, ErrNotFound},

		{"own workspace allowed", func() error { return ensureOwnedWorkspace(ctx, q, "ws-alice", "user-alice") }, nil},
		{"cross-tenant workspace rejected", func() error { return ensureOwnedWorkspace(ctx, q, "ws-bob", "user-alice") }, ErrNotFound},

		{"own task allowed", func() error { return ensureOwnedTask(ctx, q, "tk-alice", "user-alice") }, nil},
		{"cross-tenant task rejected", func() error { return ensureOwnedTask(ctx, q, "tk-bob", "user-alice") }, ErrNotFound},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.fn()
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("got err=%v want %v", err, tc.wantErr)
			}
		})
	}
}
