import { test, expect, Page } from '@playwright/test';

const WORKTREE_PATH =
  '/home/elda/.config/vibe-planet/agent/worktrees/vibe-planet/task-21a9bf5b-security-hardening';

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

const mockAgent = {
  id: 'agent-1',
  name: 'devbox-main',
  hostname: 'devbox-main.local',
  os: 'linux',
  arch: 'amd64',
  version: '0.1.27',
  providers: ['claude', 'codex', 'shell'],
  allowed_roots: ['/home/elda/.config/vibe-planet/agent/worktrees'],
  status: 'online',
  connection_mode: 'mtls',
  created_at: '2026-01-01T00:00:00Z',
};

const mockProject = {
  id: 'proj-1',
  name: 'vibe-planet',
  repo_path: '/home/elda/workspace/vibe-planet',
  repo_url: 'https://github.com/octocat/vibe-planet.git',
  agent_id: 'agent-1',
  default_branch: 'main',
  default_provider: 'claude',
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
};

const mockWorkspace = {
  id: 'ws-1',
  project_id: 'proj-1',
  agent_id: 'agent-1',
  branch: 'task/21a9bf5b',
  base_branch: 'main',
  worktree_path: WORKTREE_PATH,
  status: 'active',
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
};

const mockSession = {
  id: 'sess-1',
  workspace_id: 'ws-1',
  agent_id: 'agent-1',
  provider: 'claude',
  title: '[Security] Workspace task',
  status: 'completed',
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
};

async function setupWorkspaceMocks(page: Page) {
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
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: [mockProject] }) })
  );
  await page.route('**/api/v1/agents', (r) =>
    r.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ agents: [mockAgent], releases: [], server_version: '0.1.27' }),
    })
  );
  await page.route('**/api/v1/agents/*/models**', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ models: [] }) })
  );
  await page.route('**/api/v1/agents/*/commands**', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ commands: [], triggers: ['/'] }) })
  );
  await page.route('**/api/v1/notifications**', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ notifications: [], unread_count: 0 }) })
  );
  await page.route('**/api/v1/workspaces', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [mockWorkspace] }) })
  );
  await page.route('**/api/v1/kanban/workspaces**', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/tasks', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: [] }) })
  );
  await page.route('**/api/v1/sessions', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [mockSession] }) })
  );
  await page.route('**/api/v1/sessions?*', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [mockSession] }) })
  );
  await page.route('**/api/v1/sessions/*/events**', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ events: [] }) })
  );
  await page.route('**/api/v1/local-history**', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [], errors: [] }) })
  );
  await page.route('**/api/v1/terminals**', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ terminals: [] }) })
  );
  await page.route('**/api/v1/workspaces/ws-1/comments', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ comments: [] }) })
  );
  await page.route('**/api/v1/workspaces/ws-1/git/status', (r) =>
    r.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        branch: 'task/21a9bf5b',
        clean: false,
        files: [
          { path: 'src/App.tsx', status: 'M' },
          { path: 'src/new-feature.ts', status: '??' },
        ],
        commits: [],
      }),
    })
  );
  await page.route('**/api/v1/workspaces/ws-1/git/diff**', (r) =>
    r.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        branch: 'task/21a9bf5b',
        files: [
          { path: 'src/App.tsx', additions: 12, deletions: 3, patch: '@@ -1,3 +1,5 @@\n+hello\n' },
          { path: 'src/new-feature.ts', additions: 8, deletions: 0, patch: '@@ -0,0 +1,8 @@\n+export const ok = true;\n' },
        ],
      }),
    })
  );
  await page.route('**/api/v1/agents/agent-1/fs/list**', (r) => {
    const url = new URL(r.request().url());
    const dir = url.searchParams.get('path') || '';
    if (dir === WORKTREE_PATH) {
      return r.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          path: WORKTREE_PATH,
          exists: true,
          is_git_repo: true,
          truncated: false,
          entries: [
            { name: '.git', path: `${WORKTREE_PATH}/.git`, is_dir: true, is_git_repo: false, size: 0 },
            { name: 'src', path: `${WORKTREE_PATH}/src`, is_dir: true, is_git_repo: false, size: 0 },
            { name: 'README.md', path: `${WORKTREE_PATH}/README.md`, is_dir: false, is_git_repo: false, size: 42 },
            { name: 'package.json', path: `${WORKTREE_PATH}/package.json`, is_dir: false, is_git_repo: false, size: 128 },
          ],
        }),
      });
    }
    if (dir === `${WORKTREE_PATH}/src`) {
      return r.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          path: `${WORKTREE_PATH}/src`,
          exists: true,
          is_git_repo: false,
          truncated: false,
          entries: [
            { name: 'App.tsx', path: `${WORKTREE_PATH}/src/App.tsx`, is_dir: false, is_git_repo: false, size: 512 },
            { name: 'new-feature.ts', path: `${WORKTREE_PATH}/src/new-feature.ts`, is_dir: false, is_git_repo: false, size: 120 },
          ],
        }),
      });
    }
    return r.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ path: dir, exists: true, is_git_repo: false, truncated: false, entries: [] }),
    });
  });
  await page.route('**/api/v1/workspaces/ws-1/files**', (r) =>
    r.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        files: [{ path: 'README.md', name: 'README.md', is_dir: false, size: 42 }],
      }),
    })
  );
  await page.route('**/api/v1/workspaces/ws-1/file**', (r) => {
    const url = new URL(r.request().url());
    const p = url.searchParams.get('path') || '';
    const contents: Record<string, string> = {
      'README.md': '# Workspace\n\nInitialized by Vibe Planet Agent.\n',
      'src/App.tsx': 'export function App() { return <div>App</div>; }\n',
      'src/new-feature.ts': 'export const ok = true;\n',
      'package.json': '{"name":"vibe-planet"}\n',
    };
    return r.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ file_path: p, content: contents[p] ?? '', size: (contents[p] ?? '').length }),
    });
  });
}

