package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/elda27/vibe-planet/internal/hub"
)

const modelCacheTTL = 5 * time.Minute

type cachedModelsEntry struct {
	result    hub.ListModelsResult
	fetchedAt time.Time
}

type providerModelCache struct {
	mu      sync.Mutex
	entries map[string]cachedModelsEntry
}

func newProviderModelCache() *providerModelCache {
	return &providerModelCache{entries: make(map[string]cachedModelsEntry)}
}

func cloneProviderModels(models []hub.ProviderModel) []hub.ProviderModel {
	if len(models) == 0 {
		return []hub.ProviderModel{}
	}
	out := make([]hub.ProviderModel, len(models))
	for i, m := range models {
		cp := m
		if len(m.SupportedEfforts) > 0 {
			cp.SupportedEfforts = append([]string(nil), m.SupportedEfforts...)
		}
		out[i] = cp
	}
	return out
}

func (c *providerModelCache) get(provider string) (hub.ListModelsResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ent, ok := c.entries[provider]
	if !ok || time.Since(ent.fetchedAt) > modelCacheTTL {
		return hub.ListModelsResult{}, false
	}
	res := ent.result
	res.Models = cloneProviderModels(ent.result.Models)
	return res, true
}

func (c *providerModelCache) set(provider string, res hub.ListModelsResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cp := res
	cp.Models = cloneProviderModels(res.Models)
	c.entries[provider] = cachedModelsEntry{
		result:    cp,
		fetchedAt: time.Now(),
	}
}

func (d *Daemon) ListModels(ctx context.Context, p hub.ListModelsParams) (hub.ListModelsResult, error) {
	provider := hub.NormalizeModelProvider(p.Provider)
	if provider == "" || provider == "shell" {
		return hub.ListModelsResult{
			Provider: provider,
			Models:   []hub.ProviderModel{},
			Source:   "live",
		}, nil
	}

	if d.modelsCache != nil && !p.Refresh {
		if cached, ok := d.modelsCache.get(provider); ok {
			return cached, nil
		}
	}

	discoverCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	var (
		models []hub.ProviderModel
		source = "live"
		err    error
	)

	switch provider {
	case "agy":
		models, err = discoverAgyModels(discoverCtx)
	case "codex":
		models, err = discoverCodexModels(discoverCtx)
		if err != nil || len(models) == 0 {
			if home, herr := os.UserHomeDir(); herr == nil && home != "" {
				if cached, cerr := parseCodexModelsCacheFile(filepath.Join(home, ".codex", "models_cache.json")); cerr == nil && len(cached) > 0 {
					models = cached
					source = "cache"
					err = nil
				}
			}
		}
	case "claude":
		models, err = discoverClaudeModels(discoverCtx)
	case "copilot":
		models, err = discoverCopilotModels(discoverCtx)
	case "opencode":
		models, err = discoverOpenCodeModels(discoverCtx)
	default:
		models = hub.FallbackModelsForProvider(provider)
		source = "fallback"
	}

	if err != nil || len(models) == 0 {
		fb := hub.FallbackModelsForProvider(provider)
		res := hub.ListModelsResult{
			Provider: provider,
			Models:   fb,
			Source:   "fallback",
		}
		if err != nil {
			res.Warning = err.Error()
		}
		return res, nil
	}

	res := hub.ListModelsResult{
		Provider: provider,
		Models:   models,
		Source:   source,
	}
	if d.modelsCache != nil {
		d.modelsCache.set(provider, res)
	}
	return res, nil
}

