package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/elda27/vibe-planet/internal/hub"
)

const commandCacheTTL = 60 * time.Second

type cachedCommandsEntry struct {
	result    hub.ListCommandsResult
	fetchedAt time.Time
}

type providerCommandCache struct {
	mu      sync.Mutex
	entries map[string]cachedCommandsEntry
}

func newProviderCommandCache() *providerCommandCache {
	return &providerCommandCache{entries: make(map[string]cachedCommandsEntry)}
}

func (c *providerCommandCache) get(key string) (hub.ListCommandsResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ent, ok := c.entries[key]
	if !ok || time.Since(ent.fetchedAt) > commandCacheTTL {
		return hub.ListCommandsResult{}, false
	}
	res := ent.result
	res.Triggers = append([]string(nil), ent.result.Triggers...)
	res.Commands = append([]hub.ProviderCommand(nil), ent.result.Commands...)
	return res, true
}

func (c *providerCommandCache) set(key string, res hub.ListCommandsResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cp := res
	cp.Triggers = append([]string(nil), res.Triggers...)
	cp.Commands = append([]hub.ProviderCommand(nil), res.Commands...)
	c.entries[key] = cachedCommandsEntry{
		result:    cp,
		fetchedAt: time.Now(),
	}
}

func compactCommandDescription(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// Take first non-empty line or collapse whitespace cleanly
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	var parts []string
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if ln != "" {
			parts = append(parts, ln)
		}
	}
	s = strings.Join(parts, " ")
	runes := []rune(s)
	if len(runes) > 220 {
		return strings.TrimSpace(string(runes[:217])) + "…"
	}
	return s
}

func (d *Daemon) ListCommands(ctx context.Context, p hub.ListCommandsParams) (hub.ListCommandsResult, error) {
	provider := hub.NormalizeModelProvider(p.Provider)
	triggers := hub.CommandTriggersForProvider(provider)
	if provider == "" || provider == "shell" {
		return hub.ListCommandsResult{
			Provider: provider,
			Triggers: triggers,
			Commands: []hub.ProviderCommand{},
			Source:   "live",
		}, nil
	}

	workDir, err := d.resolveSessionWorkDir(p.WorkDir)
	if err != nil {
		// If requested workDir is invalid/outside allowed_roots, fail closed when explicitly specified.
		if strings.TrimSpace(p.WorkDir) != "" {
			return hub.ListCommandsResult{}, err
		}
		workDir = ""
	}

	cacheKey := provider + "\x00" + workDir
	if d.commandsCache != nil && !p.Refresh {
		if cached, ok := d.commandsCache.get(cacheKey); ok {
			return cached, nil
		}
	}

	discoverCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	codexHome := resolveCodexHome()
	localCmds := scanLocalHarnessCommands(provider, workDir, codexHome)

	var (
		liveCmds []hub.ProviderCommand
		liveErr  error
	)

	switch provider {
	case "claude":
		liveCmds, liveErr = discoverClaudeCommands(discoverCtx, workDir)
	case "agy":
		liveCmds, liveErr = discoverAgyCommands(discoverCtx, workDir)
	case "codex":
		liveCmds, liveErr = discoverCodexSkills(discoverCtx, workDir)
	case "copilot":
		liveCmds, liveErr = discoverCopilotCommands(discoverCtx, workDir)
	}

	var (
		merged []hub.ProviderCommand
		source = "live"
	)

	switch provider {
	case "claude", "agy", "copilot":
		if liveErr == nil && len(liveCmds) > 0 {
			merged = mergeHarnessCommandsWithFallback(provider, liveCmds, localCmds)
		} else {
			source = "fallback"
			if len(localCmds) > 0 {
				source = "local"
			}
			merged = hub.MergeProviderCommands(localCmds, hub.FallbackCommandsForProvider(provider))
		}
	case "codex":
		builtins := hub.FallbackCommandsForProvider("codex")
		if liveErr == nil && len(liveCmds) > 0 {
			merged = hub.MergeProviderCommands(builtins, localCmds, liveCmds)
		} else {
			source = "fallback"
			if len(localCmds) > 0 {
				source = "local"
			}
			merged = hub.MergeProviderCommands(builtins, localCmds)
		}
	default:
		source = "fallback"
		if len(localCmds) > 0 {
			source = "local"
		}
		merged = hub.MergeProviderCommands(localCmds, hub.FallbackCommandsForProvider(provider))
	}

	res := hub.ListCommandsResult{
		Provider: provider,
		WorkDir:  workDir,
		Triggers: triggers,
		Commands: merged,
		Source:   source,
	}
	if liveErr != nil {
		res.Warning = liveErr.Error()
	}
	if d.commandsCache != nil {
		d.commandsCache.set(cacheKey, res)
	}
	return res, nil
}

