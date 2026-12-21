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
  username: 'alice',
  email: 'alice@example.com',
  display_name: 'Alice',
  role: 'admin',
  created_at: '2026-01-01T00:00:00Z',
};

const mockAgents = [
  {
    id: 'agent-linux',
    name: 'devbox-linux',
    hostname: 'devbox-01',
    os: 'linux',
    arch: 'amd64',
    version: '0.1.26',
    providers: ['agy', 'claude', 'codex', 'shell'],
    allowed_roots: ['/home/alice/workspace'],
    status: 'online',
    connection_mode: 'mtls',
    created_at: '2026-01-01T00:00:00Z',
  },
  {
    id: 'agent-mac',
    name: 'macbook-pro',
    hostname: 'macbook',
    os: 'darwin',
    arch: 'arm64',
    version: '0.1.26',
    providers: ['agy', 'claude', 'codex', 'shell'],
    allowed_roots: ['/Users/alice/code'],
    status: 'online',
    connection_mode: 'pop',
    created_at: '2026-01-02T00:00:00Z',
  },
];

const mockProjects = [
  {
    id: 'proj-acme-web',
    agent_id: 'agent-linux',
    name: 'acme-web',
    description: 'Customer storefront frontend',
    repo_path: '/home/alice/workspace/acme-web',
    repo_url: 'https://github.com/acme/web.git',
    default_branch: 'main',
    setup_script: 'npm ci',
    default_provider: 'agy',
    import_source: 'agy',
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-12T10:00:00Z',
  },
  {
    id: 'proj-acme-api',
    agent_id: 'agent-linux',
    name: 'acme-api',
    description: 'Core GraphQL API service',
    repo_path: '/home/alice/workspace/acme-api',
    repo_url: 'https://github.com/acme/api.git',
    default_branch: 'main',
    setup_script: '',
    default_provider: 'claude',
    import_source: 'claude',
    created_at: '2026-01-02T00:00:00Z',
    updated_at: '2026-01-11T10:00:00Z',
  },
  {
    id: 'proj-edge-gw',
    agent_id: 'agent-mac',
    name: 'edge-gateway',
    description: 'Reverse proxy and TLS terminator',
    repo_path: '/Users/alice/code/edge-gateway',
    repo_url: 'git@github.com:infra/edge-gateway.git',
    default_branch: 'develop',
    setup_script: 'go mod download',
    default_provider: 'codex',
    import_source: 'codex',
    created_at: '2026-01-03T00:00:00Z',
    updated_at: '2026-01-10T10:00:00Z',
  },
  {
    id: 'proj-local-notes',
    agent_id: '',
    name: 'local-notes',
    description: 'Unassigned scratchpad repo without remote',
    repo_path: '/home/alice/workspace/local-notes',
    repo_url: '',
    default_branch: 'main',
    setup_script: '',
    default_provider: 'shell',
    import_source: '',
    created_at: '2026-01-04T00:00:00Z',
    updated_at: '2026-01-09T10:00:00Z',
  },
];

const mockKanbanWorkspaces = [
  {
    id: 'kw-acme',
    project_id: '',
    project_ids: ['proj-acme-web', 'proj-acme-api'],
    project_cel: '',
    name: 'Acme Platform',
    description: 'Acme frontend and API',
    github_repo: 'acme/web',
    filter_cel: '',
    group_by_parent: false,
    columns: [],
    position: 0,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
  },
];

