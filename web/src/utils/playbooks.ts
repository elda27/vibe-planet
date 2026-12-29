import { KanbanPlaybook, KanbanPlaybookStep, Project, Task } from '../api/client';
import { compileTaskCEL, evalCompiledCEL } from './cel';

export interface PlaybookGateEval {
  requiresApproval: boolean;
  matchedLearnedRule: boolean;
  reason: string;
}

export interface PlaybookSimulation {
  matchedTasks: number;
  fullyAutoTasks: number;
  humanApprovalTasks: number;
}

export interface ResolvedTaskPlaybook {
  playbook: KanbanPlaybook;
  stepIndex: number;
  currentStep: KanbanPlaybookStep | null;
  totalSteps: number;
  gateEval: PlaybookGateEval | null;
}

export function evalPlaybookStepGate(
  step: KanbanPlaybookStep,
  task: Task,
  project?: Project
): PlaybookGateEval {
  for (const pat of step.auto_approve_patterns || []) {
    const trimmed = pat.trim();
    if (!trimmed) continue;
    const compiled = compileTaskCEL(trimmed);
    if (!compiled.error && evalCompiledCEL(compiled, task, project)) {
      return {
        requiresApproval: false,
        matchedLearnedRule: true,
        reason: `学習ルール自動通過: ${trimmed}`,
      };
    }
  }

  const mode = (step.gate_mode || 'auto').toLowerCase();
  if (mode === 'auto') {
    return { requiresApproval: false, matchedLearnedRule: false, reason: '自動通過' };
  }
  if (mode === 'human') {
    return { requiresApproval: true, matchedLearnedRule: false, reason: '常に人承認ゲート' };
  }
  if (mode === 'gate_if') {
    const cel = (step.gate_cel || '').trim();
    if (!cel) {
      return { requiresApproval: false, matchedLearnedRule: false, reason: '条件未設定のため自動通過' };
    }
    const compiled = compileTaskCEL(cel);
    if (compiled.error) {
      return { requiresApproval: true, matchedLearnedRule: false, reason: '条件エラーのため人承認' };
    }
    if (evalCompiledCEL(compiled, task, project)) {
      return { requiresApproval: true, matchedLearnedRule: false, reason: `条件ゲート一致: ${cel}` };
    }
    return { requiresApproval: false, matchedLearnedRule: false, reason: '条件非該当のため自動通過' };
  }
  return { requiresApproval: true, matchedLearnedRule: false, reason: '人承認ゲート' };
}

export function resolveTaskPlaybook(
  task: Task,
  playbooks: KanbanPlaybook[] | undefined,
  project?: Project
): ResolvedTaskPlaybook | null {
  if (!playbooks || playbooks.length === 0) return null;
  let matched: KanbanPlaybook | undefined;
  if (task.playbook_id) {
    matched = playbooks.find((pb) => pb.id.toLowerCase() === task.playbook_id?.toLowerCase());
  }
  if (!matched) {
    for (const pb of playbooks) {
      if (!pb.enabled) continue;
      const expr = (pb.match_cel || '').trim();
      if (!expr) {
        matched = pb;
        break;
      }
      const compiled = compileTaskCEL(expr);
      if (!compiled.error && evalCompiledCEL(compiled, task, project)) {
        matched = pb;
        break;
      }
    }
  }
  if (!matched || !matched.steps || matched.steps.length === 0) return null;

  let stepIndex = matched.steps.findIndex(
    (s) => s.id.toLowerCase() === (task.playbook_step_id || '').toLowerCase()
  );
  if (stepIndex < 0) {
    stepIndex = task.status === 'done' ? matched.steps.length - 1 : 0;
  }
  const currentStep = matched.steps[stepIndex] || null;
  const gateEval = currentStep ? evalPlaybookStepGate(currentStep, task, project) : null;
  return {
    playbook: matched,
    stepIndex,
    currentStep,
    totalSteps: matched.steps.length,
    gateEval,
  };
}

export function simulatePlaybookOnTasks(
  playbook: KanbanPlaybook,
  tasks: Task[],
  projectById: Map<string, Project>
): PlaybookSimulation {
  const matchExpr = (playbook.match_cel || '').trim();
  const compiledMatch = matchExpr ? compileTaskCEL(matchExpr) : null;
  let matchedTasks = 0;
  let fullyAutoTasks = 0;
  let humanApprovalTasks = 0;

  for (const task of tasks) {
    const proj = projectById.get(task.project_id);
    const matchesById =
      task.playbook_id && task.playbook_id.toLowerCase() === playbook.id.toLowerCase();
    const matchesByCEL =
      !compiledMatch || (!compiledMatch.error && evalCompiledCEL(compiledMatch, task, proj));
    if (!matchesById && !matchesByCEL) continue;

    matchedTasks++;
    const needsHuman = (playbook.steps || []).some(
      (step) => evalPlaybookStepGate(step, task, proj).requiresApproval
    );
    if (needsHuman) {
      humanApprovalTasks++;
    } else {
      fullyAutoTasks++;
    }
  }
  return { matchedTasks, fullyAutoTasks, humanApprovalTasks };
}