// -----------------------------------------------------------------------------
// Claude Code live command & subagent discovery (stream-json initialize)
// -----------------------------------------------------------------------------

func discoverClaudeCommands(ctx context.Context, workDir string) ([]hub.ProviderCommand, error) {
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
	if workDir != "" {
		cmd.Dir = workDir
	}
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
	cmds, runErr := discoverClaudeCommandsOnIO(ctx, stdout, stdin)
	_ = stdin.Close()
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	_ = cmd.Wait()
	return cmds, runErr
}

func discoverClaudeCommandsOnIO(ctx context.Context, r io.Reader, w io.Writer) ([]hub.ProviderCommand, error) {
	reqID := "init-commands"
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
		cmds []hub.ProviderCommand
		err  error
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
						Commands []struct {
							Name         string `json:"name"`
							Description  string `json:"description"`
							ArgumentHint string `json:"argumentHint"`
							Builtin      bool   `json:"builtin"`
						} `json:"commands"`
						Agents []struct {
							Name        string `json:"name"`
							Description string `json:"description"`
						} `json:"agents"`
					} `json:"response"`
				} `json:"response"`
			}
			if json.Unmarshal([]byte(line), &env) != nil {
				continue
			}
			if env.Type != "control_response" || env.Response.RequestID != reqID {
				continue
			}
			out := make([]hub.ProviderCommand, 0, len(env.Response.Response.Commands)+len(env.Response.Response.Agents))
			for _, c := range env.Response.Response.Commands {
				name := strings.TrimSpace(strings.TrimPrefix(c.Name, "/"))
				if name == "" || strings.HasPrefix(name, "__") {
					continue
				}
				scope := "custom"
				kind := "command"
				if c.Builtin {
					scope = "builtin"
				}
				out = append(out, hub.ProviderCommand{
					Trigger:      "/",
					Name:         name,
					Description:  compactCommandDescription(c.Description),
					ArgumentHint: strings.TrimSpace(c.ArgumentHint),
					Kind:         kind,
					Scope:        scope,
				})
			}
			for _, a := range env.Response.Response.Agents {
				name := strings.TrimSpace(strings.TrimPrefix(a.Name, "@"))
				if name == "" || strings.HasPrefix(name, "__") {
					continue
				}
				out = append(out, hub.ProviderCommand{
					Trigger:     "@",
					Name:        name,
					Description: compactCommandDescription(a.Description),
					Kind:        "agent",
					Scope:       "builtin",
				})
			}
			ch <- readResult{cmds: out}
			return
		}
		if err := sc.Err(); err != nil {
			ch <- readResult{err: err}
			return
		}
		ch <- readResult{err: errors.New("claude initialize ended without command list")}
	}()

	select {
	case res := <-ch:
		return res.cmds, res.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// -----------------------------------------------------------------------------
// Antigravity (agy) live command discovery via ACP available_commands_update
// -----------------------------------------------------------------------------

func discoverAgyCommands(ctx context.Context, workDir string) ([]hub.ProviderCommand, error) {
	bin, err := resolveProviderBin("agy")
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, bin, "acp", "--stdio")
	if workDir != "" {
		cmd.Dir = workDir
	}
	cmd.Env = SanitizedEnv(workDir)
	hideSubprocessWindow(cmd)
	configureSubprocessGroup(cmd)
	cmd.WaitDelay = 2 * time.Second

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
	cmds, runErr := discoverAgyCommandsOnIO(ctx, stdout, stdin, workDir, cmd.Env)
	_ = stdin.Close()
	_ = killSubprocessTree(cmd)
	_ = cmd.Wait()
	return cmds, runErr
}

