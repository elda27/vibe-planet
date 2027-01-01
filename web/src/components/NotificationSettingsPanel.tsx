import { useCallback, useEffect, useRef, useState } from 'react';
import {
  AlertTriangle,
  Bell,
  BellOff,
  BellRing,
  CheckCircle2,
  Download,
  Laptop,
  RefreshCw,
  Save,
  Send,
  Smartphone,
  Trash2,
} from 'lucide-react';
import {
  NotificationSettingsResponse,
  PushSubscriptionView,
  UserNotificationSettings,
  apiFetch,
} from '../api/client';
import {
  BrowserPushPermission,
  detectDeviceLabel,
  formatRelativeNotificationTime,
  getBrowserNotificationPermission,
  getCurrentBrowserPushSubscription,
  isWebPushSupported,
  subscribeBrowserWebPush,
  unsubscribeBrowserWebPush,
} from '../utils/notifications';
import { usePwaInstall } from '../utils/pwa';

interface Props {
  onSettingsChanged?: (settings: UserNotificationSettings) => void;
  onSubscriptionChanged?: (subscribed: boolean) => void;
}

const DEFAULT_SETTINGS: UserNotificationSettings = {
  in_app_enabled: true,
  toast_enabled: true,
  browser_push_enabled: true,
  web_push_enabled: true,
  notify_on_completed: true,
  notify_on_failed: true,
  notify_on_permission: true,
  sound_enabled: false,
};

