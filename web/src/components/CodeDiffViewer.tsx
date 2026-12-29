import { useEffect, useMemo, useState } from 'react';
import { createPortal } from 'react-dom';
import {
  Check,
  CheckCircle2,
  Copy,
  FileCode2,
  FileDiff,
  Loader2,
  RotateCcw,
  ShieldAlert,
  X,
} from 'lucide-react';
import { GitReviewFile } from '../api/client';
import { parseAndHighlightDiff } from '../utils/diffHighlight';

export function HighlightedDiffBlock({
  patch,
  filePath,
  isBinary,
  truncated,
  showMeta = false,
  maxHeightClass = 'max-h-[65vh]',
}: {
  patch: string;
  filePath: string;
  isBinary?: boolean;
  truncated?: boolean;
  showMeta?: boolean;
  maxHeightClass?: string;
}) {
  const [copied, setCopied] = useState(false);

  const { language, lines } = useMemo(() => parseAndHighlightDiff(patch, filePath), [patch, filePath]);
  const visibleLines = useMemo(
    () => (showMeta ? lines : lines.filter((l) => l.kind !== 'meta')),
    [lines, showMeta]
  );

  const handleCopy = () => {
    if (!patch) return;
    navigator.clipboard?.writeText(patch).then(() => {
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    });
  };

  if (isBinary) {
    return (
      <div className="px-4 py-6 text-center text-xs text-slate-400 bg-slate-950 font-mono">
        バイナリファイルのためテキスト差分を表示できません。
      </div>
    );
  }

  if (visibleLines.length === 0) {
    return (
      <div className="px-4 py-6 text-center text-xs text-slate-500 bg-slate-950">
        表示できるテキスト差分はありません。
      </div>
    );
  }

  return (
    <div className="bg-slate-950 text-[12px] font-mono">
      <div className="flex items-center justify-between gap-2 px-3 py-1.5 bg-slate-900/90 border-b border-slate-800/90 text-[11px] text-slate-400">
        <div className="flex items-center gap-2 min-w-0">
          <span className="px-1.5 py-0.5 rounded bg-slate-800/90 text-slate-300 border border-slate-700/70 lowercase">
            {language || 'plaintext'}
          </span>
          {truncated && (
            <span className="text-amber-300 text-[10px]">※ 差分が大きいため一部省略されています</span>
          )}
        </div>
        <button
          type="button"
          onClick={handleCopy}
          className="inline-flex items-center gap-1 text-[11px] text-slate-400 hover:text-slate-100 transition shrink-0"
          title="Diff をコピー"
        >
          {copied ? (
            <>
              <Check className="w-3 h-3 text-emerald-400" />
              <span className="text-emerald-300">Copied</span>
            </>
          ) : (
            <>
              <Copy className="w-3 h-3" />
              <span>Copy diff</span>
            </>
          )}
        </button>
      </div>

      <div className={`overflow-auto ${maxHeightClass}`}>
        <table className="w-full border-collapse table-fixed min-w-max">
          <tbody>
            {visibleLines.map((line) => {
              if (line.kind === 'hunk') {
                return (
                  <tr
                    key={line.index}
                    className="bg-indigo-950/45 text-indigo-300 border-y border-indigo-500/20"
                  >
                    <td className="w-11 px-2 py-0.5 text-right text-[10px] text-indigo-400/70 select-none border-r border-slate-800/70">
                      …
                    </td>
                    <td className="w-11 px-2 py-0.5 text-right text-[10px] text-indigo-400/70 select-none border-r border-slate-800/70">
                      …
                    </td>
                    <td className="w-5 px-1 py-0.5 text-center select-none text-indigo-400/80">@</td>
                    <td className="px-2 py-0.5 whitespace-pre text-[11px] font-medium">{line.content}</td>
                  </tr>
                );
              }
              if (line.kind === 'meta') {
                return (
                  <tr key={line.index} className="bg-slate-900/50 text-slate-500">
                    <td className="w-11 px-2 py-0.5 border-r border-slate-800/60" />
                    <td className="w-11 px-2 py-0.5 border-r border-slate-800/60" />
                    <td className="w-5 px-1 py-0.5" />
                    <td className="px-2 py-0.5 whitespace-pre text-[11px]">{line.content}</td>
                  </tr>
                );
              }

              const rowBg =
                line.kind === 'add'
                  ? 'bg-emerald-500/12'
                  : line.kind === 'del'
                    ? 'bg-rose-500/12'
                    : 'bg-transparent hover:bg-slate-900/40';
              const gutterBg =
                line.kind === 'add'
                  ? 'bg-emerald-500/15 text-emerald-300/70 border-l-2 border-l-emerald-500'
                  : line.kind === 'del'
                    ? 'bg-rose-500/15 text-rose-300/70 border-l-2 border-l-rose-500'
                    : 'text-slate-600';
              const signColor =
                line.kind === 'add'
                  ? 'text-emerald-400 font-bold'
                  : line.kind === 'del'
                    ? 'text-rose-400 font-bold'
                    : 'text-slate-600';

              return (
                <tr key={line.index} className={`${rowBg} leading-[1.45]`}>
                  <td
                    className={`w-11 px-2 py-0 text-right text-[10px] select-none border-r border-slate-800/60 align-top ${gutterBg}`}
                  >
                    {line.oldLine ?? ''}
                  </td>
                  <td className="w-11 px-2 py-0 text-right text-[10px] text-slate-500 select-none border-r border-slate-800/60 align-top">
                    {line.newLine ?? ''}
                  </td>
                  <td className={`w-5 px-1 py-0 text-center select-none align-top ${signColor}`}>
                    {line.prefix}
                  </td>
                  <td className="px-2 py-0 whitespace-pre align-top hljs">
                    <span
                      // highlight.js escapes all HTML characters before inserting syntax spans
                      dangerouslySetInnerHTML={{ __html: line.highlightedHtml ?? '' }}
                    />
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </div>
  );
}

const STATUS_BADGE: Record<string, { label: string; className: string }> = {
  untracked: { label: 'NEW', className: 'bg-emerald-500/15 text-emerald-300 border-emerald-500/35' },
  added: { label: 'ADD', className: 'bg-emerald-500/15 text-emerald-300 border-emerald-500/35' },
  modified: { label: 'MOD', className: 'bg-amber-500/15 text-amber-300 border-amber-500/35' },
  deleted: { label: 'DEL', className: 'bg-rose-500/15 text-rose-300 border-rose-500/35' },
  renamed: { label: 'REN', className: 'bg-sky-500/15 text-sky-300 border-sky-500/35' },
};

export function CodeDiffModal({
  files,
  initialPath,
  autoCommit,
  busyPath,
  onApplyFile,
  onRevertFile,
  onClose,
}: {
  files: GitReviewFile[];
  initialPath?: string;
  autoCommit: boolean;
  busyPath?: string;
  onApplyFile: (path: string) => void;
  onRevertFile: (path: string) => void;
  onClose: () => void;
}) {
  const [activePath, setActivePath] = useState<string>(initialPath || files[0]?.path || '');

  useEffect(() => {
    if (initialPath) {
      setActivePath(initialPath);
    }
  }, [initialPath]);

  useEffect(() => {
    if (!files.some((f) => f.path === activePath)) {
      setActivePath(files[0]?.path || '');
    }
  }, [files, activePath]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    const prevOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    window.addEventListener('keydown', onKey);
    return () => {
      document.body.style.overflow = prevOverflow;
      window.removeEventListener('keydown', onKey);
    };
  }, [onClose]);

  const activeFile = files.find((f) => f.path === activePath) || files[0] || null;
  const isBusy = Boolean(busyPath);

  const modalContent = (
    <div
      data-testid="code-diff-modal"
      role="dialog"
      aria-modal="true"
      aria-label="変更内容の Diff レビュー"
      className="fixed inset-0 z-[100] bg-black/80 backdrop-blur-sm flex items-center justify-center p-2 sm:p-5 overscroll-contain"
      onClick={onClose}
      onWheel={(e) => e.stopPropagation()}
    >
      <div
        onClick={(e) => e.stopPropagation()}
        className="w-full max-w-6xl h-[88dvh] bg-slate-950 border border-slate-700/90 rounded-2xl shadow-2xl flex flex-col overflow-hidden"
      >
        {/* Top bar */}
        <div className="px-4 py-3 bg-slate-900 border-b border-slate-800 flex flex-wrap items-center justify-between gap-2 shrink-0">
          <div className="flex items-center gap-2 min-w-0">
            <FileDiff className="w-4 h-4 text-indigo-400 shrink-0" />
            <span className="text-sm font-semibold text-white">変更内容の Diff レビュー</span>
            <span className="text-xs text-slate-400">({files.length} files)</span>
          </div>

          <div className="flex items-center gap-2">
            {activeFile && (
              <>
                <button
                  type="button"
                  disabled={isBusy || Boolean(activeFile.blocked)}
                  onClick={() => onApplyFile(activeFile.path)}
                  title={
                    activeFile.blocked
                      ? `自動フィルタにより除外: ${activeFile.block_reason || activeFile.block_rule}`
                      : autoCommit
                        ? 'Apply して自動コミット'
                        : 'Apply (ステージング)'
                  }
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 disabled:opacity-40 text-white text-xs font-medium transition"
                >
                  {busyPath === activeFile.path ? (
                    <Loader2 className="w-3.5 h-3.5 animate-spin" />
                  ) : (
                    <CheckCircle2 className="w-3.5 h-3.5" />
                  )}
                  <span>{autoCommit ? 'Apply & Commit' : 'Apply'}</span>
                </button>
                <button
                  type="button"
                  disabled={isBusy}
                  onClick={() => onRevertFile(activeFile.path)}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-rose-600/20 hover:bg-rose-600/35 border border-rose-500/40 disabled:opacity-40 text-rose-200 text-xs font-medium transition"
                >
                  <RotateCcw className="w-3.5 h-3.5" />
                  <span>Revert</span>
                </button>
              </>
            )}
            <button
              type="button"
              onClick={onClose}
              aria-label="閉じる"
              className="p-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-slate-300 hover:text-white transition"
            >
              <X className="w-4 h-4" />
            </button>
          </div>
        </div>

        {/* Body: File list sidebar + Highlighted Diff */}
        <div className="flex-1 min-h-0 flex flex-col md:flex-row">
          {files.length > 1 && (
            <aside className="md:w-64 shrink-0 border-b md:border-b-0 md:border-r border-slate-800 bg-slate-900/50 overflow-y-auto max-h-40 md:max-h-none p-2 space-y-1">
              {files.map((f) => {
                const badge = STATUS_BADGE[f.status] || STATUS_BADGE.modified;
                const selected = f.path === activeFile?.path;
                return (
                  <button
                    key={f.path}
                    type="button"
                    onClick={() => setActivePath(f.path)}
                    className={`w-full text-left px-2.5 py-2 rounded-lg border text-xs transition flex flex-col gap-1 ${
                      selected
                        ? 'bg-indigo-600/20 border-indigo-500/50 text-white'
                        : 'bg-transparent border-transparent hover:bg-slate-800/70 text-slate-300'
                    }`}
                  >
                    <div className="flex items-center gap-1.5 min-w-0">
                      <span
                        className={`text-[9px] font-mono px-1 py-0.2 rounded border shrink-0 ${badge.className}`}
                      >
                        {badge.label}
                      </span>
                      <span className="font-mono truncate flex-1" title={f.path}>
                        {f.path}
                      </span>
                      {f.blocked && (
                        <ShieldAlert className="w-3.5 h-3.5 text-amber-400 shrink-0" />
                      )}
                    </div>
                    <div className="flex items-center gap-2 text-[10px] font-mono text-slate-500 pl-0.5">
                      <span className="text-emerald-400">+{f.additions}</span>
                      <span className="text-rose-400">-{f.deletions}</span>
                      {f.staged && <span className="text-indigo-300">staged</span>}
                    </div>
                  </button>
                );
              })}
            </aside>
          )}

          <div className="flex-1 min-w-0 min-h-0 flex flex-col overflow-hidden">
            {activeFile ? (
              <>
                <div className="px-4 py-2 bg-slate-900/70 border-b border-slate-800 flex flex-wrap items-center justify-between gap-2 text-xs shrink-0">
                  <div className="flex items-center gap-2 min-w-0">
                    <FileCode2 className="w-3.5 h-3.5 text-slate-400 shrink-0" />
                    <span className="font-mono text-slate-100 truncate">{activeFile.path}</span>
                    {activeFile.old_path && (
                      <span className="text-slate-500 font-mono text-[11px]">
                        ← {activeFile.old_path}
                      </span>
                    )}
                  </div>
                  <div className="flex items-center gap-2 font-mono text-[11px] shrink-0">
                    <span className="text-emerald-400">+{activeFile.additions}</span>
                    <span className="text-rose-400">-{activeFile.deletions}</span>
                  </div>
                </div>

                {activeFile.blocked && (
                  <div className="px-4 py-2 bg-amber-500/10 border-b border-amber-500/35 text-amber-200 text-xs flex items-center gap-2 shrink-0">
                    <ShieldAlert className="w-4 h-4 text-amber-400 shrink-0" />
                    <span>
                      自動フィルタにより Apply / コミット対象から除外されています：
                      <strong className="ml-1">{activeFile.block_reason || '機密・怪しいファイル'}</strong>
                      {activeFile.block_rule && (
                        <code className="ml-1.5 px-1.5 py-0.5 rounded bg-amber-950/70 border border-amber-500/30 text-[11px]">
                          {activeFile.block_rule}
                        </code>
                      )}
                    </span>
                  </div>
                )}

                <div className="flex-1 min-h-0 overflow-auto">
                  <HighlightedDiffBlock
                    patch={activeFile.patch}
                    filePath={activeFile.path}
                    isBinary={activeFile.is_binary}
                    truncated={activeFile.truncated}
                    maxHeightClass="max-h-none"
                  />
                </div>
              </>
            ) : (
              <div className="flex-1 flex items-center justify-center text-xs text-slate-500">
                変更されたファイルはありません。
              </div>
            )}
          </div>
        </div>
      </div>
    </div>
  );

  return typeof document !== 'undefined' ? createPortal(modalContent, document.body) : modalContent;
}
