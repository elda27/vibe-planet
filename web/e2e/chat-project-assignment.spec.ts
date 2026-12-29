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
    id: 'agent-1',
    name: 'devbox-1',
    hostname: 'devbox-1',
    os: 'linux',
    arch: 'amd64',
    version: '0.1.27',
    providers: ['agy', 'claude', 'codex', 'shell'],
    allowed_roots: ['/home/alice/workspace'],
    status: 'online',
    connection_mode: 'mtls',
    created_at: '2026-01-01T00:00:00Z',
  },
];

const mockProjects = [
  {
    id: 'proj-vibe',
    agent_id: 'agent-1',
    name: 'vibe-planet',
    description: 'Main workspace project',
    repo_path: '/home/alice/workspace/vibe-planet',
    repo_url: 'https://github.com/acme/vibe-planet.git',
    default_branch: 'main',
    setup_script: '',
    default_provider: 'agy',
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
  },
  {
    id: 'proj-no-path',
    agent_id: 'agent-1',
    name: 'cloud-only-proj',
    description: 'Project without local repo_path',
    repo_path: '',
    repo_url: 'https://github.com/acme/cloud-only.git',
    default_branch: 'main',
    setup_script: '',
    default_provider: 'agy',
    created_at: '2026-01-02T00:00:00Z',
    updated_at: '2026-01-02T00:00:00Z',
  },
];

async function setupChatProjectApp(
  page: Page,
  opts?: {
    initialSessions?: any[];
    localSessions?: any[];
    localDetails?: Record<string, any>;
    onCreateSession?: (body: any, seq: number) => any;
  }
) {
  const sessions = [...(opts?.initialSessions || [])];
  const localSessions = [...(opts?.localSessions || [])];
  const createdBodies: any[] = [];
  const promptBodies: Array<{ sessionId: string; body: any }> = [];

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
  await page.route('**/api/v1/settings/user', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ settings: {} }) })
  );
  await page.route('**/api/v1/agents', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ agents: mockAgents, releases: [], server_version: '0.1.27' }),
    })
  );
  await page.route('**/api/v1/projects', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: mockProjects }) })
  );
  await page.route('**/api/v1/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/kanban/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/tasks', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: [] }) })
  );
  await page.route('**/api/v1/notifications**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ notifications: [], unread_count: 0 }) })
  );
  await page.route('**/api/v1/terminals**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ terminals: [] }) })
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
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        is_git_repo: true,
        repo_root: '/home/alice/workspace/vibe-planet',
        current_branch: 'main',
        branches: ['main'],
        worktrees: [],
      }),
    })
  );
  await page.route('**/api/v1/agents/*/git/changes**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ is_git_repo: true, files: [] }) })
  );
  await page.route('**/api/v1/agents/*/fs/list**', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ path: '/home/alice/workspace', exists: true, allowed_roots: ['/home/alice/workspace'], entries: [] }),
    })
  );
  await page.route('**/api/v1/local-history**', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ sessions: localSessions, errors: [] }),
    })
  );
  await page.route('**/api/v1/agents/*/local-history/session**', (route) => {
    const url = new URL(route.request().url());
    const sid = url.searchParams.get('session_id') || '';
    const detail = opts?.localDetails?.[sid];
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify(detail || { session: null, events: [], version: 'v1' }),
    });
  });
  await page.route('**/api/v1/sessions/*/events**', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        events: [
          {
            id: 1,
            session_id: 'sess-1',
            kind: 'user_prompt',
            payload: { text: 'Check project binding' },
            created_at: '2026-12-29T10:00:00Z',
          },
        ],
      }),
    })
  );
  await page.route('**/api/v1/sessions/*/prompt', async (route) => {
    const match = route.request().url().match(/\/sessions\/([^/]+)\/prompt/);
    const sid = match?.[1] || '';
    const body = route.request().postDataJSON();
    promptBodies.push({ sessionId: sid, body });
    return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ ok: true }) });
  });
  await page.route('**/api/v1/sessions', async (route) => {
    if (route.request().method() === 'GET') {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ sessions }),
      });
    }
    const body = route.request().postDataJSON();
    createdBodies.push(body);
    const created = opts?.onCreateSession
      ? opts.onCreateSession(body, createdBodies.length)
      : {
          id: `sess-created-${createdBodies.length}`,
          project_id: body.project_id || '',
          agent_id: body.agent_id || 'agent-1',
          provider: body.provider || 'agy',
          work_dir: body.work_dir || '',
          external_session_id: body.external_session_id || `ext-agy-${createdBodies.length}`,
          title: body.title || body.prompt,
          status: 'completed',
          prompt: body.prompt,
          created_at: '2026-12-29T10:00:00Z',
          updated_at: '2026-12-29T10:00:00Z',
        };
    sessions.unshift(created);
    return route.fulfill({ status: 201, contentType: 'application/json', body: JSON.stringify(created) });
  });

  return { sessions, localSessions, createdBodies, promptBodies };
}

