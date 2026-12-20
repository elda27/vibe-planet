package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/elda27/vibe-planet/internal/agent"
	vpcrypto "github.com/elda27/vibe-planet/internal/crypto"
)

func setupEnrolledStateForCLI(t *testing.T, initialRoots []string) string {
	t.Helper()
	ca, err := vpcrypto.GenerateCA("vibe-planet.test")
	if err != nil {
		t.Fatalf("GenerateCA: %v", err)
	}
	csrPEM, keyPEM, _, err := vpcrypto.CreateAgentCSR("cli-test")
	if err != nil {
		t.Fatalf("CreateAgentCSR: %v", err)
	}
	certPEM, ident, err := ca.SignAgentCSR(csrPEM, "user-1", "agent-1", 24*time.Hour)
	if err != nil {
		t.Fatalf("SignAgentCSR: %v", err)
	}
	stateDir := t.TempDir()
	st := agent.State{
		AgentID:       "agent-1",
		UserID:        "user-1",
		Name:          "cli-test",
		ServerURL:     "https://relay.example.com",
		MTLSEndpoint:  "https://mtls.example.com",
		AllowedRoots:  initialRoots,
		SPIFFEID:      ident.SPIFFEID,
		CertSerial:    ident.SerialHex,
		CertExpiresAt: ident.NotAfter.Format(time.RFC3339),
	}
	if err := agent.SaveCredentials(stateDir, st, ca.CertPEM, certPEM, keyPEM); err != nil {
		t.Fatalf("SaveCredentials: %v", err)
	}
	return stateDir
}

func TestRunCdCommandSupportsFlagsBeforeAndAfterDir(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()
	dirC := t.TempDir()
	stateDir := setupEnrolledStateForCLI(t, []string{dirA})

	// 1. Dir first, flags after: `cd <dirB> --state-dir <stateDir> --no-restart`
	var out bytes.Buffer
	if err := executeCdCommandWithServiceManager(context.Background(), []string{dirB, "--state-dir", stateDir, "--no-restart"}, &out, nil); err != nil {
		t.Fatalf("executeCdCommand(dir first) failed: %v", err)
	}
	if !strings.Contains(out.String(), dirB) {
		t.Fatalf("expected output to contain new dir %q, got:\n%s", dirB, out.String())
	}
	st, err := agent.LoadState(stateDir)
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if !reflect.DeepEqual(st.AllowedRoots, []string{dirB}) {
		t.Fatalf("AllowedRoots = %v, want [%s]", st.AllowedRoots, dirB)
	}

	// 2. Flags before dir with --add: `cd --state-dir <stateDir> --add --no-restart <dirC>`
	out.Reset()
	if err := executeCdCommandWithServiceManager(context.Background(), []string{"--state-dir", stateDir, "--add", "--no-restart", dirC}, &out, nil); err != nil {
		t.Fatalf("executeCdCommand(--add) failed: %v", err)
	}
	st, err = agent.LoadState(stateDir)
	if err != nil {
		t.Fatalf("LoadState after --add: %v", err)
	}
	if !reflect.DeepEqual(st.AllowedRoots, []string{dirC, dirB}) {
		t.Fatalf("AllowedRoots = %v, want [%s %s]", st.AllowedRoots, dirC, dirB)
	}

	// 3. Reject extra positional arguments
	out.Reset()
	if err := executeCdCommandWithServiceManager(context.Background(), []string{"--state-dir", stateDir, "--no-restart", dirA, dirB}, &out, nil); err == nil {
		t.Fatal("expected error when passing multiple positional directory arguments")
	}

	// 4. Omitting directory uses current working directory
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })
	if err := os.Chdir(dirA); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	expectedWD, _ := os.Getwd()
	out.Reset()
	if err := executeCdCommandWithServiceManager(context.Background(), []string{"--state-dir", stateDir, "--no-restart"}, &out, nil); err != nil {
		t.Fatalf("executeCdCommand(default cwd) failed: %v", err)
	}
	st, err = agent.LoadState(stateDir)
	if err != nil {
		t.Fatalf("LoadState after default cwd: %v", err)
	}
	if !reflect.DeepEqual(st.AllowedRoots, []string{expectedWD}) {
		t.Fatalf("AllowedRoots = %v, want [%s]", st.AllowedRoots, expectedWD)
	}
	_ = filepath.Clean(expectedWD)
}

func TestOpenRunLogFileCreatesParentAndAppends(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "nested", "agent.log")
	f, cleanup, err := openRunLogFile(logPath)
	if err != nil {
		t.Fatalf("openRunLogFile: %v", err)
	}
	if _, err := f.WriteString("hello-log\n"); err != nil {
		t.Fatalf("write log: %v", err)
	}
	cleanup()

	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	if !strings.Contains(string(raw), "hello-log") {
		t.Fatalf("log content = %q, want hello-log", string(raw))
	}
}
