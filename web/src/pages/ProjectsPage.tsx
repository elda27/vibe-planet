import { useEffect, useMemo, useState } from 'react';
import {
  AlertCircle,
  AlertTriangle,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Copy,
  Cpu,
  Download,
  ExternalLink,
  Filter,
  FolderGit2,
  FolderKanban,
  FolderPlus,
  GitBranch,
  Globe,
  Loader2,
  MessageSquare,
  Pencil,
  RefreshCw,
  Search,
  Terminal,
  Trash2,
  Wrench,
  X,
} from 'lucide-react';
import {
  Agent,
  AgentSession,
  KanbanWorkspace,
  Project,
  ResolveProjectRemotesResponse,
  Task,
  Workspace,
  apiFetch,
} from '../api/client';
import { ImportProjectsModal } from '../components/ImportProjectsModal';
import { ProjectFormModal } from '../components/ProjectFormModal';
import {
  compileProjectCEL,
  evalCompiledProjectCEL,
  resolveWorkspaceProjects,
  suggestProjectCELPresets,
} from '../utils/cel';
import {
  PROJECT_IMPORT_SOURCES,
  PROJECT_IMPORT_SOURCE_BADGE,
  PROJECT_PROVIDERS,
  PROJECT_PROVIDER_BADGE,
  ProjectSortMode,
  filterAndSortProjects,
  formatRepoURLDisplay,
  isKanbanWorkspaceCompatibleWithAgent,
  parseImportSources,
  resolveShellAgentForProject,
  safeExternalRepoURL,
} from '../utils/projects';

interface Props {
  projects: Project[];
  lastUsedAtById?: Map<string, number>;
  agents: Agent[];
  tasks: Task[];
  workspaces: Workspace[];
  kanbanWorkspaces?: KanbanWorkspace[];
  sessions: AgentSession[];
  initialSearchRequest?: { query: string; nonce: number } | null;
  onConsumeInitialSearch?: () => void;
  onRefresh: () => void;
  onOpenChat: (project: Project) => void;
  onOpenShell: (project: Project, agent: Agent) => void;
  onOpenKanban: (project?: Project) => void;
}

