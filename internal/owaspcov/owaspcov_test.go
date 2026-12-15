package owaspcov

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleCatalogMarkdown = `# OWASP Security Test Coverage

概要ドキュメント。

<!-- OWASP-COVERAGE-SUMMARY:START -->
placeholder
<!-- OWASP-COVERAGE-SUMMARY:END -->

## 観点一覧

### A01:2021 - Broken Access Control

| ID | テスト観点 | 対象レイヤー | 優先度 | ステータス | 紐付けテスト (Auto) |
| --- | --- | --- | --- | --- | --- |
| ` + "`OWASP-A01-01`" + ` | 未認証リクエストは保護APIで401拒否される | API / Auth | Critical | ⬜ Uncovered | - |
| ` + "`OWASP-A01-02`" + ` | 他テナントのリソース参照を拒否する | API / Store | Critical | ⬜ Uncovered | - |
| ` + "`OWASP-A01-03`" + ` | 対象外の観点 | N/A | Low | ➖ N/A | N/A: 対象外機能のため |

### A03:2021 - Injection

| ID | テスト観点 | 対象レイヤー | 優先度 | ステータス | 紐付けテスト (Auto) |
| --- | --- | --- | --- | --- | --- |
| ` + "`OWASP-A03-01`" + ` | コマンドインジェクションを防止する | Agent | Critical | ⬜ Uncovered | - |
| ` + "`OWASP-A03-02`" + ` | Markdown描画でXSSを防止する | Web UI | High | ⬜ Uncovered | - |
| ` + "`OWASP-A03-03`" + ` | スキップのみの観点 | API | Medium | ⬜ Uncovered | - |
`

func TestParseCatalogMarkdown(t *testing.T) {
	cat, err := ParseCatalog(sampleCatalogMarkdown)
	if err != nil {
		t.Fatalf("ParseCatalog failed: %v", err)
	}
	if len(cat.Categories) != 2 {
		t.Fatalf("expected 2 categories, got %d", len(cat.Categories))
	}
	if cat.Categories[0].Code != "A01" || cat.Categories[1].Code != "A03" {
		t.Fatalf("unexpected category codes: %+v", cat.Categories)
	}
	if len(cat.Perspectives) != 6 {
		t.Fatalf("expected 6 perspectives, got %d", len(cat.Perspectives))
	}
	na := cat.Perspectives[2]
	if na.ID != "OWASP-A01-03" || !na.IsNA || na.NAReason != "N/A: 対象外機能のため" {
		t.Fatalf("expected N/A perspective to preserve reason, got %+v", na)
	}
}

func TestParseCatalogRejectsDuplicateIDs(t *testing.T) {
	dup := sampleCatalogMarkdown + "| `OWASP-A01-01` | 重複観点 | API | High | ⬜ Uncovered | - |\n"
	if _, err := ParseCatalog(dup); err == nil {
		t.Fatal("expected duplicate perspective ID to return an error")
	}
}

