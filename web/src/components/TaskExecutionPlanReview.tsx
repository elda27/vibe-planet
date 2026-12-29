import { useEffect, useMemo, useState } from 'react';
import {
  AlertTriangle,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  ChevronUp,
  ClipboardCheck,
  HelpCircle,
  Lightbulb,
  MessageSquare,
  RotateCcw,
  Search,
  ShieldAlert,
  ShieldCheck,
  Sparkles,
  Terminal,
  X,
  XCircle,
} from 'lucide-react';
import {
  KanbanPlaybook,
  KanbanWorkspace,
  Task,
  TaskDecisionQuestion,
  apiFetch,
} from '../api/client';
import { deriveTaskConditionPreview, extractApprovalSnapshot } from '../utils/playbooks';

interface Props {
  task: Task;
  workspaceId: string;
  playbook?: KanbanPlaybook | null;
  onApproved: (updatedWorkspace?: KanbanWorkspace, summary?: string) => void;
  onDiscussMore?: (suggestedPrompt: string) => void;
  onRequestRevision?: (promptText: string) => Promise<void> | void;
  onReject?: () => Promise<void> | void;
}

function useIsMobileViewport(): boolean {
  const [isMobile, setIsMobile] = useState(() =>
    typeof window !== 'undefined' && typeof window.matchMedia === 'function'
      ? window.matchMedia('(max-width: 639px)').matches
      : false
  );

  useEffect(() => {
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return;
    const mq = window.matchMedia('(max-width: 639px)');
    const onChange = (e: MediaQueryListEvent) => setIsMobile(e.matches);
    setIsMobile(mq.matches);
    mq.addEventListener('change', onChange);
    return () => mq.removeEventListener('change', onChange);
  }, []);

  return isMobile;
}

