package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/store"
	"github.com/google/uuid"
)

// Projects

func validateProjectRepoURL(raw string) error {
	if raw == "" {
		return nil
	}
	if strings.HasPrefix(raw, "-") {
		return errors.New("repo_url must not start with '-'")
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f || r == ' ' || r == '\t' || r == '\r' || r == '\n' {
			return errors.New("repo_url contains invalid whitespace or control characters")
		}
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "javascript:") ||
		strings.HasPrefix(lower, "data:") ||
		strings.HasPrefix(lower, "vbscript:") ||
		strings.HasPrefix(lower, "file:") {
		return errors.New("repo_url uses an unsupported or unsafe scheme")
	}
	return nil
}

func validateProjectDefaultBranch(raw string) error {
	if raw == "" {
		return nil
	}
	if strings.HasPrefix(raw, "-") || strings.Contains(raw, "..") {
		return errors.New("invalid default_branch")
	}
	for _, r := range raw {
		if r <= 0x20 || r == 0x7f || r == '~' || r == '^' || r == ':' || r == '?' || r == '*' || r == '[' || r == '\\' {
			return errors.New("invalid default_branch")
		}
	}
	return nil
}

func normalizeAndValidateProjectRequest(req *store.Project) error {
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		return errors.New("project name is required")
	}
	req.Description = strings.TrimSpace(req.Description)
	req.AgentID = strings.TrimSpace(req.AgentID)
	req.RepoPath = strings.TrimSpace(req.RepoPath)
	req.RepoURL = strings.TrimSpace(req.RepoURL)
	req.DefaultBranch = strings.TrimSpace(req.DefaultBranch)
	req.DefaultProvider = strings.TrimSpace(req.DefaultProvider)

	if err := validateProjectRepoURL(req.RepoURL); err != nil {
		return err
	}
	if err := validateProjectDefaultBranch(req.DefaultBranch); err != nil {
		return err
	}
	return nil
}