func TestScanRepoAnnotationsAndRenderSync(t *testing.T) {
	root := t.TempDir()

	// Write catalog markdown
	docPath := filepath.Join(root, "docs", "security", "owasp-test-coverage.md")
	if err := os.MkdirAll(filepath.Dir(docPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(docPath, []byte(sampleCatalogMarkdown), 0o644); err != nil {
		t.Fatal(err)
	}

	// Write Go test file with doc comments, multi-ID tags, subtest tags, conditional skip vs unconditional skip
	goTestPath := filepath.Join(root, "internal", "api", "sample_test.go")
	if err := os.MkdirAll(filepath.Dir(goTestPath), 0o755); err != nil {
		t.Fatal(err)
	}
	goTestSrc := `package api

import (
	"runtime"
	"testing"
)

// @owasp OWASP-A01-01, OWASP-A01-02
func TestAuthAndTenant(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("conditional OS skip must NOT mark test as skipped")
	}
}

func TestSubtests(t *testing.T) {
	// @owasp OWASP-A03-01
	t.Run("command injection guard", func(t *testing.T) {})
}

// @owasp OWASP-A03-03
func TestAlwaysSkipped(t *testing.T) {
	t.Skip("not implemented yet")
}
`
	if err := os.WriteFile(goTestPath, []byte(goTestSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	// Write Playwright E2E spec with @owasp annotation
	e2ePath := filepath.Join(root, "web", "e2e", "security.spec.ts")
	if err := os.MkdirAll(filepath.Dir(e2ePath), 0o755); err != nil {
		t.Fatal(err)
	}
	e2eSrc := `import { test } from '@playwright/test';

test.describe('Security', () => {
  // @owasp OWASP-A03-02
  test('sanitizes XSS payloads in Markdown', async ({ page }) => {
    await page.goto('/');
  });
});
`
	if err := os.WriteFile(e2ePath, []byte(e2eSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	report, err := AnalyzeRepo(root, docPath)
	if err != nil {
		t.Fatalf("AnalyzeRepo failed: %v", err)
	}

	if len(report.UnknownTags) != 0 {
		t.Fatalf("expected 0 unknown tags, got %+v", report.UnknownTags)
	}

	// 6 total, 1 N/A => 5 applicable.
	// Covered: A01-01 (Go), A01-02 (Go), A03-01 (Go subtest), A03-02 (E2E) => 4 covered.
	// A03-03 has only an unconditionally skipped test => NOT covered, SkippedOnly=1.
	if report.Total != 6 || report.NA != 1 || report.Applicable != 5 {
		t.Fatalf("unexpected totals: total=%d na=%d applicable=%d", report.Total, report.NA, report.Applicable)
	}
	if report.Covered != 4 || report.SkippedOnly != 1 || report.Uncovered != 0 {
		t.Fatalf("unexpected coverage counts: covered=%d skippedOnly=%d uncovered=%d", report.Covered, report.SkippedOnly, report.Uncovered)
	}

	// Verify rendered markdown includes clickable relative links and is idempotent
	rendered, err := RenderMarkdown(sampleCatalogMarkdown, docPath, root, report)
	if err != nil {
		t.Fatalf("RenderMarkdown failed: %v", err)
	}

	expectedSnippets := []string{
		"80.0%",
		"[`TestAuthAndTenant`](../../internal/api/sample_test.go#L9)",
		"[`TestSubtests/command injection guard`](../../internal/api/sample_test.go#L17)",
		"[`E2E: sanitizes XSS payloads in Markdown`](../../web/e2e/security.spec.ts#L5)",
		"⚠️ Skipped",
		"➖ N/A",
		"N/A: 対象外機能のため",
	}
	for _, want := range expectedSnippets {
		if !strings.Contains(rendered, want) {
			t.Errorf("rendered markdown missing %q\n--- RENDERED ---\n%s", want, rendered)
		}
	}

	// Idempotency check
	if err := os.WriteFile(docPath, []byte(rendered), 0o644); err != nil {
		t.Fatal(err)
	}
	report2, err := AnalyzeRepo(root, docPath)
	if err != nil {
		t.Fatalf("second AnalyzeRepo failed: %v", err)
	}
	rendered2, err := RenderMarkdown(rendered, docPath, root, report2)
	if err != nil {
		t.Fatalf("second RenderMarkdown failed: %v", err)
	}
	if rendered2 != rendered {
		t.Fatalf("RenderMarkdown is not idempotent!\n--- FIRST ---\n%s\n--- SECOND ---\n%s", rendered, rendered2)
	}

	// CheckSync should detect skipped-only perspective as a failure
	res, err := CheckSync(root, docPath, CheckOptions{})
	if err != nil {
		t.Fatalf("CheckSync error: %v", err)
	}
	if res.OK() {
		t.Fatalf("expected CheckSync to fail when a perspective is only covered by skipped tests")
	}
}

func TestUnknownTagDetectionAndDriftCheck(t *testing.T) {
	root := t.TempDir()
	docPath := filepath.Join(root, "docs", "security", "owasp-test-coverage.md")
	if err := os.MkdirAll(filepath.Dir(docPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(docPath, []byte(sampleCatalogMarkdown), 0o644); err != nil {
		t.Fatal(err)
	}

	goTestPath := filepath.Join(root, "internal", "api", "bad_test.go")
	if err := os.MkdirAll(filepath.Dir(goTestPath), 0o755); err != nil {
		t.Fatal(err)
	}
	goTestSrc := `package api

import "testing"

// @owasp OWASP-A99-99
func TestUnknownID(t *testing.T) {}
`
	if err := os.WriteFile(goTestPath, []byte(goTestSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := CheckSync(root, docPath, CheckOptions{})
	if err != nil {
		t.Fatalf("CheckSync returned error: %v", err)
	}
	if res.OK() {
		t.Fatal("expected CheckSync to fail on unknown tag and unsynced markdown")
	}
	if len(res.Report.UnknownTags) != 1 || res.Report.UnknownTags[0].ID != "OWASP-A99-99" {
		t.Fatalf("expected unknown tag OWASP-A99-99, got %+v", res.Report.UnknownTags)
	}
	if !res.NeedsSync {
		t.Fatal("expected NeedsSync=true for unsynced markdown")
	}
}
