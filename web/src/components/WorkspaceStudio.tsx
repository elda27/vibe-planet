import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  CheckCircle2,
  FileCode2,
  GitBranch,
  GitCommit,
  KeyRound,
  ListPlus,
  LogIn,
  MessageSquarePlus,
  Play,
  RefreshCw,
  Save,
  Send,
  ShieldAlert,
  Sparkles,
  Square,
  Terminal as TerminalIcon,
  XCircle,
} from 'lucide-react';
import {
  AgentCommandsResponse,
  AgentSession,
  AutocompleteTrigger,
  FileEntry,
  GitDiffResult,
  GitGenerateCommitMessageResult,
  GitStatusResult,
  LiveEvent,
  ProviderCommand,
  ReviewComment,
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

interface Props {
  workspace: Workspace;
  taskId?: string;
  initialSessionId?: string;
  initialTab?: 'timeline' | 'diff' | 'terminal' | 'files';
  liveEvents: LiveEvent[];
  syncGeneration?: number;
  onActiveSessionChange?: (sessionId: string) => void;
}

export function WorkspaceStudio({
  workspace,
  taskId,
  initialSessionId,
  initialTab,
  liveEvents,
  syncGeneration,
  onActiveSessionChange,
}: Props) {
  const [tab, setTab] = useState<'timeline' | 'diff' | 'terminal' | 'files'>(initialTab || 'timeline');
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

  // Files state
  const [files, setFiles] = useState<FileEntry[]>([]);
  const [selectedFile, setSelectedFile] = useState('');
  const [fileContent, setFileContent] = useState('');
  const [fileDirty, setFileDirty] = useState(false);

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
    try {
      const res = await apiFetch<{ files: FileEntry[] }>(`/api/v1/workspaces/${workspace.id}/files`);
      setFiles(res.files || []);
    } catch (e: any) {
      setNotice(e.message);
    }
  }, [workspace.id]);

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

  return (
    <div className="flex flex-col h-full gap-3">
      {/* Header bar */}
      <div className="flex flex-wrap items-center justify-between gap-2 pb-2 border-b border-slate-800">
        <div className="flex items-center gap-2 text-xs">
          <span className="inline-flex items-center gap-1 px-2 py-1 rounded bg-indigo-500/15 text-indigo-300 font-mono">
            <GitBranch className="w-3.5 h-3.5" /> {workspace.branch}
          </span>
          <span className="text-slate-500 font-mono truncate max-w-[260px]" title={workspace.worktree_path}>
            {workspace.worktree_path}
          </span>
        </div>
        <div className="flex items-center gap-1 bg-slate-900 p-1 rounded-lg border border-slate-800 text-xs">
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
              className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-md transition ${
                tab === id ? 'bg-indigo-600 text-white font-medium' : 'text-slate-400 hover:text-slate-200'
              }`}
            >
              <Icon className="w-3.5 h-3.5" /> {label}
            </button>
          ))}
        </div>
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
        <div className="grid grid-cols-1 md:grid-cols-3 gap-3 flex-1 min-h-[340px]">
          <div className="bg-slate-950 border border-slate-800 rounded-lg p-2 overflow-y-auto max-h-[420px]">
            <div className="flex items-center justify-between mb-2 px-1">
              <span className="text-xs font-semibold text-slate-400">Workspace Files</span>
              <button onClick={loadFiles} className="text-slate-400 hover:text-white">
                <RefreshCw className="w-3.5 h-3.5" />
              </button>
            </div>
            <div className="space-y-0.5">
              {files
                .filter((f) => !f.is_dir)
                .map((f) => (
                  <button
                    key={f.path}
                    onClick={() => handleOpenFile(f.path)}
                    className={`w-full text-left px-2 py-1 rounded text-xs font-mono truncate ${
                      selectedFile === f.path
                        ? 'bg-indigo-600/30 text-indigo-200'
                        : 'text-slate-300 hover:bg-slate-900'
                    }`}
                  >
                    {f.path}
                  </button>
                ))}
            </div>
          </div>
          <div className="md:col-span-2 flex flex-col bg-slate-950 border border-slate-800 rounded-lg overflow-hidden">
            <div className="flex items-center justify-between px-3 py-1.5 bg-slate-900 border-b border-slate-800 text-xs">
              <span className="font-mono text-slate-300">{selectedFile || 'Select a file to view or edit'}</span>
              {selectedFile && (
                <button
                  onClick={handleSaveFile}
                  disabled={busy || !fileDirty}
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded bg-indigo-600 hover:bg-indigo-500 disabled:opacity-40 text-white"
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
              className="flex-1 min-h-[300px] p-3 bg-transparent text-xs font-mono text-slate-200 focus:outline-none resize-none"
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
