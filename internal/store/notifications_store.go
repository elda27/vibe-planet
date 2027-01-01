package store

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	MaxNotificationsPerUser     = 200
	MaxPushSubscriptionsPerUser = 20

	// userNotifiableSessionFilterSQL excludes notifications linked to automated sessions
	// (scheduled tasks, autopilot runs, kanban hooks) while preserving standalone and
	// user-initiated conversation notifications ("", "user", "workspace_chat").
	userNotifiableSessionFilterSQL = `
		LEFT JOIN agent_sessions s
		  ON s.owner_user_id = n.owner_user_id AND s.id = n.session_id
		WHERE n.owner_user_id = $1
		  AND (n.session_id = '' OR s.id IS NULL OR LOWER(BTRIM(s.session_role)) IN ('', 'user', 'workspace_chat'))
	`
)

type Notification struct {
	ID          string          `json:"id"`
	OwnerUserID string          `json:"owner_user_id"`
	Kind        string          `json:"kind"`
	Severity    string          `json:"severity"`
	Title       string          `json:"title"`
	Body        string          `json:"body"`
	SessionID   string          `json:"session_id,omitempty"`
	TaskID      string          `json:"task_id,omitempty"`
	AgentID     string          `json:"agent_id,omitempty"`
	URL         string          `json:"url"`
	Metadata    json.RawMessage `json:"metadata,omitempty"`
	ReadAt      *time.Time      `json:"read_at,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
}

type PushSubscription struct {
	ID          string     `json:"id"`
	OwnerUserID string     `json:"owner_user_id"`
	Endpoint    string     `json:"endpoint"`
	P256DH      string     `json:"-"`
	AuthSecret  string     `json:"-"`
	UserAgent   string     `json:"user_agent"`
	DeviceLabel string     `json:"device_label"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
	LastError   string     `json:"last_error,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

// SanitizeNotificationURL ensures notification click targets are strictly same-origin relative paths/hashes.
func SanitizeNotificationURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || !strings.HasPrefix(s, "/") {
		return "/"
	}
	if strings.HasPrefix(s, "//") || strings.HasPrefix(s, `/\`) || strings.Contains(s, `\`) {
		return "/"
	}
	if strings.ContainsAny(s, "\r\n\x00") {
		return "/"
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return "/"
	}
	if len(s) > 512 {
		return "/"
	}
	return s
}

// SanitizeNotificationText strips control characters and bounds text length cleanly on rune boundaries.
func SanitizeNotificationText(raw string, maxRunes int) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if r == '\n' || r == '\r' || r == '\t' {
			b.WriteByte(' ')
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	cleaned := strings.Join(strings.Fields(b.String()), " ")
	if maxRunes > 0 {
		runes := []rune(cleaned)
		if len(runes) > maxRunes {
			cleaned = string(runes[:maxRunes-1]) + "…"
		}
	}
	return cleaned
}

func normalizeNotificationSeverity(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "success", "warning", "error", "info":
		return strings.ToLower(strings.TrimSpace(s))
	default:
		return "info"
	}
}

func (s *Store) CreateNotification(ctx context.Context, userID string, n Notification) (Notification, error) {
	if n.ID == "" {
		n.ID = uuid.NewString()
	}
	n.OwnerUserID = userID
	n.Severity = normalizeNotificationSeverity(n.Severity)
	n.Title = SanitizeNotificationText(n.Title, 160)
	n.Body = SanitizeNotificationText(n.Body, 400)
	n.URL = SanitizeNotificationURL(n.URL)
	if len(n.Metadata) == 0 {
		n.Metadata = json.RawMessage(`{}`)
	}

	var out Notification
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
			INSERT INTO notifications (id, owner_user_id, kind, severity, title, body, session_id, task_id, agent_id, url, metadata)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
			RETURNING id, owner_user_id, kind, severity, title, body, session_id, task_id, agent_id, url, metadata, read_at, created_at
		`, n.ID, userID, n.Kind, n.Severity, n.Title, n.Body, n.SessionID, n.TaskID, n.AgentID, n.URL, n.Metadata).Scan(
			&out.ID, &out.OwnerUserID, &out.Kind, &out.Severity, &out.Title, &out.Body,
			&out.SessionID, &out.TaskID, &out.AgentID, &out.URL, &out.Metadata, &out.ReadAt, &out.CreatedAt,
		); err != nil {
			return err
		}
		// Retain at most MaxNotificationsPerUser recent notifications per user.
		_, _ = tx.Exec(ctx, `
			DELETE FROM notifications
			WHERE owner_user_id = $1
			  AND id NOT IN (
				SELECT id FROM notifications
				WHERE owner_user_id = $1
				ORDER BY created_at DESC
				LIMIT $2
			  )
		`, userID, MaxNotificationsPerUser)
		return nil
	})
	return out, err
}

