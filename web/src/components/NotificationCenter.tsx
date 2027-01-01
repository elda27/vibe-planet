import { useEffect, useRef, useState } from 'react';
import {
  AlertTriangle,
  Bell,
  BellRing,
  CheckCheck,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Settings,
  ShieldAlert,
  Trash2,
  X,
} from 'lucide-react';
import { NotificationRecord } from '../api/client';
import { formatRelativeNotificationTime, sanitizeNotificationURL } from '../utils/notifications';

interface Props {
  notifications: NotificationRecord[];
  unreadCount: number;
  webPushSubscribed: boolean;
  webPushSupported: boolean;
  onSelectNotification: (notif: NotificationRecord, safeURL: string) => void;
  onMarkAllRead: () => void;
  onDeleteNotification: (id: string) => void;
  onClearRead: () => void;
  onOpenSettings: () => void;
}

function NotificationIcon({ kind, severity }: { kind: string; severity: string }) {
  if (kind === 'permission.requested' || severity === 'warning') {
    return (
      <div className="w-7 h-7 rounded-lg bg-amber-500/15 border border-amber-500/35 text-amber-300 flex items-center justify-center shrink-0">
        <ShieldAlert className="w-3.5 h-3.5" />
      </div>
    );
  }
  if (kind === 'session.failed' || severity === 'error') {
    return (
      <div className="w-7 h-7 rounded-lg bg-rose-500/15 border border-rose-500/35 text-rose-300 flex items-center justify-center shrink-0">
        <AlertTriangle className="w-3.5 h-3.5" />
      </div>
    );
  }
  if (kind === 'session.completed' || severity === 'success') {
    return (
      <div className="w-7 h-7 rounded-lg bg-emerald-500/15 border border-emerald-500/35 text-emerald-300 flex items-center justify-center shrink-0">
        <CheckCircle2 className="w-3.5 h-3.5" />
      </div>
    );
  }
  return (
    <div className="w-7 h-7 rounded-lg bg-indigo-500/15 border border-indigo-500/35 text-indigo-300 flex items-center justify-center shrink-0">
      <BellRing className="w-3.5 h-3.5" />
    </div>
  );
}

