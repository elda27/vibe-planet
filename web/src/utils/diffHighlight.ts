import hljs from 'highlight.js/lib/common';

export type DiffLineKind = 'meta' | 'hunk' | 'add' | 'del' | 'context';

export interface ParsedDiffLine {
  index: number;
  kind: DiffLineKind;
  oldLine?: number;
  newLine?: number;
  prefix: string;
  content: string;
  raw: string;
  highlightedHtml?: string;
}

const EXT_TO_LANG: Record<string, string> = {
  ts: 'typescript',
  tsx: 'typescript',
  mts: 'typescript',
  cts: 'typescript',
  js: 'javascript',
  jsx: 'javascript',
  mjs: 'javascript',
  cjs: 'javascript',
  go: 'go',
  py: 'python',
  rs: 'rust',
  rb: 'ruby',
  php: 'php',
  java: 'java',
  kt: 'kotlin',
  kts: 'kotlin',
  swift: 'swift',
  c: 'c',
  h: 'c',
  cc: 'cpp',
  cpp: 'cpp',
  cxx: 'cpp',
  hpp: 'cpp',
  cs: 'csharp',
  json: 'json',
  jsonc: 'json',
  yaml: 'yaml',
  yml: 'yaml',
  toml: 'ini',
  ini: 'ini',
  env: 'ini',
  conf: 'ini',
  sql: 'sql',
  sh: 'bash',
  bash: 'bash',
  zsh: 'bash',
  fish: 'bash',
  css: 'css',
  scss: 'scss',
  less: 'less',
  html: 'xml',
  htm: 'xml',
  xml: 'xml',
  svg: 'xml',
  md: 'markdown',
  markdown: 'markdown',
  dockerfile: 'dockerfile',
  makefile: 'makefile',
  mk: 'makefile',
  diff: 'diff',
  patch: 'diff',
  lua: 'lua',
  pl: 'perl',
  r: 'r',
  graphql: 'graphql',
  gql: 'graphql',
};

export function detectHighlightLanguage(filePath: string): string {
  const cleaned = (filePath || '').trim().replace(/\\/g, '/');
  if (!cleaned) return '';
  const base = cleaned.split('/').pop()?.toLowerCase() || '';
  if (base === 'dockerfile' || base.startsWith('dockerfile.')) return 'dockerfile';
  if (base === 'makefile' || base === 'gnumakefile') return 'makefile';
  if (base === '.env' || base.startsWith('.env.')) return 'ini';
  if (base.endsWith('.d.ts')) return 'typescript';

  const dot = base.lastIndexOf('.');
  if (dot <= 0) return '';
  const ext = base.slice(dot + 1);
  return EXT_TO_LANG[ext] || '';
}

export function escapeHtml(raw: string): string {
  return raw
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

export function highlightCodeLine(code: string, language: string): string {
  if (!code) return '';
  if (language && hljs.getLanguage(language)) {
    try {
      return hljs.highlight(code, { language, ignoreIllegals: true }).value;
    } catch {
      return escapeHtml(code);
    }
  }
  return escapeHtml(code);
}

const HUNK_RE = /^@@\s+-(\d+)(?:,\d+)?\s+\+(\d+)(?:,\d+)?\s+@@/;

export function parseAndHighlightDiff(patch: string, filePath: string): {
  language: string;
  lines: ParsedDiffLine[];
} {
  const language = detectHighlightLanguage(filePath);
  if (!patch) {
    return { language, lines: [] };
  }

  const rawLines = patch.replace(/\r\n/g, '\n').split('\n');
  // Remove trailing empty line produced by final newline
  if (rawLines.length > 0 && rawLines[rawLines.length - 1] === '') {
    rawLines.pop();
  }

  let oldNum = 0;
  let newNum = 0;
  let inHunk = false;
  const lines: ParsedDiffLine[] = [];

  for (let i = 0; i < rawLines.length; i++) {
    const raw = rawLines[i];

    if (
      !inHunk &&
      (raw.startsWith('diff --git ') ||
        raw.startsWith('index ') ||
        raw.startsWith('--- ') ||
        raw.startsWith('+++ ') ||
        raw.startsWith('new file mode ') ||
        raw.startsWith('deleted file mode ') ||
        raw.startsWith('old mode ') ||
        raw.startsWith('new mode ') ||
        raw.startsWith('rename from ') ||
        raw.startsWith('rename to ') ||
        raw.startsWith('similarity index '))
    ) {
      lines.push({
        index: i,
        kind: 'meta',
        prefix: '',
        content: raw,
        raw,
      });
      continue;
    }

    const hunkMatch = raw.match(HUNK_RE);
    if (hunkMatch) {
      inHunk = true;
      oldNum = parseInt(hunkMatch[1], 10);
      newNum = parseInt(hunkMatch[2], 10);
      lines.push({
        index: i,
        kind: 'hunk',
        prefix: '',
        content: raw,
        raw,
      });
      continue;
    }

    if (raw.startsWith('+') && !raw.startsWith('+++')) {
      const content = raw.slice(1);
      lines.push({
        index: i,
        kind: 'add',
        newLine: inHunk ? newNum++ : undefined,
        prefix: '+',
        content,
        raw,
        highlightedHtml: highlightCodeLine(content, language),
      });
      continue;
    }

    if (raw.startsWith('-') && !raw.startsWith('---')) {
      const content = raw.slice(1);
      lines.push({
        index: i,
        kind: 'del',
        oldLine: inHunk ? oldNum++ : undefined,
        prefix: '-',
        content,
        raw,
        highlightedHtml: highlightCodeLine(content, language),
      });
      continue;
    }

    if (raw.startsWith('\\ No newline at end of file')) {
      lines.push({
        index: i,
        kind: 'meta',
        prefix: '',
        content: raw,
        raw,
      });
      continue;
    }

    const content = raw.startsWith(' ') ? raw.slice(1) : raw;
    lines.push({
      index: i,
      kind: 'context',
      oldLine: inHunk ? oldNum++ : undefined,
      newLine: inHunk ? newNum++ : undefined,
      prefix: ' ',
      content,
      raw,
      highlightedHtml: highlightCodeLine(content, language),
    });
  }

  return { language, lines };
}
