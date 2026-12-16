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
				{"name": "list_projects", "description": "List the authenticated user's Paseo/Kanban projects", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}},
				{"name": "list_kanban_workspaces", "description": "List Kanban Workspaces (project-aggregating workspaces scoped by Project CEL)", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}},
				{"name": "list_agents", "description": "List the authenticated user's enrolled mTLS agents and online status", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}},
				{"name": "list_tasks", "description": "List Kanban tasks (optionally aggregated by kanban_workspace_id or filtered by project_id/status)", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"kanban_workspace_id": map[string]any{"type": "string"}, "project_id": map[string]any{"type": "string"}, "status": map[string]any{"type": "string"}}}},
				{"name": "create_task", "description": "Create a new Kanban task in a project (supports any workflow state key and automation note)", "inputSchema": map[string]any{"type": "object", "required": []string{"project_id", "title"}, "properties": map[string]any{"project_id": map[string]any{"type": "string"}, "title": map[string]any{"type": "string"}, "description": map[string]any{"type": "string"}, "priority": map[string]any{"type": "string"}, "status": map[string]any{"type": "string"}, "automation_note": map[string]any{"type": "string"}}}},
				{"name": "move_task", "description": "Move a Kanban task to another workflow state column (e.g. in_progress, needs_attention, in_review, plan_review, done)", "inputSchema": map[string]any{"type": "object", "required": []string{"task_id", "status"}, "properties": map[string]any{"task_id": map[string]any{"type": "string"}, "status": map[string]any{"type": "string"}}}},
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
		var data any
		var err error
		switch call.Name {
		case "list_projects":
			data, err = s.resources.ListProjects(r.Context(), p.User.ID)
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
			createdTask, cerr := s.resources.CreateTask(r.Context(), p.User.ID, store.Task{
				ProjectID:      projectID,
				Title:          title,
				Description:    strArg("description"),
				Priority:       strArg("priority"),
				Status:         taskStatus,
				AutomationNote: store.SanitizeAutomationNote(strArg("automation_note")),
			})
			data, err = createdTask, cerr
			if cerr == nil {
				s.triggerKanbanColumnHooks(p.User.ID, nil, createdTask, hookDispatchOptions{Source: "mcp"})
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
