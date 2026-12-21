package agent

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"unicode/utf16"
)

const (
	defaultLinuxServiceName = "vibe-planet-agent.service"
	defaultMacServiceLabel  = "com.vibe-planet.agent"
	defaultWindowsTaskName  = "VibePlanetAgent"
)

// ServiceOptions configures OS daemon installation for vibe-planet-agent.
type ServiceOptions struct {
	Name         string
	StateDir     string
	AllowedRoots []string
	ProxyEnv     map[string]string
}

// ServiceResult describes the installed OS service.
type ServiceResult struct {
	Manager     string
	ServiceName string
	ServicePath string
	ExecPath    string
	StateDir    string
}

// ServiceStatus describes the current state of the installed OS service.
type ServiceStatus struct {
	Manager     string
	ServiceName string
	ServicePath string
	Installed   bool
	Running     bool
	State       string
}

// ServiceSyncOptions configures how an installed OS service is synced after `vibe-planet-agent cd`.
type ServiceSyncOptions struct {
	StateDir     string
	ServiceName  string
	ForceRestart bool
	NoRestart    bool
}

// ServiceSyncResult describes what action was taken on the installed OS service.
type ServiceSyncResult struct {
	Manager     string
	ServiceName string
	ServicePath string
	Installed   bool
	Running     bool
	UnitUpdated bool
	Restarted   bool
}

// ServiceManager manages OS-level user background services
// (Linux systemd --user, macOS launchd, Windows Task Scheduler).
type ServiceManager struct {
	GOOS          string
	HomeDir       string
	XDGConfigHome string
	AppDataDir    string
	Username      string
	UID           int
	ExecPath      string
	EnvPath       string
	ProxyEnv      map[string]string
	RunCmd        func(ctx context.Context, name string, args ...string) ([]byte, error)
}

// DefaultServiceManager constructs a ServiceManager bound to the current host environment.
func DefaultServiceManager() *ServiceManager {
	home, _ := os.UserHomeDir()
	appData := strings.TrimSpace(os.Getenv("APPDATA"))
	if appData == "" {
		if cfgDir, err := os.UserConfigDir(); err == nil {
			appData = cfgDir
		}
	}
	username := ""
	if curUser, err := user.Current(); err == nil && curUser != nil {
		username = strings.TrimSpace(curUser.Username)
	}
	execPath, _ := os.Executable()
	if execPath != "" {
		if resolved, err := filepath.EvalSymlinks(execPath); err == nil {
			execPath = resolved
		}
		if abs, err := filepath.Abs(execPath); err == nil {
			execPath = abs
		}
	}
	return &ServiceManager{
		GOOS:          runtime.GOOS,
		HomeDir:       home,
		XDGConfigHome: os.Getenv("XDG_CONFIG_HOME"),
		AppDataDir:    appData,
		Username:      username,
		UID:           os.Getuid(),
		ExecPath:      execPath,
		EnvPath:       os.Getenv("PATH"),
		ProxyEnv:      CaptureProxyEnvFromOS(),
		RunCmd: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			cmd := exec.CommandContext(ctx, name, args...)
			hideSubprocessWindow(cmd)
			return cmd.CombinedOutput()
		},
	}
}

func (m *ServiceManager) goos() string {
	if m.GOOS != "" {
		return m.GOOS
	}
	return runtime.GOOS
}

func (m *ServiceManager) homeDir() (string, error) {
	if m.HomeDir != "" {
		return m.HomeDir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", errors.New("unable to determine user home directory")
	}
	return home, nil
}

func (m *ServiceManager) execPath() (string, error) {
	p := m.ExecPath
	if p == "" {
		var err error
		p, err = os.Executable()
		if err != nil {
			return "", fmt.Errorf("resolve executable path: %w", err)
		}
	}
	if !hasWindowsDrivePrefix(p) && !strings.HasPrefix(p, `\\`) {
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
	}
	if err := validateNoControlChars("executable path", p); err != nil {
		return "", err
	}
	return p, nil
}

func (m *ServiceManager) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if m.RunCmd != nil {
		return m.RunCmd(ctx, name, args...)
	}
	cmd := exec.CommandContext(ctx, name, args...)
	hideSubprocessWindow(cmd)
	return cmd.CombinedOutput()
}

