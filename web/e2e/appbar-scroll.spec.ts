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

const mockAgents = Array.from({ length: 10 }, (_, idx) => ({
  id: `agent-${idx + 1}`,
  name: `devbox-${idx + 1}`,
  hostname: `devbox-${idx + 1}`,
  os: 'linux',
  arch: 'amd64',
  version: '1.0.0',
  providers: ['shell', 'agy', 'claude', 'codex'],
  allowed_roots: ['/home/dev/workspace'],
  status: 'online',
  connection_mode: 'mtls',
  created_at: '2026-01-01T00:00:00Z',
}));

function makeConversationEvents(count: number) {
  const events: any[] = [];
  for (let i = 0; i < count; i++) {
    events.push({
      id: i * 2 + 1,
      seq: i * 2 + 1,
      kind: 'user_prompt',
      payload: { text: `User message #${i + 1}: Please explain step ${i + 1} in detail.` },
      created_at: new Date(Date.now() - (count - i) * 60_000).toISOString(),
    });
    events.push({
      id: i * 2 + 2,
      seq: i * 2 + 2,
      kind: 'assistant_message',
      payload: {
        text: `Assistant reply #${i + 1}: Here is a detailed explanation covering layout, scrolling, and state handling for step ${i + 1}.\n\n- Detail A for item ${i + 1}\n- Detail B for item ${i + 1}`,
      },
      created_at: new Date(Date.now() - (count - i) * 60_000 + 10_000).toISOString(),
    });
  }
  return events;
}

async function setupRoutes(page: Page, messagePairs = 12) {
  const session = {
    id: 'sess-scroll-1',
    agent_id: 'agent-1',
    provider: 'agy',
    model: 'gemini-4-neon-high',
    title: 'Long Scrollable Chat',
    status: 'completed',
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:10:00Z',
  };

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
  let socket: WebSocketRoute;
  await page.routeWebSocket('**/api/v1/ws**', (connection) => { socket = connection; });
  await page.route('**/api/v1/projects', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: [] }) })
  );
  await page.route('**/api/v1/agents', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ agents: mockAgents, releases: [] }),
    })
  );
  await page.route('**/api/v1/agents/*/models**', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        provider: 'agy',
        models: [{ id: 'gemini-4-neon-high', name: 'Gemini 4 Neon (High)', is_default: true }],
        source: 'live',
      }),
    })
  );
  await page.route('**/api/v1/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/tasks', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: [] }) })
  );
  await page.route('**/api/v1/local-history**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [], errors: [] }) })
  );
  await page.route('**/api/v1/sessions', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [session] }) })
  );
  await page.route('**/api/v1/sessions/sess-scroll-1/events**', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ events: makeConversationEvents(messagePairs) }),
    })
  );
  return {
    session,
    emit(type: string, payload: object) {
      socket.send(JSON.stringify({ type, payload: { session_id: session.id, ...payload } }));
    },
  };
}

/**
 * Installs a MutationObserver on <header> to record every visible <-> hidden state flip.
 */
async function startHeaderObserver(page: Page) {
  await page.evaluate(() => {
    const header = document.querySelector('header');
    if (!header) throw new Error('header not found');
    const isHidden = () => header.className.includes('-translate-y-full');
    const transitions: boolean[] = [isHidden()];
    const observer = new MutationObserver(() => {
      const hidden = isHidden();
      if (transitions[transitions.length - 1] !== hidden) {
        transitions.push(hidden);
      }
    });
    observer.observe(header, { attributes: true, attributeFilter: ['class'] });
    (window as any).__headerTransitions = transitions;
    (window as any).__headerObserver = observer;
  });
}

async function getHeaderTransitions(page: Page): Promise<boolean[]> {
  return page.evaluate(() => {
    (window as any).__headerObserver?.disconnect();
    return (window as any).__headerTransitions as boolean[];
  });
}

