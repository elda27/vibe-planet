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

const mockSession = {
  id: 'sess-palette-1',
  agent_id: 'agent-1',
  provider: 'agy',
  model: 'gemini-4-neon-high',
  title: 'Palette Back Test Conversation',
  status: 'completed',
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:10:00Z',
};

async function setupMockApi(page: Page) {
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
  await page.routeWebSocket('**/api/v1/ws**', () => {});
  await page.route('**/api/v1/projects', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: [] }) })
  );
  await page.route('**/api/v1/agents', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ agents: [], releases: [] }) })
  );
  await page.route('**/api/v1/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/kanban/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/tasks', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: [] }) })
  );
  await page.route('**/api/v1/local-history**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [], errors: [] }) })
  );
  await page.route('**/api/v1/sessions', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [mockSession] }) })
  );
  await page.route('**/api/v1/sessions/*/events**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ events: [] }) })
  );
}

test.describe('Command Palette browser back behavior', () => {
  test.beforeEach(async ({ page }) => {
    await setupMockApi(page);
    await page.goto('/#chat');
    await expect(page.getByTitle('Command Palette (⌘K)')).toBeVisible();
  });

  test('closes command palette on browser Back without leaving the current view, and Forward does not reopen it', async ({
    page,
  }) => {
    const paletteInput = page.getByPlaceholder('Jump to view, task, or command...');

    // Navigate from Chat -> Kanban
    await page.getByRole('button', { name: 'Kanban' }).click();
    await expect(page).toHaveURL(/#kanban$/);

    // Open Command Palette
    await page.getByTitle('Command Palette (⌘K)').click();
    await expect(paletteInput).toBeVisible();

    // Pressing browser Back should close the Command Palette while staying on #kanban
    await page.goBack();
    await expect(paletteInput).toBeHidden();
    await expect(page).toHaveURL(/#kanban$/);

    // Pressing browser Forward must NOT reopen the Command Palette
    await page.goForward();
    await expect(paletteInput).toBeHidden();
    await expect(page).toHaveURL(/#kanban$/);

    // Returning to #kanban then pressing Back again returns to #chat
    await page.goBack();
    await expect(paletteInput).toBeHidden();
    await page.goBack();
    await expect(page).toHaveURL(/#chat$/);
    await expect(paletteInput).toBeHidden();
  });

  test('closing command palette via Escape pops its history entry cleanly', async ({ page }) => {
    const paletteInput = page.getByPlaceholder('Jump to view, task, or command...');

    await page.getByRole('button', { name: 'Kanban' }).click();
    await expect(page).toHaveURL(/#kanban$/);

    // Open via button, close via Escape
    await page.getByTitle('Command Palette (⌘K)').click();
    await expect(paletteInput).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(paletteInput).toBeHidden();

    // A single Back press should immediately go back to #chat
    await page.goBack();
    await expect(page).toHaveURL(/#chat$/);
    await expect(paletteInput).toBeHidden();
  });

  test('navigating from command palette replaces its entry so Back returns directly to previous view', async ({
    page,
  }) => {
    const paletteInput = page.getByPlaceholder('Jump to view, task, or command...');

    // Start on #chat -> open palette -> jump to Kanban
    await page.getByTitle('Command Palette (⌘K)').click();
    await expect(paletteInput).toBeVisible();
    await page.getByRole('button', { name: 'Kanban Board & Tasks' }).click();
    await expect(paletteInput).toBeHidden();
    await expect(page).toHaveURL(/#kanban$/);

    // Pressing Back goes straight to #chat with palette closed
    await page.goBack();
    await expect(page).toHaveURL(/#chat$/);
    await expect(paletteInput).toBeHidden();

    // Open palette on #chat -> jump directly to a conversation
    await page.getByTitle('Command Palette (⌘K)').click();
    await expect(paletteInput).toBeVisible();
    await page
      .getByRole('dialog', { name: 'Command Palette' })
      .getByRole('button', { name: /Palette Back Test Conversation/ })
      .click();
    await expect(paletteInput).toBeHidden();
    await expect(page).toHaveURL(/#chat\/s\/sess-palette-1$/);

    // Single Back press returns directly to #chat (no intermediate duplicate entry and palette stays closed)
    await page.goBack();
    await expect(page).toHaveURL(/#chat$/);
    await expect(paletteInput).toBeHidden();
  });

  test('selecting the already-active view in command palette does not add a duplicate history entry', async ({
    page,
  }) => {
    const paletteInput = page.getByPlaceholder('Jump to view, task, or command...');

    await page.getByRole('button', { name: 'Kanban' }).click();
    await expect(page).toHaveURL(/#kanban$/);

    await page.getByTitle('Command Palette (⌘K)').click();
    await expect(paletteInput).toBeVisible();
    await page.getByRole('button', { name: 'Kanban Board & Tasks' }).click();
    await expect(paletteInput).toBeHidden();
    await expect(page).toHaveURL(/#kanban$/);

    // Wait briefly for the async popstate from dismissing same-route palette entry
    await page.waitForTimeout(50);

    // Single Back press should return directly to #chat
    await page.goBack();
    await expect(page).toHaveURL(/#chat$/);
    await expect(paletteInput).toBeHidden();
  });

  test('rapid Escape followed by Ctrl+K reopens palette and still closes on Back', async ({ page }) => {
    const paletteInput = page.getByPlaceholder('Jump to view, task, or command...');

    await page.keyboard.press('Control+k');
    await expect(paletteInput).toBeVisible();

    // Rapid close + reopen
    await page.keyboard.press('Escape');
    await page.keyboard.press('Control+k');
    await expect(paletteInput).toBeVisible();

    // Browser Back should still close the reopened palette
    await page.goBack();
    await expect(paletteInput).toBeHidden();
    await expect(page).toHaveURL(/#chat$/);
  });

  test('rapid Escape followed by navigation keeps the destination view cleanly', async ({ page }) => {
    const paletteInput = page.getByPlaceholder('Jump to view, task, or command...');

    await page.keyboard.press('Control+k');
    await expect(paletteInput).toBeVisible();

    await page.keyboard.press('Escape');
    await page.getByRole('button', { name: 'Kanban' }).click();
    await expect(paletteInput).toBeHidden();
    await expect(page).toHaveURL(/#kanban$/);

    // Back returns directly to #chat
    await page.goBack();
    await expect(page).toHaveURL(/#chat$/);
    await expect(paletteInput).toBeHidden();
  });
});
