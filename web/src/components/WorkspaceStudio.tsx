import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Copy,
  FileCode2,
  Folder,
  FolderOpen,
  GitBranch,
  GitCommit,
  KeyRound,
  ListPlus,
  Loader2,
  LogIn,
  MessageSquarePlus,
  Play,
  RefreshCw,
  Save,
  Search,
  Send,
  ShieldAlert,
  Sparkles,
  Square,
  Terminal as TerminalIcon,
  X,
  XCircle,
} from 'lucide-react';
import {
  AgentCommandsResponse,
  AgentSession,
  AutocompleteTrigger,
  BrowseDirEntry,
  BrowseDirResult,
  FileEntry,
  GitDiffResult,
  GitGenerateCommitMessageResult,
  GitStatusResult,
  LiveEvent,
  ProviderCommand,
  ReviewComment,
  SearchFilesResponse,
  SessionEvent,
  TerminalSession,
  Workspace,
  apiFetch,
} from '../api/client';
import { HighlightedDiffBlock } from './CodeDiffViewer';
import { ComposerAutocompletePopup, ComposerCommandHintBar } from './ComposerAutocomplete';
import { MarkdownContent } from './MarkdownContent';
import { ModelSelect } from './ModelSelect';
import { PromptQueuePanel } from './PromptQueuePanel';
import { ProviderLoginModal } from './ProviderLoginModal';
import { invalidateAgentQuota } from './ProviderQuota';
import { TerminalPane } from './TerminalPane';
import {
  ComposerSuggestionItem,
  applyAutocompleteSelection,
  buildCommandSuggestions,
  detectActiveAutocompleteToken,
  findLeadingSlashCommand,
  getFallbackCommandsForProvider,
  getTriggersForProvider,
  mergeCommandsWithFallback,
} from '../utils/composerAutocomplete';
import {
  QueueReason,
  QueuedPromptItem,
  buildQueueTargetKey,
  classifySendError,
  createQueueItemId,
  detectUnresolvedAuthError,
  matchesLoginTarget,
  readPromptQueue,
  savePromptQueue,
} from '../utils/promptQueue';
import { isProviderAuthErrorText, providerDisplayName, supportsProviderLogin } from '../utils/providerAuth';
import { mergeSessionEvents } from '../utils/sessionEvents';

function normalizeSlashPath(p: string): string {
  const s = p.replace(/\\/g, '/').replace(/\/+$/, '');
  return s || '/';
}

function toWorkspaceRelPath(rootPath: string, fullPath: string): string {
  const root = normalizeSlashPath(rootPath);
  const full = normalizeSlashPath(fullPath);
  if (root === '/') return full.replace(/^\/+/, '');
  if (full === root) return '';
  if (full.startsWith(root + '/')) return full.slice(root.length + 1);
  return full;
}

function normalizeGitStatusPath(rawPath: string): string {
  const trimmed = rawPath.trim();
  const arrowIdx = trimmed.lastIndexOf(' -> ');
  const candidate = arrowIdx >= 0 ? trimmed.slice(arrowIdx + 4).trim() : trimmed;
  return candidate.replace(/^"|"$/g, '').replace(/\\/g, '/').replace(/\/+$/, '');
}

function gitStatusBadgeInfo(status: string): { label: string; className: string } {
  const code = (status || 'M').trim();
  if (code === '??' || code === 'A') {
    return {
      label: code === '??' ? 'U' : 'A',
      className: 'bg-emerald-500/20 text-emerald-300 border-emerald-500/35',
    };
  }
  if (code.includes('D')) {
    return {
      label: 'D',
      className: 'bg-rose-500/20 text-rose-300 border-rose-500/35',
    };
  }
  if (code.includes('R')) {
    return {
      label: 'R',
      className: 'bg-sky-500/20 text-sky-300 border-sky-500/35',
    };
  }
  return {
    label: code || 'M',
    className: 'bg-amber-500/20 text-amber-300 border-amber-500/35',
  };
}

interface Props {
  workspace: Workspace;
  taskId?: string;
  initialSessionId?: string;
  initialTab?: 'timeline' | 'diff' | 'terminal' | 'files';
  requestedTab?: { tab: 'timeline' | 'diff' | 'terminal' | 'files'; nonce: number };
  liveEvents: LiveEvent[];
  syncGeneration?: number;
  onActiveSessionChange?: (sessionId: string) => void;
}

