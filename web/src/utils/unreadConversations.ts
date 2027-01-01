import { AgentSession, LocalHistorySession } from '../api/client';
import type { ChatSelection } from '../pages/ChatPage';
import { collectAutomatedExternalKeys, isAutomatedSession } from './conversationOrigin';

export const UNREAD_CONVERSATIONS_STORAGE_KEY = 'vp_chat_unread_sessions';
export const UNREAD_AUTOMATED_STORAGE_KEY = 'vp_kanban_unread_auto_sessions';

export type UnreadCompletionStatus = 'completed' | 'failed';

export interface UnreadConversationEntry {
  sessionId: string;
  status: UnreadCompletionStatus;
  completedAt: string;
  agentId?: string;
  externalSessionId?: string;
}

export type UnreadConversationMap = Record<string, UnreadConversationEntry>;

export function isActiveSessionStatus(status?: string): boolean {
  return status === 'running' || status === 'waiting_permission';
}

export function isCompletionStatus(status?: string): status is UnreadCompletionStatus {
  return status === 'completed' || status === 'failed';
}

export function getUnreadStorageKey(userId?: string): string {
  return userId ? `${UNREAD_CONVERSATIONS_STORAGE_KEY}:${userId}` : UNREAD_CONVERSATIONS_STORAGE_KEY;
}

export function getUnreadAutomatedStorageKey(userId?: string): string {
  return userId ? `${UNREAD_AUTOMATED_STORAGE_KEY}:${userId}` : UNREAD_AUTOMATED_STORAGE_KEY;
}

function makeExtKey(agentId?: string, externalSessionId?: string): string {
  if (!agentId || !externalSessionId) return '';
  return `${agentId}:${externalSessionId}`;
}

function sanitizeUnreadMap(raw: unknown): UnreadConversationMap {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return {};
  const obj = raw as Record<string, unknown>;
  const out: UnreadConversationMap = {};
  for (const [key, val] of Object.entries(obj)) {
    if (!val || typeof val !== 'object' || Array.isArray(val)) continue;
    const rec = val as Record<string, unknown>;
    const sessionId = typeof rec.sessionId === 'string' && rec.sessionId ? rec.sessionId : key;
    if (!sessionId) continue;
    const status = isCompletionStatus(typeof rec.status === 'string' ? rec.status : '')
      ? (rec.status as UnreadCompletionStatus)
      : 'completed';
    const completedAt = typeof rec.completedAt === 'string' && rec.completedAt ? rec.completedAt : new Date().toISOString();
    const agentId = typeof rec.agentId === 'string' && rec.agentId ? rec.agentId : undefined;
    const externalSessionId =
      typeof rec.externalSessionId === 'string' && rec.externalSessionId ? rec.externalSessionId : undefined;
    out[sessionId] = {
      sessionId,
      status,
      completedAt,
      agentId,
      externalSessionId,
    };
  }
  return out;
}

export function readUnreadConversations(userId?: string): UnreadConversationMap {
  if (typeof window === 'undefined') return {};
  try {
    const raw = window.localStorage.getItem(getUnreadStorageKey(userId));
    if (!raw) return {};
    return sanitizeUnreadMap(JSON.parse(raw));
  } catch {
    return {};
  }
}

export function saveUnreadConversations(map: UnreadConversationMap, userId?: string): void {
  if (typeof window === 'undefined') return;
  try {
    const key = getUnreadStorageKey(userId);
    if (Object.keys(map).length === 0) {
      window.localStorage.removeItem(key);
    } else {
      window.localStorage.setItem(key, JSON.stringify(map));
    }
  } catch {
    // ignore storage errors
  }
}

export function readUnreadAutomatedSessions(userId?: string): UnreadConversationMap {
  if (typeof window === 'undefined') return {};
  try {
    const raw = window.localStorage.getItem(getUnreadAutomatedStorageKey(userId));
    if (!raw) return {};
    return sanitizeUnreadMap(JSON.parse(raw));
  } catch {
    return {};
  }
}

