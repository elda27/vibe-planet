import { Agent, KanbanWorkspace, Project, Task } from '../api/client';

export const MAX_CEL_EXPR_LENGTH = 2048;

type TokKind =
  | 'eof'
  | 'ident'
  | 'string'
  | 'int'
  | 'bool'
  | 'and'
  | 'or'
  | 'not'
  | 'eq'
  | 'neq'
  | 'lt'
  | 'lte'
  | 'gt'
  | 'gte'
  | 'in'
  | 'lparen'
  | 'rparen'
  | 'lbracket'
  | 'rbracket'
  | 'comma'
  | 'dot';

interface Token {
  kind: TokKind;
  text: string;
  pos: number;
}

type ASTNode =
  | { type: 'lit'; val: any }
  | { type: 'ident'; name: string }
  | { type: 'list'; items: ASTNode[] }
  | { type: 'unary'; op: 'not'; expr: ASTNode }
  | { type: 'binary'; op: TokKind; left: ASTNode; right: ASTNode }
  | { type: 'call'; name: string; args: ASTNode[] }
  | { type: 'method'; target: ASTNode; name: string; args: ASTNode[] }
  | { type: 'field'; target: ASTNode; name: string };

function isIdentStart(c: string): boolean {
  return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c === '_';
}

function isIdentPart(c: string): boolean {
  return isIdentStart(c) || (c >= '0' && c <= '9');
}

function tokenize(src: string): Token[] {
  const out: Token[] = [];
  let i = 0;
  const n = src.length;
  while (i < n) {
    const c = src[i];
    if (c === ' ' || c === '\t' || c === '\n' || c === '\r') {
      i++;
      continue;
    }
    const start = i;
    if (c === '"' || c === "'") {
      const quote = c;
      i++;
      let buf = '';
      let closed = false;
      while (i < n) {
        const ch = src[i];
        if (ch === '\\' && i + 1 < n) {
          i++;
          const esc = src[i];
          buf += esc === 'n' ? '\n' : esc === 't' ? '\t' : esc === 'r' ? '\r' : esc;
          i++;
          continue;
        }
        if (ch === quote) {
          i++;
          closed = true;
          break;
        }
        buf += ch;
        i++;
      }
      if (!closed) {
        throw new Error(`文字列リテラルが閉じられていません (位置 ${start})`);
      }
      out.push({ kind: 'string', text: buf, pos: start });
    } else if (c === '&' && src[i + 1] === '&') {
      out.push({ kind: 'and', text: '&&', pos: start });
      i += 2;
    } else if (c === '|' && src[i + 1] === '|') {
      out.push({ kind: 'or', text: '||', pos: start });
      i += 2;
    } else if (c === '=' && src[i + 1] === '=') {
      out.push({ kind: 'eq', text: '==', pos: start });
      i += 2;
    } else if (c === '!' && src[i + 1] === '=') {
      out.push({ kind: 'neq', text: '!=', pos: start });
      i += 2;
    } else if (c === '<' && src[i + 1] === '=') {
      out.push({ kind: 'lte', text: '<=', pos: start });
      i += 2;
    } else if (c === '>' && src[i + 1] === '=') {
      out.push({ kind: 'gte', text: '>=', pos: start });
      i += 2;
    } else if (c === '!') {
      out.push({ kind: 'not', text: '!', pos: start });
      i++;
    } else if (c === '<') {
      out.push({ kind: 'lt', text: '<', pos: start });
      i++;
    } else if (c === '>') {
      out.push({ kind: 'gt', text: '>', pos: start });
      i++;
    } else if (c === '(') {
      out.push({ kind: 'lparen', text: '(', pos: start });
      i++;
    } else if (c === ')') {
      out.push({ kind: 'rparen', text: ')', pos: start });
      i++;
    } else if (c === '[') {
      out.push({ kind: 'lbracket', text: '[', pos: start });
      i++;
    } else if (c === ']') {
      out.push({ kind: 'rbracket', text: ']', pos: start });
      i++;
    } else if (c === ',') {
      out.push({ kind: 'comma', text: ',', pos: start });
      i++;
    } else if (c === '.') {
      out.push({ kind: 'dot', text: '.', pos: start });
      i++;
    } else if (c >= '0' && c <= '9') {
      while (i < n && src[i] >= '0' && src[i] <= '9') i++;
      out.push({ kind: 'int', text: src.slice(start, i), pos: start });
    } else if (isIdentStart(c)) {
      while (i < n && isIdentPart(src[i])) i++;
      const word = src.slice(start, i);
      if (word === 'in') {
        out.push({ kind: 'in', text: word, pos: start });
      } else if (word === 'true' || word === 'false') {
        out.push({ kind: 'bool', text: word, pos: start });
      } else {
        out.push({ kind: 'ident', text: word, pos: start });
      }
    } else {
      throw new Error(`予期しない文字 "${c}" (位置 ${start})`);
    }
  }
  out.push({ kind: 'eof', text: '', pos: n });
  return out;
}

