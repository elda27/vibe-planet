import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  AlertTriangle,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  ExternalLink,
  FolderGit2,
  GitBranch,
  GitCommit,
  GitMerge,
  GitPullRequest,
  Loader2,
  Plus,
  RefreshCw,
  Settings,
  Terminal as TerminalIcon,
  Trash2,
  Upload,
  X,
} from 'lucide-react';
import {
  GitWorktreeCompareResult,
  GitWorktreeCreateResult,
  GitWorktreeInfo,
  GitWorktreeListResult,
  GitWorktreeMergeResult,
  GitWorktreePRResult,
  GitWorktreePushResult,
  GitWorktreeRemoveResult,
  UserSettingsResponse,
  UserWorktreeSettings,
  WorktreeLocationMode,
  apiFetch,
} from '../api/client';
import { HighlightedDiffBlock } from './CodeDiffViewer';

export type WorktreeModalTab = 'compare' | 'merge' | 'pr' | 'manage';

interface Props {
  open: boolean;
  onClose: () => void;
  agentId: string;
  workDir: string;
  initialTab?: WorktreeModalTab;
  defaultTitle?: string;
  onWorktreeChanged?: () => void;
  onSelectWorktree?: (wt: GitWorktreeInfo) => void;
  onOpenWorktreeSettings?: () => void;
  onOpenShell?: (wt: { path: string; branch?: string; is_main?: boolean }) => void;
}

const LOCATION_MODE_LABELS: Record<WorktreeLocationMode, string> = {
  agent_default: 'エージェント既定',
  managed: 'エージェント管理 (~/.vibe-planet/worktrees)',
  repo_dotdir: 'リポジトリ内 (.worktrees/)',
  sibling: '隣接ディレクトリ (<repo>-worktrees/)',
  custom: 'カスタムディレクトリ',
};

function isSafeExternalHTTPSURL(raw: string | undefined): boolean {
  if (!raw) return false;
  try {
    const u = new URL(raw);
    return u.protocol === 'https:';
  } catch {
    return false;
  }
}

