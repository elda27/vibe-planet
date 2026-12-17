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

const mockCommandsByProvider: Record<
  string,
  {
    triggers: string[];
    commands: Array<{
      trigger: string;
      name: string;
      description?: string;
      argument_hint?: string;
      kind?: string;
      scope?: string;
    }>;
  }
> = {
  agy: {
    triggers: ['/', '@'],
    commands: [
      { trigger: '/', name: 'plan', description: 'Plan carefully before executing a task', argument_hint: '[task]', kind: 'command', scope: 'builtin' },
      { trigger: '/', name: 'grill-me', description: 'Interview me to align on a plan', kind: 'command', scope: 'builtin' },
      { trigger: '/', name: 'compact', description: 'Compact conversation history', kind: 'command', scope: 'builtin' },
      { trigger: '/', name: 'tdd-playwright-e2e', description: 'Enforce TDD and Playwright E2E', kind: 'skill', scope: 'repo' },
    ],
  },
  claude: {
    triggers: ['/', '@'],
    commands: [
      { trigger: '/', name: 'code-review', description: 'Review current diff or PR', argument_hint: '[target]', kind: 'command', scope: 'builtin' },
      { trigger: '/', name: 'context', description: 'Show current context usage', kind: 'command', scope: 'builtin' },
      { trigger: '/', name: 'simplify', description: 'Review changed code for reuse and clarity', argument_hint: '[target]', kind: 'command', scope: 'builtin' },
      { trigger: '@', name: 'Explore', description: 'Fast read-only search agent', kind: 'agent', scope: 'builtin' },
      { trigger: '@', name: 'Plan', description: 'Software architect planning agent', kind: 'agent', scope: 'builtin' },
    ],
  },
  codex: {
    triggers: ['/', '$', '@'],
    commands: [
      { trigger: '/', name: 'review', description: 'Run Codex code review', argument_hint: '[uncommitted | base <branch>]', kind: 'command', scope: 'builtin' },
      { trigger: '/', name: 'compact', description: 'Compact current thread context', kind: 'command', scope: 'builtin' },
      { trigger: '/', name: 'prompts:fix-ci', description: 'Fix failing CI checks', kind: 'prompt', scope: 'user' },
      { trigger: '$', name: 'owasp-security-coverage', description: 'Manage OWASP Top 10 and ASVS tests', kind: 'skill', scope: 'repo' },
      { trigger: '$', name: 'tdd-playwright-e2e', description: 'Enforce TDD and Playwright E2E', kind: 'skill', scope: 'repo' },
    ],
  },
  shell: {
    triggers: [],
    commands: [],
  },
};

const mockWorkspaceFiles = [
  { path: 'web/src', name: 'src', is_dir: true, size: 0 },
  { path: 'web/src/pages/ChatPage.tsx', name: 'ChatPage.tsx', is_dir: false, size: 12000 },
  { path: 'web/src/components/ModelSelect.tsx', name: 'ModelSelect.tsx', is_dir: false, size: 8000 },
  { path: 'internal/api/router.go', name: 'router.go', is_dir: false, size: 9500 },
  { path: 'README.md', name: 'README.md', is_dir: false, size: 2048 },
];

