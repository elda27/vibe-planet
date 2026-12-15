export type ModifierState = 'off' | 'once' | 'lock';

export interface ActiveModifiers {
  ctrl: ModifierState;
  alt: ModifierState;
}

export interface KeyAction {
  id: string;
  label: string;
  title?: string;
  sequence: string;
  /** Supports press-and-hold auto-repeat (arrows, paging, delete, etc.) */
  repeatable?: boolean;
  /** Respect active sticky Ctrl/Alt modifiers when pressed */
  modifiable?: boolean;
  /** Visual accent */
  tone?: 'default' | 'danger' | 'accent';
}

export const CTRL_COMBO_KEYS: KeyAction[] = [
  { id: 'ctrl-c', label: '^C', title: 'Ctrl+C (中断 / SIGINT)', sequence: '\x03', tone: 'danger' },
  { id: 'ctrl-d', label: '^D', title: 'Ctrl+D (EOF / 終了)', sequence: '\x04' },
  { id: 'ctrl-z', label: '^Z', title: 'Ctrl+Z (一時停止 / SIGTSTP)', sequence: '\x1a' },
  { id: 'ctrl-l', label: '^L', title: 'Ctrl+L (画面クリア)', sequence: '\x0c' },
  { id: 'ctrl-a', label: '^A', title: 'Ctrl+A (行頭へ移動)', sequence: '\x01' },
  { id: 'ctrl-e', label: '^E', title: 'Ctrl+E (行末へ移動)', sequence: '\x05' },
  { id: 'ctrl-r', label: '^R', title: 'Ctrl+R (コマンド履歴検索)', sequence: '\x12' },
  { id: 'ctrl-w', label: '^W', title: 'Ctrl+W (前の単語を削除)', sequence: '\x17' },
  { id: 'ctrl-u', label: '^U', title: 'Ctrl+U (行頭まで削除)', sequence: '\x15' },
  { id: 'ctrl-k', label: '^K', title: 'Ctrl+K (行末まで削除)', sequence: '\x0b' },
  { id: 'ctrl-b', label: '^B', title: 'Ctrl+B (tmux プレフィックス)', sequence: '\x02' },
  { id: 'ctrl-p', label: '^P', title: 'Ctrl+P (前の履歴)', sequence: '\x10', repeatable: true },
  { id: 'ctrl-n', label: '^N', title: 'Ctrl+N (次の履歴)', sequence: '\x0e', repeatable: true },
  { id: 'ctrl-x', label: '^X', title: 'Ctrl+X (nano 終了など)', sequence: '\x18' },
  { id: 'ctrl-o', label: '^O', title: 'Ctrl+O (nano 保存など)', sequence: '\x0f' },
  { id: 'ctrl-bslash', label: '^\\', title: 'Ctrl+\\ (強制終了 / SIGQUIT)', sequence: '\x1c' },
  { id: 'ctrl-rbracket', label: '^]', title: 'Ctrl+] (エスケープ)', sequence: '\x1d' },
];

export const SYMBOL_KEYS: KeyAction[] = [
  '|',
  '/',
  '\\',
  '-',
  '_',
  '~',
  '`',
  "'",
  '"',
  '$',
  '&',
  ';',
  ':',
  '>',
  '<',
  '=',
  '*',
  '?',
  '#',
  '{',
  '}',
  '[',
  ']',
  '(',
  ')',
  '!',
  '@',
  '%',
  '^',
  '+',
].map((ch) => ({
  id: `sym-${ch.charCodeAt(0)}`,
  label: ch,
  title: ch,
  sequence: ch,
  modifiable: true,
}));

export const NAV_KEYS: KeyAction[] = [
  { id: 'home', label: 'Home', title: 'Home', sequence: '\x1b[H', modifiable: true },
  { id: 'end', label: 'End', title: 'End', sequence: '\x1b[F', modifiable: true },
  { id: 'pgup', label: 'PgUp', title: 'Page Up', sequence: '\x1b[5~', repeatable: true, modifiable: true },
  { id: 'pgdn', label: 'PgDn', title: 'Page Down', sequence: '\x1b[6~', repeatable: true, modifiable: true },
  { id: 'stab', label: 'S-Tab', title: 'Shift+Tab', sequence: '\x1b[Z' },
  { id: 'ins', label: 'Ins', title: 'Insert', sequence: '\x1b[2~', modifiable: true },
  { id: 'del', label: 'Del', title: 'Delete', sequence: '\x1b[3~', repeatable: true, modifiable: true },
  { id: 'bksp', label: 'Bksp', title: 'Backspace', sequence: '\x7f', repeatable: true, modifiable: true },
  { id: 'enter', label: 'Enter', title: 'Enter / Return', sequence: '\r', tone: 'accent' },
];

