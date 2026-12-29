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
];

function makeLongReply(prefix: string, paragraphs = 60): string {
  const lines = [`${prefix} START LINE`];
  for (let i = 1; i <= paragraphs; i++) {
    lines.push(`${prefix} paragraph #${i}: detailed explanation about architecture and implementation.`);
  }
  lines.push(`${prefix} END LINE`);
  return lines.join('\n\n');
}

function makeConversationEvents(prefix: string) {
  return [
    {
      id: 1,
      seq: 1,
      kind: 'user_prompt',
      payload: { text: `${prefix} First user question` },
      created_at: '2026-01-01T00:01:00Z',
    },
    {
      id: 2,
      seq: 2,
      kind: 'assistant_message',
      payload: { text: makeLongReply(`${prefix} Earlier AI reply`, 25) },
      created_at: '2026-01-01T00:02:00Z',
    },
    {
      id: 3,
      seq: 3,
      kind: 'user_prompt',
      payload: { text: `${prefix} Second user question` },
      created_at: '2026-01-01T00:03:00Z',
    },
    {
      id: 4,
      seq: 4,
      kind: 'assistant_message',
      payload: { text: makeLongReply(`${prefix} Latest AI reply`, 60) },
      created_at: '2026-01-01T00:04:00Z',
    },
  ];
}

async function setupRoutes(
  page: Page,
  initialChatSettings: { initial_scroll_position: 'latest_ai_top' | 'bottom'; auto_scroll_on_stream: boolean } = {
    initial_scroll_position: 'latest_ai_top',
    auto_scroll_on_stream: false,
  }
) {
  let chatSettings = { ...initialChatSettings };
  const putPayloads: any[] = [];
  let socket: WebSocketRoute | undefined;

  const sessions = [
    {
      id: 'sess-a',
      agent_id: 'agent-1',
      provider: 'agy',
      model: 'gemini-4-neon',
      title: 'Conversation Alpha',
      status: 'running',
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:10:00Z',
    },
    {
      id: 'sess-b',
      agent_id: 'agent-1',
      provider: 'claude',
      model: 'sonnet',
      title: 'Conversation Beta',
      status: 'completed',
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:11:00Z',
    },
  ];

  const eventsBySession: Record<string, any[]> = {
    'sess-a': makeConversationEvents('ALPHA'),
    'sess-b': makeConversationEvents('BETA'),
  };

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
  await page.routeWebSocket('**/api/v1/ws**', (connection) => {
    socket = connection;
  });
  await page.route('**/api/v1/settings/user', async (route) => {
    const method = route.request().method();
    if (method === 'PUT') {
      const body = route.request().postDataJSON();
      putPayloads.push(body);
      if (body?.chat) {
        chatSettings = {
          initial_scroll_position:
            body.chat.initial_scroll_position === 'bottom' ? 'bottom' : 'latest_ai_top',
          auto_scroll_on_stream: Boolean(body.chat.auto_scroll_on_stream),
        };
      }
    }
    return route.fulfill({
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
        worktree: {
          location_mode: 'agent_default',
          custom_base_dir: '',
          default_branch_prefix: 'vp/',
          default_merge_strategy: 'merge',
          auto_delete_branch_on_remove: false,
        },
        models: { providers: {} },
        chat: chatSettings,
        presets: [],
      }),
    });
  });
  await page.route('**/api/v1/projects', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: [] }) })
  );
  await page.route('**/api/v1/agents', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ agents: mockAgents, releases: [] }),
    })
  );
  await page.route('**/api/v1/agents/*/models**', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        provider: 'agy',
        models: [{ id: 'gemini-4-neon', name: 'Gemini 4 Neon', is_default: true }],
        source: 'live',
      }),
    })
  );
  await page.route('**/api/v1/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/tasks', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: [] }) })
  );
  await page.route('**/api/v1/local-history**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [], errors: [] }) })
  );
  await page.route('**/api/v1/sessions', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions }) })
  );
  await page.route('**/api/v1/sessions/*/events**', (route) => {
    const match = route.request().url().match(/\/sessions\/([^/]+)\/events/);
    const sid = match?.[1] || '';
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ events: eventsBySession[sid] || [] }),
    });
  });

  return {
    putPayloads,
    getChatSettings: () => chatSettings,
    emit(sessionId: string, type: string, payload: object) {
      socket?.send(JSON.stringify({ type, payload: { session_id: sessionId, ...payload } }));
    },
  };
}

