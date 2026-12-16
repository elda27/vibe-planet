export interface ReviewInferenceEvent {
  kind?: string;
  payload?: Record<string, any> | null;
}

export interface InferredWriteTargets {
  /** Normalized file paths written in this conversation, deduplicated. */
  files: string[];
  /** Deduplicated parent directory paths suitable for resolving git repositories. */
  candidateDirs: string[];
}

const WRITE_TOOL_NAMES = new Set([
  'edit_file',
  'write_file',
  'write_to_file',
  'replace_file_content',
  'multi_replace_file_content',
  'create_file',
  'delete_file',
  'remove_file',
  'move_file',
  'rename_file',
  'patch_file',
  'apply_patch',
  'insert_text',
  'write',
  'edit',
  'multiedit',
  'multi_edit',
  'notebookedit',
  'notebook_edit',
  'file_change',
  'filechange',
  'str_replace_editor',
  'str_replace_based_edit_tool',
  'save_file',
  'patch',
  'update_file',
  'append_file',
]);

const NON_WRITE_TOOL_KINDS = new Set(['read', 'search', 'fetch', 'think', 'execute']);
const WRITE_TOOL_KINDS = new Set(['edit', 'write', 'delete', 'move']);

const NON_WRITE_TITLE_RE = /^(read|view|list|search|grep|find|glob|run|exec|bash|shell|web|fetch|browse|ask)\b/i;
const WRITE_TITLE_RE = /^(edit|write|create|delete|remove|modify|update|patch|replace|rename|move)\s+/i;

const PATH_JSON_KEYS = new Set([
  'path',
  'Path',
  'file_path',
  'filePath',
  'TargetFile',
  'target_file',
  'AbsolutePath',
  'absolute_path',
  'notebook_path',
  'notebookPath',
  'CodeFile',
  'new_path',
  'old_path',
  'destination',
  'dest',
]);

const TRUNCATED_JSON_PATH_RE =
  /"(?:Path|path|file_path|filePath|TargetFile|target_file|AbsolutePath|absolute_path|notebook_path|notebookPath|CodeFile|new_path|old_path|destination|dest)"\s*:\s*"((?:[^"\\]|\\.)+)"/g;

const APPLY_PATCH_HEADER_RE = /^\*\*\*\s+(?:Update File|Add File|Delete File|Move to):\s*(.+?)\s*$/;

const MAX_CANDIDATE_DIRS = 32;

export function normalizePosixPath(raw: string): string {
  const s = raw.replace(/\\/g, '/').trim();
  if (!s) return '';
  const isAbs = s.startsWith('/');
  const parts = s.split('/');
  const stack: string[] = [];
  for (const part of parts) {
    if (!part || part === '.') continue;
    if (part === '..') {
      if (stack.length > 0 && stack[stack.length - 1] !== '..') {
        stack.pop();
      } else if (!isAbs) {
        stack.push('..');
      }
      continue;
    }
    stack.push(part);
  }
  const joined = stack.join('/');
  if (isAbs) return '/' + joined;
  return joined;
}

export function dirnamePosix(path: string): string {
  const norm = normalizePosixPath(path);
  if (!norm || norm === '/') return norm;
  const idx = norm.lastIndexOf('/');
  if (idx < 0) return '.';
  if (idx === 0) return '/';
  return norm.slice(0, idx);
}

