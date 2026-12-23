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
  providers: ['shell', 'claude', 'codex', 'agy'],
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

test.describe('Kanban Workspace Schedules (Default Tasks, Existing Default-OFF, UI Toggle & Manual Run)', () => {
  test('populates template default schedules for new infra_ops workspace, validates cron, and persists custom schedules', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1366, height: 860 });

    const createdPayloads: any[] = [];
    const savedWorkspaces: any[] = [];

    await page.route('**/api/v1/auth/config', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(mockAuthConfig) })
    );
    await page.route('**/api/v1/auth/me', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ user: mockUser, has_password: true }) })
    );
    await page.routeWebSocket('**/api/v1/ws**', () => {});
    await page.route('**/api/v1/projects/remotes', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ remotes: {} }) })
    );
    await page.route('**/api/v1/projects', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: [infraProject] }) })
    );
    await page.route('**/api/v1/agents', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ agents: [mockAgent], releases: [] }) })
    );
    await page.route('**/api/v1/workspaces', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
    );
    await page.route('**/api/v1/sessions', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [] }) })
    );
    await page.route('**/api/v1/local-history**', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [], errors: [] }) })
    );
    await page.route('**/api/v1/notifications**', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ notifications: [], unread_count: 0 }) })
    );
    await page.route('**/api/v1/tasks', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: [] }) })
    );
    await page.route('**/api/v1/kanban/workspaces', async (route) => {
      if (route.request().method() === 'POST') {
        const body = route.request().postDataJSON();
        createdPayloads.push(body);
        const created = {
          id: 'kw-new-ops',
          ...body,
          schedules_seeded: true,
          position: 0,
          created_at: '2026-12-20T10:00:00Z',
          updated_at: '2026-12-20T10:00:00Z',
        };
        savedWorkspaces.push(created);
        await route.fulfill({ status: 201, contentType: 'application/json', body: JSON.stringify(created) });
        return;
      }
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: savedWorkspaces }) });
    });

    await page.goto('/#kanban');
    await page.getByTestId('kanban-new-workspace-btn').click();
    await expect(page.getByTestId('kanban-workspace-modal')).toBeVisible();
    await page.getByTestId('workspace-advanced-settings-toggle').click();

    // Select Infra Ops template -> pre-populates default schedules
    await page.getByTestId('workspace-template-infra_ops').click();
    await page.getByTestId('workspace-name-input').fill('本番脆弱性・運用ボード');
    await page.getByTestId('workspace-project-checkbox-proj-infra').check();

    const schedSection = page.getByTestId('workspace-schedule-section');
    await expect(schedSection).toBeVisible();

    // New infra_ops workspace enables core defaults (脆弱性調査, ステータス監視) and keeps optional ops health check OFF
    await expect(page.getByTestId('workspace-schedule-toggle-default-vuln-scan')).toHaveAttribute('aria-checked', 'true');
    await expect(page.getByTestId('workspace-schedule-toggle-default-status-monitor')).toHaveAttribute('aria-checked', 'true');
    await expect(page.getByTestId('workspace-schedule-toggle-default-ops-health-check')).toHaveAttribute('aria-checked', 'false');

    // Toggle ops health check ON and add a custom schedule
    await page.getByTestId('workspace-schedule-toggle-default-ops-health-check').click();
    await expect(page.getByTestId('workspace-schedule-toggle-default-ops-health-check')).toHaveAttribute('aria-checked', 'true');

    await page.getByTestId('workspace-add-custom-schedule-btn').click();
    const customRow = page.locator('[data-testid^="workspace-schedule-row-sched_"]').first();
    await expect(customRow).toBeVisible();

    // Invalid cron disables save and shows validation error
    await customRow.getByTestId('schedule-cron-input').fill('99 99 * * *');
    await expect(customRow.getByTestId('schedule-cron-error')).toBeVisible();
    await expect(page.getByTestId('workspace-save-btn')).toBeDisabled();

    // Fix cron + fill custom name/prompt -> save succeeds
    await customRow.getByTestId('schedule-name-input').fill('夜間コンプライアンス監査');
    await customRow.getByTestId('schedule-cron-input').fill('30 2 * * *');
    await customRow.getByTestId('schedule-provider-select').selectOption('codex');
    await customRow.getByTestId('schedule-prompt-input').fill('Check compliance policies across {{workspace.name}}');
    await expect(customRow.getByTestId('schedule-cron-error')).toHaveCount(0);
    await expect(page.getByTestId('workspace-save-btn')).toBeEnabled();

    await page.getByTestId('workspace-save-btn').click();
    await expect(page.getByTestId('kanban-workspace-modal')).toHaveCount(0);

    expect(createdPayloads.length).toBe(1);
    expect(createdPayloads[0].schedules).toHaveLength(4);
    const vuln = createdPayloads[0].schedules.find((s: any) => s.id === 'default-vuln-scan');
    const ops = createdPayloads[0].schedules.find((s: any) => s.id === 'default-ops-health-check');
    const custom = createdPayloads[0].schedules.find((s: any) => s.name === '夜間コンプライアンス監査');
    expect(vuln?.enabled).toBe(true);
    expect(ops?.enabled).toBe(true);
    expect(custom?.cron_expr).toBe('30 2 * * *');
    expect(custom?.provider).toBe('codex');
  });

  // @owasp OWASP-A05-05, ASVS-V01-06
  test('shows backfilled default tasks OFF on existing workspace, toggles ON/OFF via UI, triggers manual run, and escapes XSS safely', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1366, height: 860 });

    let existingWorkspace: any = {
      id: 'kw-existing-ops',
      project_id: '',
      project_ids: ['proj-infra'],
      project_cel: '',
      name: '既存インフラ運用',
      description: '脆弱性対応ワークスペース',
      github_repo: 'acme/infra-k8s',
      filter_cel: '',
      group_by_parent: false,
      default_sort: 'priority',
      columns: [
        { id: 'needs_attention', label: '異常・ロールバック', cel: 'status == "needs_attention"', color: 'rose' },
        { id: 'todo', label: '待機', cel: 'status == "todo"', color: 'sky' },
        { id: 'in_progress', label: '作業中', cel: 'status == "in_progress"', color: 'indigo' },
        { id: 'in_review', label: '確認・レビュー待ち', cel: 'status == "in_review"', color: 'amber' },
        { id: 'done', label: '完了', cel: 'status == "done"', color: 'emerald' },
      ],
      label_catalog: [{ name: 'kind:vuln', group: 'kind', color: 'rose', description: '脆弱性対応', exclusive: true, enabled: true }],
      skill_config: { enabled: true, rules: [] },
      sync_state: {},
      schedules_seeded: true,
      schedules: [
        {
          id: 'default-vuln-scan',
          name: '脆弱性調査',
          description: '依存パッケージ・CVE を定期調査し新規検出時のみ起票します',
          category: 'vulnerability',
          enabled: false,
          is_default: true,
          cron_expr: '0 9 * * *',
          timezone: 'Asia/Tokyo',
          execution_mode: 'per_project',
          prompt: 'Run vulnerability scan',
          cooldown_sec: 1800,
        },
        {
          id: 'default-status-monitor',
          name: 'ステータス監視',
          description: '異常枠・承認待ち・滞留タスクを定期監視します',
          category: 'status_monitor',
          enabled: false,
          is_default: true,
          cron_expr: '0 * * * *',
          timezone: 'Asia/Tokyo',
          execution_mode: 'workspace',
          prompt: 'Monitor workspace task statuses',
          cooldown_sec: 600,
        },
        {
          id: 'xss-check',
          name: 'Audit <img src=x onerror=alert(1)>',
          description: 'XSS safety test',
          category: 'custom',
          enabled: false,
          is_default: false,
          cron_expr: '0 3 * * *',
          timezone: 'Asia/Tokyo',
          execution_mode: 'workspace',
          prompt: 'echo ok',
          cooldown_sec: 60,
        },
      ],
      position: 0,
      created_at: '2026-12-01T00:00:00Z',
      updated_at: '2026-12-20T00:00:00Z',
    };

    const toggleCalls: Array<{ scheduleId: string; enabled: boolean }> = [];
    const runCalls: string[] = [];
    const scheduleRuns: any[] = [];

    await page.route('**/api/v1/auth/config', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(mockAuthConfig) })
    );
    await page.route('**/api/v1/auth/me', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ user: mockUser, has_password: true }) })
    );
    await page.routeWebSocket('**/api/v1/ws**', () => {});
    await page.route('**/api/v1/projects/remotes', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ remotes: {} }) })
    );
    await page.route('**/api/v1/projects', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: [infraProject] }) })
    );
    await page.route('**/api/v1/agents', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ agents: [mockAgent], releases: [] }) })
    );
    await page.route('**/api/v1/workspaces', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
    );
    await page.route('**/api/v1/sessions', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [] }) })
    );
    await page.route('**/api/v1/local-history**', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [], errors: [] }) })
    );
    await page.route('**/api/v1/notifications**', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ notifications: [], unread_count: 0 }) })
    );
    await page.route('**/api/v1/tasks', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: [] }) })
    );
    await page.route('**/api/v1/kanban/workspaces/*/schedule-runs**', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ runs: scheduleRuns }) })
    );
    await page.route('**/api/v1/kanban/workspaces/*/schedules/*/toggle', async (route) => {
      const m = route.request().url().match(/\/schedules\/([^/]+)\/toggle/);
      const scheduleId = m?.[1] || '';
      const body = route.request().postDataJSON();
      toggleCalls.push({ scheduleId, enabled: Boolean(body.enabled) });
      existingWorkspace = {
        ...existingWorkspace,
        schedules: existingWorkspace.schedules.map((s: any) =>
          s.id === scheduleId ? { ...s, enabled: Boolean(body.enabled) } : s
        ),
      };
      const updatedSched = existingWorkspace.schedules.find((s: any) => s.id === scheduleId);
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ workspace: existingWorkspace, schedule: updatedSched }),
      });
    });
    await page.route('**/api/v1/kanban/workspaces/*/schedules/*/run', async (route) => {
      const m = route.request().url().match(/\/schedules\/([^/]+)\/run/);
      const scheduleId = m?.[1] || '';
      runCalls.push(scheduleId);
      const sched = existingWorkspace.schedules.find((s: any) => s.id === scheduleId);
      const runRecord = {
        id: `srun-${runCalls.length}`,
        workspace_id: existingWorkspace.id,
        workspace_name: existingWorkspace.name,
        schedule_id: scheduleId,
        schedule_name: sched?.name || scheduleId,
        project_id: 'proj-infra',
        project_name: 'infra-k8s',
        trigger: 'manual',
        status: 'running',
        session_id: 'sess-sched-1',
        agent_id: 'agent-1',
        provider: 'claude',
        summary: 'Agent ops-box (claude) で定期タスクセッションを起動しました <script>window.__xss=1</script>',
        created_at: '2026-12-20T14:15:00Z',
      };
      scheduleRuns.unshift(runRecord);
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ runs: [runRecord] }),
      });
    });
    await page.route('**/api/v1/kanban/workspaces', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [existingWorkspace] }) })
    );

    await page.goto('/#kanban');
    await page.getByTestId('kanban-workspace-tab-kw-existing-ops').click();

    // Toolbar schedule button displays 0/3 (existing workspace defaults are all OFF)
    const schedBtn = page.getByTestId('kanban-schedules-btn');
    await expect(schedBtn).toBeVisible();
    await expect(schedBtn).toContainText('0/3');

    // Open Schedule Drawer
    await schedBtn.click();
    const drawer = page.getByTestId('kanban-schedule-drawer');
    await expect(drawer).toBeVisible();

    // Default tasks exist and are OFF by default
    await expect(drawer).toContainText('脆弱性調査');
    await expect(drawer).toContainText('ステータス監視');
    await expect(page.getByTestId('schedule-toggle-default-vuln-scan')).toHaveAttribute('aria-checked', 'false');
    await expect(page.getByTestId('schedule-toggle-default-status-monitor')).toHaveAttribute('aria-checked', 'false');

    // XSS payload in schedule name is rendered as harmless text
    await expect(drawer).toContainText('Audit <img src=x onerror=alert(1)>');
    expect(await page.evaluate(() => (window as any).__xss)).toBeUndefined();

    // Toggle 脆弱性調査 ON via UI switch
    await page.getByTestId('schedule-toggle-default-vuln-scan').click();
    await expect.poll(() => toggleCalls.length).toBe(1);
    expect(toggleCalls[0]).toEqual({ scheduleId: 'default-vuln-scan', enabled: true });
    await expect(page.getByTestId('schedule-toggle-default-vuln-scan')).toHaveAttribute('aria-checked', 'true');
    await expect(schedBtn).toContainText('1/3');

    // Toggle 脆弱性調査 back OFF
    await page.getByTestId('schedule-toggle-default-vuln-scan').click();
    await expect.poll(() => toggleCalls.length).toBe(2);
    expect(toggleCalls[1]).toEqual({ scheduleId: 'default-vuln-scan', enabled: false });
    await expect(page.getByTestId('schedule-toggle-default-vuln-scan')).toHaveAttribute('aria-checked', 'false');
    await expect(schedBtn).toContainText('0/3');

    // Manual "Run Now" triggers execution and displays escaped history record
    await page.getByTestId('schedule-run-now-default-status-monitor').click();
    await expect.poll(() => runCalls.length).toBe(1);
    expect(runCalls[0]).toBe('default-status-monitor');

    await expect(drawer).toContainText('実行中 1件');
    const runsList = page.getByTestId('schedule-runs-list');
    await expect(runsList).toContainText('ステータス監視');
    await expect(runsList).toContainText('running');
    await expect(runsList).toContainText('<script>window.__xss=1</script>');
    expect(await page.evaluate(() => (window as any).__xss)).toBeUndefined();
  });

  test('aligns schedule execution project with its assigned machine in modal and drawer', async ({ page }) => {
    await page.setViewportSize({ width: 1366, height: 860 });

    const macAgent = {
      ...mockAgent,
      id: 'agent-mac',
      name: 'mac-studio',
      hostname: 'mac-studio',
    };
    const linuxAgent = {
      ...mockAgent,
      id: 'agent-linux',
      name: 'linux-box',
      hostname: 'linux-box',
    };
    const macProject = {
      ...infraProject,
      id: 'proj-mac',
      name: 'mac-app',
      repo_path: '/Users/dev/mac-app',
      agent_id: 'agent-mac',
    };
    const linuxProject = {
      ...infraProject,
      id: 'proj-linux',
      name: 'linux-api',
      repo_path: '/workspace/linux-api',
      agent_id: 'agent-linux',
    };

    const createdPayloads: any[] = [];
    const savedWorkspaces: any[] = [];

    await page.route('**/api/v1/auth/config', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(mockAuthConfig) })
    );
    await page.route('**/api/v1/auth/me', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ user: mockUser, has_password: true }) })
    );
    await page.routeWebSocket('**/api/v1/ws**', () => {});
    await page.route('**/api/v1/projects/remotes', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ remotes: {} }) })
    );
    await page.route('**/api/v1/projects', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: [macProject, linuxProject] }) })
    );
    await page.route('**/api/v1/agents', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ agents: [macAgent, linuxAgent], releases: [] }) })
    );
    await page.route('**/api/v1/workspaces', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
    );
    await page.route('**/api/v1/sessions', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [] }) })
    );
    await page.route('**/api/v1/local-history**', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [], errors: [] }) })
    );
    await page.route('**/api/v1/notifications**', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ notifications: [], unread_count: 0 }) })
    );
    await page.route('**/api/v1/tasks', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: [] }) })
    );
    await page.route('**/api/v1/kanban/workspaces/*/schedule-runs**', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ runs: [] }) })
    );
    await page.route('**/api/v1/kanban/workspaces', async (route) => {
      if (route.request().method() === 'POST') {
        const body = route.request().postDataJSON();
        createdPayloads.push(body);
        const created = {
          id: 'kw-multi-host',
          ...body,
          schedules_seeded: true,
          position: 0,
          created_at: '2026-12-21T10:00:00Z',
          updated_at: '2026-12-21T10:00:00Z',
        };
        savedWorkspaces.push(created);
        await route.fulfill({ status: 201, contentType: 'application/json', body: JSON.stringify(created) });
        return;
      }
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: savedWorkspaces }) });
    });

    await page.goto('/#kanban');
    await page.getByTestId('kanban-new-workspace-btn').click();
    await expect(page.getByTestId('kanban-workspace-modal')).toBeVisible();
    await page.getByTestId('workspace-advanced-settings-toggle').click();

    await page.getByTestId('workspace-name-input').fill('マルチマシン運用');
    await page.getByTestId('workspace-project-checkbox-proj-mac').check();
    await page.getByTestId('workspace-project-checkbox-proj-linux').check();

    await page.getByTestId('workspace-add-custom-schedule-btn').click();
    const customRow = page.locator('[data-testid^="workspace-schedule-row-sched_"]').first();
    await expect(customRow).toBeVisible();

    await customRow.getByTestId('schedule-name-input').fill('Linux API チェック');
    await customRow.getByTestId('schedule-cron-input').fill('0 8 * * *');
    await customRow.getByTestId('schedule-prompt-input').fill('Check {{project.name}}');

    // Selecting proj-linux automatically binds schedule-agent-select to agent-linux
    const projectSelect = customRow.getByTestId('schedule-project-select');
    const agentSelect = customRow.getByTestId('schedule-agent-select');
    await projectSelect.selectOption('proj-linux');
    await expect(agentSelect).toHaveValue('agent-linux');

    // Switching to proj-mac automatically re-binds schedule-agent-select to agent-mac
    await projectSelect.selectOption('proj-mac');
    await expect(agentSelect).toHaveValue('agent-mac');

    // Manually choosing a conflicting machine shows validation error and disables save
    await agentSelect.selectOption('agent-linux');
    await expect(customRow.getByTestId('schedule-agent-error')).toBeVisible();
    await expect(page.getByTestId('workspace-save-btn')).toBeDisabled();

    // Restoring the matching machine clears the error and re-enables save
    await agentSelect.selectOption('agent-mac');
    await expect(customRow.getByTestId('schedule-agent-error')).toHaveCount(0);
    await expect(page.getByTestId('workspace-save-btn')).toBeEnabled();

    // Save workspace and verify aligned project_id & agent_id payload
    await page.getByTestId('workspace-save-btn').click();
    await expect(page.getByTestId('kanban-workspace-modal')).toHaveCount(0);

    expect(createdPayloads.length).toBe(1);
    const savedCustom = createdPayloads[0].schedules.find((s: any) => s.name === 'Linux API チェック');
    expect(savedCustom?.project_id).toBe('proj-mac');
    expect(savedCustom?.agent_id).toBe('agent-mac');

    // Open schedule drawer and confirm project & machine labels are visible
    await page.getByTestId('kanban-schedules-btn').click();
    const drawer = page.getByTestId('kanban-schedule-drawer');
    await expect(drawer).toBeVisible();
    await expect(drawer).toContainText('mac-app');
    await expect(drawer).toContainText('mac-studio');
  });
});
