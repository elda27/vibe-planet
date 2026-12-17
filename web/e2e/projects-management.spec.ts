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
    version: '0.1.25',
    providers: ['agy', 'claude', 'codex', 'shell'],
    allowed_roots: ['/home/alice/workspace'],
    status: 'online',
    connection_mode: 'mtls',
    created_at: '2026-01-01T00:00:00Z',
  },
  {
    id: 'agent-2',
    name: 'macbook-pro',
    hostname: 'macbook',
    os: 'darwin',
    arch: 'arm64',
    version: '0.1.25',
    providers: ['claude', 'shell'],
    allowed_roots: ['/Users/alice/code'],
    status: 'offline',
    connection_mode: 'pop',
    created_at: '2026-01-02T00:00:00Z',
  },
];

interface MockProject {
  id: string;
  agent_id?: string;
  name: string;
  description: string;
  repo_path: string;
  repo_url: string;
  default_branch: string;
  setup_script: string;
  default_provider: string;
  import_source?: string;
  created_at: string;
  updated_at: string;
}

interface SetupOptions {
  initialProjects?: MockProject[];
}

async function setupProjectsApp(page: Page, options: SetupOptions = {}) {
  const projects: MockProject[] = options.initialProjects
    ? options.initialProjects.map((p) => ({ ...p }))
    : [
        {
          id: 'proj-1',
          agent_id: 'agent-1',
          name: 'vibe-planet',
          description: 'Self-hosted AI coding platform',
          repo_path: '/home/alice/workspace/vibe-planet',
          repo_url: 'https://github.com/alice/vibe-planet.git',
          default_branch: 'main',
          setup_script: 'npm --prefix web ci',
          default_provider: 'claude',
          import_source: 'agy',
          created_at: '2026-01-01T00:00:00Z',
          updated_at: '2026-01-10T10:00:00Z',
        },
        {
          id: 'proj-2',
          agent_id: 'agent-2',
          name: 'api-gateway',
          description: 'Internal edge proxy service',
          repo_path: '/Users/alice/code/api-gateway',
          repo_url: 'git@github.com:alice/api-gateway.git',
          default_branch: 'develop',
          setup_script: '',
          default_provider: 'codex',
          import_source: '',
          created_at: '2026-01-02T00:00:00Z',
          updated_at: '2026-01-09T10:00:00Z',
        },
      ];

  const tasks = [
    {
      id: 'task-1',
      project_id: 'proj-1',
      title: 'Build Projects UI',
      description: '',
      status: 'in_progress',
      priority: 'high',
      position: 0,
      labels: [],
      target_agent_id: 'agent-1',
      target_provider: 'claude',
      created_at: '2026-01-03T00:00:00Z',
      updated_at: '2026-01-03T00:00:00Z',
    },
    {
      id: 'task-2',
      project_id: 'proj-1',
      title: 'Write E2E specs',
      description: '',
      status: 'todo',
      priority: 'medium',
      position: 1,
      labels: [],
      target_agent_id: 'agent-1',
      target_provider: 'claude',
      created_at: '2026-01-04T00:00:00Z',
      updated_at: '2026-01-04T00:00:00Z',
    },
  ];

  const workspaces = [
    {
      id: 'ws-1',
      project_id: 'proj-1',
      agent_id: 'agent-1',
      name: 'feat-projects',
      branch: 'vp/projects',
      base_branch: 'main',
      worktree_path: '/home/alice/workspace/.worktrees/vp-projects',
      status: 'ready',
      created_at: '2026-01-05T00:00:00Z',
    },
  ];

  const createPayloads: Record<string, any>[] = [];
  const updatePayloads: { id: string; body: Record<string, any> }[] = [];
  const deletedIds: string[] = [];
  let remoteSyncCalls = 0;

  await page.routeWebSocket('**/api/v1/ws**', () => {});
  await page.route('**/api/v1/auth/config', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(mockAuthConfig) });
  });
  await page.route('**/api/v1/auth/me', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ user: mockUser, has_password: true }),
    });
  });
  await page.route('**/api/v1/agents', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ agents: mockAgents, releases: [], server_version: '0.1.25' }),
    });
  });
  await page.route('**/api/v1/agents/*/fs/list**', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        path: '/home/alice/workspace',
        allowed_roots: ['/home/alice/workspace'],
        entries: [{ name: 'new-service', path: '/home/alice/workspace/new-service', is_dir: true, is_git: true }],
      }),
    });
  });
  await page.route('**/api/v1/agents/*/models**', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ provider: 'claude', models: [], source: 'fallback' }),
    });
  });
  await page.route('**/api/v1/agents/*/commands**', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ provider: 'claude', triggers: ['/'], commands: [], source: 'fallback' }),
    });
  });
  await page.route('**/api/v1/agents/*/quota**', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ provider: 'agy', supported: false, available: false, groups: [] }),
    });
  });
  await page.route('**/api/v1/agents/*/git/worktrees**', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ is_git_repo: true, repo_root: '/home/alice/workspace/vibe-planet', worktrees: [] }),
    });
  });
  await page.route('**/api/v1/workspaces', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces }) });
  });
  await page.route('**/api/v1/kanban/workspaces**', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) });
  });
  await page.route('**/api/v1/tasks', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks }) });
  });
  await page.route('**/api/v1/sessions', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [] }) });
  });
  await page.route('**/api/v1/local-history**', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [], errors: [] }) });
  });
  await page.route('**/api/v1/notifications**', async (route) => {
    const url = route.request().url();
    if (url.includes('/settings')) {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          settings: {
            in_app_enabled: true,
            toast_enabled: true,
            browser_push_enabled: false,
            web_push_enabled: false,
            notify_on_completed: true,
            notify_on_failed: true,
            notify_on_permission: true,
            sound_enabled: false,
          },
          vapid_public_key: '',
          web_push_configured: false,
          subscriptions: [],
        }),
      });
      return;
    }
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ notifications: [], unread_count: 0 }),
    });
  });
  await page.route('**/api/v1/terminals**', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ terminals: [] }) });
  });
  await page.route('**/api/v1/projects/*', async (route) => {
    const req = route.request();
    const method = req.method();
    const url = new URL(req.url());
    const id = decodeURIComponent(url.pathname.split('/').pop() || '');
    if (method === 'PUT') {
      const body = req.postDataJSON() as Record<string, any>;
      updatePayloads.push({ id, body });
      const idx = projects.findIndex((p) => p.id === id);
      if (idx === -1) {
        await route.fulfill({ status: 404, contentType: 'application/json', body: JSON.stringify({ error: 'not found' }) });
        return;
      }
      projects[idx] = {
        ...projects[idx],
        name: body.name,
        description: body.description || '',
        agent_id: body.agent_id || '',
        repo_path: body.repo_path || '',
        repo_url: body.repo_url || '',
        default_branch: body.default_branch || 'main',
        setup_script: body.setup_script || '',
        default_provider: body.default_provider || 'claude',
        updated_at: '2026-01-15T12:00:00Z',
      };
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(projects[idx]) });
      return;
    }
    if (method === 'DELETE') {
      deletedIds.push(id);
      const idx = projects.findIndex((p) => p.id === id);
      if (idx !== -1) projects.splice(idx, 1);
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ ok: true }) });
      return;
    }
    const found = projects.find((p) => p.id === id);
    if (!found) {
      await route.fulfill({ status: 404, contentType: 'application/json', body: JSON.stringify({ error: 'not found' }) });
      return;
    }
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(found) });
  });
  await page.route('**/api/v1/projects/remotes', async (route) => {
    remoteSyncCalls++;
    const p1 = projects.find((p) => p.id === 'proj-1');
    if (p1) {
      p1.repo_url = 'https://github.com/alice/vibe-planet.git';
      p1.default_branch = 'main';
    }
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        remotes: {
          'proj-1': {
            project_id: 'proj-1',
            project_name: 'vibe-planet',
            repo_url: 'https://github.com/alice/vibe-planet.git',
            github_repo: 'alice/vibe-planet',
            default_branch: 'main',
            source: 'git_remote',
          },
        },
      }),
    });
  });
  await page.route('**/api/v1/projects/discover', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        agents_queried: 1,
        projects: [
          {
            name: 'discovered-app',
            repo_path: '/home/alice/workspace/discovered-app',
            repo_url: 'https://github.com/alice/discovered-app.git',
            default_branch: 'main',
            default_provider: 'agy',
            sources: ['agy'],
            is_git_repo: true,
            in_allowed_roots: true,
            agent_id: 'agent-1',
            agent_name: 'devbox-linux',
            already_imported: false,
          },
        ],
      }),
    });
  });
  await page.route('**/api/v1/projects/import', async (route) => {
    const imported: MockProject = {
      id: 'proj-imported-1',
      agent_id: 'agent-1',
      name: 'discovered-app',
      description: '',
      repo_path: '/home/alice/workspace/discovered-app',
      repo_url: 'https://github.com/alice/discovered-app.git',
      default_branch: 'main',
      setup_script: '',
      default_provider: 'agy',
      import_source: 'agy',
      created_at: '2026-01-12T00:00:00Z',
      updated_at: '2026-01-12T00:00:00Z',
    };
    projects.unshift(imported);
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ imported: [imported], skipped: 0, agents_queried: 1 }),
    });
  });
  await page.route('**/api/v1/projects', async (route) => {
    const req = route.request();
    if (req.method() === 'POST') {
      const body = req.postDataJSON() as Record<string, any>;
      createPayloads.push(body);
      const created: MockProject = {
        id: `proj-created-${createPayloads.length}`,
        agent_id: body.agent_id || '',
        name: body.name,
        description: body.description || '',
        repo_path: body.repo_path || '',
        repo_url: body.repo_url || '',
        default_branch: body.default_branch || 'main',
        setup_script: body.setup_script || '',
        default_provider: body.default_provider || 'claude',
        import_source: '',
        created_at: '2026-01-14T00:00:00Z',
        updated_at: '2026-01-14T00:00:00Z',
      };
      projects.unshift(created);
      await route.fulfill({ status: 201, contentType: 'application/json', body: JSON.stringify(created) });
      return;
    }
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects }) });
  });

  return {
    projects,
    createPayloads,
    updatePayloads,
    deletedIds,
    getRemoteSyncCalls: () => remoteSyncCalls,
  };
}

