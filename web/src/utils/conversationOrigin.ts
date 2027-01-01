import { AgentSession, LocalHistorySession } from '../api/client';

export type ConversationOrigin = 'user' | 'automated';

export type ConversationOriginFilter = 'user' | 'automated' | 'all';

export type AutomatedSessionKind = 'schedule' | 'autopilot' | 'hook' | 'automated';

export interface AutomatedOriginMeta {
  kind: AutomatedSessionKind;
  badgeLabel: string;
  headingLabel: string;
  bannerLabel: string;
  description: string;
}

export function isAutomatedSessionRole(role?: string | null): boolean {
  const normalized = (role || '').trim().toLowerCase();
  if (!normalized) return false;
  if (normalized === 'workspace_chat' || normalized === 'user') return false;
  return true;
}

export function isAutomatedSession(
  session?: Pick<AgentSession, 'session_role'> | null
): boolean {
  return isAutomatedSessionRole(session?.session_role);
}

export function getConversationOrigin(
  session?: Pick<AgentSession, 'session_role'> | null
): ConversationOrigin {
  return isAutomatedSession(session) ? 'automated' : 'user';
}

export function getAutomatedSessionKind(
  session?: Pick<AgentSession, 'session_role'> | null
): AutomatedSessionKind | null {
  if (!isAutomatedSession(session)) return null;
  const normalized = (session?.session_role || '').trim().toLowerCase();
  switch (normalized) {
    case 'workspace_schedule':
      return 'schedule';
    case 'workspace_auto':
      return 'autopilot';
    case 'kanban_hook':
      return 'hook';
    default:
      return 'automated';
  }
}

export function getAutomatedOriginMeta(
  session?: Pick<AgentSession, 'session_role'> | null
): AutomatedOriginMeta | null {
  const kind = getAutomatedSessionKind(session);
  if (!kind) return null;
  switch (kind) {
    case 'schedule':
      return {
        kind,
        badgeLabel: '自動・定期',
        headingLabel: '自動実行（定期）',
        bannerLabel: '定期実行（自動実行）のログを表示中',
        description: 'スケジュールによる自動実行セッション',
      };
    case 'autopilot':
      return {
        kind,
        badgeLabel: '自動・自律',
        headingLabel: '自動実行（自律）',
        bannerLabel: '自律実行（自動実行）のログを表示中',
        description: 'Workspace 自律実行セッション',
      };
    case 'hook':
      return {
        kind,
        badgeLabel: '自動・Hook',
        headingLabel: '自動実行（Hook）',
        bannerLabel: 'Hook 自動実行のログを表示中',
        description: 'カンバンカラム Hook による自動実行セッション',
      };
    default:
      return {
        kind: 'automated',
        badgeLabel: '自動実行',
        headingLabel: '自動実行',
        bannerLabel: '自動実行ログを表示中',
        description: '自動実行セッション',
      };
  }
}

export function makeSessionExtKey(agentId?: string, externalSessionId?: string): string {
  if (!agentId || !externalSessionId) return '';
  return `${agentId}:${externalSessionId}`;
}

export function collectAutomatedExternalKeys(
  sessions: Array<Pick<AgentSession, 'agent_id' | 'external_session_id' | 'session_role'>>
): Set<string> {
  const keys = new Set<string>();
  for (const s of sessions) {
    if (!isAutomatedSession(s)) continue;
    const ek = makeSessionExtKey(s.agent_id, s.external_session_id);
    if (ek) keys.add(ek);
  }
  return keys;
}

export function countDefaultUserConversations(
  sessions: AgentSession[],
  localSessions: LocalHistorySession[]
): number {
  const automatedExtKeys = collectAutomatedExternalKeys(sessions);
  const userManagedCount = sessions.filter((s) => !isAutomatedSession(s)).length;
  const userLocalCount = localSessions.filter((ls) => {
    const ek = makeSessionExtKey(ls.agent_id, ls.external_session_id);
    return !(ek && automatedExtKeys.has(ek));
  }).length;
  return userManagedCount + userLocalCount;
}
