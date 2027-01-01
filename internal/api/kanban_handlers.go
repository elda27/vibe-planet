package api

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/kanban"
	"github.com/elda27/vibe-planet/internal/store"
)

var reKanbanColumnID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

var validKanbanColumnColors = map[string]bool{
	"":        true,
	"slate":   true,
	"sky":     true,
	"indigo":  true,
	"rose":    true,
	"amber":   true,
	"emerald": true,
	"violet":  true,
	"cyan":    true,
	"teal":    true,
	"orange":  true,
}

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	q := r.URL.Query()
	status := strings.TrimSpace(q.Get("status"))
	projectID := strings.TrimSpace(q.Get("project_id"))
	kwID := firstNonEmpty(q.Get("kanban_workspace_id"), q.Get("workspace_id"))

	if kwID != "" {
		kw, err := s.resources.GetKanbanWorkspace(r.Context(), p.User.ID, kwID)
		if err != nil {
			handleStoreErr(w, err)
			return
		}
		projects, err := s.resources.ListProjects(r.Context(), p.User.ID)
		if err != nil {
			handleStoreErr(w, err)
			return
		}
		agents, _ := s.resources.ListAgents(r.Context(), p.User.ID)
		matchedProjects := resolveWorkspaceProjects(kw, projects, agents)
		matchedIDs := make([]string, 0, len(matchedProjects))
		projectByID := make(map[string]store.Project, len(matchedProjects))
		for _, proj := range matchedProjects {
			matchedIDs = append(matchedIDs, proj.ID)
			projectByID[proj.ID] = proj
		}

		allTasks, err := s.resources.ListTasks(r.Context(), p.User.ID, projectID, status)
		if err != nil {
			handleStoreErr(w, err)
			return
		}
		filtered := make([]store.Task, 0, len(allTasks))
		for _, tk := range allTasks {
			proj, ok := projectByID[tk.ProjectID]
			if !ok {
				continue
			}
			if strings.TrimSpace(kw.FilterCEL) != "" {
				matched, evalErr := kanban.EvalCEL(kw.FilterCEL, buildTaskIssueContext(tk, proj))
				if evalErr != nil || !matched {
					continue
				}
			}
			filtered = append(filtered, tk)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"tasks":               filtered,
			"matched_project_ids": matchedIDs,
		})
		return
	}

	tasks, err := s.resources.ListTasks(r.Context(), p.User.ID, projectID, status)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": tasks})
}

func buildTaskIssueContext(t store.Task, proj store.Project) kanban.IssueContext {
	return kanban.IssueContext{
		Title:             t.Title,
		Description:       t.Description,
		Status:            t.Status,
		Priority:          t.Priority,
		Labels:            t.Labels,
		Provider:          t.TargetProvider,
		AgentID:           t.TargetAgentID,
		AgentStatus:       t.AgentStatus,
		AutomationNote:    t.AutomationNote,
		ActiveWorkspaceID: t.ActiveWorkspaceID,
		ActiveSessionID:   t.ActiveSessionID,
		GitHubRepo:        t.GitHubRepo,
		GitHubIssueNumber: t.GitHubIssueNumber,
		GitHubIssueState:  t.GitHubIssueState,
		ParentTaskID:      t.ParentTaskID,
		ParentIssueNumber: t.ParentIssueNumber,
		ParentIssueTitle:  t.ParentIssueTitle,
		ProjectID:         proj.ID,
		ProjectName:       proj.Name,
		ProjectRepoPath:   proj.RepoPath,
		ProjectRepoURL:    proj.RepoURL,
	}
}

