import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowLeft,
  Check,
  ChevronDown,
  ChevronRight,
  Gauge,
  RefreshCw,
  Sparkles,
  X,
} from 'lucide-react';
import { AgentModelsResponse, ProviderModel, apiFetch } from '../api/client';

const EFFORT_ORDER: Record<string, number> = {
  none: 0,
  minimal: 1,
  low: 2,
  medium: 3,
  high: 4,
  xhigh: 5,
  max: 6,
  ultra: 7,
  persistent: 8,
};

const EFFORT_LABELS: Record<string, string> = {
  none: 'None',
  minimal: 'Minimal',
  low: 'Low',
  medium: 'Medium',
  high: 'High',
  xhigh: 'XHigh',
  max: 'Max',
  ultra: 'Ultra',
  persistent: 'Persistent',
};

const EFFORT_DESCRIPTIONS: Record<string, string> = {
  none: '推論なし（最速）',
  minimal: '最小限の推論',
  low: '軽量・高速な応答',
  medium: '速度と精度のバランス',
  high: '深い推論（複雑なタスク向け）',
  xhigh: 'より高度な推論',
  max: '最大限の推論',
  ultra: '最高レベルの推論・自動委任',
  persistent: '長時間タスク向け継続推論',
};

const AGY_EFFORT_SUFFIXES = ['xhigh', 'medium', 'minimal', 'none', 'low', 'high', 'max'] as const;
const TRAILING_EFFORT_RE = /\s*\((?:none|minimal|low|medium|high|xhigh|extra|max)\)\s*$/i;

const FALLBACK_MODELS: Record<string, ProviderModel[]> = {
  agy: [
    {
      id: 'gemini-4-neon',
      name: 'Gemini 4 Neon',
      is_default: true,
      supported_efforts: ['low', 'medium', 'high', 'xhigh'],
      default_effort: 'high',
    },
    {
      id: 'gemini-4-carbon',
      name: 'Gemini 4 Carbon',
      supported_efforts: ['low', 'medium', 'high'],
      default_effort: 'high',
    },
    {
      id: 'gemini-4-hydrogen',
      name: 'Gemini 4 Hydrogen',
      supported_efforts: ['low', 'medium', 'high', 'xhigh'],
      default_effort: 'high',
    },
    {
      id: 'claude-opus-5-5',
      name: 'Claude Opus 5.5',
      supported_efforts: ['low', 'medium', 'high'],
      default_effort: 'high',
    },
    {
      id: 'claude-sonnet-5-5',
      name: 'Claude Sonnet 5.5',
      supported_efforts: ['low', 'medium', 'high'],
      default_effort: 'high',
    },
  ],
  claude: [
    {
      id: 'opus',
      name: 'Opus',
      is_default: true,
      supported_efforts: ['low', 'medium', 'high', 'xhigh', 'max'],
    },
    {
      id: 'sonnet',
      name: 'Sonnet',
      supported_efforts: ['low', 'medium', 'high', 'xhigh', 'max'],
    },
    {
      id: 'haiku',
      name: 'Haiku',
      supported_efforts: ['low', 'medium', 'high', 'xhigh', 'max'],
    },
  ],
  codex: [
    {
      id: 'gpt-5.4',
      name: 'GPT-5.4',
      is_default: true,
      supported_efforts: ['low', 'medium', 'high', 'xhigh'],
      default_effort: 'medium',
    },
    {
      id: 'gpt-5.3-codex',
      name: 'GPT-5.3-Codex',
      supported_efforts: ['low', 'medium', 'high', 'xhigh'],
      default_effort: 'medium',
    },
    {
      id: 'gpt-5.2-codex',
      name: 'GPT-5.2-Codex',
      supported_efforts: ['low', 'medium', 'high', 'xhigh'],
      default_effort: 'medium',
    },
    {
      id: 'o4-mini',
      name: 'o4-mini',
      supported_efforts: ['low', 'medium', 'high'],
      default_effort: 'medium',
    },
  ],
  gemini: [
    { id: 'gemini-2.5-pro', name: 'Gemini 2.5 Pro', is_default: true },
    { id: 'gemini-2.5-flash', name: 'Gemini 2.5 Flash' },
  ],
  copilot: [
    { id: 'claude-sonnet-4.6', name: 'Claude Sonnet 4.6', is_default: true },
    { id: 'claude-sonnet-4.5', name: 'Claude Sonnet 4.5' },
    { id: 'claude-opus-4.6', name: 'Claude Opus 4.6' },
    { id: 'claude-opus-4.5', name: 'Claude Opus 4.5' },
    { id: 'claude-haiku-4.5', name: 'Claude Haiku 4.5' },
    { id: 'claude-sonnet-4', name: 'Claude Sonnet 4' },
    { id: 'gpt-5.4', name: 'GPT-5.4' },
    { id: 'gpt-5.3-codex', name: 'GPT-5.3-Codex' },
    { id: 'gpt-5.2-codex', name: 'GPT-5.2-Codex' },
    { id: 'gpt-5.2', name: 'GPT-5.2' },
    { id: 'gpt-5.1-codex', name: 'GPT-5.1-Codex' },
    { id: 'gpt-5.1', name: 'GPT-5.1' },
    { id: 'gpt-5', name: 'GPT-5' },
    { id: 'gpt-5-mini', name: 'GPT-5 mini' },
    { id: 'gpt-4.1', name: 'GPT-4.1' },
    { id: 'gemini-2.5-pro', name: 'Gemini 2.5 Pro' },
    { id: 'o4-mini', name: 'o4-mini' },
  ],
};

