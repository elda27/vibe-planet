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
  repo_url: 'https://github.com/acme/web.git',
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

interface MockTask {
  id: string;
  project_id: string;
  title: string;
  description: string;
  status: string;
  priority: string;
  target_provider: string;
  labels: string[];
  position: number;
  github_repo?: string;
  github_issue_number?: number;
  github_issue_url?: string;
  github_issue_state?: string;
  parent_task_id?: string;
  parent_issue_number?: number;
  parent_issue_title?: string;
  parent_issue_url?: string;
  created_at: string;
  updated_at: string;
}

interface MockKanbanWorkspace {
  id: string;
  project_id?: string;
  name: string;
  description: string;
  github_repo?: string;
  filter_cel: string;
  group_by_parent: boolean;
  columns: Array<{ id: string; label: string; hidden?: boolean }>;
  position: number;
  created_at: string;
  updated_at: string;
}

function makeInitialTasks(): MockTask[] {
  return [
    {
      id: 'task-epic-42',
      project_id: 'proj-1',
      title: 'Epic: Auth Redesign',
      description: 'Parent issue tracking all auth tasks',
      status: 'in_progress',
      priority: 'high',
      target_provider: 'agy',
      labels: ['epic', 'area:frontend'],
      position: 0,
      github_repo: 'acme/web',
      github_issue_number: 42,
      github_issue_url: 'https://github.com/acme/web/issues/42',
      github_issue_state: 'open',
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
    },
    {
      id: 'task-child-101',
      project_id: 'proj-1',
      title: 'Fix login button bug',
      description: 'Button overlaps header on small screens',
      status: 'todo',
      priority: 'urgent',
      target_provider: 'agy',
      labels: ['bug', 'area:frontend'],
      position: 0,
      github_repo: 'acme/web',
      github_issue_number: 101,
      github_issue_url: 'https://github.com/acme/web/issues/101',
      github_issue_state: 'open',
      parent_issue_number: 42,
      parent_issue_title: 'Epic: Auth Redesign',
      parent_issue_url: 'https://github.com/acme/web/issues/42',
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
    },
    {
      id: 'task-child-102',
      project_id: 'proj-1',
      title: 'Add Passkey login handler',
      description: 'WebAuthn passkey endpoint',
      status: 'done',
      priority: 'high',
      target_provider: 'claude',
      labels: ['enhancement', 'area:backend'],
      position: 0,
      github_repo: 'acme/web',
      github_issue_number: 102,
      github_issue_url: 'https://github.com/acme/web/issues/102',
      github_issue_state: 'closed',
      parent_issue_number: 42,
      parent_issue_title: 'Epic: Auth Redesign',
      parent_issue_url: 'https://github.com/acme/web/issues/42',
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
    },
    {
      id: 'task-wontfix-103',
      project_id: 'proj-1',
      title: 'Legacy IE11 styling bug',
      description: 'Out of scope browser bug',
      status: 'backlog',
      priority: 'low',
      target_provider: 'shell',
      labels: ['bug', 'area:frontend', 'wontfix'],
      position: 0,
      github_repo: 'acme/web',
      github_issue_number: 103,
      github_issue_url: 'https://github.com/acme/web/issues/103',
      github_issue_state: 'open',
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
    },
  ];
}

function makeInitialWorkspaces(): MockKanbanWorkspace[] {
  return [
    {
      id: 'kw-frontend-bugs',
      project_id: 'proj-1',
      name: 'Frontend Active Bugs',
      description: 'Active frontend bugs excluding wontfix',
      github_repo: 'acme/web',
      filter_cel: '"bug" in labels && "area:frontend" in labels && !("wontfix" in labels)',
      group_by_parent: false,
      columns: [],
      position: 0,
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
    },
  ];
}

