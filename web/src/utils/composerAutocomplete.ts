import { AutocompleteTrigger, FileEntry, ProviderCommand } from '../api/client';
import { normalizeModelProvider } from '../components/ModelSelect';

export interface ActiveAutocompleteToken {
  trigger: AutocompleteTrigger;
  query: string;
  start: number;
  end: number;
}

export interface ComposerSuggestionItem {
  id: string;
  trigger: AutocompleteTrigger;
  name: string;
  label: string;
  description?: string;
  argumentHint?: string;
  kind: 'command' | 'skill' | 'prompt' | 'agent' | 'workflow' | 'file' | 'dir';
  scope?: string;
  insertText: string;
  appendSpace: boolean;
}

export function getTriggersForProvider(provider?: string): AutocompleteTrigger[] {
  const norm = normalizeModelProvider(provider);
  if (!norm || norm === 'shell') return [];
  if (norm === 'codex') return ['/', '$', '@'];
  return ['/', '@'];
}

export function getFallbackCommandsForProvider(provider?: string): ProviderCommand[] {
  switch (normalizeModelProvider(provider)) {
    case 'agy':
      return [
        { trigger: '/', name: 'plan', description: 'Plan carefully before executing a task', argument_hint: '[task]', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'grill-me', description: 'Interview me to align on a plan', argument_hint: '[topic]', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'compact', description: 'Compact the conversation to free up context', argument_hint: '[instructions]', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'goal', description: 'Run until the specified goal is completely finished', argument_hint: '<goal>', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'boost', description: 'Invoke the Boost multi-agent orchestrator', argument_hint: '<task>', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'teamwork', description: 'Invoke a team of agents for large projects', argument_hint: '<task>', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'swarm', description: 'Run parallel agents collaborating via shared board', argument_hint: '<task>', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'browser', description: 'Invoke a browser agent for web tasks', argument_hint: '<task>', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'schedule', description: 'Run an instruction on a recurring schedule or timer', argument_hint: '<schedule> <prompt>', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'learn', description: 'Capture reusable skills or rules from this session', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'usage', description: 'Show session token usage and account quota', kind: 'command', scope: 'builtin' },
      ];
    case 'claude':
      return [
        { trigger: '/', name: 'compact', description: 'Free up context by summarizing the conversation', argument_hint: '[instructions]', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'clear', description: 'Start a new session with empty context', argument_hint: '[name]', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'context', description: 'Show current context usage', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'usage', description: 'Show session cost and plan usage', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'code-review', description: 'Review current diff, PR, branch, or path for bugs', argument_hint: '[target]', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'security-review', description: 'Complete a security review of pending changes', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'simplify', description: 'Review changed code for reuse, clarity, and efficiency', argument_hint: '[target]', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'verify', description: 'Verify that a code change works end-to-end', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'debug', description: 'Enable debug logging and diagnose issues', argument_hint: '[issue]', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'init', description: 'Initialize CLAUDE.md with codebase documentation', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'batch', description: 'Plan and execute a large-scale change in parallel', argument_hint: '<instruction>', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'loop', description: 'Run a prompt or slash command on a recurring interval', argument_hint: '[interval] [prompt]', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'doctor', description: 'Health-check Claude Code setup', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'mcp', description: 'Manage MCP servers', argument_hint: '[reconnect|enable|disable]', kind: 'command', scope: 'builtin' },
        { trigger: '@', name: 'Explore', description: 'Fast read-only search agent for locating code', kind: 'agent', scope: 'builtin' },
        { trigger: '@', name: 'Plan', description: 'Software architect agent for implementation plans', kind: 'agent', scope: 'builtin' },
        { trigger: '@', name: 'general-purpose', description: 'General-purpose research and multi-step agent', kind: 'agent', scope: 'builtin' },
      ];
    case 'codex':
      return [
        { trigger: '/', name: 'review', description: 'Run Codex code review on uncommitted changes, base branch, commit, or custom target', argument_hint: '[uncommitted | base <branch> | commit <sha> | <instructions>]', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'compact', description: 'Compact the current thread context', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'plan', description: 'Create a structured plan before editing code', argument_hint: '[task]', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'init', description: 'Generate AGENTS.md for this repository', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'diff', description: 'Inspect current git diff and summarize changes', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'status', description: 'Show current repository and session status', kind: 'command', scope: 'builtin' },
      ];
    case 'opencode':
      return [
        { trigger: '/', name: 'init', description: 'Initialize project instructions (AGENTS.md)', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'compact', description: 'Compact conversation context', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'review', description: 'Review recent code changes', argument_hint: '[target]', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'plan', description: 'Plan changes before implementation', argument_hint: '[task]', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'undo', description: 'Undo the last change', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'redo', description: 'Redo a previously undone change', kind: 'command', scope: 'builtin' },
      ];
    case 'copilot':
      return [
        { trigger: '/', name: 'plan', description: 'Create an implementation plan before editing code', argument_hint: '[task]', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'compact', description: 'Compact conversation history to free up context', argument_hint: '[instructions]', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'clear', description: 'Start a new session with empty context', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'context', description: 'Show current context window and token usage', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'review', description: 'Review changes in the workspace', argument_hint: '[target]', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'diff', description: 'Inspect current git diff and summarize changes', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'usage', description: 'Show session usage and premium request metrics', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'model', description: 'Select or switch the active model', argument_hint: '[model]', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'mcp', description: 'Inspect or manage configured MCP servers', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'init', description: 'Generate copilot-instructions.md for this repository', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'skills', description: 'List available skills in this workspace', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'agents', description: 'List available custom agents', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'explain', description: 'Explain selected code or logic', argument_hint: '[target]', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'fix', description: 'Diagnose and fix an issue', argument_hint: '[issue]', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'tests', description: 'Generate or update tests', argument_hint: '[target]', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'help', description: 'Show available Copilot CLI commands', kind: 'command', scope: 'builtin' },
      ];
    case 'gemini':
      return [
        { trigger: '/', name: 'compress', description: 'Compress conversation history to save context', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'clear', description: 'Clear the current conversation context', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'memory', description: 'Show or refresh GEMINI.md memory files', argument_hint: '[show|refresh]', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'tools', description: 'List available tools', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'mcp', description: 'Inspect configured MCP servers', kind: 'command', scope: 'builtin' },
        { trigger: '/', name: 'stats', description: 'Show session token and tool statistics', kind: 'command', scope: 'builtin' },
      ];
    default:
      return [];
  }
}

