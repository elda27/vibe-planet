package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/kanban"
	"github.com/elda27/vibe-planet/internal/store"
)

// handleMCP exposes a tenant-isolated Model Context Protocol (MCP) JSON-RPC 2.0 server
// allowing external coding agents (Claude Code, Codex, Cursor, etc.) to inspect and orchestrate
// only the authenticated user's projects, agents, workspaces, and Kanban tasks.
func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if !p.HasScope("mcp:access") {
		writeError(w, http.StatusForbidden, "token lacks mcp:access scope")
		return
	}

	var req struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      any             `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	if !readJSON(w, r, &req) {
		return
	}

	reply := func(result any) {
		writeJSON(w, http.StatusOK, map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  result,
		})
	}
	replyErr := func(code int, msg string) {
		writeJSON(w, http.StatusOK, map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"error":   map[string]any{"code": code, "message": msg},
		})
	}

	switch req.Method {
	case "initialize":
		reply(map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]string{"name": "vibe-planet-mcp", "version": "1.0.0"},
		})

	case "tools/list":
		reply(map[string]any{
			"tools": []map[string]any{
				{"name": "list_projects", "description": "List the authenticated user's Paseo/Kanban projects (pass kanban_workspace_id to scope strictly to projects inside that Workspace)", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"kanban_workspace_id": map[string]any{"type": "string"}}}},
				{"name": "list_kanban_workspaces", "description": "List Kanban Workspaces (project-aggregating workspaces scoped by Project CEL)", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}},
				{"name": "list_agents", "description": "List the authenticated user's enrolled mTLS agents and online status", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}},
				{"name": "list_tasks", "description": "List Kanban tasks (optionally aggregated by kanban_workspace_id or filtered by project_id/status)", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"kanban_workspace_id": map[string]any{"type": "string"}, "project_id": map[string]any{"type": "string"}, "status": map[string]any{"type": "string"}}}},
				{"name": "create_task", "description": "Create a new Kanban task in a project with explicit completion_criteria (check existing tasks via list_tasks first to avoid duplicates; use parent_task_id + route:followup to spin off remaining/follow-up items)", "inputSchema": map[string]any{"type": "object", "required": []string{"project_id", "title"}, "properties": map[string]any{"project_id": map[string]any{"type": "string"}, "title": map[string]any{"type": "string"}, "description": map[string]any{"type": "string"}, "priority": map[string]any{"type": "string"}, "status": map[string]any{"type": "string"}, "labels": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}, "parent_task_id": map[string]any{"type": "string"}, "automation_note": map[string]any{"type": "string"}, "completion_criteria": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}, "decision_brief": map[string]any{"type": "object"}}}},
				{"name": "update_task", "description": "Update an existing Kanban task's status, priority, labels (replace or add/remove), completion_criteria, decision_brief, parent_task_id, or automation note (set status='done' once completion_criteria are met and spin off any remaining items with create_task)", "inputSchema": map[string]any{"type": "object", "required": []string{"task_id"}, "properties": map[string]any{"task_id": map[string]any{"type": "string"}, "title": map[string]any{"type": "string"}, "description": map[string]any{"type": "string"}, "status": map[string]any{"type": "string"}, "priority": map[string]any{"type": "string"}, "labels": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}, "add_labels": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}, "remove_labels": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}, "parent_task_id": map[string]any{"type": "string"}, "automation_note": map[string]any{"type": "string"}, "completion_criteria": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}, "decision_brief": map[string]any{"type": "object"}}}},
				{"name": "move_task", "description": "Move a Kanban task to another workflow state column (e.g. needs_attention, todo, in_progress, in_review, done)", "inputSchema": map[string]any{"type": "object", "required": []string{"task_id", "status"}, "properties": map[string]any{"task_id": map[string]any{"type": "string"}, "status": map[string]any{"type": "string"}}}},
				{"name": "upsert_workspace_schedule", "description": "Create or update an autonomous recurring schedule in a Workspace (provider/model must match workspace allowed_models)", "inputSchema": map[string]any{"type": "object", "required": []string{"kanban_workspace_id", "name", "cron_expr", "prompt"}, "properties": map[string]any{"kanban_workspace_id": map[string]any{"type": "string"}, "id": map[string]any{"type": "string"}, "name": map[string]any{"type": "string"}, "description": map[string]any{"type": "string"}, "cron_expr": map[string]any{"type": "string"}, "timezone": map[string]any{"type": "string"}, "execution_mode": map[string]any{"type": "string"}, "provider": map[string]any{"type": "string"}, "model": map[string]any{"type": "string"}, "reasoning_effort": map[string]any{"type": "string"}, "enabled": map[string]any{"type": "boolean"}, "prompt": map[string]any{"type": "string"}}}},
				{"name": "delete_workspace_schedule", "description": "Delete a recurring schedule from a Workspace", "inputSchema": map[string]any{"type": "object", "required": []string{"kanban_workspace_id", "schedule_id"}, "properties": map[string]any{"kanban_workspace_id": map[string]any{"type": "string"}, "schedule_id": map[string]any{"type": "string"}}}},
			},
		})

	case "tools/call":
		var call struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &call); err != nil {
			replyErr(-32602, "invalid params")
			return
		}
		strArg := func(k string) string {
			v, _ := call.Arguments[k].(string)
			return v
		}
		strSliceArg := func(k string) ([]string, bool) {
			raw, exists := call.Arguments[k]
			if !exists {
				return nil, false
			}
			arr, ok := raw.([]any)
			if !ok {
				return nil, true
			}
			out := make([]string, 0, len(arr))
			for _, item := range arr {
				if s, ok := item.(string); ok {
					if trimmed := strings.TrimSpace(s); trimmed != "" {
						out = append(out, trimmed)
					}
				}
			}
			return out, true
		}
		var data any
		var err error
		switch call.Name {
		case "list_projects":
			kwID := strings.TrimSpace(strArg("kanban_workspace_id"))
			if kwID != "" {
				var kw store.KanbanWorkspace
				kw, err = s.resources.GetKanbanWorkspace(r.Context(), p.User.ID, kwID)
				if err == nil {
					projects, perr := s.resources.ListProjects(r.Context(), p.User.ID)
					if perr != nil {
						err = perr
					} else {
						agents, _ := s.resources.ListAgents(r.Context(), p.User.ID)
						data = resolveWorkspaceProjects(kw, projects, agents)
					}
				}
			} else {
				data, err = s.resources.ListProjects(r.Context(), p.User.ID)
			}
		case "list_kanban_workspaces":
			kws, e := s.resources.ListKanbanWorkspaces(r.Context(), p.User.ID)
			if e == nil {
				s.populateKanbanWorkspaceMatches(r.Context(), p.User.ID, kws)
			}
			data, err = kws, e
		case "list_agents":
			agents, e := s.resources.ListAgents(r.Context(), p.User.ID)
			for i := range agents {
				if agents[i].Status != "revoked" && s.hub.IsOnline(p.User.ID, agents[i].ID) {
					agents[i].Status = "online"
				}
			}
			data, err = agents, e
		case "list_tasks":
			kwID := strings.TrimSpace(strArg("kanban_workspace_id"))
			if kwID != "" {
				var kw store.KanbanWorkspace
				kw, err = s.resources.GetKanbanWorkspace(r.Context(), p.User.ID, kwID)
				if err == nil {
					projects, perr := s.resources.ListProjects(r.Context(), p.User.ID)
					if perr != nil {
						err = perr
					} else {
						agents, _ := s.resources.ListAgents(r.Context(), p.User.ID)
						matched := resolveWorkspaceProjects(kw, projects, agents)
						projByID := make(map[string]store.Project, len(matched))
						for _, proj := range matched {
							projByID[proj.ID] = proj
						}
						allTasks, terr := s.resources.ListTasks(r.Context(), p.User.ID, strArg("project_id"), strArg("status"))
						if terr != nil {
							err = terr
						} else {
							filtered := make([]store.Task, 0, len(allTasks))
							for _, tk := range allTasks {
								proj, ok := projByID[tk.ProjectID]
								if !ok {
									continue
								}
								if strings.TrimSpace(kw.FilterCEL) != "" {
									okCEL, evalErr := kanban.EvalCEL(kw.FilterCEL, buildTaskIssueContext(tk, proj))
									if evalErr != nil || !okCEL {
										continue
									}
								}
								filtered = append(filtered, tk)
							}
							data = filtered
						}
					}
				}
			} else {
				data, err = s.resources.ListTasks(r.Context(), p.User.ID, strArg("project_id"), strArg("status"))
			}
		case "create_task":
			if !p.HasScope("tasks:write") {
				replyErr(-32001, "token lacks tasks:write scope")
				return
			}
			projectID := strings.TrimSpace(strArg("project_id"))
			title := strings.TrimSpace(strArg("title"))
			if projectID == "" || title == "" {
				replyErr(-32602, "project_id and title are required")
				return
			}
			if _, perr := s.resources.GetProject(r.Context(), p.User.ID, projectID); perr != nil {
				if errors.Is(perr, store.ErrNotFound) {
					replyErr(-32000, "project not found")
				} else {
					replyErr(-32000, perr.Error())
				}
				return
			}
			taskStatus := strings.TrimSpace(strArg("status"))
			if taskStatus == "" {
				taskStatus = "todo"
			} else if !store.IsValidTaskStatus(taskStatus) {
				replyErr(-32602, "invalid status")
				return
			}
			parentTaskID := strings.TrimSpace(strArg("parent_task_id"))
			if parentTaskID != "" {
				if _, pterr := s.resources.GetTask(r.Context(), p.User.ID, parentTaskID); pterr != nil {
					if errors.Is(pterr, store.ErrNotFound) {
						replyErr(-32000, "parent task not found")
					} else {
						replyErr(-32000, pterr.Error())
					}
					return
				}
			}
			labelsArg, _ := strSliceArg("labels")
			criteriaArg, _ := strSliceArg("completion_criteria")
			var briefArg *store.TaskDecisionBrief
			if rawBrief, ok := call.Arguments["decision_brief"]; ok && rawBrief != nil {
				if b, merr := json.Marshal(rawBrief); merr == nil {
					var parsed store.TaskDecisionBrief
					if uerr := json.Unmarshal(b, &parsed); uerr == nil {
						briefArg = &parsed
					}
				}
			}
			createdTask, cerr := s.resources.CreateTask(r.Context(), p.User.ID, store.Task{
				ProjectID:      projectID,
				Title:          title,
				Description:    strArg("description"),
				Priority:       strArg("priority"),
				Status:         taskStatus,
				Labels:         cleanStringList(labelsArg, 32),
				ParentTaskID:   parentTaskID,
				AutomationNote: store.SanitizeAutomationNote(strArg("automation_note")),
				DecisionBrief:  mergeTaskDecisionBrief(store.TaskDecisionBrief{}, briefArg, criteriaArg),
			})
			data, err = createdTask, cerr
			if cerr == nil {
				if s.hub != nil {
					s.hub.Events().Publish(p.User.ID, "task.created", createdTask)
				}
				s.triggerKanbanColumnHooks(p.User.ID, nil, createdTask, hookDispatchOptions{Source: "mcp"})
			}
		case "update_task":
			if !p.HasScope("tasks:write") {
				replyErr(-32001, "token lacks tasks:write scope")
				return
			}
			taskID := strings.TrimSpace(strArg("task_id"))
			if taskID == "" {
				replyErr(-32602, "task_id is required")
				return
			}
			existing, gerr := s.resources.GetTask(r.Context(), p.User.ID, taskID)
			if gerr != nil {
				if errors.Is(gerr, store.ErrNotFound) {
					replyErr(-32000, "task not found")
				} else {
					replyErr(-32000, gerr.Error())
				}
				return
			}
			next := existing
			if _, ok := call.Arguments["title"]; ok {
				if t := strings.TrimSpace(strArg("title")); t != "" {
					next.Title = t
				}
			}
			if _, ok := call.Arguments["description"]; ok {
				next.Description = strArg("description")
			}
			if _, ok := call.Arguments["status"]; ok {
				st := strings.TrimSpace(strArg("status"))
				if !store.IsValidTaskStatus(st) {
					replyErr(-32602, "invalid status")
					return
				}
				next.Status = st
			}
			if _, ok := call.Arguments["priority"]; ok {
				pr := strings.TrimSpace(strArg("priority"))
				if !store.ValidTaskPriorities[pr] {
					replyErr(-32602, "invalid priority")
					return
				}
				next.Priority = pr
			}
			if _, ok := call.Arguments["automation_note"]; ok {
				next.AutomationNote = store.SanitizeAutomationNote(strArg("automation_note"))
			}
			var briefArg *store.TaskDecisionBrief
			if rawBrief, ok := call.Arguments["decision_brief"]; ok && rawBrief != nil {
				if b, err := json.Marshal(rawBrief); err == nil {
					var parsed store.TaskDecisionBrief
					if err := json.Unmarshal(b, &parsed); err == nil {
						briefArg = &parsed
					}
				}
			}
			criteriaArg, hasCriteria := strSliceArg("completion_criteria")
			if briefArg != nil || hasCriteria {
				next.DecisionBrief = mergeTaskDecisionBrief(next.DecisionBrief, briefArg, criteriaArg)
			}
			if _, ok := call.Arguments["parent_task_id"]; ok {
				pid := strings.TrimSpace(strArg("parent_task_id"))
				if pid == existing.ID {
					replyErr(-32602, "task cannot be its own parent")
					return
				}
				if pid != "" && pid != existing.ParentTaskID {
					if _, pterr := s.resources.GetTask(r.Context(), p.User.ID, pid); pterr != nil {
						if errors.Is(pterr, store.ErrNotFound) {
							replyErr(-32000, "parent task not found")
						} else {
							replyErr(-32000, pterr.Error())
						}
						return
					}
				}
				next.ParentTaskID = pid
			}
			if replaced, ok := strSliceArg("labels"); ok {
				cleaned := cleanStringList(replaced, 32)
				if cleaned == nil {
					cleaned = []string{}
				}
				next.Labels = cleaned
			}
			addLabels, hasAdd := strSliceArg("add_labels")
			removeLabels, hasRemove := strSliceArg("remove_labels")
			if hasAdd || hasRemove {
				removeSet := make(map[string]bool, len(removeLabels))
				for _, rl := range removeLabels {
					removeSet[strings.ToLower(strings.TrimSpace(rl))] = true
				}
				seen := make(map[string]bool)
				merged := make([]string, 0, len(next.Labels)+len(addLabels))
				for _, l := range next.Labels {
					key := strings.ToLower(strings.TrimSpace(l))
					if key == "" || removeSet[key] || seen[key] {
						continue
					}
					seen[key] = true
					merged = append(merged, strings.TrimSpace(l))
				}
				for _, al := range addLabels {
					key := strings.ToLower(strings.TrimSpace(al))
					if key == "" || removeSet[key] || seen[key] {
						continue
					}
					seen[key] = true
					merged = append(merged, strings.TrimSpace(al))
				}
				next.Labels = merged
			}
			updatedTask, uerr := s.resources.UpdateTask(r.Context(), p.User.ID, next)
			data, err = updatedTask, uerr
			if uerr == nil {
				if s.hub != nil {
					s.hub.Events().Publish(p.User.ID, "task.updated", updatedTask)
				}
				s.triggerKanbanColumnHooks(p.User.ID, &existing, updatedTask, hookDispatchOptions{Source: "mcp"})
			}
		case "move_task":
			if !p.HasScope("tasks:write") {
				replyErr(-32001, "token lacks tasks:write scope")
				return
			}
			nextStatus := strings.TrimSpace(strArg("status"))
			if !store.IsValidTaskStatus(nextStatus) {
				replyErr(-32602, "invalid status")
				return
			}
			taskID := strArg("task_id")
			beforeTask, _ := s.resources.GetTask(r.Context(), p.User.ID, taskID)
			movedTask, merr := s.resources.MoveTask(r.Context(), p.User.ID, taskID, nextStatus, 0)
			data, err = movedTask, merr
			if merr == nil {
				if beforeTask.ID != "" {
					s.triggerKanbanColumnHooks(p.User.ID, &beforeTask, movedTask, hookDispatchOptions{Source: "mcp"})
				} else {
					s.triggerKanbanColumnHooks(p.User.ID, nil, movedTask, hookDispatchOptions{Source: "mcp"})
				}
			}
		case "upsert_workspace_schedule":
			if !p.HasScope("tasks:write") || !p.HasScope("workspace:write") {
				replyErr(-32001, "token lacks tasks:write and workspace:write scopes")
				return
			}
			kwID := strings.TrimSpace(strArg("kanban_workspace_id"))
			if kwID == "" {
				replyErr(-32602, "kanban_workspace_id is required")
				return
			}
			enabled := true
			if rawEn, ok := call.Arguments["enabled"].(bool); ok {
				enabled = rawEn
			}
			res := s.executeWorkspaceActions(r.Context(), p.User.ID, kwID, "workspace_chat", []WorkspaceAction{
				{
					Type: "upsert_schedule",
					Schedule: &store.KanbanScheduleTask{
						ID:              strArg("id"),
						Name:            strArg("name"),
						Description:     strArg("description"),
						CronExpr:        strArg("cron_expr"),
						Timezone:        strArg("timezone"),
						ExecutionMode:   strArg("execution_mode"),
						Provider:        strArg("provider"),
						Model:           strArg("model"),
						ReasoningEffort: strArg("reasoning_effort"),
						AgentID:         strArg("agent_id"),
						ProjectID:       strArg("project_id"),
						Enabled:         enabled,
						Prompt:          strArg("prompt"),
					},
				},
			})
			if len(res) == 0 {
				replyErr(-32000, "workspace not found")
				return
			}
			if res[0].Status != "applied" {
				msg := res[0].Detail
				if msg == "" {
					msg = res[0].Summary
				}
				replyErr(-32000, msg)
				return
			}
			data = res[0]
		case "delete_workspace_schedule":
			if !p.HasScope("tasks:write") || !p.HasScope("workspace:write") {
				replyErr(-32001, "token lacks tasks:write and workspace:write scopes")
				return
			}
			kwID := strings.TrimSpace(strArg("kanban_workspace_id"))
			schedID := strings.TrimSpace(strArg("schedule_id"))
			if kwID == "" || schedID == "" {
				replyErr(-32602, "kanban_workspace_id and schedule_id are required")
				return
			}
			res := s.executeWorkspaceActions(r.Context(), p.User.ID, kwID, "workspace_chat", []WorkspaceAction{
				{Type: "delete_schedule", ScheduleID: schedID},
			})
			if len(res) == 0 {
				replyErr(-32000, "workspace not found")
				return
			}
			if res[0].Status != "applied" {
				replyErr(-32000, res[0].Summary)
				return
			}
			data = res[0]
		default:
			replyErr(-32601, "unknown tool: "+call.Name)
			return
		}
		if err != nil {
			replyErr(-32000, err.Error())
			return
		}
		raw, _ := json.MarshalIndent(data, "", "  ")
		reply(map[string]any{
			"content": []map[string]any{{"type": "text", "text": string(raw)}},
		})

	default:
		replyErr(-32601, "method not found")
	}
}