export const FN_KEYS: KeyAction[] = [
  { id: 'f1', label: 'F1', sequence: '\x1bOP' },
  { id: 'f2', label: 'F2', sequence: '\x1bOQ' },
  { id: 'f3', label: 'F3', sequence: '\x1bOR' },
  { id: 'f4', label: 'F4', sequence: '\x1bOS' },
  { id: 'f5', label: 'F5', sequence: '\x1b[15~' },
  { id: 'f6', label: 'F6', sequence: '\x1b[17~' },
  { id: 'f7', label: 'F7', sequence: '\x1b[18~' },
  { id: 'f8', label: 'F8', sequence: '\x1b[19~' },
  { id: 'f9', label: 'F9', sequence: '\x1b[20~' },
  { id: 'f10', label: 'F10', sequence: '\x1b[21~' },
  { id: 'f11', label: 'F11', sequence: '\x1b[23~' },
  { id: 'f12', label: 'F12', sequence: '\x1b[24~' },
];

function ctrlCharFor(ch: string): string | null {
  if (ch.length !== 1) return null;
  const code = ch.charCodeAt(0);
  if ((code >= 65 && code <= 90) || (code >= 97 && code <= 122)) {
    // A-Z / a-z -> 0x01..0x1a
    return String.fromCharCode(code & 0x1f);
  }
  switch (ch) {
    case '@':
    case ' ':
    case '2':
      return '\x00';
    case '[':
    case '3':
      return '\x1b';
    case '\\':
    case '4':
      return '\x1c';
    case ']':
    case '5':
      return '\x1d';
    case '^':
    case '6':
      return '\x1e';
    case '_':
    case '-':
    case '/':
    case '7':
      return '\x1f';
    case '?':
    case '8':
      return '\x7f';
    case '\x7f':
      return '\x08';
    default:
      return null;
  }
}

/**
 * Applies virtual sticky Ctrl / Alt modifiers to a raw terminal input sequence
 * emitted either by xterm.js (software/hardware keyboard) or by the mobile extra-keys bar.
 */
export function applyTerminalModifiers(
  data: string,
  ctrlActive: boolean,
  altActive: boolean
): { sequence: string; consumed: boolean } {
  if (!ctrlActive && !altActive) {
    return { sequence: data, consumed: false };
  }
  if (!data) {
    return { sequence: data, consumed: false };
  }

  // Xterm CSI modifier parameter: 1 + (Alt ? 2 : 0) + (Ctrl ? 4 : 0)
  const modParam = 1 + (altActive ? 2 : 0) + (ctrlActive ? 4 : 0);

  // Cursor & Home/End sequences (\x1b[A or \x1bOA)
  const arrowMatch = data.match(/^\x1b(?:\[|O)([ABCDHF])$/);
  if (arrowMatch) {
    return { sequence: `\x1b[1;${modParam}${arrowMatch[1]}`, consumed: true };
  }

  // Tilde keys (Insert/Delete/PageUp/PageDown: \x1b[2~, \x1b[3~, \x1b[5~, \x1b[6~)
  const tildeMatch = data.match(/^\x1b\[(\d+)~$/);
  if (tildeMatch) {
    return { sequence: `\x1b[${tildeMatch[1]};${modParam}~`, consumed: true };
  }

  // Single character (most common case when using mobile keyboard + sticky Ctrl/Alt)
  if (data.length === 1) {
    let out = data;
    let applied = false;

    if (ctrlActive) {
      const ctrlSeq = ctrlCharFor(out);
      if (ctrlSeq !== null) {
        out = ctrlSeq;
        applied = true;
      }
    }

    if (altActive) {
      out = '\x1b' + out;
      applied = true;
    }

    return { sequence: out, consumed: applied };
  }

  // For multi-char paste/IME input, don't corrupt the string, just pass through
  return { sequence: data, consumed: false };
}
