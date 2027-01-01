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

const mockProjects = [
  {
    id: 'proj-1',
    name: 'vibe-planet',
    repo_path: '/workspace/vibe-planet',
    repo_url: 'https://github.com/example-org/vibe-planet.git',
    agent_id: 'agent-1',
    default_provider: 'claude',
    created_at: '2026-01-01T00:00:00Z',
  },
];

const mockAgent = {
  id: 'agent-1',
  name: 'devbox-1',
  hostname: 'devbox-1',
  os: 'linux',
  arch: 'amd64',
  version: '1.0.0',
  providers: ['shell', 'claude', 'codex'],
  allowed_roots: ['/workspace'],
  status: 'online',
  connection_mode: 'mtls',
  created_at: '2026-01-01T00:00:00Z',
};

async function setupBaseRoutes(page: Page, tasks: Array<Record<string, unknown>>) {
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
  await page.route('**/api/v1/notifications**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ notifications: [], unread_count: 0 }) })
  );
  await page.route('**/api/v1/projects', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: mockProjects }) })
  );
  await page.route('**/api/v1/agents', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ agents: [mockAgent], releases: [] }) })
  );
  await page.route('**/api/v1/agents/*/models**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ models: [] }) })
  );
  await page.route('**/api/v1/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/kanban/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/local-history**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [], errors: [] }) })
  );
  await page.route('**/api/v1/tasks', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks }) })
  );
  await page.route('**/api/v1/tasks/*/hook-runs', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ runs: [] }) })
  );
}

