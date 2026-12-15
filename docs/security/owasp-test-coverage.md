# OWASP Security Test Coverage Matrix

本ドキュメントは **OWASP Top 10 (2021)** に基づく Vibe Planet のセキュリティテスト観点を一元管理し、実際の単体テスト（Go `*_test.go`）および E2E テスト（Playwright `web/e2e/*.spec.ts`）と**自動紐付け**してカバレッジを継続管理するためのマスタドキュメントです。

## 運用ルール（スキル連動）

- **観点の追加・編集**: 本ドキュメントの各カテゴリ表に `OWASP-Axx-yy` 行を追加・編集します（`ステータス` 列と `紐付けテスト (Auto)` 列は自動生成されるため手動編集不要です。対象外とする場合のみ `ステータス` を `➖ N/A` にし、右端に理由を記載します）。
- **テストコードへのタグ付け**: 対応するテスト関数（または `t.Run` サブテスト / Playwright `test(...)`）の直前にコメントで観点 ID を宣言します。
  - Go: `// @owasp OWASP-A01-01, OWASP-A01-02`
  - Playwright E2E: `// @owasp OWASP-A03-03`
- **自動紐付け・再計算**:
  ```bash
  go run ./cmd/owasp-cov sync
  # またはスキル付属スクリプト:
  ./.agents/skills/owasp-security-coverage/scripts/owasp-cov.sh sync
  ```
- **整合性検証（CI / `go test` 自動ガード）**:
  - `go run ./cmd/owasp-cov check` および `go test -race ./...`（`TestRepositoryOWASPCoverageInSync`）により、未登録 ID・スキップ放置・ドキュメント未同期を自動検知します。
- **エージェントスキル**: `.agents/skills/owasp-security-coverage/SKILL.md` と `.agents/skills/tdd-playwright-e2e/SKILL.md` が連動し、機能追加・改修のたびに観点確認→テスト追加→自動紐付けが回る運用とします。

---

<!-- OWASP-COVERAGE-SUMMARY:START -->
### カバレッジサマリー (Auto-Generated)

- **総合カバレッジ**: `30 / 37` (**81.1%**) `████████░░`
- **内訳**: ✅ Covered `30` / ⬜ Uncovered `7` / ⚠️ Skipped `0` / ➖ N/A `0`
- **自動紐付けテスト数**: `80` 件（Go Unit: `73`, Playwright E2E: `7`）

| OWASP カテゴリ | 対象数 | カバー済み | 未カバー | N/A | カバレッジ |
| --- | ---: | ---: | ---: | ---: | ---: |
| A01 - Broken Access Control | 8 | 8 | 0 | 0 | **100.0%** |
| A02 - Cryptographic Failures | 5 | 4 | 1 | 0 | **80.0%** |
| A03 - Injection | 4 | 3 | 1 | 0 | **75.0%** |
| A04 - Insecure Design | 4 | 4 | 0 | 0 | **100.0%** |
| A05 - Security Misconfiguration | 4 | 3 | 1 | 0 | **75.0%** |
| A06 - Vulnerable and Outdated Components | 2 | 1 | 1 | 0 | **50.0%** |
| A07 - Identification and Authentication Failures | 4 | 3 | 1 | 0 | **75.0%** |
| A08 - Software and Data Integrity Failures | 2 | 2 | 0 | 0 | **100.0%** |
| A09 - Security Logging and Monitoring Failures | 2 | 1 | 1 | 0 | **50.0%** |
| A10 - Server-Side Request Forgery (SSRF) | 2 | 1 | 1 | 0 | **50.0%** |

#### 未カバー / 要対応観点

