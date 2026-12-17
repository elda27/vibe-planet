import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertCircle,
  ChevronDown,
  ChevronRight,
  Clock,
  CornerLeftUp,
  Folder,
  FolderGit2,
  FolderOpen,
  GitBranch,
  Loader2,
  X,
} from 'lucide-react';
import {
  Agent,
  BrowseDirEntry,
  BrowseDirResult,
  GitWorktreeInfo,
  GitWorktreeListResult,
  apiFetch,
} from '../api/client';

export interface WorkDirSuggestion {
  path: string;
  label?: string;
  kind?: 'project' | 'recent' | 'root';
}

interface CandidateItem {
  id: string;
  path: string;
  displayName: string;
  subtitle?: string;
  badge?: string;
  isGitRepo?: boolean;
  isHidden?: boolean;
  source: 'fs' | 'quick';
  kind?: 'project' | 'recent' | 'root';
}

interface Props {
  value: string;
  onChange: (nextPath: string) => void;
  agent: Agent | null;
  recentDirs?: WorkDirSuggestion[];
  placeholder?: string;
  ariaLabel?: string;
  className?: string;
  inputClassName?: string;
  size?: 'sm' | 'md';
}

function normalizePath(p: string): string {
  const trimmed = p.trim();
  if (trimmed === '/') return '/';
  return trimmed.replace(/\/+$/, '');
}

function basenameOf(p: string): string {
  const clean = normalizePath(p);
  if (!clean || clean === '/') return clean || '/';
  const parts = clean.split('/').filter(Boolean);
  return parts[parts.length - 1] || clean;
}

