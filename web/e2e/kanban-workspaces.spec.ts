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
  active_workspace_id?: string;
  active_session_id?: string;
  agent_status?: string;
  automation_note?: string;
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
  project_ids?: string[];
  project_cel?: string;
  name: string;
  description: string;
  github_repo?: string;
  filter_cel: string;
  group_by_parent: boolean;
  columns: Array<{ id: string; label: string; cel?: string; color?: string; hidden?: boolean }>;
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
        project_ids: Array.isArray(body.project_ids) ? body.project_ids : [],
        project_cel: body.project_cel || '',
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
  await page.route('**/api/v1/tasks/*/hook-runs', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ runs: [] }) })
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

    // Create a new Kanban Workspace using Dev Flow template with custom column label and CEL filter
    await page.getByTestId('kanban-new-workspace-btn').click();
    await expect(page.getByTestId('kanban-workspace-modal')).toBeVisible();
    await page.getByTestId('workspace-name-input').fill('Backend Sprint');
    await page.getByTestId('workspace-advanced-settings-toggle').click();
    await page.getByTestId('workspace-template-dev_flow').click();
    if (!(await page.getByTestId('workspace-cel-input').isVisible())) {
      await page.getByTestId('workspace-toggle-board-cel').click();
    }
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
    await page.getByTestId('kanban-more-menu-btn').click();
    await page.getByTestId('kanban-edit-workspace-btn').click();
    await expect(page.getByTestId('kanban-workspace-modal')).toBeVisible();
    await page.getByTestId('workspace-name-input').fill('Backend Sprint v2');
    await page.getByTestId('workspace-save-btn').click();
    await expect(page.getByTestId('kanban-workspace-bar')).toContainText('Backend Sprint v2');

    // Delete active workspace
    await page.getByTestId('kanban-more-menu-btn').click();
    await page.getByTestId('kanban-edit-workspace-btn').click();
    await page.getByTestId('workspace-delete-btn').click();
    await expect(page.getByTestId('kanban-workspace-bar')).not.toContainText('Backend Sprint v2');
  });

  test('filters issues with tag CEL and auto-generates CEL via prompt and tag chips', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await setupKanbanWorkspaceRoutes(page);

    await page.goto('/#kanban');
    await page.getByTestId('kanban-filter-toggle').click();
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
    await page.getByTestId('kanban-more-menu-btn').click();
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
    await page.getByTestId('kanban-filter-toggle').click();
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

  test('aggregates Kanban by Workspace containing projects defined via Project CEL', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });

    const multiProjects = [
      {
        id: 'proj-acme-web',
        name: 'acme-web',
        description: 'Acme Frontend',
        repo_path: '/workspace/acme/web',
        repo_url: 'https://github.com/acme/web.git',
        default_branch: 'main',
        setup_script: '',
        agent_id: 'agent-1',
        default_provider: 'agy',
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      },
      {
        id: 'proj-acme-api',
        name: 'acme-api',
        description: 'Acme API',
        repo_path: '/workspace/acme/api',
        repo_url: 'https://github.com/acme/api.git',
        default_branch: 'main',
        setup_script: '',
        agent_id: 'agent-1',
        default_provider: 'claude',
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      },
      {
        id: 'proj-internal-ops',
        name: 'internal-ops',
        description: 'Internal Operations',
        repo_path: '/workspace/internal/ops',
        repo_url: 'https://github.com/internal/ops.git',
        default_branch: 'main',
        setup_script: '',
        agent_id: 'agent-1',
        default_provider: 'shell',
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      },
    ];

    const multiTasks: MockTask[] = [
      {
        id: 'task-web-1',
        project_id: 'proj-acme-web',
        title: 'Build checkout page',
        description: 'Frontend task',
        status: 'todo',
        priority: 'high',
        target_provider: 'agy',
        labels: ['frontend'],
        position: 0,
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      },
      {
        id: 'task-api-1',
        project_id: 'proj-acme-api',
        title: 'Add billing webhook',
        description: 'Backend task',
        status: 'in_progress',
        priority: 'urgent',
        target_provider: 'claude',
        labels: ['backend'],
        position: 0,
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      },
      {
        id: 'task-ops-1',
        project_id: 'proj-internal-ops',
        title: 'Rotate backup keys',
        description: 'Ops task',
        status: 'todo',
        priority: 'medium',
        target_provider: 'shell',
        labels: ['ops'],
        position: 0,
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      },
    ];

    const multiWorkspaces: Array<MockKanbanWorkspace & { project_cel?: string }> = [
      {
        id: 'kw-acme-platform',
        project_id: '',
        project_cel: 'name.startsWith("acme-")',
        name: 'Acme Platform',
        description: 'All Acme product repos',
        github_repo: '',
        filter_cel: '',
        group_by_parent: false,
        columns: [],
        position: 0,
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      },
    ];

    const createdWorkspacePayloads: any[] = [];
    const createdTaskPayloads: any[] = [];
    let kwSeq = 1;

    await page.route('**/api/v1/auth/config', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(mockAuthConfig) })
    );
    await page.route('**/api/v1/auth/me', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ user: mockUser, has_password: true }) })
    );
    await page.routeWebSocket('**/api/v1/ws**', () => {});
    await page.route('**/api/v1/projects', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: multiProjects }) })
    );
    await page.route('**/api/v1/agents/*/models**', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ provider: 'claude', models: [] }) })
    );
    await page.route('**/api/v1/agents', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ agents: [mockAgent], releases: [] }) })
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
    await page.route('**/api/v1/kanban/workspaces', async (route) => {
      if (route.request().method() === 'POST') {
        const body = route.request().postDataJSON();
        createdWorkspacePayloads.push(body);
        const created = {
          id: `kw-new-${++kwSeq}`,
          project_id: body.project_id || '',
          project_cel: body.project_cel || '',
          name: body.name,
          description: body.description || '',
          github_repo: body.github_repo || '',
          filter_cel: body.filter_cel || '',
          group_by_parent: Boolean(body.group_by_parent),
          columns: Array.isArray(body.columns) ? body.columns : [],
          position: multiWorkspaces.length,
          created_at: '2026-01-02T00:00:00Z',
          updated_at: '2026-01-02T00:00:00Z',
        };
        multiWorkspaces.push(created);
        await route.fulfill({ status: 201, contentType: 'application/json', body: JSON.stringify(created) });
        return;
      }
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: multiWorkspaces }) });
    });
    await page.route('**/api/v1/tasks', async (route) => {
      if (route.request().method() === 'POST') {
        const body = route.request().postDataJSON();
        createdTaskPayloads.push(body);
        const created: MockTask = {
          id: `task-created-${createdTaskPayloads.length}`,
          project_id: body.project_id,
          title: body.title,
          description: body.description || '',
          status: body.status || 'todo',
          priority: body.priority || 'medium',
          target_provider: body.target_provider || 'shell',
          labels: body.labels || [],
          position: 0,
          created_at: '2026-01-02T00:00:00Z',
          updated_at: '2026-01-02T00:00:00Z',
        };
        multiTasks.push(created);
        await route.fulfill({ status: 201, contentType: 'application/json', body: JSON.stringify(created) });
        return;
      }
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: multiTasks }) });
    });

    await page.goto('/#kanban');
    await expect(page.getByTestId('kanban-workspace-bar')).toBeVisible();

    // Open filter panel to inspect contained workspace projects scope
    await page.getByTestId('kanban-filter-toggle').click();
    await expect(page.getByTestId('kanban-workspace-scope')).toBeVisible();
    await expect(page.getByText('Build checkout page')).toBeVisible();
    await expect(page.getByText('Add billing webhook')).toBeVisible();
    await expect(page.getByText('Rotate backup keys')).toBeVisible();

    // Switch to "Acme Platform" workspace (project_cel: name.startsWith("acme-"))
    await page.getByTestId('kanban-workspace-tab-kw-acme-platform').click();
    await expect(page.getByTestId('kanban-workspace-scope')).toContainText('acme-web');
    await expect(page.getByTestId('kanban-workspace-scope')).toContainText('acme-api');
    await expect(page.getByTestId('kanban-workspace-scope')).not.toContainText('internal-ops');

    // Only tasks from acme-web & acme-api are shown; internal-ops task is excluded
    await expect(page.getByText('Build checkout page')).toBeVisible();
    await expect(page.getByText('Add billing webhook')).toBeVisible();
    await expect(page.getByText('Rotate backup keys')).toHaveCount(0);

    // Create a new task inside the multi-project Workspace -> user can select target project (acme-api)
    await page.getByRole('button', { name: 'New Task' }).click();
    await expect(page.getByTestId('new-task-project-select')).toBeVisible();
    await page.getByTestId('new-task-project-select').selectOption('proj-acme-api');
    await page.getByPlaceholder('Implement feature / fix bug...').fill('Add invoice PDF endpoint');
    await page.getByRole('button', { name: 'Create Task' }).click();
    await expect.poll(() => createdTaskPayloads.length).toBe(1);
    expect(createdTaskPayloads[0].project_id).toBe('proj-acme-api');

    // Create a new Workspace using Project CEL with live preview & validation
    await page.getByTestId('kanban-new-workspace-btn').click();
    await expect(page.getByTestId('kanban-workspace-modal')).toBeVisible();
    await page.getByTestId('workspace-name-input').fill('Ops Only');
    if (!(await page.getByTestId('workspace-project-cel-input').isVisible())) {
      await page.getByTestId('workspace-toggle-project-cel').click();
    }

    // Invalid project CEL shows error and disables save
    await page.getByTestId('workspace-project-cel-input').fill('name ==');
    await expect(page.getByTestId('workspace-project-cel-error')).toBeVisible();
    await expect(page.getByTestId('workspace-save-btn')).toBeDisabled();

    // Valid project CEL previews matched projects live
    await page.getByTestId('workspace-project-cel-input').fill('repo_path.startsWith("/workspace/internal")');
    await expect(page.getByTestId('workspace-project-cel-error')).toHaveCount(0);
    await expect(page.getByTestId('workspace-matched-projects')).toContainText('1 / 3');
    await expect(page.getByTestId('workspace-matched-projects')).toContainText('internal-ops');
    await page.getByTestId('workspace-save-btn').click();

    await expect(page.getByTestId('kanban-workspace-modal')).toHaveCount(0);
    await expect.poll(() => createdWorkspacePayloads.length).toBe(1);
    expect(createdWorkspacePayloads[0].project_cel).toBe('repo_path.startsWith("/workspace/internal")');

    // Newly created Ops Only workspace aggregates only internal-ops tasks
    await expect(page.getByText('Rotate backup keys')).toBeVisible();
    await expect(page.getByText('Build checkout page')).toHaveCount(0);
    await expect(page.getByText('Add billing webhook')).toHaveCount(0);
  });

  test('supports multi-select projects, auto-reads default remotes, per-column CEL, deleting/adding columns, and CEL docs link', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });

    const multiProjects = [
      {
        id: 'proj-planet',
        name: 'vibe-planet',
        description: 'Main server',
        repo_path: '/workspace/vibe-planet',
        repo_url: 'https://github.com/elda27/vibe-planet.git',
        default_branch: 'main',
        setup_script: '',
        agent_id: 'agent-1',
        default_provider: 'agy',
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      },
      {
        id: 'proj-agent',
        name: 'vibe-agent',
        description: 'Agent daemon',
        repo_path: '/workspace/vibe-agent',
        repo_url: '', // Empty initially -> auto-resolved via /api/v1/projects/remotes
        default_branch: 'main',
        setup_script: '',
        agent_id: 'agent-1',
        default_provider: 'claude',
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      },
      {
        id: 'proj-other',
        name: 'other-repo',
        description: 'Unselected',
        repo_path: '/workspace/other-repo',
        repo_url: 'https://github.com/other/repo.git',
        default_branch: 'main',
        setup_script: '',
        agent_id: 'agent-1',
        default_provider: 'shell',
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      },
    ];

    const multiTasks: MockTask[] = [
      {
        id: 't-urgent-bug',
        project_id: 'proj-planet',
        title: 'Critical auth crash',
        description: 'Urgent bug on planet',
        status: 'todo',
        priority: 'urgent',
        target_provider: 'agy',
        labels: ['bug', 'security'],
        position: 0,
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      },
      {
        id: 't-agent-wip',
        project_id: 'proj-agent',
        title: 'Stream PTY resize',
        description: 'Agent feature',
        status: 'in_progress',
        priority: 'medium',
        target_provider: 'claude',
        labels: ['feature'],
        position: 0,
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      },
      {
        id: 't-other-1',
        project_id: 'proj-other',
        title: 'Unrelated other task',
        description: 'Should not appear when unselected',
        status: 'todo',
        priority: 'urgent',
        target_provider: 'shell',
        labels: ['bug'],
        position: 0,
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      },
    ];

    const savedWorkspaces: MockKanbanWorkspace[] = [];
    const createdPayloads: any[] = [];

    await page.route('**/api/v1/auth/config', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(mockAuthConfig) })
    );
    await page.route('**/api/v1/auth/me', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ user: mockUser, has_password: true }) })
    );
    await page.routeWebSocket('**/api/v1/ws**', () => {});
    await page.route('**/api/v1/projects/remotes', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          remotes: {
            'proj-planet': {
              project_id: 'proj-planet',
              project_name: 'vibe-planet',
              remote_name: 'origin',
              repo_url: 'https://github.com/elda27/vibe-planet.git',
              github_repo: 'elda27/vibe-planet',
              source: 'project',
            },
            'proj-agent': {
              project_id: 'proj-agent',
              project_name: 'vibe-agent',
              remote_name: 'origin',
              repo_url: 'git@github.com:elda27/vibe-agent.git',
              github_repo: 'elda27/vibe-agent',
              source: 'git_remote',
            },
          },
        }),
      });
    });
    await page.route('**/api/v1/projects', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: multiProjects }) })
    );
    await page.route('**/api/v1/agents/*/models**', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ provider: 'claude', models: [] }) })
    );
    await page.route('**/api/v1/agents', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ agents: [mockAgent], releases: [] }) })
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
    await page.route('**/api/v1/kanban/workspaces', async (route) => {
      if (route.request().method() === 'POST') {
        const body = route.request().postDataJSON();
        createdPayloads.push(body);
        const created: MockKanbanWorkspace = {
          id: 'kw-vibe-suite',
          project_id: '',
          project_ids: body.project_ids || [],
          project_cel: body.project_cel || '',
          name: body.name,
          description: body.description || '',
          github_repo: body.github_repo || '',
          filter_cel: body.filter_cel || '',
          group_by_parent: Boolean(body.group_by_parent),
          columns: body.columns || [],
          position: 0,
          created_at: '2026-01-02T00:00:00Z',
          updated_at: '2026-01-02T00:00:00Z',
        };
        savedWorkspaces.push(created);
        await route.fulfill({ status: 201, contentType: 'application/json', body: JSON.stringify(created) });
        return;
      }
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: savedWorkspaces }) });
    });
    await page.route('**/api/v1/tasks', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: multiTasks }) })
    );

    await page.goto('/#kanban');
    await page.getByTestId('kanban-new-workspace-btn').click();
    await expect(page.getByTestId('kanban-workspace-modal')).toBeVisible();
    await page.getByTestId('workspace-advanced-settings-toggle').click();

    // 1. Verify CEL docs link exists and points to /docs/cel.html (and loads 200)
    const docsLink = page.getByTestId('cel-docs-link');
    await expect(docsLink).toBeVisible();
    await expect(docsLink).toHaveAttribute('href', '/docs/cel.html');
    const docsResp = await page.request.get('/docs/cel.html');
    expect(docsResp.status()).toBe(200);
    expect(await docsResp.text()).toContain('CEL 式リファレンス');

    // 2. Verify default new workspace uses Agent Automation template (abnormal needs_attention separate + unified in_review human queue)
    await expect(page.getByTestId('workspace-col-cel-todo')).toHaveValue('status in ["backlog", "todo"] && !needs_attention && agent_status != "waiting_permission"');
    await expect(page.getByTestId('workspace-col-cel-in_progress')).toHaveValue('status == "in_progress" && !needs_attention && agent_status != "waiting_permission"');
    await expect(page.getByTestId('workspace-col-cel-needs_attention')).toHaveValue('status == "needs_attention" || needs_attention');
    await expect(page.getByTestId('workspace-col-cel-in_review')).toHaveValue('(status == "in_review" || agent_status == "waiting_permission") && !needs_attention');
    await expect(page.getByTestId('workspace-col-cel-done')).toHaveValue('status == "done"');

    // 3. Multi-select two projects (vibe-planet and vibe-agent)
    await page.getByTestId('workspace-name-input').fill('Vibe Suite');
    await page.getByTestId('workspace-project-checkbox-proj-planet').check();
    await page.getByTestId('workspace-project-checkbox-proj-agent').check();

    // 4. Verify auto-resolved default remotes for both selected projects (and NOT unselected proj-other)
    const remotesBox = page.getByTestId('workspace-auto-remotes');
    await expect(remotesBox).toContainText('elda27/vibe-planet');
    await expect(remotesBox).toContainText('elda27/vibe-agent');
    await expect(remotesBox).not.toContainText('other/repo');

    // 5. Delete unused columns leaving in_progress, then add a first-class state column (editable ID, NOT custom_1)
    await page.getByTestId('workspace-col-delete-todo').click();
    await page.getByTestId('workspace-col-delete-needs_attention').click();
    await page.getByTestId('workspace-col-delete-in_review').click();
    await page.getByTestId('workspace-col-delete-done').click();
    await expect(page.getByTestId('workspace-col-row-todo')).toHaveCount(0);
    await expect(page.getByTestId('workspace-col-row-done')).toHaveCount(0);

    // Add a new state column and verify it is NOT named custom_1 and its state ID is directly editable
    await page.getByTestId('workspace-add-col-btn').click();
    await expect(page.getByTestId('workspace-col-row-custom_1')).toHaveCount(0);
    await page.getByTestId('workspace-col-id-state_1').fill('urgent_bugs');
    await page.getByTestId('workspace-col-label-urgent_bugs').fill('Urgent Bugs');
    await page.getByTestId('workspace-col-cel-urgent_bugs').fill('priority ==');
    await expect(page.getByTestId('workspace-col-cel-error-urgent_bugs')).toBeVisible();
    await expect(page.getByTestId('workspace-save-btn')).toBeDisabled();

    await page.getByTestId('workspace-col-cel-urgent_bugs').fill('priority == "urgent" && "bug" in labels');
    await expect(page.getByTestId('workspace-col-cel-error-urgent_bugs')).toHaveCount(0);
    await expect(page.getByTestId('workspace-save-btn')).toBeEnabled();

    await page.getByTestId('workspace-save-btn').click();
    await expect(page.getByTestId('kanban-workspace-modal')).toHaveCount(0);

    // 6. Verify saved payload
    await expect.poll(() => createdPayloads.length).toBe(1);
    expect(createdPayloads[0].project_ids).toEqual(['proj-planet', 'proj-agent']);
    expect(createdPayloads[0].github_repo).toBe('elda27/vibe-planet');
    expect(createdPayloads[0].columns).toEqual([
      { id: 'in_progress', label: '作業中', cel: 'status == "in_progress" && !needs_attention && agent_status != "waiting_permission"', color: 'indigo', hidden: false },
      { id: 'urgent_bugs', label: 'Urgent Bugs', cel: 'priority == "urgent" && "bug" in labels', color: 'cyan', hidden: false },
    ]);

    // 7. Verify board renders ONLY those 2 columns and routes tasks by each column's CEL
    await expect(page.getByTestId('kanban-col-backlog')).toHaveCount(0);
    await expect(page.getByTestId('kanban-col-done')).toHaveCount(0);
    await expect(page.getByTestId('kanban-col-in_progress')).toContainText('Stream PTY resize');
    await expect(page.getByTestId('kanban-col-urgent_bugs')).toContainText('Urgent Bugs');
    await expect(page.getByTestId('kanban-col-urgent_bugs')).toContainText('Critical auth crash');
    // Unselected project's task must not appear even though it matches urgent + bug
    await expect(page.getByText('Unrelated other task')).toHaveCount(0);
  });

  test('manages agent automation states (running, needs_attention/unhandled, review) and Infra Ops workspace template', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });

    const infraProject = {
      id: 'proj-infra',
      name: 'prod-infra',
      description: 'Terraform & Kubernetes clusters',
      repo_path: '/workspace/prod-infra',
      repo_url: 'https://github.com/acme/prod-infra.git',
      default_branch: 'main',
      setup_script: '',
      agent_id: 'agent-1',
      default_provider: 'claude',
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
    };

    const automationTasks: MockTask[] = [
      {
        id: 't-running',
        project_id: 'proj-infra',
        title: 'Upgrade ingress controller',
        description: 'Rolling update via helm',
        status: 'in_progress',
        priority: 'high',
        target_provider: 'claude',
        labels: ['k8s'],
        position: 0,
        active_session_id: 'sess-run-1',
        agent_status: 'running',
        automation_note: 'Running helm diff',
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      },
      {
        id: 't-unhandled-fail',
        project_id: 'proj-infra',
        title: 'Rotate RDS root certificate',
        description: 'Agent attempted cert rotation',
        status: 'needs_attention',
        priority: 'urgent',
        target_provider: 'claude',
        labels: ['rds', 'security'],
        position: 0,
        active_session_id: 'sess-fail-1',
        agent_status: 'failed',
        automation_note: 'terraform apply failed: maintenance window locked',
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      },
      {
        id: 't-waiting-perm',
        project_id: 'proj-infra',
        title: 'Expand production VPC subnet',
        description: 'Needs human approval before apply',
        status: 'plan_review',
        priority: 'high',
        target_provider: 'claude',
        labels: ['terraform'],
        position: 0,
        active_session_id: 'sess-perm-1',
        agent_status: 'waiting_permission',
        automation_note: 'Approval needed: terraform apply -auto-approve',
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      },
      {
        id: 't-review',
        project_id: 'proj-infra',
        title: 'Tune Prometheus alert rules',
        description: 'Ready for SRE review',
        status: 'in_review',
        priority: 'medium',
        target_provider: 'claude',
        labels: ['monitoring'],
        position: 0,
        agent_status: 'completed',
        automation_note: 'Agent completed attempt and is ready for review',
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      },
    ];

    const savedWorkspaces: MockKanbanWorkspace[] = [];
    const movedRequests: Array<{ taskId: string; status: string }> = [];

    await page.route('**/api/v1/auth/config', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(mockAuthConfig) })
    );
    await page.route('**/api/v1/auth/me', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ user: mockUser, has_password: true }) })
    );
    await page.routeWebSocket('**/api/v1/ws**', () => {});
    await page.route('**/api/v1/projects/remotes', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ remotes: {} }) })
    );
    await page.route('**/api/v1/projects', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: [infraProject] }) })
    );
    await page.route('**/api/v1/agents/*/models**', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ provider: 'claude', models: [] }) })
    );
    await page.route('**/api/v1/agents', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ agents: [mockAgent], releases: [] }) })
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
    await page.route('**/api/v1/tasks/*/attempts', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ attempts: [] }) })
    );
    await page.route('**/api/v1/tasks/*/hook-runs', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ runs: [] }) })
    );
    await page.route('**/api/v1/tasks/*/move', async (route) => {
      const match = route.request().url().match(/\/api\/v1\/tasks\/([^/]+)\/move/);
      const taskId = match?.[1] || '';
      const body = route.request().postDataJSON() as { status: string };
      movedRequests.push({ taskId, status: body.status });
      const target = automationTasks.find((t) => t.id === taskId);
      if (target) target.status = body.status;
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(target) });
    });
    await page.route('**/api/v1/tasks', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: automationTasks }) })
    );
    await page.route('**/api/v1/kanban/workspaces', async (route) => {
      if (route.request().method() === 'POST') {
        const body = route.request().postDataJSON();
        const created: MockKanbanWorkspace = {
          id: 'kw-infra-ops',
          project_id: '',
          project_ids: body.project_ids || [],
          project_cel: body.project_cel || '',
          name: body.name,
          description: body.description || '',
          github_repo: body.github_repo || '',
          filter_cel: body.filter_cel || '',
          group_by_parent: Boolean(body.group_by_parent),
          columns: body.columns || [],
          position: 0,
          created_at: '2026-01-02T00:00:00Z',
          updated_at: '2026-01-02T00:00:00Z',
        };
        savedWorkspaces.push(created);
        await route.fulfill({ status: 201, contentType: 'application/json', body: JSON.stringify(created) });
        return;
      }
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: savedWorkspaces }) });
    });

    await page.goto('/#kanban');

    // 1. Default board shows Automation Summary Strip & separates abnormal/failed (needs_attention) from human review/approval (in_review)
    const summary = page.getByTestId('kanban-automation-summary');
    await expect(summary).toBeVisible();
    await expect(summary).toContainText('作業中');
    await expect(summary).toContainText('未処理・要対応');
    await expect(summary).toContainText('レビュー待ち');

    const needsAttentionCol = page.getByTestId('kanban-col-needs_attention');
    await expect(needsAttentionCol).toBeVisible();
    await expect(needsAttentionCol).toContainText('Rotate RDS root certificate');
    await expect(needsAttentionCol).toContainText('terraform apply failed: maintenance window locked');
    await expect(needsAttentionCol).not.toContainText('Expand production VPC subnet');
    await expect(page.getByTestId('kanban-col-in_review')).toContainText('Expand production VPC subnet');

    // 2. Create an Infra / SRE Ops workspace using the built-in 5-column template (abnormal separate + unified human review)
    await page.getByTestId('kanban-new-workspace-btn').click();
    await expect(page.getByTestId('kanban-workspace-modal')).toBeVisible();
    await page.getByTestId('workspace-name-input').fill('Infra Ops Control');
    await page.getByTestId('workspace-advanced-settings-toggle').click();
    await page.getByTestId('workspace-template-infra_ops').click();

    // Verify Infra Ops template populates the 5 unified columns (needs_attention, todo, in_progress, in_review, done)
    await expect(page.getByTestId('workspace-col-row-needs_attention')).toBeVisible();
    await expect(page.getByTestId('workspace-col-row-todo')).toBeVisible();
    await expect(page.getByTestId('workspace-col-row-in_progress')).toBeVisible();
    await expect(page.getByTestId('workspace-col-row-in_review')).toBeVisible();
    await expect(page.getByTestId('workspace-col-row-done')).toBeVisible();

    await page.getByTestId('workspace-save-btn').click();
    await expect(page.getByTestId('kanban-workspace-modal')).toHaveCount(0);

    // 3. Infra Ops board routes failed tasks into abnormal slot and both waiting_permission & review tasks into unified in_review column
    await expect(page.getByTestId('kanban-col-needs_attention')).toContainText('Rotate RDS root certificate');
    await expect(page.getByTestId('kanban-col-in_progress')).toContainText('Upgrade ingress controller');
    await expect(page.getByTestId('kanban-col-in_review')).toContainText('Expand production VPC subnet');
    await expect(page.getByTestId('kanban-col-in_review')).toContainText('Tune Prometheus alert rules');

    // 4. Dragging a card onto the unified human review column moves it to status="in_review"
    const runningCard = page.getByTestId('kanban-col-in_progress').getByText('Upgrade ingress controller');
    await runningCard.dragTo(page.getByTestId('kanban-col-in_review'));
    await expect.poll(() => movedRequests.length).toBe(1);
    expect(movedRequests[0]).toEqual({ taskId: 't-running', status: 'in_review' });

    // 5. Task drawer status selector includes the active Infra Ops 5-column states
    await page.getByText('Rotate RDS root certificate').click();
    const drawerStatusSelect = page.getByTestId('task-drawer-status-select');
    await expect(drawerStatusSelect).toBeVisible();
    await expect(drawerStatusSelect.locator('option[value="needs_attention"]')).toHaveCount(1);
    await expect(drawerStatusSelect.locator('option[value="in_review"]')).toHaveCount(1);
  });

  test('configures per-column hooks (auto review), shows column hook badge on board, and displays hook run history in task drawer', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });

    const tasks: MockTask[] = [
      {
        id: 't-review-hook-1',
        project_id: 'proj-1',
        title: 'Add mTLS cert rotation',
        description: 'Implement automatic cert renewal',
        status: 'in_review',
        priority: 'high',
        target_provider: 'claude',
        labels: ['security', 'needs-review'],
        position: 0,
        active_session_id: 'sess-review-99',
        agent_status: 'completed',
        automation_note: '自動レビュー完了',
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      },
    ];

    const savedWorkspaces: any[] = [];
    const createdPayloads: any[] = [];

    await page.route('**/api/v1/auth/config', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(mockAuthConfig) })
    );
    await page.route('**/api/v1/auth/me', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ user: mockUser, has_password: true }) })
    );
    await page.routeWebSocket('**/api/v1/ws**', () => {});
    await page.route('**/api/v1/projects/remotes', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ remotes: {} }) })
    );
    await page.route('**/api/v1/projects', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: [mockProject] }) })
    );
    await page.route('**/api/v1/agents/*/models**', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ provider: 'codex', models: [] }) })
    );
    await page.route('**/api/v1/agents', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ agents: [mockAgent], releases: [] }) })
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
    await page.route('**/api/v1/tasks/*/attempts', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ attempts: [] }) })
    );
    await page.route('**/api/v1/tasks/*/hook-runs', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          runs: [
            {
              id: 'run-1',
              workspace_id: 'kw-hook-board',
              workspace_name: 'Auto Review Board',
              column_id: 'in_review',
              column_label: 'レビュー待ち',
              hook_id: 'hook_1',
              hook_name: '自動コードレビュー',
              task_id: 't-review-hook-1',
              action: 'launch_review',
              status: 'succeeded',
              session_id: 'sess-review-99',
              summary: 'Provider codex でセッションを起動しました',
              created_at: '2026-01-02T10:00:00Z',
            },
          ],
        }),
      })
    );
    await page.route('**/api/v1/tasks', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks }) })
    );
    await page.route('**/api/v1/kanban/workspaces', async (route) => {
      if (route.request().method() === 'POST') {
        const body = route.request().postDataJSON();
        createdPayloads.push(body);
        const created = {
          id: 'kw-hook-board',
          project_id: '',
          project_ids: body.project_ids || [],
          project_cel: body.project_cel || '',
          name: body.name,
          description: body.description || '',
          github_repo: body.github_repo || '',
          filter_cel: body.filter_cel || '',
          group_by_parent: Boolean(body.group_by_parent),
          columns: body.columns || [],
          position: 0,
          created_at: '2026-01-02T00:00:00Z',
          updated_at: '2026-01-02T00:00:00Z',
        };
        savedWorkspaces.push(created);
        await route.fulfill({ status: 201, contentType: 'application/json', body: JSON.stringify(created) });
        return;
      }
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: savedWorkspaces }) });
    });

    await page.goto('/#kanban');
    await page.getByTestId('kanban-new-workspace-btn').click();
    await expect(page.getByTestId('kanban-workspace-modal')).toBeVisible();

    await page.getByTestId('workspace-name-input').fill('Auto Review Board');
    await page.getByTestId('workspace-advanced-settings-toggle').click();

    // Expand Hooks panel for the in_review column and add Auto Review preset
    await page.getByTestId('workspace-col-hooks-toggle-in_review').click();
    await page.getByTestId('workspace-col-hook-preset-launch_review-in_review').click();

    // Verify hook controls appear, trigger_on_sync defaults to unchecked, customize provider & prompt
    const hookCard = page.getByTestId('workspace-col-hook-in_review-0');
    await expect(hookCard).toBeVisible();
    await expect(hookCard.getByTestId('hook-trigger-on-sync')).not.toBeChecked();
    await hookCard.getByTestId('hook-provider-select').selectOption('codex');
    await hookCard.getByTestId('hook-prompt-input').fill('Diffを厳密にレビューしてください: {{task.title}}');

    await page.getByTestId('workspace-save-btn').click();
    await expect(page.getByTestId('kanban-workspace-modal')).toHaveCount(0);

    // Verify saved payload includes per-column hooks
    await expect.poll(() => createdPayloads.length).toBe(1);
    const reviewCol = createdPayloads[0].columns.find((c: any) => c.id === 'in_review');
    expect(reviewCol.hooks).toHaveLength(1);
    expect(reviewCol.hooks[0].action).toBe('launch_review');
    expect(reviewCol.hooks[0].provider).toBe('codex');
    expect(reviewCol.hooks[0].reuse_workspace).toBe(true);
    expect(reviewCol.hooks[0].trigger_on_sync).toBe(false);
    expect(reviewCol.hooks[0].prompt).toBe('Diffを厳密にレビューしてください: {{task.title}}');

    // Verify board column header shows hook badge on in_review and NOT on todo
    await expect(page.getByTestId('kanban-col-hooks-badge-in_review')).toBeVisible();
    await expect(page.getByTestId('kanban-col-hooks-badge-in_review')).toContainText('1');
    await expect(page.getByTestId('kanban-col-hooks-badge-todo')).toHaveCount(0);

    // Open task drawer and verify Hook Run History is displayed
    await page.getByText('Add mTLS cert rotation').click();
    const hookRunsBox = page.getByTestId('task-hook-runs');
    await expect(hookRunsBox).toBeVisible();
    await expect(hookRunsBox).toContainText('自動コードレビュー');
    await expect(hookRunsBox).toContainText('レビュー待ち');
    await expect(hookRunsBox).toContainText('Provider codex でセッションを起動しました');
  });
});
