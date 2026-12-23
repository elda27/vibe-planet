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

interface MockOptions {
  agents?: any[];
  projects?: any[];
  sessions?: any[];
  localSessions?: any[];
  localDetailById?: Record<string, any>;
}

async function setupMocks(page: Page, opts: MockOptions = {}) {
  const agents = opts.agents ?? [onlineAgent, offlineAgent];
  const projects = opts.projects ?? mockProjects;
  const sessions = opts.sessions ?? [];
  const localSessions = opts.localSessions ?? [];

  const fsListCalls: string[] = [];
  const fileReadCalls: { workDir: string; path: string }[] = [];
  const fileSearchCalls: { workDir: string; q: string }[] = [];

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
            payload: { text: 'Inspect files' },
            created_at: '2026-12-20T00:00:00Z',
          },
          {
            id: 2,
            session_id: 'sess-1',
            kind: 'assistant_message',
            payload: { text: 'Ready to inspect.' },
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
          { id: 'e1', kind: 'user', text: 'Local prompt', created_at: '2026-12-20T00:00:00Z' },
          { id: 'e2', kind: 'assistant', text: 'Local reply.', created_at: '2026-12-20T00:00:01Z' },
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
      body: JSON.stringify({ is_git_repo: true, work_dir: '/home/dev/repo', files: [] }),
    })
  );
  await page.route('**/api/v1/agents/*/git/worktrees**', (r) =>
    r.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        is_git_repo: true,
        repo_root: '/home/dev/repo',
        worktrees: [
          { path: '/home/dev/repo', branch: 'main', head: '1111111', is_main: true, is_current: true },
        ],
      }),
    })
  );
  await page.route('**/api/v1/settings/user', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({}) })
  );
  await page.route('**/api/v1/terminals**', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ terminals: [] }) })
  );

  // Directory listing mock
  await page.route('**/api/v1/agents/*/fs/list**', (r) => {
    const url = new URL(r.request().url());
    const dirPath = url.searchParams.get('path') || '/home/dev/repo';
    fsListCalls.push(dirPath);

    if (dirPath === '/home/dev/repo/src') {
      return r.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          path: '/home/dev/repo/src',
          parent_path: '/home/dev/repo',
          exists: true,
          is_git_repo: false,
          entries: [
            { name: 'App.tsx', path: '/home/dev/repo/src/App.tsx', is_dir: false, size: 2048 },
            { name: 'index.css', path: '/home/dev/repo/src/index.css', is_dir: false, size: 512 },
          ],
        }),
      });
    }

    return r.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        path: '/home/dev/repo',
        parent_path: '/home/dev',
        exists: true,
        is_git_repo: true,
        entries: [
          { name: 'src', path: '/home/dev/repo/src', is_dir: true, size: 0 },
          { name: 'README.md', path: '/home/dev/repo/README.md', is_dir: false, size: 128 },
          { name: 'go.mod', path: '/home/dev/repo/go.mod', is_dir: false, size: 64 },
        ],
      }),
    });
  });

  // File search mock
  await page.route('**/api/v1/agents/*/files**', (r) => {
    const url = new URL(r.request().url());
    const workDir = url.searchParams.get('work_dir') || '';
    const q = url.searchParams.get('q') || '';
    fileSearchCalls.push({ workDir, q });

    const allEntries = [
      { path: 'README.md', name: 'README.md', is_dir: false, size: 128 },
      { path: 'go.mod', name: 'go.mod', is_dir: false, size: 64 },
      { path: 'src/App.tsx', name: 'App.tsx', is_dir: false, size: 2048 },
      { path: 'src/index.css', name: 'index.css', is_dir: false, size: 512 },
    ];
    const filtered = q
      ? allEntries.filter((e) => e.path.toLowerCase().includes(q.toLowerCase()))
      : allEntries;

    return r.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ work_dir: workDir || '/home/dev/repo', entries: filtered, truncated: false }),
    });
  });

  // File content read mock
  await page.route('**/api/v1/agents/*/file?*', (r) => {
    const url = new URL(r.request().url());
    const workDir = url.searchParams.get('work_dir') || '';
    const filePath = url.searchParams.get('path') || '';
    fileReadCalls.push({ workDir, path: filePath });

    const contents: Record<string, string> = {
      'README.md': '# Vibe Planet\nSafe preview <script>window.__xss=1</script>\n',
      'src/App.tsx': 'export function App() {\n  return <div>Hello</div>;\n}\n',
      'go.mod': 'module github.com/elda27/vibe-planet\n\ngo 1.24\n',
    };
    const content = contents[filePath] ?? `// content of ${filePath}`;
    return r.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ file_path: filePath, content, size: content.length }),
    });
  });

  return { fsListCalls, fileReadCalls, fileSearchCalls };
}

