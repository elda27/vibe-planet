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

    const openFullBtn = page.getByTestId('task-chat-open-full-btn');
    await expect(openFullBtn).toBeVisible();
    await openFullBtn.click();
    await expect(page).toHaveURL(/#chat\/s\/sess-existing-42$/);
  });

  test('provides a spacious two-column chat layout on desktop even with long descriptions and supports hiding details and expanding drawer', async ({ page }) => {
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
    const detailsPanel = page.getByTestId('task-drawer-details-panel');
    const historyPanel = page.getByTestId('task-session-history');
    const messagesPane = page.getByTestId('task-session-history-messages');

    await expect(historyPanel).toBeVisible();
    await expect(detailsPanel).toBeVisible();
    await expect(messagesPane).toBeVisible();

    const detailsBox = await detailsPanel.boundingBox();
    const historyBox = await historyPanel.boundingBox();
    const messagesBox = await messagesPane.boundingBox();
    expect(detailsBox).not.toBeNull();
    expect(historyBox).not.toBeNull();
    expect(messagesBox).not.toBeNull();

    // Two-column layout on desktop: chat sits to the right of the details panel and gets full height
    expect(historyBox!.x).toBeGreaterThanOrEqual(detailsBox!.x + detailsBox!.width - 2);
    expect(historyBox!.height).toBeGreaterThanOrEqual(520);
    expect(messagesBox!.height).toBeGreaterThanOrEqual(380);

    // Collapsing details gives chat even more horizontal width
    const detailsToggle = page.getByTestId('task-drawer-details-toggle');
    await detailsToggle.click();
    await expect(detailsPanel).toBeHidden();
    const wideHistoryBox = await historyPanel.boundingBox();
    expect(wideHistoryBox).not.toBeNull();
    expect(wideHistoryBox!.width).toBeGreaterThan(historyBox!.width + 250);

    // Expanding drawer stretches to full viewport width
    const expandToggle = page.getByTestId('task-drawer-expand-toggle');
    await expandToggle.click();
    const expandedDrawerBox = await drawer.boundingBox();
    expect(expandedDrawerBox).not.toBeNull();
    expect(expandedDrawerBox!.width).toBeGreaterThanOrEqual(1240);

    // Toggling details back restores the details panel
    await detailsToggle.click();
    await expect(detailsPanel).toBeVisible();
  });

  test('keeps task chat spacious on mobile viewport and lets user collapse task details', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    const taskTitle = 'モバイル長文タスクチャット';
    const sid = 'sess-mobile-spacious-1';
    const longDescription = Array.from(
      { length: 20 },
      (_, i) => `モバイル説明行 ${i + 1}: タスクの詳細情報と確認事項`
    ).join('\n');

    await setupBaseRoutes(page, [
      {
        id: 'task-chat-mobile-spacious',
        project_id: 'proj-1',
        title: taskTitle,
        description: longDescription,
        status: 'todo',
        priority: 'medium',
        position: 0,
        labels: ['kind:feature'],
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
          events: [
            {
              id: 1,
              session_id: sid,
              kind: 'assistant_message',
              payload: { text: '了解しました、確認します。' },
              created_at: '2026-12-21T00:00:02Z',
            },
          ],
        }),
      })
    );

    await page.goto('/#kanban');
    await page.getByText(taskTitle).first().click();

    const historyPanel = page.getByTestId('task-session-history');
    await expect(historyPanel).toBeVisible();
    const initialBox = await historyPanel.boundingBox();
    expect(initialBox).not.toBeNull();
    expect(initialBox!.height).toBeGreaterThanOrEqual(480);

    // Collapsing details brings the chat panel near the top of the drawer
    await page.getByTestId('task-drawer-details-toggle').click();
    await expect(page.getByTestId('task-drawer-details-panel')).toBeHidden();
    const collapsedBox = await historyPanel.boundingBox();
    expect(collapsedBox).not.toBeNull();
    expect(collapsedBox!.y).toBeLessThan(initialBox!.y);
  });

  test('shows status summary, review targets with agent report, description expand modal, chat jump button, Delegate to Agent label, and review complete action on mobile', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    const taskTitle = '[Security] Sparrow SSO 脆弱性対応';
    const wsId = 'ws-review-1';
    const sid = 'sess-review-1';
    let movedPayload: Record<string, unknown> | null = null;
    const longDescription = Array.from(
      { length: 18 },
      (_, i) => `脆弱性詳細 ${i + 1}: Keycloak / Vault / Traefik の設定とバージョン更新内容`
    ).join('\n');

    await setupBaseRoutes(page, [
      {
        id: 'task-review-1',
        project_id: 'proj-1',
        title: taskTitle,
        description: longDescription,
        automation_note: 'agy session completed cleanly.',
        status: 'in_review',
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
            { status: 'M', path: 'roles/swarm-sso/templates/realm.json.j2' },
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
                text: 'Keycloak を 26.7.2 に更新し、realm.json.j2 の resetPasswordAllowed を無効化しました。Diff を確認して問題なければレビュー完了してください。',
              },
              created_at: '2026-12-21T00:01:00Z',
            },
          ],
        }),
      })
    );
    await page.route('**/api/v1/tasks/*/move', async (route) => {
      movedPayload = route.request().postDataJSON();
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          id: 'task-review-1',
          project_id: 'proj-1',
          title: taskTitle,
          description: longDescription,
          automation_note: 'agy session completed cleanly.',
          status: String(movedPayload?.status || 'done'),
          priority: 'high',
          position: 0,
          labels: ['security', 'vulnerability'],
          target_provider: 'agy',
          active_workspace_id: wsId,
          active_session_id: sid,
          agent_status: 'completed',
          created_at: '2026-12-21T00:00:00Z',
          updated_at: '2026-12-21T00:02:00Z',
        }),
      });
    });

    await page.goto('/#kanban');
    await page.getByText(taskTitle).first().click();

    // 3. Status summary clearly explains current situation
    const statusSummary = page.getByTestId('task-status-summary');
    await expect(statusSummary).toBeVisible();
    await expect(statusSummary).toContainText('確認・レビュー待ち');

    // 4 & 7. Review target summary shows branch, changed files, and latest agent report excerpt
    const reviewCard = page.getByTestId('task-review-summary-card');
    await expect(reviewCard).toBeVisible();
    await expect(reviewCard).toContainText('task/783e25f1');
    await expect(reviewCard).toContainText('roles/swarm-sso/defaults/main.yml');
    await expect(reviewCard).toContainText('Keycloak を 26.7.2 に更新');

    // 6. Delegate to Agent button replaces Launch Agent Attempt
    const delegateBtn = page.getByTestId('task-delegate-agent-btn');
    await expect(delegateBtn).toBeVisible();
    await expect(delegateBtn).toContainText('Delegate to Agent');

    // 1. Description expand button opens a full-screen readable modal on mobile
    await page.getByTestId('task-desc-expand-btn').click();
    const descModal = page.getByTestId('task-desc-modal');
    await expect(descModal).toBeVisible();
    await expect(descModal).toContainText('脆弱性詳細 18');
    await page.getByTestId('task-desc-modal-close').click();
    await expect(descModal).toBeHidden();

    // 2. Chat jump button collapses details on mobile and brings chat/workspace pane to top
    await page.getByTestId('task-jump-to-chat-btn').click();
    await expect(page.getByTestId('task-drawer-details-panel')).toBeHidden();
    await expect(page.getByTestId('task-chat-pane')).toBeVisible();

    // Restore details and test "Diff を確認" jump button
    await page.getByTestId('task-drawer-details-toggle').click();
    await expect(reviewCard).toBeVisible();
    await page.getByTestId('task-review-open-diff-btn').click();
    await expect(page.getByTestId('task-chat-pane')).toContainText('keycloak_version: 26.7.2');

    // 5. Review complete button moves the task to done
    await page.getByTestId('task-drawer-details-toggle').click();
    const reviewCompleteBtn = page.getByTestId('task-review-complete-btn');
    await expect(reviewCompleteBtn).toBeVisible();
    await reviewCompleteBtn.click();
    await expect.poll(() => movedPayload?.status).toBe('done');
  });
});
