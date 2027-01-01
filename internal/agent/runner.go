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
	"runtime"
	"strings"
	"sync"

	"github.com/elda27/vibe-planet/internal/hub"
)

func resolveProviderBin(bin string) (string, error) {
	home, _ := os.UserHomeDir()
	return resolveProviderBinForOS(runtime.GOOS, bin, home, os.Getenv, exec.LookPath)
}

func windowsPathExts(getenv func(string) string) []string {
	// Prefer native executables (.exe) ahead of batch/cmd shims (.cmd, .bat) when scanning fallback dirs.
	ordered := []string{".exe", ".cmd", ".bat", ".com"}
	seen := map[string]bool{".exe": true, ".cmd": true, ".bat": true, ".com": true}
	if getenv != nil {
		if raw := strings.TrimSpace(getenv("PATHEXT")); raw != "" {
			for _, part := range strings.Split(raw, ";") {
				ext := strings.ToLower(strings.TrimSpace(part))
				if ext == "" {
					continue
				}
				if !strings.HasPrefix(ext, ".") {
					ext = "." + ext
				}
				if !seen[ext] {
					seen[ext] = true
					ordered = append(ordered, ext)
				}
			}
		}
	}
	return ordered
}

func resolveProviderBinForOS(goos, bin, home string, getenv func(string) string, lookPath func(string) (string, error)) (string, error) {
	if lookPath != nil {
		if p, err := lookPath(bin); err == nil && p != "" {
			return p, nil
		}
	}

	if goos == "windows" {
		var dirs []string
		addDir := func(d string) {
			d = strings.TrimSpace(d)
			if d != "" {
				dirs = append(dirs, d)
			}
		}
		if home != "" {
			addDir(filepath.Join(home, ".local", "bin"))
			addDir(filepath.Join(home, ".gemini", "antigravity-cli", "bin"))
			addDir(filepath.Join(home, "scoop", "shims"))
			addDir(filepath.Join(home, ".cargo", "bin"))
			addDir(filepath.Join(home, ".bun", "bin"))
			addDir(filepath.Join(home, ".npm-global"))
		}
		if getenv != nil {
			if appData := getenv("APPDATA"); appData != "" {
				addDir(filepath.Join(appData, "npm"))
			}
			if localAppData := getenv("LOCALAPPDATA"); localAppData != "" {
				addDir(filepath.Join(localAppData, "Microsoft", "WinGet", "Links"))
				addDir(filepath.Join(localAppData, "Programs", "antigravity", "bin"))
				addDir(filepath.Join(localAppData, "Programs", "vibe-planet"))
			}
			if pf := getenv("ProgramFiles"); pf != "" {
				addDir(filepath.Join(pf, "GitHub CLI"))
				addDir(filepath.Join(pf, "nodejs"))
			}
		}

		exts := windowsPathExts(getenv)
		hasExt := filepath.Ext(bin) != ""
		for _, dir := range dirs {
			if hasExt {
				c := filepath.Join(dir, bin)
				if info, err := os.Stat(c); err == nil && !info.IsDir() {
					return c, nil
				}
				continue
			}
			for _, ext := range exts {
				c := filepath.Join(dir, bin+ext)
				if info, err := os.Stat(c); err == nil && !info.IsDir() {
					return c, nil
				}
			}
		}
		return "", exec.ErrNotFound
	}

	if home != "" {
		candidates := []string{
			filepath.Join(home, ".local", "bin", bin),
			filepath.Join(home, ".npm-global", "bin", bin),
			filepath.Join("/usr/local/bin", bin),
		}
		for _, c := range candidates {
			if info, err := os.Stat(c); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
				return c, nil
			}
		}
	}
	return "", exec.ErrNotFound
}

func buildShellExecCommand(script string) (bin string, args []string, desc string) {
	return buildShellExecCommandForOS(runtime.GOOS, script, os.Getenv, exec.LookPath)
}

