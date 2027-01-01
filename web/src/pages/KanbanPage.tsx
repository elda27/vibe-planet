import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertCircle,
  AlertTriangle,
  ArrowUpDown,
  BookOpen,
  Bot,
  CalendarClock,
  CheckCheck,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  ChevronsDownUp,
  ChevronsUpDown,
  Download,
  ExternalLink,
  Eye,
  Filter,
  FolderPlus,
  GitBranch,
  Hand,
  Layers,
  LayoutGrid,
  List,
  Loader2,
  Maximize2,
  MessageSquare,
  Minimize2,
  MoreHorizontal,
  MoreVertical,
  Pencil,
  Play,
  Plus,
  RefreshCw,
  RotateCcw,
  Save,
  Search,
  Send,
  ShieldAlert,
  SlidersHorizontal,
  Sparkles,
  Square,
  Trash2,
  Workflow,
  X,
  Zap,
} from 'lucide-react';
import {
  Agent,
  AgentAutomationStatus,
  AgentSession,
  GitHubSyncResponse,
  KanbanColumnConfig,
  KanbanHookRun,
  KanbanLabelDef,
  KanbanScheduleTask,
  KanbanSkillConfig,
  KanbanSortMode,
  KanbanWorkspace,
  KanbanWorkspaceModelChoice,
  LiveEvent,
  Project,
  SessionEvent,
  Task,
  TaskAttempt,
  TaskPriority,
  TaskStatus,
  Workspace,
  apiFetch,
} from '../api/client';
import { ChatReviewPanel } from '../components/ChatReviewPanel';
import { ChatTimeline } from '../components/ChatTimeline';
import { MarkdownContent } from '../components/MarkdownContent';
import { GitHubSyncModal } from '../components/GitHubSyncModal';
import { ImportProjectsModal } from '../components/ImportProjectsModal';
import { KanbanCelBuilder } from '../components/KanbanCelBuilder';
import { KanbanBatchDecisionModal } from '../components/KanbanBatchDecisionModal';
import { KanbanPlaybookDrawer } from '../components/KanbanPlaybookDrawer';
import { KanbanScheduleDrawer } from '../components/KanbanScheduleDrawer';
import { TaskExecutionPlanReview } from '../components/TaskExecutionPlanReview';
import { WorktreeActionModal, WorktreeModalTab } from '../components/WorktreeActionModal';
import { extractApprovalSnapshot, resolveTaskPlaybook } from '../utils/playbooks';
import { extractInferredWriteTargets } from '../utils/reviewInference';
import {
  CEL_DOCS_URL,
  DEFAULT_KANBAN_COLUMNS,
  KanbanWorkspaceModal,
  ResolvedKanbanColumn,
  dotClassForColor,
  resolveWorkspaceColumns,
} from '../components/KanbanWorkspaceModal';
import { LocalPathPicker } from '../components/LocalPathPicker';
import { SearchableProjectSelect, buildProjectSelectOptions } from '../components/SearchableProjectSelect';
import { recordProjectUsage } from '../utils/projectUsage';
import { WorkspaceStudio } from '../components/WorkspaceStudio';
import {
  CompiledCEL,
  compileTaskCEL,
  computeTaskNeedsAttention,
  evalCompiledCEL,
  extractRemoteDisplay,
  inferStatusFromColumn,
  isTerminalTaskStatus,
  isValidTaskStatus,
  resolveWorkspaceProjects,
  sortTasksForColumn,
} from '../utils/cel';
import { labelBadgeClass, toggleLabelWithCatalog } from '../utils/kanbanPresets';
import { groupTasksByParent } from '../utils/kanbanGrouping';
import { isOriginatingParentSession, resolveTaskChatSessions } from '../utils/taskChatSessions';
import {
  getOfflineAllowedRootsMismatchReason,
  probeAgentDirectoryExists,
  probeOnlineAgentsForDir,
} from '../utils/projects';
import {
  AutomatedSessionKind,
  getAutomatedOriginMeta,
  getAutomatedSessionKind,
  isAutomatedSession,
} from '../utils/conversationOrigin';
import { UnreadConversationMap, isActiveSessionStatus } from '../utils/unreadConversations';

interface Props {
  projects: Project[];
  agents: Agent[];
  tasks: Task[];
  workspaces: Workspace[];
  sessions?: AgentSession[];
  kanbanWorkspaces?: KanbanWorkspace[];
  onKanbanWorkspacesChange?: (updater: KanbanWorkspace[] | ((prev: KanbanWorkspace[]) => KanbanWorkspace[])) => void;
  selectedKanbanWorkspaceId?: string;
  onSelectKanbanWorkspace?: (id: string, opts?: { replace?: boolean }) => void;
  scheduleDrawerOpen?: boolean;
  onScheduleDrawerOpenChange?: (open: boolean) => void;
  initialProjectFilterRequest?: { projectId: string; nonce: number } | null;
  onConsumeInitialProjectFilter?: () => void;
  selectedTask: Task | null;
  onSelectTask: (t: Task | null) => void;
  onViewingSessionChange?: (sessionId: string) => void;
  onRefresh: () => void;
  onOpenWorkspaceChat?: (workspaceId: string) => void;
  onOpenChatSession?: (sessionId: string) => void;
  onOpenModelSettings?: () => void;
  unreadAutomatedSessions?: UnreadConversationMap;
  onClearAutomatedUnread?: (sessionId: string) => void;
  onClearAllAutomatedUnread?: (sessionIds?: string[]) => void;
  liveEvents: LiveEvent[];
  syncGeneration?: number;
}

const PRIORITY_BADGE: Record<TaskPriority, string> = {
  low: 'bg-slate-800 text-slate-300',
  medium: 'bg-sky-500/15 text-sky-300',
  high: 'bg-amber-500/15 text-amber-300',
  urgent: 'bg-rose-500/20 text-rose-300',
};

const KANBAN_COLLAPSED_STORAGE_KEY = 'vibe_planet_kanban_collapsed_columns';

function loadCollapsedColumns(): Record<string, boolean> {
  if (typeof window === 'undefined') return {};
  try {
    const raw = window.localStorage.getItem(KANBAN_COLLAPSED_STORAGE_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object') return {};
    const result: Record<string, boolean> = {};
    for (const [k, v] of Object.entries(parsed as Record<string, unknown>)) {
      if (k.trim() && v === true) {
        result[k] = true;
      }
    }
    return result;
  } catch {
    return {};
  }
}

function parseCompletionCriteriaLines(raw: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const line of raw.split(/\r?\n/)) {
    const cleaned = line.replace(/^\s*(?:[-*•]|\d+[.)])\s+/, '').trim();
    if (!cleaned) continue;
    const key = cleaned.toLowerCase();
    if (seen.has(key)) continue;
    seen.add(key);
    out.push(cleaned);
    if (out.length >= 20) break;
  }
  return out;
}

