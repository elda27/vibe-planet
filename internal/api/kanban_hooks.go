package api

import (
	"context"
	"fmt"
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
	maxHooksPerColumn   = 10
	maxHookPromptLen    = 4000
	maxHookCascadeDepth = 3
	maxHookCooldownSec  = 86400
)

var (
	reKanbanHookID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

	validKanbanHookActions = map[string]bool{
		"launch_review": true,
		"launch_agent":  true,
		"update_task":   true,
	}

	validKanbanHookProviders = map[string]bool{
		"":         true,
		"shell":    true,
		"claude":   true,
		"codex":    true,
		"opencode": true,
		"agy":      true,
		"copilot":  true,
	}
)

type hookRunStore interface {
	CreateKanbanHookRun(ctx context.Context, userID string, run store.KanbanHookRun) (store.KanbanHookRun, error)
	UpdateKanbanHookRun(ctx context.Context, userID string, run store.KanbanHookRun) (store.KanbanHookRun, error)
	FinishKanbanHookRunsBySession(ctx context.Context, userID, sessionID, status, summary, errMsg string) ([]store.KanbanHookRun, error)
	ListTaskHookRuns(ctx context.Context, userID, taskID string, limit int) ([]store.KanbanHookRun, error)
	HasRecentHookRun(ctx context.Context, userID, taskID, workspaceID, columnID, hookID string, within time.Duration) (bool, error)
}

var _ hookRunStore = (*store.Store)(nil)

type hookSessionLauncher func(ctx context.Context, userID string, task store.Task, proj store.Project, hook store.KanbanColumnHook, prompt string) (sessionID string, summary string, err error)

type hookDispatchOptions struct {
	Source  string // "api" | "hub" | "mcp" | "github_sync" | "hook"
	Depth   int
	Visited map[string]bool
}

func (s *Server) sanitizeKanbanColumnsForUser(ctx context.Context, userID string, cols []store.KanbanColumnConfig) ([]store.KanbanColumnConfig, error) {
	base, err := sanitizeKanbanColumns(cols)
	if err != nil {
		return nil, err
	}
	rawByID := make(map[string]store.KanbanColumnConfig, len(cols))
	for _, c := range cols {
		id := strings.TrimSpace(c.ID)
		if id != "" {
			if _, exists := rawByID[id]; !exists {
				rawByID[id] = c
			}
		}
	}
	for i := range base {
		rawCol := rawByID[base[i].ID]
		hooks, herr := s.sanitizeKanbanColumnHooks(ctx, userID, rawCol.Hooks)
		if herr != nil {
			return nil, fmt.Errorf("invalid hooks for column %q: %w", base[i].Label, herr)
		}
		base[i].Hooks = hooks
	}
	return base, nil
}

