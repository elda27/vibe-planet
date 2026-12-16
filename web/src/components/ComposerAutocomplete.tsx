import { useEffect, useRef } from 'react';
import {
  Bot,
  FileCode2,
  Folder,
  Loader2,
  RefreshCw,
  Sparkles,
  Terminal,
  Wand2,
} from 'lucide-react';
import { AutocompleteTrigger, ProviderCommand } from '../api/client';
import { ComposerSuggestionItem } from '../utils/composerAutocomplete';
import { providerDisplayName } from '../utils/providerAuth';

interface PopupProps {
  open: boolean;
  trigger: AutocompleteTrigger | null;
  query: string;
  provider: string;
  items: ComposerSuggestionItem[];
  activeIndex: number;
  loading: boolean;
  onActiveIndexChange: (idx: number) => void;
  onSelect: (item: ComposerSuggestionItem) => void;
  onRefresh?: () => void;
}

const KIND_BADGE: Record<ComposerSuggestionItem['kind'], { label: string; className: string }> = {
  command: { label: 'cmd', className: 'bg-indigo-500/15 text-indigo-300 border-indigo-500/30' },
  skill: { label: 'skill', className: 'bg-emerald-500/15 text-emerald-300 border-emerald-500/30' },
  prompt: { label: 'prompt', className: 'bg-violet-500/15 text-violet-300 border-violet-500/30' },
  workflow: { label: 'workflow', className: 'bg-sky-500/15 text-sky-300 border-sky-500/30' },
  agent: { label: 'agent', className: 'bg-amber-500/15 text-amber-300 border-amber-500/30' },
  file: { label: 'file', className: 'bg-slate-800 text-slate-300 border-slate-700' },
  dir: { label: 'dir', className: 'bg-sky-500/15 text-sky-300 border-sky-500/30' },
};

function SuggestionIcon({ kind }: { kind: ComposerSuggestionItem['kind'] }) {
  switch (kind) {
    case 'skill':
      return <Sparkles className="w-3.5 h-3.5 text-emerald-400 shrink-0" />;
    case 'prompt':
    case 'workflow':
      return <Wand2 className="w-3.5 h-3.5 text-violet-400 shrink-0" />;
    case 'agent':
      return <Bot className="w-3.5 h-3.5 text-amber-400 shrink-0" />;
    case 'dir':
      return <Folder className="w-3.5 h-3.5 text-sky-400 shrink-0" />;
    case 'file':
      return <FileCode2 className="w-3.5 h-3.5 text-slate-400 shrink-0" />;
    default:
      return <Terminal className="w-3.5 h-3.5 text-indigo-400 shrink-0" />;
  }
}

