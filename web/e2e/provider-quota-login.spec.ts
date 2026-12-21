import { test, expect, Page, WebSocketRoute } from '@playwright/test';

const mockAuthConfig = {
  oidc_enabled: false,
  oidc_display_name: '',
  passkey_enabled: false,
  allow_registration: false,
  cf_access_enabled: false,
  trust_domain: 'vibe-planet.local',
  mtls_public_url: 'https://agent.vibe-planet.local',
  agent_relay_url: 'https://vibe-planet-agent.local',
  base_url: 'http://127.0.0.1:5173',
  ca_algorithm: 'ML-DSA-87',
  ca_post_quantum: true,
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
  name: 'devbox-01',
  hostname: 'devbox-01.local',
  os: 'linux',
  arch: 'amd64',
  status: 'online',
  providers: ['agy', 'codex', 'claude', 'copilot', 'shell'],
  allowed_roots: ['/home/dev/workspace'],
  version: '0.1.26',
  connection_mode: 'mtls',
  last_seen: new Date().toISOString(),
  created_at: '2026-01-01T00:00:00Z',
};

const codexExpiredQuotaWarning =
  'codex account/rateLimits/read: rpc error (-32603): failed to fetch codex rate limits: GET https://chatgpt.com/backend-api/wham/usage failed: 401 Unauthorized; content-type=text/plain; body={ "error": { "message": "Provided authentication token is expired. Please try signing...';

const agyUnexpectedUsageWarning =
  'agy usage: Error: unexpected argument "usage". Prompts are read only from -p/--print, -i/--prompt-interactive, or stdin, so this argument would have been ignored.';

function liveCodexQuotaResponse() {
  return {
    provider: 'codex',
    supported: true,
    available: true,
    plan: 'plus',
    source: 'live',
    fetched_at: new Date().toISOString(),
    groups: [
      {
        id: 'codex',
        name: 'Codex',
        buckets: [
          {
            id: 'codex:primary',
            name: '5-Hour Limit',
            window: '5h',
            window_mins: 300,
            remaining_percent: 88,
            used_percent: 12,
            reset_at: new Date(Date.now() + 3600_000).toISOString(),
          },
          {
            id: 'codex:secondary',
            name: 'Weekly Limit',
            window: 'weekly',
            window_mins: 10080,
            remaining_percent: 94,
            used_percent: 6,
            reset_at: new Date(Date.now() + 86400_000 * 3).toISOString(),
          },
        ],
      },
    ],
  };
}

async function setupQuotaMocks(
  page: Page,
  opts: {
    getQuotaResponse: (provider: string, refresh: boolean) => Record<string, unknown>;
    onLoginSocket?: (socket: WebSocketRoute, url: string) => void;
    initialLastProvider?: string;
  }
) {
  await page.addInitScript((lastProvider?: string) => {
    localStorage.clear();
    if (lastProvider) {
      localStorage.setItem(
        'vp_chat_last_settings',
        JSON.stringify({
          agentId: 'agent-1',
          provider: lastProvider,
          workDir: '/home/dev/workspace',
          model: '',
          reasoningEffort: '',
          permissionMode: 'default',
        })
      );
    }
  }, opts.initialLastProvider);

  await page.route('**/api/v1/auth/config', (route) =>
    route.fulfill({ json: mockAuthConfig })
  );
  await page.route('**/api/v1/auth/me', (route) =>
    route.fulfill({ json: { user: mockUser, has_password: true } })
  );
  await page.routeWebSocket('**/api/v1/ws/events**', () => {});
  await page.routeWebSocket('**/api/v1/agents/*/provider-login/ws**', (socket) => {
    opts.onLoginSocket?.(socket, socket.url());
  });
  await page.route('**/api/v1/projects', (route) =>
    route.fulfill({ json: { projects: [] } })
  );
  await page.route('**/api/v1/agents', (route) =>
    route.fulfill({ json: { agents: [mockAgent], releases: [], server_version: '0.1.26' } })
  );
  await page.route('**/api/v1/agents/*/models**', (route) =>
    route.fulfill({ json: { provider: 'codex', models: [], source: 'live' } })
  );
  await page.route('**/api/v1/agents/*/commands**', (route) =>
    route.fulfill({ json: { commands: [] } })
  );
  await page.route('**/api/v1/agents/*/git/changes**', (route) =>
    route.fulfill({ json: { files: [], branch: 'main' } })
  );
  await page.route('**/api/v1/agents/*/git/worktrees**', (route) =>
    route.fulfill({ json: { is_git_repo: false, worktrees: [] } })
  );
  await page.route('**/api/v1/agents/*/quota**', (route) => {
    const url = new URL(route.request().url());
    const provider = url.searchParams.get('provider') || '';
    const refresh = url.searchParams.get('refresh') === '1';
    return route.fulfill({ json: opts.getQuotaResponse(provider, refresh) });
  });
  await page.route('**/api/v1/settings/user', (route) =>
    route.fulfill({ json: { settings: {} } })
  );
  await page.route('**/api/v1/notifications**', (route) =>
    route.fulfill({ json: { notifications: [], unread_count: 0 } })
  );
  await page.route('**/api/v1/workspaces', (route) =>
    route.fulfill({ json: { workspaces: [] } })
  );
  await page.route('**/api/v1/tasks', (route) =>
    route.fulfill({ json: { tasks: [] } })
  );
  await page.route('**/api/v1/kanban/workspaces', (route) =>
    route.fulfill({ json: { workspaces: [] } })
  );
  await page.route('**/api/v1/sessions', (route) =>
    route.fulfill({ json: { sessions: [] } })
  );
  await page.route('**/api/v1/local-history**', (route) =>
    route.fulfill({ json: { sessions: [], errors: [] } })
  );
}

