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

const mockAgent = {
  id: 'agent-1',
  name: 'devbox-main',
  hostname: 'devbox-main',
  os: 'linux',
  arch: 'amd64',
  version: '1.0.0',
  providers: ['shell', 'agy', 'claude', 'codex'],
  allowed_roots: ['/home/dev/workspace'],
  status: 'online',
  connection_mode: 'mtls',
  created_at: '2026-01-01T00:00:00Z',
};

const mockPresets = [
  {
    id: 'env',
    name: '環境変数・シークレット設定 (.env / Terraform)',
    description: '.env ファイルや Terraform ステート等の機密設定を保護します。',
    patterns: ['.env', '.env.*', '*.env', '*.tfvars', 'terraform.tfstate'],
  },
  {
    id: 'private_keys',
    name: '秘密鍵・証明書・SSH 鍵',
    description: 'TLS/SSL 秘密鍵や SSH 鍵ファイルを弾きます。',
    patterns: ['*.pem', '*.key', 'id_rsa', 'id_ed25519'],
  },
  {
    id: 'cloud_credentials',
    name: 'クラウド・インフラ認証情報 (AWS / GCP / Azure / K8s)',
    description: 'クラウドプロバイダや Kubernetes の認証ファイルを保護します。',
    patterns: ['.aws/credentials', '*service-account*.json', '.kube/config'],
  },
];

const defaultUserReviewSettings = {
  auto_commit_on_apply: true,
  auto_commit_message_mode: 'auto',
  auto_commit_message_language: 'auto',
  auto_commit_message_provider: '',
  auto_commit_message_template: 'chore: apply reviewed changes ({count} files)',
  sensitive_filter_enabled: true,
  filter_new_files_only: true,
  disabled_preset_categories: [] as string[],
  custom_deny_patterns: [] as string[],
  custom_allow_patterns: [] as string[],
};

const sampleTSPatch = `diff --git a/src/greet.ts b/src/greet.ts
index 1111111..2222222 100644
--- a/src/greet.ts
+++ b/src/greet.ts
@@ -1,3 +1,5 @@
 export function greet(name: string): string {
-  return "Hello " + name;
+  const trimmed = name.trim();
+  return \`Hello, \${trimmed}!\`;
 }`;

const sampleEnvPatch = `diff --git a/.env b/.env
new file mode 100644
--- /dev/null
+++ b/.env
@@ -0,0 +1,2 @@
+OPENAI_API_KEY=sk-secret-value
+DATABASE_URL=postgres://user:pass@localhost/db`;

async function setupBaseMocks(page: Page) {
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
  await page.route('**/api/v1/projects', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: [] }) })
  );
  await page.route('**/api/v1/agents', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ agents: [mockAgent], releases: [] }),
    })
  );
  await page.route('**/api/v1/agents/*/models**', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ provider: 'claude', models: [], source: 'live' }),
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
}

