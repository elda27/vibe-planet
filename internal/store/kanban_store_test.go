package store

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestKanbanWorkspaceSchemaIncludesLabelAndSkillColumns(t *testing.T) {
	for _, col := range []string{"default_sort", "label_catalog", "skill_config", "sync_state", "schedules", "schedules_seeded", "allowed_models", "chat_session_id"} {
		if !strings.Contains(migrationsSQL, "ALTER TABLE kanban_workspaces ADD COLUMN IF NOT EXISTS "+col) {
			t.Errorf("migrations.sql missing idempotent column migration for kanban_workspaces.%s", col)
		}
	}
	for _, col := range []string{"kanban_workspace_id", "session_role"} {
		if !strings.Contains(migrationsSQL, "ALTER TABLE agent_sessions ADD COLUMN IF NOT EXISTS "+col) {
			t.Errorf("migrations.sql missing idempotent column migration for agent_sessions.%s", col)
		}
	}
	if !strings.Contains(migrationsSQL, "CREATE TABLE IF NOT EXISTS kanban_schedule_runs") {
		t.Errorf("migrations.sql missing kanban_schedule_runs table")
	}
}

func TestKanbanAllowedModelsJSONCodecRoundTrip(t *testing.T) {
	if got := decodeKanbanAllowedModels(nil); len(got) != 0 {
		t.Fatalf("expected empty slice for nil allowed_models, got %+v", got)
	}
	if got := decodeKanbanAllowedModels([]byte("bad-json")); len(got) != 0 {
		t.Fatalf("expected empty slice for malformed allowed_models, got %+v", got)
	}
	raw := []byte(`[{"provider":"claude","model":"sonnet","reasoning_effort":"medium","label":"Claude Sonnet"},{"provider":"codex","model":"gpt-5.4"}]`)
	decoded := decodeKanbanAllowedModels(raw)
	if len(decoded) != 2 || decoded[0].Provider != "claude" || decoded[0].Model != "sonnet" || decoded[0].ReasoningEffort != "medium" || decoded[1].Provider != "codex" || decoded[1].Model != "gpt-5.4" {
		t.Fatalf("unexpected decoded allowed_models: %+v", decoded)
	}
	kw := KanbanWorkspace{
		ID:            "kw-auto",
		Name:          "Auto Ops",
		AllowedModels: decoded,
		ChatSessionID: "sess-123",
	}
	b, err := json.Marshal(kw)
	if err != nil {
		t.Fatalf("marshal KanbanWorkspace: %v", err)
	}
	var rt KanbanWorkspace
	if err := json.Unmarshal(b, &rt); err != nil {
		t.Fatalf("unmarshal KanbanWorkspace: %v", err)
	}
	if len(rt.AllowedModels) != 2 || rt.ChatSessionID != "sess-123" {
		t.Fatalf("round-trip mismatch: %+v", rt)
	}
}

func TestKanbanScheduleJSONCodecRoundTrip(t *testing.T) {
	if got := decodeKanbanSchedules(nil); len(got) != 0 {
		t.Fatalf("expected empty slice for nil schedules, got %+v", got)
	}
	if got := decodeKanbanSchedules([]byte("bad-json")); len(got) != 0 {
		t.Fatalf("expected empty slice for malformed schedules, got %+v", got)
	}
	raw := []byte(`[{"id":"default-vuln-scan","name":"脆弱性調査","category":"vulnerability","enabled":false,"is_default":true,"cron_expr":"0 9 * * *","timezone":"Asia/Tokyo","execution_mode":"per_project","prompt":"scan repo"}]`)
	decoded := decodeKanbanSchedules(raw)
	if len(decoded) != 1 || decoded[0].ID != "default-vuln-scan" || decoded[0].Enabled || !decoded[0].IsDefault || decoded[0].CronExpr != "0 9 * * *" {
		t.Fatalf("unexpected decoded schedules: %+v", decoded)
	}
}

func TestKanbanWorkspaceJSONCodecsAndSortNormalization(t *testing.T) {
	if got := NormalizeKanbanDefaultSort("PRIORITY"); got != "priority" {
		t.Fatalf("NormalizeKanbanDefaultSort(PRIORITY) = %q, want priority", got)
	}
	if got := NormalizeKanbanDefaultSort("position"); got != "position" {
		t.Fatalf("NormalizeKanbanDefaultSort(position) = %q, want position", got)
	}
	if got := NormalizeKanbanDefaultSort("invalid"); got != "" {
		t.Fatalf("NormalizeKanbanDefaultSort(invalid) = %q, want empty", got)
	}

	if got := decodeKanbanLabelCatalog(nil); len(got) != 0 {
		t.Fatalf("expected empty slice for nil label_catalog, got %+v", got)
	}
	if got := decodeKanbanLabelCatalog([]byte("not-json")); len(got) != 0 {
		t.Fatalf("expected empty slice for malformed label_catalog, got %+v", got)
	}

	rawLabels := []byte(`[{"name":"kind:vuln","group":"kind","color":"rose","description":"Vulnerability","exclusive":true,"enabled":true}]`)
	labels := decodeKanbanLabelCatalog(rawLabels)
	if len(labels) != 1 || labels[0].Name != "kind:vuln" || !labels[0].Exclusive || !labels[0].Enabled {
		t.Fatalf("unexpected decoded label_catalog: %+v", labels)
	}

	rawSkill := []byte(`{"enabled":true,"skill_slug":"infra-ops","auto_commit":true,"sync_mode":"commit","sync_github_labels":true,"rules":[{"id":"infra-vuln","name":"脆弱性対応","enabled":true}]}`)
	sc := decodeKanbanSkillConfig(rawSkill)
	if !sc.Enabled || sc.SkillSlug != "infra-ops" || !sc.AutoCommit || sc.SyncMode != "commit" || len(sc.Rules) != 1 {
		t.Fatalf("unexpected decoded skill_config: %+v", sc)
	}

	rawSync := []byte(`{"skill_name":"vp-kanban-infra-ops","content_sha256":"abc123","repos":[{"project_id":"p1","project_name":"infra","status":"synced","commit_hash":"deadbeef"}]}`)
	st := decodeKanbanSyncState(rawSync)
	if st.SkillName != "vp-kanban-infra-ops" || len(st.Repos) != 1 || st.Repos[0].CommitHash != "deadbeef" {
		t.Fatalf("unexpected decoded sync_state: %+v", st)
	}

	kw := KanbanWorkspace{
		ID:           "kw-1",
		Name:         "Infra Ops",
		DefaultSort:  "priority",
		LabelCatalog: labels,
		SkillConfig:  sc,
		SyncState:    st,
	}
	b, err := json.Marshal(kw)
	if err != nil {
		t.Fatalf("marshal KanbanWorkspace: %v", err)
	}
	var roundTrip KanbanWorkspace
	if err := json.Unmarshal(b, &roundTrip); err != nil {
		t.Fatalf("unmarshal KanbanWorkspace: %v", err)
	}
	if roundTrip.DefaultSort != "priority" || roundTrip.SkillConfig.SkillSlug != "infra-ops" || roundTrip.SyncState.SkillName != "vp-kanban-infra-ops" {
		t.Fatalf("round-trip mismatch: %+v", roundTrip)
	}
}
