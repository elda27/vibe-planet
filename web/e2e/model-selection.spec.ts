import { test, expect, Page, WebSocketRoute } from '@playwright/test';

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
  providers: ['shell', 'agy', 'claude', 'codex'],
  allowed_roots: ['/home/dev/workspace'],
  status: 'online',
  connection_mode: 'mtls',
  created_at: '2026-01-01T00:00:00Z',
};

const mockModelsByProvider: Record<
  string,
  {
    id: string;
    name: string;
    is_default?: boolean;
    supported_efforts?: string[];
    default_effort?: string;
  }[]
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
      id: 'gemini-pro-orchestrator-neon',
      name: 'Orchestrator (Neon)',
    },
    {
      id: 'claude-opus-5-5',
      name: 'Claude Opus 5.5',
      supported_efforts: ['low', 'medium', 'high'],
      default_effort: 'high',
    },
  ],
  claude: [
    {
      id: 'opus',
      name: 'Opus',
      is_default: true,
      supported_efforts: ['low', 'medium', 'high', 'xhigh', 'max'],
    },
    {
      id: 'sonnet',
      name: 'Sonnet',
      supported_efforts: ['low', 'medium', 'high', 'xhigh', 'max'],
    },
    {
      id: 'haiku',
      name: 'Haiku',
      supported_efforts: ['low', 'medium', 'high', 'xhigh', 'max'],
    },
  ],
  codex: [
    {
      id: 'gpt-6.3-astra',
      name: 'GPT-6.3-Astra',
      is_default: true,
      supported_efforts: ['low', 'medium', 'high', 'xhigh', 'max'],
      default_effort: 'medium',
    },
    {
      id: 'gpt-6.2-sol',
      name: 'GPT-6.2-Sol',
      supported_efforts: ['low', 'medium', 'high'],
      default_effort: 'low',
    },
  ],
};

async function setupBaseRoutes(
  page: Page,
  opts?: {
    sessions?: any[];
    localSessions?: any[];
    localDetails?: Record<string, any>;
    sessionEvents?: Record<string, any[]>;
    onSocket?: (socket: WebSocketRoute) => void;
  }
) {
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
  await page.routeWebSocket('**/api/v1/ws**', (socket) => opts?.onSocket?.(socket));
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
  await page.route('**/api/v1/agents/*/models**', (route) => {
    const url = new URL(route.request().url());
    const provider = url.searchParams.get('provider') || 'agy';
    const models = mockModelsByProvider[provider] || [];
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ provider, models, source: 'live' }),
    });
  });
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
  if (opts?.localDetails) {
    await page.route('**/api/v1/agents/*/local-history/session**', (route) => {
      const url = new URL(route.request().url());
      const sid = url.searchParams.get('session_id') || '';
      const detail = opts.localDetails?.[sid];
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify(detail || { session: null, events: [] }),
      });
    });
  }
  await page.route('**/api/v1/sessions/*/events**', (route) => {
    const match = route.request().url().match(/\/sessions\/([^/]+)\/events/);
    const sid = match?.[1] || '';
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ events: opts?.sessionEvents?.[sid] || [] }),
    });
  });
  if (opts?.sessions) {
    await page.route('**/api/v1/sessions', (route) => {
      if (route.request().method() === 'GET') {
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ sessions: opts.sessions }),
        });
      }
      return route.fallback();
    });
  }
}

