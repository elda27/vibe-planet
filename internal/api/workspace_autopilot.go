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
	ProjectID      string   `json:"project_id,omitempty"`
	Title          string   `json:"title,omitempty"`
	Description    string   `json:"description,omitempty"`
	Status         string   `json:"status,omitempty"`
	Priority       string   `json:"priority,omitempty"`
	Labels         []string `json:"labels,omitempty"`
	AddLabels      []string `json:"add_labels,omitempty"`
	RemoveLabels   []string `json:"remove_labels,omitempty"`
	AutomationNote string   `json:"automation_note,omitempty"`
	ParentTaskID   string   `json:"parent_task_id,omitempty"`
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
	openTasks []store.Task,
	userPrompt string,
) string {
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
			fmt.Fprintf(&b, "- %s (project_id: %s, path: %s)\n", p.Name, p.ID, p.RepoPath)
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

	if len(openTasks) > 0 {
		b.WriteString("\n現在のカンバンタスク（人との対話ボード・上位10件）:\n")
		limit := len(openTasks)
		if limit > 10 {
			limit = 10
		}
		for _, tk := range openTasks[:limit] {
			fmt.Fprintf(&b, "- task_id=%s status=%s priority=%s title=%q\n", tk.ID, tk.Status, tk.Priority, tk.Title)
		}
	}

	b.WriteString(`
あなたの役割:
- あなたは Workspace の自律オーケストレーターです。人が細かい設定をしなくても、やりたいことをチャットで受け取り、必要な自動化（定期スケジュール・カンバン連動トリガー・即時実行・人への確認タスク起票）を自動で組みます。
- カンバンは AI と人の対話用ボードです。人の承認・判断・確認が必要なときだけ status="in_review" や "needs_attention" にタスクを起票・更新してください。
- 自動化の設定変更・追加・削除・即時実行・カンバン操作を行うときは、通常の日本語/ユーザー言語での簡潔な返答に加えて、返答末尾に以下の fenced JSON ブロックを出力してください（サーバーが自動で解釈して即反映します）。
- provider / model は必ず上記の「人が許可したハーネス & モデル」の中から選んでください。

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
    {"type": "create_task", "task": {"project_id": "<project_id>", "title": "...", "description": "...", "status": "in_review", "priority": "high", "labels": ["..."], "automation_note": "..."}},
    {"type": "update_task", "task_id": "<task_id>", "task": {"status": "in_review", "automation_note": "..."}},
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

func (s *Server) processWorkspaceSessionActions(userID string, sess store.AgentSession) {
	if s.store == nil || s.resources == nil || strings.TrimSpace(sess.KanbanWorkspaceID) == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	events, err := s.store.ListSessionEvents(ctx, userID, sess.ID, 0, 200)
	if err != nil || len(events) == 0 {
		return
	}

	// Collect assistant_message text from the latest turn (after the most recent user_prompt).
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
			Text string `json:"text"`
		}
		if err := json.Unmarshal(events[i].Payload, &payload); err == nil && payload.Text != "" {
			if turnText.Len() > 0 {
				turnText.WriteByte('\n')
			}
			turnText.WriteString(payload.Text)
		}
	}

	actions, err := ExtractWorkspaceActions(turnText.String())
	if err != nil || len(actions) == 0 {
		return
	}

	results := s.executeWorkspaceActions(ctx, userID, sess.KanbanWorkspaceID, sess.SessionRole, actions)
	if len(results) == 0 {
		return
	}
	ev, aerr := s.store.AppendSessionEvent(ctx, userID, sess.ID, "workspace_actions", map[string]any{
		"workspace_id": sess.KanbanWorkspaceID,
		"results":      results,
	})
	if aerr == nil && s.hub != nil {
		s.hub.Events().Publish(userID, "session.event", ev)
	}
}

func (s *Server) executeWorkspaceActions(
	ctx context.Context,
	userID string,
	workspaceID string,
	sessionRole string,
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
			created, cerr := s.resources.CreateTask(ctx, userID, store.Task{
				ProjectID:      pid,
				Title:          strings.TrimSpace(act.Task.Title),
				Description:    strings.TrimSpace(act.Task.Description),
				Status:         st,
				Priority:       prio,
				Labels:         cleanStringList(act.Task.Labels, 32),
				TargetProvider: defaultProv,
				AutomationNote: store.SanitizeAutomationNote(act.Task.AutomationNote),
				ParentTaskID:   strings.TrimSpace(act.Task.ParentTaskID),
			})
			if cerr != nil {
				results = append(results, WorkspaceActionResult{Type: actType, Status: "error", Summary: "タスク起票に失敗しました", Detail: cerr.Error()})
				continue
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
			TargetProvider: spec.Provider,
			AgentStatus:    "running",
			AutomationNote: store.SanitizeAutomationNote("Workspace AI が自律実行中 (" + spec.Provider + ")"),
		}); err == nil {
			taskID = created.ID
			s.hub.Events().Publish(userID, "task.created", created)
		}
	}

	targetAgent, err := s.pickOnlineAgentForWorkspace(ctx, userID, "", proj)
	if err != nil {
		return
	}
	workDir := ""
	if proj != nil {
		workDir = strings.TrimSpace(proj.RepoPath)
	}
	if workDir == "" && len(targetAgent.AllowedRoots) > 0 {
		workDir = strings.TrimSpace(targetAgent.AllowedRoots[0])
	}
	title := strings.TrimSpace(spec.Title)
	if title == "" {
		title = fmt.Sprintf("[Auto] %s", kw.Name)
	}
	fullPrompt := appendAutonomousKanbanHint(spec.Prompt, kw, proj)
	_, _ = s.startAgentSessionEx(ctx, userID, agentSessionStartOpts{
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
}

func appendAutonomousKanbanHint(prompt string, kw store.KanbanWorkspace, proj *store.Project) string {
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
	b.WriteString("\n人の確認・承認・対応が必要な事項を見つけた場合のみ、MCP ツールまたは返答末尾の `vp-workspace-actions` ブロックでカンバンに起票/更新してください（正常・問題なしの場合は起票不要です）:\n")
	b.WriteString("```vp-workspace-actions\n")
	fmt.Fprintf(&b, "{\"actions\":[{\"type\":\"create_task\",\"task\":{\"project_id\":%q,\"title\":\"...\",\"description\":\"...\",\"status\":\"in_review\",\"priority\":\"high\",\"automation_note\":\"...\"}}]}\n", pid)
	b.WriteString("```\n")
	return b.String()
}

func (s *Server) pickOnlineAgentForWorkspace(ctx context.Context, userID, requestedAgentID string, primaryProj *store.Project) (store.Agent, error) {
	if s.resources == nil {
		return store.Agent{}, hub.ErrAgentOffline
	}
	agentID := strings.TrimSpace(requestedAgentID)
	if agentID == "" && primaryProj != nil {
		agentID = strings.TrimSpace(primaryProj.AgentID)
	}
	if agentID != "" {
		ag, err := s.resources.GetAgent(ctx, userID, agentID)
		if err != nil {
			return store.Agent{}, err
		}
		if ag.Status == "revoked" || (s.hub != nil && !s.hub.IsOnline(userID, ag.ID)) {
			return store.Agent{}, hub.ErrAgentOffline
		}
		return ag, nil
	}
	agents, err := s.resources.ListAgents(ctx, userID)
	if err != nil {
		return store.Agent{}, err
	}
	for _, a := range agents {
		if a.Status != "revoked" && (s.hub == nil || s.hub.IsOnline(userID, a.ID)) {
			return a, nil
		}
	}
	return store.Agent{}, hub.ErrAgentOffline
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

	// Load open Kanban tasks scoped to this workspace for context
	allTasks, _ := s.resources.ListTasks(r.Context(), p.User.ID, "", "")
	matchedIDSet := make(map[string]bool, len(matchedProjects))
	for _, mp := range matchedProjects {
		matchedIDSet[mp.ID] = true
	}
	openTasks := make([]store.Task, 0)
	for _, tk := range allTasks {
		if !matchedIDSet[tk.ProjectID] {
			continue
		}
		if tk.Status == "done" || tk.Status == "completed" || tk.Status == "resolved" || tk.Status == "cancelled" {
			continue
		}
		openTasks = append(openTasks, tk)
	}

	effectivePrompt := buildWorkspaceChatPrompt(kw, matchedProjects, openTasks, req.Prompt)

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
		ExistingSessionID: kw.ChatSessionID,
	}
	if primaryProj != nil {
		launchInput.WorkDir = strings.TrimSpace(primaryProj.RepoPath)
		if launchInput.AgentID == "" {
			launchInput.AgentID = strings.TrimSpace(primaryProj.AgentID)
		}
	}

	var sess store.AgentSession
	if s.workspaceChatLauncher != nil {
		sess, err = s.workspaceChatLauncher(r.Context(), p.User.ID, kw, launchInput)
	} else {
		sess, err = s.launchWorkspaceChatSession(r.Context(), p.User.ID, kw, primaryProj, launchInput)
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

func (s *Server) launchWorkspaceChatSession(
	ctx context.Context,
	userID string,
	kw store.KanbanWorkspace,
	primaryProj *store.Project,
	in workspaceChatLaunchInput,
) (store.AgentSession, error) {
	if s.store == nil || s.hub == nil {
		return store.AgentSession{}, fmt.Errorf("store or hub unavailable")
	}

	// Reuse active chat session if requested and compatible with the chosen provider/agent
	if !in.NewSession && strings.TrimSpace(in.ExistingSessionID) != "" {
		if existing, gerr := s.store.GetAgentSession(ctx, userID, in.ExistingSessionID); gerr == nil {
			sameProvider := strings.EqualFold(existing.Provider, in.Provider)
			agentMatches := in.AgentID == "" || existing.AgentID == in.AgentID
			if sameProvider && agentMatches && s.hub.IsOnline(userID, existing.AgentID) {
				return s.continueWorkspaceChatSession(ctx, userID, existing, in)
			}
		}
	}

	targetAgent, err := s.pickOnlineAgentForWorkspace(ctx, userID, in.AgentID, primaryProj)
	if err != nil {
		return store.AgentSession{}, err
	}
	workDir := strings.TrimSpace(in.WorkDir)
	if workDir == "" && len(targetAgent.AllowedRoots) > 0 {
		workDir = strings.TrimSpace(targetAgent.AllowedRoots[0])
	}
	title := fmt.Sprintf("[Workspace] %s", kw.Name)
	return s.startAgentSessionEx(ctx, userID, agentSessionStartOpts{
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
