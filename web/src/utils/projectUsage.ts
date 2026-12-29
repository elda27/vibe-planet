import { AgentSession, LocalHistorySession, Project, Task, Workspace } from '../api/client';
import { resolveConversationProject, resolveEffectiveWorkDir } from './chatHistory';

export const PROJECT_USAGE_STORAGE_KEY = 'vp_project_usage_history';
export const PROJECT_USAGE_EVENT = 'vp:project-usage-updated';

const MAX_STORED_ENTRIES = 500;

export function extractProjectIdFromValue(raw?: string | null): string {
  const trimmed = (raw || '').trim();
  if (!trimmed) return '';
  if (trimmed.startsWith('project:')) {
    return trimmed.slice('project:'.length).trim();
  }
  if (trimmed.startsWith('ws:') || trimmed.startsWith('dir:') || trimmed.startsWith('__')) {
    return '';
  }
  return trimmed;
}

export function readProjectUsageHistory(): Record<string, number> {
  if (typeof window === 'undefined') return {};
  try {
    const raw = window.localStorage.getItem(PROJECT_USAGE_STORAGE_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {};
    const out: Record<string, number> = {};
    for (const [key, val] of Object.entries(parsed as Record<string, unknown>)) {
      if (typeof key === 'string' && key.trim() && typeof val === 'number' && Number.isFinite(val) && val > 0) {
        out[key] = val;
      }
    }
    return out;
  } catch {
    return {};
  }
}

export function recordProjectUsage(projectIdOrValue?: string | null, timestampMs?: number): void {
  const projectId = extractProjectIdFromValue(projectIdOrValue);
  if (!projectId || typeof window === 'undefined') return;
  const ts = typeof timestampMs === 'number' && Number.isFinite(timestampMs) && timestampMs > 0 ? timestampMs : Date.now();
  try {
    const current = readProjectUsageHistory();
    const prev = current[projectId] || 0;
    const nextTs = Math.max(prev, ts);
    if (nextTs === prev && prev > 0) {
      // Bump by 1ms if called within the same millisecond so the latest user action always wins
      current[projectId] = prev + 1;
    } else {
      current[projectId] = nextTs;
    }
    const entries = Object.entries(current);
    if (entries.length > MAX_STORED_ENTRIES) {
      entries.sort((a, b) => b[1] - a[1]);
      const trimmed: Record<string, number> = {};
      for (const [k, v] of entries.slice(0, MAX_STORED_ENTRIES)) {
        trimmed[k] = v;
      }
      window.localStorage.setItem(PROJECT_USAGE_STORAGE_KEY, JSON.stringify(trimmed));
    } else {
      window.localStorage.setItem(PROJECT_USAGE_STORAGE_KEY, JSON.stringify(current));
    }
    window.dispatchEvent(new CustomEvent(PROJECT_USAGE_EVENT, { detail: { projectId, ts: current[projectId] } }));
  } catch {
    // ignore storage errors
  }
}

export function subscribeProjectUsage(listener: () => void): () => void {
  if (typeof window === 'undefined') return () => {};
  const handleCustom = () => listener();
  const handleStorage = (e: StorageEvent) => {
    if (!e.key || e.key === PROJECT_USAGE_STORAGE_KEY) {
      listener();
    }
  };
  window.addEventListener(PROJECT_USAGE_EVENT, handleCustom);
  window.addEventListener('storage', handleStorage);
  return () => {
    window.removeEventListener(PROJECT_USAGE_EVENT, handleCustom);
    window.removeEventListener('storage', handleStorage);
  };
}

export function parseTimestampMs(raw?: string | null): number {
  if (!raw) return 0;
  const ms = Date.parse(raw);
  return Number.isFinite(ms) && ms > 0 ? ms : 0;
}

export function computeProjectLastUsedMap(params: {
  projects: Project[];
  sessions?: AgentSession[];
  localSessions?: LocalHistorySession[];
  tasks?: Task[];
  workspaces?: Workspace[];
  recordedUsage?: Record<string, number>;
}): Map<string, number> {
  const {
    projects,
    sessions = [],
    localSessions = [],
    tasks = [],
    workspaces = [],
    recordedUsage = {},
  } = params;

  const projectMap = new Map<string, Project>();
  for (const p of projects) {
    projectMap.set(p.id, p);
  }
  const workspaceMap = new Map<string, Workspace>();
  for (const w of workspaces) {
    workspaceMap.set(w.id, w);
  }
  const taskMap = new Map<string, Task>();
  for (const t of tasks) {
    taskMap.set(t.id, t);
  }

  const lastUsed = new Map<string, number>();
  const bump = (projectId: string | undefined, ts: number) => {
    if (!projectId || ts <= 0 || !projectMap.has(projectId)) return;
    const prev = lastUsed.get(projectId) || 0;
    if (ts > prev) {
      lastUsed.set(projectId, ts);
    }
  };

  // 1. Explicitly recorded user selections / launches (persisted in localStorage)
  for (const [pid, ts] of Object.entries(recordedUsage)) {
    if (typeof ts === 'number' && Number.isFinite(ts) && ts > 0) {
      bump(pid, ts);
    }
  }

  // 2. Managed chat / agent sessions
  const managedByExt = new Map<string, AgentSession>();
  for (const s of sessions) {
    if (s.external_session_id) {
      const extKey = `${s.agent_id}:${s.external_session_id}`;
      const existing = managedByExt.get(extKey);
      if (
        !existing ||
        (s.updated_at || s.created_at).localeCompare(existing.updated_at || existing.created_at) > 0
      ) {
        managedByExt.set(extKey, s);
      }
    }
    const ws = s.workspace_id ? workspaceMap.get(s.workspace_id) : undefined;
    const task = s.task_id ? taskMap.get(s.task_id) : undefined;
    const resolved = resolveConversationProject({
      projects,
      projectMap,
      agentId: s.agent_id,
      projectId: s.project_id,
      workspace: ws,
      task,
      workDir: resolveEffectiveWorkDir(s.work_dir, ws?.worktree_path),
    });
    if (resolved.projectId) {
      bump(resolved.projectId, Math.max(parseTimestampMs(s.updated_at), parseTimestampMs(s.created_at)));
    }
  }

  // 3. Local CLI history sessions
  for (const ls of localSessions) {
    const linked = ls.external_session_id
      ? managedByExt.get(`${ls.agent_id}:${ls.external_session_id}`)
      : undefined;
    const ws = linked?.workspace_id ? workspaceMap.get(linked.workspace_id) : undefined;
    const task = linked?.task_id ? taskMap.get(linked.task_id) : undefined;
    const resolved = resolveConversationProject({
      projects,
      projectMap,
      agentId: ls.agent_id,
      projectId: linked?.project_id,
      workspace: ws,
      task,
      workDir: resolveEffectiveWorkDir(ls.cwd, linked?.work_dir, ws?.worktree_path),
    });
    if (resolved.projectId) {
      bump(resolved.projectId, Math.max(parseTimestampMs(ls.updated_at), parseTimestampMs(ls.created_at)));
    }
  }

  // 4. Kanban tasks
  for (const t of tasks) {
    if (t.project_id) {
      bump(t.project_id, Math.max(parseTimestampMs(t.updated_at), parseTimestampMs(t.created_at)));
    }
  }

  // 5. Git worktrees / workspaces
  for (const w of workspaces) {
    if (w.project_id) {
      bump(w.project_id, parseTimestampMs(w.created_at));
    }
  }

  return lastUsed;
}

export function sortProjectsByUsage(projects: Project[], lastUsedAtById?: Map<string, number>): Project[] {
  if (projects.length <= 1) return [...projects];
  return [...projects].sort((a, b) => {
    const aUsed = lastUsedAtById?.get(a.id) || 0;
    const bUsed = lastUsedAtById?.get(b.id) || 0;
    if (aUsed !== bUsed) {
      return bUsed - aUsed;
    }
    const updatedDiff = parseTimestampMs(b.updated_at) - parseTimestampMs(a.updated_at);
    if (updatedDiff !== 0) {
      return updatedDiff;
    }
    return a.name.localeCompare(b.name);
  });
}
