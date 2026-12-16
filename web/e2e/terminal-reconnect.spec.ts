import { test, expect, Page } from '@playwright/test';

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
  id: 'ag-1',
  name: 'devbox',
  hostname: 'devbox.local',
  os: 'linux',
  arch: 'amd64',
  version: '0.1.21',
  providers: ['shell'],
  allowed_roots: ['/workspace'],
  status: 'online',
  connection_mode: 'mtls',
  created_at: '2026-01-01T00:00:00Z',
};

function toB64(text: string): string {
  return Buffer.from(text, 'utf8').toString('base64');
}

async function setupBaseMocks(page: Page) {
  await page.routeWebSocket('**/api/v1/ws/events**', () => {});
  await page.route('**/api/v1/auth/config', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(mockAuthConfig) })
  );
  await page.route('**/api/v1/auth/me', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ user: mockUser, has_password: true }) })
  );
  await page.route('**/api/v1/projects', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: [] }) })
  );
  await page.route('**/api/v1/agents', (r) =>
    r.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ agents: [mockAgent], releases: [], server_version: '0.1.21' }),
    })
  );
  await page.route('**/api/v1/workspaces', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/kanban/workspaces**', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/tasks', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: [] }) })
  );
  await page.route('**/api/v1/sessions', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [] }) })
  );
  await page.route('**/api/v1/local-history**', (r) =>
    r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [], errors: [] }) })
  );
}

