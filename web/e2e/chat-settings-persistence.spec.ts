import { test, expect, Page } from '@playwright/test';

const LAST_CHAT_SETTINGS_KEY = 'vp_chat_last_settings';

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

const mockAgents = [
  {
    id: 'agent-1',
    name: 'devbox-1',
    hostname: 'devbox-1',
    os: 'linux',
    arch: 'amd64',
    version: '1.0.0',
    providers: ['shell', 'agy', 'claude', 'codex'],
    allowed_roots: ['/workspace'],
    status: 'online',
    connection_mode: 'mtls',
    created_at: '2026-01-01T00:00:00Z',
  },
  {
    id: 'agent-2',
    name: 'devbox-2',
    hostname: 'devbox-2',
    os: 'linux',
    arch: 'amd64',
    version: '1.0.0',
    providers: ['shell', 'agy', 'claude', 'codex'],
    allowed_roots: ['/workspace'],
    status: 'online',
    connection_mode: 'mtls',
    created_at: '2026-01-02T00:00:00Z',
  },
];

const mockProjects = [
  {
    id: 'proj-1',
    agent_id: 'agent-1',
    name: 'alpha',
    description: 'Alpha project',
    repo_path: '/workspace/alpha',
    repo_url: '',
    default_branch: 'main',
    setup_script: '',
    default_provider: 'agy',
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
  },
  {
    id: 'proj-2',
    agent_id: 'agent-2',
    name: 'beta',
    description: 'Beta project',
    repo_path: '/workspace/beta',
    repo_url: '',
    default_branch: 'main',
    setup_script: '',
    default_provider: 'claude',
    created_at: '2026-01-02T00:00:00Z',
    updated_at: '2026-01-02T00:00:00Z',
  },
];

const mockModelsByProvider: Record<
  string,
  { id: string; name: string; is_default?: boolean; supported_efforts?: string[]; default_effort?: string }[]
> = {
  agy: [
    {
      id: 'gemini-4-neon',
      name: 'Gemini 4 Neon',
      is_default: true,
      supported_efforts: ['low', 'medium', 'high', 'xhigh'],
      default_effort: 'high',
    },
    {
      id: 'claude-opus-5-5',
      name: 'Claude Opus 5.5',
      supported_efforts: ['low', 'medium', 'high'],
      default_effort: 'high',
    },
  ],
  claude: [
    { id: 'opus', name: 'Opus', is_default: true, supported_efforts: ['low', 'medium', 'high', 'max'] },
    { id: 'sonnet', name: 'Sonnet', supported_efforts: ['low', 'medium', 'high', 'max'] },
    { id: 'haiku', name: 'Haiku', supported_efforts: ['low', 'medium', 'high'] },
  ],
  codex: [
    {
      id: 'gpt-5.4',
      name: 'GPT-5.4',
      is_default: true,
      supported_efforts: ['low', 'medium', 'high', 'xhigh'],
      default_effort: 'medium',
    },
    {
      id: 'gpt-5.3-codex',
      name: 'GPT-5.3-Codex',
      supported_efforts: ['low', 'medium', 'high', 'xhigh'],
      default_effort: 'medium',
    },
  ],
};

