package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/kanban"
	"github.com/elda27/vibe-planet/internal/store"
)

const (
	maxKanbanLabelDefs        = 64
	maxKanbanSkillRules       = 24
	maxSkillRuleGuidanceLen   = 4000
	maxCustomInstructionsLen  = 8000
)

func sanitizeKanbanLabelCatalog(defs []store.KanbanLabelDef) ([]store.KanbanLabelDef, error) {
	if len(defs) == 0 {
		return []store.KanbanLabelDef{}, nil
	}
	if len(defs) > maxKanbanLabelDefs {
		return nil, fmt.Errorf("maximum %d label definitions allowed", maxKanbanLabelDefs)
	}
	seen := make(map[string]bool, len(defs))
	out := make([]store.KanbanLabelDef, 0, len(defs))
	for _, raw := range defs {
		name := strings.TrimSpace(raw.Name)
		if name == "" {
			continue
		}
		if len(name) > 50 || strings.ContainsAny(name, "\r\n\t") {
			return nil, fmt.Errorf("invalid label name %q", name)
		}
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true

		grp := strings.ToLower(strings.TrimSpace(raw.Group))
		if grp == "" {
			if idx := strings.Index(name, ":"); idx > 0 {
				grp = strings.ToLower(name[:idx])
			}
		}
		if len(grp) > 32 {
			grp = grp[:32]
		}
		color := strings.ToLower(strings.TrimSpace(raw.Color))
		if !validKanbanColumnColors[color] {
			color = ""
		}
		desc := strings.TrimSpace(raw.Description)
		if len(desc) > 100 {
			desc = desc[:100]
		}
		out = append(out, store.KanbanLabelDef{
			Name:        name,
			Group:       grp,
			Color:       color,
			Description: desc,
			Exclusive:   raw.Exclusive,
			Enabled:     raw.Enabled,
		})
	}
	return out, nil
}

func sanitizeKanbanSkillConfig(cfg store.KanbanSkillConfig) (store.KanbanSkillConfig, error) {
	mode := strings.ToLower(strings.TrimSpace(cfg.SyncMode))
	switch mode {
	case "", "commit":
		mode = "commit"
	case "commit_and_push", "branch_pr":
	default:
		return store.KanbanSkillConfig{}, fmt.Errorf("unsupported skill sync_mode %q", cfg.SyncMode)
	}

	custom := strings.TrimSpace(cfg.CustomInstructions)
	if len(custom) > maxCustomInstructionsLen {
		return store.KanbanSkillConfig{}, fmt.Errorf("custom_instructions exceeds maximum length of %d characters", maxCustomInstructionsLen)
	}
	if len(cfg.Rules) > maxKanbanSkillRules {
		return store.KanbanSkillConfig{}, fmt.Errorf("maximum %d skill rules allowed", maxKanbanSkillRules)
	}

	seen := make(map[string]bool, len(cfg.Rules))
	rules := make([]store.KanbanSkillRule, 0, len(cfg.Rules))
	for i, r := range cfg.Rules {
		id := strings.TrimSpace(r.ID)
		if id == "" {
			id = fmt.Sprintf("rule_%d", i+1)
		}
		if !reKanbanHookID.MatchString(id) {
			return store.KanbanSkillConfig{}, fmt.Errorf("invalid skill rule id %q", id)
		}
		if seen[id] {
			continue
		}
		seen[id] = true

		matchCEL := strings.TrimSpace(r.MatchCEL)
		if matchCEL != "" {
			if err := kanban.ValidateCEL(matchCEL); err != nil {
				return store.KanbanSkillConfig{}, fmt.Errorf("invalid match_cel for rule %q: %w", id, err)
			}
		}
		guidance := strings.TrimSpace(r.Guidance)
		if len(guidance) > maxSkillRuleGuidanceLen {
			return store.KanbanSkillConfig{}, fmt.Errorf("guidance for rule %q exceeds %d characters", id, maxSkillRuleGuidanceLen)
		}
		name := strings.TrimSpace(r.Name)
		if len(name) > 120 {
			name = name[:120]
		}
		desc := strings.TrimSpace(r.Description)
		if len(desc) > 240 {
			desc = desc[:240]
		}
		rules = append(rules, store.KanbanSkillRule{
			ID:          id,
			Name:        name,
			Description: desc,
			MatchCEL:    matchCEL,
			Guidance:    guidance,
			Enabled:     r.Enabled,
		})
	}

	slug := strings.TrimSpace(cfg.SkillSlug)
	if len(slug) > 64 {
		slug = slug[:64]
	}

	return store.KanbanSkillConfig{
		Enabled:            cfg.Enabled,
		SkillSlug:          slug,
		AutoCommit:         cfg.AutoCommit,
		SyncMode:           mode,
		SyncGitHubLabels:   cfg.SyncGitHubLabels,
		CustomInstructions: custom,
		Rules:              rules,
	}, nil
}