class Parser {
  private pos = 0;
  constructor(private readonly tokens: Token[]) {}

  private cur(): Token {
    return this.tokens[this.pos] ?? { kind: 'eof', text: '', pos: 0 };
  }

  private advance(): Token {
    const t = this.cur();
    if (this.pos < this.tokens.length) this.pos++;
    return t;
  }

  parse(): ASTNode {
    const node = this.parseOr();
    if (this.cur().kind !== 'eof') {
      throw new Error(`予期しないトークン "${this.cur().text}" (位置 ${this.cur().pos})`);
    }
    return node;
  }

  private parseOr(): ASTNode {
    let left = this.parseAnd();
    while (this.cur().kind === 'or') {
      this.advance();
      const right = this.parseAnd();
      left = { type: 'binary', op: 'or', left, right };
    }
    return left;
  }

  private parseAnd(): ASTNode {
    let left = this.parseCompare();
    while (this.cur().kind === 'and') {
      this.advance();
      const right = this.parseCompare();
      left = { type: 'binary', op: 'and', left, right };
    }
    return left;
  }

  private parseCompare(): ASTNode {
    const left = this.parseUnary();
    const k = this.cur().kind;
    if (k === 'eq' || k === 'neq' || k === 'lt' || k === 'lte' || k === 'gt' || k === 'gte' || k === 'in') {
      this.advance();
      const right = this.parseUnary();
      return { type: 'binary', op: k, left, right };
    }
    return left;
  }

  private parseUnary(): ASTNode {
    if (this.cur().kind === 'not') {
      this.advance();
      return { type: 'unary', op: 'not', expr: this.parseUnary() };
    }
    return this.parsePostfix();
  }

  private parsePostfix(): ASTNode {
    let node = this.parsePrimary();
    while (this.cur().kind === 'dot') {
      this.advance();
      if (this.cur().kind !== 'ident') {
        throw new Error(`'.' の後にフィールドまたはメソッド名が必要です (位置 ${this.cur().pos})`);
      }
      const name = this.advance().text;
      if (this.cur().kind === 'lparen') {
        const args = this.parseArgList();
        node = { type: 'method', target: node, name, args };
      } else {
        node = { type: 'field', target: node, name };
      }
    }
    return node;
  }

  private parsePrimary(): ASTNode {
    const tok = this.cur();
    if (tok.kind === 'string') {
      this.advance();
      return { type: 'lit', val: tok.text };
    }
    if (tok.kind === 'int') {
      this.advance();
      return { type: 'lit', val: parseInt(tok.text, 10) };
    }
    if (tok.kind === 'bool') {
      this.advance();
      return { type: 'lit', val: tok.text === 'true' };
    }
    if (tok.kind === 'ident') {
      this.advance();
      if (this.cur().kind === 'lparen') {
        const args = this.parseArgList();
        return { type: 'call', name: tok.text, args };
      }
      return { type: 'ident', name: tok.text };
    }
    if (tok.kind === 'lparen') {
      this.advance();
      const inner = this.parseOr();
      if (this.cur().kind !== 'rparen') {
        throw new Error(`')' が必要です (位置 ${this.cur().pos})`);
      }
      this.advance();
      return inner;
    }
    if (tok.kind === 'lbracket') {
      this.advance();
      const items: ASTNode[] = [];
      if (this.cur().kind !== 'rbracket') {
        while (true) {
          items.push(this.parseOr());
          if (this.cur().kind === 'comma') {
            this.advance();
            continue;
          }
          break;
        }
      }
      if (this.cur().kind !== 'rbracket') {
        throw new Error(`']' が必要です (位置 ${this.cur().pos})`);
      }
      this.advance();
      return { type: 'list', items };
    }
    throw new Error(`式が不完全です: "${tok.text || 'EOF'}" (位置 ${tok.pos})`);
  }

