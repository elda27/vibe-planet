import { AgentSession, KanbanHookRun, Task, TaskAttempt } from '../api/client';

export interface TaskChatSessionOption {
  id: string;
  label: string;
  provider?: string;
  status?: string;
}

export interface TaskOriginSession {
  id: string;
  label: string;
  roleLabel: string;
  provider?: string;
  status?: string;
}

export function originSessionRoleLabel(role?: string): string {
  switch ((role || '').trim()) {
    case 'workspace_schedule':
      return '定期実行ログ';
    case 'workspace_chat':
      return 'Workspace チャット';
    default:
      return '起票元チャット';
  }
}

/**
 * Determines whether a session referenced by a task (typically via active_session_id)
 * is a broader parent/originating session (e.g. workspace_chat or workspace_schedule)
 * rather than a chat session dedicated to this specific task.
 */
export function isOriginatingParentSession(
  session: Pick<AgentSession, 'task_id' | 'session_role' | 'kanban_workspace_id'> | undefined | null,
  taskId: string
): boolean {
  if (!session) return false;
  const sessionTaskId = (session.task_id || '').trim();
  const targetTaskId = (taskId || '').trim();
  if (sessionTaskId && targetTaskId && sessionTaskId === targetTaskId) {
    return false;
  }
  const role = (session.session_role || '').trim();
  if (role === 'workspace_chat' || role === 'workspace_schedule') {
    return true;
  }
  if ((session.kanban_workspace_id || '').trim() && sessionTaskId !== targetTaskId) {
    return true;
  }
  if (sessionTaskId && targetTaskId && sessionTaskId !== targetTaskId) {
    return true;
  }
  return false;
}

export function resolveTaskChatSessions(params: {
  task: Task;
  taskSessions: AgentSession[];
  allSessionsById: Map<string, AgentSession>;
  activeSessionFallback?: AgentSession | null;
  attempts: TaskAttempt[];
  hookRuns: KanbanHookRun[];
}): {
  taskSessionOptions: TaskChatSessionOption[];
  originSession: TaskOriginSession | null;
} {
  const { task, taskSessions, allSessionsById, activeSessionFallback, attempts, hookRuns } = params;
  const taskSessById = new Map(taskSessions.map((s) => [s.id, s]));

  const lookupMeta = (id: string): AgentSession | undefined => {
    const trimmed = (id || '').trim();
    if (!trimmed) return undefined;
    return (
      taskSessById.get(trimmed) ||
      allSessionsById.get(trimmed) ||
      (activeSessionFallback && activeSessionFallback.id === trimmed ? activeSessionFallback : undefined)
    );
  };

  const seen = new Set<string>();
  const taskSessionOptions: TaskChatSessionOption[] = [];
  const pushTaskSession = (id: string, label: string, provider?: string, status?: string) => {
    const trimmed = (id || '').trim();
    if (!trimmed || seen.has(trimmed)) return;
    seen.add(trimmed);
    taskSessionOptions.push({ id: trimmed, label, provider, status });
  };

  let originSession: TaskOriginSession | null = null;
  const activeId = (task.active_session_id || '').trim();
  if (activeId) {
    const activeMeta = lookupMeta(activeId);
    if (isOriginatingParentSession(activeMeta, task.id)) {
      const roleLabel = originSessionRoleLabel(activeMeta?.session_role);
      originSession = {
        id: activeId,
        label: activeMeta?.title?.trim() || roleLabel,
        roleLabel,
        provider: activeMeta?.provider,
        status: activeMeta?.status,
      };
    } else {
      pushTaskSession(
        activeId,
        activeMeta?.title || `最新セッション (${activeId.slice(0, 12)})`,
        activeMeta?.provider,
        activeMeta?.status
      );
    }
  }

  for (const s of taskSessions) {
    pushTaskSession(s.id, s.title || `Session ${s.id.slice(0, 12)}`, s.provider, s.status);
  }
  for (const a of attempts) {
    if (a.session_id) {
      const meta = lookupMeta(a.session_id);
      pushTaskSession(
        a.session_id,
        meta?.title || `${a.branch || 'Attempt'} (${a.provider})`,
        meta?.provider || a.provider,
        meta?.status || a.status
      );
    }
  }
  for (const r of hookRuns) {
    if (r.session_id) {
      const meta = lookupMeta(r.session_id);
      pushTaskSession(
        r.session_id,
        meta?.title || `Hook: ${r.hook_name || r.hook_id}`,
        meta?.provider,
        meta?.status || r.status
      );
    }
  }

  return { taskSessionOptions, originSession };
}
