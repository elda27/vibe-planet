---
name: owasp-security-coverage
description: >-
  Manages OWASP Top 10:2025 and OWASP ASVS v5.0.0 (V01-V17) security test perspectives
  in docs/security/ (owasp-top10.md, owasp-asvs.md, README.md) using a standardized
  service/module scope taxonomy, and automatically links Go unit tests and Playwright
  E2E tests via @owasp annotations to track and enforce traceability and coverage.
  Use this skill whenever implementing or modifying API endpoints, authentication or
  authorization, RBAC/PAT/MCP scopes, tenant isolation, crypto/PKI, database queries
  or RLS, agent sandboxing, external HTTP clients, frontend rendering/XSS controls,
  adding security tests, or auditing OWASP/ASVS compliance.
---

# OWASP Top 10:2025 & ASVS v5.0.0 セキュリティ観点・テスト紐付け継続管理ワークフロー

`docs/security/` 配下のマトリクス群を単一ソースとして、**OWASP 元観点 (Top 10:2025 / ASVS v5.0.0) → Vibe Planet スコープ (`service / module`) → 原子的なテスト項目 → 対応ユニット/E2E テスト** の 4 層トレーサビリティを継続管理する手順です。

- [docs/security/README.md](../../../docs/security/README.md): 統合ダッシュボードおよび `service / module` スコープ定義
- [docs/security/owasp-top10.md](../../../docs/security/owasp-top10.md): **OWASP Top 10:2025** `A01`〜`A10`（ID: `OWASP-Axx-yy`）
- [docs/security/owasp-asvs.md](../../../docs/security/owasp-asvs.md): **OWASP ASVS v5.0.0** `V01`〜`V17`（ID: `ASVS-Vxx-yy`、方針: **L2 ベース + Console/PTY・特権操作・即時遮断・監査の選択的 L3**）

## 鉄則 (Non-Negotiable Rules)

1. **観点網羅と原子的ブレークダウン（1 行 = 1 関心事）を最優先する**
   - 既テスト項目と未テスト項目を 1 行に混在させない。新しい攻撃面・防御仕様が増えた場合は `owasp-top10.md` と `owasp-asvs.md` の両方に原子的なテスト項目を追加する。
   - 「Vibe Planet スコープ」列には個別ファイル名ではなく `docs/security/README.md` 定義の **`service / module` 大分類**（例: `server / auth`, `agent / sandbox-fs`, `web / chat-ui`, `Out-of-Scope`）を用いる。
   - 対象外の要件も黙殺せず `➖ N/A` と対象外理由を明記する。
2. **ステータス列・対応テスト列・サマリーは手動編集しない**
   - テストコードに `// @owasp OWASP-Axx-yy, ASVS-Vxx-yy` を付与し、`sync` コマンドで自動反映する。
   - テストが実際に検証していない項目への水増しタグ付けは禁止する。
3. **TDD 遵守 & スキップ放置禁止**
   - `tdd-playwright-e2e` スキルと併用し、実装前に失敗テスト（Red）を書き、実装後に Green を確認する。
   - 無条件の `t.Skip` / `test.skip` のみの項目は `⚠️ Skipped` となり `check` / `go test` が失敗する。

---

## ワークフロー

### Step 1: 変更に伴う OWASP Top 10:2025 / ASVS v5.0.0 観点を確認・ブレークダウンする

1. 現在のカバレッジおよび未カバー項目を確認する:
   ```bash
   ./.agents/skills/owasp-security-coverage/scripts/owasp-cov.sh report
   ./.agents/skills/owasp-security-coverage/scripts/owasp-cov.sh uncovered --standard top10
   ./.agents/skills/owasp-security-coverage/scripts/owasp-cov.sh uncovered --standard asvs
   ```
2. 変更対象の `service / module` に対応する Top 10:2025 カテゴリ・ASVS v5.0.0 章を [OWASP/ASVS マッピングガイド](./references/owasp-mapping-guide.md) で特定する。
3. 新規観点が必要な場合は、`docs/security/owasp-top10.md` および `docs/security/owasp-asvs.md` に 7 列フォーマットで追加する:
   `| ID | 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | 優先度 / ASVS Level | ステータス | 対応ユニット/E2Eテスト (Auto) |`

### Step 2: テストを書き `@owasp` アノテーションを付与する

- **Go 単体テスト (`*_test.go`)**: テスト関数または `t.Run` サブテスト直前に Top 10:2025 / ASVS v5.0.0 の該当 ID を併記する。
  ```go
  // @owasp OWASP-A04-04, ASVS-V03-02
  func TestSessionCookieSecurityAttributes(t *testing.T) { ... }
  ```
- **Playwright E2E テスト (`web/e2e/*.spec.ts`)**: `test(...)` 直前に付与する。
  ```ts
  // @owasp OWASP-A05-05, ASVS-V01-06, ASVS-V03-08
  test('sanitizes XSS payloads ...', async ({ page }) => { ... });
  ```

### Step 3: Markdown ドキュメント群へ自動紐付け・再計算する

```bash
./.agents/skills/owasp-security-coverage/scripts/owasp-cov.sh sync
```

### Step 4: 整合性チェック & テスト実行（完了ゲート）

```bash
./.agents/skills/owasp-security-coverage/scripts/owasp-cov.sh check
go test -race ./...
```

`internal/owaspcov/verify_repo_test.go` の `TestRepositoryOWASPCoverageInSync` が、全カタログの未登録 ID・重複 ID・スキップ放置・ドキュメント未同期を自動検証する。

### Step 5: 完了報告

セキュリティ関連タスクの完了報告には以下を簡潔に記載する:
- 追加・更新した観点 ID（`OWASP-Axx-yy` / `ASVS-Vxx-yy`）と紐付けたテスト
- 最新の Top 10:2025 / ASVS v5.0.0 カバレッジ差分（Before → After）
- 優先度の高い未カバー項目の残件
