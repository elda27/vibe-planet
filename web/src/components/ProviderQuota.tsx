import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { AlertCircle, ChevronDown, Gauge, KeyRound, Loader2, LogIn, RefreshCw } from 'lucide-react';
import { AgentQuotaResponse, QuotaBucket, QuotaGroup, apiFetch } from '../api/client';
import { isProviderAuthErrorText, providerDisplayName, supportsProviderLogin } from '../utils/providerAuth';

const QUOTA_CACHE_TTL_MS = 90 * 1000;

interface QuotaCacheEntry {
  data: AgentQuotaResponse;
  fetchedAt: number;
}

const quotaCache = new Map<string, QuotaCacheEntry>();
const quotaInFlight = new Map<string, Promise<AgentQuotaResponse>>();
type QuotaInvalidationListener = (agentId: string, provider?: string) => void;
const quotaInvalidationListeners = new Set<QuotaInvalidationListener>();

export function invalidateAgentQuota(agentId: string, provider?: string): void {
  if (!agentId) return;
  const norm = provider ? normalizeQuotaProvider(provider) : '';
  if (norm) {
    quotaCache.delete(`${agentId}:${norm}`);
  } else {
    const prefix = `${agentId}:`;
    for (const key of Array.from(quotaCache.keys())) {
      if (key.startsWith(prefix)) {
        quotaCache.delete(key);
      }
    }
  }
  for (const listener of quotaInvalidationListeners) {
    listener(agentId, norm || undefined);
  }
}

export function normalizeQuotaProvider(provider?: string): string {
  switch ((provider || '').trim().toLowerCase()) {
    case 'agy':
    case 'antigravity':
    case 'agy-acp':
    case 'antigravity-acp':
      return 'agy';
    case 'codex':
      return 'codex';
    default:
      return (provider || '').trim().toLowerCase();
  }
}

export function supportsQuotaProvider(provider?: string): boolean {
  const norm = normalizeQuotaProvider(provider);
  return norm === 'agy' || norm === 'codex';
}

export function listQuotaProvidersForAgent(providers?: string[]): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const raw of providers || []) {
    const norm = normalizeQuotaProvider(raw);
    if ((norm === 'agy' || norm === 'codex') && !seen.has(norm)) {
      seen.add(norm);
      out.push(norm);
    }
  }
  return out;
}

export async function fetchAgentQuota(
  agentId: string,
  provider: string,
  refresh = false
): Promise<AgentQuotaResponse> {
  const norm = normalizeQuotaProvider(provider);
  const key = `${agentId}:${norm}`;
  if (!refresh) {
    const cached = quotaCache.get(key);
    if (cached && Date.now() - cached.fetchedAt < QUOTA_CACHE_TTL_MS) {
      return cached.data;
    }
    const existing = quotaInFlight.get(key);
    if (existing) {
      return existing;
    }
  }

  const req = apiFetch<AgentQuotaResponse>(
    `/api/v1/agents/${encodeURIComponent(agentId)}/quota?provider=${encodeURIComponent(norm)}${
      refresh ? '&refresh=1' : ''
    }`
  )
    .then((res) => {
      const normalized: AgentQuotaResponse = {
        ...res,
        provider: res.provider || norm,
        groups: Array.isArray(res.groups) ? res.groups : [],
      };
      if (normalized.available) {
        quotaCache.set(key, { data: normalized, fetchedAt: Date.now() });
      }
      return normalized;
    })
    .finally(() => {
      if (quotaInFlight.get(key) === req) {
        quotaInFlight.delete(key);
      }
    });

  if (!refresh) {
    quotaInFlight.set(key, req);
  }
  return req;
}

function shortWindowLabel(bucket: QuotaBucket): string {
  const win = (bucket.window || '').trim().toLowerCase();
  if (win === '5h' || bucket.window_mins === 300) return '5h';
  if (win === 'weekly' || win === '7d' || bucket.window_mins === 10080) return '7d';
  if (win === '24h' || win === '1d' || bucket.window_mins === 1440) return '24h';
  if (win) return win;
  if (bucket.window_mins && bucket.window_mins > 0) {
    if (bucket.window_mins % 1440 === 0) return `${bucket.window_mins / 1440}d`;
    if (bucket.window_mins % 60 === 0) return `${bucket.window_mins / 60}h`;
    return `${bucket.window_mins}m`;
  }
  return bucket.name || 'Limit';
}

