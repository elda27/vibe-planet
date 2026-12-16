# OWASP Top 10:2025 & ASVS v5.0.0 マッピング・アノテーションガイド

## 1. `service / module` スコープ → OWASP Top 10:2025 / ASVS v5.0.0 対応表

| Vibe Planet スコープ (`service / module`) | OWASP Top 10:2025 | OWASP ASVS v5.0.0 (V01〜V17) | 主な確認観点 |
| :--- | :--- | :--- | :--- |
| `server / api-gateway` | A01, A02, A06, A08, A10 | V01, V03, V04, V05, V08, V14, V16 | デフォルト拒否、リスナー/Relay Host 分離、SPA トラバーサル、JSON 2MiB 制限、404 JSON・内部エラー非露出 |
| `server / auth` | A01, A02, A04, A06, A07, A09, A10 | V02, V03, V04, V06, V07, V09, V10, V11, V12, V13, V14, V16 | Argon2id、Passkey WebAuthn、OIDC/PKCE、CF Access JWT、Cookie 属性、CSRF、レート制限、SSRF、監査ログ |
| `server / workspace-api` | A01, A05, A06 | V01, V02, V04, V05, V08 | テナント分離、添付 MIME/SVG 遮断、シェル単一引用符、端末サイズ検証、ブラウザ WS CSWSH |
| `server / kanban-api` | A01, A05, A06 | V02, V08, V12, V13 | クロス参照 ID 拒否、CEL 検証、GitHub リポジトリ検証・外部 HTTP SSRF/リダイレクト防御 |
| `server / mcp-api` | A01, A08 | V04, V08 | JSON-RPC パラメータ検証、`mcp:access` およびツール別スコープ、テナント所有権 |
| `server / settings-api` | A01, A02, A09 | V08, V13, V16 | 管理者 RBAC・member マスク、OIDC シークレット非露出保持、監査ログ閲覧保護 |
| `server / agent-fleet` | A01, A03, A07, A08, A09 | V04, V05, V06, V12, V15, V16 | `vpe_` 登録トークン、OS/Arch 配布限定、リリース ML-DSA-87 署名、失効時 WS 切断 |
| `server / hub` | A01, A06, A07 | V06, V08, V12, V15 | Event/Terminal Broker 分離、PoP チャレンジ/チケット単回消費・TOCTOU 排他 |
| `server / crypto-pki` | A04, A07, A08, A10 | V06, V11, V12, V13 | AES-256-GCM、Nonce 一意性、CSPRNG、定数時間比較、ML-DSA-87/65、TLS 1.3 mTLS・失効 |
| `server / store` | A01, A04, A05, A06 | V01, V07, V08, V13, V15 | `pgx` パラメータバインド、所有権チェック、トークンハッシュ保存、DB 暗号化保存 |
| `server / review-filter` | A06 | V02 | `.env`・秘密鍵等の不審新規ファイル自動コミット抑止 |
| `server / config` | A02 | V13 | セキュアデフォルト（登録無効・ドメイン非ハードコード） |
| `agent / enrollment-pki` | A02, A04, A08 | V05, V12 | `--ca-sha256` ピンニング、`0600`/`0700` 権限、mTLS 相互認証・証明書自動更新 |
| `agent / sandbox-fs` | A01, A02 | V05, V13 | `ResolveSafePath`、シンボリックリンク脱出、`allowed_roots`、`stateDir` 隔離、`SanitizedEnv` |
| `agent / worktree-git` | A05 | V01, V05 | `WorkspaceID` トラバーサル、フラグ形式 `BaseBranch`・Git パス拒否 |
| `agent / provider-runner` | A05, A06, A10 | V01, V02, V15 | モデル名サニタイズ、`--` セパレータ、非シェル起動、権限承認ゲート、長大履歴行 DoS 防御 |
| `agent / pty-terminal` | A05, A06 | V15 | プロバイダ許可リスト・安全なシェル起動 |
| `agent / self-update` | A08 | V15 | ML-DSA-87 署名・SHA-256 検証、破損バイナリスモークテスト拒否、アトミック置換 |
| `cli / client` | A05 | V01 | URL クエリ・パスパラメータの安全なエスケープ・TLS 検証 |
| `web / auth-ui` | A02, A04, A05, A07, A09 | V01, V07, V13, V14, V16 | `auth_error` XSS、登録非表示、401 強制ログアウト、PAT ワンタイム表示、localStorage 非保持 |
| `web / chat-ui` | A05 | V01, V03 | Chat Markdown XSS 無害化、`rel="noopener noreferrer"`、外部 CDN スクリプト非依存 |
| `web / workspace-ui` | A05 | V01 | `CodeDiffViewer` HTML エスケープ描画 |
| `db / postgres-rls` | A02 | V08, V13 | 全テナントテーブルの `ENABLE` + `FORCE ROW LEVEL SECURITY`、TLS `verify-full` |
| `infra / deploy-ci` | A02, A03 | V13, V15 | `govulncheck` / `npm audit`、コンテナ非 root、イメージ固定、OWASP/ASVS CI 同期ゲート |

---

## 2. 7 列テーブル形式（4 層トレーサビリティ）

```markdown
| ID | ASVS v5.0 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | ASVS Level | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `ASVS-V03-02` | V3.3 Cookie Setup: セッション・OIDC State Cookie 属性 | `server / auth` | Cookie に `__Host-`・`HttpOnly`・`Secure`・`SameSite`・`Path=/` が設定されること | L1 | ⬜ Uncovered | - |
```

- **手動管理列**: `ID`, `元観点 (Ref)`, `Vibe Planet スコープ`（`service / module`）, `ブレークダウンしたテスト項目`, `優先度 / ASVS Level`
- **自動生成列**: `ステータス`, `対応ユニット/E2Eテスト (Auto)`（`➖ N/A` 行は理由を保持）

---

## 3. `@owasp` アノテーション記法

- **Go テスト関数 / `t.Run` サブテスト**:
  ```go
  // @owasp OWASP-A04-04, ASVS-V03-02
  func TestSessionCookieAttributes(t *testing.T) { ... }
  ```
- **Playwright E2E テスト (`web/e2e/*.spec.ts`)**:
  ```ts
  // @owasp OWASP-A05-05, ASVS-V01-06, ASVS-V03-08
  test('sanitizes XSS payloads ...', async ({ page }) => { ... });
  ```
- **スキップ判定**: トップレベルの無条件 `t.Skip` / `test.skip` のみ `⚠️ Skipped`（未カバー扱い・`check` 失敗）。プラットフォーム条件付き `if runtime.GOOS == "windows" { t.Skip(...) }` は除外。
