package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elda27/vibe-planet/internal/agentdist"
	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/config"
	"github.com/elda27/vibe-planet/internal/store"
)

// @owasp OWASP-A05-02, ASVS-V01-02
func TestBuildEnrollmentCommands(t *testing.T) {
	fg, daemon := buildEnrollmentCommands(
		"https://vibe-planet-agent.example.com",
		"https://agent.vibe-planet.example.com",
		"deadbeef0123456789",
		"devbox-01",
		"vpe_secret123",
	)

	wantBase := "vibe-planet-agent enroll --server 'https://vibe-planet-agent.example.com' --mtls-server 'https://agent.vibe-planet.example.com' --ca-sha256 deadbeef0123456789 --name 'devbox-01' --token vpe_secret123"
	if fg != wantBase+" && vibe-planet-agent run" {
		t.Fatalf("unexpected foreground command:\ngot:  %s\nwant: %s", fg, wantBase+" && vibe-planet-agent run")
	}
	if daemon != wantBase+" && vibe-planet-agent service install" {
		t.Fatalf("unexpected daemon command:\ngot:  %s\nwant: %s", daemon, wantBase+" && vibe-planet-agent service install")
	}

	// Shell metacharacters must be safely quoted in both commands
	fgUnsafe, daemonUnsafe := buildEnrollmentCommands(
		"https://relay.example.com",
		"https://mtls.example.com",
		"cafebabe",
		"$(id)`whoami`'evil'",
		"vpe_tok",
	)
	for label, cmd := range map[string]string{"foreground": fgUnsafe, "daemon": daemonUnsafe} {
		if !strings.Contains(cmd, `--name '$(id)`+"`whoami`"+`'\''evil'\'''`) {
			t.Fatalf("%s command did not safely single-quote agent name: %s", label, cmd)
		}
	}
}