func discoverAgyCommandsOnIO(ctx context.Context, r io.Reader, w io.Writer, workDir string, env []string) ([]hub.ProviderCommand, error) {
	cmdsCh := make(chan []hub.ProviderCommand, 1)
	handleNotification := func(method string, params json.RawMessage) {
		if method != "session/update" {
			return
		}
		var notif struct {
			Update struct {
				SessionUpdate     string `json:"sessionUpdate"`
				AvailableCommands []struct {
					Name        string `json:"name"`
					Description string `json:"description"`
					Input       *struct {
						Hint string `json:"hint"`
					} `json:"input,omitempty"`
				} `json:"availableCommands"`
			} `json:"update"`
		}
		if json.Unmarshal(params, &notif) != nil || notif.Update.SessionUpdate != "available_commands_update" {
			return
		}
		out := make([]hub.ProviderCommand, 0, len(notif.Update.AvailableCommands))
		for _, c := range notif.Update.AvailableCommands {
			name := strings.TrimSpace(strings.TrimPrefix(c.Name, "/"))
			if name == "" || strings.HasPrefix(name, "__") {
				continue
			}
			hint := ""
			if c.Input != nil {
				hint = strings.TrimSpace(c.Input.Hint)
			}
			out = append(out, hub.ProviderCommand{
				Trigger:      "/",
				Name:         name,
				Description:  compactCommandDescription(c.Description),
				ArgumentHint: hint,
				Kind:         "command",
				Scope:        "builtin",
			})
		}
		select {
		case cmdsCh <- out:
		default:
		}
	}

	conn := newJSONRPCConn(r, w, handleNotification, nil)

	var initRes struct {
		AuthMethods []struct {
			ID string `json:"id"`
		} `json:"authMethods"`
	}
	if err := conn.Call(ctx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo": map[string]any{
			"name":    "vibe-planet",
			"version": "1.0.0",
		},
	}, &initRes); err != nil {
		return nil, fmt.Errorf("agy acp initialize: %w", err)
	}

	cwd := workDir
	if cwd == "" {
		cwd = "."
	}
	openNew := func() error {
		return conn.Call(ctx, "session/new", map[string]any{
			"cwd":        cwd,
			"mcpServers": []any{},
		}, nil)
	}
	if err := openNew(); err != nil {
		if isACPAuthError(err) {
			if methodID := pickACPAuthMethod(env, initRes.AuthMethods); methodID != "" {
				if authErr := conn.Call(ctx, "authenticate", map[string]any{"methodId": methodID}, nil); authErr == nil {
					err = openNew()
				}
			}
		}
		if err != nil {
			return nil, fmt.Errorf("agy acp session/new: %w", err)
		}
	}

	select {
	case cmds := <-cmdsCh:
		return cmds, nil
	case <-time.After(1500 * time.Millisecond):
		return nil, errors.New("agy acp did not emit available_commands_update")
	case <-conn.done:
		select {
		case cmds := <-cmdsCh:
			return cmds, nil
		default:
			return nil, errors.New("agy acp closed before available_commands_update")
		}
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// -----------------------------------------------------------------------------
// GitHub Copilot CLI live command discovery via ACP available_commands_update
// -----------------------------------------------------------------------------

func discoverCopilotCommands(ctx context.Context, workDir string) ([]hub.ProviderCommand, error) {
	bin, err := resolveProviderBin("copilot")
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, bin, "--acp", "--stdio")
	if workDir != "" {
		cmd.Dir = workDir
	}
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
	cmds, runErr := discoverCopilotCommandsOnIO(ctx, stdout, stdin, workDir)
	_ = stdin.Close()
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	_ = cmd.Wait()
	return cmds, runErr
}

