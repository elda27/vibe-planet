import { useEffect, useMemo, useState } from 'react';
import {
  AlertTriangle,
  CheckCheck,
  CheckSquare,
  Lightbulb,
  Plus,
  ShieldAlert,
  X,
  Zap,
} from 'lucide-react';
import {
  BatchApprovePlaybookResponse,
  KanbanWorkspace,
  Project,
  Task,
  apiFetch,
} from '../api/client';
import {
  deriveTaskConditionPreview,
  extractApprovalSnapshot,
  isExplicitLowRiskTask,
  resolveTaskPlaybook,
} from '../utils/playbooks';

interface Props {
  open: boolean;
  workspace: KanbanWorkspace | null;
  tasks: Task[];
  projects: Project[];
  onClose: () => void;
  onApproved: (res: BatchApprovePlaybookResponse) => void;
}

export function KanbanBatchDecisionModal({
  open,
  workspace,
  tasks,
  projects,
  onClose,
  onApproved,
}: Props) {
  const [selectedIds, setSelectedIds] = useState<string[]>([]);
  const [promoteAutoRule, setPromoteAutoRule] = useState(false);
  const [addCheck, setAddCheck] = useState('');
  const [note, setNote] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [err, setErr] = useState('');

  const projectById = useMemo(() => new Map(projects.map((p) => [p.id, p])), [projects]);

  const reviewTasks = useMemo(
    () =>
      tasks.filter(
        (t) =>
          t.status === 'in_review' ||
          t.playbook_gate_state === 'waiting_approval' ||
          t.agent_status === 'waiting_permission'
      ),
    [tasks]
  );

  useEffect(() => {
    if (!open) return;
    setSelectedIds([]);
    setPromoteAutoRule(false);
    setAddCheck('');
    setNote('');
    setErr('');
  }, [open]);

  const selectedTasks = useMemo(
    () => reviewTasks.filter((t) => selectedIds.includes(t.id)),
    [reviewTasks, selectedIds]
  );

  const autoRulePreview = useMemo(() => {
    if (selectedTasks.length === 0) return '';
    return deriveTaskConditionPreview(selectedTasks[0].labels);
  }, [selectedTasks]);

  if (!open || !workspace) return null;

  const toggleId = (id: string) => {
    setSelectedIds((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]));
  };

  const selectLowRiskOnly = () => {
    const safe = reviewTasks.filter((t) => isExplicitLowRiskTask(t)).map((t) => t.id);
    setSelectedIds(safe);
  };

  const handleSubmit = async () => {
    if (selectedIds.length === 0) return;
    setSubmitting(true);
    setErr('');
    try {
      const res = await apiFetch<BatchApprovePlaybookResponse>(
        `/api/v1/kanban/workspaces/${workspace.id}/playbooks/batch-approve`,
        {
          method: 'POST',
          body: JSON.stringify({
            task_ids: selectedIds,
            promote_auto_rule: promoteAutoRule,
            add_check: addCheck.trim(),
            note: note.trim(),
          }),
        }
      );
      onApproved(res);
      onClose();
    } catch (e: any) {
      setErr(e?.message || '一括承認に失敗しました');
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 bg-black/70 flex items-center justify-center p-4"
      onClick={onClose}
    >
      <div
        data-testid="kanban-batch-decision-modal"
        onClick={(e) => e.stopPropagation()}
        className="w-full max-w-5xl max-h-[90vh] bg-slate-900 border border-slate-700 rounded-2xl shadow-2xl flex flex-col overflow-hidden"
      >
        {/* Header */}
        <div className="flex items-center justify-between gap-2 px-5 py-3.5 border-b border-slate-800">
          <div>
            <div className="flex items-center gap-2">
              <CheckCheck className="w-4 h-4 text-amber-400" />
              <h3 className="text-sm font-semibold text-white">
                まとめて判断（確認・承認キュー）— {reviewTasks.length}件
              </h3>
            </div>
            <p className="text-[11px] text-slate-400 mt-0.5">
              複数の脆弱性・変更案件の副作用・バックアップ・停止理由を一覧比較し、一括承認と同時に Playbook を育てられます
            </p>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="p-1.5 rounded-lg text-slate-400 hover:text-white hover:bg-slate-800"
            aria-label="閉じる"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        {/* Quick Select Toolbar */}
        <div className="flex flex-wrap items-center justify-between gap-2 px-5 py-2.5 bg-slate-950/60 border-b border-slate-800 text-xs">
          <div className="flex items-center gap-2">
            <button
              type="button"
              data-testid="batch-select-low-risk-btn"
              onClick={selectLowRiskOnly}
              title="コード解析で非本番 (dev/staging) と特定済かつ高リスクラベル無しのタスクのみ選択（環境不明は除外）"
              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-md bg-emerald-500/15 hover:bg-emerald-500/25 border border-emerald-500/35 text-emerald-200 text-[11px]"
            >
              <Zap className="w-3 h-3" />
              低リスクのみ選択 (非本番特定済・非破壊)
            </button>
            <button
              type="button"
              onClick={() => setSelectedIds(reviewTasks.map((t) => t.id))}
              className="px-2 py-1 rounded-md bg-slate-800 hover:bg-slate-700 text-slate-200 text-[11px]"
            >
              すべて選択
            </button>
            <button
              type="button"
              onClick={() => setSelectedIds([])}
              className="px-2 py-1 rounded-md text-slate-400 hover:text-slate-200 text-[11px]"
            >
              選択解除
            </button>
          </div>
          <span className="text-[11px] font-mono text-indigo-300">
            選択中: {selectedIds.length} / {reviewTasks.length} 件
          </span>
        </div>

        {/* Comparison Table */}
        <div className="flex-1 overflow-auto p-4">
          {err && (
            <div className="mb-3 p-2.5 rounded-lg bg-rose-500/10 border border-rose-500/35 text-rose-200 text-xs">
              {err}
            </div>
          )}
          {reviewTasks.length === 0 ? (
            <div className="p-10 text-center text-slate-500 text-xs">
              現在、承認・確認待ちのタスクはありません。
            </div>
          ) : (
            <div className="overflow-x-auto rounded-xl border border-slate-800">
              <table className="w-full text-left border-collapse text-xs">
                <thead>
                  <tr className="bg-slate-950 text-[11px] text-slate-400 border-b border-slate-800">
                    <th className="p-2.5 w-10 text-center">選択</th>
                    <th className="p-2.5">タスク / Playbook ステップ</th>
                    <th className="p-2.5">副作用・リスク</th>
                    <th className="p-2.5">バックアップ / 戻し手順</th>
                    <th className="p-2.5">停止理由 / 推奨アクション</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-800/80">
                  {reviewTasks.map((tk) => {
                    const checked = selectedIds.includes(tk.id);
                    const proj = projectById.get(tk.project_id);
                    const resolved = resolveTaskPlaybook(tk, workspace.playbooks, proj);
                    const snap = extractApprovalSnapshot(tk);
                    const highRisk = snap.highRisk;
                    return (
                      <tr
                        key={tk.id}
                        onClick={() => toggleId(tk.id)}
                        className={`cursor-pointer transition ${
                          checked ? 'bg-indigo-600/15' : 'hover:bg-slate-800/40'
                        }`}
                      >
                        <td className="p-2.5 text-center align-top" onClick={(e) => e.stopPropagation()}>
                          <input
                            type="checkbox"
                            data-testid={`batch-select-${tk.id}`}
                            checked={checked}
                            onChange={() => toggleId(tk.id)}
                            className="mt-1 rounded border-slate-600"
                          />
                        </td>
                        <td className="p-2.5 align-top max-w-xs">
                          <div className="font-medium text-slate-100">{tk.title}</div>
                          {resolved && (
                            <div className="text-[10px] text-indigo-300 mt-0.5 font-mono">
                              {resolved.playbook.name} · STEP {resolved.stepIndex + 1}/{resolved.totalSteps}{' '}
                              ({resolved.currentStep?.name})
                            </div>
                          )}
                          <div className="flex flex-wrap gap-1 mt-1">
                            {(tk.labels || []).map((l) => (
                              <span
                                key={l}
                                className={`text-[10px] px-1.5 py-0.5 rounded border ${
                                  l === 'env:prod' || l.startsWith('risk:') || l === 'severity:critical'
                                    ? 'bg-rose-500/15 border-rose-500/35 text-rose-200'
                                    : 'bg-slate-800 border-slate-700 text-slate-300'
                                }`}
                              >
                                {l}
                              </span>
                            ))}
                          </div>
                        </td>
                        <td className="p-2.5 align-top text-slate-300 max-w-[220px]">
                          <div className="flex flex-wrap items-center gap-1 mb-1">
                            {snap.env === 'prod' ? (
                              <span className="inline-flex items-center gap-0.5 text-[10px] px-1.5 py-0.5 rounded bg-rose-500/20 border border-rose-500/40 text-rose-200 font-medium">
                                <ShieldAlert className="w-3 h-3" /> 本番特定
                              </span>
                            ) : snap.env === 'unknown' ? (
                              <span className="inline-flex items-center gap-0.5 text-[10px] px-1.5 py-0.5 rounded bg-amber-500/20 border border-amber-500/40 text-amber-200 font-medium">
                                <AlertTriangle className="w-3 h-3" /> 環境不明 (要確認)
                              </span>
                            ) : (
                              <span className="inline-flex items-center gap-0.5 text-[10px] px-1.5 py-0.5 rounded bg-emerald-500/15 border border-emerald-500/35 text-emerald-200">
                                {snap.env} 特定済
                              </span>
                            )}
                            {highRisk && snap.env !== 'prod' && (
                              <span className="inline-flex items-center gap-0.5 text-[10px] text-rose-300 font-medium">
                                <ShieldAlert className="w-3 h-3" /> 高リスク
                              </span>
                            )}
                          </div>
                          {snap.envEvidence && (
                            <div className="text-[10px] text-slate-400 font-mono mb-1 truncate" title={snap.envEvidence}>
                              根拠: {snap.envEvidence}
                            </div>
                          )}
                          <div className="text-[11px] leading-snug">
                            {snap.sideEffects || '（未確認）'}
                          </div>
                        </td>
                        <td className="p-2.5 align-top text-slate-300 max-w-[200px]">
                          <div className="text-[11px] leading-snug">
                            {snap.backupPlan || '（未確認）'}
                          </div>
                        </td>
                        <td className="p-2.5 align-top max-w-[220px]">
                          {(snap.stopReason || resolved?.gateEval?.reason) && (
                            <div className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-amber-500/15 border border-amber-500/30 text-amber-200 text-[10px] mb-1">
                              <AlertTriangle className="w-2.5 h-2.5 shrink-0" />
                              {snap.stopReason || resolved?.gateEval?.reason}
                            </div>
                          )}
                          <div className="text-[11px] text-slate-300 leading-snug">
                            {snap.proposedAction || tk.automation_note || tk.description || '—'}
                          </div>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </div>

        {/* Grow Playbook + Submit Footer */}
        <div className="px-5 py-3.5 bg-slate-950/90 border-t border-slate-800 space-y-3">
          <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
            <label className="flex items-start gap-2 p-2.5 rounded-xl bg-emerald-500/10 border border-emerald-500/30 cursor-pointer">
              <input
                type="checkbox"
                data-testid="batch-promote-auto-checkbox"
                checked={promoteAutoRule}
                onChange={(e) => setPromoteAutoRule(e.target.checked)}
                className="mt-0.5 rounded border-emerald-500"
              />
              <div className="min-w-0">
                <div className="text-xs font-medium text-emerald-200 flex items-center gap-1">
                  <Lightbulb className="w-3.5 h-3.5 text-emerald-400" />
                  次回から同条件を「⚡ 自動通過」に昇格する
                </div>
                {autoRulePreview && (
                  <div className="text-[10px] font-mono text-emerald-300/80 mt-0.5 truncate">
                    追加ルール: {autoRulePreview}
                  </div>
                )}
              </div>
            </label>

            <div className="space-y-1">
              <label className="text-[11px] text-slate-400 flex items-center gap-1">
                <Plus className="w-3 h-3 text-indigo-400" />
                次回から AI に追加確認させたい項目（Playbook に追記・任意）
              </label>
              <input
                data-testid="batch-add-check-input"
                value={addCheck}
                onChange={(e) => setAddCheck(e.target.value)}
                placeholder="例: テスト全件パスとロールバック手順を確認"
                className="w-full bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs text-slate-100"
              />
            </div>
          </div>

          <div className="flex flex-wrap items-center justify-between gap-2">
            <input
              value={note}
              onChange={(e) => setNote(e.target.value)}
              placeholder="承認メモ（任意）"
              className="flex-1 min-w-[200px] bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs text-slate-100"
            />
            <div className="flex items-center gap-2">
              <button
                type="button"
                onClick={onClose}
                className="px-3 py-1.5 rounded-lg text-xs text-slate-400 hover:text-white"
              >
                キャンセル
              </button>
              <button
                type="button"
                data-testid="batch-approve-submit"
                disabled={submitting || selectedIds.length === 0}
                onClick={handleSubmit}
                className="inline-flex items-center gap-1.5 px-4 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 disabled:opacity-40 text-white text-xs font-medium"
              >
                <CheckSquare className="w-3.5 h-3.5" />
                {submitting
                  ? '承認処理中...'
                  : `選択した ${selectedIds.length} 件を承認して次ステップへ`}
              </button>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
