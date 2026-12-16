# OWASP Top 10:2025 Security Test Coverage

本ドキュメントは **OWASP Top 10:2025** の全 10 カテゴリ（`A01:2025`〜`A10:2025`）について、**OWASP 元観点 (CWE) → Vibe Planet スコープ (`service / module`) → 原子的なテスト項目 → 対応ユニット/E2E テスト** の 4 層を網羅管理します。

> インデックス・スコープ定義: [README.md](./README.md) / OWASP ASVS v5.0.0 (V01〜V17): [owasp-asvs.md](./owasp-asvs.md)

---

<!-- OWASP-COVERAGE-SUMMARY:START -->
### カバレッジサマリー (Auto-Generated)

- **対象内カバレッジ**: `41 / 67` (**61.2%**) `██████░░░░`（総観点 `68` 件）
- **内訳**: ✅ Covered `41` / ⬜ Uncovered `26` / ⚠️ Skipped `0` / ➖ N/A `1`
- **優先度 / Level 別**: Critical `19/23` | High `15/31` | Medium `7/12` | Low `0/1`
- **自動紐付けテスト参照数**: `97` 件（Go Unit: `90`, Playwright E2E: `7`）

| カテゴリ / 章 | 総観点 | 対象数 | カバー済み | 未カバー | N/A | カバレッジ |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| A01 - Broken Access Control | 17 | 17 | 13 | 4 | 0 | **76.5%** |
| A02 - Security Misconfiguration | 6 | 6 | 4 | 2 | 0 | **66.7%** |
| A03 - Software Supply Chain Failures | 4 | 4 | 2 | 2 | 0 | **50.0%** |
| A04 - Cryptographic Failures | 6 | 6 | 3 | 3 | 0 | **50.0%** |
| A05 - Injection | 7 | 6 | 4 | 2 | 1 | **66.7%** |
| A06 - Insecure Design | 7 | 7 | 4 | 3 | 0 | **57.1%** |
| A07 - Authentication Failures | 9 | 9 | 3 | 6 | 0 | **33.3%** |
| A08 - Software or Data Integrity Failures | 4 | 4 | 3 | 1 | 0 | **75.0%** |
| A09 - Security Logging & Alerting Failures | 4 | 4 | 1 | 3 | 0 | **25.0%** |
| A10 - Mishandling of Exceptional Conditions | 4 | 4 | 4 | 0 | 0 | **100.0%** |
<!-- OWASP-COVERAGE-SUMMARY:END -->

---

## 観点・テスト項目マトリクス (OWASP Top 10:2025)

### A01:2025 - Broken Access Control

