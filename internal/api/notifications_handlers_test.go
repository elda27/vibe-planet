package api

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/config"
	vpcrypto "github.com/elda27/vibe-planet/internal/crypto"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/store"
	"github.com/elda27/vibe-planet/internal/webpush"
)

type fakeNotificationStore struct {
	mu       sync.Mutex
	notifs   map[string][]store.Notification
	subs     map[string][]store.PushSubscription
	settings map[string]store.UserNotificationSettings
	seq      int
}

func newFakeNotificationStore() *fakeNotificationStore {
	return &fakeNotificationStore{
		notifs:   map[string][]store.Notification{},
		subs:     map[string][]store.PushSubscription{},
		settings: map[string]store.UserNotificationSettings{},
	}
}

func (f *fakeNotificationStore) CreateNotification(ctx context.Context, userID string, n store.Notification) (store.Notification, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seq++
	if n.ID == "" {
		n.ID = "notif-" + time.Now().Format("150405") + "-" + string(rune('a'+f.seq%26))
	}
	n.OwnerUserID = userID
	n.Title = store.SanitizeNotificationText(n.Title, 160)
	n.Body = store.SanitizeNotificationText(n.Body, 400)
	n.URL = store.SanitizeNotificationURL(n.URL)
	n.CreatedAt = time.Now().UTC()
	f.notifs[userID] = append([]store.Notification{n}, f.notifs[userID]...)
	return n, nil
}

func (f *fakeNotificationStore) ListNotifications(ctx context.Context, userID string, limit int, unreadOnly bool) ([]store.Notification, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]store.Notification, 0)
	for _, n := range f.notifs[userID] {
		if unreadOnly && n.ReadAt != nil {
			continue
		}
		out = append(out, n)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (f *fakeNotificationStore) CountUnreadNotifications(ctx context.Context, userID string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := 0
	for _, n := range f.notifs[userID] {
		if n.ReadAt == nil {
			c++
		}
	}
	return c, nil
}

func (f *fakeNotificationStore) MarkNotificationRead(ctx context.Context, userID, id string) (store.Notification, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	list := f.notifs[userID]
	for i := range list {
		if list[i].ID == id {
			now := time.Now().UTC()
			if list[i].ReadAt == nil {
				list[i].ReadAt = &now
			}
			f.notifs[userID] = list
			return list[i], nil
		}
	}
	return store.Notification{}, store.ErrNotFound
}

func (f *fakeNotificationStore) MarkAllNotificationsRead(ctx context.Context, userID string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now().UTC()
	var n int64
	list := f.notifs[userID]
	for i := range list {
		if list[i].ReadAt == nil {
			list[i].ReadAt = &now
			n++
		}
	}
	f.notifs[userID] = list
	return n, nil
}

func (f *fakeNotificationStore) MarkNotificationsReadByTarget(ctx context.Context, userID string, sessionIDs, taskIDs []string) ([]string, error) {
	cleanSessions := store.SanitizeNotificationTargetIDs(sessionIDs, 50)
	cleanTasks := store.SanitizeNotificationTargetIDs(taskIDs, 50)
	if len(cleanSessions) == 0 && len(cleanTasks) == 0 {
		return nil, nil
	}
	sessSet := make(map[string]struct{}, len(cleanSessions))
	for _, id := range cleanSessions {
		sessSet[id] = struct{}{}
	}
	taskSet := make(map[string]struct{}, len(cleanTasks))
	for _, id := range cleanTasks {
		taskSet[id] = struct{}{}
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now().UTC()
	marked := make([]string, 0)
	list := f.notifs[userID]
	for i := range list {
		if list[i].ReadAt != nil {
			continue
		}
		_, matchSess := sessSet[list[i].SessionID]
		_, matchTask := taskSet[list[i].TaskID]
		if (list[i].SessionID != "" && matchSess) || (list[i].TaskID != "" && matchTask) {
			list[i].ReadAt = &now
			marked = append(marked, list[i].ID)
		}
	}
	f.notifs[userID] = list
	return marked, nil
}

func (f *fakeNotificationStore) MarkSessionPermissionNotificationsRead(ctx context.Context, userID, sessionID string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now().UTC()
	var n int64
	list := f.notifs[userID]
	for i := range list {
		if list[i].SessionID == sessionID && list[i].Kind == "permission.requested" && list[i].ReadAt == nil {
			list[i].ReadAt = &now
			n++
		}
	}
	f.notifs[userID] = list
	return n, nil
}

func (f *fakeNotificationStore) DeleteNotification(ctx context.Context, userID, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	list := f.notifs[userID]
	for i := range list {
		if list[i].ID == id {
			f.notifs[userID] = append(list[:i], list[i+1:]...)
			return nil
		}
	}
	return store.ErrNotFound
}

func (f *fakeNotificationStore) ClearNotifications(ctx context.Context, userID string, readOnly bool) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	list := f.notifs[userID]
	kept := make([]store.Notification, 0)
	var removed int64
	for _, item := range list {
		if readOnly && item.ReadAt == nil {
			kept = append(kept, item)
		} else {
			removed++
		}
	}
	f.notifs[userID] = kept
	return removed, nil
}

func (f *fakeNotificationStore) UpsertPushSubscription(ctx context.Context, userID string, sub store.PushSubscription) (store.PushSubscription, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now().UTC()
	list := f.subs[userID]
	for i := range list {
		if list[i].Endpoint == sub.Endpoint {
			list[i].P256DH = sub.P256DH
			list[i].AuthSecret = sub.AuthSecret
			list[i].UserAgent = sub.UserAgent
			if sub.DeviceLabel != "" {
				list[i].DeviceLabel = sub.DeviceLabel
			}
			list[i].LastError = ""
			list[i].UpdatedAt = now
			f.subs[userID] = list
			return list[i], nil
		}
	}
	f.seq++
	if sub.ID == "" {
		sub.ID = "sub-" + string(rune('a'+f.seq%26))
	}
	sub.OwnerUserID = userID
	sub.CreatedAt = now
	sub.UpdatedAt = now
	f.subs[userID] = append([]store.PushSubscription{sub}, list...)
	return sub, nil
}

func (f *fakeNotificationStore) ListPushSubscriptions(ctx context.Context, userID string) ([]store.PushSubscription, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]store.PushSubscription, len(f.subs[userID]))
	copy(out, f.subs[userID])
	return out, nil
}

