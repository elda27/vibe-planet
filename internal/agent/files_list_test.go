package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/elda27/vibe-planet/internal/hub"
)

func TestListFilesReturnsMoreThan600EntriesAndSkipsCacheDirs(t *testing.T) {
	root := t.TempDir()
	stateDir := t.TempDir()

	// Create 720 files across subdirectories (exceeds old 600 cap)
	for dirIdx := 0; dirIdx < 12; dirIdx++ {
		sub := filepath.Join(root, fmt.Sprintf("pkg-%02d", dirIdx))
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		for fileIdx := 0; fileIdx < 60; fileIdx++ {
			p := filepath.Join(sub, fmt.Sprintf("file-%02d.go", fileIdx))
			if err := os.WriteFile(p, []byte("package p\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}

	// Create cache directories that should be skipped
	for _, skipped := range []string{".venv", "__pycache__", ".cache"} {
		dir := filepath.Join(root, skipped)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "ignored.txt"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	d := &Daemon{
		stateDir:     stateDir,
		allowedRoots: []string{root},
	}

	entries, err := d.ListFiles(hub.ListFilesParams{WorktreePath: root})
	if err != nil {
		t.Fatalf("ListFiles failed: %v", err)
	}

	fileCount := 0
	for _, e := range entries {
		if e.Name == "ignored.txt" {
			t.Fatalf("expected cache dir entry %q to be skipped", e.Path)
		}
		if !e.IsDir {
			fileCount++
		}
	}
	if fileCount != 720 {
		t.Fatalf("expected 720 files without truncation at 600, got %d (total entries=%d)", fileCount, len(entries))
	}
}

func TestBrowseDirReturnsMoreThan200Entries(t *testing.T) {
	root := t.TempDir()
	stateDir := t.TempDir()

	for i := 0; i < 240; i++ {
		p := filepath.Join(root, fmt.Sprintf("item-%03d.txt", i))
		if err := os.WriteFile(p, []byte("hi"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	d := &Daemon{
		stateDir:     stateDir,
		allowedRoots: []string{root},
	}

	res, err := d.BrowseDir(hub.BrowseDirParams{Path: root})
	if err != nil {
		t.Fatalf("BrowseDir failed: %v", err)
	}
	if res.Truncated {
		t.Fatalf("expected BrowseDir not to truncate 240 entries")
	}
	if len(res.Entries) != 240 {
		t.Fatalf("expected 240 entries, got %d", len(res.Entries))
	}
}
