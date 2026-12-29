import { useEffect, useSyncExternalStore } from 'react';
import {
  AgentModelsResponse,
  ModelFilterMode,
  ProviderModel,
  ProviderModelFilter,
  UserModelSettings,
  UserSettingsResponse,
  apiFetch,
} from '../api/client';
import { matchesSearchTokens, splitSearchTokens } from './projects';
import { setUserChatSettingsCache } from './chatSettings';

export interface ModelProviderInfo {
  id: string;
  label: string;
  shortLabel: string;
}

export const MODEL_PROVIDERS: ModelProviderInfo[] = [
  { id: 'agy', label: 'Antigravity (agy)', shortLabel: 'agy' },
  { id: 'claude', label: 'Claude Code', shortLabel: 'claude' },
  { id: 'codex', label: 'Codex', shortLabel: 'codex' },
  { id: 'copilot', label: 'GitHub Copilot', shortLabel: 'copilot' },
  { id: 'opencode', label: 'OpenCode', shortLabel: 'opencode' },
  { id: 'gemini', label: 'Gemini', shortLabel: 'gemini' },
];

export const EFFORT_ORDER: Record<string, number> = {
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

export const EFFORT_LABELS: Record<string, string> = {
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

export const EFFORT_DESCRIPTIONS: Record<string, string> = {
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

export const FALLBACK_MODELS: Record<string, ProviderModel[]> = {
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
  opencode: [],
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
export function normalizeProviderModels(provider: string, rawList: ProviderModel[]): ProviderModel[] {
  const normProvider = normalizeModelProvider(provider);
  if (normProvider !== 'agy') {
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

// Shared per-(agent, provider) model list cache
export interface CachedProviderModels {
  models: ProviderModel[];
  source: 'live' | 'cache' | 'fallback';
  warning?: string;
  fetchedAt: number;
}

const modelListCache = new Map<string, CachedProviderModels>();
const MODEL_CACHE_TTL_MS = 5 * 60 * 1000;

export function getCachedAgentProviderModels(agentId: string | undefined, provider: string): CachedProviderModels | null {
  const normProvider = normalizeModelProvider(provider);
  if (!agentId || !normProvider || normProvider === 'shell') return null;
  const cached = modelListCache.get(`${agentId}:${normProvider}`);
  if (!cached || Date.now() - cached.fetchedAt >= MODEL_CACHE_TTL_MS) return null;
  return cached;
}

export async function fetchAgentProviderModels(
  agentId: string | undefined,
  provider: string,
  refresh = false
): Promise<CachedProviderModels> {
  const normProvider = normalizeModelProvider(provider);
  if (!normProvider || normProvider === 'shell') {
    return { models: [], source: 'fallback', fetchedAt: Date.now() };
  }
  const fallback = FALLBACK_MODELS[normProvider] || [];
  if (!agentId) {
    return { models: fallback, source: 'fallback', fetchedAt: Date.now() };
  }
  const cacheKey = `${agentId}:${normProvider}`;
  const cached = modelListCache.get(cacheKey);
  if (!refresh && cached && Date.now() - cached.fetchedAt < MODEL_CACHE_TTL_MS) {
    return cached;
  }
  try {
    const res = await apiFetch<AgentModelsResponse>(
      `/api/v1/agents/${encodeURIComponent(agentId)}/models?provider=${encodeURIComponent(normProvider)}${
        refresh ? '&refresh=1' : ''
      }`
    );
    const list = Array.isArray(res.models) ? normalizeProviderModels(normProvider, res.models) : [];
    const resolved = list.length > 0 ? list : fallback;
    const entry: CachedProviderModels = {
      models: resolved,
      source: list.length > 0 ? res.source || 'live' : 'fallback',
      warning: res.warning,
      fetchedAt: Date.now(),
    };
    modelListCache.set(cacheKey, entry);
    return entry;
  } catch {
    return { models: fallback, source: 'fallback', fetchedAt: Date.now() };
  }
}

// ============================================================================
// User Model Visibility Filter Settings
// ============================================================================

export function defaultProviderModelFilter(): ProviderModelFilter {
  return {
    mode: 'all',
    allowed_models: [],
    hidden_models: [],
    include_patterns: [],
    exclude_patterns: [],
  };
}

export function defaultUserModelSettings(): UserModelSettings {
  return { providers: {} };
}

function cleanStringList(items?: string[]): string[] {
  if (!Array.isArray(items)) return [];
  const out: string[] = [];
  const seen = new Set<string>();
  for (const raw of items) {
    if (typeof raw !== 'string') continue;
    const trimmed = raw.trim();
    if (!trimmed) continue;
    const lk = trimmed.toLowerCase();
    if (seen.has(lk)) continue;
    seen.add(lk);
    out.push(trimmed);
  }
  return out;
}

export function normalizeProviderModelFilter(raw?: ProviderModelFilter | null): ProviderModelFilter {
  if (!raw || typeof raw !== 'object') return defaultProviderModelFilter();
  const modeRaw = (raw.mode || 'all').toString().trim().toLowerCase();
  const mode: ModelFilterMode =
    modeRaw === 'allowlist' || modeRaw === 'denylist' ? modeRaw : 'all';
  return {
    mode,
    allowed_models: cleanStringList(raw.allowed_models),
    hidden_models: cleanStringList(raw.hidden_models),
    include_patterns: cleanStringList(raw.include_patterns),
    exclude_patterns: cleanStringList(raw.exclude_patterns),
  };
}

export function normalizeUserModelSettings(raw?: UserModelSettings | null): UserModelSettings {
  const providers: Record<string, ProviderModelFilter> = {};
  if (!raw || typeof raw !== 'object' || !raw.providers || typeof raw.providers !== 'object') {
    return { providers };
  }
  for (const [k, v] of Object.entries(raw.providers)) {
    const key = normalizeModelProvider(k);
    if (!key || key === 'shell') continue;
    const norm = normalizeProviderModelFilter(v);
    if (
      norm.mode === 'all' &&
      (norm.allowed_models?.length || 0) === 0 &&
      (norm.hidden_models?.length || 0) === 0 &&
      (norm.include_patterns?.length || 0) === 0 &&
      (norm.exclude_patterns?.length || 0) === 0
    ) {
      continue;
    }
    providers[key] = norm;
  }
  return { providers };
}

export function getProviderModelFilter(
  settings: UserModelSettings | null | undefined,
  provider?: string
): ProviderModelFilter {
  const key = normalizeModelProvider(provider);
  if (!key || !settings?.providers?.[key]) {
    return defaultProviderModelFilter();
  }
  return normalizeProviderModelFilter(settings.providers[key]);
}

export function isProviderModelFilterActive(filter?: ProviderModelFilter | null): boolean {
  if (!filter) return false;
  if (filter.mode === 'allowlist') return true;
  if (filter.mode === 'denylist') {
    return (filter.hidden_models?.length || 0) > 0 || (filter.exclude_patterns?.length || 0) > 0;
  }
  return false;
}

export function countActiveModelFilterProviders(settings?: UserModelSettings | null): number {
  if (!settings?.providers) return 0;
  let count = 0;
  for (const filter of Object.values(settings.providers)) {
    if (isProviderModelFilterActive(filter)) count += 1;
  }
  return count;
}

/**
 * Linear-time, ReDoS-safe wildcard glob matching (`*` matches any sequence, `?` matches single char).
 */
function wildcardMatch(text: string, pattern: string): boolean {
  let ti = 0;
  let pi = 0;
  let starIdx = -1;
  let matchIdx = 0;

  while (ti < text.length) {
    if (pi < pattern.length && (pattern[pi] === '?' || pattern[pi] === text[ti])) {
      ti += 1;
      pi += 1;
    } else if (pi < pattern.length && pattern[pi] === '*') {
      starIdx = pi;
      matchIdx = ti;
      pi += 1;
    } else if (starIdx !== -1) {
      pi = starIdx + 1;
      matchIdx += 1;
      ti = matchIdx;
    } else {
      return false;
    }
  }

  while (pi < pattern.length && pattern[pi] === '*') {
    pi += 1;
  }
  return pi === pattern.length;
}

/**
 * Matches a model's ID or display name against a user-defined filter pattern.
 * - Patterns with `*` or `?` perform case-insensitive glob matching.
 * - Plain patterns perform case-insensitive substring matching.
 */
export function matchesModelPattern(model: Pick<ProviderModel, 'id' | 'name'>, rawPattern: string): boolean {
  const pat = rawPattern.trim().toLowerCase();
  if (!pat) return false;
  const idLower = (model.id || '').toLowerCase();
  const nameLower = (model.name || '').toLowerCase();
  if (pat.includes('*') || pat.includes('?')) {
    return wildcardMatch(idLower, pat) || wildcardMatch(nameLower, pat);
  }
  return idLower.includes(pat) || nameLower.includes(pat);
}

export function isModelVisibleByFilter(
  model: Pick<ProviderModel, 'id' | 'name'>,
  filter: ProviderModelFilter
): boolean {
  if (!filter || filter.mode === 'all') return true;
  const idLower = (model.id || '').trim().toLowerCase();
  if (filter.mode === 'allowlist') {
    const allowed = new Set((filter.allowed_models || []).map((s) => s.trim().toLowerCase()).filter(Boolean));
    if (allowed.has(idLower)) return true;
    const patterns = filter.include_patterns || [];
    return patterns.some((p) => matchesModelPattern(model, p));
  }
  if (filter.mode === 'denylist') {
    const hidden = new Set((filter.hidden_models || []).map((s) => s.trim().toLowerCase()).filter(Boolean));
    if (hidden.has(idLower)) return false;
    const patterns = filter.exclude_patterns || [];
    return !patterns.some((p) => matchesModelPattern(model, p));
  }
  return true;
}

export function applyProviderModelFilter(
  models: ProviderModel[],
  settings: UserModelSettings | null | undefined,
  provider?: string,
  opts?: { preserveModelId?: string }
): {
  visible: ProviderModel[];
  hidden: ProviderModel[];
  isFiltered: boolean;
  filter: ProviderModelFilter;
} {
  const filter = getProviderModelFilter(settings, provider);
  const active = isProviderModelFilterActive(filter);
  if (!active) {
    return { visible: models, hidden: [], isFiltered: false, filter };
  }
  const preserveLower = (opts?.preserveModelId || '').trim().toLowerCase();
  const visible: ProviderModel[] = [];
  const hidden: ProviderModel[] = [];
  for (const m of models) {
    if (isModelVisibleByFilter(m, filter)) {
      visible.push(m);
    } else if (preserveLower && m.id.trim().toLowerCase() === preserveLower) {
      visible.push(m);
    } else {
      hidden.push(m);
    }
  }
  return { visible, hidden, isFiltered: true, filter };
}

export function matchesModelSearchQuery(
  model: Pick<ProviderModel, 'id' | 'name' | 'description'>,
  query: string
): boolean {
  const tokens = splitSearchTokens(query);
  if (tokens.length === 0) return true;
  const hay = [model.name, model.id, model.description || ''].filter(Boolean).join(' ');
  return matchesSearchTokens(hay, tokens);
}

// ============================================================================
// Reactive Client-Side User Model Settings Store
// ============================================================================

let currentUserModelSettings: UserModelSettings = defaultUserModelSettings();
let settingsLoaded = false;
let inFlightSettingsFetch: Promise<UserModelSettings> | null = null;
const settingsListeners = new Set<() => void>();

function emitUserModelSettings() {
  for (const fn of settingsListeners) {
    try {
      fn();
    } catch {
      // ignore listener errors
    }
  }
}

export function subscribeUserModelSettings(listener: () => void): () => void {
  settingsListeners.add(listener);
  return () => {
    settingsListeners.delete(listener);
  };
}

export function getUserModelSettingsSnapshot(): UserModelSettings {
  return currentUserModelSettings;
}

export function setUserModelSettingsCache(next?: UserModelSettings | null): void {
  currentUserModelSettings = normalizeUserModelSettings(next);
  settingsLoaded = true;
  emitUserModelSettings();
}

export function resetUserModelSettingsCache(): void {
  currentUserModelSettings = defaultUserModelSettings();
  settingsLoaded = false;
  inFlightSettingsFetch = null;
  emitUserModelSettings();
}

export async function refreshUserModelSettings(): Promise<UserModelSettings> {
  if (inFlightSettingsFetch) {
    return inFlightSettingsFetch;
  }
  inFlightSettingsFetch = apiFetch<UserSettingsResponse>('/api/v1/settings/user')
    .then((res) => {
      if (res && typeof res === 'object' && res.models) {
        currentUserModelSettings = normalizeUserModelSettings(res.models);
      } else {
        currentUserModelSettings = defaultUserModelSettings();
      }
      setUserChatSettingsCache(res?.chat);
      settingsLoaded = true;
      emitUserModelSettings();
      return currentUserModelSettings;
    })
    .catch(() => {
      setUserChatSettingsCache(null);
      settingsLoaded = true;
      return currentUserModelSettings;
    })
    .finally(() => {
      inFlightSettingsFetch = null;
    });
  return inFlightSettingsFetch;
}

export function ensureUserModelSettingsLoaded(): Promise<UserModelSettings> {
  if (settingsLoaded) {
    return Promise.resolve(currentUserModelSettings);
  }
  return refreshUserModelSettings();
}

export function useUserModelSettings(): UserModelSettings {
  const snapshot = useSyncExternalStore(
    subscribeUserModelSettings,
    getUserModelSettingsSnapshot,
    getUserModelSettingsSnapshot
  );

  useEffect(() => {
    if (!settingsLoaded) {
      ensureUserModelSettingsLoaded().catch(() => {});
    }
  }, []);

  return snapshot;
}
