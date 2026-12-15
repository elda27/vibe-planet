import { test, expect } from '@playwright/test';

const mockAuthConfig = {
  oidc_enabled: true,
  oidc_display_name: 'Keycloak SSO',
  passkey_enabled: true,
  allow_registration: true,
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

test.describe('Authentication & App Shell', () => {
  test.beforeEach(async ({ page }) => {
    await page.route('**/api/v1/auth/config', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify(mockAuthConfig),
      });
    });

    await page.route('**/api/v1/auth/me', async (route) => {
      await route.fulfill({
        status: 401,
        contentType: 'application/json',
        body: JSON.stringify({ error: 'unauthorized' }),
      });
    });
  });

  test('renders login page with local, passkey, and OIDC options when unauthenticated', async ({ page }) => {
    await page.goto('/');

    await expect(page.getByRole('heading', { name: 'Vibe Planet' })).toBeVisible();
    await expect(page.getByRole('button', { name: /Sign in with Passkey/i })).toBeVisible();
    await expect(page.getByRole('link', { name: /Continue with Keycloak SSO/i })).toBeVisible();
    await expect(page.getByPlaceholder('admin')).toBeVisible();
    await expect(page.getByRole('button', { name: /^Sign in$/i })).toBeVisible();
  });

  test('displays error message when login fails', async ({ page }) => {
    await page.route('**/api/v1/auth/login', async (route) => {
      await route.fulfill({
        status: 401,
        contentType: 'application/json',
        body: JSON.stringify({ error: 'invalid username or password' }),
      });
    });

    await page.goto('/');
    await page.getByPlaceholder('admin').fill('admin');
    await page.getByPlaceholder('••••••••••••').fill('wrong-password');
    await page.getByRole('button', { name: /^Sign in$/i }).click();

    await expect(page.getByText('invalid username or password')).toBeVisible();
  });

  test('transitions to main navigation shell after successful login', async ({ page }) => {
    let loggedIn = false;

    await page.route('**/api/v1/auth/me', async (route) => {
      if (loggedIn) {
        await route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ user: mockUser, has_password: true }),
        });
      } else {
        await route.fulfill({
          status: 401,
          contentType: 'application/json',
          body: JSON.stringify({ error: 'unauthorized' }),
        });
      }
    });

    await page.route('**/api/v1/auth/login', async (route) => {
      loggedIn = true;
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ user: mockUser }),
      });
    });

    await page.routeWebSocket('**/api/v1/ws**', () => {});
    await page.route('**/api/v1/projects', async (route) => {
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: [] }) });
    });
    await page.route('**/api/v1/agents', async (route) => {
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ agents: [], releases: [] }) });
    });
    await page.route('**/api/v1/workspaces', async (route) => {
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

    await page.goto('/');
    await page.getByPlaceholder('admin').fill('admin');
    await page.getByPlaceholder('••••••••••••').fill('correct-password');
    await page.getByRole('button', { name: /^Sign in$/i }).click();

    const nav = page.getByRole('navigation');
    await expect(nav).toBeVisible();
    await expect(nav.getByRole('button', { name: 'Chat', exact: true })).toBeVisible();
    await expect(nav.getByRole('button', { name: 'Kanban', exact: true })).toBeVisible();
    await expect(nav.getByRole('button', { name: /Agents/i })).toBeVisible();
  });
});