async function setupRoutes(
  page: Page,
  opts?: {
    sessions?: any[];
    sessionEvents?: Record<string, any[]>;
    fileSearchQueries?: Array<{ q: string; workDir: string }>;
  }
) {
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
  await page.route('**/api/v1/agents/*/models**', (route) => {
    const url = new URL(route.request().url());
    const provider = url.searchParams.get('provider') || 'agy';
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ provider, models: [], source: 'live' }),
    });
  });
  await page.route('**/api/v1/agents/*/quota**', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ provider: 'agy', supported: false, available: false, groups: [] }),
    })
  );
  await page.route('**/api/v1/agents/*/commands**', (route) => {
    const url = new URL(route.request().url());
    const provider = url.searchParams.get('provider') || 'agy';
    const workDir = url.searchParams.get('work_dir') || '/home/dev/workspace';
    const cfg = mockCommandsByProvider[provider] || { triggers: ['/', '@'], commands: [] };
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        provider,
        work_dir: workDir,
        triggers: cfg.triggers,
        commands: cfg.commands,
        source: 'live',
      }),
    });
  });
  await page.route('**/api/v1/agents/*/files**', (route) => {
    const url = new URL(route.request().url());
    const q = (url.searchParams.get('q') || '').trim().toLowerCase();
    const workDir = url.searchParams.get('work_dir') || '/home/dev/workspace';
    opts?.fileSearchQueries?.push({ q, workDir });
    const entries = mockWorkspaceFiles.filter((f) => {
      if (!q) return true;
      return f.path.toLowerCase().includes(q) || f.name.toLowerCase().includes(q);
    });
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ work_dir: workDir, entries }),
    });
  });
  await page.route('**/api/v1/workspaces', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) })
  );
  await page.route('**/api/v1/tasks', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: [] }) })
  );
  await page.route('**/api/v1/local-history**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [], errors: [] }) })
  );
  await page.route('**/api/v1/notifications**', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ notifications: [], unread_count: 0 }) })
  );
  await page.route('**/api/v1/sessions/*/events**', (route) => {
    const match = route.request().url().match(/\/sessions\/([^/]+)\/events/);
    const sid = match?.[1] || '';
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ events: opts?.sessionEvents?.[sid] || [] }),
    });
  });
  if (opts?.sessions) {
    await page.route('**/api/v1/sessions', (route) => {
      if (route.request().method() === 'GET') {
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ sessions: opts.sessions }),
        });
      }
      return route.fallback();
    });
  }
}

