package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/kanban"
	"github.com/elda27/vibe-planet/internal/store"
	"github.com/google/uuid"
)

const (
	maxAllowedModelsPerWorkspace = 30
	maxWorkspaceActionBlockBytes = 64 * 1024
	maxWorkspaceActionsPerTurn   = 15
)

var (
	validWorkspaceAllowedProviders = map[string]bool{
		"agy":      true,
		"claude":   true,
		"codex":    true,
		"copilot":  true,
		"opencode": true,
		"gemini":   true,
		"shell":    true,
	}

	reSafeWorkspaceModelID  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/@\[\]-]{0,127}$`)
	reWorkspaceActionsFence = regexp.MustCompile("(?s)```\\s*(?:vp-workspace-actions|vp-actions)\\s*\\r?\\n(.*?)\\r?\\n```")
)

type workspaceChatLaunchInput struct {
	AgentID           string
	WorkDir           string
	Provider          string
	Model             string
	ReasoningEffort   string
	PermissionMode    string
	DisplayPrompt     string
	EffectivePrompt   string
	Attachments       []hub.SessionAttachment
	NewSession        bool
	ExistingSessionID string
}

type workspaceChatLauncherFn func(ctx context.Context, userID string, kw store.KanbanWorkspace, in workspaceChatLaunchInput) (store.AgentSession, error)

// WorkspaceAction represents a structured autonomous action emitted by the Workspace AI.
type WorkspaceAction struct {
	Type        string                    `json:"type"`
	Schedule    *store.KanbanScheduleTask `json:"schedule,omitempty"`
	ScheduleID  string                    `json:"schedule_id,omitempty"`
	Enabled     *bool                     `json:"enabled,omitempty"`
	ColumnID    string                    `json:"column_id,omitempty"`
	ColumnLabel string                    `json:"column_label,omitempty"`
	Hook        *store.KanbanColumnHook   `json:"hook,omitempty"`
	HookID      string                    `json:"hook_id,omitempty"`
	Name        string                    `json:"name,omitempty"`
	Description *string                   `json:"description,omitempty"`
	Task        *WorkspaceActionTask      `json:"task,omitempty"`
	TaskID      string                    `json:"task_id,omitempty"`
	Run         *WorkspaceActionRun       `json:"run,omitempty"`
}

type WorkspaceActionTask struct {
	ProjectID          string                   `json:"project_id,omitempty"`
	Title              string                   `json:"title,omitempty"`
	Description        string                   `json:"description,omitempty"`
	Status             string                   `json:"status,omitempty"`
	Priority           string                   `json:"priority,omitempty"`
	Labels             []string                 `json:"labels,omitempty"`
	AddLabels          []string                 `json:"add_labels,omitempty"`
	RemoveLabels       []string                 `json:"remove_labels,omitempty"`
	AutomationNote     string                   `json:"automation_note,omitempty"`
	ParentTaskID       string                   `json:"parent_task_id,omitempty"`
	CompletionCriteria []string                 `json:"completion_criteria,omitempty"`
	DecisionBrief      *store.TaskDecisionBrief `json:"decision_brief,omitempty"`
}

func sanitizeCompletionCriteria(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(items))
	out := make([]string, 0, len(items))
	for _, raw := range items {
		s := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
		if s == "" {
			continue
		}
		runes := []rune(s)
		if len(runes) > 240 {
			s = string(runes[:240]) + "…"
		}
		k := strings.ToLower(s)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, s)
		if len(out) >= 20 {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func mergeTaskDecisionBrief(existing store.TaskDecisionBrief, incoming *store.TaskDecisionBrief, criteria []string) store.TaskDecisionBrief {
	out := existing
	if incoming != nil {
		if v := strings.TrimSpace(incoming.Summary); v != "" {
			out.Summary = v
		}
		if len(incoming.CompletionCriteria) > 0 {
			out.CompletionCriteria = sanitizeCompletionCriteria(incoming.CompletionCriteria)
		}
		if v := strings.TrimSpace(incoming.SideEffects); v != "" {
			out.SideEffects = v
		}
		if v := strings.TrimSpace(incoming.BackupPlan); v != "" {
			out.BackupPlan = v
		}
		if v := strings.TrimSpace(incoming.ProposedAction); v != "" {
			out.ProposedAction = v
		}
		if v := strings.TrimSpace(incoming.StopReason); v != "" {
			out.StopReason = v
		}
		if v := strings.TrimSpace(incoming.DetectedEnv); v != "" {
			out.DetectedEnv = v
		}
		if v := strings.TrimSpace(incoming.EnvEvidence); v != "" {
			out.EnvEvidence = v
		}
		if len(incoming.ChecksCompleted) > 0 {
			out.ChecksCompleted = sanitizeCompletionCriteria(incoming.ChecksCompleted)
		}
		if len(incoming.Questions) > 0 {
			out.Questions = incoming.Questions
		}
	}
	if len(criteria) > 0 {
		out.CompletionCriteria = sanitizeCompletionCriteria(criteria)
	}
	return out
}

func ensureFollowUpRouteLabel(labels []string) []string {
	cleaned := cleanStringList(labels, 32)
	for _, l := range cleaned {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(l)), "route:") {
			return cleaned
		}
	}
	return mergeUniqueLabels(cleaned, []string{"route:followup"}, 32)
}

type WorkspaceActionRun struct {
	ProjectID      string `json:"project_id,omitempty"`
	Provider       string `json:"provider,omitempty"`
	Model          string `json:"model,omitempty"`
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
	Title          string `json:"title,omitempty"`
	Prompt         string `json:"prompt"`
	CreateWorktree bool   `json:"create_worktree,omitempty"`
	TrackAsTask    bool   `json:"track_as_task,omitempty"`
}

type WorkspaceActionResult struct {
	Type    string `json:"type"`
	Status  string `json:"status"` // "applied" | "rejected" | "error"
	Summary string `json:"summary"`
	Detail  string `json:"detail,omitempty"`
}

func normalizeWorkspaceProviderName(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "antigravity":
		return "agy"
	case "claude-code":
		return "claude"
	case "github-copilot":
		return "copilot"
	default:
		return s
	}
}

func sanitizeWorkspaceAllowedModels(items []store.KanbanWorkspaceModelChoice) ([]store.KanbanWorkspaceModelChoice, error) {
	if len(items) == 0 {
		return []store.KanbanWorkspaceModelChoice{}, nil
	}
	if len(items) > maxAllowedModelsPerWorkspace {
		return nil, fmt.Errorf("maximum %d allowed_models entries permitted per workspace", maxAllowedModelsPerWorkspace)
	}
	seen := make(map[string]bool, len(items))
	out := make([]store.KanbanWorkspaceModelChoice, 0, len(items))
	for _, raw := range items {
		prov := normalizeWorkspaceProviderName(raw.Provider)
		if !validWorkspaceAllowedProviders[prov] {
			return nil, fmt.Errorf("unsupported provider %q in allowed_models", raw.Provider)
		}
		model := strings.TrimSpace(raw.Model)
		if prov == "shell" {
			model = ""
		} else if model != "" && !reSafeWorkspaceModelID.MatchString(model) {
			return nil, fmt.Errorf("invalid model id %q in allowed_models", raw.Model)
		}
		effort := ""
		if prov != "shell" {
			effort = hub.NormalizeEffortValue(raw.ReasoningEffort)
		}
		key := prov + "|" + strings.ToLower(model) + "|" + strings.ToLower(effort)
		if seen[key] {
			continue
		}
		seen[key] = true
		label := strings.TrimSpace(raw.Label)
		if len(label) > 120 {
			label = label[:120]
		}
		out = append(out, store.KanbanWorkspaceModelChoice{
			Provider:        prov,
			Model:           model,
			ReasoningEffort: effort,
			Label:           label,
		})
	}
	return out, nil
}

// resolveAllowedWorkspaceModel validates a requested (provider, model, effort) against the user's
// approved harness/model pool for the workspace. When allowed is empty, any valid provider is accepted.
func resolveAllowedWorkspaceModel(
	allowed []store.KanbanWorkspaceModelChoice,
	reqProvider, reqModel, reqEffort string,
) (string, string, string, error) {
	prov := normalizeWorkspaceProviderName(reqProvider)
	model := strings.TrimSpace(reqModel)
	effort := hub.NormalizeEffortValue(reqEffort)

	if len(allowed) == 0 {
		if prov != "" && !validWorkspaceAllowedProviders[prov] {
			return "", "", "", fmt.Errorf("unsupported provider %q", reqProvider)
		}
		if prov == "shell" {
			return "shell", "", "", nil
		}
		if model != "" && !reSafeWorkspaceModelID.MatchString(model) {
			return "", "", "", fmt.Errorf("invalid model id %q", reqModel)
		}
		return prov, model, effort, nil
	}

	if prov == "" && model == "" {
		first := allowed[0]
		eff := effort
		if eff == "" {
			eff = first.ReasoningEffort
		}
		return first.Provider, first.Model, eff, nil
	}

	// Exact (provider, model) match first
	for _, a := range allowed {
		if prov != "" && a.Provider != prov {
			continue
		}
		if model != "" {
			if a.Model == "" || strings.EqualFold(a.Model, model) {
				eff := effort
				if eff == "" {
					eff = a.ReasoningEffort
				}
				return a.Provider, model, eff, nil
			}
		} else {
			// Provider specified, model omitted -> pick the first approved model for that provider
			eff := effort
			if eff == "" {
				eff = a.ReasoningEffort
			}
			return a.Provider, a.Model, eff, nil
		}
	}

	return "", "", "", fmt.Errorf("provider/model (%s/%s) is not permitted by this workspace's allowed_models", prov, model)
}

func ExtractWorkspaceActions(text string) ([]WorkspaceAction, error) {
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	matches := reWorkspaceActionsFence.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return nil, nil
	}
	out := make([]WorkspaceAction, 0)
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		raw := strings.TrimSpace(m[1])
		if raw == "" || len(raw) > maxWorkspaceActionBlockBytes {
			continue
		}
		var wrapper struct {
			Actions []WorkspaceAction `json:"actions"`
		}
		if err := json.Unmarshal([]byte(raw), &wrapper); err == nil && len(wrapper.Actions) > 0 {
			for _, a := range wrapper.Actions {
				if len(out) >= maxWorkspaceActionsPerTurn {
					return out, nil
				}
				out = append(out, a)
			}
			continue
		}
		var arr []WorkspaceAction
		if err := json.Unmarshal([]byte(raw), &arr); err == nil && len(arr) > 0 {
			for _, a := range arr {
				if len(out) >= maxWorkspaceActionsPerTurn {
					return out, nil
				}
				out = append(out, a)
			}
		}
	}
	return out, nil
}

func buildWorkspaceChatPrompt(
	kw store.KanbanWorkspace,
	matchedProjects []store.Project,
	agents []store.Agent,
	openTasks []store.Task,
	userPrompt string,
) string {
	agentNames := make(map[string]string, len(agents))
	for _, ag := range agents {
		agentNames[ag.ID] = ag.Name
	}

	var b strings.Builder
	b.WriteString("[Vibe Planet Workspace Autopilot Context]\n")
	fmt.Fprintf(&b, "Workspace: %s (id: %s)\n", kw.Name, kw.ID)
	if strings.TrimSpace(kw.Description) != "" {
		fmt.Fprintf(&b, "方針・目的: %s\n", strings.TrimSpace(kw.Description))
	}

	b.WriteString("\n対象プロジェクト:\n")
	if len(matchedProjects) == 0 {
		b.WriteString("- (未指定)\n")
	} else {
		for _, p := range matchedProjects {
			if agID := strings.TrimSpace(p.AgentID); agID != "" {
				agName := strings.TrimSpace(agentNames[agID])
				if agName != "" {
					fmt.Fprintf(&b, "- %s (project_id: %s, machine: %s [agent_id: %s], path: %s)\n", p.Name, p.ID, agName, agID, p.RepoPath)
				} else {
					fmt.Fprintf(&b, "- %s (project_id: %s, agent_id: %s, path: %s)\n", p.Name, p.ID, agID, p.RepoPath)
				}
			} else {
				fmt.Fprintf(&b, "- %s (project_id: %s, machine: auto, path: %s)\n", p.Name, p.ID, p.RepoPath)
			}
		}
	}

	b.WriteString("\n人が許可したハーネス & モデル（自動化では必ずこの中から用途に最適なものを選んでください）:\n")
	if len(kw.AllowedModels) == 0 {
		b.WriteString("- (制限なし: プロジェクト既定または利用可能なハーネスを使用)\n")
	} else {
		for _, m := range kw.AllowedModels {
			line := fmt.Sprintf("- provider=%q", m.Provider)
			if m.Model != "" {
				line += fmt.Sprintf(", model=%q", m.Model)
			} else {
				line += ", model=(default)"
			}
			if m.ReasoningEffort != "" {
				line += fmt.Sprintf(", reasoning_effort=%q", m.ReasoningEffort)
			}
			if m.Label != "" {
				line += fmt.Sprintf(" (%s)", m.Label)
			}
			b.WriteString(line + "\n")
		}
	}

	b.WriteString("\n現在設定済みの定期スケジュール:\n")
	if len(kw.Schedules) == 0 {
		b.WriteString("- なし\n")
	} else {
		for _, sc := range kw.Schedules {
			state := "OFF"
			if sc.Enabled {
				state = "ON"
			}
			fmt.Fprintf(&b, "- [%s] id=%s name=%q cron=%q tz=%s mode=%s harness=%s/%s\n",
				state, sc.ID, sc.Name, sc.CronExpr, sc.Timezone, sc.ExecutionMode, sc.Provider, sc.Model)
		}
	}

	if len(kw.Playbooks) > 0 {
		b.WriteString("\n現在設定済みの Playbook（自動化ワークフローと承認ゲート定義）:\n")
		for _, pb := range kw.Playbooks {
			if !pb.Enabled {
				continue
			}
			fmt.Fprintf(&b, "- Playbook %q (id=%s, match=%q):\n", pb.Name, pb.ID, pb.MatchCEL)
			for i, st := range pb.Steps {
				gateInfo := st.GateMode
				if st.GateMode == "gate_if" && st.GateCEL != "" {
					gateInfo += "(" + st.GateCEL + ")"
				}
				if len(st.AutoApprovePatterns) > 0 {
					gateInfo += " [学習済み自動通過: " + strings.Join(st.AutoApprovePatterns, " | ") + "]"
				}
				fmt.Fprintf(&b, "  %d. %s (id=%s, gate=%s)\n", i+1, st.Name, st.ID, gateInfo)
			}
		}
	}

	hasHooks := false
	for _, col := range kw.Columns {
		for _, h := range col.Hooks {
			if !hasHooks {
				b.WriteString("\n現在設定済みのカンバン連動トリガー:\n")
				hasHooks = true
			}
			state := "OFF"
			if h.Enabled {
				state = "ON"
			}
			fmt.Fprintf(&b, "- [%s] column=%s id=%s name=%q action=%s harness=%s/%s\n",
				state, col.ID, h.ID, h.Name, h.Action, h.Provider, h.Model)
		}
	}

	b.WriteString("\n現在のカンバンタスク（人との対話ボード・未完了、重複起票防止のため必ず内容を確認してください）:\n")
	b.WriteString(formatKanbanTasksForPrompt(openTasks, 50))

	b.WriteString(`
