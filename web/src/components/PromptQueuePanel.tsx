import { useState } from 'react';
import {
  AlertTriangle,
  Check,
  Clock,
  KeyRound,
  ListOrdered,
  Loader2,
  LogIn,
  Paperclip,
  Pause,
  Pencil,
  Play,
  Send,
  Trash2,
  WifiOff,
  X,
} from 'lucide-react';
import { QueuedPromptItem, QueueReason, queueReasonLabel } from '../utils/promptQueue';
import { providerDisplayName, supportsProviderLogin } from '../utils/providerAuth';

interface Props {
  items: QueuedPromptItem[];
  otherQueueCount?: number;
  paused: boolean;
  sendingItemId: string | null;
  onTogglePause: () => void;
  onSendNow: (id: string) => void;
  onUpdatePrompt: (id: string, nextPrompt: string) => void;
  onRemove: (id: string) => void;
  onClearAll: () => void;
  onRequestLogin?: (provider: string) => void;
}

function reasonBadgeClass(reason: QueueReason): string {
  switch (reason) {
    case 'auth_required':
      return 'bg-amber-500/20 border-amber-400/40 text-amber-200';
    case 'agent_offline':
      return 'bg-amber-500/15 border-amber-500/35 text-amber-200';
    case 'send_error':
      return 'bg-rose-500/15 border-rose-500/35 text-rose-200';
    case 'busy':
      return 'bg-indigo-500/20 border-indigo-400/40 text-indigo-200';
    default:
      return 'bg-slate-800 border-slate-700 text-slate-300';
  }
}

function ReasonIcon({ reason }: { reason: QueueReason }) {
  switch (reason) {
    case 'auth_required':
      return <KeyRound className="w-3 h-3 text-amber-400 shrink-0" />;
    case 'agent_offline':
      return <WifiOff className="w-3 h-3 text-amber-400 shrink-0" />;
    case 'send_error':
      return <AlertTriangle className="w-3 h-3 text-rose-400 shrink-0" />;
    default:
      return <Clock className="w-3 h-3 text-indigo-400 shrink-0" />;
  }
}

