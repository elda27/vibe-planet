import { expect, Page, test } from '@playwright/test';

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

const mockAgent = {
  id: 'agent-1',
  name: 'devbox-1',
  hostname: 'devbox-1',
  os: 'linux',
  arch: 'amd64',
  version: '1.0.0',
  providers: ['shell', 'agy', 'claude', 'codex'],
  allowed_roots: ['/home/dev/workspace'],
  status: 'online',
  connection_mode: 'mtls',
  created_at: '2026-01-01T00:00:00Z',
};

const mockSessions = [
  {
    id: 'sess-alpha',
    agent_id: 'agent-1',
    provider: 'agy',
    model: 'gemini-4-neon',
    title: 'Alpha Desktop Thread',
    status: 'completed',
    prompt: 'Review desktop layout',
    work_dir: '/home/dev/workspace/alpha',
    created_at: '2026-12-20T09:00:00Z',
    updated_at: '2026-12-20T09:10:00Z',
  },
  {
    id: 'sess-beta',
    agent_id: 'agent-1',
    provider: 'claude',
    model: 'claude-sonnet-4-6',
    title: 'Beta Sidebar Thread',
    status: 'completed',
    prompt: 'Check sidebar persistence',
    work_dir: '/home/dev/workspace/beta',
    created_at: '2026-12-20T08:00:00Z',
    updated_at: '2026-12-20T08:30:00Z',
  },
];

async function setupRoutes(page: Page) {
  await page.route('**/api/v1/auth/config', (route) =>
    route.fulfill({ json: mockAuthConfig })
  );
  await page.route('**/api/v1/auth/me', (route) =>
    route.fulfill({ json: { user: mockUser, has_password: true } })
  );
  await page.routeWebSocket('**/api/v1/ws**', () => {});
  await page.route('**/api/v1/projects', (route) =>
    route.fulfill({ json: { projects: [] } })
  );
  await page.route('**/api/v1/agents', (route) =>
    route.fulfill({ json: { agents: [mockAgent], releases: [] } })
  );
  await page.route('**/api/v1/agents/*/models**', (route) =>
    route.fulfill({
      json: {
        provider: 'agy',
        models: [{ id: 'gemini-4-neon', name: 'Gemini 4 Neon', is_default: true }],
        source: 'live',
      },
    })
  );
  await page.route('**/api/v1/agents/*/quota**', (route) =>
    route.fulfill({ json: { provider: 'agy', available: false, groups: [] } })
  );
  await page.route('**/api/v1/agents/*/commands**', (route) =>
    route.fulfill({ json: { provider: 'agy', commands: [], triggers: ['/', '@'] } })
  );
  await page.route('**/api/v1/agents/*/git/changes**', (route) =>
    route.fulfill({ json: { is_git_repo: true, repo_root: '/home/dev/workspace', branch: 'main', files: [] } })
  );
  await page.route('**/api/v1/agents/*/git/worktrees**', (route) =>
    route.fulfill({ json: { is_git_repo: false, worktrees: [] } })
  );
  await page.route('**/api/v1/settings/user', (route) =>
    route.fulfill({ json: { settings: {} } })
  );
  await page.route('**/api/v1/notifications**', (route) =>
    route.fulfill({ json: { notifications: [], unread_count: 0 } })
  );
  await page.route('**/api/v1/workspaces', (route) =>
    route.fulfill({ json: { workspaces: [] } })
  );
  await page.route('**/api/v1/kanban/workspaces**', (route) =>
    route.fulfill({ json: { workspaces: [] } })
  );
  await page.route('**/api/v1/tasks', (route) =>
    route.fulfill({ json: { tasks: [] } })
  );
  await page.route('**/api/v1/sessions', (route) =>
    route.fulfill({ json: { sessions: mockSessions } })
  );
  await page.route('**/api/v1/local-history**', (route) =>
    route.fulfill({ json: { sessions: [], errors: [] } })
  );
  await page.route('**/api/v1/sessions/sess-alpha/events**', (route) =>
    route.fulfill({
      json: {
        events: [
          {
            id: 1,
            session_id: 'sess-alpha',
            kind: 'assistant_message',
            payload: { text: 'Alpha thread response body' },
            created_at: '2026-12-20T09:10:00Z',
          },
        ],
      },
    })
  );
  await page.route('**/api/v1/sessions/sess-beta/events**', (route) =>
    route.fulfill({
      json: {
        events: [
          {
            id: 1,
            session_id: 'sess-beta',
            kind: 'assistant_message',
            payload: { text: 'Beta thread response body' },
            created_at: '2026-12-20T08:30:00Z',
          },
        ],
      },
    })
  );
}