func (s *Server) sanitizeKanbanColumnHooks(ctx context.Context, userID string, hooks []store.KanbanColumnHook) ([]store.KanbanColumnHook, error) {
	if len(hooks) == 0 {
		return nil, nil
	}
	if len(hooks) > maxHooksPerColumn {
		return nil, fmt.Errorf("maximum %d hooks allowed per column", maxHooksPerColumn)
	}
	seen := make(map[string]bool, len(hooks))
	out := make([]store.KanbanColumnHook, 0, len(hooks))
	for i, h := range hooks {
		id := strings.TrimSpace(h.ID)
		if id == "" {
			id = fmt.Sprintf("hook_%d", i+1)
		}
		if !reKanbanHookID.MatchString(id) {
			return nil, fmt.Errorf("invalid hook id %q", id)
		}
		if seen[id] {
			return nil, fmt.Errorf("duplicate hook id %q", id)
		}
		seen[id] = true

		action := strings.ToLower(strings.TrimSpace(h.Action))
		if !validKanbanHookActions[action] {
			return nil, fmt.Errorf("unsupported hook action %q", h.Action)
		}

		name := strings.TrimSpace(h.Name)
		if name == "" {
			name = defaultHookName(action)
		}
		if len(name) > 120 {
			name = name[:120]
		}

		provider := strings.ToLower(strings.TrimSpace(h.Provider))
		if !validKanbanHookProviders[provider] {
			return nil, fmt.Errorf("unsupported hook provider %q", h.Provider)
		}

		agentID := strings.TrimSpace(h.AgentID)
		if agentID != "" && s.resources != nil {
			if _, err := s.resources.GetAgent(ctx, userID, agentID); err != nil {
				return nil, fmt.Errorf("agent not found")
			}
		}

		prompt := strings.TrimSpace(h.Prompt)
		if len(prompt) > maxHookPromptLen {
			return nil, fmt.Errorf("hook prompt exceeds maximum length of %d characters", maxHookPromptLen)
		}

		setStatus := strings.TrimSpace(h.SetStatus)
		if setStatus != "" && !store.IsValidTaskStatus(setStatus) {
			return nil, fmt.Errorf("invalid hook set_status %q", setStatus)
		}

		cooldown := h.CooldownSec
		if cooldown < 0 {
			cooldown = 0
		}
		if cooldown > maxHookCooldownSec {
			cooldown = maxHookCooldownSec
		}

		out = append(out, store.KanbanColumnHook{
			ID:                id,
			Name:              name,
			Enabled:           h.Enabled,
			Action:            action,
			Provider:          provider,
			Model:             strings.TrimSpace(h.Model),
			ReasoningEffort:   hub.NormalizeEffortValue(h.ReasoningEffort),
			AgentID:           agentID,
			Prompt:            prompt,
			RequirePermission: h.RequirePermission,
			ReuseWorkspace:    h.ReuseWorkspace,
			AddLabels:         cleanStringList(h.AddLabels, 20),
			RemoveLabels:      cleanStringList(h.RemoveLabels, 20),
			SetStatus:         setStatus,
			SetAutomationNote: store.SanitizeAutomationNote(h.SetAutomationNote),
			CooldownSec:       cooldown,
			TriggerOnSync:     h.TriggerOnSync,
		})
	}
	return out, nil
}

func defaultHookName(action string) string {
	switch action {
	case "launch_review":
		return "自動コードレビュー"
	case "launch_agent":
		return "エージェント自動実行"
	case "update_task":
		return "タスク自動更新"
	default:
		return action
	}
}

func cleanStringList(items []string, limit int) []string {
	if len(items) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(items))
	out := make([]string, 0, len(items))
	for _, raw := range items {
		s := strings.TrimSpace(raw)
		if s == "" || seen[strings.ToLower(s)] {
			continue
		}
		seen[strings.ToLower(s)] = true
		out = append(out, s)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func taskMatchesKanbanColumn(col store.KanbanColumnConfig, task store.Task, proj store.Project) bool {
	celExpr := strings.TrimSpace(col.CEL)
	if celExpr != "" {
		ok, err := kanban.EvalCEL(celExpr, buildTaskIssueContext(task, proj))
		return err == nil && ok
	}
	return strings.TrimSpace(task.Status) == strings.TrimSpace(col.ID)
}

func renderHookPrompt(template string, task store.Task, proj store.Project, ws store.KanbanWorkspace, col store.KanbanColumnConfig, action string) string {
	tmpl := strings.TrimSpace(template)
	if tmpl == "" {
		switch action {
		case "launch_review":
			tmpl = "以下のタスクについて現在のワークツリーの差分 (git diff) と設定された完了条件を照合してレビューし、問題点・バグ・セキュリティリスク・改善案を簡潔に報告してください。\n完了条件をすべて満たしており人の追加承認が不要であればタスク (task_id: {{task.id}}) の status を \"done\" に更新し、スコープ外の残件・追加改善があれば元タスクを抱え込まず別タスク（parent_task_id: {{task.id}}, labels: [\"route:followup\"]）として起票してください。\n完了条件が未達・人の確認や修正が必要な場合のみ status を \"in_review\"（重大な異常時は \"needs_attention\"）のまま所見を記録してください。\n\nタスクID: {{task.id}}\nタスク: {{task.title}}\n説明:\n{{task.description}}"
		default:
			tmpl = "Task (task_id: {{task.id}}): {{task.title}}\n\n{{task.description}}\n\n最初にこのタスクの完了条件 (completion_criteria) を明確に設定（未設定の場合）してから着手してください。完了条件をすべて満たし人の追加確認が不要であれば status を \"done\" に更新し、スコープ外の残件や後続作業は別タスク（parent_task_id: {{task.id}}, labels: [\"route:followup\"]）で起票してください。人の確認・承認が必要な場合のみ \"in_review\"、異常時は \"needs_attention\" にしてください。"
		}
	}
	replacer := strings.NewReplacer(
		"{{task.id}}", task.ID,
		"{{task.title}}", task.Title,
		"{{task.description}}", task.Description,
		"{{task.status}}", task.Status,
		"{{task.priority}}", task.Priority,
		"{{task.labels}}", strings.Join(task.Labels, ", "),
		"{{project.name}}", proj.Name,
		"{{project.repo_path}}", proj.RepoPath,
		"{{column.id}}", col.ID,
		"{{column.label}}", col.Label,
		"{{workspace.name}}", ws.Name,
	)
	return strings.TrimSpace(replacer.Replace(tmpl))
}

func (s *Server) triggerKanbanColumnHooks(userID string, before *store.Task, after store.Task, opts hookDispatchOptions) {
	if s.resources == nil || strings.TrimSpace(userID) == "" || strings.TrimSpace(after.ID) == "" {
		return
	}
	if s.syncHooks {
		s.dispatchKanbanColumnHooks(context.Background(), userID, before, after, opts)
		return
	}
	var beforeCopy *store.Task
	if before != nil {
		cp := *before
		beforeCopy = &cp
	}
	afterCopy := after
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		s.dispatchKanbanColumnHooks(ctx, userID, beforeCopy, afterCopy, opts)
	}()
}

