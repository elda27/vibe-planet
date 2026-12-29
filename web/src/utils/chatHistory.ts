import { Project, Task, Workspace } from '../api/client';

export type HistoryViewMode = 'chronological' | 'project';

export const HISTORY_VIEW_MODE_STORAGE_KEY = 'vp_chat_history_view_mode';

export function readInitialHistoryViewMode(): HistoryViewMode {
  if (typeof window === 'undefined') return 'chronological';
  try {
    const saved = window.localStorage.getItem(HISTORY_VIEW_MODE_STORAGE_KEY);
    if (saved === 'project' || saved === 'chronological') {
      return saved;
    }
  } catch {
    // ignore storage errors
  }
  return 'chronological';
}

export function saveHistoryViewMode(mode: HistoryViewMode): void {
  if (typeof window === 'undefined') return;
  try {
    window.localStorage.setItem(HISTORY_VIEW_MODE_STORAGE_KEY, mode);
  } catch {
    // ignore storage errors
  }
}

export function normalizeDirPath(raw?: string): string {
  if (!raw) return '';
  let p = raw.trim().replace(/\\/g, '/');
  if (!p) return '';
  p = p.replace(/\/{2,}/g, '/');
  if (p.length > 1 && !/^[A-Za-z]:\/$/.test(p)) {
    p = p.replace(/\/+$/, '');
  }
  return p;
}

export function isAbsoluteDirPath(p: string): boolean {
  return p.startsWith('/') || /^[A-Za-z]:\//.test(p);
}

/**
 * Picks the first valid absolute directory path from candidate values.
 * Ignores non-absolute fallback labels (e.g. "antigravity-cli", "gemini/hash", "-home-user-repo")
 * so they never shadow a real working directory path.
 */
export function resolveEffectiveWorkDir(...candidates: Array<string | undefined>): string {
  for (const raw of candidates) {
    const norm = normalizeDirPath(raw);
    if (norm && isAbsoluteDirPath(norm)) {
      return norm;
    }
  }
  return '';
}

export function pathBasename(p: string): string {
  const norm = normalizeDirPath(p);
  if (!norm) return '';
  if (norm === '/' || /^[A-Za-z]:\/$/.test(norm)) return norm;
  const parts = norm.split('/').filter(Boolean);
  return parts[parts.length - 1] || norm;
}

export function shortDirPath(p?: string): string {
  const norm = normalizeDirPath(p);
  if (!norm) return '';
  const parts = norm.split('/').filter(Boolean);
  if (parts.length <= 2) return norm;
  return parts.slice(-2).join('/');
}

export function relativeSubPath(workDir?: string, projectPath?: string): string {
  const normWork = normalizeDirPath(workDir);
  const normProj = normalizeDirPath(projectPath);
  if (!normWork || !normProj) return '';
  if (normWork === normProj) return '';
  const prefix = normProj.endsWith('/') ? normProj : `${normProj}/`;
  if (normWork.startsWith(prefix)) {
    return normWork.slice(prefix.length);
  }
  return '';
}

export interface ResolvedConversationProject {
  projectKey: string;
  projectName: string;
  projectPath?: string;
  projectId?: string;
  isRegistered: boolean;
  isUnassigned: boolean;
}

