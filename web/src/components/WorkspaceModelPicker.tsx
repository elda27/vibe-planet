import { useEffect, useMemo, useState } from 'react';
import { Settings, Sparkles, X } from 'lucide-react';
import { Agent, KanbanWorkspaceModelChoice, ProviderModel } from '../api/client';
import {
  FALLBACK_MODELS,
  MODEL_PROVIDERS,
  applyProviderModelFilter,
  fetchAgentProviderModels,
  getCachedAgentProviderModels,
  normalizeModelProvider,
  useUserModelSettings,
} from '../utils/models';

interface Props {
  agents: Agent[];
  value: KanbanWorkspaceModelChoice[];
  onChange: (next: KanbanWorkspaceModelChoice[]) => void;
  onOpenModelSettings?: () => void;
  compact?: boolean;
}

const ALL_HARNESSES = [
  ...MODEL_PROVIDERS,
  { id: 'shell', label: 'Shell', shortLabel: 'shell' },
];

export function choiceKey(c: Pick<KanbanWorkspaceModelChoice, 'provider' | 'model'>): string {
  return `${normalizeModelProvider(c.provider)}::${(c.model || '').trim().toLowerCase()}`;
}

export function formatModelChoiceLabel(c: KanbanWorkspaceModelChoice): string {
  const prov = normalizeModelProvider(c.provider);
  if (c.label) return c.label;
  if (!c.model) return prov === 'shell' ? 'Shell' : `${prov} (既定)`;
  return `${prov} / ${c.model}`;
}