test.describe('Chat initial scroll position and streaming auto-scroll settings', () => {
  test('defaults to latest AI reply top on open and does not auto-scroll on streaming chunks', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    const { emit } = await setupRoutes(page);

    await page.goto('/#chat/s/sess-a');

    // Wait for the latest AI reply to render
    const startLine = page.getByText('ALPHA Latest AI reply START LINE', { exact: true });
    const endLine = page.getByText('ALPHA Latest AI reply END LINE', { exact: true });
    await expect(startLine).toBeVisible();

    // Start of latest AI reply should be in viewport; end of long reply should be below the fold
    await expect(startLine).toBeInViewport();
    await expect(endLine).not.toBeInViewport();

    const timeline = page.getByTestId('chat-timeline-scroll');
    const scrollTopBeforeStream = await timeline.evaluate((el) => el.scrollTop);
    expect(scrollTopBeforeStream).toBeGreaterThan(0);

    // Emit streaming delta chunks; default auto_scroll_on_stream=false must keep scrollTop stationary
    emit('sess-a', 'session.event', {
      id: 5,
      kind: 'assistant_message',
      payload: { text: '\n\nSTREAMED CHUNK 1\n\nSTREAMED CHUNK 2\n\nSTREAMED FINAL LINE', delta: true },
    });

    const streamedLine = page.getByText('STREAMED FINAL LINE', { exact: true });
    await expect(streamedLine).toBeAttached();
    await expect(startLine).toBeInViewport();
    await expect(streamedLine).not.toBeInViewport();

    const scrollTopAfterStream = await timeline.evaluate((el) => el.scrollTop);
    expect(scrollTopAfterStream).toBe(scrollTopBeforeStream);

    // Switching to another conversation positions at the top of that conversation's latest AI reply
    await page.goto('/#chat/s/sess-b');
    const betaStart = page.getByText('BETA Latest AI reply START LINE', { exact: true });
    const betaEnd = page.getByText('BETA Latest AI reply END LINE', { exact: true });
    await expect(betaStart).toBeInViewport();
    await expect(betaEnd).not.toBeInViewport();
  });

  test('can configure bottom initial scroll and streaming auto-scroll in Settings and persists across reload', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    const { emit, putPayloads, getChatSettings } = await setupRoutes(page);

    // Open Chat Settings tab
    await page.goto('/#settings/chat');
    await expect(page.getByRole('heading', { name: 'チャット表示・スクロール設定' })).toBeVisible();

    // Default values reflected in Settings UI
    const latestTopRadio = page.getByTestId('chat-initial-scroll-latest-ai-top');
    const bottomRadio = page.getByTestId('chat-initial-scroll-bottom');
    const autoScrollSwitch = page.getByRole('switch', { name: /応答生成中（ストリーミング中）に末尾へ自動スクロール/ });

    await expect(latestTopRadio).toBeChecked();
    await expect(bottomRadio).not.toBeChecked();
    await expect(autoScrollSwitch).toHaveAttribute('aria-checked', 'false');

    // Change to bottom + enable streaming auto-scroll and save
    await bottomRadio.check();
    await autoScrollSwitch.click();
    await expect(autoScrollSwitch).toHaveAttribute('aria-checked', 'true');

    await page.getByRole('button', { name: 'チャット設定を保存' }).click();
    await expect(page.getByText('チャット表示設定を保存しました。')).toBeVisible();

    expect(putPayloads.some((p) => p?.chat?.initial_scroll_position === 'bottom' && p?.chat?.auto_scroll_on_stream === true)).toBe(true);
    expect(getChatSettings()).toEqual({
      initial_scroll_position: 'bottom',
      auto_scroll_on_stream: true,
    });

    // Reload settings page to verify persistence
    await page.reload();
    await expect(bottomRadio).toBeChecked();
    await expect(autoScrollSwitch).toHaveAttribute('aria-checked', 'true');

    // Navigate to conversation -> should open at bottom and follow streaming chunks
    await page.goto('/#chat/s/sess-a');
    const startLine = page.getByText('ALPHA Latest AI reply START LINE', { exact: true });
    const endLine = page.getByText('ALPHA Latest AI reply END LINE', { exact: true });
    await expect(endLine).toBeInViewport();
    await expect(startLine).not.toBeInViewport();

    emit('sess-a', 'session.event', {
      id: 6,
      kind: 'assistant_message',
      payload: { text: '\n\nFOLLOWED STREAM FINAL LINE', delta: true },
    });
    const followedLine = page.getByText('FOLLOWED STREAM FINAL LINE', { exact: true });
    await expect(followedLine).toBeInViewport();
  });
});