function SettingToggle({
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

export function NotificationSettingsPanel({ onSettingsChanged, onSubscriptionChanged }: Props) {
  const [settings, setSettings] = useState<UserNotificationSettings>(DEFAULT_SETTINGS);
  const [vapidPublicKey, setVapidPublicKey] = useState('');
  const [webPushReady, setWebPushReady] = useState(false);
  const [subscriptions, setSubscriptions] = useState<PushSubscriptionView[]>([]);
  const [deviceLabel, setDeviceLabel] = useState(() => detectDeviceLabel());

  const [browserSupported] = useState(() => isWebPushSupported());
  const [browserPerm, setBrowserPerm] = useState<BrowserPushPermission>(() => getBrowserNotificationPermission());
  const [thisDeviceSubscribed, setThisDeviceSubscribed] = useState(false);
  const {
    isInstalled: isPwaInstalled,
    canInstall: canInstallPwa,
    isIos: isIosPwa,
    installing: pwaInstalling,
    promptInstall: promptPwaInstall,
  } = usePwaInstall();

  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [pushBusy, setPushBusy] = useState(false);
  const [testBusy, setTestBusy] = useState(false);
  const [msg, setMsg] = useState('');
  const [err, setErr] = useState('');

  const onSettingsChangedRef = useRef(onSettingsChanged);
  onSettingsChangedRef.current = onSettingsChanged;
  const onSubscriptionChangedRef = useRef(onSubscriptionChanged);
  onSubscriptionChangedRef.current = onSubscriptionChanged;

  const load = useCallback(async () => {
    setLoading(true);
    setErr('');
    try {
      const [res, browserSub] = await Promise.all([
        apiFetch<NotificationSettingsResponse>('/api/v1/notifications/settings'),
        getCurrentBrowserPushSubscription(),
      ]);
      if (res.settings) {
        setSettings(res.settings);
        onSettingsChangedRef.current?.(res.settings);
      }
      setVapidPublicKey(res.vapid_public_key || '');
      setWebPushReady(Boolean(res.web_push_ready));
      setSubscriptions(res.push_subscriptions || []);
      setBrowserPerm(getBrowserNotificationPermission());
      const subscribed = Boolean(browserSub);
      setThisDeviceSubscribed(subscribed);
      onSubscriptionChangedRef.current?.(subscribed);
    } catch (e: any) {
      setErr(e.message || '通知設定の読み込みに失敗しました');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    load().catch(() => {});
  }, [load]);

  const handleEnableWebPush = async () => {
    setPushBusy(true);
    setMsg('');
    setErr('');
    try {
      const { saved } = await subscribeBrowserWebPush(vapidPublicKey, deviceLabel);
      setBrowserPerm(getBrowserNotificationPermission());
      setThisDeviceSubscribed(true);
      onSubscriptionChanged?.(true);
      setSubscriptions((prev) => [saved, ...prev.filter((s) => s.id !== saved.id)]);
      setMsg('この端末で Web Push 通知を有効化しました。ブラウザを閉じていても通知を受信できます。');
    } catch (e: any) {
      setBrowserPerm(getBrowserNotificationPermission());
      setErr(e.message || 'Web Push の登録に失敗しました');
    } finally {
      setPushBusy(false);
    }
  };

  const handleDisableWebPush = async () => {
    setPushBusy(true);
    setMsg('');
    setErr('');
    try {
      await unsubscribeBrowserWebPush();
      setThisDeviceSubscribed(false);
      onSubscriptionChanged?.(false);
      await load();
      setMsg('この端末の Web Push 通知を解除しました。');
    } catch (e: any) {
      setErr(e.message || 'Web Push の解除に失敗しました');
    } finally {
      setPushBusy(false);
    }
  };

  const handleDeleteSubscription = async (id: string) => {
    setMsg('');
    setErr('');
    try {
      await apiFetch(`/api/v1/notifications/push/subscriptions/${encodeURIComponent(id)}`, {
        method: 'DELETE',
      });
      setSubscriptions((prev) => prev.filter((s) => s.id !== id));
      setMsg('端末の Push 購読を削除しました。');
    } catch (e: any) {
      setErr(e.message || '購読の削除に失敗しました');
    }
  };

  const handleSaveSettings = async (e: React.FormEvent) => {
    e.preventDefault();
    setSaving(true);
    setMsg('');
    setErr('');
    try {
      const res = await apiFetch<{ settings: UserNotificationSettings }>('/api/v1/notifications/settings', {
        method: 'PUT',
        body: JSON.stringify(settings),
      });
      setSettings(res.settings);
      onSettingsChanged?.(res.settings);
      setMsg('通知設定を保存しました。');
    } catch (e: any) {
      setErr(e.message || '通知設定の保存に失敗しました');
    } finally {
      setSaving(false);
    }
  };

  const handleInstallPwa = async () => {
    setMsg('');
    setErr('');
    const outcome = await promptPwaInstall();
    if (outcome === 'accepted') {
      setMsg('Vibe Planet をアプリ（PWA）としてインストールしました。ホーム画面から起動できます。');
    } else if (outcome === 'dismissed') {
      setMsg('PWA のインストールをキャンセルしました。ブラウザメニューからもいつでもインストールできます。');
    }
  };

  const handleSendTest = async () => {
    setTestBusy(true);
    setMsg('');
    setErr('');
    try {
      const res = await apiFetch<{
        ok: boolean;
        push_sent: number;
        push_failed: number;
        push_expired: number;
      }>('/api/v1/notifications/test', { method: 'POST' });
      const parts = [`テスト通知を送信しました（Web Push 配信: ${res.push_sent} 件`];
      if (res.push_failed > 0) parts.push(`失敗: ${res.push_failed} 件`);
      if (res.push_expired > 0) parts.push(`失効削除: ${res.push_expired} 件`);
      setMsg(parts.join(' / ') + '）。');
      if (res.push_expired > 0 || res.push_failed > 0) {
        load().catch(() => {});
      }
    } catch (e: any) {
      setErr(e.message || 'テスト通知の送信に失敗しました');
    } finally {
      setTestBusy(false);
    }
  };

  return (
    <div className="space-y-5">
      {msg && (
        <div className="p-3 rounded-lg bg-emerald-500/10 border border-emerald-500/35 text-xs text-emerald-200 flex items-center gap-2">
          <CheckCircle2 className="w-4 h-4 text-emerald-400 shrink-0" />
          <span>{msg}</span>
        </div>
      )}
      {err && (
        <div className="p-3 rounded-lg bg-rose-500/10 border border-rose-500/35 text-xs text-rose-200 flex items-center gap-2">
          <AlertTriangle className="w-4 h-4 text-rose-400 shrink-0" />
          <span>{err}</span>
        </div>
      )}

      {/* PWA Install Section */}
      <section
        data-testid="pwa-install-section"
        className="rounded-xl bg-slate-900/70 border border-slate-800 p-4 sm:p-5 space-y-3"
      >
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="flex items-start gap-2.5">
            <div className="w-8 h-8 rounded-lg bg-indigo-500/15 border border-indigo-500/40 text-indigo-400 flex items-center justify-center shrink-0">
              <Smartphone className="w-4 h-4" />
            </div>
            <div>
              <h2 className="text-sm font-semibold text-white">PWA アプリとしてインストール</h2>
              <p className="text-xs text-slate-400 mt-0.5">
                ホーム画面へ PWA としてインストールすると独立アプリのように起動でき、Android Chrome の通知自動解除（Safety Check）の対象になりにくくなります。
              </p>
            </div>
          </div>

          <span
            data-testid="pwa-status-badge"
            className={`text-[11px] px-2 py-0.5 rounded-full border font-medium ${
              isPwaInstalled
                ? 'bg-emerald-500/15 border-emerald-500/35 text-emerald-300'
                : canInstallPwa
                  ? 'bg-indigo-500/15 border-indigo-500/35 text-indigo-300'
                  : 'bg-slate-800 border-slate-700 text-slate-300'
            }`}
          >
            {isPwaInstalled
              ? 'インストール済み (PWA)'
              : canInstallPwa
                ? 'インストール可能'
                : '未インストール'}
          </span>
        </div>

        {!isPwaInstalled && (
          <div className="flex flex-wrap items-center justify-between gap-3 pt-1">
            <p className="text-[11px] text-slate-400">
              {canInstallPwa
                ? '下のボタンからこの端末のホーム画面へ Vibe Planet をインストールできます。'
                : isIosPwa
                  ? 'iOS Safari では画面下部の「共有」アイコン →「ホーム画面に追加」からインストールしてください。'
                  : 'Android Chrome / デスクトップ Chrome ではブラウザ右上のメニュー（⋮）→「アプリをインストール」または「ホーム画面に追加」からインストールできます。'}
            </p>
            {canInstallPwa && (
              <button
                type="button"
                data-testid="pwa-install-button"
                disabled={pwaInstalling}
                onClick={handleInstallPwa}
                className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-xs text-white font-medium transition disabled:opacity-50 shrink-0"
              >
                <Download className="w-3.5 h-3.5" />
                <span>{pwaInstalling ? '起動中...' : 'アプリをインストール'}</span>
              </button>
            )}
          </div>
        )}
      </section>

      {/* Web Push Section */}
      <section className="rounded-xl bg-slate-900/70 border border-slate-800 p-4 sm:p-5 space-y-4">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="flex items-start gap-2.5">
            <div className="w-8 h-8 rounded-lg bg-indigo-500/15 border border-indigo-500/40 text-indigo-400 flex items-center justify-center shrink-0">
              <BellRing className="w-4 h-4" />
            </div>
            <div>
              <h2 className="text-sm font-semibold text-white">Web Push 通知（バックグラウンド / OS 通知）</h2>
              <p className="text-xs text-slate-400 mt-0.5">
                RFC 8291 暗号化と VAPID 署名により、ブラウザを閉じていてもセッション完了・失敗や権限承認待ちを OS 通知として受信できます。
              </p>
            </div>
          </div>

          <span
            className={`text-[11px] px-2 py-0.5 rounded-full border font-medium ${
              thisDeviceSubscribed
                ? 'bg-emerald-500/15 border-emerald-500/35 text-emerald-300'
                : browserPerm === 'denied'
                  ? 'bg-rose-500/15 border-rose-500/35 text-rose-300'
                  : 'bg-slate-800 border-slate-700 text-slate-300'
            }`}
          >
            {thisDeviceSubscribed
              ? 'この端末: 有効'
              : browserPerm === 'denied'
                ? 'ブラウザでブロック中'
                : !browserSupported
                  ? 'ブラウザ未対応'
                  : 'この端末: 未登録'}
          </span>
        </div>

        <div className="flex flex-col sm:flex-row sm:items-end gap-3 pt-1">
          <div className="flex-1 min-w-0">
            <label className="block text-[11px] text-slate-400 mb-1">端末ラベル（識別用）</label>
            <input
              type="text"
              value={deviceLabel}
              onChange={(e) => setDeviceLabel(e.target.value)}
              placeholder="例: MacBook Chrome / iPhone PWA"
              maxLength={120}
              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-1.5 text-xs text-slate-100 placeholder:text-slate-500 focus:outline-none focus:border-indigo-500"
            />
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {thisDeviceSubscribed ? (
              <button
                type="button"
                data-testid="webpush-disable-button"
                disabled={pushBusy}
                onClick={handleDisableWebPush}
                className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-lg bg-slate-800 hover:bg-slate-700 border border-slate-700 text-xs text-slate-200 font-medium transition disabled:opacity-50"
              >
                <BellOff className="w-3.5 h-3.5" />
                <span>{pushBusy ? '処理中...' : 'この端末の Web Push を解除'}</span>
              </button>
            ) : (
              <button
                type="button"
                data-testid="webpush-enable-button"
                disabled={pushBusy || !browserSupported || !webPushReady || browserPerm === 'denied'}
                onClick={handleEnableWebPush}
                className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-xs text-white font-medium transition disabled:opacity-50"
              >
                <BellRing className="w-3.5 h-3.5" />
                <span>{pushBusy ? '登録中...' : 'この端末で Web Push を有効にする'}</span>
              </button>
            )}

            <button
              type="button"
              data-testid="send-test-notification"
              disabled={testBusy}
              onClick={handleSendTest}
              className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-lg bg-slate-950 hover:bg-slate-800 border border-slate-700 text-xs text-slate-200 font-medium transition disabled:opacity-50"
            >
              <Send className="w-3.5 h-3.5 text-indigo-400" />
              <span>{testBusy ? '送信中...' : 'テスト通知を送信'}</span>
            </button>
          </div>
        </div>

        {/* Registered Devices */}
        <div className="pt-2 border-t border-slate-800/80 space-y-2">
          <div className="flex items-center justify-between">
            <h3 className="text-xs font-medium text-slate-300">
              登録済み Push 配信先端末 ({subscriptions.length})
            </h3>
            <button
              type="button"
              onClick={() => load()}
              disabled={loading}
              className="inline-flex items-center gap-1 text-[11px] text-slate-400 hover:text-slate-200"
            >
              <RefreshCw className={`w-3 h-3 ${loading ? 'animate-spin' : ''}`} />
              <span>更新</span>
            </button>
          </div>
          {subscriptions.length === 0 ? (
            <div className="text-xs text-slate-500 py-3 px-3 rounded-lg bg-slate-950/40 border border-slate-800/70">
              登録された Web Push 端末はまだありません。上のボタンからこの端末を登録してください。
            </div>
          ) : (
            <div className="space-y-2">
              {subscriptions.map((sub) => (
                <div
                  key={sub.id}
                  className="flex items-center justify-between gap-3 p-3 rounded-lg bg-slate-950/60 border border-slate-800"
                >
                  <div className="flex items-center gap-2.5 min-w-0">
                    <Laptop className="w-4 h-4 text-indigo-400 shrink-0" />
                    <div className="min-w-0">
                      <div className="text-xs font-medium text-slate-100 truncate">
                        {sub.device_label || 'Browser Device'}
                      </div>
                      <div className="text-[11px] text-slate-400 truncate font-mono">
                        {sub.endpoint_host}
                        {sub.last_used_at ? ` · 最終配信: ${formatRelativeNotificationTime(sub.last_used_at)}` : ''}
                      </div>
                      {sub.last_error && (
                        <div className="text-[11px] text-amber-300 mt-0.5 truncate">前回エラー: {sub.last_error}</div>
                      )}
                    </div>
                  </div>
                  <button
                    type="button"
                    onClick={() => handleDeleteSubscription(sub.id)}
                    className="p-1.5 rounded-lg text-slate-400 hover:text-rose-300 hover:bg-slate-800 transition shrink-0"
                    title="この端末を削除"
                  >
                    <Trash2 className="w-3.5 h-3.5" />
                  </button>
                </div>
              ))}
            </div>
          )}
        </div>
      </section>

      {/* Preferences Form */}
      <form onSubmit={handleSaveSettings} className="space-y-5">
        <section className="rounded-xl bg-slate-900/70 border border-slate-800 p-4 sm:p-5 space-y-3">
          <div className="flex items-center gap-2">
            <Bell className="w-4 h-4 text-indigo-400" />
            <h2 className="text-sm font-semibold text-white">通知対象イベント</h2>
          </div>
          <p className="text-xs text-slate-400">
            ユーザー発信の会話のみ通知対象です（定期実行・自律実行・Kanban Hook などの自動セッションは通知されません）。
          </p>
          <div className="space-y-2">
            <SettingToggle
              label="セッション完了"
              description="エージェントのタスク実行が正常に完了したときに通知します。"
              checked={settings.notify_on_completed}
              onChange={(v) => setSettings((s) => ({ ...s, notify_on_completed: v }))}
            />
            <SettingToggle
              label="セッション失敗"
              description="エージェントの実行エラーや起動失敗が発生したときに高優先度で通知します。"
              checked={settings.notify_on_failed}
              onChange={(v) => setSettings((s) => ({ ...s, notify_on_failed: v }))}
            />
            <SettingToggle
              label="権限承認リクエスト"
              description="ツール実行の Approve / Deny 承認待ちになったときに高優先度で通知します。"
              checked={settings.notify_on_permission}
              onChange={(v) => setSettings((s) => ({ ...s, notify_on_permission: v }))}
            />
          </div>
        </section>

        <section className="rounded-xl bg-slate-900/70 border border-slate-800 p-4 sm:p-5 space-y-3">
          <h2 className="text-sm font-semibold text-white">配信チャネル</h2>
          <div className="space-y-2">
            <SettingToggle
              label="アプリ内通知センター（ベル履歴）"
              description="ヘッダーのベルアイコンに未読バッジを表示し、通知履歴を DB に保存します。"
              checked={settings.in_app_enabled}
              onChange={(v) => setSettings((s) => ({ ...s, in_app_enabled: v }))}
            />
            <SettingToggle
              label="リアルタイムトースト表示"
              description="画面を開いているときに画面上部に通知バナーを表示します。"
              checked={settings.toast_enabled}
              onChange={(v) => setSettings((s) => ({ ...s, toast_enabled: v }))}
            />
            <SettingToggle
              label="Web Push 通知（バックグラウンド / OS 通知）"
              description="登録済みの全端末へ暗号化 Web Push 通知を送信します。"
              checked={settings.web_push_enabled}
              onChange={(v) => setSettings((s) => ({ ...s, web_push_enabled: v }))}
            />
            <SettingToggle
              label="ブラウザ通知フォールバック"
              description="Web Push 未登録のブラウザでも、タブが非アクティブな間にブラウザ通知を表示します。"
              checked={settings.browser_push_enabled}
              onChange={(v) => setSettings((s) => ({ ...s, browser_push_enabled: v }))}
            />
          </div>
        </section>

        <div className="flex justify-end">
          <button
            type="submit"
            data-testid="save-notification-settings"
            disabled={saving}
            className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-500 disabled:opacity-50 text-white text-xs font-medium transition shadow-sm"
          >
            <Save className="w-3.5 h-3.5" />
            <span>{saving ? '保存中...' : '通知設定を保存'}</span>
          </button>
        </div>
      </form>
    </div>
  );
}
