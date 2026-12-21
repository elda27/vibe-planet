# Vibe Planet

Vibe Planet は、**Paseo** のマルチエージェント管理と **Vibe Kanban** のタスク管理に着想を得て、Go で独自に実装したセルフホスト型の AI コーディング支援プラットフォームです。

---

## 主な機能

### 1. Paseo 機能群 (Agent-Based Orchestration)
- **エージェントベース実行基盤 (`vibe-planet-agent`)**: ローカルマシン・開発サーバー・クラスタ内ポッド上のエージェントをコントロールプレーン (`vibe-planet-server`) から統合管理。
- **Git Worktree による隔離ワークスペース**: 並列タスクごとに専用ブランチと独立した Git Worktree を自動作成し、複数エージェント間のファイル競合を防止。
- **マルチプロバイダ対応**: `claude` (Claude Code)、`codex` (OpenAI Codex)、`copilot`、`opencode`、`gemini`、`agy`、および組み込み `shell` ランナーを統一 UI で実行・監視。
- **リアルタイム・タイムライン & 権限承認ゲート**: WebSocket でエージェント出力・ツール実行をライブ配信し、実行前承認 (`Approve` / `Deny`) を UI から対話的に操作可能。
- **統合 PTY ターミナル**: Unix (`creack/pty`) / Windows (ネイティブ ConPTY + Job Object プロセスツリー管理) + `xterm.js` による対話型シェルを mTLS トンネル経由でワークスペースに直結。
- **ファイルエクスプローラ & エディタ**: ワークスペース境界内に厳格にサンドボックス化されたファイル閲覧・編集。
- **Git ステータス / Diff / コミット / Push**: 差分プレビュー、インラインレビューコメント、コミット・Push 実行。
- **MCP サーバー**: ユーザー分離された JSON-RPC 2.0 MCP サーバー (`/api/v1/mcp`)。
- **コマンドパレット (`⌘K` / `Ctrl+K`)**: ビュー・タスク・ワークスペースへ即座にジャンプ。

### 2. Vibe Kanban 機能群 (Task & Kanban Management)
- **カンバンボード (Drag & Drop)**: `Backlog` / `Todo` / `In Progress` / `In Review` / `Done` のドラッグ＆ドロップ管理。
- **タスク一覧ビュー**: ステータス・優先度・キーワードによる高速フィルタリング、ステータス変更、ワンクリック起動。
- **Task-to-Agent Attempt 連携**: タスクカードからワンクリックで隔離 Git Worktree を作成してエージェントを実行 (`In Progress` へ自動遷移)、完了時に自動で `In Review` へ遷移。
- **インライン Diff レビュー → エージェントへの直接フィードバック**: Diff 上にファイル・行番号指定でコメントを追加し、「Send Comment(s) to Agent」でそのまま修正指示を送信。

### 3. 頑健なセキュリティ設計
- **ユーザーが証明書を意識しない Post-Quantum 自動 mTLS + HTTPS (NIST FIPS 204 / FIPS 203 Internal PKI)**:
  - サーバー初回起動時に耐量子暗号 **ML-DSA-87 (NIST FIPS 204 Level 5 / CNSA 2.0)** Root CA を自動生成し、AES-256-GCM で暗号化して PostgreSQL へ永続化。
  - UI で発行する 15 分限りのワンタイム登録トークン (`vpe_...`) と **Root CA SHA-256 ピン (`--ca-sha256`)** を含む 1 コマンドで安全にペアリング:
    1. エージェント側で **ML-DSA-65** 秘密鍵をローカル生成 (`0600`、秘密鍵は絶対に外部送信されない)
    2. Root CA フィンガープリントを検証した上で PKCS#10 CSR を送信し、SPIFFE SAN URI (`spiffe://<trust_domain>/users/<user_id>/agents/<agent_id>`) を埋め込んだ短期 ML-DSA-65 X.509 クライアント証明書 (14 日) を自動発行
    3. **ネイティブ Post-Quantum TLS 1.3 mTLS (ML-DSA-87/65 + X25519MLKEM768 ハイブリッド鍵交換)** (`https://agent.vibe-planet.example.com` / Traefik `IngressRouteTCP` TLS Passthrough → `:8443`) で接続。NAT 外など直接到達不能時は専用リレー `https://vibe-planet-agent.example.com` 経由の **ML-DSA-65 X.509 Proof-of-Possession** チャレンジ署名へ自動フォールバック（`https://vibe-planet.example.com` の Web UI・ユーザー API は引き続き Cloudflare Access 等で完全保護）
    4. 有効期限の 2/3 経過で自動ローテーション (UI からの即時ローテーションも可能)
    5. 失効操作で DB の失効フラグ更新と同時にアクティブ WebSocket を即時切断し、以後の TLS ハンドシェイクを拒否
