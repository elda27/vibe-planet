# OWASP ASVS v5.0.0 Security Test Coverage

本ドキュメントは **OWASP ASVS (Application Security Verification Standard) v5.0.0**（2025 年 5 月リリース）の**全 17 章（`V01`〜`V17`）**について、**ASVS v5.0 元観点 (Section) → Vibe Planet スコープ (`service / module`) → 原子的なテスト項目 → 対応ユニット/E2E テスト** の 4 層を網羅管理します。

- **ASVS 適用方針（L2 + 選択的 L3）**:
  - `L1`: すべての Web アプリ・API で必須のベースライン検証
  - `L2`: マルチテナント・コード実行基盤としての**全体標準目標レベル**
  - `L3`: **Console (PTY)・AI 実行基盤・特権操作/セッション・PKI/通信・監査**など RCE 直結の高リスク領域に限定して適用する選択的 L3（物理 HSM・Four-Eyes 承認・外部 Vault 必須・メモリゼロ化等の過剰要件は `➖ N/A` で明示管理）
- インデックス・スコープ定義: [README.md](./README.md) / OWASP Top 10:2025: [owasp-top10.md](./owasp-top10.md)

---

<!-- OWASP-COVERAGE-SUMMARY:START -->
### カバレッジサマリー (Auto-Generated)

- **対象内カバレッジ**: `115 / 115` (**100.0%**) `██████████`（総観点 `124` 件）
- **内訳**: ✅ Covered `115` / ⬜ Uncovered `0` / ⚠️ Skipped `0` / ➖ N/A `9`
- **優先度 / Level 別**: L1 `65/65` | L2 `40/40` | L3 `10/10`
- **自動紐付けテスト参照数**: `199` 件（Go Unit: `186`, Playwright E2E: `13`）

| カテゴリ / 章 | 総観点 | 対象数 | カバー済み | 未カバー | N/A | カバレッジ |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| V01 - Encoding and Sanitization | 10 | 10 | 10 | 0 | 0 | **100.0%** |
| V02 - Validation and Business Logic | 9 | 9 | 9 | 0 | 0 | **100.0%** |
| V03 - Web Frontend Security | 9 | 9 | 9 | 0 | 0 | **100.0%** |
| V04 - API and Web Service | 7 | 6 | 6 | 0 | 1 | **100.0%** |
| V05 - File Handling | 8 | 8 | 8 | 0 | 0 | **100.0%** |
| V06 - Authentication | 13 | 11 | 11 | 0 | 2 | **100.0%** |
| V07 - Session Management | 10 | 10 | 10 | 0 | 0 | **100.0%** |
| V08 - Authorization | 11 | 10 | 10 | 0 | 1 | **100.0%** |
| V09 - Self-contained Tokens | 3 | 3 | 3 | 0 | 0 | **100.0%** |
| V10 - OAuth and OIDC | 5 | 4 | 4 | 0 | 1 | **100.0%** |
| V11 - Cryptography | 8 | 6 | 6 | 0 | 2 | **100.0%** |
| V12 - Secure Communication | 6 | 6 | 6 | 0 | 0 | **100.0%** |
| V13 - Configuration | 8 | 7 | 7 | 0 | 1 | **100.0%** |
| V14 - Data Protection | 3 | 3 | 3 | 0 | 0 | **100.0%** |
| V15 - Secure Coding and Architecture | 7 | 7 | 7 | 0 | 0 | **100.0%** |
| V16 - Security Logging and Error Handling | 6 | 6 | 6 | 0 | 0 | **100.0%** |
| V17 - WebRTC | 1 | 0 | 0 | 0 | 1 | - |
<!-- OWASP-COVERAGE-SUMMARY:END -->

---

## 検証章別マトリクス (OWASP ASVS v5.0.0: V01〜V17)

### V01 - Encoding and Sanitization