test.describe('Projects Management', () => {
  test('lists, searches, filters, creates, edits, syncs remotes, imports, and deletes projects', async ({ page }) => {
    const state = await setupProjectsApp(page);
    await page.goto('/#projects');

    // Top-level Projects view renders both projects and counts
    await expect(page.getByTestId('projects-page')).toBeVisible();
    await expect(page.getByTestId('project-card-proj-1')).toBeVisible();
    await expect(page.getByTestId('project-card-proj-2')).toBeVisible();
    await expect(page.getByTestId('project-card-proj-1')).toContainText('vibe-planet');
    await expect(page.getByTestId('project-card-proj-1')).toContainText('2 tasks');
    await expect(page.getByTestId('project-card-proj-1')).toContainText('1 worktree');

    // Search & filter
    const searchInput = page.getByTestId('projects-search-input');
    await searchInput.fill('edge proxy');
    await expect(page.getByTestId('project-card-proj-2')).toBeVisible();
    await expect(page.getByTestId('project-card-proj-1')).toHaveCount(0);
    await searchInput.fill('');

    await page.getByTestId('projects-provider-filter').selectOption('claude');
    await expect(page.getByTestId('project-card-proj-1')).toBeVisible();
    await expect(page.getByTestId('project-card-proj-2')).toHaveCount(0);
    await page.getByTestId('projects-provider-filter').selectOption('');

    // Create a new project with all fields
    await page.getByTestId('projects-new-btn').click();
    const modal = page.getByTestId('project-form-modal');
    await expect(modal).toBeVisible();
    await modal.getByLabel(/Project Name/i).fill('billing-worker');
    await modal.getByLabel(/Description/i).fill('Stripe invoice processor');
    await modal.getByLabel(/Default Agent/i).selectOption('agent-1');
    await modal.getByPlaceholder(/\/workspace\/my-repo|\/home\/user/i).fill('/home/alice/workspace/billing-worker');
    await modal.getByLabel(/Git Repository URL/i).fill('https://github.com/alice/billing-worker.git');
    await modal.getByLabel(/Default Branch/i).fill('release');
    await modal.getByLabel(/Default Provider/i).selectOption('agy');
    await modal.getByLabel(/Setup Script/i).fill('go mod download');
    await modal.getByTestId('project-form-submit').click();

    await expect(modal).toHaveCount(0);
    expect(state.createPayloads).toHaveLength(1);
    expect(state.createPayloads[0]).toMatchObject({
      name: 'billing-worker',
      description: 'Stripe invoice processor',
      agent_id: 'agent-1',
      repo_path: '/home/alice/workspace/billing-worker',
      repo_url: 'https://github.com/alice/billing-worker.git',
      default_branch: 'release',
      default_provider: 'agy',
      setup_script: 'go mod download',
    });
    await expect(page.getByTestId('project-card-proj-created-1')).toBeVisible();

    // Edit existing project
    await page.getByTestId('project-edit-proj-1').click();
    await expect(modal).toBeVisible();
    await modal.getByLabel(/Project Name/i).fill('vibe-planet-core');
    await modal.getByLabel(/Default Branch/i).fill('trunk');
    await modal.getByLabel(/Setup Script/i).fill('npm --prefix web ci && go test ./...');
    await modal.getByTestId('project-form-submit').click();

    await expect(modal).toHaveCount(0);
    expect(state.updatePayloads).toHaveLength(1);
    expect(state.updatePayloads[0].id).toBe('proj-1');
    expect(state.updatePayloads[0].body).toMatchObject({
      name: 'vibe-planet-core',
      default_branch: 'trunk',
      setup_script: 'npm --prefix web ci && go test ./...',
    });
    await expect(page.getByTestId('project-card-proj-1')).toContainText('vibe-planet-core');
    await expect(page.getByTestId('project-card-proj-1')).toContainText('trunk');

    // Sync Git Remotes
    await page.getByTestId('projects-sync-remotes-btn').click();
    await expect.poll(() => state.getRemoteSyncCalls()).toBe(1);

    // Import from local agent tools
    await page.getByTestId('projects-import-btn').click();
    await expect(page.getByText('discovered-app', { exact: true })).toBeVisible();
    await page.getByRole('button', { name: /件をインポート/ }).click();
    await page.getByText('閉じる', { exact: true }).click();
    await expect(page.getByTestId('project-card-proj-imported-1')).toBeVisible();

    // Delete project with cascade warning for associated tasks & workspaces
    await page.getByTestId('project-delete-proj-1').click();
    const deleteModal = page.getByTestId('project-delete-modal');
    await expect(deleteModal).toBeVisible();
    await expect(deleteModal).toContainText('vibe-planet-core');
    await expect(deleteModal).toContainText('2');
    await expect(deleteModal).toContainText('1');
    await deleteModal.getByTestId('project-delete-confirm').click();

    await expect(deleteModal).toHaveCount(0);
    expect(state.deletedIds).toEqual(['proj-1']);
    await expect(page.getByTestId('project-card-proj-1')).toHaveCount(0);
  });

  test('launches Chat preselected with project settings and Shell from project card', async ({ page }) => {
    await setupProjectsApp(page);
    await page.goto('/#projects');

    await page.getByTestId('project-open-chat-proj-1').click();
    await expect(page).toHaveURL(/#chat$/);
    await expect(page.getByLabel('Project')).toHaveValue('proj-1');

    // Navigate back to Projects via top navigation
    await page.getByRole('button', { name: /Projects/i }).click();
    await expect(page).toHaveURL(/#projects$/);
    await expect(page.getByTestId('projects-page')).toBeVisible();

    // Open Shell from project card
    await page.getByTestId('project-open-shell-proj-1').click();
    await expect(page).toHaveURL(/#shell$/);
  });

  // @owasp OWASP-A05-05, ASVS-V03-08
  test('blocks javascript: repo_url links and enforces noopener noreferrer on external project links', async ({ page }) => {
    await page.addInitScript(() => {
      (window as any).__xssTriggered = false;
    });
    await setupProjectsApp(page, {
      initialProjects: [
        {
          id: 'proj-safe',
          agent_id: 'agent-1',
          name: '<img src=x onerror="window.__xssTriggered=true">',
          description: '<script>window.__xssTriggered=true</script>',
          repo_path: '/home/alice/workspace/safe',
          repo_url: 'https://github.com/alice/safe-repo',
          default_branch: 'main',
          setup_script: '',
          default_provider: 'claude',
          created_at: '2026-01-01T00:00:00Z',
          updated_at: '2026-01-10T10:00:00Z',
        },
        {
          id: 'proj-evil',
          agent_id: 'agent-1',
          name: 'evil-link-project',
          description: 'Contains javascript URL',
          repo_path: '/home/alice/workspace/evil',
          repo_url: "javascript:window.__xssTriggered=true",
          default_branch: 'main',
          setup_script: '',
          default_provider: 'claude',
          created_at: '2026-01-01T00:00:00Z',
          updated_at: '2026-01-09T10:00:00Z',
        },
      ],
    });
    await page.goto('/#projects');

    // Safe https link has target=_blank and rel="noopener noreferrer"
    const safeLink = page.getByTestId('project-card-proj-safe').locator('a[href="https://github.com/alice/safe-repo"]');
    await expect(safeLink).toBeVisible();
    await expect(safeLink).toHaveAttribute('target', '_blank');
    await expect(safeLink).toHaveAttribute('rel', /noopener/);
    await expect(safeLink).toHaveAttribute('rel', /noreferrer/);

    // javascript: URL must never be rendered as a clickable anchor
    const evilLinks = page.getByTestId('project-card-proj-evil').locator('a');
    await expect(evilLinks).toHaveCount(0);

    // Client-side form rejects javascript: URL
    await page.getByTestId('projects-new-btn').click();
    const modal = page.getByTestId('project-form-modal');
    await modal.getByLabel(/Project Name/i).fill('bad-url-test');
    await modal.getByLabel(/Git Repository URL/i).fill('javascript:alert(1)');
    await modal.getByTestId('project-form-submit').click();
    await expect(modal).toBeVisible();
    await expect(modal).toContainText(/http|https|ssh|URL/i);

    const triggered = await page.evaluate(() => Boolean((window as any).__xssTriggered));
    expect(triggered).toBe(false);
  });
});
