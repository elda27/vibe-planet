import { ReactNode, useCallback, useEffect, useRef, useState } from 'react';
import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import {
  ArrowDown,
  ArrowLeft,
  ArrowRight,
  ArrowUp,
  Check,
  ChevronDown,
  ChevronUp,
  ClipboardPaste,
  Copy,
  CornerDownLeft,
  Keyboard,
  KeyboardOff,
  Lock,
  Minus,
  PanelBottom,
  Plus,
  RotateCw,
  Send,
  SlidersHorizontal,
} from 'lucide-react';
import { wsBaseURL } from '../api/client';
import {
  ActiveModifiers,
  CTRL_COMBO_KEYS,
  FN_KEYS,
  KeyAction,
  ModifierState,
  NAV_KEYS,
  SYMBOL_KEYS,
  applyTerminalModifiers,
} from '../utils/terminalKeys';

export type TerminalStatus = 'connecting' | 'connected' | 'closed' | 'error';

interface Props {
  workspaceId?: string;
  agentId?: string;
  workDir?: string;
  title?: string;
  subtitle?: string;
  active?: boolean;
  hideHeader?: boolean;
  softKeyboardOpen?: boolean;
  headerExtra?: ReactNode;
  onStatusChange?: (status: TerminalStatus) => void;
  className?: string;
}

type DrawerTab = 'combos' | 'symbols' | 'nav' | 'input';

const FONT_SIZE_KEY = 'vp_terminal_font_size';
const KEYBAR_OPEN_KEY = 'vp_terminal_keybar_visible';

function readInitialFontSize(): number {
  if (typeof window === 'undefined') return 13;
  try {
    const saved = Number(window.localStorage.getItem(FONT_SIZE_KEY));
    if (Number.isFinite(saved) && saved >= 9 && saved <= 22) {
      return saved;
    }
  } catch {
    // ignore
  }
  return window.innerWidth < 640 ? 12 : 13.5;
}

function readInitialKeybarVisible(): boolean {
  if (typeof window === 'undefined') return true;
  try {
    const saved = window.localStorage.getItem(KEYBAR_OPEN_KEY);
    if (saved === '0') return false;
    if (saved === '1') return true;
  } catch {
    // ignore
  }
  return true;
}

function vibrateTap() {
  try {
    if (typeof navigator !== 'undefined' && typeof navigator.vibrate === 'function') {
      navigator.vibrate(6);
    }
  } catch {
    // ignore
  }
}