test.describe('Chat code review (Apply / Revert / Highlighted Diff) & User Review Settings', () => {
  test('chat view displays changed files with highlighted diff viewer, apply with filter warning, and revert', async ({
    page,
  }) => {
    await setupBaseMocks(page);

    const session = {
      id: 'sess-review-1',
      agent_id: 'agent-1',
      provider: 'claude',
      model: 'sonnet',
      title: 'Refactor greeter',
      status: 'completed',
      prompt: 'Improve greet function',
      work_dir: '/home/dev/workspace',
      created_at: '2026-12-15T01:00:00Z',
      updated_at: '2026-12-15T01:05:00Z',
    };

    let currentFiles = [
      {
        path: 'src/greet.ts',
        status: 'modified',
        staged: false,
        unstaged: true,
        is_new: false,
        additions: 2,
        deletions: 1,
        patch: sampleTSPatch,
        blocked: false,
      },
      {
        path: '.env',
        status: 'untracked',
        staged: false,
        unstaged: true,
        is_new: true,
        additions: 2,
        deletions: 0,
        patch: sampleEnvPatch,
        blocked: true,
        block_category: 'env',
        block_reason: '環境変数・シークレット設定 (.env / Terraform)',
        block_rule: '.env',
      },
    ];

    let applyRequests: any[] = [];
    let revertRequests: any[] = [];

    await page.route('**/api/v1/sessions', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ sessions: [session] }),
      })
    );
    await page.route('**/api/v1/sessions/sess-review-1/events**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          events: [
            {
              id: 1,
              session_id: 'sess-review-1',
              kind: 'user_prompt',
              payload: { text: 'Improve greet function' },
              created_at: '2026-12-15T01:00:00Z',
            },
            {
              id: 2,
              session_id: 'sess-review-1',
              kind: 'assistant_message',
              payload: { text: 'Updated `src/greet.ts`.' },
              created_at: '2026-12-15T01:02:00Z',
            },
          ],
        }),
      })
    );
    await page.route('**/api/v1/settings/user', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ review: defaultUserReviewSettings, presets: mockPresets }),
      })
    );
    await page.route('**/api/v1/agents/agent-1/git/changes**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          is_git_repo: true,
          repo_root: '/home/dev/workspace',
          branch: 'main',
          files: currentFiles,
        }),
      })
    );
    await page.route('**/api/v1/agents/agent-1/git/apply', async (route) => {
      const body = route.request().postDataJSON();
      applyRequests.push(body);
      const requested: string[] = body.paths || [];
      const blocked = requested.includes('.env')
        ? [
            {
              path: '.env',
              category: 'env',
              reason: '環境変数・シークレット設定 (.env / Terraform)',
              rule: '.env',
            },
          ]
        : [];
      const applied = requested.filter((p) => p !== '.env');
      if (applied.includes('src/greet.ts')) {
        currentFiles = currentFiles.filter((f) => f.path !== 'src/greet.ts');
      }
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          applied_paths: applied,
          committed: applied.length > 0,
          commit_hash: applied.length > 0 ? 'abc1234' : '',
          commit_message: 'feat(greet): trim name before formatting greeting',
          blocked_files: blocked,
        }),
      });
    });
    await page.route('**/api/v1/agents/agent-1/git/revert', async (route) => {
      const body = route.request().postDataJSON();
      revertRequests.push(body);
      const reverted: string[] = body.paths || [];
      currentFiles = currentFiles.filter((f) => !reverted.includes(f.path));
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ reverted_paths: reverted }),
      });
    });

    await page.goto('/#chat/s/sess-review-1');

    // Review panel appears collapsed for unattributed working-tree changes, then expands on click
    const reviewPanel = page.getByTestId('chat-review-panel');
    await expect(reviewPanel).toBeVisible();
    const toggle = reviewPanel.getByTestId('review-panel-toggle');
    await expect(toggle).toHaveAttribute('aria-expanded', 'false');
    await toggle.click();
    await expect(toggle).toHaveAttribute('aria-expanded', 'true');
    await expect(reviewPanel.getByText('src/greet.ts')).toBeVisible();
    await expect(reviewPanel.getByText('.env', { exact: true })).toBeVisible();
    await expect(reviewPanel.getByText(/フィルタ除外/)).toBeVisible();

    // Open code-highlighted Diff viewer for src/greet.ts
    const greetRow = page.getByTestId('review-file-row-src/greet.ts');
    await greetRow.getByRole('button', { name: 'Diff' }).click();

    const diffModal = page.getByTestId('code-diff-modal');
    await expect(diffModal).toBeVisible();
    await expect(diffModal.getByText('typescript', { exact: false })).toBeVisible();
    // Verify syntax highlighting tokens (.hljs-keyword etc.) exist inside rendered diff code
    await expect(diffModal.locator('.hljs-keyword').first()).toBeVisible();
    await expect(diffModal.getByText('const trimmed = name.trim();')).toBeVisible();

    // Switch to another file (.env) from the sidebar file list inside the Diff modal
    await diffModal.getByRole('button', { name: /\.env/ }).click();
    await expect(diffModal.getByText('OPENAI_API_KEY=sk-secret-value')).toBeVisible();
    await expect(diffModal.getByText(/自動フィルタにより Apply \/ コミット対象から除外されています/)).toBeVisible();
    await expect(diffModal.getByRole('button', { name: /Apply/ })).toBeDisabled();

    // Switch back to src/greet.ts from the sidebar file list
    await diffModal.getByRole('button', { name: /src\/greet\.ts/ }).click();
    await expect(diffModal.getByText('const trimmed = name.trim();')).toBeVisible();
    await expect(diffModal.getByRole('button', { name: /Apply/ })).toBeEnabled();

    // Close modal
    await diffModal.getByRole('button', { name: /閉じる|Close/ }).click();
    await expect(diffModal).toBeHidden();

    // Apply All commits safe file and reports .env blocked by filter
    await reviewPanel.getByRole('button', { name: /Apply All|すべて Apply/ }).click();
    await expect.poll(() => applyRequests.length).toBe(1);
    await expect(reviewPanel.getByText(/abc1234/)).toBeVisible();
    await expect(reviewPanel.getByText(/feat\(greet\): trim name before formatting greeting/)).toBeVisible();
    await expect(reviewPanel.getByRole('listitem').filter({ hasText: '.env' })).toBeVisible();

    // Revert remaining .env file
    const envRow = page.getByTestId('review-file-row-.env');
    await envRow.getByRole('button', { name: 'Revert' }).click();
    await expect.poll(() => revertRequests.length).toBe(1);
    expect(revertRequests[0].paths).toEqual(['.env']);
  });

  test('user settings page allows configuring auto-commit and suspicious file filter presets', async ({
    page,
  }) => {
    await setupBaseMocks(page);

    let savedPayload: any = null;
    let currentSettings = {
      ...defaultUserReviewSettings,
      auto_commit_on_apply: false,
    };

    await page.route('**/api/v1/sessions', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [] }) })
    );
    await page.route('**/api/v1/settings/user', async (route) => {
      if (route.request().method() === 'PUT') {
        savedPayload = route.request().postDataJSON();
        currentSettings = { ...currentSettings, ...savedPayload.review };
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ review: currentSettings, presets: mockPresets }),
        });
      }
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ review: currentSettings, presets: mockPresets }),
      });
    });

    await page.goto('/#settings/review');

    // Auto-commit toggle and filter switches visible
    const autoCommitSwitch = page.getByRole('switch', { name: /Apply 時に自動で Git コミット/ });
    await expect(autoCommitSwitch).toBeVisible();
    await expect(autoCommitSwitch).toHaveAttribute('aria-checked', 'false');

    // Enable auto-commit
    await autoCommitSwitch.click();
    await expect(autoCommitSwitch).toHaveAttribute('aria-checked', 'true');

    // Commit message generation mode options are visible (AI auto-gen selected by default)
    await expect(page.getByRole('button', { name: /AI で自動生成/ })).toHaveAttribute('aria-pressed', 'true');
    await page.getByLabel(/コミットメッセージの言語/).selectOption('ja');

    // Preset categories displayed
    await expect(page.getByText('環境変数・シークレット設定 (.env / Terraform)')).toBeVisible();
    await expect(page.getByText('秘密鍵・証明書・SSH 鍵')).toBeVisible();

    // Live filter test input verifies .env is blocked and .env.example is allowed
    const testInput = page.getByPlaceholder(/ファイルパスを入力/);
    await testInput.fill('.env');
    await expect(page.getByTestId('filter-test-result')).toContainText(/ブロック|除外/);
    await testInput.fill('.env.example');
    await expect(page.getByTestId('filter-test-result')).toContainText(/許可/);

    // Add custom deny pattern & save
    const denyTextarea = page.getByLabel(/カスタムブロックパターン/);
    await denyTextarea.fill('*.secret.local');
    await page.getByRole('button', { name: /設定を保存/ }).click();

    await expect.poll(() => Boolean(savedPayload)).toBe(true);
    expect(savedPayload.review.auto_commit_on_apply).toBe(true);
    expect(savedPayload.review.auto_commit_message_mode).toBe('auto');
    expect(savedPayload.review.auto_commit_message_language).toBe('ja');
    expect(savedPayload.review.custom_deny_patterns).toEqual(['*.secret.local']);
    await expect(page.getByText(/保存しました/)).toBeVisible();
  });

  test('infers multiple repositories from write-only tool calls in a non-git parent workDir and operates per repo', async ({
    page,
  }) => {
    await setupBaseMocks(page);

    const session = {
      id: 'sess-multi-repo-1',
      agent_id: 'agent-1',
      provider: 'agy',
      model: 'gemini-4-neon',
      title: 'Fix alpha and beta together',
      prompt: 'Fix both repos',
      work_dir: '/home/dev/workspace',
      status: 'completed',
      created_at: '2026-06-01T11:00:00Z',
      updated_at: '2026-06-01T11:05:00Z',
    };

    let alphaFiles = [
      {
        path: 'src/app.ts',
        status: 'modified',
        staged: false,
        unstaged: true,
        is_new: false,
        additions: 1,
        deletions: 1,
        patch: 'diff --git a/src/app.ts b/src/app.ts\n--- a/src/app.ts\n+++ b/src/app.ts\n@@ -1 +1 @@\n-old\n+new\n',
      },
      {
        path: 'src/unrelated.ts',
        status: 'modified',
        staged: false,
        unstaged: true,
        is_new: false,
        additions: 2,
        deletions: 0,
        patch: 'diff --git a/src/unrelated.ts b/src/unrelated.ts\n--- a/src/unrelated.ts\n+++ b/src/unrelated.ts\n@@ -1 +1,3 @@\n keep\n+a\n+b\n',
      },
    ];
    let betaFiles = [
      {
        path: 'cmd/main.go',
        status: 'untracked',
        staged: false,
        unstaged: true,
        is_new: true,
        additions: 2,
        deletions: 0,
        patch: 'diff --git a/cmd/main.go b/cmd/main.go\nnew file mode 100644\n--- /dev/null\n+++ b/cmd/main.go\n@@ -0,0 +1,2 @@\n+package main\n+func main() {}\n',
      },
    ];

    const seenTouchedPaths: string[][] = [];
    const applyRequests: any[] = [];
    const revertRequests: any[] = [];

    await page.route('**/api/v1/sessions', (route) =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [session] }) })
    );
    await page.route('**/api/v1/sessions/sess-multi-repo-1/events**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          events: [
            {
              id: 1,
              session_id: 'sess-multi-repo-1',
              kind: 'user_prompt',
              payload: { text: 'Fix both repos' },
              created_at: '2026-06-01T11:00:00Z',
            },
            {
              id: 2,
              session_id: 'sess-multi-repo-1',
              kind: 'tool_call',
              payload: {
                tool: 'read_file',
                kind: 'read',
                command: '/home/dev/workspace/repo-readonly/secret.ts',
                paths: ['/home/dev/workspace/repo-readonly/secret.ts'],
              },
              created_at: '2026-06-01T11:00:05Z',
            },
            {
              id: 3,
              session_id: 'sess-multi-repo-1',
              kind: 'tool_call',
              payload: {
                tool: 'edit_file',
                kind: 'edit',
                command: '/home/dev/workspace/repo-alpha/src/app.ts',
                paths: ['/home/dev/workspace/repo-alpha/src/app.ts'],
              },
              created_at: '2026-06-01T11:00:10Z',
            },
            {
              id: 4,
              session_id: 'sess-multi-repo-1',
              kind: 'tool_call',
              payload: {
                tool: 'write_file',
                kind: 'edit',
                command: '{"Path":"repo-beta/cmd/main.go","Content":"package main"}',
              },
              created_at: '2026-06-01T11:00:15Z',
            },
            {
              id: 5,
              session_id: 'sess-multi-repo-1',
              kind: 'assistant_message',
              payload: { text: 'Updated both repositories.' },
              created_at: '2026-06-01T11:00:20Z',
            },
          ],
        }),
      })
    );
    await page.route('**/api/v1/settings/user', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ review: defaultUserReviewSettings, presets: mockPresets }),
      })
    );
    await page.route('**/api/v1/agents/agent-1/git/changes**', (route) => {
      const url = new URL(route.request().url());
      const touched = url.searchParams.getAll('touched_path');
      seenTouchedPaths.push(touched);
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          is_git_repo: true,
          repo_root: '/home/dev/workspace/repo-alpha',
          branch: 'main',
          files: alphaFiles,
          repos: [
            {
              is_git_repo: true,
              repo_root: '/home/dev/workspace/repo-alpha',
              branch: 'main',
              files: alphaFiles,
            },
            {
              is_git_repo: true,
              repo_root: '/home/dev/workspace/repo-beta',
              branch: 'feat/beta',
              files: betaFiles,
            },
          ],
        }),
      });
    });
    await page.route('**/api/v1/agents/agent-1/git/apply', async (route) => {
      const body = route.request().postDataJSON();
      applyRequests.push(body);
      if (body.work_dir === '/home/dev/workspace/repo-alpha') {
        alphaFiles = alphaFiles.filter((f) => !(body.paths || []).includes(f.path));
      } else if (body.work_dir === '/home/dev/workspace/repo-beta') {
        betaFiles = betaFiles.filter((f) => !(body.paths || []).includes(f.path));
      }
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          applied_paths: body.paths || [],
          committed: true,
          commit_hash: 'def5678',
          blocked_files: [],
        }),
      });
    });
    await page.route('**/api/v1/agents/agent-1/git/revert', async (route) => {
      const body = route.request().postDataJSON();
      revertRequests.push(body);
      if (body.work_dir === '/home/dev/workspace/repo-beta') {
        betaFiles = betaFiles.filter((f) => !(body.paths || []).includes(f.path));
      }
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ reverted_paths: body.paths || [] }),
      });
    });

    await page.goto('/#chat/s/sess-multi-repo-1');

    // WorkDir chip is prominently visible in the conversation header
    const workdirChip = page.getByTestId('conversation-workdir');
    await expect(workdirChip).toBeVisible();
    await expect(workdirChip).toHaveAttribute('title', '/home/dev/workspace');

    // Review panel infers both repos and excludes read_file repo
    const reviewPanel = page.getByTestId('chat-review-panel');
    await expect(reviewPanel).toBeVisible();
    await expect(reviewPanel.getByTestId('review-multi-repo-badge')).toContainText('2 repos');

    const latestTouched = seenTouchedPaths[seenTouchedPaths.length - 1] || [];
    expect(latestTouched).toContain('/home/dev/workspace/repo-alpha/src');
    expect(latestTouched).toContain('/home/dev/workspace/repo-beta/cmd');
    expect(latestTouched.some((p) => p.includes('repo-readonly'))).toBe(false);

    // Default session-scoped filter shows only files written in this conversation
    const alphaSection = reviewPanel.getByTestId('review-repo-section-repo-alpha');
    const betaSection = reviewPanel.getByTestId('review-repo-section-repo-beta');
    await expect(alphaSection.getByText('src/app.ts')).toBeVisible();
    await expect(alphaSection.getByText('src/unrelated.ts')).toBeHidden();
    await expect(betaSection.getByText('cmd/main.go')).toBeVisible();

    // Switching scope to "all" reveals unrelated dirty files in repo-alpha
    await reviewPanel.getByTestId('review-scope-all').click();
    await expect(alphaSection.getByText('src/unrelated.ts')).toBeVisible();
    await reviewPanel.getByTestId('review-scope-session').click();
    await expect(alphaSection.getByText('src/unrelated.ts')).toBeHidden();

    // Apply only repo-alpha via its per-repo Apply button
    await alphaSection.getByRole('button', { name: 'Apply Repo' }).click();
    await expect.poll(() => applyRequests.length).toBe(1);
    expect(applyRequests[0]).toEqual({
      work_dir: '/home/dev/workspace/repo-alpha',
      paths: ['src/app.ts'],
      provider: 'agy',
      context_hint: 'Fix alpha and beta together',
    });
    await expect(reviewPanel.getByText(/\[repo-alpha\].*def5678/)).toBeVisible();

    // Revert remaining file in repo-beta using its own work_dir
    const betaRow = reviewPanel.getByTestId('review-file-row-cmd/main.go');
    await betaRow.getByRole('button', { name: 'Revert' }).click();
    await expect.poll(() => revertRequests.length).toBe(1);
    expect(revertRequests[0]).toEqual({
      work_dir: '/home/dev/workspace/repo-beta',
      paths: ['cmd/main.go'],
    });

    // After all session-touched files are applied/reverted, unrelated dirty files must not jump into view
    await expect(reviewPanel.getByText(/cmd\/main\.go.*Revert/)).toBeVisible();
    await expect(reviewPanel.getByText('src/unrelated.ts')).toBeHidden();
  });

  test('hides review panel while a newly sent session is running without any edits in a dirty repo', async ({
    page,
  }) => {
    await setupBaseMocks(page);

    const runningSession = {
      id: 'sess-running-new-1',
      agent_id: 'agent-1',
      provider: 'agy',
      model: 'gemini-4-neon',
      title: 'agentlessモードを実装した場合の懸念',
      status: 'running',
      prompt: 'agentlessモードを実装した場合の懸念とかってありますか？',
      work_dir: '/home/dev/workspace',
      created_at: '2026-12-16T14:27:00Z',
      updated_at: '2026-12-16T14:27:00Z',
    };

    let gitChangesCalls = 0;

    await page.route('**/api/v1/sessions', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ sessions: [runningSession] }),
      })
    );
    await page.route('**/api/v1/sessions/sess-running-new-1/events**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          events: [
            {
              id: 1,
              session_id: 'sess-running-new-1',
              kind: 'user_prompt',
              payload: { text: 'agentlessモードを実装した場合の懸念とかってありますか？' },
              created_at: '2026-12-16T14:27:00Z',
            },
          ],
        }),
      })
    );
    await page.route('**/api/v1/settings/user', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ review: defaultUserReviewSettings, presets: mockPresets }),
      })
    );
    await page.route('**/api/v1/agents/agent-1/git/changes**', (route) => {
      gitChangesCalls++;
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          is_git_repo: true,
          repo_root: '/home/dev/workspace',
          branch: 'main',
          files: [
            {
              path: 'docs/security/README.md',
              status: 'modified',
              staged: false,
              unstaged: true,
              is_new: false,
              additions: 1,
              deletions: 1,
              patch: sampleTSPatch,
              blocked: false,
            },
          ],
        }),
      });
    });

    await page.goto('/#chat/s/sess-running-new-1');

    // User prompt and processing indicator are visible
    await expect(page.getByText('agentlessモードを実装した場合の懸念とかってありますか？')).toBeVisible();
    await expect(page.getByText(/が処理中/)).toBeVisible();

    // Review panel must stay hidden while running with zero writes in this conversation
    await expect(page.getByTestId('chat-review-panel')).toBeHidden();
    expect(gitChangesCalls).toBe(0);
  });

  test('starts collapsed for completed Q&A sessions with only unrelated working-tree changes', async ({
    page,
  }) => {
    await setupBaseMocks(page);

    const qaSession = {
      id: 'sess-qa-readonly-1',
      agent_id: 'agent-1',
      provider: 'agy',
      model: 'gemini-4-neon',
      title: 'agentlessモードの懸念',
      status: 'completed',
      prompt: 'agentlessモードを実装した場合の懸念とかってありますか？',
      work_dir: '/home/dev/workspace',
      created_at: '2026-12-16T14:27:00Z',
      updated_at: '2026-12-16T14:28:00Z',
    };

    await page.route('**/api/v1/sessions', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ sessions: [qaSession] }),
      })
    );
    await page.route('**/api/v1/sessions/sess-qa-readonly-1/events**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          events: [
            {
              id: 1,
              session_id: 'sess-qa-readonly-1',
              kind: 'user_prompt',
              payload: { text: 'agentlessモードを実装した場合の懸念とかってありますか？' },
              created_at: '2026-12-16T14:27:00Z',
            },
            {
              id: 2,
              session_id: 'sess-qa-readonly-1',
              kind: 'tool_call',
              payload: {
                tool: 'read_file',
                kind: 'read',
                command: '/home/dev/workspace/internal/agent/client.go',
                paths: ['/home/dev/workspace/internal/agent/client.go'],
              },
              created_at: '2026-12-16T14:27:05Z',
            },
            {
              id: 3,
              session_id: 'sess-qa-readonly-1',
              kind: 'assistant_message',
              payload: { text: 'SSH によるエージェントレスモードには鍵管理やネットワーク到達性などの懸念があります。' },
              created_at: '2026-12-16T14:28:00Z',
            },
          ],
        }),
      })
    );
    await page.route('**/api/v1/settings/user', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ review: defaultUserReviewSettings, presets: mockPresets }),
      })
    );
    await page.route('**/api/v1/agents/agent-1/git/changes**', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          is_git_repo: true,
          repo_root: '/home/dev/workspace',
          branch: 'main',
          files: [
            {
              path: 'docs/security/README.md',
              status: 'modified',
              staged: false,
              unstaged: true,
              is_new: false,
              additions: 1,
              deletions: 1,
              patch: sampleTSPatch,
              blocked: false,
            },
          ],
        }),
      })
    );

    await page.goto('/#chat/s/sess-qa-readonly-1');

    const reviewPanel = page.getByTestId('chat-review-panel');
    await expect(reviewPanel).toBeVisible();

    // Starts collapsed into a single compact working-tree bar (no file rows or bulk actions visible)
    const toggle = reviewPanel.getByTestId('review-panel-toggle');
    await expect(toggle).toHaveAttribute('aria-expanded', 'false');
    await expect(reviewPanel.getByText('docs/security/README.md')).toBeHidden();
    await expect(reviewPanel.getByRole('button', { name: /Apply All/ })).toBeHidden();
    await expect(reviewPanel.getByRole('button', { name: /Revert All/ })).toBeHidden();

    // Expanding reveals the working-tree files and bulk actions on demand
    await toggle.click();
    await expect(toggle).toHaveAttribute('aria-expanded', 'true');
    await expect(reviewPanel.getByText('docs/security/README.md')).toBeVisible();
    await expect(reviewPanel.getByRole('button', { name: /Apply All/ })).toBeVisible();
  });
});
