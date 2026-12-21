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

const appProject = {
  id: 'proj-app',
  name: 'vibe-planet',
  repo_path: '/workspace/vibe-planet',
  repo_url: 'https://github.com/acme/vibe-planet.git',
  agent_id: 'agent-1',
  default_provider: 'claude',
  default_branch: 'main',
  created_at: '2026-01-01T00:00:00Z',
};

test.describe('Kanban Infra Ops 5-column flow, Workspace Labels & Skill Auto-Commit Sync', () => {
  // @owasp OWASP-A05-05, ASVS-V01-06
  test('configures 5-column infra_ops workspace with label/skill checkboxes, workspace-named skill preview, and repo auto-commit sync', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1366, height: 860 });

    const savedWorkspaces: any[] = [];
    const createdPayloads: any[] = [];
    const syncCalls: Array<{ id: string; body: any }> = [];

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
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: [infraProject, appProject] }) })
    );
    await page.route('**/api/v1/agents/*/models**', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ provider: 'claude', models: [] }) })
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
    await page.route('**/api/v1/kanban/workspaces/*/sync-skills', async (route) => {
      const match = route.request().url().match(/\/api\/v1\/kanban\/workspaces\/([^/]+)\/sync-skills/);
      const id = match?.[1] || '';
      const body = route.request().postDataJSON() || {};
      syncCalls.push({ id, body });
      const ws = savedWorkspaces.find((w) => w.id === id);
      const nextSyncState = {
        skill_name: 'vp-kanban-prod-infra',
        content_sha256: 'deadbeef1234',
        last_synced_at: '2026-12-20T10:00:00Z',
        repos: [
          {
            project_id: 'proj-infra',
            project_name: 'infra-k8s',
            skill_name: 'vp-kanban-prod-infra',
            skill_path: '.agents/skills/vp-kanban-prod-infra/SKILL.md',
            status: 'synced',
            sync_mode: 'commit',
            branch: 'main',
            commit_hash: 'cafebabe9999',
            synced_at: '2026-12-20T10:00:00Z',
          },
        ],
      };
      if (ws) ws.sync_state = nextSyncState;
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ workspace: ws, sync_state: nextSyncState }),
      });
    });
    await page.route('**/api/v1/kanban/workspaces', async (route) => {
      if (route.request().method() === 'POST') {
        const body = route.request().postDataJSON();
        createdPayloads.push(body);
        const created = {
          id: 'kw-ops-1',
          project_id: '',
          project_ids: body.project_ids || [],
          project_cel: body.project_cel || '',
          name: body.name,
          description: body.description || '',
          github_repo: body.github_repo || '',
          filter_cel: body.filter_cel || '',
          group_by_parent: Boolean(body.group_by_parent),
          default_sort: body.default_sort || '',
          columns: body.columns || [],
          label_catalog: body.label_catalog || [],
          skill_config: body.skill_config || {},
          sync_state: {
            skill_name: 'vp-kanban-prod-infra',
            content_sha256: 'abcd1234',
            last_synced_at: '2026-12-20T09:59:00Z',
            repos: [
              {
                project_id: 'proj-infra',
                project_name: 'infra-k8s',
                skill_name: 'vp-kanban-prod-infra',
                skill_path: '.agents/skills/vp-kanban-prod-infra/SKILL.md',
                status: 'synced',
                sync_mode: body.skill_config?.sync_mode || 'commit',
                branch: 'main',
                commit_hash: '11223344',
                synced_at: '2026-12-20T09:59:00Z',
              },
            ],
          },
          position: 0,
          created_at: '2026-12-20T09:59:00Z',
          updated_at: '2026-12-20T09:59:00Z',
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

    // 1. Select Infra Ops template -> 5 columns (abnormal separate + unified human review)
    await page.getByTestId('workspace-template-infra_ops').click();
    await expect(page.getByTestId('workspace-col-row-needs_attention')).toBeVisible();
    await expect(page.getByTestId('workspace-col-row-todo')).toBeVisible();
    await expect(page.getByTestId('workspace-col-row-in_progress')).toBeVisible();
    await expect(page.getByTestId('workspace-col-row-in_review')).toBeVisible();
    await expect(page.getByTestId('workspace-col-row-done')).toBeVisible();

    // 2. Typing ASCII Workspace name immediately reflects in skill name preview
    await page.getByTestId('workspace-name-input').fill('Production Infra Ops');
    await expect(page.getByTestId('workspace-skill-name-preview')).toContainText('vp-kanban-production-infra-ops');
    await expect(page.getByTestId('workspace-skill-path-preview')).toContainText(
      '.agents/skills/vp-kanban-production-infra-ops/SKILL.md'
    );

    // 3. Japanese Workspace name + custom slug override updates preview cleanly (and XSS payload stays plain text)
    await page.getByTestId('workspace-name-input').fill('本番インフラ運用 <img src=x onerror=alert(1)>');
    await page.getByTestId('workspace-skill-slug-input').fill('prod-infra');
    await expect(page.getByTestId('workspace-skill-name-preview')).toContainText('vp-kanban-prod-infra');

    // 4. Toggle project, label, skill rule, and auto-commit checkboxes
    await page.getByTestId('workspace-project-checkbox-proj-infra').check();
    await expect(page.getByTestId('workspace-label-checkbox-kind:vuln')).toBeChecked();
    await expect(page.getByTestId('workspace-label-checkbox-review:pre-update')).toBeChecked();
    await page.getByTestId('workspace-label-checkbox-kind:capacity').uncheck();

    await expect(page.getByTestId('workspace-skill-rule-checkbox-infra-vuln')).toBeChecked();
    await page.getByTestId('workspace-skill-auto-commit-checkbox').check();
    await page.getByTestId('workspace-skill-sync-mode-select').selectOption('commit_and_push');

    // 5. Save Workspace -> payload carries default_sort, label_catalog, skill_config
    await page.getByTestId('workspace-save-btn').click();
    await expect(page.getByTestId('kanban-workspace-modal')).toHaveCount(0);

    expect(createdPayloads.length).toBe(1);
    expect(createdPayloads[0].default_sort).toBe('priority');
    expect(createdPayloads[0].skill_config.enabled).toBe(true);
    expect(createdPayloads[0].skill_config.skill_slug).toBe('prod-infra');
    expect(createdPayloads[0].skill_config.auto_commit).toBe(true);
    expect(createdPayloads[0].skill_config.sync_mode).toBe('commit_and_push');
    const capLabel = createdPayloads[0].label_catalog.find((l: any) => l.name === 'kind:capacity');
    expect(capLabel?.enabled).toBe(false);

    // 6. Re-open Workspace Edit modal -> verify synced repo status & manual re-sync button
    await page.getByTestId('kanban-more-menu-btn').click();
    await page.getByTestId('kanban-edit-workspace-btn').click();
    await page.getByTestId('workspace-advanced-settings-toggle').click();
    await expect(page.getByTestId('workspace-sync-status-proj-infra')).toContainText('synced');
    await expect(page.getByTestId('workspace-sync-status-proj-infra')).toContainText('11223344');
    await page.getByTestId('workspace-sync-now-btn').click();
    await expect.poll(() => syncCalls.length).toBe(1);
    await expect(page.getByTestId('workspace-sync-status-proj-infra')).toContainText('cafebabe');
  });

  test('sorts unified human review queue by priority, swaps exclusive labels in 1 click, and performs rollback handoff', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1366, height: 860 });

    const opsWorkspace = {
      id: 'kw-ops',
      project_id: '',
      project_ids: ['proj-infra'],
      project_cel: '',
      name: 'Infra Ops',
      description: '統合インフラ運用',
      github_repo: 'acme/infra-k8s',
      filter_cel: '',
      group_by_parent: false,
      default_sort: 'priority',
      columns: [
        {
          id: 'needs_attention',
          label: '異常・ロールバック',
          cel: 'status == "needs_attention" || agent_status in ["failed", "cancelled"]',
          color: 'rose',
        },
        {
          id: 'todo',
          label: '待機',
          cel: 'status in ["backlog", "todo", "detected"] && !needs_attention && agent_status != "waiting_permission"',
          color: 'sky',
        },
        {
          id: 'in_progress',
          label: '作業中',
          cel: 'status in ["in_progress", "applying", "investigating"] && !needs_attention && agent_status != "waiting_permission"',
          color: 'indigo',
        },
        {
          id: 'in_review',
          label: '確認・レビュー待ち',
          cel: '(status in ["in_review", "plan_review", "verifying", "triage"] || agent_status == "waiting_permission") && status != "needs_attention" && !(agent_status in ["failed", "cancelled"])',
          color: 'amber',
        },
        {
          id: 'done',
          label: '完了',
          cel: 'status in ["done", "completed", "resolved"]',
          color: 'emerald',
        },
      ],
      label_catalog: [
        { name: 'kind:vuln', group: 'kind', color: 'rose', description: '脆弱性対応', exclusive: true, enabled: true },
        { name: 'review:triage', group: 'review', color: 'amber', description: 'トリアージ', exclusive: true, enabled: true },
        { name: 'review:pre-update', group: 'review', color: 'amber', description: '更新前レビュー', exclusive: true, enabled: true },
        { name: 'review:verify', group: 'review', color: 'violet', description: '動作確認', exclusive: true, enabled: true },
        { name: 'outcome:rolled-back', group: 'outcome', color: 'orange', description: '切り戻し済', exclusive: true, enabled: true },
      ],
      skill_config: { enabled: true, skill_slug: 'infra-ops', auto_commit: true, sync_mode: 'commit', rules: [] },
      sync_state: {},
      position: 0,
      created_at: '2026-12-20T00:00:00Z',
      updated_at: '2026-12-20T00:00:00Z',
    };

    const tasks: any[] = [
      {
        id: 't-low',
        project_id: 'proj-infra',
        title: 'Low priority drift check',
        description: '',
        status: 'in_review',
        priority: 'low',
        target_provider: 'claude',
        labels: ['review:triage'],
        position: 0,
        created_at: '2026-12-20T00:00:00Z',
        updated_at: '2026-12-20T00:00:00Z',
      },
      {
        id: 't-urgent-perm',
        project_id: 'proj-infra',
        title: 'Urgent CVE-2026-0001 pre-update approval',
        description: 'Needs Go/No-Go',
        status: 'in_progress',
        priority: 'urgent',
        target_provider: 'claude',
        labels: ['kind:vuln', 'review:triage'],
        position: 5,
        agent_status: 'waiting_permission',
        automation_note: 'Approval needed before patch apply',
        created_at: '2026-12-20T00:00:00Z',
        updated_at: '2026-12-20T00:00:00Z',
      },
      {
        id: 't-high',
        project_id: 'proj-infra',
        title: 'High priority cert rotation verify',
        description: '',
        status: 'in_review',
        priority: 'high',
        target_provider: 'claude',
        labels: ['review:verify'],
        position: 3,
        created_at: '2026-12-20T00:00:00Z',
        updated_at: '2026-12-20T00:00:00Z',
      },
      {
        id: 't-failed-rb',
        project_id: 'proj-infra',
        title: 'Prod ingress upgrade failed',
        description: 'CrashLoopBackOff after chart bump',
        status: 'needs_attention',
        priority: 'urgent',
        target_provider: 'claude',
        labels: ['kind:vuln', 'env:prod'],
        position: 0,
        agent_status: 'failed',
        automation_note: 'helm upgrade failed: readiness probe timeout',
        created_at: '2026-12-20T00:00:00Z',
        updated_at: '2026-12-20T00:00:00Z',
      },
    ];

    const updatedTasks: any[] = [];
    const createdTasks: any[] = [];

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
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: [infraProject, appProject] }) })
    );
    await page.route('**/api/v1/agents/*/models**', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ provider: 'claude', models: [] }) })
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
    await page.route('**/api/v1/tasks/*/attempts', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ attempts: [] }) })
    );
    await page.route('**/api/v1/tasks/*/hook-runs', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ runs: [] }) })
    );
    await page.route('**/api/v1/tasks/*', async (route) => {
      if (route.request().method() === 'PUT') {
        const id = route.request().url().split('/').pop() || '';
        const body = route.request().postDataJSON();
        const idx = tasks.findIndex((t) => t.id === id);
        if (idx >= 0) {
          tasks[idx] = { ...tasks[idx], ...body };
          updatedTasks.push(tasks[idx]);
          await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(tasks[idx]) });
          return;
        }
      }
      await route.continue();
    });
    await page.route('**/api/v1/tasks', async (route) => {
      if (route.request().method() === 'POST') {
        const body = route.request().postDataJSON();
        const created = { id: 't-followup-1', ...body, position: 0, created_at: '2026-12-20T01:00:00Z', updated_at: '2026-12-20T01:00:00Z' };
        tasks.push(created);
        createdTasks.push(created);
        await route.fulfill({ status: 201, contentType: 'application/json', body: JSON.stringify(created) });
        return;
      }
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks }) });
    });
    await page.route('**/api/v1/kanban/workspaces', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [opsWorkspace] }) })
    );

    await page.goto('/#kanban');
    await page.getByTestId('kanban-workspace-tab-kw-ops').click();

    // 1. waiting_permission goes to in_review (NOT needs_attention), while failed stays in needs_attention
    const abnormalCol = page.getByTestId('kanban-col-needs_attention');
    const reviewCol = page.getByTestId('kanban-col-in_review');
    await expect(abnormalCol).toContainText('Prod ingress upgrade failed');
    await expect(abnormalCol).not.toContainText('Urgent CVE-2026-0001 pre-update approval');

    // 2. Priority sort places urgent -> high -> low inside unified in_review column
    const reviewCards = reviewCol.locator('[data-testid^="task-card-"]');
    await expect(reviewCards).toHaveCount(3);
    await expect(reviewCards.nth(0)).toContainText('Urgent CVE-2026-0001 pre-update approval');
    await expect(reviewCards.nth(1)).toContainText('High priority cert rotation verify');
    await expect(reviewCards.nth(2)).toContainText('Low priority drift check');

    // 3. Exclusive label chip swaps review:triage -> review:pre-update in 1 click
    await page.getByTestId('task-card-t-urgent-perm').click();
    await page.getByTestId('task-edit-toggle-btn').click();
    await page.getByTestId('task-edit-label-chip-review:pre-update').click();
    await expect(page.getByTestId('task-edit-labels')).toHaveValue(/review:pre-update/);
    await expect(page.getByTestId('task-edit-labels')).not.toHaveValue(/review:triage/);
    await page.getByTestId('task-edit-save-btn').click();
    await expect.poll(() => updatedTasks.length).toBe(1);
    expect(updatedTasks[0].labels).toContain('review:pre-update');
    expect(updatedTasks[0].labels).not.toContain('review:triage');
    await page.getByTestId('task-drawer-close').click();

    // 4. Rollback handoff on abnormal task closes original with outcome:rolled-back and prefills linked follow-up modal
    await page.getByTestId('task-card-t-failed-rb').click();
    await page.getByTestId('task-rollback-handoff-btn').click();
    await expect.poll(() => updatedTasks.length).toBe(2);
    expect(updatedTasks[1].status).toBe('done');
    expect(updatedTasks[1].labels).toContain('outcome:rolled-back');

    // Prefilled New Task modal opens linked to original task with route:rollback and allows choosing target app project
    await expect(page.getByTestId('new-task-modal')).toBeVisible();
    await page.getByTestId('new-task-project-select').selectOption('proj-app');
    await page.getByTestId('new-task-submit-btn').click();
    await expect.poll(() => createdTasks.length).toBe(1);
    expect(createdTasks[0].project_id).toBe('proj-app');
    expect(createdTasks[0].parent_task_id).toBe('t-failed-rb');
    expect(createdTasks[0].labels).toContain('route:rollback');
  });

  test('provides visible sync mode label with info tip and accessible switch to opt out of skill placement', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 390, height: 844 });

    const savedWorkspaces: any[] = [];
    const createdPayloads: any[] = [];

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
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: [infraProject, appProject] }) })
    );
    await page.route('**/api/v1/agents/*/models**', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ provider: 'claude', models: [] }) })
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
          id: 'kw-no-skill-1',
          project_id: '',
          project_ids: body.project_ids || [],
          project_cel: body.project_cel || '',
          name: body.name,
          description: body.description || '',
          github_repo: body.github_repo || '',
          filter_cel: body.filter_cel || '',
          group_by_parent: Boolean(body.group_by_parent),
          default_sort: body.default_sort || '',
          columns: body.columns || [],
          label_catalog: body.label_catalog || [],
          skill_config: body.skill_config || {},
          sync_state: {},
          position: 0,
          created_at: '2026-12-21T04:00:00Z',
          updated_at: '2026-12-21T04:00:00Z',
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

    // 1. Skill placement switch is accessible (role="switch") and initially ON
    const skillSwitch = page.getByTestId('workspace-skill-enabled-switch');
    await expect(skillSwitch).toBeVisible();
    await expect(skillSwitch).toHaveAttribute('role', 'switch');
    await expect(skillSwitch).toHaveAttribute('aria-checked', 'true');

    // Skill placement info tip toggles open and closed
    const skillInfoBtn = page.getByTestId('workspace-skill-enabled-info-btn');
    await expect(skillInfoBtn).toHaveAttribute('aria-expanded', 'false');
    await expect(page.getByTestId('workspace-skill-enabled-info-tip')).toHaveCount(0);
    await skillInfoBtn.click();
    await expect(skillInfoBtn).toHaveAttribute('aria-expanded', 'true');
    await expect(page.getByTestId('workspace-skill-enabled-info-tip')).toBeVisible();
    await expect(page.getByTestId('workspace-skill-enabled-info-tip')).toContainText('.agents/skills/');
    await skillInfoBtn.click();
    await expect(page.getByTestId('workspace-skill-enabled-info-tip')).toHaveCount(0);

    // 2. Sync mode dropdown has a visible associated label and an information tip explaining the modes
    await expect(page.getByTestId('workspace-skill-sync-mode-label')).toBeVisible();
    await expect(page.getByLabel('スキル同期の反映方式', { exact: true })).toHaveValue('commit');

    const syncModeInfoBtn = page.getByTestId('workspace-skill-sync-mode-info-btn');
    await expect(syncModeInfoBtn).toHaveAttribute('aria-expanded', 'false');
    await expect(page.getByTestId('workspace-skill-sync-mode-info-tip')).toHaveCount(0);
    await syncModeInfoBtn.click();
    await expect(syncModeInfoBtn).toHaveAttribute('aria-expanded', 'true');
    const syncModeTip = page.getByTestId('workspace-skill-sync-mode-info-tip');
    await expect(syncModeTip).toBeVisible();
    await expect(syncModeTip).toContainText('ローカルコミットのみ');
    await expect(syncModeTip).toContainText('コミット & Push');
    await expect(syncModeTip).toContainText('専用ブランチへ Push & PR 作成');
    await expect(syncModeTip).toContainText('Push は行いません');
    await syncModeInfoBtn.click();
    await expect(page.getByTestId('workspace-skill-sync-mode-info-tip')).toHaveCount(0);

    // 3. Toggling the skill placement switch OFF hides repo skill configuration and preserves OFF across template change
    await skillSwitch.click();
    await expect(skillSwitch).toHaveAttribute('aria-checked', 'false');
    await expect(page.getByTestId('workspace-skill-slug-input')).toHaveCount(0);
    await expect(page.getByTestId('workspace-skill-sync-mode-select')).toHaveCount(0);
    await expect(page.getByTestId('workspace-skill-auto-commit-checkbox')).toHaveCount(0);

    await page.getByTestId('workspace-template-infra_ops').click();
    await expect(skillSwitch).toHaveAttribute('aria-checked', 'false');

    // 4. Save workspace with skill placement OFF -> persists skill_config.enabled = false
    await page.getByTestId('workspace-name-input').fill('Board Only Ops');
    await page.getByTestId('workspace-project-checkbox-proj-infra').check();
    await page.getByTestId('workspace-save-btn').click();
    await expect(page.getByTestId('kanban-workspace-modal')).toHaveCount(0);

    expect(createdPayloads.length).toBe(1);
    expect(createdPayloads[0].skill_config.enabled).toBe(false);

    // 5. Re-open edit modal -> switch remains OFF, and toggling it ON reveals skill settings again
    await page.getByTestId('kanban-more-menu-btn').click();
    await page.getByTestId('kanban-edit-workspace-btn').click();
    await expect(page.getByTestId('kanban-workspace-modal')).toBeVisible();
    await page.getByTestId('workspace-advanced-settings-toggle').click();
    await expect(page.getByTestId('workspace-skill-enabled-switch')).toHaveAttribute('aria-checked', 'false');
    await expect(page.getByTestId('workspace-skill-sync-mode-select')).toHaveCount(0);

    await page.getByTestId('workspace-skill-enabled-switch').click();
    await expect(page.getByTestId('workspace-skill-enabled-switch')).toHaveAttribute('aria-checked', 'true');
    await expect(page.getByTestId('workspace-skill-sync-mode-select')).toBeVisible();
  });
});
