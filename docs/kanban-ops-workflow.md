# Kanban インフラ運用・ラベル・Workspace スキル自動同期ガイド

Vibe Planet の Kanban Workspace を使って、**アプリ（責務単位）** と **インフラ運用（統合 1 ボード）** を無理なく運用するための標準ガイドです。

---

## 1. Workspace 分割方針

- **アプリ・開発側**: アプリ（責務）単位で Workspace を作成する（例：`vibe-planet`、`app-a` 等）。
- **インフラ運用側**: `kind:vuln` / `kind:change` / `kind:secret` 等で細分化せず **1 つの統合インフラ運用 Workspace** にまとめ、**優先度順（`urgent → high → medium → low`）** の単一キューで最優先業務から処理する。

---

## 2. インフラ運用 5 列構成（異常は別枠・確認待ちは 1 列集約）

| 枠 | 状態 ID | 表示名 | 役割 |
| :--- | :--- | :--- | :--- |
| **異常（別枠）** | `needs_attention` | **異常・ロールバック** | 適用失敗・中断・動作確認での異常検知・切り戻し対応・緊急障害（通常フローと分離して最優先処理） |
| **通常** | `todo` | **待機** | 着手前・メンテ窓待ち・順番待ち |
| **通常** | `in_progress` | **作業中** | Agent / CI による影響調査・`plan`・更新適用・自動チェック実行中 |
| **通常（人ゲート集約）** | `in_review` | **確認・レビュー待ち** | トリアージ・更新前レビュー・Plan 承認・動作確認・不可逆操作承認・`waiting_permission` を 1 列に集約 |
| **終端** | `done` | **完了** | 完了（`outcome:*` ラベルで `fixed` / `rolled-back` / `risk-accepted` / `false-positive` を区別） |

---

## 3. GitHub ラベル規約（細分化はラベル側で表現）

Workspace 設定画面の Checkbox から有効化する名前空間ラベル体系です。単一選択（排他）グループはタスク編集のチップクリックで 1 クリック付け替えができます。

| 名前空間 | 選択方式 | 値例 | 役割 |
| :--- | :--- | :--- | :--- |
| `kind:` | 単一 | `vuln`, `change`, `upgrade`, `secret`, `drift`, `incident`, `backup-dr`, `capacity` | 運用業務の分類 |
| `review:` | 単一 | `triage`, `pre-update`, `plan`, `verify`, `irreversible`, `rollback` | `in_review` 内で何の確認待ちかを識別 |
| `phase:` | 単一 | `investigating`, `applying`, `rollback` | `in_progress` 内で未承認調査中か承認済適用中かを識別 |
| `env:` | 単一 | `dev`, `staging`, `prod`, `shared` | 適用環境（1 カード＝最小ロールバック単位） |
| `severity:` | 単一 | `critical`, `high`, `medium`, `low` | 外因の深刻度（CVSS / SEV。処理順の `priority` とは別軸） |
| `risk:` | 複数 | `breaking`, `downtime`, `data-migration`, `irreversible` | レビュー時に確認すべき危険因子 |
| `route:` | 単一 | `rollback`, `compat-fix`, `followup` | 異常時・別系統タスクの識別 |
| `outcome:` | 単一 | `fixed`, `rolled-back`, `risk-accepted`, `false-positive` | クローズ理由（対応済 vs 切り戻し vs リスク受容を区別） |

### 脆弱性対応フローの当てはめ

1. **ベンチマーク（定常自動）**: カード化しない。異常・検出時から起票。
2. **検出 → トリアージ**: `in_review` + `kind:vuln` + `review:triage`（誤検知除外・リスク受容・優先度決定）。
3. **影響調査**: `in_progress` + `phase:investigating`（破壊的変更・依存関係・切り戻し手順調査）。
4. **更新前レビュー**: `in_review` + `review:pre-update`（Go/No-Go・メンテ窓・切り戻し承認）。
5. **更新適用**: `in_progress` + `phase:applying`（CI / Agent 適用）。
6. **動作確認**: `in_review` + `review:verify`（正常なら `done` + `outcome:fixed`）。
7. **異常 → ロールバック（別系統へ）**: `needs_attention`（異常の別枠）で止血後、タスク詳細の **「ロールバックして別系統起票」** から元カードを `done` + `outcome:rolled-back` で閉じ、アプリ起因なら該当アプリ Project へ `route:compat-fix`、インフラ起因なら運用側へ `route:rollback` / `route:followup` として `parent_task_id` 紐付きで起票する。

---

## 4. リポジトリ単位の Workspace スキル自動コミット同期

Workspace 設定を単一ソース（SSOT）として、配下リポジトリに **ワークスペース名を含むスキル** を自動生成・同期できます。

