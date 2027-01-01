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

const mockProject = {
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
};

const mockKanbanWorkspace = {
  id: 'kw-ops',
  name: 'Ops Workspace',
  description: 'Autonomous workspace',
  cel_filter: '',
  columns: [
    { id: 'todo', label: 'Todo', color: 'slate' },
    { id: 'in_progress', label: 'In Progress', color: 'indigo' },
    { id: 'in_review', label: 'In Review', color: 'amber' },
    { id: 'done', label: 'Done', color: 'emerald' },
  ],
  schedules: [],
  schedules_seeded: true,
  chat_session_id: 'sess-user-ws-chat',
  position: 0,
  created_at: '2026-12-01T00:00:00Z',
  updated_at: '2026-12-01T00:00:00Z',
};

async function setupRoutes(
  page: Page,
  opts: {
    sessions: any[];
    localSessions?: any[];
    tasks?: any[];
    projects?: any[];
    kanbanWorkspaces?: any[];
    sessionEvents?: Record<string, any[]>;
    onEventsSocket?: (ws: WebSocketRoute) => void;
  }
) {
  const localSessions = opts.localSessions || [];
  const tasks = opts.tasks || [];
  const projects = opts.projects || [mockProject];
  const kanbanWorkspaces = opts.kanbanWorkspaces || [mockKanbanWorkspace];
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
      body: JSON.stringify({ provider: 'claude', models: [], source: 'live' }),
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
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks }) })
  );
  await page.route('**/api/v1/kanban/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: kanbanWorkspaces }) })
  );
  await page.route('**/api/v1/kanban/workspaces/*/schedule-runs**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ runs: [] }) })
  );
  await page.route('**/api/v1/notifications**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ notifications: [], unread_count: 0 }) })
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

test.describe('Automated vs User Conversation Distinction, Filtering, and Kanban Routing', () => {
  test('hides automated conversations by default in chat, visually distinguishes them, and supports origin filtering', async ({
    page,
  }) => {
    const sessions = [
      {
        id: 'sess-user-direct',
        agent_id: mockAgent.id,
        project_id: mockProject.id,
        provider: 'claude',
        title: 'ユーザー実行チャット',
        status: 'completed',
        prompt: 'Explain auth middleware',
        work_dir: mockProject.repo_path,
        created_at: '2026-12-21T09:00:00Z',
        updated_at: '2026-12-21T09:10:00Z',
      },
      {
        id: 'sess-user-ws-chat',
        agent_id: mockAgent.id,
        project_id: mockProject.id,
        kanban_workspace_id: mockKanbanWorkspace.id,
        session_role: 'workspace_chat',
        provider: 'agy',
        title: 'ワークスペース対話',
        status: 'completed',
        prompt: 'Discuss backlog',
        work_dir: mockProject.repo_path,
        created_at: '2026-12-21T08:00:00Z',
        updated_at: '2026-12-21T08:10:00Z',
      },
      {
        id: 'sess-auto-sched',
        agent_id: mockAgent.id,
        project_id: mockProject.id,
        kanban_workspace_id: mockKanbanWorkspace.id,
        session_role: 'workspace_schedule',
        external_session_id: 'ext-sched-1',
        provider: 'claude',
        title: '定期脆弱性チェック',
        status: 'completed',
        prompt: 'Check CVEs',
        work_dir: mockProject.repo_path,
        created_at: '2026-12-21T09:20:00Z',
        updated_at: '2026-12-21T09:25:00Z',
      },
      {
        id: 'sess-auto-autopilot',
        agent_id: mockAgent.id,
        project_id: mockProject.id,
        kanban_workspace_id: mockKanbanWorkspace.id,
        session_role: 'workspace_auto',
        provider: 'codex',
        title: '自律修正エージェント',
        status: 'completed',
        prompt: 'Fix lint errors',
        work_dir: mockProject.repo_path,
        created_at: '2026-12-21T09:15:00Z',
        updated_at: '2026-12-21T09:18:00Z',
      },
      {
        id: 'sess-auto-hook',
        agent_id: mockAgent.id,
        project_id: mockProject.id,
        session_role: 'kanban_hook',
        provider: 'agy',
        title: '[Auto Review] PR検証',
        status: 'completed',
        prompt: 'Review PR diff',
        work_dir: mockProject.repo_path,
        created_at: '2026-12-21T09:12:00Z',
        updated_at: '2026-12-21T09:14:00Z',
      },
    ];

    const localSessions = [
      {
        id: 'local-sched-mirror',
        external_session_id: 'ext-sched-1',
        provider: 'claude',
        title: '定期脆弱性チェック',
        cwd: mockProject.repo_path,
        branch: 'main',
        message_count: 3,
        created_at: '2026-12-21T09:20:00Z',
        updated_at: '2026-12-21T09:25:00Z',
        agent_id: mockAgent.id,
        agent_name: mockAgent.name,
      },
    ];

    await setupRoutes(page, {
      sessions,
      localSessions,
      sessionEvents: {
        'sess-auto-sched': [
          {
            id: 1,
            session_id: 'sess-auto-sched',
            kind: 'assistant_message',
            payload: { text: '定期脆弱性チェックのレポートです。' },
            created_at: '2026-12-21T09:25:00Z',
          },
        ],
      },
    });

    await page.goto('/#chat');
    const sidebar = page.getByTestId('chat-history-sidebar');
    await expect(sidebar).toBeVisible();

    // Default origin filter is "ユーザー" (hides automated conversations by default)
    const userFilterBtn = sidebar.getByTestId('chat-origin-filter-user');
    const autoFilterBtn = sidebar.getByTestId('chat-origin-filter-automated');
    const allFilterBtn = sidebar.getByTestId('chat-origin-filter-all');
    await expect(userFilterBtn).toHaveAttribute('aria-pressed', 'true');
    await expect(userFilterBtn).toContainText('2');
    await expect(autoFilterBtn).toContainText('3');
    await expect(allFilterBtn).toContainText('5');

    // Only user conversations are visible by default
    await expect(sidebar.locator('button[data-origin="user"]')).toHaveCount(2);
    await expect(sidebar.locator('button[data-origin="automated"]')).toHaveCount(0);
    await expect(sidebar.locator('button', { hasText: 'ユーザー実行チャット' })).toBeVisible();
    await expect(sidebar.locator('button', { hasText: 'ワークスペース対話' })).toBeVisible();
    await expect(sidebar.locator('button', { hasText: '定期脆弱性チェック' })).toHaveCount(0);
    await expect(sidebar.locator('button', { hasText: '自律修正エージェント' })).toHaveCount(0);
    await expect(sidebar.locator('button', { hasText: '[Auto Review] PR検証' })).toHaveCount(0);

    // User conversation items have clear visual origin badge
    await expect(
      sidebar.locator('button[data-origin="user"]', { hasText: 'ユーザー実行チャット' }).getByTestId('conversation-origin-badge')
    ).toContainText('ユーザー');

    // Switch filter to "自動実行" -> only automated conversations appear with distinct kind badges
    await autoFilterBtn.click();
    await expect(autoFilterBtn).toHaveAttribute('aria-pressed', 'true');
    await expect(sidebar.locator('button[data-origin="automated"]')).toHaveCount(3);
    await expect(sidebar.locator('button[data-origin="user"]')).toHaveCount(0);

    const schedItem = sidebar.locator('button[data-origin="automated"]', { hasText: '定期脆弱性チェック' });
    const autopilotItem = sidebar.locator('button[data-origin="automated"]', { hasText: '自律修正エージェント' });
    const hookItem = sidebar.locator('button[data-origin="automated"]', { hasText: '[Auto Review] PR検証' });

    await expect(schedItem.getByTestId('conversation-origin-badge')).toContainText('自動・定期');
    await expect(autopilotItem.getByTestId('conversation-origin-badge')).toContainText('自動・自律');
    await expect(hookItem.getByTestId('conversation-origin-badge')).toContainText('自動・Hook');

    // Switch filter to "すべて" -> both user and automated appear with distinct visual markers
    await allFilterBtn.click();
    await expect(allFilterBtn).toHaveAttribute('aria-pressed', 'true');
    await expect(sidebar.locator('button[data-origin="user"]')).toHaveCount(2);
    await expect(sidebar.locator('button[data-origin="automated"]')).toHaveCount(3);

    // Project view also respects origin filter
    await sidebar.getByRole('tab', { name: 'プロジェクト別' }).click();
    await userFilterBtn.click();
    await expect(sidebar.locator('button[data-origin="user"]')).toHaveCount(2);
    await expect(sidebar.locator('button[data-origin="automated"]')).toHaveCount(0);

    // Open an automated session directly -> header shows automated origin badge and Kanban banner
    await page.goto('/#chat/s/sess-auto-sched');
    await expect(page.getByText('定期脆弱性チェックのレポートです。')).toBeVisible();
    await expect(page.getByTestId('active-conversation-origin-badge')).toContainText('自動');
    await expect(page.getByTestId('automated-session-banner')).toBeVisible();
    await page.getByTestId('automated-session-open-kanban-btn').click();
    await expect(page).toHaveURL(/#kanban/);
  });

  test('routes automated session completion to Kanban instead of Chat unread, while keeping user unread intact', async ({
    page,
  }) => {
    const sessions = [
      {
        id: 'sess-current',
        agent_id: mockAgent.id,
        project_id: mockProject.id,
        provider: 'claude',
        title: '閲覧中ユーザー会話',
        status: 'completed',
        prompt: 'Current chat',
        work_dir: mockProject.repo_path,
        created_at: '2026-12-21T08:00:00Z',
        updated_at: '2026-12-21T08:05:00Z',
      },
      {
        id: 'sess-user-bg',
        agent_id: mockAgent.id,
        project_id: mockProject.id,
        provider: 'agy',
        title: 'ユーザー実行バックグラウンド',
        status: 'running',
        prompt: 'Run user task',
        work_dir: mockProject.repo_path,
        created_at: '2026-12-21T09:00:00Z',
        updated_at: '2026-12-21T09:01:00Z',
      },
      {
        id: 'sess-auto-bg',
        agent_id: mockAgent.id,
        project_id: mockProject.id,
        kanban_workspace_id: mockKanbanWorkspace.id,
        session_role: 'workspace_schedule',
        provider: 'codex',
        title: '定期セキュリティスキャン',
        status: 'running',
        prompt: 'Scan vulnerabilities',
        work_dir: mockProject.repo_path,
        created_at: '2026-12-21T09:00:00Z',
        updated_at: '2026-12-21T09:01:00Z',
      },
    ];
    let eventsWs: WebSocketRoute | null = null;

    await setupRoutes(page, {
      sessions,
      sessionEvents: {
        'sess-current': [
          {
            id: 1,
            session_id: 'sess-current',
            kind: 'assistant_message',
            payload: { text: 'Viewing user chat' },
            created_at: '2026-12-21T08:05:00Z',
          },
        ],
        'sess-auto-bg': [
          {
            id: 1,
            session_id: 'sess-auto-bg',
            kind: 'assistant_message',
            payload: { text: 'スキャン完了: 問題なし' },
            created_at: '2026-12-21T09:03:00Z',
          },
        ],
      },
      onEventsSocket: (ws) => {
        eventsWs = ws;
      },
    });

    await page.goto('/#chat/s/sess-current');
    await expect(page.getByText('Viewing user chat')).toBeVisible();
    await expect.poll(() => eventsWs !== null).toBe(true);

    // Chat nav counts only user running sessions (1), not automated running sessions
    await expect(page.getByRole('button', { name: 'Chat (1)' })).toBeVisible();
    // Kanban nav displays automated activity indicator
    await expect(page.getByTestId('nav-kanban-auto-dot')).toBeVisible();

    // Complete the AUTOMATED session -> must NOT mark Chat unread!
    sessions[2].status = 'completed';
    sessions[2].updated_at = '2026-12-21T09:03:00Z';
    eventsWs!.send(
      JSON.stringify({
        type: 'session.status',
        payload: { session_id: 'sess-auto-bg', status: 'completed' },
      })
    );

    await page.waitForTimeout(400);
    await expect(page.getByTestId('history-unread-dot')).toHaveCount(0);
    await expect(page.getByTestId('nav-chat-unread-dot')).toHaveCount(0);

    const sidebar = page.getByTestId('chat-history-sidebar');
    await expect(sidebar.getByRole('button', { name: /未読 \(0\)/ })).toBeVisible();
    await sidebar.getByTestId('chat-origin-filter-automated').click();
    await expect(sidebar.locator('button[data-unread="true"]')).toHaveCount(0);

    // Kanban nav STILL shows the automated indicator dot for the newly completed automated run
    await expect(page.getByTestId('nav-kanban-auto-dot')).toBeVisible();

    // Navigate to Kanban and open Automated Runs drawer
    await page.getByTestId('nav-kanban').click();
    const autoBtn = page.getByTestId('kanban-auto-sessions-btn');
    await expect(autoBtn).toBeVisible();
    await expect(page.getByTestId('kanban-auto-unread-dot')).toBeVisible();

    await autoBtn.click();
    const drawer = page.getByTestId('kanban-auto-sessions-drawer');
    await expect(drawer).toBeVisible();
    await expect(drawer).toContainText('定期セキュリティスキャン');
    await expect(drawer).toContainText('自動・定期');

    // Viewing the drawer clears Kanban automated unread badge
    await expect(page.getByTestId('kanban-auto-unread-dot')).toHaveCount(0);
    await expect(page.getByTestId('nav-kanban-auto-dot')).toHaveCount(0);

    // Can open the automated run log directly from Kanban drawer
    await drawer.getByRole('button', { name: /ログを開く/ }).click();
    await expect(page.getByText('スキャン完了: 問題なし')).toBeVisible();

    // Completing a USER background session DOES mark Chat unread
    sessions[1].status = 'completed';
    sessions[1].updated_at = '2026-12-21T09:04:00Z';
    eventsWs!.send(
      JSON.stringify({
        type: 'session.status',
        payload: { session_id: 'sess-user-bg', status: 'completed' },
      })
    );

    await expect(page.getByTestId('history-unread-dot')).toBeVisible();
    await expect(page.getByTestId('nav-chat-unread-dot')).toBeVisible();
  });

  test('prunes stale automated session entries from localStorage unread map', async ({ page }) => {
    const sessions = [
      {
        id: 'sess-user-unread',
        agent_id: mockAgent.id,
        project_id: mockProject.id,
        provider: 'claude',
        title: '未読のユーザー会話',
        status: 'completed',
        prompt: 'User task',
        work_dir: mockProject.repo_path,
        created_at: '2026-12-21T09:00:00Z',
        updated_at: '2026-12-21T09:05:00Z',
      },
      {
        id: 'sess-auto-stale',
        agent_id: mockAgent.id,
        project_id: mockProject.id,
        session_role: 'workspace_auto',
        provider: 'codex',
        title: '古い自動実行ログ',
        status: 'completed',
        prompt: 'Auto task',
        work_dir: mockProject.repo_path,
        created_at: '2026-12-21T09:00:00Z',
        updated_at: '2026-12-21T09:06:00Z',
      },
    ];

    await page.addInitScript(() => {
      window.localStorage.setItem(
        'vp_chat_unread_sessions:user-1',
        JSON.stringify({
          'sess-user-unread': {
            sessionId: 'sess-user-unread',
            status: 'completed',
            completedAt: '2026-12-21T09:05:00Z',
            agentId: 'agent-1',
          },
          'sess-auto-stale': {
            sessionId: 'sess-auto-stale',
            status: 'completed',
            completedAt: '2026-12-21T09:06:00Z',
            agentId: 'agent-1',
          },
        })
      );
    });

    await setupRoutes(page, { sessions });
    await page.goto('/#chat');

    const sidebar = page.getByTestId('chat-history-sidebar');
    await expect(sidebar.getByRole('button', { name: /未読 \(1\)/ })).toBeVisible();
    await expect(sidebar.locator('button[data-unread="true"]')).toHaveCount(1);

    await sidebar.getByTestId('chat-origin-filter-all').click();
    await expect(sidebar.locator('button[data-unread="true"]')).toHaveCount(1);
    await expect(
      sidebar.locator('button[data-origin="automated"]', { hasText: '古い自動実行ログ' })
    ).not.toHaveAttribute('data-unread', 'true');
  });
});
