import { test, expect } from '@playwright/test';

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
  name: 'vduck01',
  hostname: 'vduck01',
  os: 'linux',
  arch: 'amd64',
  version: '1.0.0',
  providers: ['shell', 'agy', 'claude', 'codex'],
  allowed_roots: ['/home/dev/workspace'],
  status: 'online',
  connection_mode: 'mtls',
  created_at: '2026-01-01T00:00:00Z',
};

async function setupBaseRoutes(page: import('@playwright/test').Page) {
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
  await page.routeWebSocket('**/api/v1/ws**', () => {
    // keep WS open without pushing events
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
  await page.route('**/api/v1/agents/*/quota**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ provider: 'agy', buckets: [] }) })
  );
  await page.route('**/api/v1/kanban/workspaces**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/tasks', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: [] }) })
  );
  await page.route('**/api/v1/notifications**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ notifications: [] }) })
  );
}

test.describe('Local CLI history + live turn deduplication', () => {
  test('does not duplicate the in-flight turn when disk transcript and live session both contain it (including after refresh)', async ({
    page,
  }) => {
    await setupBaseRoutes(page);

    const promptText =
      "Failed to execute 'subscribe' on 'PushManager': Subscription failed - no active Service Worker";
    const localSessionId = 'agy:antigravity-cli/brain/conv-push-1/.system_generated/logs/transcript.jsonl';

    const localSummary = {
      id: localSessionId,
      agent_id: 'agent-1',
      agent_name: 'vduck01',
      external_session_id: 'conv-push-1',
      provider: 'agy',
      title: 'Fix PushManager Subscribe Service Worker',
      cwd: 'antigravity-cli',
      source_path: '~/.gemini/antigravity-cli/brain/conv-push-1/.system_generated/logs/transcript.jsonl',
      message_count: 1,
      created_at: '2026-12-16T15:39:00Z',
      updated_at: '2026-12-16T15:39:15Z',
    };

    const runningSession = {
      id: 'sess-run-1',
      agent_id: 'agent-1',
      provider: 'agy',
      external_session_id: 'conv-push-1',
      model: 'gemini-4-neon',
      reasoning_effort: 'high',
      permission_mode: 'default',
      title: 'Fix PushManager Subscribe Service Worker',
      status: 'running',
      prompt: promptText,
      work_dir: '/home/dev/workspace',
      created_at: '2026-12-16T15:39:00Z',
      updated_at: '2026-12-16T15:39:15Z',
    };

    await page.route('**/api/v1/sessions', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ sessions: [runningSession] }),
      })
    );

    await page.route('**/api/v1/local-history**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ sessions: [localSummary], errors: [] }),
      })
    );

    let detailFetchCount = 0;
    await page.route('**/api/v1/agents/agent-1/local-history/session**', (route) => {
      detailFetchCount++;
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          session: localSummary,
          events: [
            {
              id: 1,
              kind: 'user_prompt',
              payload: { text: promptText },
              created_at: '2026-12-16T15:39:02Z',
            },
            {
              id: 2,
              kind: 'thinking',
              payload: { text: 'Checking service worker registration...' },
              created_at: '2026-12-16T15:39:04Z',
            },
            {
              id: 3,
              kind: 'tool_call',
              payload: { tool: 'run_command', command: '{"CommandLine":"ls"}' },
              created_at: '2026-12-16T15:39:05Z',
            },
          ],
          version: `v-${detailFetchCount}`,
        }),
      });
    });

    await page.route('**/api/v1/sessions/sess-run-1/events**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          events: [
            {
              id: 101,
              session_id: 'sess-run-1',
              kind: 'user_prompt',
              payload: { text: promptText },
              created_at: '2026-12-16T15:39:00Z',
            },
            {
              id: 102,
              session_id: 'sess-run-1',
              kind: 'system',
              payload: { message: 'Starting agy session' },
              created_at: '2026-12-16T15:39:01Z',
            },
            {
              id: 103,
              session_id: 'sess-run-1',
              kind: 'tool_call',
              payload: { tool: 'rg -n "pushManager"', command: 'rg -n "pushManager"' },
              created_at: '2026-12-16T15:39:06Z',
            },
          ],
        }),
      })
    );

    await page.goto(`/#chat/l/agent-1/${encodeURIComponent(localSessionId)}`);

    // Live activity group should be visible and running bar shown
    await expect(page.getByText('rg -n "pushManager"')).toBeVisible();
    await expect(page.getByText('agy が処理中')).toBeVisible();

    // Prompt must appear exactly once, and the duplicate disk activity group must not be shown
    await expect(page.getByText(promptText)).toHaveCount(1);
    await expect(page.getByText('run_command')).toHaveCount(0);

    // Clicking Refresh while running must keep the deduplicated view
    await page.getByTitle('最新のローカルログを再読み込み').click();
    await expect.poll(() => detailFetchCount).toBeGreaterThanOrEqual(2);
    await expect(page.getByText(promptText)).toHaveCount(1);
    await expect(page.getByText('run_command')).toHaveCount(0);
    await expect(page.getByText('rg -n "pushManager"')).toBeVisible();
  });

  test('deduplicates an in-flight turn with attachment notes while preserving earlier completed turns', async ({
    page,
  }) => {
    await setupBaseRoutes(page);

    const localSessionId = 'agy:antigravity-cli/brain/conv-att-1/.system_generated/logs/transcript.jsonl';
    const localSummary = {
      id: localSessionId,
      agent_id: 'agent-1',
      agent_name: 'vduck01',
      external_session_id: 'conv-att-1',
      provider: 'agy',
      title: 'Attachment Dedupe Check',
      cwd: 'antigravity-cli',
      source_path: '~/.gemini/antigravity-cli/brain/conv-att-1/.system_generated/logs/transcript.jsonl',
      message_count: 3,
      created_at: '2026-12-16T15:30:00Z',
      updated_at: '2026-12-16T15:40:05Z',
    };

    const runningSession = {
      id: 'sess-att-1',
      agent_id: 'agent-1',
      provider: 'agy',
      external_session_id: 'conv-att-1',
      model: 'gemini-4-neon',
      reasoning_effort: 'high',
      permission_mode: 'default',
      title: 'Attachment Dedupe Check',
      status: 'running',
      prompt: '二重表示って何が原因？',
      work_dir: '/home/dev/workspace',
      created_at: '2026-12-16T15:30:00Z',
      updated_at: '2026-12-16T15:40:05Z',
    };

    await page.route('**/api/v1/sessions', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ sessions: [runningSession] }),
      })
    );
    await page.route('**/api/v1/local-history**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ sessions: [localSummary], errors: [] }),
      })
    );
    await page.route('**/api/v1/agents/agent-1/local-history/session**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          session: localSummary,
          events: [
            {
              id: 1,
              kind: 'user_prompt',
              payload: { text: '最初の質問です' },
              created_at: '2026-12-16T15:30:00Z',
            },
            {
              id: 2,
              kind: 'assistant_message',
              payload: { text: '最初の回答です' },
              created_at: '2026-12-16T15:31:00Z',
            },
            {
              id: 3,
              kind: 'user_prompt',
              payload: {
                text: '二重表示って何が原因？\n\n[Attached files saved on host:]\n- screenshot.jpg (image/jpeg): /tmp/screenshot.jpg',
              },
              created_at: '2026-12-16T15:40:02Z',
            },
            {
              id: 4,
              kind: 'tool_call',
              payload: { tool: 'read_file', command: '{}' },
              created_at: '2026-12-16T15:40:04Z',
            },
          ],
          version: 'v-att-1',
        }),
      })
    );
    await page.route('**/api/v1/sessions/sess-att-1/events**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          events: [
            {
              id: 201,
              session_id: 'sess-att-1',
              kind: 'user_prompt',
              payload: {
                text: '二重表示って何が原因？',
                attachments: [{ name: 'screenshot.jpg', mime_type: 'image/jpeg', size: 12345 }],
              },
              created_at: '2026-12-16T15:40:00Z',
            },
            {
              id: 202,
              session_id: 'sess-att-1',
              kind: 'tool_call',
              payload: { tool: 'Inspect screenshot', command: 'inspect' },
              created_at: '2026-12-16T15:40:05Z',
            },
          ],
        }),
      })
    );

    await page.goto(`/#chat/l/agent-1/${encodeURIComponent(localSessionId)}`);

    await expect(page.getByText('Inspect screenshot')).toBeVisible();
    // Earlier completed turn is preserved
    await expect(page.getByText('最初の質問です')).toHaveCount(1);
    await expect(page.getByText('最初の回答です')).toHaveCount(1);
    // Current turn with attachment is shown once (preferring live version with attachment chip)
    await expect(page.getByText('二重表示って何が原因？')).toHaveCount(1);
    await expect(page.getByText('screenshot.jpg')).toBeVisible();
    await expect(page.getByText('read_file')).toHaveCount(0);
  });

  test('preserves an earlier completed turn that had the exact same prompt text when the new turn is not on disk yet', async ({
    page,
  }) => {
    await setupBaseRoutes(page);

    const localSessionId = 'agy:antigravity-cli/brain/conv-same-1/.system_generated/logs/transcript.jsonl';
    const localSummary = {
      id: localSessionId,
      agent_id: 'agent-1',
      agent_name: 'vduck01',
      external_session_id: 'conv-same-1',
      provider: 'agy',
      title: 'Repeated Prompt Check',
      cwd: 'antigravity-cli',
      source_path: '~/.gemini/antigravity-cli/brain/conv-same-1/.system_generated/logs/transcript.jsonl',
      message_count: 2,
      created_at: '2026-12-16T15:30:00Z',
      updated_at: '2026-12-16T15:30:10Z',
    };

    const runningSession = {
      id: 'sess-same-1',
      agent_id: 'agent-1',
      provider: 'agy',
      external_session_id: 'conv-same-1',
      model: 'gemini-4-neon',
      reasoning_effort: 'high',
      permission_mode: 'default',
      title: 'Repeated Prompt Check',
      status: 'running',
      prompt: '続けて',
      work_dir: '/home/dev/workspace',
      created_at: '2026-12-16T15:30:00Z',
      updated_at: '2026-12-16T15:35:00Z',
    };

    await page.route('**/api/v1/sessions', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ sessions: [runningSession] }),
      })
    );
    await page.route('**/api/v1/local-history**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ sessions: [localSummary], errors: [] }),
      })
    );
    await page.route('**/api/v1/agents/agent-1/local-history/session**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          session: localSummary,
          events: [
            {
              id: 1,
              kind: 'user_prompt',
              payload: { text: '続けて' },
              created_at: '2026-12-16T15:30:00Z',
            },
            {
              id: 2,
              kind: 'assistant_message',
              payload: { text: 'ステップ1が完了しました' },
              created_at: '2026-12-16T15:30:10Z',
            },
          ],
          version: 'v-same-1',
        }),
      })
    );
    await page.route('**/api/v1/sessions/sess-same-1/events**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          events: [
            {
              id: 301,
              session_id: 'sess-same-1',
              kind: 'user_prompt',
              payload: { text: '続けて' },
              created_at: '2026-12-16T15:35:00Z',
            },
            {
              id: 302,
              session_id: 'sess-same-1',
              kind: 'tool_call',
              payload: { tool: 'Run step 2', command: 'step2' },
              created_at: '2026-12-16T15:35:02Z',
            },
          ],
        }),
      })
    );

    await page.goto(`/#chat/l/agent-1/${encodeURIComponent(localSessionId)}`);

    await expect(page.getByText('Run step 2')).toBeVisible();
    await expect(page.getByText('ステップ1が完了しました')).toBeVisible();
    // Both distinct turns with the same text must remain visible
    await expect(page.getByText('続けて', { exact: true })).toHaveCount(2);
  });
});
