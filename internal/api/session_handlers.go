package api

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/store"
)

// Multi-Provider Coding Agent Sessions

func (s *Server) handleListSessionsAPI(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if taskID := strings.TrimSpace(r.URL.Query().Get("task_id")); taskID != "" {
		items, err := s.store.ListAgentSessionsByTask(r.Context(), p.User.ID, taskID)
		if err != nil {
			handleStoreErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"sessions": items})
		return
	}
	items, err := s.store.ListAgentSessions(r.Context(), p.User.ID, r.URL.Query().Get("workspace_id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": items})
}

func buildAttachmentEventMeta(atts []hub.SessionAttachment) ([]map[string]any, error) {
	if len(atts) == 0 {
		return nil, nil
	}
	if len(atts) > 6 {
		return nil, fmt.Errorf("too many attachments (max 6)")
	}
	meta := make([]map[string]any, 0, len(atts))
	for i, a := range atts {
		if len(a.DataB64) > 14*1024*1024 { // ~10 MiB decoded
			return nil, fmt.Errorf("attachment %q exceeds 10 MiB limit", a.Name)
		}
		name := strings.TrimSpace(a.Name)
		if name == "" {
			name = fmt.Sprintf("attachment-%d", i+1)
		}
		mime := strings.TrimSpace(a.MimeType)
		if mime == "" {
			mime = "application/octet-stream"
		}
		approxBytes := (len(a.DataB64) * 3) / 4
		item := map[string]any{
			"name":      name,
			"mime_type": mime,
			"size":      approxBytes,
		}
		// Embed lightweight inline preview ONLY for safe allowlisted raster image MIME types up to ~300 KB
		mimeLower := strings.ToLower(mime)
		if (mimeLower == "image/png" || mimeLower == "image/jpeg" || mimeLower == "image/gif" || mimeLower == "image/webp") && len(a.DataB64) <= 420*1024 {
			if decoded, decErr := base64.StdEncoding.DecodeString(a.DataB64); decErr == nil && len(decoded) > 0 {
				item["preview_url"] = "data:" + mimeLower + ";base64," + base64.StdEncoding.EncodeToString(decoded)
			}
		}
		meta = append(meta, item)
	}
	return meta, nil
}

func (s *Server) startCodingSession(ctx context.Context, userID string, ws store.Workspace, taskID, provider, model, reasoningEffort, title, prompt string, requirePerm bool) (store.AgentSession, error) {
	return s.startAgentSessionEx(ctx, userID, agentSessionStartOpts{
		WorkspaceID:       ws.ID,
		ProjectID:         ws.ProjectID,
		AgentID:           ws.AgentID,
		WorkDir:           ws.WorktreePath,
		TaskID:            taskID,
		Provider:          provider,
		Model:             model,
		ReasoningEffort:   reasoningEffort,
		Title:             title,
		DisplayPrompt:     prompt,
		EffectivePrompt:   prompt,
		RequirePermission: requirePerm,
	})
}

type agentSessionStartOpts struct {
	WorkspaceID       string
	ProjectID         string
	KanbanWorkspaceID string
	SessionRole       string
	AgentID           string
	WorkDir           string
	TaskID            string
	ExternalSessionID string
	PermissionMode    string
	Provider          string
	Model             string
	ReasoningEffort   string
	Title             string
	DisplayPrompt     string
	EffectivePrompt   string
	Attachments       []hub.SessionAttachment
	RequirePermission bool
}

type sessionProjectBinding struct {
	ProvisionWorkspace bool
	ProjectID          string
	AgentID            string
	WorkDir            string
	Provider           string
}

func resolveSessionProjectBinding(
	proj *store.Project,
	reqAgentID string,
	reqWorkDir string,
	reqProvider string,
	reqProvisionWorkspace bool,
	reqBranch string,
	reqCreateWorktree bool,
) (sessionProjectBinding, error) {
	res := sessionProjectBinding{
		AgentID:  strings.TrimSpace(reqAgentID),
		WorkDir:  strings.TrimSpace(reqWorkDir),
		Provider: strings.TrimSpace(reqProvider),
	}
	if proj == nil {
		return res, nil
	}
	projAgentID := strings.TrimSpace(proj.AgentID)
	if projAgentID != "" && res.AgentID != "" && projAgentID != res.AgentID {
		return sessionProjectBinding{}, fmt.Errorf("project %q is assigned to agent %s and cannot be opened on agent %s", proj.Name, projAgentID, res.AgentID)
	}
	res.ProjectID = strings.TrimSpace(proj.ID)
	if res.AgentID == "" {
		res.AgentID = projAgentID
	}
	if res.WorkDir == "" {
		res.WorkDir = strings.TrimSpace(proj.RepoPath)
	}
	if res.Provider == "" {
		res.Provider = strings.TrimSpace(proj.DefaultProvider)
	}
	// Only provision a managed git-worktree Workspace when explicitly requested
	// (or for legacy branch-only requests without create_worktree/work_dir).
	if reqProvisionWorkspace || (strings.TrimSpace(reqBranch) != "" && !reqCreateWorktree && strings.TrimSpace(reqWorkDir) == "") {
		res.ProvisionWorkspace = true
	}
	return res, nil
}

func (s *Server) isAgentOnline(userID, agentID string) bool {
	if s.isAgentOnlineFn != nil {
		return s.isAgentOnlineFn(userID, agentID)
	}
	return s.hub != nil && s.hub.IsOnline(userID, agentID)
}