export function WorktreeActionModal({
  open,
  onClose,
  agentId,
  workDir,
  initialTab = 'compare',
  defaultTitle = '',
  onWorktreeChanged,
  onSelectWorktree,
  onOpenWorktreeSettings,
  onOpenShell,
}: Props) {
  const [tab, setTab] = useState<WorktreeModalTab>(initialTab);
  const [listData, setListData] = useState<GitWorktreeListResult | null>(null);
  const [userSettings, setUserSettings] = useState<UserWorktreeSettings | null>(null);
  const [compareData, setCompareData] = useState<GitWorktreeCompareResult | null>(null);
  const [loading, setLoading] = useState(false);
  const [compareLoading, setCompareLoading] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');

  // Shared branch selector
  const [baseBranch, setBaseBranch] = useState('');
  const [expandedFiles, setExpandedFiles] = useState<Record<string, boolean>>({});

  // Merge state
  const [mergeStrategy, setMergeStrategy] = useState<'merge' | 'squash' | 'rebase'>('merge');
  const [mergeMessage, setMergeMessage] = useState('');
  const [removeAfterMerge, setRemoveAfterMerge] = useState(true);
  const [deleteBranchAfterMerge, setDeleteBranchAfterMerge] = useState(true);
  const [mergeBusy, setMergeBusy] = useState(false);
  const [mergeResult, setMergeResult] = useState<GitWorktreeMergeResult | null>(null);
  const [conflictFiles, setConflictFiles] = useState<string[]>([]);

  // Push & PR state
  const [pushBusy, setPushBusy] = useState(false);
  const [pushResult, setPushResult] = useState<GitWorktreePushResult | null>(null);
  const [prTitle, setPrTitle] = useState('');
  const [prBody, setPrBody] = useState('');
  const [prDraft, setPrDraft] = useState(false);
  const [prPushFirst, setPrPushFirst] = useState(true);
  const [prGithubToken, setPrGithubToken] = useState('');
  const [prBusy, setPrBusy] = useState(false);
  const [prResult, setPrResult] = useState<GitWorktreePRResult | null>(null);

  // Manage (Create / Remove) state
  const [newBranch, setNewBranch] = useState('');
  const [newBaseBranch, setNewBaseBranch] = useState('');
  const [newLocationMode, setNewLocationMode] = useState<WorktreeLocationMode>('agent_default');
  const [newCustomDir, setNewCustomDir] = useState('');
  const [createBusy, setCreateBusy] = useState(false);
  const [removeBusyPath, setRemoveBusyPath] = useState('');
  const [removeDeleteBranch, setRemoveDeleteBranch] = useState(false);
  const [removeForce, setRemoveForce] = useState(false);

  useEffect(() => {
    if (open) {
      setTab(initialTab);
      setError('');
      setNotice('');
      setConflictFiles([]);
      setMergeResult(null);
      setPrResult(null);
      setPushResult(null);
    }
  }, [open, initialTab, workDir]);

  const currentWorktree = useMemo(() => {
    if (!listData?.worktrees?.length) return null;
    return listData.worktrees.find((w) => w.is_current) || listData.worktrees[0] || null;
  }, [listData]);

  const loadCompare = useCallback(
    async (targetBase: string) => {
      if (!agentId || !workDir) return;
      setCompareLoading(true);
      try {
        const qs = new URLSearchParams({ work_dir: workDir });
        if (targetBase) qs.set('base_branch', targetBase);
        const res = await apiFetch<GitWorktreeCompareResult>(
          `/api/v1/agents/${encodeURIComponent(agentId)}/git/worktrees/compare?${qs.toString()}`
        );
        setCompareData(res);
        setPrTitle((prev) => {
          if (prev.trim()) return prev;
          if (defaultTitle.trim()) return defaultTitle.trim();
          if (res.commits?.length === 1) return res.commits[0].message;
          return res.branch ? `${res.branch}` : '';
        });
        setPrBody((prev) => {
          if (prev.trim()) return prev;
          if (!res.commits?.length) return '';
          const lines = ['## Summary', ...res.commits.map((c) => `- ${c.message} (\`${c.hash}\`)`)];
          return lines.join('\n');
        });
      } catch (e: any) {
        setError(e.message || '差分比較の読み込みに失敗しました');
      } finally {
        setCompareLoading(false);
      }
    },
    [agentId, workDir, defaultTitle]
  );

  const loadAll = useCallback(async () => {
    if (!open || !agentId || !workDir) return;
    setLoading(true);
    setError('');
    try {
      const qs = new URLSearchParams({ work_dir: workDir });
      const [wtRes, settingsRes] = await Promise.all([
        apiFetch<GitWorktreeListResult>(
          `/api/v1/agents/${encodeURIComponent(agentId)}/git/worktrees?${qs.toString()}`
        ),
        apiFetch<UserSettingsResponse>('/api/v1/settings/user').catch(() => null),
      ]);
      setListData(wtRes);
      if (settingsRes?.worktree) {
        setUserSettings(settingsRes.worktree);
        setMergeStrategy(settingsRes.worktree.default_merge_strategy || 'merge');
        setRemoveDeleteBranch(Boolean(settingsRes.worktree.auto_delete_branch_on_remove));
        setNewLocationMode(settingsRes.worktree.location_mode || 'agent_default');
        setNewCustomDir(settingsRes.worktree.custom_base_dir || '');
      }
      const defBase = wtRes.default_branch || 'main';
      setBaseBranch((prev) => prev || defBase);
      setNewBaseBranch((prev) => prev || defBase);
      if (wtRes.is_git_repo) {
        await loadCompare(baseBranch || defBase);
      }
    } catch (e: any) {
      setError(e.message || 'Worktree 情報の取得に失敗しました');
    } finally {
      setLoading(false);
    }
  }, [open, agentId, workDir, baseBranch, loadCompare]);

  useEffect(() => {
    if (open) {
      void loadAll();
    }
  }, [open, agentId, workDir]);

  if (!open) return null;

  const branches = listData?.branches || [];
  const effectiveBase = baseBranch || listData?.default_branch || 'main';
  const currentBranch = compareData?.branch || currentWorktree?.branch || '';
  const isMainWorktree = Boolean(currentWorktree?.is_main);

  const handleBaseChange = (nextBase: string) => {
    setBaseBranch(nextBase);
    void loadCompare(nextBase);
  };

  const handleMerge = async (e: React.FormEvent) => {
    e.preventDefault();
    setMergeBusy(true);
    setError('');
    setNotice('');
    setConflictFiles([]);
    setMergeResult(null);
    try {
      const res = await fetch(`/api/v1/agents/${encodeURIComponent(agentId)}/git/worktrees/merge`, {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          work_dir: workDir,
          target_branch: effectiveBase,
          strategy: mergeStrategy,
          commit_message: mergeMessage.trim(),
          remove_after: !isMainWorktree && removeAfterMerge,
          delete_branch_after: !isMainWorktree && deleteBranchAfterMerge,
        }),
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        if (Array.isArray(data.conflict_files) && data.conflict_files.length > 0) {
          setConflictFiles(data.conflict_files);
        }
        throw new Error(data.error || `HTTP ${res.status}`);
      }
      setMergeResult(data as GitWorktreeMergeResult);
      setNotice(
        `${data.source_branch} を ${data.target_branch} へマージしました (${data.commit_hash || data.strategy})。`
      );
      onWorktreeChanged?.();
      if (!data.removed_worktree) {
        void loadAll();
      }
    } catch (err: any) {
      setError(err.message || 'マージに失敗しました');
    } finally {
      setMergeBusy(false);
    }
  };

  const handlePush = async () => {
    setPushBusy(true);
    setError('');
    setNotice('');
    try {
      const res = await apiFetch<GitWorktreePushResult>(
        `/api/v1/agents/${encodeURIComponent(agentId)}/git/worktrees/push`,
        {
          method: 'POST',
          body: JSON.stringify({
            work_dir: workDir,
            remote: 'origin',
            set_upstream: true,
          }),
        }
      );
      setPushResult(res);
      setNotice(`${res.remote}/${res.branch} へ Push しました。`);
    } catch (err: any) {
      setError(err.message || 'Push に失敗しました');
    } finally {
      setPushBusy(false);
    }
  };

  const handleCreatePR = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!prTitle.trim()) {
      setError('PR タイトルを入力してください。');
      return;
    }
    setPrBusy(true);
    setError('');
    setNotice('');
    setPrResult(null);
    try {
      const res = await apiFetch<GitWorktreePRResult>(
        `/api/v1/agents/${encodeURIComponent(agentId)}/git/worktrees/pr`,
        {
          method: 'POST',
          body: JSON.stringify({
            work_dir: workDir,
            base_branch: effectiveBase,
            title: prTitle.trim(),
            body: prBody,
            draft: prDraft,
            push_first: prPushFirst,
            github_token: prGithubToken.trim() || undefined,
          }),
        }
      );
      setPrResult(res);
      setPrGithubToken('');
      setNotice(`Pull Request${res.number ? ` #${res.number}` : ''} を作成しました。`);
    } catch (err: any) {
      setError(err.message || 'PR 作成に失敗しました');
    } finally {
      setPrBusy(false);
    }
  };

  const handleCreateWorktree = async (e: React.FormEvent) => {
    e.preventDefault();
    setCreateBusy(true);
    setError('');
    setNotice('');
    try {
      const res = await apiFetch<GitWorktreeCreateResult>(
        `/api/v1/agents/${encodeURIComponent(agentId)}/git/worktrees`,
        {
          method: 'POST',
          body: JSON.stringify({
            repo_path: listData?.repo_root || workDir,
            branch: newBranch.trim(),
            base_branch: newBaseBranch || effectiveBase,
            location_mode: newLocationMode,
            custom_base_dir: newLocationMode === 'custom' ? newCustomDir.trim() : '',
          }),
        }
      );
      setNewBranch('');
      setNotice(`Worktree を作成しました: ${res.worktree.branch} (${res.worktree.path})`);
      onWorktreeChanged?.();
      await loadAll();
    } catch (err: any) {
      setError(err.message || 'Worktree 作成に失敗しました');
    } finally {
      setCreateBusy(false);
    }
  };

  const handleRemoveWorktree = async (wt: GitWorktreeInfo) => {
    setRemoveBusyPath(wt.path);
    setError('');
    setNotice('');
    try {
      const res = await apiFetch<GitWorktreeRemoveResult>(
        `/api/v1/agents/${encodeURIComponent(agentId)}/git/worktrees`,
        {
          method: 'DELETE',
          body: JSON.stringify({
            repo_path: listData?.repo_root || workDir,
            worktree_path: wt.path,
            force: removeForce,
            delete_branch: removeDeleteBranch,
            prune: true,
          }),
        }
      );
      setNotice(
        `Worktree を削除しました${res.deleted_branch ? `（ブランチ ${res.deleted_branch} も削除）` : ''}。`
      );
      onWorktreeChanged?.();
      await loadAll();
    } catch (err: any) {
      setError(err.message || 'Worktree の削除に失敗しました');
    } finally {
      setRemoveBusyPath('');
    }
  };

  return (
    <div
      data-testid="worktree-action-modal"
      className="fixed inset-0 z-50 bg-black/75 backdrop-blur-sm flex items-center justify-center p-2 sm:p-4"
      onClick={onClose}
    >
      <div
        onClick={(e) => e.stopPropagation()}
        className="w-full max-w-4xl max-h-[90vh] bg-slate-900 border border-slate-700/90 rounded-2xl shadow-2xl flex flex-col overflow-hidden"
      >
        {/* Header */}
        <div className="px-4 py-3 border-b border-slate-800 flex items-center justify-between gap-2 bg-slate-950/70">
          <div className="min-w-0 flex items-center gap-2.5">
            <div className="w-8 h-8 rounded-lg bg-indigo-500/15 border border-indigo-500/40 flex items-center justify-center text-indigo-300 shrink-0">
              <GitBranch className="w-4 h-4" />
            </div>
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-1.5">
                <h3 className="text-sm font-semibold text-white">Git Worktree アクション</h3>
                {currentBranch && (
                  <span className="px-1.5 py-0.5 rounded bg-indigo-500/20 border border-indigo-500/40 text-indigo-200 font-mono text-[11px]">
                    {currentBranch}
                  </span>
                )}
                {isMainWorktree ? (
                  <span className="px-1.5 py-0.5 rounded bg-slate-800 text-slate-300 text-[10px]">MAIN</span>
                ) : (
                  <span className="px-1.5 py-0.5 rounded bg-emerald-500/15 border border-emerald-500/35 text-emerald-300 text-[10px]">
                    WORKTREE
                  </span>
                )}
                {compareData && (
                  <span className="text-[11px] font-mono text-slate-400">
                    ↑{compareData.ahead} ↓{compareData.behind}
                  </span>
                )}
              </div>
              <div className="text-[11px] font-mono text-slate-500 truncate" title={workDir}>
                {workDir}
              </div>
            </div>
          </div>

          <div className="flex items-center gap-1.5 shrink-0">
            {onOpenShell && workDir && (
              <button
                type="button"
                data-testid="wt-modal-open-shell"
                onClick={() => {
                  onOpenShell({
                    path: workDir,
                    branch: currentBranch || undefined,
                    is_main: isMainWorktree,
                  });
                  onClose();
                }}
                className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-slate-900 hover:bg-indigo-600/25 border border-slate-700 hover:border-indigo-500/60 text-slate-200 hover:text-white text-xs transition"
                title={`このディレクトリで Shell を開く (${workDir})`}
              >
                <TerminalIcon className="w-3.5 h-3.5 text-indigo-400" />
                <span className="hidden sm:inline">Shell</span>
              </button>
            )}
            {onOpenWorktreeSettings && (
              <button
                type="button"
                onClick={() => {
                  onClose();
                  onOpenWorktreeSettings();
                }}
                className="p-1.5 rounded-lg text-slate-400 hover:text-white hover:bg-slate-800 transition"
                title="Worktree 作成先・既定設定"
              >
                <Settings className="w-4 h-4" />
              </button>
            )}
            <button
              type="button"
              onClick={() => void loadAll()}
              disabled={loading}
              className="p-1.5 rounded-lg text-slate-400 hover:text-white hover:bg-slate-800 transition"
              title="更新"
            >
              <RefreshCw className={`w-4 h-4 ${loading ? 'animate-spin' : ''}`} />
            </button>
            <button
              type="button"
              onClick={onClose}
              aria-label="閉じる"
              className="p-1.5 rounded-lg text-slate-400 hover:text-white hover:bg-slate-800 transition"
            >
              <X className="w-4 h-4" />
            </button>
          </div>
        </div>

        {/* Tabs */}
        <div className="px-4 pt-2 border-b border-slate-800 flex items-center gap-1 overflow-x-auto bg-slate-950/40 shrink-0">
          {[
            { id: 'compare' as const, label: 'ベース比較', icon: GitCommit },
            { id: 'merge' as const, label: 'ローカルマージ', icon: GitMerge },
            { id: 'pr' as const, label: 'Push / PR 作成', icon: GitPullRequest },
            {
              id: 'manage' as const,
              label: `Worktree 管理 (${listData?.worktrees?.length || 0})`,
              icon: FolderGit2,
            },
          ].map((item) => {
            const Icon = item.icon;
            const active = tab === item.id;
            return (
              <button
                key={item.id}
                type="button"
                data-testid={`wt-tab-${item.id}`}
                onClick={() => setTab(item.id)}
                className={`inline-flex items-center gap-1.5 px-3 py-2 text-xs font-medium border-b-2 transition shrink-0 ${
                  active
                    ? 'border-indigo-500 text-indigo-200'
                    : 'border-transparent text-slate-400 hover:text-slate-200'
                }`}
              >
                <Icon className="w-3.5 h-3.5" />
                {item.label}
              </button>
            );
          })}
        </div>

        {/* Body */}
        <div className="flex-1 overflow-y-auto p-4 space-y-4">
          {error && (
            <div
              data-testid="worktree-modal-error"
              className="p-3 rounded-xl bg-rose-500/10 border border-rose-500/35 text-rose-200 text-xs flex items-start gap-2"
            >
              <AlertTriangle className="w-4 h-4 shrink-0 text-rose-400 mt-0.5" />
              <div className="space-y-1">
                <div>{error}</div>
                {conflictFiles.length > 0 && (
                  <div className="text-[11px] font-mono text-rose-300">
                    コンフリクトファイル（安全にロールバック済み）: {conflictFiles.join(', ')}
                  </div>
                )}
              </div>
            </div>
          )}

          {notice && (
            <div
              data-testid="worktree-modal-notice"
              className="p-3 rounded-xl bg-emerald-500/10 border border-emerald-500/35 text-emerald-200 text-xs flex items-center gap-2"
            >
              <CheckCircle2 className="w-4 h-4 shrink-0 text-emerald-400" />
              <span>{notice}</span>
            </div>
          )}

          {loading && !listData ? (
            <div className="py-12 flex items-center justify-center gap-2 text-xs text-slate-400">
              <Loader2 className="w-4 h-4 animate-spin text-indigo-400" />
              Git Worktree 情報を読み込み中...
            </div>
          ) : listData && !listData.is_git_repo ? (
            <div className="py-10 text-center text-xs text-slate-400">
              指定ディレクトリは Git リポジトリではありません。
            </div>
          ) : (
            <>
              {/* TAB 1: COMPARE */}
              {tab === 'compare' && (
                <div className="space-y-4" data-testid="wt-panel-compare">
                  <div className="flex flex-wrap items-center justify-between gap-2 bg-slate-950/60 border border-slate-800 rounded-xl p-3">
                    <div className="flex items-center gap-2 text-xs">
                      <span className="text-slate-400">比較先ベースブランチ:</span>
                      <select
                        aria-label="比較先ベースブランチ"
                        value={effectiveBase}
                        onChange={(e) => handleBaseChange(e.target.value)}
                        className="bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1 text-xs font-mono text-slate-200"
                      >
                        {(branches.length > 0 ? branches : [effectiveBase]).map((b) => (
                          <option key={b} value={b}>
                            {b}
                          </option>
                        ))}
                      </select>
                    </div>
                    {compareData && (
                      <div className="flex items-center gap-3 text-xs">
                        <span className="text-emerald-300 font-mono">{compareData.ahead} commits ahead</span>
                        <span className="text-amber-300 font-mono">{compareData.behind} behind</span>
                        {compareData.dirty && (
                          <span className="px-2 py-0.5 rounded bg-amber-500/15 border border-amber-500/35 text-amber-200 text-[11px]">
                            未コミット変更あり
                          </span>
                        )}
                      </div>
                    )}
                  </div>

                  {compareLoading ? (
                    <div className="py-8 flex items-center justify-center gap-2 text-xs text-slate-400">
                      <Loader2 className="w-4 h-4 animate-spin text-indigo-400" />
                      差分を計算中...
                    </div>
                  ) : compareData ? (
                    <>
                      {/* Commits */}
                      <div className="space-y-2">
                        <h4 className="text-xs font-semibold text-slate-300">
                          コミット履歴 ({compareData.commits.length})
                        </h4>
                        {compareData.commits.length === 0 ? (
                          <div className="text-xs text-slate-500 bg-slate-950/50 border border-slate-800/80 rounded-xl p-3">
                            {effectiveBase} より先行するコミットはありません。
                          </div>
                        ) : (
                          <div className="divide-y divide-slate-800/80 bg-slate-950/50 border border-slate-800 rounded-xl overflow-hidden">
                            {compareData.commits.map((c) => (
                              <div key={c.hash} className="px-3 py-2 flex items-center justify-between gap-2 text-xs">
                                <div className="min-w-0 flex items-center gap-2">
                                  <span className="font-mono text-indigo-300 shrink-0">{c.hash}</span>
                                  <span className="text-slate-200 truncate">{c.message}</span>
                                </div>
                                <span className="text-[11px] text-slate-500 shrink-0">
                                  {c.author} · {c.date}
                                </span>
                              </div>
                            ))}
                          </div>
                        )}
                      </div>

                      {/* Diff files */}
                      <div className="space-y-2">
                        <h4 className="text-xs font-semibold text-slate-300">
                          変更ファイル ({compareData.files.length})
                        </h4>
                        {compareData.files.length === 0 ? (
                          <div className="text-xs text-slate-500 bg-slate-950/50 border border-slate-800/80 rounded-xl p-3">
                            差分はありません。
                          </div>
                        ) : (
                          <div className="space-y-2">
                            {compareData.files.map((f) => {
                              const isOpen = expandedFiles[f.path] ?? compareData.files.length <= 3;
                              return (
                                <div
                                  key={f.path}
                                  className="border border-slate-800 rounded-xl overflow-hidden bg-slate-950/50"
                                >
                                  <button
                                    type="button"
                                    onClick={() =>
                                      setExpandedFiles((prev) => ({ ...prev, [f.path]: !isOpen }))
                                    }
                                    className="w-full px-3 py-2 flex items-center justify-between gap-2 hover:bg-slate-900/70 text-left text-xs"
                                  >
                                    <span className="flex items-center gap-1.5 font-mono text-slate-200 truncate">
                                      {isOpen ? (
                                        <ChevronDown className="w-3.5 h-3.5 text-slate-400 shrink-0" />
                                      ) : (
                                        <ChevronRight className="w-3.5 h-3.5 text-slate-400 shrink-0" />
                                      )}
                                      {f.path}
                                    </span>
                                    <span className="font-mono text-[11px] shrink-0">
                                      <span className="text-emerald-400">+{f.additions}</span>{' '}
                                      <span className="text-rose-400">-{f.deletions}</span>
                                    </span>
                                  </button>
                                  {isOpen && (
                                    <div className="border-t border-slate-800">
                                      <HighlightedDiffBlock
                                        patch={f.patch}
                                        filePath={f.path}
                                        maxHeightClass="max-h-72"
                                      />
                                    </div>
                                  )}
                                </div>
                              );
                            })}
                          </div>
                        )}
                      </div>
                    </>
                  ) : null}
                </div>
              )}

              {/* TAB 2: LOCAL MERGE */}
              {tab === 'merge' && (
                <form onSubmit={handleMerge} className="space-y-4" data-testid="wt-panel-merge">
                  {compareData?.dirty && (
                    <div className="p-3 rounded-xl bg-amber-500/10 border border-amber-500/35 text-amber-200 text-xs flex items-start gap-2">
                      <AlertTriangle className="w-4 h-4 shrink-0 text-amber-400 mt-0.5" />
                      <span>
                        未コミットの変更があります。先に変更をコミット（Apply）してからローカルマージを実行してください。
                      </span>
                    </div>
                  )}

                  <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                    <div>
                      <label className="block text-xs text-slate-400 mb-1">マージ元ブランチ</label>
                      <div className="px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-xs font-mono text-indigo-300">
                        {currentBranch || '(detached)'}
                      </div>
                    </div>
                    <div>
                      <label className="block text-xs text-slate-400 mb-1">マージ先ブランチ</label>
                      <select
                        aria-label="マージ先ブランチ"
                        value={effectiveBase}
                        onChange={(e) => setBaseBranch(e.target.value)}
                        className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs font-mono text-slate-200"
                      >
                        {(branches.length > 0 ? branches : [effectiveBase]).map((b) => (
                          <option key={b} value={b}>
                            {b}
                          </option>
                        ))}
                      </select>
                    </div>
                  </div>

                  <div>
                    <label className="block text-xs text-slate-400 mb-1.5">マージ戦略</label>
                    <div className="grid grid-cols-3 gap-2">
                      {[
                        { id: 'merge' as const, label: 'Merge Commit', desc: '履歴をそのまま統合' },
                        { id: 'squash' as const, label: 'Squash & Merge', desc: '1 コミットに集約' },
                        { id: 'rebase' as const, label: 'Rebase & FF', desc: '線形履歴で統合' },
                      ].map((s) => (
                        <button
                          key={s.id}
                          type="button"
                          onClick={() => setMergeStrategy(s.id)}
                          className={`p-2.5 rounded-xl border text-left transition ${
                            mergeStrategy === s.id
                              ? 'bg-indigo-600/20 border-indigo-500 text-white'
                              : 'bg-slate-950/60 border-slate-800 text-slate-300 hover:border-slate-700'
                          }`}
                        >
                          <div className="text-xs font-medium">{s.label}</div>
                          <div className="text-[11px] text-slate-400 mt-0.5">{s.desc}</div>
                        </button>
                      ))}
                    </div>
                  </div>

                  {mergeStrategy !== 'rebase' && (
                    <div>
                      <label className="block text-xs text-slate-400 mb-1">コミットメッセージ（任意）</label>
                      <input
                        value={mergeMessage}
                        onChange={(e) => setMergeMessage(e.target.value)}
                        placeholder={`Merge branch '${currentBranch}' into ${effectiveBase}`}
                        className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100"
                      />
                    </div>
                  )}

                  {!isMainWorktree && (
                    <div className="space-y-2 p-3 rounded-xl bg-slate-950/60 border border-slate-800">
                      <label className="flex items-center gap-2 text-xs text-slate-200 cursor-pointer">
                        <input
                          type="checkbox"
                          checked={removeAfterMerge}
                          onChange={(e) => setRemoveAfterMerge(e.target.checked)}
                          className="rounded border-slate-600 bg-slate-900 text-indigo-500"
                        />
                        マージ成功後にこの Worktree を自動削除・prune する
                      </label>
                      <label className="flex items-center gap-2 text-xs text-slate-200 cursor-pointer">
                        <input
                          type="checkbox"
                          checked={deleteBranchAfterMerge}
                          onChange={(e) => setDeleteBranchAfterMerge(e.target.checked)}
                          className="rounded border-slate-600 bg-slate-900 text-indigo-500"
                        />
                        マージ成功後にブランチ ({currentBranch}) も削除する
                      </label>
                    </div>
                  )}

                  <div className="flex items-center justify-end gap-2">
                    <button
                      type="submit"
                      data-testid="wt-merge-submit"
                      disabled={mergeBusy || !currentBranch || currentBranch === effectiveBase}
                      className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-indigo-600 hover:bg-indigo-500 disabled:opacity-40 text-white text-xs font-medium transition"
                    >
                      {mergeBusy ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <GitMerge className="w-3.5 h-3.5" />}
                      {effectiveBase} へローカルマージ
                    </button>
                  </div>

                  {mergeResult?.merged && (
                    <div className="p-3 rounded-xl bg-emerald-500/10 border border-emerald-500/35 text-xs text-emerald-200 space-y-1">
                      <div className="font-medium">
                        マージ完了 ({mergeResult.strategy} · {mergeResult.commit_hash})
                      </div>
                      {mergeResult.removed_worktree && <div>Worktree をクリーンアップしました。</div>}
                      {mergeResult.deleted_branch && <div>ブランチ {mergeResult.deleted_branch} を削除しました。</div>}
                    </div>
                  )}
                </form>
              )}

              {/* TAB 3: PUSH & PR */}
              {tab === 'pr' && (
                <div className="space-y-4" data-testid="wt-panel-pr">
                  {/* Quick Push Card */}
                  <div className="p-3.5 rounded-xl bg-slate-950/60 border border-slate-800 flex flex-wrap items-center justify-between gap-3">
                    <div className="min-w-0">
                      <div className="text-xs font-medium text-slate-100 flex items-center gap-1.5">
                        <Upload className="w-3.5 h-3.5 text-sky-400" />
                        リモートブランチへ Push
                      </div>
                      <div className="text-[11px] text-slate-400 font-mono truncate mt-0.5">
                        origin / {currentBranch || '(detached)'}
                        {listData?.remote_url ? ` · ${listData.remote_url}` : ''}
                      </div>
                    </div>
                    <button
                      type="button"
                      data-testid="wt-push-btn"
                      onClick={() => void handlePush()}
                      disabled={pushBusy || !currentBranch}
                      className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-sky-600/20 hover:bg-sky-600/35 border border-sky-500/40 text-sky-200 text-xs font-medium transition disabled:opacity-40"
                    >
                      {pushBusy ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Upload className="w-3.5 h-3.5" />}
                      Push
                    </button>
                  </div>

                  {pushResult && (
                    <div className="text-[11px] text-emerald-300 font-mono px-1">
                      Pushed to {pushResult.remote}/{pushResult.branch}
                    </div>
                  )}

                  {/* Create PR Form */}
                  <form onSubmit={handleCreatePR} className="space-y-3 p-4 rounded-xl bg-slate-950/60 border border-slate-800">
                    <div className="flex items-center justify-between gap-2">
                      <h4 className="text-xs font-semibold text-white flex items-center gap-1.5">
                        <GitPullRequest className="w-4 h-4 text-emerald-400" />
                        Pull Request を作成
                      </h4>
                      <span className="text-[11px] text-slate-400">
                        {listData?.has_gh_cli
                          ? 'エージェントの gh CLI 利用可能（または GitHub Token で作成）'
                          : 'GitHub Token を入力してサーバー経由で PR 作成'}
                      </span>
                    </div>

                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                      <div>
                        <label className="block text-xs text-slate-400 mb-1">Base ブランチ</label>
                        <select
                          aria-label="PR Base ブランチ"
                          value={effectiveBase}
                          onChange={(e) => setBaseBranch(e.target.value)}
                          className="w-full bg-slate-900 border border-slate-700 rounded-lg px-3 py-2 text-xs font-mono text-slate-200"
                        >
                          {(branches.length > 0 ? branches : [effectiveBase]).map((b) => (
                            <option key={b} value={b}>
                              {b}
                            </option>
                          ))}
                        </select>
                      </div>
                      <div>
                        <label className="block text-xs text-slate-400 mb-1">Head ブランチ</label>
                        <div className="px-3 py-2 rounded-lg bg-slate-900 border border-slate-800 text-xs font-mono text-indigo-300">
                          {currentBranch || '(detached)'}
                        </div>
                      </div>
                    </div>

                    <div>
                      <label className="block text-xs text-slate-400 mb-1">PR タイトル *</label>
                      <input
                        data-testid="wt-pr-title"
                        required
                        value={prTitle}
                        onChange={(e) => setPrTitle(e.target.value)}
                        placeholder="feat: implement git worktree support"
                        className="w-full bg-slate-900 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100"
                      />
                    </div>

                    <div>
                      <label className="block text-xs text-slate-400 mb-1">PR 本文 (Markdown)</label>
                      <textarea
                        data-testid="wt-pr-body"
                        rows={5}
                        value={prBody}
                        onChange={(e) => setPrBody(e.target.value)}
                        placeholder="変更内容のサマリーを記入..."
                        className="w-full bg-slate-900 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100 font-mono"
                      />
                    </div>

                    <div>
                      <label className="block text-xs text-slate-400 mb-1">
                        GitHub Personal Access Token（任意: 未入力時はエージェントの `gh` CLI を使用）
                      </label>
                      <input
                        type="password"
                        value={prGithubToken}
                        onChange={(e) => setPrGithubToken(e.target.value)}
                        placeholder="ghp_... / github_pat_... (保存されません・サーバーから直接 GitHub API へ送信)"
                        className="w-full bg-slate-900 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100 font-mono"
                      />
                    </div>

                    <div className="flex flex-wrap items-center justify-between gap-3 pt-1">
                      <div className="flex flex-wrap items-center gap-4">
                        <label className="flex items-center gap-1.5 text-xs text-slate-300 cursor-pointer">
                          <input
                            type="checkbox"
                            checked={prPushFirst}
                            onChange={(e) => setPrPushFirst(e.target.checked)}
                            className="rounded border-slate-600 bg-slate-900 text-indigo-500"
                          />
                          作成前に自動 Push
                        </label>
                        <label className="flex items-center gap-1.5 text-xs text-slate-300 cursor-pointer">
                          <input
                            type="checkbox"
                            checked={prDraft}
                            onChange={(e) => setPrDraft(e.target.checked)}
                            className="rounded border-slate-600 bg-slate-900 text-indigo-500"
                          />
                          Draft PR として作成
                        </label>
                      </div>

                      <button
                        type="submit"
                        data-testid="wt-pr-submit"
                        disabled={prBusy || !currentBranch || !prTitle.trim()}
                        className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-emerald-600 hover:bg-emerald-500 disabled:opacity-40 text-white text-xs font-medium transition"
                      >
                        {prBusy ? (
                          <Loader2 className="w-3.5 h-3.5 animate-spin" />
                        ) : (
                          <GitPullRequest className="w-3.5 h-3.5" />
                        )}
                        PR を作成
                      </button>
                    </div>
                  </form>

                  {prResult && (
                    <div
                      data-testid="wt-pr-result"
                      className="p-3.5 rounded-xl bg-emerald-500/10 border border-emerald-500/40 text-xs text-emerald-100 flex flex-wrap items-center justify-between gap-2"
                    >
                      <div>
                        <div className="font-semibold">
                          PR {prResult.number ? `#${prResult.number} ` : ''}作成完了: {prResult.title}
                        </div>
                        <div className="text-[11px] text-emerald-300/80 font-mono mt-0.5">
                          {prResult.head_branch} → {prResult.base_branch} ({prResult.via})
                        </div>
                      </div>
                      {isSafeExternalHTTPSURL(prResult.url) && (
                        <a
                          href={prResult.url}
                          target="_blank"
                          rel="noopener noreferrer"
                          className="inline-flex items-center gap-1 px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-medium"
                        >
                          GitHub で開く
                          <ExternalLink className="w-3.5 h-3.5" />
                        </a>
                      )}
                    </div>
                  )}
                </div>
              )}

              {/* TAB 4: MANAGE WORKTREES */}
              {tab === 'manage' && (
                <div className="space-y-4" data-testid="wt-panel-manage">
                  {/* Create New Worktree Form */}
                  <form
                    onSubmit={handleCreateWorktree}
                    className="p-3.5 rounded-xl bg-slate-950/60 border border-slate-800 space-y-3"
                  >
                    <div className="flex items-center justify-between">
                      <h4 className="text-xs font-semibold text-white flex items-center gap-1.5">
                        <Plus className="w-3.5 h-3.5 text-indigo-400" />
                        新規 Git Worktree を作成
                      </h4>
                      <span className="text-[11px] text-slate-500">
                        エージェント既定: {listData?.agent_worktree_mode || 'managed'}
                      </span>
                    </div>
                    <div className="grid grid-cols-1 sm:grid-cols-3 gap-2.5">
                      <div>
                        <label className="block text-[11px] text-slate-400 mb-1">ブランチ名（空で自動生成）</label>
                        <input
                          data-testid="wt-create-branch"
                          value={newBranch}
                          onChange={(e) => setNewBranch(e.target.value)}
                          placeholder={`${userSettings?.default_branch_prefix || 'vp/'}my-feature`}
                          className="w-full bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs font-mono text-slate-100"
                        />
                      </div>
                      <div>
                        <label className="block text-[11px] text-slate-400 mb-1">ベースブランチ</label>
                        <select
                          aria-label="新規 Worktree ベースブランチ"
                          value={newBaseBranch || effectiveBase}
                          onChange={(e) => setNewBaseBranch(e.target.value)}
                          className="w-full bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs font-mono text-slate-200"
                        >
                          {(branches.length > 0 ? branches : [effectiveBase]).map((b) => (
                            <option key={b} value={b}>
                              {b}
                            </option>
                          ))}
                        </select>
                      </div>
                      <div>
                        <label className="block text-[11px] text-slate-400 mb-1">作成先</label>
                        <select
                          aria-label="Worktree 作成先"
                          value={newLocationMode}
                          onChange={(e) => setNewLocationMode(e.target.value as WorktreeLocationMode)}
                          className="w-full bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs text-slate-200"
                        >
                          {(Object.keys(LOCATION_MODE_LABELS) as WorktreeLocationMode[]).map((m) => (
                            <option key={m} value={m}>
                              {LOCATION_MODE_LABELS[m]}
                            </option>
                          ))}
                        </select>
                      </div>
                    </div>
                    {newLocationMode === 'custom' && (
                      <div>
                        <label className="block text-[11px] text-slate-400 mb-1">カスタム作成先ディレクトリ</label>
                        <input
                          value={newCustomDir}
                          onChange={(e) => setNewCustomDir(e.target.value)}
                          placeholder="/home/user/worktrees"
                          className="w-full bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs font-mono text-slate-100"
                        />
                      </div>
                    )}
                    <div className="flex justify-end">
                      <button
                        type="submit"
                        data-testid="wt-create-submit"
                        disabled={createBusy}
                        className="inline-flex items-center gap-1.5 px-3.5 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 disabled:opacity-40 text-white text-xs font-medium"
                      >
                        {createBusy ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Plus className="w-3.5 h-3.5" />}
                        Worktree を作成
                      </button>
                    </div>
                  </form>

                  {/* Remove Options */}
                  <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-slate-400 px-1">
                    <span className="font-semibold text-slate-300">
                      検出された Git Worktree 一覧 ({listData?.worktrees?.length || 0})
                    </span>
                    <div className="flex items-center gap-3">
                      <label className="inline-flex items-center gap-1.5 cursor-pointer">
                        <input
                          type="checkbox"
                          checked={removeDeleteBranch}
                          onChange={(e) => setRemoveDeleteBranch(e.target.checked)}
                          className="rounded border-slate-600 bg-slate-900 text-indigo-500"
                        />
                        削除時にブランチも削除
                      </label>
                      <label className="inline-flex items-center gap-1.5 cursor-pointer">
                        <input
                          type="checkbox"
                          checked={removeForce}
                          onChange={(e) => setRemoveForce(e.target.checked)}
                          className="rounded border-slate-600 bg-slate-900 text-rose-500"
                        />
                        未コミットがあっても強制削除
                      </label>
                    </div>
                  </div>

                  {/* Worktree List */}
                  <div className="space-y-2">
                    {(listData?.worktrees || []).map((wt) => (
                      <div
                        key={wt.path}
                        data-testid={`wt-item-${wt.branch || 'detached'}`}
                        className={`p-3 rounded-xl border flex flex-wrap items-center justify-between gap-3 ${
                          wt.is_current
                            ? 'bg-indigo-600/15 border-indigo-500/50'
                            : 'bg-slate-950/60 border-slate-800'
                        }`}
                      >
                        <div className="min-w-0 flex-1">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <GitBranch className="w-3.5 h-3.5 text-indigo-400 shrink-0" />
                            <span className="text-xs font-mono font-medium text-white">
                              {wt.branch || '(detached)'}
                            </span>
                            {wt.is_main && (
                              <span className="px-1.5 py-0.5 rounded bg-slate-800 text-slate-300 text-[10px]">
                                MAIN
                              </span>
                            )}
                            {wt.is_managed && (
                              <span className="px-1.5 py-0.5 rounded bg-indigo-500/20 text-indigo-300 text-[10px]">
                                MANAGED
                              </span>
                            )}
                            {wt.is_current && (
                              <span className="px-1.5 py-0.5 rounded bg-emerald-500/20 text-emerald-300 text-[10px]">
                                CURRENT
                              </span>
                            )}
                            {wt.dirty && (
                              <span className="px-1.5 py-0.5 rounded bg-amber-500/15 text-amber-300 text-[10px]">
                                {wt.changed_files || 1} dirty
                              </span>
                            )}
                            {((wt.ahead ?? 0) > 0 || (wt.behind ?? 0) > 0) && (
                              <span className="text-[11px] font-mono text-slate-400">
                                ↑{wt.ahead || 0} ↓{wt.behind || 0}
                              </span>
                            )}
                          </div>
                          <div className="text-[11px] font-mono text-slate-500 truncate mt-1" title={wt.path}>
                            {wt.path}
                          </div>
                        </div>

                        <div className="flex items-center gap-1.5 shrink-0">
                          {onOpenShell && (
                            <button
                              type="button"
                              data-testid={`wt-shell-${wt.branch || 'detached'}`}
                              onClick={() => {
                                onOpenShell({
                                  path: wt.path,
                                  branch: wt.branch,
                                  is_main: wt.is_main,
                                });
                                onClose();
                              }}
                              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-slate-900 hover:bg-indigo-600/25 border border-slate-700 hover:border-indigo-500/60 text-slate-200 hover:text-white text-xs transition"
                              title={`この Worktree で Shell を開く (${wt.path})`}
                            >
                              <TerminalIcon className="w-3.5 h-3.5 text-indigo-400" />
                              Shell
                            </button>
                          )}
                          {onSelectWorktree && !wt.is_current && (
                            <button
                              type="button"
                              onClick={() => {
                                onSelectWorktree(wt);
                                onClose();
                              }}
                              className="px-2.5 py-1 rounded-lg bg-slate-800 hover:bg-indigo-600 text-slate-200 hover:text-white text-xs transition"
                            >
                              切替
                            </button>
                          )}
                          {!wt.is_main && (
                            <button
                              type="button"
                              data-testid={`wt-remove-${wt.branch || 'detached'}`}
                              disabled={removeBusyPath === wt.path}
                              onClick={() => void handleRemoveWorktree(wt)}
                              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-rose-500/15 hover:bg-rose-500/30 border border-rose-500/35 text-rose-200 text-xs transition disabled:opacity-40"
                              title="Worktree を削除して prune"
                            >
                              {removeBusyPath === wt.path ? (
                                <Loader2 className="w-3.5 h-3.5 animate-spin" />
                              ) : (
                                <Trash2 className="w-3.5 h-3.5" />
                              )}
                              削除
                            </button>
                          )}
                        </div>
                      </div>
                    ))}
                  </div>
                </div>
              )}
            </>
          )}
        </div>
      </div>
    </div>
  );
}
