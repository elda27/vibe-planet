package agent

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	defaultLinuxServiceName = "vibe-planet-agent.service"
	defaultMacServiceLabel  = "com.vibe-planet.agent"
)

// ServiceOptions configures OS daemon installation for vibe-planet-agent.
type ServiceOptions struct {
	Name         string
	StateDir     string
	AllowedRoots []string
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

// ServiceManager manages OS-level user background services (Linux systemd --user, macOS launchd).
type ServiceManager struct {
	GOOS          string
	HomeDir       string
	XDGConfigHome string
	UID           int
	ExecPath      string
	EnvPath       string
	RunCmd        func(ctx context.Context, name string, args ...string) ([]byte, error)
}

// DefaultServiceManager constructs a ServiceManager bound to the current host environment.
func DefaultServiceManager() *ServiceManager {
	home, _ := os.UserHomeDir()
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
		UID:           os.Getuid(),
		ExecPath:      execPath,
		EnvPath:       os.Getenv("PATH"),
		RunCmd: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, name, args...).CombinedOutput()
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
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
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
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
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

	default:
		return "", "", "", fmt.Errorf("unsupported operating system %q: vibe-planet-agent service supports Linux (systemd --user) and macOS (launchd)", m.goos())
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

	switch mgrName {
	case "systemd":
		content := renderSystemdUnit(execPath, stateDir, cleanRoots, envPath)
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
		content := renderLaunchdPlist(svcName, execPath, stateDir, cleanRoots, envPath)
		if err := os.WriteFile(svcPath, []byte(content), 0o600); err != nil {
			return ServiceResult{}, fmt.Errorf("write launchd plist: %w", err)
		}
		domain := fmt.Sprintf("gui/%d", m.UID)
		// Best-effort bootout in case an older service definition is already loaded
		_, _ = m.run(ctx, "launchctl", "bootout", domain, svcPath)
		if out, err := m.run(ctx, "launchctl", "bootstrap", domain, svcPath); err != nil {
			return ServiceResult{}, fmt.Errorf("launchctl bootstrap failed: %w (%s)", err, strings.TrimSpace(string(out)))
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
	}

	return st, nil
}

func renderSystemdUnit(execPath, stateDir string, allowedRoots []string, envPath string) string {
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
	b.WriteString("\n[Install]\n")
	b.WriteString("WantedBy=default.target\n")
	return b.String()
}

func renderLaunchdPlist(label, execPath, stateDir string, allowedRoots []string, envPath string) string {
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
	if envPath != "" {
		b.WriteString("  <key>EnvironmentVariables</key>\n")
		b.WriteString("  <dict>\n")
		b.WriteString("    <key>PATH</key>\n")
		b.WriteString("    <string>" + xmlEscape(envPath) + "</string>\n")
		b.WriteString("  </dict>\n")
	}
	b.WriteString("</dict>\n")
	b.WriteString("</plist>\n")
	return b.String()
}
