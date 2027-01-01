import { NotificationRecord, PushSubscriptionView, apiFetch } from '../api/client';
import { isAutomatedSession, isAutomatedSessionRole } from './conversationOrigin';

export type BrowserPushPermission = NotificationPermission | 'unsupported';

export function sanitizeNotificationURL(raw?: string): string {
  if (!raw || typeof raw !== 'string') return '/';
  const s = raw.trim();
  if (!s.startsWith('/') || s.startsWith('//') || s.startsWith('/\\') || s.includes('\\')) {
    return '/';
  }
  if (/[\r\n\x00]/.test(s)) {
    return '/';
  }
  if (typeof window !== 'undefined') {
    try {
      const resolved = new URL(s, window.location.origin);
      if (resolved.origin !== window.location.origin) {
        return '/';
      }
      return resolved.pathname + resolved.search + resolved.hash;
    } catch {
      return '/';
    }
  }
  return s;
}

export function isWebPushSupported(): boolean {
  return (
    typeof window !== 'undefined' &&
    typeof navigator !== 'undefined' &&
    'serviceWorker' in navigator &&
    'PushManager' in window &&
    'Notification' in window
  );
}

export function getBrowserNotificationPermission(): BrowserPushPermission {
  if (typeof window === 'undefined' || !('Notification' in window)) {
    return 'unsupported';
  }
  return window.Notification.permission;
}

export function urlBase64ToUint8Array(base64String: string): Uint8Array<ArrayBuffer> {
  const padding = '='.repeat((4 - (base64String.length % 4)) % 4);
  const base64 = (base64String + padding).replace(/-/g, '+').replace(/_/g, '/');
  const rawData = window.atob(base64);
  const buffer = new ArrayBuffer(rawData.length);
  const outputArray = new Uint8Array(buffer);
  for (let i = 0; i < rawData.length; i++) {
    outputArray[i] = rawData.charCodeAt(i);
  }
  return outputArray;
}

export function detectDeviceLabel(): string {
  if (typeof navigator === 'undefined') return 'Browser';
  const ua = navigator.userAgent || '';
  const os = /iPhone|iPad|iPod/i.test(ua)
    ? 'iOS'
    : /Android/i.test(ua)
      ? 'Android'
      : /Mac OS X|Macintosh/i.test(ua)
        ? 'macOS'
        : /Windows/i.test(ua)
          ? 'Windows'
          : /Linux/i.test(ua)
            ? 'Linux'
            : 'Device';
  const browser = /Edg\//i.test(ua)
    ? 'Edge'
    : /Chrome\//i.test(ua) && !/Chromium/i.test(ua)
      ? 'Chrome'
      : /Firefox\//i.test(ua)
        ? 'Firefox'
        : /Safari\//i.test(ua) && !/Chrome/i.test(ua)
          ? 'Safari'
          : 'Browser';
  return `${os} ${browser}`;
}

const SW_ACTIVATION_TIMEOUT_MS = 15000;

function hasServiceWorkerLifecycleFields(reg: ServiceWorkerRegistration): boolean {
  return 'active' in reg || 'installing' in reg || 'waiting' in reg;
}

function isActivatedServiceWorkerRegistration(
  reg: ServiceWorkerRegistration | null | undefined
): boolean {
  if (!reg) return false;
  if (!hasServiceWorkerLifecycleFields(reg)) {
    return Boolean(reg.pushManager);
  }
  return reg.active?.state === 'activated';
}

