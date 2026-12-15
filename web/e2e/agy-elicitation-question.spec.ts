import { test, expect, WebSocketRoute } from '@playwright/test';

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

test.describe('Antigravity ACP ask_question (elicitation/create) interactive card', () => {
  test('renders multi-question single/multi-select form, submits structured answers, and displays resumed reply', async ({
    page,
  }) => {
    let activeSocket: WebSocketRoute | null = null;
    let submittedPayload: any = null;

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
    await page.routeWebSocket('**/api/v1/ws**', (socket) => {
      activeSocket = socket;
    });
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
    await page.route('**/api/v1/agents/*/models**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ provider: 'agy', models: [], source: 'live' }),
      })
    );
    await page.route('**/api/v1/workspaces', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
    );
    await page.route('**/api/v1/tasks', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: [] }) })
    );

    const session = {
      id: 'sess-agy-q1',
      agent_id: 'agent-1',
      provider: 'agy',
      model: 'gemini-4-neon',
      reasoning_effort: 'high',
      permission_mode: 'default',
      title: '変更単位毎にコミット',
      status: 'running',
      prompt: '変更単位毎にコミットしてもらえますか？',
      work_dir: '/home/dev/workspace',
      created_at: '2026-12-15T04:21:00Z',
      updated_at: '2026-12-15T04:21:00Z',
    };

    await page.route('**/api/v1/sessions', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ sessions: [session] }),
      })
    );
    await page.route('**/api/v1/local-history**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ sessions: [], errors: [] }),
      })
    );
    await page.route('**/api/v1/sessions/sess-agy-q1/events**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          events: [
            {
              id: 1,
              session_id: 'sess-agy-q1',
              kind: 'user_prompt',
              payload: { text: '変更単位毎にコミットしてもらえますか？' },
              created_at: '2026-12-15T04:21:00Z',
            },
          ],
        }),
      })
    );
    await page.route('**/api/v1/sessions/sess-agy-q1/permission', async (route) => {
      submittedPayload = route.request().postDataJSON();
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ ok: true }),
      });
    });

    await page.goto('/#chat/s/sess-agy-q1');
    await expect(page.getByText('変更単位毎にコミットしてもらえますか？')).toBeVisible();
    await expect.poll(() => Boolean(activeSocket)).toBe(true);

    activeSocket!.send(
      JSON.stringify({
        type: 'session.event',
        payload: {
          id: 2,
          session_id: 'sess-agy-q1',
          kind: 'permission_request',
          payload: {
            request_id: 'elicit-req-1',
            request_kind: 'question',
            tool: 'ask_question',
            title: 'エージェントからの確認質問',
            prompt: 'The agent has 2 questions.',
            questions: [
              {
                key: 'q1',
                question: 'どちらをコミット対象にしますか？',
                multi_select: false,
                options: [
                  { value: '1', label: 'vibe-planet のみコミットする' },
                  { value: '2', label: '両方をコミットする' },
                ],
                allow_other: true,
                other_key: 'q1_other',
              },
              {
                key: 'q2',
                question: '対象ファイルを選択してください',
                multi_select: true,
                options: [
                  { value: '1', label: 'Go バックエンド' },
                  { value: '2', label: 'フロントエンド' },
                ],
                allow_other: false,
              },
            ],
          },
          created_at: '2026-12-15T04:21:05Z',
        },
      })
    );
    activeSocket!.send(
      JSON.stringify({
        type: 'session.status',
        payload: { session_id: 'sess-agy-q1', status: 'waiting_permission' },
      })
    );

    // Expect structured interactive question UI (not generic approve/deny buttons)
    await expect(page.getByText('どちらをコミット対象にしますか？')).toBeVisible();
    await expect(page.getByText('対象ファイルを選択してください')).toBeVisible();
    await expect(page.getByRole('button', { name: '回答を送信' })).toBeVisible();

    // Select Q1 single option, enter Q1 other text, and check both Q2 options
    await page.getByLabel('vibe-planet のみコミットする').check();
    await page.getByPlaceholder('その他（自由入力・任意）').fill('テスト補足');
    await page.getByLabel('Go バックエンド').check();
    await page.getByLabel('フロントエンド').check();

    await page.getByRole('button', { name: '回答を送信' }).click();

    await expect.poll(() => submittedPayload?.request_id).toBe('elicit-req-1');
    expect(submittedPayload?.approved).toBe(true);
    expect(submittedPayload?.answers).toEqual({
      q1: '1',
      q1_other: 'テスト補足',
      q2: ['1', '2'],
    });

    // Simulate permission_response and resumed assistant reply arriving from Antigravity
    activeSocket!.send(
      JSON.stringify({
        type: 'session.event',
        payload: {
          id: 3,
          session_id: 'sess-agy-q1',
          kind: 'permission_response',
          payload: { request_id: 'elicit-req-1', approved: true, decision: 'allow_once' },
          created_at: '2026-12-15T04:21:10Z',
        },
      })
    );
    activeSocket!.send(
      JSON.stringify({
        type: 'session.event',
        payload: {
          id: 4,
          session_id: 'sess-agy-q1',
          kind: 'assistant_message',
          payload: { text: '承知しました。vibe-planet の変更を単位毎にコミットします。', delta: true },
          created_at: '2026-12-15T04:21:12Z',
        },
      })
    );
    activeSocket!.send(
      JSON.stringify({
        type: 'session.status',
        payload: { session_id: 'sess-agy-q1', status: 'completed' },
      })
    );

    await expect(page.getByText('どちらをコミット対象にしますか？')).toBeHidden();
    await expect(page.getByText('承知しました。vibe-planet の変更を単位毎にコミットします。')).toBeVisible();
  });
});