export function normalizeModelProvider(provider?: string): string {
  const key = (provider || '').trim().toLowerCase();
  if (key === 'antigravity') return 'agy';
  if (key === 'claude-code') return 'claude';
  if (key === 'github-copilot') return 'copilot';
  return key;
}

export function normalizeEffortValue(effort?: string): string {
  const s = (effort || '').trim().toLowerCase();
  if (s === 'extra' || s === 'extra-high' || s === 'extra_high') return 'xhigh';
  return s;
}

export function formatEffortLabel(effort?: string): string {
  const norm = normalizeEffortValue(effort);
  if (!norm) return '';
  return EFFORT_LABELS[norm] || norm.charAt(0).toUpperCase() + norm.slice(1);
}

export function splitAgyModelAndEffort(rawModel?: string): { model: string; effort: string } {
  const trimmed = (rawModel || '').trim();
  const lower = trimmed.toLowerCase();
  for (const suf of AGY_EFFORT_SUFFIXES) {
    const suffix = `-${suf}`;
    if (lower.endsWith(suffix) && trimmed.length > suffix.length) {
      return {
        model: trimmed.slice(0, trimmed.length - suffix.length),
        effort: suf,
      };
    }
  }
  return { model: trimmed, effort: '' };
}

function stripEffortFromName(name: string): string {
  return name.trim().replace(TRAILING_EFFORT_RE, '').trim();
}

function sortEfforts(efforts: string[]): string[] {
  const unique = Array.from(new Set(efforts.map((e) => normalizeEffortValue(e)).filter(Boolean)));
  return unique.sort((a, b) => {
    const oa = EFFORT_ORDER[a];
    const ob = EFFORT_ORDER[b];
    if (oa !== undefined && ob !== undefined) return oa - ob;
    if (oa !== undefined) return -1;
    if (ob !== undefined) return 1;
    return 0;
  });
}