const mockTasks = [
  {
    id: 'task-web-1',
    project_id: 'proj-acme-web',
    title: 'Improve checkout loading state',
    description: 'Web storefront task',
    status: 'todo',
    priority: 'high',
    target_provider: 'agy',
    labels: ['frontend'],
    position: 0,
    created_at: '2026-01-05T00:00:00Z',
    updated_at: '2026-01-05T00:00:00Z',
  },
  {
    id: 'task-api-1',
    project_id: 'proj-acme-api',
    title: 'Optimize GraphQL resolver batching',
    description: 'API backend task',
    status: 'in_progress',
    priority: 'urgent',
    target_provider: 'claude',
    labels: ['backend'],
    position: 0,
    created_at: '2026-01-06T00:00:00Z',
    updated_at: '2026-01-06T00:00:00Z',
  },
  {
    id: 'task-edge-1',
    project_id: 'proj-edge-gw',
    title: 'Enable HTTP/3 QUIC listener',
    description: 'Edge gateway task',
    status: 'todo',
    priority: 'medium',
    target_provider: 'codex',
    labels: ['infra'],
    position: 0,
    created_at: '2026-01-07T00:00:00Z',
    updated_at: '2026-01-07T00:00:00Z',
  },
];

const mockWorkspaces = [
  {
    id: 'ws-web-1',
    project_id: 'proj-acme-web',
    agent_id: 'agent-linux',
    name: 'feat-checkout',
    branch: 'vp/checkout',
    base_branch: 'main',
    worktree_path: '/home/alice/workspace/.worktrees/checkout',
    status: 'ready',
    created_at: '2026-01-05T00:00:00Z',
  },
];

const mockSessions = [
  {
    id: 'sess-web-1',
    agent_id: 'agent-linux',
    workspace_id: 'ws-web-1',
    provider: 'agy',
    title: 'Refine checkout spinner',
    prompt: 'Refine checkout spinner',
    work_dir: '/home/alice/workspace/acme-web',
    status: 'completed',
    created_at: '2026-01-12T08:00:00Z',
    updated_at: '2026-01-12T08:10:00Z',
  },
  {
    id: 'sess-api-1',
    agent_id: 'agent-linux',
    task_id: 'task-api-1',
    provider: 'claude',
    title: 'Batch dataloader queries',
    prompt: 'Batch dataloader queries',
    work_dir: '/home/alice/workspace/acme-api',
    status: 'completed',
    created_at: '2026-01-12T09:00:00Z',
    updated_at: '2026-01-12T09:15:00Z',
  },
  {
    id: 'sess-edge-1',
    agent_id: 'agent-mac',
    provider: 'codex',
    title: 'Configure QUIC certificates',
    prompt: 'Configure QUIC certificates',
    work_dir: '/Users/alice/code/edge-gateway',
    status: 'completed',
    created_at: '2026-01-12T10:00:00Z',
    updated_at: '2026-01-12T10:20:00Z',
  },
];

const mockDiscoveredProjects = [
  {
    name: 'payments-worker',
    repo_path: '/home/alice/workspace/payments-worker',
    repo_url: 'https://github.com/acme/payments-worker.git',
    default_branch: 'main',
    default_provider: 'agy',
    sources: ['agy'],
    is_git_repo: true,
    in_allowed_roots: true,
    agent_id: 'agent-linux',
    agent_name: 'devbox-linux',
    already_imported: false,
  },
  {
    name: 'mobile-ios',
    repo_path: '/Users/alice/code/mobile-ios',
    repo_url: 'https://github.com/acme/mobile-ios.git',
    default_branch: 'main',
    default_provider: 'codex',
    sources: ['codex'],
    is_git_repo: true,
    in_allowed_roots: true,
    agent_id: 'agent-mac',
    agent_name: 'macbook-pro',
    already_imported: false,
  },
  {
    name: 'acme-web',
    repo_path: '/home/alice/workspace/acme-web',
    repo_url: 'https://github.com/acme/web.git',
    default_branch: 'main',
    default_provider: 'agy',
    sources: ['agy'],
    is_git_repo: true,
    in_allowed_roots: true,
    agent_id: 'agent-linux',
    agent_name: 'devbox-linux',
    already_imported: true,
  },
  {
    name: 'external-sandbox',
    repo_path: '/tmp/external-sandbox',
    repo_url: '',
    default_branch: 'main',
    default_provider: 'claude',
    sources: ['claude'],
    is_git_repo: false,
    in_allowed_roots: false,
    agent_id: 'agent-mac',
    agent_name: 'macbook-pro',
    already_imported: false,
  },
];

