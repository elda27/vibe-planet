import { useEffect, useState } from 'react';
import { ArrowDown, ArrowUp, RotateCcw, Sparkles, Trash2, X } from 'lucide-react';
import { KanbanColumnConfig, KanbanWorkspace, Project, Task, TaskStatus } from '../api/client';
import { compileTaskCEL } from '../utils/cel';
import { KanbanCelBuilder } from './KanbanCelBuilder';

export const DEFAULT_KANBAN_COLUMNS: { id: TaskStatus; label: string; accent: string }[] = [
  { id: 'backlog', label: 'Backlog', accent: 'border-slate-700' },
  { id: 'todo', label: 'Todo', accent: 'border-sky-500/40' },
  { id: 'in_progress', label: 'In Progress', accent: 'border-indigo-500/60' },
  { id: 'in_review', label: 'In Review', accent: 'border-amber-500/60' },
  { id: 'done', label: 'Done', accent: 'border-emerald-500/60' },
];

export function resolveWorkspaceColumns(
  configured?: KanbanColumnConfig[]
): { id: TaskStatus; label: string; accent: string; hidden: boolean }[] {
  const accentMap = new Map(DEFAULT_KANBAN_COLUMNS.map((c) => [c.id, c.accent]));
  if (!configured || configured.length === 0) {
    return DEFAULT_KANBAN_COLUMNS.map((c) => ({ ...c, hidden: false }));
  }
  const result: { id: TaskStatus; label: string; accent: string; hidden: boolean }[] = [];
  const seen = new Set<TaskStatus>();
  for (const col of configured) {
    if (!accentMap.has(col.id) || seen.has(col.id)) continue;
    seen.add(col.id);
    result.push({
      id: col.id,
      label: col.label.trim() || DEFAULT_KANBAN_COLUMNS.find((d) => d.id === col.id)?.label || col.id,
      accent: accentMap.get(col.id) || 'border-slate-700',
      hidden: Boolean(col.hidden),
    });
  }
  for (const def of DEFAULT_KANBAN_COLUMNS) {
    if (!seen.has(def.id)) {
      result.push({ ...def, hidden: false });
    }
  }
  return result;
}

interface Props {
  open: boolean;
  workspace: KanbanWorkspace | null;
  projects: Project[];
  tasks: Task[];
  initialProjectId?: string;
  initialFilterCEL?: string;
  initialGroupByParent?: boolean;
  busy?: boolean;
  onClose: () => void;
  onSave: (payload: {
    id?: string;
    name: string;
    description: string;
    project_id: string;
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
  tasks,
  initialProjectId = '',
  initialFilterCEL = '',
  initialGroupByParent = false,
  busy = false,
  onClose,
  onSave,
  onDelete,
}: Props) {
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [projectId, setProjectId] = useState('');
  const [githubRepo, setGithubRepo] = useState('');
  const [filterCEL, setFilterCEL] = useState('');
  const [groupByParent, setGroupByParent] = useState(false);
  const [columns, setColumns] = useState<KanbanColumnConfig[]>([]);
  const [showCelHelper, setShowCelHelper] = useState(false);

  useEffect(() => {
    if (!open) return;
    if (workspace) {
      setName(workspace.name);
      setDescription(workspace.description || '');
      setProjectId(workspace.project_id || '');
      setGithubRepo(workspace.github_repo || '');
      setFilterCEL(workspace.filter_cel || '');
      setGroupByParent(Boolean(workspace.group_by_parent));
      setColumns(
        resolveWorkspaceColumns(workspace.columns).map((c) => ({
          id: c.id,
          label: c.label,
          hidden: c.hidden,
        }))
      );
    } else {
      setName('');
      setDescription('');
      setProjectId(initialProjectId || '');
      const proj = projects.find((p) => p.id === initialProjectId);
      setGithubRepo(proj?.repo_url || '');
      setFilterCEL(initialFilterCEL || '');
      setGroupByParent(initialGroupByParent);
      setColumns(DEFAULT_KANBAN_COLUMNS.map((c) => ({ id: c.id, label: c.label, hidden: false })));
    }
    setShowCelHelper(false);
  }, [open, workspace, initialProjectId, initialFilterCEL, initialGroupByParent, projects]);

  if (!open) return null;

  const compiled = compileTaskCEL(filterCEL);

  const moveCol = (idx: number, dir: -1 | 1) => {
    const nextIdx = idx + dir;
    if (nextIdx < 0 || nextIdx >= columns.length) return;
    const next = [...columns];
    const tmp = next[idx];
    next[idx] = next[nextIdx];
    next[nextIdx] = tmp;
    setColumns(next);
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!name.trim() || compiled.error) return;
    await onSave({
      id: workspace?.id,
      name: name.trim(),
      description: description.trim(),
      project_id: projectId,
      github_repo: githubRepo.trim(),
      filter_cel: filterCEL.trim(),
      group_by_parent: groupByParent,
      columns,
    });
  };