function formatResetCountdown(iso?: string): string {
  if (!iso) return '';
  const ts = new Date(iso).getTime();
  if (Number.isNaN(ts)) return '';
  const diffMs = ts - Date.now();
  const d = new Date(ts);
  const localClock = d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
  if (diffMs <= 0) {
    return `リセット済み (${localClock})`;
  }
  const totalMins = Math.ceil(diffMs / 60000);
  const days = Math.floor(totalMins / 1440);
  const hours = Math.floor((totalMins % 1440) / 60);
  const mins = totalMins % 60;

  let rel = '';
  if (days > 0) {
    rel = hours > 0 ? `${days}日${hours}時間` : `${days}日`;
  } else if (hours > 0) {
    rel = mins > 0 ? `${hours}時間${mins}分` : `${hours}時間`;
  } else {
    rel = `${mins}分`;
  }

  const sameDay = new Date().toDateString() === d.toDateString();
  const abs = sameDay
    ? localClock
    : `${d.getMonth() + 1}/${d.getDate()} ${localClock}`;
  return `あと ${rel} (${abs})`;
}

function formatUpdatedAt(iso?: string): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  return d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
}

function toneForRemaining(pct: number): {
  text: string;
  bar: string;
  chip: string;
  icon: string;
} {
  if (pct < 20) {
    return {
      text: 'text-rose-300',
      bar: 'bg-rose-500',
      chip: 'bg-rose-500/10 border-rose-500/40 text-rose-200 hover:bg-rose-500/15',
      icon: 'text-rose-400',
    };
  }
  if (pct < 50) {
    return {
      text: 'text-amber-300',
      bar: 'bg-amber-500',
      chip: 'bg-amber-500/10 border-amber-500/40 text-amber-200 hover:bg-amber-500/15',
      icon: 'text-amber-400',
    };
  }
  return {
    text: 'text-emerald-300',
    bar: 'bg-emerald-500',
    chip: 'bg-slate-950 border-slate-800 text-slate-200 hover:bg-slate-800/80',
    icon: 'text-emerald-400',
  };
}

function pickPrimaryGroup(groups: QuotaGroup[], provider: string, model?: string): QuotaGroup | undefined {
  if (groups.length === 0) return undefined;
  if (provider === 'agy' && groups.length > 1) {
    const lowerModel = (model || '').toLowerCase();
    const wantsThirdParty =
      lowerModel.includes('claude') || lowerModel.includes('gpt') || lowerModel.includes('opus') || lowerModel.includes('sonnet');
    const match = groups.find((g) => {
      const hay = `${g.id} ${g.name} ${g.description || ''}`.toLowerCase();
      return wantsThirdParty ? hay.includes('claude') || hay.includes('gpt') : hay.includes('gemini');
    });
    if (match) return match;
  }
  return groups[0];
}

function roundPct(v: number): number {
  if (!Number.isFinite(v)) return 0;
  return Math.max(0, Math.min(100, Math.round(v)));
}

function QuotaBucketRow({ bucket, compact = false }: { bucket: QuotaBucket; compact?: boolean }) {
  const pct = roundPct(bucket.remaining_percent);
  const tone = toneForRemaining(pct);
  const resetText = formatResetCountdown(bucket.reset_at);

  return (
    <div className={compact ? 'space-y-1' : 'space-y-1.5'}>
      <div className="flex items-center justify-between gap-2 text-[11px]">
        <div className="flex items-center gap-1.5 min-w-0">
          <span className="px-1.5 py-0.2 rounded bg-slate-800 text-slate-300 font-mono text-[10px] shrink-0">
            {shortWindowLabel(bucket)}
          </span>
          <span className="text-slate-300 truncate">{bucket.name}</span>
        </div>
        <span className={`font-mono font-semibold shrink-0 ${tone.text}`}>{pct}%</span>
      </div>
      <div className="h-1.5 w-full rounded-full bg-slate-800 overflow-hidden">
        <div
          className={`h-full rounded-full transition-all duration-300 ${tone.bar}`}
          style={{ width: `${pct}%` }}
        />
      </div>
      {resetText && (
        <div className="text-[10px] text-slate-500 flex items-center justify-between gap-2">
          <span>リセット: {resetText}</span>
        </div>
      )}
    </div>
  );
}

