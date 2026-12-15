# OWASP 観点マッピング・アノテーションガイド

## 1. 変更対象 → 確認すべき OWASP カテゴリ対応表

コード変更時に、以下の対応表を使って関連する OWASP 観点を確認してください。

| 変更領域 | 主に確認すべき OWASP カテゴリ | 観点例 |
| :--- | :--- | :--- |
| `internal/api/router.go`, `*_handlers.go` | A01, A03, A04, A05, A09 | 未認証拒否、テナント分離、PAT/MCP スコープ、RBAC、レート制限、サイズ上限、ヘッダ |
| `internal/auth/**` | A01, A02, A04, A05, A07, A09, A10 | CSRF、Argon2id、Cookie 属性、Trusted Proxy IP、OIDC/PKCE、Passkey、SSRF、監査ログ |
| `internal/store/**`, `migrations.sql` | A01, A03, A05, A09 | 所有権チェック、パラメータバインド SQL、RLS (`ENABLE` + `FORCE`)、監査ログ |
| `internal/crypto/**` | A02, A07, A08 | AES-256-GCM、ML-DSA-87/65 PKI、TLS 1.3 mTLS、署名検証 |
| `internal/hub/**` | A01, A07 | Event/Terminal Broker ユーザー分離、PoP ワンタイム消費 |
| `internal/agent/**` | A01, A02, A03, A04, A08 | サンドボックス・シンボリックリンク脱出防止、環境変数サニタイズ、引数インジェクション、自動更新署名検証 |
| `internal/kanban/github.go` 等外部 HTTP | A03, A10 | 入力バリデーション、許可ホスト・スキーム制限、リダイレクト SSRF 防御 |
| `internal/config/**`, `deploy/**` | A02, A05 | セキュアデフォルト設定、シークレット保護 |
| `web/src/**`, `web/e2e/**` | A02, A03, A05, A07, A09 | Markdown XSS 無害化、`noopener noreferrer`、401 強制ログアウト、PAT ワンタイム表示 |
| `go.mod`, `web/package.json`, `.github/**` | A06, A08 | 依存パッケージ脆弱性スキャン、CI 整合性ゲート |

---

## 2. `@owasp` アノテーション記法

### Go トップレベルテスト関数
```go
// @owasp OWASP-A01-01
func TestUnauthenticatedRequestsBlocked(t *testing.T) { ... }
```

複数観点（カンマまたはスペース区切り、複数行も可）:
```go
// @owasp OWASP-A01-06, OWASP-A01-07
func TestAgentRelayGuardBlocksPathTraversalAndAllUserRoutes(t *testing.T) { ... }
```

### Go サブテスト (`t.Run`)
```go
func TestAuthControls(t *testing.T) {
    // @owasp OWASP-A02-05
    t.Run("sets __Host- HttpOnly Secure SameSite cookie", func(t *testing.T) {
        ...
    })
}
```
※ 文字列リテラルのサブテスト名が `TestAuthControls/<subtest名>` として自動リンクされます。

### Playwright E2E テスト (`web/e2e/*.spec.ts`)
```ts
// @owasp OWASP-A03-03
test('sanitizes XSS payloads in Markdown', async ({ page }) => {
  ...
});
```

### スキップ判定の仕様
- Go: テスト関数トップレベルに無条件の `t.Skip(...)` / `t.SkipNow()` / `t.Skipf(...)` がある場合のみ `skipped` と判定します。`if runtime.GOOS == "windows" { t.Skip(...) }` のような条件付きプラットフォームガードは `skipped` とみなしません。
- Playwright: `test.skip(...)` / `test.fixme(...)` を `skipped` と判定します。
- 有効（非スキップ）なテストが 1 件もない観点は `⚠️ Skipped` となり、カバレッジに含まれず `check` で失敗します。

---

## 3. 新規観点の追加および `N/A` 指定ルール

### 新規観点の追加
1. `docs/security/owasp-test-coverage.md` の該当カテゴリ表の末尾に次の連番 ID（例: `OWASP-A01-09`）で 1 行追加する:
   ```markdown
   | `OWASP-A01-09` | 新しいセキュリティ観点の説明 | API | High | ⬜ Uncovered | - |
   ```
2. 対応テストに `// @owasp OWASP-A01-09` を付与する。
3. `./.agents/skills/owasp-security-coverage/scripts/owasp-cov.sh sync` を実行する。

### 対象外 (`N/A`) の明示
アーキテクチャ上明らかに該当しない観点を明示的に管理したい場合のみ、`ステータス` 列を `➖ N/A` にし、最終列に理由を記載します（`sync` 実行時も保持され、カバレッジ分母から除外されます）:
```markdown
| `OWASP-A03-05` | XML XXE 対策 | N/A | Low | ➖ N/A | N/A: XML パーサー未使用のため |
```

---

## 4. ドリフト防止の仕組み

- `internal/owaspcov/verify_repo_test.go` の `TestRepositoryOWASPCoverageInSync` は `go test ./...`（および GitHub Actions CI）の一部として毎回実行されます。
- 以下を検知すると自動でテストが失敗します:
  1. `docs/security/owasp-test-coverage.md` に存在しない ID をテストが `@owasp` 参照している（タイポ・削除漏れ）
  2. 紐付け先テストが無条件にスキップされている
  3. テストの追加・リネーム・行番号移動後に `sync` を実行し忘れている
