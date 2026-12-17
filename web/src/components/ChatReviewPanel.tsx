import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertTriangle,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  ChevronUp,
  FileDiff,
  FolderGit2,
  GitBranch,
  GitCommit,
  Loader2,
  RefreshCw,
  RotateCcw,
  Settings,
  ShieldAlert,
  Sparkles,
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
import { isPathInsideRepo, matchTouchedFilesForRepo, normalizePosixPath } from '../utils/reviewInference';
import { CodeDiffModal } from './CodeDiffViewer';

interface Props {
  /** Unique key identifying the active conversation so per-session UI state resets cleanly. */
  sessionKey?: string;
  agentId?: string;
  workDir?: string;
  /** Write-only file paths inferred from conversation tool calls. */
  inferredWriteFiles?: string[];
  /** Deduplicated parent directory paths of inferredWriteFiles for repository resolution. */
  inferredWriteDirs?: string[];
  /** True while the active conversation is executing (running / waiting_permission / pending / queued). */
  isRunning?: boolean;
  /** True while initial conversation events are still loading. */
  eventsLoading?: boolean;
  /** Incrementing signal (e.g. when a session finishes) triggers a background refresh. */
  refreshSignal?: number;
  /** Optional provider active in the current chat session (used as AI commit-message hint). */
  sessionProvider?: string;
  /** Optional short title/intent of the current conversation (used as commit-message context). */
  contextHint?: string;
  onOpenReviewSettings?: () => void;
  onOpenWorktreeActions?: (initialTab?: 'compare' | 'merge' | 'pr' | 'manage') => void;
}

interface RepoReviewSection {
  key: string;
  workDir: string;
  label: string;
  branch?: string;
  inferred: boolean;
  allFiles: GitReviewFile[];
  touchedSet: Set<string>;
  visibleFiles: GitReviewFile[];
  adds: number;
  dels: number;
  blockedCount: number;
}

const STATUS_STYLE: Record<string, { label: string; className: string }> = {
  untracked: { label: 'NEW', className: 'bg-emerald-500/15 text-emerald-300 border-emerald-500/35' },
  added: { label: 'ADD', className: 'bg-emerald-500/15 text-emerald-300 border-emerald-500/35' },
  modified: { label: 'MOD', className: 'bg-amber-500/15 text-amber-300 border-amber-500/35' },
  deleted: { label: 'DEL', className: 'bg-rose-500/15 text-rose-300 border-rose-500/35' },
  renamed: { label: 'REN', className: 'bg-sky-500/15 text-sky-300 border-sky-500/35' },
};

function repoBaseName(path: string): string {
  const norm = normalizePosixPath(path);
  if (!norm || norm === '/') return norm || 'repo';
  const parts = norm.split('/').filter(Boolean);
  return parts[parts.length - 1] || norm;
}

const EMPTY_STRING_ARRAY: string[] = [];

function useIsMobileViewport(): boolean {
  const [isMobile, setIsMobile] = useState(() =>
    typeof window !== 'undefined' && typeof window.matchMedia === 'function'
      ? window.matchMedia('(max-width: 639px)').matches
      : false
  );

  useEffect(() => {
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return;
    const mq = window.matchMedia('(max-width: 639px)');
    const onChange = (e: MediaQueryListEvent) => setIsMobile(e.matches);
    setIsMobile(mq.matches);
    mq.addEventListener('change', onChange);
    return () => mq.removeEventListener('change', onChange);
  }, []);

  return isMobile;
}

