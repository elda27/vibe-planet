package kanban

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/elda27/vibe-planet/internal/store"
)

const (
	MaxPlaybooksPerWorkspace = 20
	MaxStepsPerPlaybook      = 12
	MaxChecksPerStep         = 20
	MaxAutoPatternsPerStep   = 20
)

var reSafePlaybookID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

// PlaybookGateDecision represents the outcome of evaluating a step gate against a task.
type PlaybookGateDecision struct {
	RequiresApproval   bool   `json:"requires_approval"`
	MatchedLearnedRule bool   `json:"matched_learned_rule"`
	MatchedPattern     string `json:"matched_pattern,omitempty"`
	Reason             string `json:"reason"`
}

// PlaybookSimulationResult summarizes how a playbook classifies existing tasks into
// fully-automated vs human-approval flows.
type PlaybookSimulationResult struct {
	MatchedTasks       int `json:"matched_tasks"`
	FullyAutoTasks     int `json:"fully_auto_tasks"`
	HumanApprovalTasks int `json:"human_approval_tasks"`
}

// PlaybookPromotionSuggestion proposes elevating a repeatedly approved condition into an auto-pass rule.
type PlaybookPromotionSuggestion struct {
	PlaybookID    string `json:"playbook_id"`
	PlaybookName  string `json:"playbook_name"`
	StepID        string `json:"step_id"`
	StepName      string `json:"step_name"`
	ConditionCEL  string `json:"condition_cel"`
	ApprovedCount int    `json:"approved_count"`
	Summary       string `json:"summary"`
}