- `OWASP-A02-05` (High / Auth / HTTP): セッション Cookie 属性（`__Host-` プレフィックス、`HttpOnly`、`Secure`、`SameSite`）が適切に付与される
- `OWASP-A03-04` (High / Store / DB): SQL インジェクション防止（ストア層の全クエリでパラメータバインドを徹底し、動的文字列結合による SQL 構築を行わない）
- `OWASP-A05-04` (Critical / Store / DB): PostgreSQL Row-Level Security (RLS) が全テナントテーブルに対して `ENABLE` および `FORCE ROW LEVEL SECURITY` で有効化されている
- `OWASP-A06-01` (High / Build / CI): Go / npm 依存パッケージの既知脆弱性スキャン（`govulncheck` / `npm audit` による継続検知と修正ゲート）
- `OWASP-A07-04` (High / Auth / WebAuthn): Passkey (WebAuthn) 認証・クローン検知（署名カウンタ検証）および Cloudflare Access JWT 署名検証
- `OWASP-A09-02` (High / Auth / Store): 重要セキュリティイベント（ログイン失敗・PAT 発行/失効・パスワード変更・設定変更・エージェント失効）の監査ログ記録と機密値マスク検証
- `OWASP-A10-02` (High / Kanban / HTTP): GitHub 同期など外部 HTTP クライアントにおける許可ホスト・スキーム制限およびリダイレクト先 SSRF 検証
<!-- OWASP-COVERAGE-SUMMARY:END -->

---

## テスト観点一覧 (OWASP Top 10:2021)

### A01:2021 - Broken Access Control

