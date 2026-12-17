import { useEffect, useState } from 'react';
import { AlertCircle, FolderGit2, Loader2, Save, X } from 'lucide-react';
import { Agent, Project, apiFetch } from '../api/client';
import { LocalPathPicker } from './LocalPathPicker';
import { PROJECT_PROVIDERS, validateBranchNameInput, validateRepoURLInput } from '../utils/projects';

interface Props {
  open: boolean;
  project?: Project | null;
  agents: Agent[];
  onClose: () => void;
  onSaved: (saved: Project, mode: 'create' | 'edit') => void;
}

export function ProjectFormModal({ open, project, agents, onClose, onSaved }: Props) {
  const isEdit = Boolean(project);

  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [agentId, setAgentId] = useState('');
  const [repoPath, setRepoPath] = useState('');
  const [repoURL, setRepoURL] = useState('');
  const [defaultBranch, setDefaultBranch] = useState('main');
  const [defaultProvider, setDefaultProvider] = useState('agy');
  const [setupScript, setSetupScript] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    if (!open) return;
    if (project) {
      setName(project.name || '');
      setDescription(project.description || '');
      setAgentId(project.agent_id || '');
      setRepoPath(project.repo_path || '');
      setRepoURL(project.repo_url || '');
      setDefaultBranch(project.default_branch || 'main');
      setDefaultProvider(project.default_provider || 'claude');
      setSetupScript(project.setup_script || '');
    } else {
      setName('');
      setDescription('');
      setAgentId('');
      setRepoPath('');
      setRepoURL('');
      setDefaultBranch('main');
      setDefaultProvider('agy');
      setSetupScript('');
    }
    setError('');
    setBusy(false);
  }, [open, project]);

  if (!open) return null;

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    const trimmedName = name.trim();
    if (!trimmedName) {
      setError('Project Name は必須です');
      return;
    }
    const urlErr = validateRepoURLInput(repoURL);
    if (urlErr) {
      setError(urlErr);
      return;
    }
    const branchErr = validateBranchNameInput(defaultBranch);
    if (branchErr) {
      setError(branchErr);
      return;
    }

    setBusy(true);
    setError('');
    try {
      const payload = {
        name: trimmedName,
        description: description.trim(),
        agent_id: agentId,
        repo_path: repoPath.trim(),
        repo_url: repoURL.trim(),
        default_branch: defaultBranch.trim() || 'main',
        default_provider: defaultProvider || 'claude',
        setup_script: setupScript,
      };
      const saved = isEdit && project
        ? await apiFetch<Project>(`/api/v1/projects/${encodeURIComponent(project.id)}`, {
            method: 'PUT',
            body: JSON.stringify(payload),
          })
        : await apiFetch<Project>('/api/v1/projects', {
            method: 'POST',
            body: JSON.stringify(payload),
          });
      onSaved(saved, isEdit ? 'edit' : 'create');
      onClose();
    } catch (err: any) {
      setError(err?.message || 'プロジェクトの保存に失敗しました');
    } finally {
      setBusy(false);
    }
  };

  const activeAgents = agents.filter((a) => a.status !== 'revoked');

  return (
    <div
      className="fixed inset-0 z-50 bg-black/70 backdrop-blur-sm flex items-center justify-center p-4"
      onClick={() => !busy && onClose()}
    >
      <form
        data-testid="project-form-modal"
        onSubmit={handleSubmit}
        onClick={(e) => e.stopPropagation()}
        className="w-full max-w-2xl max-h-[92dvh] flex flex-col bg-slate-900 border border-slate-700 rounded-xl shadow-2xl overflow-hidden"
      >
        <div className="flex items-center justify-between gap-2 px-5 py-3.5 border-b border-slate-800 shrink-0">
          <div className="flex items-center gap-2">
            <FolderGit2 className="w-4 h-4 text-indigo-400" />
            <h3 className="text-base font-semibold text-white">
              {isEdit ? 'Edit Project' : 'New Project'}
            </h3>
          </div>
          <button
            type="button"
            onClick={() => !busy && onClose()}
            className="p-1 rounded-lg text-slate-400 hover:text-white hover:bg-slate-800 transition"
            aria-label="Close"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        <div className="p-5 space-y-4 overflow-y-auto flex-1">
          {error && (
            <div className="p-3 rounded-lg bg-rose-500/10 border border-rose-500/30 text-rose-300 text-xs flex items-start gap-2">
              <AlertCircle className="w-4 h-4 shrink-0 mt-0.5" />
              <span>{error}</span>
            </div>
          )}

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <div>
              <label htmlFor="project-form-name" className="block text-xs text-slate-400 mb-1">
                Project Name <span className="text-rose-400">*</span>
              </label>
              <input
                id="project-form-name"
                required
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="vibe-planet"
                className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-sm text-slate-100 placeholder:text-slate-500 focus:outline-none focus:border-indigo-500"
              />
            </div>

            <div>
              <label htmlFor="project-form-agent" className="block text-xs text-slate-400 mb-1">
                Default Agent
              </label>
              <select
                id="project-form-agent"
                value={agentId}
                onChange={(e) => setAgentId(e.target.value)}
                className="w-full bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-2 text-sm text-slate-200 focus:outline-none focus:border-indigo-500"
              >
                <option value="">Auto online</option>
                {activeAgents.map((a) => (
                  <option key={a.id} value={a.id}>
                    {a.name} ({a.status})
                  </option>
                ))}
              </select>
            </div>
          </div>

          <div>
            <label htmlFor="project-form-description" className="block text-xs text-slate-400 mb-1">
              Description
            </label>
            <textarea
              id="project-form-description"
              rows={2}
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              placeholder="プロジェクトの用途やメモ（任意）"
              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-sm text-slate-100 placeholder:text-slate-500 focus:outline-none focus:border-indigo-500"
            />
          </div>

          <LocalPathPicker
            label="Local Repo Path on Agent Host"
            value={repoPath}
            onChange={setRepoPath}
            onSelectFolderName={(folder) => {
              if (!name.trim()) setName(folder);
            }}
            agents={agents}
            selectedAgentId={agentId}
            placeholder="/workspace/my-repo"
          />

          <div>
            <label htmlFor="project-form-repo-url" className="block text-xs text-slate-400 mb-1">
              Git Repository URL
            </label>
            <input
              id="project-form-repo-url"
              value={repoURL}
              onChange={(e) => setRepoURL(e.target.value)}
              placeholder="https://github.com/org/repo.git (空欄の場合はエージェントの git remote から自動補完)"
              spellCheck={false}
              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-sm font-mono text-slate-100 placeholder:text-slate-500 focus:outline-none focus:border-indigo-500"
            />
          </div>

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <div>
              <label htmlFor="project-form-branch" className="block text-xs text-slate-400 mb-1">
                Default Branch
              </label>
              <input
                id="project-form-branch"
                value={defaultBranch}
                onChange={(e) => setDefaultBranch(e.target.value)}
                placeholder="main"
                spellCheck={false}
                className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-sm font-mono text-slate-100 placeholder:text-slate-500 focus:outline-none focus:border-indigo-500"
              />
            </div>

            <div>
              <label htmlFor="project-form-provider" className="block text-xs text-slate-400 mb-1">
                Default Provider
              </label>
              <select
                id="project-form-provider"
                value={defaultProvider}
                onChange={(e) => setDefaultProvider(e.target.value)}
                className="w-full bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-2 text-sm text-slate-200 focus:outline-none focus:border-indigo-500"
              >
                {PROJECT_PROVIDERS.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.label}
                  </option>
                ))}
              </select>
            </div>
          </div>

          <div>
            <label htmlFor="project-form-setup-script" className="block text-xs text-slate-400 mb-1">
              Setup Script
            </label>
            <textarea
              id="project-form-setup-script"
              rows={3}
              value={setupScript}
              onChange={(e) => setSetupScript(e.target.value)}
              placeholder="# 新規 Git Worktree 作成時に自動実行するコマンド（任意）&#10;npm ci"
              spellCheck={false}
              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs font-mono text-slate-100 placeholder:text-slate-500 focus:outline-none focus:border-indigo-500"
            />
            <p className="text-[11px] text-slate-500 mt-1">
              Kanban タスクや Worktree 作成時にワークスペース初期化コマンドとして実行されます。
            </p>
          </div>
        </div>

        <div className="flex items-center justify-end gap-2 px-5 py-3 border-t border-slate-800 bg-slate-900/80 shrink-0">
          <button
            type="button"
            disabled={busy}
            onClick={onClose}
            className="px-3 py-1.5 rounded-lg text-xs text-slate-400 hover:text-slate-200 hover:bg-slate-800 transition"
          >
            Cancel
          </button>
          <button
            type="submit"
            data-testid="project-form-submit"
            disabled={busy}
            className="inline-flex items-center gap-1.5 px-4 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 disabled:opacity-50 text-white text-xs font-medium transition"
          >
            {busy ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Save className="w-3.5 h-3.5" />}
            {isEdit ? 'Save Changes' : 'Create Project'}
          </button>
        </div>
      </form>
    </div>
  );
}