export function KanbanPage({
  projects,
  agents,
  tasks,
  workspaces,
  sessions = [],
  kanbanWorkspaces = [],
  onKanbanWorkspacesChange,
  selectedKanbanWorkspaceId,
  onSelectKanbanWorkspace,
  scheduleDrawerOpen,
  onScheduleDrawerOpenChange,
  initialProjectFilterRequest,
  onConsumeInitialProjectFilter,
  selectedTask,
  onSelectTask,
  onViewingSessionChange,
  onRefresh,
  onOpenWorkspaceChat,
  onOpenChatSession,
  onOpenModelSettings,
  unreadAutomatedSessions = {},
  onClearAutomatedUnread,
  onClearAllAutomatedUnread,
  liveEvents,
  syncGeneration,
}: Props) {
  useEffect(() => {
    if (!selectedTask) {
      onViewingSessionChange?.('');
    }
  }, [selectedTask, onViewingSessionChange]);
  const [viewMode, setViewMode] = useState<'kanban' | 'list'>('kanban');
  const [search, setSearch] = useState('');
  const [priorityFilter, setPriorityFilter] = useState('');
  const [projectFilterId, setProjectFilterId] = useState('');
  const [scopeProjectSearch, setScopeProjectSearch] = useState('');

  // Kanban Workspace (aggregation unit) + CEL + Parent Issue Grouping state
  const [localKanbanWorkspaceId, setLocalKanbanWorkspaceId] = useState<string>('');
  const activeKanbanWorkspaceId =
    selectedKanbanWorkspaceId !== undefined ? selectedKanbanWorkspaceId : localKanbanWorkspaceId;
  const setActiveKanbanWorkspaceId = useCallback(
    (id: string, opts?: { replace?: boolean }) => {
      if (onSelectKanbanWorkspace) {
        onSelectKanbanWorkspace(id, opts);
      } else {
        setLocalKanbanWorkspaceId(id);
      }
    },
    [onSelectKanbanWorkspace]
  );
  const [celFilter, setCelFilter] = useState('');
  const [showCelBuilder, setShowCelBuilder] = useState(false);
  const [showFilterPanel, setShowFilterPanel] = useState(false);
  const [showMoreMenu, setShowMoreMenu] = useState(false);
  const moreMenuRef = useRef<HTMLDivElement | null>(null);
  const [groupByParent, setGroupByParent] = useState(false);
  const [sortMode, setSortMode] = useState<'priority' | 'position'>('position');
  const [collapsedParentGroups, setCollapsedParentGroups] = useState<Record<string, boolean>>({});
  const [showWorkspaceModal, setShowWorkspaceModal] = useState(false);
  const [editingWorkspace, setEditingWorkspace] = useState<KanbanWorkspace | null>(null);
  const [showAutomatedDrawer, setShowAutomatedDrawer] = useState(false);
  const [automatedKindFilter, setAutomatedKindFilter] = useState<'all' | AutomatedSessionKind | 'running'>('all');
  const [localShowScheduleDrawer, setLocalShowScheduleDrawer] = useState(false);
  const showScheduleDrawer = scheduleDrawerOpen !== undefined ? scheduleDrawerOpen : localShowScheduleDrawer;
  const setShowScheduleDrawer = useCallback(
    (open: boolean) => {
      if (onScheduleDrawerOpenChange) {
        onScheduleDrawerOpenChange(open);
      } else {
        setLocalShowScheduleDrawer(open);
      }
    },
    [onScheduleDrawerOpenChange]
  );
  const [showGitHubSync, setShowGitHubSync] = useState(false);
  const [showPlaybookDrawer, setShowPlaybookDrawer] = useState(false);
  const [showBatchDecisionModal, setShowBatchDecisionModal] = useState(false);
  const [quickApprovingId, setQuickApprovingId] = useState<string | null>(null);
  const [overlayComposerMinimized, setOverlayComposerMinimized] = useState(false);
  const taskChatInputRef = useRef<HTMLTextAreaElement | null>(null);
  const [notice, setNotice] = useState('');

  const [dragTaskId, setDragTaskId] = useState<string | null>(null);
  const [dragOverCol, setDragOverCol] = useState<string | null>(null);
  const [collapsedColumns, setCollapsedColumns] = useState<Record<string, boolean>>(() =>
    loadCollapsedColumns()
  );
  const [showNewTask, setShowNewTask] = useState(false);
  const [showNewProject, setShowNewProject] = useState(false);
  const [showImportProjects, setShowImportProjects] = useState(false);
  const [attempts, setAttempts] = useState<TaskAttempt[]>([]);
  const [hookRuns, setHookRuns] = useState<KanbanHookRun[]>([]);
  const [taskSessions, setTaskSessions] = useState<AgentSession[]>([]);
  const [selectedHistorySessionId, setSelectedHistorySessionId] = useState<string>('');
  const [historyEvents, setHistoryEvents] = useState<SessionEvent[]>([]);
  const [historyLoading, setHistoryLoading] = useState<boolean>(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  // New Project form
  const [projName, setProjName] = useState('');
  const [projRepoPath, setProjRepoPath] = useState('');
  const [projRepoURL, setProjRepoURL] = useState('');
  const [projAgentId, setProjAgentId] = useState('');
  const [projProvider, setProjProvider] = useState('shell');

  // New Task form
  const [taskProjectId, setTaskProjectId] = useState('');
  const [taskTitle, setTaskTitle] = useState('');
  const [taskDesc, setTaskDesc] = useState('');
  const [taskCompletionCriteria, setTaskCompletionCriteria] = useState('');
  const [taskPriority, setTaskPriority] = useState<TaskPriority>('medium');
  const [taskStatus, setTaskStatus] = useState<TaskStatus>('todo');
  const [taskProvider, setTaskProvider] = useState('shell');
  const [taskLabels, setTaskLabels] = useState('');
  const [taskParentTaskId, setTaskParentTaskId] = useState('');
  const [taskParentIssueNum, setTaskParentIssueNum] = useState('');
  const [taskParentIssueTitle, setTaskParentIssueTitle] = useState('');

  // Task Edit form (inside drawer)
  const [isEditingTask, setIsEditingTask] = useState(false);
  const [editTitle, setEditTitle] = useState('');
  const [editDesc, setEditDesc] = useState('');
  const [editCompletionCriteria, setEditCompletionCriteria] = useState('');
  const [editStatus, setEditStatus] = useState<TaskStatus>('todo');
  const [editPriority, setEditPriority] = useState<TaskPriority>('medium');
  const [editProvider, setEditProvider] = useState('shell');
  const [editAgentId, setEditAgentId] = useState('');
  const [editLabels, setEditLabels] = useState('');
  const [editAutomationNote, setEditAutomationNote] = useState('');
  const [editParentTaskId, setEditParentTaskId] = useState('');
  const [editParentIssueNum, setEditParentIssueNum] = useState('');
  const [editParentIssueTitle, setEditParentIssueTitle] = useState('');

  // Launch attempt controls
  const [runAgentId, setRunAgentId] = useState('');
  const [runProvider, setRunProvider] = useState('shell');

  // Direct task chat (without creating a worktree / attempt)
  const [chatPrompt, setChatPrompt] = useState('');
  const [chatBusy, setChatBusy] = useState(false);
  const [chatStartingNew, setChatStartingNew] = useState(false);
  const [activeSessionFallback, setActiveSessionFallback] = useState<AgentSession | null>(null);
  const [taskChatMenuOpen, setTaskChatMenuOpen] = useState(false);
  const taskChatMenuRef = useRef<HTMLDivElement | null>(null);
  const [drawerExpanded, setDrawerExpanded] = useState(false);
  const [drawerWorkspaceMode, setDrawerWorkspaceMode] = useState<'chat' | 'studio'>('chat');
  const [hookRunsExpanded, setHookRunsExpanded] = useState(false);
  const [worktreeModal, setWorktreeModal] = useState<{
    agentId: string;
    workDir: string;
    initialTab: WorktreeModalTab;
    defaultTitle: string;
  } | null>(null);

  const activeKanbanWorkspace = useMemo(
    () => kanbanWorkspaces.find((w) => w.id === activeKanbanWorkspaceId) || null,
    [kanbanWorkspaces, activeKanbanWorkspaceId]
  );

  const activeLabelCatalog = useMemo<KanbanLabelDef[]>(
    () => (activeKanbanWorkspace?.label_catalog || []).filter((l) => l.enabled),
    [activeKanbanWorkspace]
  );

  // If the active workspace was deleted, fall back to default All Workspaces view
  useEffect(() => {
    if (
      kanbanWorkspaces.length > 0 &&
      activeKanbanWorkspaceId &&
      !kanbanWorkspaces.some((w) => w.id === activeKanbanWorkspaceId)
    ) {
      setActiveKanbanWorkspaceId('', { replace: true });
      setCelFilter('');
      setGroupByParent(false);
      setSortMode('position');
    }
  }, [activeKanbanWorkspaceId, kanbanWorkspaces, setActiveKanbanWorkspaceId]);

  useEffect(() => {
    if (activeKanbanWorkspace) {
      setSortMode(activeKanbanWorkspace.default_sort === 'priority' ? 'priority' : 'position');
    } else {
      setSortMode('position');
    }
  }, [activeKanbanWorkspace?.id, activeKanbanWorkspace?.default_sort]);

  const selectKanbanWorkspace = useCallback(
    (ws: KanbanWorkspace | null) => {
      setScopeProjectSearch('');
      if (!ws) {
        setActiveKanbanWorkspaceId('');
        setCelFilter('');
        setGroupByParent(false);
        setSortMode('position');
        return;
      }
      setActiveKanbanWorkspaceId(ws.id);
      setCelFilter(ws.filter_cel || '');
      setGroupByParent(Boolean(ws.group_by_parent));
      setSortMode(ws.default_sort === 'priority' ? 'priority' : 'position');
    },
    [setActiveKanbanWorkspaceId]
  );

  // Consume deep-link request from ProjectsPage -> open Kanban pre-filtered to a specific project
  useEffect(() => {
    if (!initialProjectFilterRequest) return;
    setActiveKanbanWorkspaceId('', { replace: true });
    setCelFilter('');
    setGroupByParent(false);
    setPriorityFilter('');
    setProjectFilterId(initialProjectFilterRequest.projectId);
    onConsumeInitialProjectFilter?.();
  }, [initialProjectFilterRequest, setActiveKanbanWorkspaceId, onConsumeInitialProjectFilter]);

  const sessionById = useMemo(() => {
    const map = new Map<string, AgentSession>();
    for (const s of sessions) map.set(s.id, s);
    return map;
  }, [sessions]);

  const enrichedTasks = useMemo<Task[]>(() => {
    if (sessions.length === 0) return tasks;
    const latestTaskSessionByTaskId = new Map<string, AgentSession>();
    for (const s of sessions) {
      if (s.task_id && !latestTaskSessionByTaskId.has(s.task_id)) {
        latestTaskSessionByTaskId.set(s.task_id, s);
      }
    }
    return tasks.map((t) => {
      const taskDirectSess = latestTaskSessionByTaskId.get(t.id);
      const activeSess = t.active_session_id ? sessionById.get(t.active_session_id) : undefined;
      const liveSess =
        taskDirectSess ||
        (activeSess && !isOriginatingParentSession(activeSess, t.id) ? activeSess : undefined);
      if (!liveSess?.status) return t;
      const liveStatus = liveSess.status as AgentAutomationStatus;
      if (!t.agent_status || liveStatus === 'running' || liveStatus === 'waiting_permission') {
        if (t.agent_status !== liveStatus) {
          return { ...t, agent_status: liveStatus };
        }
      }
      return t;
    });
  }, [tasks, sessions, sessionById]);

  const projectById = useMemo(() => {
    const map = new Map<string, Project>();
    for (const p of projects) map.set(p.id, p);
    return map;
  }, [projects]);

  const activeColumns = useMemo<ResolvedKanbanColumn[]>(() => {
    const resolved = resolveWorkspaceColumns(activeKanbanWorkspace?.columns);
    const visible = resolved.filter((c) => !c.hidden);
    return visible.length > 0 ? visible : DEFAULT_KANBAN_COLUMNS.map((c) => ({ ...c, hidden: false, hooks: [] }));
  }, [activeKanbanWorkspace]);

  const compiledColumnCELById = useMemo(() => {
    const map = new Map<string, CompiledCEL>();
    for (const col of activeColumns) {
      map.set(col.id, compileTaskCEL(col.cel || ''));
    }
    return map;
  }, [activeColumns]);

  const taskMatchesColumn = useCallback(
    (col: ResolvedKanbanColumn, task: Task): boolean => {
      const cel = (col.cel || '').trim();
      if (cel) {
        const compiled = compiledColumnCELById.get(col.id);
        if (!compiled || compiled.error) return false;
        return evalCompiledCEL(compiled, task, projectById.get(task.project_id));
      }
      if (isValidTaskStatus(col.id)) {
        return task.status === col.id;
      }
      return true;
    },
    [compiledColumnCELById, projectById]
  );

  const statusSelectOptions = useMemo(() => {
    const opts: Array<{ id: string; label: string }> = [];
    const seen = new Set<string>();
    for (const col of activeColumns) {
      const inferred = inferStatusFromColumn(col) || (isValidTaskStatus(col.id) ? col.id : null);
      if (inferred && !seen.has(inferred)) {
        seen.add(inferred);
        opts.push({ id: inferred, label: col.label });
      }
    }
    for (const def of DEFAULT_KANBAN_COLUMNS) {
      if (!seen.has(def.id)) {
        seen.add(def.id);
        opts.push({ id: def.id, label: def.label });
      }
    }
    if (!seen.has('cancelled')) {
      opts.push({ id: 'cancelled', label: 'Cancelled' });
    }
    return opts;
  }, [activeColumns]);

  const statusOptionsWithCurrent = useCallback(
    (currentStatus?: string) => {
      const cur = (currentStatus || '').trim();
      if (!cur || statusSelectOptions.some((o) => o.id === cur)) {
        return statusSelectOptions;
      }
      return [{ id: cur, label: cur }, ...statusSelectOptions];
    },
    [statusSelectOptions]
  );

  const compiledCEL = useMemo(() => compileTaskCEL(celFilter), [celFilter]);

  // Workspace-level aggregation: resolve all Projects contained by the active Workspace's Project CEL
  const workspaceScopedProjects = useMemo(
    () => resolveWorkspaceProjects(activeKanbanWorkspace, projects, agents),
    [activeKanbanWorkspace, projects, agents]
  );

  const workspaceScopedProjectIds = useMemo(
    () => new Set(workspaceScopedProjects.map((p) => p.id)),
    [workspaceScopedProjects]
  );

  // Clear stale project filter when switching to a Workspace that does not contain that project
  useEffect(() => {
    if (projectFilterId && projects.length > 0 && !workspaceScopedProjectIds.has(projectFilterId)) {
      setProjectFilterId('');
    }
  }, [projectFilterId, projects.length, workspaceScopedProjectIds]);

  const kanbanFilterProjectOptions = useMemo(
    () => buildProjectSelectOptions(workspaceScopedProjects, { agents }),
    [workspaceScopedProjects, agents]
  );

  const newTaskProjectOptions = useMemo(
    () =>
      buildProjectSelectOptions(projects, {
        agents,
        scopedIds: workspaceScopedProjectIds,
        scopedGroupLabel: 'このWorkspaceに包含されるプロジェクト',
        otherGroupLabel: 'その他のプロジェクト',
      }),
    [projects, agents, workspaceScopedProjectIds]
  );

  const filteredScopeProjects = useMemo(() => {
    const q = scopeProjectSearch.trim().toLowerCase();
    if (!q) return workspaceScopedProjects;
    return workspaceScopedProjects.filter(
      (p) =>
        p.name.toLowerCase().includes(q) ||
        (p.repo_path || '').toLowerCase().includes(q) ||
        (p.repo_url || '').toLowerCase().includes(q)
    );
  }, [workspaceScopedProjects, scopeProjectSearch]);

  const workspaceScopedTasks = useMemo(
    () => enrichedTasks.filter((t) => workspaceScopedProjectIds.has(t.project_id)),
    [enrichedTasks, workspaceScopedProjectIds]
  );

  const taskById = useMemo(() => {
    const map = new Map<string, Task>();
    for (const t of enrichedTasks) map.set(t.id, t);
    return map;
  }, [enrichedTasks]);

  const automatedSessionsInScope = useMemo(() => {
    return sessions
      .filter((s) => {
        if (!isAutomatedSession(s)) return false;
        if (!activeKanbanWorkspace) return true;
        if (s.kanban_workspace_id && s.kanban_workspace_id === activeKanbanWorkspace.id) return true;
        if (s.project_id && workspaceScopedProjectIds.has(s.project_id)) return true;
        if (s.task_id) {
          const linked = taskById.get(s.task_id);
          if (linked && workspaceScopedProjectIds.has(linked.project_id)) return true;
        }
        return false;
      })
      .sort((a, b) => (b.updated_at || b.created_at || '').localeCompare(a.updated_at || a.created_at || ''));
  }, [sessions, activeKanbanWorkspace, workspaceScopedProjectIds, taskById]);

  const unreadAutomatedInScopeCount = useMemo(
    () =>
      automatedSessionsInScope.filter(
        (s) => !isActiveSessionStatus(s.status) && Boolean(unreadAutomatedSessions[s.id])
      ).length,
    [automatedSessionsInScope, unreadAutomatedSessions]
  );

  const runningAutomatedInScopeCount = useMemo(
    () => automatedSessionsInScope.filter((s) => isActiveSessionStatus(s.status)).length,
    [automatedSessionsInScope]
  );

  const filteredAutomatedSessions = useMemo(() => {
    return automatedSessionsInScope.filter((s) => {
      if (automatedKindFilter === 'all') return true;
      if (automatedKindFilter === 'running') return isActiveSessionStatus(s.status);
      return getAutomatedSessionKind(s) === automatedKindFilter;
    });
  }, [automatedSessionsInScope, automatedKindFilter]);

  const automationStats = useMemo(() => {
    let working = 0;
    let needsAttention = 0;
    let waitingPermission = 0;
    let inReview = 0;
    for (const t of workspaceScopedTasks) {
      const st = (t.status || '').toLowerCase();
      const as = (t.agent_status || '').toLowerCase();
      const attn = computeTaskNeedsAttention(st, as);
      if (attn) needsAttention++;
      if (!isTerminalTaskStatus(st) && !attn && as === 'waiting_permission') waitingPermission++;
      if (!attn && as !== 'waiting_permission' && (as === 'running' || st === 'in_progress' || st === 'applying' || st === 'investigating')) {
        working++;
      }
      if (!attn && (st === 'in_review' || st === 'verifying' || st === 'mitigated' || st === 'plan_review' || st === 'triage' || (!isTerminalTaskStatus(st) && as === 'waiting_permission'))) {
        inReview++;
      }
    }
    return { working, needsAttention, waitingPermission, inReview };
  }, [workspaceScopedTasks]);

  const filteredTasks = useMemo(() => {
    return workspaceScopedTasks.filter((t) => {
      if (projectFilterId && t.project_id !== projectFilterId) return false;
      if (priorityFilter && t.priority !== priorityFilter) return false;
      if (search.trim()) {
        const q = search.toLowerCase();
        const labelMatch = (t.labels || []).some((l) => l.toLowerCase().includes(q));
        const issueMatch = t.github_issue_number ? `#${t.github_issue_number}`.includes(q) : false;
        const parentMatch = (t.parent_issue_title || '').toLowerCase().includes(q);
        const projMatch = (projectById.get(t.project_id)?.name || '').toLowerCase().includes(q);
        if (
          !t.title.toLowerCase().includes(q) &&
          !t.description.toLowerCase().includes(q) &&
          !labelMatch &&
          !issueMatch &&
          !parentMatch &&
          !projMatch
        ) {
          return false;
        }
      }
      if (celFilter.trim() && !compiledCEL.error) {
        if (!evalCompiledCEL(compiledCEL, t, projectById.get(t.project_id))) return false;
      }
      return true;
    });
  }, [workspaceScopedTasks, projectFilterId, priorityFilter, search, celFilter, compiledCEL, projectById]);

  const parentGroups = useMemo(
    () => (groupByParent ? groupTasksByParent(filteredTasks, workspaceScopedTasks) : []),
    [groupByParent, filteredTasks, workspaceScopedTasks]
  );

  // Precompute contained project count & task count badge for each Kanban Workspace tab
  const workspaceStats = useMemo(() => {
    const map: Record<string, { projectCount: number; taskCount: number }> = {};
    for (const kw of kanbanWorkspaces) {
      const matchedProjects = resolveWorkspaceProjects(kw, projects, agents);
      const matchedIds = new Set(matchedProjects.map((p) => p.id));
      const comp = compileTaskCEL(kw.filter_cel || '');
      let taskCount = 0;
      for (const t of enrichedTasks) {
        if (!matchedIds.has(t.project_id)) continue;
        if (kw.filter_cel?.trim() && !comp.error && !evalCompiledCEL(comp, t, projectById.get(t.project_id))) continue;
        taskCount++;
      }
      map[kw.id] = { projectCount: matchedProjects.length, taskCount };
    }
    return map;
  }, [kanbanWorkspaces, projects, agents, enrichedTasks, projectById]);

  useEffect(() => {
    if (!selectedTask) {
      setAttempts([]);
      setHookRuns([]);
      setTaskSessions([]);
      setActiveSessionFallback(null);
      setTaskChatMenuOpen(false);
      setSelectedHistorySessionId('');
      setHistoryEvents([]);
      setChatPrompt('');
      setChatStartingNew(false);
      setIsEditingTask(false);
      return;
    }
    setChatPrompt('');
    setChatStartingNew(false);
    setActiveSessionFallback(null);
    setTaskChatMenuOpen(false);
    setDrawerWorkspaceMode('chat');
    setHookRunsExpanded(false);
    setRunAgentId(selectedTask.target_agent_id || '');
    setRunProvider(selectedTask.target_provider || 'shell');
    setIsEditingTask(false);
    setEditTitle(selectedTask.title);
    setEditDesc(selectedTask.description || '');
    setEditCompletionCriteria((selectedTask.decision_brief?.completion_criteria || []).join('\n'));
    setEditStatus(selectedTask.status);
    setEditPriority(selectedTask.priority);
    setEditProvider(selectedTask.target_provider || 'shell');
    setEditAgentId(selectedTask.target_agent_id || '');
    setEditLabels((selectedTask.labels || []).join(', '));
    setEditAutomationNote(selectedTask.automation_note || '');
    setEditParentTaskId(selectedTask.parent_task_id || '');
    setEditParentIssueNum(selectedTask.parent_issue_number ? String(selectedTask.parent_issue_number) : '');
    setEditParentIssueTitle(selectedTask.parent_issue_title || '');
    let cancelled = false;
    apiFetch<{ attempts: TaskAttempt[] }>(`/api/v1/tasks/${selectedTask.id}/attempts`)
      .then((res) => {
        if (!cancelled) setAttempts(res.attempts || []);
      })
      .catch(() => {});
    apiFetch<{ runs: KanbanHookRun[] }>(`/api/v1/tasks/${selectedTask.id}/hook-runs`)
      .then((res) => {
        if (!cancelled) setHookRuns(res.runs || []);
      })
      .catch(() => {});
    apiFetch<{ sessions: AgentSession[] }>(`/api/v1/sessions?task_id=${encodeURIComponent(selectedTask.id)}`)
      .then((res) => {
        if (!cancelled) setTaskSessions(res.sessions || []);
      })
      .catch(() => {
        if (!cancelled) setTaskSessions([]);
      });
    const activeSid = (selectedTask.active_session_id || '').trim();
    if (activeSid && !sessionById.has(activeSid)) {
      apiFetch<{ session?: AgentSession }>(`/api/v1/sessions/${encodeURIComponent(activeSid)}`)
        .then((res) => {
          if (!cancelled && res?.session?.id) {
            setActiveSessionFallback(res.session);
          }
        })
        .catch(() => {});
    }
    return () => {
      cancelled = true;
    };
  }, [selectedTask?.id, selectedTask?.active_session_id]);

  useEffect(() => {
    if (!taskChatMenuOpen) return;
    const handlePointerDown = (e: MouseEvent) => {
      if (taskChatMenuRef.current && !taskChatMenuRef.current.contains(e.target as Node)) {
        setTaskChatMenuOpen(false);
      }
    };
    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setTaskChatMenuOpen(false);
    };
    document.addEventListener('mousedown', handlePointerDown);
    document.addEventListener('keydown', handleKeyDown);
    return () => {
      document.removeEventListener('mousedown', handlePointerDown);
      document.removeEventListener('keydown', handleKeyDown);
    };
  }, [taskChatMenuOpen]);

  useEffect(() => {
    if (!selectedTask || liveEvents.length === 0) return;
    const latest = liveEvents[liveEvents.length - 1];
    if (latest?.type === 'hook.run' && latest.payload?.task_id === selectedTask.id) {
      const incoming = latest.payload as KanbanHookRun;
      setHookRuns((prev) => {
        const idx = prev.findIndex((r) => r.id === incoming.id);
        if (idx >= 0) {
          const next = [...prev];
          next[idx] = incoming;
          return next;
        }
        return [incoming, ...prev].slice(0, 30);
      });
    }
  }, [liveEvents, selectedTask]);

  const openEditForTask = (task: Task) => {
    onSelectTask(task);
    setEditTitle(task.title);
    setEditDesc(task.description || '');
    setEditCompletionCriteria((task.decision_brief?.completion_criteria || []).join('\n'));
    setEditStatus(task.status);
    setEditPriority(task.priority);
    setEditProvider(task.target_provider || 'shell');
    setEditAgentId(task.target_agent_id || '');
    setEditLabels((task.labels || []).join(', '));
    setEditAutomationNote(task.automation_note || '');
    setEditParentTaskId(task.parent_task_id || '');
    setEditParentIssueNum(task.parent_issue_number ? String(task.parent_issue_number) : '');
    setEditParentIssueTitle(task.parent_issue_title || '');
    setIsEditingTask(true);
  };

  const handleSaveTaskEdit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!selectedTask || !editTitle.trim()) return;
    setBusy(true);
    setError('');
    try {
      const parsedParentNum = parseInt(editParentIssueNum.trim(), 10);
      const parsedCriteria = parseCompletionCriteriaLines(editCompletionCriteria);
      const updated = await apiFetch<Task>(`/api/v1/tasks/${selectedTask.id}`, {
        method: 'PUT',
        body: JSON.stringify({
          title: editTitle.trim(),
          description: editDesc,
          status: editStatus,
          priority: editPriority,
          target_provider: editProvider,
          target_agent_id: editAgentId,
          labels: editLabels
            .split(',')
            .map((s) => s.trim())
            .filter(Boolean),
          automation_note: editAutomationNote.trim(),
          parent_task_id: editParentTaskId,
          parent_issue_number: Number.isFinite(parsedParentNum) && parsedParentNum > 0 ? parsedParentNum : 0,
          parent_issue_title: editParentIssueTitle.trim(),
          decision_brief: {
            ...(selectedTask.decision_brief || {}),
            completion_criteria: parsedCriteria,
          },
        }),
      });
      onSelectTask(updated);
      setIsEditingTask(false);
      onRefresh();
    } catch (err: any) {
      setError(err.message);
    } finally {
      setBusy(false);
    }
  };

  const handleSaveWorkspace = async (payload: {
    id?: string;
    name: string;
    description: string;
    project_id: string;
    project_ids: string[];
    project_cel: string;
    github_repo: string;
    filter_cel: string;
    group_by_parent: boolean;
    default_sort?: KanbanSortMode;
    columns: KanbanColumnConfig[];
    label_catalog?: KanbanLabelDef[];
    skill_config?: KanbanSkillConfig;
    schedules?: KanbanScheduleTask[];
    allowed_models?: KanbanWorkspaceModelChoice[];
  }) => {
    setBusy(true);
    setError('');
    try {
      const saved = payload.id
        ? await apiFetch<KanbanWorkspace>(`/api/v1/kanban/workspaces/${payload.id}`, {
            method: 'PUT',
            body: JSON.stringify(payload),
          })
        : await apiFetch<KanbanWorkspace>('/api/v1/kanban/workspaces', {
            method: 'POST',
            body: JSON.stringify(payload),
          });
      if (payload.id) {
        onKanbanWorkspacesChange?.((prev) => prev.map((w) => (w.id === saved.id ? saved : w)));
      } else {
        onKanbanWorkspacesChange?.((prev) => [...prev.filter((w) => w.id !== saved.id), saved]);
      }
      setShowWorkspaceModal(false);
      setEditingWorkspace(null);
      setActiveKanbanWorkspaceId(saved.id);
      setCelFilter(saved.filter_cel || '');
      setGroupByParent(Boolean(saved.group_by_parent));
      setSortMode(saved.default_sort === 'priority' ? 'priority' : 'position');
      if (saved.sync_state?.repos && saved.sync_state.repos.length > 0) {
        const okCount = saved.sync_state.repos.filter(
          (r) => r.status === 'synced' || r.status === 'no_change' || r.status === 'removed'
        ).length;
        setNotice(
          `スキル ${saved.sync_state.skill_name || ''} を ${okCount}/${saved.sync_state.repos.length} リポジトリへ同期しました`
        );
      }
      onRefresh();
    } catch (err: any) {
      setError(err.message);
    } finally {
      setBusy(false);
    }
  };

  const handleDeleteWorkspace = async (id: string) => {
    setBusy(true);
    setError('');
    try {
      await apiFetch(`/api/v1/kanban/workspaces/${id}`, { method: 'DELETE' });
      onKanbanWorkspacesChange?.((prev) => prev.filter((w) => w.id !== id));
      setShowWorkspaceModal(false);
      setEditingWorkspace(null);
      if (activeKanbanWorkspaceId === id) {
        selectKanbanWorkspace(null);
      }
      onRefresh();
    } catch (err: any) {
      setError(err.message);
    } finally {
      setBusy(false);
    }
  };

  const handleQuickSaveWorkspaceFilter = async () => {
    if (!activeKanbanWorkspace || compiledCEL.error) return;
    await handleSaveWorkspace({
      id: activeKanbanWorkspace.id,
      name: activeKanbanWorkspace.name,
      description: activeKanbanWorkspace.description || '',
      project_id: activeKanbanWorkspace.project_id || '',
      project_ids: activeKanbanWorkspace.project_ids || [],
      project_cel: activeKanbanWorkspace.project_cel || '',
      github_repo: activeKanbanWorkspace.github_repo || '',
      filter_cel: celFilter.trim(),
      group_by_parent: groupByParent,
      default_sort: sortMode,
      columns: activeKanbanWorkspace.columns || [],
      label_catalog: activeKanbanWorkspace.label_catalog || [],
      skill_config: activeKanbanWorkspace.skill_config,
      schedules: activeKanbanWorkspace.schedules,
      allowed_models: activeKanbanWorkspace.allowed_models,
    });
    setNotice(`Workspace「${activeKanbanWorkspace.name}」の設定を保存しました`);
  };

  const handleRollbackHandoff = async (task: Task) => {
    setBusy(true);
    setError('');
    try {
      const nextLabels = (task.labels || []).filter((l) => {
        const lower = l.trim().toLowerCase();
        return !lower.startsWith('review:') && !lower.startsWith('phase:') && !lower.startsWith('outcome:');
      });
      nextLabels.push('outcome:rolled-back');
      const note = task.automation_note
        ? `${task.automation_note} (ロールバック済・別系統へ移管)`
        : 'ロールバック完了・別系統タスクへ移管済';
      await apiFetch<Task>(`/api/v1/tasks/${task.id}`, {
        method: 'PUT',
        body: JSON.stringify({
          title: task.title,
          description: task.description,
          status: 'done',
          priority: task.priority,
          target_provider: task.target_provider,
          target_agent_id: task.target_agent_id || '',
          labels: nextLabels,
          automation_note: note,
          parent_task_id: task.parent_task_id || '',
          parent_issue_number: task.parent_issue_number || 0,
          parent_issue_title: task.parent_issue_title || '',
        }),
      });
      onSelectTask(null);
      onRefresh();

      const inheritedLabels = (task.labels || []).filter((l) => {
        const lower = l.trim().toLowerCase();
        return lower.startsWith('kind:') || lower.startsWith('env:') || lower.startsWith('severity:');
      });
      if (!inheritedLabels.some((l) => l.toLowerCase() === 'route:rollback')) {
        inheritedLabels.push('route:rollback');
      }
      setTaskProjectId(task.project_id || workspaceScopedProjects[0]?.id || projects[0]?.id || '');
      setTaskTitle(`[Rollback] ${task.title}`);
      setTaskDesc(
        `元タスク「${task.title}」で異常が発生しロールバックしたため、別系統として原因調査・恒久対策を切り出しました。\n\n` +
          (task.automation_note ? `異常メモ: ${task.automation_note}\n` : '') +
          (task.description ? `\n元タスク説明:\n${task.description}` : '')
      );
      setTaskPriority('urgent');
      setTaskStatus('needs_attention');
      setTaskProvider(task.target_provider || 'claude');
      setTaskLabels(inheritedLabels.join(', '));
      setTaskParentTaskId(task.id);
      setTaskParentIssueNum(task.github_issue_number ? String(task.github_issue_number) : '');
      setTaskParentIssueTitle(task.title);
      setShowNewTask(true);
      setNotice(`「${task.title}」をロールバック済 (done) にし、別系統タスクの起票フォームを開きました`);
    } catch (err: any) {
      setError(err?.message || 'ロールバック移管に失敗しました');
    } finally {
      setBusy(false);
    }
  };

  const handleCreateProject = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError('');
    try {
      await apiFetch<Project>('/api/v1/projects', {
        method: 'POST',
        body: JSON.stringify({
          name: projName,
          repo_path: projRepoPath,
          repo_url: projRepoURL,
          agent_id: projAgentId,
          default_provider: projProvider,
        }),
      });
      setProjName('');
      setProjRepoPath('');
      setProjRepoURL('');
      setShowNewProject(false);
      onRefresh();
    } catch (err: any) {
      setError(err.message);
    } finally {
      setBusy(false);
    }
  };

  const openNewTaskModal = (prefillParent?: { taskId?: string; issueNum?: number; issueTitle?: string; projectId?: string }) => {
    setTaskProjectId(
      prefillParent?.projectId || projectFilterId || workspaceScopedProjects[0]?.id || projects[0]?.id || ''
    );
    setTaskTitle('');
    setTaskDesc('');
    setTaskLabels('');
    setTaskStatus(statusSelectOptions[0]?.id || 'todo');
    setTaskCompletionCriteria('');
    setTaskParentTaskId(prefillParent?.taskId || '');
    setTaskParentIssueNum(prefillParent?.issueNum ? String(prefillParent.issueNum) : '');
    setTaskParentIssueTitle(prefillParent?.issueTitle || '');
    setShowNewTask(true);
  };

  const handleCreateTask = async (e: React.FormEvent) => {
    e.preventDefault();
    const pid = taskProjectId || workspaceScopedProjects[0]?.id || projects[0]?.id;
    if (!pid) {
      setError('Create a project first.');
      return;
    }
    setBusy(true);
    setError('');
    try {
      const parsedParentNum = parseInt(taskParentIssueNum.trim(), 10);
      const parsedCriteria = parseCompletionCriteriaLines(taskCompletionCriteria);
      await apiFetch('/api/v1/tasks', {
        method: 'POST',
        body: JSON.stringify({
          project_id: pid,
          title: taskTitle,
          description: taskDesc,
          priority: taskPriority,
          status: taskStatus,
          target_provider: taskProvider,
          labels: taskLabels
            .split(',')
            .map((s) => s.trim())
            .filter(Boolean),
          parent_task_id: taskParentTaskId,
          parent_issue_number: Number.isFinite(parsedParentNum) && parsedParentNum > 0 ? parsedParentNum : 0,
          parent_issue_title: taskParentIssueTitle.trim(),
          ...(parsedCriteria.length > 0
            ? { decision_brief: { completion_criteria: parsedCriteria } }
            : {}),
        }),
      });
      setTaskTitle('');
      setTaskDesc('');
      setTaskCompletionCriteria('');
      setTaskLabels('');
      setTaskParentTaskId('');
      setTaskParentIssueNum('');
      setTaskParentIssueTitle('');
      setShowNewTask(false);
      onRefresh();
    } catch (err: any) {
      setError(err.message);
    } finally {
      setBusy(false);
    }
  };

  const handleMove = async (taskId: string, status: TaskStatus) => {
    try {
      const updated = await apiFetch<Task>(`/api/v1/tasks/${taskId}/move`, {
        method: 'POST',
        body: JSON.stringify({ status, position: 0 }),
      });
      if (selectedTask?.id === taskId) onSelectTask(updated);
      onRefresh();
    } catch (err: any) {
      setError(err.message);
    }
  };

  const handleDeleteTask = async (taskId: string) => {
    await apiFetch(`/api/v1/tasks/${taskId}`, { method: 'DELETE' });
    if (selectedTask?.id === taskId) onSelectTask(null);
    onRefresh();
  };

  const handleStartAttempt = async (task: Task) => {
    setBusy(true);
    setError('');
    try {
      const effectiveProvider = runProvider || task.target_provider || 'shell';
      const res = await apiFetch<{ task: Task; attempt: TaskAttempt }>(`/api/v1/tasks/${task.id}/attempts`, {
        method: 'POST',
        body: JSON.stringify({
          agent_id: runAgentId || task.target_agent_id,
          provider: effectiveProvider,
          model: '',
          reasoning_effort: '',
          require_permission: false,
        }),
      });
      onSelectTask(res.task);
      onRefresh();
    } catch (err: any) {
      setError(err.message);
    } finally {
      setBusy(false);
    }
  };

  const handleSendTaskChat = async (task: Task, overrideText?: string) => {
    const text = (overrideText !== undefined ? overrideText : chatPrompt).trim();
    if (!text || chatBusy) return;
    if (taskChatTargetBlockedReason) {
      setError(taskChatTargetBlockedReason);
      return;
    }
    if (isTaskDirCheckPending) return;
    setChatBusy(true);
    setError('');
    try {
      const proj = projectById.get(task.project_id);
      const effectiveProvider = runProvider || task.target_provider || proj?.default_provider || 'shell';

      if (selectedHistorySessionId && !chatStartingNew) {
        await apiFetch(`/api/v1/sessions/${encodeURIComponent(selectedHistorySessionId)}/prompt`, {
          method: 'POST',
          body: JSON.stringify({
            prompt: text,
            require_permission: false,
          }),
        });
        if (overrideText === undefined) setChatPrompt('');
        const evRes = await apiFetch<{ events: SessionEvent[] }>(
          `/api/v1/sessions/${encodeURIComponent(selectedHistorySessionId)}/events`
        ).catch(() => null);
        if (evRes?.events) {
          setHistoryEvents(evRes.events);
        }
        onRefresh();
      } else {
        const effectiveAgentId = proj?.agent_id
          ? proj.agent_id
          : runAgentId || task.target_agent_id || '';
        const sess = await apiFetch<AgentSession>('/api/v1/sessions', {
          method: 'POST',
          body: JSON.stringify({
            task_id: task.id,
            project_id: task.project_id || undefined,
            agent_id: effectiveAgentId || undefined,
            work_dir: activeWorkspace?.worktree_path || proj?.repo_path || '',
            provider: effectiveProvider,
            model: '',
            reasoning_effort: '',
            title: task.title,
            prompt: text,
            require_permission: false,
          }),
        });
        if (overrideText === undefined) setChatPrompt('');
        setChatStartingNew(false);
        setTaskSessions((prev) => (prev.some((s) => s.id === sess.id) ? prev : [sess, ...prev]));
        setSelectedHistorySessionId(sess.id);
        const evRes = await apiFetch<{ events: SessionEvent[] }>(
          `/api/v1/sessions/${encodeURIComponent(sess.id)}/events`
        ).catch(() => null);
        if (evRes?.events) {
          setHistoryEvents(evRes.events);
        }
        onRefresh();
      }
    } catch (err: any) {
      setError(err.message);
      if (overrideText !== undefined) throw err;
    } finally {
      setChatBusy(false);
    }
  };

  const handleRespondTaskPermission = async (
    requestId: string,
    approved: boolean,
    decision?: 'allow_once' | 'allow_always' | 'deny',
    optionId?: string,
    answers?: Record<string, string | string[]>
  ) => {
    if (!selectedHistorySessionId) return;
    try {
      await apiFetch(`/api/v1/sessions/${encodeURIComponent(selectedHistorySessionId)}/permission`, {
        method: 'POST',
        body: JSON.stringify({
          request_id: requestId,
          approved,
          decision: decision || (approved ? 'allow_once' : 'deny'),
          option_id: optionId || '',
          ...(answers ? { answers } : {}),
        }),
      });
      onRefresh();
    } catch (err: any) {
      setError(err?.message || '権限応答の送信に失敗しました');
    }
  };

  const handleStopTaskChat = async (sessionId: string) => {
    if (!sessionId || chatBusy) return;
    setChatBusy(true);
    setError('');
    try {
      await apiFetch(`/api/v1/sessions/${encodeURIComponent(sessionId)}/stop`, { method: 'POST' });
      onRefresh();
    } catch (err: any) {
      setError(err.message);
    } finally {
      setChatBusy(false);
    }
  };

  const activeWorkspace = selectedTask?.active_workspace_id
    ? workspaces.find((w) => w.id === selectedTask.active_workspace_id)
    : undefined;

  const { taskSessionOptions, originSession } = useMemo(() => {
    if (!selectedTask) {
      return { taskSessionOptions: [], originSession: null };
    }
    return resolveTaskChatSessions({
      task: selectedTask,
      taskSessions,
      allSessionsById: sessionById,
      activeSessionFallback,
      attempts,
      hookRuns,
    });
  }, [selectedTask, taskSessions, sessionById, activeSessionFallback, attempts, hookRuns]);

  useEffect(() => {
    if (!selectedTask) {
      setSelectedHistorySessionId('');
      setHistoryEvents([]);
      return;
    }
    if (taskSessionOptions.length === 0) {
      setSelectedHistorySessionId('');
      setHistoryEvents([]);
      return;
    }
    if (!selectedHistorySessionId || !taskSessionOptions.some((o) => o.id === selectedHistorySessionId)) {
      setSelectedHistorySessionId(taskSessionOptions[0].id);
    }
  }, [selectedTask?.id, taskSessionOptions, selectedHistorySessionId]);

  useEffect(() => {
    if (!selectedTask || !selectedHistorySessionId) {
      setHistoryEvents([]);
      setHistoryLoading(false);
      return;
    }
    let cancelled = false;
    setHistoryLoading(true);
    apiFetch<{ events: SessionEvent[] }>(`/api/v1/sessions/${encodeURIComponent(selectedHistorySessionId)}/events`)
      .then((res) => {
        if (!cancelled) {
          setHistoryEvents(res.events || []);
        }
      })
      .catch(() => {
        if (!cancelled) setHistoryEvents([]);
      })
      .finally(() => {
        if (!cancelled) setHistoryLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [selectedTask?.id, selectedHistorySessionId, syncGeneration]);

  useEffect(() => {
    if (!selectedHistorySessionId || liveEvents.length === 0) return;
    const latest = liveEvents[liveEvents.length - 1];
    if (latest?.type === 'session.event' && latest.payload?.session_id === selectedHistorySessionId) {
      const incoming = latest.payload as SessionEvent;
      setHistoryEvents((prev) => (prev.some((e) => e.id === incoming.id) ? prev : [...prev, incoming]));
    }
  }, [liveEvents, selectedHistorySessionId]);

  const activeHistorySession = useMemo(() => {
    if (!selectedHistorySessionId) return undefined;
    return (
      taskSessions.find((s) => s.id === selectedHistorySessionId) ||
      sessionById.get(selectedHistorySessionId)
    );
  }, [taskSessions, sessionById, selectedHistorySessionId]);

  const agentById = useMemo(() => new Map(agents.map((a) => [a.id, a])), [agents]);
  const selectedTaskProject = selectedTask ? projectById.get(selectedTask.project_id) : undefined;
  const isContinuingTaskSession = Boolean(selectedHistorySessionId && !chatStartingNew && activeHistorySession);
  const taskChatTargetAgentId = useMemo(() => {
    if (!selectedTask) return '';
    if (isContinuingTaskSession && activeHistorySession) {
      return activeHistorySession.agent_id || '';
    }
    return selectedTaskProject?.agent_id
      ? selectedTaskProject.agent_id
      : runAgentId || selectedTask.target_agent_id || '';
  }, [selectedTask, isContinuingTaskSession, activeHistorySession, selectedTaskProject?.agent_id, runAgentId]);

  const taskChatCheckDir = useMemo(() => {
    if (!selectedTask) return '';
    if (isContinuingTaskSession && activeHistorySession) {
      if (activeHistorySession.external_session_id) return '';
      return (
        activeWorkspace?.worktree_path ||
        activeHistorySession.work_dir ||
        selectedTaskProject?.repo_path ||
        ''
      ).trim();
    }
    return (activeWorkspace?.worktree_path || selectedTaskProject?.repo_path || '').trim();
  }, [selectedTask, isContinuingTaskSession, activeHistorySession, activeWorkspace?.worktree_path, selectedTaskProject?.repo_path]);

  const [taskDirCheck, setTaskDirCheck] = useState<{
    mode: 'explicit' | 'auto';
    agentId: string;
    path: string;
    status: 'idle' | 'checking' | 'exists' | 'missing';
    reason?: string;
  }>({ mode: 'explicit', agentId: '', path: '', status: 'idle' });

  const onlineAgentsSig = useMemo(
    () =>
      agents
        .filter((a) => a.status === 'online')
        .map((a) => `${a.id}:${(a.allowed_roots || []).join('|')}`)
        .join(','),
    [agents]
  );
  const taskChatTargetAgent = taskChatTargetAgentId ? agentById.get(taskChatTargetAgentId) || null : null;

  useEffect(() => {
    if (!selectedTask || !taskChatCheckDir) {
      setTaskDirCheck({ mode: 'explicit', agentId: '', path: '', status: 'idle' });
      return;
    }
    const probePath = taskChatCheckDir;
    let cancelled = false;

    if (taskChatTargetAgentId) {
      if (!taskChatTargetAgent || taskChatTargetAgent.status !== 'online') {
        setTaskDirCheck({
          mode: 'explicit',
          agentId: taskChatTargetAgentId,
          path: probePath,
          status: 'idle',
        });
        return;
      }
      const probeAgentId = taskChatTargetAgent.id;
      const probeAgentName = taskChatTargetAgent.name;
      setTaskDirCheck({ mode: 'explicit', agentId: probeAgentId, path: probePath, status: 'checking' });
      probeAgentDirectoryExists(probeAgentId, probePath).then((res) => {
        if (cancelled) return;
        if (res.status === 'missing') {
          setTaskDirCheck({
            mode: 'explicit',
            agentId: probeAgentId,
            path: probePath,
            status: 'missing',
            reason:
              res.errorMessage ||
              `マシン（${probeAgentName}）にディレクトリ「${probePath}」が存在しないため、メッセージを送信できません。`,
          });
        } else if (res.status === 'exists') {
          setTaskDirCheck({ mode: 'explicit', agentId: probeAgentId, path: probePath, status: 'exists' });
        } else {
          setTaskDirCheck({ mode: 'explicit', agentId: probeAgentId, path: probePath, status: 'idle' });
        }
      });
      return () => {
        cancelled = true;
      };
    }

    const curOnline = agents.filter((a) => a.status === 'online');
    if (curOnline.length === 0) {
      setTaskDirCheck({ mode: 'auto', agentId: '', path: probePath, status: 'idle' });
      return;
    }
    setTaskDirCheck({ mode: 'auto', agentId: '', path: probePath, status: 'checking' });
    probeOnlineAgentsForDir(curOnline, probePath).then((res) => {
      if (cancelled) return;
      if (res.status === 'exists' && res.agent) {
        setTaskDirCheck({ mode: 'auto', agentId: res.agent.id, path: probePath, status: 'exists' });
      } else if (res.status === 'missing') {
        setTaskDirCheck({
          mode: 'auto',
          agentId: '',
          path: probePath,
          status: 'missing',
          reason: `オンラインのマシンにディレクトリ「${probePath}」が存在しないため、メッセージを送信できません。`,
        });
      } else {
        setTaskDirCheck({ mode: 'auto', agentId: '', path: probePath, status: 'idle' });
      }
    });
    return () => {
      cancelled = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [
    selectedTask?.id,
    taskChatTargetAgentId,
    taskChatTargetAgent?.name,
    taskChatTargetAgent?.status,
    onlineAgentsSig,
    taskChatCheckDir,
  ]);

  const isTaskDirCheckPending = useMemo(() => {
    if (!selectedTask || !taskChatCheckDir) return false;
    if (taskChatTargetAgentId) {
      const ag = agentById.get(taskChatTargetAgentId);
      if (!ag || ag.status !== 'online') return false;
      return (
        taskDirCheck.mode !== 'explicit' ||
        taskDirCheck.agentId !== ag.id ||
        taskDirCheck.path !== taskChatCheckDir ||
        taskDirCheck.status === 'checking'
      );
    }
    if (!agents.some((a) => a.status === 'online')) return false;
    return (
      taskDirCheck.mode !== 'auto' ||
      taskDirCheck.path !== taskChatCheckDir ||
      taskDirCheck.status === 'checking'
    );
  }, [selectedTask, taskChatCheckDir, taskChatTargetAgentId, agentById, agents, taskDirCheck]);

  const taskChatTargetBlockedReason = useMemo<string | null>(() => {
    if (!selectedTask || !taskChatCheckDir) return null;
    if (taskChatTargetAgentId) {
      const offlineMismatch = getOfflineAllowedRootsMismatchReason(
        agentById.get(taskChatTargetAgentId),
        taskChatCheckDir
      );
      if (offlineMismatch) {
        return offlineMismatch;
      }
    }
    if (taskDirCheck.status === 'missing' && taskDirCheck.path === taskChatCheckDir) {
      if (taskChatTargetAgentId && taskDirCheck.mode === 'explicit' && taskDirCheck.agentId === taskChatTargetAgentId) {
        const agName = agentById.get(taskChatTargetAgentId)?.name || taskChatTargetAgentId;
        return (
          taskDirCheck.reason ||
          `マシン（${agName}）にディレクトリ「${taskChatCheckDir}」が存在しないため、メッセージを送信できません。`
        );
      }
      if (!taskChatTargetAgentId && taskDirCheck.mode === 'auto') {
        return (
          taskDirCheck.reason ||
          `オンラインのマシンにディレクトリ「${taskChatCheckDir}」が存在しないため、メッセージを送信できません。`
        );
      }
    }
    return null;
  }, [selectedTask, taskChatCheckDir, taskChatTargetAgentId, agentById, taskDirCheck]);

  const isHistorySessionRunning =
    activeHistorySession?.status === 'running' ||
    activeHistorySession?.status === 'waiting_permission';

  const inferredWriteTargets = useMemo(
    () => extractInferredWriteTargets(historyEvents),
    [historyEvents]
  );

  useEffect(() => {
    if (selectedTask && (!activeWorkspace || drawerWorkspaceMode === 'chat')) {
      onViewingSessionChange?.(selectedHistorySessionId);
    }
  }, [selectedTask, activeWorkspace, drawerWorkspaceMode, selectedHistorySessionId, onViewingSessionChange]);

  useEffect(() => {
    try {
      window.localStorage.setItem(KANBAN_COLLAPSED_STORAGE_KEY, JSON.stringify(collapsedColumns));
    } catch {
      // ignore storage errors
    }
  }, [collapsedColumns]);

  const toggleColumnCollapsed = useCallback((colId: string) => {
    setCollapsedColumns((prev) => {
      const next = { ...prev };
      if (next[colId]) {
        delete next[colId];
      } else {
        next[colId] = true;
      }
      return next;
    });
  }, []);

  const collapsedCount = activeColumns.filter((c) => Boolean(collapsedColumns[c.id])).length;
  const allColumnsCollapsed = collapsedCount === activeColumns.length;

  const collapseAllColumns = useCallback(() => {
    const next: Record<string, boolean> = {};
    for (const c of activeColumns) {
      next[c.id] = true;
    }
    setCollapsedColumns(next);
  }, [activeColumns]);

  const expandAllColumns = useCallback(() => {
    setCollapsedColumns({});
  }, []);

  const workspaceDirty =
    Boolean(activeKanbanWorkspace) &&
    ((activeKanbanWorkspace?.filter_cel || '').trim() !== celFilter.trim() ||
      Boolean(activeKanbanWorkspace?.group_by_parent) !== groupByParent);

  const activeFilterCount =
    (celFilter.trim() ? 1 : 0) +
    (priorityFilter ? 1 : 0) +
    (projectFilterId ? 1 : 0) +
    (groupByParent ? 1 : 0);
  const hasAutomationActivity =
    automationStats.working > 0 ||
    automationStats.needsAttention > 0 ||
    automationStats.waitingPermission > 0 ||
    automationStats.inReview > 0;
  const filterPanelOpen = showFilterPanel || Boolean(compiledCEL.error);

  useEffect(() => {
    if (!showMoreMenu) return;
    const handlePointerDown = (e: MouseEvent) => {
      if (moreMenuRef.current && !moreMenuRef.current.contains(e.target as Node)) {
        setShowMoreMenu(false);
      }
    };
    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setShowMoreMenu(false);
    };
    document.addEventListener('mousedown', handlePointerDown);
    document.addEventListener('keydown', handleKeyDown);
    return () => {
      document.removeEventListener('mousedown', handlePointerDown);
      document.removeEventListener('keydown', handleKeyDown);
    };
  }, [showMoreMenu]);

  const renderAutomationBadge = (t: Task) => {
    const as = (t.agent_status || '').toLowerCase();
    const needsAttn = computeTaskNeedsAttention(t.status, as);
    if (as === 'waiting_permission' && !isTerminalTaskStatus(t.status)) {
      return (
        <span className="inline-flex items-center gap-1 whitespace-nowrap shrink-0 text-[10px] px-1.5 py-0.5 rounded bg-amber-500/20 border border-amber-500/40 text-amber-200 font-medium">
          <ShieldAlert className="w-3 h-3 shrink-0" /> 承認 / 回答待ち
        </span>
      );
    }
    if (as === 'failed' && needsAttn) {
      return (
        <span className="inline-flex items-center gap-1 whitespace-nowrap shrink-0 text-[10px] px-1.5 py-0.5 rounded bg-rose-500/20 border border-rose-500/40 text-rose-200 font-medium">
          <AlertCircle className="w-3 h-3 shrink-0" /> 未処理 (失敗)
        </span>
      );
    }
    if (as === 'cancelled' && needsAttn) {
      return (
        <span className="inline-flex items-center gap-1 whitespace-nowrap shrink-0 text-[10px] px-1.5 py-0.5 rounded bg-amber-500/15 border border-amber-500/35 text-amber-200">
          <AlertTriangle className="w-3 h-3 shrink-0" /> 未処理 (中断)
        </span>
      );
    }
    if (needsAttn) {
      return (
        <span className="inline-flex items-center gap-1 whitespace-nowrap shrink-0 text-[10px] px-1.5 py-0.5 rounded bg-rose-500/20 border border-rose-500/40 text-rose-200 font-medium">
          <AlertTriangle className="w-3 h-3 shrink-0" /> 要対応
        </span>
      );
    }
    if (as === 'running') {
      return (
        <span className="inline-flex items-center gap-1 whitespace-nowrap shrink-0 text-[10px] px-1.5 py-0.5 rounded bg-indigo-500/20 border border-indigo-500/40 text-indigo-200 font-medium">
          <Loader2 className="w-3 h-3 shrink-0 animate-spin" /> 作業中
        </span>
      );
    }
    if (as === 'completed' && (t.status === 'in_review' || t.status === 'verifying' || t.status === 'mitigated')) {
      return (
        <span className="inline-flex items-center gap-1 whitespace-nowrap shrink-0 text-[10px] px-1.5 py-0.5 rounded bg-emerald-500/15 border border-emerald-500/35 text-emerald-300">
          <CheckCircle2 className="w-3 h-3 shrink-0" /> 完了・レビュー待ち
        </span>
      );
    }
    return null;
  };

  const renderTaskCard = (t: Task) => {
    const taskProject = projectById.get(t.project_id);
    const automationBadge = renderAutomationBadge(t);
    const needsAttn = computeTaskNeedsAttention(t.status, t.agent_status);
    return (
      <div
        key={t.id}
        data-testid={`task-card-${t.id}`}
        draggable
        onDragStart={() => setDragTaskId(t.id)}
        onDragEnd={() => {
          setDragTaskId(null);
          setDragOverCol(null);
        }}
        onClick={() => onSelectTask(t)}
        className={`p-3 rounded-lg bg-slate-900 border cursor-pointer transition hover:border-indigo-500/60 space-y-2 ${
          selectedTask?.id === t.id
            ? 'border-indigo-500 ring-1 ring-indigo-500/40'
            : needsAttn
            ? 'border-rose-500/45'
            : 'border-slate-800'
        }`}
      >
        <div className="flex items-start justify-between gap-2">
          <div className="min-w-0 space-y-0.5">
            {(t.github_issue_number || (projects.length > 1 && taskProject)) ? (
              <div className="flex flex-wrap items-center gap-1.5 text-[10px] font-mono text-slate-400">
                {projects.length > 1 && taskProject && (
                  <span className="px-1.5 py-0.5 rounded bg-slate-800/90 text-sky-300 border border-slate-700/70 truncate max-w-[140px]">
                    {taskProject.name}
                  </span>
                )}
                {t.github_issue_number ? (
                  <span className="inline-flex items-center gap-1">
                    <span
                      className={`inline-block w-1.5 h-1.5 rounded-full ${
                        t.github_issue_state === 'closed' ? 'bg-purple-400' : 'bg-emerald-400'
                      }`}
                    />
                    <span>#{t.github_issue_number}</span>
                    {t.github_repo && <span className="truncate opacity-70">{t.github_repo}</span>}
                  </span>
                ) : null}
              </div>
            ) : null}
            <span className="text-xs font-medium text-slate-100 leading-snug block">{t.title}</span>
          </div>
          <div className="flex items-center gap-1 shrink-0">
            <button
              type="button"
              onClick={(e) => {
                e.stopPropagation();
                openEditForTask(t);
              }}
              title="タスクを編集"
              className="p-1 rounded text-slate-500 hover:text-indigo-300 hover:bg-slate-800"
            >
              <Pencil className="w-3 h-3" />
            </button>
            <span className={`text-[10px] px-1.5 py-0.5 rounded capitalize ${PRIORITY_BADGE[t.priority]}`}>
              {t.priority}
            </span>
          </div>
        </div>

        {(() => {
          const isApprovalCard =
            t.status === 'in_review' ||
            t.playbook_gate_state === 'waiting_approval' ||
            t.agent_status === 'waiting_permission';
          if (!isApprovalCard) return null;
          const snap = extractApprovalSnapshot(t);
          const wsId = activeKanbanWorkspace?.id || kanbanWorkspaces[0]?.id || '';
          const handleQuickApprove = async (e: React.MouseEvent) => {
            e.stopPropagation();
            if (!wsId || quickApprovingId) return;
            setQuickApprovingId(t.id);
            try {
              const res = await apiFetch<{
                approved_count: number;
                workspace?: KanbanWorkspace;
              }>(`/api/v1/kanban/workspaces/${wsId}/playbooks/batch-approve`, {
                method: 'POST',
                body: JSON.stringify({ task_ids: [t.id], promote_auto_rule: false }),
              });
              if (res?.workspace) {
                onKanbanWorkspacesChange?.((prev) =>
                  prev.map((w) => (w.id === res.workspace!.id ? res.workspace! : w))
                );
              }
              setNotice(`「${t.title}」を承認して次ステップへ進めました`);
              onRefresh();
            } catch (err: any) {
              setNotice(`承認に失敗しました: ${err?.message || 'error'}`);
            } finally {
              setQuickApprovingId(null);
            }
          };
          return (
            <div
              data-testid={`task-approval-snapshot-${t.id}`}
              className="rounded-lg bg-amber-500/8 border border-amber-500/30 p-2 space-y-1.5 text-[11px]"
            >
              <div className="flex flex-wrap items-center justify-between gap-1">
                <div className="flex flex-wrap items-center gap-1">
                  {snap.env === 'prod' ? (
                    <span className="inline-flex items-center gap-0.5 text-[10px] px-1.5 py-0.5 rounded bg-rose-500/20 border border-rose-500/40 text-rose-200 font-medium">
                      <ShieldAlert className="w-2.5 h-2.5" /> 本番特定
                    </span>
                  ) : snap.env === 'unknown' ? (
                    <span className="inline-flex items-center gap-0.5 text-[10px] px-1.5 py-0.5 rounded bg-amber-500/20 border border-amber-500/40 text-amber-200 font-medium">
                      <AlertTriangle className="w-2.5 h-2.5" /> 環境不明
                    </span>
                  ) : (
                    <span className="inline-flex items-center gap-0.5 text-[10px] px-1.5 py-0.5 rounded bg-emerald-500/15 border border-emerald-500/35 text-emerald-200">
                      {snap.env} 特定済
                    </span>
                  )}
                  {snap.highRisk && snap.env !== 'prod' && (
                    <span className="text-[10px] px-1 py-0.5 rounded bg-rose-500/15 text-rose-300">
                      高リスク
                    </span>
                  )}
                </div>
                {wsId && (
                  <button
                    type="button"
                    data-testid={`task-quick-approve-${t.id}`}
                    disabled={quickApprovingId === t.id}
                    onClick={handleQuickApprove}
                    className="inline-flex items-center gap-1 px-2 py-0.5 rounded bg-emerald-600 hover:bg-emerald-500 disabled:opacity-50 text-white text-[10px] font-medium transition"
                  >
                    <CheckCircle2 className="w-2.5 h-2.5" />
                    {quickApprovingId === t.id ? '承認中...' : '承認して次へ'}
                  </button>
                )}
              </div>
              <div className="space-y-0.5 text-[10px] leading-snug">
                <div className="flex gap-1.5">
                  <span className="text-slate-400 shrink-0 w-11">副作用:</span>
                  <span className={snap.sideEffects ? 'text-slate-200 line-clamp-2' : 'text-slate-500 italic'}>
                    {snap.sideEffects || '未確認（開いて確認）'}
                  </span>
                </div>
                <div className="flex gap-1.5">
                  <span className="text-slate-400 shrink-0 w-11">戻し/BK:</span>
                  <span className={snap.backupPlan ? 'text-slate-200 line-clamp-2' : 'text-slate-500 italic'}>
                    {snap.backupPlan || '未確認'}
                  </span>
                </div>
                {snap.proposedAction && (
                  <div className="flex gap-1.5">
                    <span className="text-slate-400 shrink-0 w-11">対応案:</span>
                    <span className="text-indigo-200 line-clamp-2">{snap.proposedAction}</span>
                  </div>
                )}
                {snap.envEvidence && (
                  <div className="flex gap-1.5">
                    <span className="text-slate-400 shrink-0 w-11">根拠:</span>
                    <span className="text-slate-400 font-mono truncate" title={snap.envEvidence}>
                      {snap.envEvidence}
                    </span>
                  </div>
                )}
              </div>
            </div>
          );
        })()}

        {(automationBadge || t.automation_note) && (
          <div className="space-y-1">
            {automationBadge && <div className="flex flex-wrap items-center gap-1">{automationBadge}</div>}
            {t.automation_note && (
              <div
                className={`text-[11px] px-2 py-1 rounded-md border leading-snug line-clamp-2 ${
                  needsAttn
                    ? 'bg-rose-500/10 border-rose-500/30 text-rose-200'
                    : 'bg-slate-950/70 border-slate-800 text-slate-300'
                }`}
              >
                {t.automation_note}
              </div>
            )}
          </div>
        )}

        {!groupByParent && (t.parent_issue_number || t.parent_issue_title) ? (
          <div className="inline-flex items-center gap-1 text-[10px] px-1.5 py-0.5 rounded bg-slate-800/80 text-indigo-300 max-w-full">
            <Layers className="w-2.5 h-2.5 shrink-0" />
            <span className="truncate">
              {t.parent_issue_number ? `#${t.parent_issue_number} ` : ''}
              {t.parent_issue_title || '親Issue'}
            </span>
          </div>
        ) : null}

        {t.description && <p className="text-[11px] text-slate-400 line-clamp-2">{t.description}</p>}

        <div className="flex flex-wrap items-center justify-between gap-1 pt-1">
          <div className="flex flex-wrap gap-1">
            <span className="text-[10px] px-1.5 py-0.5 rounded bg-indigo-500/15 text-indigo-300 font-mono">
              {t.target_provider}
            </span>
            {t.labels?.map((l) => (
              <span
                key={l}
                className={`text-[10px] px-1.5 py-0.5 rounded border ${labelBadgeClass(
                  l,
                  activeKanbanWorkspace?.label_catalog
                )}`}
              >
                {l}
              </span>
            ))}
          </div>
          {t.active_workspace_id && (
            <span className="inline-flex items-center gap-0.5 text-[10px] text-emerald-400">
              <GitBranch className="w-3 h-3" /> active
            </span>
          )}
        </div>
      </div>
    );
  };

  return (
    <div className="flex flex-col h-full gap-2.5">
      {/* ROW 1: COMPACT WORKSPACE BAR + PRIMARY CTA + OVERFLOW MENU */}
      <div
        data-testid="kanban-workspace-bar"
        className="flex items-center justify-between gap-2 pb-2 border-b border-slate-800/80"
      >
        <div className="flex items-center gap-1 min-w-0 flex-1 overflow-x-auto no-scrollbar">
          <button
            type="button"
            data-testid="kanban-workspace-tab-all"
            onClick={() => selectKanbanWorkspace(null)}
            className={`shrink-0 whitespace-nowrap inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg text-xs transition ${
              !activeKanbanWorkspaceId
                ? 'bg-indigo-600 text-white font-medium shadow-sm shadow-indigo-950/50'
                : 'text-slate-300 hover:bg-slate-800/80 hover:text-white'
            }`}
          >
            <span>All Workspaces</span>
            <span className="text-[10px] px-1.5 rounded-full bg-black/25">{tasks.length}</span>
          </button>

          {kanbanWorkspaces.map((kw) => {
            const active = activeKanbanWorkspaceId === kw.id;
            const stats = workspaceStats[kw.id] ?? { projectCount: 0, taskCount: 0 };
            const tooltipParts = [
              `${stats.projectCount} projects`,
              kw.project_cel ? `Project CEL: ${kw.project_cel}` : '',
              kw.filter_cel ? `Task CEL: ${kw.filter_cel}` : '',
              kw.description || '',
            ].filter(Boolean);
            return (
              <button
                key={kw.id}
                type="button"
                data-testid={`kanban-workspace-tab-${kw.id}`}
                onClick={() => selectKanbanWorkspace(kw)}
                className={`shrink-0 whitespace-nowrap inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg text-xs transition ${
                  active
                    ? 'bg-indigo-600 text-white font-medium shadow-sm shadow-indigo-950/50'
                    : 'text-slate-300 hover:bg-slate-800/80 hover:text-white'
                }`}
                title={tooltipParts.join(' · ') || kw.name}
              >
                <span>{kw.name}</span>
                <span className="text-[10px] px-1.5 rounded-full bg-black/25" title="タスク数">
                  {stats.taskCount}
                </span>
              </button>
            );
          })}

          <button
            type="button"
            data-testid="kanban-new-workspace-btn"
            onClick={() => {
              setEditingWorkspace(null);
              setShowWorkspaceModal(true);
            }}
            title="New Workspace"
            aria-label="New Workspace"
            className="shrink-0 inline-flex items-center gap-1 px-2 py-1 rounded-lg text-xs text-slate-400 hover:text-indigo-300 hover:bg-slate-800/80 transition"
          >
            <Plus className="w-3.5 h-3.5" />
            <span className="hidden sm:inline">Workspace</span>
          </button>
        </div>

        <div className="flex items-center gap-1.5 shrink-0">
          {activeKanbanWorkspace && workspaceDirty && (
            <button
              type="button"
              onClick={handleQuickSaveWorkspaceFilter}
              disabled={busy || Boolean(compiledCEL.error)}
              title="変更をWorkspaceに保存"
              className="inline-flex items-center gap-1 px-2 py-1.5 rounded-lg bg-emerald-600/20 hover:bg-emerald-600/30 border border-emerald-500/40 text-emerald-300 text-xs"
            >
              <Save className="w-3.5 h-3.5" />
              <span className="hidden sm:inline">保存</span>
            </button>
          )}

          <button
            type="button"
            onClick={() => openNewTaskModal()}
            className="inline-flex items-center gap-1 px-2.5 sm:px-3 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium shadow-sm shadow-indigo-950/40 transition"
          >
            <Plus className="w-3.5 h-3.5" />
            <span>New Task</span>
          </button>

          <div className="relative" ref={moreMenuRef}>
            <button
              type="button"
              data-testid="kanban-more-menu-btn"
              aria-label="その他の操作"
              aria-expanded={showMoreMenu}
              aria-haspopup="menu"
              onClick={() => setShowMoreMenu((v) => !v)}
              className={`inline-flex items-center justify-center p-1.5 rounded-lg border text-xs transition ${
                showMoreMenu
                  ? 'bg-slate-800 border-slate-600 text-white'
                  : 'bg-slate-900/90 hover:bg-slate-800 border-slate-800 text-slate-300 hover:text-white'
              }`}
              title="その他の操作"
            >
              <MoreHorizontal className="w-4 h-4" />
            </button>

            {showMoreMenu && (
              <div
                data-testid="kanban-more-menu"
                role="menu"
                className="absolute right-0 mt-1.5 w-52 rounded-xl bg-slate-900 border border-slate-700/90 shadow-xl shadow-black/50 py-1.5 z-40 text-xs"
              >
                {activeKanbanWorkspace && (
                  <>
                    <button
                      type="button"
                      role="menuitem"
                      data-testid="kanban-edit-workspace-btn"
                      onClick={() => {
                        setShowMoreMenu(false);
                        setEditingWorkspace(activeKanbanWorkspace);
                        setShowWorkspaceModal(true);
                      }}
                      className="w-full flex items-center gap-2 px-3 py-2 text-left text-slate-200 hover:bg-slate-800 transition"
                    >
                      <SlidersHorizontal className="w-3.5 h-3.5 text-indigo-400 shrink-0" />
                      <span>Workspace編集</span>
                    </button>
                    <button
                      type="button"
                      role="menuitem"
                      data-testid="kanban-menu-schedules-btn"
                      onClick={() => {
                        setShowMoreMenu(false);
                        setShowScheduleDrawer(true);
                      }}
                      className="w-full flex items-center gap-2 px-3 py-2 text-left text-slate-200 hover:bg-slate-800 transition"
                    >
                      <CalendarClock className="w-3.5 h-3.5 text-emerald-400 shrink-0" />
                      <span>定期スケジュール管理</span>
                    </button>
                  </>
                )}
                <button
                  type="button"
                  role="menuitem"
                  data-testid="kanban-github-sync-btn"
                  disabled={projects.length === 0}
                  onClick={() => {
                    setShowMoreMenu(false);
                    setShowGitHubSync(true);
                  }}
                  className="w-full flex items-center gap-2 px-3 py-2 text-left text-slate-200 hover:bg-slate-800 disabled:opacity-40 transition"
                >
                  <RefreshCw className="w-3.5 h-3.5 text-emerald-400 shrink-0" />
                  <span>GitHub Issues同期</span>
                </button>
                <div className="my-1 border-t border-slate-800" />
                <button
                  type="button"
                  role="menuitem"
                  data-testid="kanban-new-project-btn"
                  onClick={() => {
                    setShowMoreMenu(false);
                    setShowNewProject(true);
                  }}
                  className="w-full flex items-center gap-2 px-3 py-2 text-left text-slate-200 hover:bg-slate-800 transition"
                >
                  <FolderPlus className="w-3.5 h-3.5 text-slate-400 shrink-0" />
                  <span>New Project</span>
                </button>
                <button
                  type="button"
                  role="menuitem"
                  data-testid="kanban-import-projects-btn"
                  onClick={() => {
                    setShowMoreMenu(false);
                    setShowImportProjects(true);
                  }}
                  title="Antigravity / Codex / Claude Code のプロジェクトをインポート"
                  className="w-full flex items-center gap-2 px-3 py-2 text-left text-slate-200 hover:bg-slate-800 transition"
                >
                  <Download className="w-3.5 h-3.5 text-emerald-400 shrink-0" />
                  <span>Import Projects</span>
                </button>
              </div>
            )}
          </div>
        </div>
      </div>

      {/* ROW 2: COMPACT TOOLBAR (SEARCH + FILTER TOGGLE + VIEW + COLLAPSE) */}
      <div data-testid="kanban-toolbar" className="flex items-center gap-1.5">
        <div className="relative flex-1 min-w-0 sm:max-w-xs">
          <Search className="w-3.5 h-3.5 text-slate-500 absolute left-2.5 top-1/2 -translate-y-1/2 pointer-events-none" />
          <input
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder="Filter tasks..."
            className="w-full pl-8 pr-7 py-1.5 bg-slate-900/90 border border-slate-800 rounded-lg text-xs text-slate-200 placeholder:text-slate-500 focus:outline-none focus:border-indigo-500"
          />
          {search && (
            <button
              type="button"
              onClick={() => setSearch('')}
              aria-label="検索をクリア"
              className="absolute right-2 top-1/2 -translate-y-1/2 text-slate-400 hover:text-white"
            >
              <X className="w-3.5 h-3.5" />
            </button>
          )}
        </div>

        <button
          type="button"
          data-testid="kanban-filter-toggle"
          aria-expanded={filterPanelOpen}
          onClick={() => setShowFilterPanel((v) => !v)}
          title="フィルタ・CEL・表示設定"
          className={`shrink-0 inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg text-xs border transition ${
            filterPanelOpen
              ? 'bg-indigo-600/20 border-indigo-500/60 text-indigo-200'
              : activeFilterCount > 0
              ? 'bg-slate-900 border-indigo-500/50 text-indigo-300 hover:bg-slate-800'
              : 'bg-slate-900/90 border-slate-800 text-slate-300 hover:bg-slate-800 hover:text-white'
          }`}
        >
          <Filter className="w-3.5 h-3.5" />
          <span className="hidden sm:inline">Filter</span>
          {compiledCEL.error ? (
            <span className="w-2 h-2 rounded-full bg-rose-400" />
          ) : activeFilterCount > 0 ? (
            <span className="text-[10px] px-1.5 rounded-full bg-indigo-500/30 text-indigo-200 font-mono">
              {activeFilterCount}
            </span>
          ) : null}
        </button>

        {activeKanbanWorkspace && onOpenWorkspaceChat && (
          <button
            type="button"
            data-testid="kanban-open-workspace-chat-btn"
            onClick={() => onOpenWorkspaceChat(activeKanbanWorkspace.id)}
            title="Workspace チャットで AI に自動化を指示"
            className="shrink-0 inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg text-xs border bg-indigo-600/15 hover:bg-indigo-600/25 border-indigo-500/40 text-indigo-200 transition"
          >
            <Sparkles className="w-3.5 h-3.5 shrink-0 text-indigo-400" />
            <span className="hidden sm:inline">Workspace で指示</span>
          </button>
        )}

        {activeKanbanWorkspace && (() => {
          const wsPlaybooks = activeKanbanWorkspace.playbooks || [];
          const activePbCount = wsPlaybooks.filter((pb) => pb.enabled).length;
          return (
            <button
              type="button"
              data-testid="kanban-playbooks-btn"
              onClick={() => setShowPlaybookDrawer(true)}
              title="Playbook（自動化ワークフローと承認ゲート定義）"
              className={`shrink-0 inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg text-xs border transition ${
                activePbCount > 0
                  ? 'bg-indigo-500/10 border-indigo-500/40 text-indigo-200 hover:bg-indigo-500/20'
                  : 'bg-slate-900/90 border-slate-800 text-slate-300 hover:bg-slate-800 hover:text-white'
              }`}
            >
              <Workflow className="w-3.5 h-3.5 shrink-0" />
              <span className="hidden sm:inline">Playbook</span>
              <span className="text-[10px] px-1.5 rounded-full bg-black/25 font-mono">
                {activePbCount}
              </span>
            </button>
          );
        })()}

        {activeKanbanWorkspace && (() => {
          const reviewQueueCount = filteredTasks.filter(
            (t) =>
              t.status === 'in_review' ||
              t.playbook_gate_state === 'waiting_approval' ||
              t.agent_status === 'waiting_permission'
          ).length;
          return (
            <button
              type="button"
              data-testid="kanban-batch-decision-btn"
              onClick={() => setShowBatchDecisionModal(true)}
              title="承認待ちタスクの副作用・バックアップを比較して一括判断"
              className={`shrink-0 inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg text-xs border transition ${
                reviewQueueCount > 0
                  ? 'bg-amber-500/15 border-amber-500/45 text-amber-200 hover:bg-amber-500/25'
                  : 'bg-slate-900/90 border-slate-800 text-slate-400 hover:bg-slate-800 hover:text-white'
              }`}
            >
              <CheckCheck className="w-3.5 h-3.5 shrink-0" />
              <span className="hidden sm:inline">まとめて判断</span>
              <span className="text-[10px] px-1.5 rounded-full bg-black/25 font-mono">
                {reviewQueueCount}
              </span>
            </button>
          );
        })()}

        {activeKanbanWorkspace && (() => {
          const wsSchedules = activeKanbanWorkspace.schedules || [];
          const activeSchedCount = wsSchedules.filter((s) => s.enabled).length;
          return (
            <button
              type="button"
              data-testid="kanban-schedules-btn"
              onClick={() => setShowScheduleDrawer(true)}
              title="定期スケジュールの ON/OFF 切替・実行履歴"
              className={`shrink-0 inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg text-xs border transition ${
                activeSchedCount > 0
                  ? 'bg-emerald-500/10 border-emerald-500/40 text-emerald-200 hover:bg-emerald-500/20'
                  : 'bg-slate-900/90 border-slate-800 text-slate-300 hover:bg-slate-800 hover:text-white'
              }`}
            >
              <CalendarClock className="w-3.5 h-3.5 shrink-0" />
              <span className="hidden sm:inline">スケジュール</span>
              <span className="text-[10px] px-1.5 rounded-full bg-black/25 font-mono">
                {activeSchedCount}/{wsSchedules.length}
              </span>
            </button>
          );
        })()}

        <button
          type="button"
          data-testid="kanban-auto-sessions-btn"
          onClick={() => {
            setShowAutomatedDrawer(true);
            if (unreadAutomatedInScopeCount > 0) {
              onClearAllAutomatedUnread?.(automatedSessionsInScope.map((s) => s.id));
            }
          }}
          title="定期実行・自律実行・Hook などの自動実行ログ（チャット未読ではなくカンバン側で管理）"
          className={`relative shrink-0 inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg text-xs border transition ${
            unreadAutomatedInScopeCount > 0 || runningAutomatedInScopeCount > 0
              ? 'bg-amber-500/15 border-amber-500/45 text-amber-200 hover:bg-amber-500/25'
              : 'bg-slate-900/90 border-slate-800 text-slate-300 hover:bg-slate-800 hover:text-white'
          }`}
        >
          <Bot className="w-3.5 h-3.5 shrink-0 text-amber-400" />
          <span className="hidden sm:inline">自動実行</span>
          <span className="text-[10px] px-1.5 rounded-full bg-black/25 font-mono">
            {automatedSessionsInScope.length}
          </span>
          {unreadAutomatedInScopeCount > 0 ? (
            <span
              data-testid="kanban-auto-unread-dot"
              title={`新着の自動実行完了が ${unreadAutomatedInScopeCount} 件あります`}
              className="absolute -right-0.5 -top-0.5 w-2.5 h-2.5 rounded-full bg-amber-400 ring-2 ring-slate-950 shadow-[0_0_8px_rgba(251,191,36,0.75)]"
            />
          ) : runningAutomatedInScopeCount > 0 ? (
            <span
              title={`自動実行が ${runningAutomatedInScopeCount} 件稼働中`}
              className="w-1.5 h-1.5 rounded-full bg-amber-400 animate-pulse shrink-0"
            />
          ) : null}
        </button>

        <div className="flex-1 hidden sm:block" />

        {projects.length > 0 && viewMode === 'kanban' && !groupByParent && (
          <div className="flex items-center gap-1 shrink-0">
            {collapsedCount > 0 && !allColumnsCollapsed && (
              <button
                type="button"
                onClick={expandAllColumns}
                data-testid="kanban-expand-all"
                className="inline-flex items-center gap-1 px-2 py-1.5 rounded-lg bg-slate-900/90 hover:bg-slate-800 text-slate-300 hover:text-white text-xs border border-slate-800 transition"
                title="すべてのカラムを展開"
              >
                <ChevronsUpDown className="w-3.5 h-3.5 text-indigo-400" />
                <span className="sr-only sm:not-sr-only">すべて展開 ({collapsedCount})</span>
              </button>
            )}
            <button
              type="button"
              onClick={allColumnsCollapsed ? expandAllColumns : collapseAllColumns}
              data-testid="kanban-toggle-all"
              className="inline-flex items-center gap-1 px-2 py-1.5 rounded-lg bg-slate-900/90 hover:bg-slate-800 text-slate-300 hover:text-white text-xs border border-slate-800 transition"
              title={allColumnsCollapsed ? 'すべてのカラムを展開' : 'すべてのカラムを折りたたむ'}
            >
              {allColumnsCollapsed ? (
                <>
                  <ChevronsUpDown className="w-3.5 h-3.5 text-indigo-400" />
                  <span className="sr-only sm:not-sr-only">すべて展開</span>
                </>
              ) : (
                <>
                  <ChevronsDownUp className="w-3.5 h-3.5 text-slate-400" />
                  <span className="sr-only sm:not-sr-only">すべて折りたたむ</span>
                </>
              )}
            </button>
          </div>
        )}

        <div className="flex bg-slate-900/90 p-0.5 rounded-lg border border-slate-800 shrink-0">
          <button
            type="button"
            aria-label="Kanban"
            title="Kanban"
            onClick={() => setViewMode('kanban')}
            className={`inline-flex items-center gap-1 px-2 py-1 rounded-md text-xs transition ${
              viewMode === 'kanban' ? 'bg-indigo-600 text-white font-medium' : 'text-slate-400 hover:text-white'
            }`}
          >
            <LayoutGrid className="w-3.5 h-3.5" />
            <span className="hidden sm:inline">Kanban</span>
          </button>
          <button
            type="button"
            aria-label="Task List"
            title="Task List"
            onClick={() => setViewMode('list')}
            className={`inline-flex items-center gap-1 px-2 py-1 rounded-md text-xs transition ${
              viewMode === 'list' ? 'bg-indigo-600 text-white font-medium' : 'text-slate-400 hover:text-white'
            }`}
          >
            <List className="w-3.5 h-3.5" />
            <span className="hidden sm:inline">Task List</span>
          </button>
        </div>
      </div>

      {/* SLIM INLINE AGENT AUTOMATION STATUS STRIP (ONLY WHEN ACTIVE) */}
      {projects.length > 0 && hasAutomationActivity && (
        <div
          data-testid="kanban-automation-summary"
          className="flex items-center gap-1.5 overflow-x-auto no-scrollbar text-[11px]"
        >
          {automationStats.working > 0 && (
            <button
              type="button"
              data-testid="kanban-summary-working"
              onClick={() =>
                setCelFilter((prev) =>
                  prev.trim() === '(status in ["in_progress", "applying", "investigating"] || agent_status == "running") && !needs_attention'
                    ? ''
                    : '(status in ["in_progress", "applying", "investigating"] || agent_status == "running") && !needs_attention'
                )
              }
              className="shrink-0 inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-indigo-500/15 hover:bg-indigo-500/25 border border-indigo-500/35 text-indigo-200 transition"
              title="エージェント作業中のタスクのみ表示"
            >
              <Loader2 className="w-3 h-3 animate-spin" />
              <span>作業中</span>
              <span className="font-mono font-semibold">{automationStats.working}</span>
            </button>
          )}
          {automationStats.needsAttention > 0 && (
            <button
              type="button"
              data-testid="kanban-summary-needs-attention"
              onClick={() =>
                setCelFilter((prev) =>
                  prev.trim() === 'needs_attention' ? '' : 'needs_attention'
                )
              }
              className="shrink-0 inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-rose-500/20 hover:bg-rose-500/30 border border-rose-500/50 text-rose-200 font-medium transition"
              title="エージェントが処理できなかった・承認待ち・要対応タスクのみ表示"
            >
              <AlertTriangle className="w-3 h-3" />
              <span>未処理・要対応</span>
              <span className="font-mono font-semibold">{automationStats.needsAttention}</span>
            </button>
          )}
          {automationStats.waitingPermission > 0 && (
            <button
              type="button"
              data-testid="kanban-summary-waiting-permission"
              onClick={() =>
                setCelFilter((prev) =>
                  prev.trim() === 'agent_status == "waiting_permission"'
                    ? ''
                    : 'agent_status == "waiting_permission"'
                )
              }
              className="shrink-0 inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-amber-500/20 hover:bg-amber-500/30 border border-amber-500/50 text-amber-200 font-medium transition"
              title="承認・回答待ちのエージェントタスクのみ表示"
            >
              <ShieldAlert className="w-3 h-3" />
              <span>承認待ち</span>
              <span className="font-mono font-semibold">{automationStats.waitingPermission}</span>
            </button>
          )}
          {automationStats.inReview > 0 && (
            <button
              type="button"
              data-testid="kanban-summary-in-review"
              onClick={() =>
                setCelFilter((prev) =>
                  prev.trim() === 'status in ["in_review", "verifying", "mitigated"]'
                    ? ''
                    : 'status in ["in_review", "verifying", "mitigated"]'
                )
              }
              className="shrink-0 inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-amber-500/10 hover:bg-amber-500/20 border border-amber-500/35 text-amber-200 transition"
              title="レビュー・検証待ちタスクのみ表示"
            >
              <Eye className="w-3 h-3" />
              <span>レビュー待ち</span>
              <span className="font-mono font-semibold">{automationStats.inReview}</span>
            </button>
          )}
          {celFilter.trim() && (
            <button
              type="button"
              onClick={() => setCelFilter('')}
              className="shrink-0 text-[11px] text-slate-400 hover:text-white px-1"
            >
              解除
            </button>
          )}
        </div>
      )}

      {/* ACTIVE FILTER CHIPS (WHEN FILTER PANEL IS COLLAPSED) */}
      {!filterPanelOpen && activeFilterCount > 0 && (
        <div
          data-testid="kanban-active-filters"
          className="flex flex-wrap items-center gap-1.5 text-[11px]"
        >
          {projectFilterId && (
            <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-sky-500/15 border border-sky-500/40 text-sky-200">
              <span>Project: {projectById.get(projectFilterId)?.name || projectFilterId}</span>
              <button
                type="button"
                data-testid="kanban-active-filter-project-clear"
                onClick={() => setProjectFilterId('')}
                aria-label="プロジェクトフィルタを解除"
                className="text-sky-300/80 hover:text-white"
              >
                <X className="w-3 h-3" />
              </button>
            </span>
          )}
          {priorityFilter && (
            <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-slate-800/90 border border-slate-700 text-slate-200">
              <span>Priority: {priorityFilter}</span>
              <button
                type="button"
                data-testid="kanban-active-filter-priority-clear"
                onClick={() => setPriorityFilter('')}
                aria-label="優先度フィルタを解除"
                className="text-slate-400 hover:text-white"
              >
                <X className="w-3 h-3" />
              </button>
            </span>
          )}
          {groupByParent && (
            <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-emerald-500/15 border border-emerald-500/35 text-emerald-200">
              <Layers className="w-3 h-3" />
              <span>親Issue集約</span>
              <button
                type="button"
                data-testid="kanban-active-filter-group-clear"
                onClick={() => setGroupByParent(false)}
                aria-label="親Issue集約を解除"
                className="text-emerald-300/80 hover:text-white"
              >
                <X className="w-3 h-3" />
              </button>
            </span>
          )}
          {celFilter.trim() && (
            <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-indigo-500/15 border border-indigo-500/35 text-indigo-200 max-w-full">
              <Filter className="w-3 h-3 shrink-0" />
              <span className="font-mono truncate max-w-[220px] sm:max-w-[360px]">{celFilter.trim()}</span>
              <button
                type="button"
                data-testid="kanban-active-filter-cel-clear"
                onClick={() => setCelFilter('')}
                aria-label="CELフィルタを解除"
                className="text-indigo-300/80 hover:text-white shrink-0"
              >
                <X className="w-3 h-3" />
              </button>
            </span>
          )}
        </div>
      )}

      {/* COLLAPSIBLE FILTER, CEL & WORKSPACE SCOPE PANEL */}
      {filterPanelOpen && (
        <div
          data-testid="kanban-filter-panel"
          className="p-2.5 rounded-xl bg-slate-900/75 border border-slate-800/90 space-y-2.5 text-xs"
        >
          <div className="flex flex-wrap items-center gap-1.5">
            {workspaceScopedProjects.length > 0 && (
              <SearchableProjectSelect
                variant="compact"
                allowEmpty
                emptyLabel="All Projects"
                ariaLabel="プロジェクトフィルタ"
                selectTestId="kanban-project-filter"
                searchToggleTestId="kanban-project-filter-search-toggle"
                searchInputTestId="kanban-project-filter-search-input"
                popoverTestId="kanban-project-filter-popover"
                optionTestIdPrefix="kanban-project-filter-option"
                options={kanbanFilterProjectOptions}
                value={projectFilterId}
                onChange={setProjectFilterId}
                agents={agents}
              />
            )}

            <select
              aria-label="優先度フィルタ"
              value={priorityFilter}
              onChange={(e) => setPriorityFilter(e.target.value)}
              className="bg-slate-950/80 border border-slate-800 rounded-lg px-2.5 py-1.5 text-xs text-slate-300"
            >
              <option value="">All Priorities</option>
              <option value="urgent">Urgent</option>
              <option value="high">High</option>
              <option value="medium">Medium</option>
              <option value="low">Low</option>
            </select>

            <label className="inline-flex items-center gap-1 bg-slate-950/80 border border-slate-800 rounded-lg px-2 py-1 text-xs text-slate-300">
              <ArrowUpDown className="w-3 h-3 text-indigo-400" />
              <select
                aria-label="カラム内並び順"
                data-testid="kanban-sort-mode-select"
                value={sortMode}
                onChange={(e) => setSortMode(e.target.value === 'priority' ? 'priority' : 'position')}
                className="bg-transparent text-xs text-slate-200 focus:outline-none"
              >
                <option value="position">手動順</option>
                <option value="priority">優先度順</option>
              </select>
            </label>

            <button
              type="button"
              data-testid="kanban-group-by-parent-toggle"
              aria-pressed={groupByParent}
              onClick={() => setGroupByParent((v) => !v)}
              className={`inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg text-xs font-medium border transition ${
                groupByParent
                  ? 'bg-emerald-600/25 border-emerald-500/60 text-emerald-200'
                  : 'bg-slate-950/80 hover:bg-slate-800 border-slate-800 text-slate-300'
              }`}
            >
              <Layers className="w-3.5 h-3.5" /> 親Issue集約
            </button>

            <button
              type="button"
              data-testid="kanban-cel-autogen-toggle"
              onClick={() => setShowCelBuilder((v) => !v)}
              className={`inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg text-xs font-medium border transition ${
                showCelBuilder
                  ? 'bg-indigo-600 border-indigo-500 text-white'
                  : 'bg-slate-950/80 hover:bg-slate-800 border-indigo-500/40 text-indigo-300'
              }`}
            >
              <Sparkles className="w-3.5 h-3.5" /> CEL自動生成
            </button>

            <a
              href={CEL_DOCS_URL}
              target="_blank"
              rel="noreferrer"
              data-testid="kanban-cel-docs-link"
              title="利用可能なCEL式のドキュメントを開く"
              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg text-xs bg-slate-950/80 hover:bg-slate-800 border border-slate-800 text-slate-300 hover:text-indigo-300 transition"
            >
              <BookOpen className="w-3.5 h-3.5" />
              <span>CEL Docs</span>
              <ExternalLink className="w-3 h-3 opacity-70" />
            </a>
          </div>

          <div className="space-y-2">
            <div className="relative">
              <Filter className="w-3.5 h-3.5 text-indigo-400 absolute left-2.5 top-1/2 -translate-y-1/2" />
              <input
                data-testid="kanban-cel-input"
                value={celFilter}
                onChange={(e) => setCelFilter(e.target.value)}
                placeholder='CELフィルタ (例: "bug" in labels && !("wontfix" in labels))'
                className={`w-full pl-8 pr-8 py-1.5 bg-slate-950/80 border rounded-lg text-xs font-mono text-slate-100 focus:outline-none ${
                  compiledCEL.error
                    ? 'border-rose-500 focus:border-rose-400'
                    : celFilter.trim()
                    ? 'border-indigo-500/70'
                    : 'border-slate-800 focus:border-indigo-500'
                }`}
              />
              {celFilter && (
                <button
                  type="button"
                  data-testid="kanban-cel-clear"
                  onClick={() => setCelFilter('')}
                  className="absolute right-2 top-1/2 -translate-y-1/2 text-slate-400 hover:text-white"
                  title="CELフィルタをクリア"
                >
                  <X className="w-3.5 h-3.5" />
                </button>
              )}
            </div>

            {compiledCEL.error && (
              <div
                data-testid="kanban-cel-error"
                className="px-3 py-1.5 rounded-lg bg-rose-500/10 border border-rose-500/30 text-rose-300 text-xs font-mono"
              >
                CELエラー: {compiledCEL.error}
              </div>
            )}

            {showCelBuilder && (
              <KanbanCelBuilder tasks={workspaceScopedTasks} value={celFilter} onChange={setCelFilter} />
            )}
          </div>

          {projects.length > 0 && (
            <div
              data-testid="kanban-workspace-scope"
              className="space-y-1.5 pt-2 border-t border-slate-800/80"
            >
              <div className="flex flex-wrap items-center justify-between gap-1.5">
                <div className="flex flex-wrap items-center gap-1.5 min-w-0">
                  <span className="text-[11px] font-medium text-slate-400 shrink-0">
                    包含プロジェクト ({workspaceScopedProjects.length}/{projects.length}):
                  </span>
                  {workspaceScopedProjects.length > 6 && (
                    <div className="relative">
                      <Search className="w-3 h-3 text-slate-500 absolute left-2 top-1/2 -translate-y-1/2 pointer-events-none" />
                      <input
                        type="text"
                        data-testid="kanban-scope-project-search"
                        aria-label="包含プロジェクトを絞り込み"
                        value={scopeProjectSearch}
                        onChange={(e) => setScopeProjectSearch(e.target.value)}
                        placeholder="プロジェクト絞り込み..."
                        className="bg-slate-950 border border-slate-800 rounded-md pl-6 pr-6 py-0.5 text-[11px] text-slate-200 placeholder:text-slate-500 focus:outline-none focus:border-indigo-500 w-36"
                      />
                      {scopeProjectSearch && (
                        <button
                          type="button"
                          onClick={() => setScopeProjectSearch('')}
                          aria-label="包含プロジェクト検索をクリア"
                          className="absolute right-1.5 top-1/2 -translate-y-1/2 text-slate-400 hover:text-white"
                        >
                          <X className="w-3 h-3" />
                        </button>
                      )}
                    </div>
                  )}
                  {workspaceScopedProjects.length === 0 ? (
                    <span className="text-[11px] text-amber-300">
                      一致するプロジェクトがありません
                    </span>
                  ) : filteredScopeProjects.length === 0 ? (
                    <span className="text-[11px] text-slate-500">
                      絞り込み条件に一致するプロジェクトがありません
                    </span>
                  ) : (
                    filteredScopeProjects.map((p) => {
                      const remoteDisplay = extractRemoteDisplay(p.repo_url);
                      const isSelected = projectFilterId === p.id;
                      return (
                        <button
                          key={p.id}
                          type="button"
                          data-testid={`kanban-scope-project-${p.id}`}
                          aria-pressed={isSelected}
                          onClick={() => {
                            if (projectFilterId !== p.id) {
                              recordProjectUsage(p.id);
                            }
                            setProjectFilterId((prev) => (prev === p.id ? '' : p.id));
                          }}
                          className={`inline-flex items-center gap-1 px-2 py-0.5 rounded-full border text-[11px] transition ${
                            isSelected
                              ? 'bg-indigo-600/30 border-indigo-400 text-white font-medium'
                              : 'bg-sky-500/10 hover:bg-sky-500/20 border-sky-500/30 text-sky-200'
                          }`}
                          title={`${[p.repo_path, p.repo_url].filter(Boolean).join(' · ') || p.name} (クリックで絞り込み)`}
                        >
                          <span>{p.name}</span>
                          {remoteDisplay && (
                            <span className="font-mono text-[10px] text-emerald-300/90">({remoteDisplay})</span>
                          )}
                        </button>
                      );
                    })
                  )}
                  {projectFilterId && (
                    <button
                      type="button"
                      onClick={() => setProjectFilterId('')}
                      className="text-[11px] text-slate-400 hover:text-white px-1"
                    >
                      すべて表示
                    </button>
                  )}
                </div>
                {activeKanbanWorkspace?.project_cel && (
                  <button
                    type="button"
                    onClick={() => {
                      setEditingWorkspace(activeKanbanWorkspace);
                      setShowWorkspaceModal(true);
                    }}
                    className="inline-flex items-center gap-1 px-2 py-0.5 rounded bg-indigo-500/15 hover:bg-indigo-500/25 border border-indigo-500/30 text-[11px] font-mono text-indigo-300 max-w-full truncate"
                    title="Project CEL を編集"
                  >
                    <span>Project CEL:</span>
                    <span className="truncate">{activeKanbanWorkspace.project_cel}</span>
                  </button>
                )}
              </div>
            </div>
          )}
        </div>
      )}

      {notice && (
        <div className="p-2.5 rounded-lg bg-emerald-500/10 border border-emerald-500/30 text-emerald-300 text-xs flex justify-between">
          <span>{notice}</span>
          <button onClick={() => setNotice('')}>✕</button>
        </div>
      )}

      {error && (
        <div className="p-2.5 rounded-lg bg-rose-500/10 border border-rose-500/30 text-rose-300 text-xs flex justify-between">
          <span>{error}</span>
          <button onClick={() => setError('')}>✕</button>
        </div>
      )}

      {projects.length === 0 && (
        <div className="p-8 text-center rounded-xl border border-dashed border-slate-800 bg-slate-900/40 space-y-3">
          <div className="text-slate-200 font-medium">Create your first Project to start orchestrating agents</div>
          <p className="text-xs text-slate-400 max-w-md mx-auto">
            Each project links a repository on your mTLS-connected Agent to coding agent sessions and Kanban cards.
          </p>
          <div className="flex flex-wrap items-center justify-center gap-2">
            <button
              onClick={() => setShowImportProjects(true)}
              className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-medium"
            >
              <Download className="w-4 h-4" /> Import from Antigravity / Codex
            </button>
            <button
              onClick={() => setShowNewProject(true)}
              className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium"
            >
              <FolderPlus className="w-4 h-4" /> Create First Project
            </button>
          </div>
        </div>
      )}

      {/* KANBAN BOARD VIEW - FLAT */}
      {projects.length > 0 && viewMode === 'kanban' && !groupByParent && (
        <div
          data-testid="kanban-board"
          className="flex flex-col lg:flex-row gap-3 flex-1 min-h-0 overflow-x-auto pb-2"
        >
          {activeColumns.map((col) => {
            const colTasks = sortTasksForColumn(
              filteredTasks.filter((t) => taskMatchesColumn(col, t)),
              sortMode
            );
            const targetStatus = inferStatusFromColumn(col);
            const isCollapsed = Boolean(collapsedColumns[col.id]);
            const isDragTarget = dragOverCol === col.id && dragTaskId !== null && targetStatus !== null;
            return (
              <div
                key={col.id}
                data-testid={`kanban-col-${col.id}`}
                data-collapsed={isCollapsed ? 'true' : 'false'}
                onDragOver={(e) => {
                  if (!targetStatus) return;
                  e.preventDefault();
                  if (dragOverCol !== col.id) setDragOverCol(col.id);
                }}
                onDragLeave={(e) => {
                  if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
                    setDragOverCol((prev) => (prev === col.id ? null : prev));
                  }
                }}
                onDrop={() => {
                  if (dragTaskId && targetStatus) {
                    handleMove(dragTaskId, targetStatus);
                    setDragTaskId(null);
                  }
                  setDragOverCol(null);
                }}
                className={`flex flex-col rounded-xl border ${col.accent} transition-colors duration-150 ${
                  isDragTarget
                    ? 'ring-2 ring-indigo-500/70 bg-indigo-500/10'
                    : isCollapsed
                    ? 'bg-slate-900/35 hover:bg-slate-900/65'
                    : 'bg-slate-900/50'
                } ${
                  isCollapsed
                    ? 'lg:w-12 lg:flex-none lg:min-h-[340px]'
                    : 'lg:flex-1 lg:min-w-[180px] xl:min-w-[210px] min-h-[140px] lg:min-h-[340px] p-2.5 gap-2'
                }`}
              >
                {isCollapsed ? (
                  <button
                    type="button"
                    onClick={() => toggleColumnCollapsed(col.id)}
                    aria-expanded={false}
                    aria-controls={`kanban-col-body-${col.id}`}
                    aria-label={`${col.label} を展開 (${colTasks.length}件)`}
                    title={`${col.label} を展開 (${colTasks.length}件)`}
                    data-testid={`kanban-col-toggle-${col.id}`}
                    className="w-full h-full flex flex-row lg:flex-col items-center justify-between lg:justify-start gap-2 px-3 py-2 lg:px-1.5 lg:py-3 text-left cursor-pointer rounded-xl focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500"
                  >
                    <span className="inline-flex lg:flex-col items-center gap-2 min-w-0">
                      <ChevronRight className="w-3.5 h-3.5 text-slate-400 shrink-0" />
                      <span className="hidden lg:inline-flex text-[11px] px-1.5 py-0.5 rounded-full bg-slate-800 text-slate-300 shrink-0">
                        {colTasks.length}
                      </span>
                      <span className="text-xs font-semibold text-slate-300 lg:[writing-mode:vertical-rl] lg:tracking-wide whitespace-nowrap">
                        {col.label}
                      </span>
                    </span>
                    <span className="lg:hidden text-[11px] px-1.5 py-0.5 rounded-full bg-slate-800 text-slate-300 shrink-0">
                      {colTasks.length}
                    </span>
                  </button>
                ) : (
                  <>
                    <div className="flex items-center justify-between gap-1 px-1 pb-1 border-b border-slate-800/80">
                      <button
                        type="button"
                        onClick={() => toggleColumnCollapsed(col.id)}
                        aria-expanded={true}
                        aria-controls={`kanban-col-body-${col.id}`}
                        aria-label={`${col.label} を折りたたむ`}
                        title={`${col.label} を折りたたむ`}
                        data-testid={`kanban-col-toggle-${col.id}`}
                        className="flex items-center gap-1.5 min-w-0 flex-1 text-left group py-0.5 rounded hover:text-white focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500"
                      >
                        <ChevronDown className="w-3.5 h-3.5 text-slate-400 group-hover:text-slate-200 shrink-0 transition-colors" />
                        <span className={`w-2 h-2 rounded-full shrink-0 ${dotClassForColor(col.color)}`} />
                        <span className="text-xs font-semibold text-slate-200 group-hover:text-white truncate">
                          {col.label}
                        </span>
                      </button>
                      {col.hooks.filter((h) => h.enabled).length > 0 && (
                        <span
                          data-testid={`kanban-col-hooks-badge-${col.id}`}
                          title={`進入時 Hook (${col.hooks
                            .filter((h) => h.enabled)
                            .map((h) => h.name)
                            .join(', ')})`}
                          className="inline-flex items-center gap-0.5 text-[10px] font-mono px-1.5 py-0.5 rounded-full bg-amber-500/15 border border-amber-500/40 text-amber-300 shrink-0"
                        >
                          <Zap className="w-2.5 h-2.5" />
                          {col.hooks.filter((h) => h.enabled).length}
                        </span>
                      )}
                      {col.id === 'in_review' && activeKanbanWorkspace && colTasks.length > 0 && (
                        <button
                          type="button"
                          onClick={(e) => {
                            e.stopPropagation();
                            setShowBatchDecisionModal(true);
                          }}
                          title="この列の確認待ちタスクを一覧比較してまとめて判断"
                          className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-amber-500/15 hover:bg-amber-500/25 border border-amber-500/35 text-amber-200 text-[10px] shrink-0 transition"
                        >
                          <CheckCheck className="w-2.5 h-2.5" />
                          まとめて判断
                        </button>
                      )}
                      <span className="text-[11px] px-1.5 py-0.5 rounded-full bg-slate-800 text-slate-400 shrink-0">
                        {colTasks.length}
                      </span>
                    </div>
                    <div
                      id={`kanban-col-body-${col.id}`}
                      data-testid={`kanban-col-body-${col.id}`}
                      className="flex-1 space-y-2 overflow-y-auto"
                    >
                      {colTasks.map(renderTaskCard)}
                    </div>
                  </>
                )}
              </div>
            );
          })}
        </div>
      )}

      {/* KANBAN BOARD VIEW - PARENT ISSUE AGGREGATED SWIMLANES */}
      {projects.length > 0 && viewMode === 'kanban' && groupByParent && (
        <div data-testid="kanban-parent-board" className="space-y-4 pb-4">
          {parentGroups.length === 0 ? (
            <div className="p-8 text-center rounded-xl border border-dashed border-slate-800 text-slate-500 text-xs">
              条件に一致するタスクがありません。
            </div>
          ) : (
            parentGroups.map((group) => {
              const isCollapsed = Boolean(collapsedParentGroups[group.key]);
              return (
                <div
                  key={group.key}
                  data-testid={`parent-group-${group.key}`}
                  className="rounded-xl border border-slate-800 bg-slate-900/45 overflow-hidden"
                >
                  {/* Parent Issue Group Header */}
                  <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-2.5 bg-slate-900/90 border-b border-slate-800">
                    <div className="flex items-center gap-2 min-w-0">
                      <button
                        type="button"
                        data-testid={`parent-group-toggle-${group.key}`}
                        onClick={() =>
                          setCollapsedParentGroups((prev) => ({ ...prev, [group.key]: !prev[group.key] }))
                        }
                        className="p-1 rounded hover:bg-slate-800 text-slate-400 hover:text-white"
                      >
                        {isCollapsed ? <ChevronRight className="w-4 h-4" /> : <ChevronDown className="w-4 h-4" />}
                      </button>
                      <Layers className={`w-4 h-4 shrink-0 ${group.isStandalone ? 'text-slate-500' : 'text-indigo-400'}`} />
                      {group.issueNumber && (
                        <span className="text-xs font-mono px-1.5 py-0.5 rounded bg-indigo-500/20 text-indigo-300 shrink-0">
                          #{group.issueNumber}
                        </span>
                      )}
                      {group.parentTask ? (
                        <button
                          type="button"
                          onClick={() => onSelectTask(group.parentTask!)}
                          className="text-sm font-semibold text-white hover:text-indigo-300 truncate text-left"
                        >
                          {group.title}
                        </button>
                      ) : (
                        <span className="text-sm font-semibold text-slate-200 truncate">{group.title}</span>
                      )}
                      {group.issueUrl && (
                        <a
                          href={group.issueUrl}
                          target="_blank"
                          rel="noreferrer"
                          className="text-slate-400 hover:text-indigo-300 shrink-0"
                          title="GitHub Issue を開く"
                        >
                          <ExternalLink className="w-3.5 h-3.5" />
                        </a>
                      )}
                    </div>

                    <div className="flex flex-wrap items-center gap-3">
                      <div className="flex items-center gap-2">
                        <div className="w-24 h-1.5 rounded-full bg-slate-800 overflow-hidden">
                          <div
                            className="h-full bg-emerald-500 transition-all duration-200"
                            style={{ width: `${group.progressPercent}%` }}
                          />
                        </div>
                        <span className="text-xs font-mono text-emerald-300">
                          {group.doneCount}/{group.totalCount} ({group.progressPercent}%)
                        </span>
                      </div>
                      {!group.isStandalone && (
                        <button
                          type="button"
                          onClick={() =>
                            openNewTaskModal({
                              taskId: group.parentTask?.id,
                              issueNum: group.issueNumber,
                              issueTitle: group.title,
                              projectId: group.parentTask?.project_id || group.children[0]?.project_id,
                            })
                          }
                          className="inline-flex items-center gap-1 px-2 py-1 rounded bg-slate-800 hover:bg-slate-700 text-slate-300 text-[11px]"
                        >
                          <Plus className="w-3 h-3" /> 子タスク追加
                        </button>
                      )}
                    </div>
                  </div>

                  {/* Swimlane Columns */}
                  {!isCollapsed && (
                    <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-5 gap-2.5 p-3">
                      {activeColumns.map((col) => {
                        const laneKey = `${group.key}:${col.id}`;
                        const colTasks = sortTasksForColumn(
                          group.children.filter((t) => taskMatchesColumn(col, t)),
                          sortMode
                        );
                        const targetStatus = inferStatusFromColumn(col);
                        const isDragTarget = dragOverCol === laneKey && dragTaskId !== null && targetStatus !== null;
                        return (
                          <div
                            key={col.id}
                            data-testid={`parent-lane-col-${col.id}`}
                            onDragOver={(e) => {
                              if (!targetStatus) return;
                              e.preventDefault();
                              if (dragOverCol !== laneKey) setDragOverCol(laneKey);
                            }}
                            onDragLeave={(e) => {
                              if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
                                setDragOverCol((prev) => (prev === laneKey ? null : prev));
                              }
                            }}
                            onDrop={() => {
                              if (dragTaskId && targetStatus) {
                                handleMove(dragTaskId, targetStatus);
                                setDragTaskId(null);
                              }
                              setDragOverCol(null);
                            }}
                            className={`rounded-lg border ${col.accent} p-2 min-h-[110px] space-y-2 transition-colors ${
                              isDragTarget ? 'ring-2 ring-indigo-500/70 bg-indigo-500/10' : 'bg-slate-950/50'
                            }`}
                          >
                            <div className="flex items-center justify-between text-[11px] text-slate-400 px-1 pb-1 border-b border-slate-800/70">
                              <span className="font-medium text-slate-300">{col.label}</span>
                              <span className="px-1.5 rounded-full bg-slate-800 text-[10px]">{colTasks.length}</span>
                            </div>
                            <div className="space-y-2">{colTasks.map(renderTaskCard)}</div>
                          </div>
                        );
                      })}
                    </div>
                  )}
                </div>
              );
            })
          )}
        </div>
      )}

      {/* TASK LIST VIEW */}
      {projects.length > 0 && viewMode === 'list' && (
        <div className="rounded-xl border border-slate-800 bg-slate-900/50 overflow-hidden">
          <div className="overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead className="bg-slate-900 text-slate-400 border-b border-slate-800">
                <tr>
                  <th className="px-4 py-2.5 font-medium">Task</th>
                  <th className="px-4 py-2.5 font-medium">Status</th>
                  <th className="px-4 py-2.5 font-medium">Priority</th>
                  <th className="px-4 py-2.5 font-medium">Provider</th>
                  <th className="px-4 py-2.5 font-medium text-right">Actions</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-800/80">
                {groupByParent
                  ? parentGroups.map((group) => (
                      <Fragment key={group.key}>
                        <tr
                          data-testid={`parent-list-group-${group.key}`}
                          className="bg-slate-900/90 text-slate-200 font-medium"
                        >
                          <td colSpan={5} className="px-4 py-2">
                            <div className="flex items-center justify-between gap-2">
                              <div className="flex items-center gap-2">
                                <Layers className="w-3.5 h-3.5 text-indigo-400" />
                                {group.issueNumber && (
                                  <span className="font-mono text-[11px] px-1.5 py-0.5 rounded bg-indigo-500/20 text-indigo-300">
                                    #{group.issueNumber}
                                  </span>
                                )}
                                <span>{group.title}</span>
                              </div>
                              <span className="font-mono text-[11px] text-emerald-300">
                                {group.doneCount}/{group.totalCount} ({group.progressPercent}%)
                              </span>
                            </div>
                          </td>
                        </tr>
                        {group.children.map((t) => (
                          <tr
                            key={t.id}
                            onClick={() => onSelectTask(t)}
                            className="hover:bg-slate-800/40 cursor-pointer"
                          >
                            <td className="px-4 py-3 pl-9">
                              <div className="flex items-center gap-1.5 font-medium text-slate-100">
                                {projects.length > 1 && projectById.get(t.project_id) && (
                                  <span className="text-[10px] font-mono px-1.5 py-0.5 rounded bg-slate-800 text-sky-300 border border-slate-700/70 shrink-0">
                                    {projectById.get(t.project_id)!.name}
                                  </span>
                                )}
                                <span>
                                  {t.github_issue_number ? `#${t.github_issue_number} ` : ''}
                                  {t.title}
                                </span>
                              </div>
                              {t.description && <div className="text-slate-500 truncate max-w-md">{t.description}</div>}
                            </td>
                            <td className="px-4 py-3" onClick={(e) => e.stopPropagation()}>
                              <select
                                value={t.status}
                                onChange={(e) => handleMove(t.id, e.target.value as TaskStatus)}
                                className="bg-slate-950 border border-slate-700 rounded px-2 py-1 text-xs"
                              >
                                {statusOptionsWithCurrent(t.status).map((c) => (
                                  <option key={c.id} value={c.id}>
                                    {c.label}
                                  </option>
                                ))}
                              </select>
                            </td>
                            <td className="px-4 py-3">
                              <span className={`px-2 py-0.5 rounded capitalize ${PRIORITY_BADGE[t.priority]}`}>
                                {t.priority}
                              </span>
                            </td>
                            <td className="px-4 py-3 font-mono text-indigo-300">{t.target_provider}</td>
                            <td className="px-4 py-3 text-right" onClick={(e) => e.stopPropagation()}>
                              <div className="inline-flex items-center gap-1.5">
                                <button
                                  onClick={() => openEditForTask(t)}
                                  className="p-1 rounded text-slate-400 hover:text-indigo-300"
                                  title="編集"
                                >
                                  <Pencil className="w-3.5 h-3.5" />
                                </button>
                                <button
                                  onClick={() => handleStartAttempt(t)}
                                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded bg-indigo-600 hover:bg-indigo-500 text-white"
                                >
                                  <Play className="w-3 h-3" /> Run
                                </button>
                                <button
                                  onClick={() => handleDeleteTask(t.id)}
                                  className="p-1 rounded text-slate-500 hover:text-rose-400"
                                >
                                  <Trash2 className="w-3.5 h-3.5" />
                                </button>
                              </div>
                            </td>
                          </tr>
                        ))}
                      </Fragment>
                    ))
                  : filteredTasks.map((t) => (
                      <tr
                        key={t.id}
                        onClick={() => onSelectTask(t)}
                        className="hover:bg-slate-800/40 cursor-pointer"
                      >
                        <td className="px-4 py-3">
                          <div className="flex items-center gap-1.5 font-medium text-slate-100">
                            {projects.length > 1 && projectById.get(t.project_id) && (
                              <span className="text-[10px] font-mono px-1.5 py-0.5 rounded bg-slate-800 text-sky-300 border border-slate-700/70 shrink-0">
                                {projectById.get(t.project_id)!.name}
                              </span>
                            )}
                            <span>
                              {t.github_issue_number ? `#${t.github_issue_number} ` : ''}
                              {t.title}
                            </span>
                          </div>
                          {t.description && <div className="text-slate-500 truncate max-w-md">{t.description}</div>}
                        </td>
                        <td className="px-4 py-3" onClick={(e) => e.stopPropagation()}>
                          <select
                            value={t.status}
                            onChange={(e) => handleMove(t.id, e.target.value as TaskStatus)}
                            className="bg-slate-950 border border-slate-700 rounded px-2 py-1 text-xs"
                          >
                            {statusOptionsWithCurrent(t.status).map((c) => (
                              <option key={c.id} value={c.id}>
                                {c.label}
                              </option>
                            ))}
                          </select>
                        </td>
                        <td className="px-4 py-3">
                          <span className={`px-2 py-0.5 rounded capitalize ${PRIORITY_BADGE[t.priority]}`}>
                            {t.priority}
                          </span>
                        </td>
                        <td className="px-4 py-3 font-mono text-indigo-300">{t.target_provider}</td>
                        <td className="px-4 py-3 text-right" onClick={(e) => e.stopPropagation()}>
                          <div className="inline-flex items-center gap-1.5">
                            <button
                              onClick={() => openEditForTask(t)}
                              className="p-1 rounded text-slate-400 hover:text-indigo-300"
                              title="編集"
                            >
                              <Pencil className="w-3.5 h-3.5" />
                            </button>
                            <button
                              onClick={() => handleStartAttempt(t)}
                              className="inline-flex items-center gap-1 px-2.5 py-1 rounded bg-indigo-600 hover:bg-indigo-500 text-white"
                            >
                              <Play className="w-3 h-3" /> Run
                            </button>
                            <button
                              onClick={() => handleDeleteTask(t.id)}
                              className="p-1 rounded text-slate-500 hover:text-rose-400"
                            >
                              <Trash2 className="w-3.5 h-3.5" />
                            </button>
                          </div>
                        </td>
                      </tr>
                    ))}
                {filteredTasks.length === 0 && (
                  <tr>
                    <td colSpan={5} className="px-4 py-10 text-center text-slate-500">
                      No tasks match your filters.
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
        </div>
      )}

      {/* UNIFIED CHAT-FIRST TASK DETAIL DRAWER WITH COLLAPSIBLE REVIEW & DECISION DOCKS */}
      {selectedTask && (() => {
        const needsPlanApproval =
          selectedTask.status === 'in_review' ||
          selectedTask.playbook_gate_state === 'waiting_approval' ||
          selectedTask.agent_status === 'waiting_permission';
        const isTerminal = isTerminalTaskStatus(selectedTask.status);
        const taskProject = projectById.get(selectedTask.project_id);
        const reviewAgentId =
          activeHistorySession?.agent_id ||
          activeWorkspace?.agent_id ||
          taskProject?.agent_id ||
          selectedTask.target_agent_id ||
          '';
        const reviewWorkDir =
          activeWorkspace?.worktree_path ||
          activeHistorySession?.work_dir ||
          taskProject?.repo_path ||
          '';
        const showStudioMode = Boolean(activeWorkspace && drawerWorkspaceMode === 'studio');

        return (
          <div
            className="fixed inset-0 z-40 bg-black/60 backdrop-blur-xs flex justify-end"
            onClick={() => onSelectTask(null)}
          >
            <div
              data-testid="task-detail-drawer"
              className={`relative w-full ${
                drawerExpanded ? 'max-w-none' : 'max-w-5xl'
              } bg-slate-950 sm:border-l sm:border-slate-800 h-full flex flex-col overflow-hidden transition-[max-width] duration-200`}
              onClick={(e) => e.stopPropagation()}
            >
              <div className="shrink-0 px-4 pt-4 pb-3 sm:px-5 sm:pt-5 space-y-2 min-w-0 border-b border-slate-800/80">
                <div className="flex flex-col-reverse sm:flex-row sm:items-center sm:justify-between gap-2.5">
                  <div className="flex flex-wrap items-center gap-1.5 sm:gap-2 min-w-0">
                    <span className={`text-[10px] px-2 py-0.5 rounded capitalize whitespace-nowrap shrink-0 ${PRIORITY_BADGE[selectedTask.priority]}`}>
                      {selectedTask.priority}
                    </span>
                    <select
                      data-testid="task-drawer-status-select"
                      value={selectedTask.status}
                      onChange={(e) => handleMove(selectedTask.id, e.target.value as TaskStatus)}
                      className="bg-slate-900 border border-slate-700 rounded px-2 py-0.5 text-xs max-w-full min-w-0"
                    >
                      {statusOptionsWithCurrent(selectedTask.status).map((c) => (
                        <option key={c.id} value={c.id}>
                          {c.label}
                        </option>
                      ))}
                    </select>
                    {renderAutomationBadge(selectedTask)}
                    {selectedTask.github_issue_number ? (
                      <a
                        href={selectedTask.github_issue_url || '#'}
                        target="_blank"
                        rel="noreferrer"
                        className="inline-flex items-center gap-1 text-[11px] font-mono px-2 py-0.5 rounded bg-slate-900 border border-slate-700 text-indigo-300 hover:border-indigo-500 max-w-full truncate"
                      >
                        <span className="truncate">
                          {selectedTask.github_repo ? `${selectedTask.github_repo}#` : '#'}
                          {selectedTask.github_issue_number}
                        </span>
                        <ExternalLink className="w-3 h-3 shrink-0" />
                      </a>
                    ) : null}
                    {selectedTask.parent_issue_number ? (
                      <span className="inline-flex items-center gap-1 text-[11px] px-2 py-0.5 rounded bg-indigo-500/15 text-indigo-300 max-w-full truncate">
                        <Layers className="w-3 h-3 shrink-0" /> 親Issue #{selectedTask.parent_issue_number}
                        {selectedTask.parent_issue_title ? `: ${selectedTask.parent_issue_title}` : ''}
                      </span>
                    ) : null}
                  </div>
                  <div className="flex items-center justify-between sm:justify-end gap-1.5 sm:gap-2 w-full sm:w-auto shrink-0">
                    <div className="flex items-center gap-1.5 sm:gap-2">
                      <button
                        type="button"
                        data-testid="task-rollback-handoff-btn"
                        disabled={busy || isTerminal}
                        onClick={() => handleRollbackHandoff(selectedTask)}
                        title="このタスクをロールバック済 (done + outcome:rolled-back) にして別系統タスクを起票"
                        className="inline-flex items-center gap-1 whitespace-nowrap px-2.5 py-1.5 rounded-lg text-xs border bg-rose-950/60 hover:bg-rose-900/70 border-rose-500/40 text-rose-200 transition disabled:opacity-40 disabled:cursor-not-allowed"
                      >
                        <RotateCcw className="w-3.5 h-3.5 shrink-0" />
                        <span>ロールバック</span>
                      </button>
                      <button
                        type="button"
                        data-testid="task-edit-toggle-btn"
                        onClick={() => setIsEditingTask(true)}
                        title="タスク情報を編集"
                        className="inline-flex items-center gap-1 whitespace-nowrap px-2.5 py-1.5 rounded-lg text-xs border bg-slate-900 hover:bg-slate-800 border-slate-700 text-slate-200 transition"
                      >
                        <Pencil className="w-3.5 h-3.5 shrink-0" />
                        <span>編集</span>
                      </button>
                      <button
                        type="button"
                        data-testid="task-drawer-expand-toggle"
                        onClick={() => setDrawerExpanded((v) => !v)}
                        className={`hidden sm:inline-flex items-center justify-center p-1.5 rounded-lg text-xs border transition shrink-0 ${
                          drawerExpanded
                            ? 'bg-indigo-600/20 border-indigo-500/50 text-indigo-200'
                            : 'bg-slate-900 hover:bg-slate-800 border-slate-700 text-slate-300'
                        }`}
                        title={drawerExpanded ? '通常幅に戻す' : '全画面幅に拡大'}
                      >
                        {drawerExpanded ? <Minimize2 className="w-4 h-4" /> : <Maximize2 className="w-4 h-4" />}
                      </button>
                      <button
                        type="button"
                        onClick={() => handleDeleteTask(selectedTask.id)}
                        className="p-1.5 rounded-lg bg-slate-900 hover:bg-rose-950 border border-slate-800 text-slate-400 hover:text-rose-400 shrink-0 transition"
                        title="タスクを削除"
                        aria-label="タスクを削除"
                      >
                        <Trash2 className="w-4 h-4" />
                      </button>
                    </div>
                    <button
                      type="button"
                      data-testid="task-drawer-close"
                      onClick={() => onSelectTask(null)}
                      className="p-1.5 rounded-lg bg-slate-900 hover:bg-slate-800 border border-slate-800 text-slate-300 shrink-0 transition"
                      title="閉じる"
                      aria-label="閉じる"
                    >
                      <X className="w-4 h-4" />
                    </button>
                  </div>
                </div>

                <h2
                  data-testid="task-drawer-title"
                  className="text-base sm:text-lg font-semibold text-white break-words leading-snug"
                >
                  {selectedTask.title}
                </h2>
                {Array.isArray(selectedTask.decision_brief?.completion_criteria) &&
                  selectedTask.decision_brief.completion_criteria.length > 0 && (() => {
                    const criteria = selectedTask.decision_brief!.completion_criteria!;
                    const completedSet = new Set(
                      (selectedTask.decision_brief?.checks_completed || []).map((c) => c.trim().toLowerCase())
                    );
                    const doneCount = isTerminal
                      ? criteria.length
                      : criteria.filter((c) => completedSet.has(c.trim().toLowerCase())).length;
                    return (
                      <div
                        data-testid="task-completion-criteria"
                        className="mt-1.5 rounded-lg bg-emerald-950/25 border border-emerald-500/25 px-3 py-2 text-xs space-y-1"
                      >
                        <div className="flex items-center justify-between gap-2">
                          <span className="inline-flex items-center gap-1.5 font-medium text-emerald-200 text-[11px]">
                            <CheckCheck className="w-3.5 h-3.5 text-emerald-400 shrink-0" />
                            完了条件
                          </span>
                          <span className="text-[10px] font-mono text-emerald-300/90">
                            {doneCount} / {criteria.length}
                          </span>
                        </div>
                        <ul className="space-y-0.5 text-[11px]">
                          {criteria.map((item, idx) => {
                            const checked = isTerminal || completedSet.has(item.trim().toLowerCase());
                            return (
                              <li
                                key={`${idx}-${item}`}
                                className={`flex items-start gap-1.5 ${
                                  checked ? 'text-emerald-200/90' : 'text-slate-300'
                                }`}
                              >
                                <CheckCircle2
                                  className={`w-3.5 h-3.5 shrink-0 mt-0.5 ${
                                    checked ? 'text-emerald-400' : 'text-slate-600'
                                  }`}
                                />
                                <span className={checked ? 'line-through decoration-emerald-500/50' : ''}>
                                  {item}
                                </span>
                              </li>
                            );
                          })}
                        </ul>
                      </div>
                    );
                  })()}
              </div>

              {/* MAIN CONTENT AREA (Full-width ChatTimeline or switchable Worktree Studio) */}
              <div
                data-testid="task-chat-pane"
                className="flex-1 min-h-0 flex flex-col overflow-hidden"
              >
                {activeWorkspace && (
                  <div className="shrink-0 flex flex-wrap items-center justify-between gap-2 px-4 sm:px-5 py-1.5 bg-indigo-500/10 border-b border-indigo-500/25 text-[11px] text-indigo-200">
                    <div className="flex items-center gap-1.5 min-w-0">
                      <GitBranch className="w-3.5 h-3.5 text-indigo-400 shrink-0" />
                      <span className="font-mono text-indigo-200 truncate">
                        {activeWorkspace.branch || activeWorkspace.name}
                      </span>
                    </div>
                    <div className="flex items-center gap-1 shrink-0">
                      <button
                        type="button"
                        onClick={() => setDrawerWorkspaceMode('chat')}
                        className={`px-2 py-0.5 rounded text-[11px] transition ${
                          drawerWorkspaceMode === 'chat'
                            ? 'bg-indigo-600 text-white font-medium'
                            : 'text-slate-300 hover:text-white hover:bg-slate-800'
                        }`}
                      >
                        会話
                      </button>
                      <button
                        type="button"
                        onClick={() => setDrawerWorkspaceMode('studio')}
                        className={`px-2 py-0.5 rounded text-[11px] transition ${
                          drawerWorkspaceMode === 'studio'
                            ? 'bg-indigo-600 text-white font-medium'
                            : 'text-slate-300 hover:text-white hover:bg-slate-800'
                        }`}
                      >
                        Diff / Files / Terminal
                      </button>
                    </div>
                  </div>
                )}

                {hookRuns.length > 0 && (
                  <div
                    data-testid="task-hook-runs"
                    className="shrink-0 bg-slate-900/60 border-b border-slate-800/80 overflow-hidden"
                  >
                    <button
                      type="button"
                      onClick={() => setHookRunsExpanded((v) => !v)}
                      className="w-full flex items-center justify-between gap-2 px-4 sm:px-5 py-1.5 text-xs font-medium text-amber-300 hover:bg-slate-800/60 transition"
                    >
                      <span className="inline-flex items-center gap-1.5 min-w-0">
                        {hookRunsExpanded ? (
                          <ChevronDown className="w-3.5 h-3.5 text-slate-400 shrink-0" />
                        ) : (
                          <ChevronRight className="w-3.5 h-3.5 text-slate-400 shrink-0" />
                        )}
                        <Zap className="w-3.5 h-3.5 shrink-0" />
                        <span className="shrink-0">カラム Hook 実行履歴 ({hookRuns.length})</span>
                        {hookRuns[0] && (
                          <span className="text-[11px] font-normal text-slate-300 truncate">
                            {hookRuns[0].hook_name || hookRuns[0].hook_id}
                            {hookRuns[0].column_label ? ` · ${hookRuns[0].column_label}` : ''}
                            {(hookRuns[0].error_message || hookRuns[0].summary)
                              ? ` — ${hookRuns[0].error_message || hookRuns[0].summary}`
                              : ''}
                          </span>
                        )}
                      </span>
                      <span className="text-[10px] font-mono text-slate-400 shrink-0">
                        {hookRuns[0]?.status}
                      </span>
                    </button>
                    {hookRunsExpanded && (
                      <div className="px-4 sm:px-5 pb-2.5 space-y-1.5 max-h-32 overflow-y-auto border-t border-slate-800/80 pt-2">
                        {hookRuns.map((run) => {
                          const statusStyle =
                            run.status === 'succeeded'
                              ? 'bg-emerald-500/15 border-emerald-500/35 text-emerald-300'
                              : run.status === 'failed'
                              ? 'bg-rose-500/15 border-rose-500/40 text-rose-300'
                              : run.status === 'running'
                              ? 'bg-indigo-500/15 border-indigo-500/40 text-indigo-300'
                              : 'bg-slate-800 border-slate-700 text-slate-400';
                          return (
                            <div
                              key={run.id}
                              className="flex flex-wrap items-center justify-between gap-2 px-2.5 py-1.5 rounded-lg bg-slate-950/70 border border-slate-800/80 text-[11px]"
                            >
                              <div className="flex flex-wrap items-center gap-1.5 min-w-0">
                                <span className={`px-1.5 py-0.5 rounded border text-[10px] font-mono ${statusStyle}`}>
                                  {run.status}
                                </span>
                                <span className="font-medium text-slate-100">{run.hook_name || run.hook_id}</span>
                                {run.column_label && (
                                  <span className="px-1.5 py-0.5 rounded bg-slate-800 text-slate-300 text-[10px]">
                                    {run.column_label}
                                  </span>
                                )}
                                {(run.summary || run.error_message) && (
                                  <span
                                    className={`truncate max-w-full ${
                                      run.error_message ? 'text-rose-300' : 'text-slate-400'
                                    }`}
                                  >
                                    {run.error_message || run.summary}
                                  </span>
                                )}
                              </div>
                              {run.session_id && (
                                <button
                                  type="button"
                                  onClick={() => {
                                    setDrawerWorkspaceMode('chat');
                                    setSelectedHistorySessionId(run.session_id || '');
                                  }}
                                  className="font-mono text-[10px] px-1.5 py-0.5 rounded bg-indigo-500/15 hover:bg-indigo-500/25 text-indigo-300 shrink-0"
                                  title="このセッションの会話履歴を表示"
                                >
                                  session: {run.session_id.slice(0, 12)}
                                </button>
                              )}
                            </div>
                          );
                        })}
                      </div>
                    )}
                  </div>
                )}

                {showStudioMode && activeWorkspace ? (
                  <div className="flex-1 min-h-0 flex flex-col p-3 sm:p-4 overflow-hidden">
                    <WorkspaceStudio
                      workspace={activeWorkspace}
                      taskId={selectedTask.id}
                      initialSessionId={selectedHistorySessionId || undefined}
                      liveEvents={liveEvents}
                      syncGeneration={syncGeneration}
                      onActiveSessionChange={onViewingSessionChange}
                    />
                  </div>
                ) : (() => {
                  const hasActiveTaskSession = taskSessionOptions.length > 0 && !chatStartingNew;
                  const activeWorkspaceMainChatId = activeKanbanWorkspace
                    ? activeKanbanWorkspace.chat_session_id ||
                      sessions.find(
                        (s) => s.kanban_workspace_id === activeKanbanWorkspace.id && s.session_role === 'workspace_chat'
                      )?.id ||
                      ''
                    : '';
                  const showOpenOriginItem = Boolean(originSession && onOpenChatSession);
                  const showOpenFullTaskItem = Boolean(hasActiveTaskSession && selectedHistorySessionId && onOpenChatSession);
                  const showOpenWorkspaceItem = Boolean(
                    activeKanbanWorkspace &&
                      onOpenWorkspaceChat &&
                      (!originSession || originSession.id !== activeWorkspaceMainChatId)
                  );
                  const hasMoreMenuItems = showOpenOriginItem || showOpenFullTaskItem || showOpenWorkspaceItem;
                  const hasTaskContext = Boolean(
                    selectedTask.description?.trim() ||
                      selectedTask.automation_note?.trim() ||
                      (selectedTask.labels && selectedTask.labels.length > 0)
                  );

                  return (
                    <div
                      data-testid={hasActiveTaskSession ? 'task-session-history' : 'task-chat-container'}
                      className="flex-1 min-h-0 flex flex-col overflow-hidden"
                    >
                      <div className="shrink-0 flex flex-wrap items-center justify-between gap-2 px-4 sm:px-5 py-2 border-b border-slate-800/70 bg-slate-900/40">
                        <div className="flex items-center gap-1.5 text-xs font-medium text-slate-200 min-w-0">
                          <MessageSquare className="w-3.5 h-3.5 text-indigo-400 shrink-0" />
                          <span className="truncate">タスクチャット</span>
                        </div>
                        <div className="flex items-center gap-1.5 max-w-full">
                          {hasActiveTaskSession &&
                            (taskSessionOptions.length > 1 ? (
                              <select
                                value={selectedHistorySessionId}
                                onChange={(e) => setSelectedHistorySessionId(e.target.value)}
                                className="bg-slate-950 border border-slate-700 rounded px-2 py-1 text-[11px] text-slate-200 max-w-[200px]"
                              >
                                {taskSessionOptions.map((opt) => (
                                  <option key={opt.id} value={opt.id}>
                                    {opt.label}
                                    {opt.provider ? ` (${opt.provider})` : ''}
                                  </option>
                                ))}
                              </select>
                            ) : (
                              <span className="text-[11px] font-mono text-slate-400 truncate max-w-[180px]">
                                {taskSessionOptions[0].label}
                              </span>
                            ))}
                          {hasActiveTaskSession && (
                            <button
                              type="button"
                              data-testid="task-chat-new-btn"
                              onClick={() => {
                                setChatStartingNew(true);
                                setChatPrompt('');
                              }}
                              className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-slate-800 hover:bg-slate-700 border border-slate-700 text-slate-200 text-[11px] shrink-0"
                              title="このタスクの新しいチャットを開始"
                            >
                              <Plus className="w-3 h-3" /> 新規
                            </button>
                          )}
                          {hasMoreMenuItems && (
                            <div ref={taskChatMenuRef} className="relative shrink-0">
                              <button
                                type="button"
                                data-testid="task-chat-more-btn"
                                aria-label="チャットメニュー"
                                aria-expanded={taskChatMenuOpen}
                                onClick={(e) => {
                                  e.stopPropagation();
                                  setTaskChatMenuOpen((v) => !v);
                                }}
                                className={`inline-flex items-center justify-center p-1.5 rounded-md border text-[11px] transition ${
                                  taskChatMenuOpen
                                    ? 'bg-slate-700 border-indigo-500/60 text-white'
                                    : 'bg-slate-800/80 hover:bg-slate-700 border-slate-700 text-slate-300'
                                }`}
                                title="関連チャットを開く"
                              >
                                <MoreVertical className="w-3.5 h-3.5" />
                              </button>
                              {taskChatMenuOpen && (
                                <div
                                  data-testid="task-chat-more-menu"
                                  className="absolute right-0 top-full mt-1 w-64 rounded-xl bg-slate-900 border border-slate-700 shadow-2xl shadow-black/60 py-1 z-30"
                                >
                                  {showOpenOriginItem && originSession && onOpenChatSession && (
                                    <button
                                      type="button"
                                      data-testid="task-chat-open-origin-btn"
                                      onClick={() => {
                                        setTaskChatMenuOpen(false);
                                        onOpenChatSession(originSession.id);
                                      }}
                                      className="w-full px-3 py-2 text-left hover:bg-slate-800/90 transition flex items-start gap-2"
                                    >
                                      <ExternalLink className="w-3.5 h-3.5 text-indigo-400 shrink-0 mt-0.5" />
                                      <div className="min-w-0">
                                        <div className="text-xs font-medium text-slate-100">起票元チャットを開く</div>
                                        <div className="text-[11px] text-slate-400 truncate">
                                          {originSession.roleLabel} · {originSession.label}
                                        </div>
                                      </div>
                                    </button>
                                  )}
                                  {showOpenFullTaskItem && onOpenChatSession && (
                                    <button
                                      type="button"
                                      data-testid="task-chat-open-full-btn"
                                      onClick={() => {
                                        setTaskChatMenuOpen(false);
                                        onOpenChatSession(selectedHistorySessionId);
                                      }}
                                      className="w-full px-3 py-2 text-left hover:bg-slate-800/90 transition flex items-start gap-2"
                                    >
                                      <ExternalLink className="w-3.5 h-3.5 text-slate-300 shrink-0 mt-0.5" />
                                      <div className="min-w-0">
                                        <div className="text-xs font-medium text-slate-100">チャット画面で開く</div>
                                        <div className="text-[11px] text-slate-400 truncate">
                                          このタスクの会話を全画面で表示
                                        </div>
                                      </div>
                                    </button>
                                  )}
                                  {showOpenWorkspaceItem && activeKanbanWorkspace && onOpenWorkspaceChat && (
                                    <button
                                      type="button"
                                      data-testid="task-chat-open-workspace-btn"
                                      onClick={() => {
                                        setTaskChatMenuOpen(false);
                                        onOpenWorkspaceChat(activeKanbanWorkspace.id);
                                      }}
                                      className="w-full px-3 py-2 text-left hover:bg-slate-800/90 transition flex items-start gap-2"
                                    >
                                      <Sparkles className="w-3.5 h-3.5 text-indigo-400 shrink-0 mt-0.5" />
                                      <div className="min-w-0">
                                        <div className="text-xs font-medium text-slate-100">Workspace チャットを開く</div>
                                        <div className="text-[11px] text-slate-400 truncate">
                                          {activeKanbanWorkspace.name}
                                        </div>
                                      </div>
                                    </button>
                                  )}
                                </div>
                              )}
                            </div>
                          )}
                        </div>
                      </div>

                      {hasActiveTaskSession ? (
                        <div
                          data-testid="task-session-history-messages"
                          className="flex-1 min-h-0 flex flex-col overflow-hidden"
                        >
                          {historyLoading && historyEvents.length === 0 ? (
                            <div className="flex-1 flex items-center justify-center py-8 text-slate-400 gap-2 text-xs">
                              <Loader2 className="w-4 h-4 animate-spin" /> 会話履歴を読み込み中...
                            </div>
                          ) : (
                            <ChatTimeline
                              conversationKey={`kanban-task:${selectedTask.id}:${selectedHistorySessionId}`}
                              scrollTestId="task-detail-drawer-scroll"
                              events={historyEvents}
                              provider={activeHistorySession?.provider || selectedTask.target_provider}
                              isRunning={isHistorySessionRunning}
                              onStop={
                                isHistorySessionRunning
                                  ? () => handleStopTaskChat(selectedHistorySessionId)
                                  : undefined
                              }
                              onRespondPermission={handleRespondTaskPermission}
                              emptyMessage="このタスクのチャットにはまだメッセージがありません。下の入力欄から指示を送れます。"
                            />
                          )}
                        </div>
                      ) : (
                        <div
                          data-testid="task-detail-drawer-scroll"
                          className="flex-1 min-h-0 overflow-y-auto px-4 sm:px-5 py-4 flex flex-col gap-4"
                        >
                          {computeTaskNeedsAttention(selectedTask.status, selectedTask.agent_status) &&
                          !selectedTask.automation_note?.trim() &&
                          !selectedTask.description?.trim() &&
                          !originSession &&
                          !chatStartingNew ? (
                            <div
                              data-testid="task-needs-attention-empty-history"
                              className="max-w-4xl mx-auto w-full flex-1 flex flex-col items-center justify-center rounded-xl border border-rose-500/30 bg-rose-950/15 text-slate-300 text-xs p-5 text-center gap-3"
                            >
                              <AlertTriangle className="w-6 h-6 text-rose-400 shrink-0" />
                              <div className="font-semibold text-rose-200 text-sm">
                                要対応ですが、判断メモ・会話履歴が記録されていません
                              </div>
                              <p className="text-slate-400 max-w-md leading-relaxed">
                                このタスクにはエージェントの会話セッションや未処理理由メモが紐付いていません。
                                GitHub Issue ラベル同期（<code className="text-slate-300">needs-attention</code> /{' '}
                                <code className="text-slate-300">route:rollback</code>）、手動でのステータス移動、
                                またはメモ未記入のまま起票・更新された可能性があります。
                              </p>
                              <div className="flex flex-wrap items-center justify-center gap-2 text-[11px] text-slate-400">
                                <span className="px-2 py-0.5 rounded bg-slate-900 border border-slate-800 font-mono">
                                  status: {selectedTask.status}
                                </span>
                                <span className="px-2 py-0.5 rounded bg-slate-900 border border-slate-800 font-mono">
                                  agent_status: {selectedTask.agent_status || 'none'}
                                </span>
                              </div>
                              <div className="flex flex-wrap items-center justify-center gap-2 pt-1">
                                <button
                                  type="button"
                                  onClick={() => setIsEditingTask(true)}
                                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-slate-900 hover:bg-slate-800 border border-slate-700 text-slate-200 text-xs"
                                >
                                  <Pencil className="w-3.5 h-3.5" /> 編集してメモ・理由を追記
                                </button>
                              </div>
                            </div>
                          ) : (
                            <div className="max-w-4xl mx-auto w-full flex-1 flex flex-col gap-4">
                              {!chatStartingNew && hasTaskContext && (
                                <div
                                  data-testid="task-chat-context-card"
                                  className="space-y-2.5 text-xs"
                                >
                                  <div className="flex flex-wrap items-center justify-between gap-2">
                                    <span className="text-[11px] font-medium text-slate-400">タスク内容</span>
                                    {selectedTask.labels && selectedTask.labels.length > 0 && (
                                      <div className="flex flex-wrap items-center gap-1">
                                        {selectedTask.labels.map((lbl) => (
                                          <span
                                            key={lbl}
                                            className={`px-1.5 py-0.5 rounded text-[10px] border ${labelBadgeClass(
                                              lbl,
                                              activeLabelCatalog
                                            )}`}
                                          >
                                            {lbl}
                                          </span>
                                        ))}
                                      </div>
                                    )}
                                  </div>
                                  {selectedTask.description?.trim() && (
                                    <div className="text-slate-200 leading-relaxed break-words">
                                      <MarkdownContent content={selectedTask.description} />
                                    </div>
                                  )}
                                  {selectedTask.automation_note?.trim() && (
                                    <div className="rounded-lg bg-amber-500/10 border border-amber-500/25 px-2.5 py-2 text-[11px] text-amber-200/90 whitespace-pre-wrap break-words">
                                      {selectedTask.automation_note}
                                    </div>
                                  )}
                                </div>
                              )}
                              <div
                                className={`flex-1 flex flex-col items-center justify-center text-slate-500 text-xs py-6 px-2 text-center gap-1.5 min-h-[100px] ${
                                  !chatStartingNew && hasTaskContext ? 'border-t border-slate-800/70' : ''
                                }`}
                              >
                                <MessageSquare className="w-5 h-5 text-indigo-400/70" />
                                <div className="text-slate-300 font-medium">
                                  {chatStartingNew
                                    ? 'このタスクの新しいチャットを開始します'
                                    : 'このタスク専用のチャット'}
                                </div>
                                <div>
                                  画面下部の入力欄から質問・調査・実装方針を送ると、このタスク専用のチャットを開始します。
                                </div>
                                {originSession && (
                                  <div className="text-[11px] text-slate-400 pt-1">
                                    起票元（{originSession.roleLabel}）の会話は右上の「⋮」メニューから開けます。
                                  </div>
                                )}
                              </div>
                            </div>
                          )}
                        </div>
                      )}
                    </div>
                  );
                })()}
              </div>

              {/* BOTTOM DOCK STACK (Worktree Review Dock + Collapsible Approval/Reject Dock + Composer) */}
              {!showStudioMode && (
                <div className="shrink-0 flex flex-col">
                  {/* DOCK 1: Worktree / Code Review Panel (default collapsed 1-line bar) */}
                  {reviewAgentId && (reviewWorkDir || inferredWriteTargets.candidateDirs.length > 0) && (
                    <ChatReviewPanel
                      sessionKey={`kanban:${selectedTask.id}:${selectedHistorySessionId || 'none'}`}
                      agentId={reviewAgentId}
                      workDir={reviewWorkDir}
                      inferredWriteFiles={inferredWriteTargets.files}
                      inferredWriteDirs={inferredWriteTargets.candidateDirs}
                      isRunning={activeHistorySession?.status === 'running'}
                      eventsLoading={historyLoading}
                      refreshSignal={syncGeneration}
                      sessionProvider={activeHistorySession?.provider || selectedTask.target_provider}
                      contextHint={selectedTask.title}
                      onOpenWorktreeActions={
                        reviewAgentId && reviewWorkDir
                          ? (initialTab = 'compare') =>
                              setWorktreeModal({
                                agentId: reviewAgentId,
                                workDir: reviewWorkDir,
                                initialTab,
                                defaultTitle: selectedTask.title,
                              })
                          : undefined
                      }
                    />
                  )}

                  {/* DOCK 2: Collapsible Approval / Reject / Alternative Option Dock (collapsed by default) */}
                  {needsPlanApproval && (
                    <TaskExecutionPlanReview
                      task={selectedTask}
                      workspaceId={activeKanbanWorkspace?.id || kanbanWorkspaces[0]?.id || ''}
                      playbook={
                        resolveTaskPlaybook(
                          selectedTask,
                          activeKanbanWorkspace?.playbooks,
                          taskProject
                        )?.playbook || null
                      }
                      onApproved={(updatedWs) => {
                        if (updatedWs) {
                          onKanbanWorkspacesChange?.((prev) =>
                            prev.map((w) => (w.id === updatedWs.id ? updatedWs : w))
                          );
                        }
                        setNotice(`「${selectedTask.title}」の実行計画を承認しました`);
                        onRefresh();
                      }}
                      onRequestRevision={async (revisionPrompt) => {
                        setOverlayComposerMinimized(false);
                        await handleSendTaskChat(selectedTask, revisionPrompt);
                        setNotice(`「${selectedTask.title}」の別方針・やり直し指示を AI に送信しました`);
                      }}
                      onReject={async () => {
                        await handleMove(selectedTask.id, 'cancelled');
                        setNotice(`「${selectedTask.title}」を否認し、中止 (cancelled) に移動しました`);
                      }}
                      onDiscussMore={(suggestedPrompt) => {
                        setOverlayComposerMinimized(false);
                        setChatPrompt((prev) => (prev.trim() ? prev : suggestedPrompt));
                        setTimeout(() => {
                          taskChatInputRef.current?.focus();
                        }, 30);
                      }}
                    />
                  )}

                  {/* DOCK 3: Unified Bottom Text Composer */}
                  {overlayComposerMinimized ? (
                    <button
                      type="button"
                      data-testid="task-bottom-overlay-expand"
                      onClick={() => {
                        setOverlayComposerMinimized(false);
                        setTimeout(() => taskChatInputRef.current?.focus(), 30);
                      }}
                      className="absolute bottom-[max(1rem,env(safe-area-inset-bottom))] right-4 sm:right-5 z-30 inline-flex items-center gap-1.5 px-3.5 py-2 rounded-full bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium shadow-xl shadow-black/60 border border-indigo-400/50 transition"
                    >
                      <MessageSquare className="w-3.5 h-3.5" />
                      テキスト入力を開く
                    </button>
                  ) : (
                    <form
                      data-testid="task-bottom-overlay-composer"
                      onSubmit={(e) => {
                        e.preventDefault();
                        handleSendTaskChat(selectedTask);
                      }}
                      className="shrink-0 px-4 sm:px-5 pt-2 pb-[max(0.75rem,env(safe-area-inset-bottom))] border-t border-slate-800/80 bg-slate-950/95 space-y-2"
                    >
                      {taskChatTargetBlockedReason && (
                        <div
                          data-testid="task-chat-target-unavailable-banner"
                          role="alert"
                          className="p-2.5 rounded-xl bg-rose-500/10 border border-rose-500/35 text-rose-200 text-xs flex items-start gap-2"
                        >
                          <AlertCircle className="w-4 h-4 shrink-0 text-rose-400 mt-0.5" />
                          <span className="break-words leading-relaxed">{taskChatTargetBlockedReason}</span>
                        </div>
                      )}
                      <div
                        data-testid="task-bottom-overlay-card"
                        className="rounded-2xl px-3.5 py-2.5 border border-slate-700/90 bg-slate-900/95 space-y-1.5"
                      >
                        <div className="flex items-center justify-between gap-2 text-[10px] text-slate-400">
                          <span className="inline-flex items-center gap-1.5 min-w-0">
                            <MessageSquare className="w-3 h-3 text-indigo-400 shrink-0" />
                            <span className="text-slate-200 font-medium truncate">AI へメッセージ送信</span>
                          </span>
                          <div className="flex items-center gap-2 shrink-0">
                            {chatStartingNew && taskSessionOptions.length > 0 && (
                              <button
                                type="button"
                                onClick={() => setChatStartingNew(false)}
                                className="text-indigo-300 hover:text-indigo-200 underline underline-offset-2"
                              >
                                履歴に戻る
                              </button>
                            )}
                            <button
                              type="button"
                              onClick={() => setOverlayComposerMinimized(true)}
                              className="text-slate-400 hover:text-slate-200 px-1.5 py-0.5 rounded hover:bg-slate-800"
                              title="入力欄を小さくする"
                            >
                              最小化
                            </button>
                          </div>
                        </div>
                        <div className="flex items-end gap-2">
                          <textarea
                            ref={taskChatInputRef}
                            data-testid="task-chat-input"
                            rows={1}
                            value={chatPrompt}
                            onChange={(e) => setChatPrompt(e.target.value)}
                            onKeyDown={(e) => {
                              if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                                e.preventDefault();
                                handleSendTaskChat(selectedTask);
                              }
                            }}
                            placeholder={
                              taskChatTargetBlockedReason
                                ? '対象マシンにフォルダが存在しないため送信できません'
                                : '質問・追加調査・方針を入力...'
                            }
                            className="flex-1 min-w-0 resize-none rounded-xl bg-slate-950/90 border border-slate-700 px-3 py-2 text-[13px] text-slate-100 placeholder-slate-500 focus:outline-none focus:border-indigo-500"
                          />
                          {isHistorySessionRunning && (
                            <button
                              type="button"
                              onClick={() => handleStopTaskChat(selectedHistorySessionId)}
                              disabled={chatBusy}
                              className="shrink-0 inline-flex items-center gap-1 px-3 py-2 rounded-xl bg-rose-600/80 hover:bg-rose-500 disabled:opacity-50 text-white text-xs font-medium"
                              title="実行を停止"
                            >
                              <Square className="w-3.5 h-3.5" />
                            </button>
                          )}
                          <button
                            type="submit"
                            data-testid="task-chat-send-btn"
                            disabled={
                              chatBusy ||
                              !chatPrompt.trim() ||
                              Boolean(taskChatTargetBlockedReason) ||
                              isTaskDirCheckPending
                            }
                            title={
                              taskChatTargetBlockedReason ||
                              (isTaskDirCheckPending ? '対象マシンのディレクトリを確認中...' : undefined)
                            }
                            className="shrink-0 inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl bg-indigo-600 hover:bg-indigo-500 disabled:opacity-50 text-white text-xs font-medium"
                          >
                            {chatBusy ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Send className="w-3.5 h-3.5" />}
                            送信
                          </button>
                        </div>
                      </div>
                    </form>
                  )}
                </div>
              )}
            </div>
          </div>
        );
      })()}

      {worktreeModal && (
        <WorktreeActionModal
          open={Boolean(worktreeModal)}
          onClose={() => setWorktreeModal(null)}
          agentId={worktreeModal.agentId}
          workDir={worktreeModal.workDir}
          initialTab={worktreeModal.initialTab}
          defaultTitle={worktreeModal.defaultTitle}
          onWorktreeChanged={() => onRefresh()}
        />
      )}

      {/* DEDICATED TASK EDIT MODAL */}
      {selectedTask && isEditingTask && (
        <div
          className="fixed inset-0 z-50 bg-black/75 backdrop-blur-xs flex items-center justify-center p-3 sm:p-6"
          onClick={() => setIsEditingTask(false)}
        >
          <div
            data-testid="task-edit-modal"
            onClick={(e) => e.stopPropagation()}
            className="w-full max-w-2xl max-h-[90dvh] flex flex-col bg-slate-950 border border-slate-700 rounded-2xl overflow-hidden shadow-2xl"
          >
            <div className="shrink-0 flex items-center justify-between gap-3 px-4 py-3 border-b border-slate-800 bg-slate-900/90">
              <div className="min-w-0 flex items-center gap-2">
                <Pencil className="w-4 h-4 text-indigo-400 shrink-0" />
                <h3 className="text-sm font-semibold text-white truncate">タスクを編集</h3>
              </div>
              <button
                type="button"
                data-testid="task-edit-modal-close"
                onClick={() => setIsEditingTask(false)}
                className="p-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-slate-200 shrink-0"
                title="閉じる"
                aria-label="閉じる"
              >
                <X className="w-4 h-4" />
              </button>
            </div>
            <form
              data-testid="task-edit-form"
              onSubmit={handleSaveTaskEdit}
              className="flex-1 min-h-0 overflow-y-auto p-4 sm:p-5 space-y-3"
            >
              <div>
                <label className="block text-xs text-slate-400 mb-1">タイトル *</label>
                <input
                  required
                  data-testid="task-edit-title"
                  value={editTitle}
                  onChange={(e) => setEditTitle(e.target.value)}
                  className="w-full bg-slate-900 border border-slate-700 rounded-lg px-3 py-1.5 text-sm text-white"
                />
              </div>
              <div>
                <label className="block text-xs text-slate-400 mb-1">説明 / プロンプト</label>
                <textarea
                  rows={5}
                  data-testid="task-edit-description"
                  value={editDesc}
                  onChange={(e) => setEditDesc(e.target.value)}
                  className="w-full bg-slate-900 border border-slate-700 rounded-lg px-3 py-1.5 text-xs text-slate-100 resize-y"
                />
              </div>
              <div className="grid grid-cols-2 gap-2">
                <div>
                  <label className="block text-xs text-slate-400 mb-1">状態</label>
                  <select
                    data-testid="task-edit-status"
                    value={editStatus}
                    onChange={(e) => setEditStatus(e.target.value as TaskStatus)}
                    className="w-full bg-slate-900 border border-slate-700 rounded-lg px-2 py-1.5 text-xs"
                  >
                    {statusOptionsWithCurrent(editStatus).map((c) => (
                      <option key={c.id} value={c.id}>
                        {c.label}
                      </option>
                    ))}
                  </select>
                </div>
                <div>
                  <label className="block text-xs text-slate-400 mb-1">優先度</label>
                  <select
                    data-testid="task-edit-priority"
                    value={editPriority}
                    onChange={(e) => setEditPriority(e.target.value as TaskPriority)}
                    className="w-full bg-slate-900 border border-slate-700 rounded-lg px-2 py-1.5 text-xs"
                  >
                    <option value="low">Low</option>
                    <option value="medium">Medium</option>
                    <option value="high">High</option>
                    <option value="urgent">Urgent</option>
                  </select>
                </div>
                <div>
                  <label className="block text-xs text-slate-400 mb-1">Provider</label>
                  <select
                    value={editProvider}
                    onChange={(e) => setEditProvider(e.target.value)}
                    className="w-full bg-slate-900 border border-slate-700 rounded-lg px-2 py-1.5 text-xs"
                  >
                    <option value="shell">shell</option>
                    <option value="claude">claude</option>
                    <option value="codex">codex</option>
                    <option value="opencode">opencode</option>
                    <option value="agy">agy</option>
                    <option value="copilot">copilot</option>
                  </select>
                </div>
                <div>
                  <label className="block text-xs text-slate-400 mb-1">Agent</label>
                  <select
                    value={editAgentId}
                    onChange={(e) => setEditAgentId(e.target.value)}
                    className="w-full bg-slate-900 border border-slate-700 rounded-lg px-2 py-1.5 text-xs"
                  >
                    <option value="">Auto</option>
                    {agents
                      .filter((a) => {
                        if (a.status === 'revoked') return false;
                        const editProj = selectedTask ? projectById.get(selectedTask.project_id) : undefined;
                        if (editProj?.agent_id && a.id !== editProj.agent_id) return false;
                        return true;
                      })
                      .map((a) => (
                        <option key={a.id} value={a.id}>
                          {a.name}
                        </option>
                      ))}
                  </select>
                </div>
              </div>
              <div className="space-y-1.5">
                <label className="block text-xs text-slate-400">タグ / Labels (カンマ区切り・チップ選択)</label>
                {activeLabelCatalog.length > 0 && (
                  <div className="flex flex-wrap gap-1 p-2 rounded-lg bg-slate-900/80 border border-slate-800 max-h-28 overflow-y-auto">
                    {activeLabelCatalog.map((def) => {
                      const currentList = editLabels
                        .split(',')
                        .map((s) => s.trim())
                        .filter(Boolean);
                      const selected = currentList.some((l) => l.toLowerCase() === def.name.toLowerCase());
                      return (
                        <button
                          key={def.name}
                          type="button"
                          data-testid={`task-edit-label-chip-${def.name}`}
                          title={def.description || def.name}
                          onClick={() => {
                            const next = toggleLabelWithCatalog(currentList, def.name, activeLabelCatalog);
                            setEditLabels(next.join(', '));
                          }}
                          className={`text-[10px] font-mono px-1.5 py-0.5 rounded border transition ${
                            selected
                              ? `${labelBadgeClass(def.name, activeLabelCatalog)} ring-1 ring-indigo-400`
                              : 'bg-slate-950 border-slate-800 text-slate-400 hover:border-slate-600'
                          }`}
                        >
                          {selected ? '✓ ' : '+ '}
                          {def.name}
                        </button>
                      );
                    })}
                  </div>
                )}
                <input
                  data-testid="task-edit-labels"
                  value={editLabels}
                  onChange={(e) => setEditLabels(e.target.value)}
                  placeholder="kind:vuln, review:pre-update, env:prod"
                  className="w-full bg-slate-900 border border-slate-700 rounded-lg px-3 py-1.5 text-xs"
                />
              </div>
              <div>
                <label className="block text-xs text-slate-400 mb-1">
                  完了条件 (1行1項目・達成したら自動完了、残件は別タスク起票)
                </label>
                <textarea
                  data-testid="task-edit-completion-criteria"
                  rows={3}
                  value={editCompletionCriteria}
                  onChange={(e) => setEditCompletionCriteria(e.target.value)}
                  placeholder={'例:\n依存パッケージを最新パッチへ更新する\ngo test -race ./... が全件パスする'}
                  className="w-full bg-slate-900 border border-slate-700 rounded-lg px-3 py-1.5 text-xs"
                />
              </div>
              <div>
                <label className="block text-xs text-slate-400 mb-1">エージェント状況メモ / 未処理理由</label>
                <input
                  data-testid="task-edit-automation-note"
                  value={editAutomationNote}
                  onChange={(e) => setEditAutomationNote(e.target.value)}
                  placeholder="例: Terraform apply で権限不足エラー、手動確認が必要"
                  className="w-full bg-slate-900 border border-slate-700 rounded-lg px-3 py-1.5 text-xs"
                />
              </div>
              <div className="grid grid-cols-1 gap-2">
                <div>
                  <label className="block text-xs text-slate-400 mb-1">親タスク（ボード内）</label>
                  <select
                    value={editParentTaskId}
                    onChange={(e) => setEditParentTaskId(e.target.value)}
                    className="w-full bg-slate-900 border border-slate-700 rounded-lg px-2 py-1.5 text-xs"
                  >
                    <option value="">なし</option>
                    {tasks
                      .filter((other) => other.id !== selectedTask.id)
                      .map((other) => (
                        <option key={other.id} value={other.id}>
                          {other.github_issue_number ? `#${other.github_issue_number} ` : ''}
                          {other.title}
                        </option>
                      ))}
                  </select>
                </div>
                <div className="grid grid-cols-2 gap-2">
                  <div>
                    <label className="block text-xs text-slate-400 mb-1">親Issue番号 (GitHub)</label>
                    <input
                      type="number"
                      min={0}
                      value={editParentIssueNum}
                      onChange={(e) => setEditParentIssueNum(e.target.value)}
                      placeholder="例: 42"
                      className="w-full bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs font-mono"
                    />
                  </div>
                  <div>
                    <label className="block text-xs text-slate-400 mb-1">親Issueタイトル</label>
                    <input
                      value={editParentIssueTitle}
                      onChange={(e) => setEditParentIssueTitle(e.target.value)}
                      placeholder="例: Epic: Auth Redesign"
                      className="w-full bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs"
                    />
                  </div>
                </div>
              </div>
              <div className="flex justify-end gap-2 pt-2 border-t border-slate-800/80">
                <button
                  type="button"
                  onClick={() => setIsEditingTask(false)}
                  className="px-3 py-1.5 text-xs text-slate-400 hover:text-slate-200"
                >
                  キャンセル
                </button>
                <button
                  type="submit"
                  data-testid="task-edit-save-btn"
                  disabled={busy}
                  className="inline-flex items-center gap-1.5 px-4 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium"
                >
                  <Save className="w-3.5 h-3.5" /> 保存
                </button>
              </div>
            </form>
          </div>
        </div>
      )}

      {/* NEW PROJECT MODAL */}
      {showNewProject && (
        <div className="fixed inset-0 z-50 bg-black/70 flex items-center justify-center p-4" onClick={() => setShowNewProject(false)}>
          <form
            onSubmit={handleCreateProject}
            onClick={(e) => e.stopPropagation()}
            className="w-full max-w-lg max-h-[90dvh] overflow-y-auto bg-slate-900 border border-slate-700 rounded-xl p-5 space-y-3"
          >
            <h3 className="text-base font-semibold text-white">Create Project</h3>
            <div>
              <label className="block text-xs text-slate-400 mb-1">Project Name</label>
              <input
                required
                value={projName}
                onChange={(e) => setProjName(e.target.value)}
                placeholder="vibe-planet"
                className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-sm"
              />
            </div>
            <LocalPathPicker
              label="Local Repo Path on Agent (optional)"
              value={projRepoPath}
              onChange={setProjRepoPath}
              onSelectFolderName={(name) => {
                if (!projName.trim()) setProjName(name);
              }}
              agents={agents}
              selectedAgentId={projAgentId}
              placeholder="/workspace/my-repo (leave empty for managed repo)"
            />
            <div>
              <label className="block text-xs text-slate-400 mb-1">HTTPS Git Repo URL (optional)</label>
              <input
                value={projRepoURL}
                onChange={(e) => setProjRepoURL(e.target.value)}
                placeholder="https://github.com/org/repo.git"
                className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-sm font-mono"
              />
            </div>
            <div className="grid grid-cols-2 gap-2">
              <div>
                <label className="block text-xs text-slate-400 mb-1">Default Agent</label>
                <select
                  value={projAgentId}
                  onChange={(e) => setProjAgentId(e.target.value)}
                  className="w-full bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-2 text-xs"
                >
                  <option value="">Auto</option>
                  {agents.map((a) => (
                    <option key={a.id} value={a.id}>
                      {a.name}
                    </option>
                  ))}
                </select>
              </div>
              <div>
                <label className="block text-xs text-slate-400 mb-1">Default Provider</label>
                <select
                  value={projProvider}
                  onChange={(e) => setProjProvider(e.target.value)}
                  className="w-full bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-2 text-xs"
                >
                  <option value="shell">shell</option>
                  <option value="claude">claude</option>
                  <option value="codex">codex</option>
                  <option value="opencode">opencode</option>
                  <option value="agy">agy (Antigravity)</option>
                </select>
              </div>
            </div>
            <div className="flex justify-end gap-2 pt-2">
              <button type="button" onClick={() => setShowNewProject(false)} className="px-3 py-1.5 text-xs text-slate-400">
                Cancel
              </button>
              <button
                type="submit"
                disabled={busy}
                className="px-4 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium"
              >
                Create Project
              </button>
            </div>
          </form>
        </div>
      )}

      {/* NEW TASK MODAL */}
      {showNewTask && (
        <div className="fixed inset-0 z-50 bg-black/70 flex items-center justify-center p-4" onClick={() => setShowNewTask(false)}>
          <form
            data-testid="new-task-modal"
            onSubmit={handleCreateTask}
            onClick={(e) => e.stopPropagation()}
            className="w-full max-w-lg max-h-[90dvh] overflow-y-auto bg-slate-900 border border-slate-700 rounded-xl p-5 space-y-3"
          >
            <h3 className="text-base font-semibold text-white">Create Kanban Task</h3>
            <div>
              <label className="block text-xs text-slate-400 mb-1">対象プロジェクト *</label>
              <SearchableProjectSelect
                variant="inline"
                required
                ariaLabel="対象プロジェクト"
                selectTestId="new-task-project-select"
                searchInputTestId="new-task-project-search"
                optionTestIdPrefix="new-task-project-option"
                options={newTaskProjectOptions}
                value={taskProjectId || projectFilterId || workspaceScopedProjects[0]?.id || projects[0]?.id || ''}
                onChange={setTaskProjectId}
              />
            </div>
            <div>
              <label className="block text-xs text-slate-400 mb-1">Title</label>
              <input
                required
                value={taskTitle}
                onChange={(e) => setTaskTitle(e.target.value)}
                placeholder="Implement feature / fix bug..."
                className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-sm"
              />
            </div>
            <div>
              <label className="block text-xs text-slate-400 mb-1">Prompt / Acceptance Criteria / Shell Script</label>
              <textarea
                rows={4}
                value={taskDesc}
                onChange={(e) => setTaskDesc(e.target.value)}
                placeholder="Describe what the coding agent should build or run..."
                className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-sm"
              />
            </div>
            <div>
              <label className="block text-xs text-slate-400 mb-1">
                完了条件 (1行1項目・任意／未設定時は自動化が最初に設定)
              </label>
              <textarea
                data-testid="new-task-completion-criteria-input"
                rows={3}
                value={taskCompletionCriteria}
                onChange={(e) => setTaskCompletionCriteria(e.target.value)}
                placeholder={'例:\n修正対象のテストが全件パスする\n残件は別タスク (route:followup) に切り出す'}
                className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs"
              />
            </div>
            <div className="grid grid-cols-3 gap-2">
              <div>
                <label className="block text-xs text-slate-400 mb-1">State / Column</label>
                <select
                  data-testid="new-task-status-select"
                  value={taskStatus}
                  onChange={(e) => setTaskStatus(e.target.value as TaskStatus)}
                  className="w-full bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-2 text-xs"
                >
                  {statusOptionsWithCurrent(taskStatus).map((c) => (
                    <option key={c.id} value={c.id}>
                      {c.label}
                    </option>
                  ))}
                </select>
              </div>
              <div>
                <label className="block text-xs text-slate-400 mb-1">Priority</label>
                <select
                  value={taskPriority}
                  onChange={(e) => setTaskPriority(e.target.value as TaskPriority)}
                  className="w-full bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-2 text-xs"
                >
                  <option value="low">Low</option>
                  <option value="medium">Medium</option>
                  <option value="high">High</option>
                  <option value="urgent">Urgent</option>
                </select>
              </div>
              <div>
                <label className="block text-xs text-slate-400 mb-1">Provider</label>
                <select
                  value={taskProvider}
                  onChange={(e) => setTaskProvider(e.target.value)}
                  className="w-full bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-2 text-xs"
                >
                  <option value="shell">shell</option>
                  <option value="claude">claude</option>
                  <option value="codex">codex</option>
                  <option value="opencode">opencode</option>
                  <option value="agy">agy (Antigravity)</option>
                  <option value="copilot">copilot</option>
                </select>
              </div>
            </div>
            <div className="space-y-1.5">
              <label className="block text-xs text-slate-400">Labels (comma-separated / チップ選択)</label>
              {activeLabelCatalog.length > 0 && (
                <div className="flex flex-wrap gap-1 p-2 rounded-lg bg-slate-950/70 border border-slate-800 max-h-24 overflow-y-auto">
                  {activeLabelCatalog.map((def) => {
                    const currentList = taskLabels
                      .split(',')
                      .map((s) => s.trim())
                      .filter(Boolean);
                    const selected = currentList.some((l) => l.toLowerCase() === def.name.toLowerCase());
                    return (
                      <button
                        key={def.name}
                        type="button"
                        data-testid={`new-task-label-chip-${def.name}`}
                        title={def.description || def.name}
                        onClick={() => {
                          const next = toggleLabelWithCatalog(currentList, def.name, activeLabelCatalog);
                          setTaskLabels(next.join(', '));
                        }}
                        className={`text-[10px] font-mono px-1.5 py-0.5 rounded border transition ${
                          selected
                            ? `${labelBadgeClass(def.name, activeLabelCatalog)} ring-1 ring-indigo-400`
                            : 'bg-slate-900 border-slate-800 text-slate-400 hover:border-slate-600'
                        }`}
                      >
                        {selected ? '✓ ' : '+ '}
                        {def.name}
                      </button>
                    );
                  })}
                </div>
              )}
              <input
                data-testid="new-task-labels-input"
                value={taskLabels}
                onChange={(e) => setTaskLabels(e.target.value)}
                placeholder="kind:vuln, review:triage, env:prod"
                className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs"
              />
            </div>
            <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
              <div>
                <label className="block text-xs text-slate-400 mb-1">親タスク（任意）</label>
                <select
                  value={taskParentTaskId}
                  onChange={(e) => setTaskParentTaskId(e.target.value)}
                  className="w-full bg-slate-950 border border-slate-700 rounded-lg px-2 py-2 text-xs"
                >
                  <option value="">なし</option>
                  {workspaceScopedTasks.map((t) => (
                    <option key={t.id} value={t.id}>
                      {t.github_issue_number ? `#${t.github_issue_number} ` : ''}
                      {t.title}
                    </option>
                  ))}
                </select>
              </div>
              <div>
                <label className="block text-xs text-slate-400 mb-1">親Issue番号</label>
                <input
                  type="number"
                  min={0}
                  value={taskParentIssueNum}
                  onChange={(e) => setTaskParentIssueNum(e.target.value)}
                  placeholder="#42"
                  className="w-full bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-2 text-xs font-mono"
                />
              </div>
              <div>
                <label className="block text-xs text-slate-400 mb-1">親Issueタイトル</label>
                <input
                  value={taskParentIssueTitle}
                  onChange={(e) => setTaskParentIssueTitle(e.target.value)}
                  placeholder="Epic名"
                  className="w-full bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-2 text-xs"
                />
              </div>
            </div>
            <div className="flex justify-end gap-2 pt-2">
              <button type="button" onClick={() => setShowNewTask(false)} className="px-3 py-1.5 text-xs text-slate-400">
                Cancel
              </button>
              <button
                type="submit"
                data-testid="new-task-submit-btn"
                disabled={busy}
                className="px-4 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium"
              >
                Create Task
              </button>
            </div>
          </form>
        </div>
      )}

      {/* KANBAN WORKSPACE MODAL */}
      <KanbanWorkspaceModal
        open={showWorkspaceModal}
        workspace={editingWorkspace}
        projects={projects}
        agents={agents}
        tasks={enrichedTasks}
        initialProjectCEL={activeKanbanWorkspace?.project_cel || ''}
        initialFilterCEL={celFilter}
        initialGroupByParent={groupByParent}
        busy={busy}
        onClose={() => {
          setShowWorkspaceModal(false);
          setEditingWorkspace(null);
        }}
        onSave={handleSaveWorkspace}
        onWorkspaceSynced={(updated) => {
          onKanbanWorkspacesChange?.((prev) => prev.map((w) => (w.id === updated.id ? updated : w)));
          setEditingWorkspace(updated);
          onRefresh();
        }}
        onDelete={handleDeleteWorkspace}
        onOpenModelSettings={onOpenModelSettings}
      />

      {/* KANBAN PLAYBOOK PIPELINE DRAWER */}
      <KanbanPlaybookDrawer
        open={showPlaybookDrawer && Boolean(activeKanbanWorkspace)}
        workspace={activeKanbanWorkspace}
        tasks={filteredTasks}
        projects={projects}
        onClose={() => setShowPlaybookDrawer(false)}
        onWorkspaceUpdated={(updated) => {
          onKanbanWorkspacesChange?.((prev) => prev.map((w) => (w.id === updated.id ? updated : w)));
        }}
      />

      {/* KANBAN BATCH DECISION MODAL */}
      <KanbanBatchDecisionModal
        open={showBatchDecisionModal && Boolean(activeKanbanWorkspace)}
        workspace={activeKanbanWorkspace}
        tasks={filteredTasks}
        projects={projects}
        onClose={() => setShowBatchDecisionModal(false)}
        onApproved={(res) => {
          if (res.workspace) {
            onKanbanWorkspacesChange?.((prev) =>
              prev.map((w) => (w.id === res.workspace.id ? res.workspace : w))
            );
          }
          const learnedMsg =
            res.learned_rules && res.learned_rules.length > 0
              ? `（自動通過ルール ${res.learned_rules.length} 件を学習）`
              : '';
          setNotice(`${res.approved_count} 件のタスクを承認して次ステップへ進めました${learnedMsg}`);
          onRefresh();
        }}
      />

      {/* KANBAN WORKSPACE SCHEDULE DRAWER */}
      <KanbanScheduleDrawer
        open={showScheduleDrawer && Boolean(activeKanbanWorkspace)}
        workspace={activeKanbanWorkspace}
        projects={projects}
        agents={agents}
        liveEvents={liveEvents}
        onClose={() => setShowScheduleDrawer(false)}
        onOpenSession={(sid) => {
          onClearAutomatedUnread?.(sid);
          setShowScheduleDrawer(false);
          onOpenChatSession?.(sid);
        }}
        onWorkspaceUpdated={(updated) => {
          onKanbanWorkspacesChange?.((prev) => prev.map((w) => (w.id === updated.id ? updated : w)));
        }}
        onEditWorkspace={(ws) => {
          setEditingWorkspace(ws);
          setShowWorkspaceModal(true);
        }}
      />

      {/* KANBAN AUTOMATED EXECUTION LOGS DRAWER */}
      {showAutomatedDrawer && (
        <div
          className="fixed inset-0 z-50 bg-black/65 backdrop-blur-[2px] flex justify-end"
          onClick={() => setShowAutomatedDrawer(false)}
        >
          <div
            role="dialog"
            aria-modal="true"
            aria-label="自動実行ログ"
            data-testid="kanban-auto-sessions-drawer"
            onClick={(e) => e.stopPropagation()}
            className="w-full max-w-lg h-full bg-slate-950 border-l border-slate-800 shadow-2xl flex flex-col"
          >
            <div className="px-4 py-3 border-b border-slate-800 flex items-center justify-between gap-2">
              <div className="flex items-center gap-2 min-w-0">
                <Bot className="w-4 h-4 text-amber-400 shrink-0" />
                <div className="min-w-0">
                  <h2 className="text-sm font-semibold text-white truncate">自動実行ログ</h2>
                  <p className="text-[11px] text-slate-400 truncate">
                    定期実行・自律実行・Hook の履歴（チャット未読には含まれません）
                  </p>
                </div>
              </div>
              <button
                type="button"
                onClick={() => setShowAutomatedDrawer(false)}
                aria-label="自動実行ログを閉じる"
                className="p-1.5 rounded-lg text-slate-400 hover:text-white hover:bg-slate-900"
              >
                <X className="w-4 h-4" />
              </button>
            </div>

            <div className="px-4 py-2.5 border-b border-slate-800/80 flex flex-wrap items-center gap-1.5 text-[11px]">
              {(
                [
                  ['all', `すべて (${automatedSessionsInScope.length})`],
                  ['running', `実行中 (${runningAutomatedInScopeCount})`],
                  ['schedule', '定期実行'],
                  ['autopilot', '自律実行'],
                  ['hook', 'Hook'],
                ] as const
              ).map(([id, label]) => (
                <button
                  key={id}
                  type="button"
                  onClick={() => setAutomatedKindFilter(id)}
                  className={`px-2 py-1 rounded-md border transition ${
                    automatedKindFilter === id
                      ? 'bg-amber-500/20 border-amber-500/45 text-amber-200 font-medium'
                      : 'bg-slate-900/70 border-slate-800 text-slate-400 hover:text-slate-200'
                  }`}
                >
                  {label}
                </button>
              ))}
            </div>

            <div className="flex-1 overflow-y-auto p-3 space-y-2">
              {filteredAutomatedSessions.length === 0 ? (
                <div className="py-12 text-center space-y-2">
                  <Bot className="w-7 h-7 text-slate-700 mx-auto" />
                  <div className="text-xs text-slate-400">該当する自動実行セッションはありません</div>
                </div>
              ) : (
                filteredAutomatedSessions.map((sess) => {
                  const meta = getAutomatedOriginMeta(sess);
                  const kind = meta?.kind || 'automated';
                  const KindIcon =
                    kind === 'schedule' ? CalendarClock : kind === 'hook' ? Zap : Bot;
                  const linkedTask = sess.task_id ? taskById.get(sess.task_id) : undefined;
                  const proj = sess.project_id ? projectById.get(sess.project_id) : undefined;
                  const running = isActiveSessionStatus(sess.status);

                  return (
                    <div
                      key={sess.id}
                      data-origin="automated"
                      data-automated-kind={kind}
                      className="p-3 rounded-xl bg-amber-500/[0.04] border border-amber-500/25 border-dashed space-y-2"
                    >
                      <div className="flex items-start justify-between gap-2">
                        <div className="min-w-0 flex-1 space-y-1">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <span
                              className={`inline-flex items-center gap-1 text-[10px] px-1.5 py-0.5 rounded border font-medium ${
                                kind === 'autopilot'
                                  ? 'bg-violet-500/15 text-violet-300 border-violet-500/35'
                                  : 'bg-amber-500/15 text-amber-300 border-amber-500/35'
                              }`}
                            >
                              <KindIcon className="w-2.5 h-2.5 shrink-0" />
                              <span>{meta?.badgeLabel || '自動実行'}</span>
                            </span>
                            <span
                              className={`text-[10px] px-1.5 py-0.5 rounded border font-mono ${
                                running
                                  ? 'bg-indigo-500/15 text-indigo-300 border-indigo-500/35'
                                  : sess.status === 'failed'
                                    ? 'bg-rose-500/15 text-rose-300 border-rose-500/35'
                                    : 'bg-emerald-500/15 text-emerald-300 border-emerald-500/35'
                              }`}
                            >
                              {sess.status}
                            </span>
                            <span className="text-[10px] px-1.5 py-0.5 rounded bg-slate-900 border border-slate-800 font-mono text-slate-300">
                              {sess.provider}
                            </span>
                            {proj && (
                              <span className="text-[10px] text-slate-400 truncate max-w-[140px]">
                                {proj.name}
                              </span>
                            )}
                          </div>
                          <div className="text-xs font-medium text-slate-100 break-words">
                            {sess.title || sess.prompt || sess.id}
                          </div>
                        </div>
                        <span className="text-[10px] font-mono text-slate-500 shrink-0">
                          {new Date(sess.updated_at || sess.created_at).toLocaleString('ja-JP')}
                        </span>
                      </div>

                      <div className="flex flex-wrap items-center justify-end gap-1.5 pt-1.5 border-t border-slate-800/70">
                        {linkedTask && (
                          <button
                            type="button"
                            onClick={() => {
                              setShowAutomatedDrawer(false);
                              onSelectTask(linkedTask);
                            }}
                            className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-slate-900 hover:bg-slate-800 border border-slate-700 text-[11px] text-slate-200 transition"
                          >
                            <Eye className="w-3 h-3 text-indigo-400" />
                            タスクを開く
                          </button>
                        )}
                        {onOpenChatSession && (
                          <button
                            type="button"
                            onClick={() => {
                              onClearAutomatedUnread?.(sess.id);
                              setShowAutomatedDrawer(false);
                              onOpenChatSession(sess.id);
                            }}
                            className="inline-flex items-center gap-1 px-2.5 py-1 rounded-md bg-amber-500/15 hover:bg-amber-500/25 border border-amber-500/40 text-[11px] font-medium text-amber-100 transition"
                          >
                            <ExternalLink className="w-3 h-3" />
                            ログを開く
                          </button>
                        )}
                      </div>
                    </div>
                  );
                })
              )}
            </div>
          </div>
        </div>
      )}

      {/* GITHUB ISSUE SYNC MODAL */}
      <GitHubSyncModal
        open={showGitHubSync}
        projects={
          workspaceScopedProjects.length > 0
            ? [
                ...workspaceScopedProjects,
                ...projects.filter((p) => !workspaceScopedProjectIds.has(p.id)),
              ]
            : projects
        }
        agents={agents}
        defaultProjectId={projectFilterId || workspaceScopedProjects[0]?.id || projects[0]?.id || ''}
        defaultRepo={activeKanbanWorkspace?.github_repo}
        defaultCEL={celFilter}
        onClose={() => setShowGitHubSync(false)}
        onSynced={(res: GitHubSyncResponse) => {
          setNotice(
            `GitHub (${res.github_repo}) から同期完了: 新規 ${res.imported}件 / 更新 ${res.updated}件`
          );
          onRefresh();
        }}
      />

      <ImportProjectsModal
        open={showImportProjects}
        onClose={() => setShowImportProjects(false)}
        onImported={() => {
          onRefresh();
        }}
      />
    </div>
  );
}
