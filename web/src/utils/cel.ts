import { Task } from '../api/client';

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
  | { type: 'method'; target: ASTNode; name: string; args: ASTNode[] };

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
        throw new Error(`'.' の後にメソッド名が必要です (位置 ${this.cur().pos})`);
      }
      const name = this.advance().text;
      const args = this.parseArgList();
      node = { type: 'method', target: node, name, args };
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

function buildEnv(task: Task): Record<string, any> {
  const labels = Array.isArray(task.labels) ? task.labels : [];
  const parentNum = task.parent_issue_number || 0;
  const issueNum = task.github_issue_number || 0;
  const repo = task.github_repo || '';
  const hasParent = parentNum > 0 || Boolean(task.parent_task_id);
  const isGitHub = issueNum > 0 || Boolean(repo);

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
    is_github: isGitHub,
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
        if (node.args.length !== 1 || node.args[0].type !== 'ident') {
          throw new Error('has() にはフィールド名を指定してください');
        }
        const field = node.args[0].name;
        if (field === 'parent_issue' || field === 'parent_issue_number' || field === 'parent') {
          return Boolean(env.has_parent);
        }
        const v = env[field];
        if (Array.isArray(v)) return v.length > 0;
        if (typeof v === 'string') return v.trim().length > 0;
        if (typeof v === 'number') return v !== 0;
        return Boolean(v);
      }
      throw new Error(`未知の関数 "${node.name}()"`);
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
  target_provider: 'shell',
  github_repo: 'owner/repo',
  github_issue_number: 1,
  github_issue_state: 'open',
  created_at: '',
  updated_at: '',
};

export function compileTaskCEL(expr: string): CompiledCEL {
  const trimmed = expr.trim();
  if (!trimmed) {
    return { expr: '', ast: null, error: null };
  }
  try {
    const tokens = tokenize(trimmed);
    const ast = new Parser(tokens).parse();
    const res = evalNode(ast, buildEnv(SAMPLE_TASK));
    if (typeof res !== 'boolean') {
      return { expr: trimmed, ast: null, error: 'CEL式は真偽値 (true/false) を返す必要があります' };
    }
    return { expr: trimmed, ast, error: null };
  } catch (err: any) {
    return { expr: trimmed, ast: null, error: err?.message || 'CEL構文エラー' };
  }
}

export function evalCompiledCEL(compiled: CompiledCEL, task: Task): boolean {
  if (!compiled.ast) {
    return true;
  }
  try {
    return Boolean(evalNode(compiled.ast, buildEnv(task)));
  } catch {
    return false;
  }
}

export function evalTaskCEL(expr: string, task: Task): boolean {
  const compiled = compileTaskCEL(expr);
  if (compiled.error) return false;
  return evalCompiledCEL(compiled, task);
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
  const presets: SmartCELPreset[] = [];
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
