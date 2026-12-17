# Vibe Planet Security Verification & OWASP Coverage Matrix

本ディレクトリは、Vibe Planet のセキュリティ仕様とテスト網羅性を **OWASP Top 10:2025** および **OWASP ASVS v5.0.0 (V01〜V17)** に基づいて体系的に管理し、単体テスト（Go `*_test.go`）および E2E テスト（Playwright `web/e2e/*.spec.ts`）と**自動紐付け**して継続監視するためのマスタドキュメント群です。

## トレーサビリティ設計（4 層構造）

1. **OWASP / ASVS 元観点 (Ref)**: OWASP Top 10:2025（A01〜A10 / CWE）および OWASP ASVS v5.0.0（V01〜V17 の公式セクション番号）
2. **Vibe Planet スコープ (`service / module`)**: 下記の大分類タクソノミによる適用境界（対象外の場合は `Out-of-Scope` と根拠を明記）
3. **ブレークダウンしたテスト項目**: **1 行 = 1 つの独立した検証関心事**となる原子的なテスト仕様（既テスト項目と未テスト項目を混在させない）
4. **対応ユニット / E2E テスト (Auto)**: テストコードの `// @owasp ...` アノテーションから AST スキャンで自動紐付けされたテスト関数・行番号リンク

---

<!-- OWASP-INDEX-SUMMARY:START -->
### 統合カバレッジダッシュボード (Auto-Generated)

- **全体カバレッジ**: `182 / 182` (**100.0%**) `██████████`（総観点 `192` 件 / 対象外 N/A `10` 件）
- **自動紐付けテスト参照**: `363` 件（Go Unit: `339`, Playwright E2E: `24`）

| 規格 / ドキュメント | 総観点 | 対象数 | カバー済み | 未カバー | N/A | カバレッジ |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| [OWASP Top 10:2025 Security Test Coverage](./owasp-top10.md) | 68 | 67 | 67 | 0 | 1 | **100.0%** |
| [OWASP ASVS v5.0.0 Security Test Coverage](./owasp-asvs.md) | 124 | 115 | 115 | 0 | 9 | **100.0%** |
<!-- OWASP-INDEX-SUMMARY:END -->

---

## ドキュメント構成

- **[owasp-top10.md](./owasp-top10.md)**: **OWASP Top 10:2025** 全 10 カテゴリ（`A01`〜`A10` / ID: `OWASP-Axx-yy`）
- **[owasp-asvs.md](./owasp-asvs.md)**: **OWASP ASVS v5.0.0** 全 17 章（`V01`〜`V17` / ID: `ASVS-Vxx-yy`）
  - **目標レベル方針**: **L2 ベース + 選択的 L3**（Console/PTY・AI 実行基盤・特権操作/Step-up 認証・失効時即時遮断・PTY 監査ログなど RCE 直結の高リスク領域を L3 対象とし、物理 HSM / Four-Eyes 承認 / 外部 Vault 必須 / GC メモリゼロ化等の過剰要件は `➖ N/A` で明示管理）

---

## Vibe Planet スコープ分類（`service / module` タクソノミ）

各テスト項目の「Vibe Planet スコープ」列は、個別ファイル名ではなく以下の `service / module` 大分類で統一表記します。