func (m *ServiceManager) resolveService(rawName string) (managerName, serviceName, servicePath string, err error) {
	home, err := m.homeDir()
	if err != nil {
		return "", "", "", err
	}

	switch m.goos() {
	case "linux":
		name := strings.TrimSpace(rawName)
		if name == "" {
			name = defaultLinuxServiceName
		} else {
			if err := validateServiceName(name); err != nil {
				return "", "", "", err
			}
			if !strings.HasSuffix(name, ".service") {
				name += ".service"
			}
		}
		xdg := strings.TrimSpace(m.XDGConfigHome)
		if xdg == "" {
			xdg = filepath.Join(home, ".config")
		}
		return "systemd", name, filepath.Join(xdg, "systemd", "user", name), nil

	case "darwin":
		label := strings.TrimSpace(rawName)
		if label == "" {
			label = defaultMacServiceLabel
		} else if err := validateServiceName(label); err != nil {
			return "", "", "", err
		}
		return "launchd", label, filepath.Join(home, "Library", "LaunchAgents", label+".plist"), nil

	case "windows":
		taskName := strings.TrimSpace(rawName)
		if taskName == "" {
			taskName = defaultWindowsTaskName
		} else if err := validateServiceName(taskName); err != nil {
			return "", "", "", err
		}
		appData := strings.TrimSpace(m.AppDataDir)
		if appData == "" {
			appData = filepath.Join(home, "AppData", "Roaming")
		}
		return "task-scheduler", taskName, filepath.Join(appData, "vibe-planet", "service", taskName+".xml"), nil

	default:
		return "", "", "", fmt.Errorf("unsupported operating system %q: vibe-planet-agent service supports Linux (systemd --user), macOS (launchd), and Windows (task-scheduler)", m.goos())
	}
}

func validateServiceName(name string) error {
	if name == "" || len(name) > 64 {
		return fmt.Errorf("invalid service name %q", name)
	}
	if strings.Contains(name, "..") {
		return fmt.Errorf("invalid service name %q: path traversal not allowed", name)
	}
	for i, r := range name {
		ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.'
		if !ok || (i == 0 && (r == '.' || r == '-')) {
			return fmt.Errorf("invalid service name %q: only alphanumeric, '.', '_', '-' allowed", name)
		}
	}
	return nil
}

func validateNoControlChars(field, val string) error {
	for _, r := range val {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("invalid %s: control characters are not allowed", field)
		}
	}
	return nil
}

func sanitizeEnvValue(val string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, val)
}

func quoteSystemdArg(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '%':
			b.WriteString(`%%`)
		default:
			b.WriteByte(s[i])
		}
	}
	b.WriteByte('"')
	return b.String()
}

func xmlEscape(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(s))
	return buf.String()
}