export function saveUnreadAutomatedSessions(map: UnreadConversationMap, userId?: string): void {
  if (typeof window === 'undefined') return;
  try {
    const key = getUnreadAutomatedStorageKey(userId);
    if (Object.keys(map).length === 0) {
      window.localStorage.removeItem(key);
    } else {
      window.localStorage.setItem(key, JSON.stringify(map));
    }
  } catch {
    // ignore storage errors
  }
}

export function markSessionUnread(
  prev: UnreadConversationMap,
  entry: UnreadConversationEntry
): UnreadConversationMap {
  const entryExtKey = makeExtKey(entry.agentId, entry.externalSessionId);
  const existing = prev[entry.sessionId];
  const hasDuplicateExt =
    Boolean(entryExtKey) &&
    Object.values(prev).some(
      (it) => it.sessionId !== entry.sessionId && makeExtKey(it.agentId, it.externalSessionId) === entryExtKey
    );

  if (
    existing &&
    !hasDuplicateExt &&
    existing.status === entry.status &&
    existing.completedAt === entry.completedAt &&
    existing.agentId === entry.agentId &&
    existing.externalSessionId === entry.externalSessionId
  ) {
    return prev;
  }

  const next: UnreadConversationMap = {};
  for (const [id, it] of Object.entries(prev)) {
    if (id === entry.sessionId) continue;
    if (entryExtKey && makeExtKey(it.agentId, it.externalSessionId) === entryExtKey) continue;
    next[id] = it;
  }
  next[entry.sessionId] = entry;
  return next;
}

export function clearUnreadForSession(
  prev: UnreadConversationMap,
  session: { id?: string; agent_id?: string; external_session_id?: string }
): UnreadConversationMap {
  if (Object.keys(prev).length === 0) return prev;
  const targetExtKey = makeExtKey(session.agent_id, session.external_session_id);
  let changed = false;
  const next: UnreadConversationMap = {};

  for (const [id, entry] of Object.entries(prev)) {
    const matchesId = Boolean(session.id && (id === session.id || entry.sessionId === session.id));
    const matchesExt = Boolean(
      targetExtKey && makeExtKey(entry.agentId, entry.externalSessionId) === targetExtKey
    );
    if (matchesId || matchesExt) {
      changed = true;
      continue;
    }
    next[id] = entry;
  }

  return changed ? next : prev;
}

function resolveSelectionExtKey(
  selection: ChatSelection,
  sessions: AgentSession[],
  localSessions: LocalHistorySession[]
): { sessionId?: string; extKey: string; localAgentId?: string; localId?: string } {
  if (!selection) return { extKey: '' };
  if (selection.source === 'managed') {
    const matched = sessions.find((s) => s.id === selection.id);
    return {
      sessionId: selection.id,
      extKey: makeExtKey(matched?.agent_id, matched?.external_session_id),
    };
  }
  const localMatch = localSessions.find(
    (ls) => ls.agent_id === selection.agentId && ls.id === selection.id
  );
  return {
    extKey: makeExtKey(selection.agentId, localMatch?.external_session_id || selection.id),
    localAgentId: selection.agentId,
    localId: selection.id,
  };
}

export function isSelectionViewingSession(
  view: string,
  selection: ChatSelection,
  session: { id: string; agent_id?: string; external_session_id?: string },
  sessions: AgentSession[],
  localSessions: LocalHistorySession[],
  isTabVisible: boolean,
  activeWorkspaceSessionId?: string
): boolean {
  if (!isTabVisible) return false;
  if (view === 'workspace') {
    if (!activeWorkspaceSessionId) return false;
    if (activeWorkspaceSessionId === session.id) return true;
    const matched = sessions.find((s) => s.id === activeWorkspaceSessionId);
    const activeExt = makeExtKey(matched?.agent_id, matched?.external_session_id);
    const sessionExt = makeExtKey(session.agent_id, session.external_session_id);
    return Boolean(activeExt && sessionExt && activeExt === sessionExt);
  }
  if (view !== 'chat' || !selection) return false;
  const sel = resolveSelectionExtKey(selection, sessions, localSessions);
  if (sel.sessionId && sel.sessionId === session.id) {
    return true;
  }
  const sessionExtKey = makeExtKey(session.agent_id, session.external_session_id);
  if (sessionExtKey && sel.extKey && sessionExtKey === sel.extKey) {
    return true;
  }
  if (
    selection.source === 'local' &&
    session.agent_id === selection.agentId &&
    session.external_session_id &&
    session.external_session_id === selection.id
  ) {
    return true;
  }
  return false;
}