func (s *Store) ListNotifications(ctx context.Context, userID string, limit int, unreadOnly bool) ([]Notification, error) {
	if limit <= 0 || limit > MaxNotificationsPerUser {
		limit = 50
	}
	out := make([]Notification, 0)
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		var rows pgx.Rows
		var err error
		if unreadOnly {
			rows, err = tx.Query(ctx, `
				SELECT n.id, n.owner_user_id, n.kind, n.severity, n.title, n.body, n.session_id, n.task_id, n.agent_id, n.url, n.metadata, n.read_at, n.created_at
				FROM notifications n
			`+userNotifiableSessionFilterSQL+`
				  AND n.read_at IS NULL
				ORDER BY n.created_at DESC
				LIMIT $2
			`, userID, limit)
		} else {
			rows, err = tx.Query(ctx, `
				SELECT n.id, n.owner_user_id, n.kind, n.severity, n.title, n.body, n.session_id, n.task_id, n.agent_id, n.url, n.metadata, n.read_at, n.created_at
				FROM notifications n
			`+userNotifiableSessionFilterSQL+`
				ORDER BY n.created_at DESC
				LIMIT $2
			`, userID, limit)
		}
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var n Notification
			if err := rows.Scan(
				&n.ID, &n.OwnerUserID, &n.Kind, &n.Severity, &n.Title, &n.Body,
				&n.SessionID, &n.TaskID, &n.AgentID, &n.URL, &n.Metadata, &n.ReadAt, &n.CreatedAt,
			); err != nil {
				return err
			}
			out = append(out, n)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) CountUnreadNotifications(ctx context.Context, userID string) (int, error) {
	var count int
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT COUNT(*)
			FROM notifications n
		`+userNotifiableSessionFilterSQL+`
			  AND n.read_at IS NULL
		`, userID).Scan(&count)
	})
	return count, err
}

func (s *Store) MarkNotificationRead(ctx context.Context, userID, id string) (Notification, error) {
	var out Notification
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			UPDATE notifications
			SET read_at = COALESCE(read_at, NOW())
			WHERE owner_user_id = $1 AND id = $2
			RETURNING id, owner_user_id, kind, severity, title, body, session_id, task_id, agent_id, url, metadata, read_at, created_at
		`, userID, id).Scan(
			&out.ID, &out.OwnerUserID, &out.Kind, &out.Severity, &out.Title, &out.Body,
			&out.SessionID, &out.TaskID, &out.AgentID, &out.URL, &out.Metadata, &out.ReadAt, &out.CreatedAt,
		)
	})
	if err == pgx.ErrNoRows {
		return Notification{}, ErrNotFound
	}
	return out, err
}

func (s *Store) MarkAllNotificationsRead(ctx context.Context, userID string) (int64, error) {
	var affected int64
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE notifications
			SET read_at = NOW()
			WHERE owner_user_id = $1 AND read_at IS NULL
		`, userID)
		if err != nil {
			return err
		}
		affected = tag.RowsAffected()
		return nil
	})
	return affected, err
}

// SanitizeNotificationTargetIDs normalizes, deduplicates, and bounds target session/task IDs.
func SanitizeNotificationTargetIDs(ids []string, max int) []string {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(ids))
	out := make([]string, 0, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" || len(id) > 128 {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
		if max > 0 && len(out) >= max {
			break
		}
	}
	return out
}

func (s *Store) MarkNotificationsReadByTarget(ctx context.Context, userID string, sessionIDs, taskIDs []string) ([]string, error) {
	cleanSessions := SanitizeNotificationTargetIDs(sessionIDs, 50)
	cleanTasks := SanitizeNotificationTargetIDs(taskIDs, 50)
	if len(cleanSessions) == 0 && len(cleanTasks) == 0 {
		return nil, nil
	}
	if cleanSessions == nil {
		cleanSessions = []string{}
	}
	if cleanTasks == nil {
		cleanTasks = []string{}
	}
	marked := make([]string, 0)
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			UPDATE notifications
			SET read_at = NOW()
			WHERE owner_user_id = $1
			  AND read_at IS NULL
			  AND (
				(cardinality($2::text[]) > 0 AND session_id = ANY($2::text[]))
				OR (cardinality($3::text[]) > 0 AND task_id = ANY($3::text[]))
			  )
			RETURNING id
		`, userID, cleanSessions, cleanTasks)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			marked = append(marked, id)
		}
		return rows.Err()
	})
	return marked, err
}

