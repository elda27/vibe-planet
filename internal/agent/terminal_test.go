package agent

import (
	"path/filepath"
	"testing"
)

func TestResolveSessionWorkDirForShell(t *testing.T) {
	stateDir := t.TempDir()
	allowed := t.TempDir()
	outside := t.TempDir()

	d := NewDaemon(stateDir, []string{allowed})

	// Empty path defaults to the first existing allowed root
	got, err := d.resolveSessionWorkDir("")
	if err != nil {
		t.Fatalf("resolveSessionWorkDir empty failed: %v", err)
	}
	wantAllowed, _ := filepath.EvalSymlinks(allowed)
	if got != wantAllowed {
		t.Fatalf("got %q, want %q", got, wantAllowed)
	}

	// Explicit path inside allowed root passes
	gotExplicit, err := d.resolveSessionWorkDir(allowed)
	if err != nil {
		t.Fatalf("resolveSessionWorkDir explicit failed: %v", err)
	}
	if gotExplicit != wantAllowed {
		t.Fatalf("got %q, want %q", gotExplicit, wantAllowed)
	}

	// Path outside allowed_roots is rejected
	if _, err := d.resolveSessionWorkDir(outside); err == nil {
		t.Fatal("expected outside path to be rejected")
	}
}
