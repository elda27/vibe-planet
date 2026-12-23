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
    name: 'vibe-planet',
    repo_path: '/workspace/vibe-planet',
    repo_url: 'https://github.com/example-org/vibe-planet.git',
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
  providers: ['shell', 'claude'],
  allowed_roots: ['/workspace'],
  status: 'online',
  connection_mode: 'mtls',
  created_at: '2026-01-01T00:00:00Z',
};

const mockKanbanWorkspaces = [
  {
    id: 'ws-alpha',
    name: 'Alpha Ops',
    description: 'Alpha workspace',
    project_ids: ['proj-1'],
    agent_id: 'agent-1',
    chat_session_id: 'ws-sess-a1',
    allowed_models: [{ agent_id: 'agent-1', provider: 'claude', model: 'claude-sonnet-4' }],
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
  },
  {
    id: 'ws-beta',
    name: 'Beta Ops',
    description: 'Beta workspace',
    project_ids: ['proj-1'],
    agent_id: 'agent-1',
    chat_session_id: 'ws-sess-b1',
    allowed_models: [{ agent_id: 'agent-1', provider: 'claude', model: 'claude-sonnet-4' }],
    created_at: '2026-01-02T00:00:00Z',
    updated_at: '2026-01-02T00:00:00Z',
  },
];

const mockWorkspaces = [
  {
    id: 'worktree-1',
    project_id: 'proj-1',
    agent_id: 'agent-1',
    branch: 'feat/history',
    work_dir: '/workspace/vibe-planet',
    status: 'ready',
    created_at: '2026-01-01T00:00:00Z',
  },
];

const mockSessions = [
  {
    id: 'sess-chat-1',
    agent_id: 'agent-1',
    project_id: 'proj-1',
    workspace_id: 'worktree-1',
    provider: 'claude',
    model: 'claude-sonnet-4',
    title: 'History Chat Session 1',
    status: 'completed',
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:10:00Z',
  },
  {
    id: 'ws-sess-a1',
    agent_id: 'agent-1',
    kanban_workspace_id: 'ws-alpha',
    session_role: 'workspace_chat',
    provider: 'claude',
    model: 'claude-sonnet-4',
    title: 'Alpha Main Thread',
    status: 'completed',
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:10:00Z',
  },
  {
    id: 'ws-sess-a2',
    agent_id: 'agent-1',
    kanban_workspace_id: 'ws-alpha',
    session_role: 'workspace_schedule',
    provider: 'claude',
    model: 'claude-sonnet-4',
    title: 'Alpha Schedule Run',
    status: 'completed',
    created_at: '2026-01-01T01:00:00Z',
    updated_at: '2026-01-01T01:10:00Z',
  },
  {
    id: 'ws-sess-b1',
    agent_id: 'agent-1',
    kanban_workspace_id: 'ws-beta',
    session_role: 'workspace_chat',
    provider: 'claude',
    model: 'claude-sonnet-4',
    title: 'Beta Main Thread',
    status: 'completed',
    created_at: '2026-01-02T00:00:00Z',
    updated_at: '2026-01-02T00:10:00Z',
  },
];

const mockTasks = [
  {
    id: 'task-parent-1',
    project_id: 'proj-1',
    title: 'Parent Task Alpha',
    description: 'Parent task description',
    status: 'todo',
    priority: 'high',
    target_provider: 'claude',
    target_agent_id: 'agent-1',
    labels: ['bug'],
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
  },
  {
    id: 'task-child-2',
    project_id: 'proj-1',
    parent_task_id: 'task-parent-1',
    title: 'Child Task Beta',
    description: 'Child task description',
    status: 'in_progress',
    priority: 'medium',
    target_provider: 'claude',
    target_agent_id: 'agent-1',
    labels: [],
    created_at: '2026-01-02T00:00:00Z',
    updated_at: '2026-01-02T00:00:00Z',
  },
];

