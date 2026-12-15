package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/reviewfilter"
	"github.com/elda27/vibe-planet/internal/store"
)

type userSettingsStore interface {
	GetUserReviewSettings(ctx context.Context, userID string) (store.UserReviewSettings, error)
	PutUserReviewSettings(ctx context.Context, userID string, settings store.UserReviewSettings) error
}

type agentRPCCaller interface {
	Call(ctx context.Context, userID, agentID, method string, params any, out any) error
}

func (s *Server) getUserReviewSettings(ctx context.Context, userID string) (store.UserReviewSettings, error) {
	if s.userSettings == nil {
		return store.DefaultUserReviewSettings(), nil
	}
	return s.userSettings.GetUserReviewSettings(ctx, userID)
}

func (s *Server) callAgentRPC(ctx context.Context, userID, agentID, method string, params any, out any) error {
	if s.rpc != nil {
		return s.rpc.Call(ctx, userID, agentID, method, params, out)
	}
	if s.hub == nil {
		return hub.ErrAgentOffline
	}
	return s.hub.Call(ctx, userID, agentID, method, params, out)
}

func (s *Server) handleGetUserSettings(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	reviewCfg, err := s.getUserReviewSettings(r.Context(), p.User.ID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"review":  reviewCfg,
		"presets": reviewfilter.DefaultPresets(),
	})
}

