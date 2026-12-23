import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Cpu,
  GitBranch,
  Link2,
  Maximize2,
  Minimize2,
  Plus,
  RotateCw,
  Terminal as TerminalIcon,
  Trash2,
  X,
} from 'lucide-react';
import {
  Agent,
  GitWorktreeInfo,
  GitWorktreeListResult,
  LiveEvent,
  TerminalSession,
  Workspace,
  apiFetch,
} from '../api/client';
import { TerminalPane, TerminalStatus } from '../components/TerminalPane';
import { WorkDirAutocomplete, WorkDirSuggestion } from '../components/WorkDirAutocomplete';

export interface ShellLaunchRequest {
  kind: 'agent' | 'workspace';
  agentId?: string;
  workspaceId?: string;
  workDir?: string;
  label?: string;
  terminalId?: string;
  nonce: number;
}

interface ShellTab {
  id: string;
  kind: 'agent' | 'workspace';
  agentId?: string;
  workspaceId?: string;
  workDir?: string;
  terminalId?: string;
  label: string;
  subtitle?: string;
  status: TerminalStatus;
}

interface Props {
  agents: Agent[];
  workspaces: Workspace[];
  visible?: boolean;
  launchRequest?: ShellLaunchRequest | null;
  onConsumeLaunchRequest?: () => void;
  liveEvents?: LiveEvent[];
  syncGeneration?: number;
  fullscreen: boolean;
  onFullscreenChange: (fs: boolean) => void;
  onNavigateAgents: () => void;
}

const SESSION_TABS_KEY = 'vp_shell_tab_terminal_ids';

