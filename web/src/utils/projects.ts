import { Agent, DiscoveredProject, Project, apiFetch } from '../api/client';
import { sortProjectsByUsage } from './projectUsage';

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

export const PROJECT_IMPORT_SOURCES: { id: string; label: string }[] = [
  { id: 'agy', label: 'Antigravity' },
  { id: 'codex', label: 'Codex' },
  { id: 'claude', label: 'Claude Code' },
  { id: '__manual__', label: '手動登録' },
];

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

export function splitSearchTokens(raw?: string): string[] {
  if (!raw) return [];
  return raw
    .trim()
    .toLowerCase()
    .split(/\s+/)
    .filter(Boolean);
}

export function matchesSearchTokens(haystack: string, tokens: string[]): boolean {
  if (tokens.length === 0) return true;
  const lower = haystack.toLowerCase();
  return tokens.every((tok) => lower.includes(tok));
}

export function buildProjectSearchText(
  project: Project,
  extra?: { agentName?: string; extraText?: string }
): string {
  const sources = parseImportSources(project.import_source);
  const sourceLabels = sources.map((src) => PROJECT_IMPORT_SOURCE_BADGE[src]?.label || src);
  return [
    project.name,
    project.description || '',
    project.repo_path || '',
    project.repo_url || '',
    formatRepoURLDisplay(project.repo_url),
    project.default_branch || '',
    project.default_provider || '',
    project.import_source || '',
    ...sourceLabels,
    extra?.agentName || '',
    extra?.extraText || '',
  ]
    .filter(Boolean)
    .join(' ');
}

export function matchesProjectQuery(
  project: Project,
  query: string,
  extra?: { agentName?: string; extraText?: string }
): boolean {
  const tokens = splitSearchTokens(query);
  if (tokens.length === 0) return true;
  return matchesSearchTokens(buildProjectSearchText(project, extra), tokens);
}

export interface ProjectFilterOptions {
  query?: string;
  agentFilter?: string;
  providerFilter?: string;
  sourceFilter?: string;
  hasRemoteOnly?: boolean;
  hasTasksOnly?: boolean;
  hasWorktreesOnly?: boolean;
  hasSetupScriptOnly?: boolean;
  allowedProjectIds?: Set<string> | null;
  selectedOnly?: boolean;
  selectedProjectIds?: Set<string> | null;
  agentNameById?: Map<string, string>;
  extraSearchTextById?: Map<string, string>;
  taskCounts?: Map<string, number>;
  workspaceCounts?: Map<string, number>;
}

export function filterProjects(projects: Project[], opts: ProjectFilterOptions): Project[] {
  const tokens = splitSearchTokens(opts.query);
  return projects.filter((p) => {
    if (opts.allowedProjectIds && !opts.allowedProjectIds.has(p.id)) {
      return false;
    }
    if (opts.selectedOnly && opts.selectedProjectIds && !opts.selectedProjectIds.has(p.id)) {
      return false;
    }
    if (opts.agentFilter === '__unassigned__') {
      if (p.agent_id) return false;
    } else if (opts.agentFilter) {
      if (p.agent_id !== opts.agentFilter) return false;
    }
    if (opts.providerFilter) {
      if ((p.default_provider || '').toLowerCase() !== opts.providerFilter.toLowerCase()) return false;
    }
    if (opts.sourceFilter) {
      const sources = parseImportSources(p.import_source);
      if (opts.sourceFilter === '__manual__') {
        if (sources.length > 0) return false;
      } else if (!sources.includes(opts.sourceFilter.toLowerCase())) {
        return false;
      }
    }
    if (opts.hasRemoteOnly && !(p.repo_url || '').trim()) {
      return false;
    }
    if (opts.hasSetupScriptOnly && !(p.setup_script || '').trim()) {
      return false;
    }
    if (opts.hasTasksOnly && (opts.taskCounts?.get(p.id) || 0) === 0) {
      return false;
    }
    if (opts.hasWorktreesOnly && (opts.workspaceCounts?.get(p.id) || 0) === 0) {
      return false;
    }
    if (tokens.length === 0) return true;
    const hay = buildProjectSearchText(p, {
      agentName: p.agent_id ? opts.agentNameById?.get(p.agent_id) : undefined,
      extraText: opts.extraSearchTextById?.get(p.id),
    });
    return matchesSearchTokens(hay, tokens);
  });
}

