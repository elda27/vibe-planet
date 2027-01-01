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
    sessions?: any[];
    localSessions?: any[];
    projects?: any[];
    tasks?: any[];
    workspaces?: any[];
    onEventsSocket?: (ws: WebSocketRoute) => void;
    onUpdateSettings?: (body: any) => void;
    onSubscribePush?: (body: any) => void;
    onTestNotification?: () => void;
    onReadByTarget?: (body: any) => void;
  } = {}
) {
  let notifications = [...(opts.initialNotifications || [])];
  const sessions = opts.sessions || mockSessions;
  const localSessions = opts.localSessions || [];
  const projects = opts.projects || [];
  const tasks = opts.tasks || [];
  const workspaces = opts.workspaces || [];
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
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects }) })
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
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces }) })
  );
  await page.route('**/api/v1/tasks', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks }) })
  );
  await page.route('**/api/v1/tasks/*/attempts', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ attempts: [] }) })
  );
  await page.route('**/api/v1/tasks/*/hook-runs', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ runs: [] }) })
  );
  await page.route('**/api/v1/kanban/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/sessions', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions }) })
  );
  await page.route('**/api/v1/sessions/*/events**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ events: [] }) })
  );
  await page.route('**/api/v1/local-history**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: localSessions, agents_queried: 1, errors: [] }) })
  );
  await page.route('**/api/v1/agents/*/local-history/session**', (route) => {
    const url = new URL(route.request().url());
    const sid = url.searchParams.get('session_id') || '';
    const match = localSessions.find((ls) => ls.id === sid || ls.external_session_id === sid);
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        session: match || { id: sid, external_session_id: sid, agent_id: 'agent-1', provider: 'claude', title: 'Local Session' },
        events: [],
        version: 'v1',
      }),
    });
  });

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

  await page.route('**/api/v1/notifications/read-by-target', (route) => {
    const body = route.request().postDataJSON() || {};
    opts.onReadByTarget?.(body);
    const sessionIds = new Set<string>([
      ...(body.session_id ? [String(body.session_id)] : []),
      ...(Array.isArray(body.session_ids) ? body.session_ids.map(String) : []),
    ]);
    const taskIds = new Set<string>([
      ...(body.task_id ? [String(body.task_id)] : []),
      ...(Array.isArray(body.task_ids) ? body.task_ids.map(String) : []),
    ]);
    const now = new Date().toISOString();
    const markedIds: string[] = [];
    notifications = notifications.map((n) => {
      if (n.read_at) return n;
      const matchesSession = Boolean(n.session_id && sessionIds.has(n.session_id));
      const matchesTask = Boolean(n.task_id && taskIds.has(n.task_id));
      if (matchesSession || matchesTask) {
        markedIds.push(n.id);
        return { ...n, read_at: now };
      }
      return n;
    });
    const unreadCount = notifications.filter((n) => !n.read_at).length;
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ marked_ids: markedIds, updated: markedIds.length, unread_count: unreadCount }),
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
        session_id: 'sess-build',
        url: '/#chat/s/sess-build',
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