var (
	ansiEscapeRe     = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]`)
	multiSpaceRe     = regexp.MustCompile(`\s{2,}`)
)

func stripTerminalNoise(s string) string {
	s = ansiEscapeRe.ReplaceAllString(s, "")
	if idx := strings.LastIndexByte(s, '\r'); idx >= 0 {
		s = s[idx+1:]
	}
	return strings.TrimSpace(s)
}

func pickDefaultEffort(efforts []string, fallbackFirst string) string {
	for _, pref := range []string{"high", "medium"} {
		for _, e := range efforts {
			if e == pref {
				return pref
			}
		}
	}
	if fallbackFirst != "" {
		return fallbackFirst
	}
	if len(efforts) > 0 {
		return efforts[0]
	}
	return ""
}

func parseAgyModelsOutput(raw string) []hub.ProviderModel {
	type agyGroup struct {
		model        hub.ProviderModel
		firstEffort  string
		seenEfforts  map[string]bool
	}
	order := make([]string, 0)
	groups := make(map[string]*agyGroup)
	seenRaw := make(map[string]bool)

	for _, rawLine := range strings.Split(raw, "\n") {
		line := stripTerminalNoise(rawLine)
		if line == "" {
			continue
		}
		var id, name string
		if tabIdx := strings.IndexByte(line, '\t'); tabIdx > 0 {
			id = strings.TrimSpace(line[:tabIdx])
			name = strings.TrimSpace(line[tabIdx+1:])
		} else if loc := multiSpaceRe.FindStringIndex(line); loc != nil {
			id = strings.TrimSpace(line[:loc[0]])
			name = strings.TrimSpace(line[loc[1]:])
		} else {
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			id = fields[0]
			if len(fields) > 1 {
				name = strings.Join(fields[1:], " ")
			}
		}
		safeID := sanitizeModelName(id)
		if safeID == "" || seenRaw[safeID] {
			continue
		}
		seenRaw[safeID] = true

		baseID, effort := hub.SplitAgyModelAndEffort(safeID)
		baseID = sanitizeModelName(baseID)
		if baseID == "" {
			continue
		}
		baseName := hub.StripEffortFromModelName(name)
		if baseName == "" {
			baseName = baseID
		}

		grp, exists := groups[baseID]
		if !exists {
			grp = &agyGroup{
				model: hub.ProviderModel{
					ID:   baseID,
					Name: baseName,
				},
				seenEfforts: make(map[string]bool),
			}
			groups[baseID] = grp
			order = append(order, baseID)
		}
		if effort != "" && !grp.seenEfforts[effort] {
			grp.seenEfforts[effort] = true
			if grp.firstEffort == "" {
				grp.firstEffort = effort
			}
			grp.model.SupportedEfforts = append(grp.model.SupportedEfforts, effort)
		}
	}

	out := make([]hub.ProviderModel, 0, len(order))
	for _, baseID := range order {
		grp := groups[baseID]
		if len(grp.model.SupportedEfforts) > 0 {
			grp.model.SupportedEfforts = hub.SortEfforts(grp.model.SupportedEfforts)
			grp.model.DefaultEffort = pickDefaultEffort(grp.model.SupportedEfforts, grp.firstEffort)
		}
		out = append(out, grp.model)
	}
	return out
}

func discoverAgyModels(ctx context.Context) ([]hub.ProviderModel, error) {
	bin, err := resolveProviderBin("agy")
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, bin, "models")
	cmd.Env = SanitizedEnv("")
	hideSubprocessWindow(cmd)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("agy models: %w", err)
	}
	return parseAgyModelsOutput(stdout.String()), nil
}

func discoverCodexModels(ctx context.Context) ([]hub.ProviderModel, error) {
	bin, err := resolveProviderBin("codex")
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, bin, "app-server")
	cmd.Env = SanitizedEnv("")
	hideSubprocessWindow(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = io.Discard

	if err := cmd.Start(); err != nil {
		return nil, err
	}
	models, runErr := discoverCodexModelsOnIO(ctx, stdout, stdin)
	_ = stdin.Close()
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	_ = cmd.Wait()
	return models, runErr
}

func discoverCodexModelsOnIO(ctx context.Context, r io.Reader, w io.Writer) ([]hub.ProviderModel, error) {
	conn := newJSONRPCConn(r, w, nil, nil)
	if err := conn.Call(ctx, "initialize", map[string]any{
		"clientInfo": map[string]any{
			"name":    "vibe-planet",
			"version": "1.0.0",
		},
	}, nil); err != nil {
		return nil, fmt.Errorf("codex initialize: %w", err)
	}
	if err := conn.Notify("initialized", map[string]any{}); err != nil {
		return nil, fmt.Errorf("codex initialized: %w", err)
	}
	var res struct {
		Data []struct {
			ID                        string `json:"id"`
			Model                     string `json:"model"`
			DisplayName               string `json:"displayName"`
			Description               string `json:"description"`
			Hidden                    bool   `json:"hidden"`
			IsDefault                 bool   `json:"isDefault"`
			DefaultReasoningEffort    string `json:"defaultReasoningEffort"`
			SupportedReasoningEfforts []struct {
				ReasoningEffort string `json:"reasoningEffort"`
				Effort          string `json:"effort"`
			} `json:"supportedReasoningEfforts"`
		} `json:"data"`
	}
	if err := conn.Call(ctx, "model/list", map[string]any{}, &res); err != nil {
		return nil, fmt.Errorf("codex model/list: %w", err)
	}
	out := make([]hub.ProviderModel, 0, len(res.Data))
	seen := make(map[string]bool)
	for _, m := range res.Data {
		if m.Hidden {
			continue
		}
		id := sanitizeModelName(firstNonEmpty(m.ID, m.Model))
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		var efforts []string
		for _, se := range m.SupportedReasoningEfforts {
			if e := sanitizeReasoningEffort(firstNonEmpty(se.ReasoningEffort, se.Effort)); e != "" {
				efforts = append(efforts, e)
			}
		}
		out = append(out, hub.ProviderModel{
			ID:               id,
			Name:             firstNonEmpty(m.DisplayName, id),
			Description:      strings.TrimSpace(m.Description),
			IsDefault:        m.IsDefault,
			SupportedEfforts: hub.SortEfforts(efforts),
			DefaultEffort:    sanitizeReasoningEffort(m.DefaultReasoningEffort),
		})
	}
	return out, nil
}

func parseCodexModelsCacheFile(path string) ([]hub.ProviderModel, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Models []struct {
			Slug                     string `json:"slug"`
			DisplayName              string `json:"display_name"`
			Visibility               string `json:"visibility"`
			Description              string `json:"description"`
			DefaultReasoningLevel    string `json:"default_reasoning_level"`
			SupportedReasoningLevels []struct {
				Effort string `json:"effort"`
			} `json:"supported_reasoning_levels"`
		} `json:"models"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	out := make([]hub.ProviderModel, 0, len(doc.Models))
	seen := make(map[string]bool)
	for _, m := range doc.Models {
		if strings.EqualFold(strings.TrimSpace(m.Visibility), "hide") {
			continue
		}
		id := sanitizeModelName(m.Slug)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		var efforts []string
		for _, se := range m.SupportedReasoningLevels {
			if e := sanitizeReasoningEffort(se.Effort); e != "" {
				efforts = append(efforts, e)
			}
		}
		out = append(out, hub.ProviderModel{
			ID:               id,
			Name:             firstNonEmpty(m.DisplayName, id),
			Description:      strings.TrimSpace(m.Description),
			SupportedEfforts: hub.SortEfforts(efforts),
			DefaultEffort:    sanitizeReasoningEffort(m.DefaultReasoningLevel),
		})
	}
	return out, nil
}

