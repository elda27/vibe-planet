import { useCallback, useEffect, useState } from 'react';
import {
  AlertTriangle,
  Bell,
  Check,
  CheckCircle2,
  Copy,
  GitBranch,
  Globe,
  KeyRound,
  Lock,
  Network,
  Play,
  RefreshCw,
  RotateCcw,
  Save,
  ShieldCheck,
  Terminal,
} from 'lucide-react';
import {
  OutboundProxyGlobalMode,
  OutboundProxySettings,
  ProxyServiceKey,
  ProxyTestResponse,
  ServerSettingsResponse,
  ServiceProxyMode,
  User,
  apiFetch,
} from '../api/client';

interface Props {
  user: User;
  serverSettings: ServerSettingsResponse | null;
  loading: boolean;
  onReload: () => Promise<void> | void;
  onUpdated: (next: ServerSettingsResponse) => void;
}

interface ServiceDraft {
  mode: ServiceProxyMode;
  proxy_url: string;
  username: string;
  password: string;
  password_set: boolean;
  clear_password: boolean;
}

const DEFAULT_SERVICE_DRAFT: ServiceDraft = {
  mode: 'inherit',
  proxy_url: '',
  username: '',
  password: '',
  password_set: false,
  clear_password: false,
};

const SERVICE_META: {
  key: ProxyServiceKey;
  title: string;
  desc: string;
  defaultTarget: string;
  icon: typeof Bell;
}[] = [
  {
    key: 'web_push',
    title: 'Web Push 通知',
    desc: 'FCM / Apple / Mozilla などの外部プッシュ通知サービスへの配信通信',
    defaultTarget: 'https://fcm.googleapis.com',
    icon: Bell,
  },
  {
    key: 'github',
    title: 'GitHub API',
    desc: 'Kanban Issue 同期・PR 作成・ラベル同期の GitHub REST API 通信',
    defaultTarget: 'https://api.github.com',
    icon: GitBranch,
  },
  {
    key: 'oidc',
    title: 'OIDC / SSO',
    desc: 'Discovery・トークン交換・JWKS 取得（社内 Keycloak / ADFS は Direct 推奨）',
    defaultTarget: 'https://sso.example.com/realms/main',
    icon: KeyRound,
  },
  {
    key: 'cf_access',
    title: 'Cloudflare Access',
    desc: 'Cf-Access-Jwt-Assertion 検証用 JWKS 取得通信',
    defaultTarget: 'https://myteam.cloudflareaccess.com',
    icon: Globe,
  },
];

function parseNoProxyInput(raw: string): string[] {
  return raw
    .split(/[,\r\n]+/)
    .map((s) => s.trim())
    .filter(Boolean);
}

function formatModeLabel(mode: OutboundProxyGlobalMode | ServiceProxyMode | undefined): string {
  switch (mode) {
    case 'custom':
      return 'カスタム Proxy';
    case 'direct':
      return '非 Proxy (Direct)';
    case 'env':
      return '環境変数 (ENV)';
    case 'inherit':
      return '共通設定を継承';
    default:
      return '環境変数 (ENV)';
  }
}

