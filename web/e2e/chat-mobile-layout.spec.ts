import { expect, Page, test } from '@playwright/test';

const TEST_AGENT = {
  id: 'agent-1',
  name: 'vduck01',
  status: 'online',
  providers: ['agy', 'codex'],
  allowed_roots: ['/home/dev/workspace/vibe-planet'],
  created_at: '2026-12-16T00:00:00Z',
  updated_at: '2026-12-16T00:00:00Z',
};

const SAMPLE_PATCH = [
  'diff --git a/internal/api/notifications_handlers.go b/internal/api/notifications_handlers.go',
  '--- a/internal/api/notifications_handlers.go',
  '+++ b/internal/api/notifications_handlers.go',
  '@@ -1,2 +1,3 @@',
  ' package api',
  '+// Added mobile notification handler',
  ' func init() {}',
].join('\n');

async function setupMobileChatMocks(
  page: Page,
  opts: {
    sessionStatus?: 'running' | 'completed';
    quotaPercent5h?: number;
    quotaPercent7d?: number;
    withReviewChanges?: boolean;
  } = {}
) {
  const {
    sessionStatus = 'completed',
    quotaPercent5h = 70,
    quotaPercent7d = 88,
    withReviewChanges = true,
  } = opts;

  let cancelCalls = 0;

  const session = {
    id: 'sess-mobile-1',
    agent_id: TEST_AGENT.id,
    provider: 'agy',
    model: 'gemini-4-neon',
    reasoning_effort: 'high',
    title: '通知機能の実装',
    status: sessionStatus,
    prompt: '通知機能を実装してください',
    work_dir: '/home/dev/workspace/vibe-planet',
    created_at: '2026-12-16T14:30:00Z',
    updated_at: '2026-12-16T14:55:00Z',
  };

  const events = [
    {
      id: 1,
      session_id: session.id,
      kind: 'user_prompt',
      payload: { text: '通知機能を実装してください' },
      created_at: new Date(Date.now() - 45_000).toISOString(),
    },
    {
      id: 2,
      session_id: session.id,
      kind: 'tool_call',
      payload: {
        tool: 'write_file',
        command: JSON.stringify({
          path: '/home/dev/workspace/vibe-planet/internal/api/notifications_handlers.go',
        }),
      },
      created_at: new Date(Date.now() - 30_000).toISOString(),
    },
    {
      id: 3,
      session_id: session.id,
      kind: 'assistant_message',
      payload: {
        text: '修正後の通知 E2E テストを実行しています。結果が出次第、全スイートの検証に進みます。',
      },
      created_at: new Date(Date.now() - 10_000).toISOString(),
    },
  ];

  await page.route('**/api/v1/auth/config', (route) =>
    route.fulfill({
      json: {
        oidc_enabled: false,
        oidc_display_name: '',
        passkey_enabled: false,
        allow_registration: false,
        cf_access_enabled: false,
        trust_domain: 'vibe-planet.local',
        mtls_public_url: 'https://agent.vibe-planet.local',
        base_url: 'http://127.0.0.1:5173',
      },
    })
  );
  await page.route('**/api/v1/auth/me', (route) =>
    route.fulfill({
      json: {
        user: {
          id: 'u1',
          username: 'dev',
          email: 'dev@example.com',
          display_name: 'Dev User',
          role: 'admin',
          created_at: '2026-01-01T00:00:00Z',
        },
        has_password: true,
      },
    })
  );
  await page.routeWebSocket('**/api/v1/ws**', () => {});
  await page.route('**/api/v1/projects', (route) => route.fulfill({ json: { projects: [] } }));
  await page.route('**/api/v1/agents', (route) => route.fulfill({ json: { agents: [TEST_AGENT] } }));
  await page.route('**/api/v1/workspaces', (route) => route.fulfill({ json: { workspaces: [] } }));
  await page.route('**/api/v1/kanban/workspaces**', (route) =>
    route.fulfill({ json: { workspaces: [] } })
  );
  await page.route('**/api/v1/tasks', (route) => route.fulfill({ json: { tasks: [] } }));
  await page.route('**/api/v1/sessions', (route) => route.fulfill({ json: { sessions: [session] } }));
  await page.route('**/api/v1/local-sessions**', (route) =>
    route.fulfill({ json: { sessions: [], errors: [] } })
  );
  await page.route('**/api/v1/local-history**', (route) =>
    route.fulfill({ json: { sessions: [], errors: [] } })
  );
  await page.route('**/api/v1/sessions/sess-mobile-1/events**', (route) =>
    route.fulfill({ json: { events } })
  );
  await page.route('**/api/v1/sessions/sess-mobile-1/stop', (route) => {
    cancelCalls += 1;
    session.status = 'completed';
    return route.fulfill({ json: { ok: true } });
  });
  await page.route('**/api/v1/settings/user', (route) =>
    route.fulfill({
      json: {
        review: {
          auto_commit_on_apply: false,
          auto_filter_enabled: true,
        },
      },
    })
  );
  await page.route('**/api/v1/notifications**', (route) =>
    route.fulfill({ json: { notifications: [], unread_count: 0 } })
  );
  await page.route('**/api/v1/agents/agent-1/models**', (route) =>
    route.fulfill({
      json: {
        provider: 'agy',
        models: [
          {
            id: 'gemini-4-neon',
            name: 'Gemini 4 Neon',
            is_default: true,
            supported_efforts: ['low', 'medium', 'high', 'xhigh'],
            default_effort: 'high',
          },
        ],
      },
    })
  );
  await page.route('**/api/v1/agents/agent-1/quota**', (route) =>
    route.fulfill({
      json: {
        provider: 'agy',
        available: true,
        source: 'live',
        fetched_at: new Date().toISOString(),
        groups: [
          {
            id: 'gemini',
            name: 'Gemini',
            buckets: [
              {
                name: '5-hour window',
                window: '5h',
                remaining_percent: quotaPercent5h,
                reset_at: new Date(Date.now() + 3600_000).toISOString(),
              },
              {
                name: 'Weekly window',
                window: '7d',
                remaining_percent: quotaPercent7d,
                reset_at: new Date(Date.now() + 86400_000 * 3).toISOString(),
              },
            ],
          },
        ],
      },
    })
  );
  await page.route('**/api/v1/agents/agent-1/git/changes**', (route) =>
    route.fulfill({
      json: withReviewChanges
        ? {
            is_git_repo: true,
            repo_root: '/home/dev/workspace/vibe-planet',
            branch: 'main',
            files: [
              {
                path: 'internal/api/notifications_handlers.go',
                status: 'modified',
                staged: false,
                unstaged: true,
                is_new: false,
                additions: 644,
                deletions: 12,
                patch: SAMPLE_PATCH,
                blocked: false,
              },
              {
                path: 'web/src/components/NotificationCenter.tsx',
                status: 'untracked',
                staged: false,
                unstaged: true,
                is_new: true,
                additions: 210,
                deletions: 0,
                patch: SAMPLE_PATCH,
                blocked: false,
              },
            ],
          }
        : { is_git_repo: true, repo_root: '/home/dev/workspace/vibe-planet', branch: 'main', files: [] },
    })
  );

  return { getCancelCalls: () => cancelCalls };
}