async function setupMockApi(page: Page) {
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
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: mockWorkspaces }) })
  );
  await page.route('**/api/v1/workspaces/*/diff**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ diff: '', files: [] }) })
  );
  await page.route('**/api/v1/workspaces/*/files**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ entries: [] }) })
  );
  await page.route('**/api/v1/kanban/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: mockKanbanWorkspaces }) })
  );
  await page.route('**/api/v1/kanban/workspaces/ws-alpha/sessions', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ sessions: mockSessions.filter((s) => s.kanban_workspace_id === 'ws-alpha') }),
    })
  );
  await page.route('**/api/v1/kanban/workspaces/ws-beta/sessions', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ sessions: mockSessions.filter((s) => s.kanban_workspace_id === 'ws-beta') }),
    })
  );
  await page.route('**/api/v1/kanban/workspaces/*/schedule-runs', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ runs: [] }) })
  );
  await page.route('**/api/v1/kanban/workspaces/*/schedules', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ schedules: [] }) })
  );
  await page.route('**/api/v1/local-history**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [], errors: [] }) })
  );
  await page.route('**/api/v1/tasks', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: mockTasks }) })
  );
  await page.route('**/api/v1/tasks/*/attempts', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ attempts: [] }) })
  );
  await page.route('**/api/v1/tasks/*/hook-runs', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ runs: [] }) })
  );
  await page.route('**/api/v1/sessions', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: mockSessions }) })
  );
  await page.route('**/api/v1/sessions/*/events**', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        events: [
          {
            id: 'ev-1',
            session_id: 'ws-sess-a1',
            seq: 1,
            type: 'user_message',
            content: 'Hello from session',
            created_at: '2026-01-01T00:00:00Z',
          },
        ],
      }),
    })
  );
  await page.route('**/api/v1/models/settings**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ providers: {} }) })
  );
  await page.route('**/api/v1/auth/passkeys', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ passkeys: [] }) })
  );
  await page.route('**/api/v1/pats', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tokens: [] }) })
  );
  await page.route('**/api/v1/security/**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({}) })
  );
}