// DefaultPlaybooksForProfile returns starter playbook templates tailored to the workspace profile.
// Templates start with safe human gates and evolve as the user approves and promotes rules.
func DefaultPlaybooksForProfile(profile string) []store.KanbanPlaybook {
	vulnPB := store.KanbanPlaybook{
		ID:          "pb-vuln-remediation",
		Name:        "脆弱性対応フロー",
		Description: "検出された脆弱性に対し、影響・副作用調査とバックアップ確認を経て安全に更新適用・動作確認まで進めます。",
		TemplateID:  "vuln-remediation",
		MatchCEL:    `"kind:vuln" in labels`,
		Enabled:     true,
		IsDefault:   true,
		Steps: []store.KanbanPlaybookStep{
			{
				ID:          "impact-analysis",
				Name:        "影響・副作用調査",
				Description: "コード解析により対象環境（本番/検証）・依存関係・破壊的変更の有無を調査します",
				Phase:       "investigating",
				Prompt:      "対象の脆弱性について依存関係・バージョン差分・破壊的変更やサイドエフェクトの有無を調査し、コード・設定ファイル解析の結果から本番(env:prod)か検証/開発(env:dev/env:staging)かを特定できた場合のみ env:* ラベルと根拠(env_evidence)を記載してください。コード解析で環境を特定できない場合は推測で非本番にせず不明のまま人承認へ回してください。",
				RequiredChecks: []string{
					"コード・設定解析で対象環境（本番/検証）を特定（不明なら推測せず人承認へ）",
					"対象バージョン・依存関係の影響範囲を確認",
					"サイドエフェクト・破壊的変更の有無を確認",
				},
				GateMode:     "auto",
				TargetStatus: "in_progress",
			},
			{
				ID:          "backup-rollback",
				Name:        "バックアップ・戻し手順確認",
				Description: "バックアップ要否とロールバック手順を明文化し、本番・環境不明・高リスク案件は人承認で止めます（Fail-Closed）",
				Phase:       "pre-update",
				Prompt:      "バックアップの要否・取得方法および異常時のロールバック手順を整理し、Decision Brief に記載してください。",
				RequiredChecks: []string{
					"バックアップ要否と取得手順を確認",
					"切り戻し（ロールバック）手順を明文化",
				},
				GateMode:     "gate_if",
				GateCEL:      `!("env:dev" in labels || "env:staging" in labels) || "risk:breaking" in labels || "risk:data-migration" in labels || "severity:critical" in labels`,
				TargetStatus: "in_progress",
			},
			{
				ID:          "apply-update",
				Name:        "更新適用・テスト",
				Description: "更新を適用しテストを実行します（初期設定は人承認ゲート。慣れてきたら条件付き・自動通過へ昇格可能）",
				Phase:       "applying",
				Prompt:      "承認された更新プランに従ってパッチ・依存更新を適用し、ビルドおよびテストを実行してください。",
				RequiredChecks: []string{
					"更新適用プランの最終承認",
					"テスト・ビルド検証の実行計画を確認",
				},
				GateMode:     "human",
				TargetStatus: "in_progress",
			},
			{
				ID:          "verify-close",
				Name:        "動作確認・完了",
				Description: "適用後の動作確認を行い、問題なければ完了へ進めます",
				Phase:       "verifying",
				Prompt:      "更新後の動作確認・ヘルスチェックを実施し、タスクの完了条件 (completion_criteria) を満たしていれば outcome:fixed で status=\"done\" に完了してください。スコープ外の残件があれば parent_task_id と route:followup を付けて別タスクで起票してください。",
				RequiredChecks: []string{
					"動作確認・ヘルスチェック合格",
				},
				GateMode:     "auto",
				TargetStatus: "done",
			},
		},
	}

	depPB := store.KanbanPlaybook{
		ID:          "pb-dep-upgrade",
		Name:        "依存・パッチ更新フロー",
		Description: "通常の依存アップデートを自動調査・テストし、非破壊の低リスク更新は自動通過させます。",
		TemplateID:  "dep-upgrade",
		MatchCEL:    `"kind:upgrade" in labels`,
		Enabled:     true,
		IsDefault:   true,
		Steps: []store.KanbanPlaybookStep{
			{
				ID:          "changelog-check",
				Name:        "変更点・破壊的変更チェック",
				Description: "リリースノートと破壊的変更を確認します",
				Phase:       "investigating",
				Prompt:      "依存パッケージの CHANGELOG を確認し、破壊的変更の有無を判定してください。",
				RequiredChecks: []string{
					"CHANGELOG / 破壊的変更の有無を確認",
				},
				GateMode:     "auto",
				TargetStatus: "in_progress",
			},
			{
				ID:          "worktree-test",
				Name:        "Worktree適用・テスト実行",
				Description: "隔離 Worktree 上で更新とテストを自動実行します",
				Phase:       "applying",
				Prompt:      "隔離 Worktree で依存更新を適用し、全テストを実行してください。",
				RequiredChecks: []string{
					"自動テスト・ビルド全件パス",
				},
				GateMode:     "auto",
				TargetStatus: "in_progress",
			},
			{
				ID:          "pr-merge-gate",
				Name:        "PR・反映確認",
				Description: "コード解析で非本番と確定した非破壊更新のみ自動通過し、本番・環境不明・破壊的変更は人承認を求めます",
				Phase:       "verifying",
				Prompt:      "PR を作成し、条件ゲートを通過した場合は反映まで完了してください。",
				RequiredChecks: []string{
					"差分レビュー・反映可否の確認",
				},
				GateMode:     "gate_if",
				GateCEL:      `!("env:dev" in labels || "env:staging" in labels) || "risk:breaking" in labels`,
				TargetStatus: "done",
			},
		},
	}

	infraChangePB := store.KanbanPlaybook{
		ID:          "pb-infra-change",
		Name:        "構成変更・インフラ作業",
		Description: "インフラ構成変更の Plan 作成から承認・適用・確認までを標準化します。",
		TemplateID:  "infra-change",
		MatchCEL:    `"kind:change" in labels`,
		Enabled:     true,
		IsDefault:   true,
		Steps: []store.KanbanPlaybookStep{
			{
				ID:          "plan-impact",
				Name:        "影響調査・Plan作成",
				Description: "変更差分（plan）と影響範囲を自動作成します",
				Phase:       "investigating",
				Prompt:      "構成変更の Plan を作成し、影響範囲・ダウンタイム・バックアップ要件を整理してください。",
				RequiredChecks: []string{
					"Plan 差分の確認",
					"ダウンタイム・バックアップ要否の確認",
				},
				GateMode:     "auto",
				TargetStatus: "in_progress",
			},
			{
				ID:          "plan-approval",
				Name:        "Planレビュー承認",
				Description: "適用前に必ず人の Go/No-Go を確認します",
				Phase:       "pre-update",
				Prompt:      "Plan レビューに必要な情報（差分・影響・切り戻し手順）を Decision Brief へまとめてください。",
				RequiredChecks: []string{
					"Plan の Go/No-Go 承認",
					"メンテ窓・切り戻し手順の確認",
				},
				GateMode:     "human",
				TargetStatus: "in_progress",
			},
			{
				ID:          "apply-change",
				Name:        "変更適用",
				Description: "本番・環境不明・停止を伴う変更は適用直前にも確認します（Fail-Closed）",
				Phase:       "applying",
				Prompt:      "承認された Plan を適用し、結果を記録してください。",
				RequiredChecks: []string{
					"適用ログ・状態正常を確認",
				},
				GateMode:     "gate_if",
				GateCEL:      `!("env:dev" in labels || "env:staging" in labels) || "risk:downtime" in labels`,
				TargetStatus: "in_progress",
			},
			{
				ID:          "post-verify",
				Name:        "動作確認・クローズ",
				Description: "疎通・監視メトリクスを確認して完了します",
				Phase:       "verifying",
				Prompt:      "適用後の動作確認・監視アラート異常なしを確認し、完了条件 (completion_criteria) を満たしていれば status=\"done\" で完了してください。後続の残件があれば parent_task_id と route:followup を付けて別タスクで起票してください。",
				RequiredChecks: []string{
					"適用後ヘルスチェック合格",
				},
				GateMode:     "auto",
				TargetStatus: "done",
			},
		},
	}

	switch strings.ToLower(strings.TrimSpace(profile)) {
	case "dev_flow":
		return []store.KanbanPlaybook{depPB, vulnPB}
	case "infra_ops", "incident_triage":
		return []store.KanbanPlaybook{vulnPB, infraChangePB, depPB}
	default:
		return []store.KanbanPlaybook{vulnPB, depPB, infraChangePB}
	}
}