あなたの役割:
- あなたは Workspace の自律オーケストレーターです。人が細かい設定をしなくても、やりたいことをチャットで受け取り、必要な自動化（定期スケジュール・カンバン連動トリガー・即時実行・人への確認タスク起票）を自動で組みます。
- 【スコープ厳守（最重要）】調査・ファイル読み取り・コマンド実行・脆弱性スキャン・報告・タスク起票は、必ず上記の「対象プロジェクト」（およびその path 配下）のみに限定してください。Workspace 外のプロジェクト、親ディレクトリ（..）、隣接する別リポジトリや他ディレクトリのファイルを絶対に読み取り・スキャン・報告・起票してはなりません。
- MCP list_projects / list_tasks を使用する場合は必ず kanban_workspace_id: "` + kw.ID + `" を指定し、Workspace 内のリソースのみを参照してください。対象プロジェクトが未指定・存在しない場合は他プロジェクトを代わりに調査せず、対象プロジェクトが未設定・未存在である旨のみを報告してください。
- カンバンは AI と人の対話用ボードです。人の承認・判断・確認が必要なときは status="in_review"、異常・失敗時は "needs_attention" に起票・更新してください。
- 【完了条件の先設定と残件の切り出し（最重要）】
  1. 新規タスクを起票 (create_task) するとき、または完了条件が未設定の既存タスクに着手するときは、最初に「何を満たせば完了 (done) とするか」を検証可能な 1〜5 項目に言語化し、completion_criteria に設定してください。
  2. 設定した完了条件をすべて満たし人の追加承認が不要であれば、スコープ外や後続の残件があることを理由に in_review / in_progress のまま放置せず、必ず update_task (task_id 指定) で status="done" に更新し、automation_note（および decision_brief.checks_completed）に完了根拠を記録してください（outcome:* ラベルが有効な場合は outcome:fixed 等の付与も可）。
  3. 完了条件に含まれない残件・追加改善・別フェーズ作業が見つかった場合は、元タスクを抱え込まず create_task（parent_task_id に元タスク ID、labels: ["route:followup"]、その残件固有の completion_criteria を設定）で別タスクとして起票し、元タスク自体は status="done" でクローズしてください。
- タスクを新規起票 (create_task) する前に、必ず上記の「現在のカンバンタスク」のタイトル・説明・完了条件・ラベル・メモを確認して重複を判断してください。同じ課題や同趣旨の未完了タスクが既にある場合は新規起票せず、追加情報や状態変更（完了時の status="done" を含む）があるときだけ update_task (task_id 指定) で更新し、変化がなければ起票も更新もしないでください。
- 自動化の設定変更・追加・削除・即時実行・カンバン操作を行うときは、通常の日本語/ユーザー言語での簡潔な返答に加えて、返答末尾に以下の fenced JSON ブロックを出力してください（サーバーが自動で解釈して即反映します）。
- provider / model は必ず上記の「人が許可したハーネス & モデル」の中から選んでください。
- 特定プロジェクト向けのスケジュールでは project_id を指定し、agent_id は省略するかそのプロジェクトの担当マシン (agent_id) と一致させてください（別マシンの agent_id は指定不可です）。

` + "```vp-workspace-actions" + `
{
  "actions": [
    {
      "type": "upsert_schedule",
      "schedule": {
        "id": "kebab-id",
        "name": "わかりやすい自動化名",
        "description": "何をするか簡潔に",
        "cron_expr": "0 9 * * *",
        "timezone": "Asia/Tokyo",
        "execution_mode": "per_project",
        "provider": "<許可済みprovider>",
        "model": "<許可済みmodel>",
        "enabled": true,
        "prompt": "実行時にAIへ渡す具体的な手順"
      }
    },
    {"type": "toggle_schedule", "schedule_id": "...", "enabled": false},
    {"type": "delete_schedule", "schedule_id": "..."},
    {"type": "run_schedule", "schedule_id": "..."},
    {
      "type": "upsert_trigger",
      "column_id": "in_review",
      "hook": {
        "id": "trigger-id",
        "name": "トリガー名",
        "action": "launch_review",
        "provider": "<許可済みprovider>",
        "model": "<許可済みmodel>",
        "enabled": true,
        "prompt": "実行プロンプト"
      }
    },
    {"type": "delete_trigger", "column_id": "in_review", "hook_id": "..."},
    {"type": "update_workspace", "description": "Workspaceの方針・メモ"},
    {"type": "create_task", "task": {"project_id": "<project_id>", "title": "...", "description": "...", "status": "in_review", "priority": "high", "labels": ["..."], "parent_task_id": "<残件切り出し時は元task_id>", "completion_criteria": ["検証可能な完了条件1", "検証可能な完了条件2"], "automation_note": "..."}},
    {"type": "update_task", "task_id": "<task_id>", "task": {"status": "done", "completion_criteria": ["完了条件1"], "decision_brief": {"checks_completed": ["完了条件1"]}, "automation_note": "完了条件を達成した根拠（残件は route:followup の別タスクへ起票済）"}},
    {"type": "run_agent_task", "run": {"project_id": "<project_id>", "provider": "<許可済みprovider>", "model": "<許可済みmodel>", "title": "...", "prompt": "...", "track_as_task": true}}
  ]
}
` + "```" + `
（設定変更やタスク操作が不要な通常の質問・相談では vp-workspace-actions ブロックを出さなくて構いません。）