async function waitForActiveServiceWorker(
  reg: ServiceWorkerRegistration,
  timeoutMs = SW_ACTIVATION_TIMEOUT_MS
): Promise<ServiceWorkerRegistration> {
  if (isActivatedServiceWorkerRegistration(reg)) {
    return reg;
  }

  return new Promise<ServiceWorkerRegistration>((resolve, reject) => {
    let settled = false;
    let trackedWorker: ServiceWorker | null = null;

    const cleanup = () => {
      window.clearTimeout(timer);
      if (trackedWorker) {
        trackedWorker.removeEventListener('statechange', onStateChange);
        trackedWorker = null;
      }
      reg.removeEventListener?.('updatefound', onUpdateFound);
    };

    const finish = (activeReg: ServiceWorkerRegistration) => {
      if (settled) return;
      settled = true;
      cleanup();
      resolve(activeReg);
    };

    const fail = (err: Error) => {
      if (settled) return;
      settled = true;
      cleanup();
      reject(err);
    };

    const getCandidateWorker = (): ServiceWorker | null => {
      return reg.active || reg.waiting || reg.installing || null;
    };

    const attachWorker = (worker: ServiceWorker | null) => {
      if (trackedWorker === worker) return;
      if (trackedWorker) {
        trackedWorker.removeEventListener('statechange', onStateChange);
      }
      trackedWorker = worker;
      if (trackedWorker) {
        trackedWorker.addEventListener('statechange', onStateChange);
      }
    };

    const inspect = () => {
      if (settled) return;
      if (isActivatedServiceWorkerRegistration(reg)) {
        finish(reg);
        return;
      }
      const current = getCandidateWorker();
      if (!current) return;
      if (current.state === 'activated') {
        finish(reg);
        return;
      }
      if (current.state === 'redundant') {
        fail(
          new Error(
            'Service Worker の有効化に失敗しました（redundant）。ページを再読み込みして再試行してください。'
          )
        );
        return;
      }
      attachWorker(current);
    };

    const onStateChange = () => {
      if (settled) return;
      if (isActivatedServiceWorkerRegistration(reg)) {
        finish(reg);
        return;
      }
      const state = trackedWorker?.state;
      if (state === 'activated') {
        finish(reg);
        return;
      }
      if (state === 'redundant') {
        const next = getCandidateWorker();
        if (next && next !== trackedWorker && next.state !== 'redundant') {
          attachWorker(next);
          inspect();
          return;
        }
        fail(
          new Error(
            'Service Worker の有効化に失敗しました（redundant）。ページを再読み込みして再試行してください。'
          )
        );
        return;
      }
      const candidate = getCandidateWorker();
      if (candidate && candidate !== trackedWorker) {
        attachWorker(candidate);
      }
    };

    const onUpdateFound = () => {
      inspect();
    };

    const timer = window.setTimeout(() => {
      fail(
        new Error(
          'Service Worker の有効化がタイムアウトしました。ページを再読み込みしてから再試行してください。'
        )
      );
    }, timeoutMs);

    reg.addEventListener?.('updatefound', onUpdateFound);

    const readyPromise = navigator.serviceWorker.ready;
    if (readyPromise && typeof readyPromise.then === 'function') {
      readyPromise
        .then((readyReg) => {
          if (settled) return;
          if (isActivatedServiceWorkerRegistration(readyReg)) {
            finish(readyReg);
          } else if (isActivatedServiceWorkerRegistration(reg)) {
            finish(reg);
          }
        })
        .catch(() => {
          // Handled via statechange or timeout
        });
    }

    inspect();
  });
}

export async function registerNotificationServiceWorker(): Promise<ServiceWorkerRegistration | null> {
  if (!isWebPushSupported()) return null;
  const reg = await navigator.serviceWorker.register('/sw.js', { scope: '/' });
  return await waitForActiveServiceWorker(reg);
}

export async function getCurrentBrowserPushSubscription(): Promise<PushSubscription | null> {
  if (!isWebPushSupported()) return null;
  try {
    const reg = await navigator.serviceWorker.getRegistration('/');
    if (!reg?.pushManager) return null;
    return await reg.pushManager.getSubscription();
  } catch {
    return null;
  }
}