- **認証 (OIDC + Passkey + Cloudflare Access)**:
  - **OIDC**: Authorization Code + PKCE (S256) + State Cookie + Nonce + JWKS 検証 (`go-oidc/v3`)、グループベース RBAC 対応。
  - **パスキー (WebAuthn / FIDO2)**: ユーザー名レス (Discoverable) ログイン、複数デバイス登録、クローン警告検出、署名カウンタ楽観ロック (CAS) 更新。
  - **Cloudflare Access**: 外部公開経路を Cloudflare Tunnel + Cloudflare Access (`originRequest.access.required: true`) で保護し、アプリ側でも `Cf-Access-Jwt-Assertion` JWKS 検証をサポート。
  - **セッション & HTTP 防御**: Argon2id パスワードハッシュ、`__Host-` Secure/HttpOnly/SameSite Cookie、CSRF Origin / `Sec-Fetch-Site` 検証、厳格な CSP / HSTS / `X-Frame-Options: DENY`、レートリミット。
- **3 層の厳格なユーザーアイソレーション**:
  1. **PostgreSQL Row-Level Security (RLS)**: すべてのテナントデータテーブルで `ENABLE` + `FORCE ROW LEVEL SECURITY` を強制し、トランザクション単位で `app.current_user_id` を固定。
  2. **暗号学的エージェント所有権バインディング**: X.509 証明書の SPIFFE URI により `(user_id, agent_id)` を厳格に結び付け、Hub / WebSocket / PTY ストリームを完全に分離。
  3. **エージェント側サンドボックス**: `filepath.EvalSymlinks` + `filepath.Rel` によるシンボリックリンク脱出・パストラバーサル防止、`allowed_roots` 強制、子プロセス環境変数からの機密値サニタイズ。

---

## デプロイ構成 (Kubernetes + Cloudflare Tunnel / Access)

| コンポーネント | 構成例 |
| --- | --- |
| 公開 Web URL | `https://vibe-planet.example.com` (Cloudflare Tunnel + Cloudflare Access) |
| 直接 mTLS エンドポイント | `https://agent.vibe-planet.example.com` (Traefik `IngressRouteTCP` TLS 1.3 Passthrough → `vibe-planet:8443`) |
| Agent リレー URL | `https://vibe-planet-agent.example.com` (PoP フォールバック用) |
| Namespace | `vibe-planet` (`VP_NAMESPACE` で変更可能) |
| データベース | CloudNativePG PostgreSQL 17 (`vibe-planet-db`, TLS `verify-full`, RLS 強制) |
| コンテナレジストリ | `ghcr.io/elda27/vibe-planet:v0.1.27` (GitHub Actions で自動公開) |

### 環境設定ファイル (`deploy.env`) の作成

環境固有のドメイン・メールアドレス・ノード名・イメージ設定は Git 管理外の `deploy/kubernetes/deploy.env` に外出ししています。初回デプロイ前にテンプレートをコピーして編集してください。

```bash
cp deploy/kubernetes/deploy.env.example deploy/kubernetes/deploy.env
$EDITOR deploy/kubernetes/deploy.env
```

### デプロイ

通常は GitHub Actions (`.github/workflows/container.yml`) で `ghcr.io/elda27/vibe-planet` に公開されたイメージをそのままデプロイします。

```bash
# 1. 適用されるマニフェストの確認（任意）
./deploy/kubernetes/deploy.sh --render

# 2. Kubernetes へデプロイ
./deploy/kubernetes/deploy.sh
# イメージタグを一時的に上書きする場合:
# VIBE_PLANET_IMAGE=ghcr.io/elda27/vibe-planet:v0.1.28 ./deploy/kubernetes/deploy.sh

# （任意）プライベートレジストリ向けにローカルから Kaniko ビルド & Push する場合:
# ./deploy/kubernetes/build-kaniko.sh v0.1.27
```

### エージェントの接続 (ゼロフリクション mTLS)

Web UI の **Agents → Connect New Agent** で生成されたコマンドを接続先ホストで実行するだけです（**Linux / macOS** および **Windows (PowerShell)** のワンライナーを切り替え可能）。
生成されるセットアップコマンドには **OS/Arch 自動判定・バイナリ自動ダウンロード・SHA-256 改ざん検証・アトミック配置**（Linux/macOS: `~/.local/bin/vibe-planet-agent`、Windows: `%LOCALAPPDATA%\Programs\vibe-planet\vibe-planet-agent.exe`、`VP_INSTALL_DIR` で配置先変更可）がセットになっており、初回インストールから mTLS 登録・サービス起動まで 1 回のコピペで完了します（既に導入済みの場合はチェックを外して `enroll` のみのコマンドに切り替え可能です）。

