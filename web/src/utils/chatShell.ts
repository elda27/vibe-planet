import {
  Agent,
  AgentSession,
  GitWorktreeListResult,
  LocalHistorySession,
  Project,
  Workspace,
} from '../api/client';
import { resolveConversationProject, resolveEffectiveWorkDir, shortDirPath } from './chatHistory';

export interface ChatShellTarget {
  kind: 'agent' | 'workspace';
  agentId: string;
  agentName?: string;
  workspaceId?: string;
  workDir: string;
  label: string;
  subtitle: string;
  branch?: string;
  isWorktree?: boolean;
  agentOnline: boolean;
  disabledReason?: string;
}

export function normalizeShellWorkDir(raw?: string): string {
  const trimmed = (raw || '').trim();
  if (!trimmed) return '';
  if (trimmed === '/') return '/';
  return trimmed.replace(/[\\/]+$/, '');
}

export function buildChatShellTargetKey(
  target: Pick<ChatShellTarget, 'kind' | 'agentId' | 'workspaceId' | 'workDir'>
): string {
  if (target.kind === 'workspace' && target.workspaceId) {
    return `workspace:${target.workspaceId}`;
  }
  return `agent:${target.agentId}:${normalizeShellWorkDir(target.workDir)}`;
}

export function formatShellTargetLabel({
  projectName,
  branch,
  workDir,
  agentName,
}: {
  projectName?: string;
  branch?: string;
  workDir?: string;
  agentName?: string;
}): string {
  const proj = (projectName || '').trim();
  const br = (branch || '').trim();
  const dir = normalizeShellWorkDir(workDir);
  const ag = (agentName || '').trim();

  if (proj && br) return `${proj} (${br})`;
  if (proj) return proj;
  if (br) return br;
  if (dir) return shortDirPath(dir);
  return ag || 'Shell';
}

function resolveAgentAvailability(agent?: Agent | null): { online: boolean; reason?: string } {
  if (!agent) {
    return { online: false, reason: 'オンラインのエージェントがないためシェルを開けません' };
  }
  if (agent.status === 'revoked') {
    return { online: false, reason: '失効済みのエージェントのためシェルを開けません' };
  }
  if (agent.status !== 'online') {
    return { online: false, reason: `${agent.name} がオフラインのためシェルを開けません` };
  }
  return { online: true };
}

export function resolveManagedSessionShellTarget({
  session,
  workspace,
  agent,
  projects,
  projectMap,
  blockedReason,
}: {
  session: AgentSession | null;
  workspace: Workspace | null;
  agent: Agent | null;
  projects: Project[];
  projectMap: Map<string, Project>;
  blockedReason?: string | null;
}): ChatShellTarget | null {
  if (!session) return null;
  const workDir = normalizeShellWorkDir(resolveEffectiveWorkDir(workspace?.worktree_path, session.work_dir));
  const resolved = resolveConversationProject({
    projects,
    projectMap,
    agentId: session.agent_id,
    projectId: session.project_id,
    workspace: workspace || undefined,
    workDir,
  });
  const projectName = resolved.isRegistered ? resolved.projectName : undefined;
  const branch = workspace?.branch || undefined;
  const avail = resolveAgentAvailability(agent);
  const effectiveBlockedReason = (blockedReason || '').trim() || undefined;
  const isWorktree = Boolean(
    workspace || (workDir && (workDir.includes('/worktrees/') || workDir.includes('/.worktrees/')))
  );

  return {
    kind: workspace ? 'workspace' : 'agent',
    agentId: session.agent_id,
    agentName: agent?.name,
    workspaceId: workspace?.id,
    workDir,
    label: formatShellTargetLabel({
      projectName,
      branch,
      workDir,
      agentName: agent?.name,
    }),
    subtitle: workDir || agent?.allowed_roots?.[0] || agent?.name || '',
    branch,
    isWorktree,
    agentOnline: avail.online && !effectiveBlockedReason,
    disabledReason: effectiveBlockedReason || avail.reason,
  };
}