func (s *Server) dispatchKanbanColumnHooks(ctx context.Context, userID string, before *store.Task, after store.Task, opts hookDispatchOptions) {
	if s.resources == nil {
		return
	}
	workspaces, err := s.resources.ListKanbanWorkspaces(ctx, userID)
	if err != nil || len(workspaces) == 0 {
		return
	}
	hasAnyHook := false
	for _, kw := range workspaces {
		for _, col := range kw.Columns {
			for _, h := range col.Hooks {
				if h.Enabled {
					hasAnyHook = true
					break
				}
			}
			if hasAnyHook {
				break
			}
		}
		if hasAnyHook {
			break
		}
	}
	if !hasAnyHook {
		return
	}

	projects, err := s.resources.ListProjects(ctx, userID)
	if err != nil {
		return
	}
	agents, _ := s.resources.ListAgents(ctx, userID)

	var taskProj store.Project
	foundProj := false
	for _, p := range projects {
		if p.ID == after.ProjectID {
			taskProj = p
			foundProj = true
			break
		}
	}
	if !foundProj {
		return
	}

	visited := make(map[string]bool, len(opts.Visited))
	for k, v := range opts.Visited {
		visited[k] = v
	}

	for _, kw := range workspaces {
		matchedProjects := resolveWorkspaceProjects(kw, projects, agents)
		inScope := false
		for _, mp := range matchedProjects {
			if mp.ID == after.ProjectID {
				inScope = true
				break
			}
		}
		if !inScope {
			continue
		}
		if strings.TrimSpace(kw.FilterCEL) != "" {
			ok, evalErr := kanban.EvalCEL(kw.FilterCEL, buildTaskIssueContext(after, taskProj))
			if evalErr != nil || !ok {
				continue
			}
		}

		for _, col := range kw.Columns {
			if len(col.Hooks) == 0 {
				continue
			}
			wasInCol := before != nil && taskMatchesKanbanColumn(col, *before, taskProj)
			isInCol := taskMatchesKanbanColumn(col, after, taskProj)
			if wasInCol || !isInCol {
				continue
			}

			for _, h := range col.Hooks {
				if !h.Enabled {
					continue
				}
				if opts.Source == "github_sync" && !h.TriggerOnSync {
					continue
				}

				visitKey := kw.ID + ":" + col.ID + ":" + h.ID + ":" + after.ID
				if visited[visitKey] {
					s.recordSkippedHookRun(ctx, userID, kw, col, h, after.ID, "同一連鎖内で再入したためスキップ")
					continue
				}
				if opts.Depth >= maxHookCascadeDepth {
					s.recordSkippedHookRun(ctx, userID, kw, col, h, after.ID, fmt.Sprintf("最大連鎖深度 (%d) に達したため停止", maxHookCascadeDepth))
					continue
				}

				if h.CooldownSec > 0 && s.hookRuns != nil {
					recent, rerr := s.hookRuns.HasRecentHookRun(ctx, userID, after.ID, kw.ID, col.ID, h.ID, time.Duration(h.CooldownSec)*time.Second)
					if rerr == nil && recent {
						s.recordSkippedHookRun(ctx, userID, kw, col, h, after.ID, fmt.Sprintf("クールダウン (%d秒) 中のためスキップ", h.CooldownSec))
						continue
					}
				}

				nextVisited := make(map[string]bool, len(visited)+1)
				for k, v := range visited {
					nextVisited[k] = v
				}
				nextVisited[visitKey] = true

				s.executeKanbanColumnHook(ctx, userID, kw, col, h, after, taskProj, opts.Depth, nextVisited)
			}
		}
	}
}

