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
  providers: ['claude', 'codex'],
  allowed_roots: ['/home/dev/workspace'],
  status: 'online',
  connection_mode: 'mtls',
  created_at: '2026-01-01T00:00:00Z',
};

const mockSessions = [
  {
    id: 'sess-deploy',
    agent_id: 'agent-1',
    provider: 'claude',
    title: 'Deploy Production',
    status: 'waiting_permission',
    prompt: 'deploy app',
    created_at: '2026-12-16T10:00:00Z',
    updated_at: '2026-12-16T10:05:00Z',
  },
];

async function setupBaseRoutes(
  page: Page,
  opts: {
    initialNotifications?: any[];
    initialSettings?: any;
    initialSubscriptions?: any[];
    onEventsSocket?: (ws: WebSocketRoute) => void;
    onUpdateSettings?: (body: any) => void;
    onSubscribePush?: (body: any) => void;
    onTestNotification?: () => void;
  } = {}
) {
  let notifications = [...(opts.initialNotifications || [])];
  let settings = {
    in_app_enabled: true,
    toast_enabled: true,
    browser_push_enabled: true,
    web_push_enabled: true,
    notify_on_completed: true,
    notify_on_failed: true,
    notify_on_permission: true,
    sound_enabled: false,
    ...(opts.initialSettings || {}),
  };
  let subscriptions = [...(opts.initialSubscriptions || [])];

  await page.route('**/api/v1/auth/config', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(mockAuthConfig) })
  );
  await page.route('**/api/v1/auth/me', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ user: mockUser, has_password: true }) })
  );
  await page.routeWebSocket('**/api/v1/ws/events**', (socket) => {
    opts.onEventsSocket?.(socket);
  });
  await page.route('**/api/v1/projects', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: [] }) })
  );
  await page.route('**/api/v1/agents', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ agents: [mockAgent], releases: [] }) })
  );
  await page.route('**/api/v1/agents/*/models**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ provider: 'claude', models: [], source: 'live' }) })
  );
  await page.route('**/api/v1/agents/*/git/changes**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ files: [], branch: 'main' }) })
  );
  await page.route('**/api/v1/settings/user', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ review: {}, presets: [] }) })
  );
  await page.route('**/api/v1/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/tasks', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: [] }) })
  );
  await page.route('**/api/v1/kanban/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/sessions', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: mockSessions }) })
  );
  await page.route('**/api/v1/sessions/*/events**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ events: [] }) })
  );
  await page.route('**/api/v1/local-history**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [], agents_queried: 1, errors: [] }) })
  );

  // Notification endpoints
  await page.route(/\/api\/v1\/notifications(?:\?.*)?$/, async (route) => {
    if (route.request().method() === 'GET') {
      const unreadCount = notifications.filter((n) => !n.read_at).length;
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ notifications, unread_count: unreadCount }),
      });
    }
    if (route.request().method() === 'DELETE') {
      notifications = [];
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ deleted: 1, unread_count: 0 }),
      });
    }
    return route.continue();
  });

  await page.route('**/api/v1/notifications/read-all', (route) => {
    const now = new Date().toISOString();
    notifications = notifications.map((n) => ({ ...n, read_at: n.read_at || now }));
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ updated: notifications.length, unread_count: 0 }),
    });
  });

  await page.route('**/api/v1/notifications/*/read', (route) => {
    const m = route.request().url().match(/\/notifications\/([^/]+)\/read/);
    const id = m?.[1] || '';
    const now = new Date().toISOString();
    notifications = notifications.map((n) => (n.id === id ? { ...n, read_at: now } : n));
    const updated = notifications.find((n) => n.id === id);
    const unreadCount = notifications.filter((n) => !n.read_at).length;
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ notification: updated, unread_count: unreadCount }),
    });
  });

  await page.route('**/api/v1/notifications/settings', async (route) => {
    if (route.request().method() === 'GET') {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          settings,
          vapid_public_key: 'BEl62iUYgUivxIkv69yViEuiBIa-Ib9-SkvMeAtA3LFgDzkrxZJjSgSnfckjBJuBkr3qBUYIHBQFLXYp5Nksh8U',
          web_push_ready: true,
          push_subscriptions: subscriptions,
        }),
      });
    }
    if (route.request().method() === 'PUT') {
      const body = route.request().postDataJSON();
      settings = { ...settings, ...body };
      opts.onUpdateSettings?.(body);
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ settings }),
      });
    }
    return route.continue();
  });

  await page.route('**/api/v1/notifications/push/subscribe', (route) => {
    const body = route.request().postDataJSON();
    opts.onSubscribePush?.(body);
    const sub = {
      id: 'sub-browser-1',
      endpoint_host: 'fcm.googleapis.com',
      device_label: body.device_label || 'This Browser',
      user_agent: 'Playwright Chromium',
      created_at: new Date().toISOString(),
      updated_at: new Date().toISOString(),
    };
    subscriptions = [sub];
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ subscription: sub }),
    });
  });

  await page.route('**/api/v1/notifications/push/unsubscribe', (route) => {
    subscriptions = [];
    return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ ok: true }) });
  });

  await page.route('**/api/v1/notifications/push/subscriptions/*', (route) => {
    subscriptions = [];
    return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ deleted: 'sub-browser-1' }) });
  });

  await page.route('**/api/v1/notifications/test', (route) => {
    opts.onTestNotification?.();
    const testNotif = {
      id: 'notif-test-1',
      kind: 'notification.test',
      severity: 'info',
      title: 'テスト通知 — Vibe Planet',
      body: '通知機能と Web Push の配信テストです。',
      url: '/#settings/notifications',
      created_at: new Date().toISOString(),
    };
    notifications = [testNotif, ...notifications];
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        ok: true,
        notification: testNotif,
        push_sent: subscriptions.length,
        push_failed: 0,
        push_expired: 0,
      }),
    });
  });
}