export type ProjectSortMode = 'recent' | 'updated' | 'name' | 'tasks';

export function filterAndSortProjects(
  projects: Project[],
  opts: ProjectFilterOptions & {
    query: string;
    agentFilter: string;
    providerFilter: string;
    sort: ProjectSortMode;
    taskCounts: Map<string, number>;
    lastUsedAtById?: Map<string, number>;
  }
): Project[] {
  const filtered = filterProjects(projects, opts);

  if (opts.sort === 'recent') {
    return opts.lastUsedAtById ? sortProjectsByUsage(filtered, opts.lastUsedAtById) : [...filtered];
  }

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

export type DiscoveredProjectStatusFilter = 'all' | 'importable' | 'imported' | 'outside_roots';

export function filterDiscoveredProjects(
  items: DiscoveredProject[],
  opts: {
    query?: string;
    providerFilter?: string;
    agentFilter?: string;
    statusFilter?: DiscoveredProjectStatusFilter;
  }
): DiscoveredProject[] {
  const tokens = splitSearchTokens(opts.query);
  const status = opts.statusFilter || 'all';
  return items.filter((p) => {
    if (opts.providerFilter && !(p.sources || []).includes(opts.providerFilter)) {
      return false;
    }
    if (opts.agentFilter && p.agent_id !== opts.agentFilter) {
      return false;
    }
    if (status === 'importable' && (p.already_imported || !p.in_allowed_roots)) {
      return false;
    }
    if (status === 'imported' && !p.already_imported) {
      return false;
    }
    if (status === 'outside_roots' && (p.already_imported || p.in_allowed_roots)) {
      return false;
    }
    if (tokens.length === 0) return true;
    const sourceLabels = (p.sources || []).map((s) => PROJECT_IMPORT_SOURCE_BADGE[s]?.label || s);
    const hay = [
      p.name,
      p.repo_path || '',
      p.repo_url || '',
      formatRepoURLDisplay(p.repo_url),
      p.default_branch || '',
      p.default_provider || '',
      p.agent_name || '',
      ...(p.sources || []),
      ...sourceLabels,
    ]
      .filter(Boolean)
      .join(' ');
    return matchesSearchTokens(hay, tokens);
  });
}

export function isProjectCompatibleWithAgent(project: Project, agentId?: string): boolean {
  if (!agentId) return true;
  return !project.agent_id || project.agent_id === agentId;
}

export function isPathWithinAllowedRoots(rawPath?: string, allowedRoots?: string[]): boolean {
  const path = (rawPath || '').trim().replace(/\\/g, '/').replace(/\/+$/, '');
  if (!path || !allowedRoots || allowedRoots.length === 0) return false;
  const isWinPath = /^[a-zA-Z]:/.test(path);
  const normPath = isWinPath ? path.toLowerCase() : path;
  for (const rawRoot of allowedRoots) {
    const root = (rawRoot || '').trim().replace(/\\/g, '/').replace(/\/+$/, '');
    if (!root) continue;
    const normRoot = isWinPath ? root.toLowerCase() : root;
    if (normRoot === '/') {
      if (normPath.startsWith('/')) return true;
      continue;
    }
    if (normPath === normRoot || normPath.startsWith(`${normRoot}/`)) {
      return true;
    }
  }
  return false;
}

export function resolveShellAgentForProject(project: Project, agents: Agent[]): Agent | null {
  const onlineAgents = agents.filter((a) => a.status === 'online');
  if (project.agent_id) {
    return onlineAgents.find((a) => a.id === project.agent_id) || null;
  }
  const repoPath = (project.repo_path || '').trim();
  if (repoPath) {
    const matched = onlineAgents.find((a) => isPathWithinAllowedRoots(repoPath, a.allowed_roots));
    if (matched) return matched;
    const anyHasRoots = onlineAgents.some((a) => Array.isArray(a.allowed_roots) && a.allowed_roots.length > 0);
    if (anyHasRoots) {
      return null;
    }
  }
  return onlineAgents[0] || null;
}

export function filterProjectsForAgent(projects: Project[], agentId?: string): Project[] {
  if (!agentId) return projects;
  return projects.filter((p) => isProjectCompatibleWithAgent(p, agentId));
}

export function isKanbanWorkspaceCompatibleWithAgent(
  resolvedProjects: Project[],
  agentId?: string,
  opts?: { strictAgentMatch?: boolean }
): boolean {
  if (!agentId) return true;
  if (agentId === '__unassigned__') {
    return resolvedProjects.some((p) => !p.agent_id);
  }
  if (resolvedProjects.length === 0) {
    return !opts?.strictAgentMatch;
  }
  if (opts?.strictAgentMatch) {
    return resolvedProjects.some((p) => p.agent_id === agentId);
  }
  return resolvedProjects.some((p) => isProjectCompatibleWithAgent(p, agentId));
}

const DEFINITIVE_DIR_MISSING_RE =
  /forbidden|outside|allowed_roots|does not exist|no such file|not a directory|cannot find the (file|path)|access is denied|permission denied/i;

export function isDefinitiveDirMissingError(err: unknown): boolean {
  const msg = String((err as { message?: unknown })?.message || err || '').trim();
  return DEFINITIVE_DIR_MISSING_RE.test(msg);
}

export function isManagedWorktreePath(rawPath?: string): boolean {
  const norm = (rawPath || '').trim().replace(/\\/g, '/');
  return norm.includes('/.vibe-planet/worktrees/') || norm.includes('/.vibe-planet/repos/');
}

export function isAbsoluteFilePath(rawPath?: string): boolean {
  const p = (rawPath || '').trim();
  return p.startsWith('/') || /^[a-zA-Z]:[\\/]/.test(p);
}

export function getOfflineAllowedRootsMismatchReason(
  agent: Agent | null | undefined,
  rawPath?: string
): string | null {
  const dir = (rawPath || '').trim();
  if (!agent || !dir || agent.status === 'online') return null;
  if (!isAbsoluteFilePath(dir) || isManagedWorktreePath(dir)) return null;
  if (!Array.isArray(agent.allowed_roots) || agent.allowed_roots.length === 0) return null;
  if (isPathWithinAllowedRoots(dir, agent.allowed_roots)) return null;
  return `選択中のマシン（${agent.name}）の許可ディレクトリ外のため、ディレクトリ「${dir}」はこのマシンでは開けません。`;
}

export interface AgentDirProbeResult {
  status: 'exists' | 'missing' | 'unknown';
  errorMessage?: string;
}

export async function probeAgentDirectoryExists(
  agentId: string,
  dirPath: string
): Promise<AgentDirProbeResult> {
  try {
    const res = await apiFetch<{ exists?: boolean }>(
      `/api/v1/agents/${encodeURIComponent(agentId)}/fs/list?path=${encodeURIComponent(dirPath)}`
    );
    if (res && res.exists === false) {
      return { status: 'missing' };
    }
    return { status: 'exists' };
  } catch (err: unknown) {
    const msg = String((err as { message?: unknown })?.message || '').trim();
    if (isDefinitiveDirMissingError(msg)) {
      return { status: 'missing', errorMessage: msg };
    }
    return { status: 'unknown', errorMessage: msg };
  }
}

export async function probeOnlineAgentsForDir(
  onlineAgents: Agent[],
  dirPath: string
): Promise<{ status: 'exists' | 'missing' | 'unknown'; agent?: Agent }> {
  if (onlineAgents.length === 0) return { status: 'unknown' };
  const prioritized = [
    ...onlineAgents.filter((a) => isPathWithinAllowedRoots(dirPath, a.allowed_roots)),
    ...onlineAgents.filter((a) => !isPathWithinAllowedRoots(dirPath, a.allowed_roots)),
  ];
  let sawUnknown = false;
  for (const ag of prioritized) {
    const res = await probeAgentDirectoryExists(ag.id, dirPath);
    if (res.status === 'exists') {
      return { status: 'exists', agent: ag };
    }
    if (res.status === 'unknown') {
      sawUnknown = true;
    }
  }
  return { status: sawUnknown ? 'unknown' : 'missing' };
}
