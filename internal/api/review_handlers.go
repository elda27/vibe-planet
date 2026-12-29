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
	GetUserWorktreeSettings(ctx context.Context, userID string) (store.UserWorktreeSettings, error)
	PutUserWorktreeSettings(ctx context.Context, userID string, settings store.UserWorktreeSettings) error
	GetUserModelSettings(ctx context.Context, userID string) (store.UserModelSettings, error)
	PutUserModelSettings(ctx context.Context, userID string, settings store.UserModelSettings) error
	GetUserChatSettings(ctx context.Context, userID string) (store.UserChatSettings, error)
	PutUserChatSettings(ctx context.Context, userID string, settings store.UserChatSettings) error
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

func (s *Server) getUserModelSettings(ctx context.Context, userID string) (store.UserModelSettings, error) {
	if s.userSettings == nil {
		return store.DefaultUserModelSettings(), nil
	}
	return s.userSettings.GetUserModelSettings(ctx, userID)
}

func (s *Server) getUserChatSettings(ctx context.Context, userID string) (store.UserChatSettings, error) {
	if s.userSettings == nil {
		return store.DefaultUserChatSettings(), nil
	}
	return s.userSettings.GetUserChatSettings(ctx, userID)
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
	worktreeCfg, err := s.getUserWorktreeSettings(r.Context(), p.User.ID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	modelsCfg, err := s.getUserModelSettings(r.Context(), p.User.ID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	chatCfg, err := s.getUserChatSettings(r.Context(), p.User.ID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"review":   reviewCfg,
		"worktree": worktreeCfg,
		"models":   modelsCfg,
		"chat":     chatCfg,
		"presets":  reviewfilter.DefaultPresets(),
	})
}

func (s *Server) handleUpdateUserSettings(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	var req struct {
		Review   *store.UserReviewSettings   `json:"review"`
		Worktree *store.UserWorktreeSettings `json:"worktree"`
		Models   *store.UserModelSettings    `json:"models"`
		Chat     *store.UserChatSettings     `json:"chat"`
	}
	if !readJSON(w, r, &req) || (req.Review == nil && req.Worktree == nil && req.Models == nil && req.Chat == nil) {
		writeError(w, http.StatusBadRequest, "review, worktree, models, or chat settings payload is required")
		return
	}

	reviewCfg, err := s.getUserReviewSettings(r.Context(), p.User.ID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	worktreeCfg, err := s.getUserWorktreeSettings(r.Context(), p.User.ID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	modelsCfg, err := s.getUserModelSettings(r.Context(), p.User.ID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	chatCfg, err := s.getUserChatSettings(r.Context(), p.User.ID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	auditMeta := map[string]any{}
	if req.Review != nil {
		reviewCfg = store.NormalizeUserReviewSettings(*req.Review)
		if s.userSettings != nil {
			if err := s.userSettings.PutUserReviewSettings(r.Context(), p.User.ID, reviewCfg); err != nil {
				handleStoreErr(w, err)
				return
			}
		}
		auditMeta["auto_commit_on_apply"] = reviewCfg.AutoCommitOnApply
		auditMeta["auto_commit_message_mode"] = reviewCfg.AutoCommitMessageMode
		auditMeta["sensitive_filter_enabled"] = reviewCfg.SensitiveFilterEnabled
		auditMeta["filter_new_files_only"] = reviewCfg.FilterNewFilesOnly
	}
	if req.Worktree != nil {
		worktreeCfg = store.NormalizeUserWorktreeSettings(*req.Worktree)
		if s.userSettings != nil {
			if err := s.userSettings.PutUserWorktreeSettings(r.Context(), p.User.ID, worktreeCfg); err != nil {
				handleStoreErr(w, err)
				return
			}
		}
		auditMeta["worktree_location_mode"] = worktreeCfg.LocationMode
		auditMeta["worktree_merge_strategy"] = worktreeCfg.DefaultMergeStrategy
	}
	if req.Models != nil {
		modelsCfg = store.NormalizeUserModelSettings(*req.Models)
		if s.userSettings != nil {
			if err := s.userSettings.PutUserModelSettings(r.Context(), p.User.ID, modelsCfg); err != nil {
				handleStoreErr(w, err)
				return
			}
		}
		auditMeta["models_providers_configured"] = len(modelsCfg.Providers)
	}
	if req.Chat != nil {
		chatCfg = store.NormalizeUserChatSettings(*req.Chat)
		if s.userSettings != nil {
			if err := s.userSettings.PutUserChatSettings(r.Context(), p.User.ID, chatCfg); err != nil {
				handleStoreErr(w, err)
				return
			}
		}
		auditMeta["chat_initial_scroll_position"] = chatCfg.InitialScrollPosition
		auditMeta["chat_auto_scroll_on_stream"] = chatCfg.AutoScrollOnStream
	}
	if s.store != nil {
		s.store.RecordAudit(r.Context(), p.User.ID, "user", "settings.user.update", "user_settings", p.User.ID, s.clientIP(r), auditMeta)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"review":   reviewCfg,
		"worktree": worktreeCfg,
		"models":   modelsCfg,
		"chat":     chatCfg,
		"presets":  reviewfilter.DefaultPresets(),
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

	rawTouched := r.URL.Query()["touched_path"]
	var touchedPaths []string
	if len(rawTouched) > 0 {
		seen := make(map[string]bool, len(rawTouched))
		for _, raw := range rawTouched {
			tp := strings.TrimSpace(raw)
			if tp == "" || seen[tp] {
				continue
			}
			seen[tp] = true
			touchedPaths = append(touchedPaths, tp)
			if len(touchedPaths) >= 64 {
				break
			}
		}
	}

	if workDir == "" && len(touchedPaths) == 0 {
		writeError(w, http.StatusBadRequest, "work_dir query parameter is required")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	var res hub.GitReviewChangesResult
	if err := s.callAgentRPC(ctx, p.User.ID, ag.ID, "git.review_changes", hub.GitReviewChangesParams{
		WorktreePath: workDir,
		TouchedPaths: touchedPaths,
	}, &res); err != nil {
		handleStoreErr(w, err)
		return
	}

	reviewCfg, err := s.getUserReviewSettings(r.Context(), p.User.ID)
	if err == nil {
		filterCfg := reviewCfg.FilterConfig()
		annotateFiles := func(files []hub.GitReviewFile) {
			for i := range files {
				dec := reviewfilter.Evaluate(filterCfg, files[i].Path, files[i].IsNew)
				files[i].Blocked = dec.Blocked
				files[i].BlockCategory = dec.Category
				files[i].BlockReason = dec.Reason
				files[i].BlockRule = dec.Rule
			}
		}
		annotateFiles(res.Files)
		for i := range res.Repos {
			annotateFiles(res.Repos[i].Files)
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
		Provider      string   `json:"provider"`
		ContextHint   string   `json:"context_hint"`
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
	allowedDiffFiles := make([]reviewfilter.CommitDiffFile, 0, len(req.Paths))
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
		if exists {
			allowedDiffFiles = append(allowedDiffFiles, reviewfilter.CommitDiffFile{
				Path:      meta.Path,
				OldPath:   meta.OldPath,
				Status:    meta.Status,
				IsNew:     meta.IsNew,
				Additions: meta.Additions,
				Deletions: meta.Deletions,
				Patch:     meta.Patch,
			})
		} else {
			allowedDiffFiles = append(allowedDiffFiles, reviewfilter.CommitDiffFile{
				Path:   rel,
				Status: "modified",
			})
		}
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
	generateCommitMsg := false
	preferredProvider := ""
	commitLang := reviewCfg.AutoCommitMessageLanguage
	if reviewCfg.AutoCommitOnApply && commitMsg == "" {
		switch reviewCfg.EffectiveAutoCommitMessageMode() {
		case store.AutoCommitModeTemplate:
			commitMsg = reviewfilter.FormatCommitMessage(reviewCfg.AutoCommitMessageTemplate, allowedPaths)
		case store.AutoCommitModeDiff:
			commitMsg = reviewfilter.GenerateCommitMessageFromDiff(allowedDiffFiles, commitLang)
		default:
			generateCommitMsg = true
			// Populate a smart diff-based fallback so even older agents that do not yet
			// support generate_commit_message never fall back to a static boilerplate message.
			commitMsg = reviewfilter.GenerateCommitMessageFromDiff(allowedDiffFiles, commitLang)
			preferredProvider = strings.TrimSpace(reviewCfg.AutoCommitMessageProvider)
			if preferredProvider == "" {
				preferredProvider = strings.TrimSpace(req.Provider)
			}
		}
	}

	applyTimeout := 45 * time.Second
	if generateCommitMsg {
		applyTimeout = 60 * time.Second
	}
	applyCtx, applyCancel := context.WithTimeout(r.Context(), applyTimeout)
	defer applyCancel()
	var applyRes hub.GitApplyResult
	if err := s.callAgentRPC(applyCtx, p.User.ID, ag.ID, "git.apply", hub.GitApplyParams{
		WorktreePath:          workDir,
		Paths:                 allowedPaths,
		AutoCommit:            reviewCfg.AutoCommitOnApply,
		CommitMessage:         commitMsg,
		GenerateCommitMessage: generateCommitMsg,
		PreferredProvider:     preferredProvider,
		CommitMessageLanguage: commitLang,
		ContextHint:           strings.TrimSpace(req.ContextHint),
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

func (s *Server) generateCommitMessageViaAgent(
	ctx context.Context,
	userID, agentID, workDir string,
	paths []string,
	preferredProvider, language, contextHint string,
) (hub.GitGenerateCommitMessageResult, error) {
	var res hub.GitGenerateCommitMessageResult
	err := s.callAgentRPC(ctx, userID, agentID, "git.generate_commit_message", hub.GitGenerateCommitMessageParams{
		WorktreePath:      workDir,
		Paths:             paths,
		PreferredProvider: preferredProvider,
		Language:          language,
		ContextHint:       contextHint,
	}, &res)
	if err == nil && strings.TrimSpace(res.Message) != "" {
		return res, nil
	}
	// Graceful fallback for older agent binaries that do not yet implement git.generate_commit_message.
	if err != nil && !strings.Contains(strings.ToLower(err.Error()), "unknown rpc method") {
		return hub.GitGenerateCommitMessageResult{}, err
	}

	var changes hub.GitReviewChangesResult
	if cerr := s.callAgentRPC(ctx, userID, agentID, "git.review_changes", hub.GitReviewChangesParams{
		WorktreePath: workDir,
	}, &changes); cerr != nil {
		return hub.GitGenerateCommitMessageResult{}, cerr
	}
	pathFilter := make(map[string]bool, len(paths))
	for _, raw := range paths {
		if rel := strings.TrimSpace(raw); rel != "" {
			pathFilter[rel] = true
		}
	}
	diffFiles := make([]reviewfilter.CommitDiffFile, 0, len(changes.Files))
	for _, f := range changes.Files {
		if len(pathFilter) > 0 && !pathFilter[f.Path] {
			continue
		}
		diffFiles = append(diffFiles, reviewfilter.CommitDiffFile{
			Path:      f.Path,
			OldPath:   f.OldPath,
			Status:    f.Status,
			IsNew:     f.IsNew,
			Additions: f.Additions,
			Deletions: f.Deletions,
			Patch:     f.Patch,
		})
	}
	return hub.GitGenerateCommitMessageResult{
		Message: reviewfilter.GenerateCommitMessageFromDiff(diffFiles, language),
		Source:  "diff",
	}, nil
}

func (s *Server) handleAgentGitCommitMessage(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	ag, err := s.resources.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	var req struct {
		WorkDir     string   `json:"work_dir"`
		Paths       []string `json:"paths"`
		Provider    string   `json:"provider"`
		Language    string   `json:"language"`
		ContextHint string   `json:"context_hint"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	workDir := strings.TrimSpace(req.WorkDir)
	if workDir == "" && len(ag.AllowedRoots) > 0 {
		workDir = strings.TrimSpace(ag.AllowedRoots[0])
	}
	if workDir == "" {
		writeError(w, http.StatusBadRequest, "work_dir is required")
		return
	}

	reviewCfg, err := s.getUserReviewSettings(r.Context(), p.User.ID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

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
	res, err := s.generateCommitMessageViaAgent(ctx, p.User.ID, ag.ID, workDir, req.Paths, prov, lang, strings.TrimSpace(req.ContextHint))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
