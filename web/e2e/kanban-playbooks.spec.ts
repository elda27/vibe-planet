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

function makeInitialWorkspace() {
  return {
    id: 'kw-ops',
    owner_user_id: 'user-1',
    name: 'インフラ運用',
    description: '脆弱性・構成変更の標準運用ボード',
    project_ids: ['proj-infra'],
    matched_project_ids: ['proj-infra'],
    project_cel: '',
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
    label_catalog: [],
    skill_config: { enabled: false },
    sync_state: {},
    schedules: [],
    schedules_seeded: true,
    playbooks_seeded: true,
    playbooks: [
      {
        id: 'pb-vuln-remediation',
        name: '脆弱性対応フロー',
        description: '影響調査・バックアップ確認を経て安全に更新適用します',
        template_id: 'vuln-remediation',
        match_cel: '"kind:vuln" in labels',
        enabled: true,
        is_default: true,
        approval_count: 3,
        auto_pass_count: 2,
        approval_history: [
          {
            step_id: 'apply-update',
            condition_cel: '"kind:vuln" in labels && "env:dev" in labels && !("risk:breaking" in labels)',
            approved_count: 3,
            last_approved_at: '2026-12-22T09:00:00Z',
          },
        ],
        steps: [
          {
            id: 'impact-analysis',
            name: '影響・副作用調査',
            phase: 'investigating',
            gate_mode: 'auto',
            required_checks: ['依存関係の影響範囲を確認'],
            target_status: 'in_progress',
          },
          {
            id: 'backup-rollback',
            name: 'バックアップ・戻し手順確認',
            phase: 'pre-update',
            gate_mode: 'gate_if',
            gate_cel: '"env:prod" in labels || "risk:breaking" in labels',
            required_checks: ['バックアップ取得手順を確認'],
            target_status: 'in_progress',
          },
          {
            id: 'apply-update',
            name: '更新適用・テスト',
            phase: 'applying',
            gate_mode: 'human',
            required_checks: ['更新適用プランの最終承認'],
            auto_approve_patterns: [],
            target_status: 'in_progress',
          },
          {
            id: 'verify-close',
            name: '動作確認・完了',
            phase: 'verifying',
            gate_mode: 'auto',
            required_checks: ['ヘルスチェック合格'],
            target_status: 'done',
          },
        ],
      },
    ],
    allowed_models: [],
    position: 0,
    created_at: '2026-12-20T10:00:00Z',
    updated_at: '2026-12-20T10:00:00Z',
  };
}

