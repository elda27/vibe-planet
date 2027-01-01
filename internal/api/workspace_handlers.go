package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/store"
	"github.com/google/uuid"
)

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

func resolveProvisionAgentID(
	proj store.Project,
	requestedAgentID string,
	agents []store.Agent,
	isOnline func(string) bool,
	dirExists func(agentID, dir string) bool,
) (string, error) {
	projAgentID := strings.TrimSpace(proj.AgentID)
	reqAgentID := strings.TrimSpace(requestedAgentID)
	if projAgentID != "" && reqAgentID != "" && projAgentID != reqAgentID {
		return "", fmt.Errorf("project %q is assigned to agent %s, which conflicts with requested agent %s", proj.Name, projAgentID, reqAgentID)
	}
	if target := firstNonEmpty(reqAgentID, projAgentID); target != "" {
		if repoPath := strings.TrimSpace(proj.RepoPath); repoPath != "" && strings.TrimSpace(proj.RepoURL) == "" && dirExists != nil {
			if isOnline == nil || isOnline(target) {
				if !dirExists(target, repoPath) {
					return "", fmt.Errorf("project %q directory %q does not exist on agent %s", proj.Name, repoPath, target)
				}
			}
		}
		return target, nil
	}

	online := make([]store.Agent, 0, len(agents))
	for _, a := range agents {
		if a.Status != "revoked" && isOnline(a.ID) {
			online = append(online, a)
		}
	}
	if len(online) == 0 {
		return "", hub.ErrAgentOffline
	}

	if repoPath := strings.TrimSpace(proj.RepoPath); repoPath != "" {
		for _, a := range online {
			if dirExists(a.ID, repoPath) {
				return a.ID, nil
			}
		}
		return "", fmt.Errorf("project %q directory %q does not exist on any online agent", proj.Name, repoPath)
	}
	return online[0].ID, nil
}

func (s *Server) provisionWorkspace(ctx context.Context, userID string, proj store.Project, agentID, name, branch string) (store.Workspace, error) {
	var agents []store.Agent
	if strings.TrimSpace(agentID) == "" && strings.TrimSpace(proj.AgentID) == "" {
		var err error
		agents, err = s.store.ListAgents(ctx, userID)
		if err != nil {
			return store.Workspace{}, err
		}
	}
	resolvedAgentID, err := resolveProvisionAgentID(
		proj,
		agentID,
		agents,
		func(id string) bool { return s.hub.IsOnline(userID, id) },
		func(id, dir string) bool { return s.probeAgentDirExists(ctx, userID, id, dir) },
	)
	if err != nil {
		return store.Workspace{}, err
	}
	agentID = resolvedAgentID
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