func (s *Server) checkAgentDirExists(ctx context.Context, userID, agentID, dir string) bool {
	if s.dirExistsFn != nil {
		return s.dirExistsFn(userID, agentID, dir)
	}
	return s.probeAgentDirExists(ctx, userID, agentID, dir)
}

func validateSessionPromptWorkDir(
	agentID string,
	agentName string,
	workDir string,
	externalSessionID string,
	dirExists func(agentID, dir string) bool,
) error {
	if strings.TrimSpace(externalSessionID) != "" {
		return nil
	}
	wd := strings.TrimSpace(workDir)
	if wd == "" || dirExists == nil {
		return nil
	}
	if !dirExists(agentID, wd) {
		return fmt.Errorf("directory %q does not exist on agent %s", wd, firstNonEmpty(strings.TrimSpace(agentName), agentID))
	}
	return nil
}

func resolveDirectSessionTargetAgent(
	requestedAgentID string,
	requestedWorkDir string,
	isExternalResume bool,
	agents []store.Agent,
	isOnline func(string) bool,
	dirExists func(agentID, dir string) bool,
) (store.Agent, error) {
	reqAgentID := strings.TrimSpace(requestedAgentID)
	reqWorkDir := strings.TrimSpace(requestedWorkDir)
	onlineCheck := func(id string) bool {
		return isOnline != nil && isOnline(id)
	}

	if reqAgentID != "" {
		var target store.Agent
		for _, a := range agents {
			if a.ID == reqAgentID {
				target = a
				break
			}
		}
		if target.ID == "" {
			return store.Agent{}, store.ErrNotFound
		}
		if target.Status == "revoked" || !onlineCheck(target.ID) {
			return store.Agent{}, hub.ErrAgentOffline
		}
		if !isExternalResume && reqWorkDir != "" && dirExists != nil && !dirExists(target.ID, reqWorkDir) {
			return store.Agent{}, fmt.Errorf("directory %q does not exist on agent %s", reqWorkDir, firstNonEmpty(target.Name, target.ID))
		}
		return target, nil
	}

	online := make([]store.Agent, 0, len(agents))
	for _, a := range agents {
		if a.Status != "revoked" && onlineCheck(a.ID) {
			online = append(online, a)
		}
	}
	if len(online) == 0 {
		return store.Agent{}, hub.ErrAgentOffline
	}
	if !isExternalResume && reqWorkDir != "" && dirExists != nil {
		for _, a := range online {
			if dirExists(a.ID, reqWorkDir) {
				return a, nil
			}
		}
		return store.Agent{}, fmt.Errorf("directory %q does not exist on any online agent", reqWorkDir)
	}
	return online[0], nil
}

func (s *Server) startAgentSession(ctx context.Context, userID, workspaceID, agentID, workDir, taskID, externalSessionID, permissionMode, provider, model, reasoningEffort, title, prompt string, attachments []hub.SessionAttachment, requirePerm bool) (store.AgentSession, error) {
	return s.startAgentSessionEx(ctx, userID, agentSessionStartOpts{
		WorkspaceID:       workspaceID,
		AgentID:           agentID,
		WorkDir:           workDir,
		TaskID:            taskID,
		ExternalSessionID: externalSessionID,
		PermissionMode:    permissionMode,
		Provider:          provider,
		Model:             model,
		ReasoningEffort:   reasoningEffort,
		Title:             title,
		DisplayPrompt:     prompt,
		EffectivePrompt:   prompt,
		Attachments:       attachments,
		RequirePermission: requirePerm,
	})
}