// @owasp OWASP-A05-02, ASVS-V01-02
func TestBuildPowerShellEnrollmentCommands(t *testing.T) {
	fg, daemon := buildPowerShellEnrollmentCommands(
		"https://vibe-planet-agent.example.com",
		"https://agent.vibe-planet.example.com",
		"deadbeef0123456789",
		"win-devbox",
		"vpe_secret123",
	)

	wantBase := `.\vibe-planet-agent.exe enroll --server 'https://vibe-planet-agent.example.com' --mtls-server 'https://agent.vibe-planet.example.com' --ca-sha256 deadbeef0123456789 --name 'win-devbox' --token vpe_secret123`
	if fg != wantBase+`; if ($?) { .\vibe-planet-agent.exe run }` {
		t.Fatalf("unexpected PowerShell foreground command:\ngot:  %s\nwant: %s", fg, wantBase+`; if ($?) { .\vibe-planet-agent.exe run }`)
	}
	if daemon != wantBase+`; if ($?) { .\vibe-planet-agent.exe service install }` {
		t.Fatalf("unexpected PowerShell daemon command:\ngot:  %s\nwant: %s", daemon, wantBase+`; if ($?) { .\vibe-planet-agent.exe service install }`)
	}

	// PowerShell single-quote escaping neutralizes single quotes, subexpressions, and backticks
	fgUnsafe, daemonUnsafe := buildPowerShellEnrollmentCommands(
		"https://relay.example.com",
		"https://mtls.example.com",
		"cafebabe",
		"$(whoami)`calc`'evil'",
		"vpe_tok",
	)
	for label, cmd := range map[string]string{"ps_foreground": fgUnsafe, "ps_daemon": daemonUnsafe} {
		if !strings.Contains(cmd, `--name '$(whoami)`+"`calc`"+`''evil'''`) {
			t.Fatalf("%s command did not safely PowerShell-single-quote agent name: %s", label, cmd)
		}
	}

	// Bundled Windows PowerShell download + SHA-256 verification script
	winAmd64SHA := strings.Repeat("c", 64)
	winArm64SHA := strings.Repeat("d", 64)
	cmds := buildEnrollmentCommandsWithReleases(
		"https://vibe-planet-agent.example.com/",
		"https://vibe-planet-agent.example.com",
		"https://agent.vibe-planet.example.com",
		"deadbeef0123456789",
		"$(whoami)`calc`'evil'",
		"vpe_secret123",
		[]agentdist.Release{
			{OS: "linux", Arch: "amd64", SHA256: strings.Repeat("a", 64)},
			{OS: "windows", Arch: "amd64", SHA256: winAmd64SHA},
			{OS: "windows", Arch: "arm64", SHA256: winArm64SHA},
		},
	)
	if !cmds.PowerShellDownloadIncluded {
		t.Fatal("expected PowerShellDownloadIncluded=true when Windows releases exist")
	}
	if len(cmds.WindowsPlatforms) != 2 || cmds.WindowsPlatforms[0] != "windows/amd64" || cmds.WindowsPlatforms[1] != "windows/arm64" {
		t.Fatalf("unexpected WindowsPlatforms: %v", cmds.WindowsPlatforms)
	}
	for label, cmd := range map[string]string{
		"ps_bundled_fg":     cmds.PowerShellCommand,
		"ps_bundled_daemon": cmds.PowerShellDaemonCommand,
	} {
		for _, wantSub := range []string{
			`$ErrorActionPreference = 'Stop'`,
			`'windows/amd64' { '` + winAmd64SHA + `' }`,
			`'windows/arm64' { '` + winArm64SHA + `' }`,
			`Invoke-WebRequest -UseBasicParsing`,
			`Get-FileHash -Algorithm SHA256`,
			`SHA-256 mismatch`,
			`'https://vibe-planet-agent.example.com'`,
			`--name '$(whoami)` + "`calc`" + `''evil'''`,
		} {
			if !strings.Contains(cmd, wantSub) {
				t.Errorf("%s missing expected fragment %q:\n%s", label, wantSub, cmd)
			}
		}
	}
	if !strings.Contains(cmds.PowerShellCommand, `& $bin run`) {
		t.Fatalf("expected PowerShell foreground command to run downloaded binary:\n%s", cmds.PowerShellCommand)
	}
	if !strings.Contains(cmds.PowerShellDaemonCommand, `& $bin service install`) {
		t.Fatalf("expected PowerShell daemon command to run service install:\n%s", cmds.PowerShellDaemonCommand)
	}
}