export function WorkspaceStudio({
  workspace,
  taskId,
  initialSessionId,
  initialTab,
  requestedTab,
  liveEvents,
  syncGeneration,
  onActiveSessionChange,
}: Props) {
  const [tab, setTab] = useState<'timeline' | 'diff' | 'terminal' | 'files'>(initialTab || 'timeline');
  useEffect(() => {
    if (requestedTab?.tab) {
      setTab(requestedTab.tab);
    }
  }, [requestedTab?.tab, requestedTab?.nonce]);
  const [sessions, setSessions] = useState<AgentSession[]>([]);
  const [activeSessionId, setActiveSessionId] = useState<string>(initialSessionId || '');
  const activeSessionIdRef = useRef<string>(activeSessionId);
  activeSessionIdRef.current = activeSessionId;
  useEffect(() => {
    onActiveSessionChange?.(activeSessionId);
  }, [activeSessionId, onActiveSessionChange]);
  const [events, setEvents] = useState<SessionEvent[]>([]);
  const eventsRef = useRef<SessionEvent[]>([]);
  const eventsSessionIdRef = useRef<string>('');
  const lastEventSeqRef = useRef<number>(0);
  useEffect(() => {
    eventsRef.current = events;
  }, [events]);
  const [prompt, setPrompt] = useState('');
  const [cursorPos, setCursorPos] = useState(0);
  const [wsCommands, setWsCommands] = useState<ProviderCommand[]>([]);
  const [wsTriggers, setWsTriggers] = useState<AutocompleteTrigger[]>([]);
  const [wsCommandsLoading, setWsCommandsLoading] = useState(false);
  const [wsAutocompleteIdx, setWsAutocompleteIdx] = useState(0);
  const [wsDismissedKey, setWsDismissedKey] = useState('');
  const [modelPickerOpenEpoch, setModelPickerOpenEpoch] = useState(0);
  const wsInputRef = useRef<HTMLInputElement | null>(null);
  const [provider, setProvider] = useState('shell');
  const [model, setModel] = useState('');
  const [reasoningEffort, setReasoningEffort] = useState('');
  const [requirePerm, setRequirePerm] = useState(false);
  const [busy, setBusy] = useState(false);
  const WORKSPACE_QUEUE_STORAGE_KEY = 'vp_workspace_prompt_queue';
  const workspaceTargetKey = buildQueueTargetKey({ source: 'workspace', workspaceId: workspace.id });
  const [promptQueue, setPromptQueue] = useState<QueuedPromptItem[]>(() =>
    readPromptQueue(WORKSPACE_QUEUE_STORAGE_KEY)
  );
  const promptQueueRef = useRef<QueuedPromptItem[]>(promptQueue);
  promptQueueRef.current = promptQueue;
  const [queuePaused, setQueuePaused] = useState(false);
  const [sendingQueueItemId, setSendingQueueItemId] = useState<string | null>(null);
  const queueDrainingRef = useRef(false);
  const lastSubmittedRef = useRef<{ prompt: string; provider: string; model: string; effort: string; requirePerm: boolean; autoQueued: boolean } | null>(null);
  const clearedAuthRef = useRef<Set<string>>(new Set());
  const [authClearEpoch, setAuthClearEpoch] = useState(0);

  useEffect(() => {
    savePromptQueue(promptQueue, WORKSPACE_QUEUE_STORAGE_KEY);
  }, [promptQueue]);
  const [notice, setNotice] = useState('');
  const [loginProvider, setLoginProvider] = useState<string>('');

  // Diff & Review state
  const [diff, setDiff] = useState<GitDiffResult | null>(null);
  const [gitStatus, setGitStatus] = useState<GitStatusResult | null>(null);
  const [comments, setComments] = useState<ReviewComment[]>([]);
  const [commentDraft, setCommentDraft] = useState<{ file: string; line: number; body: string } | null>(null);
  const [commitMsg, setCommitMsg] = useState('');
  const [generatingCommitMsg, setGeneratingCommitMsg] = useState(false);
  const [commitPush, setCommitPush] = useState(false);

  // Header path expand state
  const [pathExpanded, setPathExpanded] = useState(false);
  const [pathCopied, setPathCopied] = useState(false);

  // Files state
  const [files, setFiles] = useState<FileEntry[]>([]);
  const [fileViewMode, setFileViewMode] = useState<'all' | 'changed'>('all');
  const [fileSearch, setFileSearch] = useState('');
  const [fileSearchResults, setFileSearchResults] = useState<FileEntry[] | null>(null);
  const [fileSearchLoading, setFileSearchLoading] = useState(false);
  const [fsRootPath, setFsRootPath] = useState('');
  const [fsRootEntries, setFsRootEntries] = useState<BrowseDirEntry[] | null>(null);
  const [fsExpandedDirs, setFsExpandedDirs] = useState<Record<string, boolean>>({});
  const [fsDirChildren, setFsDirChildren] = useState<Record<string, BrowseDirEntry[]>>({});
  const [fsDirLoading, setFsDirLoading] = useState<Record<string, boolean>>({});
  const [filesLoading, setFilesLoading] = useState(false);
  const [selectedFile, setSelectedFile] = useState('');
  const [fileContent, setFileContent] = useState('');
  const [fileDirty, setFileDirty] = useState(false);

  useEffect(() => {
    setPathExpanded(false);
    setPathCopied(false);
    setFsRootPath('');
    setFsRootEntries(null);
    setFsExpandedDirs({});
    setFsDirChildren({});
    setFsDirLoading({});
    setFileSearch('');
    setFileSearchResults(null);
  }, [workspace.id]);

  // Persistent workspace terminal state (stays mounted once opened, reattaches across reloads)
  const [terminalMounted, setTerminalMounted] = useState(initialTab === 'terminal');
  const [terminalLookupDone, setTerminalLookupDone] = useState(false);
  const [workspaceTerminalId, setWorkspaceTerminalId] = useState('');

  useEffect(() => {
    setTerminalMounted(initialTab === 'terminal');
    setTerminalLookupDone(false);
    setWorkspaceTerminalId('');
  }, [workspace.id, initialTab]);

  useEffect(() => {
    if (tab === 'terminal') {
      setTerminalMounted(true);
    }
  }, [tab]);

  useEffect(() => {
    if (!terminalMounted || terminalLookupDone) return;
    let cancelled = false;
    apiFetch<{ terminals: TerminalSession[] }>('/api/v1/terminals')
      .then((res) => {
        if (cancelled) return;
        const match = (res.terminals || []).find((t) => t.workspace_id === workspace.id);
        if (match) {
          setWorkspaceTerminalId(match.terminal_id);
        }
      })
      .catch(() => {
        // ignore and open fresh terminal
      })
      .finally(() => {
        if (!cancelled) {
          setTerminalLookupDone(true);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [terminalMounted, terminalLookupDone, workspace.id]);

  const loadSessions = useCallback(async () => {
    try {
      const res = await apiFetch<{ sessions: AgentSession[] }>(`/api/v1/sessions?workspace_id=${workspace.id}`);
      setSessions(res.sessions || []);
      if (!activeSessionId && res.sessions?.length) {
        setActiveSessionId(initialSessionId || res.sessions[0].id);
      }
    } catch {
      // ignore
    }
  }, [workspace.id, activeSessionId, initialSessionId]);

  const loadSessionEvents = useCallback(async (sid: string, incremental = false) => {
    if (!sid) {
      eventsSessionIdRef.current = '';
      eventsRef.current = [];
      setEvents([]);
      return;
    }
    try {
      const sameSession = eventsSessionIdRef.current === sid;
      const lastId =
        incremental && sameSession && eventsRef.current.length > 0
          ? eventsRef.current[eventsRef.current.length - 1].id
          : 0;
      const url = lastId > 0 ? `/api/v1/sessions/${sid}/events?after_id=${lastId}` : `/api/v1/sessions/${sid}/events`;
      const res = await apiFetch<{ events: SessionEvent[] }>(url);
      if (activeSessionIdRef.current !== sid) return;
      const incoming = res.events || [];
      if (lastId > 0 && incoming.length === 0) {
        return;
      }
      setEvents((prev) => {
        const base = eventsSessionIdRef.current === sid ? prev : [];
        const next = mergeSessionEvents(base, incoming);
        eventsSessionIdRef.current = sid;
        eventsRef.current = next;
        return next;
      });
    } catch {
      // ignore
    }
  }, []);

  const loadDiffAndGit = useCallback(async () => {
    try {
      const [d, gs, cm] = await Promise.all([
        apiFetch<GitDiffResult>(`/api/v1/workspaces/${workspace.id}/git/diff`),
        apiFetch<GitStatusResult>(`/api/v1/workspaces/${workspace.id}/git/status`),
        apiFetch<{ comments: ReviewComment[] }>(`/api/v1/workspaces/${workspace.id}/comments`),
      ]);
      setDiff(d);
      setGitStatus(gs);
      setComments(cm.comments || []);
    } catch (e: any) {
      setNotice(e.message);
    }
  }, [workspace.id]);

  const loadFiles = useCallback(async () => {
    setFilesLoading(true);
    try {
      // Fetch git status & diff alongside file tree so "全体" and "変更中" are both up to date
      const gitPromise = Promise.all([
        apiFetch<GitStatusResult>(`/api/v1/workspaces/${workspace.id}/git/status`).catch(() => null),
        apiFetch<GitDiffResult>(`/api/v1/workspaces/${workspace.id}/git/diff`).catch(() => null),
      ]);

      let loadedViaFs = false;
      if (workspace.agent_id && workspace.worktree_path) {
        try {
          const qs = new URLSearchParams({ path: workspace.worktree_path });
          const fsRes = await apiFetch<BrowseDirResult>(
            `/api/v1/agents/${workspace.agent_id}/fs/list?${qs.toString()}`
          );
          if (fsRes && fsRes.exists !== false && Array.isArray(fsRes.entries)) {
            const filtered = fsRes.entries.filter((e) => e.name !== '.git');
            setFsRootPath(fsRes.path || workspace.worktree_path);
            setFsRootEntries(filtered);
            setFsDirChildren({});
            setFsExpandedDirs({});
            loadedViaFs = true;
          }
        } catch {
          // Fall back to /api/v1/workspaces/:id/files
        }
      }

      if (!loadedViaFs) {
        const res = await apiFetch<{ files: FileEntry[] }>(`/api/v1/workspaces/${workspace.id}/files`);
        setFsRootEntries(null);
        setFiles(res.files || []);
      }

      const [gs, d] = await gitPromise;
      if (gs) setGitStatus(gs);
      if (d) setDiff(d);
    } catch (e: any) {
      setNotice(e.message);
    } finally {
      setFilesLoading(false);
    }
  }, [workspace.id, workspace.agent_id, workspace.worktree_path]);

  const toggleFsDir = useCallback(
    async (dirPath: string) => {
      const nextExpanded = !fsExpandedDirs[dirPath];
      setFsExpandedDirs((prev) => ({ ...prev, [dirPath]: nextExpanded }));
      if (!nextExpanded || fsDirChildren[dirPath] || !workspace.agent_id) return;
      setFsDirLoading((prev) => ({ ...prev, [dirPath]: true }));
      try {
        const qs = new URLSearchParams({ path: dirPath });
        const res = await apiFetch<BrowseDirResult>(
          `/api/v1/agents/${workspace.agent_id}/fs/list?${qs.toString()}`
        );
        const filtered = (res.entries || []).filter((e) => e.name !== '.git');
        setFsDirChildren((prev) => ({ ...prev, [dirPath]: filtered }));
      } catch (e: any) {
        setNotice(e.message);
      } finally {
        setFsDirLoading((prev) => ({ ...prev, [dirPath]: false }));
      }
    },
    [fsExpandedDirs, fsDirChildren, workspace.agent_id]
  );

  // Debounced workspace file search when in "all" mode with lazy fs/list tree
  useEffect(() => {
    if (tab !== 'files' || fileViewMode !== 'all') return;
    const q = fileSearch.trim();
    if (!q) {
      setFileSearchResults(null);
      setFileSearchLoading(false);
      return;
    }
    if (fsRootEntries === null || !workspace.agent_id || !workspace.worktree_path) {
      setFileSearchResults(null);
      setFileSearchLoading(false);
      return;
    }
    let cancelled = false;
    setFileSearchLoading(true);
    const timer = window.setTimeout(async () => {
      try {
        const qs = new URLSearchParams({
          work_dir: fsRootPath || workspace.worktree_path,
          q,
          limit: '100',
        });
        const res = await apiFetch<SearchFilesResponse>(
          `/api/v1/agents/${workspace.agent_id}/files?${qs.toString()}`
        );
        if (!cancelled) {
          setFileSearchResults((res.entries || []).filter((f) => !f.is_dir));
        }
      } catch {
        if (!cancelled) {
          setFileSearchResults([]);
        }
      } finally {
        if (!cancelled) {
          setFileSearchLoading(false);
        }
      }
    }, 180);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [tab, fileViewMode, fileSearch, fsRootEntries, fsRootPath, workspace.agent_id, workspace.worktree_path]);

  const changedFiles = useMemo(() => {
    const map = new Map<string, { path: string; status: string; additions?: number; deletions?: number }>();
    for (const f of gitStatus?.files || []) {
      const p = normalizeGitStatusPath(f.path);
      if (!p) continue;
      map.set(p, { path: p, status: (f.status || 'M').trim() });
    }
    for (const df of diff?.files || []) {
      const p = normalizeGitStatusPath(df.path);
      if (!p) continue;
      const existing = map.get(p);
      if (existing) {
        existing.additions = df.additions;
        existing.deletions = df.deletions;
      } else {
        map.set(p, {
          path: p,
          status: 'M',
          additions: df.additions,
          deletions: df.deletions,
        });
      }
    }
    return Array.from(map.values()).sort((a, b) => a.path.localeCompare(b.path));
  }, [gitStatus, diff]);

  const changedStatusByPath = useMemo(() => {
    const map = new Map<string, { status: string; additions?: number; deletions?: number }>();
    for (const cf of changedFiles) {
      map.set(cf.path, cf);
    }
    return map;
  }, [changedFiles]);

  const changedAncestorDirs = useMemo(() => {
    const dirs = new Set<string>();
    for (const cf of changedFiles) {
      const parts = cf.path.split('/');
      for (let i = 1; i < parts.length; i++) {
        dirs.add(parts.slice(0, i).join('/'));
      }
    }
    return dirs;
  }, [changedFiles]);

  useEffect(() => {
    if (initialTab) setTab(initialTab);
  }, [initialTab]);

  useEffect(() => {
    setActiveSessionId(initialSessionId || '');
    loadSessions();
  }, [workspace.id, initialSessionId]);

  useEffect(() => {
    if (activeSessionId) {
      eventsSessionIdRef.current = activeSessionId;
      eventsRef.current = [];
      setEvents([]);
      loadSessionEvents(activeSessionId);
    }
  }, [activeSessionId, loadSessionEvents]);

  useEffect(() => {
    if (tab === 'diff') loadDiffAndGit();
    if (tab === 'files') loadFiles();
  }, [tab, loadDiffAndGit, loadFiles]);

  // Append ALL real-time WebSocket session events since last processed sequence (no batched drops)
  useEffect(() => {
    if (!liveEvents.length) return;
    let maxSeq = lastEventSeqRef.current;
    const newSessionEvents: SessionEvent[] = [];
    let shouldReloadSessions = false;
    let shouldCatchUpActive = false;

    for (const ev of liveEvents) {
      if (ev.seq <= lastEventSeqRef.current) continue;
      if (ev.seq > maxSeq) maxSeq = ev.seq;
      if (ev.type === 'session.event' && ev.payload?.session_id === activeSessionId) {
        newSessionEvents.push(ev.payload as SessionEvent);
      }
      if (ev.type === 'session.status' || ev.type === 'session.created' || ev.type === 'session.updated') {
        shouldReloadSessions = true;
        if (ev.type === 'session.status' && ev.payload?.session_id === activeSessionId) {
          const nextSt = String(ev.payload?.status || '');
          if (nextSt) {
            setSessions((prev) =>
              prev.map((s) => (s.id === activeSessionId ? { ...s, status: nextSt } : s))
            );
          }
          if (
            nextSt === 'completed' ||
            nextSt === 'failed' ||
            nextSt === 'cancelled' ||
            nextSt === 'waiting_permission'
          ) {
            shouldCatchUpActive = true;
          }
        }
      }
    }
    lastEventSeqRef.current = maxSeq;

    if (newSessionEvents.length > 0 && activeSessionId) {
      const sid = activeSessionId;
      const syncBase = eventsSessionIdRef.current === sid ? eventsRef.current : [];
      eventsSessionIdRef.current = sid;
      eventsRef.current = mergeSessionEvents(syncBase, newSessionEvents);
      setEvents((prev) => {
        const base = eventsSessionIdRef.current === sid ? prev : [];
        const next = mergeSessionEvents(base, newSessionEvents);
        eventsRef.current = next;
        return next;
      });
    }
    if (shouldReloadSessions) {
      loadSessions();
    }
    if (shouldCatchUpActive && activeSessionId) {
      loadSessionEvents(activeSessionId, true);
    }
  }, [liveEvents, activeSessionId, loadSessions, loadSessionEvents]);

  // Silently resync sessions & events when WebSocket reconnects or tab returns to foreground
  useEffect(() => {
    if (!syncGeneration) return;
    loadSessions();
    if (activeSessionId) {
      loadSessionEvents(activeSessionId, true);
    }
  }, [syncGeneration, activeSessionId, loadSessions, loadSessionEvents]);

  const activeSession = sessions.find((s) => s.id === activeSessionId);
  const effectiveWsProvider = activeSession?.provider || provider;

  const effectiveWsTriggers = useMemo<AutocompleteTrigger[]>(() => {
    const defaults = getTriggersForProvider(effectiveWsProvider).filter((t) => t !== '@');
    if (defaults.length === 0) return [];
    const valid = wsTriggers.filter((t): t is AutocompleteTrigger => t === '/' || t === '$');
    return valid.length > 0 ? valid : defaults;
  }, [effectiveWsProvider, wsTriggers]);

  useEffect(() => {
    const defaults = getTriggersForProvider(effectiveWsProvider).filter((t) => t !== '@');
    const fallbackCmds = getFallbackCommandsForProvider(effectiveWsProvider);
    setWsTriggers(defaults);
    if (defaults.length === 0) {
      setWsCommands([]);
      setWsCommandsLoading(false);
      return;
    }
    setWsCommands(fallbackCmds);
    if (!workspace.agent_id) {
      setWsCommandsLoading(false);
      return;
    }
    let cancelled = false;
    setWsCommandsLoading(true);
    const qs = new URLSearchParams({ provider: effectiveWsProvider });
    if (workspace.worktree_path) qs.set('work_dir', workspace.worktree_path);
    apiFetch<AgentCommandsResponse>(`/api/v1/agents/${workspace.agent_id}/commands?${qs.toString()}`)
      .then((res) => {
        if (cancelled) return;
        const parsedTrigs = Array.isArray(res.triggers)
          ? res.triggers.filter((t): t is AutocompleteTrigger => t === '/' || t === '$')
          : [];
        const nextTrigs = parsedTrigs.length > 0 ? parsedTrigs : defaults;
        setWsTriggers(nextTrigs);
        setWsCommands(
          mergeCommandsWithFallback(Array.isArray(res.commands) ? res.commands : [], fallbackCmds, nextTrigs)
        );
      })
      .catch(() => {
        if (!cancelled) {
          setWsCommands(fallbackCmds);
          setWsTriggers(defaults);
        }
      })
      .finally(() => {
        if (!cancelled) setWsCommandsLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [workspace.agent_id, workspace.worktree_path, effectiveWsProvider]);

  const wsAutocompleteToken = useMemo(
    () => detectActiveAutocompleteToken(prompt, cursorPos, effectiveWsTriggers),
    [prompt, cursorPos, effectiveWsTriggers]
  );
  const wsAutocompleteKey = wsAutocompleteToken
    ? `${wsAutocompleteToken.trigger}:${wsAutocompleteToken.start}:${wsAutocompleteToken.query}`
    : '';
  const wsAutocompleteOpen = Boolean(wsAutocompleteToken) && wsAutocompleteKey !== wsDismissedKey;
  const wsAutocompleteItems = useMemo<ComposerSuggestionItem[]>(() => {
    if (!wsAutocompleteToken || !wsAutocompleteOpen) return [];
    return buildCommandSuggestions(wsCommands, wsAutocompleteToken.trigger, wsAutocompleteToken.query);
  }, [wsAutocompleteToken, wsAutocompleteOpen, wsCommands]);
  const wsLeadingSlashCmd = useMemo(() => {
    if (wsAutocompleteOpen && wsAutocompleteToken?.trigger === '/') return null;
    if (!effectiveWsTriggers.includes('/')) return null;
    return findLeadingSlashCommand(prompt, wsCommands);
  }, [wsAutocompleteOpen, wsAutocompleteToken?.trigger, effectiveWsTriggers, prompt, wsCommands]);

  useEffect(() => {
    setWsAutocompleteIdx(0);
  }, [wsAutocompleteKey, wsAutocompleteItems.length]);

  const handleSelectWsAutocomplete = useCallback(
    (item: ComposerSuggestionItem) => {
      if (!wsAutocompleteToken) return;
      const { nextText, nextCursor } = applyAutocompleteSelection(prompt, wsAutocompleteToken, item);
      setPrompt(nextText);
      setCursorPos(nextCursor);
      setWsDismissedKey('');
      requestAnimationFrame(() => {
        const el = wsInputRef.current;
        if (el) {
          el.focus();
          el.setSelectionRange(nextCursor, nextCursor);
        }
      });
    },
    [wsAutocompleteToken, prompt]
  );
  const activeWsQueueItems = useMemo(
    () => promptQueue.filter((it) => it.targetKey === workspaceTargetKey),
    [promptQueue, workspaceTargetKey]
  );

  const isSessionRunning =
    activeSession?.status === 'running' || activeSession?.status === 'waiting_permission';

  const unresolvedAuthError = useMemo(() => {
    void authClearEpoch;
    if (isSessionRunning) return null;
    const raw = detectUnresolvedAuthError(events, activeSession?.provider || provider);
    if (!raw) return null;
    const sig = `${workspaceTargetKey}:${raw.authEventId ?? raw.promptEventId ?? raw.message}`;
    if (clearedAuthRef.current.has(sig)) return null;
    return raw;
  }, [authClearEpoch, isSessionRunning, events, activeSession?.provider, provider, workspaceTargetKey]);

  useEffect(() => {
    if (!unresolvedAuthError || activeSession?.status !== 'failed') return;
    const submitted = lastSubmittedRef.current;
    if (!submitted || submitted.autoQueued) return;
    submitted.autoQueued = true;
    setPromptQueue((prev) => {
      if (
        prev.some(
          (it) =>
            it.targetKey === workspaceTargetKey &&
            it.reason === 'auth_required' &&
            it.prompt === submitted.prompt
        )
      ) {
        return prev;
      }
      return [
        {
          id: createQueueItemId(),
          targetKey: workspaceTargetKey,
          target: {
            source: 'workspace',
            workspaceId: workspace.id,
            sessionId: activeSession?.id,
            agentId: workspace.agent_id,
            workDir: workspace.worktree_path,
            provider: submitted.provider,
            model: submitted.model,
            reasoningEffort: submitted.effort,
            permissionMode: 'default',
            requirePermission: submitted.requirePerm,
          },
          prompt: submitted.prompt,
          attachments: [],
          reason: 'auth_required',
          reasonDetail:
            unresolvedAuthError.message ||
            `${providerDisplayName(unresolvedAuthError.provider)} のログインが必要です`,
          createdAt: new Date().toISOString(),
        },
        ...prev,
      ];
    });
  }, [unresolvedAuthError, activeSession?.status, activeSession?.id, workspaceTargetKey, workspace.id, workspace.agent_id, workspace.worktree_path]);

  useEffect(() => {
    setModel(activeSession?.model || '');
    setReasoningEffort(activeSession?.reasoning_effort || '');
  }, [activeSession?.id, activeSession?.model, activeSession?.reasoning_effort]);

  const sendWorkspacePromptPayload = useCallback(
    async (
      text: string,
      effectiveProvider: string,
      effectiveModel: string,
      effectiveEffort: string,
      reqPerm: boolean
    ) => {
      if (activeSession) {
        await apiFetch(`/api/v1/sessions/${activeSession.id}/prompt`, {
          method: 'POST',
          body: JSON.stringify({
            prompt: text,
            model: effectiveProvider === 'shell' ? '' : effectiveModel,
            reasoning_effort: effectiveProvider === 'shell' ? '' : effectiveEffort,
            require_permission: reqPerm,
          }),
        });
      } else {
        const created = await apiFetch<AgentSession>('/api/v1/sessions', {
          method: 'POST',
          body: JSON.stringify({
            workspace_id: workspace.id,
            provider: effectiveProvider,
            model: effectiveProvider === 'shell' ? '' : effectiveModel,
            reasoning_effort: effectiveProvider === 'shell' ? '' : effectiveEffort,
            prompt: text,
            require_permission: reqPerm,
          }),
        });
        setActiveSessionId(created.id);
        await loadSessions();
      }
      lastSubmittedRef.current = {
        prompt: text,
        provider: effectiveProvider,
        model: effectiveModel,
        effort: effectiveEffort,
        requirePerm: reqPerm,
        autoQueued: false,
      };
    },
    [activeSession, workspace.id, loadSessions]
  );

  const dispatchWorkspaceQueueItem = useCallback(
    async (item: QueuedPromptItem) => {
      if (queueDrainingRef.current) return;
      queueDrainingRef.current = true;
      setSendingQueueItemId(item.id);
      setNotice('');
      try {
        await sendWorkspacePromptPayload(
          item.prompt,
          item.target.provider,
          item.target.model,
          item.target.reasoningEffort,
          Boolean(item.target.requirePermission)
        );
        setPromptQueue((prev) => prev.filter((it) => it.id !== item.id));
      } catch (err: any) {
        const classified = classifySendError(item.target.provider, err?.message);
        setPromptQueue((prev) =>
          prev.map((it) =>
            it.id === item.id
              ? {
                  ...it,
                  reason: classified.reason,
                  reasonDetail: classified.detail,
                  lastError: classified.detail,
                }
              : it
          )
        );
      } finally {
        queueDrainingRef.current = false;
        setSendingQueueItemId(null);
      }
    },
    [sendWorkspacePromptPayload]
  );

  useEffect(() => {
    void authClearEpoch;
    if (queuePaused || queueDrainingRef.current || sendingQueueItemId || isSessionRunning || unresolvedAuthError) {
      return;
    }
    const head = activeWsQueueItems[0];
    if (!head || head.lastError || head.reason === 'auth_required') return;
    if (head.reason === 'busy' && (activeSession?.status === 'failed' || activeSession?.status === 'cancelled')) {
      return;
    }
    void dispatchWorkspaceQueueItem(head);
  }, [
    activeWsQueueItems,
    queuePaused,
    sendingQueueItemId,
    isSessionRunning,
    unresolvedAuthError,
    activeSession?.status,
    authClearEpoch,
    dispatchWorkspaceQueueItem,
  ]);

  const wsQueueReason: QueueReason | null = unresolvedAuthError
    ? 'auth_required'
    : isSessionRunning
      ? 'busy'
      : activeWsQueueItems.length > 0
        ? 'manual'
        : null;

  const handleSendPrompt = async (e: React.FormEvent) => {
    e.preventDefault();
    const text = prompt.trim();
    if (!text) return;
    const effectiveProvider = activeSession?.provider || provider;
    if (effectiveProvider !== 'shell') {
      const modelMatch = text.match(/^\/model(?:\s+(.*))?$/i);
      if (modelMatch) {
        const arg = (modelMatch[1] || '').trim();
        setPrompt('');
        setCursorPos(0);
        setWsDismissedKey('');
        if (arg) {
          setModel(arg);
          setReasoningEffort('');
          setNotice(`モデルを ${arg} に切り替えました`);
        } else {
          setModelPickerOpenEpoch((n) => n + 1);
        }
        return;
      }
    }
    const effectiveModel = effectiveProvider === 'shell' ? '' : model.trim();
    const effectiveEffort = effectiveProvider === 'shell' ? '' : reasoningEffort.trim();

    if (wsQueueReason !== null) {
      setPromptQueue((prev) => [
        ...prev,
        {
          id: createQueueItemId(),
          targetKey: workspaceTargetKey,
          target: {
            source: 'workspace',
            workspaceId: workspace.id,
            sessionId: activeSession?.id,
            agentId: workspace.agent_id,
            workDir: workspace.worktree_path,
            provider: effectiveProvider,
            model: effectiveModel,
            reasoningEffort: effectiveEffort,
            permissionMode: 'default',
            requirePermission: requirePerm,
          },
          prompt: text,
          attachments: [],
          reason: wsQueueReason,
          createdAt: new Date().toISOString(),
        },
      ]);
      setPrompt('');
      return;
    }

    setBusy(true);
    setNotice('');
    try {
      await sendWorkspacePromptPayload(text, effectiveProvider, effectiveModel, effectiveEffort, requirePerm);
      setPrompt('');
    } catch (err: any) {
      const msg = err?.message || '送信に失敗しました';
      const classified = classifySendError(effectiveProvider, msg);
      if (classified.shouldAutoQueue) {
        setPromptQueue((prev) => [
          ...prev,
          {
            id: createQueueItemId(),
            targetKey: workspaceTargetKey,
            target: {
              source: 'workspace',
              workspaceId: workspace.id,
              sessionId: activeSession?.id,
              agentId: workspace.agent_id,
              workDir: workspace.worktree_path,
              provider: effectiveProvider,
              model: effectiveModel,
              reasoningEffort: effectiveEffort,
              permissionMode: 'default',
              requirePermission: requirePerm,
            },
            prompt: text,
            attachments: [],
            reason: classified.reason,
            reasonDetail: classified.detail,
            lastError: classified.detail,
            createdAt: new Date().toISOString(),
          },
        ]);
        setPrompt('');
        setNotice(`送信できなかったためキューに追加しました（${classified.detail}）`);
      } else {
        setNotice(msg);
      }
    } finally {
      setBusy(false);
    }
  };

  const handleStop = async () => {
    if (!activeSession) return;
    await apiFetch(`/api/v1/sessions/${activeSession.id}/stop`, { method: 'POST' });
    loadSessions();
  };

  const handlePermission = async (
    requestId: string,
    approved: boolean,
    decision?: 'allow_once' | 'allow_always' | 'deny',
    optionId?: string,
    answers?: Record<string, string | string[]>
  ) => {
    if (!activeSession) return;
    await apiFetch(`/api/v1/sessions/${activeSession.id}/permission`, {
      method: 'POST',
      body: JSON.stringify({
        request_id: requestId,
        approved,
        decision: decision || (approved ? 'allow_once' : 'deny'),
        option_id: optionId || '',
        ...(answers ? { answers } : {}),
      }),
    });
  };

  const handleOpenFile = async (path: string) => {
    setSelectedFile(path);
    setFileDirty(false);
    try {
      const res = await apiFetch<{ content: string }>(`/api/v1/workspaces/${workspace.id}/file?path=${encodeURIComponent(path)}`);
      setFileContent(res.content);
    } catch (err: any) {
      setNotice(err.message);
    }
  };

  const handleSaveFile = async () => {
    if (!selectedFile) return;
    setBusy(true);
    try {
      await apiFetch(`/api/v1/workspaces/${workspace.id}/file`, {
        method: 'PUT',
        body: JSON.stringify({ path: selectedFile, content: fileContent }),
      });
      setFileDirty(false);
      setNotice(`Saved ${selectedFile}`);
    } catch (err: any) {
      setNotice(err.message);
    } finally {
      setBusy(false);
    }
  };

  const handleAddComment = async () => {
    if (!commentDraft || !commentDraft.body.trim()) return;
    await apiFetch(`/api/v1/workspaces/${workspace.id}/comments`, {
      method: 'POST',
      body: JSON.stringify({
        task_id: taskId || '',
        file_path: commentDraft.file,
        line_number: commentDraft.line,
        body: commentDraft.body,
      }),
    });
    setCommentDraft(null);
    loadDiffAndGit();
  };

  const handleSendCommentsToAgent = async () => {
    setBusy(true);
    try {
      const res = await apiFetch<{ session: AgentSession; sent_count: number }>(
        `/api/v1/workspaces/${workspace.id}/comments/send-to-agent`,
        {
          method: 'POST',
          body: JSON.stringify({ session_id: activeSessionId, provider: activeSession?.provider || provider }),
        }
      );
      setActiveSessionId(res.session.id);
      setTab('timeline');
      loadSessions();
      loadDiffAndGit();
      setNotice(`Sent ${res.sent_count} review comment(s) directly to agent`);
    } catch (err: any) {
      setNotice(err.message);
    } finally {
      setBusy(false);
    }
  };

  const handleGenerateCommitMessage = async () => {
    setGeneratingCommitMsg(true);
    try {
      const res = await apiFetch<GitGenerateCommitMessageResult>(
        `/api/v1/workspaces/${workspace.id}/git/commit-message`,
        {
          method: 'POST',
          body: JSON.stringify({
            provider: provider !== 'shell' ? provider : undefined,
          }),
        }
      );
      if (res.message) {
        setCommitMsg(res.message);
      }
    } catch (err: any) {
      setNotice(err.message || 'Failed to generate commit message');
    } finally {
      setGeneratingCommitMsg(false);
    }
  };

  const handleCommit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!commitMsg.trim()) return;
    setBusy(true);
    try {
      const res = await apiFetch<{ hash: string }>(`/api/v1/workspaces/${workspace.id}/git/commit`, {
        method: 'POST',
        body: JSON.stringify({ message: commitMsg, push: commitPush }),
      });
      setCommitMsg('');
      setNotice(`Committed ${res.hash}`);
      loadDiffAndGit();
    } catch (err: any) {
      setNotice(err.message);
    } finally {
      setBusy(false);
    }
  };

  // Detect unresolved permission requests in current session events
  const answeredPermIds = new Set(
    events
      .filter((e) => e.kind === 'permission_response')
      .map((e) => e.payload?.request_id)
      .filter((id): id is string => typeof id === 'string' && id.length > 0)
  );
  const pendingPerms = events.filter(
    (e) =>
      e.kind === 'permission_request' &&
      !(
        typeof e.payload?.request_id === 'string' &&
        e.payload.request_id.length > 0 &&
        answeredPermIds.has(e.payload.request_id)
      )
  );
  const openCommentsCount = comments.filter((c) => c.status === 'open').length;

  // Merge consecutive assistant_message/stderr chunks so markdown renders cleanly
  const mergedEvents = useMemo(() => {
    const out: { id: number; kind: string; text: string; payload: Record<string, any> }[] = [];
    for (const ev of events) {
      const text =
        typeof ev.payload?.text === 'string'
          ? ev.payload.text
          : typeof ev.payload?.message === 'string'
            ? ev.payload.message
            : typeof ev.payload?.command === 'string'
              ? ev.payload.command
              : JSON.stringify(ev.payload);
      const prev = out[out.length - 1];
      const isDelta = Boolean(ev.payload?.delta);
      if (prev && (ev.kind === 'assistant_message' || ev.kind === 'stderr') && prev.kind === ev.kind) {
        prev.text = isDelta ? prev.text + text : prev.text + '\n' + text;
        continue;
      }
      out.push({ id: ev.id, kind: ev.kind, text, payload: ev.payload || {} });
    }
    return out;
  }, [events]);

  const renderBrowseEntries = (entries: BrowseDirEntry[], depth: number) => {
    const effectiveRoot = fsRootPath || workspace.worktree_path;
    return entries.map((entry) => {
      const relPath = toWorkspaceRelPath(effectiveRoot, entry.path) || entry.name;
      if (entry.is_dir) {
        const isExpanded = Boolean(fsExpandedDirs[entry.path]);
        const isLoadingDir = Boolean(fsDirLoading[entry.path]);
        const children = fsDirChildren[entry.path];
        const hasChangedDescendant = changedAncestorDirs.has(relPath);
        return (
          <div key={entry.path}>
            <button
              type="button"
              data-testid={`workspace-file-entry-${relPath}`}
              onClick={() => void toggleFsDir(entry.path)}
              style={{ paddingLeft: `${6 + depth * 12}px` }}
              className="w-full flex items-center gap-1.5 pr-2 py-1 rounded text-xs text-slate-300 hover:bg-slate-900 transition text-left"
              title={relPath}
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
              <span className="truncate font-mono">{entry.name}</span>
              {hasChangedDescendant && (
                <span
                  className="ml-auto w-1.5 h-1.5 rounded-full bg-amber-400 shrink-0"
                  title="変更中のファイルを含みます"
                />
              )}
            </button>
            {isExpanded && children && (
              <div>
                {children.length === 0 ? (
                  <div
                    style={{ paddingLeft: `${24 + depth * 12}px` }}
                    className="py-1 pr-2 text-[11px] text-slate-500 italic"
                  >
                    (空のフォルダ)
                  </div>
                ) : (
                  renderBrowseEntries(children, depth + 1)
                )}
              </div>
            )}
          </div>
        );
      }

      const change = changedStatusByPath.get(relPath);
      const badge = change ? gitStatusBadgeInfo(change.status) : null;
      return (
        <button
          key={entry.path}
          type="button"
          data-testid={`workspace-file-entry-${relPath}`}
          onClick={() => handleOpenFile(relPath)}
          style={{ paddingLeft: `${20 + depth * 12}px` }}
          className={`w-full flex items-center gap-1.5 pr-2 py-1 rounded text-xs font-mono transition text-left ${
            selectedFile === relPath
              ? 'bg-indigo-600/30 text-indigo-200'
              : 'text-slate-300 hover:bg-slate-900'
          }`}
          title={relPath}
        >
          <FileCode2 className="w-3.5 h-3.5 text-slate-500 shrink-0" />
          <span className="truncate flex-1 min-w-0">{entry.name}</span>
          {badge && (
            <span
              className={`px-1 py-0.2 rounded border text-[10px] font-mono leading-tight shrink-0 ${badge.className}`}
            >
              {badge.label}
            </span>
          )}
        </button>
      );
    });
  };

  const filteredChangedFiles = useMemo(() => {
    const q = fileSearch.trim().toLowerCase();
    if (!q) return changedFiles;
    return changedFiles.filter((f) => f.path.toLowerCase().includes(q));
  }, [changedFiles, fileSearch]);

  const filteredFallbackFiles = useMemo(() => {
    const onlyFiles = files.filter((f) => !f.is_dir);
    const q = fileSearch.trim().toLowerCase();
    if (!q) return onlyFiles;
    return onlyFiles.filter((f) => f.path.toLowerCase().includes(q));
  }, [files, fileSearch]);

  return (
    <div className="flex flex-col h-full min-w-0 gap-3">
      {/* Header bar */}
      <div className="flex flex-col gap-2 pb-2 border-b border-slate-800 shrink-0 min-w-0">
        <div className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-2 min-w-0">
          <div className="flex items-center gap-2 text-xs min-w-0 w-full sm:w-auto sm:flex-1">
            <span className="inline-flex items-center gap-1 px-2 py-1 rounded bg-indigo-500/15 text-indigo-300 font-mono shrink-0">
              <GitBranch className="w-3.5 h-3.5 shrink-0" /> {workspace.branch}
            </span>
            <button
              type="button"
              data-testid="workspace-path-toggle"
              aria-expanded={pathExpanded}
              onClick={() => setPathExpanded((v) => !v)}
              className="inline-flex items-center gap-1 min-w-0 flex-1 text-left text-slate-400 hover:text-slate-200 font-mono rounded px-1.5 py-1 hover:bg-slate-900/80 transition"
              title={workspace.worktree_path}
            >
              <span className="truncate">{workspace.worktree_path}</span>
              {pathExpanded ? (
                <ChevronDown className="w-3.5 h-3.5 shrink-0 text-slate-500" />
              ) : (
                <ChevronRight className="w-3.5 h-3.5 shrink-0 text-slate-500" />
              )}
            </button>
          </div>
          <div className="flex items-center gap-1 bg-slate-900 p-1 rounded-lg border border-slate-800 text-xs max-w-full overflow-x-auto shrink-0 self-start sm:self-auto">
            {(
              [
                ['timeline', 'Timeline', Play],
                ['diff', `Diff${openCommentsCount ? ` (${openCommentsCount})` : ''}`, GitCommit],
                ['terminal', 'Terminal', TerminalIcon],
                ['files', 'Files', FileCode2],
              ] as const
            ).map(([id, label, Icon]) => (
              <button
                key={id}
                onClick={() => setTab(id)}
                className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-md transition whitespace-nowrap shrink-0 ${
                  tab === id ? 'bg-indigo-600 text-white font-medium' : 'text-slate-400 hover:text-slate-200'
                }`}
              >
                <Icon className="w-3.5 h-3.5" /> {label}
              </button>
            ))}
          </div>
        </div>
        {pathExpanded && (
          <div
            data-testid="workspace-path-full"
            className="flex items-start justify-between gap-2 px-2.5 py-2 rounded-lg bg-slate-900/90 border border-slate-800 text-xs"
          >
            <span className="font-mono text-slate-200 break-all select-all min-w-0 flex-1">
              {workspace.worktree_path}
            </span>
            <div className="flex items-center gap-1 shrink-0">
              <button
                type="button"
                onClick={async () => {
                  try {
                    await navigator.clipboard.writeText(workspace.worktree_path);
                    setPathCopied(true);
                    window.setTimeout(() => setPathCopied(false), 1500);
                  } catch {
                    // ignore clipboard error
                  }
                }}
                className="inline-flex items-center gap-1 px-2 py-1 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 text-[11px]"
                title="パスをコピー"
              >
                {pathCopied ? <Check className="w-3 h-3 text-emerald-400" /> : <Copy className="w-3 h-3" />}
                <span>{pathCopied ? 'Copied' : 'Copy'}</span>
              </button>
              <button
                type="button"
                onClick={() => setPathExpanded(false)}
                className="p-1 rounded text-slate-400 hover:text-white hover:bg-slate-800"
                aria-label="パス表示を閉じる"
              >
                <X className="w-3.5 h-3.5" />
              </button>
            </div>
          </div>
        )}
      </div>

      {notice && (
        <div className="px-3 py-1.5 rounded-md bg-indigo-500/10 border border-indigo-500/30 text-indigo-200 text-xs flex justify-between items-center">
          <span>{notice}</span>
          <button onClick={() => setNotice('')} className="text-indigo-300 hover:text-white ml-2">
            ✕
          </button>
        </div>
      )}

      {/* TAB 1: PASEO AGENT TIMELINE */}
      {tab === 'timeline' && (
        <div className="flex flex-col flex-1 min-h-0 gap-3">
          <div className="flex flex-wrap items-center gap-2">
            <select
              value={activeSessionId}
              onChange={(e) => setActiveSessionId(e.target.value)}
              className="bg-slate-900 border border-slate-700 rounded-md px-2.5 py-1.5 text-xs text-slate-200"
            >
              <option value="">+ New Agent Session</option>
              {sessions.map((s) => (
                <option key={s.id} value={s.id}>
                  [{s.provider}] {s.title} ({s.status})
                </option>
              ))}
            </select>
            {!activeSession && (
              <select
                value={provider}
                onChange={(e) => {
                  setProvider(e.target.value);
                  setModel('');
                  setReasoningEffort('');
                }}
                className="bg-slate-900 border border-slate-700 rounded-md px-2.5 py-1.5 text-xs text-slate-200"
              >
                <option value="shell">shell (Built-in Runner)</option>
                <option value="claude">claude (Claude Code)</option>
                <option value="codex">codex (OpenAI Codex)</option>
                <option value="opencode">opencode</option>
                <option value="agy">agy (Antigravity)</option>
                <option value="copilot">copilot</option>
              </select>
            )}
            <ModelSelect
              provider={activeSession?.provider || provider}
              agentId={workspace.agent_id}
              value={model}
              effort={reasoningEffort}
              openTrigger={modelPickerOpenEpoch}
              onChange={(nextModel, nextEffort) => {
                setModel(nextModel);
                setReasoningEffort(nextEffort);
              }}
            />
            {activeSession?.status === 'running' && (
              <button
                onClick={handleStop}
                className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-md bg-rose-600/20 border border-rose-500/40 text-rose-300 text-xs hover:bg-rose-600/30"
              >
                <Square className="w-3 h-3" /> Stop
              </button>
            )}
            <label className="ml-auto flex items-center gap-1.5 text-xs text-slate-400 cursor-pointer">
              <input
                type="checkbox"
                checked={requirePerm}
                onChange={(e) => setRequirePerm(e.target.checked)}
                className="rounded border-slate-700 bg-slate-900 text-indigo-500"
              />
              Require approval gate
            </label>
          </div>

          {/* Pending Permission Approval Cards */}
          {pendingPerms.map((ev) => (
            <div
              key={ev.id}
              className="p-3 rounded-lg bg-amber-500/10 border border-amber-500/40 flex flex-col gap-2"
            >
              <div className="flex items-center gap-2 text-amber-300 text-xs font-semibold">
                <ShieldAlert className="w-4 h-4" /> Permission Required ({ev.payload.tool})
              </div>
              <pre className="text-xs font-mono bg-slate-950/70 p-2 rounded text-amber-100 overflow-x-auto">
                {ev.payload.prompt || ev.payload.command}
              </pre>
              <div className="flex gap-2">
                <button
                  onClick={() => handlePermission(ev.payload.request_id, true)}
                  className="inline-flex items-center gap-1 px-3 py-1 rounded bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-medium"
                >
                  <CheckCircle2 className="w-3.5 h-3.5" /> Approve
                </button>
                <button
                  onClick={() => handlePermission(ev.payload.request_id, false)}
                  className="inline-flex items-center gap-1 px-3 py-1 rounded bg-rose-600 hover:bg-rose-500 text-white text-xs font-medium"
                >
                  <XCircle className="w-3.5 h-3.5" /> Deny
                </button>
              </div>
            </div>
          ))}

          {/* Timeline Stream */}
          <div className="flex-1 overflow-y-auto space-y-2 pr-1 bg-slate-950/60 border border-slate-800/80 rounded-lg p-3 min-h-[240px]">
            {mergedEvents.length === 0 ? (
              <div className="text-center text-slate-500 text-xs py-12">
                Send a prompt or shell command below to execute on the agent.
              </div>
            ) : (
              mergedEvents.map((ev) => {
                const evText = ev.text;
                const sessProvider = String(ev.payload?.provider || activeSession?.provider || provider || '');
                const isAuthCard =
                  ev.kind === 'auth_required' ||
                  ((ev.kind === 'stderr' || ev.kind === 'assistant_message') &&
                    !events.some((x) => x.kind === 'auth_required') &&
                    isProviderAuthErrorText(sessProvider, evText));
                const renderMarkdown = ev.kind === 'assistant_message' && sessProvider !== 'shell';

                return (
                  <div key={ev.id} className="space-y-1.5">
                    <div
                      className={`rounded-md px-3 py-2 break-words ${
                        renderMarkdown ? 'font-sans text-xs' : 'text-xs font-mono whitespace-pre-wrap'
                      } ${
                        ev.kind === 'user_prompt'
                          ? 'bg-indigo-600/20 border border-indigo-500/30 text-indigo-100'
                          : ev.kind === 'auth_required'
                            ? 'bg-amber-500/10 border border-amber-500/40 text-amber-200 font-sans'
                            : ev.kind === 'stderr'
                              ? 'bg-rose-950/50 border border-rose-500/30 text-rose-200'
                              : ev.kind === 'system' || ev.kind === 'tool_call'
                                ? 'bg-slate-900/90 border border-slate-800 text-slate-400'
                                : 'bg-slate-900/40 text-slate-200'
                      }`}
                    >
                      <span className="text-[10px] font-mono uppercase tracking-wider opacity-60 mr-2">
                        [{ev.kind}]
                      </span>
                      {renderMarkdown ? (
                        <MarkdownContent content={evText} className="mt-1 text-[13px]" />
                      ) : (
                        evText
                      )}
                    </div>
                    {isAuthCard && supportsProviderLogin(sessProvider) && (
                      <div className="p-2.5 rounded-lg bg-amber-500/10 border border-amber-500/35 flex flex-wrap items-center justify-between gap-2 text-xs">
                        <span className="inline-flex items-center gap-1.5 text-amber-200">
                          <KeyRound className="w-3.5 h-3.5 text-amber-400" />
                          {providerDisplayName(sessProvider)} の認証エラーを検出しました
                        </span>
                        <button
                          type="button"
                          onClick={() => setLoginProvider(sessProvider)}
                          className="inline-flex items-center gap-1.5 px-3 py-1 rounded-md bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium"
                        >
                          <LogIn className="w-3.5 h-3.5" /> UIからログイン
                        </button>
                      </div>
                    )}
                  </div>
                );
              })
            )}
          </div>

          <PromptQueuePanel
            items={activeWsQueueItems}
            paused={queuePaused}
            sendingItemId={sendingQueueItemId}
            onTogglePause={() => {
              setQueuePaused((prev) => {
                const next = !prev;
                if (!next) {
                  setPromptQueue((items) =>
                    items.map((it) =>
                      it.targetKey === workspaceTargetKey && it.lastError && it.reason !== 'auth_required'
                        ? { ...it, lastError: undefined }
                        : it
                    )
                  );
                }
                return next;
              });
            }}
            onSendNow={(id) => {
              const found = promptQueueRef.current.find((it) => it.id === id);
              if (found) void dispatchWorkspaceQueueItem(found);
            }}
            onUpdatePrompt={(id, nextPrompt) => {
              setPromptQueue((prev) =>
                prev.map((it) => (it.id === id ? { ...it, prompt: nextPrompt } : it))
              );
            }}
            onRemove={(id) => {
              setPromptQueue((prev) => prev.filter((it) => it.id !== id));
            }}
            onClearAll={() => {
              setPromptQueue((prev) => prev.filter((it) => it.targetKey !== workspaceTargetKey));
            }}
            onRequestLogin={(p) => setLoginProvider(p)}
          />

          {/* Prompt Composer */}
          <form onSubmit={handleSendPrompt} className="relative space-y-1.5">
            <ComposerAutocompletePopup
              open={wsAutocompleteOpen}
              trigger={wsAutocompleteToken?.trigger || null}
              query={wsAutocompleteToken?.query || ''}
              provider={effectiveWsProvider}
              items={wsAutocompleteItems}
              activeIndex={wsAutocompleteIdx}
              loading={wsCommandsLoading}
              onActiveIndexChange={setWsAutocompleteIdx}
              onSelect={handleSelectWsAutocomplete}
            />
            <ComposerCommandHintBar command={wsLeadingSlashCmd} />
            <div className="flex gap-2">
              <input
                ref={wsInputRef}
                value={prompt}
                onChange={(e) => {
                  setPrompt(e.target.value);
                  setCursorPos(e.target.selectionStart ?? e.target.value.length);
                  setWsDismissedKey('');
                }}
                onClick={(e) => setCursorPos(e.currentTarget.selectionStart ?? prompt.length)}
                onKeyUp={(e) => setCursorPos(e.currentTarget.selectionStart ?? prompt.length)}
                onKeyDown={(e) => {
                  if (e.nativeEvent.isComposing || e.keyCode === 229) return;
                  if (wsAutocompleteOpen) {
                    if (e.key === 'Escape') {
                      e.preventDefault();
                      setWsDismissedKey(wsAutocompleteKey);
                      return;
                    }
                    if (wsAutocompleteItems.length > 0) {
                      if (e.key === 'ArrowDown') {
                        e.preventDefault();
                        setWsAutocompleteIdx((idx) => (idx + 1) % wsAutocompleteItems.length);
                        return;
                      }
                      if (e.key === 'ArrowUp') {
                        e.preventDefault();
                        setWsAutocompleteIdx((idx) => (idx - 1 + wsAutocompleteItems.length) % wsAutocompleteItems.length);
                        return;
                      }
                      if (e.key === 'Tab' || e.key === 'Enter') {
                        e.preventDefault();
                        const chosen = wsAutocompleteItems[wsAutocompleteIdx] || wsAutocompleteItems[0];
                        if (chosen) handleSelectWsAutocomplete(chosen);
                        return;
                      }
                    }
                  }
                }}
                placeholder={
                  wsQueueReason !== null
                    ? 'キューに追加する指示を入力...'
                    : activeSession
                      ? `Send follow-up prompt to ${activeSession.provider}...`
                      : `Enter prompt or command for ${provider}...`
                }
                className="flex-1 bg-slate-900 border border-slate-700 rounded-lg px-3 py-2 text-sm text-slate-100 focus:outline-none focus:border-indigo-500"
              />
              <button
                type="submit"
                disabled={busy || !prompt.trim()}
                className={`inline-flex items-center gap-1.5 px-4 py-2 rounded-lg disabled:opacity-50 text-white text-sm font-medium ${
                  wsQueueReason !== null ? 'bg-amber-600 hover:bg-amber-500' : 'bg-indigo-600 hover:bg-indigo-500'
                }`}
              >
                {wsQueueReason !== null ? <ListPlus className="w-4 h-4" /> : <Send className="w-4 h-4" />}
                {wsQueueReason !== null ? 'キューに追加' : 'Run'}
              </button>
            </div>
          </form>
        </div>
      )}

      {/* TAB 2: GIT DIFF + VIBE KANBAN INLINE REVIEW COMMENTS */}
      {tab === 'diff' && (
        <div className="flex flex-col flex-1 min-h-0 gap-3 overflow-y-auto pr-1">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2 text-xs text-slate-400">
              <span>Branch: <strong className="text-slate-200 font-mono">{gitStatus?.branch || workspace.branch}</strong></span>
              <span>•</span>
              <span>{diff?.files?.length || 0} changed file(s)</span>
            </div>
            <div className="flex items-center gap-2">
              {openCommentsCount > 0 && (
                <button
                  onClick={handleSendCommentsToAgent}
                  disabled={busy}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-md bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-medium"
                >
                  <Send className="w-3.5 h-3.5" /> Send {openCommentsCount} Comment(s) to Agent
                </button>
              )}
              <button
                onClick={loadDiffAndGit}
                className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-md bg-slate-800 hover:bg-slate-700 text-slate-200 text-xs"
              >
                <RefreshCw className="w-3.5 h-3.5" /> Refresh
              </button>
            </div>
          </div>

          {/* Commit form */}
          <form onSubmit={handleCommit} className="flex flex-wrap items-center gap-2 bg-slate-900/70 p-2.5 rounded-lg border border-slate-800">
            <input
              value={commitMsg}
              onChange={(e) => setCommitMsg(e.target.value)}
              placeholder="Commit message for changes..."
              className="flex-1 min-w-[200px] bg-slate-950 border border-slate-700 rounded px-2.5 py-1.5 text-xs text-slate-100"
            />
            <button
              type="button"
              onClick={handleGenerateCommitMessage}
              disabled={busy || generatingCommitMsg || !diff || diff.files.length === 0}
              title="変更差分からコミットメッセージを自動生成"
              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded bg-slate-800 hover:bg-slate-700 border border-slate-700 disabled:opacity-50 text-indigo-200 text-xs font-medium"
            >
              <Sparkles className={`w-3.5 h-3.5 ${generatingCommitMsg ? 'animate-pulse text-indigo-400' : 'text-indigo-300'}`} />
              {generatingCommitMsg ? '生成中...' : '生成'}
            </button>
            <label className="flex items-center gap-1 text-xs text-slate-400">
              <input type="checkbox" checked={commitPush} onChange={(e) => setCommitPush(e.target.checked)} />
              Push
            </label>
            <button
              type="submit"
              disabled={busy || generatingCommitMsg || !commitMsg.trim()}
              className="inline-flex items-center gap-1 px-3 py-1.5 rounded bg-indigo-600 hover:bg-indigo-500 disabled:opacity-50 text-white text-xs font-medium"
            >
              <GitCommit className="w-3.5 h-3.5" /> Commit
            </button>
          </form>

          {/* Inline review comments list */}
          {comments.length > 0 && (
            <div className="space-y-1.5">
              <div className="text-xs font-semibold text-slate-300">Inline Review Comments</div>
              {comments.map((c) => (
                <div key={c.id} className="p-2 rounded bg-slate-900 border border-slate-800 text-xs flex justify-between gap-2">
                  <div>
                    <span className="font-mono text-indigo-300">
                      {c.file_path}:{c.line_number}
                    </span>{' '}
                    <span className="text-slate-200">{c.body}</span>
                  </div>
                  <span
                    className={`px-1.5 py-0.5 rounded text-[10px] h-fit ${
                      c.status === 'open' ? 'bg-amber-500/20 text-amber-300' : 'bg-emerald-500/20 text-emerald-300'
                    }`}
                  >
                    {c.status}
                  </span>
                </div>
              ))}
            </div>
          )}

          {/* Diff files */}
          {!diff || diff.files.length === 0 ? (
            <div className="text-center text-slate-500 text-xs py-10 border border-dashed border-slate-800 rounded-lg">
              Working tree is clean — no uncommitted changes yet.
            </div>
          ) : (
            diff.files.map((f) => (
              <div key={f.path} className="rounded-lg border border-slate-800 overflow-hidden bg-slate-950">
                <div className="flex items-center justify-between px-3 py-2 bg-slate-900 border-b border-slate-800 text-xs">
                  <span className="font-mono text-slate-200">{f.path}</span>
                  <div className="flex items-center gap-3">
                    <span className="text-emerald-400 font-mono">+{f.additions}</span>
                    <span className="text-rose-400 font-mono">-{f.deletions}</span>
                    <button
                      onClick={() => setCommentDraft({ file: f.path, line: 1, body: '' })}
                      className="inline-flex items-center gap-1 px-2 py-0.5 rounded bg-indigo-500/20 text-indigo-300 hover:bg-indigo-500/30"
                    >
                      <MessageSquarePlus className="w-3 h-3" /> Comment
                    </button>
                  </div>
                </div>
                {commentDraft?.file === f.path && (
                  <div className="p-2.5 bg-indigo-950/30 border-b border-indigo-500/30 flex flex-wrap gap-2 items-center">
                    <input
                      type="number"
                      min={1}
                      value={commentDraft.line}
                      onChange={(e) => setCommentDraft({ ...commentDraft, line: Number(e.target.value) || 1 })}
                      className="w-20 bg-slate-900 border border-slate-700 rounded px-2 py-1 text-xs"
                      placeholder="Line"
                    />
                    <input
                      value={commentDraft.body}
                      onChange={(e) => setCommentDraft({ ...commentDraft, body: e.target.value })}
                      placeholder="Leave review feedback for the coding agent..."
                      className="flex-1 bg-slate-900 border border-slate-700 rounded px-2.5 py-1 text-xs"
                    />
                    <button
                      onClick={handleAddComment}
                      className="px-2.5 py-1 rounded bg-indigo-600 text-white text-xs font-medium"
                    >
                      Add
                    </button>
                    <button onClick={() => setCommentDraft(null)} className="text-xs text-slate-400">
                      Cancel
                    </button>
                  </div>
                )}
                <HighlightedDiffBlock patch={f.patch} filePath={f.path} maxHeightClass="max-h-[420px]" />
              </div>
            ))
          )}
        </div>
      )}

      {/* TAB 3: INTERACTIVE PTY TERMINAL (kept mounted once opened so running shell survives tab switches) */}
      {terminalMounted && terminalLookupDone && (
        <div className={tab === 'terminal' ? 'flex-1 flex flex-col min-h-0' : 'hidden'}>
          <TerminalPane
            workspaceId={workspace.id}
            terminalId={workspaceTerminalId || undefined}
            persist
            syncGeneration={syncGeneration}
            active={tab === 'terminal'}
            onTerminalIdChange={setWorkspaceTerminalId}
            className="min-h-[340px]"
          />
        </div>
      )}

      {/* TAB 4: WORKSPACE FILE EXPLORER & EDITOR */}
      {tab === 'files' && (
        <div className="grid grid-cols-1 md:grid-cols-3 gap-3 flex-1 min-h-0 overflow-y-auto md:overflow-hidden">
          <div className="flex flex-col bg-slate-950 border border-slate-800 rounded-lg p-2 min-h-[200px] max-h-[340px] md:max-h-none md:min-h-0">
            <div className="flex items-center justify-between gap-2 mb-2 px-1 shrink-0">
              <span className="text-xs font-semibold text-slate-400">Workspace Files</span>
              <button
                type="button"
                onClick={loadFiles}
                disabled={filesLoading}
                className="text-slate-400 hover:text-white disabled:opacity-50"
                title="ファイル一覧を更新"
                aria-label="ファイル一覧を更新"
              >
                <RefreshCw className={`w-3.5 h-3.5 ${filesLoading ? 'animate-spin text-indigo-400' : ''}`} />
              </button>
            </div>
            {/* All / Changed mode toggle */}
            <div className="grid grid-cols-2 gap-1 p-0.5 mb-2 rounded-md bg-slate-900 border border-slate-800 text-xs shrink-0">
              <button
                type="button"
                data-testid="workspace-files-mode-all"
                onClick={() => setFileViewMode('all')}
                className={`px-2 py-1 rounded transition font-medium ${
                  fileViewMode === 'all'
                    ? 'bg-indigo-600 text-white'
                    : 'text-slate-400 hover:text-slate-200'
                }`}
              >
                全体
              </button>
              <button
                type="button"
                data-testid="workspace-files-mode-changed"
                onClick={() => setFileViewMode('changed')}
                className={`inline-flex items-center justify-center gap-1.5 px-2 py-1 rounded transition font-medium ${
                  fileViewMode === 'changed'
                    ? 'bg-indigo-600 text-white'
                    : 'text-slate-400 hover:text-slate-200'
                }`}
              >
                <span>変更中</span>
                <span
                  className={`px-1.5 py-0.2 rounded-full text-[10px] font-mono ${
                    fileViewMode === 'changed'
                      ? 'bg-indigo-500/50 text-white'
                      : changedFiles.length > 0
                        ? 'bg-amber-500/20 text-amber-300'
                        : 'bg-slate-800 text-slate-400'
                  }`}
                >
                  {changedFiles.length}
                </span>
              </button>
            </div>
            {/* Quick search */}
            <div className="relative mb-2 shrink-0">
              <Search className="w-3.5 h-3.5 text-slate-500 absolute left-2 top-1/2 -translate-y-1/2 pointer-events-none" />
              <input
                type="text"
                value={fileSearch}
                onChange={(e) => setFileSearch(e.target.value)}
                placeholder={fileViewMode === 'changed' ? '変更ファイルを絞り込み...' : 'ファイル検索...'}
                className="w-full pl-7 pr-6 py-1 rounded bg-slate-900 border border-slate-800 text-xs text-slate-200 placeholder:text-slate-500 focus:outline-none focus:border-indigo-500/60"
              />
              {fileSearch && (
                <button
                  type="button"
                  onClick={() => setFileSearch('')}
                  className="absolute right-1.5 top-1/2 -translate-y-1/2 text-slate-500 hover:text-slate-200"
                  aria-label="検索をクリア"
                >
                  <X className="w-3 h-3" />
                </button>
              )}
            </div>
            <div className="flex-1 min-h-0 overflow-y-auto space-y-0.5">
              {fileViewMode === 'changed' ? (
                filteredChangedFiles.length === 0 ? (
                  <div className="text-center text-slate-500 text-xs py-6">
                    {fileSearch.trim() ? '一致する変更ファイルがありません' : '変更中のファイルはありません'}
                  </div>
                ) : (
                  filteredChangedFiles.map((cf) => {
                    const badge = gitStatusBadgeInfo(cf.status);
                    const isDeleted = cf.status.includes('D');
                    return (
                      <button
                        key={cf.path}
                        type="button"
                        data-testid={`workspace-changed-entry-${cf.path}`}
                        onClick={() => {
                          if (isDeleted) {
                            setNotice(`${cf.path} は削除されています`);
                            return;
                          }
                          handleOpenFile(cf.path);
                        }}
                        className={`w-full flex items-center gap-1.5 px-2 py-1 rounded text-xs font-mono transition text-left ${
                          selectedFile === cf.path
                            ? 'bg-indigo-600/30 text-indigo-200'
                            : 'text-slate-300 hover:bg-slate-900'
                        }`}
                        title={cf.path}
                      >
                        <span
                          className={`px-1 py-0.2 rounded border text-[10px] font-mono leading-tight shrink-0 ${badge.className}`}
                        >
                          {badge.label}
                        </span>
                        <span className={`truncate flex-1 min-w-0 ${isDeleted ? 'line-through text-slate-500' : ''}`}>
                          {cf.path}
                        </span>
                        {(cf.additions !== undefined || cf.deletions !== undefined) && (
                          <span className="text-[10px] shrink-0 tabular-nums">
                            {cf.additions ? <span className="text-emerald-400">+{cf.additions}</span> : null}
                            {cf.deletions ? <span className="text-rose-400 ml-1">-{cf.deletions}</span> : null}
                          </span>
                        )}
                      </button>
                    );
                  })
                )
              ) : fileSearch.trim() && fsRootEntries !== null ? (
                fileSearchLoading ? (
                  <div className="flex items-center justify-center gap-1.5 py-6 text-xs text-slate-500">
                    <Loader2 className="w-3.5 h-3.5 animate-spin text-indigo-400" />
                    <span>検索中...</span>
                  </div>
                ) : !fileSearchResults || fileSearchResults.length === 0 ? (
                  <div className="text-center text-slate-500 text-xs py-6">一致するファイルがありません</div>
                ) : (
                  fileSearchResults.map((f) => {
                    const change = changedStatusByPath.get(f.path);
                    const badge = change ? gitStatusBadgeInfo(change.status) : null;
                    return (
                      <button
                        key={f.path}
                        type="button"
                        data-testid={`workspace-file-entry-${f.path}`}
                        onClick={() => handleOpenFile(f.path)}
                        className={`w-full flex items-center gap-1.5 px-2 py-1 rounded text-xs font-mono transition text-left ${
                          selectedFile === f.path
                            ? 'bg-indigo-600/30 text-indigo-200'
                            : 'text-slate-300 hover:bg-slate-900'
                        }`}
                        title={f.path}
                      >
                        <FileCode2 className="w-3.5 h-3.5 text-slate-500 shrink-0" />
                        <span className="truncate flex-1 min-w-0">{f.path}</span>
                        {badge && (
                          <span
                            className={`px-1 py-0.2 rounded border text-[10px] font-mono leading-tight shrink-0 ${badge.className}`}
                          >
                            {badge.label}
                          </span>
                        )}
                      </button>
                    );
                  })
                )
              ) : fsRootEntries !== null ? (
                fsRootEntries.length === 0 ? (
                  <div className="text-center text-slate-500 text-xs py-6">ファイルがありません</div>
                ) : (
                  renderBrowseEntries(fsRootEntries, 0)
                )
              ) : filteredFallbackFiles.length === 0 ? (
                <div className="text-center text-slate-500 text-xs py-6">
                  {filesLoading ? '読み込み中...' : 'ファイルがありません'}
                </div>
              ) : (
                filteredFallbackFiles.map((f) => {
                  const change = changedStatusByPath.get(f.path);
                  const badge = change ? gitStatusBadgeInfo(change.status) : null;
                  return (
                    <button
                      key={f.path}
                      type="button"
                      data-testid={`workspace-file-entry-${f.path}`}
                      onClick={() => handleOpenFile(f.path)}
                      className={`w-full flex items-center gap-1.5 px-2 py-1 rounded text-xs font-mono transition text-left ${
                        selectedFile === f.path
                          ? 'bg-indigo-600/30 text-indigo-200'
                          : 'text-slate-300 hover:bg-slate-900'
                      }`}
                      title={f.path}
                    >
                      <FileCode2 className="w-3.5 h-3.5 text-slate-500 shrink-0" />
                      <span className="truncate flex-1 min-w-0">{f.path}</span>
                      {badge && (
                        <span
                          className={`px-1 py-0.2 rounded border text-[10px] font-mono leading-tight shrink-0 ${badge.className}`}
                        >
                          {badge.label}
                        </span>
                      )}
                    </button>
                  );
                })
              )}
            </div>
          </div>
          <div className="md:col-span-2 flex flex-col bg-slate-950 border border-slate-800 rounded-lg overflow-hidden min-h-[260px] md:min-h-0">
            <div className="flex items-center justify-between gap-2 px-3 py-1.5 bg-slate-900 border-b border-slate-800 text-xs shrink-0">
              <div className="flex items-center gap-1.5 min-w-0">
                <span className="font-mono text-slate-300 truncate" title={selectedFile || undefined}>
                  {selectedFile || 'Select a file to view or edit'}
                </span>
                {selectedFile && changedStatusByPath.has(selectedFile) && (() => {
                  const badge = gitStatusBadgeInfo(changedStatusByPath.get(selectedFile)!.status);
                  return (
                    <span className={`px-1 py-0.2 rounded border text-[10px] font-mono leading-tight shrink-0 ${badge.className}`}>
                      {badge.label}
                    </span>
                  );
                })()}
              </div>
              {selectedFile && (
                <button
                  onClick={handleSaveFile}
                  disabled={busy || !fileDirty}
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded bg-indigo-600 hover:bg-indigo-500 disabled:opacity-40 text-white shrink-0"
                >
                  <Save className="w-3.5 h-3.5" /> Save
                </button>
              )}
            </div>
            <textarea
              value={fileContent}
              onChange={(e) => {
                setFileContent(e.target.value);
                setFileDirty(true);
              }}
              disabled={!selectedFile}
              spellCheck={false}
              className="flex-1 min-h-[240px] p-3 bg-transparent text-xs font-mono text-slate-200 focus:outline-none resize-none"
            />
          </div>
        </div>
      )}

      {loginProvider && (
        <ProviderLoginModal
          open={Boolean(loginProvider)}
          agentId={workspace.agent_id}
          provider={loginProvider}
          workDir={workspace.worktree_path}
          queuedCount={activeWsQueueItems.filter((it) => matchesLoginTarget(it, workspace.agent_id, loginProvider)).length}
          queueAutoSend={!queuePaused}
          onClose={() => setLoginProvider('')}
          onSuccess={() => {
            if (unresolvedAuthError) {
              const sig = `${workspaceTargetKey}:${
                unresolvedAuthError.authEventId ?? unresolvedAuthError.promptEventId ?? unresolvedAuthError.message
              }`;
              clearedAuthRef.current.add(sig);
              setAuthClearEpoch((n) => n + 1);
            }
            setPromptQueue((prev) =>
              prev.map((it) =>
                it.targetKey === workspaceTargetKey &&
                matchesLoginTarget(it, workspace.agent_id, loginProvider) &&
                (it.reason === 'auth_required' || Boolean(it.lastError))
                  ? { ...it, reason: 'manual' as QueueReason, reasonDetail: undefined, lastError: undefined }
                  : it
              )
            );
            invalidateAgentQuota(workspace.agent_id, loginProvider);
            setNotice(`${providerDisplayName(loginProvider)} のログインが完了しました`);
          }}
        />
      )}
    </div>
  );
}