export function NotificationCenter({
  notifications,
  unreadCount,
  webPushSubscribed,
  webPushSupported,
  onSelectNotification,
  onMarkAllRead,
  onDeleteNotification,
  onClearRead,
  onOpenSettings,
}: Props) {
  const [open, setOpen] = useState(false);
  const [expandedIds, setExpandedIds] = useState<Record<string, boolean>>({});
  const containerRef = useRef<HTMLDivElement>(null);

  const toggleExpanded = (id: string) => {
    setExpandedIds((prev) => ({ ...prev, [id]: !prev[id] }));
  };

  useEffect(() => {
    if (!open) return;
    const handleOutside = (e: MouseEvent) => {
      if (containerRef.current && !containerRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    const handleEsc = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setOpen(false);
    };
    document.addEventListener('mousedown', handleOutside);
    document.addEventListener('keydown', handleEsc);
    return () => {
      document.removeEventListener('mousedown', handleOutside);
      document.removeEventListener('keydown', handleEsc);
    };
  }, [open]);

  const hasReadItems = notifications.some((n) => Boolean(n.read_at));

  return (
    <div ref={containerRef} className="relative">
      <button
        type="button"
        data-testid="notification-bell-button"
        onClick={() => setOpen((v) => !v)}
        className={`relative p-1.5 rounded-lg border transition ${
          open
            ? 'bg-indigo-600 border-indigo-500 text-white'
            : 'bg-slate-900 hover:bg-slate-800 border-slate-800 text-slate-300 hover:text-white'
        }`}
        title={unreadCount > 0 ? `通知 (${unreadCount} 件の未読)` : '通知'}
        aria-label={unreadCount > 0 ? `通知 ${unreadCount} 件の未読` : '通知'}
        aria-expanded={open}
      >
        <Bell className="w-4 h-4" />
        {unreadCount > 0 && (
          <span
            data-testid="notification-unread-badge"
            className="absolute -right-1.5 -top-1.5 min-w-[18px] h-[18px] px-1 rounded-full bg-rose-500 text-white text-[10px] font-bold flex items-center justify-center ring-2 ring-slate-950"
          >
            {unreadCount > 99 ? '99+' : unreadCount}
          </span>
        )}
      </button>

      {open && (
        <div
          data-testid="notification-popover"
          className="fixed sm:absolute right-2 sm:right-0 top-14 sm:top-full sm:mt-2 w-[calc(100vw-1rem)] sm:w-96 max-w-md rounded-xl bg-slate-900 border border-slate-700/90 shadow-2xl shadow-black/60 overflow-hidden z-50"
        >
          <div className="px-3.5 py-2.5 border-b border-slate-800 flex items-center justify-between gap-2 bg-slate-950/60">
            <div className="flex items-center gap-2 min-w-0">
              <Bell className="w-4 h-4 text-indigo-400 shrink-0" />
              <span className="text-xs font-semibold text-white">通知</span>
              {unreadCount > 0 && (
                <span className="text-[10px] px-1.5 py-0.5 rounded-full bg-indigo-500/20 text-indigo-300 font-mono">
                  未読 {unreadCount}
                </span>
              )}
            </div>
            <div className="flex items-center gap-1">
              {unreadCount > 0 && (
                <button
                  type="button"
                  data-testid="notification-mark-all-read"
                  onClick={onMarkAllRead}
                  className="inline-flex items-center gap-1 px-2 py-1 rounded-md text-[11px] text-indigo-300 hover:bg-indigo-500/15 transition"
                  title="すべて既読にする"
                >
                  <CheckCheck className="w-3.5 h-3.5" />
                  <span>すべて既読</span>
                </button>
              )}
              <button
                type="button"
                onClick={() => {
                  setOpen(false);
                  onOpenSettings();
                }}
                className="p-1.5 rounded-md text-slate-400 hover:text-white hover:bg-slate-800 transition"
                title="通知設定を開く"
              >
                <Settings className="w-3.5 h-3.5" />
              </button>
              <button
                type="button"
                onClick={() => setOpen(false)}
                className="p-1.5 rounded-md text-slate-400 hover:text-white hover:bg-slate-800 transition"
                aria-label="通知パネルを閉じる"
              >
                <X className="w-3.5 h-3.5" />
              </button>
            </div>
          </div>

          {webPushSupported && !webPushSubscribed && (
            <div className="px-3.5 py-2 bg-indigo-500/10 border-b border-indigo-500/20 flex items-center justify-between gap-2">
              <span className="text-[11px] text-indigo-200 leading-snug">
                Web Push を有効にするとブラウザを閉じていても通知が届きます
              </span>
              <button
                type="button"
                onClick={() => {
                  setOpen(false);
                  onOpenSettings();
                }}
                className="shrink-0 px-2 py-1 rounded-md bg-indigo-600 hover:bg-indigo-500 text-[11px] font-medium text-white transition"
              >
                設定する
              </button>
            </div>
          )}

          <div className="max-h-[65vh] sm:max-h-96 overflow-y-auto divide-y divide-slate-800/80">
            {notifications.length === 0 ? (
              <div className="py-10 px-4 text-center">
                <Bell className="w-7 h-7 text-slate-700 mx-auto mb-2" />
                <div className="text-xs text-slate-400">通知はまだありません</div>
                <div className="text-[11px] text-slate-500 mt-1">
                  チャットでの応答完了・失敗や承認/回答待ちが発生するとここに届きます（定期実行などの自動セッションは対象外）
                </div>
              </div>
            ) : (
              notifications.map((n) => {
                const isUnread = !n.read_at;
                const safeURL = sanitizeNotificationURL(n.url);
                const isExpanded = Boolean(expandedIds[n.id]);
                const isLongBody = Boolean(n.body && n.body.length > 100);
                const providerMeta =
                  typeof n.metadata?.provider === 'string' ? n.metadata.provider.trim() : '';
                const modelMeta =
                  typeof n.metadata?.model === 'string' ? n.metadata.model.trim() : '';
                return (
                  <div
                    key={n.id}
                    className={`group flex items-start gap-2.5 px-3.5 py-3 transition ${
                      isUnread ? 'bg-indigo-500/[0.06] hover:bg-indigo-500/[0.11]' : 'hover:bg-slate-800/50'
                    }`}
                  >
                    <NotificationIcon kind={n.kind} severity={n.severity} />
                    <div className="flex-1 min-w-0">
                      <button
                        type="button"
                        onClick={() => {
                          setOpen(false);
                          onSelectNotification(n, safeURL);
                        }}
                        className="w-full text-left"
                      >
                        <div className="flex items-center gap-1.5">
                          {isUnread && <span className="w-1.5 h-1.5 rounded-full bg-indigo-400 shrink-0" />}
                          <span className="text-xs font-medium text-slate-100 truncate">{n.title}</span>
                        </div>
                        {n.body && (
                          <p
                            data-testid={`notification-body-${n.id}`}
                            className={`text-[11px] text-slate-300 mt-1 leading-relaxed break-words ${
                              isExpanded ? 'whitespace-pre-wrap' : 'line-clamp-3'
                            }`}
                          >
                            {n.body}
                          </p>
                        )}
                      </button>
                      <div className="flex flex-wrap items-center gap-1.5 mt-1.5">
                        <span className="text-[10px] text-slate-500">
                          {formatRelativeNotificationTime(n.created_at)}
                        </span>
                        {providerMeta && (
                          <span className="text-[10px] px-1.5 py-0.2 rounded bg-slate-800/90 border border-slate-700/70 text-slate-300 font-mono">
                            {providerMeta}
                          </span>
                        )}
                        {modelMeta && (
                          <span className="text-[10px] px-1.5 py-0.2 rounded bg-slate-800/70 border border-slate-700/50 text-slate-400 font-mono truncate max-w-[160px]">
                            {modelMeta}
                          </span>
                        )}
                        {isLongBody && (
                          <button
                            type="button"
                            data-testid={`notification-expand-${n.id}`}
                            onClick={(e) => {
                              e.stopPropagation();
                              toggleExpanded(n.id);
                            }}
                            className="ml-auto inline-flex items-center gap-0.5 text-[10px] text-indigo-400 hover:text-indigo-300 transition"
                          >
                            {isExpanded ? (
                              <>
                                <ChevronUp className="w-3 h-3" />
                                <span>折りたたむ</span>
                              </>
                            ) : (
                              <>
                                <ChevronDown className="w-3 h-3" />
                                <span>全文を表示</span>
                              </>
                            )}
                          </button>
                        )}
                      </div>
                    </div>
                    <button
                      type="button"
                      onClick={(e) => {
                        e.stopPropagation();
                        onDeleteNotification(n.id);
                      }}
                      className="p-1 rounded text-slate-500 hover:text-rose-300 hover:bg-slate-800 opacity-70 sm:opacity-0 group-hover:opacity-100 transition shrink-0"
                      title="通知を削除"
                      aria-label="通知を削除"
                    >
                      <Trash2 className="w-3.5 h-3.5" />
                    </button>
                  </div>
                );
              })
            )}
          </div>

          {hasReadItems && (
            <div className="px-3.5 py-2 border-t border-slate-800 bg-slate-950/60 flex items-center justify-between">
              <button
                type="button"
                onClick={onClearRead}
                className="text-[11px] text-slate-400 hover:text-slate-200 transition"
              >
                既読の通知をクリア
              </button>
              <button
                type="button"
                onClick={() => {
                  setOpen(false);
                  onOpenSettings();
                }}
                className="text-[11px] text-indigo-400 hover:text-indigo-300 transition"
              >
                通知設定 →
              </button>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