ユーザーからの指示:
`)
	b.WriteString(strings.TrimSpace(userPrompt))
	return b.String()
}

func defaultColumnsForAutopilot() []store.KanbanColumnConfig {
	return []store.KanbanColumnConfig{
		{ID: "needs_attention", Label: "異常・未処理", CEL: `status == "needs_attention" || needs_attention`, Color: "rose"},
		{ID: "todo", Label: "待機中", CEL: `status in ["backlog", "todo"] && !needs_attention && agent_status != "waiting_permission"`, Color: "sky"},
		{ID: "in_progress", Label: "作業中", CEL: `status == "in_progress" && !needs_attention && agent_status != "waiting_permission"`, Color: "indigo"},
		{ID: "in_review", Label: "確認・レビュー待ち", CEL: `(status == "in_review" || agent_status == "waiting_permission") && !needs_attention`, Color: "amber"},
		{ID: "done", Label: "完了", CEL: `status == "done"`, Color: "emerald"},
	}
}

// collectLatestTurnAssistantText reconstructs the assistant response text for the most recent turn
// (after the last user_prompt event). Streaming delta chunks (delta: true) are concatenated directly
// without inserting artificial newlines so fenced JSON blocks split across tokens remain valid JSON.
func collectLatestTurnAssistantText(events []store.SessionEvent) string {
	lastUserIdx := -1
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Kind == "user_prompt" {
			lastUserIdx = i
			break
		}
	}
	var turnText strings.Builder
	for i := lastUserIdx + 1; i < len(events); i++ {
		if events[i].Kind != "assistant_message" {
			continue
		}
		var payload struct {
			Text  string `json:"text"`
			Delta bool   `json:"delta"`
		}
		if err := json.Unmarshal(events[i].Payload, &payload); err == nil && payload.Text != "" {
			if turnText.Len() > 0 && !payload.Delta {
				turnText.WriteByte('\n')
			}
			turnText.WriteString(payload.Text)
		}
	}
	return turnText.String()
}

func (s *Server) processWorkspaceSessionActions(userID string, sess store.AgentSession) {
	wsID := strings.TrimSpace(sess.KanbanWorkspaceID)
	taskID := strings.TrimSpace(sess.TaskID)
	if s.store == nil || s.resources == nil || (wsID == "" && taskID == "") {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Paginate session events so multi-turn sessions with many streaming delta chunks
	// never truncate the latest turn's assistant_message or vp-workspace-actions block.
	const pageSize = 200
	const maxEvents = 4000
	var events []store.SessionEvent
	var afterID int64
	for len(events) < maxEvents {
		batch, err := s.store.ListSessionEvents(ctx, userID, sess.ID, afterID, pageSize)
		if err != nil {
			slog.Warn("workspace autopilot: failed to list session events", "session_id", sess.ID, "err", err)
			return
		}
		if len(batch) == 0 {
			break
		}
		events = append(events, batch...)
		afterID = batch[len(batch)-1].ID
		if len(batch) < pageSize {
			break
		}
	}
	if len(events) == 0 {
		return
	}

	turnText := collectLatestTurnAssistantText(events)
	actions, err := ExtractWorkspaceActions(turnText)
	if err != nil {
		slog.Warn("workspace autopilot: failed to extract workspace actions", "session_id", sess.ID, "err", err)
		return
	}
	if len(actions) == 0 {
		if reWorkspaceActionsFence.MatchString(turnText) {
			slog.Warn("workspace autopilot: vp-workspace-actions fence found but no valid actions parsed", "session_id", sess.ID, "workspace_id", wsID, "task_id", taskID)
		}
		return
	}

	var results []WorkspaceActionResult
	if wsID != "" {
		results = s.executeWorkspaceActionsForSession(ctx, userID, wsID, sess.SessionRole, sess.ID, taskID, actions)
	} else {
		results = s.executeTaskSessionActions(ctx, userID, sess, actions)
	}
	if len(results) == 0 {
		return
	}
	evPayload := map[string]any{
		"results": results,
	}
	if wsID != "" {
		evPayload["workspace_id"] = wsID
	}
	if taskID != "" {
		evPayload["task_id"] = taskID
	}
	ev, aerr := s.store.AppendSessionEvent(ctx, userID, sess.ID, "workspace_actions", evPayload)
	if aerr == nil && s.hub != nil {
		s.hub.Events().Publish(userID, "session.event", ev)
	}
}

// executeTaskSessionActions safely applies vp-workspace-actions emitted by a task-bound session
// (e.g. Kanban task chat, task attempt, or column hook). To enforce least privilege and tenant
// isolation, only update_task targeting the session's own bound TaskID and create_task for
// follow-up tasks strictly scoped to the bound task's project and parent_task_id are permitted.
func (s *Server) executeTaskSessionActions(
	ctx context.Context,
	userID string,
	sess store.AgentSession,
	actions []WorkspaceAction,
) []WorkspaceActionResult {
	boundTaskID := strings.TrimSpace(sess.TaskID)
	if s.resources == nil || boundTaskID == "" || len(actions) == 0 {
		return nil
	}

	boundTask, berr := s.resources.GetTask(ctx, userID, boundTaskID)
	if berr != nil {
		results := make([]WorkspaceActionResult, 0, len(actions))
		for _, act := range actions {
			results = append(results, WorkspaceActionResult{
				Type:    strings.ToLower(strings.TrimSpace(act.Type)),
				Status:  "rejected",
				Summary: "対象タスクが見つかりません",
			})
		}
		return results
	}

	var openProjectTasksByKey map[string]store.Task
	ensureProjectOpenTasks := func() {
		if openProjectTasksByKey != nil {
			return
		}
		openProjectTasksByKey = make(map[string]store.Task)
		if tasks, terr := s.resources.ListTasks(ctx, userID, boundTask.ProjectID, ""); terr == nil {
			for _, tk := range tasks {
				if isKanbanTaskClosedStatus(tk.Status) {
					continue
				}
				key := normalizeKanbanTaskTitleKey(tk.Title)
				if _, exists := openProjectTasksByKey[key]; !exists {
					openProjectTasksByKey[key] = tk
				}
			}
		}
	}

	results := make([]WorkspaceActionResult, 0, len(actions))
	for _, act := range actions {
		actType := strings.ToLower(strings.TrimSpace(act.Type))
		switch actType {
		case "update_task":
			if act.Task == nil {
				results = append(results, WorkspaceActionResult{
					Type:    actType,
					Status:  "error",
					Summary: "タスク更新内容が空です",
				})
				continue
			}
			targetID := strings.TrimSpace(act.TaskID)
			if targetID == "" {
				targetID = boundTaskID
			}
			if targetID != boundTaskID {
				results = append(results, WorkspaceActionResult{
					Type:    actType,
					Status:  "rejected",
					Summary: "別タスクへの更新を拒否しました",
					Detail:  "task_id does not match the session's bound task",
				})
				continue
			}

			existing, gerr := s.resources.GetTask(ctx, userID, boundTaskID)
			if gerr != nil {
				results = append(results, WorkspaceActionResult{
					Type:    actType,
					Status:  "rejected",
					Summary: "対象タスクが見つかりません",
				})
				continue
			}

			next := existing
			if t := strings.TrimSpace(act.Task.Title); t != "" {
				next.Title = t
			}
			if d := strings.TrimSpace(act.Task.Description); d != "" {
				next.Description = d
			}
			if st := strings.TrimSpace(act.Task.Status); st != "" && store.IsValidTaskStatus(st) {
				next.Status = st
			}
			if pr := strings.TrimSpace(act.Task.Priority); store.ValidTaskPriorities[pr] {
				next.Priority = pr
			}
			if act.Task.AutomationNote != "" {
				next.AutomationNote = store.SanitizeAutomationNote(act.Task.AutomationNote)
			}
			if act.Task.DecisionBrief != nil || len(act.Task.CompletionCriteria) > 0 {
				next.DecisionBrief = mergeTaskDecisionBrief(next.DecisionBrief, act.Task.DecisionBrief, act.Task.CompletionCriteria)
			}
			if len(act.Task.Labels) > 0 {
				next.Labels = cleanStringList(act.Task.Labels, 32)
			}
			if len(act.Task.AddLabels) > 0 || len(act.Task.RemoveLabels) > 0 {
				removeSet := make(map[string]bool, len(act.Task.RemoveLabels))
				for _, rl := range act.Task.RemoveLabels {
					removeSet[strings.ToLower(strings.TrimSpace(rl))] = true
				}
				seen := make(map[string]bool)
				merged := make([]string, 0, len(next.Labels)+len(act.Task.AddLabels))
				for _, l := range next.Labels {
					k := strings.ToLower(strings.TrimSpace(l))
					if k == "" || removeSet[k] || seen[k] {
						continue
					}
					seen[k] = true
					merged = append(merged, strings.TrimSpace(l))
				}
				for _, al := range act.Task.AddLabels {
					k := strings.ToLower(strings.TrimSpace(al))
					if k == "" || removeSet[k] || seen[k] {
						continue
					}
					seen[k] = true
					merged = append(merged, strings.TrimSpace(al))
				}
				next.Labels = merged
			}

			updatedTask, uerr := s.resources.UpdateTask(ctx, userID, next)
			if uerr != nil {
				results = append(results, WorkspaceActionResult{
					Type:    actType,
					Status:  "error",
					Summary: "タスク更新に失敗しました",
					Detail:  uerr.Error(),
				})
				continue
			}
			boundTask = updatedTask
			if s.hub != nil {
				s.hub.Events().Publish(userID, "task.updated", updatedTask)
			}
			s.triggerKanbanColumnHooks(userID, &existing, updatedTask, hookDispatchOptions{Source: "task_session"})
			results = append(results, WorkspaceActionResult{
				Type:    actType,
				Status:  "applied",
				Summary: fmt.Sprintf("タスク「%s」を更新 (%s)", updatedTask.Title, updatedTask.Status),
			})

		case "create_task":
			if act.Task == nil || strings.TrimSpace(act.Task.Title) == "" {
				results = append(results, WorkspaceActionResult{
					Type:    actType,
					Status:  "error",
					Summary: "別タスクのタイトルが空です",
				})
				continue
			}
			reqProjID := strings.TrimSpace(act.Task.ProjectID)
			if reqProjID != "" && reqProjID != boundTask.ProjectID {
				results = append(results, WorkspaceActionResult{
					Type:    actType,
					Status:  "rejected",
					Summary: "別プロジェクトへのタスク起票を拒否しました",
					Detail:  "task-bound sessions may only create follow-up tasks in the bound task's project",
				})
				continue
			}
			reqParentID := strings.TrimSpace(act.Task.ParentTaskID)
			if reqParentID != "" && reqParentID != boundTaskID {
				results = append(results, WorkspaceActionResult{
					Type:    actType,
					Status:  "rejected",
					Summary: "別タスクを親とした起票を拒否しました",
					Detail:  "follow-up task parent_task_id must match the session's bound task",
				})
				continue
			}

			st := strings.TrimSpace(act.Task.Status)
			if st == "" || !store.IsValidTaskStatus(st) {
				st = "todo"
			}
			prio := strings.TrimSpace(act.Task.Priority)
			if !store.ValidTaskPriorities[prio] {
				prio = "medium"
			}
			titleTrimmed := strings.TrimSpace(act.Task.Title)
			labels := ensureFollowUpRouteLabel(act.Task.Labels)
			note := store.SanitizeAutomationNote(act.Task.AutomationNote)
			brief := mergeTaskDecisionBrief(store.TaskDecisionBrief{}, act.Task.DecisionBrief, act.Task.CompletionCriteria)

			ensureProjectOpenTasks()
			dedupeKey := normalizeKanbanTaskTitleKey(titleTrimmed)
			if existing, dup := openProjectTasksByKey[dedupeKey]; dup {
				next := existing
				changed := false
				if desc := strings.TrimSpace(act.Task.Description); desc != "" && strings.TrimSpace(next.Description) == "" {
					next.Description = desc
					changed = true
				}
				if note != "" && note != strings.TrimSpace(next.AutomationNote) {
					next.AutomationNote = note
					changed = true
				}
				if act.Task.DecisionBrief != nil || len(act.Task.CompletionCriteria) > 0 {
					mergedBrief := mergeTaskDecisionBrief(next.DecisionBrief, act.Task.DecisionBrief, act.Task.CompletionCriteria)
					if len(mergedBrief.CompletionCriteria) != len(next.DecisionBrief.CompletionCriteria) || mergedBrief.Summary != next.DecisionBrief.Summary {
						next.DecisionBrief = mergedBrief
						changed = true
					}
				}
				mergedLabels := mergeUniqueLabels(next.Labels, labels, 32)
				if len(mergedLabels) != len(next.Labels) {
					next.Labels = mergedLabels
					changed = true
				}
				if changed {
					updatedTask, uerr := s.resources.UpdateTask(ctx, userID, next)
					if uerr != nil {
						results = append(results, WorkspaceActionResult{Type: actType, Status: "error", Summary: "重複タスクの更新に失敗しました", Detail: uerr.Error()})
						continue
					}
					openProjectTasksByKey[dedupeKey] = updatedTask
					if s.hub != nil {
						s.hub.Events().Publish(userID, "task.updated", updatedTask)
					}
					results = append(results, WorkspaceActionResult{
						Type:    actType,
						Status:  "applied",
						Summary: fmt.Sprintf("既存残件タスク「%s」と重複するため新規起票せず更新しました (%s)", updatedTask.Title, updatedTask.Status),
					})
				} else {
					results = append(results, WorkspaceActionResult{
						Type:    actType,
						Status:  "applied",
						Summary: fmt.Sprintf("既存残件タスク「%s」と重複するため新規起票をスキップしました", existing.Title),
					})
				}
				continue
			}

			created, cerr := s.resources.CreateTask(ctx, userID, store.Task{
				ProjectID:      boundTask.ProjectID,
				Title:          titleTrimmed,
				Description:    strings.TrimSpace(act.Task.Description),
				Status:         st,
				Priority:       prio,
				Labels:         labels,
				TargetProvider: firstNonEmpty(boundTask.TargetProvider, "claude"),
				AutomationNote: note,
				ParentTaskID:   boundTaskID,
				DecisionBrief:  brief,
			})
			if cerr != nil {
				results = append(results, WorkspaceActionResult{
					Type:    actType,
					Status:  "error",
					Summary: "残件タスク起票に失敗しました",
					Detail:  cerr.Error(),
				})
				continue
			}
			if !isKanbanTaskClosedStatus(created.Status) {
				openProjectTasksByKey[dedupeKey] = created
			}
			if s.hub != nil {
				s.hub.Events().Publish(userID, "task.created", created)
			}
			s.triggerKanbanColumnHooks(userID, nil, created, hookDispatchOptions{Source: "task_session"})
			results = append(results, WorkspaceActionResult{
				Type:    actType,
				Status:  "applied",
				Summary: fmt.Sprintf("残件タスク「%s」を別タスクとして起票 (%s)", created.Title, created.Status),
			})

		default:
			results = append(results, WorkspaceActionResult{
				Type:    actType,
				Status:  "rejected",
				Summary: "タスクセッションからは対象タスクの update_task と同一プロジェクト内の残件 create_task のみ許可されています",
				Detail:  "task-bound sessions may only update their bound task or create scoped follow-up tasks",
			})
		}
	}

	s.recordAudit(ctx, userID, "ai", "task.session.action.apply", "task", boundTaskID, "", map[string]any{
		"session_id":   sess.ID,
		"action_count": len(results),
	})
	return results
}

func (s *Server) executeWorkspaceActions(
	ctx context.Context,
	userID string,
	workspaceID string,
	sessionRole string,
	actions []WorkspaceAction,
) []WorkspaceActionResult {
	return s.executeWorkspaceActionsForSession(ctx, userID, workspaceID, sessionRole, "", "", actions)
}

func (s *Server) executeWorkspaceActionsWithSession(
	ctx context.Context,
	userID string,
	workspaceID string,
	sessionRole string,
	sourceSessionID string,
	actions []WorkspaceAction,
) []WorkspaceActionResult {
	return s.executeWorkspaceActionsForSession(ctx, userID, workspaceID, sessionRole, sourceSessionID, "", actions)
}

func (s *Server) executeWorkspaceActionsForSession(
	ctx context.Context,
	userID string,
	workspaceID string,
	sessionRole string,
	sourceSessionID string,
	boundTaskID string,
	actions []WorkspaceAction,
) []WorkspaceActionResult {
	if s.resources == nil || len(actions) == 0 {
		return nil
	}
	kw, err := s.resources.GetKanbanWorkspace(ctx, userID, workspaceID)
	if err != nil {
		slog.Warn("workspace autopilot: workspace not found", "workspace_id", workspaceID, "err", err)
		return nil
	}
	projects, err := s.resources.ListProjects(ctx, userID)
	if err != nil {
		return nil
	}
	agents, _ := s.resources.ListAgents(ctx, userID)
	matchedProjects := resolveWorkspaceProjects(kw, projects, agents)
	matchedProjectMap := make(map[string]store.Project, len(matchedProjects))
	for _, p := range matchedProjects {
		matchedProjectMap[p.ID] = p
	}
	defaultProjectID := ""
	if len(matchedProjects) > 0 {
		defaultProjectID = matchedProjects[0].ID
	}

	isInteractiveChat := sessionRole == "" || sessionRole == "workspace_chat"
	results := make([]WorkspaceActionResult, 0, len(actions))
	workspaceDirty := false
	schedulesToRun := make([]string, 0)
	runsToLaunch := make([]WorkspaceActionRun, 0)
	var openTasksByKey map[string]store.Task
	ensureOpenTasksIndex := func() {
		if openTasksByKey != nil {
			return
		}
		openTasks := s.listWorkspaceOpenKanbanTasks(ctx, userID, kw, matchedProjects, "")
		openTasksByKey = make(map[string]store.Task, len(openTasks))
		for _, tk := range openTasks {
			key := tk.ProjectID + "\x00" + normalizeKanbanTaskTitleKey(tk.Title)
			if _, exists := openTasksByKey[key]; !exists {
				openTasksByKey[key] = tk
			}
		}
	}

	for _, act := range actions {
		actType := strings.ToLower(strings.TrimSpace(act.Type))
		if !isInteractiveChat && actType != "create_task" && actType != "update_task" {
			results = append(results, WorkspaceActionResult{
				Type:    actType,
				Status:  "rejected",
				Summary: "自律実行からはタスク作成・更新のみ許可されています",
				Detail:  "background runs may only create or update Kanban tasks",
			})
			continue
		}

		switch actType {
		case "upsert_schedule":
			if act.Schedule == nil {
				results = append(results, WorkspaceActionResult{Type: actType, Status: "error", Summary: "スケジュール定義が空です"})
				continue
			}
			sc := *act.Schedule
			prov, mod, eff, perr := resolveAllowedWorkspaceModel(kw.AllowedModels, sc.Provider, sc.Model, sc.ReasoningEffort)
			if perr != nil {
				results = append(results, WorkspaceActionResult{
					Type:    actType,
					Status:  "rejected",
					Summary: fmt.Sprintf("未許可のハーネス/モデルのためスケジュール「%s」を拒否しました", sc.Name),
					Detail:  perr.Error(),
				})
				continue
			}
			sc.Provider = prov
			sc.Model = mod
			sc.ReasoningEffort = eff
			if sc.ID == "" {
				sc.ID = "sched-" + uuid.NewString()[:8]
			}
			if sc.ProjectID != "" {
				if _, ok := matchedProjectMap[sc.ProjectID]; !ok {
					results = append(results, WorkspaceActionResult{
						Type:    actType,
						Status:  "rejected",
						Summary: "Workspace 対象外のプロジェクトが指定されました",
						Detail:  "project_id is outside workspace scope",
					})
					continue
				}
			}
			sanitizedList, serr := s.sanitizeKanbanSchedulesForUser(ctx, userID, []store.KanbanScheduleTask{sc})
			if serr != nil || len(sanitizedList) == 0 {
				results = append(results, WorkspaceActionResult{
					Type:    actType,
					Status:  "error",
					Summary: fmt.Sprintf("スケジュール「%s」の検証に失敗しました", sc.Name),
					Detail:  fmt.Sprint(serr),
				})
				continue
			}
			clean := sanitizedList[0]
			replaced := false
			for i := range kw.Schedules {
				if strings.EqualFold(kw.Schedules[i].ID, clean.ID) {
					kw.Schedules[i] = clean
					replaced = true
					break
				}
			}
			if !replaced {
				if len(kw.Schedules) >= maxSchedulesPerWorkspace {
					results = append(results, WorkspaceActionResult{
						Type:    actType,
						Status:  "error",
						Summary: "スケジュール上限に達しました",
					})
					continue
				}
				kw.Schedules = append(kw.Schedules, clean)
			}
			kw.SchedulesSeeded = true
			workspaceDirty = true
			modelDesc := clean.Provider
			if clean.Model != "" {
				modelDesc += "/" + clean.Model
			}
			results = append(results, WorkspaceActionResult{
				Type:    actType,
				Status:  "applied",
				Summary: fmt.Sprintf("定期実行「%s」を設定 (%s · %s)", clean.Name, clean.CronExpr, modelDesc),
			})

		case "toggle_schedule":
			sid := strings.TrimSpace(act.ScheduleID)
			found := false
			for i := range kw.Schedules {
				if strings.EqualFold(kw.Schedules[i].ID, sid) {
					next := !kw.Schedules[i].Enabled
					if act.Enabled != nil {
						next = *act.Enabled
					}
					kw.Schedules[i].Enabled = next
					workspaceDirty = true
					found = true
					stateLabel := "OFF"
					if next {
						stateLabel = "ON"
					}
					results = append(results, WorkspaceActionResult{
						Type:    actType,
						Status:  "applied",
						Summary: fmt.Sprintf("定期実行「%s」を %s にしました", kw.Schedules[i].Name, stateLabel),
					})
					break
				}
			}
			if !found {
				results = append(results, WorkspaceActionResult{Type: actType, Status: "error", Summary: fmt.Sprintf("定期実行 %q が見つかりません", sid)})
			}

		case "delete_schedule":
			sid := strings.TrimSpace(act.ScheduleID)
			nextScheds := make([]store.KanbanScheduleTask, 0, len(kw.Schedules))
			removedName := ""
			for _, sc := range kw.Schedules {
				if strings.EqualFold(sc.ID, sid) {
					removedName = sc.Name
					continue
				}
				nextScheds = append(nextScheds, sc)
			}
			if removedName == "" {
				results = append(results, WorkspaceActionResult{Type: actType, Status: "error", Summary: fmt.Sprintf("定期実行 %q が見つかりません", sid)})
				continue
			}
			kw.Schedules = nextScheds
			kw.SchedulesSeeded = true
			workspaceDirty = true
			results = append(results, WorkspaceActionResult{
				Type:    actType,
				Status:  "applied",
				Summary: fmt.Sprintf("定期実行「%s」を削除しました", removedName),
			})

		case "run_schedule":
			sid := strings.TrimSpace(act.ScheduleID)
			foundName := ""
			for _, sc := range kw.Schedules {
				if strings.EqualFold(sc.ID, sid) {
					foundName = sc.Name
					schedulesToRun = append(schedulesToRun, sc.ID)
					break
				}
			}
			if foundName == "" {
				results = append(results, WorkspaceActionResult{Type: actType, Status: "error", Summary: fmt.Sprintf("定期実行 %q が見つかりません", sid)})
				continue
			}
			results = append(results, WorkspaceActionResult{
				Type:    actType,
				Status:  "applied",
				Summary: fmt.Sprintf("定期実行「%s」を今すぐ実行キューに入れました", foundName),
			})

		case "upsert_trigger":
			colID := strings.TrimSpace(act.ColumnID)
			if colID == "" {
				colID = "in_review"
			}
			if act.Hook == nil {
				results = append(results, WorkspaceActionResult{Type: actType, Status: "error", Summary: "トリガー定義が空です"})
				continue
			}
			hk := *act.Hook
			if hk.Action == "" {
				hk.Action = "launch_agent"
			}
			if hk.Action == "launch_agent" || hk.Action == "launch_review" {
				prov, mod, eff, perr := resolveAllowedWorkspaceModel(kw.AllowedModels, hk.Provider, hk.Model, hk.ReasoningEffort)
				if perr != nil {
					results = append(results, WorkspaceActionResult{
						Type:    actType,
						Status:  "rejected",
						Summary: fmt.Sprintf("未許可のハーネス/モデルのためトリガー「%s」を拒否しました", hk.Name),
						Detail:  perr.Error(),
					})
					continue
				}
				hk.Provider = prov
				hk.Model = mod
				hk.ReasoningEffort = eff
			}
			if hk.ID == "" {
				hk.ID = "trig-" + uuid.NewString()[:8]
			}
			sanHooks, herr := s.sanitizeKanbanColumnHooks(ctx, userID, []store.KanbanColumnHook{hk})
			if herr != nil || len(sanHooks) == 0 {
				results = append(results, WorkspaceActionResult{
					Type:    actType,
					Status:  "error",
					Summary: fmt.Sprintf("トリガー「%s」の検証に失敗しました", hk.Name),
					Detail:  fmt.Sprint(herr),
				})
				continue
			}
			cleanHook := sanHooks[0]
			if len(kw.Columns) == 0 {
				kw.Columns = defaultColumnsForAutopilot()
			}
			colIdx := -1
			for i := range kw.Columns {
				if strings.EqualFold(kw.Columns[i].ID, colID) {
					colIdx = i
					break
				}
			}
			if colIdx < 0 {
				if !reKanbanColumnID.MatchString(colID) {
					results = append(results, WorkspaceActionResult{Type: actType, Status: "error", Summary: fmt.Sprintf("不正なカラムID %q です", colID)})
					continue
				}
				label := strings.TrimSpace(act.ColumnLabel)
				if label == "" {
					label = colID
				}
				kw.Columns = append(kw.Columns, store.KanbanColumnConfig{
					ID:    colID,
					Label: label,
					CEL:   fmt.Sprintf(`status == "%s"`, colID),
				})
				colIdx = len(kw.Columns) - 1
			}
			replaced := false
			for i := range kw.Columns[colIdx].Hooks {
				if strings.EqualFold(kw.Columns[colIdx].Hooks[i].ID, cleanHook.ID) {
					kw.Columns[colIdx].Hooks[i] = cleanHook
					replaced = true
					break
				}
			}
			if !replaced {
				if len(kw.Columns[colIdx].Hooks) >= maxHooksPerColumn {
					results = append(results, WorkspaceActionResult{Type: actType, Status: "error", Summary: "カラムのトリガー上限に達しました"})
					continue
				}
				kw.Columns[colIdx].Hooks = append(kw.Columns[colIdx].Hooks, cleanHook)
			}
			workspaceDirty = true
			modelDesc := cleanHook.Provider
			if cleanHook.Model != "" {
				modelDesc += "/" + cleanHook.Model
			}
			results = append(results, WorkspaceActionResult{
				Type:    actType,
				Status:  "applied",
				Summary: fmt.Sprintf("トリガー「%s」を「%s」に設定 (%s)", cleanHook.Name, kw.Columns[colIdx].Label, modelDesc),
			})

		case "delete_trigger":
			colID := strings.TrimSpace(act.ColumnID)
			hookID := strings.TrimSpace(act.HookID)
			removedName := ""
			for i := range kw.Columns {
				if colID != "" && !strings.EqualFold(kw.Columns[i].ID, colID) {
					continue
				}
				nextHooks := make([]store.KanbanColumnHook, 0, len(kw.Columns[i].Hooks))
				for _, h := range kw.Columns[i].Hooks {
					if strings.EqualFold(h.ID, hookID) {
						removedName = h.Name
						continue
					}
					nextHooks = append(nextHooks, h)
				}
				kw.Columns[i].Hooks = nextHooks
			}
			if removedName == "" {
				results = append(results, WorkspaceActionResult{Type: actType, Status: "error", Summary: fmt.Sprintf("トリガー %q が見つかりません", hookID)})
				continue
			}
			workspaceDirty = true
			results = append(results, WorkspaceActionResult{
				Type:    actType,
				Status:  "applied",
				Summary: fmt.Sprintf("トリガー「%s」を削除しました", removedName),
			})

		case "update_workspace":
			changed := false
			if act.Description != nil {
				desc := strings.TrimSpace(*act.Description)
				if len(desc) > 2000 {
					desc = desc[:2000]
				}
				kw.Description = desc
				changed = true
			}
			if n := strings.TrimSpace(act.Name); n != "" {
				if len(n) > 120 {
					n = n[:120]
				}
				kw.Name = n
				changed = true
			}
			if changed {
				workspaceDirty = true
				results = append(results, WorkspaceActionResult{
					Type:    actType,
					Status:  "applied",
					Summary: "Workspace の基本方針を更新しました",
				})
			}

		case "create_task":
			if act.Task == nil || strings.TrimSpace(act.Task.Title) == "" {
				results = append(results, WorkspaceActionResult{Type: actType, Status: "error", Summary: "タスクのタイトルが空です"})
				continue
			}
			pid := strings.TrimSpace(act.Task.ProjectID)
			if pid == "" {
				pid = defaultProjectID
			}
			if pid == "" {
				results = append(results, WorkspaceActionResult{Type: actType, Status: "rejected", Summary: "対象プロジェクトが設定されていません"})
				continue
			}
			if _, ok := matchedProjectMap[pid]; !ok {
				results = append(results, WorkspaceActionResult{
					Type:    actType,
					Status:  "rejected",
					Summary: "Workspace 対象外のプロジェクトへのタスク起票を拒否しました",
					Detail:  "project_id is outside workspace scope",
				})
				continue
			}
			st := strings.TrimSpace(act.Task.Status)
			if st == "" {
				st = "in_review"
			}
			if !store.IsValidTaskStatus(st) {
				st = "in_review"
			}
			prio := strings.TrimSpace(act.Task.Priority)
			if !store.ValidTaskPriorities[prio] {
				prio = "medium"
			}
			defaultProv := "claude"
			if len(kw.AllowedModels) > 0 {
				defaultProv = kw.AllowedModels[0].Provider
			}
			note := store.SanitizeAutomationNote(act.Task.AutomationNote)
			if note == "" && st == "needs_attention" {
				note = store.SanitizeAutomationNote(fmt.Sprintf("Workspace AI (%s) が要対応として起票しました（判断内容は会話履歴を参照してください）", kw.Name))
			}

			// Server-side duplicate guard: if an open task with the same normalized title already exists
			// in the same project, update it in place instead of creating a duplicate card.
			ensureOpenTasksIndex()
			titleTrimmed := strings.TrimSpace(act.Task.Title)
			dedupeKey := pid + "\x00" + normalizeKanbanTaskTitleKey(titleTrimmed)
			if existing, dup := openTasksByKey[dedupeKey]; dup {
				next := existing
				changed := false
				if desc := strings.TrimSpace(act.Task.Description); desc != "" && strings.TrimSpace(next.Description) == "" {
					next.Description = desc
					changed = true
				}
				if note != "" && note != strings.TrimSpace(next.AutomationNote) {
					next.AutomationNote = note
					changed = true
				}
				if reqSt := strings.TrimSpace(act.Task.Status); reqSt != "" && store.IsValidTaskStatus(reqSt) && reqSt != next.Status {
					next.Status = reqSt
					changed = true
				}
				if reqPrio := strings.TrimSpace(act.Task.Priority); store.ValidTaskPriorities[reqPrio] && reqPrio != next.Priority {
					next.Priority = reqPrio
					changed = true
				}
				if len(act.Task.Labels) > 0 {
					mergedLabels := mergeUniqueLabels(next.Labels, act.Task.Labels, 32)
					if len(mergedLabels) != len(next.Labels) {
						next.Labels = mergedLabels
						changed = true
					}
				}
				if act.Task.DecisionBrief != nil || len(act.Task.CompletionCriteria) > 0 {
					mergedBrief := mergeTaskDecisionBrief(next.DecisionBrief, act.Task.DecisionBrief, act.Task.CompletionCriteria)
					if len(mergedBrief.CompletionCriteria) != len(next.DecisionBrief.CompletionCriteria) || mergedBrief.Summary != next.DecisionBrief.Summary {
						next.DecisionBrief = mergedBrief
						changed = true
					}
				}
				if srcSid := strings.TrimSpace(sourceSessionID); srcSid != "" && next.ActiveSessionID != srcSid {
					next.ActiveSessionID = srcSid
					changed = true
				}
				if changed {
					updatedTask, uerr := s.resources.UpdateTask(ctx, userID, next)
					if uerr != nil {
						results = append(results, WorkspaceActionResult{Type: actType, Status: "error", Summary: "重複タスクの更新に失敗しました", Detail: uerr.Error()})
						continue
					}
					openTasksByKey[dedupeKey] = updatedTask
					if s.hub != nil {
						s.hub.Events().Publish(userID, "task.updated", updatedTask)
					}
					results = append(results, WorkspaceActionResult{
						Type:    actType,
						Status:  "applied",
						Summary: fmt.Sprintf("既存タスク「%s」と重複するため新規起票せず更新しました (%s)", updatedTask.Title, updatedTask.Status),
					})
				} else {
					results = append(results, WorkspaceActionResult{
						Type:    actType,
						Status:  "applied",
						Summary: fmt.Sprintf("既存タスク「%s」と重複するため新規起票をスキップしました", existing.Title),
					})
				}
				continue
			}

			created, cerr := s.resources.CreateTask(ctx, userID, store.Task{
				ProjectID:       pid,
				Title:           titleTrimmed,
				Description:     strings.TrimSpace(act.Task.Description),
				Status:          st,
				Priority:        prio,
				Labels:          cleanStringList(act.Task.Labels, 32),
				TargetProvider:  defaultProv,
				ActiveSessionID: strings.TrimSpace(sourceSessionID),
				AutomationNote:  note,
				ParentTaskID:    strings.TrimSpace(act.Task.ParentTaskID),
				DecisionBrief:   mergeTaskDecisionBrief(store.TaskDecisionBrief{}, act.Task.DecisionBrief, act.Task.CompletionCriteria),
			})
			if cerr != nil {
				results = append(results, WorkspaceActionResult{Type: actType, Status: "error", Summary: "タスク起票に失敗しました", Detail: cerr.Error()})
				continue
			}
			if !isKanbanTaskClosedStatus(created.Status) {
				openTasksByKey[dedupeKey] = created
			}
			if s.hub != nil {
				s.hub.Events().Publish(userID, "task.created", created)
			}
			results = append(results, WorkspaceActionResult{
				Type:    actType,
				Status:  "applied",
				Summary: fmt.Sprintf("カンバンにタスク「%s」を起票 (%s)", created.Title, created.Status),
			})

		case "update_task":
			tid := strings.TrimSpace(act.TaskID)
			if tid == "" {
				tid = strings.TrimSpace(boundTaskID)
			}
			if tid == "" || act.Task == nil {
				results = append(results, WorkspaceActionResult{Type: actType, Status: "error", Summary: "更新対象タスクが指定されていません"})
				continue
			}
			existing, gerr := s.resources.GetTask(ctx, userID, tid)
			if gerr != nil {
				results = append(results, WorkspaceActionResult{Type: actType, Status: "rejected", Summary: "タスクが見つかりません"})
				continue
			}
			if _, ok := matchedProjectMap[existing.ProjectID]; !ok {
				results = append(results, WorkspaceActionResult{
					Type:    actType,
					Status:  "rejected",
					Summary: "Workspace 対象外のタスク更新を拒否しました",
				})
				continue
			}
			next := existing
			if t := strings.TrimSpace(act.Task.Title); t != "" {
				next.Title = t
			}
			if d := strings.TrimSpace(act.Task.Description); d != "" {
				next.Description = d
			}
			if st := strings.TrimSpace(act.Task.Status); st != "" && store.IsValidTaskStatus(st) {
				next.Status = st
			}
			if pr := strings.TrimSpace(act.Task.Priority); store.ValidTaskPriorities[pr] {
				next.Priority = pr
			}
			if act.Task.AutomationNote != "" {
				next.AutomationNote = store.SanitizeAutomationNote(act.Task.AutomationNote)
			} else if next.Status == "needs_attention" && strings.TrimSpace(next.AutomationNote) == "" {
				next.AutomationNote = store.SanitizeAutomationNote(fmt.Sprintf("Workspace AI (%s) が要対応へ更新しました（判断内容は会話履歴を参照してください）", kw.Name))
			}
			if act.Task.DecisionBrief != nil || len(act.Task.CompletionCriteria) > 0 {
				next.DecisionBrief = mergeTaskDecisionBrief(next.DecisionBrief, act.Task.DecisionBrief, act.Task.CompletionCriteria)
			}
			if srcSid := strings.TrimSpace(sourceSessionID); srcSid != "" {
				if strings.TrimSpace(next.ActiveSessionID) == "" || next.Status == "needs_attention" || next.Status == "in_review" {
					next.ActiveSessionID = srcSid
				}
			}
			if len(act.Task.Labels) > 0 {
				next.Labels = cleanStringList(act.Task.Labels, 32)
			}
			if len(act.Task.AddLabels) > 0 || len(act.Task.RemoveLabels) > 0 {
				removeSet := make(map[string]bool, len(act.Task.RemoveLabels))
				for _, rl := range act.Task.RemoveLabels {
					removeSet[strings.ToLower(strings.TrimSpace(rl))] = true
				}
				seen := make(map[string]bool)
				merged := make([]string, 0, len(next.Labels)+len(act.Task.AddLabels))
				for _, l := range next.Labels {
					k := strings.ToLower(strings.TrimSpace(l))
					if k == "" || removeSet[k] || seen[k] {
						continue
					}
					seen[k] = true
					merged = append(merged, strings.TrimSpace(l))
				}
				for _, al := range act.Task.AddLabels {
					k := strings.ToLower(strings.TrimSpace(al))
					if k == "" || removeSet[k] || seen[k] {
						continue
					}
					seen[k] = true
					merged = append(merged, strings.TrimSpace(al))
				}
				next.Labels = merged
			}
			updatedTask, uerr := s.resources.UpdateTask(ctx, userID, next)
			if uerr != nil {
				results = append(results, WorkspaceActionResult{Type: actType, Status: "error", Summary: "タスク更新に失敗しました", Detail: uerr.Error()})
				continue
			}
			if s.hub != nil {
				s.hub.Events().Publish(userID, "task.updated", updatedTask)
			}
			results = append(results, WorkspaceActionResult{
				Type:    actType,
				Status:  "applied",
				Summary: fmt.Sprintf("タスク「%s」を更新 (%s)", updatedTask.Title, updatedTask.Status),
			})

		case "run_agent_task":
			if act.Run == nil || strings.TrimSpace(act.Run.Prompt) == "" {
				results = append(results, WorkspaceActionResult{Type: actType, Status: "error", Summary: "実行プロンプトが空です"})
				continue
			}
			r := *act.Run
			prov, mod, eff, perr := resolveAllowedWorkspaceModel(kw.AllowedModels, r.Provider, r.Model, r.ReasoningEffort)
			if perr != nil {
				results = append(results, WorkspaceActionResult{
					Type:    actType,
					Status:  "rejected",
					Summary: "未許可のハーネス/モデルでの即時実行を拒否しました",
					Detail:  perr.Error(),
				})
				continue
			}
			if r.ProjectID == "" {
				r.ProjectID = defaultProjectID
			}
			if r.ProjectID != "" {
				if _, ok := matchedProjectMap[r.ProjectID]; !ok {
					results = append(results, WorkspaceActionResult{
						Type:    actType,
						Status:  "rejected",
						Summary: "Workspace 対象外のプロジェクトでの実行を拒否しました",
					})
					continue
				}
			}
			r.Provider = prov
			r.Model = mod
			r.ReasoningEffort = eff
			runsToLaunch = append(runsToLaunch, r)
			title := strings.TrimSpace(r.Title)
			if title == "" {
				title = "自律タスク"
			}
			results = append(results, WorkspaceActionResult{
				Type:    actType,
				Status:  "applied",
				Summary: fmt.Sprintf("自律実行「%s」を開始 (%s/%s)", title, prov, mod),
			})

		default:
			results = append(results, WorkspaceActionResult{
				Type:    actType,
				Status:  "rejected",
				Summary: fmt.Sprintf("未対応のアクション %q です", actType),
			})
		}
	}

	if workspaceDirty {
		updatedWS, uerr := s.resources.UpdateKanbanWorkspace(ctx, userID, kw)
		if uerr == nil {
			one := []store.KanbanWorkspace{updatedWS}
			s.populateKanbanWorkspaceMatches(ctx, userID, one)
			kw = one[0]
			if s.hub != nil {
				s.hub.Events().Publish(userID, "kanban_workspace.updated", kw)
			}
		}
	}

	s.recordAudit(ctx, userID, "ai", "workspace.autopilot.apply", "kanban_workspace", kw.ID, "", map[string]any{
		"session_role": sessionRole,
		"action_count": len(results),
	})

	// Launch immediate schedules or one-off autonomous runs asynchronously after persistence.
	for _, sid := range schedulesToRun {
		var target *store.KanbanScheduleTask
		for i := range kw.Schedules {
			if strings.EqualFold(kw.Schedules[i].ID, sid) {
				cp := kw.Schedules[i]
				target = &cp
				break
			}
		}
		if target != nil {
			kwCopy := kw
			tCopy := *target
			go func() {
				bgCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				defer cancel()
				loc, _, err := kanban.NormalizeTimezone(tCopy.Timezone)
				if err != nil {
					loc = time.UTC
				}
				s.executeWorkspaceSchedule(bgCtx, userID, kwCopy, tCopy, "manual", nil, time.Now().In(loc))
			}()
		}
	}

	for _, runSpec := range runsToLaunch {
		kwCopy := kw
		specCopy := runSpec
		var projPtr *store.Project
		if p, ok := matchedProjectMap[specCopy.ProjectID]; ok {
			cp := p
			projPtr = &cp
		}
		go func() {
			bgCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			s.launchAutonomousWorkspaceRun(bgCtx, userID, kwCopy, projPtr, specCopy)
		}()
	}

	return results
}

func (s *Server) resolveAutonomousRunAgent(
	ctx context.Context,
	userID string,
	provider string,
	proj *store.Project,
) (store.Agent, error) {
	// If the project is pinned to a specific machine, never silently fall back to another machine.
	requestedAgentID := ""
	if proj != nil && strings.TrimSpace(proj.AgentID) != "" {
		requestedAgentID = strings.TrimSpace(proj.AgentID)
	}
	return s.pickOnlineAgentForWorkspaceProvider(ctx, userID, requestedAgentID, provider, proj, nil)
}

func (s *Server) launchAutonomousWorkspaceRun(
	ctx context.Context,
	userID string,
	kw store.KanbanWorkspace,
	proj *store.Project,
	spec WorkspaceActionRun,
) {
	if s.store == nil || s.hub == nil {
		return
	}
	var taskID string
	var createdTask store.Task
	if spec.TrackAsTask && proj != nil {
		title := strings.TrimSpace(spec.Title)
		if title == "" {
			title = "自律実行タスク"
		}
		if created, err := s.resources.CreateTask(ctx, userID, store.Task{
			ProjectID:      proj.ID,
			Title:          title,
			Description:    spec.Prompt,
			Status:         "in_progress",
			Priority:       "medium",
			TargetAgentID:  strings.TrimSpace(proj.AgentID),
			TargetProvider: spec.Provider,
			AgentStatus:    "running",
			AutomationNote: store.SanitizeAutomationNote("Workspace AI が自律実行中 (" + spec.Provider + ")"),
		}); err == nil {
			taskID = created.ID
			createdTask = created
			s.hub.Events().Publish(userID, "task.created", created)
		}
	}

	targetAgent, err := s.resolveAutonomousRunAgent(ctx, userID, spec.Provider, proj)
	if err != nil {
		if taskID != "" && s.resources != nil {
			createdTask.AgentStatus = "failed"
			createdTask.Status = "needs_attention"
			createdTask.AutomationNote = store.SanitizeAutomationNote("自律実行の開始に失敗: " + err.Error())
			if updated, uerr := s.resources.UpdateTask(ctx, userID, createdTask); uerr == nil {
				s.hub.Events().Publish(userID, "task.updated", updated)
			}
		}
		return
	}
	var matched []store.Project
	if proj != nil {
		matched = []store.Project{*proj}
	} else if s.resources != nil {
		if allProjs, perr := s.resources.ListProjects(ctx, userID); perr == nil {
			agents, _ := s.resources.ListAgents(ctx, userID)
			matched = resolveWorkspaceProjects(kw, allProjs, agents)
		}
	}
	var workDir string
	if proj != nil || len(matched) > 0 {
		workDir = selectStrictWorkspaceWorkDir(targetAgent, proj, matched, func(dir string) bool {
			return s.probeAgentDirExists(ctx, userID, targetAgent.ID, dir)
		})
		if workDir == "" {
			if taskID != "" && s.resources != nil {
				createdTask.AgentStatus = "failed"
				createdTask.Status = "needs_attention"
				createdTask.AutomationNote = store.SanitizeAutomationNote("自律実行の開始に失敗: 対象プロジェクトのディレクトリがエージェント上に存在しません（Workspace 外へのフォールバックを防止しました）")
				if updated, uerr := s.resources.UpdateTask(ctx, userID, createdTask); uerr == nil {
					s.hub.Events().Publish(userID, "task.updated", updated)
				}
			}
			return
		}
	} else {
		workDir = selectVerifiedWorkspaceWorkDir(targetAgent, nil, nil, func(dir string) bool {
			return s.probeAgentDirExists(ctx, userID, targetAgent.ID, dir)
		})
	}
	title := strings.TrimSpace(spec.Title)
	if title == "" {
		title = fmt.Sprintf("[Auto] %s", kw.Name)
	}
	focusProjectID := ""
	if proj != nil {
		focusProjectID = proj.ID
	}
	openTasks := s.listWorkspaceOpenKanbanTasks(ctx, userID, kw, matched, focusProjectID)
	fullPrompt := appendAutonomousKanbanHint(spec.Prompt, kw, proj, matched, openTasks)
	sess, serr := s.startAgentSessionEx(ctx, userID, agentSessionStartOpts{
		ProjectID:         focusProjectID,
		AgentID:           targetAgent.ID,
		KanbanWorkspaceID: kw.ID,
		SessionRole:       "workspace_auto",
		TaskID:            taskID,
		WorkDir:           workDir,
		Provider:          spec.Provider,
		Model:             spec.Model,
		ReasoningEffort:   spec.ReasoningEffort,
		Title:             title,
		DisplayPrompt:     spec.Prompt,
		EffectivePrompt:   fullPrompt,
	})
	if taskID != "" && s.resources != nil {
		if serr != nil {
			createdTask.AgentStatus = "failed"
			createdTask.Status = "needs_attention"
			createdTask.AutomationNote = store.SanitizeAutomationNote("自律実行の起動に失敗: " + serr.Error())
			if sess.ID != "" {
				createdTask.ActiveSessionID = sess.ID
			}
			if updated, uerr := s.resources.UpdateTask(ctx, userID, createdTask); uerr == nil {
				s.hub.Events().Publish(userID, "task.updated", updated)
			}
		} else if sess.ID != "" {
			createdTask.ActiveSessionID = sess.ID
			if updated, uerr := s.resources.UpdateTask(ctx, userID, createdTask); uerr == nil {
				s.hub.Events().Publish(userID, "task.updated", updated)
			}
		}
	}
}

func isKanbanTaskClosedStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "done", "completed", "resolved", "cancelled":
		return true
	default:
		return false
	}
}

func normalizeKanbanTaskTitleKey(title string) string {
	s := strings.ReplaceAll(strings.TrimSpace(title), "\u3000", " ")
	fields := strings.Fields(strings.ToLower(s))
	return strings.Join(fields, " ")
}

func mergeUniqueLabels(existing, incoming []string, limit int) []string {
	seen := make(map[string]bool, len(existing)+len(incoming))
	out := make([]string, 0, len(existing)+len(incoming))
	add := func(items []string) {
		for _, raw := range items {
			s := strings.TrimSpace(raw)
			if s == "" {
				continue
			}
			k := strings.ToLower(s)
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, s)
			if limit > 0 && len(out) >= limit {
				return
			}
		}
	}
	add(existing)
	if limit <= 0 || len(out) < limit {
		add(incoming)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func truncatePromptSnippet(raw string, maxRunes int) string {
	s := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if s == "" || maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "…"
}

func formatKanbanTasksForPrompt(tasks []store.Task, maxTasks int) string {
	if len(tasks) == 0 {
		return "- なし（現在未完了のカンバンタスクはありません）\n"
	}
	if maxTasks <= 0 {
		maxTasks = 50
	}
	limit := len(tasks)
	if limit > maxTasks {
		limit = maxTasks
	}
	var b strings.Builder
	for _, tk := range tasks[:limit] {
		fmt.Fprintf(&b, "- task_id=%s project_id=%s status=%s priority=%s title=%q",
			tk.ID, tk.ProjectID, tk.Status, tk.Priority, tk.Title)
		if len(tk.Labels) > 0 {
			fmt.Fprintf(&b, " labels=[%s]", strings.Join(tk.Labels, ", "))
		}
		if len(tk.DecisionBrief.CompletionCriteria) > 0 {
			fmt.Fprintf(&b, " criteria=[%s]", truncatePromptSnippet(strings.Join(tk.DecisionBrief.CompletionCriteria, " / "), 180))
		}
		if desc := truncatePromptSnippet(tk.Description, 120); desc != "" {
			fmt.Fprintf(&b, " desc=%q", desc)
		}
		if note := truncatePromptSnippet(tk.AutomationNote, 120); note != "" {
			fmt.Fprintf(&b, " note=%q", note)
		}
		b.WriteString("\n")
	}
	if len(tasks) > limit {
		fmt.Fprintf(&b, "- ... (他 %d 件の未完了タスクあり)\n", len(tasks)-limit)
	}
	return b.String()
}

func (s *Server) listWorkspaceOpenKanbanTasks(
	ctx context.Context,
	userID string,
	kw store.KanbanWorkspace,
	matchedProjects []store.Project,
	focusProjectID string,
) []store.Task {
	if s.resources == nil || strings.TrimSpace(userID) == "" {
		return nil
	}
	if len(matchedProjects) == 0 {
		projects, err := s.resources.ListProjects(ctx, userID)
		if err != nil {
			return nil
		}
		agents, _ := s.resources.ListAgents(ctx, userID)
		matchedProjects = resolveWorkspaceProjects(kw, projects, agents)
	}
	if len(matchedProjects) == 0 {
		return nil
	}
	projByID := make(map[string]store.Project, len(matchedProjects))
	for _, mp := range matchedProjects {
		projByID[mp.ID] = mp
	}
	allTasks, err := s.resources.ListTasks(ctx, userID, "", "")
	if err != nil {
		return nil
	}
	focusProjectID = strings.TrimSpace(focusProjectID)
	focused := make([]store.Task, 0)
	others := make([]store.Task, 0)
	filterCEL := strings.TrimSpace(kw.FilterCEL)
	for _, tk := range allTasks {
		proj, ok := projByID[tk.ProjectID]
		if !ok {
			continue
		}
		if isKanbanTaskClosedStatus(tk.Status) {
			continue
		}
		if filterCEL != "" {
			okCEL, evalErr := kanban.EvalCEL(filterCEL, buildTaskIssueContext(tk, proj))
			if evalErr != nil || !okCEL {
				continue
			}
		}
		if focusProjectID != "" && tk.ProjectID == focusProjectID {
			focused = append(focused, tk)
		} else {
			others = append(others, tk)
		}
	}
	return append(focused, others...)
}

func appendAutonomousKanbanHint(prompt string, kw store.KanbanWorkspace, proj *store.Project, matchedProjects []store.Project, openTasks []store.Task) string {
	pid := ""
	if proj != nil {
		pid = proj.ID
	}
	var b strings.Builder
	b.WriteString(strings.TrimSpace(prompt))
	b.WriteString("\n\n---\n")
	fmt.Fprintf(&b, "[Vibe Planet 自律実行ガイド] Workspace: %s (id: %s)", kw.Name, kw.ID)
	if pid != "" {
		fmt.Fprintf(&b, ", project_id: %s", pid)
	}
	b.WriteString("\n\n対象プロジェクト（この範囲のみ調査・操作可能）:\n")
	if proj != nil {
		fmt.Fprintf(&b, "- %s (project_id: %s, path: %s)\n", proj.Name, proj.ID, strings.TrimSpace(proj.RepoPath))
	} else if len(matchedProjects) > 0 {
		for _, mp := range matchedProjects {
			fmt.Fprintf(&b, "- %s (project_id: %s, path: %s)\n", mp.Name, mp.ID, strings.TrimSpace(mp.RepoPath))
		}
	} else {
		b.WriteString("- (対象プロジェクト未設定)\n")
	}
	b.WriteString("\n【スコープ厳守（最重要）】:\n")
	b.WriteString("- ファイル読み取り・探索・コマンド実行・脆弱性スキャン・報告・タスク起票は、必ず上記の対象プロジェクト（およびその path 配下）のみに限定してください。\n")
	b.WriteString("- Workspace 外のプロジェクト、親ディレクトリ (`..`)、隣接する別リポジトリや他ディレクトリのファイルは絶対に読み取り・スキャン・報告・起票しないでください。\n")
	fmt.Fprintf(&b, "- MCP list_projects / list_tasks を呼ぶ場合は必ず `kanban_workspace_id: %q` を指定し、Workspace 内のリソースのみを参照してください。\n", kw.ID)
	b.WriteString("\n現在のカンバンタスク（未完了・起票前に必ずタイトル・内容・ラベル・メモを確認してください）:\n")
	b.WriteString(formatKanbanTasksForPrompt(openTasks, 50))
	b.WriteString("\nカンバン起票・完了条件設定・クローズ・残件分離のルール（重複防止 & 確実な完了）:\n")
	b.WriteString("1. 起票前に必ず上記の既存カンバンタスクの内容（タイトル・説明・完了条件・メモ）を確認し、今回見つけた事項と同一・重複・包含関係にないか判断してください。\n")
	b.WriteString("2. 既に同じ内容・同趣旨の未完了タスクがある場合は **絶対に `create_task` で重複起票せず**、新しい知見・状態変化があるときだけ `update_task`（該当 `task_id` を指定）で `automation_note` 等を更新してください。変化がなければ起票も更新も不要です。\n")
	b.WriteString("3. **最初に完了条件を設定する**: 新規タスクを起票するときや、完了条件 (`completion_criteria`) が未設定の既存タスクを進めるときは、検証可能な 1〜5 項目の `completion_criteria` を最初に設定してください。\n")
	b.WriteString("4. **完了条件を満たしたら必ず `status: \"done\"` にし、残件は別タスクへ切り出す**: 既存タスクの完了条件が達成済みまたは課題が解消済みと確認できた場合（人の追加承認が不要な場合）は、スコープ外や後続の残件があることを理由に未完了のまま放置せず、MCP `update_task`（または `move_task`）か返答末尾の `vp-workspace-actions` ブロックで該当 `task_id` の `status` を `\"done\"` に更新し、`automation_note` と `decision_brief.checks_completed` に完了根拠を記録してください。残件・後続対応があれば `create_task`（`parent_task_id` に元 `task_id`、`labels: [\"route:followup\"]`、残件固有の `completion_criteria` を設定）で別タスクとして起票してください。\n")
	b.WriteString("5. 既存タスクに該当しない新規の要確認・要承認・要対応事項を見つけた場合のみ、MCP ツールまたは返答末尾の `vp-workspace-actions` ブロックで `completion_criteria` 付きで `create_task` してください（正常・問題なしの場合は起票不要です）:\n")
	b.WriteString("```vp-workspace-actions\n")
	fmt.Fprintf(&b, "{\"actions\":[{\"type\":\"update_task\",\"task_id\":\"<既存task_id>\",\"task\":{\"status\":\"done\",\"completion_criteria\":[\"完了条件1\"],\"decision_brief\":{\"checks_completed\":[\"完了条件1\"]},\"automation_note\":\"完了条件を達成・解消確認済みの根拠\"}},{\"type\":\"create_task\",\"task\":{\"project_id\":%q,\"title\":\"残件: ...\",\"description\":\"...\",\"status\":\"todo\",\"priority\":\"medium\",\"parent_task_id\":\"<元task_id>\",\"labels\":[\"route:followup\"],\"completion_criteria\":[\"別タスクの完了条件\"],\"automation_note\":\"...\"}}]}\n", pid)
	b.WriteString("```\n")
	return b.String()
}

