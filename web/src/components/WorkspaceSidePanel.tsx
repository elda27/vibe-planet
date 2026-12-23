import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertTriangle,
  Bot,
  CalendarClock,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Cpu,
  Eye,
  FolderKanban,
  MoreVertical,
  Play,
  Plus,
  SlidersHorizontal,
  Trash2,
  X,
  Zap,
} from 'lucide-react';
import {
  Agent,
  KanbanColumnHook,
  KanbanScheduleRun,
  KanbanScheduleRunResponse,
  KanbanScheduleTask,
  KanbanScheduleToggleResponse,
  KanbanWorkspace,
  KanbanWorkspaceModelChoice,
  LiveEvent,
  Project,
  Task,
  apiFetch,
} from '../api/client';
import { WorkspaceModelPicker, choiceKey, formatModelChoiceLabel } from './WorkspaceModelPicker';
import { computeTaskNeedsAttention, isTerminalTaskStatus, resolveWorkspaceProjects } from '../utils/cel';
import { describeCronExpression } from '../utils/kanbanPresets';

interface Props {
  workspace: KanbanWorkspace;
  projects: Project[];
  agents: Agent[];
  tasks: Task[];
  open: boolean;
  isDesktop: boolean;
  liveEvents: LiveEvent[];
  syncGeneration?: number;
  onClose: () => void;
  onKanbanWorkspacesChange: (
    updater: KanbanWorkspace[] | ((prev: KanbanWorkspace[]) => KanbanWorkspace[])
  ) => void;
  onSelectSession: (sessionId: string) => void;
  onOpenKanban: (workspaceId: string, task?: Task) => void;
  onOpenCreateWorkspace: () => void;
  onOpenEditWorkspace: (workspace: KanbanWorkspace) => void;
  onOpenModelSettings?: () => void;
}

