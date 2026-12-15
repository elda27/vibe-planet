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

const mockProject = {
  id: 'proj-1',
  name: 'vibe-planet',
  repo_path: '/workspace/vibe-planet',
  repo_url: '',
  agent_id: 'agent-1',
  default_provider: 'agy',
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
  allowed_roots: ['/workspace'],
  status: 'online',
  connection_mode: 'mtls',
  created_at: '2026-01-01T00:00:00Z',
};

function makeInitialTasks() {
  return [
    {
      id: 'task-backlog-1',
      project_id: 'proj-1',
      title: 'Backlog research item',
      description: 'Investigate caching strategy',
      status: 'backlog',
      priority: 'low',
      target_provider: 'agy',
      labels: ['research'],
      position: 0,
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
    },
    {
      id: 'task-todo-1',
      project_id: 'proj-1',
      title: 'Implement collapsible kanban',
      description: 'Allow folding individual columns and all columns',
      status: 'todo',
      priority: 'high',
      target_provider: 'agy',
      labels: ['ui'],
      position: 0,
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
    },
    {
      id: 'task-done-1',
      project_id: 'proj-1',
      title: 'Ship initial release',
      description: 'Done and verified',
      status: 'done',
      priority: 'medium',
      target_provider: 'claude',
      labels: ['release'],
      position: 0,
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
    },
  ];
}

async function setupKanbanRoutes(page: Page) {
  const tasks = makeInitialTasks();
  const movedRequests: Array<{ taskId: string; status: string }> = [];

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
  await page.route('**/api/v1/projects', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ projects: [mockProject] }),
    })
  );
  await page.route('**/api/v1/agents', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ agents: [mockAgent], releases: [] }),
    })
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
  await page.route('**/api/v1/tasks/*/move', async (route) => {
    const url = route.request().url();
    const match = url.match(/\/api\/v1\/tasks\/([^/]+)\/move/);
    const taskId = match?.[1] || '';
    const body = route.request().postDataJSON() as { status: string };
    movedRequests.push({ taskId, status: body.status });
    const target = tasks.find((t) => t.id === taskId);
    if (target) {
      target.status = body.status;
    }
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify(target || { id: taskId, status: body.status }),
    });
  });
  await page.route('**/api/v1/tasks', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks }) })
  );

  return { tasks, movedRequests };
}

test.describe('Collapsible Kanban board', () => {
  test('collapses and expands individual columns on desktop and persists state', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await setupKanbanRoutes(page);

    await page.goto('/#kanban');
    await expect(page.getByTestId('kanban-board')).toBeVisible();
    await expect(page.getByText('Backlog research item')).toBeVisible();

    const backlogCol = page.getByTestId('kanban-col-backlog');
    const todoCol = page.getByTestId('kanban-col-todo');

    const initialBacklogBox = await backlogCol.boundingBox();
    const initialTodoBox = await todoCol.boundingBox();
    expect(initialBacklogBox).not.toBeNull();
    expect(initialTodoBox).not.toBeNull();

    // Collapse Backlog column
    await page.getByTestId('kanban-col-toggle-backlog').click();
    await expect(backlogCol).toHaveAttribute('data-collapsed', 'true');
    await expect(page.getByTestId('kanban-col-body-backlog')).toHaveCount(0);
    await expect(page.getByText('Backlog research item')).toHaveCount(0);

    // Collapsed column shrinks into a narrow vertical strip; expanded column grows
    const collapsedBacklogBox = await backlogCol.boundingBox();
    const expandedTodoBox = await todoCol.boundingBox();
    expect(collapsedBacklogBox!.width).toBeLessThan(80);
    expect(expandedTodoBox!.width).toBeGreaterThan(initialTodoBox!.width);

    // Partial-collapse expand-all button appears
    await expect(page.getByTestId('kanban-expand-all')).toContainText('すべて展開 (1)');

    // Reload page and confirm collapsed state persists via localStorage
    await page.reload();
    await expect(page.getByTestId('kanban-board')).toBeVisible();
    await expect(page.getByTestId('kanban-col-backlog')).toHaveAttribute('data-collapsed', 'true');
    await expect(page.getByTestId('kanban-col-todo')).toHaveAttribute('data-collapsed', 'false');

    // Expand Backlog column again
    await page.getByTestId('kanban-col-toggle-backlog').click();
    await expect(page.getByTestId('kanban-col-backlog')).toHaveAttribute('data-collapsed', 'false');
    await expect(page.getByText('Backlog research item')).toBeVisible();
  });

  test('supports collapse-all and expand-all toolbar buttons', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await setupKanbanRoutes(page);

    await page.goto('/#kanban');
    await expect(page.getByTestId('kanban-board')).toBeVisible();

    // Collapse all columns
    await page.getByTestId('kanban-toggle-all').click();
    for (const colId of ['backlog', 'todo', 'in_progress', 'in_review', 'done']) {
      await expect(page.getByTestId(`kanban-col-${colId}`)).toHaveAttribute('data-collapsed', 'true');
    }
    await expect(page.getByTestId('kanban-toggle-all')).toContainText('すべて展開');

    // Expand all columns
    await page.getByTestId('kanban-toggle-all').click();
    for (const colId of ['backlog', 'todo', 'in_progress', 'in_review', 'done']) {
      await expect(page.getByTestId(`kanban-col-${colId}`)).toHaveAttribute('data-collapsed', 'false');
    }
    await expect(page.getByTestId('kanban-toggle-all')).toContainText('すべて折りたたむ');
  });

  test('allows dropping a dragged task onto a collapsed column', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    const { movedRequests } = await setupKanbanRoutes(page);

    await page.goto('/#kanban');
    await expect(page.getByTestId('kanban-board')).toBeVisible();

    // Collapse Done column
    await page.getByTestId('kanban-col-toggle-done').click();
    const doneCol = page.getByTestId('kanban-col-done');
    await expect(doneCol).toHaveAttribute('data-collapsed', 'true');

    // Drag task from Todo to collapsed Done column
    const todoCard = page.getByText('Implement collapsible kanban');
    await todoCard.dragTo(doneCol);

    await expect.poll(() => movedRequests.length).toBe(1);
    expect(movedRequests[0]).toEqual({ taskId: 'task-todo-1', status: 'done' });
    await expect(page.getByTestId('kanban-col-toggle-done')).toHaveAttribute('aria-label', 'Done を展開 (2件)');
  });

  test('collapses vertically on mobile viewport to save scroll height', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await setupKanbanRoutes(page);

    await page.goto('/#kanban');
    await expect(page.getByTestId('kanban-board')).toBeVisible();

    const todoCol = page.getByTestId('kanban-col-todo');
    const expandedBox = await todoCol.boundingBox();
    expect(expandedBox).not.toBeNull();
    expect(expandedBox!.height).toBeGreaterThan(120);

    await page.getByTestId('kanban-col-toggle-todo').click();
    await expect(todoCol).toHaveAttribute('data-collapsed', 'true');

    const collapsedBox = await todoCol.boundingBox();
    expect(collapsedBox).not.toBeNull();
    expect(collapsedBox!.height).toBeLessThan(60);
  });
});