func buildShellExecCommandForOS(goos, script string, getenv func(string) string, lookPath func(string) (string, error)) (bin string, args []string, desc string) {
	if goos == "windows" {
		if lookPath != nil {
			for _, cand := range []string{"pwsh.exe", "pwsh"} {
				if p, err := lookPath(cand); err == nil && p != "" {
					return p, []string{"-NoProfile", "-NonInteractive", "-Command", script}, "pwsh -Command <command>"
				}
			}
			for _, cand := range []string{"powershell.exe", "powershell"} {
				if p, err := lookPath(cand); err == nil && p != "" {
					return p, []string{"-NoProfile", "-NonInteractive", "-Command", script}, "powershell -Command <command>"
				}
			}
		}
		comspec := ""
		if getenv != nil {
			comspec = strings.TrimSpace(getenv("COMSPEC"))
		}
		if comspec == "" {
			comspec = "cmd.exe"
		}
		return comspec, []string{"/C", script}, "cmd /C <command>"
	}
	return "sh", []string{"-c", script}, "sh -c <command>"
}

// DetectProviders checks which coding agent CLIs are installed on the host.
func DetectProviders() []string {
	candidates := []struct {
		name string
		bins []string
	}{
		{"agy", []string{"agy"}},
		{"claude", []string{"claude"}},
		{"codex", []string{"codex"}},
		{"copilot", []string{"copilot", "gh"}},
		{"opencode", []string{"opencode"}},
		{"gemini", []string{"gemini"}},
	}
	found := []string{"shell"}
	for _, c := range candidates {
		for _, bin := range c.bins {
			if _, err := resolveProviderBin(bin); err == nil {
				found = append(found, c.name)
				break
			}
		}
	}
	return found
}

type activeRun struct {
	cancel    context.CancelFunc
	permMu    sync.Mutex
	permWaits map[string]chan permissionDecision
}

type SessionRunner struct {
	mu             sync.Mutex
	runs           map[string]*activeRun
	copilotClients map[string]*copilotACPHandle
	emit           func(frame hub.SessionEventFrame)
}

func NewSessionRunner(emit func(hub.SessionEventFrame)) *SessionRunner {
	return &SessionRunner{
		runs:           make(map[string]*activeRun),
		copilotClients: make(map[string]*copilotACPHandle),
		emit:           emit,
	}
}

func (r *SessionRunner) emitEvent(sessionID, taskID, kind, status string, payload any) {
	raw, _ := json.Marshal(payload)
	r.emit(hub.SessionEventFrame{
		SessionID: sessionID,
		TaskID:    taskID,
		Kind:      kind,
		Status:    status,
		Payload:   raw,
	})
}

func (r *SessionRunner) Start(p hub.StartSessionParams, validatedWorkDir string, attachments []savedAttachment, attachmentsDir string) error {
	if p.SessionID == "" {
		return errors.New("session_id is required")
	}
	ctx, cancel := context.WithCancel(context.Background())
	ar := &activeRun{
		cancel:    cancel,
		permWaits: make(map[string]chan permissionDecision),
	}

	r.mu.Lock()
	if old, ok := r.runs[p.SessionID]; ok {
		old.cancel()
	}
	r.runs[p.SessionID] = ar
	r.mu.Unlock()

	go r.execute(ctx, ar, p, validatedWorkDir, attachments, attachmentsDir)
	return nil
}

func (r *SessionRunner) RespondPermission(p hub.PermissionRespondParams) error {
	r.mu.Lock()
	ar, ok := r.runs[p.SessionID]
	r.mu.Unlock()
	if !ok {
		return errors.New("session is not running")
	}
	ar.permMu.Lock()
	ch, exists := ar.permWaits[p.RequestID]
	delete(ar.permWaits, p.RequestID)
	ar.permMu.Unlock()
	if !exists {
		return errors.New("permission request already resolved or expired")
	}
	decision := strings.TrimSpace(p.Decision)
	approved := p.Approved
	if decision == "allow_once" || decision == "allow_always" {
		approved = true
	} else if decision == "deny" {
		approved = false
	} else if approved {
		decision = "allow_once"
	} else {
		decision = "deny"
	}
	ch <- permissionDecision{
		Approved: approved,
		Decision: decision,
		OptionID: strings.TrimSpace(p.OptionID),
		Answers:  p.Answers,
		Reason:   strings.TrimSpace(p.Reason),
	}
	return nil
}