func discoverClaudeModels(ctx context.Context) ([]hub.ProviderModel, error) {
	bin, err := resolveProviderBin("claude")
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, bin,
		"-p",
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose",
	)
	cmd.Env = SanitizedEnv("")
	hideSubprocessWindow(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = io.Discard

	if err := cmd.Start(); err != nil {
		return nil, err
	}
	models, runErr := discoverClaudeModelsOnIO(ctx, stdout, stdin)
	_ = stdin.Close()
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	_ = cmd.Wait()
	return models, runErr
}

func discoverClaudeModelsOnIO(ctx context.Context, r io.Reader, w io.Writer) ([]hub.ProviderModel, error) {
	reqID := "init-models"
	reqBytes, err := json.Marshal(map[string]any{
		"type":       "control_request",
		"request_id": reqID,
		"request": map[string]any{
			"subtype": "initialize",
		},
	})
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(append(reqBytes, '\n')); err != nil {
		return nil, err
	}

	type readResult struct {
		models []hub.ProviderModel
		err    error
	}
	ch := make(chan readResult, 1)
	go func() {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if !strings.HasPrefix(line, "{") {
				continue
			}
			var env struct {
				Type     string `json:"type"`
				Response struct {
					Subtype   string `json:"subtype"`
					RequestID string `json:"request_id"`
					Response  struct {
						Models []struct {
							Value                 string   `json:"value"`
							ResolvedModel         string   `json:"resolvedModel"`
							DisplayName           string   `json:"displayName"`
							Description           string   `json:"description"`
							SupportsEffort        bool     `json:"supportsEffort"`
							SupportedEffortLevels []string `json:"supportedEffortLevels"`
						} `json:"models"`
					} `json:"response"`
				} `json:"response"`
			}
			if json.Unmarshal([]byte(line), &env) != nil {
				continue
			}
			if env.Type != "control_response" || env.Response.RequestID != reqID {
				continue
			}
			var defaultResolved string
			for _, m := range env.Response.Response.Models {
				if strings.EqualFold(strings.TrimSpace(m.Value), "default") {
					defaultResolved = strings.TrimSpace(m.ResolvedModel)
					break
				}
			}
			out := make([]hub.ProviderModel, 0, len(env.Response.Response.Models))
			seen := make(map[string]bool)
			for _, m := range env.Response.Response.Models {
				if strings.EqualFold(strings.TrimSpace(m.Value), "default") {
					continue
				}
				id := sanitizeModelName(firstNonEmpty(m.Value, m.ResolvedModel))
				if id == "" || seen[id] {
					continue
				}
				seen[id] = true
				isDef := defaultResolved != "" && strings.EqualFold(strings.TrimSpace(m.ResolvedModel), defaultResolved)
				var efforts []string
				if m.SupportsEffort || len(m.SupportedEffortLevels) > 0 {
					for _, rawEff := range m.SupportedEffortLevels {
						if e := sanitizeReasoningEffort(rawEff); e != "" {
							efforts = append(efforts, e)
						}
					}
				}
				out = append(out, hub.ProviderModel{
					ID:               id,
					Name:             firstNonEmpty(m.DisplayName, id),
					Description:      strings.TrimSpace(m.Description),
					IsDefault:        isDef,
					SupportedEfforts: hub.SortEfforts(efforts),
				})
			}
			ch <- readResult{models: out}
			return
		}
		if err := sc.Err(); err != nil {
			ch <- readResult{err: err}
			return
		}
		ch <- readResult{err: errors.New("claude initialize ended without model list")}
	}()

	select {
	case res := <-ch:
		return res.models, res.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func parseOpenCodeModelsOutput(raw string) []hub.ProviderModel {
	out := make([]hub.ProviderModel, 0)
	seen := make(map[string]bool)
	for _, rawLine := range strings.Split(raw, "\n") {
		line := stripTerminalNoise(rawLine)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		id := sanitizeModelName(fields[0])
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, hub.ProviderModel{
			ID:   id,
			Name: id,
		})
	}
	return out
}