// @owasp OWASP-A05-02, OWASP-A08-05, ASVS-V01-02, ASVS-V15-08
func TestBuildEnrollmentCommandsWithReleases(t *testing.T) {
	linuxSHA := strings.Repeat("a", 64)
	darwinSHA := strings.Repeat("b", 64)

	releases := []agentdist.Release{
		{OS: "linux", Arch: "amd64", SHA256: linuxSHA},
		{OS: "darwin", Arch: "arm64", SHA256: darwinSHA},
		// Windows binaries are not runnable from POSIX sh and must not appear in the Unix case table.
		{OS: "windows", Arch: "amd64", SHA256: linuxSHA},
		// Malformed entries must be silently dropped so untrusted metadata can never break shell syntax.
		{OS: "linux;id", Arch: "amd64", SHA256: linuxSHA},
		{OS: "linux", Arch: "arm64", SHA256: "not-a-valid-sha256"},
	}

	cmds := buildEnrollmentCommandsWithReleases(
		"https://vibe-planet-agent.example.com/",
		"https://vibe-planet-agent.example.com",
		"https://agent.vibe-planet.example.com",
		"deadbeef0123456789",
		"$(id)`whoami`'evil'",
		"vpe_secret123",
		releases,
	)

	if !cmds.DownloadIncluded {
		t.Fatalf("expected DownloadIncluded=true when valid releases are provided")
	}
	if len(cmds.Platforms) != 2 || cmds.Platforms[0] != "darwin/arm64" || cmds.Platforms[1] != "linux/amd64" {
		t.Fatalf("unexpected sorted valid platforms: %v", cmds.Platforms)
	}

	wantEnrollOnlyBase := "vibe-planet-agent enroll --server 'https://vibe-planet-agent.example.com' --mtls-server 'https://agent.vibe-planet.example.com' --ca-sha256 deadbeef0123456789 --name '$(id)`whoami`'\\''evil'\\''' --token vpe_secret123"
	if cmds.EnrollOnlyCommand != wantEnrollOnlyBase+" && vibe-planet-agent run" {
		t.Fatalf("unexpected enroll-only foreground command: %s", cmds.EnrollOnlyCommand)
	}
	if cmds.EnrollOnlyDaemonCommand != wantEnrollOnlyBase+" && vibe-planet-agent service install" {
		t.Fatalf("unexpected enroll-only daemon command: %s", cmds.EnrollOnlyDaemonCommand)
	}

	for label, cmd := range map[string]string{
		"foreground": cmds.Command,
		"daemon":     cmds.DaemonCommand,
	} {
		for _, wantSub := range []string{
			"(set -eu",
			"darwin/arm64) WANT=" + darwinSHA + ";;",
			"linux/amd64) WANT=" + linuxSHA + ";;",
			`'https://vibe-planet-agent.example.com'"/api/v1/agents/releases/${OS}/${ARCH}/download"`,
			`DIR="${VP_INSTALL_DIR:-$HOME/.local/bin}"`,
			`--name '$(id)` + "`whoami`" + `'\''evil'\'''`,
			`--ca-sha256 deadbeef0123456789`,
			`--token vpe_secret123`,
		} {
			if !strings.Contains(cmd, wantSub) {
				t.Errorf("%s command missing expected fragment %q:\n%s", label, wantSub, cmd)
			}
		}
		if strings.Contains(cmd, "linux;id") || strings.Contains(cmd, "not-a-valid-sha256") {
			t.Errorf("%s command leaked malformed release entry:\n%s", label, cmd)
		}
	}
	if !strings.HasSuffix(cmds.Command, `&& "$BIN" run)`) {
		t.Fatalf("foreground command should end with running downloaded binary: %s", cmds.Command)
	}
	if !strings.HasSuffix(cmds.DaemonCommand, `&& "$BIN" service install)`) {
		t.Fatalf("daemon command should end with service install using downloaded binary: %s", cmds.DaemonCommand)
	}

	// Falls back to enroll-only when no releases exist or download base URL is empty
	noRel := buildEnrollmentCommandsWithReleases(
		"https://vibe-planet-agent.example.com",
		"https://vibe-planet-agent.example.com",
		"https://agent.vibe-planet.example.com",
		"deadbeef0123456789",
		"devbox-01",
		"vpe_secret123",
		nil,
	)
	if noRel.DownloadIncluded {
		t.Fatalf("expected DownloadIncluded=false when releases is empty")
	}
	if noRel.Command != noRel.EnrollOnlyCommand || noRel.DaemonCommand != noRel.EnrollOnlyDaemonCommand {
		t.Fatalf("expected fallback to enroll-only commands when no releases hosted")
	}
}

