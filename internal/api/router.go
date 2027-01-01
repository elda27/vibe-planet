package api

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/elda27/vibe-planet/internal/agentdist"
	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/config"
	vpcrypto "github.com/elda27/vibe-planet/internal/crypto"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/kanban"
	"github.com/elda27/vibe-planet/internal/netproxy"
	"github.com/elda27/vibe-planet/internal/store"
	"github.com/elda27/vibe-planet/internal/webpush"
	"github.com/jackc/pgx/v5/pgconn"
)

// tenantResourceStore abstracts tenant-scoped store operations for project/task/review/MCP handlers.
type tenantResourceStore interface {
	GetAgent(ctx context.Context, userID, agentID string) (store.Agent, error)
	ListAgents(ctx context.Context, userID string) ([]store.Agent, error)
	GetProject(ctx context.Context, userID, projectID string) (store.Project, error)
	ListProjects(ctx context.Context, userID string) ([]store.Project, error)
	CreateProject(ctx context.Context, userID string, p store.Project) (store.Project, error)
	UpdateProject(ctx context.Context, userID string, p store.Project) (store.Project, error)
	DeleteProject(ctx context.Context, userID, projectID string) error
	GetWorkspace(ctx context.Context, userID, workspaceID string) (store.Workspace, error)
	GetAgentSession(ctx context.Context, userID, sessionID string) (store.AgentSession, error)
	ListTasks(ctx context.Context, userID, projectID, status string) ([]store.Task, error)
	GetTask(ctx context.Context, userID, taskID string) (store.Task, error)
	CreateTask(ctx context.Context, userID string, t store.Task) (store.Task, error)
	UpdateTask(ctx context.Context, userID string, t store.Task) (store.Task, error)
	MoveTask(ctx context.Context, userID, taskID, status string, position int) (store.Task, error)
	CreateReviewComment(ctx context.Context, userID string, c store.ReviewComment) (store.ReviewComment, error)
	ListKanbanWorkspaces(ctx context.Context, userID string) ([]store.KanbanWorkspace, error)
	GetKanbanWorkspace(ctx context.Context, userID, workspaceID string) (store.KanbanWorkspace, error)
	CreateKanbanWorkspace(ctx context.Context, userID string, kw store.KanbanWorkspace) (store.KanbanWorkspace, error)
	UpdateKanbanWorkspace(ctx context.Context, userID string, kw store.KanbanWorkspace) (store.KanbanWorkspace, error)
	UpdateKanbanWorkspaceSyncState(ctx context.Context, userID, workspaceID string, syncState store.KanbanWorkspaceSyncState) (store.KanbanWorkspace, error)
	DeleteKanbanWorkspace(ctx context.Context, userID, workspaceID string) error
}

type Server struct {
	cfg              config.ServerConfig
	store            *store.Store
	sec              securityStore
	resources        tenantResourceStore
	userSettings      userSettingsStore
	notifications     notificationStore
	webPush           *webpush.Client
	syncNotifications bool
	hookRuns          hookRunStore
	hookLauncher      hookSessionLauncher
	syncHooks         bool
	scheduleRuns          scheduleRunStore
	scheduleLauncher      scheduleSessionLauncher
	workspaceChatLauncher workspaceChatLauncherFn
	isAgentOnlineFn       func(userID, agentID string) bool
	dirExistsFn           func(userID, agentID, dir string) bool
	rpc                   agentRPCCaller
	auth             *auth.Service
	ca                *vpcrypto.CA
	hub               *hub.Hub
	releases          *agentdist.Catalog
	releaseSigMu      sync.Mutex
	releaseSigCache   map[string]string
	publicDownloadSem chan struct{}
	githubAPIBaseURL   string
	githubHTTPClient   *http.Client
	proxyTestTLSConfig *tls.Config
}