export interface ProviderQuotaState {
  normProvider: string;
  supported: boolean;
  quota: AgentQuotaResponse | null;
  loading: boolean;
  error: string;
  authError: boolean;
  primaryGroup: QuotaGroup | undefined;
  minRemaining: number;
  loadQuota: (refresh?: boolean) => Promise<void>;
}

export function useProviderQuota(
  provider?: string,
  agentId?: string,
  model?: string
): ProviderQuotaState {
  const normProvider = normalizeQuotaProvider(provider);
  const supported = supportsQuotaProvider(normProvider);
  const [quota, setQuota] = useState<AgentQuotaResponse | null>(() => {
    if (!agentId || !supported) return null;
    const cached = quotaCache.get(`${agentId}:${normProvider}`);
    return cached && Date.now() - cached.fetchedAt < QUOTA_CACHE_TTL_MS ? cached.data : null;
  });
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');

  const loadQuota = useCallback(
    async (refresh = false) => {
      if (!agentId || !supported) {
        setQuota(null);
        setError('');
        return;
      }
      setLoading(true);
      setError('');
      try {
        const res = await fetchAgentQuota(agentId, normProvider, refresh);
        setQuota(res);
        if (!res.available && res.warning) {
          setError(res.warning);
        }
      } catch (err: any) {
        setError(err?.message || 'Quota取得に失敗しました');
      } finally {
        setLoading(false);
      }
    },
    [agentId, normProvider, supported]
  );

  useEffect(() => {
    if (!agentId || !supported) {
      setQuota(null);
      setError('');
      setLoading(false);
      return;
    }
    const cached = quotaCache.get(`${agentId}:${normProvider}`);
    if (cached && Date.now() - cached.fetchedAt < QUOTA_CACHE_TTL_MS) {
      setQuota(cached.data);
      setError('');
      setLoading(false);
      return;
    }
    setQuota(null);
    loadQuota(false);
  }, [agentId, normProvider, supported, loadQuota]);

  useEffect(() => {
    if (!agentId || !supported) return;
    const listener: QuotaInvalidationListener = (invAgentId, invProvider) => {
      if (invAgentId !== agentId) return;
      if (invProvider && invProvider !== normProvider) return;
      loadQuota(true);
    };
    quotaInvalidationListeners.add(listener);
    return () => {
      quotaInvalidationListeners.delete(listener);
    };
  }, [agentId, normProvider, supported, loadQuota]);

  const primaryGroup = useMemo(
    () => (quota?.available ? pickPrimaryGroup(quota.groups, normProvider, model) : undefined),
    [quota, normProvider, model]
  );

  const minRemaining =
    primaryGroup && primaryGroup.buckets.length > 0
      ? Math.min(...primaryGroup.buckets.map((b) => roundPct(b.remaining_percent)))
      : 100;

  const authError =
    supported &&
    !loading &&
    !quota?.available &&
    quota?.source !== 'offline' &&
    isProviderAuthErrorText(normProvider, error || quota?.warning);

  return {
    normProvider,
    supported,
    quota,
    loading,
    error,
    authError,
    primaryGroup,
    minRemaining,
    loadQuota,
  };
}

