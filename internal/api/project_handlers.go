package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/store"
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
