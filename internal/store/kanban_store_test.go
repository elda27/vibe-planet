package store

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestKanbanWorkspaceSchemaIncludesLabelAndSkillColumns(t *testing.T) {
	for _, col := range []string{"default_sort", "label_catalog", "skill_config", "sync_state"} {
		if !strings.Contains(migrationsSQL, "ALTER TABLE kanban_workspaces ADD COLUMN IF NOT EXISTS "+col) {
			t.Errorf("migrations.sql missing idempotent column migration for kanban_workspaces.%s", col)
		}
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