func discoverOpenCodeModels(ctx context.Context) ([]hub.ProviderModel, error) {
	bin, err := resolveProviderBin("opencode")
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, bin, "models")
	cmd.Env = SanitizedEnv("")
	hideSubprocessWindow(cmd)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("opencode models: %w", err)
	}
	return parseOpenCodeModelsOutput(stdout.String()), nil
}

func discoverCopilotModels(ctx context.Context) ([]hub.ProviderModel, error) {
	bin, err := resolveProviderBin("copilot")
	if err != nil {
		return nil, err
	}

	// Primary: Live discovery via `copilot --acp --stdio` (`session/new` configOptions / availableModels)
	acpModels, acpErr := discoverCopilotModelsViaACP(ctx, bin)
	if acpErr == nil && len(acpModels) > 0 {
		return acpModels, nil
	}

	// Secondary: Parse `--model` choices from `copilot --help`
	helpModels, helpErr := discoverCopilotModelsFromHelp(ctx, bin)
	if helpErr == nil && len(helpModels) > 0 {
		return helpModels, nil
	}

	if acpErr != nil {
		return nil, acpErr
	}
	return nil, helpErr
}

func discoverCopilotModelsViaACP(ctx context.Context, bin string) ([]hub.ProviderModel, error) {
	workDir, _ := os.Getwd()
	if workDir == "" {
		workDir = "."
	}
	cmd := exec.CommandContext(ctx, bin, "--acp", "--stdio")
	cmd.Dir = workDir
	cmd.Env = SanitizedEnv(workDir)
	hideSubprocessWindow(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = io.Discard

	if err := cmd.Start(); err != nil {
		return nil, err
	}
	models, runErr := discoverCopilotModelsOnIO(ctx, stdout, stdin, workDir)
	_ = stdin.Close()
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	_ = cmd.Wait()
	return models, runErr
}

func discoverCopilotModelsOnIO(ctx context.Context, r io.Reader, w io.Writer, workDir string) ([]hub.ProviderModel, error) {
	conn := newJSONRPCConn(r, w, nil, nil)
	if err := conn.Call(ctx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo": map[string]any{
			"name":    "vibe-planet",
			"version": "1.0.0",
		},
	}, nil); err != nil {
		return nil, fmt.Errorf("copilot acp initialize: %w", err)
	}

	cwd := strings.TrimSpace(workDir)
	if cwd == "" {
		cwd = "."
	}
	var sessRes acpExtendedSessionResult
	if err := conn.Call(ctx, "session/new", map[string]any{
		"cwd":        cwd,
		"mcpServers": []any{},
	}, &sessRes); err != nil {
		return nil, fmt.Errorf("copilot acp session/new: %w", err)
	}

	return extractModelsFromACPSession(sessRes), nil
}