test.describe('Harness-Specific Commands (/, $) & Mentions (@) Autocomplete', () => {
  test('switches slash commands per harness, supports $ skills on Codex, and hides autocomplete on Shell', async ({
    page,
  }) => {
    const createdBodies: any[] = [];
    const sessions: any[] = [];

    await setupRoutes(page);
    await page.route('**/api/v1/sessions', async (route) => {
      if (route.request().method() === 'GET') {
        return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions }) });
      }
      const body = route.request().postDataJSON();
      createdBodies.push(body);
      const created = {
        id: 'sess-cmd-1',
        agent_id: mockAgent.id,
        provider: body.provider,
        title: body.prompt,
        status: 'running',
        prompt: body.prompt,
        created_at: '2026-12-16T10:00:00Z',
        updated_at: '2026-12-16T10:00:00Z',
      };
      sessions.push(created);
      return route.fulfill({ status: 201, contentType: 'application/json', body: JSON.stringify(created) });
    });

    await page.goto('/');

    const textarea = page.locator('textarea');
    const providerGroup = page.getByRole('group', { name: 'Provider' });

    // 1. Default provider (agy): typing `/` shows AGY-specific commands
    await textarea.click();
    await textarea.fill('/');
    const listbox = page.getByRole('listbox', { name: '入力補完候補' });
    await expect(listbox).toBeVisible();
    await expect(listbox.getByRole('option', { name: /\/grill-me/ })).toBeVisible();
    await expect(listbox.getByRole('option', { name: /\/plan/ })).toBeVisible();

    // Filter and accept with Enter
    await textarea.fill('/pl');
    await expect(listbox.getByRole('option', { name: /\/plan/ })).toBeVisible();
    await expect(listbox.getByRole('option', { name: /\/grill-me/ })).toHaveCount(0);
    await textarea.press('Enter');
    await expect(textarea).toHaveValue('/plan ');
    await expect(listbox).toBeHidden();
    // Argument hint pill shows for recognized `/plan `
    await expect(page.getByTestId('composer-command-hint')).toContainText('[task]');

    // Unix path like `/home/dev` does NOT keep slash command popup open
    await textarea.fill('/home/dev');
    await expect(listbox).toBeHidden();

    // 2. Switch to Claude Code: shows Claude commands and @agents
    await providerGroup.getByRole('button', { name: 'Claude Code', exact: true }).click();
    await textarea.fill('/');
    await expect(listbox).toBeVisible();
    await expect(listbox.getByRole('option', { name: /\/code-review/ })).toBeVisible();
    await expect(listbox.getByRole('option', { name: /\/grill-me/ })).toHaveCount(0);

    // Escape dismisses popup
    await textarea.press('Escape');
    await expect(listbox).toBeHidden();

    // 3. Switch to Shell: no autocomplete triggers & toolbar trigger buttons hidden
    await providerGroup.getByRole('button', { name: 'Shell', exact: true }).click();
    await expect(page.getByRole('button', { name: 'スラッシュコマンドを挿入', exact: true })).toHaveCount(0);
    await textarea.fill('/');
    await expect(listbox).toBeHidden();

    // 4. Switch to Codex: `/` shows /review & /prompts:fix-ci, `$` button & `$` trigger show Codex skills
    await providerGroup.getByRole('button', { name: 'Codex', exact: true }).click();
    await expect(page.getByRole('button', { name: 'スキル ($) を挿入', exact: true })).toBeVisible();

    await textarea.fill('');
    await page.getByRole('button', { name: 'スキル ($) を挿入', exact: true }).click();
    await expect(textarea).toHaveValue('$');
    await expect(listbox).toBeVisible();
    await expect(listbox.getByRole('option', { name: /\$owasp-security-coverage/ })).toBeVisible();

    await textarea.press('Tab');
    await expect(textarea).toHaveValue('$owasp-security-coverage ');
    await textarea.type('audit router.go');
    await page.getByRole('button', { name: 'Start', exact: true }).click();

    await expect.poll(() => createdBodies.length).toBe(1);
    expect(createdBodies[0].provider).toBe('codex');
    expect(createdBodies[0].prompt).toBe('$owasp-security-coverage audit router.go');
  });

  test('completes @ workspace files, directories, and Claude @agents inside follow-up conversations', async ({
    page,
  }) => {
    const promptBodies: any[] = [];
    const fileSearchQueries: Array<{ q: string; workDir: string }> = [];
    const managedSession = {
      id: 'sess-claude-mention',
      agent_id: mockAgent.id,
      work_dir: '/home/dev/workspace/vibe-planet',
      provider: 'claude',
      title: 'Refactor chat UI',
      status: 'completed',
      prompt: 'Inspect chat page',
      created_at: '2026-12-16T09:00:00Z',
      updated_at: '2026-12-16T09:05:00Z',
    };

    await setupRoutes(page, {
      sessions: [managedSession],
      sessionEvents: {
        'sess-claude-mention': [
          { id: 1, session_id: 'sess-claude-mention', kind: 'user_prompt', payload: { text: 'Inspect chat page' }, created_at: '2026-12-16T09:00:00Z' },
          { id: 2, session_id: 'sess-claude-mention', kind: 'assistant_message', payload: { text: 'Ready.' }, created_at: '2026-12-16T09:01:00Z' },
        ],
      },
      fileSearchQueries,
    });

    await page.route('**/api/v1/sessions/sess-claude-mention/prompt', async (route) => {
      const body = route.request().postDataJSON();
      promptBodies.push(body);
      return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ ok: true }) });
    });

    await page.goto('/#chat/s/sess-claude-mention');

    const textarea = page.locator('textarea');
    const listbox = page.getByRole('listbox', { name: '入力補完候補' });

    // Email address must NOT trigger @ mention autocomplete
    await textarea.click();
    await textarea.fill('Contact admin@example.com');
    await expect(listbox).toBeHidden();

    // Trigger @ via toolbar button -> shows both Claude @agents and workspace files
    await textarea.fill('Ask ');
    await page.getByRole('button', { name: 'ファイル・メンション (@) を挿入', exact: true }).click();
    await expect(listbox).toBeVisible();
    await expect(listbox.getByRole('option', { name: /@Explore/ })).toBeVisible();
    await expect(listbox.getByRole('option', { name: /ChatPage\.tsx/ })).toBeVisible();

    // Select @Explore agent
    await listbox.getByRole('option', { name: /@Explore/ }).click();
    await expect(textarea).toHaveValue('Ask @Explore ');

    // Now type @web/src and pick directory (inserts trailing `/` without space so user can continue)
    await textarea.type('to inspect @web/src');
    await expect(listbox).toBeVisible();
    await listbox.getByRole('option', { name: /web\/src/ }).first().click();
    await expect(textarea).toHaveValue('Ask @Explore to inspect @web/src/');

    // Continue narrowing to ChatPage.tsx and select via keyboard
    await textarea.type('pages/ChatPage');
    await expect(listbox.getByRole('option', { name: /web\/src\/pages\/ChatPage\.tsx/ })).toBeVisible();
    await textarea.press('Enter');
    await expect(textarea).toHaveValue('Ask @Explore to inspect @web/src/pages/ChatPage.tsx ');

    // Verify files API received the session's work_dir
    expect(fileSearchQueries.some((q) => q.workDir === '/home/dev/workspace/vibe-planet')).toBe(true);

    // Submit the composed prompt
    await page.getByRole('button', { name: 'Send', exact: true }).click();
    await expect.poll(() => promptBodies.length).toBe(1);
    expect(promptBodies[0].prompt).toBe('Ask @Explore to inspect @web/src/pages/ChatPage.tsx');
  });

  test('submits on Enter, inserts newline on Shift+Enter, ignores IME Enter, and handles Copilot models & interactive /model', async ({
    page,
  }) => {
    const createdBodies: any[] = [];
    const sessions: any[] = [];

    await setupRoutes(page);
    await page.route('**/api/v1/agents', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          agents: [{ ...mockAgent, providers: ['shell', 'agy', 'claude', 'codex', 'copilot'] }],
          releases: [],
        }),
      })
    );
    await page.route('**/api/v1/agents/*/models**', (route) => {
      const url = new URL(route.request().url());
      const provider = url.searchParams.get('provider') || 'agy';
      if (provider === 'copilot') {
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            provider: 'copilot',
            source: 'live',
            models: [
              { id: 'claude-sonnet-4.6', name: 'Claude Sonnet 4.6', is_default: true, supported_efforts: ['low', 'medium', 'high'], default_effort: 'medium' },
              { id: 'claude-opus-4.6', name: 'Claude Opus 4.6', supported_efforts: ['low', 'medium', 'high'], default_effort: 'high' },
              { id: 'gpt-5.4', name: 'GPT-5.4', supported_efforts: ['low', 'medium', 'high'], default_effort: 'medium' },
              { id: 'gpt-5.3-codex', name: 'GPT-5.3-Codex' },
              { id: 'gemini-2.5-pro', name: 'Gemini 2.5 Pro' },
            ],
          }),
        });
      }
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ provider, models: [], source: 'live' }),
      });
    });
    // Simulate a commands API returning ONLY `@` agents and ZERO `/` commands — UI must still show `/` fallback commands!
    await page.route('**/api/v1/agents/*/commands**', (route) => {
      const url = new URL(route.request().url());
      const provider = url.searchParams.get('provider') || 'agy';
      return route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          provider,
          work_dir: '/home/dev/workspace',
          triggers: ['/', '@'],
          commands: [{ trigger: '@', name: 'security', description: 'Security agent', kind: 'agent', scope: 'repo' }],
          source: 'local',
        }),
      });
    });
    await page.route('**/api/v1/sessions', async (route) => {
      if (route.request().method() === 'GET') {
        return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions }) });
      }
      const body = route.request().postDataJSON();
      createdBodies.push(body);
      const created = {
        id: `sess-enter-${createdBodies.length}`,
        agent_id: mockAgent.id,
        provider: body.provider,
        model: body.model || '',
        title: body.prompt,
        status: 'completed',
        prompt: body.prompt,
        created_at: '2026-12-16T10:00:00Z',
        updated_at: '2026-12-16T10:00:00Z',
      };
      sessions.push(created);
      return route.fulfill({ status: 201, contentType: 'application/json', body: JSON.stringify(created) });
    });

    await page.goto('/');

    const textarea = page.locator('textarea');
    const providerGroup = page.getByRole('group', { name: 'Provider' });

    // 1. Switch to Copilot -> verify all 5 live models are displayed in ModelSelect
    await providerGroup.getByRole('button', { name: 'Copilot', exact: true }).click();
    await page.getByRole('button', { name: 'Model', exact: true }).click();
    const modelListbox = page.getByRole('listbox', { name: 'モデル選択' });
    await expect(modelListbox.getByRole('option', { name: 'Claude Sonnet 4.6', exact: true })).toBeVisible();
    await expect(modelListbox.getByRole('option', { name: 'Claude Opus 4.6', exact: true })).toBeVisible();
    await expect(modelListbox.getByRole('option', { name: 'GPT-5.4', exact: true })).toBeVisible();
    await expect(modelListbox.getByRole('option', { name: 'Gemini 2.5 Pro', exact: true })).toBeVisible();
    await page.keyboard.press('Escape');

    // 2. Typing `/` on Copilot must still display `/` commands even when API returned only `@` agents
    await textarea.click();
    await textarea.fill('/');
    const listbox = page.getByRole('listbox', { name: '入力補完候補' });
    await expect(listbox).toBeVisible();
    await expect(listbox.getByRole('option', { name: /\/plan/ })).toBeVisible();
    await expect(listbox.getByRole('option', { name: /\/context/ })).toBeVisible();
    await expect(listbox.getByRole('option', { name: /\/model/ })).toBeVisible();

    // 3. Interactive `/model gpt-5.4` + Enter switches the model directly without creating a session
    await textarea.fill('/model gpt-5.4');
    await textarea.press('Enter');
    await expect(textarea).toHaveValue('');
    expect(createdBodies.length).toBe(0);
    await expect(page.getByRole('button', { name: 'Model', exact: true })).toContainText('GPT-5.4');

    // 4. Bare `/model` + Enter opens the interactive Model selector popover
    await textarea.fill('/model');
    await textarea.press('Escape'); // dismiss autocomplete popup so Enter executes `/model`
    await textarea.press('Enter');
    await expect(page.getByRole('listbox', { name: 'モデル選択' })).toBeVisible();
    await page.keyboard.press('Escape');

    // 5. Shift+Enter inserts a newline without sending; IME composing Enter does not send; plain Enter sends!
    await textarea.click();
    await textarea.type('Line 1');
    await textarea.press('Shift+Enter');
    await textarea.type('Line 2');
    await expect(textarea).toHaveValue('Line 1\nLine 2');
    expect(createdBodies.length).toBe(0);

    // Simulate IME composing Enter -> must NOT submit
    await textarea.evaluate((el) => {
      const ev = new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true, isComposing: true });
      el.dispatchEvent(ev);
    });
    expect(createdBodies.length).toBe(0);

    // Plain Enter submits!
    await textarea.press('Enter');
    await expect.poll(() => createdBodies.length).toBe(1);
    expect(createdBodies[0].provider).toBe('copilot');
    expect(createdBodies[0].model).toBe('gpt-5.4');
    expect(createdBodies[0].prompt).toBe('Line 1\nLine 2');
  });

  test('inserts newline on Enter instead of submitting on mobile viewport, and submits via button or Ctrl+Enter', async ({
    page,
  }) => {
    const createdBodies: any[] = [];
    const sessions: any[] = [];

    await page.setViewportSize({ width: 390, height: 844 });
    await setupRoutes(page);
    await page.route('**/api/v1/sessions', async (route) => {
      if (route.request().method() === 'GET') {
        return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions }) });
      }
      const body = route.request().postDataJSON();
      createdBodies.push(body);
      const created = {
        id: `sess-mobile-enter-${createdBodies.length}`,
        agent_id: mockAgent.id,
        provider: body.provider,
        model: body.model || '',
        title: body.prompt,
        status: 'completed',
        prompt: body.prompt,
        created_at: '2026-12-17T10:00:00Z',
        updated_at: '2026-12-17T10:00:00Z',
      };
      sessions.push(created);
      return route.fulfill({ status: 201, contentType: 'application/json', body: JSON.stringify(created) });
    });

    await page.goto('/');

    const textarea = page.locator('textarea');
    await expect(textarea).toBeVisible();
    await expect(textarea).toHaveAttribute('enterkeyhint', 'enter');

    await textarea.click();
    await textarea.type('Mobile line 1');
    await textarea.press('Enter');
    await textarea.type('Mobile line 2');

    // Plain Enter must insert a newline and NOT submit on mobile
    await expect(textarea).toHaveValue('Mobile line 1\nMobile line 2');
    expect(createdBodies.length).toBe(0);

    // Tapping the send/start button submits the multi-line message
    await page.getByRole('button', { name: 'Start' }).click();
    await expect.poll(() => createdBodies.length).toBe(1);
    expect(createdBodies[0].prompt).toBe('Mobile line 1\nMobile line 2');

    // Hardware keyboard Ctrl+Enter still submits on mobile
    await page.route('**/api/v1/sessions/sess-mobile-enter-1/prompt', async (route) => {
      const body = route.request().postDataJSON();
      createdBodies.push(body);
      return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ ok: true }) });
    });
    await textarea.click();
    await textarea.fill('Follow-up via Ctrl+Enter');
    await textarea.press('Control+Enter');
    await expect.poll(() => createdBodies.length).toBe(2);
    expect(createdBodies[1].prompt).toBe('Follow-up via Ctrl+Enter');
  });

  test('inserts newline on Enter instead of submitting on touch/coarse-pointer landscape & tablet screens', async ({
    browser,
  }) => {
    const context = await browser.newContext({
      viewport: { width: 844, height: 390 },
      hasTouch: true,
      isMobile: true,
    });
    const page = await context.newPage();
    try {
      const createdBodies: any[] = [];
      const sessions: any[] = [];

      await setupRoutes(page);
      await page.route('**/api/v1/sessions', async (route) => {
        if (route.request().method() === 'GET') {
          return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions }) });
        }
        const body = route.request().postDataJSON();
        createdBodies.push(body);
        const created = {
          id: `sess-touch-enter-${createdBodies.length}`,
          agent_id: mockAgent.id,
          provider: body.provider,
          model: body.model || '',
          title: body.prompt,
          status: 'completed',
          prompt: body.prompt,
          created_at: '2026-12-17T10:00:00Z',
          updated_at: '2026-12-17T10:00:00Z',
        };
        sessions.push(created);
        return route.fulfill({ status: 201, contentType: 'application/json', body: JSON.stringify(created) });
      });

      await page.goto('/');

      // Confirm Chromium reports coarse pointer even when viewport width >= 640px
      const isCoarse = await page.evaluate(() => window.matchMedia('(pointer: coarse)').matches);
      expect(isCoarse).toBe(true);

      const textarea = page.locator('textarea');
      await expect(textarea).toBeVisible();
      await expect(textarea).toHaveAttribute('enterkeyhint', 'enter');

      await textarea.click();
      await textarea.type('Landscape line 1');
      await textarea.press('Enter');
      await textarea.type('Landscape line 2');

      await expect(textarea).toHaveValue('Landscape line 1\nLandscape line 2');
      expect(createdBodies.length).toBe(0);

      await page.getByRole('button', { name: 'Start' }).click();
      await expect.poll(() => createdBodies.length).toBe(1);
      expect(createdBodies[0].prompt).toBe('Landscape line 1\nLandscape line 2');
    } finally {
      await context.close();
    }
  });
});