func NewServer(cfg config.ServerConfig, st *store.Store, authSvc *auth.Service, ca *vpcrypto.CA, h *hub.Hub) *Server {
	var sec securityStore
	var res tenantResourceStore
	var us userSettingsStore
	var ns notificationStore
	var hrs hookRunStore
	var srs scheduleRunStore
	if st != nil {
		sec = st
		res = st
		us = st
		ns = st
		hrs = st
		srs = st
	}
	var caller agentRPCCaller
	if h != nil {
		caller = h
	}
	if authSvc != nil && h != nil {
		authSvc.SetSessionRevokedHook(func(userID, sessionID string) {
			h.DisconnectUserSession(userID, sessionID, "session revoked")
		})
	}
	var proxyMgr *netproxy.Manager
	if authSvc != nil {
		proxyMgr = authSvc.ProxyManager()
	}
	srv := &Server{
		cfg:               cfg,
		store:             st,
		sec:               sec,
		resources:         res,
		userSettings:      us,
		notifications:     ns,
		hookRuns:          hrs,
		scheduleRuns:      srs,
		rpc:               caller,
		auth:              authSvc,
		ca:                ca,
		hub:               h,
		releases:          agentdist.NewCatalog(cfg.AgentBinDir),
		releaseSigCache:   make(map[string]string),
		publicDownloadSem: make(chan struct{}, maxConcurrentPublicAgentDownloads),
		githubHTTPClient:  kanban.NewSafeGitHubHTTPClientWithProxy(proxyMgr),
	}
	if h != nil {
		h.SetTaskTransitionCallback(func(userID string, before, after store.Task) {
			srv.triggerKanbanColumnHooks(userID, &before, after, hookDispatchOptions{Source: "hub"})
		})
		h.SetSessionNotificationCallback(func(ev hub.SessionNotificationEvent) {
			srv.handleSessionNotification(ev)
		})
		h.SetSessionCompletedCallback(func(userID string, sess store.AgentSession) {
			srv.processWorkspaceSessionActions(userID, sess)
		})
		h.SetSessionStatusCallback(func(userID string, sess store.AgentSession, status, detail string) {
			srv.handleSessionTerminalStatus(userID, sess, status, detail)
		})
	}
	return srv
}

func (s *Server) SetReleaseCatalog(cat *agentdist.Catalog) {
	s.releases = cat
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Health probes
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := s.store.Ping(r.Context()); err != nil {
			writeError(w, http.StatusServiceUnavailable, "database unavailable")
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
	})

	// Public PKI & Agent bootstrap / mTLS / PoP routes
	mux.HandleFunc("GET /api/v1/pki/ca.crt", s.handleGetCACert)
	mux.HandleFunc("GET /api/v1/agents/releases/{os}/{arch}/download", s.handlePublicDownloadAgentRelease)
	mux.HandleFunc("POST /api/v1/agents/enroll", s.handleAgentEnroll)
	mux.HandleFunc("POST /api/v1/agent/challenge", s.handleAgentChallenge)
	mux.HandleFunc("POST /api/v1/agent/pop", s.handleAgentPoP)
	mux.HandleFunc("POST /api/v1/agent/renew", s.handleAgentRenew)
	mux.HandleFunc("GET /api/v1/agent/releases/latest", s.handleAgentReleaseLatest)
	mux.HandleFunc("GET /api/v1/agent/releases/download", s.handleAgentReleaseDownload)
	mux.HandleFunc("GET /api/v1/agent/ws", s.handleAgentWS)

	// Public Auth routes
	mux.HandleFunc("GET /api/v1/auth/config", s.handleAuthConfig)
	mux.HandleFunc("POST /api/v1/auth/register", s.handleRegister)
	mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/v1/auth/logout", s.handleLogout)
	mux.HandleFunc("GET /api/v1/auth/oidc/login", s.handleOIDCLogin)
	mux.HandleFunc("GET /api/v1/auth/oidc/callback", s.handleOIDCCallback)
	mux.HandleFunc("POST /api/v1/auth/passkeys/login/begin", s.handlePasskeyLoginBegin)
	mux.HandleFunc("POST /api/v1/auth/passkeys/login/finish", s.handlePasskeyLoginFinish)

	// Authenticated API routes (strictly tenant-isolated by Principal.User.ID + PostgreSQL RLS)
	mux.Handle("/api/v1/", s.auth.RequireAuth(s.authedMux()))

	// SPA Static Files
	mux.Handle("/", s.spaHandler())

	return auth.SecurityHeaders(s.cfg.IsHTTPS())(s.agentRelayGuard(mux))
}