test('shows real-time notification toast, unread badge, popover navigation, and mark-all-read', async ({ page }) => {
  let wsRoute: WebSocketRoute | null = null;
  await setupBaseRoutes(page, {
    initialNotifications: [
      {
        id: 'notif-1',
        kind: 'session.completed',
        severity: 'success',
        title: 'セッション完了: Build API',
        body: 'すべてのテストが通過しました',
        session_id: 'sess-deploy',
        url: '/#chat/s/sess-deploy',
        created_at: '2026-12-16T10:00:00Z',
      },
    ],
    onEventsSocket: (ws) => {
      wsRoute = ws;
    },
  });

  await page.goto('/#kanban');
  const bell = page.getByTestId('notification-bell-button');
  await expect(bell).toBeVisible();
  await expect(page.getByTestId('notification-unread-badge')).toHaveText('1');

  // Push a real-time permission request notification over WebSocket
  await expect.poll(() => wsRoute).not.toBeNull();
  wsRoute!.send(
    JSON.stringify({
      type: 'notification.created',
      payload: {
        id: 'notif-2',
        kind: 'permission.requested',
        severity: 'warning',
        title: '権限承認待ち: Deploy Production',
        body: '[bash] kubectl apply -f prod.yaml',
        session_id: 'sess-deploy',
        url: '/#chat/s/sess-deploy',
        created_at: '2026-12-16T10:06:00Z',
      },
    })
  );

  // Toast appears and unread count updates to 2
  const toast = page.getByTestId('notification-toast');
  await expect(toast).toBeVisible();
  await expect(toast).toContainText('権限承認待ち: Deploy Production');
  await expect(page.getByTestId('notification-unread-badge')).toHaveText('2');

  // Open Notification Center popover and click the permission notification
  await bell.click();
  const popover = page.getByTestId('notification-popover');
  await expect(popover).toBeVisible();
  await expect(popover).toContainText('権限承認待ち: Deploy Production');
  await popover.getByText('権限承認待ち: Deploy Production').click();

  // Navigates to the session chat route and decrements unread badge to 1
  await expect(page).toHaveURL(/#chat\/s\/sess-deploy/);
  await expect(page.getByTestId('notification-unread-badge')).toHaveText('1');

  // Reopen popover and click "すべて既読"
  await bell.click();
  await page.getByTestId('notification-mark-all-read').click();
  await expect(page.getByTestId('notification-unread-badge')).toHaveCount(0);
});

test('manages notification preferences, Web Push subscription, and test delivery in Settings', async ({ page }) => {
  let savedSettings: any = null;
  let subscribedPayload: any = null;
  let testTriggered = false;

  // Stub browser PushManager / ServiceWorker / Notification API before page load
  await page.addInitScript(() => {
    const fakeSub = {
      endpoint: 'https://fcm.googleapis.com/fcm/send/playwright-device-token',
      toJSON: () => ({
        endpoint: 'https://fcm.googleapis.com/fcm/send/playwright-device-token',
        keys: {
          p256dh: 'BNcRdreALRFXTkOOUHK1EtK2wtaz5Ry4YfYCA_0QTpQtUbVlUls0VJXg7A8u-Ts1XbjhazAkj7I99e8QcYP7DkM',
          auth: 'tBHItJI5svbpez7KI4CCXg',
        },
      }),
      unsubscribe: async () => true,
    };
    let currentSub: any = null;
    const fakeReg = {
      pushManager: {
        getSubscription: async () => currentSub,
        subscribe: async () => {
          currentSub = fakeSub;
          return fakeSub;
        },
      },
      showNotification: async () => {},
    };
    Object.defineProperty(window, 'PushManager', { value: function PushManager() {}, configurable: true });
    Object.defineProperty(window, 'Notification', {
      value: {
        permission: 'default',
        requestPermission: async () => {
          (window as any).Notification.permission = 'granted';
          return 'granted';
        },
      },
      configurable: true,
    });
    Object.defineProperty(navigator, 'serviceWorker', {
      value: {
        register: async () => fakeReg,
        ready: Promise.resolve(fakeReg),
        getRegistration: async () => fakeReg,
        addEventListener: () => {},
        removeEventListener: () => {},
      },
      configurable: true,
    });
  });

  await setupBaseRoutes(page, {
    onUpdateSettings: (body) => {
      savedSettings = body;
    },
    onSubscribePush: (body) => {
      subscribedPayload = body;
    },
    onTestNotification: () => {
      testTriggered = true;
    },
  });

  await page.goto('/#settings/notifications');
  await expect(page.getByRole('heading', { name: /Web Push/i })).toBeVisible();

  // Enable Web Push on this device
  await page.getByTestId('webpush-enable-button').click();
  await expect.poll(() => subscribedPayload).not.toBeNull();
  expect(subscribedPayload.endpoint).toBe('https://fcm.googleapis.com/fcm/send/playwright-device-token');
  await expect(page.getByText('fcm.googleapis.com')).toBeVisible();

  // Toggle "セッション完了" off and save settings
  const completedSwitch = page.getByRole('switch', { name: 'セッション完了' });
  await expect(completedSwitch).toHaveAttribute('aria-checked', 'true');
  await completedSwitch.click();
  await expect(completedSwitch).toHaveAttribute('aria-checked', 'false');
  await page.getByTestId('save-notification-settings').click();
  await expect.poll(() => savedSettings).not.toBeNull();
  expect(savedSettings.notify_on_completed).toBe(false);

  // Send a test notification
  await page.getByTestId('send-test-notification').click();
  await expect.poll(() => testTriggered).toBe(true);
  await expect(page.getByText(/テスト通知を送信しました/)).toBeVisible();
});

test('waits for Service Worker activation before subscribing to Web Push', async ({ page }) => {
  let subscribedPayload: any = null;

  // Simulate first-time SW registration where register() resolves while SW is still installing
  await page.addInitScript(() => {
    const fakeSub = {
      endpoint: 'https://fcm.googleapis.com/fcm/send/activated-sw-token',
      toJSON: () => ({
        endpoint: 'https://fcm.googleapis.com/fcm/send/activated-sw-token',
        keys: {
          p256dh: 'BNcRdreALRFXTkOOUHK1EtK2wtaz5Ry4YfYCA_0QTpQtUbVlUls0VJXg7A8u-Ts1XbjhazAkj7I99e8QcYP7DkM',
          auth: 'tBHItJI5svbpez7KI4CCXg',
        },
      }),
      unsubscribe: async () => true,
    };

    const listeners = new Set<() => void>();
    const fakeWorker: any = {
      state: 'installing',
      addEventListener: (type: string, fn: () => void) => {
        if (type === 'statechange') listeners.add(fn);
      },
      removeEventListener: (type: string, fn: () => void) => {
        if (type === 'statechange') listeners.delete(fn);
      },
    };
    const emitState = (next: string) => {
      fakeWorker.state = next;
      for (const fn of Array.from(listeners)) fn();
    };

    let resolveReady!: (reg: any) => void;
    const readyPromise = new Promise((resolve) => {
      resolveReady = resolve;
    });

    let currentSub: any = null;
    const fakeReg: any = {
      installing: fakeWorker,
      waiting: null,
      active: null,
      pushManager: {
        getSubscription: async () => currentSub,
        subscribe: async () => {
          if (!fakeReg.active || fakeReg.active.state !== 'activated') {
            throw new DOMException(
              "Failed to execute 'subscribe' on 'PushManager': Subscription failed - no active Service Worker",
              'AbortError'
            );
          }
          currentSub = fakeSub;
          return fakeSub;
        },
      },
      showNotification: async () => {},
    };

    Object.defineProperty(window, 'PushManager', { value: function PushManager() {}, configurable: true });
    Object.defineProperty(window, 'Notification', {
      value: {
        permission: 'default',
        requestPermission: async () => {
          (window as any).Notification.permission = 'granted';
          return 'granted';
        },
      },
      configurable: true,
    });
    Object.defineProperty(navigator, 'serviceWorker', {
      value: {
        register: async () => {
          setTimeout(() => emitState('installed'), 40);
          setTimeout(() => {
            fakeReg.installing = null;
            fakeReg.active = fakeWorker;
            emitState('activating');
          }, 80);
          setTimeout(() => {
            emitState('activated');
            resolveReady(fakeReg);
          }, 120);
          return fakeReg;
        },
        ready: readyPromise,
        getRegistration: async () => fakeReg,
        addEventListener: () => {},
        removeEventListener: () => {},
      },
      configurable: true,
    });
  });

  await setupBaseRoutes(page, {
    onSubscribePush: (body) => {
      subscribedPayload = body;
    },
  });

  await page.goto('/#settings/notifications');
  await expect(page.getByRole('heading', { name: /Web Push/i })).toBeVisible();

  await page.getByTestId('webpush-enable-button').click();
  await expect.poll(() => subscribedPayload).not.toBeNull();
  expect(subscribedPayload.endpoint).toBe('https://fcm.googleapis.com/fcm/send/activated-sw-token');
  await expect(page.getByText('この端末で Web Push 通知を有効化しました')).toBeVisible();
});

test('reports clear error when Service Worker becomes redundant before activating', async ({ page }) => {
  await page.addInitScript(() => {
    const listeners = new Set<() => void>();
    const fakeWorker: any = {
      state: 'installing',
      addEventListener: (type: string, fn: () => void) => {
        if (type === 'statechange') listeners.add(fn);
      },
      removeEventListener: (type: string, fn: () => void) => {
        if (type === 'statechange') listeners.delete(fn);
      },
    };
    const fakeReg: any = {
      installing: fakeWorker,
      waiting: null,
      active: null,
      pushManager: {
        getSubscription: async () => null,
        subscribe: async () => {
          throw new DOMException(
            "Failed to execute 'subscribe' on 'PushManager': Subscription failed - no active Service Worker",
            'AbortError'
          );
        },
      },
    };

    Object.defineProperty(window, 'PushManager', { value: function PushManager() {}, configurable: true });
    Object.defineProperty(window, 'Notification', {
      value: {
        permission: 'granted',
        requestPermission: async () => 'granted',
      },
      configurable: true,
    });
    Object.defineProperty(navigator, 'serviceWorker', {
      value: {
        register: async () => {
          setTimeout(() => {
            fakeReg.installing = null;
            fakeWorker.state = 'redundant';
            for (const fn of Array.from(listeners)) fn();
          }, 40);
          return fakeReg;
        },
        ready: new Promise(() => {}),
        getRegistration: async () => fakeReg,
        addEventListener: () => {},
        removeEventListener: () => {},
      },
      configurable: true,
    });
  });

  await setupBaseRoutes(page);
  await page.goto('/#settings/notifications');
  await expect(page.getByRole('heading', { name: /Web Push/i })).toBeVisible();

  await page.getByTestId('webpush-enable-button').click();
  await expect(page.getByText(/Service Worker の有効化に失敗しました/)).toBeVisible();
});

// @owasp OWASP-A05-05, ASVS-V01-06
test('safely escapes XSS payloads and blocks javascript: URLs in notifications', async ({ page }) => {
  await setupBaseRoutes(page, {
    initialNotifications: [
      {
        id: 'notif-xss',
        kind: 'session.failed',
        severity: 'error',
        title: '<img src=x onerror="window.__notifXSS=true">',
        body: '<script>window.__notifXSS=true</script> Dangerous payload',
        url: 'javascript:window.__notifXSS=true',
        created_at: '2026-12-16T10:10:00Z',
      },
    ],
  });

  await page.goto('/#kanban');
  await page.getByTestId('notification-bell-button').click();
  const popover = page.getByTestId('notification-popover');
  await expect(popover).toBeVisible();
  await expect(popover).toContainText('<img src=x onerror="window.__notifXSS=true">');

  await popover.getByText('<img src=x onerror="window.__notifXSS=true">').click();
  const xssTriggered = await page.evaluate(() => Boolean((window as any).__notifXSS));
  expect(xssTriggered).toBe(false);
});
