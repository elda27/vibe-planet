import { useEffect, useMemo, useState } from 'react';
import { RefreshCw, X } from 'lucide-react';
import { Agent, GitHubSyncResponse, Project, apiFetch } from '../api/client';
import { SearchableProjectSelect, buildProjectSelectOptions } from './SearchableProjectSelect';

interface Props {
  open: boolean;
  projects: Project[];
  agents?: Agent[];
  defaultProjectId: string;
  defaultRepo?: string;
  defaultCEL?: string;
  onClose: () => void;
  onSynced: (res: GitHubSyncResponse) => void;
}

function extractOwnerRepo(url?: string): string {
  if (!url) return '';
  const cleaned = url.trim().replace(/\.git$/, '').replace(/\/$/, '');
  const sshMatch = cleaned.match(/github\.com:([^/]+\/[^/]+)$/);
  if (sshMatch) return sshMatch[1];
  const httpMatch = cleaned.match(/github\.com\/([^/]+\/[^/]+)$/);
  if (httpMatch) return httpMatch[1];
  if (/^[^/\s]+\/[^/\s]+$/.test(cleaned)) return cleaned;
  return '';
}

export function GitHubSyncModal({
  open,
  projects,
  agents = [],
  defaultProjectId,
  defaultRepo,
  defaultCEL,
  onClose,
  onSynced,
}: Props) {
  const [projectId, setProjectId] = useState('');
  const [repo, setRepo] = useState('');
  const [token, setToken] = useState('');
  const [state, setState] = useState<'all' | 'open' | 'closed'>('all');
  const [labels, setLabels] = useState('');
  const [filterCEL, setFilterCEL] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const projectOptions = useMemo(
    () => buildProjectSelectOptions(projects, { agents }),
    [projects, agents]
  );

  useEffect(() => {
    if (!open) return;
    const pid = defaultProjectId || projects[0]?.id || '';
    setProjectId(pid);
    const proj = projects.find((p) => p.id === pid);
    setRepo(defaultRepo || extractOwnerRepo(proj?.repo_url) || '');
    setFilterCEL(defaultCEL || '');
    setError('');
  }, [open, defaultProjectId, defaultRepo, defaultCEL, projects]);

  if (!open) return null;

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!projectId) {
      setError('同期先プロジェクトを選択してください。');
      return;
    }
    setBusy(true);
    setError('');
    try {
      const res = await apiFetch<GitHubSyncResponse>('/api/v1/kanban/github/sync', {
        method: 'POST',
        body: JSON.stringify({
          project_id: projectId,
          github_repo: repo.trim(),
          github_token: token.trim(),
          state,
          labels: labels.trim(),
          filter_cel: filterCEL.trim(),
        }),
      });
      onSynced(res);
      onClose();
    } catch (err: any) {
      setError(err?.message || 'GitHub Issue 同期に失敗しました');
    } finally {
      setBusy(false);
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 bg-black/70 flex items-center justify-center p-4"
      onClick={onClose}
    >
      <form
        data-testid="github-sync-modal"
        onSubmit={handleSubmit}
        onClick={(e) => e.stopPropagation()}
        className="w-full max-w-lg bg-slate-900 border border-slate-700 rounded-xl p-5 space-y-3.5"
      >
        <div className="flex items-center justify-between">
          <h3 className="text-base font-semibold text-white">GitHub Issues を同期</h3>
          <button type="button" onClick={onClose} className="p-1 rounded hover:bg-slate-800 text-slate-400">
            <X className="w-4 h-4" />
          </button>
        </div>

        <p className="text-xs text-slate-400">
          GitHub Issue のラベル・状態・親Issue（Sub-issues / タスクリスト / <code className="text-slate-300">Parent: #123</code>）を自動解析して Kanban に同期します。
        </p>

        {error && (
          <div className="p-2.5 rounded-lg bg-rose-500/10 border border-rose-500/30 text-rose-300 text-xs">
            {error}
          </div>
        )}

        <div>
          <label className="block text-xs text-slate-400 mb-1">同期先プロジェクト *</label>
          <SearchableProjectSelect
            variant="inline"
            required
            ariaLabel="同期先プロジェクト"
            selectTestId="github-sync-project-select"
            searchInputTestId="github-sync-project-search"
            optionTestIdPrefix="github-sync-project-option"
            options={projectOptions}
            value={projectId}
            onChange={(nextId) => {
              setProjectId(nextId);
              const proj = projects.find((p) => p.id === nextId);
              const inferred = extractOwnerRepo(proj?.repo_url);
              if (inferred) setRepo(inferred);
            }}
          />
        </div>

        <div className="grid grid-cols-1 sm:grid-cols-3 gap-2.5">
          <div className="sm:col-span-2">
            <label className="block text-xs text-slate-400 mb-1">GitHub リポジトリ *</label>
            <input
              required
              data-testid="github-sync-repo-input"
              value={repo}
              onChange={(e) => setRepo(e.target.value)}
              placeholder="owner/repo"
              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs font-mono text-white"
            />
          </div>
          <div>
            <label className="block text-xs text-slate-400 mb-1">状態</label>
            <select
              value={state}
              onChange={(e) => setState(e.target.value as 'all' | 'open' | 'closed')}
              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-2 text-xs text-slate-200"
            >
              <option value="all">すべて (all)</option>
              <option value="open">Open のみ</option>
              <option value="closed">Closed のみ</option>
            </select>
          </div>
        </div>

        <div>
          <label className="block text-xs text-slate-400 mb-1">同期時 CEL フィルタ（任意・空なら全件同期）</label>
          <input
            value={filterCEL}
            onChange={(e) => setFilterCEL(e.target.value)}
            placeholder='例: "bug" in labels && !("wontfix" in labels)'
            className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs font-mono text-slate-200"
          />
        </div>

        <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
          <div>
            <label className="block text-xs text-slate-400 mb-1">GitHub Labels 事前絞り込み（任意）</label>
            <input
              value={labels}
              onChange={(e) => setLabels(e.target.value)}
              placeholder="bug,area:frontend"
              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-200"
            />
          </div>
          <div>
            <label className="block text-xs text-slate-400 mb-1">GitHub Token（Private Repo用・任意）</label>
            <input
              type="password"
              value={token}
              onChange={(e) => setToken(e.target.value)}
              placeholder="ghp_... (空なら環境変数/公開API)"
              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs font-mono text-slate-200"
            />
          </div>
        </div>

        <div className="flex justify-end gap-2 pt-2">
          <button type="button" onClick={onClose} className="px-3 py-1.5 text-xs text-slate-400">
            キャンセル
          </button>
          <button
            type="submit"
            data-testid="github-sync-submit"
            disabled={busy || !repo.trim()}
            className="inline-flex items-center gap-1.5 px-4 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 disabled:opacity-50 text-white text-xs font-medium"
          >
            <RefreshCw className={`w-3.5 h-3.5 ${busy ? 'animate-spin' : ''}`} />
            {busy ? '同期中...' : '同期を実行'}
          </button>
        </div>
      </form>
    </div>
  );
}
