import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowDown,
  ArrowUp,
  BookOpen,
  Check,
  ChevronDown,
  ChevronRight,
  ExternalLink,
  FolderKanban,
  GitBranch,
  Plus,
  RefreshCw,
  RotateCcw,
  Sparkles,
  Trash2,
  Wand2,
  X,
} from 'lucide-react';
import {
  Agent,
  CELGenerateResponse,
  KanbanColumnConfig,
  KanbanWorkspace,
  Project,
  ProjectRemoteInfo,
  ResolveProjectRemotesResponse,
  Task,
  TaskStatus,
  apiFetch,
} from '../api/client';
import {
  buildProjectCELFromSelections,
  compileProjectCEL,
  compileTaskCEL,
  evalCompiledProjectCEL,
  extractGitHubRepoFromURL,
  extractRemoteDisplay,
  isTaskStatus,
  suggestProjectCELPresets,
} from '../utils/cel';
import { KanbanCelBuilder } from './KanbanCelBuilder';

export const CEL_DOCS_URL = '/docs/cel.html';

export interface ResolvedKanbanColumn {
  id: string;
  label: string;
  cel: string;
  accent: string;
  hidden: boolean;
}

export const DEFAULT_KANBAN_COLUMNS: { id: TaskStatus; label: string; cel: string; accent: string }[] = [
  { id: 'backlog', label: 'Backlog', cel: 'status == "backlog"', accent: 'border-slate-700' },
  { id: 'todo', label: 'Todo', cel: 'status == "todo"', accent: 'border-sky-500/40' },
  { id: 'in_progress', label: 'In Progress', cel: 'status == "in_progress"', accent: 'border-indigo-500/60' },
  { id: 'in_review', label: 'In Review', cel: 'status == "in_review"', accent: 'border-amber-500/60' },
  { id: 'done', label: 'Done', cel: 'status == "done"', accent: 'border-emerald-500/60' },
];

const CUSTOM_COLUMN_ACCENTS = [
  'border-cyan-500/50',
  'border-violet-500/50',
  'border-rose-500/50',
  'border-teal-500/50',
  'border-orange-500/50',
];

export function defaultColumnCEL(colId: string): string {
  const def = DEFAULT_KANBAN_COLUMNS.find((c) => c.id === colId);
  if (def) return def.cel;
  if (isTaskStatus(colId)) return `status == "${colId}"`;
  return '';
}

export function resolveWorkspaceColumns(configured?: KanbanColumnConfig[]): ResolvedKanbanColumn[] {
  const defaultMap = new Map(DEFAULT_KANBAN_COLUMNS.map((c) => [c.id as string, c]));
  if (!configured || configured.length === 0) {
    return DEFAULT_KANBAN_COLUMNS.map((c) => ({ ...c, hidden: false }));
  }
  const result: ResolvedKanbanColumn[] = [];
  const seen = new Set<string>();
  let customIdx = 0;
  for (const col of configured) {
    const id = (col.id || '').trim();
    if (!id || seen.has(id)) continue;
    seen.add(id);
    const def = defaultMap.get(id);
    const accent = def?.accent || CUSTOM_COLUMN_ACCENTS[customIdx++ % CUSTOM_COLUMN_ACCENTS.length];
    const cel =
      typeof col.cel === 'string'
        ? col.cel.trim()
        : def
        ? def.cel
        : isTaskStatus(id)
        ? `status == "${id}"`
        : '';
    result.push({
      id,
      label: col.label?.trim() || def?.label || id,
      cel,
      accent,
      hidden: Boolean(col.hidden),
    });
  }
  if (result.length === 0) {
    return DEFAULT_KANBAN_COLUMNS.map((c) => ({ ...c, hidden: false }));
  }
  return result;
}

function makeDefaultEditableColumns(): KanbanColumnConfig[] {
  return DEFAULT_KANBAN_COLUMNS.map((c) => ({
    id: c.id,
    label: c.label,
    cel: c.cel,
    hidden: false,
  }));
}

