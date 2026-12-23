import { isProviderAuthErrorText, normalizeLoginProvider, supportsProviderLogin } from './providerAuth';

export const PROMPT_QUEUE_STORAGE_KEY = 'vp_chat_prompt_queue';

export type QueueReason = 'auth_required' | 'agent_offline' | 'send_error' | 'busy' | 'manual';

export interface QueuedAttachment {
  id: string;
  name: string;
  mime_type: string;
  size: number;
  data_b64: string;
  preview_url?: string;
}

export interface QueuedPromptTarget {
  source: 'new' | 'managed' | 'local' | 'workspace';
  sessionId?: string;
  workspaceId?: string;
  kanbanWorkspaceId?: string;
  newWorkspaceSession?: boolean;
  agentId?: string;
  localSessionId?: string;
  externalSessionId?: string;
  title?: string;
  projectId?: string;
  workDir?: string;
  createWorktree?: boolean;
  worktreeBranch?: string;
  worktreeBaseBranch?: string;
  worktreeLocationMode?: string;
  worktreeCustomBaseDir?: string;
  provider: string;
  model: string;
  reasoningEffort: string;
  permissionMode: string;
  requirePermission?: boolean;
}

export interface QueuedPromptItem {
  id: string;
  targetKey: string;
  target: QueuedPromptTarget;
  prompt: string;
  attachments: QueuedAttachment[];
  reason: QueueReason;
  reasonDetail?: string;
  lastError?: string;
  createdAt: string;
  attachmentsDroppedOnReload?: boolean;
}

export interface UnresolvedAuthError {
  provider: string;
  message: string;
  promptText: string;
  promptEventId?: number;
  authEventId?: number;
}

const VALID_REASONS = new Set<QueueReason>(['auth_required', 'agent_offline', 'send_error', 'busy', 'manual']);
const VALID_SOURCES = new Set<QueuedPromptTarget['source']>(['new', 'managed', 'local', 'workspace']);

export function buildQueueTargetKey(
  sel:
    | { source: 'new' }
    | { source: 'managed'; id: string }
    | { source: 'local'; agentId: string; id: string }
    | { source: 'workspace'; workspaceId: string }
    | null
): string {
  if (!sel || sel.source === 'new') return 'new';
  if (sel.source === 'managed') return `managed:${sel.id}`;
  if (sel.source === 'local') return `local:${sel.agentId}:${sel.id}`;
  return `workspace:${sel.workspaceId}`;
}

export function createQueueItemId(): string {
  return `q-${Date.now()}-${Math.random().toString(36).slice(2, 9)}`;
}

function sanitizeAttachment(raw: unknown): QueuedAttachment | null {
  if (!raw || typeof raw !== 'object') return null;
  const obj = raw as Record<string, unknown>;
  const name = typeof obj.name === 'string' ? obj.name : '';
  const data_b64 = typeof obj.data_b64 === 'string' ? obj.data_b64 : '';
  if (!name || !data_b64) return null;
  return {
    id: typeof obj.id === 'string' && obj.id ? obj.id : createQueueItemId(),
    name,
    mime_type: typeof obj.mime_type === 'string' && obj.mime_type ? obj.mime_type : 'application/octet-stream',
    size: typeof obj.size === 'number' && Number.isFinite(obj.size) ? obj.size : 0,
    data_b64,
    preview_url: typeof obj.preview_url === 'string' ? obj.preview_url : undefined,
  };
}

