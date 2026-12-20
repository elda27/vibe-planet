package api

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/google/uuid"
)

// Interactive PTY Terminal WebSocket bridged to the user's mTLS agent

func parseTerminalSize(r *http.Request, defaultCols, defaultRows uint16) (uint16, uint16) {
	cols, rows := defaultCols, defaultRows
	if raw := strings.TrimSpace(r.URL.Query().Get("cols")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 20 && n <= 500 {
			cols = uint16(n)
		}
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("rows")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 5 && n <= 200 {
			rows = uint16(n)
		}
	}
	return cols, rows
}

func isTruthyQuery(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}

func parseTerminalReconnectParams(r *http.Request) (terminalID string, persist bool, afterSeq uint64, label string) {
	q := r.URL.Query()
	terminalID = strings.TrimSpace(q.Get("terminal_id"))
	if len(terminalID) > 128 {
		terminalID = ""
	}
	persist = terminalID != "" || isTruthyQuery(q.Get("persist"))
	if rawSeq := strings.TrimSpace(q.Get("after_seq")); rawSeq != "" {
		if n, err := strconv.ParseUint(rawSeq, 10, 64); err == nil {
			afterSeq = n
		}
	}
	label = strings.TrimSpace(q.Get("label"))
	if len(label) > 120 {
		label = label[:120]
	}
	return terminalID, persist, afterSeq, label
}

func (s *Server) handleListTerminals(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if s.hub == nil {
		writeJSON(w, http.StatusOK, map[string]any{"terminals": []hub.TerminalSessionSummary{}})
		return
	}
	raw := s.hub.Terminals().ListSessions(p.User.ID)
	agentNames := map[string]string{}
	agentRevoked := map[string]bool{}
	if s.resources != nil {
		if agents, err := s.resources.ListAgents(r.Context(), p.User.ID); err == nil {
			for _, ag := range agents {
				agentNames[ag.ID] = ag.Name
				if ag.Status == "revoked" {
					agentRevoked[ag.ID] = true
				}
			}
		}
	}
	out := make([]hub.TerminalSessionSummary, 0, len(raw))
	for _, item := range raw {
		if agentRevoked[item.AgentID] {
			continue
		}
		if name := agentNames[item.AgentID]; name != "" {
			item.AgentName = name
		}
		if item.WorkspaceID != "" && s.resources != nil {
			if wsRec, err := s.resources.GetWorkspace(r.Context(), p.User.ID, item.WorkspaceID); err == nil {
				if wsRec.Branch != "" {
					item.WorkspaceName = wsRec.Branch
				} else {
					item.WorkspaceName = wsRec.Name
				}
			}
		}
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"terminals": out})
}

func (s *Server) handleCloseTerminal(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if !s.authorizePTY(w, r, p) {
		return
	}
	termID := strings.TrimSpace(r.PathValue("id"))
	if termID == "" || s.hub == nil {
		writeError(w, http.StatusNotFound, "terminal session not found")
		return
	}
	if !s.hub.Terminals().TerminateSession(p.User.ID, termID, "user_closed") {
		writeError(w, http.StatusNotFound, "terminal session not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"closed":      true,
		"terminal_id": termID,
	})
}

func (s *Server) authorizePTY(w http.ResponseWriter, r *http.Request, p auth.Principal) bool {
	if s.auth.RequireInteractivePTY() && p.AuthMethod == "pat" {
		writeError(w, http.StatusForbidden, "interactive session is required for console/PTY access")
		return false
	}
	if err := s.auth.RequirePrivilegedMFA(p); err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return false
	}
	if err := s.auth.RequireRecentReauth(p); err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return false
	}
	return true
}

type terminalBridgeConfig struct {
	AgentID      string
	WorkspaceID  string
	TerminalID   string
	Persist      bool
	AfterSeq     uint64
	Label        string
	OpenParams   hub.TerminalOpenParams
	AuditAction  string
	AuditResType string
	AuditResID   string
	AuditMeta    map[string]any
}

