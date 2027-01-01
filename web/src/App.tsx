import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Command,
  Cpu,
  Download,
  FolderGit2,
  FolderKanban,
  LogOut,
  MessageSquare,
  MoreVertical,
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
  NotificationListResponse,
  NotificationRecord,
  NotificationSettingsResponse,
  Project,
  Task,
  User,
  UserNotificationSettings,
  Workspace,
  apiFetch,
  onUnauthorized,
  wsBaseURL,
} from './api/client';
import { CommandPalette } from './components/CommandPalette';
import { NotificationCenter } from './components/NotificationCenter';
import { NotificationToast } from './components/NotificationToast';
import { PwaInstallDialog } from './components/PwaInstallDialog';
import { AgentsPage } from './pages/AgentsPage';
import { ChatPage, ChatProjectLaunchRequest, ChatSelection, ChatWorkspaceLaunchRequest } from './pages/ChatPage';
import { KanbanPage } from './pages/KanbanPage';
import { LoginPage } from './pages/LoginPage';
import { ProjectsPage } from './pages/ProjectsPage';
import { SettingsPage, SettingsTab, VALID_SETTINGS_TABS } from './pages/SettingsPage';
import { ShellLaunchRequest, ShellPage } from './pages/ShellPage';
import {
  NotificationViewTarget,
  collectSessionIdsFromUnreadConversations,
  getCurrentBrowserPushSubscription,
  isAutomatedSessionNotification,
  isWebPushSupported,
  notificationMatchesTarget,
  resolveViewingNotificationTarget,
  sanitizeNotificationURL,
  showFallbackBrowserNotification,
} from './utils/notifications';
import { useIsWideLandscape } from './utils/mediaQuery';
import { usePwaInstall } from './utils/pwa';
import { ScrollDirection, ScrollDirectionTracker } from './utils/scrollDirection';
import { refreshUserModelSettings, resetUserModelSettingsCache } from './utils/models';
import { resetUserChatSettingsCache } from './utils/chatSettings';
import {
  countDefaultUserConversations,
  isAutomatedSession,
  isAutomatedSessionRole,
} from './utils/conversationOrigin';
import {
  UnreadConversationMap,
  clearUnreadForSelection,
  clearUnreadForSession,
  countUnreadAutomatedSessions,
  countUnreadConversations,
  enrichAndPruneAutomatedUnread,
  enrichAndPruneUnread,
  isActiveSessionStatus,
  isCompletionStatus,
  isSelectionViewingSession,
  markSessionUnread,
  readUnreadAutomatedSessions,
  readUnreadConversations,
  saveUnreadAutomatedSessions,
  saveUnreadConversations,
} from './utils/unreadConversations';

import {
  ChatSubView,
  RouteState,
  View,
  buildRouteHash,
  isSameRoute,
  normalizeChatSubView,
  parseRouteHash,
} from './utils/routing';
import {
  computeProjectLastUsedMap,
  readProjectUsageHistory,
  recordProjectUsage,
  sortProjectsByUsage,
  subscribeProjectUsage,
} from './utils/projectUsage';

type DeferredAfterPalettePop =
  | { type: 'openPalette' }
  | {
      type: 'navigate';
      view: View;
      chatSelection: ChatSelection;
      replace: boolean;
      chatSubView?: ChatSubView;
      settingsTab?: SettingsTab;
      workspaceId?: string;
      workspaceSessionId?: string;
      kanbanWorkspaceId?: string;
      kanbanTaskId?: string;
      kanbanSchedulesOpen?: boolean;
    };