func (r *SessionRunner) Stop(sessionID string) bool {
	r.mu.Lock()
	ar, ok := r.runs[sessionID]
	r.mu.Unlock()
	if ok {
		ar.cancel()
	}
	return ok
}

func (r *SessionRunner) ActiveSessionIDs() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.runs) == 0 {
		return nil
	}
	ids := make([]string, 0, len(r.runs))
	for id := range r.runs {
		ids = append(ids, id)
	}
	return ids
}

func (r *SessionRunner) StopAll() {
	r.mu.Lock()
	for _, ar := range r.runs {
		ar.cancel()
	}
	handles := make([]*copilotACPHandle, 0, len(r.copilotClients))
	for k, h := range r.copilotClients {
		handles = append(handles, h)
		delete(r.copilotClients, k)
	}
	r.mu.Unlock()
	for _, h := range handles {
		h.close()
	}
}

func (r *SessionRunner) execute(ctx context.Context, ar *activeRun, p hub.StartSessionParams, workDir string, attachments []savedAttachment, attachmentsDir string) {
	defer func() {
		r.mu.Lock()
		if cur, ok := r.runs[p.SessionID]; ok && cur == ar {
			delete(r.runs, p.SessionID)
		}
		r.mu.Unlock()
	}()

	provider := strings.ToLower(strings.TrimSpace(p.Provider))
	if provider == "" {
		provider = "shell"
	}

	// Bidirectional full-featured drivers (native session ID linking + streaming + interactive tool approval)
	switch provider {
	case "agy", "antigravity":
		ds := newDriverSession(r, ar, p, "agy", workDir, attachments, attachmentsDir)
		defer ds.close()
		r.runAgyDriver(ctx, ds)
		return
	case "codex":
		ds := newDriverSession(r, ar, p, "codex", workDir, attachments, attachmentsDir)
		defer ds.close()
		r.runCodexDriver(ctx, ds)
		return
	case "claude", "claude-code":
		ds := newDriverSession(r, ar, p, "claude", workDir, attachments, attachmentsDir)
		defer ds.close()
		r.runClaudeDriver(ctx, ds)
		return
	case "copilot", "github-copilot":
		ds := newDriverSession(r, ar, p, "copilot", workDir, attachments, attachmentsDir)
		defer ds.close()
		r.runCopilotDriver(ctx, ds)
		return
	}

	effectivePrompt, imagePaths := buildPromptWithAttachmentNotes(p.Prompt, attachments)

	cmdName, cmdArgs, description := buildProviderCommand(provider, p.Model, p.ReasoningEffort, effectivePrompt, p.ExternalSessionID, p.PermissionMode)
	if cmdName == "" {
		r.emitEvent(p.SessionID, p.TaskID, "error", "failed", map[string]any{
			"error": fmt.Sprintf("unsupported provider %q", provider),
		})
		return
	}
	if len(imagePaths) > 0 && provider == "codex" {
		// Insert `-i <image>` right before prompt/session args for Codex CLI
		insertAt := 1
		if len(cmdArgs) >= 2 && cmdArgs[1] == "resume" {
			insertAt = 2
		}
		var imgFlags []string
		for _, ip := range imagePaths {
			imgFlags = append(imgFlags, "-i", ip)
		}
		cmdArgs = append(cmdArgs[:insertAt], append(imgFlags, cmdArgs[insertAt:]...)...)
	}
	if attachmentsDir != "" && (provider == "agy" || provider == "antigravity") {
		cmdArgs = append([]string{"--add-dir", attachmentsDir}, cmdArgs...)
	}

	r.emitEvent(p.SessionID, p.TaskID, "system", "running", map[string]any{
		"message":          fmt.Sprintf("Starting %s session in %s", provider, workDir),
		"provider":         provider,
		"model":            sanitizeModelName(p.Model),
		"reasoning_effort": sanitizeReasoningEffort(p.ReasoningEffort),
		"permission_mode":  p.PermissionMode,
		"command":          description,
	})

	// Optional interactive permission approval gate before execution (primarily for shell 'ask' mode or explicit require_permission)
	needApprovalGate := p.RequirePermission || (provider == "shell" && strings.EqualFold(strings.TrimSpace(p.PermissionMode), "ask"))
	if needApprovalGate {
		ds := newDriverSession(r, ar, p, provider, workDir, attachments, attachmentsDir)
		dec, perr := ds.requestPermission(ctx, permissionPrompt{
			Tool:    provider,
			Title:   fmt.Sprintf("Execute %s", provider),
			Command: description,
			Prompt:  p.Prompt,
			WorkDir: workDir,
		})
		if perr != nil || !dec.Approved {
			if ctx.Err() != nil {
				r.emitEvent(p.SessionID, p.TaskID, "system", "cancelled", map[string]any{
					"message": "Session cancelled while waiting for permission.",
				})
			} else if perr != nil {
				r.emitEvent(p.SessionID, p.TaskID, "system", "cancelled", map[string]any{
					"message": "Permission approval timed out.",
				})
			} else {
				r.emitEvent(p.SessionID, p.TaskID, "system", "cancelled", map[string]any{
					"message": "Execution denied by user permission policy.",
				})
			}
			return
		}
	}

	// Verify command binary exists; if a third-party CLI isn't installed on this host, emit clear guidance
	resolvedBin, err := resolveProviderBin(cmdName)
	if err != nil {
		r.emitEvent(p.SessionID, p.TaskID, "stderr", "failed", map[string]any{
			"text": fmt.Sprintf("Provider CLI %q is not installed on this agent host. Install %q on the host or choose the 'shell' provider.", cmdName, cmdName),
		})
		return
	}

	r.emitEvent(p.SessionID, p.TaskID, "tool_call", "running", map[string]any{
		"tool":    provider,
		"command": description,
	})

	cmd := exec.CommandContext(ctx, resolvedBin, cmdArgs...)
	cmd.Dir = workDir
	cmd.Env = SanitizedEnv(workDir)
	hideSubprocessWindow(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		r.emitEvent(p.SessionID, p.TaskID, "stderr", "failed", map[string]any{"text": err.Error()})
		return
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		r.emitEvent(p.SessionID, p.TaskID, "stderr", "failed", map[string]any{"text": err.Error()})
		return
	}

	if err := cmd.Start(); err != nil {
		r.emitEvent(p.SessionID, p.TaskID, "stderr", "failed", map[string]any{"text": err.Error()})
		return
	}

	var (
		wg        sync.WaitGroup
		outMu     sync.Mutex
		outBuf    strings.Builder
		maxOutBuf = 16 * 1024
	)
	streamPipe := func(rd io.Reader, kind string) {
		defer wg.Done()
		sc := bufio.NewScanner(rd)
		sc.Buffer(make([]byte, 0, 64*1024), 512*1024)
		for sc.Scan() {
			line := sc.Text()
			outMu.Lock()
			if outBuf.Len() < maxOutBuf {
				if outBuf.Len() > 0 {
					outBuf.WriteByte('\n')
				}
				rem := maxOutBuf - outBuf.Len()
				if len(line) > rem {
					outBuf.WriteString(line[:rem])
				} else {
					outBuf.WriteString(line)
				}
			}
			outMu.Unlock()
			r.emitEvent(p.SessionID, p.TaskID, kind, "", map[string]any{"text": line})
		}
	}

	wg.Add(2)
	go streamPipe(stdout, "assistant_message")
	go streamPipe(stderr, "stderr")
	wg.Wait()

	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		r.emitEvent(p.SessionID, p.TaskID, "system", "cancelled", map[string]any{"message": "Session cancelled by user."})
		return
	}
	if waitErr != nil {
		if IsProviderAuthError(provider, outBuf.String()) {
			loginProvider := NormalizeLoginProvider(provider)
			_, _, loginCmd, _ := buildProviderLoginCommand(loginProvider)
			r.emitEvent(p.SessionID, p.TaskID, "auth_required", "", map[string]any{
				"provider": loginProvider,
				"command":  loginCmd,
				"message":  fmt.Sprintf("%s のログインエラーが発生しました。UIから認証を完了して再実行してください。", loginProvider),
			})
		}
		r.emitEvent(p.SessionID, p.TaskID, "system", "failed", map[string]any{
			"message": fmt.Sprintf("Process exited with error: %v", waitErr),
		})
		return
	}
	r.emitEvent(p.SessionID, p.TaskID, "system", "completed", map[string]any{
		"message": fmt.Sprintf("%s session completed cleanly.", provider),
	})
}

