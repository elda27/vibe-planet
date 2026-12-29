import { expect, test } from '@playwright/test';

async function setupTaskDetailMocks(
  page: import('@playwright/test').Page,
  opts: {
    tasks: any[];
    sessions?: any[];
    workspaces?: any[];
    eventsBySession?: Record<string, any[]>;
    gitChanges?: any;
  }
) {
  let tasksState = [...opts.tasks];
  const promptCalls: Array<{ sessionId: string; body: any }> = [];
  const permissionCalls: Array<{ sessionId: string; body: any }> = [];
  const moveCalls: Array<{ taskId: string; body: any }> = [];
  const batchApproveCalls: any[] = [];

  await page.route('**/api/v1/auth/config', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ oidc_enabled: false, passkey_enabled: false, allow_registration: false }),
    })
  );
  await page.route('**/api/v1/auth/me', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        user: { id: 'u1', username: 'admin', display_name: 'Admin', role: 'admin', created_at: '2026-01-01T00:00:00Z' },
        has_password: true,
      }),
    })
  );
  await page.route('**/api/v1/settings/user', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        review: { auto_commit: false, filter_enabled: true },
        worktree: { location_mode: 'repo_dotdir' },
        models: {},
      }),
    })
  );
  await page.route('**/api/v1/notifications**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ notifications: [], unread_count: 0 }) })
  );
  await page.route('**/api/v1/agent-releases', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ releases: [] }) })
  );
  await page.route('**/api/v1/projects', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        projects: [
          {
            id: 'proj-1',
            agent_id: 'agent-1',
            name: 'vibe-planet',
            repo_path: '/workspace/vibe-planet',
            repo_url: 'https://github.com/org/vibe-planet.git',
            default_branch: 'main',
            default_provider: 'claude',
            created_at: '2026-01-01T00:00:00Z',
            updated_at: '2026-01-01T00:00:00Z',
          },
        ],
      }),
    })
  );
  await page.route('**/api/v1/agents', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        agents: [
          {
            id: 'agent-1',
            name: 'local-mac',
            hostname: 'mac',
            os: 'darwin',
            arch: 'arm64',
            version: '1.0.0',
            providers: ['claude', 'codex', 'shell'],
            allowed_roots: ['/workspace'],
            status: 'online',
            connection_mode: 'direct',
            created_at: '2026-01-01T00:00:00Z',
          },
        ],
      }),
    })
  );
  await page.route('**/api/v1/workspaces', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ workspaces: opts.workspaces || [] }),
    })
  );
  await page.route('**/api/v1/kanban/workspaces', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        workspaces: [
          {
            id: 'kw-1',
            name: 'Main Workspace',
            project_ids: ['proj-1'],
            columns: [],
            playbooks: [
              {
                id: 'pb-1',
                name: '標準レビュー',
                enabled: true,
                steps: [
                  { id: 'plan', name: '計画確認', gate_mode: 'human', target_status: 'in_review' },
                  { id: 'implement', name: '実装・検証', gate_mode: 'auto', target_status: 'in_progress' },
                ],
              },
            ],
            created_at: '2026-01-01T00:00:00Z',
            updated_at: '2026-01-01T00:00:00Z',
          },
        ],
      }),
    })
  );
  await page.route('**/api/v1/kanban/workspaces/kw-1/playbooks/batch-approve', async (route) => {
    const body = route.request().postDataJSON();
    batchApproveCalls.push(body);
    tasksState = tasksState.map((t) =>
      body.task_ids.includes(t.id) ? { ...t, status: 'in_progress', playbook_gate_state: 'auto_running' } : t
    );
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ approved_count: body.task_ids.length, updated_tasks: tasksState }),
    });
  });
  await page.route('**/api/v1/tasks/*/attempts', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ attempts: [] }) })
  );
  await page.route('**/api/v1/tasks/*/hook-runs', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ runs: [] }) })
  );
  await page.route('**/api/v1/tasks/*/move', async (route) => {
    const url = new URL(route.request().url());
    const match = url.pathname.match(/\/api\/v1\/tasks\/([^/]+)\/move/);
    const taskId = match?.[1] || '';
    const body = route.request().postDataJSON();
    moveCalls.push({ taskId, body });
    let updated: any = null;
    tasksState = tasksState.map((t) => {
      if (t.id === taskId) {
        updated = { ...t, status: body.status };
        return updated;
      }
      return t;
    });
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(updated || {}) });
  });
  await page.route('**/api/v1/tasks', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: tasksState }) })
  );
  await page.route('**/api/v1/sessions**', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ sessions: opts.sessions || [] }),
    })
  );
  await page.route('**/api/v1/sessions/local**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [] }) })
  );
  await page.route('**/api/v1/sessions/*/events**', (route) => {
    const url = new URL(route.request().url());
    const match = url.pathname.match(/\/api\/v1\/sessions\/([^/]+)\/events/);
    const sid = match?.[1] || '';
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ events: opts.eventsBySession?.[sid] || [] }),
    });
  });
  await page.route('**/api/v1/sessions/*/prompt', async (route) => {
    const url = new URL(route.request().url());
    const match = url.pathname.match(/\/api\/v1\/sessions\/([^/]+)\/prompt/);
    const sid = match?.[1] || '';
    const body = route.request().postDataJSON();
    promptCalls.push({ sessionId: sid, body });
    if (opts.eventsBySession?.[sid]) {
      opts.eventsBySession[sid].push({
        id: opts.eventsBySession[sid].length + 1,
        session_id: sid,
        kind: 'user_prompt',
        payload: { text: body.prompt || '' },
        created_at: '2026-12-29T00:05:00Z',
      });
    }
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ ok: true }) });
  });
  await page.route('**/api/v1/sessions/*/permission', async (route) => {
    const url = new URL(route.request().url());
    const match = url.pathname.match(/\/api\/v1\/sessions\/([^/]+)\/permission/);
    const sid = match?.[1] || '';
    const body = route.request().postDataJSON();
    permissionCalls.push({ sessionId: sid, body });
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ ok: true }) });
  });
  await page.route('**/api/v1/agents/*/git/changes**', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify(
        opts.gitChanges || {
          is_git_repo: true,
          repo_root: '/workspace/vibe-planet',
          branch: 'feat/kanban-detail',
          files: [
            {
              path: 'web/src/pages/KanbanPage.tsx',
              status: 'modified',
              additions: 24,
              deletions: 6,
              unstaged: true,
              staged: false,
              patch: '@@ -1,2 +1,2 @@\n-old\n+new\n',
            },
          ],
        }
      ),
    })
  );

  return { promptCalls, permissionCalls, moveCalls, batchApproveCalls };
}

