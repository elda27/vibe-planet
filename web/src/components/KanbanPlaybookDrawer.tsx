import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  ArrowRight,
  CheckCircle2,
  GitBranch,
  Hand,
  Lightbulb,
  Plus,
  Save,
  ShieldCheck,
  Sparkles,
  Trash2,
  Workflow,
  X,
  Zap,
} from 'lucide-react';
import {
  KanbanPlaybook,
  KanbanPlaybookGateMode,
  KanbanPlaybookStep,
  KanbanWorkspace,
  PlaybookPromotionSuggestion,
  Project,
  Task,
  apiFetch,
} from '../api/client';
import { GATE_CONDITION_CHIPS, simulatePlaybookOnTasks } from '../utils/playbooks';

interface Props {
  open: boolean;
  workspace: KanbanWorkspace | null;
  tasks: Task[];
  projects: Project[];
  onClose: () => void;
  onWorkspaceUpdated: (updated: KanbanWorkspace) => void;
}

function gateMeta(mode: string) {
  switch ((mode || 'auto').toLowerCase()) {
    case 'auto':
      return {
        label: '自動通過',
        short: '自動',
        badge: 'bg-emerald-500/15 border-emerald-500/40 text-emerald-300',
        icon: Zap,
      };
    case 'gate_if':
      return {
        label: '条件ゲート',
        short: '条件',
        badge: 'bg-amber-500/15 border-amber-500/40 text-amber-300',
        icon: GitBranch,
      };
    default:
      return {
        label: '常に人承認',
        short: '人承認',
        badge: 'bg-rose-500/15 border-rose-500/40 text-rose-300',
        icon: Hand,
      };
  }
}

