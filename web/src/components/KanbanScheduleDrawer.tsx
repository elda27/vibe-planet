import { useCallback, useEffect, useState } from 'react';
import {
  AlertCircle,
  CalendarClock,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Clock,
  Loader2,
  Play,
  Plus,
  RefreshCw,
  ShieldAlert,
  SlidersHorizontal,
  X,
} from 'lucide-react';
import {
  Agent,
  KanbanScheduleRun,
  KanbanScheduleRunResponse,
  KanbanScheduleTask,
  KanbanScheduleToggleResponse,
  KanbanWorkspace,
  LiveEvent,
  Project,
  apiFetch,
} from '../api/client';
import { describeCronExpression, scheduleCategoryLabel } from '../utils/kanbanPresets';

interface Props {
  open: boolean;
  workspace: KanbanWorkspace | null;
  projects?: Project[];
  agents?: Agent[];
  liveEvents: LiveEvent[];
  onClose: () => void;
  onOpenSession?: (sessionId: string) => void;
  onWorkspaceUpdated: (updated: KanbanWorkspace) => void;
  onEditWorkspace: (ws: KanbanWorkspace) => void;
}

export function KanbanScheduleDrawer({
  open,
  workspace,
  projects = [],
  agents = [],
  liveEvents,
  onClose,
  onOpenSession,
  onWorkspaceUpdated,
  onEditWorkspace,
}: Props) {
  const [runs, setRuns] = useState<KanbanScheduleRun[]>([]);
  const [loadingRuns, setLoadingRuns] = useState(false);
  const [togglingId, setTogglingId] = useState<string | null>(null);
  const [runningId, setRunningId] = useState<string | null>(null);
  const [addingDefaults, setAddingDefaults] = useState(false);
  const [expandedPromptId, setExpandedPromptId] = useState<string | null>(null);
  const [err, setErr] = useState('');
  const [notice, setNotice] = useState('');

  const schedules = workspace?.schedules || [];
  const enabledCount = schedules.filter((s) => s.enabled).length;

  const fetchRuns = useCallback(async () => {
    if (!workspace?.id) return;
    setLoadingRuns(true);
    try {
      const res = await apiFetch<{ runs: KanbanScheduleRun[] }>(
        `/api/v1/kanban/workspaces/${workspace.id}/schedule-runs`
      );
      setRuns(Array.isArray(res?.runs) ? res.runs : []);
    } catch {
      // ignore transient load failures
    } finally {
      setLoadingRuns(false);
    }
  }, [workspace?.id]);

  useEffect(() => {
    if (!open || !workspace?.id) return;
    setErr('');
    setNotice('');
    fetchRuns();
  }, [open, workspace?.id, fetchRuns]);

  useEffect(() => {
    if (!open || !workspace?.id || liveEvents.length === 0) return;
    const latest = liveEvents[liveEvents.length - 1];
    if (latest?.type === 'schedule.run' && latest.payload?.workspace_id === workspace.id) {
      const incoming = latest.payload as KanbanScheduleRun;
      setRuns((prev) => {
        const idx = prev.findIndex((r) => r.id === incoming.id);
        if (idx >= 0) {
          const next = [...prev];
          next[idx] = incoming;
          return next;
        }
        return [incoming, ...prev].slice(0, 50);
      });
    }
  }, [open, workspace?.id, liveEvents]);

  if (!open || !workspace) return null;

  const handleToggle = async (sched: KanbanScheduleTask) => {
    setTogglingId(sched.id);
    setErr('');
    setNotice('');
    try {
      const res = await apiFetch<KanbanScheduleToggleResponse>(
        `/api/v1/kanban/workspaces/${workspace.id}/schedules/${encodeURIComponent(sched.id)}/toggle`,
        {
          method: 'POST',
          body: JSON.stringify({ enabled: !sched.enabled }),
        }
      );
      if (res?.workspace) {
        onWorkspaceUpdated(res.workspace);
      }
      setNotice(`「${sched.name}」を ${!sched.enabled ? 'ON' : 'OFF'} にしました`);
    } catch (e: any) {
      setErr(e?.message || 'スケジュールの切替に失敗しました');
    } finally {
      setTogglingId(null);
    }
  };

  const handleRunNow = async (sched: KanbanScheduleTask) => {
    setRunningId(sched.id);
    setErr('');
    setNotice('');
    try {
      const res = await apiFetch<KanbanScheduleRunResponse>(
        `/api/v1/kanban/workspaces/${workspace.id}/schedules/${encodeURIComponent(sched.id)}/run`,
        {
          method: 'POST',
          body: JSON.stringify({}),
        }
      );
      const created = Array.isArray(res?.runs) ? res.runs : [];
      if (created.length > 0) {
        setRuns((prev) => {
          const existingIds = new Set(created.map((r) => r.id));
          return [...created, ...prev.filter((r) => !existingIds.has(r.id))].slice(0, 50);
        });
        const runningCount = created.filter((r) => r.status === 'running').length;
        const okCount = created.filter((r) => r.status === 'succeeded').length;
        const failCount = created.filter((r) => r.status === 'failed').length;
        if (failCount > 0 && okCount === 0 && runningCount === 0) {
          setErr(`「${sched.name}」の実行に失敗しました: ${created[0]?.error_message || 'エラー'}`);
        } else {
          const parts: string[] = [];
          if (runningCount > 0) parts.push(`実行中 ${runningCount}件`);
          if (okCount > 0) parts.push(`成功 ${okCount}件`);
          if (failCount > 0) parts.push(`失敗 ${failCount}件`);
          setNotice(`「${sched.name}」を手動実行しました（${parts.join(' / ')}）`);
        }
      }
    } catch (e: any) {
      setErr(e?.message || '手動実行に失敗しました');
    } finally {
      setRunningId(null);
    }
  };

  const handleAddDefaults = async () => {
    setAddingDefaults(true);
    setErr('');
    setNotice('');
    try {
      const res = await apiFetch<{ workspace: KanbanWorkspace; added: number }>(
        `/api/v1/kanban/workspaces/${workspace.id}/schedules/defaults`,
        {
          method: 'POST',
          body: JSON.stringify({ enabled: false }),
        }
      );
      if (res?.workspace) {
        onWorkspaceUpdated(res.workspace);
      }
      setNotice(
        res?.added > 0
          ? `デフォルトタスクを ${res.added} 件追加しました（デフォルト OFF）`
          : 'すべてのデフォルトタスクが既に登録されています'
      );
    } catch (e: any) {
      setErr(e?.message || 'デフォルトタスクの追加に失敗しました');
    } finally {
      setAddingDefaults(false);
    }
  };

  const renderRunBadge = (status: string) => {
    switch (status) {
      case 'succeeded':
        return (
          <span className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-emerald-500/15 border border-emerald-500/35 text-emerald-300 text-[10px] font-mono">
            <CheckCircle2 className="w-2.5 h-2.5" /> succeeded
          </span>
        );
      case 'failed':
        return (
          <span className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-rose-500/15 border border-rose-500/35 text-rose-300 text-[10px] font-mono">
            <AlertCircle className="w-2.5 h-2.5" /> failed
          </span>
        );
      case 'running':
        return (
          <span className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-indigo-500/15 border border-indigo-500/35 text-indigo-300 text-[10px] font-mono">
            <Loader2 className="w-2.5 h-2.5 animate-spin" /> running
          </span>
        );
      default:
        return (
          <span className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-amber-500/15 border border-amber-500/35 text-amber-300 text-[10px] font-mono">
            {status}
          </span>
        );
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 bg-black/60 flex justify-end"
      onClick={onClose}
    >
      <div
        data-testid="kanban-schedule-drawer"
        onClick={(e) => e.stopPropagation()}
        className="w-full max-w-xl h-full bg-slate-900 border-l border-slate-800 flex flex-col shadow-2xl"
      >
        {/* Header */}
        <div className="flex items-center justify-between gap-2 px-4 py-3 border-b border-slate-800">
          <div className="min-w-0">
            <div className="flex items-center gap-2">
              <CalendarClock className="w-4 h-4 text-indigo-400 shrink-0" />
              <h3 className="text-sm font-semibold text-white truncate">
                定期スケジュール — {workspace.name}
              </h3>
              <span className="text-[10px] font-mono px-1.5 py-0.5 rounded-full bg-slate-800 border border-slate-700 text-slate-300 shrink-0">
                ON {enabledCount}/{schedules.length}
              </span>
            </div>
            <p className="text-[11px] text-slate-400 mt-0.5">
              脆弱性調査やステータス監視などの定期タスクをスイッチで即時 ON/OFF・手動実行できます
            </p>
          </div>
          <div className="flex items-center gap-1 shrink-0">
            <button
              type="button"
              data-testid="schedule-drawer-edit-workspace-btn"
              onClick={() => {
                onClose();
                onEditWorkspace(workspace);
              }}
              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 border border-slate-700 text-[11px] text-slate-200"
            >
              <SlidersHorizontal className="w-3 h-3 text-indigo-400" />
              詳細編集
            </button>
            <button
              type="button"
              onClick={onClose}
              aria-label="閉じる"
              className="p-1.5 rounded-lg text-slate-400 hover:text-white hover:bg-slate-800"
            >
              <X className="w-4 h-4" />
            </button>
          </div>
        </div>

        {/* Body */}
        <div className="flex-1 overflow-y-auto p-4 space-y-4">
          {err && (
            <div className="p-2.5 rounded-lg bg-rose-500/10 border border-rose-500/35 text-xs text-rose-200">
              {err}
            </div>
          )}
          {notice && (
            <div className="p-2.5 rounded-lg bg-emerald-500/10 border border-emerald-500/35 text-xs text-emerald-200">
              {notice}
            </div>
          )}

          {/* Scheduled Task List */}
          <div className="space-y-2.5">
            <div className="flex items-center justify-between gap-2">
              <span className="text-xs font-medium text-slate-200">登録済み定期タスク</span>
              <button
                type="button"
                data-testid="schedule-drawer-restore-defaults-btn"
                disabled={addingDefaults}
                onClick={handleAddDefaults}
                className="inline-flex items-center gap-1 text-[11px] text-indigo-300 hover:text-indigo-200 disabled:opacity-50"
              >
                <Plus className="w-3 h-3" />
                {addingDefaults ? '確認中...' : 'デフォルトタスク補完 (OFF)'}
              </button>
            </div>

            {schedules.length === 0 ? (
              <div className="p-4 rounded-xl bg-slate-950/70 border border-slate-800 text-center space-y-2">
                <div className="text-xs text-slate-400">
                  スケジュールタスクが登録されていません
                </div>
                <button
                  type="button"
                  onClick={handleAddDefaults}
                  className="inline-flex items-center gap-1 px-3 py-1.5 rounded-lg bg-indigo-600/20 hover:bg-indigo-600/30 border border-indigo-500/40 text-xs text-indigo-200"
                >
                  <Plus className="w-3.5 h-3.5" /> デフォルトタスクを追加 (OFF)
                </button>
              </div>
            ) : (
              <div className="space-y-2">
                {schedules.map((sched) => {
                  const isToggling = togglingId === sched.id;
                  const isRunning = runningId === sched.id;
                  const promptOpen = expandedPromptId === sched.id;
                  const schedProj = sched.project_id
                    ? projects.find((p) => p.id === sched.project_id)
                    : undefined;
                  const effectiveAgentId = sched.agent_id || schedProj?.agent_id || '';
                  const schedAgent = effectiveAgentId
                    ? agents.find((a) => a.id === effectiveAgentId)
                    : undefined;
                  return (
                    <div
                      key={sched.id}
                      data-testid={`schedule-drawer-item-${sched.id}`}
                      className={`p-3 rounded-xl border transition space-y-2 ${
                        sched.enabled
                          ? 'bg-slate-950/90 border-indigo-500/45'
                          : 'bg-slate-950/50 border-slate-800/90'
                      }`}
                    >
                      <div className="flex items-start justify-between gap-3">
                        <div className="min-w-0 flex-1 space-y-1">
                          <div className="flex flex-wrap items-center gap-1.5">
                            {sched.category === 'vulnerability' && (
                              <ShieldAlert className="w-3.5 h-3.5 text-rose-400 shrink-0" />
                            )}
                            <span className="text-xs font-semibold text-white">{sched.name}</span>
                            {sched.is_default && (
                              <span className="text-[10px] px-1.5 py-0.2 rounded bg-indigo-500/15 border border-indigo-500/35 text-indigo-300">
                                デフォルト
                              </span>
                            )}
                            <span className="text-[10px] px-1.5 py-0.2 rounded bg-slate-900 border border-slate-800 text-slate-400">
                              {scheduleCategoryLabel(sched.category)}
                            </span>
                          </div>
                          {sched.description && (
                            <p className="text-[11px] text-slate-400 leading-snug">{sched.description}</p>
                          )}
                        </div>

                        {/* Accessible ON/OFF Toggle Switch */}
                        <button
                          type="button"
                          role="switch"
                          aria-checked={sched.enabled}
                          aria-label={`${sched.name} のスケジュールを切り替え`}
                          data-testid={`schedule-toggle-${sched.id}`}
                          disabled={isToggling}
                          onClick={() => handleToggle(sched)}
                          className={`relative inline-flex h-5 w-9 shrink-0 cursor-pointer items-center rounded-full border transition-colors focus:outline-none focus:ring-2 focus:ring-indigo-500/60 disabled:opacity-50 ${
                            sched.enabled
                              ? 'bg-emerald-500 border-emerald-400'
                              : 'bg-slate-800 border-slate-700'
                          }`}
                        >
                          <span
                            className={`inline-block h-3.5 w-3.5 transform rounded-full bg-white shadow transition-transform ${
                              sched.enabled ? 'translate-x-4' : 'translate-x-0.5'
                            }`}
                          />
                        </button>
                      </div>

                      <div className="flex flex-wrap items-center gap-1.5 text-[10px] text-slate-400">
                        <span className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-slate-900 border border-slate-800 text-slate-200 font-mono">
                          <Clock className="w-2.5 h-2.5 text-indigo-400" />
                          {describeCronExpression(sched.cron_expr)} ({sched.cron_expr})
                        </span>
                        <span className="px-1.5 py-0.5 rounded bg-slate-900 border border-slate-800 font-mono">
                          {sched.timezone || 'Asia/Tokyo'}
                        </span>
                        <span className="px-1.5 py-0.5 rounded bg-slate-900 border border-slate-800">
                          {schedProj
                            ? schedProj.name
                            : sched.execution_mode === 'per_project'
                              ? 'プロジェクト毎'
                              : 'Workspace全体'}
                        </span>
                        {schedAgent && (
                          <span className="px-1.5 py-0.5 rounded bg-slate-900 border border-slate-800 font-mono text-sky-300">
                            {schedAgent.name}
                          </span>
                        )}
                        <span className="px-1.5 py-0.5 rounded bg-slate-900 border border-slate-800 font-mono">
                          {sched.provider || '自動 (プロジェクト既定)'}
                        </span>
                      </div>

                      <div className="flex items-center justify-between gap-2 pt-1 border-t border-slate-800/70">
                        <button
                          type="button"
                          onClick={() => setExpandedPromptId(promptOpen ? null : sched.id)}
                          className="inline-flex items-center gap-1 text-[11px] text-slate-400 hover:text-slate-200"
                        >
                          {promptOpen ? <ChevronDown className="w-3 h-3" /> : <ChevronRight className="w-3 h-3" />}
                          プロンプト確認
                        </button>

                        <button
                          type="button"
                          data-testid={`schedule-run-now-${sched.id}`}
                          disabled={isRunning}
                          onClick={() => handleRunNow(sched)}
                          className="inline-flex items-center gap-1 px-2.5 py-1 rounded-md bg-indigo-600/20 hover:bg-indigo-600/30 border border-indigo-500/40 text-[11px] text-indigo-200 disabled:opacity-50"
                        >
                          {isRunning ? (
                            <Loader2 className="w-3 h-3 animate-spin" />
                          ) : (
                            <Play className="w-3 h-3" />
                          )}
                          {isRunning ? '実行中...' : '今すぐ実行'}
                        </button>
                      </div>

                      {promptOpen && (
                        <pre className="p-2.5 rounded-lg bg-slate-900 border border-slate-800 text-[11px] text-slate-300 whitespace-pre-wrap break-words font-mono max-h-48 overflow-y-auto">
                          {sched.prompt}
                        </pre>
                      )}
                    </div>
                  );
                })}
              </div>
            )}
          </div>

          {/* Execution History */}
          <div className="space-y-2 pt-3 border-t border-slate-800">
            <div className="flex items-center justify-between gap-2">
              <span className="text-xs font-medium text-slate-200">実行履歴</span>
              <button
                type="button"
                disabled={loadingRuns}
                onClick={fetchRuns}
                className="inline-flex items-center gap-1 text-[11px] text-slate-400 hover:text-slate-200 disabled:opacity-50"
              >
                <RefreshCw className={`w-3 h-3 ${loadingRuns ? 'animate-spin' : ''}`} />
                更新
              </button>
            </div>

            <div data-testid="schedule-runs-list" className="space-y-1.5">
              {runs.length === 0 ? (
                <div className="text-[11px] text-slate-500 py-2">
                  まだスケジュール実行履歴がありません
                </div>
              ) : (
                runs.map((run) => (
                  <div
                    key={run.id}
                    className="p-2.5 rounded-lg bg-slate-950/75 border border-slate-800 space-y-1 text-[11px]"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex flex-wrap items-center gap-1.5 min-w-0">
                        {renderRunBadge(run.status)}
                        <span className="font-medium text-slate-200 truncate">{run.schedule_name}</span>
                        <span className="text-[10px] px-1.5 py-0.2 rounded bg-slate-900 border border-slate-800 text-slate-400">
                          {run.trigger === 'manual' ? '手動' : '定期'}
                        </span>
                        {run.project_name && (
                          <span className="text-[10px] font-mono text-sky-300">{run.project_name}</span>
                        )}
                        {run.provider && (
                          <span className="text-[10px] font-mono text-indigo-300">{run.provider}</span>
                        )}
                      </div>
                      <span className="text-[10px] font-mono text-slate-500 shrink-0">
                        {new Date(run.created_at).toLocaleString('ja-JP')}
                      </span>
                    </div>
                    {run.summary && (
                      <div className="text-slate-300 break-words">{run.summary}</div>
                    )}
                    {run.error_message && (
                      <div className="text-rose-300 break-words">{run.error_message}</div>
                    )}
                    {run.session_id && (
                      <div className="flex items-center justify-between gap-2 text-[10px] font-mono text-slate-500">
                        <span className="truncate">Session: {run.session_id}</span>
                        {onOpenSession && (
                          <button
                            type="button"
                            onClick={() => onOpenSession(run.session_id!)}
                            className="shrink-0 font-sans text-indigo-300 hover:text-indigo-200 underline"
                          >
                            ログを開く
                          </button>
                        )}
                      </div>
                    )}
                  </div>
                ))
              )}
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