// Normalizes raw model lists (including legacy agent responses that still include
// effort-suffixed entries like "gemini-4-neon-high" / "Gemini 4 Neon (High)")
// into clean base models with per-model supported_efforts.
function normalizeProviderModels(provider: string, rawList: ProviderModel[]): ProviderModel[] {
  if (provider !== 'agy') {
    return rawList.map((m) => ({
      ...m,
      name: stripEffortFromName(m.name || m.id) || m.id,
      supported_efforts: m.supported_efforts ? sortEfforts(m.supported_efforts) : undefined,
      default_effort: normalizeEffortValue(m.default_effort) || undefined,
    }));
  }

  const order: string[] = [];
  const groups = new Map<
    string,
    {
      model: ProviderModel;
      efforts: string[];
      firstEffort: string;
    }
  >();

  for (const item of rawList) {
    const { model: baseID, effort: suffixEffort } = splitAgyModelAndEffort(item.id);
    if (!baseID) continue;
    const baseName = stripEffortFromName(item.name || baseID) || baseID;

    let grp = groups.get(baseID);
    if (!grp) {
      grp = {
        model: {
          id: baseID,
          name: baseName,
          description: item.description,
          is_default: item.is_default,
          default_effort: normalizeEffortValue(item.default_effort) || undefined,
        },
        efforts: [],
        firstEffort: '',
      };
      groups.set(baseID, grp);
      order.push(baseID);
    } else {
      if (item.is_default) grp.model.is_default = true;
      if (!grp.model.description && item.description) grp.model.description = item.description;
      if (!grp.model.default_effort && item.default_effort) {
        grp.model.default_effort = normalizeEffortValue(item.default_effort) || undefined;
      }
    }

    if (Array.isArray(item.supported_efforts)) {
      for (const e of item.supported_efforts) {
        const norm = normalizeEffortValue(e);
        if (norm) {
          if (!grp.firstEffort) grp.firstEffort = norm;
          grp.efforts.push(norm);
        }
      }
    }
    if (suffixEffort) {
      if (!grp.firstEffort) grp.firstEffort = suffixEffort;
      grp.efforts.push(suffixEffort);
    }
  }

  return order.map((baseID) => {
    const grp = groups.get(baseID)!;
    const sorted = sortEfforts(grp.efforts);
    if (sorted.length > 0) {
      grp.model.supported_efforts = sorted;
      if (!grp.model.default_effort) {
        if (sorted.includes('high')) {
          grp.model.default_effort = 'high';
        } else if (sorted.includes('medium')) {
          grp.model.default_effort = 'medium';
        } else {
          grp.model.default_effort = grp.firstEffort || sorted[0];
        }
      }
    }
    return grp.model;
  });
}

const modelListCache = new Map<string, { models: ProviderModel[]; fetchedAt: number }>();
const CACHE_TTL_MS = 5 * 60 * 1000;

interface Props {
  provider?: string;
  agentId?: string;
  value: string;
  effort?: string;
  onChange: (model: string, effort: string) => void;
  openTrigger?: number;
  className?: string;
}

