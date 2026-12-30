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

async function setupPwaAppRoutes(page: Page) {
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
  await page.routeWebSocket('**/api/v1/ws/events**', () => {});
  await page.route('**/api/v1/projects', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: [] }) })
  );
  await page.route('**/api/v1/agents', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ agents: [], releases: [] }) })
  );
  await page.route('**/api/v1/settings/user', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ review: {}, presets: [] }) })
  );
  await page.route('**/api/v1/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/kanban/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/local-history**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [] }) })
  );
  await page.route('**/api/v1/tasks', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: [] }) })
  );
  await page.route('**/api/v1/sessions', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [] }) })
  );
  await page.route('**/api/v1/notifications?*', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ notifications: [], unread_count: 0 }),
    })
  );
  await page.route('**/api/v1/notifications/settings', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        settings: {
          in_app_enabled: true,
          toast_enabled: true,
          browser_push_enabled: true,
          web_push_enabled: true,
          notify_on_completed: true,
          notify_on_failed: true,
          notify_on_permission: true,
          sound_enabled: false,
        },
        vapid_public_key: 'BTestKey',
        web_push_ready: true,
        push_subscriptions: [],
      }),
    })
  );
}

function readPngDimensions(buf: Buffer): { width: number; height: number } {
  const pngSig = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]);
  expect(buf.subarray(0, 8).equals(pngSig)).toBe(true);
  return {
    width: buf.readUInt32BE(16),
    height: buf.readUInt32BE(20),
  };
}

test('serves complete PWA manifest, valid PNG icons, offline fallback, and HTML metadata', async ({
  page,
  request,
}) => {
  await setupPwaAppRoutes(page);
  await page.goto('/');

  // HTML head PWA metadata
  await expect(page.locator('link[rel="manifest"]')).toHaveAttribute('href', '/manifest.webmanifest');
  await expect(page.locator('link[rel="manifest"]')).toHaveAttribute('crossorigin', 'use-credentials');
  await expect(page.locator('link[rel="apple-touch-icon"]')).toHaveAttribute('href', '/apple-touch-icon.png');
  await expect(page.locator('link[rel="icon"][type="image/svg+xml"]')).toHaveAttribute('href', '/favicon.svg');
  await expect(page.locator('meta[name="mobile-web-app-capable"]')).toHaveAttribute('content', 'yes');
  await expect(page.locator('meta[name="apple-mobile-web-app-capable"]')).toHaveAttribute('content', 'yes');
  await expect(page.locator('meta[name="apple-mobile-web-app-title"]')).toHaveAttribute('content', 'Vibe Planet');

  // Manifest contents
  const manifestRes = await request.get('/manifest.webmanifest');
  expect(manifestRes.status()).toBe(200);
  const manifest = await manifestRes.json();
  expect(manifest.id).toBe('/');
  expect(manifest.name).toBe('Vibe Planet');
  expect(manifest.short_name).toBe('Vibe Planet');
  expect(manifest.start_url).toBe('/');
  expect(manifest.scope).toBe('/');
  expect(manifest.display).toBe('standalone');
  expect(Array.isArray(manifest.icons)).toBe(true);

  const requiredIcons = [
    { src: '/icons/v-moon/icon-192.png', sizes: '192x192', purpose: 'any', dim: 192 },
    { src: '/icons/v-moon/icon-512.png', sizes: '512x512', purpose: 'any', dim: 512 },
    { src: '/icons/v-moon/maskable-192.png', sizes: '192x192', purpose: 'maskable', dim: 192 },
    { src: '/icons/v-moon/maskable-512.png', sizes: '512x512', purpose: 'maskable', dim: 512 },
  ];

  for (const reqIcon of requiredIcons) {
    const entry = manifest.icons.find(
      (ic: any) => ic.src === reqIcon.src && ic.sizes === reqIcon.sizes && ic.purpose === reqIcon.purpose
    );
    expect(entry, `manifest missing icon ${reqIcon.src} (${reqIcon.purpose})`).toBeTruthy();
    expect(entry.type).toBe('image/png');

    const iconRes = await request.get(reqIcon.src);
    expect(iconRes.status()).toBe(200);
    expect(iconRes.headers()['content-type'] || '').toContain('image/png');
    const dims = readPngDimensions(await iconRes.body());
    expect(dims).toEqual({ width: reqIcon.dim, height: reqIcon.dim });
  }

  // Apple touch icon & notification badge
  const appleRes = await request.get('/apple-touch-icon.png');
  expect(appleRes.status()).toBe(200);
  expect(readPngDimensions(await appleRes.body())).toEqual({ width: 180, height: 180 });

  const badgeRes = await request.get('/icons/badge-72.png');
  expect(badgeRes.status()).toBe(200);
  expect(readPngDimensions(await badgeRes.body())).toEqual({ width: 72, height: 72 });

  // Offline fallback HTML & Service Worker
  const offlineRes = await request.get('/offline.html');
  expect(offlineRes.status()).toBe(200);
  const offlineHtml = await offlineRes.text();
  expect(offlineHtml).toContain('Vibe Planet');
  expect(offlineHtml).not.toContain('<script');

  const swRes = await request.get('/sw.js');
  expect(swRes.status()).toBe(200);
  const swText = await swRes.text();
  expect(swText).toContain("addEventListener('fetch'");
  expect(swText).toContain('/icons/icon-192.png');
  expect(swText).toContain('/icons/badge-72.png');
  expect(swText).toContain('/offline.html');
  expect(swText).toContain('/api/');
});