function generateCustomColumnId(existing: KanbanColumnConfig[]): string {
  const used = new Set(existing.map((c) => c.id));
  for (let i = 1; i <= 999; i++) {
    const candidate = `custom_${i}`;
    if (!used.has(candidate)) return candidate;
  }
  return `custom_${Date.now()}`;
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
    columns: KanbanColumnConfig[];
  }) => Promise<void>;
  onDelete?: (id: string) => Promise<void>;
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
  busy = false,
  onClose,
  onSave,
  onDelete,
}: Props) {
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [selectedProjectIds, setSelectedProjectIds] = useState<string[]>([]);
  const [projectCEL, setProjectCEL] = useState('');
  const [showProjectCelAdvanced, setShowProjectCelAdvanced] = useState(false);
  const [filterCEL, setFilterCEL] = useState('');
  const [showBoardCelAdvanced, setShowBoardCelAdvanced] = useState(false);
  const [showBoardCelHelper, setShowBoardCelHelper] = useState(false);
  const [groupByParent, setGroupByParent] = useState(false);
  const [columns, setColumns] = useState<KanbanColumnConfig[]>([]);
  const [activeColHelperId, setActiveColHelperId] = useState<string | null>(null);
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
      setColumns(
        resolveWorkspaceColumns(workspace.columns).map((c) => ({
          id: c.id,
          label: c.label,
          cel: c.cel,
          hidden: c.hidden,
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
      setColumns(makeDefaultEditableColumns());
    }
    setActiveColHelperId(null);
    setShowBoardCelHelper(false);
    setProjectPrompt('');
    setProjectCelNotice('');
  }, [open, workspace, initialProjectCEL, initialFilterCEL, initialGroupByParent]);

  const compiledProject = useMemo(() => compileProjectCEL(projectCEL), [projectCEL]);
  const compiledBoardCEL = useMemo(() => compileTaskCEL(filterCEL), [filterCEL]);
  const compiledColumnCELs = useMemo(
    () => columns.map((col) => compileTaskCEL(col.cel || '')),
    [columns]
  );
  const hasColumnCELError = useMemo(
    () => compiledColumnCELs.some((c) => Boolean(c.error)),
    [compiledColumnCELs]
  );

  const agentNameById = useMemo(() => {
    const map = new Map<string, string>();
    for (const a of agents) map.set(a.id, a.name);
    return map;
  }, [agents]);

  const targetProjects = useMemo(() => {
    const selectedSet = selectedProjectIds.length > 0 ? new Set(selectedProjectIds) : null;
    let scoped = selectedSet ? projects.filter((p) => selectedSet.has(p.id)) : projects;
    if (projectCEL.trim()) {
      if (compiledProject.error) return [];
      scoped = scoped.filter((p) =>
        evalCompiledProjectCEL(compiledProject, p, agentNameById.get(p.agent_id || '') || '')
      );
    }
    return scoped;
  }, [projects, selectedProjectIds, projectCEL, compiledProject, agentNameById]);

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

  if (!open) return null;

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
    if (activeColHelperId === target?.id) {
      setActiveColHelperId(null);
    }
  };

  const addCustomCol = () => {
    const id = generateCustomColumnId(columns);
    setColumns((prev) => [
      ...prev,
      {
        id,
        label: `Column ${prev.length + 1}`,
        cel: '',
        hidden: false,
      },
    ]);
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!name.trim() || compiledBoardCEL.error || compiledProject.error || hasColumnCELError || columns.length === 0) {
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
      columns: columns.map((c) => ({
        id: c.id,
        label: c.label.trim() || c.id,
        cel: (c.cel || '').trim(),
        hidden: Boolean(c.hidden),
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
        className="w-full max-w-2xl max-h-[92dvh] overflow-y-auto bg-slate-900 border border-slate-700 rounded-xl p-4 sm:p-5 space-y-4"
      >
        <div className="flex items-center justify-between gap-2">
          <h3 className="text-base font-semibold text-white">
            {workspace ? 'Kanban Workspace を編集' : '新規 Kanban Workspace を作成'}
          </h3>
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
              placeholder="例: vibe-agent / Frontend Services"
              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-sm text-white"
            />
          </div>
          <div>
            <label className="block text-xs text-slate-400 mb-1">説明（任意）</label>
            <input
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              placeholder="このボードの用途..."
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
            <div className="flex items-center gap-2 text-[11px]">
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
                    onClick={() => setSelectedProjectIds(projects.map((p) => p.id))}
                    className="text-indigo-300 hover:text-indigo-200"
                  >
                    すべて選択
                  </button>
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

          <div
            data-testid="workspace-project-list"
            className="grid grid-cols-1 sm:grid-cols-2 gap-1.5 max-h-44 overflow-y-auto pr-0.5"
          >
            {projects.length === 0 ? (
              <span className="text-xs text-slate-500">プロジェクトがありません</span>
            ) : (
              projects.map((p) => {
                const checked = selectedProjectIds.includes(p.id);
                const fetched = remoteMap[p.id];
                const remoteLabel =
                  fetched?.github_repo ||
                  extractGitHubRepoFromURL(fetched?.repo_url || p.repo_url) ||
                  extractRemoteDisplay(fetched?.repo_url || p.repo_url);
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
                      <div className="text-xs font-medium truncate">{p.name}</div>
                      {remoteLabel && (
                        <div className="text-[10px] font-mono text-slate-400 truncate">{remoteLabel}</div>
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

        {/* Column customization with per-column CEL, delete & add */}
        <div className="space-y-2.5 pt-2 border-t border-slate-800">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-xs font-medium text-slate-200">
                カラム設定（名前・CEL条件・表示順）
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
            <div className="flex items-center gap-2">
              <button
                type="button"
                data-testid="workspace-add-col-btn"
                onClick={addCustomCol}
                className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-indigo-600/20 hover:bg-indigo-600/30 border border-indigo-500/40 text-[11px] text-indigo-200"
              >
                <Plus className="w-3 h-3" /> カラム追加
              </button>
              <button
                type="button"
                data-testid="workspace-reset-cols-btn"
                onClick={() => {
                  setColumns(makeDefaultEditableColumns());
                  setActiveColHelperId(null);
                }}
                className="inline-flex items-center gap-1 text-[11px] text-slate-400 hover:text-slate-200"
              >
                <RotateCcw className="w-3 h-3" /> デフォルトに戻す
              </button>
            </div>
          </div>

          <div className="space-y-2">
            {columns.map((col, idx) => {
              const compiledCol = compiledColumnCELs[idx];
              const helperOpen = activeColHelperId === col.id;
              return (
                <div
                  key={col.id}
                  data-testid={`workspace-col-row-${col.id}`}
                  className="p-2.5 rounded-xl bg-slate-950/75 border border-slate-800 space-y-2"
                >
                  {/* Column header controls */}
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-[10px] font-mono px-1.5 py-0.5 rounded bg-slate-900 border border-slate-800 text-slate-400 shrink-0">
                      {col.id}
                    </span>
                    <input
                      data-testid={`workspace-col-label-${col.id}`}
                      value={col.label}
                      onChange={(e) =>
                        setColumns((prev) =>
                          prev.map((c, i) => (i === idx ? { ...c, label: e.target.value } : c))
                        )
                      }
                      placeholder="カラム名"
                      className="flex-1 min-w-[120px] bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1 text-xs text-slate-100"
                    />
                    <label className="inline-flex items-center gap-1 text-[11px] text-slate-400 shrink-0 cursor-pointer">
                      <input
                        type="checkbox"
                        data-testid={`workspace-col-hidden-${col.id}`}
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
                        data-testid={`workspace-col-delete-${col.id}`}
                        disabled={columns.length <= 1}
                        onClick={() => deleteCol(idx)}
                        className="p-1 rounded hover:bg-rose-950/70 disabled:opacity-30 text-slate-400 hover:text-rose-400"
                        title={columns.length <= 1 ? '最後の1カラムは削除できません' : 'このカラムを削除'}
                      >
                        <Trash2 className="w-3.5 h-3.5" />
                      </button>
                    </div>
                  </div>

                  {/* Per-column CEL input */}
                  <div className="space-y-1">
                    <div className="flex items-center justify-between gap-2">
                      <label
                        htmlFor={`workspace-col-cel-input-${col.id}`}
                        className="text-[11px] text-slate-400 font-mono"
                      >
                        CEL 条件
                      </label>
                      <button
                        type="button"
                        data-testid={`workspace-col-cel-helper-toggle-${col.id}`}
                        onClick={() => setActiveColHelperId((prev) => (prev === col.id ? null : col.id))}
                        className="inline-flex items-center gap-1 text-[11px] text-indigo-300 hover:text-indigo-200"
                      >
                        <Sparkles className="w-3 h-3" />
                        {helperOpen ? 'CEL自動生成を閉じる' : 'CEL自動生成'}
                      </button>
                    </div>
                    <input
                      id={`workspace-col-cel-input-${col.id}`}
                      data-testid={`workspace-col-cel-${col.id}`}
                      value={col.cel || ''}
                      onChange={(e) =>
                        setColumns((prev) =>
                          prev.map((c, i) => (i === idx ? { ...c, cel: e.target.value } : c))
                        )
                      }
                      placeholder='例: status == "todo" && "bug" in labels'
                      className={`w-full bg-slate-900 border rounded-lg px-2.5 py-1.5 text-xs font-mono text-slate-100 ${
                        compiledCol?.error ? 'border-rose-500' : 'border-slate-700 focus:border-indigo-500'
                      }`}
                    />
                    {compiledCol?.error && (
                      <div
                        data-testid={`workspace-col-cel-error-${col.id}`}
                        className="text-[11px] text-rose-400 font-mono"
                      >
                        {compiledCol.error}
                      </div>
                    )}
                    {helperOpen && (
                      <div className="pt-1">
                        <KanbanCelBuilder
                          tasks={tasks}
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
                </div>
              );
            })}
          </div>
        </div>

        {/* Parent grouping & Optional board-wide CEL filter */}
        <div className="space-y-2.5 pt-2 border-t border-slate-800">
          <label className="flex items-center gap-2 text-xs text-slate-200 cursor-pointer">
            <input
              type="checkbox"
              data-testid="workspace-group-by-parent-checkbox"
              checked={groupByParent}
              onChange={(e) => setGroupByParent(e.target.checked)}
            />
            デフォルトで親Issue単位の集約表示を有効にする
          </label>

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
                  <KanbanCelBuilder tasks={tasks} value={filterCEL} onChange={setFilterCEL} compact />
                )}
              </div>
            )}
          </div>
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