func (s *Server) syncKanbanWorkspaceSkills(
	ctx context.Context,
	p auth.Principal,
	kw store.KanbanWorkspace,
	prevSyncedProjectIDs []string,
	githubToken string,
	onlyProjectIDs []string,
	clientIP string,
) (store.KanbanWorkspaceSyncState, error) {
	projects, err := s.resources.ListProjects(ctx, p.User.ID)
	if err != nil {
		return store.KanbanWorkspaceSyncState{}, err
	}
	agents, _ := s.resources.ListAgents(ctx, p.User.ID)
	matchedProjects := resolveWorkspaceProjects(kw, projects, agents)

	projectByID := make(map[string]store.Project, len(projects))
	for _, proj := range projects {
		projectByID[proj.ID] = proj
	}
	matchedSet := make(map[string]bool, len(matchedProjects))
	for _, proj := range matchedProjects {
		matchedSet[proj.ID] = true
	}
	onlySet := make(map[string]bool, len(onlyProjectIDs))
	for _, id := range onlyProjectIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			onlySet[trimmed] = true
		}
	}

	rendered, err := kanban.RenderWorkspaceSkill(kw, matchedProjects)
	if err != nil {
		return store.KanbanWorkspaceSyncState{}, err
	}

	nowStr := time.Now().UTC().Format(time.RFC3339)
	syncState := store.KanbanWorkspaceSyncState{
		SkillName:     rendered.SkillName,
		ContentSHA256: rendered.ContentSHA256,
		LastSyncedAt:  nowStr,
		Repos:         make([]store.KanbanRepoSyncStatus, 0, len(matchedProjects)),
	}

	token := strings.TrimSpace(githubToken)
	if token == "" {
		token = strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
	}

	canWriteRepos := p.HasScope("workspace:write")
	syncMode := kw.SkillConfig.SyncMode
	if syncMode == "" {
		syncMode = "commit"
	}

	// 1. Sync (or remove if skill disabled) for currently matched projects
	for _, proj := range matchedProjects {
		if len(onlySet) > 0 && !onlySet[proj.ID] {
			continue
		}
		entry := store.KanbanRepoSyncStatus{
			ProjectID:   proj.ID,
			ProjectName: proj.Name,
			AgentID:     proj.AgentID,
			RepoPath:    proj.RepoPath,
			SkillName:   rendered.SkillName,
			SkillPath:   rendered.RelPath,
			SyncMode:    syncMode,
			SyncedAt:    nowStr,
		}

		if !canWriteRepos {
			entry.Status = "skipped"
			entry.Error = "token lacks workspace:write scope for repository sync"
			syncState.Repos = append(syncState.Repos, entry)
			continue
		}
		if s.rpc == nil || strings.TrimSpace(proj.AgentID) == "" || strings.TrimSpace(proj.RepoPath) == "" {
			entry.Status = "skipped"
			entry.Error = "project has no connected agent or local repo_path"
			syncState.Repos = append(syncState.Repos, entry)
			continue
		}

		rpcCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		var rpcRes hub.GitSyncWorkspaceSkillResult
		rpcErr := s.rpc.Call(rpcCtx, p.User.ID, proj.AgentID, "git.sync_workspace_skill", hub.GitSyncWorkspaceSkillParams{
			RepoPath:      proj.RepoPath,
			WorkspaceID:   kw.ID,
			SkillName:     rendered.SkillName,
			Content:       rendered.Content,
			Remove:        !kw.SkillConfig.Enabled,
			BaseBranch:    proj.DefaultBranch,
			SyncMode:      syncMode,
			CommitMessage: fmt.Sprintf("chore(kanban): sync %s skill (%s)", rendered.SkillName, kw.Name),
			PRTitle:       fmt.Sprintf("chore(kanban): sync %s workspace skill", rendered.SkillName),
		}, &rpcRes)
		cancel()

		if rpcErr != nil {
			if errors.Is(rpcErr, hub.ErrAgentOffline) {
				entry.Status = "offline"
			} else {
				entry.Status = "error"
			}
			entry.Error = rpcErr.Error()
		} else {
			entry.Status = rpcRes.Status
			entry.Branch = rpcRes.Branch
			entry.CommitHash = rpcRes.CommitHash
			entry.PRURL = rpcRes.PRURL
			entry.ContentSHA256 = rendered.ContentSHA256
		}

		// Optional GitHub Labels sync for this repo
		if kw.SkillConfig.SyncGitHubLabels && kw.SkillConfig.Enabled && len(kw.LabelCatalog) > 0 {
			ghRepo, parseErr := kanban.ParseGitHubRepo(firstNonEmpty(proj.RepoURL, kw.GitHubRepo))
			if parseErr == nil && ghRepo != "" {
				if token == "" {
					entry.LabelsError = "github_token is required to sync GitHub labels"
				} else {
					ghCtx, ghCancel := context.WithTimeout(ctx, 20*time.Second)
					n, lerr := kanban.SyncGitHubRepoLabels(ghCtx, s.githubHTTPClient, s.githubAPIBaseURL, ghRepo, token, kw.LabelCatalog)
					ghCancel()
					entry.LabelsSynced = n
					if lerr != nil {
						entry.LabelsError = lerr.Error()
					}
				}
			}
		}

		syncState.Repos = append(syncState.Repos, entry)
	}

	// 2. Clean up removed projects (previously synced by this workspace, no longer matched)
	if canWriteRepos && s.rpc != nil && len(onlySet) == 0 {
		seenRemoved := make(map[string]bool)
		for _, prevID := range prevSyncedProjectIDs {
			pid := strings.TrimSpace(prevID)
			if pid == "" || matchedSet[pid] || seenRemoved[pid] {
				continue
			}
			seenRemoved[pid] = true
			proj, ok := projectByID[pid]
			if !ok || strings.TrimSpace(proj.AgentID) == "" || strings.TrimSpace(proj.RepoPath) == "" {
				continue
			}
			rpcCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			var rmRes hub.GitSyncWorkspaceSkillResult
			_ = s.rpc.Call(rpcCtx, p.User.ID, proj.AgentID, "git.sync_workspace_skill", hub.GitSyncWorkspaceSkillParams{
				RepoPath:      proj.RepoPath,
				WorkspaceID:   kw.ID,
				SkillName:     rendered.SkillName,
				Remove:        true,
				BaseBranch:    proj.DefaultBranch,
				SyncMode:      syncMode,
				CommitMessage: fmt.Sprintf("chore(kanban): remove %s skill (%s)", rendered.SkillName, kw.Name),
			}, &rmRes)
			cancel()
		}
	}

	if _, uerr := s.resources.UpdateKanbanWorkspaceSyncState(ctx, p.User.ID, kw.ID, syncState); uerr != nil {
		return syncState, uerr
	}

	s.recordAudit(ctx, p.User.ID, "user", "kanban.workspace.skill_sync", "kanban_workspace", kw.ID, clientIP, map[string]any{
		"skill_name": rendered.SkillName,
		"sync_mode":  syncMode,
		"repo_count": len(syncState.Repos),
	})

	return syncState, nil
}

func (s *Server) handleSyncKanbanWorkspaceSkills(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	kwID := r.PathValue("id")
	kw, err := s.resources.GetKanbanWorkspace(r.Context(), p.User.ID, kwID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	var req struct {
		GitHubToken string   `json:"github_token"`
		ProjectIDs  []string `json:"project_ids"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if !readJSON(w, r, &req) {
			return
		}
	}
	if !kw.SkillConfig.Enabled {
		writeError(w, http.StatusBadRequest, "workspace skill generation is disabled")
		return
	}

	syncState, err := s.syncKanbanWorkspaceSkills(r.Context(), p, kw, nil, req.GitHubToken, req.ProjectIDs, s.clientIP(r))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	kw.SyncState = syncState
	one := []store.KanbanWorkspace{kw}
	s.populateKanbanWorkspaceMatches(r.Context(), p.User.ID, one)
	kw = one[0]
	if s.hub != nil {
		s.hub.Events().Publish(p.User.ID, "kanban_workspace.updated", kw)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace":  kw,
		"sync_state": syncState,
	})
}
