package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/config"
	vpcrypto "github.com/elda27/vibe-planet/internal/crypto"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/netproxy"
	"github.com/elda27/vibe-planet/internal/store"
	"github.com/elda27/vibe-planet/internal/webpush"
)

const systemSettingWebPushVAPID = "webpush_vapid"

type notificationStore interface {
	CreateNotification(ctx context.Context, userID string, n store.Notification) (store.Notification, error)
	ListNotifications(ctx context.Context, userID string, limit int, unreadOnly bool) ([]store.Notification, error)
	CountUnreadNotifications(ctx context.Context, userID string) (int, error)
	MarkNotificationRead(ctx context.Context, userID, id string) (store.Notification, error)
	MarkAllNotificationsRead(ctx context.Context, userID string) (int64, error)
	MarkNotificationsReadByTarget(ctx context.Context, userID string, sessionIDs, taskIDs []string) ([]string, error)
	MarkSessionPermissionNotificationsRead(ctx context.Context, userID, sessionID string) (int64, error)
	DeleteNotification(ctx context.Context, userID, id string) error
	ClearNotifications(ctx context.Context, userID string, readOnly bool) (int64, error)
	UpsertPushSubscription(ctx context.Context, userID string, sub store.PushSubscription) (store.PushSubscription, error)
	ListPushSubscriptions(ctx context.Context, userID string) ([]store.PushSubscription, error)
	DeletePushSubscription(ctx context.Context, userID, id string) error
	DeletePushSubscriptionByEndpoint(ctx context.Context, userID, endpoint string) error
	UpdatePushSubscriptionDeliveryStatus(ctx context.Context, userID, id, lastError string) error
	GetUserNotificationSettings(ctx context.Context, userID string) (store.UserNotificationSettings, error)
	PutUserNotificationSettings(ctx context.Context, userID string, settings store.UserNotificationSettings) error
}

type vapidSettingMeta struct {
	PublicKey string `json:"public_key"`
	Subject   string `json:"subject"`
}

// BootstrapWebPush loads or auto-generates the server's ECDSA P-256 VAPID keypair,
// encrypting the private scalar at rest with AES-256-GCM inside system_settings.
func BootstrapWebPush(ctx context.Context, st *store.Store, cfg config.ServerConfig) (*webpush.Client, error) {
	return BootstrapWebPushWithProxy(ctx, st, cfg, nil)
}

// BootstrapWebPushWithProxy loads or generates VAPID keys and constructs a Web Push client
// wired to the server's hot-reloadable enterprise outbound proxy manager.
func BootstrapWebPushWithProxy(ctx context.Context, st *store.Store, cfg config.ServerConfig, proxyMgr *netproxy.Manager) (*webpush.Client, error) {
	subject := "mailto:notifications@" + strings.TrimSpace(cfg.TrustDomain)
	if strings.TrimSpace(cfg.TrustDomain) == "" {
		subject = "mailto:notifications@vibe-planet.local"
	}
	encKey := vpcrypto.DeriveKey(cfg.MasterSecret())

	if st != nil {
		rec, err := st.GetSystemSetting(ctx, systemSettingWebPushVAPID)
		if err == nil && len(rec.EncryptedBlob) > 0 {
			var meta vapidSettingMeta
			_ = json.Unmarshal(rec.ValueJSON, &meta)
			if kp, loadErr := webpush.LoadVAPIDKeys(meta.PublicKey, meta.Subject, rec.EncryptedBlob, encKey); loadErr == nil {
				slog.Info("loaded persisted Web Push VAPID keys", "subject", kp.Subject)
				return webpush.NewClientWithProxyManager(kp, proxyMgr), nil
			} else {
				slog.Warn("failed to decrypt persisted VAPID keys; regenerating", "err", loadErr)
			}
		} else if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
	}

	kp, err := webpush.GenerateVAPIDKeys(subject)
	if err != nil {
		return nil, err
	}
	if st != nil {
		encPriv, err := kp.EncryptPrivateKey(encKey)
		if err != nil {
			return nil, err
		}
		metaJSON, err := json.Marshal(vapidSettingMeta{
			PublicKey: kp.PublicKey,
			Subject:   kp.Subject,
		})
		if err != nil {
			return nil, err
		}
		if err := st.PutSystemSetting(ctx, systemSettingWebPushVAPID, metaJSON, encPriv, "system"); err != nil {
			return nil, err
		}
		slog.Info("generated and persisted Web Push VAPID keys", "subject", kp.Subject)
	}
	return webpush.NewClientWithProxyManager(kp, proxyMgr), nil
}

