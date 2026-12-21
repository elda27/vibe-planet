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
    repo_url: 'https://github.com/elda27/vibe-planet.git',
    agent_id: 'agent-1',
    default_provider: 'agy',
    created_at: '2026-01-01T00:00:00Z',
  },
  {
    id: 'proj-2',
    name: 'sample-app',
    repo_path: '/workspace/sample-app',
    repo_url: 'https://github.com/example-org/sample-app.git',
    agent_id: 'agent-1',
    default_provider: 'agy',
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
  providers: ['shell', 'agy', 'claude', 'codex'],
  allowed_roots: ['/workspace'],
  status: 'online',
  connection_mode: 'mtls',
  created_at: '2026-01-01T00:00:00Z',
};

async function setupRoutes(page: Page, tasks: Array<Record<string, unknown>> = []) {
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
  await page.route('**/api/v1/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/kanban/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/sessions', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [] }) })
  );
  await page.route('**/api/v1/local-history**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [], errors: [] }) })
  );
  await page.route('**/api/v1/tasks', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks }) })
  );
}

test.describe('Kanban compact header layout', () => {
  test('keeps mobile header uncluttered and reveals board near the top when idle', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await setupRoutes(page, []);

    await page.goto('/#kanban');
    await expect(page.getByTestId('kanban-board')).toBeVisible();

    // Board must appear near the top of the mobile screen (well above the old ~670px stacked clutter)
    const boardBox = await page.getByTestId('kanban-board').boundingBox();
    expect(boardBox).not.toBeNull();
    expect(boardBox!.y).toBeLessThan(220);

    // Secondary/advanced panels are collapsed or hidden when idle
    await expect(page.getByTestId('kanban-filter-panel')).toHaveCount(0);
    await expect(page.getByTestId('kanban-cel-input')).toHaveCount(0);
    await expect(page.getByTestId('kanban-workspace-scope')).toHaveCount(0);
    await expect(page.getByTestId('kanban-automation-summary')).toHaveCount(0);
    await expect(page.getByTestId('kanban-more-menu')).toHaveCount(0);

    // No horizontal overflow on mobile
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
    expect(overflow).toBeLessThanOrEqual(1);
  });

  test('discloses filters, CEL, project scope, and secondary actions cleanly on demand', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await setupRoutes(page, [
      {
        id: 't-1',
        project_id: 'proj-1',
        title: 'Urgent bug fix',
        description: '',
        status: 'todo',
        priority: 'urgent',
        target_provider: 'agy',
        labels: ['bug'],
        position: 0,
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      },
      {
        id: 't-2',
        project_id: 'proj-2',
        title: 'Low priority cleanup',
        description: '',
        status: 'backlog',
        priority: 'low',
        target_provider: 'agy',
        labels: ['chore'],
        position: 0,
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      },
    ]);

    await page.goto('/#kanban');
    await expect(page.getByTestId('kanban-board')).toBeVisible();

    // Open Filter panel
    await page.getByTestId('kanban-filter-toggle').click();
    await expect(page.getByTestId('kanban-filter-panel')).toBeVisible();
    await expect(page.getByTestId('kanban-cel-input')).toBeVisible();
    await expect(page.getByTestId('kanban-workspace-scope')).toBeVisible();
    await expect(page.getByTestId('kanban-workspace-scope')).toContainText('vibe-planet');
    await expect(page.getByTestId('kanban-group-by-parent-toggle')).toBeVisible();

    // Apply a CEL filter and collapse panel -> active filter chip appears and filters board
    await page.getByTestId('kanban-cel-input').fill('"bug" in labels');
    await page.getByTestId('kanban-filter-toggle').click();
    await expect(page.getByTestId('kanban-filter-panel')).toHaveCount(0);
    await expect(page.getByTestId('kanban-active-filters')).toBeVisible();
    await expect(page.getByText('Urgent bug fix')).toBeVisible();
    await expect(page.getByText('Low priority cleanup')).toHaveCount(0);

    // Clear active filter chip in one tap
    await page.getByTestId('kanban-active-filter-cel-clear').click();
    await expect(page.getByText('Low priority cleanup')).toBeVisible();

    // Open overflow menu for secondary actions (GitHub sync, New Project, Import)
    await page.getByTestId('kanban-more-menu-btn').click();
    await expect(page.getByTestId('kanban-more-menu')).toBeVisible();
    await expect(page.getByTestId('kanban-github-sync-btn')).toBeVisible();
    await expect(page.getByTestId('kanban-new-project-btn')).toBeVisible();
    await expect(page.getByTestId('kanban-import-projects-btn')).toBeVisible();

    // Clicking an action opens its modal and closes the menu
    await page.getByTestId('kanban-github-sync-btn').click();
    await expect(page.getByTestId('kanban-more-menu')).toHaveCount(0);
    await expect(page.getByTestId('github-sync-modal')).toBeVisible();
  });

  test('shows slim inline automation summary only when agent activity exists', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await setupRoutes(page, [
      {
        id: 't-run',
        project_id: 'proj-1',
        title: 'Running agent task',
        description: '',
        status: 'in_progress',
        priority: 'high',
        target_provider: 'claude',
        labels: [],
        position: 0,
        agent_status: 'running',
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      },
      {
        id: 't-attn',
        project_id: 'proj-1',
        title: 'Failed task needing attention',
        description: '',
        status: 'needs_attention',
        priority: 'urgent',
        target_provider: 'claude',
        labels: [],
        position: 0,
        agent_status: 'failed',
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      },
    ]);

    await page.goto('/#kanban');
    const summary = page.getByTestId('kanban-automation-summary');
    await expect(summary).toBeVisible();
    await expect(summary).toContainText('作業中');
    await expect(summary).toContainText('未処理・要対応');
    // Zero-count states (レビュー待ち) are omitted from the compact strip
    await expect(summary).not.toContainText('レビュー待ち');

    // Board still starts compactly near top
    const boardBox = await page.getByTestId('kanban-board').boundingBox();
    expect(boardBox).not.toBeNull();
    expect(boardBox!.y).toBeLessThan(260);
  });
});
