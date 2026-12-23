import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertCircle,
  ArrowLeft,
  AtSign,
  Check,
  ChevronDown,
  ChevronRight,
  Copy,
  FileCode2,
  Folder,
  FolderOpen,
  FolderTree,
  Loader2,
  Maximize2,
  Minimize2,
  RefreshCw,
  Search,
  X,
} from 'lucide-react';
import {
  BrowseDirEntry,
  BrowseDirResult,
  FileEntry,
  SearchFilesResponse,
  apiFetch,
} from '../api/client';
import { useMediaQuery } from '../utils/mediaQuery';

export interface ChatFilesTarget {
  agentId: string;
  workDir: string;
  label: string;
  subtitle: string;
  agentOnline: boolean;
  disabledReason?: string;
}

interface Props {
  open: boolean;
  visible?: boolean;
  desktopRightPane?: boolean;
  target: ChatFilesTarget | null;
  onClose: () => void;
  onInsertMention?: (relPath: string) => void;
}

interface ReadFileResponse {
  file_path: string;
  content: string;
  size: number;
}

function normalizePath(p: string): string {
  const s = p.replace(/\\/g, '/').replace(/\/+$/, '');
  return s || '/';
}

function toRelativePath(rootPath: string, fullPath: string): string {
  const root = normalizePath(rootPath);
  const full = normalizePath(fullPath);
  if (root === '/') {
    return full.replace(/^\/+/, '');
  }
  if (full === root) return '';
  if (full.startsWith(root + '/')) {
    return full.slice(root.length + 1);
  }
  return full;
}

function formatFileSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