func (s *Server) handleWorkspaceTerminalWS(w http.ResponseWriter, r *http.Request) {
	if !s.checkWSOrigin(w, r) {
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	if !s.authorizePTY(w, r, p) {
		return
	}
	wsRec, err := s.sec.GetWorkspace(r.Context(), p.User.ID, r.PathValue("id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	cols, rows := parseTerminalSize(r, 100, 28)
	termID, persist, afterSeq, label := parseTerminalReconnectParams(r)
	if label == "" {
		if wsRec.Branch != "" {
			label = wsRec.Branch
		} else {
			label = wsRec.Name
		}
	}
	meta := map[string]any{
		"agent_id":     wsRec.AgentID,
		"workspace_id": wsRec.ID,
		"work_dir":     wsRec.WorktreePath,
	}
	s.bridgeTerminalWS(w, r, p, terminalBridgeConfig{
		AgentID:     wsRec.AgentID,
		WorkspaceID: wsRec.ID,
		TerminalID:  termID,
		Persist:     persist,
		AfterSeq:    afterSeq,
		Label:       label,
		OpenParams: hub.TerminalOpenParams{
			WorktreePath: wsRec.WorktreePath,
			Cols:         cols,
			Rows:         rows,
		},
		AuditAction:  "terminal.open",
		AuditResType: "workspace",
		AuditResID:   wsRec.ID,
		AuditMeta:    meta,
	})
}

func (s *Server) handleAgentTerminalWS(w http.ResponseWriter, r *http.Request) {
	if !s.checkWSOrigin(w, r) {
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	if !s.authorizePTY(w, r, p) {
		return
	}
	agentID := r.PathValue("id")
	ag, err := s.sec.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if ag.Status == "revoked" {
		writeError(w, http.StatusForbidden, "agent certificate has been revoked")
		return
	}
	workDir := strings.TrimSpace(r.URL.Query().Get("work_dir"))
	cols, rows := parseTerminalSize(r, 100, 28)
	termID, persist, afterSeq, label := parseTerminalReconnectParams(r)
	if label == "" {
		label = ag.Name
	}
	meta := map[string]any{
		"agent_id": ag.ID,
		"work_dir": workDir,
	}
	s.bridgeTerminalWS(w, r, p, terminalBridgeConfig{
		AgentID:    ag.ID,
		TerminalID: termID,
		Persist:    persist,
		AfterSeq:   afterSeq,
		Label:      label,
		OpenParams: hub.TerminalOpenParams{
			WorktreePath: workDir,
			Cols:         cols,
			Rows:         rows,
		},
		AuditAction:  "terminal.open",
		AuditResType: "agent",
		AuditResID:   ag.ID,
		AuditMeta:    meta,
	})
}

func isAllowedLoginProvider(provider string) bool {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "agy", "antigravity", "claude", "claude-code", "codex", "copilot", "github-copilot", "opencode", "gemini":
		return true
	default:
		return false
	}
}

func (s *Server) handleAgentProviderLoginWS(w http.ResponseWriter, r *http.Request) {
	if !s.checkWSOrigin(w, r) {
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	if !s.authorizePTY(w, r, p) {
		return
	}
	agentID := r.PathValue("id")
	provider := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("provider")))
	if !isAllowedLoginProvider(provider) {
		writeError(w, http.StatusBadRequest, "unsupported provider for interactive CLI login")
		return
	}
	ag, err := s.sec.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if ag.Status == "revoked" {
		writeError(w, http.StatusForbidden, "agent certificate has been revoked")
		return
	}
	workDir := strings.TrimSpace(r.URL.Query().Get("work_dir"))
	s.bridgeTerminalWS(w, r, p, terminalBridgeConfig{
		AgentID: ag.ID,
		Persist: false,
		OpenParams: hub.TerminalOpenParams{
			WorktreePath: workDir,
			Mode:         "provider_login",
			Provider:     provider,
			Cols:         120,
			Rows:         26,
		},
		AuditAction:  "provider.login",
		AuditResType: "agent",
		AuditResID:   ag.ID,
		AuditMeta: map[string]any{
			"agent_id": ag.ID,
			"work_dir": workDir,
			"provider": provider,
		},
	})
}

func (s *Server) bridgeTerminalWS(w http.ResponseWriter, r *http.Request, p auth.Principal, cfg terminalBridgeConfig) {
	userID := p.User.ID
	agentID := cfg.AgentID
	openParams := cfg.OpenParams
	ctx, stop := context.WithCancel(r.Context())
	defer stop()

	clientIP := s.clientIP(r)
	isReattach := cfg.TerminalID != ""
	termID := cfg.TerminalID
	if !isReattach {
		termID = uuid.NewString()
	}
	openParams.TerminalID = termID

	fullMeta := make(map[string]any, len(cfg.AuditMeta)+4)
	for k, v := range cfg.AuditMeta {
		fullMeta[k] = v
	}
	fullMeta["agent_id"] = agentID
	fullMeta["work_dir"] = openParams.WorktreePath
	fullMeta["terminal_id"] = termID

	idleTimeout := s.auth.PTYIdleTimeout()
	closeAction := "terminal.close"
	if cfg.AuditAction == "provider.login" {
		closeAction = "provider.login.end"
	}

	var (
		outCh     chan hub.TerminalStreamMsg
		sub       *hub.TerminalSub
		replaySeq uint64
	)

	if isReattach {
		var summary hub.TerminalSessionSummary
		var attachErr error
		outCh, sub, summary, attachErr = s.hub.Terminals().AttachSession(
			userID,
			agentID,
			cfg.WorkspaceID,
			p.SessionID,
			termID,
			openParams.Cols,
			openParams.Rows,
			stop,
		)
		if attachErr != nil {
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "session not found")
			code := "session_not_found"
			if errors.Is(attachErr, hub.ErrTerminalTargetMismatch) {
				code = "target_mismatch"
			}
			_ = wsjson.Write(r.Context(), conn, hub.TerminalStreamMsg{
				Type:       "error",
				TerminalID: termID,
				Code:       code,
				Error:      attachErr.Error(),
			})
			return
		}
		if summary.WorkDir != "" && fullMeta["work_dir"] == "" {
			fullMeta["work_dir"] = summary.WorkDir
		}

		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			s.hub.Terminals().DetachSub(userID, termID, sub)
			return
		}
		conn.SetReadLimit(1 << 20)
		defer conn.Close(websocket.StatusNormalClosure, "closed")

		attachCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		var attachRes hub.TerminalAttachResult
		err = s.rpc.Call(attachCtx, userID, agentID, "terminal.attach", hub.TerminalAttachParams{
			TerminalID: termID,
			AfterSeq:   cfg.AfterSeq,
			Cols:       openParams.Cols,
			Rows:       openParams.Rows,
		}, &attachRes)
		cancel()
		if err != nil {
			s.hub.Terminals().TerminateSession(userID, termID, "attach_failed")
			_ = wsjson.Write(r.Context(), conn, hub.TerminalStreamMsg{
				Type:       "error",
				TerminalID: termID,
				Code:       "session_not_found",
				Error:      err.Error(),
			})
			return
		}

		replaySeq = attachRes.Seq
		if attachRes.WorkDir != "" {
			fullMeta["work_dir"] = attachRes.WorkDir
		}
		s.recordAudit(r.Context(), userID, "user", "terminal.attach", cfg.AuditResType, cfg.AuditResID, clientIP, fullMeta)
		slog.Info("audit: pty session reattached",
			"action", "terminal.attach",
			"user_id", userID,
			"agent_id", agentID,
			"work_dir", fullMeta["work_dir"],
			"terminal_id", termID,
			"after_seq", cfg.AfterSeq,
			"replay_seq", attachRes.Seq,
			"ip", clientIP,
		)

		readyMsg := hub.TerminalStreamMsg{
			Type:       "ready",
			TerminalID: termID,
			WorkDir:    attachRes.WorkDir,
			Cols:       attachRes.Cols,
			Rows:       attachRes.Rows,
			Reattached: true,
			ReplayB64:  attachRes.ReplayB64,
			Seq:        attachRes.Seq,
			Truncated:  attachRes.Truncated,
		}
		if werr := wsjson.Write(r.Context(), conn, readyMsg); werr != nil {
			s.hub.Terminals().DetachSub(userID, termID, sub)
			return
		}
		s.hub.Events().Publish(userID, "terminal.updated", map[string]any{
			"terminal_id":  termID,
			"agent_id":     agentID,
			"workspace_id": cfg.WorkspaceID,
			"attached":     true,
		})

		s.runTerminalBridgeLoops(ctx, stop, conn, p, cfg, termID, sub, outCh, replaySeq, clientIP, fullMeta)
		return
	}

	// New terminal open path
	onTerminate := func(reason string) {
		if reason != "process_exited" && reason != "agent disconnected" && reason != "agent certificate revoked" {
			cctx, ccancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = s.rpc.Call(cctx, userID, agentID, "terminal.close", hub.TerminalCloseParams{TerminalID: termID}, nil)
			ccancel()
		}
		closeMeta := make(map[string]any, len(fullMeta)+1)
		for k, v := range fullMeta {
			closeMeta[k] = v
		}
		if reason != "" {
			closeMeta["reason"] = reason
		}
		if reason == "idle_timeout" {
			slog.Warn("security: pty session closed due to idle timeout",
				"user_id", userID,
				"agent_id", agentID,
				"terminal_id", termID,
				"ip", clientIP,
			)
		}
		s.recordAudit(context.Background(), userID, "user", closeAction, cfg.AuditResType, cfg.AuditResID, clientIP, closeMeta)
		slog.Info("audit: pty session ended",
			"action", closeAction,
			"user_id", userID,
			"agent_id", agentID,
			"work_dir", openParams.WorktreePath,
			"terminal_id", termID,
			"reason", reason,
			"ip", clientIP,
		)
		if cfg.Persist {
			s.hub.Events().Publish(userID, "terminal.closed", map[string]any{
				"terminal_id":  termID,
				"agent_id":     agentID,
				"workspace_id": cfg.WorkspaceID,
				"reason":       reason,
			})
		}
	}

	var limitErr error
	outCh, sub, limitErr = s.hub.Terminals().OpenSession(hub.TerminalSessionOptions{
		UserID:        userID,
		AgentID:       agentID,
		WorkspaceID:   cfg.WorkspaceID,
		WorkDir:       openParams.WorktreePath,
		Label:         cfg.Label,
		AuthSessionID: p.SessionID,
		TerminalID:    termID,
		Cols:          openParams.Cols,
		Rows:          openParams.Rows,
		Persistent:    cfg.Persist,
		MaxPerUser:    s.auth.MaxPTYsPerUser(),
		IdleTimeout:   idleTimeout,
		Cancel:        stop,
		OnTerminate:   onTerminate,
	})
	if limitErr != nil {
		writeError(w, http.StatusTooManyRequests, limitErr.Error())
		return
	}

	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		s.hub.Terminals().AbortOpen(userID, termID)
		return
	}
	conn.SetReadLimit(1 << 20)
	defer conn.Close(websocket.StatusNormalClosure, "closed")

	openCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	err = s.rpc.Call(openCtx, userID, agentID, "terminal.open", openParams, nil)
	cancel()
	if err != nil {
		s.hub.Terminals().AbortOpen(userID, termID)
		_ = wsjson.Write(r.Context(), conn, hub.TerminalStreamMsg{
			Type:  "error",
			Error: err.Error(),
		})
		return
	}

	s.recordAudit(r.Context(), userID, "user", cfg.AuditAction, cfg.AuditResType, cfg.AuditResID, clientIP, fullMeta)
	slog.Info("audit: pty session started",
		"action", cfg.AuditAction,
		"user_id", userID,
		"agent_id", agentID,
		"work_dir", openParams.WorktreePath,
		"terminal_id", termID,
		"persistent", cfg.Persist,
		"ip", clientIP,
	)

	if cfg.Persist {
		readyMsg := hub.TerminalStreamMsg{
			Type:       "ready",
			TerminalID: termID,
			WorkDir:    openParams.WorktreePath,
			Cols:       openParams.Cols,
			Rows:       openParams.Rows,
			Reattached: false,
			Seq:        0,
		}
		if werr := wsjson.Write(r.Context(), conn, readyMsg); werr != nil {
			s.hub.Terminals().TerminateSession(userID, termID, "client_closed")
			return
		}
		s.hub.Events().Publish(userID, "terminal.opened", map[string]any{
			"terminal_id":  termID,
			"agent_id":     agentID,
			"workspace_id": cfg.WorkspaceID,
			"work_dir":     openParams.WorktreePath,
			"label":        cfg.Label,
		})
	}

	s.runTerminalBridgeLoops(ctx, stop, conn, p, cfg, termID, sub, outCh, 0, clientIP, fullMeta)
}

