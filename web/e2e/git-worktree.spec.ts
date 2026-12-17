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

const mockAgent = {
  id: 'agent-1',
  name: 'devbox-main',
  hostname: 'devbox-main',
  os: 'linux',
  arch: 'amd64',
  version: '1.0.0',
  providers: ['claude', 'codex', 'shell'],
  allowed_roots: ['/home/dev/repo'],
  status: 'online',
  connection_mode: 'mtls',
  created_at: '2026-01-01T00:00:00Z',
};

interface MockState {
  sessions: any[];
  worktrees: any[];
  userWorktreeSettings: {
    location_mode: string;
    custom_base_dir: string;
    default_branch_prefix: string;
    default_merge_strategy: string;
    auto_delete_branch_on_remove: boolean;
  };
  lastSessionCreateBody: any;
  lastDeleteWorktreeBody: any;
  lastMergeBody: any;
  lastPRBody: any;
  lastSettingsPutBody: any;
  prURLOverride?: string;
}

async function setupMockAPI(page: Page, state: MockState) {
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
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: [] }) })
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
  await page.route('**/api/v1/tasks', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: [] }) })
  );
  await page.route('**/api/v1/kanban/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/local-history**', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ sessions: [], agents_queried: 1 }),
    })
  );
  await page.route('**/api/v1/notifications**', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ notifications: [], unread_count: 0 }),
    })
  );
  await page.route('**/api/v1/agents/*/models**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ models: [] }) })
  );
  await page.route('**/api/v1/agents/*/commands**', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ provider: 'claude', triggers: ['/', '@'], commands: [] }),
    })
  );
  await page.route('**/api/v1/agents/*/quota**', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ supported: false, available: false, groups: [] }),
    })
  );
  await page.route('**/api/v1/agents/*/git/changes**', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ is_git_repo: true, repo_root: '/home/dev/repo', branch: 'feat/wt-chat', files: [] }),
    })
  );

  await page.route('**/api/v1/settings/user', async (route) => {
    if (route.request().method() === 'PUT') {
      const body = route.request().postDataJSON();
      state.lastSettingsPutBody = body;
      if (body.worktree) {
        state.userWorktreeSettings = { ...state.userWorktreeSettings, ...body.worktree };
      }
    }
    await route.fulfill({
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
        worktree: state.userWorktreeSettings,
        presets: [],
      }),
    });
  });

  await page.route('**/api/v1/sessions', async (route) => {
    if (route.request().method() === 'POST') {
      const body = route.request().postDataJSON();
      state.lastSessionCreateBody = body;
      const created = {
        id: 'sess-wt-1',
        agent_id: 'agent-1',
        work_dir: body.create_worktree
          ? `/home/dev/repo/.worktrees/repo-${(body.worktree_branch || 'vp-auto').replace(/\//g, '-')}`
          : body.work_dir || '/home/dev/repo',
        provider: body.provider || 'claude',
        title: body.prompt || 'Worktree chat',
        status: 'completed',
        prompt: body.prompt,
        created_at: '2026-12-17T00:00:00Z',
        updated_at: '2026-12-17T00:00:01Z',
      };
      state.sessions = [created, ...state.sessions];
      await route.fulfill({ status: 201, contentType: 'application/json', body: JSON.stringify(created) });
      return;
    }
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ sessions: state.sessions }),
    });
  });

  await page.route('**/api/v1/sessions/*/events**', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        events: [
          { id: 1, session_id: 'sess-wt-1', kind: 'user_prompt', payload: { text: 'Implement feature' }, created_at: '2026-12-17T00:00:00Z' },
          { id: 2, session_id: 'sess-wt-1', kind: 'assistant_message', payload: { text: 'Done!' }, created_at: '2026-12-17T00:00:01Z' },
        ],
      }),
    })
  );

  await page.route('**/api/v1/agents/*/git/worktrees/compare**', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        repo_root: '/home/dev/repo/.worktrees/repo-feat-wt-chat',
        worktree_path: '/home/dev/repo/.worktrees/repo-feat-wt-chat',
        branch: 'feat/wt-chat',
        base_branch: 'main',
        ahead: 2,
        behind: 0,
        dirty: false,
        commits: [
          { hash: 'a1b2c3d', message: 'feat: add worktree UI', author: 'Dev', date: '2 minutes ago' },
          { hash: 'e4f5g6h', message: 'test: add worktree tests', author: 'Dev', date: '1 minute ago' },
        ],
        files: [
          {
            path: 'src/worktree.ts',
            additions: 12,
            deletions: 1,
            patch: 'diff --git a/src/worktree.ts b/src/worktree.ts\n--- a/src/worktree.ts\n+++ b/src/worktree.ts\n@@ -1,1 +1,2 @@\n-old\n+new\n+added\n',
          },
        ],
        raw_diff: '+new\n+added\n',
      }),
    })
  );

  await page.route('**/api/v1/agents/*/git/worktrees/merge', async (route) => {
    const body = route.request().postDataJSON();
    state.lastMergeBody = body;
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        merged: true,
        target_branch: body.target_branch || 'main',
        source_branch: 'feat/wt-chat',
        strategy: body.strategy || 'merge',
        commit_hash: 'deadbee',
        removed_worktree: Boolean(body.remove_after),
        deleted_branch: body.delete_branch_after ? 'feat/wt-chat' : '',
      }),
    });
  });

  await page.route('**/api/v1/agents/*/git/worktrees/push', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        remote: 'origin',
        branch: 'feat/wt-chat',
        remote_url: 'https://github.com/octocat/vibe-planet.git',
      }),
    })
  );

  await page.route('**/api/v1/agents/*/git/worktrees/pr', async (route) => {
    const body = route.request().postDataJSON();
    state.lastPRBody = body;
    await route.fulfill({
      status: 201,
      contentType: 'application/json',
      body: JSON.stringify({
        url: state.prURLOverride ?? 'https://github.com/octocat/vibe-planet/pull/42',
        number: 42,
        title: body.title,
        base_branch: body.base_branch || 'main',
        head_branch: 'feat/wt-chat',
        draft: Boolean(body.draft),
        via: body.github_token ? 'github_api' : 'gh_cli',
        pushed: Boolean(body.push_first),
      }),
    });
  });

  await page.route(/\/api\/v1\/agents\/[^/]+\/git\/worktrees(?:\?.*)?$/, async (route) => {
    const method = route.request().method();
    if (method === 'DELETE') {
      const body = route.request().postDataJSON();
      state.lastDeleteWorktreeBody = body;
      state.worktrees = state.worktrees.filter((w) => w.path !== body.worktree_path);
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ removed_path: body.worktree_path, pruned: true }),
      });
      return;
    }
    if (method === 'POST') {
      const body = route.request().postDataJSON();
      const created = {
        path: `/home/dev/repo/.worktrees/repo-${(body.branch || 'vp-new').replace(/\//g, '-')}`,
        branch: body.branch || 'vp/new',
        base_branch: body.base_branch || 'main',
        is_main: false,
        is_current: false,
        is_managed: false,
      };
      state.worktrees = [...state.worktrees, created];
      await route.fulfill({
        status: 201,
        contentType: 'application/json',
        body: JSON.stringify({ worktree: created, repo_root: '/home/dev/repo', location_mode: body.location_mode || 'managed' }),
      });
      return;
    }
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        is_git_repo: true,
        repo_root: '/home/dev/repo',
        current_path: '/home/dev/repo/.worktrees/repo-feat-wt-chat',
        default_branch: 'main',
        remote_url: 'https://github.com/octocat/vibe-planet.git',
        branches: ['main', 'develop', 'feat/wt-chat', 'feat/existing-wt'],
        worktrees: state.worktrees,
        agent_worktree_mode: 'managed',
        has_gh_cli: true,
      }),
    });
  });
}