  private parseArgList(): ASTNode[] {
    if (this.cur().kind !== 'lparen') {
      throw new Error(`'(' が必要です (位置 ${this.cur().pos})`);
    }
    this.advance();
    const args: ASTNode[] = [];
    if (this.cur().kind !== 'rparen') {
      while (true) {
        args.push(this.parseOr());
        if (this.cur().kind === 'comma') {
          this.advance();
          continue;
        }
        break;
      }
    }
    if (this.cur().kind !== 'rparen') {
      throw new Error(`')' が必要です (位置 ${this.cur().pos})`);
    }
    this.advance();
    return args;
  }
}

export function extractGitHubRepoFromURL(raw?: string): string {
  if (!raw) return '';
  const cleaned = raw.trim().replace(/\.git$/, '').replace(/\/$/, '');
  if (!cleaned) return '';
  const sshMatch = cleaned.match(/^git@github\.com:([^/\s]+\/[^/\s]+)$/);
  if (sshMatch) return sshMatch[1];
  const httpMatch = cleaned.match(/^https?:\/\/(?:www\.)?github\.com\/([^/\s]+\/[^/\s]+)$/);
  if (httpMatch) return httpMatch[1];
  if (/^[^/\s]+\/[^/\s]+$/.test(cleaned)) return cleaned;
  return '';
}

export function extractRemoteDisplay(raw?: string): string {
  if (!raw) return '';
  const gh = extractGitHubRepoFromURL(raw);
  if (gh) return gh;
  const trimmed = raw.trim().replace(/\.git$/, '').replace(/\/$/, '');
  if (!trimmed) return '';
  const sshScp = trimmed.match(/^[^@\s]+@([^:\s]+):(.+)$/);
  if (sshScp) return `${sshScp[1]}/${sshScp[2]}`;
  try {
    const u = new URL(trimmed);
    const p = u.pathname.replace(/^\/+/, '');
    return p ? `${u.host}/${p}` : u.host;
  } catch {
    return trimmed;
  }
}

const RE_VALID_TASK_STATUS = /^[a-z0-9][a-z0-9_-]{0,63}$/;
const TERMINAL_TASK_STATUSES = new Set<string>(['done', 'completed', 'resolved', 'cancelled']);
const ACTIVE_WORKING_STATUSES = new Set<string>(['in_progress', 'applying', 'investigating', 'running']);

export function isValidTaskStatus(val?: string): boolean {
  return Boolean(val && RE_VALID_TASK_STATUS.test(val.trim()));
}

export function isTaskStatus(val?: string): val is string {
  return isValidTaskStatus(val);
}

export function isTerminalTaskStatus(status?: string): boolean {
  return TERMINAL_TASK_STATUSES.has((status || '').trim().toLowerCase());
}

export function computeTaskNeedsAttention(status?: string, agentStatus?: string): boolean {
  const st = (status || '').trim().toLowerCase();
  const as = (agentStatus || '').trim().toLowerCase();
  if (st === 'needs_attention') return true;
  if (TERMINAL_TASK_STATUSES.has(st)) return false;
  if (as === 'failed' || as === 'cancelled') return true;
  return false;
}

export function computeTaskWaitingHuman(status?: string, agentStatus?: string): boolean {
  const st = (status || '').trim().toLowerCase();
  const as = (agentStatus || '').trim().toLowerCase();
  if (TERMINAL_TASK_STATUSES.has(st) || computeTaskNeedsAttention(st, as)) return false;
  return as === 'waiting_permission' || st === 'in_review' || st === 'plan_review' || st === 'verifying' || st === 'triage';
}

const PRIORITY_RANK: Record<string, number> = {
  urgent: 0,
  high: 1,
  medium: 2,
  low: 3,
};

export function sortTasksForColumn(tasks: Task[], sortMode: 'priority' | 'position' = 'position'): Task[] {
  if (sortMode !== 'priority') {
    return tasks;
  }
  return [...tasks].sort((a, b) => {
    const ra = PRIORITY_RANK[(a.priority || 'medium').toLowerCase()] ?? 2;
    const rb = PRIORITY_RANK[(b.priority || 'medium').toLowerCase()] ?? 2;
    if (ra !== rb) return ra - rb;
    if ((a.position ?? 0) !== (b.position ?? 0)) return (a.position ?? 0) - (b.position ?? 0);
    return (b.updated_at || '').localeCompare(a.updated_at || '');
  });
}

