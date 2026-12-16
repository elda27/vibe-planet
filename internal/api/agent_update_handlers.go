package api

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/elda27/vibe-planet/internal/agentdist"
	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/store"
	"github.com/elda27/vibe-planet/internal/version"
)

const (
	publicAgentDownloadRateLimit      = 15
	publicAgentDownloadRateWindow     = time.Minute
	maxConcurrentPublicAgentDownloads = 8
)

func (s *Server) signRelease(rel agentdist.Release) (string, error) {
	cacheKey := fmt.Sprintf("%s|%s|%s|%s|%d", rel.OS, rel.Arch, rel.Version, rel.SHA256, rel.Size)
	s.releaseSigMu.Lock()
	if sigB64, ok := s.releaseSigCache[cacheKey]; ok {
		s.releaseSigMu.Unlock()
		return sigB64, nil
	}
	s.releaseSigMu.Unlock()

	sig, err := s.ca.SignAgentRelease(rel.OS, rel.Arch, rel.Version, rel.SHA256, rel.Size)
	if err != nil {
		return "", err
	}
	sigB64 := base64.StdEncoding.EncodeToString(sig)

	s.releaseSigMu.Lock()
	if s.releaseSigCache == nil {
		s.releaseSigCache = make(map[string]string)
	}
	// Bound cache size in case binaries are swapped repeatedly at runtime.
	if len(s.releaseSigCache) >= 64 {
		clear(s.releaseSigCache)
	}
	s.releaseSigCache[cacheKey] = sigB64
	s.releaseSigMu.Unlock()
	return sigB64, nil
}

func releaseDownloadPath(goos, goarch string) string {
	q := url.Values{}
	q.Set("os", goos)
	q.Set("arch", goarch)
	return "/api/v1/agent/releases/download?" + q.Encode()
}

// handleAgentReleaseLatest returns signed release metadata for an authenticated agent's platform.
func (s *Server) handleAgentReleaseLatest(w http.ResponseWriter, r *http.Request) {
	if !s.auth.AllowAttempt("agent-release-meta:"+s.clientIP(r), 60, time.Minute) {
		writeError(w, http.StatusTooManyRequests, "rate limit exceeded")
		return
	}
	if _, _, ok := s.authenticateAgentRequest(r); !ok {
		writeError(w, http.StatusUnauthorized, "valid mTLS client certificate or PoP ticket required")
		return
	}
	goos := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("os")))
	goarch := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("arch")))
	rel, err := s.releases.Get(goos, goarch)
	if err != nil {
		if errors.Is(err, agentdist.ErrInvalidPlatform) {
			writeError(w, http.StatusBadRequest, "invalid os or arch parameter")
			return
		}
		writeError(w, http.StatusNotFound, fmt.Sprintf("no agent binary available for %s/%s", goos, goarch))
		return
	}
	sigB64, err := s.signRelease(rel)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to sign release metadata")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"os":            rel.OS,
		"arch":          rel.Arch,
		"version":       rel.Version,
		"sha256":        rel.SHA256,
		"size":          rel.Size,
		"filename":      rel.Filename,
		"signature_b64": sigB64,
		"download_path": releaseDownloadPath(rel.OS, rel.Arch),
	})
}

// handleAgentReleaseDownload streams the signed agent binary to an authenticated agent (mTLS or PoP).
func (s *Server) handleAgentReleaseDownload(w http.ResponseWriter, r *http.Request) {
	if !s.auth.AllowAttempt("agent-release-dl:"+s.clientIP(r), 30, time.Minute) {
		writeError(w, http.StatusTooManyRequests, "rate limit exceeded")
		return
	}
	if _, _, ok := s.authenticateAgentRequest(r); !ok {
		writeError(w, http.StatusUnauthorized, "valid mTLS client certificate or PoP ticket required")
		return
	}
	goos := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("os")))
	goarch := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("arch")))
	s.serveAgentBinary(w, r, goos, goarch)
}

// handleListAgentReleases lists all agent binaries hosted on this server for the Web UI.
func (s *Server) handleListAgentReleases(w http.ResponseWriter, r *http.Request) {
	releases := s.releases.List()
	writeJSON(w, http.StatusOK, map[string]any{
		"server_version": version.DisplayVersion(),
		"releases":       releases,
	})
}