func (s *Server) authedMux() *http.ServeMux {
	authed := http.NewServeMux()

	// Account, Profile, Passkeys, Sessions, PATs, Audit Logs, Server Settings
	// Interactive authentication required for account/security/server management (PATs rejected).
	authed.HandleFunc("GET /api/v1/auth/me", s.handleMe)
	authed.HandleFunc("POST /api/v1/auth/reauth", requireInteractive(s.handleReauth))
	authed.HandleFunc("PUT /api/v1/auth/profile", requireInteractive(s.handleUpdateProfile))
	authed.HandleFunc("POST /api/v1/auth/password", requireInteractive(s.handleChangePassword))
	authed.HandleFunc("POST /api/v1/auth/passkeys/register/begin", requireInteractive(s.handlePasskeyRegisterBegin))
	authed.HandleFunc("POST /api/v1/auth/passkeys/register/finish", requireInteractive(s.handlePasskeyRegisterFinish))
	authed.HandleFunc("GET /api/v1/auth/passkeys", requireInteractive(s.handleListPasskeys))
	authed.HandleFunc("DELETE /api/v1/auth/passkeys/{id}", requireInteractive(s.handleDeletePasskey))
	authed.HandleFunc("GET /api/v1/auth/sessions", requireInteractive(s.handleListSessions))
	authed.HandleFunc("DELETE /api/v1/auth/sessions/{id}", requireInteractive(s.handleDeleteSession))
	authed.HandleFunc("POST /api/v1/auth/sessions/revoke-all", requireInteractive(s.handleRevokeAllSessions))
	authed.HandleFunc("GET /api/v1/auth/pats", requireInteractive(s.handleListPATs))
	authed.HandleFunc("POST /api/v1/auth/pats", requireInteractive(s.handleCreatePAT))
	authed.HandleFunc("DELETE /api/v1/auth/pats/{id}", requireInteractive(s.handleDeletePAT))
	authed.HandleFunc("GET /api/v1/audit-logs", requireInteractive(s.handleListAuditLogs))
	authed.HandleFunc("GET /api/v1/settings/server", requireInteractive(s.handleGetServerSettings))
	authed.HandleFunc("PUT /api/v1/settings/server", requireInteractive(s.handleUpdateServerSettings))
	authed.HandleFunc("POST /api/v1/settings/server/reset", requireInteractive(s.handleResetServerSettings))
	authed.HandleFunc("POST /api/v1/settings/oidc/test", requireInteractive(s.handleTestOIDC))
	authed.HandleFunc("POST /api/v1/settings/proxy/test", requireInteractive(s.handleTestProxy))
	authed.HandleFunc("GET /api/v1/settings/user", requireScope("workspace:read", s.handleGetUserSettings))
	authed.HandleFunc("PUT /api/v1/settings/user", requireInteractive(s.handleUpdateUserSettings))

	// Notifications & Web Push (RFC 8291 / VAPID, tenant-isolated via RLS)
	authed.HandleFunc("GET /api/v1/notifications", requireScope("workspace:read", s.handleListNotifications))
	authed.HandleFunc("POST /api/v1/notifications/read-all", requireInteractive(s.handleMarkAllNotificationsRead))
	authed.HandleFunc("POST /api/v1/notifications/read-by-target", requireInteractive(s.handleMarkNotificationsReadByTarget))
	authed.HandleFunc("POST /api/v1/notifications/{id}/read", requireInteractive(s.handleMarkNotificationRead))
	authed.HandleFunc("DELETE /api/v1/notifications/{id}", requireInteractive(s.handleDeleteNotification))
	authed.HandleFunc("DELETE /api/v1/notifications", requireInteractive(s.handleClearNotifications))
	authed.HandleFunc("GET /api/v1/notifications/settings", requireScope("workspace:read", s.handleGetNotificationSettings))
	authed.HandleFunc("PUT /api/v1/notifications/settings", requireInteractive(s.handleUpdateNotificationSettings))
	authed.HandleFunc("POST /api/v1/notifications/push/subscribe", requireInteractive(s.handleSubscribeWebPush))
	authed.HandleFunc("POST /api/v1/notifications/push/unsubscribe", requireInteractive(s.handleUnsubscribeWebPush))
	authed.HandleFunc("DELETE /api/v1/notifications/push/subscriptions/{id}", requireInteractive(s.handleDeletePushSubscription))
	authed.HandleFunc("POST /api/v1/notifications/test", requireInteractive(s.handleTestNotification))

	// Agent Fleet & PKI Management
	authed.HandleFunc("GET /api/v1/agents", requireAnyScope([]string{"workspace:read", "agents:manage"}, s.handleListAgents))
	authed.HandleFunc("GET /api/v1/agents/releases", requireAnyScope([]string{"workspace:read", "agents:manage"}, s.handleListAgentReleases))
	authed.HandleFunc("POST /api/v1/agents/update-all", requireScope("agents:manage", s.handleUpdateAllAgents))
	authed.HandleFunc("POST /api/v1/agents/enrollment-tokens", requireScope("agents:manage", s.handleCreateEnrollmentToken))
	authed.HandleFunc("GET /api/v1/agents/enrollment-tokens", requireScope("agents:manage", s.handleListEnrollmentTokens))
	authed.HandleFunc("GET /api/v1/agents/{id}/certificates", requireScope("agents:manage", s.handleListAgentCerts))
	authed.HandleFunc("POST /api/v1/agents/{id}/rotate", requireScope("agents:manage", s.handleRotateAgentCert))
	authed.HandleFunc("POST /api/v1/agents/{id}/update", requireScope("agents:manage", s.handleUpdateAgent))
	authed.HandleFunc("POST /api/v1/agents/{id}/revoke", requireScope("agents:manage", s.handleRevokeAgent))
	authed.HandleFunc("DELETE /api/v1/agents/{id}", requireScope("agents:manage", s.handleDeleteAgent))

	// Projects, Workspaces (Git Worktrees), Files, Git, Sessions, PTY Terminal
	authed.HandleFunc("GET /api/v1/projects", requireScope("workspace:read", s.handleListProjects))
	authed.HandleFunc("POST /api/v1/projects", requireScope("workspace:write", s.handleCreateProject))
	authed.HandleFunc("GET /api/v1/projects/discover", requireScope("workspace:read", s.handleDiscoverProjects))
	authed.HandleFunc("POST /api/v1/projects/import", requireScope("workspace:write", s.handleImportProjects))
	authed.HandleFunc("POST /api/v1/projects/remotes", requireAnyScope([]string{"workspace:read", "tasks:write"}, s.handleResolveProjectRemotes))
	authed.HandleFunc("GET /api/v1/projects/{id}", requireScope("workspace:read", s.handleGetProject))
	authed.HandleFunc("PUT /api/v1/projects/{id}", requireScope("workspace:write", s.handleUpdateProject))
	authed.HandleFunc("DELETE /api/v1/projects/{id}", requireScope("workspace:write", s.handleDeleteProject))

	authed.HandleFunc("GET /api/v1/workspaces", requireScope("workspace:read", s.handleListWorkspaces))
	authed.HandleFunc("POST /api/v1/workspaces", requireScope("workspace:write", s.handleCreateWorkspace))
	authed.HandleFunc("GET /api/v1/workspaces/{id}", requireScope("workspace:read", s.handleGetWorkspace))
	authed.HandleFunc("DELETE /api/v1/workspaces/{id}", requireScope("workspace:write", s.handleDeleteWorkspace))
	authed.HandleFunc("GET /api/v1/workspaces/{id}/files", requireScope("workspace:read", s.handleListWorkspaceFiles))
	authed.HandleFunc("GET /api/v1/workspaces/{id}/file", requireScope("workspace:read", s.handleReadWorkspaceFile))
	authed.HandleFunc("PUT /api/v1/workspaces/{id}/file", requireScope("workspace:write", s.handleWriteWorkspaceFile))
	authed.HandleFunc("GET /api/v1/workspaces/{id}/git/status", requireScope("workspace:read", s.handleWorkspaceGitStatus))
	authed.HandleFunc("GET /api/v1/workspaces/{id}/git/diff", requireScope("workspace:read", s.handleWorkspaceGitDiff))
	authed.HandleFunc("POST /api/v1/workspaces/{id}/git/commit", requireScope("workspace:write", s.handleWorkspaceGitCommit))
	authed.HandleFunc("POST /api/v1/workspaces/{id}/git/commit-message", requireScope("workspace:write", s.handleWorkspaceGitCommitMessage))
	authed.HandleFunc("GET /api/v1/workspaces/{id}/terminal/ws", requireScope("workspace:write", s.handleWorkspaceTerminalWS))
	authed.HandleFunc("GET /api/v1/workspaces/{id}/comments", requireScope("workspace:read", s.handleListReviewComments))
	authed.HandleFunc("POST /api/v1/workspaces/{id}/comments", requireScope("workspace:write", s.handleCreateReviewComment))
	authed.HandleFunc("POST /api/v1/workspaces/{id}/comments/send-to-agent", requireScope("workspace:write", s.handleSendCommentsToAgent))

	authed.HandleFunc("GET /api/v1/sessions", requireScope("workspace:read", s.handleListSessionsAPI))
	authed.HandleFunc("POST /api/v1/sessions", requireScope("workspace:write", s.handleCreateSessionAPI))
	authed.HandleFunc("GET /api/v1/sessions/{id}", requireScope("workspace:read", s.handleGetSessionAPI))
	authed.HandleFunc("GET /api/v1/sessions/{id}/events", requireScope("workspace:read", s.handleListSessionEvents))
	authed.HandleFunc("POST /api/v1/sessions/{id}/prompt", requireScope("workspace:write", s.handlePromptSession))
	authed.HandleFunc("POST /api/v1/sessions/{id}/stop", requireScope("workspace:write", s.handleStopSession))
	authed.HandleFunc("POST /api/v1/sessions/{id}/permission", requireScope("workspace:write", s.handleRespondPermission))
	authed.HandleFunc("GET /api/v1/local-history", requireScope("workspace:read", s.handleListLocalHistory))
	authed.HandleFunc("GET /api/v1/agents/{id}/local-history/session", requireScope("workspace:read", s.handleGetLocalHistorySession))
	authed.HandleFunc("GET /api/v1/agents/{id}/models", requireScope("workspace:read", s.handleListAgentModels))
	authed.HandleFunc("GET /api/v1/agents/{id}/commands", requireScope("workspace:read", s.handleListAgentCommands))
	authed.HandleFunc("GET /api/v1/agents/{id}/files", requireScope("workspace:read", s.handleSearchAgentFiles))
	authed.HandleFunc("GET /api/v1/agents/{id}/file", requireScope("workspace:read", s.handleReadAgentFile))
	authed.HandleFunc("GET /api/v1/agents/{id}/quota", requireScope("workspace:read", s.handleGetAgentQuota))
	authed.HandleFunc("GET /api/v1/agents/{id}/fs/list", requireScope("workspace:read", s.handleBrowseAgentDir))
	authed.HandleFunc("GET /api/v1/agents/{id}/git/changes", requireScope("workspace:read", s.handleAgentGitChanges))
	authed.HandleFunc("POST /api/v1/agents/{id}/git/apply", requireScope("workspace:write", s.handleAgentGitApply))
	authed.HandleFunc("POST /api/v1/agents/{id}/git/commit-message", requireScope("workspace:write", s.handleAgentGitCommitMessage))
	authed.HandleFunc("POST /api/v1/agents/{id}/git/revert", requireScope("workspace:write", s.handleAgentGitRevert))
	authed.HandleFunc("GET /api/v1/agents/{id}/git/worktrees", requireScope("workspace:read", s.handleAgentListWorktrees))
	authed.HandleFunc("POST /api/v1/agents/{id}/git/worktrees", requireScope("workspace:write", s.handleAgentCreateWorktree))
	authed.HandleFunc("DELETE /api/v1/agents/{id}/git/worktrees", requireScope("workspace:write", s.handleAgentRemoveWorktree))
	authed.HandleFunc("GET /api/v1/agents/{id}/git/worktrees/compare", requireScope("workspace:read", s.handleAgentCompareWorktree))
	authed.HandleFunc("POST /api/v1/agents/{id}/git/worktrees/merge", requireScope("workspace:write", s.handleAgentMergeWorktree))
	authed.HandleFunc("POST /api/v1/agents/{id}/git/worktrees/push", requireScope("workspace:write", s.handleAgentPushWorktree))
	authed.HandleFunc("POST /api/v1/agents/{id}/git/worktrees/pr", requireScope("workspace:write", s.handleAgentCreateWorktreePR))
	authed.HandleFunc("GET /api/v1/agents/{id}/provider-login/ws", requireInteractive(s.handleAgentProviderLoginWS))
	authed.HandleFunc("GET /api/v1/agents/{id}/terminal/ws", requireScope("workspace:write", s.handleAgentTerminalWS))
	authed.HandleFunc("GET /api/v1/terminals", requireScope("workspace:read", s.handleListTerminals))
	authed.HandleFunc("DELETE /api/v1/terminals/{id}", requireScope("workspace:write", s.handleCloseTerminal))

	// Vibe Kanban Tasks, Workspaces, CEL & GitHub Sync
	authed.HandleFunc("GET /api/v1/tasks", requireAnyScope([]string{"workspace:read", "tasks:write"}, s.handleListTasks))
	authed.HandleFunc("POST /api/v1/tasks", requireScope("tasks:write", s.handleCreateTask))
	authed.HandleFunc("GET /api/v1/tasks/{id}", requireAnyScope([]string{"workspace:read", "tasks:write"}, s.handleGetTask))
	authed.HandleFunc("PUT /api/v1/tasks/{id}", requireScope("tasks:write", s.handleUpdateTask))
	authed.HandleFunc("DELETE /api/v1/tasks/{id}", requireScope("tasks:write", s.handleDeleteTask))
	authed.HandleFunc("POST /api/v1/tasks/{id}/move", requireScope("tasks:write", s.handleMoveTask))
	authed.HandleFunc("GET /api/v1/tasks/{id}/attempts", requireAnyScope([]string{"workspace:read", "tasks:write"}, s.handleListTaskAttempts))
	authed.HandleFunc("POST /api/v1/tasks/{id}/attempts", requireAllScopes([]string{"tasks:write", "workspace:write"}, s.handleStartTaskAttempt))
	authed.HandleFunc("GET /api/v1/tasks/{id}/hook-runs", requireAnyScope([]string{"workspace:read", "tasks:write"}, s.handleListTaskHookRuns))
	authed.HandleFunc("GET /api/v1/kanban/workspaces", requireAnyScope([]string{"workspace:read", "tasks:write"}, s.handleListKanbanWorkspaces))
	authed.HandleFunc("POST /api/v1/kanban/workspaces", requireScope("tasks:write", s.handleCreateKanbanWorkspace))
	authed.HandleFunc("PUT /api/v1/kanban/workspaces/{id}", requireScope("tasks:write", s.handleUpdateKanbanWorkspace))
	authed.HandleFunc("DELETE /api/v1/kanban/workspaces/{id}", requireScope("tasks:write", s.handleDeleteKanbanWorkspace))
	authed.HandleFunc("POST /api/v1/kanban/workspaces/{id}/sync-skills", requireAllScopes([]string{"tasks:write", "workspace:write"}, s.handleSyncKanbanWorkspaceSkills))
	authed.HandleFunc("GET /api/v1/kanban/workspaces/{id}/schedule-runs", requireAnyScope([]string{"workspace:read", "tasks:write"}, s.handleListKanbanWorkspaceScheduleRuns))
	authed.HandleFunc("GET /api/v1/kanban/workspaces/{id}/sessions", requireAnyScope([]string{"workspace:read", "tasks:write"}, s.handleListWorkspaceSessions))
	authed.HandleFunc("POST /api/v1/kanban/workspaces/{id}/chat", requireAllScopes([]string{"tasks:write", "workspace:write"}, s.handleWorkspaceChat))
	authed.HandleFunc("POST /api/v1/kanban/workspaces/{id}/schedules/{scheduleId}/toggle", requireScope("tasks:write", s.handleToggleKanbanWorkspaceSchedule))
	authed.HandleFunc("DELETE /api/v1/kanban/workspaces/{id}/schedules/{scheduleId}", requireScope("tasks:write", s.handleDeleteKanbanWorkspaceSchedule))
	authed.HandleFunc("POST /api/v1/kanban/workspaces/{id}/schedules/{scheduleId}/run", requireAllScopes([]string{"tasks:write", "workspace:write"}, s.handleRunKanbanWorkspaceSchedule))
	authed.HandleFunc("POST /api/v1/kanban/workspaces/{id}/schedules/defaults", requireScope("tasks:write", s.handleAddDefaultKanbanWorkspaceSchedules))
	authed.HandleFunc("POST /api/v1/kanban/workspaces/{id}/playbooks/defaults", requireScope("tasks:write", s.handleAddDefaultKanbanWorkspacePlaybooks))
	authed.HandleFunc("POST /api/v1/kanban/workspaces/{id}/playbooks/batch-approve", requireScope("tasks:write", s.handleBatchApprovePlaybookTasks))
	authed.HandleFunc("POST /api/v1/kanban/workspaces/{id}/playbooks/{playbookId}/steps/{stepId}/learn", requireScope("tasks:write", s.handleLearnPlaybookStep))
	authed.HandleFunc("GET /api/v1/kanban/workspaces/{id}/playbooks/suggestions", requireAnyScope([]string{"workspace:read", "tasks:write"}, s.handleListPlaybookSuggestions))
	authed.HandleFunc("POST /api/v1/kanban/workspaces/{id}/triggers/{columnId}/{hookId}/toggle", requireScope("tasks:write", s.handleToggleKanbanWorkspaceTrigger))
	authed.HandleFunc("DELETE /api/v1/kanban/workspaces/{id}/triggers/{columnId}/{hookId}", requireScope("tasks:write", s.handleDeleteKanbanWorkspaceTrigger))
	authed.HandleFunc("POST /api/v1/kanban/cel/generate", requireAnyScope([]string{"workspace:read", "tasks:write"}, s.handleGenerateKanbanCEL))
	authed.HandleFunc("POST /api/v1/kanban/github/sync", requireScope("tasks:write", s.handleSyncGitHubIssues))

	// Real-time Browser Event WebSocket & MCP JSON-RPC 2.0 Server
	authed.HandleFunc("GET /api/v1/ws/events", requireScope("workspace:read", s.handleUserEventsWS))
	authed.HandleFunc("POST /api/v1/mcp", requireScope("mcp:access", s.handleMCP))

	return authed
}

