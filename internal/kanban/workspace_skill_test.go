package kanban

import (
	"strings"
	"testing"

	"github.com/elda27/vibe-planet/internal/store"
)

func TestBuildWorkspaceSkillName(t *testing.T) {
	cases := []struct {
		name        string
		wsName      string
		customSlug  string
		workspaceID string
		want        string
	}{
		{
			name:        "ascii workspace name",
			wsName:      "Production Infra Ops",
			workspaceID: "12345678-aaaa-bbbb",
			want:        "vp-kanban-production-infra-ops",
		},
		{
			name:        "app workspace with hyphen and underscores",
			wsName:      "vibe_planet / Web UI",
			workspaceID: "abcdef12-0000",
			want:        "vp-kanban-vibe-planet-web-ui",
		},
		{
			name:        "custom slug takes precedence",
			wsName:      "本番インフラ運用",
			customSlug:  "Prod_Infra!01",
			workspaceID: "12345678-aaaa",
			want:        "vp-kanban-prod-infra-01",
		},
		{
			name:        "custom slug already prefixed with vp-kanban-",
			wsName:      "本番インフラ運用",
			customSlug:  "vp-kanban-ops-core",
			workspaceID: "12345678-aaaa",
			want:        "vp-kanban-ops-core",
		},
		{
			name:        "japanese only falls back to deterministic workspace id slug",
			wsName:      "本番インフラ運用",
			workspaceID: "a1b2c3d4-9999-0000",
			want:        "vp-kanban-ws-a1b2c3d4",
		},
		{
			name:        "mixed japanese and ascii extracts ascii slug",
			wsName:      "運用基盤 InfraOps",
			workspaceID: "a1b2c3d4-9999-0000",
			want:        "vp-kanban-infraops",
		},
		{
			name:        "long workspace name truncated within 63 chars",
			wsName:      "very-long-workspace-name-for-enterprise-kubernetes-production-infrastructure-operations-2026",
			workspaceID: "12345678",
			want:        "vp-kanban-very-long-workspace-name-for-enterprise-kubernetes-pr",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := BuildWorkspaceSkillName(tc.wsName, tc.customSlug, tc.workspaceID)
			if got != tc.want {
				t.Fatalf("BuildWorkspaceSkillName(%q, %q, %q) = %q, want %q", tc.wsName, tc.customSlug, tc.workspaceID, got, tc.want)
			}
			if !IsValidManagedSkillName(got) {
				t.Fatalf("generated skill name %q must pass IsValidManagedSkillName", got)
			}
		})
	}
}

// @owasp OWASP-A01-18, OWASP-A05-02, ASVS-V01-02, ASVS-V05-09
func TestIsValidManagedSkillNameRejectsTraversalAndNonManagedNames(t *testing.T) {
	valid := []string{
		"vp-kanban-infra-ops",
		"vp-kanban-vibe-planet",
		"vp-kanban-ws-a1b2c3d4",
		"vp-kanban-a",
	}
	for _, s := range valid {
		if !IsValidManagedSkillName(s) {
			t.Errorf("expected %q to be valid managed skill name", s)
		}
	}

	invalid := []string{
		"",
		"vp-kanban-",
		"vp-kanban--bad",
		"vp-kanban-bad-",
		"tdd-playwright-e2e",
		"owasp-security-coverage",
		"vp-kanban-../escape",
		"vp-kanban-a/b",
		`vp-kanban-a\b`,
		"vp-kanban-UPPER",
		"vp-kanban-has space",
		"../vp-kanban-ops",
		"vp-kanban-" + strings.Repeat("a", 60),
	}
	for _, s := range invalid {
		if IsValidManagedSkillName(s) {
			t.Errorf("expected %q to be rejected as managed skill name", s)
		}
	}
}