export function deriveTaskConditionPreview(labels: string[] | undefined): string {
  const list = labels || [];
  const kind = list.find((l) => l.startsWith('kind:'));
  const env = list.find((l) => l.startsWith('env:'));
  const sev = list.find((l) => l.startsWith('severity:') && l !== 'severity:critical');
  const hasBreaking = list.includes('risk:breaking');
  const hasDataMig = list.includes('risk:data-migration');
  const hasDowntime = list.includes('risk:downtime');

  const parts: string[] = [];
  if (kind) parts.push(`"${kind}" in labels`);
  if (env) {
    parts.push(`"${env}" in labels`);
  } else {
    // Fail-closed: never auto-approve tasks whose environment was not identified by code analysis
    parts.push('("env:dev" in labels || "env:staging" in labels)');
  }
  if (sev) parts.push(`"${sev}" in labels`);
  if (!hasBreaking) parts.push('!("risk:breaking" in labels)');
  if (!hasDataMig) parts.push('!("risk:data-migration" in labels)');
  if (!hasDowntime) parts.push('!("risk:downtime" in labels)');
  return parts.join(' && ');
}

export function resolveDetectedEnv(task: Task): {
  env: 'prod' | 'staging' | 'dev' | 'unknown';
  evidence?: string;
} {
  const labels = task.labels || [];
  const briefEnv = (task.decision_brief?.detected_env || '').toLowerCase();
  const evidence = task.decision_brief?.env_evidence;
  if (labels.includes('env:prod') || briefEnv === 'prod') {
    return { env: 'prod', evidence };
  }
  if (labels.includes('env:staging') || briefEnv === 'staging') {
    return { env: 'staging', evidence };
  }
  if (labels.includes('env:dev') || briefEnv === 'dev') {
    return { env: 'dev', evidence };
  }
  return { env: 'unknown', evidence };
}

// Fail-closed: only tasks explicitly identified by code analysis as non-prod (dev/staging)
// AND without high-risk labels are considered low-risk. Unknown environment is NEVER low-risk.
export function isExplicitLowRiskTask(task: Task): boolean {
  const { env } = resolveDetectedEnv(task);
  if (env !== 'dev' && env !== 'staging') {
    return false;
  }
  const labels = task.labels || [];
  return !labels.some(
    (l) =>
      l === 'env:prod' ||
      l === 'risk:breaking' ||
      l === 'risk:data-migration' ||
      l === 'risk:downtime' ||
      l === 'severity:critical'
  );
}

export interface ApprovalSnapshot {
  env: 'prod' | 'staging' | 'dev' | 'unknown';
  envEvidence: string;
  highRisk: boolean;
  riskLabels: string[];
  sideEffects: string;
  backupPlan: string;
  proposedAction: string;
  stopReason: string;
}

function extractLineByPatterns(texts: string[], patterns: RegExp[]): string {
  for (const raw of texts) {
    if (!raw) continue;
    const lines = raw.split(/\r?\n/);
    for (const line of lines) {
      const cleaned = line.replace(/^[-*•\d.)\s]+/, '').trim();
      if (!cleaned) continue;
      for (const re of patterns) {
        const m = cleaned.match(re);
        if (m && m[1] && m[1].trim()) {
          return m[1].trim();
        }
      }
    }
  }
  return '';
}

export function extractApprovalSnapshot(task: Task): ApprovalSnapshot {
  const brief = task.decision_brief || {};
  const envInfo = resolveDetectedEnv(task);
  const labels = task.labels || [];
  const riskLabels = labels.filter((l) => l.startsWith('risk:') || l === 'severity:critical');
  const highRisk = envInfo.env === 'prod' || riskLabels.length > 0;
  const fallbackSources = [task.automation_note || '', task.description || ''];

  const sideEffects =
    (brief.side_effects || '').trim() ||
    extractLineByPatterns(fallbackSources, [
      /^(?:副作用|サイドエフェクト|影響範囲?|破壊的変更|リスク|side[_\s-]?effects?|impact|breaking)\s*[:：]\s*(.+)$/i,
    ]) ||
    (riskLabels.length > 0 ? riskLabels.join(', ') : '');

  const backupPlan =
    (brief.backup_plan || '').trim() ||
    extractLineByPatterns(fallbackSources, [
      /^(?:バックアップ|戻し手順|切り戻し|ロールバック|backup(?:\s*plan)?|rollback|revert)\s*[:：]\s*(.+)$/i,
    ]);

  const proposedAction =
    (brief.proposed_action || '').trim() ||
    extractLineByPatterns(fallbackSources, [
      /^(?:対応案|推奨アクション|作業内容|変更案|解決策|提案|proposed[_\s-]?action|action|plan)\s*[:：]\s*(.+)$/i,
    ]) ||
    (brief.summary || '').trim();

  return {
    env: envInfo.env,
    envEvidence: (envInfo.evidence || '').trim(),
    highRisk,
    riskLabels,
    sideEffects,
    backupPlan,
    proposedAction,
    stopReason: (brief.stop_reason || '').trim(),
  };
}

export const GATE_CONDITION_CHIPS: { label: string; expr: string; desc: string }[] = [
  {
    label: '本番・環境不明',
    expr: '!(\"env:dev\" in labels || \"env:staging\" in labels)',
    desc: '非本番と未特定なら停止 (Fail-Closed)',
  },
  { label: 'env:prod', expr: '"env:prod" in labels', desc: '本番と特定済' },
  { label: 'risk:breaking', expr: '"risk:breaking" in labels', desc: '破壊的変更' },
  { label: 'risk:data-migration', expr: '"risk:data-migration" in labels', desc: 'DB移行あり' },
  { label: 'risk:downtime', expr: '"risk:downtime" in labels', desc: '停止を伴う' },
  { label: 'severity:critical', expr: '"severity:critical" in labels', desc: '深刻度Critical' },
];