test.describe('WorkspaceStudio path display and All/Changed files explorer', () => {
  test('mobile: worktree path does not overflow and toggles full path on tap', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await setupWorkspaceMocks(page);

    await page.goto('/#chat/s/sess-1');
    await page.locator('button:has(span:text-is("Files"))').click();

    const pathToggle = page.getByTestId('workspace-path-toggle');
    await expect(pathToggle).toBeVisible();

    const box = await pathToggle.boundingBox();
    expect(box).not.toBeNull();
    expect(box!.x + box!.width).toBeLessThanOrEqual(390);

    // Full path panel should be hidden initially, then shown on tap
    await expect(page.getByTestId('workspace-path-full')).toHaveCount(0);
    await pathToggle.click();
    await expect(page.getByTestId('workspace-path-full')).toBeVisible();
    await expect(page.getByTestId('workspace-path-full')).toContainText(WORKTREE_PATH);

    // Tap again to collapse
    await pathToggle.click();
    await expect(page.getByTestId('workspace-path-full')).toHaveCount(0);
  });

  test('shows full directory tree and lets user switch between All and Changed files', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await setupWorkspaceMocks(page);

    await page.goto('/#chat/s/sess-1');
    await page.locator('button:has(span:text-is("Files"))').click();

    // Both "全体" and "変更中" mode buttons should be visible
    const allBtn = page.getByTestId('workspace-files-mode-all');
    const changedBtn = page.getByTestId('workspace-files-mode-changed');
    await expect(allBtn).toBeVisible();
    await expect(changedBtn).toBeVisible();
    await expect(changedBtn).toContainText('2');

    // In "全体" mode, all top-level entries from fs/list are shown (not just README.md) and .git is hidden
    await expect(page.getByTestId('workspace-file-entry-README.md')).toBeVisible();
    await expect(page.getByTestId('workspace-file-entry-package.json')).toBeVisible();
    await expect(page.getByTestId('workspace-file-entry-src')).toBeVisible();
    await expect(page.getByTestId('workspace-file-entry-.git')).toHaveCount(0);

    // Expanding directory lazily loads nested files
    await page.getByTestId('workspace-file-entry-src').click();
    await expect(page.getByTestId('workspace-file-entry-src/App.tsx')).toBeVisible();
    await expect(page.getByTestId('workspace-file-entry-src/new-feature.ts')).toBeVisible();

    // Clicking a nested file loads its content
    await page.getByTestId('workspace-file-entry-src/App.tsx').click();
    await expect(page.locator('textarea')).toHaveValue(/export function App/);

    // Switch to "変更中" mode to see only changed files with git status badges
    await changedBtn.click();
    await expect(page.getByTestId('workspace-changed-entry-src/App.tsx')).toBeVisible();
    await expect(page.getByTestId('workspace-changed-entry-src/new-feature.ts')).toBeVisible();
    await expect(page.getByTestId('workspace-file-entry-README.md')).toHaveCount(0);

    // Clicking a changed file opens it in the editor
    await page.getByTestId('workspace-changed-entry-src/new-feature.ts').click();
    await expect(page.locator('textarea')).toHaveValue(/export const ok = true/);

    // Switch back to "全体" mode
    await allBtn.click();
    await expect(page.getByTestId('workspace-file-entry-package.json')).toBeVisible();
  });
});