test.describe('Provider Quota Login Action', () => {
  test('Agents page shows login button on quota auth error, opens ProviderLoginModal, and refreshes quota after login', async ({
    page,
  }) => {
    let codexLoggedIn = false;
    const quotaCalls: { provider: string; refresh: boolean }[] = [];
    let loginSocket: WebSocketRoute | null = null;
    let loginSocketUrl = '';

    await setupQuotaMocks(page, {
      getQuotaResponse: (provider, refresh) => {
        quotaCalls.push({ provider, refresh });
        if (provider === 'codex') {
          if (codexLoggedIn) return liveCodexQuotaResponse();
          return {
            provider: 'codex',
            supported: true,
            available: false,
            source: 'error',
            groups: [],
            warning: codexExpiredQuotaWarning,
          };
        }
        return {
          provider: 'agy',
          supported: true,
          available: false,
          source: 'error',
          groups: [],
          warning: agyUnexpectedUsageWarning,
        };
      },
      onLoginSocket: (socket, url) => {
        loginSocket = socket;
        loginSocketUrl = url;
      },
    });

    await page.goto('/');
    await page.getByRole('navigation').getByRole('button', { name: /Agents/i }).click();

    // Provider chips clearly indicate login capability
    await expect(page.getByRole('button', { name: /codex\s*ログイン/i })).toBeVisible();
    await expect(page.getByRole('button', { name: /agy\s*ログイン/i })).toBeVisible();

    // Quota panel shows both error messages
    await expect(page.getByText(/Provided authentication token is expired/)).toBeVisible();
    await expect(page.getByText(/unexpected argument "usage"/)).toBeVisible();

    // Codex auth error renders a prominent login CTA button directly in the quota panel
    const codexRow = page.getByTestId('quota-provider-codex');
    const codexLoginBtn = codexRow.getByRole('button', { name: /Codex にログイン/ });
    await expect(codexLoginBtn).toBeVisible();

    // Even a non-auth error row (agy) still provides a direct login button in the quota row
    const agyRow = page.getByTestId('quota-provider-agy');
    await expect(agyRow.getByRole('button', { name: /ログイン/ })).toBeVisible();

    // Clicking the Codex login CTA opens ProviderLoginModal and connects to provider-login WS
    await codexLoginBtn.click();
    await expect(page.getByRole('heading', { name: /Codex にログイン/ })).toBeVisible();
    await expect.poll(() => loginSocket !== null).toBe(true);
    expect(loginSocketUrl).toContain('/api/v1/agents/agent-1/provider-login/ws');
    expect(loginSocketUrl).toContain('provider=codex');

    // Simulate successful login completion -> quota refreshes automatically with refresh=1
    codexLoggedIn = true;
    loginSocket!.send(JSON.stringify({ closed: true, exit_code: 0 }));

    await expect(page.getByText('Codex のログインが完了しました！')).toBeVisible();
    await page.getByText('閉じる', { exact: true }).click();

    await expect(codexRow.getByText('88%')).toBeVisible();
    await expect(codexRow.getByText('94%')).toBeVisible();
    expect(quotaCalls.some((c) => c.provider === 'codex' && c.refresh)).toBe(true);
  });

  test('Chat page desktop quota badge indicates login required, opens login modal from popover, and refreshes quota', async ({
    page,
  }) => {
    let codexLoggedIn = false;
    let loginSocket: WebSocketRoute | null = null;

    await setupQuotaMocks(page, {
      initialLastProvider: 'codex',
      getQuotaResponse: (provider) => {
        if (provider === 'codex' && codexLoggedIn) {
          return liveCodexQuotaResponse();
        }
        return {
          provider: 'codex',
          supported: true,
          available: false,
          source: 'error',
          groups: [],
          // Also verify auth error detection even without a 401 prefix
          warning: 'Provided authentication token is expired. Please try signing in again.',
        };
      },
      onLoginSocket: (socket) => {
        loginSocket = socket;
      },
    });

    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto('/');

    const badge = page.getByRole('button', { name: 'Codex remaining quota' });
    await expect(badge).toBeVisible();
    await expect(badge).toContainText('要ログイン');

    // Open quota details popover and click the login button
    await badge.click();
    const loginBtn = page.getByRole('button', { name: /Codex にログイン/ });
    await expect(loginBtn).toBeVisible();
    await loginBtn.click();

    await expect(page.getByRole('heading', { name: /Codex にログイン/ })).toBeVisible();
    await expect.poll(() => loginSocket !== null).toBe(true);

    codexLoggedIn = true;
    loginSocket!.send(JSON.stringify({ closed: true, exit_code: 0 }));
    await expect(page.getByText('Codex のログインが完了しました！')).toBeVisible();
    await page.getByText('閉じる', { exact: true }).click();

    // Badge refreshes automatically to show live remaining quota
    await expect(badge).toContainText('5h 88%');
    await expect(badge).toContainText('7d 94%');
  });

  test('Chat page mobile settings popover shows login button on quota auth error', async ({ page }) => {
    let codexLoggedIn = false;
    let loginSocket: WebSocketRoute | null = null;

    await setupQuotaMocks(page, {
      initialLastProvider: 'codex',
      getQuotaResponse: () => {
        if (codexLoggedIn) return liveCodexQuotaResponse();
        return {
          provider: 'codex',
          supported: true,
          available: false,
          source: 'error',
          groups: [],
          warning: codexExpiredQuotaWarning,
        };
      },
      onLoginSocket: (socket) => {
        loginSocket = socket;
      },
    });

    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto('/');

    // Mobile settings toggle highlights auth-required state with an alert dot
    const settingsToggle = page.getByTestId('composer-settings-toggle');
    await expect(settingsToggle).toBeVisible();
    await expect(page.getByTestId('composer-settings-alert-dot')).toBeVisible();

    await settingsToggle.click();
    const popover = page.getByTestId('composer-settings-popover');
    await expect(popover).toBeVisible();

    const loginBtn = popover.getByRole('button', { name: /Codex にログイン/ });
    await expect(loginBtn).toBeVisible();
    await loginBtn.click();

    await expect(page.getByRole('heading', { name: /Codex にログイン/ })).toBeVisible();
    await expect.poll(() => loginSocket !== null).toBe(true);

    codexLoggedIn = true;
    loginSocket!.send(JSON.stringify({ closed: true, exit_code: 0 }));
    await expect(page.getByText('Codex のログインが完了しました！')).toBeVisible();
    await page.getByText('閉じる', { exact: true }).click();

    // Re-open settings popover and verify live quota is now displayed
    await settingsToggle.click();
    await expect(popover.getByText('88%')).toBeVisible();
  });

  test('Agents page Copilot login displays device-code URL and one-time code while ignoring loopback URLs', async ({
    page,
  }) => {
    let loginSocket: WebSocketRoute | null = null;
    let loginSocketUrl = '';

    await setupQuotaMocks(page, {
      getQuotaResponse: (provider) => ({
        provider,
        supported: true,
        available: false,
        source: 'error',
        groups: [],
        warning: '',
      }),
      onLoginSocket: (socket, url) => {
        loginSocket = socket;
        loginSocketUrl = url;
      },
    });

    await page.goto('/');
    await page.getByRole('navigation').getByRole('button', { name: /Agents/i }).click();

    const copilotLoginBtn = page.getByRole('button', { name: /copilot\s*ログイン/i });
    await expect(copilotLoginBtn).toBeVisible();
    await copilotLoginBtn.click();

    await expect(page.getByRole('heading', { name: /GitHub Copilot にログイン/ })).toBeVisible();
    await expect(
      page.getByText('表示されたURLとワンタイムコードでGitHubデバイス認証を完了してください。')
    ).toBeVisible();
    await expect.poll(() => loginSocket !== null).toBe(true);
    expect(loginSocketUrl).toContain('/api/v1/agents/agent-1/provider-login/ws');
    expect(loginSocketUrl).toContain('provider=copilot');

    // Simulate boxed/multi-line device code output plus a trailing loopback callback URL
    const ptyOutput = [
      '┌──────────────────────────────────────────────────────┐',
      '│ To authenticate, visit https://github.com/login/device│',
      '│ and enter this one-time code:                        │',
      '│                                                      │',
      '│                     A1B2-C3D4                        │',
      '└──────────────────────────────────────────────────────┘',
      'Callback listener: http://127.0.0.1:43210/login/callback',
      '',
    ].join('\r\n');
    loginSocket!.send(
      JSON.stringify({ data_b64: Buffer.from(ptyOutput, 'utf8').toString('base64') })
    );

    const authLink = page.getByRole('link', { name: '認証ページを開く' });
    await expect(authLink).toBeVisible();
    await expect(authLink).toHaveAttribute('href', 'https://github.com/login/device');
    await expect(page.getByText('A1B2-C3D4', { exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: 'コードをコピー' })).toBeVisible();

    loginSocket!.send(JSON.stringify({ closed: true, exit_code: 0 }));
    await expect(page.getByText('GitHub Copilot のログインが完了しました！')).toBeVisible();
  });
});
