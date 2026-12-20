# Kanban CEL 式リファレンス

Vibe Planet の Kanban Workspace では、**各カラムの条件 (Column CEL)**、**ボード共通フィルタ (Filter CEL)**、および**プロジェクト動的指定 (Project CEL)** に CEL (Common Expression Language) のサブセットを利用できます。式は真偽値 (`true` / `false`) を返す必要があります（最大 2048 文字）。

---

## 1. エージェント自動化・インフラ運用 5 列デフォルトカラムの CEL 式

新規 Kanban Workspace は、**異常・ロールバックを別枠（`needs_attention`）** に分離し、**人の確認・承認・レビュー待ちを 1 列（`in_review`）に集約**する 5 列構成を標準テンプレートとして利用できます。

| カラム | 状態ID | デフォルト CEL（エージェント自動化） |
| --- | --- | --- |
| 異常・未処理 | `needs_attention` | `status == "needs_attention" || needs_attention` |
| 待機中 | `todo` | `status in ["backlog", "todo"] && !needs_attention && agent_status != "waiting_permission"` |
| 作業中 | `in_progress` | `status == "in_progress" && !needs_attention && agent_status != "waiting_permission"` |
| 確認・レビュー待ち | `in_review` | `(status == "in_review" || agent_status == "waiting_permission") && !needs_attention` |
| 完了 | `done` | `status == "done"` |

---

## 2. タスク / カラム CEL フィールド

| フィールド名（別名） | 型 | 説明 |
| --- | --- | --- |
| `status` | `string` | 状態ID（標準: `"backlog"`, `"todo"`, `"in_progress"`, `"needs_attention"`, `"in_review"`, `"done"`, `"cancelled"` および任意のワークフロー状態ID 例: `"plan_review"`, `"applying"`, `"verifying"`） |
| `agent_status` / `session_status` | `string` | エージェント実行状態（`""` / `"idle"`, `"running"`, `"waiting_permission"`, `"completed"`, `"failed"`, `"cancelled"`） |
| `needs_attention` / `is_unhandled` / `is_blocked` | `bool` | エージェントが失敗・中断した異常状態または `needs_attention` 状態なら `true`（完了状態および通常の承認待ち `waiting_permission` では `false`） |
| `waiting_human` / `needs_review` | `bool` | 異常・終端以外で `agent_status == "waiting_permission"` またはレビュー待ち状態（`in_review` / `plan_review` / `verifying` / `triage`）なら `true` |
| `automation_note` / `agent_note` | `string` | エージェントの実行メモ・失敗理由・承認待ち詳細 |
| `has_session` / `has_active_session` | `bool` | エージェントセッションまたはワークスペースが紐づいているか |
| `agent_id` | `string` | 実行対象エージェント ID |
| `labels` / `tags` | `list<string>` | ラベル配列（`in` 演算子は大文字・小文字を区別しません） |
| `priority` | `string` | `"low"`, `"medium"`, `"high"`, `"urgent"` |
| `title` | `string` | タスク / Issue タイトル |
| `description` / `body` | `string` | 説明文 / Issue 本文 |
| `state` | `string` | GitHub Issue の状態 (`"open"`, `"closed"`, `""`) |
| `repo` / `github_repo` | `string` | GitHub リポジトリ (`"owner/repo"`) |
| `issue_number` / `number` | `int` | GitHub Issue 番号（未連携時は `0`） |
| `is_github` | `bool` | GitHub Issue 連携タスクかどうか |
| `parent_issue` / `parent_issue_number` | `int` | 親 Issue 番号（未設定時は `0`） |
| `parent_title` / `parent_issue_title` | `string` | 親 Issue タイトル |
| `has_parent` | `bool` | 親タスクまたは親 Issue の有無 |
| `provider` | `string` | 実行プロバイダ (`"shell"`, `"claude"`, `"codex"`, `"opencode"`, `"agy"`, `"copilot"`) |
| `project_id`, `project_name`, `project_repo_path`, `project_repo_url` | `string` | 所属プロジェクト属性 |
| `project.id`, `project.name`, `project.repo`, `project.repo_path`, `project.repo_url` | `object` | 所属プロジェクトのネスト参照 |

---

## 3. 演算子・関数・メソッド

- 論理演算子: `&&`, `||`, `!`, `(...)`
- 比較演算子: `==`, `!=`, `<`, `<=`, `>`, `>=`
- 包含演算子: `in`（例: `"bug" in labels`, `priority in ["high", "urgent"]`）
- 関数:
  - `size(listOrString)`: 要素数・文字数
  - `has(field)`: フィールドが空でない / 0 でないかを判定
- 文字列メソッド:
  - `.contains("sub")`（大文字・小文字を区別しない部分一致）
  - `.startsWith("prefix")` / `.endsWith("suffix")`
  - `.matches("regex")`
  - `.toLowerCase()`
- リストマクロ:
  - `.exists(x, expr)`（いずれかの要素が条件を満たす）
  - `.all(x, expr)`（すべての要素が条件を満たす）

---

## 4. カラム設定の実践例

```cel
// エージェントが処理できなかった・承認待ちの要対応カラム
status == "needs_attention" || needs_attention

// インフラ運用: Plan確認・承認待ちカラム
status == "plan_review" || agent_status == "waiting_permission"

// 正常にエージェント作業中のタスクのみ
status in ["applying", "in_progress"] && !needs_attention

// 緊急バグ専用カラム
priority == "urgent" && "bug" in labels && status != "done"

// レビュー待ち（ステータスまたはラベル）
status == "in_review" || "needs-review" in labels

// Frontend 未着手タスク（wontfix 除外）
status == "todo" && "area:frontend" in labels && !("wontfix" in labels)

// 特定リポジトリの Open Issue
repo == "acme/web" && state == "open"

// ラベル未付与のトリアージ待ち
status == "backlog" && size(labels) == 0
```

---

## 5. Project CEL フィールド（高度な動的指定）

- `id`, `name`, `description`
- `repo` / `github_repo`（デフォルト remote から抽出された `owner/repo`）
- `repo_url`, `repo_path`, `default_branch`
- `default_provider`, `agent_name`, `import_source`
- `has_repo_url`, `has_agent`
- `project.*` プレフィックスでも参照可能

例: `name.startsWith("acme-") || repo.startsWith("acme/")`
