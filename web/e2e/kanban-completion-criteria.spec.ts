import { expect, test } from '@playwright/test';

async function setupCompletionCriteriaMocks(page: import('@playwright/test').Page, initialTasks: any[]) {
  let tasksState = [...initialTasks];
  const createdPayloads: any[] = [];
  const updatedPayloads: Array<{ id: string; body: any }> = [];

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
            name: 'local-dev',
            hostname: 'dev',
            os: 'linux',
            arch: 'amd64',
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
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/sessions**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [] }) })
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
            playbooks: [],
            schedules: [],
            allowed_models: [],
          },
        ],
      }),
    })
  );
  await page.route('**/api/v1/kanban/workspaces/*/schedules**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ runs: [] }) })
  );
  await page.route('**/api/v1/kanban/workspaces/*/sessions', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [] }) })
  );
  await page.route('**/api/v1/kanban/workspaces/*/playbooks/suggestions', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ suggestions: [] }) })
  );
  await page.route('**/api/v1/tasks/*/attempts', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ attempts: [] }) })
  );
  await page.route('**/api/v1/tasks/*/hook-runs', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ runs: [] }) })
  );
  await page.route('**/api/v1/tasks**', async (route) => {
    const req = route.request();
    const url = req.url();
    if (req.method() === 'GET' && !url.includes('/attempts') && !url.includes('/hook-runs')) {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ tasks: tasksState }),
      });
    }
    if (req.method() === 'POST' && !url.includes('/move') && !url.includes('/attempts')) {
      const body = req.postDataJSON();
      createdPayloads.push(body);
      const created = {
        id: `task-created-${createdPayloads.length}`,
        project_id: body.project_id,
        title: body.title,
        description: body.description || '',
        status: body.status || 'todo',
        priority: body.priority || 'medium',
        position: 0,
        labels: body.labels || [],
        target_provider: body.target_provider || 'claude',
        decision_brief: body.decision_brief || {},
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      };
      tasksState = [created, ...tasksState];
      return route.fulfill({
        status: 201,
        contentType: 'application/json',
        body: JSON.stringify(created),
      });
    }
    if (req.method() === 'PUT') {
      const id = url.split('/api/v1/tasks/')[1]?.split('?')[0] || '';
      const body = req.postDataJSON();
      updatedPayloads.push({ id, body });
      tasksState = tasksState.map((t) =>
        t.id === id
          ? {
              ...t,
              ...body,
              decision_brief: body.decision_brief !== undefined ? body.decision_brief : t.decision_brief,
            }
          : t
      );
      const updated = tasksState.find((t) => t.id === id);
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify(updated),
      });
    }
    return route.continue();
  });
  await page.route('**/api/v1/events', (route) =>
    route.fulfill({ status: 200, contentType: 'text/event-stream', body: '' })
  );

  return { createdPayloads, updatedPayloads };
}

test('creates, displays, and edits task completion criteria on Kanban board', async ({ page }) => {
  const { createdPayloads, updatedPayloads } = await setupCompletionCriteriaMocks(page, [
    {
      id: 'task-existing-1',
      project_id: 'proj-1',
      title: '依存ライブラリのパッチ更新',
      description: '脆弱性のあるパッケージを最新パッチへ更新する',
      status: 'in_progress',
      priority: 'high',
      position: 0,
      labels: ['kind:vuln'],
      target_provider: 'claude',
      decision_brief: {
        summary: 'パッチ適用とテスト確認',
        completion_criteria: [
          'go.mod の依存を最新パッチへ更新する',
          'go test -race ./... が全件パスする',
        ],
        checks_completed: ['go.mod の依存を最新パッチへ更新する'],
      },
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
    },
  ]);

  await page.goto('/#kanban');
  await expect(page.getByText('依存ライブラリのパッチ更新')).toBeVisible();

  // 1. Create a new task with completion criteria
  await page.getByRole('button', { name: /New Task|新規タスク/i }).click();
  await expect(page.getByTestId('new-task-modal')).toBeVisible();
  await page.getByPlaceholder('Implement feature / fix bug...').fill('CI ワークフロー修正');
  await page.getByTestId('new-task-completion-criteria-input').fill('GitHub Actions 定義を修正する\nCI チェックがグリーンになる');
  await page.getByTestId('new-task-modal').getByRole('button', { name: /Create Task/i }).click();

  await expect.poll(() => createdPayloads.length).toBe(1);
  expect(createdPayloads[0].decision_brief?.completion_criteria).toEqual([
    'GitHub Actions 定義を修正する',
    'CI チェックがグリーンになる',
  ]);

  // 2. Open existing task and verify completion criteria checklist is displayed
  await page.getByText('依存ライブラリのパッチ更新').click();
  const criteriaCard = page.getByTestId('task-completion-criteria');
  await expect(criteriaCard).toBeVisible();
  await expect(criteriaCard).toContainText('go.mod の依存を最新パッチへ更新する');
  await expect(criteriaCard).toContainText('go test -race ./... が全件パスする');
  await expect(criteriaCard).toContainText('1 / 2');

  // 3. Edit completion criteria via edit modal and verify existing decision_brief fields are preserved
  await page.getByTestId('task-detail-drawer').getByRole('button', { name: /編集/ }).click();
  const editCriteria = page.getByTestId('task-edit-completion-criteria');
  await expect(editCriteria).toBeVisible();
  await editCriteria.fill('go.mod の依存を最新パッチへ更新する\ngo test -race ./... が全件パスする\n残件があれば別タスク起票する');
  await page.getByRole('button', { name: /保存/ }).click();

  await expect.poll(() => updatedPayloads.length).toBe(1);
  expect(updatedPayloads[0].body.decision_brief?.summary).toBe('パッチ適用とテスト確認');
  expect(updatedPayloads[0].body.decision_brief?.completion_criteria).toEqual([
    'go.mod の依存を最新パッチへ更新する',
    'go test -race ./... が全件パスする',
    '残件があれば別タスク起票する',
  ]);
  await expect(page.getByTestId('task-completion-criteria')).toContainText('残件があれば別タスク起票する');
});
