package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/elda27/vibe-planet/internal/auth"
)

// Real-time Browser Event WebSocket (strictly isolated per user)

func (s *Server) checkWSOrigin(w http.ResponseWriter, r *http.Request) bool {
	if !s.auth.ValidSameOrigin(r) {
		slog.Warn("security: cross-origin websocket rejected",
			"path", r.URL.Path,
			"ip", s.clientIP(r),
			"origin", r.Header.Get("Origin"),
			"sec_fetch_site", r.Header.Get("Sec-Fetch-Site"),
		)
		writeError(w, http.StatusForbidden, "cross-origin websocket blocked")
		return false
	}
	return true
}

func (s *Server) handleUserEventsWS(w http.ResponseWriter, r *http.Request) {
	if !s.checkWSOrigin(w, r) {
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close(websocket.StatusNormalClosure, "bye")

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	ch, unsub := s.hub.Events().SubscribeSession(p.User.ID, p.SessionID, cancel)
	defer unsub()

	// Read loop in background so ping/pong/close frames are processed and disconnects cancel ctx immediately
	go func() {
		defer cancel()
		for {
			if _, _, err := ws.Read(ctx); err != nil {
				return
			}
		}
	}()

	pingTicker := time.NewTicker(25 * time.Second)
	defer pingTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-pingTicker.C:
			pctx, pcancel := context.WithTimeout(ctx, 10*time.Second)
			err := ws.Ping(pctx)
			pcancel()
			if err != nil {
				return
			}
		case ev := <-ch:
			wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
			err := wsjson.Write(wctx, ws, ev)
			wcancel()
			if err != nil {
				return
			}
		}
	}
}
