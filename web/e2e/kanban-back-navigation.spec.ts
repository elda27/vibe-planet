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

const mockTasks = [
  {
    id: 'task-back-1',
    project_id: 'proj-1',
    title: 'Fix Kanban back navigation',
    description: 'Pressing browser Back on task detail should return to Kanban list.',
    status: 'todo',
    priority: 'high',
    target_provider: 'claude',
    target_agent_id: 'agent-1',
    labels: ['bug'],
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
  },
  {
    id: 'task-back-2',
    project_id: 'proj-1',
    title: 'Second Kanban task',
    description: 'Another task on the board.',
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
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/kanban/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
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
  await page.route('**/api/v1/sessions**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [] }) })
  );
  await page.route('**/api/v1/sessions/*/events**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ events: [] }) })
  );
}

test.describe('Kanban detail browser back navigation', () => {
  test.beforeEach(async ({ page }) => {
    await setupMockApi(page);
  });

  test('returns to Kanban list on browser Back from task detail, then to previous view on next Back, and reopens on Forward', async ({
    page,
  }) => {
    await page.goto('/#chat');
    await expect(page.getByRole('button', { name: 'Kanban' })).toBeVisible();

    // Navigate from Chat -> Kanban list
    await page.getByRole('button', { name: 'Kanban' }).click();
    await expect(page).toHaveURL(/#kanban$/);
    await expect(page.getByText('Fix Kanban back navigation')).toBeVisible();

    // Open task detail drawer
    await page.getByText('Fix Kanban back navigation').click();
    await expect(page.getByTestId('task-detail-drawer')).toBeVisible();
    await expect(page.getByTestId('task-drawer-title')).toHaveText('Fix Kanban back navigation');
    await expect(page).toHaveURL(/#kanban\/t\/task-back-1$/);

    // Browser Back should close the detail drawer and stay on Kanban list
    await page.goBack();
    await expect(page.getByTestId('task-detail-drawer')).toBeHidden();
    await expect(page).toHaveURL(/#kanban$/);
    await expect(page.getByText('Fix Kanban back navigation')).toBeVisible();

    // Next Browser Back should return to Chat
    await page.goBack();
    await expect(page).toHaveURL(/#chat$/);

    // Forward -> Kanban list -> Forward -> Task detail drawer reopens
    await page.goForward();
    await expect(page).toHaveURL(/#kanban$/);
    await expect(page.getByTestId('task-detail-drawer')).toBeHidden();

    await page.goForward();
    await expect(page).toHaveURL(/#kanban\/t\/task-back-1$/);
    await expect(page.getByTestId('task-detail-drawer')).toBeVisible();
    await expect(page.getByTestId('task-drawer-title')).toHaveText('Fix Kanban back navigation');
  });

  test('closing task detail via close button cleans history so browser Back returns directly to previous view', async ({
    page,
  }) => {
    await page.goto('/#chat');
    await page.getByRole('button', { name: 'Kanban' }).click();
    await expect(page).toHaveURL(/#kanban$/);

    // Open task detail, then close via X button
    await page.getByText('Fix Kanban back navigation').click();
    await expect(page.getByTestId('task-detail-drawer')).toBeVisible();
    await expect(page).toHaveURL(/#kanban\/t\/task-back-1$/);

    await page.getByTestId('task-drawer-close').click();
    await expect(page.getByTestId('task-detail-drawer')).toBeHidden();
    await expect(page).toHaveURL(/#kanban$/);

    // Wait briefly for any async popstate to settle
    await page.waitForTimeout(50);

    // Browser Back should return directly to #chat without reopening the task detail
    await page.goBack();
    await expect(page).toHaveURL(/#chat$/);
    await expect(page.getByTestId('task-detail-drawer')).toBeHidden();
  });

  test('supports deep link /#kanban/t/:id and closing it stays on #kanban list', async ({ page }) => {
    await page.goto('/#kanban/t/task-back-1');
    await expect(page.getByTestId('task-detail-drawer')).toBeVisible();
    await expect(page.getByTestId('task-drawer-title')).toHaveText('Fix Kanban back navigation');
    await expect(page).toHaveURL(/#kanban\/t\/task-back-1$/);

    await page.getByTestId('task-drawer-close').click();
    await expect(page.getByTestId('task-detail-drawer')).toBeHidden();
    await expect(page).toHaveURL(/#kanban$/);
    await expect(page.getByText('Fix Kanban back navigation')).toBeVisible();
  });

  test('preserves task detail when Command Palette is closed via browser Back, then next Back returns to Kanban list', async ({
    page,
  }) => {
    const paletteInput = page.getByPlaceholder('Jump to view, task, or command...');

    await page.goto('/#kanban');
    await page.getByText('Fix Kanban back navigation').click();
    await expect(page.getByTestId('task-detail-drawer')).toBeVisible();
    await expect(page).toHaveURL(/#kanban\/t\/task-back-1$/);

    // Open Command Palette on top of task detail via keyboard shortcut
    await page.keyboard.press('Control+k');
    await expect(paletteInput).toBeVisible();

    // First Back closes only the Command Palette
    await page.goBack();
    await expect(paletteInput).toBeHidden();
    await expect(page.getByTestId('task-detail-drawer')).toBeVisible();
    await expect(page).toHaveURL(/#kanban\/t\/task-back-1$/);

    // Second Back closes task detail and returns to Kanban list
    await page.goBack();
    await expect(page.getByTestId('task-detail-drawer')).toBeHidden();
    await expect(page).toHaveURL(/#kanban$/);
  });
});