test.describe('Conversation layout on reload', () => {
  for (const source of ['managed', 'local'] as const) {
    test(`${source} keeps the heading and controls in place while a running chat loads`, async ({ page }) => {
      await page.setViewportSize({ width: 390, height: 790 });
      const { session, emit } = await setupRoutes(page, 8);
      const active = {
        ...session, external_session_id: 'ext-1', provider: 'codex', model: 'gpt-5.4', status: 'running',
      };
      const local = { ...active, id: 'local-session-1', agent_name: 'devbox-1', cwd: '/workspace/project' };
      const url = source === 'local' ? '/#chat/l/agent-1/local-session-1' : '/#chat/s/sess-scroll-1';
      // Hold back the two history requests so the browser paints each loading phase.
      let reloading = false;
      let releaseSession!: () => void;
      let releaseHistory!: () => void;
      const sessionReady = new Promise<void>((resolve) => { releaseSession = resolve; });
      const historyReady = new Promise<void>((resolve) => { releaseHistory = resolve; });
      await page.route('**/api/v1/sessions', async (route) => {
        if (reloading) await sessionReady;
        return route.fulfill({ json: { sessions: [active] } });
      });
      await page.route('**/api/v1/local-history**', async (route) => {
        if (reloading) await historyReady;
        const sessions = Array.from({ length: 12 }, (_, i) =>
          i === 0 ? local : { ...local, id: 'local-' + i, external_session_id: 'other-' + i, title: 'Other ' + i }
        );
        return route.fulfill({ json: { sessions } });
      });
      await page.route('**/api/v1/agents/*/local-history/session**', async (route) => {
        if (reloading) await sessionReady;
        return route.fulfill({ json: { session: local, events: makeConversationEvents(8) } });
      });
      await page.route('**/api/v1/agents/*/models**', (route) =>
        route.fulfill({ json: { provider: 'codex', models: [{ id: 'gpt-5.4', name: 'GPT-5.4', supported_efforts: ['high'] }] } })
      );
      const chat = page.locator('section');
      const title = chat.getByText(active.title, { exact: true });
      await page.goto(url);
      await expect(title).toBeInViewport();
      reloading = true;
      await page.reload();

      const back = chat.getByRole('button', { name: '戻る' });
      const composer = chat.getByRole('textbox');
      const nav = page.getByRole('navigation');
      await expect(composer).toBeVisible();
      const navStart = (await nav.boundingBox())!.x;
      const composerStart = (await composer.boundingBox())!.y;
      const backStart = await back.boundingBox();
      expect.soft(await chat.getByText(local.id, { exact: true }).count()).toBe(0);
      releaseSession();
      await expect(chat.getByText(active.title, { exact: true })).toBeInViewport();
      await expect(chat.getByText('処理中', { exact: true })).toBeInViewport();
      await expect(page.getByRole('button', { name: 'Model', exact: true })).toContainText('GPT-5.4');
      expect.soft((await nav.boundingBox())!.x).toBe(navStart);
      releaseHistory();
      await expect(page.getByTitle('会話履歴を開く')).toContainText('13');
      const titleBox = await title.boundingBox();
      // Compare the rendered bars, including the icons, while only the message text changes.
      const timeline = chat.locator('div.flex-1.overflow-y-auto').first();
      const clip = { x: 0, y: 0, width: 390, height: (await timeline.boundingBox())!.y };
      const bars = await page.screenshot({ clip });
      emit('session.event', { id: 17, kind: 'assistant_message', payload: { text: 'Still running' } });
      await expect(chat.getByText('Still running')).toBeInViewport();
      expect.soft((await page.screenshot({ clip })).equals(bars), 'The top bars must stay still').toBe(true);
      expect.soft(await title.boundingBox()).toEqual(titleBox);
      expect.soft(await back.boundingBox()).toEqual(backStart);
      expect.soft((await nav.boundingBox())!.x).toBe(navStart);
      expect.soft((await composer.boundingBox())!.y).toBe(composerStart);
    });
  }
});