async function setupKanbanWorkspaceRoutes(page: Page) {
  const tasks = makeInitialTasks();
  const kanbanWorkspaces = makeInitialWorkspaces();
  const updatedTaskPayloads: Array<{ id: string; body: any }> = [];
  const movedRequests: Array<{ taskId: string; status: string }> = [];
  let kwCounter = 1;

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
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: [mockProject] }) })
  );
  await page.route('**/api/v1/agents/*/models**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ provider: 'agy', models: [] }) })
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
  await page.route('**/api/v1/sessions', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [] }) })
  );
  await page.route('**/api/v1/local-history**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [], errors: [] }) })
  );

  // Kanban Workspaces CRUD
  await page.route('**/api/v1/kanban/workspaces/*', async (route) => {
    const method = route.request().method();
    const id = route.request().url().split('/').pop() || '';
    if (method === 'PUT') {
      const body = route.request().postDataJSON();
      const idx = kanbanWorkspaces.findIndex((w) => w.id === id);
      if (idx >= 0) {
        kanbanWorkspaces[idx] = { ...kanbanWorkspaces[idx], ...body, id };
        await route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify(kanbanWorkspaces[idx]),
        });
        return;
      }
      await route.fulfill({ status: 404, contentType: 'application/json', body: JSON.stringify({ error: 'not found' }) });
      return;
    }
    if (method === 'DELETE') {
      const idx = kanbanWorkspaces.findIndex((w) => w.id === id);
      if (idx >= 0) kanbanWorkspaces.splice(idx, 1);
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ ok: true }) });
      return;
    }
    await route.continue();
  });

  await page.route('**/api/v1/kanban/workspaces', async (route) => {
    if (route.request().method() === 'POST') {
      const body = route.request().postDataJSON();
      const created: MockKanbanWorkspace = {
        id: `kw-created-${++kwCounter}`,
        project_id: body.project_id || '',
        name: body.name,
        description: body.description || '',
        github_repo: body.github_repo || '',
        filter_cel: body.filter_cel || '',
        group_by_parent: Boolean(body.group_by_parent),
        columns: Array.isArray(body.columns) ? body.columns : [],
        position: kanbanWorkspaces.length,
        created_at: '2026-01-02T00:00:00Z',
        updated_at: '2026-01-02T00:00:00Z',
      };
      kanbanWorkspaces.push(created);
      await route.fulfill({ status: 201, contentType: 'application/json', body: JSON.stringify(created) });
      return;
    }
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ workspaces: kanbanWorkspaces }),
    });
  });

  // CEL Auto-Generation endpoint
  await page.route('**/api/v1/kanban/cel/generate', async (route) => {
    const body = route.request().postDataJSON();
    const prompt = String(body.prompt || '');
    let cel = '';
    if (prompt.includes('wontfix') && prompt.includes('bug')) {
      cel = '"bug" in labels && "area:frontend" in labels && !("wontfix" in labels)';
    } else if (prompt.includes('area:')) {
      cel = 'labels.exists(l, l.startsWith("area:"))';
    } else if (prompt.includes('#42')) {
      cel = 'parent_issue == 42';
    } else {
      cel = '"bug" in labels';
    }
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        cel,
        explanation: '自動生成されたCELフィルタ',
        matched_labels: ['bug', 'area:frontend', 'wontfix'],
      }),
    });
  });

  // GitHub Issue Sync endpoint
  await page.route('**/api/v1/kanban/github/sync', async (route) => {
    const syncedTask: MockTask = {
      id: 'task-synced-205',
      project_id: 'proj-1',
      title: 'Sync GitHub sub-issues automatically',
      description: 'Synced from acme/web#205',
      status: 'todo',
      priority: 'high',
      target_provider: 'agy',
      labels: ['github-sync', 'area:backend'],
      position: 1,
      github_repo: 'acme/web',
      github_issue_number: 205,
      github_issue_url: 'https://github.com/acme/web/issues/205',
      github_issue_state: 'open',
      parent_issue_number: 42,
      parent_issue_title: 'Epic: Auth Redesign',
      parent_issue_url: 'https://github.com/acme/web/issues/42',
      created_at: '2026-01-03T00:00:00Z',
      updated_at: '2026-01-03T00:00:00Z',
    };
    if (!tasks.some((t) => t.id === syncedTask.id)) {
      tasks.push(syncedTask);
    }
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        github_repo: 'acme/web',
        imported: 1,
        updated: 0,
        total: 1,
        tasks: [syncedTask],
      }),
    });
  });

  // Tasks endpoints
  await page.route('**/api/v1/tasks/*/attempts', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ attempts: [] }) })
  );

  await page.route('**/api/v1/tasks/*/move', async (route) => {
    const match = route.request().url().match(/\/api\/v1\/tasks\/([^/]+)\/move/);
    const taskId = match?.[1] || '';
    const body = route.request().postDataJSON() as { status: string };
    movedRequests.push({ taskId, status: body.status });
    const target = tasks.find((t) => t.id === taskId);
    if (target) target.status = body.status;
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify(target || { id: taskId, status: body.status }),
    });
  });

  await page.route('**/api/v1/tasks/*', async (route) => {
    const method = route.request().method();
    const url = route.request().url();
    if (url.endsWith('/move') || url.endsWith('/attempts')) {
      await route.fallback();
      return;
    }
    const id = url.split('/').pop() || '';
    if (method === 'PUT') {
      const body = route.request().postDataJSON();
      updatedTaskPayloads.push({ id, body });
      const idx = tasks.findIndex((t) => t.id === id);
      if (idx >= 0) {
        tasks[idx] = { ...tasks[idx], ...body, id };
        await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(tasks[idx]) });
        return;
      }
      await route.fulfill({ status: 404, contentType: 'application/json', body: JSON.stringify({ error: 'not found' }) });
      return;
    }
    if (method === 'DELETE') {
      const idx = tasks.findIndex((t) => t.id === id);
      if (idx >= 0) tasks.splice(idx, 1);
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ ok: true }) });
      return;
    }
    await route.continue();
  });

  await page.route('**/api/v1/tasks', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks }) })
  );

  return { tasks, kanbanWorkspaces, updatedTaskPayloads, movedRequests };
}

