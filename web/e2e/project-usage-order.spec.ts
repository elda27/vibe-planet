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
  ca_algorithm: 'ML-DSA-87',
  ca_post_quantum: true,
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
    id: 'agent-1',
    name: 'devbox-linux',
    hostname: 'devbox-01',
    os: 'linux',
    arch: 'amd64',
    version: '0.1.27',
    providers: ['claude', 'codex', 'agy', 'shell'],
    allowed_roots: ['/home/alice/workspace'],
    status: 'online',
    connection_mode: 'mtls',
    created_at: '2026-01-01T00:00:00Z',
  },
];

// Intentionally order updated_at opposite to usage history so we verify usage-history ordering:
// - proj-beta:  oldest updated_at (01-01), newest managed session (01-20) -> #1
// - proj-delta: old updated_at    (01-02), recent local CLI history (01-18) -> #2
// - proj-gamma: mid updated_at    (01-05), task updated (01-15) -> #3
// - proj-alpha: newest updated_at (01-10), no usage history -> #4
const mockProjects = [
  {
    id: 'proj-alpha',
    agent_id: 'agent-1',
    name: 'alpha-unused',
    description: 'Newest updated_at but never used',
    repo_path: '/home/alice/workspace/alpha',
    repo_url: 'https://github.com/alice/alpha.git',
    default_branch: 'main',
    setup_script: '',
    default_provider: 'claude',
    created_at: '2026-01-10T00:00:00Z',
    updated_at: '2026-01-10T10:00:00Z',
  },
  {
    id: 'proj-gamma',
    agent_id: 'agent-1',
    name: 'gamma-task',
    description: 'Has a kanban task',
    repo_path: '/home/alice/workspace/gamma',
    repo_url: 'https://github.com/alice/gamma.git',
    default_branch: 'main',
    setup_script: '',
    default_provider: 'claude',
    created_at: '2026-01-05T00:00:00Z',
    updated_at: '2026-01-05T10:00:00Z',
  },
  {
    id: 'proj-delta',
    agent_id: 'agent-1',
    name: 'delta-local',
    description: 'Used via local CLI session',
    repo_path: '/home/alice/workspace/delta',
    repo_url: 'https://github.com/alice/delta.git',
    default_branch: 'main',
    setup_script: '',
    default_provider: 'codex',
    created_at: '2026-01-02T00:00:00Z',
    updated_at: '2026-01-02T10:00:00Z',
  },
  {
    id: 'proj-beta',
    agent_id: 'agent-1',
    name: 'beta-session',
    description: 'Oldest updated_at but most recently used in chat',
    repo_path: '/home/alice/workspace/beta',
    repo_url: 'https://github.com/alice/beta.git',
    default_branch: 'main',
    setup_script: '',
    default_provider: 'claude',
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T10:00:00Z',
  },
];

const mockTasks = [
  {
    id: 'task-gamma-1',
    project_id: 'proj-gamma',
    title: 'Implement gamma feature',
    description: '',
    status: 'todo',
    priority: 'medium',
    position: 0,
    labels: [],
    target_agent_id: 'agent-1',
    target_provider: 'claude',
    created_at: '2026-01-15T12:00:00Z',
    updated_at: '2026-01-15T12:00:00Z',
  },
];

const mockSessions = [
  {
    id: 'sess-beta-1',
    agent_id: 'agent-1',
    work_dir: '/home/alice/workspace/beta',
    provider: 'claude',
    title: 'Recent beta chat',
    status: 'idle',
    prompt: 'Fix beta bug',
    created_at: '2026-01-20T10:00:00Z',
    updated_at: '2026-01-20T12:00:00Z',
  },
];

const mockLocalSessions = [
  {
    id: 'local-delta-1',
    agent_id: 'agent-1',
    agent_name: 'devbox-linux',
    provider: 'codex',
    title: 'Local delta work',
    cwd: '/home/alice/workspace/delta',
    created_at: '2026-01-18T10:00:00Z',
    updated_at: '2026-01-18T12:00:00Z',
  },
];

