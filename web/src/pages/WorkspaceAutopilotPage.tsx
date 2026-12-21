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
  Loader2,
  MessageSquarePlus,
  PanelRight,
  Play,
  Plus,
  Send,
  SlidersHorizontal,
  Sparkles,
  Square,
  Trash2,
  X,
  Zap,
} from 'lucide-react';
import {
  Agent,
  AgentSession,
  KanbanColumnConfig,
  KanbanColumnHook,
  KanbanLabelDef,
  KanbanScheduleRun,
  KanbanScheduleRunResponse,
  KanbanScheduleTask,
  KanbanScheduleToggleResponse,
  KanbanSkillConfig,
  KanbanSortMode,
  KanbanWorkspace,
  KanbanWorkspaceModelChoice,
  LiveEvent,
  Project,
  SessionEvent,
  Task,
  WorkspaceChatResponse,
  apiFetch,
} from '../api/client';
import { ChatTimeline } from '../components/ChatTimeline';
import { KanbanWorkspaceModal } from '../components/KanbanWorkspaceModal';
import { WorkspaceModelPicker, choiceKey, formatModelChoiceLabel } from '../components/WorkspaceModelPicker';
import { computeTaskNeedsAttention, isTerminalTaskStatus, resolveWorkspaceProjects } from '../utils/cel';
import { describeCronExpression } from '../utils/kanbanPresets';
import { mergeSessionEvents } from '../utils/sessionEvents';

interface Props {
  projects: Project[];
  agents: Agent[];
  tasks: Task[];
  sessions: AgentSession[];
  kanbanWorkspaces: KanbanWorkspace[];
  selectedWorkspaceId: string;
  onSelectWorkspace: (id: string) => void;
  onKanbanWorkspacesChange: (
    updater: KanbanWorkspace[] | ((prev: KanbanWorkspace[]) => KanbanWorkspace[])
  ) => void;
  onRefresh: () => void;
  onOpenKanban: (workspaceId: string, task?: Task) => void;
  onOpenChatSession: (sessionId: string) => void;
  onOpenModelSettings?: () => void;
  liveEvents: LiveEvent[];
  syncGeneration?: number;
}

const STARTER_PROMPTS = [
  '毎朝9時に依存関係の脆弱性を調べて、問題があればカンバンに起票して',
  'タスクがレビュー待ちに入ったら自動でコードレビューを走らせて',
  '1時間ごとに滞留や失敗しているタスクを監視してメモを更新して',
];

