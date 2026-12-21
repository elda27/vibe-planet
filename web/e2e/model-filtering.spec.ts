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
  username: 'alice',
  email: 'alice@example.com',
  display_name: 'Alice',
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
  providers: ['shell', 'agy', 'claude', 'codex', 'copilot', 'opencode'],
  allowed_roots: ['/home/dev/workspace'],
  status: 'online',
  connection_mode: 'mtls',
  created_at: '2026-01-01T00:00:00Z',
};

const mockModelsByProvider: Record<
  string,
  {
    id: string;
    name: string;
    description?: string;
    is_default?: boolean;
    supported_efforts?: string[];
    default_effort?: string;
  }[]
> = {
  agy: [
    {
      id: 'gemini-4-neon',
      name: 'Gemini 4 Neon',
      description: 'Fast flagship Gemini model',
      is_default: true,
      supported_efforts: ['low', 'medium', 'high', 'xhigh'],
      default_effort: 'high',
    },
    {
      id: 'gemini-pro-orchestrator-neon',
      name: 'Orchestrator (Neon)',
      description: 'Multi-step orchestrator',
    },
    {
      id: 'claude-opus-5-5',
      name: 'Claude Opus 5.5',
      description: 'Deep reasoning model',
      supported_efforts: ['low', 'medium', 'high'],
      default_effort: 'high',
    },
    {
      id: 'claude-sonnet-5-5',
      name: 'Claude Sonnet 5.5',
      description: 'Balanced coding model',
      supported_efforts: ['low', 'medium', 'high'],
      default_effort: 'high',
    },
  ],
  claude: [
    {
      id: 'opus',
      name: 'Opus',
      description: 'Most capable Claude model',
      is_default: true,
      supported_efforts: ['low', 'medium', 'high', 'xhigh', 'max'],
    },
    {
      id: 'sonnet',
      name: 'Sonnet',
      description: 'Balanced speed and capability',
      supported_efforts: ['low', 'medium', 'high', 'xhigh', 'max'],
    },
    {
      id: 'haiku',
      name: 'Haiku',
      description: 'Fastest for quick answers',
      supported_efforts: ['low', 'medium', 'high', 'xhigh', 'max'],
    },
  ],
  codex: [
    {
      id: 'gpt-5.4',
      name: 'GPT-5.4',
      is_default: true,
      supported_efforts: ['low', 'medium', 'high', 'xhigh'],
      default_effort: 'medium',
    },
    {
      id: 'gpt-5.3-codex',
      name: 'GPT-5.3-Codex',
      supported_efforts: ['low', 'medium', 'high', 'xhigh'],
      default_effort: 'medium',
    },
    {
      id: 'o4-mini',
      name: 'o4-mini',
      supported_efforts: ['low', 'medium', 'high'],
      default_effort: 'medium',
    },
  ],
  copilot: [
    { id: 'claude-sonnet-4.6', name: 'Claude Sonnet 4.6', is_default: true },
    { id: 'claude-opus-4.6', name: 'Claude Opus 4.6' },
    { id: 'claude-haiku-4.5', name: 'Claude Haiku 4.5' },
    { id: 'gpt-5.4', name: 'GPT-5.4' },
    { id: 'gpt-5.3-codex', name: 'GPT-5.3-Codex' },
    { id: 'gpt-4.1', name: 'GPT-4.1' },
    { id: 'gemini-2.5-pro', name: 'Gemini 2.5 Pro' },
    { id: 'o4-mini', name: 'o4-mini' },
  ],
  opencode: [
    { id: 'anthropic/claude-sonnet-4-6', name: 'anthropic/claude-sonnet-4-6' },
    { id: 'openai/gpt-5.4', name: 'openai/gpt-5.4' },
    { id: 'google/gemini-2.5-pro', name: 'google/gemini-2.5-pro' },
  ],
};