// handlePublicDownloadAgentRelease allows unauthenticated download of a hosted agent binary
// (e.g. via the public agent relay URL for initial setup) with per-IP rate limiting and a
// global concurrency cap to protect origin bandwidth and memory.
func (s *Server) handlePublicDownloadAgentRelease(w http.ResponseWriter, r *http.Request) {
	if s.auth != nil && !s.auth.AllowAttempt("public-agent-dl:"+s.clientIP(r), publicAgentDownloadRateLimit, publicAgentDownloadRateWindow) {
		w.Header().Set("Retry-After", "60")
		writeError(w, http.StatusTooManyRequests, "rate limit exceeded")
		return
	}
	if s.publicDownloadSem != nil {
		select {
		case s.publicDownloadSem <- struct{}{}:
			defer func() { <-s.publicDownloadSem }()
		default:
			w.Header().Set("Retry-After", "5")
			writeError(w, http.StatusServiceUnavailable, "too many concurrent downloads; please retry shortly")
			return
		}
	}
	goos := strings.ToLower(strings.TrimSpace(r.PathValue("os")))
	goarch := strings.ToLower(strings.TrimSpace(r.PathValue("arch")))
	s.serveAgentBinary(w, r, goos, goarch)
}

func (s *Server) serveAgentBinary(w http.ResponseWriter, r *http.Request, goos, goarch string) {
	rel, err := s.releases.Get(goos, goarch)
	if err != nil {
		if errors.Is(err, agentdist.ErrInvalidPlatform) {
			writeError(w, http.StatusBadRequest, "invalid os or arch parameter")
			return
		}
		writeError(w, http.StatusNotFound, fmt.Sprintf("no agent binary available for %s/%s", goos, goarch))
		return
	}
	sigB64, err := s.signRelease(rel)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to sign release metadata")
		return
	}
	f, err := os.Open(rel.FilePath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to open agent binary")
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, rel.Filename))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("ETag", fmt.Sprintf(`"%s"`, rel.SHA256))
	w.Header().Set("X-Agent-Version", rel.Version)
	w.Header().Set("X-Agent-SHA256", rel.SHA256)
	w.Header().Set("X-Agent-Signature-B64", sigB64)
	http.ServeContent(w, r, rel.Filename, rel.ModTime, f)
}

