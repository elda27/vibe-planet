import { useMemo, useState } from 'react';
import { GitBranch, Plus, Trash2 } from 'lucide-react';
import { Agent, LiveEvent, Project, Workspace, apiFetch } from '../api/client';
import { SearchableProjectSelect, buildProjectSelectOptions } from '../components/SearchableProjectSelect';
import { WorkspaceStudio } from '../components/WorkspaceStudio';
import { filterProjectsForAgent, isProjectCompatibleWithAgent } from '../utils/projects';

interface Props {
  projects: Project[];
  agents: Agent[];
  workspaces: Workspace[];
  onRefresh: () => void;
  liveEvents: LiveEvent[];
}

export function WorkspacesPage({ projects, agents, workspaces, onRefresh, liveEvents }: Props) {
  const [selectedId, setSelectedId] = useState<string>(workspaces[0]?.id || '');
  const [filterAgentId, setFilterAgentId] = useState<string>('');
  const [filterProjectId, setFilterProjectId] = useState<string>('');
  const [showCreate, setShowCreate] = useState(false);
  const [projectId, setProjectId] = useState(projects[0]?.id || '');
  const [agentId, setAgentId] = useState('');
  const [name, setName] = useState('');
  const [branch, setBranch] = useState('');
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');

  const activeAgents = useMemo(() => agents.filter((a) => a.status !== 'revoked'), [agents]);

  const filterCompatibleProjects = useMemo(
    () => filterProjectsForAgent(projects, filterAgentId),
    [projects, filterAgentId]
  );

  const filterProjectOptions = useMemo(
    () =>
      buildProjectSelectOptions(filterCompatibleProjects, {
        agents: filterAgentId ? activeAgents.filter((a) => a.id === filterAgentId) : activeAgents,
      }),
    [filterCompatibleProjects, activeAgents, filterAgentId]
  );

  const createCompatibleProjects = useMemo(
    () => filterProjectsForAgent(projects, agentId),
    [projects, agentId]
  );

  const createProjectOptions = useMemo(
    () =>
      buildProjectSelectOptions(createCompatibleProjects, {
        agents: agentId ? activeAgents.filter((a) => a.id === agentId) : activeAgents,
      }),
    [createCompatibleProjects, activeAgents, agentId]
  );

  const effectiveCreateProjectId = useMemo(() => {
    if (projectId && createCompatibleProjects.some((p) => p.id === projectId)) {
      return projectId;
    }
    return createCompatibleProjects[0]?.id || '';
  }, [projectId, createCompatibleProjects]);

  const filteredWorkspaces = useMemo(() => {
    return workspaces.filter((w) => {
      if (filterAgentId && w.agent_id !== filterAgentId) return false;
      if (filterProjectId && w.project_id !== filterProjectId) return false;
      return true;
    });
  }, [workspaces, filterAgentId, filterProjectId]);

  const selected = filteredWorkspaces.find((w) => w.id === selectedId) || filteredWorkspaces[0];

  const handleFilterAgentChange = (nextAgentId: string) => {
    setFilterAgentId(nextAgentId);
    if (filterProjectId && nextAgentId) {
      const proj = projects.find((p) => p.id === filterProjectId);
      if (proj && !isProjectCompatibleWithAgent(proj, nextAgentId)) {
        setFilterProjectId('');
      }
    }
  };

  const handleCreateAgentChange = (nextAgentId: string) => {
    setAgentId(nextAgentId);
    const compatible = filterProjectsForAgent(projects, nextAgentId);
    if (projectId && !compatible.some((p) => p.id === projectId)) {
      setProjectId(compatible[0]?.id || '');
    }
  };

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!effectiveCreateProjectId) return;
    setBusy(true);
    setErr('');
    try {
      const created = await apiFetch<Workspace>('/api/v1/workspaces', {
        method: 'POST',
        body: JSON.stringify({
          project_id: effectiveCreateProjectId,
          agent_id: agentId,
          name,
          branch,
        }),
      });
      setSelectedId(created.id);
      setShowCreate(false);
      setName('');
      setBranch('');
      onRefresh();
    } catch (e: any) {
      setErr(e.message);
    } finally {
      setBusy(false);
    }
  };

  const handleDelete = async (id: string) => {
    await apiFetch(`/api/v1/workspaces/${id}`, { method: 'DELETE' });
    if (selectedId === id) setSelectedId('');
    onRefresh();
  };

  return (
    <div className="grid grid-cols-1 lg:grid-cols-4 gap-4 h-full min-h-[540px]">
      <div className="flex flex-col gap-3 bg-slate-900/50 border border-slate-800 rounded-xl p-3">
        <div className="flex items-center justify-between">
          <h2 className="text-xs font-semibold uppercase tracking-wider text-slate-400">Git Worktrees</h2>
          <button
            onClick={() => setShowCreate(true)}
            className="inline-flex items-center gap-1 px-2.5 py-1 rounded-md bg-indigo-600 hover:bg-indigo-500 text-white text-xs"
          >
            <Plus className="w-3.5 h-3.5" /> New
          </button>
        </div>

        {activeAgents.length > 0 && (
          <select
            data-testid="workspaces-agent-filter"
            aria-label="Worktree エージェント絞り込み"
            value={filterAgentId}
            onChange={(e) => handleFilterAgentChange(e.target.value)}
            className="w-full bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs text-slate-200"
          >
            <option value="">All Agents</option>
            {activeAgents.map((a) => (
              <option key={a.id} value={a.id}>
                {a.name} ({a.status})
              </option>
            ))}
          </select>
        )}

        {projects.length > 0 && (
          <SearchableProjectSelect
            variant="compact"
            allowEmpty
            emptyLabel="All Projects"
            ariaLabel="Worktree プロジェクト絞り込み"
            selectTestId="workspaces-project-filter"
            searchToggleTestId="workspaces-project-filter-search-toggle"
            searchInputTestId="workspaces-project-filter-search-input"
            optionTestIdPrefix="workspaces-project-filter-option"
            options={filterProjectOptions}
            value={filterProjectId}
            onChange={setFilterProjectId}
            agents={filterAgentId ? activeAgents.filter((a) => a.id === filterAgentId) : activeAgents}
            className="w-full"
          />
        )}

        {err && <div className="p-2 rounded bg-rose-500/10 text-rose-300 text-xs">{err}</div>}

        <div className="space-y-1.5 overflow-y-auto flex-1">
          {filteredWorkspaces.map((w) => (
            <div
              key={w.id}
              onClick={() => setSelectedId(w.id)}
              className={`p-2.5 rounded-lg border cursor-pointer flex items-start justify-between gap-2 transition ${
                selected?.id === w.id
                  ? 'bg-indigo-600/20 border-indigo-500/60'
                  : 'bg-slate-950/60 border-slate-800 hover:border-slate-700'
              }`}
            >
              <div className="min-w-0">
                <div className="text-xs font-medium text-slate-100 truncate">{w.name}</div>
                <div className="text-[11px] font-mono text-indigo-300 truncate flex items-center gap-1 mt-0.5">
                  <GitBranch className="w-3 h-3 shrink-0" /> {w.branch}
                </div>
                <div className="text-[10px] text-slate-500 mt-0.5">{w.status}</div>
              </div>
              <button
                onClick={(e) => {
                  e.stopPropagation();
                  handleDelete(w.id);
                }}
                className="text-slate-500 hover:text-rose-400 p-1"
                title="Archive & remove worktree"
              >
                <Trash2 className="w-3.5 h-3.5" />
              </button>
            </div>
          ))}
          {filteredWorkspaces.length === 0 && (
            <div className="text-xs text-slate-500 text-center py-8">
              {filterAgentId || filterProjectId
                ? '選択した条件に一致する Git worktree はありません。'
                : 'No active Git worktrees. Create one to run parallel Paseo agents!'}
            </div>
          )}
        </div>
      </div>

      <div className="lg:col-span-3 bg-slate-900/40 border border-slate-800 rounded-xl p-4 flex flex-col">
        {selected ? (
          <WorkspaceStudio workspace={selected} liveEvents={liveEvents} />
        ) : (
          <div className="flex-1 flex items-center justify-center text-slate-500 text-sm">
            Select or create an isolated Git worktree workspace.
          </div>
        )}
      </div>

      {showCreate && (
        <div className="fixed inset-0 z-50 bg-black/70 flex items-center justify-center p-4" onClick={() => setShowCreate(false)}>
          <form
            onSubmit={handleCreate}
            onClick={(e) => e.stopPropagation()}
            className="w-full max-w-md bg-slate-900 border border-slate-700 rounded-xl p-5 space-y-3"
          >
            <h3 className="text-base font-semibold text-white">Create Isolated Git Worktree</h3>
            <div>
              <label className="block text-xs text-slate-400 mb-1">Target Agent</label>
              <select
                data-testid="workspaces-create-agent-select"
                aria-label="Target Agent"
                value={agentId}
                onChange={(e) => handleCreateAgentChange(e.target.value)}
                className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs"
              >
                <option value="">Auto-select online agent</option>
                {activeAgents.map((a) => (
                  <option key={a.id} value={a.id}>
                    {a.name} ({a.status})
                  </option>
                ))}
              </select>
            </div>
            <div>
              <label className="block text-xs text-slate-400 mb-1">Project</label>
              {createProjectOptions.length > 0 ? (
                <SearchableProjectSelect
                  variant="inline"
                  required
                  ariaLabel="Project"
                  selectTestId="workspaces-create-project-select"
                  searchInputTestId="workspaces-create-project-search"
                  optionTestIdPrefix="workspaces-create-project-option"
                  options={createProjectOptions}
                  value={effectiveCreateProjectId}
                  onChange={setProjectId}
                />
              ) : (
                <div className="p-2.5 rounded-lg bg-amber-500/10 border border-amber-500/30 text-amber-200 text-xs">
                  選択したエージェントで利用可能なプロジェクトがありません。
                </div>
              )}
            </div>
            <div>
              <label className="block text-xs text-slate-400 mb-1">Workspace Name</label>
              <input
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="feat/auth-hardening"
                className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-sm"
              />
            </div>
            <div>
              <label className="block text-xs text-slate-400 mb-1">Git Branch (auto-generated if blank)</label>
              <input
                value={branch}
                onChange={(e) => setBranch(e.target.value)}
                placeholder="vp/my-branch"
                className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-sm font-mono"
              />
            </div>
            <div className="flex justify-end gap-2 pt-2">
              <button type="button" onClick={() => setShowCreate(false)} className="px-3 py-1.5 text-xs text-slate-400">
                Cancel
              </button>
              <button
                type="submit"
                disabled={busy || !effectiveCreateProjectId}
                className="px-4 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 disabled:opacity-40 text-white text-xs font-medium"
              >
                Spin Up Worktree
              </button>
            </div>
          </form>
        </div>
      )}
    </div>
  );
}