func discoverCopilotCommandsOnIO(ctx context.Context, r io.Reader, w io.Writer, workDir string) ([]hub.ProviderCommand, error) {
	cmdsCh := make(chan []hub.ProviderCommand, 1)
	handleNotification := func(method string, params json.RawMessage) {
		if method != "session/update" {
			return
		}
		var notif struct {
			Update struct {
				SessionUpdate     string `json:"sessionUpdate"`
				AvailableCommands []struct {
					Name        string `json:"name"`
					Description string `json:"description"`
					Input       *struct {
						Hint string `json:"hint"`
					} `json:"input,omitempty"`
				} `json:"availableCommands"`
			} `json:"update"`
		}
		if json.Unmarshal(params, &notif) != nil || notif.Update.SessionUpdate != "available_commands_update" {
			return
		}
		out := make([]hub.ProviderCommand, 0, len(notif.Update.AvailableCommands))
		for _, c := range notif.Update.AvailableCommands {
			name := strings.TrimSpace(strings.TrimPrefix(c.Name, "/"))
			if name == "" || strings.HasPrefix(name, "__") {
				continue
			}
			hint := ""
			if c.Input != nil {
				hint = strings.TrimSpace(c.Input.Hint)
			}
			out = append(out, hub.ProviderCommand{
				Trigger:      "/",
				Name:         name,
				Description:  compactCommandDescription(c.Description),
				ArgumentHint: hint,
				Kind:         "command",
				Scope:        "builtin",
			})
		}
		select {
		case cmdsCh <- out:
		default:
		}
	}

	conn := newJSONRPCConn(r, w, handleNotification, nil)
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
	if err := conn.Call(ctx, "session/new", map[string]any{
		"cwd":        cwd,
		"mcpServers": []any{},
	}, nil); err != nil {
		return nil, fmt.Errorf("copilot acp session/new: %w", err)
	}

	select {
	case cmds := <-cmdsCh:
		return cmds, nil
	case <-time.After(1500 * time.Millisecond):
		return nil, errors.New("copilot acp did not emit available_commands_update")
	case <-conn.done:
		select {
		case cmds := <-cmdsCh:
			return cmds, nil
		default:
			return nil, errors.New("copilot acp closed before available_commands_update")
		}
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func mergeHarnessCommandsWithFallback(provider string, liveCmds, localCmds []hub.ProviderCommand) []hub.ProviderCommand {
	hasSlash := false
	for _, c := range liveCmds {
		if strings.TrimSpace(c.Trigger) == "/" {
			hasSlash = true
			break
		}
	}
	if !hasSlash || hub.NormalizeModelProvider(provider) == "copilot" {
		return hub.MergeProviderCommands(liveCmds, localCmds, hub.FallbackCommandsForProvider(provider))
	}
	return hub.MergeProviderCommands(liveCmds, localCmds)
}

// -----------------------------------------------------------------------------
// Codex live skill discovery via app-server skills/list
// -----------------------------------------------------------------------------

func discoverCodexSkills(ctx context.Context, workDir string) ([]hub.ProviderCommand, error) {
	bin, err := resolveProviderBin("codex")
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, bin, "app-server")
	if workDir != "" {
		cmd.Dir = workDir
	}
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
	skills, runErr := discoverCodexSkillsOnIO(ctx, stdout, stdin, workDir)
	_ = stdin.Close()
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	_ = cmd.Wait()
	return skills, runErr
}

func fetchCodexSkillsRPC(ctx context.Context, conn *jsonRPCConn, workDir string) ([]hub.ProviderCommand, error) {
	params := map[string]any{}
	if strings.TrimSpace(workDir) != "" {
		params["cwds"] = []string{workDir}
	}
	var res struct {
		Data []struct {
			CWD    string `json:"cwd"`
			Skills []struct {
				Name             string `json:"name"`
				Description      string `json:"description"`
				ShortDescription string `json:"shortDescription"`
				Path             string `json:"path"`
				Scope            string `json:"scope"`
				Enabled          bool   `json:"enabled"`
				Interface        *struct {
					ShortDescription string `json:"shortDescription"`
				} `json:"interface,omitempty"`
			} `json:"skills"`
		} `json:"data"`
	}
	if err := conn.Call(ctx, "skills/list", params, &res); err != nil {
		return nil, fmt.Errorf("codex skills/list: %w", err)
	}
	out := make([]hub.ProviderCommand, 0)
	seen := make(map[string]bool)
	for _, entry := range res.Data {
		for _, sk := range entry.Skills {
			if !sk.Enabled {
				continue
			}
			name := strings.TrimSpace(strings.TrimPrefix(sk.Name, "$"))
			if name == "" || seen[strings.ToLower(name)] {
				continue
			}
			seen[strings.ToLower(name)] = true
			desc := sk.ShortDescription
			if sk.Interface != nil && strings.TrimSpace(sk.Interface.ShortDescription) != "" {
				desc = sk.Interface.ShortDescription
			}
			if strings.TrimSpace(desc) == "" {
				desc = sk.Description
			}
			scope := strings.TrimSpace(sk.Scope)
			if scope == "" {
				scope = "user"
			}
			out = append(out, hub.ProviderCommand{
				Trigger:     "$",
				Name:        name,
				Description: compactCommandDescription(desc),
				Kind:        "skill",
				Scope:       scope,
				Path:        sk.Path,
			})
		}
	}
	return out, nil
}

func discoverCodexSkillsOnIO(ctx context.Context, r io.Reader, w io.Writer, workDir string) ([]hub.ProviderCommand, error) {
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
		return nil, fmt.Errorf("codex initialized notify: %w", err)
	}
	return fetchCodexSkillsRPC(ctx, conn, workDir)
}

