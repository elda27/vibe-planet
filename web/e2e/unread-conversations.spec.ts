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

async function setupRoutes(
  page: Page,
  opts: {
    sessions: any[];
    localSessions?: any[];
    projects?: any[];
    sessionEvents?: Record<string, any[]>;
    localDetails?: Record<string, any>;
    onEventsSocket?: (ws: WebSocketRoute) => void;
  }
) {
  const localSessions = opts.localSessions || [];
  const projects = opts.projects || [];
  const sessionEvents = opts.sessionEvents || {};
  const localDetails = opts.localDetails || {};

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
  await page.route('**/api/v1/projects', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects }) })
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
  await page.route('**/api/v1/sessions', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: opts.sessions }) })
  );
  await page.route('**/api/v1/local-history?**', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ sessions: localSessions, agents_queried: 1, errors: [] }),
    })
  );
  await page.route('**/api/v1/agents/*/local-history/session**', (route) => {
    const url = new URL(route.request().url());
    const agentMatch = url.pathname.match(/\/agents\/([^/]+)\/local-history\/session/);
    const agentId = agentMatch ? decodeURIComponent(agentMatch[1]) : '';
    const sessionId = url.searchParams.get('session_id') || '';
    const key = `${agentId}:${sessionId}`;
    const detail = localDetails[key] || {
      session: localSessions.find((s) => `${s.agent_id}:${s.id}` === key),
      events: [
        { id: 1, kind: 'user_prompt', payload: { text: 'Local prompt' }, created_at: '2026-12-16T09:00:00Z' },
        { id: 2, kind: 'assistant_message', payload: { text: 'Local reply' }, created_at: '2026-12-16T09:00:02Z' },
      ],
      version: 'v1',
    };
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify(detail),
    });
  });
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
}