- **配置パス & スキル名**: `.agents/skills/vp-kanban-<workspace-slug>/SKILL.md`
  - frontmatter `name` に `vp-kanban-<slug>`、`description` と見出しに元の Workspace 名（日本語そのまま）を埋め込むため、1 リポが複数 Workspace（アプリ開発＋インフラ運用）に属しても衝突せず識別できます。
  - 日本語のみの Workspace 名は `vp-kanban-ws-<id先頭8桁>` にフォールバックし、設定画面の **スキル識別名 (`slug`)** 欄で任意名に調整できます。
- **隔離 Worktree による安全な自動コミット**:
  - `git.sync_workspace_skill` RPC が一時隔離 Worktree 上で `.agents/skills/vp-kanban-<slug>/SKILL.md` のみを更新・コミットするため、作業中ブランチの未コミット変更や手書きスキル（`tdd-playwright-e2e` 等）を一切壊しません。
  - 反映方式は `commit`（ローカル `default_branch` へ fast-forward コミットのみ）、`commit_and_push`、`branch_pr`（保護ブランチ向け専用ブランチ＋PR）から選択できます。
  - ワークスペース名 / slug を変更すると、同一 `workspace_id` 管理マーカーを持つ旧ディレクトリを自動リネーム掃除し、対象から外したリポジトリでは管理ディレクトリのみを安全に削除します。
- **MCP 閉ループ**: 生成されたスキルには対象 `kanban_workspace_id`・ラベル規約・`update_task` / `create_task`（`labels`, `parent_task_id` 対応）の操作手順が埋め込まれるため、ローカル CLI・Vibe Planet 経由のいずれからも同じカンバン規約で自律運用できます。

---

## 5. Workspace 定期スケジュール機能（脆弱性調査・ステータス監視・カスタム Cron）

Vibe Planet サーバー内蔵スケジューラにより、特定のエージェント Harness 機能に依存せず **すべての Harness（`claude` / `codex` / `agy` / `opencode` / `copilot` / `shell`）** に対して Workspace 単位の定期タスクを実行できます。

### デフォルトタスクと既存 Workspace への補完

| Workspace プロファイル | デフォルトタスク | 既定スケジュール (JST) | 実行単位 | 新規作成時 | 既存 Workspace 補完時 |
| :--- | :--- | :--- | :--- | :---: | :---: |
| **インフラ運用 (`infra_ops`)** | `default-vuln-scan`（脆弱性調査） | `0 9 * * *`（毎日 09:00） | `per_project` | ON | **OFF** |
| **インフラ運用 (`infra_ops`)** | `default-status-monitor`（ステータス監視） | `0 * * * *`（毎時 00 分） | `workspace` | ON | **OFF** |
| **インフラ運用 (`infra_ops`)** | `default-ops-health-check`（構成ドリフト・証明書期限点検） | `0 10 * * 1`（毎週月曜 10:00） | `per_project` | OFF | **OFF** |
| **障害・トリアージ (`incident_triage`)** | `default-status-monitor`（ステータス・SLA 監視） / `default-vuln-scan`（脆弱性調査） | `*/30 * * * *` / `0 9 * * *` | `workspace` / `per_project` | ON | **OFF** |
| **アプリ開発 (`dev_flow`)** | `default-vuln-scan`（依存脆弱性調査） / `default-status-monitor`（滞留監視） | `0 9 * * 1` / `0 9,15 * * 1-5` | `per_project` / `workspace` | ON | **OFF** |
| **汎用 (`agent_automation`)** | `default-vuln-scan`（脆弱性調査） / `default-status-monitor`（ステータス監視） | `0 9 * * 1` / `0 * * * *` | `per_project` / `workspace` | ON | **OFF** |

- **既存 Workspace への安全な導入**: サーバー起動時および Workspace 一覧取得時に未補完（`schedules_seeded = false`）の既存 Workspace へ用途に応じたデフォルトタスクを **すべてデフォルト OFF (`enabled: false`)** で自動追加します。明示的に削除されたタスクは再追加されず、必要時は UI の「デフォルト補完」から復元できます。
- **UI での即時 ON/OFF 切替・手動実行**: Kanban 画面ツールバーの **スケジュール** ボタン（ドロワー）および **Workspace 編集モーダル** から、各タスクの ON/OFF スイッチ切替・Cron/Harness/プロンプト編集・「今すぐ実行」・実行履歴（`kanban_schedule_runs`、PostgreSQL RLS 分離）の確認を行えます。
- **権限境界**: スケジュールの有効化 (`enabled: true`) および手動実行には `tasks:write` と `workspace:write` の両スコープを要求し、`tasks:write` のみの PAT によるエージェント自動起動への権限昇格を遮断します。
