import { test, expect, Page } from '@playwright/test';

const AGENTS = [
  {
    id: 'agent-a',
    name: 'remote-alpha',
    hostname: 'alpha.local',
    os: 'linux',
    arch: 'amd64',
    version: '0.1.27',
    providers: ['claude', 'codex', 'shell'],
    allowed_roots: ['/home/alpha/work'],
    status: 'online',
    connection_mode: 'mtls',
    created_at: '2026-12-20T00:00:00Z',
  },
  {
    id: 'agent-b',
    name: 'remote-beta',
    hostname: 'beta.local',
    os: 'darwin',
    arch: 'arm64',
    version: '0.1.27',
    providers: ['agy', 'claude', 'shell'],
    allowed_roots: ['/Users/beta/code'],
    status: 'online',
    connection_mode: 'mtls',
    created_at: '2026-12-20T00:00:00Z',
  },
];

const PROJECTS = [
  {
    id: 'proj-a1',
    agent_id: 'agent-a',
    name: 'alpha-api',
    description: 'Alpha API service',
    repo_path: '/home/alpha/work/alpha-api',
    repo_url: 'https://github.com/acme/alpha-api.git',
    default_branch: 'main',
    setup_script: '',
    default_provider: 'claude',
    import_source: 'agy',
    created_at: '2026-12-20T00:00:00Z',
    updated_at: '2026-12-21T00:00:00Z',
  },
  {
    id: 'proj-a2',
    agent_id: 'agent-a',
    name: 'alpha-web',
    description: 'Alpha Web frontend',
    repo_path: '/home/alpha/work/alpha-web',
    repo_url: 'https://github.com/acme/alpha-web.git',
    default_branch: 'develop',
    setup_script: '',
    default_provider: 'codex',
    import_source: 'agy',
    created_at: '2026-12-20T00:00:00Z',
    updated_at: '2026-12-21T00:00:00Z',
  },
  {
    id: 'proj-b1',
    agent_id: 'agent-b',
    name: 'beta-mobile',
    description: 'Beta mobile app',
    repo_path: '/Users/beta/code/beta-mobile',
    repo_url: 'https://github.com/acme/beta-mobile.git',
    default_branch: 'trunk',
    setup_script: '',
    default_provider: 'agy',
    import_source: 'claude',
    created_at: '2026-12-20T00:00:00Z',
    updated_at: '2026-12-21T00:00:00Z',
  },
  {
    id: 'proj-shared',
    agent_id: '',
    name: 'shared-docs',
    description: 'Unassigned docs repo',
    repo_path: '/shared/docs',
    repo_url: '',
    default_branch: 'main',
    setup_script: '',
    default_provider: 'claude',
    import_source: '',
    created_at: '2026-12-20T00:00:00Z',
    updated_at: '2026-12-21T00:00:00Z',
  },
];

const WORKSPACES = [
  {
    id: 'ws-a1-1',
    project_id: 'proj-a1',
    agent_id: 'agent-a',
    name: 'feat/alpha-api-auth',
    branch: 'feat/alpha-api-auth',
    base_branch: 'main',
    worktree_path: '/home/alpha/work/alpha-api/.worktrees/auth',
    status: 'ready',
    created_at: '2026-12-21T00:00:00Z',
  },
  {
    id: 'ws-a2-1',
    project_id: 'proj-a2',
    agent_id: 'agent-a',
    name: 'feat/alpha-web-nav',
    branch: 'feat/alpha-web-nav',
    base_branch: 'develop',
    worktree_path: '/home/alpha/work/alpha-web/.worktrees/nav',
    status: 'ready',
    created_at: '2026-12-21T00:00:00Z',
  },
  {
    id: 'ws-b1-1',
    project_id: 'proj-b1',
    agent_id: 'agent-b',
    name: 'feat/beta-mobile-push',
    branch: 'feat/beta-mobile-push',
    base_branch: 'trunk',
    worktree_path: '/Users/beta/code/beta-mobile/.worktrees/push',
    status: 'ready',
    created_at: '2026-12-21T00:00:00Z',
  },
];

const KANBAN_WORKSPACES = [
  {
    id: 'kw-alpha',
    project_id: 'proj-a1',
    project_ids: ['proj-a1', 'proj-a2'],
    project_cel: '',
    matched_project_ids: ['proj-a1', 'proj-a2'],
    name: 'Alpha Ops',
    description: 'Alpha remote only workspace',
    filter_cel: '',
    group_by_parent: false,
    columns: [],
    position: 0,
    created_at: '2026-12-20T00:00:00Z',
    updated_at: '2026-12-21T00:00:00Z',
  },
  {
    id: 'kw-beta',
    project_id: 'proj-b1',
    project_ids: ['proj-b1'],
    project_cel: '',
    matched_project_ids: ['proj-b1'],
    name: 'Beta Mobile Ops',
    description: 'Beta remote only workspace',
    filter_cel: '',
    group_by_parent: false,
    columns: [],
    position: 1,
    created_at: '2026-12-20T00:00:00Z',
    updated_at: '2026-12-21T00:00:00Z',
  },
];

