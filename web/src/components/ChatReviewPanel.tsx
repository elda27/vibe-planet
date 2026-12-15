import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  AlertTriangle,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  FileDiff,
  GitBranch,
  GitCommit,
  Loader2,
  RefreshCw,
  RotateCcw,
  Settings,
  ShieldAlert,
  X,
} from 'lucide-react';
import {
  GitApplyResult,
  GitBlockedFileNotice,
  GitReviewChangesResult,
  GitReviewFile,
  GitRevertResult,
  UserReviewSettings,
  UserSettingsResponse,
  apiFetch,
} from '../api/client';
import { CodeDiffModal } from './CodeDiffViewer';

interface Props {
  agentId?: string;
  workDir?: string;
  /** Incrementing signal (e.g. when a session finishes) triggers a background refresh. */
  refreshSignal?: number;
  onOpenReviewSettings?: () => void;
}

const STATUS_STYLE: Record<string, { label: string; className: string }> = {
  untracked: { label: 'NEW', className: 'bg-emerald-500/15 text-emerald-300 border-emerald-500/35' },
  added: { label: 'ADD', className: 'bg-emerald-500/15 text-emerald-300 border-emerald-500/35' },
  modified: { label: 'MOD', className: 'bg-amber-500/15 text-amber-300 border-amber-500/35' },
  deleted: { label: 'DEL', className: 'bg-rose-500/15 text-rose-300 border-rose-500/35' },
  renamed: { label: 'REN', className: 'bg-sky-500/15 text-sky-300 border-sky-500/35' },
};

