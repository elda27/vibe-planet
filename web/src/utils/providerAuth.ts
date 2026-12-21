const LOGIN_SUPPORTED_PROVIDERS = new Set([
  'agy',
  'antigravity',
  'agy-acp',
  'antigravity-acp',
  'claude',
  'claude-code',
  'codex',
  'copilot',
  'github-copilot',
  'opencode',
  'gemini',
]);

export function normalizeLoginProvider(provider?: string): string {
  const p = (provider || '').trim().toLowerCase();
  switch (p) {
    case 'agy':
    case 'antigravity':
      return 'agy';
    case 'agy-acp':
    case 'antigravity-acp':
      return 'agy-acp';
    case 'claude':
    case 'claude-code':
      return 'claude';
    case 'codex':
      return 'codex';
    case 'copilot':
    case 'github-copilot':
      return 'copilot';
    case 'opencode':
      return 'opencode';
    case 'gemini':
      return 'gemini';
    default:
      return '';
  }
}

export function supportsProviderLogin(provider?: string): boolean {
  return LOGIN_SUPPORTED_PROVIDERS.has((provider || '').trim().toLowerCase());
}

export function providerDisplayName(provider?: string): string {
  switch (normalizeLoginProvider(provider)) {
    case 'agy':
      return 'Antigravity (agy)';
    case 'agy-acp':
      return 'Antigravity ACP';
    case 'claude':
      return 'Claude Code';
    case 'codex':
      return 'Codex';
    case 'copilot':
      return 'GitHub Copilot';
    case 'opencode':
      return 'OpenCode';
    case 'gemini':
      return 'Gemini CLI';
    default:
      return provider || 'Agent';
  }
}

export function providerLoginHint(provider?: string): string {
  switch (normalizeLoginProvider(provider)) {
    case 'agy':
      return '表示された認証URLを開いてGoogleログイン後、認証コードを下に貼り付けて送信してください。';
    case 'claude':
      return '表示された認証URLを開いてAnthropicにログインし、必要な場合は認証コードを貼り付けてください。';
    case 'codex':
      return '表示されたURLを開き、ワンタイムコードを入力してデバイス認証を完了してください。';
    case 'copilot':
      return '表示されたURLとワンタイムコードでGitHubデバイス認証を完了してください。';
    default:
      return '表示された手順に従って認証URLを開くか、ターミナルに直接入力してログインを完了してください。';
  }
}

const AUTH_ERROR_PATTERNS: RegExp[] = [
  /\bnot\s+logged\s+in\b/i,
  /\bnot\s+authenticated\b/i,
  /\bunauthenticated\b/i,
  /\bauthentication\s+(required|failed|error|expired)\b/i,
  /\bauthentication_error\b/i,
  /\btoken_expired\b/i,
  /\blogin\s+required\b/i,
  /\bplease\s+(try\s+)?(log\s*in|logging\s+in|sign\s*in|signing\s+in|authenticate|re-?authenticate)\b/i,
  /\bplease\s+run\s+[^\n]*\b(login|\/login|auth\s+login)\b/i,
  /\brun\s+['"`]?(agy|claude|codex|copilot|gh|opencode|gemini)\s+(auth\s+)?login/i,
  /\bfailed\s+to\s+load\s+(saved\s+)?credentials\b/i,
  /\bfailed\s+to\s+load\s+stored\s+token\b/i,
  /\bfailed\s+to\s+unmarshal\s+token\b/i,
  /\b(no|missing|invalid|expired)\s+(saved\s+)?(credentials|authentication\s+token|auth\s*token|oauth\s*token|access\s*token|refresh\s*token|id\s*token|api\s*key)\b/i,
  /\b(authentication\s+token|auth\s*token|oauth\s*token|access\s*token|refresh\s*token|id\s*token|credentials|session|token)\s+(is\s+|has\s+)?expired\b/i,
  /\binvalid\s+api\s+key\b/i,
  /\bapi\s+key\s+not\s+valid\b/i,
  /\binvalid_grant\b/i,
  /\b401\s+unauthorized\b/i,
  /\bhttp\s*401\b/i,
  /\bnot\s+logged\s+into\s+any\s+github\s+hosts\b/i,
  /\bplease\s+set\s+an\s+auth\s+method\b/i,
];

export function isProviderAuthErrorText(provider: string | undefined, text: string | undefined): boolean {
  if (!supportsProviderLogin(provider)) return false;
  const trimmed = (text || '').trim();
  if (!trimmed) return false;
  return AUTH_ERROR_PATTERNS.some((re) => re.test(trimmed));
}

// Strip ANSI/OSC/CSI terminal escape sequences for reliable URL & device-code detection
export function stripAnsi(input: string): string {
  return input
    .replace(/\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)/g, '')
    .replace(/\x1b\[[0-9;?]*[ -/]*[@-~]/g, '')
    .replace(/\x1b[@-Z\\-_]/g, '')
    .replace(/\r/g, '');
}

const AUTH_URL_PRIORITY = /(accounts\.google\.com|oauth|authorize|\/device|\/login|claude\.ai|anthropic\.com|auth\.openai\.com|github\.com\/login)/i;
const LOOPBACK_URL = /^https?:\/\/(?:localhost|127\.0\.0\.1|\[::1\])(?::\d+)?(?:\/|$)/i;

export function extractLoginUrl(cleanText: string): string {
  const matches = cleanText.match(/https?:\/\/[^\s"'<>)\]\u2500-\u257f]+/g);
  if (!matches || matches.length === 0) return '';
  const cleaned = matches
    .map((u) => u.replace(/[.,;:!?]+$/, ''))
    .filter((u) => u.length > 10 && !LOOPBACK_URL.test(u));
  if (cleaned.length === 0) return '';
  for (let i = cleaned.length - 1; i >= 0; i--) {
    if (AUTH_URL_PRIORITY.test(cleaned[i])) {
      return cleaned[i];
    }
  }
  return cleaned[cleaned.length - 1];
}

export function extractDeviceCode(cleanText: string): string {
  // Match device codes like "ABCD-1234" or "WXYZ-9876" near device/code instructions
  const lines = cleanText.split('\n');
  for (let i = lines.length - 1; i >= 0; i--) {
    const line = lines[i];
    const nearContext = lines.slice(Math.max(0, i - 3), i + 1).join(' ');
    if (!/(code|device|enter|one-time|コード)/i.test(nearContext)) continue;
    const m = line.match(/(?:^|[^A-Z0-9-])([A-Z0-9]{4,5}-[A-Z0-9]{4,5})(?=$|[^A-Z0-9-])/);
    if (m) return m[1];
  }
  return '';
}
