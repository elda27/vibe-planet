import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertTriangle,
  ArrowDown,
  ArrowUp,
  BookOpen,
  Bot,
  CalendarClock,
  Check,
  ChevronDown,
  ChevronRight,
  Clock,
  Code2,
  ExternalLink,
  FileCode2,
  FolderKanban,
  GitBranch,
  Info,
  Plus,
  RefreshCw,
  RotateCcw,
  Search,
  Server,
  Sparkles,
  Tag,
  Trash2,
  Wand2,
  X,
  Zap,
} from 'lucide-react';
import {
  Agent,
  CELGenerateResponse,
  KanbanColumnConfig,
  KanbanColumnHook,
  KanbanColumnHookAction,
  KanbanLabelDef,
  KanbanScheduleTask,
  KanbanSkillConfig,
  KanbanSortMode,
  KanbanWorkspace,
  KanbanWorkspaceModelChoice,
  KanbanWorkspaceSyncResponse,
  KanbanWorkspaceSyncState,
  Project,
  ProjectRemoteInfo,
  ResolveProjectRemotesResponse,
  Task,
  apiFetch,
} from '../api/client';
import { ModelComboboxInput } from './ModelComboboxInput';
import { WorkspaceModelPicker } from './WorkspaceModelPicker';
import {
  buildProjectCELFromSelections,
  compileProjectCEL,
  compileTaskCEL,
  evalCompiledCEL,
  evalCompiledProjectCEL,
  extractGitHubRepoFromURL,
  extractRemoteDisplay,
  isValidTaskStatus,
  suggestProjectCELPresets,
} from '../utils/cel';
import {
  DEFAULT_SCHEDULE_TIMEZONE,
  SCHEDULE_CRON_PRESETS,
  SCHEDULE_TIMEZONE_OPTIONS,
  buildCustomScheduleTask,
  buildManagedSkillName,
  defaultTemplateLabelCatalog,
  defaultTemplateSchedules,
  defaultTemplateSkillConfig,
  describeCronExpression,
  inferWorkspaceScheduleProfile,
  labelBadgeClass,
  scheduleCategoryLabel,
  validateCronExpression,
} from '../utils/kanbanPresets';
import { PROJECT_IMPORT_SOURCES, PROJECT_PROVIDERS, filterProjects } from '../utils/projects';
import { KanbanCelBuilder } from './KanbanCelBuilder';

export const CEL_DOCS_URL = '/docs/cel.html';

export type ColumnColorName =
  | 'slate'
  | 'sky'
  | 'indigo'
  | 'rose'
  | 'amber'
  | 'emerald'
  | 'violet'
  | 'cyan'
  | 'teal'
  | 'orange';

export interface ResolvedKanbanColumn {
  id: string;
  label: string;
  cel: string;
  color: ColumnColorName;
  accent: string;
  hidden: boolean;
  hooks: KanbanColumnHook[];
}

export const COLUMN_COLOR_OPTIONS: { id: ColumnColorName; label: string; border: string; dot: string }[] = [
  { id: 'slate', label: 'Slate', border: 'border-slate-700', dot: 'bg-slate-400' },
  { id: 'sky', label: 'Sky', border: 'border-sky-500/45', dot: 'bg-sky-400' },
  { id: 'indigo', label: 'Indigo', border: 'border-indigo-500/60', dot: 'bg-indigo-400' },
  { id: 'rose', label: 'Rose', border: 'border-rose-500/60', dot: 'bg-rose-400' },
  { id: 'amber', label: 'Amber', border: 'border-amber-500/60', dot: 'bg-amber-400' },
  { id: 'emerald', label: 'Emerald', border: 'border-emerald-500/60', dot: 'bg-emerald-400' },
  { id: 'violet', label: 'Violet', border: 'border-violet-500/55', dot: 'bg-violet-400' },
  { id: 'cyan', label: 'Cyan', border: 'border-cyan-500/55', dot: 'bg-cyan-400' },
  { id: 'teal', label: 'Teal', border: 'border-teal-500/55', dot: 'bg-teal-400' },
  { id: 'orange', label: 'Orange', border: 'border-orange-500/55', dot: 'bg-orange-400' },
];

const COLOR_BORDER_MAP = new Map<string, string>(COLUMN_COLOR_OPTIONS.map((c) => [c.id, c.border]));
const COLOR_DOT_MAP = new Map<string, string>(COLUMN_COLOR_OPTIONS.map((c) => [c.id, c.dot]));

const SEMANTIC_STATE_COLORS: Record<string, ColumnColorName> = {
  backlog: 'slate',
  detected: 'slate',
  todo: 'sky',
  queued: 'sky',
  triage: 'sky',
  in_progress: 'indigo',
  applying: 'indigo',
  investigating: 'indigo',
  needs_attention: 'rose',
  blocked: 'rose',
  failed: 'rose',
  in_review: 'amber',
  plan_review: 'amber',
  waiting_approval: 'amber',
  mitigated: 'amber',
  verifying: 'violet',
  done: 'emerald',
  completed: 'emerald',
  resolved: 'emerald',
  cancelled: 'slate',
};

const NEW_STATE_COLOR_ROTATION: ColumnColorName[] = [
  'cyan',
  'violet',
  'teal',
  'orange',
  'sky',
  'amber',
  'rose',
  'emerald',
  'indigo',
  'slate',
];

export function resolveColumnColor(id: string, explicitColor?: string, fallbackIdx = 0): ColumnColorName {
  const norm = (explicitColor || '').trim().toLowerCase() as ColumnColorName;
  if (norm && COLOR_BORDER_MAP.has(norm)) return norm;
  const semantic = SEMANTIC_STATE_COLORS[id.trim().toLowerCase()];
  if (semantic) return semantic;
  return NEW_STATE_COLOR_ROTATION[fallbackIdx % NEW_STATE_COLOR_ROTATION.length];
}

export function borderClassForColor(color: ColumnColorName): string {
  return COLOR_BORDER_MAP.get(color) || 'border-slate-700';
}

export function dotClassForColor(color?: string): string {
  return COLOR_DOT_MAP.get((color || '').toLowerCase()) || 'bg-slate-400';
}

// Default board columns used for the All Workspaces view
export const DEFAULT_KANBAN_COLUMNS: {
  id: string;
  label: string;
  cel: string;
  color: ColumnColorName;
  accent: string;
}[] = [
  { id: 'backlog', label: 'Backlog', cel: 'status == "backlog" && !needs_attention && agent_status != "waiting_permission"', color: 'slate', accent: 'border-slate-700' },
  { id: 'todo', label: 'Todo', cel: 'status == "todo" && !needs_attention && agent_status != "waiting_permission"', color: 'sky', accent: 'border-sky-500/45' },
  {
    id: 'in_progress',
    label: 'In Progress',
    cel: 'status == "in_progress" && !needs_attention && agent_status != "waiting_permission"',
    color: 'indigo',
    accent: 'border-indigo-500/60',
  },
  {
    id: 'needs_attention',
    label: '異常・未処理',
    cel: 'status == "needs_attention" || needs_attention',
    color: 'rose',
    accent: 'border-rose-500/60',
  },
  {
    id: 'in_review',
    label: '確認・レビュー待ち',
    cel: '(status == "in_review" || agent_status == "waiting_permission") && !needs_attention',
    color: 'amber',
    accent: 'border-amber-500/60',
  },
  { id: 'done', label: 'Done', cel: 'status == "done"', color: 'emerald', accent: 'border-emerald-500/60' },
];

export interface WorkspaceTemplate {
  id: 'agent_automation' | 'infra_ops' | 'dev_flow' | 'incident_triage';
  name: string;
  subtitle: string;
  defaultSort: KanbanSortMode;
  columns: Array<{ id: string; label: string; cel: string; color: ColumnColorName }>;
}

export const WORKSPACE_TEMPLATES: WorkspaceTemplate[] = [
  {
    id: 'agent_automation',
    name: 'エージェント自動化',
    subtitle: '異常別枠・作業中・確認/レビュー待ち 1 列集約の基本構成',
    defaultSort: 'position',
    columns: [
      { id: 'needs_attention', label: '異常・未処理', cel: 'status == "needs_attention" || needs_attention', color: 'rose' },
      { id: 'todo', label: '待機中', cel: 'status in ["backlog", "todo"] && !needs_attention && agent_status != "waiting_permission"', color: 'sky' },
      { id: 'in_progress', label: '作業中', cel: 'status == "in_progress" && !needs_attention && agent_status != "waiting_permission"', color: 'indigo' },
      { id: 'in_review', label: '確認・レビュー待ち', cel: '(status == "in_review" || agent_status == "waiting_permission") && !needs_attention', color: 'amber' },
      { id: 'done', label: '完了', cel: 'status == "done"', color: 'emerald' },
    ],
  },
  {
    id: 'infra_ops',
    name: 'インフラ運用・変更管理',
    subtitle: '異常・ロールバック別枠＋確認/レビュー待ち 1 列集約（優先度順・GitHubラベル細分化）',
    defaultSort: 'priority',
    columns: [
      {
        id: 'needs_attention',
        label: '異常・ロールバック',
        cel: 'status == "needs_attention" || agent_status in ["failed", "cancelled"]',
        color: 'rose',
      },
      {
        id: 'todo',
        label: '待機',
        cel: 'status in ["backlog", "todo", "detected"] && !needs_attention && agent_status != "waiting_permission"',
        color: 'sky',
      },
      {
        id: 'in_progress',
        label: '作業中',
        cel: 'status in ["in_progress", "applying", "investigating"] && !needs_attention && agent_status != "waiting_permission"',
        color: 'indigo',
      },
      {
        id: 'in_review',
        label: '確認・レビュー待ち',
        cel: '(status in ["in_review", "plan_review", "verifying", "triage"] || agent_status == "waiting_permission") && status != "needs_attention" && !(agent_status in ["failed", "cancelled"])',
        color: 'amber',
      },
      { id: 'done', label: '完了', cel: 'status in ["done", "completed", "resolved"]', color: 'emerald' },
    ],
  },
  {
    id: 'dev_flow',
    name: 'アプリ開発フロー（責務単位）',
    subtitle: 'アプリ単位の BackLog → Todo → In Progress → In Review → Done',
    defaultSort: 'position',
    columns: [
      { id: 'backlog', label: 'Backlog', cel: 'status == "backlog"', color: 'slate' },
      { id: 'todo', label: 'Todo', cel: 'status == "todo"', color: 'sky' },
      { id: 'in_progress', label: 'In Progress', cel: 'status == "in_progress" && !needs_attention && agent_status != "waiting_permission"', color: 'indigo' },
      { id: 'in_review', label: 'In Review', cel: '(status == "in_review" || agent_status == "waiting_permission") && !needs_attention', color: 'amber' },
      { id: 'done', label: 'Done', cel: 'status == "done"', color: 'emerald' },
    ],
  },
  {
    id: 'incident_triage',
    name: '障害・トリアージ',
    subtitle: '初動トリアージ・エージェント調査・エスカレーション管理',
    defaultSort: 'priority',
    columns: [
      {
        id: 'needs_attention',
        label: 'エスカレーション・異常',
        cel: 'status == "needs_attention" || agent_status in ["failed", "cancelled"]',
        color: 'rose',
      },
      { id: 'triage', label: 'トリアージ', cel: 'status in ["triage", "backlog", "todo"] && !needs_attention', color: 'sky' },
      {
        id: 'investigating',
        label: '調査・対応中',
        cel: 'status in ["investigating", "in_progress"] && !needs_attention && agent_status != "waiting_permission"',
        color: 'indigo',
      },
      {
        id: 'mitigated',
        label: '確認・緩和済',
        cel: '(status in ["mitigated", "in_review"] || agent_status == "waiting_permission") && !needs_attention',
        color: 'amber',
      },
      { id: 'resolved', label: '解決済', cel: 'status in ["resolved", "done"]', color: 'emerald' },
    ],
  },
];

const STATE_QUICK_PRESETS: Array<{ id: string; label: string; cel: string; color: ColumnColorName }> = [
  {
    id: 'needs_attention',
    label: '未処理・要対応',
    cel: 'status == "needs_attention" || needs_attention',
    color: 'rose',
  },
  {
    id: 'plan_review',
    label: 'Plan / 承認待ち',
    cel: 'status == "plan_review" || agent_status == "waiting_permission"',
    color: 'amber',
  },
  {
    id: 'waiting_approval',
    label: '承認待ち',
    cel: 'status == "waiting_approval" || agent_status == "waiting_permission"',
    color: 'amber',
  },
  { id: 'applying', label: '適用・作業中', cel: 'status == "applying"', color: 'indigo' },
  { id: 'verifying', label: '検証待ち', cel: 'status == "verifying"', color: 'violet' },
  { id: 'backlog', label: 'Backlog', cel: 'status == "backlog"', color: 'slate' },
  { id: 'done', label: '完了', cel: 'status == "done"', color: 'emerald' },
];

export function defaultColumnCEL(colId: string): string {
  const def = DEFAULT_KANBAN_COLUMNS.find((c) => c.id === colId);
  if (def) return def.cel;
  if (isValidTaskStatus(colId)) return `status == "${colId}"`;
  return '';
}

export function resolveWorkspaceColumns(configured?: KanbanColumnConfig[]): ResolvedKanbanColumn[] {
  const defaultMap = new Map(DEFAULT_KANBAN_COLUMNS.map((c) => [c.id, c]));
  if (!configured || configured.length === 0) {
    return DEFAULT_KANBAN_COLUMNS.map((c) => ({ ...c, hidden: false, hooks: [] }));
  }
  const result: ResolvedKanbanColumn[] = [];
  const seen = new Set<string>();
  let fallbackIdx = 0;
  for (const col of configured) {
    const id = (col.id || '').trim();
    if (!id || seen.has(id)) continue;
    seen.add(id);
    const def = defaultMap.get(id);
    const color = resolveColumnColor(id, col.color, fallbackIdx++);
    const cel =
      typeof col.cel === 'string'
        ? col.cel.trim()
        : def
        ? def.cel
        : isValidTaskStatus(id)
        ? `status == "${id}"`
        : '';
    result.push({
      id,
      label: col.label?.trim() || def?.label || id,
      cel,
      color,
      accent: borderClassForColor(color),
      hidden: Boolean(col.hidden),
      hooks: Array.isArray(col.hooks) ? col.hooks : [],
    });
  }
  if (result.length === 0) {
    return DEFAULT_KANBAN_COLUMNS.map((c) => ({ ...c, hidden: false, hooks: [] }));
  }
  return result;
}

interface EditableColumnRow {
  rowKey: string;
  id: string;
  label: string;
  cel: string;
  color: ColumnColorName;
  hidden: boolean;
  hooks: KanbanColumnHook[];
}

let rowKeySeq = 1;
function nextRowKey(): string {
  return `colrow-${rowKeySeq++}`;
}

function templateToEditableRows(templateId: WorkspaceTemplate['id']): EditableColumnRow[] {
  const tpl = WORKSPACE_TEMPLATES.find((t) => t.id === templateId) || WORKSPACE_TEMPLATES[0];
  return tpl.columns.map((c) => ({
    rowKey: nextRowKey(),
    id: c.id,
    label: c.label,
    cel: c.cel,
    color: c.color,
    hidden: false,
    hooks: [],
  }));
}

function nextHookId(existing: KanbanColumnHook[]): string {
  const used = new Set(existing.map((h) => h.id));
  for (let i = 1; i <= 999; i++) {
    const cand = `hook_${i}`;
    if (!used.has(cand)) return cand;
  }
  return `hook_${Date.now()}`;
}

function buildHookPreset(
  preset: 'launch_review' | 'launch_agent' | 'shell' | 'update_task',
  existing: KanbanColumnHook[]
): KanbanColumnHook {
  const id = nextHookId(existing);
  switch (preset) {
    case 'launch_review':
      return {
        id,
        name: '自動コードレビュー',
        enabled: true,
        action: 'launch_review',
        provider: 'codex',
        reuse_workspace: true,
        require_permission: false,
        prompt:
          '以下のタスクの変更差分 (git diff) をレビューし、バグ・セキュリティリスク・改善点を報告してください。\n\nタスク: {{task.title}}\n説明:\n{{task.description}}',
        cooldown_sec: 60,
        trigger_on_sync: false,
      };
    case 'launch_agent':
      return {
        id,
        name: 'エージェント自動実行',
        enabled: true,
        action: 'launch_agent',
        provider: 'claude',
        reuse_workspace: false,
        require_permission: false,
        prompt: 'タスク「{{task.title}}」を実行してください。\n\n{{task.description}}',
        cooldown_sec: 60,
        trigger_on_sync: false,
      };
    case 'shell':
      return {
        id,
        name: 'シェル検証・Plan実行',
        enabled: true,
        action: 'launch_agent',
        provider: 'shell',
        reuse_workspace: true,
        require_permission: true,
        prompt: 'git status && echo "Running checks for {{task.title}}"',
        cooldown_sec: 60,
        trigger_on_sync: false,
      };
    case 'update_task':
      return {
        id,
        name: 'タグ・メモ自動更新',
        enabled: true,
        action: 'update_task',
        add_labels: [],
        remove_labels: [],
        set_status: '',
        set_automation_note: '',
        cooldown_sec: 60,
        trigger_on_sync: false,
      };
  }
}