export function resolveConversationProject(params: {
  projects: Project[];
  projectMap: Map<string, Project>;
  agentId?: string;
  projectId?: string;
  workspace?: Workspace;
  task?: Task;
  workDir?: string;
}): ResolvedConversationProject {
  const { projects, projectMap, agentId, projectId, workspace, task, workDir } = params;
  const normWork = normalizeDirPath(workDir);

  // 1. Explicit link via Session project_id, Workspace, or Task
  const linkedProject =
    (projectId ? projectMap.get(projectId) : undefined) ||
    (workspace?.project_id ? projectMap.get(workspace.project_id) : undefined) ||
    (task?.project_id ? projectMap.get(task.project_id) : undefined);

  if (linkedProject) {
    return {
      projectKey: `project:${linkedProject.id}`,
      projectName: linkedProject.name,
      projectPath: normalizeDirPath(linkedProject.repo_path) || (isAbsoluteDirPath(normWork) ? normWork : undefined),
      projectId: linkedProject.id,
      isRegistered: true,
      isUnassigned: false,
    };
  }

  // 2. Match working directory against registered Vibe Planet projects (most specific repo_path wins)
  if (normWork && isAbsoluteDirPath(normWork)) {
    let bestMatch: Project | undefined;
    let bestLen = -1;
    let bestAgentExact = false;

    for (const proj of projects) {
      const normRepo = normalizeDirPath(proj.repo_path);
      if (!normRepo || !isAbsoluteDirPath(normRepo)) continue;
      if (proj.agent_id && agentId && proj.agent_id !== agentId) continue;

      const repoPrefix = normRepo.endsWith('/') ? normRepo : `${normRepo}/`;
      const matches = normWork === normRepo || normWork.startsWith(repoPrefix);
      if (!matches) continue;

      const agentExact = Boolean(proj.agent_id && agentId && proj.agent_id === agentId);
      if (
        normRepo.length > bestLen ||
        (normRepo.length === bestLen && agentExact && !bestAgentExact)
      ) {
        bestMatch = proj;
        bestLen = normRepo.length;
        bestAgentExact = agentExact;
      }
    }

    if (bestMatch) {
      return {
        projectKey: `project:${bestMatch.id}`,
        projectName: bestMatch.name,
        projectPath: normalizeDirPath(bestMatch.repo_path),
        projectId: bestMatch.id,
        isRegistered: true,
        isUnassigned: false,
      };
    }

    // 3. Infer project group from absolute working directory path
    return {
      projectKey: `dir:${agentId || ''}:${normWork}`,
      projectName: pathBasename(normWork),
      projectPath: normWork,
      isRegistered: false,
      isUnassigned: false,
    };
  }

  // 4. Fallback bucket for conversations without a project or directory path
  return {
    projectKey: 'unassigned',
    projectName: 'その他（プロジェクト未設定）',
    isRegistered: false,
    isUnassigned: true,
  };
}

export interface ProjectGroupableItem {
  projectKey: string;
  projectName: string;
  projectPath?: string;
  projectId?: string;
  isRegisteredProject: boolean;
  isUnassignedProject: boolean;
  agentName?: string;
  status?: string;
  unread?: boolean;
  updatedAt: string;
}

export interface ProjectConversationGroup<T extends ProjectGroupableItem> {
  key: string;
  name: string;
  path?: string;
  projectId?: string;
  isRegistered: boolean;
  isUnassigned: boolean;
  agentNames: string[];
  latestUpdatedAt: string;
  activeCount: number;
  unreadCount: number;
  duplicateName: boolean;
  items: T[];
}

export function groupConversationsByProject<T extends ProjectGroupableItem>(
  items: T[]
): ProjectConversationGroup<T>[] {
  const byKey = new Map<string, ProjectConversationGroup<T>>();

  for (const item of items) {
    let group = byKey.get(item.projectKey);
    if (!group) {
      group = {
        key: item.projectKey,
        name: item.projectName,
        path: item.projectPath,
        projectId: item.projectId,
        isRegistered: item.isRegisteredProject,
        isUnassigned: item.isUnassignedProject,
        agentNames: [],
        latestUpdatedAt: item.updatedAt || '',
        activeCount: 0,
        unreadCount: 0,
        duplicateName: false,
        items: [],
      };
      byKey.set(item.projectKey, group);
    }

    group.items.push(item);
    if ((item.updatedAt || '').localeCompare(group.latestUpdatedAt || '') > 0) {
      group.latestUpdatedAt = item.updatedAt || '';
    }
    if (item.status === 'running' || item.status === 'waiting_permission') {
      group.activeCount += 1;
    }
    if (item.unread) {
      group.unreadCount += 1;
    }
    if (item.agentName && !group.agentNames.includes(item.agentName)) {
      group.agentNames.push(item.agentName);
    }
    if (!group.path && item.projectPath) {
      group.path = item.projectPath;
    }
  }

  const groups = Array.from(byKey.values());
  const nameCounts = new Map<string, number>();

  for (const g of groups) {
    g.items.sort((a, b) => (b.updatedAt || '').localeCompare(a.updatedAt || ''));
    g.latestUpdatedAt = g.items[0]?.updatedAt || g.latestUpdatedAt;
    const normName = g.name.toLowerCase();
    nameCounts.set(normName, (nameCounts.get(normName) || 0) + 1);
  }

  for (const g of groups) {
    g.duplicateName = (nameCounts.get(g.name.toLowerCase()) || 0) > 1;
  }

  // Order project groups by their latest conversation timestamp descending
  groups.sort((a, b) => {
    const cmp = (b.latestUpdatedAt || '').localeCompare(a.latestUpdatedAt || '');
    if (cmp !== 0) return cmp;
    return a.name.localeCompare(b.name);
  });

  return groups;
}
