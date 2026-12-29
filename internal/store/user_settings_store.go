package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/elda27/vibe-planet/internal/reviewfilter"
	"github.com/jackc/pgx/v5"
)

const (
	AutoCommitModeAuto     = "auto"
	AutoCommitModeDiff     = "diff"
	AutoCommitModeTemplate = "template"
)

// UserReviewSettings holds per-user settings for code review Apply auto-commit and
// suspicious/sensitive file filtering.
type UserReviewSettings struct {
	AutoCommitOnApply         bool     `json:"auto_commit_on_apply"`
	AutoCommitMessageMode     string   `json:"auto_commit_message_mode"`
	AutoCommitMessageLanguage string   `json:"auto_commit_message_language"`
	AutoCommitMessageProvider string   `json:"auto_commit_message_provider"`
	AutoCommitMessageTemplate string   `json:"auto_commit_message_template"`
	SensitiveFilterEnabled    bool     `json:"sensitive_filter_enabled"`
	FilterNewFilesOnly        bool     `json:"filter_new_files_only"`
	DisabledPresetCategories  []string `json:"disabled_preset_categories"`
	CustomDenyPatterns        []string `json:"custom_deny_patterns"`
	CustomAllowPatterns       []string `json:"custom_allow_patterns"`
}

// UserNotificationSettings holds per-user notification delivery and event preferences.
type UserNotificationSettings struct {
	InAppEnabled       bool `json:"in_app_enabled"`
	ToastEnabled       bool `json:"toast_enabled"`
	BrowserPushEnabled bool `json:"browser_push_enabled"`
	WebPushEnabled     bool `json:"web_push_enabled"`
	NotifyOnCompleted  bool `json:"notify_on_completed"`
	NotifyOnFailed     bool `json:"notify_on_failed"`
	NotifyOnPermission bool `json:"notify_on_permission"`
	SoundEnabled       bool `json:"sound_enabled"`
}

func DefaultUserNotificationSettings() UserNotificationSettings {
	return UserNotificationSettings{
		InAppEnabled:       true,
		ToastEnabled:       true,
		BrowserPushEnabled: true,
		WebPushEnabled:     true,
		NotifyOnCompleted:  true,
		NotifyOnFailed:     true,
		NotifyOnPermission: true,
		SoundEnabled:       false,
	}
}

// UserWorktreeSettings holds per-user Git worktree creation & merge preferences.
type UserWorktreeSettings struct {
	LocationMode             string `json:"location_mode"` // "agent_default", "managed", "repo_dotdir", "sibling", "custom"
	CustomBaseDir            string `json:"custom_base_dir"`
	DefaultBranchPrefix      string `json:"default_branch_prefix"`
	DefaultMergeStrategy     string `json:"default_merge_strategy"` // "merge", "squash", "rebase"
	AutoDeleteBranchOnRemove bool   `json:"auto_delete_branch_on_remove"`
}

func DefaultUserWorktreeSettings() UserWorktreeSettings {
	return UserWorktreeSettings{
		LocationMode:             "agent_default",
		CustomBaseDir:            "",
		DefaultBranchPrefix:      "vp/",
		DefaultMergeStrategy:     "merge",
		AutoDeleteBranchOnRemove: false,
	}
}

func NormalizeUserWorktreeSettings(in UserWorktreeSettings) UserWorktreeSettings {
	out := in
	out.LocationMode = strings.ToLower(strings.TrimSpace(out.LocationMode))
	switch out.LocationMode {
	case "agent_default", "managed", "repo_dotdir", "sibling", "custom":
	default:
		out.LocationMode = "agent_default"
	}
	out.CustomBaseDir = strings.TrimSpace(out.CustomBaseDir)
	if len(out.CustomBaseDir) > 512 {
		out.CustomBaseDir = out.CustomBaseDir[:512]
	}
	out.DefaultBranchPrefix = strings.TrimSpace(out.DefaultBranchPrefix)
	if out.DefaultBranchPrefix == "" || strings.HasPrefix(out.DefaultBranchPrefix, "-") || strings.Contains(out.DefaultBranchPrefix, "..") || strings.HasPrefix(out.DefaultBranchPrefix, "/") || len(out.DefaultBranchPrefix) > 40 {
		out.DefaultBranchPrefix = "vp/"
	}
	out.DefaultMergeStrategy = strings.ToLower(strings.TrimSpace(out.DefaultMergeStrategy))
	switch out.DefaultMergeStrategy {
	case "merge", "squash", "rebase":
	default:
		out.DefaultMergeStrategy = "merge"
	}
	return out
}