// AgentHandler returns a strictly restricted HTTP handler for the dedicated TLS 1.3 mTLS
// listener (:8443). It exposes ONLY health probes and cryptographically authenticated
// agent PKI/enrollment/PoP/mTLS endpoints so the Web UI and user APIs can never be
// reached via the direct mTLS port (bypassing Cloudflare Access).
func (s *Server) AgentHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := s.store.Ping(r.Context()); err != nil {
			writeError(w, http.StatusServiceUnavailable, "database unavailable")
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
	})
	mux.HandleFunc("GET /api/v1/pki/ca.crt", s.handleGetCACert)
	mux.HandleFunc("GET /api/v1/agents/releases/{os}/{arch}/download", s.handlePublicDownloadAgentRelease)
	mux.HandleFunc("POST /api/v1/agents/enroll", s.handleAgentEnroll)
	mux.HandleFunc("POST /api/v1/agent/challenge", s.handleAgentChallenge)
	mux.HandleFunc("POST /api/v1/agent/pop", s.handleAgentPoP)
	mux.HandleFunc("POST /api/v1/agent/renew", s.handleAgentRenew)
	mux.HandleFunc("GET /api/v1/agent/releases/latest", s.handleAgentReleaseLatest)
	mux.HandleFunc("GET /api/v1/agent/releases/download", s.handleAgentReleaseDownload)
	mux.HandleFunc("GET /api/v1/agent/ws", s.handleAgentWS)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		slog.Warn("security: blocked non-agent endpoint on mTLS listener",
			"method", r.Method,
			"path", r.URL.Path,
			"host", r.Host,
			"ip", s.clientIP(r),
		)
		writeError(w, http.StatusForbidden, "endpoint not available on mTLS agent listener; use main Web UI")
	})
	return auth.SecurityHeaders(true)(mux)
}