export function ModelSelect({ provider, agentId, value, effort = '', onChange, openTrigger = 0, className = '' }: Props) {
  const normProvider = normalizeModelProvider(provider);
  const [models, setModels] = useState<ProviderModel[]>(() => FALLBACK_MODELS[normProvider] || []);
  const [loading, setLoading] = useState(false);
  const [open, setOpen] = useState(false);
  const [step, setStep] = useState<'model' | 'effort'>('model');
  const [pendingModel, setPendingModel] = useState<string>('');
  const [openUpward, setOpenUpward] = useState(true);
  const [customMode, setCustomMode] = useState(false);
  const [customDraft, setCustomDraft] = useState('');

  const containerRef = useRef<HTMLDivElement | null>(null);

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
      const cacheKey = `${agentId}:${normProvider}`;
      const cached = modelListCache.get(cacheKey);
      if (!refresh && cached && Date.now() - cached.fetchedAt < CACHE_TTL_MS) {
        setModels(cached.models);
        return;
      }
      setLoading(true);
      try {
        const res = await apiFetch<AgentModelsResponse>(
          `/api/v1/agents/${encodeURIComponent(agentId)}/models?provider=${encodeURIComponent(normProvider)}${
            refresh ? '&refresh=1' : ''
          }`
        );
        const list = Array.isArray(res.models) ? normalizeProviderModels(normProvider, res.models) : [];
        const resolved = list.length > 0 ? list : fallback;
        modelListCache.set(cacheKey, { models: resolved, fetchedAt: Date.now() });
        setModels(resolved);
      } catch {
        setModels(fallback);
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
    if (!normProvider || normProvider === 'shell') {
      setModels([]);
      return;
    }
    const cacheKey = agentId ? `${agentId}:${normProvider}` : '';
    const cached = cacheKey ? modelListCache.get(cacheKey) : undefined;
    if (cached && Date.now() - cached.fetchedAt < CACHE_TTL_MS) {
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
      setOpenUpward(spaceBelow < 300 && spaceAbove > spaceBelow);
    }
    setStep('model');
    setCustomMode(false);
    setOpen(true);
  }, [openTrigger]);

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

  const options = useMemo(() => {
    const out = [...models];
    if (effectiveModel && !out.some((m) => m.id === effectiveModel)) {
      out.unshift({ id: effectiveModel, name: effectiveModel });
    }
    return out;
  }, [models, effectiveModel]);

  const defaultModel = useMemo(() => models.find((m) => m.is_default), [models]);

  const fallbackDefaultEffortModel = useMemo(
    () => defaultModel || models.find((m) => (m.supported_efforts?.length || 0) > 0),
    [defaultModel, models]
  );

  const resolveModelMeta = useCallback(
    (modelId: string): ProviderModel | undefined => {
      if (!modelId) return fallbackDefaultEffortModel;
      return options.find((m) => m.id === modelId);
    },
    [fallbackDefaultEffortModel, options]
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
    setOpenUpward(spaceBelow < 300 && spaceAbove > spaceBelow);
  };

  const openModelStep = () => {
    if (open && step === 'model') {
      setOpen(false);
      return;
    }
    computePopoverDirection();
    setStep('model');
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
      return;
    }
    const nextEffort = effectiveEffort && efforts.includes(effectiveEffort) ? effectiveEffort : '';
    onChange(nextModelId, nextEffort);
    setPendingModel(nextModelId);
    setStep('effort');
  };

  const handleChooseEffort = (nextEffort: string) => {
    onChange(pendingModel, nextEffort);
    setOpen(false);
    setStep('model');
  };

  const applyCustomModel = () => {
    const next = customDraft.trim();
    onChange(next, '');
    setCustomMode(false);
    setCustomDraft('');
    setOpen(false);
    setStep('model');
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
          onClick={applyCustomModel}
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
          className={`absolute left-0 z-50 w-64 max-w-[calc(100vw-1.5rem)] rounded-xl bg-slate-900 border border-slate-700/90 shadow-2xl overflow-hidden ${
            openUpward ? 'bottom-full mb-1.5' : 'top-full mt-1.5'
          }`}
        >
          {step === 'model' ? (
            <div role="listbox" aria-label="モデル選択" className="py-1">
              <div className="px-3 py-1.5 border-b border-slate-800 flex items-center justify-between gap-2">
                <span className="text-[11px] font-semibold text-slate-300">モデルを選択</span>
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

              <div className="max-h-64 overflow-y-auto py-1">
                <button
                  type="button"
                  role="option"
                  aria-selected={effectiveModel === ''}
                  onClick={() => handleChooseModel('')}
                  className={`w-full px-3 py-1.5 text-left text-xs flex items-center justify-between gap-2 transition ${
                    effectiveModel === ''
                      ? 'bg-indigo-600/20 text-indigo-100'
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

                {options.map((m) => {
                  const selected = effectiveModel === m.id;
                  const hasEfforts = (m.supported_efforts?.length || 0) > 0;
                  return (
                    <button
                      key={m.id}
                      type="button"
                      role="option"
                      aria-selected={selected}
                      onClick={() => handleChooseModel(m.id)}
                      className={`w-full px-3 py-1.5 text-left text-xs flex items-center justify-between gap-2 transition ${
                        selected ? 'bg-indigo-600/20 text-indigo-100' : 'text-slate-200 hover:bg-slate-800/80'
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
              </div>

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
                  onClick={() => setStep('model')}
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
