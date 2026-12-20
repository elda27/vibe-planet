package agent

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestChangeDirUpdatesAllowedRootsAndPersistsState(t *testing.T) {
	stateDir, _ := setupTestEnrolledAgent(t, "", "")
	dirA := t.TempDir()
	dirB := t.TempDir()
	dirC := t.TempDir()

	// Seed initial AllowedRoots
	st, err := LoadState(stateDir)
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	st.AllowedRoots = []string{dirA}
	if err := SaveState(stateDir, st); err != nil {
		t.Fatalf("SaveState: %v", err)
	}

	// 1. Default mode replaces AllowedRoots with new target directory
	res, err := ChangeDir(ChangeDirOptions{
		StateDir: stateDir,
		Dir:      dirB,
	})
	if err != nil {
		t.Fatalf("ChangeDir replace failed: %v", err)
	}
	if res.PreviousDir != dirA {
		t.Fatalf("PreviousDir = %q, want %q", res.PreviousDir, dirA)
	}
	if res.CurrentDir != dirB {
		t.Fatalf("CurrentDir = %q, want %q", res.CurrentDir, dirB)
	}
	if !reflect.DeepEqual(res.AllowedRoots, []string{dirB}) {
		t.Fatalf("AllowedRoots = %v, want [%s]", res.AllowedRoots, dirB)
	}

	// Verify persisted on disk with strict 0600 permissions
	loaded, err := LoadState(stateDir)
	if err != nil {
		t.Fatalf("LoadState after cd: %v", err)
	}
	if !reflect.DeepEqual(loaded.AllowedRoots, []string{dirB}) {
		t.Fatalf("persisted AllowedRoots = %v, want [%s]", loaded.AllowedRoots, dirB)
	}
	fi, err := os.Stat(filepath.Join(stateDir, "agent.json"))
	if err != nil {
		t.Fatalf("stat agent.json: %v", err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("agent.json perm = %04o, want 0600", fi.Mode().Perm())
	}

	// 2. --add mode prepends new directory as primary and keeps previous roots
	resAdd, err := ChangeDir(ChangeDirOptions{
		StateDir: stateDir,
		Dir:      dirC,
		Add:      true,
	})
	if err != nil {
		t.Fatalf("ChangeDir add failed: %v", err)
	}
	if resAdd.PreviousDir != dirB || resAdd.CurrentDir != dirC {
		t.Fatalf("unexpected PreviousDir/CurrentDir: %+v", resAdd)
	}
	wantAdd := []string{dirC, dirB}
	if !reflect.DeepEqual(resAdd.AllowedRoots, wantAdd) {
		t.Fatalf("AllowedRoots = %v, want %v", resAdd.AllowedRoots, wantAdd)
	}

	// 3. --add with already-present root moves it to front without duplicating
	resPromote, err := ChangeDir(ChangeDirOptions{
		StateDir: stateDir,
		Dir:      dirB,
		Add:      true,
	})
	if err != nil {
		t.Fatalf("ChangeDir promote failed: %v", err)
	}
	wantPromote := []string{dirB, dirC}
	if !reflect.DeepEqual(resPromote.AllowedRoots, wantPromote) {
		t.Fatalf("AllowedRoots after promote = %v, want %v", resPromote.AllowedRoots, wantPromote)
	}
}

func TestChangeDirDefaultsToCurrentWorkingDirectoryAndResolvesRelativePath(t *testing.T) {
	stateDir, _ := setupTestEnrolledAgent(t, "", "")
	workBase := t.TempDir()
	subDir := filepath.Join(workBase, "subproj")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("mkdir subproj: %v", err)
	}

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })
	if err := os.Chdir(workBase); err != nil {
		t.Fatalf("chdir: %v", err)
	}

	// Empty Dir uses current working directory
	res, err := ChangeDir(ChangeDirOptions{StateDir: stateDir})
	if err != nil {
		t.Fatalf("ChangeDir empty dir failed: %v", err)
	}
	expectedWD, _ := os.Getwd()
	if res.CurrentDir != expectedWD {
		t.Fatalf("CurrentDir = %q, want %q", res.CurrentDir, expectedWD)
	}

	// Relative path resolves to clean absolute path
	resRel, err := ChangeDir(ChangeDirOptions{StateDir: stateDir, Dir: "./subproj"})
	if err != nil {
		t.Fatalf("ChangeDir relative failed: %v", err)
	}
	wantSub := filepath.Join(expectedWD, "subproj")
	if resRel.CurrentDir != wantSub {
		t.Fatalf("CurrentDir = %q, want %q", resRel.CurrentDir, wantSub)
	}
}

