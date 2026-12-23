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

const onlineAgent = {
  id: 'agent-1',
  name: 'devbox-main',
  hostname: 'devbox-main.local',
  os: 'linux',
  arch: 'amd64',
  version: '0.1.27',
  providers: ['claude', 'codex', 'shell'],
  allowed_roots: ['/home/dev/repo'],
  status: 'online',
  connection_mode: 'mtls',
  created_at: '2026-01-01T00:00:00Z',
};

const offlineAgent = {
  id: 'agent-offline',
  name: 'laptop-sleep',
  hostname: 'laptop.local',
  os: 'darwin',
  arch: 'arm64',
  version: '0.1.27',
  providers: ['claude', 'shell'],
  allowed_roots: ['/Users/dev/app'],
  status: 'offline',
  connection_mode: 'mtls',
  created_at: '2026-01-01T00:00:00Z',
};

const mockProjects = [
  {
    id: 'proj-1',
    name: 'vibe-planet',
    repo_path: '/home/dev/repo',
    repo_url: 'https://github.com/octocat/vibe-planet.git',
    agent_id: 'agent-1',
    default_branch: 'main',
    default_provider: 'claude',
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
  },
];

const mockWorktrees = [
  {
    path: '/home/dev/repo',
    branch: 'main',
    head: '1111111',
    is_main: true,
    is_managed: false,
    is_current: true,
    dirty: false,
  },
  {
    path: '/home/dev/.vibe-planet/worktrees/repo-feat-shell',
    branch: 'feat/shell',
    head: '2222222',
    is_main: false,
    is_managed: true,
    is_current: false,
    dirty: true,
    changed_files: 2,
    ahead: 1,
    behind: 0,
  },
];

function toB64(text: string): string {
  return Buffer.from(text, 'utf8').toString('base64');
}

interface MockOptions {
  agents?: any[];
  projects?: any[];
  sessions?: any[];
  localSessions?: any[];
  localDetailById?: Record<string, any>;
  worktrees?: any[];
}