test.describe('Conversation title stability on send', () => {
  for (const source of ['managed', 'local'] as const) {
    test(`${source} title and timeline stay in place through processing and approval`, async ({ page }) => {
      await page.setViewportSize({ width: 390, height: 700 });
      const { session, emit } = await setupRoutes(page, 4);
      const active = { ...session, work_dir: '/repo', external_session_id: 'ext-1' };
      const local = { ...active, id: 'local-1', agent_name: 'devbox-1', cwd: active.work_dir };
      let sent = false;
      await page.route('**/api/v1/sessions', (route) => {
        if (route.request().method() === 'POST') {
          sent = true;
          active.status = 'running';
          return route.fulfill({ json: active });
        }
        return route.fulfill({ json: { sessions: source === 'local' && !sent ? [] : [active] } });
      });
      await page.route('**/api/v1/sessions/*/prompt', (route) => {
        active.status = 'running';
        return route.fulfill({ json: { ok: true } });
      });
      if (source === 'local') {
        await page.route('**/api/v1/local-history**', (route) => route.fulfill({ json: { sessions: [local] } }));
        await page.route('**/api/v1/agents/*/local-history/session**', (route) =>
          route.fulfill({ json: { session: local, events: makeConversationEvents(4) } })
        );
      }
      await page.goto(source === 'local' ? '/#chat/l/agent-1/local-1' : '/#chat/s/sess-scroll-1');
      const chat = page.locator('section');
      const title = chat.getByText(session.title, { exact: true });
      const timeline = chat.locator('div.flex-1.overflow-y-auto').first();
      await expect(chat.getByText('Assistant reply #4')).toBeVisible();
      const before = await title.boundingBox();
      const top = (await timeline.boundingBox())!.y;
      const shell = page.getByRole('navigation').getByRole('button', { name: 'Shell' });
      const shellPosition = await shell.boundingBox();
      await startHeaderObserver(page);
      await chat.getByRole('textbox').fill('Continue this chat');
      await chat.getByRole('button', { name: 'Send' }).click();
      for (const [status, label] of [['running', '処理中'], ['waiting_permission', '承認待ち'], ['completed', '']]) {
        if (status !== 'running') {
          active.status = status;
          emit('session.status', { status });
        }
        if (label) {
          await expect(chat.getByText(label, { exact: true })).toBeInViewport();
        } else {
          await expect(chat.getByText('承認待ち', { exact: true })).toHaveCount(0);
        }
        expect.soft(await title.boundingBox(), status).toEqual(before);
        expect.soft((await timeline.boundingBox())!.y, status).toBe(top);
        expect.soft(await shell.boundingBox(), status).toEqual(shellPosition);
      }
      expect(await getHeaderTransitions(page)).toEqual([false]);
    });
  }

  test('a running conversation does not push down other titles in the history drawer', async ({ page }) => {
    const { session, emit } = await setupRoutes(page);
    const local = {
      ...session, id: 'local-1', external_session_id: 'ext-1', agent_name: 'development-server',
      branch: 'feature/chat-layout', cwd: '/repo',
    };
    const active = { ...session, external_session_id: local.external_session_id };
    const older = { ...session, id: 'older', title: 'Older chat', updated_at: session.created_at };
    await page.route('**/api/v1/sessions', (route) => route.fulfill({ json: { sessions: [active, older] } }));
    await page.route('**/api/v1/local-history**', (route) => route.fulfill({ json: { sessions: [local] } }));
    await page.goto('/#chat/s/sess-scroll-1');
    const history = page.getByRole('complementary');
    await expect(history.getByText(local.branch)).toBeInViewport();
    const nextTitle = history.getByText(older.title);
    const top = (await nextTitle.boundingBox())!.y;
    const shell = page.getByRole('navigation').getByRole('button', { name: 'Shell' });
    const before = await shell.boundingBox();
    active.status = 'running';
    emit('session.status', { status: active.status });
    await expect(history.getByText('処理中', { exact: true })).toBeInViewport();
    expect.soft((await nextTitle.boundingBox())!.y).toBe(top);
    expect(await shell.boundingBox()).toEqual(before);
  });

  test('following a long reply keeps the app bar visible and the newest text in view', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 700 });
    const { session, emit } = await setupRoutes(page, 4);
    await page.route('**/api/v1/settings/user', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          models: { providers: {} },
          chat: { initial_scroll_position: 'bottom', auto_scroll_on_stream: true },
          presets: [],
        }),
      })
    );
    let acknowledge: () => void;
    const pending = new Promise<void>((resolve) => { acknowledge = resolve; });
    await page.route('**/api/v1/sessions/*/prompt', async (route) => {
      await pending;
      session.status = 'running';
      return route.fulfill({ json: { ok: true } });
    });
    await page.goto('/#chat/s/sess-scroll-1');
    await expect(page.getByText('Assistant reply #4')).toBeInViewport();
    await startHeaderObserver(page);
    await page.getByPlaceholder(/続けて指示/).fill('Show all steps');
    const send = page.getByRole('button', { name: 'Send' });
    await send.click();
    await expect(send).toBeDisabled();
    // Waiting for the POST should not insert a temporary processing row.
    expect.soft(await page.getByText('agy が処理中').count()).toBe(0);
    acknowledge!();
    await expect(page.getByText('agy が処理中')).toBeInViewport();
    emit('session.event', { id: 9, kind: 'user_prompt', payload: { text: 'Show all steps' } });
    await expect(page.getByText('Show all steps', { exact: true })).toBeInViewport();
    emit('session.event', {
      id: 10, kind: 'assistant_message', payload: { text: 'Step by step.\n\n'.repeat(160) + 'Last step.' },
    });
    await expect(page.getByText('Last step.', { exact: true })).toBeInViewport();
    await expect(page.getByText('agy が処理中')).toBeInViewport();
    expect(await getHeaderTransitions(page)).toEqual([false]);

    // New output should leave a reader looking at an earlier message in place.
    const timeline = page.locator('section div.flex-1.overflow-y-auto').first();
    await timeline.evaluate((el) => { el.scrollTop = 0; });
    await expect(page.getByText('User message #1')).toBeInViewport();
    emit('session.event', { id: 11, kind: 'assistant_message', payload: { text: '\n\nMore output.', delta: true } });
    await expect(page.getByText('More output.', { exact: true })).toBeAttached();
    await expect(page.getByText('User message #1')).toBeInViewport();
  });
});