func (s *Server) recordSkippedHookRun(ctx context.Context, userID string, kw store.KanbanWorkspace, col store.KanbanColumnConfig, hook store.KanbanColumnHook, taskID, reason string) {
	if s.hookRuns == nil {
		return
	}
	now := time.Now().UTC()
	run, err := s.hookRuns.CreateKanbanHookRun(ctx, userID, store.KanbanHookRun{
		ID:            uuid.NewString(),
		WorkspaceID:   kw.ID,
		WorkspaceName: kw.Name,
		ColumnID:      col.ID,
		ColumnLabel:   col.Label,
		HookID:        hook.ID,
		HookName:      hook.Name,
		TaskID:        taskID,
		Action:        hook.Action,
		Status:        "skipped",
		Summary:       reason,
		FinishedAt:    &now,
	})
	if err == nil && s.hub != nil {
		s.hub.Events().Publish(userID, "hook.run", run)
	}
}

func (s *Server) executeKanbanColumnHook(
	ctx context.Context,
	userID string,
	kw store.KanbanWorkspace,
	col store.KanbanColumnConfig,
	hook store.KanbanColumnHook,
	task store.Task,
	proj store.Project,
	depth int,
	visited map[string]bool,
) {
	run := store.KanbanHookRun{
		ID:            uuid.NewString(),
		WorkspaceID:   kw.ID,
		WorkspaceName: kw.Name,
		ColumnID:      col.ID,
		ColumnLabel:   col.Label,
		HookID:        hook.ID,
		HookName:      hook.Name,
		TaskID:        task.ID,
		Action:        hook.Action,
		Status:        "running",
	}
	if s.hookRuns != nil {
		if created, err := s.hookRuns.CreateKanbanHookRun(ctx, userID, run); err == nil {
			run = created
			if s.hub != nil {
				s.hub.Events().Publish(userID, "hook.run", run)
			}
		}
	}

	s.recordAudit(ctx, userID, "hook", "kanban.hook."+hook.Action, "task", task.ID, "", map[string]any{
		"workspace_id": kw.ID,
		"column_id":    col.ID,
		"hook_id":      hook.ID,
		"hook_name":    hook.Name,
	})

	finish := func(status, sessionID, summary, errMsg string) {
		now := time.Now().UTC()
		run.Status = status
		run.SessionID = sessionID
		run.Summary = summary
		run.ErrorMessage = errMsg
		run.FinishedAt = &now
		if s.hookRuns != nil {
			_, _ = s.hookRuns.UpdateKanbanHookRun(ctx, userID, run)
		}
		if s.hub != nil {
			s.hub.Events().Publish(userID, "hook.run", run)
		}
	}

	switch hook.Action {
	case "launch_review", "launch_agent":
		prompt := renderHookPrompt(hook.Prompt, task, proj, kw, col, hook.Action)
		launcher := s.hookLauncher
		if launcher == nil {
			launcher = s.launchTaskSessionForHook
		}
		sessID, summary, err := launcher(ctx, userID, task, proj, hook, prompt)
		if err != nil {
			finish("failed", sessID, "", err.Error())
			return
		}
		if summary == "" {
			if hook.Action == "launch_review" {
				summary = "自動レビューセッションを起動しました"
			} else {
				summary = "エージェントセッションを起動しました"
			}
		}
		run.Status = "running"
		run.SessionID = sessID
		run.Summary = summary
		run.ErrorMessage = ""
		run.FinishedAt = nil
		if s.hookRuns != nil {
			_, _ = s.hookRuns.UpdateKanbanHookRun(ctx, userID, run)
		}
		if s.hub != nil {
			s.hub.Events().Publish(userID, "hook.run", run)
		}

	case "update_task":
		cur, err := s.resources.GetTask(ctx, userID, task.ID)
		if err != nil {
			finish("failed", "", "", err.Error())
			return
		}
		before := cur
		changed := false

		// Apply label additions & removals
		if len(hook.AddLabels) > 0 || len(hook.RemoveLabels) > 0 {
			removeSet := make(map[string]bool, len(hook.RemoveLabels))
			for _, rl := range hook.RemoveLabels {
				removeSet[strings.ToLower(strings.TrimSpace(rl))] = true
			}
			seen := make(map[string]bool)
			nextLabels := make([]string, 0, len(cur.Labels)+len(hook.AddLabels))
			for _, existing := range cur.Labels {
				key := strings.ToLower(strings.TrimSpace(existing))
				if removeSet[key] || seen[key] {
					changed = true
					continue
				}
				seen[key] = true
				nextLabels = append(nextLabels, existing)
			}
			for _, al := range hook.AddLabels {
				key := strings.ToLower(strings.TrimSpace(al))
				if key != "" && !seen[key] && !removeSet[key] {
					seen[key] = true
					nextLabels = append(nextLabels, strings.TrimSpace(al))
					changed = true
				}
			}
			cur.Labels = nextLabels
		}

		if hook.SetStatus != "" && store.IsValidTaskStatus(hook.SetStatus) && cur.Status != hook.SetStatus {
			cur.Status = hook.SetStatus
			changed = true
		}
		if hook.SetAutomationNote != "" && cur.AutomationNote != hook.SetAutomationNote {
			cur.AutomationNote = hook.SetAutomationNote
			changed = true
		}

		if !changed {
			finish("succeeded", "", "変更なし（既に条件を満たしています）", "")
			return
		}

		updated, err := s.resources.UpdateTask(ctx, userID, cur)
		if err != nil {
			finish("failed", "", "", err.Error())
			return
		}
		if s.hub != nil {
			s.hub.Events().Publish(userID, "task.updated", updated)
		}
		finish("succeeded", "", "タスクを自動更新しました", "")

		// Propagate downstream column hooks with incremented depth and visited set
		s.dispatchKanbanColumnHooks(ctx, userID, &before, updated, hookDispatchOptions{
			Source:  "hook",
			Depth:   depth + 1,
			Visited: visited,
		})
	default:
		finish("failed", "", "", "unsupported hook action")
	}
}