test.describe('Page transition and browser history synchronization', () => {
  test.beforeEach(async ({ page }) => {
    await setupMockApi(page);
  });

  test('Top-level views and Chat conversation switches push history entries and support Back/Forward cleanly', async ({
    page,
  }) => {
    await page.goto('/#chat');
    await expect(page.getByTestId('nav-kanban')).toBeVisible();

    // Chat -> Projects -> Agents -> Kanban -> Chat
    await page.getByTestId('nav-projects').click();
    await expect(page).toHaveURL(/#projects$/);

    await page.getByTestId('nav-agents').click();
    await expect(page).toHaveURL(/#agents$/);

    await page.getByTestId('nav-kanban').click();
    await expect(page).toHaveURL(/#kanban$/);

    // Back through Kanban -> Agents -> Projects -> Chat
    await page.goBack();
    await expect(page).toHaveURL(/#agents$/);
    await page.goBack();
    await expect(page).toHaveURL(/#projects$/);
    await page.goBack();
    await expect(page).toHaveURL(/#chat$/);

    // Forward back to Projects
    await page.goForward();
    await expect(page).toHaveURL(/#projects$/);

    // Legacy #workspace/:wsId/s/:sessId deep link maps to #chat/s/:sessId
    await page.goto('/#workspace/ws-alpha/s/ws-sess-a1');
    await expect(page).toHaveURL(/#chat\/s\/ws-sess-a1$/);
  });

  test('Kanban workspace switching and schedule drawer synchronize with browser history', async ({ page }) => {
    await page.goto('/#chat');
    await page.getByTestId('nav-kanban').click();
    await expect(page).toHaveURL(/#kanban$/);

    // Select Alpha Ops workspace in Kanban
    const tabAll = page.getByTestId('kanban-workspace-tab-all');
    const tabAlpha = page.getByTestId('kanban-workspace-tab-ws-alpha');
    const tabBeta = page.getByTestId('kanban-workspace-tab-ws-beta');
    await expect(tabAlpha).toBeVisible();
    await tabAlpha.click();
    await expect(page).toHaveURL(/#kanban\/w\/ws-alpha$/);

    // Switch to Beta Ops workspace
    await tabBeta.click();
    await expect(page).toHaveURL(/#kanban\/w\/ws-beta$/);

    // Open Schedule Drawer
    await page.getByTestId('kanban-schedules-btn').click();
    await expect(page).toHaveURL(/#kanban\/w\/ws-beta\/schedules$/);
    await expect(page.getByTestId('kanban-schedule-drawer')).toBeVisible();

    // Browser Back closes Schedule Drawer and stays on Beta Ops Kanban
    await page.goBack();
    await expect(page.getByTestId('kanban-schedule-drawer')).toBeHidden();
    await expect(page).toHaveURL(/#kanban\/w\/ws-beta$/);

    // Browser Back returns to Alpha Ops Kanban
    await page.goBack();
    await expect(page).toHaveURL(/#kanban\/w\/ws-alpha$/);

    // Browser Back returns to All Kanban
    await page.goBack();
    await expect(page).toHaveURL(/#kanban$/);
    await expect(tabAll).toBeVisible();

    // Browser Back returns to Chat
    await page.goBack();
    await expect(page).toHaveURL(/#chat$/);
  });

  test('Kanban consecutive task detail transitions close cleanly via close button without reopening previous task', async ({
    page,
  }) => {
    await page.goto('/#chat');
    await page.getByTestId('nav-kanban').click();
    await expect(page).toHaveURL(/#kanban$/);

    // Open first task
    await page.getByText('Parent Task Alpha').click();
    await expect(page.getByTestId('task-detail-drawer')).toBeVisible();
    await expect(page).toHaveURL(/#kanban\/t\/task-parent-1$/);

    // Jump to second task directly via Command Palette while first task detail is open
    await page.keyboard.press('Control+k');
    await page.getByRole('dialog', { name: 'Command Palette' }).getByRole('button', { name: /Child Task Beta/ }).click();
    await expect(page.getByTestId('task-drawer-title')).toHaveText('Child Task Beta');
    await expect(page).toHaveURL(/#kanban\/t\/task-child-2$/);

    // Clicking close button must close the drawer completely (NOT jump back to Parent Task Alpha)
    await page.getByTestId('task-drawer-close').click();
    await expect(page.getByTestId('task-detail-drawer')).toBeHidden();
    await expect(page).toHaveURL(/#kanban$/);

    // Wait briefly for popstate to settle
    await page.waitForTimeout(50);

    // Next browser Back should return directly to #chat
    await page.goBack();
    await expect(page).toHaveURL(/#chat$/);
  });

  test('Settings tabs restore account tab properly on browser Back', async ({ page }) => {
    await page.goto('/#chat');

    // Open Settings via AppBar menu -> #settings (account)
    await page.getByTestId('appbar-more-menu-btn').click();
    await page.getByTestId('appbar-settings-btn').click();
    await expect(page).toHaveURL(/#settings$/);

    // Switch to Security tab -> Models tab
    await page.getByRole('button', { name: /セキュリティ|Security/ }).first().click();
    await expect(page).toHaveURL(/#settings\/security$/);

    await page.getByRole('button', { name: /モデル|Models/ }).first().click();
    await expect(page).toHaveURL(/#settings\/models$/);

    // Back -> Security
    await page.goBack();
    await expect(page).toHaveURL(/#settings\/security$/);

    // Back -> Account (#settings)
    await page.goBack();
    await expect(page).toHaveURL(/#settings$/);
    await expect(page.getByText('プロフィール').first()).toBeVisible();

    // Back -> Chat
    await page.goBack();
    await expect(page).toHaveURL(/#chat$/);
  });

  test('Chat managed subviews (Diff / Files) push history entries and support Back, and deep-link Back button stays in app', async ({
    page,
  }) => {
    // Open deep link directly to a managed session
    await page.goto('/#chat/s/sess-chat-1');
    await expect(page).toHaveURL(/#chat\/s\/sess-chat-1$/);

    // Switch to Diff subview
    await page.getByRole('button', { name: /^Diff$/ }).click();
    await expect(page).toHaveURL(/#chat\/s\/sess-chat-1\/diff$/);

    // Switch to Files subview
    await page.getByRole('button', { name: /^Files$/ }).first().click();
    await expect(page).toHaveURL(/#chat\/s\/sess-chat-1\/files$/);

    // Browser Back -> Diff -> Chat
    await page.goBack();
    await expect(page).toHaveURL(/#chat\/s\/sess-chat-1\/diff$/);

    await page.goBack();
    await expect(page).toHaveURL(/#chat\/s\/sess-chat-1$/);

    // Clicking in-app Back button on deep-linked session should return to #chat instead of leaving the app
    await page.getByTitle('戻る').click();
    await expect(page).toHaveURL(/#chat$/);
  });

  test('Mobile chat history drawer closes on browser Back without leaving current view', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto('/#kanban');
    await expect(page).toHaveURL(/#kanban$/);

    // Navigate to Chat
    await page.getByTestId('nav-chat').click();
    await expect(page).toHaveURL(/#chat$/);

    // Open mobile history drawer
    const toggleBtn = page.getByTestId('history-toggle-button');
    await toggleBtn.click();
    await expect(toggleBtn).toHaveAttribute('aria-expanded', 'true');

    // Browser Back closes only the history drawer and stays on #chat
    await page.goBack();
    await expect(toggleBtn).toHaveAttribute('aria-expanded', 'false');
    await expect(page).toHaveURL(/#chat$/);

    // Next browser Back returns to #kanban
    await page.goBack();
    await expect(page).toHaveURL(/#kanban$/);
  });
});