func (f *fakeNotificationStore) DeletePushSubscription(ctx context.Context, userID, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	list := f.subs[userID]
	for i := range list {
		if list[i].ID == id {
			f.subs[userID] = append(list[:i], list[i+1:]...)
			return nil
		}
	}
	return store.ErrNotFound
}

func (f *fakeNotificationStore) DeletePushSubscriptionByEndpoint(ctx context.Context, userID, endpoint string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	list := f.subs[userID]
	kept := make([]store.PushSubscription, 0, len(list))
	for _, s := range list {
		if s.Endpoint != endpoint {
			kept = append(kept, s)
		}
	}
	f.subs[userID] = kept
	return nil
}

func (f *fakeNotificationStore) UpdatePushSubscriptionDeliveryStatus(ctx context.Context, userID, id, lastError string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	list := f.subs[userID]
	for i := range list {
		if list[i].ID == id {
			if lastError == "" {
				now := time.Now().UTC()
				list[i].LastUsedAt = &now
				list[i].LastError = ""
			} else {
				list[i].LastError = lastError
			}
			f.subs[userID] = list
			return nil
		}
	}
	return nil
}

func (f *fakeNotificationStore) GetUserNotificationSettings(ctx context.Context, userID string) (store.UserNotificationSettings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, ok := f.settings[userID]; ok {
		return s, nil
	}
	return store.DefaultUserNotificationSettings(), nil
}

func (f *fakeNotificationStore) PutUserNotificationSettings(ctx context.Context, userID string, settings store.UserNotificationSettings) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.settings[userID] = settings
	return nil
}

func newNotificationTestServer(t *testing.T, allowLoopbackPush bool) (*Server, *fakeNotificationStore, *hub.Hub) {
	t.Helper()
	cfg := config.ServerConfig{
		BaseURL:     "https://vibe-planet.example",
		TrustDomain: "vibe-planet.example",
	}
	ca, err := vpcrypto.GenerateCA(cfg.TrustDomain)
	if err != nil {
		t.Fatalf("GenerateCA: %v", err)
	}
	authSvc, err := auth.NewService(context.Background(), cfg, nil)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	h := hub.NewHub(nil)
	srv := NewServer(cfg, nil, authSvc, ca, h)
	ns := newFakeNotificationStore()
	srv.notifications = ns
	kp, err := webpush.GenerateVAPIDKeys("mailto:test@vibe-planet.example")
	if err != nil {
		t.Fatalf("GenerateVAPIDKeys: %v", err)
	}
	if allowLoopbackPush {
		srv.SetWebPushClient(webpush.NewClientWithLoopbackForTest(kp))
	} else {
		srv.SetWebPushClient(webpush.NewClient(kp))
	}
	srv.syncNotifications = true
	return srv, ns, h
}

