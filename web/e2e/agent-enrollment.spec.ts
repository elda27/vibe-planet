import { test, expect } from '@playwright/test';

const mockAuthConfig = {
  oidc_enabled: false,
  oidc_display_name: '',
  passkey_enabled: false,
  allow_registration: false,
  cf_access_enabled: false,
  trust_domain: 'vibe-planet.local',
  mtls_public_url: 'https://agent.vibe-planet.local',
  agent_relay_url: 'https://vibe-planet-agent.local',
  base_url: 'http://127.0.0.1:5173',
  ca_algorithm: 'ML-DSA-87',
  ca_post_quantum: true,
};

const mockUser = {
  id: 'user-1',
  username: 'admin',
  email: 'admin@example.com',
  display_name: 'Admin User',
  role: 'admin',
  created_at: '2026-01-01T00:00:00Z',
};

const sampleEnrollOnlyForegroundCmd =
  "vibe-planet-agent enroll --server 'https://vibe-planet-agent.local' --mtls-server 'https://agent.vibe-planet.local' --ca-sha256 abcdef123456 --name 'devbox-01' --token vpe_testtoken && vibe-planet-agent run";

const sampleEnrollOnlyDaemonCmd =
  "vibe-planet-agent enroll --server 'https://vibe-planet-agent.local' --mtls-server 'https://agent.vibe-planet.local' --ca-sha256 abcdef123456 --name 'devbox-01' --token vpe_testtoken && vibe-planet-agent service install";

const sampleBundledPrefix = [
  '(set -eu',
  'OS="$(uname -s | tr \'[:upper:]\' \'[:lower:]\')"',
  'case "$(uname -m)" in x86_64|amd64) ARCH=amd64;; aarch64|arm64) ARCH=arm64;; *) ARCH="$(uname -m)";; esac',
  'case "${OS}/${ARCH}" in',
  '  darwin/arm64) WANT=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb;;',
  '  linux/amd64) WANT=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa;;',
  '  *) echo "Unsupported platform: ${OS}/${ARCH}" >&2; exit 1;;',
  'esac',
  'DIR="${VP_INSTALL_DIR:-$HOME/.local/bin}"',
  'BIN="$DIR/vibe-planet-agent"',
  'URL=\'https://vibe-planet-agent.local\'"/api/v1/agents/releases/${OS}/${ARCH}/download"',
  'mkdir -p "$DIR"',
  'TMP="$(mktemp "$DIR/.vibe-planet-agent.XXXXXX")"',
  'trap \'rm -f "$TMP"\' EXIT',
  'if command -v curl >/dev/null 2>&1; then curl -fsSL "$URL" -o "$TMP"; elif command -v wget >/dev/null 2>&1; then wget -qO "$TMP" "$URL"; else echo "curl or wget is required" >&2; exit 1; fi',
  'if command -v sha256sum >/dev/null 2>&1; then GOT="$(sha256sum "$TMP" | awk \'{print $1}\')"; elif command -v shasum >/dev/null 2>&1; then GOT="$(shasum -a 256 "$TMP" | awk \'{print $1}\')"; else echo "sha256sum or shasum is required" >&2; exit 1; fi',
  '[ "$GOT" = "$WANT" ] || { echo "SHA-256 mismatch: got $GOT want $WANT" >&2; exit 1; }',
  'chmod 0755 "$TMP" && mv -f "$TMP" "$BIN" && trap - EXIT',
  'export PATH="$DIR${PATH:+:$PATH}"',
].join('\n');

const sampleBundledForegroundCmd = `${sampleBundledPrefix}\n"$BIN" enroll --server 'https://vibe-planet-agent.local' --mtls-server 'https://agent.vibe-planet.local' --ca-sha256 abcdef123456 --name 'devbox-01' --token vpe_testtoken && "$BIN" run)`;

const sampleBundledDaemonCmd = `${sampleBundledPrefix}\n"$BIN" enroll --server 'https://vibe-planet-agent.local' --mtls-server 'https://agent.vibe-planet.local' --ca-sha256 abcdef123456 --name 'devbox-01' --token vpe_testtoken && "$BIN" service install)`;

const samplePSEnrollOnlyForegroundCmd =
  ".\\vibe-planet-agent.exe enroll --server 'https://vibe-planet-agent.local' --mtls-server 'https://agent.vibe-planet.local' --ca-sha256 abcdef123456 --name 'devbox-01' --token vpe_testtoken; if ($?) { .\\vibe-planet-agent.exe run }";

