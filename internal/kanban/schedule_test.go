package kanban

import (
	"strings"
	"testing"
	"time"

	"github.com/elda27/vibe-planet/internal/store"
)

func TestParseCronAndMatches(t *testing.T) {
	validCases := []struct {
		name      string
		expr      string
		matchAt   time.Time
		noMatchAt time.Time
	}{
		{
			name:      "daily 09:00",
			expr:      "0 9 * * *",
			matchAt:   time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC),
			noMatchAt: time.Date(2026, 12, 21, 9, 1, 0, 0, time.UTC),
		},
		{
			name:      "every 30 minutes",
			expr:      "*/30 * * * *",
			matchAt:   time.Date(2026, 12, 21, 14, 30, 0, 0, time.UTC),
			noMatchAt: time.Date(2026, 12, 21, 14, 15, 0, 0, time.UTC),
		},
		{
			name:      "weekdays 09:00 and 15:00",
			expr:      "0 9,15 * * 1-5",
			matchAt:   time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC), // Monday
			noMatchAt: time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC),  // Sunday
		},
		{
			name:      "sunday as 7",
			expr:      "0 10 * * 7",
			matchAt:   time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC), // Sunday
			noMatchAt: time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC), // Monday
		},
		{
			name:      "stepped range",
			expr:      "10-40/15 * * * *",
			matchAt:   time.Date(2026, 12, 21, 8, 25, 0, 0, time.UTC),
			noMatchAt: time.Date(2026, 12, 21, 8, 30, 0, 0, time.UTC),
		},
		{
			name:      "hourly macro",
			expr:      "@hourly",
			matchAt:   time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC),
			noMatchAt: time.Date(2026, 12, 21, 12, 5, 0, 0, time.UTC),
		},
		{
			name:      "daily macro",
			expr:      "@daily",
			matchAt:   time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC),
			noMatchAt: time.Date(2026, 12, 21, 1, 0, 0, 0, time.UTC),
		},
		{
			name:      "posix dom or dow union when both restricted",
			expr:      "0 8 15 * 1",
			matchAt:   time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC), // Monday (not 15th)
			noMatchAt: time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC), // Tuesday (not 15th)
		},
	}

	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			sched, err := ParseCron(tc.expr)
			if err != nil {
				t.Fatalf("ParseCron(%q) unexpected error: %v", tc.expr, err)
			}
			if !sched.Matches(tc.matchAt) {
				t.Errorf("expected %q to match %v", tc.expr, tc.matchAt)
			}
			if sched.Matches(tc.noMatchAt) {
				t.Errorf("expected %q NOT to match %v", tc.expr, tc.noMatchAt)
			}
		})
	}

	invalidExprs := []string{
		"",
		"* * *",
		"* * * * * *",
		"60 * * * *",
		"* 24 * * *",
		"* * 0 * *",
		"* * 32 * *",
		"* * * 13 *",
		"* * * * 8",
		"*/0 * * * *",
		"10-5 * * * *",
		"abc * * * *",
		"@unknown",
		strings.Repeat("1,", 70) + "2 * * * *",
	}
	for _, bad := range invalidExprs {
		if _, err := ParseCron(bad); err == nil {
			t.Errorf("ParseCron(%q) expected error, got nil", bad)
		}
	}
}