func agentSupportsProvider(ag store.Agent, provider string) bool {
	want := normalizeWorkspaceProviderName(provider)
	if want == "" || want == "shell" {
		return true
	}
	if len(ag.Providers) == 0 {
		return true
	}
	for _, p := range ag.Providers {
		if normalizeWorkspaceProviderName(p) == want {
			return true
		}
	}
	return false
}

func shouldReuseWorkspaceChatSession(existing store.AgentSession, provider, requestedAgentID string) bool {
	if !strings.EqualFold(existing.Provider, provider) {
		return false
	}
	if requestedAgentID != "" && existing.AgentID != requestedAgentID {
		return false
	}
	// Never keep retrying a failed initial session that never established a native external session;
	// starting fresh avoids getting stuck on a stale or missing work_dir.
	if strings.EqualFold(existing.Status, "failed") && strings.TrimSpace(existing.ExternalSessionID) == "" {
		return false
	}
	return true
}

// selectStrictWorkspaceWorkDir selects a verified work_dir strictly from the targeted project(s)
// belonging to the workspace on ag, and NEVER falls back to parent ag.AllowedRoots.
// When primaryProj is non-nil (e.g. per_project schedule or targeted autonomous run), only primaryProj.RepoPath is eligible.
// When primaryProj is nil (workspace-wide run), any existing matchedProjects repo_path on ag is eligible.
func selectStrictWorkspaceWorkDir(ag store.Agent, primaryProj *store.Project, matchedProjects []store.Project, dirExists func(string) bool) string {
	seen := make(map[string]bool)
	candidates := make([]string, 0, len(matchedProjects)+1)
	addCandidate := func(raw string) {
		c := strings.TrimSpace(raw)
		if c == "" || seen[c] {
			return
		}
		seen[c] = true
		candidates = append(candidates, c)
	}
	if primaryProj != nil {
		if strings.TrimSpace(primaryProj.AgentID) == "" || primaryProj.AgentID == ag.ID {
			addCandidate(primaryProj.RepoPath)
		}
	} else {
		for _, mp := range matchedProjects {
			if strings.TrimSpace(mp.AgentID) == "" || mp.AgentID == ag.ID {
				addCandidate(mp.RepoPath)
			}
		}
	}
	for _, cand := range candidates {
		if dirExists == nil || dirExists(cand) {
			return cand
		}
	}
	return ""
}