export async function subscribeBrowserWebPush(
  vapidPublicKey: string,
  deviceLabel?: string
): Promise<{ subscription: PushSubscription; saved: PushSubscriptionView }> {
  if (!isWebPushSupported()) {
    throw new Error('このブラウザは Web Push 通知に対応していません。');
  }
  if (!vapidPublicKey) {
    throw new Error('サーバー側の Web Push (VAPID) が初期化されていません。');
  }
  const perm = await window.Notification.requestPermission();
  if (perm !== 'granted') {
    throw new Error(
      perm === 'denied'
        ? 'ブラウザで通知がブロックされています。ブラウザのサイト設定から通知を許可してください。'
        : '通知の許可がキャンセルされました。'
    );
  }
  const reg = await registerNotificationServiceWorker();
  if (!reg?.pushManager) {
    throw new Error('Service Worker の登録に失敗しました。');
  }
  let sub = await reg.pushManager.getSubscription();
  if (!sub) {
    sub = await reg.pushManager.subscribe({
      userVisibleOnly: true,
      applicationServerKey: urlBase64ToUint8Array(vapidPublicKey),
    });
  }
  const json = sub.toJSON();
  const endpoint = json.endpoint || sub.endpoint;
  const p256dh = json.keys?.p256dh || '';
  const auth = json.keys?.auth || '';
  if (!endpoint || !p256dh || !auth) {
    throw new Error('ブラウザから有効な Push 購読鍵を取得できませんでした。');
  }
  const resp = await apiFetch<{ subscription: PushSubscriptionView }>('/api/v1/notifications/push/subscribe', {
    method: 'POST',
    body: JSON.stringify({
      endpoint,
      device_label: (deviceLabel || '').trim() || detectDeviceLabel(),
      keys: { p256dh, auth },
    }),
  });
  return { subscription: sub, saved: resp.subscription };
}

export async function unsubscribeBrowserWebPush(): Promise<void> {
  const sub = await getCurrentBrowserPushSubscription();
  if (!sub) return;
  const endpoint = sub.endpoint;
  try {
    await sub.unsubscribe();
  } catch {
    // ignore browser unsubscribe errors
  }
  if (endpoint) {
    await apiFetch('/api/v1/notifications/push/unsubscribe', {
      method: 'POST',
      body: JSON.stringify({ endpoint }),
    });
  }
}

export function showFallbackBrowserNotification(
  notif: NotificationRecord,
  onClickNavigate?: (url: string) => void
): void {
  if (typeof window === 'undefined' || !('Notification' in window)) return;
  if (window.Notification.permission !== 'granted') return;
  try {
    const safeUrl = sanitizeNotificationURL(notif.url);
    const n = new window.Notification(notif.title, {
      body: notif.body,
      tag: notif.session_id ? `vp-${notif.kind}-${notif.session_id}` : `vp-${notif.id}`,
      requireInteraction: notif.kind === 'permission.requested',
    });
    n.onclick = () => {
      try {
        window.focus();
      } catch {
        // ignore
      }
      onClickNavigate?.(safeUrl);
      n.close();
    };
  } catch {
    // Some mobile browsers only allow notifications via Service Worker registration
  }
}

export function formatRelativeNotificationTime(iso?: string): string {
  if (!iso) return '';
  const ms = Date.parse(iso);
  if (Number.isNaN(ms)) return '';
  const diffSec = Math.max(0, Math.floor((Date.now() - ms) / 1000));
  if (diffSec < 60) return 'たった今';
  const diffMin = Math.floor(diffSec / 60);
  if (diffMin < 60) return `${diffMin}分前`;
  const diffHr = Math.floor(diffMin / 60);
  if (diffHr < 24) return `${diffHr}時間前`;
  const diffDay = Math.floor(diffHr / 24);
  if (diffDay < 7) return `${diffDay}日前`;
  return new Date(ms).toLocaleDateString('ja-JP', { month: 'short', day: 'numeric' });
}

export interface NotificationViewTarget {
  sessionIds: string[];
  taskIds: string[];
}