// EvaluatePlaybookGate determines whether a task must pause for human approval at step.
func EvaluatePlaybookGate(step store.KanbanPlaybookStep, ctx IssueContext) PlaybookGateDecision {
	// 1. Check learned auto-approve patterns first (user-promoted rules).
	for _, pat := range step.AutoApprovePatterns {
		trimmed := strings.TrimSpace(pat)
		if trimmed == "" {
			continue
		}
		if matched, err := EvalCEL(trimmed, ctx); err == nil && matched {
			return PlaybookGateDecision{
				RequiresApproval:   false,
				MatchedLearnedRule: true,
				MatchedPattern:     trimmed,
				Reason:             "学習ルールにより自動通過: " + trimmed,
			}
		}
	}

	mode := strings.ToLower(strings.TrimSpace(step.GateMode))
	switch mode {
	case "auto", "":
		return PlaybookGateDecision{
			RequiresApproval: false,
			Reason:           "自動通過ステップ",
		}
	case "human":
		return PlaybookGateDecision{
			RequiresApproval: true,
			Reason:           "常に人承認ゲート",
		}
	case "gate_if":
		cel := strings.TrimSpace(step.GateCEL)
		if cel == "" {
			return PlaybookGateDecision{
				RequiresApproval: false,
				Reason:           "条件未設定のため自動通過",
			}
		}
		matched, err := EvalCEL(cel, ctx)
		if err != nil {
			// Fail closed on invalid CEL at runtime
			return PlaybookGateDecision{
				RequiresApproval: true,
				Reason:           "条件評価エラーのため安全側で人承認",
			}
		}
		if matched {
			return PlaybookGateDecision{
				RequiresApproval: true,
				Reason:           "条件ゲート一致: " + cel,
			}
		}
		return PlaybookGateDecision{
			RequiresApproval: false,
			Reason:           "条件ゲート非該当のため自動通過",
		}
	default:
		return PlaybookGateDecision{
			RequiresApproval: true,
			Reason:           "人承認ゲート",
		}
	}
}

