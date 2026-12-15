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

function createDeferred<T = void>() {
  let resolve!: (val: T) => void;
  const promise = new Promise<T>((r) => {
    resolve = r;
  });
  return { promise, resolve };
}

async function setupCommonRoutes(page: Page, onSocket: (ws: WebSocketRoute) => void) {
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
  await page.routeWebSocket('**/api/v1/ws**', (socket) => onSocket(socket));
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
      body: JSON.stringify({ provider: 'claude', models: [], source: 'live' }),
    })
  );
  await page.route('**/api/v1/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/tasks', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: [] }) })
  );
}

test.describe('Tool permission approval persistence across async races', () => {
  test('managed session keeps permission_request visible when a slower initial events fetch resolves with an older snapshot', async ({
    page,
  }) => {
    let activeSocket: WebSocketRoute | null = null;
    const initialEventsFetched = createDeferred<void>();
    const releaseInitialEvents = createDeferred<void>();
    let permissionRequestPayload: any = null;

    await setupCommonRoutes(page, (ws) => {
      activeSocket = ws;
    });

    const session = {
      id: 'sess-1',
      agent_id: 'agent-1',
      provider: 'claude',
      model: 'sonnet',
      permission_mode: 'default',
      title: 'Check deploy script',
      status: 'running',
      prompt: 'Run git status',
      work_dir: '/home/dev/workspace',
      created_at: '2026-12-15T01:00:00Z',
      updated_at: '2026-12-15T01:00:00Z',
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

    let heldInitialEvents = false;
    await page.route('**/api/v1/sessions/sess-1/events**', async (route) => {
      const url = new URL(route.request().url());
      const afterId = Number(url.searchParams.get('after_id') || '0');
      if (afterId === 0 && !heldInitialEvents) {
        heldInitialEvents = true;
        initialEventsFetched.resolve();
        // Hold this initial response until after WebSocket delivers permission_request
        await releaseInitialEvents.promise;
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            // Stale snapshot taken BEFORE id=102 (permission_request) was committed!
            events: [
              {
                id: 100,
                session_id: 'sess-1',
                kind: 'user_prompt',
                payload: { text: 'Run git status' },
                created_at: '2026-12-15T01:00:00Z',
              },
              {
                id: 101,
                session_id: 'sess-1',
                kind: 'system',
                payload: { message: 'Starting claude session' },
                created_at: '2026-12-15T01:00:01Z',
              },
            ],
          }),
        });
      }
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ events: [] }),
      });
    });

    await page.route('**/api/v1/sessions/sess-1/permission', async (route) => {
      permissionRequestPayload = route.request().postDataJSON();
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ ok: true }),
      });
    });

    await page.goto('/#chat/s/sess-1');
    await expect(page.locator('section').getByText('Check deploy script')).toBeVisible();
    await initialEventsFetched.promise;
    await expect.poll(() => Boolean(activeSocket)).toBe(true);

    // Push live permission_request + waiting_permission status while initial GET /events is still in flight
    activeSocket!.send(
      JSON.stringify({
        type: 'session.event',
        payload: {
          id: 102,
          session_id: 'sess-1',
          kind: 'permission_request',
          payload: {
            request_id: 'perm-req-1',
            tool: 'Bash',
            title: 'ツール実行の承認: Bash',
            command: 'git status --short',
            prompt: 'git status --short',
            options: [
              { id: 'allow_once', label: '許可 (1回)', kind: 'allow_once' },
              { id: 'allow_always', label: 'セッション中許可', kind: 'allow_always' },
              { id: 'deny', label: '拒否', kind: 'deny' },
            ],
          },
          created_at: '2026-12-15T01:00:02Z',
        },
      })
    );
    activeSocket!.send(
      JSON.stringify({
        type: 'session.status',
        payload: { session_id: 'sess-1', status: 'waiting_permission' },
      })
    );

    const cardTitle = page.getByText('ツール実行の承認: Bash');
    await expect(cardTitle).toBeVisible();
    await expect(page.getByText('git status --short')).toBeVisible();

    // Now release the stale initial GET /events snapshot that lacks id=102
    releaseInitialEvents.resolve();

    // Wait for both initial events to merge AND verify the approval card did NOT vanish
    await expect(page.getByText('Run git status')).toBeVisible();
    await page.waitForTimeout(400);
    await expect(cardTitle).toBeVisible();

    // Approving works and dismisses the card once permission_response arrives
    await page.getByRole('button', { name: '許可 (1回)' }).click();
    await expect.poll(() => permissionRequestPayload?.request_id).toBe('perm-req-1');
    expect(permissionRequestPayload?.approved).toBe(true);

    activeSocket!.send(
      JSON.stringify({
        type: 'session.event',
        payload: {
          id: 103,
          session_id: 'sess-1',
          kind: 'permission_response',
          payload: { request_id: 'perm-req-1', approved: true, decision: 'allow_once' },
          created_at: '2026-12-15T01:00:05Z',
        },
      })
    );
    await expect(cardTitle).toBeHidden();
  });

  test('local continued session keeps permission_request visible despite stale /sessions and /events responses', async ({
    page,
  }) => {
    let activeSocket: WebSocketRoute | null = null;
    const staleEventsFetched = createDeferred<void>();
    const releaseStaleEvents = createDeferred<void>();
    const staleSessionsFetched = createDeferred<void>();
    const releaseStaleSessions = createDeferred<void>();

    await setupCommonRoutes(page, (ws) => {
      activeSocket = ws;
    });

    const linkedSessionCompleted = {
      id: 'sess-local-1',
      agent_id: 'agent-1',
      external_session_id: 'ext-conv-1',
      provider: 'codex',
      model: 'gpt-5',
      permission_mode: 'default',
      title: 'Existing local thread',
      status: 'completed',
      prompt: 'Earlier turn',
      work_dir: '/home/dev/workspace',
      created_at: '2026-12-15T00:50:00Z',
      updated_at: '2026-12-15T00:55:00Z',
    };

    const localSummary = {
      id: 'local-1',
      external_session_id: 'ext-conv-1',
      agent_id: 'agent-1',
      agent_name: 'devbox-main',
      provider: 'codex',
      model: 'gpt-5',
      title: 'Existing local thread',
      cwd: '/home/dev/workspace',
      message_count: 2,
      created_at: '2026-12-15T00:50:00Z',
      updated_at: '2026-12-15T00:55:00Z',
    };

    let heldStaleSessions = false;
    let promptPosted = false;
    await page.route('**/api/v1/sessions', async (route) => {
      // First GET /api/v1/sessions after prompt submission is triggered by onRefreshAll() —
      // delay it and return stale status='completed' to simulate an in-flight fetch racing
      // with WS running/waiting_permission.
      if (promptPosted && !heldStaleSessions) {
        heldStaleSessions = true;
        staleSessionsFetched.resolve();
        await releaseStaleSessions.promise;
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ sessions: [linkedSessionCompleted] }),
        });
      }
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          sessions: [
            promptPosted
              ? { ...linkedSessionCompleted, status: 'waiting_permission', updated_at: '2026-12-15T01:00:05Z' }
              : linkedSessionCompleted,
          ],
        }),
      });
    });

    await page.route('**/api/v1/local-history**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ sessions: [localSummary], errors: [] }),
      })
    );

    let localDetailCalls = 0;
    await page.route('**/api/v1/agents/agent-1/local-history/session**', (route) => {
      localDetailCalls++;
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          session: {
            ...localSummary,
            // Pretend disk mtime bumped slightly to make handoff tempting if it ran erroneously
            updated_at: localDetailCalls > 1 ? '2026-12-15T01:00:10Z' : localSummary.updated_at,
          },
          events: [
            {
              id: 1,
              kind: 'user_prompt',
              payload: { text: 'Earlier turn' },
              created_at: '2026-12-15T00:50:00Z',
            },
            {
              id: 2,
              kind: 'assistant_message',
              payload: { text: 'Earlier reply' },
              created_at: '2026-12-15T00:55:00Z',
            },
          ],
          version: `v-${localDetailCalls}`,
        }),
      });
    });

    await page.route('**/api/v1/sessions/sess-local-1/prompt', (route) => {
      promptPosted = true;
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ ok: true, model: 'gpt-5' }),
      });
    });

    let nonIncrementalSyncCount = 0;
    await page.route('**/api/v1/sessions/sess-local-1/events**', async (route) => {
      const url = new URL(route.request().url());
      const afterId = Number(url.searchParams.get('after_id') || '0');
      if (afterId === 0 && nonIncrementalSyncCount === 0) {
        nonIncrementalSyncCount++;
        staleEventsFetched.resolve();
        await releaseStaleEvents.promise;
        // Stale snapshot from BEFORE the new turn's permission_request (id=505)
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            events: [
              {
                id: 400,
                session_id: 'sess-local-1',
                kind: 'user_prompt',
                payload: { text: 'Earlier turn' },
                created_at: '2026-12-15T00:50:00Z',
              },
              {
                id: 501,
                session_id: 'sess-local-1',
                kind: 'user_prompt',
                payload: { text: 'Run tests now' },
                created_at: '2026-12-15T01:00:00Z',
              },
            ],
          }),
        });
      }
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ events: [] }),
      });
    });

    await page.goto('/#chat/l/agent-1/local-1');
    await expect(page.getByText('Earlier reply')).toBeVisible();
    await expect.poll(() => Boolean(activeSocket)).toBe(true);

    // Send follow-up prompt in the local conversation
    const composer = page.locator('textarea');
    await composer.fill('Run tests now');
    await composer.press('Control+Enter');

    await staleEventsFetched.promise;
    await staleSessionsFetched.promise;

    // WebSocket delivers running -> permission_request -> waiting_permission while HTTP requests are still in flight
    activeSocket!.send(
      JSON.stringify({
        type: 'session.status',
        payload: { session_id: 'sess-local-1', status: 'running' },
      })
    );
    activeSocket!.send(
      JSON.stringify({
        type: 'session.event',
        payload: {
          id: 505,
          session_id: 'sess-local-1',
          kind: 'permission_request',
          payload: {
            request_id: 'perm-local-1',
            tool: 'codex:command',
            title: 'コマンド実行の承認',
            command: 'go test ./...',
            prompt: 'go test ./...',
            options: [
              { id: 'accept', label: '許可 (1回)', kind: 'allow_once' },
              { id: 'acceptForSession', label: 'セッション中許可', kind: 'allow_always' },
              { id: 'decline', label: '拒否', kind: 'deny' },
            ],
          },
          created_at: '2026-12-15T01:00:02Z',
        },
      })
    );
    activeSocket!.send(
      JSON.stringify({
        type: 'session.status',
        payload: { session_id: 'sess-local-1', status: 'waiting_permission' },
      })
    );

    const cardTitle = page.getByText('コマンド実行の承認');
    await expect(cardTitle).toBeVisible();
    await expect(page.getByText('go test ./...')).toBeVisible();

    // Release BOTH stale HTTP responses (stale status='completed' AND stale events snapshot without id=505)
    releaseStaleSessions.resolve();
    releaseStaleEvents.resolve();

    // Verify approval card stays visible and does NOT vanish due to stale overwrite or erroneous handoff!
    await page.waitForTimeout(700);
    await expect(cardTitle).toBeVisible();
    await expect(page.getByText('go test ./...')).toBeVisible();
  });
});