```bash
# （手動で個別に実行する場合の例）
vibe-planet-agent enroll \
  --server https://vibe-planet-agent.example.com \
  --mtls-server https://agent.vibe-planet.example.com \
  --ca-sha256 <ROOT_CA_SHA256> \
  --name my-devbox \
  --token vpe_...

# フォアグラウンド実行（非デーモン）
vibe-planet-agent run

# OS サービスとして常駐化（Linux: systemd --user / macOS: launchd / Windows: Task Scheduler）
vibe-planet-agent service install
# 状態確認・停止・アンインストール:
# vibe-planet-agent service status | restart | stop | uninstall

# 設定したカレントディレクトリ (allowed_roots) の変更（稼働中エージェントへ自動反映）
vibe-planet-agent cd /path/to/workspace
# 現在のシェルディレクトリへ変更:
# vibe-planet-agent cd
# 既存ルートを保持しつつ先頭（デフォルト）ディレクトリを追加・切り替え:
# vibe-planet-agent cd --add /path/to/another-repo
```

### エージェントのワンクリック更新 (サーバー配信 & 耐量子署名検証)

サーバーコンテナには `linux/amd64`, `linux/arm64`, `darwin/amd64`, `darwin/arm64`, `windows/amd64`, `windows/arm64` 向けの `vibe-planet-agent` バイナリが同梱 (`/app/agent-binaries`, `VP_AGENT_BIN_DIR` で変更可能) され、内部 Post-Quantum Root CA (`ML-DSA-87`) で署名されたメタデータと共に配信されます。

- **Web UI からのワンクリック更新**: **Agents** 画面の各エージェントカードの **Update** ボタン（またはヘッダーの **Update All** ボタン）をクリックすると、エージェントが mTLS / PoP 経路で最新バイナリを取得し、ML-DSA-87 署名・SHA-256・自己起動テストを検証した上でバイナリを安全に置換し（Windows でも実行中 `.exe` を退避してロールバック可能に置換）、自動再起動・再接続します。
- **CLI からの手動更新**: `vibe-planet-agent update`

### OIDC (Keycloak など) の有効化

`vibe-planet` namespace に `vibe-planet-oidc` Secret を作成して Pod を再起動するだけで OIDC ログインが有効になります（Web UI の Settings 画面からも設定可能です）。

```bash
kubectl -n vibe-planet create secret generic vibe-planet-oidc \
  --from-literal=issuer_url="https://sso.example.com/realms/myrealm" \
  --from-literal=client_id="vibe-planet" \
  --from-literal=client_secret="<CLIENT_SECRET>" \
  --from-literal=display_name="Keycloak SSO"
kubectl -n vibe-planet rollout restart deployment/vibe-planet
```

### エンタープライズ Proxy 対応（外部通信 Proxy / エージェント間 非 Proxy）

Vibe Planet は、サーバー側の外部通信（Web Push 通知・GitHub API・OIDC / Cloudflare Access）と、エージェント ↔ サーバー間通信（Post-Quantum TLS 1.3 mTLS / PoP）のプロキシ経路を明確に分離して運用できます。

- **サーバー側（管理者 Web UI「設定 → プロキシ・通信」または環境変数 / `vibe-planet.json` / K8s Secret）**:
  - 共通モード (`env` / `custom` / `direct`)、`NO_PROXY`（CIDR・ドメインワイルドカード・ホスト:ポート）、Basic 認証（AES-256-GCM 暗号化保存・ログ/API マスク）、および用途別上書き（`web_push` / `github` / `oidc` / `cf_access`）に対応し、設定画面から保存前に疎通テストを実行できます。
  - Kubernetes では任意の `vibe-planet-proxy` Secret を作成して反映できます:
    ```bash
    kubectl -n vibe-planet create secret generic vibe-planet-proxy \
      --from-literal=mode="custom" \
      --from-literal=https_proxy="http://proxy.corp.local:8080" \
      --from-literal=no_proxy="localhost,127.0.0.1,10.0.0.0/8,.corp.local" \
      --from-literal=username="proxy-user" \
      --from-literal=password="<PROXY_PASSWORD>" \
      --from-literal=oidc_mode="direct"
    kubectl -n vibe-planet rollout restart deployment/vibe-planet
    ```
- **エージェント側 (`vibe-planet-agent` / `vibe-planet-cli`)**:
  - エージェント ↔ サーバー間通信は既定で **非 Proxy (`direct`)** のため、ホストに `HTTPS_PROXY` が設定されていても直接 mTLS 通信を妨げません。
  - 外部 Relay のみ Proxy を経由させたい場合は `--proxy-mode relay-only --proxy http://proxy.corp.local:8080`（または `VP_AGENT_PROXY_MODE` / `VP_AGENT_PROXY_URL` / `VP_AGENT_PROXY_USERNAME` / `VP_AGENT_PROXY_PASSWORD`）を指定します。
  - 子プロセス（`claude` / `codex` / `copilot` / `gemini` / `git` / PTY）にはホストの外部 Proxy 環境変数（または `--child-http-proxy` / `--child-https-proxy` / `--child-no-proxy`）を分離して引き継ぎ、`vibe-planet-agent service install` で OS サービス定義 (`0600`) に永続化されます。

### 初期管理者パスワードの確認

```bash
kubectl -n vibe-planet get secret vibe-planet-admin -o jsonpath='{.data.password}' | base64 -d; echo
```