// DeriveTaskConditionCEL generalizes a task's namespace labels into a reusable, safe CEL condition
// suitable for auto-approve rule promotion.
func DeriveTaskConditionCEL(labels []string) string {
	var kindLabel, envLabel, sevLabel string
	hasRiskBreaking := false
	hasRiskDataMig := false
	hasRiskDowntime := false
	for _, raw := range labels {
		l := strings.TrimSpace(raw)
		if l == "" {
			continue
		}
		switch {
		case strings.HasPrefix(l, "kind:") && kindLabel == "":
			kindLabel = l
		case strings.HasPrefix(l, "env:") && envLabel == "":
			envLabel = l
		case strings.HasPrefix(l, "severity:") && sevLabel == "":
			sevLabel = l
		case l == "risk:breaking":
			hasRiskBreaking = true
		case l == "risk:data-migration":
			hasRiskDataMig = true
		case l == "risk:downtime":
			hasRiskDowntime = true
		}
	}

	parts := make([]string, 0, 6)
	if kindLabel != "" {
		parts = append(parts, fmt.Sprintf("%q in labels", kindLabel))
	}
	if envLabel != "" {
		parts = append(parts, fmt.Sprintf("%q in labels", envLabel))
	} else {
		// Fail-closed: never auto-approve tasks whose environment could not be identified by code analysis.
		parts = append(parts, `("env:dev" in labels || "env:staging" in labels)`)
	}
	if sevLabel != "" && sevLabel != "severity:critical" {
		parts = append(parts, fmt.Sprintf("%q in labels", sevLabel))
	}
	// Always guard against high-risk labels unless explicitly present on the approved task
	if !hasRiskBreaking {
		parts = append(parts, `!("risk:breaking" in labels)`)
	}
	if !hasRiskDataMig {
		parts = append(parts, `!("risk:data-migration" in labels)`)
	}
	if !hasRiskDowntime {
		parts = append(parts, `!("risk:downtime" in labels)`)
	}
	return strings.Join(parts, " && ")
}

// SimulatePlaybook evaluates how many tasks match the playbook and how many complete
// with zero human approvals vs requiring at least one human approval.
func SimulatePlaybook(pb store.KanbanPlaybook, tasks []IssueContext) PlaybookSimulationResult {
	var res PlaybookSimulationResult
	matchExpr := strings.TrimSpace(pb.MatchCEL)
	for _, tk := range tasks {
		if matchExpr != "" {
			ok, err := EvalCEL(matchExpr, tk)
			if err != nil || !ok {
				continue
			}
		}
		res.MatchedTasks++
		needsHuman := false
		for _, step := range pb.Steps {
			if EvaluatePlaybookGate(step, tk).RequiresApproval {
				needsHuman = true
				break
			}
		}
		if needsHuman {
			res.HumanApprovalTasks++
		} else {
			res.FullyAutoTasks++
		}
	}
	return res
}