// Install writes the OS user service definition and enables/starts the agent daemon immediately.
func (m *ServiceManager) Install(ctx context.Context, opts ServiceOptions) (ServiceResult, error) {
	mgrName, svcName, svcPath, err := m.resolveService(opts.Name)
	if err != nil {
		return ServiceResult{}, err
	}

	execPath, err := m.execPath()
	if err != nil {
		return ServiceResult{}, err
	}

	stateDir := strings.TrimSpace(opts.StateDir)
	if stateDir == "" {
		stateDir = DefaultStateDir()
	}
	if err := validateNoControlChars("state-dir", stateDir); err != nil {
		return ServiceResult{}, err
	}
	if abs, err := filepath.Abs(stateDir); err == nil {
		stateDir = abs
	}

	var cleanRoots []string
	for _, root := range opts.AllowedRoots {
		r := strings.TrimSpace(root)
		if r == "" {
			continue
		}
		if err := validateNoControlChars("allowed root", r); err != nil {
			return ServiceResult{}, err
		}
		cleanRoots = append(cleanRoots, r)
	}

	if err := os.MkdirAll(filepath.Dir(svcPath), 0o700); err != nil {
		return ServiceResult{}, fmt.Errorf("create service directory: %w", err)
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return ServiceResult{}, fmt.Errorf("create state directory: %w", err)
	}

	envPath := sanitizeEnvValue(strings.TrimSpace(m.EnvPath))
	proxyEnv := mergeProxyEnvMaps(m.ProxyEnv, opts.ProxyEnv)

	switch mgrName {
	case "systemd":
		content := renderSystemdUnit(execPath, stateDir, cleanRoots, envPath, proxyEnv)
		if err := os.WriteFile(svcPath, []byte(content), 0o600); err != nil {
			return ServiceResult{}, fmt.Errorf("write systemd unit: %w", err)
		}
		if out, err := m.run(ctx, "systemctl", "--user", "daemon-reload"); err != nil {
			return ServiceResult{}, fmt.Errorf("systemctl --user daemon-reload failed: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		if out, err := m.run(ctx, "systemctl", "--user", "enable", svcName); err != nil {
			return ServiceResult{}, fmt.Errorf("systemctl --user enable failed: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		if out, err := m.run(ctx, "systemctl", "--user", "restart", svcName); err != nil {
			return ServiceResult{}, fmt.Errorf("systemctl --user restart failed: %w (%s)", err, strings.TrimSpace(string(out)))
		}

	case "launchd":
		content := renderLaunchdPlist(svcName, execPath, stateDir, cleanRoots, envPath, proxyEnv)
		if err := os.WriteFile(svcPath, []byte(content), 0o600); err != nil {
			return ServiceResult{}, fmt.Errorf("write launchd plist: %w", err)
		}
		domain := fmt.Sprintf("gui/%d", m.UID)
		// Best-effort bootout in case an older service definition is already loaded
		_, _ = m.run(ctx, "launchctl", "bootout", domain, svcPath)
		if out, err := m.run(ctx, "launchctl", "bootstrap", domain, svcPath); err != nil {
			return ServiceResult{}, fmt.Errorf("launchctl bootstrap failed: %w (%s)", err, strings.TrimSpace(string(out)))
		}

	case "task-scheduler":
		username := sanitizeEnvValue(strings.TrimSpace(m.Username))
		xmlContent := renderWindowsTaskXML(svcName, username, execPath, stateDir, cleanRoots)
		if err := os.WriteFile(svcPath, encodeUTF16LEWithBOM(xmlContent), 0o600); err != nil {
			return ServiceResult{}, fmt.Errorf("write windows task xml: %w", err)
		}
		_ = restrictOwnerOnly(svcPath, false)
		if out, err := m.run(ctx, "schtasks.exe", "/Create", "/TN", svcName, "/XML", svcPath, "/F"); err != nil {
			return ServiceResult{}, fmt.Errorf("schtasks /Create failed: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		if out, err := m.run(ctx, "schtasks.exe", "/Run", "/TN", svcName); err != nil {
			return ServiceResult{}, fmt.Errorf("schtasks /Run failed: %w (%s)", err, strings.TrimSpace(string(out)))
		}
	}

	return ServiceResult{
		Manager:     mgrName,
		ServiceName: svcName,
		ServicePath: svcPath,
		ExecPath:    execPath,
		StateDir:    stateDir,
	}, nil
}

// Uninstall stops, disables, and removes the OS user service definition.
func (m *ServiceManager) Uninstall(ctx context.Context, rawName string) error {
	mgrName, svcName, svcPath, err := m.resolveService(rawName)
	if err != nil {
		return err
	}

	switch mgrName {
	case "systemd":
		_, _ = m.run(ctx, "systemctl", "--user", "disable", "--now", svcName)
		if err := os.Remove(svcPath); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove systemd unit: %w", err)
		}
		if out, err := m.run(ctx, "systemctl", "--user", "daemon-reload"); err != nil {
			return fmt.Errorf("systemctl --user daemon-reload failed: %w (%s)", err, strings.TrimSpace(string(out)))
		}

	case "launchd":
		domain := fmt.Sprintf("gui/%d", m.UID)
		_, _ = m.run(ctx, "launchctl", "bootout", domain, svcPath)
		if err := os.Remove(svcPath); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove launchd plist: %w", err)
		}

	case "task-scheduler":
		_, _ = m.run(ctx, "schtasks.exe", "/End", "/TN", svcName)
		_, _ = m.run(ctx, "schtasks.exe", "/Delete", "/TN", svcName, "/F")
		if err := os.Remove(svcPath); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove windows task xml: %w", err)
		}
	}
	return nil
}

