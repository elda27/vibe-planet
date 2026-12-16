package owaspcov

import (
	"path/filepath"
	"strings"
	"testing"
)

// @owasp OWASP-A03-03, ASVS-V15-03
func TestRepositoryOWASPCoverageInSync(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	docsDir := filepath.Join(repoRoot, "docs", "security")

	res, err := CheckSuite(repoRoot, docsDir, CheckOptions{})
	if err != nil {
		t.Fatalf("CheckSuite failed: %v", err)
	}
	if !res.OK() {
		t.Fatalf("OWASP/ASVS coverage check failed:\n- %s", strings.Join(res.Reasons, "\n- "))
	}
}
