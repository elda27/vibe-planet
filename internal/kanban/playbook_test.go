package kanban

import (
	"strings"
	"testing"

	"github.com/elda27/vibe-planet/internal/store"
)

func TestDefaultPlaybooksForProfile(t *testing.T) {
	infra := DefaultPlaybooksForProfile("infra_ops")
	if len(infra) < 3 {
		t.Fatalf("expected at least 3 default playbooks for infra_ops, got %d", len(infra))
	}
	foundVuln := false
	for _, pb := range infra {
		if pb.TemplateID == "vuln-remediation" {
			foundVuln = true
			if len(pb.Steps) < 4 {
				t.Fatalf("expected vuln-remediation to have >=4 steps, got %d", len(pb.Steps))
			}
			if !pb.Enabled {
				t.Fatalf("expected vuln-remediation to be enabled by default")
			}
			// Fail-closed check: unknown environment (no env:* label) must pause at gate_if
			unknownEnvTask := IssueContext{
				Title:  "Unknown env vuln",
				Labels: []string{"kind:vuln", "severity:medium"},
			}
			if dec := EvaluatePlaybookGate(pb.Steps[1], unknownEnvTask); !dec.RequiresApproval {
				t.Fatalf("expected unknown-env task to require approval (fail-closed), got %+v", dec)
			}
			// Code-analyzed non-prod (env:dev) without high risk passes gate_if
			devTask := IssueContext{
				Title:  "Dev env vuln",
				Labels: []string{"kind:vuln", "env:dev", "severity:medium"},
			}
			if dec := EvaluatePlaybookGate(pb.Steps[1], devTask); dec.RequiresApproval {
				t.Fatalf("expected code-analyzed dev task without risk to pass gate_if, got %+v", dec)
			}
		}
	}
	if !foundVuln {
		t.Fatalf("expected vuln-remediation template in infra_ops playbooks")
	}

	dev := DefaultPlaybooksForProfile("dev_flow")
	if len(dev) < 2 {
		t.Fatalf("expected at least 2 default playbooks for dev_flow, got %d", len(dev))
	}
}

func TestEvaluatePlaybookGate(t *testing.T) {
	devSafe := IssueContext{
		Title:    "Update lodash",
		Status:   "in_progress",
		Priority: "medium",
		Labels:   []string{"kind:vuln", "env:dev", "severity:medium"},
	}
	prodBreaking := IssueContext{
		Title:    "Upgrade openssl",
		Status:   "in_progress",
		Priority: "high",
		Labels:   []string{"kind:vuln", "env:prod", "risk:breaking", "severity:critical"},
	}

	// 1. auto gate always passes
	autoStep := store.KanbanPlaybookStep{
		ID:       "step-1",
		Name:     "影響調査",
		GateMode: "auto",
	}
	if res := EvaluatePlaybookGate(autoStep, prodBreaking); res.RequiresApproval {
		t.Fatalf("expected auto step not to require approval, got %+v", res)
	}

	// 2. human gate requires approval unless matched by AutoApprovePatterns
	humanStep := store.KanbanPlaybookStep{
		ID:       "step-2",
		Name:     "適用前承認",
		GateMode: "human",
		AutoApprovePatterns: []string{
			`"kind:vuln" in labels && "env:dev" in labels && !("risk:breaking" in labels)`,
		},
	}
	if res := EvaluatePlaybookGate(humanStep, prodBreaking); !res.RequiresApproval {
		t.Fatalf("expected prodBreaking to require approval on human step")
	}
	if res := EvaluatePlaybookGate(humanStep, devSafe); res.RequiresApproval || !res.MatchedLearnedRule {
		t.Fatalf("expected devSafe to auto-pass via learned pattern, got %+v", res)
	}

	// 3. gate_if stops only when GateCEL matches
	condStep := store.KanbanPlaybookStep{
		ID:       "step-3",
		Name:     "条件付きゲート",
		GateMode: "gate_if",
		GateCEL:  `"env:prod" in labels || "risk:breaking" in labels`,
	}
	if res := EvaluatePlaybookGate(condStep, devSafe); res.RequiresApproval {
		t.Fatalf("expected devSafe to pass gate_if, got %+v", res)
	}
	if res := EvaluatePlaybookGate(condStep, prodBreaking); !res.RequiresApproval {
		t.Fatalf("expected prodBreaking to stop at gate_if, got %+v", res)
	}
}

