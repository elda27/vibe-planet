import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertCircle,
  ChevronRight,
  CornerLeftUp,
  File,
  Folder,
  FolderGit2,
  Loader2,
  RefreshCw,
} from 'lucide-react';
import { Agent, BrowseDirResult, apiFetch } from '../api/client';

interface Props {
  label?: string;
  value: string;
  onChange: (nextPath: string) => void;
  onSelectFolderName?: (folderName: string) => void;
  agents: Agent[];
  selectedAgentId?: string;
  placeholder?: string;
}

function formatSize(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

export function LocalPathPicker({
  label = 'Local Repo Path on Agent Host',
  value,
  onChange,
  onSelectFolderName,
  agents,
  selectedAgentId,
  placeholder,
}: Props) {
  const [result, setResult] = useState<BrowseDirResult | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [reloadTick, setReloadTick] = useState(0);
  const reqIdRef = useRef(0);

  const targetAgent = useMemo(() => {
    if (selectedAgentId) {
      return agents.find((a) => a.id === selectedAgentId) || null;
    }
    return agents.find((a) => a.status === 'online') || null;
  }, [agents, selectedAgentId]);

  const isOnline = targetAgent?.status === 'online';

  const allowedRoots = useMemo(() => {
    const fromRes = result?.allowed_roots || [];
    const fromAgent = targetAgent?.allowed_roots || [];
    const merged = fromRes.length > 0 ? fromRes : fromAgent;
    return Array.from(new Set(merged.filter(Boolean)));
  }, [result?.allowed_roots, targetAgent?.allowed_roots]);

  const fetchDir = useCallback(
    async (agentId: string, pathStr: string) => {
      const id = ++reqIdRef.current;
      setLoading(true);
      setError('');
      try {
        const qs = new URLSearchParams();
        if (pathStr.trim()) qs.set('path', pathStr.trim());
        const res = await apiFetch<BrowseDirResult>(
          `/api/v1/agents/${agentId}/fs/list${qs.toString() ? `?${qs.toString()}` : ''}`
        );
        if (id !== reqIdRef.current) return;
        setResult(res);
        setError('');
      } catch (e: any) {
        if (id !== reqIdRef.current) return;
        setResult(null);
        setError(e.message || 'フォルダの読み込みに失敗しました');
      } finally {
        if (id === reqIdRef.current) {
          setLoading(false);
        }
      }
    },
    []
  );

  useEffect(() => {
    if (!targetAgent || !isOnline) {
      setResult(null);
      setLoading(false);
      setError('');
      return;
    }
    const timer = window.setTimeout(() => {
      fetchDir(targetAgent.id, value);
    }, 200);
    return () => window.clearTimeout(timer);
  }, [targetAgent, isOnline, value, reloadTick, fetchDir]);

  const handleSelectDir = (dirPath: string, dirName: string) => {
    onChange(dirPath);
    if (onSelectFolderName && dirName && dirName !== '.git') {
      onSelectFolderName(dirName);
    }
  };

  const defaultPlaceholder =
    placeholder ||
    (allowedRoots[0] ? `${allowedRoots[0]}/my-repo` : '/home/user/workspace/my-repo');

  return (
    <div className="space-y-2">
      <div className="flex items-center justify-between gap-2">
        <label className="block text-xs text-slate-400">{label}</label>
        {targetAgent && (
          <span className="text-[10px] font-mono text-slate-500 truncate max-w-[180px]">
            {targetAgent.name} ({targetAgent.status})
          </span>
        )}
      </div>

      <div className="relative flex items-center gap-1.5">
        <input
          value={value}
          onChange={(e) => onChange(e.target.value)}
          placeholder={defaultPlaceholder}
          spellCheck={false}
          autoComplete="off"
          className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-sm font-mono text-slate-100 placeholder:text-slate-500 focus:outline-none focus:border-indigo-500"
        />
        {isOnline && (
          <button
            type="button"
            onClick={() => setReloadTick((v) => v + 1)}
            className="p-2 rounded-lg bg-slate-950 hover:bg-slate-800 border border-slate-700 text-slate-400 hover:text-slate-200 shrink-0 transition"
            title="フォルダ内容を再読み込み"
          >
            <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin text-indigo-400' : ''}`} />
          </button>
        )}
      </div>

      {/* Quick-jump pills for agent allowed roots */}
      {allowedRoots.length > 0 && (
        <div className="flex flex-wrap items-center gap-1">
          {allowedRoots.map((root) => (
            <button
              key={root}
              type="button"
              onClick={() => onChange(root)}
              className={`text-[10px] px-2 py-0.5 rounded-md border font-mono transition truncate max-w-full ${
                value.trim().replace(/\/+$/, '') === root.replace(/\/+$/, '')
                  ? 'bg-indigo-600/25 border-indigo-500/50 text-indigo-200'
                  : 'bg-slate-950 border-slate-800 text-slate-400 hover:text-slate-200 hover:border-slate-700'
              }`}
              title={`開く: ${root}`}
            >
              {root}
            </button>
          ))}
        </div>
      )}

      {/* Live Folder & File Preview Panel */}
      {!targetAgent || !isOnline ? (
        <div className="rounded-lg bg-slate-950/70 border border-slate-800 px-3 py-2 text-[11px] text-slate-500">
          オンラインのエージェントが選択されると、フォルダ内のファイル一覧をここに表示します。
        </div>
      ) : (
        <div className="rounded-xl bg-slate-950/90 border border-slate-800 overflow-hidden">
          {/* Preview Header */}
          <div className="px-2.5 py-1.5 bg-slate-900/90 border-b border-slate-800 flex items-center justify-between gap-2 text-[11px]">
            <div className="flex items-center gap-1.5 min-w-0 flex-1">
              {result?.parent_path && (
                <button
                  type="button"
                  onClick={() => onChange(result.parent_path!)}
                  className="inline-flex items-center gap-0.5 px-1.5 py-0.5 rounded bg-slate-800 hover:bg-slate-700 text-slate-300 shrink-0 transition"
                  title={`上の階層へ: ${result.parent_path}`}
                >
                  <CornerLeftUp className="w-3 h-3" /> ..
                </button>
              )}
              <span className="font-mono text-slate-300 truncate" title={result?.path || value}>
                {result?.path || value || 'Loading...'}
              </span>
              {result?.is_git_repo && (
                <span className="inline-flex items-center gap-0.5 px-1.5 py-0.2 rounded bg-emerald-500/15 border border-emerald-500/35 text-emerald-300 text-[10px] shrink-0">
                  <FolderGit2 className="w-2.5 h-2.5" /> Git
                </span>
              )}
              {result?.filter_prefix && (
                <span className="px-1.5 py-0.2 rounded bg-indigo-500/15 border border-indigo-500/30 text-indigo-300 text-[10px] font-mono shrink-0">
                  {result.filter_prefix}*
                </span>
              )}
            </div>
            <div className="flex items-center gap-1.5 text-[10px] text-slate-500 shrink-0">
              {loading && <Loader2 className="w-3 h-3 animate-spin text-indigo-400" />}
              {result && (
                <span>
                  {result.entries.length}
                  {result.truncated ? '+' : ''} items
                </span>
              )}
            </div>
          </div>

          {/* Preview Body */}
          {error ? (
            <div className="px-3 py-2.5 text-[11px] text-amber-300/90 flex items-start gap-2">
              <AlertCircle className="w-3.5 h-3.5 shrink-0 mt-0.5 text-amber-400" />
              <span className="break-words">{error}</span>
            </div>
          ) : loading && !result ? (
            <div className="px-3 py-4 flex items-center justify-center gap-2 text-xs text-slate-500">
              <Loader2 className="w-3.5 h-3.5 animate-spin text-indigo-400" />
              フォルダ内のファイルを読み込み中...
            </div>
          ) : result && result.entries.length === 0 ? (
            <div className="px-3 py-4 text-center text-[11px] text-slate-500">
              {result.filter_prefix
                ? `「${result.filter_prefix}」に一致するファイル・フォルダがありません`
                : 'このフォルダ内にファイルはありません'}
            </div>
          ) : (
            <div className="max-h-48 overflow-y-auto divide-y divide-slate-800/50">
              {(result?.entries || []).map((entry) =>
                entry.is_dir ? (
                  <button
                    key={entry.path}
                    type="button"
                    onClick={() => handleSelectDir(entry.path, entry.name)}
                    className="w-full px-2.5 py-1.5 flex items-center justify-between gap-2 text-left hover:bg-indigo-600/15 transition group"
                    title={entry.path}
                  >
                    <div className="flex items-center gap-2 min-w-0">
                      {entry.is_git_repo ? (
                        <FolderGit2 className="w-3.5 h-3.5 text-emerald-400 shrink-0" />
                      ) : (
                        <Folder className="w-3.5 h-3.5 text-indigo-400 shrink-0" />
                      )}
                      <span className="text-xs font-mono text-slate-200 group-hover:text-white truncate">
                        {entry.name}/
                      </span>
                      {entry.is_git_repo && (
                        <span className="text-[9px] px-1 py-0.2 rounded bg-emerald-500/15 text-emerald-300 border border-emerald-500/30 shrink-0">
                          git
                        </span>
                      )}
                    </div>
                    <ChevronRight className="w-3.5 h-3.5 text-slate-600 group-hover:text-indigo-300 shrink-0" />
                  </button>
                ) : (
                  <div
                    key={entry.path}
                    className="px-2.5 py-1.5 flex items-center justify-between gap-2 text-slate-400"
                    title={entry.path}
                  >
                    <div className="flex items-center gap-2 min-w-0">
                      <File className="w-3.5 h-3.5 text-slate-500 shrink-0" />
                      <span className="text-xs font-mono text-slate-300 truncate">{entry.name}</span>
                    </div>
                    <span className="text-[10px] font-mono text-slate-500 shrink-0">
                      {formatSize(entry.size)}
                    </span>
                  </div>
                )
              )}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