func normalizeHostname(raw string) string {
	h := strings.TrimSpace(raw)
	if h == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	} else {
		// Handle bare IPv6 literals like "[::1]"
		h = strings.TrimPrefix(strings.TrimSuffix(h, "]"), "[")
	}
	return strings.ToLower(strings.TrimRight(h, "."))
}

func isPublicAgentReleaseDownloadPath(cleaned string) bool {
	const prefix = "/api/v1/agents/releases/"
	const suffix = "/download"
	if !strings.HasPrefix(cleaned, prefix) || !strings.HasSuffix(cleaned, suffix) {
		return false
	}
	mid := strings.TrimSuffix(strings.TrimPrefix(cleaned, prefix), suffix)
	parts := strings.Split(mid, "/")
	if len(parts) != 2 {
		return false
	}
	return agentdist.ValidPlatformToken(strings.ToLower(parts[0])) &&
		agentdist.ValidPlatformToken(strings.ToLower(parts[1]))
}

func isAgentOrHealthPath(p string) bool {
	if p == "" || !strings.HasPrefix(p, "/") {
		return false
	}
	cleaned := path.Clean(p)
	if cleaned != p {
		return false
	}
	return cleaned == "/healthz" ||
		cleaned == "/readyz" ||
		cleaned == "/api/v1/pki/ca.crt" ||
		cleaned == "/api/v1/agents/enroll" ||
		isPublicAgentReleaseDownloadPath(cleaned) ||
		strings.HasPrefix(cleaned, "/api/v1/agent/")
}

func isLoopbackHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// agentRelayGuard restricts requests arriving on agent relay / mTLS hosts (or unknown hosts
// when an agent relay host is configured) exclusively to cryptographically authenticated
// agent PKI/mTLS/PoP endpoints so the Web UI and user APIs remain strictly gated behind
// Cloudflare Access on base_url.
func (s *Server) agentRelayGuard(next http.Handler) http.Handler {
	var baseHost, relayHost, mtlsHost string
	if s.cfg.BaseURL != "" {
		if u, err := url.Parse(s.cfg.BaseURL); err == nil {
			baseHost = normalizeHostname(u.Hostname())
		}
	}
	if s.cfg.AgentRelayURL != "" {
		if u, err := url.Parse(s.cfg.AgentRelayURL); err == nil {
			relayHost = normalizeHostname(u.Hostname())
		}
	}
	if s.cfg.MTLSPublicURL != "" {
		if u, err := url.Parse(s.cfg.MTLSPublicURL); err == nil {
			mtlsHost = normalizeHostname(u.Hostname())
		}
	}
	if relayHost == "" && (mtlsHost == "" || mtlsHost == baseHost) {
		return next
	}
	strictAllowlist := relayHost != "" && baseHost != "" && !isLoopbackHost(baseHost)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isAgentOrHealthPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		reqHost := normalizeHostname(r.Host)
		blocked := (relayHost != "" && reqHost == relayHost && relayHost != baseHost) ||
			(mtlsHost != "" && reqHost == mtlsHost && mtlsHost != baseHost) ||
			(strictAllowlist && reqHost != baseHost && !isLoopbackHost(reqHost))
		if blocked {
			slog.Warn("security: host policy violation blocked",
				"method", r.Method,
				"path", r.URL.Path,
				"host", reqHost,
				"ip", s.clientIP(r),
			)
			writeError(w, http.StatusForbidden, "endpoint not available on agent relay host; use main Web UI")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) spaHandler() http.Handler {
	webDir := s.cfg.WebDir
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		if webDir == "" {
			writeError(w, http.StatusNotFound, "web UI not configured")
			return
		}
		cleaned := filepath.Clean(strings.TrimPrefix(r.URL.Path, "/"))
		if cleaned == "." || cleaned == "" {
			cleaned = "index.html"
		}
		full := filepath.Join(webDir, cleaned)
		absDir, err1 := filepath.Abs(webDir)
		absFull, err2 := filepath.Abs(full)
		if err1 != nil || err2 != nil {
			writeError(w, http.StatusForbidden, "forbidden")
			return
		}
		rel, relErr := filepath.Rel(absDir, absFull)
		if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			writeError(w, http.StatusForbidden, "forbidden")
			return
		}
		if info, err := os.Stat(absFull); err == nil && !info.IsDir() {
			switch {
			case strings.HasPrefix(cleaned, "assets/"):
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			case cleaned == "manifest.webmanifest":
				w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
				w.Header().Set("Cache-Control", "no-cache")
			case cleaned == "sw.js":
				w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
				w.Header().Set("Cache-Control", "no-cache")
			case cleaned == "offline.html":
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Header().Set("Cache-Control", "no-cache")
			case strings.HasPrefix(cleaned, "icons/"):
				w.Header().Set("Cache-Control", "public, max-age=86400")
			}
			http.ServeFile(w, r, absFull)
			return
		}
		indexFile := filepath.Join(absDir, "index.html")
		if _, err := os.Stat(indexFile); err == nil {
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeFile(w, r, indexFile)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{
			"service": "vibe-planet",
			"status":  "api-only (web dist not built yet)",
		})
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func requireInteractive(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := auth.PrincipalFrom(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		if p.AuthMethod == "pat" {
			writeError(w, http.StatusForbidden, "personal access tokens are not permitted for this endpoint")
			return
		}
		h(w, r)
	}
}

func requireScope(scope string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := auth.PrincipalFrom(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		if !p.HasScope(scope) {
			writeError(w, http.StatusForbidden, "token lacks required scope: "+scope)
			return
		}
		h(w, r)
	}
}

func requireAnyScope(scopes []string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := auth.PrincipalFrom(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		for _, sc := range scopes {
			if p.HasScope(sc) {
				h(w, r)
				return
			}
		}
		writeError(w, http.StatusForbidden, "token lacks required scope")
	}
}

func requireAllScopes(scopes []string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := auth.PrincipalFrom(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		for _, sc := range scopes {
			if !p.HasScope(sc) {
				writeError(w, http.StatusForbidden, "token lacks required scope: "+sc)
				return
			}
		}
		h(w, r)
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func readJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	return readJSONLimit(w, r, dst, 2<<20)
}

func readJSONLimit(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return false
	}
	return true
}

func (s *Server) clientIP(r *http.Request) string {
	if s.auth != nil {
		return s.auth.ClientIP(r)
	}
	return auth.ClientIP(r)
}

func handleStoreErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "resource not found")
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "resource already exists")
	case errors.Is(err, store.ErrUnauthorized):
		writeError(w, http.StatusUnauthorized, "unauthorized")
	case errors.Is(err, hub.ErrAgentOffline):
		writeError(w, http.StatusBadGateway, "target agent is offline")
	case errors.Is(err, hub.ErrRPCTimeout):
		writeError(w, http.StatusGatewayTimeout, "agent did not respond in time")
	default:
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			slog.Error("database error", "code", pgErr.Code, "err", err)
			writeError(w, http.StatusInternalServerError, "internal database error")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}