test.describe('Kanban Workspaces, CEL Filtering, Editing & Parent Issue Grouping', () => {
  test('switches, creates, edits (with custom columns), and deletes Kanban Workspaces', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await setupKanbanWorkspaceRoutes(page);

    await page.goto('/#kanban');
    await expect(page.getByTestId('kanban-workspace-bar')).toBeVisible();

    // Default All Tasks tab shows all 4 tasks
    await expect(page.getByText('Fix login button bug')).toBeVisible();
    await expect(page.getByText('Legacy IE11 styling bug')).toBeVisible();
    await expect(page.getByText('Add Passkey login handler')).toBeVisible();

    // Switch to saved "Frontend Active Bugs" workspace -> CEL filters out wontfix & backend
    await page.getByTestId('kanban-workspace-tab-kw-frontend-bugs').click();
    await expect(page.getByText('Fix login button bug')).toBeVisible();
    await expect(page.getByText('Legacy IE11 styling bug')).toHaveCount(0);
    await expect(page.getByText('Add Passkey login handler')).toHaveCount(0);

    // Create a new Kanban Workspace with custom column label and CEL filter
    await page.getByTestId('kanban-new-workspace-btn').click();
    await expect(page.getByTestId('kanban-workspace-modal')).toBeVisible();
    await page.getByTestId('workspace-name-input').fill('Backend Sprint');
    await page.getByTestId('workspace-cel-input').fill('"area:backend" in labels');
    await page.getByTestId('workspace-col-label-todo').fill('Ready');
    await page.getByTestId('workspace-col-hidden-backlog').check();
    await page.getByTestId('workspace-save-btn').click();

    await expect(page.getByTestId('kanban-workspace-modal')).toHaveCount(0);
    await expect(page.getByText('Add Passkey login handler')).toBeVisible();
    await expect(page.getByText('Fix login button bug')).toHaveCount(0);
    // Custom column label "Ready" applied & Backlog hidden
    await expect(page.getByTestId('kanban-col-todo')).toContainText('Ready');
    await expect(page.getByTestId('kanban-col-backlog')).toHaveCount(0);

    // Edit active workspace (rename)
    await page.getByTestId('kanban-edit-workspace-btn').click();
    await expect(page.getByTestId('kanban-workspace-modal')).toBeVisible();
    await page.getByTestId('workspace-name-input').fill('Backend Sprint v2');
    await page.getByTestId('workspace-save-btn').click();
    await expect(page.getByTestId('kanban-workspace-bar')).toContainText('Backend Sprint v2');

    // Delete active workspace
    await page.getByTestId('kanban-edit-workspace-btn').click();
    await page.getByTestId('workspace-delete-btn').click();
    await expect(page.getByTestId('kanban-workspace-bar')).not.toContainText('Backend Sprint v2');
  });

  test('filters issues with tag CEL and auto-generates CEL via prompt and tag chips', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await setupKanbanWorkspaceRoutes(page);

    await page.goto('/#kanban');
    await expect(page.getByTestId('kanban-cel-input')).toBeVisible();

    // Direct CEL syntax error feedback
    await page.getByTestId('kanban-cel-input').fill('"bug" in');
    await expect(page.getByTestId('kanban-cel-error')).toBeVisible();

    // Open CEL auto-generator popover/panel
    await page.getByTestId('kanban-cel-autogen-toggle').click();
    await expect(page.getByTestId('kanban-cel-builder')).toBeVisible();

    // Auto-generate from natural language prompt
    await page.getByTestId('cel-autogen-prompt').fill('bug と area:frontend を含み wontfix を除外');
    await page.getByTestId('cel-autogen-run').click();

    await expect(page.getByTestId('kanban-cel-input')).toHaveValue(
      '"bug" in labels && "area:frontend" in labels && !("wontfix" in labels)'
    );
    await expect(page.getByText('Fix login button bug')).toBeVisible();
    await expect(page.getByText('Legacy IE11 styling bug')).toHaveCount(0);
    await expect(page.getByText('Add Passkey login handler')).toHaveCount(0);

    // Interactive tag chip builder: clear, then click "area:backend" chip to include it
    await page.getByTestId('kanban-cel-clear').click();
    await page.getByTestId('cel-tag-chip-area:backend').click();
    await expect(page.getByTestId('kanban-cel-input')).toHaveValue('"area:backend" in labels');
    await expect(page.getByText('Add Passkey login handler')).toBeVisible();
    await expect(page.getByText('Fix login button bug')).toHaveCount(0);
  });

  test('syncs GitHub Issues and displays synced issue metadata', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await setupKanbanWorkspaceRoutes(page);

    await page.goto('/#kanban');
    await page.getByTestId('kanban-github-sync-btn').click();
    await expect(page.getByTestId('github-sync-modal')).toBeVisible();

    await page.getByTestId('github-sync-repo-input').fill('acme/web');
    await page.getByTestId('github-sync-submit').click();

    await expect(page.getByTestId('github-sync-modal')).toHaveCount(0);
    await expect(page.getByText('Sync GitHub sub-issues automatically')).toBeVisible();
    await expect(page.getByText('#205', { exact: true })).toBeVisible();
  });

  test('edits a Kanban task title, description, priority, labels, and parent issue', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    const { updatedTaskPayloads } = await setupKanbanWorkspaceRoutes(page);

    await page.goto('/#kanban');
    await page.getByText('Fix login button bug').click();

    // Enter edit mode inside task drawer
    await page.getByTestId('task-edit-toggle-btn').click();
    await expect(page.getByTestId('task-edit-form')).toBeVisible();

    await page.getByTestId('task-edit-title').fill('Fix mobile login button overflow');
    await page.getByTestId('task-edit-description').fill('Updated reproduction steps and fix plan');
    await page.getByTestId('task-edit-priority').selectOption('medium');
    await page.getByTestId('task-edit-labels').fill('bug, area:frontend, mobile');
    await page.getByTestId('task-edit-save-btn').click();

    await expect.poll(() => updatedTaskPayloads.length).toBe(1);
    expect(updatedTaskPayloads[0].id).toBe('task-child-101');
    expect(updatedTaskPayloads[0].body.title).toBe('Fix mobile login button overflow');
    expect(updatedTaskPayloads[0].body.labels).toEqual(['bug', 'area:frontend', 'mobile']);

    // Board and drawer reflect edited values
    await expect(page.getByRole('heading', { name: 'Fix mobile login button overflow' })).toBeVisible();
    await page.getByTestId('task-drawer-close').click();
    await expect(page.getByText('Fix mobile login button overflow')).toBeVisible();
  });

  test('aggregates and displays tasks by Parent Issue in Kanban swimlanes and Task List', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    const { movedRequests } = await setupKanbanWorkspaceRoutes(page);

    await page.goto('/#kanban');
    await page.getByTestId('kanban-group-by-parent-toggle').click();

    // Parent Issue #42 group appears with aggregated progress (1/2 done = 50%)
    const parentGroup = page.getByTestId('parent-group-gh:acme/web#42');
    await expect(parentGroup).toBeVisible();
    await expect(parentGroup).toContainText('#42');
    await expect(parentGroup).toContainText('Epic: Auth Redesign');
    await expect(parentGroup).toContainText('1/2');
    await expect(parentGroup).toContainText('50%');

    // Standalone group appears for task without parent
    const standaloneGroup = page.getByTestId('parent-group-standalone');
    await expect(standaloneGroup).toBeVisible();
    await expect(standaloneGroup).toContainText('Legacy IE11 styling bug');

    // Collapse & expand parent issue group
    await page.getByTestId('parent-group-toggle-gh:acme/web#42').click();
    await expect(parentGroup.getByText('Fix login button bug')).toHaveCount(0);
    await page.getByTestId('parent-group-toggle-gh:acme/web#42').click();
    await expect(parentGroup.getByText('Fix login button bug')).toBeVisible();

    // Drag child card inside Parent Issue #42 swimlane from Todo -> Done
    const childCard = parentGroup.getByText('Fix login button bug');
    const doneLane = parentGroup.getByTestId('parent-lane-col-done');
    await childCard.dragTo(doneLane);

    await expect.poll(() => movedRequests.length).toBe(1);
    expect(movedRequests[0]).toEqual({ taskId: 'task-child-101', status: 'done' });
    // Progress updates to 2/2 (100%)
    await expect(parentGroup).toContainText('2/2');
    await expect(parentGroup).toContainText('100%');

    // Switch to Task List view while grouped -> parent issue accordion rows visible
    await page.getByRole('button', { name: 'Task List' }).click();
    await expect(page.getByTestId('parent-list-group-gh:acme/web#42')).toBeVisible();
    await expect(page.getByTestId('parent-list-group-gh:acme/web#42')).toContainText('Epic: Auth Redesign');
  });
});
