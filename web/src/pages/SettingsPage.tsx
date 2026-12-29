import { useCallback, useEffect, useState } from 'react';
import {
  Activity,
  AlertTriangle,
  ArrowRight,
  Bell,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Copy,
  Download,
  FileDiff,
  Fingerprint,
  GitBranch,
  GitCommit,
  Globe,
  Key,
  KeyRound,
  Lock,
  LogOut,
  MessageSquare,
  Network,
  Plus,
  RefreshCw,
  RotateCcw,
  Save,
  Server,
  Settings,
  Shield,
  ShieldAlert,
  ShieldCheck,
  Sparkles,
  Terminal,
  Trash2,
  User as UserIcon,
} from 'lucide-react';
import {
  Agent,
  AuditLog,
  AuthConfig,
  FilterPresetCategory,
  OIDCDiscoveryInfo,
  PATRecord,
  PasskeyRecord,
  ServerSettingsResponse,
  SessionRecord,
  User,
  UserChatSettings,
  UserModelSettings,
  UserNotificationSettings,
  UserReviewSettings,
  UserSettingsResponse,
  UserWorktreeSettings,
  WorktreeLocationMode,
  apiFetch,
  registerPasskey,
} from '../api/client';
import { ModelSettingsPanel } from '../components/ModelSettingsPanel';
import { NotificationSettingsPanel } from '../components/NotificationSettingsPanel';
import { ProxySettingsPanel } from '../components/ProxySettingsPanel';
import { countActiveModelFilterProviders, useUserModelSettings } from '../utils/models';
import {
  defaultUserChatSettings,
  normalizeUserChatSettings,
  setUserChatSettingsCache,
  useUserChatSettings,
} from '../utils/chatSettings';
import { evaluateFilterPreview } from '../utils/reviewFilterPreview';

export type SettingsTab = 'account' | 'chat' | 'notifications' | 'models' | 'review' | 'worktree' | 'security' | 'mcp' | 'auth' | 'proxy' | 'system';

export const VALID_SETTINGS_TABS = new Set<SettingsTab>([
  'account',
  'chat',
  'notifications',
  'models',
  'review',
  'worktree',
  'security',
  'mcp',
  'auth',
  'proxy',
  'system',
]);

interface Props {
  user: User;
  hasPassword: boolean;
  authConfig: AuthConfig;
  agents?: Agent[];
  activeTab: SettingsTab;
  onSelectTab: (tab: SettingsTab) => void;
  onUserUpdated: (user: User, hasPassword?: boolean) => void;
  onAuthConfigRefresh: () => void;
  onLoggedOut: () => void;
  onNotificationSettingsChanged?: (settings: UserNotificationSettings) => void;
  onWebPushSubscriptionChanged?: (subscribed: boolean) => void;
  onModelSettingsChanged?: (settings: UserModelSettings) => void;
}

const MCP_TOOLS = [
  { name: 'list_projects', desc: '認証ユーザーのプロジェクト一覧を取得' },
  { name: 'list_agents', desc: '登録済み mTLS エージェントとオンライン状態を取得' },
  { name: 'list_tasks', desc: 'Kanban タスク一覧を取得（project_id / status でフィルタ可）' },
  { name: 'create_task', desc: '指定プロジェクトに新しい Kanban タスクを作成' },
  { name: 'move_task', desc: 'Kanban タスクのステータスカラムを変更' },
];

function splitCSV(raw: string): string[] {
  return raw
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean);
}

function Toggle({
  checked,
  onChange,
  disabled,
  label,
  description,
}: {
  checked: boolean;
  onChange: (next: boolean) => void;
  disabled?: boolean;
  label: string;
  description?: string;
}) {
  return (
    <label
      className={`flex items-start justify-between gap-4 p-3 rounded-lg bg-slate-950/60 border border-slate-800 ${
        disabled ? 'opacity-60 cursor-not-allowed' : 'cursor-pointer hover:border-slate-700'
      }`}
    >
      <div className="min-w-0">
        <div className="text-xs font-medium text-slate-100">{label}</div>
        {description && <div className="text-[11px] text-slate-400 mt-0.5">{description}</div>}
      </div>
      <button
        type="button"
        role="switch"
        aria-label={label}
        aria-checked={checked}
        disabled={disabled}
        onClick={() => !disabled && onChange(!checked)}
        className={`relative inline-flex h-5 w-9 shrink-0 items-center rounded-full transition-colors ${
          checked ? 'bg-indigo-600' : 'bg-slate-700'
        }`}
      >
        <span
          className={`inline-block h-3.5 w-3.5 transform rounded-full bg-white transition-transform ${
            checked ? 'translate-x-4.5' : 'translate-x-1'
          }`}
        />
      </button>
    </label>
  );
}