func (s *Server) runTerminalBridgeLoops(
	ctx context.Context,
	stop context.CancelFunc,
	conn *websocket.Conn,
	p auth.Principal,
	cfg terminalBridgeConfig,
	termID string,
	sub *hub.TerminalSub,
	outCh chan hub.TerminalStreamMsg,
	replaySeq uint64,
	clientIP string,
	fullMeta map[string]any,
) {
	userID := p.User.ID
	agentID := cfg.AgentID
	var explicitClose atomic.Bool
	writerDone := make(chan struct{})

	defer func() {
		stop()
		<-writerDone
		if !cfg.Persist || explicitClose.Load() {
			s.hub.Terminals().TerminateSession(userID, termID, "client_closed")
			return
		}
		if s.hub.Terminals().DetachSub(userID, termID, sub) {
			s.recordAudit(context.Background(), userID, "user", "terminal.detach", cfg.AuditResType, cfg.AuditResID, clientIP, fullMeta)
			slog.Info("audit: pty session detached",
				"action", "terminal.detach",
				"user_id", userID,
				"agent_id", agentID,
				"work_dir", fullMeta["work_dir"],
				"terminal_id", termID,
				"ip", clientIP,
			)
			s.hub.Events().Publish(userID, "terminal.updated", map[string]any{
				"terminal_id":  termID,
				"agent_id":     agentID,
				"workspace_id": cfg.WorkspaceID,
				"attached":     false,
			})
		}
	}()

	// Stream PTY output from agent -> browser
	go func() {
		defer close(writerDone)
		flushFinal := func() {
			for {
				select {
				case msg := <-outCh:
					if msg.Type == "detached" || msg.Closed {
						wctx, wcancel := context.WithTimeout(context.Background(), 2*time.Second)
						_ = wsjson.Write(wctx, conn, msg)
						wcancel()
						return
					}
				default:
					return
				}
			}
		}
		for {
			select {
			case <-ctx.Done():
				flushFinal()
				return
			case msg := <-outCh:
				if replaySeq > 0 && msg.Seq > 0 && msg.Seq <= replaySeq && !msg.Closed && msg.Type == "" {
					continue
				}
				wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
				err := wsjson.Write(wctx, conn, msg)
				wcancel()
				if err != nil || msg.Closed || msg.Type == "detached" {
					stop()
					return
				}
			}
		}
	}()

	// Read keystrokes, resize & explicit close events from browser -> agent
	for {
		var in struct {
			Type    string `json:"type"` // input, resize, close
			Data    string `json:"data"`
			DataB64 string `json:"data_b64"`
			Cols    uint16 `json:"cols"`
			Rows    uint16 `json:"rows"`
		}
		if err := wsjson.Read(ctx, conn, &in); err != nil {
			return
		}
		switch in.Type {
		case "close":
			explicitClose.Store(true)
			return
		case "resize":
			if in.Cols > 0 && in.Rows > 0 {
				s.hub.Terminals().UpdateSize(userID, termID, in.Cols, in.Rows)
				rctx, rcancel := context.WithTimeout(ctx, 5*time.Second)
				_ = s.rpc.Call(rctx, userID, agentID, "terminal.resize", hub.TerminalResizeParams{
					TerminalID: termID,
					Cols:       in.Cols,
					Rows:       in.Rows,
				}, nil)
				rcancel()
			}
		default:
			b64 := in.DataB64
			if b64 == "" && in.Data != "" {
				b64 = base64.StdEncoding.EncodeToString([]byte(in.Data))
			}
			if b64 != "" {
				s.hub.Terminals().Touch(userID, termID)
				ictx, icancel := context.WithTimeout(ctx, 5*time.Second)
				_ = s.rpc.Call(ictx, userID, agentID, "terminal.input", hub.TerminalInputParams{
					TerminalID: termID,
					DataB64:    b64,
				}, nil)
				icancel()
			}
		}
	}
}