func (s *Server) startAgentSessionEx(ctx context.Context, userID string, opts agentSessionStartOpts) (store.AgentSession, error) {
	provider := opts.Provider
	if provider == "" {
		provider = "shell"
	}
	displayPrompt := opts.DisplayPrompt
	effectivePrompt := opts.EffectivePrompt
	if effectivePrompt == "" {
		effectivePrompt = displayPrompt
	}
	if displayPrompt == "" {
		displayPrompt = effectivePrompt
	}
	attMeta, err := buildAttachmentEventMeta(opts.Attachments)
	if err != nil {
		return store.AgentSession{}, err
	}
	if s.hub == nil || !s.hub.IsOnline(userID, opts.AgentID) {
		return store.AgentSession{}, hub.ErrAgentOffline
	}
	title := opts.Title
	if title == "" {
		firstLine := strings.TrimSpace(displayPrompt)
		if idx := strings.IndexByte(firstLine, '\n'); idx != -1 {
			firstLine = strings.TrimSpace(firstLine[:idx])
		}
		runes := []rune(firstLine)
		if len(runes) > 64 {
			title = string(runes[:64]) + "…"
		} else {
			title = firstLine
		}
	}
	sess, err := s.store.CreateAgentSession(ctx, userID, store.AgentSession{
		WorkspaceID:       opts.WorkspaceID,
		ProjectID:         opts.ProjectID,
		KanbanWorkspaceID: opts.KanbanWorkspaceID,
		SessionRole:       opts.SessionRole,
		AgentID:           opts.AgentID,
		TaskID:            opts.TaskID,
		WorkDir:           opts.WorkDir,
		ExternalSessionID: opts.ExternalSessionID,
		PermissionMode:    opts.PermissionMode,
		Provider:          provider,
		Model:             opts.Model,
		ReasoningEffort:   opts.ReasoningEffort,
		Title:             title,
		Status:            "running",
		Prompt:            displayPrompt,
	})
	if err != nil {
		return store.AgentSession{}, err
	}
	evPayload := map[string]any{"text": displayPrompt}
	if len(attMeta) > 0 {
		evPayload["attachments"] = attMeta
	}
	ev, _ := s.store.AppendSessionEvent(ctx, userID, sess.ID, "user_prompt", evPayload)
	s.hub.Events().Publish(userID, "session.event", ev)

	rpcCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	err = s.hub.Call(rpcCtx, userID, opts.AgentID, "session.start", hub.StartSessionParams{
		SessionID:         sess.ID,
		TaskID:            opts.TaskID,
		WorktreePath:      opts.WorkDir,
		Provider:          provider,
		Model:             opts.Model,
		ReasoningEffort:   opts.ReasoningEffort,
		ExternalSessionID: opts.ExternalSessionID,
		PermissionMode:    opts.PermissionMode,
		Prompt:            effectivePrompt,
		Attachments:       opts.Attachments,
		RequirePermission: opts.RequirePermission,
	}, nil)
	if err != nil {
		_ = s.store.UpdateAgentSessionStatus(ctx, userID, sess.ID, "failed")
		sess.Status = "failed"
		s.hub.Events().Publish(userID, "session.status", map[string]any{
			"session_id": sess.ID,
			"task_id":    sess.TaskID,
			"status":     "failed",
		})
		return sess, err
	}
	s.hub.Events().Publish(userID, "session.created", sess)
	return sess, nil
}

func formatCompletionCriteriaSection(criteria []string) string {
	cleaned := sanitizeCompletionCriteria(criteria)
	if len(cleaned) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n### このタスクの完了条件\n")
	for i, c := range cleaned {
		fmt.Fprintf(&b, "%d. %s\n", i+1, c)
	}
	return b.String()
}

func buildTaskStatusUpdateGuide(taskID string, hasCriteria bool) string {
	tid := strings.TrimSpace(taskID)
	if tid == "" {
		tid = "<task_id>"
	}
	var b strings.Builder
	b.WriteString("\n### 完了条件の設定・完了判定・残件の別タスク起票ルール\n")
	if !hasCriteria {
		b.WriteString("1. **最初に完了条件を設定する**: このタスクには完了条件 (`completion_criteria`) がまだ設定されていません。作業着手の最初に「今回のタスクでどこまで完了すれば `done` とするか」を検証可能な 1〜5 項目に言語化し、`update_task` で `completion_criteria` に記録してください。\n")
	} else {
		b.WriteString("1. **完了条件に沿って範囲を守る**: 上記の「このタスクの完了条件」を基準に作業・検証を進めてください（必要に応じて `completion_criteria` を具体化可）。\n")
	}
	b.WriteString("2. **完了条件を満たしたら必ず `status: \"done\"` にする**: 完了条件をすべて満たし人の追加承認が不要であれば、スコープ外や後続の残件があることを理由に `in_review` / `in_progress` のまま放置せず、必ず MCP `update_task`（または `move_task`）で `task_id: \"")
	b.WriteString(tid)
	b.WriteString("\"` の `status` を `\"done\"` に更新し、`automation_note` と `decision_brief.checks_completed` に達成根拠を記録してください。\n")
	b.WriteString("3. **残件・スコープ外・後続作業は別タスクで起票する**: 今回の完了条件に含まれない残件・追加改善・別フェーズ作業が見つかった場合は、元タスクを抱え込まず `create_task`（`parent_task_id: \"")
	b.WriteString(tid)
	b.WriteString("\"`, `labels: [\"route:followup\"]`, その残件固有の `completion_criteria` を設定）で別タスクとして起票し、元タスク自体は完了条件の達成をもって `status: \"done\"` でクローズしてください。\n")
	b.WriteString("4. **人判断・異常時のみ停止**: 人の確認・レビュー・承認が必須のゲートに該当する場合のみ `status: \"in_review\"`、異常・エラーで介入が必要な場合は `status: \"needs_attention\"` にしてください。\n")
	b.WriteString("- MCP ツールが利用できない環境では、返答末尾に以下の fenced JSON ブロックを出力してください（サーバーが自動反映します。ステータス変更も残件起票も不要な単なる質問・相談のみの場合は不要です）:\n")
	b.WriteString("```vp-workspace-actions\n")
	fmt.Fprintf(&b, "{\"actions\":[{\"type\":\"update_task\",\"task_id\":%q,\"task\":{\"status\": \"done\",\"completion_criteria\":[\"完了条件1\",\"完了条件2\"],\"decision_brief\":{\"checks_completed\":[\"完了条件1\",\"完了条件2\"]},\"automation_note\":\"完了条件をすべて達成した根拠（残件があれば別タスク起票済）\"}},{\"type\":\"create_task\",\"task\":{\"title\":\"残件: ...\",\"description\":\"...\",\"status\":\"todo\",\"priority\":\"medium\",\"parent_task_id\":%q,\"labels\":[\"route:followup\"],\"completion_criteria\":[\"別タスクの完了条件\"]}}]}\n", tid, tid)
	b.WriteString("```\n")
	return b.String()
}