// @owasp OWASP-A01-11, ASVS-V05-04
func TestChangeDirValidationAndSecurityBoundaries(t *testing.T) {
	stateDir, _ := setupTestEnrolledAgent(t, "", "")

	// 1. Reject non-existent path
	if _, err := ChangeDir(ChangeDirOptions{
		StateDir: stateDir,
		Dir:      filepath.Join(t.TempDir(), "does-not-exist"),
	}); err == nil {
		t.Fatal("expected error for non-existent directory")
	}

	// 2. Reject regular file (must be a directory)
	regularFile := filepath.Join(t.TempDir(), "not-a-dir.txt")
	if err := os.WriteFile(regularFile, []byte("hello"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	if _, err := ChangeDir(ChangeDirOptions{
		StateDir: stateDir,
		Dir:      regularFile,
	}); err == nil {
		t.Fatal("expected error when target is a regular file")
	}

	// 3. Reject control characters
	if _, err := ChangeDir(ChangeDirOptions{
		StateDir: stateDir,
		Dir:      "/tmp/evil\nExecStart=/bin/sh",
	}); err == nil {
		t.Fatal("expected error for control characters in directory path")
	}

	// 4. Reject agent credential stateDir itself and nested directories inside it
	if _, err := ChangeDir(ChangeDirOptions{
		StateDir: stateDir,
		Dir:      stateDir,
	}); err == nil {
		t.Fatal("expected error when setting directory to agent stateDir")
	}
	nestedState := filepath.Join(stateDir, "nested")
	if err := os.MkdirAll(nestedState, 0o700); err != nil {
		t.Fatalf("mkdir nested: %v", err)
	}
	if _, err := ChangeDir(ChangeDirOptions{
		StateDir: stateDir,
		Dir:      nestedState,
	}); err == nil {
		t.Fatal("expected error when setting directory inside agent stateDir")
	}

	// 5. Reject symlink pointing into agent stateDir
	linkDir := filepath.Join(t.TempDir(), "state-link")
	if err := os.Symlink(stateDir, linkDir); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if _, err := ChangeDir(ChangeDirOptions{
		StateDir: stateDir,
		Dir:      linkDir,
	}); err == nil {
		t.Fatal("expected error when target symlink points to agent stateDir")
	}

	// 6. Reject unenrolled stateDir
	if _, err := ChangeDir(ChangeDirOptions{
		StateDir: t.TempDir(),
		Dir:      t.TempDir(),
	}); err == nil {
		t.Fatal("expected error when agent is not enrolled")
	}
}

func TestDaemonReloadAllowedRootsFromDisk(t *testing.T) {
	stateDir, _ := setupTestEnrolledAgent(t, "", "")
	dirA := t.TempDir()
	dirB := t.TempDir()

	st, err := LoadState(stateDir)
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	st.AllowedRoots = []string{dirA}
	if err := SaveState(stateDir, st); err != nil {
		t.Fatalf("SaveState: %v", err)
	}

	// Daemon without explicit --roots tracks agent.json changes
	d := NewDaemon(stateDir, nil)
	changed, roots, err := d.reloadAllowedRootsFromDisk()
	if err != nil {
		t.Fatalf("initial reload failed: %v", err)
	}
	if !changed || !reflect.DeepEqual(roots, []string{dirA}) {
		t.Fatalf("initial reload = (%v, %v), want (true, [%s])", changed, roots, dirA)
	}

	// Second call with no disk change reports changed=false
	changed, _, err = d.reloadAllowedRootsFromDisk()
	if err != nil || changed {
		t.Fatalf("expected no change on second reload, got changed=%v err=%v", changed, err)
	}

	// Update via ChangeDir -> daemon detects new directory
	if _, err := ChangeDir(ChangeDirOptions{StateDir: stateDir, Dir: dirB}); err != nil {
		t.Fatalf("ChangeDir: %v", err)
	}
	changed, roots, err = d.reloadAllowedRootsFromDisk()
	if err != nil {
		t.Fatalf("reload after ChangeDir failed: %v", err)
	}
	if !changed || !reflect.DeepEqual(roots, []string{dirB}) {
		t.Fatalf("after ChangeDir reload = (%v, %v), want (true, [%s])", changed, roots, dirB)
	}
	if got := d.getAllowedRoots(); !reflect.DeepEqual(got, []string{dirB}) {
		t.Fatalf("daemon allowedRoots = %v, want [%s]", got, dirB)
	}

	// Verify resolveSessionWorkDir now resolves to dirB
	resolved, err := d.resolveSessionWorkDir("")
	if err != nil {
		t.Fatalf("resolveSessionWorkDir: %v", err)
	}
	evalB, _ := filepath.EvalSymlinks(dirB)
	if evalB == "" {
		evalB = dirB
	}
	if resolved != evalB {
		t.Fatalf("resolveSessionWorkDir() = %q, want %q", resolved, evalB)
	}

	// Daemon with explicit --roots does NOT override explicit roots on reload
	dExplicit := NewDaemon(stateDir, []string{dirA})
	changed, _, err = dExplicit.reloadAllowedRootsFromDisk()
	if err != nil || changed {
		t.Fatalf("explicit roots daemon should not reload from disk: changed=%v err=%v", changed, err)
	}
	if got := dExplicit.getAllowedRoots(); !reflect.DeepEqual(got, []string{dirA}) {
		t.Fatalf("explicit daemon allowedRoots = %v, want [%s]", got, dirA)
	}
}

func TestSyncServiceAfterDirChangeStripsHardcodedRootsAndRestarts(t *testing.T) {
	home := t.TempDir()
	stateDir := filepath.Join(home, "state")
	var calls []string
	mgr := &ServiceManager{
		GOOS:     "linux",
		HomeDir:  home,
		ExecPath: "/usr/local/bin/vibe-planet-agent",
		EnvPath:  "/usr/local/bin:/usr/bin",
		RunCmd: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			cmd := name + " " + strings.Join(args, " ")
			calls = append(calls, cmd)
			if name == "systemctl" && len(args) >= 2 && args[1] == "is-active" {
				return []byte("active\n"), nil
			}
			return []byte("ok"), nil
		},
	}

	// Install service WITH hardcoded --roots
	installRes, err := mgr.Install(context.Background(), ServiceOptions{
		StateDir:     stateDir,
		AllowedRoots: []string{"/old/root"},
	})
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	calls = nil

	// Sync after cd should strip hardcoded --roots and restart the service
	syncRes, err := mgr.SyncServiceAfterDirChange(context.Background(), ServiceSyncOptions{
		StateDir: stateDir,
	})
	if err != nil {
		t.Fatalf("SyncServiceAfterDirChange: %v", err)
	}
	if !syncRes.Installed || !syncRes.UnitUpdated || !syncRes.Restarted {
		t.Fatalf("unexpected sync result: %+v", syncRes)
	}
	rawUnit, err := os.ReadFile(installRes.ServicePath)
	if err != nil {
		t.Fatalf("read unit: %v", err)
	}
	if strings.Contains(string(rawUnit), "--roots") {
		t.Fatalf("expected hardcoded --roots to be removed from systemd unit:\n%s", string(rawUnit))
	}
	if !strings.Contains(string(rawUnit), stateDir) {
		t.Fatalf("expected stateDir to remain in systemd unit:\n%s", string(rawUnit))
	}
	if !containsSubstr(calls, "systemctl --user restart vibe-planet-agent.service") {
		t.Fatalf("expected service restart, got calls: %v", calls)
	}

	// Second sync (no hardcoded --roots, no ForceRestart) should NOT restart unnecessarily
	calls = nil
	syncRes2, err := mgr.SyncServiceAfterDirChange(context.Background(), ServiceSyncOptions{
		StateDir: stateDir,
	})
	if err != nil {
		t.Fatalf("second SyncServiceAfterDirChange: %v", err)
	}
	if !syncRes2.Installed || syncRes2.UnitUpdated || syncRes2.Restarted {
		t.Fatalf("expected no unit update or restart on second sync, got %+v", syncRes2)
	}

	// With ForceRestart=true, it should restart
	syncRes3, err := mgr.SyncServiceAfterDirChange(context.Background(), ServiceSyncOptions{
		StateDir:     stateDir,
		ForceRestart: true,
	})
	if err != nil {
		t.Fatalf("force restart SyncServiceAfterDirChange: %v", err)
	}
	if !syncRes3.Restarted {
		t.Fatalf("expected Restarted=true when ForceRestart=true, got %+v", syncRes3)
	}
}

func TestSyncServiceAfterDirChangeLaunchdAndNoRestart(t *testing.T) {
	home := t.TempDir()
	stateDir := filepath.Join(home, "state")
	var calls []string
	mgr := &ServiceManager{
		GOOS:     "darwin",
		HomeDir:  home,
		UID:      501,
		ExecPath: "/usr/local/bin/vibe-planet-agent",
		EnvPath:  "/usr/local/bin:/usr/bin",
		RunCmd: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			calls = append(calls, name+" "+strings.Join(args, " "))
			if name == "launchctl" && len(args) > 0 && args[0] == "print" {
				return []byte("state = running\n"), nil
			}
			return []byte("ok"), nil
		},
	}

	installRes, err := mgr.Install(context.Background(), ServiceOptions{
		StateDir:     stateDir,
		AllowedRoots: []string{"/old/mac/root"},
	})
	if err != nil {
		t.Fatalf("Install launchd: %v", err)
	}
	calls = nil

	// NoRestart=true still strips hardcoded --roots without restarting
	syncRes, err := mgr.SyncServiceAfterDirChange(context.Background(), ServiceSyncOptions{
		StateDir:  stateDir,
		NoRestart: true,
	})
	if err != nil {
		t.Fatalf("SyncServiceAfterDirChange launchd NoRestart: %v", err)
	}
	if !syncRes.UnitUpdated || syncRes.Restarted {
		t.Fatalf("expected UnitUpdated=true Restarted=false, got %+v", syncRes)
	}
	rawPlist, err := os.ReadFile(installRes.ServicePath)
	if err != nil {
		t.Fatalf("read plist: %v", err)
	}
	if strings.Contains(string(rawPlist), "--roots") {
		t.Fatalf("expected --roots removed from plist:\n%s", string(rawPlist))
	}
	if containsSubstr(calls, "bootstrap") {
		t.Fatalf("expected no launchctl bootstrap with NoRestart=true, got calls: %v", calls)
	}
}

