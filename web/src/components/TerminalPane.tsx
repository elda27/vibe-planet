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

export type TerminalStatus = 'connecting' | 'connected' | 'reconnecting' | 'detached' | 'closed' | 'error';

interface Props {
  workspaceId?: string;
  agentId?: string;
  workDir?: string;
  terminalId?: string;
  persist?: boolean;
  syncGeneration?: number;
  title?: string;
  subtitle?: string;
  active?: boolean;
  hideHeader?: boolean;
  softKeyboardOpen?: boolean;
  headerExtra?: ReactNode;
  onStatusChange?: (status: TerminalStatus) => void;
  onTerminalIdChange?: (terminalId: string) => void;
  className?: string;
}

const RECONNECT_DELAYS_MS = [1000, 2000, 3000, 5000, 8000, 10000];

function decodeBase64ToBytes(b64: string): Uint8Array {
  const bin = atob(b64);
  const bytes = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) {
    bytes[i] = bin.charCodeAt(i);
  }
  return bytes;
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
  terminalId,
  persist = true,
  syncGeneration = 0,
  title,
  subtitle,
  active = true,
  hideHeader = false,
  softKeyboardOpen = false,
  headerExtra,
  onStatusChange,
  onTerminalIdChange,
  className = '',
}: Props) {
  const hostRef = useRef<HTMLDivElement | null>(null);
  const termRef = useRef<Terminal | null>(null);
  const fitRef = useRef<FitAddon | null>(null);
  const wsRef = useRef<WebSocket | null>(null);
  const onStatusChangeRef = useRef(onStatusChange);
  onStatusChangeRef.current = onStatusChange;
  const onTerminalIdChangeRef = useRef(onTerminalIdChange);
  onTerminalIdChangeRef.current = onTerminalIdChange;
  const titleRef = useRef(title);
  titleRef.current = title;

  const terminalIdRef = useRef<string>(terminalId || '');
  const lastSeqRef = useRef<number>(0);
  const processExitedRef = useRef<boolean>(false);
  const takenOverRef = useRef<boolean>(false);
  const nonRetryableRef = useRef<boolean>(false);
  const reconnectAttemptRef = useRef<number>(0);
  const reconnectTimerRef = useRef<number | null>(null);
  const hasConnectedOnceRef = useRef<boolean>(false);
  const connectFnRef = useRef<((opts?: { fresh?: boolean; manual?: boolean }) => void) | null>(null);

  const [status, setStatus] = useState<TerminalStatus>('connecting');
  const statusRef = useRef<TerminalStatus>(status);
  statusRef.current = status;
  const [errMsg, setErrMsg] = useState('');
  const [reconnectAttempt, setReconnectAttempt] = useState(0);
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
    statusRef.current = next;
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
    (cols: number, rows: number, targetTermId?: string, afterSeq?: number) => {
      const qs = new URLSearchParams();
      if (cols >= 20) qs.set('cols', String(cols));
      if (rows >= 5) qs.set('rows', String(rows));
      if (persist) qs.set('persist', '1');
      if (targetTermId) {
        qs.set('terminal_id', targetTermId);
        if (afterSeq && afterSeq > 0) {
          qs.set('after_seq', String(afterSeq));
        }
      } else if (titleRef.current) {
        qs.set('label', titleRef.current);
      }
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
    [workspaceId, agentId, workDir, persist]
  );

  useEffect(() => {
    const el = hostRef.current;
    if (!el || (!workspaceId && !agentId)) return;

    let disposed = false;
    terminalIdRef.current = terminalId || '';
    lastSeqRef.current = 0;
    processExitedRef.current = false;
    takenOverRef.current = false;
    nonRetryableRef.current = false;
    reconnectAttemptRef.current = 0;
    hasConnectedOnceRef.current = false;
    setReconnectAttempt(0);

    const clearReconnectTimer = () => {
      if (reconnectTimerRef.current !== null) {
        window.clearTimeout(reconnectTimerRef.current);
        reconnectTimerRef.current = null;
      }
    };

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

    const sendResize = () => {
      try {
        fit.fit();
        if (term.cols > 0 && term.rows > 0) {
          setDims((prev) =>
            prev.cols === term.cols && prev.rows === term.rows ? prev : { cols: term.cols, rows: term.rows }
          );
          const curWs = wsRef.current;
          if (curWs && curWs.readyState === WebSocket.OPEN) {
            curWs.send(JSON.stringify({ type: 'resize', cols: term.cols, rows: term.rows }));
          }
        }
      } catch {
        // ignore layout race
      }
    };

    const initialFitTimer = window.setTimeout(sendResize, 60);

    const scheduleAutoReconnect = () => {
      if (disposed || !persist) return;
      if (processExitedRef.current || takenOverRef.current || nonRetryableRef.current) return;
      if (!terminalIdRef.current) return;
      if (reconnectTimerRef.current !== null) return;

      const attempt = reconnectAttemptRef.current;
      const delay = RECONNECT_DELAYS_MS[Math.min(attempt, RECONNECT_DELAYS_MS.length - 1)];
      reconnectAttemptRef.current = attempt + 1;
      setReconnectAttempt(attempt + 1);
      updateStatus('reconnecting');

      reconnectTimerRef.current = window.setTimeout(() => {
        reconnectTimerRef.current = null;
        if (!disposed) {
          connectSocket({ manual: false });
        }
      }, delay);
    };

    const connectSocket = (opts?: { fresh?: boolean; manual?: boolean }) => {
      if (disposed) return;
      clearReconnectTimer();

      if (opts?.fresh) {
        terminalIdRef.current = '';
        lastSeqRef.current = 0;
        processExitedRef.current = false;
        takenOverRef.current = false;
        nonRetryableRef.current = false;
        reconnectAttemptRef.current = 0;
        hasConnectedOnceRef.current = false;
        setReconnectAttempt(0);
        onTerminalIdChangeRef.current?.('');
        term.reset();
      } else if (opts?.manual) {
        takenOverRef.current = false;
        nonRetryableRef.current = false;
        reconnectAttemptRef.current = 0;
        setReconnectAttempt(0);
      }

      const prevWs = wsRef.current;
      if (prevWs) {
        wsRef.current = null;
        try {
          prevWs.close();
        } catch {
          // ignore
        }
      }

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

      const attachingId = terminalIdRef.current || undefined;
      const wsUrl = buildWsUrl(initialCols, initialRows, attachingId, lastSeqRef.current);
      if (!wsUrl) return;

      updateStatus(attachingId && hasConnectedOnceRef.current ? 'reconnecting' : 'connecting');
      setErrMsg('');

      const ws = new WebSocket(wsUrl);
      wsRef.current = ws;

      ws.onopen = () => {
        if (disposed || wsRef.current !== ws) return;
        reconnectAttemptRef.current = 0;
        setReconnectAttempt(0);
        if (!persist) {
          hasConnectedOnceRef.current = true;
          updateStatus('connected');
          sendResize();
        }
      };

      ws.onmessage = (ev) => {
        if (disposed || wsRef.current !== ws) return;
        try {
          const msg = JSON.parse(ev.data);
          if (msg.type === 'ready') {
            const wasReconnect = hasConnectedOnceRef.current;
            hasConnectedOnceRef.current = true;
            reconnectAttemptRef.current = 0;
            setReconnectAttempt(0);
            processExitedRef.current = false;
            takenOverRef.current = false;
            nonRetryableRef.current = false;

            if (msg.terminal_id && msg.terminal_id !== terminalIdRef.current) {
              terminalIdRef.current = msg.terminal_id;
              onTerminalIdChangeRef.current?.(msg.terminal_id);
            }
            if (msg.reattached) {
              if (msg.truncated && lastSeqRef.current > 0) {
                term.reset();
              }
              if (msg.replay_b64) {
                term.write(decodeBase64ToBytes(msg.replay_b64));
              }
              if (typeof msg.seq === 'number' && msg.seq > lastSeqRef.current) {
                lastSeqRef.current = msg.seq;
              }
              if (wasReconnect) {
                showToast('シェルに再接続しました');
              }
            } else if (typeof msg.seq === 'number' && msg.seq > lastSeqRef.current) {
              lastSeqRef.current = msg.seq;
            }
            updateStatus('connected');
            sendResize();
            return;
          }

          if (msg.type === 'detached') {
            takenOverRef.current = true;
            clearReconnectTimer();
            updateStatus('detached');
            setErrMsg(
              msg.reason === 'attached_elsewhere'
                ? '別のタブまたはデバイスがこの端末に接続しました'
                : '端末接続が一時切断されました'
            );
            return;
          }

          if (msg.error) {
            if (msg.code === 'session_not_found' || msg.code === 'target_mismatch') {
              nonRetryableRef.current = true;
              terminalIdRef.current = '';
              lastSeqRef.current = 0;
              onTerminalIdChangeRef.current?.('');
              updateStatus('closed');
              setErrMsg('前回のシェルセッションは終了しています');
              term.writeln('\r\n\x1b[33m[previous terminal session has ended]\x1b[0m');
              return;
            }
            nonRetryableRef.current = true;
            updateStatus('error');
            setErrMsg(msg.error);
            term.writeln(`\r\n\x1b[31m[terminal error] ${msg.error}\x1b[0m`);
            return;
          }

          if (msg.data_b64) {
            if (typeof msg.seq === 'number' && msg.seq > 0) {
              if (msg.seq <= lastSeqRef.current) {
                return;
              }
              lastSeqRef.current = msg.seq;
            }
            term.write(decodeBase64ToBytes(msg.data_b64));
          }

          if (msg.closed) {
            processExitedRef.current = true;
            clearReconnectTimer();
            terminalIdRef.current = '';
            lastSeqRef.current = 0;
            onTerminalIdChangeRef.current?.('');
            updateStatus('closed');
            if (msg.reason === 'idle_timeout') {
              setErrMsg('無操作タイムアウトにより終了しました');
              term.writeln('\r\n\x1b[33m[session closed due to idle timeout]\x1b[0m');
            } else if (msg.reason === 'user_closed') {
              term.writeln('\r\n\x1b[33m[session closed]\x1b[0m');
            } else {
              term.writeln(`\r\n\x1b[33m[process exited with code ${msg.exit_code ?? 0}]\x1b[0m`);
            }
          }
        } catch {
          // ignore malformed frame
        }
      };

      ws.onerror = () => {
        if (disposed || wsRef.current !== ws) return;
        if (persist && terminalIdRef.current && !processExitedRef.current && !takenOverRef.current && !nonRetryableRef.current) {
          setErrMsg('接続が中断されました。再接続を試みています...');
          return;
        }
        updateStatus('error');
        setErrMsg('WebSocket connection error');
      };

      ws.onclose = () => {
        if (disposed || wsRef.current !== ws) return;
        wsRef.current = null;
        if (processExitedRef.current || takenOverRef.current || nonRetryableRef.current) {
          return;
        }
        if (persist && terminalIdRef.current) {
          scheduleAutoReconnect();
          return;
        }
        setStatus((prev) => {
          const next = prev === 'error' ? prev : 'closed';
          statusRef.current = next;
          onStatusChangeRef.current?.(next);
          return next;
        });
      };
    };

    connectFnRef.current = connectSocket;
    const initialConnectTimer = window.setTimeout(() => {
      if (!disposed) {
        connectSocket({ manual: false });
      }
    }, 0);

    const dataSub = term.onData((data) => {
      const curWs = wsRef.current;
      if (!curWs || curWs.readyState !== WebSocket.OPEN) return;
      const mods = modifiersRef.current;
      const { sequence, consumed } = applyTerminalModifiers(data, mods.ctrl !== 'off', mods.alt !== 'off');
      curWs.send(JSON.stringify({ type: 'input', data: sequence }));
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

    const tryImmediateResume = () => {
      if (disposed || !persist) return;
      if (processExitedRef.current || takenOverRef.current || nonRetryableRef.current) return;
      if (!terminalIdRef.current) return;
      const curWs = wsRef.current;
      if (!curWs || curWs.readyState === WebSocket.CLOSED || curWs.readyState === WebSocket.CLOSING) {
        connectSocket({ manual: true });
      }
    };

    const onOnline = () => tryImmediateResume();
    const onVisibilityChange = () => {
      if (document.visibilityState === 'visible') {
        tryImmediateResume();
      }
    };
    window.addEventListener('online', onOnline);
    document.addEventListener('visibilitychange', onVisibilityChange);

    return () => {
      disposed = true;
      connectFnRef.current = null;
      clearReconnectTimer();
      window.clearTimeout(initialConnectTimer);
      window.clearTimeout(initialFitTimer);
      window.removeEventListener('online', onOnline);
      document.removeEventListener('visibilitychange', onVisibilityChange);
      window.visualViewport?.removeEventListener('resize', onViewportResize);
      helperTextarea?.removeEventListener('focus', onTermFocus);
      helperTextarea?.removeEventListener('blur', onTermBlur);
      ro.disconnect();
      dataSub.dispose();
      setTermFocused(false);
      const activeWs = wsRef.current;
      wsRef.current = null;
      termRef.current = null;
      fitRef.current = null;
      if (activeWs) {
        try {
          activeWs.close();
        } catch {
          // ignore
        }
      }
      term.dispose();
    };
    // fontSize is handled dynamically in a separate effect so changing font size doesn't drop the shell.
    // terminalId is only consumed as the initial session to attach to; runtime updates come from ready frames.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [workspaceId, agentId, workDir, persist, buildWsUrl, updateStatus, showToast]);

  // Kick immediate reconnect when global WS / network recovers
  useEffect(() => {
    if (!syncGeneration || !persist) return;
    if (processExitedRef.current || takenOverRef.current || nonRetryableRef.current) return;
    if (!terminalIdRef.current) return;
    const curWs = wsRef.current;
    if (!curWs || curWs.readyState === WebSocket.CLOSED || curWs.readyState === WebSocket.CLOSING) {
      connectFnRef.current?.({ manual: true });
    }
  }, [syncGeneration, persist]);

  const handleManualReconnect = useCallback(() => {
    vibrateTap();
    if (terminalIdRef.current && !processExitedRef.current) {
      connectFnRef.current?.({ manual: true });
    } else {
      connectFnRef.current?.({ fresh: true, manual: true });
    }
  }, []);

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
                  : status === 'connecting' || status === 'reconnecting'
                    ? 'bg-amber-400 animate-pulse'
                    : status === 'detached'
                      ? 'bg-sky-400'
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
              onClick={handleManualReconnect}
              className={`inline-flex items-center gap-1 px-2 py-1 rounded-md text-[11px] transition ${
                status === 'reconnecting' || status === 'detached' || status === 'closed' || status === 'error'
                  ? 'bg-indigo-600 hover:bg-indigo-500 text-white font-medium'
                  : 'bg-slate-800 hover:bg-slate-700 text-slate-200'
              }`}
              title={
                status === 'closed' || status === 'error'
                  ? '新しいシェルを開始'
                  : '実行中のシェルに再接続'
              }
            >
              <RotateCw className={`w-3 h-3 ${status === 'reconnecting' ? 'animate-spin' : ''}`} />
              <span className="hidden sm:inline">
                {status === 'closed' || status === 'error' ? 'New Shell' : 'Reconnect'}
              </span>
            </button>
          </div>
        </div>
      )}

      {/* Main xterm.js viewport */}
      <div className="relative flex-1 min-h-0 overflow-hidden bg-[#090d16]">
        <div ref={hostRef} className="w-full h-full" />

        {/* Reconnect / Detached / Closed overlay banner */}
        {(status === 'reconnecting' || status === 'detached' || status === 'closed') && (
          <div
            data-testid="terminal-reconnect-banner"
            className={`absolute top-2 left-1/2 -translate-x-1/2 z-20 flex items-center gap-2.5 px-3 py-1.5 rounded-xl border shadow-xl backdrop-blur-md text-xs max-w-[92%] ${
              status === 'reconnecting'
                ? 'bg-amber-950/90 border-amber-500/50 text-amber-100'
                : status === 'detached'
                  ? 'bg-sky-950/90 border-sky-500/50 text-sky-100'
                  : 'bg-slate-900/95 border-slate-700 text-slate-200'
            }`}
          >
            <span className="truncate">
              {status === 'reconnecting'
                ? `接続が切れました — 自動再接続中${reconnectAttempt > 0 ? ` (${reconnectAttempt})` : ''}...`
                : status === 'detached'
                  ? '別のタブまたはデバイスでこの端末に接続中です'
                  : errMsg || 'シェルセッションが終了しました'}
            </span>
            <button
              type="button"
              tabIndex={-1}
              onMouseDown={(e) => e.preventDefault()}
              onClick={handleManualReconnect}
              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-[11px] font-medium shrink-0 transition"
            >
              <RotateCw className={`w-3 h-3 ${status === 'reconnecting' ? 'animate-spin' : ''}`} />
              {status === 'closed' ? '新しいシェルを開く' : status === 'detached' ? 'ここで再接続' : '今すぐ再接続'}
            </button>
          </div>
        )}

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