export function TerminalPane({
  workspaceId,
  agentId,
  workDir,
  title,
  subtitle,
  active = true,
  hideHeader = false,
  softKeyboardOpen = false,
  headerExtra,
  onStatusChange,
  className = '',
}: Props) {
  const hostRef = useRef<HTMLDivElement | null>(null);
  const termRef = useRef<Terminal | null>(null);
  const fitRef = useRef<FitAddon | null>(null);
  const wsRef = useRef<WebSocket | null>(null);
  const onStatusChangeRef = useRef(onStatusChange);
  onStatusChangeRef.current = onStatusChange;

  const [status, setStatus] = useState<TerminalStatus>('connecting');
  const [errMsg, setErrMsg] = useState('');
  const [epoch, setEpoch] = useState(0);
  const [dims, setDims] = useState<{ cols: number; rows: number }>({ cols: 0, rows: 0 });
  const [fontSize, setFontSize] = useState<number>(readInitialFontSize);
  const [showKeybar, setShowKeybar] = useState<boolean>(readInitialKeybarVisible);
  const [drawerTab, setDrawerTab] = useState<DrawerTab | null>(null);
  const [modifiers, setModifiers] = useState<ActiveModifiers>({ ctrl: 'off', alt: 'off' });
  const modifiersRef = useRef<ActiveModifiers>(modifiers);
  modifiersRef.current = modifiers;

  const lastModTapRef = useRef<{ ctrl: number; alt: number }>({ ctrl: 0, alt: 0 });
  const repeatTimerRef = useRef<number | null>(null);
  const repeatIntervalRef = useRef<number | null>(null);

  const [inputDraft, setInputDraft] = useState('');
  const [toast, setToast] = useState('');
  const [copied, setCopied] = useState(false);
  const [termFocused, setTermFocused] = useState(false);
  const wasFocusedOnDownRef = useRef(false);

  const showToast = useCallback((msg: string) => {
    setToast(msg);
    window.setTimeout(() => {
      setToast((cur) => (cur === msg ? '' : cur));
    }, 1800);
  }, []);

  const updateStatus = useCallback((next: TerminalStatus) => {
    setStatus(next);
    onStatusChangeRef.current?.(next);
  }, []);

  const clearRepeat = useCallback(() => {
    if (repeatTimerRef.current !== null) {
      window.clearTimeout(repeatTimerRef.current);
      repeatTimerRef.current = null;
    }
    if (repeatIntervalRef.current !== null) {
      window.clearInterval(repeatIntervalRef.current);
      repeatIntervalRef.current = null;
    }
  }, []);

  useEffect(() => () => clearRepeat(), [clearRepeat]);

  const releaseOnceModifiers = useCallback(() => {
    const cur = modifiersRef.current;
    if (cur.ctrl === 'once' || cur.alt === 'once') {
      const next: ActiveModifiers = {
        ctrl: cur.ctrl === 'once' ? 'off' : cur.ctrl,
        alt: cur.alt === 'once' ? 'off' : cur.alt,
      };
      modifiersRef.current = next;
      setModifiers(next);
    }
  }, []);

  const sendRaw = useCallback((data: string) => {
    const ws = wsRef.current;
    if (ws && ws.readyState === WebSocket.OPEN && data) {
      ws.send(JSON.stringify({ type: 'input', data }));
    }
  }, []);

  const sendWithModifiers = useCallback(
    (seq: string, applyMods = true) => {
      const mods = modifiersRef.current;
      const ctrlOn = applyMods && mods.ctrl !== 'off';
      const altOn = applyMods && mods.alt !== 'off';
      const { sequence, consumed } = applyTerminalModifiers(seq, ctrlOn, altOn);
      sendRaw(sequence);
      if (consumed) {
        releaseOnceModifiers();
      }
      termRef.current?.scrollToBottom();
    },
    [sendRaw, releaseOnceModifiers]
  );

  const fitAndResize = useCallback(() => {
    const fit = fitRef.current;
    const term = termRef.current;
    const ws = wsRef.current;
    if (!fit || !term) return;
    try {
      fit.fit();
      if (term.cols > 0 && term.rows > 0) {
        setDims((prev) =>
          prev.cols === term.cols && prev.rows === term.rows ? prev : { cols: term.cols, rows: term.rows }
        );
        if (ws && ws.readyState === WebSocket.OPEN) {
          ws.send(JSON.stringify({ type: 'resize', cols: term.cols, rows: term.rows }));
        }
      }
    } catch {
      // ignore layout race
    }
  }, []);

  // Build WebSocket endpoint URL for either workspace or direct agent shell
  const buildWsUrl = useCallback(
    (cols: number, rows: number) => {
      const qs = new URLSearchParams();
      if (cols >= 20) qs.set('cols', String(cols));
      if (rows >= 5) qs.set('rows', String(rows));
      if (workspaceId) {
        return `${wsBaseURL()}/api/v1/workspaces/${encodeURIComponent(workspaceId)}/terminal/ws?${qs.toString()}`;
      }
      if (agentId) {
        if (workDir && workDir.trim()) {
          qs.set('work_dir', workDir.trim());
        }
        return `${wsBaseURL()}/api/v1/agents/${encodeURIComponent(agentId)}/terminal/ws?${qs.toString()}`;
      }
      return '';
    },
    [workspaceId, agentId, workDir]
  );

  useEffect(() => {
    const el = hostRef.current;
    if (!el || (!workspaceId && !agentId)) return;

    const term = new Terminal({
      cursorBlink: true,
      scrollback: 5000,
      fontSize,
      fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace',
      theme: {
        background: '#090d16',
        foreground: '#e2e8f0',
        cursor: '#818cf8',
        cursorAccent: '#090d16',
        selectionBackground: 'rgba(99, 102, 241, 0.35)',
        black: '#0f172a',
        red: '#f87171',
        green: '#34d399',
        yellow: '#fbbf24',
        blue: '#60a5fa',
        magenta: '#c084fc',
        cyan: '#22d3ee',
        white: '#e2e8f0',
        brightBlack: '#475569',
        brightRed: '#fca5a5',
        brightGreen: '#6ee7b7',
        brightYellow: '#fde68a',
        brightBlue: '#93c5fd',
        brightMagenta: '#d8b4fe',
        brightCyan: '#67e8f9',
        brightWhite: '#f8fafc',
      },
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(el);
    termRef.current = term;
    fitRef.current = fit;

    let initialCols = 80;
    let initialRows = 24;
    try {
      fit.fit();
      if (term.cols > 0 && term.rows > 0) {
        initialCols = term.cols;
        initialRows = term.rows;
        setDims({ cols: term.cols, rows: term.rows });
      }
    } catch {
      // ignore initial layout race
    }

    const wsUrl = buildWsUrl(initialCols, initialRows);
    if (!wsUrl) return;

    updateStatus('connecting');
    setErrMsg('');
    const ws = new WebSocket(wsUrl);
    wsRef.current = ws;

    const sendResize = () => {
      try {
        fit.fit();
        if (term.cols > 0 && term.rows > 0) {
          setDims((prev) =>
            prev.cols === term.cols && prev.rows === term.rows ? prev : { cols: term.cols, rows: term.rows }
          );
          if (ws.readyState === WebSocket.OPEN) {
            ws.send(JSON.stringify({ type: 'resize', cols: term.cols, rows: term.rows }));
          }
        }
      } catch {
        // ignore
      }
    };

    const initialFitTimer = window.setTimeout(sendResize, 60);

    ws.onopen = () => {
      updateStatus('connected');
      sendResize();
    };

    ws.onmessage = (ev) => {
      try {
        const msg = JSON.parse(ev.data);
        if (msg.error) {
          updateStatus('error');
          setErrMsg(msg.error);
          term.writeln(`\r\n\x1b[31m[terminal error] ${msg.error}\x1b[0m`);
          return;
        }
        if (msg.data_b64) {
          const bin = atob(msg.data_b64);
          const bytes = new Uint8Array(bin.length);
          for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
          term.write(bytes);
        }
        if (msg.closed) {
          updateStatus('closed');
          term.writeln(`\r\n\x1b[33m[process exited with code ${msg.exit_code ?? 0}]\x1b[0m`);
        }
      } catch {
        // ignore
      }
    };

    ws.onerror = () => {
      updateStatus('error');
      setErrMsg('WebSocket connection error');
    };

    ws.onclose = () => {
      setStatus((prev) => {
        const next = prev === 'error' ? prev : 'closed';
        onStatusChangeRef.current?.(next);
        return next;
      });
    };

    const dataSub = term.onData((data) => {
      if (ws.readyState !== WebSocket.OPEN) return;
      const mods = modifiersRef.current;
      const { sequence, consumed } = applyTerminalModifiers(data, mods.ctrl !== 'off', mods.alt !== 'off');
      ws.send(JSON.stringify({ type: 'input', data: sequence }));
      if (consumed) {
        const next: ActiveModifiers = {
          ctrl: mods.ctrl === 'once' ? 'off' : mods.ctrl,
          alt: mods.alt === 'once' ? 'off' : mods.alt,
        };
        if (next.ctrl !== mods.ctrl || next.alt !== mods.alt) {
          modifiersRef.current = next;
          setModifiers(next);
        }
      }
    });

    const ro = new ResizeObserver(() => sendResize());
    ro.observe(el);

    const helperTextarea = el.querySelector('textarea.xterm-helper-textarea') as HTMLTextAreaElement | null;
    const onTermFocus = () => setTermFocused(true);
    const onTermBlur = () => setTermFocused(false);
    helperTextarea?.addEventListener('focus', onTermFocus);
    helperTextarea?.addEventListener('blur', onTermBlur);

    const onViewportResize = () => {
      window.setTimeout(() => {
        sendResize();
        term.scrollToBottom();
      }, 40);
    };
    window.visualViewport?.addEventListener('resize', onViewportResize);

    return () => {
      window.clearTimeout(initialFitTimer);
      window.visualViewport?.removeEventListener('resize', onViewportResize);
      helperTextarea?.removeEventListener('focus', onTermFocus);
      helperTextarea?.removeEventListener('blur', onTermBlur);
      ro.disconnect();
      dataSub.dispose();
      setTermFocused(false);
      wsRef.current = null;
      termRef.current = null;
      fitRef.current = null;
      try {
        ws.close();
      } catch {
        // ignore
      }
      term.dispose();
    };
    // fontSize is handled dynamically in a separate effect so changing font size doesn't drop the shell
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [workspaceId, agentId, workDir, epoch, buildWsUrl, updateStatus]);

  // Apply font size live without reconnecting
  useEffect(() => {
    try {
      window.localStorage.setItem(FONT_SIZE_KEY, String(fontSize));
    } catch {
      // ignore
    }
    const term = termRef.current;
    if (term) {
      term.options.fontSize = fontSize;
      fitAndResize();
    }
  }, [fontSize, fitAndResize]);

  // Persist keybar visibility and re-fit when toolbar height changes
  useEffect(() => {
    try {
      window.localStorage.setItem(KEYBAR_OPEN_KEY, showKeybar ? '1' : '0');
    } catch {
      // ignore
    }
    const t = window.setTimeout(() => {
      fitAndResize();
      termRef.current?.scrollToBottom();
    }, 30);
    return () => window.clearTimeout(t);
  }, [showKeybar, drawerTab, fitAndResize]);

  // Re-fit when tab becomes active
  useEffect(() => {
    if (!active) return;
    const t = window.setTimeout(() => {
      fitAndResize();
    }, 40);
    return () => window.clearTimeout(t);
  }, [active, fitAndResize]);

  const toggleModifier = (key: 'ctrl' | 'alt') => {
    vibrateTap();
    const now = Date.now();
    const prevTap = lastModTapRef.current[key];
    lastModTapRef.current[key] = now;
    const isDoubleTap = now - prevTap < 360;

    setModifiers((prev) => {
      const cur = prev[key];
      let nextState: ModifierState;
      if (cur === 'off') {
        nextState = 'once';
      } else if (cur === 'once') {
        nextState = isDoubleTap ? 'lock' : 'off';
      } else {
        nextState = 'off';
      }
      const next = { ...prev, [key]: nextState };
      modifiersRef.current = next;
      return next;
    });
  };

  const triggerKeyAction = (action: KeyAction) => {
    vibrateTap();
    sendWithModifiers(action.sequence, Boolean(action.modifiable));
  };

  const startRepeatableKey = (action: KeyAction) => {
    clearRepeat();
    triggerKeyAction(action);
    if (!action.repeatable) return;
    repeatTimerRef.current = window.setTimeout(() => {
      repeatIntervalRef.current = window.setInterval(() => {
        sendWithModifiers(action.sequence, Boolean(action.modifiable));
      }, 65);
    }, 360);
  };

  const handleCopySelection = async () => {
    const sel = termRef.current?.getSelection() || '';
    if (!sel) {
      showToast('コピーするテキストを選択してください');
      return;
    }
    try {
      await navigator.clipboard.writeText(sel);
      setCopied(true);
      showToast('選択範囲をコピーしました');
      window.setTimeout(() => setCopied(false), 1500);
    } catch {
      showToast('クリップボードへのコピーに失敗しました');
    }
  };

  const handleClipboardPaste = async () => {
    vibrateTap();
    try {
      const text = await navigator.clipboard.readText();
      if (text) {
        sendRaw(text);
        termRef.current?.scrollToBottom();
        showToast('貼り付けました');
        return;
      }
      showToast('クリップボードが空です');
    } catch {
      // Mobile browsers often restrict direct clipboard.readText() — open inline paste/IME bar instead
      setDrawerTab('input');
      showToast('下の入力欄に貼り付けて送信できます');
    }
  };

  const getHelperTextarea = () =>
    hostRef.current?.querySelector('textarea.xterm-helper-textarea') as HTMLTextAreaElement | null;

  const handleKeyboardPointerDown = () => {
    const ta = getHelperTextarea();
    wasFocusedOnDownRef.current = Boolean(ta && document.activeElement === ta) || softKeyboardOpen;
  };

  const handleToggleKeyboard = () => {
    vibrateTap();
    const ta = getHelperTextarea();
    const isOpen = wasFocusedOnDownRef.current || Boolean(ta && document.activeElement === ta);
    wasFocusedOnDownRef.current = false;

    if (isOpen) {
      ta?.blur();
      if (document.activeElement instanceof HTMLElement) {
        document.activeElement.blur();
      }
      setTermFocused(false);
      return;
    }

    if (drawerTab === 'input') {
      setDrawerTab(null);
    }
    if (ta) {
      ta.focus({ preventScroll: true });
    }
    termRef.current?.focus();
    termRef.current?.scrollToBottom();
  };

  const handleSendDraft = (withEnter: boolean) => {
    if (!inputDraft && !withEnter) return;
    vibrateTap();
    sendRaw(withEnter ? `${inputDraft}\r` : inputDraft);
    setInputDraft('');
    termRef.current?.scrollToBottom();
  };

  const toggleDrawer = (tab: DrawerTab) => {
    vibrateTap();
    setDrawerTab((cur) => (cur === tab ? null : tab));
  };

  const modifierBanner = (() => {
    const parts: string[] = [];
    if (modifiers.ctrl === 'once') parts.push('CTRL (1回)');
    if (modifiers.ctrl === 'lock') parts.push('CTRL (固定)');
    if (modifiers.alt === 'once') parts.push('ALT (1回)');
    if (modifiers.alt === 'lock') parts.push('ALT (固定)');
    return parts.join(' + ');
  })();

  const modButtonClass = (state: ModifierState) =>
    state === 'lock'
      ? 'bg-indigo-500 text-white border-indigo-400 shadow-sm shadow-indigo-500/40 font-semibold'
      : state === 'once'
        ? 'bg-indigo-600/35 text-indigo-100 border-indigo-400/80 ring-1 ring-indigo-400/50 font-semibold'
        : 'bg-slate-800/95 hover:bg-slate-700 active:bg-slate-600 text-slate-200 border-slate-700/90';

  const keyToneClass = (tone?: KeyAction['tone']) =>
    tone === 'danger'
      ? 'bg-rose-500/15 hover:bg-rose-500/25 active:bg-rose-500/35 text-rose-200 border-rose-500/35'
      : tone === 'accent'
        ? 'bg-indigo-600/25 hover:bg-indigo-600/35 active:bg-indigo-600/45 text-indigo-100 border-indigo-500/40'
        : 'bg-slate-800/95 hover:bg-slate-700 active:bg-slate-600 text-slate-100 border-slate-700/90';

  const keyboardActive = termFocused || softKeyboardOpen;

  const arrowKeys = [
    { id: 'left', label: '←', seq: '\x1b[D', Icon: ArrowLeft },
    { id: 'down', label: '↓', seq: '\x1b[B', Icon: ArrowDown },
    { id: 'up', label: '↑', seq: '\x1b[A', Icon: ArrowUp },
    { id: 'right', label: '→', seq: '\x1b[C', Icon: ArrowRight },
  ] as const;

  const renderArrowButtons = (sizeClass: string) =>
    arrowKeys.map(({ id, label, seq, Icon }) => {
      const action: KeyAction = {
        id,
        label,
        sequence: seq,
        repeatable: true,
        modifiable: true,
      };
      return (
        <button
          key={id}
          type="button"
          tabIndex={-1}
          title={label}
          onMouseDown={(e) => e.preventDefault()}
          onPointerDown={(e) => {
            e.preventDefault();
            startRepeatableKey(action);
          }}
          onPointerUp={clearRepeat}
          onPointerLeave={clearRepeat}
          onPointerCancel={clearRepeat}
          className={`${sizeClass} inline-flex items-center justify-center rounded-md border bg-slate-800/95 hover:bg-slate-700 active:bg-indigo-600/40 border-slate-700/90 text-slate-100 shrink-0 touch-manipulation`}
        >
          <Icon className="w-4 h-4" />
        </button>
      );
    });

  return (
    <div
      className={`flex flex-col h-full min-h-0 bg-[#090d16] rounded-lg border border-slate-800 overflow-hidden ${className}`}
    >
      {/* Terminal Status & Control Header */}
      {!hideHeader && (
        <div className="flex items-center justify-between gap-1.5 px-2.5 sm:px-3 py-1.5 bg-slate-900/95 border-b border-slate-800 text-xs shrink-0">
          <div className="flex items-center gap-2 min-w-0">
            <span
              className={`w-2 h-2 rounded-full shrink-0 ${
                status === 'connected'
                  ? 'bg-emerald-400'
                  : status === 'connecting'
                    ? 'bg-amber-400 animate-pulse'
                    : 'bg-rose-400'
              }`}
            />
            <div className="min-w-0 flex items-center gap-1.5">
              <span className="font-mono text-slate-200 truncate text-[11px] sm:text-xs">
                {title || `PTY (${status})`}
              </span>
              {subtitle && (
                <span className="hidden md:inline font-mono text-[11px] text-slate-500 truncate max-w-[260px]" title={subtitle}>
                  {subtitle}
                </span>
              )}
              {dims.cols > 0 && (
                <span className="hidden sm:inline font-mono text-[10px] text-slate-500">
                  {dims.cols}×{dims.rows}
                </span>
              )}
            </div>
            {errMsg && (
              <span className="text-rose-400 truncate max-w-[160px] sm:max-w-xs text-[11px]" title={errMsg}>
                {errMsg}
              </span>
            )}
          </div>

          <div className="flex items-center gap-1 shrink-0">
            {headerExtra}

            {/* Font size controls */}
            <div className="inline-flex items-center rounded-md bg-slate-800/80 border border-slate-700/70">
              <button
                type="button"
                tabIndex={-1}
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => setFontSize((s) => Math.max(9, Math.round((s - 1) * 2) / 2))}
                className="px-1.5 py-1 text-slate-300 hover:text-white hover:bg-slate-700 rounded-l-md"
                title="文字サイズを小さく"
              >
                <Minus className="w-3 h-3" />
              </button>
              <span className="px-1 text-[10px] font-mono text-slate-400 select-none">{fontSize}</span>
              <button
                type="button"
                tabIndex={-1}
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => setFontSize((s) => Math.min(20, Math.round((s + 1) * 2) / 2))}
                className="px-1.5 py-1 text-slate-300 hover:text-white hover:bg-slate-700 rounded-r-md"
                title="文字サイズを大きく"
              >
                <Plus className="w-3 h-3" />
              </button>
            </div>

            <button
              type="button"
              tabIndex={-1}
              onMouseDown={(e) => e.preventDefault()}
              onClick={handleCopySelection}
              className="p-1.5 rounded-md bg-slate-800/80 hover:bg-slate-700 text-slate-300 hover:text-white"
              title="選択範囲をコピー"
            >
              {copied ? <Check className="w-3.5 h-3.5 text-emerald-400" /> : <Copy className="w-3.5 h-3.5" />}
            </button>

            <button
              type="button"
              tabIndex={-1}
              onMouseDown={(e) => e.preventDefault()}
              onClick={handleClipboardPaste}
              className="p-1.5 rounded-md bg-slate-800/80 hover:bg-slate-700 text-slate-300 hover:text-white"
              title="貼り付け"
            >
              <ClipboardPaste className="w-3.5 h-3.5" />
            </button>

            <button
              type="button"
              tabIndex={-1}
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => setShowKeybar((v) => !v)}
              className={`inline-flex items-center gap-1 px-2 py-1 rounded-md border text-[11px] transition ${
                showKeybar
                  ? 'bg-indigo-600/25 border-indigo-500/40 text-indigo-200'
                  : 'bg-slate-800/80 border-slate-700/70 text-slate-400 hover:text-slate-200'
              }`}
              title="スマホ用拡張キーバーを表示/非表示"
            >
              <PanelBottom className="w-3.5 h-3.5" />
              <span className="hidden sm:inline">Keys</span>
            </button>

            <button
              type="button"
              tabIndex={-1}
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => setEpoch((e) => e + 1)}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-slate-800 hover:bg-slate-700 text-slate-200 text-[11px]"
              title="シェルを再接続"
            >
              <RotateCw className="w-3 h-3" />
              <span className="hidden sm:inline">Reconnect</span>
            </button>
          </div>
        </div>
      )}

      {/* Main xterm.js viewport */}
      <div className="relative flex-1 min-h-0 overflow-hidden bg-[#090d16]">
        <div ref={hostRef} className="w-full h-full" />

        {/* Subtle status / feedback toast */}
        {(toast || modifierBanner) && (
          <div className="pointer-events-none absolute top-2 right-2 z-10 flex flex-col items-end gap-1">
            {modifierBanner && (
              <div className="px-2.5 py-1 rounded-full bg-indigo-600/90 text-white text-[11px] font-mono shadow-lg border border-indigo-400/50">
                {modifierBanner} — 次のキーを押してください
              </div>
            )}
            {toast && (
              <div className="px-2.5 py-1 rounded-full bg-slate-900/95 text-slate-100 text-[11px] shadow-lg border border-slate-700">
                {toast}
              </div>
            )}
          </div>
        )}

        {/* Quick floating keyboard & keybar trigger when extra keybar is hidden */}
        {!showKeybar && (
          <div
            className={`absolute right-2.5 z-10 flex items-center gap-1.5 ${
              softKeyboardOpen ? 'bottom-2' : 'bottom-[max(0.625rem,env(safe-area-inset-bottom))]'
            }`}
          >
            <button
              type="button"
              tabIndex={-1}
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => {
                vibrateTap();
                setShowKeybar(true);
              }}
              className="inline-flex items-center gap-1 h-9 px-2.5 rounded-full border border-slate-700/90 bg-slate-900/90 hover:bg-slate-800 text-slate-200 text-[11px] shadow-lg backdrop-blur-sm touch-manipulation"
              title="拡張キーバーを表示"
            >
              <PanelBottom className="w-3.5 h-3.5" />
              <span>Keys</span>
            </button>
            <button
              type="button"
              tabIndex={-1}
              onPointerDown={handleKeyboardPointerDown}
              onMouseDown={(e) => e.preventDefault()}
              onClick={handleToggleKeyboard}
              className={`inline-flex items-center justify-center w-10 h-10 rounded-full border shadow-lg backdrop-blur-sm transition touch-manipulation ${
                keyboardActive
                  ? 'bg-indigo-600 border-indigo-400 text-white'
                  : 'bg-slate-900/95 hover:bg-slate-800 border-indigo-500/60 text-indigo-300'
              }`}
              title={keyboardActive ? 'ソフトキーボードを閉じる' : 'ソフトキーボードを表示'}
            >
              {keyboardActive ? <KeyboardOff className="w-4 h-4" /> : <Keyboard className="w-4 h-4" />}
            </button>
          </div>
        )}
      </div>

      {/* Smartphone SSH Extra Keys Toolbar */}
      {showKeybar && (
        <div
          className={`bg-slate-950/95 border-t border-slate-800 select-none shrink-0 ${
            softKeyboardOpen ? '' : 'pb-[env(safe-area-inset-bottom)]'
          }`}
        >
          {/* Expandable Secondary Panel (Combos / Symbols / Nav & Fn / IME & Paste Input) */}
          {drawerTab && (
            <div className="border-b border-slate-800/90 bg-slate-900/80 px-2 py-1.5 space-y-1.5">
              {/* Drawer Category Tabs */}
              <div className="flex items-center justify-between gap-1">
                <div className="flex items-center gap-1 overflow-x-auto no-scrollbar">
                  {(
                    [
                      ['combos', '^Ctrl組合せ'],
                      ['symbols', '記号'],
                      ['nav', '移動・Fキー'],
                      ['input', '入力・貼付'],
                    ] as const
                  ).map(([id, label]) => (
                    <button
                      key={id}
                      type="button"
                      tabIndex={-1}
                      onMouseDown={(e) => e.preventDefault()}
                      onClick={() => setDrawerTab(id)}
                      className={`px-2.5 py-1 rounded-md text-[11px] font-medium whitespace-nowrap transition touch-manipulation ${
                        drawerTab === id
                          ? 'bg-indigo-600 text-white'
                          : 'bg-slate-800/80 text-slate-400 hover:text-slate-200'
                      }`}
                    >
                      {label}
                    </button>
                  ))}
                </div>
                <button
                  type="button"
                  tabIndex={-1}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => setDrawerTab(null)}
                  className="p-1 rounded-md text-slate-400 hover:text-white hover:bg-slate-800 shrink-0"
                  title="パネルを閉じる"
                >
                  <ChevronDown className="w-4 h-4" />
                </button>
              </div>

              {/* Tab 1: One-tap Ctrl Combos */}
              {drawerTab === 'combos' && (
                <div className="flex items-center gap-1.5 overflow-x-auto no-scrollbar py-0.5">
                  {CTRL_COMBO_KEYS.map((k) => (
                    <button
                      key={k.id}
                      type="button"
                      tabIndex={-1}
                      title={k.title}
                      onMouseDown={(e) => e.preventDefault()}
                      onClick={() => triggerKeyAction(k)}
                      className={`px-2.5 h-8 min-w-[40px] rounded-md border font-mono text-xs shrink-0 transition touch-manipulation ${keyToneClass(k.tone)}`}
                    >
                      {k.label}
                    </button>
                  ))}
                </div>
              )}

              {/* Tab 2: Programming & Shell Symbols */}
              {drawerTab === 'symbols' && (
                <div className="flex items-center gap-1 overflow-x-auto no-scrollbar py-0.5">
                  {SYMBOL_KEYS.map((k) => (
                    <button
                      key={k.id}
                      type="button"
                      tabIndex={-1}
                      title={k.title}
                      onMouseDown={(e) => e.preventDefault()}
                      onClick={() => triggerKeyAction(k)}
                      className="px-2.5 h-8 min-w-[34px] rounded-md border bg-slate-800/95 hover:bg-slate-700 active:bg-slate-600 border-slate-700/90 text-slate-100 font-mono text-sm shrink-0 transition touch-manipulation"
                    >
                      {k.label}
                    </button>
                  ))}
                </div>
              )}

              {/* Tab 3: Navigation & Function Keys */}
              {drawerTab === 'nav' && (
                <div className="space-y-1.5 py-0.5">
                  <div className="flex items-center gap-1 overflow-x-auto no-scrollbar">
                    {NAV_KEYS.map((k) => (
                      <button
                        key={k.id}
                        type="button"
                        tabIndex={-1}
                        title={k.title}
                        onMouseDown={(e) => e.preventDefault()}
                        onClick={() => triggerKeyAction(k)}
                        className={`px-2.5 h-8 rounded-md border font-mono text-xs shrink-0 transition touch-manipulation ${keyToneClass(k.tone)}`}
                      >
                        {k.label}
                      </button>
                    ))}
                  </div>
                  <div className="flex items-center gap-1 overflow-x-auto no-scrollbar">
                    {FN_KEYS.map((k) => (
                      <button
                        key={k.id}
                        type="button"
                        tabIndex={-1}
                        onMouseDown={(e) => e.preventDefault()}
                        onClick={() => triggerKeyAction(k)}
                        className="px-2 h-7 min-w-[36px] rounded-md border bg-slate-800/80 hover:bg-slate-700 active:bg-slate-600 border-slate-700/80 text-slate-300 font-mono text-[11px] shrink-0 transition touch-manipulation"
                      >
                        {k.label}
                      </button>
                    ))}
                  </div>
                </div>
              )}

              {/* Tab 4: Mobile IME / Multi-line Paste Composer */}
              {drawerTab === 'input' && (
                <div className="flex items-center gap-1.5 py-0.5">
                  <input
                    type="text"
                    value={inputDraft}
                    onChange={(e) => setInputDraft(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                        e.preventDefault();
                        handleSendDraft(true);
                      }
                    }}
                    placeholder="コマンドや日本語・貼付テキストを入力..."
                    autoComplete="off"
                    autoCorrect="off"
                    autoCapitalize="off"
                    spellCheck={false}
                    className="flex-1 min-w-0 h-9 bg-slate-950 border border-slate-700 rounded-lg px-2.5 text-base sm:text-xs font-mono text-slate-100 placeholder:text-slate-500 focus:outline-none focus:border-indigo-500"
                  />
                  <button
                    type="button"
                    onClick={() => handleSendDraft(false)}
                    disabled={!inputDraft}
                    className="inline-flex items-center gap-1 h-9 px-2.5 rounded-lg bg-slate-800 hover:bg-slate-700 disabled:opacity-40 text-slate-200 text-xs shrink-0 touch-manipulation"
                    title="改行なしで送信"
                  >
                    <Send className="w-3.5 h-3.5" />
                    <span className="hidden xs:inline">送信</span>
                  </button>
                  <button
                    type="button"
                    onClick={() => handleSendDraft(true)}
                    className="inline-flex items-center gap-1 h-9 px-3 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium shrink-0 touch-manipulation"
                    title="Enter付きで送信"
                  >
                    <CornerDownLeft className="w-3.5 h-3.5" />
                    <span>実行</span>
                  </button>
                </div>
              )}
            </div>
          )}

          {/* Row 1: Primary Control Keys (left scrollable) + Pinned Actions & Keyboard Toggle (always visible on right) */}
          <div className="flex items-center gap-1 px-1.5 py-1.5">
            <div className="flex items-center gap-1 flex-1 min-w-0 overflow-x-auto no-scrollbar">
              {/* ESC */}
              <button
                type="button"
                tabIndex={-1}
                title="Escape"
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => triggerKeyAction({ id: 'esc', label: 'ESC', sequence: '\x1b' })}
                className="px-2 sm:px-2.5 h-9 rounded-md border bg-slate-800/95 hover:bg-slate-700 active:bg-slate-600 border-slate-700/90 text-slate-100 font-mono text-[11px] font-medium shrink-0 touch-manipulation"
              >
                ESC
              </button>

              {/* TAB */}
              <button
                type="button"
                tabIndex={-1}
                title="Tab (補完)"
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => triggerKeyAction({ id: 'tab', label: 'TAB', sequence: '\t' })}
                className="px-2 sm:px-2.5 h-9 rounded-md border bg-slate-800/95 hover:bg-slate-700 active:bg-slate-600 border-slate-700/90 text-slate-100 font-mono text-[11px] font-medium shrink-0 touch-manipulation"
              >
                TAB
              </button>

              {/* Sticky CTRL (1-tap = once, double-tap = lock) */}
              <button
                type="button"
                tabIndex={-1}
                title="Ctrl (1回タップ: 次の1文字 / ダブルタップ: 固定)"
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => toggleModifier('ctrl')}
                className={`inline-flex items-center gap-0.5 px-2 sm:px-2.5 h-9 rounded-md border font-mono text-[11px] shrink-0 transition touch-manipulation ${modButtonClass(modifiers.ctrl)}`}
              >
                <span>CTRL</span>
                {modifiers.ctrl === 'lock' && <Lock className="w-2.5 h-2.5" />}
                {modifiers.ctrl === 'once' && <span className="w-1.5 h-1.5 rounded-full bg-indigo-300" />}
              </button>

              {/* Sticky ALT (1-tap = once, double-tap = lock) */}
              <button
                type="button"
                tabIndex={-1}
                title="Alt / Meta (1回タップ: 次の1文字 / ダブルタップ: 固定)"
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => toggleModifier('alt')}
                className={`inline-flex items-center gap-0.5 px-2 sm:px-2.5 h-9 rounded-md border font-mono text-[11px] shrink-0 transition touch-manipulation ${modButtonClass(modifiers.alt)}`}
              >
                <span>ALT</span>
                {modifiers.alt === 'lock' && <Lock className="w-2.5 h-2.5" />}
                {modifiers.alt === 'once' && <span className="w-1.5 h-1.5 rounded-full bg-indigo-300" />}
              </button>

              {/* One-tap Ctrl+C (SIGINT) */}
              <button
                type="button"
                tabIndex={-1}
                title="Ctrl+C (実行中のコマンドを中断)"
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => triggerKeyAction({ id: 'ctrl-c', label: '^C', sequence: '\x03', tone: 'danger' })}
                className="px-2 sm:px-2.5 h-9 rounded-md border bg-rose-500/15 hover:bg-rose-500/25 active:bg-rose-500/35 border-rose-500/40 text-rose-200 font-mono text-xs font-semibold shrink-0 touch-manipulation"
              >
                ^C
              </button>

              {/* Arrow keys inline on sm+ (on mobile they live in Row 2 so they never hide off-screen) */}
              <div className="hidden sm:flex items-center gap-1 shrink-0">
                <div className="w-px h-5 bg-slate-800 shrink-0 mx-0.5" />
                {renderArrowButtons('w-9 h-9')}
              </div>

              {/* Quick high-frequency shell symbols inline on md+ */}
              <div className="hidden md:flex items-center gap-1 shrink-0">
                <div className="w-px h-5 bg-slate-800 shrink-0 mx-0.5" />
                {['|', '/', '-', '~'].map((sym) => (
                  <button
                    key={sym}
                    type="button"
                    tabIndex={-1}
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() => triggerKeyAction({ id: `quick-${sym}`, label: sym, sequence: sym, modifiable: true })}
                    className="inline-flex items-center justify-center w-8 h-9 rounded-md border bg-slate-800/80 hover:bg-slate-700 active:bg-slate-600 border-slate-700/80 text-slate-200 font-mono text-sm shrink-0 touch-manipulation"
                  >
                    {sym}
                  </button>
                ))}
              </div>
            </div>

            {/* Pinned Right-Side Actions — Always visible without horizontal scrolling */}
            <div className="flex items-center gap-1 shrink-0 pl-1 border-l border-slate-800/90">
              <button
                type="button"
                tabIndex={-1}
                title="記号・Ctrlショートカット・Fキーを開く"
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => {
                  vibrateTap();
                  setDrawerTab((cur) => (cur && cur !== 'input' ? null : 'combos'));
                }}
                className={`inline-flex items-center justify-center gap-1 px-2 h-9 rounded-md border text-[11px] font-medium shrink-0 transition touch-manipulation ${
                  drawerTab && drawerTab !== 'input'
                    ? 'bg-indigo-600 text-white border-indigo-500'
                    : 'bg-slate-800/95 hover:bg-slate-700 text-slate-200 border-slate-700/90'
                }`}
              >
                <SlidersHorizontal className="w-3.5 h-3.5" />
                <span className="hidden sm:inline">記号</span>
                {drawerTab && drawerTab !== 'input' ? (
                  <ChevronDown className="w-3 h-3" />
                ) : (
                  <ChevronUp className="w-3 h-3" />
                )}
              </button>

              <button
                type="button"
                tabIndex={-1}
                title="日本語入力・貼り付けバーを開く"
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => toggleDrawer('input')}
                className={`inline-flex items-center justify-center w-9 h-9 rounded-md border text-[11px] shrink-0 transition touch-manipulation ${
                  drawerTab === 'input'
                    ? 'bg-indigo-600 text-white border-indigo-500'
                    : 'bg-slate-800/95 hover:bg-slate-700 text-slate-200 border-slate-700/90'
                }`}
              >
                <ClipboardPaste className="w-3.5 h-3.5" />
              </button>

              <button
                type="button"
                tabIndex={-1}
                title={keyboardActive ? 'ソフトキーボードを閉じる' : 'ソフトキーボードを表示'}
                onPointerDown={handleKeyboardPointerDown}
                onMouseDown={(e) => e.preventDefault()}
                onClick={handleToggleKeyboard}
                className={`inline-flex items-center justify-center w-10 h-9 rounded-md border shrink-0 transition touch-manipulation ${
                  keyboardActive
                    ? 'bg-indigo-600 hover:bg-indigo-500 border-indigo-400 text-white shadow-sm shadow-indigo-500/30'
                    : 'bg-indigo-600/20 hover:bg-indigo-600/35 active:bg-indigo-600/45 border-indigo-500/50 text-indigo-200'
                }`}
              >
                {keyboardActive ? <KeyboardOff className="w-4 h-4" /> : <Keyboard className="w-4 h-4" />}
              </button>
            </div>
          </div>

          {/* Row 2 (Mobile < sm): Arrow Keys + Frequent Shell Symbols + Enter — all accessible without hunting */}
          <div className="flex sm:hidden items-center gap-1 px-1.5 pb-1.5 pt-1 border-t border-slate-800/70">
            <div className="flex items-center gap-1 shrink-0">
              {renderArrowButtons('w-8 h-8')}
            </div>

            <div className="w-px h-4 bg-slate-800 shrink-0 mx-0.5" />

            <div className="flex items-center gap-1 flex-1 min-w-0 overflow-x-auto no-scrollbar">
              {['/', '-', '|', '~', '_', '.', ':', '"'].map((sym) => (
                <button
                  key={sym}
                  type="button"
                  tabIndex={-1}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => triggerKeyAction({ id: `mob-${sym}`, label: sym, sequence: sym, modifiable: true })}
                  className="inline-flex items-center justify-center w-8 h-8 rounded-md border bg-slate-800/80 hover:bg-slate-700 active:bg-slate-600 border-slate-700/80 text-slate-200 font-mono text-sm shrink-0 touch-manipulation"
                >
                  {sym}
                </button>
              ))}
            </div>

            <button
              type="button"
              tabIndex={-1}
              title="Enter"
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => triggerKeyAction({ id: 'enter', label: 'Enter', sequence: '\r' })}
              className="inline-flex items-center justify-center w-10 h-8 rounded-md border bg-indigo-600/25 hover:bg-indigo-600/35 active:bg-indigo-600/45 border-indigo-500/45 text-indigo-100 shrink-0 touch-manipulation"
            >
              <CornerDownLeft className="w-4 h-4" />
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