export function TaskExecutionPlanReview({
  task,
  workspaceId,
  playbook,
  onApproved,
  onDiscussMore,
  onRequestRevision,
  onReject,
}: Props) {
  const isMobile = useIsMobileViewport();
  const snap = useMemo(() => extractApprovalSnapshot(task), [task]);
  const isReviewNeeded =
    task.status === 'in_review' ||
    task.playbook_gate_state === 'waiting_approval' ||
    task.agent_status === 'waiting_permission';

  const aiQuestions = useMemo<TaskDecisionQuestion[]>(() => {
    const raw = task.decision_brief?.questions;
    if (!Array.isArray(raw)) return [];
    return raw.filter((q) => q && q.title && Array.isArray(q.options) && q.options.length > 0);
  }, [task.decision_brief?.questions]);

  const hasAIQuestions = aiQuestions.length > 0;

  const questions = useMemo<TaskDecisionQuestion[]>(() => {
    if (hasAIQuestions) return aiQuestions;
    const fallback: TaskDecisionQuestion[] = [];
    if (snap.env === 'unknown') {
      fallback.push({
        id: 'env',
        title: '対象環境の扱い（コード解析で未特定）',
        context: 'コード解析で本番か検証かを特定できていません。',
        options: [
          {
            id: 'treat_prod',
            label: '本番相当として慎重に進める',
            description: '安全側で扱い、反映・適用前に必ず再確認を挟みます',
            recommended: true,
          },
          {
            id: 'treat_dev',
            label: '検証環境 (dev) として扱う',
            description: '非本番として標準フローで進めます',
          },
        ],
      });
    }
    fallback.push({
      id: 'scope',
      title: 'Approve 後に AI が進める範囲（どこで止めるか）',
      options: [
        {
          id: 'plan_only',
          label: 'まずは具体的な調査・バックアップ手順の作成のみ（コード変更はまだしない）',
          description: 'ファイル編集や適用は行わず、具体的なコマンド・手順・選択肢を作成して再確認します',
          recommended: !snap.backupPlan || snap.env === 'unknown',
        },
        {
          id: 'pr_only',
          label: '隔離 Worktree で修正・テスト・PR 作成まで（マージ・反映前に停止）',
          description: 'メインブランチや本番環境は書き換えず、差分レビューで必ず止めます',
          recommended: Boolean(snap.backupPlan && snap.env !== 'unknown'),
        },
      ],
    });
    return fallback;
  }, [hasAIQuestions, aiQuestions, snap.env, snap.backupPlan]);

  // Collapsed by default to a compact 1-line dock bar (matching ChatReviewPanel)
  const [expanded, setExpanded] = useState(false);
  const [answers, setAnswers] = useState<Record<string, string>>({});
  const [decisionNote, setDecisionNote] = useState('');
  const [promoteAuto, setPromoteAuto] = useState(false);
  const [confirmReject, setConfirmReject] = useState(false);
  const [busyAction, setBusyAction] = useState<'' | 'approve' | 'revise' | 'reject'>('');
  const [err, setErr] = useState('');

  useEffect(() => {
    setExpanded(false);
    setConfirmReject(false);
    setDecisionNote('');
    setErr('');
  }, [task.id]);

  useEffect(() => {
    const defaults: Record<string, string> = {};
    for (const q of questions) {
      defaults[q.id] = q.options.find((o) => o.recommended)?.id || q.options[0]?.id || '';
    }
    setAnswers(defaults);
    setPromoteAuto(false);
    setErr('');
  }, [task.id, questions]);

  const autoRulePreview = useMemo(() => deriveTaskConditionPreview(task.labels), [task.labels]);

  const chosenSummaryLines = useMemo(() => {
    return questions
      .map((q) => {
        const picked = q.options.find((o) => o.id === answers[q.id]);
        if (!picked) return '';
        const cmd = picked.command ? ` [cmd: ${picked.command}]` : '';
        return `${q.title}: ${picked.label}${cmd}`;
      })
      .filter(Boolean);
  }, [questions, answers]);

  const executionBoundaryText = useMemo(() => {
    const pickedSummaries = questions
      .map((q) => {
        const picked = q.options.find((o) => o.id === answers[q.id]);
        if (!picked) return '';
        return picked.command ? `${picked.label}（実行予定: ${picked.command}）` : picked.label;
      })
      .filter(Boolean);
    if (pickedSummaries.length === 0) {
      return '次のステップへ進みます（異常時は needs_attention で停止）。';
    }
    return pickedSummaries.join(' ／ ');
  }, [questions, answers]);

  const compactSummaryText = useMemo(() => {
    return (
      snap.stopReason ||
      snap.proposedAction ||
      task.automation_note ||
      (hasAIQuestions ? `${questions.length}件の確認事項あり` : '承認・別方針を選択')
    );
  }, [snap.stopReason, snap.proposedAction, task.automation_note, hasAIQuestions, questions.length]);

  const handleApprove = async () => {
    if (busyAction) return;
    setBusyAction('approve');
    setErr('');
    try {
      const noteParts = [...chosenSummaryLines];
      if (decisionNote.trim()) {
        noteParts.push(`メモ: ${decisionNote.trim()}`);
      }
      const chosenNotes = noteParts.join(' / ');

      if (workspaceId) {
        const res = await apiFetch<{
          approved_count: number;
          workspace?: KanbanWorkspace;
        }>(`/api/v1/kanban/workspaces/${workspaceId}/playbooks/batch-approve`, {
          method: 'POST',
          body: JSON.stringify({
            task_ids: [task.id],
            promote_auto_rule: promoteAuto,
            note: chosenNotes,
          }),
        });
        setExpanded(false);
        onApproved(res?.workspace, chosenNotes);
      } else {
        setExpanded(false);
        onApproved(undefined, chosenNotes);
      }
    } catch (e: any) {
      setErr(e?.message || '承認に失敗しました');
    } finally {
      setBusyAction('');
    }
  };

  const handleRequestRevision = async () => {
    if (!onRequestRevision || busyAction) return;
    setBusyAction('revise');
    setErr('');
    try {
      const lines: string[] = ['承認はせず、以下の方針・修正内容でやり直してください。'];
      if (chosenSummaryLines.length > 0) {
        lines.push('', '選択した方針:', ...chosenSummaryLines.map((s) => `- ${s}`));
      }
      if (decisionNote.trim()) {
        lines.push('', `追加指示: ${decisionNote.trim()}`);
      }
      await onRequestRevision(lines.join('\n'));
      setDecisionNote('');
      setExpanded(false);
    } catch (e: any) {
      setErr(e?.message || '差し戻し指示の送信に失敗しました');
    } finally {
      setBusyAction('');
    }
  };

  const handleReject = async () => {
    if (!onReject || busyAction) return;
    setBusyAction('reject');
    setErr('');
    try {
      await onReject();
      setConfirmReject(false);
      setExpanded(false);
    } catch (e: any) {
      setErr(e?.message || '否認処理に失敗しました');
    } finally {
      setBusyAction('');
    }
  };

  const handleDiscussPrompt = (promptText: string) => {
    setExpanded(false);
    onDiscussMore?.(promptText);
  };

  const renderEnvBadge = () => {
    if (snap.env === 'prod') {
      return (
        <span className="inline-flex items-center gap-0.5 text-[10px] px-1.5 py-0.2 rounded-full bg-rose-500/20 border border-rose-500/40 text-rose-200 font-medium shrink-0">
          <ShieldAlert className="w-2.5 h-2.5" /> 本番特定
        </span>
      );
    }
    if (snap.env === 'unknown') {
      return (
        <span className="inline-flex items-center gap-0.5 text-[10px] px-1.5 py-0.2 rounded-full bg-amber-500/20 border border-amber-500/40 text-amber-200 font-medium shrink-0">
          <AlertTriangle className="w-2.5 h-2.5" /> 環境不明
        </span>
      );
    }
    return (
      <span className="inline-flex items-center gap-0.5 text-[10px] px-1.5 py-0.2 rounded-full bg-emerald-500/15 border border-emerald-500/35 text-emerald-200 shrink-0">
        {snap.env} 特定済
      </span>
    );
  };

  const hasVerifiedFacts = Boolean(snap.sideEffects || snap.backupPlan || snap.envEvidence);

  const renderBodyContent = () => (
    <div className="divide-y divide-slate-800/80 text-xs">
      {/* 1. Plan Summary */}
      <div className="p-3.5 space-y-1.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-1.5 text-xs font-semibold text-white">
            <ClipboardCheck className="w-4 h-4 text-amber-400 shrink-0" />
            <span>承認・方針選択</span>
          </div>
          <div className="flex items-center gap-1.5">
            {renderEnvBadge()}
            {snap.stopReason && (
              <span className="text-[10px] px-2 py-0.5 rounded-full bg-amber-500/15 border border-amber-500/30 text-amber-200">
                {snap.stopReason}
              </span>
            )}
          </div>
        </div>
        <p className="text-xs text-slate-200 leading-relaxed">
          {snap.proposedAction || task.automation_note || task.description || task.title}
        </p>
      </div>

      {/* 2. Verified Facts (only rendered when concrete analysis data exists) */}
      {hasVerifiedFacts && (
        <div className="p-3.5 space-y-2 bg-slate-950/40">
          <div className="text-[11px] font-semibold text-slate-300">確認済みの前提・リスク</div>
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-2 text-[11px]">
            {snap.sideEffects && (
              <div className="p-2.5 rounded-lg bg-slate-900/90 border border-slate-800">
                <div className="text-[10px] text-slate-400 mb-0.5">副作用・リスク</div>
                <div className="text-slate-100">{snap.sideEffects}</div>
              </div>
            )}
            {snap.backupPlan && (
              <div className="p-2.5 rounded-lg bg-slate-900/90 border border-slate-800">
                <div className="text-[10px] text-slate-400 mb-0.5">バックアップ・戻し手順</div>
                <div className="text-slate-100">{snap.backupPlan}</div>
              </div>
            )}
          </div>
          {snap.envEvidence && (
            <div className="text-[10px] text-slate-400 font-mono">
              環境特定の根拠: {snap.envEvidence}
            </div>
          )}
        </div>
      )}

      {/* 3. Dynamic AI-generated Ask Cards */}
      {isReviewNeeded && (
        <div data-testid="plan-ask-questions" className="p-3.5 space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-1.5 text-[11px] font-semibold text-amber-200">
              <HelpCircle className="w-3.5 h-3.5 text-amber-400 shrink-0" />
              <span>
                選択肢（{hasAIQuestions ? 'AI がこのタスク用に生成' : '方針・進め方'}）
              </span>
            </div>
            {!hasAIQuestions && onDiscussMore && (
              <button
                type="button"
                data-testid="plan-generate-questions-btn"
                onClick={() =>
                  handleDiscussPrompt(
                    'このタスクのコード・設定を解析して、具体的なバックアップコマンド・副作用・判断ポイントを decision_brief.questions として整理してください（まだ適用はしないでください）。'
                  )
                }
                className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-indigo-500/15 hover:bg-indigo-500/25 border border-indigo-500/35 text-indigo-200 text-[10px] font-medium"
              >
                <Sparkles className="w-3 h-3" />
                AI に具体的な手順・選択肢を作らせる
              </button>
            )}
          </div>

          <div className="space-y-3">
            {questions.map((q, qIdx) => (
              <div key={q.id} className="space-y-1.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="text-[11px] font-medium text-slate-100">
                    Q{qIdx + 1}. {q.title}
                  </div>
                  {onDiscussMore && (
                    <button
                      type="button"
                      data-testid={`plan-ask-dig-deeper-${q.id}`}
                      onClick={() =>
                        handleDiscussPrompt(
                          `「${q.title}」について深掘りしたいです。具体的な実行コマンド・対象ファイル/リソース・副作用・切り戻し手順を詳しく教えてください（まだ適用はしないでください）。`
                        )
                      }
                      className="inline-flex items-center gap-1 px-2 py-0.5 rounded bg-slate-800 hover:bg-slate-700 border border-slate-700 text-[10px] text-indigo-200 transition"
                      title="この項目について AI に具体的な手順やコマンドを深掘り質問する"
                    >
                      <Search className="w-2.5 h-2.5" />
                      深掘り（具体的には？）
                    </button>
                  )}
                </div>
                {q.context && <p className="text-[10px] text-slate-400">{q.context}</p>}
                <div className="space-y-1.5">
                  {q.options.map((opt) => {
                    const selected = answers[q.id] === opt.id;
                    return (
                      <button
                        key={opt.id}
                        type="button"
                        data-testid={`plan-ask-opt-${q.id}-${opt.id}`}
                        onClick={() => setAnswers((prev) => ({ ...prev, [q.id]: opt.id }))}
                        className={`w-full text-left p-2.5 rounded-lg border transition flex items-start gap-2.5 ${
                          selected
                            ? 'bg-indigo-600/15 border-indigo-400/70 text-white'
                            : 'bg-slate-950/60 border-slate-800 text-slate-300 hover:border-slate-700'
                        }`}
                      >
                        <span
                          className={`mt-0.5 w-3.5 h-3.5 rounded-full border flex items-center justify-center shrink-0 ${
                            selected ? 'border-indigo-400 bg-indigo-500' : 'border-slate-600'
                          }`}
                        >
                          {selected && <span className="w-1.5 h-1.5 rounded-full bg-white" />}
                        </span>
                        <div className="min-w-0 flex-1 space-y-1">
                          <div className="flex flex-wrap items-center gap-1.5 text-xs font-medium">
                            <span>{opt.label}</span>
                            {opt.recommended && (
                              <span className="text-[9px] px-1.5 py-0.5 rounded bg-indigo-500/20 text-indigo-200 border border-indigo-500/35">
                                推奨
                              </span>
                            )}
                          </div>
                          {opt.description && (
                            <div className="text-[10px] text-slate-400 leading-snug">
                              {opt.description}
                            </div>
                          )}
                          {opt.command && (
                            <div className="flex items-start gap-1.5 px-2 py-1 rounded bg-slate-950 border border-slate-800/90 font-mono text-[10px] text-emerald-300 break-all">
                              <Terminal className="w-3 h-3 shrink-0 mt-0.5 text-slate-500" />
                              <span>{opt.command}</span>
                            </div>
                          )}
                        </div>
                      </button>
                    );
                  })}
                </div>
              </div>
            ))}
          </div>
        </div>
      )}

      {/* 4. Playbook Steps */}
      {playbook && playbook.steps.length > 0 && (
        <div className="p-3.5 space-y-1.5 bg-slate-950/30">
          <div className="text-[11px] font-semibold text-slate-300">
            実行フロー（{playbook.name}）
          </div>
          <ol className="space-y-1 text-[11px] text-slate-300 list-decimal list-inside">
            {playbook.steps.map((st) => (
              <li
                key={st.id}
                className={
                  st.id === task.playbook_step_id ? 'text-amber-200 font-medium' : 'text-slate-400'
                }
              >
                {st.name}
                {st.id === task.playbook_step_id && (
                  <span className="ml-1.5 text-[10px] text-amber-300">← 現在の確認地点</span>
                )}
              </li>
            ))}
          </ol>
        </div>
      )}
    </div>
  );

  const renderActionFooter = () =>
    isReviewNeeded ? (
      <div data-testid="plan-approve-footer" className="p-3.5 bg-slate-950/90 border-t border-slate-800/90 space-y-2.5 text-xs">
        {err && (
          <div className="p-2 rounded bg-rose-500/10 border border-rose-500/35 text-rose-200 text-[11px]">
            {err}
          </div>
        )}

        <div
          data-testid="plan-execution-boundary"
          className="p-2 rounded-lg bg-indigo-500/10 border border-indigo-500/30 text-[11px] text-indigo-100 flex items-start gap-2"
        >
          <ShieldCheck className="w-4 h-4 text-indigo-400 shrink-0 mt-0.5" />
          <div className="min-w-0">
            <div className="font-semibold text-indigo-200 text-[10px] mb-0.5">
              選択中の方針・実行範囲
            </div>
            <div className="leading-snug break-words">{executionBoundaryText}</div>
          </div>
        </div>

        <input
          type="text"
          data-testid="plan-decision-note-input"
          value={decisionNote}
          onChange={(e) => setDecisionNote(e.target.value)}
          placeholder="補足メモ・別方針でのやり直し指示（任意）"
          className="w-full rounded-lg bg-slate-900 border border-slate-700/90 px-2.5 py-1.5 text-xs text-slate-100 placeholder-slate-500 focus:outline-none focus:border-indigo-500"
        />

        {workspaceId && (
          <label className="flex items-start gap-2 cursor-pointer">
            <input
              type="checkbox"
              checked={promoteAuto}
              onChange={(e) => setPromoteAuto(e.target.checked)}
              className="mt-0.5 rounded border-emerald-500"
            />
            <div className="min-w-0">
              <div className="text-[11px] text-emerald-200 font-medium flex items-center gap-1">
                <Lightbulb className="w-3 h-3 text-emerald-400" />
                次回から同条件は自動通過にする
              </div>
              <div className="text-[10px] font-mono text-slate-400 truncate">{autoRulePreview}</div>
            </div>
          </label>
        )}

        <div className="flex flex-wrap items-center gap-2 pt-0.5">
          <button
            type="button"
            data-testid="plan-approve-btn"
            disabled={Boolean(busyAction)}
            onClick={handleApprove}
            className="flex-1 min-w-[140px] inline-flex items-center justify-center gap-1.5 px-3 py-2 rounded-lg bg-emerald-600 hover:bg-emerald-500 disabled:opacity-50 text-white text-xs font-semibold transition"
          >
            <CheckCircle2 className="w-3.5 h-3.5 shrink-0" />
            <span>{busyAction === 'approve' ? '承認処理中...' : '承認して進める'}</span>
          </button>

          {onRequestRevision && (
            <button
              type="button"
              data-testid="plan-revise-btn"
              disabled={Boolean(busyAction)}
              onClick={handleRequestRevision}
              className="inline-flex items-center justify-center gap-1.5 px-3 py-2 rounded-lg bg-amber-500/15 hover:bg-amber-500/25 border border-amber-500/40 disabled:opacity-50 text-amber-200 text-xs font-medium transition"
              title="承認せず、選んだ別方針やメモを AI チャットに送ってやり直させます"
            >
              <RotateCcw className="w-3.5 h-3.5 shrink-0" />
              <span>{busyAction === 'revise' ? '送信中...' : '別方針でやり直し'}</span>
            </button>
          )}

          {onReject && (
            confirmReject ? (
              <div className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg bg-rose-950/80 border border-rose-500/50 text-[11px]">
                <span className="text-rose-200 font-medium">タスクを中止しますか？</span>
                <button
                  type="button"
                  data-testid="plan-reject-confirm-btn"
                  disabled={Boolean(busyAction)}
                  onClick={handleReject}
                  className="px-2 py-0.5 rounded bg-rose-600 hover:bg-rose-500 text-white font-semibold"
                >
                  {busyAction === 'reject' ? '処理中...' : '中止する'}
                </button>
                <button
                  type="button"
                  onClick={() => setConfirmReject(false)}
                  className="px-1.5 py-0.5 text-slate-300 hover:text-white"
                >
                  取消
                </button>
              </div>
            ) : (
              <button
                type="button"
                data-testid="plan-reject-btn"
                disabled={Boolean(busyAction)}
                onClick={() => setConfirmReject(true)}
                className="inline-flex items-center justify-center gap-1.5 px-3 py-2 rounded-lg bg-rose-600/15 hover:bg-rose-600/30 border border-rose-500/35 disabled:opacity-50 text-rose-200 text-xs font-medium transition"
                title="この案を否認してタスクを中止 (cancelled) にします"
              >
                <XCircle className="w-3.5 h-3.5 shrink-0" />
                <span>否認して中止</span>
              </button>
            )
          )}

          {onDiscussMore && (
            <button
              type="button"
              data-testid="plan-discuss-more-btn"
              onClick={() =>
                handleDiscussPrompt(
                  'この対応案の前提・影響範囲・別案についてもう少しチャットで相談したいです（まだ実行はしないでください）。'
                )
              }
              className="inline-flex items-center justify-center gap-1 px-2.5 py-2 rounded-lg bg-slate-800 hover:bg-slate-700 border border-slate-700 text-slate-200 text-xs transition"
            >
              <MessageSquare className="w-3.5 h-3.5 shrink-0 text-indigo-300" />
              <span>チャットで相談</span>
            </button>
          )}
        </div>
      </div>
    ) : null;

  return (
    <>
      {/* Compact 1-line docked trigger bar (identical UX pattern to ChatReviewPanel) */}
      <div
        data-testid="task-decision-dock"
        className="shrink-0 border-t border-amber-500/30 bg-slate-900/85 px-3 sm:px-5 py-1.5"
      >
        <div className="flex items-center justify-between gap-2">
          <button
            type="button"
            data-testid="task-decision-dock-toggle"
            aria-expanded={expanded}
            onClick={() => setExpanded((v) => !v)}
            className="flex-1 min-w-0 flex items-center justify-between gap-2 py-0.5 text-xs text-slate-100 hover:text-white transition"
          >
            <span className="flex items-center gap-1.5 min-w-0">
              {isMobile ? (
                <ChevronUp
                  className={`w-3.5 h-3.5 text-amber-300 shrink-0 transition-transform ${
                    expanded ? 'rotate-180' : ''
                  }`}
                />
              ) : expanded ? (
                <ChevronDown className="w-3.5 h-3.5 text-amber-300 shrink-0" />
              ) : (
                <ChevronRight className="w-3.5 h-3.5 text-amber-300 shrink-0" />
              )}
              <ClipboardCheck className="w-3.5 h-3.5 text-amber-400 shrink-0" />
              <span className="font-semibold text-amber-100 shrink-0">承認 / 否認・方針選択</span>
              {renderEnvBadge()}
              <span className="text-[11px] text-slate-400 truncate hidden sm:inline">
                {compactSummaryText}
              </span>
            </span>
            <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-md bg-amber-500/20 border border-amber-500/40 text-amber-200 text-[10px] font-medium shrink-0">
              {expanded ? '閉じる' : '開いて選択'}
            </span>
          </button>
        </div>

        {/* Desktop inline expanded decision panel */}
        {!isMobile && expanded && (
          <div
            data-testid="task-execution-plan-review"
            className="mt-2 rounded-xl bg-slate-900 border border-slate-700/90 overflow-hidden shadow-xl flex flex-col max-h-[55vh]"
          >
            <div className="flex-1 min-h-0 overflow-y-auto">{renderBodyContent()}</div>
            <div className="shrink-0">{renderActionFooter()}</div>
          </div>
        )}
      </div>

      {/* Mobile Bottom Sheet Overlay (matching ChatReviewPanel mobile sheet) */}
      {isMobile && expanded && (
        <div
          className="fixed inset-0 z-50 bg-black/65 backdrop-blur-[2px] flex flex-col justify-end"
          onClick={() => setExpanded(false)}
        >
          <div
            data-testid="task-decision-sheet"
            role="dialog"
            aria-modal="true"
            aria-label="承認・方針選択"
            onClick={(e) => e.stopPropagation()}
            className="w-full max-h-[82dvh] flex flex-col rounded-t-2xl bg-slate-900 border-t border-slate-700/90 shadow-2xl pb-[max(0.5rem,env(safe-area-inset-bottom))]"
          >
            <div className="pt-2 pb-1 flex justify-center shrink-0">
              <span className="w-10 h-1 rounded-full bg-slate-700" />
            </div>
            <div className="px-3.5 pb-2 border-b border-slate-800 flex items-center justify-between gap-2 shrink-0">
              <div className="flex items-center gap-2 min-w-0">
                <ClipboardCheck className="w-4 h-4 text-amber-400 shrink-0" />
                <span className="text-sm font-semibold text-white truncate">承認 / 否認・方針選択</span>
              </div>
              <button
                type="button"
                onClick={() => setExpanded(false)}
                className="p-1.5 rounded-lg hover:bg-slate-800 text-slate-400 hover:text-white"
                aria-label="承認パネルを閉じる"
              >
                <X className="w-4 h-4" />
              </button>
            </div>
            <div
              data-testid="task-execution-plan-review"
              className="flex-1 min-h-0 flex flex-col overflow-hidden"
            >
              <div className="flex-1 min-h-0 overflow-y-auto">{renderBodyContent()}</div>
              <div className="shrink-0">{renderActionFooter()}</div>
            </div>
          </div>
        </div>
      )}
    </>
  );
}