export function App() {
  const initialRoute = parseRouteHash(typeof window !== 'undefined' ? window.location.hash : '');

  const [authConfig, setAuthConfig] = useState<AuthConfig | null>(null);
  const [user, setUser] = useState<User | null>(null);
  const [hasPassword, setHasPassword] = useState(true);
  const [loginNotice, setLoginNotice] = useState('');
  const [loading, setLoading] = useState(true);
  const [view, setView] = useState<View>(initialRoute.view);
  const [chatSelection, setChatSelection] = useState<ChatSelection>(initialRoute.chatSelection);
  const [chatSubView, setChatSubView] = useState<ChatSubView>(normalizeChatSubView(initialRoute.chatSubView));
  const [settingsTab, setSettingsTab] = useState<SettingsTab>(initialRoute.settingsTab || 'account');
  const isWideLandscape = useIsWideLandscape();
  const [historyDrawerOpen, setHistoryDrawerOpen] = useState(false);
  const [desktopHistoryOpen, setDesktopHistoryOpen] = useState(true);
  const prevHistoryOpenRef = useRef(false);
  const [appBarVisible, setAppBarVisible] = useState(true);
  const [appBarMenuOpen, setAppBarMenuOpen] = useState(false);
  const appBarMenuRef = useRef<HTMLDivElement | null>(null);
  const { canInstall: canInstallPwa, isInstalled: isPwaInstalled, promptInstall: promptPwaInstall } = usePwaInstall();
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [shellMounted, setShellMounted] = useState(initialRoute.view === 'shell');
  const [shellFullscreen, setShellFullscreen] = useState(false);
  const [shellLaunchRequest, setShellLaunchRequest] = useState<ShellLaunchRequest | null>(null);
  const [chatProjectLaunchRequest, setChatProjectLaunchRequest] = useState<ChatProjectLaunchRequest | null>(null);
  const [chatWorkspaceLaunchRequest, setChatWorkspaceLaunchRequest] = useState<ChatWorkspaceLaunchRequest | null>(
    () =>
      initialRoute.view === 'chat' && !initialRoute.chatSelection && initialRoute.workspaceId
        ? {
            workspaceId: initialRoute.workspaceId === '__first__' ? '' : initialRoute.workspaceId,
            nonce: Date.now(),
          }
        : null
  );
  const [kanbanProjectFilterRequest, setKanbanProjectFilterRequest] = useState<{ projectId: string; nonce: number } | null>(null);
  const [projectsSearchRequest, setProjectsSearchRequest] = useState<{ query: string; nonce: number } | null>(null);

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
  const [recordedProjectUsage, setRecordedProjectUsage] = useState<Record<string, number>>(() =>
    readProjectUsageHistory()
  );

  useEffect(() => {
    return subscribeProjectUsage(() => {
      setRecordedProjectUsage(readProjectUsageHistory());
    });
  }, []);

  const projectLastUsedMap = useMemo(
    () =>
      computeProjectLastUsedMap({
        projects,
        sessions,
        localSessions,
        tasks,
        workspaces,
        recordedUsage: recordedProjectUsage,
      }),
    [projects, sessions, localSessions, tasks, workspaces, recordedProjectUsage]
  );

  const orderedProjects = useMemo(
    () => sortProjectsByUsage(projects, projectLastUsedMap),
    [projects, projectLastUsedMap]
  );

  const [selectedKanbanWorkspaceId, setSelectedKanbanWorkspaceId] = useState(
    initialRoute.kanbanWorkspaceId ||
      (initialRoute.workspaceId && initialRoute.workspaceId !== '__first__' ? initialRoute.workspaceId : '')
  );
  const [activeWorkspaceSessionId, setActiveWorkspaceSessionId] = useState(initialRoute.workspaceSessionId || '');
  const [selectedKanbanTaskId, setSelectedKanbanTaskId] = useState(initialRoute.kanbanTaskId || '');
  const [kanbanSchedulesOpen, setKanbanSchedulesOpen] = useState(Boolean(initialRoute.kanbanSchedulesOpen));
  const [selectedTask, setSelectedTask] = useState<Task | null>(null);
  const [activeKanbanSessionId, setActiveKanbanSessionId] = useState('');
  const [liveEvents, setLiveEvents] = useState<LiveEvent[]>([]);
  const [wsConnected, setWsConnected] = useState(true);
  const [syncGeneration, setSyncGeneration] = useState(0);
  const [unreadConversations, setUnreadConversations] = useState<UnreadConversationMap>({});
  const [unreadAutomatedSessions, setUnreadAutomatedSessions] = useState<UnreadConversationMap>({});
  const [unreadOwnerId, setUnreadOwnerId] = useState<string | null>(null);
  const [notifications, setNotifications] = useState<NotificationRecord[]>([]);
  const [notificationUnreadCount, setNotificationUnreadCount] = useState(0);
  const [toastNotifications, setToastNotifications] = useState<NotificationRecord[]>([]);
  const [notificationSettings, setNotificationSettings] = useState<UserNotificationSettings>({
    in_app_enabled: true,
    toast_enabled: true,
    browser_push_enabled: true,
    web_push_enabled: true,
    notify_on_completed: true,
    notify_on_failed: true,
    notify_on_permission: true,
    sound_enabled: false,
  });
  const [webPushSubscribed, setWebPushSubscribed] = useState(false);
  const [webPushSupported] = useState(() => isWebPushSupported());
  const notificationSettingsRef = useRef<UserNotificationSettings>(notificationSettings);
  notificationSettingsRef.current = notificationSettings;
  const notificationsRef = useRef<NotificationRecord[]>(notifications);
  notificationsRef.current = notifications;
  const notificationUnreadCountRef = useRef<number>(notificationUnreadCount);
  notificationUnreadCountRef.current = notificationUnreadCount;
  const unreadConversationsRef = useRef<UnreadConversationMap>(unreadConversations);
  unreadConversationsRef.current = unreadConversations;
  const selectedTaskRef = useRef<Task | null>(selectedTask);
  selectedTaskRef.current = selectedTask;
  const selectedKanbanTaskIdRef = useRef<string>(selectedKanbanTaskId);
  selectedKanbanTaskIdRef.current = selectedKanbanTaskId;
  const tasksRef = useRef<Task[]>(tasks);
  tasksRef.current = tasks;
  const kanbanTaskBoardDepthRef = useRef(0);
  const kanbanSchedulesPushedFromBoardRef = useRef(false);
  const kanbanSchedulesOpenRef = useRef(kanbanSchedulesOpen);
  kanbanSchedulesOpenRef.current = kanbanSchedulesOpen;
  const activeKanbanSessionIdRef = useRef<string>(activeKanbanSessionId);
  activeKanbanSessionIdRef.current = activeKanbanSessionId;
  const selectedKanbanWorkspaceIdRef = useRef<string>(selectedKanbanWorkspaceId);
  selectedKanbanWorkspaceIdRef.current = selectedKanbanWorkspaceId;
  const activeWorkspaceSessionIdRef = useRef<string>(activeWorkspaceSessionId);
  activeWorkspaceSessionIdRef.current = activeWorkspaceSessionId;
  const chatSubViewRef = useRef<ChatSubView>(chatSubView);
  chatSubViewRef.current = chatSubView;
  const appHistoryIndexRef = useRef<number>(0);
  const historyDrawerHistoryPushedRef = useRef(false);
  const pendingHistoryDrawerPopRef = useRef(false);
  const notifMutationSeqRef = useRef<number>(0);
  const lastHiddenSyncTargetKeyRef = useRef<string>('');
  const webPushSubscribedRef = useRef(webPushSubscribed);
  webPushSubscribedRef.current = webPushSubscribed;
  const toastTimersRef = useRef<Map<string, number>>(new Map());
  const appBarVisibleRef = useRef(true);
  const appBarTransitionUntilRef = useRef(0);
  const eventSeqRef = useRef(0);
  const sessionsReqSeqRef = useRef(0);
  const localInFlightRef = useRef(false);
  const viewRef = useRef<View>(view);
  viewRef.current = view;
  const chatSelectionRef = useRef<ChatSelection>(chatSelection);
  chatSelectionRef.current = chatSelection;
  const settingsTabRef = useRef<SettingsTab>(settingsTab);
  settingsTabRef.current = settingsTab;
  const paletteOpenRef = useRef(paletteOpen);
  paletteOpenRef.current = paletteOpen;
  const paletteHistoryPushedRef = useRef(false);
  const pendingPalettePopRef = useRef(false);
  const deferredAfterPalettePopRef = useRef<DeferredAfterPalettePop | null>(null);
  const sessionsRef = useRef<AgentSession[]>(sessions);
  sessionsRef.current = sessions;
  const localSessionsRef = useRef<LocalHistorySession[]>(localSessions);
  localSessionsRef.current = localSessions;
  const sessionsHydratedRef = useRef(false);
  const hydratedAtMsRef = useRef(0);
  const prevSessionStatusRef = useRef<Map<string, string>>(new Map());
  const prevServerUpdatedAtRef = useRef<Map<string, string>>(new Map());
  const lastReadAtRef = useRef<Map<string, number>>(new Map());

  const isTabVisible = () => typeof document === 'undefined' || document.visibilityState !== 'hidden';

  const recordSessionReadNow = useCallback((sessionId: string) => {
    if (!sessionId) return;
    lastReadAtRef.current.set(sessionId, Date.now());
  }, []);

  const markViewingSelectionRead = useCallback(
    (
      targetView: View,
      targetSelection: ChatSelection,
      sessList: AgentSession[],
      localList: LocalHistorySession[]
    ) => {
      if (!isTabVisible()) return;
      if (targetView !== 'chat' || !targetSelection) return;
      const now = Date.now();
      if (targetSelection.source === 'managed') {
        lastReadAtRef.current.set(targetSelection.id, now);
        const matched = sessList.find((s) => s.id === targetSelection.id);
        if (matched?.external_session_id) {
          for (const s of sessList) {
            if (s.agent_id === matched.agent_id && s.external_session_id === matched.external_session_id) {
              lastReadAtRef.current.set(s.id, now);
            }
          }
        }
      } else {
        const localMatch = localList.find(
          (ls) => ls.agent_id === targetSelection.agentId && ls.id === targetSelection.id
        );
        const targetExt = localMatch?.external_session_id || targetSelection.id;
        for (const s of sessList) {
          if (s.agent_id === targetSelection.agentId && s.external_session_id && s.external_session_id === targetExt) {
            lastReadAtRef.current.set(s.id, now);
          }
        }
      }
      setUnreadConversations((prev) => clearUnreadForSelection(prev, targetSelection, sessList, localList));
      setUnreadAutomatedSessions((prev) => clearUnreadForSelection(prev, targetSelection, sessList, localList));
    },
    []
  );

  const reconcileSessionsSnapshot = useCallback(
    (nextSessions: AgentSession[]) => {
      const wasHydrated = sessionsHydratedRef.current;
      if (!wasHydrated) {
        sessionsHydratedRef.current = true;
        hydratedAtMsRef.current = Date.now();
        for (const s of nextSessions) {
          if (!prevSessionStatusRef.current.has(s.id)) {
            prevSessionStatusRef.current.set(s.id, s.status);
          }
          if (s.updated_at) {
            prevServerUpdatedAtRef.current.set(s.id, s.updated_at);
          }
        }
        setUnreadConversations((prev) => {
          const enriched = enrichAndPruneUnread(prev, nextSessions, localSessionsRef.current, true);
          if (viewRef.current === 'chat' && chatSelectionRef.current && isTabVisible()) {
            return clearUnreadForSelection(enriched, chatSelectionRef.current, nextSessions, localSessionsRef.current);
          }
          return enriched;
        });
        setUnreadAutomatedSessions((prev) => {
          const enriched = enrichAndPruneAutomatedUnread(prev, nextSessions, true);
          if (viewRef.current === 'chat' && chatSelectionRef.current && isTabVisible()) {
            return clearUnreadForSelection(enriched, chatSelectionRef.current, nextSessions, localSessionsRef.current);
          }
          return enriched;
        });
        return;
      }

      const newlyCompletedUser: AgentSession[] = [];
      const newlyCompletedAutomated: AgentSession[] = [];
      const newlyActive: AgentSession[] = [];

      for (const s of nextSessions) {
        const prevStatus = prevSessionStatusRef.current.get(s.id);
        const prevUpdated = prevServerUpdatedAtRef.current.get(s.id);
        prevSessionStatusRef.current.set(s.id, s.status);
        if (s.updated_at) {
          prevServerUpdatedAtRef.current.set(s.id, s.updated_at);
        }

        if (isActiveSessionStatus(s.status)) {
          newlyActive.push(s);
          continue;
        }
        if (!isCompletionStatus(s.status)) continue;

        const transitionedFromActive = isActiveSessionStatus(prevStatus);
        const updatedMs = s.updated_at ? Date.parse(s.updated_at) : NaN;
        const prevUpdatedMs = prevUpdated ? Date.parse(prevUpdated) : NaN;
        const lastReadMs = lastReadAtRef.current.get(s.id) || 0;
        const newSinceHydration =
          !prevStatus && !Number.isNaN(updatedMs) && updatedMs >= hydratedAtMsRef.current - 10_000;
        const completedAgainBetweenPolls = Boolean(
          prevStatus &&
            !transitionedFromActive &&
            !Number.isNaN(updatedMs) &&
            !Number.isNaN(prevUpdatedMs) &&
            updatedMs > prevUpdatedMs &&
            updatedMs > lastReadMs + 5_000
        );

        if (transitionedFromActive || newSinceHydration || completedAgainBetweenPolls) {
          const viewing = isSelectionViewingSession(
            viewRef.current,
            chatSelectionRef.current,
            s,
            nextSessions,
            localSessionsRef.current,
            isTabVisible(),
            activeWorkspaceSessionIdRef.current
          );
          if (viewing) {
            recordSessionReadNow(s.id);
          } else if (isAutomatedSession(s)) {
            newlyCompletedAutomated.push(s);
          } else {
            newlyCompletedUser.push(s);
          }
        }
      }

      setUnreadConversations((prev) => {
        let next = prev;
        for (const s of newlyActive) {
          next = clearUnreadForSession(next, s);
        }
        for (const s of newlyCompletedUser) {
          if (!isCompletionStatus(s.status)) continue;
          next = markSessionUnread(next, {
            sessionId: s.id,
            status: s.status,
            completedAt: s.updated_at || new Date().toISOString(),
            agentId: s.agent_id,
            externalSessionId: s.external_session_id,
          });
        }
        return enrichAndPruneUnread(next, nextSessions, localSessionsRef.current, true);
      });
      setUnreadAutomatedSessions((prev) => {
        let next = prev;
        for (const s of newlyActive) {
          next = clearUnreadForSession(next, s);
        }
        for (const s of newlyCompletedAutomated) {
          if (!isCompletionStatus(s.status)) continue;
          next = markSessionUnread(next, {
            sessionId: s.id,
            status: s.status,
            completedAt: s.updated_at || new Date().toISOString(),
            agentId: s.agent_id,
            externalSessionId: s.external_session_id,
          });
        }
        return enrichAndPruneAutomatedUnread(next, nextSessions, true);
      });
    },
    [recordSessionReadNow]
  );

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

  const buildCurrentRouteState = useCallback((): RouteState => {
    const currentView = viewRef.current;
    const currentSelection = chatSelectionRef.current;
    const currentChatSubView =
      currentView === 'chat' && currentSelection?.source === 'managed' ? chatSubViewRef.current : undefined;
    const currentTab = currentView === 'settings' ? settingsTabRef.current : undefined;
    const currentKanbanWsId =
      currentView === 'kanban' ? selectedKanbanWorkspaceIdRef.current || undefined : undefined;
    const currentKanbanTaskId = currentView === 'kanban' ? selectedKanbanTaskIdRef.current || undefined : undefined;
    const currentKanbanSchedules =
      currentView === 'kanban' && currentKanbanWsId && !currentKanbanTaskId && kanbanSchedulesOpenRef.current
        ? true
        : undefined;
    return {
      view: currentView,
      chatSelection: currentSelection,
      chatSubView: currentChatSubView,
      settingsTab: currentTab,
      kanbanWorkspaceId: currentKanbanWsId,
      kanbanTaskId: currentKanbanTaskId,
      kanbanSchedulesOpen: currentKanbanSchedules,
    };
  }, []);

  const pushPaletteHistoryEntry = useCallback(() => {
    if (typeof window === 'undefined') return;
    const base = buildCurrentRouteState();
    const currentHash = window.location.hash || buildRouteHash(base);
    const nextIndex = appHistoryIndexRef.current + 1;
    appHistoryIndexRef.current = nextIndex;
    const paletteState: RouteState = {
      ...base,
      commandPalette: true,
      appHistoryIndex: nextIndex,
    };
    window.history.pushState(paletteState, '', currentHash);
    paletteHistoryPushedRef.current = true;
  }, [buildCurrentRouteState]);

  const openPalette = useCallback(() => {
    if (paletteOpenRef.current) return;
    paletteOpenRef.current = true;
    setPaletteOpen(true);
    if (pendingPalettePopRef.current) {
      deferredAfterPalettePopRef.current = { type: 'openPalette' };
      return;
    }
    pushPaletteHistoryEntry();
  }, [pushPaletteHistoryEntry]);

  const closePalette = useCallback(() => {
    if (!paletteOpenRef.current && !paletteHistoryPushedRef.current) return;
    paletteOpenRef.current = false;
    setPaletteOpen(false);
    if (deferredAfterPalettePopRef.current?.type === 'openPalette') {
      deferredAfterPalettePopRef.current = null;
      return;
    }
    if (paletteHistoryPushedRef.current) {
      paletteHistoryPushedRef.current = false;
      if (typeof window !== 'undefined' && (window.history.state as RouteState | null)?.commandPalette) {
        pendingPalettePopRef.current = true;
        window.history.back();
      }
    }
  }, []);

  const openMobileHistoryDrawer = useCallback(() => {
    setHistoryDrawerOpen(true);
    if (typeof window === 'undefined' || historyDrawerHistoryPushedRef.current) return;
    const base = buildCurrentRouteState();
    const currentHash = window.location.hash || buildRouteHash(base);
    const nextIndex = appHistoryIndexRef.current + 1;
    appHistoryIndexRef.current = nextIndex;
    window.history.pushState(
      { ...base, historyDrawer: true, appHistoryIndex: nextIndex },
      '',
      currentHash
    );
    historyDrawerHistoryPushedRef.current = true;
  }, [buildCurrentRouteState]);

  const closeMobileHistoryDrawer = useCallback(() => {
    setHistoryDrawerOpen(false);
    if (historyDrawerHistoryPushedRef.current) {
      historyDrawerHistoryPushedRef.current = false;
      if (typeof window !== 'undefined' && (window.history.state as RouteState | null)?.historyDrawer) {
        pendingHistoryDrawerPopRef.current = true;
        window.history.back();
      }
    }
  }, []);

  // Push browser history entries so mobile/browser Back button returns to previous view/conversation
  const navigateTo = useCallback(
    (
      nextView: View,
      nextSelection: ChatSelection = null,
      replace = false,
      nextSettingsTab?: SettingsTab,
      nextWorkspaceId?: string,
      nextWorkspaceSessionId?: string,
      nextKanbanTaskId?: string,
      extra?: {
        chatSubView?: ChatSubView;
        kanbanWorkspaceId?: string;
        kanbanSchedulesOpen?: boolean;
      }
    ) => {
      const resolvedTab = nextView === 'settings' ? nextSettingsTab || settingsTabRef.current : undefined;
      const resolvedWsId = nextView === 'chat' ? nextWorkspaceId : undefined;
      const resolvedWsSessId = nextView === 'chat' ? nextWorkspaceSessionId : undefined;
      const resolvedChatSubView: ChatSubView | undefined =
        nextView === 'chat' && nextSelection?.source === 'managed'
          ? normalizeChatSubView(extra?.chatSubView)
          : undefined;
      const resolvedKanbanWsId =
        nextView === 'kanban'
          ? extra && 'kanbanWorkspaceId' in extra
            ? extra.kanbanWorkspaceId || undefined
            : selectedKanbanWorkspaceIdRef.current || undefined
          : undefined;
      const resolvedKanbanTaskId = nextView === 'kanban' ? nextKanbanTaskId || undefined : undefined;
      const resolvedKanbanSchedules =
        nextView === 'kanban' && resolvedKanbanWsId && !resolvedKanbanTaskId && extra?.kanbanSchedulesOpen
          ? true
          : undefined;

      const routeState: RouteState = {
        view: nextView,
        chatSelection: nextSelection,
        chatSubView: resolvedChatSubView,
        settingsTab: resolvedTab,
        workspaceId: resolvedWsId,
        workspaceSessionId: resolvedWsSessId,
        kanbanWorkspaceId: resolvedKanbanWsId,
        kanbanTaskId: resolvedKanbanTaskId,
        kanbanSchedulesOpen: resolvedKanbanSchedules,
      };
      const nextHash = buildRouteHash(routeState);

      if (nextView === 'shell') {
        setShellMounted(true);
      }
      if (nextView === 'chat' && !nextSelection && nextWorkspaceId) {
        setChatWorkspaceLaunchRequest({
          workspaceId: nextWorkspaceId === '__first__' ? '' : nextWorkspaceId,
          nonce: Date.now(),
        });
      }
      if (nextView === 'kanban') {
        selectedKanbanWorkspaceIdRef.current = resolvedKanbanWsId || '';
        setSelectedKanbanWorkspaceId(resolvedKanbanWsId || '');
        selectedKanbanTaskIdRef.current = resolvedKanbanTaskId || '';
        setSelectedKanbanTaskId(resolvedKanbanTaskId || '');
        kanbanSchedulesOpenRef.current = Boolean(resolvedKanbanSchedules);
        setKanbanSchedulesOpen(Boolean(resolvedKanbanSchedules));
        if (!resolvedKanbanTaskId) {
          setSelectedTask(null);
          kanbanTaskBoardDepthRef.current = 0;
        }
        if (!resolvedKanbanSchedules) {
          kanbanSchedulesPushedFromBoardRef.current = false;
        }
      } else {
        selectedKanbanTaskIdRef.current = '';
        setSelectedKanbanTaskId('');
        setSelectedTask(null);
        kanbanTaskBoardDepthRef.current = 0;
        kanbanSchedulesOpenRef.current = false;
        setKanbanSchedulesOpen(false);
        kanbanSchedulesPushedFromBoardRef.current = false;
      }

      viewRef.current = nextView;
      setView(nextView);
      chatSelectionRef.current = nextSelection;
      setChatSelection(nextSelection);
      const nextSub = resolvedChatSubView || 'chat';
      chatSubViewRef.current = nextSub;
      setChatSubView(nextSub);
      if (resolvedTab) {
        settingsTabRef.current = resolvedTab;
        setSettingsTab(resolvedTab);
      }
      setAppBarVisibleImmediate(true);

      const wasPaletteOpen = paletteOpenRef.current;
      const wasPaletteHistoryPushed = paletteHistoryPushedRef.current;
      if (wasPaletteOpen) {
        paletteOpenRef.current = false;
        setPaletteOpen(false);
      }
      if (wasPaletteHistoryPushed) {
        paletteHistoryPushedRef.current = false;
      }

      const wasHistoryDrawerPushed = historyDrawerHistoryPushedRef.current;
      if (wasHistoryDrawerPushed) {
        historyDrawerHistoryPushedRef.current = false;
        setHistoryDrawerOpen(false);
      }

      if (typeof window !== 'undefined') {
        if (pendingPalettePopRef.current) {
          deferredAfterPalettePopRef.current = {
            type: 'navigate',
            view: nextView,
            chatSelection: nextSelection,
            replace,
            chatSubView: resolvedChatSubView,
            settingsTab: resolvedTab,
            workspaceId: resolvedWsId,
            workspaceSessionId: resolvedWsSessId,
            kanbanWorkspaceId: resolvedKanbanWsId,
            kanbanTaskId: resolvedKanbanTaskId,
            kanbanSchedulesOpen: resolvedKanbanSchedules,
          };
          return;
        }

        if (wasPaletteHistoryPushed) {
          if (window.location.hash === nextHash) {
            if ((window.history.state as RouteState | null)?.commandPalette) {
              pendingPalettePopRef.current = true;
              window.history.back();
            } else {
              window.history.replaceState(
                { ...routeState, appHistoryIndex: appHistoryIndexRef.current },
                '',
                nextHash
              );
            }
          } else {
            // Replace the temporary palette history entry with the destination route so Back returns
            // directly to the previous view without reopening the command palette.
            window.history.replaceState(
              { ...routeState, appHistoryIndex: appHistoryIndexRef.current },
              '',
              nextHash
            );
          }
        } else if (wasHistoryDrawerPushed) {
          if (window.location.hash === nextHash) {
            if ((window.history.state as RouteState | null)?.historyDrawer) {
              pendingHistoryDrawerPopRef.current = true;
              window.history.back();
            } else {
              window.history.replaceState(
                { ...routeState, appHistoryIndex: appHistoryIndexRef.current },
                '',
                nextHash
              );
            }
          } else {
            window.history.replaceState(
              { ...routeState, appHistoryIndex: appHistoryIndexRef.current },
              '',
              nextHash
            );
          }
        } else if (replace || window.location.hash === nextHash) {
          window.history.replaceState(
            { ...routeState, appHistoryIndex: appHistoryIndexRef.current },
            '',
            nextHash
          );
        } else {
          const nextIndex = appHistoryIndexRef.current + 1;
          appHistoryIndexRef.current = nextIndex;
          window.history.pushState(
            { ...routeState, appHistoryIndex: nextIndex },
            '',
            nextHash
          );
        }
      }
    },
    [setAppBarVisibleImmediate]
  );

  const handleSelectKanbanTask = useCallback(
    (task: Task | null) => {
      if (task) {
        // Updating the currently open task in-place (e.g., status/title edit) should not push history
        if (viewRef.current === 'kanban' && selectedKanbanTaskIdRef.current === task.id) {
          setSelectedTask(task);
          return;
        }
        const fromBoard =
          viewRef.current === 'kanban' && !selectedKanbanTaskIdRef.current && !selectedTaskRef.current;
        setSelectedTask(task);
        if (fromBoard) {
          kanbanTaskBoardDepthRef.current = 1;
        } else if (viewRef.current === 'kanban' && kanbanTaskBoardDepthRef.current > 0) {
          kanbanTaskBoardDepthRef.current += 1;
        } else {
          kanbanTaskBoardDepthRef.current = 0;
        }
        navigateTo('kanban', null, false, undefined, undefined, undefined, task.id, {
          kanbanWorkspaceId: selectedKanbanWorkspaceIdRef.current || undefined,
        });
        return;
      }
      const depth = kanbanTaskBoardDepthRef.current;
      kanbanTaskBoardDepthRef.current = 0;
      setSelectedTask(null);
      selectedKanbanTaskIdRef.current = '';
      setSelectedKanbanTaskId('');
      if (depth > 0 && typeof window !== 'undefined') {
        if (depth === 1) {
          window.history.back();
        } else {
          window.history.go(-depth);
        }
        return;
      }
      navigateTo('kanban', null, true, undefined, undefined, undefined, undefined, {
        kanbanWorkspaceId: selectedKanbanWorkspaceIdRef.current || undefined,
      });
    },
    [navigateTo]
  );

  const handleSelectKanbanWorkspace = useCallback(
    (wsId: string, opts?: { replace?: boolean }) => {
      if (viewRef.current !== 'kanban') {
        selectedKanbanWorkspaceIdRef.current = wsId;
        setSelectedKanbanWorkspaceId(wsId);
        return;
      }
      navigateTo(
        'kanban',
        null,
        Boolean(opts?.replace),
        undefined,
        undefined,
        undefined,
        selectedKanbanTaskIdRef.current || undefined,
        {
          kanbanWorkspaceId: wsId || undefined,
          kanbanSchedulesOpen: wsId ? kanbanSchedulesOpenRef.current : false,
        }
      );
    },
    [navigateTo]
  );

  const handleScheduleDrawerOpenChange = useCallback(
    (open: boolean) => {
      if (open) {
        const wsId = selectedKanbanWorkspaceIdRef.current;
        if (!wsId) return;
        kanbanSchedulesPushedFromBoardRef.current = viewRef.current === 'kanban' && !kanbanSchedulesOpenRef.current;
        navigateTo('kanban', null, false, undefined, undefined, undefined, undefined, {
          kanbanWorkspaceId: wsId,
          kanbanSchedulesOpen: true,
        });
        return;
      }
      kanbanSchedulesOpenRef.current = false;
      setKanbanSchedulesOpen(false);
      if (kanbanSchedulesPushedFromBoardRef.current && typeof window !== 'undefined') {
        kanbanSchedulesPushedFromBoardRef.current = false;
        window.history.back();
        return;
      }
      kanbanSchedulesPushedFromBoardRef.current = false;
      navigateTo('kanban', null, true, undefined, undefined, undefined, undefined, {
        kanbanWorkspaceId: selectedKanbanWorkspaceIdRef.current || undefined,
        kanbanSchedulesOpen: false,
      });
    },
    [navigateTo]
  );

  useEffect(() => {
    if (typeof window === 'undefined') return;
    // Ensure initial history state is populated (and strip any stale overlay markers on reload)
    const cur = parseRouteHash(window.location.hash);
    appHistoryIndexRef.current = 0;
    window.history.replaceState(
      { ...cur, appHistoryIndex: 0 },
      '',
      buildRouteHash(cur)
    );

    const onPopState = (e: PopStateEvent) => {
      const wasPendingPalettePop = pendingPalettePopRef.current;
      const wasPaletteHistoryActive = paletteHistoryPushedRef.current;
      pendingPalettePopRef.current = false;
      paletteHistoryPushedRef.current = false;

      const wasPendingDrawerPop = pendingHistoryDrawerPopRef.current;
      const wasDrawerHistoryActive = historyDrawerHistoryPushedRef.current;
      pendingHistoryDrawerPopRef.current = false;
      historyDrawerHistoryPushedRef.current = false;

      const rawState = e.state as RouteState | null;
      if (typeof rawState?.appHistoryIndex === 'number') {
        appHistoryIndexRef.current = rawState.appHistoryIndex;
      } else if (!rawState) {
        // Same-document hash navigation (e.g., address bar edit or anchor link) creates a new entry with null state
        appHistoryIndexRef.current = appHistoryIndexRef.current + 1;
      } else {
        appHistoryIndexRef.current = Math.max(0, appHistoryIndexRef.current - 1);
      }

      const deferred = deferredAfterPalettePopRef.current;
      deferredAfterPalettePopRef.current = null;
      if (wasPendingPalettePop && deferred) {
        if (deferred.type === 'openPalette') {
          paletteOpenRef.current = true;
          setPaletteOpen(true);
          pushPaletteHistoryEntry();
        } else if (deferred.type === 'navigate') {
          navigateTo(
            deferred.view,
            deferred.chatSelection,
            deferred.replace,
            deferred.settingsTab,
            deferred.workspaceId,
            deferred.workspaceSessionId,
            deferred.kanbanTaskId,
            {
              chatSubView: deferred.chatSubView,
              kanbanWorkspaceId: deferred.kanbanWorkspaceId,
              kanbanSchedulesOpen: deferred.kanbanSchedulesOpen,
            }
          );
        }
        return;
      }

      // Never maintain temporary overlays across browser Back/Forward navigation
      paletteOpenRef.current = false;
      setPaletteOpen(false);
      setHistoryDrawerOpen(false);

      const st = rawState || parseRouteHash(window.location.hash);
      const nextView = st.view || 'chat';
      const nextSelection = st.chatSelection ?? null;
      const nextChatSubView =
        nextView === 'chat' && nextSelection?.source === 'managed'
          ? normalizeChatSubView(st.chatSubView)
          : undefined;
      const nextTab = nextView === 'settings' ? st.settingsTab || 'account' : undefined;
      const nextKanbanWsId = nextView === 'kanban' ? st.kanbanWorkspaceId || undefined : undefined;
      const nextKanbanTaskId = nextView === 'kanban' ? st.kanbanTaskId || undefined : undefined;
      const nextKanbanSchedules =
        nextView === 'kanban' && nextKanbanWsId && !nextKanbanTaskId && st.kanbanSchedulesOpen ? true : undefined;

      const normalizedNext: RouteState = {
        view: nextView,
        chatSelection: nextSelection,
        chatSubView: nextChatSubView,
        settingsTab: nextTab,
        workspaceId: st.workspaceId,
        workspaceSessionId: st.workspaceSessionId,
        kanbanWorkspaceId: nextKanbanWsId,
        kanbanTaskId: nextKanbanTaskId,
        kanbanSchedulesOpen: nextKanbanSchedules,
      };

      const normalizedHash = buildRouteHash(normalizedNext);
      if (st.commandPalette || st.historyDrawer || !rawState || window.location.hash !== normalizedHash) {
        window.history.replaceState(
          { ...normalizedNext, appHistoryIndex: appHistoryIndexRef.current },
          '',
          normalizedHash
        );
      }

      const sameRoute = isSameRoute(buildCurrentRouteState(), normalizedNext);

      if (
        (wasPendingPalettePop || wasPaletteHistoryActive || wasPendingDrawerPop || wasDrawerHistoryActive) &&
        sameRoute
      ) {
        return;
      }

      if (nextView === 'shell') {
        setShellMounted(true);
      }
      if (nextView === 'chat' && !nextSelection && st.workspaceId) {
        setChatWorkspaceLaunchRequest({
          workspaceId: st.workspaceId === '__first__' ? '' : st.workspaceId,
          nonce: Date.now(),
        });
      }
      if (nextView === 'kanban') {
        selectedKanbanWorkspaceIdRef.current = nextKanbanWsId || '';
        setSelectedKanbanWorkspaceId(nextKanbanWsId || '');
        const nextTaskId = nextKanbanTaskId || '';
        selectedKanbanTaskIdRef.current = nextTaskId;
        setSelectedKanbanTaskId(nextTaskId);
        if (nextTaskId) {
          const matched = tasksRef.current.find((t) => t.id === nextTaskId) || null;
          setSelectedTask(matched);
        } else {
          setSelectedTask(null);
        }
        kanbanSchedulesOpenRef.current = Boolean(nextKanbanSchedules);
        setKanbanSchedulesOpen(Boolean(nextKanbanSchedules));
      } else {
        selectedKanbanTaskIdRef.current = '';
        setSelectedKanbanTaskId('');
        setSelectedTask(null);
        kanbanSchedulesOpenRef.current = false;
        setKanbanSchedulesOpen(false);
      }
      kanbanTaskBoardDepthRef.current = 0;
      kanbanSchedulesPushedFromBoardRef.current = false;

      viewRef.current = nextView;
      setView(nextView);
      chatSelectionRef.current = nextSelection;
      setChatSelection(nextSelection);
      const resolvedSub = nextChatSubView || 'chat';
      chatSubViewRef.current = resolvedSub;
      setChatSubView(resolvedSub);
      if (nextView === 'settings') {
        const resolvedSettingsTab = nextTab || 'account';
        settingsTabRef.current = resolvedSettingsTab;
        setSettingsTab(resolvedSettingsTab);
      }
      setAppBarVisibleImmediate(true);
    };
    window.addEventListener('popstate', onPopState);
    return () => window.removeEventListener('popstate', onPopState);
  }, [setAppBarVisibleImmediate, pushPaletteHistoryEntry, navigateTo, buildCurrentRouteState]);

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
        const nextSessions = s.sessions || [];
        sessionsRef.current = nextSessions;
        setSessions(nextSessions);
        reconcileSessionsSnapshot(nextSessions);
      }
    } catch {
      // ignore if logged out or offline
    }
  }, [reconcileSessionsSnapshot]);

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
      setSelectedTask((cur) => {
        const targetId = cur?.id || (viewRef.current === 'kanban' ? selectedKanbanTaskIdRef.current : '');
        if (!targetId) return null;
        return nextTasks.find((item) => item.id === targetId) || cur || null;
      });
      if (reqSeq === sessionsReqSeqRef.current) {
        const nextSessions = s.sessions || [];
        sessionsRef.current = nextSessions;
        setSessions(nextSessions);
        reconcileSessionsSnapshot(nextSessions);
      }
    } catch {
      // ignore if logged out
    }
  }, [reconcileSessionsSnapshot]);

  const loadLocalHistory = useCallback(async (silent = false) => {
    if (localInFlightRef.current) return;
    localInFlightRef.current = true;
    if (!silent) {
      setLocalLoading(true);
    }
    try {
      const res = await apiFetch<LocalHistoryListResponse>('/api/v1/local-history?limit=80');
      const nextLocal = res.sessions || [];
      localSessionsRef.current = nextLocal;
      setLocalSessions(nextLocal);
      setLocalErrors(res.errors || []);
      markViewingSelectionRead(viewRef.current, chatSelectionRef.current, sessionsRef.current, nextLocal);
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
      closePalette();
      setUser((prev) => {
        if (prev) {
          setLoginNotice('セッションの有効期限が切れました。再度ログインしてください。');
        }
        return null;
      });
    });
  }, [closePalette]);

  const loadNotifications = useCallback(async () => {
    const seqAtStart = notifMutationSeqRef.current;
    try {
      const [listRes, cfgRes, browserSub] = await Promise.all([
        apiFetch<NotificationListResponse>('/api/v1/notifications?limit=50'),
        apiFetch<NotificationSettingsResponse>('/api/v1/notifications/settings').catch(() => null),
        getCurrentBrowserPushSubscription(),
      ]);
      if (seqAtStart === notifMutationSeqRef.current) {
        const rawList = listRes.notifications || [];
        const nextList = rawList.filter((n) => !isAutomatedSessionNotification(n, sessionsRef.current));
        const removedUnread = rawList.filter(
          (n) => !n.read_at && isAutomatedSessionNotification(n, sessionsRef.current)
        ).length;
        const nextUnread = Math.max(0, (listRes.unread_count || 0) - removedUnread);
        notificationsRef.current = nextList;
        notificationUnreadCountRef.current = nextUnread;
        setNotifications(nextList);
        setNotificationUnreadCount(nextUnread);
      }
      if (cfgRes?.settings) {
        setNotificationSettings(cfgRes.settings);
      }
      setWebPushSubscribed(Boolean(browserSub));
    } catch {
      // ignore if offline or endpoint unavailable in legacy mocks
    }
  }, []);

  const dismissToast = useCallback((id: string) => {
    const timer = toastTimersRef.current.get(id);
    if (timer !== undefined) {
      window.clearTimeout(timer);
      toastTimersRef.current.delete(id);
    }
    setToastNotifications((prev) => prev.filter((item) => item.id !== id));
  }, []);

  const dismissToastsByIds = useCallback((ids: Iterable<string>) => {
    const idSet = new Set<string>(ids);
    if (idSet.size === 0) return;
    for (const id of idSet) {
      const timer = toastTimersRef.current.get(id);
      if (timer !== undefined) {
        window.clearTimeout(timer);
        toastTimersRef.current.delete(id);
      }
    }
    setToastNotifications((prev) => prev.filter((item) => !idSet.has(item.id)));
  }, []);

  const enqueueToast = useCallback(
    (notif: NotificationRecord) => {
      setToastNotifications((prev) => [notif, ...prev.filter((item) => item.id !== notif.id)].slice(0, 3));
      const existing = toastTimersRef.current.get(notif.id);
      if (existing !== undefined) {
        window.clearTimeout(existing);
      }
      const durationMs = notif.kind === 'permission.requested' ? 12000 : 6000;
      const timer = window.setTimeout(() => {
        toastTimersRef.current.delete(notif.id);
        setToastNotifications((prev) => prev.filter((item) => item.id !== notif.id));
      }, durationMs);
      toastTimersRef.current.set(notif.id, timer);
    },
    []
  );

  const navigateToSafeNotificationURL = useCallback(
    (rawURL: string) => {
      const safe = sanitizeNotificationURL(rawURL);
      const hashIdx = safe.indexOf('#');
      if (hashIdx >= 0) {
        const parsed = parseRouteHash(safe.slice(hashIdx));
        navigateTo(
          parsed.view,
          parsed.chatSelection,
          false,
          parsed.settingsTab,
          parsed.workspaceId,
          parsed.workspaceSessionId,
          parsed.kanbanTaskId,
          {
            chatSubView: parsed.chatSubView,
            kanbanWorkspaceId: parsed.kanbanWorkspaceId,
            kanbanSchedulesOpen: parsed.kanbanSchedulesOpen,
          }
        );
        return;
      }
      if (safe === '/' || safe === '') {
        return;
      }
      const parsed = parseRouteHash('#' + safe.replace(/^\/+/, ''));
      navigateTo(
        parsed.view,
        parsed.chatSelection,
        false,
        parsed.settingsTab,
        parsed.workspaceId,
        parsed.workspaceSessionId,
        parsed.kanbanTaskId,
        {
          chatSubView: parsed.chatSubView,
          kanbanWorkspaceId: parsed.kanbanWorkspaceId,
          kanbanSchedulesOpen: parsed.kanbanSchedulesOpen,
        }
      );
    },
    [navigateTo]
  );

  const openChatSelectionOrWorkspace = useCallback(
    (sel: ChatSelection) => {
      navigateTo('chat', sel);
    },
    [navigateTo]
  );

  const markNotificationReadById = useCallback(
    (notifId: string) => {
      if (!notifId) return;
      const existing = notificationsRef.current.find((n) => n.id === notifId);
      if (existing && existing.read_at) return;
      const nowISO = new Date().toISOString();
      if (existing) {
        const nextList = notificationsRef.current.map((n) => (n.id === notifId ? { ...n, read_at: nowISO } : n));
        notificationsRef.current = nextList;
        setNotifications(nextList);
        const nextCount = Math.max(0, notificationUnreadCountRef.current - 1);
        notificationUnreadCountRef.current = nextCount;
        setNotificationUnreadCount(nextCount);
      }
      dismissToast(notifId);
      const seq = ++notifMutationSeqRef.current;
      apiFetch<{ unread_count: number }>(`/api/v1/notifications/${encodeURIComponent(notifId)}/read`, {
        method: 'POST',
      })
        .then((res) => {
          if (seq === notifMutationSeqRef.current && typeof res.unread_count === 'number') {
            notificationUnreadCountRef.current = res.unread_count;
            setNotificationUnreadCount(res.unread_count);
          }
        })
        .catch(() => {});
    },
    [dismissToast]
  );

  const markNotificationsReadByTarget = useCallback(
    (target: NotificationViewTarget, opts?: { forceRequest?: boolean }) => {
      if (target.sessionIds.length === 0 && target.taskIds.length === 0) return;

      const matchedUnread = notificationsRef.current.filter(
        (n) => !n.read_at && notificationMatchesTarget(n, target)
      );
      const visibleUnreadCount = notificationsRef.current.filter((n) => !n.read_at).length;
      const hasHiddenUnread = notificationUnreadCountRef.current > visibleUnreadCount;

      if (matchedUnread.length === 0 && !opts?.forceRequest) {
        if (!hasHiddenUnread) return;
        const targetKey = `s:${[...target.sessionIds].sort().join(',')}|t:${[...target.taskIds].sort().join(',')}`;
        if (lastHiddenSyncTargetKeyRef.current === targetKey) return;
        lastHiddenSyncTargetKeyRef.current = targetKey;
      } else if (matchedUnread.length > 0) {
        lastHiddenSyncTargetKeyRef.current = '';
        const matchedIds = new Set(matchedUnread.map((n) => n.id));
        const nowISO = new Date().toISOString();
        const nextList = notificationsRef.current.map((n) =>
          matchedIds.has(n.id) ? { ...n, read_at: nowISO } : n
        );
        notificationsRef.current = nextList;
        setNotifications(nextList);
        const nextCount = Math.max(0, notificationUnreadCountRef.current - matchedUnread.length);
        notificationUnreadCountRef.current = nextCount;
        setNotificationUnreadCount(nextCount);
        dismissToastsByIds(matchedIds);
      }

      const seq = ++notifMutationSeqRef.current;
      apiFetch<{ marked_ids?: string[]; updated?: number; unread_count?: number }>(
        '/api/v1/notifications/read-by-target',
        {
          method: 'POST',
          body: JSON.stringify({
            session_ids: target.sessionIds,
            task_ids: target.taskIds,
          }),
        }
      )
        .then((res) => {
          if (Array.isArray(res.marked_ids) && res.marked_ids.length > 0) {
            const idSet = new Set(res.marked_ids);
            const nowISO = new Date().toISOString();
            const nextList = notificationsRef.current.map((n) =>
              idSet.has(n.id) && !n.read_at ? { ...n, read_at: nowISO } : n
            );
            notificationsRef.current = nextList;
            setNotifications(nextList);
            dismissToastsByIds(idSet);
          }
          if (seq === notifMutationSeqRef.current && typeof res.unread_count === 'number') {
            notificationUnreadCountRef.current = res.unread_count;
            setNotificationUnreadCount(res.unread_count);
          }
        })
        .catch(() => {});
    },
    [dismissToastsByIds]
  );

  const syncViewingTargetNotificationsRead = useCallback(() => {
    if (!isTabVisible()) return;
    const target = resolveViewingNotificationTarget({
      view: viewRef.current,
      chatSelection: chatSelectionRef.current,
      selectedTask: selectedTaskRef.current,
      activeKanbanSessionId: activeKanbanSessionIdRef.current,
      activeWorkspaceSessionId: activeWorkspaceSessionIdRef.current,
      sessions: sessionsRef.current,
      localSessions: localSessionsRef.current,
    });
    if (target.sessionIds.length > 0 || target.taskIds.length > 0) {
      markNotificationsReadByTarget(target);
    }
  }, [markNotificationsReadByTarget]);

  const handleClearAutomatedUnread = useCallback((sessionId: string) => {
    lastReadAtRef.current.set(sessionId, Date.now());
    const matched = sessionsRef.current.find((s) => s.id === sessionId);
    setUnreadAutomatedSessions((prev) =>
      clearUnreadForSession(prev, {
        id: sessionId,
        agent_id: matched?.agent_id,
        external_session_id: matched?.external_session_id,
      })
    );
  }, []);

  const handleClearAllAutomatedUnread = useCallback((sessionIds?: string[]) => {
    const now = Date.now();
    if (!sessionIds || sessionIds.length === 0) {
      for (const s of sessionsRef.current) {
        if (isAutomatedSession(s)) {
          lastReadAtRef.current.set(s.id, now);
        }
      }
      setUnreadAutomatedSessions({});
      return;
    }
    const idSet = new Set(sessionIds);
    for (const sid of idSet) {
      lastReadAtRef.current.set(sid, now);
    }
    setUnreadAutomatedSessions((prev) => {
      let next = prev;
      for (const sid of idSet) {
        const matched = sessionsRef.current.find((s) => s.id === sid);
        next = clearUnreadForSession(next, {
          id: sid,
          agent_id: matched?.agent_id,
          external_session_id: matched?.external_session_id,
        });
      }
      return next;
    });
  }, []);

  const handleMarkAllRead = useCallback(() => {
    const now = Date.now();
    for (const s of sessionsRef.current) {
      lastReadAtRef.current.set(s.id, now);
    }
    const unreadSessionIds = collectSessionIdsFromUnreadConversations(
      unreadConversationsRef.current,
      sessionsRef.current
    );
    setUnreadConversations({});
    if (unreadSessionIds.length > 0) {
      markNotificationsReadByTarget({ sessionIds: unreadSessionIds, taskIds: [] });
    }
  }, [markNotificationsReadByTarget]);

  const handleOpenNotification = useCallback(
    (notif: NotificationRecord, safeURL: string) => {
      if (!notif.read_at) {
        markNotificationReadById(notif.id);
      }
      navigateToSafeNotificationURL(safeURL);
    },
    [markNotificationReadById, navigateToSafeNotificationURL]
  );

  const handleMarkAllNotificationsRead = useCallback(() => {
    const nowISO = new Date().toISOString();
    const nextList = notificationsRef.current.map((n) => (n.read_at ? n : { ...n, read_at: nowISO }));
    notificationsRef.current = nextList;
    notificationUnreadCountRef.current = 0;
    lastHiddenSyncTargetKeyRef.current = '';
    setNotifications(nextList);
    setNotificationUnreadCount(0);
    setToastNotifications([]);
    notifMutationSeqRef.current += 1;
    apiFetch('/api/v1/notifications/read-all', { method: 'POST' }).catch(() => {});
  }, []);

  const handleDeleteNotification = useCallback(
    (id: string) => {
      const target = notificationsRef.current.find((n) => n.id === id);
      const next = notificationsRef.current.filter((n) => n.id !== id);
      notificationsRef.current = next;
      setNotifications(next);
      dismissToast(id);
      if (target && !target.read_at) {
        const nextCount = Math.max(0, notificationUnreadCountRef.current - 1);
        notificationUnreadCountRef.current = nextCount;
        setNotificationUnreadCount(nextCount);
      }
      const seq = ++notifMutationSeqRef.current;
      apiFetch<{ unread_count: number }>(`/api/v1/notifications/${encodeURIComponent(id)}`, {
        method: 'DELETE',
      })
        .then((res) => {
          if (seq === notifMutationSeqRef.current && typeof res.unread_count === 'number') {
            notificationUnreadCountRef.current = res.unread_count;
            setNotificationUnreadCount(res.unread_count);
          }
        })
        .catch(() => {});
    },
    [dismissToast]
  );

  const handleClearReadNotifications = useCallback(() => {
    const next = notificationsRef.current.filter((n) => !n.read_at);
    notificationsRef.current = next;
    setNotifications(next);
    apiFetch('/api/v1/notifications', { method: 'DELETE' }).catch(() => {});
  }, []);

  useEffect(() => {
    if (!user?.id) {
      resetUserModelSettingsCache();
      resetUserChatSettingsCache();
      return;
    }
    refreshUserModelSettings().catch(() => {});
  }, [user?.id]);

  useEffect(() => {
    if (!user) {
      notificationsRef.current = [];
      notificationUnreadCountRef.current = 0;
      lastHiddenSyncTargetKeyRef.current = '';
      setNotifications([]);
      setNotificationUnreadCount(0);
      setToastNotifications([]);
      return;
    }
    loadNotifications();
  }, [user, loadNotifications]);

  // Prune any cached automated-session notifications once session roles are hydrated
  useEffect(() => {
    if (notificationsRef.current.length === 0 || sessions.length === 0) return;
    const removed = notificationsRef.current.filter((n) => isAutomatedSessionNotification(n, sessions));
    if (removed.length === 0) return;
    const removedIds = new Set(removed.map((n) => n.id));
    const removedUnread = removed.filter((n) => !n.read_at).length;
    const nextList = notificationsRef.current.filter((n) => !removedIds.has(n.id));
    notificationsRef.current = nextList;
    setNotifications(nextList);
    if (removedUnread > 0) {
      const nextCount = Math.max(0, notificationUnreadCountRef.current - removedUnread);
      notificationUnreadCountRef.current = nextCount;
      setNotificationUnreadCount(nextCount);
    }
    dismissToastsByIds(removedIds);
  }, [sessions, dismissToastsByIds]);

  // Automatically mark notifications as read when viewing the target session/task via any route
  useEffect(() => {
    if (!user) return;
    syncViewingTargetNotificationsRead();
  }, [
    user,
    view,
    chatSelection,
    selectedTask,
    activeKanbanSessionId,
    activeWorkspaceSessionId,
    sessions,
    localSessions,
    notifications,
    notificationUnreadCount,
    syncViewingTargetNotificationsRead,
  ]);

  // Handle click navigation messages forwarded by the Web Push Service Worker
  useEffect(() => {
    if (typeof navigator === 'undefined' || !('serviceWorker' in navigator)) return;
    const onSWMessage = (event: MessageEvent) => {
      if (event.data?.type === 'vp:navigate' && typeof event.data.url === 'string') {
        const notifId = typeof event.data.notificationId === 'string' ? event.data.notificationId : '';
        if (notifId) {
          markNotificationReadById(notifId);
        }
        navigateToSafeNotificationURL(event.data.url);
        loadNotifications();
      }
    };
    navigator.serviceWorker.addEventListener('message', onSWMessage);
    return () => {
      navigator.serviceWorker.removeEventListener('message', onSWMessage);
    };
  }, [markNotificationReadById, navigateToSafeNotificationURL, loadNotifications]);

  // Clear pending toast timers on unmount
  useEffect(() => {
    return () => {
      toastTimersRef.current.forEach((timer) => window.clearTimeout(timer));
      toastTimersRef.current.clear();
    };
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

  // Load & reset per-user unread conversation tracking
  useEffect(() => {
    sessionsHydratedRef.current = false;
    hydratedAtMsRef.current = 0;
    prevSessionStatusRef.current = new Map();
    prevServerUpdatedAtRef.current = new Map();
    lastReadAtRef.current = new Map();

    if (!user?.id) {
      setUnreadOwnerId(null);
      setUnreadConversations({});
      setUnreadAutomatedSessions({});
      return;
    }

    const stored = readUnreadConversations(user.id);
    setUnreadConversations(stored);
    setUnreadAutomatedSessions(readUnreadAutomatedSessions(user.id));
    setUnreadOwnerId(user.id);
  }, [user?.id]);

  // Persist unread conversation marks to localStorage only after state has hydrated for the active user
  useEffect(() => {
    if (!user?.id || unreadOwnerId !== user.id) return;
    saveUnreadConversations(unreadConversations, user.id);
  }, [user?.id, unreadOwnerId, unreadConversations]);

  useEffect(() => {
    if (!user?.id || unreadOwnerId !== user.id) return;
    saveUnreadAutomatedSessions(unreadAutomatedSessions, user.id);
  }, [user?.id, unreadOwnerId, unreadAutomatedSessions]);

  // Clear unread mark immediately when the user views a conversation
  useEffect(() => {
    if (!user) return;
    markViewingSelectionRead(view, chatSelection, sessions, localSessions);
  }, [user, view, chatSelection, activeWorkspaceSessionId, sessions, localSessions, markViewingSelectionRead]);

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
          loadNotifications();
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
            prevSessionStatusRef.current.set(created.id, created.status);
            if (created.updated_at) {
              prevServerUpdatedAtRef.current.set(created.id, created.updated_at);
            }
            const nextSessions = (() => {
              const prev = sessionsRef.current;
              const idx = prev.findIndex((s) => s.id === created.id);
              if (idx >= 0) {
                const copy = [...prev];
                copy[idx] = { ...copy[idx], ...created };
                return copy;
              }
              return [created, ...prev];
            })();
            sessionsRef.current = nextSessions;
            setSessions(nextSessions);
            if (isActiveSessionStatus(created.status)) {
              setUnreadConversations((prev) => clearUnreadForSession(prev, created));
              setUnreadAutomatedSessions((prev) => clearUnreadForSession(prev, created));
            } else if (isCompletionStatus(created.status)) {
              const completionStatus = created.status;
              const viewing = isSelectionViewingSession(
                viewRef.current,
                chatSelectionRef.current,
                created,
                nextSessions,
                localSessionsRef.current,
                isTabVisible(),
                activeWorkspaceSessionIdRef.current
              );
              if (viewing) {
                recordSessionReadNow(created.id);
              } else if (isAutomatedSession(created)) {
                setUnreadAutomatedSessions((prev) =>
                  markSessionUnread(prev, {
                    sessionId: created.id,
                    status: completionStatus,
                    completedAt: created.updated_at || new Date().toISOString(),
                    agentId: created.agent_id,
                    externalSessionId: created.external_session_id,
                  })
                );
              } else {
                setUnreadConversations((prev) =>
                  markSessionUnread(prev, {
                    sessionId: created.id,
                    status: completionStatus,
                    completedAt: created.updated_at || new Date().toISOString(),
                    agentId: created.agent_id,
                    externalSessionId: created.external_session_id,
                  })
                );
              }
            }
            scheduleSessionsSync();
          } else if (msg.type === 'session.updated' && msg.payload?.id) {
            sessionsReqSeqRef.current += 1;
            const updated = msg.payload as AgentSession;
            const prevStatus = prevSessionStatusRef.current.get(updated.id);
            const prevUpdated = prevServerUpdatedAtRef.current.get(updated.id);
            prevSessionStatusRef.current.set(updated.id, updated.status);
            if (updated.updated_at) {
              prevServerUpdatedAtRef.current.set(updated.id, updated.updated_at);
            }
            const nextSessions = (() => {
              const prev = sessionsRef.current;
              const idx = prev.findIndex((s) => s.id === updated.id);
              if (idx >= 0) {
                const copy = [...prev];
                copy[idx] = { ...copy[idx], ...updated };
                return copy;
              }
              return [updated, ...prev];
            })();
            sessionsRef.current = nextSessions;
            setSessions(nextSessions);
            if (isActiveSessionStatus(updated.status)) {
              setUnreadConversations((prev) => clearUnreadForSession(prev, updated));
              setUnreadAutomatedSessions((prev) => clearUnreadForSession(prev, updated));
            } else if (isCompletionStatus(updated.status)) {
              const completionStatus = updated.status;
              const transitionedFromActive = isActiveSessionStatus(prevStatus);
              const updatedMs = updated.updated_at ? Date.parse(updated.updated_at) : NaN;
              const prevUpdatedMs = prevUpdated ? Date.parse(prevUpdated) : NaN;
              const lastReadMs = lastReadAtRef.current.get(updated.id) || 0;
              const completedAgain = Boolean(
                prevStatus &&
                  !transitionedFromActive &&
                  !Number.isNaN(updatedMs) &&
                  !Number.isNaN(prevUpdatedMs) &&
                  updatedMs > prevUpdatedMs &&
                  updatedMs > lastReadMs + 5_000
              );
              if (transitionedFromActive || completedAgain) {
                const viewing = isSelectionViewingSession(
                  viewRef.current,
                  chatSelectionRef.current,
                  updated,
                  nextSessions,
                  localSessionsRef.current,
                  isTabVisible(),
                  activeWorkspaceSessionIdRef.current
                );
                if (viewing) {
                  recordSessionReadNow(updated.id);
                  setUnreadConversations((prev) => clearUnreadForSession(prev, updated));
                  setUnreadAutomatedSessions((prev) => clearUnreadForSession(prev, updated));
                } else if (isAutomatedSession(updated)) {
                  setUnreadAutomatedSessions((prev) =>
                    markSessionUnread(prev, {
                      sessionId: updated.id,
                      status: completionStatus,
                      completedAt: updated.updated_at || new Date().toISOString(),
                      agentId: updated.agent_id,
                      externalSessionId: updated.external_session_id,
                    })
                  );
                } else {
                  setUnreadConversations((prev) =>
                    markSessionUnread(prev, {
                      sessionId: updated.id,
                      status: completionStatus,
                      completedAt: updated.updated_at || new Date().toISOString(),
                      agentId: updated.agent_id,
                      externalSessionId: updated.external_session_id,
                    })
                  );
                }
              } else {
                setUnreadConversations((prev) =>
                  enrichAndPruneUnread(prev, nextSessions, localSessionsRef.current, sessionsHydratedRef.current)
                );
                setUnreadAutomatedSessions((prev) =>
                  enrichAndPruneAutomatedUnread(prev, nextSessions, sessionsHydratedRef.current)
                );
              }
            }
            scheduleSessionsSync();
            scheduleLocalSync();
          } else if (msg.type === 'session.status' && msg.payload?.session_id) {
            sessionsReqSeqRef.current += 1;
            const sid = String(msg.payload.session_id);
            const nextStatus = String(msg.payload.status || '');
            const nowISO = new Date().toISOString();
            const existing = sessionsRef.current.find((s) => s.id === sid);
            const isAuto =
              isAutomatedSession(existing) ||
              isAutomatedSessionRole(typeof msg.payload?.session_role === 'string' ? msg.payload.session_role : undefined);
            if (nextStatus) {
              prevSessionStatusRef.current.set(sid, nextStatus);
              const nextSessions = sessionsRef.current.map((s) =>
                s.id === sid ? { ...s, status: nextStatus, updated_at: nowISO } : s
              );
              sessionsRef.current = nextSessions;
              setSessions(nextSessions);

              const sessionInfo = {
                id: sid,
                agent_id: existing?.agent_id,
                external_session_id: existing?.external_session_id,
              };
              if (isActiveSessionStatus(nextStatus)) {
                setUnreadConversations((prev) => clearUnreadForSession(prev, sessionInfo));
                setUnreadAutomatedSessions((prev) => clearUnreadForSession(prev, sessionInfo));
              } else if (isCompletionStatus(nextStatus)) {
                const viewing = isSelectionViewingSession(
                  viewRef.current,
                  chatSelectionRef.current,
                  sessionInfo,
                  nextSessions,
                  localSessionsRef.current,
                  isTabVisible(),
                  activeWorkspaceSessionIdRef.current
                );
                if (viewing) {
                  recordSessionReadNow(sid);
                  setUnreadConversations((prev) => clearUnreadForSession(prev, sessionInfo));
                  setUnreadAutomatedSessions((prev) => clearUnreadForSession(prev, sessionInfo));
                } else if (isAuto) {
                  setUnreadAutomatedSessions((prev) =>
                    markSessionUnread(prev, {
                      sessionId: sid,
                      status: nextStatus,
                      completedAt: nowISO,
                      agentId: existing?.agent_id,
                      externalSessionId: existing?.external_session_id,
                    })
                  );
                } else {
                  setUnreadConversations((prev) =>
                    markSessionUnread(prev, {
                      sessionId: sid,
                      status: nextStatus,
                      completedAt: nowISO,
                      agentId: existing?.agent_id,
                      externalSessionId: existing?.external_session_id,
                    })
                  );
                }
              }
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
            msg.type === 'project.created' ||
            msg.type === 'project.updated' ||
            msg.type === 'project.deleted' ||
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
            if (msg.type === 'kanban_workspace.updated' && msg.payload?.id) {
              const updatedKw = msg.payload as KanbanWorkspace;
              setKanbanWorkspaces((prev) => prev.map((w) => (w.id === updatedKw.id ? updatedKw : w)));
            }
            scheduleDataSync();
          } else if (msg.type === 'notification.created' && msg.payload?.id) {
            const created = msg.payload as NotificationRecord;
            if (isAutomatedSessionNotification(created, sessionsRef.current)) {
              return;
            }
            notifMutationSeqRef.current += 1;
            const exists = notificationsRef.current.some((n) => n.id === created.id);
            const currentTarget = isTabVisible()
              ? resolveViewingNotificationTarget({
                  view: viewRef.current,
                  chatSelection: chatSelectionRef.current,
                  selectedTask: selectedTaskRef.current,
                  activeKanbanSessionId: activeKanbanSessionIdRef.current,
                  activeWorkspaceSessionId: activeWorkspaceSessionIdRef.current,
                  sessions: sessionsRef.current,
                  localSessions: localSessionsRef.current,
                })
              : { sessionIds: [], taskIds: [] };
            const autoRead = !created.read_at && notificationMatchesTarget(created, currentTarget);
            const storedRecord = autoRead ? { ...created, read_at: new Date().toISOString() } : created;
            const nextList = [storedRecord, ...notificationsRef.current.filter((n) => n.id !== created.id)].slice(
              0,
              100
            );
            notificationsRef.current = nextList;
            setNotifications(nextList);
            if (autoRead) {
              markNotificationsReadByTarget(currentTarget, { forceRequest: true });
            } else {
              if (!exists && !created.read_at) {
                const nextCount = notificationUnreadCountRef.current + 1;
                notificationUnreadCountRef.current = nextCount;
                setNotificationUnreadCount(nextCount);
              }
              if (notificationSettingsRef.current.toast_enabled) {
                enqueueToast(created);
              }
              if (
                !webPushSubscribedRef.current &&
                notificationSettingsRef.current.browser_push_enabled &&
                !isTabVisible()
              ) {
                showFallbackBrowserNotification(created, (url) => handleOpenNotification(created, url));
              }
            }
          } else if (msg.type === 'notification.updated' && msg.payload?.notification?.id) {
            notifMutationSeqRef.current += 1;
            const updated = msg.payload.notification as NotificationRecord;
            const nextList = notificationsRef.current.map((n) => (n.id === updated.id ? updated : n));
            notificationsRef.current = nextList;
            setNotifications(nextList);
            if (updated.read_at) {
              dismissToast(updated.id);
            }
            if (typeof msg.payload.unread_count === 'number') {
              notificationUnreadCountRef.current = msg.payload.unread_count;
              setNotificationUnreadCount(msg.payload.unread_count);
            }
          } else if (msg.type === 'notification.read_batch' && Array.isArray(msg.payload?.ids)) {
            notifMutationSeqRef.current += 1;
            const idSet = new Set<string>(msg.payload.ids.map((v: unknown) => String(v)));
            const nowISO = new Date().toISOString();
            const nextList = notificationsRef.current.map((n) =>
              idSet.has(n.id) && !n.read_at ? { ...n, read_at: nowISO } : n
            );
            notificationsRef.current = nextList;
            setNotifications(nextList);
            dismissToastsByIds(idSet);
            if (typeof msg.payload.unread_count === 'number') {
              notificationUnreadCountRef.current = msg.payload.unread_count;
              setNotificationUnreadCount(msg.payload.unread_count);
            }
          } else if (msg.type === 'notification.read_all') {
            notifMutationSeqRef.current += 1;
            const nowISO = new Date().toISOString();
            const nextList = notificationsRef.current.map((n) => (n.read_at ? n : { ...n, read_at: nowISO }));
            notificationsRef.current = nextList;
            notificationUnreadCountRef.current = 0;
            setNotifications(nextList);
            setNotificationUnreadCount(0);
            setToastNotifications([]);
          } else if (msg.type === 'notification.deleted' && msg.payload?.id) {
            notifMutationSeqRef.current += 1;
            const delId = String(msg.payload.id);
            const nextList = notificationsRef.current.filter((n) => n.id !== delId);
            notificationsRef.current = nextList;
            setNotifications(nextList);
            dismissToast(delId);
            if (typeof msg.payload.unread_count === 'number') {
              notificationUnreadCountRef.current = msg.payload.unread_count;
              setNotificationUnreadCount(msg.payload.unread_count);
            }
          } else if (msg.type === 'notification.sync') {
            loadNotifications();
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
      markViewingSelectionRead(
        viewRef.current,
        chatSelectionRef.current,
        sessionsRef.current,
        localSessionsRef.current
      );
      syncViewingTargetNotificationsRead();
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
  }, [
    user,
    loadData,
    loadSessionsOnly,
    loadLocalHistory,
    loadNotifications,
    enqueueToast,
    dismissToast,
    dismissToastsByIds,
    handleOpenNotification,
    markNotificationsReadByTarget,
    syncViewingTargetNotificationsRead,
    markViewingSelectionRead,
    recordSessionReadNow,
  ]);

  const isHistorySidebarOpen = isWideLandscape ? desktopHistoryOpen : historyDrawerOpen;
  const isOverlayDrawerOpen = !isWideLandscape && historyDrawerOpen;

  const handleHistorySidebarOpenChange = useCallback(
    (open: boolean) => {
      if (isWideLandscape) {
        setDesktopHistoryOpen(open);
      } else if (open) {
        openMobileHistoryDrawer();
      } else {
        closeMobileHistoryDrawer();
      }
    },
    [isWideLandscape, openMobileHistoryDrawer, closeMobileHistoryDrawer]
  );

  // Reset overlay drawer state when crossing into wide landscape so resizing back to narrow starts cleanly closed
  useEffect(() => {
    if (isWideLandscape) {
      setHistoryDrawerOpen(false);
    }
  }, [isWideLandscape]);

  // Silently refresh conversation status & local CLI history when history panel transitions from closed -> open
  useEffect(() => {
    const isVisible = Boolean(user) && view === 'chat' && isHistorySidebarOpen;
    const wasVisible = prevHistoryOpenRef.current;
    prevHistoryOpenRef.current = isVisible;
    if (!isVisible || wasVisible) return;
    if (!isWideLandscape || sessionsHydratedRef.current) {
      loadSessionsOnly();
      loadLocalHistory(true);
    }
  }, [user, view, isHistorySidebarOpen, isWideLandscape, loadSessionsOnly, loadLocalHistory]);

  // Lightweight background sync so local CLI conversations & fallback WS disconnects stay live without reloading the UI
  useEffect(() => {
    if (!user) return;
    const intervalMs = !wsConnected ? 4000 : isOverlayDrawerOpen ? 5000 : view === 'chat' ? 15000 : 30000;
    const timer = window.setInterval(() => {
      if (document.visibilityState === 'hidden') return;
      loadSessionsOnly();
      if (view === 'chat' || isOverlayDrawerOpen) {
        loadLocalHistory(true);
      }
      if (!wsConnected) {
        setSyncGeneration((n) => n + 1);
      }
    }, intervalMs);
    return () => window.clearInterval(timer);
  }, [user, wsConnected, isOverlayDrawerOpen, view, loadSessionsOnly, loadLocalHistory]);

  // Close AppBar overflow menu on outside click or Escape
  useEffect(() => {
    if (!appBarMenuOpen) return;
    const onPointerDown = (e: MouseEvent) => {
      if (appBarMenuRef.current && !appBarMenuRef.current.contains(e.target as Node)) {
        setAppBarMenuOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setAppBarMenuOpen(false);
      }
    };
    document.addEventListener('mousedown', onPointerDown);
    window.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('mousedown', onPointerDown);
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [appBarMenuOpen]);

  // Global Cmd/Ctrl+K shortcut (preserve Ctrl+K inside xterm terminals for shell kill-to-end-of-line)
  useEffect(() => {
    if (!user) return;
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        const activeEl = document.activeElement as HTMLElement | null;
        if (e.ctrlKey && !e.metaKey && activeEl?.closest('.xterm')) {
          return;
        }
        e.preventDefault();
        if (paletteOpenRef.current) {
          closePalette();
        } else {
          openPalette();
        }
      } else if (e.key === 'Escape' && paletteOpenRef.current) {
        closePalette();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [user, openPalette, closePalette]);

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

  const openShellForProject = useCallback(
    (project: Project, agent: Agent) => {
      recordProjectUsage(project.id);
      setShellMounted(true);
      setShellLaunchRequest({
        kind: 'agent',
        agentId: agent.id,
        workDir: project.repo_path || undefined,
        label: project.name,
        nonce: Date.now(),
      });
      navigateTo('shell', null);
    },
    [navigateTo]
  );

  const openShellFromChat = useCallback(
    (req: Omit<ShellLaunchRequest, 'nonce'>) => {
      setShellMounted(true);
      setShellLaunchRequest({
        ...req,
        nonce: Date.now(),
      });
      navigateTo('shell', null);
    },
    [navigateTo]
  );

  const openChatForProject = useCallback(
    (project: Project) => {
      recordProjectUsage(project.id);
      setChatProjectLaunchRequest({ project, nonce: Date.now() });
      navigateTo('chat', null);
    },
    [navigateTo]
  );

  const openKanbanForProject = useCallback(
    (project?: Project) => {
      if (project) {
        recordProjectUsage(project.id);
        setKanbanProjectFilterRequest({ projectId: project.id, nonce: Date.now() });
      }
      navigateTo('kanban', null, false, undefined, undefined, undefined, undefined, {
        kanbanWorkspaceId: project ? '' : undefined,
      });
    },
    [navigateTo]
  );

  const openProjectInProjectsView = useCallback(
    (project: Project) => {
      recordProjectUsage(project.id);
      setProjectsSearchRequest({ query: project.name, nonce: Date.now() });
      navigateTo('projects', null);
    },
    [navigateTo]
  );

  const handleLogout = async () => {
    await apiFetch('/api/v1/auth/logout', { method: 'POST' }).catch(() => {});
    closePalette();
    setUser(null);
    setSelectedTask(null);
    selectedKanbanTaskIdRef.current = '';
    setSelectedKanbanTaskId('');
    kanbanTaskBoardDepthRef.current = 0;
    kanbanSchedulesOpenRef.current = false;
    setKanbanSchedulesOpen(false);
    kanbanSchedulesPushedFromBoardRef.current = false;
    setActiveKanbanSessionId('');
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
    (s) => !isAutomatedSession(s) && (s.status === 'running' || s.status === 'waiting_permission')
  ).length;
  const runningAutomatedSessionsCount = sessions.filter(
    (s) => isAutomatedSession(s) && (s.status === 'running' || s.status === 'waiting_permission')
  ).length;
  const unreadConversationsCount = countUnreadConversations(unreadConversations, sessions, localSessions);
  const unreadAutomatedCount = countUnreadAutomatedSessions(unreadAutomatedSessions, sessions);
  const hasKanbanAutomatedActivity = runningAutomatedSessionsCount > 0 || unreadAutomatedCount > 0;
  const totalConversations = countDefaultUserConversations(sessions, localSessions);

  const isFixedViewportView = view === 'chat' || view === 'shell';
  const isChatHistoryVisible = view === 'chat' && isHistorySidebarOpen;
  const showAppBar = (appBarVisible || isOverlayDrawerOpen) && !(view === 'shell' && shellFullscreen);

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
          {/* Conversation History Toggle right inside App Bar */}
          <button
            type="button"
            data-testid="history-toggle-button"
            aria-expanded={isChatHistoryVisible}
            onClick={() => {
              if (view !== 'chat') {
                navigateTo('chat', chatSelection);
                if (isWideLandscape) {
                  setDesktopHistoryOpen(true);
                } else {
                  openMobileHistoryDrawer();
                }
                return;
              }
              if (isWideLandscape) {
                setDesktopHistoryOpen((v) => !v);
              } else if (historyDrawerOpen) {
                closeMobileHistoryDrawer();
              } else {
                openMobileHistoryDrawer();
              }
            }}
            className={`relative inline-flex items-center gap-1.5 px-2 sm:px-2.5 py-1.5 rounded-lg border text-xs transition shrink-0 ${
              isChatHistoryVisible
                ? 'bg-indigo-600/15 hover:bg-indigo-600/25 border-indigo-500/40 text-indigo-100'
                : 'bg-slate-900 hover:bg-slate-800 border-slate-800 text-slate-200'
            }`}
            title={
              isChatHistoryVisible
                ? isWideLandscape
                  ? '会話履歴を折りたたむ'
                  : '会話履歴を閉じる'
                : '会話履歴を開く'
            }
          >
            <PanelLeft className="w-4 h-4 text-indigo-400" />
            <span className="hidden xs:inline sm:inline">履歴</span>
            <span className="w-[3em] text-center text-[10px] rounded-full bg-slate-800 text-slate-300 font-mono">
              {totalConversations}
            </span>
            {unreadConversationsCount > 0 ? (
              <span
                data-testid="history-unread-dot"
                title={`処理完了の未読会話が ${unreadConversationsCount} 件あります`}
                aria-label={`未読 ${unreadConversationsCount} 件`}
                className="absolute -right-0.5 -top-0.5 w-2.5 h-2.5 rounded-full bg-sky-400 ring-2 ring-slate-950 shadow-[0_0_8px_rgba(56,189,248,0.7)]"
              />
            ) : runningSessionsCount > 0 ? (
              <span className="absolute right-0.5 top-0.5 w-1.5 h-1.5 rounded-full bg-indigo-400" />
            ) : null}
          </button>

          <button
            type="button"
            onClick={() => navigateTo('chat', null)}
            className="hidden sm:flex items-center gap-1.5 font-bold text-white tracking-tight shrink-0"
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
                ['projects', `Projects (${projects.length})`, FolderGit2],
                ['agents', `Agents (${onlineAgentsCount}/${agents.length})`, Cpu],
              ] as const
            ).map(([id, label, Icon]) => (
              <button
                key={id}
                data-testid={`nav-${id}`}
                onClick={() => navigateTo(id, id === 'chat' ? chatSelection : null)}
                title={
                  id === 'agents' && updatableAgentsCount > 0
                    ? `${label} (${updatableAgentsCount} 件の更新あり)`
                    : id === 'chat' && unreadConversationsCount > 0
                      ? `${label} (${unreadConversationsCount} 件の未読完了あり)`
                      : id === 'kanban' && hasKanbanAutomatedActivity
                        ? `${label} (自動実行: 実行中 ${runningAutomatedSessionsCount} 件 / 新着完了 ${unreadAutomatedCount} 件)`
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
                {id === 'chat' && unreadConversationsCount > 0 && (
                  <span
                    data-testid="nav-chat-unread-dot"
                    className={`w-2 h-2 rounded-full shrink-0 ${
                      view === 'chat' ? 'bg-sky-300 ring-1 ring-white/40' : 'bg-sky-400 shadow-[0_0_6px_rgba(56,189,248,0.7)]'
                    }`}
                    title={`処理完了の未読会話が ${unreadConversationsCount} 件あります`}
                  />
                )}
                {id === 'kanban' && hasKanbanAutomatedActivity && (
                  <span
                    data-testid="nav-kanban-auto-dot"
                    className={`w-2 h-2 rounded-full shrink-0 ${
                      runningAutomatedSessionsCount > 0 ? 'animate-pulse ' : ''
                    }${
                      view === 'kanban'
                        ? 'bg-amber-300 ring-1 ring-white/40'
                        : 'bg-amber-400 shadow-[0_0_6px_rgba(251,191,36,0.7)]'
                    }`}
                    title={
                      runningAutomatedSessionsCount > 0
                        ? `自動実行が ${runningAutomatedSessionsCount} 件稼働中`
                        : `自動実行の新着完了が ${unreadAutomatedCount} 件あります`
                    }
                  />
                )}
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
            onClick={openPalette}
            className="hidden sm:inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg bg-slate-900 border border-slate-800 text-xs text-slate-400 hover:text-slate-200"
            title="Command Palette (⌘K)"
          >
            <Command className="w-3.5 h-3.5" />
            <span className="hidden xl:inline">Command</span>
            <kbd className="text-[10px] px-1 rounded bg-slate-800">⌘K</kbd>
          </button>
          <NotificationCenter
            notifications={notifications}
            unreadCount={notificationUnreadCount}
            webPushSubscribed={webPushSubscribed}
            webPushSupported={webPushSupported}
            onSelectNotification={handleOpenNotification}
            onMarkAllRead={handleMarkAllNotificationsRead}
            onDeleteNotification={handleDeleteNotification}
            onClearRead={handleClearReadNotifications}
            onOpenSettings={() => navigateTo('settings', null, false, 'notifications')}
          />
          <div className="relative" ref={appBarMenuRef}>
            <button
              type="button"
              data-testid="appbar-more-menu-btn"
              aria-label="その他のメニュー"
              aria-haspopup="menu"
              aria-expanded={appBarMenuOpen}
              onClick={() => setAppBarMenuOpen((v) => !v)}
              className={`inline-flex items-center justify-center p-1.5 rounded-lg border text-xs transition ${
                appBarMenuOpen || view === 'settings'
                  ? 'bg-indigo-600/20 border-indigo-500/50 text-indigo-200'
                  : 'bg-slate-900 hover:bg-slate-800 border-slate-800 text-slate-300 hover:text-white'
              }`}
              title="メニュー（設定・その他）"
            >
              <MoreVertical className="w-4 h-4" />
            </button>
            {appBarMenuOpen && (
              <div
                role="menu"
                data-testid="appbar-more-menu"
                className="absolute right-0 mt-1.5 w-48 rounded-xl bg-slate-900 border border-slate-700/90 shadow-2xl py-1 z-50"
              >
                <div className="px-3 py-1.5 text-[11px] font-mono text-slate-400 border-b border-slate-800 truncate">
                  @{user.username}
                </div>
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    setAppBarMenuOpen(false);
                    openPalette();
                  }}
                  className="sm:hidden w-full flex items-center gap-2 px-3 py-2 text-xs text-slate-200 hover:bg-slate-800 transition text-left"
                >
                  <Command className="w-3.5 h-3.5 text-slate-400 shrink-0" />
                  <span>Command Palette</span>
                </button>
                <button
                  type="button"
                  role="menuitem"
                  data-testid="appbar-settings-btn"
                  onClick={() => {
                    setAppBarMenuOpen(false);
                    navigateTo('settings', null, false, settingsTab);
                  }}
                  className={`w-full flex items-center gap-2 px-3 py-2 text-xs transition text-left ${
                    view === 'settings'
                      ? 'bg-indigo-600/20 text-indigo-200 font-medium'
                      : 'text-slate-200 hover:bg-slate-800'
                  }`}
                >
                  <Settings className="w-3.5 h-3.5 text-slate-400 shrink-0" />
                  <span>設定</span>
                </button>
                {canInstallPwa && !isPwaInstalled && (
                  <button
                    type="button"
                    role="menuitem"
                    data-testid="appbar-pwa-install-btn"
                    onClick={() => {
                      setAppBarMenuOpen(false);
                      void promptPwaInstall();
                    }}
                    className="w-full flex items-center gap-2 px-3 py-2 text-xs text-indigo-300 hover:bg-indigo-950/50 transition text-left"
                  >
                    <Download className="w-3.5 h-3.5 shrink-0" />
                    <span>アプリをインストール (PWA)</span>
                  </button>
                )}
                <div className="my-1 border-t border-slate-800" />
                <button
                  type="button"
                  role="menuitem"
                  data-testid="appbar-logout-btn"
                  onClick={() => {
                    setAppBarMenuOpen(false);
                    void handleLogout();
                  }}
                  className="w-full flex items-center gap-2 px-3 py-2 text-xs text-rose-300 hover:bg-rose-950/50 transition text-left"
                >
                  <LogOut className="w-3.5 h-3.5 shrink-0" />
                  <span>ログアウト</span>
                </button>
              </div>
            )}
          </div>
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
            liveEvents={liveEvents}
            syncGeneration={syncGeneration}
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
            projects={orderedProjects}
            projectLastUsedMap={projectLastUsedMap}
            agents={agents}
            workspaces={workspaces}
            kanbanWorkspaces={kanbanWorkspaces}
            onKanbanWorkspacesChange={setKanbanWorkspaces}
            tasks={tasks}
            sessions={sessions}
            localSessions={localSessions}
            localLoading={localLoading}
            localErrors={localErrors}
            selection={chatSelection}
            onSelect={openChatSelectionOrWorkspace}
            subView={chatSubView}
            onSubViewChange={(sub) => {
              if (chatSelectionRef.current?.source === 'managed') {
                navigateTo('chat', chatSelectionRef.current, false, undefined, undefined, undefined, undefined, {
                  chatSubView: sub,
                });
              }
            }}
            launchProject={chatProjectLaunchRequest}
            onConsumeLaunchProject={() => setChatProjectLaunchRequest(null)}
            launchWorkspace={chatWorkspaceLaunchRequest}
            onConsumeLaunchWorkspace={() => setChatWorkspaceLaunchRequest(null)}
            sidebarOpen={isHistorySidebarOpen}
            sidebarDocked={isWideLandscape}
            onSidebarOpenChange={handleHistorySidebarOpenChange}
            onScrollDirection={handleChatScrollDirection}
            onGoBack={() => {
              if (typeof window !== 'undefined' && appHistoryIndexRef.current > 0) {
                window.history.back();
              } else {
                navigateTo('chat', null, true);
              }
            }}
            onRefreshAll={loadData}
            onRefreshLocal={loadLocalHistory}
            onOpenTask={(t) => {
              handleSelectKanbanTask(t);
            }}
            onOpenKanban={(wsId, task) => {
              selectedKanbanWorkspaceIdRef.current = wsId;
              setSelectedKanbanWorkspaceId(wsId);
              if (task) {
                handleSelectKanbanTask(task);
              } else {
                navigateTo('kanban', null, false, undefined, undefined, undefined, undefined, {
                  kanbanWorkspaceId: wsId || undefined,
                });
              }
            }}
            onOpenShellTab={openShellFromChat}
            onNavigateAgents={() => navigateTo('agents', null)}
            onOpenReviewSettings={() => navigateTo('settings', null, false, 'review')}
            onOpenWorktreeSettings={() => navigateTo('settings', null, false, 'worktree')}
            onOpenModelSettings={() => navigateTo('settings', null, false, 'models')}
            liveEvents={liveEvents}
            wsConnected={wsConnected}
            syncGeneration={syncGeneration}
            unreadConversations={unreadConversations}
            onMarkAllRead={handleMarkAllRead}
          />
        </main>
      ) : view !== 'shell' ? (
        <main className="flex-1 max-w-[1600px] w-full mx-auto p-3 sm:p-4 md:p-6">
          {view === 'kanban' && (
            <KanbanPage
              projects={orderedProjects}
              agents={agents}
              tasks={tasks}
              workspaces={workspaces}
              sessions={sessions}
              kanbanWorkspaces={kanbanWorkspaces}
              onKanbanWorkspacesChange={setKanbanWorkspaces}
              selectedKanbanWorkspaceId={selectedKanbanWorkspaceId}
              onSelectKanbanWorkspace={handleSelectKanbanWorkspace}
              scheduleDrawerOpen={kanbanSchedulesOpen}
              onScheduleDrawerOpenChange={handleScheduleDrawerOpenChange}
              initialProjectFilterRequest={kanbanProjectFilterRequest}
              onConsumeInitialProjectFilter={() => setKanbanProjectFilterRequest(null)}
              selectedTask={selectedTask}
              onSelectTask={handleSelectKanbanTask}
              onViewingSessionChange={setActiveKanbanSessionId}
              onRefresh={loadData}
              onOpenWorkspaceChat={(wsId) => {
                setSelectedKanbanWorkspaceId(wsId);
                const ws = kanbanWorkspaces.find((w) => w.id === wsId);
                const existingSid =
                  ws?.chat_session_id ||
                  sessions.find((s) => s.kanban_workspace_id === wsId && s.session_role === 'workspace_chat')?.id;
                if (existingSid) {
                  navigateTo('chat', { source: 'managed', id: existingSid });
                } else {
                  setChatWorkspaceLaunchRequest({ workspaceId: wsId, nonce: Date.now() });
                  navigateTo('chat', null);
                }
              }}
              onOpenChatSession={(sessionId) => {
                navigateTo('chat', { source: 'managed', id: sessionId });
              }}
              onOpenModelSettings={() => navigateTo('settings', null, false, 'models')}
              unreadAutomatedSessions={unreadAutomatedSessions}
              onClearAutomatedUnread={handleClearAutomatedUnread}
              onClearAllAutomatedUnread={handleClearAllAutomatedUnread}
              liveEvents={liveEvents}
              syncGeneration={syncGeneration}
            />
          )}
          {view === 'projects' && (
            <ProjectsPage
              projects={orderedProjects}
              lastUsedAtById={projectLastUsedMap}
              agents={agents}
              tasks={tasks}
              workspaces={workspaces}
              kanbanWorkspaces={kanbanWorkspaces}
              sessions={sessions}
              initialSearchRequest={projectsSearchRequest}
              onConsumeInitialSearch={() => setProjectsSearchRequest(null)}
              onRefresh={loadData}
              onOpenChat={openChatForProject}
              onOpenShell={openShellForProject}
              onOpenKanban={openKanbanForProject}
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
              agents={agents}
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
              onNotificationSettingsChanged={setNotificationSettings}
              onWebPushSubscriptionChanged={setWebPushSubscribed}
            />
          )}
        </main>
      ) : null}

      <NotificationToast
        items={toastNotifications}
        appBarVisible={showAppBar}
        onDismiss={dismissToast}
        onOpen={handleOpenNotification}
      />

      <PwaInstallDialog />

      <CommandPalette
        open={paletteOpen}
        onClose={closePalette}
        onNavigate={(v) => {
          if (v.startsWith('settings:')) {
            const tab = v.slice('settings:'.length) as SettingsTab;
            navigateTo('settings', null, false, VALID_SETTINGS_TABS.has(tab) ? tab : 'account');
          } else {
            navigateTo(v as View, null);
          }
        }}
        projects={orderedProjects}
        onSelectProject={openProjectInProjectsView}
        tasks={tasks}
        onSelectTask={handleSelectKanbanTask}
        sessions={sessions}
        localSessions={localSessions}
        unreadConversations={unreadConversations}
        onSelectChat={openChatSelectionOrWorkspace}
      />
    </div>
  );
}

export default App;