  return (
    <div
      className="fixed inset-0 z-50 bg-black/70 flex items-center justify-center p-4"
      onClick={onClose}
    >
      <form
        data-testid="kanban-workspace-modal"
        onSubmit={handleSubmit}
        onClick={(e) => e.stopPropagation()}
        className="w-full max-w-2xl max-h-[90dvh] overflow-y-auto bg-slate-900 border border-slate-700 rounded-xl p-5 space-y-4"
      >
        <div className="flex items-center justify-between">
          <h3 className="text-base font-semibold text-white">
            {workspace ? 'Kanban Workspace を編集' : '新規 Kanban Workspace を作成'}
          </h3>
          <button type="button" onClick={onClose} className="p-1 rounded hover:bg-slate-800 text-slate-400">
            <X className="w-4 h-4" />
          </button>
        </div>

        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <div>
            <label className="block text-xs text-slate-400 mb-1">Workspace 名 *</label>
            <input
              required
              data-testid="workspace-name-input"
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="例: Frontend Bugs / Sprint 12"
              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-sm text-white"
            />
          </div>
          <div>
            <label className="block text-xs text-slate-400 mb-1">対象プロジェクト</label>
            <select
              value={projectId}
              onChange={(e) => setProjectId(e.target.value)}
              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-2 text-xs text-slate-200"
            >
              <option value="">すべてのプロジェクト</option>
              {projects.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </div>
        </div>

        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <div>
            <label className="block text-xs text-slate-400 mb-1">説明（任意）</label>
            <input
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              placeholder="このボードの用途..."
              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-200"
            />
          </div>
          <div>
            <label className="block text-xs text-slate-400 mb-1">GitHub リポジトリ（任意）</label>
            <input
              value={githubRepo}
              onChange={(e) => setGithubRepo(e.target.value)}
              placeholder="owner/repo"
              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs font-mono text-slate-200"
            />
          </div>
        </div>

        {/* CEL Filter */}
        <div className="space-y-1.5">
          <div className="flex items-center justify-between">
            <label className="text-xs text-slate-400">タグ / Issue CEL フィルタ</label>
            <button
              type="button"
              onClick={() => setShowCelHelper((v) => !v)}
              className="inline-flex items-center gap-1 text-[11px] text-indigo-300 hover:text-indigo-200"
            >
              <Sparkles className="w-3 h-3" />
              {showCelHelper ? 'CEL自動生成を閉じる' : 'CEL自動生成を使う'}
            </button>
          </div>
          <input
            data-testid="workspace-cel-input"
            value={filterCEL}
            onChange={(e) => setFilterCEL(e.target.value)}
            placeholder='例: "bug" in labels && !("wontfix" in labels)'
            className={`w-full bg-slate-950 border rounded-lg px-3 py-2 text-xs font-mono text-slate-100 ${
              compiled.error ? 'border-rose-500' : 'border-slate-700'
            }`}
          />
          {compiled.error && <div className="text-[11px] text-rose-400">{compiled.error}</div>}
          {showCelHelper && (
            <KanbanCelBuilder tasks={tasks} value={filterCEL} onChange={setFilterCEL} compact />
          )}
        </div>

        <label className="flex items-center gap-2 text-xs text-slate-200 cursor-pointer">
          <input
            type="checkbox"
            data-testid="workspace-group-by-parent-checkbox"
            checked={groupByParent}
            onChange={(e) => setGroupByParent(e.target.checked)}
          />
          デフォルトで親Issue単位の集約表示を有効にする
        </label>

        {/* Column customization (Kanban Board Editing) */}
        <div className="space-y-2 pt-2 border-t border-slate-800">
          <div className="flex items-center justify-between">
            <span className="text-xs font-medium text-slate-300">カラム設定（名前・表示順・表示/非表示）</span>
            <button
              type="button"
              onClick={() =>
                setColumns(DEFAULT_KANBAN_COLUMNS.map((c) => ({ id: c.id, label: c.label, hidden: false })))
              }
              className="inline-flex items-center gap-1 text-[11px] text-slate-400 hover:text-slate-200"
            >
              <RotateCcw className="w-3 h-3" /> デフォルトに戻す
            </button>
          </div>
          <div className="space-y-1.5">
            {columns.map((col, idx) => (
              <div
                key={col.id}
                className="flex items-center gap-2 p-2 rounded-lg bg-slate-950/70 border border-slate-800"
              >
                <span className="text-[11px] font-mono text-slate-500 w-24 shrink-0">{col.id}</span>
                <input
                  data-testid={`workspace-col-label-${col.id}`}
                  value={col.label}
                  onChange={(e) =>
                    setColumns((prev) =>
                      prev.map((c, i) => (i === idx ? { ...c, label: e.target.value } : c))
                    )
                  }
                  className="flex-1 bg-slate-900 border border-slate-700 rounded px-2 py-1 text-xs text-slate-100"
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
                    title="左へ移動"
                  >
                    <ArrowUp className="w-3.5 h-3.5" />
                  </button>
                  <button
                    type="button"
                    disabled={idx === columns.length - 1}
                    onClick={() => moveCol(idx, 1)}
                    className="p-1 rounded hover:bg-slate-800 disabled:opacity-30 text-slate-400"
                    title="右へ移動"
                  >
                    <ArrowDown className="w-3.5 h-3.5" />
                  </button>
                </div>
              </div>
            ))}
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
              disabled={busy || Boolean(compiled.error) || !name.trim()}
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