func buildTaskAttemptEffectivePrompt(task store.Task, provider, basePrompt string) string {
	if strings.EqualFold(strings.TrimSpace(provider), "shell") {
		return basePrompt
	}
	var b strings.Builder
	b.WriteString(strings.TrimSpace(basePrompt))
	b.WriteString("\n\n---\n")
	if tid := strings.TrimSpace(task.ID); tid != "" {
		fmt.Fprintf(&b, "[Vibe Planet Kanban Task] task_id: %s\n", tid)
	}
	criteriaSection := formatCompletionCriteriaSection(task.DecisionBrief.CompletionCriteria)
	if criteriaSection != "" {
		b.WriteString(criteriaSection)
	}
	b.WriteString(buildTaskStatusUpdateGuide(task.ID, criteriaSection != ""))
	return b.String()
}

func buildTaskChatEffectivePrompt(task store.Task, userPrompt string) string {
	id := strings.TrimSpace(task.ID)
	title := strings.TrimSpace(task.Title)
	desc := strings.TrimSpace(task.Description)
	note := strings.TrimSpace(task.AutomationNote)
	status := strings.TrimSpace(task.Status)
	priority := strings.TrimSpace(task.Priority)
	criteria := sanitizeCompletionCriteria(task.DecisionBrief.CompletionCriteria)

	var labels []string
	for _, raw := range task.Labels {
		if l := strings.TrimSpace(raw); l != "" {
			labels = append(labels, l)
		}
	}

	if id == "" && title == "" && desc == "" && note == "" && status == "" && priority == "" && len(labels) == 0 && len(criteria) == 0 {
		return userPrompt
	}

	var b strings.Builder
	b.WriteString("以下は対象のカンバンタスクの情報です。このタスクの文脈を踏まえてユーザーからの依頼に対応してください。\n")
	if id != "" {
		b.WriteString("- タスクID: ")
		b.WriteString(id)
		b.WriteByte('\n')
	}
	if title != "" {
		b.WriteString("- タイトル: ")
		b.WriteString(title)
		b.WriteByte('\n')
	}
	if status != "" {
		b.WriteString("- ステータス: ")
		b.WriteString(status)
		b.WriteByte('\n')
	}
	if priority != "" {
		b.WriteString("- 優先度: ")
		b.WriteString(priority)
		b.WriteByte('\n')
	}
	if len(labels) > 0 {
		b.WriteString("- ラベル: ")
		b.WriteString(strings.Join(labels, ", "))
		b.WriteByte('\n')
	}
	if desc != "" {
		b.WriteString("\n### タスク説明\n")
		b.WriteString(desc)
		b.WriteByte('\n')
	}
	if len(criteria) > 0 {
		b.WriteString(formatCompletionCriteriaSection(criteria))
	}
	if note != "" {
		b.WriteString("\n### 自動化・判断メモ\n")
		b.WriteString(note)
		b.WriteByte('\n')
	}
	b.WriteString(buildTaskStatusUpdateGuide(id, len(criteria) > 0))
	b.WriteString("\n---\nユーザーからのメッセージ:\n")
	b.WriteString(userPrompt)
	return b.String()
}