function createInitialState(): MockState {
  return {
    sessions: [],
    worktrees: [
      { path: '/home/dev/repo', branch: 'main', base_branch: 'main', is_main: true, is_current: false },
      {
        path: '/home/dev/repo/.worktrees/repo-feat-existing-wt',
        branch: 'feat/existing-wt',
        base_branch: 'main',
        is_main: false,
        is_current: false,
        ahead: 1,
        dirty: false,
      },
      {
        path: '/home/dev/repo/.worktrees/repo-feat-wt-chat',
        branch: 'feat/wt-chat',
        base_branch: 'main',
        is_main: false,
        is_current: true,
        ahead: 2,
        dirty: false,
      },
    ],
    userWorktreeSettings: {
      location_mode: 'agent_default',
      custom_base_dir: '',
      default_branch_prefix: 'vp/',
      default_merge_strategy: 'merge',
      auto_delete_branch_on_remove: false,
    },
    lastSessionCreateBody: null,
    lastDeleteWorktreeBody: null,
    lastMergeBody: null,
    lastPRBody: null,
    lastSettingsPutBody: null,
  };
}

test.describe('Git Worktree support', () => {
  test('starts a new Chat session in a newly created Git Worktree and supports managing existing worktrees', async ({
    page,
  }) => {
    const state = createInitialState();
    await setupMockAPI(page, state);
    await page.goto('/');

    // Toggle Git Worktree mode on New Chat
    await page.getByTestId('chat-mode-worktree').click();
    await expect(page.getByTestId('chat-worktree-panel')).toBeVisible();

    // Inspect & remove an existing worktree inline
    await page.getByTestId('chat-wt-action-existing').click();
    await expect(page.getByTestId('chat-existing-wt-feat/existing-wt')).toBeVisible();
    await page.getByTestId('chat-existing-wt-remove-feat/existing-wt').click();
    await expect(page.getByTestId('chat-existing-wt-feat/existing-wt')).toHaveCount(0);
    expect(state.lastDeleteWorktreeBody?.worktree_path).toBe('/home/dev/repo/.worktrees/repo-feat-existing-wt');

    // Switch back to Create new worktree and send prompt
    await page.getByTestId('chat-wt-action-create').click();
    await page.getByTestId('chat-wt-branch-input').fill('feat/wt-chat');
    await page.getByTestId('chat-wt-base-select').selectOption('develop');
    await page.getByTestId('chat-wt-location-select').selectOption('repo_dotdir');

    const promptInput = page.locator('textarea').first();
    await promptInput.fill('Build git worktree support');
    await promptInput.press('Control+Enter');

    await expect.poll(() => state.lastSessionCreateBody).not.toBeNull();
    expect(state.lastSessionCreateBody.create_worktree).toBe(true);
    expect(state.lastSessionCreateBody.worktree_branch).toBe('feat/wt-chat');
    expect(state.lastSessionCreateBody.worktree_base_branch).toBe('develop');
    expect(state.lastSessionCreateBody.worktree_location_mode).toBe('repo_dotdir');
  });

  // @owasp OWASP-A05-05, ASVS-V01-06
  test('compares against base branch, performs local squash merge, pushes, and creates Pull Request safely', async ({
    page,
  }) => {
    const state = createInitialState();
    state.sessions = [
      {
        id: 'sess-wt-1',
        agent_id: 'agent-1',
        work_dir: '/home/dev/repo/.worktrees/repo-feat-wt-chat',
        provider: 'claude',
        title: 'Worktree feature chat',
        status: 'completed',
        prompt: 'Implement feature',
        created_at: '2026-12-17T00:00:00Z',
        updated_at: '2026-12-17T00:00:01Z',
      },
    ];
    await setupMockAPI(page, state);
    await page.goto('/#chat/s/sess-wt-1');

    // Open Worktree Action Modal from active conversation header
    await page.getByTestId('chat-open-worktree-modal').click();
    await expect(page.getByTestId('worktree-action-modal')).toBeVisible();

    // 1. Compare tab shows commits and diff
    await expect(page.getByTestId('wt-panel-compare')).toContainText('feat: add worktree UI');
    await expect(page.getByTestId('wt-panel-compare')).toContainText('src/worktree.ts');

    // 2. Local Merge tab executes squash merge
    await page.getByTestId('wt-tab-merge').click();
    await page.getByRole('button', { name: /Squash & Merge/i }).click();
    await page.getByTestId('wt-merge-submit').click();
    await expect(page.getByTestId('worktree-modal-notice')).toContainText('deadbee');
    expect(state.lastMergeBody.strategy).toBe('squash');

    // 3. Push & PR tab creates Pull Request and renders safe https:// link
    await page.getByTestId('wt-tab-pr').click();
    await page.getByTestId('wt-push-btn').click();
    await expect(page.getByTestId('worktree-modal-notice')).toContainText('origin/feat/wt-chat');

    await page.getByTestId('wt-pr-title').fill('feat: full git worktree support');
    await page.getByTestId('wt-pr-submit').click();
    await expect(page.getByTestId('wt-pr-result')).toContainText('#42');
    const prLink = page.getByTestId('wt-pr-result').getByRole('link', { name: /GitHub で開く/ });
    await expect(prLink).toHaveAttribute('href', 'https://github.com/octocat/vibe-planet/pull/42');

    // 4. Unsafe javascript: PR URL must NOT be rendered as clickable anchor (XSS protection)
    state.prURLOverride = 'javascript:alert(1)';
    await page.getByTestId('wt-pr-submit').click();
    await expect(page.getByTestId('wt-pr-result').getByRole('link', { name: /GitHub で開く/ })).toHaveCount(0);
  });

  test('configures Git Worktree location mode and defaults in Settings UI', async ({ page }) => {
    const state = createInitialState();
    await setupMockAPI(page, state);
    await page.goto('/#settings/worktree');

    await expect(page.getByTestId('worktree-settings-panel')).toBeVisible();
    await page.getByTestId('wt-location-mode-repo_dotdir').click();
    await page.getByTestId('wt-branch-prefix').fill('ai/');
    await page.getByTestId('wt-merge-strategy').selectOption('squash');
    await page.getByTestId('wt-settings-save').click();

    await expect(page.getByTestId('worktree-settings-saved')).toBeVisible();
    expect(state.lastSettingsPutBody?.worktree).toEqual({
      location_mode: 'repo_dotdir',
      custom_base_dir: '',
      default_branch_prefix: 'ai/',
      default_merge_strategy: 'squash',
      auto_delete_branch_on_remove: false,
    });
  });
});