| ID | ASVS v5.0 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | ASVS Level | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `ASVS-V01-01` | V1.2 Injection Prevention: SQL インジェクション防御（パラメータ化クエリ） | `server / store` | ストア層の全 DB クエリが `pgx` プレースホルダ (`$1`...) を使用し、ユーザー入力の文字列結合 SQL が存在しないこと | L1 | ✅ Covered | [`TestStoreUsesOnlyParameterizedSQLQueries`](../../internal/store/security_schema_test.go#L67) |
| `ASVS-V01-02` | V1.2 Injection Prevention: シェルコマンドエスケープ | `server / workspace-api` | シェルコマンド構築時の単一引用符エスケープ (`shellSingleQuote`) が `$(...)`・バッククォート・シングルクォートを無害化すること | L1 | ✅ Covered | [`TestServiceRejectsUnsafeInputAndEscapesConfig`](../../internal/agent/service_test.go#L283)<br>[`TestBuildEnrollmentCommands`](../../internal/api/agent_enrollment_test.go#L9)<br>[`TestShellSingleQuoteAndAttachmentMIMEAllowlist`](../../internal/api/security_test.go#L201) |
| `ASVS-V01-03` | V1.2 Injection Prevention: AI プロバイダ CLI 引数インジェクション防御 | `agent / provider-runner` | プロバイダ起動コマンドでフラグ形式モデル名 (`--dangerously-...`) が除去され、プロンプト前に `--` セパレータが挿入されること | L1 | ✅ Covered | [`TestSanitizeModelNameAndBuildProviderCommandModels`](../../internal/agent/models_test.go#L256)<br>[`TestAgentSecurityHardening`](../../internal/agent/sandbox_test.go#L224) |
| `ASVS-V01-04` | V1.2 Injection Prevention: Git Worktree / Apply / Revert 引数・パスインジェクション防御 | `agent / worktree-git` | `CreateWorktree` のフラグ形式 `BaseBranch` や `GitApply`/`GitRevert` の `--option`・絶対パス・`../` が拒否されること | L1 | ✅ Covered | [`TestGitApplyAndRevertRejectUnsafePaths`](../../internal/agent/review_git_test.go#L230)<br>[`TestAgentSecurityHardening`](../../internal/agent/sandbox_test.go#L224) |
| `ASVS-V01-05` | V1.2 Injection Prevention: URL・クエリパラメータの安全なエンコード | `cli / client` | `vibe-planet-cli` の `project_id` クエリや `task_id` パス組み立てで URL エスケープとパスインジェクション検証が行われること | L1 | ✅ Covered | [`TestCLIPathAndQueryEscapingPreventsInjection`](../../cmd/vibe-planet-cli/main_test.go#L9) |
| `ASVS-V01-06` | V1.2 Injection Prevention: HTML / Markdown コンテキスト出力エンコーディング | `web / chat-ui` | Chat Markdown 描画で `<script>`・`<img onerror>`・`javascript:` URI が実行不能化されること | L1 | ✅ Covered | [`E2E: safely escapes XSS payloads and blocks javascript: URLs in notifications`](../../web/e2e/notifications.spec.ts#L570)<br>[`E2E: sanitizes XSS payloads and enforces noopener noreferrer on external links in Chat Markdown`](../../web/e2e/security.spec.ts#L241) |
| `ASVS-V01-07` | V1.2 Injection Prevention: コード差分表示の HTML エスケープ | `web / workspace-ui` | `CodeDiffViewer` が `<script>` や HTML タグを含むソースコード差分を安全にテキスト描画し XSS 発火しないこと | L1 | ✅ Covered | [`E2E: safely escapes HTML and script XSS payloads in CodeDiffViewer without executing scripts`](../../web/e2e/security.spec.ts#L305) |
| `ASVS-V01-08` | V1.2 Injection Prevention: クエリパラメータ由来エラー表示の XSS 防御 | `web / auth-ui` | ログイン画面の `auth_error` クエリパラメータに `<script>` を渡しても固定文言のみ表示されスクリプト実行されないこと | L1 | ✅ Covered | [`E2E: hides self-registration when disabled and safely handles auth_error query parameter`](../../web/e2e/security.spec.ts#L67) |
| `ASVS-V01-09` | V1.3 Sanitization: 添付ファイル危険 MIME サニタイズ（SVG 遮断） | `server / workspace-api` | `image/svg+xml` 添付ファイルに対してインライン `preview_url` を生成せず、許可画像 MIME (`image/png` 等) のみ許可すること | L1 | ✅ Covered | [`TestShellSingleQuoteAndAttachmentMIMEAllowlist`](../../internal/api/security_test.go#L201) |
| `ASVS-V01-10` | V1.5 Safe Deserialization: JSON デシリアライズ制約・XML/XXE 非該当 | `server / api-gateway` | `readJSON` が 2MiB 上限・不正 JSON・末尾余剰データを拒否し、安全でない動的デシリアライザや XML パーサーを使用しないこと | L1 | ✅ Covered | [`TestReadJSONBodySizeLimit`](../../internal/api/security_test.go#L341) |

### V02 - Validation and Business Logic

| ID | ASVS v5.0 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | ASVS Level | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `ASVS-V02-01` | V2.2 Input Validation: ユーザー名・識別子のポジティブ検証 | `server / auth` | ユーザー名検証が英小文字・数字・許可記号のみ受理し、SQLi・XSS・`../`・長大文字列・先頭ハイフンを拒否すること | L1 | ✅ Covered | [`TestUsernameValidationRejectsInjectionAndTraversal`](../../internal/auth/auth_test.go#L287) |
| `ASVS-V02-02` | V2.2 Input Validation: ターミナルサイズ境界値検証 | `server / workspace-api` | PTY 端末の `cols`/`rows` 範囲外値や非数値が安全なデフォルト値へフォールバックされること | L1 | ✅ Covered | [`TestParseTerminalSize`](../../internal/api/terminal_test.go#L24) |
| `ASVS-V02-03` | V2.2 Input Validation: Kanban CEL フィルタ式の構文・安全評価検証 | `server / kanban-api` | 不正な CEL 式・未許可演算子・過大長式がワークスペース保存/評価時に 400 拒否されること | L1 | ✅ Covered | [`TestKanbanColumnHookValidationAndTenantIsolation`](../../internal/api/kanban_hooks_test.go#L97)<br>[`TestKanbanWorkspaceCRUDAndCELValidation`](../../internal/api/kanban_workspace_test.go#L17)<br>[`TestKanbanWorkspaceProjectCELAggregationAndValidation`](../../internal/api/kanban_workspace_test.go#L318)<br>[`TestKanbanWorkspaceMultiProjectPerColumnCELAndAutoRemotes`](../../internal/api/kanban_workspace_test.go#L525)<br>[`TestKanbanAutomationStatesAndCustomWorkflowColumns`](../../internal/api/kanban_workspace_test.go#L680) |
| `ASVS-V02-04` | V2.2 Input Validation: GitHub リポジトリ指定の形式検証 | `server / kanban-api` | `ParseGitHubRepo` が `owner/repo` 形式外・パストラバーサル・任意別ホスト URL を拒否すること | L1 | ✅ Covered | [`TestParseGitHubRepoValidation`](../../internal/kanban/github_test.go#L13) |
| `ASVS-V02-05` | V2.3 Business Logic Security: Kanban タスク親子・状態遷移・クロス参照整合性 | `server / kanban-api` | 存在しない親タスク・別テナントのプロジェクト/エージェント/ワークスペース/セッション紐付けが拒否されること | L1 | ✅ Covered | [`TestKanbanColumnHookValidationAndTenantIsolation`](../../internal/api/kanban_hooks_test.go#L97)<br>[`TestKanbanAutomationStatesAndCustomWorkflowColumns`](../../internal/api/kanban_workspace_test.go#L680)<br>[`TestKanbanHandlersRejectCrossTenantReferences`](../../internal/api/tenant_isolation_test.go#L422) |
| `ASVS-V02-06` | V2.3 Business Logic Security: AI 権限承認・Elicitation ゲートのバイパス防止 | `agent / provider-runner` | `waiting_permission` / Elicitation 待ち状態で未承認実行されず、不正 ID や拒否応答でツール実行が中断されること | L2 | ✅ Covered | [`TestPermissionGateRejectsInvalidIDAndEnforcesDenial`](../../internal/agent/drivers_test.go#L1078)<br>[`TestAgyACPDriverElicitationDecline`](../../internal/agent/drivers_test.go#L1119)<br>[`TestPTYAuthorizationStepUpMFAAuditLogsAndPermissionIsolation`](../../internal/api/security_controls_integration_test.go#L681) |
| `ASVS-V02-07` | V2.3 Business Logic Security: 不審・機密ファイルの自動コミット抑止 | `server / review-filter` | `.env`・秘密鍵・`*.tfstate` 等の不審新規ファイルがデフォルトフィルタでブロックされ自動コミット対象から除外されること | L2 | ✅ Covered | [`TestAgentGitReviewChangesAnnotatesBlockedFilesAndEnforcesTenantIsolation`](../../internal/api/review_handlers_test.go#L135)<br>[`TestAgentGitApplyFiltersSuspiciousNewFilesAndHonorsAutoCommitSetting`](../../internal/api/review_handlers_test.go#L197)<br>[`TestEvaluateDefaultSettingsBlocksSuspiciousNewFiles`](../../internal/reviewfilter/filter_test.go#L33) |
| `ASVS-V02-08` | V2.4 Anti-automation: 認証エンドポイントのレート制限とメモリ枯渇防止 | `server / auth` | ログイン等の連続試行が IP レート制限 (429) で抑止され、期限切れバケットが自動掃除されること | L1 | ✅ Covered | [`TestRegistrationDisabledAndLoginRateLimit`](../../internal/api/security_test.go#L306)<br>[`TestRateLimiter`](../../internal/auth/auth_test.go#L32)<br>[`TestRateLimiterPrunesExpiredBuckets`](../../internal/auth/auth_test.go#L115) |
| `ASVS-V02-09` | V2.4 Anti-automation: 大容量ログ/履歴読込の DoS 制限 | `agent / provider-runner` | ローカル履歴パーサが上限超過の長大行を安全にスキップし、メモリ枯渇やクラッシュを起こさないこと | L2 | ✅ Covered | [`TestForEachLimitedLineSkipsOversizedLine`](../../internal/agent/local_history_test.go#L266) |

### V03 - Web Frontend Security

| ID | ASVS v5.0 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | ASVS Level | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `ASVS-V03-01` | V3.2 Unintended Content Interpretation: MIME スニッフィング防止 | `server / api-gateway` | 全レスポンス（メイン・エージェント両ハンドラ）に `X-Content-Type-Options: nosniff` が付与されること | L1 | ✅ Covered | [`TestSecurityHeadersPresentOnMainAndAgentHandlers`](../../internal/api/endpoint_protection_test.go#L380)<br>[`TestUnauthenticatedRequestsBlockedOnProtectedRoutes`](../../internal/api/security_test.go#L233)<br>[`TestSecurityHeadersHTTPvsHTTPS`](../../internal/auth/auth_test.go#L162) |
| `ASVS-V03-02` | V3.3 Cookie Setup: セッション・OIDC State Cookie 属性 | `server / auth` | Cookie に `__Host-`（HTTPS 時）・`HttpOnly`・`Secure`・`SameSite`・`Path=/` が設定されること | L1 | ✅ Covered | [`TestCookieSecurityAttributesHTTPSAndHTTP`](../../internal/auth/security_controls_test.go#L414) |
| `ASVS-V03-03` | V3.4 Browser Security Headers: CSP・クリックジャッキング・Referrer 保護 | `server / auth` | `Content-Security-Policy` (`default-src 'self'`, `script-src 'self'`, `frame-ancestors 'none'`), `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer` が付与されること | L1 | ✅ Covered | [`TestSecurityHeadersPresentOnMainAndAgentHandlers`](../../internal/api/endpoint_protection_test.go#L380)<br>[`TestSecurityHeadersAndCSRF`](../../internal/auth/auth_test.go#L48)<br>[`TestSecurityHeadersHTTPvsHTTPS`](../../internal/auth/auth_test.go#L162) |
| `ASVS-V03-04` | V3.4 Browser Security Headers: HSTS の HTTPS 限定付与 | `server / auth` | HTTPS リスナーでは `Strict-Transport-Security` が付与され、非 HTTPS ローカル開発モードでは誤付与されないこと | L1 | ✅ Covered | [`TestSecurityHeadersPresentOnMainAndAgentHandlers`](../../internal/api/endpoint_protection_test.go#L380)<br>[`TestSecurityHeadersAndCSRF`](../../internal/auth/auth_test.go#L48)<br>[`TestSecurityHeadersHTTPvsHTTPS`](../../internal/auth/auth_test.go#L162) |
| `ASVS-V03-05` | V3.5 Browser Origin Separation: CSRF 防御（Origin / Referer / Sec-Fetch-Site） | `server / auth` | 状態変更 API・ログアウトでクロスオリジン・サブドメイン偽装・`Sec-Fetch-Site: cross-site/same-site`・不正 Referer が 403 拒否されること | L1 | ✅ Covered | [`TestPublicAuthEndpointGuardsAndCSRF`](../../internal/api/endpoint_protection_test.go#L313)<br>[`TestLogoutCSRFProtection`](../../internal/api/security_test.go#L278)<br>[`TestSecurityHeadersAndCSRF`](../../internal/auth/auth_test.go#L48)<br>[`TestCSRFValidSameOriginEdgeCases`](../../internal/auth/auth_test.go#L191) |
| `ASVS-V03-06` | V3.5 Browser Origin Separation: 過度な CORS ヘッダ非出力 | `server / api-gateway` | 同一オリジン SPA 構成において `Access-Control-Allow-Origin: *` や任意 Origin リフレクションヘッダを返却しないこと | L1 | ✅ Covered | [`TestPostAuthRedirectSanitizationAndStrictNoWildcardCORS`](../../internal/api/gateway_security_test.go#L92) |
| `ASVS-V03-07` | V3.6 External Resource Integrity: 外部 CDN スクリプト非依存 / SRI | `web / chat-ui` | フロントエンドビルドおよび HTML が外部 CDN からの未検証 `<script>` 読込を含まず、全アセットを自己配信 (`script-src 'self'`) すること | L2 | ✅ Covered | [`TestPinnedBaseImagesAndNoExternalCDNScripts`](../../internal/config/deploy_security_test.go#L67)<br>[`E2E: never stores credentials or PAT secrets in browser storage and loads only self-hosted assets`](../../web/e2e/security.spec.ts#L423) |
| `ASVS-V03-08` | V3.7 Other Browser Security: 外部リンクのタブナビング防止 | `web / chat-ui` | Chat Markdown の外部リンクに `target="_blank"` と `rel="noopener noreferrer"` が強制付与されること | L1 | ✅ Covered | [`E2E: sanitizes XSS payloads and enforces noopener noreferrer on external links in Chat Markdown`](../../web/e2e/security.spec.ts#L241) |
| `ASVS-V03-09` | V3.7 Other Browser Security: オープンリダイレクト防止 | `server / auth` | ログイン・OIDC コールバック後のリダイレクト先として外部ドメインや `//evil.example` が拒否または安全パスへ限定されること | L1 | ✅ Covered | [`TestPostAuthRedirectSanitizationAndStrictNoWildcardCORS`](../../internal/api/gateway_security_test.go#L92) |

### V04 - API and Web Service

| ID | ASVS v5.0 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | ASVS Level | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `ASVS-V04-01` | V4.1 Generic Web Service: 未知 API パスの安全応答と認証一貫性 | `server / api-gateway` | 未知 `/api/*` パスが SPA `index.html` ではなく `application/json` の 404 を返し、全保護 API が認証ミドルウェアを通ること | L1 | ✅ Covered | [`TestUnauthenticatedRequestsRejectedAcrossProtectedEndpoints`](../../internal/api/endpoint_protection_test.go#L18)<br>[`TestSPAHandlerBlocksTraversalAndUnknownAPIPathsReturn404JSON`](../../internal/api/endpoint_protection_test.go#L419) |
| `ASVS-V04-02` | V4.1 Generic Web Service: JSON-RPC 2.0 MCP 入力・メソッド検証 | `server / mcp-api` | MCP エンドポイントが未許可メソッド・不正 JSON-RPC パラメータ・必須項目欠落を適切なエラーコード (`-32601`/`-32602`) で拒否すること | L1 | ✅ Covered | [`TestMCPCreateTaskEnforcesProjectOwnershipAndValidation`](../../internal/api/tenant_isolation_test.go#L351) |
| `ASVS-V04-03` | V4.2 HTTP Message Structure: Host ヘッダ検証・リレーパス正規化 | `server / api-gateway` | 未許可 `Host` ヘッダ（偽装・末尾ドット・大文字/ポート違い）および `/api/v1/agent/../` パス遡上が 403 拒否されること | L1 | ✅ Covered | [`TestAgentRelayGuardBlocksPathTraversalAndAllUserRoutes`](../../internal/api/endpoint_protection_test.go#L231)<br>[`TestAgentRelayGuardHostHardening`](../../internal/api/security_test.go#L86) |
| `ASVS-V04-04` | V4.2 HTTP Message Structure: 信頼プロキシ境界と転送ヘッダ偽装防止 | `server / auth` | 非信頼ピアおよび直接 TLS リスナーからの `CF-Connecting-IP` / `X-Forwarded-For` を無視し、信頼プロキシ CIDR のみ受理すること | L1 | ✅ Covered | [`TestClientIPTrustedProxiesAndSpoofing`](../../internal/auth/auth_test.go#L82) |
| `ASVS-V04-05` | V4.3 GraphQL: GraphQL セキュリティ要件 | `Out-of-Scope` | GraphQL エンドポイントを提供しないこと | L1 | ➖ N/A | N/A: GraphQL 未使用（REST + WS + JSON-RPC MCP のみ） |
| `ASVS-V04-06` | V4.4 WebSocket: ブラウザ向け WebSocket の CSWSH Origin 検証 | `server / workspace-api` | `/api/v1/ws/events`・`/terminal/ws`・`/provider-login/ws` のアップグレード時にクロスオリジン `Origin` が拒否されること | L1 | ✅ Covered | [`TestBrowserWebSocketsRejectCrossOriginRequests`](../../internal/api/gateway_security_test.go#L14)<br>[`TestPushSubscriptionValidationSSRFAndKeyRedaction`](../../internal/api/notifications_handlers_test.go#L399)<br>[`TestValidateEndpointURLSSRFProtection`](../../internal/webpush/webpush_test.go#L198)<br>[`TestClientSendDeliveryExpiryAndRedirectBlocking`](../../internal/webpush/webpush_test.go#L252) |
| `ASVS-V04-07` | V4.4 WebSocket: エージェント WebSocket の暗号認証必須化 | `server / agent-fleet` | `/api/v1/agent/ws` が mTLS クライアント証明書またはワンタイム PoP チケットなしでは 401 拒否されること | L2 | ✅ Covered | [`TestAgentCryptographicEndpointsRequireMTLSOrPoP`](../../internal/api/endpoint_protection_test.go#L162) |

### V05 - File Handling

| ID | ASVS v5.0 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | ASVS Level | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `ASVS-V05-01` | V5.2 File Upload & Content: 添付ファイルサイズ・MIME 許可リスト | `server / workspace-api` | 添付ペイロードのサイズ上限超過および危険 MIME (`image/svg+xml` 等) プレビュー生成が拒否されること | L1 | ✅ Covered | [`TestShellSingleQuoteAndAttachmentMIMEAllowlist`](../../internal/api/security_test.go#L201) |
| `ASVS-V05-02` | V5.3 File Storage: エージェントファイル操作のパストラバーサル・シンボリックリンク脱出防止 | `agent / sandbox-fs` | `ResolveSafePath` が `../` 遡上およびワークスペース外を指すシンボリックリンク経由の読み書きを拒否すること | L1 | ✅ Covered | [`TestSandboxPathContainment`](../../internal/agent/sandbox_test.go#L14) |
| `ASVS-V05-03` | V5.3 File Storage: `allowed_roots` 境界強制と `BrowseDir` 隔離 | `agent / sandbox-fs` | `ValidateAllowedRoot` および `BrowseDir` が許可ルート外の絶対パス・相対遡上を拒否すること | L1 | ✅ Covered | [`TestSearchFilesSandboxingAndRanking`](../../internal/agent/commands_test.go#L296)<br>[`TestSandboxPathContainment`](../../internal/agent/sandbox_test.go#L14)<br>[`TestBrowseDir`](../../internal/agent/sandbox_test.go#L126) |
| `ASVS-V05-04` | V5.3 File Storage: エージェント秘密鍵格納ディレクトリ (`stateDir`) の自己隔離 | `agent / sandbox-fs` | `allowed_roots` に `$HOME` が含まれていても `stateDir`（`client.key`, `agent.json`）の閲覧・読み書きが拒否されること | L2 | ✅ Covered | [`TestAgentSecurityHardening`](../../internal/agent/sandbox_test.go#L224) |
| `ASVS-V05-05` | V5.3 File Storage: 秘密鍵・状態ディレクトリの厳格パーミッション (`0600`/`0700`) | `agent / enrollment-pki` | エージェント登録時に `stateDir` が `0700`、秘密鍵 `client.key` が `0600` で作成され他ユーザーから読めないこと | L2 | ✅ Covered | [`TestSaveCredentialsEnforces0700DirAnd0600PrivateKey`](../../internal/agent/enroll_test.go#L357) |
| `ASVS-V05-06` | V5.3 File Storage: Git Worktree ID トラバーサル防止 | `agent / worktree-git` | `CreateWorktree` が `../../escape` のようなパストラバーサルを含む `WorkspaceID` を拒否すること | L1 | ✅ Covered | [`TestAgentSecurityHardening`](../../internal/agent/sandbox_test.go#L224) |
| `ASVS-V05-07` | V5.4 File Download: SPA 静的ファイル配信の webroot 外トラバーサル防止 | `server / api-gateway` | `spaHandler` が `/../secret.txt`・`/../../etc/passwd`・`/assets/../../...` で webroot 外ファイルを漏洩しないこと | L1 | ✅ Covered | [`TestSPAHandlerBlocksTraversalAndUnknownAPIPathsReturn404JSON`](../../internal/api/endpoint_protection_test.go#L419)<br>[`TestSPAHandlerPreventsPathTraversal`](../../internal/api/security_test.go#L355) |
| `ASVS-V05-08` | V5.4 File Download: エージェントバイナリ配布の OS/Arch 許可リスト・レート/同時接続制御・認証保護 | `server / agent-fleet` | 許可された OS/Arch バイナリのみ配布し、公開ダウンロードにレート・同時接続上限とトラバーサル拒否を適用しつつ、一覧・自動更新エンドポイントの認証/スコープ保護を維持すること | L1 | ✅ Covered | [`TestCatalogDiscoveryAndCacheInvalidation`](../../internal/agentdist/catalog_test.go#L13)<br>[`TestAgentReleaseEndpointsSecurityAndSigning`](../../internal/api/agent_update_test.go#L21)<br>[`TestAuthedRouteTableInteractiveAndPATScopeEnforcement`](../../internal/api/endpoint_protection_test.go#L506) |

### V06 - Authentication

| ID | ASVS v5.0 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | ASVS Level | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `ASVS-V06-01` | V6.2 Password Security: 最小長強制・64 文字超の長大パスワード許容 | `server / auth` | 規定最小長未満のパスワードを拒否しつつ、64 文字以上の長いパスフレーズが切り詰められずハッシュ・検証できること | L1 | ✅ Covered | [`TestPasswordPolicyMinLengthAndLongPassphraseNoTruncation`](../../internal/auth/security_controls_test.go#L461) |
| `ASVS-V06-02` | V6.2 Password Security: パスワード変更時の現在パスワード検証・確認入力一致 | `server / auth` | `handleChangePassword` が誤った現在パスワードを拒否し、UI でも最小長・確認入力不一致時に API 送信を抑止すること | L1 | ✅ Covered | [`TestPasswordChangeSessionRevocationOwnershipAndAntiEnumeration`](../../internal/api/security_controls_integration_test.go#L445)<br>[`E2E: enforces client-side password length and confirmation checks before calling API`](../../web/e2e/security.spec.ts#L122) |
| `ASVS-V06-03` | V6.2 Password Security: 既知の弱いパスワード・ユーザー名同一パスワード拒否 | `server / auth` | ユーザー名と同一または脆弱なパスワードが登録・変更時に拒否されること | L1 | ✅ Covered | [`TestValidatePasswordPolicyRejectsUsernameAndWeakPasswords`](../../internal/auth/security_controls_test.go#L487) |
| `ASVS-V06-04` | V6.2 Password Security: Argon2id ハッシュ保存と不正ハッシュフォーマット拒否 | `server / auth` | Argon2id（固有ソルト）でハッシュ検証され、別アルゴリズム・パラメータ 0・破損ハッシュが必ず失敗すること | L1 | ✅ Covered | [`TestArgon2idPasswordHashing`](../../internal/auth/auth_test.go#L15)<br>[`TestVerifyPasswordRejectsMalformedHashes`](../../internal/auth/auth_test.go#L270) |
| `ASVS-V06-05` | V6.3 General Authentication: 認証失敗応答の均一化・無効アカウント拒否 | `server / auth` | 存在しないユーザーと誤パスワードで同一エラーを返し、`disabled=true` ユーザーの全認証経路ログインを拒否すること | L1 | ✅ Covered | [`TestPasswordChangeSessionRevocationOwnershipAndAntiEnumeration`](../../internal/api/security_controls_integration_test.go#L445)<br>[`TestOIDCLoginStateNonceClaimsGroupsAutoCreateAndDisabledUser`](../../internal/auth/security_controls_test.go#L797) |
| `ASVS-V06-06` | V6.4 Factor Lifecycle & Recovery: 自己パスワードリカバリ | `Out-of-Scope` | メール/秘密質問による自己リカバリを持たず、管理者操作または OIDC IdP へ委譲する設計であること | L1 | ➖ N/A | N/A: セルフサービス型パスワードリセット機能未実装 |
| `ASVS-V06-07` | V6.6 Out-of-Band Authentication: SMS / メール OTP | `Out-of-Scope` | SMS/メール OTP に依存せず Passkey (WebAuthn) / OIDC を採用すること | L2 | ➖ N/A | N/A: SMS/メール OTP 認証未使用 |
| `ASVS-V06-08` | V6.7 Cryptographic Auth: Passkey (WebAuthn) 登録/認証・RPID/Origin・クローン検知 | `server / auth` | WebAuthn のチャレンジ単回消費・RPID/Origin 検証・署名カウンタ逆行時のクローン警告拒否が機能すること | L2 | ✅ Covered | [`TestWebAuthnChallengeSingleUseOriginCloneWarningAndCASConcurrency`](../../internal/auth/security_controls_test.go#L987) |
| `ASVS-V06-09` | V6.7 Cryptographic Auth: エージェント登録トークン (`vpe_`) の期限・単回消費 | `server / agent-fleet` | 15 分期限切れ・使用済み・不正形式の `vpe_` 登録トークンによるエージェント登録が拒否されること | L2 | ✅ Covered | [`TestEnrollmentTokenExpiryMalformedAndConcurrentConsumption`](../../internal/api/security_controls_integration_test.go#L575) |
| `ASVS-V06-10` | V6.7 Cryptographic Auth: エージェント PoP チャレンジ・チケットの単回消費と署名検証 | `server / hub` | PoP チャレンジの ML-DSA-65 署名改ざん・未知チャレンジが 401 拒否され、チャレンジおよびチケットが 1 回限り消費されること | L2 | ✅ Covered | [`TestPKI_MTLSHandshakeAndRevocation`](../../internal/crypto/pki_test.go#L44)<br>[`TestPoPChallengeAndTicketSingleUse`](../../internal/hub/hub_test.go#L73) |
| `ASVS-V06-11` | V6.7 Cryptographic Auth: エージェント mTLS X.509 SPIFFE 証明書検証 | `server / crypto-pki` | SPIFFE URI SAN から `(user_id, agent_id)` を検証し、無証明書・不正 CA・失効証明書を拒否すること | L2 | ✅ Covered | [`TestPKI_MTLSHandshakeAndRevocation`](../../internal/crypto/pki_test.go#L44) |
| `ASVS-V06-12` | V6.8 Identity Provider Auth: 外部 IdP (OIDC / CF Access) 無効時の遮断 | `server / auth` | OIDC 無効時は `/oidc/login`・`/oidc/callback` が 404 拒否され、CF Access 無効時は `Cf-Access-Jwt-Assertion` ヘッダが無視されること | L1 | ✅ Covered | [`TestPublicAuthEndpointGuardsAndCSRF`](../../internal/api/endpoint_protection_test.go#L313) |
| `ASVS-V06-13` | V6.5 General MFA Requirements: 管理者・Console 利用者向けフィッシング耐性 MFA (Passkey/WebAuthn) 強制ポリシー | `server / auth` | 管理者や Console 利用ユーザーに対して Passkey/WebAuthn（または OIDC MFA）を必須化でき、パスワード単体での特権操作を制限できること | L3 | ✅ Covered | [`TestPTYAuthorizationStepUpMFAAuditLogsAndPermissionIsolation`](../../internal/api/security_controls_integration_test.go#L681)<br>[`TestStepUpReauthAndMFAPolicyEnforcement`](../../internal/auth/security_controls_test.go#L1141) |

### V07 - Session Management

| ID | ASVS v5.0 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | ASVS Level | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `ASVS-V07-01` | V7.2 Fundamental Session Security: セッション固定攻撃防止・高エントロピートークン | `server / auth` | 認証成功ごとに新しい CSPRNG セッショントークン（256bit 相当）が発行され、認証前セッションを再利用しないこと | L1 | ✅ Covered | [`TestSessionLifecycleRotationHashingExpiryIdleAndAnomaly`](../../internal/auth/security_controls_test.go#L518) |
| `ASVS-V07-02` | V7.2 Fundamental Session Security: セッション/PAT のハッシュ保存・URL 非露出 | `server / store` | セッショントークンおよび PAT が SHA-256 ハッシュのみ DB 保存され、URL クエリパラメータでのトークン受理を行わないこと | L1 | ✅ Covered | [`TestSessionLifecycleRotationHashingExpiryIdleAndAnomaly`](../../internal/auth/security_controls_test.go#L518) |
| `ASVS-V07-03` | V7.3 Session Timeout: セッション絶対有効期限の強制 | `server / auth` | `expires_at` を超過したセッションおよび期限切れ PAT が認証ミドルウェアで 401 拒否されること | L1 | ✅ Covered | [`TestSessionLifecycleRotationHashingExpiryIdleAndAnomaly`](../../internal/auth/security_controls_test.go#L518) |
| `ASVS-V07-04` | V7.4 Session Termination: ログアウト・全セッション失効・401 強制ログアウト | `server / auth`, `web / auth-ui` | ログアウト・全セッション一括失効でサーバー側セッションが削除され、401 応答時に Web UI が強制ログアウト画面へ遷移すること | L1 | ✅ Covered | [`E2E: forces logout with notice when a protected API returns 401 Unauthorized`](../../web/e2e/security.spec.ts#L94)<br>[`E2E: manages PAT issuance, audit log display, and revoking all sessions in Security tab`](../../web/e2e/security.spec.ts#L152) |
| `ASVS-V07-05` | V7.4 Session Termination: パスワード変更時の既存セッション失効 | `server / auth` | パスワード変更成功時に、現在セッション以外の既存セッションがすべて失効されること | L2 | ✅ Covered | [`TestPasswordChangeSessionRevocationOwnershipAndAntiEnumeration`](../../internal/api/security_controls_integration_test.go#L445) |
| `ASVS-V07-06` | V7.5 Defenses Against Session Abuse: アクティブセッション一覧・個別失効の本人限定 | `server / auth` | 対話セッション本人のみが自身のセッション一覧取得・個別失効を実行でき、PAT や他ユーザーからの操作は拒否されること | L2 | ✅ Covered | [`TestPasswordChangeSessionRevocationOwnershipAndAntiEnumeration`](../../internal/api/security_controls_integration_test.go#L445) |
| `ASVS-V07-07` | V7.3 Session Timeout: アイドルタイムアウトと絶対タイムアウトの分離強制 | `server / auth` | 最終操作 (`last_seen_at`) から規定アイドル時間超過でセッションが失効し、絶対 TTL と独立して放置端末からの PTY 操作を防げること | L3 | ✅ Covered | [`TestSessionLifecycleRotationHashingExpiryIdleAndAnomaly`](../../internal/auth/security_controls_test.go#L518) |
| `ASVS-V07-08` | V7.4 Session Termination: ユーザー無効化・セッション失効時のアクティブ PTY / WS 即時強制切断 | `server / auth`, `server / hub` | `disabled=true` 更新・ログアウト・全セッション失効時に、接続中の WebSocket (`/ws/events`, `/terminal/ws`, `/provider-login/ws`) が即座に強制切断されること | L3 | ✅ Covered | [`TestHubImmediateRevocationDisconnectsAgentAndBrowserWSAndEnforcesPTYLimit`](../../internal/hub/hub_test.go#L154) |
| `ASVS-V07-09` | V7.5 Defenses Against Session Abuse: 特権操作・Console 接続前の Step-up 再認証 | `server / auth`, `server / workspace-api` | PAT 発行・エージェント登録トークン発行・サーバー設定変更・初回 Console (PTY) 接続前に最近の再認証（Passkey / パスワード）を要求・検証できること | L3 | ✅ Covered | [`TestPTYAuthorizationStepUpMFAAuditLogsAndPermissionIsolation`](../../internal/api/security_controls_integration_test.go#L681)<br>[`TestStepUpReauthAndMFAPolicyEnforcement`](../../internal/auth/security_controls_test.go#L1141) |
| `ASVS-V07-10` | V7.5 Defenses Against Session Abuse: セッション異常（IP / User-Agent 急変）の検知・失効 | `server / auth` | 同一セッションでの異常な接続元 IP / User-Agent 変化を検知し、警告ログ出力または再認証・失効を行えること | L3 | ✅ Covered | [`TestSessionLifecycleRotationHashingExpiryIdleAndAnomaly`](../../internal/auth/security_controls_test.go#L518) |

### V08 - Authorization

| ID | ASVS v5.0 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | ASVS Level | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `ASVS-V08-01` | V8.2 General Authorization: デフォルト拒否（全保護 API の未認証 401 遮断） | `server / api-gateway` | 全保護 REST / WS / MCP エンドポイントが未認証・不正 Bearer トークンで 401 拒否されること | L1 | ✅ Covered | [`TestUnauthenticatedRequestsRejectedAcrossProtectedEndpoints`](../../internal/api/endpoint_protection_test.go#L18)<br>[`TestNotificationHandlersTenantIsolationAndReadLifecycle`](../../internal/api/notifications_handlers_test.go#L308)<br>[`TestUnauthenticatedRequestsBlockedOnProtectedRoutes`](../../internal/api/security_test.go#L233) |
| `ASVS-V08-02` | V8.2 General Authorization: 対話セッション専用エンドポイントでの PAT 拒否 | `server / api-gateway` | パスワード変更・PAT 発行/削除・Passkey 管理・セッション管理・監査ログ・Server 設定・Provider Login WS でフルスコープ admin PAT でも 403 拒否されること | L1 | ✅ Covered | [`TestAuthedRouteTableInteractiveAndPATScopeEnforcement`](../../internal/api/endpoint_protection_test.go#L506)<br>[`TestPATScopeAndInteractiveEnforcement`](../../internal/api/security_test.go#L130)<br>[`TestMCPAndPATScopeEnforcement`](../../internal/api/security_test.go#L392) |
| `ASVS-V08-03` | V8.2 General Authorization: PAT 最小権限スコープ・ワイルドカード拒否 | `server / api-gateway` | ワイルドカード `*`・未知スコープ PAT 発行が 400 拒否され、`requireScope`/`requireAllScopes`/`requireAnyScope` で不足スコープ PAT が 403 拒否されること | L1 | ✅ Covered | [`TestAuthedRouteTableInteractiveAndPATScopeEnforcement`](../../internal/api/endpoint_protection_test.go#L506)<br>[`TestPATScopeAndInteractiveEnforcement`](../../internal/api/security_test.go#L130)<br>[`TestMCPAndPATScopeEnforcement`](../../internal/api/security_test.go#L392) |
| `ASVS-V08-04` | V8.2 General Authorization: 管理者 RBAC（サーバー設定変更・OIDC テスト） | `server / settings-api` | `member` ロールによる Server 設定更新・リセット・OIDC テストが 403 拒否され、閲覧時も管理用 OIDC/CF Access 詳細がマスクされること | L1 | ✅ Covered | [`TestServerSettingsAdminRBACThroughRouter`](../../internal/api/endpoint_protection_test.go#L744)<br>[`TestSettingsHandlersRBACAndSecretRetention`](../../internal/api/settings_handlers_test.go#L18) |
| `ASVS-V08-05` | V8.3 Operation Level Authorization: REST API / Store 層の IDOR・クロス参照防止 | `server / workspace-api`, `server / kanban-api`, `server / store` | 他ユーザーの Agent/Project/Workspace/Session/Task/ReviewComment の参照・更新・クロス参照 ID 指定が拒否されること | L1 | ✅ Covered | [`TestListAgentCommandsTenantIsolationAndFallback`](../../internal/api/commands_handlers_test.go#L15)<br>[`TestSearchAgentFilesTenantIsolation`](../../internal/api/commands_handlers_test.go#L109)<br>[`TestKanbanColumnHookValidationAndTenantIsolation`](../../internal/api/kanban_hooks_test.go#L97)<br>[`TestKanbanWorkspaceProjectCELAggregationAndValidation`](../../internal/api/kanban_workspace_test.go#L318)<br>[`TestKanbanWorkspaceMultiProjectPerColumnCELAndAutoRemotes`](../../internal/api/kanban_workspace_test.go#L525)<br>[`TestListAgentModelsTenantIsolationAndFallback`](../../internal/api/models_handlers_test.go#L15)<br>[`TestGetAgentQuotaTenantIsolationAndStatus`](../../internal/api/quota_handlers_test.go#L15)<br>[`TestAgentGitReviewChangesAnnotatesBlockedFilesAndEnforcesTenantIsolation`](../../internal/api/review_handlers_test.go#L135)<br>[`TestUpdateProjectRejectsCrossTenantAgentID`](../../internal/api/tenant_isolation_test.go#L311)<br>[`TestMCPCreateTaskEnforcesProjectOwnershipAndValidation`](../../internal/api/tenant_isolation_test.go#L351)<br>[`TestKanbanHandlersRejectCrossTenantReferences`](../../internal/api/tenant_isolation_test.go#L422)<br>[`TestEnsureOwnedResourceHelpers`](../../internal/store/ownership_test.go#L52) |
| `ASVS-V08-06` | V8.3 Operation Level Authorization: MCP ツール単位のスコープ・所有権強制 | `server / mcp-api` | `mcp:access` 欠如で 403、`tasks:write` 欠如の `create_task`/`move_task` で JSON-RPC `-32001`、他ユーザー `project_id` 指定でエラー拒否されること | L1 | ✅ Covered | [`TestMCPScopeEnforcement`](../../internal/api/endpoint_protection_test.go#L449)<br>[`TestMCPAndPATScopeEnforcement`](../../internal/api/security_test.go#L392)<br>[`TestMCPCreateTaskEnforcesProjectOwnershipAndValidation`](../../internal/api/tenant_isolation_test.go#L351) |
| `ASVS-V08-07` | V8.4 Other Authorization: マルチテナント・リアルタイムストリーム分離 | `server / hub` | EventBroker および同一 ID の PTY TerminalBroker で他ユーザーのイベント・端末出力が一切配信されないこと | L2 | ✅ Covered | [`TestStrictUserIsolationBrokers`](../../internal/hub/hub_test.go#L20) |
| `ASVS-V08-08` | V8.4 Other Authorization: PostgreSQL Row-Level Security (RLS) 強制 | `db / postgres-rls` | 全テナントデータテーブルに `ENABLE ROW LEVEL SECURITY` および `FORCE ROW LEVEL SECURITY` が設定されていること | L2 | ✅ Covered | [`TestMigrationsEnforceRLSOnAllTenantTables`](../../internal/store/security_schema_test.go#L15) |
| `ASVS-V08-09` | V8.4 Other Authorization: 管理面とエージェント面リスナーの分離 | `server / api-gateway` | `AgentHandler` (`:8443`) およびエージェントリレーホスト経由で Web UI・ユーザー API がすべて 403 遮断されること | L2 | ✅ Covered | [`TestAgentReleaseEndpointsSecurityAndSigning`](../../internal/api/agent_update_test.go#L21)<br>[`TestAgentRelayGuardBlocksPathTraversalAndAllUserRoutes`](../../internal/api/endpoint_protection_test.go#L231)<br>[`TestAgentHandlerBlocksUserEndpoints`](../../internal/api/security_test.go#L42)<br>[`TestAgentRelayGuardHostHardening`](../../internal/api/security_test.go#L86) |
| `ASVS-V08-10` | V8.3 Operation Level Authorization: Console (PTY) 接続の所有者・workdir 境界・権限強制 | `server / workspace-api`, `agent / pty-terminal` | PTY 端末接続 (`/terminal/ws`) が認可済み所有者・必要権限（設定により対話セッション限定）なしに確立できず、workdir が `allowed_roots` 内に限定されること | L3 | ✅ Covered | [`TestResolveSessionWorkDirForShell`](../../internal/agent/terminal_test.go#L17)<br>[`TestPTYAuthorizationStepUpMFAAuditLogsAndPermissionIsolation`](../../internal/api/security_controls_integration_test.go#L681) |
| `ASVS-V08-11` | V8.4 Other Authorization: 重要操作の 2 名承認（Four-Eyes / Dual Control） | `Out-of-Scope` | 金融・基幹向け Four-Eyes 承認を必須としないセルフホスト開発基盤であること | L3 | ➖ N/A | N/A: 個人・小規模チーム向けセルフホスト開発基盤のため Four-Eyes 承認は過剰運用 |

### V09 - Self-contained Tokens

| ID | ASVS v5.0 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | ASVS Level | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `ASVS-V09-01` | V9.1 Token Source & Integrity: OIDC ID Token の JWKS 署名検証 | `server / auth` | OIDC ID Token がプロバイダ JWKS 公開鍵で署名検証され、`alg: none` や改ざん署名・別鍵署名が拒否されること | L1 | ✅ Covered | [`TestOIDCProviderDiscoveryAndIDTokenVerification`](../../internal/auth/oidc_test.go#L21) |
| `ASVS-V09-02` | V9.1 Token Source & Integrity: Cloudflare Access JWT の JWKS 署名検証 | `server / auth` | `Cf-Access-Jwt-Assertion` が Cloudflare JWKS で署名検証され、偽造・不正アルゴリズム・期限切れ JWT が拒否されること | L2 | ✅ Covered | [`TestCFAccessJWTVerificationClaimsAndSSRFProtection`](../../internal/auth/security_controls_test.go#L669) |
| `ASVS-V09-03` | V9.2 Token Content: JWT クレーム (`iss`/`aud`/`exp`/`sub`/`nonce`) 厳格検証 | `server / auth` | OIDC ID Token および CF Access JWT で `iss`・`aud`・`exp`・`nonce`・必須 `sub` の不一致や欠落が拒否されること | L1 | ✅ Covered | [`TestCFAccessJWTVerificationClaimsAndSSRFProtection`](../../internal/auth/security_controls_test.go#L669)<br>[`TestOIDCLoginStateNonceClaimsGroupsAutoCreateAndDisabledUser`](../../internal/auth/security_controls_test.go#L797) |

### V10 - OAuth and OIDC

| ID | ASVS v5.0 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | ASVS Level | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `ASVS-V10-01` | V10.2 OAuth Client: PKCE (S256) の必須化 | `server / auth` | OIDC 認可リクエストに `code_challenge_method=S256` が付与され、トークン交換時に `code_verifier` が送信されること | L1 | ✅ Covered | [`TestOIDCProviderDiscoveryAndIDTokenVerification`](../../internal/auth/oidc_test.go#L21) |
| `ASVS-V10-02` | V10.2 OAuth Client: `state` パラメータの CSRF バインディング・単回消費 | `server / auth` | OIDC コールバックで `state` がログイン開始時の Cookie/フローと一致しない場合や再利用時に認証失敗すること | L1 | ✅ Covered | [`TestOIDCLoginStateNonceClaimsGroupsAutoCreateAndDisabledUser`](../../internal/auth/security_controls_test.go#L797) |
| `ASVS-V10-03` | V10.4 OAuth Authorization Server: OAuth 認可サーバー要件 | `Out-of-Scope` | OAuth 認可サーバー機能を持たず OIDC Relying Party (クライアント) としてのみ動作すること | L2 | ➖ N/A | N/A: OAuth 認可サーバー非提供（OIDC クライアントのみ） |
| `ASVS-V10-04` | V10.5 OIDC Client: OIDC Discovery・Nonce 検証・ランタイム再読込 | `server / auth` | OIDC Discovery・`nonce` 一致検証およびランタイム設定の動的ホットリロード/リセットが安全に機能すること | L2 | ✅ Covered | [`TestOIDCProviderDiscoveryAndIDTokenVerification`](../../internal/auth/oidc_test.go#L21) |
| `ASVS-V10-05` | V10.5 OIDC Client: OIDC グループベース RBAC (`AllowedGroups`/`AdminGroups`)・`AutoCreate` 制御 | `server / auth` | `AllowedGroups` 外ユーザーのログイン拒否、`AdminGroups` による admin 付与、`AutoCreate=false` 時の新規自動作成拒否が機能すること | L2 | ✅ Covered | [`TestOIDCLoginStateNonceClaimsGroupsAutoCreateAndDisabledUser`](../../internal/auth/security_controls_test.go#L797) |

### V11 - Cryptography

| ID | ASVS v5.0 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | ASVS Level | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `ASVS-V11-01` | V11.2 Secure Crypto Implementation: 定数時間比較とタイミング攻撃防御 | `server / crypto-pki` | `EqualDigest` およびトークン/パスワード検証で `subtle.ConstantTimeCompare` が使用されること | L2 | ✅ Covered | [`TestEqualDigestConstantTimeAndBehavior`](../../internal/crypto/cipher_test.go#L14)<br>[`TestVAPIDKeyPairGenerationEncryptionAndJWTVerification`](../../internal/webpush/webpush_test.go#L111) |
| `ASVS-V11-02` | V11.3 Encryption Algorithms: AES-256-GCM 認証付き暗号と改ざん・鍵不一致検知 | `server / crypto-pki` | `Encrypt`/`Decrypt` が AES-256-GCM で復号整合性を検証し、暗号文改ざん・不正鍵・短小データを拒否すること | L2 | ✅ Covered | [`TestEncryptDecryptRoundtripAndTamper`](../../internal/crypto/pki_test.go#L14) |
| `ASVS-V11-03` | V11.3 Encryption Algorithms: 暗号化ごとの Nonce 一意性 | `server / crypto-pki` | 同一平文を複数回 `Encrypt` した際に毎回ランダム 12 バイト Nonce が生成され異なる暗号文になること | L2 | ✅ Covered | [`TestEncryptGeneratesUniqueRandom12ByteNoncePerCall`](../../internal/crypto/cipher_test.go#L61) |
| `ASVS-V11-04` | V11.4 Hashing: パスワード専用 KDF (Argon2id) と安全ハッシュ (SHA-256) | `server / auth`, `server / crypto-pki` | パスワードに Argon2id、トークン・証明書指紋・バイナリ検証に SHA-256 を使用し MD5/SHA-1 を使用しないこと | L1 | ✅ Covered | [`TestArgon2idPasswordHashing`](../../internal/auth/auth_test.go#L15) |
| `ASVS-V11-05` | V11.5 Random Values: 暗号学的乱数 (`crypto/rand`) によるトークン生成 | `server / crypto-pki` | `RandomToken`・セッション・PoP チャレンジ・ソルト生成が `crypto/rand` を使用し十分なエントロピーと一意性を持つこと | L2 | ✅ Covered | [`TestRandomTokenCSPRNGEntropyAndUniqueness`](../../internal/crypto/cipher_test.go#L100) |
| `ASVS-V11-06` | V11.6 Public Key Cryptography: Post-Quantum ML-DSA-87 / ML-DSA-65 署名・検証 | `server / crypto-pki` | ML-DSA-87 Root CA による ML-DSA-65 CSR 署名・PoP チャレンジ署名・リリースバイナリ署名検証が成立し改ざんを拒否すること | L2 | ✅ Covered | [`TestPKI_MTLSHandshakeAndRevocation`](../../internal/crypto/pki_test.go#L44) |
| `ASVS-V11-07` | V11.2 / V11.6 Cryptography: FIPS 140-3 認証済み HSM / 物理 Secure Enclave 必須化 | `Out-of-Scope` | セルフホスト K8s/ローカル開発環境で物理 HSM を必須要件としないこと | L3 | ➖ N/A | N/A: セルフホスト K8s/ローカル開発環境前提のため物理 HSM 必須化は過剰 |
| `ASVS-V11-08` | V11.7 In-Use Data Cryptography: 使用中メモリの暗号化および厳密ゼロ化保証 | `Out-of-Scope` | Go GC ランタイム上のメモリゼロ化保証を対象外とし、環境変数サニタイズとプロセス隔離で保護すること | L3 | ➖ N/A | N/A: Go GC ランタイム制約上、厳密なメモリゼロ化保証は非現実的 |

### V12 - Secure Communication

| ID | ASVS v5.0 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | ASVS Level | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `ASVS-V12-01` | V12.1 General TLS Security: TLS 1.3 強制・ダウングレード拒否 | `server / crypto-pki` | mTLS サーバー設定が `MinVersion: tls.VersionTLS13` を強制し TLS 1.2 以下を拒否すること | L1 | ✅ Covered | [`TestPKI_MTLSHandshakeAndRevocation`](../../internal/crypto/pki_test.go#L44) |
| `ASVS-V12-02` | V12.2 HTTPS External Services: OIDC / GitHub 外部通信の HTTPS 強制と証明書検証 | `server / auth`, `server / kanban-api` | OIDC Issuer で平文 `http://` が拒否され、本番通信で `InsecureSkipVerify: true` を使用しないこと | L1 | ✅ Covered | [`TestOIDCSSRFValidation`](../../internal/auth/auth_test.go#L131) |
| `ASVS-V12-03` | V12.3 Service-to-Service Communication: エージェント ↔ サーバー mTLS 相互認証と即時失効 | `server / crypto-pki`, `agent / enrollment-pki` | 登録済みエージェントの TLS 1.3 mTLS 接続が成立し、失効証明書・無証明書・不正 CA がハンドシェイクで即時拒否されること | L2 | ✅ Covered | [`TestPKI_MTLSHandshakeAndRevocation`](../../internal/crypto/pki_test.go#L44) |
| `ASVS-V12-04` | V12.3 Service-to-Service Communication: 初回登録時の Root CA SHA-256 ピンニング | `agent / enrollment-pki` | `Enroll` 時にサーバー提示の Root CA フィンガープリントが `--ca-sha256` と不一致なら MITM とみなし即中断すること | L2 | ✅ Covered | [`TestEnrollAbortsBeforeSendingCSROnCAPinMismatch`](../../internal/agent/enroll_test.go#L293) |
| `ASVS-V12-05` | V12.3 Service-to-Service Communication: 証明書ローテーションと失効時のアクティブ WS 切断 | `server / agent-fleet`, `server / hub` | 証明書失効操作時に DB 更新と同時にアクティブなエージェント WebSocket 接続が即時切断されること | L2 | ✅ Covered | [`TestHubImmediateRevocationDisconnectsAgentAndBrowserWSAndEnforcesPTYLimit`](../../internal/hub/hub_test.go#L154) |
| `ASVS-V12-06` | V12.3 Service-to-Service Communication: エージェント失効・削除時の稼働中 PTY / セッション即時強制終了 | `server / hub`, `agent / pty-terminal` | エージェント証明書失効・削除時に、エージェント側で稼働中の PTY シェルプロセスおよびアクティブストリームが即座に終了・回収されること | L3 | ✅ Covered | [`TestAgentDisconnectImmediatelyTerminatesRunningPTYs`](../../internal/agent/terminal_test.go#L156)<br>[`TestHubImmediateRevocationDisconnectsAgentAndBrowserWSAndEnforcesPTYLimit`](../../internal/hub/hub_test.go#L154) |

### V13 - Configuration

| ID | ASVS v5.0 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | ASVS Level | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `ASVS-V13-01` | V13.2 Backend Communication Config: OIDC SSRF 防御（URL スキーム・内部 IP・メタデータ遮断） | `server / auth` | `ValidateOIDCIssuerURL` が HTTP・ループバック・`169.254.169.254`・リンクローカル/プライベート IPv6・資格情報付き URL を拒否すること | L1 | ✅ Covered | [`TestOIDCSSRFValidation`](../../internal/auth/auth_test.go#L131) |
| `ASVS-V13-02` | V13.2 Backend Communication Config: OIDC / GitHub HTTP クライアントの DNS リバインディング・リダイレクト SSRF 防御 | `server / auth`, `server / kanban-api` | 接続時 IP チェック (`DialContext`) およびリダイレクト先検証・タイムアウト設定により内部ネットワークへの SSRF を遮断すること | L2 | ✅ Covered | [`TestCFAccessJWTVerificationClaimsAndSSRFProtection`](../../internal/auth/security_controls_test.go#L669)<br>[`TestFetchGitHubIssuesSafeHTTPClientBlocksInternalSSRF`](../../internal/kanban/github_test.go#L62) |
| `ASVS-V13-03` | V13.3 Secret Management: 子プロセス環境変数からの機密シークレット除去 | `agent / sandbox-fs` | `SanitizedEnv` が `VP_MASTER_KEY`・`VP_TOKEN`・`VP_OIDC_CLIENT_SECRET`・`VP_BOOTSTRAP_PASSWORD`・`DATABASE_URI`・`TUNNEL_TOKEN` を除去すること | L2 | ✅ Covered | [`TestSandboxPathContainment`](../../internal/agent/sandbox_test.go#L14)<br>[`TestAgentSecurityHardening`](../../internal/agent/sandbox_test.go#L224) |
| `ASVS-V13-04` | V13.3 Secret Management: 設定更新時のシークレット非露出保持 | `server / settings-api` | Server 設定 GET/PUT 応答に OIDC `client_secret` 生値を含めず、未送信更新時にも既存シークレットが暗号化保持されること | L2 | ✅ Covered | [`TestSettingsHandlersRBACAndSecretRetention`](../../internal/api/settings_handlers_test.go#L18) |
| `ASVS-V13-05` | V13.3 Secret Management: Root CA 秘密鍵・ランタイム設定の DB 暗号化保存 | `server / store`, `server / crypto-pki` | `pki_ca.encrypted_key` および `system_settings` のランタイム設定が AES-256-GCM 暗号化バイナリとして永続化されること | L2 | ✅ Covered | [`TestRuntimeSettingsPersistedAsAESGCMBinaryBlob`](../../internal/auth/security_controls_test.go#L1209)<br>[`TestSchemaEnforcesEncryptedSecretsAndHashedTokensAtRest`](../../internal/store/security_schema_test.go#L178) |
| `ASVS-V13-06` | V13.4 Unintended Info Leakage: セキュアデフォルト（登録無効・ドメイン非埋め込み・デバッグ非公開） | `server / config`, `server / auth`, `web / auth-ui` | セルフ登録デフォルト無効 (403/UI 非表示)、個人ドメイン非ハードコード、`pprof`/デバッグエンドポイント非公開であること | L1 | ✅ Covered | [`TestPublicAuthEndpointGuardsAndCSRF`](../../internal/api/endpoint_protection_test.go#L313)<br>[`TestRegistrationDisabledAndLoginRateLimit`](../../internal/api/security_test.go#L306)<br>[`TestDefaultServerConfigHasNoPersonalDomain`](../../internal/config/config_test.go#L8)<br>[`E2E: hides self-registration when disabled and safely handles auth_error query parameter`](../../web/e2e/security.spec.ts#L67) |
| `ASVS-V13-07` | V13.4 Unintended Info Leakage: コンテナ・K8s 最小権限と DB TLS 設定 | `infra / deploy-ci`, `db / postgres-rls` | 非 root 実行・特権昇格禁止・PostgreSQL TLS `verify-full` がデプロイ設定で強制されていること | L2 | ✅ Covered | [`TestDockerfileAndKubernetesEnforceHardening`](../../internal/config/deploy_security_test.go#L21) |
| `ASVS-V13-08` | V13.3 Secret Management: 外部エンタープライズ Vault / Cloud KMS の必須統合 | `Out-of-Scope` | 外部 Vault を必須とせず、K8s Secret + AES-256-GCM 暗号化保存で完結できるセルフホスト構成を維持すること | L3 | ➖ N/A | N/A: セルフホストのシンプルさを優先（K8s Secret + AES-256-GCM 暗号化保存を採用） |

### V14 - Data Protection

| ID | ASVS v5.0 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | ASVS Level | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `ASVS-V14-01` | V14.2 General Data Protection: PAT シークレットのワンタイム表示と非再取得 | `server / auth`, `web / auth-ui` | PAT 発行時のみ生シークレットを表示し、一覧取得 API や画面再読込ではプレフィックスのみ返却すること | L1 | ✅ Covered | [`E2E: manages PAT issuance, audit log display, and revoking all sessions in Security tab`](../../web/e2e/security.spec.ts#L152) |
| `ASVS-V14-02` | V14.2 General Data Protection: 機密レスポンスのキャッシュ禁止 (`Cache-Control: no-store`) | `server / api-gateway` | 認証情報・PAT・設定・監査ログ API レスポンスに `Cache-Control: no-store` が付与されプロキシ/ブラウザキャッシュされないこと | L2 | ✅ Covered | [`TestSensitiveAPIsSetCacheControlNoStore`](../../internal/api/gateway_security_test.go#L156) |
| `ASVS-V14-03` | V14.3 Client-side Data Protection: ブラウザストレージへの認証トークン非保存 | `web / auth-ui` | セッショントークン・パスワード・PAT 生値が `localStorage` / `sessionStorage` に保存されないこと | L1 | ✅ Covered | [`E2E: never stores credentials or PAT secrets in browser storage and loads only self-hosted assets`](../../web/e2e/security.spec.ts#L423) |

### V15 - Secure Coding and Architecture

| ID | ASVS v5.0 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | ASVS Level | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `ASVS-V15-01` | V15.2 Architecture & Dependencies: Go / npm 依存パッケージの既知脆弱性スキャン | `infra / deploy-ci` | `govulncheck` および `npm audit` により依存ライブラリの既知 CVE を継続検知できること | L1 | ✅ Covered | [`TestCIWorkflowEnforcesVulnerabilityScanningSBOMAndChecksums`](../../internal/config/deploy_security_test.go#L127) |
| `ASVS-V15-02` | V15.2 Architecture & Dependencies: エージェント自動更新バイナリの ML-DSA-87 署名・SHA-256・スモークテスト検証 | `agent / self-update`, `server / agent-fleet` | 改ざんバイナリ・不正 CA 署名・起動失敗バイナリが置換前に拒否され、正常バイナリのみアトミック置換されること | L2 | ✅ Covered | [`TestApplyUpdate_MTLS_VerifyAndAtomicReplace`](../../internal/agent/update_test.go#L55)<br>[`TestApplyUpdate_RejectsTamperedDownloadAndBrokenBinary`](../../internal/agent/update_test.go#L164)<br>[`TestAgentReleaseEndpointsSecurityAndSigning`](../../internal/api/agent_update_test.go#L21) |
| `ASVS-V15-03` | V15.2 Architecture & Dependencies: セキュリティテスト観点と実装の CI 整合性ゲート | `infra / deploy-ci` | `TestRepositoryOWASPCoverageInSync` が未登録タグ・重複 ID・スキップ放置・ドキュメント未同期を自動検知してビルドを止めること | L2 | ✅ Covered | [`TestRepositoryOWASPCoverageInSync`](../../internal/owaspcov/verify_repo_test.go#L10) |
| `ASVS-V15-04` | V15.3 Defensive Coding: 非シェル起動 (`exec.Command` 引数配列渡し) とプロバイダ許可リスト | `agent / provider-runner`, `agent / pty-terminal` | プロバイダログイン・AI CLI 起動が固定プロバイダ許可リストと引数配列渡しで行われ、未許可コマンドを実行できないこと | L2 | ✅ Covered | [`TestBuildProviderLoginCommand`](../../internal/agent/provider_auth_test.go#L9)<br>[`TestBuildProviderCommandAllowlistRejectsArbitraryProvider`](../../internal/agent/provider_auth_test.go#L108) |
| `ASVS-V15-05` | V15.4 Safe Concurrency: ワンタイムトークン消費・Passkey カウンタ更新の競合状態 (TOCTOU) 耐性 | `server / hub`, `server / store` | PoP チャレンジ/チケット・登録トークン (`vpe_`) の並行同時消費で 1 件のみ成功し、Passkey カウンタ CAS 更新競合が安全に排他されること | L2 | ✅ Covered | [`TestEnrollmentTokenExpiryMalformedAndConcurrentConsumption`](../../internal/api/security_controls_integration_test.go#L575)<br>[`TestWebAuthnChallengeSingleUseOriginCloneWarningAndCASConcurrency`](../../internal/auth/security_controls_test.go#L987)<br>[`TestPoPChallengeAndTicketConcurrentConsumptionSingleWinner`](../../internal/hub/hub_test.go#L102) |
| `ASVS-V15-06` | V15.3 Defensive Coding: PTY コンソールの同時接続上限・アイドル切断・切断時プロセス回収 | `agent / pty-terminal`, `server / workspace-api` | ユーザー/エージェントあたりの PTY 同時接続数上限、無操作アイドル切断、WS 切断時の PTY 子プロセスグループ確実終了（残留シェル防止）が機能すること | L3 | ✅ Covered | [`TestTerminalManagerConcurrencyLimitIdleTimeoutAndProcessGroupCleanup`](../../internal/agent/terminal_test.go#L55)<br>[`TestHubImmediateRevocationDisconnectsAgentAndBrowserWSAndEnforcesPTYLimit`](../../internal/hub/hub_test.go#L154) |
| `ASVS-V15-07` | V15.2 Architecture & Dependencies: SBOM 生成およびリリースバイナリの再現可能ビルド検証 | `infra / deploy-ci` | CI パイプラインで Go/npm の SBOM 生成・脆弱性チェックおよび配布バイナリのチェックサム記録が自動実行されること | L3 | ✅ Covered | [`TestCIWorkflowEnforcesVulnerabilityScanningSBOMAndChecksums`](../../internal/config/deploy_security_test.go#L127) |

### V16 - Security Logging and Error Handling

| ID | ASVS v5.0 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | ASVS Level | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `ASVS-V16-01` | V16.2 General Logging: 監査ログの機密情報非記録（パスワード・トークン・秘密鍵マスク） | `server / auth`, `server / settings-api` | 構造化ログ (`slog`) および `audit_logs` にパスワード・セッショントークン・PAT 生値・OIDC ClientSecret・秘密鍵が含まれないこと | L1 | ✅ Covered | [`TestSecurityAuditLogsSecretRedactionAndAlertingWarnings`](../../internal/api/security_controls_integration_test.go#L823) |
| `ASVS-V16-02` | V16.3 Security Events: 重要セキュリティイベントの監査ログ記録保証 | `server / auth`, `server / agent-fleet`, `server / settings-api` | ログイン成功/失敗・PAT 発行/失効・パスワード変更・設定変更・エージェント失効がアクター・IP・対象 ID 付きで監査ログに記録されること | L2 | ✅ Covered | [`TestSecurityAuditLogsSecretRedactionAndAlertingWarnings`](../../internal/api/security_controls_integration_test.go#L823) |
| `ASVS-V16-03` | V16.3 Security Events: 認可拒否・レート超過・CSRF/mTLS 失敗の検知ログ出力 | `server / api-gateway`, `server / auth` | 429 レート超過・CSRF 拒否・Host 違反・mTLS/PoP 検証失敗が警告ログとして出力されること | L2 | ✅ Covered | [`TestSecurityAuditLogsSecretRedactionAndAlertingWarnings`](../../internal/api/security_controls_integration_test.go#L823) |
| `ASVS-V16-04` | V16.4 Log Protection: 監査ログ閲覧の認証・対話セッション限定と改ざん不可 | `server / settings-api`, `web / auth-ui` | `/api/v1/audit-logs` が対話セッション本人のみ閲覧可能（PAT 拒否）で、監査ログ改変/削除 API が存在しないこと | L2 | ✅ Covered | [`TestAuthedRouteTableInteractiveAndPATScopeEnforcement`](../../internal/api/endpoint_protection_test.go#L506)<br>[`E2E: manages PAT issuance, audit log display, and revoking all sessions in Security tab`](../../web/e2e/security.spec.ts#L152) |
| `ASVS-V16-05` | V16.5 Error Handling: 汎用エラー応答・内部実装（SQL/スタックトレース）非露出 | `server / api-gateway` | 異常系・DB エラー・未知 API パス時にスタックトレースや内部 DB エラー詳細を返さず安全な JSON エラーのみ返却すること | L1 | ✅ Covered | [`TestSPAHandlerBlocksTraversalAndUnknownAPIPathsReturn404JSON`](../../internal/api/endpoint_protection_test.go#L419) |
| `ASVS-V16-06` | V16.3 Security Events: Console (PTY) 接続・終了・実行先エージェント/workdir の完全監査ログ記録 | `server / workspace-api`, `server / settings-api` | PTY 端末の開始・終了・対象エージェント ID・workdir・接続元 IP・アクターが `audit_logs` および構造化ログに漏れなく記録されること | L3 | ✅ Covered | [`TestPTYAuthorizationStepUpMFAAuditLogsAndPermissionIsolation`](../../internal/api/security_controls_integration_test.go#L681) |

### V17 - WebRTC

| ID | ASVS v5.0 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | ASVS Level | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `ASVS-V17-01` | V17.1 TURN Server / V17.2 Media: WebRTC リアルタイム通信セキュリティ | `Out-of-Scope` | WebRTC / TURN / STUN / メディアストリームを使用せず、WebSocket over TLS 1.3 / mTLS のみ使用する構成であること | L2 | ➖ N/A | N/A: WebRTC 未使用（WebSocket over TLS/mTLS 採用） |