export function WorkspaceAutopilotPage({
  projects,
  agents,
  tasks,
  sessions,
  kanbanWorkspaces,
  selectedWorkspaceId,
  onSelectWorkspace,
  onKanbanWorkspacesChange,
  onRefresh,
  onOpenKanban,
  onOpenChatSession,
  onOpenModelSettings,
  liveEvents,
  syncGeneration,
}: Props) {
  const activeWorkspace = useMemo(() => {
    if (selectedWorkspaceId) {
      const found = kanbanWorkspaces.find((w) => w.id === selectedWorkspaceId);
      if (found) return found;
    }
    return kanbanWorkspaces[0] || null;
  }, [kanbanWorkspaces, selectedWorkspaceId]);

  // Keep parent selection synced to first workspace when none selected
  useEffect(() => {
    if (!selectedWorkspaceId && kanbanWorkspaces[0]?.id) {
      onSelectWorkspace(kanbanWorkspaces[0].id);
    }
  }, [selectedWorkspaceId, kanbanWorkspaces, onSelectWorkspace]);

  const [showCreateEditModal, setShowCreateEditModal] = useState(false);
  const [editingWorkspace, setEditingWorkspace] = useState<KanbanWorkspace | null>(null);
  const [modalBusy, setModalBusy] = useState(false);

  // Side panel state (mobile drawer + inline model editor + recent runs)
  const [mobilePanelOpen, setMobilePanelOpen] = useState(false);
  const [editingModels, setEditingModels] = useState(false);
  const [modelDraft, setModelDraft] = useState<KanbanWorkspaceModelChoice[]>([]);
  const [savingModels, setSavingModels] = useState(false);
  const [showRuns, setShowRuns] = useState(false);
  const [scheduleRuns, setScheduleRuns] = useState<KanbanScheduleRun[]>([]);
  const [busyAutoId, setBusyAutoId] = useState<string | null>(null);
  const [notice, setNotice] = useState('');
  const [error, setError] = useState('');

  // Chat state
  const [wsSessions, setWsSessions] = useState<AgentSession[]>([]);
  const [activeSessionId, setActiveSessionId] = useState('');
  const activeSessionIdRef = useRef(activeSessionId);
  activeSessionIdRef.current = activeSessionId;
  const [events, setEvents] = useState<SessionEvent[]>([]);
  const eventsRef = useRef<SessionEvent[]>([]);
  const eventsSessionIdRef = useRef('');
  const lastLiveSeqRef = useRef(0);
  const [prompt, setPrompt] = useState('');
  const [sending, setSending] = useState(false);
  const [selectedChoiceKey, setSelectedChoiceKey] = useState('');
  const [forceNewThread, setForceNewThread] = useState(false);
  const composingRef = useRef(false);

  useEffect(() => {
    eventsRef.current = events;
  }, [events]);

  const allowedModels = activeWorkspace?.allowed_models || [];

  // Default chat model selector to first approved model
  useEffect(() => {
    if (allowedModels.length === 0) {
      setSelectedChoiceKey('');
      return;
    }
    const exists = allowedModels.some((m) => choiceKey(m) === selectedChoiceKey);
    if (!exists) {
      setSelectedChoiceKey(choiceKey(allowedModels[0]));
    }
  }, [activeWorkspace?.id, allowedModels, selectedChoiceKey]);

  const selectedModelChoice = useMemo(
    () => allowedModels.find((m) => choiceKey(m) === selectedChoiceKey) || allowedModels[0] || null,
    [allowedModels, selectedChoiceKey]
  );

  // Reset per-workspace state when switching workspace
  useEffect(() => {
    setEditingModels(false);
    setNotice('');
    setError('');
    setForceNewThread(false);
    const initialSid = activeWorkspace?.chat_session_id || '';
    setActiveSessionId(initialSid);
    eventsSessionIdRef.current = initialSid;
    eventsRef.current = [];
    setEvents([]);
  }, [activeWorkspace?.id]);

  const loadWorkspaceSessions = useCallback(async (wsId: string) => {
    try {
      const res = await apiFetch<{ sessions: AgentSession[] }>(
        `/api/v1/kanban/workspaces/${wsId}/sessions`
      );
      const list = Array.isArray(res?.sessions) ? res.sessions : [];
      setWsSessions(list);
      if (!activeSessionIdRef.current) {
        const latestChat = list.find((s) => s.session_role === 'workspace_chat') || list[0];
        if (latestChat) {
          setActiveSessionId(latestChat.id);
        }
      }
    } catch {
      // ignore
    }
  }, []);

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

  const loadSessionEvents = useCallback(async (sid: string, incremental = false) => {
    if (!sid) {
      eventsSessionIdRef.current = '';
      eventsRef.current = [];
      setEvents([]);
      return;
    }
    try {
      const same = eventsSessionIdRef.current === sid;
      const afterId =
        incremental && same && eventsRef.current.length > 0
          ? eventsRef.current[eventsRef.current.length - 1].id
          : 0;
      const url =
        afterId > 0
          ? `/api/v1/sessions/${sid}/events?after_id=${afterId}`
          : `/api/v1/sessions/${sid}/events`;
      const res = await apiFetch<{ events: SessionEvent[] }>(url);
      if (activeSessionIdRef.current !== sid) return;
      const incoming = res.events || [];
      if (afterId > 0 && incoming.length === 0) return;
      setEvents((prev) => {
        const base = eventsSessionIdRef.current === sid ? prev : [];
        const next = mergeSessionEvents(base, incoming);
        eventsSessionIdRef.current = sid;
        eventsRef.current = next;
        return next;
      });
    } catch {
      // ignore
    }
  }, []);

  useEffect(() => {
    if (!activeWorkspace?.id) return;
    loadWorkspaceSessions(activeWorkspace.id);
    loadScheduleRuns(activeWorkspace.id);
  }, [activeWorkspace?.id, loadWorkspaceSessions, loadScheduleRuns]);

  useEffect(() => {
    if (!activeSessionId) {
      setEvents([]);
      return;
    }
    eventsSessionIdRef.current = activeSessionId;
    eventsRef.current = [];
    setEvents([]);
    loadSessionEvents(activeSessionId, false);
  }, [activeSessionId, loadSessionEvents]);

  // Process real-time WebSocket updates
  useEffect(() => {
    if (!liveEvents.length) return;
    let maxSeq = lastLiveSeqRef.current;
    const newSessionEvents: SessionEvent[] = [];
    let shouldCatchUp = false;
    let shouldReloadRuns = false;

    for (const ev of liveEvents) {
      if (ev.seq <= lastLiveSeqRef.current) continue;
      if (ev.seq > maxSeq) maxSeq = ev.seq;

      if (ev.type === 'session.event' && ev.payload?.session_id === activeSessionId) {
        newSessionEvents.push(ev.payload as SessionEvent);
      }
      if (ev.type === 'session.status' && ev.payload?.session_id === activeSessionId) {
        const st = String(ev.payload?.status || '');
        if (st) {
          setWsSessions((prev) => prev.map((s) => (s.id === activeSessionId ? { ...s, status: st } : s)));
        }
        if (st === 'completed' || st === 'failed' || st === 'cancelled' || st === 'waiting_permission') {
          shouldCatchUp = true;
        }
      }
      if (ev.type === 'schedule.run' && ev.payload?.workspace_id === activeWorkspace?.id) {
        shouldReloadRuns = true;
      }
    }
    lastLiveSeqRef.current = maxSeq;

    if (newSessionEvents.length > 0 && activeSessionId) {
      const sid = activeSessionId;
      setEvents((prev) => {
        const base = eventsSessionIdRef.current === sid ? prev : [];
        const next = mergeSessionEvents(base, newSessionEvents);
        eventsSessionIdRef.current = sid;
        eventsRef.current = next;
        return next;
      });
    }
    if (shouldCatchUp && activeSessionId) {
      loadSessionEvents(activeSessionId, true);
      if (activeWorkspace?.id) {
        loadWorkspaceSessions(activeWorkspace.id);
      }
      onRefresh();
    }
    if (shouldReloadRuns && activeWorkspace?.id) {
      loadScheduleRuns(activeWorkspace.id);
    }
  }, [liveEvents, activeSessionId, activeWorkspace?.id, loadSessionEvents, loadWorkspaceSessions, loadScheduleRuns, onRefresh]);

  useEffect(() => {
    if (!syncGeneration) return;
    if (activeSessionId) loadSessionEvents(activeSessionId, true);
    if (activeWorkspace?.id) {
      loadWorkspaceSessions(activeWorkspace.id);
      loadScheduleRuns(activeWorkspace.id);
    }
  }, [syncGeneration, activeSessionId, activeWorkspace?.id, loadSessionEvents, loadWorkspaceSessions, loadScheduleRuns]);

  const activeSession = useMemo(() => {
    if (!activeSessionId) return null;
    return (
      wsSessions.find((s) => s.id === activeSessionId) ||
      sessions.find((s) => s.id === activeSessionId) ||
      null
    );
  }, [wsSessions, sessions, activeSessionId]);

  const isRunning = activeSession?.status === 'running' || activeSession?.status === 'waiting_permission';

  // Scoped projects & Kanban handoff summary for this Workspace
  const scopedProjects = useMemo(
    () => (activeWorkspace ? resolveWorkspaceProjects(activeWorkspace, projects, agents) : []),
    [activeWorkspace, projects, agents]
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
    if (!activeWorkspace) return [];
    const out: Array<{ columnId: string; columnLabel: string; hook: KanbanColumnHook }> = [];
    for (const col of activeWorkspace.columns || []) {
      for (const hk of col.hooks || []) {
        out.push({ columnId: col.id, columnLabel: col.label || col.id, hook: hk });
      }
    }
    return out;
  }, [activeWorkspace]);

  const schedules = activeWorkspace?.schedules || [];
  const activeAutomationCount =
    schedules.filter((s) => s.enabled).length + columnTriggers.filter((t) => t.hook.enabled).length;
  const totalAutomationCount = schedules.length + columnTriggers.length;
  const onlineAgentsCount = agents.filter((a) => a.status === 'online').length;

  const handleSaveWorkspaceModal = async (payload: {
    id?: string;
    name: string;
    description: string;
    project_id: string;
    project_ids: string[];
    project_cel: string;
    github_repo: string;
    filter_cel: string;
    group_by_parent: boolean;
    default_sort: KanbanSortMode;
    columns: KanbanColumnConfig[];
    label_catalog: KanbanLabelDef[];
    skill_config: KanbanSkillConfig;
    schedules: KanbanScheduleTask[];
    allowed_models: KanbanWorkspaceModelChoice[];
  }) => {
    setModalBusy(true);
    setError('');
    try {
      const saved = payload.id
        ? await apiFetch<KanbanWorkspace>(`/api/v1/kanban/workspaces/${payload.id}`, {
            method: 'PUT',
            body: JSON.stringify(payload),
          })
        : await apiFetch<KanbanWorkspace>('/api/v1/kanban/workspaces', {
            method: 'POST',
            body: JSON.stringify(payload),
          });
      if (payload.id) {
        onKanbanWorkspacesChange((prev) => prev.map((w) => (w.id === saved.id ? saved : w)));
      } else {
        onKanbanWorkspacesChange((prev) => [...prev.filter((w) => w.id !== saved.id), saved]);
      }
      onSelectWorkspace(saved.id);
      setShowCreateEditModal(false);
      setEditingWorkspace(null);
      onRefresh();
    } catch (e: any) {
      setError(e?.message || 'Workspace の保存に失敗しました');
    } finally {
      setModalBusy(false);
    }
  };

  const handleDeleteWorkspaceModal = async (id: string) => {
    setModalBusy(true);
    try {
      await apiFetch(`/api/v1/kanban/workspaces/${id}`, { method: 'DELETE' });
      onKanbanWorkspacesChange((prev) => prev.filter((w) => w.id !== id));
      setShowCreateEditModal(false);
      setEditingWorkspace(null);
      onSelectWorkspace('');
      onRefresh();
    } catch (e: any) {
      setError(e?.message || 'Workspace の削除に失敗しました');
    } finally {
      setModalBusy(false);
    }
  };

  const handleSendChat = async (textOverride?: string) => {
    if (!activeWorkspace) return;
    const text = (textOverride ?? prompt).trim();
    if (!text || sending) return;
    setSending(true);
    setError('');
    setNotice('');
    try {
      const res = await apiFetch<WorkspaceChatResponse>(
        `/api/v1/kanban/workspaces/${activeWorkspace.id}/chat`,
        {
          method: 'POST',
          body: JSON.stringify({
            prompt: text,
            provider: selectedModelChoice?.provider || '',
            model: selectedModelChoice?.model || '',
            reasoning_effort: selectedModelChoice?.reasoning_effort || '',
            new_session: forceNewThread,
          }),
        }
      );
      setPrompt('');
      setForceNewThread(false);
      if (res.workspace) {
        onKanbanWorkspacesChange((prev) => prev.map((w) => (w.id === res.workspace.id ? res.workspace : w)));
      }
      if (res.session?.id) {
        setWsSessions((prev) => [res.session, ...prev.filter((s) => s.id !== res.session.id)]);
        setActiveSessionId(res.session.id);
        eventsSessionIdRef.current = res.session.id;
        await loadSessionEvents(res.session.id, false);
      }
      onRefresh();
    } catch (e: any) {
      setError(e?.message || '送信に失敗しました');
    } finally {
      setSending(false);
    }
  };

  const handleStopSession = async () => {
    if (!activeSessionId) return;
    try {
      await apiFetch(`/api/v1/sessions/${activeSessionId}/stop`, { method: 'POST' });
      if (activeWorkspace?.id) loadWorkspaceSessions(activeWorkspace.id);
    } catch {
      // ignore
    }
  };

  const handleRespondPermission = async (
    requestId: string,
    approved: boolean,
    decision?: 'allow_once' | 'allow_always' | 'deny',
    optionId?: string,
    answers?: Record<string, string | string[]>
  ) => {
    if (!activeSessionId) return;
    await apiFetch(`/api/v1/sessions/${activeSessionId}/permission`, {
      method: 'POST',
      body: JSON.stringify({
        request_id: requestId,
        approved,
        decision: decision || (approved ? 'allow_once' : 'deny'),
        option_id: optionId || '',
        ...(answers ? { answers } : {}),
      }),
    });
  };

  const handleSaveAllowedModels = async () => {
    if (!activeWorkspace) return;
    setSavingModels(true);
    setError('');
    try {
      const updated = await apiFetch<KanbanWorkspace>(`/api/v1/kanban/workspaces/${activeWorkspace.id}`, {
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
    if (!activeWorkspace) return;
    setBusyAutoId(`sched:${sched.id}`);
    setError('');
    try {
      const res = await apiFetch<KanbanScheduleToggleResponse>(
        `/api/v1/kanban/workspaces/${activeWorkspace.id}/schedules/${encodeURIComponent(sched.id)}/toggle`,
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
    if (!activeWorkspace) return;
    setBusyAutoId(`run:${sched.id}`);
    setError('');
    try {
      const res = await apiFetch<KanbanScheduleRunResponse>(
        `/api/v1/kanban/workspaces/${activeWorkspace.id}/schedules/${encodeURIComponent(sched.id)}/run`,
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
    if (!activeWorkspace) return;
    setBusyAutoId(`del-sched:${sched.id}`);
    setError('');
    try {
      const res = await apiFetch<{ workspace: KanbanWorkspace }>(
        `/api/v1/kanban/workspaces/${activeWorkspace.id}/schedules/${encodeURIComponent(sched.id)}`,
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
    if (!activeWorkspace) return;
    setBusyAutoId(`trig:${columnId}:${hook.id}`);
    setError('');
    try {
      const res = await apiFetch<{ workspace: KanbanWorkspace }>(
        `/api/v1/kanban/workspaces/${activeWorkspace.id}/triggers/${encodeURIComponent(columnId)}/${encodeURIComponent(hook.id)}/toggle`,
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
    if (!activeWorkspace) return;
    setBusyAutoId(`del-trig:${columnId}:${hook.id}`);
    setError('');
    try {
      const res = await apiFetch<{ workspace: KanbanWorkspace }>(
        `/api/v1/kanban/workspaces/${activeWorkspace.id}/triggers/${encodeURIComponent(columnId)}/${encodeURIComponent(hook.id)}`,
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

  const sidePanelContent = activeWorkspace ? (
    <div className="space-y-4">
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
            未指定（既定ハーネスを使用）。「変更」から AI に使わせるモデルを選択できます。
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
              const busy = busyAutoId === `sched:${sc.id}` || busyAutoId === `run:${sc.id}` || busyAutoId === `del-sched:${sc.id}`;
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
                    onClick={() => onOpenChatSession(r.session_id!)}
                    className="text-[10px] text-indigo-300 hover:text-indigo-200 underline"
                  >
                    実行ログを開く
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
            onClick={() => onOpenKanban(activeWorkspace.id)}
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
                  onClick={() => onOpenKanban(activeWorkspace.id, t)}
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
  ) : null;

  return (
    <div
      data-testid="workspace-autopilot-page"
      className="flex-1 flex flex-col min-h-0 overflow-hidden bg-slate-950"
    >
      {/* Top Slim Workspace Switcher Bar */}
      <div className="shrink-0 px-3 sm:px-4 py-2 border-b border-slate-800/90 flex items-center justify-between gap-2 bg-slate-950/90">
        <div className="flex items-center gap-1.5 min-w-0 flex-1 overflow-x-auto no-scrollbar">
          {kanbanWorkspaces.map((kw) => {
            const active = activeWorkspace?.id === kw.id;
            const onCount =
              (kw.schedules || []).filter((s) => s.enabled).length +
              (kw.columns || []).reduce(
                (acc, col) => acc + (col.hooks || []).filter((h) => h.enabled).length,
                0
              );
            return (
              <button
                key={kw.id}
                type="button"
                data-testid={`workspace-pill-${kw.id}`}
                onClick={() => onSelectWorkspace(kw.id)}
                className={`shrink-0 inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg text-xs transition ${
                  active
                    ? 'bg-indigo-600 text-white font-medium'
                    : 'bg-slate-900 text-slate-300 hover:bg-slate-800 hover:text-white border border-slate-800'
                }`}
              >
                <Bot className="w-3.5 h-3.5 shrink-0" />
                <span className="truncate max-w-[160px]">{kw.name}</span>
                {onCount > 0 && (
                  <span className="text-[10px] font-mono px-1.5 rounded-full bg-black/25">{onCount}</span>
                )}
              </button>
            );
          })}
          <button
            type="button"
            data-testid="workspace-create-btn"
            onClick={() => {
              setEditingWorkspace(null);
              setShowCreateEditModal(true);
            }}
            className="shrink-0 inline-flex items-center gap-1 px-2.5 py-1 rounded-lg text-xs text-indigo-300 hover:text-white bg-indigo-600/15 hover:bg-indigo-600/30 border border-indigo-500/35 transition"
          >
            <Plus className="w-3.5 h-3.5" />
            <span>新規 Workspace</span>
          </button>
        </div>

        {activeWorkspace && (
          <div className="flex items-center gap-1.5 shrink-0">
            <button
              type="button"
              data-testid="workspace-edit-btn"
              onClick={() => {
                setEditingWorkspace(activeWorkspace);
                setShowCreateEditModal(true);
              }}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-slate-900 hover:bg-slate-800 border border-slate-800 text-xs text-slate-300 hover:text-white"
              title="Workspace 設定"
            >
              <SlidersHorizontal className="w-3.5 h-3.5" />
              <span className="hidden sm:inline">設定</span>
            </button>
            <button
              type="button"
              onClick={() => setMobilePanelOpen((v) => !v)}
              className="lg:hidden inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-slate-900 hover:bg-slate-800 border border-slate-800 text-xs text-slate-200"
            >
              <PanelRight className="w-3.5 h-3.5 text-indigo-400" />
              <span>自動化 ({activeAutomationCount})</span>
            </button>
          </div>
        )}
      </div>

      {/* Main Content */}
      {!activeWorkspace ? (
        <div className="flex-1 flex items-center justify-center p-6">
          <div className="max-w-md w-full text-center space-y-4 p-6 rounded-2xl bg-slate-900/60 border border-slate-800">
            <div className="w-11 h-11 rounded-2xl bg-indigo-600/20 border border-indigo-500/40 flex items-center justify-center text-indigo-400 mx-auto">
              <Sparkles className="w-5 h-5" />
            </div>
            <div className="space-y-1.5">
              <h1 className="text-base font-semibold text-white">AI 自律運用 Workspace</h1>
              <p className="text-xs text-slate-400 leading-relaxed">
                対象プロジェクトと使わせるモデルを選ぶだけ。あとはチャットで「どう自動化したいか」を打ち込めば、AI がスケジュールやトリガーを自律的に組んで走らせます。
              </p>
            </div>
            <button
              type="button"
              onClick={() => {
                setEditingWorkspace(null);
                setShowCreateEditModal(true);
              }}
              className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium transition"
            >
              <Plus className="w-4 h-4" />
              最初の Workspace を作成
            </button>
          </div>
        </div>
      ) : (
        <div className="flex-1 flex min-h-0 overflow-hidden relative">
          {/* CENTER: Chat-First Interface */}
          <section className="flex-1 flex flex-col min-w-0 min-h-0">
            {/* Compact Chat Header */}
            <div className="shrink-0 px-3 sm:px-4 py-2 border-b border-slate-800/70 flex flex-wrap items-center justify-between gap-2 bg-slate-950/60">
              <div className="flex items-center gap-2 min-w-0">
                <span className="text-xs font-semibold text-white truncate">{activeWorkspace.name}</span>
                <span className="text-[11px] text-slate-500 hidden sm:inline">
                  · {scopedProjects.length} projects
                </span>
              </div>

              <div className="flex items-center gap-1.5">
                {allowedModels.length > 0 && (
                  <select
                    aria-label="チャットに使用するモデル"
                    data-testid="workspace-chat-model-select"
                    value={selectedChoiceKey}
                    onChange={(e) => setSelectedChoiceKey(e.target.value)}
                    className="bg-slate-900 border border-slate-800 rounded-lg px-2 py-1 text-[11px] font-mono text-indigo-200 focus:outline-none focus:border-indigo-500"
                  >
                    {allowedModels.map((m) => (
                      <option key={choiceKey(m)} value={choiceKey(m)} className="bg-slate-900">
                        {formatModelChoiceLabel(m)}
                      </option>
                    ))}
                  </select>
                )}

                {wsSessions.length > 1 && (
                  <select
                    aria-label="会話スレッド切替"
                    value={forceNewThread ? '__new__' : activeSessionId}
                    onChange={(e) => {
                      if (e.target.value === '__new__') {
                        setForceNewThread(true);
                        setActiveSessionId('');
                      } else {
                        setForceNewThread(false);
                        setActiveSessionId(e.target.value);
                      }
                    }}
                    className="bg-slate-900 border border-slate-800 rounded-lg px-2 py-1 text-[11px] text-slate-300 max-w-[160px]"
                  >
                    {wsSessions.slice(0, 10).map((s) => (
                      <option key={s.id} value={s.id} className="bg-slate-900">
                        {s.session_role === 'workspace_schedule' ? '[定期] ' : ''}
                        {s.title || s.prompt || s.id.slice(0, 8)}
                      </option>
                    ))}
                  </select>
                )}

                <button
                  type="button"
                  onClick={() => {
                    setForceNewThread(true);
                    setActiveSessionId('');
                    setEvents([]);
                  }}
                  title="新しい会話を開始"
                  className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-slate-900 hover:bg-slate-800 border border-slate-800 text-[11px] text-slate-300 hover:text-white"
                >
                  <MessageSquarePlus className="w-3.5 h-3.5 text-indigo-400" />
                  <span className="hidden sm:inline">新規会話</span>
                </button>
              </div>
            </div>

            {(error || notice) && (
              <div className="shrink-0 px-3 sm:px-4 pt-2 space-y-1.5">
                {error && (
                  <div className="px-3 py-2 rounded-lg bg-rose-500/10 border border-rose-500/35 text-xs text-rose-200 flex items-center justify-between gap-2">
                    <span>{error}</span>
                    <button type="button" onClick={() => setError('')} className="text-rose-300 hover:text-white">
                      <X className="w-3.5 h-3.5" />
                    </button>
                  </div>
                )}
                {notice && (
                  <div className="px-3 py-2 rounded-lg bg-emerald-500/10 border border-emerald-500/35 text-xs text-emerald-200 flex items-center justify-between gap-2">
                    <span>{notice}</span>
                    <button type="button" onClick={() => setNotice('')} className="text-emerald-300 hover:text-white">
                      <X className="w-3.5 h-3.5" />
                    </button>
                  </div>
                )}
              </div>
            )}

            {/* Chat Timeline or Minimal Starter Prompt Canvas */}
            {events.length === 0 ? (
              <div className="flex-1 min-h-0 overflow-y-auto px-4 py-8 flex flex-col items-center justify-center">
                <div className="max-w-xl w-full space-y-5 text-center">
                  <div className="space-y-1.5">
                    <div className="w-10 h-10 rounded-2xl bg-indigo-600/20 border border-indigo-500/35 flex items-center justify-center text-indigo-400 mx-auto">
                      <Sparkles className="w-5 h-5" />
                    </div>
                    <h2 className="text-base font-semibold text-white">{activeWorkspace.name}</h2>
                    <p className="text-xs text-slate-400 leading-relaxed">
                      自動化したいことをそのまま打ち込んでください。許可したハーネス・モデルから AI が最適なものを選び、スケジュールやトリガーを自動で組んで実行します。
                    </p>
                  </div>

                  {onlineAgentsCount === 0 && (
                    <div className="p-2.5 rounded-xl bg-amber-500/10 border border-amber-500/30 text-xs text-amber-200">
                      オンラインのエージェントがありません。Agents タブからマシンを接続してください。
                    </div>
                  )}

                  <div className="grid grid-cols-1 gap-2 text-left">
                    {STARTER_PROMPTS.map((sp) => (
                      <button
                        key={sp}
                        type="button"
                        onClick={() => setPrompt(sp)}
                        className="p-3 rounded-xl bg-slate-900/70 hover:bg-slate-900 border border-slate-800 hover:border-indigo-500/50 text-xs text-slate-200 transition flex items-center justify-between gap-2"
                      >
                        <span>{sp}</span>
                        <Send className="w-3.5 h-3.5 text-slate-500 shrink-0" />
                      </button>
                    ))}
                  </div>
                </div>
              </div>
            ) : (
              <ChatTimeline
                events={events}
                provider={activeSession?.provider || selectedModelChoice?.provider}
                isRunning={isRunning}
                onStop={handleStopSession}
                onRespondPermission={handleRespondPermission}
              />
            )}

            {/* Always-Visible Bottom Composer */}
            <form
              onSubmit={(e) => {
                e.preventDefault();
                void handleSendChat();
              }}
              className="shrink-0 p-3 sm:px-4 border-t border-slate-800/90 bg-slate-950"
            >
              <div className="max-w-4xl mx-auto flex items-end gap-2 bg-slate-900/90 border border-slate-700/80 focus-within:border-indigo-500/70 rounded-2xl px-3 py-2">
                <textarea
                  data-testid="workspace-chat-input"
                  rows={1}
                  value={prompt}
                  onChange={(e) => setPrompt(e.target.value)}
                  onCompositionStart={() => {
                    composingRef.current = true;
                  }}
                  onCompositionEnd={() => {
                    composingRef.current = false;
                  }}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' && !e.shiftKey && !composingRef.current) {
                      e.preventDefault();
                      void handleSendChat();
                    }
                  }}
                  placeholder="どう自動化したいか入力...（例: 毎朝9時に脆弱性をチェックしてカンバンに起票して）"
                  className="flex-1 bg-transparent text-sm text-slate-100 placeholder:text-slate-500 focus:outline-none resize-none max-h-36 leading-relaxed py-1"
                />
                {isRunning ? (
                  <button
                    type="button"
                    onClick={handleStopSession}
                    className="p-2 rounded-xl bg-rose-600 hover:bg-rose-500 text-white transition shrink-0"
                    title="停止"
                  >
                    <Square className="w-4 h-4" />
                  </button>
                ) : (
                  <button
                    type="submit"
                    data-testid="workspace-chat-send-btn"
                    disabled={sending || !prompt.trim()}
                    className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium disabled:opacity-40 transition shrink-0"
                  >
                    {sending ? <Loader2 className="w-4 h-4 animate-spin" /> : <Send className="w-4 h-4" />}
                    <span className="hidden sm:inline">送信</span>
                  </button>
                )}
              </div>
            </form>
          </section>

          {/* RIGHT SIDE PANEL: Compact Automations & Kanban Handoff (Desktop) */}
          <aside className="hidden lg:block w-80 xl:w-96 shrink-0 border-l border-slate-800/90 bg-slate-950/70 overflow-y-auto p-3.5">
            {sidePanelContent}
          </aside>

          {/* Mobile Drawer for Side Panel */}
          {mobilePanelOpen && (
            <div
              className="lg:hidden fixed inset-0 z-50 bg-black/60 flex justify-end"
              onClick={() => setMobilePanelOpen(false)}
            >
              <div
                onClick={(e) => e.stopPropagation()}
                className="w-full max-w-sm h-full bg-slate-950 border-l border-slate-800 flex flex-col"
              >
                <div className="flex items-center justify-between px-4 py-3 border-b border-slate-800">
                  <span className="text-xs font-semibold text-white">自動化・カンバン</span>
                  <button
                    type="button"
                    onClick={() => setMobilePanelOpen(false)}
                    className="p-1 rounded text-slate-400 hover:text-white"
                  >
                    <X className="w-4 h-4" />
                  </button>
                </div>
                <div className="flex-1 overflow-y-auto p-3.5">{sidePanelContent}</div>
              </div>
            </div>
          )}
        </div>
      )}

      {/* Simplified Workspace Create / Edit Modal (with collapsible Advanced Settings) */}
      <KanbanWorkspaceModal
        open={showCreateEditModal}
        workspace={editingWorkspace}
        projects={projects}
        agents={agents}
        tasks={tasks}
        simpleDefaults
        busy={modalBusy}
        onClose={() => {
          setShowCreateEditModal(false);
          setEditingWorkspace(null);
        }}
        onSave={handleSaveWorkspaceModal}
        onWorkspaceSynced={(updated) => {
          onKanbanWorkspacesChange((prev) => prev.map((w) => (w.id === updated.id ? updated : w)));
          setEditingWorkspace(updated);
        }}
        onDelete={handleDeleteWorkspaceModal}
        onOpenModelSettings={onOpenModelSettings}
      />
    </div>
  );
}