// SuggestPlaybookPromotions scans approval histories across playbooks and returns conditions
// that have been repeatedly approved (>= minApprovals) and are not yet promoted to AutoApprovePatterns.
func SuggestPlaybookPromotions(playbooks []store.KanbanPlaybook, minApprovals int) []PlaybookPromotionSuggestion {
	if minApprovals <= 0 {
		minApprovals = 2
	}
	out := make([]PlaybookPromotionSuggestion, 0)
	for _, pb := range playbooks {
		if !pb.Enabled {
			continue
		}
		stepMap := make(map[string]store.KanbanPlaybookStep, len(pb.Steps))
		for _, st := range pb.Steps {
			stepMap[st.ID] = st
		}
		for _, stat := range pb.ApprovalHistory {
			if stat.ApprovedCount < minApprovals {
				continue
			}
			cond := strings.TrimSpace(stat.ConditionCEL)
			if cond == "" {
				continue
			}
			step, ok := stepMap[stat.StepID]
			if !ok {
				continue
			}
			if strings.EqualFold(step.GateMode, "auto") {
				continue
			}
			alreadyPromoted := false
			for _, pat := range step.AutoApprovePatterns {
				if strings.EqualFold(strings.TrimSpace(pat), cond) {
					alreadyPromoted = true
					break
				}
			}
			if alreadyPromoted {
				continue
			}
			out = append(out, PlaybookPromotionSuggestion{
				PlaybookID:    pb.ID,
				PlaybookName:  pb.Name,
				StepID:        step.ID,
				StepName:      step.Name,
				ConditionCEL:  cond,
				ApprovedCount: stat.ApprovedCount,
				Summary:       fmt.Sprintf("「%s / %s」で同条件を %d 回承認済み。自動通過ルールに昇格できます", pb.Name, step.Name, stat.ApprovedCount),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ApprovedCount != out[j].ApprovedCount {
			return out[i].ApprovedCount > out[j].ApprovedCount
		}
		return out[i].PlaybookID < out[j].PlaybookID
	})
	return out
}

// SanitizePlaybooks validates and normalizes a list of KanbanPlaybook definitions.
func SanitizePlaybooks(items []store.KanbanPlaybook) ([]store.KanbanPlaybook, error) {
	if len(items) == 0 {
		return []store.KanbanPlaybook{}, nil
	}
	if len(items) > MaxPlaybooksPerWorkspace {
		return nil, fmt.Errorf("maximum %d playbooks permitted per workspace", MaxPlaybooksPerWorkspace)
	}
	seenIDs := make(map[string]bool, len(items))
	out := make([]store.KanbanPlaybook, 0, len(items))
	for idx, raw := range items {
		id := strings.TrimSpace(raw.ID)
		if id == "" {
			id = fmt.Sprintf("pb-%d", idx+1)
		}
		if !reSafePlaybookID.MatchString(id) {
			return nil, fmt.Errorf("invalid playbook id %q", raw.ID)
		}
		lowerID := strings.ToLower(id)
		if seenIDs[lowerID] {
			return nil, fmt.Errorf("duplicate playbook id %q", id)
		}
		seenIDs[lowerID] = true

		name := strings.TrimSpace(raw.Name)
		if name == "" {
			return nil, fmt.Errorf("playbook %q name is required", id)
		}
		if len(name) > 120 {
			name = name[:120]
		}
		matchCEL := strings.TrimSpace(raw.MatchCEL)
		if matchCEL != "" {
			if err := ValidateCEL(matchCEL); err != nil {
				return nil, fmt.Errorf("invalid match_cel in playbook %q: %w", name, err)
			}
		}
		if len(raw.Steps) > MaxStepsPerPlaybook {
			return nil, fmt.Errorf("playbook %q exceeds maximum %d steps", name, MaxStepsPerPlaybook)
		}
		stepSeen := make(map[string]bool, len(raw.Steps))
		cleanSteps := make([]store.KanbanPlaybookStep, 0, len(raw.Steps))
		for sIdx, st := range raw.Steps {
			sid := strings.TrimSpace(st.ID)
			if sid == "" {
				sid = fmt.Sprintf("step-%d", sIdx+1)
			}
			if !reSafePlaybookID.MatchString(sid) {
				return nil, fmt.Errorf("invalid step id %q in playbook %q", st.ID, name)
			}
			lowerSID := strings.ToLower(sid)
			if stepSeen[lowerSID] {
				return nil, fmt.Errorf("duplicate step id %q in playbook %q", sid, name)
			}
			stepSeen[lowerSID] = true

			sName := strings.TrimSpace(st.Name)
			if sName == "" {
				return nil, fmt.Errorf("step %q name is required in playbook %q", sid, name)
			}
			if len(sName) > 120 {
				sName = sName[:120]
			}
			gateMode := strings.ToLower(strings.TrimSpace(st.GateMode))
			switch gateMode {
			case "", "auto":
				gateMode = "auto"
			case "gate_if", "human":
				// valid
			default:
				return nil, fmt.Errorf("invalid gate_mode %q in step %q", st.GateMode, sName)
			}
			gateCEL := strings.TrimSpace(st.GateCEL)
			if gateCEL != "" {
				if err := ValidateCEL(gateCEL); err != nil {
					return nil, fmt.Errorf("invalid gate_cel in step %q: %w", sName, err)
				}
			}
			checks := make([]string, 0, len(st.RequiredChecks))
			checkSeen := map[string]bool{}
			for _, ch := range st.RequiredChecks {
				c := strings.TrimSpace(ch)
				if c == "" || checkSeen[c] {
					continue
				}
				if len(c) > 200 {
					c = c[:200]
				}
				checkSeen[c] = true
				checks = append(checks, c)
				if len(checks) >= MaxChecksPerStep {
					break
				}
			}
			patterns := make([]string, 0, len(st.AutoApprovePatterns))
			patSeen := map[string]bool{}
			for _, p := range st.AutoApprovePatterns {
				pt := strings.TrimSpace(p)
				if pt == "" || patSeen[strings.ToLower(pt)] {
					continue
				}
				if err := ValidateCEL(pt); err != nil {
					return nil, fmt.Errorf("invalid auto_approve_pattern %q in step %q: %w", pt, sName, err)
				}
				patSeen[strings.ToLower(pt)] = true
				patterns = append(patterns, pt)
				if len(patterns) >= MaxAutoPatternsPerStep {
					break
				}
			}
			cleanSteps = append(cleanSteps, store.KanbanPlaybookStep{
				ID:                  sid,
				Name:                sName,
				Description:         strings.TrimSpace(st.Description),
				Phase:               strings.TrimSpace(st.Phase),
				Prompt:              strings.TrimSpace(st.Prompt),
				RequiredChecks:      checks,
				GateMode:            gateMode,
				GateCEL:             gateCEL,
				AutoApprovePatterns: patterns,
				TargetStatus:        strings.TrimSpace(st.TargetStatus),
			})
		}

		cleanHistory := make([]store.KanbanPlaybookApprovalStat, 0, len(raw.ApprovalHistory))
		for _, h := range raw.ApprovalHistory {
			cond := strings.TrimSpace(h.ConditionCEL)
			sid := strings.TrimSpace(h.StepID)
			if cond == "" || sid == "" || h.ApprovedCount <= 0 {
				continue
			}
			cleanHistory = append(cleanHistory, store.KanbanPlaybookApprovalStat{
				StepID:         sid,
				ConditionCEL:   cond,
				ApprovedCount:  h.ApprovedCount,
				LastApprovedAt: strings.TrimSpace(h.LastApprovedAt),
			})
		}

		out = append(out, store.KanbanPlaybook{
			ID:              id,
			Name:            name,
			Description:     strings.TrimSpace(raw.Description),
			TemplateID:      strings.TrimSpace(raw.TemplateID),
			MatchCEL:        matchCEL,
			Enabled:         raw.Enabled,
			IsDefault:       raw.IsDefault,
			Steps:           cleanSteps,
			ApprovalCount:   raw.ApprovalCount,
			AutoPassCount:   raw.AutoPassCount,
			ApprovalHistory: cleanHistory,
		})
	}
	return out, nil
}
