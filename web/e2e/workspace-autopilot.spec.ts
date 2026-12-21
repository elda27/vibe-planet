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
  name: 'ops-box',
  hostname: 'ops-box',
  os: 'linux',
  arch: 'amd64',
  version: '1.0.0',
  providers: ['claude', 'codex', 'agy', 'shell'],
  allowed_roots: ['/workspace'],
  status: 'online',
  connection_mode: 'mtls',
  created_at: '2026-01-01T00:00:00Z',
};

const infraProject = {
  id: 'proj-infra',
  name: 'infra-k8s',
  repo_path: '/workspace/infra-k8s',
  repo_url: 'https://github.com/acme/infra-k8s.git',
  agent_id: 'agent-1',
  default_provider: 'claude',
  default_branch: 'main',
  created_at: '2026-01-01T00:00:00Z',
};

const mockTasks = [
  {
    id: 'task-review-1',
    project_id: 'proj-infra',
    title: 'CVE-2026-1234 パッチ適用確認',
    description: '更新前レビューが必要です',
    status: 'in_review',
    priority: 'urgent',
    target_provider: 'claude',
    labels: ['kind:vuln', 'review:pre-update'],
    position: 0,
    created_at: '2026-12-20T09:00:00Z',
    updated_at: '2026-12-20T09:00:00Z',
  },
  {
    id: 'task-attn-1',
    project_id: 'proj-infra',
    title: 'Ingress 証明書更新エラー',
    description: '異常検知',
    status: 'needs_attention',
    priority: 'high',
    target_provider: 'claude',
    agent_status: 'failed',
    labels: ['kind:secret'],
    position: 1,
    created_at: '2026-12-20T09:30:00Z',
    updated_at: '2026-12-20T09:30:00Z',
  },
];