func TestDeriveTaskConditionCEL(t *testing.T) {
	cel := DeriveTaskConditionCEL([]string{"kind:vuln", "env:dev", "severity:medium"})
	if !strings.Contains(cel, `"kind:vuln" in labels`) || !strings.Contains(cel, `"env:dev" in labels`) {
		t.Fatalf("expected kind:vuln and env:dev in derived CEL, got %q", cel)
	}
	if !strings.Contains(cel, `!("risk:breaking" in labels)`) {
		t.Fatalf("expected non-breaking safety guard in derived CEL, got %q", cel)
	}
	if err := ValidateCEL(cel); err != nil {
		t.Fatalf("derived CEL must be valid, got err=%v for %q", err, cel)
	}
	ok, err := EvalCEL(cel, IssueContext{Labels: []string{"kind:vuln", "env:dev", "severity:medium"}})
	if err != nil || !ok {
		t.Fatalf("derived CEL should match source task, ok=%v err=%v", ok, err)
	}
	okBreaking, err := EvalCEL(cel, IssueContext{Labels: []string{"kind:vuln", "env:dev", "risk:breaking"}})
	if err != nil || okBreaking {
		t.Fatalf("derived CEL should NOT match breaking task, ok=%v err=%v", okBreaking, err)
	}

	// Unknown environment must NOT derive an auto-approve rule that matches arbitrary unknown-env tasks
	unknownCEL := DeriveTaskConditionCEL([]string{"kind:vuln", "severity:medium"})
	if !strings.Contains(unknownCEL, `"env:dev" in labels`) && !strings.Contains(unknownCEL, `"env:staging" in labels`) {
		t.Fatalf("unknown-env derived CEL must require explicit non-prod env, got %q", unknownCEL)
	}
	okUnknown, err := EvalCEL(unknownCEL, IssueContext{Labels: []string{"kind:vuln", "severity:medium"}})
	if err != nil || okUnknown {
		t.Fatalf("derived CEL must NOT auto-approve unknown-env task, ok=%v err=%v cel=%q", okUnknown, err, unknownCEL)
	}
}

func TestSimulatePlaybook(t *testing.T) {
	pb := store.KanbanPlaybook{
		ID:       "pb-vuln",
		Name:     "脆弱性対応",
		MatchCEL: `"kind:vuln" in labels`,
		Enabled:  true,
		Steps: []store.KanbanPlaybookStep{
			{ID: "s1", Name: "調査", GateMode: "auto"},
			{ID: "s2", Name: "適用", GateMode: "gate_if", GateCEL: `"env:prod" in labels || "risk:breaking" in labels`},
			{ID: "s3", Name: "検証", GateMode: "auto"},
		},
	}
	tasks := []IssueContext{
		{Title: "dev safe", Labels: []string{"kind:vuln", "env:dev"}},
		{Title: "dev safe 2", Labels: []string{"kind:vuln", "env:dev"}},
		{Title: "prod vuln", Labels: []string{"kind:vuln", "env:prod"}},
		{Title: "other feature", Labels: []string{"kind:feature"}},
	}
	sim := SimulatePlaybook(pb, tasks)
	if sim.MatchedTasks != 3 {
		t.Fatalf("expected 3 matched tasks, got %d", sim.MatchedTasks)
	}
	if sim.FullyAutoTasks != 2 {
		t.Fatalf("expected 2 fully auto tasks, got %d", sim.FullyAutoTasks)
	}
	if sim.HumanApprovalTasks != 1 {
		t.Fatalf("expected 1 human approval task, got %d", sim.HumanApprovalTasks)
	}
}

func TestSuggestPlaybookPromotions(t *testing.T) {
	pb := store.KanbanPlaybook{
		ID:      "pb-vuln",
		Name:    "脆弱性対応",
		Enabled: true,
		Steps: []store.KanbanPlaybookStep{
			{ID: "s2", Name: "適用承認", GateMode: "human", AutoApprovePatterns: []string{`"kind:vuln" in labels && "env:staging" in labels`}},
		},
		ApprovalHistory: []store.KanbanPlaybookApprovalStat{
			{StepID: "s2", ConditionCEL: `"kind:vuln" in labels && "env:dev" in labels && !("risk:breaking" in labels)`, ApprovedCount: 3},
			{StepID: "s2", ConditionCEL: `"kind:vuln" in labels && "env:staging" in labels`, ApprovedCount: 4}, // already promoted
			{StepID: "s2", ConditionCEL: `"kind:vuln" in labels && "env:prod" in labels`, ApprovedCount: 1},    // below threshold
		},
	}
	suggestions := SuggestPlaybookPromotions([]store.KanbanPlaybook{pb}, 2)
	if len(suggestions) != 1 {
		t.Fatalf("expected 1 promotion suggestion, got %d: %+v", len(suggestions), suggestions)
	}
	if suggestions[0].StepID != "s2" || !strings.Contains(suggestions[0].ConditionCEL, `"env:dev"`) {
		t.Fatalf("unexpected suggestion: %+v", suggestions[0])
	}
}

func TestRenderWorkspaceSkillIncludesPlaybooks(t *testing.T) {
	kw := store.KanbanWorkspace{
		ID:        "ws-12345678",
		Name:      "Infra Ops",
		Playbooks: DefaultPlaybooksForProfile("infra_ops"),
	}
	rendered, err := RenderWorkspaceSkill(kw, nil)
	if err != nil {
		t.Fatalf("RenderWorkspaceSkill failed: %v", err)
	}
	if !strings.Contains(rendered.Content, "Playbook") || !strings.Contains(rendered.Content, "vuln-remediation") {
		t.Fatalf("expected rendered skill to document playbooks, got:\n%s", rendered.Content)
	}
	if !strings.Contains(rendered.Content, "decision_brief") || !strings.Contains(rendered.Content, "questions") {
		t.Fatalf("expected rendered skill to document decision_brief.questions schema, got:\n%s", rendered.Content)
	}
}