func TestCronNextAfterRespectsTimezone(t *testing.T) {
	loc, tzName, err := NormalizeTimezone("Asia/Tokyo")
	if err != nil {
		t.Fatalf("NormalizeTimezone(Asia/Tokyo): %v", err)
	}
	if tzName != "Asia/Tokyo" {
		t.Fatalf("tzName = %q, want Asia/Tokyo", tzName)
	}

	sched, err := ParseCron("0 9 * * *")
	if err != nil {
		t.Fatalf("ParseCron: %v", err)
	}

	// 2026-12-20 08:30 JST -> next is 2026-12-20 09:00 JST
	from := time.Date(2026, 12, 20, 8, 30, 0, 0, loc)
	next, ok := sched.NextAfter(from, loc)
	if !ok {
		t.Fatal("expected next match")
	}
	want := time.Date(2026, 12, 20, 9, 0, 0, 0, loc)
	if !next.Equal(want) {
		t.Fatalf("NextAfter = %v, want %v", next, want)
	}

	// Invalid timezone is rejected
	if _, _, err := NormalizeTimezone("Mars/Olympus_Mons"); err == nil {
		t.Fatal("expected invalid timezone to fail")
	}
	// Empty defaults to Asia/Tokyo
	_, defName, err := NormalizeTimezone("")
	if err != nil || defName != DefaultScheduleTimezone {
		t.Fatalf("NormalizeTimezone(\"\") = (%q, %v), want (%q, nil)", defName, err, DefaultScheduleTimezone)
	}
}

func TestInferProfileAndMergeDefaultSchedules(t *testing.T) {
	// 1. Existing Infra / Vulnerability Workspace gets vuln scan + status monitor + ops health check, ALL OFF by default
	existingInfra := store.KanbanWorkspace{
		ID:          "kw-existing-infra",
		Name:        "本番インフラ運用",
		Description: "脆弱性対応・構成管理",
		LabelCatalog: []store.KanbanLabelDef{
			{Name: "kind:vuln", Group: "kind", Enabled: true},
		},
		SkillConfig: store.KanbanSkillConfig{
			Rules: []store.KanbanSkillRule{
				{ID: "infra-vuln", Name: "脆弱性対応フロー", Enabled: true},
			},
		},
		SchedulesSeeded: false,
	}

	if prof := InferWorkspaceScheduleProfile(existingInfra); prof != "infra_ops" {
		t.Fatalf("InferWorkspaceScheduleProfile(existingInfra) = %q, want infra_ops", prof)
	}

	changed := MergeDefaultKanbanSchedules(&existingInfra, false)
	if !changed {
		t.Fatal("expected existing workspace to be updated with default schedules")
	}
	if !existingInfra.SchedulesSeeded {
		t.Fatal("expected SchedulesSeeded=true after merge")
	}
	if len(existingInfra.Schedules) < 2 {
		t.Fatalf("expected at least 2 default schedules, got %d", len(existingInfra.Schedules))
	}

	var hasVuln, hasStatus bool
	for _, s := range existingInfra.Schedules {
		if s.Enabled {
			t.Errorf("existing workspace default schedule %q MUST default to OFF (enabled=false)", s.ID)
		}
		if !s.IsDefault {
			t.Errorf("seeded schedule %q should have IsDefault=true", s.ID)
		}
		if _, err := ParseCron(s.CronExpr); err != nil {
			t.Errorf("default schedule %q has invalid cron %q: %v", s.ID, s.CronExpr, err)
		}
		if s.ID == "default-vuln-scan" {
			hasVuln = true
		}
		if s.ID == "default-status-monitor" {
			hasStatus = true
		}
	}
	if !hasVuln || !hasStatus {
		t.Fatalf("expected both default-vuln-scan and default-status-monitor, got %+v", existingInfra.Schedules)
	}

	// 2. Re-running merge is idempotent and does not duplicate or flip user toggles
	existingInfra.Schedules[0].Enabled = true
	if MergeDefaultKanbanSchedules(&existingInfra, false) {
		t.Fatal("expected second merge with all default IDs present to report changed=false")
	}
	if !existingInfra.Schedules[0].Enabled {
		t.Fatal("re-merge must preserve user's enabled=true setting")
	}

	// 3. New infra_ops workspace with enabledByDefault=true enables core defaults (vuln scan + status monitor)
	newInfra := store.KanbanWorkspace{
		ID:   "kw-new-infra",
		Name: "脆弱性対応ボード",
	}
	MergeDefaultKanbanSchedules(&newInfra, true)
	enabledCount := 0
	for _, s := range newInfra.Schedules {
		if s.ID == "default-vuln-scan" || s.ID == "default-status-monitor" {
			if !s.Enabled {
				t.Errorf("new workspace core default schedule %q should be enabled=true", s.ID)
			}
			enabledCount++
		}
	}
	if enabledCount != 2 {
		t.Fatalf("expected 2 core enabled schedules on new infra workspace, got %d", enabledCount)
	}

	// 4. Dev flow workspace inference
	devWS := store.KanbanWorkspace{
		ID:   "kw-dev",
		Name: "vibe-planet",
		LabelCatalog: []store.KanbanLabelDef{
			{Name: "type:feature", Group: "type", Enabled: true},
		},
	}
	if prof := InferWorkspaceScheduleProfile(devWS); prof != "dev_flow" {
		t.Fatalf("InferWorkspaceScheduleProfile(devWS) = %q, want dev_flow", prof)
	}
}