async function setupUsageOrderApp(page: Page) {
  await page.routeWebSocket('**/api/v1/ws**', () => {});
  await page.route('**/api/v1/**', async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    const path = url.pathname;
    const json = (data: unknown, status = 200) =>
      route.fulfill({
        status,
        contentType: 'application/json',
        body: JSON.stringify(data),
      });

    if (path === '/api/v1/auth/config') return json(mockAuthConfig);
    if (path === '/api/v1/auth/me') return json({ user: mockUser, has_password: true });
    if (path === '/api/v1/projects') return json({ projects: mockProjects });
    if (path === '/api/v1/agents') return json({ agents: mockAgents, releases: [], server_version: '0.1.27' });
    if (path === '/api/v1/workspaces') return json({ workspaces: [] });
    if (path === '/api/v1/tasks') return json({ tasks: mockTasks });
    if (path === '/api/v1/sessions') return json({ sessions: mockSessions });
    if (path === '/api/v1/kanban/workspaces') return json({ workspaces: [] });
    if (path === '/api/v1/local-history') return json({ sessions: mockLocalSessions, errors: [] });
    if (path === '/api/v1/notifications/settings') {
      return json({
        settings: {
          in_app_enabled: true,
          browser_enabled: false,
          web_push_enabled: false,
          sound_enabled: false,
          quiet_hours_enabled: false,
          quiet_hours_start: '22:00',
          quiet_hours_end: '08:00',
          events: {},
        },
        vapid_public_key: '',
      });
    }
    if (path === '/api/v1/notifications') return json({ notifications: [], unread_count: 0 });
    if (path === '/api/v1/terminals') return json({ terminals: [] });
    if (path === '/api/v1/settings/user') return json({ settings: {} });
    if (path === '/api/v1/settings/models') return json({ settings: { providers: {} } });
    if (path.endsWith('/events')) return json({ events: [] });
    if (path.endsWith('/models')) return json({ provider: 'claude', models: [] });
    if (path.endsWith('/commands')) return json({ provider: 'claude', triggers: ['/'], commands: [] });
    if (path.endsWith('/quota')) return json({ provider: 'claude', supported: false, available: false, groups: [] });
    if (path.endsWith('/git/worktrees')) return json({ is_git_repo: false, worktrees: [] });
    if (path.endsWith('/git/changes')) return json({ is_git_repo: false, files: [] });
    return json({});
  });
}

async function getSelectOptionValues(locator: ReturnType<Page['locator']>): Promise<string[]> {
  return locator.locator('option').evaluateAll((els) =>
    els
      .map((el) => (el as HTMLOptionElement).value)
      .filter((v) => v !== '')
  );
}

