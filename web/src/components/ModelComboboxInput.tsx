import { useEffect, useMemo, useRef, useState } from 'react';
import { Check, Eye, EyeOff, X } from 'lucide-react';
import { ProviderModel } from '../api/client';
import {
  FALLBACK_MODELS,
  MODEL_PROVIDERS,
  applyProviderModelFilter,
  fetchAgentProviderModels,
  getCachedAgentProviderModels,
  matchesModelSearchQuery,
  normalizeModelProvider,
  useUserModelSettings,
} from '../utils/models';

interface CandidateItem {
  provider: string;
  model: ProviderModel;
}

interface Props {
  provider?: string;
  agentId?: string;
  value: string;
  onChange: (nextValue: string) => void;
  placeholder?: string;
  className?: string;
  inputTestId?: string;
  ariaLabel?: string;
}

export function ModelComboboxInput({
  provider,
  agentId,
  value,
  onChange,
  placeholder = '例: gpt-5.3-codex / sonnet',
  className = '',
  inputTestId,
  ariaLabel = 'モデル入力',
}: Props) {
  const normProvider = normalizeModelProvider(provider);
  const userModelSettings = useUserModelSettings();

  const [open, setOpen] = useState(false);
  const [modelsByProvider, setModelsByProvider] = useState<Record<string, ProviderModel[]>>({});
  const [showAllOverride, setShowAllOverride] = useState(false);
  const [activeIdx, setActiveIdx] = useState(0);

  const containerRef = useRef<HTMLDivElement | null>(null);

  const targetProviders = useMemo(() => {
    if (normProvider === 'shell') return [];
    if (normProvider) return [normProvider];
    return MODEL_PROVIDERS.map((p) => p.id);
  }, [normProvider]);

  useEffect(() => {
    if (!open || targetProviders.length === 0) return;
    let cancelled = false;

    const load = async () => {
      const next: Record<string, ProviderModel[]> = {};
      await Promise.all(
        targetProviders.map(async (prov) => {
          const cached = getCachedAgentProviderModels(agentId, prov);
          if (cached) {
            next[prov] = cached.models;
            return;
          }
          if (normProvider && agentId) {
            const res = await fetchAgentProviderModels(agentId, prov, false);
            next[prov] = res.models;
          } else {
            next[prov] = FALLBACK_MODELS[prov] || [];
          }
        })
      );
      if (!cancelled) {
        setModelsByProvider(next);
      }
    };

    load();
    return () => {
      cancelled = true;
    };
  }, [open, agentId, normProvider, targetProviders]);

  useEffect(() => {
    if (!open) return;
    const handlePointerDown = (e: MouseEvent) => {
      if (containerRef.current && !containerRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    document.addEventListener('mousedown', handlePointerDown);
    return () => document.removeEventListener('mousedown', handlePointerDown);
  }, [open]);

  const { visibleCandidates, hiddenCount, totalCount } = useMemo(() => {
    const visible: CandidateItem[] = [];
    let hidden = 0;
    let total = 0;
    const seen = new Set<string>();

    for (const prov of targetProviders) {
      const rawList = modelsByProvider[prov] || FALLBACK_MODELS[prov] || [];
      total += rawList.length;
      const res = applyProviderModelFilter(rawList, userModelSettings, prov);
      const list = showAllOverride ? rawList : res.visible;
      hidden += res.hidden.length;
      for (const m of list) {
        const dedupKey = normProvider ? m.id.toLowerCase() : `${prov}:${m.id.toLowerCase()}`;
        if (seen.has(dedupKey)) continue;
        seen.add(dedupKey);
        visible.push({ provider: prov, model: m });
      }
    }

    return { visibleCandidates: visible, hiddenCount: hidden, totalCount: total };
  }, [targetProviders, modelsByProvider, userModelSettings, showAllOverride, normProvider]);

  const filteredCandidates = useMemo(() => {
    const q = value.trim();
    if (!q) return visibleCandidates;
    return visibleCandidates.filter((item) => matchesModelSearchQuery(item.model, q));
  }, [visibleCandidates, value]);

  useEffect(() => {
    setActiveIdx(0);
  }, [value, open, showAllOverride, normProvider]);

  if (normProvider === 'shell') {
    return (
      <input
        type="text"
        data-testid={inputTestId}
        aria-label={ariaLabel}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder="shell では不要"
        disabled
        className={`${className} opacity-50 cursor-not-allowed`}
      />
    );
  }

  const commitValue = (modelId: string) => {
    onChange(modelId);
    setOpen(false);
  };

  const handleKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (!open && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
      setOpen(true);
      return;
    }
    if (!open) return;
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      if (filteredCandidates.length > 0) {
        setActiveIdx((prev) => (prev + 1) % filteredCandidates.length);
      }
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      if (filteredCandidates.length > 0) {
        setActiveIdx((prev) => (prev - 1 + filteredCandidates.length) % filteredCandidates.length);
      }
    } else if (e.key === 'Enter' && filteredCandidates.length > 0) {
      e.preventDefault();
      const target = filteredCandidates[activeIdx] || filteredCandidates[0];
      if (target) {
        commitValue(target.model.id);
      }
    } else if (e.key === 'Escape') {
      e.preventDefault();
      setOpen(false);
    }
  };

  return (
    <div ref={containerRef} className="relative">
      <div className="relative">
        <input
          type="text"
          data-testid={inputTestId}
          aria-label={ariaLabel}
          role="combobox"
          aria-expanded={open}
          aria-autocomplete="list"
          value={value}
          onFocus={() => {
            setShowAllOverride(false);
            setOpen(true);
          }}
          onChange={(e) => {
            onChange(e.target.value);
            if (!open) setOpen(true);
          }}
          onKeyDown={handleKeyDown}
          placeholder={placeholder}
          className={`${className} ${value ? 'pr-6' : ''}`}
        />
        {value && (
          <button
            type="button"
            onMouseDown={(e) => e.preventDefault()}
            onClick={() => onChange('')}
            aria-label="モデル入力をクリア"
            className="absolute right-1.5 top-1/2 -translate-y-1/2 p-0.5 rounded text-slate-400 hover:text-white"
          >
            <X className="w-3 h-3" />
          </button>
        )}
      </div>

      {open && (
        <div className="absolute left-0 right-0 sm:min-w-[240px] z-50 mt-1 rounded-xl bg-slate-900 border border-slate-700/90 shadow-2xl overflow-hidden">
          <div role="listbox" aria-label="モデル候補" className="max-h-48 overflow-y-auto py-1">
            {filteredCandidates.length === 0 ? (
              <div className="px-3 py-2.5 text-[11px] text-slate-400 text-center space-y-1">
                <div>一致する候補がありません（このままカスタム入力可）</div>
                {hiddenCount > 0 && !showAllOverride && (
                  <button
                    type="button"
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() => setShowAllOverride(true)}
                    className="text-indigo-400 hover:text-indigo-300 underline"
                  >
                    非表示モデルを含めてすべて表示
                  </button>
                )}
              </div>
            ) : (
              filteredCandidates.map((item, idx) => {
                const selected = value.trim().toLowerCase() === item.model.id.toLowerCase();
                const highlighted = idx === activeIdx;
                return (
                  <button
                    key={`${item.provider}:${item.model.id}`}
                    type="button"
                    role="option"
                    aria-selected={selected}
                    onMouseDown={(e) => e.preventDefault()}
                    onMouseEnter={() => setActiveIdx(idx)}
                    onClick={() => commitValue(item.model.id)}
                    className={`w-full px-2.5 py-1.5 text-left text-xs flex items-center justify-between gap-2 transition ${
                      selected
                        ? 'bg-indigo-600/20 text-indigo-100'
                        : highlighted
                          ? 'bg-slate-800/90 text-white'
                          : 'text-slate-200 hover:bg-slate-800/70'
                    }`}
                  >
                    <div className="flex items-start gap-1.5 min-w-0 flex-1">
                      <Check
                        className={`w-3 h-3 shrink-0 mt-0.5 ${
                          selected ? 'text-indigo-400 opacity-100' : 'opacity-0'
                        }`}
                      />
                      <div className="min-w-0">
                        <div className="font-medium truncate">{item.model.name}</div>
                        {item.model.id !== item.model.name && (
                          <div className="text-[10px] font-mono text-slate-400 truncate">{item.model.id}</div>
                        )}
                      </div>
                    </div>
                    {!normProvider && (
                      <span className="text-[10px] font-mono px-1.5 py-0.2 rounded bg-slate-950 border border-slate-800 text-slate-400 shrink-0">
                        {item.provider}
                      </span>
                    )}
                  </button>
                );
              })
            )}
          </div>
          {hiddenCount > 0 && (
            <div className="px-2.5 py-1 border-t border-slate-800 bg-slate-950/60 flex items-center justify-between gap-2 text-[10px] text-slate-400">
              <span>
                {showAllOverride
                  ? `全件表示 (${totalCount})`
                  : `設定で絞込 (${visibleCandidates.length}/${totalCount})`}
              </span>
              <button
                type="button"
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => setShowAllOverride((v) => !v)}
                className="inline-flex items-center gap-1 text-indigo-400 hover:text-indigo-300"
              >
                {showAllOverride ? <EyeOff className="w-2.5 h-2.5" /> : <Eye className="w-2.5 h-2.5" />}
                {showAllOverride ? '設定に戻す' : 'すべて表示'}
              </button>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
