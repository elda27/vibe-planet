import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertCircle,
  AlertTriangle,
  ArrowUpDown,
  BookOpen,
  CalendarClock,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  ChevronsDownUp,
  ChevronsUpDown,
  Clock,
  Cpu,
  Download,
  ExternalLink,
  Eye,
  Filter,
  FolderPlus,
  GitBranch,
  Layers,
  LayoutGrid,
  List,
  Loader2,
  MoreHorizontal,
  Pencil,
  Play,
  Plus,
  RefreshCw,
  RotateCcw,
  Save,
  Search,
  ShieldAlert,
  SlidersHorizontal,
  Sparkles,
  Trash2,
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
  Task,
  TaskAttempt,
  TaskPriority,
  TaskStatus,
  Workspace,
  apiFetch,
} from '../api/client';
import { GitHubSyncModal } from '../components/GitHubSyncModal';
import { ImportProjectsModal } from '../components/ImportProjectsModal';
import { KanbanCelBuilder } from '../components/KanbanCelBuilder';
import { KanbanScheduleDrawer } from '../components/KanbanScheduleDrawer';
import {
  CEL_DOCS_URL,
  DEFAULT_KANBAN_COLUMNS,
  KanbanWorkspaceModal,
  ResolvedKanbanColumn,
  dotClassForColor,
  resolveWorkspaceColumns,
} from '../components/KanbanWorkspaceModal';
import { LocalPathPicker } from '../components/LocalPathPicker';
import { ModelSelect } from '../components/ModelSelect';
import { SearchableProjectSelect, buildProjectSelectOptions } from '../components/SearchableProjectSelect';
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