export function ProxySettingsPanel({ user, serverSettings, loading, onReload, onUpdated }: Props) {
  const [globalMode, setGlobalMode] = useState<OutboundProxyGlobalMode>('env');
  const [httpsProxy, setHttpsProxy] = useState('');
  const [httpProxy, setHttpProxy] = useState('');
  const [noProxyText, setNoProxyText] = useState('');
  const [globalUsername, setGlobalUsername] = useState('');
  const [globalPassword, setGlobalPassword] = useState('');
  const [globalPasswordSet, setGlobalPasswordSet] = useState(false);
  const [globalClearPassword, setGlobalClearPassword] = useState(false);

  const [services, setServices] = useState<Record<ProxyServiceKey, ServiceDraft>>({
    web_push: { ...DEFAULT_SERVICE_DRAFT },
    github: { ...DEFAULT_SERVICE_DRAFT },
    oidc: { ...DEFAULT_SERVICE_DRAFT },
    cf_access: { ...DEFAULT_SERVICE_DRAFT },
  });

  const [saving, setSaving] = useState(false);
  const [msg, setMsg] = useState('');
  const [err, setErr] = useState('');

  const [testService, setTestService] = useState<ProxyServiceKey>('web_push');
  const [testTargetURL, setTestTargetURL] = useState('');
  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState<ProxyTestResponse | null>(null);
  const [testErr, setTestErr] = useState('');
  const [copiedSnippet, setCopiedSnippet] = useState(false);

  const populateFromSettings = useCallback((op?: OutboundProxySettings) => {
    const mode = (op?.mode || 'env') as OutboundProxyGlobalMode;
    setGlobalMode(mode);
    setHttpsProxy(op?.https_proxy || '');
    setHttpProxy(op?.http_proxy || '');
    setNoProxyText((op?.no_proxy || []).join(', '));
    setGlobalUsername(op?.username || '');
    setGlobalPassword('');
    setGlobalPasswordSet(Boolean(op?.password_set));
    setGlobalClearPassword(false);

    const buildDraft = (key: ProxyServiceKey): ServiceDraft => {
      const src = op?.[key];
      return {
        mode: (src?.mode || 'inherit') as ServiceProxyMode,
        proxy_url: src?.proxy_url || '',
        username: src?.username || '',
        password: '',
        password_set: Boolean(src?.password_set),
        clear_password: false,
      };
    };
    setServices({
      web_push: buildDraft('web_push'),
      github: buildDraft('github'),
      oidc: buildDraft('oidc'),
      cf_access: buildDraft('cf_access'),
    });
  }, []);

  useEffect(() => {
    if (serverSettings) {
      populateFromSettings(serverSettings.outbound_proxy);
    }
  }, [serverSettings, populateFromSettings]);

  const updateService = (key: ProxyServiceKey, patch: Partial<ServiceDraft>) => {
    setServices((prev) => ({
      ...prev,
      [key]: { ...prev[key], ...patch },
    }));
  };

  const buildOutboundProxyPayload = () => {
    const svcPayload = (key: ProxyServiceKey) => {
      const s = services[key];
      return {
        mode: s.mode,
        proxy_url: s.proxy_url.trim(),
        username: s.username.trim(),
        password: s.password,
        clear_password: s.clear_password,
      };
    };
    return {
      mode: globalMode,
      http_proxy: httpProxy.trim(),
      https_proxy: httpsProxy.trim(),
      no_proxy: parseNoProxyInput(noProxyText),
      username: globalUsername.trim(),
      password: globalPassword,
      clear_password: globalClearPassword,
      web_push: svcPayload('web_push'),
      github: svcPayload('github'),
      oidc: svcPayload('oidc'),
      cf_access: svcPayload('cf_access'),
    };
  };

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    setSaving(true);
    setMsg('');
    setErr('');
    try {
      const res = await apiFetch<ServerSettingsResponse>('/api/v1/settings/server', {
        method: 'PUT',
        body: JSON.stringify({
          outbound_proxy: buildOutboundProxyPayload(),
        }),
      });
      onUpdated(res);
      populateFromSettings(res.outbound_proxy);
      setMsg('アウトバウンド Proxy 設定を暗号化保存し、即時反映しました（再起動不要）。');
    } catch (error: any) {
      setErr(error.message || 'Proxy 設定の保存に失敗しました');
    } finally {
      setSaving(false);
    }
  };

  const handleReset = async () => {
    if (!window.confirm('DB に保存された設定オーバーライドを削除し、起動時の設定ファイル／環境変数に戻しますか？')) {
      return;
    }
    setSaving(true);
    setMsg('');
    setErr('');
    try {
      const res = await apiFetch<ServerSettingsResponse>('/api/v1/settings/server/reset', {
        method: 'POST',
      });
      onUpdated(res);
      populateFromSettings(res.outbound_proxy);
      setMsg('起動時の設定ファイル／環境変数の値にリセットしました。');
    } catch (error: any) {
      setErr(error.message || '設定のリセットに失敗しました');
    } finally {
      setSaving(false);
    }
  };

  const handleTestConnectivity = async () => {
    setTesting(true);
    setTestResult(null);
    setTestErr('');
    try {
      const res = await apiFetch<ProxyTestResponse>('/api/v1/settings/proxy/test', {
        method: 'POST',
        body: JSON.stringify({
          service: testService,
          target_url: testTargetURL.trim(),
          outbound_proxy: buildOutboundProxyPayload(),
        }),
      });
      setTestResult(res);
    } catch (error: any) {
      setTestErr(error.message || '疎通テストの実行に失敗しました');
    } finally {
      setTesting(false);
    }
  };

  const agentProxySnippet = `# 1. 既定（社内 mTLS / サーバー間は非 Proxy・直接接続、子プロセス AI CLI はホストの HTTPS_PROXY を継承）
vibe-planet-agent enroll --server https://vibe-planet-agent.example.com --mtls-server https://agent.corp.local:8443 --token vpe_...
vibe-planet-agent service install

# 2. 直接 mTLS は非 Proxy を維持し、外部 Relay のみ企業 Proxy 経由で接続する場合
vibe-planet-agent enroll \\
  --server https://vibe-planet-agent.example.com \\
  --mtls-server https://agent.corp.local:8443 \\
  --proxy-mode relay-only \\
  --proxy http://proxy.corp.local:8080 \\
  --child-https-proxy http://ai-proxy.corp.local:8080 \\
  --child-no-proxy "localhost,127.0.0.1,.corp.local,10.0.0.0/8" \\
  --token vpe_...`;

  const copySnippet = () => {
    navigator.clipboard.writeText(agentProxySnippet);
    setCopiedSnippet(true);
    setTimeout(() => setCopiedSnippet(false), 1800);
  };

  const selectedTestMeta = SERVICE_META.find((m) => m.key === testService) || SERVICE_META[0];

  return (
    <div data-testid="proxy-settings-panel" className="space-y-5">
      {loading && !serverSettings ? (
        <div className="p-8 rounded-xl bg-slate-900/60 border border-slate-800 text-center text-xs text-slate-400">
          プロキシ設定を読み込み中...
        </div>
      ) : (
        <>
          {/* Status Banner */}
          <div className="p-4 rounded-xl bg-slate-900/60 border border-slate-800 flex flex-wrap items-center justify-between gap-3">
            <div className="flex flex-wrap items-center gap-2 text-xs">
              <span
                className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full border font-medium ${
                  serverSettings?.outbound_proxy?.mode === 'custom'
                    ? 'bg-indigo-500/15 border-indigo-500/35 text-indigo-300'
                    : serverSettings?.outbound_proxy?.mode === 'direct'
                    ? 'bg-amber-500/15 border-amber-500/35 text-amber-300'
                    : 'bg-emerald-500/15 border-emerald-500/30 text-emerald-300'
                }`}
              >
                <Network className="w-3.5 h-3.5" />
                既定モード: {formatModeLabel(serverSettings?.outbound_proxy?.mode)}
              </span>
              {serverSettings && (
                <span className="text-[11px] px-2 py-0.5 rounded bg-slate-950 border border-slate-800 text-slate-400">
                  ソース: {serverSettings.db_override ? 'DB 保存設定 (AES-256-GCM 暗号化)' : '起動時設定 / 環境変数'}
                </span>
              )}
            </div>
            <button
              type="button"
              onClick={() => onReload()}
              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-300"
            >
              <RefreshCw className={`w-3 h-3 ${loading ? 'animate-spin' : ''}`} /> 再読込
            </button>
          </div>

          {/* Enterprise Traffic Architecture Callout */}
          <div className="p-4 rounded-xl bg-slate-900/50 border border-slate-800 grid grid-cols-1 md:grid-cols-2 gap-3 text-xs">
            <div className="p-3 rounded-lg bg-slate-950/70 border border-slate-800/80">
              <div className="font-semibold text-indigo-300 flex items-center gap-1.5">
                <Globe className="w-3.5 h-3.5" /> サーバー外部通信（通知・GitHub・SSO）
              </div>
              <p className="text-[11px] text-slate-400 mt-1 leading-relaxed">
                Web Push 通知・GitHub API・OIDC / Cloudflare Access はこの画面のポリシーと <code className="text-slate-300">NO_PROXY</code> に従って
                Proxy / Direct を自動選択し、Proxy 経由時でも SSRF 防御を維持します。
              </p>
            </div>
            <div className="p-3 rounded-lg bg-slate-950/70 border border-slate-800/80">
              <div className="font-semibold text-emerald-300 flex items-center gap-1.5">
                <ShieldCheck className="w-3.5 h-3.5" /> エージェント ↔ サーバー間通信（既定: 非 Proxy）
              </div>
              <p className="text-[11px] text-slate-400 mt-1 leading-relaxed">
                Post-Quantum TLS 1.3 mTLS および内部エージェント通信はホストの <code className="text-slate-300">HTTPS_PROXY</code> の影響を受けない
                <strong>非 Proxy（直接接続）</strong>が既定です。外部 Relay のみ Proxy 経由にする運用にも対応しています。
              </p>
            </div>
          </div>

          {msg && (
            <div
              data-testid="proxy-settings-saved"
              className="p-3 rounded-lg bg-emerald-500/10 border border-emerald-500/30 text-emerald-200 text-xs flex items-center gap-2"
            >
              <CheckCircle2 className="w-4 h-4 shrink-0 text-emerald-400" />
              <span>{msg}</span>
            </div>
          )}
          {err && (
            <div className="p-3 rounded-lg bg-rose-500/10 border border-rose-500/30 text-rose-200 text-xs flex items-start gap-2">
              <AlertTriangle className="w-4 h-4 shrink-0 mt-0.5 text-rose-400" />
              <span>{err}</span>
            </div>
          )}

          {serverSettings && !serverSettings.can_edit ? (
            <div className="p-5 rounded-xl bg-slate-900/60 border border-slate-800 space-y-3 text-xs text-slate-300">
              <div className="font-semibold text-white flex items-center gap-2">
                <Lock className="w-4 h-4 text-amber-400" /> 管理者権限が必要です
              </div>
              <p className="text-slate-400">
                アウトバウンド Proxy URL・認証情報・用途別ルーティングを変更するには <code className="text-indigo-300">admin</code> ロールが必要です
                （現在のロール: <code className="text-slate-200">{user.role}</code>）。
              </p>
              <div className="grid grid-cols-2 sm:grid-cols-4 gap-2 pt-1">
                {SERVICE_META.map((item) => (
                  <div key={item.key} className="p-2.5 rounded-lg bg-slate-950/70 border border-slate-800">
                    <div className="text-[11px] text-slate-400">{item.title}</div>
                    <div className="font-mono text-[11px] text-slate-200 mt-1">
                      {formatModeLabel(serverSettings.outbound_proxy?.[item.key]?.mode)}
                    </div>
                  </div>
                ))}
              </div>
            </div>
          ) : (
            <form onSubmit={handleSave} className="space-y-6">
              {/* 1. Global Outbound Proxy Policy */}
              <div className="p-5 rounded-xl bg-slate-900/60 border border-slate-800 space-y-4">
                <div className="flex items-center gap-2">
                  <Network className="w-4 h-4 text-indigo-400" />
                  <div>
                    <h3 className="text-sm font-semibold text-white">共通アウトバウンド Proxy ポリシー</h3>
                    <p className="text-[11px] text-slate-400">
                      個別上書きが「共通設定を継承」の外部通信に適用される既定の Proxy 設定です
                    </p>
                  </div>
                </div>

                <div className="grid grid-cols-1 sm:grid-cols-3 gap-2.5">
                  {(
                    [
                      {
                        id: 'env',
                        title: '環境変数を使用 (ENV)',
                        desc: 'HTTP_PROXY / HTTPS_PROXY / NO_PROXY に従います（未設定時は直接接続）',
                      },
                      {
                        id: 'custom',
                        title: '明示的な Proxy を指定',
                        desc: '企業 Proxy URL・NO_PROXY・Basic 認証を管理画面から暗号化保存します',
                      },
                      {
                        id: 'direct',
                        title: '非 Proxy / 直接接続',
                        desc: '環境変数を無視して既定で直接接続します（通知のみ Proxy 指定等に最適）',
                      },
                    ] as { id: OutboundProxyGlobalMode; title: string; desc: string }[]
                  ).map((opt) => (
                    <button
                      key={opt.id}
                      type="button"
                      data-testid={`proxy-global-mode-${opt.id}`}
                      onClick={() => setGlobalMode(opt.id)}
                      className={`p-3 rounded-xl border text-left transition ${
                        globalMode === opt.id
                          ? 'bg-indigo-600/20 border-indigo-500 text-white'
                          : 'bg-slate-950/60 border-slate-800 text-slate-300 hover:border-slate-700'
                      }`}
                    >
                      <div className="text-xs font-semibold">{opt.title}</div>
                      <div className="text-[11px] text-slate-400 mt-1">{opt.desc}</div>
                    </button>
                  ))}
                </div>

                {globalMode === 'custom' && (
                  <div className="space-y-4 pt-2 border-t border-slate-800/80">
                    <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
                      <div>
                        <label className="block text-xs text-slate-300 mb-1">HTTPS Proxy URL（外部 HTTPS 通信用）</label>
                        <input
                          data-testid="proxy-global-https-url"
                          value={httpsProxy}
                          onChange={(e) => setHttpsProxy(e.target.value)}
                          placeholder="http://proxy.corp.local:8080"
                          className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100 font-mono focus:outline-none focus:border-indigo-500"
                        />
                      </div>
                      <div>
                        <label className="block text-xs text-slate-300 mb-1">HTTP Proxy URL（任意・未指定時は HTTPS Proxy を共用）</label>
                        <input
                          data-testid="proxy-global-http-url"
                          value={httpProxy}
                          onChange={(e) => setHttpProxy(e.target.value)}
                          placeholder="http://proxy.corp.local:8080"
                          className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100 font-mono focus:outline-none focus:border-indigo-500"
                        />
                      </div>
                    </div>

                    <div>
                      <label className="block text-xs text-slate-300 mb-1">
                        NO_PROXY（Proxy を経由しないホスト・ドメイン・CIDR / カンマまたは改行区切り）
                      </label>
                      <input
                        data-testid="proxy-global-no-proxy"
                        value={noProxyText}
                        onChange={(e) => setNoProxyText(e.target.value)}
                        placeholder="localhost, 127.0.0.1, 10.0.0.0/8, 172.16.0.0/12, .corp.local"
                        className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100 font-mono focus:outline-none focus:border-indigo-500"
                      />
                    </div>

                    <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
                      <div>
                        <label className="block text-xs text-slate-300 mb-1">Proxy Basic 認証ユーザー名（任意）</label>
                        <input
                          data-testid="proxy-global-username"
                          value={globalUsername}
                          onChange={(e) => setGlobalUsername(e.target.value)}
                          placeholder="proxy-service-account"
                          className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100 font-mono focus:outline-none focus:border-indigo-500"
                        />
                      </div>
                      <div>
                        <div className="flex items-center justify-between mb-1">
                          <label className="text-xs text-slate-300">Proxy Basic 認証パスワード（任意）</label>
                          {globalPasswordSet && !globalClearPassword && (
                            <span
                              data-testid="proxy-global-password-set"
                              className="text-[10px] px-1.5 py-0.2 rounded bg-emerald-500/15 text-emerald-300"
                            >
                              設定済み (暗号化保存)
                            </span>
                          )}
                        </div>
                        <input
                          data-testid="proxy-global-password"
                          type="password"
                          autoComplete="new-password"
                          disabled={globalClearPassword}
                          value={globalPassword}
                          onChange={(e) => setGlobalPassword(e.target.value)}
                          placeholder={
                            globalPasswordSet
                              ? '変更する場合のみ入力（空欄で既存を維持）'
                              : '認証が必要な場合のみ入力'
                          }
                          className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100 font-mono disabled:opacity-50 focus:outline-none focus:border-indigo-500"
                        />
                        {globalPasswordSet && (
                          <label className="inline-flex items-center gap-1.5 mt-1.5 text-[11px] text-slate-400 cursor-pointer">
                            <input
                              data-testid="proxy-global-clear-password"
                              type="checkbox"
                              checked={globalClearPassword}
                              onChange={(e) => {
                                setGlobalClearPassword(e.target.checked);
                                if (e.target.checked) setGlobalPassword('');
                              }}
                              className="rounded border-slate-700 bg-slate-950"
                            />
                            保存済みのパスワードをクリアする
                          </label>
                        )}
                      </div>
                    </div>
                  </div>
                )}
              </div>

              {/* 2. Per-Service Overrides */}
              <div className="p-5 rounded-xl bg-slate-900/60 border border-slate-800 space-y-4">
                <div>
                  <h3 className="text-sm font-semibold text-white">用途別プロキシ上書き（通信分離）</h3>
                  <p className="text-[11px] text-slate-400 mt-0.5">
                    例: 通知（Web Push）と GitHub は企業 Proxy 経由、社内 OIDC (Keycloak) は非 Proxy (Direct) に分離できます
                  </p>
                </div>

                <div className="space-y-3">
                  {SERVICE_META.map((item) => {
                    const Icon = item.icon;
                    const draft = services[item.key];
                    return (
                      <div
                        key={item.key}
                        className="p-3.5 rounded-xl bg-slate-950/70 border border-slate-800 space-y-3"
                      >
                        <div className="flex flex-wrap items-center justify-between gap-3">
                          <div className="flex items-start gap-2.5 min-w-0">
                            <Icon className="w-4 h-4 text-indigo-400 shrink-0 mt-0.5" />
                            <div>
                              <div className="text-xs font-semibold text-slate-100">{item.title}</div>
                              <div className="text-[11px] text-slate-400 mt-0.5">{item.desc}</div>
                            </div>
                          </div>
                          <select
                            data-testid={`proxy-service-${item.key}-mode`}
                            aria-label={`${item.title} の Proxy モード`}
                            value={draft.mode}
                            onChange={(e) => updateService(item.key, { mode: e.target.value as ServiceProxyMode })}
                            className="bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs text-slate-100 focus:outline-none focus:border-indigo-500"
                          >
                            <option value="inherit">共通設定を継承 (inherit)</option>
                            <option value="direct">非 Proxy / 直接接続 (direct)</option>
                            <option value="env">環境変数を使用 (env)</option>
                            <option value="custom">個別 Proxy URL を指定 (custom)</option>
                          </select>
                        </div>

                        {draft.mode === 'custom' && (
                          <div className="grid grid-cols-1 md:grid-cols-3 gap-3 pt-2 border-t border-slate-800/70">
                            <div>
                              <label className="block text-[11px] text-slate-400 mb-1">個別 Proxy URL</label>
                              <input
                                data-testid={`proxy-service-${item.key}-url`}
                                value={draft.proxy_url}
                                onChange={(e) => updateService(item.key, { proxy_url: e.target.value })}
                                placeholder="http://proxy.corp.local:3128"
                                className="w-full bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs text-slate-100 font-mono focus:outline-none focus:border-indigo-500"
                              />
                            </div>
                            <div>
                              <label className="block text-[11px] text-slate-400 mb-1">Basic 認証ユーザー名</label>
                              <input
                                data-testid={`proxy-service-${item.key}-username`}
                                value={draft.username}
                                onChange={(e) => updateService(item.key, { username: e.target.value })}
                                placeholder="任意"
                                className="w-full bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs text-slate-100 font-mono focus:outline-none focus:border-indigo-500"
                              />
                            </div>
                            <div>
                              <div className="flex items-center justify-between mb-1">
                                <label className="text-[11px] text-slate-400">Basic 認証パスワード</label>
                                {draft.password_set && !draft.clear_password && (
                                  <span
                                    data-testid={`proxy-service-${item.key}-password-set`}
                                    className="text-[10px] px-1.5 py-0.2 rounded bg-emerald-500/15 text-emerald-300"
                                  >
                                    設定済み
                                  </span>
                                )}
                              </div>
                              <input
                                data-testid={`proxy-service-${item.key}-password`}
                                type="password"
                                autoComplete="new-password"
                                disabled={draft.clear_password}
                                value={draft.password}
                                onChange={(e) => updateService(item.key, { password: e.target.value })}
                                placeholder={draft.password_set ? '変更時のみ入力' : '任意'}
                                className="w-full bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs text-slate-100 font-mono disabled:opacity-50 focus:outline-none focus:border-indigo-500"
                              />
                              {draft.password_set && (
                                <label className="inline-flex items-center gap-1 mt-1 text-[10px] text-slate-400 cursor-pointer">
                                  <input
                                    data-testid={`proxy-service-${item.key}-clear-password`}
                                    type="checkbox"
                                    checked={draft.clear_password}
                                    onChange={(e) =>
                                      updateService(item.key, {
                                        clear_password: e.target.checked,
                                        password: e.target.checked ? '' : draft.password,
                                      })
                                    }
                                    className="rounded border-slate-700 bg-slate-950"
                                  />
                                  パスワードをクリア
                                </label>
                              )}
                            </div>
                          </div>
                        )}
                      </div>
                    );
                  })}
                </div>
              </div>

              {/* 3. Live Connectivity Test (tests unsaved draft before saving!) */}
              <div className="p-5 rounded-xl bg-slate-900/60 border border-slate-800 space-y-3.5">
                <div>
                  <h3 className="text-sm font-semibold text-white flex items-center gap-2">
                    <Play className="w-4 h-4 text-emerald-400" />
                    疎通テスト（保存前のドラフト設定で検証可能）
                  </h3>
                  <p className="text-[11px] text-slate-400 mt-0.5">
                    指定した用途の経路（Proxy 経由 / Direct）と Basic 認証を HEAD リクエストで即座に検証します（パスワードは出力されません）
                  </p>
                </div>

                <div className="grid grid-cols-1 md:grid-cols-12 gap-2.5">
                  <div className="md:col-span-3">
                    <select
                      data-testid="proxy-test-service"
                      aria-label="疎通テスト対象の用途"
                      value={testService}
                      onChange={(e) => setTestService(e.target.value as ProxyServiceKey)}
                      className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100 focus:outline-none focus:border-indigo-500"
                    >
                      {SERVICE_META.map((m) => (
                        <option key={m.key} value={m.key}>
                          {m.title}
                        </option>
                      ))}
                    </select>
                  </div>
                  <div className="md:col-span-6">
                    <input
                      data-testid="proxy-test-target-url"
                      value={testTargetURL}
                      onChange={(e) => setTestTargetURL(e.target.value)}
                      placeholder={`テスト先 URL（空欄時: ${selectedTestMeta.defaultTarget}）`}
                      className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs font-mono text-slate-100 focus:outline-none focus:border-indigo-500"
                    />
                  </div>
                  <div className="md:col-span-3">
                    <button
                      type="button"
                      data-testid="proxy-test-run"
                      disabled={testing}
                      onClick={handleTestConnectivity}
                      className="w-full inline-flex items-center justify-center gap-1.5 px-3 py-2 rounded-lg bg-slate-800 hover:bg-slate-700 border border-slate-700 disabled:opacity-50 text-xs text-slate-100 font-medium"
                    >
                      <RefreshCw className={`w-3.5 h-3.5 ${testing ? 'animate-spin' : ''}`} />
                      {testing ? '検証中...' : '疎通テスト'}
                    </button>
                  </div>
                </div>

                {testErr && (
                  <div
                    data-testid="proxy-test-result"
                    className="p-3 rounded-lg bg-rose-500/10 border border-rose-500/35 text-rose-200 text-xs"
                  >
                    検証エラー: {testErr}
                  </div>
                )}

                {testResult && (
                  <div
                    data-testid="proxy-test-result"
                    className={`p-3 rounded-lg border text-xs space-y-1 ${
                      testResult.ok
                        ? 'bg-emerald-500/10 border-emerald-500/35 text-emerald-200'
                        : 'bg-rose-500/10 border-rose-500/35 text-rose-200'
                    }`}
                  >
                    <div className="font-semibold flex items-center gap-1.5">
                      {testResult.ok ? (
                        <>
                          <CheckCircle2 className="w-3.5 h-3.5 text-emerald-400" />
                          疎通成功（HTTP {testResult.status_code} / {testResult.latency_ms}ms）
                        </>
                      ) : (
                        <>
                          <AlertTriangle className="w-3.5 h-3.5 text-rose-400" />
                          {testResult.proxy_auth_required
                            ? 'Proxy 認証エラー (HTTP 407 Proxy Authentication Required)'
                            : '疎通失敗'}
                        </>
                      )}
                    </div>
                    <div className="font-mono text-[11px] opacity-90 break-all space-y-0.5">
                      <div>
                        経路: {testResult.route === 'proxy' ? `Proxy 経由 (${testResult.proxy_url})` : '直接接続 (Direct)'}
                      </div>
                      <div>宛先: {testResult.target_url}</div>
                      {testResult.error && <div>詳細: {testResult.error}</div>}
                    </div>
                  </div>
                )}
              </div>

              {/* 4. Agent & CLI Enterprise Proxy Reference */}
              <div className="p-5 rounded-xl bg-slate-900/60 border border-slate-800 space-y-3">
                <div className="flex items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <Terminal className="w-4 h-4 text-slate-400" />
                    <div>
                      <h3 className="text-xs font-semibold text-white">エージェント側（vibe-planet-agent）プロキシ設定例</h3>
                      <p className="text-[11px] text-slate-400">
                        エージェント↔サーバー間は既定で非 Proxy です。OS サービス化時はホストの外部 Proxy 環境変数を自動永続化します
                      </p>
                    </div>
                  </div>
                  <button
                    type="button"
                    onClick={copySnippet}
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded bg-slate-800 hover:bg-slate-700 text-xs text-slate-300 shrink-0"
                  >
                    {copiedSnippet ? <Check className="w-3.5 h-3.5 text-emerald-400" /> : <Copy className="w-3.5 h-3.5" />}
                    {copiedSnippet ? 'Copied' : 'Copy'}
                  </button>
                </div>
                <pre className="text-[11px] font-mono text-indigo-200 bg-slate-950/90 border border-slate-800 rounded-lg p-3 overflow-x-auto">
                  {agentProxySnippet}
                </pre>
              </div>

              {/* Action Footer */}
              <div className="flex flex-wrap items-center justify-between gap-3 pt-1">
                <div>
                  {serverSettings?.db_override && (
                    <button
                      type="button"
                      disabled={saving}
                      onClick={handleReset}
                      className="inline-flex items-center gap-1.5 px-3 py-2 rounded-lg bg-slate-900 hover:bg-slate-800 border border-slate-700 text-xs text-slate-300 disabled:opacity-50"
                    >
                      <RotateCcw className="w-3.5 h-3.5" /> 起動時設定に戻す
                    </button>
                  )}
                </div>
                <button
                  type="submit"
                  data-testid="proxy-settings-save"
                  disabled={saving}
                  className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-500 disabled:opacity-50 text-white text-xs font-medium shadow-lg shadow-indigo-950/50"
                >
                  <Save className="w-3.5 h-3.5" />
                  {saving ? '検証・保存中...' : 'プロキシ設定を保存して即時反映'}
                </button>
              </div>
            </form>
          )}
        </>
      )}
    </div>
  );
}
