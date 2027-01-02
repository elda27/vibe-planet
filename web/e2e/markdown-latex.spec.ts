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
  id: 'user-latex-1',
  username: 'alice',
  email: 'alice@example.com',
  display_name: 'Alice',
  role: 'admin',
  created_at: '2026-01-01T00:00:00Z',
};

async function mockChatSessionWithMarkdown(page: Page, sessionId: string, markdownText: string) {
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
  await page.route('**/api/v1/local-history**', async (route) => {
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ sessions: [], errors: [] }) });
  });

  const session = {
    id: sessionId,
    workspace_id: 'ws-1',
    agent_id: 'ag-1',
    provider: 'claude',
    title: 'LaTeX Rendering Check',
    status: 'completed',
    prompt: 'show math',
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
  };

  await page.route('**/api/v1/sessions', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ sessions: [session] }),
    });
  });

  await page.route(`**/api/v1/sessions/${sessionId}/events**`, async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        events: [
          {
            id: 1,
            session_id: sessionId,
            kind: 'assistant_message',
            payload: { text: markdownText },
            created_at: '2026-01-01T00:00:00Z',
          },
        ],
      }),
    });
  });
}

test.describe('LaTeX Math Rendering in Markdown', () => {
  test('renders inline and display LaTeX formulas using $...$, $$...$$, \\(...\\), and \\[...\\] with self-hosted KaTeX styles', async ({ page }) => {
    const markdown = [
      'エネルギーは $E = mc^2$ で表されます。',
      '',
      '$$',
      '\\int_0^\\infty e^{-x^2} dx = \\frac{\\sqrt{\\pi}}{2}',
      '$$',
      '',
      'オイラーの等式は \\( e^{i\\pi} + 1 = 0 \\) です。',
      '',
      '\\[',
      '\\sum_{k=1}^{n} k = \\frac{n(n+1)}{2}',
      '\\]',
      '',
      '日本語テキスト入り: $\\text{速度} = \\frac{\\text{距離}}{\\text{時間}}$',
    ].join('\n');

    await mockChatSessionWithMarkdown(page, 'sess-latex-1', markdown);
    await page.goto('/#chat/s/sess-latex-1');

    const mdBody = page.locator('.markdown-body').first();
    await expect(mdBody).toBeVisible();

    // 5 total KaTeX equations (3 inline + 2 display)
    const katexNodes = mdBody.locator('.katex');
    await expect(katexNodes).toHaveCount(5);

    // 2 display equations ($$...$$ and \[...\])
    const displayNodes = mdBody.locator('.katex-display');
    await expect(displayNodes).toHaveCount(2);

    // Display equations must not be wrapped inside custom CodeBlock components
    await expect(mdBody.locator('.md-code-block')).toHaveCount(0);

    // Verify rendered MathML annotations preserve the source expressions
    const annotations = await mdBody.locator('.katex-mathml annotation').allTextContents();
    expect(annotations.some((t) => t.includes('E = mc^2'))).toBe(true);
    expect(annotations.some((t) => t.includes('\\int_0^\\infty'))).toBe(true);
    expect(annotations.some((t) => t.includes('e^{i\\pi} + 1 = 0'))).toBe(true);
    expect(annotations.some((t) => t.includes('\\sum_{k=1}^{n}'))).toBe(true);
    expect(annotations.some((t) => t.includes('\\text{速度}'))).toBe(true);

    // Verify KaTeX CSS is loaded and properly styles .katex-mathml (screen-reader only) and .katex-display (overflow-x: auto)
    const styles = await mdBody.evaluate((el) => {
      const mathml = el.querySelector('.katex-mathml');
      const display = el.querySelector('.katex-display');
      return {
        mathmlPosition: mathml ? getComputedStyle(mathml).position : null,
        displayOverflowX: display ? getComputedStyle(display).overflowX : null,
      };
    });
    expect(styles.mathmlPosition).toBe('absolute');
    expect(styles.displayOverflowX).toBe('auto');

    // Verify no external CDN stylesheets/scripts were loaded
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

  test('does not misparse currency amounts, shell variables, inline code, or fenced code blocks as LaTeX', async ({ page }) => {
    const markdown = [
      'Pricing is $5/month or $10/month (range $10-$20).',
      '',
      'Check $HOME and $PATH before running.',
      '',
      'Inline code stays literal: `$E = mc^2$` and `\\(a + b\\)`.',
      '',
      '```bash',
      'echo "$HOME" "$PATH" "$((1 + 2))"',
      '```',
      '',
      '```latex',
      '\\[ x^2 + y^2 = z^2 \\]',
      '```',
      '',
      'Real math still renders: $a^2 + b^2 = c^2$.',
    ].join('\n');

    await mockChatSessionWithMarkdown(page, 'sess-latex-code', markdown);
    await page.goto('/#chat/s/sess-latex-code');

    const mdBody = page.locator('.markdown-body').first();
    await expect(mdBody).toBeVisible();

    // Only the single real formula ($a^2 + b^2 = c^2$) should render via KaTeX
    await expect(mdBody.locator('.katex')).toHaveCount(1);
    await expect(mdBody.locator('.katex-mathml annotation')).toHaveText('a^2 + b^2 = c^2');

    // Currency and shell variable text remain intact
    await expect(mdBody.getByText('Pricing is $5/month or $10/month (range $10-$20).')).toBeVisible();
    await expect(mdBody.getByText('Check $HOME and $PATH before running.')).toBeVisible();

    // Inline code and fenced code blocks remain code
    await expect(mdBody.locator('code', { hasText: '$E = mc^2$' })).toBeVisible();
    await expect(mdBody.locator('code', { hasText: '\\(a + b\\)' })).toBeVisible();
    await expect(mdBody.locator('.md-code-block')).toHaveCount(2);
    await expect(mdBody.locator('.md-code-block', { hasText: '\\[ x^2 + y^2 = z^2 \\]' })).toBeVisible();
  });

  // @owasp OWASP-A05-05, ASVS-V01-06
  test('gracefully handles malformed LaTeX, blocks KaTeX XSS commands, and mitigates macro expansion DoS', async ({ page }) => {
    const markdown = [
      'Before malformed.',
      '',
      'Malformed formula: $\\frac{1$',
      '',
      'Untrusted href: $\\href{javascript:window.__latexXss="href"}{ClickMe}$',
      '',
      'Untrusted htmlClass: $\\htmlClass{evil-katex-class}{x}$',
      '',
      'Script inside text: $\\text{<script>window.__latexXss="script"</script>}$',
      '',
      'Macro bomb: $\\def\\a{\\a\\a}\\a$',
      '',
      'After all edge cases: $x + 1 = 2$',
    ].join('\n');

    await mockChatSessionWithMarkdown(page, 'sess-latex-sec', markdown);
    await page.goto('/#chat/s/sess-latex-sec');

    const mdBody = page.locator('.markdown-body').first();
    await expect(mdBody).toBeVisible();
    await expect(mdBody.getByText('Before malformed.')).toBeVisible();
    await expect(mdBody.getByText('After all edge cases:')).toBeVisible();

    // Valid formula at the end still renders cleanly
    const annotations = await mdBody.locator('.katex-mathml annotation').allTextContents();
    expect(annotations.some((t) => t.includes('x + 1 = 2'))).toBe(true);

    // No XSS executed, no <script>, no javascript: links, no injected untrusted class
    const xssVal = await page.evaluate(() => (window as any).__latexXss);
    expect(xssVal).toBeUndefined();
    await expect(mdBody.locator('script')).toHaveCount(0);
    await expect(mdBody.locator('a[href^="javascript:"]')).toHaveCount(0);
    await expect(mdBody.locator('.evil-katex-class')).toHaveCount(0);
  });

  test('renders matrices with \\\\, standalone single-line $$...$$, fenced math blocks, and formulas inside GFM tables', async ({ page }) => {
    const markdown = [
      '$$a^2 + b^2 = c^2$$',
      '',
      '\\[',
      'A = \\begin{pmatrix}',
      '1 & 2 \\\\',
      '3 & 4',
      '\\end{pmatrix}',
      '\\]',
      '',
      '```math',
      '\\nabla \\cdot \\mathbf{E} = \\frac{\\rho}{\\varepsilon_0}',
      '```',
      '',
      '| 名称 | 数式 |',
      '| --- | --- |',
      '| ピタゴラス | $a^2 + b^2 = c^2$ |',
      '| オイラー | \\(e^{i\\pi} + 1 = 0\\) |',
    ].join('\n');

    await mockChatSessionWithMarkdown(page, 'sess-latex-complex', markdown);
    await page.goto('/#chat/s/sess-latex-complex');

    const mdBody = page.locator('.markdown-body').first();
    await expect(mdBody).toBeVisible();

    // 3 display blocks (standalone $$...$$, matrix \[...\], fenced ```math) + 2 inline formulas in table
    await expect(mdBody.locator('.katex-display')).toHaveCount(3);
    await expect(mdBody.locator('.katex')).toHaveCount(5);

    // Table renders intact with 2 body rows containing KaTeX formulas
    await expect(mdBody.locator('table tbody tr')).toHaveCount(2);
    await expect(mdBody.locator('table .katex')).toHaveCount(2);

    // None of the display math blocks (including ```math) should become a CodeBlock
    await expect(mdBody.locator('.md-code-block')).toHaveCount(0);
  });

  test('renders indented $$...$$ and \\[...\\] inside bullet, numbered, and nested lists without inverting delimiters', async ({ page }) => {
    const markdown = [
      '- 各テーブル（`Base`, `VS`, `ECOG`, `ECG`, `QS1`）は $z$ の観測値 $p(x_m \\mid z)$ とみなす。',
      '- もし `QS1` や `ECG` が欠損していれば、**補完せず単にその尤度項を式から外す**：',
      '  $$p(z \\mid x_{\\text{obs}}) \\propto p(z) \\prod_{m \\in \\text{obs}} p(x_m \\mid z)$$',
      '- 観測が少ない患者ほど事後分布 $p(z \\mid x_{\\text{obs}})$ の分散が**自動的に広く**なります。',
      '- 最後に、生存リスクをこの事後分布で周辺化します：',
      '  $$\\hat{r}(x_{\\text{obs}}) = \\int f(z)\\, p(z \\mid x_{\\text{obs}})\\, dz$$',
      '',
      '**強み**:',
      '- このデータ規模（$N=1,146$）なら $\\mu_{z|0}$ と $\\Sigma_{z|0}$ が**完全閉形式**で計算できます。',
      '',
      '1. 番号付きリスト内の `\\[...\\]`:',
      '   \\[',
      '   \\mathcal{L}(\\theta) = \\sum_{i=1}^{N} \\log p(x_i \\mid \\theta)',
      '   \\]',
      '2. ネストリスト内のインデントずれ `$$`:',
      '   - 補題:',
      '     $$',
      'a + b = c',
      '$$',
    ].join('\n');

    await mockChatSessionWithMarkdown(page, 'sess-latex-list-indent', markdown);
    await page.goto('/#chat/s/sess-latex-list-indent');

    const mdBody = page.locator('.markdown-body').first();
    await expect(mdBody).toBeVisible();

    // Zero KaTeX errors (previously indented $$ inverted delimiters and turned prose into .katex-error)
    await expect(mdBody.locator('.katex-error')).toHaveCount(0);

    // 4 display formulas (2 indented $$...$$ in bullets + 1 indented \[...\] in numbered list + 1 nested $$)
    await expect(mdBody.locator('.katex-display')).toHaveCount(4);

    // Total 10 KaTeX formulas (6 inline + 4 display)
    await expect(mdBody.locator('.katex')).toHaveCount(10);

    // Strong formatting and prose after display formulas remain properly rendered as Markdown, not swallowed into math
    await expect(mdBody.locator('strong', { hasText: '自動的に広く' })).toBeVisible();
    await expect(mdBody.locator('strong', { hasText: '強み' })).toBeVisible();
    await expect(mdBody.locator('strong', { hasText: '完全閉形式' })).toBeVisible();
  });
});