export function WorkspaceModelPicker({
  agents,
  value,
  onChange,
  onOpenModelSettings,
  compact = false,
}: Props) {
  const userModelSettings = useUserModelSettings();
  const [modelsByProvider, setModelsByProvider] = useState<Record<string, ProviderModel[]>>({});

  // Determine registered harnesses from enrolled agents (fallback to standard list if none online)
  const registeredProviders = useMemo(() => {
    const activeAgents = agents.filter((a) => a.status !== 'revoked');
    const detected = new Set<string>();
    for (const a of activeAgents) {
      for (const p of a.providers || []) {
        const norm = normalizeModelProvider(p);
        if (norm) detected.add(norm);
      }
    }
    if (detected.size === 0) {
      return ALL_HARNESSES.filter((p) => p.id !== 'gemini');
    }
    return ALL_HARNESSES.filter((p) => detected.has(p.id));
  }, [agents]);

  // Pick a representative agent for fetching each harness's model list
  const agentForProvider = useMemo(() => {
    const active = agents.filter((a) => a.status !== 'revoked');
    const map = new Map<string, string>();
    for (const h of registeredProviders) {
      if (h.id === 'shell') continue;
      const onlineMatch = active.find(
        (a) => a.status === 'online' && (a.providers || []).some((p) => normalizeModelProvider(p) === h.id)
      );
      const anyOnline = active.find((a) => a.status === 'online');
      const fallback = active[0];
      const chosen = onlineMatch?.id || anyOnline?.id || fallback?.id || '';
      if (chosen) map.set(h.id, chosen);
    }
    return map;
  }, [agents, registeredProviders]);

  useEffect(() => {
    let cancelled = false;
    const toFetch = registeredProviders.filter((h) => h.id !== 'shell');
    for (const h of toFetch) {
      const aid = agentForProvider.get(h.id);
      const cached = getCachedAgentProviderModels(aid, h.id);
      if (cached) {
        setModelsByProvider((prev) => ({ ...prev, [h.id]: cached.models }));
        continue;
      }
      fetchAgentProviderModels(aid, h.id, false)
        .then((res) => {
          if (!cancelled) {
            setModelsByProvider((prev) => ({ ...prev, [h.id]: res.models }));
          }
        })
        .catch(() => {
          if (!cancelled) {
            setModelsByProvider((prev) => ({ ...prev, [h.id]: FALLBACK_MODELS[h.id] || [] }));
          }
        });
    }
    return () => {
      cancelled = true;
    };
  }, [registeredProviders, agentForProvider]);

  const selectedKeys = useMemo(() => new Set(value.map((v) => choiceKey(v))), [value]);

  const toggleChoice = (choice: KanbanWorkspaceModelChoice) => {
    const k = choiceKey(choice);
    if (selectedKeys.has(k)) {
      onChange(value.filter((v) => choiceKey(v) !== k));
    } else {
      onChange([...value, choice]);
    }
  };

  return (
    <div data-testid="workspace-model-picker" className="space-y-2.5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="inline-flex items-center gap-1.5 text-xs font-medium text-slate-200">
          <Sparkles className="w-3.5 h-3.5 text-indigo-400 shrink-0" />
          <span>AI が使ってよいハーネス・モデル</span>
        </div>
        {onOpenModelSettings && (
          <button
            type="button"
            onClick={onOpenModelSettings}
            className="inline-flex items-center gap-1 text-[11px] text-slate-400 hover:text-indigo-300 transition"
          >
            <Settings className="w-3 h-3" />
            登録モデル設定
          </button>
        )}
      </div>

      {/* Selected chips summary */}
      {value.length > 0 ? (
        <div className="flex flex-wrap gap-1.5">
          {value.map((c) => (
            <span
              key={choiceKey(c)}
              className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-indigo-500/20 border border-indigo-400/40 text-[11px] text-indigo-100"
            >
              <span className="font-mono">{formatModelChoiceLabel(c)}</span>
              <button
                type="button"
                onClick={() => toggleChoice(c)}
                aria-label={`${formatModelChoiceLabel(c)} を外す`}
                className="text-indigo-300 hover:text-white"
              >
                <X className="w-3 h-3" />
              </button>
            </span>
          ))}
        </div>
      ) : (
        <div className="text-[11px] text-slate-500">
          未選択の場合は既定のハーネスを使用します。複数チェックすると用途に応じて AI が使い分けます。
        </div>
      )}

      {/* Registered harnesses & their visible models */}
      <div
        className={`space-y-2 ${
          compact ? 'max-h-56 overflow-y-auto pr-1' : 'max-h-64 overflow-y-auto pr-1'
        }`}
      >
        {registeredProviders.map((harness) => {
          if (harness.id === 'shell') {
            const shellChoice: KanbanWorkspaceModelChoice = { provider: 'shell', model: '', label: 'Shell' };
            const checked = selectedKeys.has(choiceKey(shellChoice));
            return (
              <div
                key="shell"
                className="p-2 rounded-lg bg-slate-950/70 border border-slate-800/90 flex items-center justify-between gap-2"
              >
                <label className="inline-flex items-center gap-2 text-xs text-slate-300 cursor-pointer">
                  <input
                    type="checkbox"
                    data-testid="model-choice-shell-default"
                    checked={checked}
                    onChange={() => toggleChoice(shellChoice)}
                    className="rounded border-slate-600 bg-slate-900 text-indigo-500 focus:ring-indigo-500"
                  />
                  <span className="font-medium text-slate-200">Shell</span>
                  <span className="text-[11px] text-slate-500">スクリプト・コマンド実行</span>
                </label>
              </div>
            );
          }

          const rawModels = modelsByProvider[harness.id] || FALLBACK_MODELS[harness.id] || [];
          const { visible } = applyProviderModelFilter(rawModels, userModelSettings, harness.id);
          const defaultChoice: KanbanWorkspaceModelChoice = {
            provider: harness.id,
            model: '',
            label: `${harness.shortLabel} (既定)`,
          };

          return (
            <div
              key={harness.id}
              className="p-2.5 rounded-lg bg-slate-950/70 border border-slate-800/90 space-y-1.5"
            >
              <div className="text-[11px] font-semibold text-slate-300">{harness.label}</div>
              <div className="flex flex-wrap gap-1.5">
                {visible.length === 0 ? (
                  <label
                    className={`inline-flex items-center gap-1.5 px-2 py-1 rounded-md border text-[11px] cursor-pointer transition ${
                      selectedKeys.has(choiceKey(defaultChoice))
                        ? 'bg-indigo-600/20 border-indigo-500/60 text-indigo-100'
                        : 'bg-slate-900/80 border-slate-800 text-slate-300 hover:border-slate-700'
                    }`}
                  >
                    <input
                      type="checkbox"
                      data-testid={`model-choice-${harness.id}-default`}
                      checked={selectedKeys.has(choiceKey(defaultChoice))}
                      onChange={() => toggleChoice(defaultChoice)}
                      className="rounded border-slate-600 bg-slate-900 text-indigo-500 focus:ring-indigo-500"
                    />
                    <span>既定モデル</span>
                  </label>
                ) : (
                  visible.map((m) => {
                    const choice: KanbanWorkspaceModelChoice = {
                      provider: harness.id,
                      model: m.id,
                      reasoning_effort: m.default_effort || '',
                      label: `${harness.shortLabel} / ${m.name || m.id}`,
                    };
                    const checked = selectedKeys.has(choiceKey(choice));
                    return (
                      <label
                        key={m.id}
                        className={`inline-flex items-center gap-1.5 px-2 py-1 rounded-md border text-[11px] cursor-pointer transition ${
                          checked
                            ? 'bg-indigo-600/20 border-indigo-500/60 text-indigo-100'
                            : 'bg-slate-900/80 border-slate-800 text-slate-300 hover:border-slate-700'
                        }`}
                      >
                        <input
                          type="checkbox"
                          data-testid={`model-choice-${harness.id}-${m.id}`}
                          checked={checked}
                          onChange={() => toggleChoice(choice)}
                          className="rounded border-slate-600 bg-slate-900 text-indigo-500 focus:ring-indigo-500"
                        />
                        <span>{m.name || m.id}</span>
                      </label>
                    );
                  })
                )}
              </div>
            </div>
          );
        })}
      </div>
    </div>
  );
}