func normalizeProjectIDs(ids []string) []string {
	if len(ids) == 0 {
		return []string{}
	}
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func resolveWorkspaceProjects(kw store.KanbanWorkspace, projects []store.Project, agents []store.Agent) []store.Project {
	agentNames := make(map[string]string, len(agents))
	for _, a := range agents {
		agentNames[a.ID] = a.Name
	}
	projectIDs := normalizeProjectIDs(kw.ProjectIDs)
	projectIDSet := make(map[string]bool, len(projectIDs))
	for _, pid := range projectIDs {
		projectIDSet[pid] = true
	}
	projectCEL := strings.TrimSpace(kw.ProjectCEL)
	legacyProjectID := strings.TrimSpace(kw.ProjectID)

	out := make([]store.Project, 0, len(projects))
	for _, proj := range projects {
		if len(projectIDSet) > 0 && !projectIDSet[proj.ID] {
			continue
		}
		if projectCEL != "" {
			matched, err := kanban.EvalProjectCEL(projectCEL, kanban.ProjectContext{
				ID:              proj.ID,
				Name:            proj.Name,
				Description:     proj.Description,
				RepoPath:        proj.RepoPath,
				RepoURL:         proj.RepoURL,
				DefaultBranch:   proj.DefaultBranch,
				DefaultProvider: proj.DefaultProvider,
				AgentID:         proj.AgentID,
				AgentName:       agentNames[proj.AgentID],
				ImportSource:    proj.ImportSource,
			})
			if err == nil && matched {
				out = append(out, proj)
			}
			continue
		}
		if len(projectIDSet) > 0 {
			out = append(out, proj)
			continue
		}
		if legacyProjectID != "" {
			if proj.ID == legacyProjectID {
				out = append(out, proj)
			}
			continue
		}
		out = append(out, proj)
	}
	return out
}

func (s *Server) populateKanbanWorkspaceMatches(ctx context.Context, userID string, workspaces []store.KanbanWorkspace) {
	if len(workspaces) == 0 || s.resources == nil {
		return
	}
	projects, err := s.resources.ListProjects(ctx, userID)
	if err != nil {
		return
	}
	agents, _ := s.resources.ListAgents(ctx, userID)
	for i := range workspaces {
		matched := resolveWorkspaceProjects(workspaces[i], projects, agents)
		ids := make([]string, 0, len(matched))
		for _, proj := range matched {
			ids = append(ids, proj.ID)
		}
		workspaces[i].MatchedProjectIDs = ids
	}
}

func (s *Server) validateTaskReferences(ctx context.Context, userID string, req *store.Task, existing *store.Task) string {
	req.TargetAgentID = strings.TrimSpace(req.TargetAgentID)
	req.ActiveWorkspaceID = strings.TrimSpace(req.ActiveWorkspaceID)
	req.ActiveSessionID = strings.TrimSpace(req.ActiveSessionID)
	req.ParentTaskID = strings.TrimSpace(req.ParentTaskID)

	if req.TargetAgentID != "" && (existing == nil || req.TargetAgentID != existing.TargetAgentID) {
		if _, err := s.resources.GetAgent(ctx, userID, req.TargetAgentID); err != nil {
			return "agent not found"
		}
		if req.ProjectID != "" {
			if proj, err := s.resources.GetProject(ctx, userID, req.ProjectID); err == nil {
				if projAgentID := strings.TrimSpace(proj.AgentID); projAgentID != "" && projAgentID != req.TargetAgentID {
					return fmt.Sprintf("target_agent_id %s conflicts with project %q assigned agent %s", req.TargetAgentID, proj.Name, projAgentID)
				}
			}
		}
	}
	if req.ActiveWorkspaceID != "" && (existing == nil || req.ActiveWorkspaceID != existing.ActiveWorkspaceID) {
		if _, err := s.resources.GetWorkspace(ctx, userID, req.ActiveWorkspaceID); err != nil {
			return "workspace not found"
		}
	}
	if req.ActiveSessionID != "" && (existing == nil || req.ActiveSessionID != existing.ActiveSessionID) {
		if _, err := s.resources.GetAgentSession(ctx, userID, req.ActiveSessionID); err != nil {
			return "session not found"
		}
	}
	if req.ParentTaskID != "" {
		if existing != nil && req.ParentTaskID == existing.ID {
			return "task cannot be its own parent"
		}
		if existing == nil || req.ParentTaskID != existing.ParentTaskID {
			if _, err := s.resources.GetTask(ctx, userID, req.ParentTaskID); err != nil {
				return "parent task not found"
			}
		}
	}
	return ""
}

func (s *Server) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	var req store.Task
	if !readJSON(w, r, &req) {
		return
	}
	req.Title = strings.TrimSpace(req.Title)
	req.ProjectID = strings.TrimSpace(req.ProjectID)
	req.Status = strings.TrimSpace(req.Status)
	req.AgentStatus = strings.TrimSpace(req.AgentStatus)
	req.AutomationNote = store.SanitizeAutomationNote(req.AutomationNote)
	if req.Title == "" || req.ProjectID == "" {
		writeError(w, http.StatusBadRequest, "project_id and title are required")
		return
	}
	if req.Status != "" && !store.IsValidTaskStatus(req.Status) {
		writeError(w, http.StatusBadRequest, "invalid status")
		return
	}
	if !store.IsValidAgentStatus(req.AgentStatus) {
		writeError(w, http.StatusBadRequest, "invalid agent_status")
		return
	}
	if _, err := s.resources.GetProject(r.Context(), p.User.ID, req.ProjectID); err != nil {
		handleStoreErr(w, err)
		return
	}
	if errMsg := s.validateTaskReferences(r.Context(), p.User.ID, &req, nil); errMsg != "" {
		writeError(w, http.StatusBadRequest, errMsg)
		return
	}
	task, err := s.resources.CreateTask(r.Context(), p.User.ID, req)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	s.hub.Events().Publish(p.User.ID, "task.created", task)
	s.triggerKanbanColumnHooks(p.User.ID, nil, task, hookDispatchOptions{Source: "api"})
	writeJSON(w, http.StatusCreated, task)
}

