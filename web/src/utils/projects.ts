import { Project } from '../api/client';

export interface ProjectProviderOption {
  id: string;
  label: string;
}

export const PROJECT_PROVIDERS: ProjectProviderOption[] = [
  { id: 'agy', label: 'Antigravity (agy)' },
  { id: 'claude', label: 'Claude Code' },
  { id: 'codex', label: 'Codex' },
  { id: 'copilot', label: 'Copilot' },
  { id: 'opencode', label: 'OpenCode' },
  { id: 'gemini', label: 'Gemini' },
  { id: 'shell', label: 'Shell' },
];

export const PROJECT_PROVIDER_BADGE: Record<string, string> = {
  agy: 'bg-sky-500/15 text-sky-300 border-sky-500/30',
  claude: 'bg-amber-500/15 text-amber-300 border-amber-500/30',
  codex: 'bg-emerald-500/15 text-emerald-300 border-emerald-500/30',
  copilot: 'bg-cyan-500/15 text-cyan-300 border-cyan-500/30',
  opencode: 'bg-violet-500/15 text-violet-300 border-violet-500/30',
  gemini: 'bg-sky-500/15 text-sky-300 border-sky-500/30',
  shell: 'bg-slate-800 text-slate-300 border-slate-700',
};

export const PROJECT_IMPORT_SOURCE_BADGE: Record<string, { label: string; cls: string }> = {
  agy: { label: 'Antigravity', cls: 'bg-sky-500/15 text-sky-300 border-sky-500/30' },
  codex: { label: 'Codex', cls: 'bg-emerald-500/15 text-emerald-300 border-emerald-500/30' },
  claude: { label: 'Claude Code', cls: 'bg-amber-500/15 text-amber-300 border-amber-500/30' },
};

const CONTROL_OR_SPACE_RE = /[\u0000-\u0020\u007f]/;
const UNSAFE_SCHEME_RE = /^(javascript|data|vbscript|file):/i;
const SCP_GIT_URL_RE = /^[a-zA-Z0-9._-]+@[a-zA-Z0-9._-]+:[^\s]+$/;
const INVALID_BRANCH_CHAR_RE = /[\u0000-\u0020\u007f~^:?*[\\]/;

/**
 * Returns a safe external http(s) URL for rendering as an <a href> link,
 * or null if the URL is empty, non-HTTP(S) (e.g. ssh/git@), or unsafe (e.g. javascript:).
 */
export function safeExternalRepoURL(raw?: string): string | null {
  const trimmed = (raw || '').trim();
  if (!trimmed || CONTROL_OR_SPACE_RE.test(trimmed)) return null;
  if (UNSAFE_SCHEME_RE.test(trimmed)) return null;
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol === 'https:' || parsed.protocol === 'http:') {
      return parsed.href;
    }
    return null;
  } catch {
    return null;
  }
}

/**
 * Validates user-entered Git repository URL before submission.
 * Returns null if valid, or a human-readable error message.
 */
export function validateRepoURLInput(raw: string): string | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;
  if (trimmed.startsWith('-')) {
    return 'Git Repository URL は "-" で始めることはできません';
  }
  if (CONTROL_OR_SPACE_RE.test(trimmed)) {
    return 'Git Repository URL に空白や制御文字を含めることはできません';
  }
  if (UNSAFE_SCHEME_RE.test(trimmed)) {
    return 'Git Repository URL は https://, http://, ssh://, git:// または git@host:org/repo 形式で指定してください';
  }
  if (SCP_GIT_URL_RE.test(trimmed)) {
    return null;
  }
  try {
    const parsed = new URL(trimmed);
    if (
      parsed.protocol === 'https:' ||
      parsed.protocol === 'http:' ||
      parsed.protocol === 'ssh:' ||
      parsed.protocol === 'git:'
    ) {
      return null;
    }
    return 'Git Repository URL は https://, http://, ssh://, git:// または git@host:org/repo 形式で指定してください';
  } catch {
    return 'Git Repository URL の形式が正しくありません (https:// または git@host:org/repo)';
  }
}

/**
 * Validates user-entered default branch name before submission.
 */
export function validateBranchNameInput(raw: string): string | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;
  if (trimmed.startsWith('-') || trimmed.includes('..') || INVALID_BRANCH_CHAR_RE.test(trimmed)) {
    return 'Default Branch 名に使用できない文字または形式が含まれています';
  }
  return null;
}

export function formatRepoURLDisplay(raw?: string): string {
  const trimmed = (raw || '').trim();
  if (!trimmed) return '';
  const sshMatch = trimmed.match(/^[a-zA-Z0-9._-]+@([^:]+):(.+?)(?:\.git)?$/);
  if (sshMatch) {
    return `${sshMatch[1]}/${sshMatch[2].replace(/^\/+/, '')}`;
  }
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol === 'https:' || parsed.protocol === 'http:' || parsed.protocol === 'ssh:' || parsed.protocol === 'git:') {
      const path = parsed.pathname.replace(/^\/+/, '').replace(/\.git$/i, '');
      return path ? `${parsed.host}/${path}` : parsed.host;
    }
  } catch {
    // fall back to raw text
  }
  return trimmed;
}

export function parseImportSources(raw?: string): string[] {
  if (!raw) return [];
  return raw
    .split(',')
    .map((s) => s.trim().toLowerCase())
    .filter(Boolean);
}

export type ProjectSortMode = 'updated' | 'name' | 'tasks';

export function filterAndSortProjects(
  projects: Project[],
  opts: {
    query: string;
    agentFilter: string;
    providerFilter: string;
    sort: ProjectSortMode;
    taskCounts: Map<string, number>;
  }
): Project[] {
  const q = opts.query.trim().toLowerCase();
  const filtered = projects.filter((p) => {
    if (opts.agentFilter === '__unassigned__') {
      if (p.agent_id) return false;
    } else if (opts.agentFilter) {
      if (p.agent_id !== opts.agentFilter) return false;
    }
    if (opts.providerFilter) {
      if ((p.default_provider || '').toLowerCase() !== opts.providerFilter.toLowerCase()) return false;
    }
    if (!q) return true;
    return (
      p.name.toLowerCase().includes(q) ||
      (p.description || '').toLowerCase().includes(q) ||
      (p.repo_path || '').toLowerCase().includes(q) ||
      (p.repo_url || '').toLowerCase().includes(q) ||
      (p.default_branch || '').toLowerCase().includes(q)
    );
  });

  return [...filtered].sort((a, b) => {
    if (opts.sort === 'name') {
      return a.name.localeCompare(b.name);
    }
    if (opts.sort === 'tasks') {
      const diff = (opts.taskCounts.get(b.id) || 0) - (opts.taskCounts.get(a.id) || 0);
      if (diff !== 0) return diff;
    }
    return new Date(b.updated_at).getTime() - new Date(a.updated_at).getTime();
  });
}