test.describe('Project usage history ordering across all screens', () => {
  test('orders projects by usage history on Chat, Projects, Kanban, Modals, and Command Palette, and promotes newly used projects immediately and across reload', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await setupUsageOrderApp(page);
    await page.goto('/#chat');

    // Wait for projects & local history to load
    const chatProjectSelect = page.getByLabel('Project', { exact: true });
    await expect(chatProjectSelect).toBeVisible();
    await expect.poll(() => getSelectOptionValues(chatProjectSelect)).toEqual([
      'proj-beta',
      'proj-delta',
      'proj-gamma',
      'proj-alpha',
    ]);

    // 1. Chat screen: history project filter should also follow usage history order
    const historyOptions = await getSelectOptionValues(page.getByTestId('chat-history-project-filter'));
    expect(historyOptions).toEqual([
      'project:proj-beta',
      'project:proj-delta',
      'project:proj-gamma',
      'project:proj-alpha',
    ]);

    // 2. Projects screen: default sort is usage history ('recent') and cards are in usage order
    await page.getByTestId('nav-projects').click();
    await expect(page.getByTestId('projects-page')).toBeVisible();
    await expect(page.getByTestId('projects-sort-select')).toHaveValue('recent');

    const getProjectCardIds = () =>
      page.locator('[data-testid^="project-card-"]').evaluateAll((els) =>
        els.map((el) => el.getAttribute('data-testid')?.replace('project-card-', '') || '')
      );

    await expect.poll(getProjectCardIds).toEqual([
      'proj-beta',
      'proj-delta',
      'proj-gamma',
      'proj-alpha',
    ]);

    // Switching sort to 'updated' still works, and switching back to 'recent' restores usage order
    await page.getByTestId('projects-sort-select').selectOption('updated');
    await expect.poll(getProjectCardIds).toEqual([
      'proj-alpha',
      'proj-gamma',
      'proj-delta',
      'proj-beta',
    ]);
    await page.getByTestId('projects-sort-select').selectOption('recent');
    await expect.poll(getProjectCardIds).toEqual([
      'proj-beta',
      'proj-delta',
      'proj-gamma',
      'proj-alpha',
    ]);

    // 3. Kanban screen: project filter, new task modal, workspace modal, and GitHub sync modal
    await page.getByTestId('nav-kanban').click();
    await page.getByTestId('kanban-filter-toggle').click();
    await expect(page.getByTestId('kanban-project-filter')).toBeVisible();
    expect(await getSelectOptionValues(page.getByTestId('kanban-project-filter'))).toEqual([
      'proj-beta',
      'proj-delta',
      'proj-gamma',
      'proj-alpha',
    ]);

    // New Task modal
    await page.getByRole('button', { name: 'New Task' }).click();
    await expect(page.getByTestId('new-task-project-select')).toBeVisible();
    expect(await getSelectOptionValues(page.getByTestId('new-task-project-select'))).toEqual([
      'proj-beta',
      'proj-delta',
      'proj-gamma',
      'proj-alpha',
    ]);
    await page.getByTestId('new-task-modal').getByRole('button', { name: /Cancel/i }).click();

    // Workspace modal project list
    await page.getByTestId('kanban-new-workspace-btn').click();
    const wsProjectIds = await page.locator('[data-testid^="workspace-project-option-"]').evaluateAll((els) =>
      els.map((el) => el.getAttribute('data-testid')?.replace('workspace-project-option-', '') || '')
    );
    expect(wsProjectIds).toEqual(['proj-beta', 'proj-delta', 'proj-gamma', 'proj-alpha']);
    await page.getByRole('button', { name: /Cancel|キャンセル/i }).first().click();

    // 4. Command Palette: projects listed in usage order
    await page.getByTitle('Command Palette (⌘K)').click();
    const palette = page.getByRole('dialog', { name: 'Command Palette' });
    await expect(palette).toBeVisible();
    const paletteProjectIds = await palette
      .locator('[data-testid^="command-palette-project-"]')
      .evaluateAll((els) =>
        els.map((el) => el.getAttribute('data-testid')?.replace('command-palette-project-', '') || '')
      );
    expect(paletteProjectIds).toEqual(['proj-beta', 'proj-delta', 'proj-gamma', 'proj-alpha']);
    await page.keyboard.press('Escape');

    // 5. Using proj-alpha promotes it to #1 across ALL screens immediately
    if (!(await page.getByTestId('kanban-project-filter').isVisible())) {
      await page.getByTestId('kanban-filter-toggle').click();
    }
    await page.getByTestId('kanban-project-filter').selectOption('proj-alpha');
    await expect.poll(() => getSelectOptionValues(page.getByTestId('kanban-project-filter'))).toEqual([
      'proj-alpha',
      'proj-beta',
      'proj-delta',
      'proj-gamma',
    ]);

    // Check Projects page immediately reflects proj-alpha as #1
    await page.getByTestId('nav-projects').click();
    await expect.poll(getProjectCardIds).toEqual([
      'proj-alpha',
      'proj-beta',
      'proj-delta',
      'proj-gamma',
    ]);

    // Check Chat page immediately reflects proj-alpha as #1
    await page.getByTestId('nav-chat').click();
    await expect.poll(() => getSelectOptionValues(page.getByLabel('Project', { exact: true }))).toEqual([
      'proj-alpha',
      'proj-beta',
      'proj-delta',
      'proj-gamma',
    ]);
    await expect.poll(() => getSelectOptionValues(page.getByTestId('chat-history-project-filter'))).toEqual([
      'project:proj-alpha',
      'project:proj-beta',
      'project:proj-delta',
      'project:proj-gamma',
    ]);

    // 6. Reload preserves usage history order via localStorage
    await page.reload();
    await expect(page.getByLabel('Project', { exact: true })).toBeVisible();
    await expect.poll(() => getSelectOptionValues(page.getByLabel('Project', { exact: true }))).toEqual([
      'proj-alpha',
      'proj-beta',
      'proj-delta',
      'proj-gamma',
    ]);
  });
});