export function ProjectsPage({
  projects,
  lastUsedAtById,
  agents,
  tasks,
  workspaces,
  kanbanWorkspaces = [],
  sessions,
  initialSearchRequest,
  onConsumeInitialSearch,
  onRefresh,
  onOpenChat,
  onOpenShell,
  onOpenKanban,
}: Props) {
  const [searchQuery, setSearchQuery] = useState('');
  const [agentFilter, setAgentFilter] = useState('');
  const [providerFilter, setProviderFilter] = useState('');
  const [sourceFilter, setSourceFilter] = useState('');
  const [workspaceFilter, setWorkspaceFilter] = useState('');
  const [hasRemoteOnly, setHasRemoteOnly] = useState(false);
  const [hasTasksOnly, setHasTasksOnly] = useState(false);
  const [hasWorktreesOnly, setHasWorktreesOnly] = useState(false);
  const [hasSetupScriptOnly, setHasSetupScriptOnly] = useState(false);
  const [showProjectCel, setShowProjectCel] = useState(false);
  const [projectCEL, setProjectCEL] = useState('');
  const [sortMode, setSortMode] = useState<ProjectSortMode>('recent');

  const [formOpen, setFormOpen] = useState(false);
  const [editingProject, setEditingProject] = useState<Project | null>(null);
  const [importOpen, setImportOpen] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState<Project | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [syncingRemotes, setSyncingRemotes] = useState(false);

  const [expandedScripts, setExpandedScripts] = useState<Record<string, boolean>>({});
  const [copiedPathId, setCopiedPathId] = useState<string | null>(null);
  const [notice, setNotice] = useState<{ kind: 'success' | 'error' | 'info'; text: string } | null>(null);

  const agentMap = useMemo(() => new Map(agents.map((a) => [a.id, a])), [agents]);
  const agentNameById = useMemo(() => new Map(agents.map((a) => [a.id, a.name])), [agents]);
  const firstOnlineAgent = useMemo(() => agents.find((a) => a.status === 'online') || null, [agents]);

  useEffect(() => {
    if (!initialSearchRequest) return;
    setSearchQuery(initialSearchRequest.query);
    setAgentFilter('');
    setProviderFilter('');
    setSourceFilter('');
    setWorkspaceFilter('');
    setHasRemoteOnly(false);
    setHasTasksOnly(false);
    setHasWorktreesOnly(false);
    setHasSetupScriptOnly(false);
    setProjectCEL('');
    onConsumeInitialSearch?.();
  }, [initialSearchRequest, onConsumeInitialSearch]);

  const taskCounts = useMemo(() => {
    const map = new Map<string, number>();
    for (const t of tasks) {
      map.set(t.project_id, (map.get(t.project_id) || 0) + 1);
    }
    return map;
  }, [tasks]);

  const workspaceCounts = useMemo(() => {
    const map = new Map<string, number>();
    for (const w of workspaces) {
      map.set(w.project_id, (map.get(w.project_id) || 0) + 1);
    }
    return map;
  }, [workspaces]);

  const sessionCounts = useMemo(() => {
    const wsProject = new Map(workspaces.map((w) => [w.id, w.project_id]));
    const taskProject = new Map(tasks.map((t) => [t.id, t.project_id]));
    const map = new Map<string, number>();
    for (const s of sessions) {
      let pid = (s.workspace_id && wsProject.get(s.workspace_id)) || (s.task_id && taskProject.get(s.task_id)) || '';
      if (!pid && s.work_dir) {
        const cleanDir = s.work_dir.replace(/\/+$/, '');
        const matched = projects.find(
          (p) =>
            p.repo_path &&
            (!p.agent_id || p.agent_id === s.agent_id) &&
            (cleanDir === p.repo_path.replace(/\/+$/, '') ||
              cleanDir.startsWith(`${p.repo_path.replace(/\/+$/, '')}/`))
        );
        if (matched) pid = matched.id;
      }
      if (pid) {
        map.set(pid, (map.get(pid) || 0) + 1);
      }
    }
    return map;
  }, [sessions, workspaces, tasks, projects]);

  const visibleKanbanWorkspaces = useMemo(() => {
    if (!agentFilter) return kanbanWorkspaces;
    return kanbanWorkspaces.filter((kw) =>
      isKanbanWorkspaceCompatibleWithAgent(resolveWorkspaceProjects(kw, projects, agents), agentFilter, {
        strictAgentMatch: true,
      })
    );
  }, [kanbanWorkspaces, projects, agents, agentFilter]);

  const workspaceAllowedProjectIds = useMemo(() => {
    if (!workspaceFilter) return null;
    const kw = visibleKanbanWorkspaces.find((w) => w.id === workspaceFilter);
    if (!kw) return null;
    return new Set(resolveWorkspaceProjects(kw, projects, agents).map((p) => p.id));
  }, [workspaceFilter, visibleKanbanWorkspaces, projects, agents]);

  const compiledProjectCEL = useMemo(() => compileProjectCEL(projectCEL), [projectCEL]);
  const projectCelPresets = useMemo(() => suggestProjectCELPresets(projects), [projects]);

  const filteredProjects = useMemo(() => {
    const base = filterAndSortProjects(projects, {
      query: searchQuery,
      agentFilter,
      providerFilter,
      sourceFilter,
      hasRemoteOnly,
      hasTasksOnly,
      hasWorktreesOnly,
      hasSetupScriptOnly,
      allowedProjectIds: workspaceAllowedProjectIds,
      agentNameById,
      taskCounts,
      workspaceCounts,
      sort: sortMode,
      lastUsedAtById,
    });
    if (!projectCEL.trim()) return base;
    if (compiledProjectCEL.error) return [];
    return base.filter((p) =>
      evalCompiledProjectCEL(compiledProjectCEL, p, p.agent_id ? agentNameById.get(p.agent_id) || '' : '')
    );
  }, [
    projects,
    lastUsedAtById,
    searchQuery,
    agentFilter,
    providerFilter,
    sourceFilter,
    hasRemoteOnly,
    hasTasksOnly,
    hasWorktreesOnly,
    hasSetupScriptOnly,
    workspaceAllowedProjectIds,
    agentNameById,
    taskCounts,
    workspaceCounts,
    sortMode,
    projectCEL,
    compiledProjectCEL,
  ]);

  const hasActiveFilters = Boolean(
    searchQuery.trim() ||
      agentFilter ||
      providerFilter ||
      sourceFilter ||
      workspaceFilter ||
      hasRemoteOnly ||
      hasTasksOnly ||
      hasWorktreesOnly ||
      hasSetupScriptOnly ||
      projectCEL.trim()
  );

  const resetAllFilters = () => {
    setSearchQuery('');
    setAgentFilter('');
    setProviderFilter('');
    setSourceFilter('');
    setWorkspaceFilter('');
    setHasRemoteOnly(false);
    setHasTasksOnly(false);
    setHasWorktreesOnly(false);
    setHasSetupScriptOnly(false);
    setProjectCEL('');
  };

  const resolveShellAgent = (p: Project): Agent | null => resolveShellAgentForProject(p, agents);

  const handleCopyPath = async (p: Project) => {
    if (!p.repo_path) return;
    try {
      await navigator.clipboard.writeText(p.repo_path);
      setCopiedPathId(p.id);
      window.setTimeout(() => setCopiedPathId((prev) => (prev === p.id ? null : prev)), 1800);
    } catch {
      setNotice({ kind: 'error', text: `パスをコピーできませんでした: ${p.repo_path}` });
    }
  };

  const handleSyncRemotes = async () => {
    if (projects.length === 0) return;
    setSyncingRemotes(true);
    setNotice(null);
    try {
      const res = await apiFetch<ResolveProjectRemotesResponse>('/api/v1/projects/remotes', {
        method: 'POST',
        body: JSON.stringify({ refresh: true }),
      });
      const resolvedCount = Object.values(res.remotes || {}).filter((r) => r.source === 'git_remote').length;
      setNotice({
        kind: 'success',
        text:
          resolvedCount > 0
            ? `${resolvedCount} 件のプロジェクトで Git Remote 情報を同期しました`
            : 'Git Remote 情報を確認しました（更新対象はありませんでした）',
      });
      onRefresh();
    } catch (err: any) {
      setNotice({ kind: 'error', text: err?.message || 'Git Remote の同期に失敗しました' });
    } finally {
      setSyncingRemotes(false);
    }
  };

  const handleConfirmDelete = async () => {
    if (!deleteTarget) return;
    setDeleting(true);
    setNotice(null);
    try {
      await apiFetch(`/api/v1/projects/${encodeURIComponent(deleteTarget.id)}`, { method: 'DELETE' });
      const deletedName = deleteTarget.name;
      setDeleteTarget(null);
      setNotice({ kind: 'success', text: `プロジェクト「${deletedName}」を削除しました` });
      onRefresh();
    } catch (err: any) {
      setNotice({ kind: 'error', text: err?.message || 'プロジェクトの削除に失敗しました' });
    } finally {
      setDeleting(false);
    }
  };

  const openCreateModal = () => {
    setEditingProject(null);
    setFormOpen(true);
  };

  const openEditModal = (project: Project) => {
    setEditingProject(project);
    setFormOpen(true);
  };

  const deleteTaskCount = deleteTarget ? taskCounts.get(deleteTarget.id) || 0 : 0;
  const deleteWorkspaceCount = deleteTarget ? workspaceCounts.get(deleteTarget.id) || 0 : 0;

  return (
    <div data-testid="projects-page" className="space-y-4">
      {/* Header */}
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <div className="flex items-center gap-2">
            <h1 className="text-lg font-semibold text-white flex items-center gap-2">
              <FolderGit2 className="w-5 h-5 text-indigo-400" />
              Projects
            </h1>
            <span
              data-testid="projects-count-badge"
              className="px-2 py-0.5 rounded-full bg-slate-900 border border-slate-800 text-xs font-mono text-slate-300"
            >
              {hasActiveFilters ? `${filteredProjects.length} / ${projects.length}` : projects.length}
            </span>
          </div>
          <p className="text-xs text-slate-400 mt-1">
            エージェント上のリポジトリ・デフォルトブランチ・プロバイダ・Worktree 初期化スクリプトを一元管理します。
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            data-testid="projects-import-btn"
            onClick={() => setImportOpen(true)}
            className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-slate-900 hover:bg-slate-800 border border-slate-700 text-xs text-slate-200 transition"
          >
            <Download className="w-3.5 h-3.5 text-emerald-400" />
            Import
          </button>
          <button
            type="button"
            data-testid="projects-sync-remotes-btn"
            disabled={syncingRemotes || projects.length === 0}
            onClick={handleSyncRemotes}
            className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-slate-900 hover:bg-slate-800 disabled:opacity-50 border border-slate-700 text-xs text-slate-200 transition"
            title="オンラインのエージェントから各プロジェクトの git remote URL / デフォルトブランチを再取得"
          >
            <RefreshCw className={`w-3.5 h-3.5 text-sky-400 ${syncingRemotes ? 'animate-spin' : ''}`} />
            Git Remote同期
          </button>
          <button
            type="button"
            data-testid="projects-new-btn"
            onClick={openCreateModal}
            className="inline-flex items-center gap-1.5 px-3.5 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium transition"
          >
            <FolderPlus className="w-3.5 h-3.5" />
            New Project
          </button>
        </div>
      </div>

      {/* Notice Banner */}
      {notice && (
        <div
          className={`flex items-center justify-between gap-2 px-3.5 py-2.5 rounded-xl border text-xs ${
            notice.kind === 'error'
              ? 'bg-rose-500/10 border-rose-500/30 text-rose-200'
              : notice.kind === 'success'
                ? 'bg-emerald-500/10 border-emerald-500/30 text-emerald-200'
                : 'bg-indigo-500/10 border-indigo-500/30 text-indigo-200'
          }`}
        >
          <div className="flex items-center gap-2 min-w-0">
            {notice.kind === 'error' ? (
              <AlertCircle className="w-4 h-4 shrink-0" />
            ) : (
              <CheckCircle2 className="w-4 h-4 shrink-0" />
            )}
            <span className="truncate">{notice.text}</span>
          </div>
          <button
            type="button"
            onClick={() => setNotice(null)}
            className="p-0.5 rounded hover:bg-white/10 transition shrink-0"
            aria-label="Dismiss notice"
          >
            <X className="w-3.5 h-3.5" />
          </button>
        </div>
      )}

      {/* Search & Filter Bar */}
      {projects.length > 0 && (
        <div className="space-y-2.5 p-3 rounded-xl bg-slate-900/60 border border-slate-800/90">
          <div className="flex flex-wrap items-center gap-2">
            <div className="relative flex-1 min-w-[220px]">
              <Search className="w-3.5 h-3.5 text-slate-500 absolute left-3 top-1/2 -translate-y-1/2 pointer-events-none" />
              <input
                data-testid="projects-search-input"
                value={searchQuery}
                onChange={(e) => setSearchQuery(e.target.value)}
                placeholder="名前・パス・リポジトリURL・エージェント・説明で絞り込み..."
                className="w-full bg-slate-950 border border-slate-700 rounded-lg pl-8 pr-8 py-1.5 text-xs text-slate-100 placeholder:text-slate-500 focus:outline-none focus:border-indigo-500"
              />
              {searchQuery && (
                <button
                  type="button"
                  data-testid="projects-search-clear"
                  onClick={() => setSearchQuery('')}
                  aria-label="検索をクリア"
                  className="absolute right-2 top-1/2 -translate-y-1/2 text-slate-400 hover:text-white p-0.5"
                >
                  <X className="w-3.5 h-3.5" />
                </button>
              )}
            </div>

            <select
              data-testid="projects-agent-filter"
              aria-label="Filter by Agent"
              value={agentFilter}
              onChange={(e) => {
                const nextAgent = e.target.value;
                setAgentFilter(nextAgent);
                if (workspaceFilter && nextAgent) {
                  const kw = kanbanWorkspaces.find((w) => w.id === workspaceFilter);
                  if (
                    kw &&
                    !isKanbanWorkspaceCompatibleWithAgent(
                      resolveWorkspaceProjects(kw, projects, agents),
                      nextAgent,
                      { strictAgentMatch: true }
                    )
                  ) {
                    setWorkspaceFilter('');
                  }
                }
              }}
              className="bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs text-slate-200"
            >
              <option value="">All Agents</option>
              <option value="__unassigned__">Auto online (未割当)</option>
              {agents
                .filter((a) => a.status !== 'revoked')
                .map((a) => (
                  <option key={a.id} value={a.id}>
                    {a.name} ({a.status})
                  </option>
                ))}
            </select>

            <select
              data-testid="projects-provider-filter"
              aria-label="Filter by Provider"
              value={providerFilter}
              onChange={(e) => setProviderFilter(e.target.value)}
              className="bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs text-slate-200"
            >
              <option value="">All Providers</option>
              {PROJECT_PROVIDERS.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.label}
                </option>
              ))}
            </select>

            <select
              data-testid="projects-source-filter"
              aria-label="Filter by Import Source"
              value={sourceFilter}
              onChange={(e) => setSourceFilter(e.target.value)}
              className="bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs text-slate-200"
            >
              <option value="">All Sources</option>
              {PROJECT_IMPORT_SOURCES.map((src) => (
                <option key={src.id} value={src.id}>
                  {src.label}
                </option>
              ))}
            </select>

            {kanbanWorkspaces.length > 0 && (
              <select
                data-testid="projects-workspace-filter"
                aria-label="Filter by Workspace"
                value={workspaceFilter}
                onChange={(e) => setWorkspaceFilter(e.target.value)}
                className="bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs text-slate-200"
              >
                <option value="">All Workspaces</option>
                {visibleKanbanWorkspaces.map((kw) => (
                  <option key={kw.id} value={kw.id}>
                    Workspace: {kw.name}
                  </option>
                ))}
              </select>
            )}

            <select
              data-testid="projects-sort-select"
              aria-label="Sort Projects"
              value={sortMode}
              onChange={(e) => setSortMode(e.target.value as ProjectSortMode)}
              className="bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs text-slate-200"
            >
              <option value="recent">Sort: 使用履歴順</option>
              <option value="updated">Sort: Updated</option>
              <option value="name">Sort: Name (A-Z)</option>
              <option value="tasks">Sort: Tasks</option>
            </select>

            {hasActiveFilters && (
              <button
                type="button"
                data-testid="projects-clear-filters"
                onClick={resetAllFilters}
                className="px-2.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-300 transition"
              >
                クリア
              </button>
            )}
          </div>

          {/* Quick Toggle Chips & Optional Project CEL */}
          <div className="flex flex-wrap items-center justify-between gap-2 pt-2 border-t border-slate-800/80">
            <div className="flex flex-wrap items-center gap-1.5">
              <button
                type="button"
                data-testid="projects-filter-has-remote"
                aria-pressed={hasRemoteOnly}
                onClick={() => setHasRemoteOnly((v) => !v)}
                className={`inline-flex items-center gap-1 px-2.5 py-1 rounded-full text-[11px] border transition ${
                  hasRemoteOnly
                    ? 'bg-sky-500/20 border-sky-500/60 text-sky-200 font-medium'
                    : 'bg-slate-950/70 border-slate-800 text-slate-400 hover:text-slate-200 hover:border-slate-700'
                }`}
              >
                <Globe className="w-3 h-3" />
                <span>Git Remote あり</span>
              </button>
              <button
                type="button"
                data-testid="projects-filter-has-tasks"
                aria-pressed={hasTasksOnly}
                onClick={() => setHasTasksOnly((v) => !v)}
                className={`inline-flex items-center gap-1 px-2.5 py-1 rounded-full text-[11px] border transition ${
                  hasTasksOnly
                    ? 'bg-indigo-500/20 border-indigo-500/60 text-indigo-200 font-medium'
                    : 'bg-slate-950/70 border-slate-800 text-slate-400 hover:text-slate-200 hover:border-slate-700'
                }`}
              >
                <FolderKanban className="w-3 h-3" />
                <span>タスクあり</span>
              </button>
              <button
                type="button"
                data-testid="projects-filter-has-worktrees"
                aria-pressed={hasWorktreesOnly}
                onClick={() => setHasWorktreesOnly((v) => !v)}
                className={`inline-flex items-center gap-1 px-2.5 py-1 rounded-full text-[11px] border transition ${
                  hasWorktreesOnly
                    ? 'bg-emerald-500/20 border-emerald-500/60 text-emerald-200 font-medium'
                    : 'bg-slate-950/70 border-slate-800 text-slate-400 hover:text-slate-200 hover:border-slate-700'
                }`}
              >
                <GitBranch className="w-3 h-3" />
                <span>Worktree あり</span>
              </button>
              <button
                type="button"
                data-testid="projects-filter-has-setup"
                aria-pressed={hasSetupScriptOnly}
                onClick={() => setHasSetupScriptOnly((v) => !v)}
                className={`inline-flex items-center gap-1 px-2.5 py-1 rounded-full text-[11px] border transition ${
                  hasSetupScriptOnly
                    ? 'bg-amber-500/20 border-amber-500/60 text-amber-200 font-medium'
                    : 'bg-slate-950/70 border-slate-800 text-slate-400 hover:text-slate-200 hover:border-slate-700'
                }`}
              >
                <Wrench className="w-3 h-3" />
                <span>Setup Script あり</span>
              </button>
            </div>

            <button
              type="button"
              data-testid="projects-toggle-cel"
              aria-expanded={showProjectCel || Boolean(projectCEL.trim())}
              onClick={() => setShowProjectCel((v) => !v)}
              className={`inline-flex items-center gap-1 px-2.5 py-1 rounded-lg text-[11px] border transition ${
                showProjectCel || projectCEL.trim()
                  ? 'bg-indigo-600/20 border-indigo-500/60 text-indigo-200'
                  : 'bg-slate-950/70 border-slate-800 text-slate-400 hover:text-indigo-300 hover:border-slate-700'
              }`}
            >
              <Filter className="w-3 h-3" />
              <span>Project CEL</span>
            </button>
          </div>

          {(showProjectCel || projectCEL.trim()) && (
            <div className="space-y-2 pt-2 border-t border-slate-800/80">
              <div className="relative">
                <Filter className="w-3.5 h-3.5 text-indigo-400 absolute left-3 top-1/2 -translate-y-1/2 pointer-events-none" />
                <input
                  data-testid="projects-cel-input"
                  value={projectCEL}
                  onChange={(e) => setProjectCEL(e.target.value)}
                  placeholder='Project CEL で絞り込み (例: name.startsWith("acme-") || default_provider == "claude")'
                  className={`w-full bg-slate-950 border rounded-lg pl-8 pr-8 py-1.5 text-xs font-mono text-slate-100 placeholder:text-slate-500 focus:outline-none ${
                    compiledProjectCEL.error
                      ? 'border-rose-500 focus:border-rose-400'
                      : projectCEL.trim()
                        ? 'border-indigo-500/70'
                        : 'border-slate-700 focus:border-indigo-500'
                  }`}
                />
                {projectCEL && (
                  <button
                    type="button"
                    onClick={() => setProjectCEL('')}
                    aria-label="Project CEL をクリア"
                    className="absolute right-2 top-1/2 -translate-y-1/2 text-slate-400 hover:text-white p-0.5"
                  >
                    <X className="w-3.5 h-3.5" />
                  </button>
                )}
              </div>
              {compiledProjectCEL.error && (
                <div
                  data-testid="projects-cel-error"
                  className="text-[11px] text-rose-400 font-mono"
                >
                  {compiledProjectCEL.error}
                </div>
              )}
              {projectCelPresets.length > 0 && (
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="text-[10px] text-slate-500">プリセット:</span>
                  {projectCelPresets.map((preset) => (
                    <button
                      key={preset.id}
                      type="button"
                      onClick={() =>
                        setProjectCEL((prev) => (prev.trim() === preset.cel ? '' : preset.cel))
                      }
                      className={`px-2 py-0.5 rounded text-[11px] border transition ${
                        projectCEL.trim() === preset.cel
                          ? 'bg-indigo-600/30 border-indigo-400 text-indigo-200'
                          : 'bg-slate-950 border-slate-800 text-slate-400 hover:text-slate-200'
                      }`}
                    >
                      {preset.label}
                    </button>
                  ))}
                </div>
              )}
            </div>
          )}
        </div>
      )}

      {/* Empty State */}
      {projects.length === 0 ? (
        <div className="p-10 text-center rounded-xl border border-dashed border-slate-800 bg-slate-900/40 space-y-3">
          <FolderGit2 className="w-8 h-8 text-indigo-400 mx-auto" />
          <div className="text-slate-100 font-medium">まだプロジェクトが登録されていません</div>
          <p className="text-xs text-slate-400 max-w-md mx-auto">
            プロジェクトを登録すると、Chat・Shell・Kanban・Git Worktree で共通のリポジトリ設定やデフォルトプロバイダを利用できます。
          </p>
          <div className="flex flex-wrap items-center justify-center gap-2 pt-1">
            <button
              type="button"
              onClick={() => setImportOpen(true)}
              className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-medium transition"
            >
              <Download className="w-4 h-4" />
              Antigravity / Codex / Claude Code からインポート
            </button>
            <button
              type="button"
              onClick={openCreateModal}
              className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium transition"
            >
              <FolderPlus className="w-4 h-4" />
              最初のプロジェクトを作成
            </button>
          </div>
        </div>
      ) : filteredProjects.length === 0 ? (
        <div className="p-8 text-center rounded-xl border border-slate-800 bg-slate-900/40 space-y-2">
          <div className="text-sm text-slate-300">条件に一致するプロジェクトが見つかりません</div>
          <button
            type="button"
            onClick={resetAllFilters}
            className="inline-flex items-center gap-1 px-3 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-200 transition"
          >
            フィルタをリセット
          </button>
        </div>
      ) : (
        <div className="grid grid-cols-1 xl:grid-cols-2 gap-4">
          {filteredProjects.map((p) => {
            const assignedAgent = p.agent_id ? agentMap.get(p.agent_id) || null : null;
            const shellAgent = resolveShellAgent(p);
            const taskCount = taskCounts.get(p.id) || 0;
            const workspaceCount = workspaceCounts.get(p.id) || 0;
            const sessionCount = sessionCounts.get(p.id) || 0;
            const safeRepoHref = safeExternalRepoURL(p.repo_url);
            const importSources = parseImportSources(p.import_source);
            const providerKey = (p.default_provider || 'claude').toLowerCase();
            const providerBadgeCls =
              PROJECT_PROVIDER_BADGE[providerKey] || 'bg-slate-800 text-slate-300 border-slate-700';
            const hasSetupScript = Boolean(p.setup_script && p.setup_script.trim());
            const scriptExpanded = Boolean(expandedScripts[p.id]);

            return (
              <div
                key={p.id}
                data-testid={`project-card-${p.id}`}
                className="rounded-xl bg-slate-900/70 border border-slate-800 hover:border-slate-700/90 p-4 flex flex-col justify-between gap-3 transition"
              >
                <div className="space-y-2.5">
                  {/* Card Top Row */}
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <h2 className="text-sm font-semibold text-white truncate" title={p.name}>
                          {p.name}
                        </h2>
                        <span
                          className={`text-[10px] px-1.5 py-0.5 rounded border font-mono ${providerBadgeCls}`}
                          title="Default Provider"
                        >
                          {p.default_provider || 'claude'}
                        </span>
                        <span
                          className="inline-flex items-center gap-1 text-[10px] px-1.5 py-0.5 rounded bg-slate-950 border border-slate-800 font-mono text-slate-300"
                          title="Default Branch"
                        >
                          <GitBranch className="w-2.5 h-2.5 text-indigo-400" />
                          {p.default_branch || 'main'}
                        </span>
                        {importSources.map((src) => {
                          const badge = PROJECT_IMPORT_SOURCE_BADGE[src];
                          return (
                            <span
                              key={src}
                              className={`text-[10px] px-1.5 py-0.5 rounded border ${
                                badge?.cls || 'bg-slate-800 text-slate-300 border-slate-700'
                              }`}
                              title={`インポート元: ${badge?.label || src}`}
                            >
                              {badge?.label || src}
                            </span>
                          );
                        })}
                      </div>

                      {p.description && (
                        <p className="text-xs text-slate-400 mt-1 line-clamp-2 break-words">{p.description}</p>
                      )}
                    </div>

                    <div className="flex items-center gap-1 shrink-0">
                      <button
                        type="button"
                        data-testid={`project-edit-${p.id}`}
                        onClick={() => openEditModal(p)}
                        className="p-1.5 rounded-lg bg-slate-950 hover:bg-slate-800 border border-slate-800 text-slate-400 hover:text-indigo-300 transition"
                        title="プロジェクトを編集"
                        aria-label={`Edit ${p.name}`}
                      >
                        <Pencil className="w-3.5 h-3.5" />
                      </button>
                      <button
                        type="button"
                        data-testid={`project-delete-${p.id}`}
                        onClick={() => setDeleteTarget(p)}
                        className="p-1.5 rounded-lg bg-slate-950 hover:bg-rose-500/15 border border-slate-800 hover:border-rose-500/40 text-slate-400 hover:text-rose-300 transition"
                        title="プロジェクトを削除"
                        aria-label={`Delete ${p.name}`}
                      >
                        <Trash2 className="w-3.5 h-3.5" />
                      </button>
                    </div>
                  </div>

                  {/* Metadata Rows */}
                  <div className="space-y-1.5 text-xs">
                    {/* Agent */}
                    <div className="flex items-center gap-2 text-slate-300">
                      <Cpu className="w-3.5 h-3.5 text-slate-500 shrink-0" />
                      {assignedAgent ? (
                        <span className="inline-flex items-center gap-1.5 min-w-0">
                          <span
                            className={`w-1.5 h-1.5 rounded-full shrink-0 ${
                              assignedAgent.status === 'online' ? 'bg-emerald-400' : 'bg-slate-500'
                            }`}
                          />
                          <span className="truncate font-medium">{assignedAgent.name}</span>
                          <span className="text-[10px] text-slate-500">({assignedAgent.status})</span>
                        </span>
                      ) : p.agent_id ? (
                        <span className="text-amber-300/90 text-[11px]">割当エージェントが見つかりません</span>
                      ) : (
                        <span className="text-slate-400">Auto online</span>
                      )}
                    </div>

                    {/* Local Path */}
                    {p.repo_path && (
                      <div className="flex items-center gap-1.5 min-w-0">
                        <FolderGit2 className="w-3.5 h-3.5 text-slate-500 shrink-0" />
                        <code
                          className="text-[11px] font-mono text-slate-300 truncate flex-1 bg-slate-950/70 px-2 py-0.5 rounded border border-slate-800/80"
                          title={p.repo_path}
                        >
                          {p.repo_path}
                        </code>
                        <button
                          type="button"
                          onClick={() => handleCopyPath(p)}
                          className="p-1 rounded bg-slate-950 hover:bg-slate-800 border border-slate-800 text-slate-400 hover:text-slate-200 shrink-0 transition"
                          title="パスをコピー"
                          aria-label={`Copy path for ${p.name}`}
                        >
                          {copiedPathId === p.id ? (
                            <Check className="w-3 h-3 text-emerald-400" />
                          ) : (
                            <Copy className="w-3 h-3" />
                          )}
                        </button>
                      </div>
                    )}

                    {/* Repo URL */}
                    {p.repo_url && (
                      <div className="flex items-center gap-1.5 min-w-0">
                        <Globe className="w-3.5 h-3.5 text-slate-500 shrink-0" />
                        {safeRepoHref ? (
                          <a
                            href={safeRepoHref}
                            target="_blank"
                            rel="noopener noreferrer"
                            className="inline-flex items-center gap-1 text-[11px] font-mono text-sky-300 hover:text-sky-200 hover:underline truncate min-w-0"
                            title={p.repo_url}
                          >
                            <span className="truncate">{formatRepoURLDisplay(p.repo_url)}</span>
                            <ExternalLink className="w-3 h-3 shrink-0" />
                          </a>
                        ) : (
                          <span
                            className="text-[11px] font-mono text-slate-400 truncate"
                            title={p.repo_url}
                          >
                            {formatRepoURLDisplay(p.repo_url)}
                          </span>
                        )}
                      </div>
                    )}

                    {/* Setup Script Preview */}
                    {hasSetupScript && (
                      <div className="pt-0.5">
                        <button
                          type="button"
                          onClick={() =>
                            setExpandedScripts((prev) => ({ ...prev, [p.id]: !prev[p.id] }))
                          }
                          className="inline-flex items-center gap-1 text-[11px] text-slate-400 hover:text-slate-200 transition"
                        >
                          {scriptExpanded ? (
                            <ChevronDown className="w-3 h-3" />
                          ) : (
                            <ChevronRight className="w-3 h-3" />
                          )}
                          <Wrench className="w-3 h-3 text-amber-400" />
                          <span>Setup Script 設定済み</span>
                        </button>
                        {scriptExpanded && (
                          <pre className="mt-1.5 p-2 rounded-lg bg-slate-950 border border-slate-800 text-[11px] font-mono text-slate-300 overflow-x-auto whitespace-pre-wrap break-all">
                            {p.setup_script}
                          </pre>
                        )}
                      </div>
                    )}
                  </div>
                </div>

                {/* Card Footer: Stats + Quick Launch */}
                <div className="pt-3 border-t border-slate-800/80 flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-1.5 text-[11px] text-slate-400">
                    <span className="px-2 py-0.5 rounded-full bg-slate-950 border border-slate-800">
                      {taskCount} {taskCount === 1 ? 'task' : 'tasks'}
                    </span>
                    <span className="px-2 py-0.5 rounded-full bg-slate-950 border border-slate-800">
                      {workspaceCount} {workspaceCount === 1 ? 'worktree' : 'worktrees'}
                    </span>
                    {sessionCount > 0 && (
                      <span className="px-2 py-0.5 rounded-full bg-slate-950 border border-slate-800">
                        {sessionCount} {sessionCount === 1 ? 'session' : 'sessions'}
                      </span>
                    )}
                  </div>

                  <div className="flex items-center gap-1.5">
                    <button
                      type="button"
                      data-testid={`project-open-chat-${p.id}`}
                      onClick={() => onOpenChat(p)}
                      className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-indigo-600/20 hover:bg-indigo-600/35 border border-indigo-500/40 text-indigo-200 text-xs transition"
                    >
                      <MessageSquare className="w-3 h-3" />
                      Chat
                    </button>
                    <button
                      type="button"
                      data-testid={`project-open-shell-${p.id}`}
                      disabled={!shellAgent}
                      onClick={() => shellAgent && onOpenShell(p, shellAgent)}
                      className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-slate-950 hover:bg-slate-800 disabled:opacity-40 border border-slate-700 text-slate-200 text-xs transition"
                      title={
                        shellAgent
                          ? `${shellAgent.name} でシェルを開く`
                          : p.agent_id
                            ? '割り当て先のマシンがオフラインのためシェルを開けません'
                            : p.repo_path
                              ? 'このプロジェクトのパスにアクセス可能なオンラインマシンがありません'
                              : 'オンラインのエージェントがないためシェルを開けません'
                      }
                    >
                      <Terminal className="w-3 h-3" />
                      Shell
                    </button>
                    <button
                      type="button"
                      data-testid={`project-open-kanban-${p.id}`}
                      onClick={() => onOpenKanban(p)}
                      className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-slate-950 hover:bg-slate-800 border border-slate-700 text-slate-300 hover:text-white text-xs transition"
                    >
                      <FolderKanban className="w-3 h-3" />
                      Kanban
                    </button>
                  </div>
                </div>
              </div>
            );
          })}
        </div>
      )}

      {/* Create / Edit Project Modal */}
      <ProjectFormModal
        open={formOpen}
        project={editingProject}
        agents={agents}
        onClose={() => {
          setFormOpen(false);
          setEditingProject(null);
        }}
        onSaved={(saved, mode) => {
          setNotice({
            kind: 'success',
            text:
              mode === 'edit'
                ? `プロジェクト「${saved.name}」を更新しました`
                : `プロジェクト「${saved.name}」を作成しました`,
          });
          onRefresh();
        }}
      />

      {/* Auto-Discover & Import Local Projects Modal */}
      <ImportProjectsModal
        open={importOpen}
        onClose={() => setImportOpen(false)}
        onImported={(imported) => {
          if (imported.length > 0) {
            setNotice({
              kind: 'success',
              text: `${imported.length} 件のプロジェクトをインポートしました`,
            });
          }
          onRefresh();
        }}
      />

      {/* Delete Confirmation Modal */}
      {deleteTarget && (
        <div
          className="fixed inset-0 z-50 bg-black/70 backdrop-blur-sm flex items-center justify-center p-4"
          onClick={() => !deleting && setDeleteTarget(null)}
        >
          <div
            data-testid="project-delete-modal"
            role="dialog"
            aria-modal="true"
            aria-label="Delete Project"
            onClick={(e) => e.stopPropagation()}
            className="w-full max-w-md bg-slate-900 border border-slate-700 rounded-xl p-5 space-y-4 shadow-2xl"
          >
            <div className="flex items-start gap-3">
              <div className="p-2 rounded-lg bg-rose-500/15 border border-rose-500/30 text-rose-400 shrink-0">
                <AlertTriangle className="w-5 h-5" />
              </div>
              <div className="min-w-0">
                <h3 className="text-base font-semibold text-white">プロジェクトを削除しますか？</h3>
                <p className="text-xs text-slate-300 mt-1 break-words">
                  <span className="font-semibold text-white">{deleteTarget.name}</span> を Vibe Planet から削除します。
                  エージェント上のローカルファイル自体は削除されません。
                </p>
              </div>
            </div>

            {deleteTarget.repo_path && (
              <div className="px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-[11px] font-mono text-slate-400 break-all">
                {deleteTarget.repo_path}
              </div>
            )}

            {(deleteTaskCount > 0 || deleteWorkspaceCount > 0) && (
              <div className="p-3 rounded-lg bg-amber-500/10 border border-amber-500/30 text-xs text-amber-200 space-y-1">
                <div className="font-medium">関連データも同時に削除されます</div>
                <div className="text-[11px] text-amber-200/90">
                  このプロジェクトに紐づく Kanban タスク ({deleteTaskCount} 件) および Git Worktree レコード (
                  {deleteWorkspaceCount} 件) も連動して削除されます。
                </div>
              </div>
            )}

            {deleteTarget.import_source && (
              <p className="text-[11px] text-slate-400">
                ※ 自動インポートされたプロジェクトのため、削除後はエージェント再接続時に自動で再登録されません（必要な場合は Import から再登録できます）。
              </p>
            )}

            <div className="flex items-center justify-end gap-2 pt-1">
              <button
                type="button"
                disabled={deleting}
                onClick={() => setDeleteTarget(null)}
                className="px-3 py-1.5 rounded-lg text-xs text-slate-400 hover:text-slate-200 hover:bg-slate-800 transition"
              >
                Cancel
              </button>
              <button
                type="button"
                data-testid="project-delete-confirm"
                disabled={deleting}
                onClick={handleConfirmDelete}
                className="inline-flex items-center gap-1.5 px-4 py-1.5 rounded-lg bg-rose-600 hover:bg-rose-500 disabled:opacity-50 text-white text-xs font-medium transition"
              >
                {deleting ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Trash2 className="w-3.5 h-3.5" />}
                削除する
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
