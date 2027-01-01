package store

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestUserNotificationSettingsDefaultsAndNormalization(t *testing.T) {
	def := DefaultUserNotificationSettings()
	if !def.InAppEnabled || !def.ToastEnabled || !def.WebPushEnabled || !def.BrowserPushEnabled {
		t.Fatalf("expected notification channels enabled by default, got %+v", def)
	}
	if !def.NotifyOnCompleted || !def.NotifyOnFailed || !def.NotifyOnPermission {
		t.Fatalf("expected session/permission notification triggers enabled by default, got %+v", def)
	}
	if def.SoundEnabled {
		t.Fatalf("expected sound disabled by default, got %+v", def)
	}

	// Verify envelope JSON round-trip preserves both review and notifications fields
	rev := DefaultUserReviewSettings()
	rev.AutoCommitOnApply = true
	notif := def
	notif.NotifyOnCompleted = false
	notif.SoundEnabled = true

	raw, err := json.Marshal(userSettingsEnvelope{
		Review:        &rev,
		Notifications: &notif,
	})
	if err != nil {
		t.Fatalf("marshal envelope: %v", err)
	}
	var decoded userSettingsEnvelope
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal envelope: %v", err)
	}
	if decoded.Review == nil || !decoded.Review.AutoCommitOnApply {
		t.Fatalf("expected review settings preserved, got %+v", decoded.Review)
	}
	if decoded.Notifications == nil || decoded.Notifications.NotifyOnCompleted || !decoded.Notifications.SoundEnabled {
		t.Fatalf("expected notification settings preserved, got %+v", decoded.Notifications)
	}
}

func TestSanitizeNotificationURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"/#chat/s/sess-123", "/#chat/s/sess-123"},
		{"/#settings/notifications", "/#settings/notifications"},
		{"/chat", "/chat"},
		{"", "/"},
		{"https://evil.example/phish", "/"},
		{"http://evil.example", "/"},
		{"//evil.example/phish", "/"},
		{"javascript:alert(1)", "/"},
		{"/#chat\r\nX-Injected: 1", "/"},
		{"/\\evil.example", "/"},
	}
	for _, tc := range cases {
		got := SanitizeNotificationURL(tc.in)
		if got != tc.want {
			t.Errorf("SanitizeNotificationURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestNotificationTablesPresentWithRLSInMigrations(t *testing.T) {
	for _, tbl := range []string{"notifications", "push_subscriptions"} {
		if !strings.Contains(migrationsSQL, "CREATE TABLE IF NOT EXISTS "+tbl) {
			t.Errorf("migrations.sql missing table %q", tbl)
		}
		if !strings.Contains(migrationsSQL, "ALTER TABLE "+tbl+" ENABLE ROW LEVEL SECURITY") {
			t.Errorf("migrations.sql missing ENABLE RLS for %q", tbl)
		}
		if !strings.Contains(migrationsSQL, "ALTER TABLE "+tbl+" FORCE ROW LEVEL SECURITY") {
			t.Errorf("migrations.sql missing FORCE RLS for %q", tbl)
		}
		if !strings.Contains(migrationsSQL, "CREATE POLICY tenant_isolation ON "+tbl) {
			t.Errorf("migrations.sql missing tenant_isolation policy for %q", tbl)
		}
	}
	if !strings.Contains(migrationsSQL, "idx_notifications_owner_task") {
		t.Errorf("migrations.sql missing task_id index idx_notifications_owner_task")
	}
}

func TestSanitizeNotificationTargetIDs(t *testing.T) {
	got := SanitizeNotificationTargetIDs([]string{"  sess-1 ", "", "sess-1", "sess-2", strings.Repeat("x", 200), "sess-3"}, 2)
	if len(got) != 2 || got[0] != "sess-1" || got[1] != "sess-2" {
		t.Fatalf("unexpected sanitized target IDs: %+v", got)
	}
	if empty := SanitizeNotificationTargetIDs([]string{"", "   "}, 10); len(empty) != 0 {
		t.Fatalf("expected empty slice, got %+v", empty)
	}
}

func TestIsAutomatedSessionRole(t *testing.T) {
	cases := []struct {
		role string
		want bool
	}{
		{"", false},
		{"   ", false},
		{"user", false},
		{"USER", false},
		{"workspace_chat", false},
		{" Workspace_Chat ", false},
		{"workspace_schedule", true},
		{"WORKSPACE_SCHEDULE", true},
		{"workspace_auto", true},
		{"kanban_hook", true},
		{"custom_automated_role", true},
	}
	for _, tc := range cases {
		if got := IsAutomatedSessionRole(tc.role); got != tc.want {
			t.Errorf("IsAutomatedSessionRole(%q) = %v, want %v", tc.role, got, tc.want)
		}
		if got := (AgentSession{SessionRole: tc.role}).IsAutomated(); got != tc.want {
			t.Errorf("AgentSession{SessionRole:%q}.IsAutomated() = %v, want %v", tc.role, got, tc.want)
		}
	}
}

func TestNotificationQueriesExcludeAutomatedSessions(t *testing.T) {
	for _, role := range []string{"workspace_chat", "user"} {
		if !strings.Contains(userNotifiableSessionFilterSQL, "'"+role+"'") {
			t.Errorf("userNotifiableSessionFilterSQL missing allowed user role %q: %s", role, userNotifiableSessionFilterSQL)
		}
	}
	if !strings.Contains(userNotifiableSessionFilterSQL, "agent_sessions") {
		t.Errorf("userNotifiableSessionFilterSQL should join agent_sessions to filter automated session notifications: %s", userNotifiableSessionFilterSQL)
	}
}