test.describe('Chat Project Assignment & Unassigned Regression Prevention', () => {
  test('keeps project assignment when local history returns non-absolute cwd (e.g. antigravity-cli) and sends project_id', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.addInitScript(() => {
      window.localStorage.setItem('vp_chat_history_view_mode', 'project');
    });

    const localAgySession = {
      id: 'agy:antigravity-cli/brain/ext-agy-1/.system_generated/logs/transcript.jsonl',
      external_session_id: 'ext-agy-1',
      provider: 'agy',
      title: 'Project chat with missing local cwd',
      cwd: 'antigravity-cli',
      message_count: 2,
      created_at: '2026-12-29T10:00:01Z',
      updated_at: '2026-12-29T10:00:05Z',
      agent_id: 'agent-1',
      agent_name: 'devbox-1',
    };

    const { createdBodies, promptBodies, localSessions } = await setupChatProjectApp(page, {
      localDetails: {
        [localAgySession.id]: {
          session: localAgySession,
          events: [
            {
              id: 1,
              kind: 'user_prompt',
              payload: { text: 'Project chat with missing local cwd' },
              created_at: '2026-12-29T10:00:01Z',
            },
          ],
          version: 'v1',
        },
      },
      onCreateSession: (body, seq) => {
        if (seq === 1) {
          localSessions.unshift(localAgySession);
        }
        return {
          id: `sess-created-${seq}`,
          project_id: body.project_id || '',
          agent_id: body.agent_id || 'agent-1',
          provider: body.provider || 'agy',
          work_dir: body.work_dir || '',
          external_session_id: seq === 1 ? 'ext-agy-1' : body.external_session_id || `ext-agy-${seq}`,
          title: body.prompt,
          status: 'completed',
          prompt: body.prompt,
          created_at: '2026-12-29T10:00:00Z',
          updated_at: '2026-12-29T10:00:02Z',
        };
      },
    });

    await page.goto('/#chat');

    // Select vibe-planet project and start chat
    await page.getByLabel('Project').selectOption('proj-vibe');
    await expect(page.getByLabel('Working directory')).toHaveValue('/home/alice/workspace/vibe-planet');
    await page.locator('textarea').fill('Project chat with missing local cwd');
    await page.getByRole('button', { name: 'Start', exact: true }).click();

    // Verify POST /api/v1/sessions sends project_id alongside work_dir
    await expect.poll(() => createdBodies.length).toBe(1);
    expect(createdBodies[0]).toMatchObject({
      project_id: 'proj-vibe',
      agent_id: 'agent-1',
      work_dir: '/home/alice/workspace/vibe-planet',
    });

    // In project-grouped history sidebar, conversation MUST be under "vibe-planet", NOT "その他（プロジェクト未設定）"
    const sidebar = page.locator('aside');
    await expect(sidebar.getByText('Project chat with missing local cwd')).toBeVisible();
    await expect(sidebar.getByText('その他（プロジェクト未設定）')).toHaveCount(0);
    await expect(sidebar.getByText('vibe-planet', { exact: true }).first()).toBeVisible();

    // Open the merged local thread from sidebar and send a follow-up -> must preserve work_dir & project_id
    await sidebar.getByText('Project chat with missing local cwd').click();
    await expect(page.getByTestId('conversation-workdir')).toHaveAttribute('title', '/home/alice/workspace/vibe-planet');

    await page.locator('textarea').fill('Follow-up keeping project');
    await page.getByRole('button', { name: 'Send', exact: true }).click();
    await expect.poll(() => promptBodies.length).toBe(1);
    expect(promptBodies[0]).toMatchObject({
      sessionId: 'sess-created-1',
      body: {
        prompt: 'Follow-up keeping project',
      },
    });

    // Returning to New Chat must keep proj-vibe and its workDir selected (not cleared to unassigned)
    await page.getByRole('button', { name: 'New Chat' }).click();
    await expect(page.getByLabel('Project')).toHaveValue('proj-vibe');
    await expect(page.getByLabel('Working directory')).toHaveValue('/home/alice/workspace/vibe-planet');
  });

  test('assigns project correctly for repo-less projects and external managed worktrees', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.addInitScript(() => {
      window.localStorage.setItem('vp_chat_history_view_mode', 'project');
    });

    const { createdBodies } = await setupChatProjectApp(page, {
      initialSessions: [
        {
          id: 'sess-wt-external',
          project_id: 'proj-vibe',
          agent_id: 'agent-1',
          provider: 'agy',
          work_dir: '/home/alice/.vibe-planet/worktrees/vibe-planet-feat-1',
          title: 'External managed worktree chat',
          status: 'completed',
          prompt: 'External managed worktree chat',
          created_at: '2026-12-29T09:00:00Z',
          updated_at: '2026-12-29T09:00:00Z',
        },
      ],
    });

    await page.goto('/#chat');

    const sidebar = page.locator('aside');
    // External managed worktree outside repo_path is grouped under vibe-planet via project_id
    await expect(sidebar.getByText('External managed worktree chat')).toBeVisible();
    await expect(sidebar.getByText('vibe-planet', { exact: true }).first()).toBeVisible();
    await expect(sidebar.getByText('vibe-planet-feat-1')).toHaveCount(0);

    // Switching from proj-vibe to proj-no-path clears previous project's workDir
    await page.getByLabel('Project').selectOption('proj-vibe');
    await expect(page.getByLabel('Working directory')).toHaveValue('/home/alice/workspace/vibe-planet');
    await page.getByLabel('Project').selectOption('proj-no-path');
    await expect(page.getByLabel('Working directory')).toHaveValue('');

    // Sending chat for repo-less project still assigns it to cloud-only-proj (NOT unassigned)
    await page.locator('textarea').fill('Repo-less project chat');
    await page.getByRole('button', { name: 'Start', exact: true }).click();

    await expect.poll(() => createdBodies.length).toBe(1);
    expect(createdBodies[0]).toMatchObject({
      project_id: 'proj-no-path',
    });

    await expect(sidebar.getByText('Repo-less project chat')).toBeVisible();
    await expect(sidebar.getByText('cloud-only-proj', { exact: true }).first()).toBeVisible();
    await expect(sidebar.getByText('その他（プロジェクト未設定）')).toHaveCount(0);
  });
});
