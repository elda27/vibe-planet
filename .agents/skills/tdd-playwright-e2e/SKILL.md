---
name: tdd-playwright-e2e
description: >-
  Enforces Test-Driven Development (TDD: write failing tests before implementing
  production code) and mandatory Playwright E2E testing whenever UI or frontend
  code is modified. Use this skill whenever implementing features, fixing bugs,
  refactoring behavior, or changing any UI/frontend files.
---

# TDD & Playwright E2E 開発ワークフロー

すべての機能追加・バグ修正・振る舞いの変更において **Test-Driven Development (TDD: テストファースト)** を徹底し、**UI を変更した場合は Playwright による E2E テストの追加・更新および実行を必須化** するための手順です。

## 鉄則 (Non-Negotiable Rules)

1. **テストを先に書く (Test-First / Red → Green → Refactor)**
   - プロダクションコードを新規作成・変更する前に、必ず期待する振る舞いを検証するテストを先に書く。
   - 実装前にテストを実行し、**意図した理由で失敗すること (Red)** を確認してから実装に着手する。
2. **UI 変更時は Playwright E2E テストを必須化**
   - UI に影響するファイル（例: `web/src/pages/**`, `web/src/components/**`, `web/src/App.tsx`, `web/src/index.css`, `web/index.html`, ルーティング・画面状態など）を変更した場合、対応する Playwright E2E テスト (`web/e2e/*.spec.ts`) の新規作成または更新と全件パスを**完了条件**とする。
   - ビルド成功や目視確認だけで UI 変更を完了扱いにしてはならない。
3. **テストのごまかし禁止**
   - `test.skip` / `t.Skip` の放置、アサーションの弱体化、本番ロジックのバイパスによってテストを通さない。

---

## ワークフロー

### Step 1: 変更種別と必要なテストを特定する

作業開始時に変更対象を確認し、書くべきテスト層を決定する。

| 変更対象 | 必須テスト | 実行コマンド例 |
| :--- | :--- | :--- |
| Go バックエンド (`cmd/**`, `internal/**`) | Go ユニット / 結合テスト (`*_test.go`) | `go test -race ./...` |
| フロントエンド純粋ロジック (`web/src/utils/**`, `web/src/api/**`) | ユニットテスト（画面挙動が変わる場合は E2E も追加） | プロジェクトのユニットテストコマンド |
| **UI / フロントエンド画面 (`web/src/**`, `web/index.html`)** | **Playwright E2E テスト (`web/e2e/*.spec.ts`)【必須】** + 必要に応じユニットテスト | `npm --prefix web run test:e2e` |
| バックエンド + UI の横断変更 | Go テスト + **Playwright E2E テスト【必須】** | 上記両方 |

> ドキュメント (`README.md` 等) やコメントのみの編集で振る舞いを変えない場合は新規テスト不要。判断に迷う場合はテストを書く。
>
> **セキュリティ関連の変更時**: API エンドポイント・認証認可・テナント分離・暗号/PKI・DB クエリ・エージェントサンドボックス・UI の XSS/認証制御を変更する場合は、併せて `owasp-security-coverage` スキルを適用し、`docs/security/`（`owasp-top10.md` / `owasp-asvs.md`）の観点確認・テストへの `// @owasp OWASP-Axx-yy, ASVS-Vxx-yy` 付与および自動同期を行う。

### Step 2: Red — 失敗するテストを先に書く

1. 受け入れ条件を整理する（正常系・異常系・境界値・エラー表示）。
2. プロダクションコードを編集する**前**にテストコードを作成する。
   - **Go の場合**: 対象パッケージの `*_test.go` にテーブル駆動テスト等を追加する。
   - **UI 変更の場合**: `web/e2e/<feature>.spec.ts` に Playwright テストを追加・更新する。
     - まだ Playwright が未導入（`web/playwright.config.ts` が存在しない）の場合は、先に [Playwright セットアップ手順](./references/playwright-setup.md) に従って導入する。
     - ロケータは壊れにくいユーザー起点の指定（`getByRole`, `getByLabel`, `getByText`, `getByTestId`）を優先し、CSS クラス名や DOM 階層への依存を避ける。
     - バックエンドに依存せず決定的に検証できる画面テストでは、`page.route('/api/**', ...)` で API レスポンスをモックする。
3. テストを実行し、**未実装・修正前の状態により失敗すること (Red)** を確認する。
   - 構文エラーや環境不備ではなく、アサーション失敗や未定義エラーなど期待通りの失敗理由であることを確認する。

### Step 3: Green — 最小限の実装でテストを通す

1. Step 2 のテストをパスさせるために必要な最小限のプロダクションコードを実装する。
2. 追加・変更したテストを実行し、**パスすること (Green)** を確認する。
3. 関連する既存テストも実行し、リグレッションがないことを確認する。

### Step 4: Refactor — テストを維持したまま整理する

1. 重複の除去、命名改善、責務の分離などリファクタリングを行う。
2. リファクタリング後に再度テストを実行し、全件 Green であることを確認する。

---

## Step 5: 完了前検証チェックリスト (Verification Gate)

タスク完了を報告する前に、該当する検証をすべて実行して成功を確認する。

- [ ] **TDD 遵守**: 実装前にテストを書き、Red → Green を確認した
- [ ] **Go テスト**（Go コード変更時）: `go test -race ./...` が全件パス
- [ ] **フロントエンドビルド**（`web/` 変更時）: `npm --prefix web run build` が成功
- [ ] **Playwright E2E テスト**（**UI 変更時は必須**）: `npm --prefix web run test:e2e`（または `npx --prefix web playwright test`）が全件パス
- [ ] **スキップなし**: 新規・既存テストに意図しない `.skip` / `t.Skip` を残していない
- [ ] **OWASP / ASVS カバレッジ同期**（セキュリティ関連変更・テスト追加時）: `./.agents/skills/owasp-security-coverage/scripts/owasp-cov.sh sync` および `check` がパスし、`docs/security/`（`owasp-top10.md`, `owasp-asvs.md`, `README.md`）が最新状態である

完了報告では、**実行したテストコマンドと結果（Red 確認内容および最終 Green 結果）** を簡潔に明記する。