function sanitizeQueueItem(raw: unknown): QueuedPromptItem | null {
  if (!raw || typeof raw !== 'object') return null;
  const obj = raw as Record<string, unknown>;
  const targetRaw = obj.target;
  if (!targetRaw || typeof targetRaw !== 'object') return null;
  const t = targetRaw as Record<string, unknown>;
  const source = typeof t.source === 'string' && VALID_SOURCES.has(t.source as QueuedPromptTarget['source'])
    ? (t.source as QueuedPromptTarget['source'])
    : null;
  if (!source) return null;

  const prompt = typeof obj.prompt === 'string' ? obj.prompt : '';
  const attachments = Array.isArray(obj.attachments)
    ? obj.attachments.map(sanitizeAttachment).filter((a): a is QueuedAttachment => a !== null)
    : [];
  const attachmentsDroppedOnReload = Boolean(obj.attachmentsDroppedOnReload);
  if (!prompt.trim() && attachments.length === 0) return null;

  const targetKey = typeof obj.targetKey === 'string' && obj.targetKey ? obj.targetKey : 'new';
  const reason =
    typeof obj.reason === 'string' && VALID_REASONS.has(obj.reason as QueueReason)
      ? (obj.reason as QueueReason)
      : 'manual';

  return {
    id: typeof obj.id === 'string' && obj.id ? obj.id : createQueueItemId(),
    targetKey,
    target: {
      source,
      sessionId: typeof t.sessionId === 'string' ? t.sessionId : undefined,
      workspaceId: typeof t.workspaceId === 'string' ? t.workspaceId : undefined,
      kanbanWorkspaceId: typeof t.kanbanWorkspaceId === 'string' ? t.kanbanWorkspaceId : undefined,
      newWorkspaceSession: typeof t.newWorkspaceSession === 'boolean' ? t.newWorkspaceSession : undefined,
      agentId: typeof t.agentId === 'string' ? t.agentId : undefined,
      localSessionId: typeof t.localSessionId === 'string' ? t.localSessionId : undefined,
      externalSessionId: typeof t.externalSessionId === 'string' ? t.externalSessionId : undefined,
      title: typeof t.title === 'string' ? t.title : undefined,
      projectId: typeof t.projectId === 'string' ? t.projectId : undefined,
      workDir: typeof t.workDir === 'string' ? t.workDir : undefined,
      provider: typeof t.provider === 'string' && t.provider ? t.provider : 'agy',
      model: typeof t.model === 'string' ? t.model : '',
      reasoningEffort: typeof t.reasoningEffort === 'string' ? t.reasoningEffort : '',
      permissionMode: typeof t.permissionMode === 'string' && t.permissionMode ? t.permissionMode : 'default',
      requirePermission: typeof t.requirePermission === 'boolean' ? t.requirePermission : undefined,
    },
    prompt,
    attachments,
    reason,
    reasonDetail: typeof obj.reasonDetail === 'string' ? obj.reasonDetail : undefined,
    lastError: typeof obj.lastError === 'string' ? obj.lastError : undefined,
    createdAt: typeof obj.createdAt === 'string' && obj.createdAt ? obj.createdAt : new Date().toISOString(),
    attachmentsDroppedOnReload: attachmentsDroppedOnReload || undefined,
  };
}

export function readPromptQueue(storageKey = PROMPT_QUEUE_STORAGE_KEY): QueuedPromptItem[] {
  if (typeof window === 'undefined') return [];
  try {
    const raw = window.localStorage.getItem(storageKey);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return parsed.map(sanitizeQueueItem).filter((item): item is QueuedPromptItem => item !== null);
  } catch {
    return [];
  }
}

export function savePromptQueue(items: QueuedPromptItem[], storageKey = PROMPT_QUEUE_STORAGE_KEY): void {
  if (typeof window === 'undefined') return;
  try {
    if (items.length === 0) {
      window.localStorage.removeItem(storageKey);
      return;
    }
    window.localStorage.setItem(storageKey, JSON.stringify(items));
  } catch {
    // Retry without large binary attachment payloads so text instructions are never lost on quota limit
    try {
      const compact = items
        .map((it) => ({
          ...it,
          attachments: [],
          attachmentsDroppedOnReload: it.attachments.length > 0 ? true : it.attachmentsDroppedOnReload,
        }))
        .filter((it) => it.prompt.trim().length > 0);
      if (compact.length === 0) {
        window.localStorage.removeItem(storageKey);
      } else {
        window.localStorage.setItem(storageKey, JSON.stringify(compact));
      }
    } catch {
      // ignore storage errors
    }
  }
}

export function queueReasonLabel(reason: QueueReason): string {
  switch (reason) {
    case 'auth_required':
      return 'ログイン待ち';
    case 'agent_offline':
      return 'オフライン待機';
    case 'send_error':
      return '送信エラー待機';
    case 'busy':
      return '処理完了待ち';
    default:
      return '送信待機中';
  }
}