func isWorkDirWithinMatchedProjects(workDir string, matchedProjects []store.Project) bool {
	wd := strings.TrimRight(strings.TrimSpace(workDir), `/\`)
	if wd == "" {
		return false
	}
	for _, mp := range matchedProjects {
		rp := strings.TrimRight(strings.TrimSpace(mp.RepoPath), `/\`)
		if rp == "" {
			continue
		}
		if strings.EqualFold(wd, rp) {
			return true
		}
	}
	return false
}

func selectVerifiedWorkspaceWorkDir(ag store.Agent, primaryProj *store.Project, matchedProjects []store.Project, dirExists func(string) bool) string {
	seen := make(map[string]bool)
	candidates := make([]string, 0, len(matchedProjects)+len(ag.AllowedRoots)+1)
	addCandidate := func(raw string) {
		c := strings.TrimSpace(raw)
		if c == "" || seen[c] {
			return
		}
		seen[c] = true
		candidates = append(candidates, c)
	}
	if primaryProj != nil && (strings.TrimSpace(primaryProj.AgentID) == "" || primaryProj.AgentID == ag.ID) {
		addCandidate(primaryProj.RepoPath)
	}
	for _, mp := range matchedProjects {
		if strings.TrimSpace(mp.AgentID) == "" || mp.AgentID == ag.ID {
			addCandidate(mp.RepoPath)
		}
	}
	for _, root := range ag.AllowedRoots {
		addCandidate(root)
	}
	for _, cand := range candidates {
		if dirExists == nil || dirExists(cand) {
			return cand
		}
	}
	return ""
}

func (s *Server) probeAgentDirExists(ctx context.Context, userID, agentID, dir string) bool {
	dir = strings.TrimSpace(dir)
	if dir == "" || s.hub == nil || !s.hub.IsOnline(userID, agentID) {
		return false
	}
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var res hub.BrowseDirResult
	if err := s.hub.Call(probeCtx, userID, agentID, "fs.browse", hub.BrowseDirParams{Path: dir}, &res); err != nil {
		return false
	}
	return res.Exists
}

func (s *Server) pickOnlineAgentForWorkspace(ctx context.Context, userID, requestedAgentID string, primaryProj *store.Project) (store.Agent, error) {
	return s.pickOnlineAgentForWorkspaceProvider(ctx, userID, requestedAgentID, "", primaryProj, nil)
}

func (s *Server) pickOnlineAgentForWorkspaceProvider(
	ctx context.Context,
	userID, requestedAgentID, provider string,
	primaryProj *store.Project,
	matchedProjects []store.Project,
) (store.Agent, error) {
	if s.resources == nil {
		return store.Agent{}, hub.ErrAgentOffline
	}
	isOnline := func(a store.Agent) bool {
		return a.Status != "revoked" && (s.hub == nil || s.hub.IsOnline(userID, a.ID))
	}

	// Explicit requested agent_id takes strict precedence.
	if reqID := strings.TrimSpace(requestedAgentID); reqID != "" {
		ag, err := s.resources.GetAgent(ctx, userID, reqID)
		if err != nil {
			return store.Agent{}, err
		}
		if !isOnline(ag) {
			return store.Agent{}, hub.ErrAgentOffline
		}
		return ag, nil
	}

	agents, err := s.resources.ListAgents(ctx, userID)
	if err != nil {
		return store.Agent{}, err
	}
	onlineByID := make(map[string]store.Agent, len(agents))
	onlineList := make([]store.Agent, 0, len(agents))
	for _, a := range agents {
		if isOnline(a) {
			onlineByID[a.ID] = a
			onlineList = append(onlineList, a)
		}
	}
	if len(onlineList) == 0 {
		return store.Agent{}, hub.ErrAgentOffline
	}

	// 1. Primary project's agent if online and supports the provider
	if primaryProj != nil && strings.TrimSpace(primaryProj.AgentID) != "" {
		if ag, ok := onlineByID[primaryProj.AgentID]; ok && agentSupportsProvider(ag, provider) {
			return ag, nil
		}
	}
	// 2. Any matched project's agent that is online and supports the provider
	for _, mp := range matchedProjects {
		if strings.TrimSpace(mp.AgentID) == "" {
			continue
		}
		if ag, ok := onlineByID[mp.AgentID]; ok && agentSupportsProvider(ag, provider) {
			return ag, nil
		}
	}
	// 3. Any online agent that supports the provider
	for _, ag := range onlineList {
		if agentSupportsProvider(ag, provider) {
			return ag, nil
		}
	}
	// 4. Primary project's agent even if provider list is stale
	if primaryProj != nil && strings.TrimSpace(primaryProj.AgentID) != "" {
		if ag, ok := onlineByID[primaryProj.AgentID]; ok {
			return ag, nil
		}
	}
	// 5. Fallback to first online agent
	return onlineList[0], nil
}

// REST Handlers for Chat-First Autonomous Workspaces

func (s *Server) handleWorkspaceChat(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	kwID := r.PathValue("id")

	var req struct {
		Prompt          string                  `json:"prompt"`
		Provider        string                  `json:"provider"`
		Model           string                  `json:"model"`
		ReasoningEffort string                  `json:"reasoning_effort"`
		AgentID         string                  `json:"agent_id"`
		SessionID       string                  `json:"session_id"`
		PermissionMode  string                  `json:"permission_mode"`
		NewSession      bool                    `json:"new_session"`
		Attachments     []hub.SessionAttachment `json:"attachments"`
	}
	if !readJSONLimit(w, r, &req, 24<<20) {
		return
	}
	if strings.TrimSpace(req.Prompt) == "" && len(req.Attachments) == 0 {
		writeError(w, http.StatusBadRequest, "prompt or attachment is required")
		return
	}
	if strings.TrimSpace(req.Prompt) == "" {
		req.Prompt = "添付ファイルを確認してください。"
	}

	kw, err := s.resources.GetKanbanWorkspace(r.Context(), p.User.ID, kwID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	prov, mod, eff, perr := resolveAllowedWorkspaceModel(kw.AllowedModels, req.Provider, req.Model, req.ReasoningEffort)
	if perr != nil {
		writeError(w, http.StatusBadRequest, perr.Error())
		return
	}

	projects, err := s.resources.ListProjects(r.Context(), p.User.ID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	agents, _ := s.resources.ListAgents(r.Context(), p.User.ID)
	matchedProjects := resolveWorkspaceProjects(kw, projects, agents)

	var primaryProj *store.Project
	for i := range matchedProjects {
		if primaryProj == nil {
			cp := matchedProjects[i]
			primaryProj = &cp
		}
		if s.hub != nil && matchedProjects[i].AgentID != "" && s.hub.IsOnline(p.User.ID, matchedProjects[i].AgentID) {
			cp := matchedProjects[i]
			primaryProj = &cp
			break
		}
	}

	if prov == "" {
		if primaryProj != nil && strings.TrimSpace(primaryProj.DefaultProvider) != "" {
			prov = normalizeWorkspaceProviderName(primaryProj.DefaultProvider)
		} else {
			prov = "claude"
		}
	}

	// Load open Kanban tasks scoped to this workspace (including FilterCEL) for context
	openTasks := s.listWorkspaceOpenKanbanTasks(r.Context(), p.User.ID, kw, matchedProjects, "")

	effectivePrompt := buildWorkspaceChatPrompt(kw, matchedProjects, agents, openTasks, req.Prompt)

	existingSessionID := kw.ChatSessionID
	if sid := strings.TrimSpace(req.SessionID); sid != "" {
		existingSessionID = sid
	}
	launchInput := workspaceChatLaunchInput{
		AgentID:           strings.TrimSpace(req.AgentID),
		Provider:          prov,
		Model:             mod,
		ReasoningEffort:   eff,
		PermissionMode:    strings.TrimSpace(req.PermissionMode),
		DisplayPrompt:     strings.TrimSpace(req.Prompt),
		EffectivePrompt:   effectivePrompt,
		Attachments:       req.Attachments,
		NewSession:        req.NewSession,
		ExistingSessionID: existingSessionID,
	}
	if primaryProj != nil {
		launchInput.WorkDir = strings.TrimSpace(primaryProj.RepoPath)
	}

	var sess store.AgentSession
	if s.workspaceChatLauncher != nil {
		if launchInput.AgentID == "" && primaryProj != nil {
			launchInput.AgentID = strings.TrimSpace(primaryProj.AgentID)
		}
		sess, err = s.workspaceChatLauncher(r.Context(), p.User.ID, kw, launchInput)
	} else {
		sess, err = s.launchWorkspaceChatSession(r.Context(), p.User.ID, kw, primaryProj, matchedProjects, launchInput)
	}
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	if sess.ID != "" && kw.ChatSessionID != sess.ID {
		kw.ChatSessionID = sess.ID
		if updated, uerr := s.resources.UpdateKanbanWorkspace(r.Context(), p.User.ID, kw); uerr == nil {
			one := []store.KanbanWorkspace{updated}
			s.populateKanbanWorkspaceMatches(r.Context(), p.User.ID, one)
			kw = one[0]
			if s.hub != nil {
				s.hub.Events().Publish(p.User.ID, "kanban_workspace.updated", kw)
			}
		}
	}

	s.recordAudit(r.Context(), p.User.ID, "user", "workspace.chat.send", "kanban_workspace", kw.ID, s.clientIP(r), map[string]any{
		"session_id": sess.ID,
		"provider":   prov,
		"model":      mod,
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"session":   sess,
		"workspace": kw,
	})
}

func resolveWorkspaceReuseWorkDir(
	ag store.Agent,
	primaryProj *store.Project,
	matchedProjects []store.Project,
	existingWorkDir string,
	dirExists func(string) bool,
) (string, bool) {
	trimmed := strings.TrimSpace(existingWorkDir)
	needsDirFix := trimmed == "" ||
		(dirExists != nil && !dirExists(trimmed)) ||
		(len(matchedProjects) > 0 && !isWorkDirWithinMatchedProjects(trimmed, matchedProjects))
	if !needsDirFix {
		return trimmed, true
	}
	if len(matchedProjects) > 0 {
		if strictDir := selectStrictWorkspaceWorkDir(ag, primaryProj, matchedProjects, dirExists); strictDir != "" {
			return strictDir, true
		}
		if strictAny := selectStrictWorkspaceWorkDir(ag, nil, matchedProjects, dirExists); strictAny != "" {
			return strictAny, true
		}
		return "", false
	}
	verified := selectVerifiedWorkspaceWorkDir(ag, primaryProj, matchedProjects, dirExists)
	return verified, true
}

func (s *Server) launchWorkspaceChatSession(
	ctx context.Context,
	userID string,
	kw store.KanbanWorkspace,
	primaryProj *store.Project,
	matchedProjects []store.Project,
	in workspaceChatLaunchInput,
) (store.AgentSession, error) {
	if s.store == nil || s.hub == nil {
		return store.AgentSession{}, fmt.Errorf("store or hub unavailable")
	}

	// Reuse active chat session if requested, belongs to this workspace, healthy, and compatible with provider/agent.
	if !in.NewSession && strings.TrimSpace(in.ExistingSessionID) != "" {
		if existing, gerr := s.store.GetAgentSession(ctx, userID, in.ExistingSessionID); gerr == nil {
			belongsToWorkspace := existing.KanbanWorkspaceID == "" || existing.KanbanWorkspaceID == kw.ID
			if belongsToWorkspace &&
				shouldReuseWorkspaceChatSession(existing, in.Provider, in.AgentID) &&
				s.hub.IsOnline(userID, existing.AgentID) {
				if ag, aerr := s.resources.GetAgent(ctx, userID, existing.AgentID); aerr == nil {
					probe := func(dir string) bool {
						return s.probeAgentDirExists(ctx, userID, ag.ID, dir)
					}
					if resolvedDir, ok := resolveWorkspaceReuseWorkDir(ag, primaryProj, matchedProjects, existing.WorkDir, probe); ok {
						existing.WorkDir = resolvedDir
						return s.continueWorkspaceChatSession(ctx, userID, existing, in)
					}
				}
			}
		}
	}

	targetAgent, err := s.pickOnlineAgentForWorkspaceProvider(ctx, userID, in.AgentID, in.Provider, primaryProj, matchedProjects)
	if err != nil {
		return store.AgentSession{}, err
	}
	probe := func(dir string) bool {
		return s.probeAgentDirExists(ctx, userID, targetAgent.ID, dir)
	}
	var workDir string
	if len(matchedProjects) > 0 {
		workDir = selectStrictWorkspaceWorkDir(targetAgent, primaryProj, matchedProjects, probe)
		if workDir == "" {
			workDir = selectStrictWorkspaceWorkDir(targetAgent, nil, matchedProjects, probe)
		}
		if workDir == "" {
			return store.AgentSession{}, fmt.Errorf("workspace target project directory does not exist on agent %s", targetAgent.Name)
		}
	} else {
		workDir = selectVerifiedWorkspaceWorkDir(targetAgent, primaryProj, matchedProjects, probe)
	}
	title := fmt.Sprintf("[Workspace] %s", kw.Name)
	primaryProjectID := ""
	if primaryProj != nil {
		primaryProjectID = primaryProj.ID
	}
	return s.startAgentSessionEx(ctx, userID, agentSessionStartOpts{
		ProjectID:         primaryProjectID,
		AgentID:           targetAgent.ID,
		KanbanWorkspaceID: kw.ID,
		SessionRole:       "workspace_chat",
		WorkDir:           workDir,
		PermissionMode:    in.PermissionMode,
		Provider:          in.Provider,
		Model:             in.Model,
		ReasoningEffort:   in.ReasoningEffort,
		Title:             title,
		DisplayPrompt:     in.DisplayPrompt,
		EffectivePrompt:   in.EffectivePrompt,
		Attachments:       in.Attachments,
	})
}

func (s *Server) continueWorkspaceChatSession(
	ctx context.Context,
	userID string,
	sess store.AgentSession,
	in workspaceChatLaunchInput,
) (store.AgentSession, error) {
	attMeta, err := buildAttachmentEventMeta(in.Attachments)
	if err != nil {
		return store.AgentSession{}, err
	}
	effModel := in.Model
	if effModel == "" {
		effModel = sess.Model
	}
	effEffort := in.ReasoningEffort
	if effEffort == "" {
		effEffort = sess.ReasoningEffort
	}
	permMode := in.PermissionMode
	if permMode == "" {
		permMode = sess.PermissionMode
	}
	if effModel != sess.Model || effEffort != sess.ReasoningEffort || permMode != sess.PermissionMode {
		if updated, uerr := s.store.UpdateAgentSessionConfig(ctx, userID, sess.ID, effModel, effEffort, permMode); uerr == nil {
			sess = updated
		}
		s.hub.Events().Publish(userID, "session.updated", sess)
	}
	evPayload := map[string]any{"text": in.DisplayPrompt}
	if len(attMeta) > 0 {
		evPayload["attachments"] = attMeta
	}
	ev, _ := s.store.AppendSessionEvent(ctx, userID, sess.ID, "user_prompt", evPayload)
	s.hub.Events().Publish(userID, "session.event", ev)
	_ = s.store.UpdateAgentSessionStatus(ctx, userID, sess.ID, "running")
	sess.Status = "running"
	s.hub.Events().Publish(userID, "session.status", map[string]any{
		"session_id": sess.ID,
		"task_id":    sess.TaskID,
		"status":     "running",
	})

	rpcCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := s.hub.Call(rpcCtx, userID, sess.AgentID, "session.start", hub.StartSessionParams{
		SessionID:         sess.ID,
		TaskID:            sess.TaskID,
		WorktreePath:      sess.WorkDir,
		Provider:          sess.Provider,
		Model:             effModel,
		ReasoningEffort:   effEffort,
		ExternalSessionID: sess.ExternalSessionID,
		PermissionMode:    permMode,
		Prompt:            in.EffectivePrompt,
		Attachments:       in.Attachments,
	}, nil); err != nil {
		_ = s.store.UpdateAgentSessionStatus(ctx, userID, sess.ID, "failed")
		sess.Status = "failed"
		s.hub.Events().Publish(userID, "session.status", map[string]any{
			"session_id": sess.ID,
			"task_id":    sess.TaskID,
			"status":     "failed",
		})
		return sess, err
	}
	return sess, nil
}

func (s *Server) handleListWorkspaceSessions(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	kwID := r.PathValue("id")
	if _, err := s.resources.GetKanbanWorkspace(r.Context(), p.User.ID, kwID); err != nil {
		handleStoreErr(w, err)
		return
	}
	if s.store == nil {
		writeJSON(w, http.StatusOK, map[string]any{"sessions": []store.AgentSession{}})
		return
	}
	items, err := s.store.ListAgentSessionsByKanbanWorkspace(r.Context(), p.User.ID, kwID, 50)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": items})
}

func (s *Server) handleDeleteKanbanWorkspaceSchedule(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	kwID := r.PathValue("id")
	scheduleID := strings.TrimSpace(r.PathValue("scheduleId"))

	kw, err := s.resources.GetKanbanWorkspace(r.Context(), p.User.ID, kwID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	next := make([]store.KanbanScheduleTask, 0, len(kw.Schedules))
	found := false
	for _, sc := range kw.Schedules {
		if sc.ID == scheduleID {
			found = true
			continue
		}
		next = append(next, sc)
	}
	if !found {
		writeError(w, http.StatusNotFound, "schedule not found")
		return
	}
	kw.Schedules = next
	kw.SchedulesSeeded = true
	updated, err := s.resources.UpdateKanbanWorkspace(r.Context(), p.User.ID, kw)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	one := []store.KanbanWorkspace{updated}
	s.populateKanbanWorkspaceMatches(r.Context(), p.User.ID, one)
	updated = one[0]
	s.recordAudit(r.Context(), p.User.ID, "user", "kanban.schedule.delete", "kanban_workspace", updated.ID, s.clientIP(r), map[string]any{
		"schedule_id": scheduleID,
	})
	if s.hub != nil {
		s.hub.Events().Publish(p.User.ID, "kanban_workspace.updated", updated)
	}
	writeJSON(w, http.StatusOK, map[string]any{"workspace": updated})
}

func (s *Server) handleToggleKanbanWorkspaceTrigger(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	kwID := r.PathValue("id")
	columnID := strings.TrimSpace(r.PathValue("columnId"))
	hookID := strings.TrimSpace(r.PathValue("hookId"))

	var req struct {
		Enabled bool `json:"enabled"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Enabled && !p.HasScope("workspace:write") {
		writeError(w, http.StatusForbidden, "token lacks workspace:write scope to enable automated trigger execution")
		return
	}

	kw, err := s.resources.GetKanbanWorkspace(r.Context(), p.User.ID, kwID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	found := false
	for ci := range kw.Columns {
		if kw.Columns[ci].ID != columnID {
			continue
		}
		for hi := range kw.Columns[ci].Hooks {
			if kw.Columns[ci].Hooks[hi].ID == hookID {
				kw.Columns[ci].Hooks[hi].Enabled = req.Enabled
				found = true
				break
			}
		}
	}
	if !found {
		writeError(w, http.StatusNotFound, "trigger not found")
		return
	}
	updated, err := s.resources.UpdateKanbanWorkspace(r.Context(), p.User.ID, kw)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	one := []store.KanbanWorkspace{updated}
	s.populateKanbanWorkspaceMatches(r.Context(), p.User.ID, one)
	updated = one[0]
	if s.hub != nil {
		s.hub.Events().Publish(p.User.ID, "kanban_workspace.updated", updated)
	}
	writeJSON(w, http.StatusOK, map[string]any{"workspace": updated})
}

func (s *Server) handleDeleteKanbanWorkspaceTrigger(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	kwID := r.PathValue("id")
	columnID := strings.TrimSpace(r.PathValue("columnId"))
	hookID := strings.TrimSpace(r.PathValue("hookId"))

	kw, err := s.resources.GetKanbanWorkspace(r.Context(), p.User.ID, kwID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	found := false
	for ci := range kw.Columns {
		if kw.Columns[ci].ID != columnID {
			continue
		}
		nextHooks := make([]store.KanbanColumnHook, 0, len(kw.Columns[ci].Hooks))
		for _, h := range kw.Columns[ci].Hooks {
			if h.ID == hookID {
				found = true
				continue
			}
			nextHooks = append(nextHooks, h)
		}
		kw.Columns[ci].Hooks = nextHooks
	}
	if !found {
		writeError(w, http.StatusNotFound, "trigger not found")
		return
	}
	updated, err := s.resources.UpdateKanbanWorkspace(r.Context(), p.User.ID, kw)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	one := []store.KanbanWorkspace{updated}
	s.populateKanbanWorkspaceMatches(r.Context(), p.User.ID, one)
	updated = one[0]
	if s.hub != nil {
		s.hub.Events().Publish(p.User.ID, "kanban_workspace.updated", updated)
	}
	writeJSON(w, http.StatusOK, map[string]any{"workspace": updated})
}
