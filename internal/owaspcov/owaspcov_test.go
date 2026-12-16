package owaspcov

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleTop10Markdown = `# OWASP Top 10 (2021) Security Test Coverage

概要ドキュメント。

<!-- OWASP-COVERAGE-SUMMARY:START -->
placeholder
<!-- OWASP-COVERAGE-SUMMARY:END -->

## 観点一覧

### A01:2021 - Broken Access Control

| ID | OWASP 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | 優先度 | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| ` + "`OWASP-A01-01`" + ` | A01 / CWE-862: 認証・アクセス制御の欠如 | ` + "`internal/api/router.go`" + ` | 未認証リクエストは保護APIで401拒否される | Critical | ⬜ Uncovered | - |
| ` + "`OWASP-A01-02`" + ` | A01 / CWE-639: IDOR | ` + "`internal/api/*`, `internal/store/*`" + ` | 他テナントのリソース参照を拒否する | Critical | ⬜ Uncovered | - |
| ` + "`OWASP-A01-03`" + ` | A01 / CORS Misconfiguration | Out-of-Scope (同一オリジンSPA配信のみ) | 対象外の観点 | Low | ➖ N/A | N/A: 外部CORS公開なし |

### A03:2021 - Injection

| ID | OWASP 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | 優先度 | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| ` + "`OWASP-A03-01`" + ` | A03 / CWE-78: OSコマンドインジェクション | ` + "`internal/agent/runner.go`" + ` | コマンドインジェクションを防止する | Critical | ⬜ Uncovered | - |
| ` + "`OWASP-A03-02`" + ` | A03 / CWE-79: XSS | ` + "`web/src/components/MarkdownContent.tsx`" + ` | Markdown描画でXSSを防止する | High | ⬜ Uncovered | - |
| ` + "`OWASP-A03-03`" + ` | A03 / CWE-89: SQLi | ` + "`internal/store/*`" + ` | スキップのみの観点 | High | ⬜ Uncovered | - |
`

const sampleASVSMarkdown = `# OWASP ASVS v4.0.3 Security Test Coverage

<!-- OWASP-COVERAGE-SUMMARY:START -->
placeholder
<!-- OWASP-COVERAGE-SUMMARY:END -->

## 検証章別マトリクス

### V02 - Authentication

| ID | ASVS 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | ASVS Level | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| ` + "`ASVS-V02-01`" + ` | V2.1.1 / V2.1.7: パスワード最小長・強度 | ` + "`internal/auth/service.go`" + ` | 短すぎるパスワードを拒否しArgon2idでハッシュ化する | L1 | ⬜ Uncovered | - |

### V13 - API and Web Service

| ID | ASVS 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | ASVS Level | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| ` + "`ASVS-V13-01`" + ` | V13.3: SOAP Web Service | Out-of-Scope | SOAPエンドポイント非提供 | L1 | ➖ N/A | N/A: SOAP未使用 |
`

const sampleIndexMarkdown = `# Security Coverage Index

<!-- OWASP-INDEX-SUMMARY:START -->
placeholder
<!-- OWASP-INDEX-SUMMARY:END -->
`

func TestParseCatalogTop10AndASVS(t *testing.T) {
	cat10, err := ParseCatalog(sampleTop10Markdown)
	if err != nil {
		t.Fatalf("ParseCatalog top10 failed: %v", err)
	}
	if cat10.Title != "OWASP Top 10 (2021) Security Test Coverage" {
		t.Fatalf("unexpected title: %q", cat10.Title)
	}
	if len(cat10.Categories) != 2 {
		t.Fatalf("expected 2 categories, got %d", len(cat10.Categories))
	}
	if cat10.Categories[0].Code != "A01" || cat10.Categories[1].Code != "A03" {
		t.Fatalf("unexpected category codes: %+v", cat10.Categories)
	}
	if len(cat10.Perspectives) != 6 {
		t.Fatalf("expected 6 perspectives, got %d", len(cat10.Perspectives))
	}
	p0 := cat10.Perspectives[0]
	if p0.OriginalRef == "" || p0.EngineScope == "" || p0.TestItem == "" || p0.Priority != "Critical" {
		t.Fatalf("expected 7-column fields populated, got %+v", p0)
	}
	na := cat10.Perspectives[2]
	if na.ID != "OWASP-A01-03" || !na.IsNA || na.NAReason != "N/A: 外部CORS公開なし" {
		t.Fatalf("expected N/A perspective to preserve reason, got %+v", na)
	}

	catASVS, err := ParseCatalog(sampleASVSMarkdown)
	if err != nil {
		t.Fatalf("ParseCatalog asvs failed: %v", err)
	}
	if len(catASVS.Categories) != 2 || catASVS.Categories[0].Code != "V02" || catASVS.Categories[1].Code != "V13" {
		t.Fatalf("unexpected ASVS categories: %+v", catASVS.Categories)
	}
	if len(catASVS.Perspectives) != 2 || catASVS.Perspectives[0].ID != "ASVS-V02-01" || catASVS.Perspectives[0].Priority != "L1" {
		t.Fatalf("unexpected ASVS perspectives: %+v", catASVS.Perspectives)
	}
}

func TestParseCatalogRejectsDuplicateIDs(t *testing.T) {
	dup := sampleTop10Markdown + "| `OWASP-A01-01` | Ref | Scope | 重複観点 | High | ⬜ Uncovered | - |\n"
	if _, err := ParseCatalog(dup); err == nil {
		t.Fatal("expected duplicate perspective ID to return an error")
	}
}