func (s *Server) handleCreateSessionAPI(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	var req struct {
		WorkspaceID           string                  `json:"workspace_id"`
		ProjectID             string                  `json:"project_id"`
		ProvisionWorkspace    bool                    `json:"provision_workspace"`
		TaskID                string                  `json:"task_id"`
		AgentID               string                  `json:"agent_id"`
		WorkDir               string                  `json:"work_dir"`
		CreateWorktree        bool                    `json:"create_worktree"`
		WorktreeBranch        string                  `json:"worktree_branch"`
		WorktreeBaseBranch    string                  `json:"worktree_base_branch"`
		WorktreeLocationMode  string                  `json:"worktree_location_mode"`
		WorktreeCustomBaseDir string                  `json:"worktree_custom_base_dir"`
		ExternalSessionID     string                  `json:"external_session_id"`
		PermissionMode        string                  `json:"permission_mode"`
		Branch                string                  `json:"branch"`
		Provider              string                  `json:"provider"`
		Model                 *string                 `json:"model"`
		ReasoningEffort       *string                 `json:"reasoning_effort"`
		Title                 string                  `json:"title"`
		Prompt                string                  `json:"prompt"`
		Attachments           []hub.SessionAttachment `json:"attachments"`
		RequirePermission     bool                    `json:"require_permission"`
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
	permMode := strings.TrimSpace(req.PermissionMode)
	reqModel := ""
	if req.Model != nil {
		reqModel = strings.TrimSpace(*req.Model)
	}
	reqEffort := ""
	if req.ReasoningEffort != nil {
		reqEffort = hub.NormalizeEffortValue(*req.ReasoningEffort)
	}

	taskID := strings.TrimSpace(req.TaskID)
	projectID := strings.TrimSpace(req.ProjectID)
	var boundTask *store.Task
	if taskID != "" {
		task, err := s.resources.GetTask(r.Context(), p.User.ID, taskID)
		if err != nil {
			handleStoreErr(w, err)
			return
		}
		boundTask = &task
		if projectID == "" {
			projectID = strings.TrimSpace(task.ProjectID)
		}
	}

	effectivePrompt := req.Prompt
	if boundTask != nil && strings.TrimSpace(req.ExternalSessionID) == "" {
		effectivePrompt = buildTaskChatEffectivePrompt(*boundTask, req.Prompt)
	}

	if strings.TrimSpace(req.WorkspaceID) != "" {
		ws, err := s.store.GetWorkspace(r.Context(), p.User.ID, req.WorkspaceID)
		if err != nil {
			handleStoreErr(w, err)
			return
		}
		if !s.isAgentOnline(p.User.ID, ws.AgentID) {
			handleStoreErr(w, hub.ErrAgentOffline)
			return
		}
		if s.hub != nil || s.dirExistsFn != nil {
			agentName := ws.AgentID
			if ag, aerr := s.resources.GetAgent(r.Context(), p.User.ID, ws.AgentID); aerr == nil && strings.TrimSpace(ag.Name) != "" {
				agentName = ag.Name
			}
			if verr := validateSessionPromptWorkDir(
				ws.AgentID,
				agentName,
				ws.WorktreePath,
				strings.TrimSpace(req.ExternalSessionID),
				func(id, dir string) bool { return s.checkAgentDirExists(r.Context(), p.User.ID, id, dir) },
			); verr != nil {
				writeError(w, http.StatusBadRequest, verr.Error())
				return
			}
		}
		sessProjectID := firstNonEmpty(strings.TrimSpace(ws.ProjectID), projectID)
		sess, err := s.startAgentSessionEx(r.Context(), p.User.ID, agentSessionStartOpts{
			WorkspaceID:       ws.ID,
			ProjectID:         sessProjectID,
			AgentID:           ws.AgentID,
			WorkDir:           ws.WorktreePath,
			TaskID:            taskID,
			ExternalSessionID: strings.TrimSpace(req.ExternalSessionID),
			PermissionMode:    permMode,
			Provider:          req.Provider,
			Model:             reqModel,
			ReasoningEffort:   reqEffort,
			Title:             req.Title,
			DisplayPrompt:     req.Prompt,
			EffectivePrompt:   effectivePrompt,
			Attachments:       req.Attachments,
			RequirePermission: req.RequirePermission,
		})
		if err != nil {
			handleStoreErr(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, sess)
		return
	}

	var boundProject *store.Project
	if projectID != "" {
		proj, perr := s.resources.GetProject(r.Context(), p.User.ID, projectID)
		if perr != nil {
			handleStoreErr(w, perr)
			return
		}
		boundProject = &proj
	}

	binding, bindErr := resolveSessionProjectBinding(
		boundProject,
		req.AgentID,
		req.WorkDir,
		req.Provider,
		req.ProvisionWorkspace,
		req.Branch,
		req.CreateWorktree,
	)
	if bindErr != nil {
		writeError(w, http.StatusBadRequest, bindErr.Error())
		return
	}

	if boundProject != nil && binding.ProvisionWorkspace {
		wsName := strings.TrimSpace(req.Title)
		if wsName == "" {
			wsName = strings.TrimSpace(req.Prompt)
			if len([]rune(wsName)) > 48 {
				wsName = string([]rune(wsName)[:48])
			}
		}
		ws, err := s.provisionWorkspace(r.Context(), p.User.ID, *boundProject, strings.TrimSpace(req.AgentID), wsName, strings.TrimSpace(req.Branch))
		if err != nil {
			handleStoreErr(w, err)
			return
		}
		sess, err := s.startAgentSessionEx(r.Context(), p.User.ID, agentSessionStartOpts{
			WorkspaceID:       ws.ID,
			ProjectID:         boundProject.ID,
			AgentID:           ws.AgentID,
			WorkDir:           ws.WorktreePath,
			TaskID:            taskID,
			ExternalSessionID: strings.TrimSpace(req.ExternalSessionID),
			PermissionMode:    permMode,
			Provider:          binding.Provider,
			Model:             reqModel,
			ReasoningEffort:   reqEffort,
			Title:             req.Title,
			DisplayPrompt:     req.Prompt,
			EffectivePrompt:   effectivePrompt,
			Attachments:       req.Attachments,
			RequirePermission: req.RequirePermission,
		})
		if err != nil {
			handleStoreErr(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, sess)
		return
	}

	// Direct Agent Session (optional Project binding without mandatory Git Worktree)
	agentID := binding.AgentID
	var candidateAgents []store.Agent
	if agentID != "" {
		ag, err := s.store.GetAgent(r.Context(), p.User.ID, agentID)
		if err != nil {
			handleStoreErr(w, err)
			return
		}
		candidateAgents = []store.Agent{ag}
	} else {
		agents, err := s.store.ListAgents(r.Context(), p.User.ID)
		if err != nil {
			handleStoreErr(w, err)
			return
		}
		candidateAgents = agents
	}
	extID := strings.TrimSpace(req.ExternalSessionID)
	var dirExists func(string, string) bool
	if s.hub != nil || s.dirExistsFn != nil {
		dirExists = func(id, dir string) bool {
			return s.checkAgentDirExists(r.Context(), p.User.ID, id, dir)
		}
	}
	targetAgent, targetErr := resolveDirectSessionTargetAgent(
		agentID,
		binding.WorkDir,
		extID != "",
		candidateAgents,
		func(id string) bool { return s.isAgentOnline(p.User.ID, id) },
		dirExists,
	)
	if targetErr != nil {
		if errors.Is(targetErr, hub.ErrAgentOffline) || errors.Is(targetErr, store.ErrNotFound) {
			handleStoreErr(w, targetErr)
		} else {
			writeError(w, http.StatusBadRequest, targetErr.Error())
		}
		return
	}

	workDir := binding.WorkDir
	if workDir == "" && len(targetAgent.AllowedRoots) > 0 {
		workDir = strings.TrimSpace(targetAgent.AllowedRoots[0])
	}
	req.Provider = binding.Provider

	if req.CreateWorktree {
		if workDir == "" {
			writeError(w, http.StatusBadRequest, "work_dir is required when create_worktree is true")
			return
		}
		wtCfg, _ := s.getUserWorktreeSettings(r.Context(), p.User.ID)
		locMode := strings.TrimSpace(req.WorktreeLocationMode)
		if locMode == "" {
			locMode = wtCfg.LocationMode
		}
		customBase := strings.TrimSpace(req.WorktreeCustomBaseDir)
		if customBase == "" && locMode == hub.WorktreeLocationCustom {
			customBase = wtCfg.CustomBaseDir
		}
		wtBranch := strings.TrimSpace(req.WorktreeBranch)
		if wtBranch == "" {
			wtBranch = strings.TrimSpace(req.Branch)
		}
		wtCtx, wtCancel := context.WithTimeout(r.Context(), 2*time.Minute)
		defer wtCancel()
		var wtRes hub.GitWorktreeCreateResult
		if err := s.callAgentRPC(wtCtx, p.User.ID, targetAgent.ID, "git.worktrees.create", hub.GitWorktreeCreateParams{
			RepoPath:      workDir,
			Branch:        wtBranch,
			BaseBranch:    strings.TrimSpace(req.WorktreeBaseBranch),
			BranchPrefix:  wtCfg.DefaultBranchPrefix,
			LocationMode:  locMode,
			CustomBaseDir: customBase,
		}, &wtRes); err != nil {
			handleStoreErr(w, err)
			return
		}
		workDir = wtRes.Worktree.Path
	}

	if extID != "" {
		if existing, findErr := s.store.FindAgentSessionByExternalID(r.Context(), p.User.ID, targetAgent.ID, extID); findErr == nil {
			attMeta, err := buildAttachmentEventMeta(req.Attachments)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			evPayload := map[string]any{"text": req.Prompt}
			if len(attMeta) > 0 {
				evPayload["attachments"] = attMeta
			}
			ev, _ := s.store.AppendSessionEvent(r.Context(), p.User.ID, existing.ID, "user_prompt", evPayload)
			s.hub.Events().Publish(p.User.ID, "session.event", ev)
			_ = s.store.UpdateAgentSessionStatus(r.Context(), p.User.ID, existing.ID, "running")
			existing.Status = "running"
			s.hub.Events().Publish(p.User.ID, "session.status", map[string]any{
				"session_id": existing.ID,
				"task_id":    existing.TaskID,
				"status":     "running",
			})

			effWorkDir := existing.WorkDir
			if workDir != "" {
				effWorkDir = workDir
			}
			effProvider := existing.Provider
			if req.Provider != "" {
				effProvider = req.Provider
			}
			effModel, modelChanged := resolveSessionModelUpdate(existing.Model, req.Model)
			effEffort, effortChanged := resolveSessionEffortUpdate(existing.ReasoningEffort, req.ReasoningEffort)
			effPerm := permMode
			if effPerm == "" {
				effPerm = existing.PermissionMode
			}
			if existing.ProjectID == "" && binding.ProjectID != "" {
				if updated, uerr := s.store.UpdateAgentSessionProject(r.Context(), p.User.ID, existing.ID, binding.ProjectID); uerr == nil {
					existing = updated
					existing.Status = "running"
				} else {
					existing.ProjectID = binding.ProjectID
				}
			}
			if modelChanged || effortChanged || effPerm != existing.PermissionMode {
				if updated, uerr := s.store.UpdateAgentSessionConfig(r.Context(), p.User.ID, existing.ID, effModel, effEffort, effPerm); uerr == nil {
					existing = updated
					existing.Status = "running"
				} else {
					existing.Model = effModel
					existing.ReasoningEffort = effEffort
					existing.PermissionMode = effPerm
				}
			}

			rpcCtx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
			defer cancel()
			if err := s.hub.Call(rpcCtx, p.User.ID, targetAgent.ID, "session.start", hub.StartSessionParams{
				SessionID:         existing.ID,
				TaskID:            existing.TaskID,
				WorktreePath:      effWorkDir,
				Provider:          effProvider,
				Model:             effModel,
				ReasoningEffort:   effEffort,
				ExternalSessionID: existing.ExternalSessionID,
				PermissionMode:    effPerm,
				Prompt:            req.Prompt,
				Attachments:       req.Attachments,
				RequirePermission: req.RequirePermission,
			}, nil); err != nil {
				_ = s.store.UpdateAgentSessionStatus(r.Context(), p.User.ID, existing.ID, "failed")
				s.hub.Events().Publish(p.User.ID, "session.status", map[string]any{
					"session_id": existing.ID,
					"task_id":    existing.TaskID,
					"status":     "failed",
				})
				handleStoreErr(w, err)
				return
			}
			s.hub.Events().Publish(p.User.ID, "session.updated", existing)
			writeJSON(w, http.StatusOK, existing)
			return
		}
	}

	sess, err := s.startAgentSessionEx(r.Context(), p.User.ID, agentSessionStartOpts{
		ProjectID:         binding.ProjectID,
		AgentID:           targetAgent.ID,
		WorkDir:           workDir,
		TaskID:            taskID,
		ExternalSessionID: extID,
		PermissionMode:    permMode,
		Provider:          req.Provider,
		Model:             reqModel,
		ReasoningEffort:   reqEffort,
		Title:             req.Title,
		DisplayPrompt:     req.Prompt,
		EffectivePrompt:   effectivePrompt,
		Attachments:       req.Attachments,
		RequirePermission: req.RequirePermission,
	})
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, sess)
}

func (s *Server) handleGetSessionAPI(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	sess, err := s.store.GetAgentSession(r.Context(), p.User.ID, r.PathValue("id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	events, _ := s.store.ListSessionEvents(r.Context(), p.User.ID, sess.ID, 0, 300)
	writeJSON(w, http.StatusOK, map[string]any{"session": sess, "events": events})
}

func (s *Server) handleListSessionEvents(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	var afterID int64
	if rawAfter := strings.TrimSpace(r.URL.Query().Get("after_id")); rawAfter != "" {
		if n, err := strconv.ParseInt(rawAfter, 10, 64); err == nil && n > 0 {
			afterID = n
		}
	}
	limit := 500
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 && n <= 500 {
			limit = n
		}
	}
	events, err := s.store.ListSessionEvents(r.Context(), p.User.ID, r.PathValue("id"), afterID, limit)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

func resolveSessionModelUpdate(existing string, requested *string) (string, bool) {
	if requested == nil {
		return existing, false
	}
	next := strings.TrimSpace(*requested)
	return next, next != existing
}

func resolveSessionEffortUpdate(existing string, requested *string) (string, bool) {
	if requested == nil {
		return existing, false
	}
	next := hub.NormalizeEffortValue(*requested)
	return next, next != existing
}

func (s *Server) handlePromptSession(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	var req struct {
		Prompt            string                  `json:"prompt"`
		Model             *string                 `json:"model"`
		ReasoningEffort   *string                 `json:"reasoning_effort"`
		PermissionMode    string                  `json:"permission_mode"`
		Attachments       []hub.SessionAttachment `json:"attachments"`
		RequirePermission bool                    `json:"require_permission"`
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
	attMeta, err := buildAttachmentEventMeta(req.Attachments)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	sess, err := s.resources.GetAgentSession(r.Context(), p.User.ID, r.PathValue("id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	agentID := sess.AgentID
	workDir := strings.TrimSpace(sess.WorkDir)
	if sess.WorkspaceID != "" {
		ws, err := s.resources.GetWorkspace(r.Context(), p.User.ID, sess.WorkspaceID)
		if err != nil {
			handleStoreErr(w, err)
			return
		}
		agentID = ws.AgentID
		workDir = strings.TrimSpace(ws.WorktreePath)
	}
	if workDir == "" && strings.TrimSpace(sess.ProjectID) != "" {
		if proj, perr := s.resources.GetProject(r.Context(), p.User.ID, sess.ProjectID); perr == nil {
			workDir = strings.TrimSpace(proj.RepoPath)
		}
	}
	if !s.isAgentOnline(p.User.ID, agentID) {
		handleStoreErr(w, hub.ErrAgentOffline)
		return
	}
	if s.hub != nil || s.dirExistsFn != nil {
		agentName := agentID
		if ag, aerr := s.resources.GetAgent(r.Context(), p.User.ID, agentID); aerr == nil && strings.TrimSpace(ag.Name) != "" {
			agentName = ag.Name
		}
		if verr := validateSessionPromptWorkDir(
			agentID,
			agentName,
			workDir,
			sess.ExternalSessionID,
			func(id, dir string) bool { return s.checkAgentDirExists(r.Context(), p.User.ID, id, dir) },
		); verr != nil {
			writeError(w, http.StatusBadRequest, verr.Error())
			return
		}
	}
	effModel, modelChanged := resolveSessionModelUpdate(sess.Model, req.Model)
	effEffort, effortChanged := resolveSessionEffortUpdate(sess.ReasoningEffort, req.ReasoningEffort)
	permMode := strings.TrimSpace(req.PermissionMode)
	if permMode == "" {
		permMode = sess.PermissionMode
	}
	if modelChanged || effortChanged || permMode != sess.PermissionMode {
		if updated, uerr := s.store.UpdateAgentSessionConfig(r.Context(), p.User.ID, sess.ID, effModel, effEffort, permMode); uerr == nil {
			sess = updated
		} else {
			sess.Model = effModel
			sess.ReasoningEffort = effEffort
			sess.PermissionMode = permMode
		}
		s.hub.Events().Publish(p.User.ID, "session.updated", sess)
	}
	evPayload := map[string]any{"text": req.Prompt}
	if len(attMeta) > 0 {
		evPayload["attachments"] = attMeta
	}
	ev, _ := s.store.AppendSessionEvent(r.Context(), p.User.ID, sess.ID, "user_prompt", evPayload)
	s.hub.Events().Publish(p.User.ID, "session.event", ev)
	_ = s.store.UpdateAgentSessionStatus(r.Context(), p.User.ID, sess.ID, "running")
	s.hub.Events().Publish(p.User.ID, "session.status", map[string]any{
		"session_id": sess.ID,
		"task_id":    sess.TaskID,
		"status":     "running",
	})
	_, _, _ = s.markNotificationsReadByTargetAndSync(r.Context(), p.User.ID, []string{sess.ID}, nil)

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := s.hub.Call(ctx, p.User.ID, agentID, "session.start", hub.StartSessionParams{
		SessionID:         sess.ID,
		TaskID:            sess.TaskID,
		WorktreePath:      workDir,
		Provider:          sess.Provider,
		Model:             effModel,
		ReasoningEffort:   effEffort,
		ExternalSessionID: sess.ExternalSessionID,
		PermissionMode:    permMode,
		Prompt:            req.Prompt,
		Attachments:       req.Attachments,
		RequirePermission: req.RequirePermission,
	}, nil); err != nil {
		_ = s.store.UpdateAgentSessionStatus(r.Context(), p.User.ID, sess.ID, "failed")
		s.hub.Events().Publish(p.User.ID, "session.status", map[string]any{
			"session_id": sess.ID,
			"task_id":    sess.TaskID,
			"status":     "failed",
		})
		go s.handleSessionNotification(hub.SessionNotificationEvent{
			UserID:  p.User.ID,
			Session: sess,
			Kind:    "session.failed",
			Detail:  err.Error(),
		})
		go s.handleSessionTerminalStatus(p.User.ID, sess, "failed", err.Error())
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "model": effModel, "reasoning_effort": effEffort})
}

func (s *Server) handleStopSession(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	sess, err := s.store.GetAgentSession(r.Context(), p.User.ID, r.PathValue("id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	var stopRes struct {
		Stopped    bool  `json:"stopped"`
		WasRunning *bool `json:"was_running,omitempty"`
	}
	if err := s.hub.Call(ctx, p.User.ID, sess.AgentID, "session.stop", hub.StopSessionParams{SessionID: sess.ID}, &stopRes); err != nil {
		if errors.Is(err, hub.ErrAgentOffline) && (sess.Status == "running" || sess.Status == "waiting_permission") {
			_ = s.store.UpdateAgentSessionStatus(r.Context(), p.User.ID, sess.ID, "cancelled")
			s.hub.Events().Publish(p.User.ID, "session.status", map[string]any{
				"session_id": sess.ID,
				"task_id":    sess.TaskID,
				"status":     "cancelled",
			})
			go s.handleSessionTerminalStatus(p.User.ID, sess, "cancelled", "エージェントがオフラインのため停止しました")
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
			return
		}
		handleStoreErr(w, err)
		return
	}
	if stopRes.WasRunning != nil && !*stopRes.WasRunning && (sess.Status == "running" || sess.Status == "waiting_permission") {
		_ = s.store.UpdateAgentSessionStatus(r.Context(), p.User.ID, sess.ID, "cancelled")
		s.hub.Events().Publish(p.User.ID, "session.status", map[string]any{
			"session_id": sess.ID,
			"task_id":    sess.TaskID,
			"status":     "cancelled",
		})
		go s.handleSessionTerminalStatus(p.User.ID, sess, "cancelled", "セッションが停止されました")
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRespondPermission(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	var sess store.AgentSession
	var err error
	if s.sec != nil {
		sess, err = s.sec.GetAgentSession(r.Context(), p.User.ID, r.PathValue("id"))
	} else {
		sess, err = s.resources.GetAgentSession(r.Context(), p.User.ID, r.PathValue("id"))
	}
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	var req struct {
		RequestID string         `json:"request_id"`
		Approved  bool           `json:"approved"`
		Decision  string         `json:"decision"`
		OptionID  string         `json:"option_id"`
		Answers   map[string]any `json:"answers"`
		Reason    string         `json:"reason"`
	}
	if !readJSON(w, r, &req) || req.RequestID == "" {
		writeError(w, http.StatusBadRequest, "request_id is required")
		return
	}
	decision := strings.TrimSpace(req.Decision)
	approved := req.Approved
	if decision == "allow_once" || decision == "allow_always" {
		approved = true
	} else if decision == "deny" {
		approved = false
	} else if approved {
		decision = "allow_once"
	} else {
		decision = "deny"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := s.rpc.Call(ctx, p.User.ID, sess.AgentID, "session.permission", hub.PermissionRespondParams{
		SessionID: sess.ID,
		RequestID: req.RequestID,
		Approved:  approved,
		Decision:  decision,
		OptionID:  strings.TrimSpace(req.OptionID),
		Answers:   req.Answers,
		Reason:    req.Reason,
	}, nil); err != nil {
		handleStoreErr(w, err)
		return
	}
	if s.notifications != nil {
		if affected, err := s.notifications.MarkSessionPermissionNotificationsRead(r.Context(), p.User.ID, sess.ID); err == nil && affected > 0 {
			if s.hub != nil {
				unreadCount, _ := s.notifications.CountUnreadNotifications(r.Context(), p.User.ID)
				s.hub.Events().Publish(p.User.ID, "notification.sync", map[string]any{
					"unread_count": unreadCount,
				})
			}
		}
	}
	s.recordAudit(r.Context(), p.User.ID, "user", "session.permission", "session", sess.ID, s.clientIP(r), map[string]any{"approved": approved, "decision": decision})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