async function setupMocks(page: Page, opts: MockOptions = {}) {
  const agents = opts.agents ?? [onlineAgent, offlineAgent];
  const projects = opts.projects ?? mockProjects;
  const sessions = opts.sessions ?? [];
  const localSessions = opts.localSessions ?? [];
  const worktrees = opts.worktrees ?? mockWorktrees;
  const wsConnections: { url: string; parsed: URL; termId: string }[] = [];
  const deletedTerminalIds: string[] = [];
  let termCounter = 0;

  await page.routeWebSocket('**/api/v1/ws/events**', () => {});
  await page.route('**/api/v1/auth/config', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(mockAuthConfig) })
  );
  await page.route('**/api/v1/auth/me', (r) =>
    r.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ user: mockUser, has_password: true }),
    })
  );
  await page.route('**/api/v1/projects', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects }) })
  );
  await page.route('**/api/v1/agents', (r) =>
    r.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ agents, releases: [], server_version: '0.1.27' }),
    })
  );
  await page.route('**/api/v1/workspaces', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/kanban/workspaces**', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/tasks', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: [] }) })
  );
  await page.route('**/api/v1/sessions', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions }) })
  );
  await page.route('**/api/v1/sessions/*/events**', (r) =>
    r.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        events: [
          {
            id: 1,
            session_id: 'sess-1',
            kind: 'user_prompt',
            payload: { text: 'Check tests' },
            created_at: '2026-12-20T00:00:00Z',
          },
          {
            id: 2,
            session_id: 'sess-1',
            kind: 'assistant_message',
            payload: { text: 'All tests passed.' },
            created_at: '2026-12-20T00:00:01Z',
          },
        ],
      }),
    })
  );
  await page.route('**/api/v1/local-history**', (r) =>
    r.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ sessions: localSessions, errors: [] }),
    })
  );
  await page.route('**/api/v1/agents/*/local-history/session**', (r) => {
    const url = new URL(r.request().url());
    const sid = url.searchParams.get('session_id') || '';
    const detail = opts.localDetailById?.[sid] || localSessions.find((s) => s.id === sid) || null;
    return r.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        session: detail,
        events: [
          { id: 'e1', kind: 'user', text: 'Inspect worktree', created_at: '2026-12-20T00:00:00Z' },
          { id: 'e2', kind: 'assistant', text: 'Ready.', created_at: '2026-12-20T00:00:01Z' },
        ],
        version: 'v1',
      }),
    });
  });
  await page.route('**/api/v1/notifications**', (r) =>
    r.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ notifications: [], unread_count: 0 }),
    })
  );
  await page.route('**/api/v1/agents/*/models**', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ models: [] }) })
  );
  await page.route('**/api/v1/agents/*/commands**', (r) =>
    r.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ provider: 'claude', triggers: ['/', '@'], commands: [] }),
    })
  );
  await page.route('**/api/v1/agents/*/quota**', (r) =>
    r.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ supported: false, available: false, groups: [] }),
    })
  );
  await page.route('**/api/v1/agents/*/git/changes**', (r) =>
    r.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ is_git_repo: true, repo_root: '/home/dev/repo', branch: 'main', files: [] }),
    })
  );
  await page.route('**/api/v1/agents/*/git/worktrees**', (r) => {
    const u = new URL(r.request().url());
    const wd = u.searchParams.get('work_dir') || '/home/dev/repo';
    const adjusted = worktrees.map((w) => ({ ...w, is_current: w.path === wd }));
    return r.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        is_git_repo: true,
        repo_root: '/home/dev/repo',
        default_branch: 'main',
        agent_worktree_mode: 'managed',
        branches: ['main', 'feat/shell'],
        worktrees: adjusted,
      }),
    });
  });
  await page.route('**/api/v1/agents/*/git/worktrees/compare**', (r) => {
    const u = new URL(r.request().url());
    const wd = u.searchParams.get('work_dir') || '/home/dev/repo';
    const matched = worktrees.find((w) => w.path === wd) || worktrees[0];
    return r.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        repo_root: '/home/dev/repo',
        worktree_path: wd,
        branch: matched?.branch || 'main',
        base_branch: 'main',
        ahead: matched?.ahead || 0,
        behind: 0,
        dirty: Boolean(matched?.dirty),
        commits: [],
        files: [],
        raw_diff: '',
      }),
    });
  });
  await page.route('**/api/v1/settings/user', (r) =>
    r.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        review: {
          auto_commit_on_apply: false,
          auto_commit_message_mode: 'auto',
          auto_commit_message_language: 'auto',
          auto_commit_message_provider: '',
          auto_commit_message_template: 'chore: apply reviewed changes ({count} files)',
          sensitive_filter_enabled: true,
          filter_new_files_only: true,
          disabled_preset_categories: [],
          custom_deny_patterns: [],
          custom_allow_patterns: [],
        },
        worktree: {
          location_mode: 'managed',
          custom_base_dir: '',
          default_branch_prefix: 'vp/',
          default_merge_strategy: 'merge',
          auto_delete_branch_on_remove: false,
        },
        presets: [],
      }),
    })
  );
  await page.route('**/api/v1/terminals', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ terminals: [] }) })
  );
  await page.route('**/api/v1/terminals/*', (r) => {
    if (r.request().method() === 'DELETE') {
      const id = decodeURIComponent(r.request().url().split('/').pop() || '');
      deletedTerminalIds.push(id);
      return r.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ closed: true, terminal_id: id }),
      });
    }
    return r.continue();
  });

  await page.routeWebSocket('**/api/v1/agents/*/terminal/ws**', (ws) => {
    const url = ws.url();
    const parsed = new URL(url);
    const reqTermId = parsed.searchParams.get('terminal_id');
    const assignedId = reqTermId || `term-chat-${++termCounter}`;
    const workDir = parsed.searchParams.get('work_dir') || '/home/dev/repo';
    wsConnections.push({ url, parsed, termId: assignedId });

    ws.send(
      JSON.stringify({
        type: 'ready',
        terminal_id: assignedId,
        reattached: Boolean(reqTermId),
        replay_b64: reqTermId ? toB64(`reattached:${workDir}\r\n`) : undefined,
        seq: reqTermId ? 20 : 0,
        cols: 100,
        rows: 24,
        work_dir: workDir,
      })
    );
    ws.send(
      JSON.stringify({
        data_b64: toB64(`$ pwd\r\n${workDir}\r\n`),
        seq: reqTermId ? 25 : 10,
      })
    );
  });

  return { wsConnections, deletedTerminalIds };
}