type userSettingsEnvelope struct {
	Review        *UserReviewSettings       `json:"review,omitempty"`
	Notifications *UserNotificationSettings `json:"notifications,omitempty"`
	Worktree      *UserWorktreeSettings     `json:"worktree,omitempty"`
	Models        *UserModelSettings        `json:"models,omitempty"`
	Chat          *UserChatSettings         `json:"chat,omitempty"`
}

const (
	ChatInitialScrollLatestAITop = "latest_ai_top"
	ChatInitialScrollBottom      = "bottom"
)

// UserChatSettings holds per-user chat timeline display and scroll preferences.
type UserChatSettings struct {
	InitialScrollPosition string `json:"initial_scroll_position"` // "latest_ai_top" (default), "bottom"
	AutoScrollOnStream    bool   `json:"auto_scroll_on_stream"`   // false (default)
}

func DefaultUserChatSettings() UserChatSettings {
	return UserChatSettings{
		InitialScrollPosition: ChatInitialScrollLatestAITop,
		AutoScrollOnStream:    false,
	}
}

func NormalizeUserChatSettings(in UserChatSettings) UserChatSettings {
	out := in
	out.InitialScrollPosition = strings.ToLower(strings.TrimSpace(out.InitialScrollPosition))
	switch out.InitialScrollPosition {
	case ChatInitialScrollLatestAITop, ChatInitialScrollBottom:
	default:
		out.InitialScrollPosition = ChatInitialScrollLatestAITop
	}
	return out
}

const (
	ModelFilterModeAll       = "all"
	ModelFilterModeAllowlist = "allowlist"
	ModelFilterModeDenylist  = "denylist"
)

// ProviderModelFilter defines per-provider model visibility filtering preferences.
type ProviderModelFilter struct {
	Mode            string   `json:"mode"`
	AllowedModels   []string `json:"allowed_models,omitempty"`
	HiddenModels    []string `json:"hidden_models,omitempty"`
	IncludePatterns []string `json:"include_patterns,omitempty"`
	ExcludePatterns []string `json:"exclude_patterns,omitempty"`
}

// UserModelSettings holds per-user model display filtering rules keyed by normalized provider ID.
type UserModelSettings struct {
	Providers map[string]ProviderModelFilter `json:"providers"`
}

func DefaultUserModelSettings() UserModelSettings {
	return UserModelSettings{
		Providers: map[string]ProviderModelFilter{},
	}
}

func normalizeModelProviderKey(raw string) string {
	key := strings.ToLower(strings.TrimSpace(raw))
	switch key {
	case "antigravity":
		return "agy"
	case "claude-code":
		return "claude"
	case "github-copilot":
		return "copilot"
	case "", "shell":
		return ""
	}
	if len(key) > 32 {
		return ""
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		isLower := c >= 'a' && c <= 'z'
		isDigit := c >= '0' && c <= '9'
		if !isLower && !isDigit && c != '-' && c != '_' {
			return ""
		}
	}
	return key
}