test('auto-registers Service Worker on startup when none is registered', async ({ page }) => {
  await page.addInitScript(() => {
    const calls: Array<{ url: string; scope?: string }> = [];
    (window as any).__swRegisterCalls = calls;
    Object.defineProperty(navigator, 'serviceWorker', {
      value: {
        getRegistration: async () => undefined,
        register: async (url: string, opts?: { scope?: string }) => {
          calls.push({ url, scope: opts?.scope });
          return { active: { state: 'activated' } };
        },
        ready: Promise.resolve({ active: { state: 'activated' } }),
        addEventListener: () => {},
        removeEventListener: () => {},
      },
      configurable: true,
    });
  });

  await setupPwaAppRoutes(page);
  await page.goto('/');

  await expect
    .poll(async () => page.evaluate(() => (window as any).__swRegisterCalls))
    .toEqual([{ url: '/sw.js', scope: '/' }]);
});

test('shows PWA install button on beforeinstallprompt and transitions to installed state', async ({ page }) => {
  await setupPwaAppRoutes(page);
  await page.goto('/#settings/notifications');

  // PWA section is visible in notification settings
  await expect(page.getByTestId('pwa-install-section')).toBeVisible();

  // Trigger simulated beforeinstallprompt event
  await page.evaluate(() => {
    (window as any).__promptCalled = 0;
    const ev = new Event('beforeinstallprompt', { cancelable: true }) as any;
    ev.platforms = ['web'];
    ev.prompt = async () => {
      (window as any).__promptCalled += 1;
    };
    ev.userChoice = Promise.resolve({ outcome: 'accepted', platform: 'web' });
    window.dispatchEvent(ev);
  });

  // First-time install dialog appears automatically; dismissing it keeps manual install buttons available
  await expect(page.getByTestId('pwa-install-dialog')).toBeVisible();
  await page.getByTestId('pwa-install-dialog-dismiss').click();
  await expect(page.getByTestId('pwa-install-dialog')).toBeHidden();

  // AppBar menu also exposes install action
  await page.getByTestId('appbar-more-menu-btn').click();
  await expect(page.getByTestId('appbar-pwa-install-btn')).toBeVisible();
  await page.getByTestId('appbar-more-menu-btn').click();

  // Click install button in Notification Settings
  const installBtn = page.getByTestId('pwa-install-button');
  await expect(installBtn).toBeVisible();
  await installBtn.click();

  await expect.poll(() => page.evaluate(() => (window as any).__promptCalled)).toBe(1);

  // Dispatch appinstalled and verify installed status badge
  await page.evaluate(() => {
    window.dispatchEvent(new Event('appinstalled'));
  });
  await expect(page.getByTestId('pwa-status-badge')).toContainText('インストール済み');
  await expect(page.getByTestId('pwa-install-button')).toBeHidden();
});