func TestRenderWorkspaceSkillIncludesWorkspaceIdentityLabelsAndRules(t *testing.T) {
	kw := store.KanbanWorkspace{
		ID:          "kw-ops-1234",
		Name:        "本番インフラ運用",
		Description: "インフラ横断の脆弱性・変更・異常ロールバック管理",
		DefaultSort: "priority",
		Columns: []store.KanbanColumnConfig{
			{ID: "needs_attention", Label: "異常・ロールバック", CEL: `status == "needs_attention" || agent_status in ["failed", "cancelled"]`, Color: "rose"},
			{ID: "todo", Label: "待機", CEL: `status in ["backlog", "todo"] && !needs_attention`, Color: "sky"},
			{ID: "in_progress", Label: "作業中", CEL: `status == "in_progress" && !needs_attention`, Color: "indigo"},
			{ID: "in_review", Label: "確認・レビュー待ち", CEL: `status == "in_review" || agent_status == "waiting_permission"`, Color: "amber"},
			{ID: "done", Label: "完了", CEL: `status == "done"`, Color: "emerald"},
		},
		LabelCatalog: []store.KanbanLabelDef{
			{Name: "kind:vuln", Group: "kind", Color: "rose", Description: "脆弱性対応", Exclusive: true, Enabled: true},
			{Name: "review:pre-update", Group: "review", Color: "amber", Description: "更新前レビュー待ち", Exclusive: true, Enabled: true},
			{Name: "kind:disabled-item", Group: "kind", Color: "slate", Description: "無効ラベル", Exclusive: true, Enabled: false},
		},
		SkillConfig: store.KanbanSkillConfig{
			Enabled:            true,
			SkillSlug:          "prod-infra",
			AutoCommit:         true,
			SyncMode:           "commit",
			CustomInstructions: "本番クラスターへの破壊的変更は必ずメンテ窓内で実施すること。",
			Rules: []store.KanbanSkillRule{
				{
					ID:          "infra-vuln",
					Name:        "脆弱性対応フロー",
					Description: "検出→影響調査→更新前レビュー→更新→動作確認→異常時ロールバック",
					MatchCEL:    `"kind:vuln" in labels`,
					Guidance:    "更新前に必ず review:pre-update で人の承認を得ること。",
					Enabled:     true,
				},
				{
					ID:       "disabled-rule",
					Name:     "無効ルール",
					Guidance: "SHOULD_NOT_APPEAR",
					Enabled:  false,
				},
			},
		},
	}

	projects := []store.Project{
		{ID: "proj-1", Name: "infra-k8s", RepoURL: "https://github.com/acme/infra-k8s.git"},
	}

	rendered, err := RenderWorkspaceSkill(kw, projects)
	if err != nil {
		t.Fatalf("RenderWorkspaceSkill: %v", err)
	}
	if rendered.SkillName != "vp-kanban-prod-infra" {
		t.Fatalf("SkillName = %q, want vp-kanban-prod-infra", rendered.SkillName)
	}
	if rendered.RelPath != ".agents/skills/vp-kanban-prod-infra/SKILL.md" {
		t.Fatalf("RelPath = %q", rendered.RelPath)
	}
	if len(rendered.ContentSHA256) != 64 {
		t.Fatalf("expected 64-char sha256, got %q", rendered.ContentSHA256)
	}

	mustContain := []string{
		"name: vp-kanban-prod-infra",
		"[Workspace: 本番インフラ運用]",
		`vibe-planet:managed workspace_id="kw-ops-1234" skill_name="vp-kanban-prod-infra"`,
		"# 本番インフラ運用",
		"`kw-ops-1234`",
		"`infra-k8s`",
		"`kind:vuln`",
		"`review:pre-update`",
		"脆弱性対応フロー",
		"更新前に必ず review:pre-update で人の承認を得ること。",
		"本番クラスターへの破壊的変更は必ずメンテ窓内で実施すること。",
		"update_task",
		`status: "done"`,
		"outcome:fixed",
		"完了条件",
		"completion_criteria",
		"route:followup",
	}
	for _, needle := range mustContain {
		if !strings.Contains(rendered.Content, needle) {
			t.Errorf("rendered SKILL.md missing %q", needle)
		}
	}
	for _, forbidden := range []string{"kind:disabled-item", "SHOULD_NOT_APPEAR"} {
		if strings.Contains(rendered.Content, forbidden) {
			t.Errorf("rendered SKILL.md should not include disabled item %q", forbidden)
		}
	}

	// Managed marker round-trip
	if gotID := ExtractManagedWorkspaceID(rendered.Content); gotID != "kw-ops-1234" {
		t.Fatalf("ExtractManagedWorkspaceID = %q, want kw-ops-1234", gotID)
	}
	if gotID := ExtractManagedWorkspaceID("---\nname: tdd-playwright-e2e\n---\n# Hand-written skill"); gotID != "" {
		t.Fatalf("hand-written skill must return empty managed workspace ID, got %q", gotID)
	}

	// Deterministic hash
	rendered2, err := RenderWorkspaceSkill(kw, projects)
	if err != nil {
		t.Fatalf("RenderWorkspaceSkill second call: %v", err)
	}
	if rendered.ContentSHA256 != rendered2.ContentSHA256 {
		t.Fatalf("expected deterministic sha256, got %s vs %s", rendered.ContentSHA256, rendered2.ContentSHA256)
	}
}