export function WorkDirAutocomplete({
  value,
  onChange,
  agent,
  recentDirs = [],
  placeholder,
  ariaLabel = 'Working directory',
  className = '',
  inputClassName = '',
  size = 'sm',
}: Props) {
  const [open, setOpen] = useState(false);
  const [result, setResult] = useState<BrowseDirResult | null>(null);
  const [detectedWorktrees, setDetectedWorktrees] = useState<GitWorktreeInfo[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [activeIdx, setActiveIdx] = useState(-1);

  const containerRef = useRef<HTMLDivElement | null>(null);
  const inputRef = useRef<HTMLInputElement | null>(null);
  const listRef = useRef<HTMLDivElement | null>(null);
  const reqIdRef = useRef(0);
  const immediateFetchRef = useRef(false);
  const dirCacheRef = useRef<Map<string, BrowseDirEntry[]>>(new Map());

  const isOnline = agent?.status === 'online';

  const allowedRoots = useMemo(() => {
    const fromRes = result?.allowed_roots || [];
    const fromAgent = agent?.allowed_roots || [];
    const merged = fromRes.length > 0 ? fromRes : fromAgent;
    return Array.from(new Set(merged.map((r) => r.trim()).filter(Boolean)));
  }, [result?.allowed_roots, agent?.allowed_roots]);

  // Reset cached browse result when agent changes
  useEffect(() => {
    setResult(null);
    setDetectedWorktrees([]);
    setError('');
    setLoading(false);
    dirCacheRef.current.clear();
  }, [agent?.id]);

  // Close on outside click/tap
  useEffect(() => {
    if (!open) return;
    const onPointerDown = (e: MouseEvent | TouchEvent) => {
      if (containerRef.current && !containerRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    document.addEventListener('mousedown', onPointerDown);
    document.addEventListener('touchstart', onPointerDown, { passive: true });
    return () => {
      document.removeEventListener('mousedown', onPointerDown);
      document.removeEventListener('touchstart', onPointerDown);
    };
  }, [open]);

  const fetchDir = useCallback(
    async (agentId: string, pathStr: string, roots: string[]) => {
      const id = ++reqIdRef.current;
      const trimmed = pathStr.trim();
      const isRelative = Boolean(trimmed) && !trimmed.startsWith('/') && !trimmed.startsWith('~');

      // When user types a strict prefix of an allowed root (e.g. "/home/us" for "/home/user/workspace"),
      // synthesize matching roots immediately (also works with older agent binaries).
      if (trimmed.startsWith('/') && roots.length > 0) {
        const cleanReq = normalizePath(trimmed).toLowerCase();
        const insideAnyRoot = roots.some((r) => {
          const nr = normalizePath(r).toLowerCase();
          return cleanReq === nr || cleanReq.startsWith(`${nr}/`);
        });
        if (!insideAnyRoot) {
          const matchingRoots = roots.filter((r) =>
            normalizePath(r).toLowerCase().startsWith(cleanReq)
          );
          if (matchingRoots.length > 0) {
            setResult({
              path: trimmed,
              exists: false,
              filter_prefix: trimmed,
              allowed_roots: roots,
              entries: matchingRoots.map((r) => ({
                name: r,
                path: r,
                is_dir: true,
                is_git_repo: false,
                size: 0,
              })),
            });
            setError('');
            setLoading(false);
            return;
          }
        }
      }

      setLoading(true);
      setError('');
      try {
        const qs = new URLSearchParams();
        // For relative folder names (e.g. "vibe"), list default root and filter client-side
        // so both old and new agent binaries return candidates seamlessly.
        if (trimmed && !isRelative) {
          qs.set('path', trimmed);
        }
        const res = await apiFetch<BrowseDirResult>(
          `/api/v1/agents/${agentId}/fs/list${qs.toString() ? `?${qs.toString()}` : ''}`
        );
        if (id !== reqIdRef.current) return;

        if (res.exists && !res.filter_prefix && res.path) {
          dirCacheRef.current.set(normalizePath(res.path), res.entries || []);
        }

        // If typing a partial folder name and agent returned no prefix matches,
        // fall back to full parent directory listing (cached or fetched) so substring matches still show.
        if (!isRelative && !res.exists && res.filter_prefix && res.path) {
          const parentNorm = normalizePath(res.path);
          let parentEntries = dirCacheRef.current.get(parentNorm);
          if (!parentEntries && (res.entries || []).length === 0) {
            try {
              const parentQs = new URLSearchParams({ path: res.path });
              const parentRes = await apiFetch<BrowseDirResult>(
                `/api/v1/agents/${agentId}/fs/list?${parentQs.toString()}`
              );
              if (id !== reqIdRef.current) return;
              if (parentRes.exists && parentRes.path) {
                parentEntries = parentRes.entries || [];
                dirCacheRef.current.set(normalizePath(parentRes.path), parentEntries);
              }
            } catch {
              // ignore parent fallback errors
            }
          }
          if (parentEntries && (res.entries || []).length === 0) {
            const q = res.filter_prefix.toLowerCase();
            const subMatches = parentEntries.filter((e) => e.name.toLowerCase().includes(q));
            if (subMatches.length > 0) {
              res.entries = subMatches;
            }
          }
        }

        if (isRelative) {
          const q = trimmed.toLowerCase();
          const allDirs = (res.entries || []).filter((e) => e.is_dir);
          const filtered = allDirs.filter((e) => e.name.toLowerCase().includes(q));
          filtered.sort((a, b) => {
            const pa = a.name.toLowerCase().startsWith(q) ? 0 : 1;
            const pb = b.name.toLowerCase().startsWith(q) ? 0 : 1;
            if (pa !== pb) return pa - pb;
            return a.name.toLowerCase().localeCompare(b.name.toLowerCase());
          });
          setResult({
            ...res,
            filter_prefix: trimmed,
            entries: filtered,
          });
        } else {
          setResult(res);
        }
        setError('');
      } catch (e: any) {
        if (id !== reqIdRef.current) return;
        setResult(null);
        setError(e?.message || 'フォルダの読み込みに失敗しました');
      } finally {
        if (id === reqIdRef.current) {
          setLoading(false);
        }
      }
    },
    []
  );

  useEffect(() => {
    if (!open || !agent || !isOnline) {
      return;
    }
    const delay = immediateFetchRef.current ? 0 : 140;
    immediateFetchRef.current = false;
    const timer = window.setTimeout(() => {
      fetchDir(agent.id, value, agent.allowed_roots || []);
    }, delay);
    return () => window.clearTimeout(timer);
  }, [open, agent, isOnline, value, fetchDir]);

  useEffect(() => {
    if (!open || !agent || !isOnline) {
      return;
    }
    const probePath = (result?.is_git_repo && result.path) || (value.trim().startsWith('/') ? value.trim() : '');
    if (!probePath) {
      setDetectedWorktrees([]);
      return;
    }
    let cancelled = false;
    apiFetch<GitWorktreeListResult>(
      `/api/v1/agents/${encodeURIComponent(agent.id)}/git/worktrees?work_dir=${encodeURIComponent(probePath)}`
    )
      .then((res) => {
        if (cancelled) return;
        if (res.is_git_repo && Array.isArray(res.worktrees) && res.worktrees.length > 0) {
          setDetectedWorktrees(res.worktrees);
        } else {
          setDetectedWorktrees([]);
        }
      })
      .catch(() => {
        if (!cancelled) setDetectedWorktrees([]);
      });
    return () => {
      cancelled = true;
    };
  }, [open, agent?.id, isOnline, result?.is_git_repo, result?.path, value]);

  const { fsCandidates, quickCandidates, allCandidates } = useMemo(() => {
    const seen = new Set<string>();
    const fsList: CandidateItem[] = [];

    if (result?.entries) {
      const dirs = result.entries.filter((e) => e.is_dir && e.name !== '.git');
      // Sort visible folders before dotfiles (preserving backend relevance order within each group)
      const visibleDirs = dirs.filter((d) => !d.name.startsWith('.'));
      const hiddenDirs = dirs.filter((d) => d.name.startsWith('.'));
      for (const entry of [...visibleDirs, ...hiddenDirs]) {
        const norm = normalizePath(entry.path);
        if (!norm || seen.has(norm)) continue;
        seen.add(norm);
        const isFullPathName = entry.name === entry.path;
        fsList.push({
          id: `fs:${norm}`,
          path: entry.path,
          displayName: isFullPathName ? entry.path : `${entry.name}/`,
          subtitle: isFullPathName ? undefined : entry.path,
          isGitRepo: entry.is_git_repo,
          isHidden: entry.name.startsWith('.'),
          source: 'fs',
        });
      }
    }

    const q = value.trim().toLowerCase();
    const quickList: CandidateItem[] = [];
    const combinedQuick: WorkDirSuggestion[] = [
      ...recentDirs,
      ...allowedRoots.map((root) => ({ path: root, kind: 'root' as const })),
    ];

    for (const item of combinedQuick) {
      const norm = normalizePath(item.path);
      if (!norm || seen.has(norm)) continue;
      if (q) {
        const pathMatch = norm.toLowerCase().includes(q);
        const labelMatch = (item.label || '').toLowerCase().includes(q);
        if (!pathMatch && !labelMatch) continue;
      }
      seen.add(norm);
      quickList.push({
        id: `quick:${norm}`,
        path: norm,
        displayName: item.kind === 'root' ? norm : basenameOf(norm),
        subtitle: item.kind === 'root' ? undefined : norm,
        badge:
          item.label ||
          (item.kind === 'root' ? 'root' : item.kind === 'recent' ? 'recent' : undefined),
        source: 'quick',
        kind: item.kind,
      });
      if (quickList.length >= 8) break;
    }

    return {
      fsCandidates: fsList,
      quickCandidates: quickList,
      allCandidates: [...fsList, ...quickList],
    };
  }, [result, recentDirs, allowedRoots, value]);

  // Reset active highlight when candidates change
  useEffect(() => {
    setActiveIdx(-1);
  }, [value, result]);

  // Scroll highlighted item into view
  useEffect(() => {
    if (activeIdx < 0 || !listRef.current) return;
    const el = listRef.current.querySelector<HTMLElement>(`[data-cand-idx="${activeIdx}"]`);
    if (el) {
      el.scrollIntoView({ block: 'nearest' });
    }
  }, [activeIdx]);

  const handleSelect = (dirPath: string) => {
    onChange(dirPath);
    setOpen(false);
    setActiveIdx(-1);
  };

  const handleDrillInto = (dirPath: string) => {
    const clean = normalizePath(dirPath);
    const next = clean === '/' ? '/' : `${clean}/`;
    immediateFetchRef.current = true;
    onChange(next);
    setOpen(true);
    setActiveIdx(-1);
    inputRef.current?.focus();
  };

  const handleNavigateDir = (dirPath: string) => {
    immediateFetchRef.current = true;
    onChange(dirPath);
    setOpen(true);
    setActiveIdx(-1);
    inputRef.current?.focus();
  };

  const handleKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Escape') {
      if (open) {
        e.preventDefault();
        setOpen(false);
        setActiveIdx(-1);
      }
      return;
    }

    if (e.key === 'ArrowDown') {
      e.preventDefault();
      if (!open) {
        immediateFetchRef.current = true;
        setOpen(true);
        return;
      }
      if (allCandidates.length > 0) {
        setActiveIdx((prev) => (prev + 1) % allCandidates.length);
      }
      return;
    }

    if (e.key === 'ArrowUp') {
      e.preventDefault();
      if (!open) {
        immediateFetchRef.current = true;
        setOpen(true);
        return;
      }
      if (allCandidates.length > 0) {
        setActiveIdx((prev) => (prev <= 0 ? allCandidates.length - 1 : prev - 1));
      }
      return;
    }

    if (e.key === 'Tab' && open && allCandidates.length > 0) {
      const target = allCandidates[activeIdx >= 0 ? activeIdx : 0];
      if (target) {
        e.preventDefault();
        handleDrillInto(target.path);
      }
      return;
    }

    if (e.key === 'Enter' && open && activeIdx >= 0 && allCandidates[activeIdx]) {
      e.preventDefault();
      handleSelect(allCandidates[activeIdx].path);
    }
  };

  const currentExistsAsGit =
    Boolean(result?.exists && result?.is_git_repo) &&
    normalizePath(result?.path || '') === normalizePath(value);

  const defaultPlaceholder =
    placeholder ||
    (allowedRoots[0] ? `Dir: ${allowedRoots[0]} (optional)` : 'Working directory (optional)');

  const sizeClasses =
    size === 'md'
      ? 'rounded-xl pl-8 pr-14 py-2 text-base sm:text-xs'
      : 'rounded-lg pl-7 pr-12 py-1.5 text-xs';

  const renderCandidateRow = (item: CandidateItem, idx: number) => {
    const isActive = idx === activeIdx;
    const isSelected = normalizePath(value) === normalizePath(item.path);

    return (
      <div
        key={item.id}
        data-cand-idx={idx}
        onMouseEnter={() => setActiveIdx(idx)}
        className={`flex items-center gap-1 px-2 py-1.5 transition ${
          isActive
            ? 'bg-indigo-600/25 text-white'
            : isSelected
              ? 'bg-indigo-500/10 text-indigo-100'
              : 'hover:bg-slate-800/80 text-slate-200'
        }`}
      >
        <button
          type="button"
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => handleSelect(item.path)}
          className="flex-1 min-w-0 flex items-center gap-2 text-left"
          title={item.path}
        >
          {item.isGitRepo ? (
            <FolderGit2 className="w-3.5 h-3.5 text-emerald-400 shrink-0" />
          ) : item.kind === 'recent' ? (
            <Clock className="w-3.5 h-3.5 text-slate-400 shrink-0" />
          ) : item.kind === 'root' ? (
            <FolderOpen className="w-3.5 h-3.5 text-indigo-400 shrink-0" />
          ) : (
            <Folder
              className={`w-3.5 h-3.5 shrink-0 ${
                item.isHidden ? 'text-slate-500' : 'text-indigo-400'
              }`}
            />
          )}

          <div className="min-w-0 flex-1">
            <div className="flex items-center gap-1.5 min-w-0">
              <span
                className={`text-xs font-mono truncate ${
                  item.isHidden ? 'text-slate-400' : 'text-slate-100'
                }`}
              >
                {item.displayName}
              </span>
              {item.isGitRepo && (
                <span className="text-[9px] px-1 py-0.2 rounded bg-emerald-500/15 text-emerald-300 border border-emerald-500/30 shrink-0">
                  git
                </span>
              )}
              {item.badge && (
                <span className="text-[9px] px-1.5 py-0.2 rounded bg-slate-800 text-slate-400 border border-slate-700/80 shrink-0 max-w-[110px] truncate">
                  {item.badge}
                </span>
              )}
            </div>
            {item.subtitle && (
              <div className="text-[10px] font-mono text-slate-500 truncate">{item.subtitle}</div>
            )}
          </div>
        </button>

        {isOnline && (
          <button
            type="button"
            onMouseDown={(e) => e.preventDefault()}
            onClick={() => handleDrillInto(item.path)}
            className="p-1 rounded text-slate-500 hover:text-indigo-300 hover:bg-indigo-500/15 shrink-0 transition"
            title={`このフォルダの中を表示: ${item.path}/ (Tab)`}
            aria-label={`${item.displayName} のサブフォルダを表示`}
          >
            <ChevronRight className="w-3.5 h-3.5" />
          </button>
        )}
      </div>
    );
  };

  return (
    <div ref={containerRef} className={`relative ${className}`}>
      <div className="relative flex items-center">
        <span className="pointer-events-none absolute left-2.5 flex items-center text-slate-500">
          {currentExistsAsGit ? (
            <FolderGit2 className="w-3.5 h-3.5 text-emerald-400" />
          ) : (
            <Folder className="w-3.5 h-3.5 text-slate-500" />
          )}
        </span>

        <input
          ref={inputRef}
          value={value}
          onFocus={() => {
            if (!open) {
              immediateFetchRef.current = true;
              setOpen(true);
            }
            // Keep input + dropdown visible above mobile soft keyboards
            window.setTimeout(() => {
              inputRef.current?.scrollIntoView({ block: 'center', behavior: 'smooth' });
            }, 120);
          }}
          onChange={(e) => {
            onChange(e.target.value);
            if (!open) setOpen(true);
          }}
          onKeyDown={handleKeyDown}
          placeholder={defaultPlaceholder}
          aria-label={ariaLabel}
          spellCheck={false}
          autoComplete="off"
          autoCorrect="off"
          autoCapitalize="off"
          role="combobox"
          aria-expanded={open}
          aria-autocomplete="list"
          className={`w-full bg-slate-950 border border-slate-700 font-mono text-slate-200 placeholder:text-slate-500 focus:outline-none focus:border-indigo-500 ${sizeClasses} ${inputClassName}`}
        />

        <div className="absolute right-1.5 flex items-center gap-0.5">
          {loading && open && <Loader2 className="w-3 h-3 animate-spin text-indigo-400 mr-0.5" />}
          {value && (
            <button
              type="button"
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => {
                immediateFetchRef.current = true;
                onChange('');
                setOpen(true);
                inputRef.current?.focus();
              }}
              className="p-1 rounded text-slate-500 hover:text-slate-200 hover:bg-slate-800 transition"
              title="パスをクリア"
              aria-label="パスをクリア"
            >
              <X className="w-3 h-3" />
            </button>
          )}
          <button
            type="button"
            onMouseDown={(e) => e.preventDefault()}
            onClick={() => {
              if (!open) {
                immediateFetchRef.current = true;
                setOpen(true);
                inputRef.current?.focus();
              } else {
                setOpen(false);
              }
            }}
            className="p-1 rounded text-slate-500 hover:text-slate-200 hover:bg-slate-800 transition"
            title="作業フォルダ候補を表示"
            aria-label="作業フォルダ候補を表示"
          >
            <ChevronDown className={`w-3.5 h-3.5 transition-transform ${open ? 'rotate-180 text-indigo-400' : ''}`} />
          </button>
        </div>
      </div>

      {open && (
        <div className="absolute left-0 right-0 top-full mt-1.5 z-40 rounded-xl bg-slate-900 border border-slate-700/90 shadow-2xl shadow-black/60 overflow-hidden">
          {/* Header: current browsed path & parent navigation */}
          {isOnline && (
            <div className="px-2.5 py-1.5 bg-slate-950/90 border-b border-slate-800 flex items-center justify-between gap-2 text-[11px]">
              <div className="flex items-center gap-1.5 min-w-0 flex-1">
                {result?.parent_path && (
                  <button
                    type="button"
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() => handleNavigateDir(result.parent_path!)}
                    className="inline-flex items-center gap-0.5 px-1.5 py-0.5 rounded bg-slate-800 hover:bg-slate-700 text-slate-300 shrink-0 transition"
                    title={`上の階層へ: ${result.parent_path}`}
                  >
                    <CornerLeftUp className="w-3 h-3" /> ..
                  </button>
                )}
                {result?.exists && result.path ? (
                  <button
                    type="button"
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() => handleSelect(result.path)}
                    className="font-mono text-slate-300 hover:text-white truncate text-left transition"
                    title={`このフォルダを選択: ${result.path}`}
                  >
                    {result.path}
                  </button>
                ) : (
                  <span
                    className="font-mono text-slate-300 truncate"
                    title={result?.path || value || allowedRoots[0] || ''}
                  >
                    {result?.path || value || allowedRoots[0] || 'フォルダを読み込み中...'}
                  </span>
                )}
                {result?.is_git_repo && (
                  <span className="inline-flex items-center gap-0.5 px-1.5 py-0.2 rounded bg-emerald-500/15 border border-emerald-500/35 text-emerald-300 text-[10px] shrink-0">
                    <FolderGit2 className="w-2.5 h-2.5" /> Git
                  </span>
                )}
                {result?.filter_prefix && result.filter_prefix !== result.path && (
                  <span className="px-1.5 py-0.2 rounded bg-indigo-500/15 border border-indigo-500/30 text-indigo-300 text-[10px] font-mono shrink-0">
                    {result.filter_prefix}*
                  </span>
                )}
              </div>
              {loading && <Loader2 className="w-3 h-3 animate-spin text-indigo-400 shrink-0" />}
            </div>
          )}

          {/* Quick-jump pills for agent allowed roots (skip redundant bar when already browsing sole root) */}
          {allowedRoots.length > 0 &&
            (allowedRoots.length > 1 ||
              !result?.path ||
              normalizePath(result.path) !== normalizePath(allowedRoots[0])) && (
              <div className="px-2.5 py-1.5 bg-slate-950/50 border-b border-slate-800/80 flex flex-wrap items-center gap-1">
                {allowedRoots.map((root) => {
                  const activeRoot = normalizePath(value) === normalizePath(root);
                  return (
                    <button
                      key={root}
                      type="button"
                      onMouseDown={(e) => e.preventDefault()}
                      onClick={() => handleNavigateDir(root)}
                      className={`inline-flex items-center gap-1 text-[10px] px-2 py-0.5 rounded-md border font-mono transition truncate max-w-full ${
                        activeRoot
                          ? 'bg-indigo-600/25 border-indigo-500/50 text-indigo-200'
                          : 'bg-slate-950 border-slate-800 text-slate-400 hover:text-slate-200 hover:border-slate-700'
                      }`}
                      title={`開く: ${root}`}
                    >
                      <FolderOpen className="w-2.5 h-2.5 shrink-0" />
                      <span className="truncate max-w-[200px]">{root}</span>
                    </button>
                  );
                })}
              </div>
            )}

          {/* Detected Git Worktrees for current repository */}
          {detectedWorktrees.length > 0 && (
            <div
              data-testid="workdir-detected-worktrees"
              className="px-2.5 py-2 bg-indigo-950/30 border-b border-slate-800/90 space-y-1.5"
            >
              <div className="text-[10px] font-medium text-indigo-300/90 uppercase tracking-wider flex items-center gap-1">
                <GitBranch className="w-3 h-3" />
                Git Worktrees ({detectedWorktrees.length})
              </div>
              <div className="flex flex-wrap gap-1">
                {detectedWorktrees.map((wt) => {
                  const activeWt = normalizePath(value) === normalizePath(wt.path);
                  return (
                    <button
                      key={wt.path}
                      type="button"
                      data-testid={`workdir-wt-option-${wt.branch || 'detached'}`}
                      onMouseDown={(e) => e.preventDefault()}
                      onClick={() => handleSelect(wt.path)}
                      title={wt.path}
                      className={`inline-flex items-center gap-1 px-2 py-0.5 rounded-md border text-[10px] font-mono transition max-w-full ${
                        activeWt
                          ? 'bg-indigo-600/30 border-indigo-400 text-indigo-100'
                          : 'bg-slate-950/80 border-slate-700/80 text-slate-300 hover:border-indigo-500/60 hover:text-white'
                      }`}
                    >
                      <GitBranch className="w-2.5 h-2.5 text-indigo-400 shrink-0" />
                      <span className="truncate max-w-[140px]">{wt.branch || '(detached)'}</span>
                      {wt.is_main && <span className="text-[9px] text-slate-400">main</span>}
                      {wt.dirty && <span className="w-1.5 h-1.5 rounded-full bg-amber-400 shrink-0" title="未コミット変更あり" />}
                    </button>
                  );
                })}
              </div>
            </div>
          )}

          {/* Candidate List */}
          <div ref={listRef} className="max-h-48 sm:max-h-56 overflow-y-auto">
            {loading && allCandidates.length === 0 ? (
              <div className="px-3 py-4 flex items-center justify-center gap-2 text-xs text-slate-500">
                <Loader2 className="w-3.5 h-3.5 animate-spin text-indigo-400" />
                フォルダ候補を読み込み中...
              </div>
            ) : allCandidates.length > 0 ? (
              <div className="divide-y divide-slate-800/50">
                {fsCandidates.map((item, idx) => renderCandidateRow(item, idx))}

                {quickCandidates.length > 0 && (
                  <>
                    {fsCandidates.length > 0 && (
                      <div className="px-2.5 py-1 bg-slate-950/70 text-[10px] font-medium text-slate-500 uppercase tracking-wider">
                        最近のフォルダ / プロジェクト
                      </div>
                    )}
                    {quickCandidates.map((item, qIdx) =>
                      renderCandidateRow(item, fsCandidates.length + qIdx)
                    )}
                  </>
                )}
              </div>
            ) : error ? (
              <div className="px-3 py-2.5 text-[11px] text-amber-300/90 flex items-start gap-2">
                <AlertCircle className="w-3.5 h-3.5 shrink-0 mt-0.5 text-amber-400" />
                <span className="break-words">{error}</span>
              </div>
            ) : !agent || !isOnline ? (
              <div className="px-3 py-3 text-center text-[11px] text-slate-500">
                オンラインのエージェントを選択するとフォルダ候補を表示します
              </div>
            ) : (
              <div className="px-3 py-3.5 text-center text-[11px] text-slate-500">
                {result?.filter_prefix
                  ? `「${result.filter_prefix}」に一致するフォルダがありません`
                  : 'このフォルダ内にサブフォルダはありません'}
              </div>
            )}
          </div>

          {/* Keyboard hint bar */}
          <div className="hidden sm:flex items-center justify-between px-2.5 py-1 bg-slate-950/80 border-t border-slate-800/80 text-[10px] text-slate-500">
            <span>↑↓ 選択 · Enter 決定 · Tab 中を開く</span>
            <span>Esc 閉じる</span>
          </div>
        </div>
      )}
    </div>
  );
}
