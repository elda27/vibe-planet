# Playwright E2E セットアップリファレンス (`web/`)

プロジェクトに Playwright が未導入の場合（`web/playwright.config.ts` が存在しない場合）、以下の手順でセットアップする。

## 1. パッケージとブラウザのインストール

```bash
npm --prefix web install -D @playwright/test
npx --prefix web playwright install chromium
```

> Linux 環境でブラウザ依存ライブラリが不足している場合は `npx --prefix web playwright install-deps chromium`（権限が必要）またはエラーログに従って依存を確認する。

## 2. `web/package.json` にスクリプトを追加

`web/package.json` の `scripts` に以下を追加する:

```json
{
  "scripts": {
    "test:e2e": "playwright test",
    "test:e2e:ui": "playwright test --ui"
  }
}
```

## 3. `web/playwright.config.ts` の作成

Vite 開発サーバー (`http://127.0.0.1:5173`) を自動起動する設定例:

```ts
import { defineConfig, devices } from '@playwright/test'

export default defineConfig({
  testDir: './e2e',
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 2 : 0,
  reporter: [['list'], ['html', { open: 'never' }]],
  use: {
    baseURL: 'http://127.0.0.1:5173',
    trace: 'on-first-retry',
    screenshot: 'only-on-failure',
  },
  projects: [
    {
      name: 'chromium',
      use: { ...devices['Desktop Chrome'] },
    },
  ],
  webServer: {
    command: 'npm run dev -- --host 127.0.0.1 --port 5173',
    url: 'http://127.0.0.1:5173',
    reuseExistingServer: !process.env.CI,
    timeout: 60_000,
  },
})
```

## 4. `.gitignore` への追記

テスト成果物がリポジトリに混入しないよう `.gitignore` に追加する:

```gitignore
/web/test-results/
/web/playwright-report/
/web/blob-report/
```

## 5. E2E テストの書き方テンプレート (`web/e2e/<feature>.spec.ts`)

```ts
import { test, expect } from '@playwright/test'

test.describe('対象画面・機能名', () => {
  test.beforeEach(async ({ page }) => {
    // バックエンド依存を切り離し決定的に検証するための API モック例
    await page.route('**/api/v1/auth/me', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ id: 'u1', username: 'tester', role: 'admin' }),
      })
    })
  })

  test('期待するユーザー操作と画面表示を検証する', async ({ page }) => {
    await page.goto('/')
    await expect(page.getByRole('heading', { name: '対象見出し' })).toBeVisible()
  })
})
```

### テスト作成時のポイント

- **ロケータ優先順位**: `getByRole` > `getByLabel` > `getByPlaceholder` > `getByText` > `getByTestId`（不安定な CSS セレクタや XPath は避ける）。
- **固定 `waitForTimeout` 禁止**: `await expect(locator).toBeVisible()` などの自動待機アサーションを使う。
- **検証範囲**: 変更した UI の正常系（表示・操作・遷移）に加え、バリデーションエラーや API エラー時の挙動も最低 1 ケース含める。