test.describe('Chat Model Selection & Reasoning Effort Flow', () => {
  test('hides effort in model list, flows model selection -> effort setting, switches providers, and hides for shell', async ({
    page,
  }) => {
    const createdBodies: any[] = [];
    const sessions: any[] = [];

    await setupBaseRoutes(page);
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
      const created = {
        id: 'sess-new-1',
        agent_id: mockAgent.id,
        provider: body.provider,
        model: body.model || '',
        reasoning_effort: body.reasoning_effort || '',
        title: body.prompt,
        status: 'running',
        prompt: body.prompt,
        created_at: '2026-12-14T10:00:00Z',
        updated_at: '2026-12-14T10:00:00Z',
      };
      sessions.push(created);
      return route.fulfill({
        status: 201,
        contentType: 'application/json',
        body: JSON.stringify(created),
      });
    });

    await page.goto('/');

    const modelButton = page.getByRole('button', { name: 'Model', exact: true });
    await expect(modelButton).toBeVisible();
    await modelButton.click();

    // Step 1: Model list shows clean model names WITHOUT reasoning effort labels
    const modelList = page.getByRole('listbox', { name: 'モデル選択' });
    await expect(modelList).toBeVisible();
    await expect(modelList.getByRole('option', { name: 'Gemini 4 Neon', exact: true })).toBeVisible();
    await expect(modelList.getByText(/Gemini 4 Neon \(High\)/)).toHaveCount(0);
    await expect(modelList.getByText(/Gemini 4 Neon \(XHigh\)/)).toHaveCount(0);

    // Selecting a model without effort support closes immediately and hides effort trigger
    await modelList.getByRole('option', { name: 'Orchestrator (Neon)', exact: true }).click();
    await expect(page.getByRole('listbox', { name: 'エフォート設定' })).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Reasoning effort', exact: true })).toHaveCount(0);
    await expect(modelButton).toContainText('Orchestrator (Neon)');

    const providerGroup = page.getByRole('group', { name: 'Provider' });

    // Switch provider to Codex -> model options update to Codex models
    await providerGroup.getByRole('button', { name: 'Codex', exact: true }).click();
    await modelButton.click();
    await expect(page.getByRole('listbox', { name: 'モデル選択' }).getByRole('option', { name: 'GPT-6.3-Astra', exact: true })).toBeVisible();
    await page.keyboard.press('Escape');

    // Switch provider to Shell -> model selector hidden
    await providerGroup.getByRole('button', { name: 'Shell', exact: true }).click();
    await expect(modelButton).toBeHidden();

    // Switch back to Antigravity (agy), pick Gemini 4 Neon -> then pick XHigh effort -> start chat
    await providerGroup.getByRole('button', { name: 'Antigravity (agy)', exact: true }).click();
    await expect(modelButton).toBeVisible();
    await modelButton.click();

    await page.getByRole('listbox', { name: 'モデル選択' }).getByRole('option', { name: 'Gemini 4 Neon', exact: true }).click();

    // Step 2: Effort setting automatically appears after selecting the model
    const effortList = page.getByRole('listbox', { name: 'エフォート設定' });
    await expect(effortList).toBeVisible();
    await effortList.getByRole('option', { name: /XHigh/ }).click();

    await expect(effortList).toBeHidden();
    await expect(modelButton).toContainText('Gemini 4 Neon');
    await expect(page.getByRole('button', { name: 'Reasoning effort', exact: true })).toContainText('XHigh');

    await page.locator('textarea').fill('Refactor the API client');
    await page.getByRole('button', { name: 'Start', exact: true }).click();

    await expect.poll(() => createdBodies.length).toBe(1);
    expect(createdBodies[0].provider).toBe('agy');
    expect(createdBodies[0].model).toBe('gemini-4-neon');
    expect(createdBodies[0].reasoning_effort).toBe('xhigh');
  });

  test('displays current model in managed session and allows changing model and effort or resetting to default mid-conversation', async ({
    page,
  }) => {
    const promptBodies: any[] = [];
    const managedSession = {
      id: 'sess-claude-1',
      agent_id: mockAgent.id,
      provider: 'claude',
      model: 'opus',
      reasoning_effort: '',
      title: 'Architecture Review',
      status: 'completed',
      prompt: 'Review auth middleware',
      created_at: '2026-12-14T09:00:00Z',
      updated_at: '2026-12-14T09:05:00Z',
    };

    await setupBaseRoutes(page, {
      sessions: [managedSession],
      sessionEvents: {
        'sess-claude-1': [
          { id: 1, session_id: 'sess-claude-1', kind: 'user_prompt', payload: { text: 'Review auth middleware' }, created_at: '2026-12-14T09:00:00Z' },
          { id: 2, session_id: 'sess-claude-1', kind: 'assistant_message', payload: { text: 'Looks solid.' }, created_at: '2026-12-14T09:00:05Z' },
        ],
      },
    });

    await page.route('**/api/v1/sessions/sess-claude-1/prompt', async (route) => {
      const body = route.request().postDataJSON();
      promptBodies.push(body);
      managedSession.model = body.model ?? managedSession.model;
      managedSession.reasoning_effort = body.reasoning_effort ?? managedSession.reasoning_effort;
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          ok: true,
          model: managedSession.model,
          reasoning_effort: managedSession.reasoning_effort,
        }),
      });
    });

    await page.goto('/#chat/s/sess-claude-1');

    // Header badge displays current model
    await expect(page.getByText('claude (opus)')).toBeVisible();

    const modelButton = page.getByRole('button', { name: 'Model', exact: true });
    await expect(modelButton).toContainText('Opus');

    // Switch to Sonnet -> High effort and send follow-up
    await modelButton.click();
    await page.getByRole('listbox', { name: 'モデル選択' }).getByRole('option', { name: 'Sonnet', exact: true }).click();
    await page.getByRole('listbox', { name: 'エフォート設定' }).getByRole('option', { name: /High/ }).first().click();

    await page.locator('textarea').fill('Now summarize in Japanese');
    await page.getByRole('button', { name: 'Send', exact: true }).click();

    await expect.poll(() => promptBodies.length).toBe(1);
    expect(promptBodies[0].model).toBe('sonnet');
    expect(promptBodies[0].reasoning_effort).toBe('high');
    await expect(page.getByText('claude (sonnet · High)')).toBeVisible();

    // Reset back to Default ("") and Default effort ("") and send another follow-up
    await modelButton.click();
    await page.getByRole('listbox', { name: 'モデル選択' }).getByRole('option', { name: /Default/ }).click();
    await page.getByRole('listbox', { name: 'エフォート設定' }).getByRole('option', { name: /Default/ }).click();

    await page.locator('textarea').fill('Use default model next');
    await page.getByRole('button', { name: 'Send', exact: true }).click();

    await expect.poll(() => promptBodies.length).toBe(2);
    expect(promptBodies[1].model).toBe('');
    expect(promptBodies[1].reasoning_effort).toBe('');
  });

  test('supports entering a custom model ID', async ({ page }) => {
    const createdBodies: any[] = [];
    await setupBaseRoutes(page);
    await page.route('**/api/v1/sessions', async (route) => {
      if (route.request().method() === 'GET') {
        return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [] }) });
      }
      const body = route.request().postDataJSON();
      createdBodies.push(body);
      return route.fulfill({
        status: 201,
        contentType: 'application/json',
        body: JSON.stringify({
          id: 'sess-custom-1',
          agent_id: mockAgent.id,
          provider: body.provider,
          model: body.model,
          reasoning_effort: body.reasoning_effort || '',
          title: body.prompt,
          status: 'running',
          prompt: body.prompt,
          created_at: '2026-12-14T10:00:00Z',
          updated_at: '2026-12-14T10:00:00Z',
        }),
      });
    });

    await page.goto('/');
    await page.getByRole('button', { name: 'Claude Code', exact: true }).click();

    const modelButton = page.getByRole('button', { name: 'Model', exact: true });
    await modelButton.click();
    await page.getByRole('button', { name: 'カスタムモデルを入力...', exact: true }).click();

    const customInput = page.getByPlaceholder('モデルIDを入力...');
    await expect(customInput).toBeVisible();
    await customInput.fill('claude-fable-5-1[1m]');
    await page.getByRole('button', { name: '適用', exact: true }).click();

    await expect(modelButton).toContainText('claude-fable-5-1[1m]');
    await page.locator('textarea').fill('Analyze large codebase');
    await page.getByRole('button', { name: 'Start', exact: true }).click();

    await expect.poll(() => createdBodies.length).toBe(1);
    expect(createdBodies[0].model).toBe('claude-fable-5-1[1m]');
    expect(createdBodies[0].reasoning_effort).toBe('');
  });

  test('allows changing model and effort when resuming a local CLI history conversation', async ({ page }) => {
    const createdBodies: any[] = [];
    const localSession = {
      id: 'codex-local-1',
      external_session_id: 'thread-abc-123',
      provider: 'codex',
      title: 'Fix build script',
      cwd: '/home/dev/workspace',
      model: 'gpt-6.2-sol',
      reasoning_effort: 'low',
      message_count: 2,
      created_at: '2026-12-14T08:00:00Z',
      updated_at: '2026-12-14T08:05:00Z',
      agent_id: mockAgent.id,
      agent_name: mockAgent.name,
    };

    await setupBaseRoutes(page, {
      sessions: [],
      localSessions: [localSession],
      localDetails: {
        'codex-local-1': {
          session: localSession,
          events: [
            { id: 1, kind: 'user_prompt', payload: { text: 'Fix build script' }, created_at: '2026-12-14T08:00:00Z' },
            { id: 2, kind: 'assistant_message', payload: { text: 'Fixed Makefile.' }, created_at: '2026-12-14T08:01:00Z' },
          ],
          version: 'v1',
        },
      },
    });

    await page.route('**/api/v1/sessions', async (route) => {
      if (route.request().method() === 'GET') {
        return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [] }) });
      }
      const body = route.request().postDataJSON();
      createdBodies.push(body);
      return route.fulfill({
        status: 201,
        contentType: 'application/json',
        body: JSON.stringify({
          id: 'sess-resumed-1',
          agent_id: mockAgent.id,
          external_session_id: body.external_session_id,
          provider: body.provider,
          model: body.model,
          reasoning_effort: body.reasoning_effort,
          title: body.title,
          status: 'running',
          prompt: body.prompt,
          created_at: '2026-12-14T10:10:00Z',
          updated_at: '2026-12-14T10:10:00Z',
        }),
      });
    });

    await page.goto('/#chat/l/agent-1/codex-local-1');

    const modelButton = page.getByRole('button', { name: 'Model', exact: true });
    await expect(modelButton).toContainText('GPT-6.2-Sol');
    await expect(page.getByRole('button', { name: 'Reasoning effort', exact: true })).toContainText('Low');

    await modelButton.click();
    await page.getByRole('listbox', { name: 'モデル選択' }).getByRole('option', { name: 'GPT-6.3-Astra', exact: true }).click();
    await page.getByRole('listbox', { name: 'エフォート設定' }).getByRole('option', { name: /Max/ }).click();

    await page.locator('textarea').fill('Run full tests now');
    await page.getByRole('button', { name: 'Send', exact: true }).click();

    await expect.poll(() => createdBodies.length).toBe(1);
    expect(createdBodies[0].external_session_id).toBe('thread-abc-123');
    expect(createdBodies[0].model).toBe('gpt-6.3-astra');
    expect(createdBodies[0].reasoning_effort).toBe('max');
  });

  test('normalizes legacy effort-suffixed agy model lists and supports back navigation from effort step', async ({
    page,
  }) => {
    await setupBaseRoutes(page);
    await page.route('**/api/v1/agents/*/models**', (route) => {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          provider: 'agy',
          models: [
            { id: 'gemini-4-neon-high', name: 'Gemini 4 Neon (High)', is_default: true },
            { id: 'gemini-4-neon-xhigh', name: 'Gemini 4 Neon (XHigh)' },
            { id: 'gemini-4-neon-low', name: 'Gemini 4 Neon (Low)' },
            { id: 'claude-opus-5-5-medium', name: 'Claude Opus 5.5 (Medium)' },
            { id: 'claude-opus-5-5-high', name: 'Claude Opus 5.5 (High)' },
          ],
          source: 'live',
        }),
      });
    });

    await page.goto('/');

    const modelButton = page.getByRole('button', { name: 'Model', exact: true });
    await modelButton.click();

    const modelList = page.getByRole('listbox', { name: 'モデル選択' });
    await expect(modelList.getByRole('option', { name: 'Gemini 4 Neon', exact: true })).toHaveCount(1);
    await expect(modelList.getByRole('option', { name: 'Claude Opus 5.5', exact: true })).toHaveCount(1);
    await expect(modelList.getByText(/\(High\)|\(XHigh\)|\(Low\)|\(Medium\)/)).toHaveCount(0);

    // Go to effort step, then go back to model list, then pick Claude Opus 5.5 -> Medium
    await modelList.getByRole('option', { name: 'Gemini 4 Neon', exact: true }).click();
    const effortList = page.getByRole('listbox', { name: 'エフォート設定' });
    await expect(effortList).toBeVisible();
    await page.getByRole('button', { name: 'モデル選択に戻る', exact: true }).click();

    await expect(modelList).toBeVisible();
    await modelList.getByRole('option', { name: 'Claude Opus 5.5', exact: true }).click();
    await expect(effortList).toBeVisible();
    await effortList.getByRole('option', { name: /Medium/ }).click();

    await expect(modelButton).toContainText('Claude Opus 5.5');
    await expect(page.getByRole('button', { name: 'Reasoning effort', exact: true })).toContainText('Medium');
  });
});

