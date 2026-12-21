import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  AlertCircle,
  CheckCircle2,
  Cpu,
  Download,
  FolderGit2,
  GitBranch,
  Loader2,
  Lock,
  RefreshCw,
  Search,
  X,
} from 'lucide-react';
import {
  DiscoveredProject,
  DiscoverProjectsResponse,
  ImportProjectsResponse,
  Project,
  apiFetch,
} from '../api/client';
import { DiscoveredProjectStatusFilter, filterDiscoveredProjects } from '../utils/projects';

interface Props {
  open: boolean;
  onClose: () => void;
  onImported: (imported: Project[]) => void;
}

const SOURCE_BADGE: Record<string, { label: string; cls: string }> = {
  agy: { label: 'Antigravity', cls: 'bg-sky-500/15 text-sky-300 border-sky-500/30' },
  codex: { label: 'Codex', cls: 'bg-emerald-500/15 text-emerald-300 border-emerald-500/30' },
  claude: { label: 'Claude Code', cls: 'bg-amber-500/15 text-amber-300 border-amber-500/30' },
};

function itemKey(p: DiscoveredProject): string {
  return `${p.agent_id}::${p.repo_path}`;
}

export function ImportProjectsModal({ open, onClose, onImported }: Props) {
  const [items, setItems] = useState<DiscoveredProject[]>([]);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [searchQuery, setSearchQuery] = useState('');
  const [providerFilter, setProviderFilter] = useState<string>('');
  const [agentFilter, setAgentFilter] = useState<string>('');
  const [statusFilter, setStatusFilter] = useState<DiscoveredProjectStatusFilter>('all');
  const [agentsQueried, setAgentsQueried] = useState(0);
  const [loading, setLoading] = useState(false);
  const [importing, setImporting] = useState(false);
  const [error, setError] = useState('');
  const [warnings, setWarnings] = useState<string[]>([]);
  const [resultMsg, setResultMsg] = useState('');

  const scan = useCallback(async () => {
    setLoading(true);
    setError('');
    setWarnings([]);
    setResultMsg('');
    try {
      const res = await apiFetch<DiscoverProjectsResponse>('/api/v1/projects/discover');
      const list = res.projects || [];
      setItems(list);
      setAgentsQueried(res.agents_queried || 0);
      setWarnings(res.errors || []);
      // Pre-select all new importable projects inside allowed_roots
      const initial = new Set<string>();
      for (const p of list) {
        if (!p.already_imported && p.in_allowed_roots) {
          initial.add(itemKey(p));
        }
      }
      setSelected(initial);
    } catch (e: any) {
      setError(e.message || 'ローカルプロジェクトのスキャンに失敗しました');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (open) {
      setSearchQuery('');
      setProviderFilter('');
      setAgentFilter('');
      setStatusFilter('all');
      scan();
    }
  }, [open, scan]);

  const discoveredAgents = useMemo(() => {
    const map = new Map<string, string>();
    for (const item of items) {
      if (item.agent_id && !map.has(item.agent_id)) {
        map.set(item.agent_id, item.agent_name || item.agent_id);
      }
    }
    return [...map.entries()].map(([id, name]) => ({ id, name }));
  }, [items]);

  const filteredItems = useMemo(() => {
    return filterDiscoveredProjects(items, {
      query: searchQuery,
      providerFilter,
      agentFilter,
      statusFilter,
    });
  }, [items, searchQuery, providerFilter, agentFilter, statusFilter]);

  const hasActiveFilters = Boolean(
    searchQuery.trim() || providerFilter || agentFilter || statusFilter !== 'all'
  );

  const resetFilters = () => {
    setSearchQuery('');
    setProviderFilter('');
    setAgentFilter('');
    setStatusFilter('all');
  };

  const selectableKeys = useMemo(() => {
    return filteredItems
      .filter((p) => !p.already_imported && p.in_allowed_roots)
      .map((p) => itemKey(p));
  }, [filteredItems]);

  const selectedItems = useMemo(() => {
    return items.filter((p) => selected.has(itemKey(p)) && !p.already_imported && p.in_allowed_roots);
  }, [items, selected]);

  const toggleItem = (p: DiscoveredProject) => {
    if (p.already_imported || !p.in_allowed_roots) return;
    const key = itemKey(p);
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  };

  const toggleSelectAll = () => {
    const allSelected = selectableKeys.length > 0 && selectableKeys.every((k) => selected.has(k));
    setSelected((prev) => {
      const next = new Set(prev);
      if (allSelected) {
        for (const k of selectableKeys) next.delete(k);
      } else {
        for (const k of selectableKeys) next.add(k);
      }
      return next;
    });
  };

  const handleImport = async () => {
    if (selectedItems.length === 0) return;
    setImporting(true);
    setError('');
    setResultMsg('');
    try {
      const res = await apiFetch<ImportProjectsResponse>('/api/v1/projects/import', {
        method: 'POST',
        body: JSON.stringify({
          items: selectedItems.map((p) => ({
            agent_id: p.agent_id,
            name: p.name,
            repo_path: p.repo_path,
            repo_url: p.repo_url || '',
            default_branch: p.default_branch || 'main',
            default_provider: p.default_provider || 'agy',
            sources: p.sources || [],
          })),
        }),
      });
      const imported = res.imported || [];
      onImported(imported);
      setResultMsg(`${imported.length} 件のプロジェクトをインポートしました`);
      await scan();
    } catch (e: any) {
      setError(e.message || 'インポートに失敗しました');
    } finally {
      setImporting(false);
    }
  };

  if (!open) return null;

  const allFilteredSelected =
    selectableKeys.length > 0 && selectableKeys.every((k) => selected.has(k));

  return (
    <div
      className="fixed inset-0 z-50 bg-black/70 backdrop-blur-sm flex items-center justify-center p-4"
      onClick={onClose}
    >
      <div
        onClick={(e) => e.stopPropagation()}
        className="w-full max-w-2xl max-h-[88dvh] flex flex-col bg-slate-900 border border-slate-700 rounded-xl shadow-2xl overflow-hidden"
      >
        {/* Header */}
        <div className="px-5 py-4 border-b border-slate-800 flex items-start justify-between gap-3">
          <div className="space-y-1">
            <h3 className="text-base font-semibold text-white flex items-center gap-2">
              <Download className="w-4 h-4 text-indigo-400" />
              Antigravity / Codex プロジェクトをインポート
            </h3>
            <p className="text-xs text-slate-400">
              エージェント接続時に allowed_roots 内のプロジェクトは自動インポートされます。ここでは手動スキャンや再インポートができます。
            </p>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="p-1.5 rounded-lg text-slate-400 hover:text-white hover:bg-slate-800"
            title="閉じる"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        {/* Filter & Rescan bar */}
        <div className="px-5 py-2.5 border-b border-slate-800/80 bg-slate-950/50 space-y-2">
          <div className="flex flex-wrap items-center gap-2">
            <div className="relative flex-1 min-w-[180px]">
              <Search className="w-3.5 h-3.5 text-slate-500 absolute left-2.5 top-1/2 -translate-y-1/2 pointer-events-none" />
              <input
                data-testid="import-projects-search"
                aria-label="インポート候補プロジェクトを検索"
                value={searchQuery}
                onChange={(e) => setSearchQuery(e.target.value)}
                placeholder="名前・パス・リポジトリURL・エージェントで絞り込み..."
                className="w-full bg-slate-900 border border-slate-700 rounded-lg pl-8 pr-7 py-1.5 text-xs text-slate-100 placeholder:text-slate-500 focus:outline-none focus:border-indigo-500"
              />
              {searchQuery && (
                <button
                  type="button"
                  data-testid="import-projects-search-clear"
                  onClick={() => setSearchQuery('')}
                  aria-label="検索をクリア"
                  className="absolute right-2 top-1/2 -translate-y-1/2 text-slate-400 hover:text-white"
                >
                  <X className="w-3.5 h-3.5" />
                </button>
              )}
            </div>

            <select
              data-testid="import-projects-agent-filter"
              aria-label="エージェントで絞り込み"
              value={agentFilter}
              onChange={(e) => setAgentFilter(e.target.value)}
              className="bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs text-slate-200"
            >
              <option value="">All Agents</option>
              {discoveredAgents.map((a) => (
                <option key={a.id} value={a.id}>
                  {a.name}
                </option>
              ))}
            </select>

            <select
              data-testid="import-projects-status-filter"
              aria-label="状態で絞り込み"
              value={statusFilter}
              onChange={(e) => setStatusFilter(e.target.value as DiscoveredProjectStatusFilter)}
              className="bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs text-slate-200"
            >
              <option value="all">すべての状態</option>
              <option value="importable">未インポート (取込可)</option>
              <option value="imported">インポート済み</option>
              <option value="outside_roots">allowed_roots 外</option>
            </select>
          </div>

          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-1.5">
              {[
                ['', 'すべて'],
                ['agy', 'Antigravity'],
                ['codex', 'Codex'],
                ['claude', 'Claude Code'],
              ].map(([id, label]) => (
                <button
                  key={id}
                  type="button"
                  onClick={() => setProviderFilter(id)}
                  className={`px-2.5 py-1 rounded-md text-xs border transition ${
                    providerFilter === id
                      ? 'bg-indigo-600/25 border-indigo-500 text-indigo-100 font-medium'
                      : 'bg-slate-900 border-slate-800 text-slate-400 hover:text-slate-200'
                  }`}
                >
                  {label}
                </button>
              ))}
            </div>

            <div className="flex items-center gap-2">
              {hasActiveFilters && items.length > 0 && (
                <span className="text-[11px] font-mono text-slate-400">
                  {filteredItems.length} / {items.length} 件
                </span>
              )}
              {selectableKeys.length > 0 && (
                <button
                  type="button"
                  onClick={toggleSelectAll}
                  className="text-xs text-indigo-400 hover:text-indigo-300 px-2 py-1"
                >
                  {allFilteredSelected ? '選択解除' : 'すべて選択'}
                </button>
              )}
              <button
                type="button"
                onClick={scan}
                disabled={loading}
                className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 border border-slate-700 text-xs text-slate-200 disabled:opacity-50"
              >
                <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} />
                再スキャン
              </button>
            </div>
          </div>
        </div>

        {/* Body */}
        <div className="flex-1 min-h-0 overflow-y-auto p-5 space-y-2.5">
          {error && (
            <div className="p-2.5 rounded-lg bg-rose-500/10 border border-rose-500/30 text-rose-300 text-xs flex items-center gap-2">
              <AlertCircle className="w-4 h-4 shrink-0" />
              <span>{error}</span>
            </div>
          )}

          {resultMsg && (
            <div className="p-2.5 rounded-lg bg-emerald-500/10 border border-emerald-500/30 text-emerald-300 text-xs flex items-center gap-2">
              <CheckCircle2 className="w-4 h-4 shrink-0" />
              <span>{resultMsg}</span>
            </div>
          )}

          {warnings.length > 0 && (
            <div className="p-2.5 rounded-lg bg-amber-500/10 border border-amber-500/30 text-amber-200 text-xs space-y-0.5">
              {warnings.map((w, idx) => (
                <div key={idx}>{w}</div>
              ))}
            </div>
          )}

          {loading ? (
            <div className="py-12 flex items-center justify-center gap-2 text-xs text-slate-400">
              <Loader2 className="w-4 h-4 animate-spin text-indigo-400" />
              オンラインエージェントからプロジェクトを検出中...
            </div>
          ) : agentsQueried === 0 ? (
            <div className="py-10 text-center space-y-2 text-xs text-slate-400">
              <Cpu className="w-7 h-7 mx-auto text-slate-600" />
              <div>現在オンラインのエージェントがありません。</div>
              <div className="text-[11px] text-slate-500">
                Agents タブからローカルエージェントを接続すると、プロジェクトを自動検出できます。
              </div>
            </div>
          ) : filteredItems.length === 0 ? (
            <div className="py-10 text-center space-y-2 text-xs text-slate-400">
              <FolderGit2 className="w-7 h-7 mx-auto text-slate-600" />
              {items.length > 0 && hasActiveFilters ? (
                <>
                  <div>条件に一致するプロジェクトが見つかりません。</div>
                  <button
                    type="button"
                    data-testid="import-projects-filter-reset"
                    onClick={resetFilters}
                    className="inline-flex items-center gap-1 px-3 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-200 transition"
                  >
                    フィルタをリセット
                  </button>
                </>
              ) : (
                <>
                  <div>検出されたプロジェクトがありません。</div>
                  <div className="text-[11px] text-slate-500">
                    Antigravity (`~/.gemini/config/projects`), Codex (`~/.codex/config.toml`), Claude Code (`~/.claude.json`) をスキャンしました。
                  </div>
                </>
              )}
            </div>
          ) : (
            filteredItems.map((p) => {
              const key = itemKey(p);
              const isChecked = selected.has(key);
              const disabled = p.already_imported || !p.in_allowed_roots;
              return (
                <div
                  key={key}
                  onClick={() => toggleItem(p)}
                  className={`p-3 rounded-xl border transition flex items-start gap-3 ${
                    disabled
                      ? 'bg-slate-950/40 border-slate-800/70 opacity-75 cursor-default'
                      : isChecked
                        ? 'bg-indigo-600/15 border-indigo-500/60 cursor-pointer'
                        : 'bg-slate-950/70 border-slate-800 hover:border-slate-700 cursor-pointer'
                  }`}
                >
                  <input
                    type="checkbox"
                    checked={p.already_imported ? true : isChecked}
                    disabled={disabled}
                    onChange={() => toggleItem(p)}
                    onClick={(e) => e.stopPropagation()}
                    className="mt-1 rounded border-slate-600 bg-slate-900 text-indigo-500 focus:ring-indigo-500"
                  />

                  <div className="min-w-0 flex-1 space-y-1">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="text-sm font-medium text-slate-100 truncate">{p.name}</span>
                      {(p.sources || []).map((src) => {
                        const meta = SOURCE_BADGE[src] || {
                          label: src,
                          cls: 'bg-slate-800 text-slate-300 border-slate-700',
                        };
                        return (
                          <span
                            key={src}
                            className={`text-[10px] px-1.5 py-0.5 rounded border font-medium ${meta.cls}`}
                          >
                            {meta.label}
                          </span>
                        );
                      })}
                      {p.already_imported && (
                        <span className="inline-flex items-center gap-1 text-[10px] px-1.5 py-0.5 rounded bg-emerald-500/15 text-emerald-300 border border-emerald-500/30">
                          <CheckCircle2 className="w-3 h-3" /> インポート済み
                        </span>
                      )}
                      {!p.already_imported && !p.in_allowed_roots && (
                        <span
                          className="inline-flex items-center gap-1 text-[10px] px-1.5 py-0.5 rounded bg-amber-500/15 text-amber-300 border border-amber-500/30"
                          title="エージェントの --roots (allowed_roots) に含まれていないため自動インポート対象外です"
                        >
                          <Lock className="w-3 h-3" /> allowed_roots 外
                        </span>
                      )}
                    </div>

                    <div className="text-xs font-mono text-slate-400 truncate" title={p.repo_path}>
                      {p.repo_path}
                    </div>

                    <div className="flex flex-wrap items-center gap-3 text-[11px] text-slate-500">
                      <span className="inline-flex items-center gap-1">
                        <Cpu className="w-3 h-3" /> {p.agent_name}
                      </span>
                      {p.is_git_repo && (
                        <span className="inline-flex items-center gap-1 text-indigo-300/90 font-mono">
                          <GitBranch className="w-3 h-3" /> {p.default_branch || 'main'}
                        </span>
                      )}
                      {p.repo_url && (
                        <span className="truncate max-w-[260px] font-mono" title={p.repo_url}>
                          {p.repo_url}
                        </span>
                      )}
                    </div>
                  </div>
                </div>
              );
            })
          )}
        </div>

        {/* Footer */}
        <div className="px-5 py-3.5 border-t border-slate-800 bg-slate-950/60 flex items-center justify-between gap-3">
          <div className="text-[11px] text-slate-500">
            {agentsQueried > 0 && `${agentsQueried} 台のエージェントから ${items.length} 件を検出`}
          </div>
          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={onClose}
              className="px-3 py-1.5 text-xs text-slate-400 hover:text-slate-200"
            >
              閉じる
            </button>
            <button
              type="button"
              onClick={handleImport}
              disabled={importing || selectedItems.length === 0}
              className="inline-flex items-center gap-1.5 px-4 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 disabled:opacity-40 text-white text-xs font-medium transition"
            >
              {importing ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Download className="w-3.5 h-3.5" />}
              <span>
                {selectedItems.length > 0
                  ? `${selectedItems.length} 件をインポート`
                  : 'インポート対象なし'}
              </span>
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}