test.describe('Terminal Reconnection', () => {
  test('automatically reconnects with same terminal_id and after_seq when WebSocket drops', async ({ page }) => {
    await setupBaseMocks(page);

    await page.route('**/api/v1/terminals', (r) =>
      r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ terminals: [] }) })
    );

    const wsUrls: string[] = [];
    let firstSocket: import('@playwright/test').WebSocketRoute | null = null;

    await page.routeWebSocket('**/api/v1/agents/ag-1/terminal/ws**', (ws) => {
      const url = ws.url();
      wsUrls.push(url);
      const parsed = new URL(url);
      const termId = parsed.searchParams.get('terminal_id');

      if (!termId) {
        firstSocket = ws;
        ws.send(
          JSON.stringify({
            type: 'ready',
            terminal_id: 'term-e2e-1',
            reattached: false,
            seq: 0,
            cols: 100,
            rows: 28,
            work_dir: '/workspace',
          })
        );
        ws.send(
          JSON.stringify({
            data_b64: toB64('initial-shell-out\r\n'),
            seq: 19,
          })
        );
      } else {
        ws.send(
          JSON.stringify({
            type: 'ready',
            terminal_id: termId,
            reattached: true,
            replay_b64: toB64('missed-while-offline\r\n'),
            seq: 41,
            cols: 100,
            rows: 28,
            work_dir: '/workspace',
          })
        );
      }
    });

    await page.goto('/#shell');

    // Wait for initial WS connection with persist=1
    await expect.poll(() => wsUrls.length).toBe(1);
    const firstParsed = new URL(wsUrls[0]);
    expect(firstParsed.searchParams.get('persist')).toBe('1');
    expect(firstParsed.searchParams.get('terminal_id')).toBeNull();

    // Simulate abrupt network disconnect on the first WebSocket
    firstSocket!.close({ code: 1006, reason: 'network lost' });

    // TerminalPane should automatically reconnect with the same terminal_id & after_seq=19
    await expect.poll(() => wsUrls.length, { timeout: 5000 }).toBe(2);
    const secondParsed = new URL(wsUrls[1]);
    expect(secondParsed.searchParams.get('terminal_id')).toBe('term-e2e-1');
    expect(secondParsed.searchParams.get('after_seq')).toBe('19');
    expect(secondParsed.searchParams.get('persist')).toBe('1');

    // Reconnect toast confirms recovery and banner is gone
    await expect(page.getByText('シェルに再接続しました')).toBeVisible();
    await expect(page.getByTestId('terminal-reconnect-banner')).toBeHidden();
  });

  test('restores detached terminal session on load and terminates it when closing tab', async ({ page }) => {
    await setupBaseMocks(page);

    const detachedSession = {
      terminal_id: 'term-detached-99',
      agent_id: 'ag-1',
      agent_name: 'devbox',
      work_dir: '/workspace/app',
      label: 'devbox:workspace/app',
      cols: 100,
      rows: 28,
      attached: false,
      created_at: '2026-01-01T00:00:00Z',
      last_activity_at: '2026-01-01T00:01:00Z',
      detached_at: '2026-01-01T00:01:00Z',
    };

    const deletedIds: string[] = [];
    await page.route('**/api/v1/terminals', (r) =>
      r.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ terminals: [detachedSession] }),
      })
    );
    await page.route('**/api/v1/terminals/*', (r) => {
      if (r.request().method() === 'DELETE') {
        const id = r.request().url().split('/').pop() || '';
        deletedIds.push(id);
        return r.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ closed: true, terminal_id: id }),
        });
      }
      return r.continue();
    });

    const wsUrls: string[] = [];
    await page.routeWebSocket('**/api/v1/agents/ag-1/terminal/ws**', (ws) => {
      wsUrls.push(ws.url());
      ws.send(
        JSON.stringify({
          type: 'ready',
          terminal_id: 'term-detached-99',
          reattached: true,
          replay_b64: toB64('restored-scrollback\r\n'),
          seq: 21,
          cols: 100,
          rows: 28,
          work_dir: '/workspace/app',
        })
      );
    });

    await page.goto('/#shell');

    // Should immediately reattach to the detached session without creating a fresh shell
    await expect.poll(() => wsUrls.length).toBe(1);
    const parsed = new URL(wsUrls[0]);
    expect(parsed.searchParams.get('terminal_id')).toBe('term-detached-99');

    // Explicitly closing the tab sends DELETE /api/v1/terminals/term-detached-99
    await page.getByTitle('セッションを閉じる').click();
    await expect.poll(() => deletedIds).toEqual(['term-detached-99']);
  });

  test('pauses auto-reconnect when taken over elsewhere and allows manual reattach', async ({ page }) => {
    await setupBaseMocks(page);

    await page.route('**/api/v1/terminals', (r) =>
      r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ terminals: [] }) })
    );

    const wsUrls: string[] = [];
    await page.routeWebSocket('**/api/v1/agents/ag-1/terminal/ws**', (ws) => {
      wsUrls.push(ws.url());
      const parsed = new URL(ws.url());
      const termId = parsed.searchParams.get('terminal_id');
      if (!termId) {
        ws.send(
          JSON.stringify({
            type: 'ready',
            terminal_id: 'term-takeover-1',
            reattached: false,
            seq: 0,
            cols: 100,
            rows: 28,
          })
        );
        // Simulate another device/tab attaching to this terminal
        setTimeout(() => {
          ws.send(
            JSON.stringify({
              type: 'detached',
              terminal_id: 'term-takeover-1',
              reason: 'attached_elsewhere',
            })
          );
          ws.close({ code: 1000, reason: 'attached_elsewhere' });
        }, 120);
      } else {
        ws.send(
          JSON.stringify({
            type: 'ready',
            terminal_id: termId,
            reattached: true,
            seq: 10,
            cols: 100,
            rows: 28,
          })
        );
      }
    });

    await page.goto('/#shell');

    const banner = page.getByTestId('terminal-reconnect-banner');
    await expect(banner).toBeVisible();
    await expect(banner).toContainText('別のタブまたはデバイスでこの端末に接続中です');

    // Wait briefly to confirm it does NOT auto-reconnect in a loop
    await page.waitForTimeout(1300);
    expect(wsUrls.length).toBe(1);

    // Clicking manual "ここで再接続" reattaches with the same terminal_id
    await banner.getByRole('button', { name: 'ここで再接続' }).click();
    await expect.poll(() => wsUrls.length).toBe(2);
    expect(new URL(wsUrls[1]).searchParams.get('terminal_id')).toBe('term-takeover-1');
    await expect(banner).toBeHidden();
  });
});
