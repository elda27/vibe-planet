package agentdist

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// @owasp OWASP-A03-02, ASVS-V05-08
func TestCatalogDiscoveryAndCacheInvalidation(t *testing.T) {
	dir := t.TempDir()

	linuxData := []byte("fake-linux-amd64-binary-v1")
	darwinData := []byte("fake-darwin-arm64-binary-v1")

	if err := os.WriteFile(filepath.Join(dir, "vibe-planet-agent-linux-amd64"), linuxData, 0o755); err != nil {
		t.Fatalf("write linux bin: %v", err)
	}
	nestedDir := filepath.Join(dir, "darwin", "arm64")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatalf("mkdir nested: %v", err)
	}
	if err := os.WriteFile(filepath.Join(nestedDir, "vibe-planet-agent"), darwinData, 0o755); err != nil {
		t.Fatalf("write darwin bin: %v", err)
	}
	// Empty files and junk filenames should be ignored
	_ = os.WriteFile(filepath.Join(dir, "vibe-planet-agent-linux-arm64"), nil, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "README.txt"), []byte("ignore me"), 0o644)

	cat := NewCatalogForDir(dir, "1.2.0-pq")
	list := cat.List()
	if len(list) != 2 {
		t.Fatalf("expected 2 releases, got %d: %+v", len(list), list)
	}

	rel, err := cat.Get("linux", "amd64")
	if err != nil {
		t.Fatalf("Get linux/amd64: %v", err)
	}
	wantSum := sha256.Sum256(linuxData)
	if rel.SHA256 != hex.EncodeToString(wantSum[:]) {
		t.Fatalf("sha256 mismatch: got %s want %s", rel.SHA256, hex.EncodeToString(wantSum[:]))
	}
	if rel.Version != "1.2.0-pq" || rel.Size != int64(len(linuxData)) {
		t.Fatalf("unexpected release metadata: %+v", rel)
	}

	// Replace file with new contents -> cache must invalidate automatically
	linuxDataV2 := []byte("fake-linux-amd64-binary-v2-updated-content")
	if err := os.WriteFile(filepath.Join(dir, "vibe-planet-agent-linux-amd64"), linuxDataV2, 0o755); err != nil {
		t.Fatalf("rewrite linux bin: %v", err)
	}
	rel2, err := cat.Get("linux", "amd64")
	if err != nil {
		t.Fatalf("Get v2: %v", err)
	}
	wantSum2 := sha256.Sum256(linuxDataV2)
	if rel2.SHA256 != hex.EncodeToString(wantSum2[:]) {
		t.Fatalf("cache did not refresh sha256: got %s want %s", rel2.SHA256, hex.EncodeToString(wantSum2[:]))
	}

	// Path traversal / invalid platform rejected
	for _, bad := range [][2]string{
		{"../etc", "amd64"},
		{"linux", "../../passwd"},
		{"", "amd64"},
		{"linux", "amd64;rm"},
	} {
		if _, err := cat.Get(bad[0], bad[1]); !errors.Is(err, ErrInvalidPlatform) {
			t.Fatalf("expected ErrInvalidPlatform for %v, got %v", bad, err)
		}
	}

	// Missing platform returns ErrReleaseNotFound
	if _, err := cat.Get("freebsd", "riscv64"); !errors.Is(err, ErrReleaseNotFound) {
		t.Fatalf("expected ErrReleaseNotFound, got %v", err)
	}
}
