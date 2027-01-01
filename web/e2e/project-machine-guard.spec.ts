import { expect, Page, test } from '@playwright/test';

const AGENTS = [
  {
    id: 'agent-a',
    name: 'remote-alpha',
    hostname: 'alpha.local',
    os: 'linux',
    arch: 'amd64',
    version: '0.1.28',
    providers: ['agy', 'claude', 'shell'],
    allowed_roots: ['/home/elda/workspace'],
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
    version: '0.1.28',
    providers: ['agy', 'claude', 'shell'],
    allowed_roots: ['/home/elda/workspace', '/Users/beta/code'],
    status: 'online',
    connection_mode: 'mtls',
    created_at: '2026-12-20T00:00:00Z',
  },
];

const PROJECTS = [
  {
    id: 'proj-a-pinned',
    agent_id: 'agent-a',
    name: 'alpha-only',
    description: 'Only on alpha',
    repo_path: '/home/elda/workspace/alpha-only',
    repo_url: '',
    default_branch: 'main',
    setup_script: '',
    default_provider: 'agy',
    import_source: 'agy',
    created_at: '2026-12-20T00:00:00Z',
    updated_at: '2026-12-21T00:00:00Z',
  },
  {
    id: 'proj-b-pinned',
    agent_id: 'agent-b',
    name: 'beta-only',
    description: 'Only on beta',
    repo_path: '/home/elda/workspace/beta-only',
    repo_url: '',
    default_branch: 'main',
    setup_script: '',
    default_provider: 'agy',
    import_source: 'agy',
    created_at: '2026-12-20T00:00:00Z',
    updated_at: '2026-12-21T00:00:00Z',
  },
  {
    id: 'proj-unassigned-beta',
    agent_id: '',
    name: 'unassigned-beta-repo',
    description: 'Unassigned project that only exists on beta',
    repo_path: '/home/elda/workspace/unassigned-on-beta',
    repo_url: '',
    default_branch: 'main',
    setup_script: '',
    default_provider: 'agy',
    import_source: '',
    created_at: '2026-12-20T00:00:00Z',
    updated_at: '2026-12-21T00:00:00Z',
  },
  {
    id: 'proj-unassigned-beta-root',
    agent_id: '',
    name: 'beta-mac-app',
    description: 'Unassigned project under beta-only root',
    repo_path: '/Users/beta/code/beta-mac-app',
    repo_url: '',
    default_branch: 'main',
    setup_script: '',
    default_provider: 'agy',
    import_source: '',
    created_at: '2026-12-20T00:00:00Z',
    updated_at: '2026-12-21T00:00:00Z',
  },
  {
    id: 'proj-unassigned-nowhere',
    agent_id: '',
    name: 'orphaned-repo',
    description: 'Unassigned project outside all online roots',
    repo_path: '/opt/nowhere/orphaned-repo',
    repo_url: '',
    default_branch: 'main',
    setup_script: '',
    default_provider: 'agy',
    import_source: '',
    created_at: '2026-12-20T00:00:00Z',
    updated_at: '2026-12-21T00:00:00Z',
  },
];

const EXISTING_DIRS_BY_AGENT: Record<string, Set<string>> = {
  'agent-a': new Set(['/home/elda/workspace', '/home/elda/workspace/alpha-only']),
  'agent-b': new Set([
    '/home/elda/workspace',
    '/home/elda/workspace/beta-only',
    '/home/elda/workspace/unassigned-on-beta',
    '/Users/beta/code',
    '/Users/beta/code/beta-mac-app',
  ]),
};

