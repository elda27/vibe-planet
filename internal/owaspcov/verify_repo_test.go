package owaspcov

import (
	"path/filepath"
	"strings"
	"testing"
)

// @owasp OWASP-A08-02
func TestRepositoryOWASPCoverageInSync(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	docPath := filepath.Join(repoRoot, "docs", "security", "owasp-test-coverage.md")

	res, err := CheckSync(repoRoot, docPath, CheckOptions{})
	if err != nil {
		t.Fatalf("CheckSync failed: %v", err)
	}
	if !res.OK() {
		t.Fatalf("OWASP coverage matrix check failed:\n- %s", strings.Join(res.Reasons, "\n- "))
	}
}