export function classifySendError(
  provider: string | undefined,
  rawMessage: string | undefined
): { shouldAutoQueue: boolean; reason: QueueReason; detail: string } {
  const detail = (rawMessage || '').trim();
  if (!detail) {
    return { shouldAutoQueue: true, reason: 'send_error', detail: '送信に失敗しました' };
  }
  if (isProviderAuthErrorText(provider, detail)) {
    return { shouldAutoQueue: true, reason: 'auth_required', detail };
  }
  if (/target agent is offline|agent is offline|no online agent|オフライン/i.test(detail)) {
    return { shouldAutoQueue: true, reason: 'agent_offline', detail };
  }
  if (
    /did not respond in time|timeout|timed out|failed to fetch|networkerror|load failed|network request failed|bad gateway|service unavailable|gateway timeout|http\s*5\d\d|unauthorized|authentication required|session.*expired|connection/i.test(
      detail
    )
  ) {
    return { shouldAutoQueue: true, reason: 'send_error', detail };
  }
  // Validation / client 4xx errors stay in composer unless user explicitly queues them
  if (/required|too many attachments|exceeds|invalid json|not found|forbidden/i.test(detail)) {
    return { shouldAutoQueue: false, reason: 'send_error', detail };
  }
  return { shouldAutoQueue: true, reason: 'send_error', detail };
}

export function detectUnresolvedAuthError(
  events: { id?: number; kind: string; payload?: Record<string, any> }[],
  fallbackProvider?: string
): UnresolvedAuthError | null {
  if (!events.length) return null;

  let lastUserIdx = -1;
  for (let i = events.length - 1; i >= 0; i--) {
    if (events[i].kind === 'user_prompt') {
      lastUserIdx = i;
      break;
    }
  }

  const promptEvent = lastUserIdx >= 0 ? events[lastUserIdx] : undefined;
  const promptText =
    typeof promptEvent?.payload?.text === 'string' ? promptEvent.payload.text.trim() : '';

  const startIdx = lastUserIdx >= 0 ? lastUserIdx + 1 : 0;
  let fallbackMatch: UnresolvedAuthError | null = null;

  for (let i = events.length - 1; i >= startIdx; i--) {
    const ev = events[i];
    if (ev.kind === 'auth_required') {
      const authProvider = String(ev.payload?.provider || fallbackProvider || '').trim();
      const message = String(ev.payload?.message || ev.payload?.text || '').trim();
      if (supportsProviderLogin(authProvider)) {
        return {
          provider: normalizeLoginProvider(authProvider) || authProvider,
          message,
          promptText,
          promptEventId: promptEvent?.id,
          authEventId: ev.id,
        };
      }
    }
    if (!fallbackMatch && (ev.kind === 'stderr' || ev.kind === 'assistant_message')) {
      const text =
        typeof ev.payload?.text === 'string'
          ? ev.payload.text
          : typeof ev.payload?.message === 'string'
            ? ev.payload.message
            : '';
      if (fallbackProvider && isProviderAuthErrorText(fallbackProvider, text)) {
        fallbackMatch = {
          provider: normalizeLoginProvider(fallbackProvider) || fallbackProvider,
          message: text.trim(),
          promptText,
          promptEventId: promptEvent?.id,
          authEventId: ev.id,
        };
      }
    }
  }

  return fallbackMatch;
}

export function matchesLoginTarget(
  item: QueuedPromptItem,
  agentId: string,
  provider: string
): boolean {
  const normTarget = normalizeLoginProvider(item.target.provider);
  const normLoggedIn = normalizeLoginProvider(provider);
  if (!normTarget || !normLoggedIn || normTarget !== normLoggedIn) {
    return false;
  }
  const itemAgent = (item.target.agentId || '').trim();
  return !itemAgent || itemAgent === agentId;
}

export function retargetQueuedItems(
  items: QueuedPromptItem[],
  fromTargetKey: string,
  nextTargetKey: string,
  patch: Partial<QueuedPromptTarget>,
  nextReason?: QueueReason
): QueuedPromptItem[] {
  return items.map((item) => {
    if (item.targetKey !== fromTargetKey) return item;
    return {
      ...item,
      targetKey: nextTargetKey,
      target: {
        ...item.target,
        ...patch,
      },
      reason: nextReason ?? item.reason,
      reasonDetail: nextReason === 'busy' ? undefined : item.reasonDetail,
      lastError: undefined,
    };
  });
}