export function extractSessionIdFromNotificationURL(raw?: string): string {
  const safe = sanitizeNotificationURL(raw);
  const m = safe.match(/#(?:chat\/s\/|workspace\/[^/?#]+\/s\/)([^/?#]+)/);
  if (!m) return '';
  try {
    return decodeURIComponent(m[1]);
  } catch {
    return m[1];
  }
}

export function resolveViewingNotificationTarget(params: {
  view: string;
  chatSelection: { source: 'managed'; id: string } | { source: 'local'; agentId: string; id: string } | null;
  selectedTask: { id: string; active_session_id?: string } | null;
  activeKanbanSessionId?: string;
  activeWorkspaceSessionId?: string;
  sessions: Array<{ id: string; agent_id?: string; external_session_id?: string }>;
  localSessions: Array<{ id: string; agent_id: string; external_session_id?: string }>;
}): NotificationViewTarget {
  const sessionIds = new Set<string>();
  const taskIds = new Set<string>();

  if (params.view === 'workspace' && params.activeWorkspaceSessionId) {
    sessionIds.add(params.activeWorkspaceSessionId);
    const matched = params.sessions.find((s) => s.id === params.activeWorkspaceSessionId);
    if (matched?.agent_id && matched.external_session_id) {
      for (const s of params.sessions) {
        if (s.agent_id === matched.agent_id && s.external_session_id === matched.external_session_id) {
          sessionIds.add(s.id);
        }
      }
    }
  } else if (params.view === 'chat' && params.chatSelection) {
    if (params.chatSelection.source === 'managed') {
      sessionIds.add(params.chatSelection.id);
      const matched = params.sessions.find((s) => s.id === params.chatSelection!.id);
      if (matched?.agent_id && matched.external_session_id) {
        for (const s of params.sessions) {
          if (s.agent_id === matched.agent_id && s.external_session_id === matched.external_session_id) {
            sessionIds.add(s.id);
          }
        }
      }
    } else {
      const localSel = params.chatSelection;
      const localMatch = params.localSessions.find(
        (ls) => ls.agent_id === localSel.agentId && ls.id === localSel.id
      );
      const targetExt = localMatch?.external_session_id || localSel.id;
      for (const s of params.sessions) {
        if (s.agent_id === localSel.agentId && s.external_session_id && s.external_session_id === targetExt) {
          sessionIds.add(s.id);
        }
      }
    }
  } else if (params.view === 'kanban' && params.selectedTask) {
    taskIds.add(params.selectedTask.id);
    if (params.selectedTask.active_session_id) {
      sessionIds.add(params.selectedTask.active_session_id);
    }
    if (params.activeKanbanSessionId) {
      sessionIds.add(params.activeKanbanSessionId);
    }
  }

  return {
    sessionIds: Array.from(sessionIds),
    taskIds: Array.from(taskIds),
  };
}

export function notificationMatchesTarget(notif: NotificationRecord, target: NotificationViewTarget): boolean {
  if (target.sessionIds.length > 0) {
    const sid = notif.session_id || extractSessionIdFromNotificationURL(notif.url);
    if (sid && target.sessionIds.includes(sid)) {
      return true;
    }
  }
  if (target.taskIds.length > 0 && notif.task_id && target.taskIds.includes(notif.task_id)) {
    return true;
  }
  return false;
}

export function isAutomatedSessionNotification(
  notif: NotificationRecord,
  sessions: Array<{ id: string; session_role?: string }>
): boolean {
  const metaRole =
    notif.metadata && typeof notif.metadata.session_role === 'string'
      ? notif.metadata.session_role
      : '';
  if (isAutomatedSessionRole(metaRole)) {
    return true;
  }
  const sid = notif.session_id || extractSessionIdFromNotificationURL(notif.url);
  if (sid) {
    const matched = sessions.find((s) => s.id === sid);
    if (matched && isAutomatedSession(matched)) {
      return true;
    }
  }
  return false;
}

export function collectSessionIdsFromUnreadConversations(
  unreadMap: Record<string, { sessionId: string; agentId?: string; externalSessionId?: string }>,
  sessions: Array<{ id: string; agent_id?: string; external_session_id?: string }>
): string[] {
  const sessionIds = new Set<string>();
  const extKeys = new Set<string>();
  for (const entry of Object.values(unreadMap)) {
    if (entry.sessionId) {
      sessionIds.add(entry.sessionId);
    }
    if (entry.agentId && entry.externalSessionId) {
      extKeys.add(`${entry.agentId}:${entry.externalSessionId}`);
    }
  }
  for (const s of sessions) {
    if (sessionIds.has(s.id) && s.agent_id && s.external_session_id) {
      extKeys.add(`${s.agent_id}:${s.external_session_id}`);
    }
  }
  if (extKeys.size > 0) {
    for (const s of sessions) {
      if (s.agent_id && s.external_session_id && extKeys.has(`${s.agent_id}:${s.external_session_id}`)) {
        sessionIds.add(s.id);
      }
    }
  }
  return Array.from(sessionIds);
}