| Service | Module | 担当責務・主な対象機能 |
| :--- | :--- | :--- |
| `server` | `api-gateway` | HTTP ルーティング、mTLS 専用リスナー (`AgentHandler`)、リレー Host 検証 (`agentRelayGuard`)、SPA 配信、JSON パース・サイズ上限、共通エラー応答 |
| `server` | `auth` | ローカルパスワード (Argon2id)、Passkey (WebAuthn)、OIDC、Cloudflare Access JWT、セッション管理、PAT、CSRF、レート制限、HTTP セキュリティヘッダ、Trusted Proxy IP |
| `server` | `workspace-api` | Project / Workspace / File / Git / Session / Attachment / PTY Terminal WS / Provider Login WS |
| `server` | `kanban-api` | Task / Kanban Workspace / CEL フィルタ式評価・生成 / GitHub Issues 同期 / Task-to-Agent Attempt |
| `server` | `mcp-api` | JSON-RPC 2.0 MCP サーバー (`/api/v1/mcp`)、ツール別スコープ・テナント分離 |
| `server` | `settings-api` | Server ランタイム設定 RBAC、User レビュー設定、監査ログ閲覧 API |
| `server` | `agent-fleet` | 登録トークン (`vpe_`)、証明書発行・ローテーション・失効、エージェントバイナリ配信・署名ヘッダ |
| `server` | `hub` | EventBroker、TerminalBroker、Agent WS Hub、PoP チャレンジ/チケット単回消費 |
| `server` | `crypto-pki` | AES-256-GCM 暗号、CSPRNG、定数時間比較、Post-Quantum ML-DSA-87/65 PKI、TLS 1.3 mTLS、リリース署名 |
| `server` | `store` | PostgreSQL `pgx` クエリ層、リソース所有権チェック、トランザクション・RLS セッション変数設定 |
| `server` | `review-filter` | 機密・不審ファイル（`.env` / 秘密鍵等）の自動コミット抑止フィルタ |
| `server` | `config` | 環境変数・設定読込、セキュアデフォルト、TrustDomain 導出 |
| `agent` | `enrollment-pki` | CA SHA-256 ピンニング、ローカル ML-DSA-65 鍵生成 (`0600`)、CSR、mTLS/PoP 通信、証明書自動更新 |
| `agent` | `sandbox-fs` | `ResolveSafePath`、シンボリックリンク脱出防止、`allowed_roots`、`stateDir` 隔離、`BrowseDir`、子プロセス環境変数サニタイズ |
| `agent` | `worktree-git` | Git Worktree 作成/削除、Git Diff/Apply/Revert、ブランチ名・パス検証 |
| `agent` | `provider-runner` | AI CLI ドライバ (`claude`/`codex`/`agy`/`gemini`/`copilot`/`shell`)、引数サニタイズ、権限承認・Elicitation ゲート、ローカル履歴読込 |
| `agent` | `pty-terminal` | PTY シェル起動・サイズ制御・プロバイダログイン端末 |
| `agent` | `self-update` | 署名付きバイナリ取得、ML-DSA-87/SHA-256 検証、自己起動スモークテスト、アトミック置換 |
| `cli` | `client` | `vibe-planet-cli` PAT 認証・HTTP リクエスト・URL/パスエスケープ |
| `web` | `auth-ui` | LoginPage、OIDC/Passkey 導線、401 強制ログアウト、Security/PAT/Sessions/AuditLogs UI |
| `web` | `chat-ui` | ChatPage、Markdown 描画・XSS 防御、添付ファイル、権限承認/Elicitation UI |
| `web` | `workspace-ui` | WorkspaceStudio、CodeDiffViewer、TerminalPane、LocalPathPicker |
| `web` | `kanban-ui` | KanbanPage、CEL Builder、GitHubSyncModal |
| `db` | `postgres-rls` | PostgreSQL 17 スキーマ、`ENABLE` / `FORCE ROW LEVEL SECURITY`、DB TLS `verify-full` |
| `infra` | `deploy-ci` | Dockerfile、Kubernetes マニフェスト、Cloudflare Tunnel/Access、GitHub Actions CI、Go/npm 依存パッケージ管理 |

---

## 運用コマンド & スキル連動

```bash
# 自動紐付け・サマリー再生成（owasp-top10.md / owasp-asvs.md / README.md）
./.agents/skills/owasp-security-coverage/scripts/owasp-cov.sh sync

# 整合性チェック（go test -race ./... でも自動実行）
./.agents/skills/owasp-security-coverage/scripts/owasp-cov.sh check

# 未カバー項目の抽出
./.agents/skills/owasp-security-coverage/scripts/owasp-cov.sh uncovered --standard top10
./.agents/skills/owasp-security-coverage/scripts/owasp-cov.sh uncovered --standard asvs
```

- 連動スキル: `.agents/skills/owasp-security-coverage/SKILL.md` / `.agents/skills/tdd-playwright-e2e/SKILL.md`