export function clearUnreadForSelection(
  prev: UnreadConversationMap,
  selection: ChatSelection,
  sessions: AgentSession[],
  localSessions: LocalHistorySession[]
): UnreadConversationMap {
  if (!selection || Object.keys(prev).length === 0) return prev;
  const sel = resolveSelectionExtKey(selection, sessions, localSessions);
  const sessionById = new Map(sessions.map((s) => [s.id, s]));

  let changed = false;
  const next: UnreadConversationMap = {};

  for (const [id, entry] of Object.entries(prev)) {
    const sess = sessionById.get(id);
    const entryAgentId = sess?.agent_id || entry.agentId;
    const entryExtId = sess?.external_session_id || entry.externalSessionId;
    const entryExtKey = makeExtKey(entryAgentId, entryExtId);

    const matchesManaged = Boolean(sel.sessionId && id === sel.sessionId);
    const matchesExt = Boolean(sel.extKey && entryExtKey && sel.extKey === entryExtKey);
    const matchesLocalDirect = Boolean(
      selection.source === 'local' &&
        entryAgentId === selection.agentId &&
        entryExtId &&
        entryExtId === selection.id
    );

    if (matchesManaged || matchesExt || matchesLocalDirect) {
      changed = true;
      continue;
    }
    next[id] = entry;
  }

  return changed ? next : prev;
}

export function enrichAndPruneUnread(
  prev: UnreadConversationMap,
  sessions: AgentSession[],
  localSessions: LocalHistorySession[],
  hydrated: boolean
): UnreadConversationMap {
  if (Object.keys(prev).length === 0) return prev;

  const sessionById = new Map(sessions.map((s) => [s.id, s]));
  const automatedExtKeys = collectAutomatedExternalKeys(sessions);
  const activeExtKeys = new Set<string>();
  for (const s of sessions) {
    if (isActiveSessionStatus(s.status)) {
      const ek = makeExtKey(s.agent_id, s.external_session_id);
      if (ek) activeExtKeys.add(ek);
    }
  }
  const localExtKeys = new Set<string>();
  for (const ls of localSessions) {
    const ek = makeExtKey(ls.agent_id, ls.external_session_id);
    if (ek) localExtKeys.add(ek);
  }

  let changed = false;
  const dedupByExt = new Map<string, string>();
  const next: UnreadConversationMap = {};

  // Process newest completions first so deduplication keeps the freshest entry.
  const entries = Object.values(prev).sort((a, b) =>
    (b.completedAt || '').localeCompare(a.completedAt || '')
  );

  for (const entry of entries) {
    const sess = sessionById.get(entry.sessionId);
    if (sess && (isActiveSessionStatus(sess.status) || isAutomatedSession(sess))) {
      changed = true;
      continue;
    }

    const agentId = sess?.agent_id || entry.agentId;
    const externalSessionId = sess?.external_session_id || entry.externalSessionId;
    const extKey = makeExtKey(agentId, externalSessionId);

    if (extKey && (activeExtKeys.has(extKey) || automatedExtKeys.has(extKey))) {
      changed = true;
      continue;
    }

    if (hydrated && !sess && (!extKey || !localExtKeys.has(extKey))) {
      changed = true;
      continue;
    }

    if (extKey) {
      if (dedupByExt.has(extKey)) {
        changed = true;
        continue;
      }
      dedupByExt.set(extKey, entry.sessionId);
    }

    if (agentId !== entry.agentId || externalSessionId !== entry.externalSessionId) {
      changed = true;
      next[entry.sessionId] = {
        ...entry,
        agentId,
        externalSessionId,
      };
    } else {
      next[entry.sessionId] = entry;
    }
  }

  return changed ? next : prev;
}