function makeInitialTasks() {
  return [
    {
      id: 'task-vuln-1',
      project_id: 'proj-infra',
      title: 'CVE-2026-1001 lodash パッチ更新',
      description: 'lodash 4.17.21 -> 4.17.22',
      status: 'in_review',
      priority: 'high',
      position: 0,
      labels: ['kind:vuln', 'env:dev', 'severity:medium'],
      target_provider: 'claude',
      playbook_id: 'pb-vuln-remediation',
      playbook_step_id: 'apply-update',
      playbook_gate_state: 'waiting_approval',
      decision_brief: {
        summary: 'lodash パッチ更新',
        side_effects: '破壊的変更なし (patch)',
        backup_plan: 'package-lock.json で即時ロールバック可能',
        proposed_action: '4.17.22 へ更新してテスト実行',
        stop_reason: '常に人承認ゲート',
      },
      created_at: '2026-12-22T01:00:00Z',
      updated_at: '2026-12-22T01:00:00Z',
    },
    {
      id: 'task-vuln-2',
      project_id: 'proj-infra',
      title: 'CVE-2026-1002 express パッチ更新',
      description: 'express 4.21.0 -> 4.21.2',
      status: 'in_review',
      priority: 'high',
      position: 1,
      labels: ['kind:vuln', 'env:dev', 'severity:medium'],
      target_provider: 'claude',
      playbook_id: 'pb-vuln-remediation',
      playbook_step_id: 'apply-update',
      playbook_gate_state: 'waiting_approval',
      decision_brief: {
        summary: 'express セキュリティ修正',
        side_effects: '破壊的変更なし (patch)',
        backup_plan: 'ロックファイル巻き戻し可',
        proposed_action: '4.21.2 へ更新して単体テスト実行',
        stop_reason: '常に人承認ゲート',
      },
      created_at: '2026-12-22T02:00:00Z',
      updated_at: '2026-12-22T02:00:00Z',
    },
    {
      id: 'task-vuln-prod',
      project_id: 'proj-infra',
      title: 'CVE-2026-9999 openssl メジャー更新',
      description: '本番環境・破壊的変更あり',
      status: 'in_review',
      priority: 'urgent',
      position: 2,
      labels: ['kind:vuln', 'env:prod', 'risk:breaking', 'severity:critical'],
      target_provider: 'claude',
      playbook_id: 'pb-vuln-remediation',
      playbook_step_id: 'backup-rollback',
      playbook_gate_state: 'waiting_approval',
      decision_brief: {
        summary: 'openssl メジャー更新',
        side_effects: 'TLS 1.1 非推奨化による破壊的変更あり',
        backup_plan: '本番スナップショット事前取得が必要',
        proposed_action: 'メンテ窓で適用',
        stop_reason: '条件ゲート一致: env:prod || risk:breaking',
        detected_env: 'prod',
        env_evidence: 'deploy/k8s/prod/ingress.yaml を参照',
        questions: [
          {
            id: 'q-backup-method',
            title: '本番 Ingress / 証明書の事前バックアップ方式',
            context: 'openssl 更新前に現行の TLS Secret と Ingress 設定を退避します',
            options: [
              {
                id: 'k8s-secret-export',
                label: 'k8s TLS Secret と Ingress YAML を退避する',
                description: 'kubectl get で現行マニフェストをバックアップディレクトリへ保存',
                command: 'kubectl -n prod get ingress,secret -o yaml > /backups/prod-tls-pre-openssl.yaml',
                recommended: true,
              },
              {
                id: 'velero-snap',
                label: 'Velero で namespace 全体のスナップショットを取得',
                description: '所要時間約3分・クラスタ丸ごと巻き戻し可能',
                command: 'velero backup create prod-pre-openssl --include-namespaces prod',
              },
            ],
          },
          {
            id: 'scope',
            title: '適用範囲',
            options: [
              {
                id: 'pr_only',
                label: 'PR 作成までで止めて再確認する',
                description: '本番適用前に差分とテスト結果を確認',
                recommended: true,
              },
              {
                id: 'apply_now',
                label: 'そのままメンテ窓で適用する',
              },
            ],
          },
        ],
      },
      created_at: '2026-12-22T03:00:00Z',
      updated_at: '2026-12-22T03:00:00Z',
    },
    {
      id: 'task-vuln-unknown-env',
      project_id: 'proj-infra',
      title: 'CVE-2026-5555 環境未特定ライブラリ更新',
      description: 'コード解析で環境を特定できなかったタスク',
      status: 'in_review',
      priority: 'medium',
      position: 3,
      labels: ['kind:vuln', 'severity:medium'],
      target_provider: 'claude',
      playbook_id: 'pb-vuln-remediation',
      playbook_step_id: 'backup-rollback',
      playbook_gate_state: 'waiting_approval',
      decision_brief: {
        summary: '環境未特定のため要確認',
        side_effects: '破壊的変更なし',
        backup_plan: 'ロックファイル戻し',
        proposed_action: '対象環境を確認してから適用',
        stop_reason: '環境未特定のため人承認ゲート',
      },
      created_at: '2026-12-22T04:00:00Z',
      updated_at: '2026-12-22T04:00:00Z',
    },
    {
      id: 'task-legacy-note',
      project_id: 'proj-infra',
      title: 'CVE-2026-7777 既存テキスト形式タスク',
      description: '副作用: API互換性への影響なし\nバックアップ: Helm values の git revert で戻し可能\n対応案: v3.1.2 へパッチ更新',
      status: 'in_review',
      priority: 'medium',
      position: 4,
      labels: ['kind:vuln', 'env:dev'],
      target_provider: 'claude',
      automation_note: '調査完了・レビュー待ち',
      created_at: '2026-12-22T05:00:00Z',
      updated_at: '2026-12-22T05:00:00Z',
    },
  ];
}