// -----------------------------------------------------------------------------
// Local Skill / Custom Command / Prompt Scanning (fast fallback & enrichment)
// -----------------------------------------------------------------------------

func resolveCodexHome() string {
	if env := strings.TrimSpace(os.Getenv("CODEX_HOME")); env != "" {
		return env
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".codex")
	}
	return ""
}

type mdFrontmatter struct {
	Name         string
	Description  string
	ArgumentHint string
}

func parseMarkdownFrontmatter(content string) mdFrontmatter {
	var fm mdFrontmatter
	s := strings.ReplaceAll(content, "\r\n", "\n")
	if !strings.HasPrefix(s, "---\n") {
		// Fall back to first non-heading non-empty line as description
		for _, ln := range strings.Split(s, "\n") {
			ln = strings.TrimSpace(ln)
			if ln == "" || strings.HasPrefix(ln, "#") {
				continue
			}
			fm.Description = compactCommandDescription(ln)
			break
		}
		return fm
	}
	rest := s[4:]
	endIdx := strings.Index(rest, "\n---")
	if endIdx < 0 {
		return fm
	}
	block := rest[:endIdx]
	lines := strings.Split(block, "\n")
	for i := 0; i < len(lines); i++ {
		ln := lines[i]
		colon := strings.IndexByte(ln, ':')
		if colon <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(ln[:colon]))
		val := strings.TrimSpace(ln[colon+1:])
		if val == ">" || val == ">-" || val == "|" || val == "|-" {
			var multi []string
			for i+1 < len(lines) && (strings.HasPrefix(lines[i+1], " ") || strings.HasPrefix(lines[i+1], "\t")) {
				i++
				multi = append(multi, strings.TrimSpace(lines[i]))
			}
			val = strings.Join(multi, " ")
		}
		val = strings.Trim(val, `"'`)
		switch key {
		case "name":
			fm.Name = val
		case "description":
			fm.Description = compactCommandDescription(val)
		case "argument-hint", "argument_hint", "argumenthint":
			fm.ArgumentHint = val
		}
	}
	return fm
}