test.describe('Responsive Chat Conversation History Sidebar', () => {
  test('always displays docked conversation history side-by-side on wide landscape desktop viewports', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await setupRoutes(page);

    await page.goto('/#chat/s/sess-alpha');
    await expect(page.getByText('Alpha thread response body')).toBeVisible();

    // Docked sidebar is immediately visible without clicking the AppBar toggle
    const sidebar = page.getByTestId('chat-history-sidebar');
    const chatSection = page.locator('section');
    await expect(sidebar).toBeVisible();
    await expect(sidebar).toHaveAttribute('data-layout', 'docked');
    await expect(sidebar.getByText('Alpha Desktop Thread')).toBeInViewport();
    await expect(sidebar.getByText('Beta Sidebar Thread')).toBeInViewport();
    await expect(page.getByTestId('chat-history-backdrop')).toHaveCount(0);

    // Sidebar and chat canvas sit side-by-side without overlapping
    const sidebarBox = (await sidebar.boundingBox())!;
    const sectionBox = (await chatSection.boundingBox())!;
    expect(sidebarBox.x).toBe(0);
    expect(sidebarBox.width).toBeGreaterThanOrEqual(260);
    expect(sectionBox.x).toBeGreaterThanOrEqual(sidebarBox.x + sidebarBox.width - 1);
    expect(sectionBox.width).toBeGreaterThanOrEqual(700);

    // Selecting another conversation keeps the docked sidebar visible
    await sidebar.getByRole('button', { name: /Beta Sidebar Thread/ }).click();
    await expect(page.getByText('Beta thread response body')).toBeVisible();
    await expect(sidebar).toBeVisible();
    await expect(sidebar.getByText('Alpha Desktop Thread')).toBeInViewport();

    // Pressing Escape does not close the docked sidebar
    await page.keyboard.press('Escape');
    await expect(sidebar).toBeVisible();

    // Clicking New Chat keeps the docked sidebar visible
    await sidebar.getByRole('button', { name: 'New Chat' }).click();
    await expect(page.getByText('Vibe Planet Agent Chat')).toBeVisible();
    await expect(sidebar).toBeVisible();

    // Navigating away to Kanban and back to Chat preserves the docked sidebar
    await page.getByRole('navigation').getByRole('button', { name: 'Kanban' }).click();
    await expect(page).toHaveURL(/#kanban/);
    await page.getByTestId('history-toggle-button').click();
    await expect(page).toHaveURL(/#chat/);
    await expect(sidebar).toBeVisible();
    await expect(sidebar).toHaveAttribute('data-layout', 'docked');
  });

  test('also docks conversation history on 1024x768 landscape and supports optional collapse/expand', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1024, height: 768 });
    await setupRoutes(page);

    await page.goto('/#chat/s/sess-alpha');
    await expect(page.getByText('Alpha thread response body')).toBeVisible();

    const sidebar = page.getByTestId('chat-history-sidebar');
    const chatSection = page.locator('section');
    await expect(sidebar).toBeVisible();
    await expect(sidebar).toHaveAttribute('data-layout', 'docked');

    const dockedSectionBox = (await chatSection.boundingBox())!;
    expect(dockedSectionBox.x).toBeGreaterThanOrEqual(260);

    // User can optionally collapse the docked sidebar to reclaim full width
    await sidebar.getByRole('button', { name: '会話履歴を折りたたむ' }).click();
    await expect(sidebar).toHaveCount(0);
    const expandedSectionBox = (await chatSection.boundingBox())!;
    expect(expandedSectionBox.x).toBe(0);
    expect(expandedSectionBox.width).toBe(1024);

    // Clicking the AppBar toggle re-opens the docked sidebar
    const toggleBtn = page.getByTestId('history-toggle-button');
    await expect(toggleBtn).toHaveAttribute('aria-expanded', 'false');
    await toggleBtn.click();
    await expect(sidebar).toBeVisible();
    await expect(sidebar).toHaveAttribute('data-layout', 'docked');
    await expect(toggleBtn).toHaveAttribute('aria-expanded', 'true');
  });

  test('keeps slide-over drawer behavior on narrow and portrait viewports (mobile, portrait tablet, portrait wide, mobile landscape)', async ({
    page,
  }) => {
    await setupRoutes(page);

    const nonDesktopViewports = [
      { label: 'mobile portrait', width: 390, height: 844 },
      { label: 'tablet portrait', width: 768, height: 1024 },
      { label: 'large portrait monitor', width: 1080, height: 1920 },
      { label: 'mobile landscape', width: 844, height: 390 },
    ];

    for (const vp of nonDesktopViewports) {
      await page.setViewportSize({ width: vp.width, height: vp.height });
      await page.goto('/#chat/s/sess-alpha');
      await expect(page.getByText('Alpha thread response body')).toBeVisible();

      const sidebar = page.getByTestId('chat-history-sidebar');
      await expect(sidebar, vp.label).toHaveAttribute('data-layout', 'drawer');
      await expect(page.getByTestId('chat-history-backdrop'), vp.label).toHaveCount(0);
      const closedBox = (await sidebar.boundingBox())!;
      expect(closedBox.x + closedBox.width, vp.label).toBeLessThanOrEqual(0);
    }

    // Verify full drawer open -> select -> auto-close & backdrop/Escape behavior on mobile
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto('/#chat/s/sess-alpha');

    const sidebar = page.getByTestId('chat-history-sidebar');
    await page.getByTitle('会話履歴を開く').click();
    await expect(page.getByTestId('chat-history-backdrop')).toBeVisible();
    await expect(sidebar.getByText('Beta Sidebar Thread')).toBeInViewport();

    // Selecting a conversation auto-closes the drawer on narrow screens
    await sidebar.getByRole('button', { name: /Beta Sidebar Thread/ }).click();
    await expect(page.getByText('Beta thread response body')).toBeVisible();
    await expect(page.getByTestId('chat-history-backdrop')).toHaveCount(0);
    await expect.poll(async () => {
      const box = await sidebar.boundingBox();
      return box ? box.x + box.width : -1;
    }).toBeLessThanOrEqual(0);

    // Re-open and close with Escape
    await page.getByTitle('会話履歴を開く').click();
    await expect(page.getByTestId('chat-history-backdrop')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.getByTestId('chat-history-backdrop')).toHaveCount(0);
  });

  test('switches seamlessly between docked sidebar and drawer when viewport resizes across landscape threshold', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await setupRoutes(page);

    await page.goto('/#chat/s/sess-alpha');
    const sidebar = page.getByTestId('chat-history-sidebar');
    await expect(sidebar).toBeVisible();
    await expect(sidebar).toHaveAttribute('data-layout', 'docked');

    // Resize down to portrait tablet -> switches to closed drawer without backdrop
    await page.setViewportSize({ width: 768, height: 1024 });
    await expect(sidebar).toHaveAttribute('data-layout', 'drawer');
    await expect(page.getByTestId('chat-history-backdrop')).toHaveCount(0);
    await expect.poll(async () => {
      const box = await sidebar.boundingBox();
      return box ? box.x + box.width : -1;
    }).toBeLessThanOrEqual(0);

    // Open drawer in portrait mode, then resize back to desktop landscape -> docks and clears backdrop
    await page.getByTitle('会話履歴を開く').click();
    await expect(page.getByTestId('chat-history-backdrop')).toBeVisible();

    await page.setViewportSize({ width: 1280, height: 800 });
    await expect(sidebar).toHaveAttribute('data-layout', 'docked');
    await expect(page.getByTestId('chat-history-backdrop')).toHaveCount(0);
    await expect(sidebar.getByText('Alpha Desktop Thread')).toBeInViewport();
  });
});