export function ProviderQuotaDetails({
  state,
  onRequestLogin,
}: {
  state: ProviderQuotaState;
  onRequestLogin?: (provider: string) => void;
}) {
  const { normProvider, quota, loading, error, authError, primaryGroup, loadQuota } = state;
  const canLogin = Boolean(onRequestLogin) && supportsProviderLogin(normProvider) && quota?.source !== 'offline';

  return (
    <div className="space-y-3 text-left">
      <div className="flex items-center justify-between gap-2 border-b border-slate-800 pb-2">
        <div className="min-w-0">
          <div className="flex items-center gap-1.5">
            <Gauge className="w-3.5 h-3.5 text-indigo-400 shrink-0" />
            <span className="text-xs font-semibold text-white truncate">
              {providerDisplayName(normProvider)} Quota
            </span>
            {quota?.plan && (
              <span className="text-[10px] px-1.5 py-0.5 rounded bg-indigo-500/15 border border-indigo-500/30 text-indigo-200 font-mono uppercase">
                {quota.plan}
              </span>
            )}
          </div>
          {quota?.fetched_at && (
            <div className="text-[10px] text-slate-500 mt-0.5">
              更新: {formatUpdatedAt(quota.fetched_at)}
              {quota.source === 'cache' ? ' (キャッシュ)' : ''}
            </div>
          )}
        </div>
        <button
          type="button"
          onClick={() => loadQuota(true)}
          disabled={loading}
          className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-slate-900 hover:bg-slate-800 disabled:opacity-50 border border-slate-700 text-[11px] text-slate-200 shrink-0"
          title="最新の残Quotaを再取得"
        >
          <RefreshCw className={`w-3 h-3 ${loading ? 'animate-spin' : ''}`} />
          更新
        </button>
      </div>

      {quota?.available && quota.groups.length > 0 ? (
        <div className="space-y-3 max-h-60 overflow-y-auto pr-0.5">
          {quota.groups.map((grp) => {
            const isSelectedGroup = primaryGroup?.id === grp.id && quota.groups.length > 1;
            return (
              <div
                key={grp.id}
                className={`p-2 rounded-lg border space-y-2 ${
                  isSelectedGroup
                    ? 'bg-indigo-500/5 border-indigo-500/30'
                    : 'bg-slate-900/60 border-slate-800/80'
                }`}
              >
                <div className="flex items-center justify-between gap-2">
                  <span className="text-[11px] font-semibold text-slate-200 truncate">{grp.name}</span>
                  {isSelectedGroup && (
                    <span className="text-[9px] px-1.5 py-0.5 rounded bg-indigo-500/20 text-indigo-200 shrink-0">
                      現在のモデル
                    </span>
                  )}
                </div>
                <div className="space-y-2">
                  {grp.buckets.map((bucket) => (
                    <QuotaBucketRow key={bucket.id} bucket={bucket} compact />
                  ))}
                </div>
              </div>
            );
          })}

          {quota.credits && (quota.credits.unlimited || quota.credits.has_credits) && (
            <div className="flex items-center justify-between text-[11px] px-2 py-1.5 rounded-lg bg-slate-900/70 border border-slate-800">
              <span className="text-slate-400">Credits</span>
              <span className="font-mono text-slate-200">
                {quota.credits.unlimited ? 'Unlimited' : quota.credits.balance || 'Available'}
              </span>
            </div>
          )}
        </div>
      ) : loading ? (
        <div className="flex items-center gap-2 py-3 text-xs text-slate-400">
          <Loader2 className="w-3.5 h-3.5 animate-spin text-indigo-400" />
          <span>{providerDisplayName(normProvider)} の残Quotaを取得中...</span>
        </div>
      ) : (
        <div className="space-y-2.5 py-1.5 text-xs text-slate-400">
          <div className="flex items-start gap-2">
            {authError ? (
              <KeyRound className="w-4 h-4 text-amber-400 shrink-0 mt-0.5" />
            ) : (
              <AlertCircle className="w-4 h-4 text-amber-400 shrink-0 mt-0.5" />
            )}
            <div className="space-y-1 min-w-0">
              <div className={authError ? 'text-amber-200 font-medium' : 'text-slate-200'}>
                {quota?.source === 'offline'
                  ? 'エージェントがオフラインのため取得できません'
                  : authError
                    ? `${providerDisplayName(normProvider)} のログインが必要です`
                    : '残Quotaを取得できませんでした'}
              </div>
              {(error || quota?.warning) && (
                <div className="text-[11px] text-slate-400 break-words">{error || quota?.warning}</div>
              )}
            </div>
          </div>
          {canLogin && (
            <button
              type="button"
              onClick={() => onRequestLogin?.(normProvider)}
              className={`w-full inline-flex items-center justify-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-medium transition ${
                authError
                  ? 'bg-indigo-600 hover:bg-indigo-500 text-white shadow-sm'
                  : 'bg-slate-800 hover:bg-indigo-600/30 border border-slate-700 hover:border-indigo-500/50 text-slate-200'
              }`}
            >
              <LogIn className="w-3.5 h-3.5" />
              {providerDisplayName(normProvider)} にログイン
            </button>
          )}
        </div>
      )}
    </div>
  );
}

