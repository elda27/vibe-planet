import { useCallback, useEffect, useRef, useState } from 'react';
import {
  Command,
  Cpu,
  FolderKanban,
  LogOut,
  MessageSquare,
  PanelLeft,
  Settings,
  ShieldCheck,
  Terminal,
} from 'lucide-react';
import {
  Agent,
  AgentRelease,
  AgentSession,
  AuthConfig,
  KanbanWorkspace,
  LiveEvent,
  LocalHistoryListResponse,
  LocalHistorySession,
  Project,
  Task,
  User,
  Workspace,
  apiFetch,
  onUnauthorized,
  wsBaseURL,
} from './api/client';
import { CommandPalette } from './components/CommandPalette';
import { AgentsPage } from './pages/AgentsPage';
import { ChatPage, ChatSelection } from './pages/ChatPage';
import { KanbanPage } from './pages/KanbanPage';
import { LoginPage } from './pages/LoginPage';
import { SettingsPage, SettingsTab, VALID_SETTINGS_TABS } from './pages/SettingsPage';
import { ShellLaunchRequest, ShellPage } from './pages/ShellPage';
import { ScrollDirection, ScrollDirectionTracker } from './utils/scrollDirection';

type View = 'chat' | 'shell' | 'kanban' | 'agents' | 'settings';

interface RouteState {
  view: View;
  chatSelection: ChatSelection;
  settingsTab?: SettingsTab;
}

const VALID_VIEWS = new Set<View>(['chat', 'shell', 'kanban', 'agents', 'settings']);