async function setupGuardApp(
  page: Page,
  opts?: {
    tasks?: any[];
    sessions?: any[];
    agents?: any[];
    fsListDelayMs?: number;
    fsListGate?: () => Promise<void>;
  }
) {
  const sessionPosts: any[] = [];
  const promptPosts: Array<{ sessionId: string; body: any }> = [];
  const terminalWSUrls: string[] = [];
  const activeAgents = opts?.agents || AGENTS;
  const activeSessions = opts?.sessions || [];

  await page.routeWebSocket('**/api/v1/events/ws**', () => {});
  await page.routeWebSocket('**/api/v1/ws**', () => {});
  await page.routeWebSocket('**/api/v1/agents/*/terminal**', (ws) => {
    terminalWSUrls.push(ws.url());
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
    if (path === '/api/v1/auth/config') {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ oidc_enabled: false, passkey_enabled: false }),
      });
    }
    if (path === '/api/v1/settings/user') {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ settings: {} }),
      });
    }
    if (path === '/api/v1/agents') {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ agents: activeAgents, releases: [], server_version: '0.1.28' }),
      });
    }
    if (path === '/api/v1/projects') {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ projects: PROJECTS }),
      });
    }
    if (path === '/api/v1/workspaces') {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ workspaces: [] }),
      });
    }
    if (path === '/api/v1/kanban/workspaces') {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ workspaces: [] }),
      });
    }
    if (path === '/api/v1/tasks') {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ tasks: opts?.tasks || [] }),
      });
    }
    if (path === '/api/v1/sessions' && method === 'GET') {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ sessions: activeSessions }),
      });
    }
    const promptMatch = path.match(/^\/api\/v1\/sessions\/([^/]+)\/prompt$/);
    if (promptMatch && method === 'POST') {
      const body = req.postDataJSON();
      promptPosts.push({ sessionId: decodeURIComponent(promptMatch[1]), body });
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ ok: true }),
      });
    }
    if (path === '/api/v1/sessions' && method === 'POST') {
      const body = req.postDataJSON();
      sessionPosts.push(body);
      const created = {
        id: `sess-${sessionPosts.length}`,
        project_id: body.project_id || '',
        agent_id: body.agent_id || 'agent-b',
        task_id: body.task_id || '',
        work_dir: body.work_dir || '',
        provider: body.provider || 'agy',
        title: body.title || body.prompt || 'New session',
        status: 'running',
        prompt: body.prompt || '',
        created_at: '2026-12-30T10:00:00Z',
        updated_at: '2026-12-30T10:00:00Z',
      };
      return route.fulfill({
        status: 201,
        contentType: 'application/json',
        body: JSON.stringify(created),
      });
    }
    if (path.endsWith('/events')) {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ events: [] }),
      });
    }
    if (path === '/api/v1/local-sessions' || path === '/api/v1/local-history') {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ sessions: [], errors: [] }),
      });
    }
    if (path === '/api/v1/notifications') {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ notifications: [], unread_count: 0 }),
      });
    }
    if (path === '/api/v1/terminals') {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ terminals: [] }),
      });
    }
    const fsListMatch = path.match(/^\/api\/v1\/agents\/([^/]+)\/fs\/list$/);
    if (fsListMatch) {
      if (opts?.fsListGate) {
        await opts.fsListGate();
      } else if (opts?.fsListDelayMs && opts.fsListDelayMs > 0) {
        await new Promise((resolve) => setTimeout(resolve, opts.fsListDelayMs));
      }
      const agentId = decodeURIComponent(fsListMatch[1]);
      const dir = (url.searchParams.get('path') || '').replace(/\/+$/, '');
      const ag = activeAgents.find((a) => a.id === agentId);
      const exists = Boolean(EXISTING_DIRS_BY_AGENT[agentId]?.has(dir));
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          path: dir,
          exists,
          allowed_roots: ag?.allowed_roots || [],
          entries: [],
        }),
      });
    }
    if (path.includes('/git/worktrees')) {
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
    if (path.includes('/models')) {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ provider: 'agy', models: [] }),
      });
    }
    if (path.includes('/commands')) {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ provider: 'agy', triggers: ['/'], commands: [] }),
      });
    }
    if (path.includes('/quota')) {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ provider: 'agy', supported: false, available: false, groups: [] }),
      });
    }
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({}),
    });
  });

  return { sessionPosts, promptPosts, terminalWSUrls };
}