func extractModelsFromACPSession(sessRes acpExtendedSessionResult) []hub.ProviderModel {
	// Extract optional reasoning effort configOption (shared across models if exposed at session level)
	var sharedEfforts []string
	var defaultEffort string
	if effID := findACPConfigID(sessRes.ConfigOptions, []string{"thought_level"}, []string{"reasoning_effort", "thought_level", "effort"}); effID != "" {
		for _, opt := range sessRes.ConfigOptions {
			if opt.ID != effID {
				continue
			}
			defaultEffort = sanitizeReasoningEffort(opt.CurrentValue)
			for _, ent := range flattenACPConfigOptions(opt.Options) {
				if e := sanitizeReasoningEffort(ent.Value); e != "" {
					sharedEfforts = append(sharedEfforts, e)
				}
			}
			sharedEfforts = hub.SortEfforts(sharedEfforts)
			break
		}
	}

	out := make([]hub.ProviderModel, 0)
	seen := make(map[string]bool)

	// 1. Prefer modern ACP `configOptions` with category="model" or id="model"
	if modelCfgID := findACPConfigID(sessRes.ConfigOptions, []string{"model"}, []string{"model"}); modelCfgID != "" {
		for _, opt := range sessRes.ConfigOptions {
			if opt.ID != modelCfgID {
				continue
			}
			curVal := strings.TrimSpace(opt.CurrentValue)
			for _, ent := range flattenACPConfigOptions(opt.Options) {
				id := sanitizeModelName(ent.Value)
				if id == "" || seen[id] {
					continue
				}
				seen[id] = true
				pm := hub.ProviderModel{
					ID:          id,
					Name:        firstNonEmpty(strings.TrimSpace(ent.Name), id),
					Description: strings.TrimSpace(ent.Description),
					IsDefault:   curVal != "" && strings.EqualFold(id, curVal),
				}
				if len(sharedEfforts) > 0 {
					pm.SupportedEfforts = append([]string(nil), sharedEfforts...)
					pm.DefaultEffort = defaultEffort
				}
				out = append(out, pm)
			}
			break
		}
	}

	// 2. Fallback / supplement with legacy ACP `models.availableModels`
	if sessRes.Models != nil && len(sessRes.Models.AvailableModels) > 0 {
		curID := strings.TrimSpace(sessRes.Models.CurrentModelID)
		for _, m := range sessRes.Models.AvailableModels {
			id := sanitizeModelName(firstNonEmpty(m.ModelID, m.ID))
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			pm := hub.ProviderModel{
				ID:          id,
				Name:        firstNonEmpty(strings.TrimSpace(m.Name), id),
				Description: strings.TrimSpace(m.Description),
				IsDefault:   curID != "" && strings.EqualFold(id, curID),
			}
			if len(sharedEfforts) > 0 {
				pm.SupportedEfforts = append([]string(nil), sharedEfforts...)
				pm.DefaultEffort = defaultEffort
			}
			out = append(out, pm)
		}
	}

	return out
}

var (
	copilotModelFlagRe = regexp.MustCompile(`(?is)--model\b.*?\(choices:\s*([^)]+)\)`)
	quotedTokenRe      = regexp.MustCompile(`"([^"]+)"|'([^']+)'`)
)

func parseCopilotHelpModelsOutput(raw string) []hub.ProviderModel {
	clean := ansiEscapeRe.ReplaceAllString(raw, "")
	m := copilotModelFlagRe.FindStringSubmatch(clean)
	if len(m) < 2 {
		return nil
	}
	matches := quotedTokenRe.FindAllStringSubmatch(m[1], -1)
	out := make([]hub.ProviderModel, 0, len(matches))
	seen := make(map[string]bool)
	for _, qm := range matches {
		val := firstNonEmpty(qm[1], qm[2])
		id := sanitizeModelName(val)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, hub.ProviderModel{
			ID:   id,
			Name: id,
		})
	}
	return out
}

func discoverCopilotModelsFromHelp(ctx context.Context, bin string) ([]hub.ProviderModel, error) {
	cmd := exec.CommandContext(ctx, bin, "--help")
	cmd.Env = SanitizedEnv("")
	hideSubprocessWindow(cmd)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stdout
	if err := cmd.Run(); err != nil && stdout.Len() == 0 {
		return nil, fmt.Errorf("copilot --help: %w", err)
	}
	models := parseCopilotHelpModelsOutput(stdout.String())
	if len(models) == 0 {
		return nil, errors.New("copilot --help did not list model choices")
	}
	return models, nil
}