// Start starts the installed OS user service.
func (m *ServiceManager) Start(ctx context.Context, rawName string) error {
	mgrName, svcName, svcPath, err := m.resolveService(rawName)
	if err != nil {
		return err
	}
	switch mgrName {
	case "systemd":
		if out, err := m.run(ctx, "systemctl", "--user", "start", svcName); err != nil {
			return fmt.Errorf("systemctl --user start failed: %w (%s)", err, strings.TrimSpace(string(out)))
		}
	case "launchd":
		domain := fmt.Sprintf("gui/%d", m.UID)
		if out, err := m.run(ctx, "launchctl", "bootstrap", domain, svcPath); err != nil {
			return fmt.Errorf("launchctl bootstrap failed: %w (%s)", err, strings.TrimSpace(string(out)))
		}
	case "task-scheduler":
		if out, err := m.run(ctx, "schtasks.exe", "/Run", "/TN", svcName); err != nil {
			return fmt.Errorf("schtasks /Run failed: %w (%s)", err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

// Stop stops the installed OS user service.
func (m *ServiceManager) Stop(ctx context.Context, rawName string) error {
	mgrName, svcName, svcPath, err := m.resolveService(rawName)
	if err != nil {
		return err
	}
	switch mgrName {
	case "systemd":
		if out, err := m.run(ctx, "systemctl", "--user", "stop", svcName); err != nil {
			return fmt.Errorf("systemctl --user stop failed: %w (%s)", err, strings.TrimSpace(string(out)))
		}
	case "launchd":
		domain := fmt.Sprintf("gui/%d", m.UID)
		if out, err := m.run(ctx, "launchctl", "bootout", domain, svcPath); err != nil {
			return fmt.Errorf("launchctl bootout failed: %w (%s)", err, strings.TrimSpace(string(out)))
		}
	case "task-scheduler":
		if out, err := m.run(ctx, "schtasks.exe", "/End", "/TN", svcName); err != nil {
			return fmt.Errorf("schtasks /End failed: %w (%s)", err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

// Restart restarts the installed OS user service.
func (m *ServiceManager) Restart(ctx context.Context, rawName string) error {
	mgrName, svcName, svcPath, err := m.resolveService(rawName)
	if err != nil {
		return err
	}
	switch mgrName {
	case "systemd":
		if out, err := m.run(ctx, "systemctl", "--user", "restart", svcName); err != nil {
			return fmt.Errorf("systemctl --user restart failed: %w (%s)", err, strings.TrimSpace(string(out)))
		}
	case "launchd":
		target := fmt.Sprintf("gui/%d/%s", m.UID, svcName)
		if _, err := m.run(ctx, "launchctl", "kickstart", "-k", target); err != nil {
			domain := fmt.Sprintf("gui/%d", m.UID)
			_, _ = m.run(ctx, "launchctl", "bootout", domain, svcPath)
			if out, err2 := m.run(ctx, "launchctl", "bootstrap", domain, svcPath); err2 != nil {
				return fmt.Errorf("launchctl restart failed: %w (%s)", err2, strings.TrimSpace(string(out)))
			}
		}
	case "task-scheduler":
		// Best-effort end in case the task is not currently running
		_, _ = m.run(ctx, "schtasks.exe", "/End", "/TN", svcName)
		if out, err := m.run(ctx, "schtasks.exe", "/Run", "/TN", svcName); err != nil {
			return fmt.Errorf("schtasks /Run failed: %w (%s)", err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

// Status reports whether the OS user service is installed and currently running.
func (m *ServiceManager) Status(ctx context.Context, rawName string) (ServiceStatus, error) {
	mgrName, svcName, svcPath, err := m.resolveService(rawName)
	if err != nil {
		return ServiceStatus{}, err
	}

	st := ServiceStatus{
		Manager:     mgrName,
		ServiceName: svcName,
		ServicePath: svcPath,
		State:       "not-installed",
	}

	if _, err := os.Stat(svcPath); err != nil {
		if os.IsNotExist(err) {
			return st, nil
		}
		return st, err
	}
	st.Installed = true

	switch mgrName {
	case "systemd":
		out, err := m.run(ctx, "systemctl", "--user", "is-active", svcName)
		state := strings.TrimSpace(string(out))
		if state == "" {
			if err != nil {
				state = "inactive"
			} else {
				state = "active"
			}
		}
		st.State = state
		st.Running = err == nil && state == "active"

	case "launchd":
		target := fmt.Sprintf("gui/%d/%s", m.UID, svcName)
		out, err := m.run(ctx, "launchctl", "print", target)
		if err != nil {
			st.State = "stopped"
			st.Running = false
		} else if strings.Contains(string(out), "state = running") {
			st.State = "running"
			st.Running = true
		} else {
			st.State = "loaded"
			st.Running = false
		}

	case "task-scheduler":
		// Query locale-independent integer TASK_STATE (0=Unknown, 1=Disabled, 2=Queued, 3=Ready, 4=Running).
		// svcName is strictly validated by validateServiceName ([a-zA-Z0-9._-]).
		psCmd := fmt.Sprintf("[int](Get-ScheduledTask -TaskName '%s' -ErrorAction Stop).State", svcName)
		out, err := m.run(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", psCmd)
		if err != nil {
			st.State = "stopped"
			st.Running = false
		} else {
			st.State, st.Running = parseWindowsTaskState(string(out))
		}
	}

	return st, nil
}

// SyncServiceAfterDirChange checks if an OS user service is installed for stateDir.
// If the service definition has hardcoded `--roots`, it re-renders the service definition
// without `--roots` so the daemon follows agent.json dynamically, and restarts it unless
// opts.NoRestart is set. If opts.ForceRestart is true (and not opts.NoRestart), it restarts
// the installed service even when no unit file change was required.
func (m *ServiceManager) SyncServiceAfterDirChange(ctx context.Context, opts ServiceSyncOptions) (ServiceSyncResult, error) {
	st, err := m.Status(ctx, opts.ServiceName)
	if err != nil {
		return ServiceSyncResult{}, err
	}
	res := ServiceSyncResult{
		Manager:     st.Manager,
		ServiceName: st.ServiceName,
		ServicePath: st.ServicePath,
		Installed:   st.Installed,
		Running:     st.Running,
	}
	if !st.Installed {
		return res, nil
	}

	stateDir := strings.TrimSpace(opts.StateDir)
	if stateDir == "" {
		stateDir = DefaultStateDir()
	}
	if abs, err := filepath.Abs(stateDir); err == nil {
		stateDir = abs
	}

	raw, err := os.ReadFile(st.ServicePath)
	if err != nil {
		return res, fmt.Errorf("read service file: %w", err)
	}
	content := decodeTextFileAutoUTF16(raw)

	// Only touch the service if it manages this stateDir (or has no explicit --state-dir and uses default).
	if !serviceMatchesStateDir(content, stateDir) {
		return res, nil
	}

	hasHardcodedRoots := strings.Contains(content, "--roots")
	if hasHardcodedRoots {
		execPath, err := m.execPath()
		if err != nil {
			return res, err
		}
		if err := validateNoControlChars("state-dir", stateDir); err != nil {
			return res, err
		}
		envPath := sanitizeEnvValue(strings.TrimSpace(m.EnvPath))
		proxyEnv := mergeProxyEnvMaps(m.ProxyEnv, nil)
		var updatedBytes []byte
		switch st.Manager {
		case "systemd":
			updatedBytes = []byte(renderSystemdUnit(execPath, stateDir, nil, envPath, proxyEnv))
		case "launchd":
			updatedBytes = []byte(renderLaunchdPlist(st.ServiceName, execPath, stateDir, nil, envPath, proxyEnv))
		case "task-scheduler":
			username := sanitizeEnvValue(strings.TrimSpace(m.Username))
			updatedBytes = encodeUTF16LEWithBOM(renderWindowsTaskXML(st.ServiceName, username, execPath, stateDir, nil))
		}
		if len(updatedBytes) > 0 {
			if err := os.WriteFile(st.ServicePath, updatedBytes, 0o600); err != nil {
				return res, fmt.Errorf("update service file: %w", err)
			}
			_ = restrictOwnerOnly(st.ServicePath, false)
			res.UnitUpdated = true
			switch st.Manager {
			case "systemd":
				if out, err := m.run(ctx, "systemctl", "--user", "daemon-reload"); err != nil {
					return res, fmt.Errorf("systemctl --user daemon-reload failed: %w (%s)", err, strings.TrimSpace(string(out)))
				}
			case "task-scheduler":
				if out, err := m.run(ctx, "schtasks.exe", "/Create", "/TN", st.ServiceName, "/XML", st.ServicePath, "/F"); err != nil {
					return res, fmt.Errorf("schtasks /Create failed: %w (%s)", err, strings.TrimSpace(string(out)))
				}
			}
		}
	}

	if !opts.NoRestart && (opts.ForceRestart || (res.UnitUpdated && st.Running)) {
		if res.UnitUpdated && st.Manager == "launchd" {
			domain := fmt.Sprintf("gui/%d", m.UID)
			_, _ = m.run(ctx, "launchctl", "bootout", domain, st.ServicePath)
			if out, err := m.run(ctx, "launchctl", "bootstrap", domain, st.ServicePath); err != nil {
				return res, fmt.Errorf("launchctl bootstrap failed: %w (%s)", err, strings.TrimSpace(string(out)))
			}
			res.Restarted = true
		} else {
			if err := m.Restart(ctx, opts.ServiceName); err != nil {
				return res, err
			}
			res.Restarted = true
		}
	}
	return res, nil
}

func serviceMatchesStateDir(content, stateDir string) bool {
	if strings.Contains(content, quoteSystemdArg(stateDir)) ||
		strings.Contains(content, "<string>"+xmlEscape(stateDir)+"</string>") ||
		strings.Contains(content, xmlEscape(quoteWindowsArg(stateDir))) ||
		strings.Contains(content, xmlEscape(stateDir)) ||
		strings.Contains(content, stateDir) {
		return true
	}
	if !strings.Contains(content, "--state-dir") {
		defAbs, err := filepath.Abs(DefaultStateDir())
		if err == nil && pathEqualForOS(defAbs, stateDir) {
			return true
		}
	}
	return false
}

func mergeProxyEnvMaps(base, override map[string]string) map[string]string {
	if len(base) == 0 && len(override) == 0 {
		return nil
	}
	out := make(map[string]string, len(base)+len(override))
	for k, v := range base {
		ck := sanitizeEnvValue(strings.TrimSpace(k))
		cv := sanitizeEnvValue(strings.TrimSpace(v))
		if ck != "" && cv != "" && !strings.Contains(ck, "=") {
			out[ck] = cv
		}
	}
	for k, v := range override {
		ck := sanitizeEnvValue(strings.TrimSpace(k))
		cv := sanitizeEnvValue(strings.TrimSpace(v))
		if ck != "" && cv != "" && !strings.Contains(ck, "=") {
			out[ck] = cv
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func sortedEnvKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func renderSystemdUnit(execPath, stateDir string, allowedRoots []string, envPath string, proxyEnv map[string]string) string {
	var execArgs []string
	execArgs = append(execArgs, quoteSystemdArg(execPath), "run", "--state-dir", quoteSystemdArg(stateDir))
	if len(allowedRoots) > 0 {
		execArgs = append(execArgs, "--roots", quoteSystemdArg(strings.Join(allowedRoots, ",")))
	}

	var b strings.Builder
	b.WriteString("[Unit]\n")
	b.WriteString("Description=Vibe Planet Execution Agent\n")
	b.WriteString("After=network-online.target\n")
	b.WriteString("Wants=network-online.target\n\n")
	b.WriteString("[Service]\n")
	b.WriteString("Type=simple\n")
	b.WriteString("ExecStart=" + strings.Join(execArgs, " ") + "\n")
	b.WriteString("Restart=always\n")
	b.WriteString("RestartSec=5\n")
	if envPath != "" {
		b.WriteString("Environment=" + quoteSystemdArg("PATH="+envPath) + "\n")
	}
	for _, k := range sortedEnvKeys(proxyEnv) {
		b.WriteString("Environment=" + quoteSystemdArg(k+"="+proxyEnv[k]) + "\n")
	}
	b.WriteString("\n[Install]\n")
	b.WriteString("WantedBy=default.target\n")
	return b.String()
}

func renderLaunchdPlist(label, execPath, stateDir string, allowedRoots []string, envPath string, proxyEnv map[string]string) string {
	progArgs := []string{execPath, "run", "--state-dir", stateDir}
	if len(allowedRoots) > 0 {
		progArgs = append(progArgs, "--roots", strings.Join(allowedRoots, ","))
	}
	logPath := filepath.Join(stateDir, "agent.log")

	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	b.WriteString(`<plist version="1.0">` + "\n")
	b.WriteString("<dict>\n")
	b.WriteString("  <key>Label</key>\n")
	b.WriteString("  <string>" + xmlEscape(label) + "</string>\n")
	b.WriteString("  <key>ProgramArguments</key>\n")
	b.WriteString("  <array>\n")
	for _, arg := range progArgs {
		b.WriteString("    <string>" + xmlEscape(arg) + "</string>\n")
	}
	b.WriteString("  </array>\n")
	b.WriteString("  <key>RunAtLoad</key>\n")
	b.WriteString("  <true/>\n")
	b.WriteString("  <key>KeepAlive</key>\n")
	b.WriteString("  <true/>\n")
	b.WriteString("  <key>StandardOutPath</key>\n")
	b.WriteString("  <string>" + xmlEscape(logPath) + "</string>\n")
	b.WriteString("  <key>StandardErrorPath</key>\n")
	b.WriteString("  <string>" + xmlEscape(logPath) + "</string>\n")
	if envPath != "" || len(proxyEnv) > 0 {
		b.WriteString("  <key>EnvironmentVariables</key>\n")
		b.WriteString("  <dict>\n")
		if envPath != "" {
			b.WriteString("    <key>PATH</key>\n")
			b.WriteString("    <string>" + xmlEscape(envPath) + "</string>\n")
		}
		for _, k := range sortedEnvKeys(proxyEnv) {
			b.WriteString("    <key>" + xmlEscape(k) + "</key>\n")
			b.WriteString("    <string>" + xmlEscape(proxyEnv[k]) + "</string>\n")
		}
		b.WriteString("  </dict>\n")
	}
	b.WriteString("</dict>\n")
	b.WriteString("</plist>\n")
	return b.String()
}

func quoteWindowsArg(s string) string {
	if s == "" {
		return `""`
	}
	needsQuotes := false
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' || s[i] == '\t' || s[i] == '"' {
			needsQuotes = true
			break
		}
	}
	if !needsQuotes {
		return s
	}
	var b strings.Builder
	b.WriteByte('"')
	slashes := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			slashes++
		case '"':
			for j := 0; j < slashes*2; j++ {
				b.WriteByte('\\')
			}
			slashes = 0
			b.WriteString(`\"`)
		default:
			for j := 0; j < slashes; j++ {
				b.WriteByte('\\')
			}
			slashes = 0
			b.WriteByte(s[i])
		}
	}
	for j := 0; j < slashes*2; j++ {
		b.WriteByte('\\')
	}
	b.WriteByte('"')
	return b.String()
}

func renderWindowsTaskXML(taskName, username, execPath, stateDir string, allowedRoots []string) string {
	logPath := filepath.Join(stateDir, "agent.log")
	args := []string{
		"run",
		"--state-dir", quoteWindowsArg(stateDir),
		"--log-file", quoteWindowsArg(logPath),
	}
	if len(allowedRoots) > 0 {
		args = append(args, "--roots", quoteWindowsArg(strings.Join(allowedRoots, ",")))
	}

	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-16"?>` + "\r\n")
	b.WriteString(`<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">` + "\r\n")
	b.WriteString("  <RegistrationInfo>\r\n")
	if username != "" {
		b.WriteString("    <Author>" + xmlEscape(username) + "</Author>\r\n")
	}
	b.WriteString("    <Description>Vibe Planet Execution Agent (" + xmlEscape(taskName) + ")</Description>\r\n")
	b.WriteString("  </RegistrationInfo>\r\n")
	b.WriteString("  <Triggers>\r\n")
	b.WriteString("    <LogonTrigger>\r\n")
	b.WriteString("      <Enabled>true</Enabled>\r\n")
	if username != "" {
		b.WriteString("      <UserId>" + xmlEscape(username) + "</UserId>\r\n")
	}
	b.WriteString("    </LogonTrigger>\r\n")
	b.WriteString("  </Triggers>\r\n")
	b.WriteString("  <Principals>\r\n")
	b.WriteString(`    <Principal id="Author">` + "\r\n")
	if username != "" {
		b.WriteString("      <UserId>" + xmlEscape(username) + "</UserId>\r\n")
	}
	b.WriteString("      <LogonType>InteractiveToken</LogonType>\r\n")
	b.WriteString("      <RunLevel>LeastPrivilege</RunLevel>\r\n")
	b.WriteString("    </Principal>\r\n")
	b.WriteString("  </Principals>\r\n")
	b.WriteString("  <Settings>\r\n")
	b.WriteString("    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>\r\n")
	b.WriteString("    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>\r\n")
	b.WriteString("    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>\r\n")
	b.WriteString("    <AllowHardTerminate>true</AllowHardTerminate>\r\n")
	b.WriteString("    <StartWhenAvailable>true</StartWhenAvailable>\r\n")
	b.WriteString("    <RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>\r\n")
	b.WriteString("    <IdleSettings>\r\n")
	b.WriteString("      <StopOnIdleEnd>false</StopOnIdleEnd>\r\n")
	b.WriteString("      <RestartOnIdle>false</RestartOnIdle>\r\n")
	b.WriteString("    </IdleSettings>\r\n")
	b.WriteString("    <AllowStartOnDemand>true</AllowStartOnDemand>\r\n")
	b.WriteString("    <Enabled>true</Enabled>\r\n")
	b.WriteString("    <Hidden>true</Hidden>\r\n")
	b.WriteString("    <RunOnlyIfIdle>false</RunOnlyIfIdle>\r\n")
	b.WriteString("    <WakeToRun>false</WakeToRun>\r\n")
	b.WriteString("    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>\r\n")
	b.WriteString("    <Priority>7</Priority>\r\n")
	b.WriteString("    <RestartOnFailure>\r\n")
	b.WriteString("      <Interval>PT1M</Interval>\r\n")
	b.WriteString("      <Count>999</Count>\r\n")
	b.WriteString("    </RestartOnFailure>\r\n")
	b.WriteString("  </Settings>\r\n")
	b.WriteString(`  <Actions Context="Author">` + "\r\n")
	b.WriteString("    <Exec>\r\n")
	b.WriteString("      <Command>" + xmlEscape(execPath) + "</Command>\r\n")
	b.WriteString("      <Arguments>" + xmlEscape(strings.Join(args, " ")) + "</Arguments>\r\n")
	b.WriteString("    </Exec>\r\n")
	b.WriteString("  </Actions>\r\n")
	b.WriteString("</Task>\r\n")
	return b.String()
}

func parseWindowsTaskState(raw string) (state string, running bool) {
	s := strings.TrimSpace(raw)
	switch strings.ToLower(s) {
	case "4", "running", "実行中":
		return "running", true
	case "3", "ready", "準備完了":
		return "ready", false
	case "2", "queued":
		return "queued", false
	case "1", "disabled", "無効":
		return "disabled", false
	case "0", "unknown":
		return "unknown", false
	case "":
		return "unknown", false
	default:
		return strings.ToLower(s), false
	}
}

func encodeUTF16LEWithBOM(s string) []byte {
	encoded := utf16.Encode([]rune(s))
	out := make([]byte, 2+len(encoded)*2)
	out[0] = 0xFF
	out[1] = 0xFE
	for i, u := range encoded {
		out[2+i*2] = byte(u)
		out[2+i*2+1] = byte(u >> 8)
	}
	return out
}

func decodeTextFileAutoUTF16(raw []byte) string {
	if len(raw) >= 2 && raw[0] == 0xFF && raw[1] == 0xFE {
		n := (len(raw) - 2) / 2
		u16 := make([]uint16, n)
		for i := 0; i < n; i++ {
			u16[i] = uint16(raw[2+i*2]) | uint16(raw[2+i*2+1])<<8
		}
		return string(utf16.Decode(u16))
	}
	if len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF {
		n := (len(raw) - 2) / 2
		u16 := make([]uint16, n)
		for i := 0; i < n; i++ {
			u16[i] = uint16(raw[2+i*2])<<8 | uint16(raw[2+i*2+1])
		}
		return string(utf16.Decode(u16))
	}
	return string(raw)
}