test.describe('Project-machine existence guard', () => {
  test('ChatPage blocks opening shell/files and sending when project directory does not exist on selected machine', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    const { sessionPosts } = await setupGuardApp(page);
    await page.goto('/#chat');

    const agentSelect = page.getByLabel('Agent');
    const projectSelect = page.getByLabel('Project');
    const composer = page.getByTestId('chat-composer-input');

    // Select agent-a and an unassigned project whose directory only exists on agent-b
    await agentSelect.selectOption('agent-a');
    await projectSelect.selectOption('proj-unassigned-beta');

    // Warning banner must appear and shell/files/send must be blocked
    const banner = page.getByTestId('chat-target-unavailable-banner');
    await expect(banner).toBeVisible();
    await expect(banner).toContainText('remote-alpha');
    await expect(banner).toContainText('/home/elda/workspace/unassigned-on-beta');

    await expect(page.getByTestId('newchat-open-shell')).toBeDisabled();
    await expect(page.getByTestId('newchat-open-files')).toBeDisabled();

    await composer.fill('このプロジェクトを確認して');
    const sendButton = composer.locator('xpath=ancestor::form').locator('button[type="submit"]');
    await expect(sendButton).toBeDisabled();
    expect(sessionPosts).toHaveLength(0);

    // Switch to agent-b where the directory exists -> banner clears and shell/files/send unlock
    await agentSelect.selectOption('agent-b');
    await expect(banner).toHaveCount(0);
    await expect(page.getByTestId('newchat-open-shell')).toBeEnabled();
    await expect(page.getByTestId('newchat-open-files')).toBeEnabled();
    await expect(sendButton).toBeEnabled();

    await sendButton.click();
    await expect.poll(() => sessionPosts.length).toBe(1);
    expect(sessionPosts[0].agent_id).toBe('agent-b');
    expect(sessionPosts[0].project_id).toBe('proj-unassigned-beta');
    expect(sessionPosts[0].work_dir).toBe('/home/elda/workspace/unassigned-on-beta');
  });

  test('ChatPage keeps pinned project bound to its assigned agent while keeping Agent on Auto', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    const { terminalWSUrls } = await setupGuardApp(page);
    await page.goto('/#chat');

    const agentSelect = page.getByLabel('Agent');
    const projectSelect = page.getByLabel('Project');

    // Pick beta-only project while Agent is Auto ("") -> stays Auto and resolves to agent-b (never agent-a)
    await expect(agentSelect).toHaveValue('');
    await projectSelect.selectOption('proj-b-pinned');
    await expect(agentSelect).toHaveValue('');
    await expect(agentSelect.locator('option[value=""]')).toContainText('remote-beta');
    await expect(page.getByTestId('chat-target-unavailable-banner')).toHaveCount(0);
    await expect(page.getByTestId('newchat-open-shell')).toBeEnabled();

    // Clicking inline Shell must open on agent-b, never agent-a
    await page.getByTestId('newchat-open-shell').click();
    await expect.poll(() => terminalWSUrls.length).toBeGreaterThan(0);
    expect(terminalWSUrls[0]).toContain('/api/v1/agents/agent-b/terminal');

    // Switching directly to alpha-only project on agent-a works without changing Agent dropdown
    await projectSelect.selectOption('proj-a-pinned');
    await expect(agentSelect).toHaveValue('');
    await expect(agentSelect.locator('option[value=""]')).toContainText('remote-alpha');
    await expect(page.getByTestId('chat-target-unavailable-banner')).toHaveCount(0);
  });

  test('ProjectsPage Shell resolves unassigned project to matching allowed_roots agent and disables when no agent matches', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    const { terminalWSUrls } = await setupGuardApp(page);
    await page.goto('/#projects');

    // Unassigned project under /Users/beta/code -> must target remote-beta (NOT remote-alpha)
    const betaRootShellBtn = page.getByTestId('project-open-shell-proj-unassigned-beta-root');
    await expect(betaRootShellBtn).toBeEnabled();
    await expect(betaRootShellBtn).toHaveAttribute('title', /remote-beta/);

    // Unassigned project under /opt/nowhere -> must be disabled because no online agent allows that root
    const orphanedShellBtn = page.getByTestId('project-open-shell-proj-unassigned-nowhere');
    await expect(orphanedShellBtn).toBeDisabled();

    // Clicking Shell for beta-mac-app must open terminal WS on agent-b
    await betaRootShellBtn.click();
    await expect.poll(() => terminalWSUrls.length).toBeGreaterThan(0);
    expect(terminalWSUrls[0]).toContain('/api/v1/agents/agent-b/terminal');
  });

  test('ProjectsPage Chat launch on unassigned project does not carry over stale agent from previous chat', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await setupGuardApp(page);
    await page.goto('/#chat');

    // First select agent-a on ChatPage
    await page.getByLabel('Agent').selectOption('agent-a');
    await expect(page.getByLabel('Agent')).toHaveValue('agent-a');

    // Navigate via SPA tab to ProjectsPage (preserving mounted React state) and click Chat on unassigned project
    await page.getByRole('button', { name: /Projects/i }).first().click();
    await page.getByTestId('project-open-chat-proj-unassigned-beta').click();

    // Must not keep stale agent-a pinned in the Agent selector
    await expect(page.getByLabel('Agent')).toHaveValue('');
    await expect(page.getByLabel('Project')).toHaveValue('proj-unassigned-beta');

    // Also launching a pinned project from ProjectsPage keeps Agent on Auto while targeting its assigned agent
    await page.getByRole('button', { name: /Projects/i }).first().click();
    await page.getByTestId('project-open-chat-proj-b-pinned').click();
    await expect(page.getByLabel('Agent')).toHaveValue('');
    await expect(page.getByLabel('Agent').locator('option[value=""]')).toContainText('remote-beta');
    await expect(page.getByLabel('Project')).toHaveValue('proj-b-pinned');
  });

  test('KanbanPage Task Chat sends project assigned agent instead of stale mismatched task target_agent_id', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    const { sessionPosts } = await setupGuardApp(page, {
      tasks: [
        {
          id: 'task-beta-1',
          project_id: 'proj-b-pinned',
          title: 'Fix beta mobile crash',
          description: 'Crash on startup',
          status: 'todo',
          priority: 'high',
          labels: [],
          target_agent_id: 'agent-a', // stale wrong machine!
          target_provider: 'agy',
          agent_status: 'idle',
          created_at: '2026-12-30T09:00:00Z',
          updated_at: '2026-12-30T09:00:00Z',
        },
      ],
    });
    await page.goto('/#kanban');

    await page.getByText('Fix beta mobile crash').click();
    const drawer = page.getByTestId('task-detail-drawer');
    await expect(drawer).toBeVisible();

    const chatInput = drawer.getByTestId('task-chat-input');
    await chatInput.fill('原因を調査して');
    await drawer.getByTestId('task-chat-send-btn').click();

    await expect.poll(() => sessionPosts.length).toBe(1);
    expect(sessionPosts[0].agent_id).toBe('agent-b');
    expect(sessionPosts[0].project_id).toBe('proj-b-pinned');
  });

  test('ChatPage still blocks sending when Working directory input is cleared while project directory is missing on machine', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    const { sessionPosts } = await setupGuardApp(page);
    await page.goto('/#chat');

    const agentSelect = page.getByLabel('Agent');
    const projectSelect = page.getByLabel('Project');
    const workDirInput = page.getByLabel('Working directory');
    const composer = page.getByTestId('chat-composer-input');
    const sendButton = page.getByTestId('chat-send-btn');

    await agentSelect.selectOption('agent-a');
    await projectSelect.selectOption('proj-unassigned-beta');
    await expect(page.getByTestId('chat-target-unavailable-banner')).toBeVisible();

    // Clear working directory input while keeping proj-unassigned-beta selected -> must STILL stay blocked!
    await workDirInput.fill('');
    await expect(page.getByTestId('chat-target-unavailable-banner')).toBeVisible();

    await composer.fill('ディレクトリ空欄で送信テスト');
    await expect(sendButton).toBeDisabled();
    await composer.press('Control+Enter');
    expect(sessionPosts).toHaveLength(0);
  });

  test('ChatPage Auto Agent resolves unassigned project to matching machine and blocks when no online machine has folder', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    const { sessionPosts } = await setupGuardApp(page);
    await page.goto('/#chat');

    const agentSelect = page.getByLabel('Agent');
    const projectSelect = page.getByLabel('Project');
    const composer = page.getByTestId('chat-composer-input');
    const sendButton = page.getByTestId('chat-send-btn');

    // Auto agent + proj-unassigned-beta (exists on agent-b, not agent-a) -> resolves to agent-b and unlocks send!
    await expect(agentSelect).toHaveValue('');
    await projectSelect.selectOption('proj-unassigned-beta');
    await expect(page.getByTestId('chat-target-unavailable-banner')).toHaveCount(0);
    await composer.fill('auto agent test');
    await expect(sendButton).toBeEnabled();

    // Auto agent + proj-unassigned-nowhere (exists on NO online machine) -> blocks send!
    await projectSelect.selectOption('proj-unassigned-nowhere');
    await expect(page.getByTestId('chat-target-unavailable-banner')).toBeVisible();
    await expect(sendButton).toBeDisabled();
    await composer.press('Control+Enter');
    expect(sessionPosts).toHaveLength(0);
  });

  test('ChatPage disables sending while directory existence check is in-flight', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    let releaseFsList!: () => void;
    const fsListPending = new Promise<void>((resolve) => {
      releaseFsList = resolve;
    });
    const { sessionPosts } = await setupGuardApp(page, {
      fsListGate: () => fsListPending,
    });
    await page.goto('/#chat');

    const agentSelect = page.getByLabel('Agent');
    const projectSelect = page.getByLabel('Project');
    const composer = page.getByTestId('chat-composer-input');
    const sendButton = page.getByTestId('chat-send-btn');

    await composer.fill('確認中に送れてはいけない');
    await agentSelect.selectOption('agent-a');
    await projectSelect.selectOption('proj-unassigned-beta');

    // While /fs/list is held open (in-flight), send MUST already be disabled and banner not yet shown
    await expect(sendButton).toBeDisabled();
    await expect(page.getByTestId('chat-target-unavailable-banner')).toHaveCount(0);
    await composer.press('Control+Enter');
    expect(sessionPosts).toHaveLength(0);

    // Release /fs/list -> resolves as missing -> banner appears and send stays disabled
    releaseFsList();
    await expect(page.getByTestId('chat-target-unavailable-banner')).toBeVisible();
    await expect(sendButton).toBeDisabled();
  });

  test('ChatPage blocks queuing when offline machine allowed_roots cannot contain selected project directory', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    const offlineAgents = [
      { ...AGENTS[0], status: 'offline' },
      AGENTS[1],
    ];
    const { sessionPosts } = await setupGuardApp(page, { agents: offlineAgents });
    await page.goto('/#chat');

    const agentSelect = page.getByLabel('Agent');
    const projectSelect = page.getByLabel('Project');
    const composer = page.getByTestId('chat-composer-input');
    const sendButton = page.getByTestId('chat-send-btn');

    // agent-a is offline with allowed_roots ['/home/elda/workspace'], proj-unassigned-beta-root is '/Users/beta/code/beta-mac-app'
    await agentSelect.selectOption('agent-a');
    await projectSelect.selectOption('proj-unassigned-beta-root');

    await expect(page.getByTestId('chat-target-unavailable-banner')).toBeVisible();
    await composer.fill('オフラインの別マシンにはキューも積めないはず');
    await expect(sendButton).toBeDisabled();
    await composer.press('Control+Enter');
    expect(sessionPosts).toHaveLength(0);
  });

  test('ChatPage blocks sending follow-up message in existing managed session when directory is missing on machine', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    const { promptPosts } = await setupGuardApp(page, {
      sessions: [
        {
          id: 'sess-missing-dir',
          project_id: 'proj-unassigned-beta',
          agent_id: 'agent-a',
          work_dir: '/home/elda/workspace/unassigned-on-beta',
          provider: 'agy',
          title: 'Missing folder session',
          status: 'completed',
          prompt: 'initial',
          created_at: '2026-12-30T10:00:00Z',
          updated_at: '2026-12-30T10:00:00Z',
        },
      ],
    });
    await page.goto('/#chat');

    await page.getByText('Missing folder session').first().click();

    const banner = page.getByTestId('chat-target-unavailable-banner');
    await expect(banner).toBeVisible();
    await expect(banner).toContainText('remote-alpha');

    const composer = page.getByTestId('chat-composer-input');
    const sendButton = page.getByTestId('chat-send-btn');
    await composer.fill('続きを送れるか検証');
    await expect(sendButton).toBeDisabled();
    await composer.press('Control+Enter');
    expect(promptPosts).toHaveLength(0);
  });

  test('KanbanPage Task Chat blocks sending when project directory does not exist on target machine', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    const { sessionPosts } = await setupGuardApp(page, {
      tasks: [
        {
          id: 'task-missing-dir',
          project_id: 'proj-unassigned-beta',
          title: 'Check missing folder task',
          description: 'Repo does not exist on agent-a',
          status: 'todo',
          priority: 'high',
          labels: [],
          target_agent_id: 'agent-a', // folder only exists on agent-b
          target_provider: 'agy',
          agent_status: 'idle',
          created_at: '2026-12-30T09:00:00Z',
          updated_at: '2026-12-30T09:00:00Z',
        },
      ],
    });
    await page.goto('/#kanban');

    await page.getByText('Check missing folder task').click();
    const drawer = page.getByTestId('task-detail-drawer');
    await expect(drawer).toBeVisible();

    const banner = drawer.getByTestId('task-chat-target-unavailable-banner');
    await expect(banner).toBeVisible();
    await expect(banner).toContainText('remote-alpha');

    const chatInput = drawer.getByTestId('task-chat-input');
    const sendBtn = drawer.getByTestId('task-chat-send-btn');
    await chatInput.fill('フォルダがないのに送れるか確認');
    await expect(sendBtn).toBeDisabled();
    await chatInput.press('Enter');
    expect(sessionPosts).toHaveLength(0);
  });
});