func (s *Server) SetWebPushClient(c *webpush.Client) {
	s.webPush = c
}

type pushSubscriptionView struct {
	ID           string     `json:"id"`
	EndpointHost string     `json:"endpoint_host"`
	DeviceLabel  string     `json:"device_label"`
	UserAgent    string     `json:"user_agent"`
	LastUsedAt   *time.Time `json:"last_used_at,omitempty"`
	LastError    string     `json:"last_error,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

func toPushSubscriptionView(sub store.PushSubscription) pushSubscriptionView {
	return pushSubscriptionView{
		ID:           sub.ID,
		EndpointHost: webpush.EndpointHost(sub.Endpoint),
		DeviceLabel:  sub.DeviceLabel,
		UserAgent:    sub.UserAgent,
		LastUsedAt:   sub.LastUsedAt,
		LastError:    sub.LastError,
		CreatedAt:    sub.CreatedAt,
		UpdatedAt:    sub.UpdatedAt,
	}
}

type dispatchNotificationInput struct {
	Kind         string
	Severity     string
	Title        string
	Body         string
	SessionID    string
	TaskID       string
	AgentID      string
	URL          string
	Metadata     map[string]any
	Urgency      string
	ForceInApp   bool
	ForceWebPush bool
}

type dispatchNotificationResult struct {
	Notification *store.Notification
	PushSent     int
	PushFailed   int
	PushExpired  int
}

func (s *Server) getUserNotificationSettings(ctx context.Context, userID string) (store.UserNotificationSettings, error) {
	if s.notifications == nil {
		return store.DefaultUserNotificationSettings(), nil
	}
	return s.notifications.GetUserNotificationSettings(ctx, userID)
}

func (s *Server) dispatchNotification(ctx context.Context, userID string, in dispatchNotificationInput) dispatchNotificationResult {
	var res dispatchNotificationResult
	if userID == "" || s.notifications == nil {
		return res
	}
	prefs, err := s.getUserNotificationSettings(ctx, userID)
	if err != nil {
		slog.Warn("load notification settings failed", "user_id", userID, "err", err)
		prefs = store.DefaultUserNotificationSettings()
	}

	if !in.ForceInApp && !in.ForceWebPush {
		switch in.Kind {
		case "session.completed":
			if !prefs.NotifyOnCompleted {
				return res
			}
		case "session.failed":
			if !prefs.NotifyOnFailed {
				return res
			}
		case "permission.requested":
			if !prefs.NotifyOnPermission {
				return res
			}
		}
	}

	metaBytes, _ := json.Marshal(in.Metadata)
	if len(metaBytes) == 0 || string(metaBytes) == "null" {
		metaBytes = json.RawMessage(`{}`)
	}

	safeURL := store.SanitizeNotificationURL(in.URL)
	safeTitle := store.SanitizeNotificationText(in.Title, 160)
	safeBody := store.SanitizeNotificationText(in.Body, 400)

	var created store.Notification
	if prefs.InAppEnabled || in.ForceInApp {
		n, err := s.notifications.CreateNotification(ctx, userID, store.Notification{
			Kind:      in.Kind,
			Severity:  in.Severity,
			Title:     safeTitle,
			Body:      safeBody,
			SessionID: in.SessionID,
			TaskID:    in.TaskID,
			AgentID:   in.AgentID,
			URL:       safeURL,
			Metadata:  metaBytes,
		})
		if err != nil {
			slog.Warn("persist notification failed", "user_id", userID, "kind", in.Kind, "err", err)
		} else {
			created = n
			res.Notification = &created
			if s.hub != nil {
				s.hub.Events().Publish(userID, "notification.created", n)
			}
		}
	}

	if (prefs.WebPushEnabled || in.ForceWebPush) && s.webPush != nil {
		pushPayload, _ := json.Marshal(map[string]any{
			"id":        created.ID,
			"kind":      in.Kind,
			"severity":  in.Severity,
			"title":     safeTitle,
			"body":      safeBody,
			"url":       safeURL,
			"session_id": in.SessionID,
			"tag":       buildNotificationTag(in),
			"require_interaction": in.Kind == "permission.requested",
		})
		sendFn := func() (sent, failed, expired int) {
			deliverCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			return s.deliverWebPush(deliverCtx, userID, pushPayload, in.Urgency)
		}
		if s.syncNotifications || in.ForceWebPush {
			res.PushSent, res.PushFailed, res.PushExpired = sendFn()
		} else {
			go sendFn()
		}
	}
	return res
}

func buildNotificationTag(in dispatchNotificationInput) string {
	if in.SessionID != "" {
		return "vp-" + in.Kind + "-" + in.SessionID
	}
	return "vp-" + in.Kind
}

func (s *Server) deliverWebPush(ctx context.Context, userID string, payload []byte, urgency string) (sent, failed, expired int) {
	if s.notifications == nil || s.webPush == nil {
		return 0, 0, 0
	}
	subs, err := s.notifications.ListPushSubscriptions(ctx, userID)
	if err != nil || len(subs) == 0 {
		return 0, 0, 0
	}

	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)

	for _, sub := range subs {
		wg.Add(1)
		sem <- struct{}{}
		go func(sub store.PushSubscription) {
			defer wg.Done()
			defer func() { <-sem }()

			err := s.webPush.Send(ctx, webpush.Subscription{
				Endpoint: sub.Endpoint,
				P256DH:   sub.P256DH,
				Auth:     sub.AuthSecret,
			}, payload, webpush.SendOptions{
				TTL:     86400,
				Urgency: urgency,
			})
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				sent++
				_ = s.notifications.UpdatePushSubscriptionDeliveryStatus(ctx, userID, sub.ID, "")
				return
			}
			if errors.Is(err, webpush.ErrSubscriptionExpired) {
				expired++
				_ = s.notifications.DeletePushSubscription(ctx, userID, sub.ID)
				return
			}
			failed++
			_ = s.notifications.UpdatePushSubscriptionDeliveryStatus(ctx, userID, sub.ID, err.Error())
		}(sub)
	}
	wg.Wait()
	return sent, failed, expired
}

func (s *Server) handleSessionNotification(ev hub.SessionNotificationEvent) {
	if ev.UserID == "" || ev.Session.ID == "" {
		return
	}
	// Only notify for user-initiated conversations; exclude scheduled tasks, autopilot runs, and kanban hooks.
	if ev.Session.IsAutomated() {
		return
	}
	sessLabel := strings.TrimSpace(ev.Session.Title)
	if sessLabel == "" {
		sessLabel = ev.Session.Provider
		if sessLabel == "" {
			sessLabel = "Agent Session"
		}
	}
	targetURL := "/#chat/s/" + url.PathEscape(ev.Session.ID)
	if kwID := strings.TrimSpace(ev.Session.KanbanWorkspaceID); kwID != "" {
		targetURL = "/#workspace/" + url.PathEscape(kwID) + "/s/" + url.PathEscape(ev.Session.ID)
	}

	var in dispatchNotificationInput
	in.Kind = ev.Kind
	in.SessionID = ev.Session.ID
	in.TaskID = ev.Session.TaskID
	in.AgentID = ev.Session.AgentID
	in.URL = targetURL
	in.Metadata = map[string]any{
		"provider":   ev.Session.Provider,
		"model":      ev.Session.Model,
		"tool_name":  ev.ToolName,
		"request_id": ev.RequestID,
	}

	switch ev.Kind {
	case "permission.requested":
		in.Severity = "warning"
		in.Urgency = "high"
		in.Title = fmt.Sprintf("権限承認待ち: %s", sessLabel)
		if ev.ToolName != "" && ev.Detail != "" {
			in.Body = fmt.Sprintf("[%s] %s", ev.ToolName, ev.Detail)
		} else if ev.Detail != "" {
			in.Body = ev.Detail
		} else if ev.ToolName != "" {
			in.Body = fmt.Sprintf("ツール %s の実行承認を待っています", ev.ToolName)
		} else {
			in.Body = "エージェントが操作の承認を求めています"
		}
	case "session.completed":
		in.Severity = "success"
		in.Urgency = "normal"
		in.Title = fmt.Sprintf("セッション完了: %s", sessLabel)
		if detail := strings.TrimSpace(ev.Detail); detail != "" && !hub.IsGenericSessionCompletionNote(detail) {
			in.Body = detail
		} else {
			in.Body = buildCompletedSessionFallbackBody(ev.Session, sessLabel)
		}
	case "session.failed":
		in.Severity = "error"
		in.Urgency = "high"
		in.Title = fmt.Sprintf("セッション失敗: %s", sessLabel)
		if ev.Detail != "" {
			in.Body = ev.Detail
		} else {
			in.Body = "エージェントの実行中にエラーが発生しました"
		}
	default:
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	s.dispatchNotification(ctx, ev.UserID, in)
}

func buildCompletedSessionFallbackBody(sess store.AgentSession, sessLabel string) string {
	prov := strings.TrimSpace(sess.Provider)
	model := strings.TrimSpace(sess.Model)
	provLabel := prov
	if provLabel != "" && model != "" {
		provLabel = prov + " / " + model
	} else if model != "" {
		provLabel = model
	}
	promptSummary := store.SanitizeNotificationText(sess.Prompt, 120)
	if promptSummary != "" && promptSummary != strings.TrimSpace(sessLabel) {
		if provLabel != "" {
			return fmt.Sprintf("「%s」の処理が完了しました（%s）", promptSummary, provLabel)
		}
		return fmt.Sprintf("「%s」の処理が完了しました", promptSummary)
	}
	if provLabel != "" {
		return fmt.Sprintf("%s の処理が完了しました", provLabel)
	}
	return "エージェントの処理が完了しました"
}

func (s *Server) handleListNotifications(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if s.notifications == nil {
		writeJSON(w, http.StatusOK, map[string]any{"notifications": []store.Notification{}, "unread_count": 0})
		return
	}
	limit := 50
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= store.MaxNotificationsPerUser {
			limit = n
		}
	}
	unreadOnly := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("unread_only")), "true")
	items, err := s.notifications.ListNotifications(r.Context(), p.User.ID, limit, unreadOnly)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	unreadCount, err := s.notifications.CountUnreadNotifications(r.Context(), p.User.ID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"notifications": items,
		"unread_count":  unreadCount,
	})
}

func (s *Server) handleMarkNotificationRead(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if s.notifications == nil {
		writeError(w, http.StatusNotFound, "resource not found")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	updated, err := s.notifications.MarkNotificationRead(r.Context(), p.User.ID, id)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	unreadCount, _ := s.notifications.CountUnreadNotifications(r.Context(), p.User.ID)
	if s.hub != nil {
		s.hub.Events().Publish(p.User.ID, "notification.updated", map[string]any{
			"notification": updated,
			"unread_count": unreadCount,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"notification": updated,
		"unread_count": unreadCount,
	})
}

func (s *Server) handleMarkAllNotificationsRead(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if s.notifications == nil {
		writeJSON(w, http.StatusOK, map[string]any{"updated": 0, "unread_count": 0})
		return
	}
	updated, err := s.notifications.MarkAllNotificationsRead(r.Context(), p.User.ID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if s.hub != nil {
		s.hub.Events().Publish(p.User.ID, "notification.read_all", map[string]any{
			"unread_count": 0,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"updated":      updated,
		"unread_count": 0,
	})
}

func (s *Server) markNotificationsReadByTargetAndSync(ctx context.Context, userID string, sessionIDs, taskIDs []string) ([]string, int, error) {
	if s.notifications == nil || userID == "" {
		return []string{}, 0, nil
	}
	markedIDs, err := s.notifications.MarkNotificationsReadByTarget(ctx, userID, sessionIDs, taskIDs)
	if err != nil {
		return nil, 0, err
	}
	if markedIDs == nil {
		markedIDs = []string{}
	}
	unreadCount, err := s.notifications.CountUnreadNotifications(ctx, userID)
	if err != nil {
		return markedIDs, 0, err
	}
	if len(markedIDs) > 0 && s.hub != nil {
		s.hub.Events().Publish(userID, "notification.read_batch", map[string]any{
			"ids":          markedIDs,
			"unread_count": unreadCount,
		})
	}
	return markedIDs, unreadCount, nil
}

func (s *Server) handleMarkNotificationsReadByTarget(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	var req struct {
		SessionID  string   `json:"session_id"`
		SessionIDs []string `json:"session_ids"`
		TaskID     string   `json:"task_id"`
		TaskIDs    []string `json:"task_ids"`
	}
	if !readJSONLimit(w, r, &req, 16*1024) {
		return
	}
	rawSessions := make([]string, 0, len(req.SessionIDs)+1)
	if req.SessionID != "" {
		rawSessions = append(rawSessions, req.SessionID)
	}
	rawSessions = append(rawSessions, req.SessionIDs...)
	rawTasks := make([]string, 0, len(req.TaskIDs)+1)
	if req.TaskID != "" {
		rawTasks = append(rawTasks, req.TaskID)
	}
	rawTasks = append(rawTasks, req.TaskIDs...)

	cleanSessions := store.SanitizeNotificationTargetIDs(rawSessions, 50)
	cleanTasks := store.SanitizeNotificationTargetIDs(rawTasks, 50)
	if len(cleanSessions) == 0 && len(cleanTasks) == 0 {
		writeError(w, http.StatusBadRequest, "session_ids or task_ids is required")
		return
	}
	if s.notifications == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"marked_ids":   []string{},
			"updated":      0,
			"unread_count": 0,
		})
		return
	}
	markedIDs, unreadCount, err := s.markNotificationsReadByTargetAndSync(r.Context(), p.User.ID, cleanSessions, cleanTasks)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"marked_ids":   markedIDs,
		"updated":      len(markedIDs),
		"unread_count": unreadCount,
	})
}

func (s *Server) handleDeleteNotification(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if s.notifications == nil {
		writeError(w, http.StatusNotFound, "resource not found")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if err := s.notifications.DeleteNotification(r.Context(), p.User.ID, id); err != nil {
		handleStoreErr(w, err)
		return
	}
	unreadCount, _ := s.notifications.CountUnreadNotifications(r.Context(), p.User.ID)
	if s.hub != nil {
		s.hub.Events().Publish(p.User.ID, "notification.deleted", map[string]any{
			"id":           id,
			"unread_count": unreadCount,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted":      id,
		"unread_count": unreadCount,
	})
}

func (s *Server) handleClearNotifications(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if s.notifications == nil {
		writeJSON(w, http.StatusOK, map[string]any{"deleted": 0, "unread_count": 0})
		return
	}
	readOnly := !strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("scope")), "all")
	removed, err := s.notifications.ClearNotifications(r.Context(), p.User.ID, readOnly)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	unreadCount, _ := s.notifications.CountUnreadNotifications(r.Context(), p.User.ID)
	if s.hub != nil {
		s.hub.Events().Publish(p.User.ID, "notification.sync", map[string]any{
			"unread_count": unreadCount,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted":      removed,
		"unread_count": unreadCount,
	})
}

func (s *Server) handleGetNotificationSettings(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	prefs, err := s.getUserNotificationSettings(r.Context(), p.User.ID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	subsView := make([]pushSubscriptionView, 0)
	if s.notifications != nil {
		subs, err := s.notifications.ListPushSubscriptions(r.Context(), p.User.ID)
		if err != nil {
			handleStoreErr(w, err)
			return
		}
		for _, sub := range subs {
			subsView = append(subsView, toPushSubscriptionView(sub))
		}
	}
	vapidPub := ""
	if s.webPush != nil {
		vapidPub = s.webPush.PublicKey()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"settings":           prefs,
		"vapid_public_key":   vapidPub,
		"web_push_ready":     vapidPub != "",
		"push_subscriptions": subsView,
	})
}

func (s *Server) handleUpdateNotificationSettings(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	var req store.UserNotificationSettings
	if !readJSON(w, r, &req) {
		return
	}
	if s.notifications != nil {
		if err := s.notifications.PutUserNotificationSettings(r.Context(), p.User.ID, req); err != nil {
			handleStoreErr(w, err)
			return
		}
	}
	s.recordAudit(r.Context(), p.User.ID, "user", "notifications.settings.update", "user_settings", p.User.ID, s.clientIP(r), map[string]any{
		"in_app_enabled":       req.InAppEnabled,
		"web_push_enabled":     req.WebPushEnabled,
		"notify_on_completed":  req.NotifyOnCompleted,
		"notify_on_failed":     req.NotifyOnFailed,
		"notify_on_permission": req.NotifyOnPermission,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"settings": req,
	})
}

func (s *Server) handleSubscribeWebPush(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if s.notifications == nil || s.webPush == nil {
		writeError(w, http.StatusServiceUnavailable, "web push is not available")
		return
	}
	var req struct {
		Endpoint    string `json:"endpoint"`
		DeviceLabel string `json:"device_label"`
		Keys        struct {
			P256DH string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
	}
	if !readJSONLimit(w, r, &req, 32*1024) {
		return
	}
	if err := webpush.ValidateEndpointURL(req.Endpoint, false); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := webpush.ValidateSubscriptionKeys(req.Keys.P256DH, req.Keys.Auth); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	saved, err := s.notifications.UpsertPushSubscription(r.Context(), p.User.ID, store.PushSubscription{
		Endpoint:    strings.TrimSpace(req.Endpoint),
		P256DH:      strings.TrimSpace(req.Keys.P256DH),
		AuthSecret:  strings.TrimSpace(req.Keys.Auth),
		UserAgent:   r.UserAgent(),
		DeviceLabel: strings.TrimSpace(req.DeviceLabel),
	})
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	s.recordAudit(r.Context(), p.User.ID, "user", "notifications.push.subscribe", "push_subscription", saved.ID, s.clientIP(r), map[string]any{
		"endpoint_host": webpush.EndpointHost(saved.Endpoint),
		"device_label":  saved.DeviceLabel,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"subscription": toPushSubscriptionView(saved),
	})
}

func (s *Server) handleUnsubscribeWebPush(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if s.notifications == nil {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	var req struct {
		Endpoint string `json:"endpoint"`
	}
	if !readJSONLimit(w, r, &req, 16*1024) {
		return
	}
	if strings.TrimSpace(req.Endpoint) == "" {
		writeError(w, http.StatusBadRequest, "endpoint is required")
		return
	}
	if err := s.notifications.DeletePushSubscriptionByEndpoint(r.Context(), p.User.ID, strings.TrimSpace(req.Endpoint)); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.recordAudit(r.Context(), p.User.ID, "user", "notifications.push.unsubscribe", "push_subscription", webpush.EndpointHost(req.Endpoint), s.clientIP(r), nil)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleDeletePushSubscription(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if s.notifications == nil {
		writeError(w, http.StatusNotFound, "resource not found")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if err := s.notifications.DeletePushSubscription(r.Context(), p.User.ID, id); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.recordAudit(r.Context(), p.User.ID, "user", "notifications.push.delete", "push_subscription", id, s.clientIP(r), nil)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handleTestNotification(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	res := s.dispatchNotification(r.Context(), p.User.ID, dispatchNotificationInput{
		Kind:         "notification.test",
		Severity:     "info",
		Title:        "テスト通知 — Vibe Planet",
		Body:         "通知機能と Web Push の配信テストです。",
		URL:          "/#settings/notifications",
		Urgency:      "normal",
		ForceInApp:   true,
		ForceWebPush: true,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"notification": res.Notification,
		"push_sent":    res.PushSent,
		"push_failed":  res.PushFailed,
		"push_expired": res.PushExpired,
	})
}