test.describe('Chat Screen Inline Shell', () => {
  test('opens shell from New Chat for selected project and existing git worktrees', async ({ page }) => {
    const { wsConnections, deletedTerminalIds } = await setupMocks(page);

    await page.goto('/#chat');

    // Select the project on New Chat
    await page.getByLabel('Project').selectOption('proj-1');

    // Click Shell button in New Chat target card -> opens inline shell drawer on project repo_path
    const newChatShellBtn = page.getByTestId('newchat-open-shell');
    await expect(newChatShellBtn).toBeEnabled();
    await newChatShellBtn.click();

    const drawer = page.getByTestId('chat-shell-drawer');
    await expect(drawer).toBeVisible();
    await expect(drawer).toHaveAttribute('data-layout', 'right');

    // On desktop, layout must be: [History Sidebar] | [Chat Main Canvas] | [Shell Right Pane]
    const historyBox = await page.getByTestId('chat-history-sidebar').boundingBox();
    const chatBox = await page.getByTestId('chat-main-canvas').boundingBox();
    const shellBox = await drawer.boundingBox();
    expect(historyBox).not.toBeNull();
    expect(chatBox).not.toBeNull();
    expect(shellBox).not.toBeNull();
    expect(chatBox!.x).toBeGreaterThanOrEqual(historyBox!.x + historyBox!.width - 2);
    expect(shellBox!.x).toBeGreaterThanOrEqual(chatBox!.x + chatBox!.width - 2);
    expect(Math.abs(shellBox!.y - chatBox!.y)).toBeLessThanOrEqual(4);
    expect(Math.abs(shellBox!.height - chatBox!.height)).toBeLessThanOrEqual(4);

    await expect.poll(() => wsConnections.length).toBe(1);
    expect(wsConnections[0].parsed.pathname).toContain('/api/v1/agents/agent-1/terminal/ws');
    expect(wsConnections[0].parsed.searchParams.get('work_dir')).toBe('/home/dev/repo');
    expect(wsConnections[0].parsed.searchParams.get('persist')).toBe('1');

    // Switch to Git Worktree -> Existing worktree mode and launch shell directly on a specific worktree
    await page.getByTestId('chat-mode-worktree').click();
    await page.getByTestId('chat-wt-action-existing').click();
    await expect(page.getByTestId('chat-existing-wt-feat/shell')).toBeVisible();

    await page.getByTestId('chat-existing-wt-shell-feat/shell').click();

    await expect.poll(() => wsConnections.length).toBe(2);
    expect(wsConnections[1].parsed.searchParams.get('work_dir')).toBe(
      '/home/dev/.vibe-planet/worktrees/repo-feat-shell'
    );
    await expect(drawer).toContainText('feat/shell');

    // Closing a shell tab terminates that PTY session via DELETE /api/v1/terminals/:id
    await drawer.getByTestId('chat-shell-close-tab').last().click();
    await expect.poll(() => deletedTerminalIds).toContain('term-chat-2');
  });

  test('opens shell on active managed worktree session, supports minimize/restore and seamless pop-out to Shell tab', async ({
    page,
  }) => {
    const managedWorktreeSession = {
      id: 'sess-wt-99',
      agent_id: 'agent-1',
      work_dir: '/home/dev/.vibe-planet/worktrees/repo-feat-shell',
      provider: 'claude',
      title: 'Fix auth on worktree',
      prompt: 'Fix auth on worktree',
      status: 'completed',
      created_at: '2026-12-20T00:00:00Z',
      updated_at: '2026-12-20T00:01:00Z',
    };

    const { wsConnections, deletedTerminalIds } = await setupMocks(page, {
      sessions: [managedWorktreeSession],
    });

    await page.goto('/#chat/s/sess-wt-99');

    const openShellBtn = page.getByTestId('chat-open-shell');
    await expect(openShellBtn).toBeVisible();
    await expect(openShellBtn).toBeEnabled();
    await openShellBtn.click();

    const drawer = page.getByTestId('chat-shell-drawer');
    await expect(drawer).toBeVisible();
    await expect(drawer).toHaveAttribute('data-layout', 'right');

    // On desktop, layout must be: [History Sidebar] | [Chat Main Canvas] | [Shell Right Pane]
    const historyBox = await page.getByTestId('chat-history-sidebar').boundingBox();
    const chatBox = await page.getByTestId('chat-main-canvas').boundingBox();
    const shellBox = await drawer.boundingBox();
    expect(historyBox).not.toBeNull();
    expect(chatBox).not.toBeNull();
    expect(shellBox).not.toBeNull();
    expect(chatBox!.x).toBeGreaterThanOrEqual(historyBox!.x + historyBox!.width - 2);
    expect(shellBox!.x).toBeGreaterThanOrEqual(chatBox!.x + chatBox!.width - 2);
    expect(Math.abs(shellBox!.y - chatBox!.y)).toBeLessThanOrEqual(4);
    expect(Math.abs(shellBox!.height - chatBox!.height)).toBeLessThanOrEqual(4);

    await expect.poll(() => wsConnections.length).toBe(1);
    expect(wsConnections[0].parsed.searchParams.get('work_dir')).toBe(
      '/home/dev/.vibe-planet/worktrees/repo-feat-shell'
    );

    // Minimize keeps session alive and reveals compact right-edge rail on desktop (no new WS or DELETE)
    await page.getByTestId('chat-shell-minimize').click();
    await expect(drawer).toBeHidden();
    const minBar = page.getByTestId('chat-shell-minimized-bar');
    await expect(minBar).toBeVisible();
    const chatBoxAfterMin = await page.getByTestId('chat-main-canvas').boundingBox();
    const minBarBox = await minBar.boundingBox();
    expect(chatBoxAfterMin).not.toBeNull();
    expect(minBarBox).not.toBeNull();
    expect(minBarBox!.x).toBeGreaterThanOrEqual(chatBoxAfterMin!.x + chatBoxAfterMin!.width - 2);
    expect(deletedTerminalIds).toEqual([]);

    // Clicking the header Shell button again restores the existing tab without opening a second WS
    await openShellBtn.click();
    await expect(drawer).toBeVisible();
    expect(wsConnections.length).toBe(1);

    // Pop out to the dedicated Shell tab -> reattaches to the SAME terminal_id without deleting it!
    await page.getByTestId('chat-shell-popout').click();
    await expect(page).toHaveURL(/#shell$/);
    await expect.poll(() => wsConnections.length).toBe(2);
    expect(wsConnections[1].parsed.searchParams.get('terminal_id')).toBe('term-chat-1');
    expect(wsConnections[1].parsed.searchParams.get('work_dir')).toBe(
      '/home/dev/.vibe-planet/worktrees/repo-feat-shell'
    );
    expect(deletedTerminalIds).toEqual([]);
  });

  test('opens shell from local CLI session and from WorktreeActionModal', async ({ page }) => {
    const localSess = {
      id: 'local-1',
      agent_id: 'agent-1',
      agent_name: 'devbox-main',
      provider: 'claude',
      title: 'Local worktree debugging',
      cwd: '/home/dev/repo',
      branch: 'main',
      message_count: 2,
      updated_at: '2026-12-20T00:02:00Z',
    };

    const { wsConnections } = await setupMocks(page, {
      localSessions: [localSess],
      localDetailById: { 'local-1': localSess },
    });

    await page.goto('/#chat/l/agent-1/local-1');

    // Open shell from local session header
    await page.getByTestId('chat-open-shell').click();
    await expect(page.getByTestId('chat-shell-drawer')).toBeVisible();
    await expect.poll(() => wsConnections.length).toBe(1);
    expect(wsConnections[0].parsed.searchParams.get('work_dir')).toBe('/home/dev/repo');

    // Open WorktreeActionModal -> Manage tab -> launch shell directly on feat/shell worktree
    await page.getByTestId('chat-open-worktree-modal').click();
    const modal = page.getByTestId('worktree-action-modal');
    await expect(modal).toBeVisible();
    await modal.getByRole('button', { name: /管理/ }).click();
    await expect(page.getByTestId('wt-panel-manage')).toBeVisible();

    await page.getByTestId('wt-shell-feat/shell').click();
    await expect(modal).toBeHidden();

    await expect.poll(() => wsConnections.length).toBe(2);
    expect(wsConnections[1].parsed.searchParams.get('work_dir')).toBe(
      '/home/dev/.vibe-planet/worktrees/repo-feat-shell'
    );
  });

  test('disables Shell action when target agent is offline and works as bottom sheet on mobile', async ({ page }) => {
    const offlineSession = {
      id: 'sess-offline-1',
      agent_id: 'agent-offline',
      work_dir: '/Users/dev/app',
      provider: 'claude',
      title: 'Offline machine chat',
      prompt: 'Offline machine chat',
      status: 'completed',
      created_at: '2026-12-20T00:00:00Z',
      updated_at: '2026-12-20T00:01:00Z',
    };

    const onlineSession = {
      id: 'sess-online-1',
      agent_id: 'agent-1',
      work_dir: '/home/dev/repo',
      provider: 'claude',
      title: 'Online mobile chat',
      prompt: 'Online mobile chat',
      status: 'completed',
      created_at: '2026-12-20T00:02:00Z',
      updated_at: '2026-12-20T00:03:00Z',
    };

    const { wsConnections } = await setupMocks(page, {
      sessions: [offlineSession, onlineSession],
    });

    await page.goto('/#chat/s/sess-offline-1');
    const offlineBtn = page.getByTestId('chat-open-shell');
    await expect(offlineBtn).toBeVisible();
    await expect(offlineBtn).toBeDisabled();

    // Verify mobile bottom sheet presentation on narrow viewport
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto('/#chat/s/sess-online-1');
    await page.getByTestId('chat-open-shell').click();
    const sheet = page.getByTestId('chat-shell-drawer');
    await expect(sheet).toBeVisible();
    await expect(sheet).toHaveAttribute('data-layout', 'sheet');
    await expect.poll(() => wsConnections.length).toBe(1);
    expect(wsConnections[0].parsed.searchParams.get('work_dir')).toBe('/home/dev/repo');
  });

  // @owasp OWASP-A05-05, ASVS-V01-06
  test('safely escapes XSS payloads in project names, worktree branches, and paths in chat shell UI', async ({
    page,
  }) => {
    let alertFired = false;
    await page.exposeFunction('__xssFired', () => {
      alertFired = true;
    });

    const xssProject = {
      id: 'proj-xss',
      name: '<img src=x onerror="__xssFired()">evil-proj',
      repo_path: '/home/dev/<script>__xssFired()</script>',
      agent_id: 'agent-1',
      default_branch: 'main',
      default_provider: 'claude',
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
    };

    const xssWorktrees = [
      {
        path: '/home/dev/<script>__xssFired()</script>',
        branch: '<img src=x onerror="__xssFired()">wt',
        head: 'abc1234',
        is_main: true,
        is_current: true,
      },
    ];

    const { wsConnections } = await setupMocks(page, {
      projects: [xssProject],
      worktrees: xssWorktrees,
    });

    await page.goto('/#chat');
    await page.getByLabel('Project').selectOption('proj-xss');
    await page.getByTestId('newchat-open-shell').click();

    const drawer = page.getByTestId('chat-shell-drawer');
    await expect(drawer).toBeVisible();
    await expect.poll(() => wsConnections.length).toBe(1);
    expect(wsConnections[0].parsed.searchParams.get('work_dir')).toBe(
      '/home/dev/<script>__xssFired()</script>'
    );

    // Ensure no script/img XSS executed and raw text was safely rendered
    expect(alertFired).toBe(false);
    await expect(drawer.locator('img[src="x"]')).toHaveCount(0);
    await expect(drawer).toContainText('evil-proj');
  });
});