func scanSkillsDir(dir, trigger, scope string) []hub.ProviderCommand {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []hub.ProviderCommand
	for _, de := range entries {
		if !de.IsDir() {
			continue
		}
		skillFile := filepath.Join(dir, de.Name(), "SKILL.md")
		data, err := os.ReadFile(skillFile)
		if err != nil {
			continue
		}
		fm := parseMarkdownFrontmatter(string(data))
		name := firstNonEmpty(fm.Name, de.Name())
		if name == "" || strings.HasPrefix(name, "__") {
			continue
		}
		out = append(out, hub.ProviderCommand{
			Trigger:      trigger,
			Name:         name,
			Description:  fm.Description,
			ArgumentHint: fm.ArgumentHint,
			Kind:         "skill",
			Scope:        scope,
			Path:         skillFile,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

func scanMarkdownCommandsDir(dir, trigger, namePrefix, kind, scope, suffix string) []hub.ProviderCommand {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []hub.ProviderCommand
	for _, de := range entries {
		if de.IsDir() {
			continue
		}
		fn := de.Name()
		if !strings.HasSuffix(strings.ToLower(fn), suffix) {
			continue
		}
		stem := strings.TrimSuffix(fn, fn[len(fn)-len(suffix):])
		stem = strings.TrimSpace(stem)
		if stem == "" || strings.HasPrefix(stem, ".") {
			continue
		}
		fullPath := filepath.Join(dir, fn)
		data, err := os.ReadFile(fullPath)
		if err != nil {
			continue
		}
		fm := parseMarkdownFrontmatter(string(data))
		out = append(out, hub.ProviderCommand{
			Trigger:      trigger,
			Name:         namePrefix + stem,
			Description:  fm.Description,
			ArgumentHint: fm.ArgumentHint,
			Kind:         kind,
			Scope:        scope,
			Path:         fullPath,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

func scanLocalHarnessCommands(provider, workDir, codexHome string) []hub.ProviderCommand {
	home, _ := os.UserHomeDir()
	var lists [][]hub.ProviderCommand

	switch hub.NormalizeModelProvider(provider) {
	case "claude":
		if workDir != "" {
			lists = append(lists,
				scanMarkdownCommandsDir(filepath.Join(workDir, ".claude", "commands"), "/", "", "command", "repo", ".md"),
				scanSkillsDir(filepath.Join(workDir, ".claude", "skills"), "/", "repo"),
				scanSkillsDir(filepath.Join(workDir, ".agents", "skills"), "/", "repo"),
				scanMarkdownCommandsDir(filepath.Join(workDir, ".claude", "agents"), "@", "", "agent", "repo", ".md"),
			)
		}
		if home != "" {
			lists = append(lists,
				scanMarkdownCommandsDir(filepath.Join(home, ".claude", "commands"), "/", "", "command", "user", ".md"),
				scanSkillsDir(filepath.Join(home, ".claude", "skills"), "/", "user"),
				scanMarkdownCommandsDir(filepath.Join(home, ".claude", "agents"), "@", "", "agent", "user", ".md"),
			)
		}

	case "agy":
		if workDir != "" {
			lists = append(lists,
				scanSkillsDir(filepath.Join(workDir, ".agents", "skills"), "/", "repo"),
				scanSkillsDir(filepath.Join(workDir, ".gemini", "skills"), "/", "repo"),
				scanMarkdownCommandsDir(filepath.Join(workDir, ".gemini", "workflows"), "/", "", "workflow", "repo", ".md"),
			)
		}
		if home != "" {
			lists = append(lists,
				scanSkillsDir(filepath.Join(home, ".gemini", "skills"), "/", "user"),
				scanMarkdownCommandsDir(filepath.Join(home, ".gemini", "workflows"), "/", "", "workflow", "user", ".md"),
			)
		}

	case "codex":
		if workDir != "" {
			lists = append(lists,
				scanSkillsDir(filepath.Join(workDir, ".agents", "skills"), "$", "repo"),
				scanSkillsDir(filepath.Join(workDir, ".codex", "skills"), "$", "repo"),
			)
		}
		if codexHome == "" {
			codexHome = resolveCodexHome()
		}
		if codexHome != "" {
			lists = append(lists,
				scanMarkdownCommandsDir(filepath.Join(codexHome, "prompts"), "/", "prompts:", "prompt", "user", ".md"),
				scanSkillsDir(filepath.Join(codexHome, "skills"), "$", "user"),
			)
		}

	case "opencode":
		if workDir != "" {
			lists = append(lists,
				scanMarkdownCommandsDir(filepath.Join(workDir, ".opencode", "commands"), "/", "", "command", "repo", ".md"),
				scanSkillsDir(filepath.Join(workDir, ".agents", "skills"), "/", "repo"),
			)
		}
		if home != "" {
			lists = append(lists,
				scanMarkdownCommandsDir(filepath.Join(home, ".config", "opencode", "commands"), "/", "", "command", "user", ".md"),
			)
		}

	case "copilot":
		if workDir != "" {
			lists = append(lists,
				scanMarkdownCommandsDir(filepath.Join(workDir, ".github", "prompts"), "/", "", "prompt", "repo", ".prompt.md"),
				scanSkillsDir(filepath.Join(workDir, ".github", "skills"), "/", "repo"),
				scanSkillsDir(filepath.Join(workDir, ".agents", "skills"), "/", "repo"),
				scanSkillsDir(filepath.Join(workDir, ".claude", "skills"), "/", "repo"),
				scanMarkdownCommandsDir(filepath.Join(workDir, ".github", "agents"), "@", "", "agent", "repo", ".agent.md"),
			)
		}
		if home != "" {
			lists = append(lists,
				scanSkillsDir(filepath.Join(home, ".copilot", "skills"), "/", "user"),
				scanMarkdownCommandsDir(filepath.Join(home, ".copilot", "agents"), "@", "", "agent", "user", ".agent.md"),
			)
		}

	case "gemini":
		if workDir != "" {
			lists = append(lists,
				scanMarkdownCommandsDir(filepath.Join(workDir, ".gemini", "commands"), "/", "", "command", "repo", ".toml"),
				scanSkillsDir(filepath.Join(workDir, ".agents", "skills"), "/", "repo"),
			)
		}
		if home != "" {
			lists = append(lists,
				scanMarkdownCommandsDir(filepath.Join(home, ".gemini", "commands"), "/", "", "command", "user", ".toml"),
			)
		}
	}

	return hub.MergeProviderCommands(lists...)
}

var safeCodexPromptNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

// expandCodexCustomPrompt expands `/prompts:<name> [args]` from $CODEX_HOME/prompts/<name>.md.
func expandCodexCustomPrompt(codexHome, name, rawArgs string) (string, bool) {
	if !safeCodexPromptNameRe.MatchString(name) {
		return "", false
	}
	if codexHome == "" {
		codexHome = resolveCodexHome()
	}
	if codexHome == "" {
		return "", false
	}
	promptsDir := filepath.Join(codexHome, "prompts")
	target, err := ResolveSafePath(promptsDir, name+".md")
	if err != nil {
		return "", false
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return "", false
	}
	body := strings.ReplaceAll(string(data), "\r\n", "\n")
	if strings.HasPrefix(body, "---\n") {
		if end := strings.Index(body[4:], "\n---"); end >= 0 {
			body = strings.TrimLeft(body[4+end+4:], "\n")
		}
	}
	body = strings.TrimSpace(body)
	if body == "" {
		return "", false
	}
	args := strings.TrimSpace(rawArgs)
	if strings.Contains(body, "$ARGUMENTS") {
		return strings.ReplaceAll(body, "$ARGUMENTS", args), true
	}
	if args != "" {
		return body + "\n\n" + args, true
	}
	return body, true
}
