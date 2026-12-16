package agent

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type recordedCmd struct {
	name string
	args []string
}

func TestServiceInstallLinuxSystemd(t *testing.T) {
	home := t.TempDir()
	xdg := filepath.Join(home, ".config")
	stateDir := filepath.Join(home, ".vibe-planet-agent")

	var cmds []recordedCmd
	mgr := &ServiceManager{
		GOOS:          "linux",
		HomeDir:       home,
		XDGConfigHome: xdg,
		UID:           1000,
		ExecPath:      "/usr/local/bin/vibe-planet-agent",
		EnvPath:       "/home/dev/.local/bin:/usr/local/bin:/usr/bin",
		RunCmd: func(_ context.Context, name string, args ...string) ([]byte, error) {
			cmds = append(cmds, recordedCmd{name: name, args: append([]string(nil), args...)})
			return []byte("ok"), nil
		},
	}

	res, err := mgr.Install(context.Background(), ServiceOptions{
		StateDir:     stateDir,
		AllowedRoots: []string{"/home/dev/workspace", "/srv/repos"},
	})
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}

	wantPath := filepath.Join(xdg, "systemd", "user", "vibe-planet-agent.service")
	if res.ServicePath != wantPath {
		t.Fatalf("ServicePath = %q, want %q", res.ServicePath, wantPath)
	}
	if res.Manager != "systemd" {
		t.Fatalf("Manager = %q, want %q", res.Manager, "systemd")
	}

	info, err := os.Stat(wantPath)
	if err != nil {
		t.Fatalf("unit file not written: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("unit file perm = %o, want 0600", info.Mode().Perm())
	}

	raw, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	unit := string(raw)
	for _, wantSub := range []string{
		"[Unit]",
		"[Service]",
		"Type=simple",
		"Restart=always",
		`ExecStart="/usr/local/bin/vibe-planet-agent" run --state-dir "` + stateDir + `" --roots "/home/dev/workspace,/srv/repos"`,
		`Environment="PATH=/home/dev/.local/bin:/usr/local/bin:/usr/bin"`,
		"[Install]",
		"WantedBy=default.target",
	} {
		if !strings.Contains(unit, wantSub) {
			t.Errorf("unit file missing %q:\n%s", wantSub, unit)
		}
	}

	wantCmds := []recordedCmd{
		{name: "systemctl", args: []string{"--user", "daemon-reload"}},
		{name: "systemctl", args: []string{"--user", "enable", "vibe-planet-agent.service"}},
		{name: "systemctl", args: []string{"--user", "restart", "vibe-planet-agent.service"}},
	}
	if !reflect.DeepEqual(cmds, wantCmds) {
		t.Fatalf("executed commands = %#v, want %#v", cmds, wantCmds)
	}
}

func TestServiceInstallMacOSLaunchd(t *testing.T) {
	home := t.TempDir()
	stateDir := filepath.Join(home, ".vibe-planet-agent")

	var cmds []recordedCmd
	mgr := &ServiceManager{
		GOOS:     "darwin",
		HomeDir:  home,
		UID:      501,
		ExecPath: "/opt/homebrew/bin/vibe-planet-agent",
		EnvPath:  "/opt/homebrew/bin:/usr/local/bin:/usr/bin",
		RunCmd: func(_ context.Context, name string, args ...string) ([]byte, error) {
			cmds = append(cmds, recordedCmd{name: name, args: append([]string(nil), args...)})
			return []byte("ok"), nil
		},
	}

	res, err := mgr.Install(context.Background(), ServiceOptions{
		StateDir: stateDir,
	})
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}

	wantPath := filepath.Join(home, "Library", "LaunchAgents", "com.vibe-planet.agent.plist")
	if res.ServicePath != wantPath {
		t.Fatalf("ServicePath = %q, want %q", res.ServicePath, wantPath)
	}
	if res.Manager != "launchd" {
		t.Fatalf("Manager = %q, want %q", res.Manager, "launchd")
	}

	info, err := os.Stat(wantPath)
	if err != nil {
		t.Fatalf("plist file not written: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("plist perm = %o, want 0600", info.Mode().Perm())
	}

	raw, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	plist := string(raw)
	for _, wantSub := range []string{
		"<key>Label</key>",
		"<string>com.vibe-planet.agent</string>",
		"<key>ProgramArguments</key>",
		"<string>/opt/homebrew/bin/vibe-planet-agent</string>",
		"<string>run</string>",
		"<string>--state-dir</string>",
		"<string>" + stateDir + "</string>",
		"<key>RunAtLoad</key>",
		"<true/>",
		"<key>KeepAlive</key>",
		"<key>StandardOutPath</key>",
		"<string>" + filepath.Join(stateDir, "agent.log") + "</string>",
		"<key>EnvironmentVariables</key>",
		"<key>PATH</key>",
		"<string>/opt/homebrew/bin:/usr/local/bin:/usr/bin</string>",
	} {
		if !strings.Contains(plist, wantSub) {
			t.Errorf("plist missing %q:\n%s", wantSub, plist)
		}
	}

	wantCmds := []recordedCmd{
		{name: "launchctl", args: []string{"bootout", "gui/501", wantPath}},
		{name: "launchctl", args: []string{"bootstrap", "gui/501", wantPath}},
	}
	if !reflect.DeepEqual(cmds, wantCmds) {
		t.Fatalf("executed commands = %#v, want %#v", cmds, wantCmds)
	}
}