async function setupRoutes(
  page: Page,
  opts?: {
    sessions?: any[];
    localSessions?: any[];
    localDetails?: Record<string, any>;
    sessionEvents?: Record<string, any[]>;
    failNextSessionCreate?: () => boolean;
  }
) {
  const sessions = [...(opts?.sessions || [])];
  const createdBodies: any[] = [];
  const promptBodies: Array<{ sessionId: string; body: any }> = [];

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
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: mockProjects }) })
  );
  await page.route('**/api/v1/agents', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ agents: mockAgents, releases: [] }),
    })
  );
  await page.route('**/api/v1/agents/*/models**', (route) => {
    const url = new URL(route.request().url());
    const provider = url.searchParams.get('provider') || 'agy';
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ provider, models: mockModelsByProvider[provider] || [], source: 'live' }),
    });
  });
  await page.route('**/api/v1/agents/*/fs/list**', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ path: '/workspace', exists: true, allowed_roots: ['/workspace'], entries: [] }),
    })
  );
  await page.route('**/api/v1/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/tasks', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: [] }) })
  );
  await page.route('**/api/v1/local-history**', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ sessions: opts?.localSessions || [], errors: [] }),
    })
  );
  await page.route('**/api/v1/agents/*/local-history/session**', (route) => {
    const url = new URL(route.request().url());
    const sid = url.searchParams.get('session_id') || '';
    const detail = opts?.localDetails?.[sid];
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify(detail || { session: null, events: [] }),
    });
  });
  await page.route('**/api/v1/sessions/*/events**', (route) => {
    const match = route.request().url().match(/\/sessions\/([^/]+)\/events/);
    const sid = match?.[1] || '';
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ events: opts?.sessionEvents?.[sid] || [] }),
    });
  });
  await page.route('**/api/v1/sessions/*/prompt', async (route) => {
    const match = route.request().url().match(/\/sessions\/([^/]+)\/prompt/);
    const sid = match?.[1] || '';
    const body = route.request().postDataJSON();
    promptBodies.push({ sessionId: sid, body });
    const target = sessions.find((s) => s.id === sid);
    if (target) {
      target.model = body.model ?? target.model;
      target.reasoning_effort = body.reasoning_effort ?? target.reasoning_effort;
      target.permission_mode = body.permission_mode ?? target.permission_mode;
    }
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ ok: true }),
    });
  });
  await page.route('**/api/v1/sessions', async (route) => {
    if (route.request().method() === 'GET') {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ sessions }),
      });
    }
    if (opts?.failNextSessionCreate?.()) {
      return route.fulfill({
        status: 500,
        contentType: 'application/json',
        body: JSON.stringify({ error: 'agent unavailable' }),
      });
    }
    const body = route.request().postDataJSON();
    createdBodies.push(body);
    const created = {
      id: `sess-created-${createdBodies.length}`,
      agent_id: body.agent_id || mockAgents[0].id,
      provider: body.provider,
      model: body.model || '',
      reasoning_effort: body.reasoning_effort || '',
      permission_mode: body.permission_mode || '',
      work_dir: body.work_dir || '',
      external_session_id: body.external_session_id || '',
      title: body.title || body.prompt,
      status: 'running',
      prompt: body.prompt,
      created_at: '2026-12-15T04:00:00Z',
      updated_at: '2026-12-15T04:00:00Z',
    };
    sessions.unshift(created);
    return route.fulfill({
      status: 201,
      contentType: 'application/json',
      body: JSON.stringify(created),
    });
  });

  return { sessions, createdBodies, promptBodies };
}

async function selectModelAndEffort(page: Page, modelName: string, effortName: string) {
  const modelButton = page.getByRole('button', { name: 'Model', exact: true });
  await modelButton.click();
  await page.getByRole('listbox', { name: 'モデル選択' }).getByRole('option', { name: modelName, exact: true }).click();
  await page
    .getByRole('listbox', { name: 'エフォート設定' })
    .getByRole('option', { name: new RegExp(`^${effortName}\\b`) })
    .click();
}

async function openNewChatFromHistory(page: Page) {
  const newChatBtn = page.getByRole('button', { name: 'New Chat' });
  if (!(await newChatBtn.isVisible())) {
    await page.getByTestId('history-toggle-button').click();
  }
  await newChatBtn.click();
}

