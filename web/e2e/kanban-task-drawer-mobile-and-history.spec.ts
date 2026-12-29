import { test, expect, Page } from '@playwright/test';

const mockAuthConfig = {
  oidc_enabled: false,
  oidc_display_name: '',
  passkey_enabled: false,
  allow_registration: false,
  cf_access_enabled: false,
  trust_domain: 'vibe-planet.local',
  mtls_public_url: 'https://agent.vibe-planet.local',
  base_url: 'http://127.0.0.1:5173',
};

const mockUser = {
  id: 'user-1',
  username: 'admin',
  email: 'admin@example.com',
  display_name: 'Admin User',
  role: 'admin',
  created_at: '2026-01-01T00:00:00Z',
};

const mockProjects = [
  {
    id: 'proj-1',
    name: 'gh-action',
    repo_path: '/workspace/gh-action',
    repo_url: 'https://github.com/example-org/gh-action.git',
    agent_id: 'agent-1',
    default_provider: 'claude',
    created_at: '2026-01-01T00:00:00Z',
  },
];

const mockAgent = {
  id: 'agent-1',
  name: 'devbox-1',
  hostname: 'devbox-1',
  os: 'linux',
  arch: 'amd64',
  version: '1.0.0',
  providers: ['shell', 'claude', 'codex'],
  allowed_roots: ['/workspace'],
  status: 'online',
  connection_mode: 'mtls',
  created_at: '2026-01-01T00:00:00Z',
};

interface RouteOpts {
  tasks: Array<Record<string, unknown>>;
  taskSessions?: Record<string, Array<Record<string, unknown>>>;
  sessionEvents?: Record<string, Array<Record<string, unknown>>>;
}

async function setupRoutes(page: Page, opts: RouteOpts) {
  await page.route('**/api/v1/auth/config', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(mockAuthConfig) })
  );
  await page.route('**/api/v1/auth/me', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ user: mockUser, has_password: true }),
    })
  );
  await page.routeWebSocket('**/api/v1/ws**', () => {});
  await page.route('**/api/v1/notifications**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ notifications: [], unread_count: 0 }) })
  );
  await page.route('**/api/v1/projects', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: mockProjects }) })
  );
  await page.route('**/api/v1/agents', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ agents: [mockAgent], releases: [] }) })
  );
  await page.route('**/api/v1/agents/*/models**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ models: [] }) })
  );
  await page.route('**/api/v1/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/kanban/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/local-history**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [], errors: [] }) })
  );
  await page.route('**/api/v1/tasks', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: opts.tasks }) })
  );
  await page.route('**/api/v1/tasks/*/attempts', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ attempts: [] }) })
  );
  await page.route('**/api/v1/tasks/*/hook-runs', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ runs: [] }) })
  );
  await page.route('**/api/v1/sessions**', (route) => {
    const url = new URL(route.request().url());
    const taskId = url.searchParams.get('task_id') || '';
    if (taskId) {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ sessions: opts.taskSessions?.[taskId] || [] }),
      });
    }
    return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [] }) });
  });
  await page.route('**/api/v1/sessions/*/events**', (route) => {
    const url = new URL(route.request().url());
    const match = url.pathname.match(/\/api\/v1\/sessions\/([^/]+)\/events/);
    const sid = match?.[1] || '';
    const events = opts.sessionEvents?.[sid] || [];
    return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ events }) });
  });
}