test.describe('Chat-First Autonomous Workspace Tab', () => {
  // @owasp OWASP-A05-05, ASVS-V01-06
  test('creates a simple workspace with multi-checked registered models, builds automations via chat, manages them in the side panel, and links to Kanban safely', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1366, height: 860 });

    const workspaces: any[] = [];
    const createdPayloads: any[] = [];
    const chatPayloads: any[] = [];
    const toggleCalls: string[] = [];
    const runCalls: string[] = [];
    const deleteCalls: string[] = [];
    let sessionEvents: any[] = [];
    const sessions: any[] = [];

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
    await page.route('**/api/v1/settings/user', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          models: {
            providers: {
              claude: { mode: 'allowlist', allowed_models: ['sonnet', 'opus'] },
              codex: { mode: 'allowlist', allowed_models: ['gpt-5.4'] },
            },
          },
        }),
      })
    );
    await page.route('**/api/v1/agents/*/models**', (route) => {
      const url = new URL(route.request().url());
      const prov = url.searchParams.get('provider');
      if (prov === 'claude') {
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            provider: 'claude',
            source: 'live',
            models: [
              { id: 'sonnet', name: 'Claude Sonnet', is_default: true },
              { id: 'opus', name: 'Claude Opus' },
              { id: 'haiku', name: 'Claude Haiku' },
            ],
          }),
        });
      }
      if (prov === 'codex') {
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            provider: 'codex',
            source: 'live',
            models: [
              { id: 'gpt-5.4', name: 'GPT-5.4', is_default: true },
              { id: 'o4-mini', name: 'o4-mini' },
            ],
          }),
        });
      }
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ provider: prov, source: 'fallback', models: [] }),
      });
    });
    await page.route('**/api/v1/projects/remotes', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ remotes: {} }) })
    );
    await page.route('**/api/v1/projects', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: [infraProject] }) })
    );
    await page.route('**/api/v1/agents', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ agents: [mockAgent], releases: [] }),
      })
    );
    await page.route('**/api/v1/workspaces', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
    );
    await page.route('**/api/v1/sessions', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions }) })
    );
    await page.route('**/api/v1/sessions/*/events**', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ events: sessionEvents }) })
    );
    await page.route('**/api/v1/local-history**', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [], errors: [] }) })
    );
    await page.route('**/api/v1/notifications**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ notifications: [], unread_count: 0 }),
      })
    );
    await page.route('**/api/v1/tasks', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: mockTasks }) })
    );

    // Kanban Workspace CRUD & Autopilot endpoints
    await page.route('**/api/v1/kanban/workspaces', async (route) => {
      if (route.request().method() === 'POST') {
        const body = route.request().postDataJSON();
        createdPayloads.push(body);
        const created = {
          id: 'kw-auto-1',
          name: body.name,
          description: body.description || '',
          project_ids: body.project_ids || [],
          project_cel: body.project_cel || '',
          matched_project_ids: body.project_ids || ['proj-infra'],
          filter_cel: body.filter_cel || '',
          group_by_parent: Boolean(body.group_by_parent),
          columns: body.columns || [],
          allowed_models: body.allowed_models || [],
          schedules: body.schedules || [],
          schedules_seeded: true,
          position: 0,
          created_at: '2026-12-21T09:00:00Z',
          updated_at: '2026-12-21T09:00:00Z',
        };
        workspaces.push(created);
        return route.fulfill({ status: 201, contentType: 'application/json', body: JSON.stringify(created) });
      }
      return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces }) });
    });

    await page.route('**/api/v1/kanban/workspaces/kw-auto-1/sessions', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions }) })
    );
    await page.route('**/api/v1/kanban/workspaces/kw-auto-1/schedule-runs', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ runs: [] }) })
    );

    await page.route('**/api/v1/kanban/workspaces/kw-auto-1/chat', async (route) => {
      const body = route.request().postDataJSON();
      chatPayloads.push(body);
      const sess = {
        id: 'sess-ws-1',
        kanban_workspace_id: 'kw-auto-1',
        session_role: 'workspace_chat',
        agent_id: 'agent-1',
        provider: body.provider || 'claude',
        model: body.model || 'sonnet',
        title: '[Workspace] 自律運用',
        status: 'completed',
        prompt: body.prompt,
        created_at: '2026-12-21T09:05:00Z',
        updated_at: '2026-12-21T09:05:05Z',
      };
      sessions.splice(0, sessions.length, sess);

      // AI sets up a schedule (claude/sonnet) and a review trigger (codex/gpt-5.4)
      workspaces[0] = {
        ...workspaces[0],
        chat_session_id: sess.id,
        schedules: [
          {
            id: 'vuln-daily',
            name: '毎日の脆弱性チェック',
            description: 'CVE調査して検出時のみ起票',
            enabled: true,
            cron_expr: '0 9 * * *',
            timezone: 'Asia/Tokyo',
            execution_mode: 'per_project',
            provider: 'claude',
            model: 'sonnet',
            prompt: '脆弱性を調べてください',
          },
        ],
        columns: [
          {
            id: 'in_review',
            label: '確認・レビュー待ち',
            hooks: [
              {
                id: 'codex-review',
                name: 'Codex 自動レビュー',
                enabled: true,
                action: 'launch_review',
                provider: 'codex',
                model: 'gpt-5.4',
                prompt: '差分レビュー',
              },
            ],
          },
        ],
      };

      sessionEvents = [
        { id: 1, session_id: sess.id, kind: 'user_prompt', payload: { text: body.prompt }, created_at: '2026-12-21T09:05:00Z' },
        {
          id: 2,
          session_id: sess.id,
          kind: 'assistant_message',
          payload: {
            text:
              '了解しました！2つの自動化を設定しました。\n\n```vp-workspace-actions\n{"actions":[{"type":"upsert_schedule"}]}\n```',
          },
          created_at: '2026-12-21T09:05:04Z',
        },
        {
          id: 3,
          session_id: sess.id,
          kind: 'workspace_actions',
          payload: {
            workspace_id: 'kw-auto-1',
            results: [
              { type: 'upsert_schedule', status: 'applied', summary: '定期実行「毎日の脆弱性チェック」を設定 (0 9 * * * · claude/sonnet)' },
              {
                type: 'upsert_trigger',
                status: 'applied',
                summary: 'トリガー「Codex 自動レビュー」を設定 <img src=x onerror="window.__xss=1">',
              },
            ],
          },
          created_at: '2026-12-21T09:05:05Z',
        },
      ];

      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ session: sess, workspace: workspaces[0] }),
      });
    });

    await page.route('**/api/v1/kanban/workspaces/kw-auto-1/schedules/vuln-daily/toggle', async (route) => {
      const body = route.request().postDataJSON();
      toggleCalls.push(`sched:${body.enabled}`);
      workspaces[0].schedules[0].enabled = Boolean(body.enabled);
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ workspace: workspaces[0], schedule: workspaces[0].schedules[0] }),
      });
    });

    await page.route('**/api/v1/kanban/workspaces/kw-auto-1/schedules/vuln-daily/run', async (route) => {
      runCalls.push('vuln-daily');
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          runs: [
            {
              id: 'run-1',
              workspace_id: 'kw-auto-1',
              workspace_name: workspaces[0].name,
              schedule_id: 'vuln-daily',
              schedule_name: '毎日の脆弱性チェック',
              trigger: 'manual',
              status: 'succeeded',
              provider: 'claude',
              summary: '手動実行を開始しました',
              created_at: '2026-12-21T09:10:00Z',
            },
          ],
        }),
      });
    });

    await page.route('**/api/v1/kanban/workspaces/kw-auto-1/schedules/vuln-daily', async (route) => {
      if (route.request().method() === 'DELETE') {
        deleteCalls.push('vuln-daily');
        workspaces[0].schedules = [];
        return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspace: workspaces[0] }) });
      }
      return route.continue();
    });

    await page.route('**/api/v1/kanban/workspaces/kw-auto-1/triggers/in_review/codex-review/toggle', async (route) => {
      const body = route.request().postDataJSON();
      toggleCalls.push(`trig:${body.enabled}`);
      workspaces[0].columns[0].hooks[0].enabled = Boolean(body.enabled);
      return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspace: workspaces[0] }) });
    });

    // 1. Open app and click the dedicated Workspace tab
    await page.goto('/');
    const wsNavBtn = page.getByTestId('nav-workspace');
    await expect(wsNavBtn).toBeVisible();
    await wsNavBtn.click();
    await expect(page.getByTestId('workspace-autopilot-page')).toBeVisible();

    // 2. Open New Workspace modal -> simple by default, advanced settings collapsed
    await page.getByTestId('workspace-create-btn').click();
    await expect(page.getByTestId('kanban-workspace-modal')).toBeVisible();
    await expect(page.getByTestId('workspace-template-selector')).toHaveCount(0);
    await expect(page.getByTestId('workspace-advanced-settings-toggle')).toBeVisible();

    await page.getByTestId('workspace-name-input').fill('自律運用 <b>ops</b>');
    await page.getByTestId('workspace-project-checkbox-proj-infra').check();

    // Multi-check registered harnesses & models (only filtered models shown: claude/sonnet, codex/gpt-5.4)
    await expect(page.getByTestId('model-choice-claude-sonnet')).toBeVisible();
    await expect(page.getByTestId('model-choice-claude-haiku')).toHaveCount(0); // filtered out by user settings
    await page.getByTestId('model-choice-claude-sonnet').check();
    await page.getByTestId('model-choice-codex-gpt-5.4').check();

    await page.getByTestId('workspace-save-btn').click();
    await expect(page.getByTestId('kanban-workspace-modal')).toHaveCount(0);

    expect(createdPayloads.length).toBe(1);
    expect(createdPayloads[0].schedules).toEqual([]);
    expect(createdPayloads[0].allowed_models).toEqual(
      expect.arrayContaining([
        expect.objectContaining({ provider: 'claude', model: 'sonnet' }),
        expect.objectContaining({ provider: 'codex', model: 'gpt-5.4' }),
      ])
    );

    // 3. Center chat interface is active; type automation intent and send
    await expect(page.getByTestId('workspace-chat-input')).toBeVisible();
    await page.getByTestId('workspace-chat-input').fill('毎朝9時に脆弱性チェック、レビュー待ちでCodex自動レビューを設定して');
    await page.getByTestId('workspace-chat-send-btn').click();

    // Assistant prose is rendered WITHOUT raw vp-workspace-actions JSON; structured action card IS rendered safely
    await expect(page.getByText('了解しました！2つの自動化を設定しました。')).toBeVisible();
    await expect(page.getByText('vp-workspace-actions')).toHaveCount(0);
    const actionsCard = page.getByTestId('workspace-actions-card');
    await expect(actionsCard).toBeVisible();
    await expect(actionsCard).toContainText('毎日の脆弱性チェック');

    // Verify XSS payload was NOT executed
    const xssTriggered = await page.evaluate(() => Boolean((window as any).__xss));
    expect(xssTriggered).toBe(false);

    // 4. Right side panel shows both automations (schedule + trigger) and Kanban summary
    const autoList = page.getByTestId('workspace-automations-list');
    await expect(autoList).toContainText('毎日の脆弱性チェック');
    await expect(autoList).toContainText('Codex 自動レビュー');

    // Toggle schedule OFF, run now, toggle trigger OFF, delete schedule
    await page.getByTestId('ws-schedule-toggle-vuln-daily').click();
    expect(toggleCalls).toContain('sched:false');

    await page.getByTestId('ws-schedule-run-vuln-daily').click();
    expect(runCalls).toContain('vuln-daily');

    await page.getByTestId('ws-trigger-toggle-in_review-codex-review').click();
    expect(toggleCalls).toContain('trig:false');

    await page.getByTestId('ws-schedule-delete-vuln-daily').click();
    expect(deleteCalls).toContain('vuln-daily');
    await expect(autoList).not.toContainText('毎日の脆弱性チェック');

    // 5. Kanban summary shows human handoff tasks and jumps to Kanban board
    const kanbanCard = page.getByTestId('workspace-kanban-summary');
    await expect(kanbanCard).toContainText('CVE-2026-1234 パッチ適用確認');
    await page.getByTestId('workspace-open-kanban-btn').click();
    await expect(page.getByTestId('kanban-workspace-bar')).toBeVisible();

    // And Kanban links right back to Workspace chat
    await page.getByTestId('kanban-open-workspace-chat-btn').click();
    await expect(page.getByTestId('workspace-autopilot-page')).toBeVisible();
  });
});