interface ProviderQuotaBadgeProps {
  provider?: string;
  agentId?: string;
  model?: string;
  className?: string;
  onRequestLogin?: (provider: string) => void;
}

export function ProviderQuotaBadge({
  provider,
  agentId,
  model,
  className = '',
  onRequestLogin,
}: ProviderQuotaBadgeProps) {
  const quotaState = useProviderQuota(provider, agentId, model);
  const { normProvider, supported, quota, loading, authError, primaryGroup, minRemaining } = quotaState;
  const [open, setOpen] = useState(false);
  const containerRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    setOpen(false);
  }, [agentId, normProvider]);

  useEffect(() => {
    if (!open) return;
    const onPointerDown = (e: MouseEvent) => {
      if (containerRef.current && !containerRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setOpen(false);
    };
    document.addEventListener('mousedown', onPointerDown);
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('mousedown', onPointerDown);
      document.removeEventListener('keydown', onKeyDown);
    };
  }, [open]);

  if (!supported || !agentId) return null;

  const tone = quota?.available
    ? toneForRemaining(minRemaining)
    : authError
      ? {
          text: 'text-amber-300',
          bar: 'bg-amber-500',
          chip: 'bg-amber-500/10 border-amber-500/40 text-amber-200 hover:bg-amber-500/15',
          icon: 'text-amber-400',
        }
      : {
          text: 'text-slate-400',
          bar: 'bg-slate-600',
          chip: 'bg-slate-950 border-slate-800 text-slate-400 hover:bg-slate-800/80 hover:text-slate-200',
          icon: 'text-slate-500',
        };

  const summaryText =
    primaryGroup && primaryGroup.buckets.length > 0
      ? primaryGroup.buckets
          .slice(0, 2)
          .map((b) => `${shortWindowLabel(b)} ${roundPct(b.remaining_percent)}%`)
          .join(' · ')
      : quota?.source === 'offline'
        ? 'Offline'
        : loading
          ? 'Quota...'
          : authError
            ? '要ログイン'
            : 'Quota';

  return (
    <div ref={containerRef} className={`relative inline-flex ${className}`}>
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        aria-label={`${providerDisplayName(normProvider)} remaining quota`}
        title={
          authError
            ? `${providerDisplayName(normProvider)} のログインが必要です`
            : `${providerDisplayName(normProvider)} の残Quotaを表示`
        }
        className={`inline-flex items-center gap-1.5 px-2 py-1 rounded-lg border text-xs transition shrink-0 ${tone.chip}`}
      >
        {loading && !quota?.available ? (
          <Loader2 className="w-3.5 h-3.5 animate-spin text-slate-400 shrink-0" />
        ) : authError ? (
          <KeyRound className={`w-3.5 h-3.5 shrink-0 ${tone.icon}`} />
        ) : (
          <Gauge className={`w-3.5 h-3.5 shrink-0 ${tone.icon}`} />
        )}
        <span className="font-mono text-[11px] whitespace-nowrap">{summaryText}</span>
        <ChevronDown className={`w-3 h-3 text-slate-500 transition-transform ${open ? 'rotate-180' : ''}`} />
      </button>

      {open && (
        <div className="absolute bottom-full left-0 mb-2 z-50 w-80 max-w-[calc(100vw-2rem)] rounded-xl bg-slate-950 border border-slate-700 shadow-2xl p-3">
          <ProviderQuotaDetails
            state={quotaState}
            onRequestLogin={
              onRequestLogin
                ? (prov) => {
                    setOpen(false);
                    onRequestLogin(prov);
                  }
                : undefined
            }
          />
        </div>
      )}
    </div>
  );
}

