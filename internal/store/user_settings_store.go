package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/elda27/vibe-planet/internal/reviewfilter"
	"github.com/jackc/pgx/v5"
)

// UserReviewSettings holds per-user settings for code review Apply auto-commit and
// suspicious/sensitive file filtering.
type UserReviewSettings struct {
	AutoCommitOnApply         bool     `json:"auto_commit_on_apply"`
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

type userSettingsEnvelope struct {
	Review        *UserReviewSettings       `json:"review,omitempty"`
	Notifications *UserNotificationSettings `json:"notifications,omitempty"`
}

func DefaultUserReviewSettings() UserReviewSettings {
	return UserReviewSettings{
		AutoCommitOnApply:         false,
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
	out.AutoCommitMessageTemplate = strings.TrimSpace(out.AutoCommitMessageTemplate)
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