test.describe('Mobile Chat Layout Cleanup', () => {
  test('renders a single unified processing bar with elapsed time and one Stop button while running', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    const { getCancelCalls } = await setupMobileChatMocks(page, { sessionStatus: 'running' });

    await page.goto('/#chat/s/sess-mobile-1');
    await expect(page.getByText('修正後の通知 E2E テストを実行しています')).toBeVisible();

    // Only ONE processing bar and ONE Stop button should appear on screen (no duplicate timeline + sticky banners)
    const processingBar = page.getByTestId('active-processing-bar');
    await expect(processingBar).toBeVisible();
    await expect(processingBar).toContainText('agy が処理中');
    await expect(processingBar).toContainText(/\d+:\d{2}/);

    await expect(page.getByText(/agy が.*処理中/)).toHaveCount(1);
    const stopButtons = page.getByRole('button', { name: '停止' });
    await expect(stopButtons).toHaveCount(1);

    await stopButtons.first().click();
    await expect.poll(() => getCancelCalls()).toBe(1);
  });

  test('keeps edit review collapsed to a 1-line bar on mobile and opens a bottom sheet with readable file paths', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await setupMobileChatMocks(page, { sessionStatus: 'completed', withReviewChanges: true });

    await page.goto('/#chat/s/sess-mobile-1');
    const reviewBar = page.getByTestId('chat-review-panel');
    await expect(reviewBar).toBeVisible();

    // On mobile, edit review must start collapsed as a single compact bar even with touched files
    const toggle = reviewBar.getByTestId('review-panel-toggle');
    await expect(toggle).toHaveAttribute('aria-expanded', 'false');
    const barBox = await reviewBar.boundingBox();
    expect(barBox).not.toBeNull();
    expect(barBox!.height).toBeLessThanOrEqual(48);

    // Sheet must not be open initially
    await expect(page.getByTestId('chat-review-sheet')).toBeHidden();

    // Tapping the bar opens the mobile bottom sheet
    await toggle.click();
    const sheet = page.getByTestId('chat-review-sheet');
    await expect(sheet).toBeVisible();
    await expect(sheet).toHaveAttribute('role', 'dialog');

    // File path should have generous readable width on mobile (not crushed by inline Diff/Apply/Revert buttons)
    const fileRow = sheet.getByTestId('review-file-row-internal/api/notifications_handlers.go');
    await expect(fileRow).toBeVisible();
    const pathBtn = fileRow.getByRole('button', { name: 'internal/api/notifications_handlers.go' });
    const pathBox = await pathBtn.boundingBox();
    expect(pathBox).not.toBeNull();
    expect(pathBox!.width).toBeGreaterThanOrEqual(180);

    // Tapping the file opens the diff modal above the sheet
    await pathBtn.click();
    await expect(page.getByTestId('code-diff-modal')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.getByTestId('code-diff-modal')).toBeHidden();
    // Sheet stays open after closing the diff modal
    await expect(sheet).toBeVisible();

    // Closing the sheet restores the compact collapsed bar
    await sheet.getByRole('button', { name: '編集レビューを閉じる' }).click();
    await expect(sheet).toBeHidden();
    await expect(toggle).toHaveAttribute('aria-expanded', 'false');
  });

  test('uses a compact 1-row auto-growing mobile composer with settings popover and low-quota alert dot', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await setupMobileChatMocks(page, {
      sessionStatus: 'completed',
      quotaPercent5h: 15,
      quotaPercent7d: 82,
      withReviewChanges: false,
    });

    await page.goto('/#chat/s/sess-mobile-1');

    const textarea = page.locator('textarea');
    await expect(textarea).toBeVisible();
    await expect(textarea).toHaveAttribute('rows', '1');

    const initialHeight = (await textarea.boundingBox())!.height;
    await textarea.fill('line 1\nline 2\nline 3\nline 4');
    const grownHeight = (await textarea.boundingBox())!.height;
    expect(grownHeight).toBeGreaterThan(initialHeight + 20);
    await textarea.fill('');
    const shrunkHeight = (await textarea.boundingBox())!.height;
    expect(shrunkHeight).toBeLessThanOrEqual(initialHeight + 4);

    // Toolbar controls sit on a single horizontal row on mobile
    const attachBtn = page.getByTitle('ファイル・画像を添付（貼り付けも可）');
    const settingsToggle = page.getByTestId('composer-settings-toggle');
    const sendBtn = page.getByRole('button', { name: 'Send' });

    const attachBox = (await attachBtn.boundingBox())!;
    const settingsBox = (await settingsToggle.boundingBox())!;
    const sendBox = (await sendBtn.boundingBox())!;

    const attachCenterY = attachBox.y + attachBox.height / 2;
    const settingsCenterY = settingsBox.y + settingsBox.height / 2;
    const sendCenterY = sendBox.y + sendBox.height / 2;
    expect(Math.abs(attachCenterY - settingsCenterY)).toBeLessThanOrEqual(8);
    expect(Math.abs(attachCenterY - sendCenterY)).toBeLessThanOrEqual(8);

    // Low quota (15%) displays the alert dot on the compact settings button
    await expect(page.getByTestId('composer-settings-alert-dot')).toBeVisible();

    // Opening the settings popover reveals Permission mode and Quota details
    await settingsToggle.click();
    const popover = page.getByTestId('composer-settings-popover');
    await expect(popover).toBeVisible();
    await expect(popover.getByLabel('Permission mode')).toBeVisible();
    await expect(popover).toContainText('15%');
    await expect(popover).toContainText('82%');

    // Changing permission mode inside popover persists
    await popover.getByLabel('Permission mode').selectOption('auto');
    await expect(popover.getByLabel('Permission mode')).toHaveValue('auto');

    // Closing popover via Escape
    await page.keyboard.press('Escape');
    await expect(popover).toBeHidden();
  });

  test('preserves desktop inline composer controls and inline review expansion', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await setupMobileChatMocks(page, { sessionStatus: 'completed', withReviewChanges: true });

    await page.goto('/#chat/s/sess-mobile-1');

    // Desktop keeps permission select and quota badge directly visible inline
    await expect(page.getByLabel('Permission mode')).toBeVisible();
    await expect(page.getByLabel('Antigravity (agy) remaining quota')).toBeVisible();
    await expect(page.getByTestId('composer-settings-toggle')).toBeHidden();

    // Desktop still auto-expands inline review panel when idle with touched files
    const reviewPanel = page.getByTestId('chat-review-panel');
    await expect(reviewPanel.getByTestId('review-panel-toggle')).toHaveAttribute('aria-expanded', 'true');
    await expect(reviewPanel.getByTestId('review-file-row-internal/api/notifications_handlers.go')).toBeVisible();
  });
});