test.describe('AppBar auto-hide scroll stability', () => {
  test('ChatTimeline: scrolling down to bottom hides AppBar once without bouncing back or oscillating', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 390, height: 700 });
    await setupRoutes(page, 12);

    await page.goto('/#chat/s/sess-scroll-1');
    await expect(page.getByText('Assistant reply #12')).toBeVisible();

    // Initial load auto-scrolls to bottom — AppBar must stay visible (not hidden by programmatic scroll)
    const header = page.locator('header');
    await page.waitForTimeout(350);
    await expect(header).not.toHaveClass(/-translate-y-full/);

    // Scroll to the top first and wait for things to settle with AppBar visible
    const timeline = page.locator('section div.flex-1.overflow-y-auto').first();
    await timeline.evaluate((el) => {
      el.scrollTop = 0;
    });
    await page.waitForTimeout(450);

    await expect(header).not.toHaveClass(/-translate-y-full/);

    await startHeaderObserver(page);

    // Scroll all the way down to the bottom in realistic wheel increments
    const box = await timeline.boundingBox();
    expect(box).not.toBeNull();
    expect(box!.x).toBeGreaterThanOrEqual(0);
    await page.mouse.move(box!.x + box!.width / 2, box!.y + box!.height / 2);
    for (let i = 0; i < 15; i++) {
      await page.mouse.wheel(0, 220);
      await page.waitForTimeout(25);
    }

    // Confirm we actually scrolled down substantially
    const scrolledTop = await timeline.evaluate((el) => el.scrollTop);
    expect(scrolledTop).toBeGreaterThan(300);

    // Wait past transition duration to catch any post-scroll oscillation / bounce-back
    await page.waitForTimeout(700);

    const transitions = await getHeaderTransitions(page);
    // Should go [false, true] (visible -> hidden) and NEVER bounce back to visible!
    expect(transitions).toEqual([false, true]);
    await expect(header).toHaveClass(/-translate-y-full/);

    // Scroll further while already at the bottom -> must stay stably hidden
    await startHeaderObserver(page);
    for (let i = 0; i < 4; i++) {
      await page.mouse.wheel(0, 150);
      await page.waitForTimeout(30);
    }
    await page.waitForTimeout(500);
    const bottomTransitions = await getHeaderTransitions(page);
    expect(bottomTransitions).toEqual([true]);

    // Now scroll up deliberately -> should reveal ONCE and stay visible
    await startHeaderObserver(page);
    for (let i = 0; i < 5; i++) {
      await page.mouse.wheel(0, -120);
      await page.waitForTimeout(25);
    }
    await page.waitForTimeout(600);

    const revealTransitions = await getHeaderTransitions(page);
    expect(revealTransitions).toEqual([true, false]);
    await expect(header).not.toHaveClass(/-translate-y-full/);

    // Edge case: scroll down starting near the bottom (where hiding header clamps scrollTop down by 56px)
    await timeline.evaluate((el) => {
      const maxScroll = el.scrollHeight - el.clientHeight;
      el.scrollTop = Math.max(0, maxScroll - 80);
    });
    await page.waitForTimeout(450);
    await expect(header).not.toHaveClass(/-translate-y-full/);

    await startHeaderObserver(page);
    for (let i = 0; i < 4; i++) {
      await page.mouse.wheel(0, 60);
      await page.waitForTimeout(25);
    }
    await page.waitForTimeout(700);
    const nearBottomTransitions = await getHeaderTransitions(page);
    expect(nearBottomTransitions).toEqual([false, true]);
    await expect(header).toHaveClass(/-translate-y-full/);
  });

  test('New Chat (short-medium overflow): scrolling down does not cause AppBar to flicker', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 640 });
    await setupRoutes(page, 4);

    await page.goto('/#chat');
    await expect(page.getByText('Vibe Planet Agent Chat')).toBeVisible();

    const scrollContainer = page.locator('section div.flex-1.min-h-0.overflow-y-auto').first();
    const box = await scrollContainer.boundingBox();
    expect(box).not.toBeNull();

    await page.waitForTimeout(300);
    await startHeaderObserver(page);

    await page.mouse.move(box!.x + box!.width / 2, box!.y + box!.height / 2);
    for (let i = 0; i < 8; i++) {
      await page.mouse.wheel(0, 120);
      await page.waitForTimeout(30);
    }
    await page.waitForTimeout(700);

    const transitions = await getHeaderTransitions(page);
    // Must not oscillate (at most 1 state transition: either stayed [false] or cleanly hid [false, true])
    expect(transitions.length).toBeLessThanOrEqual(2);
  });

  test('Agents page (window scroll): scrolling down hides AppBar without oscillation or layout jump', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 390, height: 660 });
    await setupRoutes(page, 4);

    await page.goto('/#agents');
    await expect(page.getByText('devbox-1', { exact: false }).first()).toBeVisible();
    await page.waitForTimeout(300);

    const header = page.locator('header');
    await expect(header).not.toHaveClass(/-translate-y-full/);

    await startHeaderObserver(page);

    await page.mouse.move(200, 300);
    for (let i = 0; i < 8; i++) {
      await page.mouse.wheel(0, 140);
      await page.waitForTimeout(30);
    }
    await page.waitForTimeout(700);

    const transitions = await getHeaderTransitions(page);
    expect(transitions).toEqual([false, true]);
    await expect(header).toHaveClass(/-translate-y-full/);

    // Scroll back up -> reveals once and stays visible
    await startHeaderObserver(page);
    for (let i = 0; i < 5; i++) {
      await page.mouse.wheel(0, -140);
      await page.waitForTimeout(30);
    }
    await page.waitForTimeout(600);

    const revealTransitions = await getHeaderTransitions(page);
    expect(revealTransitions).toEqual([true, false]);
    await expect(header).not.toHaveClass(/-translate-y-full/);
  });
});