test.describe('Chat project file explorer drawer', () => {
  test('opens file tree from New Chat, expands folder, previews file safely, searches, and inserts @mention', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    const { fsListCalls, fileReadCalls, fileSearchCalls } = await setupMocks(page);

    await page.goto('/');
    await expect(page.getByTestId('newchat-open-files')).toBeVisible({ timeout: 10000 });

    // Open file list drawer
    await page.getByTestId('newchat-open-files').click();
    const drawer = page.getByTestId('chat-files-drawer');
    await expect(drawer).toBeVisible();

    // Root directory entries should appear
    await expect(drawer.getByText('src', { exact: true })).toBeVisible();
    await expect(drawer.getByText('README.md', { exact: true })).toBeVisible();
    await expect(drawer.getByText('go.mod', { exact: true })).toBeVisible();
    expect(fsListCalls).toContain('/home/dev/repo');

    // Expand directory "src" to lazy-load its children
    await drawer.getByTestId('chat-files-entry-src').click();
    await expect(drawer.getByText('App.tsx', { exact: true })).toBeVisible();
    expect(fsListCalls).toContain('/home/dev/repo/src');

    // Click README.md to preview its content safely
    await drawer.getByTestId('chat-files-entry-README.md').click();
    const preview = drawer.getByTestId('chat-files-preview');
    await expect(preview).toBeVisible();
    await expect(preview).toContainText('# Vibe Planet');
    await expect(preview).toContainText('<script>window.__xss=1</script>');
    expect(fileReadCalls.some((c) => c.path === 'README.md' && c.workDir === '/home/dev/repo')).toBe(true);
    const xssTriggered = await page.evaluate(() => Boolean((window as any).__xss));
    expect(xssTriggered).toBe(false);

    // Insert @mention from preview into chat composer
    await drawer.getByTestId('chat-files-insert-mention').click();
    const composer = page.locator('textarea').first();
    await expect(composer).toHaveValue(/@README\.md/);

    // Return to list and search for App.tsx
    await drawer.getByTestId('chat-files-back-to-list').click();
    const searchInput = drawer.getByTestId('chat-files-search');
    await searchInput.fill('App.tsx');
    await expect(drawer.getByText('src/App.tsx')).toBeVisible();
    expect(fileSearchCalls.some((c) => c.q === 'App.tsx')).toBe(true);

    // Click search result to preview
    await drawer.getByText('src/App.tsx').click();
    await expect(drawer.getByTestId('chat-files-preview')).toContainText('export function App()');

    // Close drawer
    await drawer.getByTestId('chat-files-close').click();
    await expect(drawer).toBeHidden();
  });

  test('opens file list from a managed session header and disables button when agent is offline', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await setupMocks(page, {
      sessions: [
        {
          id: 'sess-online',
          agent_id: 'agent-1',
          work_dir: '/home/dev/repo',
          provider: 'claude',
          title: 'Online Session',
          status: 'idle',
          prompt: 'Inspect files',
          created_at: '2026-12-20T00:00:00Z',
          updated_at: '2026-12-20T00:01:00Z',
        },
        {
          id: 'sess-offline',
          agent_id: 'agent-offline',
          work_dir: '/Users/dev/app',
          provider: 'claude',
          title: 'Offline Session',
          status: 'idle',
          prompt: 'Offline work',
          created_at: '2026-12-20T00:00:00Z',
          updated_at: '2026-12-20T00:00:30Z',
        },
      ],
    });

    await page.goto('/');
    await page.getByText('Online Session').first().click();

    const filesBtn = page.getByTestId('chat-open-files');
    await expect(filesBtn).toBeVisible();
    await expect(filesBtn).toBeEnabled();
    await filesBtn.click();

    const drawer = page.getByTestId('chat-files-drawer');
    await expect(drawer).toBeVisible();
    await expect(drawer.getByText('README.md', { exact: true })).toBeVisible();

    // Switch to offline session -> button is disabled
    await page.getByText('Offline Session').first().click();
    await expect(page.getByTestId('chat-open-files')).toBeDisabled();
  });
});
