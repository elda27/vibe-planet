package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/hub"
)

// Live Agent Runtime Queries (filesystem browse/search, provider models, commands, quota)

func (s *Server) handleBrowseAgentDir(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	ag, err := s.store.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	var res hub.BrowseDirResult
	if err := s.hub.Call(ctx, p.User.ID, ag.ID, "fs.browse", hub.BrowseDirParams{
		Path: r.URL.Query().Get("path"),
	}, &res); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleListAgentModels(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	ag, err := s.resources.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	provider := hub.NormalizeModelProvider(r.URL.Query().Get("provider"))
	if provider == "" {
		provider = "agy"
	}
	if provider == "shell" {
		writeJSON(w, http.StatusOK, hub.ListModelsResult{
			Provider: "shell",
			Models:   []hub.ProviderModel{},
			Source:   "live",
		})
		return
	}

	refresh := r.URL.Query().Get("refresh") == "1" || strings.EqualFold(r.URL.Query().Get("refresh"), "true")
	if ag.Status != "revoked" && s.hub != nil && s.hub.IsOnline(p.User.ID, ag.ID) {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		var res hub.ListModelsResult
		if err := s.hub.Call(ctx, p.User.ID, ag.ID, "models.list", hub.ListModelsParams{
			Provider: provider,
			Refresh:  refresh,
		}, &res); err == nil {
			if res.Provider == "" {
				res.Provider = provider
			}
			if res.Models == nil {
				res.Models = []hub.ProviderModel{}
			}
			writeJSON(w, http.StatusOK, res)
			return
		} else {
			writeJSON(w, http.StatusOK, hub.ListModelsResult{
				Provider: provider,
				Models:   hub.FallbackModelsForProvider(provider),
				Source:   "fallback",
				Warning:  err.Error(),
			})
			return
		}
	}

	writeJSON(w, http.StatusOK, hub.ListModelsResult{
		Provider: provider,
		Models:   hub.FallbackModelsForProvider(provider),
		Source:   "fallback",
	})
}

func (s *Server) handleListAgentCommands(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	ag, err := s.resources.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	provider := hub.NormalizeModelProvider(r.URL.Query().Get("provider"))
	if provider == "" {
		provider = "agy"
	}
	triggers := hub.CommandTriggersForProvider(provider)
	if provider == "shell" {
		writeJSON(w, http.StatusOK, hub.ListCommandsResult{
			Provider: "shell",
			Triggers: triggers,
			Commands: []hub.ProviderCommand{},
			Source:   "live",
		})
		return
	}

	workDir := strings.TrimSpace(r.URL.Query().Get("work_dir"))
	refresh := r.URL.Query().Get("refresh") == "1" || strings.EqualFold(r.URL.Query().Get("refresh"), "true")
	if ag.Status != "revoked" && s.hub != nil && s.hub.IsOnline(p.User.ID, ag.ID) {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		var res hub.ListCommandsResult
		if err := s.hub.Call(ctx, p.User.ID, ag.ID, "commands.list", hub.ListCommandsParams{
			Provider: provider,
			WorkDir:  workDir,
			Refresh:  refresh,
		}, &res); err == nil {
			if res.Provider == "" {
				res.Provider = provider
			}
			if res.Triggers == nil {
				res.Triggers = triggers
			}
			if res.Commands == nil {
				res.Commands = []hub.ProviderCommand{}
			}
			writeJSON(w, http.StatusOK, res)
			return
		} else {
			writeJSON(w, http.StatusOK, hub.ListCommandsResult{
				Provider: provider,
				WorkDir:  workDir,
				Triggers: triggers,
				Commands: hub.FallbackCommandsForProvider(provider),
				Source:   "fallback",
				Warning:  err.Error(),
			})
			return
		}
	}

	writeJSON(w, http.StatusOK, hub.ListCommandsResult{
		Provider: provider,
		WorkDir:  workDir,
		Triggers: triggers,
		Commands: hub.FallbackCommandsForProvider(provider),
		Source:   "fallback",
	})
}

func (s *Server) handleSearchAgentFiles(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	ag, err := s.resources.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if ag.Status == "revoked" || s.hub == nil || !s.hub.IsOnline(p.User.ID, ag.ID) {
		handleStoreErr(w, hub.ErrAgentOffline)
		return
	}

	limit := 40
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		if n, convErr := strconv.Atoi(rawLimit); convErr == nil && n > 0 && n <= 100 {
			limit = n
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	var res hub.SearchFilesResult
	if err := s.hub.Call(ctx, p.User.ID, ag.ID, "files.search", hub.SearchFilesParams{
		WorkDir: strings.TrimSpace(r.URL.Query().Get("work_dir")),
		Query:   strings.TrimSpace(r.URL.Query().Get("q")),
		Limit:   limit,
	}, &res); err != nil {
		handleStoreErr(w, err)
		return
	}
	if res.Entries == nil {
		res.Entries = []hub.FileEntry{}
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleReadAgentFile(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	ag, err := s.resources.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	workDir := strings.TrimSpace(r.URL.Query().Get("work_dir"))
	filePath := strings.TrimSpace(r.URL.Query().Get("path"))
	if workDir == "" {
		writeError(w, http.StatusBadRequest, "work_dir query parameter is required")
		return
	}
	if filePath == "" {
		writeError(w, http.StatusBadRequest, "path query parameter is required")
		return
	}
	if ag.Status == "revoked" || s.hub == nil || !s.hub.IsOnline(p.User.ID, ag.ID) {
		handleStoreErr(w, hub.ErrAgentOffline)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	var res hub.ReadFileResult
	if err := s.hub.Call(ctx, p.User.ID, ag.ID, "files.read", hub.ReadFileParams{
		WorktreePath: workDir,
		FilePath:     filePath,
	}, &res); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGetAgentQuota(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	agentID := r.PathValue("id")
	ag, err := s.resources.GetAgent(r.Context(), p.User.ID, agentID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}

	provider := hub.NormalizeQuotaProvider(r.URL.Query().Get("provider"))
	if provider == "" {
		provider = "agy"
	}
	if !hub.SupportsQuotaProvider(provider) {
		writeJSON(w, http.StatusOK, hub.ProviderQuotaResult{
			Provider:  provider,
			Supported: false,
			Available: false,
			Source:    "unsupported",
			Groups:    []hub.QuotaGroup{},
		})
		return
	}

	refresh := r.URL.Query().Get("refresh") == "1" || strings.EqualFold(r.URL.Query().Get("refresh"), "true")
	if ag.Status != "revoked" && s.hub != nil && s.hub.IsOnline(p.User.ID, ag.ID) {
		ctx, cancel := context.WithTimeout(r.Context(), 28*time.Second)
		defer cancel()
		var res hub.ProviderQuotaResult
		if err := s.hub.Call(ctx, p.User.ID, ag.ID, "quota.get", hub.GetQuotaParams{
			Provider: provider,
			Refresh:  refresh,
		}, &res); err == nil {
			if res.Provider == "" {
				res.Provider = provider
			}
			res.Supported = true
			if res.Groups == nil {
				res.Groups = []hub.QuotaGroup{}
			}
			writeJSON(w, http.StatusOK, res)
			return
		} else {
			writeJSON(w, http.StatusOK, hub.ProviderQuotaResult{
				Provider:  provider,
				Supported: true,
				Available: false,
				Source:    "error",
				Groups:    []hub.QuotaGroup{},
				Warning:   err.Error(),
			})
			return
		}
	}

	writeJSON(w, http.StatusOK, hub.ProviderQuotaResult{
		Provider:  provider,
		Supported: true,
		Available: false,
		Source:    "offline",
		Groups:    []hub.QuotaGroup{},
	})
}
