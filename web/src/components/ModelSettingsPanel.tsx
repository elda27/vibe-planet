import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  AlertTriangle,
  CheckCircle2,
  Cpu,
  Eye,
  EyeOff,
  Filter,
  Plus,
  RefreshCw,
  RotateCcw,
  Save,
  Search,
  Sparkles,
  Trash2,
  X,
} from 'lucide-react';
import {
  Agent,
  ModelFilterMode,
  ProviderModel,
  ProviderModelFilter,
  UserModelSettings,
  UserSettingsResponse,
  apiFetch,
} from '../api/client';
import {
  FALLBACK_MODELS,
  MODEL_PROVIDERS,
  defaultProviderModelFilter,
  defaultUserModelSettings,
  fetchAgentProviderModels,
  getCachedAgentProviderModels,
  getProviderModelFilter,
  isModelVisibleByFilter,
  isProviderModelFilterActive,
  matchesModelPattern,
  matchesModelSearchQuery,
  normalizeProviderModelFilter,
  normalizeUserModelSettings,
  setUserModelSettingsCache,
} from '../utils/models';

interface Props {
  agents: Agent[];
  onSettingsChanged?: (settings: UserModelSettings) => void;
}

function parsePatternLines(raw: string): string[] {
  const out: string[] = [];
  const seen = new Set<string>();
  for (const line of raw.split(/\r?\n/)) {
    const trimmed = line.trim();
    if (!trimmed) continue;
    const lk = trimmed.toLowerCase();
    if (seen.has(lk)) continue;
    seen.add(lk);
    out.push(trimmed);
  }
  return out;
}