export function KanbanPlaybookDrawer({
  open,
  workspace,
  tasks,
  projects,
  onClose,
  onWorkspaceUpdated,
}: Props) {
  const [draftPlaybooks, setDraftPlaybooks] = useState<KanbanPlaybook[]>([]);
  const [selectedPbId, setSelectedPbId] = useState<string>('');
  const [selectedStepId, setSelectedStepId] = useState<string>('');
  const [suggestions, setSuggestions] = useState<PlaybookPromotionSuggestion[]>([]);
  const [newCheckText, setNewCheckText] = useState('');
  const [newAutoPatternText, setNewAutoPatternText] = useState('');
  const [saving, setSaving] = useState(false);
  const [seeding, setSeeding] = useState(false);
  const [busySuggestionIdx, setBusySuggestionIdx] = useState<number | null>(null);
  const [notice, setNotice] = useState('');
  const [err, setErr] = useState('');

  const projectById = useMemo(() => new Map(projects.map((p) => [p.id, p])), [projects]);

  useEffect(() => {
    if (!open || !workspace) return;
    const list = (workspace.playbooks || []).map((pb) => ({
      ...pb,
      steps: (pb.steps || []).map((st) => ({
        ...st,
        required_checks: [...(st.required_checks || [])],
        auto_approve_patterns: [...(st.auto_approve_patterns || [])],
      })),
    }));
    setDraftPlaybooks(list);
    setSelectedPbId((prev) => (list.some((p) => p.id === prev) ? prev : list[0]?.id || ''));
    setNotice('');
    setErr('');
  }, [open, workspace]);

  const selectedPlaybook = useMemo(
    () => draftPlaybooks.find((p) => p.id === selectedPbId) || draftPlaybooks[0] || null,
    [draftPlaybooks, selectedPbId]
  );

  useEffect(() => {
    if (!selectedPlaybook) {
      setSelectedStepId('');
      return;
    }
    setSelectedStepId((prev) =>
      selectedPlaybook.steps.some((s) => s.id === prev) ? prev : selectedPlaybook.steps[0]?.id || ''
    );
  }, [selectedPlaybook]);

  const selectedStep = useMemo(
    () => selectedPlaybook?.steps.find((s) => s.id === selectedStepId) || selectedPlaybook?.steps[0] || null,
    [selectedPlaybook, selectedStepId]
  );

  const fetchSuggestions = useCallback(async () => {
    if (!workspace?.id) return;
    try {
      const res = await apiFetch<{ suggestions: PlaybookPromotionSuggestion[] }>(
        `/api/v1/kanban/workspaces/${workspace.id}/playbooks/suggestions`
      );
      setSuggestions(Array.isArray(res?.suggestions) ? res.suggestions : []);
    } catch {
      setSuggestions([]);
    }
  }, [workspace?.id]);

  useEffect(() => {
    if (open && workspace?.id) {
      fetchSuggestions();
    }
  }, [open, workspace?.id, fetchSuggestions]);

  const simulation = useMemo(() => {
    if (!selectedPlaybook) return { matchedTasks: 0, fullyAutoTasks: 0, humanApprovalTasks: 0 };
    return simulatePlaybookOnTasks(selectedPlaybook, tasks, projectById);
  }, [selectedPlaybook, tasks, projectById]);

  if (!open || !workspace) return null;

  const updatePlaybook = (pbId: string, updater: (pb: KanbanPlaybook) => KanbanPlaybook) => {
    setDraftPlaybooks((prev) => prev.map((pb) => (pb.id === pbId ? updater(pb) : pb)));
  };

  const updateSelectedStep = (updater: (step: KanbanPlaybookStep) => KanbanPlaybookStep) => {
    if (!selectedPlaybook || !selectedStep) return;
    updatePlaybook(selectedPlaybook.id, (pb) => ({
      ...pb,
      steps: pb.steps.map((s) => (s.id === selectedStep.id ? updater(s) : s)),
    }));
  };

  const handleSave = async () => {
    setSaving(true);
    setErr('');
    setNotice('');
    try {
      const updated = await apiFetch<KanbanWorkspace>(`/api/v1/kanban/workspaces/${workspace.id}`, {
        method: 'PUT',
        body: JSON.stringify({ playbooks: draftPlaybooks }),
      });
      onWorkspaceUpdated(updated);
      setNotice('Playbook を保存しました');
    } catch (e: any) {
      setErr(e?.message || 'Playbook の保存に失敗しました');
    } finally {
      setSaving(false);
    }
  };

  const handleSeedDefaults = async () => {
    setSeeding(true);
    setErr('');
    setNotice('');
    try {
      const res = await apiFetch<{ workspace: KanbanWorkspace; added: number }>(
        `/api/v1/kanban/workspaces/${workspace.id}/playbooks/defaults`,
        { method: 'POST', body: JSON.stringify({}) }
      );
      if (res?.workspace) {
        onWorkspaceUpdated(res.workspace);
      }
      setNotice(
        res?.added > 0
          ? `テンプレート Playbook を ${res.added} 件追加しました`
          : 'すべての標準テンプレートが登録済みです'
      );
    } catch (e: any) {
      setErr(e?.message || 'テンプレートの補完に失敗しました');
    } finally {
      setSeeding(false);
    }
  };

  const handlePromoteSuggestion = async (sug: PlaybookPromotionSuggestion, idx: number) => {
    setBusySuggestionIdx(idx);
    setErr('');
    setNotice('');
    try {
      const res = await apiFetch<{
        workspace: KanbanWorkspace;
        suggestions?: PlaybookPromotionSuggestion[];
      }>(
        `/api/v1/kanban/workspaces/${workspace.id}/playbooks/${encodeURIComponent(sug.playbook_id)}/steps/${encodeURIComponent(sug.step_id)}/learn`,
        {
          method: 'POST',
          body: JSON.stringify({ add_auto_pattern: sug.condition_cel }),
        }
      );
      if (res?.workspace) {
        onWorkspaceUpdated(res.workspace);
      }
      if (Array.isArray(res?.suggestions)) {
        setSuggestions(res.suggestions);
      } else {
        setSuggestions((prev) => prev.filter((_, i) => i !== idx));
      }
      setNotice(`「${sug.step_name}」に自動通過ルールを追加しました`);
    } catch (e: any) {
      setErr(e?.message || '自動通過ルールの昇格に失敗しました');
    } finally {
      setBusySuggestionIdx(null);
    }
  };

  const handleAddPlaybook = () => {
    const id = `pb-custom-${Date.now().toString(36).slice(-5)}`;
    const next: KanbanPlaybook = {
      id,
      name: '新規 Playbook',
      description: 'カスタム自動化ワークフロー',
      template_id: 'custom',
      match_cel: '',
      enabled: true,
      steps: [
        {
          id: 'step-investigate',
          name: '影響調査',
          gate_mode: 'auto',
          required_checks: ['影響範囲と副作用を確認'],
          target_status: 'in_progress',
        },
        {
          id: 'step-apply',
          name: '適用・承認',
          gate_mode: 'human',
          required_checks: ['実行プランを承認'],
          target_status: 'done',
        },
      ],
    };
    setDraftPlaybooks((prev) => [...prev, next]);
    setSelectedPbId(id);
    setSelectedStepId('step-investigate');
  };

  const handleAddStep = () => {
    if (!selectedPlaybook) return;
    const stepId = `step-${Date.now().toString(36).slice(-4)}`;
    const newStep: KanbanPlaybookStep = {
      id: stepId,
      name: `ステップ ${selectedPlaybook.steps.length + 1}`,
      gate_mode: 'gate_if',
      gate_cel: '!("env:dev" in labels || "env:staging" in labels) || "risk:breaking" in labels',
      required_checks: [],
      auto_approve_patterns: [],
      target_status: 'in_progress',
    };
    updatePlaybook(selectedPlaybook.id, (pb) => ({
      ...pb,
      steps: [...pb.steps, newStep],
    }));
    setSelectedStepId(stepId);
  };

  const toggleGateChip = (expr: string) => {
    if (!selectedStep) return;
    const cur = (selectedStep.gate_cel || '').trim();
    const parts = cur
      ? cur
          .split('||')
          .map((p) => p.trim())
          .filter(Boolean)
      : [];
    const exists = parts.some((p) => p === expr);
    const nextParts = exists ? parts.filter((p) => p !== expr) : [...parts, expr];
    updateSelectedStep((s) => ({
      ...s,
      gate_mode: 'gate_if',
      gate_cel: nextParts.join(' || '),
    }));
  };

  return (
    <div className="fixed inset-0 z-50 bg-black/65 flex justify-end" onClick={onClose}>
      <div
        data-testid="kanban-playbook-drawer"
        onClick={(e) => e.stopPropagation()}
        className="w-full max-w-3xl h-full bg-slate-900 border-l border-slate-800 flex flex-col shadow-2xl"
      >
        {/* Header */}
        <div className="flex items-center justify-between gap-2 px-4 py-3 border-b border-slate-800">
          <div className="min-w-0">
            <div className="flex items-center gap-2">
              <Workflow className="w-4 h-4 text-indigo-400 shrink-0" />
              <h3 className="text-sm font-semibold text-white truncate">
                Playbook（自動化ワークフロー & 承認ゲート）— {workspace.name}
              </h3>
            </div>
            <p className="text-[11px] text-slate-400 mt-0.5">
              テンプレートから始めて、承認実績をもとに「完全自動」と「人承認」の境界を育てられます
            </p>
          </div>
          <div className="flex items-center gap-1.5 shrink-0">
            <button
              type="button"
              onClick={handleSeedDefaults}
              disabled={seeding}
              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 border border-slate-700 text-xs text-slate-200 disabled:opacity-50"
            >
              <Sparkles className="w-3.5 h-3.5 text-amber-400" />
              テンプレート補完
            </button>
            <button
              type="button"
              data-testid="playbook-save-btn"
              onClick={handleSave}
              disabled={saving}
              className="inline-flex items-center gap-1 px-3 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium disabled:opacity-50"
            >
              <Save className="w-3.5 h-3.5" />
              {saving ? '保存中...' : '保存'}
            </button>
            <button
              type="button"
              data-testid="playbook-drawer-close"
              onClick={onClose}
              className="p-1.5 rounded-lg text-slate-400 hover:text-white hover:bg-slate-800"
              aria-label="閉じる"
            >
              <X className="w-4 h-4" />
            </button>
          </div>
        </div>

        <div className="flex-1 overflow-y-auto p-4 space-y-4">
          {err && (
            <div className="p-2.5 rounded-lg bg-rose-500/10 border border-rose-500/35 text-rose-200 text-xs">
              {err}
            </div>
          )}
          {notice && (
            <div className="p-2.5 rounded-lg bg-emerald-500/10 border border-emerald-500/35 text-emerald-200 text-xs">
              {notice}
            </div>
          )}

          {/* Learning Promotion Suggestions */}
          {suggestions.length > 0 && (
            <div className="rounded-xl bg-amber-500/10 border border-amber-500/35 p-3 space-y-2">
              <div className="flex items-center gap-1.5 text-xs font-semibold text-amber-200">
                <Lightbulb className="w-4 h-4 text-amber-400" />
                学習サジェスト（承認実績から自動化へ昇格できます）
              </div>
              <div className="space-y-1.5">
                {suggestions.map((sug, idx) => (
                  <div
                    key={`${sug.playbook_id}-${sug.step_id}-${idx}`}
                    data-testid={`playbook-suggestion-${idx}`}
                    className="flex flex-wrap items-center justify-between gap-2 p-2 rounded-lg bg-slate-950/70 border border-amber-500/25"
                  >
                    <div className="min-w-0">
                      <div className="text-xs text-slate-100">{sug.summary}</div>
                      <div className="text-[10px] font-mono text-amber-300/90 mt-0.5 truncate">
                        条件: {sug.condition_cel}
                      </div>
                    </div>
                    <button
                      type="button"
                      data-testid={`playbook-suggestion-promote-${idx}`}
                      disabled={busySuggestionIdx === idx}
                      onClick={() => handlePromoteSuggestion(sug, idx)}
                      className="shrink-0 inline-flex items-center gap-1 px-2.5 py-1 rounded-md bg-emerald-600 hover:bg-emerald-500 text-white text-[11px] font-medium disabled:opacity-50"
                    >
                      <Zap className="w-3 h-3" />
                      自動通過へ昇格
                    </button>
                  </div>
                ))}
              </div>
            </div>
          )}

          {/* Playbook Tabs */}
          <div className="flex flex-wrap items-center gap-1.5">
            {draftPlaybooks.map((pb) => (
              <button
                key={pb.id}
                type="button"
                data-testid={`playbook-tab-${pb.id}`}
                onClick={() => setSelectedPbId(pb.id)}
                className={`inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs border transition ${
                  selectedPlaybook?.id === pb.id
                    ? 'bg-indigo-600/20 border-indigo-500/60 text-white font-medium'
                    : 'bg-slate-950/60 border-slate-800 text-slate-300 hover:border-slate-700'
                }`}
              >
                <span
                  className={`w-1.5 h-1.5 rounded-full ${pb.enabled ? 'bg-emerald-400' : 'bg-slate-600'}`}
                />
                {pb.name}
                <span className="text-[10px] font-mono text-slate-400">({pb.steps.length})</span>
              </button>
            ))}
            <button
              type="button"
              data-testid="playbook-add-btn"
              onClick={handleAddPlaybook}
              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg text-xs border border-dashed border-slate-700 text-slate-400 hover:text-white hover:border-slate-500"
            >
              <Plus className="w-3.5 h-3.5" />
              新規 Playbook
            </button>
          </div>

          {selectedPlaybook ? (
            <div className="space-y-4">
              {/* Playbook Header & Real-time Simulation */}
              <div className="p-3 rounded-xl bg-slate-950/70 border border-slate-800 space-y-3">
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                  <div>
                    <label className="block text-[11px] text-slate-400 mb-1">Playbook 名</label>
                    <input
                      value={selectedPlaybook.name}
                      onChange={(e) =>
                        updatePlaybook(selectedPlaybook.id, (pb) => ({ ...pb, name: e.target.value }))
                      }
                      className="w-full bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs text-slate-100"
                    />
                  </div>
                  <div>
                    <label className="block text-[11px] text-slate-400 mb-1">
                      適用対象タスク条件 (CEL)
                    </label>
                    <input
                      value={selectedPlaybook.match_cel || ''}
                      onChange={(e) =>
                        updatePlaybook(selectedPlaybook.id, (pb) => ({ ...pb, match_cel: e.target.value }))
                      }
                      placeholder='例: "kind:vuln" in labels'
                      className="w-full bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs font-mono text-slate-100"
                    />
                  </div>
                </div>

                <div className="flex flex-wrap items-center justify-between gap-2 pt-2 border-t border-slate-800/80">
                  <div
                    data-testid="playbook-simulation-summary"
                    className="flex flex-wrap items-center gap-2 text-[11px]"
                  >
                    <span className="text-slate-400">現在のボードへの適用シミュレーション:</span>
                    <span className="px-2 py-0.5 rounded-full bg-slate-800 text-slate-200 font-mono">
                      対象 {simulation.matchedTasks}件
                    </span>
                    <span className="px-2 py-0.5 rounded-full bg-emerald-500/15 border border-emerald-500/35 text-emerald-300 font-mono">
                      ⚡ 完全自動 {simulation.fullyAutoTasks}件
                    </span>
                    <span className="px-2 py-0.5 rounded-full bg-amber-500/15 border border-amber-500/35 text-amber-300 font-mono">
                      ✋ 人承認 {simulation.humanApprovalTasks}件
                    </span>
                  </div>
                  <div className="flex items-center gap-2">
                    <label className="inline-flex items-center gap-1.5 text-xs text-slate-300 cursor-pointer">
                      <input
                        type="checkbox"
                        checked={selectedPlaybook.enabled}
                        onChange={(e) =>
                          updatePlaybook(selectedPlaybook.id, (pb) => ({ ...pb, enabled: e.target.checked }))
                        }
                        className="rounded border-slate-600"
                      />
                      有効
                    </label>
                    <button
                      type="button"
                      onClick={() => {
                        const rest = draftPlaybooks.filter((p) => p.id !== selectedPlaybook.id);
                        setDraftPlaybooks(rest);
                        setSelectedPbId(rest[0]?.id || '');
                      }}
                      className="p-1 text-slate-500 hover:text-rose-400"
                      title="この Playbook を削除"
                    >
                      <Trash2 className="w-3.5 h-3.5" />
                    </button>
                  </div>
                </div>
              </div>

              {/* Pipeline Visualizer */}
              <div className="space-y-2">
                <div className="flex items-center justify-between">
                  <div className="text-xs font-semibold text-slate-200">
                    ステップパイプライン & 承認ゲート（クリックして編集）
                  </div>
                  <button
                    type="button"
                    data-testid="playbook-add-step-btn"
                    onClick={handleAddStep}
                    className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-slate-800 hover:bg-slate-700 text-[11px] text-slate-200 border border-slate-700"
                  >
                    <Plus className="w-3 h-3" />
                    ステップ追加
                  </button>
                </div>

                <div className="flex items-stretch gap-1.5 overflow-x-auto pb-2">
                  {selectedPlaybook.steps.map((st, idx) => {
                    const meta = gateMeta(st.gate_mode);
                    const GateIcon = meta.icon;
                    const active = selectedStep?.id === st.id;
                    const learnedCount = st.auto_approve_patterns?.length || 0;
                    return (
                      <div key={st.id} className="flex items-center gap-1.5 shrink-0">
                        <button
                          type="button"
                          data-testid={`playbook-step-card-${st.id}`}
                          onClick={() => setSelectedStepId(st.id)}
                          className={`w-44 text-left p-2.5 rounded-xl border transition flex flex-col justify-between gap-2 ${
                            active
                              ? 'bg-indigo-600/20 border-indigo-400 shadow-lg shadow-indigo-950/40'
                              : 'bg-slate-950/70 border-slate-800 hover:border-slate-600'
                          }`}
                        >
                          <div>
                            <div className="flex items-center justify-between gap-1">
                              <span className="text-[10px] font-mono text-slate-500">STEP {idx + 1}</span>
                              <span
                                className={`inline-flex items-center gap-0.5 text-[10px] px-1.5 py-0.5 rounded-full border ${meta.badge}`}
                              >
                                <GateIcon className="w-2.5 h-2.5" />
                                {meta.short}
                              </span>
                            </div>
                            <div className="text-xs font-medium text-slate-100 mt-1 line-clamp-2">
                              {st.name}
                            </div>
                          </div>
                          <div className="flex items-center justify-between text-[10px] text-slate-400">
                            <span>チェック {st.required_checks?.length || 0}件</span>
                            {learnedCount > 0 && (
                              <span className="text-emerald-300 font-mono">学習 {learnedCount}</span>
                            )}
                          </div>
                        </button>
                        {idx < selectedPlaybook.steps.length - 1 && (
                          <ArrowRight className="w-3.5 h-3.5 text-slate-600 shrink-0" />
                        )}
                      </div>
                    );
                  })}
                </div>
              </div>

              {/* Selected Step Editor */}
              {selectedStep && (
                <div
                  data-testid="playbook-step-editor"
                  className="p-4 rounded-xl bg-slate-950/80 border border-slate-800 space-y-4"
                >
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex items-center gap-2 min-w-0 flex-1">
                      <ShieldCheck className="w-4 h-4 text-indigo-400 shrink-0" />
                      <input
                        value={selectedStep.name}
                        onChange={(e) => updateSelectedStep((s) => ({ ...s, name: e.target.value }))}
                        className="bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1 text-xs font-semibold text-white flex-1"
                      />
                    </div>
                    {selectedPlaybook.steps.length > 1 && (
                      <button
                        type="button"
                        onClick={() => {
                          updatePlaybook(selectedPlaybook.id, (pb) => ({
                            ...pb,
                            steps: pb.steps.filter((s) => s.id !== selectedStep.id),
                          }));
                        }}
                        className="text-xs text-slate-500 hover:text-rose-400 inline-flex items-center gap-1"
                      >
                        <Trash2 className="w-3.5 h-3.5" />
                        削除
                      </button>
                    )}
                  </div>

                  {/* Gate Mode 3-way Selector */}
                  <div className="space-y-2">
                    <label className="block text-[11px] font-medium text-slate-300">
                      このステップの承認ゲート（自動 vs 人確認の境界）
                    </label>
                    <div className="grid grid-cols-3 gap-2">
                      {(
                        [
                          { id: 'auto', title: '⚡ 自動通過', desc: '人に聞かず自動で次へ進む' },
                          { id: 'gate_if', title: '🔀 条件付きゲート', desc: '該当条件のみ人承認で止める' },
                          { id: 'human', title: '✋ 常に人承認', desc: '必ず確認・レビュー待ちで止める' },
                        ] as { id: KanbanPlaybookGateMode; title: string; desc: string }[]
                      ).map((opt) => (
                        <button
                          key={opt.id}
                          type="button"
                          data-testid={`step-gate-mode-${opt.id}`}
                          onClick={() => updateSelectedStep((s) => ({ ...s, gate_mode: opt.id }))}
                          className={`p-2 rounded-lg border text-left transition ${
                            selectedStep.gate_mode === opt.id
                              ? 'bg-indigo-600/20 border-indigo-400 text-white'
                              : 'bg-slate-900 border-slate-800 text-slate-400 hover:border-slate-700'
                          }`}
                        >
                          <div className="text-xs font-medium">{opt.title}</div>
                          <div className="text-[10px] opacity-80 mt-0.5">{opt.desc}</div>
                        </button>
                      ))}
                    </div>

                    {selectedStep.gate_mode === 'gate_if' && (
                      <div className="space-y-2 pt-1">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className="text-[10px] text-slate-400">人承認で止める条件チップ:</span>
                          {GATE_CONDITION_CHIPS.map((chip) => {
                            const active = (selectedStep.gate_cel || '').includes(chip.expr);
                            return (
                              <button
                                key={chip.label}
                                type="button"
                                onClick={() => toggleGateChip(chip.expr)}
                                className={`px-2 py-0.5 rounded-full text-[11px] border transition ${
                                  active
                                    ? 'bg-amber-500/20 border-amber-400 text-amber-200'
                                    : 'bg-slate-900 border-slate-700 text-slate-400 hover:text-slate-200'
                                }`}
                              >
                                {chip.label} ({chip.desc})
                              </button>
                            );
                          })}
                        </div>
                        <input
                          value={selectedStep.gate_cel || ''}
                          onChange={(e) => updateSelectedStep((s) => ({ ...s, gate_cel: e.target.value }))}
                          placeholder='CEL 条件: "env:prod" in labels || "risk:breaking" in labels'
                          className="w-full bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs font-mono text-slate-100"
                        />
                      </div>
                    )}
                  </div>

                  {/* Learned Auto-Approve Patterns */}
                  <div className="space-y-2 pt-2 border-t border-slate-800/80">
                    <div className="text-[11px] font-medium text-emerald-300">
                      学習済み・自動通過ルール（この条件に一致するタスクは人承認をスキップ）
                    </div>
                    {(selectedStep.auto_approve_patterns || []).length === 0 ? (
                      <div className="text-[11px] text-slate-500">
                        まだ自動通過ルールはありません。承認時に「次回から自動通過にする」を選ぶとここに追加されます。
                      </div>
                    ) : (
                      <div className="space-y-1">
                        {(selectedStep.auto_approve_patterns || []).map((pat, i) => (
                          <div
                            key={`${pat}-${i}`}
                            className="flex items-center justify-between gap-2 px-2.5 py-1.5 rounded-lg bg-emerald-500/10 border border-emerald-500/30 text-[11px] font-mono text-emerald-200"
                          >
                            <span className="truncate">{pat}</span>
                            <button
                              type="button"
                              onClick={() =>
                                updateSelectedStep((s) => ({
                                  ...s,
                                  auto_approve_patterns: (s.auto_approve_patterns || []).filter(
                                    (_, idx) => idx !== i
                                  ),
                                }))
                              }
                              className="text-emerald-300/70 hover:text-rose-300 shrink-0"
                              title="自動通過ルールを削除（人承認に戻す）"
                            >
                              <X className="w-3.5 h-3.5" />
                            </button>
                          </div>
                        ))}
                      </div>
                    )}
                    <div className="flex gap-1.5">
                      <input
                        value={newAutoPatternText}
                        onChange={(e) => setNewAutoPatternText(e.target.value)}
                        placeholder='手動で自動通過 CEL を追加 (例: "env:dev" in labels && !("risk:breaking" in labels))'
                        className="flex-1 bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1 text-xs font-mono text-slate-100"
                      />
                      <button
                        type="button"
                        onClick={() => {
                          const v = newAutoPatternText.trim();
                          if (!v) return;
                          updateSelectedStep((s) => ({
                            ...s,
                            auto_approve_patterns: [...(s.auto_approve_patterns || []), v],
                          }));
                          setNewAutoPatternText('');
                        }}
                        className="px-2.5 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-200 border border-slate-700"
                      >
                        追加
                      </button>
                    </div>
                  </div>

                  {/* Growing Checklist */}
                  <div className="space-y-2 pt-2 border-t border-slate-800/80">
                    <div className="text-[11px] font-medium text-slate-300">
                      AI に毎回確認させるチェック項目（使いながら追記して育てる）
                    </div>
                    <div className="space-y-1">
                      {(selectedStep.required_checks || []).map((ch, i) => (
                        <div
                          key={`${ch}-${i}`}
                          className="flex items-center justify-between gap-2 px-2.5 py-1.5 rounded-lg bg-slate-900 border border-slate-800 text-xs text-slate-200"
                        >
                          <span className="inline-flex items-center gap-1.5 min-w-0">
                            <CheckCircle2 className="w-3.5 h-3.5 text-indigo-400 shrink-0" />
                            <span className="truncate">{ch}</span>
                          </span>
                          <button
                            type="button"
                            onClick={() =>
                              updateSelectedStep((s) => ({
                                ...s,
                                required_checks: (s.required_checks || []).filter((_, idx) => idx !== i),
                              }))
                            }
                            className="text-slate-500 hover:text-rose-400 shrink-0"
                          >
                            <X className="w-3.5 h-3.5" />
                          </button>
                        </div>
                      ))}
                    </div>
                    <div className="flex gap-1.5">
                      <input
                        data-testid="playbook-new-check-input"
                        value={newCheckText}
                        onChange={(e) => setNewCheckText(e.target.value)}
                        onKeyDown={(e) => {
                          if (e.key === 'Enter') {
                            e.preventDefault();
                            const v = newCheckText.trim();
                            if (!v) return;
                            updateSelectedStep((s) => ({
                              ...s,
                              required_checks: [...(s.required_checks || []), v],
                            }));
                            setNewCheckText('');
                          }
                        }}
                        placeholder="例: DBマイグレーションのロールバック手順を確認"
                        className="flex-1 bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs text-slate-100"
                      />
                      <button
                        type="button"
                        data-testid="playbook-add-check-btn"
                        onClick={() => {
                          const v = newCheckText.trim();
                          if (!v) return;
                          updateSelectedStep((s) => ({
                            ...s,
                            required_checks: [...(s.required_checks || []), v],
                          }));
                          setNewCheckText('');
                        }}
                        className="px-3 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-200 border border-slate-700"
                      >
                        追記
                      </button>
                    </div>
                  </div>
                </div>
              )}
            </div>
          ) : (
            <div className="p-8 text-center rounded-xl border border-dashed border-slate-800 text-slate-400 text-xs space-y-2">
              <div>Playbook がまだありません。</div>
              <button
                type="button"
                onClick={handleSeedDefaults}
                className="inline-flex items-center gap-1 px-3 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs"
              >
                <Sparkles className="w-3.5 h-3.5" />
                テンプレートから作成
              </button>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
