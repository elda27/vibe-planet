import { test, expect, Page } from '@playwright/test';

const baseAuthConfig = {
  oidc_enabled: false,
  oidc_display_name: 'SSO',
  passkey_enabled: true,
  allow_registration: false,
  cf_access_enabled: false,
  trust_domain: 'vibe-planet.local',
  mtls_public_url: 'https://agent.vibe-planet.local',
  base_url: 'http://127.0.0.1:5173',
  ca_algorithm: 'ML-DSA-87',
  ca_post_quantum: true,
};

const mockUser = {
  id: 'user-sec-1',
  username: 'alice',
  email: 'alice@example.com',
  display_name: 'Alice',
  role: 'admin',
  created_at: '2026-01-01T00:00:00Z',
};

async function mockAuthenticatedApp(page: Page, overrides?: { sessions?: any[] }) {
  await page.routeWebSocket('**/api/v1/ws**', () => {});
  await page.route('**/api/v1/auth/config', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify(baseAuthConfig),
    });
  });
  await page.route('**/api/v1/auth/me', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ user: mockUser, has_password: true }),
    });
  });
  await page.route('**/api/v1/projects', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ projects: [] }) });
  });
  await page.route('**/api/v1/agents', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ agents: [], releases: [] }) });
  });
  await page.route('**/api/v1/workspaces', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) });
  });
  await page.route('**/api/v1/tasks', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: [] }) });
  });
  await page.route('**/api/v1/sessions', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ sessions: overrides?.sessions || [] }),
    });
  });
  await page.route('**/api/v1/local-history**', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [], errors: [] }) });
  });
}