// handleUpdateAgent pushes a server-hosted agent binary update to a single online agent.
func (s *Server) handleUpdateAgent(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	var req struct {
		Force bool `json:"force"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	ag, err := s.store.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if ag.Status == "revoked" {
		writeError(w, http.StatusConflict, "cannot update a revoked agent")
		return
	}
	if !s.hub.IsOnline(p.User.ID, agentID) {
		writeError(w, http.StatusBadGateway, "target agent is offline")
		return
	}
	res, statusCode, err := s.triggerSingleAgentUpdate(r.Context(), p.User.ID, ag, req.Force, s.clientIP(r))
	if err != nil {
		writeError(w, statusCode, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"agent_id":           ag.ID,
		"agent_name":         ag.Name,
		"updated":            res.Updated,
		"already_up_to_date": res.AlreadyUpToDate,
		"restarting":         res.Restarting,
		"previous_version":   res.PreviousVersion,
		"new_version":        res.NewVersion,
		"previous_sha256":    res.PreviousSHA256,
		"new_sha256":         res.NewSHA256,
	})
}

// handleUpdateAllAgents updates all online agents belonging to the user that have an update available.
func (s *Server) handleUpdateAllAgents(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	var req struct {
		Force bool `json:"force"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	agents, err := s.store.ListAgents(r.Context(), p.User.ID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	type itemResult struct {
		AgentID   string `json:"agent_id"`
		AgentName string `json:"agent_name"`
		Status    string `json:"status"` // "updated", "up_to_date", "skipped", "failed"
		Version   string `json:"version,omitempty"`
		Error     string `json:"error,omitempty"`
	}

	results := make([]itemResult, 0, len(agents))
	var targets []store.Agent
	for _, ag := range agents {
		if ag.Status == "revoked" || !s.hub.IsOnline(p.User.ID, ag.ID) {
			continue
		}
		rel, err := s.releases.Get(ag.OS, ag.Arch)
		if err != nil {
			results = append(results, itemResult{
				AgentID:   ag.ID,
				AgentName: ag.Name,
				Status:    "skipped",
				Error:     fmt.Sprintf("no server binary for %s/%s", ag.OS, ag.Arch),
			})
			continue
		}
		if !req.Force && ag.BinarySHA256 != "" && strings.EqualFold(ag.BinarySHA256, rel.SHA256) {
			results = append(results, itemResult{
				AgentID:   ag.ID,
				AgentName: ag.Name,
				Status:    "up_to_date",
				Version:   rel.Version,
			})
			continue
		}
		targets = append(targets, ag)
	}

	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	clientIP := s.clientIP(r)

	for _, ag := range targets {
		wg.Add(1)
		sem <- struct{}{}
		go func(target store.Agent) {
			defer wg.Done()
			defer func() { <-sem }()
			res, _, uerr := s.triggerSingleAgentUpdate(r.Context(), p.User.ID, target, req.Force, clientIP)
			mu.Lock()
			defer mu.Unlock()
			if uerr != nil {
				results = append(results, itemResult{
					AgentID:   target.ID,
					AgentName: target.Name,
					Status:    "failed",
					Error:     uerr.Error(),
				})
				return
			}
			st := "updated"
			if res.AlreadyUpToDate {
				st = "up_to_date"
			}
			results = append(results, itemResult{
				AgentID:   target.ID,
				AgentName: target.Name,
				Status:    st,
				Version:   res.NewVersion,
			})
		}(ag)
	}
	wg.Wait()

	updatedCount := 0
	failedCount := 0
	for _, item := range results {
		if item.Status == "updated" {
			updatedCount++
		} else if item.Status == "failed" {
			failedCount++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"results":       results,
		"updated_count": updatedCount,
		"failed_count":  failedCount,
	})
}

func (s *Server) triggerSingleAgentUpdate(parentCtx context.Context, userID string, ag store.Agent, force bool, clientIP string) (hub.AgentUpdateResult, int, error) {
	rel, err := s.releases.Get(ag.OS, ag.Arch)
	if err != nil {
		if errors.Is(err, agentdist.ErrInvalidPlatform) {
			return hub.AgentUpdateResult{}, http.StatusBadRequest, fmt.Errorf("agent platform %s/%s is unknown; reconnect agent first", ag.OS, ag.Arch)
		}
		return hub.AgentUpdateResult{}, http.StatusNotFound, fmt.Errorf("no agent binary hosted on server for %s/%s", ag.OS, ag.Arch)
	}
	sigB64, err := s.signRelease(rel)
	if err != nil {
		return hub.AgentUpdateResult{}, http.StatusInternalServerError, errors.New("failed to sign agent release")
	}

	s.hub.Events().Publish(userID, "agent.updating", map[string]any{
		"agent_id":       ag.ID,
		"target_version": rel.Version,
		"target_sha256":  rel.SHA256,
	})

	rpcCtx, cancel := context.WithTimeout(parentCtx, 2*time.Minute)
	defer cancel()

	var res hub.AgentUpdateResult
	err = s.hub.Call(rpcCtx, userID, ag.ID, "agent.update", hub.AgentUpdateParams{
		OS:           rel.OS,
		Arch:         rel.Arch,
		Version:      rel.Version,
		SHA256:       rel.SHA256,
		Size:         rel.Size,
		SignatureB64: sigB64,
		DownloadPath: releaseDownloadPath(rel.OS, rel.Arch),
		Force:        force,
	}, &res)
	if err != nil {
		if errors.Is(err, hub.ErrAgentOffline) {
			return hub.AgentUpdateResult{}, http.StatusBadGateway, errors.New("target agent is offline")
		}
		if errors.Is(err, hub.ErrRPCTimeout) {
			return hub.AgentUpdateResult{}, http.StatusGatewayTimeout, errors.New("agent update timed out")
		}
		if strings.Contains(err.Error(), "unknown rpc method: agent.update") {
			return hub.AgentUpdateResult{}, http.StatusConflict, errors.New("this agent binary predates remote self-update; download and replace it once manually to enable one-click updates")
		}
		return hub.AgentUpdateResult{}, http.StatusBadGateway, fmt.Errorf("agent update failed: %w", err)
	}

	s.store.RecordAudit(parentCtx, userID, "user", "agent.update.triggered", "agent", ag.ID, clientIP, map[string]any{
		"previous_version": res.PreviousVersion,
		"new_version":      res.NewVersion,
		"new_sha256":       res.NewSHA256,
		"updated":          res.Updated,
		"force":            force,
	})
	return res, http.StatusOK, nil
}
