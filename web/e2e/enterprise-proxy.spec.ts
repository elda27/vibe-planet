import { test, expect, Page } from '@playwright/test';

const baseAuthConfig = {
  oidc_enabled: false,
  oidc_display_name: 'SSO',
  passkey_enabled: true,
  allow_registration: false,
  cf_access_enabled: false,
  trust_domain: 'vibe-planet.corp.local',
  mtls_public_url: 'https://agent.vibe-planet.corp.local:8443',
  agent_relay_url: 'https://vibe-planet-agent.example.com',
  base_url: 'http://127.0.0.1:5173',
  ca_algorithm: 'ML-DSA-87',
  ca_post_quantum: true,
};

async function mockAppBase(page: Page, role: 'admin' | 'member') {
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
      body: JSON.stringify({
        user: {
          id: role === 'admin' ? 'u-admin' : 'u-member',
          username: role === 'admin' ? 'admin' : 'bob',
          email: role === 'admin' ? 'admin@corp.example' : 'bob@corp.example',
          display_name: role === 'admin' ? 'Corp Admin' : 'Bob Member',
          role,
          created_at: '2026-01-01T00:00:00Z',
        },
        has_password: true,
      }),
    });
  });
  for (const path of [
    '**/api/v1/projects',
    '**/api/v1/agents',
    '**/api/v1/workspaces',
    '**/api/v1/tasks',
    '**/api/v1/sessions',
    '**/api/v1/local-history**',
    '**/api/v1/kanban/workspaces**',
    '**/api/v1/notifications**',
    '**/api/v1/settings/user**',
  ]) {
    await page.route(path, async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          projects: [],
          agents: [],
          releases: [],
          workspaces: [],
          tasks: [],
          sessions: [],
          notifications: [],
          unread_count: 0,
          push_subscriptions: [],
          settings: {
            in_app_enabled: true,
            toast_enabled: true,
            browser_push_enabled: false,
            web_push_enabled: true,
            notify_on_completed: true,
            notify_on_failed: true,
            notify_on_permission: true,
            sound_enabled: false,
          },
        }),
      });
    });
  }
}