export function ComposerAutocompletePopup({
  open,
  trigger,
  query,
  provider,
  items,
  activeIndex,
  loading,
  onActiveIndexChange,
  onSelect,
  onRefresh,
}: PopupProps) {
  const listRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!open || activeIndex < 0) return;
    const container = listRef.current;
    if (!container) return;
    const activeEl = container.querySelector<HTMLElement>(`[data-option-index="${activeIndex}"]`);
    if (activeEl && typeof activeEl.scrollIntoView === 'function') {
      activeEl.scrollIntoView({ block: 'nearest' });
    }
  }, [open, activeIndex]);

  if (!open || !trigger) return null;

  const harnessLabel = providerDisplayName(provider);
  const headerTitle =
    trigger === '/'
      ? `${harnessLabel} コマンド (/)`
      : trigger === '$'
        ? `${harnessLabel} スキル ($)`
        : 'ファイル・メンション (@)';

  return (
    <div className="absolute left-0 right-0 bottom-full mb-1.5 z-40 rounded-xl bg-slate-950/98 border border-slate-700/90 shadow-2xl overflow-hidden backdrop-blur-sm">
      <div className="px-2.5 py-1.5 border-b border-slate-800/90 flex items-center justify-between gap-2 text-[11px] text-slate-400 bg-slate-900/70">
        <div className="flex items-center gap-2 min-w-0">
          <span className="font-medium text-slate-200 truncate">{headerTitle}</span>
          {query && (
            <span className="font-mono text-[10px] px-1.5 py-0.2 rounded bg-slate-800 text-indigo-300 truncate max-w-[140px]">
              {trigger}
              {query}
            </span>
          )}
          {loading && <Loader2 className="w-3 h-3 animate-spin text-indigo-400 shrink-0" />}
        </div>
        <div className="flex items-center gap-2 shrink-0">
          <span className="hidden sm:inline text-[10px] text-slate-500">
            ↑↓ 選択 · Tab/Enter 確定 · Esc 閉じる
          </span>
          {onRefresh && (
            <button
              type="button"
              onMouseDown={(e) => e.preventDefault()}
              onClick={onRefresh}
              className="p-0.5 rounded hover:bg-slate-800 text-slate-400 hover:text-slate-100 transition"
              title="補完候補を再取得"
              aria-label="補完候補を再取得"
            >
              <RefreshCw className={`w-3 h-3 ${loading ? 'animate-spin text-indigo-400' : ''}`} />
            </button>
          )}
        </div>
      </div>

      <div
        ref={listRef}
        role="listbox"
        aria-label="入力補完候補"
        className="max-h-60 overflow-y-auto p-1 space-y-0.5"
      >
        {items.length === 0 ? (
          <div className="px-3 py-3 text-center text-xs text-slate-500">
            {loading
              ? '候補を読み込み中...'
              : trigger === '@'
                ? '一致するファイルまたはメンションが見つかりません'
                : '一致するコマンドが見つかりません'}
          </div>
        ) : (
          items.map((item, idx) => {
            const selected = idx === activeIndex;
            const badge = KIND_BADGE[item.kind] || KIND_BADGE.command;
            return (
              <button
                key={item.id}
                type="button"
                role="option"
                aria-selected={selected}
                data-option-index={idx}
                onMouseEnter={() => onActiveIndexChange(idx)}
                onMouseDown={(e) => {
                  // Keep textarea focus intact while clicking an option
                  e.preventDefault();
                }}
                onClick={() => onSelect(item)}
                className={`w-full text-left px-2.5 py-1.5 rounded-lg flex items-start justify-between gap-2 transition ${
                  selected
                    ? 'bg-indigo-600/25 border border-indigo-500/50 text-white'
                    : 'border border-transparent text-slate-300 hover:bg-slate-900/90'
                }`}
              >
                <div className="flex items-start gap-2 min-w-0 flex-1">
                  <div className="mt-0.5">
                    <SuggestionIcon kind={item.kind} />
                  </div>
                  <div className="min-w-0 flex-1">
                    <div className="flex items-baseline gap-1.5 flex-wrap">
                      <span className="font-mono text-xs font-medium text-slate-100 break-all">
                        {item.label}
                      </span>
                      {item.argumentHint && (
                        <span className="font-mono text-[10px] text-slate-400 truncate max-w-[240px]">
                          {item.argumentHint}
                        </span>
                      )}
                    </div>
                    {item.description && (
                      <div className="text-[11px] text-slate-400 truncate leading-snug mt-0.5">
                        {item.description}
                      </div>
                    )}
                  </div>
                </div>
                <div className="flex items-center gap-1 shrink-0 mt-0.5">
                  {item.scope && item.scope !== 'builtin' && (
                    <span className="text-[9px] px-1 py-0.2 rounded bg-slate-800/90 text-slate-400 border border-slate-700/80 font-mono">
                      {item.scope}
                    </span>
                  )}
                  <span className={`text-[9px] px-1.5 py-0.2 rounded border font-mono ${badge.className}`}>
                    {badge.label}
                  </span>
                </div>
              </button>
            );
          })
        )}
      </div>
    </div>
  );
}

export function ComposerCommandHintBar({ command }: { command: ProviderCommand | null }) {
  if (!command) return null;
  if (!command.argument_hint && !command.description) return null;
  return (
    <div
      data-testid="composer-command-hint"
      className="mx-1 px-2 py-1 rounded-lg bg-indigo-500/10 border border-indigo-500/25 text-[11px] text-indigo-200 flex items-center gap-2 min-w-0"
    >
      <span className="font-mono font-semibold text-indigo-300 shrink-0">
        {command.trigger}
        {command.name}
      </span>
      {command.argument_hint && (
        <span className="font-mono text-[10px] px-1.5 py-0.2 rounded bg-slate-900/90 border border-indigo-500/30 text-indigo-200 shrink-0">
          {command.argument_hint}
        </span>
      )}
      {command.description && (
        <span className="text-slate-300/90 truncate">{command.description}</span>
      )}
    </div>
  );
}