func TestSyncServiceAfterDirChangeWindowsTaskScheduler(t *testing.T) {
	home := t.TempDir()
	appData := filepath.Join(home, "AppData", "Roaming")
	stateDir := filepath.Join(appData, "vibe-planet", "agent")
	var calls []string
	mgr := &ServiceManager{
		GOOS:       "windows",
		HomeDir:    home,
		AppDataDir: appData,
		Username:   `WINBOX\dev`,
		ExecPath:   `C:\Tools\vibe-planet-agent.exe`,
		RunCmd: func(_ context.Context, name string, args ...string) ([]byte, error) {
			calls = append(calls, name+" "+strings.Join(args, " "))
			if strings.EqualFold(name, "powershell.exe") {
				return []byte("4\r\n"), nil
			}
			return []byte("SUCCESS"), nil
		},
	}

	installRes, err := mgr.Install(context.Background(), ServiceOptions{
		StateDir:     stateDir,
		AllowedRoots: []string{`C:\old\root`},
	})
	if err != nil {
		t.Fatalf("Install windows task: %v", err)
	}
	calls = nil

	syncRes, err := mgr.SyncServiceAfterDirChange(context.Background(), ServiceSyncOptions{
		StateDir: stateDir,
	})
	if err != nil {
		t.Fatalf("SyncServiceAfterDirChange windows: %v", err)
	}
	if !syncRes.Installed || !syncRes.UnitUpdated || !syncRes.Restarted {
		t.Fatalf("unexpected windows sync result: %+v", syncRes)
	}
	rawXML, err := os.ReadFile(installRes.ServicePath)
	if err != nil {
		t.Fatalf("read windows xml: %v", err)
	}
	decoded := decodeTextFileAutoUTF16(rawXML)
	if strings.Contains(decoded, "--roots") {
		t.Fatalf("expected --roots stripped from windows task xml:\n%s", decoded)
	}
	if !containsSubstr(calls, "schtasks.exe /Create /TN VibePlanetAgent /XML "+installRes.ServicePath+" /F") {
		t.Fatalf("expected schtasks /Create re-registration, got calls: %v", calls)
	}
	if !containsSubstr(calls, "schtasks.exe /Run /TN VibePlanetAgent") {
		t.Fatalf("expected schtasks /Run restart, got calls: %v", calls)
	}
}

func containsSubstr(items []string, needle string) bool {
	for _, it := range items {
		if strings.Contains(it, needle) {
			return true
		}
	}
	return false
}
