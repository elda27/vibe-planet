import { useEffect, useRef, useState } from 'react';
import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import {
  Check,
  CheckCircle2,
  Copy,
  CornerDownLeft,
  ExternalLink,
  KeyRound,
  Loader2,
  RotateCw,
  Send,
  Terminal as TerminalIcon,
  X,
  XCircle,
} from 'lucide-react';
import { wsBaseURL } from '../api/client';
import {
  extractDeviceCode,
  extractLoginUrl,
  normalizeLoginProvider,
  providerDisplayName,
  providerLoginHint,
  stripAnsi,
} from '../utils/providerAuth';

interface Props {
  open: boolean;
  agentId: string;
  agentName?: string;
  provider: string;
  workDir?: string;
  onClose: () => void;
  onSuccess?: () => void;
  retryLabel?: string;
  onRetryAfterLogin?: () => void;
  queuedCount?: number;
  queueAutoSend?: boolean;
}

export function ProviderLoginModal({
  open,
  agentId,
  agentName,
  provider,
  workDir,
  onClose,
  onSuccess,
  retryLabel,
  onRetryAfterLogin,
  queuedCount = 0,
  queueAutoSend = false,
}: Props) {
  const hostRef = useRef<HTMLDivElement | null>(null);
  const wsRef = useRef<WebSocket | null>(null);
  const rawBufferRef = useRef<string>('');
  const onSuccessRef = useRef(onSuccess);
  onSuccessRef.current = onSuccess;

  const [status, setStatus] = useState<'connecting' | 'connected' | 'succeeded' | 'failed' | 'error'>('connecting');
  const [errMsg, setErrMsg] = useState('');
  const [exitCode, setExitCode] = useState<number | null>(null);
  const [epoch, setEpoch] = useState(0);

  const [detectedUrl, setDetectedUrl] = useState('');
  const [deviceCode, setDeviceCode] = useState('');
  const [copiedKey, setCopiedKey] = useState<'url' | 'code' | null>(null);
  const [codeInput, setCodeInput] = useState('');

  const normalizedProvider = normalizeLoginProvider(provider) || provider;

  useEffect(() => {
    if (!open || !agentId || !normalizedProvider) return;
    const el = hostRef.current;
    if (!el) return;

    rawBufferRef.current = '';
    setDetectedUrl('');
    setDeviceCode('');
    setErrMsg('');
    setExitCode(null);
    setCodeInput('');
    setStatus('connecting');

    const term = new Terminal({
      cursorBlink: true,
      fontSize: 12.5,
      fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace',
      theme: {
        background: '#090d16',
        foreground: '#e2e8f0',
        cursor: '#818cf8',
        selectionBackground: 'rgba(99, 102, 241, 0.35)',
      },
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(el);
    const fitTimer = setTimeout(() => {
      try {
        fit.fit();
      } catch {
        // ignore layout race
      }
    }, 60);

    const qs = new URLSearchParams({ provider: normalizedProvider });
    if (workDir) qs.set('work_dir', workDir);
    const ws = new WebSocket(`${wsBaseURL()}/api/v1/agents/${agentId}/provider-login/ws?${qs.toString()}`);
    wsRef.current = ws;

    const decoder = new TextDecoder('utf-8');

    const sendResize = () => {
      try {
        fit.fit();
        if (ws.readyState === WebSocket.OPEN && term.cols > 0 && term.rows > 0) {
          ws.send(JSON.stringify({ type: 'resize', cols: term.cols, rows: term.rows }));
        }
      } catch {
        // ignore
      }
    };

    ws.onopen = () => {
      setStatus('connected');
      sendResize();
    };

    ws.onmessage = (ev) => {
      try {
        const msg = JSON.parse(ev.data);
        if (msg.error) {
          setStatus('error');
          setErrMsg(msg.error);
          term.writeln(`\r\n\x1b[31m[login error] ${msg.error}\x1b[0m`);
          return;
        }
        if (msg.data_b64) {
          const bin = atob(msg.data_b64);
          const bytes = new Uint8Array(bin.length);
          for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
          term.write(bytes);

          const chunk = decoder.decode(bytes, { stream: true });
          rawBufferRef.current = (rawBufferRef.current + chunk).slice(-32768);
          const clean = stripAnsi(rawBufferRef.current);
          const url = extractLoginUrl(clean);
          if (url) setDetectedUrl(url);
          const code = extractDeviceCode(clean);
          if (code) setDeviceCode(code);
        }
        if (msg.closed) {
          const code = typeof msg.exit_code === 'number' ? msg.exit_code : 0;
          setExitCode(code);
          if (code === 0) {
            setStatus('succeeded');
            term.writeln(`\r\n\x1b[32m[login completed successfully]\x1b[0m`);
            onSuccessRef.current?.();
          } else {
            setStatus('failed');
            term.writeln(`\r\n\x1b[33m[login process exited with code ${code}]\x1b[0m`);
          }
        }
      } catch {
        // ignore
      }
    };

    ws.onerror = () => {
      setStatus('error');
      setErrMsg('WebSocket connection error');
    };

    ws.onclose = () => {
      setStatus((cur) => (cur === 'succeeded' || cur === 'failed' || cur === 'error' ? cur : 'failed'));
    };

    const dataSub = term.onData((data) => {
      if (ws.readyState === WebSocket.OPEN) {
        ws.send(JSON.stringify({ type: 'input', data }));
      }
    });

    const ro = new ResizeObserver(() => sendResize());
    ro.observe(el);

    return () => {
      clearTimeout(fitTimer);
      ro.disconnect();
      dataSub.dispose();
      wsRef.current = null;
      try {
        ws.close();
      } catch {
        // ignore
      }
      term.dispose();
    };
  }, [open, agentId, normalizedProvider, workDir, epoch]);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [open, onClose]);

  if (!open) return null;

  const sendInput = (data: string) => {
    const ws = wsRef.current;
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify({ type: 'input', data }));
    }
  };

  const handleSubmitCode = (e: React.FormEvent) => {
    e.preventDefault();
    const val = codeInput.trim();
    if (!val) return;
    sendInput(val + '\r');
    setCodeInput('');
  };

  const handleCopy = (key: 'url' | 'code', text: string) => {
    navigator.clipboard?.writeText(text).then(() => {
      setCopiedKey(key);
      setTimeout(() => setCopiedKey((cur) => (cur === key ? null : cur)), 1800);
    });
  };

  return (
    <div
      className="fixed inset-0 z-50 bg-black/75 backdrop-blur-sm flex items-center justify-center p-2.5 sm:p-4"
      onClick={onClose}
    >
      <div
        onClick={(e) => e.stopPropagation()}
        className="w-full max-w-2xl max-h-[92dvh] flex flex-col bg-slate-900 border border-slate-700 rounded-2xl shadow-2xl overflow-hidden"
      >
        {/* Header */}
        <div className="px-4 py-3 border-b border-slate-800 flex items-center justify-between gap-2 bg-slate-950/60">
          <div className="flex items-center gap-2.5 min-w-0">
            <div className="w-8 h-8 rounded-xl bg-indigo-600/20 border border-indigo-500/40 flex items-center justify-center text-indigo-400 shrink-0">
              <KeyRound className="w-4 h-4" />
            </div>
            <div className="min-w-0">
              <h3 className="text-sm font-semibold text-white truncate">
                {providerDisplayName(normalizedProvider)} にログイン
              </h3>
              <div className="text-[11px] text-slate-400 flex items-center gap-1.5 truncate">
                {agentName && <span className="font-mono text-slate-300">{agentName}</span>}
                <span>•</span>
                <span>
                  {status === 'connecting'
                    ? '接続中...'
                    : status === 'connected'
                      ? '認証待機中'
                      : status === 'succeeded'
                        ? 'ログイン完了'
                        : '終了 / エラー'}
                </span>
              </div>
            </div>
          </div>
          <div className="flex items-center gap-1.5 shrink-0">
            <button
              type="button"
              onClick={() => setEpoch((v) => v + 1)}
              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-200 transition"
              title="ログイン処理を再起動"
            >
              <RotateCw className="w-3.5 h-3.5" />
              <span className="hidden sm:inline">再起動</span>
            </button>
            <button
              type="button"
              onClick={onClose}
              className="p-1.5 rounded-lg hover:bg-slate-800 text-slate-400 hover:text-white transition"
              title="閉じる"
            >
              <X className="w-4 h-4" />
            </button>
          </div>
        </div>

        {/* Guided Actions & Status */}
        <div className="p-3.5 sm:p-4 space-y-3 overflow-y-auto flex-1 min-h-0">
          <p className="text-xs text-slate-300 leading-relaxed">
            {providerLoginHint(normalizedProvider)}
          </p>

          {/* Status Banners */}
          {status === 'succeeded' && (
            <div className="p-3 rounded-xl bg-emerald-500/15 border border-emerald-500/40 text-emerald-200 text-xs flex flex-col sm:flex-row sm:items-center justify-between gap-2.5">
              <div className="flex items-center gap-2 font-medium">
                <CheckCircle2 className="w-4 h-4 text-emerald-400 shrink-0" />
                <span>
                  {providerDisplayName(normalizedProvider)} のログインが完了しました！
                  {queuedCount > 0 && queueAutoSend
                    ? ` キューの指示 (${queuedCount}件) を自動送信します。`
                    : ''}
                </span>
              </div>
              <div className="flex items-center gap-2 self-end sm:self-auto">
                {onRetryAfterLogin && (
                  <button
                    type="button"
                    onClick={() => {
                      onClose();
                      onRetryAfterLogin();
                    }}
                    className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-medium transition"
                  >
                    <RotateCw className="w-3.5 h-3.5" />
                    {retryLabel || '元のプロンプトを再実行'}
                  </button>
                )}
                <button
                  type="button"
                  onClick={onClose}
                  className="px-3 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-slate-100 text-xs font-medium transition"
                >
                  閉じる
                </button>
              </div>
            </div>
          )}

          {(status === 'error' || status === 'failed') && (
            <div className="p-3 rounded-xl bg-rose-500/10 border border-rose-500/35 text-rose-200 text-xs flex flex-col sm:flex-row sm:items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                <XCircle className="w-4 h-4 text-rose-400 shrink-0" />
                <span className="break-words">
                  {errMsg || `ログインプロセスが終了しました (exit code: ${exitCode ?? 'unknown'})`}
                </span>
              </div>
              <button
                type="button"
                onClick={() => setEpoch((v) => v + 1)}
                className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-rose-600/25 hover:bg-rose-600/35 border border-rose-500/40 text-rose-100 text-xs font-medium shrink-0 self-end sm:self-auto"
              >
                <RotateCw className="w-3.5 h-3.5" /> やり直す
              </button>
            </div>
          )}

          {/* Detected Sign-In URL & Optional Device Code */}
          {(detectedUrl || deviceCode) && status !== 'succeeded' && (
            <div className="p-3 rounded-xl bg-indigo-500/10 border border-indigo-500/35 space-y-2.5">
              {detectedUrl && (
                <div className="space-y-2">
                  <div className="text-[11px] font-semibold text-indigo-300">
                    1. ブラウザで認証ページを開いてサインイン
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    <a
                      href={detectedUrl}
                      target="_blank"
                      rel="noopener noreferrer"
                      className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium transition shadow-sm"
                    >
                      <ExternalLink className="w-3.5 h-3.5" /> 認証ページを開く
                    </a>
                    <button
                      type="button"
                      onClick={() => handleCopy('url', detectedUrl)}
                      className="inline-flex items-center gap-1.5 px-3 py-2 rounded-lg bg-slate-800 hover:bg-slate-700 border border-slate-700 text-slate-200 text-xs transition"
                    >
                      {copiedKey === 'url' ? (
                        <>
                          <Check className="w-3.5 h-3.5 text-emerald-400" /> コピー済み
                        </>
                      ) : (
                        <>
                          <Copy className="w-3.5 h-3.5" /> URLをコピー
                        </>
                      )}
                    </button>
                  </div>
                  <div className="text-[11px] font-mono text-slate-400 truncate" title={detectedUrl}>
                    {detectedUrl}
                  </div>
                </div>
              )}

              {deviceCode && (
                <div className="pt-2 border-t border-indigo-500/20 flex flex-wrap items-center justify-between gap-2">
                  <div>
                    <div className="text-[11px] text-indigo-300 font-medium">ワンタイムコード</div>
                    <div className="text-base font-mono font-bold tracking-widest text-white mt-0.5">
                      {deviceCode}
                    </div>
                  </div>
                  <button
                    type="button"
                    onClick={() => handleCopy('code', deviceCode)}
                    className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 border border-slate-700 text-slate-200 text-xs transition"
                  >
                    {copiedKey === 'code' ? (
                      <>
                        <Check className="w-3.5 h-3.5 text-emerald-400" /> コピー済み
                      </>
                    ) : (
                      <>
                        <Copy className="w-3.5 h-3.5" /> コードをコピー
                      </>
                    )}
                  </button>
                </div>
              )}
            </div>
          )}

          {/* Code / Interactive Input Form (great for mobile & pasting OAuth codes) */}
          {status === 'connected' && (
            <form onSubmit={handleSubmitCode} className="space-y-1.5">
              <div className="flex gap-2">
                <input
                  value={codeInput}
                  onChange={(e) => setCodeInput(e.target.value)}
                  placeholder="認証コードや入力内容を貼り付けて送信..."
                  autoComplete="off"
                  autoCorrect="off"
                  autoCapitalize="off"
                  spellCheck={false}
                  className="flex-1 min-w-0 bg-slate-950 border border-slate-700 rounded-xl px-3 py-2 text-base sm:text-xs font-mono text-slate-100 placeholder:text-slate-500 focus:outline-none focus:border-indigo-500"
                />
                <button
                  type="submit"
                  disabled={!codeInput.trim()}
                  className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl bg-indigo-600 hover:bg-indigo-500 disabled:opacity-40 text-white text-xs font-medium transition shrink-0"
                >
                  <Send className="w-3.5 h-3.5" /> 送信
                </button>
              </div>
              <div className="flex items-center gap-1.5 text-[11px]">
                <button
                  type="button"
                  onClick={() => sendInput('\r')}
                  className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-slate-800 hover:bg-slate-700 text-slate-300"
                >
                  <CornerDownLeft className="w-3 h-3" /> Enter
                </button>
                <button
                  type="button"
                  onClick={() => sendInput('\x03')}
                  className="px-2 py-1 rounded-md bg-slate-800 hover:bg-slate-700 text-slate-300 font-mono"
                >
                  Ctrl+C
                </button>
                {!detectedUrl && (
                  <span className="ml-auto inline-flex items-center gap-1 text-slate-500">
                    <Loader2 className="w-3 h-3 animate-spin" /> 出力を待機中...
                  </span>
                )}
              </div>
            </form>
          )}

          {/* Embedded Interactive PTY Terminal */}
          <div className="rounded-xl border border-slate-800 bg-[#090d16] overflow-hidden">
            <div className="px-3 py-1.5 bg-slate-950/90 border-b border-slate-800 flex items-center justify-between text-[11px] text-slate-400">
              <span className="inline-flex items-center gap-1.5 font-mono">
                <TerminalIcon className="w-3 h-3 text-indigo-400" />
                Live Login Terminal (interactive)
              </span>
              <span
                className={`w-2 h-2 rounded-full ${
                  status === 'connected'
                    ? 'bg-emerald-400 animate-pulse'
                    : status === 'succeeded'
                      ? 'bg-emerald-400'
                      : status === 'connecting'
                        ? 'bg-amber-400 animate-pulse'
                        : 'bg-rose-400'
                }`}
              />
            </div>
            <div ref={hostRef} className="h-[220px] sm:h-[260px] p-1" />
          </div>
        </div>
      </div>
    </div>
  );
}