export function ChatReviewPanel({ agentId, workDir, refreshSignal = 0, onOpenReviewSettings }: Props) {
  const [changes, setChanges] = useState<GitReviewChangesResult | null>(null);
  const [loading, setLoading] = useState(false);
  const [expanded, setExpanded] = useState(true);
  const [reviewSettings, setReviewSettings] = useState<UserReviewSettings | null>(null);
  const [busyKey, setBusyKey] = useState<string>('');
  const [confirmRevertAll, setConfirmRevertAll] = useState(false);
  const [diffModalPath, setDiffModalPath] = useState<string | null>(null);

  const [notice, setNotice] = useState<{
    tone: 'success' | 'warning' | 'error';
    message: string;
    blocked?: GitBlockedFileNotice[];
  } | null>(null);

  const canInspect = Boolean(agentId && workDir && workDir.trim().startsWith('/'));

  const loadSettings = useCallback(async () => {
    try {
      const res = await apiFetch<UserSettingsResponse>('/api/v1/settings/user');
      setReviewSettings(res.review);
    } catch {
      // ignore; defaults will apply server-side
    }
  }, []);

  const loadChanges = useCallback(
    async (silent = false) => {
      if (!canInspect || !agentId || !workDir) {
        setChanges(null);
        return;
      }
      if (!silent) setLoading(true);
      try {
        const res = await apiFetch<GitReviewChangesResult>(
          `/api/v1/agents/${encodeURIComponent(agentId)}/git/changes?work_dir=${encodeURIComponent(workDir)}`
        );
        setChanges(res);
      } catch {
        if (!silent) {
          setChanges(null);
        }
      } finally {
        if (!silent) setLoading(false);
      }
    },
    [agentId, workDir, canInspect]
  );

  useEffect(() => {
    setNotice(null);
    setDiffModalPath(null);
    setConfirmRevertAll(false);
    if (!canInspect) {
      setChanges(null);
      return;
    }
    loadSettings();
    loadChanges(false);
  }, [agentId, workDir, canInspect, loadSettings, loadChanges]);

  useEffect(() => {
    if (!canInspect || refreshSignal === 0) return;
    loadChanges(true);
  }, [refreshSignal, canInspect, loadChanges]);

  const files = changes?.files || [];
  const totals = useMemo(() => {
    let adds = 0;
    let dels = 0;
    let blockedCount = 0;
    for (const f of files) {
      adds += f.additions || 0;
      dels += f.deletions || 0;
      if (f.blocked) blockedCount++;
    }
    return { adds, dels, blockedCount };
  }, [files]);

  const autoCommit = Boolean(reviewSettings?.auto_commit_on_apply);

  const runApply = async (paths: string[], key: string) => {
    if (!agentId || !workDir || paths.length === 0) return;
    setBusyKey(key);
    setNotice(null);
    try {
      const res = await apiFetch<GitApplyResult>(
        `/api/v1/agents/${encodeURIComponent(agentId)}/git/apply`,
        {
          method: 'POST',
          body: JSON.stringify({
            work_dir: workDir,
            paths,
          }),
        }
      );
      const blocked = res.blocked_files || [];
      if (res.applied_paths.length === 0 && blocked.length > 0) {
        setNotice({
          tone: 'warning',
          message: `自動フィルタにより ${blocked.length} 件のファイルが除外されたため Apply を中断しました。`,
          blocked,
        });
      } else if (res.committed) {
        setNotice({
          tone: blocked.length > 0 ? 'warning' : 'success',
          message: `${res.applied_paths.length} 件のファイルを Apply & 自動コミットしました (${res.commit_hash || 'HEAD'})`,
          blocked: blocked.length > 0 ? blocked : undefined,
        });
      } else {
        setNotice({
          tone: blocked.length > 0 ? 'warning' : 'success',
          message: `${res.applied_paths.length} 件のファイルを Apply (ステージ) しました`,
          blocked: blocked.length > 0 ? blocked : undefined,
        });
      }
      await loadChanges(true);
    } catch (e: any) {
      setNotice({
        tone: 'error',
        message: e.message || 'Apply に失敗しました',
      });
    } finally {
      setBusyKey('');
    }
  };

  const runRevert = async (paths: string[], key: string) => {
    if (!agentId || !workDir || paths.length === 0) return;
    setBusyKey(key);
    setConfirmRevertAll(false);
    setNotice(null);
    try {
      const res = await apiFetch<GitRevertResult>(
        `/api/v1/agents/${encodeURIComponent(agentId)}/git/revert`,
        {
          method: 'POST',
          body: JSON.stringify({
            work_dir: workDir,
            paths,
          }),
        }
      );
      setNotice({
        tone: 'success',
        message:
          res.reverted_paths.length === 1
            ? `${res.reverted_paths[0]} の変更を Revert しました`
            : `${res.reverted_paths.length} 件の変更を Revert しました`,
      });
      await loadChanges(true);
    } catch (e: any) {
      setNotice({
        tone: 'error',
        message: e.message || 'Revert に失敗しました',
      });
    } finally {
      setBusyKey('');
    }
  };

  if (!canInspect) return null;
  if (!changes?.is_git_repo && !notice) return null;
  if (files.length === 0 && !notice) return null;

  const allPaths = files.map((f) => f.path);

  return (
    <>
      <div
        data-testid="chat-review-panel"
        className="shrink-0 border-t border-slate-800/90 bg-slate-900/75 px-2.5 sm:px-4 py-2"
      >
        <div className="max-w-4xl mx-auto space-y-2">
          {/* Header Row */}
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2 min-w-0">
              <button
                type="button"
                onClick={() => setExpanded((v) => !v)}
                className="inline-flex items-center gap-1.5 text-xs font-semibold text-slate-100 hover:text-white transition"
              >
                {expanded ? (
                  <ChevronDown className="w-3.5 h-3.5 text-slate-400" />
                ) : (
                  <ChevronRight className="w-3.5 h-3.5 text-slate-400" />
                )}
                <FileDiff className="w-3.5 h-3.5 text-indigo-400" />
                <span>編集レビュー</span>
                <span className="px-1.5 py-0.2 rounded-full bg-indigo-500/20 border border-indigo-500/35 text-indigo-200 text-[10px] font-mono">
                  {files.length}
                </span>
              </button>

              {changes?.branch && (
                <span className="hidden sm:inline-flex items-center gap-1 text-[10px] font-mono text-slate-400 px-1.5 py-0.5 rounded bg-slate-950/70 border border-slate-800">
                  <GitBranch className="w-2.5 h-2.5 text-indigo-400" />
                  {changes.branch}
                </span>
              )}

              {files.length > 0 && (
                <span className="text-[11px] font-mono">
                  <span className="text-emerald-400">+{totals.adds}</span>{' '}
                  <span className="text-rose-400">-{totals.dels}</span>
                </span>
              )}

              {totals.blockedCount > 0 && (
                <span
                  className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-amber-500/15 border border-amber-500/35 text-amber-200 text-[10px]"
                  title="新規作成された機密・怪しいファイルは自動フィルタにより Apply から除外されます"
                >
                  <ShieldAlert className="w-3 h-3 text-amber-400" />
                  フィルタ除外 {totals.blockedCount}件
                </span>
              )}

              {onOpenReviewSettings ? (
                <button
                  type="button"
                  onClick={onOpenReviewSettings}
                  className={`hidden md:inline-flex items-center gap-1 px-1.5 py-0.5 rounded border text-[10px] transition ${
                    autoCommit
                      ? 'bg-emerald-500/10 border-emerald-500/35 text-emerald-300 hover:bg-emerald-500/20'
                      : 'bg-slate-950/80 border-slate-800 text-slate-400 hover:text-slate-200'
                  }`}
                  title="自動コミット・自動フィルタのユーザー設定を開く"
                >
                  <GitCommit className="w-2.5 h-2.5" />
                  <span>自動コミット: {autoCommit ? 'ON' : 'OFF'}</span>
                  <Settings className="w-2.5 h-2.5 opacity-75" />
                </button>
              ) : (
                <span
                  className={`hidden md:inline-flex items-center gap-1 px-1.5 py-0.5 rounded border text-[10px] ${
                    autoCommit
                      ? 'bg-emerald-500/10 border-emerald-500/35 text-emerald-300'
                      : 'bg-slate-950/80 border-slate-800 text-slate-400'
                  }`}
                >
                  <GitCommit className="w-2.5 h-2.5" />
                  自動コミット: {autoCommit ? 'ON' : 'OFF'}
                </span>
              )}
            </div>

            {/* Bulk Actions */}
            <div className="flex items-center gap-1.5">
              {files.length > 0 && (
                <>
                  <button
                    type="button"
                    onClick={() => setDiffModalPath(files[0].path)}
                    className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-slate-800 hover:bg-slate-700 border border-slate-700 text-slate-200 text-[11px] font-medium transition"
                  >
                    <FileDiff className="w-3 h-3 text-indigo-300" />
                    <span>Diff</span>
                  </button>
                  <button
                    type="button"
                    disabled={Boolean(busyKey)}
                    onClick={() => runApply(allPaths, '__all_apply__')}
                    className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-emerald-600 hover:bg-emerald-500 disabled:opacity-40 text-white text-[11px] font-medium transition"
                  >
                    {busyKey === '__all_apply__' ? (
                      <Loader2 className="w-3 h-3 animate-spin" />
                    ) : (
                      <CheckCircle2 className="w-3 h-3" />
                    )}
                    <span>Apply All</span>
                  </button>
                  {confirmRevertAll ? (
                    <div className="inline-flex items-center gap-1 bg-rose-950/70 border border-rose-500/40 rounded-md px-1.5 py-0.5 text-[11px]">
                      <span className="text-rose-200">全件元に戻す?</span>
                      <button
                        type="button"
                        disabled={Boolean(busyKey)}
                        onClick={() => runRevert(allPaths, '__all_revert__')}
                        className="px-1.5 py-0.5 rounded bg-rose-600 hover:bg-rose-500 text-white font-medium"
                      >
                        実行
                      </button>
                      <button
                        type="button"
                        onClick={() => setConfirmRevertAll(false)}
                        className="px-1 text-slate-300 hover:text-white"
                      >
                        取消
                      </button>
                    </div>
                  ) : (
                    <button
                      type="button"
                      disabled={Boolean(busyKey)}
                      onClick={() => setConfirmRevertAll(true)}
                      className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-rose-600/15 hover:bg-rose-600/30 border border-rose-500/35 disabled:opacity-40 text-rose-200 text-[11px] font-medium transition"
                    >
                      <RotateCcw className="w-3 h-3" />
                      <span>Revert All</span>
                    </button>
                  )}
                </>
              )}
              <button
                type="button"
                onClick={() => loadChanges(false)}
                disabled={loading}
                className="p-1 rounded-md bg-slate-950 hover:bg-slate-800 border border-slate-800 text-slate-400 hover:text-slate-100 transition"
                title="変更一覧を更新"
              >
                <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin text-indigo-400' : ''}`} />
              </button>
            </div>
          </div>

          {/* Action Feedback Notice */}
          {notice && (
            <div
              className={`px-3 py-2 rounded-lg border text-xs space-y-1 ${
                notice.tone === 'error'
                  ? 'bg-rose-500/10 border-rose-500/35 text-rose-200'
                  : notice.tone === 'warning'
                    ? 'bg-amber-500/10 border-amber-500/35 text-amber-200'
                    : 'bg-emerald-500/10 border-emerald-500/35 text-emerald-200'
              }`}
            >
              <div className="flex items-start justify-between gap-2">
                <div className="flex items-center gap-1.5 min-w-0">
                  {notice.tone === 'warning' || notice.tone === 'error' ? (
                    <AlertTriangle className="w-3.5 h-3.5 shrink-0" />
                  ) : (
                    <CheckCircle2 className="w-3.5 h-3.5 shrink-0" />
                  )}
                  <span className="break-words">{notice.message}</span>
                </div>
                <button
                  type="button"
                  onClick={() => setNotice(null)}
                  className="opacity-70 hover:opacity-100 shrink-0"
                  aria-label="通知を閉じる"
                >
                  <X className="w-3.5 h-3.5" />
                </button>
              </div>
              {notice.blocked && notice.blocked.length > 0 && (
                <ul className="pl-5 list-disc text-[11px] space-y-0.5 text-amber-100/90">
                  {notice.blocked.map((b) => (
                    <li key={b.path}>
                      <span className="font-mono">{b.path}</span> — {b.reason} ({b.rule})
                    </li>
                  ))}
                </ul>
              )}
            </div>
          )}

          {/* File list */}
          {expanded && files.length > 0 && (
            <div className="max-h-40 overflow-y-auto rounded-xl border border-slate-800/90 bg-slate-950/80 divide-y divide-slate-800/70">
              {files.map((file: GitReviewFile) => {
                const st = STATUS_STYLE[file.status] || STATUS_STYLE.modified;
                const rowBusy = busyKey === file.path || busyKey === '__all_apply__' || busyKey === '__all_revert__';
                return (
                  <div
                    key={file.path}
                    data-testid={`review-file-row-${file.path}`}
                    className="px-2.5 py-1.5 flex flex-wrap sm:flex-nowrap items-center justify-between gap-2 text-xs hover:bg-slate-900/60 transition"
                  >
                    <div className="flex items-center gap-2 min-w-0 flex-1">
                      <span
                        className={`text-[9px] font-mono px-1.5 py-0.2 rounded border shrink-0 ${st.className}`}
                      >
                        {st.label}
                      </span>
                      <button
                        type="button"
                        onClick={() => setDiffModalPath(file.path)}
                        className="font-mono text-slate-200 hover:text-indigo-300 truncate text-left"
                        title={file.path}
                      >
                        {file.path}
                      </button>
                      <span className="text-[10px] font-mono shrink-0 text-slate-500">
                        <span className="text-emerald-400">+{file.additions}</span>{' '}
                        <span className="text-rose-400">-{file.deletions}</span>
                      </span>
                      {file.staged && !file.unstaged && (
                        <span className="text-[10px] px-1.5 py-0.2 rounded bg-indigo-500/15 border border-indigo-500/30 text-indigo-300 shrink-0">
                          Applied
                        </span>
                      )}
                      {file.blocked && (
                        <span
                          className="inline-flex items-center gap-1 text-[10px] px-1.5 py-0.2 rounded bg-amber-500/15 border border-amber-500/35 text-amber-200 shrink-0"
                          title={`自動フィルタ除外: ${file.block_reason || ''} (${file.block_rule || ''})`}
                        >
                          <ShieldAlert className="w-2.5 h-2.5 text-amber-400" />
                          <span>除外</span>
                        </span>
                      )}
                    </div>

                    <div className="flex items-center gap-1 shrink-0 ml-auto">
                      <button
                        type="button"
                        onClick={() => setDiffModalPath(file.path)}
                        className="px-2 py-0.5 rounded bg-slate-800 hover:bg-slate-700 border border-slate-700 text-slate-200 text-[11px] transition"
                      >
                        Diff
                      </button>
                      <button
                        type="button"
                        disabled={rowBusy || Boolean(file.blocked)}
                        onClick={() => runApply([file.path], file.path)}
                        title={
                          file.blocked
                            ? `自動フィルタにより除外: ${file.block_reason || file.block_rule}`
                            : autoCommit
                              ? 'Apply して自動コミット'
                              : 'Apply (ステージング)'
                        }
                        className="px-2 py-0.5 rounded bg-emerald-600/85 hover:bg-emerald-500 disabled:opacity-35 text-white text-[11px] font-medium transition"
                      >
                        Apply
                      </button>
                      <button
                        type="button"
                        disabled={rowBusy}
                        onClick={() => runRevert([file.path], file.path)}
                        className="px-2 py-0.5 rounded bg-rose-600/20 hover:bg-rose-600/35 border border-rose-500/35 disabled:opacity-35 text-rose-200 text-[11px] transition"
                      >
                        Revert
                      </button>
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>
      </div>

      {/* Highlighted Diff Modal */}
      {diffModalPath !== null && files.length > 0 && (
        <CodeDiffModal
          files={files}
          initialPath={diffModalPath}
          autoCommit={autoCommit}
          busyPath={busyKey || undefined}
          onApplyFile={(p) => runApply([p], p)}
          onRevertFile={(p) => runRevert([p], p)}
          onClose={() => setDiffModalPath(null)}
        />
      )}
    </>
  );
}