// @owasp OWASP-A05-02, OWASP-A08-05, ASVS-V01-02, ASVS-V15-08
func TestEnrollmentDownloadCommandEndToEndExecution(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell execution test requires unix host")
	}

	// Create a real executable mock agent script that logs its invocations to $VP_TEST_LOG.
	mockBinary := []byte("#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$VP_TEST_LOG\"\n")
	sum := sha256.Sum256(mockBinary)
	validSHA := hex.EncodeToString(sum[:])

	var serveTampered atomic.Bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wantPath := fmt.Sprintf("/api/v1/agents/releases/%s/%s/download", runtime.GOOS, runtime.GOARCH)
		if r.URL.Path != wantPath {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		if serveTampered.Load() {
			_, _ = w.Write([]byte("#!/bin/sh\necho PWNED >> \"$VP_TEST_LOG\"\n"))
			return
		}
		_, _ = w.Write(mockBinary)
	}))
	defer ts.Close()

	releases := []agentdist.Release{
		{OS: runtime.GOOS, Arch: runtime.GOARCH, SHA256: validSHA},
	}

	trickyName := "$(echo INJECTED)`uname`'box'"
	cmds := buildEnrollmentCommandsWithReleases(
		ts.URL,
		"https://vibe-planet-agent.example.com",
		"https://agent.vibe-planet.example.com",
		"deadbeef0123456789",
		trickyName,
		"vpe_secret123",
		releases,
	)
	if !cmds.DownloadIncluded {
		t.Fatalf("expected DownloadIncluded=true")
	}

	// Use an install dir containing a space to verify path quoting safety.
	baseTmp := t.TempDir()
	installDir := filepath.Join(baseTmp, "bin dir")
	logFile := filepath.Join(baseTmp, "invocations.log")

	runShell := func(script string) ([]byte, error) {
		c := exec.Command("sh", "-c", script)
		c.Env = append(os.Environ(),
			"VP_INSTALL_DIR="+installDir,
			"VP_TEST_LOG="+logFile,
		)
		return c.CombinedOutput()
	}

	// 1. Authentic daemon command downloads, verifies SHA-256, installs 0755, enrolls with literal name, and installs service.
	out, err := runShell(cmds.DaemonCommand)
	if err != nil {
		t.Fatalf("daemon command failed: %v\noutput:\n%s", err, string(out))
	}

	installedBin := filepath.Join(installDir, "vibe-planet-agent")
	fi, err := os.Stat(installedBin)
	if err != nil {
		t.Fatalf("expected binary installed at %s: %v", installedBin, err)
	}
	if fi.Mode().Perm()&0o111 == 0 {
		t.Fatalf("installed binary is not executable: mode=%v", fi.Mode())
	}

	entries, err := os.ReadDir(installDir)
	if err != nil {
		t.Fatalf("readdir installDir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "vibe-planet-agent" {
		t.Fatalf("expected clean install dir without leftover temp files, got %d entries", len(entries))
	}

	loggedBytes, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read invocation log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(loggedBytes)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 invocations (enroll + service install), got %d: %q", len(lines), string(loggedBytes))
	}
	wantEnrollLine := "enroll --server https://vibe-planet-agent.example.com --mtls-server https://agent.vibe-planet.example.com --ca-sha256 deadbeef0123456789 --name " + trickyName + " --token vpe_secret123"
	if lines[0] != wantEnrollLine {
		t.Fatalf("enroll invocation mismatch (metacharacters must be passed literally!):\ngot:  %q\nwant: %q", lines[0], wantEnrollLine)
	}
	if lines[1] != "service install" {
		t.Fatalf("expected second invocation to be 'service install', got %q", lines[1])
	}

	// 2. Foreground command atomically replaces existing binary and runs `enroll` + `run`.
	if err := os.WriteFile(logFile, nil, 0o600); err != nil {
		t.Fatalf("reset log file: %v", err)
	}
	outFg, err := runShell(cmds.Command)
	if err != nil {
		t.Fatalf("foreground command failed: %v\noutput:\n%s", err, string(outFg))
	}
	loggedFg, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read foreground log: %v", err)
	}
	fgLines := strings.Split(strings.TrimSpace(string(loggedFg)), "\n")
	if len(fgLines) != 2 || fgLines[1] != "run" {
		t.Fatalf("expected enroll + run invocations, got: %q", string(loggedFg))
	}

	// 3. Tampered binary MUST fail SHA-256 check, clean up temp file, and NEVER install or execute!
	serveTampered.Store(true)
	tamperDir := filepath.Join(t.TempDir(), "tamper bin")
	tamperLog := filepath.Join(t.TempDir(), "tamper.log")
	cTamper := exec.Command("sh", "-c", cmds.DaemonCommand)
	cTamper.Env = append(os.Environ(),
		"VP_INSTALL_DIR="+tamperDir,
		"VP_TEST_LOG="+tamperLog,
	)
	tamperOut, tamperErr := cTamper.CombinedOutput()
	if tamperErr == nil {
		t.Fatalf("expected tampered binary download to fail SHA-256 verification, but it succeeded! output=%s", string(tamperOut))
	}
	if !strings.Contains(string(tamperOut), "SHA-256 mismatch") {
		t.Fatalf("expected SHA-256 mismatch error message, got: %s", string(tamperOut))
	}
	if _, err := os.Stat(filepath.Join(tamperDir, "vibe-planet-agent")); !os.IsNotExist(err) {
		t.Fatalf("tampered binary must NOT be installed")
	}
	if tamperEntries, err := os.ReadDir(tamperDir); err == nil && len(tamperEntries) != 0 {
		t.Fatalf("expected temp file to be cleaned up on SHA-256 failure, got %d leftover files", len(tamperEntries))
	}
	if _, err := os.Stat(tamperLog); !os.IsNotExist(err) {
		t.Fatalf("tampered binary must NEVER be executed")
	}
}