test.describe('Security Controls E2E', () => {
  // @owasp OWASP-A02-02, OWASP-A05-05, ASVS-V01-08, ASVS-V13-06
  test('hides self-registration when disabled and safely handles auth_error query parameter', async ({ page }) => {
    await page.route('**/api/v1/auth/config', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ ...baseAuthConfig, allow_registration: false }),
      });
    });
    await page.route('**/api/v1/auth/me', async (route) => {
      await route.fulfill({
        status: 401,
        contentType: 'application/json',
        body: JSON.stringify({ error: 'unauthorized' }),
      });
    });

    await page.goto('/?auth_error=%3Cscript%3Ewindow.__xss%3D1%3C%2Fscript%3E');

    await expect(page.getByRole('heading', { name: 'Vibe Planet' })).toBeVisible();
    await expect(page.getByText('OIDC sign-in failed or was denied.')).toBeVisible();
    await expect(page.getByRole('button', { name: /Need an account\?/i })).toHaveCount(0);

    const xssTriggered = await page.evaluate(() => (window as any).__xss);
    expect(xssTriggered).toBeUndefined();
  });

  // @owasp OWASP-A07-06, ASVS-V07-04
  test('forces logout with notice when a protected API returns 401 Unauthorized', async ({ page }) => {
    await mockAuthenticatedApp(page);

    // Override /api/v1/audit-logs to return 401 simulating an expired/revoked session
    await page.route('**/api/v1/auth/passkeys', async (route) => {
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ passkeys: [] }) });
    });
    await page.route('**/api/v1/auth/sessions', async (route) => {
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [], current_session_id: '' }) });
    });
    await page.route('**/api/v1/auth/pats', async (route) => {
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tokens: [] }) });
    });
    await page.route('**/api/v1/audit-logs', async (route) => {
      await route.fulfill({
        status: 401,
        contentType: 'application/json',
        body: JSON.stringify({ error: 'authentication required' }),
      });
    });

    await page.goto('/#settings/security');

    await expect(page.getByRole('heading', { name: 'Vibe Planet' })).toBeVisible();
    await expect(page.getByText('セッションの有効期限が切れました。再度ログインしてください。')).toBeVisible();
  });

  // @owasp OWASP-A04-01, ASVS-V06-02
  test('enforces client-side password length and confirmation checks before calling API', async ({ page }) => {
    await mockAuthenticatedApp(page);

    let passwordApiCalled = false;
    await page.route('**/api/v1/auth/password', async (route) => {
      passwordApiCalled = true;
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ ok: true }) });
    });

    await page.goto('/#settings');
    await expect(page.getByRole('heading', { name: 'パスワード変更' })).toBeVisible();

    const pwInputs = page.locator('input[type="password"]');
    // Too short (< 10 chars)
    await pwInputs.nth(0).fill('old-password-123');
    await pwInputs.nth(1).fill('short123');
    await pwInputs.nth(2).fill('short123');
    await page.getByRole('button', { name: 'パスワードを更新' }).click();
    await expect(page.getByText('新しいパスワードは 10 文字以上にしてください。')).toBeVisible();
    expect(passwordApiCalled).toBe(false);

    // Confirmation mismatch
    await pwInputs.nth(1).fill('new-secure-password-123');
    await pwInputs.nth(2).fill('different-password-456');
    await page.getByRole('button', { name: 'パスワードを更新' }).click();
    await expect(page.getByText('確認用パスワードが一致しません。')).toBeVisible();
    expect(passwordApiCalled).toBe(false);
  });

  // @owasp OWASP-A07-06, OWASP-A09-01, ASVS-V07-04, ASVS-V14-01, ASVS-V16-04
  test('manages PAT issuance, audit log display, and revoking all sessions in Security tab', async ({ page }) => {
    await mockAuthenticatedApp(page);

    const tokens: any[] = [];
    let revokeAllCalled = false;

    await page.route('**/api/v1/auth/passkeys', async (route) => {
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ passkeys: [] }) });
    });
    await page.route('**/api/v1/auth/sessions', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          current_session_id: 'sess-current',
          sessions: [
            {
              id: 'sess-current',
              auth_method: 'password',
              ip_addr: '203.0.113.10',
              user_agent: 'Playwright Chromium',
              created_at: '2026-01-01T00:00:00Z',
              expires_at: '2026-01-08T00:00:00Z',
            },
          ],
        }),
      });
    });
    await page.route('**/api/v1/auth/pats', async (route) => {
      if (route.request().method() === 'POST') {
        const body = route.request().postDataJSON();
        tokens.push({
          id: 'pat-1',
          name: body.name,
          prefix: 'vpat_abc123',
          scopes: ['workspace:read', 'mcp:access'],
          created_at: '2026-01-01T00:00:00Z',
        });
        await route.fulfill({
          status: 201,
          contentType: 'application/json',
          body: JSON.stringify({ secret: 'vpat_abc123_super_secret_one_time_value' }),
        });
        return;
      }
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tokens }) });
    });
    await page.route('**/api/v1/audit-logs', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          audit_logs: [
            {
              id: 'aud-1',
              action: 'pat.create',
              resource_type: 'pat',
              resource_id: 'pat-12345678',
              ip_addr: '203.0.113.10',
              created_at: '2026-01-01T00:00:00Z',
            },
          ],
        }),
      });
    });
    await page.route('**/api/v1/auth/sessions/revoke-all', async (route) => {
      revokeAllCalled = true;
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ ok: true }) });
    });

    await page.goto('/#settings/security');

    // Audit log & active session visible
    await expect(page.getByText('Current')).toBeVisible();
    await expect(page.getByText('pat.create')).toBeVisible();

    // Issue a PAT and verify one-time secret is shown
    await page.getByPlaceholder('トークン名 (例: claude-mcp)').fill('ci-readonly');
    await page.getByRole('button', { name: '発行' }).click();
    await expect(page.getByText('発行されたトークン（今回のみ表示）')).toBeVisible();
    await expect(page.getByText('vpat_abc123_super_secret_one_time_value')).toBeVisible();

    // Revoke all sessions logs user out to LoginPage
    await page.getByRole('button', { name: 'すべて失効' }).click();
    expect(revokeAllCalled).toBe(true);
    await expect(page.getByRole('button', { name: /^Sign in$/i })).toBeVisible();
  });

  // @owasp OWASP-A05-05, ASVS-V01-06, ASVS-V03-08
  test('sanitizes XSS payloads and enforces noopener noreferrer on external links in Chat Markdown', async ({ page }) => {
    const xssSession = {
      id: 'sess-xss-1',
      workspace_id: 'ws-1',
      agent_id: 'ag-1',
      provider: 'claude',
      title: 'XSS Check',
      status: 'completed',
      prompt: 'test xss',
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
    };

    await mockAuthenticatedApp(page, { sessions: [xssSession] });

    await page.route('**/api/v1/sessions/sess-xss-1/events**', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          events: [
            {
              id: 1,
              session_id: 'sess-xss-1',
              kind: 'assistant_message',
              payload: {
                text: [
                  'Security check output:',
                  '<script>window.__xss = "script-tag";</script>',
                  '<img src="x" onerror="window.__xss = \'img-onerror\'" />',
                  '[Malicious JS Link](javascript:window.__xss="js-uri")',
                  '[Safe External](https://example.com/docs)',
                ].join('\n\n'),
              },
              created_at: '2026-01-01T00:00:00Z',
            },
          ],
        }),
      });
    });

    await page.goto('/#chat/s/sess-xss-1');

    const mdBody = page.locator('.markdown-body').first();
    await expect(mdBody).toBeVisible();
    await expect(mdBody.getByText('Security check output:')).toBeVisible();

    // Verify no script executed and no <script> elements injected
    const xssVal = await page.evaluate(() => (window as any).__xss);
    expect(xssVal).toBeUndefined();
    await expect(mdBody.locator('script')).toHaveCount(0);

    // Verify javascript: URL is neutralized
    const jsLinks = mdBody.locator('a[href^="javascript:"]');
    await expect(jsLinks).toHaveCount(0);

    // Verify external link enforces target="_blank" and rel="noopener noreferrer"
    const extLink = mdBody.getByRole('link', { name: 'Safe External' });
    await expect(extLink).toHaveAttribute('href', 'https://example.com/docs');
    await expect(extLink).toHaveAttribute('target', '_blank');
    await expect(extLink).toHaveAttribute('rel', 'noopener noreferrer');
  });

  // @owasp OWASP-A05-06, ASVS-V01-07
  test('safely escapes HTML and script XSS payloads in CodeDiffViewer without executing scripts', async ({ page }) => {
    const diffSession = {
      id: 'sess-diff-xss',
      agent_id: 'agent-1',
      provider: 'claude',
      title: 'Diff XSS Check',
      status: 'completed',
      prompt: 'check diff xss',
      work_dir: '/home/dev/workspace',
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
    };
    const xssPatch = [
      'diff --git a/src/template.html b/src/template.html',
      'index 1111111..2222222 100644',
      '--- a/src/template.html',
      '+++ b/src/template.html',
      '@@ -1,2 +1,4 @@',
      ' <div>safe</div>',
      '-<span>old</span>',
      '+<script>window.__diffXss = "script-fired";</script>',
      '+<img src="x" onerror="window.__diffXss = \'img-fired\'" />',
      '+<svg onload="window.__diffXss = \'svg-fired\'"></svg>',
    ].join('\n');

    await mockAuthenticatedApp(page, { sessions: [diffSession] });
    await page.route('**/api/v1/agents', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          agents: [
            {
              id: 'agent-1',
              name: 'devbox',
              status: 'online',
              providers: ['claude'],
              allowed_roots: ['/home/dev/workspace'],
            },
          ],
          releases: [],
        }),
      });
    });
    await page.route('**/api/v1/agents/*/models**', async (route) => {
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ provider: 'claude', models: [] }) });
    });
    await page.route('**/api/v1/settings/user', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ review: { sensitive_filter_enabled: true }, presets: [] }),
      });
    });
    await page.route('**/api/v1/sessions/sess-diff-xss/events**', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          events: [
            {
              id: 1,
              session_id: 'sess-diff-xss',
              kind: 'tool_call',
              payload: {
                tool: 'edit_file',
                kind: 'edit',
                command: '/home/dev/workspace/src/template.html',
                paths: ['/home/dev/workspace/src/template.html'],
              },
              created_at: '2026-01-01T00:00:00Z',
            },
          ],
        }),
      });
    });
    await page.route('**/api/v1/agents/agent-1/git/changes**', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          is_git_repo: true,
          repo_root: '/home/dev/workspace',
          branch: 'main',
          files: [
            {
              path: 'src/template.html',
              status: 'modified',
              staged: false,
              unstaged: true,
              is_new: false,
              additions: 3,
              deletions: 1,
              patch: xssPatch,
              blocked: false,
            },
          ],
        }),
      });
    });

    await page.goto('/#chat/s/sess-diff-xss');
    const row = page.getByTestId('review-file-row-src/template.html');
    await expect(row).toBeVisible();
    await row.getByRole('button', { name: 'Diff' }).click();

    const diffModal = page.getByTestId('code-diff-modal');
    await expect(diffModal).toBeVisible();
    await expect(diffModal.getByText('window.__diffXss', { exact: false }).first()).toBeVisible();

    const xssFired = await page.evaluate(() => (window as any).__diffXss);
    expect(xssFired).toBeUndefined();
    await expect(diffModal.locator('script')).toHaveCount(0);
    await expect(diffModal.locator('img[onerror]')).toHaveCount(0);
    await expect(diffModal.locator('svg[onload]')).toHaveCount(0);
  });

  // @owasp ASVS-V14-03, ASVS-V03-07
  test('never stores credentials or PAT secrets in browser storage and loads only self-hosted assets', async ({ page }) => {
    await mockAuthenticatedApp(page);

    const rawPatSecret = 'vpt_never_persist_in_web_storage_secret_999';
    const submittedPassword = 'Super-Secret-Password-Never-In-Storage-1!';

    await page.route('**/api/v1/auth/passkeys', async (route) => {
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ passkeys: [] }) });
    });
    await page.route('**/api/v1/auth/sessions', async (route) => {
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [], current_session_id: 's1' }) });
    });
    await page.route('**/api/v1/auth/pats', async (route) => {
      if (route.request().method() === 'POST') {
        await route.fulfill({
          status: 201,
          contentType: 'application/json',
          body: JSON.stringify({
            token: { id: 'pat-storage-1', name: 'storage-check', prefix: 'vpt_never_pe', scopes: ['workspace:read'] },
            secret: rawPatSecret,
          }),
        });
        return;
      }
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tokens: [] }) });
    });
    await page.route('**/api/v1/audit-logs', async (route) => {
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ audit_logs: [] }) });
    });
    await page.route('**/api/v1/auth/password', async (route) => {
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ ok: true }) });
    });

    // 1. Change password
    await page.goto('/#settings');
    const pwInputs = page.locator('input[type="password"]');
    await pwInputs.nth(0).fill('Old-Password-1234!');
    await pwInputs.nth(1).fill(submittedPassword);
    await pwInputs.nth(2).fill(submittedPassword);
    await page.getByRole('button', { name: 'パスワードを更新' }).click();

    // 2. Issue a PAT
    await page.goto('/#settings/security');
    await page.getByPlaceholder('トークン名 (例: claude-mcp)').fill('storage-check');
    await page.getByRole('button', { name: '発行' }).click();
    await expect(page.getByText(rawPatSecret)).toBeVisible();

    // 3. Verify localStorage and sessionStorage contain zero secrets (ASVS-V14-03)
    const storageDump = await page.evaluate(() => {
      const dump = (s: Storage) =>
        Object.fromEntries(Array.from({ length: s.length }, (_, i) => [s.key(i)!, s.getItem(s.key(i)!)]));
      return JSON.stringify({ local: dump(window.localStorage), session: dump(window.sessionStorage) });
    });
    expect(storageDump).not.toContain(rawPatSecret);
    expect(storageDump).not.toContain(submittedPassword);
    expect(storageDump).not.toContain('Old-Password-1234!');
    expect(storageDump).not.toContain('vps_');
    expect(storageDump).not.toContain('vpt_');

    // 4. Verify all loaded <script> and stylesheet <link> assets are same-origin (no unverified external CDNs) (ASVS-V03-07)
    const externalAssets = await page.evaluate(() => {
      const origin = window.location.origin;
      const bad: string[] = [];
      document.querySelectorAll('script[src], link[rel="stylesheet"][href]').forEach((el) => {
        const attr = el.getAttribute('src') || el.getAttribute('href') || '';
        if (!attr) return;
        const resolved = new URL(attr, origin);
        if (resolved.origin !== origin) {
          bad.push(resolved.href);
        }
      });
      return bad;
    });
    expect(externalAssets).toEqual([]);
  });
});