func cleanModelFilterList(items []string, maxCount int) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, raw := range items {
		s := strings.TrimSpace(raw)
		if s == "" || len(s) > 128 {
			continue
		}
		invalid := false
		for i := 0; i < len(s); i++ {
			if s[i] < 0x20 || s[i] == 0x7f {
				invalid = true
				break
			}
		}
		if invalid {
			continue
		}
		lk := strings.ToLower(s)
		if seen[lk] {
			continue
		}
		seen[lk] = true
		out = append(out, s)
		if len(out) >= maxCount {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func NormalizeUserModelSettings(in UserModelSettings) UserModelSettings {
	out := UserModelSettings{
		Providers: map[string]ProviderModelFilter{},
	}
	if len(in.Providers) == 0 {
		return out
	}
	for rawProvider, rawFilter := range in.Providers {
		provider := normalizeModelProviderKey(rawProvider)
		if provider == "" {
			continue
		}
		mode := strings.ToLower(strings.TrimSpace(rawFilter.Mode))
		switch mode {
		case ModelFilterModeAll, ModelFilterModeAllowlist, ModelFilterModeDenylist:
		default:
			mode = ModelFilterModeAll
		}
		norm := ProviderModelFilter{
			Mode:            mode,
			AllowedModels:   cleanModelFilterList(rawFilter.AllowedModels, 200),
			HiddenModels:    cleanModelFilterList(rawFilter.HiddenModels, 200),
			IncludePatterns: cleanModelFilterList(rawFilter.IncludePatterns, 100),
			ExcludePatterns: cleanModelFilterList(rawFilter.ExcludePatterns, 100),
		}
		if norm.Mode == ModelFilterModeAll &&
			len(norm.AllowedModels) == 0 &&
			len(norm.HiddenModels) == 0 &&
			len(norm.IncludePatterns) == 0 &&
			len(norm.ExcludePatterns) == 0 {
			continue
		}
		if _, exists := out.Providers[provider]; !exists && len(out.Providers) >= 16 {
			continue
		}
		out.Providers[provider] = norm
	}
	return out
}

func DefaultUserReviewSettings() UserReviewSettings {
	return UserReviewSettings{
		AutoCommitOnApply:         false,
		AutoCommitMessageMode:     AutoCommitModeAuto,
		AutoCommitMessageLanguage: "auto",
		AutoCommitMessageProvider: "",
		AutoCommitMessageTemplate: reviewfilter.DefaultCommitMessageTemplate,
		SensitiveFilterEnabled:    true,
		FilterNewFilesOnly:        true,
		DisabledPresetCategories:  []string{},
		CustomDenyPatterns:        []string{},
		CustomAllowPatterns:       []string{},
	}
}

func NormalizeUserReviewSettings(in UserReviewSettings) UserReviewSettings {
	out := in
	rawTmpl := strings.TrimSpace(out.AutoCommitMessageTemplate)
	out.AutoCommitMessageMode = strings.ToLower(strings.TrimSpace(out.AutoCommitMessageMode))
	switch out.AutoCommitMessageMode {
	case AutoCommitModeAuto, AutoCommitModeDiff, AutoCommitModeTemplate:
	case "":
		// Preserve legacy explicitly customized templates while automatically upgrading
		// default fixed-template users to dynamic commit message generation.
		if rawTmpl != "" && rawTmpl != reviewfilter.DefaultCommitMessageTemplate {
			out.AutoCommitMessageMode = AutoCommitModeTemplate
		} else {
			out.AutoCommitMessageMode = AutoCommitModeAuto
		}
	default:
		out.AutoCommitMessageMode = AutoCommitModeAuto
	}

	out.AutoCommitMessageLanguage = strings.ToLower(strings.TrimSpace(out.AutoCommitMessageLanguage))
	switch out.AutoCommitMessageLanguage {
	case "auto", "en", "ja":
	default:
		out.AutoCommitMessageLanguage = "auto"
	}

	out.AutoCommitMessageProvider = strings.ToLower(strings.TrimSpace(out.AutoCommitMessageProvider))
	switch out.AutoCommitMessageProvider {
	case "", "claude", "codex", "agy", "gemini", "copilot", "opencode":
	default:
		out.AutoCommitMessageProvider = ""
	}

	out.AutoCommitMessageTemplate = rawTmpl
	if out.AutoCommitMessageTemplate == "" {
		out.AutoCommitMessageTemplate = reviewfilter.DefaultCommitMessageTemplate
	}
	if len(out.AutoCommitMessageTemplate) > 240 {
		out.AutoCommitMessageTemplate = out.AutoCommitMessageTemplate[:240]
	}
	out.DisabledPresetCategories = cleanPatternList(out.DisabledPresetCategories, 64)
	out.CustomDenyPatterns = cleanPatternList(out.CustomDenyPatterns, 200)
	out.CustomAllowPatterns = cleanPatternList(out.CustomAllowPatterns, 200)
	return out
}

// EffectiveAutoCommitMessageMode returns the normalized commit message mode.
func (s UserReviewSettings) EffectiveAutoCommitMessageMode() string {
	return NormalizeUserReviewSettings(s).AutoCommitMessageMode
}

func cleanPatternList(items []string, maxCount int) []string {
	out := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, raw := range items {
		s := strings.TrimSpace(raw)
		if s == "" || len(s) > 256 || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
		if len(out) >= maxCount {
			break
		}
	}
	return out
}

func (s UserReviewSettings) FilterConfig() reviewfilter.Config {
	return reviewfilter.Config{
		Enabled:             s.SensitiveFilterEnabled,
		FilterNewFilesOnly:  s.FilterNewFilesOnly,
		DisabledCategories:  s.DisabledPresetCategories,
		CustomDenyPatterns:  s.CustomDenyPatterns,
		CustomAllowPatterns: s.CustomAllowPatterns,
	}
}

func (s *Store) loadUserSettingsEnvelopeTx(ctx context.Context, tx pgx.Tx, userID string) (userSettingsEnvelope, error) {
	var raw json.RawMessage
	err := tx.QueryRow(ctx, `
		SELECT settings_json FROM user_settings WHERE owner_user_id = $1
	`, userID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) || len(raw) == 0 {
		return userSettingsEnvelope{}, nil
	}
	if err != nil {
		return userSettingsEnvelope{}, err
	}
	var env userSettingsEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return userSettingsEnvelope{}, nil
	}
	return env, nil
}

func (s *Store) saveUserSettingsEnvelopeTx(ctx context.Context, tx pgx.Tx, userID string, env userSettingsEnvelope) error {
	raw, err := json.Marshal(env)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO user_settings (owner_user_id, settings_json, updated_at)
		VALUES ($1, $2, NOW())
		ON CONFLICT (owner_user_id) DO UPDATE
		SET settings_json = EXCLUDED.settings_json,
		    updated_at = NOW()
	`, userID, raw)
	return err
}

func (s *Store) GetUserReviewSettings(ctx context.Context, userID string) (UserReviewSettings, error) {
	def := DefaultUserReviewSettings()
	var env userSettingsEnvelope
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		var loadErr error
		env, loadErr = s.loadUserSettingsEnvelopeTx(ctx, tx, userID)
		return loadErr
	})
	if err != nil {
		return def, err
	}
	if env.Review == nil {
		return def, nil
	}
	return NormalizeUserReviewSettings(*env.Review), nil
}

func (s *Store) PutUserReviewSettings(ctx context.Context, userID string, settings UserReviewSettings) error {
	normalized := NormalizeUserReviewSettings(settings)
	return s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		env, err := s.loadUserSettingsEnvelopeTx(ctx, tx, userID)
		if err != nil {
			return err
		}
		env.Review = &normalized
		return s.saveUserSettingsEnvelopeTx(ctx, tx, userID, env)
	})
}

func (s *Store) GetUserNotificationSettings(ctx context.Context, userID string) (UserNotificationSettings, error) {
	def := DefaultUserNotificationSettings()
	var env userSettingsEnvelope
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		var loadErr error
		env, loadErr = s.loadUserSettingsEnvelopeTx(ctx, tx, userID)
		return loadErr
	})
	if err != nil {
		return def, err
	}
	if env.Notifications == nil {
		return def, nil
	}
	return *env.Notifications, nil
}

func (s *Store) PutUserNotificationSettings(ctx context.Context, userID string, settings UserNotificationSettings) error {
	return s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		env, err := s.loadUserSettingsEnvelopeTx(ctx, tx, userID)
		if err != nil {
			return err
		}
		cp := settings
		env.Notifications = &cp
		return s.saveUserSettingsEnvelopeTx(ctx, tx, userID, env)
	})
}

func (s *Store) GetUserWorktreeSettings(ctx context.Context, userID string) (UserWorktreeSettings, error) {
	def := DefaultUserWorktreeSettings()
	var env userSettingsEnvelope
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		var loadErr error
		env, loadErr = s.loadUserSettingsEnvelopeTx(ctx, tx, userID)
		return loadErr
	})
	if err != nil {
		return def, err
	}
	if env.Worktree == nil {
		return def, nil
	}
	return NormalizeUserWorktreeSettings(*env.Worktree), nil
}

func (s *Store) PutUserWorktreeSettings(ctx context.Context, userID string, settings UserWorktreeSettings) error {
	normalized := NormalizeUserWorktreeSettings(settings)
	return s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		env, err := s.loadUserSettingsEnvelopeTx(ctx, tx, userID)
		if err != nil {
			return err
		}
		env.Worktree = &normalized
		return s.saveUserSettingsEnvelopeTx(ctx, tx, userID, env)
	})
}

func (s *Store) GetUserModelSettings(ctx context.Context, userID string) (UserModelSettings, error) {
	def := DefaultUserModelSettings()
	var env userSettingsEnvelope
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		var loadErr error
		env, loadErr = s.loadUserSettingsEnvelopeTx(ctx, tx, userID)
		return loadErr
	})
	if err != nil {
		return def, err
	}
	if env.Models == nil {
		return def, nil
	}
	return NormalizeUserModelSettings(*env.Models), nil
}

func (s *Store) PutUserModelSettings(ctx context.Context, userID string, settings UserModelSettings) error {
	normalized := NormalizeUserModelSettings(settings)
	return s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		env, err := s.loadUserSettingsEnvelopeTx(ctx, tx, userID)
		if err != nil {
			return err
		}
		env.Models = &normalized
		return s.saveUserSettingsEnvelopeTx(ctx, tx, userID, env)
	})
}

func (s *Store) GetUserChatSettings(ctx context.Context, userID string) (UserChatSettings, error) {
	def := DefaultUserChatSettings()
	var env userSettingsEnvelope
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		var loadErr error
		env, loadErr = s.loadUserSettingsEnvelopeTx(ctx, tx, userID)
		return loadErr
	})
	if err != nil {
		return def, err
	}
	if env.Chat == nil {
		return def, nil
	}
	return NormalizeUserChatSettings(*env.Chat), nil
}

func (s *Store) PutUserChatSettings(ctx context.Context, userID string, settings UserChatSettings) error {
	normalized := NormalizeUserChatSettings(settings)
	return s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		env, err := s.loadUserSettingsEnvelopeTx(ctx, tx, userID)
		if err != nil {
			return err
		}
		env.Chat = &normalized
		return s.saveUserSettingsEnvelopeTx(ctx, tx, userID, env)
	})
}
