import { useCallback, useEffect, useState } from 'react';
import { BellRing, Download, Share, Smartphone, X } from 'lucide-react';
import {
  isPwaInstallPromptDismissed,
  markPwaInstallPromptDismissed,
  usePwaInstall,
} from '../utils/pwa';

export function PwaInstallDialog() {
  const { isInstalled, canInstall, isIos, installing, promptInstall } = usePwaInstall();
  const [dismissed, setDismissed] = useState<boolean>(() => isPwaInstallPromptDismissed());

  const handleDismiss = useCallback(() => {
    markPwaInstallPromptDismissed();
    setDismissed(true);
  }, []);

  const handleInstall = useCallback(async () => {
    markPwaInstallPromptDismissed();
    setDismissed(true);
    await promptInstall();
  }, [promptInstall]);

  useEffect(() => {
    if (isInstalled && !dismissed) {
      markPwaInstallPromptDismissed();
      setDismissed(true);
    }
  }, [isInstalled, dismissed]);

  const open = !dismissed && !isInstalled && (canInstall || isIos);

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        handleDismiss();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, handleDismiss]);

  if (!open) return null;

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/75 backdrop-blur-sm p-4"
      onClick={(e) => {
        if (e.target === e.currentTarget) {
          handleDismiss();
        }
      }}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-labelledby="pwa-install-dialog-title"
        data-testid="pwa-install-dialog"
        className="w-full max-w-sm rounded-2xl bg-slate-900 border border-slate-700/90 shadow-2xl p-5 space-y-4"
      >
        <div className="flex items-start justify-between gap-3">
          <div className="flex items-center gap-3 min-w-0">
            <img
              src="/icons/icon-192.png"
              alt="Vibe Planet"
              width={44}
              height={44}
              className="w-11 h-11 rounded-xl border border-indigo-500/40 shrink-0 shadow-md"
            />
            <div className="min-w-0">
              <h2
                id="pwa-install-dialog-title"
                className="text-sm font-semibold text-white leading-snug"
              >
                Vibe Planet をアプリとしてインストール
              </h2>
              <p className="text-[11px] text-slate-400 mt-0.5">
                ホーム画面に追加して快適に利用できます
              </p>
            </div>
          </div>
          <button
            type="button"
            aria-label="閉じる"
            onClick={handleDismiss}
            className="p-1 rounded-lg text-slate-400 hover:text-slate-200 hover:bg-slate-800 transition shrink-0"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        <ul className="space-y-2 text-xs text-slate-300">
          <li className="flex items-start gap-2">
            <Smartphone className="w-3.5 h-3.5 text-indigo-400 shrink-0 mt-0.5" />
            <span>ホーム画面から独立アプリのようにフルスクリーンで素早く起動できます。</span>
          </li>
          <li className="flex items-start gap-2">
            <BellRing className="w-3.5 h-3.5 text-indigo-400 shrink-0 mt-0.5" />
            <span>Android Chrome の通知自動解除（Safety Check）を防ぎやすくなります。</span>
          </li>
        </ul>

        {!canInstall && isIos && (
          <div className="rounded-xl bg-slate-950/70 border border-slate-800 p-3 text-xs text-slate-200 flex items-start gap-2.5">
            <Share className="w-4 h-4 text-indigo-400 shrink-0 mt-0.5" />
            <span>
              Safari 画面下部の<strong>「共有」</strong>アイコンから
              <strong>「ホーム画面に追加」</strong>を選択してください。
            </span>
          </div>
        )}

        <div className="flex items-center justify-end gap-2 pt-1">
          <button
            type="button"
            data-testid="pwa-install-dialog-dismiss"
            onClick={handleDismiss}
            className="px-3.5 py-2 rounded-lg bg-slate-800 hover:bg-slate-700 border border-slate-700 text-xs text-slate-200 font-medium transition"
          >
            {canInstall ? 'あとで' : '閉じる'}
          </button>
          {canInstall && (
            <button
              type="button"
              data-testid="pwa-install-dialog-confirm"
              disabled={installing}
              onClick={() => void handleInstall()}
              className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-xs text-white font-medium transition shadow-sm disabled:opacity-50"
            >
              <Download className="w-3.5 h-3.5" />
              <span>{installing ? '起動中...' : 'アプリをインストール'}</span>
            </button>
          )}
        </div>

        <p className="text-[11px] text-slate-500 text-center">
          あとから「設定 → 通知」からもインストールできます
        </p>
      </div>
    </div>
  );
}
