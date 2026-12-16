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

const sampleForegroundCmd =
  "vibe-planet-agent enroll --server 'https://vibe-planet-agent.local' --mtls-server 'https://agent.vibe-planet.local' --ca-sha256 abcdef123456 --name 'devbox-01' --token vpe_testtoken && vibe-planet-agent run";

const sampleDaemonCmd =
  "vibe-planet-agent enroll --server 'https://vibe-planet-agent.local' --mtls-server 'https://agent.vibe-planet.local' --ca-sha256 abcdef123456 --name 'devbox-01' --token vpe_testtoken && vibe-planet-agent service install";

async function setupAuthenticatedApp(page: import('@playwright/test').Page) {
  await page.addInitScript(() => {
    const writes: string[] = [];
    (window as any).__copiedTexts = writes;
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: {
        writeText: async (text: string) => {
          writes.push(text);
        },
      },
    });
  });

  await page.routeWebSocket('**/api/v1/ws**', () => {});
  await page.route('**/api/v1/auth/config', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(mockAuthConfig) });
  });
  await page.route('**/api/v1/auth/me', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ user: mockUser, has_password: true }),
    });
  });
  await page.route('**/api/v1/projects', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: [] }) });
  });
  await page.route('**/api/v1/agents', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ agents: [], releases: [], server_version: '0.1.21' }),
    });
  });
  await page.route('**/api/v1/workspaces', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) });
  });
  await page.route('**/api/v1/kanban/workspaces**', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) });
  });
  await page.route('**/api/v1/tasks', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: [] }) });
  });
  await page.route('**/api/v1/sessions', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [] }) });
  });
  await page.route('**/api/v1/local-history**', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [], errors: [] }) });
  });
}

test.describe('Agent Enrollment Pairing Commands', () => {
  test('displays foreground and daemon commands side by side with independent copy buttons', async ({ page }) => {
    await setupAuthenticatedApp(page);

    await page.route('**/api/v1/agents/enrollment-tokens', async (route) => {
      await route.fulfill({
        status: 201,
        contentType: 'application/json',
        body: JSON.stringify({
          token: 'vpe_testtoken',
          command: sampleForegroundCmd,
          daemon_command: sampleDaemonCmd,
          mtls_endpoint: 'https://agent.vibe-planet.local',
          server_url: 'https://vibe-planet-agent.local',
          ca_sha256: 'abcdef123456',
          ca_algorithm: 'ML-DSA-87',
        }),
      });
    });

    await page.setViewportSize({ width: 1280, height: 900 });
    await page.goto('/');

    await page.getByRole('navigation').getByRole('button', { name: /Agents/i }).click();
    await page.getByRole('button', { name: /Connect New Agent/i }).click();

    await page.getByPlaceholder('macbook-pro or devbox-01').fill('devbox-01');
    await page.getByRole('button', { name: /Generate Pairing Command/i }).click();

    const fgCard = page.getByTestId('enroll-command-foreground');
    const daemonCard = page.getByTestId('enroll-command-daemon');

    await expect(fgCard).toBeVisible();
    await expect(daemonCard).toBeVisible();

    await expect(fgCard).toContainText(sampleForegroundCmd);
    await expect(daemonCard).toContainText(sampleDaemonCmd);

    // Side-by-side layout on desktop viewport
    const fgBox = await fgCard.boundingBox();
    const daemonBox = await daemonCard.boundingBox();
    expect(fgBox).not.toBeNull();
    expect(daemonBox).not.toBeNull();
    expect(Math.abs((fgBox!.y ?? 0) - (daemonBox!.y ?? 0))).toBeLessThan(8);
    expect(daemonBox!.x).toBeGreaterThan(fgBox!.x);

    // Independent copy buttons copy the exact respective command
    await fgCard.getByRole('button', { name: /Copy foreground command/i }).click();
    await daemonCard.getByRole('button', { name: /Copy daemon command/i }).click();

    const copied = await page.evaluate(() => (window as any).__copiedTexts as string[]);
    expect(copied).toEqual([sampleForegroundCmd, sampleDaemonCmd]);
  });

  test('falls back to derived daemon command when API omits daemon_command', async ({ page }) => {
    await setupAuthenticatedApp(page);

    await page.route('**/api/v1/agents/enrollment-tokens', async (route) => {
      await route.fulfill({
        status: 201,
        contentType: 'application/json',
        body: JSON.stringify({
          token: 'vpe_testtoken',
          command: sampleForegroundCmd,
          mtls_endpoint: 'https://agent.vibe-planet.local',
        }),
      });
    });

    await page.goto('/');
    await page.getByRole('navigation').getByRole('button', { name: /Agents/i }).click();
    await page.getByRole('button', { name: /Connect New Agent/i }).click();
    await page.getByPlaceholder('macbook-pro or devbox-01').fill('devbox-01');
    await page.getByRole('button', { name: /Generate Pairing Command/i }).click();

    await expect(page.getByTestId('enroll-command-foreground')).toContainText(sampleForegroundCmd);
    await expect(page.getByTestId('enroll-command-daemon')).toContainText(sampleDaemonCmd);
  });
});