export function inferStatusFromColumn(col: { id: string; cel?: string }): string | null {
  const cel = (col.cel || '').trim();
  const eqMatch = cel.match(/\bstatus\s*==\s*["']([a-z0-9][a-z0-9_-]{0,63})["']/);
  if (eqMatch && isValidTaskStatus(eqMatch[1])) {
    return eqMatch[1];
  }
  const inMatch = cel.match(/\bstatus\s+in\s*\[\s*["']([a-z0-9][a-z0-9_-]{0,63})["']/);
  if (inMatch && isValidTaskStatus(inMatch[1])) {
    return inMatch[1];
  }
  if (!cel && isValidTaskStatus(col.id)) {
    return col.id.trim();
  }
  return null;
}

function buildProjectEnv(project: Project, agentName = ''): Record<string, any> {
  const repo = extractGitHubRepoFromURL(project.repo_url);
  const hasRepoURL = Boolean((project.repo_url || '').trim());
  const hasAgent = Boolean((project.agent_id || '').trim());
  const projObj: Record<string, any> = {
    id: project.id || '',
    project_id: project.id || '',
    name: project.name || '',
    project_name: project.name || '',
    description: project.description || '',
    repo_path: project.repo_path || '',
    path: project.repo_path || '',
    repo_url: project.repo_url || '',
    url: project.repo_url || '',
    repo,
    github_repo: repo,
    default_branch: project.default_branch || '',
    branch: project.default_branch || '',
    default_provider: project.default_provider || '',
    provider: project.default_provider || '',
    agent_id: project.agent_id || '',
    agent_name: agentName || '',
    agent: agentName || '',
    import_source: project.import_source || '',
    has_repo_url: hasRepoURL,
    has_agent: hasAgent,
  };
  return {
    ...projObj,
    project: projObj,
  };
}

function buildEnv(task: Task, project?: Project): Record<string, any> {
  const labels = Array.isArray(task.labels) ? task.labels : [];
  const parentNum = task.parent_issue_number || 0;
  const issueNum = task.github_issue_number || 0;
  const repo = task.github_repo || '';
  const hasParent = parentNum > 0 || Boolean(task.parent_task_id);
  const isGitHub = issueNum > 0 || Boolean(repo);
  const agentStatus = (task.agent_status || '').trim();
  const automationNote = task.automation_note || '';
  const hasSession = Boolean((task.active_session_id || '').trim() || (task.active_workspace_id || '').trim());
  const needsAttention = computeTaskNeedsAttention(task.status, agentStatus);
  const waitingHuman = computeTaskWaitingHuman(task.status, agentStatus);
  const projRepo = extractGitHubRepoFromURL(project?.repo_url);
  const projObj = {
    id: project?.id || task.project_id || '',
    name: project?.name || '',
    repo_path: project?.repo_path || '',
    repo_url: project?.repo_url || '',
    repo: projRepo,
  };

  return {
    labels,
    tags: labels,
    title: task.title || '',
    description: task.description || '',
    body: task.description || '',
    status: task.status || '',
    priority: task.priority || '',
    state: task.github_issue_state || '',
    repo,
    github_repo: repo,
    issue_number: issueNum,
    number: issueNum,
    parent_issue: parentNum,
    parent_issue_number: parentNum,
    parent_title: task.parent_issue_title || '',
    parent_issue_title: task.parent_issue_title || '',
    has_parent: hasParent,
    provider: task.target_provider || '',
    agent_id: task.target_agent_id || '',
    agent_status: agentStatus,
    session_status: agentStatus,
    automation_note: automationNote,
    agent_note: automationNote,
    has_session: hasSession,
    has_active_session: hasSession,
    needs_attention: needsAttention,
    is_unhandled: needsAttention,
    is_blocked: needsAttention,
    waiting_human: waitingHuman,
    needs_review: waitingHuman,
    is_github: isGitHub,
    project_id: projObj.id,
    project_name: projObj.name,
    project_repo_path: projObj.repo_path,
    project_repo_url: projObj.repo_url,
    project: projObj,
  };
}

function evalNode(node: ASTNode, env: Record<string, any>): any {
  switch (node.type) {
    case 'lit':
      return node.val;
    case 'ident':
      if (!(node.name in env)) {
        throw new Error(`未知の識別子 "${node.name}"`);
      }
      return env[node.name];
    case 'list':
      return node.items.map((it) => evalNode(it, env));
    case 'unary': {
      const v = evalNode(node.expr, env);
      if (typeof v !== 'boolean') {
        throw new Error(`'!' 演算子には真偽値が必要です`);
      }
      return !v;
    }
    case 'binary': {
      if (node.op === 'and') {
        const l = evalNode(node.left, env);
        if (typeof l !== 'boolean') throw new Error(`'&&' には真偽値が必要です`);
        if (!l) return false;
        const r = evalNode(node.right, env);
        if (typeof r !== 'boolean') throw new Error(`'&&' には真偽値が必要です`);
        return r;
      }
      if (node.op === 'or') {
        const l = evalNode(node.left, env);
        if (typeof l !== 'boolean') throw new Error(`'||' には真偽値が必要です`);
        if (l) return true;
        const r = evalNode(node.right, env);
        if (typeof r !== 'boolean') throw new Error(`'||' には真偽値が必要です`);
        return r;
      }
      const l = evalNode(node.left, env);
      const r = evalNode(node.right, env);
      if (node.op === 'in') {
        if (Array.isArray(r)) {
          if (typeof l === 'string') {
            const lower = l.toLowerCase();
            return r.some((item) => (typeof item === 'string' ? item.toLowerCase() === lower : item === l));
          }
          return r.includes(l);
        }
        if (typeof r === 'string' && typeof l === 'string') {
          return r.includes(l);
        }
        throw new Error(`'in' 演算子の右辺はリストまたは文字列である必要があります`);
      }
      if (node.op === 'eq') return l === r;
      if (node.op === 'neq') return l !== r;
      if (node.op === 'lt') return l < r;
      if (node.op === 'lte') return l <= r;
      if (node.op === 'gt') return l > r;
      if (node.op === 'gte') return l >= r;
      throw new Error(`未対応の演算子 "${node.op}"`);
    }
    case 'call': {
      if (node.name === 'size') {
        if (node.args.length !== 1) throw new Error('size() は引数を1つ取ります');
        const v = evalNode(node.args[0], env);
        if (Array.isArray(v) || typeof v === 'string') return v.length;
        throw new Error('size() はリストまたは文字列にのみ使用できます');
      }
      if (node.name === 'has') {
        if (node.args.length !== 1) {
          throw new Error('has() にはフィールド名を指定してください');
        }
        const arg = node.args[0];
        let v: any;
        if (arg.type === 'ident') {
          const field = arg.name;
          if (field === 'parent_issue' || field === 'parent_issue_number' || field === 'parent') {
            return Boolean(env.has_parent);
          }
          v = env[field];
        } else if (arg.type === 'field') {
          try {
            const target = evalNode(arg.target, env);
            if (!target || typeof target !== 'object' || Array.isArray(target)) return false;
            v = target[arg.name];
          } catch {
            return false;
          }
        } else {
          throw new Error('has() にはフィールド名を指定してください');
        }
        if (Array.isArray(v)) return v.length > 0;
        if (typeof v === 'string') return v.trim().length > 0;
        if (typeof v === 'number') return v !== 0;
        return Boolean(v);
      }
      throw new Error(`未知の関数 "${node.name}()"`);
    }
    case 'field': {
      const target = evalNode(node.target, env);
      if (!target || typeof target !== 'object' || Array.isArray(target)) {
        throw new Error(`フィールド ".${node.name}" にアクセスできません`);
      }
      if (!(node.name in target)) {
        throw new Error(`未知のフィールド "${node.name}"`);
      }
      return target[node.name];
    }
    case 'method': {
      if (node.name === 'exists' || node.name === 'all') {
        if (node.args.length !== 2 || node.args[0].type !== 'ident') {
          throw new Error(`.${node.name}(x, expr) の形式で指定してください`);
        }
        const target = evalNode(node.target, env);
        if (!Array.isArray(target)) {
          throw new Error(`.${node.name}() はリストにのみ使用できます`);
        }
        const varName = node.args[0].name;
        const pred = node.args[1];
        if (node.name === 'exists') {
          for (const el of target) {
            const res = evalNode(pred, { ...env, [varName]: el });
            if (typeof res !== 'boolean') throw new Error('.exists() の条件は真偽値を返す必要があります');
            if (res) return true;
          }
          return false;
        }
        for (const el of target) {
          const res = evalNode(pred, { ...env, [varName]: el });
          if (typeof res !== 'boolean') throw new Error('.all() の条件は真偽値を返す必要があります');
          if (!res) return false;
        }
        return true;
      }

      const target = evalNode(node.target, env);
      if (typeof target !== 'string') {
        throw new Error(`.${node.name}() は文字列にのみ使用できます`);
      }
      if (node.name === 'toLowerCase') {
        return target.toLowerCase();
      }
      if (node.args.length !== 1) {
        throw new Error(`.${node.name}() は引数を1つ取ります`);
      }
      const arg = evalNode(node.args[0], env);
      if (typeof arg !== 'string') {
        throw new Error(`.${node.name}() の引数は文字列である必要があります`);
      }
      if (node.name === 'contains') return target.toLowerCase().includes(arg.toLowerCase());
      if (node.name === 'startsWith') return target.startsWith(arg);
      if (node.name === 'endsWith') return target.endsWith(arg);
      if (node.name === 'matches') {
        try {
          return new RegExp(arg).test(target);
        } catch {
          throw new Error(`無効な正規表現 "${arg}"`);
        }
      }
      throw new Error(`未知のメソッド ".${node.name}()"`);
    }
  }
}

export interface CompiledCEL {
  expr: string;
  ast: ASTNode | null;
  error: string | null;
}

const SAMPLE_TASK: Task = {
  id: 'sample',
  project_id: 'sample',
  title: 'sample',
  description: 'sample',
  status: 'todo',
  priority: 'medium',
  position: 0,
  labels: ['sample'],
  target_agent_id: 'agent-sample',
  target_provider: 'shell',
  active_workspace_id: 'ws-sample',
  active_session_id: 'sess-sample',
  agent_status: 'idle',
  automation_note: '',
  github_repo: 'owner/repo',
  github_issue_number: 1,
  github_issue_state: 'open',
  created_at: '',
  updated_at: '',
};

const SAMPLE_PROJECT: Project = {
  id: 'proj-sample',
  agent_id: 'agent-sample',
  name: 'sample-project',
  description: 'sample',
  repo_path: '/workspace/sample',
  repo_url: 'https://github.com/owner/repo.git',
  default_branch: 'main',
  setup_script: '',
  default_provider: 'shell',
  import_source: 'manual',
  created_at: '',
  updated_at: '',
};

export function compileTaskCEL(expr: string): CompiledCEL {
  const trimmed = expr.trim();
  if (!trimmed) {
    return { expr: '', ast: null, error: null };
  }
  if (trimmed.length > MAX_CEL_EXPR_LENGTH) {
    return { expr: trimmed, ast: null, error: `CEL式は最大 ${MAX_CEL_EXPR_LENGTH} 文字以内にしてください` };
  }
  try {
    const tokens = tokenize(trimmed);
    const ast = new Parser(tokens).parse();
    const res = evalNode(ast, buildEnv(SAMPLE_TASK, SAMPLE_PROJECT));
    if (typeof res !== 'boolean') {
      return { expr: trimmed, ast: null, error: 'CEL式は真偽値 (true/false) を返す必要があります' };
    }
    return { expr: trimmed, ast, error: null };
  } catch (err: any) {
    return { expr: trimmed, ast: null, error: err?.message || 'CEL構文エラー' };
  }
}

export function evalCompiledCEL(compiled: CompiledCEL, task: Task, project?: Project): boolean {
  if (!compiled.ast) {
    return true;
  }
  try {
    return Boolean(evalNode(compiled.ast, buildEnv(task, project)));
  } catch {
    return false;
  }
}

export function evalTaskCEL(expr: string, task: Task, project?: Project): boolean {
  const compiled = compileTaskCEL(expr);
  if (compiled.error) return false;
  return evalCompiledCEL(compiled, task, project);
}

export function compileProjectCEL(expr: string): CompiledCEL {
  const trimmed = expr.trim();
  if (!trimmed) {
    return { expr: '', ast: null, error: null };
  }
  if (trimmed.length > MAX_CEL_EXPR_LENGTH) {
    return { expr: trimmed, ast: null, error: `Project CEL式は最大 ${MAX_CEL_EXPR_LENGTH} 文字以内にしてください` };
  }
  try {
    const tokens = tokenize(trimmed);
    const ast = new Parser(tokens).parse();
    const res = evalNode(ast, buildProjectEnv(SAMPLE_PROJECT, 'devbox'));
    if (typeof res !== 'boolean') {
      return { expr: trimmed, ast: null, error: 'Project CEL式は真偽値 (true/false) を返す必要があります' };
    }
    return { expr: trimmed, ast, error: null };
  } catch (err: any) {
    return { expr: trimmed, ast: null, error: err?.message || 'Project CEL構文エラー' };
  }
}

export function evalCompiledProjectCEL(compiled: CompiledCEL, project: Project, agentName = ''): boolean {
  if (!compiled.ast) {
    return true;
  }
  try {
    return Boolean(evalNode(compiled.ast, buildProjectEnv(project, agentName)));
  } catch {
    return false;
  }
}

export function evalProjectCEL(expr: string, project: Project, agentName = ''): boolean {
  const compiled = compileProjectCEL(expr);
  if (compiled.error) return false;
  return evalCompiledProjectCEL(compiled, project, agentName);
}

export function resolveWorkspaceProjects(
  workspace: KanbanWorkspace | null | undefined,
  projects: Project[],
  agents: Agent[] = []
): Project[] {
  if (!workspace) {
    return projects;
  }
  const explicitIds = (workspace.project_ids || []).map((id) => id.trim()).filter(Boolean);
  const explicitSet = explicitIds.length > 0 ? new Set(explicitIds) : null;
  let scoped = explicitSet ? projects.filter((p) => explicitSet.has(p.id)) : projects;

  const projectCEL = (workspace.project_cel || '').trim();
  if (projectCEL) {
    const compiled = compileProjectCEL(projectCEL);
    if (compiled.error) {
      return [];
    }
    const agentNames = new Map<string, string>();
    for (const a of agents) {
      agentNames.set(a.id, a.name);
    }
    return scoped.filter((p) => evalCompiledProjectCEL(compiled, p, agentNames.get(p.agent_id || '') || ''));
  }
  if (explicitSet) {
    return scoped;
  }
  const legacyProjectId = (workspace.project_id || '').trim();
  if (legacyProjectId) {
    return projects.filter((p) => p.id === legacyProjectId);
  }
  return projects;
}

export interface ProjectCELSelectionOptions {
  includeProjects: string[];
  excludeProjects: string[];
}

export function buildProjectCELFromSelections(opts: ProjectCELSelectionOptions): string {
  const clauses: string[] = [];
  const includes = opts.includeProjects.filter((p) => !opts.excludeProjects.includes(p));
  if (includes.length === 1) {
    clauses.push(`name == ${quoteCEL(includes[0])}`);
  } else if (includes.length > 1) {
    clauses.push(`name in [${includes.map(quoteCEL).join(', ')}]`);
  }
  if (opts.excludeProjects.length === 1) {
    clauses.push(`name != ${quoteCEL(opts.excludeProjects[0])}`);
  } else if (opts.excludeProjects.length > 1) {
    clauses.push(`!(name in [${opts.excludeProjects.map(quoteCEL).join(', ')}])`);
  }
  return clauses.join(' && ');
}

export function suggestProjectCELPresets(projects: Project[]): SmartCELPreset[] {
  const presets: SmartCELPreset[] = [];
  const prefixCounts = new Map<string, number>();
  const orgCounts = new Map<string, number>();
  const dirCounts = new Map<string, number>();
  const providerCounts = new Map<string, number>();

  for (const p of projects) {
    const dashIdx = p.name.indexOf('-');
    if (dashIdx > 0 && dashIdx < p.name.length - 1) {
      const pref = p.name.slice(0, dashIdx + 1);
      prefixCounts.set(pref, (prefixCounts.get(pref) || 0) + 1);
    }
    const repo = extractGitHubRepoFromURL(p.repo_url);
    if (repo.includes('/')) {
      const org = repo.split('/')[0] + '/';
      orgCounts.set(org, (orgCounts.get(org) || 0) + 1);
    }
    if (p.repo_path && p.repo_path.includes('/')) {
      const parts = p.repo_path.replace(/\/+$/, '').split('/');
      if (parts.length >= 3) {
        const parentDir = parts.slice(0, -1).join('/');
        if (parentDir && parentDir !== '/') {
          dirCounts.set(parentDir, (dirCounts.get(parentDir) || 0) + 1);
        }
      }
    }
    if (p.default_provider) {
      providerCounts.set(p.default_provider, (providerCounts.get(p.default_provider) || 0) + 1);
    }
  }

  for (const [pref, count] of [...prefixCounts.entries()].sort((a, b) => b[1] - a[1]).slice(0, 2)) {
    if (count >= 2 || projects.length <= 2) {
      presets.push({
        id: `proj-prefix-${pref}`,
        label: `${pref}* (${count})`,
        cel: `name.startsWith(${quoteCEL(pref)})`,
      });
    }
  }

  for (const [org, count] of [...orgCounts.entries()].sort((a, b) => b[1] - a[1]).slice(0, 2)) {
    presets.push({
      id: `proj-org-${org}`,
      label: `GitHub ${org}* (${count})`,
      cel: `repo.startsWith(${quoteCEL(org)})`,
    });
  }

  for (const [dir, count] of [...dirCounts.entries()].sort((a, b) => b[1] - a[1]).slice(0, 2)) {
    if (count >= 2) {
      presets.push({
        id: `proj-dir-${dir}`,
        label: `${dir}/* (${count})`,
        cel: `repo_path.startsWith(${quoteCEL(dir)})`,
      });
    }
  }

  for (const [prov, count] of [...providerCounts.entries()].sort((a, b) => b[1] - a[1]).slice(0, 2)) {
    if (providerCounts.size > 1) {
      presets.push({
        id: `proj-prov-${prov}`,
        label: `Provider: ${prov} (${count})`,
        cel: `default_provider == ${quoteCEL(prov)}`,
      });
    }
  }

  return presets;
}

export interface CELSelectionOptions {
  includeLabels: string[];
  excludeLabels: string[];
  labelPrefixes?: string[];
  matchMode: 'all' | 'any';
  onlyOpen?: boolean;
  onlyGitHub?: boolean;
  onlyWithParent?: boolean;
}

function quoteCEL(str: string): string {
  return JSON.stringify(str);
}

export function buildCELFromSelections(opts: CELSelectionOptions): string {
  const clauses: string[] = [];
  const includes = opts.includeLabels.filter((l) => !opts.excludeLabels.includes(l));
  if (includes.length === 1) {
    clauses.push(`${quoteCEL(includes[0])} in labels`);
  } else if (includes.length > 1) {
    const op = opts.matchMode === 'any' ? ' || ' : ' && ';
    const joined = includes.map((l) => `${quoteCEL(l)} in labels`).join(op);
    clauses.push(opts.matchMode === 'any' ? `(${joined})` : joined);
  }
  for (const pref of opts.labelPrefixes || []) {
    if (pref.trim()) {
      clauses.push(`labels.exists(l, l.startsWith(${quoteCEL(pref.trim())}))`);
    }
  }
  for (const ex of opts.excludeLabels) {
    clauses.push(`!(${quoteCEL(ex)} in labels)`);
  }
  if (opts.onlyOpen) {
    clauses.push('state == "open"');
  }
  if (opts.onlyGitHub) {
    clauses.push('is_github');
  }
  if (opts.onlyWithParent) {
    clauses.push('has_parent');
  }
  return clauses.join(' && ');
}

export interface SmartCELPreset {
  id: string;
  label: string;
  cel: string;
}

export function suggestCELPresetsFromTasks(tasks: Task[]): SmartCELPreset[] {
  const presets: SmartCELPreset[] = [
    {
      id: 'needs-attention',
      label: '未処理・要対応',
      cel: 'status == "needs_attention" || needs_attention',
    },
    {
      id: 'agent-running',
      label: 'エージェント作業中',
      cel: '(status == "in_progress" || agent_status == "running") && !needs_attention',
    },
    {
      id: 'waiting-approval',
      label: '承認・回答待ち',
      cel: 'agent_status == "waiting_permission"',
    },
    {
      id: 'in-review',
      label: 'レビュー待ち',
      cel: 'status == "in_review"',
    },
  ];
  const labelCounts = new Map<string, number>();
  const prefixCounts = new Map<string, number>();
  let hasParentIssues = false;
  let hasGitHubIssues = false;

  for (const t of tasks) {
    if ((t.parent_issue_number || 0) > 0 || t.parent_task_id) hasParentIssues = true;
    if ((t.github_issue_number || 0) > 0) hasGitHubIssues = true;
    for (const l of t.labels || []) {
      labelCounts.set(l, (labelCounts.get(l) || 0) + 1);
      const colonIdx = l.indexOf(':');
      if (colonIdx > 0) {
        const pref = l.slice(0, colonIdx + 1);
        prefixCounts.set(pref, (prefixCounts.get(pref) || 0) + 1);
      }
    }
  }

  for (const [pref, count] of [...prefixCounts.entries()].sort((a, b) => b[1] - a[1]).slice(0, 2)) {
    presets.push({
      id: `prefix-${pref}`,
      label: `${pref}* タグ (${count})`,
      cel: `labels.exists(l, l.startsWith(${quoteCEL(pref)}))`,
    });
  }

  if (labelCounts.has('bug')) {
    const hasWontfix = labelCounts.has('wontfix');
    presets.push({
      id: 'active-bugs',
      label: hasWontfix ? 'Bug (wontfix除外)' : 'Bug のみ',
      cel: hasWontfix ? '"bug" in labels && !("wontfix" in labels)' : '"bug" in labels',
    });
  }

  if (hasGitHubIssues) {
    presets.push({
      id: 'open-github',
      label: 'Open GitHub Issues',
      cel: 'is_github && state == "open"',
    });
  }

  if (hasParentIssues) {
    presets.push({
      id: 'with-parent',
      label: '親Issueありのみ',
      cel: 'has_parent',
    });
  }

  presets.push({
    id: 'high-priority',
    label: 'High / Urgent 未完了',
    cel: 'priority in ["high", "urgent"] && status != "done"',
  });

  return presets;
}