export function WorkspaceSidePanel({
  workspace,
  projects,
  agents,
  tasks,
  open,
  isDesktop,
  liveEvents,
  syncGeneration,
  onClose,
  onKanbanWorkspacesChange,
  onSelectSession,
  onOpenKanban,
  onOpenCreateWorkspace,
  onOpenEditWorkspace,
  onOpenModelSettings,
}: Props) {
  const [wsMenuOpen, setWsMenuOpen] = useState(false);
  const wsMenuRef = useRef<HTMLDivElement | null>(null);
  const [editingModels, setEditingModels] = useState(false);
  const [modelDraft, setModelDraft] = useState<KanbanWorkspaceModelChoice[]>([]);
  const [savingModels, setSavingModels] = useState(false);
  const [showRuns, setShowRuns] = useState(false);
  const [scheduleRuns, setScheduleRuns] = useState<KanbanScheduleRun[]>([]);
  const [busyAutoId, setBusyAutoId] = useState<string | null>(null);
  const [notice, setNotice] = useState('');
  const [error, setError] = useState('');
  const lastLiveSeqRef = useRef(0);

  const allowedModels = workspace.allowed_models || [];

  useEffect(() => {
    setEditingModels(false);
    setWsMenuOpen(false);
    setNotice('');
    setError('');
  }, [workspace.id]);

  // Close overflow menu on outside click or Escape
  useEffect(() => {
    if (!wsMenuOpen) return;
    const onPointerDown = (e: MouseEvent) => {
      if (wsMenuRef.current && !wsMenuRef.current.contains(e.target as Node)) {
        setWsMenuOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setWsMenuOpen(false);
      }
    };
    document.addEventListener('mousedown', onPointerDown);
    window.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('mousedown', onPointerDown);
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [wsMenuOpen]);

  const loadScheduleRuns = useCallback(async (wsId: string) => {
    try {
      const res = await apiFetch<{ runs: KanbanScheduleRun[] }>(
        `/api/v1/kanban/workspaces/${wsId}/schedule-runs`
      );
      setScheduleRuns(Array.isArray(res?.runs) ? res.runs : []);
    } catch {
      // ignore
    }
  }, []);

  useEffect(() => {
    loadScheduleRuns(workspace.id);
  }, [workspace.id, loadScheduleRuns]);

  useEffect(() => {
    if (!syncGeneration) return;
    loadScheduleRuns(workspace.id);
  }, [syncGeneration, workspace.id, loadScheduleRuns]);

  useEffect(() => {
    if (!liveEvents.length) return;
    let maxSeq = lastLiveSeqRef.current;
    let shouldReloadRuns = false;
    for (const ev of liveEvents) {
      if (ev.seq <= lastLiveSeqRef.current) continue;
      if (ev.seq > maxSeq) maxSeq = ev.seq;
      if (ev.type === 'schedule.run' && ev.payload?.workspace_id === workspace.id) {
        shouldReloadRuns = true;
      }
    }
    lastLiveSeqRef.current = maxSeq;
    if (shouldReloadRuns) {
      loadScheduleRuns(workspace.id);
    }
  }, [liveEvents, workspace.id, loadScheduleRuns]);

  const scopedProjects = useMemo(
    () => resolveWorkspaceProjects(workspace, projects, agents),
    [workspace, projects, agents]
  );
  const scopedProjectIds = useMemo(() => new Set(scopedProjects.map((p) => p.id)), [scopedProjects]);
  const workspaceTasks = useMemo(
    () => tasks.filter((t) => scopedProjectIds.has(t.project_id)),
    [tasks, scopedProjectIds]
  );

  const kanbanSummary = useMemo(() => {
    const attention: Task[] = [];
    const review: Task[] = [];
    let working = 0;
    for (const t of workspaceTasks) {
      const st = (t.status || '').toLowerCase();
      const as = (t.agent_status || '').toLowerCase();
      if (isTerminalTaskStatus(st)) continue;
      if (computeTaskNeedsAttention(st, as)) {
        attention.push(t);
      } else if (st === 'in_review' || st === 'plan_review' || st === 'verifying' || as === 'waiting_permission') {
        review.push(t);
      } else if (st === 'in_progress' || as === 'running') {
        working++;
      }
    }
    return {
      attention,
      review,
      working,
      handoffList: [...attention, ...review].slice(0, 4),
    };
  }, [workspaceTasks]);

  const columnTriggers = useMemo<Array<{ columnId: string; columnLabel: string; hook: KanbanColumnHook }>>(() => {
    const out: Array<{ columnId: string; columnLabel: string; hook: KanbanColumnHook }> = [];
    for (const col of workspace.columns || []) {
      for (const hk of col.hooks || []) {
        out.push({ columnId: col.id, columnLabel: col.label || col.id, hook: hk });
      }
    }
    return out;
  }, [workspace]);

  const schedules = workspace.schedules || [];
  const activeAutomationCount =
    schedules.filter((s) => s.enabled).length + columnTriggers.filter((t) => t.hook.enabled).length;
  const totalAutomationCount = schedules.length + columnTriggers.length;

  const handleSaveAllowedModels = async () => {
    setSavingModels(true);
    setError('');
    try {
      const updated = await apiFetch<KanbanWorkspace>(`/api/v1/kanban/workspaces/${workspace.id}`, {
        method: 'PUT',
        body: JSON.stringify({ allowed_models: modelDraft }),
      });
      onKanbanWorkspacesChange((prev) => prev.map((w) => (w.id === updated.id ? updated : w)));
      setEditingModels(false);
      setNotice('許可するハーネス・モデルを更新しました');
    } catch (e: any) {
      setError(e?.message || 'モデル設定の保存に失敗しました');
    } finally {
      setSavingModels(false);
    }
  };

  const handleToggleSchedule = async (sched: KanbanScheduleTask) => {
    setBusyAutoId(`sched:${sched.id}`);
    setError('');
    try {
      const res = await apiFetch<KanbanScheduleToggleResponse>(
        `/api/v1/kanban/workspaces/${workspace.id}/schedules/${encodeURIComponent(sched.id)}/toggle`,
        { method: 'POST', body: JSON.stringify({ enabled: !sched.enabled }) }
      );
      if (res.workspace) {
        onKanbanWorkspacesChange((prev) => prev.map((w) => (w.id === res.workspace.id ? res.workspace : w)));
      }
    } catch (e: any) {
      setError(e?.message || 'スケジュールの切替に失敗しました');
    } finally {
      setBusyAutoId(null);
    }
  };

  const handleRunScheduleNow = async (sched: KanbanScheduleTask) => {
    setBusyAutoId(`run:${sched.id}`);
    setError('');
    try {
      const res = await apiFetch<KanbanScheduleRunResponse>(
        `/api/v1/kanban/workspaces/${workspace.id}/schedules/${encodeURIComponent(sched.id)}/run`,
        { method: 'POST', body: JSON.stringify({}) }
      );
      if (Array.isArray(res?.runs) && res.runs.length > 0) {
        setScheduleRuns((prev) => [...res.runs, ...prev].slice(0, 30));
      }
      setNotice(`「${sched.name}」を実行しました`);
    } catch (e: any) {
      setError(e?.message || '実行に失敗しました');
    } finally {
      setBusyAutoId(null);
    }
  };

  const handleDeleteSchedule = async (sched: KanbanScheduleTask) => {
    setBusyAutoId(`del-sched:${sched.id}`);
    setError('');
    try {
      const res = await apiFetch<{ workspace: KanbanWorkspace }>(
        `/api/v1/kanban/workspaces/${workspace.id}/schedules/${encodeURIComponent(sched.id)}`,
        { method: 'DELETE' }
      );
      if (res.workspace) {
        onKanbanWorkspacesChange((prev) => prev.map((w) => (w.id === res.workspace.id ? res.workspace : w)));
      }
    } catch (e: any) {
      setError(e?.message || '削除に失敗しました');
    } finally {
      setBusyAutoId(null);
    }
  };

  const handleToggleTrigger = async (columnId: string, hook: KanbanColumnHook) => {
    setBusyAutoId(`trig:${columnId}:${hook.id}`);
    setError('');
    try {
      const res = await apiFetch<{ workspace: KanbanWorkspace }>(
        `/api/v1/kanban/workspaces/${workspace.id}/triggers/${encodeURIComponent(columnId)}/${encodeURIComponent(hook.id)}/toggle`,
        { method: 'POST', body: JSON.stringify({ enabled: !hook.enabled }) }
      );
      if (res.workspace) {
        onKanbanWorkspacesChange((prev) => prev.map((w) => (w.id === res.workspace.id ? res.workspace : w)));
      }
    } catch (e: any) {
      setError(e?.message || 'トリガーの切替に失敗しました');
    } finally {
      setBusyAutoId(null);
    }
  };

  const handleDeleteTrigger = async (columnId: string, hook: KanbanColumnHook) => {
    setBusyAutoId(`del-trig:${columnId}:${hook.id}`);
    setError('');
    try {
      const res = await apiFetch<{ workspace: KanbanWorkspace }>(
        `/api/v1/kanban/workspaces/${workspace.id}/triggers/${encodeURIComponent(columnId)}/${encodeURIComponent(hook.id)}`,
        { method: 'DELETE' }
      );
      if (res.workspace) {
        onKanbanWorkspacesChange((prev) => prev.map((w) => (w.id === res.workspace.id ? res.workspace : w)));
      }
    } catch (e: any) {
      setError(e?.message || '削除に失敗しました');
    } finally {
      setBusyAutoId(null);
    }
  };

  if (!open) return null;

  const panelHeader = (
    <div className="shrink-0 flex items-center justify-between gap-2 px-3.5 py-2.5 border-b border-slate-800/90 bg-slate-950/90">
      <div className="min-w-0 flex items-center gap-1.5">
        <Bot className="w-4 h-4 text-indigo-400 shrink-0" />
        <span className="text-xs font-semibold text-white truncate">{workspace.name}</span>
      </div>
      <div className="flex items-center gap-1 shrink-0">
        <div className="relative" ref={wsMenuRef}>
          <button
            type="button"
            data-testid="workspace-more-menu-btn"
            aria-label="Workspace メニュー"
            aria-haspopup="menu"
            aria-expanded={wsMenuOpen}
            onClick={() => setWsMenuOpen((v) => !v)}
            className={`inline-flex items-center justify-center p-1 rounded-lg border text-xs transition ${
              wsMenuOpen
                ? 'bg-indigo-600/20 border-indigo-500/50 text-indigo-200'
                : 'bg-slate-900 hover:bg-slate-800 border-slate-800 text-slate-300 hover:text-white'
            }`}
            title="Workspace メニュー（新規作成・設定など）"
          >
            <MoreVertical className="w-3.5 h-3.5" />
          </button>
          {wsMenuOpen && (
            <div
              role="menu"
              data-testid="workspace-more-menu"
              className="absolute right-0 mt-1.5 w-48 rounded-xl bg-slate-900 border border-slate-700/90 shadow-2xl py-1 z-50"
            >
              <button
                type="button"
                role="menuitem"
                data-testid="workspace-create-btn"
                onClick={() => {
                  setWsMenuOpen(false);
                  onOpenCreateWorkspace();
                }}
                className="w-full flex items-center gap-2 px-3 py-2 text-xs text-slate-200 hover:bg-slate-800 transition text-left"
              >
                <Plus className="w-3.5 h-3.5 text-indigo-400 shrink-0" />
                <span>新規 Workspace</span>
              </button>
              <button
                type="button"
                role="menuitem"
                data-testid="workspace-edit-btn"
                onClick={() => {
                  setWsMenuOpen(false);
                  onOpenEditWorkspace(workspace);
                }}
                className="w-full flex items-center gap-2 px-3 py-2 text-xs text-slate-200 hover:bg-slate-800 transition text-left"
              >
                <SlidersHorizontal className="w-3.5 h-3.5 text-slate-400 shrink-0" />
                <span>Workspace 設定</span>
              </button>
              <button
                type="button"
                role="menuitem"
                data-testid="workspace-menu-kanban-btn"
                onClick={() => {
                  setWsMenuOpen(false);
                  onOpenKanban(workspace.id);
                }}
                className="w-full flex items-center gap-2 px-3 py-2 text-xs text-slate-200 hover:bg-slate-800 transition text-left"
              >
                <FolderKanban className="w-3.5 h-3.5 text-emerald-400 shrink-0" />
                <span>カンバンを開く</span>
              </button>
            </div>
          )}
        </div>
        <button
          type="button"
          onClick={onClose}
          aria-label="Workspace パネルを閉じる"
          title="パネルを閉じる"
          className="p-1 rounded-lg text-slate-400 hover:text-white hover:bg-slate-800 transition"
        >
          <X className="w-3.5 h-3.5" />
        </button>
      </div>
    </div>
  );

  const panelBody = (
    <div className="flex-1 overflow-y-auto p-3.5 space-y-4">
      {(error || notice) && (
        <div className="space-y-1.5">
          {error && (
            <div className="px-2.5 py-1.5 rounded-lg bg-rose-500/10 border border-rose-500/35 text-[11px] text-rose-200 flex items-center justify-between gap-2">
              <span>{error}</span>
              <button type="button" onClick={() => setError('')} className="text-rose-300 hover:text-white">
                <X className="w-3 h-3" />
              </button>
            </div>
          )}
          {notice && (
            <div className="px-2.5 py-1.5 rounded-lg bg-emerald-500/10 border border-emerald-500/35 text-[11px] text-emerald-200 flex items-center justify-between gap-2">
              <span>{notice}</span>
              <button type="button" onClick={() => setNotice('')} className="text-emerald-300 hover:text-white">
                <X className="w-3 h-3" />
              </button>
            </div>
          )}
        </div>
      )}

      {/* 1. Allowed Harnesses & Models */}
      <section className="rounded-xl bg-slate-900/60 border border-slate-800 p-3 space-y-2.5">
        <div className="flex items-center justify-between gap-2">
          <div className="inline-flex items-center gap-1.5 text-xs font-semibold text-slate-200">
            <Cpu className="w-3.5 h-3.5 text-indigo-400" />
            <span>許可モデル</span>
          </div>
          {!editingModels ? (
            <button
              type="button"
              data-testid="workspace-edit-models-btn"
              onClick={() => {
                setModelDraft(allowedModels.map((m) => ({ ...m })));
                setEditingModels(true);
              }}
              className="text-[11px] text-indigo-300 hover:text-indigo-200"
            >
              変更
            </button>
          ) : (
            <button
              type="button"
              onClick={() => setEditingModels(false)}
              className="text-[11px] text-slate-400 hover:text-white"
            >
              閉じる
            </button>
          )}
        </div>

        {editingModels ? (
          <div className="space-y-2.5">
            <WorkspaceModelPicker
              agents={agents}
              value={modelDraft}
              onChange={setModelDraft}
              onOpenModelSettings={onOpenModelSettings}
              compact
            />
            <div className="flex justify-end gap-1.5">
              <button
                type="button"
                onClick={() => setEditingModels(false)}
                className="px-2.5 py-1 rounded-md text-[11px] text-slate-400 hover:text-white"
              >
                キャンセル
              </button>
              <button
                type="button"
                disabled={savingModels}
                onClick={handleSaveAllowedModels}
                className="px-3 py-1 rounded-md bg-indigo-600 hover:bg-indigo-500 text-white text-[11px] font-medium disabled:opacity-50"
              >
                {savingModels ? '保存中...' : '保存'}
              </button>
            </div>
          </div>
        ) : allowedModels.length === 0 ? (
          <div className="text-[11px] text-slate-500 leading-relaxed">
            未指定（全モデル利用可）。「変更」から AI に許可するモデルを絞れます。
          </div>
        ) : (
          <div className="flex flex-wrap gap-1.5">
            {allowedModels.map((m) => (
              <span
                key={choiceKey(m)}
                className="px-2 py-0.5 rounded-full bg-indigo-500/15 border border-indigo-500/35 text-[11px] font-mono text-indigo-200"
              >
                {formatModelChoiceLabel(m)}
              </span>
            ))}
          </div>
        )}
      </section>

      {/* 2. Active Automations (Schedules + Kanban Triggers) */}
      <section
        data-testid="workspace-automations-list"
        className="rounded-xl bg-slate-900/60 border border-slate-800 p-3 space-y-2.5"
      >
        <div className="flex items-center justify-between gap-2">
          <div className="inline-flex items-center gap-1.5 text-xs font-semibold text-slate-200">
            <Zap className="w-3.5 h-3.5 text-amber-400" />
            <span>自動化</span>
            <span className="text-[10px] font-mono px-1.5 py-0.2 rounded-full bg-slate-800 text-slate-300">
              ON {activeAutomationCount}/{totalAutomationCount}
            </span>
          </div>
          {scheduleRuns.length > 0 && (
            <button
              type="button"
              onClick={() => setShowRuns((v) => !v)}
              className="inline-flex items-center gap-0.5 text-[11px] text-slate-400 hover:text-slate-200"
            >
              {showRuns ? <ChevronDown className="w-3 h-3" /> : <ChevronRight className="w-3 h-3" />}
              履歴 ({scheduleRuns.length})
            </button>
          )}
        </div>

        {totalAutomationCount === 0 ? (
          <div className="text-[11px] text-slate-500 leading-relaxed py-2">
            まだ自動化はありません。左のチャットでやりたいことを伝えると AI が自動で設定します。
          </div>
        ) : (
          <div className="space-y-2">
            {schedules.map((sc) => {
              const busy =
                busyAutoId === `sched:${sc.id}` ||
                busyAutoId === `run:${sc.id}` ||
                busyAutoId === `del-sched:${sc.id}`;
              const scProj = sc.project_id ? projects.find((p) => p.id === sc.project_id) : undefined;
              const scAgentId = sc.agent_id || scProj?.agent_id || '';
              const scAgent = scAgentId ? agents.find((a) => a.id === scAgentId) : undefined;
              return (
                <div
                  key={`sched-${sc.id}`}
                  className={`p-2.5 rounded-lg border space-y-1.5 ${
                    sc.enabled
                      ? 'bg-slate-950/90 border-indigo-500/35'
                      : 'bg-slate-950/40 border-slate-800/80 opacity-75'
                  }`}
                >
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-1.5 text-xs font-medium text-slate-100">
                        <CalendarClock className="w-3.5 h-3.5 text-indigo-400 shrink-0" />
                        <span className="truncate">{sc.name}</span>
                      </div>
                      <div className="flex flex-wrap items-center gap-1.5 mt-1 text-[10px] text-slate-400 font-mono">
                        <span>{describeCronExpression(sc.cron_expr)}</span>
                        {scProj && (
                          <span className="px-1.5 py-0.2 rounded bg-slate-900 border border-slate-800 text-slate-200">
                            {scProj.name}
                          </span>
                        )}
                        {scAgent && (
                          <span className="px-1.5 py-0.2 rounded bg-slate-900 border border-slate-800 text-sky-300">
                            {scAgent.name}
                          </span>
                        )}
                        {(sc.provider || sc.model) && (
                          <span className="px-1.5 py-0.2 rounded bg-slate-900 border border-slate-800 text-indigo-300">
                            {sc.provider}
                            {sc.model ? `/${sc.model}` : ''}
                          </span>
                        )}
                      </div>
                    </div>

                    <button
                      type="button"
                      role="switch"
                      aria-checked={sc.enabled}
                      aria-label={`${sc.name} を切替`}
                      data-testid={`ws-schedule-toggle-${sc.id}`}
                      disabled={busy}
                      onClick={() => handleToggleSchedule(sc)}
                      className={`relative inline-flex h-4.5 w-8 shrink-0 items-center rounded-full border transition-colors ${
                        sc.enabled
                          ? 'bg-emerald-500 border-emerald-400'
                          : 'bg-slate-800 border-slate-700'
                      }`}
                    >
                      <span
                        className={`inline-block h-3 w-3 transform rounded-full bg-white transition-transform ${
                          sc.enabled ? 'translate-x-3.5' : 'translate-x-0.5'
                        }`}
                      />
                    </button>
                  </div>

                  <div className="flex items-center justify-end gap-1 pt-1 border-t border-slate-800/60">
                    <button
                      type="button"
                      data-testid={`ws-schedule-run-${sc.id}`}
                      disabled={busy}
                      onClick={() => handleRunScheduleNow(sc)}
                      className="inline-flex items-center gap-1 px-2 py-0.5 rounded bg-indigo-600/20 hover:bg-indigo-600/30 border border-indigo-500/35 text-[10px] text-indigo-200 disabled:opacity-50"
                    >
                      <Play className="w-2.5 h-2.5" />
                      今すぐ実行
                    </button>
                    <button
                      type="button"
                      data-testid={`ws-schedule-delete-${sc.id}`}
                      disabled={busy}
                      onClick={() => handleDeleteSchedule(sc)}
                      aria-label={`${sc.name} を削除`}
                      className="p-1 rounded text-slate-500 hover:text-rose-400 hover:bg-rose-950/40 disabled:opacity-50"
                    >
                      <Trash2 className="w-3 h-3" />
                    </button>
                  </div>
                </div>
              );
            })}

            {columnTriggers.map(({ columnId, columnLabel, hook }) => {
              const busy =
                busyAutoId === `trig:${columnId}:${hook.id}` ||
                busyAutoId === `del-trig:${columnId}:${hook.id}`;
              return (
                <div
                  key={`trig-${columnId}-${hook.id}`}
                  className={`p-2.5 rounded-lg border space-y-1.5 ${
                    hook.enabled
                      ? 'bg-slate-950/90 border-amber-500/35'
                      : 'bg-slate-950/40 border-slate-800/80 opacity-75'
                  }`}
                >
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-1.5 text-xs font-medium text-slate-100">
                        <Zap className="w-3.5 h-3.5 text-amber-400 shrink-0" />
                        <span className="truncate">{hook.name}</span>
                      </div>
                      <div className="flex flex-wrap items-center gap-1.5 mt-1 text-[10px] text-slate-400">
                        <span>「{columnLabel}」に入った時</span>
                        {(hook.provider || hook.model) && (
                          <span className="px-1.5 py-0.2 rounded bg-slate-900 border border-slate-800 font-mono text-indigo-300">
                            {hook.provider}
                            {hook.model ? `/${hook.model}` : ''}
                          </span>
                        )}
                      </div>
                    </div>

                    <button
                      type="button"
                      role="switch"
                      aria-checked={hook.enabled}
                      aria-label={`${hook.name} を切替`}
                      data-testid={`ws-trigger-toggle-${columnId}-${hook.id}`}
                      disabled={busy}
                      onClick={() => handleToggleTrigger(columnId, hook)}
                      className={`relative inline-flex h-4.5 w-8 shrink-0 items-center rounded-full border transition-colors ${
                        hook.enabled
                          ? 'bg-emerald-500 border-emerald-400'
                          : 'bg-slate-800 border-slate-700'
                      }`}
                    >
                      <span
                        className={`inline-block h-3 w-3 transform rounded-full bg-white transition-transform ${
                          hook.enabled ? 'translate-x-3.5' : 'translate-x-0.5'
                        }`}
                      />
                    </button>
                  </div>

                  <div className="flex items-center justify-end pt-1 border-t border-slate-800/60">
                    <button
                      type="button"
                      data-testid={`ws-trigger-delete-${columnId}-${hook.id}`}
                      disabled={busy}
                      onClick={() => handleDeleteTrigger(columnId, hook)}
                      aria-label={`${hook.name} を削除`}
                      className="p-1 rounded text-slate-500 hover:text-rose-400 hover:bg-rose-950/40 disabled:opacity-50"
                    >
                      <Trash2 className="w-3 h-3" />
                    </button>
                  </div>
                </div>
              );
            })}
          </div>
        )}

        {showRuns && scheduleRuns.length > 0 && (
          <div className="pt-2 border-t border-slate-800 space-y-1.5">
            {scheduleRuns.slice(0, 5).map((r) => (
              <div
                key={r.id}
                className="p-2 rounded-lg bg-slate-950/80 border border-slate-800/80 text-[11px] space-y-0.5"
              >
                <div className="flex items-center justify-between gap-1.5">
                  <span className="font-medium text-slate-200 truncate">{r.schedule_name}</span>
                  <span
                    className={`text-[10px] font-mono shrink-0 ${
                      r.status === 'succeeded'
                        ? 'text-emerald-400'
                        : r.status === 'failed'
                          ? 'text-rose-400'
                          : 'text-indigo-300'
                    }`}
                  >
                    {r.status}
                  </span>
                </div>
                {r.session_id && (
                  <button
                    type="button"
                    onClick={() => {
                      onSelectSession(r.session_id!);
                      if (!isDesktop) onClose();
                    }}
                    className="text-[10px] text-indigo-300 hover:text-indigo-200 underline"
                  >
                    実行ログを表示
                  </button>
                )}
              </div>
            ))}
          </div>
        )}
      </section>

      {/* 3. Kanban Human-AI Dialogue Summary */}
      <section
        data-testid="workspace-kanban-summary"
        className="rounded-xl bg-slate-900/60 border border-slate-800 p-3 space-y-2.5"
      >
        <div className="flex items-center justify-between gap-2">
          <div className="inline-flex items-center gap-1.5 text-xs font-semibold text-slate-200">
            <FolderKanban className="w-3.5 h-3.5 text-emerald-400" />
            <span>カンバン（人との対話）</span>
          </div>
          <button
            type="button"
            data-testid="workspace-open-kanban-btn"
            onClick={() => onOpenKanban(workspace.id)}
            className="text-[11px] text-indigo-300 hover:text-indigo-200"
          >
            開く →
          </button>
        </div>

        <div className="grid grid-cols-3 gap-1.5 text-center">
          <div className="p-1.5 rounded-lg bg-rose-500/10 border border-rose-500/25">
            <div className="text-sm font-semibold font-mono text-rose-200">
              {kanbanSummary.attention.length}
            </div>
            <div className="text-[10px] text-rose-300/80">要対応</div>
          </div>
          <div className="p-1.5 rounded-lg bg-amber-500/10 border border-amber-500/25">
            <div className="text-sm font-semibold font-mono text-amber-200">
              {kanbanSummary.review.length}
            </div>
            <div className="text-[10px] text-amber-300/80">確認待ち</div>
          </div>
          <div className="p-1.5 rounded-lg bg-indigo-500/10 border border-indigo-500/25">
            <div className="text-sm font-semibold font-mono text-indigo-200">
              {kanbanSummary.working}
            </div>
            <div className="text-[10px] text-indigo-300/80">作業中</div>
          </div>
        </div>

        {kanbanSummary.handoffList.length === 0 ? (
          <div className="text-[11px] text-slate-500 flex items-center gap-1.5 py-1">
            <CheckCircle2 className="w-3.5 h-3.5 text-emerald-500/70 shrink-0" />
            <span>人の確認待ちタスクはありません</span>
          </div>
        ) : (
          <div className="space-y-1.5">
            {kanbanSummary.handoffList.map((t) => {
              const isAttn = computeTaskNeedsAttention(t.status, t.agent_status);
              return (
                <button
                  key={t.id}
                  type="button"
                  onClick={() => onOpenKanban(workspace.id, t)}
                  className="w-full text-left p-2 rounded-lg bg-slate-950/75 hover:bg-slate-900 border border-slate-800 hover:border-indigo-500/50 transition flex items-start gap-2"
                >
                  {isAttn ? (
                    <AlertTriangle className="w-3.5 h-3.5 text-rose-400 shrink-0 mt-0.5" />
                  ) : (
                    <Eye className="w-3.5 h-3.5 text-amber-400 shrink-0 mt-0.5" />
                  )}
                  <span className="text-xs text-slate-200 line-clamp-2 leading-snug">{t.title}</span>
                </button>
              );
            })}
          </div>
        )}
      </section>
    </div>
  );

  if (isDesktop) {
    return (
      <aside
        data-testid="workspace-side-panel"
        className="w-80 xl:w-96 shrink-0 border-l border-slate-800/90 bg-slate-950/80 flex flex-col min-h-0 overflow-hidden"
      >
        {panelHeader}
        {panelBody}
      </aside>
    );
  }

  return (
    <div
      className="fixed inset-0 z-50 bg-black/60 flex justify-end"
      onClick={onClose}
    >
      <div
        data-testid="workspace-side-panel"
        onClick={(e) => e.stopPropagation()}
        className="w-full max-w-sm h-full bg-slate-950 border-l border-slate-800 flex flex-col"
      >
        {panelHeader}
        {panelBody}
      </div>
    </div>
  );
}