export function SettingsPage({
  user,
  hasPassword,
  authConfig,
  agents = [],
  activeTab,
  onSelectTab,
  onUserUpdated,
  onAuthConfigRefresh,
  onLoggedOut,
  onNotificationSettingsChanged,
  onWebPushSubscriptionChanged,
  onModelSettingsChanged,
}: Props) {
  const cachedModelSettings = useUserModelSettings();
  const cachedChatSettings = useUserChatSettings();
  const activeModelFilterCount = countActiveModelFilterProviders(cachedModelSettings);
  // Account & Profile state
  const [displayName, setDisplayName] = useState(user.display_name || '');
  const [email, setEmail] = useState(user.email || '');
  const [profileBusy, setProfileBusy] = useState(false);
  const [profileMsg, setProfileMsg] = useState('');
  const [profileErr, setProfileErr] = useState('');

  const [currentPassword, setCurrentPassword] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [pwBusy, setPwBusy] = useState(false);
  const [pwMsg, setPwMsg] = useState('');
  const [pwErr, setPwErr] = useState('');

  // Security state (Passkeys, PATs, Sessions, Audit Logs)
  const [passkeys, setPasskeys] = useState<PasskeyRecord[]>([]);
  const [sessions, setSessions] = useState<SessionRecord[]>([]);
  const [currentSessionId, setCurrentSessionId] = useState('');
  const [pats, setPats] = useState<PATRecord[]>([]);
  const [auditLogs, setAuditLogs] = useState<AuditLog[]>([]);
  const [pkName, setPkName] = useState('');
  const [patName, setPatName] = useState('');
  const [patExpiryDays, setPatExpiryDays] = useState(90);
  const [newPatSecret, setNewPatSecret] = useState('');
  const [secMsg, setSecMsg] = useState('');
  const [secErr, setSecErr] = useState('');

  // Copy feedback
  const [copiedKey, setCopiedKey] = useState('');

  // Server / Auth Settings (OIDC, Cloudflare Access, General Policy)
  const [serverSettings, setServerSettings] = useState<ServerSettingsResponse | null>(null);
  const [settingsLoading, setSettingsLoading] = useState(false);
  const [settingsBusy, setSettingsBusy] = useState(false);
  const [settingsMsg, setSettingsMsg] = useState('');
  const [settingsErr, setSettingsErr] = useState('');

  // Editable form fields for Auth / OIDC
  const [allowRegistration, setAllowRegistration] = useState(authConfig.allow_registration);
  const [sessionTTLHours, setSessionTTLHours] = useState(168);
  const [agentCertTTLDays, setAgentCertTTLDays] = useState(14);

  const [oidcEnabled, setOidcEnabled] = useState(false);
  const [oidcDisplayName, setOidcDisplayName] = useState('SSO (OIDC)');
  const [oidcIssuerURL, setOidcIssuerURL] = useState('');
  const [oidcClientID, setOidcClientID] = useState('');
  const [oidcClientSecret, setOidcClientSecret] = useState('');
  const [oidcClientSecretSet, setOidcClientSecretSet] = useState(false);
  const [oidcClearSecret, setOidcClearSecret] = useState(false);
  const [oidcScopes, setOidcScopes] = useState('openid, profile, email');
  const [oidcGroupsClaim, setOidcGroupsClaim] = useState('groups');
  const [oidcAdminGroups, setOidcAdminGroups] = useState('');
  const [oidcAllowedGroups, setOidcAllowedGroups] = useState('');
  const [oidcAutoCreate, setOidcAutoCreate] = useState(true);
  const [oidcTesting, setOidcTesting] = useState(false);
  const [oidcDiscovery, setOidcDiscovery] = useState<OIDCDiscoveryInfo | null>(null);
  const [oidcTestErr, setOidcTestErr] = useState('');

  const [cfEnabled, setCfEnabled] = useState(false);
  const [cfTeamDomain, setCfTeamDomain] = useState('');
  const [cfAudience, setCfAudience] = useState('');
  const [cfAutoLogin, setCfAutoLogin] = useState(false);

  // User Review & Auto-commit / Sensitive Filter Settings
  const [reviewSettings, setReviewSettings] = useState<UserReviewSettings>({
    auto_commit_on_apply: false,
    auto_commit_message_mode: 'auto',
    auto_commit_message_language: 'auto',
    auto_commit_message_provider: '',
    auto_commit_message_template: 'chore: apply reviewed changes ({count} files)',
    sensitive_filter_enabled: true,
    filter_new_files_only: true,
    disabled_preset_categories: [],
    custom_deny_patterns: [],
    custom_allow_patterns: [],
  });
  const [filterPresets, setFilterPresets] = useState<FilterPresetCategory[]>([]);
  const [customDenyText, setCustomDenyText] = useState('');
  const [customAllowText, setCustomAllowText] = useState('');
  const [expandedPresetIds, setExpandedPresetIds] = useState<Record<string, boolean>>({});
  const [filterTestPath, setFilterTestPath] = useState('');
  const [filterTestIsNew, setFilterTestIsNew] = useState(true);
  const [reviewLoading, setReviewLoading] = useState(false);
  const [reviewBusy, setReviewBusy] = useState(false);
  const [reviewMsg, setReviewMsg] = useState('');
  const [reviewErr, setReviewErr] = useState('');

  // Git Worktree settings
  const [worktreeSettings, setWorktreeSettings] = useState<UserWorktreeSettings>({
    location_mode: 'agent_default',
    custom_base_dir: '',
    default_branch_prefix: 'vp/',
    default_merge_strategy: 'merge',
    auto_delete_branch_on_remove: false,
  });
  const [worktreeBusy, setWorktreeBusy] = useState(false);
  const [worktreeMsg, setWorktreeMsg] = useState('');
  const [worktreeErr, setWorktreeErr] = useState('');

  // Chat display & scroll settings
  const [chatSettings, setChatSettings] = useState<UserChatSettings>(() => defaultUserChatSettings());
  const [chatBusy, setChatBusy] = useState(false);
  const [chatMsg, setChatMsg] = useState('');
  const [chatErr, setChatErr] = useState('');

  useEffect(() => {
    setDisplayName(user.display_name || '');
    setEmail(user.email || '');
  }, [user.display_name, user.email]);

  const copyText = async (key: string, text: string) => {
    try {
      await navigator.clipboard.writeText(text);
      setCopiedKey(key);
      setTimeout(() => setCopiedKey((prev) => (prev === key ? '' : prev)), 2000);
    } catch {
      // ignore clipboard errors
    }
  };

  const loadSecurityData = useCallback(async () => {
    const [pk, se, pt, au] = await Promise.all([
      apiFetch<{ passkeys: PasskeyRecord[] }>('/api/v1/auth/passkeys'),
      apiFetch<{ sessions: SessionRecord[]; current_session_id: string }>('/api/v1/auth/sessions'),
      apiFetch<{ tokens: PATRecord[] }>('/api/v1/auth/pats'),
      apiFetch<{ audit_logs: AuditLog[] }>('/api/v1/audit-logs'),
    ]);
    setPasskeys(pk.passkeys || []);
    setSessions(se.sessions || []);
    setCurrentSessionId(se.current_session_id || '');
    setPats(pt.tokens || []);
    setAuditLogs(au.audit_logs || []);
  }, []);

  const populateServerSettingsForm = useCallback((s: ServerSettingsResponse) => {
    setServerSettings(s);
    setAllowRegistration(s.allow_registration);
    setSessionTTLHours(s.session_ttl_hours);
    setAgentCertTTLDays(s.agent_cert_ttl_days);

    setOidcEnabled(s.oidc.enabled);
    setOidcDisplayName(s.oidc.display_name || 'SSO (OIDC)');
    setOidcIssuerURL(s.oidc.issuer_url || '');
    setOidcClientID(s.oidc.client_id || '');
    setOidcClientSecret('');
    setOidcClientSecretSet(!!s.oidc.client_secret_set);
    setOidcClearSecret(false);
    setOidcScopes((s.oidc.scopes && s.oidc.scopes.length > 0 ? s.oidc.scopes : ['openid', 'profile', 'email']).join(', '));
    setOidcGroupsClaim(s.oidc.groups_claim || 'groups');
    setOidcAdminGroups((s.oidc.admin_groups || []).join(', '));
    setOidcAllowedGroups((s.oidc.allowed_groups || []).join(', '));
    setOidcAutoCreate(s.oidc.auto_create);

    setCfEnabled(s.cloudflare_access.enabled);
    setCfTeamDomain(s.cloudflare_access.team_domain || '');
    setCfAudience(s.cloudflare_access.audience || '');
    setCfAutoLogin(s.cloudflare_access.auto_login);
  }, []);

  const loadServerSettings = useCallback(async () => {
    setSettingsLoading(true);
    try {
      const res = await apiFetch<ServerSettingsResponse>('/api/v1/settings/server');
      populateServerSettingsForm(res);
    } catch (e: any) {
      setSettingsErr(e.message || '設定の読み込みに失敗しました');
    } finally {
      setSettingsLoading(false);
    }
  }, [populateServerSettingsForm]);

  const loadUserReviewSettings = useCallback(async () => {
    setReviewLoading(true);
    setReviewErr('');
    try {
      const res = await apiFetch<UserSettingsResponse>('/api/v1/settings/user');
      if (res.review) {
        setReviewSettings({
          auto_commit_message_mode: 'auto',
          auto_commit_message_language: 'auto',
          auto_commit_message_provider: '',
          ...res.review,
        });
        setCustomDenyText((res.review.custom_deny_patterns || []).join('\n'));
        setCustomAllowText((res.review.custom_allow_patterns || []).join('\n'));
      }
      if (res.worktree) {
        setWorktreeSettings({
          location_mode: res.worktree.location_mode || 'agent_default',
          custom_base_dir: res.worktree.custom_base_dir || '',
          default_branch_prefix: res.worktree.default_branch_prefix || 'vp/',
          default_merge_strategy: res.worktree.default_merge_strategy || 'merge',
          auto_delete_branch_on_remove: Boolean(res.worktree.auto_delete_branch_on_remove),
        });
      }
      if (res.chat) {
        const normalizedChat = normalizeUserChatSettings(res.chat);
        setChatSettings(normalizedChat);
        setUserChatSettingsCache(normalizedChat);
      }
      if (Array.isArray(res.presets)) {
        setFilterPresets(res.presets);
      }
    } catch (e: any) {
      setReviewErr(e.message || 'レビュー設定の読み込みに失敗しました');
    } finally {
      setReviewLoading(false);
    }
  }, []);

  useEffect(() => {
    if (activeTab === 'review' || activeTab === 'worktree' || activeTab === 'chat') {
      loadUserReviewSettings().catch(() => {});
    } else if (activeTab === 'security') {
      loadSecurityData().catch(() => {});
    } else if (activeTab === 'auth' || activeTab === 'proxy' || activeTab === 'system') {
      loadServerSettings().catch(() => {});
    }
  }, [activeTab, loadUserReviewSettings, loadSecurityData, loadServerSettings]);

  // Handlers: Profile & Password
  const handleSaveProfile = async (e: React.FormEvent) => {
    e.preventDefault();
    setProfileBusy(true);
    setProfileMsg('');
    setProfileErr('');
    try {
      const res = await apiFetch<{ user: User }>('/api/v1/auth/profile', {
        method: 'PUT',
        body: JSON.stringify({ display_name: displayName, email }),
      });
      onUserUpdated(res.user);
      setProfileMsg('プロフィールを更新しました。');
    } catch (err: any) {
      setProfileErr(err.message);
    } finally {
      setProfileBusy(false);
    }
  };

  const handleChangePassword = async (e: React.FormEvent) => {
    e.preventDefault();
    setPwMsg('');
    setPwErr('');
    if (newPassword.length < 10) {
      setPwErr('新しいパスワードは 10 文字以上にしてください。');
      return;
    }
    if (newPassword !== confirmPassword) {
      setPwErr('確認用パスワードが一致しません。');
      return;
    }
    setPwBusy(true);
    try {
      await apiFetch('/api/v1/auth/password', {
        method: 'POST',
        body: JSON.stringify({
          current_password: currentPassword,
          new_password: newPassword,
        }),
      });
      setCurrentPassword('');
      setNewPassword('');
      setConfirmPassword('');
      onUserUpdated(user, true);
      setPwMsg('パスワードを更新しました。');
    } catch (err: any) {
      setPwErr(err.message);
    } finally {
      setPwBusy(false);
    }
  };

  // Handlers: Security
  const handleRegisterPasskey = async (e: React.FormEvent) => {
    e.preventDefault();
    setSecErr('');
    setSecMsg('');
    try {
      await registerPasskey(pkName.trim() || 'My Passkey');
      setPkName('');
      setSecMsg('Passkey を登録しました。次回からパスワードレスでログインできます。');
      loadSecurityData();
    } catch (err: any) {
      setSecErr(err.message);
    }
  };

  const handleCreatePAT = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!patName.trim()) return;
    setSecErr('');
    try {
      const res = await apiFetch<{ secret: string }>('/api/v1/auth/pats', {
        method: 'POST',
        body: JSON.stringify({ name: patName.trim(), expires_in_days: patExpiryDays }),
      });
      setNewPatSecret(res.secret);
      setPatName('');
      loadSecurityData();
    } catch (err: any) {
      setSecErr(err.message);
    }
  };

  const handleRevokeAll = async () => {
    await apiFetch('/api/v1/auth/sessions/revoke-all', { method: 'POST' });
    onLoggedOut();
  };

  // Handlers: Auth / OIDC / Cloudflare Access
  const handleTestOIDC = async () => {
    setOidcTestErr('');
    setOidcDiscovery(null);
    if (!oidcIssuerURL.trim()) {
      setOidcTestErr('Issuer URL を入力してください。');
      return;
    }
    setOidcTesting(true);
    try {
      const res = await apiFetch<{ ok: boolean; discovery: OIDCDiscoveryInfo }>('/api/v1/settings/oidc/test', {
        method: 'POST',
        body: JSON.stringify({ issuer_url: oidcIssuerURL.trim() }),
      });
      setOidcDiscovery(res.discovery);
    } catch (err: any) {
      setOidcTestErr(err.message);
    } finally {
      setOidcTesting(false);
    }
  };

  const handleSaveServerSettings = async (e: React.FormEvent) => {
    e.preventDefault();
    setSettingsBusy(true);
    setSettingsMsg('');
    setSettingsErr('');
    try {
      const res = await apiFetch<ServerSettingsResponse>('/api/v1/settings/server', {
        method: 'PUT',
        body: JSON.stringify({
          allow_registration: allowRegistration,
          session_ttl_hours: Number(sessionTTLHours) || 168,
          agent_cert_ttl_days: Number(agentCertTTLDays) || 14,
          oidc: {
            enabled: oidcEnabled,
            display_name: oidcDisplayName,
            issuer_url: oidcIssuerURL,
            client_id: oidcClientID,
            client_secret: oidcClientSecret,
            clear_client_secret: oidcClearSecret,
            scopes: splitCSV(oidcScopes),
            groups_claim: oidcGroupsClaim,
            admin_groups: splitCSV(oidcAdminGroups),
            allowed_groups: splitCSV(oidcAllowedGroups),
            auto_create: oidcAutoCreate,
          },
          cloudflare_access: {
            enabled: cfEnabled,
            team_domain: cfTeamDomain,
            audience: cfAudience,
            auto_login: cfAutoLogin,
          },
        }),
      });
      populateServerSettingsForm(res);
      onAuthConfigRefresh();
      setSettingsMsg('サーバー設定を暗号化保存し、即時反映しました。');
    } catch (err: any) {
      setSettingsErr(err.message);
    } finally {
      setSettingsBusy(false);
    }
  };

  const handleResetServerSettings = async () => {
    if (!window.confirm('DB に保存された設定オーバーライドを削除し、起動時の設定ファイル／環境変数に戻しますか？')) {
      return;
    }
    setSettingsBusy(true);
    setSettingsMsg('');
    setSettingsErr('');
    try {
      const res = await apiFetch<ServerSettingsResponse>('/api/v1/settings/server/reset', {
        method: 'POST',
      });
      populateServerSettingsForm(res);
      onAuthConfigRefresh();
      setSettingsMsg('起動時の設定ファイル／環境変数の値にリセットしました。');
    } catch (err: any) {
      setSettingsErr(err.message);
    } finally {
      setSettingsBusy(false);
    }
  };

  const mcpEndpoint = `${authConfig.base_url}/api/v1/mcp`;
  const mcpSnippet = JSON.stringify(
    {
      mcpServers: {
        'vibe-planet': {
          url: mcpEndpoint,
          headers: {
            Authorization: 'Bearer <YOUR_PERSONAL_ACCESS_TOKEN>',
          },
        },
      },
    },
    null,
    2
  );

  const callbackURL = serverSettings?.oidc.callback_url || `${authConfig.base_url}/api/v1/auth/oidc/callback`;

  const parseLines = (raw: string): string[] =>
    raw
      .split(/\r?\n/)
      .map((s) => s.trim())
      .filter(Boolean);

  const effectiveReviewSettings: UserReviewSettings = {
    ...reviewSettings,
    custom_deny_patterns: parseLines(customDenyText),
    custom_allow_patterns: parseLines(customAllowText),
  };

  const handleSaveUserReviewSettings = async (e: React.FormEvent) => {
    e.preventDefault();
    setReviewBusy(true);
    setReviewMsg('');
    setReviewErr('');
    try {
      const res = await apiFetch<UserSettingsResponse>('/api/v1/settings/user', {
        method: 'PUT',
        body: JSON.stringify({ review: effectiveReviewSettings }),
      });
      if (res.review) {
        setReviewSettings({
          auto_commit_message_mode: 'auto',
          auto_commit_message_language: 'auto',
          auto_commit_message_provider: '',
          ...res.review,
        });
        setCustomDenyText((res.review.custom_deny_patterns || []).join('\n'));
        setCustomAllowText((res.review.custom_allow_patterns || []).join('\n'));
      }
      if (Array.isArray(res.presets)) {
        setFilterPresets(res.presets);
      }
      setReviewMsg('レビュー・自動コミット設定を保存しました。');
    } catch (err: any) {
      setReviewErr(err.message || '設定の保存に失敗しました');
    } finally {
      setReviewBusy(false);
    }
  };

  const handleSaveUserWorktreeSettings = async (e: React.FormEvent) => {
    e.preventDefault();
    setWorktreeBusy(true);
    setWorktreeMsg('');
    setWorktreeErr('');
    try {
      const res = await apiFetch<UserSettingsResponse>('/api/v1/settings/user', {
        method: 'PUT',
        body: JSON.stringify({ worktree: worktreeSettings }),
      });
      if (res.worktree) {
        setWorktreeSettings(res.worktree);
      }
      setWorktreeMsg('Git Worktree 設定を保存しました。');
    } catch (err: any) {
      setWorktreeErr(err.message || 'Worktree 設定の保存に失敗しました');
    } finally {
      setWorktreeBusy(false);
    }
  };

  const handleSaveUserChatSettings = async (e: React.FormEvent) => {
    e.preventDefault();
    setChatBusy(true);
    setChatMsg('');
    setChatErr('');
    try {
      const res = await apiFetch<UserSettingsResponse>('/api/v1/settings/user', {
        method: 'PUT',
        body: JSON.stringify({ chat: chatSettings }),
      });
      const saved = normalizeUserChatSettings(res.chat || chatSettings);
      setChatSettings(saved);
      setUserChatSettingsCache(saved);
      setChatMsg('チャット表示設定を保存しました。');
    } catch (err: any) {
      setChatErr(err.message || 'チャット設定の保存に失敗しました');
    } finally {
      setChatBusy(false);
    }
  };

  const togglePresetCategory = (categoryId: string, enabled: boolean) => {
    setReviewSettings((prev) => {
      const cur = new Set(prev.disabled_preset_categories || []);
      if (enabled) {
        cur.delete(categoryId);
      } else {
        cur.add(categoryId);
      }
      return { ...prev, disabled_preset_categories: Array.from(cur) };
    });
  };

  const filterPreviewResult = filterTestPath.trim()
    ? evaluateFilterPreview(effectiveReviewSettings, filterPresets, filterTestPath, filterTestIsNew)
    : null;

  const navItems: {
    id: SettingsTab;
    label: string;
    desc: string;
    icon: typeof UserIcon;
    badge?: string;
  }[] = [
    { id: 'account', label: 'アカウント', desc: 'プロフィール・パスワード', icon: UserIcon },
    {
      id: 'chat',
      label: 'チャット',
      desc: '初期スクロール位置・ストリーミング追従',
      icon: MessageSquare,
      badge:
        cachedChatSettings.initial_scroll_position === 'bottom' || cachedChatSettings.auto_scroll_on_stream
          ? 'CUSTOM'
          : undefined,
    },
    { id: 'notifications', label: '通知', desc: 'Web Push・通知イベント・端末管理', icon: Bell },
    {
      id: 'models',
      label: 'モデル表示',
      desc: 'プロバイダー別の表示モデル絞り込み',
      icon: Sparkles,
      badge: activeModelFilterCount > 0 ? `${activeModelFilterCount}件絞込` : undefined,
    },
    {
      id: 'review',
      label: 'レビュー・Git',
      desc: 'Apply 自動コミット・機密フィルタ',
      icon: FileDiff,
      badge: reviewSettings.auto_commit_on_apply ? 'AUTO' : undefined,
    },
    {
      id: 'worktree',
      label: 'Git Worktree',
      desc: '作成先ディレクトリ・既定ブランチ・マージ',
      icon: GitBranch,
      badge: worktreeSettings.location_mode !== 'agent_default' ? worktreeSettings.location_mode.toUpperCase() : undefined,
    },
    { id: 'security', label: 'セキュリティ', desc: 'Passkey・PAT・セッション・監査', icon: Shield },
    { id: 'mcp', label: 'MCP サーバー', desc: '外部エージェント連携', icon: Terminal },
    {
      id: 'auth',
      label: '認証・SSO',
      desc: 'OIDC・CF Access・登録設定',
      icon: KeyRound,
      badge: authConfig.oidc_enabled ? 'OIDC ON' : undefined,
    },
    {
      id: 'proxy',
      label: 'プロキシ・通信',
      desc: '外部通知 Proxy・用途別制御・認証',
      icon: Network,
      badge:
        serverSettings?.outbound_proxy?.mode === 'custom'
          ? 'CUSTOM'
          : serverSettings?.outbound_proxy?.mode === 'direct'
          ? 'DIRECT'
          : undefined,
    },
    { id: 'system', label: 'システム情報', desc: 'PKI Root CA・エンドポイント', icon: Server },
  ];

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-2.5">
          <div className="w-9 h-9 rounded-xl bg-indigo-500/15 border border-indigo-500/40 flex items-center justify-center text-indigo-400">
            <Settings className="w-4.5 h-4.5" />
          </div>
          <div>
            <h1 className="text-lg font-semibold text-white">設定</h1>
            <p className="text-xs text-slate-400">
              アカウント・セキュリティ・MCP サーバー・OIDC / SSO 認証設定をまとめて管理します
            </p>
          </div>
        </div>
      </div>

      <div className="flex flex-col lg:flex-row gap-6 items-start">
        {/* Left Navigation (horizontal scroll on mobile, sidebar on desktop) */}
        <aside className="w-full lg:w-64 shrink-0">
          <nav className="flex lg:flex-col gap-1.5 overflow-x-auto pb-1 lg:pb-0">
            {navItems.map((item) => {
              const Icon = item.icon;
              const active = activeTab === item.id;
              return (
                <button
                  key={item.id}
                  type="button"
                  onClick={() => onSelectTab(item.id)}
                  className={`flex items-center gap-3 px-3 py-2.5 rounded-xl border text-left transition shrink-0 lg:w-full ${
                    active
                      ? 'bg-indigo-600/20 border-indigo-500/50 text-white'
                      : 'bg-slate-900/50 border-slate-800/80 text-slate-300 hover:bg-slate-900 hover:border-slate-700'
                  }`}
                >
                  <Icon className={`w-4 h-4 shrink-0 ${active ? 'text-indigo-400' : 'text-slate-400'}`} />
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-2">
                      <span className="text-xs font-medium truncate">{item.label}</span>
                      {item.badge && (
                        <span className="text-[10px] px-1.5 py-0.2 rounded-full bg-emerald-500/15 border border-emerald-500/30 text-emerald-300 font-mono">
                          {item.badge}
                        </span>
                      )}
                    </div>
                    <div className="text-[11px] text-slate-500 truncate hidden lg:block">{item.desc}</div>
                  </div>
                </button>
              );
            })}
          </nav>
        </aside>

        {/* Right Content Area */}
        <div className="flex-1 w-full min-w-0 space-y-6">
          {/* ================= ACCOUNT TAB ================= */}
          {activeTab === 'account' && (
            <>
              <div className="p-4 rounded-xl bg-slate-900/60 border border-slate-800 flex flex-wrap items-center justify-between gap-3">
                <div className="flex items-center gap-3">
                  <div className="w-11 h-11 rounded-xl bg-indigo-500/15 border border-indigo-500/40 flex items-center justify-center text-indigo-400 font-semibold text-base uppercase">
                    {(user.display_name || user.username || '?').slice(0, 2)}
                  </div>
                  <div>
                    <div className="text-sm font-semibold text-white">
                      {user.display_name}{' '}
                      <span className="text-xs font-mono text-slate-400">(@{user.username})</span>
                    </div>
                    <div className="text-xs text-slate-400 flex flex-wrap items-center gap-x-2 gap-y-0.5 mt-0.5">
                      <span>
                        Tenant ID: <span className="font-mono text-slate-300">{user.id}</span>
                      </span>
                      <span>•</span>
                      <span>
                        Role:{' '}
                        <span className="px-1.5 py-0.5 rounded bg-indigo-500/15 text-indigo-300 font-mono text-[11px]">
                          {user.role}
                        </span>
                      </span>
                      {user.oidc_issuer && (
                        <>
                          <span>•</span>
                          <span className="text-emerald-300">OIDC 連携済み</span>
                        </>
                      )}
                    </div>
                  </div>
                </div>
                <button
                  type="button"
                  onClick={handleRevokeAll}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-rose-500/10 hover:bg-rose-500/20 border border-rose-500/30 text-xs text-rose-300"
                >
                  <LogOut className="w-3.5 h-3.5" /> 全デバイスからサインアウト
                </button>
              </div>

              <div className="grid grid-cols-1 xl:grid-cols-2 gap-6">
                {/* Profile form */}
                <form
                  onSubmit={handleSaveProfile}
                  className="p-5 rounded-xl bg-slate-900/60 border border-slate-800 space-y-4"
                >
                  <div className="flex items-center gap-2">
                    <UserIcon className="w-4 h-4 text-indigo-400" />
                    <h2 className="text-sm font-semibold text-white">プロフィール</h2>
                  </div>
                  {profileMsg && (
                    <div className="p-2.5 rounded-lg bg-emerald-500/10 border border-emerald-500/30 text-emerald-200 text-xs">
                      {profileMsg}
                    </div>
                  )}
                  {profileErr && (
                    <div className="p-2.5 rounded-lg bg-rose-500/10 border border-rose-500/30 text-rose-200 text-xs">
                      {profileErr}
                    </div>
                  )}
                  <div className="space-y-3">
                    <div>
                      <label className="block text-xs text-slate-400 mb-1">ユーザー名</label>
                      <input
                        disabled
                        value={user.username}
                        className="w-full bg-slate-950/50 border border-slate-800 rounded-lg px-3 py-2 text-xs text-slate-400 font-mono"
                      />
                    </div>
                    <div>
                      <label className="block text-xs text-slate-400 mb-1">表示名</label>
                      <input
                        value={displayName}
                        onChange={(e) => setDisplayName(e.target.value)}
                        placeholder="Alice"
                        className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100 focus:outline-none focus:border-indigo-500"
                      />
                    </div>
                    <div>
                      <label className="block text-xs text-slate-400 mb-1">メールアドレス</label>
                      <input
                        type="email"
                        value={email}
                        onChange={(e) => setEmail(e.target.value)}
                        placeholder="dev@example.com"
                        className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100 focus:outline-none focus:border-indigo-500"
                      />
                    </div>
                  </div>
                  <button
                    type="submit"
                    disabled={profileBusy}
                    className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-500 disabled:opacity-50 text-white text-xs font-medium"
                  >
                    <Save className="w-3.5 h-3.5" /> {profileBusy ? '保存中...' : 'プロフィールを保存'}
                  </button>
                </form>

                {/* Password form */}
                <form
                  onSubmit={handleChangePassword}
                  className="p-5 rounded-xl bg-slate-900/60 border border-slate-800 space-y-4"
                >
                  <div className="flex items-center gap-2">
                    <Lock className="w-4 h-4 text-amber-400" />
                    <h2 className="text-sm font-semibold text-white">
                      {hasPassword ? 'パスワード変更' : 'ローカルパスワードを設定'}
                    </h2>
                  </div>
                  {pwMsg && (
                    <div className="p-2.5 rounded-lg bg-emerald-500/10 border border-emerald-500/30 text-emerald-200 text-xs">
                      {pwMsg}
                    </div>
                  )}
                  {pwErr && (
                    <div className="p-2.5 rounded-lg bg-rose-500/10 border border-rose-500/30 text-rose-200 text-xs">
                      {pwErr}
                    </div>
                  )}
                  <div className="space-y-3">
                    {hasPassword && (
                      <div>
                        <label className="block text-xs text-slate-400 mb-1">現在のパスワード</label>
                        <input
                          required
                          type="password"
                          autoComplete="current-password"
                          value={currentPassword}
                          onChange={(e) => setCurrentPassword(e.target.value)}
                          className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100 focus:outline-none focus:border-indigo-500"
                        />
                      </div>
                    )}
                    <div>
                      <label className="block text-xs text-slate-400 mb-1">新しいパスワード（10文字以上）</label>
                      <input
                        required
                        type="password"
                        autoComplete="new-password"
                        value={newPassword}
                        onChange={(e) => setNewPassword(e.target.value)}
                        className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100 focus:outline-none focus:border-indigo-500"
                      />
                    </div>
                    <div>
                      <label className="block text-xs text-slate-400 mb-1">新しいパスワード（確認）</label>
                      <input
                        required
                        type="password"
                        autoComplete="new-password"
                        value={confirmPassword}
                        onChange={(e) => setConfirmPassword(e.target.value)}
                        className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100 focus:outline-none focus:border-indigo-500"
                      />
                    </div>
                  </div>
                  <button
                    type="submit"
                    disabled={pwBusy}
                    className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg bg-slate-800 hover:bg-slate-700 border border-slate-700 disabled:opacity-50 text-white text-xs font-medium"
                  >
                    <Lock className="w-3.5 h-3.5" /> {pwBusy ? '更新中...' : 'パスワードを更新'}
                  </button>
                </form>
              </div>
            </>
          )}

          {/* ================= SECURITY TAB ================= */}
          {activeTab === 'security' && (
            <>
              {secMsg && (
                <div className="p-3 rounded-lg bg-emerald-500/10 border border-emerald-500/30 text-emerald-200 text-xs">
                  {secMsg}
                </div>
              )}
              {secErr && (
                <div className="p-3 rounded-lg bg-rose-500/10 border border-rose-500/30 text-rose-200 text-xs">
                  {secErr}
                </div>
              )}

              <div className="grid grid-cols-1 xl:grid-cols-2 gap-6">
                {/* Passkeys (WebAuthn) */}
                <div className="p-5 rounded-xl bg-slate-900/60 border border-slate-800 space-y-4">
                  <div className="flex items-center gap-2">
                    <Fingerprint className="w-4 h-4 text-indigo-400" />
                    <h3 className="text-sm font-semibold text-white">Passkeys (WebAuthn / FIDO2)</h3>
                  </div>
                  <form onSubmit={handleRegisterPasskey} className="flex gap-2">
                    <input
                      value={pkName}
                      onChange={(e) => setPkName(e.target.value)}
                      placeholder="Passkey ラベル (例: Touch ID, YubiKey)"
                      className="flex-1 bg-slate-950 border border-slate-700 rounded-lg px-3 py-1.5 text-xs"
                    />
                    <button
                      type="submit"
                      className="inline-flex items-center gap-1 px-3 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium shrink-0"
                    >
                      <Plus className="w-3.5 h-3.5" /> 登録
                    </button>
                  </form>
                  <div className="space-y-2">
                    {passkeys.map((pk) => (
                      <div
                        key={pk.id}
                        className="p-2.5 rounded-lg bg-slate-950/70 border border-slate-800 flex items-center justify-between text-xs"
                      >
                        <div>
                          <div className="font-medium text-slate-200">{pk.name}</div>
                          <div className="text-[11px] text-slate-500">
                            登録: {new Date(pk.created_at).toLocaleDateString()}
                            {pk.last_used_at && ` • 最終使用: ${new Date(pk.last_used_at).toLocaleString()}`}
                          </div>
                        </div>
                        <button
                          type="button"
                          onClick={async () => {
                            await apiFetch(`/api/v1/auth/passkeys/${pk.id}`, { method: 'DELETE' });
                            loadSecurityData();
                          }}
                          className="text-slate-500 hover:text-rose-400 p-1"
                        >
                          <Trash2 className="w-3.5 h-3.5" />
                        </button>
                      </div>
                    ))}
                    {passkeys.length === 0 && (
                      <div className="text-xs text-slate-500">まだ Passkey が登録されていません。</div>
                    )}
                  </div>
                </div>

                {/* Personal Access Tokens */}
                <div className="p-5 rounded-xl bg-slate-900/60 border border-slate-800 space-y-4">
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex items-center gap-2">
                      <Key className="w-4 h-4 text-amber-400" />
                      <h3 className="text-sm font-semibold text-white">Personal Access Tokens (CLI & MCP)</h3>
                    </div>
                  </div>
                  <form onSubmit={handleCreatePAT} className="flex flex-wrap sm:flex-nowrap gap-2">
                    <input
                      required
                      value={patName}
                      onChange={(e) => setPatName(e.target.value)}
                      placeholder="トークン名 (例: claude-mcp)"
                      className="flex-1 min-w-0 bg-slate-950 border border-slate-700 rounded-lg px-3 py-1.5 text-xs"
                    />
                    <select
                      value={patExpiryDays}
                      onChange={(e) => setPatExpiryDays(Number(e.target.value))}
                      className="bg-slate-950 border border-slate-700 rounded-lg px-2 py-1.5 text-xs text-slate-200"
                    >
                      <option value={30}>30日</option>
                      <option value={90}>90日</option>
                      <option value={365}>1年</option>
                      <option value={0}>無期限</option>
                    </select>
                    <button
                      type="submit"
                      className="inline-flex items-center gap-1 px-3 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium shrink-0"
                    >
                      <Plus className="w-3.5 h-3.5" /> 発行
                    </button>
                  </form>
                  {newPatSecret && (
                    <div className="p-3 rounded-lg bg-amber-500/10 border border-amber-500/30 space-y-2">
                      <div className="flex items-center justify-between gap-2">
                        <span className="text-[11px] font-medium text-amber-300">
                          発行されたトークン（今回のみ表示）
                        </span>
                        <button
                          type="button"
                          onClick={() => copyText('pat', newPatSecret)}
                          className="inline-flex items-center gap-1 px-2 py-0.5 rounded bg-amber-500/20 hover:bg-amber-500/30 text-[11px] text-amber-200"
                        >
                          {copiedKey === 'pat' ? <Check className="w-3 h-3" /> : <Copy className="w-3 h-3" />}
                          {copiedKey === 'pat' ? 'コピー済み' : 'コピー'}
                        </button>
                      </div>
                      <div className="text-xs font-mono break-all text-amber-100">{newPatSecret}</div>
                    </div>
                  )}
                  <div className="space-y-2">
                    {pats.map((p) => (
                      <div
                        key={p.id}
                        className="p-2.5 rounded-lg bg-slate-950/70 border border-slate-800 flex items-center justify-between text-xs"
                      >
                        <div className="min-w-0">
                          <div className="font-medium text-slate-200">
                            {p.name} <span className="font-mono text-slate-500">({p.prefix}…)</span>
                          </div>
                          <div className="text-[11px] text-slate-500 truncate">
                            Scopes: {p.scopes?.join(', ')}
                            {p.expires_at && ` • 期限: ${new Date(p.expires_at).toLocaleDateString()}`}
                          </div>
                        </div>
                        <button
                          type="button"
                          onClick={async () => {
                            await apiFetch(`/api/v1/auth/pats/${p.id}`, { method: 'DELETE' });
                            loadSecurityData();
                          }}
                          className="text-slate-500 hover:text-rose-400 p-1 shrink-0"
                        >
                          <Trash2 className="w-3.5 h-3.5" />
                        </button>
                      </div>
                    ))}
                    {pats.length === 0 && (
                      <div className="text-xs text-slate-500">発行済みのトークンはありません。</div>
                    )}
                  </div>
                </div>
              </div>

              {/* Active Sessions */}
              <div className="p-5 rounded-xl bg-slate-900/60 border border-slate-800 space-y-3">
                <div className="flex items-center justify-between gap-2">
                  <h3 className="text-sm font-semibold text-white">アクティブセッション</h3>
                  <button
                    type="button"
                    onClick={handleRevokeAll}
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-rose-500/10 hover:bg-rose-500/20 border border-rose-500/30 text-[11px] text-rose-300"
                  >
                    <LogOut className="w-3 h-3" /> すべて失効
                  </button>
                </div>
                <div className="space-y-2">
                  {sessions.map((s) => (
                    <div
                      key={s.id}
                      className="p-2.5 rounded-lg bg-slate-950/70 border border-slate-800 flex items-center justify-between text-xs gap-2"
                    >
                      <div className="min-w-0">
                        <div className="text-slate-200 flex flex-wrap items-center gap-1.5">
                          <span className="px-1.5 py-0.5 rounded bg-indigo-500/20 text-indigo-300 font-mono">
                            {s.auth_method}
                          </span>
                          <span>{s.ip_addr}</span>
                          {s.id === currentSessionId && (
                            <span className="text-[10px] px-1.5 py-0.5 rounded bg-emerald-500/20 text-emerald-300">
                              Current
                            </span>
                          )}
                        </div>
                        <div className="text-[11px] text-slate-500 truncate max-w-2xl mt-0.5">{s.user_agent}</div>
                      </div>
                      <button
                        type="button"
                        onClick={async () => {
                          await apiFetch(`/api/v1/auth/sessions/${s.id}`, { method: 'DELETE' });
                          loadSecurityData();
                        }}
                        className="text-slate-500 hover:text-rose-400 p-1 shrink-0"
                      >
                        <Trash2 className="w-3.5 h-3.5" />
                      </button>
                    </div>
                  ))}
                </div>
              </div>

              {/* Security Audit Log */}
              <div className="p-5 rounded-xl bg-slate-900/60 border border-slate-800 space-y-3">
                <div className="flex items-center gap-2">
                  <Activity className="w-4 h-4 text-emerald-400" />
                  <h3 className="text-sm font-semibold text-white">監査ログ (Tenant Audit Log)</h3>
                </div>
                <div className="max-h-72 overflow-y-auto space-y-1.5 font-mono text-[11px]">
                  {auditLogs.map((a) => (
                    <div
                      key={a.id}
                      className="px-3 py-1.5 rounded bg-slate-950/70 border border-slate-800/70 flex flex-wrap justify-between gap-2"
                    >
                      <div>
                        <span className="text-indigo-300">{a.action}</span>{' '}
                        <span className="text-slate-400">
                          {a.resource_type} {a.resource_id?.slice(0, 8)}
                        </span>
                      </div>
                      <div className="text-slate-500">
                        {a.ip_addr} • {new Date(a.created_at).toLocaleString()}
                      </div>
                    </div>
                  ))}
                  {auditLogs.length === 0 && (
                    <div className="text-xs text-slate-500 font-sans">監査ログはまだありません。</div>
                  )}
                </div>
              </div>
            </>
          )}

          {/* ================= MCP TAB ================= */}
          {activeTab === 'mcp' && (
            <div className="space-y-6">
              <div className="p-5 rounded-xl bg-slate-900/60 border border-slate-800 space-y-4">
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <div className="flex items-center gap-2">
                    <Terminal className="w-4 h-4 text-indigo-400" />
                    <h3 className="text-sm font-semibold text-white">Tenant-Isolated MCP Server (JSON-RPC 2.0)</h3>
                  </div>
                  <div className="flex items-center gap-2">
                    <button
                      type="button"
                      onClick={() => onSelectTab('security')}
                      className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-indigo-300"
                    >
                      PAT を発行 <ArrowRight className="w-3 h-3" />
                    </button>
                    <button
                      type="button"
                      onClick={() => copyText('mcp-snippet', mcpSnippet)}
                      className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-xs text-white font-medium"
                    >
                      {copiedKey === 'mcp-snippet' ? <Check className="w-3 h-3" /> : <Copy className="w-3 h-3" />}
                      {copiedKey === 'mcp-snippet' ? 'コピー済み' : '設定をコピー'}
                    </button>
                  </div>
                </div>
                <p className="text-xs text-slate-400">
                  Claude Code、Codex、Cursor などの外部 AI ツールから、あなたのテナントに厳格に分離されたプロジェクト・エージェント・Kanban タスクを操作できます。認証には「セキュリティ」タブで発行した Personal Access Token を使用します。
                </p>

                <div>
                  <label className="block text-[11px] text-slate-400 mb-1">MCP エンドポイント URL</label>
                  <div className="flex items-center gap-2">
                    <input
                      readOnly
                      value={mcpEndpoint}
                      className="flex-1 bg-slate-950 border border-slate-800 rounded-lg px-3 py-1.5 text-xs font-mono text-slate-200"
                    />
                    <button
                      type="button"
                      onClick={() => copyText('mcp-url', mcpEndpoint)}
                      className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-300"
                    >
                      {copiedKey === 'mcp-url' ? <Check className="w-3.5 h-3.5 text-emerald-400" /> : <Copy className="w-3.5 h-3.5" />}
                      {copiedKey === 'mcp-url' ? 'Copied' : 'Copy'}
                    </button>
                  </div>
                </div>

                <div>
                  <label className="block text-[11px] text-slate-400 mb-1">クライアント設定スニペット (JSON)</label>
                  <pre className="p-3.5 rounded-lg bg-slate-950 border border-slate-800 text-xs font-mono text-indigo-200 overflow-x-auto">
                    {mcpSnippet}
                  </pre>
                </div>
              </div>

              <div className="p-5 rounded-xl bg-slate-900/60 border border-slate-800 space-y-3">
                <h3 className="text-sm font-semibold text-white">公開されている MCP ツール</h3>
                <div className="grid grid-cols-1 md:grid-cols-2 gap-2.5">
                  {MCP_TOOLS.map((tool) => (
                    <div key={tool.name} className="p-3 rounded-lg bg-slate-950/70 border border-slate-800 space-y-1">
                      <div className="text-xs font-mono text-indigo-300">{tool.name}</div>
                      <div className="text-[11px] text-slate-400">{tool.desc}</div>
                    </div>
                  ))}
                </div>
              </div>
            </div>
          )}

          {/* ================= AUTH / OIDC TAB ================= */}
          {activeTab === 'auth' && (
            <div className="space-y-5">
              {settingsLoading && !serverSettings ? (
                <div className="p-8 rounded-xl bg-slate-900/60 border border-slate-800 text-center text-xs text-slate-400">
                  認証設定を読み込み中...
                </div>
              ) : (
                <>
                  {/* Status banner */}
                  <div className="p-4 rounded-xl bg-slate-900/60 border border-slate-800 flex flex-wrap items-center justify-between gap-3">
                    <div className="flex flex-wrap items-center gap-2 text-xs">
                      <span
                        className={`inline-flex items-center gap-1 px-2.5 py-1 rounded-full border font-medium ${
                          authConfig.oidc_enabled
                            ? 'bg-emerald-500/15 border-emerald-500/30 text-emerald-300'
                            : 'bg-slate-800 border-slate-700 text-slate-400'
                        }`}
                      >
                        <KeyRound className="w-3 h-3" />
                        OIDC: {authConfig.oidc_enabled ? `有効 (${authConfig.oidc_display_name})` : '無効'}
                      </span>
                      <span
                        className={`inline-flex items-center gap-1 px-2.5 py-1 rounded-full border font-medium ${
                          authConfig.cf_access_enabled
                            ? 'bg-emerald-500/15 border-emerald-500/30 text-emerald-300'
                            : 'bg-slate-800 border-slate-700 text-slate-400'
                        }`}
                      >
                        <Globe className="w-3 h-3" />
                        Cloudflare Access: {authConfig.cf_access_enabled ? '有効' : '無効'}
                      </span>
                      {serverSettings && (
                        <span className="text-[11px] px-2 py-0.5 rounded bg-slate-950 border border-slate-800 text-slate-400">
                          ソース: {serverSettings.db_override ? 'DB 保存設定 (暗号化)' : '起動時設定 / 環境変数'}
                        </span>
                      )}
                    </div>
                    <button
                      type="button"
                      onClick={() => loadServerSettings()}
                      className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-300"
                    >
                      <RefreshCw className={`w-3 h-3 ${settingsLoading ? 'animate-spin' : ''}`} /> 再読込
                    </button>
                  </div>

                  {serverSettings?.oidc.init_error && (
                    <div className="p-3 rounded-lg bg-amber-500/10 border border-amber-500/30 text-amber-200 text-xs flex items-start gap-2">
                      <AlertTriangle className="w-4 h-4 shrink-0 mt-0.5 text-amber-400" />
                      <div>
                        <div className="font-semibold">保存済み OIDC 設定の初期化に失敗しました</div>
                        <div className="font-mono text-[11px] mt-0.5">{serverSettings.oidc.init_error}</div>
                      </div>
                    </div>
                  )}

                  {settingsMsg && (
                    <div className="p-3 rounded-lg bg-emerald-500/10 border border-emerald-500/30 text-emerald-200 text-xs flex items-center gap-2">
                      <CheckCircle2 className="w-4 h-4 shrink-0 text-emerald-400" />
                      {settingsMsg}
                    </div>
                  )}
                  {settingsErr && (
                    <div className="p-3 rounded-lg bg-rose-500/10 border border-rose-500/30 text-rose-200 text-xs flex items-start gap-2">
                      <AlertTriangle className="w-4 h-4 shrink-0 mt-0.5 text-rose-400" />
                      <span>{settingsErr}</span>
                    </div>
                  )}

                  {serverSettings && !serverSettings.can_edit ? (
                    <div className="p-5 rounded-xl bg-slate-900/60 border border-slate-800 space-y-2 text-xs text-slate-300">
                      <div className="font-semibold text-white flex items-center gap-2">
                        <Lock className="w-4 h-4 text-amber-400" /> 管理者権限が必要です
                      </div>
                      <p className="text-slate-400">
                        OIDC・Cloudflare Access・新規登録ポリシーなどのサーバー認証設定を変更するには <code className="text-indigo-300">admin</code> ロールが必要です（現在のロール: <code className="text-slate-200">{user.role}</code>）。
                      </p>
                    </div>
                  ) : (
                    <form onSubmit={handleSaveServerSettings} className="space-y-6">
                      {/* OIDC Card */}
                      <div className="p-5 rounded-xl bg-slate-900/60 border border-slate-800 space-y-4">
                        <div className="flex items-center justify-between gap-2">
                          <div className="flex items-center gap-2">
                            <KeyRound className="w-4 h-4 text-indigo-400" />
                            <div>
                              <h3 className="text-sm font-semibold text-white">OpenID Connect (OIDC / SSO)</h3>
                              <p className="text-[11px] text-slate-400">
                                Keycloak、Authentik、Google、Okta などの OIDC IdP と Authorization Code + PKCE (S256) で連携します
                              </p>
                            </div>
                          </div>
                        </div>

                        <Toggle
                          checked={oidcEnabled}
                          onChange={setOidcEnabled}
                          label="OIDC ログインを有効にする"
                          description="有効化するとログイン画面に SSO ボタンが表示され、即座に利用可能になります（再起動不要）"
                        />

                        {/* Callback URL helper */}
                        <div>
                          <label className="block text-xs text-slate-400 mb-1">
                            Callback / Redirect URI（IdP 側の許可リダイレクト URI に登録してください）
                          </label>
                          <div className="flex items-center gap-2">
                            <input
                              readOnly
                              value={callbackURL}
                              className="flex-1 bg-slate-950/80 border border-slate-800 rounded-lg px-3 py-1.5 text-xs font-mono text-indigo-200"
                            />
                            <button
                              type="button"
                              onClick={() => copyText('oidc-cb', callbackURL)}
                              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-300 shrink-0"
                            >
                              {copiedKey === 'oidc-cb' ? (
                                <Check className="w-3.5 h-3.5 text-emerald-400" />
                              ) : (
                                <Copy className="w-3.5 h-3.5" />
                              )}
                              {copiedKey === 'oidc-cb' ? 'Copied' : 'Copy'}
                            </button>
                          </div>
                        </div>

                        <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
                          <div>
                            <label className="block text-xs text-slate-400 mb-1">表示名 (Display Name)</label>
                            <input
                              value={oidcDisplayName}
                              onChange={(e) => setOidcDisplayName(e.target.value)}
                              placeholder="Keycloak SSO"
                              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100 focus:outline-none focus:border-indigo-500"
                            />
                          </div>

                          <div>
                            <label className="block text-xs text-slate-400 mb-1">Issuer URL</label>
                            <div className="flex gap-2">
                              <input
                                value={oidcIssuerURL}
                                onChange={(e) => setOidcIssuerURL(e.target.value)}
                                placeholder="https://sso.example.com/realms/main"
                                className="flex-1 min-w-0 bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100 font-mono focus:outline-none focus:border-indigo-500"
                              />
                              <button
                                type="button"
                                disabled={oidcTesting || !oidcIssuerURL.trim()}
                                onClick={handleTestOIDC}
                                className="inline-flex items-center gap-1 px-3 py-2 rounded-lg bg-slate-800 hover:bg-slate-700 border border-slate-700 disabled:opacity-50 text-xs text-slate-200 shrink-0"
                              >
                                <RefreshCw className={`w-3.5 h-3.5 ${oidcTesting ? 'animate-spin' : ''}`} />
                                接続テスト
                              </button>
                            </div>
                          </div>
                        </div>

                        {oidcTestErr && (
                          <div className="p-2.5 rounded-lg bg-rose-500/10 border border-rose-500/30 text-rose-200 text-xs">
                            Discovery 失敗: {oidcTestErr}
                          </div>
                        )}
                        {oidcDiscovery && (
                          <div className="p-3 rounded-lg bg-emerald-500/10 border border-emerald-500/30 text-xs space-y-1">
                            <div className="font-semibold text-emerald-300 flex items-center gap-1.5">
                              <CheckCircle2 className="w-3.5 h-3.5" /> OIDC Discovery 成功
                            </div>
                            <div className="font-mono text-[11px] text-emerald-100/90 space-y-0.5 break-all">
                              <div>Issuer: {oidcDiscovery.issuer}</div>
                              <div>Auth: {oidcDiscovery.authorization_endpoint}</div>
                              <div>Token: {oidcDiscovery.token_endpoint}</div>
                              {oidcDiscovery.jwks_uri && <div>JWKS: {oidcDiscovery.jwks_uri}</div>}
                            </div>
                          </div>
                        )}

                        <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
                          <div>
                            <label className="block text-xs text-slate-400 mb-1">Client ID</label>
                            <input
                              value={oidcClientID}
                              onChange={(e) => setOidcClientID(e.target.value)}
                              placeholder="vibe-planet"
                              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100 font-mono focus:outline-none focus:border-indigo-500"
                            />
                          </div>

                          <div>
                            <div className="flex items-center justify-between mb-1">
                              <label className="text-xs text-slate-400">Client Secret</label>
                              {oidcClientSecretSet && !oidcClearSecret && (
                                <span className="text-[10px] px-1.5 py-0.2 rounded bg-emerald-500/15 text-emerald-300">
                                  設定済み (暗号化保存)
                                </span>
                              )}
                            </div>
                            <input
                              type="password"
                              autoComplete="new-password"
                              disabled={oidcClearSecret}
                              value={oidcClientSecret}
                              onChange={(e) => setOidcClientSecret(e.target.value)}
                              placeholder={
                                oidcClientSecretSet
                                  ? '変更する場合のみ入力（空欄で既存を維持）'
                                  : 'Confidential Client のシークレット（Public Client は空欄可）'
                              }
                              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100 font-mono disabled:opacity-50 focus:outline-none focus:border-indigo-500"
                            />
                            {oidcClientSecretSet && (
                              <label className="inline-flex items-center gap-1.5 mt-1.5 text-[11px] text-slate-400 cursor-pointer">
                                <input
                                  type="checkbox"
                                  checked={oidcClearSecret}
                                  onChange={(e) => {
                                    setOidcClearSecret(e.target.checked);
                                    if (e.target.checked) setOidcClientSecret('');
                                  }}
                                  className="rounded border-slate-700 bg-slate-950"
                                />
                                保存済みの Client Secret をクリアする
                              </label>
                            )}
                          </div>
                        </div>

                        <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
                          <div>
                            <label className="block text-xs text-slate-400 mb-1">Scopes（カンマ区切り）</label>
                            <input
                              value={oidcScopes}
                              onChange={(e) => setOidcScopes(e.target.value)}
                              placeholder="openid, profile, email"
                              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100 font-mono focus:outline-none focus:border-indigo-500"
                            />
                          </div>
                          <div>
                            <label className="block text-xs text-slate-400 mb-1">Groups Claim 名</label>
                            <input
                              value={oidcGroupsClaim}
                              onChange={(e) => setOidcGroupsClaim(e.target.value)}
                              placeholder="groups"
                              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100 font-mono focus:outline-none focus:border-indigo-500"
                            />
                          </div>
                          <div>
                            <label className="block text-xs text-slate-400 mb-1">
                              Admin Groups（カンマ区切り・該当ユーザーに admin 権限付与）
                            </label>
                            <input
                              value={oidcAdminGroups}
                              onChange={(e) => setOidcAdminGroups(e.target.value)}
                              placeholder="vibe-admins"
                              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100 font-mono focus:outline-none focus:border-indigo-500"
                            />
                          </div>
                          <div>
                            <label className="block text-xs text-slate-400 mb-1">
                              Allowed Groups（カンマ区切り・空欄なら全ユーザー許可）
                            </label>
                            <input
                              value={oidcAllowedGroups}
                              onChange={(e) => setOidcAllowedGroups(e.target.value)}
                              placeholder="vibe-admins, vibe-users"
                              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100 font-mono focus:outline-none focus:border-indigo-500"
                            />
                          </div>
                        </div>

                        <Toggle
                          checked={oidcAutoCreate}
                          onChange={setOidcAutoCreate}
                          label="初回 OIDC ログイン時にユーザーを自動作成する (Auto Create)"
                          description="オフにすると、既に OIDC 連携済みのアカウントのみログインを許可します"
                        />
                      </div>

                      {/* Cloudflare Access Card */}
                      <div className="p-5 rounded-xl bg-slate-900/60 border border-slate-800 space-y-4">
                        <div className="flex items-center gap-2">
                          <Globe className="w-4 h-4 text-amber-400" />
                          <div>
                            <h3 className="text-sm font-semibold text-white">Cloudflare Access JWT 検証</h3>
                            <p className="text-[11px] text-slate-400">
                              Cloudflare Tunnel / Access 経由の Cf-Access-Jwt-Assertion ヘッダを JWKS で検証します
                            </p>
                          </div>
                        </div>

                        <Toggle
                          checked={cfEnabled}
                          onChange={setCfEnabled}
                          label="Cloudflare Access 検証を有効にする"
                        />

                        <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
                          <div>
                            <label className="block text-xs text-slate-400 mb-1">Team Domain</label>
                            <input
                              value={cfTeamDomain}
                              onChange={(e) => setCfTeamDomain(e.target.value)}
                              placeholder="https://myteam.cloudflareaccess.com"
                              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100 font-mono focus:outline-none focus:border-indigo-500"
                            />
                          </div>
                          <div>
                            <label className="block text-xs text-slate-400 mb-1">Application AUD Tag</label>
                            <input
                              value={cfAudience}
                              onChange={(e) => setCfAudience(e.target.value)}
                              placeholder="Cloudflare Access Application AUD"
                              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100 font-mono focus:outline-none focus:border-indigo-500"
                            />
                          </div>
                        </div>

                        <Toggle
                          checked={cfAutoLogin}
                          onChange={setCfAutoLogin}
                          label="検証済み Cloudflare Access JWT で自動サインインする (Auto Login)"
                          description="オンにすると、検証済みメールアドレスで自動的にログイン／テナント作成を行います"
                        />
                      </div>

                      {/* General Auth & Cert Policy Card */}
                      <div className="p-5 rounded-xl bg-slate-900/60 border border-slate-800 space-y-4">
                        <div className="flex items-center gap-2">
                          <ShieldCheck className="w-4 h-4 text-emerald-400" />
                          <div>
                            <h3 className="text-sm font-semibold text-white">認証・証明書ポリシー</h3>
                            <p className="text-[11px] text-slate-400">
                              セルフ登録の可否、セッション有効期間、mTLS エージェント証明書の有効期間を設定します
                            </p>
                          </div>
                        </div>

                        <Toggle
                          checked={allowRegistration}
                          onChange={setAllowRegistration}
                          label="新規ユーザーのセルフ登録を許可する (Allow Registration)"
                          description="OIDC 専用運用や招待制にする場合はオフにしてください"
                        />

                        <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
                          <div>
                            <label className="block text-xs text-slate-400 mb-1">
                              セッション有効期限（時間 / 1〜8760）
                            </label>
                            <input
                              type="number"
                              min={1}
                              max={8760}
                              value={sessionTTLHours}
                              onChange={(e) => setSessionTTLHours(Number(e.target.value))}
                              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100 font-mono focus:outline-none focus:border-indigo-500"
                            />
                            <div className="text-[11px] text-slate-500 mt-1">
                              現在: 約 {(sessionTTLHours / 24).toFixed(1)} 日間（新規ログインから適用）
                            </div>
                          </div>
                          <div>
                            <label className="block text-xs text-slate-400 mb-1">
                              エージェント mTLS 証明書有効期限（日 / 1〜365）
                            </label>
                            <input
                              type="number"
                              min={1}
                              max={365}
                              value={agentCertTTLDays}
                              onChange={(e) => setAgentCertTTLDays(Number(e.target.value))}
                              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100 font-mono focus:outline-none focus:border-indigo-500"
                            />
                            <div className="text-[11px] text-slate-500 mt-1">
                              新規登録・証明書ローテーション時から適用
                            </div>
                          </div>
                        </div>
                      </div>

                      {/* Action Footer */}
                      <div className="flex flex-wrap items-center justify-between gap-3 pt-1">
                        <div>
                          {serverSettings?.db_override && (
                            <button
                              type="button"
                              disabled={settingsBusy}
                              onClick={handleResetServerSettings}
                              className="inline-flex items-center gap-1.5 px-3 py-2 rounded-lg bg-slate-900 hover:bg-slate-800 border border-slate-700 text-xs text-slate-300 disabled:opacity-50"
                            >
                              <RotateCcw className="w-3.5 h-3.5" /> 起動時設定に戻す
                            </button>
                          )}
                        </div>
                        <button
                          type="submit"
                          disabled={settingsBusy}
                          className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-500 disabled:opacity-50 text-white text-xs font-medium shadow-lg shadow-indigo-950/50"
                        >
                          <Save className="w-3.5 h-3.5" />
                          {settingsBusy ? '検証・保存中...' : '設定を保存して即時反映'}
                        </button>
                      </div>
                    </form>
                  )}
                </>
              )}
            </div>
          )}

          {/* ================= PROXY TAB ================= */}
          {activeTab === 'proxy' && (
            <ProxySettingsPanel
              user={user}
              serverSettings={serverSettings}
              loading={settingsLoading}
              onReload={loadServerSettings}
              onUpdated={(res) => {
                populateServerSettingsForm(res);
                onAuthConfigRefresh();
              }}
            />
          )}

          {/* ================= SYSTEM INFO TAB ================= */}
          {activeTab === 'system' && (
            <div className="space-y-6">
              <div className="p-5 rounded-xl bg-slate-900/60 border border-slate-800 space-y-4">
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <div className="flex items-center gap-2">
                    <ShieldCheck className="w-4 h-4 text-emerald-400" />
                    <h3 className="text-sm font-semibold text-white">Post-Quantum Internal PKI (Root CA)</h3>
                  </div>
                  <a
                    href="/api/v1/pki/ca.crt"
                    download="vibe-planet-ca.crt"
                    className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 border border-slate-700 text-xs text-slate-200"
                  >
                    <Download className="w-3.5 h-3.5" /> Root CA (.crt) ダウンロード
                  </a>
                </div>
                <div className="grid grid-cols-1 md:grid-cols-2 gap-3 text-xs">
                  <div className="p-3 rounded-lg bg-slate-950/70 border border-slate-800">
                    <div className="text-[11px] text-slate-500">CA アルゴリズム</div>
                    <div className="font-mono text-emerald-300 mt-1">
                      {authConfig.ca_algorithm || 'ML-DSA-87'}
                      {authConfig.ca_post_quantum ? ' (Post-Quantum / FIPS 204)' : ''}
                    </div>
                  </div>
                  <div className="p-3 rounded-lg bg-slate-950/70 border border-slate-800">
                    <div className="text-[11px] text-slate-500">Trust Domain</div>
                    <div className="font-mono text-slate-200 mt-1">{authConfig.trust_domain}</div>
                  </div>
                  {authConfig.ca_fingerprint && (
                    <div className="md:col-span-2 p-3 rounded-lg bg-slate-950/70 border border-slate-800 flex items-center justify-between gap-2">
                      <div className="min-w-0">
                        <div className="text-[11px] text-slate-500">Root CA SHA-256 フィンガープリント</div>
                        <div className="font-mono text-[11px] text-slate-200 break-all mt-1">
                          {authConfig.ca_fingerprint}
                        </div>
                      </div>
                      <button
                        type="button"
                        onClick={() => copyText('ca-fp', authConfig.ca_fingerprint || '')}
                        className="inline-flex items-center gap-1 px-2.5 py-1 rounded bg-slate-800 hover:bg-slate-700 text-xs text-slate-300 shrink-0"
                      >
                        {copiedKey === 'ca-fp' ? <Check className="w-3.5 h-3.5 text-emerald-400" /> : <Copy className="w-3.5 h-3.5" />}
                        Copy
                      </button>
                    </div>
                  )}
                </div>
              </div>

              <div className="p-5 rounded-xl bg-slate-900/60 border border-slate-800 space-y-3">
                <div className="flex items-center gap-2">
                  <Server className="w-4 h-4 text-indigo-400" />
                  <h3 className="text-sm font-semibold text-white">コントロールプレーン エンドポイント</h3>
                </div>
                <div className="space-y-2 text-xs">
                  {[
                    ['Base URL (Web UI / API)', authConfig.base_url],
                    ['mTLS Public URL (Direct TLS 1.3)', authConfig.mtls_public_url],
                    ['Agent Relay URL (PoP Fallback)', authConfig.agent_relay_url || '(未設定)'],
                    ['OIDC Callback URL', callbackURL],
                    ['MCP JSON-RPC Endpoint', mcpEndpoint],
                  ].map(([label, value]) => (
                    <div
                      key={label}
                      className="p-2.5 rounded-lg bg-slate-950/70 border border-slate-800 flex flex-wrap items-center justify-between gap-2"
                    >
                      <span className="text-slate-400">{label}</span>
                      <span className="font-mono text-slate-200 break-all">{value}</span>
                    </div>
                  ))}
                </div>
              </div>
            </div>
          )}

          {/* TAB: REVIEW & AUTO-COMMIT / SENSITIVE FILE FILTER */}
          {activeTab === 'review' && (
            <form onSubmit={handleSaveUserReviewSettings} className="space-y-5">
              {reviewMsg && (
                <div className="p-3 rounded-lg bg-emerald-500/10 border border-emerald-500/35 text-emerald-200 text-xs flex items-center gap-2">
                  <CheckCircle2 className="w-4 h-4 shrink-0 text-emerald-400" />
                  <span>{reviewMsg}</span>
                </div>
              )}
              {reviewErr && (
                <div className="p-3 rounded-lg bg-rose-500/10 border border-rose-500/35 text-rose-200 text-xs flex items-center gap-2">
                  <AlertTriangle className="w-4 h-4 shrink-0 text-rose-400" />
                  <span>{reviewErr}</span>
                </div>
              )}

              {/* Auto-Commit Card */}
              <div className="p-5 rounded-xl bg-slate-900/60 border border-slate-800 space-y-4">
                <div className="flex items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <GitCommit className="w-4 h-4 text-indigo-400" />
                    <div>
                      <h2 className="text-sm font-semibold text-white">Apply 時の自動コミット設定</h2>
                      <p className="text-xs text-slate-400 mt-0.5">
                        チャット画面で編集内容を Apply したときの Git 動作をユーザーごとに設定できます
                      </p>
                    </div>
                  </div>
                  {reviewLoading && <RefreshCw className="w-4 h-4 text-slate-500 animate-spin" />}
                </div>

                <Toggle
                  checked={reviewSettings.auto_commit_on_apply}
                  onChange={(next) => setReviewSettings((prev) => ({ ...prev, auto_commit_on_apply: next }))}
                  label="Apply 時に自動で Git コミットする"
                  description="ON にすると Apply した安全なファイルのみを対象に自動で git commit を実行します（OFF の場合はステージングのみ行います）"
                />

                <div className="space-y-3">
                  <div>
                    <span className="block text-xs text-slate-300 mb-1.5">コミットメッセージの生成方法</span>
                    <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
                      {(
                        [
                          {
                            id: 'auto',
                            label: 'AI で自動生成（推奨）',
                            desc: '変更差分から AI がメッセージを生成（失敗時は差分解析に自動フォールバック）',
                          },
                          {
                            id: 'diff',
                            label: '差分解析で生成',
                            desc: 'AI を呼ばず変更ファイルと diff から高速に自動生成',
                          },
                          {
                            id: 'template',
                            label: '固定テンプレート',
                            desc: '指定したテンプレート文字列でコミット',
                          },
                        ] as const
                      ).map((opt) => {
                        const activeMode = reviewSettings.auto_commit_message_mode || 'auto';
                        const selected = activeMode === opt.id;
                        return (
                          <button
                            key={opt.id}
                            type="button"
                            onClick={() =>
                              setReviewSettings((prev) => ({ ...prev, auto_commit_message_mode: opt.id }))
                            }
                            aria-pressed={selected}
                            className={`text-left p-2.5 rounded-lg border transition ${
                              selected
                                ? 'bg-indigo-500/15 border-indigo-500/60 text-white'
                                : 'bg-slate-950/70 border-slate-800 text-slate-300 hover:border-slate-700'
                            }`}
                          >
                            <div className="text-xs font-medium">{opt.label}</div>
                            <div className="text-[11px] text-slate-400 mt-0.5 leading-snug">{opt.desc}</div>
                          </button>
                        );
                      })}
                    </div>
                  </div>

                  {(reviewSettings.auto_commit_message_mode || 'auto') !== 'template' && (
                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                      <div>
                        <label htmlFor="commit-msg-language" className="block text-xs text-slate-300 mb-1.5">
                          コミットメッセージの言語
                        </label>
                        <select
                          id="commit-msg-language"
                          value={reviewSettings.auto_commit_message_language || 'auto'}
                          onChange={(e) =>
                            setReviewSettings((prev) => ({
                              ...prev,
                              auto_commit_message_language: e.target.value as 'auto' | 'en' | 'ja',
                            }))
                          }
                          className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100 focus:outline-none focus:border-indigo-500"
                        >
                          <option value="auto">自動（リポジトリの履歴に合わせる）</option>
                          <option value="en">English (Conventional Commits)</option>
                          <option value="ja">日本語 (Conventional Commits)</option>
                        </select>
                      </div>

                      {(reviewSettings.auto_commit_message_mode || 'auto') === 'auto' && (
                        <div>
                          <label htmlFor="commit-msg-provider" className="block text-xs text-slate-300 mb-1.5">
                            生成に使う AI プロバイダ
                          </label>
                          <select
                            id="commit-msg-provider"
                            value={reviewSettings.auto_commit_message_provider || ''}
                            onChange={(e) =>
                              setReviewSettings((prev) => ({
                                ...prev,
                                auto_commit_message_provider: e.target.value,
                              }))
                            }
                            className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100 focus:outline-none focus:border-indigo-500"
                          >
                            <option value="">自動（会話中のプロバイダ / インストール済み CLI）</option>
                            <option value="claude">Claude Code</option>
                            <option value="codex">Codex</option>
                            <option value="agy">Antigravity (agy)</option>
                            <option value="gemini">Gemini CLI</option>
                            <option value="copilot">GitHub Copilot CLI</option>
                            <option value="opencode">OpenCode</option>
                          </select>
                        </div>
                      )}
                    </div>
                  )}

                  {(reviewSettings.auto_commit_message_mode || 'auto') === 'template' && (
                    <div>
                      <label htmlFor="commit-msg-template" className="block text-xs text-slate-300 mb-1.5">
                        自動コミットメッセージのテンプレート
                      </label>
                      <input
                        id="commit-msg-template"
                        type="text"
                        value={reviewSettings.auto_commit_message_template}
                        onChange={(e) =>
                          setReviewSettings((prev) => ({
                            ...prev,
                            auto_commit_message_template: e.target.value,
                          }))
                        }
                        placeholder="chore: apply reviewed changes ({count} files)"
                        className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs font-mono text-slate-100 focus:outline-none focus:border-indigo-500"
                      />
                      <p className="text-[11px] text-slate-500 mt-1">
                        プレースホルダ: <code className="text-slate-300">{'{count}'}</code>（適用ファイル数）、
                        <code className="text-slate-300">{'{files}'}</code>（ファイルパス一覧）
                      </p>
                    </div>
                  )}
                </div>
              </div>

              {/* Suspicious / Sensitive File Auto-Filter Card */}
              <div className="p-5 rounded-xl bg-slate-900/60 border border-slate-800 space-y-4">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <ShieldAlert className="w-4 h-4 text-amber-400" />
                    <div>
                      <h2 className="text-sm font-semibold text-white">機密・怪しいファイルの自動フィルタ</h2>
                      <p className="text-xs text-slate-400 mt-0.5">
                        .env や秘密鍵、クラウド認証情報、DB ダンプなどが誤って Apply・自動コミットされるのを防ぎます
                      </p>
                    </div>
                  </div>
                  <button
                    type="button"
                    onClick={() =>
                      setReviewSettings((prev) => ({
                        ...prev,
                        sensitive_filter_enabled: true,
                        disabled_preset_categories: [],
                      }))
                    }
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-200 transition"
                  >
                    <RotateCcw className="w-3 h-3" />
                    プリセットをすべて有効に戻す
                  </button>
                </div>

                <div className="grid grid-cols-1 gap-2.5">
                  <Toggle
                    checked={reviewSettings.sensitive_filter_enabled}
                    onChange={(next) =>
                      setReviewSettings((prev) => ({ ...prev, sensitive_filter_enabled: next }))
                    }
                    label="怪しいファイルの自動フィルタを有効にする"
                    description="プリセット辞書およびカスタムルールに一致するファイルを Apply / 自動コミット時に自動で弾きます（.env.example や *.pub は誤検知防止のため標準許可されます）"
                  />
                  <Toggle
                    checked={reviewSettings.filter_new_files_only}
                    disabled={!reviewSettings.sensitive_filter_enabled}
                    onChange={(next) =>
                      setReviewSettings((prev) => ({ ...prev, filter_new_files_only: next }))
                    }
                    label="新規作成ファイルのみを対象にする"
                    description="ON の場合、新規作成（untracked / added）された怪しいファイルを弾きます。OFF にすると既存追跡ファイルの変更も検査対象にします"
                  />
                </div>

                {/* Preset Dictionary List */}
                <div className="space-y-2">
                  <div className="flex items-center justify-between">
                    <h3 className="text-xs font-semibold text-slate-200">
                      プリセットフィルタ辞書 ({filterPresets.length} カテゴリ)
                    </h3>
                    <span className="text-[11px] text-slate-500">
                      有効: {filterPresets.filter((c) => !(reviewSettings.disabled_preset_categories || []).includes(c.id)).length} / {filterPresets.length}
                    </span>
                  </div>

                  <div className="space-y-2">
                    {filterPresets.map((cat) => {
                      const enabled = !(reviewSettings.disabled_preset_categories || []).includes(cat.id);
                      const isExpanded = Boolean(expandedPresetIds[cat.id]);
                      return (
                        <div
                          key={cat.id}
                          className="rounded-lg border border-slate-800 bg-slate-950/70 overflow-hidden"
                        >
                          <div className="px-3 py-2.5 flex items-start justify-between gap-3">
                            <button
                              type="button"
                              onClick={() =>
                                setExpandedPresetIds((prev) => ({ ...prev, [cat.id]: !prev[cat.id] }))
                              }
                              className="flex items-start gap-2 text-left min-w-0 flex-1"
                            >
                              {isExpanded ? (
                                <ChevronDown className="w-3.5 h-3.5 text-slate-400 mt-0.5 shrink-0" />
                              ) : (
                                <ChevronRight className="w-3.5 h-3.5 text-slate-400 mt-0.5 shrink-0" />
                              )}
                              <div className="min-w-0">
                                <div className="flex flex-wrap items-center gap-1.5">
                                  <span className="text-xs font-medium text-slate-100">{cat.name}</span>
                                  <span className="text-[10px] font-mono px-1.5 py-0.2 rounded bg-slate-800 text-slate-400">
                                    {cat.patterns.length} rules
                                  </span>
                                </div>
                                <div className="text-[11px] text-slate-400 mt-0.5">{cat.description}</div>
                              </div>
                            </button>

                            <button
                              type="button"
                              role="switch"
                              aria-label={`${cat.name} を有効にする`}
                              aria-checked={enabled}
                              disabled={!reviewSettings.sensitive_filter_enabled}
                              onClick={() => togglePresetCategory(cat.id, !enabled)}
                              className={`relative inline-flex h-5 w-9 shrink-0 items-center rounded-full transition-colors disabled:opacity-40 ${
                                enabled ? 'bg-indigo-600' : 'bg-slate-700'
                              }`}
                            >
                              <span
                                className={`inline-block h-3.5 w-3.5 transform rounded-full bg-white transition-transform ${
                                  enabled ? 'translate-x-4.5' : 'translate-x-1'
                                }`}
                              />
                            </button>
                          </div>

                          {isExpanded && (
                            <div className="px-3 pb-3 pt-1.5 border-t border-slate-800/70 bg-slate-950/90 flex flex-wrap gap-1.5">
                              {cat.patterns.map((pat) => (
                                <code
                                  key={pat}
                                  className="text-[11px] font-mono px-1.5 py-0.5 rounded bg-slate-900 border border-slate-800 text-amber-200/90"
                                >
                                  {pat}
                                </code>
                              ))}
                            </div>
                          )}
                        </div>
                      );
                    })}
                  </div>
                </div>

                {/* Custom Patterns */}
                <div className="grid grid-cols-1 md:grid-cols-2 gap-3 pt-1">
                  <div>
                    <label htmlFor="custom-deny-patterns" className="block text-xs font-medium text-slate-200 mb-1">
                      カスタムブロックパターン（1行に1パターン）
                    </label>
                    <textarea
                      id="custom-deny-patterns"
                      rows={4}
                      value={customDenyText}
                      onChange={(e) => setCustomDenyText(e.target.value)}
                      placeholder={'*.secret.local\nprivate/**\nconfig/prod-keys.json'}
                      className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs font-mono text-slate-100 placeholder:text-slate-600 focus:outline-none focus:border-indigo-500"
                    />
                  </div>
                  <div>
                    <label htmlFor="custom-allow-patterns" className="block text-xs font-medium text-slate-200 mb-1">
                      例外許可パターン（プリセットから除外）
                    </label>
                    <textarea
                      id="custom-allow-patterns"
                      rows={4}
                      value={customAllowText}
                      onChange={(e) => setCustomAllowText(e.target.value)}
                      placeholder={'fixtures/.env.test\ndocs/*.key'}
                      className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs font-mono text-slate-100 placeholder:text-slate-600 focus:outline-none focus:border-indigo-500"
                    />
                  </div>
                </div>

                {/* Live Filter Tester */}
                <div className="p-3.5 rounded-lg bg-slate-950/80 border border-slate-800 space-y-2">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span className="text-xs font-medium text-slate-200">フィルタ判定テスト</span>
                    <label className="inline-flex items-center gap-1.5 text-[11px] text-slate-400 cursor-pointer">
                      <input
                        type="checkbox"
                        checked={filterTestIsNew}
                        onChange={(e) => setFilterTestIsNew(e.target.checked)}
                        className="rounded border-slate-700 bg-slate-900 accent-indigo-500"
                      />
                      新規作成ファイルとして判定
                    </label>
                  </div>
                  <input
                    type="text"
                    value={filterTestPath}
                    onChange={(e) => setFilterTestPath(e.target.value)}
                    placeholder="ファイルパスを入力して確認 (例: .env, .env.example, keys/id_rsa)"
                    className="w-full bg-slate-900 border border-slate-700 rounded-lg px-3 py-1.5 text-xs font-mono text-slate-100 placeholder:text-slate-500 focus:outline-none focus:border-indigo-500"
                  />
                  {filterPreviewResult && (
                    <div
                      data-testid="filter-test-result"
                      className={`px-3 py-2 rounded-md border text-xs flex items-center gap-2 ${
                        filterPreviewResult.blocked
                          ? 'bg-amber-500/10 border-amber-500/35 text-amber-200'
                          : 'bg-emerald-500/10 border-emerald-500/35 text-emerald-200'
                      }`}
                    >
                      {filterPreviewResult.blocked ? (
                        <>
                          <ShieldAlert className="w-4 h-4 text-amber-400 shrink-0" />
                          <span>
                            <strong>ブロック（フィルタ除外）</strong> — {filterPreviewResult.reason}
                            {filterPreviewResult.rule ? ` (${filterPreviewResult.rule})` : ''}
                          </span>
                        </>
                      ) : (
                        <>
                          <CheckCircle2 className="w-4 h-4 text-emerald-400 shrink-0" />
                          <span>
                            <strong>許可</strong> — Apply / 自動コミット対象として通過します
                          </span>
                        </>
                      )}
                    </div>
                  )}
                </div>
              </div>

              <div className="flex justify-end">
                <button
                  type="submit"
                  disabled={reviewBusy}
                  className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-500 disabled:opacity-50 text-white text-xs font-medium transition shadow-sm"
                >
                  <Save className="w-3.5 h-3.5" />
                  <span>{reviewBusy ? '保存中...' : '設定を保存'}</span>
                </button>
              </div>
            </form>
          )}

          {activeTab === 'worktree' && (
            <form
              onSubmit={handleSaveUserWorktreeSettings}
              data-testid="worktree-settings-panel"
              className="space-y-5"
            >
              <div className="bg-slate-900/60 border border-slate-800 rounded-xl p-5 space-y-4">
                <div className="flex items-start justify-between gap-3">
                  <div>
                    <h2 className="text-sm font-semibold text-white flex items-center gap-2">
                      <GitBranch className="w-4 h-4 text-indigo-400" />
                      Git Worktree 作成先・運用ポリシー
                    </h2>
                    <p className="text-xs text-slate-400 mt-1">
                      Chat / Kanban から新規 Worktree を作成する際の配置先、ブランチ接頭辞、ローカルマージ戦略を設定します。
                    </p>
                  </div>
                </div>

                {worktreeErr && (
                  <div className="p-3 rounded-lg bg-rose-500/10 border border-rose-500/35 text-rose-200 text-xs">
                    {worktreeErr}
                  </div>
                )}
                {worktreeMsg && (
                  <div
                    data-testid="worktree-settings-saved"
                    className="p-3 rounded-lg bg-emerald-500/10 border border-emerald-500/35 text-emerald-200 text-xs flex items-center gap-2"
                  >
                    <CheckCircle2 className="w-4 h-4 text-emerald-400 shrink-0" />
                    <span>{worktreeMsg}</span>
                  </div>
                )}

                <div className="space-y-2">
                  <label className="block text-xs font-medium text-slate-300">Worktree 作成先モード</label>
                  <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                    {(
                      [
                        {
                          id: 'agent_default',
                          title: 'エージェント既定を使用',
                          desc: '各エージェントの --worktree-mode / VP_WORKTREE_MODE（未指定時は管理ディレクトリ）に従います。',
                        },
                        {
                          id: 'managed',
                          title: 'エージェント管理下',
                          desc: '~/.vibe-planet/worktrees/<name> に隔離して作成します。',
                        },
                        {
                          id: 'repo_dotdir',
                          title: 'リポジトリ内 (.worktrees/)',
                          desc: '<repo>/.worktrees/<name> に作成し、.git/info/exclude へ自動除外します。',
                        },
                        {
                          id: 'sibling',
                          title: 'リポジトリ隣接',
                          desc: '<parent>/<repo>-worktrees/<name> に作成します（allowed_roots 内）。',
                        },
                        {
                          id: 'custom',
                          title: 'カスタムベースディレクトリ',
                          desc: '指定したベースディレクトリ配下に作成します（allowed_roots 内厳格検証）。',
                        },
                      ] as { id: WorktreeLocationMode; title: string; desc: string }[]
                    ).map((opt) => (
                      <button
                        key={opt.id}
                        type="button"
                        data-testid={`wt-location-mode-${opt.id}`}
                        onClick={() => setWorktreeSettings((prev) => ({ ...prev, location_mode: opt.id }))}
                        className={`p-3 rounded-xl border text-left transition ${
                          worktreeSettings.location_mode === opt.id
                            ? 'bg-indigo-600/20 border-indigo-500 text-white'
                            : 'bg-slate-950/60 border-slate-800 text-slate-300 hover:border-slate-700'
                        }`}
                      >
                        <div className="text-xs font-semibold">{opt.title}</div>
                        <div className="text-[11px] text-slate-400 mt-1">{opt.desc}</div>
                      </button>
                    ))}
                  </div>
                </div>

                {worktreeSettings.location_mode === 'custom' && (
                  <div>
                    <label className="block text-xs text-slate-300 mb-1">カスタムベースディレクトリ</label>
                    <input
                      data-testid="wt-custom-base-dir"
                      value={worktreeSettings.custom_base_dir}
                      onChange={(e) =>
                        setWorktreeSettings((prev) => ({ ...prev, custom_base_dir: e.target.value }))
                      }
                      placeholder="/home/user/worktrees"
                      className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs font-mono text-slate-100"
                    />
                  </div>
                )}

                <div className="grid grid-cols-1 sm:grid-cols-2 gap-4 pt-1">
                  <div>
                    <label className="block text-xs text-slate-300 mb-1">既定ブランチプレフィックス</label>
                    <input
                      data-testid="wt-branch-prefix"
                      value={worktreeSettings.default_branch_prefix}
                      onChange={(e) =>
                        setWorktreeSettings((prev) => ({ ...prev, default_branch_prefix: e.target.value }))
                      }
                      placeholder="vp/"
                      className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs font-mono text-slate-100"
                    />
                    <p className="text-[11px] text-slate-500 mt-1">
                      ブランチ名を空欄で Worktree 作成した場合に自動付与されます（例: vp/a1b2c3d4）。
                    </p>
                  </div>

                  <div>
                    <label className="block text-xs text-slate-300 mb-1">既定のローカルマージ戦略</label>
                    <select
                      data-testid="wt-merge-strategy"
                      value={worktreeSettings.default_merge_strategy}
                      onChange={(e) =>
                        setWorktreeSettings((prev) => ({
                          ...prev,
                          default_merge_strategy: e.target.value as 'merge' | 'squash' | 'rebase',
                        }))
                      }
                      className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-xs text-slate-100"
                    >
                      <option value="merge">Merge Commit (履歴を保持)</option>
                      <option value="squash">Squash & Merge (1 コミットに統合)</option>
                      <option value="rebase">Rebase & Fast-Forward</option>
                    </select>
                  </div>
                </div>

                <Toggle
                  checked={worktreeSettings.auto_delete_branch_on_remove}
                  onChange={(next) =>
                    setWorktreeSettings((prev) => ({ ...prev, auto_delete_branch_on_remove: next }))
                  }
                  label="Worktree 削除時にブランチも自動削除する（既定値）"
                  description="Worktree 削除操作時のチェックボックス初期値に反映されます。"
                />

                <div className="p-3.5 rounded-xl bg-slate-950/70 border border-slate-800 space-y-1.5">
                  <div className="text-xs font-medium text-slate-200">エージェント側でのデフォルト指定方法</div>
                  <p className="text-[11px] text-slate-400">
                    各エージェントホストごとに作成先を固定したい場合は、起動フラグまたは環境変数で指定できます。
                  </p>
                  <pre className="text-[11px] font-mono text-indigo-300 bg-slate-900/90 border border-slate-800 rounded-lg p-2.5 overflow-x-auto">
{`vibe-planet-agent run --worktree-mode repo_dotdir
# またはカスタムディレクトリ:
VP_WORKTREE_MODE=custom VP_WORKTREE_DIR=~/worktrees vibe-planet-agent run`}
                  </pre>
                </div>
              </div>

              <div className="flex justify-end">
                <button
                  type="submit"
                  data-testid="wt-settings-save"
                  disabled={worktreeBusy}
                  className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-500 disabled:opacity-50 text-white text-xs font-medium transition shadow-sm"
                >
                  <Save className="w-3.5 h-3.5" />
                  <span>{worktreeBusy ? '保存中...' : 'Worktree 設定を保存'}</span>
                </button>
              </div>
            </form>
          )}

          {activeTab === 'chat' && (
            <form onSubmit={handleSaveUserChatSettings} className="space-y-5">
              <div className="p-5 rounded-2xl bg-slate-900/60 border border-slate-800 space-y-5">
                <div className="flex items-start justify-between gap-3">
                  <div>
                    <h2 className="text-sm font-semibold text-white flex items-center gap-2">
                      <MessageSquare className="w-4 h-4 text-indigo-400" />
                      チャット表示・スクロール設定
                    </h2>
                    <p className="text-xs text-slate-400 mt-1">
                      会話を開いたときの初期スクロール位置や、AI の応答生成中（ストリーミング中）の自動スクロール挙動を設定します。
                    </p>
                  </div>
                </div>

                {chatMsg && (
                  <div className="p-3 rounded-lg bg-emerald-500/10 border border-emerald-500/35 text-xs text-emerald-200 flex items-center gap-2">
                    <CheckCircle2 className="w-4 h-4 shrink-0 text-emerald-400" />
                    <span>{chatMsg}</span>
                  </div>
                )}
                {chatErr && (
                  <div className="p-3 rounded-lg bg-rose-500/10 border border-rose-500/35 text-xs text-rose-200 flex items-center gap-2">
                    <AlertTriangle className="w-4 h-4 shrink-0 text-rose-400" />
                    <span>{chatErr}</span>
                  </div>
                )}

                <fieldset className="space-y-2.5">
                  <legend className="text-xs font-medium text-slate-200">
                    会話を開いたときの初期スクロール位置
                  </legend>
                  <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                    <label
                      className={`flex items-start gap-3 p-3 rounded-xl border cursor-pointer transition ${
                        chatSettings.initial_scroll_position === 'latest_ai_top'
                          ? 'bg-indigo-600/15 border-indigo-500/60 text-white'
                          : 'bg-slate-950/60 border-slate-800 text-slate-300 hover:border-slate-700'
                      }`}
                    >
                      <input
                        type="radio"
                        name="chat_initial_scroll_position"
                        value="latest_ai_top"
                        data-testid="chat-initial-scroll-latest-ai-top"
                        checked={chatSettings.initial_scroll_position === 'latest_ai_top'}
                        onChange={() =>
                          setChatSettings((prev) => ({ ...prev, initial_scroll_position: 'latest_ai_top' }))
                        }
                        className="mt-0.5 accent-indigo-500 shrink-0"
                      />
                      <div className="min-w-0">
                        <div className="text-xs font-medium">最新の AI 応答の先頭（推奨）</div>
                        <div className="text-[11px] text-slate-400 mt-0.5">
                          最後の AI メッセージの書き出し位置に合わせて表示します。長い返答でも最初から読み始められます。
                        </div>
                      </div>
                    </label>

                    <label
                      className={`flex items-start gap-3 p-3 rounded-xl border cursor-pointer transition ${
                        chatSettings.initial_scroll_position === 'bottom'
                          ? 'bg-indigo-600/15 border-indigo-500/60 text-white'
                          : 'bg-slate-950/60 border-slate-800 text-slate-300 hover:border-slate-700'
                      }`}
                    >
                      <input
                        type="radio"
                        name="chat_initial_scroll_position"
                        value="bottom"
                        data-testid="chat-initial-scroll-bottom"
                        checked={chatSettings.initial_scroll_position === 'bottom'}
                        onChange={() =>
                          setChatSettings((prev) => ({ ...prev, initial_scroll_position: 'bottom' }))
                        }
                        className="mt-0.5 accent-indigo-500 shrink-0"
                      />
                      <div className="min-w-0">
                        <div className="text-xs font-medium">会話の末尾</div>
                        <div className="text-[11px] text-slate-400 mt-0.5">
                          会話を開いたとき、常にタイムラインの一番下（最新出力の末尾）までスクロールします。
                        </div>
                      </div>
                    </label>
                  </div>
                </fieldset>

                <Toggle
                  checked={chatSettings.auto_scroll_on_stream}
                  onChange={(next) => setChatSettings((prev) => ({ ...prev, auto_scroll_on_stream: next }))}
                  disabled={reviewLoading || chatBusy}
                  label="応答生成中（ストリーミング中）に末尾へ自動スクロール"
                  description="オフの場合、AI が応答を生成・追記している間もスクロール位置を自動で動かしません。オンにすると最下部付近で自動追従します。"
                />
              </div>

              <div className="flex justify-end">
                <button
                  type="submit"
                  data-testid="chat-settings-save"
                  disabled={reviewLoading || chatBusy}
                  className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-500 disabled:opacity-50 text-white text-xs font-medium transition shadow-sm"
                >
                  <Save className="w-3.5 h-3.5" />
                  <span>{chatBusy ? '保存中...' : 'チャット設定を保存'}</span>
                </button>
              </div>
            </form>
          )}

          {activeTab === 'notifications' && (
            <NotificationSettingsPanel
              onSettingsChanged={onNotificationSettingsChanged}
              onSubscriptionChanged={onWebPushSubscriptionChanged}
            />
          )}

          {activeTab === 'models' && (
            <ModelSettingsPanel
              agents={agents}
              onSettingsChanged={onModelSettingsChanged}
            />
          )}
        </div>
      </div>
    </div>
  );
}