async function setupProjectFilterApp(page: Page) {
  const kanbanWorkspaces = mockKanbanWorkspaces.map((w) => ({ ...w }));
  const tasks = mockTasks.map((t) => ({ ...t }));
  const createdWorkspaces: any[] = [];
  const createdTasks: any[] = [];

  await page.routeWebSocket('**/api/v1/ws**', () => {});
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
  await page.route('**/api/v1/agents/*/models**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ provider: 'agy', models: [] }) })
  );
  await page.route('**/api/v1/agents/*/commands**', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ provider: 'agy', triggers: ['/'], commands: [] }),
    })
  );
  await page.route('**/api/v1/agents/*/quota**', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ provider: 'agy', supported: false, available: false, groups: [] }),
    })
  );
  await page.route('**/api/v1/agents/*/git/worktrees**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ is_git_repo: true, worktrees: [] }) })
  );
  await page.route('**/api/v1/agents/*/git/changes**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ is_git_repo: true, files: [] }) })
  );
  await page.route('**/api/v1/settings/user', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ settings: {} }) })
  );
  await page.route('**/api/v1/agents', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ agents: mockAgents, releases: [], server_version: '0.1.26' }),
    })
  );
  await page.route('**/api/v1/projects/remotes', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        remotes: {
          'proj-acme-web': {
            project_id: 'proj-acme-web',
            project_name: 'acme-web',
            repo_url: 'https://github.com/acme/web.git',
            github_repo: 'acme/web',
            default_branch: 'main',
            source: 'project',
          },
          'proj-acme-api': {
            project_id: 'proj-acme-api',
            project_name: 'acme-api',
            repo_url: 'https://github.com/acme/api.git',
            github_repo: 'acme/api',
            default_branch: 'main',
            source: 'project',
          },
          'proj-edge-gw': {
            project_id: 'proj-edge-gw',
            project_name: 'edge-gateway',
            repo_url: 'git@github.com:infra/edge-gateway.git',
            github_repo: 'infra/edge-gateway',
            default_branch: 'develop',
            source: 'project',
          },
        },
      }),
    })
  );
  await page.route('**/api/v1/projects/discover', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        agents_queried: 2,
        projects: mockDiscoveredProjects,
      }),
    })
  );
  await page.route('**/api/v1/projects', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: mockProjects }) })
  );
  await page.route('**/api/v1/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: mockWorkspaces }) })
  );
  await page.route('**/api/v1/kanban/workspaces', async (route) => {
    if (route.request().method() === 'POST') {
      const body = route.request().postDataJSON();
      createdWorkspaces.push(body);
      const created = {
        id: `kw-created-${createdWorkspaces.length}`,
        project_id: '',
        project_ids: body.project_ids || [],
        project_cel: body.project_cel || '',
        name: body.name,
        description: body.description || '',
        github_repo: body.github_repo || '',
        filter_cel: body.filter_cel || '',
        group_by_parent: Boolean(body.group_by_parent),
        columns: body.columns || [],
        position: kanbanWorkspaces.length,
        created_at: '2026-01-13T00:00:00Z',
        updated_at: '2026-01-13T00:00:00Z',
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
  await page.route('**/api/v1/tasks', async (route) => {
    if (route.request().method() === 'POST') {
      const body = route.request().postDataJSON();
      createdTasks.push(body);
      const created = {
        id: `task-created-${createdTasks.length}`,
        project_id: body.project_id,
        title: body.title,
        description: body.description || '',
        status: body.status || 'todo',
        priority: body.priority || 'medium',
        target_provider: body.target_provider || 'agy',
        labels: body.labels || [],
        position: 0,
        created_at: '2026-01-13T00:00:00Z',
        updated_at: '2026-01-13T00:00:00Z',
      };
      tasks.push(created);
      await route.fulfill({ status: 201, contentType: 'application/json', body: JSON.stringify(created) });
      return;
    }
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks }) });
  });
  await page.route('**/api/v1/sessions/*/events**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ events: [] }) })
  );
  await page.route('**/api/v1/sessions', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: mockSessions }) })
  );
  await page.route('**/api/v1/local-history**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [], errors: [] }) })
  );
  await page.route('**/api/v1/notifications**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ notifications: [], unread_count: 0 }) })
  );
  await page.route('**/api/v1/terminals**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ terminals: [] }) })
  );

  return { createdWorkspaces, createdTasks };
}