test.describe('Kanban direct task chat without launching an attempt', () => {
  test('starts a new chat session linked to the task without creating a worktree attempt and sends a follow-up', async ({ page }) => {
    const taskTitle = 'API レスポンス形式の相談';
    let attemptCalled = false;
    let createdPayload: Record<string, unknown> | null = null;
    let followUpPayload: Record<string, unknown> | null = null;

    const sessionsStore: Array<Record<string, unknown>> = [];
    const eventsStore: Record<string, Array<Record<string, unknown>>> = {};

    await setupBaseRoutes(page, [
      {
        id: 'task-chat-1',
        project_id: 'proj-1',
        title: taskTitle,
        description: 'OpenAPI スキーマの方針を決めたい',
        status: 'todo',
        priority: 'medium',
        position: 0,
        labels: [],
        target_provider: 'claude',
        created_at: '2026-12-21T00:00:00Z',
        updated_at: '2026-12-21T00:00:00Z',
      },
    ]);

    await page.route('**/api/v1/tasks/*/attempts', (route) => {
      if (route.request().method() === 'POST') {
        attemptCalled = true;
      }
      return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ attempts: [] }) });
    });

    await page.route('**/api/v1/sessions**', async (route) => {
      if (route.request().method() === 'POST') {
        createdPayload = route.request().postDataJSON();
        const sess = {
          id: 'sess-task-chat-1',
          agent_id: String(createdPayload?.agent_id || 'agent-1'),
          task_id: String(createdPayload?.task_id || ''),
          work_dir: String(createdPayload?.work_dir || ''),
          provider: String(createdPayload?.provider || 'claude'),
          title: String(createdPayload?.title || ''),
          status: 'idle',
          prompt: String(createdPayload?.prompt || ''),
          created_at: '2026-12-21T00:00:10Z',
        };
        sessionsStore.push(sess);
        eventsStore[sess.id] = [
          {
            id: 1,
            session_id: sess.id,
            kind: 'user_prompt',
            payload: { text: sess.prompt },
            created_at: '2026-12-21T00:00:10Z',
          },
          {
            id: 2,
            session_id: sess.id,
            kind: 'assistant_message',
            payload: { text: 'OpenAPI 3.1 で問題ないか確認しましょう。' },
            created_at: '2026-12-21T00:00:12Z',
          },
        ];
        return route.fulfill({ status: 201, contentType: 'application/json', body: JSON.stringify(sess) });
      }
      const url = new URL(route.request().url());
      const taskId = url.searchParams.get('task_id') || '';
      if (taskId) {
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ sessions: sessionsStore.filter((s) => s.task_id === taskId) }),
        });
      }
      return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: sessionsStore }) });
    });

    await page.route('**/api/v1/sessions/*/prompt', async (route) => {
      followUpPayload = route.request().postDataJSON();
      const sid = 'sess-task-chat-1';
      const nextId = (eventsStore[sid]?.length || 0) + 1;
      eventsStore[sid].push({
        id: nextId,
        session_id: sid,
        kind: 'user_prompt',
        payload: { text: followUpPayload?.prompt || '' },
        created_at: '2026-12-21T00:01:00Z',
      });
      return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ ok: true }) });
    });

    await page.route('**/api/v1/sessions/*/events**', (route) => {
      const url = new URL(route.request().url());
      const match = url.pathname.match(/\/api\/v1\/sessions\/([^/]+)\/events/);
      const sid = match?.[1] || '';
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ events: eventsStore[sid] || [] }),
      });
    });

    await page.goto('/#kanban');
    await page.getByText(taskTitle).first().click();

    // Verify direct chat composer is available without launching an attempt
    const chatInput = page.getByTestId('task-chat-input');
    await expect(chatInput).toBeVisible();
    await chatInput.fill('既存のエンドポイントと互換性を保ちたいです');
    await page.getByTestId('task-chat-send-btn').click();

    await expect(page.getByTestId('task-session-history')).toBeVisible();
    await expect(page.getByTestId('task-session-history')).toContainText('OpenAPI 3.1 で問題ないか確認しましょう。');

    expect(attemptCalled).toBe(false);
    expect(createdPayload).not.toBeNull();
    expect(createdPayload!.task_id).toBe('task-chat-1');
    expect(createdPayload!.work_dir).toBe('/workspace/vibe-planet');
    expect(createdPayload!.provider).toBe('claude');
    expect(createdPayload!.prompt).toBe('既存のエンドポイントと互換性を保ちたいです');

    // Follow-up message goes to /sessions/:id/prompt
    await chatInput.fill('エラーレスポンスは RFC 9457 に揃えるのはどうですか？');
    await page.getByTestId('task-chat-send-btn').click();
    await expect.poll(() => followUpPayload?.prompt).toBe('エラーレスポンスは RFC 9457 に揃えるのはどうですか？');
  });

  test('replies to an existing linked session and opens it in full Chat view', async ({ page }) => {
    const taskTitle = '既存セッション付きタスク';
    let promptPayload: Record<string, unknown> | null = null;
    const sid = 'sess-existing-42';

    const sessionsStore = [
      {
        id: sid,
        agent_id: 'agent-1',
        task_id: 'task-chat-2',
        work_dir: '/workspace/vibe-planet',
        provider: 'claude',
        title: taskTitle,
        status: 'completed',
        prompt: '原因を調べてください',
        created_at: '2026-12-21T00:00:00Z',
      },
    ];
    const eventsStore: Record<string, Array<Record<string, unknown>>> = {
      [sid]: [
        {
          id: 1,
          session_id: sid,
          kind: 'user_prompt',
          payload: { text: '原因を調べてください' },
          created_at: '2026-12-21T00:00:01Z',
        },
        {
          id: 2,
          session_id: sid,
          kind: 'assistant_message',
          payload: { text: 'タイムアウト設定が短すぎるようです。' },
          created_at: '2026-12-21T00:00:03Z',
        },
      ],
    };

    await setupBaseRoutes(page, [
      {
        id: 'task-chat-2',
        project_id: 'proj-1',
        title: taskTitle,
        description: '',
        status: 'needs_attention',
        priority: 'high',
        position: 0,
        labels: [],
        target_provider: 'claude',
        active_session_id: sid,
        agent_status: 'completed',
        created_at: '2026-12-21T00:00:00Z',
        updated_at: '2026-12-21T00:00:00Z',
      },
    ]);

    await page.route('**/api/v1/tasks/*/attempts', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ attempts: [] }) })
    );
    await page.route('**/api/v1/sessions**', (route) => {
      const url = new URL(route.request().url());
      const taskId = url.searchParams.get('task_id') || '';
      if (taskId) {
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ sessions: sessionsStore }),
        });
      }
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ sessions: sessionsStore }),
      });
    });
    await page.route('**/api/v1/sessions/*/prompt', async (route) => {
      promptPayload = route.request().postDataJSON();
      eventsStore[sid].push({
        id: 3,
        session_id: sid,
        kind: 'user_prompt',
        payload: { text: String(promptPayload?.prompt || '') },
        created_at: '2026-12-21T00:01:00Z',
      });
      return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ ok: true }) });
    });
    await page.route('**/api/v1/sessions/*/events**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ events: eventsStore[sid] }),
      })
    );

    await page.goto('/#kanban');
    await page.getByText(taskTitle).first().click();

    await expect(page.getByTestId('task-session-history')).toContainText('タイムアウト設定が短すぎるようです。');

    const chatInput = page.getByTestId('task-chat-input');
    await chatInput.fill('何秒くらいに設定するのが妥当ですか？');
    await page.getByTestId('task-chat-send-btn').click();
    await expect.poll(() => promptPayload?.prompt).toBe('何秒くらいに設定するのが妥当ですか？');

    const moreBtn = page.getByTestId('task-chat-more-btn');
    await expect(moreBtn).toBeVisible();
    await moreBtn.click();
    const openFullBtn = page.getByTestId('task-chat-open-full-btn');
    await expect(openFullBtn).toBeVisible();
    await openFullBtn.click();
    await expect(page).toHaveURL(/#chat\/s\/sess-existing-42$/);
  });

  test('provides a spacious chat layout on desktop without a confusing details toggle and supports expanding drawer', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    const taskTitle = '長文説明付きタスクのチャットレイアウト検証';
    const sid = 'sess-spacious-1';
    const longDescription = Array.from(
      { length: 24 },
      (_, i) => `要件項目 ${i + 1}: API レスポンス仕様・バリデーション・エラーハンドリング・監視メトリクスの詳細設計`
    ).join('\n');
    const longNote = Array.from(
      { length: 6 },
      (_, i) => `自動実行メモ ${i + 1}: 既存の設定ファイルと差分を確認中`
    ).join('\n');

    await setupBaseRoutes(page, [
      {
        id: 'task-chat-spacious',
        project_id: 'proj-1',
        title: taskTitle,
        description: longDescription,
        automation_note: longNote,
        status: 'in_progress',
        priority: 'high',
        position: 0,
        labels: ['kind:feature', 'env:prod', 'review:design'],
        target_provider: 'claude',
        active_session_id: sid,
        agent_status: 'idle',
        created_at: '2026-12-21T00:00:00Z',
        updated_at: '2026-12-21T00:00:00Z',
      },
    ]);

    await page.route('**/api/v1/tasks/*/attempts', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ attempts: [] }) })
    );
    await page.route('**/api/v1/sessions**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          sessions: [
            {
              id: sid,
              agent_id: 'agent-1',
              task_id: 'task-chat-spacious',
              work_dir: '/workspace/vibe-planet',
              provider: 'claude',
              title: taskTitle,
              status: 'idle',
              prompt: '方針を相談したいです',
              created_at: '2026-12-21T00:00:00Z',
            },
          ],
        }),
      })
    );
    await page.route('**/api/v1/sessions/*/events**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          events: [
            {
              id: 1,
              session_id: sid,
              kind: 'user_prompt',
              payload: { text: '方針を相談したいです' },
              created_at: '2026-12-21T00:00:01Z',
            },
            {
              id: 2,
              session_id: sid,
              kind: 'assistant_message',
              payload: { text: 'まず既存エンドポイントの互換性要件から整理しましょう。' },
              created_at: '2026-12-21T00:00:02Z',
            },
          ],
        }),
      })
    );

    await page.goto('/#kanban');
    await page.getByText(taskTitle).first().click();

    const drawer = page.getByTestId('task-detail-drawer');
    const historyPanel = page.getByTestId('task-session-history');
    const messagesPane = page.getByTestId('task-session-history-messages');

    await expect(historyPanel).toBeVisible();
    await expect(messagesPane).toBeVisible();

    // Confusing "詳細を表示" toggle and redundant summary/details panel must be removed
    await expect(page.getByTestId('task-drawer-details-toggle')).toHaveCount(0);
    await expect(page.getByTestId('task-drawer-details-panel')).toHaveCount(0);
    await expect(page.getByTestId('task-status-summary')).toHaveCount(0);
    await expect(page.getByTestId('task-review-summary-card')).toHaveCount(0);

    const drawerBox = await drawer.boundingBox();
    const historyBox = await historyPanel.boundingBox();
    const messagesBox = await messagesPane.boundingBox();
    expect(drawerBox).not.toBeNull();
    expect(historyBox).not.toBeNull();
    expect(messagesBox).not.toBeNull();

    // Chat spans full drawer content width right away without toggling details
    expect(historyBox!.width).toBeGreaterThanOrEqual(drawerBox!.width - 60);
    expect(historyBox!.height).toBeGreaterThanOrEqual(480);
    expect(messagesBox!.height).toBeGreaterThanOrEqual(340);

    // Expanding drawer stretches to full viewport width
    const expandToggle = page.getByTestId('task-drawer-expand-toggle');
    await expandToggle.click();
    const expandedDrawerBox = await drawer.boundingBox();
    expect(expandedDrawerBox).not.toBeNull();
    expect(expandedDrawerBox!.width).toBeGreaterThanOrEqual(1240);

    // Edit button always keeps a fixed role/label and opens the dedicated edit modal
    const editBtn = page.getByTestId('task-edit-toggle-btn');
    await expect(editBtn).toHaveText(/編集/);
    await editBtn.click();
    await expect(page.getByTestId('task-edit-modal')).toBeVisible();
    await expect(page.getByTestId('task-edit-form')).toBeVisible();
    await expect(editBtn).toHaveText(/^編集$/);
    await page.getByTestId('task-edit-modal-close').click();
    await expect(page.getByTestId('task-edit-modal')).toHaveCount(0);
  });

  test('keeps mobile drawer header buttons fixed and aligned, removes details toggle, and pins bottom composer cleanly', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    const taskTitle = '[Security] vswan Kubernetes 基盤の脆弱性・保守期限対応';
    const sid = 'sess-mobile-spacious-1';

    await setupBaseRoutes(page, [
      {
        id: 'task-chat-mobile-spacious',
        project_id: 'proj-1',
        title: taskTitle,
        description: 'K8s v1.31.1 EOL 対応',
        status: 'needs_attention',
        priority: 'medium',
        position: 0,
        labels: ['kind:vuln'],
        target_provider: 'claude',
        active_session_id: sid,
        agent_status: 'idle',
        created_at: '2026-12-21T00:00:00Z',
        updated_at: '2026-12-21T00:00:00Z',
      },
    ]);

    await page.route('**/api/v1/tasks/*/attempts', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ attempts: [] }) })
    );
    await page.route('**/api/v1/sessions**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          sessions: [
            {
              id: sid,
              agent_id: 'agent-1',
              task_id: 'task-chat-mobile-spacious',
              work_dir: '/workspace/vibe-planet',
              provider: 'claude',
              title: taskTitle,
              status: 'idle',
              prompt: '確認お願いします',
              created_at: '2026-12-21T00:00:00Z',
            },
          ],
        }),
      })
    );
    await page.route('**/api/v1/sessions/*/events**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          events: Array.from({ length: 12 }, (_, i) => ({
            id: i + 1,
            session_id: sid,
            kind: 'assistant_message',
            payload: {
              text: `定期ステータス監視結果 ${i + 1}: CNPG / PostgreSQL 脆弱性対応と優先度順の是正項目を確認してください。`,
            },
            created_at: `2026-12-21T00:00:${String(i + 1).padStart(2, '0')}Z`,
          })),
        }),
      })
    );

    await page.goto('/#kanban');
    await page.getByText(taskTitle).first().click();

    const drawer = page.getByTestId('task-detail-drawer');
    const historyPanel = page.getByTestId('task-session-history');
    const overlayComposer = page.getByTestId('task-bottom-overlay-composer');
    const composerCard = page.getByTestId('task-bottom-overlay-card');
    const rollbackBtn = page.getByTestId('task-rollback-handoff-btn');
    const editBtn = page.getByTestId('task-edit-toggle-btn');
    const closeBtn = page.getByTestId('task-drawer-close');

    await expect(historyPanel).toBeVisible();
    await expect(overlayComposer).toBeVisible();
    await expect(composerCard).toBeVisible();

    // 3. No confusing "詳細を表示" toggle or summary/report details panel
    await expect(page.getByTestId('task-drawer-details-toggle')).toHaveCount(0);
    await expect(page.getByTestId('task-drawer-details-panel')).toHaveCount(0);
    await expect(page.getByTestId('task-status-summary')).toHaveCount(0);
    await expect(page.getByTestId('task-review-summary-card')).toHaveCount(0);

    // 1. Alignment: header action bar, chat panel, and bottom composer card share identical left/right margins
    const drawerBox = await drawer.boundingBox();
    const historyBox = await historyPanel.boundingBox();
    const composerBox = await overlayComposer.boundingBox();
    const composerCardBox = await composerCard.boundingBox();
    const rollbackBox = await rollbackBtn.boundingBox();
    const closeBox = await closeBtn.boundingBox();

    expect(drawerBox).not.toBeNull();
    expect(historyBox).not.toBeNull();
    expect(composerBox).not.toBeNull();
    expect(composerCardBox).not.toBeNull();
    expect(rollbackBox).not.toBeNull();
    expect(closeBox).not.toBeNull();

    // Left edge of header actions and composer card align symmetrically
    expect(Math.abs(rollbackBox!.x - composerCardBox!.x)).toBeLessThanOrEqual(2);
    // Right edge of close button and composer card align symmetrically
    const composerCardRight = composerCardBox!.x + composerCardBox!.width;
    const closeRight = closeBox!.x + closeBox!.width;
    expect(Math.abs(closeRight - composerCardRight)).toBeLessThanOrEqual(2);

    // Chat container spans full drawer width cleanly without a nested card border/radius
    const historyRight = historyBox!.x + historyBox!.width;
    expect(Math.abs(historyBox!.x - drawerBox!.x)).toBeLessThanOrEqual(2);
    expect(Math.abs(historyRight - (drawerBox!.x + drawerBox!.width))).toBeLessThanOrEqual(2);
    const historyStyles = await historyPanel.evaluate((el) => {
      const s = window.getComputedStyle(el);
      return {
        borderLeftWidth: s.borderLeftWidth,
        borderRightWidth: s.borderRightWidth,
        borderRadius: s.borderRadius,
      };
    });
    expect(historyStyles.borderLeftWidth).toBe('0px');
    expect(historyStyles.borderRightWidth).toBe('0px');
    expect(historyStyles.borderRadius).toBe('0px');

    // Bottom overlay composer sits flush at drawer bottom (no gap where text peeks underneath)
    expect(Math.abs(composerBox!.y + composerBox!.height - (drawerBox!.y + drawerBox!.height))).toBeLessThanOrEqual(2);

    // Drawer itself does not scroll away the absolute composer; messages pane scrolls cleanly instead
    const drawerOverflowY = await drawer.evaluate((el) => window.getComputedStyle(el).overflowY);
    expect(drawerOverflowY).toBe('hidden');

    // 2. Header buttons keep consistent fixed roles & positions
    await expect(editBtn).toHaveText(/^編集$/);
    await expect(rollbackBtn).toHaveText(/ロールバック/);
    await editBtn.click();
    await expect(page.getByTestId('task-edit-modal')).toBeVisible();
    await page.getByTestId('task-edit-modal-close').click();
    await expect(page.getByTestId('task-edit-modal')).toHaveCount(0);
    await expect(editBtn).toHaveText(/^編集$/);
    const rollbackBoxAfter = await rollbackBtn.boundingBox();
    expect(Math.abs(rollbackBoxAfter!.x - rollbackBox!.x)).toBeLessThanOrEqual(1);
  });

  test('opens Worktree workspace studio directly on mobile for tasks with active workspaces without redundant summary cards', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    const taskTitle = '[Security] Sparrow SSO 脆弱性対応';
    const wsId = 'ws-review-1';
    const sid = 'sess-review-1';

    await setupBaseRoutes(page, [
      {
        id: 'task-review-1',
        project_id: 'proj-1',
        title: taskTitle,
        description: 'Keycloak / Vault / Traefik の設定とバージョン更新内容',
        automation_note: 'agy session completed cleanly.',
        status: 'in_progress',
        priority: 'high',
        position: 0,
        labels: ['security', 'vulnerability'],
        target_provider: 'agy',
        active_workspace_id: wsId,
        active_session_id: sid,
        agent_status: 'completed',
        created_at: '2026-12-21T00:00:00Z',
        updated_at: '2026-12-21T00:00:00Z',
      },
    ]);

    await page.route('**/api/v1/workspaces', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          workspaces: [
            {
              id: wsId,
              project_id: 'proj-1',
              agent_id: 'agent-1',
              name: 'task/783e25f1',
              branch: 'task/783e25f1',
              worktree_path: '/workspace/vibe-planet/.worktrees/783e25f1',
              status: 'active',
              created_at: '2026-12-21T00:00:00Z',
            },
          ],
        }),
      })
    );
    await page.route('**/api/v1/workspaces/*/git/status', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          branch: 'task/783e25f1',
          clean: false,
          files: [
            { status: 'M', path: 'roles/swarm-sso/defaults/main.yml' },
          ],
          commits: [],
        }),
      })
    );
    await page.route('**/api/v1/workspaces/*/git/diff', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          branch: 'task/783e25f1',
          raw_diff:
            'diff --git a/roles/swarm-sso/defaults/main.yml b/roles/swarm-sso/defaults/main.yml\n--- a/roles/swarm-sso/defaults/main.yml\n+++ b/roles/swarm-sso/defaults/main.yml\n@@ -1 +1 @@\n-keycloak_version: 26.7.0\n+keycloak_version: 26.7.2\n',
          files: [
            {
              path: 'roles/swarm-sso/defaults/main.yml',
              status: 'M',
              additions: 1,
              deletions: 1,
              patch: '@@ -1 +1 @@\n-keycloak_version: 26.7.0\n+keycloak_version: 26.7.2\n',
            },
          ],
        }),
      })
    );
    await page.route('**/api/v1/workspaces/*/comments', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ comments: [] }) })
    );
    await page.route('**/api/v1/tasks/*/attempts', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          attempts: [
            {
              id: 'att-1',
              task_id: 'task-review-1',
              workspace_id: wsId,
              session_id: sid,
              branch: 'task/783e25f1',
              provider: 'agy',
              status: 'review',
              created_at: '2026-12-21T00:00:00Z',
            },
          ],
        }),
      })
    );
    await page.route('**/api/v1/sessions**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          sessions: [
            {
              id: sid,
              agent_id: 'agent-1',
              workspace_id: wsId,
              task_id: 'task-review-1',
              work_dir: '/workspace/vibe-planet/.worktrees/783e25f1',
              provider: 'agy',
              title: taskTitle,
              status: 'completed',
              prompt: '脆弱性を修正してください',
              created_at: '2026-12-21T00:00:00Z',
            },
          ],
        }),
      })
    );
    await page.route('**/api/v1/sessions/*/events**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          events: [
            {
              id: 1,
              session_id: sid,
              kind: 'assistant_message',
              payload: {
                text: 'Keycloak を 26.7.2 に更新し、realm.json.j2 の resetPasswordAllowed を無効化しました。',
              },
              created_at: '2026-12-21T00:01:00Z',
            },
          ],
        }),
      })
    );

    await page.goto('/#kanban');
    await page.getByText(taskTitle).first().click();

    await expect(page.getByTestId('task-drawer-details-toggle')).toHaveCount(0);
    await expect(page.getByTestId('task-status-summary')).toHaveCount(0);
    await expect(page.getByTestId('task-review-summary-card')).toHaveCount(0);
    await expect(page.getByTestId('task-chat-pane')).toBeVisible();
    await expect(page.getByTestId('task-chat-pane')).toContainText('task/783e25f1');
  });

  test('shows task-dedicated chat instead of originating schedule session, starts task-only chat on send, and jumps to originating chat via 3-dot menu', async ({
    page,
  }) => {
    const taskTitle = '[Security] uv 脆弱性 CVE-2026-9999 対応';
    const originSid = 'sess-sched-origin-1';
    const newTaskSid = 'sess-task-dedicated-1';
    let originPromptCalled = false;
    let createdPayload: Record<string, unknown> | null = null;

    const originSession = {
      id: originSid,
      agent_id: 'agent-1',
      kanban_workspace_id: 'kw-1',
      session_role: 'workspace_schedule',
      task_id: '',
      work_dir: '/workspace/vibe-planet',
      provider: 'claude',
      title: '[Schedule] 定期セキュリティスキャン',
      status: 'completed',
      prompt: '依存関係の脆弱性を一括点検してください',
      created_at: '2026-12-29T00:00:00Z',
      updated_at: '2026-12-29T00:05:00Z',
    };
    const taskSessionsStore: Array<Record<string, unknown>> = [];
    const eventsStore: Record<string, Array<Record<string, unknown>>> = {
      [originSid]: [
        {
          id: 1,
          session_id: originSid,
          kind: 'user_prompt',
          payload: { text: '依存関係の脆弱性を一括点検してください' },
          created_at: '2026-12-29T00:00:01Z',
        },
        {
          id: 2,
          session_id: originSid,
          kind: 'assistant_message',
          payload: { text: '他のタスクのログ: nginx 更新チェック完了。uv についても別途タスク起票しました。' },
          created_at: '2026-12-29T00:03:00Z',
        },
      ],
    };

    await setupBaseRoutes(page, [
      {
        id: 'task-from-schedule-1',
        project_id: 'proj-1',
        title: taskTitle,
        description: 'Dockerfile の uv 0.5.0 に CVE-2026-9999 が検出されたためパッチ版へ更新する',
        automation_note: '定期スキャンで自動起票されました',
        status: 'in_review',
        priority: 'high',
        position: 0,
        labels: ['kind:vuln', 'env:dev'],
        target_provider: 'claude',
        active_session_id: originSid,
        agent_status: 'completed',
        created_at: '2026-12-29T00:03:10Z',
        updated_at: '2026-12-29T00:03:10Z',
      },
    ]);

    await page.route('**/api/v1/tasks/*/attempts', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ attempts: [] }) })
    );
    await page.route('**/api/v1/sessions**', async (route) => {
      if (route.request().method() === 'POST') {
        createdPayload = route.request().postDataJSON();
        const sess = {
          id: newTaskSid,
          agent_id: 'agent-1',
          task_id: String(createdPayload?.task_id || ''),
          work_dir: '/workspace/vibe-planet',
          provider: 'claude',
          title: taskTitle,
          status: 'completed',
          prompt: String(createdPayload?.prompt || ''),
          created_at: '2026-12-29T01:00:00Z',
          updated_at: '2026-12-29T01:00:10Z',
        };
        taskSessionsStore.unshift(sess);
        eventsStore[newTaskSid] = [
          {
            id: 1,
            session_id: newTaskSid,
            kind: 'user_prompt',
            payload: { text: String(createdPayload?.prompt || '') },
            created_at: '2026-12-29T01:00:01Z',
          },
          {
            id: 2,
            session_id: newTaskSid,
            kind: 'assistant_message',
            payload: { text: 'このタスク専用セッションで uv 0.5.x の影響範囲を確認しました。' },
            created_at: '2026-12-29T01:00:08Z',
          },
        ];
        return route.fulfill({ status: 201, contentType: 'application/json', body: JSON.stringify(sess) });
      }
      const url = new URL(route.request().url());
      const taskId = url.searchParams.get('task_id') || '';
      if (taskId) {
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ sessions: taskSessionsStore.filter((s) => s.task_id === taskId) }),
        });
      }
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ sessions: [originSession, ...taskSessionsStore] }),
      });
    });
    await page.route('**/api/v1/sessions/*/prompt', async (route) => {
      if (route.request().url().includes(originSid)) {
        originPromptCalled = true;
      }
      return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ ok: true }) });
    });
    await page.route('**/api/v1/sessions/*/events**', (route) => {
      const url = new URL(route.request().url());
      const match = url.pathname.match(/\/api\/v1\/sessions\/([^/]+)\/events/);
      const sid = match?.[1] || '';
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ events: eventsStore[sid] || [] }),
      });
    });

    await page.goto('/#kanban');
    await page.getByText(taskTitle).first().click();

    const drawer = page.getByTestId('task-detail-drawer');
    await expect(drawer).toBeVisible();

    // 1. Must NOT display the parent schedule session's unrelated conversation inside the task chat
    await expect(drawer).not.toContainText('他のタスクのログ: nginx 更新チェック完了');

    // 2. Displays the task's own context (description & automation note) inside the task chat pane
    const contextCard = drawer.getByTestId('task-chat-context-card');
    await expect(contextCard).toBeVisible();
    await expect(contextCard).toContainText('CVE-2026-9999');
    await expect(contextCard).toContainText('定期スキャンで自動起票されました');

    // 3. Before starting a task chat, the 3-dot menu already offers jumping to the originating session
    await drawer.getByTestId('task-chat-more-btn').click();
    await expect(drawer.getByTestId('task-chat-more-menu')).toBeVisible();
    await expect(drawer.getByTestId('task-chat-open-origin-btn')).toBeVisible();
    await expect(drawer.getByTestId('task-chat-open-origin-btn')).toContainText('定期セキュリティスキャン');
    // Close menu before sending message
    await drawer.getByTestId('task-chat-more-btn').click();

    // 4. Sending a message starts a NEW task-dedicated session instead of appending to the parent schedule session
    await drawer.getByTestId('task-chat-input').fill('この脆弱性の影響範囲と修正案を教えてください');
    await drawer.getByTestId('task-chat-send-btn').click();

    await expect(drawer.getByTestId('task-session-history')).toContainText(
      'このタスク専用セッションで uv 0.5.x の影響範囲を確認しました。'
    );
    expect(originPromptCalled).toBe(false);
    expect(createdPayload).not.toBeNull();
    expect(createdPayload!.task_id).toBe('task-from-schedule-1');

    // 5. After task chat exists, 3-dot menu lets the user jump to either the task's full chat or the originating chat
    await drawer.getByTestId('task-chat-more-btn').click();
    await expect(drawer.getByTestId('task-chat-open-full-btn')).toBeVisible();
    await expect(drawer.getByTestId('task-chat-open-origin-btn')).toBeVisible();
    await drawer.getByTestId('task-chat-open-origin-btn').click();
    await expect(page).toHaveURL(new RegExp(`#chat/s/${originSid}$`));
  });

  test('renders task chat and task description flatly without nested bordered boxes on mobile', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    const taskTitle = '[Security] Semaphore UI (v2.19.17) の既知脆弱性対応';

    await setupBaseRoutes(page, [
      {
        id: 'task-flat-mobile-1',
        project_id: 'proj-1',
        title: taskTitle,
        description:
          '22_semaphore.yaml (roles/k8s-semaphore/) でデプロイ・ビルドされる Semaphore UI に既知脆弱性を検出。\n\n1. Semaphore UI: CVE-2026-149989 (Medium, CVSS 5.3)',
        status: 'needs_attention',
        priority: 'high',
        position: 0,
        labels: ['security', 'vulnerability'],
        target_provider: 'claude',
        agent_status: 'idle',
        created_at: '2026-12-30T00:00:00Z',
        updated_at: '2026-12-30T00:00:00Z',
      },
    ]);

    await page.route('**/api/v1/tasks/*/attempts', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ attempts: [] }) })
    );
    await page.route('**/api/v1/sessions**', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [] }) })
    );

    await page.goto('/#kanban');
    await page.getByText(taskTitle).first().click();

    const drawer = page.getByTestId('task-detail-drawer');
    const chatContainer = drawer.getByTestId('task-chat-container');
    const contextSection = drawer.getByTestId('task-chat-context-card');

    await expect(chatContainer).toBeVisible();
    await expect(contextSection).toBeVisible();

    const drawerBox = await drawer.boundingBox();
    const containerBox = await chatContainer.boundingBox();
    const contextBox = await contextSection.boundingBox();
    expect(drawerBox).not.toBeNull();
    expect(containerBox).not.toBeNull();
    expect(contextBox).not.toBeNull();

    // Outer task chat container is full-bleed (no boxed outer card framing)
    expect(Math.abs(containerBox!.x - drawerBox!.x)).toBeLessThanOrEqual(2);
    expect(Math.abs(containerBox!.width - drawerBox!.width)).toBeLessThanOrEqual(2);
    const containerStyles = await chatContainer.evaluate((el) => {
      const s = window.getComputedStyle(el);
      return {
        borderTopWidth: s.borderTopWidth,
        borderLeftWidth: s.borderLeftWidth,
        borderRightWidth: s.borderRightWidth,
        borderRadius: s.borderRadius,
      };
    });
    expect(containerStyles.borderTopWidth).toBe('0px');
    expect(containerStyles.borderLeftWidth).toBe('0px');
    expect(containerStyles.borderRightWidth).toBe('0px');
    expect(containerStyles.borderRadius).toBe('0px');

    // Task description section is NOT wrapped in a nested bordered box and gets full readable mobile width
    const contextStyles = await contextSection.evaluate((el) => {
      const s = window.getComputedStyle(el);
      return {
        borderTopWidth: s.borderTopWidth,
        borderLeftWidth: s.borderLeftWidth,
        borderRightWidth: s.borderRightWidth,
        borderBottomWidth: s.borderBottomWidth,
        borderRadius: s.borderRadius,
      };
    });
    expect(contextStyles.borderTopWidth).toBe('0px');
    expect(contextStyles.borderLeftWidth).toBe('0px');
    expect(contextStyles.borderRightWidth).toBe('0px');
    expect(contextStyles.borderBottomWidth).toBe('0px');
    expect(contextStyles.borderRadius).toBe('0px');
    expect(contextBox!.width).toBeGreaterThanOrEqual(drawerBox!.width - 40);
  });
});