func TestServiceUninstallStatusAndLifecycle(t *testing.T) {
	t.Run("linux systemd lifecycle", func(t *testing.T) {
		home := t.TempDir()
		xdg := filepath.Join(home, ".config")
		stateDir := filepath.Join(home, ".vibe-planet-agent")

		var cmds []recordedCmd
		mgr := &ServiceManager{
			GOOS:          "linux",
			HomeDir:       home,
			XDGConfigHome: xdg,
			UID:           1000,
			ExecPath:      "/usr/local/bin/vibe-planet-agent",
			RunCmd: func(_ context.Context, name string, args ...string) ([]byte, error) {
				cmds = append(cmds, recordedCmd{name: name, args: append([]string(nil), args...)})
				if len(args) >= 2 && args[1] == "is-active" {
					return []byte("active\n"), nil
				}
				return []byte("ok"), nil
			},
		}

		st, err := mgr.Status(context.Background(), "")
		if err != nil {
			t.Fatalf("Status before install: %v", err)
		}
		if st.Installed {
			t.Fatalf("expected Installed=false before install")
		}

		res, err := mgr.Install(context.Background(), ServiceOptions{StateDir: stateDir})
		if err != nil {
			t.Fatalf("Install: %v", err)
		}

		cmds = nil
		st, err = mgr.Status(context.Background(), "")
		if err != nil {
			t.Fatalf("Status after install: %v", err)
		}
		if !st.Installed || !st.Running || st.State != "active" {
			t.Fatalf("unexpected status after install: %+v", st)
		}

		cmds = nil
		if err := mgr.Stop(context.Background(), ""); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		if err := mgr.Start(context.Background(), ""); err != nil {
			t.Fatalf("Start: %v", err)
		}
		if err := mgr.Restart(context.Background(), ""); err != nil {
			t.Fatalf("Restart: %v", err)
		}
		wantLifecycle := []recordedCmd{
			{name: "systemctl", args: []string{"--user", "stop", "vibe-planet-agent.service"}},
			{name: "systemctl", args: []string{"--user", "start", "vibe-planet-agent.service"}},
			{name: "systemctl", args: []string{"--user", "restart", "vibe-planet-agent.service"}},
		}
		if !reflect.DeepEqual(cmds, wantLifecycle) {
			t.Fatalf("lifecycle commands = %#v, want %#v", cmds, wantLifecycle)
		}

		cmds = nil
		if err := mgr.Uninstall(context.Background(), ""); err != nil {
			t.Fatalf("Uninstall: %v", err)
		}
		if _, err := os.Stat(res.ServicePath); !os.IsNotExist(err) {
			t.Fatalf("expected unit file to be deleted, stat err=%v", err)
		}
		wantUninstall := []recordedCmd{
			{name: "systemctl", args: []string{"--user", "disable", "--now", "vibe-planet-agent.service"}},
			{name: "systemctl", args: []string{"--user", "daemon-reload"}},
		}
		if !reflect.DeepEqual(cmds, wantUninstall) {
			t.Fatalf("uninstall commands = %#v, want %#v", cmds, wantUninstall)
		}
	})

	t.Run("macos launchd uninstall", func(t *testing.T) {
		home := t.TempDir()
		stateDir := filepath.Join(home, ".vibe-planet-agent")

		var cmds []recordedCmd
		mgr := &ServiceManager{
			GOOS:     "darwin",
			HomeDir:  home,
			UID:      501,
			ExecPath: "/usr/local/bin/vibe-planet-agent",
			RunCmd: func(_ context.Context, name string, args ...string) ([]byte, error) {
				cmds = append(cmds, recordedCmd{name: name, args: append([]string(nil), args...)})
				return []byte("state = running\n"), nil
			},
		}

		res, err := mgr.Install(context.Background(), ServiceOptions{StateDir: stateDir})
		if err != nil {
			t.Fatalf("Install: %v", err)
		}

		cmds = nil
		if err := mgr.Uninstall(context.Background(), ""); err != nil {
			t.Fatalf("Uninstall: %v", err)
		}
		if _, err := os.Stat(res.ServicePath); !os.IsNotExist(err) {
			t.Fatalf("expected plist to be deleted, stat err=%v", err)
		}
		wantUninstall := []recordedCmd{
			{name: "launchctl", args: []string{"bootout", "gui/501", res.ServicePath}},
		}
		if !reflect.DeepEqual(cmds, wantUninstall) {
			t.Fatalf("uninstall commands = %#v, want %#v", cmds, wantUninstall)
		}
	})
}