| ID | OWASP 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | 優先度 | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `OWASP-A01-01` | A01 / CWE-862: 認証・アクセス制御の欠如（デフォルト拒否） | `server / api-gateway` | 未認証リクエストおよび不正 Bearer トークンが全保護 REST / WS / MCP API で 401 拒否されること | Critical | ✅ Covered | [`TestUnauthenticatedRequestsRejectedAcrossProtectedEndpoints`](../../internal/api/endpoint_protection_test.go#L18)<br>[`TestUnauthenticatedRequestsBlockedOnProtectedRoutes`](../../internal/api/security_test.go#L233) |
| `OWASP-A01-02` | A01 / CWE-639: IDOR・クロス参照による水平権限昇格 | `server / workspace-api`, `server / kanban-api`, `server / store` | 他ユーザーの Agent/Project/Workspace/Session/Task/ReviewComment の参照・更新およびクロス参照 ID 指定が拒否されること | Critical | ✅ Covered | [`TestListAgentModelsTenantIsolationAndFallback`](../../internal/api/models_handlers_test.go#L15)<br>[`TestAgentGitReviewChangesAnnotatesBlockedFilesAndEnforcesTenantIsolation`](../../internal/api/review_handlers_test.go#L128)<br>[`TestUpdateProjectRejectsCrossTenantAgentID`](../../internal/api/tenant_isolation_test.go#L271)<br>[`TestMCPCreateTaskEnforcesProjectOwnershipAndValidation`](../../internal/api/tenant_isolation_test.go#L311)<br>[`TestKanbanHandlersRejectCrossTenantReferences`](../../internal/api/tenant_isolation_test.go#L382)<br>[`TestEnsureOwnedResourceHelpers`](../../internal/store/ownership_test.go#L52) |
| `OWASP-A01-03` | A01 / CWE-284: リアルタイムストリームのテナント境界逸脱 | `server / hub` | EventBroker および同一 ID の PTY TerminalBroker で他ユーザーのイベント・端末出力が一切漏洩しないこと | Critical | ✅ Covered | [`TestStrictUserIsolationBrokers`](../../internal/hub/hub_test.go#L11) |
| `OWASP-A01-04` | A01 / CWE-285 / CWE-863: 管理者 RBAC（垂直権限昇格防止） | `server / settings-api` | `member` による Server 設定変更・リセット・OIDC テストが 403 拒否され、閲覧時も OIDC/CF Access 秘匿項目がマスクされること | High | ✅ Covered | [`TestServerSettingsAdminRBACThroughRouter`](../../internal/api/endpoint_protection_test.go#L709)<br>[`TestSettingsHandlersRBACAndSecretRetention`](../../internal/api/settings_handlers_test.go#L18) |
| `OWASP-A01-05` | A01 / CWE-269: 対話セッション専用エンドポイントでの PAT 遮断 | `server / api-gateway` | パスワード変更・PAT 発行/削除・Passkey・セッション管理・監査ログ・Server 設定・Provider Login WS で admin PAT でも 403 拒否されること | Critical | ✅ Covered | [`TestAuthedRouteTableInteractiveAndPATScopeEnforcement`](../../internal/api/endpoint_protection_test.go#L486)<br>[`TestPATScopeAndInteractiveEnforcement`](../../internal/api/security_test.go#L130)<br>[`TestMCPAndPATScopeEnforcement`](../../internal/api/security_test.go#L392) |
| `OWASP-A01-06` | A01 / CWE-269: PAT スコープ最小権限・ワイルドカード拒否 | `server / api-gateway` | ワイルドカード `*`・未知スコープ PAT 発行が 400 拒否され、必要スコープ不足 PAT が `requireScope`/`requireAllScopes`/`requireAnyScope` で 403 拒否されること | Critical | ✅ Covered | [`TestAuthedRouteTableInteractiveAndPATScopeEnforcement`](../../internal/api/endpoint_protection_test.go#L486)<br>[`TestPATScopeAndInteractiveEnforcement`](../../internal/api/security_test.go#L130)<br>[`TestMCPAndPATScopeEnforcement`](../../internal/api/security_test.go#L392) |
| `OWASP-A01-07` | A01 / CWE-285: MCP ツール別スコープ・テナント所有権強制 | `server / mcp-api` | `mcp:access` 欠如で 403、`tasks:write` 欠如の `create_task`/`move_task` で JSON-RPC `-32001`、他ユーザー `project_id` 指定が拒否されること | Critical | ✅ Covered | [`TestMCPScopeEnforcement`](../../internal/api/endpoint_protection_test.go#L429)<br>[`TestMCPAndPATScopeEnforcement`](../../internal/api/security_test.go#L392)<br>[`TestMCPCreateTaskEnforcesProjectOwnershipAndValidation`](../../internal/api/tenant_isolation_test.go#L311) |
| `OWASP-A01-08` | A01 / CWE-284: 管理面とエージェント面（mTLS/Relay Host）の境界分離 | `server / api-gateway` | `AgentHandler` (`:8443`) およびリレーホスト・未知 Host ヘッダ経由で Web UI・ユーザー API がすべて 403 遮断されること | High | ✅ Covered | [`TestAgentReleaseEndpointsSecurityAndSigning`](../../internal/api/agent_update_test.go#L21)<br>[`TestAgentRelayGuardBlocksPathTraversalAndAllUserRoutes`](../../internal/api/endpoint_protection_test.go#L214)<br>[`TestAgentHandlerBlocksUserEndpoints`](../../internal/api/security_test.go#L42)<br>[`TestAgentRelayGuardHostHardening`](../../internal/api/security_test.go#L86) |
| `OWASP-A01-09` | A01 / CWE-22: SPA / リレーパスのトラバーサル防止 | `server / api-gateway` | `spaHandler` の `/../` 遡上およびリレーホストの `/api/v1/agent/../` 遡上が 403 遮断され webroot 外ファイルが漏洩しないこと | Critical | ✅ Covered | [`TestAgentRelayGuardBlocksPathTraversalAndAllUserRoutes`](../../internal/api/endpoint_protection_test.go#L214)<br>[`TestSPAHandlerBlocksTraversalAndUnknownAPIPathsReturn404JSON`](../../internal/api/endpoint_protection_test.go#L399)<br>[`TestSPAHandlerPreventsPathTraversal`](../../internal/api/security_test.go#L355) |
| `OWASP-A01-10` | A01 / CWE-22 / CWE-59: エージェントサンドボックスのパストラバーサル・シンボリックリンク脱出防止 | `agent / sandbox-fs` | `ResolveSafePath`・`ValidateAllowedRoot`・`BrowseDir` が `../`・シンボリックリンク脱出・`allowed_roots` 外アクセスを拒否すること | Critical | ✅ Covered | [`TestSandboxPathContainment`](../../internal/agent/sandbox_test.go#L14)<br>[`TestBrowseDir`](../../internal/agent/sandbox_test.go#L126) |
| `OWASP-A01-11` | A01 / CWE-22: エージェント秘密鍵領域 (`stateDir`) の自己隔離 | `agent / sandbox-fs` | `allowed_roots` に `$HOME` が含まれていても `stateDir`（`client.key`, `agent.json`）の読み書き・閲覧が拒否されること | Critical | ✅ Covered | [`TestAgentSecurityHardening`](../../internal/agent/sandbox_test.go#L224) |
| `OWASP-A01-12` | A01 / CWE-352: CSRF（同一オリジン検証） | `server / auth` | 状態変更 API・ログアウトでクロスオリジン・サブドメイン偽装・`Sec-Fetch-Site: cross-site/same-site`・不正 Referer が 403 拒否されること | High | ✅ Covered | [`TestPublicAuthEndpointGuardsAndCSRF`](../../internal/api/endpoint_protection_test.go#L293)<br>[`TestLogoutCSRFProtection`](../../internal/api/security_test.go#L278)<br>[`TestSecurityHeadersAndCSRF`](../../internal/auth/auth_test.go#L48)<br>[`TestCSRFValidSameOriginEdgeCases`](../../internal/auth/auth_test.go#L191) |
| `OWASP-A01-13` | A01 / CWE-346: Cross-Site WebSocket Hijacking (CSWSH) | `server / workspace-api` | ブラウザ向け WebSocket (`/ws/events`, `/terminal/ws`, `/provider-login/ws`) でクロスオリジン `Origin` が拒否されること | High | ⬜ Uncovered | - |
| `OWASP-A01-14` | A01 / CWE-601 / CWE-942: オープンリダイレクト・過度な CORS 防止 | `server / auth`, `server / api-gateway` | 認証後の外部リダイレクト (`//evil.example` 等) が拒否され、`Access-Control-Allow-Origin: *` 等の過度な CORS ヘッダを出力しないこと | Medium | ⬜ Uncovered | - |
| `OWASP-A01-15` | A01 / CWE-918: OIDC Issuer URL の SSRF 防御（※2025 で A01 統合） | `server / auth` | `ValidateOIDCIssuerURL` が HTTP・ループバック・`169.254.169.254`・リンクローカル/プライベート IPv6・資格情報付き URL を拒否すること | Critical | ✅ Covered | [`TestOIDCSSRFValidation`](../../internal/auth/auth_test.go#L131) |
| `OWASP-A01-16` | A01 / CWE-918: 外部 HTTP（GitHub 同期・OIDC Dialer）のリダイレクト・DNS リバインディング SSRF 防御 | `server / auth`, `server / kanban-api` | 外部 HTTP 取得で接続時 IP 検証 (`DialContext`)・リダイレクト先チェック・タイムアウトにより内部ネットワーク到達を遮断すること | High | ⬜ Uncovered | - |
| `OWASP-A01-17` | A01 / CWE-284: Console (PTY) 接続の所有者・workdir 境界・権限強制 | `server / workspace-api`, `agent / pty-terminal` | PTY 端末接続 (`/terminal/ws`) が認可済み所有者・必要権限なしに確立できず、workdir が `allowed_roots` 内に限定されること | Critical | ⬜ Uncovered | - |

### A02:2025 - Security Misconfiguration

| ID | OWASP 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | 優先度 | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `OWASP-A02-01` | A02 / CWE-16 / CWE-693: HTTP セキュリティヘッダの強制 | `server / auth`, `server / api-gateway` | `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, 厳格 CSP、HTTPS 時 HSTS が全応答に付与されること | High | ✅ Covered | [`TestSecurityHeadersPresentOnMainAndAgentHandlers`](../../internal/api/endpoint_protection_test.go#L360)<br>[`TestSecurityHeadersAndCSRF`](../../internal/auth/auth_test.go#L48)<br>[`TestSecurityHeadersHTTPvsHTTPS`](../../internal/auth/auth_test.go#L162) |
| `OWASP-A02-02` | A02 / CWE-1188: セキュアデフォルト設定 | `server / config`, `server / auth`, `web / auth-ui` | セルフ登録デフォルト無効 (403/UI 非表示)、OIDC 無効時 404、個人ドメイン非ハードコードが保証されること | High | ✅ Covered | [`TestPublicAuthEndpointGuardsAndCSRF`](../../internal/api/endpoint_protection_test.go#L293)<br>[`TestRegistrationDisabledAndLoginRateLimit`](../../internal/api/security_test.go#L306)<br>[`TestDefaultServerConfigHasNoPersonalDomain`](../../internal/config/config_test.go#L8)<br>[`E2E: hides self-registration when disabled and safely handles auth_error query parameter`](../../web/e2e/security.spec.ts#L67) |
| `OWASP-A02-03` | A02 / CWE-16 / CWE-284: PostgreSQL Row-Level Security (RLS) 強制設定 | `db / postgres-rls` | 全テナントデータテーブルに `ENABLE` + `FORCE ROW LEVEL SECURITY` が設定されていること | Critical | ⬜ Uncovered | - |
| `OWASP-A02-04` | A02 / CWE-250 / CWE-276: コンテナ・K8s 最小権限・エージェント鍵パーミッション | `infra / deploy-ci`, `agent / enrollment-pki` | 非 root コンテナ実行・DB TLS `verify-full`・エージェント秘密鍵 `0600` / `stateDir` `0700` が強制されていること | Medium | ⬜ Uncovered | - |
| `OWASP-A02-05` | A02 / CWE-522: 子プロセス環境変数からのシークレット隔離 | `agent / sandbox-fs` | `SanitizedEnv` がマスター鍵・PAT・OIDC シークレット・DB URI・Tunnel トークン等を子プロセス環境変数から除去すること | High | ✅ Covered | [`TestSandboxPathContainment`](../../internal/agent/sandbox_test.go#L14)<br>[`TestAgentSecurityHardening`](../../internal/agent/sandbox_test.go#L224) |
| `OWASP-A02-06` | A02 / CWE-200: ランタイム設定 API のシークレット非露出保持 | `server / settings-api` | Server 設定 GET/PUT 応答に OIDC `client_secret` を露出せず、未送信の部分更新でも既存シークレットを保持すること | High | ✅ Covered | [`TestSettingsHandlersRBACAndSecretRetention`](../../internal/api/settings_handlers_test.go#L18) |

### A03:2025 - Software Supply Chain Failures

| ID | OWASP 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | 優先度 | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `OWASP-A03-01` | A03 / CWE-1104 / CWE-1395: Go / npm 依存パッケージの既知脆弱性スキャン | `infra / deploy-ci` | `govulncheck` および `npm audit` により依存パッケージの既知 CVE を継続検知・修正できること | High | ⬜ Uncovered | - |
| `OWASP-A03-02` | A03 / CWE-1104: 配布エージェントバイナリの OS/Arch 厳格限定とキャッシュ整合性 | `server / agent-fleet` | 許可された OS/Arch のバイナリのみ配布カタログへ登録し、バイナリ更新時の SHA-256 キャッシュ無効化が正しく機能すること | Medium | ✅ Covered | [`TestCatalogDiscoveryAndCacheInvalidation`](../../internal/agentdist/catalog_test.go#L13) |
| `OWASP-A03-03` | A03 / CWE-1357: CI/CD ガバナンスと OWASP/ASVS テスト紐付け整合性保証 | `infra / deploy-ci` | `TestRepositoryOWASPCoverageInSync` が CI / `go test` で観点定義とテスト紐付けのドリフト・スキップ放置をブロックすること | Medium | ✅ Covered | [`TestRepositoryOWASPCoverageInSync`](../../internal/owaspcov/verify_repo_test.go#L10) |
| `OWASP-A03-04` | A03 / CWE-1357: コンテナベースイメージおよびビルドツールチェーンのバージョン固定 | `infra / deploy-ci` | Dockerfile ベースイメージ・Go/Node バージョンがサポート版に固定され、`latest` 依存や外部未検証 CDN 読込を避けていること | Low | ⬜ Uncovered | - |

### A04:2025 - Cryptographic Failures

| ID | OWASP 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | 優先度 | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `OWASP-A04-01` | A04 / CWE-916: パスワードハッシュ (Argon2id) と不正ハッシュ拒否 | `server / auth`, `web / auth-ui` | Argon2id を採用し、最小長未満・別アルゴリズム・パラメータ 0・破損ハッシュがすべて拒否されること | High | ✅ Covered | [`TestArgon2idPasswordHashing`](../../internal/auth/auth_test.go#L15)<br>[`TestVerifyPasswordRejectsMalformedHashes`](../../internal/auth/auth_test.go#L270)<br>[`E2E: enforces client-side password length and confirmation checks before calling API`](../../web/e2e/security.spec.ts#L122) |
| `OWASP-A04-02` | A04 / CWE-327 / CWE-347: AES-256-GCM 認証付き暗号と改ざん・鍵不一致検知 | `server / crypto-pki` | `Encrypt`/`Decrypt` が暗号文改ざん・不正鍵・短小データを確実に失敗させ、暗号化ごとに一意ランダム Nonce を使用すること | Critical | ✅ Covered | [`TestEncryptDecryptRoundtripAndTamper`](../../internal/crypto/pki_test.go#L14) |
| `OWASP-A04-03` | A04 / CWE-295 / CWE-319: Post-Quantum PKI (ML-DSA-87/65) と TLS 1.3 mTLS 強制 | `server / crypto-pki`, `agent / enrollment-pki` | TLS 1.3 強制・ML-DSA-87/65 mTLS ハンドシェイクが成立し、無証明書・失効証明書・不正 CA 証明書を即時拒否すること | Critical | ✅ Covered | [`TestPKI_MTLSHandshakeAndRevocation`](../../internal/crypto/pki_test.go#L44) |
| `OWASP-A04-04` | A04 / CWE-614 / CWE-1004: セッション・OIDC Cookie 保護属性 | `server / auth` | Cookie に `__Host-`（HTTPS 時）・`HttpOnly`・`Secure`・`SameSite` が適切に設定されること | High | ⬜ Uncovered | - |
| `OWASP-A04-05` | A04 / CWE-312 / CWE-256: 鍵・トークンの暗号化保存および SHA-256 ハッシュ保存 | `server / store`, `server / crypto-pki` | Root CA 秘密鍵・ランタイム設定が AES-256-GCM 暗号化保存され、セッション・PAT が SHA-256 ハッシュのみ DB 保存されること | High | ⬜ Uncovered | - |
| `OWASP-A04-06` | A04 / CWE-330 / CWE-208: CSPRNG トークン生成と定数時間比較 | `server / crypto-pki` | `RandomToken` が `crypto/rand` を使用し、`EqualDigest` が定数時間比較 (`subtle.ConstantTimeCompare`) を行うこと | High | ⬜ Uncovered | - |

### A05:2025 - Injection

| ID | OWASP 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | 優先度 | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `OWASP-A05-01` | A05 / CWE-89: SQL インジェクション防止（パラメータ化クエリ） | `server / store` | 全 DB クエリが `pgx` パラメータバインド (`$1`...) を徹底し、文字列結合による動的 SQL 構築が存在しないこと | Critical | ⬜ Uncovered | - |
| `OWASP-A05-02` | A05 / CWE-78 / CWE-88: シェル・AI プロバイダ CLI 引数インジェクション防止 | `server / workspace-api`, `agent / provider-runner` | `shellSingleQuote` によるメタ文字無害化、フラグ形式モデル名の除去、プロンプト前 `--` セパレータ挿入が機能すること | Critical | ✅ Covered | [`TestSanitizeModelNameAndBuildProviderCommandModels`](../../internal/agent/models_test.go#L256)<br>[`TestAgentSecurityHardening`](../../internal/agent/sandbox_test.go#L224)<br>[`TestServiceRejectsUnsafeInputAndEscapesConfig`](../../internal/agent/service_test.go#L283)<br>[`TestBuildEnrollmentCommands`](../../internal/api/agent_enrollment_test.go#L9)<br>[`TestShellSingleQuoteAndAttachmentMIMEAllowlist`](../../internal/api/security_test.go#L201) |
| `OWASP-A05-03` | A05 / CWE-88: Git Worktree / Apply / Revert のブランチ・パス引数インジェクション防止 | `agent / worktree-git` | `CreateWorktree` の悪意ある `WorkspaceID`/`BaseBranch` (`--output=...`) および `GitApply`/`GitRevert` の `--option`/`../` が拒否されること | Critical | ✅ Covered | [`TestGitApplyAndRevertRejectUnsafePaths`](../../internal/agent/review_git_test.go#L230)<br>[`TestAgentSecurityHardening`](../../internal/agent/sandbox_test.go#L224) |
| `OWASP-A05-04` | A05 / CWE-20: ユーザー名・CEL 式・CLI クエリ/パス入力のバリデーション | `server / auth`, `server / kanban-api`, `cli / client` | ユーザー名の SQLi/XSS/トラバーサル文字列・不正 CEL 式・未エスケープ CLI 引数が拒否/無害化されること | High | ✅ Covered | [`TestKanbanWorkspaceCRUDAndCELValidation`](../../internal/api/kanban_workspace_test.go#L15)<br>[`TestUsernameValidationRejectsInjectionAndTraversal`](../../internal/auth/auth_test.go#L287) |
| `OWASP-A05-05` | A05 / CWE-79: Chat Markdown・SVG 添付・`auth_error` の XSS 防御 | `web / chat-ui`, `web / auth-ui`, `server / workspace-api` | Markdown `<script>`/`onerror`/`javascript:` 無害化、`noopener noreferrer` 強制、SVG プレビュー遮断、`auth_error` XSS 防止が機能すること | Critical | ✅ Covered | [`TestShellSingleQuoteAndAttachmentMIMEAllowlist`](../../internal/api/security_test.go#L201)<br>[`E2E: hides self-registration when disabled and safely handles auth_error query parameter`](../../web/e2e/security.spec.ts#L67)<br>[`E2E: sanitizes XSS payloads and enforces noopener noreferrer on external links in Chat Markdown`](../../web/e2e/security.spec.ts#L241) |
| `OWASP-A05-06` | A05 / CWE-79: コード差分ビューア (`CodeDiffViewer`) の XSS 防御 | `web / workspace-ui` | HTML/スクリプト文字列を含むコード差分が安全にエスケープ描画されスクリプト発火しないこと | Medium | ⬜ Uncovered | - |
| `OWASP-A05-07` | A05 / CWE-90 / CWE-91 / CWE-643: LDAP / XML / XPath / NoSQL インジェクション | `Out-of-Scope` | PostgreSQL + JSON のみを使用し LDAP/XML/XPath/NoSQL パーサーを持たないこと | Low | ➖ N/A | N/A: PostgreSQL + JSON のみ使用（LDAP/XML/XPath/NoSQL 未使用） |

### A06:2025 - Insecure Design

| ID | OWASP 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | 優先度 | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `OWASP-A06-01` | A06 / CWE-307 / CWE-799: レート制限と期限切れバケット掃除 | `server / auth` | ログイン連続試行が IP レート制限 (429) で抑止され、期限切れバケットが自動削除されメモリリークしないこと | High | ✅ Covered | [`TestRegistrationDisabledAndLoginRateLimit`](../../internal/api/security_test.go#L306)<br>[`TestRateLimiter`](../../internal/auth/auth_test.go#L32)<br>[`TestRateLimiterPrunesExpiredBuckets`](../../internal/auth/auth_test.go#L115) |
| `OWASP-A06-02` | A06 / CWE-400 / CWE-770: ペイロード・履歴・端末サイズのリソース上限設計 | `server / api-gateway`, `server / workspace-api`, `agent / provider-runner` | JSON 2MiB 上限、ローカル履歴長大行スキップ、PTY 端末サイズ範囲外フォールバックが機能すること | Medium | ✅ Covered | [`TestForEachLimitedLineSkipsOversizedLine`](../../internal/agent/local_history_test.go#L266)<br>[`TestReadJSONBodySizeLimit`](../../internal/api/security_test.go#L341)<br>[`TestParseTerminalSize`](../../internal/api/terminal_test.go#L9) |
| `OWASP-A06-03` | A06 / CWE-290 / CWE-348: 信頼プロキシ境界と送信元 IP 偽装防止 | `server / auth` | 非信頼ピアおよび直接 TLS リスナーからの `CF-Connecting-IP` / `X-Forwarded-For` を無視すること | High | ✅ Covered | [`TestClientIPTrustedProxiesAndSpoofing`](../../internal/auth/auth_test.go#L82) |
| `OWASP-A06-04` | A06 / CWE-200: 機密ファイル誤コミット抑止レビューフィルタ | `server / review-filter` | `.env`・秘密鍵・Terraform state 等の不審新規ファイルを自動検知・ブロックし自動コミットに含めないこと | Medium | ✅ Covered | [`TestAgentGitReviewChangesAnnotatesBlockedFilesAndEnforcesTenantIsolation`](../../internal/api/review_handlers_test.go#L128)<br>[`TestAgentGitApplyFiltersSuspiciousNewFilesAndHonorsAutoCommitSetting`](../../internal/api/review_handlers_test.go#L190)<br>[`TestEvaluateDefaultSettingsBlocksSuspiciousNewFiles`](../../internal/reviewfilter/filter_test.go#L33) |
| `OWASP-A06-05` | A06 / CWE-840: AI ツール権限承認・Elicitation ゲートの強制 | `agent / provider-runner`, `server / workspace-api` | 承認待ち (`waiting_permission`) 中に未承認実行されず、他ユーザーや不正 ID からの承認注入を拒否すること | High | ⬜ Uncovered | - |
| `OWASP-A06-06` | A06 / CWE-362: 並行実行時のワンタイム消費・カウンタ更新 (TOCTOU) 耐性 | `server / hub`, `server / store` | PoP チャレンジ/チケット・`vpe_` 登録トークンの同時二重消費と Passkey 署名カウンタ CAS 更新競合が排他制御されること | High | ⬜ Uncovered | - |
| `OWASP-A06-07` | A06 / CWE-400 / CWE-404: PTY コンソールの同時接続上限・アイドル切断・切断時プロセス回収 | `agent / pty-terminal`, `server / workspace-api` | PTY 同時接続数上限、無操作アイドル切断、WS 切断時の PTY 子プロセスグループ確実終了（残留シェル防止）が機能すること | High | ⬜ Uncovered | - |

### A07:2025 - Authentication Failures

| ID | OWASP 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | 優先度 | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `OWASP-A07-01` | A07 / CWE-287 / CWE-345: OIDC PKCE (S256)・ID Token JWKS・Nonce 検証 | `server / auth` | OIDC 認可で PKCE S256 が強制され、ID Token 署名・Nonce・Subject 検証および動的設定ホットリロードが機能すること | Critical | ✅ Covered | [`TestOIDCProviderDiscoveryAndIDTokenVerification`](../../internal/auth/oidc_test.go#L21) |
| `OWASP-A07-02` | A07 / CWE-287: OIDC `state` バインディング・グループ RBAC・`AutoCreate` 制御 | `server / auth` | 不正/再利用 `state` 拒否、`AllowedGroups`/`AdminGroups` 判定、`AutoCreate=false` 時の新規自動作成拒否が機能すること | High | ⬜ Uncovered | - |
| `OWASP-A07-03` | A07 / CWE-287 / CWE-294: エージェント mTLS / PoP 認証とワンタイム消費 | `server / agent-fleet`, `server / hub`, `server / crypto-pki` | エージェント API が mTLS または PoP を必須とし、PoP チャレンジ・チケットおよび `vpe_` 登録トークンがリプレイ不可であること | Critical | ✅ Covered | [`TestAgentCryptographicEndpointsRequireMTLSOrPoP`](../../internal/api/endpoint_protection_test.go#L145)<br>[`TestPKI_MTLSHandshakeAndRevocation`](../../internal/crypto/pki_test.go#L44)<br>[`TestPoPChallengeAndTicketSingleUse`](../../internal/hub/hub_test.go#L64) |
| `OWASP-A07-04` | A07 / CWE-287 / CWE-308: Passkey (WebAuthn) 認証・クローン検知 | `server / auth` | WebAuthn チャレンジ単回消費・RPID/Origin 検証・署名カウンタ逆行時のクローン警告拒否が機能すること | High | ⬜ Uncovered | - |
| `OWASP-A07-05` | A07 / CWE-345: Cloudflare Access JWT 署名・Audience 検証 | `server / auth` | `Cf-Access-Jwt-Assertion` の JWKS 署名・`aud`・`exp` 検証および機能無効時のヘッダ無視が機能すること | High | ⬜ Uncovered | - |
| `OWASP-A07-06` | A07 / CWE-613 / CWE-384: セッション固定防止・期限切れ・全失効・401 強制ログアウト | `server / auth`, `web / auth-ui` | 認証後のセッション再生成、期限切れ拒否、全セッション一括失効、パスワード変更時他セッション失効、401 強制ログアウトが機能すること | High | ✅ Covered | [`E2E: forces logout with notice when a protected API returns 401 Unauthorized`](../../web/e2e/security.spec.ts#L94)<br>[`E2E: manages PAT issuance, audit log display, and revoking all sessions in Security tab`](../../web/e2e/security.spec.ts#L152) |
| `OWASP-A07-07` | A07 / CWE-204: ログイン失敗応答の均一化・無効アカウント拒否 | `server / auth` | 存在しないユーザーと誤パスワードで同一エラーを返し、`disabled=true` アカウントの全経路ログインを拒否すること | Medium | ⬜ Uncovered | - |
| `OWASP-A07-08` | A07 / CWE-613: アイドルタイムアウトおよび失効/無効化時のアクティブ PTY・WS 即時切断 | `server / auth`, `server / hub`, `agent / pty-terminal` | アイドルタイムアウト超過、ユーザー無効化、セッション/証明書失効時に、稼働中の WS・PTY シェル接続が即座に強制終了されること | Critical | ⬜ Uncovered | - |
| `OWASP-A07-09` | A07 / CWE-308: 特権操作・Console 接続前の Step-up 再認証およびフィッシング耐性 MFA 強制 | `server / auth`, `server / workspace-api` | PAT 発行・エージェント登録・設定変更・初回 Console 接続時の Step-up 再認証、および管理者/Console 利用者への Passkey/MFA 強制ポリシーが機能すること | High | ⬜ Uncovered | - |

### A08:2025 - Software or Data Integrity Failures

| ID | OWASP 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | 優先度 | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `OWASP-A08-01` | A08 / CWE-345 / CWE-494: 自動更新バイナリの ML-DSA-87 署名・SHA-256 検証 | `server / agent-fleet`, `server / crypto-pki`, `agent / self-update` | 配信バイナリの ML-DSA-87 署名ヘッダ・SHA-256 ダイジェストを検証し、不正 CA 署名・改ざんバイナリを拒否すること | Critical | ✅ Covered | [`TestApplyUpdate_MTLS_VerifyAndAtomicReplace`](../../internal/agent/update_test.go#L55)<br>[`TestApplyUpdate_RejectsTamperedDownloadAndBrokenBinary`](../../internal/agent/update_test.go#L164)<br>[`TestAgentReleaseEndpointsSecurityAndSigning`](../../internal/api/agent_update_test.go#L21)<br>[`TestPKI_MTLSHandshakeAndRevocation`](../../internal/crypto/pki_test.go#L44) |
| `OWASP-A08-02` | A08 / CWE-494: 自動更新破損バイナリのスモークテスト拒否・アトミック置換 | `agent / self-update` | 起動不能な破損バイナリをスモークテスト段階で拒否して元バイナリを無傷保持し、正常バイナリのみアトミック置換すること | High | ✅ Covered | [`TestApplyUpdate_MTLS_VerifyAndAtomicReplace`](../../internal/agent/update_test.go#L55)<br>[`TestApplyUpdate_RejectsTamperedDownloadAndBrokenBinary`](../../internal/agent/update_test.go#L164) |
| `OWASP-A08-03` | A08 / CWE-345: エージェント初回ペアリング時の Root CA ピンニング | `agent / enrollment-pki` | `Enroll` 時に提示された Root CA が `--ca-sha256` と不一致の場合、CSR 送信・登録を即中断すること | High | ⬜ Uncovered | - |
| `OWASP-A08-04` | A08 / CWE-502: 厳格 JSON デシリアライゼーション | `server / api-gateway`, `server / mcp-api` | 不正 JSON・型不一致・過大サイズ・余剰トークンが拒否され、動的コード実行を伴うデシリアライザを使用しないこと | Medium | ✅ Covered | [`TestReadJSONBodySizeLimit`](../../internal/api/security_test.go#L341) |

### A09:2025 - Security Logging & Alerting Failures

| ID | OWASP 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | 優先度 | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `OWASP-A09-01` | A09 / CWE-778: 監査ログ閲覧 API の対話セッション限定保護・UI 表示 | `server / settings-api`, `web / auth-ui` | `/api/v1/audit-logs` が対話セッション本人のみ閲覧可能（PAT 拒否）であり、改変/削除 API が存在しないこと | Medium | ✅ Covered | [`TestAuthedRouteTableInteractiveAndPATScopeEnforcement`](../../internal/api/endpoint_protection_test.go#L486)<br>[`E2E: manages PAT issuance, audit log display, and revoking all sessions in Security tab`](../../web/e2e/security.spec.ts#L152) |
| `OWASP-A09-02` | A09 / CWE-778 / CWE-532: 重要セキュリティイベントの監査記録と機密値マスク | `server / auth`, `server / settings-api`, `server / agent-fleet` | ログイン失敗・PAT 発行/失効・パスワード変更・設定変更・エージェント失効が監査ログに記録され、パスワード/トークン生値が記録されないこと | High | ⬜ Uncovered | - |
| `OWASP-A09-03` | A09 / CWE-223: 攻撃・異常拒否（429 / CSRF / Host 違反 / mTLS 失敗）の検知ログ出力 | `server / api-gateway`, `server / auth` | レート超過・CSRF 拒否・Host 違反・mTLS/PoP 検証失敗がアラート連携可能な構造化ログへ記録されること | Medium | ⬜ Uncovered | - |
| `OWASP-A09-04` | A09 / CWE-778: Console (PTY) 接続・終了・実行先エージェント/workdir の完全監査ログ記録 | `server / workspace-api`, `server / settings-api` | PTY 端末の開始・終了・対象エージェント ID・workdir・接続元 IP・アクターが `audit_logs` および構造化ログに記録されること | High | ⬜ Uncovered | - |

### A10:2025 - Mishandling of Exceptional Conditions

| ID | OWASP 元観点 (Ref) | Vibe Planet スコープ | ブレークダウンしたテスト項目 | 優先度 | ステータス | 対応ユニット/E2Eテスト (Auto) |
| --- | --- | --- | --- | --- | --- | --- |
| `OWASP-A10-01` | A10 / CWE-755 / CWE-636: 認証・認可エラー時のフェイルクローズ保証 | `server / api-gateway`, `server / auth` | 認証コンテキスト欠如・不正 Bearer・未知 PoP チャレンジ・不正スコープ時に例外で通過せず必ず 401/403 でフェイルクローズすること | Critical | ✅ Covered | [`TestUnauthenticatedRequestsRejectedAcrossProtectedEndpoints`](../../internal/api/endpoint_protection_test.go#L18)<br>[`TestAgentCryptographicEndpointsRequireMTLSOrPoP`](../../internal/api/endpoint_protection_test.go#L145)<br>[`TestUnauthenticatedRequestsBlockedOnProtectedRoutes`](../../internal/api/security_test.go#L233) |
| `OWASP-A10-02` | A10 / CWE-209: 未知 API パス・例外発生時の安全 JSON エラー応答（情報漏洩防止） | `server / api-gateway` | 未知 `/api/*` パスが HTML ではなく 404 JSON を返し、例外・DB エラー時に内部スタックトレースや SQL 文を返却しないこと | High | ✅ Covered | [`TestSPAHandlerBlocksTraversalAndUnknownAPIPathsReturn404JSON`](../../internal/api/endpoint_protection_test.go#L399) |
| `OWASP-A10-03` | A10 / CWE-754: 破損ハッシュ・破損暗号文・空/不正入力時の安全拒否（非パニック） | `server / auth`, `server / crypto-pki` | 空文字・破損 Argon2id ハッシュ・短すぎる/改ざん AES-GCM 暗号文・不正 Origin 文字列をパニックせず安全に false/error 返却すること | High | ✅ Covered | [`TestCSRFValidSameOriginEdgeCases`](../../internal/auth/auth_test.go#L191)<br>[`TestVerifyPasswordRejectsMalformedHashes`](../../internal/auth/auth_test.go#L270)<br>[`TestEncryptDecryptRoundtripAndTamper`](../../internal/crypto/pki_test.go#L14) |
| `OWASP-A10-04` | A10 / CWE-755: 永続設定破損・エージェント未接続・巨大ストリーム時の安全縮退 | `server / auth`, `agent / provider-runner` | DB 永続ランタイム設定の復号/パース失敗時に起動時安全設定へフォールバックし、長大ログ行や切断時にもプロセスがパニックしないこと | Medium | ✅ Covered | [`TestForEachLimitedLineSkipsOversizedLine`](../../internal/agent/local_history_test.go#L266) |