function parseRouteHash(hash: string): RouteState {
  const cleaned = (hash || '').replace(/^#\/?/, '');
  if (!cleaned) return { view: 'chat', chatSelection: null };
  const parts = cleaned.split('/');
  const rawFirst = parts[0];

  // Backward compatibility for legacy #automation and #security links
  if (rawFirst === 'automation') {
    return { view: 'settings', chatSelection: null, settingsTab: 'mcp' };
  }
  if (rawFirst === 'security') {
    return { view: 'settings', chatSelection: null, settingsTab: 'security' };
  }

  const first = rawFirst as View;
  if (!VALID_VIEWS.has(first)) {
    return { view: 'chat', chatSelection: null };
  }
  if (first === 'chat') {
    if (parts[1] === 's' && parts[2]) {
      return { view: 'chat', chatSelection: { source: 'managed', id: decodeURIComponent(parts[2]) } };
    }
    if (parts[1] === 'l' && parts[2] && parts[3]) {
      return {
        view: 'chat',
        chatSelection: {
          source: 'local',
          agentId: decodeURIComponent(parts[2]),
          id: decodeURIComponent(parts.slice(3).join('/')),
        },
      };
    }
    return { view: 'chat', chatSelection: null };
  }
  if (first === 'settings') {
    const sub = parts[1] as SettingsTab;
    return {
      view: 'settings',
      chatSelection: null,
      settingsTab: VALID_SETTINGS_TABS.has(sub) ? sub : 'account',
    };
  }
  return { view: first, chatSelection: null };
}

function buildRouteHash(view: View, sel: ChatSelection, settingsTab?: SettingsTab): string {
  if (view === 'chat') {
    if (sel?.source === 'managed') {
      return `#chat/s/${encodeURIComponent(sel.id)}`;
    }
    if (sel?.source === 'local') {
      return `#chat/l/${encodeURIComponent(sel.agentId)}/${encodeURIComponent(sel.id)}`;
    }
    return '#chat';
  }
  if (view === 'settings') {
    return settingsTab && settingsTab !== 'account' ? `#settings/${settingsTab}` : '#settings';
  }
  return `#${view}`;
}

export function App() {
  const initialRoute = parseRouteHash(typeof window !== 'undefined' ? window.location.hash : '');

  const [authConfig, setAuthConfig] = useState<AuthConfig | null>(null);
  const [user, setUser] = useState<User | null>(null);
  const [hasPassword, setHasPassword] = useState(true);
  const [loginNotice, setLoginNotice] = useState('');
  const [loading, setLoading] = useState(true);
  const [view, setView] = useState<View>(initialRoute.view);
  const [chatSelection, setChatSelection] = useState<ChatSelection>(initialRoute.chatSelection);
  const [settingsTab, setSettingsTab] = useState<SettingsTab>(initialRoute.settingsTab || 'account');
  const [historyDrawerOpen, setHistoryDrawerOpen] = useState(false);
  const [appBarVisible, setAppBarVisible] = useState(true);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [shellMounted, setShellMounted] = useState(initialRoute.view === 'shell');
  const [shellFullscreen, setShellFullscreen] = useState(false);
  const [shellLaunchRequest, setShellLaunchRequest] = useState<ShellLaunchRequest | null>(null);

  const [projects, setProjects] = useState<Project[]>([]);
  const [agents, setAgents] = useState<Agent[]>([]);
  const [agentReleases, setAgentReleases] = useState<AgentRelease[]>([]);
  const [serverVersion, setServerVersion] = useState('');
  const [workspaces, setWorkspaces] = useState<Workspace[]>([]);
  const [kanbanWorkspaces, setKanbanWorkspaces] = useState<KanbanWorkspace[]>([]);
  const [tasks, setTasks] = useState<Task[]>([]);
  const [sessions, setSessions] = useState<AgentSession[]>([]);
  const [localSessions, setLocalSessions] = useState<LocalHistorySession[]>([]);
  const [localLoading, setLocalLoading] = useState(false);
  const [localErrors, setLocalErrors] = useState<string[]>([]);

  const [selectedProjectId, setSelectedProjectId] = useState('');
  const [selectedTask, setSelectedTask] = useState<Task | null>(null);
  const [liveEvents, setLiveEvents] = useState<LiveEvent[]>([]);
  const [wsConnected, setWsConnected] = useState(true);
  const [syncGeneration, setSyncGeneration] = useState(0);
  const appBarVisibleRef = useRef(true);
  const appBarTransitionUntilRef = useRef(0);
  const eventSeqRef = useRef(0);
  const sessionsReqSeqRef = useRef(0);
  const localInFlightRef = useRef(false);

  const setAppBarVisibleImmediate = useCallback((visible: boolean) => {
    appBarVisibleRef.current = visible;
    appBarTransitionUntilRef.current = 0;
    setAppBarVisible(visible);
  }, []);

  const applyScrollDirection = useCallback((dir: ScrollDirection) => {
    const nextVisible = dir !== 'down';
    if (nextVisible === appBarVisibleRef.current) {
      return;
    }
    const now = performance.now();
    // Ignore rapid reversals during the AppBar CSS transition window so container
    // height changes / scroll clamping cannot trigger an oscillation feedback loop.
    // Reaching the top ('top') is always allowed through because hiding requires enough
    // scroll overflow that clamping can never land inside the top zone.
    if (dir !== 'top' && now < appBarTransitionUntilRef.current) {
      return;
    }
    appBarVisibleRef.current = nextVisible;
    appBarTransitionUntilRef.current = now + 350;
    setAppBarVisible(nextVisible);
  }, []);

  // Push browser history entries so mobile/browser Back button returns to previous view/conversation
  const navigateTo = useCallback(
    (nextView: View, nextSelection: ChatSelection = null, replace = false, nextSettingsTab?: SettingsTab) => {
      const resolvedTab = nextView === 'settings' ? nextSettingsTab || settingsTab : undefined;
      const nextHash = buildRouteHash(nextView, nextSelection, resolvedTab);
      if (nextView === 'shell') {
        setShellMounted(true);
      }
      setView(nextView);
      setChatSelection(nextSelection);
      if (resolvedTab) {
        setSettingsTab(resolvedTab);
      }
      setAppBarVisibleImmediate(true);
      if (typeof window !== 'undefined') {
        const state: RouteState = { view: nextView, chatSelection: nextSelection, settingsTab: resolvedTab };
        if (replace || window.location.hash === nextHash) {
          window.history.replaceState(state, '', nextHash);
        } else {
          window.history.pushState(state, '', nextHash);
        }
      }
    },
    [settingsTab, setAppBarVisibleImmediate]
  );

  useEffect(() => {
    if (typeof window === 'undefined') return;
    // Ensure initial history state is populated
    const cur = parseRouteHash(window.location.hash);
    window.history.replaceState(cur, '', buildRouteHash(cur.view, cur.chatSelection, cur.settingsTab));

    const onPopState = (e: PopStateEvent) => {
      const st = (e.state as RouteState | null) || parseRouteHash(window.location.hash);
      const nextView = st.view || 'chat';
      if (nextView === 'shell') {
        setShellMounted(true);
      }
      setView(nextView);
      setChatSelection(st.chatSelection ?? null);
      if (st.settingsTab) {
        setSettingsTab(st.settingsTab);
      }
      setHistoryDrawerOpen(false);
      setAppBarVisibleImmediate(true);
    };
    window.addEventListener('popstate', onPopState);
    return () => window.removeEventListener('popstate', onPopState);
  }, [setAppBarVisibleImmediate]);

  // Auto-hide App Bar on scroll down / reveal on scroll up for non-chat/shell pages (window scroll)
  useEffect(() => {
    if (view === 'chat' || view === 'shell') return;
    const tracker = new ScrollDirectionTracker({ minScrollableDistance: 80 });
    const readMetrics = () => ({
      scrollTop: window.scrollY,
      scrollHeight: document.documentElement.scrollHeight,
      clientHeight: window.innerHeight,
    });
    tracker.sync(readMetrics());
    const onScroll = () => {
      const dir = tracker.update(readMetrics());
      if (dir) {
        applyScrollDirection(dir);
      }
    };
    window.addEventListener('scroll', onScroll, { passive: true });
    return () => window.removeEventListener('scroll', onScroll);
  }, [view, applyScrollDirection]);

  const handleChatScrollDirection = useCallback(
    (dir: ScrollDirection) => {
      applyScrollDirection(dir);
    },
    [applyScrollDirection]
  );

  const loadSessionsOnly = useCallback(async () => {
    const reqSeq = ++sessionsReqSeqRef.current;
    try {
      const s = await apiFetch<{ sessions: AgentSession[] }>('/api/v1/sessions');
      if (reqSeq === sessionsReqSeqRef.current) {
        setSessions(s.sessions || []);
      }
    } catch {
      // ignore if logged out or offline
    }
  }, []);

  const loadData = useCallback(async () => {
    const reqSeq = ++sessionsReqSeqRef.current;
    try {
      const [p, a, w, t, s, kw] = await Promise.all([
        apiFetch<{ projects: Project[] }>('/api/v1/projects'),
        apiFetch<{ agents: Agent[]; releases?: AgentRelease[]; server_version?: string }>('/api/v1/agents'),
        apiFetch<{ workspaces: Workspace[] }>('/api/v1/workspaces'),
        apiFetch<{ tasks: Task[] }>('/api/v1/tasks'),
        apiFetch<{ sessions: AgentSession[] }>('/api/v1/sessions'),
        apiFetch<{ workspaces: KanbanWorkspace[] }>('/api/v1/kanban/workspaces').catch(() => ({ workspaces: [] })),
      ]);
      setProjects(p.projects || []);
      setAgents(a.agents || []);
      setAgentReleases(a.releases || []);
      if (a.server_version) {
        setServerVersion(a.server_version);
      }
      setWorkspaces(w.workspaces || []);
      setKanbanWorkspaces(kw.workspaces || []);
      const nextTasks = t.tasks || [];
      setTasks(nextTasks);
      setSelectedTask((cur) => (cur ? nextTasks.find((item) => item.id === cur.id) || cur : null));
      if (reqSeq === sessionsReqSeqRef.current) {
        setSessions(s.sessions || []);
      }
    } catch {
      // ignore if logged out
    }
  }, []);

  const loadLocalHistory = useCallback(async (silent = false) => {
    if (localInFlightRef.current) return;
    localInFlightRef.current = true;
    if (!silent) {
      setLocalLoading(true);
    }
    try {
      const res = await apiFetch<LocalHistoryListResponse>('/api/v1/local-history?limit=80');
      setLocalSessions(res.sessions || []);
      setLocalErrors(res.errors || []);
    } catch {
      // ignore if offline or logged out
    } finally {
      localInFlightRef.current = false;
      if (!silent) {
        setLocalLoading(false);
      }
    }
  }, []);

  useEffect(() => {
    return onUnauthorized(() => {
      setUser((prev) => {
        if (prev) {
          setLoginNotice('セッションの有効期限が切れました。再度ログインしてください。');
        }
        return null;
      });
    });
  }, []);

  const refreshAuthConfig = useCallback(async () => {
    try {
      const cfg = await apiFetch<AuthConfig>('/api/v1/auth/config');
      setAuthConfig(cfg);
    } catch {
      // ignore
    }
  }, []);

  useEffect(() => {
    Promise.all([
      apiFetch<AuthConfig>('/api/v1/auth/config'),
      apiFetch<{ user: User; has_password?: boolean }>('/api/v1/auth/me').catch(() => null),
    ])
      .then(([cfg, me]) => {
        setAuthConfig(cfg);
        if (me?.user) {
          setUser(me.user);
          if (typeof me.has_password === 'boolean') {
            setHasPassword(me.has_password);
          }
        }
      })
      .finally(() => setLoading(false));
  }, []);

  useEffect(() => {
    if (!user) return;
    loadData();
    loadLocalHistory();

    let disposed = false;
    let ws: WebSocket | null = null;
    let reconnectTimer: number | null = null;
    let backoffMs = 1000;
    let hasOpenedOnce = false;

    let dataSyncTimer: number | null = null;
    let sessionsSyncTimer: number | null = null;
    let localSyncTimer: number | null = null;

    const scheduleDataSync = () => {
      if (dataSyncTimer !== null) return;
      dataSyncTimer = window.setTimeout(() => {
        dataSyncTimer = null;
        if (!disposed) loadData();
      }, 250);
    };

    const scheduleSessionsSync = () => {
      if (sessionsSyncTimer !== null) return;
      sessionsSyncTimer = window.setTimeout(() => {
        sessionsSyncTimer = null;
        if (!disposed) loadSessionsOnly();
      }, 250);
    };

    const scheduleLocalSync = () => {
      if (localSyncTimer !== null) return;
      localSyncTimer = window.setTimeout(() => {
        localSyncTimer = null;
        if (!disposed) loadLocalHistory(true);
      }, 450);
    };

    const connect = () => {
      if (disposed) return;
      if (reconnectTimer !== null) {
        window.clearTimeout(reconnectTimer);
        reconnectTimer = null;
      }
      const sock = new WebSocket(`${wsBaseURL()}/api/v1/ws/events`);
      ws = sock;

      sock.onopen = () => {
        if (disposed || ws !== sock) return;
        setWsConnected(true);
        backoffMs = 1000;
        if (hasOpenedOnce) {
          // Resync everything missed while disconnected without reloading the UI
          loadData();
          loadLocalHistory(true);
          setSyncGeneration((n) => n + 1);
        }
        hasOpenedOnce = true;
      };

      sock.onmessage = (ev) => {
        if (disposed) return;
        try {
          const msg = JSON.parse(ev.data);
          const stamped: LiveEvent = {
            seq: ++eventSeqRef.current,
            type: msg.type,
            payload: msg.payload,
          };
          setLiveEvents((prev) => [...prev.slice(-299), stamped]);

          if (msg.type === 'session.created' && msg.payload?.id) {
            // Invalidate any earlier in-flight GET /api/v1/sessions so it cannot revert fresher WS state
            sessionsReqSeqRef.current += 1;
            const created = msg.payload as AgentSession;
            setSessions((prev) => {
              const idx = prev.findIndex((s) => s.id === created.id);
              if (idx >= 0) {
                const next = [...prev];
                next[idx] = { ...next[idx], ...created };
                return next;
              }
              return [created, ...prev];
            });
            scheduleSessionsSync();
          } else if (msg.type === 'session.updated' && msg.payload?.id) {
            sessionsReqSeqRef.current += 1;
            const updated = msg.payload as AgentSession;
            setSessions((prev) => {
              const idx = prev.findIndex((s) => s.id === updated.id);
              if (idx >= 0) {
                const next = [...prev];
                next[idx] = { ...next[idx], ...updated };
                return next;
              }
              return [updated, ...prev];
            });
            scheduleSessionsSync();
            scheduleLocalSync();
          } else if (msg.type === 'session.status' && msg.payload?.session_id) {
            sessionsReqSeqRef.current += 1;
            const sid = String(msg.payload.session_id);
            const nextStatus = String(msg.payload.status || '');
            const nowISO = new Date().toISOString();
            if (nextStatus) {
              setSessions((prev) =>
                prev.map((s) =>
                  s.id === sid ? { ...s, status: nextStatus, updated_at: nowISO } : s
                )
              );
            }
            scheduleSessionsSync();
            if (
              nextStatus === 'completed' ||
              nextStatus === 'failed' ||
              nextStatus === 'cancelled'
            ) {
              scheduleLocalSync();
            }
          } else if (
            msg.type === 'agent.status' ||
            msg.type === 'agent.enrolled' ||
            msg.type === 'agent.updated' ||
            msg.type === 'agent.updating'
          ) {
            if (msg.payload?.agent_id && msg.payload?.status) {
              setAgents((prev) =>
                prev.map((a) =>
                  a.id === msg.payload.agent_id
                    ? {
                        ...a,
                        status: msg.payload.status,
                        version: typeof msg.payload.version === 'string' && msg.payload.version ? msg.payload.version : a.version,
                        binary_sha256:
                          typeof msg.payload.binary_sha256 === 'string' && msg.payload.binary_sha256
                            ? msg.payload.binary_sha256
                            : a.binary_sha256,
                        providers: Array.isArray(msg.payload.providers) ? msg.payload.providers : a.providers,
                      }
                    : a
                )
              );
            }
            scheduleDataSync();
            scheduleLocalSync();
          } else if (
            msg.type === 'task.created' ||
            msg.type === 'task.updated' ||
            msg.type === 'task.deleted' ||
            msg.type === 'workspace.created' ||
            msg.type === 'projects.synced' ||
            msg.type === 'kanban_workspace.created' ||
            msg.type === 'kanban_workspace.updated' ||
            msg.type === 'kanban_workspace.deleted'
          ) {
            if (msg.type === 'task.updated' && msg.payload?.id) {
              const updatedTask = msg.payload as Task;
              setTasks((prev) => prev.map((t) => (t.id === updatedTask.id ? updatedTask : t)));
              setSelectedTask((cur) => (cur?.id === updatedTask.id ? updatedTask : cur));
            }
            scheduleDataSync();
          }
        } catch {
          // ignore
        }
      };

      sock.onerror = () => {
        try {
          sock.close();
        } catch {
          // ignore
        }
      };

      sock.onclose = () => {
        if (disposed || ws !== sock) return;
        setWsConnected(false);
        const delay = backoffMs;
        backoffMs = Math.min(backoffMs * 2, 15000);
        reconnectTimer = window.setTimeout(connect, delay);
      };
    };

    const handleResumeSync = () => {
      if (disposed || document.visibilityState === 'hidden') return;
      if (!ws || (ws.readyState !== WebSocket.OPEN && ws.readyState !== WebSocket.CONNECTING)) {
        backoffMs = 1000;
        connect();
      }
      loadSessionsOnly();
      loadLocalHistory(true);
      setSyncGeneration((n) => n + 1);
    };

    connect();
    document.addEventListener('visibilitychange', handleResumeSync);
    window.addEventListener('online', handleResumeSync);
    window.addEventListener('focus', handleResumeSync);

    return () => {
      disposed = true;
      document.removeEventListener('visibilitychange', handleResumeSync);
      window.removeEventListener('online', handleResumeSync);
      window.removeEventListener('focus', handleResumeSync);
      if (reconnectTimer !== null) window.clearTimeout(reconnectTimer);
      if (dataSyncTimer !== null) window.clearTimeout(dataSyncTimer);
      if (sessionsSyncTimer !== null) window.clearTimeout(sessionsSyncTimer);
      if (localSyncTimer !== null) window.clearTimeout(localSyncTimer);
      if (ws) {
        ws.onclose = null;
        ws.onerror = null;
        ws.onmessage = null;
        ws.close();
      }
    };
  }, [user, loadData, loadSessionsOnly, loadLocalHistory]);

  // Silently refresh conversation status & local CLI history when history drawer opens
  useEffect(() => {
    if (!user || !historyDrawerOpen) return;
    loadSessionsOnly();
    loadLocalHistory(true);
  }, [user, historyDrawerOpen, loadSessionsOnly, loadLocalHistory]);

  // Lightweight background sync so local CLI conversations & fallback WS disconnects stay live without reloading the UI
  useEffect(() => {
    if (!user) return;
    const intervalMs = !wsConnected ? 4000 : historyDrawerOpen ? 5000 : view === 'chat' ? 15000 : 30000;
    const timer = window.setInterval(() => {
      if (document.visibilityState === 'hidden') return;
      loadSessionsOnly();
      if (view === 'chat' || historyDrawerOpen) {
        loadLocalHistory(true);
      }
      if (!wsConnected) {
        setSyncGeneration((n) => n + 1);
      }
    }, intervalMs);
    return () => window.clearInterval(timer);
  }, [user, wsConnected, historyDrawerOpen, view, loadSessionsOnly, loadLocalHistory]);

  // Global Cmd/Ctrl+K shortcut (preserve Ctrl+K inside xterm terminals for shell kill-to-end-of-line)
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        const activeEl = document.activeElement as HTMLElement | null;
        if (e.ctrlKey && !e.metaKey && activeEl?.closest('.xterm')) {
          return;
        }
        e.preventDefault();
        setPaletteOpen((v) => !v);
      } else if (e.key === 'Escape') {
        setPaletteOpen(false);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  const openShellForAgent = useCallback(
    (agent: Agent) => {
      setShellMounted(true);
      setShellLaunchRequest({
        kind: 'agent',
        agentId: agent.id,
        label: agent.name,
        nonce: Date.now(),
      });
      navigateTo('shell', null);
    },
    [navigateTo]
  );

  const handleLogout = async () => {
    await apiFetch('/api/v1/auth/logout', { method: 'POST' }).catch(() => {});
    setUser(null);
    setSelectedTask(null);
    setChatSelection(null);
    setShellMounted(false);
    setShellFullscreen(false);
  };

  if (loading || !authConfig) {
    return (
      <div className="min-h-[100dvh] flex items-center justify-center bg-slate-950 text-slate-400 text-sm">
        Loading Vibe Planet...
      </div>
    );
  }

  if (!user) {
    return (
      <LoginPage
        authConfig={authConfig}
        initialError={loginNotice}
        onAuthenticated={(u) => {
          setLoginNotice('');
          setUser(u);
          apiFetch<{ has_password?: boolean }>('/api/v1/auth/me')
            .then((me) => {
              if (typeof me?.has_password === 'boolean') {
                setHasPassword(me.has_password);
              }
            })
            .catch(() => {});
        }}
      />
    );
  }

  const onlineAgentsCount = agents.filter((a) => a.status === 'online').length;
  const updatableAgentsCount = agents.filter((a) => a.status === 'online' && a.update_available).length;
  const runningSessionsCount = sessions.filter(
    (s) => s.status === 'running' || s.status === 'waiting_permission'
  ).length;
  const totalConversations = sessions.length + localSessions.length;

  const isFixedViewportView = view === 'chat' || view === 'shell';
  const showAppBar = (appBarVisible || historyDrawerOpen) && !(view === 'shell' && shellFullscreen);

  return (
    <div
      className={`${
        isFixedViewportView ? 'h-[100dvh] overflow-hidden' : 'min-h-[100dvh] overflow-x-clip'
      } flex flex-col bg-slate-950 text-slate-100`}
    >
      {/* Top App Bar (auto-hides on scroll down, reappears on scroll up, includes Conversation History trigger!) */}
      <header
        className={`sticky top-0 z-30 bg-slate-950/92 backdrop-blur-md border-slate-800/90 px-2.5 sm:px-4 flex items-center justify-between gap-2 duration-200 shrink-0 ${
          isFixedViewportView
            ? `transition-[height,opacity,transform] ${
                showAppBar
                  ? 'h-14 border-b opacity-100 translate-y-0'
                  : 'h-0 border-b-0 opacity-0 -translate-y-full overflow-hidden pointer-events-none'
              }`
            : `h-14 border-b transition-[transform,opacity] ${
                showAppBar
                  ? 'opacity-100 translate-y-0'
                  : 'opacity-0 -translate-y-full pointer-events-none'
              }`
        }`}
      >
        <div className="flex items-center gap-1.5 sm:gap-3 min-w-0 flex-1">
          {/* Conversation History Drawer Toggle right inside App Bar */}
          <button
            type="button"
            onClick={() => {
              if (view !== 'chat') {
                navigateTo('chat', chatSelection);
              }
              setHistoryDrawerOpen((v) => !v);
            }}
            className="relative inline-flex items-center gap-1.5 px-2 sm:px-2.5 py-1.5 rounded-lg bg-slate-900 hover:bg-slate-800 border border-slate-800 text-xs text-slate-200 transition shrink-0"
            title="会話履歴を開く"
          >
            <PanelLeft className="w-4 h-4 text-indigo-400" />
            <span className="hidden xs:inline sm:inline">履歴</span>
            <span className="w-[3em] text-center text-[10px] rounded-full bg-slate-800 text-slate-300 font-mono">
              {totalConversations}
            </span>
            {runningSessionsCount > 0 && (
              <span className="absolute right-0.5 top-0.5 w-1.5 h-1.5 rounded-full bg-indigo-400" />
            )}
          </button>

          <button
            type="button"
            onClick={() => navigateTo('chat', null)}
            className="flex items-center gap-1.5 font-bold text-white tracking-tight shrink-0"
            title="Vibe Planet Home"
          >
            <div className="w-7 h-7 rounded-lg bg-indigo-600/25 border border-indigo-500/40 flex items-center justify-center text-indigo-400">
              <ShieldCheck className="w-4 h-4" />
            </div>
            <span className="hidden md:inline text-sm">Vibe Planet</span>
          </button>

          <nav className="flex items-center gap-0.5 sm:gap-1 text-xs overflow-x-auto min-w-0">
            {(
              [
                ['chat', runningSessionsCount > 0 ? `Chat (${runningSessionsCount})` : 'Chat', MessageSquare],
                ['shell', 'Shell', Terminal],
                ['kanban', 'Kanban', FolderKanban],
                ['agents', `Agents (${onlineAgentsCount}/${agents.length})`, Cpu],
              ] as const
            ).map(([id, label, Icon]) => (
              <button
                key={id}
                onClick={() => navigateTo(id, id === 'chat' ? chatSelection : null)}
                title={
                  id === 'agents' && updatableAgentsCount > 0
                    ? `${label} (${updatableAgentsCount} 件の更新あり)`
                    : label
                }
                className={`inline-flex items-center gap-1.5 px-2 sm:px-3 py-1.5 rounded-lg transition shrink-0 ${id === 'chat' ? 'lg:min-w-24' : ''} ${
                  view === id
                    ? 'bg-indigo-600 text-white font-medium'
                    : 'text-slate-400 hover:text-slate-100 hover:bg-slate-900'
                }`}
              >
                <Icon className="w-4 h-4 sm:w-3.5 sm:h-3.5" />
                <span className="hidden lg:inline">{label}</span>
                {id === 'agents' && updatableAgentsCount > 0 && (
                  <span
                    className="w-2 h-2 rounded-full bg-amber-400 animate-pulse"
                    title={`${updatableAgentsCount} 件のエージェント更新が利用可能`}
                  />
                )}
              </button>
            ))}
          </nav>
        </div>

        <div className="flex items-center gap-1.5 sm:gap-2 shrink-0">
          {!wsConnected && (
            <span
              className="inline-flex items-center gap-1.5 px-2 py-1 rounded-lg bg-amber-500/15 border border-amber-500/35 text-[11px] text-amber-200"
              title="リアルタイム接続を再確立しています（会話は自動で再同期されます）"
            >
              <span className="w-1.5 h-1.5 rounded-full bg-amber-400 animate-pulse" />
              <span className="hidden sm:inline">再接続中...</span>
            </span>
          )}
          <button
            onClick={() => setPaletteOpen(true)}
            className="inline-flex items-center gap-1.5 px-2 sm:px-2.5 py-1.5 rounded-lg bg-slate-900 border border-slate-800 text-xs text-slate-400 hover:text-slate-200"
            title="Command Palette (⌘K)"
          >
            <Command className="w-3.5 h-3.5" />
            <span className="hidden xl:inline">Command</span>
            <kbd className="hidden sm:inline text-[10px] px-1 rounded bg-slate-800">⌘K</kbd>
          </button>
          <button
            type="button"
            onClick={() => navigateTo('settings', null, false, settingsTab)}
            className={`inline-flex items-center gap-1.5 px-2 sm:px-2.5 py-1.5 rounded-lg border text-xs transition ${
              view === 'settings'
                ? 'bg-indigo-600 border-indigo-500 text-white font-medium'
                : 'bg-slate-900 hover:bg-slate-800 border-slate-800 text-slate-300 hover:text-white'
            }`}
            title="設定 (アカウント・セキュリティ・MCP・OIDC)"
          >
            <Settings className="w-3.5 h-3.5" />
            <span className="hidden sm:inline">設定</span>
          </button>
          <span className="text-xs text-slate-400 hidden xl:inline font-mono">@{user.username}</span>
          <button
            onClick={handleLogout}
            className="p-1.5 rounded-lg bg-slate-900 hover:bg-slate-800 border border-slate-800 text-slate-400 hover:text-rose-300"
            title="Sign out"
          >
            <LogOut className="w-4 h-4" />
          </button>
        </div>
      </header>

      {/* Persistent Shell View (stays mounted once opened so running PTY sessions survive tab switches) */}
      {shellMounted && (
        <main className={view === 'shell' ? 'flex-1 flex flex-col min-h-0 overflow-hidden' : 'hidden'}>
          <ShellPage
            agents={agents}
            workspaces={workspaces}
            visible={view === 'shell'}
            launchRequest={shellLaunchRequest}
            onConsumeLaunchRequest={() => setShellLaunchRequest(null)}
            fullscreen={shellFullscreen}
            onFullscreenChange={setShellFullscreen}
            onNavigateAgents={() => navigateTo('agents', null)}
          />
        </main>
      )}

      {/* Main Content */}
      {view === 'chat' ? (
        <main className="flex-1 flex flex-col min-h-0 overflow-hidden">
          <ChatPage
            projects={projects}
            agents={agents}
            workspaces={workspaces}
            tasks={tasks}
            sessions={sessions}
            localSessions={localSessions}
            localLoading={localLoading}
            localErrors={localErrors}
            selection={chatSelection}
            onSelect={(sel) => navigateTo('chat', sel)}
            sidebarOpen={historyDrawerOpen}
            onSidebarOpenChange={setHistoryDrawerOpen}
            onScrollDirection={handleChatScrollDirection}
            onGoBack={() => {
              if (typeof window !== 'undefined' && window.history.length > 1) {
                window.history.back();
              } else {
                navigateTo('chat', null);
              }
            }}
            onRefreshAll={loadData}
            onRefreshLocal={loadLocalHistory}
            onOpenTask={(t) => {
              setSelectedTask(t);
              navigateTo('kanban', null);
            }}
            onNavigateAgents={() => navigateTo('agents', null)}
            onOpenReviewSettings={() => navigateTo('settings', null, false, 'review')}
            liveEvents={liveEvents}
            wsConnected={wsConnected}
            syncGeneration={syncGeneration}
          />
        </main>
      ) : view !== 'shell' ? (
        <main className="flex-1 max-w-[1600px] w-full mx-auto p-4 md:p-6">
          {view === 'kanban' && (
            <KanbanPage
              projects={projects}
              agents={agents}
              tasks={tasks}
              workspaces={workspaces}
              kanbanWorkspaces={kanbanWorkspaces}
              onKanbanWorkspacesChange={setKanbanWorkspaces}
              selectedProjectId={selectedProjectId}
              onSelectProject={setSelectedProjectId}
              selectedTask={selectedTask}
              onSelectTask={setSelectedTask}
              onRefresh={loadData}
              liveEvents={liveEvents}
              syncGeneration={syncGeneration}
            />
          )}
          {view === 'agents' && (
            <AgentsPage
              agents={agents}
              releases={agentReleases}
              serverVersion={serverVersion || authConfig.server_version}
              authConfig={authConfig}
              onRefresh={loadData}
              onOpenShell={openShellForAgent}
            />
          )}
          {view === 'settings' && (
            <SettingsPage
              user={user}
              hasPassword={hasPassword}
              authConfig={authConfig}
              activeTab={settingsTab}
              onSelectTab={(tab) => navigateTo('settings', null, false, tab)}
              onUserUpdated={(updated, nextHasPw) => {
                setUser(updated);
                if (typeof nextHasPw === 'boolean') {
                  setHasPassword(nextHasPw);
                }
              }}
              onAuthConfigRefresh={refreshAuthConfig}
              onLoggedOut={() => setUser(null)}
            />
          )}
        </main>
      ) : null}

      <CommandPalette
        open={paletteOpen}
        onClose={() => setPaletteOpen(false)}
        onNavigate={(v) => {
          if (v.startsWith('settings:')) {
            const tab = v.slice('settings:'.length) as SettingsTab;
            navigateTo('settings', null, false, VALID_SETTINGS_TABS.has(tab) ? tab : 'account');
          } else {
            navigateTo(v as View, null);
          }
        }}
        tasks={tasks}
        onSelectTask={(t) => setSelectedTask(t)}
        sessions={sessions}
        localSessions={localSessions}
        onSelectChat={(sel) => navigateTo('chat', sel)}
      />
    </div>
  );
}

export default App;