// @owasp OWASP-A05-02, ASVS-V01-02
func TestServiceRejectsUnsafeInputAndEscapesConfig(t *testing.T) {
	home := t.TempDir()

	// Reject path traversal / newline in service name
	mgr := &ServiceManager{
		GOOS:     "linux",
		HomeDir:  home,
		ExecPath: "/usr/local/bin/vibe-planet-agent",
		RunCmd:   func(context.Context, string, ...string) ([]byte, error) { return nil, nil },
	}
	for _, badName := range []string{"../evil", "foo/bar", "bad name", "bad\nExecStart=/bin/sh"} {
		if _, err := mgr.Install(context.Background(), ServiceOptions{
			Name:     badName,
			StateDir: filepath.Join(home, "state"),
		}); err == nil {
			t.Fatalf("expected Install to reject unsafe service name %q", badName)
		}
	}

	// Reject newline in StateDir or AllowedRoots (systemd directive injection prevention)
	if _, err := mgr.Install(context.Background(), ServiceOptions{
		StateDir: filepath.Join(home, "state\nExecStart=/bin/sh"),
	}); err == nil {
		t.Fatalf("expected Install to reject newline in StateDir")
	}
	if _, err := mgr.Install(context.Background(), ServiceOptions{
		StateDir:     filepath.Join(home, "state"),
		AllowedRoots: []string{"/safe", "/evil\nExecStartPre=/bin/sh"},
	}); err == nil {
		t.Fatalf("expected Install to reject newline in AllowedRoots")
	}

	// Escape XML special chars in macOS launchd plist
	macMgr := &ServiceManager{
		GOOS:     "darwin",
		HomeDir:  home,
		UID:      501,
		ExecPath: `/Applications/Vibe & "Planet"/vibe-planet-agent`,
		EnvPath:  `/opt/bin:/tmp/<test>&dir`,
		RunCmd:   func(context.Context, string, ...string) ([]byte, error) { return nil, nil },
	}
	res, err := macMgr.Install(context.Background(), ServiceOptions{
		StateDir: filepath.Join(home, "state"),
	})
	if err != nil {
		t.Fatalf("macOS Install with special chars failed: %v", err)
	}
	raw, err := os.ReadFile(res.ServicePath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	plist := string(raw)
	if !strings.Contains(plist, `/Applications/Vibe &amp; &#34;Planet&#34;/vibe-planet-agent`) &&
		!strings.Contains(plist, `/Applications/Vibe &amp; &quot;Planet&quot;/vibe-planet-agent`) {
		t.Fatalf("expected XML-escaped ExecPath in plist:\n%s", plist)
	}
	if strings.Contains(plist, `<test>`) {
		t.Fatalf("expected XML-escaped EnvPath in plist:\n%s", plist)
	}

	// Unsupported OS returns clear error
	winMgr := &ServiceManager{
		GOOS:     "windows",
		HomeDir:  home,
		ExecPath: `C:\vibe-planet-agent.exe`,
		RunCmd:   func(context.Context, string, ...string) ([]byte, error) { return nil, nil },
	}
	if _, err := winMgr.Install(context.Background(), ServiceOptions{
		StateDir: filepath.Join(home, "state"),
	}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "unsupported") {
		t.Fatalf("expected unsupported OS error on windows, got %v", err)
	}
}