interface AgentQuotaPanelProps {
  agentId: string;
  online: boolean;
  providers?: string[];
  onRequestLogin?: (provider: string) => void;
}

export function AgentQuotaPanel({ agentId, online, providers, onRequestLogin }: AgentQuotaPanelProps) {
  const quotaProviders = useMemo(() => listQuotaProvidersForAgent(providers), [providers]);
  const [results, setResults] = useState<Record<string, AgentQuotaResponse>>({});
  const [loadingMap, setLoadingMap] = useState<Record<string, boolean>>({});
  const [errorMap, setErrorMap] = useState<Record<string, string>>({});

  const loadProvider = useCallback(
    async (provider: string, refresh = false) => {
      setLoadingMap((prev) => ({ ...prev, [provider]: true }));
      setErrorMap((prev) => ({ ...prev, [provider]: '' }));
      try {
        const res = await fetchAgentQuota(agentId, provider, refresh);
        setResults((prev) => ({ ...prev, [provider]: res }));
        if (!res.available && res.warning) {
          setErrorMap((prev) => ({ ...prev, [provider]: res.warning || '' }));
        }
      } catch (err: any) {
        setErrorMap((prev) => ({ ...prev, [provider]: err?.message || '取得失敗' }));
      } finally {
        setLoadingMap((prev) => ({ ...prev, [provider]: false }));
      }
    },
    [agentId]
  );

  const loadAll = useCallback(
    (refresh = false) => {
      if (!online) return;
      for (const p of quotaProviders) {
        loadProvider(p, refresh);
      }
    },
    [online, quotaProviders, loadProvider]
  );

  useEffect(() => {
    if (!online || quotaProviders.length === 0) return;
    loadAll(false);
  }, [online, quotaProviders, loadAll]);

  useEffect(() => {
    if (!online || quotaProviders.length === 0) return;
    const listener: QuotaInvalidationListener = (invAgentId, invProvider) => {
      if (invAgentId !== agentId) return;
      if (invProvider) {
        if (quotaProviders.includes(invProvider)) {
          loadProvider(invProvider, true);
        }
        return;
      }
      loadAll(true);
    };
    quotaInvalidationListeners.add(listener);
    return () => {
      quotaInvalidationListeners.delete(listener);
    };
  }, [agentId, online, quotaProviders, loadProvider, loadAll]);

  if (quotaProviders.length === 0) return null;

  const anyLoading = quotaProviders.some((p) => loadingMap[p]);

  return (
    <div className="p-2.5 rounded-lg bg-slate-950/70 border border-slate-800/80 space-y-2.5">
      <div className="flex items-center justify-between gap-2">
        <div className="flex items-center gap-1.5 text-[11px] font-medium text-slate-300">
          <Gauge className="w-3.5 h-3.5 text-indigo-400 shrink-0" />
          <span>残Quota</span>
        </div>
        {online && (
          <button
            type="button"
            onClick={() => loadAll(true)}
            disabled={anyLoading}
            className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-slate-900 hover:bg-slate-800 disabled:opacity-50 border border-slate-700/80 text-[10px] text-slate-300 transition"
            title="agy / codex の残Quotaを再取得"
          >
            <RefreshCw className={`w-2.5 h-2.5 ${anyLoading ? 'animate-spin' : ''}`} />
            更新
          </button>
        )}
      </div>

      {!online ? (
        <div className="text-[11px] text-slate-500">オンライン時に残Quotaを表示します</div>
      ) : (
        <div className="space-y-2.5">
          {quotaProviders.map((prov) => {
            const res = results[prov];
            const isLoading = Boolean(loadingMap[prov]);
            const errMsg = errorMap[prov] || res?.warning || '';
            const isAuthError = !res?.available && !isLoading && isProviderAuthErrorText(prov, errMsg);
            const canLogin = online && Boolean(onRequestLogin) && supportsProviderLogin(prov);

            return (
              <div
                key={prov}
                data-testid={`quota-provider-${prov}`}
                className="space-y-1.5 pt-1.5 first:pt-0 border-t first:border-t-0 border-slate-800/70"
              >
                <div className="flex items-center justify-between gap-2 text-[11px]">
                  <div className="flex items-center gap-1.5 min-w-0">
                    <span className="font-mono font-semibold text-slate-200">{prov}</span>
                    <span className="text-slate-500 truncate">{providerDisplayName(prov)}</span>
                    {res?.plan && (
                      <span className="text-[9px] px-1.5 py-0.2 rounded bg-indigo-500/15 border border-indigo-500/30 text-indigo-200 font-mono uppercase">
                        {res.plan}
                      </span>
                    )}
                  </div>
                  <div className="flex items-center gap-1.5 shrink-0">
                    {isLoading ? (
                      <Loader2 className="w-3 h-3 animate-spin text-indigo-400 shrink-0" />
                    ) : canLogin && !isAuthError ? (
                      <button
                        type="button"
                        onClick={() => onRequestLogin?.(prov)}
                        className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-slate-900 hover:bg-indigo-600/30 border border-slate-700/80 hover:border-indigo-500/50 text-[10px] text-slate-200 transition shrink-0"
                        title={`${providerDisplayName(prov)} にUIからログイン`}
                      >
                        <LogIn className="w-2.5 h-2.5 text-indigo-400" />
                        ログイン
                      </button>
                    ) : null}
                  </div>
                </div>

                {res?.available && res.groups.length > 0 ? (
                  <div className="space-y-2">
                    {res.groups.map((grp) => (
                      <div key={grp.id} className="space-y-1.5">
                        {res.groups.length > 1 && (
                          <div className="text-[10px] text-slate-400 font-medium">{grp.name}</div>
                        )}
                        <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                          {grp.buckets.map((bucket) => (
                            <div
                              key={bucket.id}
                              className="p-2 rounded-md bg-slate-900/70 border border-slate-800/70"
                            >
                              <QuotaBucketRow bucket={bucket} compact />
                            </div>
                          ))}
                        </div>
                      </div>
                    ))}
                    {res.credits && (res.credits.unlimited || res.credits.has_credits) && (
                      <div className="text-[10px] text-slate-400 flex items-center justify-between px-1">
                        <span>Credits</span>
                        <span className="font-mono text-slate-200">
                          {res.credits.unlimited ? 'Unlimited' : res.credits.balance || 'Available'}
                        </span>
                      </div>
                    )}
                  </div>
                ) : isLoading ? (
                  <div className="text-[11px] text-slate-500">取得中...</div>
                ) : (
                  <div className="space-y-2">
                    <div className="text-[11px] text-amber-300/80 break-words">
                      {errMsg || '残Quotaを取得できませんでした'}
                    </div>
                    {canLogin && isAuthError && (
                      <div className="flex flex-wrap items-center justify-between gap-2 p-2 rounded-lg bg-amber-500/10 border border-amber-500/35">
                        <span className="inline-flex items-center gap-1.5 text-[11px] text-amber-200">
                          <KeyRound className="w-3.5 h-3.5 text-amber-400 shrink-0" />
                          認証の有効期限切れ・未ログインを検出しました
                        </span>
                        <button
                          type="button"
                          onClick={() => onRequestLogin?.(prov)}
                          className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-md bg-indigo-600 hover:bg-indigo-500 text-white text-[11px] font-medium transition shrink-0"
                        >
                          <LogIn className="w-3 h-3" />
                          {providerDisplayName(prov)} にログイン
                        </button>
                      </div>
                    )}
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}