function resolveCandidatePath(raw: string, baseWorkDir?: string): string {
  let cleaned = raw.trim();
  if (!cleaned) return '';
  // Strip wrapping quotes/backticks if present
  if (
    (cleaned.startsWith('"') && cleaned.endsWith('"')) ||
    (cleaned.startsWith("'") && cleaned.endsWith("'")) ||
    (cleaned.startsWith('`') && cleaned.endsWith('`'))
  ) {
    cleaned = cleaned.slice(1, -1).trim();
  }
  if (cleaned.startsWith('file://')) {
    cleaned = cleaned.slice('file://'.length);
  }
  // Reject URLs, flags, JSON fragments, or control characters
  if (
    !cleaned ||
    /^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//.test(cleaned) ||
    cleaned.startsWith('-') ||
    cleaned.startsWith('{') ||
    cleaned.startsWith('[') ||
    /[\r\n\0]/.test(cleaned)
  ) {
    return '';
  }
  // Strip optional :line or #L12 suffix from titles/links
  cleaned = cleaned.replace(/#L\d+(?:-L?\d+)?$/, '');

  const slashNormalized = cleaned.replace(/\\/g, '/');
  if (slashNormalized.startsWith('/')) {
    const norm = normalizePosixPath(slashNormalized);
    return norm === '/' ? '' : norm;
  }

  const base = (baseWorkDir || '').trim().replace(/\\/g, '/');
  if (base.startsWith('/')) {
    const norm = normalizePosixPath(`${base}/${slashNormalized}`);
    return norm === '/' ? '' : norm;
  }
  return normalizePosixPath(slashNormalized);
}

function normalizeToolName(name: string): string {
  return name.trim().toLowerCase().replace(/[\s-]+/g, '_');
}

export function isWriteToolCall(payload: Record<string, any> | null | undefined): boolean {
  if (!payload || typeof payload !== 'object') return false;

  const kind = typeof payload.kind === 'string' ? payload.kind.trim().toLowerCase() : '';
  if (kind) {
    if (WRITE_TOOL_KINDS.has(kind)) return true;
    if (NON_WRITE_TOOL_KINDS.has(kind)) return false;
  }

  const rawTool = String(payload.tool || payload.name || '').trim();
  if (!rawTool) return false;

  const normTool = normalizeToolName(rawTool);
  if (WRITE_TOOL_NAMES.has(normTool)) {
    // str_replace_editor "view" command is read-only
    if (normTool === 'str_replace_editor' || normTool === 'str_replace_based_edit_tool') {
      const cmd = typeof payload.command === 'string' ? payload.command : '';
      if (/"command"\s*:\s*"view"/.test(cmd)) {
        return false;
      }
    }
    return true;
  }

  // Fallback for ACP human-readable titles when kind is omitted (e.g. "Edit src/app.ts")
  if (!NON_WRITE_TITLE_RE.test(rawTool) && WRITE_TITLE_RE.test(rawTool)) {
    return true;
  }

  return false;
}

function collectPathsFromObject(value: unknown, out: string[], depth = 0): void {
  if (depth > 5 || value == null) return;
  if (Array.isArray(value)) {
    for (const item of value) {
      collectPathsFromObject(item, out, depth + 1);
    }
    return;
  }
  if (typeof value !== 'object') return;
  const obj = value as Record<string, unknown>;
  for (const [k, v] of Object.entries(obj)) {
    if (PATH_JSON_KEYS.has(k) && typeof v === 'string' && v.trim()) {
      out.push(v.trim());
    } else if (k === 'paths' && Array.isArray(v)) {
      for (const p of v) {
        if (typeof p === 'string' && p.trim()) out.push(p.trim());
      }
    } else if (typeof v === 'object' && v !== null) {
      collectPathsFromObject(v, out, depth + 1);
    }
  }
}

function looksLikePlainPath(line: string): boolean {
  const s = line.trim();
  if (!s || s.length > 512) return false;
  if (s.startsWith('{') || s.startsWith('[') || s.startsWith('***') || s.startsWith('@@')) return false;
  if (/^\d+\s+file\(s\)$/i.test(s) || s === 'file change') return false;
  if (/^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//.test(s)) return false;
  // Must look like an absolute path, relative path with slash, or filename with extension (no spaces unless absolute)
  if (s.startsWith('/')) return true;
  if (s.includes('/') && !/\s{2,}/.test(s) && !s.includes(': ')) return true;
  if (/^[A-Za-z0-9._-]+\.[A-Za-z0-9_-]{1,12}$/.test(s)) return true;
  return false;
}

export function extractWritePathsFromToolCall(
  payload: Record<string, any> | null | undefined,
  baseWorkDir?: string
): string[] {
  if (!payload || !isWriteToolCall(payload)) return [];

  const rawCandidates: string[] = [];

  // 1. Explicit structured path fields emitted by drivers/parsers
  if (Array.isArray(payload.paths)) {
    for (const p of payload.paths) {
      if (typeof p === 'string' && p.trim()) rawCandidates.push(p.trim());
    }
  }
  for (const key of PATH_JSON_KEYS) {
    if (typeof payload[key] === 'string' && payload[key].trim()) {
      rawCandidates.push(payload[key].trim());
    }
  }
  if (Array.isArray(payload.locations)) {
    for (const loc of payload.locations) {
      if (loc && typeof loc.path === 'string' && loc.path.trim()) {
        rawCandidates.push(loc.path.trim());
      }
    }
  }

  // 2. Parse payload.command (JSON, truncated JSON, apply_patch, or plain newline-separated paths)
  const cmd = typeof payload.command === 'string' ? payload.command.trim() : '';
  if (cmd) {
    // 2a. apply_patch headers
    if (cmd.includes('*** ')) {
      for (const line of cmd.split(/\r?\n/)) {
        const m = APPLY_PATCH_HEADER_RE.exec(line);
        if (m && m[1]) rawCandidates.push(m[1].trim());
      }
    }

    // 2b. JSON object/array or truncated JSON
    if (cmd.startsWith('{') || cmd.startsWith('[')) {
      let parsed = false;
      try {
        const obj = JSON.parse(cmd);
        collectPathsFromObject(obj, rawCandidates);
        parsed = true;
      } catch {
        // Fall through to regex extraction for truncated JSON payloads
      }
      if (!parsed || rawCandidates.length === 0) {
        TRUNCATED_JSON_PATH_RE.lastIndex = 0;
        let m: RegExpExecArray | null;
        while ((m = TRUNCATED_JSON_PATH_RE.exec(cmd)) !== null) {
          try {
            const unescaped = JSON.parse(`"${m[1]}"`);
            if (typeof unescaped === 'string' && unescaped.trim()) {
              rawCandidates.push(unescaped.trim());
            }
          } catch {
            if (m[1].trim()) rawCandidates.push(m[1].trim());
          }
        }
      }
    } else if (!cmd.includes('*** ')) {
      // 2c. Plain path(s), e.g., Codex file_change or formatRawJSONPreview
      const lines = cmd.split(/\r?\n/);
      for (const line of lines) {
        if (looksLikePlainPath(line)) {
          rawCandidates.push(line.trim());
        }
      }
    }
  }

  // 3. Fallback: ACP title such as "Edit /path/to/file.ts" or "Write src/index.ts"
  if (rawCandidates.length === 0) {
    const rawTool = String(payload.tool || payload.name || '').trim();
    const titleMatch = WRITE_TITLE_RE.exec(rawTool);
    if (titleMatch) {
      const rest = rawTool.slice(titleMatch[0].length).trim();
      if (looksLikePlainPath(rest)) {
        rawCandidates.push(rest);
      }
    }
  }

  const seen = new Set<string>();
  const resolved: string[] = [];
  for (const raw of rawCandidates) {
    const norm = resolveCandidatePath(raw, baseWorkDir);
    if (!norm || seen.has(norm)) continue;
    seen.add(norm);
    resolved.push(norm);
  }
  return resolved;
}

export function extractInferredWriteTargets(
  events: ReadonlyArray<ReviewInferenceEvent>,
  baseWorkDir?: string
): InferredWriteTargets {
  const fileSet = new Set<string>();
  const files: string[] = [];

  for (const ev of events) {
    if (ev.kind !== 'tool_call') continue;
    const paths = extractWritePathsFromToolCall(ev.payload, baseWorkDir);
    for (const p of paths) {
      if (!fileSet.has(p)) {
        fileSet.add(p);
        files.push(p);
      }
    }
  }

  // Build deduplicated parent directory list (most recently touched first so cap keeps latest edits)
  const dirSet = new Set<string>();
  const candidateDirs: string[] = [];
  for (let i = files.length - 1; i >= 0; i--) {
    const dir = dirnamePosix(files[i]);
    if (!dir || dir === '.' || dir === '/' || dirSet.has(dir)) continue;
    dirSet.add(dir);
    candidateDirs.push(dir);
    if (candidateDirs.length >= MAX_CANDIDATE_DIRS) break;
  }
  candidateDirs.reverse();

  return { files, candidateDirs };
}

export function isPathInsideRepo(absPath: string, repoRoot: string): boolean {
  const normPath = normalizePosixPath(absPath);
  const normRoot = normalizePosixPath(repoRoot);
  if (!normPath || !normRoot) return false;
  return normPath === normRoot || normPath.startsWith(normRoot + '/');
}

export function matchTouchedFilesForRepo(
  repoRoot: string,
  repoFiles: ReadonlyArray<{ path: string; old_path?: string }>,
  inferredFiles: ReadonlyArray<string>
): Set<string> {
  const matched = new Set<string>();
  if (!repoRoot || inferredFiles.length === 0 || repoFiles.length === 0) return matched;

  const normRoot = normalizePosixPath(repoRoot);
  const absInferred = new Set<string>();
  const relInferred = new Set<string>();

  for (const f of inferredFiles) {
    const norm = normalizePosixPath(f);
    if (!norm) continue;
    if (norm.startsWith('/')) {
      absInferred.add(norm);
    } else {
      relInferred.add(norm);
    }
  }

  for (const rf of repoFiles) {
    const normRel = normalizePosixPath(rf.path);
    const fullPath = normalizePosixPath(`${normRoot}/${normRel}`);
    if (absInferred.has(fullPath) || relInferred.has(normRel)) {
      matched.add(rf.path);
      continue;
    }
    if (rf.old_path) {
      const normOld = normalizePosixPath(rf.old_path);
      const fullOld = normalizePosixPath(`${normRoot}/${normOld}`);
      if (absInferred.has(fullOld) || relInferred.has(normOld)) {
        matched.add(rf.path);
      }
    }
  }

  return matched;
}