test('shows first-time PWA install dialog only once after dismissal across reloads', async ({ page }) => {
  await setupPwaAppRoutes(page);
  await page.goto('/');

  // Dialog is hidden before installability signal
  await expect(page.getByTestId('pwa-install-dialog')).toBeHidden();

  // First visit: beforeinstallprompt triggers the dialog
  await page.evaluate(() => {
    const ev = new Event('beforeinstallprompt', { cancelable: true }) as any;
    ev.platforms = ['web'];
    ev.prompt = async () => {};
    ev.userChoice = Promise.resolve({ outcome: 'dismissed', platform: 'web' });
    window.dispatchEvent(ev);
  });

  const dialog = page.getByTestId('pwa-install-dialog');
  await expect(dialog).toBeVisible();
  await expect(dialog).toHaveAttribute('role', 'dialog');
  await expect(page.getByTestId('pwa-install-dialog-confirm')).toBeVisible();

  // Dismiss ("あとで")
  await page.getByTestId('pwa-install-dialog-dismiss').click();
  await expect(dialog).toBeHidden();

  // Reload and fire beforeinstallprompt again -> must NOT appear a second time
  await page.reload();
  await expect(page.getByTestId('appbar-more-menu-btn')).toBeVisible();
  await page.evaluate(() => {
    const ev = new Event('beforeinstallprompt', { cancelable: true }) as any;
    ev.platforms = ['web'];
    ev.prompt = async () => {};
    ev.userChoice = Promise.resolve({ outcome: 'dismissed', platform: 'web' });
    window.dispatchEvent(ev);
  });
  await page.waitForTimeout(200);
  await expect(page.getByTestId('pwa-install-dialog')).toBeHidden();
});

test('allows installing directly from first-time PWA install dialog and does not re-show', async ({ page }) => {
  await setupPwaAppRoutes(page);
  await page.goto('/');

  await page.evaluate(() => {
    (window as any).__dialogPromptCount = 0;
    const ev = new Event('beforeinstallprompt', { cancelable: true }) as any;
    ev.platforms = ['web'];
    ev.prompt = async () => {
      (window as any).__dialogPromptCount += 1;
    };
    ev.userChoice = Promise.resolve({ outcome: 'accepted', platform: 'web' });
    window.dispatchEvent(ev);
  });

  await expect(page.getByTestId('pwa-install-dialog')).toBeVisible();
  await page.getByTestId('pwa-install-dialog-confirm').click();

  await expect.poll(() => page.evaluate(() => (window as any).__dialogPromptCount)).toBe(1);
  await expect(page.getByTestId('pwa-install-dialog')).toBeHidden();

  // Reloading should not show the dialog again
  await page.reload();
  await expect(page.getByTestId('appbar-more-menu-btn')).toBeVisible();
  await page.evaluate(() => {
    const ev = new Event('beforeinstallprompt', { cancelable: true }) as any;
    ev.platforms = ['web'];
    ev.prompt = async () => {};
    ev.userChoice = Promise.resolve({ outcome: 'accepted', platform: 'web' });
    window.dispatchEvent(ev);
  });
  await page.waitForTimeout(200);
  await expect(page.getByTestId('pwa-install-dialog')).toBeHidden();
});

test('shows first-time iOS home-screen guide dialog once and hides it in standalone mode', async ({ page }) => {
  await page.addInitScript(() => {
    Object.defineProperty(navigator, 'userAgent', {
      value: 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1',
      configurable: true,
    });
  });

  await setupPwaAppRoutes(page);
  await page.goto('/');

  const dialog = page.getByTestId('pwa-install-dialog');
  await expect(dialog).toBeVisible();
  await expect(dialog).toContainText('ホーム画面に追加');
  await expect(page.getByTestId('pwa-install-dialog-confirm')).toBeHidden();

  await page.getByTestId('pwa-install-dialog-dismiss').click();
  await expect(dialog).toBeHidden();

  // Second visit should not re-open
  await page.reload();
  await expect(page.getByTestId('appbar-more-menu-btn')).toBeVisible();
  await page.waitForTimeout(200);
  await expect(page.getByTestId('pwa-install-dialog')).toBeHidden();
});

test('recognizes standalone PWA display mode as already installed', async ({ page }) => {
  await page.addInitScript(() => {
    Object.defineProperty(navigator, 'userAgent', {
      value: 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1',
      configurable: true,
    });
    const origMatchMedia = window.matchMedia.bind(window);
    window.matchMedia = ((query: string) => {
      if (query.includes('display-mode: standalone')) {
        return {
          matches: true,
          media: query,
          onchange: null,
          addListener: () => {},
          removeListener: () => {},
          addEventListener: () => {},
          removeEventListener: () => {},
          dispatchEvent: () => false,
        } as MediaQueryList;
      }
      return origMatchMedia(query);
    }) as typeof window.matchMedia;
  });

  await setupPwaAppRoutes(page);
  await page.goto('/#settings/notifications');

  await expect(page.getByTestId('pwa-install-dialog')).toBeHidden();
  await expect(page.getByTestId('pwa-status-badge')).toContainText('インストール済み');
  await expect(page.getByTestId('pwa-install-button')).toBeHidden();
});