test.describe('Enterprise Outbound Proxy Settings UI', () => {
  // @owasp OWASP-A01-21, OWASP-A02-07, ASVS-V13-10
  test('admin configures global/per-service proxy, tests connectivity, saves with password masking, and clears secret', async ({
    page,
  }) => {
    await mockAppBase(page, 'admin');

    let serverState: any = {
      can_edit: true,
      db_override: false,
      allow_registration: false,
      session_ttl_hours: 168,
      agent_cert_ttl_days: 14,
      oidc: {
        enabled: false,
        display_name: 'SSO (OIDC)',
        issuer_url: '',
        client_id: '',
        client_secret_set: false,
        scopes: ['openid', 'profile', 'email'],
        admin_groups: [],
        allowed_groups: [],
        groups_claim: 'groups',
        auto_create: true,
        callback_url: 'http://127.0.0.1:5173/api/v1/auth/oidc/callback',
      },
      cloudflare_access: {
        enabled: false,
        team_domain: '',
        audience: '',
        auto_login: false,
      },
      outbound_proxy: {
        mode: 'env',
        http_proxy: '',
        https_proxy: '',
        no_proxy: [],
        username: '',
        password_set: false,
        web_push: { mode: 'inherit', password_set: false },
        github: { mode: 'inherit', password_set: false },
        oidc: { mode: 'inherit', password_set: false },
        cf_access: { mode: 'inherit', password_set: false },
      },
      system: {
        base_url: baseAuthConfig.base_url,
        trust_domain: baseAuthConfig.trust_domain,
        mtls_public_url: baseAuthConfig.mtls_public_url,
        agent_relay_url: baseAuthConfig.agent_relay_url,
      },
    };

    const capturedPutBodies: any[] = [];
    const capturedTestBodies: any[] = [];

    await page.route('**/api/v1/settings/server', async (route) => {
      if (route.request().method() === 'GET') {
        await route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify(serverState),
        });
        return;
      }
      if (route.request().method() === 'PUT') {
        const body = route.request().postDataJSON();
        capturedPutBodies.push(body);
        const op = body.outbound_proxy || {};
        serverState = {
          ...serverState,
          db_override: true,
          outbound_proxy: {
            mode: op.mode || 'env',
            http_proxy: op.http_proxy || '',
            https_proxy: op.https_proxy || '',
            no_proxy: op.no_proxy || [],
            username: op.username || '',
            password_set: op.clear_password ? false : Boolean(op.password) || serverState.outbound_proxy.password_set,
            web_push: {
              mode: op.web_push?.mode || 'inherit',
              proxy_url: op.web_push?.proxy_url || '',
              username: op.web_push?.username || '',
              password_set: op.web_push?.clear_password
                ? false
                : Boolean(op.web_push?.password) || serverState.outbound_proxy.web_push.password_set,
            },
            github: {
              mode: op.github?.mode || 'inherit',
              proxy_url: op.github?.proxy_url || '',
              username: op.github?.username || '',
              password_set: Boolean(op.github?.password) || serverState.outbound_proxy.github.password_set,
            },
            oidc: {
              mode: op.oidc?.mode || 'inherit',
              proxy_url: op.oidc?.proxy_url || '',
              username: op.oidc?.username || '',
              password_set: Boolean(op.oidc?.password) || serverState.outbound_proxy.oidc.password_set,
            },
            cf_access: {
              mode: op.cf_access?.mode || 'inherit',
              proxy_url: op.cf_access?.proxy_url || '',
              username: op.cf_access?.username || '',
              password_set: Boolean(op.cf_access?.password) || serverState.outbound_proxy.cf_access.password_set,
            },
          },
        };
        await route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify(serverState),
        });
        return;
      }
      await route.continue();
    });

    await page.route('**/api/v1/settings/proxy/test', async (route) => {
      const body = route.request().postDataJSON();
      capturedTestBodies.push(body);
      if (body.outbound_proxy?.web_push?.password === 'wrong-pass') {
        await route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            ok: false,
            service: body.service,
            target_url: body.target_url || 'https://fcm.googleapis.com',
            route: 'proxy',
            proxy_url: 'http://push-svc@push-proxy.corp.local:3128',
            status_code: 407,
            proxy_auth_required: true,
            latency_ms: 19,
            error: 'proxy authentication required (HTTP 407)',
          }),
        });
        return;
      }
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          ok: true,
          service: body.service,
          target_url: body.target_url || 'https://fcm.googleapis.com',
          route: 'proxy',
          proxy_url: 'http://push-svc@push-proxy.corp.local:3128',
          status_code: 200,
          proxy_auth_required: false,
          latency_ms: 27,
        }),
      });
    });

    await page.goto('/#settings/proxy');
    await expect(page.getByTestId('proxy-settings-panel')).toBeVisible();

    // 1. Switch global mode to custom and enter corporate proxy + Basic Auth + NO_PROXY
    await page.getByTestId('proxy-global-mode-custom').click();
    await page.getByTestId('proxy-global-https-url').fill('http://proxy.corp.local:8080');
    await page.getByTestId('proxy-global-no-proxy').fill('10.0.0.0/8, .corp.local');
    await page.getByTestId('proxy-global-username').fill('corp-svc');
    await page.getByTestId('proxy-global-password').fill('SuperSecretProxy!23');

    // 2. Configure per-service overrides: Web Push -> custom proxy, OIDC -> direct (on-prem IdP)
    await page.getByTestId('proxy-service-web_push-mode').selectOption('custom');
    await page.getByTestId('proxy-service-web_push-url').fill('http://push-proxy.corp.local:3128');
    await page.getByTestId('proxy-service-web_push-username').fill('push-svc');
    await page.getByTestId('proxy-service-web_push-password').fill('wrong-pass');
    await page.getByTestId('proxy-service-oidc-mode').selectOption('direct');

    // 3. Test connectivity with wrong password -> displays 407 Proxy Auth diagnostic
    await page.getByTestId('proxy-test-service').selectOption('web_push');
    await page.getByTestId('proxy-test-run').click();
    await expect(page.getByTestId('proxy-test-result')).toContainText('407');
    await expect(page.getByTestId('proxy-test-result')).toContainText('push-proxy.corp.local:3128');

    // 4. Fix password and re-run connectivity test -> succeeds via proxy
    await page.getByTestId('proxy-service-web_push-password').fill('PushSecret#456');
    await page.getByTestId('proxy-test-run').click();
    await expect(page.getByTestId('proxy-test-result')).toContainText('200');
    await expect(page.getByTestId('proxy-test-result')).toContainText('Proxy 経由');
    expect(capturedTestBodies.length).toBe(2);
    expect(capturedTestBodies[1].outbound_proxy.web_push.proxy_url).toBe('http://push-proxy.corp.local:3128');

    // 5. Save proxy settings -> encrypted retention badge appears, password input resets, secret never stored in browser storage
    await page.getByTestId('proxy-settings-save').click();
    await expect(page.getByTestId('proxy-settings-saved')).toBeVisible();
    expect(capturedPutBodies.length).toBe(1);
    expect(capturedPutBodies[0].outbound_proxy.mode).toBe('custom');
    expect(capturedPutBodies[0].outbound_proxy.https_proxy).toBe('http://proxy.corp.local:8080');
    expect(capturedPutBodies[0].outbound_proxy.no_proxy).toEqual(['10.0.0.0/8', '.corp.local']);
    expect(capturedPutBodies[0].outbound_proxy.oidc.mode).toBe('direct');
    expect(capturedPutBodies[0].outbound_proxy.web_push.mode).toBe('custom');

    await expect(page.getByTestId('proxy-global-password')).toHaveValue('');
    await expect(page.getByTestId('proxy-global-password-set')).toBeVisible();
    await expect(page.getByTestId('proxy-service-web_push-password-set')).toBeVisible();

    const bodyText = await page.locator('body').innerText();
    expect(bodyText).not.toContain('SuperSecretProxy!23');
    expect(bodyText).not.toContain('PushSecret#456');

    const storageDump = await page.evaluate(() => JSON.stringify({ local: localStorage, session: sessionStorage }));
    expect(storageDump).not.toContain('SuperSecretProxy!23');
    expect(storageDump).not.toContain('PushSecret#456');

    // 6. Clear saved global proxy password and save again
    await page.getByTestId('proxy-global-clear-password').check();
    await page.getByTestId('proxy-settings-save').click();
    await expect(page.getByTestId('proxy-settings-saved')).toBeVisible();
    expect(capturedPutBodies.length).toBe(2);
    expect(capturedPutBodies[1].outbound_proxy.clear_password).toBe(true);
    await expect(page.getByTestId('proxy-global-password-set')).toHaveCount(0);
  });

  // @owasp OWASP-A01-04, ASVS-V08-04, ASVS-V13-10
  test('non-admin member sees read-only proxy status without admin credentials or edit controls', async ({ page }) => {
    await mockAppBase(page, 'member');
    await page.route('**/api/v1/settings/server', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          can_edit: false,
          db_override: true,
          allow_registration: false,
          session_ttl_hours: 168,
          agent_cert_ttl_days: 14,
          oidc: { enabled: false, display_name: 'SSO', client_secret_set: false, auto_create: false, callback_url: '' },
          cloudflare_access: { enabled: false, auto_login: false },
          outbound_proxy: {
            mode: 'custom',
            password_set: false,
            web_push: { mode: 'custom', password_set: false },
            github: { mode: 'inherit', password_set: false },
            oidc: { mode: 'direct', password_set: false },
            cf_access: { mode: 'inherit', password_set: false },
          },
          system: {
            base_url: baseAuthConfig.base_url,
            trust_domain: baseAuthConfig.trust_domain,
            mtls_public_url: baseAuthConfig.mtls_public_url,
          },
        }),
      });
    });

    await page.goto('/#settings/proxy');
    await expect(page.getByTestId('proxy-settings-panel')).toBeVisible();
    await expect(page.getByText('管理者権限が必要です')).toBeVisible();
    await expect(page.getByTestId('proxy-settings-save')).toHaveCount(0);
    await expect(page.getByTestId('proxy-test-run')).toHaveCount(0);
    await expect(page.getByTestId('proxy-global-password')).toHaveCount(0);
  });
});