export function ChatFilesDrawer({
  open,
  visible = true,
  desktopRightPane,
  target,
  onClose,
  onInsertMention,
}: Props) {
  const detectedDesktopRight = useMediaQuery('(min-width: 1024px)');
  const isRightPane = desktopRightPane ?? detectedDesktopRight;

  const [wide, setWide] = useState(false);
  const [resolvedRoot, setResolvedRoot] = useState('');
  const [rootEntries, setRootEntries] = useState<BrowseDirEntry[]>([]);
  const [rootLoading, setRootLoading] = useState(false);
  const [rootError, setRootError] = useState('');
  const [rootTruncated, setRootTruncated] = useState(false);

  const [expandedDirs, setExpandedDirs] = useState<Record<string, boolean>>({});
  const [dirChildren, setDirChildren] = useState<Record<string, BrowseDirEntry[]>>({});
  const [dirLoading, setDirLoading] = useState<Record<string, boolean>>({});
  const [dirErrors, setDirErrors] = useState<Record<string, string>>({});

  const [searchQuery, setSearchQuery] = useState('');
  const [searchResults, setSearchResults] = useState<FileEntry[]>([]);
  const [searchLoading, setSearchLoading] = useState(false);
  const [searchError, setSearchError] = useState('');
  const [searchTruncated, setSearchTruncated] = useState(false);

  const [selectedFile, setSelectedFile] = useState<string | null>(null);
  const [fileContent, setFileContent] = useState('');
  const [fileSize, setFileSize] = useState(0);
  const [fileLoading, setFileLoading] = useState(false);
  const [fileError, setFileError] = useState('');
  const [copied, setCopied] = useState(false);

  const fetchGenRef = useRef(0);
  const fileReqGenRef = useRef(0);

  const agentId = target?.agentId || '';
  const workDir = target?.workDir || '';
  const agentOnline = Boolean(target?.agentOnline);
  const effectiveRoot = resolvedRoot || workDir;

  const loadRoot = useCallback(async () => {
    if (!agentId || !agentOnline) return;
    const gen = ++fetchGenRef.current;
    setRootLoading(true);
    setRootError('');
    try {
      const qs = new URLSearchParams();
      if (workDir) qs.set('path', workDir);
      const res = await apiFetch<BrowseDirResult>(
        `/api/v1/agents/${agentId}/fs/list?${qs.toString()}`
      );
      if (fetchGenRef.current !== gen) return;
      setResolvedRoot(res.path || workDir);
      setRootEntries(res.entries || []);
      setRootTruncated(Boolean(res.truncated));
    } catch (e: any) {
      if (fetchGenRef.current !== gen) return;
      setRootEntries([]);
      setRootError(e?.message || 'ファイル一覧の取得に失敗しました');
    } finally {
      if (fetchGenRef.current === gen) {
        setRootLoading(false);
      }
    }
  }, [agentId, workDir, agentOnline]);

  // Reset & reload when target changes or drawer opens
  useEffect(() => {
    setResolvedRoot('');
    setRootEntries([]);
    setRootError('');
    setRootTruncated(false);
    setExpandedDirs({});
    setDirChildren({});
    setDirLoading({});
    setDirErrors({});
    setSearchQuery('');
    setSearchResults([]);
    setSearchError('');
    setSelectedFile(null);
    setFileContent('');
    setFileError('');
  }, [agentId, workDir]);

  useEffect(() => {
    if (!open || !visible || !agentId || !agentOnline) return;
    void loadRoot();
  }, [open, visible, agentId, workDir, agentOnline, loadRoot]);

  // Debounced search across the project
  useEffect(() => {
    if (!open || !visible || !agentId || !agentOnline) return;
    const q = searchQuery.trim();
    if (!q) {
      setSearchResults([]);
      setSearchError('');
      setSearchLoading(false);
      setSearchTruncated(false);
      return;
    }
    let cancelled = false;
    const timer = window.setTimeout(async () => {
      setSearchLoading(true);
      setSearchError('');
      try {
        const qs = new URLSearchParams({ q, limit: '80' });
        if (effectiveRoot) qs.set('work_dir', effectiveRoot);
        const res = await apiFetch<SearchFilesResponse>(
          `/api/v1/agents/${agentId}/files?${qs.toString()}`
        );
        if (cancelled) return;
        setSearchResults(res.entries || []);
        setSearchTruncated(Boolean(res.truncated));
      } catch (e: any) {
        if (cancelled) return;
        setSearchResults([]);
        setSearchError(e?.message || 'ファイル検索に失敗しました');
      } finally {
        if (!cancelled) setSearchLoading(false);
      }
    }, 180);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [open, visible, agentId, agentOnline, effectiveRoot, searchQuery]);

  // Close on Escape when mobile drawer is open
  useEffect(() => {
    if (!open || !visible || isRightPane) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, visible, isRightPane, onClose]);

  const toggleDirectory = useCallback(
    async (dirPath: string) => {
      const nextOpen = !expandedDirs[dirPath];
      setExpandedDirs((prev) => ({ ...prev, [dirPath]: nextOpen }));
      if (!nextOpen || dirChildren[dirPath] || dirLoading[dirPath] || !agentId || !agentOnline) {
        return;
      }
      setDirLoading((prev) => ({ ...prev, [dirPath]: true }));
      setDirErrors((prev) => ({ ...prev, [dirPath]: '' }));
      try {
        const qs = new URLSearchParams({ path: dirPath });
        const res = await apiFetch<BrowseDirResult>(
          `/api/v1/agents/${agentId}/fs/list?${qs.toString()}`
        );
        setDirChildren((prev) => ({ ...prev, [dirPath]: res.entries || [] }));
      } catch (e: any) {
        setDirErrors((prev) => ({
          ...prev,
          [dirPath]: e?.message || '読み込みに失敗しました',
        }));
      } finally {
        setDirLoading((prev) => ({ ...prev, [dirPath]: false }));
      }
    },
    [expandedDirs, dirChildren, dirLoading, agentId, agentOnline]
  );

  const openFilePreview = useCallback(
    async (relPath: string) => {
      if (!agentId || !agentOnline || !effectiveRoot || !relPath) return;
      const gen = ++fileReqGenRef.current;
      setSelectedFile(relPath);
      setFileContent('');
      setFileSize(0);
      setFileError('');
      setFileLoading(true);
      setCopied(false);
      try {
        const qs = new URLSearchParams({ work_dir: effectiveRoot, path: relPath });
        const res = await apiFetch<ReadFileResponse>(
          `/api/v1/agents/${agentId}/file?${qs.toString()}`
        );
        if (fileReqGenRef.current !== gen) return;
        setFileContent(res.content || '');
        setFileSize(res.size || 0);
      } catch (e: any) {
        if (fileReqGenRef.current !== gen) return;
        setFileError(e?.message || 'ファイルの読み込みに失敗しました');
      } finally {
        if (fileReqGenRef.current === gen) {
          setFileLoading(false);
        }
      }
    },
    [agentId, agentOnline, effectiveRoot]
  );

  const handleRefresh = useCallback(() => {
    setExpandedDirs({});
    setDirChildren({});
    setDirErrors({});
    void loadRoot();
    if (selectedFile) {
      void openFilePreview(selectedFile);
    }
  }, [loadRoot, selectedFile, openFilePreview]);

  const handleCopyContent = useCallback(async () => {
    try {
      await navigator.clipboard.writeText(fileContent);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1800);
    } catch {
      // ignore clipboard error
    }
  }, [fileContent]);

  const previewLines = useMemo(() => {
    if (!fileContent) return [];
    return fileContent.split('\n');
  }, [fileContent]);

  if (!open || !visible) return null;

  const renderTreeEntries = (entries: BrowseDirEntry[], depth: number) => {
    return entries.map((entry) => {
      const relPath = toRelativePath(effectiveRoot, entry.path) || entry.name;
      const isExpanded = Boolean(expandedDirs[entry.path]);
      const isLoadingDir = Boolean(dirLoading[entry.path]);
      const children = dirChildren[entry.path];
      const dirErr = dirErrors[entry.path];

      if (entry.is_dir) {
        return (
          <div key={entry.path}>
            <button
              type="button"
              data-testid={`chat-files-entry-${relPath}`}
              onClick={() => void toggleDirectory(entry.path)}
              style={{ paddingLeft: `${8 + depth * 14}px` }}
              className="w-full flex items-center gap-1.5 pr-2 py-1 text-left text-xs text-slate-200 hover:bg-slate-800/70 rounded transition group"
              title={entry.path}
            >
              {isLoadingDir ? (
                <Loader2 className="w-3.5 h-3.5 animate-spin text-indigo-400 shrink-0" />
              ) : isExpanded ? (
                <ChevronDown className="w-3.5 h-3.5 text-slate-500 shrink-0" />
              ) : (
                <ChevronRight className="w-3.5 h-3.5 text-slate-500 shrink-0" />
              )}
              {isExpanded ? (
                <FolderOpen className="w-3.5 h-3.5 text-amber-400/90 shrink-0" />
              ) : (
                <Folder className="w-3.5 h-3.5 text-amber-400/80 shrink-0" />
              )}
              <span className="truncate font-mono text-[11px]">{entry.name}</span>
            </button>
            {isExpanded && (
              <div>
                {dirErr ? (
                  <div
                    style={{ paddingLeft: `${24 + depth * 14}px` }}
                    className="py-1 pr-2 text-[10px] text-rose-300"
                  >
                    {dirErr}
                  </div>
                ) : children && children.length === 0 ? (
                  <div
                    style={{ paddingLeft: `${24 + depth * 14}px` }}
                    className="py-1 pr-2 text-[10px] text-slate-500 italic"
                  >
                    (空のフォルダ)
                  </div>
                ) : children ? (
                  renderTreeEntries(children, depth + 1)
                ) : null}
              </div>
            )}
          </div>
        );
      }

      const isSelected = selectedFile === relPath;
      return (
        <div
          key={entry.path}
          style={{ paddingLeft: `${22 + depth * 14}px` }}
          className={`flex items-center gap-1 pr-1.5 py-0.5 rounded transition group ${
            isSelected
              ? 'bg-indigo-600/25 text-indigo-100'
              : 'text-slate-300 hover:bg-slate-800/70 hover:text-white'
          }`}
        >
          <button
            type="button"
            data-testid={`chat-files-entry-${relPath}`}
            onClick={() => void openFilePreview(relPath)}
            className="flex-1 min-w-0 flex items-center gap-1.5 py-0.5 text-left"
            title={relPath}
          >
            <FileCode2 className="w-3.5 h-3.5 text-slate-400 shrink-0" />
            <span className="truncate font-mono text-[11px]">{entry.name}</span>
            <span className="ml-auto text-[10px] text-slate-500 shrink-0 tabular-nums">
              {formatFileSize(entry.size)}
            </span>
          </button>
          {onInsertMention && (
            <button
              type="button"
              onClick={(e) => {
                e.stopPropagation();
                onInsertMention(relPath);
              }}
              className="opacity-0 group-hover:opacity-100 focus:opacity-100 p-1 rounded text-slate-400 hover:text-indigo-300 hover:bg-indigo-500/15 transition shrink-0"
              title={`@${relPath} をチャット入力に挿入`}
              aria-label={`@${relPath} をチャット入力に挿入`}
            >
              <AtSign className="w-3 h-3" />
            </button>
          )}
        </div>
      );
    });
  };

  const panelContent = (
    <div
      data-testid="chat-files-drawer"
      className={`flex flex-col h-full bg-slate-950/95 border-l border-slate-800 text-slate-100 ${
        isRightPane
          ? wide
            ? 'w-[540px] xl:w-[640px]'
            : 'w-[340px] xl:w-[380px]'
          : 'w-full'
      } transition-[width] duration-150`}
    >
      {/* Header */}
      <div className="px-3 py-2 border-b border-slate-800 flex items-center justify-between gap-2 shrink-0 bg-slate-950">
        <div className="flex items-center gap-2 min-w-0">
          <FolderTree className="w-4 h-4 text-indigo-400 shrink-0" />
          <div className="min-w-0">
            <div className="text-xs font-semibold text-white truncate">
              ファイル一覧
            </div>
            {target && (
              <div
                className="text-[10px] font-mono text-slate-400 truncate"
                title={effectiveRoot || target.subtitle}
              >
                {target.label}
              </div>
            )}
          </div>
        </div>
        <div className="flex items-center gap-1 shrink-0">
          <button
            type="button"
            onClick={handleRefresh}
            disabled={!agentOnline || rootLoading}
            className="p-1.5 rounded-lg text-slate-400 hover:text-white hover:bg-slate-800 disabled:opacity-40 transition"
            title="ファイル一覧を再読み込み"
            aria-label="ファイル一覧を再読み込み"
          >
            <RefreshCw className={`w-3.5 h-3.5 ${rootLoading ? 'animate-spin text-indigo-400' : ''}`} />
          </button>
          {isRightPane && (
            <button
              type="button"
              onClick={() => setWide((v) => !v)}
              className="p-1.5 rounded-lg text-slate-400 hover:text-white hover:bg-slate-800 transition"
              title={wide ? 'パネル幅を戻す' : 'パネル幅を広げる'}
              aria-label={wide ? 'パネル幅を戻す' : 'パネル幅を広げる'}
            >
              {wide ? <Minimize2 className="w-3.5 h-3.5" /> : <Maximize2 className="w-3.5 h-3.5" />}
            </button>
          )}
          <button
            type="button"
            data-testid="chat-files-close"
            onClick={onClose}
            className="p-1.5 rounded-lg text-slate-400 hover:text-white hover:bg-slate-800 transition"
            title="閉じる"
            aria-label="閉じる"
          >
            <X className="w-3.5 h-3.5" />
          </button>
        </div>
      </div>

      {/* Body */}
      {!target || !agentOnline ? (
        <div className="flex-1 flex flex-col items-center justify-center p-6 text-center text-xs text-slate-400 gap-2">
          <AlertCircle className="w-5 h-5 text-slate-500" />
          <p>{target?.disabledReason || 'オンラインのエージェントとプロジェクトを選択してください。'}</p>
        </div>
      ) : selectedFile !== null ? (
        /* File Preview View */
        <div className="flex-1 flex flex-col min-h-0">
          <div className="px-2.5 py-1.5 border-b border-slate-800/80 bg-slate-900/60 flex items-center justify-between gap-2 shrink-0">
            <button
              type="button"
              data-testid="chat-files-back-to-list"
              onClick={() => setSelectedFile(null)}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-md text-[11px] text-slate-300 hover:text-white hover:bg-slate-800 transition shrink-0"
            >
              <ArrowLeft className="w-3.5 h-3.5" />
              一覧
            </button>
            <div className="min-w-0 flex-1 text-right">
              <div className="font-mono text-[11px] text-slate-200 truncate" title={selectedFile}>
                {selectedFile}
              </div>
              {!fileLoading && !fileError && (
                <div className="text-[10px] text-slate-500 tabular-nums">
                  {formatFileSize(fileSize)}
                </div>
              )}
            </div>
            <div className="flex items-center gap-1 shrink-0">
              {onInsertMention && (
                <button
                  type="button"
                  data-testid="chat-files-insert-mention"
                  onClick={() => onInsertMention(selectedFile)}
                  className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-indigo-600/20 hover:bg-indigo-600/35 border border-indigo-500/40 text-indigo-200 text-[11px] transition"
                  title={`@${selectedFile} をチャット入力に挿入`}
                >
                  <AtSign className="w-3 h-3" />
                  <span>参照</span>
                </button>
              )}
              <button
                type="button"
                onClick={() => void handleCopyContent()}
                disabled={fileLoading || Boolean(fileError)}
                className="p-1.5 rounded-md text-slate-400 hover:text-white hover:bg-slate-800 disabled:opacity-40 transition"
                title="内容をコピー"
                aria-label="内容をコピー"
              >
                {copied ? <Check className="w-3.5 h-3.5 text-emerald-400" /> : <Copy className="w-3.5 h-3.5" />}
              </button>
            </div>
          </div>

          <div className="flex-1 min-h-0 overflow-auto bg-slate-950">
            {fileLoading ? (
              <div className="flex items-center justify-center h-32 text-xs text-slate-400 gap-2">
                <Loader2 className="w-4 h-4 animate-spin text-indigo-400" />
                読み込み中...
              </div>
            ) : fileError ? (
              <div className="p-4 m-3 rounded-lg bg-rose-500/10 border border-rose-500/30 text-rose-200 text-xs flex items-start gap-2">
                <AlertCircle className="w-4 h-4 text-rose-400 shrink-0 mt-0.5" />
                <span className="break-all">{fileError}</span>
              </div>
            ) : (
              <pre
                data-testid="chat-files-preview"
                className="p-3 text-[11px] leading-5 font-mono text-slate-200 overflow-x-auto"
              >
                {previewLines.map((line, idx) => (
                  <div key={idx} className="flex">
                    <span className="w-9 pr-3 text-right text-slate-600 select-none shrink-0 tabular-nums">
                      {idx + 1}
                    </span>
                    <span className="whitespace-pre">{line}</span>
                  </div>
                ))}
              </pre>
            )}
          </div>
        </div>
      ) : (
        /* File Tree & Search View */
        <div className="flex-1 flex flex-col min-h-0">
          {/* Search Bar */}
          <div className="p-2 border-b border-slate-800/80 shrink-0">
            <div className="relative">
              <Search className="w-3.5 h-3.5 text-slate-500 absolute left-2.5 top-1/2 -translate-y-1/2 pointer-events-none" />
              <input
                type="text"
                data-testid="chat-files-search"
                value={searchQuery}
                onChange={(e) => setSearchQuery(e.target.value)}
                placeholder="ファイル名・パスで検索..."
                className="w-full bg-slate-900 border border-slate-800 focus:border-indigo-500 rounded-lg pl-8 pr-7 py-1.5 text-xs text-slate-100 placeholder-slate-500 outline-none transition"
              />
              {searchQuery && (
                <button
                  type="button"
                  onClick={() => setSearchQuery('')}
                  className="absolute right-2 top-1/2 -translate-y-1/2 text-slate-500 hover:text-slate-200"
                  aria-label="検索をクリア"
                >
                  <X className="w-3.5 h-3.5" />
                </button>
              )}
            </div>
          </div>

          {/* Tree or Search Results */}
          <div className="flex-1 min-h-0 overflow-y-auto p-1.5">
            {searchQuery.trim() ? (
              searchLoading ? (
                <div className="flex items-center justify-center py-8 text-xs text-slate-400 gap-2">
                  <Loader2 className="w-4 h-4 animate-spin text-indigo-400" />
                  検索中...
                </div>
              ) : searchError ? (
                <div className="p-3 m-1 rounded-lg bg-rose-500/10 border border-rose-500/30 text-rose-200 text-xs">
                  {searchError}
                </div>
              ) : searchResults.length === 0 ? (
                <div className="py-8 text-center text-xs text-slate-500">
                  一致するファイルが見つかりませんでした
                </div>
              ) : (
                <div className="space-y-0.5">
                  {searchResults.map((entry) => (
                    <div
                      key={entry.path}
                      className="flex items-center gap-1 px-2 py-1 rounded hover:bg-slate-800/70 text-slate-300 hover:text-white transition group"
                    >
                      <button
                        type="button"
                        onClick={() => {
                          if (!entry.is_dir) {
                            void openFilePreview(entry.path);
                          }
                        }}
                        disabled={entry.is_dir}
                        className="flex-1 min-w-0 flex items-center gap-1.5 text-left disabled:opacity-70"
                        title={entry.path}
                      >
                        {entry.is_dir ? (
                          <Folder className="w-3.5 h-3.5 text-amber-400/80 shrink-0" />
                        ) : (
                          <FileCode2 className="w-3.5 h-3.5 text-slate-400 shrink-0" />
                        )}
                        <span className="truncate font-mono text-[11px]">{entry.path}</span>
                        {!entry.is_dir && (
                          <span className="ml-auto text-[10px] text-slate-500 shrink-0 tabular-nums">
                            {formatFileSize(entry.size)}
                          </span>
                        )}
                      </button>
                      {!entry.is_dir && onInsertMention && (
                        <button
                          type="button"
                          onClick={(e) => {
                            e.stopPropagation();
                            onInsertMention(entry.path);
                          }}
                          className="opacity-0 group-hover:opacity-100 focus:opacity-100 p-1 rounded text-slate-400 hover:text-indigo-300 hover:bg-indigo-500/15 transition shrink-0"
                          title={`@${entry.path} をチャット入力に挿入`}
                        >
                          <AtSign className="w-3 h-3" />
                        </button>
                      )}
                    </div>
                  ))}
                  {searchTruncated && (
                    <div className="px-2 py-1.5 text-[10px] text-slate-500 text-center">
                      件数が多いため上位のみ表示しています
                    </div>
                  )}
                </div>
              )
            ) : rootLoading ? (
              <div className="flex items-center justify-center py-8 text-xs text-slate-400 gap-2">
                <Loader2 className="w-4 h-4 animate-spin text-indigo-400" />
                読み込み中...
              </div>
            ) : rootError ? (
              <div className="p-3 m-1 rounded-lg bg-rose-500/10 border border-rose-500/30 text-rose-200 text-xs">
                {rootError}
              </div>
            ) : rootEntries.length === 0 ? (
              <div className="py-8 text-center text-xs text-slate-500">
                ファイルがありません
              </div>
            ) : (
              <div>
                {renderTreeEntries(rootEntries, 0)}
                {rootTruncated && (
                  <div className="px-2 py-1.5 text-[10px] text-slate-500 text-center">
                    エントリ数が多いため一部のみ表示しています
                  </div>
                )}
              </div>
            )}
          </div>
        </div>
      )}
    </div>
  );

  if (isRightPane) {
    return <aside className="shrink-0 h-full min-h-0 flex">{panelContent}</aside>;
  }

  return (
    <div className="fixed inset-0 z-40 flex justify-end">
      <div
        className="fixed inset-0 bg-black/60 backdrop-blur-[1px]"
        onClick={onClose}
        aria-hidden="true"
      />
      <div className="relative z-10 w-[min(92vw,420px)] h-full shadow-2xl">
        {panelContent}
      </div>
    </div>
  );
}