interface Props {
  projects: Project[];
  agents: Agent[];
  tasks: Task[];
  workspaces: Workspace[];
  sessions?: AgentSession[];
  kanbanWorkspaces?: KanbanWorkspace[];
  onKanbanWorkspacesChange?: (updater: KanbanWorkspace[] | ((prev: KanbanWorkspace[]) => KanbanWorkspace[])) => void;
  selectedKanbanWorkspaceId?: string;
  onSelectKanbanWorkspace?: (id: string) => void;
  initialProjectFilterRequest?: { projectId: string; nonce: number } | null;
  onConsumeInitialProjectFilter?: () => void;
  selectedTask: Task | null;
  onSelectTask: (t: Task | null) => void;
  onViewingSessionChange?: (sessionId: string) => void;
  onRefresh: () => void;
  onOpenWorkspaceChat?: (workspaceId: string) => void;
  onOpenModelSettings?: () => void;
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
  initialProjectFilterRequest,
  onConsumeInitialProjectFilter,
  selectedTask,
  onSelectTask,
  onViewingSessionChange,
  onRefresh,
  onOpenWorkspaceChat,
  onOpenModelSettings,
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
    (id: string) => {
      if (onSelectKanbanWorkspace) {
        onSelectKanbanWorkspace(id);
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
  const [showScheduleDrawer, setShowScheduleDrawer] = useState(false);
  const [showGitHubSync, setShowGitHubSync] = useState(false);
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
  const [runModel, setRunModel] = useState('');
  const [runEffort, setRunEffort] = useState('');
  const [runPermGate, setRunPermGate] = useState(false);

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
    if (activeKanbanWorkspaceId && !kanbanWorkspaces.some((w) => w.id === activeKanbanWorkspaceId)) {
      setActiveKanbanWorkspaceId('');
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
    setActiveKanbanWorkspaceId('');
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
    return tasks.map((t) => {
      if (!t.active_session_id) return t;
      const liveSess = sessionById.get(t.active_session_id);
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
      setIsEditingTask(false);
      return;
    }
    setRunAgentId(selectedTask.target_agent_id || '');
    setRunProvider(selectedTask.target_provider || 'shell');
    setIsEditingTask(false);
    setEditTitle(selectedTask.title);
    setEditDesc(selectedTask.description || '');
    setEditStatus(selectedTask.status);
    setEditPriority(selectedTask.priority);
    setEditProvider(selectedTask.target_provider || 'shell');
    setEditAgentId(selectedTask.target_agent_id || '');
    setEditLabels((selectedTask.labels || []).join(', '));
    setEditAutomationNote(selectedTask.automation_note || '');
    setEditParentTaskId(selectedTask.parent_task_id || '');
    setEditParentIssueNum(selectedTask.parent_issue_number ? String(selectedTask.parent_issue_number) : '');
    setEditParentIssueTitle(selectedTask.parent_issue_title || '');
    apiFetch<{ attempts: TaskAttempt[] }>(`/api/v1/tasks/${selectedTask.id}/attempts`)
      .then((res) => setAttempts(res.attempts || []))
      .catch(() => {});
    apiFetch<{ runs: KanbanHookRun[] }>(`/api/v1/tasks/${selectedTask.id}/hook-runs`)
      .then((res) => setHookRuns(res.runs || []))
      .catch(() => {});
  }, [selectedTask?.id, selectedTask?.active_session_id]);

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
        }),
      });
      setTaskTitle('');
      setTaskDesc('');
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
          model: effectiveProvider === 'shell' ? '' : runModel.trim(),
          reasoning_effort: effectiveProvider === 'shell' ? '' : runEffort.trim(),
          require_permission: runPermGate,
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

  const activeWorkspace = selectedTask?.active_workspace_id
    ? workspaces.find((w) => w.id === selectedTask.active_workspace_id)
    : undefined;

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
        <span className="inline-flex items-center gap-1 text-[10px] px-1.5 py-0.5 rounded bg-amber-500/20 border border-amber-500/40 text-amber-200 font-medium">
          <ShieldAlert className="w-3 h-3 shrink-0" /> 承認 / 回答待ち
        </span>
      );
    }
    if (as === 'failed' && needsAttn) {
      return (
        <span className="inline-flex items-center gap-1 text-[10px] px-1.5 py-0.5 rounded bg-rose-500/20 border border-rose-500/40 text-rose-200 font-medium">
          <AlertCircle className="w-3 h-3 shrink-0" /> 未処理 (失敗)
        </span>
      );
    }
    if (as === 'cancelled' && needsAttn) {
      return (
        <span className="inline-flex items-center gap-1 text-[10px] px-1.5 py-0.5 rounded bg-amber-500/15 border border-amber-500/35 text-amber-200">
          <AlertTriangle className="w-3 h-3 shrink-0" /> 未処理 (中断)
        </span>
      );
    }
    if (needsAttn) {
      return (
        <span className="inline-flex items-center gap-1 text-[10px] px-1.5 py-0.5 rounded bg-rose-500/20 border border-rose-500/40 text-rose-200 font-medium">
          <AlertTriangle className="w-3 h-3 shrink-0" /> 要対応
        </span>
      );
    }
    if (as === 'running') {
      return (
        <span className="inline-flex items-center gap-1 text-[10px] px-1.5 py-0.5 rounded bg-indigo-500/20 border border-indigo-500/40 text-indigo-200 font-medium">
          <Loader2 className="w-3 h-3 shrink-0 animate-spin" /> 作業中
        </span>
      );
    }
    if (as === 'completed' && (t.status === 'in_review' || t.status === 'verifying' || t.status === 'mitigated')) {
      return (
        <span className="inline-flex items-center gap-1 text-[10px] px-1.5 py-0.5 rounded bg-emerald-500/15 border border-emerald-500/35 text-emerald-300">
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
                          onClick={() => setProjectFilterId((prev) => (prev === p.id ? '' : p.id))}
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

      {/* VIBE KANBAN + PASEO SPLIT STUDIO DRAWER (WITH FULL TASK EDITING) */}
      {selectedTask && (
        <div
          className="fixed inset-0 z-40 bg-black/60 backdrop-blur-xs flex justify-end"
          onClick={() => onSelectTask(null)}
        >
          <div
            className="w-full max-w-4xl bg-slate-950 border-l border-slate-800 h-full flex flex-col p-5 gap-4 overflow-y-auto"
            onClick={(e) => e.stopPropagation()}
          >
            <div className="flex items-start justify-between gap-3">
              <div className="space-y-1 flex-1 min-w-0">
                <div className="flex flex-wrap items-center gap-2">
                  <span className={`text-[10px] px-2 py-0.5 rounded capitalize ${PRIORITY_BADGE[selectedTask.priority]}`}>
                    {selectedTask.priority}
                  </span>
                  <select
                    data-testid="task-drawer-status-select"
                    value={selectedTask.status}
                    onChange={(e) => handleMove(selectedTask.id, e.target.value as TaskStatus)}
                    className="bg-slate-900 border border-slate-700 rounded px-2 py-0.5 text-xs"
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
                      className="inline-flex items-center gap-1 text-[11px] font-mono px-2 py-0.5 rounded bg-slate-900 border border-slate-700 text-indigo-300 hover:border-indigo-500"
                    >
                      <span>
                        {selectedTask.github_repo ? `${selectedTask.github_repo}#` : '#'}
                        {selectedTask.github_issue_number}
                      </span>
                      <ExternalLink className="w-3 h-3" />
                    </a>
                  ) : null}
                  {selectedTask.parent_issue_number ? (
                    <span className="inline-flex items-center gap-1 text-[11px] px-2 py-0.5 rounded bg-indigo-500/15 text-indigo-300">
                      <Layers className="w-3 h-3" /> 親Issue #{selectedTask.parent_issue_number}
                      {selectedTask.parent_issue_title ? `: ${selectedTask.parent_issue_title}` : ''}
                    </span>
                  ) : null}
                </div>
                <h2 className="text-lg font-semibold text-white">{selectedTask.title}</h2>
                {selectedTask.automation_note && !isEditingTask && (
                  <div
                    data-testid="task-drawer-automation-note"
                    className={`text-xs px-3 py-2 rounded-lg border ${
                      computeTaskNeedsAttention(selectedTask.status, selectedTask.agent_status)
                        ? 'bg-rose-500/10 border-rose-500/35 text-rose-200'
                        : 'bg-slate-900 border-slate-800 text-slate-300'
                    }`}
                  >
                    <div className="text-[10px] font-semibold uppercase tracking-wide opacity-75 mb-0.5">
                      エージェント実行メモ / 未処理詳細
                    </div>
                    <div className="whitespace-pre-wrap">{selectedTask.automation_note}</div>
                  </div>
                )}
                {selectedTask.description && !isEditingTask && (
                  <p className="text-xs text-slate-400 whitespace-pre-wrap">{selectedTask.description}</p>
                )}
                {!isEditingTask && selectedTask.labels?.length > 0 && (
                  <div className="flex flex-wrap gap-1 pt-1">
                    {selectedTask.labels.map((l) => (
                      <span
                        key={l}
                        className={`text-[10px] px-2 py-0.5 rounded border ${labelBadgeClass(
                          l,
                          activeKanbanWorkspace?.label_catalog
                        )}`}
                      >
                        {l}
                      </span>
                    ))}
                  </div>
                )}
              </div>
              <div className="flex items-center gap-2 shrink-0">
                {!isTerminalTaskStatus(selectedTask.status) && (
                  <button
                    type="button"
                    data-testid="task-rollback-handoff-btn"
                    disabled={busy}
                    onClick={() => handleRollbackHandoff(selectedTask)}
                    title="このタスクをロールバック済 (done + outcome:rolled-back) にして別系統タスクを起票"
                    className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg text-xs border bg-rose-950/60 hover:bg-rose-900/70 border-rose-500/40 text-rose-200 transition disabled:opacity-50"
                  >
                    <RotateCcw className="w-3.5 h-3.5" /> ロールバックして別系統起票
                  </button>
                )}
                <button
                  type="button"
                  data-testid="task-edit-toggle-btn"
                  onClick={() => setIsEditingTask((v) => !v)}
                  className={`inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg text-xs border transition ${
                    isEditingTask
                      ? 'bg-indigo-600 border-indigo-500 text-white'
                      : 'bg-slate-900 hover:bg-slate-800 border-slate-700 text-slate-200'
                  }`}
                >
                  <Pencil className="w-3.5 h-3.5" /> {isEditingTask ? '編集を閉じる' : '編集'}
                </button>
                <button
                  onClick={() => handleDeleteTask(selectedTask.id)}
                  className="p-1.5 rounded-lg bg-slate-900 hover:bg-rose-950 text-slate-400 hover:text-rose-400"
                  title="Delete task"
                >
                  <Trash2 className="w-4 h-4" />
                </button>
                <button
                  data-testid="task-drawer-close"
                  onClick={() => onSelectTask(null)}
                  className="p-1.5 rounded-lg bg-slate-900 hover:bg-slate-800 text-slate-300"
                >
                  <X className="w-4 h-4" />
                </button>
              </div>
            </div>

            {/* Inline Task Editor */}
            {isEditingTask && (
              <form
                data-testid="task-edit-form"
                onSubmit={handleSaveTaskEdit}
                className="p-4 rounded-xl bg-slate-900 border border-indigo-500/40 space-y-3"
              >
                <div>
                  <label className="block text-xs text-slate-400 mb-1">タイトル *</label>
                  <input
                    required
                    data-testid="task-edit-title"
                    value={editTitle}
                    onChange={(e) => setEditTitle(e.target.value)}
                    className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-1.5 text-sm text-white"
                  />
                </div>
                <div>
                  <label className="block text-xs text-slate-400 mb-1">説明 / プロンプト</label>
                  <textarea
                    rows={3}
                    data-testid="task-edit-description"
                    value={editDesc}
                    onChange={(e) => setEditDesc(e.target.value)}
                    className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-1.5 text-xs text-slate-100"
                  />
                </div>
                <div className="grid grid-cols-2 sm:grid-cols-4 gap-2">
                  <div>
                    <label className="block text-xs text-slate-400 mb-1">状態</label>
                    <select
                      data-testid="task-edit-status"
                      value={editStatus}
                      onChange={(e) => setEditStatus(e.target.value as TaskStatus)}
                      className="w-full bg-slate-950 border border-slate-700 rounded-lg px-2 py-1.5 text-xs"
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
                      className="w-full bg-slate-950 border border-slate-700 rounded-lg px-2 py-1.5 text-xs"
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
                      className="w-full bg-slate-950 border border-slate-700 rounded-lg px-2 py-1.5 text-xs"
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
                      className="w-full bg-slate-950 border border-slate-700 rounded-lg px-2 py-1.5 text-xs"
                    >
                      <option value="">Auto</option>
                      {agents
                        .filter((a) => a.status !== 'revoked')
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
                    <div className="flex flex-wrap gap-1 p-2 rounded-lg bg-slate-950/70 border border-slate-800 max-h-28 overflow-y-auto">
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
                    data-testid="task-edit-labels"
                    value={editLabels}
                    onChange={(e) => setEditLabels(e.target.value)}
                    placeholder="kind:vuln, review:pre-update, env:prod"
                    className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-1.5 text-xs"
                  />
                </div>
                <div>
                  <label className="block text-xs text-slate-400 mb-1">エージェント状況メモ / 未処理理由</label>
                  <input
                    data-testid="task-edit-automation-note"
                    value={editAutomationNote}
                    onChange={(e) => setEditAutomationNote(e.target.value)}
                    placeholder="例: Terraform apply で権限不足エラー、手動確認が必要"
                    className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-1.5 text-xs"
                  />
                </div>
                <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
                  <div>
                    <label className="block text-xs text-slate-400 mb-1">親タスク（ボード内）</label>
                    <select
                      value={editParentTaskId}
                      onChange={(e) => setEditParentTaskId(e.target.value)}
                      className="w-full bg-slate-950 border border-slate-700 rounded-lg px-2 py-1.5 text-xs"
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
                  <div>
                    <label className="block text-xs text-slate-400 mb-1">親Issue番号 (GitHub)</label>
                    <input
                      type="number"
                      min={0}
                      value={editParentIssueNum}
                      onChange={(e) => setEditParentIssueNum(e.target.value)}
                      placeholder="例: 42"
                      className="w-full bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs font-mono"
                    />
                  </div>
                  <div>
                    <label className="block text-xs text-slate-400 mb-1">親Issueタイトル</label>
                    <input
                      value={editParentIssueTitle}
                      onChange={(e) => setEditParentIssueTitle(e.target.value)}
                      placeholder="例: Epic: Auth Redesign"
                      className="w-full bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs"
                    />
                  </div>
                </div>
                <div className="flex justify-end gap-2 pt-1">
                  <button
                    type="button"
                    onClick={() => setIsEditingTask(false)}
                    className="px-3 py-1.5 text-xs text-slate-400"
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
            )}

            {/* Run Agent Attempt Launcher */}
            <div className="p-3 rounded-xl bg-slate-900/90 border border-slate-800 flex flex-wrap items-center gap-2.5">
              <div className="flex items-center gap-1.5 text-xs text-slate-300">
                <Cpu className="w-4 h-4 text-indigo-400" />
                <select
                  value={runAgentId}
                  onChange={(e) => setRunAgentId(e.target.value)}
                  className="bg-slate-950 border border-slate-700 rounded px-2 py-1 text-xs"
                >
                  <option value="">Auto-select online agent</option>
                  {agents
                    .filter((a) => a.status !== 'revoked')
                    .map((a) => (
                      <option key={a.id} value={a.id}>
                        {a.name} ({a.status})
                      </option>
                    ))}
                </select>
              </div>
              <select
                value={runProvider}
                onChange={(e) => {
                  setRunProvider(e.target.value);
                  setRunModel('');
                  setRunEffort('');
                }}
                className="bg-slate-950 border border-slate-700 rounded px-2 py-1 text-xs"
              >
                <option value="shell">shell (Built-in)</option>
                <option value="claude">claude</option>
                <option value="codex">codex</option>
                <option value="opencode">opencode</option>
                <option value="agy">agy (Antigravity)</option>
                <option value="copilot">copilot</option>
              </select>
              <ModelSelect
                provider={runProvider}
                agentId={
                  runAgentId ||
                  selectedTask.target_agent_id ||
                  agents.find((a) => a.status === 'online')?.id
                }
                value={runModel}
                effort={runEffort}
                onOpenModelSettings={onOpenModelSettings}
                onChange={(nextModel, nextEffort) => {
                  setRunModel(nextModel);
                  setRunEffort(nextEffort);
                }}
              />
              <label className="flex items-center gap-1 text-xs text-slate-400 cursor-pointer">
                <input
                  type="checkbox"
                  checked={runPermGate}
                  onChange={(e) => setRunPermGate(e.target.checked)}
                />
                Approval gate
              </label>
              <button
                onClick={() => handleStartAttempt(selectedTask)}
                disabled={busy}
                className="ml-auto inline-flex items-center gap-1.5 px-3.5 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 disabled:opacity-50 text-white text-xs font-medium"
              >
                <Play className="w-3.5 h-3.5" /> Launch Agent Attempt
              </button>
            </div>

            {attempts.length > 0 && (
              <div className="flex flex-wrap gap-2 text-[11px]">
                {attempts.map((a) => (
                  <span
                    key={a.id}
                    className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-md bg-slate-900 border border-slate-800 text-slate-300"
                  >
                    <Clock className="w-3 h-3 text-slate-500" />
                    <span className="font-mono text-indigo-300">{a.branch}</span>
                    <span>• {a.provider}</span>
                    <span className="text-emerald-400">({a.status})</span>
                  </span>
                ))}
              </div>
            )}

            {hookRuns.length > 0 && (
              <div
                data-testid="task-hook-runs"
                className="p-3 rounded-xl bg-slate-900/80 border border-slate-800 space-y-2"
              >
                <div className="flex items-center gap-1.5 text-xs font-medium text-amber-300">
                  <Zap className="w-3.5 h-3.5" />
                  <span>カラム Hook 実行履歴 ({hookRuns.length})</span>
                </div>
                <div className="space-y-1.5 max-h-40 overflow-y-auto">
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
                              className={`truncate max-w-md ${
                                run.error_message ? 'text-rose-300' : 'text-slate-400'
                              }`}
                            >
                              {run.error_message || run.summary}
                            </span>
                          )}
                        </div>
                        {run.session_id && (
                          <span className="font-mono text-[10px] px-1.5 py-0.5 rounded bg-indigo-500/15 text-indigo-300 shrink-0">
                            session: {run.session_id.slice(0, 12)}
                          </span>
                        )}
                      </div>
                    );
                  })}
                </div>
              </div>
            )}

            <div className="flex-1 min-h-[420px]">
              {activeWorkspace ? (
                <WorkspaceStudio
                  workspace={activeWorkspace}
                  taskId={selectedTask.id}
                  initialSessionId={selectedTask.active_session_id}
                  liveEvents={liveEvents}
                  syncGeneration={syncGeneration}
                  onActiveSessionChange={onViewingSessionChange}
                />
              ) : (
                <div className="h-full flex flex-col items-center justify-center rounded-xl border border-dashed border-slate-800 text-slate-500 text-xs p-8 text-center gap-2">
                  <GitBranch className="w-6 h-6 text-slate-600" />
                  <div>No agent session attached yet.</div>
                  <div>Click &ldquo;Launch Agent Attempt&rdquo; above to start an agent for this task!</div>
                </div>
              )}
            </div>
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

      {/* KANBAN WORKSPACE SCHEDULE DRAWER */}
      <KanbanScheduleDrawer
        open={showScheduleDrawer && Boolean(activeKanbanWorkspace)}
        workspace={activeKanbanWorkspace}
        liveEvents={liveEvents}
        onClose={() => setShowScheduleDrawer(false)}
        onWorkspaceUpdated={(updated) => {
          onKanbanWorkspacesChange?.((prev) => prev.map((w) => (w.id === updated.id ? updated : w)));
        }}
        onEditWorkspace={(ws) => {
          setEditingWorkspace(ws);
          setShowWorkspaceModal(true);
        }}
      />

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