func resolveHookTargetAgentID(proj store.Project, task store.Task, hook store.KanbanColumnHook) (string, error) {
	projAgentID := strings.TrimSpace(proj.AgentID)
	hookAgentID := strings.TrimSpace(hook.AgentID)
	taskAgentID := strings.TrimSpace(task.TargetAgentID)

	if projAgentID != "" {
		if hookAgentID != "" && hookAgentID != projAgentID {
			return "", fmt.Errorf("project %q is assigned to agent %s, which conflicts with hook agent %s", proj.Name, projAgentID, hookAgentID)
		}
		return projAgentID, nil
	}
	return firstNonEmpty(hookAgentID, taskAgentID), nil
}

func buildHookSessionStartOpts(ws store.Workspace, task store.Task, hook store.KanbanColumnHook, provider, sessionTitle, prompt string) agentSessionStartOpts {
	return agentSessionStartOpts{
		WorkspaceID:       ws.ID,
		ProjectID:         ws.ProjectID,
		SessionRole:       "kanban_hook",
		AgentID:           ws.AgentID,
		WorkDir:           ws.WorktreePath,
		TaskID:            task.ID,
		Provider:          provider,
		Model:             hook.Model,
		ReasoningEffort:   hub.NormalizeEffortValue(hook.ReasoningEffort),
		Title:             sessionTitle,
		DisplayPrompt:     prompt,
		EffectivePrompt:   prompt,
		RequirePermission: hook.RequirePermission,
	}
}

