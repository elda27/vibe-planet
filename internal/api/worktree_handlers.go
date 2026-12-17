package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/kanban"
	"github.com/elda27/vibe-planet/internal/store"
)

func (s *Server) getUserWorktreeSettings(ctx context.Context, userID string) (store.UserWorktreeSettings, error) {
	if s.userSettings == nil {
		return store.DefaultUserWorktreeSettings(), nil
	}
	return s.userSettings.GetUserWorktreeSettings(ctx, userID)
}

func (s *Server) handleAgentListWorktrees(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	ag, err := s.resources.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	workDir := strings.TrimSpace(r.URL.Query().Get("work_dir"))
	if workDir == "" {
		workDir = strings.TrimSpace(r.URL.Query().Get("repo_path"))
	}
	if workDir == "" && len(ag.AllowedRoots) > 0 {
		workDir = strings.TrimSpace(ag.AllowedRoots[0])
	}
	if workDir == "" {
		writeError(w, http.StatusBadRequest, "work_dir query parameter is required")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	var res hub.GitWorktreeListResult
	if err := s.callAgentRPC(ctx, p.User.ID, ag.ID, "git.worktrees.list", hub.GitWorktreeListParams{
		RepoPath: workDir,
	}, &res); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAgentCreateWorktree(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	ag, err := s.resources.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	var req struct {
		RepoPath          string `json:"repo_path"`
		WorkDir           string `json:"work_dir"`
		Branch            string `json:"branch"`
		BaseBranch        string `json:"base_branch"`
		BranchPrefix      string `json:"branch_prefix"`
		LocationMode      string `json:"location_mode"`
		CustomBaseDir     string `json:"custom_base_dir"`
		DirName           string `json:"dir_name"`
		UseExistingBranch bool   `json:"use_existing_branch"`
		SetupScript       string `json:"setup_script"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	repoPath := strings.TrimSpace(req.RepoPath)
	if repoPath == "" {
		repoPath = strings.TrimSpace(req.WorkDir)
	}
	if repoPath == "" {
		writeError(w, http.StatusBadRequest, "repo_path is required")
		return
	}

	wtCfg, _ := s.getUserWorktreeSettings(r.Context(), p.User.ID)
	locMode := strings.TrimSpace(req.LocationMode)
	if locMode == "" {
		locMode = wtCfg.LocationMode
	}
	customBase := strings.TrimSpace(req.CustomBaseDir)
	if customBase == "" && locMode == hub.WorktreeLocationCustom {
		customBase = wtCfg.CustomBaseDir
	}
	branchPrefix := strings.TrimSpace(req.BranchPrefix)
	if branchPrefix == "" {
		branchPrefix = wtCfg.DefaultBranchPrefix
	}

	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	var res hub.GitWorktreeCreateResult
	if err := s.callAgentRPC(ctx, p.User.ID, ag.ID, "git.worktrees.create", hub.GitWorktreeCreateParams{
		RepoPath:          repoPath,
		Branch:            strings.TrimSpace(req.Branch),
		BaseBranch:        strings.TrimSpace(req.BaseBranch),
		BranchPrefix:      branchPrefix,
		LocationMode:      locMode,
		CustomBaseDir:     customBase,
		DirName:           strings.TrimSpace(req.DirName),
		UseExistingBranch: req.UseExistingBranch,
		SetupScript:       req.SetupScript,
	}, &res); err != nil {
		handleStoreErr(w, err)
		return
	}
	if s.store != nil {
		s.store.RecordAudit(r.Context(), p.User.ID, "user", "git.worktree.create", "agent", ag.ID, s.clientIP(r), map[string]any{
			"branch":        res.Worktree.Branch,
			"base_branch":   res.Worktree.BaseBranch,
			"location_mode": res.LocationMode,
		})
	}
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) handleAgentRemoveWorktree(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	ag, err := s.resources.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	var req struct {
		RepoPath     string `json:"repo_path"`
		WorktreePath string `json:"worktree_path"`
		WorkDir      string `json:"work_dir"`
		Force        bool   `json:"force"`
		DeleteBranch *bool  `json:"delete_branch"`
		Prune        *bool  `json:"prune"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if !readJSON(w, r, &req) {
			return
		}
	}
	wtPath := strings.TrimSpace(req.WorktreePath)
	if wtPath == "" {
		wtPath = strings.TrimSpace(req.WorkDir)
	}
	if wtPath == "" {
		wtPath = strings.TrimSpace(r.URL.Query().Get("worktree_path"))
	}
	if wtPath == "" {
		wtPath = strings.TrimSpace(r.URL.Query().Get("work_dir"))
	}
	if wtPath == "" {
		writeError(w, http.StatusBadRequest, "worktree_path is required")
		return
	}
	repoPath := strings.TrimSpace(req.RepoPath)
	if repoPath == "" {
		repoPath = strings.TrimSpace(r.URL.Query().Get("repo_path"))
	}
	if !req.Force && strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("force")), "true") {
		req.Force = true
	}

	wtCfg, _ := s.getUserWorktreeSettings(r.Context(), p.User.ID)
	deleteBranch := wtCfg.AutoDeleteBranchOnRemove
	if req.DeleteBranch != nil {
		deleteBranch = *req.DeleteBranch
	} else if qDel := strings.TrimSpace(r.URL.Query().Get("delete_branch")); qDel != "" {
		deleteBranch = strings.EqualFold(qDel, "true")
	}
	prune := true
	if req.Prune != nil {
		prune = *req.Prune
	}

	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	var res hub.GitWorktreeRemoveResult
	if err := s.callAgentRPC(ctx, p.User.ID, ag.ID, "git.worktrees.remove", hub.GitWorktreeRemoveParams{
		RepoPath:     repoPath,
		WorktreePath: wtPath,
		Force:        req.Force,
		DeleteBranch: deleteBranch,
		Prune:        prune,
	}, &res); err != nil {
		handleStoreErr(w, err)
		return
	}
	if s.store != nil {
		s.store.RecordAudit(r.Context(), p.User.ID, "user", "git.worktree.remove", "agent", ag.ID, s.clientIP(r), map[string]any{
			"deleted_branch": res.DeletedBranch,
			"force":          req.Force,
		})
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAgentCompareWorktree(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	ag, err := s.resources.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	workDir := strings.TrimSpace(r.URL.Query().Get("work_dir"))
	if workDir == "" {
		workDir = strings.TrimSpace(r.URL.Query().Get("worktree_path"))
	}
	if workDir == "" {
		writeError(w, http.StatusBadRequest, "work_dir query parameter is required")
		return
	}
	baseBranch := strings.TrimSpace(r.URL.Query().Get("base_branch"))

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	var res hub.GitWorktreeCompareResult
	if err := s.callAgentRPC(ctx, p.User.ID, ag.ID, "git.worktrees.compare", hub.GitWorktreeCompareParams{
		WorktreePath: workDir,
		BaseBranch:   baseBranch,
	}, &res); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAgentMergeWorktree(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	ag, err := s.resources.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	var req struct {
		WorkDir           string `json:"work_dir"`
		WorktreePath      string `json:"worktree_path"`
		TargetBranch      string `json:"target_branch"`
		Strategy          string `json:"strategy"`
		CommitMessage     string `json:"commit_message"`
		RemoveAfter       bool   `json:"remove_after"`
		DeleteBranchAfter bool   `json:"delete_branch_after"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	wtPath := strings.TrimSpace(req.WorktreePath)
	if wtPath == "" {
		wtPath = strings.TrimSpace(req.WorkDir)
	}
	if wtPath == "" {
		writeError(w, http.StatusBadRequest, "work_dir is required")
		return
	}
	wtCfg, _ := s.getUserWorktreeSettings(r.Context(), p.User.ID)
	strategy := strings.TrimSpace(req.Strategy)
	if strategy == "" {
		strategy = wtCfg.DefaultMergeStrategy
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	var res hub.GitWorktreeMergeResult
	if err := s.callAgentRPC(ctx, p.User.ID, ag.ID, "git.worktrees.merge", hub.GitWorktreeMergeParams{
		WorktreePath:      wtPath,
		TargetBranch:      strings.TrimSpace(req.TargetBranch),
		Strategy:          strategy,
		CommitMessage:     strings.TrimSpace(req.CommitMessage),
		RemoveAfter:       req.RemoveAfter,
		DeleteBranchAfter: req.DeleteBranchAfter,
	}, &res); err != nil {
		if len(res.ConflictFiles) > 0 {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":          err.Error(),
				"conflict_files": res.ConflictFiles,
				"result":         res,
			})
			return
		}
		handleStoreErr(w, err)
		return
	}
	if s.store != nil {
		s.store.RecordAudit(r.Context(), p.User.ID, "user", "git.worktree.merge", "agent", ag.ID, s.clientIP(r), map[string]any{
			"source_branch": res.SourceBranch,
			"target_branch": res.TargetBranch,
			"strategy":      res.Strategy,
			"commit_hash":   res.CommitHash,
		})
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAgentPushWorktree(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	ag, err := s.resources.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	var req struct {
		WorkDir        string `json:"work_dir"`
		WorktreePath   string `json:"worktree_path"`
		Remote         string `json:"remote"`
		SetUpstream    *bool  `json:"set_upstream"`
		ForceWithLease bool   `json:"force_with_lease"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	wtPath := strings.TrimSpace(req.WorktreePath)
	if wtPath == "" {
		wtPath = strings.TrimSpace(req.WorkDir)
	}
	if wtPath == "" {
		writeError(w, http.StatusBadRequest, "work_dir is required")
		return
	}
	setUpstream := true
	if req.SetUpstream != nil {
		setUpstream = *req.SetUpstream
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	var res hub.GitWorktreePushResult
	if err := s.callAgentRPC(ctx, p.User.ID, ag.ID, "git.worktrees.push", hub.GitWorktreePushParams{
		WorktreePath:   wtPath,
		Remote:         strings.TrimSpace(req.Remote),
		SetUpstream:    setUpstream,
		ForceWithLease: req.ForceWithLease,
	}, &res); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAgentCreateWorktreePR(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	ag, err := s.resources.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	var req struct {
		WorkDir      string `json:"work_dir"`
		WorktreePath string `json:"worktree_path"`
		BaseBranch   string `json:"base_branch"`
		Title        string `json:"title"`
		Body         string `json:"body"`
		Draft        bool   `json:"draft"`
		PushFirst    *bool  `json:"push_first"`
		GitHubToken  string `json:"github_token"`
		GitHubRepo   string `json:"github_repo"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	wtPath := strings.TrimSpace(req.WorktreePath)
	if wtPath == "" {
		wtPath = strings.TrimSpace(req.WorkDir)
	}
	if wtPath == "" {
		writeError(w, http.StatusBadRequest, "work_dir is required")
		return
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		writeError(w, http.StatusBadRequest, "title is required")
		return
	}
	pushFirst := true
	if req.PushFirst != nil {
		pushFirst = *req.PushFirst
	}
	ghToken := strings.TrimSpace(req.GitHubToken)

	// Path 1 (Zero-Trust): When github_token is supplied, never forward the token to the remote agent.
	// Push via agent (if requested), resolve branch/remote metadata, then call GitHub REST API from server.
	if ghToken != "" {
		rpcCtx, rpcCancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer rpcCancel()

		var headBranch, remoteURL string
		var pushed bool
		if pushFirst {
			var pushRes hub.GitWorktreePushResult
			if err := s.callAgentRPC(rpcCtx, p.User.ID, ag.ID, "git.worktrees.push", hub.GitWorktreePushParams{
				WorktreePath: wtPath,
				Remote:       "origin",
				SetUpstream:  true,
			}, &pushRes); err != nil {
				handleStoreErr(w, err)
				return
			}
			headBranch = pushRes.Branch
			remoteURL = pushRes.RemoteURL
			pushed = true
		}

		baseBranch := strings.TrimSpace(req.BaseBranch)
		if headBranch == "" || remoteURL == "" || baseBranch == "" {
			var listRes hub.GitWorktreeListResult
			if err := s.callAgentRPC(rpcCtx, p.User.ID, ag.ID, "git.worktrees.list", hub.GitWorktreeListParams{
				RepoPath: wtPath,
			}, &listRes); err == nil {
				if remoteURL == "" {
					remoteURL = listRes.RemoteURL
				}
				if baseBranch == "" {
					baseBranch = listRes.DefaultBranch
				}
				if headBranch == "" {
					for _, wt := range listRes.Worktrees {
						if wt.IsCurrent && wt.Branch != "" {
							headBranch = wt.Branch
							break
						}
					}
				}
			}
		}
		if baseBranch == "" {
			baseBranch = "main"
		}
		if headBranch == "" {
			writeError(w, http.StatusBadRequest, "could not determine current worktree branch")
			return
		}
		repoSpec := strings.TrimSpace(req.GitHubRepo)
		if repoSpec == "" {
			repoSpec = remoteURL
		}
		if repoSpec == "" {
			writeError(w, http.StatusBadRequest, "github_repo or git origin remote URL is required")
			return
		}

		prCtx, prCancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer prCancel()
		pr, err := kanban.CreateGitHubPullRequest(prCtx, s.githubHTTPClient, s.githubAPIBaseURL, repoSpec, ghToken, kanban.GitHubCreatePRRequest{
			Title: title,
			Body:  req.Body,
			Head:  headBranch,
			Base:  baseBranch,
			Draft: req.Draft,
		})
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		res := hub.GitWorktreePRResult{
			URL:        pr.HTMLURL,
			Number:     pr.Number,
			Title:      pr.Title,
			BaseBranch: baseBranch,
			HeadBranch: headBranch,
			Draft:      pr.Draft,
			Via:        "github_api",
			Pushed:     pushed,
		}
		if s.store != nil {
			s.store.RecordAudit(r.Context(), p.User.ID, "user", "git.worktree.pr", "agent", ag.ID, s.clientIP(r), map[string]any{
				"via":         res.Via,
				"number":      res.Number,
				"head_branch": res.HeadBranch,
				"base_branch": res.BaseBranch,
			})
		}
		writeJSON(w, http.StatusCreated, res)
		return
	}

	// Path 2: Fallback to locally authenticated `gh` CLI on the agent host
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	var res hub.GitWorktreePRResult
	if err := s.callAgentRPC(ctx, p.User.ID, ag.ID, "git.worktrees.pr", hub.GitWorktreePRParams{
		WorktreePath: wtPath,
		BaseBranch:   strings.TrimSpace(req.BaseBranch),
		Title:        title,
		Body:         req.Body,
		Draft:        req.Draft,
		PushFirst:    pushFirst,
	}, &res); err != nil {
		handleStoreErr(w, err)
		return
	}
	if s.store != nil {
		s.store.RecordAudit(r.Context(), p.User.ID, "user", "git.worktree.pr", "agent", ag.ID, s.clientIP(r), map[string]any{
			"via":         res.Via,
			"number":      res.Number,
			"head_branch": res.HeadBranch,
			"base_branch": res.BaseBranch,
		})
	}
	writeJSON(w, http.StatusCreated, res)
}