export function ChatReviewPanel({
  sessionKey = '',
  agentId,
  workDir,
  inferredWriteFiles = EMPTY_STRING_ARRAY,
  inferredWriteDirs = EMPTY_STRING_ARRAY,
  isRunning = false,
  eventsLoading = false,
  refreshSignal = 0,
  sessionProvider,
  contextHint,
  onOpenReviewSettings,
  onOpenWorktreeActions,
}: Props) {
  const isMobile = useIsMobileViewport();
  const [repos, setRepos] = useState<GitReviewChangesResult[]>([]);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [expandedOverride, setExpandedOverride] = useState<boolean | null>(null);
  const [scopeFilter, setScopeFilter] = useState<'session' | 'all'>('session');
  const [reviewSettings, setReviewSettings] = useState<UserReviewSettings | null>(null);
  const [busyKey, setBusyKey] = useState<string>('');
  const [confirmRevertKey, setConfirmRevertKey] = useState<string | null>(null);
  const [diffModal, setDiffModal] = useState<{ repoKey: string; path: string } | null>(null);
  const lastRefreshSignalRef = useRef(refreshSignal);

  const [notice, setNotice] = useState<{
    tone: 'success' | 'warning' | 'error';
    message: string;
    blocked?: GitBlockedFileNotice[];
  } | null>(null);

  const trimmedWorkDir = (workDir || '').trim();
  const inferredDirsKey = inferredWriteDirs.join('\0');
  const stableInferredDirs = useMemo(
    () => (inferredDirsKey ? inferredDirsKey.split('\0') : EMPTY_STRING_ARRAY),
    [inferredDirsKey]
  );

  const hasInferredWrites = inferredWriteFiles.length > 0;
  // Do not fetch or display unrelated working-tree diffs while events are still loading
  // or while a session is actively running with zero file writes yet.
  const suppressInspect = eventsLoading || (isRunning && !hasInferredWrites);

  const canInspect = Boolean(
    !suppressInspect &&
      agentId &&
      (trimmedWorkDir.startsWith('/') || stableInferredDirs.some((d) => d.startsWith('/')))
  );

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
      if (!canInspect || !agentId) {
        setRepos([]);
        setLoadError(null);
        return;
      }
      if (!silent) {
        setLoading(true);
        setLoadError(null);
      }
      try {
        const primaryWorkDir = trimmedWorkDir.startsWith('/')
          ? trimmedWorkDir
          : stableInferredDirs.find((d) => d.startsWith('/')) || '';
        const params = new URLSearchParams();
        if (primaryWorkDir) {
          params.set('work_dir', primaryWorkDir);
        }
        for (const dir of stableInferredDirs) {
          params.append('touched_path', dir);
        }

        const res = await apiFetch<GitReviewChangesResult>(
          `/api/v1/agents/${encodeURIComponent(agentId)}/git/changes?${params.toString()}`
        );

        let collected: GitReviewChangesResult[] = [];
        if (Array.isArray(res.repos)) {
          collected = res.repos.filter((r) => r && r.is_git_repo);
        } else {
          if (res.is_git_repo) {
            collected.push(res);
          }

          // Backward-compatible fallback for older agents that ignore touched_path:
          // query any inferred write directory not already covered by resolved repo roots.
          if (stableInferredDirs.length > 0) {
            const seenRoots = new Set<string>(
              collected.map((r) => normalizePosixPath(r.repo_root || '')).filter(Boolean)
            );
            let extraCalls = 0;
            for (const dir of stableInferredDirs) {
              if (!dir.startsWith('/')) continue;
              const covered = Array.from(seenRoots).some((root) => isPathInsideRepo(dir, root));
              if (covered) continue;
              if (extraCalls >= 8) break;
              extraCalls++;
              try {
                const subRes = await apiFetch<GitReviewChangesResult>(
                  `/api/v1/agents/${encodeURIComponent(agentId)}/git/changes?work_dir=${encodeURIComponent(dir)}`
                );
                if (subRes.is_git_repo) {
                  const subRoot = normalizePosixPath(subRes.repo_root || dir);
                  if (!seenRoots.has(subRoot)) {
                    seenRoots.add(subRoot);
                    collected.push(subRes);
                  }
                }
              } catch {
                // Skip individual candidate directory errors
              }
            }
          }
        }

        // Deduplicate by repo_root while preserving order
        const deduped: GitReviewChangesResult[] = [];
        const seenKey = new Set<string>();
        for (const r of collected) {
          const k = normalizePosixPath(r.repo_root || primaryWorkDir);
          if (k && seenKey.has(k)) continue;
          if (k) seenKey.add(k);
          deduped.push(r);
        }

        setRepos(deduped);
        setLoadError(null);
      } catch (e: any) {
        if (!silent) {
          setRepos([]);
          setLoadError(e?.message || '変更一覧の取得に失敗しました');
        }
      } finally {
        if (!silent) setLoading(false);
      }
    },
    [agentId, trimmedWorkDir, stableInferredDirs, canInspect]
  );

  useEffect(() => {
    setNotice(null);
    setDiffModal(null);
    setConfirmRevertKey(null);
    setLoadError(null);
    setExpandedOverride(null);
    setScopeFilter('session');
  }, [sessionKey, agentId, trimmedWorkDir]);

  useEffect(() => {
    lastRefreshSignalRef.current = refreshSignal;
    if (!canInspect) {
      setRepos([]);
      setLoadError(null);
      return;
    }
    loadSettings();
    loadChanges(false);
  }, [sessionKey, canInspect, loadSettings, loadChanges]);

  useEffect(() => {
    if (!canInspect || refreshSignal === lastRefreshSignalRef.current) return;
    lastRefreshSignalRef.current = refreshSignal;
    loadChanges(true);
  }, [refreshSignal, canInspect, loadChanges]);

  // Compute touched-file matches per repo and determine whether session-scoped filtering applies
  const repoAnalysis = useMemo(() => {
    const normSessionDir = trimmedWorkDir.startsWith('/') ? normalizePosixPath(trimmedWorkDir) : '';
    let totalAllFiles = 0;
    let totalTouchedFiles = 0;

    const rawSections = repos.map((repo, idx) => {
      const repoDir = (repo.repo_root || trimmedWorkDir || '').trim();
      const normRepoDir = repoDir ? normalizePosixPath(repoDir) : '';
      const allFiles = repo.files || [];
      const touchedSet = matchTouchedFilesForRepo(normRepoDir, allFiles, inferredWriteFiles);
      totalAllFiles += allFiles.length;
      totalTouchedFiles += touchedSet.size;

      const inferred = Boolean(
        normRepoDir && (!normSessionDir || !isPathInsideRepo(normSessionDir, normRepoDir))
      );

      return {
        key: normRepoDir || `repo-${idx}`,
        workDir: repoDir,
        label: repoBaseName(repoDir),
        branch: repo.branch,
        inferred,
        allFiles,
        touchedSet,
      };
    });

    const hasSessionTouched = totalTouchedFiles > 0;
    const hasUnrelatedRemaining = totalAllFiles > 0 && totalTouchedFiles < totalAllFiles;
    const hasSessionFocus =
      (hasSessionTouched && hasUnrelatedRemaining) ||
      (hasInferredWrites && totalAllFiles > 0 && !hasSessionTouched);
    const effectiveScope: 'session' | 'all' = hasSessionFocus ? scopeFilter : 'all';

    const sections: RepoReviewSection[] = rawSections
      .map((sec) => {
        const visibleFiles =
          effectiveScope === 'session'
            ? sec.allFiles.filter((f) => sec.touchedSet.has(f.path))
            : sec.allFiles;
        let adds = 0;
        let dels = 0;
        let blockedCount = 0;
        for (const f of visibleFiles) {
          adds += f.additions || 0;
          dels += f.deletions || 0;
          if (f.blocked) blockedCount++;
        }
        return {
          ...sec,
          visibleFiles,
          adds,
          dels,
          blockedCount,
        };
      })
      .filter((sec) => sec.visibleFiles.length > 0);

    let totalVisibleFiles = 0;
    let totalAdds = 0;
    let totalDels = 0;
    let totalBlocked = 0;
    for (const sec of sections) {
      totalVisibleFiles += sec.visibleFiles.length;
      totalAdds += sec.adds;
      totalDels += sec.dels;
      totalBlocked += sec.blockedCount;
    }

    return {
      sections,
      totalAllFiles,
      totalTouchedFiles,
      totalVisibleFiles,
      totalAdds,
      totalDels,
      totalBlocked,
      hasSessionFocus,
      effectiveScope,
    };
  }, [repos, trimmedWorkDir, inferredWriteFiles, hasInferredWrites, scopeFilter]);

  const autoCommit = Boolean(reviewSettings?.auto_commit_on_apply);
  const { sections, totalVisibleFiles, totalAdds, totalDels, totalBlocked, hasSessionFocus, effectiveScope } =
    repoAnalysis;
  const isMultiRepo = sections.length > 1;
  // Auto-expand only on desktop when this conversation actually touched dirty files and is idle.
  // On mobile viewports, always start collapsed as a single-line bar so the timeline stays readable.
  const defaultExpanded = !isMobile && !isRunning && repoAnalysis.totalTouchedFiles > 0;
  const expanded = expandedOverride !== null ? expandedOverride : defaultExpanded;
  const isUnattributedWorkingTree = totalVisibleFiles > 0 && repoAnalysis.totalTouchedFiles === 0;
  const panelTitle = isUnattributedWorkingTree ? 'ワークツリー変更' : '編集レビュー';

  useEffect(() => {
    if (!isMobile || !expanded || diffModal !== null) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setExpandedOverride(false);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [isMobile, expanded, diffModal]);

  const buildApplyBody = (targetWorkDir: string, paths: string[]) => {
    const body: Record<string, unknown> = {
      work_dir: targetWorkDir,
      paths,
    };
    const prov = (sessionProvider || '').trim().toLowerCase();
    if (prov && prov !== 'shell') {
      body.provider = prov;
    }
    const hint = (contextHint || '').trim();
    if (hint) {
      body.context_hint = hint.slice(0, 200);
    }
    return body;
  };

  const runApply = async (targetWorkDir: string, paths: string[], key: string, repoLabel?: string) => {
    if (!agentId || !targetWorkDir || paths.length === 0) return;
    setBusyKey(key);
    setNotice(null);
    const prefix = repoLabel ? `[${repoLabel}] ` : '';
    try {
      const res = await apiFetch<GitApplyResult>(
        `/api/v1/agents/${encodeURIComponent(agentId)}/git/apply`,
        {
          method: 'POST',
          body: JSON.stringify(buildApplyBody(targetWorkDir, paths)),
        }
      );
      const blocked = res.blocked_files || [];
      if (res.applied_paths.length === 0 && blocked.length > 0) {
        setNotice({
          tone: 'warning',
          message: `${prefix}自動フィルタにより ${blocked.length} 件のファイルが除外されたため Apply を中断しました。`,
          blocked,
        });
      } else if (res.committed) {
        const msgSuffix = res.commit_message ? ` — ${res.commit_message}` : '';
        setNotice({
          tone: blocked.length > 0 ? 'warning' : 'success',
          message: `${prefix}${res.applied_paths.length} 件のファイルを Apply & 自動コミットしました (${res.commit_hash || 'HEAD'})${msgSuffix}`,
          blocked: blocked.length > 0 ? blocked : undefined,
        });
      } else {
        setNotice({
          tone: blocked.length > 0 ? 'warning' : 'success',
          message: `${prefix}${res.applied_paths.length} 件のファイルを Apply (ステージ) しました`,
          blocked: blocked.length > 0 ? blocked : undefined,
        });
      }
      await loadChanges(true);
    } catch (e: any) {
      setNotice({
        tone: 'error',
        message: `${prefix}${e.message || 'Apply に失敗しました'}`,
      });
    } finally {
      setBusyKey('');
    }
  };

  const runApplyAllRepos = async () => {
    if (!agentId || sections.length === 0) return;
    if (sections.length === 1) {
      const sec = sections[0];
      await runApply(
        sec.workDir,
        sec.visibleFiles.map((f) => f.path),
        '__all_apply__'
      );
      return;
    }

    setBusyKey('__all_apply__');
    setNotice(null);
    let appliedCount = 0;
    const commits: string[] = [];
    const allBlocked: GitBlockedFileNotice[] = [];
    const errors: string[] = [];

    try {
      for (const sec of sections) {
        const paths = sec.visibleFiles.map((f) => f.path);
        if (!sec.workDir || paths.length === 0) continue;
        try {
          const res = await apiFetch<GitApplyResult>(
            `/api/v1/agents/${encodeURIComponent(agentId)}/git/apply`,
            {
              method: 'POST',
              body: JSON.stringify(buildApplyBody(sec.workDir, paths)),
            }
          );
          appliedCount += res.applied_paths.length;
          if (res.committed) {
            const label = res.commit_message
              ? `${sec.label}:${res.commit_hash || 'HEAD'} (${res.commit_message})`
              : `${sec.label}:${res.commit_hash || 'HEAD'}`;
            commits.push(label);
          }
          for (const b of res.blocked_files || []) {
            allBlocked.push({ ...b, path: `${sec.label}/${b.path}` });
          }
        } catch (e: any) {
          errors.push(`${sec.label}: ${e?.message || 'Apply 失敗'}`);
        }
      }

      if (errors.length > 0) {
        setNotice({
          tone: 'error',
          message: `${appliedCount} 件 Apply 済み / 一部失敗 (${errors.join('; ')})`,
          blocked: allBlocked.length > 0 ? allBlocked : undefined,
        });
      } else if (appliedCount === 0 && allBlocked.length > 0) {
        setNotice({
          tone: 'warning',
          message: `自動フィルタにより ${allBlocked.length} 件のファイルが除外されたため Apply を中断しました。`,
          blocked: allBlocked,
        });
      } else if (commits.length > 0) {
        setNotice({
          tone: allBlocked.length > 0 ? 'warning' : 'success',
          message: `${sections.length} リポジトリ・計 ${appliedCount} 件を Apply & 自動コミットしました (${commits.join(', ')})`,
          blocked: allBlocked.length > 0 ? allBlocked : undefined,
        });
      } else {
        setNotice({
          tone: allBlocked.length > 0 ? 'warning' : 'success',
          message: `${sections.length} リポジトリ・計 ${appliedCount} 件を Apply (ステージ) しました`,
          blocked: allBlocked.length > 0 ? allBlocked : undefined,
        });
      }
      await loadChanges(true);
    } finally {
      setBusyKey('');
    }
  };

  const runRevert = async (targetWorkDir: string, paths: string[], key: string, repoLabel?: string) => {
    if (!agentId || !targetWorkDir || paths.length === 0) return;
    setBusyKey(key);
    setConfirmRevertKey(null);
    setNotice(null);
    const prefix = repoLabel ? `[${repoLabel}] ` : '';
    try {
      const res = await apiFetch<GitRevertResult>(
        `/api/v1/agents/${encodeURIComponent(agentId)}/git/revert`,
        {
          method: 'POST',
          body: JSON.stringify({
            work_dir: targetWorkDir,
            paths,
          }),
        }
      );
      await loadChanges(true);
      setNotice({
        tone: 'success',
        message:
          res.reverted_paths.length === 1
            ? `${prefix}${res.reverted_paths[0]} の変更を Revert しました`
            : `${prefix}${res.reverted_paths.length} 件の変更を Revert しました`,
      });
    } catch (e: any) {
      setNotice({
        tone: 'error',
        message: `${prefix}${e.message || 'Revert に失敗しました'}`,
      });
    } finally {
      setBusyKey('');
    }
  };

  const runRevertAllRepos = async () => {
    if (!agentId || sections.length === 0) return;
    if (sections.length === 1) {
      const sec = sections[0];
      await runRevert(
        sec.workDir,
        sec.visibleFiles.map((f) => f.path),
        '__all_revert__'
      );
      return;
    }

    setBusyKey('__all_revert__');
    setConfirmRevertKey(null);
    setNotice(null);
    let revertedCount = 0;
    const errors: string[] = [];

    try {
      for (const sec of sections) {
        const paths = sec.visibleFiles.map((f) => f.path);
        if (!sec.workDir || paths.length === 0) continue;
        try {
          const res = await apiFetch<GitRevertResult>(
            `/api/v1/agents/${encodeURIComponent(agentId)}/git/revert`,
            {
              method: 'POST',
              body: JSON.stringify({
                work_dir: sec.workDir,
                paths,
              }),
            }
          );
          revertedCount += res.reverted_paths.length;
        } catch (e: any) {
          errors.push(`${sec.label}: ${e?.message || 'Revert 失敗'}`);
        }
      }

      if (errors.length > 0) {
        setNotice({
          tone: 'error',
          message: `${revertedCount} 件 Revert 済み / 一部失敗 (${errors.join('; ')})`,
        });
      } else {
        setNotice({
          tone: 'success',
          message: `${sections.length} リポジトリ・計 ${revertedCount} 件の変更を Revert しました`,
        });
      }
      await loadChanges(true);
    } finally {
      setBusyKey('');
    }
  };

  if (!canInspect) return null;

  // Show a compact recoverable error bar if loading changes failed
  if (sections.length === 0 && !notice) {
    if (loadError) {
      return (
        <div
          data-testid="chat-review-panel-error"
          className="shrink-0 border-t border-slate-800/90 bg-slate-900/75 px-2.5 sm:px-4 py-1.5"
        >
          <div className="max-w-4xl mx-auto flex items-center justify-between gap-2 text-xs text-amber-200">
            <div className="flex items-center gap-1.5 min-w-0">
              <AlertTriangle className="w-3.5 h-3.5 text-amber-400 shrink-0" />
              <span className="truncate">編集レビューの取得に失敗しました: {loadError}</span>
            </div>
            <button
              type="button"
              onClick={() => loadChanges(false)}
              disabled={loading}
              className="inline-flex items-center gap-1 px-2 py-0.5 rounded bg-slate-800 hover:bg-slate-700 border border-slate-700 text-slate-200 text-[11px] shrink-0"
            >
              <RefreshCw className={`w-3 h-3 ${loading ? 'animate-spin text-indigo-400' : ''}`} />
              <span>再試行</span>
            </button>
          </div>
        </div>
      );
    }
    return null;
  }

  const singleRepo = sections.length === 1 ? sections[0] : null;
  const activeDiffRepo = diffModal ? sections.find((s) => s.key === diffModal.repoKey) || null : null;

  const renderFileRows = (sec: RepoReviewSection, inSheet = false) => (
    <div
      className={`${
        inSheet ? '' : 'max-h-40 overflow-y-auto'
      } rounded-xl border border-slate-800/90 bg-slate-950/80 divide-y divide-slate-800/70`}
    >
      {sec.visibleFiles.map((file: GitReviewFile) => {
        const st = STATUS_STYLE[file.status] || STATUS_STYLE.modified;
        const rowKey = `${sec.key}::${file.path}`;
        const repoApplyKey = `repo-apply::${sec.key}`;
        const repoRevertKey = `repo-revert::${sec.key}`;
        const rowBusy =
          busyKey === rowKey ||
          busyKey === repoApplyKey ||
          busyKey === repoRevertKey ||
          busyKey === '__all_apply__' ||
          busyKey === '__all_revert__';
        const touchedInSession = sec.touchedSet.has(file.path);

        if (inSheet) {
          return (
            <div
              key={rowKey}
              data-testid={`review-file-row-${file.path}`}
              className="px-3 py-2.5 space-y-2 text-xs hover:bg-slate-900/60 transition"
            >
              <div className="flex items-center gap-2 min-w-0">
                <span className={`text-[9px] font-mono px-1.5 py-0.2 rounded border shrink-0 ${st.className}`}>
                  {st.label}
                </span>
                <button
                  type="button"
                  onClick={() => setDiffModal({ repoKey: sec.key, path: file.path })}
                  className="font-mono text-slate-100 hover:text-indigo-300 truncate text-left flex-1 min-w-0"
                  title={sec.workDir ? `${sec.workDir}/${file.path}` : file.path}
                >
                  {file.path}
                </button>
                <span className="text-[10px] font-mono shrink-0 text-slate-500">
                  <span className="text-emerald-400">+{file.additions}</span>{' '}
                  <span className="text-rose-400">-{file.deletions}</span>
                </span>
              </div>

              <div className="flex items-center justify-between gap-2">
                <div className="flex items-center gap-1.5 flex-wrap min-w-0">
                  {effectiveScope === 'all' && touchedInSession && (
                    <span
                      className="text-[9px] px-1.5 py-0.2 rounded bg-violet-500/15 border border-violet-500/35 text-violet-200 shrink-0"
                      title="この会話の書き込み操作で変更されたファイル"
                    >
                      この会話
                    </span>
                  )}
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

                <div className="flex items-center gap-1.5 shrink-0">
                  <button
                    type="button"
                    onClick={() => setDiffModal({ repoKey: sec.key, path: file.path })}
                    className="px-2.5 py-1 rounded-md bg-slate-800 hover:bg-slate-700 border border-slate-700 text-slate-200 text-[11px] transition"
                  >
                    Diff
                  </button>
                  <button
                    type="button"
                    disabled={rowBusy || Boolean(file.blocked)}
                    onClick={() => runApply(sec.workDir, [file.path], rowKey, isMultiRepo ? sec.label : undefined)}
                    title={
                      file.blocked
                        ? `自動フィルタにより除外: ${file.block_reason || file.block_rule}`
                        : autoCommit
                          ? 'Apply して自動コミット'
                          : 'Apply (ステージング)'
                    }
                    className="px-2.5 py-1 rounded-md bg-emerald-600/85 hover:bg-emerald-500 disabled:opacity-35 text-white text-[11px] font-medium transition"
                  >
                    Apply
                  </button>
                  <button
                    type="button"
                    disabled={rowBusy}
                    onClick={() => runRevert(sec.workDir, [file.path], rowKey, isMultiRepo ? sec.label : undefined)}
                    className="px-2.5 py-1 rounded-md bg-rose-600/20 hover:bg-rose-600/35 border border-rose-500/35 disabled:opacity-35 text-rose-200 text-[11px] transition"
                  >
                    Revert
                  </button>
                </div>
              </div>
            </div>
          );
        }

        return (
          <div
            key={rowKey}
            data-testid={`review-file-row-${file.path}`}
            className="px-2.5 py-1.5 flex flex-wrap sm:flex-nowrap items-center justify-between gap-2 text-xs hover:bg-slate-900/60 transition"
          >
            <div className="flex items-center gap-2 min-w-0 flex-1">
              <span className={`text-[9px] font-mono px-1.5 py-0.2 rounded border shrink-0 ${st.className}`}>
                {st.label}
              </span>
              <button
                type="button"
                onClick={() => setDiffModal({ repoKey: sec.key, path: file.path })}
                className="font-mono text-slate-200 hover:text-indigo-300 truncate text-left"
                title={sec.workDir ? `${sec.workDir}/${file.path}` : file.path}
              >
                {file.path}
              </button>
              <span className="text-[10px] font-mono shrink-0 text-slate-500">
                <span className="text-emerald-400">+{file.additions}</span>{' '}
                <span className="text-rose-400">-{file.deletions}</span>
              </span>
              {effectiveScope === 'all' && touchedInSession && (
                <span
                  className="text-[9px] px-1.5 py-0.2 rounded bg-violet-500/15 border border-violet-500/35 text-violet-200 shrink-0"
                  title="この会話の書き込み操作で変更されたファイル"
                >
                  この会話
                </span>
              )}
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
                onClick={() => setDiffModal({ repoKey: sec.key, path: file.path })}
                className="px-2 py-0.5 rounded bg-slate-800 hover:bg-slate-700 border border-slate-700 text-slate-200 text-[11px] transition"
              >
                Diff
              </button>
              <button
                type="button"
                disabled={rowBusy || Boolean(file.blocked)}
                onClick={() => runApply(sec.workDir, [file.path], rowKey, isMultiRepo ? sec.label : undefined)}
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
                onClick={() => runRevert(sec.workDir, [file.path], rowKey, isMultiRepo ? sec.label : undefined)}
                className="px-2 py-0.5 rounded bg-rose-600/20 hover:bg-rose-600/35 border border-rose-500/35 disabled:opacity-35 text-rose-200 text-[11px] transition"
              >
                Revert
              </button>
            </div>
          </div>
        );
      })}
    </div>
  );

  const renderNotice = () =>
    notice ? (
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
    ) : null;

  const renderScopeToggle = () =>
    hasSessionFocus ? (
      <div
        role="group"
        aria-label="レビュー対象範囲"
        className="inline-flex items-center rounded-md border border-slate-800 bg-slate-950/80 p-0.5 text-[10px]"
      >
        <button
          type="button"
          data-testid="review-scope-session"
          onClick={() => setScopeFilter('session')}
          className={`px-1.5 py-0.5 rounded transition ${
            effectiveScope === 'session'
              ? 'bg-violet-600/80 text-white font-medium'
              : 'text-slate-400 hover:text-slate-200'
          }`}
        >
          この会話 ({repoAnalysis.totalTouchedFiles})
        </button>
        <button
          type="button"
          data-testid="review-scope-all"
          onClick={() => {
            setScopeFilter('all');
            setExpandedOverride(true);
          }}
          className={`px-1.5 py-0.5 rounded transition ${
            effectiveScope === 'all'
              ? 'bg-slate-700 text-white font-medium'
              : 'text-slate-400 hover:text-slate-200'
          }`}
        >
          すべて ({repoAnalysis.totalAllFiles})
        </button>
      </div>
    ) : null;

  const renderMultiRepoSections = (inSheet = false) => (
    <div className={`space-y-2 ${inSheet ? '' : 'max-h-64 overflow-y-auto pr-0.5'}`}>
      {sections.map((sec) => {
        const repoApplyKey = `repo-apply::${sec.key}`;
        const repoRevertKey = `repo-revert::${sec.key}`;
        const secPaths = sec.visibleFiles.map((f) => f.path);
        return (
          <div
            key={sec.key}
            data-testid={`review-repo-section-${sec.label}`}
            className="rounded-xl border border-slate-800/90 bg-slate-950/50 p-2 space-y-1.5"
          >
            <div className="flex flex-wrap items-center justify-between gap-2 px-1">
              <div className="flex items-center gap-1.5 min-w-0 text-[11px]">
                <FolderGit2 className="w-3.5 h-3.5 text-indigo-400 shrink-0" />
                <span className="font-mono font-semibold text-slate-100 truncate" title={sec.workDir}>
                  {sec.label}
                </span>
                <span className="px-1.5 py-0.2 rounded-full bg-slate-800 text-slate-300 text-[10px] font-mono">
                  {sec.visibleFiles.length}
                </span>
                {sec.branch && (
                  <span className="hidden sm:inline-flex items-center gap-1 text-[10px] font-mono text-slate-400 px-1.5 py-0.2 rounded bg-slate-900 border border-slate-800">
                    <GitBranch className="w-2.5 h-2.5 text-indigo-400" />
                    {sec.branch}
                  </span>
                )}
                <span className="text-[10px] font-mono">
                  <span className="text-emerald-400">+{sec.adds}</span>{' '}
                  <span className="text-rose-400">-{sec.dels}</span>
                </span>
              </div>

              <div className="flex items-center gap-1 shrink-0">
                <button
                  type="button"
                  onClick={() => setDiffModal({ repoKey: sec.key, path: sec.visibleFiles[0].path })}
                  className="inline-flex items-center gap-1 px-2 py-0.5 rounded bg-slate-800 hover:bg-slate-700 border border-slate-700 text-slate-200 text-[10px] font-medium transition"
                >
                  <FileDiff className="w-2.5 h-2.5 text-indigo-300" />
                  <span>Diff</span>
                </button>
                <button
                  type="button"
                  disabled={Boolean(busyKey)}
                  onClick={() => runApply(sec.workDir, secPaths, repoApplyKey, sec.label)}
                  className="inline-flex items-center gap-1 px-2 py-0.5 rounded bg-emerald-600/85 hover:bg-emerald-500 disabled:opacity-40 text-white text-[10px] font-medium transition"
                >
                  {busyKey === repoApplyKey ? (
                    <Loader2 className="w-2.5 h-2.5 animate-spin" />
                  ) : (
                    <CheckCircle2 className="w-2.5 h-2.5" />
                  )}
                  <span>Apply Repo</span>
                </button>
                {confirmRevertKey === sec.key ? (
                  <div className="inline-flex items-center gap-1 bg-rose-950/70 border border-rose-500/40 rounded px-1.5 py-0.5 text-[10px]">
                    <span className="text-rose-200">戻す?</span>
                    <button
                      type="button"
                      disabled={Boolean(busyKey)}
                      onClick={() => runRevert(sec.workDir, secPaths, repoRevertKey, sec.label)}
                      className="px-1.5 py-0.2 rounded bg-rose-600 hover:bg-rose-500 text-white font-medium"
                    >
                      実行
                    </button>
                    <button
                      type="button"
                      onClick={() => setConfirmRevertKey(null)}
                      className="px-1 text-slate-300 hover:text-white"
                    >
                      取消
                    </button>
                  </div>
                ) : (
                  <button
                    type="button"
                    disabled={Boolean(busyKey)}
                    onClick={() => setConfirmRevertKey(sec.key)}
                    className="inline-flex items-center gap-1 px-2 py-0.5 rounded bg-rose-600/15 hover:bg-rose-600/30 border border-rose-500/35 disabled:opacity-40 text-rose-200 text-[10px] font-medium transition"
                  >
                    <RotateCcw className="w-2.5 h-2.5" />
                    <span>Revert Repo</span>
                  </button>
                )}
              </div>
            </div>
            {renderFileRows(sec, inSheet)}
          </div>
        );
      })}
    </div>
  );

  return (
    <>
      {isMobile ? (
        <>
          {/* Mobile: Always a sleek 1-line docked trigger bar so the chat timeline stays spacious */}
          <div
            data-testid="chat-review-panel"
            className="shrink-0 border-t border-slate-800/80 bg-slate-900/70 px-3 py-1.5"
          >
            <div className="max-w-4xl mx-auto space-y-1.5">
              <div className="flex items-center justify-between gap-2">
                <button
                  type="button"
                  data-testid="review-panel-toggle"
                  aria-expanded={expanded}
                  onClick={() => setExpandedOverride(!expanded)}
                  title={
                    isUnattributedWorkingTree
                      ? 'この会話の書き込み操作とは別に、ワークツリーに未反映の変更があります（タップで表示）'
                      : '編集レビューを開く'
                  }
                  className="flex-1 min-w-0 flex items-center justify-between gap-2 py-0.5 text-xs font-medium text-slate-100 hover:text-white transition"
                >
                  <span className="flex items-center gap-1.5 min-w-0">
                    <FileDiff
                      className={`w-3.5 h-3.5 shrink-0 ${
                        isUnattributedWorkingTree ? 'text-slate-400' : 'text-indigo-400'
                      }`}
                    />
                    <span className="font-semibold truncate">{panelTitle}</span>
                    <span
                      className={`px-1.5 py-0.2 rounded-full border text-[10px] font-mono shrink-0 ${
                        isUnattributedWorkingTree
                          ? 'bg-slate-800/80 border-slate-700 text-slate-300'
                          : 'bg-indigo-500/20 border-indigo-500/35 text-indigo-200'
                      }`}
                    >
                      {totalVisibleFiles}
                    </span>
                    {isMultiRepo && (
                      <span
                        data-testid="review-multi-repo-badge"
                        className="inline-flex items-center gap-1 text-[10px] font-mono text-violet-200 px-1.5 py-0.2 rounded bg-violet-500/15 border border-violet-500/35 shrink-0"
                      >
                        {sections.length} repos
                      </span>
                    )}
                    {totalVisibleFiles > 0 && (
                      <span className="text-[11px] font-mono shrink-0 ml-0.5">
                        <span className="text-emerald-400">+{totalAdds}</span>{' '}
                        <span className="text-rose-400">-{totalDels}</span>
                      </span>
                    )}
                  </span>
                  <ChevronUp className="w-3.5 h-3.5 text-slate-400 shrink-0" />
                </button>
              </div>
              {!expanded && renderNotice()}
            </div>
          </div>

          {/* Mobile Bottom Sheet Overlay */}
          {expanded && (
            <div
              className="fixed inset-0 z-40 bg-black/60 backdrop-blur-[2px] flex flex-col justify-end"
              onClick={() => setExpandedOverride(false)}
            >
              <div
                data-testid="chat-review-sheet"
                role="dialog"
                aria-modal="true"
                aria-label={panelTitle}
                onClick={(e) => e.stopPropagation()}
                className="w-full max-h-[78dvh] flex flex-col rounded-t-2xl bg-slate-900 border-t border-slate-700/90 shadow-2xl pb-[max(0.75rem,env(safe-area-inset-bottom))]"
              >
                {/* Grab handle */}
                <div className="pt-2 pb-1 flex justify-center shrink-0">
                  <span className="w-10 h-1 rounded-full bg-slate-700" />
                </div>

                {/* Sheet header */}
                <div className="px-3.5 pb-2.5 border-b border-slate-800/90 space-y-2 shrink-0">
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex items-center gap-2 min-w-0">
                      <FileDiff
                        className={`w-4 h-4 shrink-0 ${
                          isUnattributedWorkingTree ? 'text-slate-400' : 'text-indigo-400'
                        }`}
                      />
                      <span className="text-sm font-semibold text-white truncate">{panelTitle}</span>
                      <span
                        className={`px-1.5 py-0.2 rounded-full border text-[10px] font-mono shrink-0 ${
                          isUnattributedWorkingTree
                            ? 'bg-slate-800/80 border-slate-700 text-slate-300'
                            : 'bg-indigo-500/20 border-indigo-500/35 text-indigo-200'
                        }`}
                      >
                        {totalVisibleFiles}
                      </span>
                      {totalVisibleFiles > 0 && (
                        <span className="text-[11px] font-mono shrink-0">
                          <span className="text-emerald-400">+{totalAdds}</span>{' '}
                          <span className="text-rose-400">-{totalDels}</span>
                        </span>
                      )}
                    </div>
                    <div className="flex items-center gap-1 shrink-0">
                      <button
                        type="button"
                        onClick={() => loadChanges(false)}
                        disabled={loading}
                        className="p-1.5 rounded-lg hover:bg-slate-800 text-slate-400 hover:text-slate-100 transition"
                        title="変更一覧を更新"
                        aria-label="変更一覧を更新"
                      >
                        <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin text-indigo-400' : ''}`} />
                      </button>
                      <button
                        type="button"
                        onClick={() => setExpandedOverride(false)}
                        className="p-1.5 rounded-lg hover:bg-slate-800 text-slate-400 hover:text-white transition"
                        aria-label="編集レビューを閉じる"
                      >
                        <X className="w-4 h-4" />
                      </button>
                    </div>
                  </div>

                  {/* Scope & repo meta strip */}
                  {(hasSessionFocus || singleRepo || totalBlocked > 0 || onOpenReviewSettings) && (
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex flex-wrap items-center gap-1.5 min-w-0">
                        {renderScopeToggle()}
                        {singleRepo && (
                          <span
                            data-testid="review-repo-badge"
                            className="inline-flex items-center gap-1 text-[10px] font-mono text-slate-300 px-1.5 py-0.5 rounded bg-slate-950/75 border border-slate-800 max-w-[160px] truncate"
                            title={singleRepo.workDir}
                          >
                            <FolderGit2 className="w-2.5 h-2.5 text-indigo-400 shrink-0" />
                            <span className="truncate">{singleRepo.label}</span>
                            {singleRepo.inferred && (
                              <Sparkles
                                className="w-2.5 h-2.5 text-violet-300 shrink-0"
                                aria-label="会話の書き込みから自動検出"
                              />
                            )}
                          </span>
                        )}
                        {totalBlocked > 0 && (
                          <span className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-amber-500/15 border border-amber-500/35 text-amber-200 text-[10px]">
                            <ShieldAlert className="w-3 h-3 text-amber-400" />
                            除外 {totalBlocked}件
                          </span>
                        )}
                      </div>
                      {onOpenReviewSettings && (
                        <button
                          type="button"
                          onClick={() => {
                            setExpandedOverride(false);
                            onOpenReviewSettings();
                          }}
                          className="inline-flex items-center gap-1 px-2 py-0.5 rounded border border-slate-800 bg-slate-950/80 text-[10px] text-slate-300 hover:text-white transition shrink-0"
                        >
                          <Settings className="w-2.5 h-2.5" />
                          <span>設定</span>
                        </button>
                      )}
                    </div>
                  )}
                </div>

                {/* Scrollable body */}
                <div className="flex-1 min-h-0 overflow-y-auto px-3 py-2.5 space-y-2.5">
                  {renderNotice()}
                  {singleRepo && renderFileRows(singleRepo, true)}
                  {isMultiRepo && renderMultiRepoSections(true)}
                </div>

                {/* Sticky bulk actions footer */}
                {totalVisibleFiles > 0 && (
                  <div className="px-3.5 pt-2.5 border-t border-slate-800/90 flex items-center gap-2 shrink-0">
                    {singleRepo && (
                      <button
                        type="button"
                        onClick={() =>
                          setDiffModal({ repoKey: singleRepo.key, path: singleRepo.visibleFiles[0].path })
                        }
                        className="inline-flex items-center justify-center gap-1.5 px-3 py-2 rounded-xl bg-slate-800 hover:bg-slate-700 border border-slate-700 text-slate-200 text-xs font-medium transition shrink-0"
                      >
                        <FileDiff className="w-3.5 h-3.5 text-indigo-300" />
                        <span>Diff</span>
                      </button>
                    )}
                    <button
                      type="button"
                      disabled={Boolean(busyKey)}
                      onClick={runApplyAllRepos}
                      className="flex-1 inline-flex items-center justify-center gap-1.5 px-3 py-2 rounded-xl bg-emerald-600 hover:bg-emerald-500 disabled:opacity-40 text-white text-xs font-semibold transition"
                    >
                      {busyKey === '__all_apply__' ? (
                        <Loader2 className="w-3.5 h-3.5 animate-spin" />
                      ) : (
                        <CheckCircle2 className="w-3.5 h-3.5" />
                      )}
                      <span>{isMultiRepo ? `Apply All (${sections.length})` : 'Apply All'}</span>
                    </button>
                    {confirmRevertKey === '__all__' ? (
                      <div className="inline-flex items-center gap-1 bg-rose-950/80 border border-rose-500/40 rounded-xl px-2 py-1.5 text-xs shrink-0">
                        <span className="text-rose-200">戻す?</span>
                        <button
                          type="button"
                          disabled={Boolean(busyKey)}
                          onClick={runRevertAllRepos}
                          className="px-2 py-0.5 rounded-md bg-rose-600 hover:bg-rose-500 text-white font-medium"
                        >
                          実行
                        </button>
                        <button
                          type="button"
                          onClick={() => setConfirmRevertKey(null)}
                          className="px-1 text-slate-300 hover:text-white"
                        >
                          取消
                        </button>
                      </div>
                    ) : (
                      <button
                        type="button"
                        disabled={Boolean(busyKey)}
                        onClick={() => setConfirmRevertKey('__all__')}
                        className="inline-flex items-center justify-center gap-1.5 px-3 py-2 rounded-xl bg-rose-600/15 hover:bg-rose-600/30 border border-rose-500/35 disabled:opacity-40 text-rose-200 text-xs font-medium transition shrink-0"
                      >
                        <RotateCcw className="w-3.5 h-3.5" />
                        <span>Revert All</span>
                      </button>
                    )}
                  </div>
                )}
              </div>
            </div>
          )}
        </>
      ) : (
        <div
          data-testid="chat-review-panel"
          className={`shrink-0 border-t border-slate-800/90 bg-slate-900/75 px-2.5 sm:px-4 ${
            expanded ? 'py-2' : 'py-1.5'
          }`}
        >
          <div className="max-w-4xl mx-auto space-y-2">
            {/* Header Row */}
            <div
              className={`flex items-center justify-between gap-2 ${
                expanded ? 'flex-wrap' : 'flex-nowrap'
              }`}
            >
              <div
                className={`flex items-center gap-1.5 sm:gap-2 min-w-0 ${
                  expanded ? 'flex-wrap' : 'flex-nowrap flex-1 overflow-hidden'
                }`}
              >
                <button
                  type="button"
                  data-testid="review-panel-toggle"
                  aria-expanded={expanded}
                  onClick={() => setExpandedOverride(!expanded)}
                  title={
                    isUnattributedWorkingTree
                      ? 'この会話の書き込み操作とは別に、ワークツリーに未反映の変更があります（クリックで展開）'
                      : undefined
                  }
                  className="inline-flex items-center gap-1.5 text-xs font-semibold text-slate-100 hover:text-white transition shrink-0"
                >
                  {expanded ? (
                    <ChevronDown className="w-3.5 h-3.5 text-slate-400" />
                  ) : (
                    <ChevronRight className="w-3.5 h-3.5 text-slate-400" />
                  )}
                  <FileDiff
                    className={`w-3.5 h-3.5 ${
                      isUnattributedWorkingTree ? 'text-slate-400' : 'text-indigo-400'
                    }`}
                  />
                  <span>{panelTitle}</span>
                  <span
                    className={`px-1.5 py-0.2 rounded-full border text-[10px] font-mono ${
                      isUnattributedWorkingTree
                        ? 'bg-slate-800/80 border-slate-700 text-slate-300'
                        : 'bg-indigo-500/20 border-indigo-500/35 text-indigo-200'
                    }`}
                  >
                    {totalVisibleFiles}
                  </span>
                </button>

                {isMultiRepo ? (
                  <span
                    data-testid="review-multi-repo-badge"
                    className="inline-flex items-center gap-1 text-[10px] font-mono text-violet-200 px-1.5 py-0.5 rounded bg-violet-500/15 border border-violet-500/35 shrink-0"
                    title={sections.map((s) => s.workDir).join('\n')}
                  >
                    <FolderGit2 className="w-2.5 h-2.5 text-violet-300" />
                    <span>{sections.length} repos</span>
                  </span>
                ) : (
                  singleRepo && (
                    <>
                      <span
                        data-testid="review-repo-badge"
                        className="inline-flex items-center gap-1 text-[10px] font-mono text-slate-200 px-1.5 py-0.5 rounded bg-slate-950/75 border border-slate-700/90 max-w-[140px] sm:max-w-[180px] truncate min-w-0"
                        title={singleRepo.workDir}
                      >
                        <FolderGit2 className="w-2.5 h-2.5 text-indigo-400 shrink-0" />
                        <span className="truncate">{singleRepo.label}</span>
                        {singleRepo.inferred && (
                          <Sparkles
                            className="w-2.5 h-2.5 text-violet-300 shrink-0"
                            aria-label="会話の書き込みから自動検出"
                          />
                        )}
                      </span>
                      {expanded && singleRepo.branch && (
                        <span className="hidden sm:inline-flex items-center gap-1 text-[10px] font-mono text-slate-400 px-1.5 py-0.5 rounded bg-slate-950/70 border border-slate-800">
                          <GitBranch className="w-2.5 h-2.5 text-indigo-400" />
                          {singleRepo.branch}
                        </span>
                      )}
                    </>
                  )
                )}

                {totalVisibleFiles > 0 && (
                  <span className="text-[11px] font-mono shrink-0">
                    <span className="text-emerald-400">+{totalAdds}</span>{' '}
                    <span className="text-rose-400">-{totalDels}</span>
                  </span>
                )}

                {(expanded || (totalVisibleFiles === 0 && Boolean(notice))) && renderScopeToggle()}

                {expanded && totalBlocked > 0 && (
                  <span
                    className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-amber-500/15 border border-amber-500/35 text-amber-200 text-[10px]"
                    title="新規作成された機密・怪しいファイルは自動フィルタにより Apply から除外されます"
                  >
                    <ShieldAlert className="w-3 h-3 text-amber-400" />
                    フィルタ除外 {totalBlocked}件
                  </span>
                )}

                {expanded &&
                  (onOpenReviewSettings ? (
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
                  ))}
              </div>

              {/* Bulk Actions */}
              <div className="flex items-center gap-1.5 shrink-0">
                {onOpenWorktreeActions && (
                  <button
                    type="button"
                    data-testid="review-open-worktree-actions"
                    onClick={() => onOpenWorktreeActions('pr')}
                    className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-indigo-600/20 hover:bg-indigo-600/35 border border-indigo-500/40 text-indigo-200 text-[11px] font-medium transition"
                    title="ベース比較・ローカルマージ・Push / PR 作成"
                  >
                    <GitBranch className="w-3 h-3" />
                    <span>Worktree / PR</span>
                  </button>
                )}
                {expanded && totalVisibleFiles > 0 && (
                  <>
                    {singleRepo && (
                      <button
                        type="button"
                        onClick={() =>
                          setDiffModal({ repoKey: singleRepo.key, path: singleRepo.visibleFiles[0].path })
                        }
                        className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-slate-800 hover:bg-slate-700 border border-slate-700 text-slate-200 text-[11px] font-medium transition"
                      >
                        <FileDiff className="w-3 h-3 text-indigo-300" />
                        <span>Diff</span>
                      </button>
                    )}
                    <button
                      type="button"
                      disabled={Boolean(busyKey)}
                      onClick={runApplyAllRepos}
                      className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-emerald-600 hover:bg-emerald-500 disabled:opacity-40 text-white text-[11px] font-medium transition"
                    >
                      {busyKey === '__all_apply__' ? (
                        <Loader2 className="w-3 h-3 animate-spin" />
                      ) : (
                        <CheckCircle2 className="w-3 h-3" />
                      )}
                      <span>{isMultiRepo ? `Apply All (${sections.length} repos)` : 'Apply All'}</span>
                    </button>
                    {confirmRevertKey === '__all__' ? (
                      <div className="inline-flex items-center gap-1 bg-rose-950/70 border border-rose-500/40 rounded-md px-1.5 py-0.5 text-[11px]">
                        <span className="text-rose-200">全件元に戻す?</span>
                        <button
                          type="button"
                          disabled={Boolean(busyKey)}
                          onClick={runRevertAllRepos}
                          className="px-1.5 py-0.5 rounded bg-rose-600 hover:bg-rose-500 text-white font-medium"
                        >
                          実行
                        </button>
                        <button
                          type="button"
                          onClick={() => setConfirmRevertKey(null)}
                          className="px-1 text-slate-300 hover:text-white"
                        >
                          取消
                        </button>
                      </div>
                    ) : (
                      <button
                        type="button"
                        disabled={Boolean(busyKey)}
                        onClick={() => setConfirmRevertKey('__all__')}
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
            {renderNotice()}

            {/* File list (single repo or multi-repo grouped) */}
            {expanded && singleRepo && renderFileRows(singleRepo, false)}
            {expanded && isMultiRepo && renderMultiRepoSections(false)}
          </div>
        </div>
      )}

      {/* Highlighted Diff Modal */}
      {diffModal !== null && activeDiffRepo && activeDiffRepo.visibleFiles.length > 0 && (
        <CodeDiffModal
          files={activeDiffRepo.visibleFiles}
          initialPath={diffModal.path}
          autoCommit={autoCommit}
          busyPath={
            busyKey.startsWith(`${activeDiffRepo.key}::`)
              ? busyKey.slice(`${activeDiffRepo.key}::`.length)
              : busyKey || undefined
          }
          onApplyFile={(p) =>
            runApply(
              activeDiffRepo.workDir,
              [p],
              `${activeDiffRepo.key}::${p}`,
              isMultiRepo ? activeDiffRepo.label : undefined
            )
          }
          onRevertFile={(p) =>
            runRevert(
              activeDiffRepo.workDir,
              [p],
              `${activeDiffRepo.key}::${p}`,
              isMultiRepo ? activeDiffRepo.label : undefined
            )
          }
          onClose={() => setDiffModal(null)}
        />
      )}
    </>
  );
}
