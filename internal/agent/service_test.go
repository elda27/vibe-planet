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

	// Escape XML special chars in Windows Task Scheduler XML
	winMgr := &ServiceManager{
		GOOS:       "windows",
		HomeDir:    home,
		AppDataDir: filepath.Join(home, "AppData", "Roaming"),
		Username:   `DEVPC\alice`,
		ExecPath:   `C:\Program Files\Vibe & "Planet"\vibe-planet-agent.exe`,
		RunCmd:     func(context.Context, string, ...string) ([]byte, error) { return nil, nil },
	}
	winRes, err := winMgr.Install(context.Background(), ServiceOptions{
		StateDir: filepath.Join(home, "state"),
	})
	if err != nil {
		t.Fatalf("windows Install with special chars failed: %v", err)
	}
	winRaw, err := os.ReadFile(winRes.ServicePath)
	if err != nil {
		t.Fatalf("ReadFile windows task xml: %v", err)
	}
	winXML := decodeTextFileAutoUTF16(winRaw)
	if !strings.Contains(winXML, `Vibe &amp;`) {
		t.Fatalf("expected XML-escaped ExecPath in Windows task XML:\n%s", winXML)
	}
	if _, err := winMgr.Install(context.Background(), ServiceOptions{
		StateDir: filepath.Join(home, "state\n<Evil/>"),
	}); err == nil {
		t.Fatal("expected Windows Install to reject control characters in StateDir")
	}

	// Unsupported OS returns clear error
	unsupportedMgr := &ServiceManager{
		GOOS:     "plan9",
		HomeDir:  home,
		ExecPath: `/bin/vibe-planet-agent`,
		RunCmd:   func(context.Context, string, ...string) ([]byte, error) { return nil, nil },
	}
	if _, err := unsupportedMgr.Install(context.Background(), ServiceOptions{
		StateDir: filepath.Join(home, "state"),
	}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "unsupported") {
		t.Fatalf("expected unsupported OS error on plan9, got %v", err)
	}
}

func TestServiceInstallAndLifecycleWindowsTaskScheduler(t *testing.T) {
	home := t.TempDir()
	appData := filepath.Join(home, "AppData", "Roaming")
	stateDir := filepath.Join(appData, "vibe-planet", "agent")

	var cmds []recordedCmd
	stateResp := "4\r\n"
	mgr := &ServiceManager{
		GOOS:       "windows",
		HomeDir:    home,
		AppDataDir: appData,
		Username:   `WORKSTATION\dev`,
		ExecPath:   `C:\Users\dev\.local\bin\vibe-planet-agent.exe`,
		RunCmd: func(_ context.Context, name string, args ...string) ([]byte, error) {
			cmds = append(cmds, recordedCmd{name: name, args: append([]string(nil), args...)})
			if strings.EqualFold(name, "powershell.exe") {
				return []byte(stateResp), nil
			}
			return []byte("SUCCESS"), nil
		},
	}

	st0, err := mgr.Status(context.Background(), "")
	if err != nil {
		t.Fatalf("Status before install: %v", err)
	}
	if st0.Installed || st0.Manager != "task-scheduler" || st0.ServiceName != "VibePlanetAgent" {
		t.Fatalf("unexpected pre-install status: %+v", st0)
	}

	res, err := mgr.Install(context.Background(), ServiceOptions{
		StateDir:     stateDir,
		AllowedRoots: []string{`C:\Users\dev\workspace`, `D:\repos`},
	})
	if err != nil {
		t.Fatalf("Windows Install failed: %v", err)
	}
	wantPath := filepath.Join(appData, "vibe-planet", "service", "VibePlanetAgent.xml")
	if res.Manager != "task-scheduler" || res.ServiceName != "VibePlanetAgent" || res.ServicePath != wantPath {
		t.Fatalf("unexpected Windows ServiceResult: %+v", res)
	}

	raw, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatalf("ReadFile task xml: %v", err)
	}
	// Must be UTF-16 LE with BOM as required by schtasks /Create /XML
	if len(raw) < 2 || raw[0] != 0xFF || raw[1] != 0xFE {
		t.Fatalf("expected UTF-16 LE BOM (0xFF 0xFE), got %x", raw[:min(4, len(raw))])
	}
	xmlText := decodeTextFileAutoUTF16(raw)
	for _, wantSub := range []string{
		`<?xml version="1.0" encoding="UTF-16"?>`,
		`<LogonTrigger>`,
		`<UserId>WORKSTATION\dev</UserId>`,
		`<LogonType>InteractiveToken</LogonType>`,
		`<RunLevel>LeastPrivilege</RunLevel>`,
		`<Hidden>true</Hidden>`,
		`<ExecutionTimeLimit>PT0S</ExecutionTimeLimit>`,
		`<RestartOnFailure>`,
		`<Command>` + res.ExecPath + `</Command>`,
		`--state-dir`,
		`--log-file`,
		`--roots`,
	} {
		if !strings.Contains(xmlText, wantSub) {
			t.Errorf("Windows task XML missing %q:\n%s", wantSub, xmlText)
		}
	}

	wantInstallCmds := []recordedCmd{
		{name: "schtasks.exe", args: []string{"/Create", "/TN", "VibePlanetAgent", "/XML", wantPath, "/F"}},
		{name: "schtasks.exe", args: []string{"/Run", "/TN", "VibePlanetAgent"}},
	}
	if !reflect.DeepEqual(cmds, wantInstallCmds) {
		t.Fatalf("install commands = %#v, want %#v", cmds, wantInstallCmds)
	}

	// Status when running (state=4)
	cmds = nil
	st1, err := mgr.Status(context.Background(), "")
	if err != nil {
		t.Fatalf("Status after install: %v", err)
	}
	if !st1.Installed || !st1.Running || st1.State != "running" {
		t.Fatalf("unexpected running status: %+v", st1)
	}

	// Status when ready/stopped (state=3)
	stateResp = "3\r\n"
	st2, err := mgr.Status(context.Background(), "")
	if err != nil {
		t.Fatalf("Status ready: %v", err)
	}
	if !st2.Installed || st2.Running || st2.State != "ready" {
		t.Fatalf("unexpected ready status: %+v", st2)
	}

	// Stop, Start, Restart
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
		{name: "schtasks.exe", args: []string{"/End", "/TN", "VibePlanetAgent"}},
		{name: "schtasks.exe", args: []string{"/Run", "/TN", "VibePlanetAgent"}},
		{name: "schtasks.exe", args: []string{"/End", "/TN", "VibePlanetAgent"}},
		{name: "schtasks.exe", args: []string{"/Run", "/TN", "VibePlanetAgent"}},
	}
	if !reflect.DeepEqual(cmds, wantLifecycle) {
		t.Fatalf("lifecycle commands = %#v, want %#v", cmds, wantLifecycle)
	}

	// Uninstall
	cmds = nil
	if err := mgr.Uninstall(context.Background(), ""); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	if _, err := os.Stat(wantPath); !os.IsNotExist(err) {
		t.Fatalf("expected task xml removed, stat err=%v", err)
	}
	wantUninstall := []recordedCmd{
		{name: "schtasks.exe", args: []string{"/End", "/TN", "VibePlanetAgent"}},
		{name: "schtasks.exe", args: []string{"/Delete", "/TN", "VibePlanetAgent", "/F"}},
	}
	if !reflect.DeepEqual(cmds, wantUninstall) {
		t.Fatalf("uninstall commands = %#v, want %#v", cmds, wantUninstall)
	}
}