const samplePSEnrollOnlyDaemonCmd =
  ".\\vibe-planet-agent.exe enroll --server 'https://vibe-planet-agent.local' --mtls-server 'https://agent.vibe-planet.local' --ca-sha256 abcdef123456 --name 'devbox-01' --token vpe_testtoken; if ($?) { .\\vibe-planet-agent.exe service install }";

const samplePSBundledPrefix = [
  '& {',
  "  $ErrorActionPreference = 'Stop'",
  "  $arch = switch ($env:PROCESSOR_ARCHITECTURE) { 'ARM64' { 'arm64' } 'AMD64' { 'amd64' } default { [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLower() } }",
  '  $want = switch ("windows/$arch") {',
  "    'windows/amd64' { 'cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc' }",
  '    default { throw "Unsupported platform: windows/$arch" }',
  '  }',
  "  $dir = if ($env:VP_INSTALL_DIR) { $env:VP_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'Programs\\vibe-planet' }",
  "  $bin = Join-Path $dir 'vibe-planet-agent.exe'",
  '  $url = \'https://vibe-planet-agent.local\' + "/api/v1/agents/releases/windows/$arch/download"',
].join('\n');

const samplePSBundledForegroundCmd = `${samplePSBundledPrefix}\n  & $bin enroll --server 'https://vibe-planet-agent.local' --mtls-server 'https://agent.vibe-planet.local' --ca-sha256 abcdef123456 --name 'devbox-01' --token vpe_testtoken\n  if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }\n  & $bin run\n}`;

const samplePSBundledDaemonCmd = `${samplePSBundledPrefix}\n  & $bin enroll --server 'https://vibe-planet-agent.local' --mtls-server 'https://agent.vibe-planet.local' --ca-sha256 abcdef123456 --name 'devbox-01' --token vpe_testtoken\n  if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }\n  & $bin service install\n}`;

const mockReleases = [
  {
    os: 'linux',
    arch: 'amd64',
    version: '0.1.25',
    sha256: 'a'.repeat(64),
    size: 12_500_000,
    filename: 'vibe-planet-agent-linux-amd64',
    mod_time: '2026-01-01T00:00:00Z',
  },
  {
    os: 'darwin',
    arch: 'arm64',
    version: '0.1.25',
    sha256: 'b'.repeat(64),
    size: 12_100_000,
    filename: 'vibe-planet-agent-darwin-arm64',
    mod_time: '2026-01-01T00:00:00Z',
  },
];

async function setupAuthenticatedApp(page: import('@playwright/test').Page) {
  await page.addInitScript(() => {
    const writes: string[] = [];
    (window as any).__copiedTexts = writes;
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: {
        writeText: async (text: string) => {
          writes.push(text);
        },
      },
    });
  });

  await page.routeWebSocket('**/api/v1/ws**', () => {});
  await page.route('**/api/v1/auth/config', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(mockAuthConfig) });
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
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ agents: [], releases: mockReleases, server_version: '0.1.25' }),
    });
  });
  await page.route('**/api/v1/workspaces', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) });
  });
  await page.route('**/api/v1/kanban/workspaces**', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workspaces: [] }) });
  });
  await page.route('**/api/v1/tasks', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ tasks: [] }) });
  });
  await page.route('**/api/v1/sessions', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [] }) });
  });
  await page.route('**/api/v1/local-history**', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [], errors: [] }) });
  });
  await page.route('**/api/v1/notifications/settings', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ enabled: false }) });
  });
  await page.route('**/api/v1/notifications**', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ notifications: [], unread_count: 0 }) });
  });
}