var (
	safeExternalSessionIDRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,127}$`)
	safeModelNameRe         = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/@\[\]-]{0,127}$`)
	safeReasoningEffortRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
)

func sanitizeExternalSessionID(id string) string {
	id = strings.TrimSpace(id)
	if !safeExternalSessionIDRe.MatchString(id) {
		return ""
	}
	return id
}

func sanitizeModelName(model string) string {
	model = strings.TrimSpace(model)
	if !safeModelNameRe.MatchString(model) {
		return ""
	}
	return model
}

func sanitizeReasoningEffort(effort string) string {
	effort = hub.NormalizeEffortValue(effort)
	if !safeReasoningEffortRe.MatchString(effort) {
		return ""
	}
	return effort
}

func buildProviderCommand(provider, model, reasoningEffort, prompt, externalSessionID, permissionMode string) (bin string, args []string, desc string) {
	resumeID := sanitizeExternalSessionID(externalSessionID)
	safeModel := sanitizeModelName(model)
	safeEffort := sanitizeReasoningEffort(reasoningEffort)
	mode := strings.TrimSpace(permissionMode)
	modeLower := strings.ToLower(mode)

	switch provider {
	case "claude":
		var modeFlags []string
		switch modeLower {
		case "acceptedits", "accept-edits":
			modeFlags = []string{"--permission-mode", "acceptEdits"}
		case "plan":
			modeFlags = []string{"--permission-mode", "plan"}
		case "auto":
			modeFlags = []string{"--permission-mode", "auto"}
		case "bypass", "bypasspermissions", "bypass-permissions":
			modeFlags = []string{"--dangerously-skip-permissions"}
		}
		if resumeID != "" {
			args = append(args, "--resume", resumeID)
		}
		args = append(args, modeFlags...)
		if safeModel != "" {
			args = append(args, "--model", safeModel)
		}
		if safeEffort != "" {
			args = append(args, "--effort", safeEffort)
		}
		args = append(args, "-p", prompt)
		desc = "claude"
		if resumeID != "" {
			desc += " --resume " + resumeID
		}
		if len(modeFlags) > 0 {
			desc += " " + strings.Join(modeFlags, " ")
		}
		return "claude", args, desc + " -p <prompt>"

	case "codex":
		if resumeID != "" {
			args = []string{"exec", "resume", "--all", "--skip-git-repo-check"}
			switch modeLower {
			case "bypass":
				args = append(args, "--dangerously-bypass-approvals-and-sandbox")
			case "workspace-write":
				args = append(args, "-c", `sandbox_mode="workspace-write"`)
			case "read-only":
				args = append(args, "-c", `sandbox_mode="read-only"`)
			}
			if safeModel != "" {
				args = append(args, "--model", safeModel)
			}
			if safeEffort != "" {
				args = append(args, "-c", fmt.Sprintf("model_reasoning_effort=%q", safeEffort))
			}
			args = append(args, "--", resumeID, prompt)
			desc = "codex exec resume " + resumeID
			if modeLower != "" && modeLower != "default" {
				desc += " (" + modeLower + ")"
			}
			return "codex", args, desc + " <prompt>"
		}
		args = []string{"exec", "--skip-git-repo-check"}
		switch modeLower {
		case "approve-for-me":
			args = append(args, "--approve-for-me")
		case "workspace-write":
			args = append(args, "-s", "workspace-write")
		case "read-only":
			args = append(args, "-s", "read-only")
		case "bypass":
			args = append(args, "--dangerously-bypass-approvals-and-sandbox")
		}
		if safeModel != "" {
			args = append(args, "--model", safeModel)
		}
		if safeEffort != "" {
			args = append(args, "-c", fmt.Sprintf("model_reasoning_effort=%q", safeEffort))
		}
		args = append(args, "--", prompt)
		desc = "codex exec"
		if modeLower != "" && modeLower != "default" {
			desc += " (" + modeLower + ")"
		}
		return "codex", args, desc + " <prompt>"

	case "opencode":
		args = []string{"run"}
		if resumeID != "" {
			args = append(args, "--session", resumeID)
		}
		if safeModel != "" {
			args = append(args, "--model", safeModel)
		}
		args = append(args, "--", prompt)
		desc = "opencode run"
		if resumeID != "" {
			desc += " --session " + resumeID
		}
		if safeModel != "" {
			desc += " --model " + safeModel
		}
		return "opencode", args, desc + " <prompt>"

	case "agy", "antigravity":
		var modeFlags []string
		switch modeLower {
		case "auto":
			modeFlags = []string{"--mode", "auto"}
		case "accept-edits", "acceptedits":
			modeFlags = []string{"--mode", "accept-edits"}
		case "plan":
			modeFlags = []string{"--mode", "plan"}
		case "bypass":
			modeFlags = []string{"--dangerously-skip-permissions"}
		}
		if safeModel != "" && safeEffort == "" {
			if baseID, parsedEffort := hub.SplitAgyModelAndEffort(safeModel); parsedEffort != "" {
				safeModel = sanitizeModelName(baseID)
				safeEffort = sanitizeReasoningEffort(parsedEffort)
			}
		}
		if resumeID != "" {
			args = append(args, "--resume", resumeID)
		}
		args = append(args, modeFlags...)
		if safeModel != "" {
			args = append(args, "--model", safeModel)
		}
		if safeEffort != "" {
			args = append(args, "--effort", safeEffort)
		}
		args = append(args, "-p", prompt)
		desc = "agy"
		if resumeID != "" {
			desc += " --resume " + resumeID
		}
		if len(modeFlags) > 0 {
			desc += " " + strings.Join(modeFlags, " ")
		}
		return "agy", args, desc + " -p <prompt>"

	case "gemini":
		if safeModel != "" {
			args = append(args, "--model", safeModel)
		}
		args = append(args, "-p", prompt)
		desc = "gemini"
		if safeModel != "" {
			desc += " --model " + safeModel
		}
		return "gemini", args, desc + " -p <prompt>"

	case "copilot":
		// Standalone GitHub Copilot CLI (`copilot`) supports native permission modes & --resume
		if _, err := resolveProviderBin("copilot"); err == nil || resumeID != "" || modeLower == "autopilot" || modeLower == "bypass" {
			var modeFlags []string
			switch modeLower {
			case "autopilot":
				modeFlags = []string{"--autopilot", "--allow-all"}
			case "bypass", "allow-all", "yolo":
				modeFlags = []string{"--allow-all"}
			}
			if resumeID != "" {
				args = append(args, "--resume", resumeID)
			}
			args = append(args, modeFlags...)
			if safeModel != "" {
				args = append(args, "--model", safeModel)
			}
			args = append(args, "-p", prompt)
			desc = "copilot"
			if resumeID != "" {
				desc += " --resume " + resumeID
			}
			if len(modeFlags) > 0 {
				desc += " " + strings.Join(modeFlags, " ")
			}
			if safeModel != "" {
				desc += " --model " + safeModel
			}
			return "copilot", args, desc + " -p <prompt>"
		}
		return "gh", []string{"copilot", "suggest", "-t", "shell", "--", prompt}, "gh copilot suggest <prompt>"

	case "shell":
		// Built-in safe shell runner: runs prompt as a shell command inside the working directory
		return buildShellExecCommand(prompt)

	default:
		// Reject any unlisted/arbitrary provider name instead of falling through to shell execution.
		return "", nil, ""
	}
}