func (s *Server) handleGetTask(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	task, err := s.store.GetTask(r.Context(), p.User.ID, r.PathValue("id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	attempts, _ := s.store.ListTaskAttempts(r.Context(), p.User.ID, task.ID)
	var comments []store.ReviewComment
	if task.ActiveWorkspaceID != "" {
		comments, _ = s.store.ListReviewComments(r.Context(), p.User.ID, task.ActiveWorkspaceID)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"task":     task,
		"attempts": attempts,
		"comments": comments,
	})
}

func (s *Server) handleUpdateTask(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	existing, err := s.resources.GetTask(r.Context(), p.User.ID, r.PathValue("id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	var patch struct {
		Title             *string   `json:"title"`
		Description       *string   `json:"description"`
		Status            *string   `json:"status"`
		Priority          *string   `json:"priority"`
		Position          *int      `json:"position"`
		Labels            *[]string `json:"labels"`
		TargetAgentID     *string   `json:"target_agent_id"`
		TargetProvider    *string   `json:"target_provider"`
		ActiveWorkspaceID *string   `json:"active_workspace_id"`
		ActiveSessionID   *string   `json:"active_session_id"`
		AgentStatus       *string   `json:"agent_status"`
		AutomationNote    *string   `json:"automation_note"`
		GitHubRepo        *string   `json:"github_repo"`
		GitHubIssueNumber *int      `json:"github_issue_number"`
		GitHubIssueURL    *string   `json:"github_issue_url"`
		GitHubIssueState  *string   `json:"github_issue_state"`
		ParentTaskID      *string                  `json:"parent_task_id"`
		ParentIssueNumber *int                     `json:"parent_issue_number"`
		ParentIssueTitle  *string                  `json:"parent_issue_title"`
		ParentIssueURL    *string                  `json:"parent_issue_url"`
		PlaybookID        *string                  `json:"playbook_id"`
		PlaybookStepID    *string                  `json:"playbook_step_id"`
		PlaybookGateState *string                  `json:"playbook_gate_state"`
		DecisionBrief     *store.TaskDecisionBrief `json:"decision_brief"`
	}
	if !readJSON(w, r, &patch) {
		return
	}
	req := existing
	if patch.Title != nil {
		if t := strings.TrimSpace(*patch.Title); t != "" {
			req.Title = t
		}
	}
	if patch.Description != nil {
		req.Description = *patch.Description
	}
	if patch.Status != nil {
		nextStatus := strings.TrimSpace(*patch.Status)
		if !store.IsValidTaskStatus(nextStatus) {
			writeError(w, http.StatusBadRequest, "invalid status")
			return
		}
		req.Status = nextStatus
	}
	if patch.AgentStatus != nil {
		nextAgentStatus := strings.TrimSpace(*patch.AgentStatus)
		if !store.IsValidAgentStatus(nextAgentStatus) {
			writeError(w, http.StatusBadRequest, "invalid agent_status")
			return
		}
		req.AgentStatus = nextAgentStatus
	}
	if patch.AutomationNote != nil {
		req.AutomationNote = store.SanitizeAutomationNote(*patch.AutomationNote)
	}
	if patch.Priority != nil && store.ValidTaskPriorities[*patch.Priority] {
		req.Priority = *patch.Priority
	}
	if patch.Position != nil {
		req.Position = *patch.Position
	}
	if patch.Labels != nil {
		cleaned := make([]string, 0, len(*patch.Labels))
		for _, l := range *patch.Labels {
			if s := strings.TrimSpace(l); s != "" {
				cleaned = append(cleaned, s)
			}
		}
		req.Labels = cleaned
	}
	if patch.TargetAgentID != nil {
		req.TargetAgentID = strings.TrimSpace(*patch.TargetAgentID)
	}
	if patch.TargetProvider != nil && strings.TrimSpace(*patch.TargetProvider) != "" {
		req.TargetProvider = strings.TrimSpace(*patch.TargetProvider)
	}
	if patch.ActiveWorkspaceID != nil && strings.TrimSpace(*patch.ActiveWorkspaceID) != "" {
		req.ActiveWorkspaceID = strings.TrimSpace(*patch.ActiveWorkspaceID)
	}
	if patch.ActiveSessionID != nil && strings.TrimSpace(*patch.ActiveSessionID) != "" {
		req.ActiveSessionID = strings.TrimSpace(*patch.ActiveSessionID)
	}
	if patch.GitHubRepo != nil {
		req.GitHubRepo = strings.TrimSpace(*patch.GitHubRepo)
	}
	if patch.GitHubIssueNumber != nil && *patch.GitHubIssueNumber >= 0 {
		req.GitHubIssueNumber = *patch.GitHubIssueNumber
	}
	if patch.GitHubIssueURL != nil {
		req.GitHubIssueURL = strings.TrimSpace(*patch.GitHubIssueURL)
	}
	if patch.GitHubIssueState != nil {
		req.GitHubIssueState = strings.TrimSpace(*patch.GitHubIssueState)
	}
	if patch.ParentTaskID != nil {
		req.ParentTaskID = strings.TrimSpace(*patch.ParentTaskID)
	}
	if patch.ParentIssueNumber != nil && *patch.ParentIssueNumber >= 0 {
		req.ParentIssueNumber = *patch.ParentIssueNumber
	}
	if patch.ParentIssueTitle != nil {
		req.ParentIssueTitle = strings.TrimSpace(*patch.ParentIssueTitle)
	}
	if patch.ParentIssueURL != nil {
		req.ParentIssueURL = strings.TrimSpace(*patch.ParentIssueURL)
	}
	if patch.PlaybookID != nil {
		req.PlaybookID = strings.TrimSpace(*patch.PlaybookID)
	}
	if patch.PlaybookStepID != nil {
		req.PlaybookStepID = strings.TrimSpace(*patch.PlaybookStepID)
	}
	if patch.PlaybookGateState != nil {
		req.PlaybookGateState = strings.TrimSpace(*patch.PlaybookGateState)
	}
	if patch.DecisionBrief != nil {
		req.DecisionBrief = *patch.DecisionBrief
	}

	if errMsg := s.validateTaskReferences(r.Context(), p.User.ID, &req, &existing); errMsg != "" {
		writeError(w, http.StatusBadRequest, errMsg)
		return
	}
	updated, err := s.resources.UpdateTask(r.Context(), p.User.ID, req)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	s.hub.Events().Publish(p.User.ID, "task.updated", updated)
	s.triggerKanbanColumnHooks(p.User.ID, &existing, updated, hookDispatchOptions{Source: "api"})
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleMoveTask(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	var req struct {
		Status   string `json:"status"`
		Position int    `json:"position"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	req.Status = strings.TrimSpace(req.Status)
	if !store.IsValidTaskStatus(req.Status) {
		writeError(w, http.StatusBadRequest, "invalid status")
		return
	}
	taskID := r.PathValue("id")
	before, _ := s.resources.GetTask(r.Context(), p.User.ID, taskID)
	updated, err := s.resources.MoveTask(r.Context(), p.User.ID, taskID, req.Status, req.Position)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	s.hub.Events().Publish(p.User.ID, "task.updated", updated)
	if before.ID != "" {
		s.triggerKanbanColumnHooks(p.User.ID, &before, updated, hookDispatchOptions{Source: "api"})
	} else {
		s.triggerKanbanColumnHooks(p.User.ID, nil, updated, hookDispatchOptions{Source: "api"})
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteTask(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	id := r.PathValue("id")
	if err := s.store.DeleteTask(r.Context(), p.User.ID, id); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.hub.Events().Publish(p.User.ID, "task.deleted", map[string]string{"id": id})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleListTaskAttempts(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	items, err := s.store.ListTaskAttempts(r.Context(), p.User.ID, r.PathValue("id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"attempts": items})
}

// handleStartTaskAttempt implements the signature Vibe Kanban workflow:
// 1. Spins up an isolated Git worktree + branch on the user's remote mTLS agent.
// 2. Starts a coding agent session with the task prompt.
// 3. Records a TaskAttempt and transitions the Kanban card to "in_progress".
func (s *Server) handleStartTaskAttempt(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	task, err := s.store.GetTask(r.Context(), p.User.ID, r.PathValue("id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	proj, err := s.store.GetProject(r.Context(), p.User.ID, task.ProjectID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	var req struct {
		AgentID           string `json:"agent_id"`
		Provider          string `json:"provider"`
		Model             string `json:"model"`
		ReasoningEffort   string `json:"reasoning_effort"`
		Branch            string `json:"branch"`
		Prompt            string `json:"prompt"`
		RequirePermission bool   `json:"require_permission"`
	}
	if !readJSON(w, r, &req) {
		return
	}

	agentID := strings.TrimSpace(req.AgentID)
	if agentID == "" {
		if projAgentID := strings.TrimSpace(proj.AgentID); projAgentID != "" {
			agentID = projAgentID
		} else {
			agentID = strings.TrimSpace(task.TargetAgentID)
		}
	}
	provider := firstNonEmpty(req.Provider, task.TargetProvider, proj.DefaultProvider, "shell")
	branch := strings.TrimSpace(req.Branch)
	if branch == "" {
		branch = fmt.Sprintf("task/%s", task.ID[:8])
	}

	ws, err := s.provisionWorkspace(r.Context(), p.User.ID, proj, agentID, "Task: "+task.Title, branch)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		if provider == "shell" && strings.TrimSpace(task.Description) != "" {
			prompt = task.Description
		} else {
			prompt = fmt.Sprintf("Task: %s\n\n%s", task.Title, task.Description)
		}
	}

	effectivePrompt := buildTaskAttemptEffectivePrompt(task, provider, prompt)
	sess, err := s.startAgentSessionEx(r.Context(), p.User.ID, agentSessionStartOpts{
		WorkspaceID:       ws.ID,
		ProjectID:         ws.ProjectID,
		AgentID:           ws.AgentID,
		WorkDir:           ws.WorktreePath,
		TaskID:            task.ID,
		Provider:          provider,
		Model:             req.Model,
		ReasoningEffort:   hub.NormalizeEffortValue(req.ReasoningEffort),
		Title:             task.Title,
		DisplayPrompt:     prompt,
		EffectivePrompt:   effectivePrompt,
		RequirePermission: req.RequirePermission,
	})
	if err != nil {
		task.Status = "needs_attention"
		task.AgentStatus = "failed"
		task.AutomationNote = store.SanitizeAutomationNote("エージェント起動に失敗: " + err.Error())
		if updatedTask, uerr := s.store.UpdateTask(r.Context(), p.User.ID, task); uerr == nil {
			s.hub.Events().Publish(p.User.ID, "task.updated", updatedTask)
		}
		handleStoreErr(w, err)
		return
	}

	attempt, err := s.store.CreateTaskAttempt(r.Context(), p.User.ID, store.TaskAttempt{
		TaskID:      task.ID,
		WorkspaceID: ws.ID,
		SessionID:   sess.ID,
		AgentID:     ws.AgentID,
		Provider:    provider,
		Branch:      ws.Branch,
		Status:      "running",
	})
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	task.Status = "in_progress"
	task.ActiveWorkspaceID = ws.ID
	task.ActiveSessionID = sess.ID
	task.TargetAgentID = ws.AgentID
	task.TargetProvider = provider
	task.AgentStatus = "running"
	task.AutomationNote = ""
	updatedTask, _ := s.store.UpdateTask(r.Context(), p.User.ID, task)
	s.hub.Events().Publish(p.User.ID, "task.updated", updatedTask)
	s.store.RecordAudit(r.Context(), p.User.ID, "user", "task.attempt.start", "task", task.ID, s.clientIP(r), map[string]any{
		"attempt_id": attempt.ID,
		"provider":   provider,
		"branch":     ws.Branch,
	})

	writeJSON(w, http.StatusCreated, map[string]any{
		"task":      updatedTask,
		"attempt":   attempt,
		"workspace": ws,
		"session":   sess,
	})
}

// Inline Diff Review Comments -> Send Feedback directly back to the Coding Agent

func (s *Server) handleListReviewComments(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	comments, err := s.store.ListReviewComments(r.Context(), p.User.ID, r.PathValue("id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"comments": comments})
}

func (s *Server) handleCreateReviewComment(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	wsID := r.PathValue("id")
	if _, err := s.resources.GetWorkspace(r.Context(), p.User.ID, wsID); err != nil {
		handleStoreErr(w, err)
		return
	}
	var req struct {
		TaskID     string `json:"task_id"`
		FilePath   string `json:"file_path"`
		LineNumber int    `json:"line_number"`
		Body       string `json:"body"`
	}
	if !readJSON(w, r, &req) || strings.TrimSpace(req.FilePath) == "" || strings.TrimSpace(req.Body) == "" {
		writeError(w, http.StatusBadRequest, "file_path and body are required")
		return
	}
	req.TaskID = strings.TrimSpace(req.TaskID)
	if req.TaskID != "" {
		if _, err := s.resources.GetTask(r.Context(), p.User.ID, req.TaskID); err != nil {
			writeError(w, http.StatusBadRequest, "task not found")
			return
		}
	}
	c, err := s.resources.CreateReviewComment(r.Context(), p.User.ID, store.ReviewComment{
		TaskID:      req.TaskID,
		WorkspaceID: wsID,
		FilePath:    strings.TrimSpace(req.FilePath),
		LineNumber:  req.LineNumber,
		Body:        strings.TrimSpace(req.Body),
		Status:      "open",
	})
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, c)
}

func (s *Server) handleSendCommentsToAgent(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	wsID := r.PathValue("id")
	ws, err := s.store.GetWorkspace(r.Context(), p.User.ID, wsID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	var req struct {
		SessionID string `json:"session_id"`
		Provider  string `json:"provider"`
	}
	if !readJSON(w, r, &req) {
		return
	}

	comments, err := s.store.ListReviewComments(r.Context(), p.User.ID, wsID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	var sb strings.Builder
	sb.WriteString("Please address the following inline code review comments:\n")
	sentIDs := []string{}
	for _, c := range comments {
		if c.Status == "open" {
			fmt.Fprintf(&sb, "- %s:%d — %s\n", c.FilePath, c.LineNumber, c.Body)
			sentIDs = append(sentIDs, c.ID)
		}
	}
	if len(sentIDs) == 0 {
		writeError(w, http.StatusBadRequest, "no open review comments to send")
		return
	}

	var sess store.AgentSession
	if req.SessionID != "" {
		sess, err = s.store.GetAgentSession(r.Context(), p.User.ID, req.SessionID)
		if err != nil {
			handleStoreErr(w, err)
			return
		}
		if sess.WorkspaceID != "" && sess.WorkspaceID != ws.ID {
			writeError(w, http.StatusBadRequest, "session does not belong to this workspace")
			return
		}
		ev, _ := s.store.AppendSessionEvent(r.Context(), p.User.ID, sess.ID, "user_prompt", map[string]any{"text": sb.String()})
		s.hub.Events().Publish(p.User.ID, "session.event", ev)
		_ = s.store.UpdateAgentSessionStatus(r.Context(), p.User.ID, sess.ID, "running")
		rpcCtx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		if err := s.hub.Call(rpcCtx, p.User.ID, ws.AgentID, "session.start", map[string]any{
			"session_id":    sess.ID,
			"task_id":       sess.TaskID,
			"worktree_path": ws.WorktreePath,
			"provider":      firstNonEmpty(req.Provider, sess.Provider, "shell"),
			"prompt":        sb.String(),
		}, nil); err != nil {
			handleStoreErr(w, err)
			return
		}
	} else {
		sess, err = s.startCodingSession(r.Context(), p.User.ID, ws, "", firstNonEmpty(req.Provider, "shell"), "", "", "Review Feedback", sb.String(), false)
		if err != nil {
			handleStoreErr(w, err)
			return
		}
	}

	for _, id := range sentIDs {
		_ = s.store.UpdateReviewCommentStatus(r.Context(), p.User.ID, id, "sent_to_agent")
	}
	writeJSON(w, http.StatusOK, map[string]any{"session": sess, "sent_count": len(sentIDs)})
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// Kanban Workspaces (Saved board views with CEL filters, column customization, and parent issue grouping)

func sanitizeKanbanColumns(cols []store.KanbanColumnConfig) ([]store.KanbanColumnConfig, error) {
	if len(cols) == 0 {
		return []store.KanbanColumnConfig{}, nil
	}
	seen := make(map[string]bool)
	out := make([]store.KanbanColumnConfig, 0, len(cols))
	for _, c := range cols {
		id := strings.TrimSpace(c.ID)
		if !reKanbanColumnID.MatchString(id) || seen[id] {
			continue
		}
		seen[id] = true
		label := strings.TrimSpace(c.Label)
		if label == "" {
			label = id
		}
		celExpr := strings.TrimSpace(c.CEL)
		if err := kanban.ValidateCEL(celExpr); err != nil {
			return nil, fmt.Errorf("invalid column CEL for %q: %w", label, err)
		}
		color := strings.ToLower(strings.TrimSpace(c.Color))
		if !validKanbanColumnColors[color] {
			color = ""
		}
		out = append(out, store.KanbanColumnConfig{
			ID:     id,
			Label:  label,
			CEL:    celExpr,
			Color:  color,
			Hidden: c.Hidden,
		})
	}
	return out, nil
}

func (s *Server) handleListKanbanWorkspaces(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	items, err := s.resources.ListKanbanWorkspaces(r.Context(), p.User.ID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	for i := range items {
		s.ensureWorkspaceDefaultSchedulesLoaded(r.Context(), p.User.ID, &items[i])
		items[i] = s.ensureWorkspacePlaybooksSeeded(r.Context(), p.User.ID, items[i])
		if items[i].Schedules == nil {
			items[i].Schedules = []store.KanbanScheduleTask{}
		}
		if items[i].Playbooks == nil {
			items[i].Playbooks = []store.KanbanPlaybook{}
		}
		if items[i].AllowedModels == nil {
			items[i].AllowedModels = []store.KanbanWorkspaceModelChoice{}
		}
	}
	s.populateKanbanWorkspaceMatches(r.Context(), p.User.ID, items)
	writeJSON(w, http.StatusOK, map[string]any{"workspaces": items})
}

func (s *Server) handleCreateKanbanWorkspace(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	var req store.KanbanWorkspace
	if !readJSON(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Description = strings.TrimSpace(req.Description)
	req.ProjectID = strings.TrimSpace(req.ProjectID)
	req.ProjectIDs = normalizeProjectIDs(req.ProjectIDs)
	req.ProjectCEL = strings.TrimSpace(req.ProjectCEL)
	req.GitHubRepo = strings.TrimSpace(req.GitHubRepo)
	req.FilterCEL = strings.TrimSpace(req.FilterCEL)
	req.DefaultSort = store.NormalizeKanbanDefaultSort(req.DefaultSort)
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "workspace name is required")
		return
	}
	if req.ProjectID != "" {
		if _, err := s.resources.GetProject(r.Context(), p.User.ID, req.ProjectID); err != nil {
			writeError(w, http.StatusBadRequest, "project not found")
			return
		}
	}
	for _, pid := range req.ProjectIDs {
		if _, err := s.resources.GetProject(r.Context(), p.User.ID, pid); err != nil {
			writeError(w, http.StatusBadRequest, "project not found")
			return
		}
	}
	if err := kanban.ValidateProjectCEL(req.ProjectCEL); err != nil {
		writeError(w, http.StatusBadRequest, "invalid project CEL filter: "+err.Error())
		return
	}
	if req.GitHubRepo != "" {
		norm, err := kanban.ParseGitHubRepo(req.GitHubRepo)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		req.GitHubRepo = norm
	}
	if err := kanban.ValidateCEL(req.FilterCEL); err != nil {
		writeError(w, http.StatusBadRequest, "invalid CEL filter: "+err.Error())
		return
	}
	sanitizedCols, colErr := s.sanitizeKanbanColumnsForUser(r.Context(), p.User.ID, req.Columns)
	if colErr != nil {
		writeError(w, http.StatusBadRequest, colErr.Error())
		return
	}
	req.Columns = sanitizedCols
	sanitizedLabels, labelErr := sanitizeKanbanLabelCatalog(req.LabelCatalog)
	if labelErr != nil {
		writeError(w, http.StatusBadRequest, labelErr.Error())
		return
	}
	req.LabelCatalog = sanitizedLabels
	sanitizedSkill, skillErr := sanitizeKanbanSkillConfig(req.SkillConfig)
	if skillErr != nil {
		writeError(w, http.StatusBadRequest, skillErr.Error())
		return
	}
	req.SkillConfig = sanitizedSkill
	sanitizedAllowed, allowedErr := sanitizeWorkspaceAllowedModels(req.AllowedModels)
	if allowedErr != nil {
		writeError(w, http.StatusBadRequest, allowedErr.Error())
		return
	}
	req.AllowedModels = sanitizedAllowed
	req.ChatSessionID = ""

	if req.Schedules == nil {
		// Newly created workspace with schedules omitted: populate profile default tasks.
		// Core defaults are enabled only when caller holds workspace:write scope (preventing PAT escalation).
		req.Schedules = []store.KanbanScheduleTask{}
		kanban.MergeDefaultKanbanSchedules(&req, p.HasScope("workspace:write"))
	} else {
		if hasEnabledSchedule(req.Schedules) && !p.HasScope("workspace:write") {
			writeError(w, http.StatusForbidden, "token lacks workspace:write scope to enable scheduled agent execution")
			return
		}
		sanitizedScheds, schedErr := s.sanitizeKanbanSchedulesForUser(r.Context(), p.User.ID, req.Schedules)
		if schedErr != nil {
			writeError(w, http.StatusBadRequest, schedErr.Error())
			return
		}
		req.Schedules = sanitizedScheds
		req.SchedulesSeeded = true
	}

	if req.Playbooks == nil {
		req.Playbooks = kanban.DefaultPlaybooksForProfile(inferPlaybookProfile(req))
		req.PlaybooksSeeded = true
	} else {
		sanitizedPBs, pbErr := kanban.SanitizePlaybooks(req.Playbooks)
		if pbErr != nil {
			writeError(w, http.StatusBadRequest, pbErr.Error())
			return
		}
		req.Playbooks = sanitizedPBs
		req.PlaybooksSeeded = true
	}

	created, err := s.resources.CreateKanbanWorkspace(r.Context(), p.User.ID, req)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if created.SkillConfig.Enabled && created.SkillConfig.AutoCommit {
		if syncState, serr := s.syncKanbanWorkspaceSkills(r.Context(), p, created, nil, "", nil, s.clientIP(r)); serr == nil {
			created.SyncState = syncState
		}
	}
	one := []store.KanbanWorkspace{created}
	s.populateKanbanWorkspaceMatches(r.Context(), p.User.ID, one)
	created = one[0]
	s.hub.Events().Publish(p.User.ID, "kanban_workspace.created", created)
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateKanbanWorkspace(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	existing, err := s.resources.GetKanbanWorkspace(r.Context(), p.User.ID, r.PathValue("id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	prevSyncedIDs := make([]string, 0, len(existing.SyncState.Repos))
	for _, rs := range existing.SyncState.Repos {
		if rs.ProjectID != "" && (rs.Status == "synced" || rs.Status == "no_change") {
			prevSyncedIDs = append(prevSyncedIDs, rs.ProjectID)
		}
	}
	var patch struct {
		ProjectID     *string                     `json:"project_id"`
		ProjectIDs    *[]string                   `json:"project_ids"`
		ProjectCEL    *string                     `json:"project_cel"`
		Name          *string                     `json:"name"`
		Description   *string                     `json:"description"`
		GitHubRepo    *string                     `json:"github_repo"`
		FilterCEL     *string                     `json:"filter_cel"`
		GroupByParent *bool                       `json:"group_by_parent"`
		DefaultSort   *string                     `json:"default_sort"`
		Columns       *[]store.KanbanColumnConfig `json:"columns"`
		LabelCatalog  *[]store.KanbanLabelDef             `json:"label_catalog"`
		SkillConfig   *store.KanbanSkillConfig            `json:"skill_config"`
		Schedules     *[]store.KanbanScheduleTask         `json:"schedules"`
		Playbooks     *[]store.KanbanPlaybook             `json:"playbooks"`
		AllowedModels *[]store.KanbanWorkspaceModelChoice `json:"allowed_models"`
		Position      *int                                `json:"position"`
	}
	if !readJSON(w, r, &patch) {
		return
	}
	next := existing
	if patch.ProjectID != nil {
		next.ProjectID = strings.TrimSpace(*patch.ProjectID)
	}
	if patch.ProjectIDs != nil {
		next.ProjectIDs = normalizeProjectIDs(*patch.ProjectIDs)
	}
	if patch.ProjectCEL != nil {
		next.ProjectCEL = strings.TrimSpace(*patch.ProjectCEL)
	}
	if patch.Name != nil {
		if name := strings.TrimSpace(*patch.Name); name != "" {
			next.Name = name
		}
	}
	if patch.Description != nil {
		next.Description = strings.TrimSpace(*patch.Description)
	}
	if patch.GitHubRepo != nil {
		next.GitHubRepo = strings.TrimSpace(*patch.GitHubRepo)
	}
	if patch.FilterCEL != nil {
		next.FilterCEL = strings.TrimSpace(*patch.FilterCEL)
	}
	if patch.GroupByParent != nil {
		next.GroupByParent = *patch.GroupByParent
	}
	if patch.DefaultSort != nil {
		next.DefaultSort = store.NormalizeKanbanDefaultSort(*patch.DefaultSort)
	}
	if patch.Columns != nil {
		sanitizedCols, colErr := s.sanitizeKanbanColumnsForUser(r.Context(), p.User.ID, *patch.Columns)
		if colErr != nil {
			writeError(w, http.StatusBadRequest, colErr.Error())
			return
		}
		next.Columns = sanitizedCols
	}
	if patch.LabelCatalog != nil {
		sanitizedLabels, labelErr := sanitizeKanbanLabelCatalog(*patch.LabelCatalog)
		if labelErr != nil {
			writeError(w, http.StatusBadRequest, labelErr.Error())
			return
		}
		next.LabelCatalog = sanitizedLabels
	}
	if patch.SkillConfig != nil {
		sanitizedSkill, skillErr := sanitizeKanbanSkillConfig(*patch.SkillConfig)
		if skillErr != nil {
			writeError(w, http.StatusBadRequest, skillErr.Error())
			return
		}
		next.SkillConfig = sanitizedSkill
	}
	if patch.Schedules != nil {
		if hasEnabledSchedule(*patch.Schedules) && !p.HasScope("workspace:write") {
			writeError(w, http.StatusForbidden, "token lacks workspace:write scope to enable scheduled agent execution")
			return
		}
		sanitizedScheds, schedErr := s.sanitizeKanbanSchedulesForUser(r.Context(), p.User.ID, *patch.Schedules)
		if schedErr != nil {
			writeError(w, http.StatusBadRequest, schedErr.Error())
			return
		}
		next.Schedules = sanitizedScheds
		next.SchedulesSeeded = true
	}
	if patch.Playbooks != nil {
		sanitizedPBs, pbErr := kanban.SanitizePlaybooks(*patch.Playbooks)
		if pbErr != nil {
			writeError(w, http.StatusBadRequest, pbErr.Error())
			return
		}
		next.Playbooks = sanitizedPBs
		next.PlaybooksSeeded = true
	}
	if patch.AllowedModels != nil {
		sanitizedAllowed, allowedErr := sanitizeWorkspaceAllowedModels(*patch.AllowedModels)
		if allowedErr != nil {
			writeError(w, http.StatusBadRequest, allowedErr.Error())
			return
		}
		next.AllowedModels = sanitizedAllowed
	}
	if patch.Position != nil {
		next.Position = *patch.Position
	}

	if next.ProjectID != "" && next.ProjectID != existing.ProjectID {
		if _, err := s.resources.GetProject(r.Context(), p.User.ID, next.ProjectID); err != nil {
			writeError(w, http.StatusBadRequest, "project not found")
			return
		}
	}
	for _, pid := range next.ProjectIDs {
		if _, err := s.resources.GetProject(r.Context(), p.User.ID, pid); err != nil {
			writeError(w, http.StatusBadRequest, "project not found")
			return
		}
	}
	if err := kanban.ValidateProjectCEL(next.ProjectCEL); err != nil {
		writeError(w, http.StatusBadRequest, "invalid project CEL filter: "+err.Error())
		return
	}
	if next.GitHubRepo != "" {
		norm, err := kanban.ParseGitHubRepo(next.GitHubRepo)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		next.GitHubRepo = norm
	}
	if err := kanban.ValidateCEL(next.FilterCEL); err != nil {
		writeError(w, http.StatusBadRequest, "invalid CEL filter: "+err.Error())
		return
	}

	updated, err := s.resources.UpdateKanbanWorkspace(r.Context(), p.User.ID, next)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	shouldAutoSync := updated.SkillConfig.AutoCommit && (updated.SkillConfig.Enabled || len(prevSyncedIDs) > 0)
	if shouldAutoSync {
		if syncState, serr := s.syncKanbanWorkspaceSkills(r.Context(), p, updated, prevSyncedIDs, "", nil, s.clientIP(r)); serr == nil {
			updated.SyncState = syncState
		}
	}
	one := []store.KanbanWorkspace{updated}
	s.populateKanbanWorkspaceMatches(r.Context(), p.User.ID, one)
	updated = one[0]
	s.hub.Events().Publish(p.User.ID, "kanban_workspace.updated", updated)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteKanbanWorkspace(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	id := r.PathValue("id")
	if err := s.resources.DeleteKanbanWorkspace(r.Context(), p.User.ID, id); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.hub.Events().Publish(p.User.ID, "kanban_workspace.deleted", map[string]string{"id": id})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// CEL Auto-Generation endpoint

func (s *Server) handleGenerateKanbanCEL(w http.ResponseWriter, r *http.Request) {
	var req kanban.CELGenerateRequest
	if !readJSON(w, r, &req) {
		return
	}
	if strings.EqualFold(strings.TrimSpace(req.Target), "project") {
		res := kanban.GenerateProjectCEL(kanban.ProjectCELGenerateRequest{
			Prompt:            req.Prompt,
			AvailableProjects: req.AvailableProjects,
			IncludeProjects:   req.IncludeProjects,
			ExcludeProjects:   req.ExcludeProjects,
			NamePrefixes:      req.NamePrefixes,
			PathPrefixes:      req.PathPrefixes,
			RepoPrefixes:      req.RepoPrefixes,
			Providers:         req.Providers,
			MatchMode:         req.MatchMode,
		})
		writeJSON(w, http.StatusOK, res)
		return
	}
	res := kanban.GenerateCEL(req)
	writeJSON(w, http.StatusOK, res)
}

// GitHub Issue Sync -> Kanban Tasks (with automatic Parent Issue resolution & optional CEL filter)

func (s *Server) handleSyncGitHubIssues(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	var req struct {
		ProjectID   string `json:"project_id"`
		GitHubRepo  string `json:"github_repo"`
		GitHubToken string `json:"github_token"`
		State       string `json:"state"`
		Labels      string `json:"labels"`
		FilterCEL   string `json:"filter_cel"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	req.ProjectID = strings.TrimSpace(req.ProjectID)
	if req.ProjectID == "" {
		writeError(w, http.StatusBadRequest, "project_id is required")
		return
	}
	proj, err := s.resources.GetProject(r.Context(), p.User.ID, req.ProjectID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	repoInput := firstNonEmpty(req.GitHubRepo, proj.RepoURL)
	normRepo, err := kanban.ParseGitHubRepo(repoInput)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	filterCEL := strings.TrimSpace(req.FilterCEL)
	if err := kanban.ValidateCEL(filterCEL); err != nil {
		writeError(w, http.StatusBadRequest, "invalid CEL filter: "+err.Error())
		return
	}

	token := strings.TrimSpace(req.GitHubToken)
	if token == "" {
		token = strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
	}
	state := strings.TrimSpace(req.State)
	if state == "" {
		state = "all"
	}

	fetchCtx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	issues, err := kanban.FetchGitHubIssues(fetchCtx, s.githubHTTPClient, s.githubAPIBaseURL, normRepo, token, state, req.Labels)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}

	parents := kanban.ResolveGitHubIssueParents(issues)
	existingTasks, err := s.resources.ListTasks(r.Context(), p.User.ID, proj.ID, "")
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	byIssueNum := make(map[int]store.Task)
	for _, t := range existingTasks {
		if t.GitHubIssueNumber > 0 && (t.GitHubRepo == "" || strings.EqualFold(t.GitHubRepo, normRepo)) {
			byIssueNum[t.GitHubIssueNumber] = t
		}
	}

	importedCount := 0
	updatedCount := 0
	synced := make([]store.Task, 0, len(issues))

	for _, iss := range issues {
		labels := make([]string, 0, len(iss.Labels))
		for _, l := range iss.Labels {
			if name := strings.TrimSpace(l.Name); name != "" {
				labels = append(labels, name)
			}
		}
		parentRef := parents[iss.Number]
		mappedStatus := kanban.MapGitHubIssueStatus(iss.State, labels)
		mappedPriority := kanban.MapGitHubIssuePriority(labels)

		if filterCEL != "" {
			matched, evalErr := kanban.EvalCEL(filterCEL, kanban.IssueContext{
				Title:             iss.Title,
				Description:       iss.Body,
				Status:            mappedStatus,
				Priority:          mappedPriority,
				Labels:            labels,
				Provider:          firstNonEmpty(proj.DefaultProvider, "claude"),
				GitHubRepo:        normRepo,
				GitHubIssueNumber: iss.Number,
				GitHubIssueState:  iss.State,
				ParentIssueNumber: parentRef.Number,
				ParentIssueTitle:  parentRef.Title,
			})
			if evalErr != nil || !matched {
				continue
			}
		}

		if cur, exists := byIssueNum[iss.Number]; exists {
			beforeSync := cur
			cur.Title = iss.Title
			cur.Description = iss.Body
			cur.Labels = labels
			cur.GitHubRepo = normRepo
			cur.GitHubIssueNumber = iss.Number
			cur.GitHubIssueURL = iss.HTMLURL
			cur.GitHubIssueState = iss.State
			if strings.EqualFold(iss.State, "closed") {
				cur.Status = "done"
			} else if kanban.HasExplicitWorkflowLabel(labels) {
				cur.Status = mappedStatus
			}
			if parentRef.Number > 0 {
				cur.ParentIssueNumber = parentRef.Number
				if parentRef.Title != "" {
					cur.ParentIssueTitle = parentRef.Title
				}
				if parentRef.URL != "" {
					cur.ParentIssueURL = parentRef.URL
				}
			}
			upd, uerr := s.resources.UpdateTask(r.Context(), p.User.ID, cur)
			if uerr != nil {
				handleStoreErr(w, uerr)
				return
			}
			updatedCount++
			synced = append(synced, upd)
			s.triggerKanbanColumnHooks(p.User.ID, &beforeSync, upd, hookDispatchOptions{Source: "github_sync"})
		} else {
			newTask := store.Task{
				ProjectID:         proj.ID,
				Title:             iss.Title,
				Description:       iss.Body,
				Status:            mappedStatus,
				Priority:          mappedPriority,
				Labels:            labels,
				TargetAgentID:     proj.AgentID,
				TargetProvider:    firstNonEmpty(proj.DefaultProvider, "claude"),
				GitHubRepo:        normRepo,
				GitHubIssueNumber: iss.Number,
				GitHubIssueURL:    iss.HTMLURL,
				GitHubIssueState:  iss.State,
				ParentIssueNumber: parentRef.Number,
				ParentIssueTitle:  parentRef.Title,
				ParentIssueURL:    parentRef.URL,
			}
			created, cerr := s.resources.CreateTask(r.Context(), p.User.ID, newTask)
			if cerr != nil {
				handleStoreErr(w, cerr)
				return
			}
			importedCount++
			synced = append(synced, created)
			s.triggerKanbanColumnHooks(p.User.ID, nil, created, hookDispatchOptions{Source: "github_sync"})
		}
	}

	s.hub.Events().Publish(p.User.ID, "task.updated", map[string]any{
		"github_repo": normRepo,
		"imported":    importedCount,
		"updated":     updatedCount,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"github_repo": normRepo,
		"imported":    importedCount,
		"updated":     updatedCount,
		"total":       len(synced),
		"tasks":       synced,
	})
}

type resolvedProjectRemote struct {
	ProjectID     string `json:"project_id"`
	ProjectName   string `json:"project_name"`
	RemoteName    string `json:"remote_name,omitempty"`
	RepoURL       string `json:"repo_url,omitempty"`
	GitHubRepo    string `json:"github_repo,omitempty"`
	DefaultBranch string `json:"default_branch,omitempty"`
	Source        string `json:"source"` // "project" | "git_remote" | "none"
}

func (s *Server) handleResolveProjectRemotes(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	var req struct {
		ProjectIDs []string `json:"project_ids"`
		Refresh    bool     `json:"refresh"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	projects, err := s.resources.ListProjects(r.Context(), p.User.ID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	wantedIDs := normalizeProjectIDs(req.ProjectIDs)
	wantedSet := make(map[string]bool, len(wantedIDs))
	for _, id := range wantedIDs {
		wantedSet[id] = true
	}

	remotes := make(map[string]resolvedProjectRemote)
	for _, proj := range projects {
		if len(wantedSet) > 0 && !wantedSet[proj.ID] {
			continue
		}
		res := resolvedProjectRemote{
			ProjectID:     proj.ID,
			ProjectName:   proj.Name,
			RepoURL:       strings.TrimSpace(proj.RepoURL),
			DefaultBranch: strings.TrimSpace(proj.DefaultBranch),
			Source:        "none",
		}
		if res.RepoURL != "" {
			res.Source = "project"
		}
		if (res.RepoURL == "" || req.Refresh) && strings.TrimSpace(proj.AgentID) != "" && strings.TrimSpace(proj.RepoPath) != "" && s.rpc != nil {
			rpcCtx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			var gitRes hub.GitRemoteResult
			rpcErr := s.rpc.Call(rpcCtx, p.User.ID, proj.AgentID, "git.remote", hub.GitRemoteParams{RepoPath: proj.RepoPath}, &gitRes)
			cancel()
			if rpcErr == nil && strings.TrimSpace(gitRes.RepoURL) != "" {
				res.RemoteName = strings.TrimSpace(gitRes.RemoteName)
				res.RepoURL = strings.TrimSpace(gitRes.RepoURL)
				if strings.TrimSpace(gitRes.DefaultBranch) != "" {
					res.DefaultBranch = strings.TrimSpace(gitRes.DefaultBranch)
				}
				res.Source = "git_remote"
				if strings.TrimSpace(proj.RepoURL) != res.RepoURL {
					updatedProj := proj
					updatedProj.RepoURL = res.RepoURL
					if updatedProj.DefaultBranch == "" && res.DefaultBranch != "" {
						updatedProj.DefaultBranch = res.DefaultBranch
					}
					_, _ = s.resources.UpdateProject(r.Context(), p.User.ID, updatedProj)
				}
			}
		}
		if res.RepoURL != "" {
			if ghRepo, parseErr := kanban.ParseGitHubRepo(res.RepoURL); parseErr == nil {
				res.GitHubRepo = ghRepo
			}
		}
		remotes[proj.ID] = res
	}

	writeJSON(w, http.StatusOK, map[string]any{"remotes": remotes})
}
