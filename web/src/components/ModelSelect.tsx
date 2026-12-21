import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowLeft,
  Check,
  ChevronDown,
  ChevronRight,
  Eye,
  EyeOff,
  Gauge,
  RefreshCw,
  Search,
  SlidersHorizontal,
  Sparkles,
  X,
} from 'lucide-react';
import { ProviderModel } from '../api/client';
import {
  EFFORT_DESCRIPTIONS,
  FALLBACK_MODELS,
  applyProviderModelFilter,
  fetchAgentProviderModels,
  formatEffortLabel,
  getCachedAgentProviderModels,
  matchesModelSearchQuery,
  normalizeEffortValue,
  normalizeModelProvider,
  splitAgyModelAndEffort,
  useUserModelSettings,
} from '../utils/models';
import { matchesSearchTokens, splitSearchTokens } from '../utils/projects';

export {
  formatEffortLabel,
  normalizeEffortValue,
  normalizeModelProvider,
  splitAgyModelAndEffort,
};

interface Props {
  provider?: string;
  agentId?: string;
  value: string;
  effort?: string;
  onChange: (model: string, effort: string) => void;
  onOpenModelSettings?: () => void;
  openTrigger?: number;
  className?: string;
}

export function ModelSelect({
  provider,
  agentId,
  value,
  effort = '',
  onChange,
  onOpenModelSettings,
  openTrigger = 0,
  className = '',
}: Props) {
  const normProvider = normalizeModelProvider(provider);
  const userModelSettings = useUserModelSettings();

  const [models, setModels] = useState<ProviderModel[]>(() => FALLBACK_MODELS[normProvider] || []);
  const [loading, setLoading] = useState(false);
  const [open, setOpen] = useState(false);
  const [step, setStep] = useState<'model' | 'effort'>('model');
  const [pendingModel, setPendingModel] = useState<string>('');
  const [openUpward, setOpenUpward] = useState(true);
  const [customMode, setCustomMode] = useState(false);
  const [customDraft, setCustomDraft] = useState('');
  const [searchQuery, setSearchQuery] = useState('');
  const [showAllOverride, setShowAllOverride] = useState(false);
  const [activeIdx, setActiveIdx] = useState(0);

  const containerRef = useRef<HTMLDivElement | null>(null);
  const searchInputRef = useRef<HTMLInputElement | null>(null);

  const fetchModels = useCallback(
    async (refresh = false) => {
      if (!normProvider || normProvider === 'shell') {
        setModels([]);
        return;
      }
      const fallback = FALLBACK_MODELS[normProvider] || [];
      if (!agentId) {
        setModels(fallback);
        return;
      }
      if (!refresh) {
        const cached = getCachedAgentProviderModels(agentId, normProvider);
        if (cached) {
          setModels(cached.models);
          return;
        }
      }
      setLoading(true);
      try {
        const res = await fetchAgentProviderModels(agentId, normProvider, refresh);
        setModels(res.models);
      } finally {
        setLoading(false);
      }
    },
    [agentId, normProvider]
  );

  useEffect(() => {
    setOpen(false);
    setStep('model');
    setCustomMode(false);
    setCustomDraft('');
    setSearchQuery('');
    setShowAllOverride(false);
    if (!normProvider || normProvider === 'shell') {
      setModels([]);
      return;
    }
    const cached = getCachedAgentProviderModels(agentId, normProvider);
    if (cached) {
      setModels(cached.models);
      return;
    }
    setModels(FALLBACK_MODELS[normProvider] || []);
    fetchModels(false);
  }, [agentId, normProvider, fetchModels]);

  // Allow external commands (e.g. `/model`) to open the model picker interactively
  useEffect(() => {
    if (!openTrigger) return;
    const el = containerRef.current;
    if (el) {
      const rect = el.getBoundingClientRect();
      const spaceBelow = window.innerHeight - rect.bottom;
      const spaceAbove = rect.top;
      setOpenUpward(spaceBelow < 320 && spaceAbove > spaceBelow);
    }
    setStep('model');
    setCustomMode(false);
    setSearchQuery('');
    setShowAllOverride(false);
    setOpen(true);
  }, [openTrigger]);

  // Focus search input when opening model step
  useEffect(() => {
    if (open && step === 'model' && !customMode) {
      window.requestAnimationFrame(() => {
        searchInputRef.current?.focus();
      });
    }
  }, [open, step, customMode]);

  // Close popover on outside click or Escape
  useEffect(() => {
    if (!open) return;
    const handlePointerDown = (e: MouseEvent) => {
      if (containerRef.current && !containerRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        setOpen(false);
      }
    };
    document.addEventListener('mousedown', handlePointerDown);
    window.addEventListener('keydown', handleKeyDown);
    return () => {
      document.removeEventListener('mousedown', handlePointerDown);
      window.removeEventListener('keydown', handleKeyDown);
    };
  }, [open]);

  // Gracefully decompose legacy agy combined model IDs (e.g. "gemini-4-neon-xhigh")
  const normalizedSelection = useMemo(() => {
    const rawModel = (value || '').trim();
    const rawEffort = normalizeEffortValue(effort);
    if (normProvider === 'agy' && rawModel && !rawEffort) {
      const split = splitAgyModelAndEffort(rawModel);
      if (split.effort) {
        return { model: split.model, effort: split.effort };
      }
    }
    return { model: rawModel, effort: rawEffort };
  }, [normProvider, value, effort]);

  const effectiveModel = normalizedSelection.model;
  const effectiveEffort = normalizedSelection.effort;

  // Full options list (all fetched models + current custom model if not in list)
  const allOptions = useMemo(() => {
    const out = [...models];
    if (effectiveModel && !out.some((m) => m.id === effectiveModel)) {
      out.unshift({ id: effectiveModel, name: effectiveModel });
    }
    return out;
  }, [models, effectiveModel]);

  // Apply per-provider Settings visibility filter
  const visibilityResult = useMemo(
    () =>
      applyProviderModelFilter(models, userModelSettings, normProvider, {
        preserveModelId: effectiveModel,
      }),
    [models, userModelSettings, normProvider, effectiveModel]
  );

  const visibleBaseOptions = useMemo(() => {
    const list = showAllOverride ? [...models] : [...visibilityResult.visible];
    if (effectiveModel && !list.some((m) => m.id === effectiveModel)) {
      list.unshift({ id: effectiveModel, name: effectiveModel });
    }
    return list;
  }, [showAllOverride, models, visibilityResult.visible, effectiveModel]);

  const trimmedSearch = searchQuery.trim();
  const searchTokens = useMemo(() => splitSearchTokens(trimmedSearch), [trimmedSearch]);

  const filteredOptions = useMemo(() => {
    if (searchTokens.length === 0) return visibleBaseOptions;
    return visibleBaseOptions.filter((m) => matchesModelSearchQuery(m, trimmedSearch));
  }, [visibleBaseOptions, searchTokens.length, trimmedSearch]);

  const hiddenMatchingCount = useMemo(() => {
    if (showAllOverride || searchTokens.length === 0 || visibilityResult.hidden.length === 0) {
      return 0;
    }
    return visibilityResult.hidden.filter((m) => matchesModelSearchQuery(m, trimmedSearch)).length;
  }, [showAllOverride, searchTokens.length, visibilityResult.hidden, trimmedSearch]);

  const showDefaultOption = useMemo(() => {
    if (searchTokens.length === 0) return true;
    return matchesSearchTokens('default 既定 デフォルト', searchTokens);
  }, [searchTokens]);

  const navigableItems = useMemo(() => {
    const list: Array<{ id: string }> = [];
    if (showDefaultOption) {
      list.push({ id: '' });
    }
    for (const m of filteredOptions) {
      list.push({ id: m.id });
    }
    return list;
  }, [showDefaultOption, filteredOptions]);

  useEffect(() => {
    setActiveIdx(0);
  }, [trimmedSearch, showAllOverride, open, normProvider]);

  const defaultModel = useMemo(() => models.find((m) => m.is_default), [models]);

  const fallbackDefaultEffortModel = useMemo(
    () => defaultModel || models.find((m) => (m.supported_efforts?.length || 0) > 0),
    [defaultModel, models]
  );

  const resolveModelMeta = useCallback(
    (modelId: string): ProviderModel | undefined => {
      if (!modelId) return fallbackDefaultEffortModel;
      return allOptions.find((m) => m.id === modelId);
    },
    [fallbackDefaultEffortModel, allOptions]
  );

  const activeModelMeta = resolveModelMeta(effectiveModel);
  const activeSupportedEfforts = activeModelMeta?.supported_efforts || [];

  const pendingModelMeta = resolveModelMeta(pendingModel);
  const pendingSupportedEfforts = pendingModelMeta?.supported_efforts || [];

  if (!normProvider || normProvider === 'shell') {
    return null;
  }

  const computePopoverDirection = () => {
    const el = containerRef.current;
    if (!el) return;
    const rect = el.getBoundingClientRect();
    const spaceBelow = window.innerHeight - rect.bottom;
    const spaceAbove = rect.top;
    setOpenUpward(spaceBelow < 320 && spaceAbove > spaceBelow);
  };

  const openModelStep = () => {
    if (open && step === 'model') {
      setOpen(false);
      return;
    }
    computePopoverDirection();
    setStep('model');
    setSearchQuery('');
    setShowAllOverride(false);
    setOpen(true);
  };

  const openEffortStep = () => {
    if (activeSupportedEfforts.length === 0) {
      openModelStep();
      return;
    }
    if (open && step === 'effort') {
      setOpen(false);
      return;
    }
    computePopoverDirection();
    setPendingModel(effectiveModel);
    setStep('effort');
    setOpen(true);
  };

  const handleChooseModel = (nextModelId: string) => {
    const meta = resolveModelMeta(nextModelId);
    const efforts = meta?.supported_efforts || [];
    if (efforts.length === 0) {
      onChange(nextModelId, '');
      setOpen(false);
      setStep('model');
      setSearchQuery('');
      return;
    }
    const nextEffort = effectiveEffort && efforts.includes(effectiveEffort) ? effectiveEffort : '';
    onChange(nextModelId, nextEffort);
    setPendingModel(nextModelId);
    setStep('effort');
    setSearchQuery('');
  };

  const handleChooseEffort = (nextEffort: string) => {
    onChange(pendingModel, nextEffort);
    setOpen(false);
    setStep('model');
  };

  const applyCustomModel = (overrideValue?: string) => {
    const next = (overrideValue !== undefined ? overrideValue : customDraft).trim();
    onChange(next, '');
    setCustomMode(false);
    setCustomDraft('');
    setSearchQuery('');
    setOpen(false);
    setStep('model');
  };

  const handleSearchKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      if (navigableItems.length > 0) {
        setActiveIdx((prev) => (prev + 1) % navigableItems.length);
      }
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      if (navigableItems.length > 0) {
        setActiveIdx((prev) => (prev - 1 + navigableItems.length) % navigableItems.length);
      }
    } else if (e.key === 'Enter') {
      e.preventDefault();
      if (navigableItems.length > 0) {
        const target = navigableItems[activeIdx] || navigableItems[0];
        if (target) {
          handleChooseModel(target.id);
        }
      }
    } else if (e.key === 'Escape') {
      e.preventDefault();
      setOpen(false);
    }
  };

  if (customMode) {
    return (
      <div
        className={`inline-flex items-center gap-1 px-2 py-0.5 rounded-lg border border-indigo-500/50 bg-slate-950 text-xs ${className}`}
      >
        <Sparkles className="w-3.5 h-3.5 text-indigo-400 shrink-0" />
        <input
          type="text"
          value={customDraft}
          onChange={(e) => setCustomDraft(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter') {
              e.preventDefault();
              applyCustomModel();
            } else if (e.key === 'Escape') {
              e.preventDefault();
              setCustomMode(false);
            }
          }}
          placeholder="モデルIDを入力..."
          autoFocus
          className="bg-transparent text-xs text-slate-100 placeholder:text-slate-500 focus:outline-none w-36 sm:w-44 font-mono"
        />
        <button
          type="button"
          onClick={() => applyCustomModel()}
          className="px-1.5 py-0.5 rounded bg-indigo-600 hover:bg-indigo-500 text-white text-[11px] font-medium shrink-0"
        >
          適用
        </button>
        <button
          type="button"
          onClick={() => setCustomMode(false)}
          className="p-0.5 text-slate-400 hover:text-slate-100 shrink-0"
          aria-label="カスタムモデル入力をキャンセル"
        >
          <X className="w-3 h-3" />
        </button>
      </div>
    );
  }

  const triggerModelLabel = effectiveModel
    ? activeModelMeta?.name || effectiveModel
    : defaultModel
      ? `Default (${defaultModel.name})`
      : 'Default';

  const triggerEffortLabel = effectiveEffort
    ? formatEffortLabel(effectiveEffort)
    : activeModelMeta?.default_effort
      ? formatEffortLabel(activeModelMeta.default_effort)
      : 'Default';

  const pendingModelDisplayName = pendingModel
    ? pendingModelMeta?.name || pendingModel
    : defaultModel
      ? `Default (${defaultModel.name})`
      : 'Default';

  const hasCustomSelection = Boolean(effectiveModel || effectiveEffort);
  const hasSettingsRestriction = visibilityResult.isFiltered && (visibilityResult.hidden.length > 0 || showAllOverride);

  return (
    <div ref={containerRef} className={`relative inline-flex items-center ${className}`}>
      <div
        className={`inline-flex items-center rounded-lg border text-xs transition ${
          hasCustomSelection
            ? 'bg-indigo-500/10 border-indigo-500/40 text-indigo-200'
            : 'bg-slate-950 border-slate-800 text-slate-300'
        }`}
      >
        <button
          type="button"
          aria-label="Model"
          aria-haspopup="listbox"
          aria-expanded={open && step === 'model'}
          onClick={openModelStep}
          title={effectiveModel ? `Model: ${effectiveModel}` : 'Model (Default)'}
          className="inline-flex items-center gap-1 px-2 py-1 rounded-l-lg hover:bg-slate-800/60 transition min-w-0 max-w-[175px]"
        >
          <Sparkles className={`w-3.5 h-3.5 shrink-0 ${effectiveModel ? 'text-indigo-400' : 'text-slate-400'}`} />
          <span className="truncate">{triggerModelLabel}</span>
          <ChevronDown className="w-3 h-3 shrink-0 opacity-60" />
        </button>

        {activeSupportedEfforts.length > 0 && (
          <>
            <span className="w-px h-3.5 bg-slate-800 shrink-0" aria-hidden="true" />
            <button
              type="button"
              aria-label="Reasoning effort"
              aria-haspopup="listbox"
              aria-expanded={open && step === 'effort'}
              onClick={openEffortStep}
              title={
                effectiveEffort
                  ? `Reasoning effort: ${formatEffortLabel(effectiveEffort)}`
                  : activeModelMeta?.default_effort
                    ? `Reasoning effort: Default (${formatEffortLabel(activeModelMeta.default_effort)})`
                    : 'Reasoning effort: Default'
              }
              className={`inline-flex items-center gap-1 px-2 py-1 rounded-r-lg hover:bg-slate-800/60 transition shrink-0 ${
                effectiveEffort ? 'text-indigo-300 font-medium' : 'text-slate-400'
              }`}
            >
              <Gauge className={`w-3 h-3 shrink-0 ${effectiveEffort ? 'text-indigo-400' : 'text-slate-500'}`} />
              <span>{triggerEffortLabel}</span>
            </button>
          </>
        )}
      </div>

      {open && (
        <div
          className={`absolute left-0 z-50 w-72 max-w-[calc(100vw-1.5rem)] rounded-xl bg-slate-900 border border-slate-700/90 shadow-2xl overflow-hidden ${
            openUpward ? 'bottom-full mb-1.5' : 'top-full mt-1.5'
          }`}
        >
          {step === 'model' ? (
            <div className="py-1">
              <div className="px-3 py-1.5 border-b border-slate-800 flex items-center justify-between gap-2">
                <span className="text-[11px] font-semibold text-slate-300">モデルを選択</span>
                <div className="flex items-center gap-1">
                  {onOpenModelSettings && (
                    <button
                      type="button"
                      data-testid="model-open-settings-btn"
                      onClick={() => {
                        setOpen(false);
                        onOpenModelSettings();
                      }}
                      className="p-1 rounded hover:bg-slate-800 text-slate-400 hover:text-indigo-300 transition"
                      title="表示モデル設定を開く"
                      aria-label="表示モデル設定を開く"
                    >
                      <SlidersHorizontal className="w-3 h-3" />
                    </button>
                  )}
                  {agentId && (
                    <button
                      type="button"
                      onClick={() => fetchModels(true)}
                      disabled={loading}
                      className="p-1 rounded hover:bg-slate-800 text-slate-400 hover:text-slate-100 transition"
                      title="モデル一覧を更新"
                      aria-label="モデル一覧を更新"
                    >
                      <RefreshCw className={`w-3 h-3 ${loading ? 'animate-spin text-indigo-400' : ''}`} />
                    </button>
                  )}
                </div>
              </div>

              {/* Text filter input */}
              <div className="px-2 py-1.5 border-b border-slate-800/80">
                <div className="relative">
                  <Search className="w-3.5 h-3.5 text-slate-500 absolute left-2.5 top-1/2 -translate-y-1/2 pointer-events-none" />
                  <input
                    ref={searchInputRef}
                    type="text"
                    data-testid="model-search-input"
                    aria-label="モデルをテキストで絞り込み"
                    value={searchQuery}
                    onChange={(e) => setSearchQuery(e.target.value)}
                    onKeyDown={handleSearchKeyDown}
                    placeholder="モデル名・IDで絞り込み..."
                    className="w-full bg-slate-950 border border-slate-700/90 rounded-lg pl-8 pr-14 py-1 text-xs text-slate-100 placeholder:text-slate-500 focus:outline-none focus:border-indigo-500"
                  />
                  {searchQuery && (
                    <div className="absolute right-1.5 top-1/2 -translate-y-1/2 flex items-center gap-1">
                      <span className="text-[10px] font-mono text-slate-400">
                        {filteredOptions.length}/{visibleBaseOptions.length}
                      </span>
                      <button
                        type="button"
                        data-testid="model-search-clear"
                        onClick={() => {
                          setSearchQuery('');
                          searchInputRef.current?.focus();
                        }}
                        aria-label="モデル絞り込みをクリア"
                        className="p-0.5 rounded text-slate-400 hover:text-white hover:bg-slate-800"
                      >
                        <X className="w-3 h-3" />
                      </button>
                    </div>
                  )}
                </div>
              </div>

              <div role="listbox" aria-label="モデル選択" className="max-h-60 overflow-y-auto py-1">
                {showDefaultOption && (
                  <button
                    type="button"
                    role="option"
                    aria-selected={effectiveModel === ''}
                    onClick={() => handleChooseModel('')}
                    onMouseEnter={() => setActiveIdx(0)}
                    className={`w-full px-3 py-1.5 text-left text-xs flex items-center justify-between gap-2 transition ${
                      effectiveModel === ''
                        ? 'bg-indigo-600/20 text-indigo-100'
                        : activeIdx === 0 && trimmedSearch
                          ? 'bg-slate-800/90 text-slate-100'
                          : 'text-slate-200 hover:bg-slate-800/80'
                    }`}
                  >
                    <div className="flex items-center gap-2 min-w-0">
                      <Check
                        className={`w-3.5 h-3.5 shrink-0 ${
                          effectiveModel === '' ? 'text-indigo-400 opacity-100' : 'opacity-0'
                        }`}
                      />
                      <span className="truncate">
                        {defaultModel ? `Default (${defaultModel.name})` : 'Default'}
                      </span>
                    </div>
                    {(defaultModel?.supported_efforts?.length || 0) > 0 && (
                      <ChevronRight className="w-3.5 h-3.5 text-slate-500 shrink-0" />
                    )}
                  </button>
                )}

                {filteredOptions.map((m, idx) => {
                  const navIdx = showDefaultOption ? idx + 1 : idx;
                  const selected = effectiveModel === m.id;
                  const highlighted = trimmedSearch.length > 0 && navIdx === activeIdx;
                  const hasEfforts = (m.supported_efforts?.length || 0) > 0;
                  return (
                    <button
                      key={m.id}
                      type="button"
                      role="option"
                      aria-selected={selected}
                      data-model-id={m.id}
                      title={m.id !== m.name ? `${m.name} (${m.id})` : m.name}
                      onClick={() => handleChooseModel(m.id)}
                      onMouseEnter={() => setActiveIdx(navIdx)}
                      className={`w-full px-3 py-1.5 text-left text-xs flex items-center justify-between gap-2 transition ${
                        selected
                          ? 'bg-indigo-600/20 text-indigo-100'
                          : highlighted
                            ? 'bg-slate-800/90 text-white'
                            : 'text-slate-200 hover:bg-slate-800/80'
                      }`}
                    >
                      <div className="flex items-start gap-2 min-w-0">
                        <Check
                          className={`w-3.5 h-3.5 shrink-0 mt-0.5 ${
                            selected ? 'text-indigo-400 opacity-100' : 'opacity-0'
                          }`}
                        />
                        <div className="min-w-0">
                          <div className="truncate font-medium">{m.name}</div>
                          {m.description && (
                            <div className="text-[10px] text-slate-400 truncate">{m.description}</div>
                          )}
                        </div>
                      </div>
                      {hasEfforts && <ChevronRight className="w-3.5 h-3.5 text-slate-500 shrink-0" />}
                    </button>
                  );
                })}

                {filteredOptions.length === 0 && !showDefaultOption && (
                  <div className="px-3 py-4 text-center space-y-2">
                    <div className="text-xs text-slate-400">条件に一致するモデルがありません</div>
                    {hiddenMatchingCount > 0 && (
                      <div className="space-y-1">
                        <div className="text-[11px] text-amber-300/90">
                          非表示設定のモデルに {hiddenMatchingCount} 件一致
                        </div>
                        <button
                          type="button"
                          data-testid="model-show-all-from-empty"
                          onClick={() => setShowAllOverride(true)}
                          className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-slate-800 hover:bg-slate-700 text-[11px] text-indigo-300 transition"
                        >
                          <Eye className="w-3 h-3" />
                          すべて表示
                        </button>
                      </div>
                    )}
                    {trimmedSearch && (
                      <div>
                        <button
                          type="button"
                          data-testid="model-apply-query-custom"
                          onClick={() => applyCustomModel(trimmedSearch)}
                          className="inline-flex items-center gap-1 px-2.5 py-1 rounded-md bg-indigo-600/20 hover:bg-indigo-600/30 border border-indigo-500/40 text-[11px] text-indigo-200 transition max-w-full"
                        >
                          <span className="truncate">「{trimmedSearch}」をカスタムモデルとして適用</span>
                        </button>
                      </div>
                    )}
                  </div>
                )}

                {filteredOptions.length === 0 && !trimmedSearch && visibilityResult.isFiltered && !showAllOverride && (
                  <div className="px-3 py-2.5 text-center space-y-1.5 border-t border-slate-800/60 mt-1">
                    <div className="text-[11px] text-slate-400">設定により表示モデルが絞り込まれています</div>
                    <button
                      type="button"
                      onClick={() => setShowAllOverride(true)}
                      className="text-[11px] text-indigo-400 hover:text-indigo-300 underline"
                    >
                      一時的にすべてのモデルを表示
                    </button>
                  </div>
                )}
              </div>

              {hasSettingsRestriction && (
                <div className="px-3 py-1.5 border-t border-slate-800/80 bg-slate-950/60 flex items-center justify-between gap-2 text-[10px]">
                  <span className="text-slate-400 truncate">
                    {showAllOverride
                      ? `一時的に全件表示 (${models.length}件)`
                      : `表示設定適用中 (${visibilityResult.visible.length}/${models.length})`}
                  </span>
                  <button
                    type="button"
                    data-testid="model-show-all-toggle"
                    onClick={() => setShowAllOverride((v) => !v)}
                    className="inline-flex items-center gap-1 text-indigo-400 hover:text-indigo-300 shrink-0"
                  >
                    {showAllOverride ? (
                      <>
                        <EyeOff className="w-3 h-3" />
                        設定に戻す
                      </>
                    ) : (
                      <>
                        <Eye className="w-3 h-3" />
                        すべて表示
                      </>
                    )}
                  </button>
                </div>
              )}

              <div className="border-t border-slate-800 pt-1">
                <button
                  type="button"
                  onClick={() => {
                    setOpen(false);
                    setCustomDraft(effectiveModel);
                    setCustomMode(true);
                  }}
                  className="w-full px-3 py-1.5 text-left text-xs text-indigo-300 hover:bg-slate-800/80 transition"
                >
                  カスタムモデルを入力...
                </button>
              </div>
            </div>
          ) : (
            <div role="listbox" aria-label="エフォート設定" className="py-1">
              <div className="px-2 py-1.5 border-b border-slate-800 flex items-center gap-1.5">
                <button
                  type="button"
                  onClick={() => {
                    setStep('model');
                    setSearchQuery('');
                  }}
                  aria-label="モデル選択に戻る"
                  className="p-1 rounded hover:bg-slate-800 text-slate-400 hover:text-slate-100 transition shrink-0"
                >
                  <ArrowLeft className="w-3.5 h-3.5" />
                </button>
                <div className="min-w-0">
                  <div className="text-xs font-semibold text-slate-100 truncate">{pendingModelDisplayName}</div>
                  <div className="text-[10px] text-slate-400">リーズニングエフォートを設定</div>
                </div>
              </div>

              <div className="max-h-64 overflow-y-auto py-1">
                <button
                  type="button"
                  role="option"
                  aria-selected={effectiveModel === pendingModel && effectiveEffort === ''}
                  onClick={() => handleChooseEffort('')}
                  className={`w-full px-3 py-1.5 text-left text-xs flex items-start gap-2 transition ${
                    effectiveModel === pendingModel && effectiveEffort === ''
                      ? 'bg-indigo-600/20 text-indigo-100'
                      : 'text-slate-200 hover:bg-slate-800/80'
                  }`}
                >
                  <Check
                    className={`w-3.5 h-3.5 shrink-0 mt-0.5 ${
                      effectiveModel === pendingModel && effectiveEffort === ''
                        ? 'text-indigo-400 opacity-100'
                        : 'opacity-0'
                    }`}
                  />
                  <div className="min-w-0">
                    <div className="font-medium truncate">
                      {pendingModelMeta?.default_effort
                        ? `Default (${formatEffortLabel(pendingModelMeta.default_effort)})`
                        : 'Default'}
                    </div>
                    <div className="text-[10px] text-slate-400">モデルの既定値を使用</div>
                  </div>
                </button>

                {pendingSupportedEfforts.map((eff) => {
                  const selected = effectiveModel === pendingModel && effectiveEffort === eff;
                  const label = formatEffortLabel(eff);
                  const desc = EFFORT_DESCRIPTIONS[eff];
                  return (
                    <button
                      key={eff}
                      type="button"
                      role="option"
                      aria-selected={selected}
                      onClick={() => handleChooseEffort(eff)}
                      className={`w-full px-3 py-1.5 text-left text-xs flex items-start gap-2 transition ${
                        selected ? 'bg-indigo-600/20 text-indigo-100' : 'text-slate-200 hover:bg-slate-800/80'
                      }`}
                    >
                      <Check
                        className={`w-3.5 h-3.5 shrink-0 mt-0.5 ${
                          selected ? 'text-indigo-400 opacity-100' : 'opacity-0'
                        }`}
                      />
                      <div className="min-w-0">
                        <div className="font-medium truncate">{label}</div>
                        {desc && <div className="text-[10px] text-slate-400 truncate">{desc}</div>}
                      </div>
                    </button>
                  );
                })}
              </div>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