async function setupApp(page: Page) {
  const createdWorkspaces: any[] = [];

  await page.routeWebSocket('**/api/v1/events/ws**', (ws) => {
    ws.onMessage(() => {});
  });

  await page.route('**/api/v1/**', async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    const path = url.pathname;
    const method = req.method();

    if (path === '/api/v1/auth/me') {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          user: { id: 'u1', email: 'dev@example.com', name: 'Dev', role: 'admin' },
        }),
      });
    }
    if (path === '/api/v1/agents') {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ agents: AGENTS }),
      });
    }
    if (path === '/api/v1/projects') {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ projects: PROJECTS }),
      });
    }
    if (path === '/api/v1/workspaces' && method === 'GET') {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ workspaces: [...WORKSPACES, ...createdWorkspaces] }),
      });
    }
    if (path === '/api/v1/workspaces' && method === 'POST') {
      const body = req.postDataJSON();
      const created = {
        id: `ws-new-${createdWorkspaces.length + 1}`,
        project_id: body.project_id,
        agent_id: body.agent_id,
        name: body.name || body.branch || 'new-ws',
        branch: body.branch || 'vp/new',
        base_branch: 'main',
        worktree_path: `/tmp/${body.name || 'new-ws'}`,
        status: 'ready',
        created_at: '2026-12-22T00:00:00Z',
      };
      createdWorkspaces.push(created);
      return route.fulfill({
        status: 201,
        contentType: 'application/json',
        body: JSON.stringify(created),
      });
    }
    if (path === '/api/v1/kanban/workspaces') {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ workspaces: KANBAN_WORKSPACES }),
      });
    }
    if (path === '/api/v1/tasks') {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ tasks: [] }),
      });
    }
    if (path === '/api/v1/sessions') {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ sessions: [] }),
      });
    }
    if (path === '/api/v1/local-sessions') {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ sessions: [] }),
      });
    }
    if (path === '/api/v1/notifications') {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ notifications: [], unread_count: 0 }),
      });
    }
    if (path.includes('/git/worktrees')) {
      const workDir = url.searchParams.get('work_dir') || '';
      if (workDir.includes('alpha-api')) {
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            is_git_repo: true,
            repo_root: '/home/alpha/work/alpha-api',
            default_branch: 'main',
            branches: ['main', 'feat/alpha-api-auth'],
            worktrees: [
              { path: '/home/alpha/work/alpha-api', branch: 'main', is_main: true },
              { path: '/home/alpha/work/alpha-api/.worktrees/auth', branch: 'feat/alpha-api-auth', is_main: false },
            ],
          }),
        });
      }
      if (workDir.includes('alpha-web')) {
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            is_git_repo: true,
            repo_root: '/home/alpha/work/alpha-web',
            default_branch: 'develop',
            branches: ['develop', 'feat/alpha-web-nav'],
            worktrees: [
              { path: '/home/alpha/work/alpha-web', branch: 'develop', is_main: true },
              { path: '/home/alpha/work/alpha-web/.worktrees/nav', branch: 'feat/alpha-web-nav', is_main: false },
            ],
          }),
        });
      }
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          is_git_repo: false,
          repo_root: '',
          default_branch: '',
          branches: [],
          worktrees: [],
        }),
      });
    }
    if (path.includes('/fs/list')) {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ path: url.searchParams.get('path') || '/', entries: [], allowed_roots: [] }),
      });
    }
    if (path.includes('/models')) {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ provider: 'claude', models: [] }),
      });
    }
    if (path.includes('/commands')) {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ provider: 'claude', triggers: ['/', '$', '@'], commands: [] }),
      });
    }
    if (path.includes('/quota')) {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ provider: 'claude', supported: false, available: false, groups: [] }),
      });
    }
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({}),
    });
  });

  return { createdWorkspaces };
}