test.describe('Kanban task detail unified timeline, worktree review dock, and collapsible decision dock', () => {
  test('uses ChatTimeline with collapsible activity + inline permission response, docks ChatReviewPanel & Decision bar above composer, and supports revise & reject', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 860 });
    const sid = 'sess-dock-1';
    const mocks = await setupTaskDetailMocks(page, {
      tasks: [
        {
          id: 'task-dock-1',
          project_id: 'proj-1',
          title: 'API レート制限ミドルウェアの追加',
          description: 'トークンバケット方式で IP ごとに制限を入れる',
          status: 'in_review',
          priority: 'high',
          position: 0,
          labels: ['kind:feature', 'env:dev'],
          target_provider: 'claude',
          active_session_id: sid,
          agent_status: 'waiting_permission',
          playbook_id: 'pb-1',
          playbook_step_id: 'plan',
          playbook_gate_state: 'waiting_approval',
          decision_brief: {
            detected_env: 'dev',
            env_evidence: 'deploy/dev/values.yaml',
            side_effects: '429 レスポンスを返すため既存クライアントのリトライ確認が必要',
            backup_plan: '環境変数 RATE_LIMIT_ENABLED=false で即時無効化可能',
            proposed_action: 'middleware/ratelimit.go を追加して dev 環境へ適用します',
            stop_reason: '方式選択の承認待ち',
            questions: [
              {
                id: 'q-algo',
                title: 'レート制限の適用方式',
                options: [
                  { id: 'inmem', label: 'メモリ内トークンバケット（単一インスタンス向け）', recommended: true },
                  { id: 'redis', label: 'Redis 共有スライディングウィンドウ（複数レプリカ対応）' },
                ],
              },
            ],
          },
          created_at: '2026-12-29T00:00:00Z',
          updated_at: '2026-12-29T00:00:00Z',
        },
      ],
      sessions: [
        {
          id: sid,
          agent_id: 'agent-1',
          task_id: 'task-dock-1',
          work_dir: '/workspace/vibe-planet',
          provider: 'claude',
          title: 'API レート制限ミドルウェアの追加',
          status: 'waiting_permission',
          prompt: 'レート制限を設計して実装してください',
          created_at: '2026-12-29T00:00:00Z',
          updated_at: '2026-12-29T00:02:00Z',
        },
      ],
      eventsBySession: {
        [sid]: [
          {
            id: 1,
            session_id: sid,
            kind: 'user_prompt',
            payload: { text: 'レート制限を設計して実装してください' },
            created_at: '2026-12-29T00:00:01Z',
          },
          {
            id: 2,
            session_id: sid,
            kind: 'tool_call',
            payload: { tool: 'edit_file', path: '/workspace/vibe-planet/web/src/pages/KanbanPage.tsx' },
            created_at: '2026-12-29T00:00:05Z',
          },
          {
            id: 3,
            session_id: sid,
            kind: 'assistant_message',
            payload: { text: '設計案とプロトタイプを作成しました。まずはメモリ内方式と Redis 方式のどちらで進めるか確認させてください。' },
            created_at: '2026-12-29T00:01:00Z',
          },
          {
            id: 4,
            session_id: sid,
            kind: 'permission_request',
            payload: {
              request_id: 'perm-1',
              tool_name: 'run_command',
              command: 'go test ./internal/middleware/...',
            },
            created_at: '2026-12-29T00:01:10Z',
          },
        ],
      },
    });

    await page.goto('/#kanban');
    await page.getByText('API レート制限ミドルウェアの追加').first().click();

    const drawer = page.getByTestId('task-detail-drawer');
    await expect(drawer).toBeVisible();

    // 1. ChatTimeline renders cleanly: assistant message is visible, raw "[tool_call]" dump is gone, and permission request is answerable inline
    const historyPanel = drawer.getByTestId('task-session-history');
    await expect(historyPanel).toContainText('設計案とプロトタイプを作成しました');
    await expect(historyPanel).not.toContainText('[tool_call]');
    await drawer.getByRole('button', { name: /許可 \(1回\)/ }).click();
    await expect.poll(() => mocks.permissionCalls.length).toBe(1);
    expect(mocks.permissionCalls[0].body.request_id).toBe('perm-1');
    expect(mocks.permissionCalls[0].body.approved).toBe(true);

    // 2. ChatReviewPanel (worktree/code changes) is docked right above composer, collapsed or expandable to inspect diffs
    const reviewPanel = drawer.getByTestId('chat-review-panel');
    await expect(reviewPanel).toBeVisible();
    await expect(reviewPanel).toContainText('vibe-planet');

    // 3. Decision dock sits alongside ChatReviewPanel above composer and is collapsed by default
    const decisionDock = drawer.getByTestId('task-decision-dock');
    await expect(decisionDock).toBeVisible();
    const toggleBtn = decisionDock.getByTestId('task-decision-dock-toggle');
    await expect(toggleBtn).toHaveAttribute('aria-expanded', 'false');
    await expect(drawer.getByTestId('task-execution-plan-review')).toHaveCount(0);

    // Verify dock order visually: historyPanel above decisionDock above composer
    const historyBox = await historyPanel.boundingBox();
    const dockBox = await decisionDock.boundingBox();
    const composerBox = await drawer.getByTestId('task-bottom-overlay-composer').boundingBox();
    expect(historyBox).not.toBeNull();
    expect(dockBox).not.toBeNull();
    expect(composerBox).not.toBeNull();
    expect(dockBox!.y).toBeGreaterThanOrEqual(historyBox!.y + historyBox!.height - 4);
    expect(composerBox!.y).toBeGreaterThanOrEqual(dockBox!.y + dockBox!.height - 4);

    // 4. One-click expand opens full decision panel with alternative option + revise (send back to AI) + reject (cancel)
    await toggleBtn.click();
    const planReview = drawer.getByTestId('task-execution-plan-review');
    await expect(planReview).toBeVisible();

    // Select alternative option and request revision -> sends feedback directly to AI session without approving
    await planReview.getByTestId('plan-ask-opt-q-algo-redis').click();
    await planReview.getByTestId('plan-decision-note-input').fill('本番は複数レプリカ構成なので Redis 方式で作り直してください');
    await planReview.getByTestId('plan-revise-btn').click();
    await expect.poll(() => mocks.promptCalls.length).toBe(1);
    expect(mocks.promptCalls[0].sessionId).toBe(sid);
    expect(mocks.promptCalls[0].body.prompt).toContain('Redis 共有スライディングウィンドウ');
    expect(mocks.promptCalls[0].body.prompt).toContain('本番は複数レプリカ構成なので Redis 方式で作り直してください');
    expect(mocks.batchApproveCalls.length).toBe(0);

    // 5. Re-expand and reject (cancel task) via inline confirmation
    await toggleBtn.click();
    await expect(planReview).toBeVisible();
    await planReview.getByTestId('plan-reject-btn').click();
    await planReview.getByTestId('plan-reject-confirm-btn').click();
    await expect.poll(() => mocks.moveCalls.length).toBe(1);
    expect(mocks.moveCalls[0]).toEqual({ taskId: 'task-dock-1', body: { status: 'cancelled', position: 0 } });
  });

  test('renders compact 1-line decision dock on mobile and expands into a bottom sheet on tap', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    const sid = 'sess-dock-mobile-1';
    await setupTaskDetailMocks(page, {
      tasks: [
        {
          id: 'task-dock-mobile',
          project_id: 'proj-1',
          title: 'モバイル確認用タスク',
          description: '',
          status: 'in_review',
          priority: 'medium',
          position: 0,
          labels: ['env:dev'],
          target_provider: 'claude',
          active_session_id: sid,
          agent_status: 'completed',
          decision_brief: {
            detected_env: 'dev',
            proposed_action: '依存パッケージをマイナーアップデートします',
          },
          created_at: '2026-12-29T00:00:00Z',
          updated_at: '2026-12-29T00:00:00Z',
        },
      ],
      sessions: [
        {
          id: sid,
          agent_id: 'agent-1',
          task_id: 'task-dock-mobile',
          work_dir: '/workspace/vibe-planet',
          provider: 'claude',
          title: 'モバイル確認用タスク',
          status: 'completed',
          prompt: '更新案を出してください',
          created_at: '2026-12-29T00:00:00Z',
          updated_at: '2026-12-29T00:01:00Z',
        },
      ],
      eventsBySession: {
        [sid]: [
          {
            id: 1,
            session_id: sid,
            kind: 'assistant_message',
            payload: { text: '更新案をまとめました。問題なければ承認してください。' },
            created_at: '2026-12-29T00:01:00Z',
          },
        ],
      },
    });

    await page.goto('/#kanban');
    await page.getByText('モバイル確認用タスク').first().click();

    const drawer = page.getByTestId('task-detail-drawer');
    const decisionDock = drawer.getByTestId('task-decision-dock');
    await expect(decisionDock).toBeVisible();
    const dockBox = await decisionDock.boundingBox();
    expect(dockBox).not.toBeNull();
    // Collapsed 1-line bar stays compact on mobile so the timeline remains spacious
    expect(dockBox!.height).toBeLessThanOrEqual(64);

    // Tap to expand into a bottom sheet
    await decisionDock.getByTestId('task-decision-dock-toggle').click();
    const sheet = page.getByTestId('task-decision-sheet');
    await expect(sheet).toBeVisible();
    await expect(sheet.getByTestId('plan-approve-btn')).toBeVisible();
    await expect(sheet.getByTestId('plan-revise-btn')).toBeVisible();
    await expect(sheet.getByTestId('plan-reject-btn')).toBeVisible();
  });
});