function nextNeutralStateId(existing: EditableColumnRow[]): string {
  const used = new Set(existing.map((c) => c.id.trim()));
  for (let i = 1; i <= 999; i++) {
    const candidate = `state_${i}`;
    if (!used.has(candidate)) return candidate;
  }
  return `state_${Date.now()}`;
}

function pickNextAccentColor(existing: EditableColumnRow[]): ColumnColorName {
  const used = new Set(existing.map((c) => c.color));
  for (const color of NEW_STATE_COLOR_ROTATION) {
    if (!used.has(color)) return color;
  }
  return NEW_STATE_COLOR_ROTATION[existing.length % NEW_STATE_COLOR_ROTATION.length];
}

function templateIcon(id: WorkspaceTemplate['id']) {
  switch (id) {
    case 'agent_automation':
      return <Bot className="w-3.5 h-3.5 text-indigo-400 shrink-0" />;
    case 'infra_ops':
      return <Server className="w-3.5 h-3.5 text-amber-400 shrink-0" />;
    case 'dev_flow':
      return <Code2 className="w-3.5 h-3.5 text-sky-400 shrink-0" />;
    case 'incident_triage':
      return <AlertTriangle className="w-3.5 h-3.5 text-rose-400 shrink-0" />;
  }
}

interface Props {
  open: boolean;
  workspace: KanbanWorkspace | null;
  projects: Project[];
  agents?: Agent[];
  tasks: Task[];
  initialProjectCEL?: string;
  initialFilterCEL?: string;
  initialGroupByParent?: boolean;
  simpleDefaults?: boolean;
  busy?: boolean;
  onClose: () => void;
  onSave: (payload: {
    id?: string;
    name: string;
    description: string;
    project_id: string;
    project_ids: string[];
    project_cel: string;
    github_repo: string;
    filter_cel: string;
    group_by_parent: boolean;
    default_sort: KanbanSortMode;
    columns: KanbanColumnConfig[];
    label_catalog: KanbanLabelDef[];
    skill_config: KanbanSkillConfig;
    schedules: KanbanScheduleTask[];
    allowed_models: KanbanWorkspaceModelChoice[];
  }) => Promise<void>;
  onWorkspaceSynced?: (updated: KanbanWorkspace) => void;
  onDelete?: (id: string) => Promise<void>;
  onOpenModelSettings?: () => void;
}