func (s *Server) launchTaskSessionForHook(ctx context.Context, userID string, task store.Task, proj store.Project, hook store.KanbanColumnHook, prompt string) (string, string, error) {
	if s.store == nil {
		return "", "", fmt.Errorf("store unavailable for hook session launch")
	}
	agentID, err := resolveHookTargetAgentID(proj, task, hook)
	if err != nil {
		return "", "", err
	}
	provider := firstNonEmpty(hook.Provider, task.TargetProvider, proj.DefaultProvider, "shell")

	var ws store.Workspace
	reuse := hook.ReuseWorkspace || hook.Action == "launch_review"
	if reuse && strings.TrimSpace(task.ActiveWorkspaceID) != "" {
		if existingWS, gerr := s.store.GetWorkspace(ctx, userID, task.ActiveWorkspaceID); gerr == nil {
			if agentID == "" || existingWS.AgentID == agentID {
				ws = existingWS
			}
		}
	}
	if ws.ID == "" {
		branch := fmt.Sprintf("task/%s", task.ID[:min(8, len(task.ID))])
		if hook.Action == "launch_review" {
			branch = fmt.Sprintf("review/%s", task.ID[:min(8, len(task.ID))])
		}
		ws, err = s.provisionWorkspace(ctx, userID, proj, agentID, "Hook: "+task.Title, branch)
		if err != nil {
			return "", "", err
		}
	}

	sessionTitle := task.Title
	if hook.Action == "launch_review" {
		sessionTitle = "[Auto Review] " + task.Title
	} else if hook.Name != "" {
		sessionTitle = "[" + hook.Name + "] " + task.Title
	}

	startOpts := buildHookSessionStartOpts(ws, task, hook, provider, sessionTitle, prompt)
	startOpts.EffectivePrompt = buildTaskAttemptEffectivePrompt(task, provider, prompt)
	sess, err := s.startAgentSessionEx(ctx, userID, startOpts)
	if err != nil {
		task.AgentStatus = "failed"
		task.AutomationNote = store.SanitizeAutomationNote("Hook「" + hook.Name + "」起動に失敗: " + err.Error())
		if task.Status != "done" && task.Status != "completed" && task.Status != "resolved" && task.Status != "cancelled" {
			task.Status = "needs_attention"
		}
		if updatedTask, uerr := s.store.UpdateTask(ctx, userID, task); uerr == nil && s.hub != nil {
			s.hub.Events().Publish(userID, "task.updated", updatedTask)
		}
		return sess.ID, "", err
	}

	_, _ = s.store.CreateTaskAttempt(ctx, userID, store.TaskAttempt{
		TaskID:      task.ID,
		WorkspaceID: ws.ID,
		SessionID:   sess.ID,
		AgentID:     ws.AgentID,
		Provider:    provider,
		Branch:      ws.Branch,
		Status:      "running",
		Summary:     "Hook: " + hook.Name,
	})

	task.ActiveWorkspaceID = ws.ID
	task.ActiveSessionID = sess.ID
	task.TargetAgentID = ws.AgentID
	task.AgentStatus = "running"
	if hook.Action == "launch_review" {
		task.AutomationNote = store.SanitizeAutomationNote("自動レビュー実行中 (" + provider + ")")
	} else {
		task.Status = "in_progress"
		task.AutomationNote = store.SanitizeAutomationNote("Hook「" + hook.Name + "」で自動実行中 (" + provider + ")")
	}
	if updatedTask, uerr := s.store.UpdateTask(ctx, userID, task); uerr == nil && s.hub != nil {
		s.hub.Events().Publish(userID, "task.updated", updatedTask)
	}

	return sess.ID, fmt.Sprintf("Provider %s でセッションを起動しました", provider), nil
}

func (s *Server) handleListTaskHookRuns(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	taskID := r.PathValue("id")
	if _, err := s.resources.GetTask(r.Context(), p.User.ID, taskID); err != nil {
		handleStoreErr(w, err)
		return
	}
	if s.hookRuns == nil {
		writeJSON(w, http.StatusOK, map[string]any{"runs": []store.KanbanHookRun{}})
		return
	}
	runs, err := s.hookRuns.ListTaskHookRuns(r.Context(), p.User.ID, taskID, 30)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}