export function isManagedSessionUnread(
  unreadMap: UnreadConversationMap,
  session?: AgentSession
): boolean {
  if (!session || isActiveSessionStatus(session.status) || isAutomatedSession(session)) return false;
  if (unreadMap[session.id]) return true;
  const extKey = makeExtKey(session.agent_id, session.external_session_id);
  if (!extKey) return false;
  return Object.values(unreadMap).some(
    (entry) => makeExtKey(entry.agentId, entry.externalSessionId) === extKey
  );
}

export function isLocalSessionUnread(
  unreadMap: UnreadConversationMap,
  local?: LocalHistorySession
): boolean {
  if (!local) return false;
  const extKey = makeExtKey(local.agent_id, local.external_session_id);
  if (!extKey) return false;
  return Object.values(unreadMap).some(
    (entry) => makeExtKey(entry.agentId, entry.externalSessionId) === extKey
  );
}

export function isUnifiedConversationUnread(
  unreadMap: UnreadConversationMap,
  item: { managed?: AgentSession; local?: LocalHistorySession; status?: string }
): boolean {
  if (isActiveSessionStatus(item.status)) return false;
  if (item.managed && isAutomatedSession(item.managed)) return false;
  if (item.managed && isManagedSessionUnread(unreadMap, item.managed)) {
    return true;
  }
  if (item.local && isLocalSessionUnread(unreadMap, item.local)) {
    return true;
  }
  return false;
}

export function countUnreadConversations(
  unreadMap: UnreadConversationMap,
  sessions: AgentSession[],
  localSessions: LocalHistorySession[]
): number {
  const entries = Object.values(unreadMap);
  if (entries.length === 0) return 0;

  const sessionById = new Map(sessions.map((s) => [s.id, s]));
  const automatedExtKeys = collectAutomatedExternalKeys(sessions);
  const activeExtKeys = new Set<string>();
  for (const s of sessions) {
    if (isActiveSessionStatus(s.status)) {
      const ek = makeExtKey(s.agent_id, s.external_session_id);
      if (ek) activeExtKeys.add(ek);
    }
  }
  const localExtKeys = new Set<string>();
  for (const ls of localSessions) {
    const ek = makeExtKey(ls.agent_id, ls.external_session_id);
    if (ek) localExtKeys.add(ek);
  }

  const countedKeys = new Set<string>();
  for (const entry of entries) {
    const sess = sessionById.get(entry.sessionId);
    if (sess && (isActiveSessionStatus(sess.status) || isAutomatedSession(sess))) continue;
    const agentId = sess?.agent_id || entry.agentId;
    const externalSessionId = sess?.external_session_id || entry.externalSessionId;
    const extKey = makeExtKey(agentId, externalSessionId);
    if (extKey && (activeExtKeys.has(extKey) || automatedExtKeys.has(extKey))) continue;
    if (!sess && (!extKey || !localExtKeys.has(extKey))) continue;
    countedKeys.add(extKey ? `ext:${extKey}` : `managed:${entry.sessionId}`);
  }
  return countedKeys.size;
}

export function enrichAndPruneAutomatedUnread(
  prev: UnreadConversationMap,
  sessions: AgentSession[],
  hydrated: boolean
): UnreadConversationMap {
  if (Object.keys(prev).length === 0) return prev;
  const sessionById = new Map(sessions.map((s) => [s.id, s]));
  let changed = false;
  const next: UnreadConversationMap = {};

  for (const [id, entry] of Object.entries(prev)) {
    const sess = sessionById.get(entry.sessionId);
    if (sess && (isActiveSessionStatus(sess.status) || !isAutomatedSession(sess))) {
      changed = true;
      continue;
    }
    if (hydrated && !sess) {
      changed = true;
      continue;
    }
    next[id] = entry;
  }

  return changed ? next : prev;
}

export function countUnreadAutomatedSessions(
  unreadMap: UnreadConversationMap,
  sessions: AgentSession[]
): number {
  const entries = Object.values(unreadMap);
  if (entries.length === 0) return 0;
  const sessionById = new Map(sessions.map((s) => [s.id, s]));
  let count = 0;
  for (const entry of entries) {
    const sess = sessionById.get(entry.sessionId);
    if (!sess || !isAutomatedSession(sess) || isActiveSessionStatus(sess.status)) continue;
    count += 1;
  }
  return count;
}