test.describe('Unread Completed Conversation Marks', () => {
  test('marks unread when a background conversation completes while viewing another, filters unread, and clears when opened', async ({
    page,
  }) => {
    const sessions = [
      {
        id: 'sess-bg',
        agent_id: mockAgent.id,
        provider: 'agy',
        title: 'バックグラウンド処理タスク',
        status: 'running',
        prompt: 'Run analysis',
        work_dir: '/home/dev/workspace',
        created_at: '2026-12-16T09:00:00Z',
        updated_at: '2026-12-16T09:01:00Z',
      },
      {
        id: 'sess-current',
        agent_id: mockAgent.id,
        provider: 'claude',
        title: '現在閲覧中の会話',
        status: 'completed',
        prompt: 'Current chat',
        work_dir: '/home/dev/workspace',
        created_at: '2026-12-16T08:00:00Z',
        updated_at: '2026-12-16T08:05:00Z',
      },
    ];
    let eventsWs: WebSocketRoute | null = null;

    await setupRoutes(page, {
      sessions,
      sessionEvents: {
        'sess-current': [
          { id: 1, session_id: 'sess-current', kind: 'assistant_message', payload: { text: 'Viewing current chat' }, created_at: '2026-12-16T08:05:00Z' },
        ],
        'sess-bg': [
          { id: 1, session_id: 'sess-bg', kind: 'assistant_message', payload: { text: 'Background analysis done!' }, created_at: '2026-12-16T09:02:00Z' },
        ],
      },
      onEventsSocket: (ws) => {
        eventsWs = ws;
      },
    });

    await page.goto('/#chat/s/sess-current');
    await expect(page.getByText('Viewing current chat')).toBeVisible();
    await expect.poll(() => eventsWs !== null).toBe(true);

    // No unread indicator before completion
    await expect(page.getByTestId('history-unread-dot')).toHaveCount(0);
    await expect(page.getByTestId('nav-chat-unread-dot')).toHaveCount(0);

    // Complete background session via WebSocket
    sessions[0].status = 'completed';
    sessions[0].updated_at = '2026-12-16T09:02:00Z';
    eventsWs!.send(
      JSON.stringify({
        type: 'session.status',
        payload: { session_id: 'sess-bg', status: 'completed' },
      })
    );

    // Top AppBar shows unread marks on History button and Chat nav
    await expect(page.getByTestId('history-unread-dot')).toBeVisible();
    await expect(page.getByTestId('nav-chat-unread-dot')).toBeVisible();

    // Open conversation history sidebar
    await page.getByTitle('会話履歴を開く').click();
    const sidebar = page.locator('aside');
    const bgItem = sidebar.locator('button[data-unread="true"]', { hasText: 'バックグラウンド処理タスク' });
    await expect(bgItem).toBeVisible();
    await expect(bgItem.getByTestId('conversation-unread-dot')).toBeVisible();

    // Currently selected item is not marked unread
    const currentItem = sidebar.locator('button', { hasText: '現在閲覧中の会話' });
    await expect(currentItem).not.toHaveAttribute('data-unread', 'true');

    // Filter by 未読
    await sidebar.getByRole('button', { name: /未読 \(1\)/ }).click();
    await expect(bgItem).toBeVisible();
    await expect(currentItem).toHaveCount(0);

    // Clicking the unread conversation opens it and clears the unread mark
    await bgItem.click();
    await expect(page.getByText('Background analysis done!')).toBeVisible();
    await expect(page.getByTestId('history-unread-dot')).toHaveCount(0);
    await expect(page.getByTestId('nav-chat-unread-dot')).toHaveCount(0);

    // Re-open sidebar to confirm unread count is now 0
    await page.getByTitle('会話履歴を開く').click();
    await expect(sidebar.getByRole('button', { name: /未読 \(0\)/ })).toBeVisible();
    await expect(sidebar.locator('button[data-unread="true"]')).toHaveCount(0);
  });

  test('does NOT mark unread when the currently viewed conversation completes', async ({ page }) => {
    const sessions = [
      {
        id: 'sess-active',
        agent_id: mockAgent.id,
        provider: 'agy',
        title: 'いま見ている実行中チャット',
        status: 'running',
        prompt: 'Do work',
        work_dir: '/home/dev/workspace',
        created_at: '2026-12-16T09:00:00Z',
        updated_at: '2026-12-16T09:01:00Z',
      },
    ];
    let eventsWs: WebSocketRoute | null = null;

    await setupRoutes(page, {
      sessions,
      sessionEvents: {
        'sess-active': [
          { id: 1, session_id: 'sess-active', kind: 'user_prompt', payload: { text: 'Do work' }, created_at: '2026-12-16T09:00:00Z' },
        ],
      },
      onEventsSocket: (ws) => {
        eventsWs = ws;
      },
    });

    await page.goto('/#chat/s/sess-active');
    await expect(page.getByText('Do work')).toBeVisible();
    await expect.poll(() => eventsWs !== null).toBe(true);

    // Complete the session while user is actively viewing it
    sessions[0].status = 'completed';
    sessions[0].updated_at = '2026-12-16T09:02:00Z';
    eventsWs!.send(
      JSON.stringify({
        type: 'session.status',
        payload: { session_id: 'sess-active', status: 'completed' },
      })
    );

    // Wait past the 250ms scheduleSessionsSync debounce to ensure polling doesn't falsely re-mark it
    await page.waitForTimeout(500);
    await expect(page.getByTestId('history-unread-dot')).toHaveCount(0);
    await expect(page.getByTestId('nav-chat-unread-dot')).toHaveCount(0);

    await page.getByTitle('会話履歴を開く').click();
    await expect(page.locator('aside').getByRole('button', { name: /未読 \(0\)/ })).toBeVisible();
    await expect(page.locator('aside').locator('button[data-unread="true"]')).toHaveCount(0);
  });

  test('marks unread while on Kanban view, persists across reload, and clears when opened', async ({ page }) => {
    const sessions = [
      {
        id: 'sess-kanban',
        agent_id: mockAgent.id,
        provider: 'codex',
        title: 'カンバンから実行した会話',
        status: 'running',
        prompt: 'Implement feature',
        work_dir: '/home/dev/workspace',
        created_at: '2026-12-16T09:00:00Z',
        updated_at: '2026-12-16T09:01:00Z',
      },
    ];
    let eventsWs: WebSocketRoute | null = null;

    await setupRoutes(page, {
      sessions,
      sessionEvents: {
        'sess-kanban': [
          { id: 1, session_id: 'sess-kanban', kind: 'assistant_message', payload: { text: 'Feature implemented' }, created_at: '2026-12-16T09:02:00Z' },
        ],
      },
      onEventsSocket: (ws) => {
        eventsWs = ws;
      },
    });

    await page.goto('/#kanban');
    await expect(page.getByRole('button', { name: 'Chat (1)' })).toBeVisible();
    await expect.poll(() => eventsWs !== null).toBe(true);

    // Session completes while user is on Kanban
    sessions[0].status = 'completed';
    sessions[0].updated_at = '2026-12-16T09:02:00Z';
    eventsWs!.send(
      JSON.stringify({
        type: 'session.status',
        payload: { session_id: 'sess-kanban', status: 'completed' },
      })
    );

    await expect(page.getByTestId('history-unread-dot')).toBeVisible();
    await expect(page.getByTestId('nav-chat-unread-dot')).toBeVisible();

    // Reload on Kanban -> unread mark must persist from localStorage
    await page.reload();
    await expect(page.getByTestId('history-unread-dot')).toBeVisible();
    await expect(page.getByTestId('nav-chat-unread-dot')).toBeVisible();

    // Open history drawer from Kanban -> jumps to chat & shows unread item
    await page.getByTitle('会話履歴を開く').click();
    const item = page.locator('aside button[data-unread="true"]', { hasText: 'カンバンから実行した会話' });
    await expect(item).toBeVisible();

    // Open conversation -> clears unread mark
    await item.click();
    await expect(page.getByText('Feature implemented')).toBeVisible();
    await expect(page.getByTestId('history-unread-dot')).toHaveCount(0);
    await expect(page.getByTestId('nav-chat-unread-dot')).toHaveCount(0);
  });

  test('marks unified local CLI conversation in both chronological and project views and clears on re-run or open', async ({
    page,
  }) => {
    const projects = [
      {
        id: 'proj-1',
        agent_id: mockAgent.id,
        name: 'vibe-planet',
        description: '',
        repo_path: '/home/dev/workspace/vibe-planet',
        repo_url: '',
        default_branch: 'main',
        setup_script: '',
        default_provider: 'claude',
        created_at: '2026-12-01T00:00:00Z',
        updated_at: '2026-12-01T00:00:00Z',
      },
    ];
    const localSessions = [
      {
        id: 'local-thread-1',
        external_session_id: 'ext-thread-1',
        provider: 'claude',
        title: 'ローカルCLI継続スレッド',
        cwd: '/home/dev/workspace/vibe-planet',
        branch: 'main',
        message_count: 4,
        created_at: '2026-12-16T09:00:00Z',
        updated_at: '2026-12-16T09:01:00Z',
        agent_id: mockAgent.id,
        agent_name: mockAgent.name,
      },
    ];
    const sessions = [
      {
        id: 'sess-linked-local',
        agent_id: mockAgent.id,
        external_session_id: 'ext-thread-1',
        provider: 'claude',
        title: 'ローカルCLI継続スレッド',
        status: 'running',
        prompt: 'Continue work',
        work_dir: '/home/dev/workspace/vibe-planet',
        created_at: '2026-12-16T09:00:00Z',
        updated_at: '2026-12-16T09:01:00Z',
      },
      {
        id: 'sess-other',
        agent_id: mockAgent.id,
        provider: 'agy',
        title: '別の会話',
        status: 'completed',
        prompt: 'Other chat',
        work_dir: '/home/dev/workspace/other',
        created_at: '2026-12-16T08:00:00Z',
        updated_at: '2026-12-16T08:00:00Z',
      },
    ];
    let eventsWs: WebSocketRoute | null = null;

    await setupRoutes(page, {
      projects,
      localSessions,
      sessions,
      sessionEvents: {
        'sess-other': [
          { id: 1, session_id: 'sess-other', kind: 'assistant_message', payload: { text: 'Other conversation body' }, created_at: '2026-12-16T08:00:00Z' },
        ],
      },
      onEventsSocket: (ws) => {
        eventsWs = ws;
      },
    });

    await page.goto('/#chat/s/sess-other');
    await expect(page.getByText('Other conversation body')).toBeVisible();
    await expect.poll(() => eventsWs !== null).toBe(true);

    // Linked managed session finishes
    sessions[0].status = 'completed';
    sessions[0].updated_at = '2026-12-16T09:03:00Z';
    eventsWs!.send(
      JSON.stringify({
        type: 'session.status',
        payload: { session_id: 'sess-linked-local', status: 'completed' },
      })
    );

    await expect(page.getByTestId('history-unread-dot')).toBeVisible();
    await page.getByTitle('会話履歴を開く').click();
    const sidebar = page.locator('aside');

    // Chronological view shows unread dot on unified local item
    const unifiedBtn = sidebar.locator('button[data-unread="true"]', { hasText: 'ローカルCLI継続スレッド' });
    await expect(unifiedBtn).toBeVisible();

    // Project view shows unread dot on both project header and item
    await sidebar.getByRole('tab', { name: 'プロジェクト別' }).click();
    await expect(sidebar.getByTestId('project-unread-dot')).toBeVisible();
    await expect(sidebar.locator('button[data-unread="true"]', { hasText: 'ローカルCLI継続スレッド' })).toBeVisible();

    // If a new turn starts on the same session, stale unread dot clears while running
    sessions[0].status = 'running';
    eventsWs!.send(
      JSON.stringify({
        type: 'session.status',
        payload: { session_id: 'sess-linked-local', status: 'running' },
      })
    );
    await expect(sidebar.locator('button[data-unread="true"]')).toHaveCount(0);
    await expect(page.getByTestId('history-unread-dot')).toHaveCount(0);

    // Completing again re-marks unread
    sessions[0].status = 'completed';
    sessions[0].updated_at = '2026-12-16T09:05:00Z';
    eventsWs!.send(
      JSON.stringify({
        type: 'session.status',
        payload: { session_id: 'sess-linked-local', status: 'completed' },
      })
    );
    const unreadLocalBtn = sidebar.locator('button[data-unread="true"]', { hasText: 'ローカルCLI継続スレッド' });
    await expect(unreadLocalBtn).toBeVisible();

    // Opening the local conversation clears the unread mark
    await unreadLocalBtn.click();
    await expect(page.getByText('Local reply')).toBeVisible();
    await expect(page.getByTestId('history-unread-dot')).toHaveCount(0);
    await expect(page.getByTestId('nav-chat-unread-dot')).toHaveCount(0);
  });

  test('supports marking all unread conversations as read at once', async ({ page }) => {
    const sessions = [
      {
        id: 'sess-1',
        agent_id: mockAgent.id,
        provider: 'agy',
        title: '完了した会話A',
        status: 'running',
        prompt: 'A',
        work_dir: '/home/dev/workspace',
        created_at: '2026-12-16T09:00:00Z',
        updated_at: '2026-12-16T09:01:00Z',
      },
      {
        id: 'sess-2',
        agent_id: mockAgent.id,
        provider: 'claude',
        title: 'エラー終了した会話B',
        status: 'running',
        prompt: 'B',
        work_dir: '/home/dev/workspace',
        created_at: '2026-12-16T09:00:00Z',
        updated_at: '2026-12-16T09:01:00Z',
      },
      {
        id: 'sess-3',
        agent_id: mockAgent.id,
        provider: 'codex',
        title: '閲覧中の会話C',
        status: 'completed',
        prompt: 'C',
        work_dir: '/home/dev/workspace',
        created_at: '2026-12-16T08:00:00Z',
        updated_at: '2026-12-16T08:00:00Z',
      },
    ];
    let eventsWs: WebSocketRoute | null = null;

    await setupRoutes(page, {
      sessions,
      sessionEvents: {
        'sess-3': [
          { id: 1, session_id: 'sess-3', kind: 'assistant_message', payload: { text: 'Chat C content' }, created_at: '2026-12-16T08:00:00Z' },
        ],
      },
      onEventsSocket: (ws) => {
        eventsWs = ws;
      },
    });

    await page.goto('/#chat/s/sess-3');
    await expect(page.getByText('Chat C content')).toBeVisible();
    await expect.poll(() => eventsWs !== null).toBe(true);

    // Complete A (completed) and B (failed)
    sessions[0].status = 'completed';
    sessions[0].updated_at = '2026-12-16T09:02:00Z';
    sessions[1].status = 'failed';
    sessions[1].updated_at = '2026-12-16T09:02:01Z';
    eventsWs!.send(JSON.stringify({ type: 'session.status', payload: { session_id: 'sess-1', status: 'completed' } }));
    eventsWs!.send(JSON.stringify({ type: 'session.status', payload: { session_id: 'sess-2', status: 'failed' } }));

    await page.getByTitle('会話履歴を開く').click();
    const sidebar = page.locator('aside');
    await expect(sidebar.getByRole('button', { name: /未読 \(2\)/ })).toBeVisible();
    await expect(sidebar.locator('button[data-unread="true"]')).toHaveCount(2);

    // Click すべて既読
    await sidebar.getByRole('button', { name: 'すべて既読' }).click();
    await expect(sidebar.getByRole('button', { name: /未読 \(0\)/ })).toBeVisible();
    await expect(sidebar.locator('button[data-unread="true"]')).toHaveCount(0);
    await expect(page.getByTestId('history-unread-dot')).toHaveCount(0);
  });
});
