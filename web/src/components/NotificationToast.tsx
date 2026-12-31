import { AlertTriangle, BellRing, CheckCircle2, ShieldAlert, X } from 'lucide-react';
import { NotificationRecord } from '../api/client';
import { sanitizeNotificationURL } from '../utils/notifications';

interface Props {
  items: NotificationRecord[];
  appBarVisible?: boolean;
  onDismiss: (id: string) => void;
  onOpen: (notif: NotificationRecord, safeURL: string) => void;
}

export function NotificationToast({ items, appBarVisible = true, onDismiss, onOpen }: Props) {
  if (items.length === 0) return null;

  return (
    <div
      data-testid="notification-toast-container"
      className={`fixed left-1/2 -translate-x-1/2 z-50 flex flex-col gap-2 w-[calc(100vw-2rem)] max-w-sm pointer-events-none transition-[top] duration-200 ${
        appBarVisible
          ? 'top-[calc(3.5rem+0.75rem+env(safe-area-inset-top))]'
          : 'top-[max(1rem,env(safe-area-inset-top))]'
      }`}
      aria-live="polite"
    >
      {items.map((n) => {
        const isPerm = n.kind === 'permission.requested' || n.severity === 'warning';
        const isErr = n.kind === 'session.failed' || n.severity === 'error';
        const isOk = n.kind === 'session.completed' || n.severity === 'success';
        const borderClass = isPerm
          ? 'border-amber-500/50 bg-slate-900/95'
          : isErr
            ? 'border-rose-500/50 bg-slate-900/95'
            : isOk
              ? 'border-emerald-500/50 bg-slate-900/95'
              : 'border-indigo-500/50 bg-slate-900/95';
        const safeURL = sanitizeNotificationURL(n.url);

        return (
          <div
            key={n.id}
            data-testid="notification-toast"
            className={`pointer-events-auto rounded-xl border ${borderClass} backdrop-blur-md shadow-2xl shadow-black/60 p-3 flex items-start gap-2.5`}
          >
            <div className="mt-0.5 shrink-0">
              {isPerm ? (
                <ShieldAlert className="w-4 h-4 text-amber-400" />
              ) : isErr ? (
                <AlertTriangle className="w-4 h-4 text-rose-400" />
              ) : isOk ? (
                <CheckCircle2 className="w-4 h-4 text-emerald-400" />
              ) : (
                <BellRing className="w-4 h-4 text-indigo-400" />
              )}
            </div>
            <button
              type="button"
              onClick={() => {
                onDismiss(n.id);
                onOpen(n, safeURL);
              }}
              className="flex-1 min-w-0 text-left"
            >
              <div className="text-xs font-semibold text-white truncate">{n.title}</div>
              {n.body && <div className="text-[11px] text-slate-300 mt-0.5 line-clamp-3 break-words">{n.body}</div>}
            </button>
            <button
              type="button"
              onClick={() => onDismiss(n.id)}
              className="p-1 rounded text-slate-400 hover:text-white hover:bg-slate-800 transition shrink-0"
              aria-label="通知を閉じる"
            >
              <X className="w-3.5 h-3.5" />
            </button>
          </div>
        );
      })}
    </div>
  );
}