test.describe('Agent Enrollment Pairing Commands', () => {
  test('bundles binary download by default and toggles between bundled and enroll-only commands', async ({ page }) => {
    await setupAuthenticatedApp(page);

    await page.route('**/api/v1/agents/enrollment-tokens', async (route) => {
      await route.fulfill({
        status: 201,
        contentType: 'application/json',
        body: JSON.stringify({
          token: 'vpe_testtoken',
          command: sampleBundledForegroundCmd,
          daemon_command: sampleBundledDaemonCmd,
          enroll_only_command: sampleEnrollOnlyForegroundCmd,
          enroll_only_daemon_command: sampleEnrollOnlyDaemonCmd,
          download_included: true,
          platforms: ['darwin/arm64', 'linux/amd64'],
          mtls_endpoint: 'https://agent.vibe-planet.local',
          server_url: 'https://vibe-planet-agent.local',
          ca_sha256: 'abcdef123456',
          ca_algorithm: 'ML-DSA-87',
        }),
      });
    });

    await page.setViewportSize({ width: 1280, height: 900 });
    await page.goto('/');

    await page.getByRole('navigation').getByRole('button', { name: /Agents/i }).click();
    await page.getByRole('button', { name: /Connect New Agent/i }).click();

    await page.getByPlaceholder('macbook-pro or devbox-01').fill('devbox-01');
    await page.getByRole('button', { name: /Generate Pairing Command/i }).click();

    const downloadToggle = page.getByLabel(/Include binary download/i);
    await expect(downloadToggle).toBeVisible();
    await expect(downloadToggle).toBeChecked();

    const fgCard = page.getByTestId('enroll-command-foreground');
    const daemonCard = page.getByTestId('enroll-command-daemon');

    await expect(fgCard).toBeVisible();
    await expect(daemonCard).toBeVisible();

    await expect(fgCard).toContainText('/api/v1/agents/releases/${OS}/${ARCH}/download');
    await expect(fgCard).toContainText('"$BIN" run)');
    await expect(daemonCard).toContainText('/api/v1/agents/releases/${OS}/${ARCH}/download');
    await expect(daemonCard).toContainText('"$BIN" service install)');

    // Side-by-side layout on desktop viewport
    const fgBox = await fgCard.boundingBox();
    const daemonBox = await daemonCard.boundingBox();
    expect(fgBox).not.toBeNull();
    expect(daemonBox).not.toBeNull();
    expect(Math.abs((fgBox!.y ?? 0) - (daemonBox!.y ?? 0))).toBeLessThan(8);
    expect(daemonBox!.x).toBeGreaterThan(fgBox!.x);

    // Independent copy buttons copy the exact bundled commands
    await fgCard.getByRole('button', { name: /Copy foreground command/i }).click();
    await daemonCard.getByRole('button', { name: /Copy daemon command/i }).click();

    // Unchecking the binary download toggle switches both cards & copy buttons to enroll-only commands
    await downloadToggle.uncheck();
    await expect(downloadToggle).not.toBeChecked();
    await expect(fgCard).toContainText(sampleEnrollOnlyForegroundCmd);
    await expect(daemonCard).toContainText(sampleEnrollOnlyDaemonCmd);

    await fgCard.getByRole('button', { name: /Copy foreground command/i }).click();
    await daemonCard.getByRole('button', { name: /Copy daemon command/i }).click();

    const copied = await page.evaluate(() => (window as any).__copiedTexts as string[]);
    expect(copied).toEqual([
      sampleBundledForegroundCmd,
      sampleBundledDaemonCmd,
      sampleEnrollOnlyForegroundCmd,
      sampleEnrollOnlyDaemonCmd,
    ]);
  });

  test('falls back to derived daemon command when API omits daemon_command', async ({ page }) => {
    await setupAuthenticatedApp(page);

    await page.route('**/api/v1/agents/enrollment-tokens', async (route) => {
      await route.fulfill({
        status: 201,
        contentType: 'application/json',
        body: JSON.stringify({
          token: 'vpe_testtoken',
          command: sampleEnrollOnlyForegroundCmd,
          mtls_endpoint: 'https://agent.vibe-planet.local',
        }),
      });
    });

    await page.goto('/');
    await page.getByRole('navigation').getByRole('button', { name: /Agents/i }).click();
    await page.getByRole('button', { name: /Connect New Agent/i }).click();
    await page.getByPlaceholder('macbook-pro or devbox-01').fill('devbox-01');
    await page.getByRole('button', { name: /Generate Pairing Command/i }).click();

    await expect(page.getByLabel(/Include binary download/i)).toHaveCount(0);
    await expect(page.getByTestId('enroll-command-foreground')).toContainText(sampleEnrollOnlyForegroundCmd);
    await expect(page.getByTestId('enroll-command-daemon')).toContainText(sampleEnrollOnlyDaemonCmd);
  });

  test('derives bundled daemon command when API omits daemon_command for bundled install command', async ({ page }) => {
    await setupAuthenticatedApp(page);

    await page.route('**/api/v1/agents/enrollment-tokens', async (route) => {
      await route.fulfill({
        status: 201,
        contentType: 'application/json',
        body: JSON.stringify({
          token: 'vpe_testtoken',
          command: sampleBundledForegroundCmd,
          download_included: true,
          mtls_endpoint: 'https://agent.vibe-planet.local',
        }),
      });
    });

    await page.goto('/');
    await page.getByRole('navigation').getByRole('button', { name: /Agents/i }).click();
    await page.getByRole('button', { name: /Connect New Agent/i }).click();
    await page.getByPlaceholder('macbook-pro or devbox-01').fill('devbox-01');
    await page.getByRole('button', { name: /Generate Pairing Command/i }).click();

    await expect(page.getByTestId('enroll-command-foreground')).toContainText('"$BIN" run)');
    await expect(page.getByTestId('enroll-command-daemon')).toContainText('"$BIN" service install)');
  });

  test('switches between Linux/macOS and Windows (PowerShell) pairing commands including bundled download and enroll-only toggle', async ({ page }) => {
    await setupAuthenticatedApp(page);

    await page.route('**/api/v1/agents', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          agents: [],
          releases: [
            ...mockReleases,
            {
              os: 'windows',
              arch: 'amd64',
              version: '0.1.25',
              sha256: 'c'.repeat(64),
              size: 12_800_000,
              filename: 'vibe-planet-agent-windows-amd64.exe',
              mod_time: '2026-01-01T00:00:00Z',
            },
          ],
          server_version: '0.1.25',
        }),
      });
    });

    await page.route('**/api/v1/agents/enrollment-tokens', async (route) => {
      await route.fulfill({
        status: 201,
        contentType: 'application/json',
        body: JSON.stringify({
          token: 'vpe_testtoken',
          command: sampleBundledForegroundCmd,
          daemon_command: sampleBundledDaemonCmd,
          enroll_only_command: sampleEnrollOnlyForegroundCmd,
          enroll_only_daemon_command: sampleEnrollOnlyDaemonCmd,
          download_included: true,
          platforms: ['darwin/arm64', 'linux/amd64', 'windows/amd64'],
          powershell_command: samplePSBundledForegroundCmd,
          powershell_daemon_command: samplePSBundledDaemonCmd,
          powershell_enroll_only_command: samplePSEnrollOnlyForegroundCmd,
          powershell_enroll_only_daemon_command: samplePSEnrollOnlyDaemonCmd,
          powershell_download_included: true,
          windows_platforms: ['windows/amd64'],
          mtls_endpoint: 'https://agent.vibe-planet.local',
          server_url: 'https://vibe-planet-agent.local',
          ca_sha256: 'abcdef123456',
          ca_algorithm: 'ML-DSA-87',
        }),
      });
    });

    await page.setViewportSize({ width: 1280, height: 900 });
    await page.goto('/');

    await page.getByRole('navigation').getByRole('button', { name: /Agents/i }).click();
    await page.getByRole('button', { name: /Connect New Agent/i }).click();

    await expect(page.getByRole('link', { name: /windows\/amd64/i })).toBeVisible();

    await page.getByPlaceholder('macbook-pro or devbox-01').fill('win-devbox');
    await page.getByRole('button', { name: /Generate Pairing Command/i }).click();

    const fgCard = page.getByTestId('enroll-command-foreground');
    const daemonCard = page.getByTestId('enroll-command-daemon');

    await expect(daemonCard).toContainText('Task Scheduler');
    await expect(fgCard).toContainText('"$BIN" run)');

    // Switch to Windows (PowerShell)
    await page.getByRole('button', { name: /Windows \(PowerShell\)/i }).click();

    await expect(fgCard).toContainText('/api/v1/agents/releases/windows/$arch/download');
    await expect(fgCard).toContainText('& $bin run');
    await expect(daemonCard).toContainText('& $bin service install');
    await expect(daemonCard).toContainText('vibe-planet-agent.exe service status');

    await fgCard.getByRole('button', { name: /Copy foreground command/i }).click();
    await daemonCard.getByRole('button', { name: /Copy daemon command/i }).click();

    // Uncheck binary download -> enroll-only PowerShell commands
    const downloadToggle = page.getByLabel(/Include binary download/i);
    await downloadToggle.uncheck();
    await expect(fgCard).toContainText(samplePSEnrollOnlyForegroundCmd);
    await expect(daemonCard).toContainText(samplePSEnrollOnlyDaemonCmd);

    await fgCard.getByRole('button', { name: /Copy foreground command/i }).click();
    await daemonCard.getByRole('button', { name: /Copy daemon command/i }).click();

    const copied = await page.evaluate(() => (window as any).__copiedTexts as string[]);
    expect(copied).toEqual([
      samplePSBundledForegroundCmd,
      samplePSBundledDaemonCmd,
      samplePSEnrollOnlyForegroundCmd,
      samplePSEnrollOnlyDaemonCmd,
    ]);

    // Switch back to Linux / macOS
    await page.getByRole('button', { name: /Linux \/ macOS/i }).click();
    await expect(fgCard).toContainText(sampleEnrollOnlyForegroundCmd);
    await expect(daemonCard).toContainText(sampleEnrollOnlyDaemonCmd);
  });
});