test('keeps the current turn elapsed time when opening and reloading a running conversation', async ({ page }) => {
  const sessionId = 'sess-running';
  const openedAt = '2026-12-14T10:07:05Z';
  const session = {
    id: sessionId,
    agent_id: mockAgent.id,
    provider: 'claude',
    title: 'Running conversation',
    status: 'running',
    prompt: 'Initial request',
    created_at: '2026-12-14T10:00:00Z',
    updated_at: '2026-12-14T10:07:00Z',
  };
  const events = [
    { id: 1, kind: 'user_prompt', payload: { text: 'Initial request' }, created_at: session.created_at },
    { id: 2, kind: 'assistant_message', payload: { text: 'Initial answer' }, created_at: '2026-12-14T10:02:00Z' },
    { id: 3, kind: 'user_prompt', payload: { text: 'Follow-up request' }, created_at: '2026-12-14T10:05:00Z' },
    { id: 4, kind: 'assistant_message', payload: { text: 'Working on the follow-up' }, created_at: session.updated_at },
  ].map((event) => ({ ...event, session_id: sessionId }));
  let socket: WebSocketRoute | undefined;
  await setupBaseRoutes(page, {
    sessions: [session],
    sessionEvents: { [sessionId]: events },
    onSocket: (connection) => { socket = connection; },
  });
  await page.clock.setFixedTime(openedAt);
  await page.goto(`/#chat/s/${sessionId}`);

  const elapsed = page.getByText(/^経過時間 /);
  await expect(elapsed).toHaveText('経過時間 2:05');

  const output = {
    id: 5,
    session_id: sessionId,
    kind: 'assistant_message',
    payload: { text: 'More progress' },
    created_at: openedAt,
  };
  events.push(output);
  await expect.poll(() => Boolean(socket)).toBe(true);
  socket!.send(JSON.stringify({ type: 'session.event', payload: output }));
  await expect(page.getByText('More progress')).toBeVisible();
  await expect(elapsed).toHaveText('経過時間 2:05');

  await page.clock.setFixedTime('2026-12-14T10:07:08Z');
  await expect(elapsed).toHaveText('経過時間 2:08');
  await page.reload();
  await expect(elapsed).toHaveText('経過時間 2:08');
});