test.describe('Kanban Playbook Pipeline, Batch Decision & Learning Promotion', () => {
  test('displays playbook progress on cards, edits gates & learns via Playbook drawer, and batch-approves tasks with rule promotion', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1366, height: 860 });

    let currentWorkspace = makeInitialWorkspace();
    let currentTasks = makeInitialTasks();
    const learnRequests: any[] = [];
    const batchRequests: any[] = [];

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
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: currentTasks }) })
    );
    await page.route('**/api/v1/kanban/workspaces/kw-ops/playbooks/suggestions', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          suggestions: [
            {
              playbook_id: 'pb-vuln-remediation',
              playbook_name: '脆弱性対応フロー',
              step_id: 'apply-update',
              step_name: '更新適用・テスト',
              condition_cel: '"kind:vuln" in labels && "env:dev" in labels && !("risk:breaking" in labels)',
              approved_count: 3,
              summary: '「脆弱性対応フロー / 更新適用・テスト」で同条件を 3 回承認済み。自動通過ルールに昇格できます',
            },
          ],
        }),
      })
    );
    await page.route('**/api/v1/kanban/workspaces/kw-ops/playbooks/*/steps/*/learn', async (route) => {
      const body = route.request().postDataJSON();
      learnRequests.push(body);
      const pb = currentWorkspace.playbooks[0];
      const st = pb.steps.find((s: any) => s.id === 'apply-update');
      if (st && body.add_auto_pattern) {
        st.auto_approve_patterns = [...(st.auto_approve_patterns || []), body.add_auto_pattern];
      }
      if (st && body.add_check) {
        st.required_checks = [...(st.required_checks || []), body.add_check];
      }
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ workspace: currentWorkspace, suggestions: [] }),
      });
    });
    await page.route('**/api/v1/kanban/workspaces/kw-ops/playbooks/batch-approve', async (route) => {
      const body = route.request().postDataJSON();
      batchRequests.push(body);
      const updatedTasks: any[] = [];
      currentTasks = currentTasks.map((t) => {
        if (body.task_ids.includes(t.id)) {
          const next = {
            ...t,
            status: 'in_progress',
            playbook_step_id: 'verify-close',
            playbook_gate_state: 'auto_running',
            decision_brief: { ...t.decision_brief, stop_reason: '' },
          };
          updatedTasks.push(next);
          return next;
        }
        return t;
      });
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          approved_count: updatedTasks.length,
          updated_tasks: updatedTasks,
          workspace: currentWorkspace,
          learned_rules: body.promote_auto_rule ? ['"kind:vuln" in labels && "env:dev" in labels && !("risk:breaking" in labels)'] : [],
          suggestions: [],
        }),
      });
    });
    await page.route('**/api/v1/kanban/workspaces/kw-ops', async (route) => {
      if (route.request().method() === 'PUT') {
        const body = route.request().postDataJSON();
        currentWorkspace = { ...currentWorkspace, ...body };
        await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(currentWorkspace) });
        return;
      }
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(currentWorkspace) });
    });
    await page.route('**/api/v1/kanban/workspaces', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [currentWorkspace] }) })
    );

    await page.goto('/#kanban');
    await page.getByRole('button', { name: /インフラ運用/ }).click();

    // 1. Cards show at-a-glance approval snapshot (without cluttered progress dot indicators)
    const prodSnap = page.getByTestId('task-approval-snapshot-task-vuln-prod');
    await expect(prodSnap).toBeVisible();
    await expect(prodSnap).toContainText('本番特定');
    await expect(prodSnap).toContainText('TLS 1.1 非推奨化による破壊的変更あり');
    await expect(prodSnap).toContainText('本番スナップショット事前取得が必要');

    // Legacy text-only task (no structured decision_brief) still extracts side effects / backup / action at a glance
    const legacySnap = page.getByTestId('task-approval-snapshot-task-legacy-note');
    await expect(legacySnap).toBeVisible();
    await expect(legacySnap).toContainText('API互換性への影響なし');
    await expect(legacySnap).toContainText('Helm values の git revert で戻し可能');

    // Open task detail drawer -> compact decision dock (collapsed by default like worktree review bar)
    await page.getByText('CVE-2026-9999 openssl メジャー更新').click();
    const taskDrawer = page.getByTestId('task-detail-drawer');
    await expect(taskDrawer).toBeVisible();
    // Confusing "フルChat" button must not be shown in status banner
    await expect(taskDrawer.getByText('フルChat')).toHaveCount(0);

    // Decision dock sits above the bottom composer, collapsed to a compact bar by default
    const decisionDock = taskDrawer.getByTestId('task-decision-dock');
    await expect(decisionDock).toBeVisible();
    const decisionToggle = decisionDock.getByTestId('task-decision-dock-toggle');
    await expect(decisionToggle).toHaveAttribute('aria-expanded', 'false');
    await expect(taskDrawer.getByTestId('task-execution-plan-review')).toHaveCount(0);

    const overlayComposer = taskDrawer.getByTestId('task-bottom-overlay-composer');
    await expect(overlayComposer).toBeVisible();

    // One-click expand reveals the full decision panel (approve / revise / reject + AI-generated options)
    await decisionToggle.click();
    await expect(decisionToggle).toHaveAttribute('aria-expanded', 'true');
    const planReview = taskDrawer.getByTestId('task-execution-plan-review');
    await expect(planReview).toBeVisible();
    await expect(planReview.getByTestId('plan-ask-questions')).toBeVisible();

    // Renders AI-generated task-specific questions & concrete commands instead of generic hardcoded options
    await expect(planReview).toContainText('本番 Ingress / 証明書の事前バックアップ方式');
    await expect(planReview).toContainText('kubectl -n prod get ingress,secret -o yaml > /backups/prod-tls-pre-openssl.yaml');
    await expect(planReview.getByTestId('plan-execution-boundary')).toBeVisible();

    // Per-question "Dig deeper (具体的には？)" collapses dock & populates input with a targeted follow-up without approving
    await planReview.getByTestId('plan-ask-dig-deeper-q-backup-method').click();
    await expect(taskDrawer.getByTestId('task-chat-input')).toBeFocused();
    await expect(taskDrawer.getByTestId('task-chat-input')).toHaveValue(/本番 Ingress \/ 証明書の事前バックアップ方式/);
    expect(batchRequests.length).toBe(0);

    // Re-open decision dock, choose AI-generated options, and approve
    await decisionToggle.click();
    await expect(planReview).toBeVisible();
    await planReview.getByTestId('plan-ask-opt-q-backup-method-velero-snap').click();
    await planReview.getByTestId('plan-ask-opt-scope-pr_only').click();
    await planReview.getByTestId('plan-approve-btn').click();
    await expect.poll(() => batchRequests.length).toBe(1);
    expect(batchRequests[0].task_ids).toEqual(['task-vuln-prod']);
    expect(batchRequests[0].note).toContain('Velero');
    expect(batchRequests[0].note).toContain('PR 作成まで');
    batchRequests.length = 0;
    await taskDrawer.getByTestId('task-drawer-close').click();
    await expect(taskDrawer).toBeHidden();

    // Quick approve directly on a card
    await page.getByTestId('task-quick-approve-task-legacy-note').click();
    await expect.poll(() => batchRequests.length).toBe(1);
    expect(batchRequests[0].task_ids).toEqual(['task-legacy-note']);
    batchRequests.length = 0;

    // 2. Open Playbook Drawer & verify pipeline + simulation + learning suggestion
    await page.getByTestId('kanban-playbooks-btn').click();
    const drawer = page.getByTestId('kanban-playbook-drawer');
    await expect(drawer).toBeVisible();
    await expect(drawer.getByTestId('playbook-simulation-summary')).toContainText('対象 5件');
    await expect(drawer.getByTestId('playbook-suggestion-0')).toBeVisible();

    // Promote learning suggestion -> updates auto_approve_patterns
    await drawer.getByTestId('playbook-suggestion-promote-0').click();
    expect(learnRequests.length).toBeGreaterThanOrEqual(1);
    expect(learnRequests[0].add_auto_pattern).toContain('"env:dev" in labels');

    // Close Playbook Drawer
    await drawer.getByTestId('playbook-drawer-close').click();
    await expect(drawer).toBeHidden();

    // 3. Open Batch Decision modal from in_review column / toolbar (remaining 3 review tasks)
    await page.getByTestId('kanban-batch-decision-btn').click();
    const batchModal = page.getByTestId('kanban-batch-decision-modal');
    await expect(batchModal).toBeVisible();
    await expect(batchModal).toContainText('破壊的変更なし (patch)');
    await expect(batchModal).toContainText('環境不明 (要確認)');

    // "Select low-risk only" must select ONLY explicitly code-analyzed non-prod (env:dev/staging) without high risk,
    // and must NOT select unknown-env tasks (fail-closed)
    await batchModal.getByTestId('batch-select-low-risk-btn').click();
    await expect(batchModal.getByTestId('batch-select-task-vuln-1')).toBeChecked();
    await expect(batchModal.getByTestId('batch-select-task-vuln-2')).toBeChecked();
    await expect(batchModal.getByTestId('batch-select-task-vuln-unknown-env')).not.toBeChecked();

    await batchModal.getByTestId('batch-promote-auto-checkbox').check();
    await batchModal.getByTestId('batch-add-check-input').fill('テスト全件パスを確認');
    await batchModal.getByTestId('batch-approve-submit').click();

    await expect(batchModal).toBeHidden();
    expect(batchRequests.length).toBe(1);
    expect(batchRequests[0].task_ids).toEqual(['task-vuln-1', 'task-vuln-2']);
    expect(batchRequests[0].promote_auto_rule).toBe(true);
    expect(batchRequests[0].add_check).toBe('テスト全件パスを確認');
  });
});