function isBoundaryBeforeTrigger(char: string | undefined): boolean {
  if (char === undefined) return true;
  return /[\s(\[{「『（,]/.test(char);
}

/**
 * Detects whether the cursor is currently inside an active `/`, `$`, or `@` autocomplete token.
 */
export function detectActiveAutocompleteToken(
  text: string,
  cursorPos: number,
  allowedTriggers: AutocompleteTrigger[]
): ActiveAutocompleteToken | null {
  if (allowedTriggers.length === 0) return null;
  const safeCursor = Math.max(0, Math.min(cursorPos, text.length));
  const before = text.slice(0, safeCursor);

  // 1. Leading slash command: `/` at the start of the entire prompt (allowing leading whitespace)
  if (allowedTriggers.includes('/')) {
    const slashMatch = before.match(/^(\s*)\/([^\s]*)$/);
    if (slashMatch) {
      const query = slashMatch[2];
      // Dismiss if the query contains another `/` (e.g. Unix path like `/home/dev/file`)
      if (!query.includes('/')) {
        const start = slashMatch[1].length;
        return { trigger: '/', query, start, end: safeCursor };
      }
      return null;
    }
  }

  // 2. Inline `$` skill or `@` mention anywhere after start or boundary whitespace/bracket
  let tokenStart = safeCursor;
  while (tokenStart > 0 && !/\s/.test(before[tokenStart - 1])) {
    tokenStart -= 1;
  }
  const word = before.slice(tokenStart);
  if (!word) return null;

  // Allow opening punctuation like `(`, `[`, `「` right before trigger
  let trigOffset = 0;
  while (trigOffset < word.length && /[(\[{「『（,]/.test(word[trigOffset])) {
    trigOffset += 1;
  }
  const ch = word[trigOffset];
  if ((ch === '@' || ch === '$') && allowedTriggers.includes(ch)) {
    const start = tokenStart + trigOffset;
    const prevChar = start > 0 ? before[start - 1] : undefined;
    if (!isBoundaryBeforeTrigger(prevChar)) return null;
    const query = word.slice(trigOffset + 1);
    if (ch === '$' && /[\/\\]/.test(query)) return null;
    return { trigger: ch, query, start, end: safeCursor };
  }

  return null;
}

function scoreMatch(name: string, description: string | undefined, queryLower: string): number {
  if (!queryLower) return 100;
  const n = name.toLowerCase();
  if (n === queryLower) return 1000;
  if (n.startsWith(queryLower)) return 900 - n.length;
  // Match after `-`, `_`, `:`, `/`
  const segments = n.split(/[-_:/]+/);
  if (segments.some((s) => s.startsWith(queryLower))) return 800 - n.length;
  if (n.includes(queryLower)) return 700 - n.length;
  // Ordered subsequence fuzzy match (only when query >= 2 chars to avoid noise)
  if (queryLower.length >= 2) {
    let qi = 0;
    for (let i = 0; i < n.length && qi < queryLower.length; i++) {
      if (n[i] === queryLower[qi]) qi++;
    }
    if (qi === queryLower.length) return 550 - n.length;
  }
  // Description fallback only for longer explicit keyword searches (>= 4 chars)
  if (queryLower.length >= 4 && description && description.toLowerCase().includes(queryLower)) {
    return 400;
  }
  return -1;
}

function formatMentionInsert(path: string, isDir: boolean): string {
  const needsQuote = /\s/.test(path);
  if (isDir) {
    return needsQuote ? `@"${path}/"` : `@${path}/`;
  }
  return needsQuote ? `@"${path}"` : `@${path}`;
}

export function buildCommandSuggestions(
  commands: ProviderCommand[],
  trigger: AutocompleteTrigger,
  query: string
): ComposerSuggestionItem[] {
  const q = query.trim().toLowerCase();
  const scored: Array<{ item: ComposerSuggestionItem; score: number; idx: number }> = [];

  commands.forEach((cmd, idx) => {
    if (cmd.trigger !== trigger) return;
    const score = scoreMatch(cmd.name, cmd.description, q);
    if (score < 0) return;
    const insertText = cmd.insert_text?.trim() || `${trigger}${cmd.name}`;
    const kind =
      cmd.kind === 'skill' ||
      cmd.kind === 'prompt' ||
      cmd.kind === 'agent' ||
      cmd.kind === 'workflow'
        ? cmd.kind
        : 'command';
    scored.push({
      item: {
        id: `${trigger}:${cmd.name}`,
        trigger,
        name: cmd.name,
        label: `${trigger}${cmd.name}`,
        description: cmd.description,
        argumentHint: cmd.argument_hint,
        kind,
        scope: cmd.scope,
        insertText,
        appendSpace: true,
      },
      score,
      idx,
    });
  });

  scored.sort((a, b) => {
    if (a.score !== b.score) return b.score - a.score;
    return a.idx - b.idx;
  });

  return scored.slice(0, 30).map((s) => s.item);
}

export function buildFileMentionSuggestions(files: FileEntry[], query = ''): ComposerSuggestionItem[] {
  const q = query.trim().replace(/^\.\//, '').toLowerCase();
  const scored: Array<{ item: ComposerSuggestionItem; score: number; idx: number }> = [];

  files.forEach((f, idx) => {
    const pathLower = f.path.toLowerCase();
    const nameLower = f.name.toLowerCase();
    let score = 100;
    if (q) {
      if (nameLower === q || pathLower === q) {
        score = 1000;
      } else if (nameLower.startsWith(q)) {
        score = 900 - f.path.length;
      } else if (pathLower.startsWith(q)) {
        score = 800 - f.path.length;
      } else if (nameLower.includes(q)) {
        score = 700 - f.path.length;
      } else if (pathLower.includes(q)) {
        score = 600 - f.path.length;
      } else {
        let qi = 0;
        for (let i = 0; i < pathLower.length && qi < q.length; i++) {
          if (pathLower[i] === q[qi]) qi++;
        }
        if (qi === q.length) {
          score = 400 - f.path.length;
        } else {
          return;
        }
      }
    }
    scored.push({
      item: {
        id: `@file:${f.path}`,
        trigger: '@',
        name: f.path,
        label: f.is_dir ? `${f.path}/` : f.path,
        description: f.is_dir ? 'ディレクトリ' : undefined,
        kind: f.is_dir ? 'dir' : 'file',
        insertText: formatMentionInsert(f.path, f.is_dir),
        appendSpace: !f.is_dir,
      },
      score,
      idx,
    });
  });

  scored.sort((a, b) => {
    if (a.score !== b.score) return b.score - a.score;
    return a.idx - b.idx;
  });

  return scored.map((s) => s.item);
}

export function applyAutocompleteSelection(
  text: string,
  token: ActiveAutocompleteToken,
  item: ComposerSuggestionItem
): { nextText: string; nextCursor: number } {
  const before = text.slice(0, token.start);
  const after = text.slice(token.end);
  const needsSpace = item.appendSpace && (after.length === 0 || !/^\s/.test(after));
  const inserted = item.insertText + (needsSpace ? ' ' : '');
  const nextText = before + inserted + after;
  const nextCursor = before.length + inserted.length;
  return { nextText, nextCursor };
}

export function insertTriggerIntoPrompt(
  text: string,
  cursorPos: number,
  trigger: AutocompleteTrigger
): { nextText: string; nextCursor: number } {
  if (trigger === '/') {
    const existingSlash = text.match(/^(\s*\/[^\s]*)/);
    if (existingSlash) {
      return { nextText: text, nextCursor: existingSlash[1].length };
    }
    if (text.length === 0) {
      return { nextText: '/', nextCursor: 1 };
    }
    const nextText = `/${text}`;
    return { nextText, nextCursor: 1 };
  }

  const safeCursor = Math.max(0, Math.min(cursorPos, text.length));
  const before = text.slice(0, safeCursor);
  const after = text.slice(safeCursor);
  const needLeadSpace = before.length > 0 && !isBoundaryBeforeTrigger(before[before.length - 1]);
  const inserted = (needLeadSpace ? ' ' : '') + trigger;
  return {
    nextText: before + inserted + after,
    nextCursor: before.length + inserted.length,
  };
}

/**
 * If the prompt starts with a completed slash command (e.g. `/review `), returns its metadata for inline hints.
 */
export function findLeadingSlashCommand(
  text: string,
  commands: ProviderCommand[]
): ProviderCommand | null {
  const match = text.match(/^[ \t]*\/([^\s/]+)(?:\s|$)/);
  if (!match) return null;
  const nameLower = match[1].toLowerCase();
  return (
    commands.find((c) => c.trigger === '/' && c.name.toLowerCase() === nameLower) || null
  );
}

/**
 * Merges live/API commands with provider fallbacks so `/` candidates are never dropped
 * when an agent response only contains `@` agents or `$` skills.
 */
export function mergeCommandsWithFallback(
  liveCommands: ProviderCommand[],
  fallbackCommands: ProviderCommand[],
  triggers: AutocompleteTrigger[]
): ProviderCommand[] {
  if (!Array.isArray(liveCommands) || liveCommands.length === 0) {
    return fallbackCommands;
  }
  const needsSlashFallback =
    triggers.includes('/') && !liveCommands.some((c) => c.trigger === '/');
  if (!needsSlashFallback) {
    return liveCommands;
  }
  const seen = new Set<string>();
  const merged: ProviderCommand[] = [];
  for (const list of [liveCommands, fallbackCommands]) {
    for (const c of list) {
      const key = `${c.trigger}:${c.name.toLowerCase()}`;
      if (seen.has(key)) continue;
      seen.add(key);
      merged.push(c);
    }
  }
  return merged;
}
