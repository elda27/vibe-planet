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

interface MockAgentState {
  id: string;
  name: string;
  hostname: string;
  os: string;
  arch: string;
  version: string;
  providers: string[];
  allowed_roots: string[];
  status: 'online' | 'offline';
  connection_mode: string;
  created_at: string;
}

function makeAgent(status: 'online' | 'offline' = 'online'): MockAgentState {
  return {
    id: 'agent-1',
    name: 'devbox-main',
    hostname: 'devbox-main',
    os: 'linux',
    arch: 'amd64',
    version: '1.0.0',
    providers: ['shell', 'agy', 'claude', 'codex'],
    allowed_roots: ['/home/dev/workspace'],
    status,
    connection_mode: 'mtls',
    created_at: '2026-01-01T00:00:00Z',
  };
}

async function setupBaseRoutes(
  page: Page,
  opts: {
    agents: MockAgentState[];
    sessions?: any[];
    sessionEvents?: Record<string, any[]>;
    onEventsSocket?: (ws: WebSocketRoute) => void;
    onLoginSocket?: (ws: WebSocketRoute) => void;
  }
) {
  const sessions = opts.sessions || [];
  const sessionEvents = opts.sessionEvents || {};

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
  await page.routeWebSocket('**/api/v1/ws/events**', (socket) => {
    opts.onEventsSocket?.(socket);
  });
  await page.routeWebSocket('**/api/v1/agents/*/provider-login/ws**', (socket) => {
    opts.onLoginSocket?.(socket);
  });
  await page.route('**/api/v1/projects', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: [] }) })
  );
  await page.route('**/api/v1/agents', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ agents: opts.agents, releases: [] }),
    })
  );
  await page.route('**/api/v1/agents/*/models**', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ provider: 'agy', models: [], source: 'live' }),
    })
  );
  await page.route('**/api/v1/agents/*/git/changes**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ files: [], branch: 'main' }) })
  );
  await page.route('**/api/v1/settings/user', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ settings: {} }) })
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
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [], errors: [] }) })
  );
  await page.route('**/api/v1/sessions/*/events**', (route) => {
    const match = route.request().url().match(/\/sessions\/([^/]+)\/events/);
    const sid = match?.[1] || '';
    const afterMatch = route.request().url().match(/after_id=(\d+)/);
    const afterId = afterMatch ? Number(afterMatch[1]) : 0;
    const list = (sessionEvents[sid] || []).filter((ev) => ev.id > afterId);
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ events: list }),
    });
  });

  return { sessions, sessionEvents };
}