func TestRenderWorkspaceSkillIncludesEnabledSchedulesOnly(t *testing.T) {
	kw := store.KanbanWorkspace{
		ID:   "kw-sched-1",
		Name: "Infra Security",
		Schedules: []store.KanbanScheduleTask{
			{
				ID:        "default-vuln-scan",
				Name:      "脆弱性調査",
				Enabled:   true,
				IsDefault: true,
				CronExpr:  "0 9 * * *",
				Timezone:  "Asia/Tokyo",
			},
			{
				ID:        "default-status-monitor",
				Name:      "ステータス監視",
				Enabled:   false,
				IsDefault: true,
				CronExpr:  "0 * * * *",
				Timezone:  "Asia/Tokyo",
			},
		},
	}
	rendered, err := RenderWorkspaceSkill(kw, nil)
	if err != nil {
		t.Fatalf("RenderWorkspaceSkill: %v", err)
	}
	if !strings.Contains(rendered.Content, "脆弱性調査") || !strings.Contains(rendered.Content, "0 9 * * *") {
		t.Errorf("expected enabled schedule in rendered SKILL.md, got:\n%s", rendered.Content)
	}
	if strings.Contains(rendered.Content, "ステータス監視") {
		t.Errorf("disabled schedule should not be rendered in SKILL.md")
	}
}

func TestDefaultVulnScanPromptsEnforceStrictWorkspaceScope(t *testing.T) {
	for _, profile := range []string{"infra_ops", "incident_triage", "dev_flow", "general"} {
		schedules := DefaultWorkspaceSchedules(profile, true)
		foundVuln := false
		for _, sc := range schedules {
			if sc.Category != "vulnerability" {
				continue
			}
			foundVuln = true
			if !strings.Contains(sc.Prompt, "Workspace 外") || !strings.Contains(sc.Prompt, "{{project.repo_path}}") {
				t.Errorf("profile %q vuln schedule prompt must enforce strict workspace/project scope, got:\n%s", profile, sc.Prompt)
			}
		}
		if !foundVuln {
			t.Errorf("expected vulnerability schedule for profile %q", profile)
		}
	}
}

func TestDefaultSchedulePromptsIncludeDoneClosureGuidance(t *testing.T) {
	for _, profile := range []string{"infra_ops", "incident_triage", "dev_flow", "general"} {
		schedules := DefaultWorkspaceSchedules(profile, true)
		checked := 0
		for _, sc := range schedules {
			if sc.Category != "status_monitor" && sc.Category != "vulnerability" {
				continue
			}
			checked++
			for _, want := range []string{`"done"`, "完了条件", "別タスク"} {
				if !strings.Contains(sc.Prompt, want) {
					t.Errorf("profile %q schedule %q prompt should contain %q, got:\n%s", profile, sc.ID, want, sc.Prompt)
				}
			}
		}
		if checked == 0 {
			t.Errorf("expected schedules checked for profile %q", profile)
		}
	}
}