test.describe('Chat Settings Persistence', () => {
  test('preserves last chat settings after returning to New Chat and after page reload', async ({ page }) => {
    const { createdBodies } = await setupRoutes(page);

    await page.goto('/');

    const agentSelect = page.getByLabel('Agent');
    const projectSelect = page.getByLabel('Project');
    const workDirInput = page.getByLabel('Working directory');
    const providerGroup = page.getByRole('group', { name: 'Provider' });
    const permissionSelect = page.getByLabel('Permission mode');

    await expect(agentSelect).toBeVisible();
    await expect(agentSelect).toHaveValue('');
    await projectSelect.selectOption('proj-2');
    await expect(agentSelect).toHaveValue('');
    await expect(agentSelect.locator('option[value=""]')).toContainText('devbox-2');
    await expect(workDirInput).toHaveValue('/workspace/beta');

    await workDirInput.fill('/workspace/beta/subdir');
    await providerGroup.getByRole('button', { name: 'Codex', exact: true }).click();
    await selectModelAndEffort(page, 'GPT-5.4', 'XHigh');
    await permissionSelect.selectOption('workspace-write');

    await page.locator('textarea').fill('First persisted settings chat');
    await page.getByRole('button', { name: 'Start', exact: true }).click();

    await expect.poll(() => createdBodies.length).toBe(1);
    expect(createdBodies[0]).toMatchObject({
      agent_id: 'agent-2',
      project_id: 'proj-2',
      work_dir: '/workspace/beta/subdir',
      provider: 'codex',
      model: 'gpt-5.4',
      reasoning_effort: 'xhigh',
      permission_mode: 'workspace-write',
    });

    // Return to New Chat -> last chat settings must be preserved (with Agent still Auto)
    await openNewChatFromHistory(page);

    await expect(agentSelect).toHaveValue('');
    await expect(agentSelect.locator('option[value=""]')).toContainText('devbox-2');
    await expect(projectSelect).toHaveValue('proj-2');
    await expect(workDirInput).toHaveValue('/workspace/beta/subdir');
    await expect(providerGroup.getByRole('button', { name: 'Codex', exact: true })).toHaveAttribute(
      'aria-pressed',
      'true'
    );
    await expect(page.getByRole('button', { name: 'Model', exact: true })).toContainText('GPT-5.4');
    await expect(page.getByRole('button', { name: 'Reasoning effort', exact: true })).toContainText('XHigh');
    await expect(permissionSelect).toHaveValue('workspace-write');

    // Reload page -> settings remain persisted from localStorage (Agent stays Auto)
    await page.reload();

    await expect(agentSelect).toHaveValue('');
    await expect(agentSelect.locator('option[value=""]')).toContainText('devbox-2');
    await expect(projectSelect).toHaveValue('proj-2');
    await expect(workDirInput).toHaveValue('/workspace/beta/subdir');
    await expect(providerGroup.getByRole('button', { name: 'Codex', exact: true })).toHaveAttribute(
      'aria-pressed',
      'true'
    );
    await expect(page.getByRole('button', { name: 'Model', exact: true })).toContainText('GPT-5.4');
    await expect(page.getByRole('button', { name: 'Reasoning effort', exact: true })).toContainText('XHigh');
    await expect(permissionSelect).toHaveValue('workspace-write');

    // Start another chat immediately without touching any settings
    await page.locator('textarea').fill('Second chat reusing last settings');
    await page.getByRole('button', { name: 'Start', exact: true }).click();

    await expect.poll(() => createdBodies.length).toBe(2);
    expect(createdBodies[1]).toMatchObject({
      agent_id: 'agent-2',
      project_id: 'proj-2',
      work_dir: '/workspace/beta/subdir',
      provider: 'codex',
      model: 'gpt-5.4',
      reasoning_effort: 'xhigh',
      permission_mode: 'workspace-write',
    });
  });

  test('keeps Agent on Auto when switching projects across machines, after follow-up sends, and across reload', async ({
    page,
  }) => {
    const managedBeta = {
      id: 'sess-beta-auto',
      agent_id: 'agent-2',
      project_id: 'proj-2',
      provider: 'claude',
      model: 'opus',
      reasoning_effort: 'high',
      permission_mode: 'default',
      work_dir: '/workspace/beta',
      title: 'Beta Auto Followup',
      status: 'completed',
      prompt: 'Review beta',
      created_at: '2026-12-14T09:00:00Z',
      updated_at: '2026-12-14T09:05:00Z',
    };
    const { createdBodies, promptBodies } = await setupRoutes(page, {
      sessions: [managedBeta],
      sessionEvents: {
        'sess-beta-auto': [
          {
            id: 1,
            session_id: 'sess-beta-auto',
            kind: 'user_prompt',
            payload: { text: 'Review beta' },
            created_at: '2026-12-14T09:00:00Z',
          },
        ],
      },
    });

    await page.goto('/');

    const agentSelect = page.getByLabel('Agent');
    const projectSelect = page.getByLabel('Project');
    const workDirInput = page.getByLabel('Working directory');

    await expect(agentSelect).toHaveValue('');

    // 1. Select proj-2 (on agent-2) -> Agent stays Auto and proj-1 (on agent-1) stays selectable
    await projectSelect.selectOption('proj-2');
    await expect(agentSelect).toHaveValue('');
    await expect(agentSelect.locator('option[value=""]')).toContainText('devbox-2');
    await expect(workDirInput).toHaveValue('/workspace/beta');
    const optionsAfterProj2 = await projectSelect
      .locator('option')
      .evaluateAll((els) => els.map((el) => (el as HTMLOptionElement).value));
    expect(optionsAfterProj2).toContain('proj-1');
    expect(optionsAfterProj2).toContain('proj-2');

    // 2. Switch directly to proj-1 (on agent-1) without touching Agent -> Agent stays Auto
    await projectSelect.selectOption('proj-1');
    await expect(agentSelect).toHaveValue('');
    await expect(agentSelect.locator('option[value=""]')).toContainText('devbox-1');
    await expect(workDirInput).toHaveValue('/workspace/alpha');

    // 3. Switch back to proj-2 and start a session -> routes to agent-2 while keeping Auto saved
    await projectSelect.selectOption('proj-2');
    await page.locator('textarea').fill('Start on beta with Auto agent');
    await page.getByRole('button', { name: 'Start', exact: true }).click();
    await expect.poll(() => createdBodies.length).toBe(1);
    expect(createdBodies[0]).toMatchObject({ agent_id: 'agent-2', project_id: 'proj-2' });

    // 4. Send a follow-up in a completed managed session -> Agent must STILL stay Auto on New Chat
    await page.goto('/#chat/s/sess-beta-auto');
    await expect(page.getByText('Review beta')).toBeVisible();
    await page.locator('textarea').fill('Follow up on beta');
    await page.getByRole('button', { name: 'Send', exact: true }).click();
    await expect.poll(() => promptBodies.length).toBe(1);

    await openNewChatFromHistory(page);
    await expect(agentSelect).toHaveValue('');
    await expect(projectSelect).toHaveValue('proj-2');
    await projectSelect.selectOption('proj-1');
    await expect(agentSelect).toHaveValue('');
    await expect(agentSelect.locator('option[value=""]')).toContainText('devbox-1');

    // 5. Start chat on proj-1 -> routes to agent-1 while keeping Auto persisted across reload
    await page.locator('textarea').fill('Now instruct alpha while still Auto');
    await page.getByRole('button', { name: 'Start', exact: true }).click();
    await expect.poll(() => createdBodies.length).toBe(2);
    expect(createdBodies[1]).toMatchObject({ agent_id: 'agent-1', project_id: 'proj-1' });

    await page.reload();
    await openNewChatFromHistory(page);
    await expect(agentSelect).toHaveValue('');
    await expect(projectSelect).toHaveValue('proj-1');
    const optionsAfterReload = await projectSelect
      .locator('option')
      .evaluateAll((els) => els.map((el) => (el as HTMLOptionElement).value));
    expect(optionsAfterReload).toContain('proj-1');
    expect(optionsAfterReload).toContain('proj-2');
  });

  test('updates persisted settings on managed/local send and ignores view-only visits or failed sends', async ({
    page,
  }) => {
    let shouldFailCreate = false;
    const managedOther = {
      id: 'sess-other',
      agent_id: 'agent-1',
      provider: 'codex',
      model: 'gpt-5.3-codex',
      reasoning_effort: 'low',
      permission_mode: 'read-only',
      work_dir: '/workspace/alpha',
      title: 'View Only Session',
      status: 'completed',
      prompt: 'Inspect logs',
      created_at: '2026-12-14T08:00:00Z',
      updated_at: '2026-12-14T08:05:00Z',
    };
    const managedBeta = {
      id: 'sess-beta',
      agent_id: 'agent-2',
      provider: 'claude',
      model: 'opus',
      reasoning_effort: 'high',
      permission_mode: 'default',
      work_dir: '/workspace/beta',
      title: 'Beta Session',
      status: 'completed',
      prompt: 'Review beta',
      created_at: '2026-12-14T09:00:00Z',
      updated_at: '2026-12-14T09:05:00Z',
    };
    const localCodex = {
      id: 'local-codex-1',
      external_session_id: 'ext-codex-1',
      provider: 'codex',
      title: 'Local Codex Thread',
      cwd: '/workspace/alpha',
      model: 'gpt-5.3-codex',
      reasoning_effort: 'low',
      message_count: 2,
      created_at: '2026-12-14T07:00:00Z',
      updated_at: '2026-12-14T07:05:00Z',
      agent_id: 'agent-1',
      agent_name: 'devbox-1',
    };

    const { createdBodies, promptBodies } = await setupRoutes(page, {
      sessions: [managedOther, managedBeta],
      localSessions: [localCodex],
      localDetails: {
        'local-codex-1': {
          session: localCodex,
          events: [
            { id: 1, kind: 'user_prompt', payload: { text: 'Initial local prompt' }, created_at: '2026-12-14T07:00:00Z' },
          ],
          version: 'v1',
        },
      },
      sessionEvents: {
        'sess-other': [
          { id: 1, session_id: 'sess-other', kind: 'user_prompt', payload: { text: 'Inspect logs' }, created_at: '2026-12-14T08:00:00Z' },
        ],
        'sess-beta': [
          { id: 1, session_id: 'sess-beta', kind: 'user_prompt', payload: { text: 'Review beta' }, created_at: '2026-12-14T09:00:00Z' },
        ],
      },
      failNextSessionCreate: () => shouldFailCreate,
    });

    await page.goto('/');

    const agentSelect = page.getByLabel('Agent');
    const projectSelect = page.getByLabel('Project');
    const workDirInput = page.getByLabel('Working directory');
    const providerGroup = page.getByRole('group', { name: 'Provider' });
    const permissionSelect = page.getByLabel('Permission mode');

    // 1. Start a chat with explicitly pinned agent-1 + Claude Code + Sonnet + Medium + acceptEdits on proj-1
    await agentSelect.selectOption('agent-1');
    await projectSelect.selectOption('proj-1');
    await providerGroup.getByRole('button', { name: 'Claude Code', exact: true }).click();
    await selectModelAndEffort(page, 'Sonnet', 'Medium');
    await permissionSelect.selectOption('acceptEdits');
    await page.locator('textarea').fill('Initial alpha chat');
    await page.getByRole('button', { name: 'Start', exact: true }).click();
    await expect.poll(() => createdBodies.length).toBe(1);

    // 2. Open another session without sending -> New Chat must still keep the first chat's settings
    await page.goto('/#chat/s/sess-other');
    await expect(page.getByText('Inspect logs')).toBeVisible();
    await openNewChatFromHistory(page);

    await expect(agentSelect).toHaveValue('agent-1');
    await expect(projectSelect).toHaveValue('proj-1');
    await expect(workDirInput).toHaveValue('/workspace/alpha');
    await expect(providerGroup.getByRole('button', { name: 'Claude Code', exact: true })).toHaveAttribute(
      'aria-pressed',
      'true'
    );
    await expect(page.getByRole('button', { name: 'Model', exact: true })).toContainText('Sonnet');
    await expect(page.getByRole('button', { name: 'Reasoning effort', exact: true })).toContainText('Medium');
    await expect(permissionSelect).toHaveValue('acceptEdits');

    // 3. Send follow-up inside managed session sess-beta with updated model/effort/permission -> updates saved settings
    await page.goto('/#chat/s/sess-beta');
    await expect(page.getByText('Review beta')).toBeVisible();
    await selectModelAndEffort(page, 'Haiku', 'Low');
    await permissionSelect.selectOption('bypass');
    await page.locator('textarea').fill('Continue beta review');
    await page.getByRole('button', { name: 'Send', exact: true }).click();
    await expect.poll(() => promptBodies.length).toBe(1);

    await openNewChatFromHistory(page);
    await expect(agentSelect).toHaveValue('agent-2');
    await expect(projectSelect).toHaveValue('proj-2');
    await expect(workDirInput).toHaveValue('/workspace/beta');
    await expect(providerGroup.getByRole('button', { name: 'Claude Code', exact: true })).toHaveAttribute(
      'aria-pressed',
      'true'
    );
    await expect(page.getByRole('button', { name: 'Model', exact: true })).toContainText('Haiku');
    await expect(page.getByRole('button', { name: 'Reasoning effort', exact: true })).toContainText('Low');
    await expect(permissionSelect).toHaveValue('bypass');

    // 4. Resume local CLI session -> updates saved settings
    await page.goto('/#chat/l/agent-1/local-codex-1');
    await expect(page.getByText('Initial local prompt')).toBeVisible();
    await selectModelAndEffort(page, 'GPT-5.4', 'High');
    await permissionSelect.selectOption('approve-for-me');
    await page.locator('textarea').fill('Continue local codex');
    await page.getByRole('button', { name: 'Send', exact: true }).click();
    await expect.poll(() => createdBodies.length).toBe(2);

    await openNewChatFromHistory(page);
    await expect(agentSelect).toHaveValue('agent-1');
    await expect(projectSelect).toHaveValue('proj-1');
    await expect(workDirInput).toHaveValue('/workspace/alpha');
    await expect(providerGroup.getByRole('button', { name: 'Codex', exact: true })).toHaveAttribute(
      'aria-pressed',
      'true'
    );
    await expect(page.getByRole('button', { name: 'Model', exact: true })).toContainText('GPT-5.4');
    await expect(page.getByRole('button', { name: 'Reasoning effort', exact: true })).toContainText('High');
    await expect(permissionSelect).toHaveValue('approve-for-me');

    // 5. Failed send does NOT overwrite previously saved settings
    shouldFailCreate = true;
    await providerGroup.getByRole('button', { name: 'Shell', exact: true }).click();
    await page.locator('textarea').fill('This send fails');
    await page.getByRole('button', { name: 'Start', exact: true }).click();
    await expect(page.getByText('agent unavailable')).toBeVisible();

    await page.reload();
    await expect(providerGroup.getByRole('button', { name: 'Codex', exact: true })).toHaveAttribute(
      'aria-pressed',
      'true'
    );
    await expect(page.getByRole('button', { name: 'Model', exact: true })).toContainText('GPT-5.4');
    await expect(page.getByRole('button', { name: 'Reasoning effort', exact: true })).toContainText('High');
    await expect(permissionSelect).toHaveValue('approve-for-me');
  });

  test('safely falls back for deleted agent/project and invalid permission mode', async ({ page }) => {
    await setupRoutes(page);

    await page.addInitScript(
      ({ key, val }) => {
        window.localStorage.setItem(key, val);
      },
      {
        key: LAST_CHAT_SETTINGS_KEY,
        val: JSON.stringify({
          agentId: 'agent-deleted',
          projectId: 'proj-deleted',
          workDir: '/workspace/custom',
          provider: 'claude',
          model: 'sonnet',
          reasoningEffort: 'high',
          permissionMode: 'nonexistent-mode',
        }),
      }
    );

    await page.goto('/');

    const agentSelect = page.getByLabel('Agent');
    const projectSelect = page.getByLabel('Project');
    const workDirInput = page.getByLabel('Working directory');
    const providerGroup = page.getByRole('group', { name: 'Provider' });
    const permissionSelect = page.getByLabel('Permission mode');

    await expect(agentSelect).toHaveValue('');
    await expect(projectSelect).toHaveValue('');
    await expect(workDirInput).toHaveValue('/workspace/custom');
    await expect(providerGroup.getByRole('button', { name: 'Claude Code', exact: true })).toHaveAttribute(
      'aria-pressed',
      'true'
    );
    await expect(page.getByRole('button', { name: 'Model', exact: true })).toContainText('Sonnet');
    await expect(page.getByRole('button', { name: 'Reasoning effort', exact: true })).toContainText('High');
    await expect(permissionSelect).toHaveValue('default');
  });

  test('recovers gracefully from malformed JSON in localStorage', async ({ page }) => {
    await setupRoutes(page);

    await page.addInitScript((key) => {
      window.localStorage.setItem(key, '{broken-json');
    }, LAST_CHAT_SETTINGS_KEY);

    await page.goto('/');

    const providerGroup = page.getByRole('group', { name: 'Provider' });
    const permissionSelect = page.getByLabel('Permission mode');

    await expect(providerGroup.getByRole('button', { name: 'Antigravity (agy)', exact: true })).toHaveAttribute(
      'aria-pressed',
      'true'
    );
    await expect(permissionSelect).toHaveValue('default');
  });
});