test.describe('Instruction Queue (Login, Offline, Send Errors, Busy)', () => {
  test('auto-queues failed prompt on provider auth_required, allows queueing more, and drains sequentially after login succeeds', async ({
    page,
  }) => {
    const agent = makeAgent('online');
    const session = {
      id: 'sess-auth-1',
      agent_id: agent.id,
      provider: 'agy',
      model: '',
      permission_mode: 'default',
      title: 'Initial chat',
      status: 'completed',
      prompt: 'Hello',
      work_dir: '/home/dev/workspace',
      created_at: '2026-12-16T09:00:00Z',
      updated_at: '2026-12-16T09:00:00Z',
    };
    const events: any[] = [
      { id: 1, session_id: session.id, kind: 'user_prompt', payload: { text: 'Hello' }, created_at: '2026-12-16T09:00:00Z' },
      { id: 2, session_id: session.id, kind: 'assistant_message', payload: { text: 'Hi!' }, created_at: '2026-12-16T09:00:01Z' },
    ];
    let nextEventId = 3;
    const sentPrompts: string[] = [];
    let eventsWs: WebSocketRoute | null = null;
    let loginWs: WebSocketRoute | null = null;

    await setupBaseRoutes(page, {
      agents: [agent],
      sessions: [session],
      sessionEvents: { [session.id]: events },
      onEventsSocket: (ws) => {
        eventsWs = ws;
      },
      onLoginSocket: (ws) => {
        loginWs = ws;
      },
    });

    await page.route('**/api/v1/sessions', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [session] }) })
    );
    await page.route(`**/api/v1/sessions/${session.id}/prompt`, async (route) => {
      const body = route.request().postDataJSON();
      sentPrompts.push(body.prompt);
      session.status = 'running';
      const ev = {
        id: nextEventId++,
        session_id: session.id,
        kind: 'user_prompt',
        payload: { text: body.prompt },
        created_at: new Date().toISOString(),
      };
      events.push(ev);
      return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ ok: true }) });
    });

    await page.goto(`/#chat/s/${session.id}`);
    await expect(page.getByText('Hi!')).toBeVisible();
    await expect.poll(() => eventsWs !== null).toBe(true);

    // 1. User sends a prompt -> agent fails with auth_required
    await page.locator('textarea').fill('READMEを更新して');
    await page.getByRole('button', { name: 'Send', exact: true }).click();
    await expect.poll(() => sentPrompts.length).toBe(1);

    const authEv = {
      id: nextEventId++,
      session_id: session.id,
      kind: 'auth_required',
      payload: {
        provider: 'agy',
        message: 'agy のログインエラーが発生しました。',
      },
      created_at: new Date().toISOString(),
    };
    events.push(authEv);
    session.status = 'failed';
    eventsWs!.send(JSON.stringify({ type: 'session.event', payload: authEv }));
    eventsWs!.send(
      JSON.stringify({ type: 'session.status', payload: { session_id: session.id, status: 'failed' } })
    );

    // The failed prompt is automatically queued with ログイン待ち status
    const queueRegion = page.getByRole('region', { name: '送信キュー' });
    await expect(queueRegion).toBeVisible();
    await expect(queueRegion.getByText('READMEを更新して')).toBeVisible();
    await expect(queueRegion.getByText('ログイン待ち').first()).toBeVisible();

    // 2. While waiting for login, user queues a second instruction directly
    await page.locator('textarea').fill('テストも追加して');
    await page.getByRole('button', { name: 'キューに追加' }).click();
    await expect(queueRegion.getByText('テストも追加して')).toBeVisible();
    await expect(queueRegion.getByText('2件')).toBeVisible();
    expect(sentPrompts).toEqual(['READMEを更新して']);

    // 3. User opens login modal from the queue panel and completes login
    await queueRegion.getByRole('button', { name: /Antigravity \(agy\) にログイン/ }).click();
    await expect.poll(() => loginWs !== null).toBe(true);

    // Simulate successful provider CLI login exit (exit_code: 0)
    loginWs!.send(JSON.stringify({ closed: true, exit_code: 0 }));

    // 4. First queued instruction should automatically be sent!
    await expect.poll(() => sentPrompts.length).toBe(2);
    expect(sentPrompts[1]).toBe('READMEを更新して');
    await expect(queueRegion.getByText('1件')).toBeVisible();
    await expect(queueRegion.getByText('テストも追加して')).toBeVisible();

    // 5. When 1st turn completes, 2nd queued instruction automatically drains!
    session.status = 'completed';
    eventsWs!.send(
      JSON.stringify({ type: 'session.status', payload: { session_id: session.id, status: 'completed' } })
    );
    await expect.poll(() => sentPrompts.length).toBe(3);
    expect(sentPrompts[2]).toBe('テストも追加して');
    await expect(queueRegion).toHaveCount(0);
  });

  test('queues New Chat instructions while agent is offline, persists across reload, and drains sequentially on reconnect', async ({
    page,
  }) => {
    const agent = makeAgent('offline');
    const sessions: any[] = [];
    const sessionEvents: Record<string, any[]> = {};
    const createdBodies: any[] = [];
    const promptBodies: any[] = [];
    let eventsWs: WebSocketRoute | null = null;

    await setupBaseRoutes(page, {
      agents: [agent],
      sessions,
      sessionEvents,
      onEventsSocket: (ws) => {
        eventsWs = ws;
      },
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
      const created = {
        id: 'sess-new-1',
        agent_id: agent.id,
        provider: body.provider || 'agy',
        model: body.model || '',
        permission_mode: body.permission_mode || '',
        title: body.prompt,
        status: 'running',
        prompt: body.prompt,
        work_dir: body.work_dir || '/home/dev/workspace',
        created_at: new Date().toISOString(),
        updated_at: new Date().toISOString(),
      };
      sessions.unshift(created);
      sessionEvents[created.id] = [
        { id: 1, session_id: created.id, kind: 'user_prompt', payload: { text: body.prompt }, created_at: created.created_at },
      ];
      return route.fulfill({
        status: 201,
        contentType: 'application/json',
        body: JSON.stringify(created),
      });
    });

    await page.route('**/api/v1/sessions/*/prompt', async (route) => {
      const body = route.request().postDataJSON();
      promptBodies.push(body);
      if (sessions[0]) sessions[0].status = 'running';
      return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ ok: true }) });
    });

    await page.goto('/#chat');
    await expect(page.getByText('現在オンラインのエージェントがありません')).toBeVisible();

    // Queue 2 instructions while offline
    await page.locator('textarea').fill('1つ目のオフライン指示');
    await page.getByRole('button', { name: 'キューに追加' }).click();
    await page.locator('textarea').fill('2つ目のオフライン指示');
    await page.getByRole('button', { name: 'キューに追加' }).click();

    const queueRegion = page.getByRole('region', { name: '送信キュー' });
    await expect(queueRegion).toBeVisible();
    await expect(queueRegion.getByText('1つ目のオフライン指示')).toBeVisible();
    await expect(queueRegion.getByText('2つ目のオフライン指示')).toBeVisible();
    expect(createdBodies.length).toBe(0);

    // Reload browser -> queue must persist!
    await page.reload();
    await expect(queueRegion.getByText('1つ目のオフライン指示')).toBeVisible();
    await expect(queueRegion.getByText('2つ目のオフライン指示')).toBeVisible();
    await expect.poll(() => eventsWs !== null).toBe(true);

    // Agent comes online!
    agent.status = 'online';
    eventsWs!.send(
      JSON.stringify({ type: 'agent.status', payload: { agent_id: agent.id, status: 'online' } })
    );

    // 1st item creates the session automatically
    await expect.poll(() => createdBodies.length).toBe(1);
    expect(createdBodies[0].prompt).toBe('1つ目のオフライン指示');

    // 2nd item is re-targeted to the newly created session and waits for completion
    await expect(queueRegion.getByText('2つ目のオフライン指示')).toBeVisible();
    expect(promptBodies.length).toBe(0);

    // When 1st turn finishes, 2nd item sends as follow-up on the SAME session!
    sessions[0].status = 'completed';
    eventsWs!.send(
      JSON.stringify({ type: 'session.status', payload: { session_id: 'sess-new-1', status: 'completed' } })
    );
    await expect.poll(() => promptBodies.length).toBe(1);
    expect(promptBodies[0].prompt).toBe('2つ目のオフライン指示');
    await expect(queueRegion).toHaveCount(0);
  });

  test('auto-queues instruction on 502 send failure and supports edit, pause, delete, and manual send', async ({
    page,
  }) => {
    const agent = makeAgent('online');
    const session = {
      id: 'sess-err-1',
      agent_id: agent.id,
      provider: 'claude',
      model: '',
      permission_mode: 'default',
      title: 'Error recovery chat',
      status: 'completed',
      prompt: 'Start',
      work_dir: '/home/dev/workspace',
      created_at: '2026-12-16T09:00:00Z',
      updated_at: '2026-12-16T09:00:00Z',
    };
    let shouldFail = true;
    const succeededPrompts: string[] = [];

    await setupBaseRoutes(page, {
      agents: [agent],
      sessions: [session],
      sessionEvents: {
        [session.id]: [
          { id: 1, session_id: session.id, kind: 'user_prompt', payload: { text: 'Start' }, created_at: '2026-12-16T09:00:00Z' },
        ],
      },
    });

    await page.route('**/api/v1/sessions', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [session] }) })
    );
    await page.route(`**/api/v1/sessions/${session.id}/prompt`, async (route) => {
      const body = route.request().postDataJSON();
      if (shouldFail) {
        return route.fulfill({
          status: 502,
          contentType: 'application/json',
          body: JSON.stringify({ error: 'target agent is offline' }),
        });
      }
      succeededPrompts.push(body.prompt);
      return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ ok: true }) });
    });

    await page.goto(`/#chat/s/${session.id}`);
    await page.locator('textarea').fill('最初は失敗する指示');
    await page.getByRole('button', { name: 'Send', exact: true }).click();

    // Auto-queued after 502 failure, composer cleared
    const queueRegion = page.getByRole('region', { name: '送信キュー' });
    await expect(queueRegion).toBeVisible();
    await expect(queueRegion.getByText('最初は失敗する指示')).toBeVisible();
    await expect(page.locator('textarea')).toHaveValue('');

    // Edit queued item inline
    await queueRegion.getByRole('button', { name: '編集' }).click();
    const editBox = queueRegion.getByRole('textbox', { name: 'キュー指示を編集' });
    await editBox.fill('編集後の指示');
    await queueRegion.getByRole('button', { name: '保存' }).click();
    await expect(queueRegion.getByText('編集後の指示')).toBeVisible();

    // Pause auto-send, queue another item, then delete the second item
    await queueRegion.getByRole('button', { name: /一時停止/ }).click();
    await page.locator('textarea').fill('削除予定の指示');
    await page.getByRole('button', { name: 'キューに追加' }).click();
    await expect(queueRegion.getByText('削除予定の指示')).toBeVisible();

    const secondItemDelete = queueRegion
      .getByRole('listitem')
      .filter({ hasText: '削除予定の指示' })
      .getByRole('button', { name: '削除', exact: true });
    await secondItemDelete.click();
    await expect(queueRegion.getByText('削除予定の指示')).toHaveCount(0);

    // Manually send the remaining edited item once backend recovers
    shouldFail = false;
    await queueRegion.getByRole('button', { name: '今すぐ送信' }).first().click();

    await expect.poll(() => succeededPrompts.length).toBe(1);
    expect(succeededPrompts[0]).toBe('編集後の指示');
    await expect(queueRegion).toHaveCount(0);
  });

  test('queues follow-up instructions while session is running and sends when completed', async ({ page }) => {
    const agent = makeAgent('online');
    const session = {
      id: 'sess-busy-1',
      agent_id: agent.id,
      provider: 'codex',
      model: '',
      permission_mode: 'default',
      title: 'Busy session',
      status: 'running',
      prompt: 'Long running task',
      work_dir: '/home/dev/workspace',
      created_at: '2026-12-16T09:00:00Z',
      updated_at: '2026-12-16T09:00:00Z',
    };
    const sentPrompts: string[] = [];
    let eventsWs: WebSocketRoute | null = null;

    await setupBaseRoutes(page, {
      agents: [agent],
      sessions: [session],
      sessionEvents: {
        [session.id]: [
          { id: 1, session_id: session.id, kind: 'user_prompt', payload: { text: 'Long running task' }, created_at: '2026-12-16T09:00:00Z' },
        ],
      },
      onEventsSocket: (ws) => {
        eventsWs = ws;
      },
    });

    await page.route('**/api/v1/sessions', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [session] }) })
    );
    await page.route(`**/api/v1/sessions/${session.id}/prompt`, async (route) => {
      const body = route.request().postDataJSON();
      sentPrompts.push(body.prompt);
      session.status = 'running';
      return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ ok: true }) });
    });

    await page.goto(`/#chat/s/${session.id}`);
    await expect(page.getByText('codex が処理中')).toBeVisible();
    await expect.poll(() => eventsWs !== null).toBe(true);

    // Submit while running -> queued instead of cancelling the active turn
    await page.locator('textarea').fill('終わったらlintも回して');
    await page.getByRole('button', { name: 'キューに追加' }).click();

    const queueRegion = page.getByRole('region', { name: '送信キュー' });
    await expect(queueRegion.getByText('終わったらlintも回して')).toBeVisible();
    expect(sentPrompts.length).toBe(0);

    // Complete current turn -> queued follow-up automatically dispatches
    session.status = 'completed';
    eventsWs!.send(
      JSON.stringify({ type: 'session.status', payload: { session_id: session.id, status: 'completed' } })
    );

    await expect.poll(() => sentPrompts.length).toBe(1);
    expect(sentPrompts[0]).toBe('終わったらlintも回して');
    await expect(queueRegion).toHaveCount(0);
  });
});