func (s *Server) handleUpdateUserSettings(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	var req struct {
		Review *store.UserReviewSettings `json:"review"`
	}
	if !readJSON(w, r, &req) || req.Review == nil {
		writeError(w, http.StatusBadRequest, "review settings payload is required")
		return
	}
	normalized := store.NormalizeUserReviewSettings(*req.Review)
	if s.userSettings != nil {
		if err := s.userSettings.PutUserReviewSettings(r.Context(), p.User.ID, normalized); err != nil {
			handleStoreErr(w, err)
			return
		}
	}
	if s.store != nil {
		s.store.RecordAudit(r.Context(), p.User.ID, "user", "settings.user.update", "user_settings", p.User.ID, s.clientIP(r), map[string]any{
			"auto_commit_on_apply":     normalized.AutoCommitOnApply,
			"sensitive_filter_enabled": normalized.SensitiveFilterEnabled,
			"filter_new_files_only":    normalized.FilterNewFilesOnly,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"review":  normalized,
		"presets": reviewfilter.DefaultPresets(),
	})
}

func (s *Server) handleAgentGitChanges(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	ag, err := s.resources.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	workDir := strings.TrimSpace(r.URL.Query().Get("work_dir"))
	if workDir == "" && len(ag.AllowedRoots) > 0 {
		workDir = strings.TrimSpace(ag.AllowedRoots[0])
	}
	if workDir == "" {
		writeError(w, http.StatusBadRequest, "work_dir query parameter is required")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	var res hub.GitReviewChangesResult
	if err := s.callAgentRPC(ctx, p.User.ID, ag.ID, "git.review_changes", hub.GitReviewChangesParams{
		WorktreePath: workDir,
	}, &res); err != nil {
		handleStoreErr(w, err)
		return
	}

	reviewCfg, err := s.getUserReviewSettings(r.Context(), p.User.ID)
	if err == nil {
		filterCfg := reviewCfg.FilterConfig()
		for i := range res.Files {
			dec := reviewfilter.Evaluate(filterCfg, res.Files[i].Path, res.Files[i].IsNew)
			res.Files[i].Blocked = dec.Blocked
			res.Files[i].BlockCategory = dec.Category
			res.Files[i].BlockReason = dec.Reason
			res.Files[i].BlockRule = dec.Rule
		}
	}

	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAgentGitApply(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	ag, err := s.resources.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	var req struct {
		WorkDir       string   `json:"work_dir"`
		Paths         []string `json:"paths"`
		CommitMessage string   `json:"commit_message"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	workDir := strings.TrimSpace(req.WorkDir)
	if workDir == "" {
		writeError(w, http.StatusBadRequest, "work_dir is required")
		return
	}
	if len(req.Paths) == 0 {
		writeError(w, http.StatusBadRequest, "paths is required")
		return
	}

	reviewCfg, err := s.getUserReviewSettings(r.Context(), p.User.ID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	// Inspect actual git state on the agent to accurately identify newly created files
	// and enforce server-side sensitive file filtering before staging/committing.
	inspectCtx, inspectCancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer inspectCancel()
	var currentChanges hub.GitReviewChangesResult
	if err := s.callAgentRPC(inspectCtx, p.User.ID, ag.ID, "git.review_changes", hub.GitReviewChangesParams{
		WorktreePath: workDir,
	}, &currentChanges); err != nil {
		handleStoreErr(w, err)
		return
	}

	fileMeta := make(map[string]hub.GitReviewFile, len(currentChanges.Files))
	for _, f := range currentChanges.Files {
		fileMeta[f.Path] = f
	}

	filterCfg := reviewCfg.FilterConfig()
	allowedPaths := make([]string, 0, len(req.Paths))
	blockedFiles := make([]hub.GitBlockedFileNotice, 0)
	seen := make(map[string]bool, len(req.Paths))
	for _, raw := range req.Paths {
		rel := strings.TrimSpace(raw)
		if rel == "" || seen[rel] {
			continue
		}
		seen[rel] = true
		meta, exists := fileMeta[rel]
		// If unknown to git status, treat conservatively as new so sensitive patterns still block.
		isNew := !exists || meta.IsNew
		dec := reviewfilter.Evaluate(filterCfg, rel, isNew)
		if dec.Blocked {
			blockedFiles = append(blockedFiles, hub.GitBlockedFileNotice{
				Path:     rel,
				Category: dec.Category,
				Reason:   dec.Reason,
				Rule:     dec.Rule,
			})
			continue
		}
		allowedPaths = append(allowedPaths, rel)
	}

	if len(allowedPaths) == 0 {
		writeJSON(w, http.StatusOK, hub.GitApplyResult{
			AppliedPaths: []string{},
			Committed:    false,
			BlockedFiles: blockedFiles,
		})
		return
	}

	commitMsg := strings.TrimSpace(req.CommitMessage)
	if reviewCfg.AutoCommitOnApply && commitMsg == "" {
		commitMsg = reviewfilter.FormatCommitMessage(reviewCfg.AutoCommitMessageTemplate, allowedPaths)
	}

	applyCtx, applyCancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer applyCancel()
	var applyRes hub.GitApplyResult
	if err := s.callAgentRPC(applyCtx, p.User.ID, ag.ID, "git.apply", hub.GitApplyParams{
		WorktreePath:  workDir,
		Paths:         allowedPaths,
		AutoCommit:    reviewCfg.AutoCommitOnApply,
		CommitMessage: commitMsg,
	}, &applyRes); err != nil {
		handleStoreErr(w, err)
		return
	}
	applyRes.BlockedFiles = blockedFiles

	if s.store != nil {
		s.store.RecordAudit(r.Context(), p.User.ID, "user", "git.apply", "agent", ag.ID, s.clientIP(r), map[string]any{
			"applied_count": len(applyRes.AppliedPaths),
			"blocked_count": len(blockedFiles),
			"committed":     applyRes.Committed,
			"commit_hash":   applyRes.CommitHash,
		})
	}
	writeJSON(w, http.StatusOK, applyRes)
}

func (s *Server) handleAgentGitRevert(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	ag, err := s.resources.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	var req struct {
		WorkDir string   `json:"work_dir"`
		Paths   []string `json:"paths"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	workDir := strings.TrimSpace(req.WorkDir)
	if workDir == "" {
		writeError(w, http.StatusBadRequest, "work_dir is required")
		return
	}
	if len(req.Paths) == 0 {
		writeError(w, http.StatusBadRequest, "paths is required")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	var res hub.GitRevertResult
	if err := s.callAgentRPC(ctx, p.User.ID, ag.ID, "git.revert", hub.GitRevertParams{
		WorktreePath: workDir,
		Paths:        req.Paths,
	}, &res); err != nil {
		handleStoreErr(w, err)
		return
	}
	if s.store != nil {
		s.store.RecordAudit(r.Context(), p.User.ID, "user", "git.revert", "agent", ag.ID, s.clientIP(r), map[string]any{
			"reverted_count": len(res.RevertedPaths),
		})
	}
	writeJSON(w, http.StatusOK, res)
}