| ID | テスト観点 | 対象レイヤー | 優先度 | ステータス | 紐付けテスト (Auto) |
| --- | --- | --- | --- | --- | --- |
| `OWASP-A01-01` | 未認証リクエストおよび不正 Bearer トークンはすべての保護 API エンドポイントで 401 拒否される | API / Auth | Critical | ✅ Covered | [`TestUnauthenticatedRequestsRejectedAcrossProtectedEndpoints`](../../internal/api/endpoint_protection_test.go#L18)<br>[`TestUnauthenticatedRequestsBlockedOnProtectedRoutes`](../../internal/api/security_test.go#L233) |
| `OWASP-A01-02` | テナント間分離（IDOR 防止）— 他ユーザーの Agent / Project / Workspace / Session / Task / ReviewComment への参照・更新を拒否する | API / Store | Critical | ✅ Covered | [`TestListAgentModelsTenantIsolationAndFallback`](../../internal/api/models_handlers_test.go#L15)<br>[`TestAgentGitReviewChangesAnnotatesBlockedFilesAndEnforcesTenantIsolation`](../../internal/api/review_handlers_test.go#L128)<br>[`TestUpdateProjectRejectsCrossTenantAgentID`](../../internal/api/tenant_isolation_test.go#L271)<br>[`TestMCPCreateTaskEnforcesProjectOwnershipAndValidation`](../../internal/api/tenant_isolation_test.go#L311)<br>[`TestKanbanHandlersRejectCrossTenantReferences`](../../internal/api/tenant_isolation_test.go#L382)<br>[`TestEnsureOwnedResourceHelpers`](../../internal/store/ownership_test.go#L52) |
| `OWASP-A01-03` | リアルタイムストリーム（EventBroker / TerminalBroker）で他ユーザーのイベント・PTY 出力が漏洩しない | Hub / WS | Critical | ✅ Covered | [`TestStrictUserIsolationBrokers`](../../internal/hub/hub_test.go#L11) |
| `OWASP-A01-04` | 管理者 RBAC — サーバー設定変更・リセット・OIDC テストは admin 限定とし、member には機密項目をマスクする | API / RBAC | High | ✅ Covered | [`TestServerSettingsAdminRBACThroughRouter`](../../internal/api/endpoint_protection_test.go#L709)<br>[`TestSettingsHandlersRBACAndSecretRetention`](../../internal/api/settings_handlers_test.go#L18) |
| `OWASP-A01-05` | PAT 最小権限スコープ・対話セッション限定エンドポイント保護（PAT によるパスワード変更・PAT 発行・設定変更・ワイルドカードスコープ拒否、MCP ツール別スコープ強制） | API / MCP | Critical | ✅ Covered | [`TestMCPScopeEnforcement`](../../internal/api/endpoint_protection_test.go#L429)<br>[`TestAuthedRouteTableInteractiveAndPATScopeEnforcement`](../../internal/api/endpoint_protection_test.go#L486)<br>[`TestPATScopeAndInteractiveEnforcement`](../../internal/api/security_test.go#L130)<br>[`TestMCPAndPATScopeEnforcement`](../../internal/api/security_test.go#L392) |
| `OWASP-A01-06` | エージェント専用リスナーおよびリレーホストでユーザー API・Web UI を完全遮断し、未許可 Host ヘッダを拒否する | API / Routing | High | ✅ Covered | [`TestAgentReleaseEndpointsSecurityAndSigning`](../../internal/api/agent_update_test.go#L21)<br>[`TestAgentRelayGuardBlocksPathTraversalAndAllUserRoutes`](../../internal/api/endpoint_protection_test.go#L214)<br>[`TestAgentHandlerBlocksUserEndpoints`](../../internal/api/security_test.go#L42)<br>[`TestAgentRelayGuardHostHardening`](../../internal/api/security_test.go#L86) |
| `OWASP-A01-07` | パストラバーサル・シンボリックリンク脱出防止（SPA 配信・リレーパス・Agent サンドボックス・`allowed_roots`・`stateDir` 機密隔離・Git 操作パス） | API / Agent | Critical | ✅ Covered | [`TestGitApplyAndRevertRejectUnsafePaths`](../../internal/agent/review_git_test.go#L230)<br>[`TestSandboxPathContainment`](../../internal/agent/sandbox_test.go#L14)<br>[`TestBrowseDir`](../../internal/agent/sandbox_test.go#L126)<br>[`TestAgentSecurityHardening`](../../internal/agent/sandbox_test.go#L224)<br>[`TestAgentRelayGuardBlocksPathTraversalAndAllUserRoutes`](../../internal/api/endpoint_protection_test.go#L214)<br>[`TestSPAHandlerBlocksTraversalAndUnknownAPIPathsReturn404JSON`](../../internal/api/endpoint_protection_test.go#L399)<br>[`TestSPAHandlerPreventsPathTraversal`](../../internal/api/security_test.go#L355) |
| `OWASP-A01-08` | CSRF 防御（Origin / Referer / `Sec-Fetch-Site` 検証、サブドメイン偽装やクロスサイト状態変更・ログアウトを拒否） | Auth / API | High | ✅ Covered | [`TestPublicAuthEndpointGuardsAndCSRF`](../../internal/api/endpoint_protection_test.go#L293)<br>[`TestLogoutCSRFProtection`](../../internal/api/security_test.go#L278)<br>[`TestSecurityHeadersAndCSRF`](../../internal/auth/auth_test.go#L48)<br>[`TestCSRFValidSameOriginEdgeCases`](../../internal/auth/auth_test.go#L191) |

### A02:2021 - Cryptographic Failures

| ID | テスト観点 | 対象レイヤー | 優先度 | ステータス | 紐付けテスト (Auto) |
| --- | --- | --- | --- | --- | --- |
| `OWASP-A02-01` | パスワードハッシュに Argon2id を採用し、短すぎるパスワードや不正フォーマットのハッシュを拒否する | Auth / Web UI | High | ✅ Covered | [`TestArgon2idPasswordHashing`](../../internal/auth/auth_test.go#L15)<br>[`TestVerifyPasswordRejectsMalformedHashes`](../../internal/auth/auth_test.go#L270)<br>[`E2E: enforces client-side password length and confirmation checks before calling API`](../../web/e2e/security.spec.ts#L122) |
| `OWASP-A02-02` | 機密データ（Root CA 秘密鍵等）の AES-256-GCM 暗号化において、暗号文改ざんおよび不正鍵による復号を拒否する | Crypto | Critical | ✅ Covered | [`TestEncryptDecryptRoundtripAndTamper`](../../internal/crypto/pki_test.go#L14) |
| `OWASP-A02-03` | 内部 PKI（Post-Quantum ML-DSA-87 / ML-DSA-65）と TLS 1.3 mTLS ハンドシェイクで証明書失効・無証明書・不正 CA を拒否する | Crypto / PKI | Critical | ✅ Covered | [`TestPKI_MTLSHandshakeAndRevocation`](../../internal/crypto/pki_test.go#L44) |
| `OWASP-A02-04` | 機密シークレット（マスター鍵・OIDC シークレット・DB URI・トークン等）の子プロセス環境変数漏洩防止および設定更新時の非露出保持 | Agent / API | High | ✅ Covered | [`TestSandboxPathContainment`](../../internal/agent/sandbox_test.go#L14)<br>[`TestAgentSecurityHardening`](../../internal/agent/sandbox_test.go#L224)<br>[`TestSettingsHandlersRBACAndSecretRetention`](../../internal/api/settings_handlers_test.go#L18) |
| `OWASP-A02-05` | セッション Cookie 属性（`__Host-` プレフィックス、`HttpOnly`、`Secure`、`SameSite`）が適切に付与される | Auth / HTTP | High | ⬜ Uncovered | - |

### A03:2021 - Injection

| ID | テスト観点 | 対象レイヤー | 優先度 | ステータス | 紐付けテスト (Auto) |
| --- | --- | --- | --- | --- | --- |
| `OWASP-A03-01` | コマンドインジェクション・引数インジェクション防止（シェル単一引用符エスケープ、`--` セパレータ強制、フラグ形式モデル名・ブランチ名・パス拒否） | API / Agent | Critical | ✅ Covered | [`TestSanitizeModelNameAndBuildProviderCommandModels`](../../internal/agent/models_test.go#L256)<br>[`TestGitApplyAndRevertRejectUnsafePaths`](../../internal/agent/review_git_test.go#L230)<br>[`TestAgentSecurityHardening`](../../internal/agent/sandbox_test.go#L224)<br>[`TestShellSingleQuoteAndAttachmentMIMEAllowlist`](../../internal/api/security_test.go#L201) |
| `OWASP-A03-02` | 入力バリデーション（ユーザー名の SQLi/XSS/トラバーサル文字列拒否、添付ファイル MIME 許可リストによる SVG 遮断、CEL 式検証） | Auth / API | High | ✅ Covered | [`TestKanbanWorkspaceCRUDAndCELValidation`](../../internal/api/kanban_workspace_test.go#L15)<br>[`TestShellSingleQuoteAndAttachmentMIMEAllowlist`](../../internal/api/security_test.go#L201)<br>[`TestUsernameValidationRejectsInjectionAndTraversal`](../../internal/auth/auth_test.go#L287) |
| `OWASP-A03-03` | フロントエンド XSS 防御（Chat Markdown での `<script>` / `onerror` / `javascript:` URI 無害化、`noopener noreferrer` 強制、`auth_error` クエリ XSS 防止） | Web UI | Critical | ✅ Covered | [`E2E: hides self-registration when disabled and safely handles auth_error query parameter`](../../web/e2e/security.spec.ts#L67)<br>[`E2E: sanitizes XSS payloads and enforces noopener noreferrer on external links in Chat Markdown`](../../web/e2e/security.spec.ts#L241) |
| `OWASP-A03-04` | SQL インジェクション防止（ストア層の全クエリでパラメータバインドを徹底し、動的文字列結合による SQL 構築を行わない） | Store / DB | High | ⬜ Uncovered | - |

### A04:2021 - Insecure Design

| ID | テスト観点 | 対象レイヤー | 優先度 | ステータス | 紐付けテスト (Auto) |
| --- | --- | --- | --- | --- | --- |
| `OWASP-A04-01` | レート制限（ログインブルートフォース対策の IP レートリミットおよび期限切れバケット自動掃除によるメモリ枯渇防止） | Auth / API | High | ✅ Covered | [`TestRegistrationDisabledAndLoginRateLimit`](../../internal/api/security_test.go#L306)<br>[`TestRateLimiter`](../../internal/auth/auth_test.go#L32)<br>[`TestRateLimiterPrunesExpiredBuckets`](../../internal/auth/auth_test.go#L115) |
| `OWASP-A04-02` | ペイロード・入力サイズ上限（JSON ボディ 2MiB 制限、ローカル履歴長大行スキップ、ターミナルサイズ境界検証） | API / Agent | Medium | ✅ Covered | [`TestForEachLimitedLineSkipsOversizedLine`](../../internal/agent/local_history_test.go#L266)<br>[`TestReadJSONBodySizeLimit`](../../internal/api/security_test.go#L341)<br>[`TestParseTerminalSize`](../../internal/api/terminal_test.go#L9) |
| `OWASP-A04-03` | 信頼プロキシ境界とクライアント IP 偽装防止（非信頼ピアおよび直接 TLS リスナーからの `CF-Connecting-IP` / `X-Forwarded-For` 無視） | Auth / Proxy | High | ✅ Covered | [`TestClientIPTrustedProxiesAndSpoofing`](../../internal/auth/auth_test.go#L82) |
| `OWASP-A04-04` | 機密ファイル誤コミット抑止（`.env` や秘密鍵などの不審新規ファイルをレビューフィルタでブロックする） | ReviewFilter / API | Medium | ✅ Covered | [`TestAgentGitReviewChangesAnnotatesBlockedFilesAndEnforcesTenantIsolation`](../../internal/api/review_handlers_test.go#L128)<br>[`TestAgentGitApplyFiltersSuspiciousNewFilesAndHonorsAutoCommitSetting`](../../internal/api/review_handlers_test.go#L190)<br>[`TestEvaluateDefaultSettingsBlocksSuspiciousNewFiles`](../../internal/reviewfilter/filter_test.go#L33) |

### A05:2021 - Security Misconfiguration

| ID | テスト観点 | 対象レイヤー | 優先度 | ステータス | 紐付けテスト (Auto) |
| --- | --- | --- | --- | --- | --- |
| `OWASP-A05-01` | HTTP セキュリティヘッダ強制（`X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, 厳格 CSP, HTTPS 時 HSTS） | Auth / API | High | ✅ Covered | [`TestSecurityHeadersPresentOnMainAndAgentHandlers`](../../internal/api/endpoint_protection_test.go#L360)<br>[`TestSecurityHeadersAndCSRF`](../../internal/auth/auth_test.go#L48)<br>[`TestSecurityHeadersHTTPvsHTTPS`](../../internal/auth/auth_test.go#L162) |
| `OWASP-A05-02` | セキュアデフォルト設定（セルフ登録デフォルト無効、OIDC 無効時 404、個人ドメインのハードコードなし） | Config / API / UI | High | ✅ Covered | [`TestPublicAuthEndpointGuardsAndCSRF`](../../internal/api/endpoint_protection_test.go#L293)<br>[`TestRegistrationDisabledAndLoginRateLimit`](../../internal/api/security_test.go#L306)<br>[`TestDefaultServerConfigHasNoPersonalDomain`](../../internal/config/config_test.go#L8)<br>[`E2E: hides self-registration when disabled and safely handles auth_error query parameter`](../../web/e2e/security.spec.ts#L67) |
| `OWASP-A05-03` | エラーレスポンスでの情報漏洩防止（未知 `/api/*` パスで HTML ではなく 404 JSON を返却し内部実装を露出しない） | API | Medium | ✅ Covered | [`TestSPAHandlerBlocksTraversalAndUnknownAPIPathsReturn404JSON`](../../internal/api/endpoint_protection_test.go#L399) |
| `OWASP-A05-04` | PostgreSQL Row-Level Security (RLS) が全テナントテーブルに対して `ENABLE` および `FORCE ROW LEVEL SECURITY` で有効化されている | Store / DB | Critical | ⬜ Uncovered | - |

### A06:2021 - Vulnerable and Outdated Components

| ID | テスト観点 | 対象レイヤー | 優先度 | ステータス | 紐付けテスト (Auto) |
| --- | --- | --- | --- | --- | --- |
| `OWASP-A06-01` | Go / npm 依存パッケージの既知脆弱性スキャン（`govulncheck` / `npm audit` による継続検知と修正ゲート） | Build / CI | High | ⬜ Uncovered | - |
| `OWASP-A06-02` | エージェント配信カタログの許可 OS/Arch 限定およびキャッシュ整合性検証 | AgentDist | Medium | ✅ Covered | [`TestCatalogDiscoveryAndCacheInvalidation`](../../internal/agentdist/catalog_test.go#L13) |

### A07:2021 - Identification and Authentication Failures

| ID | テスト観点 | 対象レイヤー | 優先度 | ステータス | 紐付けテスト (Auto) |
| --- | --- | --- | --- | --- | --- |
| `OWASP-A07-01` | OIDC 認証（PKCE S256 強制、ID Token 署名・Nonce・Subject 検証、動的設定リロードおよびリセット） | Auth / OIDC | Critical | ✅ Covered | [`TestOIDCProviderDiscoveryAndIDTokenVerification`](../../internal/auth/oidc_test.go#L21) |
| `OWASP-A07-02` | エージェント暗号認証（mTLS または PoP チャレンジ署名を必須化し、PoP チャレンジ・チケットをワンタイム消費に限定） | API / Hub / PKI | Critical | ✅ Covered | [`TestAgentCryptographicEndpointsRequireMTLSOrPoP`](../../internal/api/endpoint_protection_test.go#L145)<br>[`TestPKI_MTLSHandshakeAndRevocation`](../../internal/crypto/pki_test.go#L44)<br>[`TestPoPChallengeAndTicketSingleUse`](../../internal/hub/hub_test.go#L64) |
| `OWASP-A07-03` | セッション失効時の 401 強制ログアウト、PAT シークレットのワンタイム表示、全セッション一括失効フロー | Web UI / Auth | High | ✅ Covered | [`E2E: forces logout with notice when a protected API returns 401 Unauthorized`](../../web/e2e/security.spec.ts#L94)<br>[`E2E: manages PAT issuance, audit log display, and revoking all sessions in Security tab`](../../web/e2e/security.spec.ts#L152) |
| `OWASP-A07-04` | Passkey (WebAuthn) 認証・クローン検知（署名カウンタ検証）および Cloudflare Access JWT 署名検証 | Auth / WebAuthn | High | ⬜ Uncovered | - |

### A08:2021 - Software and Data Integrity Failures

| ID | テスト観点 | 対象レイヤー | 優先度 | ステータス | 紐付けテスト (Auto) |
| --- | --- | --- | --- | --- | --- |
| `OWASP-A08-01` | エージェント自動更新バイナリの Post-Quantum 署名（ML-DSA-87）および SHA-256 検証・改ざん/破損バイナリ拒否・アトミック置換 | Crypto / API / Agent | Critical | ✅ Covered | [`TestApplyUpdate_MTLS_VerifyAndAtomicReplace`](../../internal/agent/update_test.go#L55)<br>[`TestApplyUpdate_RejectsTamperedDownloadAndBrokenBinary`](../../internal/agent/update_test.go#L164)<br>[`TestAgentReleaseEndpointsSecurityAndSigning`](../../internal/api/agent_update_test.go#L21)<br>[`TestPKI_MTLSHandshakeAndRevocation`](../../internal/crypto/pki_test.go#L44) |
| `OWASP-A08-02` | OWASP テスト観点ドキュメントと単体/E2E テストの自動紐付け整合性・スキップ防止をテストスイートで継続検証する | CI / Governance | Medium | ✅ Covered | [`TestRepositoryOWASPCoverageInSync`](../../internal/owaspcov/verify_repo_test.go#L10) |

### A09:2021 - Security Logging and Monitoring Failures

| ID | テスト観点 | 対象レイヤー | 優先度 | ステータス | 紐付けテスト (Auto) |
| --- | --- | --- | --- | --- | --- |
| `OWASP-A09-01` | 監査ログ閲覧 API の認証・対話セッション限定保護および Security 設定タブでの監査ログ表示 | API / Web UI | Medium | ✅ Covered | [`TestAuthedRouteTableInteractiveAndPATScopeEnforcement`](../../internal/api/endpoint_protection_test.go#L486)<br>[`E2E: manages PAT issuance, audit log display, and revoking all sessions in Security tab`](../../web/e2e/security.spec.ts#L152) |
| `OWASP-A09-02` | 重要セキュリティイベント（ログイン失敗・PAT 発行/失効・パスワード変更・設定変更・エージェント失効）の監査ログ記録と機密値マスク検証 | Auth / Store | High | ⬜ Uncovered | - |

### A10:2021 - Server-Side Request Forgery (SSRF)

| ID | テスト観点 | 対象レイヤー | 優先度 | ステータス | 紐付けテスト (Auto) |
| --- | --- | --- | --- | --- | --- |
| `OWASP-A10-01` | OIDC Issuer URL の SSRF 防御（HTTP スキーム、ループバック、メタデータ IP `169.254.169.254`、プライベート IPv6、認証情報付き URL を拒否） | Auth / OIDC | Critical | ✅ Covered | [`TestOIDCSSRFValidation`](../../internal/auth/auth_test.go#L131) |
| `OWASP-A10-02` | GitHub 同期など外部 HTTP クライアントにおける許可ホスト・スキーム制限およびリダイレクト先 SSRF 検証 | Kanban / HTTP | High | ⬜ Uncovered | - |