async function setupModelFilteringApp(
  page: Page,
  opts?: {
    initialModelSettings?: any;
    sessions?: any[];
  }
) {
  let storedModelSettings = opts?.initialModelSettings || { providers: {} };
  const putPayloads: any[] = [];
  const createdSessions: any[] = [];
  const sessions = [...(opts?.sessions || [])];

  await page.routeWebSocket('**/api/v1/ws**', () => {});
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
  await page.route('**/api/v1/settings/user', async (route) => {
    if (route.request().method() === 'PUT') {
      const body = route.request().postDataJSON();
      putPayloads.push(body);
      if (body?.models) {
        storedModelSettings = body.models;
      }
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          review: {
            auto_commit_on_apply: false,
            auto_commit_message_template: 'chore: apply ({count} files)',
            sensitive_filter_enabled: true,
            filter_new_files_only: true,
            disabled_preset_categories: [],
            custom_deny_patterns: [],
            custom_allow_patterns: [],
          },
          worktree: {
            location_mode: 'agent_default',
            custom_base_dir: '',
            default_branch_prefix: 'vp/',
            default_merge_strategy: 'merge',
            auto_delete_branch_on_remove: false,
          },
          models: storedModelSettings,
          presets: [],
        }),
      });
    }
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        review: {
          auto_commit_on_apply: false,
          auto_commit_message_template: 'chore: apply ({count} files)',
          sensitive_filter_enabled: true,
          filter_new_files_only: true,
          disabled_preset_categories: [],
          custom_deny_patterns: [],
          custom_allow_patterns: [],
        },
        worktree: {
          location_mode: 'agent_default',
          custom_base_dir: '',
          default_branch_prefix: 'vp/',
          default_merge_strategy: 'merge',
          auto_delete_branch_on_remove: false,
        },
        models: storedModelSettings,
        presets: [],
      }),
    });
  });
  await page.route('**/api/v1/projects', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        projects: [
          {
            id: 'proj-1',
            agent_id: 'agent-1',
            name: 'demo-app',
            description: 'Demo repository',
            repo_path: '/home/dev/workspace/demo-app',
            repo_url: 'https://github.com/acme/demo-app.git',
            default_branch: 'main',
            setup_script: '',
            default_provider: 'copilot',
            created_at: '2026-01-01T00:00:00Z',
            updated_at: '2026-01-01T00:00:00Z',
          },
        ],
      }),
    })
  );
  await page.route('**/api/v1/projects/remotes', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ remotes: {} }) })
  );
  await page.route('**/api/v1/agents', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ agents: [mockAgent], releases: [] }),
    })
  );
  await page.route('**/api/v1/agents/*/models**', (route) => {
    const url = new URL(route.request().url());
    const provider = url.searchParams.get('provider') || 'agy';
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        provider,
        models: mockModelsByProvider[provider] || [],
        source: 'live',
      }),
    });
  });
  await page.route('**/api/v1/agents/*/commands**', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ provider: 'agy', triggers: ['/'], commands: [] }),
    })
  );
  await page.route('**/api/v1/agents/*/quota**', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ provider: 'agy', supported: false, available: false, groups: [] }),
    })
  );
  await page.route('**/api/v1/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/kanban/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/tasks', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: [] }) })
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
  await page.route('**/api/v1/sessions/*/events**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ events: [] }) })
  );
  await page.route('**/api/v1/sessions', async (route) => {
    if (route.request().method() === 'GET') {
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ sessions }),
      });
    }
    const body = route.request().postDataJSON();
    createdSessions.push(body);
    const created = {
      id: `sess-${createdSessions.length}`,
      agent_id: mockAgent.id,
      provider: body.provider,
      model: body.model || '',
      reasoning_effort: body.reasoning_effort || '',
      title: body.prompt,
      status: 'running',
      prompt: body.prompt,
      created_at: '2026-12-21T08:00:00Z',
      updated_at: '2026-12-21T08:00:00Z',
    };
    sessions.push(created);
    return route.fulfill({
      status: 201,
      contentType: 'application/json',
      body: JSON.stringify(created),
    });
  });

  return { putPayloads, createdSessions, getStored: () => storedModelSettings };
}