export function ModelSettingsPanel({ agents, onSettingsChanged }: Props) {
  const [settings, setSettings] = useState<UserModelSettings>(() => defaultUserModelSettings());
  const [loadingSettings, setLoadingSettings] = useState(true);
  const [saving, setSaving] = useState(false);
  const [saveMsg, setSaveMsg] = useState('');
  const [saveErr, setSaveErr] = useState('');

  const [selectedProvider, setSelectedProvider] = useState<string>('agy');
  const [selectedAgentId, setSelectedAgentId] = useState<string>('');
  const [modelsByProvider, setModelsByProvider] = useState<Record<string, ProviderModel[]>>({});
  const [sourceByProvider, setSourceByProvider] = useState<Record<string, string>>({});
  const [modelsLoading, setModelsLoading] = useState(false);

  const [searchQuery, setSearchQuery] = useState('');
  const [visibilityTab, setVisibilityTab] = useState<'all' | 'visible' | 'hidden'>('all');
  const [manualModelDraft, setManualModelDraft] = useState('');
  const [patternDrafts, setPatternDrafts] = useState<Record<string, string>>({});

  const activeAgents = useMemo(() => agents.filter((a) => a.status !== 'revoked'), [agents]);

  const effectiveAgentId = useMemo(() => {
    if (selectedAgentId && activeAgents.some((a) => a.id === selectedAgentId)) {
      return selectedAgentId;
    }
    const onlineSupporting = activeAgents.find(
      (a) => a.status === 'online' && Array.isArray(a.providers) && a.providers.includes(selectedProvider)
    );
    if (onlineSupporting) return onlineSupporting.id;
    const onlineAny = activeAgents.find((a) => a.status === 'online');
    if (onlineAny) return onlineAny.id;
    return activeAgents[0]?.id || '';
  }, [selectedAgentId, activeAgents, selectedProvider]);

  const loadSettings = useCallback(async () => {
    setLoadingSettings(true);
    setSaveErr('');
    try {
      const res = await apiFetch<UserSettingsResponse>('/api/v1/settings/user');
      const normalized = normalizeUserModelSettings(res.models);
      setSettings(normalized);
      setUserModelSettingsCache(normalized);
      const nextDrafts: Record<string, string> = {};
      for (const [prov, filter] of Object.entries(normalized.providers)) {
        nextDrafts[`${prov}:allowlist`] = (filter.include_patterns || []).join('\n');
        nextDrafts[`${prov}:denylist`] = (filter.exclude_patterns || []).join('\n');
      }
      setPatternDrafts(nextDrafts);
    } catch (e: any) {
      setSaveErr(e?.message || 'モデル表示設定の読み込みに失敗しました');
    } finally {
      setLoadingSettings(false);
    }
  }, []);

  useEffect(() => {
    loadSettings();
  }, [loadSettings]);

  const loadModelsForProvider = useCallback(
    async (provider: string, agentId: string, refresh = false) => {
      const fallback = FALLBACK_MODELS[provider] || [];
      if (!agentId) {
        setModelsByProvider((prev) => ({ ...prev, [provider]: fallback }));
        setSourceByProvider((prev) => ({ ...prev, [provider]: 'fallback' }));
        return;
      }
      if (!refresh) {
        const cached = getCachedAgentProviderModels(agentId, provider);
        if (cached) {
          setModelsByProvider((prev) => ({ ...prev, [provider]: cached.models }));
          setSourceByProvider((prev) => ({ ...prev, [provider]: cached.source }));
          return;
        }
      }
      setModelsLoading(true);
      try {
        const res = await fetchAgentProviderModels(agentId, provider, refresh);
        setModelsByProvider((prev) => ({ ...prev, [provider]: res.models }));
        setSourceByProvider((prev) => ({ ...prev, [provider]: res.source }));
      } finally {
        setModelsLoading(false);
      }
    },
    []
  );

  useEffect(() => {
    loadModelsForProvider(selectedProvider, effectiveAgentId, false);
  }, [selectedProvider, effectiveAgentId, loadModelsForProvider]);

  const currentFilter = useMemo(
    () => getProviderModelFilter(settings, selectedProvider),
    [settings, selectedProvider]
  );

  const updateProviderFilter = useCallback(
    (provider: string, updater: (prev: ProviderModelFilter) => ProviderModelFilter) => {
      setSaveMsg('');
      setSettings((prev) => {
        const existing = getProviderModelFilter(prev, provider);
        const updated = normalizeProviderModelFilter(updater(existing));
        const nextProviders = { ...prev.providers };
        if (
          updated.mode === 'all' &&
          (updated.allowed_models?.length || 0) === 0 &&
          (updated.hidden_models?.length || 0) === 0 &&
          (updated.include_patterns?.length || 0) === 0 &&
          (updated.exclude_patterns?.length || 0) === 0
        ) {
          delete nextProviders[provider];
        } else {
          nextProviders[provider] = updated;
        }
        return { providers: nextProviders };
      });
    },
    []
  );

  const discoveredModels = useMemo(
    () => modelsByProvider[selectedProvider] || FALLBACK_MODELS[selectedProvider] || [],
    [modelsByProvider, selectedProvider]
  );

  // Combine discovered models with any custom IDs already referenced in allowed_models / hidden_models
  const combinedModels = useMemo(() => {
    const out: Array<{ model: ProviderModel; isCustomEntry: boolean }> = discoveredModels.map((m) => ({
      model: m,
      isCustomEntry: false,
    }));
    const seen = new Set(discoveredModels.map((m) => m.id.toLowerCase()));
    const extraIds = [
      ...(currentFilter.allowed_models || []),
      ...(currentFilter.hidden_models || []),
    ];
    for (const id of extraIds) {
      const lk = id.toLowerCase();
      if (seen.has(lk)) continue;
      seen.add(lk);
      out.push({
        model: { id, name: id },
        isCustomEntry: true,
      });
    }
    return out;
  }, [discoveredModels, currentFilter]);

  const visibleCount = useMemo(
    () => combinedModels.filter((entry) => isModelVisibleByFilter(entry.model, currentFilter)).length,
    [combinedModels, currentFilter]
  );

  const filteredEntries = useMemo(() => {
    return combinedModels.filter((entry) => {
      if (searchQuery.trim() && !matchesModelSearchQuery(entry.model, searchQuery)) {
        return false;
      }
      if (visibilityTab === 'visible') {
        return isModelVisibleByFilter(entry.model, currentFilter);
      }
      if (visibilityTab === 'hidden') {
        return !isModelVisibleByFilter(entry.model, currentFilter);
      }
      return true;
    });
  }, [combinedModels, searchQuery, visibilityTab, currentFilter]);

  const handleSetMode = (mode: ModelFilterMode) => {
    updateProviderFilter(selectedProvider, (prev) => ({
      ...prev,
      mode,
    }));
  };

  const handleToggleModelVisibility = (modelId: string, wantVisible: boolean) => {
    const idLower = modelId.toLowerCase();
    updateProviderFilter(selectedProvider, (prev) => {
      if (prev.mode === 'all') {
        if (wantVisible) return prev;
        // Intuitive shortcut: unchecking a model in "all" mode switches to denylist and hides it
        return {
          ...prev,
          mode: 'denylist',
          hidden_models: [...(prev.hidden_models || []).filter((x) => x.toLowerCase() !== idLower), modelId],
        };
      }
      if (prev.mode === 'allowlist') {
        const nextAllowed = wantVisible
          ? [...(prev.allowed_models || []).filter((x) => x.toLowerCase() !== idLower), modelId]
          : (prev.allowed_models || []).filter((x) => x.toLowerCase() !== idLower);
        return {
          ...prev,
          allowed_models: nextAllowed,
        };
      }
      // denylist
      const nextHidden = wantVisible
        ? (prev.hidden_models || []).filter((x) => x.toLowerCase() !== idLower)
        : [...(prev.hidden_models || []).filter((x) => x.toLowerCase() !== idLower), modelId];
      return {
        ...prev,
        hidden_models: nextHidden,
      };
    });
  };

  const handleBulkVisibility = (wantVisible: boolean) => {
    const targetIds = filteredEntries.map((e) => e.model.id);
    if (targetIds.length === 0) return;
    const targetLower = new Set(targetIds.map((id) => id.toLowerCase()));

    updateProviderFilter(selectedProvider, (prev) => {
      if (prev.mode === 'all') {
        if (wantVisible) return prev;
        return {
          ...prev,
          mode: 'denylist',
          hidden_models: [
            ...(prev.hidden_models || []).filter((x) => !targetLower.has(x.toLowerCase())),
            ...targetIds,
          ],
        };
      }
      if (prev.mode === 'allowlist') {
        if (wantVisible) {
          const existing = prev.allowed_models || [];
          const existingLower = new Set(existing.map((x) => x.toLowerCase()));
          const additions = targetIds.filter((id) => !existingLower.has(id.toLowerCase()));
          return { ...prev, allowed_models: [...existing, ...additions] };
        }
        return {
          ...prev,
          allowed_models: (prev.allowed_models || []).filter((x) => !targetLower.has(x.toLowerCase())),
        };
      }
      // denylist
      if (wantVisible) {
        return {
          ...prev,
          hidden_models: (prev.hidden_models || []).filter((x) => !targetLower.has(x.toLowerCase())),
        };
      }
      const existing = prev.hidden_models || [];
      const existingLower = new Set(existing.map((x) => x.toLowerCase()));
      const additions = targetIds.filter((id) => !existingLower.has(id.toLowerCase()));
      return { ...prev, hidden_models: [...existing, ...additions] };
    });
  };

  const handleResetProvider = () => {
    setPatternDrafts((prev) => ({
      ...prev,
      [`${selectedProvider}:allowlist`]: '',
      [`${selectedProvider}:denylist`]: '',
    }));
    updateProviderFilter(selectedProvider, () => defaultProviderModelFilter());
  };

  const handleRemoveCustomEntry = (modelId: string) => {
    const idLower = modelId.toLowerCase();
    updateProviderFilter(selectedProvider, (prev) => ({
      ...prev,
      allowed_models: (prev.allowed_models || []).filter((x) => x.toLowerCase() !== idLower),
      hidden_models: (prev.hidden_models || []).filter((x) => x.toLowerCase() !== idLower),
    }));
  };

  const handleAddManualModel = () => {
    const trimmed = manualModelDraft.trim();
    if (!trimmed) return;
    const idLower = trimmed.toLowerCase();
    updateProviderFilter(selectedProvider, (prev) => {
      if (prev.mode === 'denylist') {
        return {
          ...prev,
          hidden_models: [...(prev.hidden_models || []).filter((x) => x.toLowerCase() !== idLower), trimmed],
        };
      }
      return {
        ...prev,
        mode: 'allowlist',
        allowed_models: [...(prev.allowed_models || []).filter((x) => x.toLowerCase() !== idLower), trimmed],
      };
    });
    setManualModelDraft('');
  };

  const patternDraftKey =
    currentFilter.mode === 'allowlist'
      ? `${selectedProvider}:allowlist`
      : currentFilter.mode === 'denylist'
        ? `${selectedProvider}:denylist`
        : '';

  const currentPatternText = patternDraftKey
    ? patternDrafts[patternDraftKey] ??
      (currentFilter.mode === 'allowlist'
        ? (currentFilter.include_patterns || []).join('\n')
        : (currentFilter.exclude_patterns || []).join('\n'))
    : '';

  const handlePatternTextChange = (raw: string) => {
    if (!patternDraftKey) return;
    setPatternDrafts((prev) => ({ ...prev, [patternDraftKey]: raw }));
    const parsed = parsePatternLines(raw);
    updateProviderFilter(selectedProvider, (prev) =>
      prev.mode === 'allowlist'
        ? { ...prev, include_patterns: parsed }
        : { ...prev, exclude_patterns: parsed }
    );
  };

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    setSaving(true);
    setSaveMsg('');
    setSaveErr('');
    try {
      const normalized = normalizeUserModelSettings(settings);
      const res = await apiFetch<UserSettingsResponse>('/api/v1/settings/user', {
        method: 'PUT',
        body: JSON.stringify({ models: normalized }),
      });
      const saved = normalizeUserModelSettings(res.models || normalized);
      setSettings(saved);
      setUserModelSettingsCache(saved);
      onSettingsChanged?.(saved);
      setSaveMsg('表示モデル設定を保存しました。モデル選択メニューに即時反映されます。');
    } catch (err: any) {
      setSaveErr(err?.message || '表示モデル設定の保存に失敗しました');
    } finally {
      setSaving(false);
    }
  };

  const renderProviderBadge = (providerId: string) => {
    const f = getProviderModelFilter(settings, providerId);
    if (!isProviderModelFilterActive(f)) return null;
    if (f.mode === 'allowlist') {
      const count = (f.allowed_models?.length || 0) + (f.include_patterns?.length || 0);
      return (
        <span className="text-[10px] font-mono px-1.5 py-0.2 rounded-full bg-indigo-500/20 border border-indigo-400/40 text-indigo-200">
          {count > 0 ? `${count}件絞込` : '0件'}
        </span>
      );
    }
    const count = (f.hidden_models?.length || 0) + (f.exclude_patterns?.length || 0);
    return (
      <span className="text-[10px] font-mono px-1.5 py-0.2 rounded-full bg-amber-500/20 border border-amber-400/40 text-amber-200">
        {count}件除外
      </span>
    );
  };

  const providerSource = sourceByProvider[selectedProvider] || 'fallback';
  const allowlistEmptyWarning =
    currentFilter.mode === 'allowlist' &&
    (currentFilter.allowed_models?.length || 0) === 0 &&
    (currentFilter.include_patterns?.length || 0) === 0;

  return (
    <form onSubmit={handleSave} data-testid="model-settings-panel" className="space-y-5">
      <div className="bg-slate-900/60 border border-slate-800 rounded-xl p-5 space-y-4">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h2 className="text-sm font-semibold text-white flex items-center gap-2">
              <Sparkles className="w-4 h-4 text-indigo-400" />
              表示モデルの絞り込み設定
            </h2>
            <p className="text-xs text-slate-400 mt-1">
              チャット・Kanban・ワークスペースのモデル選択に表示するモデルをプロバイダーごとに絞り込めます。
              現在選択中のモデルやカスタムモデル入力、一時的な「すべて表示」は引き続き利用できます。
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {activeAgents.length > 0 && (
              <div className="inline-flex items-center gap-1.5 px-2 py-1 rounded-lg bg-slate-950 border border-slate-800 text-[11px] text-slate-300">
                <Cpu className="w-3.5 h-3.5 text-slate-500" />
                <select
                  aria-label="モデル取得元エージェント"
                  value={effectiveAgentId}
                  onChange={(e) => setSelectedAgentId(e.target.value)}
                  className="bg-transparent text-xs text-slate-200 focus:outline-none"
                >
                  {activeAgents.map((a) => (
                    <option key={a.id} value={a.id} className="bg-slate-950">
                      {a.name} ({a.status})
                    </option>
                  ))}
                </select>
              </div>
            )}
            <button
              type="button"
              onClick={() => loadModelsForProvider(selectedProvider, effectiveAgentId, true)}
              disabled={modelsLoading}
              className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg bg-slate-950 hover:bg-slate-800 border border-slate-700 text-xs text-slate-200 disabled:opacity-50"
            >
              <RefreshCw className={`w-3.5 h-3.5 ${modelsLoading ? 'animate-spin text-indigo-400' : ''}`} />
              <span>モデル再取得</span>
            </button>
          </div>
        </div>

        {saveErr && (
          <div className="p-3 rounded-lg bg-rose-500/10 border border-rose-500/35 text-rose-200 text-xs flex items-center gap-2">
            <AlertTriangle className="w-4 h-4 shrink-0 text-rose-400" />
            <span>{saveErr}</span>
          </div>
        )}
        {saveMsg && (
          <div
            data-testid="model-settings-saved"
            className="p-3 rounded-lg bg-emerald-500/10 border border-emerald-500/35 text-emerald-200 text-xs flex items-center gap-2"
          >
            <CheckCircle2 className="w-4 h-4 shrink-0 text-emerald-400" />
            <span>{saveMsg}</span>
          </div>
        )}

        {/* Provider tabs */}
        <div className="flex flex-wrap gap-1.5 pt-1">
          {MODEL_PROVIDERS.map((p) => {
            const active = selectedProvider === p.id;
            return (
              <button
                key={p.id}
                type="button"
                data-testid={`model-settings-provider-${p.id}`}
                onClick={() => {
                  setSelectedProvider(p.id);
                  setSearchQuery('');
                  setVisibilityTab('all');
                }}
                className={`inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg border text-xs transition ${
                  active
                    ? 'bg-indigo-600/20 border-indigo-500 text-white font-medium'
                    : 'bg-slate-950/60 border-slate-800 text-slate-300 hover:border-slate-700 hover:text-white'
                }`}
              >
                <span>{p.label}</span>
                {renderProviderBadge(p.id)}
              </button>
            );
          })}
        </div>

        {/* Mode selector for selected provider */}
        <div className="space-y-2 pt-1">
          <div className="flex items-center justify-between gap-2">
            <label className="text-xs font-medium text-slate-300 flex items-center gap-1.5">
              <Filter className="w-3.5 h-3.5 text-indigo-400" />
              絞り込み方式（{MODEL_PROVIDERS.find((p) => p.id === selectedProvider)?.label || selectedProvider}）
            </label>
            <span className="text-[11px] font-mono text-slate-400">
              取得元: {providerSource}
            </span>
          </div>

          <div className="grid grid-cols-1 md:grid-cols-3 gap-2.5">
            {(
              [
                {
                  id: 'all',
                  title: 'すべて表示',
                  desc: '絞り込みを行わず、取得されたすべてのモデルを表示します。',
                },
                {
                  id: 'allowlist',
                  title: '選択したモデルのみ表示',
                  desc: 'チェックしたモデル（または許可パターン一致）だけを表示します。',
                },
                {
                  id: 'denylist',
                  title: '除外したモデルを非表示',
                  desc: 'チェックを外したモデル（または除外パターン一致）を非表示にします。',
                },
              ] as { id: ModelFilterMode; title: string; desc: string }[]
            ).map((opt) => (
              <button
                key={opt.id}
                type="button"
                data-testid={`model-filter-mode-${opt.id}`}
                onClick={() => handleSetMode(opt.id)}
                className={`p-3 rounded-xl border text-left transition ${
                  currentFilter.mode === opt.id
                    ? 'bg-indigo-600/20 border-indigo-500 text-white'
                    : 'bg-slate-950/60 border-slate-800 text-slate-300 hover:border-slate-700'
                }`}
              >
                <div className="text-xs font-semibold">{opt.title}</div>
                <div className="text-[11px] text-slate-400 mt-0.5">{opt.desc}</div>
              </button>
            ))}
          </div>
        </div>

        {allowlistEmptyWarning && (
          <div className="p-2.5 rounded-lg bg-amber-500/10 border border-amber-500/35 text-amber-200 text-xs flex items-center gap-2">
            <AlertTriangle className="w-4 h-4 shrink-0 text-amber-400" />
            <span>
              表示対象が 0 件になっています。下の一覧から表示したいモデルをチェックするか、表示パターンを入力してください。
            </span>
          </div>
        )}

        {/* Search & Bulk Actions */}
        <div className="space-y-2.5 pt-1">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="relative flex-1 min-w-[200px]">
              <Search className="w-3.5 h-3.5 text-slate-500 absolute left-2.5 top-1/2 -translate-y-1/2 pointer-events-none" />
              <input
                type="text"
                data-testid="model-settings-search"
                aria-label="設定内モデル検索"
                value={searchQuery}
                onChange={(e) => setSearchQuery(e.target.value)}
                placeholder="モデル名・IDで検索して絞り込み..."
                className="w-full bg-slate-950 border border-slate-700 rounded-lg pl-8 pr-7 py-1.5 text-xs text-slate-100 placeholder:text-slate-500 focus:outline-none focus:border-indigo-500"
              />
              {searchQuery && (
                <button
                  type="button"
                  onClick={() => setSearchQuery('')}
                  aria-label="検索をクリア"
                  className="absolute right-2 top-1/2 -translate-y-1/2 text-slate-400 hover:text-white"
                >
                  <X className="w-3 h-3" />
                </button>
              )}
            </div>

            <div className="flex flex-wrap items-center gap-1.5">
              <div className="inline-flex rounded-lg border border-slate-800 bg-slate-950 p-0.5 text-[11px]">
                {(
                  [
                    ['all', 'すべて'],
                    ['visible', '表示のみ'],
                    ['hidden', '非表示のみ'],
                  ] as const
                ).map(([tabId, label]) => (
                  <button
                    key={tabId}
                    type="button"
                    onClick={() => setVisibilityTab(tabId)}
                    className={`px-2 py-1 rounded-md transition ${
                      visibilityTab === tabId
                        ? 'bg-indigo-600/30 text-indigo-200 font-medium'
                        : 'text-slate-400 hover:text-slate-200'
                    }`}
                  >
                    {label}
                  </button>
                ))}
              </div>

              <span
                data-testid="model-settings-visible-summary"
                className="text-[11px] font-mono px-2 py-1 rounded-lg bg-slate-950 border border-slate-800 text-slate-300"
              >
                表示予定: {visibleCount} / {combinedModels.length}
              </span>
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-2 text-[11px]">
            <button
              type="button"
              data-testid="model-settings-select-visible"
              onClick={() => handleBulkVisibility(true)}
              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-slate-950 hover:bg-slate-800 border border-slate-700 text-slate-200 transition"
            >
              <Eye className="w-3 h-3 text-emerald-400" />
              表示中をすべて ON
            </button>
            <button
              type="button"
              data-testid="model-settings-deselect-visible"
              onClick={() => handleBulkVisibility(false)}
              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-slate-950 hover:bg-slate-800 border border-slate-700 text-slate-200 transition"
            >
              <EyeOff className="w-3 h-3 text-slate-400" />
              表示中をすべて OFF
            </button>
            {isProviderModelFilterActive(currentFilter) && (
              <button
                type="button"
                data-testid="model-settings-reset-provider"
                onClick={handleResetProvider}
                className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-slate-950 hover:bg-slate-800 border border-slate-700 text-slate-300 hover:text-white transition"
              >
                <RotateCcw className="w-3 h-3" />
                このプロバイダーをリセット
              </button>
            )}
          </div>
        </div>

        {/* Model list */}
        <div className="rounded-xl border border-slate-800 bg-slate-950/60 divide-y divide-slate-800/70 max-h-80 overflow-y-auto">
          {loadingSettings ? (
            <div className="p-6 text-center text-xs text-slate-400">設定を読み込み中...</div>
          ) : filteredEntries.length === 0 ? (
            <div className="p-6 text-center text-xs text-slate-500 space-y-1">
              <div>
                {combinedModels.length === 0
                  ? 'このプロバイダーのモデル一覧がまだ取得されていません。下の「モデルIDを手動追加」または「パターン指定」から登録できます。'
                  : '条件に一致するモデルがありません。'}
              </div>
              {(searchQuery || visibilityTab !== 'all') && (
                <button
                  type="button"
                  onClick={() => {
                    setSearchQuery('');
                    setVisibilityTab('all');
                  }}
                  className="text-indigo-400 hover:text-indigo-300 underline"
                >
                  絞り込みをクリア
                </button>
              )}
            </div>
          ) : (
            filteredEntries.map(({ model: m, isCustomEntry }) => {
              const visible = isModelVisibleByFilter(m, currentFilter);
              const matchedIncludePattern =
                currentFilter.mode === 'allowlist' &&
                (currentFilter.include_patterns || []).some((p) => matchesModelPattern(m, p));
              const matchedExcludePattern =
                currentFilter.mode === 'denylist' &&
                (currentFilter.exclude_patterns || []).some((p) => matchesModelPattern(m, p));
              const patternControlled = matchedIncludePattern || matchedExcludePattern;

              return (
                <label
                  key={m.id}
                  data-testid={`model-settings-item-${m.id}`}
                  title={
                    patternControlled
                      ? 'パターン設定により表示/非表示が制御されています（変更するには下のパターン欄を編集してください）'
                      : undefined
                  }
                  className={`flex items-center justify-between gap-3 px-3.5 py-2.5 transition ${
                    patternControlled ? 'bg-slate-900/30 cursor-default' : 'hover:bg-slate-900/70 cursor-pointer'
                  }`}
                >
                  <div className="flex items-start gap-2.5 min-w-0 flex-1">
                    <input
                      type="checkbox"
                      data-testid={`model-settings-checkbox-${m.id}`}
                      checked={visible}
                      disabled={patternControlled}
                      onChange={(e) => handleToggleModelVisibility(m.id, e.target.checked)}
                      className="mt-0.5 rounded border-slate-600 bg-slate-900 text-indigo-500 focus:ring-indigo-500 disabled:opacity-60 disabled:cursor-not-allowed"
                    />
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className={`text-xs font-medium ${visible ? 'text-slate-100' : 'text-slate-500 line-through'}`}>
                          {m.name}
                        </span>
                        {m.is_default && (
                          <span className="text-[10px] px-1.5 py-0.2 rounded bg-indigo-500/15 border border-indigo-500/30 text-indigo-300">
                            Default
                          </span>
                        )}
                        {isCustomEntry && (
                          <span className="text-[10px] px-1.5 py-0.2 rounded bg-slate-800 border border-slate-700 text-slate-300">
                            手動追加
                          </span>
                        )}
                        {matchedIncludePattern && (
                          <span className="text-[10px] px-1.5 py-0.2 rounded bg-emerald-500/15 border border-emerald-500/30 text-emerald-300">
                            表示パターン一致
                          </span>
                        )}
                        {matchedExcludePattern && (
                          <span className="text-[10px] px-1.5 py-0.2 rounded bg-rose-500/15 border border-rose-500/30 text-rose-300">
                            除外パターン一致
                          </span>
                        )}
                      </div>
                      <div className="text-[11px] font-mono text-slate-400 truncate">
                        {m.id}
                        {m.description ? ` — ${m.description}` : ''}
                      </div>
                    </div>
                  </div>

                  <div className="flex items-center gap-2 shrink-0">
                    <span
                      className={`text-[10px] px-2 py-0.5 rounded-full border ${
                        visible
                          ? 'bg-emerald-500/10 border-emerald-500/30 text-emerald-300'
                          : 'bg-slate-900 border-slate-700 text-slate-500'
                      }`}
                    >
                      {visible ? '表示' : '非表示'}
                    </span>
                    {isCustomEntry && (
                      <button
                        type="button"
                        onClick={(e) => {
                          e.preventDefault();
                          handleRemoveCustomEntry(m.id);
                        }}
                        aria-label={`${m.id} を削除`}
                        className="p-1 rounded text-slate-500 hover:text-rose-400 hover:bg-rose-950/50"
                      >
                        <Trash2 className="w-3.5 h-3.5" />
                      </button>
                    )}
                  </div>
                </label>
              );
            })
          )}
        </div>

        {/* Manual Model ID Add + Pattern Rules */}
        <div className="grid grid-cols-1 md:grid-cols-2 gap-4 pt-1">
          <div className="space-y-1.5">
            <label className="block text-xs font-medium text-slate-300">
              モデルIDを手動追加（オフライン時・一覧外モデル向け）
            </label>
            <div className="flex items-center gap-2">
              <input
                type="text"
                data-testid="model-settings-manual-id-input"
                value={manualModelDraft}
                onChange={(e) => setManualModelDraft(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    e.preventDefault();
                    handleAddManualModel();
                  }
                }}
                placeholder="例: claude-sonnet-4.6 / anthropic/claude-opus-4"
                className="flex-1 bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs font-mono text-slate-100 placeholder:text-slate-500 focus:outline-none focus:border-indigo-500"
              />
              <button
                type="button"
                data-testid="model-settings-manual-add-btn"
                onClick={handleAddManualModel}
                className="inline-flex items-center gap-1 px-3 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 border border-slate-700 text-xs text-slate-200 shrink-0"
              >
                <Plus className="w-3.5 h-3.5" />
                追加
              </button>
            </div>
            <p className="text-[11px] text-slate-500">
              {currentFilter.mode === 'denylist'
                ? '追加したモデルIDは非表示リストに登録されます。'
                : '追加したモデルIDは表示許可リストに登録されます（すべて表示モードの場合は「選択したモデルのみ表示」へ切り替わります）。'}
            </p>
          </div>

          {currentFilter.mode !== 'all' && (
            <div className="space-y-1.5">
              <label className="block text-xs font-medium text-slate-300">
                {currentFilter.mode === 'allowlist'
                  ? '表示パターン（任意・1行に1パターン）'
                  : '除外パターン（任意・1行に1パターン）'}
              </label>
              <textarea
                rows={3}
                data-testid="model-settings-patterns-input"
                value={currentPatternText}
                onChange={(e) => handlePatternTextChange(e.target.value)}
                placeholder={'claude-*\ngpt-5*\nanthropic/*'}
                className="w-full bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs font-mono text-slate-100 placeholder:text-slate-500 focus:outline-none focus:border-indigo-500"
              />
              <p className="text-[11px] text-slate-500">
                ワイルドカード（<code className="font-mono text-slate-300">*</code>,{' '}
                <code className="font-mono text-slate-300">?</code>）または部分一致テキストで指定できます（大文字小文字区別なし）。
              </p>
            </div>
          )}
        </div>
      </div>

      <div className="flex justify-end">
        <button
          type="submit"
          data-testid="model-settings-save"
          disabled={saving}
          className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-500 disabled:opacity-50 text-white text-xs font-medium transition shadow-sm"
        >
          <Save className="w-3.5 h-3.5" />
          <span>{saving ? '保存中...' : '表示モデル設定を保存'}</span>
        </button>
      </div>
    </form>
  );
}