export function resolveLocalSessionShellTarget({
  agentId,
  localDetail,
  linkedSession,
  linkedWorkspace,
  agent,
  projects,
  projectMap,
}: {
  agentId: string;
  localDetail: LocalHistorySession | null;
  linkedSession?: AgentSession | null;
  linkedWorkspace?: Workspace | null;
  agent: Agent | null;
  projects: Project[];
  projectMap: Map<string, Project>;
}): ChatShellTarget | null {
  if (!agentId) return null;
  const workDir = normalizeShellWorkDir(
    resolveEffectiveWorkDir(localDetail?.cwd, linkedSession?.work_dir, linkedWorkspace?.worktree_path)
  );
  const resolved = resolveConversationProject({
    projects,
    projectMap,
    agentId,
    projectId: linkedSession?.project_id,
    workspace: linkedWorkspace || undefined,
    workDir,
  });
  const projectName = resolved.isRegistered ? resolved.projectName : undefined;
  const branch = localDetail?.branch || undefined;
  const avail = resolveAgentAvailability(agent);
  const isWorktree = Boolean(
    workDir && (workDir.includes('/worktrees/') || workDir.includes('/.worktrees/'))
  );

  return {
    kind: 'agent',
    agentId,
    agentName: localDetail?.agent_name || agent?.name,
    workDir,
    label: formatShellTargetLabel({
      projectName,
      branch,
      workDir,
      agentName: localDetail?.agent_name || agent?.name,
    }),
    subtitle: workDir || agent?.allowed_roots?.[0] || localDetail?.agent_name || agent?.name || '',
    branch,
    isWorktree,
    agentOnline: avail.online,
    disabledReason: avail.reason,
  };
}

export function resolveNewChatShellTarget({
  agent,
  selectedProject,
  workDir,
  chatExecMode,
  worktreeAction,
  selectedExistingWorktreePath,
  repoWorktreesData,
  blockedReason,
}: {
  agent: Agent | null;
  selectedProject: Project | null;
  workDir: string;
  chatExecMode: 'local' | 'worktree';
  worktreeAction: 'create' | 'existing';
  selectedExistingWorktreePath: string;
  repoWorktreesData: GitWorktreeListResult | null;
  blockedReason?: string | null;
}): ChatShellTarget | null {
  if (!agent) return null;
  const useExistingWorktree =
    chatExecMode === 'worktree' &&
    worktreeAction === 'existing' &&
    Boolean(selectedExistingWorktreePath.trim());

  const effectiveWorkDir = normalizeShellWorkDir(
    useExistingWorktree
      ? selectedExistingWorktreePath
      : workDir.trim() || selectedProject?.repo_path || agent.allowed_roots?.[0] || ''
  );

  const matchedWorktree = repoWorktreesData?.worktrees?.find(
    (wt) => normalizeShellWorkDir(wt.path) === effectiveWorkDir
  );
  const branch = matchedWorktree?.branch || undefined;
  const avail = resolveAgentAvailability(agent);
  const mismatchReason =
    selectedProject?.agent_id && selectedProject.agent_id !== agent.id
      ? `プロジェクト「${selectedProject.name}」は別のマシンに割り当てられているため ${agent.name} では開けません`
      : undefined;
  const effectiveBlockedReason = (blockedReason || '').trim() || mismatchReason;
  const isWorktree = Boolean(
    (matchedWorktree && !matchedWorktree.is_main) ||
      (effectiveWorkDir &&
        (effectiveWorkDir.includes('/worktrees/') || effectiveWorkDir.includes('/.worktrees/')))
  );

  return {
    kind: 'agent',
    agentId: agent.id,
    agentName: agent.name,
    workDir: effectiveWorkDir,
    label: formatShellTargetLabel({
      projectName: selectedProject?.name,
      branch,
      workDir: effectiveWorkDir,
      agentName: agent.name,
    }),
    subtitle: effectiveWorkDir || agent.allowed_roots?.[0] || agent.hostname || agent.name,
    branch,
    isWorktree,
    agentOnline: avail.online && !effectiveBlockedReason,
    disabledReason: effectiveBlockedReason || avail.reason,
  };
}

export function resolveWorktreeShellTarget({
  agent,
  agentId,
  worktree,
  projectName,
}: {
  agent: Agent | null;
  agentId?: string;
  worktree: { path: string; branch?: string; is_main?: boolean };
  projectName?: string;
}): ChatShellTarget | null {
  const resolvedAgentId = agent?.id || agentId || '';
  if (!resolvedAgentId) return null;
  const workDir = normalizeShellWorkDir(worktree.path);
  const avail = resolveAgentAvailability(agent);
  const branch = worktree.branch || undefined;

  return {
    kind: 'agent',
    agentId: resolvedAgentId,
    agentName: agent?.name,
    workDir,
    label: formatShellTargetLabel({
      projectName,
      branch,
      workDir,
      agentName: agent?.name,
    }),
    subtitle: workDir || agent?.name || '',
    branch,
    isWorktree: !worktree.is_main,
    agentOnline: avail.online,
    disabledReason: avail.reason,
  };
}