// @owasp OWASP-A08-05, ASVS-V15-08
func TestHandleCreateEnrollmentTokenIncludesBinaryDownload(t *testing.T) {
	relDir := t.TempDir()
	linuxBin := []byte("fake-linux-amd64-agent-binary")
	darwinBin := []byte("fake-darwin-arm64-agent-binary")
	if err := os.WriteFile(filepath.Join(relDir, "vibe-planet-agent-linux-amd64"), linuxBin, 0o755); err != nil {
		t.Fatalf("write linux binary: %v", err)
	}
	if err := os.WriteFile(filepath.Join(relDir, "vibe-planet-agent-darwin-arm64"), darwinBin, 0o755); err != nil {
		t.Fatalf("write darwin binary: %v", err)
	}

	makePrincipal := func(st *memFullSecurityStore) auth.Principal {
		u := st.addUser(store.User{ID: "u-1", Username: "alice", Role: "member"})
		return auth.Principal{
			User:              u,
			AuthMethod:        "session",
			SessionAuthMethod: "passkey",
			ReauthAt:          time.Now(),
		}
	}

	t.Run("with AgentRelayURL and hosted releases", func(t *testing.T) {
		srv, st := newBackedSecurityServer(t, config.ServerConfig{
			BaseURL:       "https://vibe-planet.example.com",
			MTLSPublicURL: "https://agent.vibe-planet.example.com",
			AgentRelayURL: "https://vibe-planet-agent.example.com",
			TrustDomain:   "vibe-planet.example.com",
		})
		srv.SetReleaseCatalog(agentdist.NewCatalogForDir(relDir, "0.1.25"))

		req := httptest.NewRequest(http.MethodPost, "/api/v1/agents/enrollment-tokens", strings.NewReader(`{"name":"devbox-01"}`))
		req = req.WithContext(auth.WithPrincipal(req.Context(), makePrincipal(st)))
		rec := httptest.NewRecorder()
		srv.handleCreateEnrollmentToken(rec, req)

		if rec.Code != http.StatusCreated {
			t.Fatalf("expected 201 Created, got %d body=%s", rec.Code, rec.Body.String())
		}
		var resp struct {
			Token                   string   `json:"token"`
			Command                 string   `json:"command"`
			DaemonCommand           string   `json:"daemon_command"`
			EnrollOnlyCommand       string   `json:"enroll_only_command"`
			EnrollOnlyDaemonCommand string   `json:"enroll_only_daemon_command"`
			DownloadIncluded        bool     `json:"download_included"`
			Platforms               []string `json:"platforms"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if !resp.DownloadIncluded {
			t.Fatalf("expected download_included=true")
		}
		if len(resp.Platforms) != 2 {
			t.Fatalf("expected 2 platforms, got %v", resp.Platforms)
		}
		if !strings.Contains(resp.Command, `'https://vibe-planet-agent.example.com'"/api/v1/agents/releases/${OS}/${ARCH}/download"`) {
			t.Fatalf("command should download from AgentRelayURL: %s", resp.Command)
		}
		if !strings.Contains(resp.DaemonCommand, `service install)`) {
			t.Fatalf("daemon_command should install service: %s", resp.DaemonCommand)
		}
		if !strings.HasPrefix(resp.EnrollOnlyCommand, "vibe-planet-agent enroll ") {
			t.Fatalf("enroll_only_command should start with vibe-planet-agent enroll: %s", resp.EnrollOnlyCommand)
		}
		if !strings.HasSuffix(resp.EnrollOnlyDaemonCommand, "&& vibe-planet-agent service install") {
			t.Fatalf("enroll_only_daemon_command should end with service install: %s", resp.EnrollOnlyDaemonCommand)
		}
	})

	t.Run("without AgentRelayURL prefers BaseURL over internal-CA MTLSPublicURL for binary download", func(t *testing.T) {
		srv, st := newBackedSecurityServer(t, config.ServerConfig{
			BaseURL:       "http://localhost:8080",
			MTLSPublicURL: "https://localhost:8443",
			AgentRelayURL: "",
			TrustDomain:   "localhost",
		})
		srv.SetReleaseCatalog(agentdist.NewCatalogForDir(relDir, "0.1.25"))

		req := httptest.NewRequest(http.MethodPost, "/api/v1/agents/enrollment-tokens", strings.NewReader(`{"name":"localbox"}`))
		req = req.WithContext(auth.WithPrincipal(req.Context(), makePrincipal(st)))
		rec := httptest.NewRecorder()
		srv.handleCreateEnrollmentToken(rec, req)

		if rec.Code != http.StatusCreated {
			t.Fatalf("expected 201 Created, got %d body=%s", rec.Code, rec.Body.String())
		}
		var resp struct {
			Command          string `json:"command"`
			DownloadIncluded bool   `json:"download_included"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if !resp.DownloadIncluded {
			t.Fatalf("expected download_included=true")
		}
		if !strings.Contains(resp.Command, `'http://localhost:8080'"/api/v1/agents/releases/${OS}/${ARCH}/download"`) {
			t.Fatalf("expected download URL to use BaseURL (http://localhost:8080) instead of internal-CA MTLSPublicURL: %s", resp.Command)
		}
	})

	t.Run("without hosted releases falls back cleanly to enroll-only commands", func(t *testing.T) {
		srv, st := newBackedSecurityServer(t, config.ServerConfig{
			BaseURL:       "https://vibe-planet.example.com",
			MTLSPublicURL: "https://agent.vibe-planet.example.com",
			AgentRelayURL: "https://vibe-planet-agent.example.com",
			TrustDomain:   "vibe-planet.example.com",
		})
		srv.SetReleaseCatalog(agentdist.NewCatalogForDir(t.TempDir(), "0.1.25"))

		req := httptest.NewRequest(http.MethodPost, "/api/v1/agents/enrollment-tokens", strings.NewReader(`{"name":"devbox-02"}`))
		req = req.WithContext(auth.WithPrincipal(req.Context(), makePrincipal(st)))
		rec := httptest.NewRecorder()
		srv.handleCreateEnrollmentToken(rec, req)

		if rec.Code != http.StatusCreated {
			t.Fatalf("expected 201 Created, got %d body=%s", rec.Code, rec.Body.String())
		}
		var resp struct {
			Command                 string `json:"command"`
			DaemonCommand           string `json:"daemon_command"`
			EnrollOnlyCommand       string `json:"enroll_only_command"`
			EnrollOnlyDaemonCommand string `json:"enroll_only_daemon_command"`
			DownloadIncluded        bool   `json:"download_included"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if resp.DownloadIncluded {
			t.Fatalf("expected download_included=false when no releases hosted")
		}
		if resp.Command != resp.EnrollOnlyCommand || resp.DaemonCommand != resp.EnrollOnlyDaemonCommand {
			t.Fatalf("expected fallback to enroll-only commands when no releases hosted")
		}
	})
}