test.describe('Project Filtering Across Project-Related Views', () => {
  test('filters projects in Projects management page by multi-keyword, source, workspace, quick toggles, and Project CEL', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await setupProjectFilterApp(page);
    await page.goto('/#projects');

    await expect(page.getByTestId('projects-page')).toBeVisible();
    await expect(page.getByTestId('projects-count-badge')).toHaveText('4');

    // Multi-keyword search including agent name + clear button
    const searchInput = page.getByTestId('projects-search-input');
    await searchInput.fill('macbook gateway');
    await expect(page.getByTestId('projects-count-badge')).toHaveText('1 / 4');
    await expect(page.getByTestId('project-card-proj-edge-gw')).toBeVisible();
    await expect(page.getByTestId('project-card-proj-acme-web')).toHaveCount(0);

    await page.getByTestId('projects-search-clear').click();
    await expect(searchInput).toHaveValue('');
    await expect(page.getByTestId('projects-count-badge')).toHaveText('4');

    // Filter by Import Source (manual vs agy)
    await page.getByTestId('projects-source-filter').selectOption('__manual__');
    await expect(page.getByTestId('project-card-proj-local-notes')).toBeVisible();
    await expect(page.getByTestId('project-card-proj-acme-web')).toHaveCount(0);
    await page.getByTestId('projects-source-filter').selectOption('');

    // Filter by Kanban Workspace
    await page.getByTestId('projects-workspace-filter').selectOption('kw-acme');
    await expect(page.getByTestId('projects-count-badge')).toHaveText('2 / 4');
    await expect(page.getByTestId('project-card-proj-acme-web')).toBeVisible();
    await expect(page.getByTestId('project-card-proj-acme-api')).toBeVisible();
    await expect(page.getByTestId('project-card-proj-edge-gw')).toHaveCount(0);
    await page.getByTestId('projects-workspace-filter').selectOption('');

    // Quick toggle chips: Git Remote + Setup Script + Worktrees
    await page.getByTestId('projects-filter-has-remote').click();
    await expect(page.getByTestId('project-card-proj-local-notes')).toHaveCount(0);
    await expect(page.getByTestId('projects-count-badge')).toHaveText('3 / 4');

    await page.getByTestId('projects-filter-has-setup').click();
    await expect(page.getByTestId('projects-count-badge')).toHaveText('2 / 4');
    await expect(page.getByTestId('project-card-proj-acme-web')).toBeVisible();
    await expect(page.getByTestId('project-card-proj-edge-gw')).toBeVisible();

    await page.getByTestId('projects-filter-has-worktrees').click();
    await expect(page.getByTestId('projects-count-badge')).toHaveText('1 / 4');
    await expect(page.getByTestId('project-card-proj-acme-web')).toBeVisible();

    // Clear all filters
    await page.getByTestId('projects-clear-filters').click();
    await expect(page.getByTestId('projects-count-badge')).toHaveText('4');

    // Optional Project CEL filter with syntax validation
    await page.getByTestId('projects-toggle-cel').click();
    const celInput = page.getByTestId('projects-cel-input');
    await expect(celInput).toBeVisible();
    await celInput.fill('name ==');
    await expect(page.getByTestId('projects-cel-error')).toBeVisible();
    await celInput.fill('name.startsWith("acme-")');
    await expect(page.getByTestId('projects-cel-error')).toHaveCount(0);
    await expect(page.getByTestId('projects-count-badge')).toHaveText('2 / 4');
    await expect(page.getByTestId('project-card-proj-acme-web')).toBeVisible();
    await expect(page.getByTestId('project-card-proj-acme-api')).toBeVisible();
    await expect(page.getByTestId('project-card-proj-edge-gw')).toHaveCount(0);

    // Clicking Kanban on a project card jumps to Kanban pre-filtered to that project
    await page.getByTestId('project-open-kanban-proj-acme-api').click();
    await expect(page).toHaveURL(/#kanban$/);
    await expect(page.getByText('Optimize GraphQL resolver batching')).toBeVisible();
    await expect(page.getByText('Improve checkout loading state')).toHaveCount(0);
    await expect(page.getByText('Enable HTTP/3 QUIC listener')).toHaveCount(0);
  });

  test('filters projects when creating a Kanban Workspace and preserves selection across filter changes', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    const { createdWorkspaces } = await setupProjectFilterApp(page);
    await page.goto('/#kanban');

    await page.getByTestId('kanban-new-workspace-btn').click();
    const modal = page.getByTestId('kanban-workspace-modal');
    await expect(modal).toBeVisible();

    await modal.getByTestId('workspace-name-input').fill('Filtered Multi-Agent Board');

    // 1. Search by keyword (including agent name / remote) and select first match
    const projectSearch = modal.getByTestId('workspace-project-search');
    await expect(projectSearch).toBeVisible();
    await projectSearch.fill('macbook');
    await expect(modal.getByTestId('workspace-project-option-proj-edge-gw')).toBeVisible();
    await expect(modal.getByTestId('workspace-project-option-proj-acme-web')).toHaveCount(0);
    await modal.getByTestId('workspace-project-checkbox-proj-edge-gw').check();

    // 2. Clear search, filter by provider "claude", and select visible filtered projects
    await modal.getByTestId('workspace-project-search-clear').click();
    await expect(projectSearch).toHaveValue('');
    await modal.getByTestId('workspace-project-provider-filter').selectOption('claude');
    await expect(modal.getByTestId('workspace-project-option-proj-acme-api')).toBeVisible();
    await expect(modal.getByTestId('workspace-project-option-proj-acme-web')).toHaveCount(0);
    await modal.getByTestId('workspace-select-all-projects').click();
    await expect(modal.getByTestId('workspace-project-checkbox-proj-acme-api')).toBeChecked();

    // 3. Reset provider filter and toggle "選択中のみ" -> both selected projects appear
    await modal.getByTestId('workspace-project-provider-filter').selectOption('');
    await modal.getByTestId('workspace-project-selected-only').click();
    await expect(modal.getByTestId('workspace-project-option-proj-edge-gw')).toBeVisible();
    await expect(modal.getByTestId('workspace-project-option-proj-acme-api')).toBeVisible();
    await expect(modal.getByTestId('workspace-project-option-proj-acme-web')).toHaveCount(0);
    await expect(modal.getByTestId('workspace-project-option-proj-local-notes')).toHaveCount(0);

    // 4. Filter by agent and empty search state with reset
    await modal.getByTestId('workspace-project-selected-only').click();
    await modal.getByTestId('workspace-project-agent-filter').selectOption('__unassigned__');
    await expect(modal.getByTestId('workspace-project-option-proj-local-notes')).toBeVisible();
    await expect(modal.getByTestId('workspace-project-option-proj-acme-web')).toHaveCount(0);

    await projectSearch.fill('no-such-project-xyz');
    await expect(modal.getByTestId('workspace-project-list')).toContainText('条件に一致するプロジェクトがありません');
    await modal.getByTestId('workspace-project-filter-reset').click();
    await expect(modal.getByTestId('workspace-project-option-proj-acme-web')).toBeVisible();

    // 5. Save workspace -> verify both selections persisted across filtering
    await modal.getByTestId('workspace-save-btn').click();
    await expect(modal).toHaveCount(0);
    await expect.poll(() => createdWorkspaces.length).toBe(1);
    expect(createdWorkspaces[0].project_ids).toEqual(['proj-edge-gw', 'proj-acme-api']);
  });

  test('filters discovered projects in Import Projects modal by keyword, agent, and import status', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await setupProjectFilterApp(page);
    await page.goto('/#projects');

    await page.getByTestId('projects-import-btn').click();
    const searchInput = page.getByTestId('import-projects-search');
    await expect(searchInput).toBeVisible();

    // All 4 discovered projects initially visible
    await expect(page.getByText('payments-worker', { exact: true })).toBeVisible();
    await expect(page.getByText('mobile-ios', { exact: true })).toBeVisible();
    await expect(page.getByText('external-sandbox', { exact: true })).toBeVisible();

    // Filter by keyword
    await searchInput.fill('mobile');
    await expect(page.getByText('mobile-ios', { exact: true })).toBeVisible();
    await expect(page.getByText('payments-worker', { exact: true })).toHaveCount(0);
    await searchInput.fill('');

    // Filter by Agent
    await page.getByTestId('import-projects-agent-filter').selectOption('agent-linux');
    await expect(page.getByText('payments-worker', { exact: true })).toBeVisible();
    await expect(page.getByText('mobile-ios', { exact: true })).toHaveCount(0);
    await page.getByTestId('import-projects-agent-filter').selectOption('');

    // Filter by Status (importable only vs outside_roots)
    await page.getByTestId('import-projects-status-filter').selectOption('importable');
    await expect(page.getByText('payments-worker', { exact: true })).toBeVisible();
    await expect(page.getByText('mobile-ios', { exact: true })).toBeVisible();
    await expect(page.getByText('external-sandbox', { exact: true })).toHaveCount(0);

    await page.getByTestId('import-projects-status-filter').selectOption('outside_roots');
    await expect(page.getByText('external-sandbox', { exact: true })).toBeVisible();
    await expect(page.getByText('payments-worker', { exact: true })).toHaveCount(0);
  });

  test('filters Kanban board by project and filters project options in New Task and GitHub Sync modals', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    const { createdTasks } = await setupProjectFilterApp(page);
    await page.goto('/#kanban');

    // 1. Open filter panel and filter Kanban board via searchable project filter
    await page.getByTestId('kanban-filter-toggle').click();
    await page.getByTestId('kanban-project-filter-search-toggle').click();
    await page.getByTestId('kanban-project-filter-search-input').fill('edge');
    await page.getByTestId('kanban-project-filter-option-proj-edge-gw').click();

    await expect(page.getByText('Enable HTTP/3 QUIC listener')).toBeVisible();
    await expect(page.getByText('Improve checkout loading state')).toHaveCount(0);
    await expect(page.getByText('Optimize GraphQL resolver batching')).toHaveCount(0);

    // Collapse filter panel -> active project chip visible and clearable
    await page.getByTestId('kanban-filter-toggle').click();
    await expect(page.getByTestId('kanban-active-filters')).toContainText('edge-gateway');
    await page.getByTestId('kanban-active-filter-project-clear').click();
    await expect(page.getByText('Improve checkout loading state')).toBeVisible();

    // 2. Click project chip in 包含プロジェクト scope bar to toggle filter
    await page.getByTestId('kanban-filter-toggle').click();
    await page.getByTestId('kanban-scope-project-proj-acme-web').click();
    await expect(page.getByText('Improve checkout loading state')).toBeVisible();
    await expect(page.getByText('Enable HTTP/3 QUIC listener')).toHaveCount(0);
    await page.getByTestId('kanban-scope-project-proj-acme-web').click();
    await expect(page.getByText('Enable HTTP/3 QUIC listener')).toBeVisible();

    // 3. New Task modal: filter projects via inline search and select filtered match
    await page.getByRole('button', { name: 'New Task' }).click();
    const taskModal = page.getByTestId('new-task-modal');
    await expect(taskModal).toBeVisible();
    await taskModal.getByTestId('new-task-project-search').fill('gateway');
    await taskModal.getByTestId('new-task-project-option-proj-edge-gw').click();
    await expect(taskModal.getByTestId('new-task-project-select')).toHaveValue('proj-edge-gw');
    await taskModal.getByPlaceholder('Implement feature / fix bug...').fill('Tune TLS cipher suites');
    await taskModal.getByTestId('new-task-submit-btn').click();
    await expect.poll(() => createdTasks.length).toBe(1);
    expect(createdTasks[0].project_id).toBe('proj-edge-gw');

    // 4. GitHub Sync modal: filter projects and pick matching project -> repo auto-fills
    await page.getByTestId('kanban-more-menu-btn').click();
    await page.getByTestId('kanban-github-sync-btn').click();
    const ghModal = page.getByTestId('github-sync-modal');
    await expect(ghModal).toBeVisible();
    await ghModal.getByTestId('github-sync-project-search').fill('acme api');
    await ghModal.getByTestId('github-sync-project-option-proj-acme-api').click();
    await expect(ghModal.getByTestId('github-sync-repo-input')).toHaveValue('acme/api');
  });

  test('filters projects in Chat New Chat selector, Chat History sidebar, and Command Palette', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await setupProjectFilterApp(page);
    await page.goto('/#chat');

    // 1. New Chat searchable project picker
    await page.getByTestId('chat-project-search-toggle').click();
    const chatProjSearch = page.getByTestId('chat-project-search-input');
    await expect(chatProjSearch).toBeVisible();
    await chatProjSearch.fill('edge');
    await page.getByTestId('chat-project-option-proj-edge-gw').click();
    await expect(page.getByLabel('Project')).toHaveValue('proj-edge-gw');
    await expect(page.getByLabel('Working directory')).toHaveValue('/Users/alice/code/edge-gateway');

    // 2. Chat History sidebar project filter (docked & visible on desktop landscape)
    await expect(page.getByText('Refine checkout spinner')).toBeVisible();
    await expect(page.getByText('Batch dataloader queries')).toBeVisible();
    await expect(page.getByText('Configure QUIC certificates')).toBeVisible();

    await page.getByTestId('chat-history-project-filter-search-toggle').click();
    await page.getByTestId('chat-history-project-filter-search-input').fill('api');
    await page.getByTestId('chat-history-project-filter-option-project:proj-acme-api').click();

    await expect(page.getByText('Batch dataloader queries')).toBeVisible();
    await expect(page.getByText('Refine checkout spinner')).toHaveCount(0);
    await expect(page.getByText('Configure QUIC certificates')).toHaveCount(0);

    // Clear sidebar project filter -> all conversations return
    await page.getByTestId('chat-history-project-filter').selectOption('');
    await expect(page.getByText('Refine checkout spinner')).toBeVisible();
    await expect(page.getByText('Configure QUIC certificates')).toBeVisible();

    // 3. Command Palette filters projects and jumps to Projects page pre-filtered
    await page.getByTitle('Command Palette (⌘K)').click();
    const paletteInput = page.getByPlaceholder('Jump to view, task, or command...');
    await paletteInput.fill('edge-gateway');
    await page.getByTestId('command-palette-project-proj-edge-gw').click();
    await expect(page).toHaveURL(/#projects$/);
    await expect(page.getByTestId('projects-search-input')).toHaveValue('edge-gateway');
    await expect(page.getByTestId('project-card-proj-edge-gw')).toBeVisible();
    await expect(page.getByTestId('project-card-proj-acme-web')).toHaveCount(0);
  });
});