func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	items, err := s.resources.ListProjects(r.Context(), p.User.ID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if items == nil {
		items = []store.Project{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"projects": items})
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	var req store.Project
	if !readJSON(w, r, &req) {
		return
	}
	if err := normalizeAndValidateProjectRequest(&req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.AgentID != "" {
		if _, err := s.resources.GetAgent(r.Context(), p.User.ID, req.AgentID); err != nil {
			writeError(w, http.StatusBadRequest, "agent not found")
			return
		}
		if req.RepoURL == "" && req.RepoPath != "" && s.rpc != nil {
			rpcCtx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			var remoteRes hub.GitRemoteResult
			if err := s.rpc.Call(rpcCtx, p.User.ID, req.AgentID, "git.remote", hub.GitRemoteParams{RepoPath: req.RepoPath}, &remoteRes); err == nil {
				if candidate := strings.TrimSpace(remoteRes.RepoURL); candidate != "" && validateProjectRepoURL(candidate) == nil {
					req.RepoURL = candidate
				}
				if req.DefaultBranch == "" {
					if candidateBranch := strings.TrimSpace(remoteRes.DefaultBranch); candidateBranch != "" && validateProjectDefaultBranch(candidateBranch) == nil {
						req.DefaultBranch = candidateBranch
					}
				}
			}
			cancel()
		}
	}
	if req.DefaultBranch == "" {
		req.DefaultBranch = "main"
	}
	if req.DefaultProvider == "" {
		req.DefaultProvider = "claude"
	}
	proj, err := s.resources.CreateProject(r.Context(), p.User.ID, req)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	s.recordAudit(r.Context(), p.User.ID, "user", "project.create", "project", proj.ID, s.clientIP(r), map[string]any{"name": proj.Name})
	if s.hub != nil {
		s.hub.Events().Publish(p.User.ID, "project.created", proj)
	}
	writeJSON(w, http.StatusCreated, proj)
}

func (s *Server) handleGetProject(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	proj, err := s.resources.GetProject(r.Context(), p.User.ID, r.PathValue("id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, proj)
}

func (s *Server) handleUpdateProject(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	var req store.Project
	if !readJSON(w, r, &req) {
		return
	}
	req.ID = r.PathValue("id")
	if err := normalizeAndValidateProjectRequest(&req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.AgentID != "" {
		if _, err := s.resources.GetAgent(r.Context(), p.User.ID, req.AgentID); err != nil {
			writeError(w, http.StatusBadRequest, "agent not found")
			return
		}
		if req.RepoURL == "" && req.RepoPath != "" && s.rpc != nil {
			rpcCtx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			var remoteRes hub.GitRemoteResult
			if err := s.rpc.Call(rpcCtx, p.User.ID, req.AgentID, "git.remote", hub.GitRemoteParams{RepoPath: req.RepoPath}, &remoteRes); err == nil {
				if candidate := strings.TrimSpace(remoteRes.RepoURL); candidate != "" && validateProjectRepoURL(candidate) == nil {
					req.RepoURL = candidate
				}
				if req.DefaultBranch == "" {
					if candidateBranch := strings.TrimSpace(remoteRes.DefaultBranch); candidateBranch != "" && validateProjectDefaultBranch(candidateBranch) == nil {
						req.DefaultBranch = candidateBranch
					}
				}
			}
			cancel()
		}
	}
	if req.DefaultBranch == "" {
		req.DefaultBranch = "main"
	}
	if req.DefaultProvider == "" {
		req.DefaultProvider = "claude"
	}
	proj, err := s.resources.UpdateProject(r.Context(), p.User.ID, req)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	s.recordAudit(r.Context(), p.User.ID, "user", "project.update", "project", proj.ID, s.clientIP(r), map[string]any{"name": proj.Name})
	if s.hub != nil {
		s.hub.Events().Publish(p.User.ID, "project.updated", proj)
	}
	writeJSON(w, http.StatusOK, proj)
}

func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	projectID := r.PathValue("id")
	if err := s.resources.DeleteProject(r.Context(), p.User.ID, projectID); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.recordAudit(r.Context(), p.User.ID, "user", "project.delete", "project", projectID, s.clientIP(r), nil)
	if s.hub != nil {
		s.hub.Events().Publish(p.User.ID, "project.deleted", map[string]string{"id": projectID})
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// Workspaces (Isolated Git Worktrees on Remote Agents)

func (s *Server) handleListWorkspaces(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	items, err := s.store.ListWorkspaces(r.Context(), p.User.ID, r.URL.Query().Get("project_id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"workspaces": items})
}

func (s *Server) provisionWorkspace(ctx context.Context, userID string, proj store.Project, agentID, name, branch string) (store.Workspace, error) {
	if agentID == "" {
		agentID = proj.AgentID
	}
	if agentID == "" {
		// Pick user's first online agent automatically
		agents, err := s.store.ListAgents(ctx, userID)
		if err == nil {
			for _, a := range agents {
				if s.hub.IsOnline(userID, a.ID) {
					agentID = a.ID
					break
				}
			}
		}
	}
	if agentID == "" {
		return store.Workspace{}, hub.ErrAgentOffline
	}
	if _, err := s.store.GetAgent(ctx, userID, agentID); err != nil {
		return store.Workspace{}, err
	}
	wsID := uuid.NewString()
	if branch == "" {
		branch = "vp/" + wsID[:8]
	}
	if name == "" {
		name = branch
	}
	ws, err := s.store.CreateWorkspace(ctx, userID, store.Workspace{
		ID:         wsID,
		ProjectID:  proj.ID,
		AgentID:    agentID,
		Name:       name,
		Branch:     branch,
		BaseBranch: proj.DefaultBranch,
		Status:     "creating",
	})
	if err != nil {
		return store.Workspace{}, err
	}

	wtCfg, _ := s.getUserWorktreeSettings(ctx, userID)
	rpcCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var res hub.CreateWorktreeResult
	err = s.hub.Call(rpcCtx, userID, agentID, "workspace.create", hub.CreateWorktreeParams{
		WorkspaceID:   ws.ID,
		RepoPath:      proj.RepoPath,
		RepoURL:       proj.RepoURL,
		Branch:        ws.Branch,
		BaseBranch:    ws.BaseBranch,
		SetupScript:   proj.SetupScript,
		LocationMode:  wtCfg.LocationMode,
		CustomBaseDir: wtCfg.CustomBaseDir,
	}, &res)
	if err != nil {
		_ = s.store.UpdateWorkspaceState(ctx, userID, ws.ID, "error", "", err.Error())
		ws.Status = "error"
		ws.LastError = err.Error()
		return ws, err
	}

	_ = s.store.UpdateWorkspaceState(ctx, userID, ws.ID, "ready", res.WorktreePath, "")
	ws.Status = "ready"
	ws.WorktreePath = res.WorktreePath
	s.hub.Events().Publish(userID, "workspace.created", ws)
	return ws, nil
}

func (s *Server) handleCreateWorkspace(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	var req struct {
		ProjectID string `json:"project_id"`
		AgentID   string `json:"agent_id"`
		Name      string `json:"name"`
		Branch    string `json:"branch"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	proj, err := s.store.GetProject(r.Context(), p.User.ID, req.ProjectID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	ws, err := s.provisionWorkspace(r.Context(), p.User.ID, proj, req.AgentID, strings.TrimSpace(req.Name), strings.TrimSpace(req.Branch))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	s.store.RecordAudit(r.Context(), p.User.ID, "user", "workspace.create", "workspace", ws.ID, s.clientIP(r), map[string]any{"branch": ws.Branch})
	writeJSON(w, http.StatusCreated, ws)
}

func (s *Server) handleGetWorkspace(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	ws, err := s.store.GetWorkspace(r.Context(), p.User.ID, r.PathValue("id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ws)
}

func (s *Server) handleDeleteWorkspace(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	ws, err := s.store.GetWorkspace(r.Context(), p.User.ID, r.PathValue("id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	proj, _ := s.store.GetProject(r.Context(), p.User.ID, ws.ProjectID)
	if ws.WorktreePath != "" && s.hub.IsOnline(p.User.ID, ws.AgentID) {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		_ = s.hub.Call(ctx, p.User.ID, ws.AgentID, "workspace.remove", hub.RemoveWorktreeParams{
			WorkspaceID:  ws.ID,
			RepoPath:     proj.RepoPath,
			WorktreePath: ws.WorktreePath,
		}, nil)
		cancel()
	}
	if err := s.store.DeleteWorkspace(r.Context(), p.User.ID, ws.ID); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// Workspace Files & Git Operations (proxied over mTLS to the owning user's agent)

func (s *Server) handleListWorkspaceFiles(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	ws, err := s.store.GetWorkspace(r.Context(), p.User.ID, r.PathValue("id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	var files []hub.FileEntry
	if err := s.hub.Call(ctx, p.User.ID, ws.AgentID, "files.list", hub.ListFilesParams{
		WorktreePath: ws.WorktreePath,
		SubPath:      r.URL.Query().Get("path"),
	}, &files); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files})
}

func (s *Server) handleBrowseAgentDir(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	ag, err := s.store.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	var res hub.BrowseDirResult
	if err := s.hub.Call(ctx, p.User.ID, ag.ID, "fs.browse", hub.BrowseDirParams{
		Path: r.URL.Query().Get("path"),
	}, &res); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleReadWorkspaceFile(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	ws, err := s.store.GetWorkspace(r.Context(), p.User.ID, r.PathValue("id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	filePath := r.URL.Query().Get("path")
	if filePath == "" {
		writeError(w, http.StatusBadRequest, "path query parameter is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	var res hub.ReadFileResult
	if err := s.hub.Call(ctx, p.User.ID, ws.AgentID, "files.read", hub.ReadFileParams{
		WorktreePath: ws.WorktreePath,
		FilePath:     filePath,
	}, &res); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleWriteWorkspaceFile(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	ws, err := s.store.GetWorkspace(r.Context(), p.User.ID, r.PathValue("id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	var req struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if !readJSON(w, r, &req) || req.Path == "" {
		writeError(w, http.StatusBadRequest, "path is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := s.hub.Call(ctx, p.User.ID, ws.AgentID, "files.write", hub.WriteFileParams{
		WorktreePath: ws.WorktreePath,
		FilePath:     req.Path,
		Content:      req.Content,
	}, nil); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleWorkspaceGitStatus(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	ws, err := s.store.GetWorkspace(r.Context(), p.User.ID, r.PathValue("id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	var res hub.GitStatusResult
	if err := s.hub.Call(ctx, p.User.ID, ws.AgentID, "git.status", hub.GitStatusParams{WorktreePath: ws.WorktreePath}, &res); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleWorkspaceGitDiff(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	ws, err := s.store.GetWorkspace(r.Context(), p.User.ID, r.PathValue("id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	var res hub.GitDiffResult
	if err := s.hub.Call(ctx, p.User.ID, ws.AgentID, "git.diff", hub.GitDiffParams{
		WorktreePath: ws.WorktreePath,
		BaseBranch:   ws.BaseBranch,
	}, &res); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleWorkspaceGitCommit(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	ws, err := s.store.GetWorkspace(r.Context(), p.User.ID, r.PathValue("id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	var req struct {
		Message string `json:"message"`
		Push    bool   `json:"push"`
	}
	if !readJSON(w, r, &req) || strings.TrimSpace(req.Message) == "" {
		writeError(w, http.StatusBadRequest, "commit message is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	var res hub.GitCommitResult
	if err := s.hub.Call(ctx, p.User.ID, ws.AgentID, "git.commit", hub.GitCommitParams{
		WorktreePath: ws.WorktreePath,
		Message:      req.Message,
		Push:         req.Push,
	}, &res); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.store.RecordAudit(r.Context(), p.User.ID, "user", "git.commit", "workspace", ws.ID, s.clientIP(r), map[string]any{"hash": res.Hash})
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleWorkspaceGitCommitMessage(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	ws, err := s.store.GetWorkspace(r.Context(), p.User.ID, r.PathValue("id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	var req struct {
		Provider    string `json:"provider"`
		Language    string `json:"language"`
		ContextHint string `json:"context_hint"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req)
	}
	reviewCfg, _ := s.getUserReviewSettings(r.Context(), p.User.ID)
	lang := strings.TrimSpace(req.Language)
	if lang == "" {
		lang = reviewCfg.AutoCommitMessageLanguage
	}
	prov := strings.TrimSpace(req.Provider)
	if prov == "" {
		prov = reviewCfg.AutoCommitMessageProvider
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	res, err := s.generateCommitMessageViaAgent(ctx, p.User.ID, ws.AgentID, ws.WorktreePath, nil, prov, lang, strings.TrimSpace(req.ContextHint))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// Paseo Multi-Provider Coding Agent Sessions

func (s *Server) handleListSessionsAPI(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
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
	return s.startAgentSession(ctx, userID, ws.ID, ws.AgentID, ws.WorktreePath, taskID, "", "", provider, model, reasoningEffort, title, prompt, nil, requirePerm)
}

func (s *Server) startAgentSession(ctx context.Context, userID, workspaceID, agentID, workDir, taskID, externalSessionID, permissionMode, provider, model, reasoningEffort, title, prompt string, attachments []hub.SessionAttachment, requirePerm bool) (store.AgentSession, error) {
	if provider == "" {
		provider = "shell"
	}
	attMeta, err := buildAttachmentEventMeta(attachments)
	if err != nil {
		return store.AgentSession{}, err
	}
	if s.hub == nil || !s.hub.IsOnline(userID, agentID) {
		return store.AgentSession{}, hub.ErrAgentOffline
	}
	if title == "" {
		firstLine := strings.TrimSpace(prompt)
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
		WorkspaceID:       workspaceID,
		AgentID:           agentID,
		TaskID:            taskID,
		WorkDir:           workDir,
		ExternalSessionID: externalSessionID,
		PermissionMode:    permissionMode,
		Provider:          provider,
		Model:             model,
		ReasoningEffort:   reasoningEffort,
		Title:             title,
		Status:            "running",
		Prompt:            prompt,
	})
	if err != nil {
		return store.AgentSession{}, err
	}
	evPayload := map[string]any{"text": prompt}
	if len(attMeta) > 0 {
		evPayload["attachments"] = attMeta
	}
	ev, _ := s.store.AppendSessionEvent(ctx, userID, sess.ID, "user_prompt", evPayload)
	s.hub.Events().Publish(userID, "session.event", ev)

	rpcCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	err = s.hub.Call(rpcCtx, userID, agentID, "session.start", hub.StartSessionParams{
		SessionID:         sess.ID,
		TaskID:            taskID,
		WorktreePath:      workDir,
		Provider:          provider,
		Model:             model,
		ReasoningEffort:   reasoningEffort,
		ExternalSessionID: externalSessionID,
		PermissionMode:    permissionMode,
		Prompt:            prompt,
		Attachments:       attachments,
		RequirePermission: requirePerm,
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

func (s *Server) handleCreateSessionAPI(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	var req struct {
		WorkspaceID           string                  `json:"workspace_id"`
		ProjectID             string                  `json:"project_id"`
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

	if strings.TrimSpace(req.WorkspaceID) != "" {
		ws, err := s.store.GetWorkspace(r.Context(), p.User.ID, req.WorkspaceID)
		if err != nil {
			handleStoreErr(w, err)
			return
		}
		sess, err := s.startAgentSession(r.Context(), p.User.ID, ws.ID, ws.AgentID, ws.WorktreePath, "", strings.TrimSpace(req.ExternalSessionID), permMode, req.Provider, reqModel, reqEffort, req.Title, req.Prompt, req.Attachments, req.RequirePermission)
		if err != nil {
			handleStoreErr(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, sess)
		return
	}

	if strings.TrimSpace(req.ProjectID) != "" {
		proj, perr := s.store.GetProject(r.Context(), p.User.ID, req.ProjectID)
		if perr != nil {
			handleStoreErr(w, perr)
			return
		}
		wsName := strings.TrimSpace(req.Title)
		if wsName == "" {
			wsName = strings.TrimSpace(req.Prompt)
			if len([]rune(wsName)) > 48 {
				wsName = string([]rune(wsName)[:48])
			}
		}
		ws, err := s.provisionWorkspace(r.Context(), p.User.ID, proj, strings.TrimSpace(req.AgentID), wsName, strings.TrimSpace(req.Branch))
		if err != nil {
			handleStoreErr(w, err)
			return
		}
		if req.Provider == "" && proj.DefaultProvider != "" {
			req.Provider = proj.DefaultProvider
		}
		sess, err := s.startAgentSession(r.Context(), p.User.ID, ws.ID, ws.AgentID, ws.WorktreePath, "", strings.TrimSpace(req.ExternalSessionID), permMode, req.Provider, reqModel, reqEffort, req.Title, req.Prompt, req.Attachments, req.RequirePermission)
		if err != nil {
			handleStoreErr(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, sess)
		return
	}

	// Direct Agent Session (no Project or Git Worktree required!)
	agentID := strings.TrimSpace(req.AgentID)
	var targetAgent store.Agent
	if agentID != "" {
		ag, err := s.store.GetAgent(r.Context(), p.User.ID, agentID)
		if err != nil {
			handleStoreErr(w, err)
			return
		}
		if ag.Status == "revoked" || !s.hub.IsOnline(p.User.ID, ag.ID) {
			handleStoreErr(w, hub.ErrAgentOffline)
			return
		}
		targetAgent = ag
	} else {
		agents, err := s.store.ListAgents(r.Context(), p.User.ID)
		if err != nil {
			handleStoreErr(w, err)
			return
		}
		for _, a := range agents {
			if a.Status != "revoked" && s.hub.IsOnline(p.User.ID, a.ID) {
				targetAgent = a
				break
			}
		}
		if targetAgent.ID == "" {
			handleStoreErr(w, hub.ErrAgentOffline)
			return
		}
	}

	workDir := strings.TrimSpace(req.WorkDir)
	if workDir == "" && len(targetAgent.AllowedRoots) > 0 {
		workDir = strings.TrimSpace(targetAgent.AllowedRoots[0])
	}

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

	extID := strings.TrimSpace(req.ExternalSessionID)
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

	sess, err := s.startAgentSession(r.Context(), p.User.ID, "", targetAgent.ID, workDir, "", extID, permMode, req.Provider, reqModel, reqEffort, req.Title, req.Prompt, req.Attachments, req.RequirePermission)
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
	workDir := sess.WorkDir
	if sess.WorkspaceID != "" {
		ws, err := s.resources.GetWorkspace(r.Context(), p.User.ID, sess.WorkspaceID)
		if err != nil {
			handleStoreErr(w, err)
			return
		}
		agentID = ws.AgentID
		workDir = ws.WorktreePath
	}
	if s.hub == nil || !s.hub.IsOnline(p.User.ID, agentID) {
		handleStoreErr(w, hub.ErrAgentOffline)
		return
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

// Real-time Browser Event WebSocket (strictly isolated per user)

func (s *Server) checkWSOrigin(w http.ResponseWriter, r *http.Request) bool {
	if !s.auth.ValidSameOrigin(r) {
		slog.Warn("security: cross-origin websocket rejected",
			"path", r.URL.Path,
			"ip", s.clientIP(r),
			"origin", r.Header.Get("Origin"),
			"sec_fetch_site", r.Header.Get("Sec-Fetch-Site"),
		)
		writeError(w, http.StatusForbidden, "cross-origin websocket blocked")
		return false
	}
	return true
}

func (s *Server) handleUserEventsWS(w http.ResponseWriter, r *http.Request) {
	if !s.checkWSOrigin(w, r) {
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close(websocket.StatusNormalClosure, "bye")

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	ch, unsub := s.hub.Events().SubscribeSession(p.User.ID, p.SessionID, cancel)
	defer unsub()

	// Read loop in background so ping/pong/close frames are processed and disconnects cancel ctx immediately
	go func() {
		defer cancel()
		for {
			if _, _, err := ws.Read(ctx); err != nil {
				return
			}
		}
	}()

	pingTicker := time.NewTicker(25 * time.Second)
	defer pingTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-pingTicker.C:
			pctx, pcancel := context.WithTimeout(ctx, 10*time.Second)
			err := ws.Ping(pctx)
			pcancel()
			if err != nil {
				return
			}
		case ev := <-ch:
			wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
			err := wsjson.Write(wctx, ws, ev)
			wcancel()
			if err != nil {
				return
			}
		}
	}
}

// Interactive PTY Terminal WebSocket bridged to the user's mTLS agent

func parseTerminalSize(r *http.Request, defaultCols, defaultRows uint16) (uint16, uint16) {
	cols, rows := defaultCols, defaultRows
	if raw := strings.TrimSpace(r.URL.Query().Get("cols")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 20 && n <= 500 {
			cols = uint16(n)
		}
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("rows")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 5 && n <= 200 {
			rows = uint16(n)
		}
	}
	return cols, rows
}

func isTruthyQuery(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}

func parseTerminalReconnectParams(r *http.Request) (terminalID string, persist bool, afterSeq uint64, label string) {
	q := r.URL.Query()
	terminalID = strings.TrimSpace(q.Get("terminal_id"))
	if len(terminalID) > 128 {
		terminalID = ""
	}
	persist = terminalID != "" || isTruthyQuery(q.Get("persist"))
	if rawSeq := strings.TrimSpace(q.Get("after_seq")); rawSeq != "" {
		if n, err := strconv.ParseUint(rawSeq, 10, 64); err == nil {
			afterSeq = n
		}
	}
	label = strings.TrimSpace(q.Get("label"))
	if len(label) > 120 {
		label = label[:120]
	}
	return terminalID, persist, afterSeq, label
}

func (s *Server) handleListTerminals(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if s.hub == nil {
		writeJSON(w, http.StatusOK, map[string]any{"terminals": []hub.TerminalSessionSummary{}})
		return
	}
	raw := s.hub.Terminals().ListSessions(p.User.ID)
	agentNames := map[string]string{}
	agentRevoked := map[string]bool{}
	if s.resources != nil {
		if agents, err := s.resources.ListAgents(r.Context(), p.User.ID); err == nil {
			for _, ag := range agents {
				agentNames[ag.ID] = ag.Name
				if ag.Status == "revoked" {
					agentRevoked[ag.ID] = true
				}
			}
		}
	}
	out := make([]hub.TerminalSessionSummary, 0, len(raw))
	for _, item := range raw {
		if agentRevoked[item.AgentID] {
			continue
		}
		if name := agentNames[item.AgentID]; name != "" {
			item.AgentName = name
		}
		if item.WorkspaceID != "" && s.resources != nil {
			if wsRec, err := s.resources.GetWorkspace(r.Context(), p.User.ID, item.WorkspaceID); err == nil {
				if wsRec.Branch != "" {
					item.WorkspaceName = wsRec.Branch
				} else {
					item.WorkspaceName = wsRec.Name
				}
			}
		}
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"terminals": out})
}

func (s *Server) handleCloseTerminal(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if !s.authorizePTY(w, r, p) {
		return
	}
	termID := strings.TrimSpace(r.PathValue("id"))
	if termID == "" || s.hub == nil {
		writeError(w, http.StatusNotFound, "terminal session not found")
		return
	}
	if !s.hub.Terminals().TerminateSession(p.User.ID, termID, "user_closed") {
		writeError(w, http.StatusNotFound, "terminal session not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"closed":      true,
		"terminal_id": termID,
	})
}

func (s *Server) authorizePTY(w http.ResponseWriter, r *http.Request, p auth.Principal) bool {
	if s.auth.RequireInteractivePTY() && p.AuthMethod == "pat" {
		writeError(w, http.StatusForbidden, "interactive session is required for console/PTY access")
		return false
	}
	if err := s.auth.RequirePrivilegedMFA(p); err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return false
	}
	if err := s.auth.RequireRecentReauth(p); err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return false
	}
	return true
}

type terminalBridgeConfig struct {
	AgentID      string
	WorkspaceID  string
	TerminalID   string
	Persist      bool
	AfterSeq     uint64
	Label        string
	OpenParams   hub.TerminalOpenParams
	AuditAction  string
	AuditResType string
	AuditResID   string
	AuditMeta    map[string]any
}

func (s *Server) handleWorkspaceTerminalWS(w http.ResponseWriter, r *http.Request) {
	if !s.checkWSOrigin(w, r) {
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	if !s.authorizePTY(w, r, p) {
		return
	}
	wsRec, err := s.sec.GetWorkspace(r.Context(), p.User.ID, r.PathValue("id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	cols, rows := parseTerminalSize(r, 100, 28)
	termID, persist, afterSeq, label := parseTerminalReconnectParams(r)
	if label == "" {
		if wsRec.Branch != "" {
			label = wsRec.Branch
		} else {
			label = wsRec.Name
		}
	}
	meta := map[string]any{
		"agent_id":     wsRec.AgentID,
		"workspace_id": wsRec.ID,
		"work_dir":     wsRec.WorktreePath,
	}
	s.bridgeTerminalWS(w, r, p, terminalBridgeConfig{
		AgentID:     wsRec.AgentID,
		WorkspaceID: wsRec.ID,
		TerminalID:  termID,
		Persist:     persist,
		AfterSeq:    afterSeq,
		Label:       label,
		OpenParams: hub.TerminalOpenParams{
			WorktreePath: wsRec.WorktreePath,
			Cols:         cols,
			Rows:         rows,
		},
		AuditAction:  "terminal.open",
		AuditResType: "workspace",
		AuditResID:   wsRec.ID,
		AuditMeta:    meta,
	})
}

func (s *Server) handleAgentTerminalWS(w http.ResponseWriter, r *http.Request) {
	if !s.checkWSOrigin(w, r) {
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	if !s.authorizePTY(w, r, p) {
		return
	}
	agentID := r.PathValue("id")
	ag, err := s.sec.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if ag.Status == "revoked" {
		writeError(w, http.StatusForbidden, "agent certificate has been revoked")
		return
	}
	workDir := strings.TrimSpace(r.URL.Query().Get("work_dir"))
	cols, rows := parseTerminalSize(r, 100, 28)
	termID, persist, afterSeq, label := parseTerminalReconnectParams(r)
	if label == "" {
		label = ag.Name
	}
	meta := map[string]any{
		"agent_id": ag.ID,
		"work_dir": workDir,
	}
	s.bridgeTerminalWS(w, r, p, terminalBridgeConfig{
		AgentID:    ag.ID,
		TerminalID: termID,
		Persist:    persist,
		AfterSeq:   afterSeq,
		Label:      label,
		OpenParams: hub.TerminalOpenParams{
			WorktreePath: workDir,
			Cols:         cols,
			Rows:         rows,
		},
		AuditAction:  "terminal.open",
		AuditResType: "agent",
		AuditResID:   ag.ID,
		AuditMeta:    meta,
	})
}

func isAllowedLoginProvider(provider string) bool {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "agy", "antigravity", "claude", "claude-code", "codex", "copilot", "github-copilot", "opencode", "gemini":
		return true
	default:
		return false
	}
}

func (s *Server) handleAgentProviderLoginWS(w http.ResponseWriter, r *http.Request) {
	if !s.checkWSOrigin(w, r) {
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	if !s.authorizePTY(w, r, p) {
		return
	}
	agentID := r.PathValue("id")
	provider := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("provider")))
	if !isAllowedLoginProvider(provider) {
		writeError(w, http.StatusBadRequest, "unsupported provider for interactive CLI login")
		return
	}
	ag, err := s.sec.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if ag.Status == "revoked" {
		writeError(w, http.StatusForbidden, "agent certificate has been revoked")
		return
	}
	workDir := strings.TrimSpace(r.URL.Query().Get("work_dir"))
	s.bridgeTerminalWS(w, r, p, terminalBridgeConfig{
		AgentID: ag.ID,
		Persist: false,
		OpenParams: hub.TerminalOpenParams{
			WorktreePath: workDir,
			Mode:         "provider_login",
			Provider:     provider,
			Cols:         120,
			Rows:         26,
		},
		AuditAction:  "provider.login",
		AuditResType: "agent",
		AuditResID:   ag.ID,
		AuditMeta: map[string]any{
			"agent_id": ag.ID,
			"work_dir": workDir,
			"provider": provider,
		},
	})
}

func (s *Server) bridgeTerminalWS(w http.ResponseWriter, r *http.Request, p auth.Principal, cfg terminalBridgeConfig) {
	userID := p.User.ID
	agentID := cfg.AgentID
	openParams := cfg.OpenParams
	ctx, stop := context.WithCancel(r.Context())
	defer stop()

	clientIP := s.clientIP(r)
	isReattach := cfg.TerminalID != ""
	termID := cfg.TerminalID
	if !isReattach {
		termID = uuid.NewString()
	}
	openParams.TerminalID = termID

	fullMeta := make(map[string]any, len(cfg.AuditMeta)+4)
	for k, v := range cfg.AuditMeta {
		fullMeta[k] = v
	}
	fullMeta["agent_id"] = agentID
	fullMeta["work_dir"] = openParams.WorktreePath
	fullMeta["terminal_id"] = termID

	idleTimeout := s.auth.PTYIdleTimeout()
	closeAction := "terminal.close"
	if cfg.AuditAction == "provider.login" {
		closeAction = "provider.login.end"
	}

	var (
		outCh     chan hub.TerminalStreamMsg
		sub       *hub.TerminalSub
		replaySeq uint64
	)

	if isReattach {
		var summary hub.TerminalSessionSummary
		var attachErr error
		outCh, sub, summary, attachErr = s.hub.Terminals().AttachSession(
			userID,
			agentID,
			cfg.WorkspaceID,
			p.SessionID,
			termID,
			openParams.Cols,
			openParams.Rows,
			stop,
		)
		if attachErr != nil {
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "session not found")
			code := "session_not_found"
			if errors.Is(attachErr, hub.ErrTerminalTargetMismatch) {
				code = "target_mismatch"
			}
			_ = wsjson.Write(r.Context(), conn, hub.TerminalStreamMsg{
				Type:       "error",
				TerminalID: termID,
				Code:       code,
				Error:      attachErr.Error(),
			})
			return
		}
		if summary.WorkDir != "" && fullMeta["work_dir"] == "" {
			fullMeta["work_dir"] = summary.WorkDir
		}

		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			s.hub.Terminals().DetachSub(userID, termID, sub)
			return
		}
		conn.SetReadLimit(1 << 20)
		defer conn.Close(websocket.StatusNormalClosure, "closed")

		attachCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		var attachRes hub.TerminalAttachResult
		err = s.rpc.Call(attachCtx, userID, agentID, "terminal.attach", hub.TerminalAttachParams{
			TerminalID: termID,
			AfterSeq:   cfg.AfterSeq,
			Cols:       openParams.Cols,
			Rows:       openParams.Rows,
		}, &attachRes)
		cancel()
		if err != nil {
			s.hub.Terminals().TerminateSession(userID, termID, "attach_failed")
			_ = wsjson.Write(r.Context(), conn, hub.TerminalStreamMsg{
				Type:       "error",
				TerminalID: termID,
				Code:       "session_not_found",
				Error:      err.Error(),
			})
			return
		}

		replaySeq = attachRes.Seq
		if attachRes.WorkDir != "" {
			fullMeta["work_dir"] = attachRes.WorkDir
		}
		s.recordAudit(r.Context(), userID, "user", "terminal.attach", cfg.AuditResType, cfg.AuditResID, clientIP, fullMeta)
		slog.Info("audit: pty session reattached",
			"action", "terminal.attach",
			"user_id", userID,
			"agent_id", agentID,
			"work_dir", fullMeta["work_dir"],
			"terminal_id", termID,
			"after_seq", cfg.AfterSeq,
			"replay_seq", attachRes.Seq,
			"ip", clientIP,
		)

		readyMsg := hub.TerminalStreamMsg{
			Type:       "ready",
			TerminalID: termID,
			WorkDir:    attachRes.WorkDir,
			Cols:       attachRes.Cols,
			Rows:       attachRes.Rows,
			Reattached: true,
			ReplayB64:  attachRes.ReplayB64,
			Seq:        attachRes.Seq,
			Truncated:  attachRes.Truncated,
		}
		if werr := wsjson.Write(r.Context(), conn, readyMsg); werr != nil {
			s.hub.Terminals().DetachSub(userID, termID, sub)
			return
		}
		s.hub.Events().Publish(userID, "terminal.updated", map[string]any{
			"terminal_id":  termID,
			"agent_id":     agentID,
			"workspace_id": cfg.WorkspaceID,
			"attached":     true,
		})

		s.runTerminalBridgeLoops(ctx, stop, conn, p, cfg, termID, sub, outCh, replaySeq, clientIP, fullMeta)
		return
	}

	// New terminal open path
	onTerminate := func(reason string) {
		if reason != "process_exited" && reason != "agent disconnected" && reason != "agent certificate revoked" {
			cctx, ccancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = s.rpc.Call(cctx, userID, agentID, "terminal.close", hub.TerminalCloseParams{TerminalID: termID}, nil)
			ccancel()
		}
		closeMeta := make(map[string]any, len(fullMeta)+1)
		for k, v := range fullMeta {
			closeMeta[k] = v
		}
		if reason != "" {
			closeMeta["reason"] = reason
		}
		if reason == "idle_timeout" {
			slog.Warn("security: pty session closed due to idle timeout",
				"user_id", userID,
				"agent_id", agentID,
				"terminal_id", termID,
				"ip", clientIP,
			)
		}
		s.recordAudit(context.Background(), userID, "user", closeAction, cfg.AuditResType, cfg.AuditResID, clientIP, closeMeta)
		slog.Info("audit: pty session ended",
			"action", closeAction,
			"user_id", userID,
			"agent_id", agentID,
			"work_dir", openParams.WorktreePath,
			"terminal_id", termID,
			"reason", reason,
			"ip", clientIP,
		)
		if cfg.Persist {
			s.hub.Events().Publish(userID, "terminal.closed", map[string]any{
				"terminal_id":  termID,
				"agent_id":     agentID,
				"workspace_id": cfg.WorkspaceID,
				"reason":       reason,
			})
		}
	}

	var limitErr error
	outCh, sub, limitErr = s.hub.Terminals().OpenSession(hub.TerminalSessionOptions{
		UserID:        userID,
		AgentID:       agentID,
		WorkspaceID:   cfg.WorkspaceID,
		WorkDir:       openParams.WorktreePath,
		Label:         cfg.Label,
		AuthSessionID: p.SessionID,
		TerminalID:    termID,
		Cols:          openParams.Cols,
		Rows:          openParams.Rows,
		Persistent:    cfg.Persist,
		MaxPerUser:    s.auth.MaxPTYsPerUser(),
		IdleTimeout:   idleTimeout,
		Cancel:        stop,
		OnTerminate:   onTerminate,
	})
	if limitErr != nil {
		writeError(w, http.StatusTooManyRequests, limitErr.Error())
		return
	}

	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		s.hub.Terminals().AbortOpen(userID, termID)
		return
	}
	conn.SetReadLimit(1 << 20)
	defer conn.Close(websocket.StatusNormalClosure, "closed")

	openCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	err = s.rpc.Call(openCtx, userID, agentID, "terminal.open", openParams, nil)
	cancel()
	if err != nil {
		s.hub.Terminals().AbortOpen(userID, termID)
		_ = wsjson.Write(r.Context(), conn, hub.TerminalStreamMsg{
			Type:  "error",
			Error: err.Error(),
		})
		return
	}

	s.recordAudit(r.Context(), userID, "user", cfg.AuditAction, cfg.AuditResType, cfg.AuditResID, clientIP, fullMeta)
	slog.Info("audit: pty session started",
		"action", cfg.AuditAction,
		"user_id", userID,
		"agent_id", agentID,
		"work_dir", openParams.WorktreePath,
		"terminal_id", termID,
		"persistent", cfg.Persist,
		"ip", clientIP,
	)

	if cfg.Persist {
		readyMsg := hub.TerminalStreamMsg{
			Type:       "ready",
			TerminalID: termID,
			WorkDir:    openParams.WorktreePath,
			Cols:       openParams.Cols,
			Rows:       openParams.Rows,
			Reattached: false,
			Seq:        0,
		}
		if werr := wsjson.Write(r.Context(), conn, readyMsg); werr != nil {
			s.hub.Terminals().TerminateSession(userID, termID, "client_closed")
			return
		}
		s.hub.Events().Publish(userID, "terminal.opened", map[string]any{
			"terminal_id":  termID,
			"agent_id":     agentID,
			"workspace_id": cfg.WorkspaceID,
			"work_dir":     openParams.WorktreePath,
			"label":        cfg.Label,
		})
	}

	s.runTerminalBridgeLoops(ctx, stop, conn, p, cfg, termID, sub, outCh, 0, clientIP, fullMeta)
}

func (s *Server) runTerminalBridgeLoops(
	ctx context.Context,
	stop context.CancelFunc,
	conn *websocket.Conn,
	p auth.Principal,
	cfg terminalBridgeConfig,
	termID string,
	sub *hub.TerminalSub,
	outCh chan hub.TerminalStreamMsg,
	replaySeq uint64,
	clientIP string,
	fullMeta map[string]any,
) {
	userID := p.User.ID
	agentID := cfg.AgentID
	var explicitClose atomic.Bool
	writerDone := make(chan struct{})

	defer func() {
		stop()
		<-writerDone
		if !cfg.Persist || explicitClose.Load() {
			s.hub.Terminals().TerminateSession(userID, termID, "client_closed")
			return
		}
		if s.hub.Terminals().DetachSub(userID, termID, sub) {
			s.recordAudit(context.Background(), userID, "user", "terminal.detach", cfg.AuditResType, cfg.AuditResID, clientIP, fullMeta)
			slog.Info("audit: pty session detached",
				"action", "terminal.detach",
				"user_id", userID,
				"agent_id", agentID,
				"work_dir", fullMeta["work_dir"],
				"terminal_id", termID,
				"ip", clientIP,
			)
			s.hub.Events().Publish(userID, "terminal.updated", map[string]any{
				"terminal_id":  termID,
				"agent_id":     agentID,
				"workspace_id": cfg.WorkspaceID,
				"attached":     false,
			})
		}
	}()

	// Stream PTY output from agent -> browser
	go func() {
		defer close(writerDone)
		flushFinal := func() {
			for {
				select {
				case msg := <-outCh:
					if msg.Type == "detached" || msg.Closed {
						wctx, wcancel := context.WithTimeout(context.Background(), 2*time.Second)
						_ = wsjson.Write(wctx, conn, msg)
						wcancel()
						return
					}
				default:
					return
				}
			}
		}
		for {
			select {
			case <-ctx.Done():
				flushFinal()
				return
			case msg := <-outCh:
				if replaySeq > 0 && msg.Seq > 0 && msg.Seq <= replaySeq && !msg.Closed && msg.Type == "" {
					continue
				}
				wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
				err := wsjson.Write(wctx, conn, msg)
				wcancel()
				if err != nil || msg.Closed || msg.Type == "detached" {
					stop()
					return
				}
			}
		}
	}()

	// Read keystrokes, resize & explicit close events from browser -> agent
	for {
		var in struct {
			Type    string `json:"type"` // input, resize, close
			Data    string `json:"data"`
			DataB64 string `json:"data_b64"`
			Cols    uint16 `json:"cols"`
			Rows    uint16 `json:"rows"`
		}
		if err := wsjson.Read(ctx, conn, &in); err != nil {
			return
		}
		switch in.Type {
		case "close":
			explicitClose.Store(true)
			return
		case "resize":
			if in.Cols > 0 && in.Rows > 0 {
				s.hub.Terminals().UpdateSize(userID, termID, in.Cols, in.Rows)
				rctx, rcancel := context.WithTimeout(ctx, 5*time.Second)
				_ = s.rpc.Call(rctx, userID, agentID, "terminal.resize", hub.TerminalResizeParams{
					TerminalID: termID,
					Cols:       in.Cols,
					Rows:       in.Rows,
				}, nil)
				rcancel()
			}
		default:
			b64 := in.DataB64
			if b64 == "" && in.Data != "" {
				b64 = base64.StdEncoding.EncodeToString([]byte(in.Data))
			}
			if b64 != "" {
				s.hub.Terminals().Touch(userID, termID)
				ictx, icancel := context.WithTimeout(ctx, 5*time.Second)
				_ = s.rpc.Call(ictx, userID, agentID, "terminal.input", hub.TerminalInputParams{
					TerminalID: termID,
					DataB64:    b64,
				}, nil)
				icancel()
			}
		}
	}
}

// Local CLI Conversation History Discovery (proxied over mTLS/PoP to owning user's online agents)

type localHistorySessionItem struct {
	hub.LocalHistorySession
	AgentID   string `json:"agent_id"`
	AgentName string `json:"agent_name"`
}

func (s *Server) handleListLocalHistory(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agents, err := s.store.ListAgents(r.Context(), p.User.ID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	filterAgentID := strings.TrimSpace(r.URL.Query().Get("agent_id"))
	filterProvider := strings.TrimSpace(r.URL.Query().Get("provider"))
	limit := 60
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}

	var targets []store.Agent
	for _, a := range agents {
		if filterAgentID != "" && a.ID != filterAgentID {
			continue
		}
		if a.Status == "revoked" {
			continue
		}
		if s.hub.IsOnline(p.User.ID, a.ID) {
			targets = append(targets, a)
		}
	}

	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		items   = make([]localHistorySessionItem, 0)
		errMsgs = make([]string, 0)
	)
	for _, ag := range targets {
		wg.Add(1)
		go func(agent store.Agent) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			defer cancel()
			var res []hub.LocalHistorySession
			if err := s.hub.Call(ctx, p.User.ID, agent.ID, "history.list", hub.ListLocalHistoryParams{
				Limit:    limit,
				Provider: filterProvider,
			}, &res); err != nil {
				mu.Lock()
				errMsgs = append(errMsgs, fmt.Sprintf("%s: %v", agent.Name, err))
				mu.Unlock()
				return
			}
			mu.Lock()
			for _, sess := range res {
				items = append(items, localHistorySessionItem{
					LocalHistorySession: sess,
					AgentID:             agent.ID,
					AgentName:           agent.Name,
				})
			}
			mu.Unlock()
		}(ag)
	}
	wg.Wait()

	sort.Slice(items, func(i, j int) bool {
		return items[i].UpdatedAt > items[j].UpdatedAt
	})
	if len(items) > limit {
		items = items[:limit]
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"sessions":       items,
		"agents_queried": len(targets),
		"errors":         errMsgs,
	})
}

func (s *Server) handleGetLocalHistorySession(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	sessionID := strings.TrimSpace(r.URL.Query().Get("session_id"))
	if sessionID == "" {
		writeError(w, http.StatusBadRequest, "session_id query parameter is required")
		return
	}
	ag, err := s.store.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	ifNoneMatch := strings.TrimSpace(r.URL.Query().Get("version"))
	if ifNoneMatch == "" {
		ifNoneMatch = strings.TrimSpace(r.Header.Get("If-None-Match"))
	}
	var detail hub.LocalHistoryDetail
	if err := s.hub.Call(ctx, p.User.ID, ag.ID, "history.get", hub.GetLocalHistoryParams{
		SessionID:   sessionID,
		MaxEvents:   500,
		IfNoneMatch: ifNoneMatch,
	}, &detail); err != nil {
		handleStoreErr(w, err)
		return
	}

	if detail.NotModified {
		writeJSON(w, http.StatusOK, map[string]any{
			"not_modified": true,
			"version":      detail.Version,
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"session": localHistorySessionItem{
			LocalHistorySession: detail.Session,
			AgentID:             ag.ID,
			AgentName:           ag.Name,
		},
		"events":  detail.Events,
		"version": detail.Version,
	})
}

// Local Project Auto-Discovery & Import (Antigravity, Codex, Claude Code)

type discoveredProjectItem struct {
	hub.DiscoveredProject
	AgentID           string `json:"agent_id"`
	AgentName         string `json:"agent_name"`
	AlreadyImported   bool   `json:"already_imported"`
	ExistingProjectID string `json:"existing_project_id,omitempty"`
}

func (s *Server) queryDiscoveredProjects(ctx context.Context, userID, filterAgentID, filterProvider string) ([]discoveredProjectItem, int, []string, error) {
	agents, err := s.store.ListAgents(ctx, userID)
	if err != nil {
		return nil, 0, nil, err
	}
	existingProjects, err := s.store.ListProjects(ctx, userID)
	if err != nil {
		return nil, 0, nil, err
	}

	// Map (agent_id, cleaned_repo_path) and ("", cleaned_repo_path) -> project ID
	type pathKey struct {
		agentID  string
		repoPath string
	}
	existingByKey := make(map[pathKey]string, len(existingProjects))
	for _, proj := range existingProjects {
		rp := strings.TrimSpace(proj.RepoPath)
		if rp == "" {
			continue
		}
		existingByKey[pathKey{agentID: proj.AgentID, repoPath: filepath.Clean(rp)}] = proj.ID
	}

	var targets []store.Agent
	for _, a := range agents {
		if filterAgentID != "" && a.ID != filterAgentID {
			continue
		}
		if a.Status == "revoked" {
			continue
		}
		if s.hub.IsOnline(userID, a.ID) {
			targets = append(targets, a)
		}
	}

	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		items   = make([]discoveredProjectItem, 0)
		errMsgs = make([]string, 0)
	)
	for _, ag := range targets {
		wg.Add(1)
		go func(agent store.Agent) {
			defer wg.Done()
			rpcCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			var res []hub.DiscoveredProject
			if err := s.hub.Call(rpcCtx, userID, agent.ID, "projects.discover", hub.DiscoverLocalProjectsParams{
				Provider: filterProvider,
			}, &res); err != nil {
				mu.Lock()
				errMsgs = append(errMsgs, fmt.Sprintf("%s: %v", agent.Name, err))
				mu.Unlock()
				return
			}
			mu.Lock()
			for _, dp := range res {
				cleaned := filepath.Clean(strings.TrimSpace(dp.RepoPath))
				existingID := existingByKey[pathKey{agentID: agent.ID, repoPath: cleaned}]
				if existingID == "" {
					existingID = existingByKey[pathKey{agentID: "", repoPath: cleaned}]
				}
				items = append(items, discoveredProjectItem{
					DiscoveredProject: dp,
					AgentID:           agent.ID,
					AgentName:         agent.Name,
					AlreadyImported:   existingID != "",
					ExistingProjectID: existingID,
				})
			}
			mu.Unlock()
		}(ag)
	}
	wg.Wait()

	sort.Slice(items, func(i, j int) bool {
		if items[i].AlreadyImported != items[j].AlreadyImported {
			return !items[i].AlreadyImported
		}
		if items[i].InAllowedRoots != items[j].InAllowedRoots {
			return items[i].InAllowedRoots
		}
		if items[i].AgentName != items[j].AgentName {
			return items[i].AgentName < items[j].AgentName
		}
		return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name)
	})

	return items, len(targets), errMsgs, nil
}

func (s *Server) handleDiscoverProjects(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	filterAgentID := strings.TrimSpace(r.URL.Query().Get("agent_id"))
	filterProvider := strings.TrimSpace(r.URL.Query().Get("provider"))

	items, queried, errMsgs, err := s.queryDiscoveredProjects(r.Context(), p.User.ID, filterAgentID, filterProvider)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"projects":       items,
		"agents_queried": queried,
		"errors":         errMsgs,
	})
}

func (s *Server) handleImportProjects(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	var req struct {
		AgentID          string `json:"agent_id"`
		Provider         string `json:"provider"`
		IncludeDismissed bool   `json:"include_dismissed"`
		Items            []struct {
			AgentID         string   `json:"agent_id"`
			Name            string   `json:"name"`
			RepoPath        string   `json:"repo_path"`
			RepoURL         string   `json:"repo_url"`
			DefaultBranch   string   `json:"default_branch"`
			DefaultProvider string   `json:"default_provider"`
			Sources         []string `json:"sources"`
			ImportSource    string   `json:"import_source"`
		} `json:"items"`
	}
	if !readJSON(w, r, &req) {
		return
	}

	imported := make([]store.Project, 0)
	totalSkipped := 0
	errMsgs := make([]string, 0)
	agentsQueried := 0

	if len(req.Items) > 0 {
		byAgent := make(map[string][]store.Project)
		for _, it := range req.Items {
			agID := strings.TrimSpace(it.AgentID)
			if agID == "" {
				agID = strings.TrimSpace(req.AgentID)
			}
			rp := strings.TrimSpace(it.RepoPath)
			if rp == "" {
				totalSkipped++
				continue
			}
			if agID != "" {
				if _, err := s.store.GetAgent(r.Context(), p.User.ID, agID); err != nil {
					writeError(w, http.StatusBadRequest, "agent not found")
					return
				}
			}
			src := strings.TrimSpace(it.ImportSource)
			if src == "" && len(it.Sources) > 0 {
				src = strings.Join(it.Sources, ",")
			}
			if src == "" {
				src = "manual_import"
			}
			byAgent[agID] = append(byAgent[agID], store.Project{
				AgentID:         agID,
				Name:            strings.TrimSpace(it.Name),
				RepoPath:        rp,
				RepoURL:         strings.TrimSpace(it.RepoURL),
				DefaultBranch:   strings.TrimSpace(it.DefaultBranch),
				DefaultProvider: strings.TrimSpace(it.DefaultProvider),
				ImportSource:    src,
			})
		}
		for agID, cands := range byAgent {
			created, skipped, err := s.store.SyncDiscoveredProjects(r.Context(), p.User.ID, agID, cands, true)
			if err != nil {
				handleStoreErr(w, err)
				return
			}
			imported = append(imported, created...)
			totalSkipped += skipped
		}
	} else {
		items, queried, qErrs, err := s.queryDiscoveredProjects(r.Context(), p.User.ID, strings.TrimSpace(req.AgentID), strings.TrimSpace(req.Provider))
		if err != nil {
			handleStoreErr(w, err)
			return
		}
		agentsQueried = queried
		errMsgs = append(errMsgs, qErrs...)

		byAgent := make(map[string][]store.Project)
		for _, it := range items {
			if !it.InAllowedRoots {
				totalSkipped++
				continue
			}
			byAgent[it.AgentID] = append(byAgent[it.AgentID], store.Project{
				AgentID:         it.AgentID,
				Name:            it.Name,
				RepoPath:        it.RepoPath,
				RepoURL:         it.RepoURL,
				DefaultBranch:   it.DefaultBranch,
				DefaultProvider: it.DefaultProvider,
				ImportSource:    strings.Join(it.Sources, ","),
			})
		}
		for agID, cands := range byAgent {
			created, skipped, err := s.store.SyncDiscoveredProjects(r.Context(), p.User.ID, agID, cands, req.IncludeDismissed)
			if err != nil {
				handleStoreErr(w, err)
				return
			}
			imported = append(imported, created...)
			totalSkipped += skipped
		}
	}

	if len(imported) > 0 {
		s.store.RecordAudit(r.Context(), p.User.ID, "user", "project.import", "project", "", s.clientIP(r), map[string]any{
			"count": len(imported),
		})
		s.hub.Events().Publish(p.User.ID, "projects.synced", map[string]any{
			"count": len(imported),
			"auto":  false,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"imported":       imported,
		"skipped":        totalSkipped,
		"agents_queried": agentsQueried,
		"errors":         errMsgs,
	})
}

func (s *Server) handleListAgentModels(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	ag, err := s.resources.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	provider := hub.NormalizeModelProvider(r.URL.Query().Get("provider"))
	if provider == "" {
		provider = "agy"
	}
	if provider == "shell" {
		writeJSON(w, http.StatusOK, hub.ListModelsResult{
			Provider: "shell",
			Models:   []hub.ProviderModel{},
			Source:   "live",
		})
		return
	}

	refresh := r.URL.Query().Get("refresh") == "1" || strings.EqualFold(r.URL.Query().Get("refresh"), "true")
	if ag.Status != "revoked" && s.hub != nil && s.hub.IsOnline(p.User.ID, ag.ID) {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		var res hub.ListModelsResult
		if err := s.hub.Call(ctx, p.User.ID, ag.ID, "models.list", hub.ListModelsParams{
			Provider: provider,
			Refresh:  refresh,
		}, &res); err == nil {
			if res.Provider == "" {
				res.Provider = provider
			}
			if res.Models == nil {
				res.Models = []hub.ProviderModel{}
			}
			writeJSON(w, http.StatusOK, res)
			return
		} else {
			writeJSON(w, http.StatusOK, hub.ListModelsResult{
				Provider: provider,
				Models:   hub.FallbackModelsForProvider(provider),
				Source:   "fallback",
				Warning:  err.Error(),
			})
			return
		}
	}

	writeJSON(w, http.StatusOK, hub.ListModelsResult{
		Provider: provider,
		Models:   hub.FallbackModelsForProvider(provider),
		Source:   "fallback",
	})
}

func (s *Server) handleListAgentCommands(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	ag, err := s.resources.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	provider := hub.NormalizeModelProvider(r.URL.Query().Get("provider"))
	if provider == "" {
		provider = "agy"
	}
	triggers := hub.CommandTriggersForProvider(provider)
	if provider == "shell" {
		writeJSON(w, http.StatusOK, hub.ListCommandsResult{
			Provider: "shell",
			Triggers: triggers,
			Commands: []hub.ProviderCommand{},
			Source:   "live",
		})
		return
	}

	workDir := strings.TrimSpace(r.URL.Query().Get("work_dir"))
	refresh := r.URL.Query().Get("refresh") == "1" || strings.EqualFold(r.URL.Query().Get("refresh"), "true")
	if ag.Status != "revoked" && s.hub != nil && s.hub.IsOnline(p.User.ID, ag.ID) {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		var res hub.ListCommandsResult
		if err := s.hub.Call(ctx, p.User.ID, ag.ID, "commands.list", hub.ListCommandsParams{
			Provider: provider,
			WorkDir:  workDir,
			Refresh:  refresh,
		}, &res); err == nil {
			if res.Provider == "" {
				res.Provider = provider
			}
			if res.Triggers == nil {
				res.Triggers = triggers
			}
			if res.Commands == nil {
				res.Commands = []hub.ProviderCommand{}
			}
			writeJSON(w, http.StatusOK, res)
			return
		} else {
			writeJSON(w, http.StatusOK, hub.ListCommandsResult{
				Provider: provider,
				WorkDir:  workDir,
				Triggers: triggers,
				Commands: hub.FallbackCommandsForProvider(provider),
				Source:   "fallback",
				Warning:  err.Error(),
			})
			return
		}
	}

	writeJSON(w, http.StatusOK, hub.ListCommandsResult{
		Provider: provider,
		WorkDir:  workDir,
		Triggers: triggers,
		Commands: hub.FallbackCommandsForProvider(provider),
		Source:   "fallback",
	})
}

func (s *Server) handleSearchAgentFiles(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	ag, err := s.resources.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if ag.Status == "revoked" || s.hub == nil || !s.hub.IsOnline(p.User.ID, ag.ID) {
		handleStoreErr(w, hub.ErrAgentOffline)
		return
	}

	limit := 40
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		if n, convErr := strconv.Atoi(rawLimit); convErr == nil && n > 0 && n <= 100 {
			limit = n
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	var res hub.SearchFilesResult
	if err := s.hub.Call(ctx, p.User.ID, ag.ID, "files.search", hub.SearchFilesParams{
		WorkDir: strings.TrimSpace(r.URL.Query().Get("work_dir")),
		Query:   strings.TrimSpace(r.URL.Query().Get("q")),
		Limit:   limit,
	}, &res); err != nil {
		handleStoreErr(w, err)
		return
	}
	if res.Entries == nil {
		res.Entries = []hub.FileEntry{}
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGetAgentQuota(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	ag, err := s.resources.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	provider := hub.NormalizeQuotaProvider(r.URL.Query().Get("provider"))
	if provider == "" {
		provider = "agy"
	}
	if !hub.SupportsQuotaProvider(provider) {
		writeJSON(w, http.StatusOK, hub.ProviderQuotaResult{
			Provider:  provider,
			Supported: false,
			Available: false,
			Source:    "unsupported",
			Groups:    []hub.QuotaGroup{},
		})
		return
	}

	refresh := r.URL.Query().Get("refresh") == "1" || strings.EqualFold(r.URL.Query().Get("refresh"), "true")
	if ag.Status != "revoked" && s.hub != nil && s.hub.IsOnline(p.User.ID, ag.ID) {
		ctx, cancel := context.WithTimeout(r.Context(), 28*time.Second)
		defer cancel()
		var res hub.ProviderQuotaResult
		if err := s.hub.Call(ctx, p.User.ID, ag.ID, "quota.get", hub.GetQuotaParams{
			Provider: provider,
			Refresh:  refresh,
		}, &res); err == nil {
			if res.Provider == "" {
				res.Provider = provider
			}
			res.Supported = true
			if res.Groups == nil {
				res.Groups = []hub.QuotaGroup{}
			}
			writeJSON(w, http.StatusOK, res)
			return
		} else {
			writeJSON(w, http.StatusOK, hub.ProviderQuotaResult{
				Provider:  provider,
				Supported: true,
				Available: false,
				Source:    "error",
				Groups:    []hub.QuotaGroup{},
				Warning:   err.Error(),
			})
			return
		}
	}

	writeJSON(w, http.StatusOK, hub.ProviderQuotaResult{
		Provider:  provider,
		Supported: true,
		Available: false,
		Source:    "offline",
		Groups:    []hub.QuotaGroup{},
	})
}