func TestSuiteMultiCatalogSyncAndCrossLinking(t *testing.T) {
	root := t.TempDir()
	secDir := filepath.Join(root, "docs", "security")
	if err := os.MkdirAll(secDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secDir, "owasp-top10.md"), []byte(sampleTop10Markdown), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secDir, "owasp-asvs.md"), []byte(sampleASVSMarkdown), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secDir, "README.md"), []byte(sampleIndexMarkdown), 0o644); err != nil {
		t.Fatal(err)
	}

	goTestPath := filepath.Join(root, "internal", "api", "sample_test.go")
	if err := os.MkdirAll(filepath.Dir(goTestPath), 0o755); err != nil {
		t.Fatal(err)
	}
	goTestSrc := `package api

import (
	"runtime"
	"testing"
)

// @owasp OWASP-A01-01, OWASP-A01-02, ASVS-V02-01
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

	suiteReport, changedFiles, err := SyncSuite(root, secDir)
	if err != nil {
		t.Fatalf("SyncSuite failed: %v", err)
	}
	if len(changedFiles) != 3 {
		t.Fatalf("expected 3 updated files (top10, asvs, README), got %v", changedFiles)
	}
	if len(suiteReport.UnknownTags) != 0 {
		t.Fatalf("expected 0 unknown tags, got %+v", suiteReport.UnknownTags)
	}
	// Combined: Top10 (6 total, 1 N/A, 5 applicable, 4 covered, 1 skipped) + ASVS (2 total, 1 N/A, 1 applicable, 1 covered)
	if suiteReport.Total != 8 || suiteReport.NA != 2 || suiteReport.Applicable != 6 || suiteReport.Covered != 5 || suiteReport.SkippedOnly != 1 {
		t.Fatalf("unexpected combined suite stats: %+v", suiteReport)
	}

	// Verify both catalog files and README were rendered properly
	top10Bytes, _ := os.ReadFile(filepath.Join(secDir, "owasp-top10.md"))
	top10Str := string(top10Bytes)
	for _, want := range []string{
		"80.0%",
		"[`TestAuthAndTenant`](../../internal/api/sample_test.go#L9)",
		"[`TestSubtests/command injection guard`](../../internal/api/sample_test.go#L17)",
		"[`E2E: sanitizes XSS payloads in Markdown`](../../web/e2e/security.spec.ts#L5)",
		"⚠️ Skipped",
		"➖ N/A",
		"N/A: 外部CORS公開なし",
	} {
		if !strings.Contains(top10Str, want) {
			t.Errorf("owasp-top10.md missing %q", want)
		}
	}

	asvsBytes, _ := os.ReadFile(filepath.Join(secDir, "owasp-asvs.md"))
	asvsStr := string(asvsBytes)
	for _, want := range []string{
		"100.0%",
		"[`TestAuthAndTenant`](../../internal/api/sample_test.go#L9)",
		"N/A: SOAP未使用",
	} {
		if !strings.Contains(asvsStr, want) {
			t.Errorf("owasp-asvs.md missing %q", want)
		}
	}

	readmeBytes, _ := os.ReadFile(filepath.Join(secDir, "README.md"))
	readmeStr := string(readmeBytes)
	for _, want := range []string{
		"owasp-top10.md",
		"owasp-asvs.md",
		"83.3%",
	} {
		if !strings.Contains(readmeStr, want) {
			t.Errorf("README.md missing %q\n%s", want, readmeStr)
		}
	}

	// Idempotency: second SyncSuite changes 0 files
	_, changedAgain, err := SyncSuite(root, secDir)
	if err != nil {
		t.Fatalf("second SyncSuite failed: %v", err)
	}
	if len(changedAgain) != 0 {
		t.Fatalf("expected 0 changed files on second sync, got %v", changedAgain)
	}

	// CheckSuite must fail because OWASP-A03-03 is skipped-only
	checkRes, err := CheckSuite(root, secDir, CheckOptions{})
	if err != nil {
		t.Fatalf("CheckSuite error: %v", err)
	}
	if checkRes.OK() {
		t.Fatal("expected CheckSuite to fail due to skipped-only perspective")
	}
}

func TestSuiteUnknownTagAndDriftCheck(t *testing.T) {
	root := t.TempDir()
	secDir := filepath.Join(root, "docs", "security")
	if err := os.MkdirAll(secDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secDir, "owasp-top10.md"), []byte(sampleTop10Markdown), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secDir, "owasp-asvs.md"), []byte(sampleASVSMarkdown), 0o644); err != nil {
		t.Fatal(err)
	}

	goTestPath := filepath.Join(root, "internal", "api", "bad_test.go")
	if err := os.MkdirAll(filepath.Dir(goTestPath), 0o755); err != nil {
		t.Fatal(err)
	}
	goTestSrc := `package api

import "testing"

// @owasp OWASP-A99-99, ASVS-V99-01
func TestUnknownIDs(t *testing.T) {}
`
	if err := os.WriteFile(goTestPath, []byte(goTestSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := CheckSuite(root, secDir, CheckOptions{})
	if err != nil {
		t.Fatalf("CheckSuite returned error: %v", err)
	}
	if res.OK() {
		t.Fatal("expected CheckSuite to fail on unknown tags and unsynced markdown")
	}
	if len(res.Report.UnknownTags) != 2 {
		t.Fatalf("expected 2 unknown tags, got %+v", res.Report.UnknownTags)
	}
	if len(res.OutOfSyncFiles) != 2 {
		t.Fatalf("expected 2 out-of-sync files, got %v", res.OutOfSyncFiles)
	}
}