test('decrements notification badge when opening unread sessions via Chat History Drawer or Command Palette', async ({ page }) => {
  const readTargetCalls: any[] = [];
  await setupBaseRoutes(page, {
    sessions: [
      {
        id: 'sess-alpha',
        agent_id: 'agent-1',
        provider: 'claude',
        title: 'Alpha Task',
        status: 'completed',
        prompt: 'build alpha',
        created_at: '2026-12-16T10:00:00Z',
        updated_at: '2026-12-16T10:05:00Z',
      },
      {
        id: 'sess-beta',
        agent_id: 'agent-1',
        provider: 'claude',
        title: 'Beta Failure',
        status: 'failed',
        prompt: 'run beta',
        created_at: '2026-12-16T10:01:00Z',
        updated_at: '2026-12-16T10:06:00Z',
      },
    ],
    initialNotifications: [
      {
        id: 'notif-alpha-done',
        kind: 'session.completed',
        severity: 'success',
        title: 'セッション完了: Alpha Task',
        body: '完了しました',
        session_id: 'sess-alpha',
        url: '/#chat/s/sess-alpha',
        created_at: '2026-12-16T10:05:00Z',
      },
      {
        id: 'notif-alpha-perm',
        kind: 'permission.requested',
        severity: 'warning',
        title: '権限承認待ち: Alpha Task',
        body: '承認待ち',
        session_id: 'sess-alpha',
        url: '/#chat/s/sess-alpha',
        created_at: '2026-12-16T10:04:00Z',
      },
      {
        id: 'notif-beta-fail',
        kind: 'session.failed',
        severity: 'error',
        title: 'セッション失敗: Beta Failure',
        body: 'エラーが発生しました',
        session_id: 'sess-beta',
        url: '/#chat/s/sess-beta',
        created_at: '2026-12-16T10:06:00Z',
      },
    ],
    onReadByTarget: (body) => readTargetCalls.push(body),
  });

  await page.goto('/#kanban');
  await expect(page.getByTestId('notification-unread-badge')).toHaveText('3');

  // Open Chat History Drawer (NOT the Notification Center) and click Alpha Task
  await page.getByTitle('会話履歴を開く').click();
  await page.getByText('Alpha Task').first().click();

  await expect(page).toHaveURL(/#chat\/s\/sess-alpha/);
  await expect(page.getByTestId('notification-unread-badge')).toHaveText('1');
  await expect.poll(() => readTargetCalls.some((c) => Array.isArray(c.session_ids) && c.session_ids.includes('sess-alpha'))).toBe(true);

  // Open Command Palette and select Beta Failure
  await page.getByTitle('Command Palette (⌘K)').click();
  const palette = page.getByRole('dialog', { name: 'Command Palette' });
  await expect(palette).toBeVisible();
  await palette.getByPlaceholder('Jump to view, task, or command...').fill('Beta Failure');
  await palette.getByText('Beta Failure').click();

  await expect(page).toHaveURL(/#chat\/s\/sess-beta/);
  await expect(page.getByTestId('notification-unread-badge')).toHaveCount(0);
  await expect.poll(() => readTargetCalls.some((c) => Array.isArray(c.session_ids) && c.session_ids.includes('sess-beta'))).toBe(true);
});

test('decrements notification badge when opening a linked local history session directly', async ({ page }) => {
  const readTargetCalls: any[] = [];
  await setupBaseRoutes(page, {
    sessions: [
      {
        id: 'sess-linked',
        agent_id: 'agent-1',
        external_session_id: 'ext-shared-1',
        provider: 'claude',
        title: 'Linked Conversation',
        status: 'completed',
        prompt: 'hello',
        created_at: '2026-12-16T10:00:00Z',
        updated_at: '2026-12-16T10:05:00Z',
      },
    ],
    localSessions: [
      {
        id: 'ext-shared-1',
        external_session_id: 'ext-shared-1',
        agent_id: 'agent-1',
        provider: 'claude',
        title: 'Linked Conversation',
        updated_at: '2026-12-16T10:05:00Z',
      },
    ],
    initialNotifications: [
      {
        id: 'notif-linked-1',
        kind: 'session.completed',
        severity: 'success',
        title: 'セッション完了: Linked Conversation',
        body: '完了しました',
        session_id: 'sess-linked',
        url: '/#chat/s/sess-linked',
        created_at: '2026-12-16T10:05:00Z',
      },
    ],
    onReadByTarget: (body) => readTargetCalls.push(body),
  });

  // Navigate directly to the local history route (not the notification URL /#chat/s/sess-linked)
  await page.goto('/#chat/l/agent-1/ext-shared-1');
  await expect(page.getByTestId('notification-unread-badge')).toHaveCount(0);
  await expect.poll(() => readTargetCalls.some((c) => Array.isArray(c.session_ids) && c.session_ids.includes('sess-linked'))).toBe(true);
});

test('decrements notification badge when opening a Kanban task modal with unread notifications', async ({ page }) => {
  const readTargetCalls: any[] = [];
  await setupBaseRoutes(page, {
    projects: [
      {
        id: 'proj-1',
        name: 'vibe-planet',
        repo_path: '/home/dev/workspace',
        repo_url: '',
        agent_id: 'agent-1',
        default_provider: 'claude',
        created_at: '2026-01-01T00:00:00Z',
      },
    ],
    tasks: [
      {
        id: 'task-release',
        project_id: 'proj-1',
        title: 'Release v2',
        description: 'Ship release',
        status: 'in_progress',
        priority: 'high',
        target_provider: 'claude',
        active_session_id: 'sess-release',
        labels: [],
        position: 0,
        created_at: '2026-12-16T10:00:00Z',
        updated_at: '2026-12-16T10:05:00Z',
      },
    ],
    initialNotifications: [
      {
        id: 'notif-task-1',
        kind: 'session.completed',
        severity: 'success',
        title: 'セッション完了: Release v2',
        body: '完了しました',
        session_id: 'sess-release',
        task_id: 'task-release',
        url: '/#chat/s/sess-release',
        created_at: '2026-12-16T10:05:00Z',
      },
      {
        id: 'notif-unrelated',
        kind: 'session.failed',
        severity: 'error',
        title: 'セッション失敗: Other',
        body: '失敗しました',
        session_id: 'sess-other',
        url: '/#chat/s/sess-other',
        created_at: '2026-12-16T10:06:00Z',
      },
    ],
    onReadByTarget: (body) => readTargetCalls.push(body),
  });

  await page.goto('/#kanban');
  await expect(page.getByTestId('notification-unread-badge')).toHaveText('2');

  // Open the Kanban task detail modal directly from the board
  await page.getByText('Release v2').click();
  await expect(page.getByTestId('notification-unread-badge')).toHaveText('1');
  await expect
    .poll(() =>
      readTargetCalls.some(
        (c) =>
          (Array.isArray(c.task_ids) && c.task_ids.includes('task-release')) ||
          (Array.isArray(c.session_ids) && c.session_ids.includes('sess-release'))
      )
    )
    .toBe(true);
});

test('auto-marks real-time notification read when already viewing the session and syncs notification.read_batch', async ({ page }) => {
  let wsRoute: WebSocketRoute | null = null;
  const readTargetCalls: any[] = [];
  await setupBaseRoutes(page, {
    initialNotifications: [],
    onEventsSocket: (ws) => {
      wsRoute = ws;
    },
    onReadByTarget: (body) => readTargetCalls.push(body),
  });

  // Start directly inside sess-deploy
  await page.goto('/#chat/s/sess-deploy');
  await expect.poll(() => wsRoute).not.toBeNull();
  await expect(page.getByTestId('notification-unread-badge')).toHaveCount(0);

  // Notification arrives for the session currently being viewed -> auto-marked read, badge stays 0, no toast
  wsRoute!.send(
    JSON.stringify({
      type: 'notification.created',
      payload: {
        id: 'notif-live-same',
        kind: 'session.completed',
        severity: 'success',
        title: 'セッション完了: Deploy Production',
        body: '完了しました',
        session_id: 'sess-deploy',
        url: '/#chat/s/sess-deploy',
        created_at: '2026-12-16T10:10:00Z',
      },
    })
  );

  await expect.poll(() => readTargetCalls.some((c) => Array.isArray(c.session_ids) && c.session_ids.includes('sess-deploy'))).toBe(true);
  await expect(page.getByTestId('notification-unread-badge')).toHaveCount(0);
  await expect(page.getByTestId('notification-toast')).toHaveCount(0);

  // Notification arrives for another session -> badge becomes 1 and toast appears
  wsRoute!.send(
    JSON.stringify({
      type: 'notification.created',
      payload: {
        id: 'notif-live-other',
        kind: 'session.failed',
        severity: 'error',
        title: 'セッション失敗: Other Session',
        body: '失敗しました',
        session_id: 'sess-other',
        url: '/#chat/s/sess-other',
        created_at: '2026-12-16T10:11:00Z',
      },
    })
  );
  await expect(page.getByTestId('notification-unread-badge')).toHaveText('1');
  await expect(page.getByTestId('notification-toast')).toBeVisible();

  // Another tab views sess-other -> server broadcasts notification.read_batch -> badge drops to 0 and toast clears
  wsRoute!.send(
    JSON.stringify({
      type: 'notification.read_batch',
      payload: {
        ids: ['notif-live-other'],
        unread_count: 0,
      },
    })
  );
  await expect(page.getByTestId('notification-unread-badge')).toHaveCount(0);
  await expect(page.getByTestId('notification-toast')).toHaveCount(0);
});

test('marks unread session notifications read when clicking "すべて既読" in Chat History Drawer', async ({ page }) => {
  const readTargetCalls: any[] = [];
  await page.addInitScript(() => {
    window.localStorage.setItem(
      'vp_chat_unread_sessions:user-1',
      JSON.stringify({
        'sess-alpha': {
          sessionId: 'sess-alpha',
          status: 'completed',
          completedAt: '2026-12-16T10:05:00Z',
          agentId: 'agent-1',
        },
      })
    );
  });

  await setupBaseRoutes(page, {
    sessions: [
      {
        id: 'sess-alpha',
        agent_id: 'agent-1',
        provider: 'claude',
        title: 'Alpha Task',
        status: 'completed',
        prompt: 'build alpha',
        created_at: '2026-12-16T10:00:00Z',
        updated_at: '2026-12-16T10:05:00Z',
      },
    ],
    initialNotifications: [
      {
        id: 'notif-alpha',
        kind: 'session.completed',
        severity: 'success',
        title: 'セッション完了: Alpha Task',
        body: '完了しました',
        session_id: 'sess-alpha',
        url: '/#chat/s/sess-alpha',
        created_at: '2026-12-16T10:05:00Z',
      },
      {
        id: 'notif-test',
        kind: 'notification.test',
        severity: 'info',
        title: 'テスト通知',
        body: 'テスト',
        url: '/#settings/notifications',
        created_at: '2026-12-16T10:06:00Z',
      },
    ],
    onReadByTarget: (body) => readTargetCalls.push(body),
  });

  await page.goto('/#chat');
  await expect(page.getByTestId('notification-unread-badge')).toHaveText('2');

  await page.getByTitle('未読マークをすべて既読にする').click();

  await expect(page.getByTestId('notification-unread-badge')).toHaveText('1');
  await expect.poll(() => readTargetCalls.some((c) => Array.isArray(c.session_ids) && c.session_ids.includes('sess-alpha'))).toBe(true);
});

test('displays provider/model metadata and allows expanding long notification detail without navigating away', async ({ page }) => {
  const longBody =
    '通知詳細の抽出ロジックを改善し、セッション完了時に agy session completed cleanly ではなく最新ターンの最終回答サマリーと実行結果を表示するようにしました。さらにマークダウン記号の整形、vp-workspace-actions 制御ブロックの除外、ユニットテストおよび E2E テストの追加も完了しています。';

  await setupBaseRoutes(page, {
    initialNotifications: [
      {
        id: 'notif-rich-1',
        kind: 'session.completed',
        severity: 'success',
        title: 'セッション完了: 通知詳細の改善',
        body: longBody,
        session_id: 'sess-rich-1',
        url: '/#chat/s/sess-rich-1',
        metadata: {
          provider: 'agy',
          model: 'gemini-4-neon',
        },
        created_at: '2026-12-16T10:15:00Z',
      },
    ],
  });

  await page.goto('/#kanban');
  await page.getByTestId('notification-bell-button').click();

  const popover = page.getByTestId('notification-popover');
  await expect(popover).toBeVisible();
  await expect(popover).toContainText('agy');
  await expect(popover).toContainText('gemini-4-neon');

  const bodyEl = popover.getByTestId('notification-body-notif-rich-1');
  await expect(bodyEl).toHaveClass(/line-clamp-3/);

  // Expand full detail without closing popover or navigating
  const toggleBtn = popover.getByTestId('notification-expand-notif-rich-1');
  await expect(toggleBtn).toBeVisible();
  await toggleBtn.click();
  await expect(page).toHaveURL(/#kanban/);
  await expect(bodyEl).not.toHaveClass(/line-clamp-3/);
  await expect(bodyEl).toContainText('ユニットテストおよび E2E テストの追加も完了しています。');

  // Collapse back
  await toggleBtn.click();
  await expect(bodyEl).toHaveClass(/line-clamp-3/);
});

test('renders notification toast at the top of the screen below the app bar on desktop and mobile', async ({ page }) => {
  let wsRoute: WebSocketRoute | null = null;
  await setupBaseRoutes(page, {
    onEventsSocket: (ws) => {
      wsRoute = ws;
    },
  });

  const settingsLoaded = page.waitForResponse(
    (res) => res.url().includes('/api/v1/notifications/settings') && res.request().method() === 'GET'
  );
  await page.setViewportSize({ width: 1280, height: 720 });
  await page.goto('/#kanban');
  await settingsLoaded;
  await expect(page.getByTestId('notification-bell-button')).toBeVisible();
  await expect.poll(() => wsRoute).not.toBeNull();

  wsRoute!.send(
    JSON.stringify({
      type: 'notification.created',
      payload: {
        id: 'notif-top-1',
        kind: 'session.completed',
        severity: 'success',
        title: 'セッション完了: Top Toast Check',
        body: '画面上部に表示されることを確認します',
        session_id: 'sess-top-1',
        url: '/#chat/s/sess-top-1',
        created_at: '2026-12-16T10:20:00Z',
      },
    })
  );

  const toast = page.getByTestId('notification-toast');
  await expect(toast).toBeVisible();

  const headerBox = await page.locator('header').boundingBox();
  const desktopToastBox = await toast.boundingBox();
  expect(headerBox).not.toBeNull();
  expect(desktopToastBox).not.toBeNull();
  // Positioned near the top of the viewport, cleanly below the header bar
  expect(desktopToastBox!.y).toBeGreaterThanOrEqual(headerBox!.y + headerBox!.height);
  expect(desktopToastBox!.y).toBeLessThan(720 / 3);
  // Horizontally centered so it does not collide with the right-aligned Notification Center popover
  const desktopCenterX = desktopToastBox!.x + desktopToastBox!.width / 2;
  expect(Math.abs(desktopCenterX - 1280 / 2)).toBeLessThanOrEqual(4);

  // Also verify mobile viewport keeps the toast at the top and within screen bounds
  await page.setViewportSize({ width: 390, height: 844 });
  const mobileToastBox = await toast.boundingBox();
  expect(mobileToastBox).not.toBeNull();
  expect(mobileToastBox!.y).toBeGreaterThanOrEqual(headerBox!.y + headerBox!.height);
  expect(mobileToastBox!.y).toBeLessThan(844 / 3);
  expect(mobileToastBox!.x).toBeGreaterThanOrEqual(0);
  expect(mobileToastBox!.x + mobileToastBox!.width).toBeLessThanOrEqual(390);
  const mobileCenterX = mobileToastBox!.x + mobileToastBox!.width / 2;
  expect(Math.abs(mobileCenterX - 390 / 2)).toBeLessThanOrEqual(4);

  // Settings description also reflects top placement
  await page.goto('/#settings/notifications');
  await expect(page.getByText('画面を開いているときに画面上部に通知バナーを表示します。')).toBeVisible();
});

test('excludes automated sessions (scheduled tasks, autopilot, hooks) from notifications and displays exclusion notice', async ({ page }) => {
  let wsRoute: WebSocketRoute | null = null;
  await setupBaseRoutes(page, {
    sessions: [
      {
        id: 'sess-sched-1',
        agent_id: 'agent-1',
        provider: 'claude',
        title: '[Schedule: Nightly] repo',
        session_role: 'workspace_schedule',
        status: 'completed',
        prompt: 'nightly check',
        created_at: '2026-12-16T10:00:00Z',
        updated_at: '2026-12-16T10:05:00Z',
      },
      {
        id: 'sess-user-1',
        agent_id: 'agent-1',
        provider: 'claude',
        title: 'User Question',
        session_role: '',
        status: 'completed',
        prompt: 'help me debug',
        created_at: '2026-12-16T10:01:00Z',
        updated_at: '2026-12-16T10:06:00Z',
      },
    ],
    initialNotifications: [
      {
        id: 'notif-sched-legacy',
        kind: 'session.completed',
        severity: 'success',
        title: 'セッション完了: [Schedule: Nightly] repo',
        body: '定期実行が完了しました',
        session_id: 'sess-sched-1',
        url: '/#workspace/kw-1/s/sess-sched-1',
        metadata: { session_role: 'workspace_schedule' },
        created_at: '2026-12-16T10:05:00Z',
      },
    ],
    onEventsSocket: (ws) => {
      wsRoute = ws;
    },
  });

  await page.goto('/#kanban');
  const bell = page.getByTestId('notification-bell-button');
  await expect(bell).toBeVisible();
  // Automated scheduled task notification must be filtered out (badge stays hidden)
  await expect(page.getByTestId('notification-unread-badge')).toHaveCount(0);

  // Empty state explains that automated sessions are excluded
  await bell.click();
  const popover = page.getByTestId('notification-popover');
  await expect(popover).toBeVisible();
  await expect(popover).toContainText('通知はまだありません');
  await expect(popover).toContainText('定期実行などの自動セッションは対象外');
  await expect(popover).not.toContainText('[Schedule: Nightly]');
  await bell.click();

  // Real-time automated notifications over WS (scheduled, autopilot, hook) must also be ignored
  await expect.poll(() => wsRoute).not.toBeNull();
  for (const [id, role, title] of [
    ['notif-ws-sched', 'workspace_schedule', '[Schedule: Hourly] check'],
    ['notif-ws-auto', 'workspace_auto', '[Auto] background sync'],
    ['notif-ws-hook', 'kanban_hook', '[Auto Review] PR #12'],
  ] as const) {
    wsRoute!.send(
      JSON.stringify({
        type: 'notification.created',
        payload: {
          id,
          kind: 'session.completed',
          severity: 'success',
          title: `セッション完了: ${title}`,
          body: 'automated output',
          session_id: `sess-${id}`,
          url: `/#chat/s/sess-${id}`,
          metadata: { session_role: role },
          created_at: '2026-12-16T10:10:00Z',
        },
      })
    );
  }
  await expect(page.getByTestId('notification-unread-badge')).toHaveCount(0);
  await expect(page.getByTestId('notification-toast')).toHaveCount(0);

  // A user-initiated session notification still arrives normally with badge and toast
  wsRoute!.send(
    JSON.stringify({
      type: 'notification.created',
      payload: {
        id: 'notif-user-live',
        kind: 'session.completed',
        severity: 'success',
        title: 'セッション完了: User Question',
        body: '原因を特定しました',
        session_id: 'sess-user-1',
        url: '/#chat/s/sess-user-1',
        metadata: { provider: 'claude' },
        created_at: '2026-12-16T10:11:00Z',
      },
    })
  );
  await expect(page.getByTestId('notification-unread-badge')).toHaveText('1');
  await expect(page.getByTestId('notification-toast')).toContainText('セッション完了: User Question');

  // Notification settings page clearly notes exclusion of automated sessions
  await page.goto('/#settings/notifications');
  await expect(page.getByText(/定期実行・自律実行・Kanban Hook などの自動セッションは通知されません/)).toBeVisible();
});