func (s *Store) MarkSessionPermissionNotificationsRead(ctx context.Context, userID, sessionID string) (int64, error) {
	if strings.TrimSpace(sessionID) == "" {
		return 0, nil
	}
	var affected int64
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE notifications
			SET read_at = NOW()
			WHERE owner_user_id = $1 AND session_id = $2 AND kind = 'permission.requested' AND read_at IS NULL
		`, userID, sessionID)
		if err != nil {
			return err
		}
		affected = tag.RowsAffected()
		return nil
	})
	return affected, err
}

func (s *Store) DeleteNotification(ctx context.Context, userID, id string) error {
	return s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			DELETE FROM notifications WHERE owner_user_id = $1 AND id = $2
		`, userID, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func (s *Store) ClearNotifications(ctx context.Context, userID string, readOnly bool) (int64, error) {
	var affected int64
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		if readOnly {
			tag, err := tx.Exec(ctx, `
				DELETE FROM notifications WHERE owner_user_id = $1 AND read_at IS NOT NULL
			`, userID)
			if err != nil {
				return err
			}
			affected = tag.RowsAffected()
			return nil
		}
		tag, err := tx.Exec(ctx, `
			DELETE FROM notifications WHERE owner_user_id = $1
		`, userID)
		if err != nil {
			return err
		}
		affected = tag.RowsAffected()
		return nil
	})
	return affected, err
}

func (s *Store) UpsertPushSubscription(ctx context.Context, userID string, sub PushSubscription) (PushSubscription, error) {
	if sub.ID == "" {
		sub.ID = uuid.NewString()
	}
	sub.UserAgent = SanitizeNotificationText(sub.UserAgent, 256)
	sub.DeviceLabel = SanitizeNotificationText(sub.DeviceLabel, 120)

	var out PushSubscription
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
			INSERT INTO push_subscriptions (id, owner_user_id, endpoint, p256dh, auth_secret, user_agent, device_label, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, NOW())
			ON CONFLICT (owner_user_id, endpoint) DO UPDATE
			SET p256dh = EXCLUDED.p256dh,
			    auth_secret = EXCLUDED.auth_secret,
			    user_agent = EXCLUDED.user_agent,
			    device_label = CASE WHEN EXCLUDED.device_label <> '' THEN EXCLUDED.device_label ELSE push_subscriptions.device_label END,
			    last_error = '',
			    updated_at = NOW()
			RETURNING id, owner_user_id, endpoint, p256dh, auth_secret, user_agent, device_label, last_used_at, last_error, created_at, updated_at
		`, sub.ID, userID, sub.Endpoint, sub.P256DH, sub.AuthSecret, sub.UserAgent, sub.DeviceLabel).Scan(
			&out.ID, &out.OwnerUserID, &out.Endpoint, &out.P256DH, &out.AuthSecret,
			&out.UserAgent, &out.DeviceLabel, &out.LastUsedAt, &out.LastError, &out.CreatedAt, &out.UpdatedAt,
		); err != nil {
			return err
		}
		// Cap subscriptions per user to prevent unbounded fan-out abuse.
		_, _ = tx.Exec(ctx, `
			DELETE FROM push_subscriptions
			WHERE owner_user_id = $1
			  AND id NOT IN (
				SELECT id FROM push_subscriptions
				WHERE owner_user_id = $1
				ORDER BY updated_at DESC
				LIMIT $2
			  )
		`, userID, MaxPushSubscriptionsPerUser)
		return nil
	})
	return out, err
}

func (s *Store) ListPushSubscriptions(ctx context.Context, userID string) ([]PushSubscription, error) {
	out := make([]PushSubscription, 0)
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, owner_user_id, endpoint, p256dh, auth_secret, user_agent, device_label, last_used_at, last_error, created_at, updated_at
			FROM push_subscriptions
			WHERE owner_user_id = $1
			ORDER BY updated_at DESC
		`, userID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var sub PushSubscription
			if err := rows.Scan(
				&sub.ID, &sub.OwnerUserID, &sub.Endpoint, &sub.P256DH, &sub.AuthSecret,
				&sub.UserAgent, &sub.DeviceLabel, &sub.LastUsedAt, &sub.LastError, &sub.CreatedAt, &sub.UpdatedAt,
			); err != nil {
				return err
			}
			out = append(out, sub)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) DeletePushSubscription(ctx context.Context, userID, id string) error {
	return s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			DELETE FROM push_subscriptions WHERE owner_user_id = $1 AND id = $2
		`, userID, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func (s *Store) DeletePushSubscriptionByEndpoint(ctx context.Context, userID, endpoint string) error {
	return s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			DELETE FROM push_subscriptions WHERE owner_user_id = $1 AND endpoint = $2
		`, userID, endpoint)
		return err
	})
}

func (s *Store) UpdatePushSubscriptionDeliveryStatus(ctx context.Context, userID, id, lastError string) error {
	cleanedErr := SanitizeNotificationText(lastError, 240)
	return s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		if cleanedErr == "" {
			_, err := tx.Exec(ctx, `
				UPDATE push_subscriptions
				SET last_used_at = NOW(), last_error = ''
				WHERE owner_user_id = $1 AND id = $2
			`, userID, id)
			return err
		}
		_, err := tx.Exec(ctx, `
			UPDATE push_subscriptions
			SET last_error = $3
			WHERE owner_user_id = $1 AND id = $2
		`, userID, id, cleanedErr)
		return err
	})
}