function readStoredTabTerminalIds(): string[] {
  if (typeof window === 'undefined') return [];
  try {
    const raw = window.sessionStorage.getItem(SESSION_TABS_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    if (Array.isArray(parsed)) {
      return parsed.filter((v): v is string => typeof v === 'string' && v.length > 0);
    }
  } catch {
    // ignore
  }
  return [];
}

function saveStoredTabTerminalIds(ids: string[]) {
  if (typeof window === 'undefined') return;
  try {
    window.sessionStorage.setItem(SESSION_TABS_KEY, JSON.stringify(ids));
  } catch {
    // ignore
  }
}

function makeTabId(): string {
  return `sh-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 7)}`;
}

function shortenPath(p?: string): string {
  if (!p) return '';
  const parts = p.split('/').filter(Boolean);
  if (parts.length <= 2) return p;
  return `…/${parts.slice(-2).join('/')}`;
}

export function ShellPage({
  agents,
  workspaces,
  visible = true,
  launchRequest,
  onConsumeLaunchRequest,
  liveEvents = [],
  syncGeneration = 0,
  fullscreen,
  onFullscreenChange,
  onNavigateAgents,
}: Props) {
  const onlineAgents = useMemo(() => agents.filter((a) => a.status === 'online'), [agents]);

  const [tabs, setTabs] = useState<ShellTab[]>([]);
  const [activeTabId, setActiveTabId] = useState<string>('');
  const [showNewModal, setShowNewModal] = useState(false);
  const [remoteSessions, setRemoteSessions] = useState<TerminalSession[]>([]);
  const [sessionsHydrated, setSessionsHydrated] = useState(false);

  // New-session modal form state
  const [selectedAgentId, setSelectedAgentId] = useState('');
  const [customWorkDir, setCustomWorkDir] = useState('');

  // Dynamic height tracking for mobile soft keyboards via visualViewport
  const containerRef = useRef<HTMLDivElement | null>(null);
  const [viewportHeight, setViewportHeight] = useState<number | null>(null);
  const [softKeyboardOpen, setSoftKeyboardOpen] = useState(false);
  const autoOpenedRef = useRef(false);
  const lastConsumedLaunchNonceRef = useRef<number>(0);
  const initialStoredIdsRef = useRef<string[]>(readStoredTabTerminalIds());
  const lastTerminalEventSeqRef = useRef<number>(0);
  const tabsRef = useRef<ShellTab[]>(tabs);
  tabsRef.current = tabs;

  const buildTabFromSession = useCallback(
    (s: TerminalSession): ShellTab => {
      const ag = agents.find((a) => a.id === s.agent_id);
      const ws = s.workspace_id ? workspaces.find((w) => w.id === s.workspace_id) : undefined;
      if (s.workspace_id) {
        return {
          id: makeTabId(),
          kind: 'workspace',
          workspaceId: s.workspace_id,
          agentId: s.agent_id,
          workDir: s.work_dir || ws?.worktree_path,
          terminalId: s.terminal_id,
          label: s.label || s.workspace_name || ws?.branch || ws?.name || 'Workspace',
          subtitle: s.work_dir || ws?.worktree_path || ag?.name || '',
          status: 'connecting',
        };
      }
      const baseName = s.label || s.agent_name || ag?.name || 'Agent';
      const label =
        s.label || (s.work_dir ? `${baseName}:${shortenPath(s.work_dir)}` : baseName);
      return {
        id: makeTabId(),
        kind: 'agent',
        agentId: s.agent_id,
        workDir: s.work_dir || undefined,
        terminalId: s.terminal_id,
        label,
        subtitle: s.work_dir || ag?.allowed_roots?.[0] || ag?.hostname || '',
        status: 'connecting',
      };
    },
    [agents, workspaces]
  );

  const loadRemoteSessions = useCallback(async () => {
    try {
      const res = await apiFetch<{ terminals: TerminalSession[] }>('/api/v1/terminals');
      const list = res.terminals || [];
      setRemoteSessions(list);
      return list;
    } catch {
      return [] as TerminalSession[];
    }
  }, []);

  // Persist this browser tab's active terminal IDs across same-tab reloads
  useEffect(() => {
    if (!sessionsHydrated) return;
    const ids = tabs.map((t) => t.terminalId).filter((id): id is string => Boolean(id));
    saveStoredTabTerminalIds(ids);
  }, [tabs, sessionsHydrated]);

  // Hydrate existing detached / reloaded terminal sessions from server on mount
  useEffect(() => {
    let cancelled = false;
    loadRemoteSessions()
      .then((list) => {
        if (cancelled) return;
        const storedSet = new Set(initialStoredIdsRef.current);
        const existingOpenIds = new Set(
          tabsRef.current.map((t) => t.terminalId).filter((id): id is string => Boolean(id))
        );
        const restorable = list.filter(
          (s) => !existingOpenIds.has(s.terminal_id) && (storedSet.has(s.terminal_id) || !s.attached)
        );
        if (restorable.length > 0) {
          const restoredTabs = restorable.map(buildTabFromSession);
          autoOpenedRef.current = true;
          setTabs((prev) => [...prev, ...restoredTabs]);
          setActiveTabId((cur) => cur || restoredTabs[0].id);
        } else if (list.length > 0 && tabsRef.current.length === 0) {
          // Existing sessions are currently attached in another tab/device; let user choose to reattach or open new
          autoOpenedRef.current = true;
        }
      })
      .finally(() => {
        if (!cancelled) {
          setSessionsHydrated(true);
        }
      });
    return () => {
      cancelled = true;
    };
    // Run once on mount to restore persisted sessions
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Refresh remote sessions list when global WS reconnects, modal opens, or terminal events arrive
  useEffect(() => {
    if (!syncGeneration) return;
    void loadRemoteSessions();
  }, [syncGeneration, loadRemoteSessions]);

  useEffect(() => {
    if (!liveEvents.length) return;
    let shouldReload = false;
    let maxSeq = lastTerminalEventSeqRef.current;
    for (const ev of liveEvents) {
      if (ev.seq <= lastTerminalEventSeqRef.current) continue;
      if (ev.seq > maxSeq) maxSeq = ev.seq;
      if (
        ev.type === 'terminal.opened' ||
        ev.type === 'terminal.updated' ||
        ev.type === 'terminal.closed'
      ) {
        shouldReload = true;
      }
    }
    lastTerminalEventSeqRef.current = maxSeq;
    if (shouldReload) {
      void loadRemoteSessions();
    }
  }, [liveEvents, loadRemoteSessions]);

  useEffect(() => {
    if (!visible) return;
    const vv = window.visualViewport;
    if (!vv) return;
    const syncHeight = () => {
      // Only override when virtual keyboard visibly shrinks the viewport compared to window.innerHeight
      // or when in fullscreen mobile mode so the toolbar always docks right above the soft keyboard.
      const top = containerRef.current?.getBoundingClientRect().top ?? 0;
      const visibleTop = Math.max(0, top - vv.offsetTop);
      const keyboardVisible = vv.height < window.innerHeight - 80;
      setSoftKeyboardOpen(keyboardVisible);
      if (keyboardVisible || fullscreen) {
        const avail = Math.max(140, Math.floor(vv.height - visibleTop));
        setViewportHeight(avail);
      } else {
        setViewportHeight(null);
      }
    };
    syncHeight();
    vv.addEventListener('resize', syncHeight);
    vv.addEventListener('scroll', syncHeight);
    window.addEventListener('resize', syncHeight);
    return () => {
      vv.removeEventListener('resize', syncHeight);
      vv.removeEventListener('scroll', syncHeight);
      window.removeEventListener('resize', syncHeight);
    };
  }, [fullscreen, visible]);

  const openAgentTab = useCallback(
    (agentId: string, workDir?: string, labelOverride?: string, terminalId?: string) => {
      if (terminalId) {
        const existing = tabsRef.current.find((t) => t.terminalId === terminalId);
        if (existing) {
          setActiveTabId(existing.id);
          return;
        }
      }
      const ag = agents.find((a) => a.id === agentId);
      const dir = (workDir || '').trim();
      const baseName = labelOverride || ag?.name || 'Agent';
      const label = labelOverride || (dir ? `${baseName}:${shortenPath(dir)}` : baseName);
      const tab: ShellTab = {
        id: makeTabId(),
        kind: 'agent',
        agentId,
        workDir: dir || undefined,
        terminalId: terminalId || undefined,
        label,
        subtitle: dir || ag?.allowed_roots?.[0] || ag?.hostname || '',
        status: 'connecting',
      };
      setTabs((prev) => {
        if (terminalId && prev.some((t) => t.terminalId === terminalId)) {
          return prev;
        }
        return [...prev, tab];
      });
      setActiveTabId(tab.id);
    },
    [agents]
  );

  const openWorkspaceTab = useCallback(
    (workspaceId: string, terminalId?: string, labelOverride?: string) => {
      if (terminalId) {
        const existing = tabsRef.current.find((t) => t.terminalId === terminalId);
        if (existing) {
          setActiveTabId(existing.id);
          return;
        }
      }
      const ws = workspaces.find((w) => w.id === workspaceId);
      const ag = ws ? agents.find((a) => a.id === ws.agent_id) : undefined;
      const tab: ShellTab = {
        id: makeTabId(),
        kind: 'workspace',
        workspaceId,
        agentId: ws?.agent_id,
        workDir: ws?.worktree_path,
        terminalId: terminalId || undefined,
        label: labelOverride || (ws ? `${ws.branch || ws.name}` : 'Workspace'),
        subtitle: ws ? `${ag ? ag.name + ' • ' : ''}${ws.worktree_path}` : '',
        status: 'connecting',
      };
      setTabs((prev) => {
        if (terminalId && prev.some((t) => t.terminalId === terminalId)) {
          return prev;
        }
        return [...prev, tab];
      });
      setActiveTabId(tab.id);
    },
    [workspaces, agents]
  );

  // Consume external launch request (e.g. clicking "Shell" from AgentsPage, ProjectsPage, ChatPage, or deep-link hash)
  useEffect(() => {
    if (!launchRequest) return;
    if (launchRequest.nonce === lastConsumedLaunchNonceRef.current) return;
    lastConsumedLaunchNonceRef.current = launchRequest.nonce;
    if (launchRequest.kind === 'workspace' && launchRequest.workspaceId) {
      openWorkspaceTab(launchRequest.workspaceId, launchRequest.terminalId, launchRequest.label);
      autoOpenedRef.current = true;
      onConsumeLaunchRequest?.();
      return;
    }
    if (launchRequest.kind === 'agent' && launchRequest.agentId) {
      openAgentTab(
        launchRequest.agentId,
        launchRequest.workDir,
        launchRequest.label,
        launchRequest.terminalId
      );
      autoOpenedRef.current = true;
      onConsumeLaunchRequest?.();
    }
  }, [launchRequest, openAgentTab, openWorkspaceTab, onConsumeLaunchRequest]);

  // Auto-open a default shell tab on first visit when an online agent is available and no sessions were restored
  useEffect(() => {
    if (!sessionsHydrated) return;
    if (autoOpenedRef.current) return;
    if (tabs.length > 0) {
      autoOpenedRef.current = true;
      return;
    }
    if (onlineAgents.length > 0) {
      autoOpenedRef.current = true;
      openAgentTab(onlineAgents[0].id);
    }
  }, [sessionsHydrated, onlineAgents, tabs.length, openAgentTab]);

  // Keep modal defaults populated
  useEffect(() => {
    if (!selectedAgentId && onlineAgents.length > 0) {
      setSelectedAgentId(onlineAgents[0].id);
    }
  }, [onlineAgents, selectedAgentId]);

  // Exit fullscreen when hiding or unmounting ShellPage
  useEffect(() => {
    if (!visible && fullscreen) {
      onFullscreenChange(false);
    }
  }, [visible, fullscreen, onFullscreenChange]);

  useEffect(() => {
    return () => {
      onFullscreenChange(false);
    };
  }, [onFullscreenChange]);

  const handleAttachRemoteSession = useCallback(
    (s: TerminalSession) => {
      const existing = tabsRef.current.find((t) => t.terminalId === s.terminal_id);
      if (existing) {
        setActiveTabId(existing.id);
        setShowNewModal(false);
        return;
      }
      const tab = buildTabFromSession(s);
      autoOpenedRef.current = true;
      setTabs((prev) => [...prev, tab]);
      setActiveTabId(tab.id);
      setShowNewModal(false);
    },
    [buildTabFromSession]
  );

  const handleTerminateRemoteSession = useCallback(async (terminalId: string) => {
    try {
      await apiFetch(`/api/v1/terminals/${encodeURIComponent(terminalId)}`, { method: 'DELETE' });
    } catch {
      // ignore if already exited
    }
    setRemoteSessions((prev) => prev.filter((s) => s.terminal_id !== terminalId));
  }, []);

  const handleCloseTab = (id: string) => {
    const closing = tabsRef.current.find((t) => t.id === id);
    if (closing?.terminalId) {
      void handleTerminateRemoteSession(closing.terminalId);
    }
    setTabs((prev) => {
      const idx = prev.findIndex((t) => t.id === id);
      const next = prev.filter((t) => t.id !== id);
      if (activeTabId === id) {
        const fallback = next[Math.min(idx, next.length - 1)];
        setActiveTabId(fallback?.id || '');
      }
      return next;
    });
  };

  const handleStatusChange = useCallback((tabId: string, status: TerminalStatus) => {
    setTabs((prev) => prev.map((t) => (t.id === tabId ? { ...t, status } : t)));
  }, []);

  const handleTerminalIdChange = useCallback((tabId: string, terminalId: string) => {
    setTabs((prev) =>
      prev.map((t) => (t.id === tabId ? { ...t, terminalId: terminalId || undefined } : t))
    );
  }, []);

  const unopenedRemoteSessions = useMemo(() => {
    const openIds = new Set(tabs.map((t) => t.terminalId).filter((id): id is string => Boolean(id)));
    return remoteSessions.filter((s) => !openIds.has(s.terminal_id));
  }, [remoteSessions, tabs]);

  const handleCreateSession = (e: React.FormEvent) => {
    e.preventDefault();
    const agId = selectedAgentId || onlineAgents[0]?.id;
    if (!agId) return;
    openAgentTab(agId, customWorkDir);
    setShowNewModal(false);
    setCustomWorkDir('');
  };

  const selectedModalAgent = onlineAgents.find((a) => a.id === selectedAgentId) || onlineAgents[0] || null;
  const [modalWorktrees, setModalWorktrees] = useState<GitWorktreeInfo[]>([]);

  useEffect(() => {
    if (!showNewModal || !selectedModalAgent) {
      setModalWorktrees([]);
      return;
    }
    const probe = customWorkDir.trim() || selectedModalAgent.allowed_roots?.[0] || '';
    if (!probe) {
      setModalWorktrees([]);
      return;
    }
    let cancelled = false;
    apiFetch<GitWorktreeListResult>(
      `/api/v1/agents/${encodeURIComponent(selectedModalAgent.id)}/git/worktrees?work_dir=${encodeURIComponent(probe)}`
    )
      .then((res) => {
        if (!cancelled) {
          setModalWorktrees(res.is_git_repo && Array.isArray(res.worktrees) ? res.worktrees : []);
        }
      })
      .catch(() => {
        if (!cancelled) setModalWorktrees([]);
      });
    return () => {
      cancelled = true;
    };
  }, [showNewModal, selectedModalAgent?.id, customWorkDir]);

  const modalRecentDirs = useMemo<WorkDirSuggestion[]>(() => {
    const out: WorkDirSuggestion[] = [];
    const seen = new Set<string>();
    const add = (rawPath: string | undefined, label: string | undefined, kind: 'project' | 'recent') => {
      const p = (rawPath || '').trim().replace(/\/+$/, '');
      if (!p || !p.startsWith('/') || seen.has(p)) return;
      seen.add(p);
      out.push({ path: p, label, kind });
    };

    for (const tab of tabs) {
      if (selectedModalAgent && tab.agentId && tab.agentId !== selectedModalAgent.id) continue;
      add(tab.workDir, undefined, 'recent');
    }
    for (const ws of workspaces) {
      if (selectedModalAgent && ws.agent_id && ws.agent_id !== selectedModalAgent.id) continue;
      add(ws.worktree_path, ws.name, 'project');
    }
    return out;
  }, [tabs, workspaces, selectedModalAgent]);

  return (
    <div
      ref={containerRef}
      style={viewportHeight !== null ? { height: `${viewportHeight}px` } : undefined}
      className={`${viewportHeight !== null ? 'flex-none' : 'flex-1'} flex flex-col min-h-0 overflow-hidden bg-slate-950`}
    >
      {/* Slim Shell Session Tab Bar */}
      <div className="flex items-center gap-1.5 px-2 sm:px-3 py-1.5 bg-slate-950 border-b border-slate-800/90 shrink-0">
        <div className="flex items-center gap-1 overflow-x-auto no-scrollbar flex-1 min-w-0">
          {tabs.map((tab) => {
            const isActive = tab.id === activeTabId;
            return (
              <div
                key={tab.id}
                onClick={() => setActiveTabId(tab.id)}
                className={`group inline-flex items-center gap-1.5 pl-2.5 pr-1.5 py-1 rounded-lg border text-xs cursor-pointer transition shrink-0 max-w-[200px] sm:max-w-[240px] ${
                  isActive
                    ? 'bg-slate-900 border-indigo-500/60 text-white shadow-sm'
                    : 'bg-slate-900/40 border-slate-800/80 text-slate-400 hover:text-slate-200 hover:border-slate-700'
                }`}
              >
                <span
                  className={`w-1.5 h-1.5 rounded-full shrink-0 ${
                    tab.status === 'connected'
                      ? 'bg-emerald-400'
                      : tab.status === 'connecting' || tab.status === 'reconnecting'
                        ? 'bg-amber-400 animate-pulse'
                        : tab.status === 'detached'
                          ? 'bg-sky-400'
                          : 'bg-rose-400'
                  }`}
                />
                {tab.kind === 'workspace' ? (
                  <GitBranch className="w-3 h-3 text-indigo-400 shrink-0" />
                ) : (
                  <TerminalIcon className="w-3 h-3 text-indigo-400 shrink-0" />
                )}
                <span className="font-mono text-[11px] truncate">{tab.label}</span>
                <button
                  type="button"
                  onClick={(e) => {
                    e.stopPropagation();
                    handleCloseTab(tab.id);
                  }}
                  className="p-0.5 rounded hover:bg-slate-800 text-slate-500 hover:text-rose-300 shrink-0"
                  title="セッションを閉じる"
                >
                  <X className="w-3 h-3" />
                </button>
              </div>
            );
          })}

          {unopenedRemoteSessions.length > 0 && (
            <button
              type="button"
              onClick={() => {
                void loadRemoteSessions();
                setShowNewModal(true);
              }}
              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-emerald-600/20 hover:bg-emerald-600/35 border border-emerald-500/40 text-emerald-200 text-xs font-medium shrink-0 transition"
              title="稼働中のシェルセッションに再接続"
            >
              <Link2 className="w-3.5 h-3.5" />
              <span>再接続 ({unopenedRemoteSessions.length})</span>
            </button>
          )}

          <button
            type="button"
            onClick={() => {
              void loadRemoteSessions();
              setShowNewModal(true);
            }}
            disabled={onlineAgents.length === 0 && unopenedRemoteSessions.length === 0}
            className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-indigo-600/20 hover:bg-indigo-600/35 disabled:opacity-40 border border-indigo-500/40 text-indigo-200 text-xs font-medium shrink-0 transition"
            title="新しいシェルタブを開く"
          >
            <Plus className="w-3.5 h-3.5" />
            <span className="hidden xs:inline">New Shell</span>
          </button>
        </div>

        <button
          type="button"
          onClick={() => onFullscreenChange(!fullscreen)}
          className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-slate-900 hover:bg-slate-800 border border-slate-800 text-slate-300 text-xs shrink-0"
          title={fullscreen ? 'ヘッダーを表示' : '全画面モード (ヘッダーを隠す)'}
        >
          {fullscreen ? <Minimize2 className="w-3.5 h-3.5" /> : <Maximize2 className="w-3.5 h-3.5" />}
          <span className="hidden sm:inline">{fullscreen ? '通常表示' : '最大化'}</span>
        </button>
      </div>

      {/* Live Terminal Stack (inactive tabs stay mounted to preserve running processes) */}
      <div
        className={`flex-1 flex flex-col min-h-0 overflow-hidden ${
          softKeyboardOpen ? 'p-0 sm:p-2' : 'p-1 sm:p-2'
        }`}
      >
        {tabs.length > 0 ? (
          tabs.map((tab) => {
            const isActive = tab.id === activeTabId;
            return (
              <div
                key={tab.id}
                className={isActive ? 'flex-1 flex flex-col min-h-0' : 'hidden'}
              >
                <TerminalPane
                  workspaceId={tab.kind === 'workspace' ? tab.workspaceId : undefined}
                  agentId={tab.kind === 'agent' ? tab.agentId : undefined}
                  workDir={tab.workDir}
                  terminalId={tab.terminalId}
                  persist
                  syncGeneration={syncGeneration}
                  title={tab.label}
                  subtitle={tab.subtitle}
                  active={visible && isActive}
                  softKeyboardOpen={softKeyboardOpen}
                  onStatusChange={(st) => handleStatusChange(tab.id, st)}
                  onTerminalIdChange={(tid) => handleTerminalIdChange(tab.id, tid)}
                />
              </div>
            );
          })
        ) : (
          <div className="flex-1 flex items-center justify-center p-6">
            <div className="max-w-md w-full text-center space-y-4 p-6 rounded-2xl bg-slate-900/60 border border-slate-800">
              <div className="w-12 h-12 mx-auto rounded-2xl bg-indigo-600/20 border border-indigo-500/40 flex items-center justify-center text-indigo-400">
                <TerminalIcon className="w-6 h-6" />
              </div>
              {onlineAgents.length === 0 ? (
                <>
                  <div className="space-y-1">
                    <h2 className="text-base font-semibold text-white">オンラインのエージェントがありません</h2>
                    <p className="text-xs text-slate-400 leading-relaxed">
                      シェルを開くには、少なくとも1台の mTLS エージェントを接続してください。接続後、スマホからでも SSH
                      アプリのように対話シェルを操作できます。
                    </p>
                  </div>
                  <button
                    type="button"
                    onClick={onNavigateAgents}
                    className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium"
                  >
                    <Cpu className="w-4 h-4" /> Agents を設定する
                  </button>
                </>
              ) : (
                <>
                  <div className="space-y-1">
                    <h2 className="text-base font-semibold text-white">インタラクティブ Shell</h2>
                    <p className="text-xs text-slate-400 leading-relaxed">
                      オンラインのエージェントへ PTY シェルで直接接続します。ESC / TAB / CTRL / ALT /
                      ^C / 矢印キーなどのスマホ向け拡張キーバーに対応しています。
                    </p>
                  </div>
                  {unopenedRemoteSessions.length > 0 && (
                    <div className="space-y-2 text-left pt-1">
                      <div className="text-[11px] font-semibold text-emerald-300 flex items-center gap-1.5">
                        <Link2 className="w-3.5 h-3.5" />
                        稼働中のセッションに再接続 ({unopenedRemoteSessions.length})
                      </div>
                      <div className="space-y-1.5 max-h-48 overflow-y-auto">
                        {unopenedRemoteSessions.map((s) => (
                          <div
                            key={s.terminal_id}
                            className="flex items-center justify-between gap-2 px-3 py-2 rounded-xl bg-slate-950/80 border border-slate-800"
                          >
                            <div className="min-w-0">
                              <div className="text-xs font-mono text-slate-100 truncate">
                                {s.label || s.workspace_name || s.agent_name || 'Shell'}
                              </div>
                              <div className="text-[10px] text-slate-400 truncate">
                                {s.work_dir || s.agent_name || s.agent_id} •{' '}
                                {s.attached ? '別の画面で接続中' : '切断中（再接続可）'}
                              </div>
                            </div>
                            <div className="flex items-center gap-1 shrink-0">
                              <button
                                type="button"
                                onClick={() => handleAttachRemoteSession(s)}
                                className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-[11px] font-medium"
                              >
                                <RotateCw className="w-3 h-3" /> 再接続
                              </button>
                              <button
                                type="button"
                                onClick={() => handleTerminateRemoteSession(s.terminal_id)}
                                className="p-1.5 rounded-lg bg-slate-800 hover:bg-rose-600/30 text-slate-400 hover:text-rose-300"
                                title="このセッションを終了"
                              >
                                <Trash2 className="w-3.5 h-3.5" />
                              </button>
                            </div>
                          </div>
                        ))}
                      </div>
                    </div>
                  )}
                  <div className="flex flex-wrap items-center justify-center gap-2">
                    {onlineAgents.slice(0, 3).map((ag) => (
                      <button
                        key={ag.id}
                        type="button"
                        onClick={() => openAgentTab(ag.id)}
                        className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium"
                      >
                        <TerminalIcon className="w-3.5 h-3.5" /> {ag.name} に接続
                      </button>
                    ))}
                    <button
                      type="button"
                      onClick={() => setShowNewModal(true)}
                      className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl bg-slate-800 hover:bg-slate-700 border border-slate-700 text-slate-200 text-xs"
                    >
                      <Plus className="w-3.5 h-3.5" /> 接続先を選択...
                    </button>
                  </div>
                </>
              )}
            </div>
          </div>
        )}
      </div>

      {/* New Shell Session Modal */}
      {showNewModal && (
        <div
          className="fixed inset-0 z-50 bg-black/75 backdrop-blur-sm flex items-start sm:items-center justify-center pt-14 sm:pt-4 px-3 sm:px-4"
          onClick={() => setShowNewModal(false)}
        >
          <form
            onSubmit={handleCreateSession}
            onClick={(e) => e.stopPropagation()}
            className="w-full sm:max-w-md bg-slate-900 border border-slate-700 rounded-2xl p-5 space-y-4 shadow-2xl"
          >
            <div className="flex items-center justify-between">
              <div className="flex items-center gap-2">
                <TerminalIcon className="w-4 h-4 text-indigo-400" />
                <h3 className="text-sm font-semibold text-white">シェルセッション</h3>
              </div>
              <button
                type="button"
                onClick={() => setShowNewModal(false)}
                className="p-1 rounded-lg text-slate-400 hover:text-white hover:bg-slate-800"
              >
                <X className="w-4 h-4" />
              </button>
            </div>

            {unopenedRemoteSessions.length > 0 && (
              <div className="space-y-2 pb-3 border-b border-slate-800">
                <div className="flex items-center justify-between">
                  <span className="text-xs font-medium text-emerald-300 flex items-center gap-1.5">
                    <Link2 className="w-3.5 h-3.5" />
                    稼働中のセッションに再接続 ({unopenedRemoteSessions.length})
                  </span>
                </div>
                <div className="space-y-1.5 max-h-44 overflow-y-auto">
                  {unopenedRemoteSessions.map((s) => (
                    <div
                      key={s.terminal_id}
                      className="flex items-center justify-between gap-2 px-3 py-2 rounded-xl bg-slate-950 border border-slate-800"
                    >
                      <div className="min-w-0">
                        <div className="text-xs font-mono text-slate-100 truncate">
                          {s.label || s.workspace_name || s.agent_name || 'Shell'}
                        </div>
                        <div className="text-[10px] text-slate-400 truncate">
                          {s.work_dir || s.agent_name || s.agent_id} •{' '}
                          {s.attached ? '別の画面で接続中' : '切断中（再接続可）'}
                        </div>
                      </div>
                      <div className="flex items-center gap-1 shrink-0">
                        <button
                          type="button"
                          onClick={() => handleAttachRemoteSession(s)}
                          className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-[11px] font-medium"
                        >
                          <RotateCw className="w-3 h-3" /> 再接続
                        </button>
                        <button
                          type="button"
                          onClick={() => handleTerminateRemoteSession(s.terminal_id)}
                          className="p-1.5 rounded-lg bg-slate-800 hover:bg-rose-600/30 text-slate-400 hover:text-rose-300"
                          title="このセッションを終了"
                        >
                          <Trash2 className="w-3.5 h-3.5" />
                        </button>
                      </div>
                    </div>
                  ))}
                </div>
              </div>
            )}

            <div className="space-y-3">
              <div>
                <label className="block text-xs text-slate-400 mb-1">接続先エージェント</label>
                <select
                  required
                  value={selectedAgentId || onlineAgents[0]?.id || ''}
                  onChange={(e) => {
                    setSelectedAgentId(e.target.value);
                    setCustomWorkDir('');
                  }}
                  className="w-full bg-slate-950 border border-slate-700 rounded-xl px-3 py-2 text-sm text-slate-100 focus:outline-none focus:border-indigo-500"
                >
                  {onlineAgents.map((a) => (
                    <option key={a.id} value={a.id}>
                      {a.name} ({a.hostname} • {a.os}/{a.arch})
                    </option>
                  ))}
                </select>
              </div>

              <div>
                <label className="block text-xs text-slate-400 mb-1">
                  作業ディレクトリ (任意・空欄でデフォルト)
                </label>
                <WorkDirAutocomplete
                  value={customWorkDir}
                  onChange={setCustomWorkDir}
                  agent={selectedModalAgent}
                  recentDirs={modalRecentDirs}
                  placeholder={selectedModalAgent?.allowed_roots?.[0] || 'エージェント既定ディレクトリ'}
                  size="md"
                />
              </div>

              {modalWorktrees.length > 0 && (
                <div className="space-y-1.5" data-testid="shell-modal-worktrees">
                  <div className="text-[11px] text-slate-400 flex items-center gap-1">
                    <GitBranch className="w-3 h-3 text-indigo-400" />
                    検出された Git Worktree ({modalWorktrees.length})
                  </div>
                  <div className="flex flex-wrap gap-1.5">
                    {modalWorktrees.map((wt) => {
                      const active = customWorkDir.trim() === wt.path;
                      return (
                        <button
                          key={wt.path}
                          type="button"
                          onClick={() => setCustomWorkDir(wt.path)}
                          title={wt.path}
                          className={`inline-flex items-center gap-1 px-2 py-1 rounded-lg border text-[11px] font-mono transition ${
                            active
                              ? 'bg-indigo-600/25 border-indigo-500 text-indigo-100'
                              : 'bg-slate-950 border-slate-800 text-slate-300 hover:border-indigo-500/60'
                          }`}
                        >
                          <GitBranch className="w-3 h-3 text-indigo-400 shrink-0" />
                          <span>{wt.branch || '(detached)'}</span>
                          {wt.is_main && <span className="text-[9px] text-slate-500">main</span>}
                        </button>
                      );
                    })}
                  </div>
                </div>
              )}
            </div>

            <div className="flex justify-end gap-2 pt-1">
              <button
                type="button"
                onClick={() => setShowNewModal(false)}
                className="px-3.5 py-2 rounded-xl text-xs text-slate-400 hover:text-white"
              >
                キャンセル
              </button>
              <button
                type="submit"
                className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium"
              >
                <TerminalIcon className="w-3.5 h-3.5" /> シェルを開く
              </button>
            </div>
          </form>
        </div>
      )}
    </div>
  );
}