test.describe('Kanban task drawer mobile layout and needs_attention conversation history', () => {
  test('renders task title, badges, and actions without crushing or overlapping on mobile viewport', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    const title = '[Security] gh-action コンテナ・依存関係の脆弱性対応 (uv / pip / Docker ベースイメージ)';
    await setupRoutes(page, {
      tasks: [
        {
          id: 'task-sec-1',
          project_id: 'proj-1',
          title,
          description: 'uv 0.5.0 に既知の脆弱性が検出されたため、ベースイメージと依存関係を更新してください。',
          status: 'needs_attention',
          priority: 'high',
          position: 0,
          labels: ['kind:vuln', 'env:prod'],
          target_provider: 'claude',
          agent_status: 'idle',
          automation_note: '',
          created_at: '2026-12-21T00:00:00Z',
          updated_at: '2026-12-21T00:00:00Z',
        },
      ],
    });

    await page.goto('/#kanban');
    await page.getByText(title).first().click();

    const drawerTitle = page.getByTestId('task-drawer-title');
    await expect(drawerTitle).toBeVisible();

    const titleBox = await drawerTitle.boundingBox();
    expect(titleBox).not.toBeNull();
    // Title must span full readable drawer width on 390px mobile, not crushed to ~40px beside action buttons
    expect(titleBox!.width).toBeGreaterThanOrEqual(280);

    // "要対応" badge inside drawer must stay single-line (not vertically wrapped into 3 lines)
    const drawer = page.getByTestId('task-detail-drawer');
    const needsAttnBadge = drawer.getByText('要対応', { exact: true });
    await expect(needsAttnBadge).toBeVisible();
    const badgeBox = await needsAttnBadge.boundingBox();
    expect(badgeBox).not.toBeNull();
    expect(badgeBox!.height).toBeLessThanOrEqual(32);

    // Priority badge ("high") must NOT overlap with rollback button
    const rollbackBtn = page.getByTestId('task-rollback-handoff-btn');
    const priorityBadge = drawer.getByText('high', { exact: true });
    const rollbackBox = await rollbackBtn.boundingBox();
    const priorityBox = await priorityBadge.boundingBox();
    expect(rollbackBox).not.toBeNull();
    expect(priorityBox).not.toBeNull();
    const overlaps =
      rollbackBox!.x < priorityBox!.x + priorityBox!.width &&
      rollbackBox!.x + rollbackBox!.width > priorityBox!.x &&
      rollbackBox!.y < priorityBox!.y + priorityBox!.height &&
      rollbackBox!.y + rollbackBox!.height > priorityBox!.y;
    expect(overlaps).toBe(false);

    // No horizontal overflow inside the drawer
    const overflow = await drawer.evaluate((el) => el.scrollWidth - el.clientWidth);
    expect(overflow).toBeLessThanOrEqual(2);
  });

  test('displays linked session conversation history even when task has no git workspace', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    const title = '[Security] gh-action 脆弱性チェック';
    await setupRoutes(page, {
      tasks: [
        {
          id: 'task-sec-2',
          project_id: 'proj-1',
          title,
          description: '',
          status: 'needs_attention',
          priority: 'high',
          position: 0,
          labels: ['kind:vuln'],
          target_provider: 'claude',
          active_session_id: 'sess-autopilot-99',
          agent_status: 'completed',
          automation_note: 'Workspace AI が要対応として起票しました',
          created_at: '2026-12-21T00:00:00Z',
          updated_at: '2026-12-21T00:00:00Z',
        },
      ],
      sessionEvents: {
        'sess-autopilot-99': [
          {
            id: 1,
            session_id: 'sess-autopilot-99',
            kind: 'user_prompt',
            payload: { text: '依存関係の脆弱性をスキャンしてください' },
            created_at: '2026-12-21T00:00:01Z',
          },
          {
            id: 2,
            session_id: 'sess-autopilot-99',
            kind: 'assistant_message',
            payload: { text: 'CVE-2026-12345 を uv パッケージで検出しました。破壊的変更を伴うため要対応として起票します。' },
            created_at: '2026-12-21T00:00:05Z',
          },
        ],
      },
    });

    await page.goto('/#kanban');
    await page.getByText(title).first().click();

    const historyPanel = page.getByTestId('task-session-history');
    await expect(historyPanel).toBeVisible();
    await expect(historyPanel).toContainText('CVE-2026-12345 を uv パッケージで検出しました');
  });

  test('shows clear diagnostic guidance when needs_attention task has no automation note or conversation history', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    const title = '[Security] 履歴なし要対応タスク';
    await setupRoutes(page, {
      tasks: [
        {
          id: 'task-sec-empty',
          project_id: 'proj-1',
          title,
          description: '',
          status: 'needs_attention',
          priority: 'high',
          position: 0,
          labels: [],
          target_provider: 'claude',
          agent_status: '',
          automation_note: '',
          created_at: '2026-12-21T00:00:00Z',
          updated_at: '2026-12-21T00:00:00Z',
        },
      ],
    });

    await page.goto('/#kanban');
    await page.getByText(title).first().click();

    const emptyNotice = page.getByTestId('task-needs-attention-empty-history');
    await expect(emptyNotice).toBeVisible();
    await expect(emptyNotice).toContainText('判断メモ・会話履歴が記録されていません');
  });

  test('keeps bottom chat composer pinned flush at the bottom of the drawer when scrolling on mobile', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    const title = '[Security] vswan Kubernetes 基盤の脆弱性・保守期限対応';
    const sid = 'sess-scroll-pin-1';
    const longDescription = Array.from(
      { length: 24 },
      (_, i) => `詳細項目 ${i + 1}: Kubernetes クラスターおよび付随コンポーネントのアップグレード手順と影響範囲の確認`
    ).join('\n');
    const longNote = Array.from(
      { length: 12 },
      (_, i) => `未処理詳細 ${i + 1}: 既存設定ファイルのバージョン確認と移行スケジュールの調整待ち`
    ).join('\n');
    const longReport = Array.from(
      { length: 16 },
      (_, i) => `- 確認ポイント ${i + 1}: roles/k8s-component-${i + 1}/defaults/main.yaml のバージョンが未更新`
    ).join('\n');

    await setupRoutes(page, {
      tasks: [
        {
          id: 'task-scroll-pin-1',
          project_id: 'proj-1',
          title,
          description: longDescription,
          automation_note: longNote,
          status: 'needs_attention',
          priority: 'medium',
          position: 0,
          labels: ['kind:vuln', 'env:prod'],
          target_provider: 'claude',
          active_session_id: sid,
          agent_status: 'completed',
          created_at: '2026-12-28T00:00:00Z',
          updated_at: '2026-12-28T00:00:00Z',
        },
      ],
      sessionEvents: {
        [sid]: [
          {
            id: 1,
            session_id: sid,
            kind: 'assistant_message',
            payload: { text: longReport },
            created_at: '2026-12-28T00:01:00Z',
          },
        ],
      },
    });

    await page.goto('/#kanban');
    await page.getByText(title).first().click();

    const drawer = page.getByTestId('task-detail-drawer');
    const composer = page.getByTestId('task-bottom-overlay-composer');
    await expect(drawer).toBeVisible();
    await expect(composer).toBeVisible();

    // Flush at the bottom of the drawer before scrolling (no gap underneath where content peeks out)
    const drawerBoxBefore = await drawer.boundingBox();
    const composerBoxBefore = await composer.boundingBox();
    expect(drawerBoxBefore).not.toBeNull();
    expect(composerBoxBefore).not.toBeNull();
    expect(Math.abs(composerBoxBefore!.y + composerBoxBefore!.height - (drawerBoxBefore!.y + drawerBoxBefore!.height))).toBeLessThanOrEqual(2);

    // Scroll down inside the drawer's active scroll container
    const scrolledTop = await drawer.evaluate((drawerEl) => {
      const scrollEl =
        drawerEl.querySelector<HTMLElement>('[data-testid="task-detail-drawer-scroll"]') ||
        (drawerEl as HTMLElement);
      scrollEl.scrollTop = 450;
      return scrollEl.scrollTop;
    });
    expect(scrolledTop).toBeGreaterThanOrEqual(300);

    // Composer must remain pinned flush at the bottom of the drawer after scrolling
    const drawerBoxAfter = await drawer.boundingBox();
    const composerBoxAfter = await composer.boundingBox();
    expect(drawerBoxAfter).not.toBeNull();
    expect(composerBoxAfter).not.toBeNull();
    expect(Math.abs(composerBoxAfter!.y + composerBoxAfter!.height - (drawerBoxAfter!.y + drawerBoxAfter!.height))).toBeLessThanOrEqual(2);

    // Minimized expand button must also stay pinned near the bottom while scrolled
    await composer.getByRole('button', { name: '最小化' }).click();
    const expandBtn = page.getByTestId('task-bottom-overlay-expand');
    await expect(expandBtn).toBeVisible();
    const expandBox = await expandBtn.boundingBox();
    expect(expandBox).not.toBeNull();
    expect(expandBox!.y + expandBox!.height).toBeGreaterThanOrEqual(drawerBoxAfter!.y + drawerBoxAfter!.height - 24);
    expect(expandBox!.y + expandBox!.height).toBeLessThanOrEqual(drawerBoxAfter!.y + drawerBoxAfter!.height);

    // Re-expanding returns the composer flush to the bottom
    await expandBtn.click();
    await expect(composer).toBeVisible();
    const composerBoxReopened = await composer.boundingBox();
    expect(composerBoxReopened).not.toBeNull();
    expect(Math.abs(composerBoxReopened!.y + composerBoxReopened!.height - (drawerBoxAfter!.y + drawerBoxAfter!.height))).toBeLessThanOrEqual(2);
  });
});