test.describe('Remote -> Project -> Workspace cascading narrowing', () => {
  test('ChatPage narrows projects and workspaces by selected remote and resets incompatible selections', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await setupApp(page);
    await page.goto('/#chat');

    const agentSelect = page.getByLabel('Agent');
    const projectSelect = page.getByLabel('Project');
    const workDirInput = page.getByLabel('Working directory');

    await expect(agentSelect).toBeVisible();

    // 1. Select Remote: agent-a -> Project/Workspace options must only include agent-a & unassigned projects + Alpha Ops workspace
    await agentSelect.selectOption('agent-a');

    const optionValuesForA = await projectSelect
      .locator('option')
      .evaluateAll((els) => els.map((el) => (el as HTMLOptionElement).value));
    expect(optionValuesForA).toContain('proj-a1');
    expect(optionValuesForA).toContain('proj-a2');
    expect(optionValuesForA).toContain('proj-shared');
    expect(optionValuesForA).toContain('ws:kw-alpha');
    expect(optionValuesForA).not.toContain('proj-b1');
    expect(optionValuesForA).not.toContain('ws:kw-beta');

    // 2. Select Project: proj-a1 -> workDir auto-fills and WorkDirAutocomplete suggestions narrow to proj-a1
    await projectSelect.selectOption('proj-a1');
    await expect(workDirInput).toHaveValue('/home/alpha/work/alpha-api');

    // Open WorkDirAutocomplete and verify alpha-api worktree is suggested while alpha-web is excluded
    await workDirInput.click();
    await expect(page.getByText('/home/alpha/work/alpha-api/.worktrees/auth')).toBeVisible();
    await expect(page.getByText('/home/alpha/work/alpha-web')).toHaveCount(0);
    await page.keyboard.press('Escape');

    // 3. Switch Remote from agent-a -> agent-b: incompatible proj-a1 & workDir must be cleared
    await agentSelect.selectOption('agent-b');
    await expect(projectSelect).toHaveValue('');
    await expect(workDirInput).toHaveValue('');

    const optionValuesForB = await projectSelect
      .locator('option')
      .evaluateAll((els) => els.map((el) => (el as HTMLOptionElement).value));
    expect(optionValuesForB).toContain('proj-b1');
    expect(optionValuesForB).toContain('proj-shared');
    expect(optionValuesForB).toContain('ws:kw-beta');
    expect(optionValuesForB).not.toContain('proj-a1');
    expect(optionValuesForB).not.toContain('proj-a2');
    expect(optionValuesForB).not.toContain('ws:kw-alpha');

    // 4. Select KanbanWorkspace ws:kw-beta on agent-b, then switch Remote to agent-a -> incompatible workspace must be cleared
    await projectSelect.selectOption('ws:kw-beta');
    await expect(projectSelect).toHaveValue('ws:kw-beta');
    await agentSelect.selectOption('agent-a');
    await expect(projectSelect).toHaveValue('');
  });

  test('ChatPage Git Worktree mode narrows worktrees and base branch by remote -> project -> workspace', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await setupApp(page);
    await page.goto('/#chat');

    const agentSelect = page.getByLabel('Agent');
    const projectSelect = page.getByLabel('Project');
    const workDirInput = page.getByLabel('Working directory');

    await expect(agentSelect).toBeVisible();

    // 1. Remote: agent-a -> Project: proj-a1 -> Git Worktree mode
    await agentSelect.selectOption('agent-a');
    await projectSelect.selectOption('proj-a1');
    await expect(workDirInput).toHaveValue('/home/alpha/work/alpha-api');

    await page.getByTestId('chat-mode-worktree').click();
    await expect(page.getByTestId('chat-wt-base-select')).toHaveValue('main');
    await page.getByTestId('chat-wt-action-existing').click();
    await expect(page.getByTestId('chat-existing-wt-feat/alpha-api-auth')).toBeVisible();

    // 2. Switch Project to proj-a2 on same remote -> base branch & worktrees must update to alpha-web
    await projectSelect.selectOption('proj-a2');
    await expect(workDirInput).toHaveValue('/home/alpha/work/alpha-web');
    await expect(page.getByTestId('chat-existing-wt-feat/alpha-web-nav')).toBeVisible();
    await expect(page.getByTestId('chat-existing-wt-feat/alpha-api-auth')).toHaveCount(0);

    await page.getByTestId('chat-wt-action-create').click();
    await expect(page.getByTestId('chat-wt-base-select')).toHaveValue('develop');

    // 3. Switch Remote to agent-b -> incompatible proj-a2, workDir, and worktrees must be cleared
    await agentSelect.selectOption('agent-b');
    await expect(projectSelect).toHaveValue('');
    await expect(workDirInput).toHaveValue('');
    await page.getByTestId('chat-wt-action-existing').click();
    await expect(page.getByTestId('chat-existing-wt-feat/alpha-web-nav')).toHaveCount(0);
  });

  test('ProjectsPage narrows Kanban Workspace filter options by selected Remote Agent', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await setupApp(page);
    await page.goto('/#projects');

    const agentFilter = page.getByTestId('projects-agent-filter');
    const wsFilter = page.getByTestId('projects-workspace-filter');

    await expect(agentFilter).toBeVisible();
    await expect(wsFilter).toBeVisible();

    // Select Remote agent-a -> only Alpha Ops workspace should be listed
    await agentFilter.selectOption('agent-a');
    const wsOptsA = await wsFilter
      .locator('option')
      .evaluateAll((els) => els.map((el) => (el as HTMLOptionElement).value));
    expect(wsOptsA).toContain('kw-alpha');
    expect(wsOptsA).not.toContain('kw-beta');

    // Select kw-alpha, then switch agent to agent-b -> incompatible kw-alpha must be cleared
    await wsFilter.selectOption('kw-alpha');
    await expect(wsFilter).toHaveValue('kw-alpha');
    await agentFilter.selectOption('agent-b');
    await expect(wsFilter).toHaveValue('');

    const wsOptsB = await wsFilter
      .locator('option')
      .evaluateAll((els) => els.map((el) => (el as HTMLOptionElement).value));
    expect(wsOptsB).toContain('kw-beta');
    expect(wsOptsB).not.toContain('kw-alpha');
  });
});