export function KanbanWorkspaceModal({
  open,
  workspace,
  projects,
  agents = [],
  tasks,
  initialProjectCEL = '',
  initialFilterCEL = '',
  initialGroupByParent = false,
  simpleDefaults = false,
  busy = false,
  onClose,
  onSave,
  onWorkspaceSynced,
  onDelete,
  onOpenModelSettings,
}: Props) {
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [selectedProjectIds, setSelectedProjectIds] = useState<string[]>([]);
  const [projectSearch, setProjectSearch] = useState('');
  const [projectAgentFilter, setProjectAgentFilter] = useState('');
  const [projectProviderFilter, setProjectProviderFilter] = useState('');
  const [projectSourceFilter, setProjectSourceFilter] = useState('');
  const [showSelectedProjectsOnly, setShowSelectedProjectsOnly] = useState(false);
  const [projectCEL, setProjectCEL] = useState('');
  const [showProjectCelAdvanced, setShowProjectCelAdvanced] = useState(false);
  const [filterCEL, setFilterCEL] = useState('');
  const [showBoardCelAdvanced, setShowBoardCelAdvanced] = useState(false);
  const [showBoardCelHelper, setShowBoardCelHelper] = useState(false);
  const [groupByParent, setGroupByParent] = useState(false);
  const [defaultSort, setDefaultSort] = useState<KanbanSortMode>('position');
  const [columns, setColumns] = useState<EditableColumnRow[]>([]);
  const [labelCatalog, setLabelCatalog] = useState<KanbanLabelDef[]>([]);
  const [newLabelName, setNewLabelName] = useState('');
  const [newLabelColor, setNewLabelColor] = useState<ColumnColorName>('sky');
  const [newLabelDesc, setNewLabelDesc] = useState('');
  const [newLabelExclusive, setNewLabelExclusive] = useState(true);
  const [skillConfig, setSkillConfig] = useState<KanbanSkillConfig>(() => defaultTemplateSkillConfig('agent_automation'));
  const [schedules, setSchedules] = useState<KanbanScheduleTask[]>(() =>
    simpleDefaults ? [] : defaultTemplateSchedules('agent_automation', true)
  );
  const [allowedModels, setAllowedModels] = useState<KanbanWorkspaceModelChoice[]>([]);
  const [showAdvancedSettings, setShowAdvancedSettings] = useState(false);
  const [expandedScheduleId, setExpandedScheduleId] = useState<string | null>(null);
  const [syncState, setSyncState] = useState<KanbanWorkspaceSyncState>({});
  const [syncingSkills, setSyncingSkills] = useState(false);
  const [syncError, setSyncError] = useState('');
  const [syncGitHubToken, setSyncGitHubToken] = useState('');
  const [showSkillEnabledInfo, setShowSkillEnabledInfo] = useState(false);
  const [showSyncModeInfo, setShowSyncModeInfo] = useState(false);
  const [activeTemplateId, setActiveTemplateId] = useState<WorkspaceTemplate['id'] | ''>('agent_automation');
  const [activeColHelperKey, setActiveColHelperKey] = useState<string | null>(null);
  const [expandedHooksKey, setExpandedHooksKey] = useState<string | null>(null);
  const [projectPrompt, setProjectPrompt] = useState('');
  const [projectCelNotice, setProjectCelNotice] = useState('');
  const [generatingProjectCel, setGeneratingProjectCel] = useState(false);

  // Auto-resolved default git remotes per project
  const [remoteMap, setRemoteMap] = useState<Record<string, ProjectRemoteInfo>>({});
  const [loadingRemotes, setLoadingRemotes] = useState(false);
  const fetchedRemoteIdsRef = useRef<Set<string>>(new Set());

  const fetchProjectRemotes = useCallback(async (projectIds: string[], refresh = false) => {
    if (projectIds.length === 0) return;
    setLoadingRemotes(true);
    try {
      const res = await apiFetch<ResolveProjectRemotesResponse>('/api/v1/projects/remotes', {
        method: 'POST',
        body: JSON.stringify({ project_ids: projectIds, refresh }),
      });
      if (res?.remotes) {
        setRemoteMap((prev) => ({ ...prev, ...res.remotes }));
      }
    } catch {
      // Best-effort: fall back to project.repo_url already present in client state
    } finally {
      setLoadingRemotes(false);
    }
  }, []);

  useEffect(() => {
    if (!open) return;
    fetchedRemoteIdsRef.current = new Set();
    if (workspace) {
      setName(workspace.name);
      setDescription(workspace.description || '');
      const explicitIds = (workspace.project_ids || []).filter(Boolean);
      if (explicitIds.length > 0) {
        setSelectedProjectIds(explicitIds);
      } else if (!workspace.project_cel?.trim() && workspace.project_id) {
        setSelectedProjectIds([workspace.project_id]);
      } else {
        setSelectedProjectIds([]);
      }
      const pCel = workspace.project_cel || '';
      setProjectCEL(pCel);
      setShowProjectCelAdvanced(Boolean(pCel.trim()));
      const bCel = workspace.filter_cel || '';
      setFilterCEL(bCel);
      setShowBoardCelAdvanced(Boolean(bCel.trim()));
      setGroupByParent(Boolean(workspace.group_by_parent));
      setDefaultSort(workspace.default_sort || 'position');
      setLabelCatalog(
        Array.isArray(workspace.label_catalog) && workspace.label_catalog.length > 0
          ? workspace.label_catalog.map((l) => ({ ...l }))
          : defaultTemplateLabelCatalog('agent_automation')
      );
      setSkillConfig({
        enabled: Boolean(workspace.skill_config?.enabled),
        skill_slug: workspace.skill_config?.skill_slug || '',
        auto_commit: Boolean(workspace.skill_config?.auto_commit),
        sync_mode: workspace.skill_config?.sync_mode || 'commit',
        sync_github_labels: Boolean(workspace.skill_config?.sync_github_labels),
        custom_instructions: workspace.skill_config?.custom_instructions || '',
        rules: Array.isArray(workspace.skill_config?.rules)
          ? workspace.skill_config.rules.map((r) => ({ ...r }))
          : [],
      });
      setSyncState(workspace.sync_state || {});
      setAllowedModels(Array.isArray(workspace.allowed_models) ? workspace.allowed_models.map((m) => ({ ...m })) : []);
      if (workspace.schedules_seeded || (Array.isArray(workspace.schedules) && workspace.schedules.length > 0)) {
        setSchedules((workspace.schedules || []).map((s) => ({ ...s })));
      } else {
        // Legacy unseeded existing workspace: pre-populate profile default tasks as OFF
        const inferred = inferWorkspaceScheduleProfile(workspace);
        setSchedules(defaultTemplateSchedules(inferred, false));
      }
      setActiveTemplateId('');
      setColumns(
        resolveWorkspaceColumns(workspace.columns).map((c) => ({
          rowKey: nextRowKey(),
          id: c.id,
          label: c.label,
          cel: c.cel,
          color: c.color,
          hidden: c.hidden,
          hooks: Array.isArray(c.hooks) ? c.hooks.map((h) => ({ ...h })) : [],
        }))
      );
    } else {
      setName('');
      setDescription('');
      setSelectedProjectIds([]);
      setProjectCEL(initialProjectCEL || '');
      setShowProjectCelAdvanced(Boolean(initialProjectCEL?.trim()));
      setFilterCEL(initialFilterCEL || '');
      setShowBoardCelAdvanced(Boolean(initialFilterCEL?.trim()));
      setGroupByParent(initialGroupByParent);
      setDefaultSort('position');
      setLabelCatalog(defaultTemplateLabelCatalog('agent_automation'));
      setSkillConfig(defaultTemplateSkillConfig('agent_automation'));
      setSchedules(simpleDefaults ? [] : defaultTemplateSchedules('agent_automation', true));
      setAllowedModels([]);
      setSyncState({});
      setActiveTemplateId('agent_automation');
      setColumns(templateToEditableRows('agent_automation'));
    }
    setActiveColHelperKey(null);
    setExpandedHooksKey(null);
    setExpandedScheduleId(null);
    setShowBoardCelHelper(false);
    setProjectSearch('');
    setProjectAgentFilter('');
    setProjectProviderFilter('');
    setProjectSourceFilter('');
    setShowSelectedProjectsOnly(false);
    setProjectPrompt('');
    setProjectCelNotice('');
    setNewLabelName('');
    setNewLabelDesc('');
    setSyncError('');
    setSyncGitHubToken('');
    setShowSkillEnabledInfo(false);
    setShowSyncModeInfo(false);
  }, [open, workspace, initialProjectCEL, initialFilterCEL, initialGroupByParent, simpleDefaults]);

  useEffect(() => {
    if (!open) return;
    setShowAdvancedSettings(false);
  }, [open, workspace?.id]);

  const compiledProject = useMemo(() => compileProjectCEL(projectCEL), [projectCEL]);
  const compiledBoardCEL = useMemo(() => compileTaskCEL(filterCEL), [filterCEL]);
  const compiledColumnCELs = useMemo(
    () => columns.map((col) => compileTaskCEL(col.cel || '')),
    [columns]
  );

  const columnIdErrors = useMemo(() => {
    const counts = new Map<string, number>();
    for (const c of columns) {
      const norm = c.id.trim();
      if (norm) counts.set(norm, (counts.get(norm) || 0) + 1);
    }
    return columns.map((c) => {
      const norm = c.id.trim();
      if (!norm) return '状態IDは必須です';
      if (!isValidTaskStatus(norm)) {
        return '英小文字・数字・_・- のみ (先頭は英小文字/数字、最大64文字)';
      }
      if ((counts.get(norm) || 0) > 1) {
        return `状態ID "${norm}" が重複しています`;
      }
      return '';
    });
  }, [columns]);

  const hasColumnCELError = useMemo(
    () => compiledColumnCELs.some((c) => Boolean(c.error)),
    [compiledColumnCELs]
  );
  const hasColumnIdError = useMemo(
    () => columnIdErrors.some((e) => Boolean(e)),
    [columnIdErrors]
  );

  const agentNameById = useMemo(() => {
    const map = new Map<string, string>();
    for (const a of agents) map.set(a.id, a.name);
    return map;
  }, [agents]);

  const projectById = useMemo(() => {
    const map = new Map<string, Project>();
    for (const p of projects) map.set(p.id, p);
    return map;
  }, [projects]);

  const scheduleErrors = useMemo(
    () =>
      schedules.map((s) => {
        const proj = s.project_id ? projectById.get(s.project_id) : undefined;
        let agentMismatch: string | null = null;
        if (proj?.agent_id && s.agent_id && proj.agent_id !== s.agent_id) {
          const expectedName = agentNameById.get(proj.agent_id) || proj.agent_id;
          agentMismatch = `プロジェクト「${proj.name}」の担当マシン (${expectedName}) と一致しません`;
        }
        return {
          cron: validateCronExpression(s.cron_expr),
          prompt: !(s.prompt || '').trim() ? 'プロンプトは必須です' : null,
          agentMismatch,
        };
      }),
    [schedules, projectById, agentNameById]
  );

  const hasScheduleError = useMemo(
    () => scheduleErrors.some((e) => Boolean(e.cron) || Boolean(e.prompt) || Boolean(e.agentMismatch)),
    [scheduleErrors]
  );

  const selectedProjectIdSet = useMemo(() => new Set(selectedProjectIds), [selectedProjectIds]);

  const extraProjectSearchTextById = useMemo(() => {
    const map = new Map<string, string>();
    for (const p of projects) {
      const fetched = remoteMap[p.id];
      const parts = [
        fetched?.github_repo || '',
        fetched?.repo_url || '',
        extractGitHubRepoFromURL(fetched?.repo_url || p.repo_url),
        extractRemoteDisplay(fetched?.repo_url || p.repo_url),
      ].filter(Boolean);
      if (parts.length > 0) {
        map.set(p.id, parts.join(' '));
      }
    }
    return map;
  }, [projects, remoteMap]);

  const hasProjectListFilter = Boolean(
    projectSearch.trim() ||
      projectAgentFilter ||
      projectProviderFilter ||
      projectSourceFilter ||
      showSelectedProjectsOnly
  );

  const visibleSelectableProjects = useMemo(
    () =>
      filterProjects(projects, {
        query: projectSearch,
        agentFilter: projectAgentFilter,
        providerFilter: projectProviderFilter,
        sourceFilter: projectSourceFilter,
        selectedOnly: showSelectedProjectsOnly,
        selectedProjectIds: selectedProjectIdSet,
        agentNameById,
        extraSearchTextById: extraProjectSearchTextById,
      }),
    [
      projects,
      projectSearch,
      projectAgentFilter,
      projectProviderFilter,
      projectSourceFilter,
      showSelectedProjectsOnly,
      selectedProjectIdSet,
      agentNameById,
      extraProjectSearchTextById,
    ]
  );

  const resetProjectListFilters = () => {
    setProjectSearch('');
    setProjectAgentFilter('');
    setProjectProviderFilter('');
    setProjectSourceFilter('');
    setShowSelectedProjectsOnly(false);
  };

  const selectVisibleProjects = () => {
    if (!hasProjectListFilter) {
      setSelectedProjectIds(projects.map((p) => p.id));
      return;
    }
    setSelectedProjectIds((prev) => {
      const next = [...prev];
      for (const p of visibleSelectableProjects) {
        if (!next.includes(p.id)) next.push(p.id);
      }
      return next;
    });
  };

  const deselectVisibleProjects = () => {
    const visibleIds = new Set(visibleSelectableProjects.map((p) => p.id));
    setSelectedProjectIds((prev) => prev.filter((id) => !visibleIds.has(id)));
  };

  const targetProjects = useMemo(() => {
    let scoped =
      selectedProjectIds.length > 0
        ? selectedProjectIds
            .map((id) => projectById.get(id))
            .filter((p): p is Project => Boolean(p))
        : projects;
    if (projectCEL.trim()) {
      if (compiledProject.error) return [];
      scoped = scoped.filter((p) =>
        evalCompiledProjectCEL(compiledProject, p, agentNameById.get(p.agent_id || '') || '')
      );
    }
    return scoped;
  }, [projects, projectById, selectedProjectIds, projectCEL, compiledProject, agentNameById]);

  const previewTasks = useMemo(() => {
    const projectIds = new Set(targetProjects.map((p) => p.id));
    return tasks.filter((t) => {
      if (!projectIds.has(t.project_id)) return false;
      if (filterCEL.trim() && !compiledBoardCEL.error) {
        return evalCompiledCEL(compiledBoardCEL, t, projectById.get(t.project_id));
      }
      return true;
    });
  }, [tasks, targetProjects, filterCEL, compiledBoardCEL, projectById]);

  const previewCountsByCol = useMemo(() => {
    return columns.map((col, idx) => {
      const compiled = compiledColumnCELs[idx];
      const expr = (col.cel || '').trim();
      if (expr && compiled?.error) return null;
      let count = 0;
      for (const t of previewTasks) {
        if (expr) {
          if (evalCompiledCEL(compiled, t, projectById.get(t.project_id))) count++;
        } else if (col.id.trim() && t.status === col.id.trim()) {
          count++;
        }
      }
      return count;
    });
  }, [columns, compiledColumnCELs, previewTasks, projectById]);

  // Automatically read default git remote for any target project missing repo_url
  useEffect(() => {
    if (!open || targetProjects.length === 0) return;
    const toFetch = targetProjects
      .filter((p) => !fetchedRemoteIdsRef.current.has(p.id) && (!p.repo_url?.trim() || !remoteMap[p.id]))
      .filter((p) => !p.repo_url?.trim() && Boolean(p.repo_path?.trim()))
      .map((p) => p.id);
    if (toFetch.length === 0) return;
    for (const id of toFetch) fetchedRemoteIdsRef.current.add(id);
    fetchProjectRemotes(toFetch, false);
  }, [open, targetProjects, remoteMap, fetchProjectRemotes]);

  const resolvedProjectRemotes = useMemo(() => {
    return targetProjects.map((p) => {
      const fetched = remoteMap[p.id];
      const repoURL = fetched?.repo_url?.trim() || p.repo_url?.trim() || '';
      const githubRepo = fetched?.github_repo?.trim() || extractGitHubRepoFromURL(repoURL);
      const display = githubRepo || extractRemoteDisplay(repoURL);
      return {
        project: p,
        repoURL,
        githubRepo,
        display,
        remoteName: fetched?.remote_name || (repoURL ? 'origin' : ''),
        source: fetched?.source || (repoURL ? 'project' : 'none'),
      };
    });
  }, [targetProjects, remoteMap]);

  const primaryGitHubRepo = useMemo(() => {
    for (const item of resolvedProjectRemotes) {
      if (item.githubRepo) return item.githubRepo;
    }
    return '';
  }, [resolvedProjectRemotes]);

  const projectPresets = useMemo(() => suggestProjectCELPresets(projects), [projects]);

  const existingColIds = useMemo(() => new Set(columns.map((c) => c.id.trim())), [columns]);

  const availableQuickPresets = useMemo(
    () => STATE_QUICK_PRESETS.filter((p) => !existingColIds.has(p.id)),
    [existingColIds]
  );

  const toggleProjectSelection = (projectId: string) => {
    setSelectedProjectIds((prev) =>
      prev.includes(projectId) ? prev.filter((id) => id !== projectId) : [...prev, projectId]
    );
  };

  const handleAutoGenerateProjectCEL = async () => {
    const trimmed = projectPrompt.trim();
    if (!trimmed) return;
    setGeneratingProjectCel(true);
    try {
      const res = await apiFetch<CELGenerateResponse>('/api/v1/kanban/cel/generate', {
        method: 'POST',
        body: JSON.stringify({
          target: 'project',
          prompt: trimmed,
          available_projects: projects.map((p) => p.name),
        }),
      });
      setProjectCEL(res.cel || '');
      setProjectCelNotice(res.explanation || 'Project CEL式を自動生成しました');
    } catch {
      const lower = trimmed.toLowerCase();
      const matched = projects.map((p) => p.name).filter((n) => lower.includes(n.toLowerCase()));
      const fallback = buildProjectCELFromSelections({ includeProjects: matched, excludeProjects: [] });
      setProjectCEL(fallback);
      setProjectCelNotice('ローカルルールからProject CEL式を生成しました');
    } finally {
      setGeneratingProjectCel(false);
    }
  };

  const skillPreview = useMemo(
    () => buildManagedSkillName(name || 'workspace', skillConfig.skill_slug, workspace?.id),
    [name, skillConfig.skill_slug, workspace?.id]
  );

  const groupedLabels = useMemo(() => {
    const groups = new Map<string, KanbanLabelDef[]>();
    for (const def of labelCatalog) {
      const grp = def.group || (def.name.includes(':') ? def.name.split(':')[0] : 'general');
      if (!groups.has(grp)) groups.set(grp, []);
      groups.get(grp)!.push(def);
    }
    return [...groups.entries()];
  }, [labelCatalog]);

  if (!open) return null;

  const applyTemplate = (templateId: WorkspaceTemplate['id']) => {
    const tpl = WORKSPACE_TEMPLATES.find((t) => t.id === templateId) || WORKSPACE_TEMPLATES[0];
    setActiveTemplateId(templateId);
    setDefaultSort(tpl.defaultSort || 'position');
    setColumns(templateToEditableRows(templateId));
    setLabelCatalog(defaultTemplateLabelCatalog(templateId));
    setSkillConfig((prev) => {
      const defaults = defaultTemplateSkillConfig(templateId);
      return {
        ...defaults,
        enabled: prev.enabled,
        skill_slug: prev.skill_slug || '',
        auto_commit: prev.auto_commit,
        sync_mode: prev.sync_mode || defaults.sync_mode,
        sync_github_labels: prev.sync_github_labels,
      };
    });
    // New workspace gets core template defaults ON; applying template to an existing workspace defaults OFF
    setSchedules(defaultTemplateSchedules(templateId, !workspace));
    setExpandedScheduleId(null);
    setActiveColHelperKey(null);
  };

  const updateScheduleAt = (idx: number, patch: Partial<KanbanScheduleTask>) => {
    setSchedules((prev) => prev.map((s, i) => (i === idx ? { ...s, ...patch } : s)));
  };

  const removeScheduleAt = (idx: number) => {
    const target = schedules[idx];
    setSchedules((prev) => prev.filter((_, i) => i !== idx));
    if (expandedScheduleId === target?.id) {
      setExpandedScheduleId(null);
    }
  };

  const handleAddCustomSchedule = () => {
    const next = buildCustomScheduleTask(schedules);
    setSchedules((prev) => [...prev, next]);
    setExpandedScheduleId(next.id);
  };

  const handleRestoreDefaultSchedules = () => {
    const profile =
      activeTemplateId ||
      inferWorkspaceScheduleProfile({
        name,
        description,
        filter_cel: filterCEL,
        columns,
        label_catalog: labelCatalog,
        skill_config: skillConfig,
      });
    const defaults = defaultTemplateSchedules(profile, false);
    const existingIds = new Set(schedules.map((s) => s.id.toLowerCase()));
    const missing = defaults.filter((d) => !existingIds.has(d.id.toLowerCase()));
    if (missing.length > 0) {
      setSchedules((prev) => [...prev, ...missing]);
    }
  };

  const toggleCatalogLabel = (labelName: string) => {
    setLabelCatalog((prev) =>
      prev.map((l) => (l.name === labelName ? { ...l, enabled: !l.enabled } : l))
    );
  };

  const setCatalogGroupEnabled = (groupName: string, enabled: boolean) => {
    setLabelCatalog((prev) =>
      prev.map((l) => {
        const grp = l.group || (l.name.includes(':') ? l.name.split(':')[0] : 'general');
        return grp === groupName ? { ...l, enabled } : l;
      })
    );
  };

  const handleAddCustomLabel = () => {
    const trimmed = newLabelName.trim();
    if (!trimmed) return;
    if (labelCatalog.some((l) => l.name.toLowerCase() === trimmed.toLowerCase())) {
      setNewLabelName('');
      return;
    }
    const grp = trimmed.includes(':') ? trimmed.split(':')[0].toLowerCase() : 'custom';
    setLabelCatalog((prev) => [
      ...prev,
      {
        name: trimmed,
        group: grp,
        color: newLabelColor,
        description: newLabelDesc.trim(),
        exclusive: newLabelExclusive,
        enabled: true,
      },
    ]);
    setNewLabelName('');
    setNewLabelDesc('');
  };

  const handleManualSyncSkills = async () => {
    if (!workspace?.id) return;
    setSyncingSkills(true);
    setSyncError('');
    try {
      const res = await apiFetch<KanbanWorkspaceSyncResponse>(
        `/api/v1/kanban/workspaces/${workspace.id}/sync-skills`,
        {
          method: 'POST',
          body: JSON.stringify({
            github_token: syncGitHubToken.trim() || undefined,
          }),
        }
      );
      if (res?.sync_state) {
        setSyncState(res.sync_state);
      }
      if (res?.workspace && onWorkspaceSynced) {
        onWorkspaceSynced(res.workspace);
      }
    } catch (err: any) {
      setSyncError(err?.message || 'スキル同期に失敗しました');
    } finally {
      setSyncingSkills(false);
    }
  };

  const moveCol = (idx: number, dir: -1 | 1) => {
    const nextIdx = idx + dir;
    if (nextIdx < 0 || nextIdx >= columns.length) return;
    const next = [...columns];
    const tmp = next[idx];
    next[idx] = next[nextIdx];
    next[nextIdx] = tmp;
    setColumns(next);
  };

  const deleteCol = (idx: number) => {
    if (columns.length <= 1) return;
    const target = columns[idx];
    setColumns((prev) => prev.filter((_, i) => i !== idx));
    if (activeColHelperKey === target?.rowKey) {
      setActiveColHelperKey(null);
    }
  };

  const addStateCol = () => {
    const id = nextNeutralStateId(columns);
    const color = pickNextAccentColor(columns);
    setActiveTemplateId('');
    setColumns((prev) => [
      ...prev,
      {
        rowKey: nextRowKey(),
        id,
        label: '',
        cel: `status == "${id}"`,
        color,
        hidden: false,
        hooks: [],
      },
    ]);
  };

  const addQuickPresetCol = (preset: { id: string; label: string; cel: string; color: ColumnColorName }) => {
    if (existingColIds.has(preset.id)) return;
    setActiveTemplateId('');
    setColumns((prev) => [
      ...prev,
      {
        rowKey: nextRowKey(),
        id: preset.id,
        label: preset.label,
        cel: preset.cel,
        color: preset.color,
        hidden: false,
        hooks: [],
      },
    ]);
  };

  const addHookToColumn = (colIdx: number, preset: 'launch_review' | 'launch_agent' | 'shell' | 'update_task') => {
    setColumns((prev) =>
      prev.map((c, i) => {
        if (i !== colIdx) return c;
        return { ...c, hooks: [...c.hooks, buildHookPreset(preset, c.hooks)] };
      })
    );
  };

  const updateHookInColumn = (colIdx: number, hookIdx: number, patch: Partial<KanbanColumnHook>) => {
    setColumns((prev) =>
      prev.map((c, i) => {
        if (i !== colIdx) return c;
        return {
          ...c,
          hooks: c.hooks.map((h, hi) => (hi === hookIdx ? { ...h, ...patch } : h)),
        };
      })
    );
  };

  const removeHookFromColumn = (colIdx: number, hookIdx: number) => {
    setColumns((prev) =>
      prev.map((c, i) => {
        if (i !== colIdx) return c;
        return { ...c, hooks: c.hooks.filter((_, hi) => hi !== hookIdx) };
      })
    );
  };

  const handleColIdChange = (idx: number, rawNextId: string) => {
    const nextId = rawNextId.toLowerCase().replace(/[^a-z0-9_-]/g, '');
    setColumns((prev) =>
      prev.map((c, i) => {
        if (i !== idx) return c;
        const oldDefaultCEL = `status == "${c.id.trim()}"`;
        const shouldSyncCEL = c.cel.trim() === '' || c.cel.trim() === oldDefaultCEL;
        return {
          ...c,
          id: nextId,
          cel: shouldSyncCEL && nextId ? `status == "${nextId}"` : c.cel,
        };
      })
    );
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (
      !name.trim() ||
      compiledBoardCEL.error ||
      compiledProject.error ||
      hasColumnCELError ||
      hasColumnIdError ||
      hasScheduleError ||
      columns.length === 0
    ) {
      return;
    }
    await onSave({
      id: workspace?.id,
      name: name.trim(),
      description: description.trim(),
      project_id: '',
      project_ids: selectedProjectIds,
      project_cel: projectCEL.trim(),
      github_repo: primaryGitHubRepo,
      filter_cel: filterCEL.trim(),
      group_by_parent: groupByParent,
      default_sort: defaultSort,
      columns: columns.map((c) => {
        const cleanId = c.id.trim();
        const colOut: KanbanColumnConfig = {
          id: cleanId,
          label: c.label.trim() || cleanId,
          cel: (c.cel || '').trim(),
          color: c.color,
          hidden: Boolean(c.hidden),
        };
        if (c.hooks.length > 0) {
          colOut.hooks = c.hooks.map((h) => ({
            ...h,
            name: h.name.trim() || h.id,
            prompt: (h.prompt || '').trim(),
            model: (h.model || '').trim(),
            agent_id: (h.agent_id || '').trim(),
            set_status: (h.set_status || '').trim(),
            set_automation_note: (h.set_automation_note || '').trim(),
          }));
        }
        return colOut;
      }),
      label_catalog: labelCatalog,
      skill_config: {
        ...skillConfig,
        skill_slug: (skillConfig.skill_slug || '').trim(),
        custom_instructions: (skillConfig.custom_instructions || '').trim(),
      },
      schedules: schedules.map((s) => ({
        ...s,
        name: s.name.trim() || s.id,
        description: (s.description || '').trim(),
        cron_expr: s.cron_expr.trim(),
        timezone: (s.timezone || DEFAULT_SCHEDULE_TIMEZONE).trim(),
        execution_mode: s.execution_mode || 'workspace',
        provider: (s.provider || '').trim(),
        model: (s.model || '').trim(),
        agent_id: (s.agent_id || '').trim(),
        project_id: (s.project_id || '').trim(),
        prompt: (s.prompt || '').trim(),
      })),
      allowed_models: allowedModels.map((m) => ({
        provider: (m.provider || '').trim(),
        model: (m.model || '').trim(),
        reasoning_effort: (m.reasoning_effort || '').trim(),
        label: (m.label || '').trim(),
      })),
    });
  };

  return (
    <div
      className="fixed inset-0 z-50 bg-black/70 flex items-center justify-center p-3 sm:p-4"
      onClick={onClose}
    >
      <form
        data-testid="kanban-workspace-modal"
        onSubmit={handleSubmit}
        onClick={(e) => e.stopPropagation()}
        className="w-full max-w-3xl max-h-[92dvh] overflow-y-auto bg-slate-900 border border-slate-700 rounded-xl p-4 sm:p-5 space-y-4"
      >
        <div className="flex items-center justify-between gap-2">
          <div>
            <h3 className="text-base font-semibold text-white">
              {workspace ? 'Workspace を編集' : '新規 Workspace を作成'}
            </h3>
            <p className="text-[11px] text-slate-400 mt-0.5">
              名前・対象プロジェクト・使わせるモデルを選ぶだけで開始できます。細かい自動化はチャットで AI に指示してください
            </p>
          </div>
          <button type="button" onClick={onClose} className="p-1 rounded hover:bg-slate-800 text-slate-400">
            <X className="w-4 h-4" />
          </button>
        </div>

        {/* Name & Description */}
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <div>
            <label className="block text-xs text-slate-400 mb-1">Workspace 名 *</label>
            <input
              required
              data-testid="workspace-name-input"
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="例: Production Infra Ops / Agent Automation"
              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-sm text-white"
            />
          </div>
          <div>
            <label className="block text-xs text-slate-400 mb-1">用途・説明（任意）</label>
            <input
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              placeholder="例: Terraform適用・承認待ち・未処理エラーの監視ボード"
              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-200"
            />
          </div>
        </div>

        {/* Multi-select Target Projects */}
        <div className="space-y-2 p-3 rounded-xl bg-slate-950/70 border border-slate-800">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <label className="inline-flex items-center gap-1.5 text-xs font-medium text-slate-200">
              <FolderKanban className="w-3.5 h-3.5 text-indigo-400" />
              対象プロジェクト（複数選択可）
            </label>
            <div className="flex flex-wrap items-center gap-2 text-[11px]">
              <span className="font-mono text-slate-400">
                {selectedProjectIds.length > 0
                  ? `${selectedProjectIds.length} / ${projects.length} 選択中`
                  : `未選択（全 ${projects.length} 件対象）`}
              </span>
              {projects.length > 0 && (
                <>
                  <button
                    type="button"
                    data-testid="workspace-select-all-projects"
                    disabled={visibleSelectableProjects.length === 0}
                    onClick={selectVisibleProjects}
                    className="text-indigo-300 hover:text-indigo-200 disabled:opacity-40"
                  >
                    {hasProjectListFilter
                      ? `表示中を選択 (${visibleSelectableProjects.length})`
                      : 'すべて選択'}
                  </button>
                  {hasProjectListFilter &&
                    visibleSelectableProjects.some((p) => selectedProjectIdSet.has(p.id)) && (
                      <button
                        type="button"
                        data-testid="workspace-deselect-visible-projects"
                        onClick={deselectVisibleProjects}
                        className="text-slate-400 hover:text-slate-200"
                      >
                        表示中を解除
                      </button>
                    )}
                  {selectedProjectIds.length > 0 && (
                    <button
                      type="button"
                      data-testid="workspace-clear-projects"
                      onClick={() => setSelectedProjectIds([])}
                      className="text-slate-400 hover:text-slate-200"
                    >
                      クリア
                    </button>
                  )}
                </>
              )}
            </div>
          </div>

          {/* Project Filter Bar */}
          {projects.length > 0 && (
            <div className="space-y-1.5">
              <div className="flex flex-wrap items-center gap-1.5">
                <div className="relative flex-1 min-w-[180px]">
                  <Search className="w-3.5 h-3.5 text-slate-500 absolute left-2.5 top-1/2 -translate-y-1/2 pointer-events-none" />
                  <input
                    type="text"
                    data-testid="workspace-project-search"
                    aria-label="対象プロジェクトを検索"
                    value={projectSearch}
                    onChange={(e) => setProjectSearch(e.target.value)}
                    placeholder="名前・パス・リポジトリ・エージェントで絞り込み..."
                    className="w-full bg-slate-900 border border-slate-700 rounded-lg pl-8 pr-7 py-1.5 text-xs text-slate-100 placeholder:text-slate-500 focus:outline-none focus:border-indigo-500"
                  />
                  {projectSearch && (
                    <button
                      type="button"
                      data-testid="workspace-project-search-clear"
                      onClick={() => setProjectSearch('')}
                      aria-label="プロジェクト検索をクリア"
                      className="absolute right-2 top-1/2 -translate-y-1/2 text-slate-400 hover:text-white"
                    >
                      <X className="w-3.5 h-3.5" />
                    </button>
                  )}
                </div>

                <select
                  data-testid="workspace-project-agent-filter"
                  aria-label="対象プロジェクトをエージェントで絞り込み"
                  value={projectAgentFilter}
                  onChange={(e) => setProjectAgentFilter(e.target.value)}
                  className="bg-slate-900 border border-slate-700 rounded-lg px-2 py-1.5 text-[11px] text-slate-200"
                >
                  <option value="">All Agents</option>
                  <option value="__unassigned__">Auto online (未割当)</option>
                  {agents
                    .filter((a) => a.status !== 'revoked')
                    .map((a) => (
                      <option key={a.id} value={a.id}>
                        {a.name}
                      </option>
                    ))}
                </select>

                <select
                  data-testid="workspace-project-provider-filter"
                  aria-label="対象プロジェクトをプロバイダで絞り込み"
                  value={projectProviderFilter}
                  onChange={(e) => setProjectProviderFilter(e.target.value)}
                  className="bg-slate-900 border border-slate-700 rounded-lg px-2 py-1.5 text-[11px] text-slate-200"
                >
                  <option value="">All Providers</option>
                  {PROJECT_PROVIDERS.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.label}
                    </option>
                  ))}
                </select>

                <select
                  data-testid="workspace-project-source-filter"
                  aria-label="対象プロジェクトをインポート元で絞り込み"
                  value={projectSourceFilter}
                  onChange={(e) => setProjectSourceFilter(e.target.value)}
                  className="bg-slate-900 border border-slate-700 rounded-lg px-2 py-1.5 text-[11px] text-slate-200"
                >
                  <option value="">All Sources</option>
                  {PROJECT_IMPORT_SOURCES.map((src) => (
                    <option key={src.id} value={src.id}>
                      {src.label}
                    </option>
                  ))}
                </select>

                <button
                  type="button"
                  data-testid="workspace-project-selected-only"
                  aria-pressed={showSelectedProjectsOnly}
                  onClick={() => setShowSelectedProjectsOnly((v) => !v)}
                  className={`px-2.5 py-1.5 rounded-lg text-[11px] border transition ${
                    showSelectedProjectsOnly
                      ? 'bg-indigo-600/25 border-indigo-500/70 text-indigo-200 font-medium'
                      : 'bg-slate-900 border-slate-700 text-slate-300 hover:text-white'
                  }`}
                >
                  選択中のみ ({selectedProjectIds.length})
                </button>
              </div>

              {hasProjectListFilter && (
                <div className="flex items-center justify-between gap-2 text-[11px] text-slate-400 px-0.5">
                  <span className="font-mono">
                    表示中: {visibleSelectableProjects.length} / {projects.length} 件
                  </span>
                  <button
                    type="button"
                    data-testid="workspace-project-filter-reset"
                    onClick={resetProjectListFilters}
                    className="text-indigo-300 hover:text-indigo-200"
                  >
                    フィルタをリセット
                  </button>
                </div>
              )}
            </div>
          )}

          <div
            data-testid="workspace-project-list"
            className="grid grid-cols-1 sm:grid-cols-2 gap-1.5 max-h-48 overflow-y-auto pr-0.5"
          >
            {projects.length === 0 ? (
              <span className="text-xs text-slate-500">プロジェクトがありません</span>
            ) : visibleSelectableProjects.length === 0 ? (
              <div className="sm:col-span-2 py-5 text-center space-y-1.5 text-xs text-slate-400">
                <div>条件に一致するプロジェクトがありません</div>
                <button
                  type="button"
                  onClick={resetProjectListFilters}
                  className="text-[11px] text-indigo-300 hover:text-indigo-200 underline"
                >
                  絞り込みをクリア
                </button>
              </div>
            ) : (
              visibleSelectableProjects.map((p) => {
                const checked = selectedProjectIdSet.has(p.id);
                const fetched = remoteMap[p.id];
                const remoteLabel =
                  fetched?.github_repo ||
                  extractGitHubRepoFromURL(fetched?.repo_url || p.repo_url) ||
                  extractRemoteDisplay(fetched?.repo_url || p.repo_url);
                const subLabel = remoteLabel || p.repo_path;
                const assignedAgentName = p.agent_id ? agentNameById.get(p.agent_id) || '' : '';
                return (
                  <label
                    key={p.id}
                    data-testid={`workspace-project-option-${p.id}`}
                    className={`flex items-center gap-2 px-2.5 py-2 rounded-lg border cursor-pointer transition ${
                      checked
                        ? 'bg-indigo-500/15 border-indigo-500/60 text-white'
                        : 'bg-slate-900/80 border-slate-800 text-slate-300 hover:border-slate-700'
                    }`}
                  >
                    <input
                      type="checkbox"
                      data-testid={`workspace-project-checkbox-${p.id}`}
                      checked={checked}
                      onChange={() => toggleProjectSelection(p.id)}
                      className="rounded border-slate-600 text-indigo-500 focus:ring-indigo-500 shrink-0"
                    />
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-1.5 min-w-0">
                        <span className="text-xs font-medium truncate">{p.name}</span>
                        {p.default_provider && (
                          <span className="text-[9px] font-mono px-1 py-0.2 rounded bg-slate-950 border border-slate-800 text-slate-400 shrink-0">
                            {p.default_provider}
                          </span>
                        )}
                      </div>
                      {(subLabel || assignedAgentName) && (
                        <div className="text-[10px] font-mono text-slate-400 truncate">
                          {[assignedAgentName, subLabel].filter(Boolean).join(' · ')}
                        </div>
                      )}
                    </div>
                    {checked && <Check className="w-3.5 h-3.5 text-indigo-400 shrink-0" />}
                  </label>
                );
              })
            )}
          </div>

          {/* Optional Advanced Project CEL */}
          <div className="pt-1 border-t border-slate-800/80">
            <button
              type="button"
              data-testid="workspace-toggle-project-cel"
              onClick={() => setShowProjectCelAdvanced((v) => !v)}
              className="inline-flex items-center gap-1 text-[11px] text-slate-400 hover:text-indigo-300"
            >
              {showProjectCelAdvanced ? <ChevronDown className="w-3 h-3" /> : <ChevronRight className="w-3 h-3" />}
              Project CEL で動的に絞り込む（上級・任意）
            </button>

            {showProjectCelAdvanced && (
              <div className="mt-2 space-y-2">
                <input
                  data-testid="workspace-project-cel-input"
                  value={projectCEL}
                  onChange={(e) => setProjectCEL(e.target.value)}
                  placeholder='例: name.startsWith("acme-") || repo.startsWith("acme/")'
                  className={`w-full bg-slate-950 border rounded-lg px-3 py-1.5 text-xs font-mono text-slate-100 ${
                    compiledProject.error ? 'border-rose-500' : 'border-slate-700 focus:border-indigo-500'
                  }`}
                />
                {compiledProject.error && (
                  <div data-testid="workspace-project-cel-error" className="text-[11px] text-rose-400 font-mono">
                    {compiledProject.error}
                  </div>
                )}
                <div className="flex gap-2">
                  <input
                    type="text"
                    data-testid="project-cel-autogen-prompt"
                    value={projectPrompt}
                    onChange={(e) => setProjectPrompt(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter') {
                        e.preventDefault();
                        handleAutoGenerateProjectCEL();
                      }
                    }}
                    placeholder="自然言語で Project CEL を生成..."
                    className="flex-1 bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs text-slate-100"
                  />
                  <button
                    type="button"
                    data-testid="project-cel-autogen-run"
                    disabled={generatingProjectCel || !projectPrompt.trim()}
                    onClick={handleAutoGenerateProjectCEL}
                    className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 disabled:opacity-50 text-white text-xs font-medium shrink-0"
                  >
                    <Wand2 className="w-3.5 h-3.5" />
                    {generatingProjectCel ? '生成中...' : '生成'}
                  </button>
                </div>
                {projectCelNotice && <div className="text-[11px] text-emerald-300">{projectCelNotice}</div>}
                {projectPresets.length > 0 && (
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="text-[10px] text-slate-500">プリセット:</span>
                    {projectPresets.map((preset) => (
                      <button
                        key={preset.id}
                        type="button"
                        onClick={() => {
                          setProjectCEL(preset.cel);
                          setProjectCelNotice(`プリセット「${preset.label}」を適用`);
                        }}
                        className={`px-2 py-0.5 rounded text-[11px] border transition ${
                          projectCEL.trim() === preset.cel
                            ? 'bg-indigo-600/30 border-indigo-400 text-indigo-200'
                            : 'bg-slate-900 border-slate-800 text-slate-400 hover:text-slate-200'
                        }`}
                      >
                        {preset.label}
                      </button>
                    ))}
                  </div>
                )}
                <div data-testid="workspace-matched-projects" className="text-[11px] text-slate-400">
                  一致するプロジェクト:{' '}
                  <span className="font-mono text-emerald-300">
                    {targetProjects.length} / {projects.length}
                  </span>
                  {targetProjects.length > 0 && (
                    <span className="ml-2 text-slate-300">
                      ({targetProjects.map((p) => p.name).join(', ')})
                    </span>
                  )}
                </div>
              </div>
            )}
          </div>
        </div>

        {/* Allowed Registered Harnesses & Models (Multi-select) */}
        <div className="p-3 rounded-xl bg-slate-950/70 border border-slate-800">
          <WorkspaceModelPicker
            agents={agents}
            value={allowedModels}
            onChange={setAllowedModels}
            onOpenModelSettings={onOpenModelSettings}
          />
        </div>

        {/* Collapsible Advanced Settings (CEL, Columns, Hooks, Labels, Skill Sync, Manual Schedules) */}
        <div className="pt-2 border-t border-slate-800 space-y-3">
          <button
            type="button"
            data-testid="workspace-advanced-settings-toggle"
            aria-expanded={showAdvancedSettings}
            onClick={() => setShowAdvancedSettings((v) => !v)}
            className="w-full flex items-center justify-between gap-2 px-3 py-2 rounded-xl bg-slate-950/60 hover:bg-slate-950 border border-slate-800 text-xs text-slate-300 hover:text-white transition"
          >
            <span className="inline-flex items-center gap-1.5 font-medium">
              {showAdvancedSettings ? <ChevronDown className="w-4 h-4 text-indigo-400" /> : <ChevronRight className="w-4 h-4 text-slate-400" />}
              <span>高度な設定（手動で詳細調整）</span>
            </span>
            <span className="text-[11px] text-slate-500">
              CEL・カラム・フック・ラベル・スキル同期・Cron
            </span>
          </button>

          {showAdvancedSettings && (
            <div className="space-y-4">
        {/* Auto-resolved Repositories from each project's default git remote */}
        <div
          data-testid="workspace-auto-remotes"
          className="space-y-1.5 p-3 rounded-xl bg-slate-950/60 border border-slate-800"
        >
          <div className="flex items-center justify-between gap-2">
            <span className="inline-flex items-center gap-1.5 text-xs font-medium text-slate-300">
              <GitBranch className="w-3.5 h-3.5 text-emerald-400" />
              リポジトリ（各プロジェクトのデフォルト remote 自動読み出し）
            </span>
            {targetProjects.length > 0 && (
              <button
                type="button"
                data-testid="workspace-refresh-remotes-btn"
                disabled={loadingRemotes}
                onClick={() => fetchProjectRemotes(targetProjects.map((p) => p.id), true)}
                className="inline-flex items-center gap-1 text-[11px] text-slate-400 hover:text-emerald-300 disabled:opacity-50"
              >
                <RefreshCw className={`w-3 h-3 ${loadingRemotes ? 'animate-spin' : ''}`} />
                {loadingRemotes ? '読込中...' : '再読込'}
              </button>
            )}
          </div>
          {resolvedProjectRemotes.length === 0 ? (
            <div className="text-[11px] text-slate-500">一致するプロジェクトがありません</div>
          ) : (
            <div className="space-y-1">
              {resolvedProjectRemotes.map(({ project, display, repoURL, remoteName }) => (
                <div
                  key={project.id}
                  data-testid={`workspace-project-remote-${project.id}`}
                  className="flex flex-wrap items-center justify-between gap-2 px-2.5 py-1.5 rounded-lg bg-slate-900/70 border border-slate-800/80 text-xs"
                >
                  <span className="text-slate-200 font-medium truncate">{project.name}</span>
                  {display ? (
                    <span
                      className="inline-flex items-center gap-1.5 font-mono text-[11px] text-emerald-300 truncate max-w-full"
                      title={repoURL}
                    >
                      {remoteName && (
                        <span className="px-1.5 py-0.5 rounded bg-slate-800 text-slate-400 text-[10px]">
                          {remoteName}
                        </span>
                      )}
                      <span className="truncate">{display}</span>
                    </span>
                  ) : (
                    <span className="text-[11px] text-slate-500">デフォルト remote 未設定</span>
                  )}
                </div>
              ))}
            </div>
          )}
        </div>

        {/* Workflow Templates & First-Class State Columns */}
        <div className="space-y-3 pt-2 border-t border-slate-800">
          {/* Template Selector */}
          <div data-testid="workspace-template-selector" className="space-y-2">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-xs font-medium text-slate-200">
                運用テンプレート（用途に合わせて初期状態レーンを切替）
              </span>
              <a
                href={CEL_DOCS_URL}
                target="_blank"
                rel="noreferrer"
                data-testid="cel-docs-link"
                className="inline-flex items-center gap-1 px-2 py-0.5 rounded-md bg-indigo-500/15 hover:bg-indigo-500/25 border border-indigo-500/35 text-[11px] text-indigo-300 hover:text-indigo-200 transition"
              >
                <BookOpen className="w-3 h-3" />
                <span>利用可能なCEL式ドキュメント</span>
                <ExternalLink className="w-2.5 h-2.5" />
              </a>
            </div>
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
              {WORKSPACE_TEMPLATES.map((tpl) => {
                const selected = activeTemplateId === tpl.id;
                return (
                  <button
                    key={tpl.id}
                    type="button"
                    data-testid={`workspace-template-${tpl.id}`}
                    onClick={() => applyTemplate(tpl.id)}
                    className={`text-left p-2.5 rounded-xl border transition space-y-1 ${
                      selected
                        ? 'bg-indigo-500/15 border-indigo-500/70 text-white'
                        : 'bg-slate-950/70 border-slate-800 text-slate-300 hover:border-slate-700 hover:bg-slate-900/70'
                    }`}
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="inline-flex items-center gap-1.5 text-xs font-semibold">
                        {templateIcon(tpl.id)}
                        {tpl.name}
                      </span>
                      <span className="text-[10px] font-mono text-slate-400">{tpl.columns.length} 状態</span>
                    </div>
                    <p className="text-[11px] text-slate-400 leading-snug">{tpl.subtitle}</p>
                    <div className="flex flex-wrap gap-1 pt-0.5">
                      {tpl.columns.map((c) => (
                        <span
                          key={c.id}
                          className="inline-flex items-center gap-1 text-[10px] px-1.5 py-0.5 rounded bg-slate-900/90 border border-slate-800 text-slate-300"
                        >
                          <span className={`w-1.5 h-1.5 rounded-full ${dotClassForColor(c.color)}`} />
                          {c.label}
                        </span>
                      ))}
                    </div>
                  </button>
                );
              })}
            </div>
          </div>

          {/* State Column Editor Header */}
          <div className="flex flex-wrap items-center justify-between gap-2 pt-1">
            <div>
              <span className="text-xs font-medium text-slate-200">
                状態カラム設計（状態ID・表示名・CEL条件・表示順）
              </span>
              <p className="text-[11px] text-slate-400">
                追加した状態も標準状態と同等に扱われ、ドラッグ移動やエージェント自動遷移の対象になります
              </p>
            </div>
            <div className="flex items-center gap-2">
              <button
                type="button"
                data-testid="workspace-add-col-btn"
                onClick={addStateCol}
                className="inline-flex items-center gap-1 px-2.5 py-1 rounded-md bg-indigo-600/20 hover:bg-indigo-600/30 border border-indigo-500/40 text-[11px] text-indigo-200 font-medium"
              >
                <Plus className="w-3 h-3" /> 状態カラムを追加
              </button>
              <button
                type="button"
                data-testid="workspace-reset-cols-btn"
                onClick={() => applyTemplate('agent_automation')}
                className="inline-flex items-center gap-1 text-[11px] text-slate-400 hover:text-slate-200"
              >
                <RotateCcw className="w-3 h-3" /> 初期状態に戻す
              </button>
            </div>
          </div>

          {/* Quick-add common automation / ops states */}
          {availableQuickPresets.length > 0 && (
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="text-[10px] text-slate-500">よく使う状態を追加:</span>
              {availableQuickPresets.map((preset) => (
                <button
                  key={preset.id}
                  type="button"
                  data-testid={`workspace-quick-add-${preset.id}`}
                  onClick={() => addQuickPresetCol(preset)}
                  className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] bg-slate-950 hover:bg-slate-800 border border-slate-800 hover:border-indigo-500/50 text-slate-300 transition"
                >
                  <span className={`w-1.5 h-1.5 rounded-full ${dotClassForColor(preset.color)}`} />
                  <span>+ {preset.label}</span>
                  <span className="font-mono text-[10px] text-slate-500">({preset.id})</span>
                </button>
              ))}
            </div>
          )}

          <div className="space-y-2">
            {columns.map((col, idx) => {
              const compiledCol = compiledColumnCELs[idx];
              const idErr = columnIdErrors[idx];
              const matchCount = previewCountsByCol[idx];
              const helperOpen = activeColHelperKey === col.rowKey;
              const testKey = col.id.trim() || col.rowKey;
              return (
                <div
                  key={col.rowKey}
                  data-testid={`workspace-col-row-${testKey}`}
                  className={`p-2.5 rounded-xl bg-slate-950/75 border space-y-2 ${borderClassForColor(col.color)}`}
                >
                  {/* Column header controls: Editable State ID, Display Label, Accent Color, Hidden, Reorder/Delete */}
                  <div className="flex flex-wrap items-center gap-2">
                    <div className="flex items-center gap-1.5 shrink-0">
                      <span className={`w-2.5 h-2.5 rounded-full shrink-0 ${dotClassForColor(col.color)}`} />
                      <select
                        aria-label="状態カラー"
                        data-testid={`workspace-col-color-${testKey}`}
                        value={col.color}
                        onChange={(e) =>
                          setColumns((prev) =>
                            prev.map((c, i) =>
                              i === idx ? { ...c, color: e.target.value as ColumnColorName } : c
                            )
                          )
                        }
                        className="bg-slate-900 border border-slate-700 rounded-md px-1.5 py-1 text-[11px] text-slate-300"
                      >
                        {COLUMN_COLOR_OPTIONS.map((opt) => (
                          <option key={opt.id} value={opt.id}>
                            {opt.label}
                          </option>
                        ))}
                      </select>
                    </div>

                    <input
                      data-testid={`workspace-col-id-${testKey}`}
                      value={col.id}
                      onChange={(e) => handleColIdChange(idx, e.target.value)}
                      placeholder="状態ID (例: plan_review)"
                      title="タスクの status として保存・参照される状態ID"
                      className={`w-36 sm:w-40 bg-slate-900 border rounded-lg px-2 py-1 text-xs font-mono text-indigo-200 ${
                        idErr ? 'border-rose-500' : 'border-slate-700 focus:border-indigo-500'
                      }`}
                    />

                    <input
                      data-testid={`workspace-col-label-${testKey}`}
                      value={col.label}
                      onChange={(e) =>
                        setColumns((prev) =>
                          prev.map((c, i) => (i === idx ? { ...c, label: e.target.value } : c))
                        )
                      }
                      placeholder="表示名 (例: Plan / 承認待ち)"
                      className="flex-1 min-w-[130px] bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1 text-xs text-slate-100"
                    />

                    {matchCount !== null && (
                      <span
                        className="text-[10px] font-mono px-1.5 py-0.5 rounded-full bg-slate-900 border border-slate-800 text-slate-300 shrink-0"
                        title="現在の対象タスクのうち、このカラムに一致する件数"
                      >
                        {matchCount}件一致
                      </span>
                    )}

                    <label className="inline-flex items-center gap-1 text-[11px] text-slate-400 shrink-0 cursor-pointer">
                      <input
                        type="checkbox"
                        data-testid={`workspace-col-hidden-${testKey}`}
                        checked={Boolean(col.hidden)}
                        onChange={(e) =>
                          setColumns((prev) =>
                            prev.map((c, i) => (i === idx ? { ...c, hidden: e.target.checked } : c))
                          )
                        }
                      />
                      非表示
                    </label>
                    <div className="flex items-center gap-0.5 shrink-0">
                      <button
                        type="button"
                        disabled={idx === 0}
                        onClick={() => moveCol(idx, -1)}
                        className="p-1 rounded hover:bg-slate-800 disabled:opacity-30 text-slate-400"
                        title="上（左）へ移動"
                      >
                        <ArrowUp className="w-3.5 h-3.5" />
                      </button>
                      <button
                        type="button"
                        disabled={idx === columns.length - 1}
                        onClick={() => moveCol(idx, 1)}
                        className="p-1 rounded hover:bg-slate-800 disabled:opacity-30 text-slate-400"
                        title="下（右）へ移動"
                      >
                        <ArrowDown className="w-3.5 h-3.5" />
                      </button>
                      <button
                        type="button"
                        data-testid={`workspace-col-delete-${testKey}`}
                        disabled={columns.length <= 1}
                        onClick={() => deleteCol(idx)}
                        className="p-1 rounded hover:bg-rose-950/70 disabled:opacity-30 text-slate-400 hover:text-rose-400"
                        title={columns.length <= 1 ? '最後の1カラムは削除できません' : 'この状態カラムを削除'}
                      >
                        <Trash2 className="w-3.5 h-3.5" />
                      </button>
                    </div>
                  </div>

                  {idErr && (
                    <div data-testid={`workspace-col-id-error-${testKey}`} className="text-[11px] text-rose-400">
                      {idErr}
                    </div>
                  )}

                  {/* Per-column CEL input */}
                  <div className="space-y-1">
                    <div className="flex items-center justify-between gap-2">
                      <label
                        htmlFor={`workspace-col-cel-input-${col.rowKey}`}
                        className="text-[11px] text-slate-400 font-mono"
                      >
                        表示条件 (CEL)
                      </label>
                      <button
                        type="button"
                        data-testid={`workspace-col-cel-helper-toggle-${testKey}`}
                        onClick={() =>
                          setActiveColHelperKey((prev) => (prev === col.rowKey ? null : col.rowKey))
                        }
                        className="inline-flex items-center gap-1 text-[11px] text-indigo-300 hover:text-indigo-200"
                      >
                        <Sparkles className="w-3 h-3" />
                        {helperOpen ? 'CEL自動生成を閉じる' : 'CEL自動生成'}
                      </button>
                    </div>
                    <input
                      id={`workspace-col-cel-input-${col.rowKey}`}
                      data-testid={`workspace-col-cel-${testKey}`}
                      value={col.cel || ''}
                      onChange={(e) =>
                        setColumns((prev) =>
                          prev.map((c, i) => (i === idx ? { ...c, cel: e.target.value } : c))
                        )
                      }
                      placeholder='例: status == "needs_attention" || agent_status == "failed"'
                      className={`w-full bg-slate-900 border rounded-lg px-2.5 py-1.5 text-xs font-mono text-slate-100 ${
                        compiledCol?.error ? 'border-rose-500' : 'border-slate-700 focus:border-indigo-500'
                      }`}
                    />
                    {compiledCol?.error && (
                      <div
                        data-testid={`workspace-col-cel-error-${testKey}`}
                        className="text-[11px] text-rose-400 font-mono"
                      >
                        {compiledCol.error}
                      </div>
                    )}
                    {helperOpen && (
                      <div className="pt-1">
                        <KanbanCelBuilder
                          tasks={previewTasks}
                          value={col.cel || ''}
                          onChange={(nextCEL) =>
                            setColumns((prev) =>
                              prev.map((c, i) => (i === idx ? { ...c, cel: nextCEL } : c))
                            )
                          }
                          compact
                        />
                      </div>
                    )}
                  </div>

                  {/* Per-column on_enter Hooks editor */}
                  <div className="pt-1.5 border-t border-slate-800/80 space-y-2">
                    <div className="flex items-center justify-between gap-2">
                      <button
                        type="button"
                        data-testid={`workspace-col-hooks-toggle-${testKey}`}
                        onClick={() =>
                          setExpandedHooksKey((prev) => (prev === col.rowKey ? null : col.rowKey))
                        }
                        className="inline-flex items-center gap-1.5 text-[11px] text-amber-300 hover:text-amber-200"
                      >
                        {expandedHooksKey === col.rowKey ? (
                          <ChevronDown className="w-3 h-3" />
                        ) : (
                          <ChevronRight className="w-3 h-3" />
                        )}
                        <Zap className="w-3 h-3" />
                        <span>カラム進入時 Hooks</span>
                        <span className="font-mono px-1.5 py-0.2 rounded-full bg-amber-500/15 border border-amber-500/35 text-[10px]">
                          {col.hooks.filter((h) => h.enabled).length}/{col.hooks.length}
                        </span>
                      </button>
                      <span className="text-[10px] text-slate-500">
                        タスクがこのカラムに入ったときに自動発火
                      </span>
                    </div>

                    {expandedHooksKey === col.rowKey && (
                      <div className="space-y-2 pl-2 border-l-2 border-amber-500/30">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className="text-[10px] text-slate-400">プリセット追加:</span>
                          <button
                            type="button"
                            data-testid={`workspace-col-hook-preset-launch_review-${testKey}`}
                            onClick={() => addHookToColumn(idx, 'launch_review')}
                            className="px-2 py-0.5 rounded bg-amber-500/15 hover:bg-amber-500/25 border border-amber-500/40 text-[11px] text-amber-200"
                          >
                            + 自動コードレビュー
                          </button>
                          <button
                            type="button"
                            data-testid={`workspace-col-hook-preset-launch_agent-${testKey}`}
                            onClick={() => addHookToColumn(idx, 'launch_agent')}
                            className="px-2 py-0.5 rounded bg-indigo-500/15 hover:bg-indigo-500/25 border border-indigo-500/40 text-[11px] text-indigo-200"
                          >
                            + エージェント自動実行
                          </button>
                          <button
                            type="button"
                            data-testid={`workspace-col-hook-preset-shell-${testKey}`}
                            onClick={() => addHookToColumn(idx, 'shell')}
                            className="px-2 py-0.5 rounded bg-emerald-500/15 hover:bg-emerald-500/25 border border-emerald-500/40 text-[11px] text-emerald-200"
                          >
                            + シェル検証 / Plan
                          </button>
                          <button
                            type="button"
                            data-testid={`workspace-col-hook-preset-update_task-${testKey}`}
                            onClick={() => addHookToColumn(idx, 'update_task')}
                            className="px-2 py-0.5 rounded bg-slate-800 hover:bg-slate-700 border border-slate-700 text-[11px] text-slate-200"
                          >
                            + タグ・メモ自動更新
                          </button>
                        </div>

                        {col.hooks.length === 0 ? (
                          <div className="text-[11px] text-slate-500 py-1">
                            Hook は未設定です。上のプリセットから追加してください。
                          </div>
                        ) : (
                          col.hooks.map((hook, hIdx) => {
                            const isSessionAction =
                              hook.action === 'launch_review' || hook.action === 'launch_agent';
                            return (
                              <div
                                key={hook.id}
                                data-testid={`workspace-col-hook-${testKey}-${hIdx}`}
                                className="p-2.5 rounded-lg bg-slate-900/90 border border-slate-800 space-y-2"
                              >
                                <div className="flex flex-wrap items-center gap-2">
                                  <label className="inline-flex items-center gap-1 text-[11px] text-slate-300 cursor-pointer shrink-0">
                                    <input
                                      type="checkbox"
                                      checked={hook.enabled}
                                      onChange={(e) =>
                                        updateHookInColumn(idx, hIdx, { enabled: e.target.checked })
                                      }
                                    />
                                    有効
                                  </label>
                                  <input
                                    value={hook.name}
                                    onChange={(e) =>
                                      updateHookInColumn(idx, hIdx, { name: e.target.value })
                                    }
                                    placeholder="Hook名"
                                    className="flex-1 min-w-[120px] bg-slate-950 border border-slate-700 rounded px-2 py-1 text-xs text-white"
                                  />
                                  <select
                                    value={hook.action}
                                    onChange={(e) =>
                                      updateHookInColumn(idx, hIdx, {
                                        action: e.target.value as KanbanColumnHookAction,
                                      })
                                    }
                                    className="bg-slate-950 border border-slate-700 rounded px-2 py-1 text-xs text-slate-200"
                                  >
                                    <option value="launch_review">自動レビュー発火 (launch_review)</option>
                                    <option value="launch_agent">エージェント実行 (launch_agent)</option>
                                    <option value="update_task">タスク自動更新 (update_task)</option>
                                  </select>
                                  <button
                                    type="button"
                                    onClick={() => removeHookFromColumn(idx, hIdx)}
                                    className="p-1 rounded text-slate-400 hover:text-rose-400 hover:bg-rose-950/60"
                                    title="この Hook を削除"
                                  >
                                    <Trash2 className="w-3.5 h-3.5" />
                                  </button>
                                </div>

                                {isSessionAction ? (
                                  <div className="space-y-2">
                                    <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
                                      <div>
                                        <label className="block text-[10px] text-slate-400 mb-0.5">
                                          Provider
                                        </label>
                                        <select
                                          data-testid="hook-provider-select"
                                          value={hook.provider || ''}
                                          onChange={(e) =>
                                            updateHookInColumn(idx, hIdx, { provider: e.target.value })
                                          }
                                          className="w-full bg-slate-950 border border-slate-700 rounded px-2 py-1 text-xs text-slate-200"
                                        >
                                          <option value="">タスク設定を引き継ぐ</option>
                                          <option value="claude">claude</option>
                                          <option value="codex">codex</option>
                                          <option value="agy">agy (Antigravity)</option>
                                          <option value="opencode">opencode</option>
                                          <option value="copilot">copilot</option>
                                          <option value="shell">shell</option>
                                        </select>
                                      </div>
                                      <div>
                                        <label className="block text-[10px] text-slate-400 mb-0.5">
                                          実行 Agent（任意）
                                        </label>
                                        <select
                                          value={hook.agent_id || ''}
                                          onChange={(e) =>
                                            updateHookInColumn(idx, hIdx, { agent_id: e.target.value })
                                          }
                                          className="w-full bg-slate-950 border border-slate-700 rounded px-2 py-1 text-xs text-slate-200"
                                        >
                                          <option value="">Auto（プロジェクト既定）</option>
                                          {agents
                                            .filter((a) => a.status !== 'revoked')
                                            .map((a) => (
                                              <option key={a.id} value={a.id}>
                                                {a.name}
                                              </option>
                                            ))}
                                        </select>
                                      </div>
                                      <div>
                                        <label className="block text-[10px] text-slate-400 mb-0.5">
                                          Model（任意）
                                        </label>
                                        <ModelComboboxInput
                                          inputTestId="hook-model-input"
                                          ariaLabel="Hook モデル入力"
                                          provider={hook.provider || ''}
                                          agentId={
                                            hook.agent_id ||
                                            agents.find((a) => a.status === 'online')?.id
                                          }
                                          value={hook.model || ''}
                                          onChange={(nextModel) =>
                                            updateHookInColumn(idx, hIdx, { model: nextModel })
                                          }
                                          placeholder="例: gpt-5.3-codex / sonnet"
                                          className="w-full bg-slate-950 border border-slate-700 rounded px-2 py-1 text-xs font-mono text-slate-200 focus:outline-none focus:border-indigo-500"
                                        />
                                      </div>
                                    </div>
                                    <div>
                                      <label className="block text-[10px] text-slate-400 mb-0.5">
                                        プロンプト / コマンドテンプレート（変数: {'{{task.title}}'}, {'{{task.description}}'}, {'{{column.label}}'}, {'{{project.name}}'}）
                                      </label>
                                      <textarea
                                        rows={2}
                                        data-testid="hook-prompt-input"
                                        value={hook.prompt || ''}
                                        onChange={(e) =>
                                          updateHookInColumn(idx, hIdx, { prompt: e.target.value })
                                        }
                                        placeholder="空欄の場合は既定のレビュー/実行プロンプトを使用"
                                        className="w-full bg-slate-950 border border-slate-700 rounded px-2.5 py-1.5 text-xs text-slate-100"
                                      />
                                    </div>
                                  </div>
                                ) : (
                                  <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                                    <div>
                                      <label className="block text-[10px] text-slate-400 mb-0.5">
                                        追加するタグ（カンマ区切り）
                                      </label>
                                      <input
                                        value={(hook.add_labels || []).join(', ')}
                                        onChange={(e) =>
                                          updateHookInColumn(idx, hIdx, {
                                            add_labels: e.target.value
                                              .split(',')
                                              .map((s) => s.trim())
                                              .filter(Boolean),
                                          })
                                        }
                                        placeholder="例: reviewed, triaged"
                                        className="w-full bg-slate-950 border border-slate-700 rounded px-2 py-1 text-xs text-slate-200"
                                      />
                                    </div>
                                    <div>
                                      <label className="block text-[10px] text-slate-400 mb-0.5">
                                        除外するタグ（カンマ区切り）
                                      </label>
                                      <input
                                        value={(hook.remove_labels || []).join(', ')}
                                        onChange={(e) =>
                                          updateHookInColumn(idx, hIdx, {
                                            remove_labels: e.target.value
                                              .split(',')
                                              .map((s) => s.trim())
                                              .filter(Boolean),
                                          })
                                        }
                                        placeholder="例: needs-triage"
                                        className="w-full bg-slate-950 border border-slate-700 rounded px-2 py-1 text-xs text-slate-200"
                                      />
                                    </div>
                                    <div>
                                      <label className="block text-[10px] text-slate-400 mb-0.5">
                                        遷移先状態ID（任意）
                                      </label>
                                      <input
                                        value={hook.set_status || ''}
                                        onChange={(e) =>
                                          updateHookInColumn(idx, hIdx, { set_status: e.target.value })
                                        }
                                        placeholder="例: needs_attention"
                                        className="w-full bg-slate-950 border border-slate-700 rounded px-2 py-1 text-xs font-mono text-slate-200"
                                      />
                                    </div>
                                    <div>
                                      <label className="block text-[10px] text-slate-400 mb-0.5">
                                        自動化メモ（任意）
                                      </label>
                                      <input
                                        value={hook.set_automation_note || ''}
                                        onChange={(e) =>
                                          updateHookInColumn(idx, hIdx, {
                                            set_automation_note: e.target.value,
                                          })
                                        }
                                        placeholder="例: レビュー対象として自動分類"
                                        className="w-full bg-slate-950 border border-slate-700 rounded px-2 py-1 text-xs text-slate-200"
                                      />
                                    </div>
                                  </div>
                                )}

                                <div className="flex flex-wrap items-center gap-3 text-[11px] text-slate-400 pt-0.5">
                                  {isSessionAction && (
                                    <>
                                      <label className="inline-flex items-center gap-1 cursor-pointer">
                                        <input
                                          type="checkbox"
                                          checked={Boolean(hook.reuse_workspace)}
                                          onChange={(e) =>
                                            updateHookInColumn(idx, hIdx, {
                                              reuse_workspace: e.target.checked,
                                            })
                                          }
                                        />
                                        既存 Worktree 再利用
                                      </label>
                                      <label className="inline-flex items-center gap-1 cursor-pointer">
                                        <input
                                          type="checkbox"
                                          checked={Boolean(hook.require_permission)}
                                          onChange={(e) =>
                                            updateHookInColumn(idx, hIdx, {
                                              require_permission: e.target.checked,
                                            })
                                          }
                                        />
                                        承認ゲート必須
                                      </label>
                                    </>
                                  )}
                                  <label className="inline-flex items-center gap-1 cursor-pointer">
                                    <input
                                      type="checkbox"
                                      data-testid="hook-trigger-on-sync"
                                      checked={Boolean(hook.trigger_on_sync)}
                                      onChange={(e) =>
                                        updateHookInColumn(idx, hIdx, {
                                          trigger_on_sync: e.target.checked,
                                        })
                                      }
                                    />
                                    GitHub同期時にも発火
                                  </label>
                                  <label className="inline-flex items-center gap-1 ml-auto">
                                    <span>クールダウン(秒)</span>
                                    <input
                                      type="number"
                                      min={0}
                                      max={86400}
                                      value={hook.cooldown_sec ?? 60}
                                      onChange={(e) =>
                                        updateHookInColumn(idx, hIdx, {
                                          cooldown_sec: Math.max(0, parseInt(e.target.value || '0', 10) || 0),
                                        })
                                      }
                                      className="w-16 bg-slate-950 border border-slate-700 rounded px-1.5 py-0.5 text-xs font-mono text-slate-200"
                                    />
                                  </label>
                                </div>
                              </div>
                            );
                          })
                        )}
                      </div>
                    )}
                  </div>
                </div>
              );
            })}
          </div>
        </div>

        {/* Workspace Label Catalog (Checkboxes by namespace) */}
        <div
          data-testid="workspace-label-catalog-section"
          className="space-y-2.5 pt-3 border-t border-slate-800"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <span className="inline-flex items-center gap-1.5 text-xs font-medium text-slate-200">
                <Tag className="w-3.5 h-3.5 text-amber-400" />
                使うラベルセット（GitHub ラベル / タスク分類）
              </span>
              <p className="text-[11px] text-slate-400">
                チェックしたラベルがタスク編集のワンクリック候補・生成スキル規約・GitHub ラベル同期の対象になります
              </p>
            </div>
            <span className="text-[11px] font-mono text-slate-400">
              {labelCatalog.filter((l) => l.enabled).length} / {labelCatalog.length} 有効
            </span>
          </div>

          <div className="space-y-2 max-h-64 overflow-y-auto pr-1">
            {groupedLabels.map(([groupName, items]) => {
              const allOn = items.every((i) => i.enabled);
              const isExclusive = items.some((i) => i.exclusive);
              return (
                <div
                  key={groupName}
                  className="p-2.5 rounded-xl bg-slate-950/70 border border-slate-800 space-y-1.5"
                >
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex items-center gap-1.5">
                      <span className="text-[11px] font-mono font-semibold text-indigo-300">
                        {groupName}:*
                      </span>
                      <span className="text-[10px] px-1.5 py-0.2 rounded bg-slate-900 border border-slate-800 text-slate-400">
                        {isExclusive ? '単一選択（排他）' : '複数選択可'}
                      </span>
                    </div>
                    <button
                      type="button"
                      onClick={() => setCatalogGroupEnabled(groupName, !allOn)}
                      className="text-[10px] text-indigo-300 hover:text-indigo-200"
                    >
                      {allOn ? 'すべて解除' : 'すべて選択'}
                    </button>
                  </div>
                  <div className="grid grid-cols-1 sm:grid-cols-2 gap-1.5">
                    {items.map((def) => (
                      <label
                        key={def.name}
                        className={`flex items-start gap-2 px-2 py-1.5 rounded-lg border cursor-pointer transition ${
                          def.enabled
                            ? 'bg-slate-900/90 border-indigo-500/40 text-slate-100'
                            : 'bg-slate-950/60 border-slate-800/80 text-slate-500 hover:border-slate-700'
                        }`}
                      >
                        <input
                          type="checkbox"
                          data-testid={`workspace-label-checkbox-${def.name}`}
                          checked={def.enabled}
                          onChange={() => toggleCatalogLabel(def.name)}
                          className="mt-0.5 rounded border-slate-600 text-indigo-500 shrink-0"
                        />
                        <div className="min-w-0 flex-1">
                          <span
                            className={`inline-block text-[10px] font-mono px-1.5 py-0.2 rounded border ${labelBadgeClass(
                              def.name,
                              labelCatalog
                            )}`}
                          >
                            {def.name}
                          </span>
                          {def.description && (
                            <div className="text-[10px] text-slate-400 leading-snug mt-0.5 truncate" title={def.description}>
                              {def.description}
                            </div>
                          )}
                        </div>
                      </label>
                    ))}
                  </div>
                </div>
              );
            })}
          </div>

          {/* Add custom label */}
          <div className="flex flex-wrap items-center gap-1.5 p-2 rounded-lg bg-slate-950/60 border border-slate-800">
            <input
              data-testid="workspace-custom-label-input"
              value={newLabelName}
              onChange={(e) => setNewLabelName(e.target.value)}
              placeholder="カスタムラベル追加 (例: layer:k8s)"
              className="flex-1 min-w-[140px] bg-slate-900 border border-slate-700 rounded px-2 py-1 text-xs font-mono text-slate-100"
            />
            <input
              value={newLabelDesc}
              onChange={(e) => setNewLabelDesc(e.target.value)}
              placeholder="説明（任意）"
              className="flex-1 min-w-[120px] bg-slate-900 border border-slate-700 rounded px-2 py-1 text-xs text-slate-200"
            />
            <select
              aria-label="カスタムラベル色"
              value={newLabelColor}
              onChange={(e) => setNewLabelColor(e.target.value as ColumnColorName)}
              className="bg-slate-900 border border-slate-700 rounded px-1.5 py-1 text-[11px] text-slate-300"
            >
              {COLUMN_COLOR_OPTIONS.map((opt) => (
                <option key={opt.id} value={opt.id}>
                  {opt.label}
                </option>
              ))}
            </select>
            <label className="inline-flex items-center gap-1 text-[11px] text-slate-400 cursor-pointer">
              <input
                type="checkbox"
                checked={newLabelExclusive}
                onChange={(e) => setNewLabelExclusive(e.target.checked)}
              />
              排他
            </label>
            <button
              type="button"
              onClick={handleAddCustomLabel}
              disabled={!newLabelName.trim()}
              className="inline-flex items-center gap-1 px-2.5 py-1 rounded bg-slate-800 hover:bg-slate-700 disabled:opacity-40 text-xs text-slate-200"
            >
              <Plus className="w-3 h-3" /> 追加
            </button>
          </div>
        </div>

        {/* Workspace Repository Skill & Auto-Commit Sync */}
        <div
          data-testid="workspace-skill-config-section"
          className="space-y-2.5 pt-3 border-t border-slate-800"
        >
          <div className="p-3 rounded-xl bg-slate-950/70 border border-slate-800 space-y-2">
            <div className="flex items-start justify-between gap-3">
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-1.5 flex-wrap">
                  <FileCode2 className="w-3.5 h-3.5 text-emerald-400 shrink-0" />
                  <span
                    id="workspace-skill-enabled-label"
                    className="text-xs font-medium text-slate-100"
                  >
                    配下リポジトリへ Workspace 専用スキルを配置する
                  </span>
                  <button
                    type="button"
                    data-testid="workspace-skill-enabled-info-btn"
                    aria-label="Workspace 専用スキル配置の説明"
                    aria-expanded={showSkillEnabledInfo}
                    aria-controls="workspace-skill-enabled-info-tip"
                    onClick={() => setShowSkillEnabledInfo((v) => !v)}
                    className={`inline-flex items-center justify-center p-0.5 rounded-full transition-colors ${
                      showSkillEnabledInfo
                        ? 'text-indigo-300 bg-indigo-500/20'
                        : 'text-slate-400 hover:text-indigo-300 hover:bg-slate-800'
                    }`}
                    title="スキル配置の説明を表示"
                  >
                    <Info className="w-3.5 h-3.5" />
                  </button>
                </div>
                <p className="text-[11px] text-slate-400 mt-0.5 break-all">
                  {skillConfig.enabled
                    ? `ON: ${skillPreview.relPath} を生成・同期対象にします`
                    : 'OFF: 配下リポジトリへスキルは配置せず、ボードとラベル設定のみ利用します'}
                </p>
              </div>
              <div className="flex items-center gap-2 shrink-0 pt-0.5">
                <span
                  className={`text-[10px] font-mono font-semibold ${
                    skillConfig.enabled ? 'text-emerald-300' : 'text-slate-500'
                  }`}
                >
                  {skillConfig.enabled ? 'ON' : 'OFF'}
                </span>
                <button
                  type="button"
                  role="switch"
                  aria-checked={Boolean(skillConfig.enabled)}
                  aria-labelledby="workspace-skill-enabled-label"
                  data-testid="workspace-skill-enabled-switch"
                  onClick={() => {
                    const nextEnabled = !skillConfig.enabled;
                    setSkillConfig((prev) => ({ ...prev, enabled: nextEnabled }));
                    if (!nextEnabled) {
                      setShowSyncModeInfo(false);
                    }
                  }}
                  className={`relative inline-flex h-5 w-9 shrink-0 cursor-pointer items-center rounded-full border transition-colors ${
                    skillConfig.enabled
                      ? 'bg-emerald-500 border-emerald-400'
                      : 'bg-slate-800 border-slate-700'
                  }`}
                >
                  <span
                    className={`inline-block h-3.5 w-3.5 transform rounded-full bg-white shadow transition-transform ${
                      skillConfig.enabled ? 'translate-x-4' : 'translate-x-0.5'
                    }`}
                  />
                </button>
              </div>
            </div>

            {showSkillEnabledInfo && (
              <div
                id="workspace-skill-enabled-info-tip"
                data-testid="workspace-skill-enabled-info-tip"
                role="note"
                className="p-2.5 rounded-lg bg-slate-900/95 border border-indigo-500/35 text-[11px] text-slate-300 space-y-1 leading-relaxed"
              >
                <p>
                  Workspace の運用ルール・ラベル規約・MCP 操作手順をまとめたスキルファイル（
                  <code className="font-mono text-[10px] text-emerald-300 break-all">
                    .agents/skills/vp-kanban-&lt;slug&gt;/SKILL.md
                  </code>
                  ）を配下リポジトリへ配置するかどうかを切り替えます。
                </p>
                <p className="text-slate-400">
                  リポジトリにスキルファイルを置かず、カンバンボードとラベル管理だけ使いたい場合は{' '}
                  <strong className="text-slate-200">OFF</strong> にしてください。
                </p>
              </div>
            )}
          </div>

          {skillConfig.enabled && (
            <div className="space-y-3 p-3 rounded-xl bg-slate-950/70 border border-slate-800">
              {/* Skill Name Preview & Custom Slug */}
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5 items-start">
                <div>
                  <label className="block text-[11px] text-slate-400 mb-1">
                    スキル識別名 (slug・任意 / 空欄時は Workspace 名から自動生成)
                  </label>
                  <input
                    data-testid="workspace-skill-slug-input"
                    value={skillConfig.skill_slug || ''}
                    onChange={(e) =>
                      setSkillConfig((prev) => ({ ...prev, skill_slug: e.target.value }))
                    }
                    placeholder="例: prod-infra / vibe-planet"
                    className="w-full bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs font-mono text-indigo-200"
                  />
                  {skillPreview.usedFallback && !(skillConfig.skill_slug || '').trim() && (
                    <p className="text-[10px] text-amber-300/90 mt-1">
                      日本語のみの Workspace 名のため仮スラッグになります。識別しやすい英数字 slug（例: prod-infra）の指定をおすすめします。
                    </p>
                  )}
                </div>
                <div className="p-2.5 rounded-lg bg-slate-900/90 border border-slate-800 space-y-1">
                  <div className="text-[10px] text-slate-400">生成されるスキル名 / 配置パス</div>
                  <div
                    data-testid="workspace-skill-name-preview"
                    className="text-xs font-mono font-semibold text-emerald-300 break-all"
                  >
                    {skillPreview.skillName}
                  </div>
                  <div
                    data-testid="workspace-skill-path-preview"
                    className="text-[10px] font-mono text-slate-400 break-all"
                  >
                    {skillPreview.relPath}
                  </div>
                </div>
              </div>

              {/* Workflow / Ops Rules Checkboxes */}
              <div className="space-y-1.5">
                <div className="text-[11px] font-medium text-slate-300">
                  スキルに組み込む運用ルール（Checkbox で選択）
                </div>
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-1.5">
                  {(skillConfig.rules || []).map((rule) => (
                    <label
                      key={rule.id}
                      className={`flex items-start gap-2 p-2 rounded-lg border cursor-pointer transition ${
                        rule.enabled
                          ? 'bg-emerald-500/10 border-emerald-500/40 text-slate-100'
                          : 'bg-slate-900/70 border-slate-800 text-slate-400 hover:border-slate-700'
                      }`}
                    >
                      <input
                        type="checkbox"
                        data-testid={`workspace-skill-rule-checkbox-${rule.id}`}
                        checked={rule.enabled}
                        onChange={() =>
                          setSkillConfig((prev) => ({
                            ...prev,
                            rules: (prev.rules || []).map((r) =>
                              r.id === rule.id ? { ...r, enabled: !r.enabled } : r
                            ),
                          }))
                        }
                        className="mt-0.5 rounded border-slate-600 text-emerald-500 shrink-0"
                      />
                      <div className="min-w-0 flex-1">
                        <div className="text-xs font-medium leading-snug">{rule.name}</div>
                        {rule.description && (
                          <div className="text-[10px] text-slate-400 leading-snug mt-0.5">
                            {rule.description}
                          </div>
                        )}
                      </div>
                    </label>
                  ))}
                </div>
              </div>

              {/* Custom Instructions */}
              <div>
                <label className="block text-[11px] text-slate-400 mb-1">
                  追加ガードレール・Workspace 固有指示（任意 / SKILL.md に追記）
                </label>
                <textarea
                  rows={2}
                  data-testid="workspace-skill-custom-instructions"
                  value={skillConfig.custom_instructions || ''}
                  onChange={(e) =>
                    setSkillConfig((prev) => ({
                      ...prev,
                      custom_instructions: e.target.value,
                    }))
                  }
                  placeholder="例: 本番クラスタ更新は JST 02:00-05:00 のメンテナンス窓でのみ適用すること"
                  className="w-full bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs text-slate-100"
                />
              </div>

              {/* Auto-Commit & GitHub Labels Sync Controls */}
              <div className="space-y-2.5 pt-2 border-t border-slate-800/80">
                <label className="inline-flex items-center gap-1.5 text-xs text-slate-200 cursor-pointer">
                  <input
                    type="checkbox"
                    data-testid="workspace-skill-auto-commit-checkbox"
                    checked={Boolean(skillConfig.auto_commit)}
                    onChange={(e) =>
                      setSkillConfig((prev) => ({ ...prev, auto_commit: e.target.checked }))
                    }
                    className="rounded border-slate-600 text-indigo-500"
                  />
                  <span>保存時に配下リポジトリへ自動コミット（隔離 Worktree 経由）</span>
                </label>

                <div className="space-y-1.5">
                  <div className="flex flex-wrap items-center gap-2">
                    <div className="inline-flex items-center gap-1">
                      <label
                        htmlFor="workspace-skill-sync-mode-select"
                        data-testid="workspace-skill-sync-mode-label"
                        className="text-[11px] font-medium text-slate-300"
                      >
                        スキル同期の反映方式
                      </label>
                      <button
                        type="button"
                        data-testid="workspace-skill-sync-mode-info-btn"
                        aria-label="スキル同期の反映方式の説明"
                        aria-expanded={showSyncModeInfo}
                        aria-controls="workspace-skill-sync-mode-info-tip"
                        onClick={() => setShowSyncModeInfo((v) => !v)}
                        className={`inline-flex items-center justify-center p-0.5 rounded-full transition-colors ${
                          showSyncModeInfo
                            ? 'text-indigo-300 bg-indigo-500/20'
                            : 'text-slate-400 hover:text-indigo-300 hover:bg-slate-800'
                        }`}
                        title="同期反映方式の説明を表示"
                      >
                        <Info className="w-3.5 h-3.5" />
                      </button>
                    </div>

                    <select
                      id="workspace-skill-sync-mode-select"
                      data-testid="workspace-skill-sync-mode-select"
                      value={skillConfig.sync_mode || 'commit'}
                      onChange={(e) =>
                        setSkillConfig((prev) => ({ ...prev, sync_mode: e.target.value }))
                      }
                      className="bg-slate-900 border border-slate-700 rounded-lg px-2 py-1 text-xs text-slate-200 max-w-full"
                    >
                      <option value="commit">ローカルコミットのみ (default branch)</option>
                      <option value="commit_and_push">コミット & Push (default branch)</option>
                      <option value="branch_pr">専用ブランチへ Push & PR 作成</option>
                    </select>
                  </div>

                  {showSyncModeInfo && (
                    <div
                      id="workspace-skill-sync-mode-info-tip"
                      data-testid="workspace-skill-sync-mode-info-tip"
                      role="note"
                      className="p-2.5 rounded-lg bg-slate-900/95 border border-indigo-500/35 text-[11px] text-slate-300 space-y-1.5 leading-relaxed"
                    >
                      <p>
                        配下リポジトリへ{' '}
                        <code className="font-mono text-[10px] text-emerald-300 break-all">
                          {skillPreview.relPath}
                        </code>{' '}
                        を同期するときの Git 反映方式です（一時隔離 Worktree 経由のため作業中ブランチの未コミット変更は壊しません）。
                      </p>
                      <ul className="list-disc pl-4 space-y-0.5 text-slate-300">
                        <li>
                          <strong className="text-slate-100">ローカルコミットのみ (default branch)</strong>: ローカルのデフォルトブランチへコミットのみ反映します（リモートへの Push は行いません）。
                        </li>
                        <li>
                          <strong className="text-slate-100">コミット &amp; Push (default branch)</strong>: コミット後、デフォルトブランチへ{' '}
                          <code className="font-mono text-[10px]">git push origin</code> まで実行します。
                        </li>
                        <li>
                          <strong className="text-slate-100">専用ブランチへ Push &amp; PR 作成</strong>:{' '}
                          <code className="font-mono text-[10px] break-all">
                            chore/{skillPreview.skillName}
                          </code>{' '}
                          ブランチを作成して Push し、PR を作成します（保護ブランチ向け）。
                        </li>
                      </ul>
                      <p className="text-[10px] text-slate-400">
                        ※ 「保存時に配下リポジトリへ自動コミット」ON の保存時、または編集画面の「今すぐ配下リポへ同期」実行時に適用されます。
                      </p>
                    </div>
                  )}
                </div>

                <div className="flex flex-wrap items-center gap-3">
                  <label className="inline-flex items-center gap-1.5 text-xs text-slate-300 cursor-pointer">
                    <input
                      type="checkbox"
                      data-testid="workspace-skill-sync-gh-labels-checkbox"
                      checked={Boolean(skillConfig.sync_github_labels)}
                      onChange={(e) =>
                        setSkillConfig((prev) => ({
                          ...prev,
                          sync_github_labels: e.target.checked,
                        }))
                      }
                      className="rounded border-slate-600 text-indigo-500"
                    />
                    <span>有効ラベルを GitHub リポジトリの Labels にも同期する</span>
                  </label>
                  {skillConfig.sync_github_labels && workspace && (
                    <input
                      type="password"
                      value={syncGitHubToken}
                      onChange={(e) => setSyncGitHubToken(e.target.value)}
                      placeholder="GitHub Token (空欄時はサーバー GITHUB_TOKEN)"
                      className="flex-1 min-w-[200px] bg-slate-900 border border-slate-700 rounded px-2 py-1 text-[11px] font-mono text-slate-200"
                    />
                  )}
                </div>
              </div>

              {/* Per-Repo Sync Status & Manual Re-sync (when editing an existing workspace) */}
              {workspace && (
                <div className="space-y-1.5 pt-2 border-t border-slate-800/80">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[11px] font-medium text-slate-300">
                      リポジトリ同期ステータス
                      {syncState.skill_name && (
                        <span className="ml-1.5 font-mono text-[10px] text-emerald-300">
                          ({syncState.skill_name})
                        </span>
                      )}
                    </span>
                    <button
                      type="button"
                      data-testid="workspace-sync-now-btn"
                      disabled={syncingSkills || busy}
                      onClick={handleManualSyncSkills}
                      className="inline-flex items-center gap-1 px-2.5 py-1 rounded-md bg-emerald-600/20 hover:bg-emerald-600/30 border border-emerald-500/40 text-[11px] text-emerald-200 disabled:opacity-50"
                    >
                      <RefreshCw className={`w-3 h-3 ${syncingSkills ? 'animate-spin' : ''}`} />
                      {syncingSkills ? '同期中...' : '今すぐ配下リポへ同期'}
                    </button>
                  </div>
                  {syncError && (
                    <div className="text-[11px] text-rose-400">{syncError}</div>
                  )}
                  {(syncState.repos || []).length === 0 ? (
                    <div className="text-[11px] text-slate-500">
                      まだ同期履歴がありません。保存または「今すぐ配下リポへ同期」で導入できます。
                    </div>
                  ) : (
                    <div className="space-y-1">
                      {(syncState.repos || []).map((repo) => (
                        <div
                          key={repo.project_id}
                          data-testid={`workspace-sync-status-${repo.project_id}`}
                          className="flex flex-wrap items-center justify-between gap-2 px-2.5 py-1.5 rounded-lg bg-slate-900/80 border border-slate-800 text-[11px]"
                        >
                          <div className="flex items-center gap-2 min-w-0">
                            <span className="font-medium text-slate-200 truncate">
                              {repo.project_name}
                            </span>
                            <span
                              className={`px-1.5 py-0.2 rounded font-mono text-[10px] ${
                                repo.status === 'synced' || repo.status === 'no_change'
                                  ? 'bg-emerald-500/15 text-emerald-300'
                                  : repo.status === 'offline' || repo.status === 'skipped'
                                  ? 'bg-amber-500/15 text-amber-300'
                                  : 'bg-rose-500/15 text-rose-300'
                              }`}
                            >
                              {repo.status}
                            </span>
                            {repo.commit_hash && (
                              <span className="font-mono text-[10px] text-slate-400">
                                {repo.commit_hash.slice(0, 8)}
                              </span>
                            )}
                            {repo.pr_url && (
                              <a
                                href={repo.pr_url}
                                target="_blank"
                                rel="noreferrer"
                                className="inline-flex items-center gap-0.5 text-indigo-300 hover:underline"
                              >
                                PR <ExternalLink className="w-2.5 h-2.5" />
                              </a>
                            )}
                          </div>
                          {repo.error && (
                            <span className="text-[10px] text-rose-300 truncate max-w-[260px]" title={repo.error}>
                              {repo.error}
                            </span>
                          )}
                        </div>
                      ))}
                    </div>
                  )}
                </div>
              )}
            </div>
          )}
        </div>

        {/* Workspace Scheduled Tasks (Periodic Vulnerability Scan, Status Monitor & Custom Cron) */}
        <div
          data-testid="workspace-schedule-section"
          className="space-y-2.5 pt-3 border-t border-slate-800"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <span className="inline-flex items-center gap-1.5 text-xs font-medium text-slate-200">
                <CalendarClock className="w-3.5 h-3.5 text-indigo-400" />
                定期スケジュールタスク（脆弱性調査・ステータス監視・カスタム Cron）
              </span>
              <p className="text-[11px] text-slate-400">
                サーバー側スケジューラが任意の Harness (claude / codex / agy / copilot / opencode / shell) で定期実行します。各タスクはスイッチで ON/OFF 切替できます
              </p>
            </div>
            <div className="flex items-center gap-2">
              <span className="text-[11px] font-mono text-slate-400">
                {schedules.filter((s) => s.enabled).length} / {schedules.length} ON
              </span>
              <button
                type="button"
                onClick={handleRestoreDefaultSchedules}
                className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-slate-800 hover:bg-slate-700 border border-slate-700 text-[11px] text-slate-300"
              >
                <RotateCcw className="w-3 h-3" /> デフォルト補完
              </button>
              <button
                type="button"
                data-testid="workspace-add-custom-schedule-btn"
                onClick={handleAddCustomSchedule}
                className="inline-flex items-center gap-1 px-2.5 py-1 rounded-md bg-indigo-600/20 hover:bg-indigo-600/30 border border-indigo-500/40 text-[11px] text-indigo-200 font-medium"
              >
                <Plus className="w-3 h-3" /> スケジュール追加
              </button>
            </div>
          </div>

          {schedules.length === 0 ? (
            <div className="p-3 rounded-xl bg-slate-950/60 border border-slate-800 text-[11px] text-slate-500">
              定期スケジュールは未設定です。「デフォルト補完」または「スケジュール追加」から設定できます。
            </div>
          ) : (
            <div className="space-y-2">
              {schedules.map((sched, sIdx) => {
                const sErr = scheduleErrors[sIdx] || { cron: null, prompt: null, agentMismatch: null };
                const isExpanded =
                  expandedScheduleId === sched.id ||
                  Boolean(sErr.cron) ||
                  Boolean(sErr.prompt) ||
                  Boolean(sErr.agentMismatch);
                const selectedSchedProj = sched.project_id ? projectById.get(sched.project_id) : undefined;
                const scheduleProjectChoices =
                  selectedSchedProj && !targetProjects.some((p) => p.id === selectedSchedProj.id)
                    ? [selectedSchedProj, ...targetProjects]
                    : targetProjects;
                const targetProjectCountByAgent = new Map<string, number>();
                for (const tp of targetProjects) {
                  if (tp.agent_id) {
                    targetProjectCountByAgent.set(
                      tp.agent_id,
                      (targetProjectCountByAgent.get(tp.agent_id) || 0) + 1
                    );
                  }
                }
                return (
                  <div
                    key={sched.id}
                    data-testid={`workspace-schedule-row-${sched.id}`}
                    className={`p-2.5 rounded-xl border space-y-2 transition ${
                      sErr.cron || sErr.prompt || sErr.agentMismatch
                        ? 'bg-slate-950/80 border-rose-500/70'
                        : sched.enabled
                        ? 'bg-slate-950/80 border-indigo-500/45'
                        : 'bg-slate-950/50 border-slate-800'
                    }`}
                  >
                    <div className="flex flex-wrap items-center gap-2">
                      {/* Accessible ON/OFF switch */}
                      <button
                        type="button"
                        role="switch"
                        aria-checked={sched.enabled}
                        aria-label={`${sched.name} を${sched.enabled ? 'OFF' : 'ON'}にする`}
                        data-testid={`workspace-schedule-toggle-${sched.id}`}
                        onClick={() => updateScheduleAt(sIdx, { enabled: !sched.enabled })}
                        className={`relative inline-flex h-5 w-9 shrink-0 cursor-pointer items-center rounded-full border transition-colors ${
                          sched.enabled
                            ? 'bg-emerald-500 border-emerald-400'
                            : 'bg-slate-800 border-slate-700'
                        }`}
                      >
                        <span
                          className={`inline-block h-3.5 w-3.5 transform rounded-full bg-white shadow transition-transform ${
                            sched.enabled ? 'translate-x-4' : 'translate-x-0.5'
                          }`}
                        />
                      </button>

                      <input
                        data-testid="schedule-name-input"
                        value={sched.name}
                        onChange={(e) => updateScheduleAt(sIdx, { name: e.target.value })}
                        placeholder="スケジュール名"
                        className="flex-1 min-w-[140px] bg-slate-900 border border-slate-700 rounded-lg px-2 py-1 text-xs text-white"
                      />

                      {sched.is_default && (
                        <span className="text-[10px] px-1.5 py-0.5 rounded bg-indigo-500/15 border border-indigo-500/35 text-indigo-300 shrink-0">
                          デフォルト
                        </span>
                      )}
                      <span className="text-[10px] px-1.5 py-0.5 rounded bg-slate-900 border border-slate-800 text-slate-400 shrink-0">
                        {scheduleCategoryLabel(sched.category)}
                      </span>

                      <span className="inline-flex items-center gap-1 text-[10px] font-mono text-slate-300 px-1.5 py-0.5 rounded bg-slate-900 border border-slate-800 shrink-0">
                        <Clock className="w-2.5 h-2.5 text-indigo-400" />
                        {describeCronExpression(sched.cron_expr)}
                      </span>

                      <button
                        type="button"
                        onClick={() =>
                          setExpandedScheduleId((prev) => (prev === sched.id ? null : sched.id))
                        }
                        className="inline-flex items-center gap-0.5 px-2 py-1 rounded bg-slate-900 hover:bg-slate-800 border border-slate-700 text-[11px] text-slate-300 shrink-0"
                      >
                        {isExpanded ? <ChevronDown className="w-3 h-3" /> : <ChevronRight className="w-3 h-3" />}
                        設定
                      </button>

                      <button
                        type="button"
                        onClick={() => removeScheduleAt(sIdx)}
                        className="p-1 rounded text-slate-400 hover:text-rose-400 hover:bg-rose-950/60 shrink-0"
                        title="このスケジュールを削除"
                      >
                        <Trash2 className="w-3.5 h-3.5" />
                      </button>
                    </div>

                    {sched.description && !isExpanded && (
                      <div className="text-[11px] text-slate-400 pl-11 truncate">{sched.description}</div>
                    )}

                    {isExpanded && (
                      <div className="space-y-2 pt-2 border-t border-slate-800/80">
                        <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
                          <div>
                            <label className="block text-[10px] text-slate-400 mb-0.5">
                              Cron 式 (分 時 日 月 曜日) *
                            </label>
                            <input
                              data-testid="schedule-cron-input"
                              value={sched.cron_expr}
                              onChange={(e) => updateScheduleAt(sIdx, { cron_expr: e.target.value })}
                              placeholder="0 9 * * *"
                              className={`w-full bg-slate-900 border rounded px-2 py-1 text-xs font-mono text-slate-100 ${
                                sErr.cron ? 'border-rose-500' : 'border-slate-700'
                              }`}
                            />
                            {sErr.cron && (
                              <div data-testid="schedule-cron-error" className="text-[10px] text-rose-400 mt-0.5">
                                {sErr.cron}
                              </div>
                            )}
                          </div>
                          <div>
                            <label className="block text-[10px] text-slate-400 mb-0.5">
                              プリセットから選択
                            </label>
                            <select
                              value={
                                SCHEDULE_CRON_PRESETS.some((p) => p.cron === sched.cron_expr.trim())
                                  ? sched.cron_expr.trim()
                                  : ''
                              }
                              onChange={(e) => {
                                if (e.target.value) {
                                  updateScheduleAt(sIdx, { cron_expr: e.target.value });
                                }
                              }}
                              className="w-full bg-slate-900 border border-slate-700 rounded px-2 py-1 text-xs text-slate-200"
                            >
                              <option value="">カスタム Cron</option>
                              {SCHEDULE_CRON_PRESETS.map((p) => (
                                <option key={p.cron} value={p.cron}>
                                  {p.label} ({p.cron})
                                </option>
                              ))}
                            </select>
                          </div>
                          <div>
                            <label className="block text-[10px] text-slate-400 mb-0.5">
                              タイムゾーン
                            </label>
                            <select
                              value={sched.timezone || DEFAULT_SCHEDULE_TIMEZONE}
                              onChange={(e) => updateScheduleAt(sIdx, { timezone: e.target.value })}
                              className="w-full bg-slate-900 border border-slate-700 rounded px-2 py-1 text-xs font-mono text-slate-200"
                            >
                              {SCHEDULE_TIMEZONE_OPTIONS.map((tz) => (
                                <option key={tz.id} value={tz.id}>
                                  {tz.label}
                                </option>
                              ))}
                            </select>
                          </div>
                        </div>

                        <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-5 gap-2">
                          <div>
                            <label className="block text-[10px] text-slate-400 mb-0.5">
                              実行単位
                            </label>
                            <select
                              value={sched.execution_mode || 'workspace'}
                              onChange={(e) => updateScheduleAt(sIdx, { execution_mode: e.target.value })}
                              className="w-full bg-slate-900 border border-slate-700 rounded px-2 py-1 text-xs text-slate-200"
                            >
                              <option value="workspace">Workspace全体 (1回)</option>
                              <option value="per_project">対象プロジェクト毎</option>
                            </select>
                          </div>
                          <div>
                            <label className="block text-[10px] text-slate-400 mb-0.5">
                              実行プロジェクト（任意）
                            </label>
                            <select
                              data-testid="schedule-project-select"
                              value={sched.project_id || ''}
                              onChange={(e) => {
                                const nextProjId = e.target.value;
                                const nextProj = nextProjId ? projectById.get(nextProjId) : undefined;
                                if (nextProj?.agent_id) {
                                  updateScheduleAt(sIdx, {
                                    project_id: nextProjId,
                                    agent_id: nextProj.agent_id,
                                  });
                                } else {
                                  updateScheduleAt(sIdx, { project_id: nextProjId });
                                }
                              }}
                              className="w-full bg-slate-900 border border-slate-700 rounded px-2 py-1 text-xs text-slate-200"
                            >
                              <option value="">Workspace 対象全体</option>
                              {scheduleProjectChoices.map((p) => {
                                const agName = p.agent_id ? agentNameById.get(p.agent_id) : '';
                                return (
                                  <option key={p.id} value={p.id}>
                                    {p.name}
                                    {agName ? ` (${agName})` : ''}
                                  </option>
                                );
                              })}
                            </select>
                          </div>
                          <div>
                            <label className="block text-[10px] text-slate-400 mb-0.5">
                              実行 Agent / マシン
                            </label>
                            <select
                              data-testid="schedule-agent-select"
                              value={sched.agent_id || ''}
                              onChange={(e) => updateScheduleAt(sIdx, { agent_id: e.target.value })}
                              className={`w-full bg-slate-900 border rounded px-2 py-1 text-xs text-slate-200 ${
                                sErr.agentMismatch ? 'border-rose-500' : 'border-slate-700'
                              }`}
                            >
                              <option value="">
                                {selectedSchedProj?.agent_id
                                  ? `Auto (${agentNameById.get(selectedSchedProj.agent_id) || 'プロジェクト担当'})`
                                  : sched.execution_mode === 'per_project'
                                    ? 'Auto（各プロジェクトの担当マシン）'
                                    : 'Auto（対象プロジェクトのオンラインマシン）'}
                              </option>
                              {agents
                                .filter((a) => a.status !== 'revoked')
                                .map((a) => {
                                  const matchCount = targetProjectCountByAgent.get(a.id) || 0;
                                  return (
                                    <option key={a.id} value={a.id}>
                                      {a.name}
                                      {!selectedSchedProj && targetProjects.length > 0
                                        ? matchCount > 0
                                          ? ` (${matchCount}件の対象)`
                                          : ' (対象なし)'
                                        : ''}
                                    </option>
                                  );
                                })}
                            </select>
                            {sErr.agentMismatch && (
                              <div data-testid="schedule-agent-error" className="text-[10px] text-rose-400 mt-0.5">
                                {sErr.agentMismatch}
                              </div>
                            )}
                          </div>
                          <div>
                            <label className="block text-[10px] text-slate-400 mb-0.5">
                              Harness / Provider
                            </label>
                            <select
                              data-testid="schedule-provider-select"
                              value={sched.provider || ''}
                              onChange={(e) => updateScheduleAt(sIdx, { provider: e.target.value })}
                              className="w-full bg-slate-900 border border-slate-700 rounded px-2 py-1 text-xs text-slate-200"
                            >
                              <option value="">自動 (プロジェクト既定)</option>
                              <option value="claude">claude</option>
                              <option value="codex">codex</option>
                              <option value="agy">agy (Antigravity)</option>
                              <option value="opencode">opencode</option>
                              <option value="copilot">copilot</option>
                              <option value="shell">shell</option>
                            </select>
                          </div>
                          <div>
                            <label className="block text-[10px] text-slate-400 mb-0.5">
                              Model（任意）
                            </label>
                            <ModelComboboxInput
                              inputTestId="schedule-model-input"
                              ariaLabel="スケジュール モデル入力"
                              provider={sched.provider || ''}
                              agentId={
                                sched.agent_id ||
                                selectedSchedProj?.agent_id ||
                                targetProjects.find((p) => p.agent_id)?.agent_id ||
                                agents.find((a) => a.status === 'online')?.id
                              }
                              value={sched.model || ''}
                              onChange={(nextModel) => updateScheduleAt(sIdx, { model: nextModel })}
                              placeholder="例: sonnet / gpt-5.3-codex"
                              className="w-full bg-slate-900 border border-slate-700 rounded px-2 py-1 text-xs font-mono text-slate-200 focus:outline-none focus:border-indigo-500"
                            />
                          </div>
                        </div>

                        <div>
                          <label className="block text-[10px] text-slate-400 mb-0.5">
                            説明（任意）
                          </label>
                          <input
                            value={sched.description || ''}
                            onChange={(e) => updateScheduleAt(sIdx, { description: e.target.value })}
                            placeholder="この定期タスクの目的"
                            className="w-full bg-slate-900 border border-slate-700 rounded px-2 py-1 text-xs text-slate-200"
                          />
                        </div>

                        <div>
                          <label className="block text-[10px] text-slate-400 mb-0.5">
                            実行プロンプト *（変数: {'{{workspace.name}}'}, {'{{workspace.id}}'}, {'{{project.name}}'}, {'{{project.repo_path}}'}, {'{{now}}'}）
                          </label>
                          <textarea
                            rows={3}
                            data-testid="schedule-prompt-input"
                            value={sched.prompt}
                            onChange={(e) => updateScheduleAt(sIdx, { prompt: e.target.value })}
                            className={`w-full bg-slate-900 border rounded px-2.5 py-1.5 text-xs text-slate-100 font-mono ${
                              sErr.prompt ? 'border-rose-500' : 'border-slate-700'
                            }`}
                          />
                          {sErr.prompt && (
                            <div className="text-[10px] text-rose-400 mt-0.5">{sErr.prompt}</div>
                          )}
                        </div>

                        <div className="flex flex-wrap items-center gap-3 text-[11px] text-slate-400">
                          <label className="inline-flex items-center gap-1 cursor-pointer">
                            <input
                              type="checkbox"
                              checked={Boolean(sched.create_worktree)}
                              onChange={(e) => updateScheduleAt(sIdx, { create_worktree: e.target.checked })}
                            />
                            隔離 Worktree を作成
                          </label>
                          <label className="inline-flex items-center gap-1 cursor-pointer">
                            <input
                              type="checkbox"
                              checked={Boolean(sched.require_permission)}
                              onChange={(e) =>
                                updateScheduleAt(sIdx, { require_permission: e.target.checked })
                              }
                            />
                            承認ゲート必須
                          </label>
                          <label className="inline-flex items-center gap-1 ml-auto">
                            <span>クールダウン(秒)</span>
                            <input
                              type="number"
                              min={0}
                              max={86400}
                              value={sched.cooldown_sec ?? 600}
                              onChange={(e) =>
                                updateScheduleAt(sIdx, {
                                  cooldown_sec: Math.max(0, parseInt(e.target.value || '0', 10) || 0),
                                })
                              }
                              className="w-16 bg-slate-900 border border-slate-700 rounded px-1.5 py-0.5 text-xs font-mono text-slate-200"
                            />
                          </label>
                        </div>
                      </div>
                    )}
                  </div>
                );
              })}
            </div>
          )}
        </div>

        {/* Default Sort, Parent grouping & Optional board-wide CEL filter */}
        <div className="space-y-2.5 pt-2 border-t border-slate-800">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <label className="flex items-center gap-2 text-xs text-slate-200 cursor-pointer">
              <input
                type="checkbox"
                data-testid="workspace-group-by-parent-checkbox"
                checked={groupByParent}
                onChange={(e) => setGroupByParent(e.target.checked)}
              />
              デフォルトで親Issue単位の集約表示を有効にする
            </label>
            <label className="inline-flex items-center gap-2 text-xs text-slate-300">
              <span>カラム内並び順</span>
              <select
                data-testid="workspace-default-sort-select"
                value={defaultSort || 'position'}
                onChange={(e) => setDefaultSort(e.target.value as KanbanSortMode)}
                className="bg-slate-950 border border-slate-700 rounded-lg px-2 py-1 text-xs text-slate-200"
              >
                <option value="position">手動順 (position)</option>
                <option value="priority">優先度順 (urgent → low)</option>
              </select>
            </label>
          </div>

          <div>
            <button
              type="button"
              data-testid="workspace-toggle-board-cel"
              onClick={() => setShowBoardCelAdvanced((v) => !v)}
              className="inline-flex items-center gap-1 text-[11px] text-slate-400 hover:text-indigo-300"
            >
              {showBoardCelAdvanced ? <ChevronDown className="w-3 h-3" /> : <ChevronRight className="w-3 h-3" />}
              ボード全体の共通 CEL フィルタを設定（任意）
            </button>

            {showBoardCelAdvanced && (
              <div className="mt-2 space-y-1.5">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-[11px] text-slate-400">全カラムに共通で適用されるフィルタ</span>
                  <button
                    type="button"
                    onClick={() => setShowBoardCelHelper((v) => !v)}
                    className="inline-flex items-center gap-1 text-[11px] text-indigo-300 hover:text-indigo-200"
                  >
                    <Sparkles className="w-3 h-3" />
                    {showBoardCelHelper ? 'CEL自動生成を閉じる' : 'CEL自動生成を使う'}
                  </button>
                </div>
                <input
                  data-testid="workspace-cel-input"
                  value={filterCEL}
                  onChange={(e) => setFilterCEL(e.target.value)}
                  placeholder='例: !("wontfix" in labels)'
                  className={`w-full bg-slate-950 border rounded-lg px-3 py-2 text-xs font-mono text-slate-100 ${
                    compiledBoardCEL.error ? 'border-rose-500' : 'border-slate-700'
                  }`}
                />
                {compiledBoardCEL.error && (
                  <div className="text-[11px] text-rose-400">{compiledBoardCEL.error}</div>
                )}
                {showBoardCelHelper && (
                  <KanbanCelBuilder tasks={previewTasks} value={filterCEL} onChange={setFilterCEL} compact />
                )}
              </div>
            )}
          </div>
        </div>
            </div>
          )}
        </div>

        <div className="flex items-center justify-between pt-3 border-t border-slate-800">
          {workspace && onDelete ? (
            <button
              type="button"
              data-testid="workspace-delete-btn"
              disabled={busy}
              onClick={() => onDelete(workspace.id)}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-rose-950/70 hover:bg-rose-900 text-rose-300 text-xs font-medium border border-rose-800/50"
            >
              <Trash2 className="w-3.5 h-3.5" /> Workspace 削除
            </button>
          ) : (
            <div />
          )}
          <div className="flex items-center gap-2">
            <button type="button" onClick={onClose} className="px-3 py-1.5 text-xs text-slate-400">
              キャンセル
            </button>
            <button
              type="submit"
              data-testid="workspace-save-btn"
              disabled={
                busy ||
                Boolean(compiledBoardCEL.error) ||
                Boolean(compiledProject.error) ||
                hasColumnCELError ||
                hasColumnIdError ||
                hasScheduleError ||
                columns.length === 0 ||
                !name.trim()
              }
              className="px-4 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 disabled:opacity-50 text-white text-xs font-medium"
            >
              {workspace ? '変更を保存' : 'Workspace を作成'}
            </button>
          </div>
        </div>
      </form>
    </div>
  );
}