test.describe('Model Text Filtering & Settings Visibility Filter', () => {
  test('filters models by text in ModelSelect with keyboard navigation, clear button, and quick custom model apply', async ({
    page,
  }) => {
    const { createdSessions } = await setupModelFilteringApp(page);
    await page.goto('/#chat');

    // Switch to Copilot which has 8 models
    await page.getByRole('group', { name: 'Provider' }).getByRole('button', { name: 'Copilot', exact: true }).click();

    const modelButton = page.getByRole('button', { name: 'Model', exact: true });
    await modelButton.click();

    const modelList = page.getByRole('listbox', { name: 'モデル選択' });
    const searchInput = page.getByTestId('model-search-input');
    await expect(searchInput).toBeVisible();
    await expect(searchInput).toBeFocused();

    // Multi-keyword search by name/id
    await searchInput.fill('claude 4.6');
    await expect(modelList.getByRole('option', { name: 'Claude Sonnet 4.6', exact: true })).toBeVisible();
    await expect(modelList.getByRole('option', { name: 'Claude Opus 4.6', exact: true })).toBeVisible();
    await expect(modelList.getByRole('option', { name: 'Claude Haiku 4.5', exact: true })).toHaveCount(0);
    await expect(modelList.getByRole('option', { name: 'GPT-5.4', exact: true })).toHaveCount(0);

    // Clear button restores full list
    await page.getByTestId('model-search-clear').click();
    await expect(searchInput).toHaveValue('');
    await expect(modelList.getByRole('option', { name: 'GPT-5.4', exact: true })).toBeVisible();

    // Filter to a model and select via keyboard (Enter)
    await searchInput.fill('gpt 5.3');
    await expect(modelList.getByRole('option', { name: 'GPT-5.3-Codex', exact: true })).toBeVisible();
    await searchInput.press('Enter');
    await expect(modelList).toHaveCount(0);
    await expect(modelButton).toContainText('GPT-5.3-Codex');

    // Search with no matches -> quick apply as custom model
    await modelButton.click();
    await page.getByTestId('model-search-input').fill('custom-experimental-v9');
    await expect(page.getByText('条件に一致するモデルがありません')).toBeVisible();
    await page.getByTestId('model-apply-query-custom').click();
    await expect(modelButton).toContainText('custom-experimental-v9');

    // Verify description search & keyboard selection into effort step for agy
    await page.getByRole('group', { name: 'Provider' }).getByRole('button', { name: 'Antigravity (agy)', exact: true }).click();
    await modelButton.click();
    await page.getByTestId('model-search-input').fill('deep reasoning');
    await expect(page.getByRole('listbox', { name: 'モデル選択' }).getByRole('option', { name: /Claude Opus 5\.5/ })).toBeVisible();
    await expect(page.getByRole('listbox', { name: 'モデル選択' }).getByRole('option', { name: /Gemini 4 Neon/ })).toHaveCount(0);
    await page.getByTestId('model-search-input').press('Enter');

    const effortList = page.getByRole('listbox', { name: 'エフォート設定' });
    await expect(effortList).toBeVisible();
    await effortList.getByRole('option', { name: /^High\b/ }).click();

    await page.locator('textarea').fill('Run filtered model test');
    await page.getByRole('button', { name: 'Start', exact: true }).click();
    await expect.poll(() => createdSessions.length).toBe(1);
    expect(createdSessions[0].model).toBe('claude-opus-5-5');
    expect(createdSessions[0].reasoning_effort).toBe('high');
  });

  test('configures displayed models in Settings (allowlist, denylist, pattern) and reflects immediately + after reload', async ({
    page,
  }) => {
    const { putPayloads } = await setupModelFilteringApp(page);
    await page.goto('/#settings/models');

    const panel = page.getByTestId('model-settings-panel');
    await expect(panel).toBeVisible();

    // 1. Configure Copilot in allowlist mode (only Claude Sonnet 4.6 + GPT-5.4)
    await panel.getByTestId('model-settings-provider-copilot').click();
    await panel.getByTestId('model-filter-mode-allowlist').click();

    // Search in Settings to pick models quickly
    await panel.getByTestId('model-settings-search').fill('sonnet');
    await expect(panel.getByTestId('model-settings-item-claude-sonnet-4.6')).toBeVisible();
    await expect(panel.getByTestId('model-settings-item-gpt-4.1')).toHaveCount(0);
    await panel.getByTestId('model-settings-checkbox-claude-sonnet-4.6').check();

    await panel.getByTestId('model-settings-search').fill('gpt-5.4');
    await panel.getByTestId('model-settings-checkbox-gpt-5.4').check();
    await panel.getByTestId('model-settings-search').fill('');

    await expect(panel.getByTestId('model-settings-visible-summary')).toContainText('2 / 8');

    // 2. Configure agy in denylist mode by directly unchecking Orchestrator (Neon)
    await panel.getByTestId('model-settings-provider-agy').click();
    await panel.getByTestId('model-settings-checkbox-gemini-pro-orchestrator-neon').uncheck();
    await expect(panel.getByTestId('model-settings-visible-summary')).toContainText('3 / 4');

    // 3. Configure opencode with wildcard include pattern in allowlist mode
    await panel.getByTestId('model-settings-provider-opencode').click();
    await panel.getByTestId('model-filter-mode-allowlist').click();
    await panel.getByTestId('model-settings-patterns-input').fill('anthropic/*');
    await expect(panel.getByTestId('model-settings-visible-summary')).toContainText('1 / 3');

    // 4. Save settings
    await panel.getByTestId('model-settings-save').click();
    await expect(panel.getByTestId('model-settings-saved')).toBeVisible();
    await expect.poll(() => putPayloads.length).toBe(1);
    expect(putPayloads[0].models.providers.copilot.mode).toBe('allowlist');
    expect(putPayloads[0].models.providers.copilot.allowed_models).toEqual(['claude-sonnet-4.6', 'gpt-5.4']);
    expect(putPayloads[0].models.providers.agy.mode).toBe('denylist');
    expect(putPayloads[0].models.providers.agy.hidden_models).toEqual(['gemini-pro-orchestrator-neon']);
    expect(putPayloads[0].models.providers.opencode.include_patterns).toEqual(['anthropic/*']);

    // 5. Navigate to Chat -> verify Copilot ModelSelect only shows allowed 2 models
    await page.getByRole('button', { name: /^Chat/ }).click();
    await page.getByRole('group', { name: 'Provider' }).getByRole('button', { name: 'Copilot', exact: true }).click();
    await page.getByRole('button', { name: 'Model', exact: true }).click();

    const modelList = page.getByRole('listbox', { name: 'モデル選択' });
    await expect(modelList.getByRole('option', { name: 'Claude Sonnet 4.6', exact: true })).toBeVisible();
    await expect(modelList.getByRole('option', { name: 'GPT-5.4', exact: true })).toBeVisible();
    await expect(modelList.getByRole('option', { name: 'GPT-4.1', exact: true })).toHaveCount(0);
    await expect(modelList.getByRole('option', { name: 'o4-mini', exact: true })).toHaveCount(0);

    // Searching for a hidden model informs the user and offers temporary "すべて表示"
    await page.getByTestId('model-search-input').fill('o4-mini');
    await expect(page.getByText(/非表示設定のモデルに 1 件一致/)).toBeVisible();
    await page.getByTestId('model-show-all-from-empty').click();
    await expect(modelList.getByRole('option', { name: 'o4-mini', exact: true })).toBeVisible();

    // Toggle back to settings-filtered view via status bar
    await page.getByTestId('model-search-clear').click();
    await page.getByTestId('model-show-all-toggle').click();
    await expect(modelList.getByRole('option', { name: 'o4-mini', exact: true })).toHaveCount(0);
    await page.keyboard.press('Escape');

    // 6. Verify agy hides Orchestrator (Neon) while keeping other 3 models
    await page.getByRole('group', { name: 'Provider' }).getByRole('button', { name: 'Antigravity (agy)', exact: true }).click();
    await page.getByRole('button', { name: 'Model', exact: true }).click();
    await expect(modelList.getByRole('option', { name: /^Gemini 4 Neon/ })).toBeVisible();
    await expect(modelList.getByRole('option', { name: /^Claude Opus 5\.5/ })).toBeVisible();
    await expect(modelList.getByRole('option', { name: /Orchestrator \(Neon\)/ })).toHaveCount(0);

    // Quick settings button inside ModelSelect jumps directly to #settings/models
    await page.getByTestId('model-open-settings-btn').click();
    await expect(page).toHaveURL(/#settings\/models$/);
    await expect(page.getByTestId('model-settings-panel')).toBeVisible();

    // 7. Navigate back and reload page -> settings remain applied from GET /api/v1/settings/user
    await page.goto('/#chat');
    await page.reload();
    await page.getByRole('group', { name: 'Provider' }).getByRole('button', { name: 'Copilot', exact: true }).click();
    await page.getByRole('button', { name: 'Model', exact: true }).click();
    await expect(page.getByRole('listbox', { name: 'モデル選択' }).getByRole('option', { name: 'GPT-5.4', exact: true })).toBeVisible();
    await expect(page.getByRole('listbox', { name: 'モデル選択' }).getByRole('option', { name: 'GPT-4.1', exact: true })).toHaveCount(0);
  });

  test('supports text-filtered model input in Kanban Workspace modal respecting Settings visibility', async ({
    page,
  }) => {
    await setupModelFilteringApp(page, {
      initialModelSettings: {
        providers: {
          copilot: {
            mode: 'allowlist',
            allowed_models: ['claude-sonnet-4.6', 'gpt-5.4'],
          },
        },
      },
    });
    await page.goto('/#kanban');

    await page.getByTestId('kanban-new-workspace-btn').click();
    const modal = page.getByTestId('kanban-workspace-modal');
    await expect(modal).toBeVisible();

    // Open Advanced Settings -> Schedules section to access Schedule Model input
    const advToggle = modal.getByTestId('workspace-advanced-settings-toggle');
    if (await advToggle.isVisible()) {
      await advToggle.click();
    }
    const scheduleModelInput = modal.getByTestId('schedule-model-input').first();
    // Switch to schedules section if needed or locate schedule provider/model
    if ((await scheduleModelInput.count()) === 0) {
      await modal.getByRole('button', { name: /定期スケジュール|スケジュール/ }).first().click();
    }
    const schedProvider = modal.getByTestId('schedule-provider-select').first();
    await schedProvider.selectOption('copilot');

    const modelInput = modal.getByTestId('schedule-model-input').first();
    await modelInput.click();
    await modelInput.fill('gpt');

    const suggestions = modal.getByRole('listbox', { name: 'モデル候補' });
    await expect(suggestions).toBeVisible();
    await expect(suggestions.getByRole('option', { name: /GPT-5\.4/ })).toBeVisible();
    // GPT-4.1 is excluded by Settings allowlist
    await expect(suggestions.getByRole('option', { name: /GPT-4\.1/ })).toHaveCount(0);

    await suggestions.getByRole('option', { name: /GPT-5\.4/ }).click();
    await expect(modelInput).toHaveValue('gpt-5.4');
  });
});
