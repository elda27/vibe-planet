package api

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/store"
)

// Local CLI Conversation History Discovery (proxied over mTLS/PoP to owning user's online agents)

type localHistorySessionItem struct {
	hub.LocalHistorySession
	AgentID   string `json:"agent_id"`
	AgentName string `json:"agent_name"`
}

func (s *Server) handleListLocalHistory(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agents, err := s.store.ListAgents(r.Context(), p.User.ID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	filterAgentID := strings.TrimSpace(r.URL.Query().Get("agent_id"))
	filterProvider := strings.TrimSpace(r.URL.Query().Get("provider"))
	limit := 60
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}

	var targets []store.Agent
	for _, a := range agents {
		if filterAgentID != "" && a.ID != filterAgentID {
			continue
		}
		if a.Status == "revoked" {
			continue
		}
		if s.hub.IsOnline(p.User.ID, a.ID) {
			targets = append(targets, a)
		}
	}

	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		items   = make([]localHistorySessionItem, 0)
		errMsgs = make([]string, 0)
	)
	for _, ag := range targets {
		wg.Add(1)
		go func(agent store.Agent) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			defer cancel()
			var res []hub.LocalHistorySession
			if err := s.hub.Call(ctx, p.User.ID, agent.ID, "history.list", hub.ListLocalHistoryParams{
				Limit:    limit,
				Provider: filterProvider,
			}, &res); err != nil {
				mu.Lock()
				errMsgs = append(errMsgs, fmt.Sprintf("%s: %v", agent.Name, err))
				mu.Unlock()
				return
			}
			mu.Lock()
			for _, sess := range res {
				items = append(items, localHistorySessionItem{
					LocalHistorySession: sess,
					AgentID:             agent.ID,
					AgentName:           agent.Name,
				})
			}
			mu.Unlock()
		}(ag)
	}
	wg.Wait()

	sort.Slice(items, func(i, j int) bool {
		return items[i].UpdatedAt > items[j].UpdatedAt
	})
	if len(items) > limit {
		items = items[:limit]
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"sessions":       items,
		"agents_queried": len(targets),
		"errors":         errMsgs,
	})
}

func (s *Server) handleGetLocalHistorySession(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	sessionID := strings.TrimSpace(r.URL.Query().Get("session_id"))
	if sessionID == "" {
		writeError(w, http.StatusBadRequest, "session_id query parameter is required")
		return
	}
	ag, err := s.store.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	ifNoneMatch := strings.TrimSpace(r.URL.Query().Get("version"))
	if ifNoneMatch == "" {
		ifNoneMatch = strings.TrimSpace(r.Header.Get("If-None-Match"))
	}
	var detail hub.LocalHistoryDetail
	if err := s.hub.Call(ctx, p.User.ID, ag.ID, "history.get", hub.GetLocalHistoryParams{
		SessionID:   sessionID,
		MaxEvents:   500,
		IfNoneMatch: ifNoneMatch,
	}, &detail); err != nil {
		handleStoreErr(w, err)
		return
	}

	if detail.NotModified {
		writeJSON(w, http.StatusOK, map[string]any{
			"not_modified": true,
			"version":      detail.Version,
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"session": localHistorySessionItem{
			LocalHistorySession: detail.Session,
			AgentID:             ag.ID,
			AgentName:           ag.Name,
		},
		"events":  detail.Events,
		"version": detail.Version,
	})
}