func makeValidPushKeys(t *testing.T) (string, string) {
	t.Helper()
	priv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("ecdh: %v", err)
	}
	authRaw := make([]byte, 16)
	_, _ = io.ReadFull(rand.Reader, authRaw)
	return base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes()), base64.RawURLEncoding.EncodeToString(authRaw)
}

// @owasp OWASP-A01-02, ASVS-V08-01
func TestNotificationHandlersTenantIsolationAndReadLifecycle(t *testing.T) {
	srv, ns, h := newNotificationTestServer(t, false)
	authed := srv.authedMux()

	alice := auth.Principal{User: store.User{ID: "u-alice", Username: "alice", Role: "member"}, AuthMethod: "session"}
	bob := auth.Principal{User: store.User{ID: "u-bob", Username: "bob", Role: "member"}, AuthMethod: "session"}

	// Subscribe to real-time WS events for alice and bob
	aliceCh, unsubAlice := h.Events().Subscribe("u-alice")
	defer unsubAlice()
	bobCh, unsubBob := h.Events().Subscribe("u-bob")
	defer unsubBob()

	// Dispatch a session completed notification for alice
	srv.handleSessionNotification(hub.SessionNotificationEvent{
		UserID: "u-alice",
		Session: store.AgentSession{
			ID:       "sess-1",
			Title:    "Fix login bug",
			Provider: "claude",
		},
		Kind:   "session.completed",
		Detail: "All unit tests passed",
	})

	// Alice receives notification.created over WS; Bob receives nothing
	select {
	case ev := <-aliceCh:
		if ev.Type != "notification.created" {
			t.Fatalf("expected notification.created, got %q", ev.Type)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for alice notification.created event")
	}
	select {
	case ev := <-bobCh:
		t.Fatalf("tenant leak! bob received alice's event: %+v", ev)
	default:
	}

	// Alice sees 1 unread notification
	req := httptest.NewRequest(http.MethodGet, "/api/v1/notifications", nil)
	req = req.WithContext(auth.WithPrincipal(req.Context(), alice))
	rec := httptest.NewRecorder()
	authed.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Notifications []store.Notification `json:"notifications"`
		UnreadCount   int                  `json:"unread_count"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&listResp); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if listResp.UnreadCount != 1 || len(listResp.Notifications) != 1 {
		t.Fatalf("expected 1 unread notification, got %+v", listResp)
	}
	notifID := listResp.Notifications[0].ID

	// Bob CANNOT mark read or delete Alice's notification (404)
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v1/notifications/" + notifID + "/read"},
		{http.MethodDelete, "/api/v1/notifications/" + notifID},
	} {
		r := httptest.NewRequest(tc.method, tc.path, nil)
		r = r.WithContext(auth.WithPrincipal(r.Context(), bob))
		w := httptest.NewRecorder()
		authed.ServeHTTP(w, r)
		if w.Code != http.StatusNotFound {
			t.Fatalf("cross-tenant %s %s: expected 404, got %d", tc.method, tc.path, w.Code)
		}
	}

	// Alice marks notification read -> unread_count becomes 0
	readReq := httptest.NewRequest(http.MethodPost, "/api/v1/notifications/"+notifID+"/read", nil)
	readReq = readReq.WithContext(auth.WithPrincipal(readReq.Context(), alice))
	readRec := httptest.NewRecorder()
	authed.ServeHTTP(readRec, readReq)
	if readRec.Code != http.StatusOK {
		t.Fatalf("mark read failed: %d %s", readRec.Code, readRec.Body.String())
	}
	if cnt, _ := ns.CountUnreadNotifications(context.Background(), "u-alice"); cnt != 0 {
		t.Fatalf("expected unread count 0 after read, got %d", cnt)
	}
}

// @owasp OWASP-A01-16, ASVS-V04-06
func TestPushSubscriptionValidationSSRFAndKeyRedaction(t *testing.T) {
	srv, _, _ := newNotificationTestServer(t, false)
	authed := srv.authedMux()
	alice := auth.Principal{User: store.User{ID: "u-alice", Username: "alice", Role: "member"}, AuthMethod: "session"}
	p256dh, authSecret := makeValidPushKeys(t)

	// SSRF endpoint rejected with 400
	ssrfBody, _ := json.Marshal(map[string]any{
		"endpoint": "https://169.254.169.254/latest/meta-data/",
		"keys":     map[string]string{"p256dh": p256dh, "auth": authSecret},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/notifications/push/subscribe", bytes.NewReader(ssrfBody))
	req = req.WithContext(auth.WithPrincipal(req.Context(), alice))
	rec := httptest.NewRecorder()
	authed.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for SSRF push endpoint, got %d: %s", rec.Code, rec.Body.String())
	}

	// Valid public HTTPS endpoint accepted
	validBody, _ := json.Marshal(map[string]any{
		"endpoint":     "https://fcm.googleapis.com/fcm/send/token-xyz",
		"device_label": "MacBook Chrome",
		"keys":         map[string]string{"p256dh": p256dh, "auth": authSecret},
	})
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/notifications/push/subscribe", bytes.NewReader(validBody))
	req2 = req2.WithContext(auth.WithPrincipal(req2.Context(), alice))
	rec2 := httptest.NewRecorder()
	authed.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid push subscription, got %d: %s", rec2.Code, rec2.Body.String())
	}

	// Settings GET must return vapid_public_key and redacted subscriptions (NEVER p256dh or auth_secret)
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/notifications/settings", nil)
	getReq = getReq.WithContext(auth.WithPrincipal(getReq.Context(), alice))
	getRec := httptest.NewRecorder()
	authed.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET settings failed: %d %s", getRec.Code, getRec.Body.String())
	}
	rawBody := getRec.Body.String()
	if bytes.Contains([]byte(rawBody), []byte(p256dh)) || bytes.Contains([]byte(rawBody), []byte(authSecret)) {
		t.Fatalf("push subscription cryptographic keys leaked in settings response: %s", rawBody)
	}
}

func TestNotificationPreferencesAndTestPushDeliveryWithAutoPrune(t *testing.T) {
	srv, ns, _ := newNotificationTestServer(t, true)
	authed := srv.authedMux()
	alice := auth.Principal{User: store.User{ID: "u-alice", Username: "alice", Role: "member"}, AuthMethod: "session"}

	var delivered int
	var mu sync.Mutex
	pushSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			mu.Lock()
			delivered++
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
		case "/expired":
			w.WriteHeader(http.StatusGone)
		}
	}))
	defer pushSrv.Close()

	p256dh, authSecret := makeValidPushKeys(t)
	_, _ = ns.UpsertPushSubscription(context.Background(), "u-alice", store.PushSubscription{
		Endpoint:    pushSrv.URL + "/ok",
		P256DH:      p256dh,
		AuthSecret:  authSecret,
		DeviceLabel: "Active Browser",
	})
	_, _ = ns.UpsertPushSubscription(context.Background(), "u-alice", store.PushSubscription{
		Endpoint:    pushSrv.URL + "/expired",
		P256DH:      p256dh,
		AuthSecret:  authSecret,
		DeviceLabel: "Old Browser",
	})

	// Disable NotifyOnCompleted via PUT /api/v1/notifications/settings
	prefsBody, _ := json.Marshal(store.UserNotificationSettings{
		InAppEnabled:       true,
		ToastEnabled:       true,
		BrowserPushEnabled: true,
		WebPushEnabled:     true,
		NotifyOnCompleted:  false,
		NotifyOnFailed:     true,
		NotifyOnPermission: true,
	})
	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/notifications/settings", bytes.NewReader(prefsBody))
	putReq = putReq.WithContext(auth.WithPrincipal(putReq.Context(), alice))
	putRec := httptest.NewRecorder()
	authed.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT settings failed: %d %s", putRec.Code, putRec.Body.String())
	}

	// Completed event should be suppressed by preference
	srv.handleSessionNotification(hub.SessionNotificationEvent{
		UserID:  "u-alice",
		Session: store.AgentSession{ID: "sess-suppressed", Title: "Suppressed"},
		Kind:    "session.completed",
	})
	if cnt, _ := ns.CountUnreadNotifications(context.Background(), "u-alice"); cnt != 0 {
		t.Fatalf("expected completed notification to be suppressed, got unread=%d", cnt)
	}

	// Permission request should fire and deliver Web Push + auto-prune 410 Gone subscription
	srv.handleSessionNotification(hub.SessionNotificationEvent{
		UserID:   "u-alice",
		Session:  store.AgentSession{ID: "sess-perm", Title: "Deploy"},
		Kind:     "permission.requested",
		ToolName: "bash",
		Detail:   "kubectl apply -f prod.yaml",
	})
	if cnt, _ := ns.CountUnreadNotifications(context.Background(), "u-alice"); cnt != 1 {
		t.Fatalf("expected 1 permission notification, got %d", cnt)
	}
	mu.Lock()
	gotDelivered := delivered
	mu.Unlock()
	if gotDelivered != 1 {
		t.Fatalf("expected 1 push delivery to /ok, got %d", gotDelivered)
	}
	remainingSubs, _ := ns.ListPushSubscriptions(context.Background(), "u-alice")
	if len(remainingSubs) != 1 || remainingSubs[0].Endpoint != pushSrv.URL+"/ok" {
		t.Fatalf("expected 410 Gone subscription to be pruned automatically, remaining: %+v", remainingSubs)
	}

	// Explicit test notification endpoint delivers and returns summary
	testReq := httptest.NewRequest(http.MethodPost, "/api/v1/notifications/test", nil)
	testReq = testReq.WithContext(auth.WithPrincipal(testReq.Context(), alice))
	testRec := httptest.NewRecorder()
	authed.ServeHTTP(testRec, testReq)
	if testRec.Code != http.StatusOK {
		t.Fatalf("POST /notifications/test failed: %d %s", testRec.Code, testRec.Body.String())
	}
	var testResp struct {
		PushSent   int `json:"push_sent"`
		PushFailed int `json:"push_failed"`
	}
	_ = json.NewDecoder(testRec.Body).Decode(&testResp)
	if testResp.PushSent != 1 || testResp.PushFailed != 0 {
		t.Fatalf("expected push_sent=1 push_failed=0, got %+v", testResp)
	}

	// Workspace autopilot session notification routes back to #workspace/<wsId>/s/<sessionId>
	srv.handleSessionNotification(hub.SessionNotificationEvent{
		UserID: "u-alice",
		Session: store.AgentSession{
			ID:                "sess-ws-1",
			Title:             "[Workspace] infra-automation",
			KanbanWorkspaceID: "kw-infra",
			SessionRole:       "workspace_chat",
		},
		Kind:   "session.failed",
		Detail: "chdir failed",
	})
	notifs, _ := ns.ListNotifications(context.Background(), "u-alice", 10, false)
	foundWSNotif := false
	for _, n := range notifs {
		if n.SessionID == "sess-ws-1" {
			foundWSNotif = true
			if n.URL != "/#workspace/kw-infra/s/sess-ws-1" {
				t.Fatalf("expected workspace notification URL /#workspace/kw-infra/s/sess-ws-1, got %q", n.URL)
			}
		}
	}
	if !foundWSNotif {
		t.Fatalf("expected workspace notification to be created")
	}
}

// @owasp OWASP-A01-02, ASVS-V08-01
func TestMarkNotificationsReadByTargetAndTenantIsolation(t *testing.T) {
	srv, ns, h := newNotificationTestServer(t, false)
	authed := srv.authedMux()

	alice := auth.Principal{User: store.User{ID: "u-alice", Username: "alice", Role: "member"}, AuthMethod: "session"}
	bob := auth.Principal{User: store.User{ID: "u-bob", Username: "bob", Role: "member"}, AuthMethod: "session"}

	// Seed unread notifications for Alice across two sessions/tasks + a test notification
	n1, _ := ns.CreateNotification(context.Background(), "u-alice", store.Notification{
		ID:        "n-alice-s1-done",
		Kind:      "session.completed",
		Severity:  "success",
		Title:     "Done S1",
		SessionID: "sess-1",
		TaskID:    "task-1",
		URL:       "/#chat/s/sess-1",
	})
	n2, _ := ns.CreateNotification(context.Background(), "u-alice", store.Notification{
		ID:        "n-alice-s1-perm",
		Kind:      "permission.requested",
		Severity:  "warning",
		Title:     "Perm S1",
		SessionID: "sess-1",
		TaskID:    "task-1",
		URL:       "/#chat/s/sess-1",
	})
	n3, _ := ns.CreateNotification(context.Background(), "u-alice", store.Notification{
		ID:        "n-alice-s2-fail",
		Kind:      "session.failed",
		Severity:  "error",
		Title:     "Fail S2",
		SessionID: "sess-2",
		TaskID:    "task-2",
		URL:       "/#chat/s/sess-2",
	})
	_, _ = ns.CreateNotification(context.Background(), "u-alice", store.Notification{
		ID:       "n-alice-test",
		Kind:     "notification.test",
		Severity: "info",
		Title:    "Test",
		URL:      "/#settings/notifications",
	})
	// Bob also has an unread notification referencing the same session/task IDs
	_, _ = ns.CreateNotification(context.Background(), "u-bob", store.Notification{
		ID:        "n-bob-s1-done",
		Kind:      "session.completed",
		Severity:  "success",
		Title:     "Bob Done S1",
		SessionID: "sess-1",
		TaskID:    "task-1",
		URL:       "/#chat/s/sess-1",
	})

	aliceCh, unsubAlice := h.Events().Subscribe("u-alice")
	defer unsubAlice()
	bobCh, unsubBob := h.Events().Subscribe("u-bob")
	defer unsubBob()

	// Empty target payload is rejected with 400
	badReq := httptest.NewRequest(http.MethodPost, "/api/v1/notifications/read-by-target", bytes.NewReader([]byte(`{}`)))
	badReq = badReq.WithContext(auth.WithPrincipal(badReq.Context(), alice))
	badRec := httptest.NewRecorder()
	authed.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty target payload, got %d: %s", badRec.Code, badRec.Body.String())
	}

	// Alice views sess-1 via Chat History -> marks both sess-1 notifications read
	req1 := httptest.NewRequest(http.MethodPost, "/api/v1/notifications/read-by-target", bytes.NewReader([]byte(`{"session_ids":["sess-1"]}`)))
	req1 = req1.WithContext(auth.WithPrincipal(req1.Context(), alice))
	rec1 := httptest.NewRecorder()
	authed.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec1.Code, rec1.Body.String())
	}
	var resp1 struct {
		MarkedIDs   []string `json:"marked_ids"`
		Updated     int      `json:"updated"`
		UnreadCount int      `json:"unread_count"`
	}
	if err := json.NewDecoder(rec1.Body).Decode(&resp1); err != nil {
		t.Fatalf("decode resp1: %v", err)
	}
	if resp1.Updated != 2 || len(resp1.MarkedIDs) != 2 || resp1.UnreadCount != 2 {
		t.Fatalf("expected updated=2 unread_count=2, got %+v", resp1)
	}
	markedSet := map[string]bool{}
	for _, id := range resp1.MarkedIDs {
		markedSet[id] = true
	}
	if !markedSet[n1.ID] || !markedSet[n2.ID] {
		t.Fatalf("expected %q and %q to be marked read, got %+v", n1.ID, n2.ID, resp1.MarkedIDs)
	}

	// Alice receives notification.read_batch over WS; Bob receives nothing and Bob's notification stays unread
	select {
	case ev := <-aliceCh:
		if ev.Type != "notification.read_batch" {
			t.Fatalf("expected notification.read_batch, got %q", ev.Type)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for alice notification.read_batch event")
	}
	select {
	case ev := <-bobCh:
		t.Fatalf("tenant leak! bob received alice's read_batch event: %+v", ev)
	default:
	}
	if bobCnt, _ := ns.CountUnreadNotifications(context.Background(), "u-bob"); bobCnt != 1 {
		t.Fatalf("tenant isolation violation: bob unread count changed to %d", bobCnt)
	}

	// Bob calling read-by-target for sess-2 / task-2 cannot affect Alice's unread notification
	bobReq := httptest.NewRequest(http.MethodPost, "/api/v1/notifications/read-by-target", bytes.NewReader([]byte(`{"session_ids":["sess-2"],"task_id":"task-2"}`)))
	bobReq = bobReq.WithContext(auth.WithPrincipal(bobReq.Context(), bob))
	bobRec := httptest.NewRecorder()
	authed.ServeHTTP(bobRec, bobReq)
	if bobRec.Code != http.StatusOK {
		t.Fatalf("bob read-by-target expected 200 (0 updated), got %d: %s", bobRec.Code, bobRec.Body.String())
	}
	if aliceCnt, _ := ns.CountUnreadNotifications(context.Background(), "u-alice"); aliceCnt != 2 {
		t.Fatalf("tenant isolation violation: bob affected alice unread count=%d", aliceCnt)
	}

	// Repeating read-by-target for sess-1 is idempotent (updated=0, no extra WS event)
	reqRepeat := httptest.NewRequest(http.MethodPost, "/api/v1/notifications/read-by-target", bytes.NewReader([]byte(`{"session_id":"sess-1"}`)))
	reqRepeat = reqRepeat.WithContext(auth.WithPrincipal(reqRepeat.Context(), alice))
	recRepeat := httptest.NewRecorder()
	authed.ServeHTTP(recRepeat, reqRepeat)
	if recRepeat.Code != http.StatusOK {
		t.Fatalf("repeat expected 200, got %d", recRepeat.Code)
	}
	var respRepeat struct {
		Updated     int `json:"updated"`
		UnreadCount int `json:"unread_count"`
	}
	_ = json.NewDecoder(recRepeat.Body).Decode(&respRepeat)
	if respRepeat.Updated != 0 || respRepeat.UnreadCount != 2 {
		t.Fatalf("expected updated=0 unread_count=2 on repeat, got %+v", respRepeat)
	}
	select {
	case ev := <-aliceCh:
		t.Fatalf("unexpected WS event on no-op read-by-target: %+v", ev)
	default:
	}

	// Alice opens task-2 in Kanban -> marks n3 read, leaving only notification.test unread (unread_count=1)
	reqTask := httptest.NewRequest(http.MethodPost, "/api/v1/notifications/read-by-target", bytes.NewReader([]byte(`{"task_id":"task-2"}`)))
	reqTask = reqTask.WithContext(auth.WithPrincipal(reqTask.Context(), alice))
	recTask := httptest.NewRecorder()
	authed.ServeHTTP(recTask, reqTask)
	if recTask.Code != http.StatusOK {
		t.Fatalf("task read-by-target expected 200, got %d: %s", recTask.Code, recTask.Body.String())
	}
	var respTask struct {
		MarkedIDs   []string `json:"marked_ids"`
		Updated     int      `json:"updated"`
		UnreadCount int      `json:"unread_count"`
	}
	_ = json.NewDecoder(recTask.Body).Decode(&respTask)
	if respTask.Updated != 1 || len(respTask.MarkedIDs) != 1 || respTask.MarkedIDs[0] != n3.ID || respTask.UnreadCount != 1 {
		t.Fatalf("expected updated=1 marked=%q unread_count=1, got %+v", n3.ID, respTask)
	}
	select {
	case ev := <-aliceCh:
		if ev.Type != "notification.read_batch" {
			t.Fatalf("expected notification.read_batch for task-2, got %q", ev.Type)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for alice task-2 notification.read_batch event")
	}
}

func TestHandleSessionNotificationCompletedDetailQuality(t *testing.T) {
	srv, ns, _ := newNotificationTestServer(t, false)

	// 1. Generic "agy session completed cleanly." should NOT be surfaced verbatim as notification body
	srv.handleSessionNotification(hub.SessionNotificationEvent{
		UserID: "u-alice",
		Session: store.AgentSession{
			ID:       "sess-agy-generic",
			Title:    "通知仕様の確認",
			Provider: "agy",
			Model:    "gemini-4-neon",
			Prompt:   "通知の詳細表示を確認して改善案をまとめてください",
		},
		Kind:   "session.completed",
		Detail: "agy session completed cleanly.",
	})

	// 2. Rich final assistant summary should be preserved verbatim with provider/model metadata
	richDetail := "通知本文に最新ターンの最終回答サマリーを反映し、Go ユニットテストと Playwright E2E をすべてパスさせました。"
	srv.handleSessionNotification(hub.SessionNotificationEvent{
		UserID: "u-alice",
		Session: store.AgentSession{
			ID:       "sess-agy-rich",
			Title:    "通知詳細の改善",
			Provider: "agy",
			Model:    "gemini-4-neon",
		},
		Kind:   "session.completed",
		Detail: richDetail,
	})

	notifs, err := ns.ListNotifications(context.Background(), "u-alice", 10, false)
	if err != nil {
		t.Fatalf("ListNotifications: %v", err)
	}
	var genericNotif, richNotif *store.Notification
	for i := range notifs {
		switch notifs[i].SessionID {
		case "sess-agy-generic":
			genericNotif = &notifs[i]
		case "sess-agy-rich":
			richNotif = &notifs[i]
		}
	}
	if genericNotif == nil || richNotif == nil {
		t.Fatalf("expected both notifications to be created, got %+v", notifs)
	}
	if strings.Contains(strings.ToLower(genericNotif.Body), "completed cleanly") {
		t.Fatalf("generic completion boilerplate leaked into notification body: %q", genericNotif.Body)
	}
	if !strings.Contains(genericNotif.Body, "通知の詳細表示を確認して改善案をまとめてください") {
		t.Fatalf("expected fallback notification body to include prompt context, got %q", genericNotif.Body)
	}
	if richNotif.Body != richDetail {
		t.Fatalf("expected rich summary body %q, got %q", richDetail, richNotif.Body)
	}

	var meta map[string]any
	if err := json.Unmarshal(richNotif.Metadata, &meta); err != nil {
		t.Fatalf("unmarshal metadata: %v", err)
	}
	if meta["provider"] != "agy" || meta["model"] != "gemini-4-neon" {
		t.Fatalf("expected provider/model in notification metadata, got %+v", meta)
	}
}

func TestHandleSessionNotificationExcludesAutomatedSessions(t *testing.T) {
	srv, ns, h := newNotificationTestServer(t, true)

	var pushDelivered int
	var mu sync.Mutex
	pushSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		pushDelivered++
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	}))
	defer pushSrv.Close()

	p256dh, authSecret := makeValidPushKeys(t)
	_, _ = ns.UpsertPushSubscription(context.Background(), "u-alice", store.PushSubscription{
		Endpoint:    pushSrv.URL + "/ok",
		P256DH:      p256dh,
		AuthSecret:  authSecret,
		DeviceLabel: "Active Browser",
	})

	aliceCh, unsubAlice := h.Events().Subscribe("u-alice")
	defer unsubAlice()

	// All automated session roles (scheduled tasks, autopilot, kanban hooks) MUST NOT create notifications,
	// publish WS notification.created events, or send Web Push across all event kinds.
	automatedRoles := []string{"workspace_schedule", "workspace_auto", "kanban_hook"}
	eventKinds := []string{"session.completed", "session.failed", "permission.requested"}
	for _, role := range automatedRoles {
		for _, kind := range eventKinds {
			srv.handleSessionNotification(hub.SessionNotificationEvent{
				UserID: "u-alice",
				Session: store.AgentSession{
					ID:                "sess-" + role + "-" + kind,
					Title:             "[Schedule: Daily Audit] repo",
					KanbanWorkspaceID: "kw-1",
					SessionRole:       role,
					Provider:          "claude",
				},
				Kind:     kind,
				ToolName: "bash",
				Detail:   "automated run detail",
			})
		}
	}

	if cnt, _ := ns.CountUnreadNotifications(context.Background(), "u-alice"); cnt != 0 {
		t.Fatalf("expected 0 notifications for automated sessions, got %d", cnt)
	}
	select {
	case ev := <-aliceCh:
		t.Fatalf("expected no WS notification event for automated sessions, got %+v", ev)
	default:
	}
	mu.Lock()
	gotPushAfterAuto := pushDelivered
	mu.Unlock()
	if gotPushAfterAuto != 0 {
		t.Fatalf("expected 0 Web Push deliveries for automated sessions, got %d", gotPushAfterAuto)
	}

	// User-initiated sessions ("", "user", "workspace_chat") MUST still notify for completed, failed, and permission.requested.
	userCases := []struct {
		id   string
		role string
		kind string
	}{
		{id: "sess-user-chat", role: "", kind: "session.completed"},
		{id: "sess-explicit-user", role: "user", kind: "session.failed"},
		{id: "sess-ws-chat", role: "workspace_chat", kind: "permission.requested"},
	}
	for _, tc := range userCases {
		srv.handleSessionNotification(hub.SessionNotificationEvent{
			UserID: "u-alice",
			Session: store.AgentSession{
				ID:          tc.id,
				Title:       "User Inquiry " + tc.id,
				SessionRole: tc.role,
				Provider:    "claude",
			},
			Kind:     tc.kind,
			ToolName: "bash",
			Detail:   "waiting for user",
		})
	}

	if cnt, _ := ns.CountUnreadNotifications(context.Background(), "u-alice"); cnt != len(userCases) {
		t.Fatalf("expected %d notifications for user-initiated sessions, got %d", len(userCases), cnt)
	}
	mu.Lock()
	gotPushAfterUser := pushDelivered
	mu.Unlock()
	if gotPushAfterUser != len(userCases) {
		t.Fatalf("expected %d Web Push deliveries for user-initiated sessions, got %d", len(userCases), gotPushAfterUser)
	}
}
