---
name: owasp-security-coverage
description: >-
  Manages OWASP Top 10 security test perspectives in docs/security/owasp-test-coverage.md
  and automatically links Go unit tests and Playwright E2E tests via @owasp annotations
  to track and enforce coverage. Use this skill whenever implementing or modifying API
  endpoints, authentication/authorization, RBAC/PAT/MCP scopes, tenant isolation,
  crypto/PKI, database queries/RLS, agent sandboxing, external HTTP clients, frontend
  rendering/XSS controls, adding security tests, or auditing OWASP compliance.
---

# OWASP セキュリティテスト観点・カバレッジ継続管理ワークフロー

`docs/security/owasp-test-coverage.md` を OWASP Top 10 (2021) テスト観点の単一ソースとして維持し、単体テスト（Go `*_test.go`）および E2E テスト（Playwright `web/e2e/*.spec.ts`）と `@owasp` タグで**自動紐付け・カバレッジ計測・ドリフト防止**を行うための手順です。

## 鉄則 (Non-Negotiable Rules)

1. **観点とテストを常に連動させる（一度作って終わりにしない）**
   - セキュリティに影響する機能追加・仕様変更・バグ修正を行う際、必ず `docs/security/owasp-test-coverage.md` の該当観点を確認し、新しい攻撃面・防御仕様が増えた場合は新規観点行（`OWASP-Axx-yy`）を追加する。
2. **ステータス列・紐付けテスト列は手動編集しない**
   - `docs/security/owasp-test-coverage.md` の `ステータス` 列・`紐付けテスト (Auto)` 列・サマリーブロックはツールが自動生成する。必ずテストコードに `// @owasp OWASP-Axx-yy` を付与し、`sync` コマンドで反映する。
3. **TDD 遵守 & スキップ放置禁止**
   - `tdd-playwright-e2e` スキルと併用し、実装前に失敗テスト（Red）を書き、実装後に Green を確認する。
   - 無条件の `t.Skip` / `test.skip` しかない観点は `⚠️ Skipped` 扱いとなり、`check` および `go test` が失敗する。

---

## ワークフロー

### Step 1: 変更に伴う OWASP 観点を確認・追加する

1. 現在のカバレッジと未カバー観点を確認する:
   ```bash
   ./.agents/skills/owasp-security-coverage/scripts/owasp-cov.sh report
   ```
2. 今回の変更領域に対応する OWASP カテゴリを [OWASP マッピングガイド](./references/owasp-mapping-guide.md) と `docs/security/owasp-test-coverage.md` で確認する。
3. 既存の観点で表現できない新規の攻撃面・エンドポイント・セキュリティ要件がある場合は、`docs/security/owasp-test-coverage.md` の該当カテゴリ表に新しい行（次の連番 `OWASP-Axx-yy`）を追加する。

### Step 2: テストを書き `@owasp` アノテーションを付与する

- **Go 単体テスト (`*_test.go`)**: テスト関数（または `t.Run` サブテスト）の直前にコメントを追加する。
  ```go
  // @owasp OWASP-A02-05
  func TestSessionCookieSecurityAttributes(t *testing.T) { ... }
  ```
  複数観点にまたがる場合はカンマ区切りで列挙する:
  ```go
  // @owasp OWASP-A01-02, OWASP-A01-05
  ```
- **Playwright E2E テスト (`web/e2e/*.spec.ts`)**: `test(...)` の直前にコメントを追加する。
  ```ts
  // @owasp OWASP-A03-03
  test('sanitizes XSS payloads ...', async ({ page }) => { ... });
  ```
- 実装変更を伴う場合は `tdd-playwright-e2e` に従い、先に失敗するテスト（Red）を確認してから実装する。

### Step 3: Markdown ドキュメントへ自動紐付け・カバレッジ再計算する

```bash
./.agents/skills/owasp-security-coverage/scripts/owasp-cov.sh sync
```

これにより以下が自動更新される:
- `docs/security/owasp-test-coverage.md` のカバレッジサマリー（総合率・カテゴリ別表・未カバー観点リスト）
- 各観点行の `ステータス`（`✅ Covered` / `⬜ Uncovered` / `⚠️ Skipped` / `➖ N/A`）と `紐付けテスト (Auto)`（`ファイル#L行番号` の相対リンク）

### Step 4: 整合性チェック & テスト実行（完了ゲート）

タスク完了前に以下をすべて実行しパスを確認する:

```bash
./.agents/skills/owasp-security-coverage/scripts/owasp-cov.sh check
go test -race ./...
```

- `internal/owaspcov/verify_repo_test.go` の `TestRepositoryOWASPCoverageInSync` が、CI・ローカル双方で「未登録 `@owasp` ID」「スキップ放置」「Markdown 未同期」を自動検知する。
- 未カバー観点を段階的に引き上げたい場合は `--min-coverage <数値>`（例: `check --min-coverage 80`）も利用できる。

### Step 5: 完了報告

セキュリティ関連タスクや OWASP 観点拡充タスクの完了報告には、以下を簡潔に記載する:
- 追加・更新した観点 ID と紐付けたテスト
- 最新の OWASP カバレッジ（例: `30/37 (81.1%)` → `31/37 (83.8%)`）
- 次に優先して潰すべき未カバー観点（`uncovered` サブコマンドで確認可能）