export function PromptQueuePanel({
  items,
  otherQueueCount = 0,
  paused,
  sendingItemId,
  onTogglePause,
  onSendNow,
  onUpdatePrompt,
  onRemove,
  onClearAll,
  onRequestLogin,
}: Props) {
  const [editingId, setEditingId] = useState<string | null>(null);
  const [editDraft, setEditDraft] = useState('');

  if (items.length === 0) {
    if (otherQueueCount <= 0) return null;
    return (
      <div className="px-3 py-1.5 rounded-lg bg-slate-900/80 border border-slate-800 text-[11px] text-slate-400 flex items-center gap-1.5">
        <ListOrdered className="w-3.5 h-3.5 text-amber-400 shrink-0" />
        <span>他の会話に {otherQueueCount}件 の送信待ち指示があります</span>
      </div>
    );
  }

  const authBlockedItem = items.find(
    (it) => it.reason === 'auth_required' && supportsProviderLogin(it.target.provider)
  );

  const startEdit = (item: QueuedPromptItem) => {
    setEditingId(item.id);
    setEditDraft(item.prompt);
  };

  const commitEdit = (item: QueuedPromptItem) => {
    const trimmed = editDraft.trim();
    if (!trimmed && item.attachments.length === 0) return;
    onUpdatePrompt(item.id, trimmed);
    setEditingId(null);
    setEditDraft('');
  };

  const cancelEdit = () => {
    setEditingId(null);
    setEditDraft('');
  };

  return (
    <section
      aria-label="送信キュー"
      className="rounded-xl bg-slate-900/90 border border-amber-500/30 overflow-hidden shadow-sm"
    >
      {/* Header */}
      <div className="px-3 py-2 bg-slate-950/70 border-b border-slate-800/90 flex flex-wrap items-center justify-between gap-2 text-xs">
        <div className="flex items-center gap-2 min-w-0">
          <ListOrdered className="w-3.5 h-3.5 text-amber-400 shrink-0" />
          <span className="font-semibold text-slate-100">送信キュー</span>
          <span className="text-[10px] px-1.5 py-0.5 rounded-full bg-amber-500/20 border border-amber-400/35 text-amber-200 font-medium">
            {items.length}件
          </span>
          {paused && (
            <span className="text-[10px] px-1.5 py-0.5 rounded bg-slate-800 border border-slate-700 text-slate-300">
              一時停止中
            </span>
          )}
          {sendingItemId && (
            <span className="inline-flex items-center gap-1 text-[10px] text-indigo-300">
              <Loader2 className="w-3 h-3 animate-spin" /> 送信中...
            </span>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-1.5 ml-auto">
          {authBlockedItem && onRequestLogin && (
            <button
              type="button"
              onClick={() => onRequestLogin(authBlockedItem.target.provider)}
              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-md bg-indigo-600 hover:bg-indigo-500 text-white text-[11px] font-medium transition"
            >
              <LogIn className="w-3 h-3" />
              {providerDisplayName(authBlockedItem.target.provider)} にログイン
            </button>
          )}
          <button
            type="button"
            onClick={onTogglePause}
            className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-slate-800 hover:bg-slate-700 border border-slate-700 text-slate-200 text-[11px] transition"
            title={paused ? '条件回復時の自動送信を再開' : '自動送信を一時停止'}
          >
            {paused ? (
              <>
                <Play className="w-3 h-3 text-emerald-400" />
                <span>再開</span>
              </>
            ) : (
              <>
                <Pause className="w-3 h-3 text-amber-400" />
                <span>一時停止</span>
              </>
            )}
          </button>
          {items.length > 1 && (
            <button
              type="button"
              onClick={onClearAll}
              disabled={Boolean(sendingItemId)}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-slate-800 hover:bg-rose-600/30 border border-slate-700 hover:border-rose-500/40 disabled:opacity-40 text-slate-300 hover:text-rose-200 text-[11px] transition"
              title="この会話のキューをすべて削除"
            >
              <Trash2 className="w-3 h-3" />
              <span className="hidden sm:inline">すべて削除</span>
            </button>
          )}
        </div>
      </div>

      {/* Queue Items */}
      <ul className="divide-y divide-slate-800/80 max-h-48 overflow-y-auto">
        {items.map((item, idx) => {
          const isEditing = editingId === item.id;
          const isSending = sendingItemId === item.id;
          const detailText = item.lastError || item.reasonDetail;

          return (
            <li key={item.id} className="px-3 py-2 flex flex-col gap-1.5 hover:bg-slate-950/35">
              <div className="flex items-start justify-between gap-2">
                <div className="min-w-0 flex-1 space-y-1">
                  <div className="flex flex-wrap items-center gap-1.5 text-[10px]">
                    <span className="font-mono text-slate-500">#{idx + 1}</span>
                    <span
                      className={`inline-flex items-center gap-1 px-1.5 py-0.2 rounded border ${reasonBadgeClass(
                        item.reason
                      )}`}
                    >
                      <ReasonIcon reason={item.reason} />
                      {queueReasonLabel(item.reason)}
                    </span>
                    {item.attachments.length > 0 && (
                      <span className="inline-flex items-center gap-0.5 px-1.5 py-0.2 rounded bg-slate-800 border border-slate-700 text-slate-300">
                        <Paperclip className="w-2.5 h-2.5" />
                        {item.attachments.length}
                      </span>
                    )}
                    {item.attachmentsDroppedOnReload && (
                      <span className="text-amber-300/80">
                        (再読込により添付ファイルは除外されました)
                      </span>
                    )}
                  </div>

                  {isEditing ? (
                    <div className="space-y-1.5 pt-0.5">
                      <textarea
                        aria-label="キュー指示を編集"
                        rows={2}
                        value={editDraft}
                        onChange={(e) => setEditDraft(e.target.value)}
                        onKeyDown={(e) => {
                          if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
                            e.preventDefault();
                            commitEdit(item);
                          } else if (e.key === 'Escape') {
                            e.preventDefault();
                            cancelEdit();
                          }
                        }}
                        className="w-full bg-slate-950 border border-indigo-500/70 rounded-lg px-2.5 py-1.5 text-xs text-slate-100 focus:outline-none resize-none"
                      />
                      <div className="flex items-center gap-1.5">
                        <button
                          type="button"
                          onClick={() => commitEdit(item)}
                          disabled={!editDraft.trim() && item.attachments.length === 0}
                          className="inline-flex items-center gap-1 px-2.5 py-1 rounded-md bg-indigo-600 hover:bg-indigo-500 disabled:opacity-40 text-white text-[11px] font-medium"
                        >
                          <Check className="w-3 h-3" /> 保存
                        </button>
                        <button
                          type="button"
                          onClick={cancelEdit}
                          className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-slate-800 hover:bg-slate-700 text-slate-300 text-[11px]"
                        >
                          キャンセル
                        </button>
                      </div>
                    </div>
                  ) : (
                    <div className="text-xs text-slate-100 whitespace-pre-wrap break-words line-clamp-3 leading-relaxed">
                      {item.prompt || '(添付ファイルのみ)'}
                    </div>
                  )}

                  {detailText && !isEditing && (
                    <div className="text-[10px] text-slate-400 truncate" title={detailText}>
                      {detailText}
                    </div>
                  )}
                </div>

                {!isEditing && (
                  <div className="flex items-center gap-1 shrink-0 pt-0.5">
                    <button
                      type="button"
                      onClick={() => onSendNow(item.id)}
                      disabled={Boolean(sendingItemId)}
                      className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-indigo-600/85 hover:bg-indigo-500 disabled:opacity-40 text-white text-[11px] font-medium transition"
                      title="この指示を今すぐ送信"
                    >
                      {isSending ? (
                        <Loader2 className="w-3 h-3 animate-spin" />
                      ) : (
                        <Send className="w-3 h-3" />
                      )}
                      <span className="hidden sm:inline">今すぐ送信</span>
                    </button>
                    <button
                      type="button"
                      aria-label="編集"
                      onClick={() => startEdit(item)}
                      disabled={isSending}
                      className="p-1.5 rounded-md bg-slate-800/90 hover:bg-slate-700 disabled:opacity-40 text-slate-300 hover:text-white transition"
                      title="編集"
                    >
                      <Pencil className="w-3 h-3" />
                    </button>
                    <button
                      type="button"
                      aria-label="削除"
                      onClick={() => onRemove(item.id)}
                      disabled={isSending}
                      className="p-1.5 rounded-md bg-slate-800/90 hover:bg-rose-600/40 disabled:opacity-40 text-slate-400 hover:text-rose-200 transition"
                      title="削除"
                    >
                      <X className="w-3 h-3" />
                    </button>
                  </div>
                )}
              </div>
            </li>
          );
        })}
      </ul>

      {otherQueueCount > 0 && (
        <div className="px-3 py-1 bg-slate-950/50 border-t border-slate-800/80 text-[10px] text-slate-400">
          他の会話にも {otherQueueCount}件 の送信待ち指示があります
        </div>
      )}
    </section>
  );
}
