import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Activity,
  AlertCircle,
  ArrowLeft,
  Bot,
  CalendarClock,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Clock,
  Cpu,
  Download,
  FileCode2,
  Folder,
  FolderGit2,
  FolderKanban,
  FolderPlus,
  GitBranch,
  GitCommit,
  Image as ImageIcon,
  ListOrdered,
  ListPlus,
  Loader2,
  LogIn,
  MessageSquare,
  PanelLeftClose,
  Paperclip,
  Plus,
  RefreshCw,
  Search,
  Send,
  Settings,
  Shield,
  ShieldAlert,
  SlidersHorizontal,
  Sparkles,
  Square,
  Terminal as TerminalIcon,
  Trash2,
  User,
  X,
  XCircle,
  Zap,
} from 'lucide-react';
import {
  Agent,
  AgentCommandsResponse,
  AgentSession,
  AutocompleteTrigger,
  FileEntry,
  GitWorktreeInfo,
  GitWorktreeListResult,
  KanbanColumnConfig,
  KanbanLabelDef,
  KanbanScheduleTask,
  KanbanSkillConfig,
  KanbanSortMode,
  KanbanWorkspace,
  KanbanWorkspaceModelChoice,
  LiveEvent,
  LocalHistoryDetailResponse,
  LocalHistoryEvent,
  LocalHistorySession,
  Project,
  ProviderCommand,
  SearchFilesResponse,
  SessionEvent,
  Task,
  Workspace,
  WorkspaceChatResponse,
  WorktreeLocationMode,
  apiFetch,
} from '../api/client';
import { ChatFilesDrawer } from '../components/ChatFilesDrawer';
import { ChatReviewPanel } from '../components/ChatReviewPanel';
import { ChatShellDrawer, ChatShellTab } from '../components/ChatShellDrawer';
import { ChatTimeline, TimelineItem } from '../components/ChatTimeline';
import { ComposerAutocompletePopup, ComposerCommandHintBar } from '../components/ComposerAutocomplete';
import { ImportProjectsModal } from '../components/ImportProjectsModal';
import { KanbanWorkspaceModal } from '../components/KanbanWorkspaceModal';
import { LocalPathPicker } from '../components/LocalPathPicker';
import { ModelSelect, formatEffortLabel } from '../components/ModelSelect';
import { ProviderQuotaBadge, ProviderQuotaDetails, invalidateAgentQuota, useProviderQuota } from '../components/ProviderQuota';
import { PromptQueuePanel } from '../components/PromptQueuePanel';
import { ProviderLoginModal } from '../components/ProviderLoginModal';
import {
  ProjectSelectOption,
  SearchableProjectSelect,
  buildProjectSelectOptions,
} from '../components/SearchableProjectSelect';
import { TerminalStatus } from '../components/TerminalPane';
import { WorkDirAutocomplete, WorkDirSuggestion } from '../components/WorkDirAutocomplete';
import { choiceKey, formatModelChoiceLabel } from '../components/WorkspaceModelPicker';
import { WorkspaceSidePanel } from '../components/WorkspaceSidePanel';
import { WorkspaceStudio } from '../components/WorkspaceStudio';
import { WorktreeActionModal, WorktreeModalTab } from '../components/WorktreeActionModal';
import { ShellLaunchRequest } from './ShellPage';
import {
  ChatShellTarget,
  buildChatShellTargetKey,
  resolveLocalSessionShellTarget,
  resolveManagedSessionShellTarget,
  resolveNewChatShellTarget,
  resolveWorktreeShellTarget,
} from '../utils/chatShell';
import {
  HistoryViewMode,
  ProjectConversationGroup,
  groupConversationsByProject,
  readInitialHistoryViewMode,
  relativeSubPath,
  resolveConversationProject,
  resolveEffectiveWorkDir,
  saveHistoryViewMode,
  shortDirPath,
} from '../utils/chatHistory';
import { parseTimestampMs } from '../utils/projectUsage';
import { resolveWorkspaceProjects } from '../utils/cel';
import {
  filterProjectsForAgent,
  getOfflineAllowedRootsMismatchReason,
  isKanbanWorkspaceCompatibleWithAgent,
  isProjectCompatibleWithAgent,
  probeAgentDirectoryExists,
  probeOnlineAgentsForDir,
  resolveShellAgentForProject,
} from '../utils/projects';
import {
  LastChatSettings,
  getPermissionModes,
  readLastChatSettings,
  saveLastChatSettings,
} from '../utils/chatSettings';
import { isProviderAuthErrorText, providerDisplayName, supportsProviderLogin } from '../utils/providerAuth';
import {
  QueueReason,
  QueuedPromptItem,
  QueuedPromptTarget,
  buildQueueTargetKey,
  classifySendError,
  createQueueItemId,
  detectUnresolvedAuthError,
  matchesLoginTarget,
  readPromptQueue,
  retargetQueuedItems,
  savePromptQueue,
} from '../utils/promptQueue';
import {
  combineLocalAndLiveEvents,
  hasPendingPermissionRequest,
  mergeLatestTurnEvents,
  mergeSessionEvents,
} from '../utils/sessionEvents';
import { useMediaQuery } from '../utils/mediaQuery';
import { ScrollDirection, ScrollDirectionTracker } from '../utils/scrollDirection';
import { extractInferredWriteTargets } from '../utils/reviewInference';
import { UnreadConversationMap, isUnifiedConversationUnread } from '../utils/unreadConversations';
import {
  AutomatedSessionKind,
  ConversationOrigin,
  ConversationOriginFilter,
  getAutomatedOriginMeta,
  getAutomatedSessionKind,
  getConversationOrigin,
  isAutomatedSession,
} from '../utils/conversationOrigin';
import {
  ComposerSuggestionItem,
  applyAutocompleteSelection,
  buildCommandSuggestions,
  buildFileMentionSuggestions,
  detectActiveAutocompleteToken,
  findLeadingSlashCommand,
  getFallbackCommandsForProvider,
  getTriggersForProvider,
  insertTriggerIntoPrompt,
  mergeCommandsWithFallback,
} from '../utils/composerAutocomplete';

export type ChatSelection =
  | { source: 'managed'; id: string }
  | { source: 'local'; agentId: string; id: string }
  | null;

interface DraftAttachment {
  id: string;
  name: string;
  mime_type: string;
  size: number;
  data_b64: string;
  preview_url?: string;
}

export interface ChatProjectLaunchRequest {
  project: Project;
  nonce: number;
}

export interface ChatWorkspaceLaunchRequest {
  workspaceId?: string;
  nonce: number;
}

const WORKSPACE_STARTER_PROMPTS = [
  '毎朝9時に依存関係の脆弱性を調べて、問題があればカンバンに起票して',
  'タスクがレビュー待ちに入ったら自動でコードレビューを走らせて',
  '1時間ごとに滞留や失敗しているタスクを監視してメモを更新して',
];

interface Props {
  projects: Project[];
  projectLastUsedMap?: Map<string, number>;
  agents: Agent[];
  workspaces: Workspace[];
  kanbanWorkspaces?: KanbanWorkspace[];
  onKanbanWorkspacesChange?: (
    updater: KanbanWorkspace[] | ((prev: KanbanWorkspace[]) => KanbanWorkspace[])
  ) => void;
  tasks: Task[];
  sessions: AgentSession[];
  localSessions: LocalHistorySession[];
  localLoading: boolean;
  localErrors: string[];
  selection: ChatSelection;
  onSelect: (sel: ChatSelection) => void;
  subView?: 'chat' | 'diff' | 'terminal' | 'files';
  onSubViewChange?: (sub: 'chat' | 'diff' | 'terminal' | 'files') => void;
  launchProject?: ChatProjectLaunchRequest | null;
  onConsumeLaunchProject?: () => void;
  launchWorkspace?: ChatWorkspaceLaunchRequest | null;
  onConsumeLaunchWorkspace?: () => void;
  sidebarOpen: boolean;
  sidebarDocked?: boolean;
  onSidebarOpenChange: (open: boolean) => void;
  onScrollDirection: (dir: ScrollDirection) => void;
  onGoBack: () => void;
  onRefreshAll: () => void;
  onRefreshLocal: (silent?: boolean) => void;
  onOpenTask: (task: Task) => void;
  onOpenKanban?: (workspaceId: string, task?: Task) => void;
  onOpenShellTab?: (req: Omit<ShellLaunchRequest, 'nonce'>) => void;
  onNavigateAgents: () => void;
  onOpenReviewSettings?: () => void;
  onOpenWorktreeSettings?: () => void;
  onOpenModelSettings?: () => void;
  liveEvents: LiveEvent[];
  wsConnected: boolean;
  syncGeneration: number;
  unreadConversations?: UnreadConversationMap;
  onMarkAllRead?: () => void;
}

interface UnifiedItem {
  key: string;
  selection: NonNullable<ChatSelection>;
  managed?: AgentSession;
  local?: LocalHistorySession;
  title: string;
  provider: string;
  agentName: string;
  status?: string;
  subtitle: string;
  workDir?: string;
  projectKey: string;
  projectName: string;
  projectPath?: string;
  projectId?: string;
  isRegisteredProject: boolean;
  isUnassignedProject: boolean;
  branch?: string;
  messageCount?: number;
  origin: ConversationOrigin;
  automatedKind: AutomatedSessionKind | null;
  unread: boolean;
  updatedAt: string;
}

const DEFAULT_PROJECT_PREVIEW_LIMIT = 3;

const PROVIDERS = [
  { id: 'agy', label: 'Antigravity (agy)' },
  { id: 'claude', label: 'Claude Code' },
  { id: 'codex', label: 'Codex' },
  { id: 'opencode', label: 'OpenCode' },
  { id: 'copilot', label: 'Copilot' },
  { id: 'shell', label: 'Shell' },
];

const PROVIDER_BADGE: Record<string, string> = {
  agy: 'bg-sky-500/15 text-sky-300 border-sky-500/30',
  claude: 'bg-amber-500/15 text-amber-300 border-amber-500/30',
  codex: 'bg-emerald-500/15 text-emerald-300 border-emerald-500/30',
  gemini: 'bg-sky-500/15 text-sky-300 border-sky-500/30',
  opencode: 'bg-violet-500/15 text-violet-300 border-violet-500/30',
  copilot: 'bg-cyan-500/15 text-cyan-300 border-cyan-500/30',
  shell: 'bg-slate-800 text-slate-300 border-slate-700',
};

function PermissionModeSelect({
  provider,
  value,
  onChange,
  fullWidth = false,
}: {
  provider?: string;
  value: string;
  onChange: (v: string) => void;
  fullWidth?: boolean;
}) {
  const options = getPermissionModes(provider);
  const current = options.find((o) => o.id === value) || options[0];
  const elevated = Boolean(current?.elevated);

  return (
    <div
      className={`inline-flex items-center gap-1.5 px-2 py-1 rounded-lg border text-xs transition min-w-0 ${
        fullWidth ? 'w-full py-1.5' : 'max-w-[180px]'
      } ${
        elevated
          ? 'bg-amber-500/10 border-amber-500/40 text-amber-200'
          : 'bg-slate-950 border-slate-800 text-slate-300'
      }`}
      title="Engine permission mode"
    >
      <Shield className={`w-3.5 h-3.5 shrink-0 ${elevated ? 'text-amber-400' : 'text-slate-400'}`} />
      <select
        aria-label="Permission mode"
        value={current?.id || 'default'}
        onChange={(e) => onChange(e.target.value)}
        className="bg-transparent text-xs focus:outline-none cursor-pointer pr-0.5 truncate min-w-0 w-full"
      >
        {options.map((opt) => (
          <option key={opt.id} value={opt.id} className="bg-slate-900 text-slate-100">
            {opt.label}
          </option>
        ))}
      </select>
    </div>
  );
}

function ActiveTurnElapsed({ startedAt }: { startedAt?: string }) {
  const [openedAt] = useState(Date.now);
  const [now, setNow] = useState(openedAt);
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, []);

  const start = Date.parse(startedAt || '');
  const seconds = Math.max(0, Math.floor((now - (start > 0 ? start : openedAt)) / 1000));
  return (
    <span className="text-[11px] font-mono text-indigo-300/75 shrink-0 tabular-nums">
      経過時間 {Math.floor(seconds / 60)}:{String(seconds % 60).padStart(2, '0')}
    </span>
  );
}

function useIsMobileViewport(): boolean {
  return useMediaQuery('(max-width: 639px)');
}

function useIsCoarsePointer(): boolean {
  return useMediaQuery('(pointer: coarse)');
}

function relativeTime(iso?: string): string {
  if (!iso) return '';
  const ts = new Date(iso).getTime();
  if (Number.isNaN(ts)) return '';
  const diffSec = Math.max(0, Math.floor((Date.now() - ts) / 1000));
  if (diffSec < 60) return 'now';
  const min = Math.floor(diffSec / 60);
  if (min < 60) return `${min}m`;
  const hr = Math.floor(min / 60);
  if (hr < 24) return `${hr}h`;
  const days = Math.floor(hr / 24);
  if (days < 30) return `${days}d`;
  return new Date(iso).toLocaleDateString();
}

function shortPath(p?: string): string {
  if (!p) return '';
  const cleaned = p.replace(/\/+$/, '');
  const parts = cleaned.split('/');
  if (parts.length <= 2) return cleaned;
  return parts.slice(-2).join('/');
}

function formatBytes(n: number): string {
  if (n < 1024) return `${n}B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)}KB`;
  return `${(n / (1024 * 1024)).toFixed(1)}MB`;
}

function StatusIcon({ status }: { status: string }) {
  switch (status) {
    case 'running':
      return <Activity className="w-3.5 h-3.5 text-indigo-400 shrink-0" />;
    case 'waiting_permission':
      return <ShieldAlert className="w-3.5 h-3.5 text-amber-400 shrink-0" />;
    case 'completed':
      return <CheckCircle2 className="w-3.5 h-3.5 text-emerald-400 shrink-0" />;
    case 'failed':
      return <XCircle className="w-3.5 h-3.5 text-rose-400 shrink-0" />;
    default:
      return <Clock className="w-3.5 h-3.5 text-slate-500 shrink-0" />;
  }
}

function StatusBadge({ status }: { status?: string }) {
  const style = 'shrink-0 whitespace-nowrap text-[10px] px-1.5 py-0.2 rounded border';
  switch (status) {
    case 'waiting_permission':
      return <span className={`${style} bg-amber-500/20 border-amber-400/40 text-amber-200`}>承認待ち</span>;
    case 'running':
      return <span className={`${style} bg-indigo-500/20 border-indigo-400/40 text-indigo-200`}>処理中</span>;
    case 'failed':
      return <span className={`${style} bg-rose-500/15 border-rose-500/35 text-rose-300`}>失敗</span>;
    default:
      return null;
  }
}

function ConversationHeading({
  title, status, onGoBack, children,
}: {
  title?: string;
  status?: string;
  onGoBack: () => void;
  children: React.ReactNode;
}) {
  return (
    <div className="flex items-center gap-2 min-w-0 flex-1">
      <button
        type="button"
        onClick={onGoBack}
        className="p-1.5 rounded-lg hover:bg-slate-900 text-slate-400 hover:text-slate-100 shrink-0"
        title="戻る"
      >
        <ArrowLeft className="w-4 h-4" />
      </button>
      {status ? <StatusIcon status={status} /> : <MessageSquare className="w-3.5 h-3.5 text-slate-400 shrink-0" />}
      <div className="min-w-0 flex-1" aria-busy={!title}>
        <div className="h-5 text-sm font-semibold text-white truncate" title={title}>
          {title || <span className="inline-block h-3 w-40 max-w-full rounded bg-slate-800" />}
        </div>
        <div className="flex items-center gap-1.5 min-h-5 text-[11px] text-slate-400">
          {/* Only the metadata scrolls on narrow screens. The status always stays in view. */}
          <div className="flex items-center gap-1.5 min-w-0 whitespace-nowrap overflow-x-auto no-scrollbar [&>*]:shrink-0">
            {title ? children : <span className="h-2.5 w-24 rounded bg-slate-800" />}
          </div>
          <StatusBadge status={status} />
        </div>
      </div>
    </div>
  );
}

function readFileAsDraft(file: File): Promise<DraftAttachment> {
  return new Promise((resolve, reject) => {
    if (file.size > 10 * 1024 * 1024) {
      reject(new Error(`"${file.name}" は 10MB を超えています`));
      return;
    }
    const reader = new FileReader();
    reader.onerror = () => reject(new Error(`"${file.name}" の読み込みに失敗しました`));
    reader.onload = () => {
      const dataUrl = String(reader.result || '');
      const comma = dataUrl.indexOf(',');
      const b64 = comma >= 0 ? dataUrl.slice(comma + 1) : dataUrl;
      const mime = file.type || 'application/octet-stream';
      const fallbackExt = mime.startsWith('image/') ? `.${mime.split('/')[1]?.split('+')[0] || 'png'}` : '';
      const name = file.name && file.name !== 'image.png' ? file.name : `pasted-${Date.now()}${fallbackExt}`;
      resolve({
        id: `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
        name,
        mime_type: mime,
        size: file.size,
        data_b64: b64,
        preview_url: mime.startsWith('image/') ? dataUrl : undefined,
      });
    };
    reader.readAsDataURL(file);
  });
}

export function ChatPage({
  projects,
  projectLastUsedMap,
  agents,
  workspaces,
  kanbanWorkspaces = [],
  onKanbanWorkspacesChange,
  tasks,
  sessions,
  localSessions,
  localLoading,
  localErrors,
  selection,
  onSelect,
  subView,
  onSubViewChange,
  launchProject,
  onConsumeLaunchProject,
  launchWorkspace,
  onConsumeLaunchWorkspace,
  sidebarOpen,
  sidebarDocked = false,
  onSidebarOpenChange,
  onScrollDirection,
  onGoBack,
  onRefreshAll,
  onRefreshLocal,
  onOpenTask,
  onOpenKanban,
  onOpenShellTab,
  onNavigateAgents,
  onOpenReviewSettings,
  onOpenWorktreeSettings,
  onOpenModelSettings,
  liveEvents,
  wsConnected,
  syncGeneration,
  unreadConversations = {},
  onMarkAllRead,
}: Props) {
  const [originFilter, setOriginFilter] = useState<ConversationOriginFilter>('user');
  const [statusFilter, setStatusFilter] = useState<'all' | 'unread' | 'active'>('all');
  const [historyViewMode, setHistoryViewMode] = useState<HistoryViewMode>(() => readInitialHistoryViewMode());
  const [collapsedProjects, setCollapsedProjects] = useState<Record<string, boolean>>({});
  const [expandedProjects, setExpandedProjects] = useState<Record<string, boolean>>({});
  const [search, setSearch] = useState('');
  const [historyProjectFilter, setHistoryProjectFilter] = useState('');

  const handleHistoryViewModeChange = useCallback((mode: HistoryViewMode) => {
    setHistoryViewMode(mode);
    saveHistoryViewMode(mode);
  }, []);

  // Managed session active view state
  const [localManagedSubView, setLocalManagedSubView] = useState<'chat' | 'diff' | 'terminal' | 'files'>('chat');
  const managedSubView = subView ?? localManagedSubView;
  const setManagedSubView = useCallback(
    (next: 'chat' | 'diff' | 'terminal' | 'files') => {
      setLocalManagedSubView(next);
      onSubViewChange?.(next);
    },
    [onSubViewChange]
  );
  const [managedEvents, setManagedEvents] = useState<SessionEvent[]>([]);
  const [managedEventsLoading, setManagedEventsLoading] = useState(false);
  const [reviewRefreshSignal, setReviewRefreshSignal] = useState(0);

  // Local session active view state (supports inline native resume continuation!)
  const [localDetail, setLocalDetail] = useState<LocalHistorySession | null>(null);
  const [localEvents, setLocalEvents] = useState<LocalHistoryEvent[]>([]);
  const [localDetailLoading, setLocalDetailLoading] = useState(false);
  const [localDetailErr, setLocalDetailErr] = useState('');
  const [localContinueSessionId, setLocalContinueSessionId] = useState<string>('');
  const [localLiveEvents, setLocalLiveEvents] = useState<SessionEvent[]>([]);

  // Shared always-visible composer state (New Chat / Managed Follow-up / Local Continue)
  const lastChatSettingsRef = useRef<LastChatSettings | null>(null);
  const lastChatSettingsInitializedRef = useRef(false);
  if (!lastChatSettingsInitializedRef.current) {
    lastChatSettingsRef.current = readLastChatSettings();
    lastChatSettingsInitializedRef.current = true;
  }
  const initialLastSettings = lastChatSettingsRef.current;

  const [prompt, setPrompt] = useState('');
  const [cursorPos, setCursorPos] = useState(0);
  const [harnessCommands, setHarnessCommands] = useState<ProviderCommand[]>([]);
  const [harnessTriggers, setHarnessTriggers] = useState<AutocompleteTrigger[]>(() =>
    getTriggersForProvider(initialLastSettings?.provider || 'agy')
  );
  const [commandsLoading, setCommandsLoading] = useState(false);
  const [commandsRefreshEpoch, setCommandsRefreshEpoch] = useState(0);
  const lastHandledCommandsRefreshRef = useRef(0);
  const [modelPickerOpenEpoch, setModelPickerOpenEpoch] = useState(0);
  const [mentionFiles, setMentionFiles] = useState<FileEntry[]>([]);
  const [mentionFilesLoading, setMentionFilesLoading] = useState(false);
  const [autocompleteActiveIndex, setAutocompleteActiveIndex] = useState(0);
  const [dismissedAutocompleteKey, setDismissedAutocompleteKey] = useState('');
  const commandsCacheRef = useRef<Map<string, { commands: ProviderCommand[]; triggers: AutocompleteTrigger[] }>>(new Map());
  const composerFormRef = useRef<HTMLFormElement | null>(null);
  const [attachments, setAttachments] = useState<DraftAttachment[]>([]);
  const [dragOver, setDragOver] = useState(false);
  const [selectedProjectId, setSelectedProjectId] = useState<string>(() => initialLastSettings?.projectId || '');
  const [selectedKanbanWorkspaceId, setSelectedKanbanWorkspaceId] = useState<string>('');
  const [workspacePanelDesktopOpen, setWorkspacePanelDesktopOpen] = useState(true);
  const [workspacePanelMobileOpen, setWorkspacePanelMobileOpen] = useState(false);
  const [selectedWorkspaceModelKey, setSelectedWorkspaceModelKey] = useState('');
  const [showWorkspaceModal, setShowWorkspaceModal] = useState(false);
  const [editingKanbanWorkspace, setEditingKanbanWorkspace] = useState<KanbanWorkspace | null>(null);
  const [workspaceModalBusy, setWorkspaceModalBusy] = useState(false);
  const isDesktopWorkspacePanel = useMediaQuery('(min-width: 1024px)');
  const [selectedAgentId, setSelectedAgentId] = useState<string>(() => initialLastSettings?.agentId || '');
  const [workDir, setWorkDir] = useState<string>(() => initialLastSettings?.workDir || '');
  const [chatExecMode, setChatExecMode] = useState<'local' | 'worktree'>('local');
  const [worktreeAction, setWorktreeAction] = useState<'create' | 'existing'>('create');
  const [newWtBranch, setNewWtBranch] = useState('');
  const [newWtBaseBranch, setNewWtBaseBranch] = useState('');
  const [newWtLocationMode, setNewWtLocationMode] = useState<WorktreeLocationMode>('agent_default');
  const [newWtCustomBaseDir, setNewWtCustomBaseDir] = useState('');
  const [selectedExistingWorktreePath, setSelectedExistingWorktreePath] = useState('');
  const [repoWorktreesData, setRepoWorktreesData] = useState<GitWorktreeListResult | null>(null);
  const [repoWorktreesLoading, setRepoWorktreesLoading] = useState(false);
  const [worktreeRefreshEpoch, setWorktreeRefreshEpoch] = useState(0);
  const [removingWtPath, setRemovingWtPath] = useState('');
  const [worktreeModal, setWorktreeModal] = useState<{
    agentId: string;
    workDir: string;
    initialTab: WorktreeModalTab;
    defaultTitle?: string;
  } | null>(null);
  const [chatShellTabs, setChatShellTabs] = useState<ChatShellTab[]>([]);
  const [activeChatShellTabId, setActiveChatShellTabId] = useState<string>('');
  const [chatShellOpen, setChatShellOpen] = useState(false);
  const [chatFilesOpen, setChatFilesOpen] = useState(false);
  const chatShellTabsRef = useRef<ChatShellTab[]>(chatShellTabs);
  chatShellTabsRef.current = chatShellTabs;
  const [provider, setProvider] = useState<string>(() => initialLastSettings?.provider || 'agy');
  const [providerTouched, setProviderTouched] = useState<boolean>(() => Boolean(initialLastSettings?.provider));
  const [model, setModel] = useState<string>(() => initialLastSettings?.model || '');
  const [reasoningEffort, setReasoningEffort] = useState<string>(() => initialLastSettings?.reasoningEffort || '');
  const [permissionMode, setPermissionMode] = useState<string>(() => initialLastSettings?.permissionMode || 'default');
  const [busy, setBusy] = useState(false);
  const [errMsg, setErrMsg] = useState('');
  const [queueNotice, setQueueNotice] = useState('');
  const [promptQueue, setPromptQueue] = useState<QueuedPromptItem[]>(() => readPromptQueue());
  const [queuePaused, setQueuePaused] = useState(false);
  const [sendingQueueItemId, setSendingQueueItemId] = useState<string | null>(null);
  const [sessionTurnEpoch, setSessionTurnEpoch] = useState(0);
  const [authClearEpoch, setAuthClearEpoch] = useState(0);

  const modelTouchedKeyRef = useRef<string>('');
  const promptQueueRef = useRef<QueuedPromptItem[]>(promptQueue);
  promptQueueRef.current = promptQueue;
  const queueDrainingRef = useRef(false);
  const locallyStartedSessionsRef = useRef<Set<string>>(new Set());
  const lastSubmittedTurnRef = useRef<
    Record<
      string,
      {
        targetKey: string;
        target: QueuedPromptTarget;
        prompt: string;
        attachments: DraftAttachment[];
        autoQueued: boolean;
      }
    >
  >({});
  const clearedAuthSigsRef = useRef<Set<string>>(new Set());
  const prevOnlineAgentIdsRef = useRef<Set<string>>(new Set());
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);
  const mobileSettingsRef = useRef<HTMLDivElement | null>(null);
  const isMobileViewport = useIsMobileViewport();
  const isCoarsePointer = useIsCoarsePointer();
  const isDesktopRightShell = useMediaQuery('(min-width: 1024px)');
  const isDesktopEnterToSend = !isMobileViewport && !isCoarsePointer;
  const [mobileSettingsOpen, setMobileSettingsOpen] = useState(false);
  const newChatScrollRef = useRef<HTMLDivElement | null>(null);
  const newChatScrollTrackerRef = useRef<ScrollDirectionTracker>(new ScrollDirectionTracker());
  const lastEventSeqRef = useRef<number>(0);
  const managedEventsRef = useRef<SessionEvent[]>([]);
  const managedEventsSessionIdRef = useRef<string>('');
  const localLiveEventsRef = useRef<SessionEvent[]>([]);
  const localLiveEventsSessionIdRef = useRef<string>('');
  const localContinueSessionIdRef = useRef<string>(localContinueSessionId);
  localContinueSessionIdRef.current = localContinueSessionId;
  const sessionsRef = useRef<AgentSession[]>(sessions);
  sessionsRef.current = sessions;
  const prevActiveStatusRef = useRef<string>('');
  const localVersionRef = useRef<string>('');
  const localEventsLenRef = useRef<number>(0);
  const localUpdatedAtRef = useRef<string>('');
  const localDetailInFlightRef = useRef<boolean>(false);
  const localHandoffTimersRef = useRef<number[]>([]);
  const localHandoffGenRef = useRef<number>(0);

  useEffect(() => {
    managedEventsRef.current = managedEvents;
  }, [managedEvents]);

  useEffect(() => {
    localLiveEventsRef.current = localLiveEvents;
  }, [localLiveEvents]);

  useEffect(() => {
    savePromptQueue(promptQueue);
  }, [promptQueue]);

  const clearLocalHandoffTimers = useCallback(() => {
    localHandoffGenRef.current += 1;
    for (const id of localHandoffTimersRef.current) {
      window.clearTimeout(id);
    }
    localHandoffTimersRef.current = [];
  }, []);

  useEffect(() => () => clearLocalHandoffTimers(), [clearLocalHandoffTimers]);

  // Quick Create & Import Project modals
  const [showNewProject, setShowNewProject] = useState(false);
  const [showImportProjects, setShowImportProjects] = useState(false);
  const [projName, setProjName] = useState('');
  const [projRepoPath, setProjRepoPath] = useState('');
  const [projRepoURL, setProjRepoURL] = useState('');
  const [projAgentId, setProjAgentId] = useState('');
  const [projProvider, setProjProvider] = useState('agy');

  // Interactive Provider CLI Login modal (triggered on login/auth errors)
  const [loginModal, setLoginModal] = useState<{
    agentId: string;
    agentName?: string;
    provider: string;
    workDir?: string;
    retrySessionId?: string;
    retryPrompt?: string;
  } | null>(null);

  const workspaceMap = useMemo(() => new Map(workspaces.map((w) => [w.id, w])), [workspaces]);
  const projectMap = useMemo(() => new Map(projects.map((p) => [p.id, p])), [projects]);
  const taskMap = useMemo(() => new Map(tasks.map((t) => [t.id, t])), [tasks]);
  const agentMap = useMemo(() => new Map(agents.map((a) => [a.id, a])), [agents]);

  const selectedProjectObj = useMemo(
    () => (selectedProjectId ? projectMap.get(selectedProjectId) || null : null),
    [selectedProjectId, projectMap]
  );

  const explicitOrAssignedAgentId = selectedAgentId || selectedProjectObj?.agent_id || '';
  const newChatBaseDir = workDir.trim() || (selectedProjectObj?.repo_path || '').trim();
  const effectiveNewChatWorkDir =
    chatExecMode === 'worktree' && worktreeAction === 'existing' && selectedExistingWorktreePath.trim()
      ? selectedExistingWorktreePath.trim()
      : newChatBaseDir;

  // Verify explicit work_dir / project directory actually exists on target machine on New Chat
  const [workDirCheck, setWorkDirCheck] = useState<{
    mode: 'explicit' | 'auto';
    agentId: string;
    path: string;
    status: 'idle' | 'checking' | 'exists' | 'missing';
    reason?: string;
  }>({ mode: 'explicit', agentId: '', path: '', status: 'idle' });

  const onlineAgentsSig = useMemo(
    () =>
      agents
        .filter((a) => a.status === 'online')
        .map((a) => `${a.id}:${(a.allowed_roots || []).join('|')}`)
        .join(','),
    [agents]
  );
  const explicitOrAssignedAgent = explicitOrAssignedAgentId
    ? agentMap.get(explicitOrAssignedAgentId) || null
    : null;

  useEffect(() => {
    if (selection !== null || selectedKanbanWorkspaceId || !effectiveNewChatWorkDir) {
      setWorkDirCheck({ mode: 'explicit', agentId: '', path: '', status: 'idle' });
      return;
    }
    const probePath = effectiveNewChatWorkDir;
    let cancelled = false;

    if (explicitOrAssignedAgentId) {
      if (!explicitOrAssignedAgent || explicitOrAssignedAgent.status !== 'online') {
        setWorkDirCheck({
          mode: 'explicit',
          agentId: explicitOrAssignedAgentId,
          path: probePath,
          status: 'idle',
        });
        return;
      }
      const probeAgentId = explicitOrAssignedAgent.id;
      const probeAgentName = explicitOrAssignedAgent.name;
      setWorkDirCheck({ mode: 'explicit', agentId: probeAgentId, path: probePath, status: 'checking' });
      probeAgentDirectoryExists(probeAgentId, probePath).then((res) => {
        if (cancelled) return;
        if (res.status === 'missing') {
          setWorkDirCheck({
            mode: 'explicit',
            agentId: probeAgentId,
            path: probePath,
            status: 'missing',
            reason:
              res.errorMessage ||
              `選択中のマシン（${probeAgentName}）にディレクトリ「${probePath}」が存在しないため、このマシンでは開けません。`,
          });
        } else if (res.status === 'exists') {
          setWorkDirCheck({ mode: 'explicit', agentId: probeAgentId, path: probePath, status: 'exists' });
        } else {
          // Ignore transient proxy/network errors during background existence probe;
          // server and agent still enforce fail-closed validation on execution.
          setWorkDirCheck({ mode: 'explicit', agentId: probeAgentId, path: probePath, status: 'idle' });
        }
      });
      return () => {
        cancelled = true;
      };
    }

    const curOnline = agents.filter((a) => a.status === 'online');
    if (curOnline.length === 0) {
      setWorkDirCheck({ mode: 'auto', agentId: '', path: probePath, status: 'idle' });
      return;
    }
    setWorkDirCheck({ mode: 'auto', agentId: '', path: probePath, status: 'checking' });
    probeOnlineAgentsForDir(curOnline, probePath).then((res) => {
      if (cancelled) return;
      if (res.status === 'exists' && res.agent) {
        setWorkDirCheck({ mode: 'auto', agentId: res.agent.id, path: probePath, status: 'exists' });
      } else if (res.status === 'missing') {
        setWorkDirCheck({
          mode: 'auto',
          agentId: '',
          path: probePath,
          status: 'missing',
          reason: `オンラインのマシンにディレクトリ「${probePath}」が存在しないため、メッセージを送信できません。`,
        });
      } else {
        setWorkDirCheck({ mode: 'auto', agentId: '', path: probePath, status: 'idle' });
      }
    });
    return () => {
      cancelled = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [
    selection,
    selectedKanbanWorkspaceId,
    explicitOrAssignedAgentId,
    explicitOrAssignedAgent?.name,
    explicitOrAssignedAgent?.status,
    onlineAgentsSig,
    effectiveNewChatWorkDir,
  ]);

  const targetAgent = useMemo(() => {
    if (selectedAgentId) return agentMap.get(selectedAgentId) || null;
    if (selectedProjectObj?.agent_id) {
      return agentMap.get(selectedProjectObj.agent_id) || null;
    }
    if (
      effectiveNewChatWorkDir &&
      workDirCheck.mode === 'auto' &&
      workDirCheck.status === 'exists' &&
      workDirCheck.path === effectiveNewChatWorkDir &&
      workDirCheck.agentId
    ) {
      const resolved = agentMap.get(workDirCheck.agentId);
      if (resolved && resolved.status === 'online') return resolved;
    }
    if (selectedProjectObj) {
      const matched = resolveShellAgentForProject(selectedProjectObj, agents);
      if (matched) return matched;
    }
    return agents.find((a) => a.status === 'online') || null;
  }, [selectedAgentId, selectedProjectObj, effectiveNewChatWorkDir, workDirCheck, agentMap, agents]);

  const isNewChatDirCheckPending = useMemo(() => {
    if (selection !== null || selectedKanbanWorkspaceId || !effectiveNewChatWorkDir) return false;
    if (explicitOrAssignedAgentId) {
      const ag = agentMap.get(explicitOrAssignedAgentId);
      if (!ag || ag.status !== 'online') return false;
      return (
        workDirCheck.mode !== 'explicit' ||
        workDirCheck.agentId !== ag.id ||
        workDirCheck.path !== effectiveNewChatWorkDir ||
        workDirCheck.status === 'checking'
      );
    }
    if (!agents.some((a) => a.status === 'online')) return false;
    return (
      workDirCheck.mode !== 'auto' ||
      workDirCheck.path !== effectiveNewChatWorkDir ||
      workDirCheck.status === 'checking'
    );
  }, [
    selection,
    selectedKanbanWorkspaceId,
    effectiveNewChatWorkDir,
    explicitOrAssignedAgentId,
    agentMap,
    agents,
    workDirCheck,
  ]);

  const newChatTargetBlockedReason = useMemo<string | null>(() => {
    if (selection !== null || selectedKanbanWorkspaceId) return null;
    if (selectedProjectObj?.agent_id) {
      const assignedId = selectedProjectObj.agent_id;
      const assignedAgent = agentMap.get(assignedId);
      if (selectedAgentId && selectedAgentId !== assignedId) {
        const currentName = agentMap.get(selectedAgentId)?.name || selectedAgentId;
        return `プロジェクト「${selectedProjectObj.name}」は ${assignedAgent?.name || assignedId} に割り当てられているため、${currentName} では開けません。`;
      }
      if (!assignedAgent && agents.length > 0) {
        return `プロジェクト「${selectedProjectObj.name}」の割り当て先マシンが見つかりません。プロジェクト設定でマシンを更新してください。`;
      }
    }
    if (explicitOrAssignedAgentId && effectiveNewChatWorkDir) {
      const offlineMismatch = getOfflineAllowedRootsMismatchReason(
        agentMap.get(explicitOrAssignedAgentId),
        effectiveNewChatWorkDir
      );
      if (offlineMismatch) {
        return offlineMismatch;
      }
    }
    if (effectiveNewChatWorkDir && workDirCheck.status === 'missing' && workDirCheck.path === effectiveNewChatWorkDir) {
      if (explicitOrAssignedAgentId && workDirCheck.mode === 'explicit' && workDirCheck.agentId === explicitOrAssignedAgentId) {
        const agName = agentMap.get(explicitOrAssignedAgentId)?.name || explicitOrAssignedAgentId;
        return (
          workDirCheck.reason ||
          `選択中のマシン（${agName}）にディレクトリ「${effectiveNewChatWorkDir}」が存在しないため、このマシンでは開けません。`
        );
      }
      if (!explicitOrAssignedAgentId && workDirCheck.mode === 'auto') {
        return (
          workDirCheck.reason ||
          `オンラインのマシンにディレクトリ「${effectiveNewChatWorkDir}」が存在しないため、メッセージを送信できません。`
        );
      }
    }
    return null;
  }, [
    selection,
    selectedKanbanWorkspaceId,
    selectedProjectObj,
    selectedAgentId,
    explicitOrAssignedAgentId,
    agentMap,
    agents.length,
    effectiveNewChatWorkDir,
    workDirCheck,
  ]);

  const installedProviders = useMemo(() => new Set(targetAgent?.providers || []), [targetAgent]);

  // Discover existing git worktrees & branches for the selected repository on New Chat screen
  const effectiveNewChatRepoProbe = newChatBaseDir || targetAgent?.allowed_roots?.[0] || '';
  useEffect(() => {
    setRepoWorktreesData(null);
    setSelectedExistingWorktreePath('');
    setNewWtBaseBranch('');
    if (selection !== null || !targetAgent || targetAgent.status !== 'online' || !effectiveNewChatRepoProbe) {
      return;
    }
    let cancelled = false;
    setRepoWorktreesLoading(true);
    apiFetch<GitWorktreeListResult>(
      `/api/v1/agents/${encodeURIComponent(targetAgent.id)}/git/worktrees?work_dir=${encodeURIComponent(effectiveNewChatRepoProbe)}`
    )
      .then((res) => {
        if (cancelled) return;
        setRepoWorktreesData(res);
        if (res.is_git_repo) {
          setNewWtBaseBranch((prev) =>
            prev && res.branches?.includes(prev) ? prev : res.default_branch || 'main'
          );
          setSelectedExistingWorktreePath((prev) => {
            if (prev && res.worktrees.some((w) => w.path === prev)) return prev;
            const nonMain = res.worktrees.find((w) => !w.is_main);
            return nonMain?.path || res.worktrees[0]?.path || '';
          });
        }
      })
      .catch(() => {
        if (!cancelled) setRepoWorktreesData(null);
      })
      .finally(() => {
        if (!cancelled) setRepoWorktreesLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [selection, targetAgent?.id, targetAgent?.status, effectiveNewChatRepoProbe, worktreeRefreshEpoch]);

  const handleRemoveInlineWorktree = useCallback(
    async (wt: GitWorktreeInfo) => {
      if (!targetAgent || wt.is_main) return;
      setRemovingWtPath(wt.path);
      setErrMsg('');
      try {
        await apiFetch(`/api/v1/agents/${encodeURIComponent(targetAgent.id)}/git/worktrees`, {
          method: 'DELETE',
          body: JSON.stringify({
            repo_path: repoWorktreesData?.repo_root || effectiveNewChatRepoProbe,
            worktree_path: wt.path,
            force: false,
            prune: true,
          }),
        });
        setWorktreeRefreshEpoch((n) => n + 1);
      } catch (e: any) {
        setErrMsg(e.message || 'Worktree の削除に失敗しました');
      } finally {
        setRemovingWtPath('');
      }
    },
    [targetAgent, repoWorktreesData?.repo_root, effectiveNewChatRepoProbe]
  );

  // Build quick working-directory suggestions (narrowed by remote -> project -> workspace)
  const recentWorkDirs = useMemo<WorkDirSuggestion[]>(() => {
    const out: WorkDirSuggestion[] = [];
    const seen = new Set<string>();
    const add = (rawPath: string | undefined, label: string | undefined, kind: 'project' | 'recent') => {
      const p = (rawPath || '').trim().replace(/\/+$/, '');
      if (!p || !p.startsWith('/') || seen.has(p)) return;
      seen.add(p);
      out.push({ path: p, label, kind });
    };

    const selectedProject = selectedProjectId ? projectMap.get(selectedProjectId) || null : null;
    if (selectedProject && (!targetAgent || isProjectCompatibleWithAgent(selectedProject, targetAgent.id))) {
      const cleanRepo = (selectedProject.repo_path || '').trim().replace(/\/+$/, '');
      const projectWorkspaceIds = new Set<string>();
      add(cleanRepo, selectedProject.name, 'project');
      for (const w of workspaces) {
        if (w.project_id !== selectedProject.id) continue;
        if (targetAgent && w.agent_id && w.agent_id !== targetAgent.id) continue;
        projectWorkspaceIds.add(w.id);
        add(w.worktree_path, w.branch || w.name, 'project');
      }
      if (repoWorktreesData?.is_git_repo) {
        for (const wt of repoWorktreesData.worktrees || []) {
          add(wt.path, wt.branch || undefined, 'project');
        }
      }
      const isUnderProject = (dir?: string) => {
        const clean = (dir || '').trim().replace(/\/+$/, '');
        if (!clean || !cleanRepo) return false;
        return clean === cleanRepo || clean.startsWith(`${cleanRepo}/`);
      };
      for (const s of sessions) {
        if (targetAgent && s.agent_id !== targetAgent.id) continue;
        if ((s.workspace_id && projectWorkspaceIds.has(s.workspace_id)) || isUnderProject(s.work_dir)) {
          add(s.work_dir, undefined, 'recent');
        }
      }
      for (const ls of localSessions) {
        if (targetAgent && ls.agent_id !== targetAgent.id) continue;
        if (isUnderProject(ls.cwd)) {
          add(ls.cwd, undefined, 'recent');
        }
      }
      return out;
    }

    for (const proj of projects) {
      if (targetAgent && !isProjectCompatibleWithAgent(proj, targetAgent.id)) continue;
      add(proj.repo_path, proj.name, 'project');
    }
    for (const w of workspaces) {
      if (targetAgent && w.agent_id && w.agent_id !== targetAgent.id) continue;
      add(w.worktree_path, w.branch || w.name, 'project');
    }
    for (const s of sessions) {
      if (targetAgent && s.agent_id !== targetAgent.id) continue;
      add(s.work_dir, undefined, 'recent');
    }
    for (const ls of localSessions) {
      if (targetAgent && ls.agent_id !== targetAgent.id) continue;
      add(ls.cwd, undefined, 'recent');
    }
    return out;
  }, [projects, projectMap, selectedProjectId, workspaces, repoWorktreesData, sessions, localSessions, targetAgent]);

  // Auto-select the best installed provider on the target online agent unless user picked one
  useEffect(() => {
    if (providerTouched || !targetAgent?.providers?.length) return;
    const preferred = ['agy', 'claude', 'codex', 'opencode', 'copilot', 'shell'];
    const best = preferred.find((p) => targetAgent.providers.includes(p));
    if (best) setProvider(best);
  }, [targetAgent, providerTouched]);

  // Clear stale restored agent/project IDs once live lists finish loading
  useEffect(() => {
    const savedAgentId = lastChatSettingsRef.current?.agentId;
    if (!savedAgentId || selectedAgentId !== savedAgentId || agents.length === 0) return;
    if (!agents.some((a) => a.id === savedAgentId && a.status !== 'revoked')) {
      setSelectedAgentId('');
    }
  }, [agents, selectedAgentId]);

  useEffect(() => {
    const savedProjectId = lastChatSettingsRef.current?.projectId;
    if (!savedProjectId || selectedProjectId !== savedProjectId || projects.length === 0) return;
    const proj = projects.find((p) => p.id === savedProjectId);
    if (!proj) {
      setSelectedProjectId('');
      return;
    }
    if (selectedAgentId && !isProjectCompatibleWithAgent(proj, selectedAgentId)) {
      setSelectedProjectId('');
      if (proj.repo_path && workDir.trim() === proj.repo_path.trim()) {
        setWorkDir('');
      }
    }
  }, [projects, selectedProjectId, selectedAgentId, workDir]);

  // Close overlay drawer on Escape (keep docked desktop sidebar open)
  useEffect(() => {
    if (!sidebarOpen || sidebarDocked) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onSidebarOpenChange(false);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [sidebarOpen, sidebarDocked, onSidebarOpenChange]);

  // Unified conversation list: merge Vibe Planet sessions with native local CLI threads
  // by (agent_id, external_session_id) so each conversation appears exactly once.
  const allUnifiedItems = useMemo<UnifiedItem[]>(() => {
    const isSessionActive = (s?: AgentSession) =>
      s?.status === 'running' || s?.status === 'waiting_permission';

    // Map (agent_id, external_session_id) -> best linked managed session
    const managedByExt = new Map<string, AgentSession>();
    for (const s of sessions) {
      if (!s.external_session_id) continue;
      const extKey = `${s.agent_id}:${s.external_session_id}`;
      const existing = managedByExt.get(extKey);
      if (!existing) {
        managedByExt.set(extKey, s);
      } else if (isSessionActive(s) && !isSessionActive(existing)) {
        managedByExt.set(extKey, s);
      } else if (
        isSessionActive(s) === isSessionActive(existing) &&
        (s.updated_at || s.created_at).localeCompare(existing.updated_at || existing.created_at) > 0
      ) {
        managedByExt.set(extKey, s);
      }
    }

    const consumedExtKeys = new Set<string>();
    const items: UnifiedItem[] = [];

    for (const ls of localSessions) {
      const extKey = ls.external_session_id ? `${ls.agent_id}:${ls.external_session_id}` : '';
      const linked = extKey ? managedByExt.get(extKey) : undefined;
      if (linked && extKey) {
        consumedExtKeys.add(extKey);
      }
      const ws = linked?.workspace_id ? workspaceMap.get(linked.workspace_id) : undefined;
      const task = linked?.task_id ? taskMap.get(linked.task_id) : undefined;
      const proj =
        (linked?.project_id ? projectMap.get(linked.project_id) : undefined) ||
        (ws ? projectMap.get(ws.project_id) : undefined) ||
        (task ? projectMap.get(task.project_id) : undefined);
      const ag = agentMap.get(ls.agent_id);
      const rawWorkDir = resolveEffectiveWorkDir(ls.cwd, linked?.work_dir, ws?.worktree_path);
      const resolvedProj = resolveConversationProject({
        projects,
        projectMap,
        agentId: ls.agent_id,
        projectId: linked?.project_id,
        workspace: ws,
        task,
        workDir: rawWorkDir,
      });

      const localUpdated = ls.updated_at || ls.created_at || '';
      const managedUpdated = linked?.updated_at || linked?.created_at || '';
      const updatedAt = managedUpdated > localUpdated ? managedUpdated : localUpdated;

      const itemOrigin = getConversationOrigin(linked);
      const itemAutomatedKind = getAutomatedSessionKind(linked);
      const sel: NonNullable<ChatSelection> =
        linked && (linked.workspace_id || linked.task_id || itemOrigin === 'automated')
          ? { source: 'managed', id: linked.id }
          : { source: 'local', agentId: ls.agent_id, id: ls.id };

      items.push({
        key: extKey ? `unified:${extKey}` : `local:${ls.agent_id}:${ls.id}`,
        selection: sel,
        managed: linked,
        local: ls,
        title: ls.title || linked?.title || linked?.prompt || ls.id,
        provider: ls.provider || linked?.provider || 'agy',
        agentName: ls.agent_name || ag?.name || '',
        status: linked?.status,
        subtitle:
          proj?.name ||
          (resolvedProj.isRegistered ? resolvedProj.projectName : undefined) ||
          ws?.name ||
          shortPath(rawWorkDir) ||
          ls.agent_name ||
          ag?.name ||
          'Agent',
        workDir: rawWorkDir || undefined,
        projectKey: resolvedProj.projectKey,
        projectName: resolvedProj.projectName,
        projectPath: resolvedProj.projectPath,
        projectId: resolvedProj.projectId,
        isRegisteredProject: resolvedProj.isRegistered,
        isUnassignedProject: resolvedProj.isUnassigned,
        branch: ws?.branch || ls.branch,
        messageCount: ls.message_count,
        origin: itemOrigin,
        automatedKind: itemAutomatedKind,
        unread:
          itemOrigin === 'automated'
            ? false
            : isUnifiedConversationUnread(unreadConversations, {
                managed: linked,
                local: ls,
                status: linked?.status,
              }),
        updatedAt,
      });
    }

    // Add remaining managed sessions that have no matching local history file yet
    // (e.g. shell sessions, brand-new sessions before disk flush, or offline agents).
    const emittedStandaloneExt = new Set<string>();
    for (const s of sessions) {
      if (s.external_session_id) {
        const extKey = `${s.agent_id}:${s.external_session_id}`;
        if (consumedExtKeys.has(extKey)) continue;
        if (emittedStandaloneExt.has(extKey)) continue;
        // Prefer the canonical best session for this extKey
        const best = managedByExt.get(extKey) || s;
        if (best.id !== s.id) continue;
        emittedStandaloneExt.add(extKey);
      }
      const ws = s.workspace_id ? workspaceMap.get(s.workspace_id) : undefined;
      const task = s.task_id ? taskMap.get(s.task_id) : undefined;
      const proj =
        (s.project_id ? projectMap.get(s.project_id) : undefined) ||
        (ws ? projectMap.get(ws.project_id) : undefined) ||
        (task ? projectMap.get(task.project_id) : undefined);
      const ag = agentMap.get(s.agent_id);
      const rawWorkDir = resolveEffectiveWorkDir(s.work_dir, ws?.worktree_path);
      const resolvedProj = resolveConversationProject({
        projects,
        projectMap,
        agentId: s.agent_id,
        projectId: s.project_id,
        workspace: ws,
        task,
        workDir: rawWorkDir,
      });
      const itemOrigin = getConversationOrigin(s);
      const itemAutomatedKind = getAutomatedSessionKind(s);
      items.push({
        key: `managed:${s.id}`,
        selection: { source: 'managed', id: s.id },
        managed: s,
        title: s.title || s.prompt || 'Untitled session',
        provider: s.provider || 'shell',
        agentName: ag?.name || '',
        status: s.status || 'idle',
        subtitle:
          proj?.name ||
          (resolvedProj.isRegistered ? resolvedProj.projectName : undefined) ||
          ws?.name ||
          shortPath(rawWorkDir) ||
          ag?.name ||
          'Agent',
        workDir: rawWorkDir || undefined,
        projectKey: resolvedProj.projectKey,
        projectName: resolvedProj.projectName,
        projectPath: resolvedProj.projectPath,
        projectId: resolvedProj.projectId,
        isRegisteredProject: resolvedProj.isRegistered,
        isUnassignedProject: resolvedProj.isUnassigned,
        branch: ws?.branch,
        origin: itemOrigin,
        automatedKind: itemAutomatedKind,
        unread:
          itemOrigin === 'automated'
            ? false
            : isUnifiedConversationUnread(unreadConversations, {
                managed: s,
                status: s.status || 'idle',
              }),
        updatedAt: s.updated_at || s.created_at,
      });
    }

    items.sort((a, b) => (b.updatedAt || '').localeCompare(a.updatedAt || ''));
    return items;
  }, [sessions, localSessions, projects, workspaceMap, projectMap, taskMap, agentMap, unreadConversations]);

  const originScopedAllItems = useMemo<UnifiedItem[]>(() => {
    if (originFilter === 'all') return allUnifiedItems;
    return allUnifiedItems.filter((item) => item.origin === originFilter);
  }, [allUnifiedItems, originFilter]);

  const historyProjectOptions = useMemo<ProjectSelectOption[]>(() => {
    const groups = groupConversationsByProject(originScopedAllItems);
    const projectOrderIdx = new Map<string, number>();
    projects.forEach((p, idx) => projectOrderIdx.set(p.id, idx));

    const seen = new Set<string>();
    const entries: Array<{ option: ProjectSelectOption; sortTs: number; orderIdx: number }> = [];

    for (const g of groups) {
      seen.add(g.key);
      const regProj = g.projectId ? projectMap.get(g.projectId) : undefined;
      const agentId = regProj?.agent_id || '';
      const agentName =
        (agentId ? agentMap.get(agentId)?.name : undefined) ||
        (g.agentNames.length === 1 ? g.agentNames[0] : undefined);
      const sortTs = Math.max(
        parseTimestampMs(g.latestUpdatedAt),
        g.projectId ? projectLastUsedMap?.get(g.projectId) || 0 : 0
      );
      const orderIdx = g.projectId && projectOrderIdx.has(g.projectId) ? projectOrderIdx.get(g.projectId)! : Number.MAX_SAFE_INTEGER;
      entries.push({
        sortTs,
        orderIdx,
        option: {
          value: g.key,
          label: g.name,
          selectLabel: `${g.name} (${g.items.length})`,
          subtitle: g.path ? shortDirPath(g.path) : undefined,
          badge: `${g.items.length}`,
          agentId,
          agentName,
          searchText: [
            g.name,
            g.path || '',
            regProj?.repo_url || '',
            regProj?.description || '',
            ...g.agentNames,
          ]
            .filter(Boolean)
            .join(' '),
        },
      });
    }

    for (const p of projects) {
      const key = `project:${p.id}`;
      if (seen.has(key)) continue;
      seen.add(key);
      const agentName = p.agent_id ? agentMap.get(p.agent_id)?.name : undefined;
      entries.push({
        sortTs: projectLastUsedMap?.get(p.id) || 0,
        orderIdx: projectOrderIdx.get(p.id) ?? Number.MAX_SAFE_INTEGER,
        option: {
          value: key,
          label: p.name,
          selectLabel: `${p.name} (0)`,
          subtitle: p.repo_path ? shortDirPath(p.repo_path) : undefined,
          badge: '0',
          agentId: p.agent_id || '',
          agentName,
          searchText: [p.name, p.repo_path || '', p.repo_url || '', p.description || '', agentName || '']
            .filter(Boolean)
            .join(' '),
        },
      });
    }

    entries.sort((a, b) => {
      if (a.sortTs !== b.sortTs) return b.sortTs - a.sortTs;
      if (a.orderIdx !== b.orderIdx) return a.orderIdx - b.orderIdx;
      return a.option.label.localeCompare(b.option.label);
    });

    return entries.map((e) => e.option);
  }, [originScopedAllItems, projects, projectMap, agentMap, projectLastUsedMap]);

  const newChatProjectOptions = useMemo<ProjectSelectOption[]>(() => {
    const compatibleWorkspaces = selectedAgentId
      ? kanbanWorkspaces.filter((kw) =>
          isKanbanWorkspaceCompatibleWithAgent(
            resolveWorkspaceProjects(kw, projects, agents),
            selectedAgentId
          )
        )
      : kanbanWorkspaces;
    const compatibleProjects = filterProjectsForAgent(projects, selectedAgentId);
    const wsOpts: ProjectSelectOption[] = compatibleWorkspaces.map((kw) => ({
      value: `ws:${kw.id}`,
      label: kw.name,
      selectLabel: `Workspace: ${kw.name}`,
      subtitle: kw.description || undefined,
      badge: 'Workspace',
      group: 'Workspace（自律運用）',
      searchText: [kw.name, kw.description || '', 'workspace'].filter(Boolean).join(' '),
    }));
    const projOpts = buildProjectSelectOptions(compatibleProjects, {
      agents: selectedAgentId ? agents.filter((a) => a.id === selectedAgentId) : agents,
      labelPrefix: 'Project: ',
    }).map((opt) => (wsOpts.length > 0 ? { ...opt, group: 'プロジェクト' } : opt));
    return [...wsOpts, ...projOpts];
  }, [kanbanWorkspaces, projects, agents, selectedAgentId]);

  const projectFilteredItems = useMemo<UnifiedItem[]>(() => {
    if (!historyProjectFilter) return allUnifiedItems;
    return allUnifiedItems.filter((item) => item.projectKey === historyProjectFilter);
  }, [allUnifiedItems, historyProjectFilter]);

  const userConversationCount = useMemo(
    () => projectFilteredItems.filter((it) => it.origin === 'user').length,
    [projectFilteredItems]
  );

  const automatedConversationCount = useMemo(
    () => projectFilteredItems.filter((it) => it.origin === 'automated').length,
    [projectFilteredItems]
  );

  const allOriginConversationCount = projectFilteredItems.length;

  const originFilteredItems = useMemo<UnifiedItem[]>(() => {
    if (originFilter === 'all') return projectFilteredItems;
    return projectFilteredItems.filter((item) => item.origin === originFilter);
  }, [projectFilteredItems, originFilter]);

  const activeConversationCount = useMemo(
    () =>
      originFilteredItems.filter((it) => it.status === 'running' || it.status === 'waiting_permission').length,
    [originFilteredItems]
  );

  const unreadConversationCount = useMemo(
    () => originFilteredItems.filter((it) => it.unread).length,
    [originFilteredItems]
  );

  const unifiedList = useMemo<UnifiedItem[]>(() => {
    const q = search.trim().toLowerCase();
    return originFilteredItems.filter((item) => {
      if (statusFilter === 'active' && item.status !== 'running' && item.status !== 'waiting_permission') {
        return false;
      }
      if (statusFilter === 'unread' && !item.unread) {
        return false;
      }
      if (!q) return true;
      const autoMeta = getAutomatedOriginMeta(item.managed);
      const hay = [
        item.title,
        item.provider,
        item.subtitle,
        item.projectName,
        item.projectPath || '',
        item.branch || '',
        item.agentName,
        item.origin === 'automated' ? autoMeta?.badgeLabel || '自動実行' : 'ユーザー',
      ]
        .join(' ')
        .toLowerCase();
      return hay.includes(q);
    });
  }, [originFilteredItems, statusFilter, search]);

  const projectGroups = useMemo<ProjectConversationGroup<UnifiedItem>[]>(
    () => groupConversationsByProject(unifiedList),
    [unifiedList]
  );

  const activeManagedSession =
    selection?.source === 'managed' ? sessions.find((s) => s.id === selection.id) || null : null;
  const activeWorkspace = activeManagedSession?.workspace_id
    ? workspaceMap.get(activeManagedSession.workspace_id) || null
    : null;
  const activeManagedAgent = activeManagedSession
    ? agentMap.get(activeManagedSession.agent_id) || null
    : null;

  // Verify directory exists on machine for an open managed session (non-workspace, non-external CLI resume)
  const [managedDirCheck, setManagedDirCheck] = useState<{
    agentId: string;
    path: string;
    status: 'idle' | 'checking' | 'exists' | 'missing';
    reason?: string;
  }>({ agentId: '', path: '', status: 'idle' });

  const managedSessionCheckDir = useMemo(() => {
    if (
      selection?.source !== 'managed' ||
      !activeManagedSession ||
      activeManagedSession.kanban_workspace_id ||
      activeManagedSession.external_session_id
    ) {
      return '';
    }
    const boundProj = activeManagedSession.project_id
      ? projectMap.get(activeManagedSession.project_id) || null
      : null;
    return (
      activeWorkspace?.worktree_path ||
      activeManagedSession.work_dir ||
      boundProj?.repo_path ||
      ''
    ).trim();
  }, [selection?.source, activeManagedSession, activeWorkspace?.worktree_path, projectMap]);

  useEffect(() => {
    if (!managedSessionCheckDir || !activeManagedSession) {
      setManagedDirCheck({ agentId: '', path: '', status: 'idle' });
      return;
    }
    if (!activeManagedAgent || activeManagedAgent.status !== 'online') {
      setManagedDirCheck({
        agentId: activeManagedSession.agent_id,
        path: managedSessionCheckDir,
        status: 'idle',
      });
      return;
    }
    let cancelled = false;
    const probeAgentId = activeManagedAgent.id;
    const probeAgentName = activeManagedAgent.name;
    const probePath = managedSessionCheckDir;
    setManagedDirCheck({ agentId: probeAgentId, path: probePath, status: 'checking' });
    probeAgentDirectoryExists(probeAgentId, probePath).then((res) => {
      if (cancelled) return;
      if (res.status === 'missing') {
        setManagedDirCheck({
          agentId: probeAgentId,
          path: probePath,
          status: 'missing',
          reason:
            res.errorMessage ||
            `マシン（${probeAgentName}）にディレクトリ「${probePath}」が存在しないため、メッセージを送信できません。`,
        });
      } else if (res.status === 'exists') {
        setManagedDirCheck({ agentId: probeAgentId, path: probePath, status: 'exists' });
      } else {
        setManagedDirCheck({ agentId: probeAgentId, path: probePath, status: 'idle' });
      }
    });
    return () => {
      cancelled = true;
    };
  }, [
    managedSessionCheckDir,
    activeManagedSession?.id,
    activeManagedSession?.agent_id,
    activeManagedAgent?.id,
    activeManagedAgent?.name,
    activeManagedAgent?.status,
  ]);

  const isManagedDirCheckPending = useMemo(() => {
    if (!managedSessionCheckDir || !activeManagedAgent || activeManagedAgent.status !== 'online') {
      return false;
    }
    return (
      managedDirCheck.agentId !== activeManagedAgent.id ||
      managedDirCheck.path !== managedSessionCheckDir ||
      managedDirCheck.status === 'checking'
    );
  }, [managedSessionCheckDir, activeManagedAgent, managedDirCheck]);

  const existingSessionBlockedReason = useMemo<string | null>(() => {
    if (!managedSessionCheckDir || !activeManagedSession) return null;
    const offlineMismatch = getOfflineAllowedRootsMismatchReason(activeManagedAgent, managedSessionCheckDir);
    if (offlineMismatch) {
      return offlineMismatch;
    }
    if (
      activeManagedAgent &&
      managedDirCheck.status === 'missing' &&
      managedDirCheck.agentId === activeManagedAgent.id &&
      managedDirCheck.path === managedSessionCheckDir
    ) {
      return (
        managedDirCheck.reason ||
        `マシン（${activeManagedAgent.name}）にディレクトリ「${managedSessionCheckDir}」が存在しないため、メッセージを送信できません。`
      );
    }
    return null;
  }, [managedSessionCheckDir, activeManagedSession, activeManagedAgent, managedDirCheck]);
  const activeLinkedTask = activeManagedSession?.task_id
    ? taskMap.get(activeManagedSession.task_id) || null
    : null;
  const activeKanbanWorkspace = useMemo<KanbanWorkspace | null>(() => {
    if (selection?.source === 'managed') {
      const kwId = activeManagedSession?.kanban_workspace_id;
      return kwId ? kanbanWorkspaces.find((w) => w.id === kwId) || null : null;
    }
    if (!selection && selectedKanbanWorkspaceId) {
      return kanbanWorkspaces.find((w) => w.id === selectedKanbanWorkspaceId) || null;
    }
    return null;
  }, [selection, activeManagedSession?.kanban_workspace_id, selectedKanbanWorkspaceId, kanbanWorkspaces]);
  const activeWorkspaceAllowedModels = activeKanbanWorkspace?.allowed_models || [];
  const selectedWorkspaceModelChoice = useMemo(
    () =>
      activeWorkspaceAllowedModels.find((m) => choiceKey(m) === selectedWorkspaceModelKey) ||
      activeWorkspaceAllowedModels[0] ||
      null,
    [activeWorkspaceAllowedModels, selectedWorkspaceModelKey]
  );
  const activeWorkspaceAutomationCount = useMemo(() => {
    if (!activeKanbanWorkspace) return 0;
    const schedOn = (activeKanbanWorkspace.schedules || []).filter((s) => s.enabled).length;
    const hookOn = (activeKanbanWorkspace.columns || []).reduce(
      (acc, col) => acc + (col.hooks || []).filter((h) => h.enabled).length,
      0
    );
    return schedOn + hookOn;
  }, [activeKanbanWorkspace]);
  const isWorkspacePanelOpen =
    Boolean(activeKanbanWorkspace) &&
    (isDesktopWorkspacePanel ? workspacePanelDesktopOpen : workspacePanelMobileOpen);

  useEffect(() => {
    if (activeWorkspaceAllowedModels.length === 0) {
      setSelectedWorkspaceModelKey('');
      return;
    }
    const exists = activeWorkspaceAllowedModels.some((m) => choiceKey(m) === selectedWorkspaceModelKey);
    if (!exists) {
      setSelectedWorkspaceModelKey(choiceKey(activeWorkspaceAllowedModels[0]));
    }
  }, [activeKanbanWorkspace?.id, activeWorkspaceAllowedModels, selectedWorkspaceModelKey]);

  const selectionKey =
    selection?.source === 'managed'
      ? `managed:${selection.id}`
      : selection?.source === 'local'
        ? `local:${selection.agentId}:${selection.id}`
        : '';
  const activeSelectionKeyRef = useRef<string>(selectionKey);
  activeSelectionKeyRef.current = selectionKey;

  // Load managed session events (supports silent incremental catch-up via after_id)
  const loadManagedEvents = useCallback(
    async (sid: string, opts?: { silent?: boolean; incremental?: boolean }) => {
      const silent = Boolean(opts?.silent);
      const expectedKey = `managed:${sid}`;
      if (!silent) {
        setManagedEventsLoading(true);
      }
      try {
        const sameSession = managedEventsSessionIdRef.current === sid;
        const lastId =
          opts?.incremental && sameSession && managedEventsRef.current.length > 0
            ? managedEventsRef.current[managedEventsRef.current.length - 1].id
            : 0;
        const url =
          lastId > 0
            ? `/api/v1/sessions/${sid}/events?after_id=${lastId}`
            : `/api/v1/sessions/${sid}/events`;
        const res = await apiFetch<{ events: SessionEvent[] }>(url);
        if (activeSelectionKeyRef.current !== expectedKey) return;
        const incoming = res.events || [];
        if (lastId > 0) {
          if (incoming.length > 0) {
            setManagedEvents((prev) => {
              const base = managedEventsSessionIdRef.current === sid ? prev : [];
              const next = mergeSessionEvents(base, incoming);
              managedEventsSessionIdRef.current = sid;
              managedEventsRef.current = next;
              return next;
            });
          }
        } else {
          // Merge with any fresher WebSocket events already received for this same session
          // so a slower initial/non-incremental HTTP snapshot can never wipe out live events
          // (such as a newly arrived permission_request).
          setManagedEvents((prev) => {
            const base = managedEventsSessionIdRef.current === sid ? prev : [];
            const next = mergeSessionEvents(base, incoming);
            managedEventsSessionIdRef.current = sid;
            managedEventsRef.current = next;
            return next;
          });
        }
      } catch {
        if (
          !silent &&
          activeSelectionKeyRef.current === expectedKey &&
          managedEventsRef.current.length === 0
        ) {
          managedEventsSessionIdRef.current = sid;
          managedEventsRef.current = [];
          setManagedEvents([]);
        }
      } finally {
        if (!silent) {
          setManagedEventsLoading(false);
        }
      }
    },
    []
  );

  // Load current in-flight turn events for a continued local conversation
  const syncLocalLiveTurnEvents = useCallback(async (sid: string, incremental = false) => {
    if (!sid) return;
    const expectedKey = activeSelectionKeyRef.current;
    try {
      const sameSession = localLiveEventsSessionIdRef.current === sid;
      const lastId =
        incremental && sameSession && localLiveEventsRef.current.length > 0
          ? localLiveEventsRef.current[localLiveEventsRef.current.length - 1].id
          : 0;
      const url =
        lastId > 0
          ? `/api/v1/sessions/${sid}/events?after_id=${lastId}`
          : `/api/v1/sessions/${sid}/events`;
      const res = await apiFetch<{ events: SessionEvent[] }>(url);
      if (activeSelectionKeyRef.current !== expectedKey) return;
      if (localContinueSessionIdRef.current && localContinueSessionIdRef.current !== sid) return;
      const evs = res.events || [];
      if (lastId > 0) {
        if (evs.length > 0) {
          setLocalLiveEvents((prev) => {
            const base = localLiveEventsSessionIdRef.current === sid ? prev : [];
            const next = mergeSessionEvents(base, evs);
            localLiveEventsSessionIdRef.current = sid;
            localLiveEventsRef.current = next;
            return next;
          });
        }
        return;
      }
      // Merge snapshot with any fresher WS events already received for this session before
      // slicing to the latest turn so a slower fetch can never erase a live permission_request.
      setLocalLiveEvents((prev) => {
        const base = localLiveEventsSessionIdRef.current === sid ? prev : [];
        const next = mergeLatestTurnEvents(base, evs);
        localLiveEventsSessionIdRef.current = sid;
        localLiveEventsRef.current = next;
        return next;
      });
    } catch {
      // ignore transient errors
    }
  }, []);

  // Load local CLI session detail from agent host (uses lightweight version check in silent mode)
  const loadLocalDetail = useCallback(
    async (
      agentId: string,
      sessionId: string,
      opts?: { silent?: boolean; ignoreVersion?: boolean }
    ): Promise<{ updated: boolean; eventsLen: number }> => {
      const silent = Boolean(opts?.silent);
      const expectedKey = `local:${agentId}:${sessionId}`;
      if (silent && localDetailInFlightRef.current) {
        return { updated: false, eventsLen: localEventsLenRef.current };
      }
      localDetailInFlightRef.current = true;
      if (!silent) {
        setLocalDetailLoading(true);
        setLocalDetailErr('');
      }
      try {
        const verParam =
          silent && !opts?.ignoreVersion && localVersionRef.current
            ? `&version=${encodeURIComponent(localVersionRef.current)}`
            : '';
        const res = await apiFetch<LocalHistoryDetailResponse>(
          `/api/v1/agents/${agentId}/local-history/session?session_id=${encodeURIComponent(sessionId)}${verParam}`
        );
        if (activeSelectionKeyRef.current !== expectedKey) {
          return { updated: false, eventsLen: localEventsLenRef.current };
        }
        if (res.not_modified) {
          if (res.version) localVersionRef.current = res.version;
          return { updated: false, eventsLen: localEventsLenRef.current };
        }
        if (res.version) {
          localVersionRef.current = res.version;
        }
        const nextEvents = res.events || [];
        const nextUpdatedAt = res.session?.updated_at || '';
        const changed =
          nextEvents.length !== localEventsLenRef.current ||
          (nextUpdatedAt !== '' && nextUpdatedAt !== localUpdatedAtRef.current);

        if (res.session) {
          setLocalDetail(res.session);
        }
        localEventsLenRef.current = nextEvents.length;
        if (nextUpdatedAt) {
          localUpdatedAtRef.current = nextUpdatedAt;
        }
        setLocalEvents((prev) => {
          if (
            silent &&
            !changed &&
            prev.length === nextEvents.length &&
            prev[prev.length - 1]?.id === nextEvents[nextEvents.length - 1]?.id
          ) {
            return prev;
          }
          return nextEvents;
        });
        if (!silent) {
          setLocalDetailErr('');
        }
        return { updated: changed, eventsLen: nextEvents.length };
      } catch (e: any) {
        if (!silent && activeSelectionKeyRef.current === expectedKey) {
          setLocalDetailErr(e.message || 'Failed to load local session');
          setLocalEvents([]);
        }
        return { updated: false, eventsLen: localEventsLenRef.current };
      } finally {
        localDetailInFlightRef.current = false;
        if (!silent) {
          setLocalDetailLoading(false);
        }
      }
    },
    []
  );

  const scheduleLocalTurnHandoff = useCallback(
    (agentId: string, sessionId: string, baselineUpdatedAt: string, baselineEventsLen: number) => {
      clearLocalHandoffTimers();
      const handoffGen = localHandoffGenRef.current;
      const expectedKey = `local:${agentId}:${sessionId}`;
      const attempt = async (remainingDelays: number[]) => {
        if (
          localHandoffGenRef.current !== handoffGen ||
          activeSelectionKeyRef.current !== expectedKey
        ) {
          return;
        }
        const res = await loadLocalDetail(agentId, sessionId, { silent: true, ignoreVersion: true });
        if (
          localHandoffGenRef.current !== handoffGen ||
          activeSelectionKeyRef.current !== expectedKey
        ) {
          return;
        }
        // Never clear live turn events if the linked session is still active or waiting on approval.
        const linkedId = localContinueSessionIdRef.current;
        const linkedSession = linkedId
          ? sessionsRef.current.find((s) => s.id === linkedId)
          : undefined;
        if (
          linkedSession?.status === 'running' ||
          linkedSession?.status === 'waiting_permission' ||
          hasPendingPermissionRequest(localLiveEventsRef.current)
        ) {
          return;
        }
        const diskCaughtUp =
          res.updated ||
          res.eventsLen > baselineEventsLen ||
          (localUpdatedAtRef.current !== '' && localUpdatedAtRef.current > baselineUpdatedAt);
        if (diskCaughtUp) {
          localLiveEventsRef.current = [];
          setLocalLiveEvents([]);
          return;
        }
        if (remainingDelays.length > 0) {
          const [nextDelay, ...rest] = remainingDelays;
          const tid = window.setTimeout(() => {
            attempt(rest);
          }, nextDelay);
          localHandoffTimersRef.current.push(tid);
        }
      };
      attempt([900, 2000]);
    },
    [clearLocalHandoffTimers, loadLocalDetail]
  );

  // Reset and load conversation when the active conversation key actually changes
  useEffect(() => {
    clearLocalHandoffTimers();
    setErrMsg('');
    setLocalContinueSessionId('');
    localContinueSessionIdRef.current = '';
    setLocalLiveEvents([]);
    localLiveEventsRef.current = [];
    localLiveEventsSessionIdRef.current = '';
    prevActiveStatusRef.current = '';
    localVersionRef.current = '';
    localEventsLenRef.current = 0;
    localUpdatedAtRef.current = '';
    modelTouchedKeyRef.current = '';

    if (selection?.source === 'managed') {
      setLocalManagedSubView('chat');
      managedEventsSessionIdRef.current = selection.id;
      managedEventsRef.current = [];
      setManagedEvents([]);
      const cur = sessions.find((s) => s.id === selection.id);
      setPermissionMode(cur?.permission_mode || 'default');
      setModel(cur?.model || '');
      setReasoningEffort(cur?.reasoning_effort || '');
      loadManagedEvents(selection.id);
    } else if (selection?.source === 'local') {
      managedEventsSessionIdRef.current = '';
      managedEventsRef.current = [];
      const summary = localSessions.find((s) => s.agent_id === selection.agentId && s.id === selection.id) || null;
      setLocalDetail(summary);
      setPermissionMode('default');
      setModel(summary?.model || '');
      setReasoningEffort(summary?.reasoning_effort || '');
      loadLocalDetail(selection.agentId, selection.id);
    } else {
      managedEventsSessionIdRef.current = '';
      managedEventsRef.current = [];
      setManagedEvents([]);
      setLocalDetail(null);
      setLocalEvents([]);
      const saved = lastChatSettingsRef.current;
      if (saved) {
        let validAgentId =
          saved.agentId &&
          (agents.length === 0 || agents.some((a) => a.id === saved.agentId && a.status !== 'revoked'))
            ? saved.agentId
            : '';
        const savedProj =
          saved.projectId && projects.length > 0
            ? projects.find((p) => p.id === saved.projectId) || null
            : null;
        let validProjectId =
          saved.projectId && (projects.length === 0 || Boolean(savedProj))
            ? saved.projectId
            : '';
        let validWorkDir = saved.workDir;
        if (savedProj) {
          if (validAgentId && !isProjectCompatibleWithAgent(savedProj, validAgentId)) {
            validProjectId = '';
            if (savedProj.repo_path && validWorkDir.trim() === savedProj.repo_path.trim()) {
              validWorkDir = '';
            }
          }
        }
        setSelectedAgentId(validAgentId);
        setSelectedProjectId(validProjectId);
        setWorkDir(validWorkDir);
        setProvider(saved.provider);
        setProviderTouched(true);
        setModel(saved.model);
        setReasoningEffort(saved.reasoningEffort);
        setPermissionMode(saved.permissionMode);
      } else {
        setPermissionMode('default');
        setModel('');
        setReasoningEffort('');
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectionKey, loadManagedEvents, loadLocalDetail, clearLocalHandoffTimers]);

  // Apply explicit project launch requests from ProjectsPage (pre-select project, agent, workDir, provider)
  useEffect(() => {
    if (!launchProject) return;
    const proj = launchProject.project;
    setSelectedKanbanWorkspaceId('');
    setSelectedProjectId(proj.id);
    if (proj.repo_path) {
      setWorkDir(proj.repo_path);
    } else {
      setWorkDir('');
    }
    setSelectedAgentId('');
    const nextProvider = proj.default_provider || 'agy';
    setProvider(nextProvider);
    setProviderTouched(true);
    setModel('');
    setReasoningEffort('');
    setPermissionMode('default');
    const nextSettings: LastChatSettings = {
      agentId: '',
      projectId: proj.id,
      workDir: proj.repo_path || '',
      provider: nextProvider,
      model: '',
      reasoningEffort: '',
      permissionMode: 'default',
    };
    lastChatSettingsRef.current = nextSettings;
    saveLastChatSettings(nextSettings);
    onConsumeLaunchProject?.();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [launchProject?.nonce]);

  // Apply explicit Workspace launch requests (e.g. from Kanban or legacy #workspace URLs)
  useEffect(() => {
    if (!launchWorkspace) return;
    const targetId = launchWorkspace.workspaceId || kanbanWorkspaces[0]?.id || '';
    if (targetId) {
      setSelectedKanbanWorkspaceId(targetId);
      setSelectedProjectId('');
      setWorkspacePanelDesktopOpen(true);
      onConsumeLaunchWorkspace?.();
    } else if (kanbanWorkspaces.length === 0) {
      // Wait until kanbanWorkspaces load if none yet, or consume if explicit empty
      setSelectedKanbanWorkspaceId('');
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [launchWorkspace?.nonce, kanbanWorkspaces.length]);

  // Sync model & reasoning effort selector when managed/local session details arrive asynchronously (unless user already changed it)
  useEffect(() => {
    if (!selectionKey || modelTouchedKeyRef.current === selectionKey) return;
    if (selection?.source === 'managed' && activeManagedSession) {
      setModel(activeManagedSession.model || '');
      setReasoningEffort(activeManagedSession.reasoning_effort || '');
    } else if (selection?.source === 'local') {
      const linked = localContinueSessionId
        ? sessions.find((s) => s.id === localContinueSessionId)
        : undefined;
      const detectedModel = linked?.model || localDetail?.model || '';
      const detectedEffort = linked?.reasoning_effort || localDetail?.reasoning_effort || '';
      if (detectedModel) {
        setModel(detectedModel);
      }
      if (detectedEffort) {
        setReasoningEffort(detectedEffort);
      }
    }
  }, [
    selection?.source,
    selectionKey,
    activeManagedSession?.id,
    activeManagedSession?.model,
    activeManagedSession?.reasoning_effort,
    localDetail?.model,
    localDetail?.reasoning_effort,
    localContinueSessionId,
    sessions,
  ]);

  // Reactively attach any linked Vibe Planet session to an open local CLI conversation
  // (works even if sessions finish loading after opening, or if a turn starts from another tab/device)
  useEffect(() => {
    if (selection?.source !== 'local') return;
    const extId =
      localDetail?.external_session_id ||
      localSessions.find((s) => s.agent_id === selection.agentId && s.id === selection.id)?.external_session_id;
    if (!extId) return;

    const linkedSessions = sessions.filter(
      (s) => s.agent_id === selection.agentId && s.external_session_id === extId
    );
    if (linkedSessions.length === 0) return;

    const runningMatch = linkedSessions.find(
      (s) => s.status === 'running' || s.status === 'waiting_permission'
    );
    const bestMatch =
      runningMatch ||
      [...linkedSessions].sort((a, b) =>
        (b.updated_at || b.created_at).localeCompare(a.updated_at || a.created_at)
      )[0];

    if (bestMatch && bestMatch.id !== localContinueSessionId) {
      setLocalContinueSessionId(bestMatch.id);
      if (bestMatch.permission_mode) {
        setPermissionMode(bestMatch.permission_mode);
      }
      if (runningMatch) {
        syncLocalLiveTurnEvents(runningMatch.id, false);
      }
    } else if (runningMatch && localLiveEventsRef.current.length === 0) {
      syncLocalLiveTurnEvents(runningMatch.id, false);
    }
  }, [selection, sessions, localSessions, localDetail?.external_session_id, localContinueSessionId, syncLocalLiveTurnEvents]);

  // Process ALL live WebSocket events since last processed sequence (never drop React-batched events!)
  useEffect(() => {
    if (!liveEvents.length) return;
    let maxSeq = lastEventSeqRef.current;
    const newManagedEvents: SessionEvent[] = [];
    const newLocalLiveEvents: SessionEvent[] = [];
    let managedShouldCatchUp = false;
    let localShouldCatchUp = false;
    let localBecameActive = false;
    let localFinished = false;
    let localStatusChanged = false;
    let turnEpochChanged = false;
    const authRequiredSessionIds = new Set<string>();

    for (const ev of liveEvents) {
      if (ev.seq <= lastEventSeqRef.current) continue;
      if (ev.seq > maxSeq) maxSeq = ev.seq;

      if (ev.type === 'session.status' && ev.payload?.session_id) {
        const sid = String(ev.payload.session_id);
        const st = String(ev.payload?.status || '');
        if (st === 'completed' || st === 'failed' || st === 'cancelled') {
          if (locallyStartedSessionsRef.current.delete(sid)) {
            turnEpochChanged = true;
          }
          if (st === 'completed') {
            delete lastSubmittedTurnRef.current[sid];
          }
        }
      } else if (ev.type === 'session.event' && ev.payload?.session_id && ev.payload?.kind === 'auth_required') {
        authRequiredSessionIds.add(String(ev.payload.session_id));
      }

      if (selection?.source === 'managed') {
        if (ev.type === 'session.event' && ev.payload?.session_id === selection.id) {
          newManagedEvents.push(ev.payload as SessionEvent);
        } else if (ev.type === 'session.status' && ev.payload?.session_id === selection.id) {
          const st = ev.payload?.status;
          if (st === 'completed' || st === 'failed' || st === 'cancelled' || st === 'waiting_permission') {
            managedShouldCatchUp = true;
          }
        }
      }

      if (selection?.source === 'local' && localContinueSessionId) {
        if (ev.type === 'session.event' && ev.payload?.session_id === localContinueSessionId) {
          newLocalLiveEvents.push(ev.payload as SessionEvent);
        } else if (ev.type === 'session.status' && ev.payload?.session_id === localContinueSessionId) {
          localStatusChanged = true;
          const st = ev.payload?.status;
          if (st === 'running' || st === 'waiting_permission') {
            localBecameActive = true;
            if (st === 'waiting_permission') {
              localShouldCatchUp = true;
            }
          } else if (st === 'completed' || st === 'failed' || st === 'cancelled') {
            localFinished = true;
          }
        }
      }
    }
    lastEventSeqRef.current = maxSeq;

    if (turnEpochChanged) {
      setSessionTurnEpoch((n) => n + 1);
    }
    if (authRequiredSessionIds.size > 0) {
      const toEnqueue: QueuedPromptItem[] = [];
      for (const sid of authRequiredSessionIds) {
        const submitted = lastSubmittedTurnRef.current[sid];
        if (!submitted || submitted.autoQueued) continue;
        submitted.autoQueued = true;
        toEnqueue.push({
          id: createQueueItemId(),
          targetKey: submitted.targetKey,
          target: submitted.target,
          prompt: submitted.prompt,
          attachments: submitted.attachments,
          reason: 'auth_required',
          reasonDetail: `${providerDisplayName(submitted.target.provider)} のログインが必要です`,
          createdAt: new Date().toISOString(),
        });
      }
      if (toEnqueue.length > 0) {
        setPromptQueue((prev) => {
          const additions = toEnqueue.filter(
            (cand) =>
              !prev.some(
                (it) =>
                  it.targetKey === cand.targetKey &&
                  it.reason === 'auth_required' &&
                  it.prompt === cand.prompt
              )
          );
          if (additions.length === 0) return prev;
          return [...additions, ...prev];
        });
      }
    }

    if (newManagedEvents.length > 0 && selection?.source === 'managed') {
      const sid = selection.id;
      const syncBase = managedEventsSessionIdRef.current === sid ? managedEventsRef.current : [];
      managedEventsSessionIdRef.current = sid;
      managedEventsRef.current = mergeSessionEvents(syncBase, newManagedEvents);
      setManagedEvents((prev) => {
        const base = managedEventsSessionIdRef.current === sid ? prev : [];
        const next = mergeSessionEvents(base, newManagedEvents);
        managedEventsRef.current = next;
        return next;
      });
    }
    if (managedShouldCatchUp && selection?.source === 'managed') {
      loadManagedEvents(selection.id, { silent: true, incremental: true });
    }

    if (newLocalLiveEvents.length > 0 && localContinueSessionId) {
      clearLocalHandoffTimers();
      const sid = localContinueSessionId;
      const syncBase = localLiveEventsSessionIdRef.current === sid ? localLiveEventsRef.current : [];
      localLiveEventsSessionIdRef.current = sid;
      localLiveEventsRef.current = mergeSessionEvents(syncBase, newLocalLiveEvents);
      setLocalLiveEvents((prev) => {
        const base = localLiveEventsSessionIdRef.current === sid ? prev : [];
        const next = mergeSessionEvents(base, newLocalLiveEvents);
        localLiveEventsRef.current = next;
        return next;
      });
    }
    if (localBecameActive) {
      clearLocalHandoffTimers();
    }
    if (localShouldCatchUp && selection?.source === 'local' && localContinueSessionId) {
      syncLocalLiveTurnEvents(localContinueSessionId, true);
    }
    if (localStatusChanged && selection?.source === 'local') {
      onRefreshLocal(true);
      if (localFinished) {
        if (localContinueSessionId) {
          syncLocalLiveTurnEvents(localContinueSessionId, true);
        }
        scheduleLocalTurnHandoff(
          selection.agentId,
          selection.id,
          localUpdatedAtRef.current,
          localEventsLenRef.current
        );
      }
    }
  }, [
    liveEvents,
    selection,
    localContinueSessionId,
    onRefreshLocal,
    loadManagedEvents,
    syncLocalLiveTurnEvents,
    scheduleLocalTurnHandoff,
    clearLocalHandoffTimers,
  ]);

  // Track status transitions even if they arrived via HTTP polling instead of WebSocket
  useEffect(() => {
    const curStatus =
      selection?.source === 'managed'
        ? activeManagedSession?.status || ''
        : selection?.source === 'local' && localContinueSessionId
          ? sessions.find((s) => s.id === localContinueSessionId)?.status || ''
          : '';
    const prev = prevActiveStatusRef.current;
    prevActiveStatusRef.current = curStatus;

    const wasRunning = prev === 'running' || prev === 'waiting_permission';
    const isTerminal = curStatus === 'completed' || curStatus === 'failed' || curStatus === 'cancelled';
    if (!wasRunning || !isTerminal) return;

    const terminalSid =
      selection?.source === 'managed'
        ? selection.id
        : selection?.source === 'local'
          ? localContinueSessionId
          : '';
    if (terminalSid) {
      if (locallyStartedSessionsRef.current.delete(terminalSid)) {
        setSessionTurnEpoch((n) => n + 1);
      }
      if (curStatus === 'completed') {
        delete lastSubmittedTurnRef.current[terminalSid];
      }
    }

    if (selection?.source === 'managed') {
      loadManagedEvents(selection.id, { silent: true, incremental: true });
      setReviewRefreshSignal((n) => n + 1);
    } else if (selection?.source === 'local') {
      setReviewRefreshSignal((n) => n + 1);
      if (localLiveEventsRef.current.length > 0) {
        if (localContinueSessionId) {
          syncLocalLiveTurnEvents(localContinueSessionId, true);
        }
        scheduleLocalTurnHandoff(
          selection.agentId,
          selection.id,
          localUpdatedAtRef.current,
          localEventsLenRef.current
        );
      }
    }
  }, [
    selection,
    activeManagedSession?.status,
    sessions,
    localContinueSessionId,
    loadManagedEvents,
    syncLocalLiveTurnEvents,
    scheduleLocalTurnHandoff,
  ]);

  // Silently resync the open conversation on WebSocket reconnect / tab foreground / network resume
  useEffect(() => {
    if (!syncGeneration || !selection) return;
    if (selection.source === 'managed') {
      loadManagedEvents(selection.id, { silent: true, incremental: true });
    } else if (selection.source === 'local') {
      const linked = localContinueSessionId
        ? sessions.find((s) => s.id === localContinueSessionId)
        : undefined;
      const linkedRunning =
        linked?.status === 'running' || linked?.status === 'waiting_permission';
      if (linkedRunning && localContinueSessionId) {
        syncLocalLiveTurnEvents(localContinueSessionId, true);
      } else {
        loadLocalDetail(selection.agentId, selection.id, { silent: true });
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [syncGeneration]);

  // Background silent live sync for the open conversation:
  // - Managed sessions: lightweight incremental catch-up while active or WS reconnecting
  // - Local CLI sessions: lightweight version-checked poll so external CLI/IDE/Shell turns appear automatically
  useEffect(() => {
    if (!selection) return;
    if (selection.source === 'managed') {
      const cur = sessions.find((s) => s.id === selection.id);
      const running = cur?.status === 'running' || cur?.status === 'waiting_permission';
      if (!running && wsConnected) return;
      const timer = window.setInterval(() => {
        if (document.visibilityState === 'hidden') return;
        loadManagedEvents(selection.id, { silent: true, incremental: true });
      }, 4000);
      return () => window.clearInterval(timer);
    }
    if (selection.source === 'local') {
      const timer = window.setInterval(() => {
        if (document.visibilityState === 'hidden') return;
        const linked = localContinueSessionId
          ? sessions.find((s) => s.id === localContinueSessionId)
          : undefined;
        const linkedRunning =
          linked?.status === 'running' || linked?.status === 'waiting_permission';
        if (linkedRunning && localContinueSessionId) {
          syncLocalLiveTurnEvents(localContinueSessionId, true);
        } else {
          loadLocalDetail(selection.agentId, selection.id, { silent: true });
        }
      }, 3000);
      return () => window.clearInterval(timer);
    }
  }, [selection, sessions, wsConnected, localContinueSessionId, loadManagedEvents, loadLocalDetail, syncLocalLiveTurnEvents]);

  // Attachment helpers (file picker, paste, drag-drop)
  const addFiles = useCallback(async (fileList: FileList | File[]) => {
    const incoming = Array.from(fileList);
    if (incoming.length === 0) return;
    setErrMsg('');
    const next: DraftAttachment[] = [];
    for (const f of incoming) {
      try {
        const draft = await readFileAsDraft(f);
        next.push(draft);
      } catch (e: any) {
        setErrMsg(e.message);
      }
    }
    if (next.length > 0) {
      setAttachments((prev) => {
        const merged = [...prev, ...next];
        if (merged.length > 6) {
          setErrMsg('添付ファイルは最大 6 件までです');
          return merged.slice(0, 6);
        }
        return merged;
      });
    }
  }, []);

  const handlePaste = useCallback(
    (e: React.ClipboardEvent<HTMLTextAreaElement>) => {
      const files: File[] = [];
      const items = e.clipboardData?.items;
      if (items) {
        for (let i = 0; i < items.length; i++) {
          if (items[i].kind === 'file') {
            const f = items[i].getAsFile();
            if (f) files.push(f);
          }
        }
      }
      if (files.length === 0 && e.clipboardData?.files?.length) {
        for (let i = 0; i < e.clipboardData.files.length; i++) {
          files.push(e.clipboardData.files[i]);
        }
      }
      if (files.length > 0) {
        e.preventDefault();
        addFiles(files);
      }
    },
    [addFiles]
  );

  const handleDrop = useCallback(
    (e: React.DragEvent) => {
      e.preventDefault();
      setDragOver(false);
      if (e.dataTransfer?.files?.length) {
        addFiles(e.dataTransfer.files);
      }
    },
    [addFiles]
  );

  const removeAttachment = (id: string) => {
    setAttachments((prev) => prev.filter((a) => a.id !== id));
  };

  const activeLocalContinueSession = localContinueSessionId
    ? sessions.find((s) => s.id === localContinueSessionId) || null
    : null;

  const activeLocalLinkedSession = useMemo<AgentSession | null>(() => {
    if (activeLocalContinueSession) return activeLocalContinueSession;
    if (selection?.source !== 'local') return null;
    const summary = localSessions.find((s) => s.agent_id === selection.agentId && s.id === selection.id);
    const extId = localDetail?.external_session_id || summary?.external_session_id || '';
    if (!extId) return null;
    let best: AgentSession | null = null;
    for (const s of sessions) {
      if (s.agent_id !== selection.agentId || s.external_session_id !== extId) continue;
      if (
        !best ||
        (s.updated_at || s.created_at).localeCompare(best.updated_at || best.created_at) > 0
      ) {
        best = s;
      }
    }
    return best;
  }, [activeLocalContinueSession, selection, localDetail?.external_session_id, localSessions, sessions]);

  const activeLocalLinkedWorkspace = activeLocalLinkedSession?.workspace_id
    ? workspaceMap.get(activeLocalLinkedSession.workspace_id) || null
    : null;

  const activeLocalLinkedTask = activeLocalLinkedSession?.task_id
    ? taskMap.get(activeLocalLinkedSession.task_id) || null
    : null;

  const activeLocalWorkDir = resolveEffectiveWorkDir(
    localDetail?.cwd,
    activeLocalLinkedSession?.work_dir,
    activeLocalLinkedWorkspace?.worktree_path
  );

  const activeLocalProjectId =
    activeLocalLinkedSession?.project_id ||
    activeLocalLinkedWorkspace?.project_id ||
    activeLocalLinkedTask?.project_id ||
    '';

  const localCombinedEvents = useMemo<TimelineItem[]>(
    () => combineLocalAndLiveEvents(localEvents, localLiveEvents),
    [localEvents, localLiveEvents]
  );

  const persistLastChatSettings = useCallback((next: LastChatSettings) => {
    const saved = saveLastChatSettings(next);
    if (saved) {
      lastChatSettingsRef.current = saved;
    }
  }, []);

  const onlineAgents = useMemo(() => agents.filter((a) => a.status === 'online'), [agents]);
  const activeTargetKey = useMemo(() => buildQueueTargetKey(selection), [selection]);

  const activeProvider =
    selection?.source === 'managed'
      ? activeManagedSession?.provider || 'agy'
      : selection?.source === 'local'
        ? localDetail?.provider || 'agy'
        : provider;

  const isActiveRunning =
    (selection?.source === 'managed' &&
      (activeManagedSession?.status === 'running' || activeManagedSession?.status === 'waiting_permission')) ||
    (selection?.source === 'local' &&
      (activeLocalContinueSession?.status === 'running' ||
        activeLocalContinueSession?.status === 'waiting_permission'));

  const isTargetAgentOffline = useMemo(() => {
    if (agents.length === 0) return false;
    if (selection?.source === 'managed') {
      if (!activeManagedSession) return false;
      const ag = agentMap.get(activeManagedSession.agent_id);
      return !ag || ag.status !== 'online';
    }
    if (selection?.source === 'local') {
      const ag = agentMap.get(selection.agentId);
      return !ag || ag.status !== 'online';
    }
    if (explicitOrAssignedAgentId) {
      const ag = agentMap.get(explicitOrAssignedAgentId);
      return !ag || ag.status !== 'online';
    }
    return onlineAgents.length === 0;
  }, [agents.length, selection, activeManagedSession, agentMap, explicitOrAssignedAgentId, onlineAgents.length]);

  const activeUnresolvedAuthError = useMemo(() => {
    // Re-evaluate whenever authClearEpoch updates
    void authClearEpoch;
    if (isActiveRunning) return null;
    const raw =
      selection?.source === 'managed'
        ? detectUnresolvedAuthError(managedEvents, activeManagedSession?.provider)
        : selection?.source === 'local'
          ? detectUnresolvedAuthError(localLiveEvents, localDetail?.provider)
          : null;
    if (!raw) return null;
    const sig = `${activeTargetKey}:${raw.authEventId ?? raw.promptEventId ?? raw.message}`;
    if (clearedAuthSigsRef.current.has(sig)) return null;
    return raw;
  }, [
    authClearEpoch,
    isActiveRunning,
    selection?.source,
    managedEvents,
    activeManagedSession?.provider,
    localLiveEvents,
    localDetail?.provider,
    activeTargetKey,
  ]);

  const activeQueueItems = useMemo(
    () => promptQueue.filter((it) => it.targetKey === activeTargetKey),
    [promptQueue, activeTargetKey]
  );

  const otherQueueCount = promptQueue.length - activeQueueItems.length;

  const queueCountByTargetKey = useMemo(() => {
    const counts = new Map<string, number>();
    for (const item of promptQueue) {
      counts.set(item.targetKey, (counts.get(item.targetKey) || 0) + 1);
    }
    return counts;
  }, [promptQueue]);

  // Fallback auth-error auto-queueing when a turn finishes with failed status + auth error text
  useEffect(() => {
    if (!activeUnresolvedAuthError) return;
    const sid =
      selection?.source === 'managed'
        ? activeManagedSession?.id
        : selection?.source === 'local'
          ? localContinueSessionId
          : '';
    if (!sid) return;
    const status =
      selection?.source === 'managed'
        ? activeManagedSession?.status
        : activeLocalContinueSession?.status;
    if (status !== 'failed') return;
    const submitted = lastSubmittedTurnRef.current[sid];
    if (!submitted || submitted.autoQueued) return;
    submitted.autoQueued = true;
    setPromptQueue((prev) => {
      if (
        prev.some(
          (it) =>
            it.targetKey === submitted.targetKey &&
            it.reason === 'auth_required' &&
            it.prompt === submitted.prompt
        )
      ) {
        return prev;
      }
      return [
        {
          id: createQueueItemId(),
          targetKey: submitted.targetKey,
          target: submitted.target,
          prompt: submitted.prompt,
          attachments: submitted.attachments,
          reason: 'auth_required',
          reasonDetail:
            activeUnresolvedAuthError.message ||
            `${providerDisplayName(activeUnresolvedAuthError.provider)} のログインが必要です`,
          createdAt: new Date().toISOString(),
        },
        ...prev,
      ];
    });
  }, [
    activeUnresolvedAuthError,
    selection?.source,
    activeManagedSession?.id,
    activeManagedSession?.status,
    localContinueSessionId,
    activeLocalContinueSession?.status,
  ]);

  // Unlock offline/send-error queued items whenever their target agent comes online
  useEffect(() => {
    const curOnline = new Set(agents.filter((a) => a.status === 'online').map((a) => a.id));
    const newlyOnline = new Set<string>();
    for (const id of curOnline) {
      if (!prevOnlineAgentIdsRef.current.has(id)) {
        newlyOnline.add(id);
      }
    }
    prevOnlineAgentIdsRef.current = curOnline;
    if (newlyOnline.size === 0) return;

    setPromptQueue((prev) => {
      let changed = false;
      const next = prev.map((item) => {
        if (item.reason !== 'agent_offline' && item.reason !== 'send_error') return item;
        const targetAgentId =
          (item.target.agentId || '').trim() ||
          (item.target.projectId ? (projectMap.get(item.target.projectId)?.agent_id || '').trim() : '');
        const matches = targetAgentId ? newlyOnline.has(targetAgentId) : curOnline.size > 0;
        if (!matches) return item;
        changed = true;
        return {
          ...item,
          reason: 'manual' as QueueReason,
          reasonDetail: undefined,
          lastError: undefined,
        };
      });
      return changed ? next : prev;
    });
  }, [agents, projectMap]);

  const buildCurrentQueueTarget = useCallback((): { targetKey: string; target: QueuedPromptTarget } => {
    const useWsChoice = Boolean(activeKanbanWorkspace && selectedWorkspaceModelChoice);
    const effectiveProvider = useWsChoice ? selectedWorkspaceModelChoice!.provider : provider;
    const effectiveModel = useWsChoice ? selectedWorkspaceModelChoice!.model || '' : model.trim();
    const effectiveEffort = useWsChoice ? selectedWorkspaceModelChoice!.reasoning_effort || '' : reasoningEffort.trim();
    if (selection?.source === 'managed' && activeManagedSession) {
      const wsProject = activeWorkspace ? projectMap.get(activeWorkspace.project_id) : undefined;
      const directProject = activeManagedSession.project_id
        ? projectMap.get(activeManagedSession.project_id)
        : undefined;
      const kwId = activeManagedSession.kanban_workspace_id || undefined;
      const managedProv = kwId && useWsChoice ? effectiveProvider : activeManagedSession.provider;
      return {
        targetKey: `managed:${activeManagedSession.id}`,
        target: {
          source: 'managed',
          sessionId: activeManagedSession.id,
          kanbanWorkspaceId: kwId,
          newWorkspaceSession: false,
          agentId: activeManagedSession.agent_id,
          projectId: directProject?.id || wsProject?.id || activeManagedSession.project_id || '',
          workDir: activeManagedSession.work_dir || wsProject?.repo_path || directProject?.repo_path || '',
          provider: managedProv,
          model: managedProv === 'shell' ? '' : effectiveModel,
          reasoningEffort: managedProv === 'shell' ? '' : effectiveEffort,
          permissionMode,
        },
      };
    }
    if (selection?.source === 'local') {
      const localProvider = localDetail?.provider || 'agy';
      return {
        targetKey: `local:${selection.agentId}:${selection.id}`,
        target: {
          source: 'local',
          sessionId: localContinueSessionId || undefined,
          agentId: selection.agentId,
          localSessionId: selection.id,
          externalSessionId: localDetail?.external_session_id || '',
          title: localDetail?.title || '',
          projectId: activeLocalProjectId || undefined,
          workDir: activeLocalWorkDir,
          provider: localProvider,
          model: localProvider === 'shell' ? '' : effectiveModel,
          reasoningEffort: localProvider === 'shell' ? '' : effectiveEffort,
          permissionMode,
        },
      };
    }
    if (activeKanbanWorkspace) {
      return {
        targetKey: `workspace:${activeKanbanWorkspace.id}`,
        target: {
          source: 'new',
          kanbanWorkspaceId: activeKanbanWorkspace.id,
          newWorkspaceSession: true,
          agentId: selectedAgentId,
          provider: effectiveProvider,
          model: effectiveProvider === 'shell' ? '' : effectiveModel,
          reasoningEffort: effectiveProvider === 'shell' ? '' : effectiveEffort,
          permissionMode,
        },
      };
    }
    const resolvedWorkDir =
      chatExecMode === 'worktree' && worktreeAction === 'existing' && selectedExistingWorktreePath
        ? selectedExistingWorktreePath
        : workDir.trim();
    const shouldCreateWorktree = chatExecMode === 'worktree' && worktreeAction === 'create';
    return {
      targetKey: 'new',
      target: {
        source: 'new',
        agentId: selectedAgentId,
        projectId: selectedProjectId,
        workDir: resolvedWorkDir,
        createWorktree: shouldCreateWorktree,
        worktreeBranch: shouldCreateWorktree ? newWtBranch.trim() : undefined,
        worktreeBaseBranch: shouldCreateWorktree ? newWtBaseBranch.trim() : undefined,
        worktreeLocationMode: shouldCreateWorktree ? newWtLocationMode : undefined,
        worktreeCustomBaseDir:
          shouldCreateWorktree && newWtLocationMode === 'custom' ? newWtCustomBaseDir.trim() : undefined,
        provider,
        model: provider === 'shell' ? '' : effectiveModel,
        reasoningEffort: provider === 'shell' ? '' : effectiveEffort,
        permissionMode,
      },
    };
  }, [
    selection,
    activeManagedSession,
    activeWorkspace,
    activeKanbanWorkspace,
    selectedWorkspaceModelChoice,
    projectMap,
    localDetail,
    localContinueSessionId,
    activeLocalProjectId,
    activeLocalWorkDir,
    selectedAgentId,
    selectedProjectId,
    workDir,
    chatExecMode,
    worktreeAction,
    selectedExistingWorktreePath,
    newWtBranch,
    newWtBaseBranch,
    newWtLocationMode,
    newWtCustomBaseDir,
    provider,
    model,
    reasoningEffort,
    permissionMode,
  ]);

  const enqueueInstruction = useCallback(
    (
      targetKey: string,
      target: QueuedPromptTarget,
      text: string,
      atts: DraftAttachment[],
      reason: QueueReason,
      reasonDetail?: string,
      lastError?: string
    ) => {
      const item: QueuedPromptItem = {
        id: createQueueItemId(),
        targetKey,
        target,
        prompt: text,
        attachments: atts,
        reason,
        reasonDetail,
        lastError,
        createdAt: new Date().toISOString(),
      };
      setPromptQueue((prev) => [...prev, item]);
      return item;
    },
    []
  );

  const sendTargetPayload = useCallback(
    async (
      targetKey: string,
      target: QueuedPromptTarget,
      text: string,
      atts: DraftAttachment[]
    ): Promise<{ createdSession?: AgentSession; sessionId?: string }> => {
      const attPayload = atts.map((a) => ({
        name: a.name,
        mime_type: a.mime_type,
        data_b64: a.data_b64,
      }));
      const effectiveMode = target.permissionMode === 'default' ? '' : target.permissionMode;
      const effectiveModel = target.provider === 'shell' ? '' : target.model.trim();
      const effectiveEffort = target.provider === 'shell' ? '' : target.reasoningEffort.trim();

      if (target.kanbanWorkspaceId) {
        const res = await apiFetch<WorkspaceChatResponse>(
          `/api/v1/kanban/workspaces/${encodeURIComponent(target.kanbanWorkspaceId)}/chat`,
          {
            method: 'POST',
            body: JSON.stringify({
              prompt: text,
              agent_id: target.agentId || '',
              provider: target.provider || '',
              model: effectiveModel,
              reasoning_effort: effectiveEffort,
              permission_mode: effectiveMode,
              attachments: attPayload,
              session_id: target.newWorkspaceSession ? '' : target.sessionId || '',
              new_session: Boolean(target.newWorkspaceSession),
            }),
          }
        );
        if (res.workspace) {
          onKanbanWorkspacesChange?.((prev) =>
            prev.map((w) => (w.id === res.workspace.id ? res.workspace : w))
          );
        }
        const sid = res.session?.id || target.sessionId || '';
        if (sid) {
          lastSubmittedTurnRef.current[sid] = {
            targetKey: `managed:${sid}`,
            target: {
              source: 'managed',
              sessionId: sid,
              kanbanWorkspaceId: target.kanbanWorkspaceId,
              newWorkspaceSession: false,
              agentId: res.session?.agent_id || target.agentId,
              provider: res.session?.provider || target.provider,
              model: effectiveModel,
              reasoningEffort: effectiveEffort,
              permissionMode: target.permissionMode,
            },
            prompt: text,
            attachments: atts,
            autoQueued: false,
          };
        }
        modelTouchedKeyRef.current = '';
        onRefreshAll();
        if (sid) {
          if (activeSelectionKeyRef.current === `managed:${sid}`) {
            loadManagedEvents(sid, { silent: true, incremental: true });
          } else {
            onSelect({ source: 'managed', id: sid });
          }
        }
        return { createdSession: res.session, sessionId: sid };
      }

      if (target.source === 'new') {
        const payload: Record<string, any> = {
          provider: target.provider,
          model: effectiveModel,
          reasoning_effort: effectiveEffort,
          prompt: text,
          attachments: attPayload,
          permission_mode: effectiveMode,
          require_permission: target.provider === 'shell' && target.permissionMode === 'ask',
        };
        const effectiveAgentId =
          (target.agentId || '').trim() ||
          (target.projectId ? (projectMap.get(target.projectId)?.agent_id || '').trim() : '');
        if (effectiveAgentId) payload.agent_id = effectiveAgentId;
        if (target.projectId) payload.project_id = target.projectId;
        if (target.workDir?.trim()) payload.work_dir = target.workDir.trim();
        if (target.createWorktree) {
          payload.create_worktree = true;
          if (target.worktreeBranch?.trim()) payload.worktree_branch = target.worktreeBranch.trim();
          if (target.worktreeBaseBranch?.trim()) payload.worktree_base_branch = target.worktreeBaseBranch.trim();
          if (target.worktreeLocationMode?.trim()) payload.worktree_location_mode = target.worktreeLocationMode.trim();
          if (target.worktreeCustomBaseDir?.trim()) payload.worktree_custom_base_dir = target.worktreeCustomBaseDir.trim();
        }
        const created = await apiFetch<AgentSession>('/api/v1/sessions', {
          method: 'POST',
          body: JSON.stringify(payload),
        });
        const resolvedProjectId = created.project_id || target.projectId || '';
        lastSubmittedTurnRef.current[created.id] = {
          targetKey: `managed:${created.id}`,
          target: {
            source: 'managed',
            sessionId: created.id,
            agentId: created.agent_id,
            projectId: resolvedProjectId || undefined,
            workDir: created.work_dir || target.workDir || '',
            provider: created.provider || target.provider,
            model: effectiveModel,
            reasoningEffort: effectiveEffort,
            permissionMode: target.permissionMode,
          },
          prompt: text,
          attachments: atts,
          autoQueued: false,
        };
        persistLastChatSettings({
          agentId: target.agentId || '',
          projectId: resolvedProjectId,
          workDir: target.workDir?.trim() || '',
          provider: target.provider,
          model: effectiveModel,
          reasoningEffort: effectiveEffort,
          permissionMode: target.permissionMode,
        });
        onRefreshAll();
        if (!activeSelectionKeyRef.current) {
          onSelect({ source: 'managed', id: created.id });
        }
        return { createdSession: created, sessionId: created.id };
      }

      if (target.source === 'managed' && target.sessionId) {
        const sid = target.sessionId;
        await apiFetch(`/api/v1/sessions/${sid}/prompt`, {
          method: 'POST',
          body: JSON.stringify({
            prompt: text,
            model: effectiveModel,
            reasoning_effort: effectiveEffort,
            attachments: attPayload,
            permission_mode: effectiveMode,
            require_permission: target.provider === 'shell' && target.permissionMode === 'ask',
          }),
        });
        lastSubmittedTurnRef.current[sid] = {
          targetKey,
          target,
          prompt: text,
          attachments: atts,
          autoQueued: false,
        };
        const managedSess = sessionsRef.current.find((s) => s.id === sid);
        const ws = managedSess?.workspace_id ? workspaceMap.get(managedSess.workspace_id) : undefined;
        const wsProject = ws ? projectMap.get(ws.project_id) : undefined;
        const managedWorkDir = resolveEffectiveWorkDir(
          managedSess?.work_dir,
          wsProject?.repo_path,
          target.workDir
        );
        const linkedTask = managedSess?.task_id ? taskMap.get(managedSess.task_id) : undefined;
        const resolvedManagedProj = resolveConversationProject({
          projects,
          projectMap,
          agentId: managedSess?.agent_id || target.agentId || '',
          projectId: managedSess?.project_id || target.projectId,
          workspace: ws,
          task: linkedTask,
          workDir: managedWorkDir,
        });
        const preserveAutoAgent = (lastChatSettingsRef.current?.agentId || '') === '';
        persistLastChatSettings({
          agentId: preserveAutoAgent ? '' : managedSess?.agent_id || target.agentId || '',
          projectId:
            resolvedManagedProj.isRegistered && resolvedManagedProj.projectId
              ? resolvedManagedProj.projectId
              : '',
          workDir: managedWorkDir,
          provider: managedSess?.provider || target.provider,
          model: effectiveModel,
          reasoningEffort: effectiveEffort,
          permissionMode: target.permissionMode,
        });
        modelTouchedKeyRef.current = '';
        onRefreshAll();
        if (activeSelectionKeyRef.current === `managed:${sid}`) {
          loadManagedEvents(sid, { silent: true, incremental: true });
        }
        return { sessionId: sid };
      }

      if (target.source === 'local' && target.agentId) {
        if (activeSelectionKeyRef.current === targetKey) {
          clearLocalHandoffTimers();
        }
        const continueId =
          target.sessionId ||
          (activeSelectionKeyRef.current === targetKey ? localContinueSessionIdRef.current : '');
        const localWorkDir = resolveEffectiveWorkDir(target.workDir);
        let sid = continueId;
        let created: AgentSession | undefined;

        if (continueId) {
          await apiFetch(`/api/v1/sessions/${continueId}/prompt`, {
            method: 'POST',
            body: JSON.stringify({
              prompt: text,
              model: effectiveModel,
              reasoning_effort: effectiveEffort,
              attachments: attPayload,
              permission_mode: effectiveMode,
              require_permission: target.provider === 'shell' && target.permissionMode === 'ask',
            }),
          });
          if (activeSelectionKeyRef.current === targetKey) {
            syncLocalLiveTurnEvents(continueId, localLiveEventsRef.current.length > 0);
          }
        } else {
          const localPayload: Record<string, any> = {
            agent_id: target.agentId,
            provider: target.provider,
            model: effectiveModel,
            reasoning_effort: effectiveEffort,
            external_session_id: target.externalSessionId || '',
            permission_mode: effectiveMode,
            work_dir: localWorkDir,
            title: target.title || '',
            prompt: text,
            attachments: attPayload,
            require_permission: target.provider === 'shell' && target.permissionMode === 'ask',
          };
          if (target.projectId) localPayload.project_id = target.projectId;
          created = await apiFetch<AgentSession>('/api/v1/sessions', {
            method: 'POST',
            body: JSON.stringify(localPayload),
          });
          sid = created.id;
          if (activeSelectionKeyRef.current === targetKey) {
            localContinueSessionIdRef.current = created.id;
            setLocalContinueSessionId(created.id);
            syncLocalLiveTurnEvents(created.id, false);
          }
        }
        const effectiveLocalProjectId = created?.project_id || target.projectId || '';
        if (sid) {
          lastSubmittedTurnRef.current[sid] = {
            targetKey,
            target: {
              ...target,
              sessionId: sid,
              projectId: effectiveLocalProjectId || undefined,
              workDir: created?.work_dir || localWorkDir,
            },
            prompt: text,
            attachments: atts,
            autoQueued: false,
          };
        }
        const resolvedLocalProj = resolveConversationProject({
          projects,
          projectMap,
          agentId: target.agentId,
          projectId: effectiveLocalProjectId || undefined,
          workDir: created?.work_dir || localWorkDir,
        });
        const preserveAutoAgent = (lastChatSettingsRef.current?.agentId || '') === '';
        persistLastChatSettings({
          agentId: preserveAutoAgent ? '' : target.agentId,
          projectId:
            resolvedLocalProj.isRegistered && resolvedLocalProj.projectId
              ? resolvedLocalProj.projectId
              : '',
          workDir: created?.work_dir || localWorkDir,
          provider: target.provider,
          model: effectiveModel,
          reasoningEffort: effectiveEffort,
          permissionMode: target.permissionMode,
        });
        modelTouchedKeyRef.current = '';
        onRefreshAll();
        return { createdSession: created, sessionId: sid };
      }

      throw new Error('送信先セッションが見つかりませんでした');
    },
    [
      persistLastChatSettings,
      onRefreshAll,
      onSelect,
      onKanbanWorkspacesChange,
      workspaceMap,
      projectMap,
      taskMap,
      projects,
      loadManagedEvents,
      clearLocalHandoffTimers,
      syncLocalLiveTurnEvents,
    ]
  );

  const dispatchQueuedItem = useCallback(
    async (item: QueuedPromptItem) => {
      if (queueDrainingRef.current) return;
      queueDrainingRef.current = true;
      setSendingQueueItemId(item.id);
      setErrMsg('');
      setQueueNotice('');

      try {
        const res = await sendTargetPayload(item.targetKey, item.target, item.prompt, item.attachments);
        if (res.sessionId) {
          locallyStartedSessionsRef.current.add(res.sessionId);
          setSessionTurnEpoch((n) => n + 1);
        }
        setPromptQueue((prev) => {
          const remaining = prev.filter((it) => it.id !== item.id);
          if (item.target.source === 'new' && res.createdSession) {
            const created = res.createdSession;
            return retargetQueuedItems(
              remaining,
              'new',
              `managed:${created.id}`,
              {
                source: 'managed',
                sessionId: created.id,
                agentId: created.agent_id,
                projectId: created.project_id || item.target.projectId || undefined,
                provider: created.provider || item.target.provider,
                workDir: created.work_dir || item.target.workDir || '',
              },
              'busy'
            );
          }
          if (item.target.source === 'local' && res.createdSession) {
            const created = res.createdSession;
            return retargetQueuedItems(
              remaining,
              item.targetKey,
              item.targetKey,
              { sessionId: created.id },
              'busy'
            );
          }
          return remaining;
        });
      } catch (e: any) {
        const classified = classifySendError(item.target.provider, e?.message);
        setPromptQueue((prev) =>
          prev.map((it) =>
            it.id === item.id
              ? {
                  ...it,
                  reason: classified.reason,
                  reasonDetail: classified.detail,
                  lastError: classified.detail,
                }
              : it
          )
        );
      } finally {
        queueDrainingRef.current = false;
        setSendingQueueItemId(null);
      }
    },
    [sendTargetPayload]
  );

  // Automatic FIFO queue drain when recovery conditions are met (login completed, agent online, turn completed)
  useEffect(() => {
    void sessionTurnEpoch;
    void authClearEpoch;
    if (queuePaused || queueDrainingRef.current || sendingQueueItemId || promptQueue.length === 0) {
      return;
    }

    // Check only the FIFO head of each targetKey (prefer active conversation first)
    const headsByKey = new Map<string, QueuedPromptItem>();
    for (const item of promptQueue) {
      if (!headsByKey.has(item.targetKey)) {
        headsByKey.set(item.targetKey, item);
      }
    }
    const candidates: QueuedPromptItem[] = [];
    const activeHead = headsByKey.get(activeTargetKey);
    if (activeHead) candidates.push(activeHead);
    for (const [k, item] of headsByKey.entries()) {
      if (k !== activeTargetKey) candidates.push(item);
    }

    const isEligible = (item: QueuedPromptItem): boolean => {
      if (item.lastError) return false;
      if (item.reason === 'auth_required') return false;

      // Verify target agent is online
      const targetAgentId =
        (item.target.agentId || '').trim() ||
        (item.target.projectId ? (projectMap.get(item.target.projectId)?.agent_id || '').trim() : '');
      if (targetAgentId) {
        const ag = agentMap.get(targetAgentId);
        if (!ag || ag.status !== 'online') return false;
      } else if (onlineAgents.length === 0) {
        return false;
      }

      if (item.targetKey === activeTargetKey && activeUnresolvedAuthError) {
        return false;
      }

      if (item.target.source === 'managed' && item.target.sessionId) {
        const sid = item.target.sessionId;
        if (locallyStartedSessionsRef.current.has(sid)) return false;
        const sess = sessions.find((s) => s.id === sid);
        if (!sess && item.reason === 'busy') return false;
        if (sess && (sess.status === 'running' || sess.status === 'waiting_permission')) return false;
        if (sess && (sess.status === 'failed' || sess.status === 'cancelled') && item.reason === 'busy') {
          return false;
        }
      }

      if (item.target.source === 'local') {
        const sid =
          item.target.sessionId || (item.targetKey === activeTargetKey ? localContinueSessionId : '');
        if (sid) {
          if (locallyStartedSessionsRef.current.has(sid)) return false;
          const sess = sessions.find((s) => s.id === sid);
          if (!sess && item.reason === 'busy') return false;
          if (sess && (sess.status === 'running' || sess.status === 'waiting_permission')) return false;
          if (sess && (sess.status === 'failed' || sess.status === 'cancelled') && item.reason === 'busy') {
            return false;
          }
        }
      }

      return true;
    };

    const nextItem = candidates.find(isEligible);
    if (nextItem) {
      void dispatchQueuedItem(nextItem);
    }
  }, [
    promptQueue,
    queuePaused,
    sendingQueueItemId,
    agents,
    agentMap,
    projectMap,
    onlineAgents.length,
    sessions,
    sessionTurnEpoch,
    authClearEpoch,
    activeTargetKey,
    activeUnresolvedAuthError,
    localContinueSessionId,
    dispatchQueuedItem,
  ]);

  const composerQueueReason: QueueReason | null = isTargetAgentOffline
    ? 'agent_offline'
    : activeUnresolvedAuthError
      ? 'auth_required'
      : isActiveRunning
        ? 'busy'
        : activeQueueItems.length > 0
          ? 'manual'
          : null;

  const activeTargetBlockedReason =
    selection === null && !activeKanbanWorkspace
      ? newChatTargetBlockedReason
      : selection?.source === 'managed'
        ? existingSessionBlockedReason
        : null;

  const isActiveDirCheckPending =
    selection === null && !activeKanbanWorkspace
      ? isNewChatDirCheckPending
      : selection?.source === 'managed'
        ? isManagedDirCheckPending
        : false;

  const canSend =
    !busy &&
    !activeTargetBlockedReason &&
    !isActiveDirCheckPending &&
    (Boolean(prompt.trim()) || attachments.length > 0);

  const handleQueueCurrentDraft = useCallback(
    (explicitReason?: QueueReason, reasonDetail?: string) => {
      if (activeTargetBlockedReason || isActiveDirCheckPending) {
        if (activeTargetBlockedReason) setErrMsg(activeTargetBlockedReason);
        return;
      }
      const text = prompt.trim();
      if (!text && attachments.length === 0) return;
      const { targetKey, target } = buildCurrentQueueTarget();
      const reason = explicitReason || composerQueueReason || 'manual';
      const detail =
        reasonDetail ||
        (reason === 'auth_required'
          ? `${providerDisplayName(target.provider)} のログイン完了後に送信されます`
          : reason === 'agent_offline'
            ? 'エージェントのオンライン復帰後に送信されます'
            : reason === 'busy'
              ? '現在の処理が完了した後に自動送信されます'
              : undefined);
      enqueueInstruction(targetKey, target, text, attachments, reason, detail);
      setPrompt('');
      setAttachments([]);
      setErrMsg('');
      setQueueNotice('');
    },
    [
      activeTargetBlockedReason,
      isActiveDirCheckPending,
      prompt,
      attachments,
      buildCurrentQueueTarget,
      composerQueueReason,
      enqueueInstruction,
    ]
  );

  const handleQueueFailedAuthPrompt = useCallback(
    (targetProvider: string) => {
      const promptText =
        activeUnresolvedAuthError?.promptText ||
        (selection?.source === 'managed'
          ? activeManagedSession?.prompt || ''
          : '');
      if (!promptText.trim()) return;
      const { targetKey, target } = buildCurrentQueueTarget();
      const normalizedTarget: QueuedPromptTarget = {
        ...target,
        provider: targetProvider || target.provider,
      };
      setPromptQueue((prev) => {
        if (
          prev.some(
            (it) =>
              it.targetKey === targetKey &&
              it.reason === 'auth_required' &&
              it.prompt === promptText.trim()
          )
        ) {
          return prev;
        }
        return [
          {
            id: createQueueItemId(),
            targetKey,
            target: normalizedTarget,
            prompt: promptText.trim(),
            attachments: [],
            reason: 'auth_required',
            reasonDetail: `${providerDisplayName(targetProvider)} のログインが必要です`,
            createdAt: new Date().toISOString(),
          },
          ...prev,
        ];
      });
    },
    [activeUnresolvedAuthError, selection?.source, activeManagedSession?.prompt, buildCurrentQueueTarget]
  );

  const handleSubmitMessage = async (e?: React.FormEvent) => {
    e?.preventDefault();
    if (activeTargetBlockedReason) {
      setErrMsg(activeTargetBlockedReason);
      return;
    }
    if (isActiveDirCheckPending || !canSend) return;

    const trimmedPrompt = prompt.trim();
    if (attachments.length === 0 && activeProvider !== 'shell') {
      const modelCmdMatch = trimmedPrompt.match(/^\/model(?:\s+(.*))?$/i);
      if (modelCmdMatch) {
        const nextModelArg = (modelCmdMatch[1] || '').trim();
        setPrompt('');
        setCursorPos(0);
        setDismissedAutocompleteKey('');
        if (nextModelArg) {
          modelTouchedKeyRef.current = selectionKey || 'new';
          setModel(nextModelArg);
          setReasoningEffort('');
          setQueueNotice(`モデルを ${nextModelArg} に切り替えました`);
        } else {
          setModelPickerOpenEpoch((n) => n + 1);
        }
        return;
      }
    }

    if (composerQueueReason !== null) {
      handleQueueCurrentDraft(composerQueueReason);
      return;
    }

    setBusy(true);
    setErrMsg('');
    setQueueNotice('');
    const text = trimmedPrompt;
    const currentAttachments = [...attachments];
    const { targetKey, target } = buildCurrentQueueTarget();

    try {
      await sendTargetPayload(targetKey, target, text, currentAttachments);
      setPrompt('');
      setCursorPos(0);
      setAttachments([]);
    } catch (e: any) {
      const msg = e?.message || 'メッセージの送信に失敗しました';
      const classified = classifySendError(target.provider, msg);
      if (classified.shouldAutoQueue) {
        enqueueInstruction(
          targetKey,
          target,
          text,
          currentAttachments,
          classified.reason,
          classified.detail,
          classified.detail
        );
        setPrompt('');
        setCursorPos(0);
        setAttachments([]);
        setQueueNotice('送信できなかったためキューに追加しました');
      } else {
        setErrMsg(msg);
      }
    } finally {
      setBusy(false);
    }
  };

  const handleStopActive = async () => {
    const sid =
      selection?.source === 'managed'
        ? activeManagedSession?.id
        : selection?.source === 'local'
          ? localContinueSessionId
          : '';
    if (!sid) return;
    await apiFetch(`/api/v1/sessions/${sid}/stop`, { method: 'POST' }).catch(() => {});
    onRefreshAll();
  };

  const handleRespondPermission = async (
    requestId: string,
    approved: boolean,
    decision?: 'allow_once' | 'allow_always' | 'deny',
    optionId?: string,
    answers?: Record<string, string | string[]>
  ) => {
    const sid =
      selection?.source === 'managed'
        ? activeManagedSession?.id
        : selection?.source === 'local'
          ? localContinueSessionId
          : '';
    if (!sid) return;
    await apiFetch(`/api/v1/sessions/${sid}/permission`, {
      method: 'POST',
      body: JSON.stringify({
        request_id: requestId,
        approved,
        decision: decision || (approved ? 'allow_once' : 'deny'),
        option_id: optionId || '',
        ...(answers ? { answers } : {}),
      }),
    }).catch((e: any) => setErrMsg(e.message));
  };

  const openProviderLogin = useCallback(
    (targetProvider: string) => {
      if (!supportsProviderLogin(targetProvider)) return;
      if (selection?.source === 'managed' && activeManagedSession) {
        const lastUserEv = [...managedEvents].reverse().find((e) => e.kind === 'user_prompt');
        const retryPrompt =
          typeof lastUserEv?.payload?.text === 'string' && lastUserEv.payload.text.trim()
            ? lastUserEv.payload.text
            : activeManagedSession.prompt;
        setLoginModal({
          agentId: activeManagedSession.agent_id,
          agentName: activeManagedAgent?.name,
          provider: targetProvider,
          workDir: activeWorkspace?.worktree_path || activeManagedSession.work_dir || '',
          retrySessionId: activeManagedSession.id,
          retryPrompt,
        });
        return;
      }
      if (selection?.source === 'local') {
        const lastLiveUserEv = [...localLiveEvents].reverse().find((e) => e.kind === 'user_prompt');
        const retryPrompt =
          typeof lastLiveUserEv?.payload?.text === 'string' ? lastLiveUserEv.payload.text : '';
        setLoginModal({
          agentId: selection.agentId,
          agentName: localDetail?.agent_name || agentMap.get(selection.agentId)?.name,
          provider: targetProvider,
          workDir: activeLocalWorkDir,
          retrySessionId: localContinueSessionId || undefined,
          retryPrompt: retryPrompt || undefined,
        });
        return;
      }
      if (targetAgent) {
        setLoginModal({
          agentId: targetAgent.id,
          agentName: targetAgent.name,
          provider: targetProvider,
          workDir: workDir.trim(),
        });
      } else {
        setErrMsg('ログインを実行するにはオンラインのエージェントが必要です。');
      }
    },
    [
      selection,
      activeManagedSession,
      activeManagedAgent,
      activeWorkspace,
      managedEvents,
      localLiveEvents,
      localDetail,
      activeLocalWorkDir,
      localContinueSessionId,
      agentMap,
      targetAgent,
      workDir,
    ]
  );

  const handleRetryAfterLogin = async () => {
    if (!loginModal?.retrySessionId || !loginModal.retryPrompt) return;
    setBusy(true);
    setErrMsg('');
    try {
      const effectiveMode = permissionMode === 'default' ? '' : permissionMode;
      await apiFetch(`/api/v1/sessions/${loginModal.retrySessionId}/prompt`, {
        method: 'POST',
        body: JSON.stringify({
          prompt: loginModal.retryPrompt,
          model: loginModal.provider === 'shell' ? '' : model.trim(),
          reasoning_effort: loginModal.provider === 'shell' ? '' : reasoningEffort.trim(),
          permission_mode: effectiveMode,
          require_permission: loginModal.provider === 'shell' && permissionMode === 'ask',
        }),
      });
      onRefreshAll();
    } catch (e: any) {
      setErrMsg(e.message || '再実行に失敗しました');
    } finally {
      setBusy(false);
    }
  };

  const handleCreateProject = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setErrMsg('');
    try {
      const created = await apiFetch<Project>('/api/v1/projects', {
        method: 'POST',
        body: JSON.stringify({
          name: projName,
          repo_path: projRepoPath,
          repo_url: projRepoURL,
          agent_id: projAgentId,
          default_provider: projProvider,
        }),
      });
      setSelectedProjectId(created.id);
      if (created.repo_path) setWorkDir(created.repo_path);
      if (selectedAgentId && created.agent_id && selectedAgentId !== created.agent_id) {
        setSelectedAgentId(created.agent_id);
      }
      setProvider(created.default_provider || 'agy');
      setShowNewProject(false);
      setProjName('');
      setProjRepoPath('');
      setProjRepoURL('');
      onRefreshAll();
    } catch (e: any) {
      setErrMsg(e.message);
    } finally {
      setBusy(false);
    }
  };

  const handleSaveKanbanWorkspaceModal = async (payload: {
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
    setWorkspaceModalBusy(true);
    setErrMsg('');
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
        onKanbanWorkspacesChange?.((prev) => prev.map((w) => (w.id === saved.id ? saved : w)));
      } else {
        onKanbanWorkspacesChange?.((prev) => [...prev.filter((w) => w.id !== saved.id), saved]);
        setSelectedKanbanWorkspaceId(saved.id);
        setSelectedProjectId('');
        setWorkspacePanelDesktopOpen(true);
        if (selection !== null) {
          onSelect(null);
        }
      }
      setShowWorkspaceModal(false);
      setEditingKanbanWorkspace(null);
      onRefreshAll();
    } catch (e: any) {
      setErrMsg(e?.message || 'Workspace の保存に失敗しました');
    } finally {
      setWorkspaceModalBusy(false);
    }
  };

  const handleDeleteKanbanWorkspaceModal = async (id: string) => {
    setWorkspaceModalBusy(true);
    setErrMsg('');
    try {
      await apiFetch(`/api/v1/kanban/workspaces/${id}`, { method: 'DELETE' });
      onKanbanWorkspacesChange?.((prev) => prev.filter((w) => w.id !== id));
      if (selectedKanbanWorkspaceId === id) {
        setSelectedKanbanWorkspaceId('');
      }
      setShowWorkspaceModal(false);
      setEditingKanbanWorkspace(null);
      onRefreshAll();
    } catch (e: any) {
      setErrMsg(e?.message || 'Workspace の削除に失敗しました');
    } finally {
      setWorkspaceModalBusy(false);
    }
  };

  useEffect(() => {
    if (!selection) {
      const el = newChatScrollRef.current;
      if (el) {
        newChatScrollTrackerRef.current.sync({
          scrollTop: el.scrollTop,
          scrollHeight: el.scrollHeight,
          clientHeight: el.clientHeight,
        });
      } else {
        newChatScrollTrackerRef.current.reset();
      }
    }
  }, [selection]);

  const handleNewChatScroll = () => {
    const el = newChatScrollRef.current;
    if (!el) return;
    const dir = newChatScrollTrackerRef.current.update({
      scrollTop: el.scrollTop,
      scrollHeight: el.scrollHeight,
      clientHeight: el.clientHeight,
    });
    if (dir) {
      onScrollDirection(dir);
    }
  };

  const totalConversations = originFilteredItems.length;

  const activeModelAgentId =
    selection?.source === 'managed'
      ? activeManagedSession?.agent_id
      : selection?.source === 'local'
        ? selection.agentId
        : targetAgent?.id;

  const activeComposerWorkDir =
    selection?.source === 'managed'
      ? activeWorkspace?.worktree_path || activeManagedSession?.work_dir || ''
      : selection?.source === 'local'
        ? activeLocalWorkDir
        : workDir.trim() || targetAgent?.allowed_roots?.[0] || '';

  const effectiveTriggers = useMemo<AutocompleteTrigger[]>(() => {
    const defaults = getTriggersForProvider(activeProvider);
    if (defaults.length === 0) return [];
    const valid = harnessTriggers.filter((t): t is AutocompleteTrigger => t === '/' || t === '$' || t === '@');
    return valid.length > 0 ? valid : defaults;
  }, [activeProvider, harnessTriggers]);

  // Fetch harness-specific slash commands, skills, and @agents when provider/agent/workDir changes
  useEffect(() => {
    const defaultTriggers = getTriggersForProvider(activeProvider);
    const fallbackCmds = getFallbackCommandsForProvider(activeProvider);
    setHarnessTriggers(defaultTriggers);
    if (defaultTriggers.length === 0) {
      setHarnessCommands([]);
      setCommandsLoading(false);
      return;
    }

    const cacheKey = `${activeModelAgentId || 'none'}::${activeProvider}::${activeComposerWorkDir}`;
    const forceRefresh = commandsRefreshEpoch > lastHandledCommandsRefreshRef.current;
    if (forceRefresh) {
      lastHandledCommandsRefreshRef.current = commandsRefreshEpoch;
    }
    const cached = !forceRefresh ? commandsCacheRef.current.get(cacheKey) : undefined;
    if (cached) {
      setHarnessCommands(cached.commands);
      setHarnessTriggers(cached.triggers);
      setCommandsLoading(false);
      return;
    }

    setHarnessCommands(fallbackCmds);
    if (!activeModelAgentId) {
      setCommandsLoading(false);
      return;
    }

    let cancelled = false;
    setCommandsLoading(true);
    const qs = new URLSearchParams({ provider: activeProvider });
    if (activeComposerWorkDir) qs.set('work_dir', activeComposerWorkDir);
    if (forceRefresh) qs.set('refresh', '1');

    apiFetch<AgentCommandsResponse>(`/api/v1/agents/${activeModelAgentId}/commands?${qs.toString()}`)
      .then((res) => {
        if (cancelled) return;
        const parsedTrigs = Array.isArray(res.triggers)
          ? res.triggers.filter((t): t is AutocompleteTrigger => t === '/' || t === '$' || t === '@')
          : [];
        const nextTrigs = parsedTrigs.length > 0 ? parsedTrigs : defaultTriggers;
        const nextCmds = mergeCommandsWithFallback(
          Array.isArray(res.commands) ? res.commands : [],
          fallbackCmds,
          nextTrigs
        );
        commandsCacheRef.current.set(cacheKey, { commands: nextCmds, triggers: nextTrigs });
        setHarnessCommands(nextCmds);
        setHarnessTriggers(nextTrigs);
      })
      .catch(() => {
        if (!cancelled) {
          setHarnessCommands(fallbackCmds);
          setHarnessTriggers(defaultTriggers);
        }
      })
      .finally(() => {
        if (!cancelled) setCommandsLoading(false);
      });

    return () => {
      cancelled = true;
    };
  }, [activeModelAgentId, activeProvider, activeComposerWorkDir, commandsRefreshEpoch]);

  const activeAutocompleteToken = useMemo(
    () => detectActiveAutocompleteToken(prompt, cursorPos, effectiveTriggers),
    [prompt, cursorPos, effectiveTriggers]
  );

  const autocompleteTokenKey = activeAutocompleteToken
    ? `${activeAutocompleteToken.trigger}:${activeAutocompleteToken.start}:${activeAutocompleteToken.query}`
    : '';

  const autocompleteOpen =
    Boolean(activeAutocompleteToken) && autocompleteTokenKey !== dismissedAutocompleteKey;

  // Fetch workspace files when `@` mention autocomplete is open
  useEffect(() => {
    if (!autocompleteOpen || activeAutocompleteToken?.trigger !== '@') {
      setMentionFilesLoading(false);
      return;
    }
    if (!activeModelAgentId) {
      setMentionFiles([]);
      setMentionFilesLoading(false);
      return;
    }

    let cancelled = false;
    const query = activeAutocompleteToken.query;
    setMentionFilesLoading(true);
    const timer = window.setTimeout(() => {
      const qs = new URLSearchParams({ limit: '40' });
      if (activeComposerWorkDir) qs.set('work_dir', activeComposerWorkDir);
      if (query) qs.set('q', query);
      apiFetch<SearchFilesResponse>(`/api/v1/agents/${activeModelAgentId}/files?${qs.toString()}`)
        .then((res) => {
          if (!cancelled) {
            setMentionFiles(Array.isArray(res.entries) ? res.entries : []);
          }
        })
        .catch(() => {
          if (!cancelled) setMentionFiles([]);
        })
        .finally(() => {
          if (!cancelled) setMentionFilesLoading(false);
        });
    }, 90);

    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [autocompleteOpen, activeAutocompleteToken?.trigger, activeAutocompleteToken?.query, activeModelAgentId, activeComposerWorkDir]);

  const autocompleteItems = useMemo<ComposerSuggestionItem[]>(() => {
    if (!activeAutocompleteToken || !autocompleteOpen) return [];
    const { trigger, query } = activeAutocompleteToken;
    if (trigger === '@') {
      const agentMentions = buildCommandSuggestions(harnessCommands, '@', query);
      const fileMentions = buildFileMentionSuggestions(mentionFiles, query);
      return [...agentMentions, ...fileMentions];
    }
    return buildCommandSuggestions(harnessCommands, trigger, query);
  }, [activeAutocompleteToken, autocompleteOpen, harnessCommands, mentionFiles]);

  // Reset highlighted index when query or trigger changes
  useEffect(() => {
    setAutocompleteActiveIndex(0);
  }, [autocompleteTokenKey, autocompleteItems.length]);

  // Dismiss autocomplete when clicking outside the composer form
  useEffect(() => {
    if (!autocompleteOpen) return;
    const onPointerDown = (e: MouseEvent) => {
      if (composerFormRef.current && !composerFormRef.current.contains(e.target as Node)) {
        setDismissedAutocompleteKey(autocompleteTokenKey);
      }
    };
    document.addEventListener('mousedown', onPointerDown);
    return () => document.removeEventListener('mousedown', onPointerDown);
  }, [autocompleteOpen, autocompleteTokenKey]);

  const handleSelectAutocomplete = useCallback(
    (item: ComposerSuggestionItem) => {
      if (!activeAutocompleteToken) return;
      const { nextText, nextCursor } = applyAutocompleteSelection(prompt, activeAutocompleteToken, item);
      setPrompt(nextText);
      setCursorPos(nextCursor);
      setDismissedAutocompleteKey('');
      requestAnimationFrame(() => {
        const el = textareaRef.current;
        if (el) {
          el.focus();
          el.setSelectionRange(nextCursor, nextCursor);
        }
      });
    },
    [activeAutocompleteToken, prompt]
  );

  const handleInsertTriggerButton = useCallback(
    (trigger: AutocompleteTrigger) => {
      const currentCursor = textareaRef.current?.selectionStart ?? cursorPos;
      const { nextText, nextCursor } = insertTriggerIntoPrompt(prompt, currentCursor, trigger);
      setPrompt(nextText);
      setCursorPos(nextCursor);
      setDismissedAutocompleteKey('');
      requestAnimationFrame(() => {
        const el = textareaRef.current;
        if (el) {
          el.focus();
          el.setSelectionRange(nextCursor, nextCursor);
        }
      });
    },
    [prompt, cursorPos]
  );

  const activeLeadingSlashCommand = useMemo(() => {
    if (autocompleteOpen && activeAutocompleteToken?.trigger === '/') return null;
    if (!effectiveTriggers.includes('/')) return null;
    return findLeadingSlashCommand(prompt, harnessCommands);
  }, [autocompleteOpen, activeAutocompleteToken?.trigger, effectiveTriggers, prompt, harnessCommands]);

  const handleComposerKeyDown = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.nativeEvent.isComposing || e.keyCode === 229) {
      return;
    }

    if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
      e.preventDefault();
      if (autocompleteTokenKey) setDismissedAutocompleteKey(autocompleteTokenKey);
      handleSubmitMessage();
      return;
    }

    if (autocompleteOpen) {
      if (e.key === 'Escape') {
        e.preventDefault();
        setDismissedAutocompleteKey(autocompleteTokenKey);
        return;
      }
      if (autocompleteItems.length > 0) {
        if (e.key === 'ArrowDown') {
          e.preventDefault();
          setAutocompleteActiveIndex((idx) => (idx + 1) % autocompleteItems.length);
          return;
        }
        if (e.key === 'ArrowUp') {
          e.preventDefault();
          setAutocompleteActiveIndex((idx) => (idx - 1 + autocompleteItems.length) % autocompleteItems.length);
          return;
        }
        if (e.key === 'Tab' || (e.key === 'Enter' && !e.shiftKey)) {
          e.preventDefault();
          const chosen = autocompleteItems[autocompleteActiveIndex] || autocompleteItems[0];
          if (chosen) {
            handleSelectAutocomplete(chosen);
          }
          return;
        }
      }
    }

    if (isDesktopEnterToSend && e.key === 'Enter' && !e.shiftKey && !e.altKey) {
      e.preventDefault();
      if (autocompleteTokenKey) setDismissedAutocompleteKey(autocompleteTokenKey);
      handleSubmitMessage();
    }
  };

  const composerPlaceholder = activeTargetBlockedReason
    ? '対象マシンにフォルダが存在しないため送信できません'
    : !selection
      ? composerQueueReason === 'agent_offline'
        ? `${activeProvider} への指示をキューに追加...`
        : `${activeProvider} への指示を入力...`
      : composerQueueReason === 'auth_required'
        ? `ログイン後に実行する指示をキューに追加...`
        : composerQueueReason === 'agent_offline'
          ? `復帰後に送信する指示をキューに追加...`
          : composerQueueReason === 'busy'
            ? `次の指示をキューに追加...`
            : `${activeProvider} に続けて指示...`;

  // Auto-grow composer textarea from 1 line up to ~6 lines
  useEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    el.style.height = 'auto';
    el.style.height = `${Math.min(el.scrollHeight, 144)}px`;
  }, [prompt, selectionKey]);

  // Close mobile settings popover on viewport change, conversation switch, outside click, or Escape
  useEffect(() => {
    setMobileSettingsOpen(false);
  }, [isMobileViewport, selectionKey]);

  useEffect(() => {
    if (!mobileSettingsOpen) return;
    const onPointerDown = (e: MouseEvent) => {
      if (mobileSettingsRef.current && !mobileSettingsRef.current.contains(e.target as Node)) {
        setMobileSettingsOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setMobileSettingsOpen(false);
    };
    document.addEventListener('mousedown', onPointerDown);
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('mousedown', onPointerDown);
      document.removeEventListener('keydown', onKeyDown);
    };
  }, [mobileSettingsOpen]);

  const mobileQuotaState = useProviderQuota(
    activeProvider,
    isMobileViewport ? activeModelAgentId : undefined,
    model
  );

  const isElevatedPermission = useMemo(() => {
    const opts = getPermissionModes(activeProvider);
    const cur = opts.find((o) => o.id === permissionMode) || opts[0];
    return Boolean(cur?.elevated);
  }, [activeProvider, permissionMode]);

  const mobileSettingsAlertTone: 'rose' | 'amber' | null =
    mobileQuotaState.supported && mobileQuotaState.quota?.available && mobileQuotaState.minRemaining < 20
      ? 'rose'
      : (mobileQuotaState.supported && mobileQuotaState.quota?.available && mobileQuotaState.minRemaining < 50) ||
          (mobileQuotaState.supported && mobileQuotaState.authError) ||
          isElevatedPermission
        ? 'amber'
        : null;

  const showAlwaysComposer = !(selection?.source === 'managed' && managedSubView !== 'chat');

  const activeReviewAgentId =
    selection?.source === 'managed'
      ? activeManagedSession?.agent_id
      : selection?.source === 'local'
        ? selection.agentId
        : undefined;

  const activeReviewWorkDir =
    selection?.source === 'managed'
      ? activeWorkspace?.worktree_path || activeManagedSession?.work_dir || ''
      : selection?.source === 'local'
        ? activeLocalWorkDir
        : '';

  const activeReviewEvents =
    selection?.source === 'managed'
      ? managedEvents
      : selection?.source === 'local'
        ? localCombinedEvents
        : [];

  const activeTurnStartedAt = useMemo(() => {
    let ts: string | undefined;
    for (const ev of activeReviewEvents) {
      if (ev.kind === 'user_prompt' && ev.created_at) {
        ts = ev.created_at;
      }
    }
    return ts;
  }, [activeReviewEvents]);

  const activeReviewSessionKey =
    selection?.source === 'managed'
      ? `managed:${selection.id}`
      : selection?.source === 'local'
        ? `local:${selection.agentId}:${selection.id}`
        : '';

  const isReviewSessionActive =
    isActiveRunning ||
    (selection?.source === 'managed' &&
      (activeManagedSession?.status === 'pending' || activeManagedSession?.status === 'queued'));

  const activeReviewEventsLoading =
    selection?.source === 'managed'
      ? managedEventsLoading && managedEvents.length === 0
      : selection?.source === 'local'
        ? localDetailLoading && localCombinedEvents.length === 0
        : false;

  const inferredWriteTargets = useMemo(
    () => extractInferredWriteTargets(activeReviewEvents, activeReviewWorkDir),
    [activeReviewEvents, activeReviewWorkDir]
  );

  const newChatShellTarget = useMemo<ChatShellTarget | null>(
    () =>
      resolveNewChatShellTarget({
        agent: targetAgent,
        selectedProject: selectedProjectObj,
        workDir,
        chatExecMode,
        worktreeAction,
        selectedExistingWorktreePath,
        repoWorktreesData,
        blockedReason: newChatTargetBlockedReason,
      }),
    [
      targetAgent,
      selectedProjectObj,
      workDir,
      chatExecMode,
      worktreeAction,
      selectedExistingWorktreePath,
      repoWorktreesData,
      newChatTargetBlockedReason,
    ]
  );

  const activeManagedShellTarget = useMemo<ChatShellTarget | null>(
    () =>
      resolveManagedSessionShellTarget({
        session: activeManagedSession,
        workspace: activeWorkspace,
        agent: activeManagedAgent,
        projects,
        projectMap,
        blockedReason: existingSessionBlockedReason,
      }),
    [activeManagedSession, activeWorkspace, activeManagedAgent, projects, projectMap, existingSessionBlockedReason]
  );

  const activeLocalShellTarget = useMemo<ChatShellTarget | null>(
    () =>
      selection?.source === 'local'
        ? resolveLocalSessionShellTarget({
            agentId: selection.agentId,
            localDetail,
            linkedSession: activeLocalLinkedSession,
            linkedWorkspace: activeLocalLinkedWorkspace,
            agent: agentMap.get(selection.agentId) || null,
            projects,
            projectMap,
          })
        : null,
    [selection, localDetail, activeLocalLinkedSession, activeLocalLinkedWorkspace, agentMap, projects, projectMap]
  );

  const currentChatShellTarget: ChatShellTarget | null =
    selection?.source === 'managed'
      ? activeManagedShellTarget
      : selection?.source === 'local'
        ? activeLocalShellTarget
        : newChatShellTarget;

  const handleInsertFileMention = useCallback((relPath: string) => {
    const clean = relPath.trim();
    if (!clean) return;
    const mention = `@${clean} `;
    setPrompt((prev) => {
      if (!prev) return mention;
      return prev.endsWith(' ') || prev.endsWith('\n') ? `${prev}${mention}` : `${prev} ${mention}`;
    });
    window.requestAnimationFrame(() => {
      textareaRef.current?.focus();
    });
  }, []);

  const hasLiveShellForTarget = useCallback(
    (target: ChatShellTarget | null) => {
      if (!target) return false;
      const key = buildChatShellTargetKey(target);
      return chatShellTabs.some((t) => t.targetKey === key && t.status !== 'closed' && t.status !== 'error');
    },
    [chatShellTabs]
  );

  const openChatShell = useCallback(
    (target: ChatShellTarget | null, opts?: { forceNew?: boolean; toggleIfActive?: boolean }) => {
      if (!target || !target.agentOnline) return;
      if (selection?.source === 'managed' && managedSubView !== 'chat') {
        setManagedSubView('chat');
      }
      const targetKey = buildChatShellTargetKey(target);
      if (!opts?.forceNew) {
        const existing = chatShellTabsRef.current.find(
          (t) => t.targetKey === targetKey && t.status !== 'closed' && t.status !== 'error'
        );
        if (existing) {
          if (opts?.toggleIfActive && chatShellOpen && activeChatShellTabId === existing.id) {
            setChatShellOpen(false);
            return;
          }
          setActiveChatShellTabId(existing.id);
          setChatShellOpen(true);
          return;
        }
      }
      const nextTab: ChatShellTab = {
        id: `chat-sh-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 7)}`,
        targetKey,
        kind: target.kind,
        agentId: target.agentId,
        workspaceId: target.workspaceId,
        workDir: target.workDir,
        label: target.label,
        subtitle: target.subtitle,
        isWorktree: target.isWorktree,
        status: 'connecting',
      };
      setChatShellTabs((prev) => [...prev, nextTab]);
      setActiveChatShellTabId(nextTab.id);
      setChatShellOpen(true);
    },
    [chatShellOpen, activeChatShellTabId, selection?.source, managedSubView]
  );

  const handleCloseChatShellTab = useCallback(
    (tabId: string) => {
      const closing = chatShellTabsRef.current.find((t) => t.id === tabId);
      if (closing?.terminalId) {
        void apiFetch(`/api/v1/terminals/${encodeURIComponent(closing.terminalId)}`, {
          method: 'DELETE',
        }).catch(() => {
          // ignore if already exited
        });
      }
      setChatShellTabs((prev) => {
        const idx = prev.findIndex((t) => t.id === tabId);
        const next = prev.filter((t) => t.id !== tabId);
        if (next.length === 0) {
          setActiveChatShellTabId('');
          setChatShellOpen(false);
        } else if (activeChatShellTabId === tabId) {
          const fallback = next[Math.min(idx, next.length - 1)];
          setActiveChatShellTabId(fallback?.id || '');
        }
        return next;
      });
    },
    [activeChatShellTabId]
  );

  const handleChatShellStatusChange = useCallback((tabId: string, status: TerminalStatus) => {
    setChatShellTabs((prev) => prev.map((t) => (t.id === tabId ? { ...t, status } : t)));
  }, []);

  const handleChatShellTerminalIdChange = useCallback((tabId: string, terminalId: string) => {
    setChatShellTabs((prev) =>
      prev.map((t) => (t.id === tabId ? { ...t, terminalId: terminalId || undefined } : t))
    );
  }, []);

  const handlePopOutChatShellTab = useCallback(
    (tab: ChatShellTab) => {
      // Remove from inline drawer WITHOUT calling DELETE so the persistent PTY stays alive for ShellPage reattach
      setChatShellTabs((prev) => {
        const idx = prev.findIndex((t) => t.id === tab.id);
        const next = prev.filter((t) => t.id !== tab.id);
        if (next.length === 0) {
          setActiveChatShellTabId('');
          setChatShellOpen(false);
        } else if (activeChatShellTabId === tab.id) {
          const fallback = next[Math.min(idx, next.length - 1)];
          setActiveChatShellTabId(fallback?.id || '');
        }
        return next;
      });
      onOpenShellTab?.({
        kind: tab.kind,
        agentId: tab.agentId,
        workspaceId: tab.workspaceId,
        workDir: tab.workDir || undefined,
        label: tab.label,
        terminalId: tab.terminalId,
      });
    },
    [activeChatShellTabId, onOpenShellTab]
  );

  const isUnifiedItemSelected = useCallback(
    (item: UnifiedItem) =>
      (selection?.source === 'managed' &&
        (item.managed?.id === selection.id ||
          (Boolean(item.local?.external_session_id) &&
            activeManagedSession?.agent_id === item.local?.agent_id &&
            activeManagedSession?.external_session_id === item.local?.external_session_id))) ||
      (selection?.source === 'local' &&
        item.local?.agent_id === selection.agentId &&
        item.local?.id === selection.id),
    [selection, activeManagedSession]
  );

  const toggleProjectCollapsed = useCallback((projectKey: string) => {
    setCollapsedProjects((prev) => ({ ...prev, [projectKey]: !prev[projectKey] }));
  }, []);

  const toggleProjectExpanded = useCallback((projectKey: string) => {
    setExpandedProjects((prev) => ({ ...prev, [projectKey]: !prev[projectKey] }));
  }, []);

  const renderConversationItem = (
    item: UnifiedItem,
    opts?: { group?: ProjectConversationGroup<UnifiedItem> }
  ) => {
    const isSelected = isUnifiedItemSelected(item);
    const isAutomated = item.origin === 'automated';
    const autoMeta = isAutomated ? getAutomatedOriginMeta(item.managed) : null;
    const itemRunning = item.status === 'running' || item.status === 'waiting_permission';
    const itemUnread = !isAutomated && item.unread && !isSelected && !itemRunning;
    const itemQueueKey = buildQueueTargetKey(item.selection);
    const itemQueuedCount =
      (queueCountByTargetKey.get(itemQueueKey) || 0) +
      (item.managed && item.selection.source !== 'managed'
        ? queueCountByTargetKey.get(`managed:${item.managed.id}`) || 0
        : 0);
    const inGroup = Boolean(opts?.group);
    const subPath = inGroup ? relativeSubPath(item.workDir, opts?.group?.path) : '';
    const showSubtitleText = inGroup
      ? subPath || (opts?.group?.isUnassigned ? item.subtitle : '')
      : item.subtitle;
    const hasMetaRow = Boolean(showSubtitleText) || Boolean(item.messageCount && item.messageCount > 0);
    const AutoKindIcon =
      item.automatedKind === 'schedule'
        ? CalendarClock
        : item.automatedKind === 'hook'
          ? Zap
          : Bot;
    const autoBadgeClass =
      item.automatedKind === 'autopilot'
        ? 'bg-violet-500/15 text-violet-300 border-violet-500/35'
        : 'bg-amber-500/15 text-amber-300 border-amber-500/35';

    return (
      <button
        key={item.key}
        type="button"
        data-origin={item.origin}
        data-automated-kind={item.automatedKind || undefined}
        data-unread={itemUnread ? 'true' : undefined}
        onClick={() => {
          onSelect(item.selection);
          if (!sidebarDocked) {
            onSidebarOpenChange(false);
          }
        }}
        className={`w-full text-left px-2.5 ${inGroup ? 'py-2 rounded-lg' : 'py-2.5 rounded-xl'} border transition group ${
          isSelected
            ? isAutomated
              ? 'bg-amber-500/15 border-amber-400/55 text-white'
              : 'bg-indigo-600/20 border-indigo-500/50 text-white'
            : itemUnread
              ? 'bg-sky-500/[0.06] border-sky-500/25 hover:bg-slate-900/85 hover:border-sky-500/40 text-slate-100'
              : isAutomated
                ? 'bg-amber-500/[0.04] border-amber-500/25 border-dashed hover:bg-amber-500/[0.09] hover:border-amber-400/45 text-slate-200'
                : 'bg-transparent border-transparent hover:bg-slate-900/80 hover:border-slate-800/80 text-slate-300'
        }`}
      >
        <div className="flex items-start justify-between gap-2">
          <div className="flex items-center gap-1.5 min-w-0">
            {item.status && (itemRunning || item.status === 'failed') ? (
              <StatusIcon status={item.status} />
            ) : isAutomated ? (
              <AutoKindIcon
                className={`w-3.5 h-3.5 shrink-0 ${
                  item.automatedKind === 'autopilot' ? 'text-violet-400' : 'text-amber-400'
                }`}
              />
            ) : (
              <MessageSquare
                className={`w-3.5 h-3.5 shrink-0 ${itemUnread ? 'text-sky-400' : 'text-slate-400'}`}
              />
            )}
            <span
              className={`text-xs truncate leading-snug ${
                itemUnread ? 'font-semibold text-white' : 'font-medium'
              }`}
            >
              {item.title}
            </span>
          </div>
          <div className="flex items-center gap-1.5 shrink-0">
            {itemUnread && (
              <span
                data-testid="conversation-unread-dot"
                className="w-2 h-2 rounded-full bg-sky-400 shadow-[0_0_8px_rgba(56,189,248,0.65)] shrink-0"
                title={item.status === 'failed' ? '処理終了（未読・失敗）' : '処理完了（未読）'}
                aria-label="未読"
              />
            )}
            <span className="text-[10px] text-slate-500">{relativeTime(item.updatedAt)}</span>
          </div>
        </div>

        <div className="mt-1.5 h-5 flex items-center gap-1.5 whitespace-nowrap overflow-hidden">
          {isAutomated ? (
            <span
              data-testid="conversation-origin-badge"
              title={autoMeta?.description || '自動実行セッション'}
              className={`shrink-0 inline-flex items-center gap-0.5 text-[10px] leading-4 px-1.5 rounded border font-medium ${autoBadgeClass}`}
            >
              <AutoKindIcon className="w-2.5 h-2.5 shrink-0" />
              <span>{autoMeta?.badgeLabel || '自動実行'}</span>
            </span>
          ) : (
            <span
              data-testid="conversation-origin-badge"
              title="ユーザーが実行した会話"
              className="shrink-0 inline-flex items-center gap-0.5 text-[10px] leading-4 px-1.5 rounded border bg-slate-800/80 text-slate-300 border-slate-700/70"
            >
              <User className="w-2.5 h-2.5 shrink-0 text-sky-400/90" />
              <span>ユーザー</span>
            </span>
          )}
          <span
            className={`shrink-0 text-[10px] leading-4 px-1.5 rounded border font-mono ${
              PROVIDER_BADGE[item.provider] || PROVIDER_BADGE.shell
            }`}
          >
            {item.provider}
          </span>
          {item.agentName && (
            <span title={item.agentName} className="min-w-0 text-[10px] leading-4 px-1.5 rounded bg-slate-800/90 text-slate-300 border border-slate-700/70 truncate max-w-[120px]">
              {item.agentName}
            </span>
          )}
          {item.branch && (
            <span title={item.branch} className="text-[10px] leading-4 text-indigo-300/80 font-mono min-w-0 max-w-[140px] inline-flex items-center gap-0.5">
              <GitBranch className="w-2.5 h-2.5 shrink-0" />
              <span className="truncate">{item.branch}</span>
            </span>
          )}
          {itemRunning && <StatusBadge status={item.status} />}
          {itemQueuedCount > 0 && (
            <span className="shrink-0 whitespace-nowrap inline-flex items-center gap-0.5 text-[10px] leading-4 px-1.5 rounded border bg-amber-500/20 border-amber-400/40 text-amber-200">
              <ListOrdered className="w-2.5 h-2.5" />
              {itemQueuedCount}
            </span>
          )}
        </div>

        {hasMetaRow && (
          <div className="mt-1 text-[10px] text-slate-500 truncate flex items-center justify-between gap-2">
            <span className="truncate">{showSubtitleText}</span>
            {item.messageCount && item.messageCount > 0 ? (
              <span className="shrink-0">{item.messageCount} msgs</span>
            ) : null}
          </div>
        )}
      </button>
    );
  };

  return (
    <div
      className={`relative flex ${isDesktopRightShell ? 'flex-row' : 'flex-col'} flex-1 min-h-0 h-full w-full overflow-hidden bg-slate-950`}
    >
      {/* BACKDROP FOR SLIDE-OVER HISTORY DRAWER (narrow/portrait viewports only) */}
      {!sidebarDocked && sidebarOpen && (
        <div
          data-testid="chat-history-backdrop"
          onClick={() => onSidebarOpenChange(false)}
          className="fixed inset-0 z-40 bg-black/60 backdrop-blur-[2px] transition-opacity"
          aria-hidden="true"
        />
      )}

      {/* CONVERSATION HISTORY SIDEBAR (docked on wide landscape viewports, slide-over drawer otherwise) */}
      {(!sidebarDocked || sidebarOpen) && (
      <aside
        data-testid="chat-history-sidebar"
        data-layout={sidebarDocked ? 'docked' : 'drawer'}
        aria-label="会話履歴"
        aria-hidden={!sidebarDocked && !sidebarOpen ? true : undefined}
        className={
          sidebarDocked
            ? 'relative z-20 w-72 xl:w-80 shrink-0 h-full bg-slate-950 border-r border-slate-800 flex flex-col min-h-0'
            : `fixed inset-y-0 left-0 z-50 w-[86vw] max-w-80 bg-slate-950 border-r border-slate-800 shadow-2xl flex flex-col transform transition-transform duration-200 ease-out ${
                sidebarOpen ? 'translate-x-0' : '-translate-x-full pointer-events-none'
              }`
        }
      >
        <div className="p-3 space-y-2.5 border-b border-slate-800/80">
          <div className="flex items-center justify-between gap-2">
            <span className="text-xs font-semibold uppercase tracking-wider text-slate-400 px-1">
              会話履歴
            </span>
            <div className="flex items-center gap-1">
              {unreadConversationCount > 0 && onMarkAllRead && (
                <button
                  type="button"
                  onClick={onMarkAllRead}
                  className="text-[11px] px-1.5 py-1 rounded-md text-sky-400 hover:text-sky-300 hover:bg-slate-900 transition"
                  title="未読マークをすべて既読にする"
                >
                  すべて既読
                </button>
              )}
              <button
                type="button"
                onClick={() => onSidebarOpenChange(false)}
                className="p-1.5 rounded-lg hover:bg-slate-900 text-slate-400 hover:text-slate-100"
                title={sidebarDocked ? '会話履歴を折りたたむ' : '閉じる'}
                aria-label={sidebarDocked ? '会話履歴を折りたたむ' : '閉じる'}
              >
                {sidebarDocked ? <PanelLeftClose className="w-4 h-4" /> : <X className="w-4 h-4" />}
              </button>
            </div>
          </div>

          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={() => {
                onSelect(null);
                setErrMsg('');
                if (!sidebarDocked) {
                  onSidebarOpenChange(false);
                }
              }}
              className="flex-1 inline-flex items-center justify-center gap-1.5 px-3 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium transition shadow-sm"
            >
              <Plus className="w-3.5 h-3.5" /> New Chat
            </button>
            <button
              type="button"
              onClick={() => {
                onRefreshAll();
                onRefreshLocal();
              }}
              className="p-2 rounded-lg bg-slate-900 hover:bg-slate-800 border border-slate-800 text-slate-400 hover:text-slate-100 transition"
              title="会話履歴とローカル履歴を更新"
            >
              <RefreshCw className={`w-3.5 h-3.5 ${localLoading ? 'animate-spin text-indigo-400' : ''}`} />
            </button>
          </div>

          {/* Search */}
          <div className="relative">
            <Search className="w-3.5 h-3.5 text-slate-500 absolute left-2.5 top-1/2 -translate-y-1/2 pointer-events-none" />
            <input
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="会話履歴を検索..."
              className="w-full bg-slate-900/90 border border-slate-800 rounded-lg pl-8 pr-7 py-1.5 text-xs text-slate-200 placeholder:text-slate-500 focus:outline-none focus:border-indigo-500/60"
            />
            {search && (
              <button
                type="button"
                onClick={() => setSearch('')}
                aria-label="会話履歴の検索をクリア"
                className="absolute right-2 top-1/2 -translate-y-1/2 text-slate-400 hover:text-white"
              >
                <X className="w-3.5 h-3.5" />
              </button>
            )}
          </div>

          {/* Project Filter for Conversation History */}
          {historyProjectOptions.length > 0 && (
            <SearchableProjectSelect
              variant="compact"
              allowEmpty
              emptyLabel="すべてのプロジェクト"
              ariaLabel="会話履歴のプロジェクト絞り込み"
              selectTestId="chat-history-project-filter"
              searchToggleTestId="chat-history-project-filter-search-toggle"
              searchInputTestId="chat-history-project-filter-search-input"
              popoverTestId="chat-history-project-filter-popover"
              optionTestIdPrefix="chat-history-project-filter-option"
              options={historyProjectOptions}
              value={historyProjectFilter}
              onChange={setHistoryProjectFilter}
              agents={agents}
              className="w-full"
            />
          )}

          {/* History View Mode Toggle: Chronological Latest vs Project-Grouped Latest */}
          <div
            role="tablist"
            aria-label="会話履歴の表示切替"
            className="grid grid-cols-2 gap-1 bg-slate-900/90 p-0.5 rounded-lg border border-slate-800 text-[11px]"
          >
            <button
              type="button"
              role="tab"
              aria-selected={historyViewMode === 'chronological'}
              onClick={() => handleHistoryViewModeChange('chronological')}
              title="すべての会話を最新の更新順に表示"
              className={`inline-flex items-center justify-center gap-1 py-1 px-1.5 rounded-md truncate transition ${
                historyViewMode === 'chronological'
                  ? 'bg-indigo-600/90 text-white font-medium shadow-sm'
                  : 'text-slate-400 hover:text-slate-200'
              }`}
            >
              <Clock className="w-3 h-3 shrink-0" />
              <span className="truncate">時系列</span>
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={historyViewMode === 'project'}
              onClick={() => handleHistoryViewModeChange('project')}
              title="プロジェクト単位で最新の更新順に表示"
              className={`inline-flex items-center justify-center gap-1 py-1 px-1.5 rounded-md truncate transition ${
                historyViewMode === 'project'
                  ? 'bg-indigo-600/90 text-white font-medium shadow-sm'
                  : 'text-slate-400 hover:text-slate-200'
              }`}
            >
              <FolderGit2 className="w-3 h-3 shrink-0" />
              <span className="truncate">プロジェクト別</span>
            </button>
          </div>

          {/* Execution Origin Filter: User (default) vs Automated vs All */}
          <div
            role="group"
            aria-label="実行元の絞り込み"
            data-testid="chat-origin-filter"
            className="grid grid-cols-3 gap-1 bg-slate-900/75 p-0.5 rounded-lg border border-slate-800/90 text-[11px]"
          >
            <button
              type="button"
              data-testid="chat-origin-filter-user"
              aria-pressed={originFilter === 'user'}
              onClick={() => setOriginFilter('user')}
              title="ユーザーが実行した会話のみ表示（デフォルト）"
              className={`inline-flex items-center justify-center gap-1 py-1 px-1 rounded-md truncate transition ${
                originFilter === 'user'
                  ? 'bg-sky-500/20 text-sky-200 border border-sky-500/40 font-medium'
                  : 'text-slate-400 hover:text-slate-200 border border-transparent'
              }`}
            >
              <User className="w-3 h-3 shrink-0" />
              <span className="truncate">ユーザー ({userConversationCount})</span>
            </button>
            <button
              type="button"
              data-testid="chat-origin-filter-automated"
              aria-pressed={originFilter === 'automated'}
              onClick={() => setOriginFilter('automated')}
              title="定期実行・自律実行・Hook などの自動実行ログを表示（通常はカンバン側で管理）"
              className={`inline-flex items-center justify-center gap-1 py-1 px-1 rounded-md truncate transition ${
                originFilter === 'automated'
                  ? 'bg-amber-500/20 text-amber-200 border border-amber-500/40 font-medium'
                  : 'text-slate-400 hover:text-slate-200 border border-transparent'
              }`}
            >
              <Bot className="w-3 h-3 shrink-0" />
              <span className="truncate">自動実行 ({automatedConversationCount})</span>
            </button>
            <button
              type="button"
              data-testid="chat-origin-filter-all"
              aria-pressed={originFilter === 'all'}
              onClick={() => setOriginFilter('all')}
              title="ユーザー実行と自動実行を両方表示"
              className={`inline-flex items-center justify-center gap-1 py-1 px-1 rounded-md truncate transition ${
                originFilter === 'all'
                  ? 'bg-slate-800 text-slate-100 border border-slate-700 font-medium'
                  : 'text-slate-400 hover:text-slate-200 border border-transparent'
              }`}
            >
              <span className="truncate">すべて ({allOriginConversationCount})</span>
            </button>
          </div>

          {/* Unified Status Filter Pills */}
          <div className="grid grid-cols-3 gap-1 bg-slate-900/60 p-0.5 rounded-lg border border-slate-800/80 text-[11px]">
            {(
              [
                ['all', `All (${totalConversations})`],
                ['unread', `未読 (${unreadConversationCount})`],
                ['active', `実行中 (${activeConversationCount})`],
              ] as const
            ).map(([id, label]) => (
              <button
                key={id}
                type="button"
                onClick={() => setStatusFilter(id)}
                className={`inline-flex items-center justify-center gap-1 py-1 px-1.5 rounded-md truncate transition ${
                  statusFilter === id
                    ? 'bg-slate-800 text-slate-100 font-medium'
                    : 'text-slate-400 hover:text-slate-200'
                }`}
              >
                {id === 'unread' && unreadConversationCount > 0 && (
                  <span className="w-1.5 h-1.5 rounded-full bg-sky-400 shrink-0" />
                )}
                <span className="truncate">{label}</span>
              </button>
            ))}
          </div>
        </div>

        {/* Conversation List */}
        <div className={`flex-1 overflow-y-auto p-2 ${historyViewMode === 'project' ? 'space-y-2' : 'space-y-1'}`}>
          {historyViewMode === 'chronological'
            ? unifiedList.map((item) => renderConversationItem(item))
            : projectGroups.map((group) => {
                const isSearching = search.trim().length > 0;
                const isCollapsed = !isSearching && Boolean(collapsedProjects[group.key]);
                const selectedIdx = group.items.findIndex((it) => isUnifiedItemSelected(it));
                const showAll =
                  isSearching ||
                  Boolean(expandedProjects[group.key]) ||
                  selectedIdx >= DEFAULT_PROJECT_PREVIEW_LIMIT;
                const visibleItems = showAll
                  ? group.items
                  : group.items.slice(0, DEFAULT_PROJECT_PREVIEW_LIMIT);
                const hiddenCount = group.items.length - visibleItems.length;
                const disambiguator =
                  group.duplicateName && group.path
                    ? shortDirPath(group.path)
                    : group.duplicateName && group.agentNames.length === 1
                      ? group.agentNames[0]
                      : '';

                return (
                  <div
                    key={group.key}
                    className="rounded-xl border border-slate-800/75 bg-slate-900/35 overflow-hidden"
                  >
                    <button
                      type="button"
                      onClick={() => toggleProjectCollapsed(group.key)}
                      title={group.path || group.name}
                      className="w-full flex items-center justify-between gap-2 px-2.5 py-2 bg-slate-900/70 hover:bg-slate-900 text-left transition"
                    >
                      <div className="flex items-center gap-1.5 min-w-0">
                        {isCollapsed ? (
                          <ChevronRight className="w-3.5 h-3.5 text-slate-500 shrink-0" />
                        ) : (
                          <ChevronDown className="w-3.5 h-3.5 text-slate-500 shrink-0" />
                        )}
                        {group.isUnassigned ? (
                          <Folder className="w-3.5 h-3.5 text-slate-500 shrink-0" />
                        ) : (
                          <FolderGit2
                            className={`w-3.5 h-3.5 shrink-0 ${
                              group.isRegistered ? 'text-indigo-400' : 'text-sky-400/80'
                            }`}
                          />
                        )}
                        <div className="min-w-0">
                          <div className="flex items-center gap-1.5 min-w-0">
                            <span className="text-xs font-semibold text-slate-100 truncate">
                              {group.name}
                            </span>
                            {group.activeCount > 0 && (
                              <span
                                className="w-1.5 h-1.5 rounded-full bg-indigo-400 animate-pulse shrink-0"
                                title={`実行中: ${group.activeCount}件`}
                              />
                            )}
                            {group.unreadCount > 0 && (
                              <span
                                data-testid="project-unread-dot"
                                className="w-2 h-2 rounded-full bg-sky-400 shadow-[0_0_6px_rgba(56,189,248,0.65)] shrink-0"
                                title={`未読: ${group.unreadCount}件`}
                                aria-label={`未読 ${group.unreadCount} 件`}
                              />
                            )}
                          </div>
                          {disambiguator && (
                            <div className="text-[10px] font-mono text-slate-500 truncate">
                              {disambiguator}
                            </div>
                          )}
                        </div>
                      </div>
                      <div className="flex items-center gap-1.5 shrink-0">
                        <span className="text-[10px] px-1.5 py-0.2 rounded-full bg-slate-800/90 text-slate-400">
                          {group.items.length}
                        </span>
                        <span className="text-[10px] text-slate-500">
                          {relativeTime(group.latestUpdatedAt)}
                        </span>
                      </div>
                    </button>

                    {!isCollapsed && (
                      <div className="p-1 space-y-0.5 border-t border-slate-800/60">
                        {visibleItems.map((item) => renderConversationItem(item, { group }))}

                        {!isSearching && group.items.length > DEFAULT_PROJECT_PREVIEW_LIMIT && (
                          <button
                            type="button"
                            onClick={() => toggleProjectExpanded(group.key)}
                            className="w-full py-1.5 px-2 rounded-lg text-[11px] text-slate-400 hover:text-indigo-300 hover:bg-slate-900/70 transition text-center"
                          >
                            {hiddenCount > 0
                              ? `他 ${hiddenCount} 件を表示`
                              : `最新 ${DEFAULT_PROJECT_PREVIEW_LIMIT} 件のみ表示`}
                          </button>
                        )}
                      </div>
                    )}
                  </div>
                );
              })}

          {unifiedList.length === 0 && (
            <div className="px-3 py-10 text-center space-y-2">
              <MessageSquare className="w-7 h-7 text-slate-700 mx-auto" />
              <div className="text-xs text-slate-400">
                {statusFilter === 'active'
                  ? '実行中の会話はありません'
                  : statusFilter === 'unread'
                    ? '未読の会話はありません'
                    : originFilter === 'automated'
                      ? '自動実行の会話はありません'
                      : originFilter === 'user' && automatedConversationCount > 0 && !search.trim()
                        ? 'ユーザー実行の会話はありません'
                        : onlineAgents.length === 0
                          ? 'オンラインのエージェントがありません'
                          : localLoading
                            ? '会話履歴を取得中...'
                            : '会話履歴がありません'}
              </div>
              {originFilter === 'user' && statusFilter === 'all' && !search.trim() && automatedConversationCount > 0 && (
                <button
                  type="button"
                  onClick={() => setOriginFilter('automated')}
                  className="text-[11px] text-amber-300 hover:text-amber-200 underline"
                >
                  自動実行のログ ({automatedConversationCount} 件) を表示
                </button>
              )}
              {statusFilter === 'all' && onlineAgents.length === 0 && (
                <button
                  type="button"
                  onClick={() => {
                    if (!sidebarDocked) {
                      onSidebarOpenChange(false);
                    }
                    onNavigateAgents();
                  }}
                  className="text-[11px] text-indigo-400 hover:text-indigo-300 underline"
                >
                  Agents タブからローカルマシンを接続する
                </button>
              )}
            </div>
          )}

          {localErrors.length > 0 && (
            <div className="mt-2 p-2 rounded-lg bg-amber-500/10 border border-amber-500/30 text-[10px] text-amber-200 space-y-0.5">
              <div className="font-semibold flex items-center gap-1">
                <AlertCircle className="w-3 h-3" /> Local history sync note
              </div>
              {localErrors.map((e, idx) => (
                <div key={idx} className="truncate opacity-85" title={e}>
                  {e}
                </div>
              ))}
            </div>
          )}
        </div>

        {/* Sidebar Footer: Agent Status */}
        <div className="px-3 py-2 border-t border-slate-800/80 flex items-center justify-between text-[11px] text-slate-400">
          <button
            type="button"
            onClick={() => {
              if (!sidebarDocked) {
                onSidebarOpenChange(false);
              }
              onNavigateAgents();
            }}
            className="inline-flex items-center gap-1.5 hover:text-slate-200 transition"
          >
            <span
              className={`w-2 h-2 rounded-full ${
                onlineAgents.length > 0 ? 'bg-emerald-400' : 'bg-slate-600'
              }`}
            />
            <span>
              {onlineAgents.length} online agent{onlineAgents.length === 1 ? '' : 's'}
            </span>
          </button>
          <span className="text-[10px] text-slate-500">AGY · Claude · Codex</span>
        </div>
      </aside>
      )}

      {/* MAIN CHAT CANVAS */}
      <section data-testid="chat-main-canvas" className="flex-1 flex flex-col min-w-0 min-h-0 bg-slate-950">
        {/* CASE 1: NEW CHAT (Scrollable target/provider area + always-visible bottom composer!) */}
        {!selection && (
          <div
            ref={newChatScrollRef}
            onScroll={handleNewChatScroll}
            className="flex-1 min-h-0 overflow-y-auto px-3 sm:px-6 py-4 sm:py-8"
          >
            <div className="max-w-2xl mx-auto space-y-4 sm:space-y-5">
              <div className="text-center space-y-2 pt-2">
                <div className="w-10 h-10 sm:w-11 sm:h-11 rounded-2xl bg-indigo-600/20 border border-indigo-500/40 flex items-center justify-center text-indigo-400 mx-auto">
                  <Sparkles className="w-5 h-5" />
                </div>
                <h1 className="text-lg sm:text-xl font-semibold text-white tracking-tight">
                  Vibe Planet Agent Chat
                </h1>
                <p className="text-xs text-slate-400 max-w-md mx-auto leading-relaxed">
                  接続中のリモートエージェント（AGY / Claude Code / Codex / Shell 等）へそのままプロンプトを送信できます。
                  {sidebarDocked && sidebarOpen
                    ? '左の会話履歴からローカル CLI の会話も継続できます。'
                    : '上部の「履歴」からローカル CLI の会話も継続できます。'}
                </p>
              </div>

              {onlineAgents.length === 0 && (
                <div className="p-3 rounded-xl bg-amber-500/10 border border-amber-500/30 text-amber-200 text-xs flex flex-col sm:flex-row sm:items-center justify-between gap-2.5">
                  <div className="flex items-start sm:items-center gap-2">
                    <Cpu className="w-4 h-4 shrink-0 text-amber-400 mt-0.5 sm:mt-0" />
                    <span>現在オンラインのエージェントがありません。Agents タブから接続してください。</span>
                  </div>
                  <button
                    type="button"
                    onClick={onNavigateAgents}
                    className="px-2.5 py-1.5 rounded-md bg-amber-500/20 hover:bg-amber-500/30 text-amber-100 font-medium shrink-0 self-end sm:self-auto"
                  >
                    Connect Agent
                  </button>
                </div>
              )}

              {/* Target & Provider Selector Card */}
              <div className="rounded-2xl bg-slate-900/70 border border-slate-800/90 p-3.5 space-y-3">
                <div className="grid grid-cols-1 sm:flex sm:flex-wrap sm:items-center gap-2 text-xs">
                  <select
                    aria-label="Agent"
                    value={selectedAgentId}
                    onChange={(e) => {
                      const nextAgentId = e.target.value;
                      setSelectedAgentId(nextAgentId);
                      if (selectedProjectId) {
                        const proj = projectMap.get(selectedProjectId);
                        if (nextAgentId && proj && !isProjectCompatibleWithAgent(proj, nextAgentId)) {
                          setSelectedProjectId('');
                          setWorkDir('');
                        }
                      } else if (nextAgentId !== selectedAgentId) {
                        setWorkDir('');
                      }
                      if (selectedKanbanWorkspaceId && nextAgentId) {
                        const kw = kanbanWorkspaces.find((w) => w.id === selectedKanbanWorkspaceId);
                        if (
                          kw &&
                          !isKanbanWorkspaceCompatibleWithAgent(
                            resolveWorkspaceProjects(kw, projects, agents),
                            nextAgentId
                          )
                        ) {
                          setSelectedKanbanWorkspaceId('');
                        }
                      }
                    }}
                    className="w-full sm:w-auto bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs text-slate-200"
                  >
                    <option value="">
                      Agent: Auto{targetAgent ? ` (${targetAgent.name})` : onlineAgents[0] ? ` (${onlineAgents[0].name})` : ''}
                    </option>
                    {agents
                      .filter((a) => a.status !== 'revoked')
                      .map((a) => (
                        <option key={a.id} value={a.id}>
                          {a.name} ({a.status})
                        </option>
                      ))}
                  </select>

                  {(projects.length > 0 || kanbanWorkspaces.length > 0) && (
                    <SearchableProjectSelect
                      variant="compact"
                      allowEmpty
                      emptyLabel="Project / Workspace: (none)"
                      ariaLabel="Project"
                      searchToggleTestId="chat-project-search-toggle"
                      searchInputTestId="chat-project-search-input"
                      popoverTestId="chat-project-search-popover"
                      optionTestIdPrefix="chat-project-option"
                      options={newChatProjectOptions}
                      value={selectedKanbanWorkspaceId ? `ws:${selectedKanbanWorkspaceId}` : selectedProjectId}
                      onChange={(val) => {
                        if (val.startsWith('ws:')) {
                          const wsId = val.slice(3);
                          setSelectedKanbanWorkspaceId(wsId);
                          setSelectedProjectId('');
                          setWorkspacePanelDesktopOpen(true);
                          return;
                        }
                        const prevProject = selectedProjectId ? projectMap.get(selectedProjectId) : null;
                        setSelectedKanbanWorkspaceId('');
                        setSelectedProjectId(val);
                        if (!val) {
                          if (prevProject?.repo_path && workDir.trim() === prevProject.repo_path.trim()) {
                            setWorkDir('');
                          }
                          return;
                        }
                        const proj = projects.find((p) => p.id === val);
                        if (proj) {
                          if (proj.repo_path) {
                            setWorkDir(proj.repo_path);
                          } else if (prevProject?.repo_path && workDir.trim() === prevProject.repo_path.trim()) {
                            setWorkDir('');
                          }
                          if (proj.default_provider) {
                            setProvider(proj.default_provider);
                            setProviderTouched(true);
                            setModel('');
                            setReasoningEffort('');
                          }
                        }
                      }}
                      agents={selectedAgentId ? agents.filter((a) => a.id === selectedAgentId) : agents}
                      className="w-full sm:w-auto"
                    />
                  )}

                  {!activeKanbanWorkspace && (
                    <WorkDirAutocomplete
                      value={workDir}
                      onChange={setWorkDir}
                      agent={targetAgent}
                      recentDirs={recentWorkDirs}
                      placeholder={
                        targetAgent?.allowed_roots?.[0]
                          ? `Dir: ${targetAgent.allowed_roots[0]} (optional)`
                          : 'Working directory (optional)'
                      }
                      className="w-full sm:flex-1 sm:min-w-[200px]"
                    />
                  )}

                  <button
                    type="button"
                    data-testid="chat-new-workspace-btn"
                    onClick={() => {
                      setEditingKanbanWorkspace(null);
                      setShowWorkspaceModal(true);
                    }}
                    className="w-full sm:w-auto inline-flex items-center justify-center gap-1 px-2.5 py-1.5 rounded-lg bg-indigo-600/15 hover:bg-indigo-600/25 border border-indigo-500/40 text-indigo-200 hover:text-white transition shrink-0"
                    title="自律運用 Workspace を新規作成"
                  >
                    <Sparkles className="w-3.5 h-3.5 text-indigo-300" />
                    <span>+ Workspace</span>
                  </button>

                  {activeKanbanWorkspace && (
                    <button
                      type="button"
                      data-testid="workspace-panel-toggle-btn"
                      onClick={() => {
                        if (isDesktopWorkspacePanel) {
                          setWorkspacePanelDesktopOpen((v) => !v);
                        } else {
                          setWorkspacePanelMobileOpen((v) => !v);
                        }
                      }}
                      className={`w-full sm:w-auto inline-flex items-center justify-center gap-1.5 px-2.5 py-1.5 rounded-lg border text-xs transition shrink-0 ${
                        isWorkspacePanelOpen
                          ? 'bg-indigo-600/20 border-indigo-500/50 text-indigo-100'
                          : 'bg-slate-950 hover:bg-slate-800 border-slate-700 text-slate-300 hover:text-white'
                      }`}
                      title="Workspace 自動化・カンバンパネルを開閉"
                    >
                      <Zap className="w-3.5 h-3.5 text-amber-400 shrink-0" />
                      <span>自動化</span>
                      <span className="font-mono text-[10px] px-1 rounded bg-slate-800 text-slate-200">
                        {activeWorkspaceAutomationCount}
                      </span>
                    </button>
                  )}

                  {!activeKanbanWorkspace && (
                    <>
                      <button
                        type="button"
                        onClick={() => setShowNewProject(true)}
                        className="w-full sm:w-auto inline-flex items-center justify-center gap-1 px-2.5 py-1.5 rounded-lg bg-slate-950 hover:bg-slate-800 border border-slate-700 text-slate-300 hover:text-white transition shrink-0"
                        title="プロジェクトを追加"
                      >
                        <FolderPlus className="w-3.5 h-3.5 text-indigo-400" />
                        <span>Project</span>
                      </button>

                      <button
                        type="button"
                        onClick={() => setShowImportProjects(true)}
                        className="w-full sm:w-auto inline-flex items-center justify-center gap-1 px-2.5 py-1.5 rounded-lg bg-slate-950 hover:bg-slate-800 border border-slate-700 text-slate-300 hover:text-white transition shrink-0"
                        title="Antigravity / Codex / Claude Code のプロジェクトをインポート"
                      >
                        <Download className="w-3.5 h-3.5 text-emerald-400" />
                        <span>Import</span>
                      </button>
                    </>
                  )}
                </div>

                {newChatTargetBlockedReason && (
                  <div
                    data-testid="chat-target-unavailable-banner"
                    role="alert"
                    className="p-2.5 rounded-xl bg-rose-500/10 border border-rose-500/35 text-rose-200 text-xs flex flex-col sm:flex-row sm:items-center justify-between gap-2"
                  >
                    <div className="flex items-start gap-2 min-w-0">
                      <AlertCircle className="w-4 h-4 shrink-0 text-rose-400 mt-0.5" />
                      <span className="break-words leading-relaxed">{newChatTargetBlockedReason}</span>
                    </div>
                    {selectedProjectObj?.agent_id &&
                      selectedAgentId &&
                      selectedProjectObj.agent_id !== selectedAgentId &&
                      agentMap.has(selectedProjectObj.agent_id) && (
                        <button
                          type="button"
                          onClick={() => setSelectedAgentId(selectedProjectObj.agent_id || '')}
                          className="px-2.5 py-1 rounded-lg bg-rose-500/20 hover:bg-rose-500/30 border border-rose-400/40 text-rose-100 text-[11px] font-medium shrink-0 self-end sm:self-auto"
                        >
                          {agentMap.get(selectedProjectObj.agent_id)?.name || '割り当てマシン'} に切替
                        </button>
                      )}
                  </div>
                )}

                {activeKanbanWorkspace ? (
                  <div className="space-y-3 pt-2 border-t border-slate-800/80">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="min-w-0">
                        <div className="flex items-center gap-1.5 text-xs font-semibold text-white">
                          <Bot className="w-3.5 h-3.5 text-indigo-400 shrink-0" />
                          <span className="truncate">{activeKanbanWorkspace.name}</span>
                        </div>
                        <p className="text-[11px] text-slate-400 mt-0.5 leading-relaxed">
                          自動化したいことをそのまま打ち込むと、AI がスケジュールやカンバントリガーを自動で組んで実行します。
                        </p>
                      </div>
                      {activeKanbanWorkspace.chat_session_id && (
                        <button
                          type="button"
                          data-testid="workspace-return-to-chat-btn"
                          onClick={() => onSelect({ source: 'managed', id: activeKanbanWorkspace.chat_session_id! })}
                          className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg bg-indigo-600/20 hover:bg-indigo-600/35 border border-indigo-500/45 text-[11px] font-medium text-indigo-200 transition shrink-0"
                        >
                          <Bot className="w-3 h-3 text-indigo-300" />
                          <span>直前の Workspace チャットに戻る</span>
                        </button>
                      )}
                    </div>
                    <div className="grid grid-cols-1 gap-1.5">
                      {WORKSPACE_STARTER_PROMPTS.map((sp) => (
                        <button
                          key={sp}
                          type="button"
                          onClick={() => setPrompt(sp)}
                          className="p-2.5 rounded-xl bg-slate-950/70 hover:bg-slate-950 border border-slate-800 hover:border-indigo-500/50 text-xs text-slate-200 transition flex items-center justify-between gap-2 text-left"
                        >
                          <span>{sp}</span>
                          <Send className="w-3 h-3 text-slate-500 shrink-0" />
                        </button>
                      ))}
                    </div>
                  </div>
                ) : (
                  /* Execution Environment Toggle: Local vs Git Worktree */
                  <div className="space-y-2.5 pt-1 border-t border-slate-800/80">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div
                      role="group"
                      aria-label="Execution Mode"
                      className="inline-flex items-center gap-0.5 p-0.5 rounded-lg bg-slate-950 border border-slate-800 text-[11px]"
                    >
                      <button
                        type="button"
                        data-testid="chat-mode-local"
                        aria-pressed={chatExecMode === 'local'}
                        onClick={() => setChatExecMode('local')}
                        className={`inline-flex items-center gap-1 px-2.5 py-1 rounded-md font-medium transition ${
                          chatExecMode === 'local'
                            ? 'bg-slate-800 text-white'
                            : 'text-slate-400 hover:text-slate-200'
                        }`}
                      >
                        <Folder className="w-3 h-3" />
                        Local
                      </button>
                      <button
                        type="button"
                        data-testid="chat-mode-worktree"
                        aria-pressed={chatExecMode === 'worktree'}
                        onClick={() => setChatExecMode('worktree')}
                        className={`inline-flex items-center gap-1 px-2.5 py-1 rounded-md font-medium transition ${
                          chatExecMode === 'worktree'
                            ? 'bg-indigo-600 text-white'
                            : 'text-slate-400 hover:text-slate-200'
                        }`}
                      >
                        <GitBranch className="w-3 h-3" />
                        Git Worktree
                        {repoWorktreesData?.is_git_repo && repoWorktreesData.worktrees.length > 1 && (
                          <span className="px-1 rounded bg-indigo-500/30 text-[10px]">
                            {repoWorktreesData.worktrees.length}
                          </span>
                        )}
                      </button>
                    </div>

                    <div className="flex items-center gap-1.5 text-[11px]">
                      {repoWorktreesLoading && <Loader2 className="w-3 h-3 animate-spin text-indigo-400" />}
                      {newChatShellTarget && (
                        <button
                          type="button"
                          data-testid="newchat-open-files"
                          disabled={!newChatShellTarget.agentOnline}
                          onClick={() => setChatFilesOpen((v) => !v)}
                          className={`inline-flex items-center gap-1 px-2 py-1 rounded-md border transition disabled:opacity-40 ${
                            chatFilesOpen
                              ? 'bg-indigo-600/20 hover:bg-indigo-600/30 border-indigo-500/50 text-indigo-100'
                              : 'bg-slate-950 hover:bg-slate-800 border-slate-700 text-slate-300 hover:text-white'
                          }`}
                          title={
                            newChatShellTarget.agentOnline
                              ? `ファイル一覧を開く: ${newChatShellTarget.subtitle}`
                              : newChatShellTarget.disabledReason
                          }
                        >
                          <FileCode2 className="w-3 h-3 text-indigo-400" />
                          <span>ファイル</span>
                        </button>
                      )}
                      {newChatShellTarget && (
                        <button
                          type="button"
                          data-testid="newchat-open-shell"
                          disabled={!newChatShellTarget.agentOnline}
                          onClick={() => openChatShell(newChatShellTarget, { toggleIfActive: true })}
                          className={`inline-flex items-center gap-1 px-2 py-1 rounded-md border transition disabled:opacity-40 ${
                            hasLiveShellForTarget(newChatShellTarget)
                              ? 'bg-emerald-600/15 hover:bg-emerald-600/25 border-emerald-500/45 text-emerald-200'
                              : 'bg-slate-950 hover:bg-slate-800 border-slate-700 text-slate-300 hover:text-white'
                          }`}
                          title={
                            newChatShellTarget.agentOnline
                              ? `Shell を開く: ${newChatShellTarget.subtitle}`
                              : newChatShellTarget.disabledReason
                          }
                        >
                          {hasLiveShellForTarget(newChatShellTarget) && (
                            <span className="w-1.5 h-1.5 rounded-full bg-emerald-400 shrink-0" />
                          )}
                          <TerminalIcon className="w-3 h-3 text-indigo-400" />
                          <span>Shell</span>
                        </button>
                      )}
                      {targetAgent && !newChatTargetBlockedReason && effectiveNewChatRepoProbe && repoWorktreesData?.is_git_repo && (
                        <button
                          type="button"
                          data-testid="newchat-open-worktree-manager"
                          onClick={() =>
                            setWorktreeModal({
                              agentId: targetAgent.id,
                              workDir:
                                chatExecMode === 'worktree' &&
                                worktreeAction === 'existing' &&
                                selectedExistingWorktreePath
                                  ? selectedExistingWorktreePath
                                  : effectiveNewChatRepoProbe,
                              initialTab: 'manage',
                            })
                          }
                          className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-slate-950 hover:bg-slate-800 border border-slate-700 text-slate-300 hover:text-white transition"
                        >
                          <FolderGit2 className="w-3 h-3 text-indigo-400" />
                          管理・マージ・PR
                        </button>
                      )}
                      {onOpenWorktreeSettings && (
                        <button
                          type="button"
                          onClick={onOpenWorktreeSettings}
                          className="p-1 rounded-md bg-slate-950 hover:bg-slate-800 border border-slate-800 text-slate-400 hover:text-white transition"
                          title="Worktree 作成先・運用設定"
                        >
                          <Settings className="w-3.5 h-3.5" />
                        </button>
                      )}
                    </div>
                  </div>

                  {chatExecMode === 'worktree' && (
                    <div
                      data-testid="chat-worktree-panel"
                      className="rounded-xl bg-slate-950/70 border border-indigo-500/30 p-3 space-y-2.5 text-xs"
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="inline-flex items-center gap-1">
                          <button
                            type="button"
                            data-testid="chat-wt-action-create"
                            onClick={() => setWorktreeAction('create')}
                            className={`px-2.5 py-1 rounded-md text-[11px] font-medium border transition ${
                              worktreeAction === 'create'
                                ? 'bg-indigo-600/25 border-indigo-500 text-indigo-100'
                                : 'bg-slate-900 border-slate-800 text-slate-400 hover:text-slate-200'
                            }`}
                          >
                            + 新規 Worktree を作成
                          </button>
                          <button
                            type="button"
                            data-testid="chat-wt-action-existing"
                            onClick={() => setWorktreeAction('existing')}
                            className={`px-2.5 py-1 rounded-md text-[11px] font-medium border transition ${
                              worktreeAction === 'existing'
                                ? 'bg-indigo-600/25 border-indigo-500 text-indigo-100'
                                : 'bg-slate-900 border-slate-800 text-slate-400 hover:text-slate-200'
                            }`}
                          >
                            既存 Worktree を選択 ({repoWorktreesData?.worktrees?.length || 0})
                          </button>
                        </div>
                        {repoWorktreesData?.is_git_repo && (
                          <span className="text-[10px] text-slate-500 font-mono">
                            base: {repoWorktreesData.default_branch || 'main'} · mode:{' '}
                            {newWtLocationMode === 'agent_default'
                              ? repoWorktreesData.agent_worktree_mode || 'managed'
                              : newWtLocationMode}
                          </span>
                        )}
                      </div>

                      {worktreeAction === 'create' ? (
                        <div className="space-y-2">
                          <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
                            <div>
                              <label className="block text-[10px] text-slate-400 mb-1">
                                ブランチ名（空欄で自動生成）
                              </label>
                              <input
                                data-testid="chat-wt-branch-input"
                                value={newWtBranch}
                                onChange={(e) => setNewWtBranch(e.target.value)}
                                placeholder="vp/feat-name"
                                className="w-full bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs font-mono text-slate-100"
                              />
                            </div>
                            <div>
                              <label className="block text-[10px] text-slate-400 mb-1">ベースブランチ</label>
                              {repoWorktreesData?.branches?.length ? (
                                <select
                                  data-testid="chat-wt-base-select"
                                  aria-label="ベースブランチ"
                                  value={newWtBaseBranch || repoWorktreesData.default_branch || 'main'}
                                  onChange={(e) => setNewWtBaseBranch(e.target.value)}
                                  className="w-full bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs font-mono text-slate-200"
                                >
                                  {repoWorktreesData.branches.map((b) => (
                                    <option key={b} value={b}>
                                      {b}
                                    </option>
                                  ))}
                                </select>
                              ) : (
                                <input
                                  data-testid="chat-wt-base-input"
                                  value={newWtBaseBranch}
                                  onChange={(e) => setNewWtBaseBranch(e.target.value)}
                                  placeholder="main"
                                  className="w-full bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs font-mono text-slate-100"
                                />
                              )}
                            </div>
                            <div>
                              <label className="block text-[10px] text-slate-400 mb-1">作成先ポリシー</label>
                              <select
                                data-testid="chat-wt-location-select"
                                aria-label="Worktree 作成先ポリシー"
                                value={newWtLocationMode}
                                onChange={(e) => setNewWtLocationMode(e.target.value as WorktreeLocationMode)}
                                className="w-full bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs text-slate-200"
                              >
                                <option value="agent_default">設定/エージェント既定</option>
                                <option value="managed">管理ディレクトリ (~/.vibe-planet/worktrees)</option>
                                <option value="repo_dotdir">リポジトリ内 (.worktrees/)</option>
                                <option value="sibling">隣接 (&lt;repo&gt;-worktrees/)</option>
                                <option value="custom">カスタムディレクトリ</option>
                              </select>
                            </div>
                          </div>
                          {newWtLocationMode === 'custom' && (
                            <input
                              data-testid="chat-wt-custom-dir-input"
                              value={newWtCustomBaseDir}
                              onChange={(e) => setNewWtCustomBaseDir(e.target.value)}
                              placeholder="カスタムベースディレクトリ（例: /home/user/worktrees）"
                              className="w-full bg-slate-900 border border-slate-700 rounded-lg px-2.5 py-1.5 text-xs font-mono text-slate-100"
                            />
                          )}
                        </div>
                      ) : (
                        <div className="space-y-1.5 max-h-40 overflow-y-auto" data-testid="chat-existing-worktree-list">
                          {repoWorktreesData?.worktrees?.length ? (
                            repoWorktreesData.worktrees.map((wt) => {
                              const selected = selectedExistingWorktreePath === wt.path;
                              return (
                                <div
                                  key={wt.path}
                                  onClick={() => setSelectedExistingWorktreePath(wt.path)}
                                  data-testid={`chat-existing-wt-${wt.branch || 'detached'}`}
                                  className={`px-2.5 py-2 rounded-lg border cursor-pointer flex items-center justify-between gap-2 transition ${
                                    selected
                                      ? 'bg-indigo-600/20 border-indigo-500 text-white'
                                      : 'bg-slate-900/70 border-slate-800 text-slate-300 hover:border-slate-700'
                                  }`}
                                >
                                  <div className="min-w-0 flex-1">
                                    <div className="flex flex-wrap items-center gap-1.5">
                                      <GitBranch className="w-3 h-3 text-indigo-400 shrink-0" />
                                      <span className="font-mono text-[11px] font-medium">
                                        {wt.branch || '(detached)'}
                                      </span>
                                      {wt.is_main && (
                                        <span className="px-1 rounded bg-slate-800 text-[9px] text-slate-400">
                                          MAIN
                                        </span>
                                      )}
                                      {wt.dirty && (
                                        <span className="px-1 rounded bg-amber-500/15 text-[9px] text-amber-300">
                                          dirty
                                        </span>
                                      )}
                                      {((wt.ahead ?? 0) > 0 || (wt.behind ?? 0) > 0) && (
                                        <span className="text-[10px] font-mono text-slate-400">
                                          ↑{wt.ahead || 0} ↓{wt.behind || 0}
                                        </span>
                                      )}
                                    </div>
                                    <div className="text-[10px] font-mono text-slate-500 truncate mt-0.5">
                                      {wt.path}
                                    </div>
                                  </div>
                                  <div className="flex items-center gap-1 shrink-0">
                                    {targetAgent && (
                                      <button
                                        type="button"
                                        data-testid={`chat-existing-wt-shell-${wt.branch || 'detached'}`}
                                        disabled={targetAgent.status !== 'online'}
                                        onClick={(e) => {
                                          e.stopPropagation();
                                          openChatShell(
                                            resolveWorktreeShellTarget({
                                              agent: targetAgent,
                                              worktree: wt,
                                              projectName: selectedProjectObj?.name,
                                            })
                                          );
                                        }}
                                        className="p-1 rounded text-slate-400 hover:text-indigo-300 hover:bg-indigo-500/15 disabled:opacity-40 transition shrink-0"
                                        title={
                                          targetAgent.status === 'online'
                                            ? `この Worktree で Shell を開く (${wt.path})`
                                            : `${targetAgent.name} がオフラインのためシェルを開けません`
                                        }
                                        aria-label={`${wt.branch || 'worktree'} で Shell を開く`}
                                      >
                                        <TerminalIcon className="w-3.5 h-3.5" />
                                      </button>
                                    )}
                                    {!wt.is_main && (
                                      <button
                                        type="button"
                                        data-testid={`chat-existing-wt-remove-${wt.branch || 'detached'}`}
                                        disabled={removingWtPath === wt.path}
                                        onClick={(e) => {
                                          e.stopPropagation();
                                          void handleRemoveInlineWorktree(wt);
                                        }}
                                        className="p-1 rounded text-slate-500 hover:text-rose-400 hover:bg-rose-500/10 transition shrink-0"
                                        title="この Worktree を削除"
                                      >
                                        {removingWtPath === wt.path ? (
                                          <Loader2 className="w-3.5 h-3.5 animate-spin" />
                                        ) : (
                                          <Trash2 className="w-3.5 h-3.5" />
                                        )}
                                      </button>
                                    )}
                                  </div>
                                </div>
                              );
                            })
                          ) : (
                            <div className="text-[11px] text-slate-500 py-2 text-center">
                              Git リポジトリを指定すると既存の Worktree が自動的に検出されます。
                            </div>
                          )}
                        </div>
                      )}
                    </div>
                  )}
                  </div>
                )}

                {/* Provider Pills (hidden when Workspace restricts models to allowed_models) */}
                {(!activeKanbanWorkspace || activeWorkspaceAllowedModels.length === 0) && (
                  <div role="group" aria-label="Provider" className="flex flex-wrap items-center gap-1.5">
                    {PROVIDERS.map((p) => {
                      const detected = installedProviders.has(p.id);
                      return (
                        <button
                          key={p.id}
                          type="button"
                          aria-pressed={provider === p.id}
                          onClick={() => {
                            setProvider(p.id);
                            setProviderTouched(true);
                            setModel('');
                            setReasoningEffort('');
                            setPermissionMode('default');
                          }}
                          title={detected ? `${p.label} is installed on ${targetAgent?.name}` : p.label}
                          className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg text-[11px] font-medium border transition ${
                            provider === p.id
                              ? 'bg-indigo-600/25 border-indigo-500 text-indigo-100'
                              : 'bg-slate-950 border-slate-800 text-slate-400 hover:text-slate-200'
                          }`}
                        >
                          {detected && <span className="w-1.5 h-1.5 rounded-full bg-emerald-400" />}
                          {p.label}
                        </button>
                      );
                    })}
                  </div>
                )}
              </div>
            </div>
          </div>
        )}

        {/* CASE 2: VIBE PLANET MANAGED SESSION */}
        {selection?.source === 'managed' && (
          <div className="flex-1 flex flex-col min-h-0">
            {/* Compact Conversation Sub-Header */}
            <div className="px-3 sm:px-4 py-2 border-b border-slate-800/80 flex items-center justify-between gap-2 bg-slate-950/90 shrink-0">
              <ConversationHeading
                title={activeManagedSession ? activeManagedSession.title || activeManagedSession.prompt || '無題の会話' : undefined}
                status={activeManagedSession?.status}
                onGoBack={onGoBack}
              >
                {activeWorkspace ? (
                  <span
                    data-testid="conversation-workdir"
                    className="inline-flex items-center gap-1 font-mono text-indigo-300/90 text-[11px] truncate max-w-[160px] sm:max-w-[260px]"
                    title={activeWorkspace.worktree_path || activeWorkspace.branch}
                  >
                    <GitBranch className="w-3 h-3 shrink-0" />
                    <span className="truncate">{activeWorkspace.branch}</span>
                  </span>
                ) : (
                  activeManagedSession?.work_dir && (
                    <span
                      data-testid="conversation-workdir"
                      className="inline-flex items-center gap-1 font-mono text-slate-400 text-[11px] truncate max-w-[160px] sm:max-w-[260px]"
                      title={activeManagedSession.work_dir}
                    >
                      <FolderGit2 className="w-3 h-3 text-indigo-400/80 shrink-0" />
                      <span className="truncate">{shortPath(activeManagedSession.work_dir)}</span>
                    </span>
                  )
                )}
                {activeManagedAgent && (
                  <>
                    <span className="text-slate-700">·</span>
                    <span className="inline-flex items-center gap-1 text-slate-400 text-[11px]">
                      <Cpu className="w-3 h-3 text-emerald-400/80" /> {activeManagedAgent.name}
                    </span>
                  </>
                )}
                {activeManagedSession && (
                  <>
                    <span className="text-slate-700">·</span>
                    <span className="font-mono text-[11px] text-slate-400">
                      {activeManagedSession.provider}
                      {activeManagedSession.model || activeManagedSession.reasoning_effort
                        ? ` (${[
                            activeManagedSession.model,
                            activeManagedSession.reasoning_effort
                              ? formatEffortLabel(activeManagedSession.reasoning_effort)
                              : '',
                          ]
                            .filter(Boolean)
                            .join(' · ')})`
                        : ''}
                    </span>
                  </>
                )}
                {activeManagedSession && (() => {
                  const autoMeta = getAutomatedOriginMeta(activeManagedSession);
                  if (autoMeta) {
                    const AutoIcon =
                      autoMeta.kind === 'schedule'
                        ? CalendarClock
                        : autoMeta.kind === 'hook'
                          ? Zap
                          : Bot;
                    return (
                      <span
                        data-testid="active-conversation-origin-badge"
                        title={autoMeta.description}
                        className={`inline-flex items-center gap-1 h-5 px-2 rounded border text-[10px] font-medium shrink-0 ${
                          autoMeta.kind === 'autopilot'
                            ? 'bg-violet-500/15 border-violet-500/40 text-violet-200'
                            : 'bg-amber-500/15 border-amber-500/40 text-amber-200'
                        }`}
                      >
                        <AutoIcon className="w-3 h-3 shrink-0" />
                        <span>{autoMeta.headingLabel}</span>
                      </span>
                    );
                  }
                  return (
                    <span
                      data-testid="active-conversation-origin-badge"
                      title="ユーザーが実行した会話"
                      className="inline-flex items-center gap-1 h-5 px-2 rounded bg-slate-900 border border-slate-700/80 text-slate-300 text-[10px] shrink-0"
                    >
                      <User className="w-3 h-3 text-sky-400 shrink-0" />
                      <span>ユーザー実行</span>
                    </span>
                  );
                })()}
                {activeLinkedTask && (
                  <button
                    type="button"
                    onClick={() => onOpenTask(activeLinkedTask)}
                    className="inline-flex items-center gap-1 h-5 px-1.5 rounded bg-slate-900 border border-slate-700 hover:border-indigo-500 text-slate-200 text-[10px] max-w-[140px] truncate"
                  >
                    <FolderKanban className="w-3 h-3 text-indigo-400 shrink-0" />
                    <span className="truncate">{activeLinkedTask.title}</span>
                  </button>
                )}
                {activeKanbanWorkspace && (
                  <span
                    className="inline-flex items-center gap-1 h-5 px-2 rounded bg-indigo-600/20 border border-indigo-500/45 text-indigo-200 text-[10px] font-medium shrink-0"
                    title={`Workspace: ${activeKanbanWorkspace.name}`}
                  >
                    <Sparkles className="w-3 h-3 text-indigo-300 shrink-0" />
                    <span className="truncate max-w-[140px]">{activeKanbanWorkspace.name}</span>
                  </span>
                )}
              </ConversationHeading>

              <div className="flex items-center gap-1.5 shrink-0">
                {activeKanbanWorkspace && (
                  <button
                    type="button"
                    data-testid="workspace-panel-toggle-btn"
                    onClick={() => {
                      if (isDesktopWorkspacePanel) {
                        setWorkspacePanelDesktopOpen((v) => !v);
                      } else {
                        setWorkspacePanelMobileOpen((v) => !v);
                      }
                    }}
                    className={`inline-flex items-center gap-1 px-2 py-1 rounded-lg border text-xs transition shrink-0 ${
                      isWorkspacePanelOpen
                        ? 'bg-indigo-600/20 border-indigo-500/50 text-indigo-100'
                        : 'bg-slate-900 hover:bg-slate-800 border-slate-700 text-slate-200 hover:text-white'
                    }`}
                    title="Workspace 自動化・カンバンパネルを開閉"
                  >
                    <Zap className="w-3.5 h-3.5 text-amber-400 shrink-0" />
                    <span className="hidden sm:inline">自動化</span>
                    <span className="font-mono text-[10px] px-1 rounded bg-slate-800 text-slate-200">
                      {activeWorkspaceAutomationCount}
                    </span>
                  </button>
                )}
                {activeManagedShellTarget && (
                  <button
                    type="button"
                    data-testid="chat-open-files"
                    disabled={!activeManagedShellTarget.agentOnline}
                    onClick={() => setChatFilesOpen((v) => !v)}
                    className={`inline-flex items-center gap-1 px-2 py-1 rounded-lg border text-xs transition disabled:opacity-40 ${
                      chatFilesOpen
                        ? 'bg-indigo-600/20 hover:bg-indigo-600/30 border-indigo-500/50 text-indigo-100'
                        : 'bg-slate-900 hover:bg-indigo-600/25 border-slate-700 hover:border-indigo-500/60 text-slate-200 hover:text-white'
                    }`}
                    title={
                      activeManagedShellTarget.agentOnline
                        ? `ファイル一覧を開く: ${activeManagedShellTarget.subtitle}`
                        : activeManagedShellTarget.disabledReason
                    }
                  >
                    <FileCode2 className="w-3.5 h-3.5 text-indigo-400" />
                    <span className="hidden sm:inline">ファイル</span>
                  </button>
                )}
                {activeManagedShellTarget && (
                  <button
                    type="button"
                    data-testid="chat-open-shell"
                    disabled={!activeManagedShellTarget.agentOnline}
                    onClick={() => openChatShell(activeManagedShellTarget, { toggleIfActive: true })}
                    className={`inline-flex items-center gap-1 px-2 py-1 rounded-lg border text-xs transition disabled:opacity-40 ${
                      hasLiveShellForTarget(activeManagedShellTarget)
                        ? 'bg-emerald-600/20 hover:bg-emerald-600/30 border-emerald-500/50 text-emerald-200'
                        : 'bg-slate-900 hover:bg-indigo-600/25 border-slate-700 hover:border-indigo-500/60 text-slate-200 hover:text-white'
                    }`}
                    title={
                      activeManagedShellTarget.agentOnline
                        ? `Shell を開く: ${activeManagedShellTarget.subtitle}`
                        : activeManagedShellTarget.disabledReason
                    }
                  >
                    {hasLiveShellForTarget(activeManagedShellTarget) && (
                      <span className="w-1.5 h-1.5 rounded-full bg-emerald-400 shrink-0" />
                    )}
                    <TerminalIcon className="w-3.5 h-3.5 text-indigo-400" />
                    <span className="hidden sm:inline">Shell</span>
                  </button>
                )}

                {activeManagedSession && (activeWorkspace?.worktree_path || activeManagedSession.work_dir) && (
                  <button
                    type="button"
                    data-testid="chat-open-worktree-modal"
                    onClick={() =>
                      setWorktreeModal({
                        agentId: activeManagedSession.agent_id,
                        workDir: activeWorkspace?.worktree_path || activeManagedSession.work_dir || '',
                        initialTab: 'compare',
                        defaultTitle: activeManagedSession.title || '',
                      })
                    }
                    className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-slate-900 hover:bg-indigo-600/25 border border-slate-700 hover:border-indigo-500/60 text-indigo-200 text-xs transition"
                    title="Git Worktree の比較・ローカルマージ・Push / PR 作成・削除"
                  >
                    <GitBranch className="w-3.5 h-3.5 text-indigo-400" />
                    <span className="hidden sm:inline">Worktree</span>
                  </button>
                )}

                {activeWorkspace && (
                  <div className="flex items-center gap-0.5 bg-slate-900 p-0.5 rounded-lg border border-slate-800 text-xs shrink-0">
                    {(
                      [
                        ['chat', 'Chat', MessageSquare],
                        ['diff', 'Diff', GitCommit],
                        ['terminal', 'Terminal', TerminalIcon],
                        ['files', 'Files', FileCode2],
                      ] as const
                    ).map(([id, label, Icon]) => (
                      <button
                        key={id}
                        type="button"
                        onClick={() => setManagedSubView(id)}
                        className={`inline-flex items-center gap-1 px-2 sm:px-2.5 py-1 rounded-md transition ${
                          managedSubView === id
                            ? 'bg-indigo-600 text-white font-medium'
                            : 'text-slate-400 hover:text-slate-200'
                        }`}
                      >
                        <Icon className="w-3.5 h-3.5" />
                        <span className="hidden sm:inline">{label}</span>
                      </button>
                    ))}
                  </div>
                )}
              </div>
            </div>

            {/* Slim Banner when viewing an automated run log (routed to Kanban) */}
            {activeManagedSession &&
              isAutomatedSession(activeManagedSession) &&
              (() => {
                const autoMeta = getAutomatedOriginMeta(activeManagedSession);
                const mainChat = activeKanbanWorkspace
                  ? (activeKanbanWorkspace.chat_session_id
                      ? sessions.find((s) => s.id === activeKanbanWorkspace.chat_session_id)
                      : undefined) ||
                    sessions.find(
                      (s) =>
                        s.kanban_workspace_id === activeKanbanWorkspace.id &&
                        s.session_role === 'workspace_chat'
                    )
                  : undefined;
                return (
                  <div
                    data-testid="automated-session-banner"
                    className="shrink-0 px-2.5 sm:px-4 py-1.5 border-b border-amber-500/25 bg-amber-950/30 flex items-center justify-between gap-2"
                  >
                    <span className="text-[11px] text-amber-200/90 truncate min-w-0 inline-flex items-center gap-1.5">
                      <Bot className="w-3.5 h-3.5 text-amber-400 shrink-0" />
                      <span className="truncate">
                        {autoMeta?.bannerLabel || '自動実行ログを表示中'}
                      </span>
                      <span className="hidden md:inline text-amber-300/70">
                        （進捗・確認はカンバン側で管理されます）
                      </span>
                    </span>
                    <div className="flex items-center gap-1.5 shrink-0">
                      {onOpenKanban && (
                        <button
                          type="button"
                          data-testid="automated-session-open-kanban-btn"
                          onClick={() =>
                            onOpenKanban(activeKanbanWorkspace?.id || '', activeLinkedTask || undefined)
                          }
                          className="shrink-0 whitespace-nowrap inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-amber-500/15 hover:bg-amber-500/25 border border-amber-500/40 text-[11px] font-medium text-amber-100 transition"
                        >
                          <FolderKanban className="w-3 h-3 shrink-0" />
                          <span>カンバンで見る</span>
                        </button>
                      )}
                      {mainChat && (
                        <button
                          type="button"
                          data-testid="workspace-return-main-chat-btn"
                          onClick={() => onSelect({ source: 'managed', id: mainChat.id })}
                          className="shrink-0 whitespace-nowrap inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-indigo-600/25 hover:bg-indigo-600/40 border border-indigo-500/45 text-[11px] font-medium text-indigo-100 transition"
                        >
                          <span>チャットに戻る</span>
                        </button>
                      )}
                    </div>
                  </div>
                );
              })()}

            {!activeManagedSession ? (
              <div className="flex-1 flex items-center justify-center text-slate-400 text-xs gap-2">
                <Loader2 className="w-4 h-4 animate-spin text-indigo-400" /> セッションを読み込み中...
              </div>
            ) : managedSubView === 'chat' ? (
              managedEventsLoading && managedEvents.length === 0 ? (
                <div className="flex-1 flex items-center justify-center text-slate-400 text-xs gap-2">
                  <Loader2 className="w-4 h-4 animate-spin" /> Loading conversation...
                </div>
              ) : (
                <ChatTimeline
                  conversationKey={`managed:${activeManagedSession.id}`}
                  events={managedEvents as TimelineItem[]}
                  provider={activeManagedSession.provider}
                  isRunning={isActiveRunning}
                  onStop={isActiveRunning ? handleStopActive : undefined}
                  onRespondPermission={handleRespondPermission}
                  onRequestLogin={openProviderLogin}
                  onQueueFailedPrompt={handleQueueFailedAuthPrompt}
                  hasQueuedPrompt={activeQueueItems.some((it) => it.reason === 'auth_required')}
                  onScrollDirection={onScrollDirection}
                />
              )
            ) : activeWorkspace ? (
              <div className="flex-1 min-h-0 p-3 sm:p-4 overflow-hidden flex flex-col">
                <WorkspaceStudio
                  workspace={activeWorkspace}
                  taskId={activeManagedSession.task_id}
                  initialSessionId={activeManagedSession.id}
                  initialTab={managedSubView}
                  liveEvents={liveEvents}
                  syncGeneration={syncGeneration}
                />
              </div>
            ) : null}
          </div>
        )}

        {/* CASE 3: LOCAL CLI HISTORY SESSION */}
        {selection?.source === 'local' && (
          <div className="flex-1 flex flex-col min-h-0">
            <div className="px-3 sm:px-4 py-2 border-b border-slate-800/80 flex items-center justify-between gap-2 bg-slate-950/90 shrink-0">
              <ConversationHeading
                title={localDetail || localDetailErr ? localDetail?.title || selection.id : undefined}
                status={activeLocalContinueSession?.status}
                onGoBack={onGoBack}
              >
                {activeLocalWorkDir && (
                  <span
                    data-testid="conversation-workdir"
                    className="inline-flex items-center gap-1 font-mono text-slate-400 text-[11px] truncate max-w-[160px] sm:max-w-[260px]"
                    title={activeLocalWorkDir}
                  >
                    <FolderGit2 className="w-3 h-3 text-indigo-400/80 shrink-0" />
                    <span className="truncate">{shortPath(activeLocalWorkDir)}</span>
                  </span>
                )}
                {localDetail?.branch && (
                  <>
                    <span className="text-slate-700">·</span>
                    <span className="inline-flex items-center gap-1 font-mono text-indigo-300/90 text-[11px]">
                      <GitBranch className="w-3 h-3 shrink-0" /> {localDetail.branch}
                    </span>
                  </>
                )}
                {activeLocalWorkDir && <span className="text-slate-700">·</span>}
                <span className="text-slate-400 text-[11px]">
                  {localDetail?.agent_name || agentMap.get(selection.agentId)?.name || selection.agentId}
                </span>
                {localDetail?.provider && (
                  <>
                    <span className="text-slate-700">·</span>
                    <span className="font-mono text-[11px] text-slate-400">
                      {localDetail.provider}
                      {activeLocalContinueSession?.model ||
                      localDetail.model ||
                      activeLocalContinueSession?.reasoning_effort ||
                      localDetail.reasoning_effort
                        ? ` (${[
                            activeLocalContinueSession?.model || localDetail.model,
                            activeLocalContinueSession?.reasoning_effort || localDetail.reasoning_effort
                              ? formatEffortLabel(
                                  activeLocalContinueSession?.reasoning_effort || localDetail.reasoning_effort
                                )
                              : '',
                          ]
                            .filter(Boolean)
                            .join(' · ')})`
                        : ''}
                    </span>
                  </>
                )}
              </ConversationHeading>

              <div className="flex items-center gap-1.5 shrink-0">
                {activeLocalShellTarget && (
                  <button
                    type="button"
                    data-testid="chat-open-files"
                    disabled={!activeLocalShellTarget.agentOnline}
                    onClick={() => setChatFilesOpen((v) => !v)}
                    className={`inline-flex items-center gap-1 px-2 py-1 rounded-lg border text-xs transition disabled:opacity-40 ${
                      chatFilesOpen
                        ? 'bg-indigo-600/20 hover:bg-indigo-600/30 border-indigo-500/50 text-indigo-100'
                        : 'bg-slate-900 hover:bg-indigo-600/25 border-slate-700 hover:border-indigo-500/60 text-slate-200 hover:text-white'
                    }`}
                    title={
                      activeLocalShellTarget.agentOnline
                        ? `ファイル一覧を開く: ${activeLocalShellTarget.subtitle}`
                        : activeLocalShellTarget.disabledReason
                    }
                  >
                    <FileCode2 className="w-3.5 h-3.5 text-indigo-400" />
                    <span className="hidden sm:inline">ファイル</span>
                  </button>
                )}
                {activeLocalShellTarget && (
                  <button
                    type="button"
                    data-testid="chat-open-shell"
                    disabled={!activeLocalShellTarget.agentOnline}
                    onClick={() => openChatShell(activeLocalShellTarget, { toggleIfActive: true })}
                    className={`inline-flex items-center gap-1 px-2 py-1 rounded-lg border text-xs transition disabled:opacity-40 ${
                      hasLiveShellForTarget(activeLocalShellTarget)
                        ? 'bg-emerald-600/20 hover:bg-emerald-600/30 border-emerald-500/50 text-emerald-200'
                        : 'bg-slate-900 hover:bg-indigo-600/25 border-slate-700 hover:border-indigo-500/60 text-slate-200 hover:text-white'
                    }`}
                    title={
                      activeLocalShellTarget.agentOnline
                        ? `Shell を開く: ${activeLocalShellTarget.subtitle}`
                        : activeLocalShellTarget.disabledReason
                    }
                  >
                    {hasLiveShellForTarget(activeLocalShellTarget) && (
                      <span className="w-1.5 h-1.5 rounded-full bg-emerald-400 shrink-0" />
                    )}
                    <TerminalIcon className="w-3.5 h-3.5 text-indigo-400" />
                    <span className="hidden sm:inline">Shell</span>
                  </button>
                )}

                {activeLocalWorkDir && (
                  <button
                    type="button"
                    data-testid="chat-open-worktree-modal"
                    onClick={() =>
                      setWorktreeModal({
                        agentId: selection.agentId,
                        workDir: activeLocalWorkDir,
                        initialTab: 'compare',
                        defaultTitle: localDetail?.title || '',
                      })
                    }
                    className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-slate-900 hover:bg-indigo-600/25 border border-slate-700 hover:border-indigo-500/60 text-indigo-200 text-xs transition"
                    title="Git Worktree の比較・ローカルマージ・Push / PR 作成・削除"
                  >
                    <GitBranch className="w-3.5 h-3.5 text-indigo-400" />
                    <span className="hidden sm:inline">Worktree</span>
                  </button>
                )}

                <button
                  type="button"
                  onClick={() => {
                    clearLocalHandoffTimers();
                    if (isActiveRunning && localContinueSessionId) {
                      syncLocalLiveTurnEvents(localContinueSessionId, false);
                    } else {
                      localLiveEventsRef.current = [];
                      setLocalLiveEvents([]);
                    }
                    loadLocalDetail(selection.agentId, selection.id, { ignoreVersion: true });
                  }}
                  className="inline-flex items-center gap-1 p-1.5 sm:px-2.5 sm:py-1.5 rounded-lg bg-transparent sm:bg-slate-900 hover:bg-slate-800 border border-transparent sm:border-slate-800 text-xs text-slate-400 hover:text-slate-200 shrink-0 transition"
                  title="最新のローカルログを再読み込み"
                  aria-busy={localDetailLoading}
                >
                  <RefreshCw className={`w-3.5 h-3.5 ${localDetailLoading ? 'text-indigo-400' : ''}`} />
                  <span className="hidden sm:inline">Refresh</span>
                </button>
              </div>
            </div>

            {localDetailErr ? (
              <div className="flex-1 flex items-center justify-center p-6">
                <div className="max-w-md p-4 rounded-xl bg-rose-500/10 border border-rose-500/35 text-rose-200 text-xs space-y-2 text-center">
                  <AlertCircle className="w-5 h-5 mx-auto text-rose-400" />
                  <div>{localDetailErr}</div>
                </div>
              </div>
            ) : localDetailLoading && localCombinedEvents.length === 0 ? (
              <div className="flex-1 flex items-center justify-center text-slate-400 text-xs gap-2">
                <Loader2 className="w-4 h-4 animate-spin text-indigo-400" /> ローカル会話履歴を読み込み中...
              </div>
            ) : (
              <ChatTimeline
                conversationKey={`local:${selection.agentId}:${selection.id}`}
                events={localCombinedEvents}
                provider={localDetail?.provider}
                isRunning={isActiveRunning}
                onStop={isActiveRunning ? handleStopActive : undefined}
                onRespondPermission={localContinueSessionId ? handleRespondPermission : undefined}
                onRequestLogin={openProviderLogin}
                onQueueFailedPrompt={handleQueueFailedAuthPrompt}
                hasQueuedPrompt={activeQueueItems.some((it) => it.reason === 'auth_required')}
                onScrollDirection={onScrollDirection}
                emptyMessage="このローカルセッションに表示可能なメッセージが見つかりませんでした。"
              />
            )}
          </div>
        )}

        {/* CHAT CODE REVIEW PANEL (Apply / Revert / Highlighted Diff) */}
        {showAlwaysComposer &&
          activeReviewAgentId &&
          (activeReviewWorkDir || inferredWriteTargets.candidateDirs.length > 0) && (
            <ChatReviewPanel
              sessionKey={activeReviewSessionKey}
              agentId={activeReviewAgentId}
              workDir={activeReviewWorkDir}
              inferredWriteFiles={inferredWriteTargets.files}
              inferredWriteDirs={inferredWriteTargets.candidateDirs}
              isRunning={isReviewSessionActive}
              eventsLoading={activeReviewEventsLoading}
              refreshSignal={reviewRefreshSignal}
              sessionProvider={activeProvider}
              contextHint={
                selection?.source === 'managed'
                  ? activeManagedSession?.title || activeManagedSession?.prompt || ''
                  : selection?.source === 'local'
                    ? localDetail?.title || ''
                    : ''
              }
              onOpenReviewSettings={onOpenReviewSettings}
              onOpenWorktreeActions={
                activeReviewAgentId && activeReviewWorkDir
                  ? (initialTab = 'compare') =>
                      setWorktreeModal({
                        agentId: activeReviewAgentId,
                        workDir: activeReviewWorkDir,
                        initialTab,
                        defaultTitle:
                          selection?.source === 'managed'
                            ? activeManagedSession?.title || ''
                            : selection?.source === 'local'
                              ? localDetail?.title || ''
                              : '',
                      })
                  : undefined
              }
            />
          )}

        {/* ALWAYS-VISIBLE BOTTOM CHAT COMPOSER (with file picker, clipboard image paste & drag-drop) */}
        {showAlwaysComposer && (
          <div className="shrink-0 border-t border-slate-800/80 bg-slate-950/95 px-2.5 sm:px-4 pt-2 pb-[max(0.625rem,env(safe-area-inset-bottom))]">
            <div className="max-w-4xl mx-auto space-y-2">
              {queueNotice && (
                <div className="px-3 py-2 rounded-lg bg-amber-500/10 border border-amber-500/35 text-amber-200 text-xs flex flex-wrap items-center justify-between gap-2">
                  <span className="break-words">{queueNotice}</span>
                  <button
                    type="button"
                    onClick={() => setQueueNotice('')}
                    className="text-amber-300 hover:text-white ml-auto"
                  >
                    ✕
                  </button>
                </div>
              )}

              {selection?.source === 'managed' && existingSessionBlockedReason && (
                <div
                  data-testid="chat-target-unavailable-banner"
                  role="alert"
                  className="px-3 py-2 rounded-lg bg-rose-500/10 border border-rose-500/35 text-rose-200 text-xs flex items-start gap-2"
                >
                  <AlertCircle className="w-4 h-4 shrink-0 text-rose-400 mt-0.5" />
                  <span className="break-words leading-relaxed">{existingSessionBlockedReason}</span>
                </div>
              )}

              {errMsg && (
                <div className="px-3 py-2 rounded-lg bg-rose-500/10 border border-rose-500/35 text-rose-200 text-xs flex flex-wrap items-center justify-between gap-2">
                  <span className="break-words">{errMsg}</span>
                  <div className="flex items-center gap-2 ml-auto">
                    {isProviderAuthErrorText(activeProvider, errMsg) && (
                      <button
                        type="button"
                        onClick={() => openProviderLogin(activeProvider)}
                        className="inline-flex items-center gap-1 px-2.5 py-1 rounded-md bg-indigo-600 hover:bg-indigo-500 text-white text-[11px] font-medium shrink-0"
                      >
                        <LogIn className="w-3 h-3" />
                        {providerDisplayName(activeProvider)} にログイン
                      </button>
                    )}
                    {!activeTargetBlockedReason && (Boolean(prompt.trim()) || attachments.length > 0) && (
                      <button
                        type="button"
                        onClick={() =>
                          handleQueueCurrentDraft(
                            isProviderAuthErrorText(activeProvider, errMsg) ? 'auth_required' : 'send_error',
                            errMsg
                          )
                        }
                        className="inline-flex items-center gap-1 px-2.5 py-1 rounded-md bg-amber-600/30 hover:bg-amber-600/45 border border-amber-500/40 text-amber-100 text-[11px] font-medium shrink-0"
                      >
                        <ListPlus className="w-3 h-3" />
                        キューに退避
                      </button>
                    )}
                    <button type="button" onClick={() => setErrMsg('')} className="text-rose-300 hover:text-white">
                      ✕
                    </button>
                  </div>
                </div>
              )}

              <PromptQueuePanel
                items={activeQueueItems}
                otherQueueCount={otherQueueCount}
                paused={queuePaused}
                sendingItemId={sendingQueueItemId}
                onTogglePause={() => {
                  setQueuePaused((prev) => {
                    const next = !prev;
                    if (!next) {
                      setPromptQueue((items) =>
                        items.map((it) =>
                          it.targetKey === activeTargetKey && it.lastError && it.reason !== 'auth_required'
                            ? { ...it, lastError: undefined }
                            : it
                        )
                      );
                    }
                    return next;
                  });
                }}
                onSendNow={(id) => {
                  const found = promptQueueRef.current.find((it) => it.id === id);
                  if (found) {
                    void dispatchQueuedItem(found);
                  }
                }}
                onUpdatePrompt={(id, nextPrompt) => {
                  setPromptQueue((prev) =>
                    prev.map((it) => (it.id === id ? { ...it, prompt: nextPrompt } : it))
                  );
                }}
                onRemove={(id) => {
                  setPromptQueue((prev) => prev.filter((it) => it.id !== id));
                }}
                onClearAll={() => {
                  setPromptQueue((prev) => prev.filter((it) => it.targetKey !== activeTargetKey));
                }}
                onRequestLogin={openProviderLogin}
              />

              {/* Unified slim processing status bar right above the composer */}
              {isActiveRunning && (
                <div
                  data-testid="active-processing-bar"
                  className="px-2.5 py-1 rounded-lg bg-indigo-500/10 border border-indigo-500/25 flex items-center justify-between gap-2 text-xs text-indigo-200"
                >
                  <div className="flex items-center gap-2 min-w-0">
                    <Loader2 className="w-3.5 h-3.5 text-indigo-400 animate-spin shrink-0" />
                    <span className="truncate font-medium">
                      {activeProvider ? `${activeProvider} が処理中` : 'エージェントが処理中'}
                    </span>
                    <ActiveTurnElapsed startedAt={activeTurnStartedAt} />
                  </div>
                  <button
                    type="button"
                    onClick={handleStopActive}
                    className="inline-flex items-center gap-1 px-2 py-0.5 rounded-md bg-rose-600/20 border border-rose-500/35 text-rose-200 hover:bg-rose-600/35 text-[11px] font-medium shrink-0 transition"
                  >
                    <Square className="w-2.5 h-2.5" /> 停止
                  </button>
                </div>
              )}

              <form
                ref={composerFormRef}
                onSubmit={handleSubmitMessage}
                onDragOver={(e) => {
                  e.preventDefault();
                  setDragOver(true);
                }}
                onDragLeave={() => setDragOver(false)}
                onDrop={handleDrop}
                className={`relative rounded-2xl bg-slate-900/90 border p-1.5 sm:p-2.5 space-y-1.5 sm:space-y-2 transition ${
                  dragOver
                    ? 'border-indigo-400 ring-2 ring-indigo-500/30'
                    : 'border-slate-800 focus-within:border-indigo-500/70'
                }`}
              >
                <ComposerAutocompletePopup
                  open={autocompleteOpen}
                  trigger={activeAutocompleteToken?.trigger || null}
                  query={activeAutocompleteToken?.query || ''}
                  provider={activeProvider}
                  items={autocompleteItems}
                  activeIndex={autocompleteActiveIndex}
                  loading={
                    activeAutocompleteToken?.trigger === '@'
                      ? mentionFilesLoading || commandsLoading
                      : commandsLoading
                  }
                  onActiveIndexChange={setAutocompleteActiveIndex}
                  onSelect={handleSelectAutocomplete}
                  onRefresh={
                    activeAutocompleteToken?.trigger !== '@'
                      ? () => setCommandsRefreshEpoch((n) => n + 1)
                      : undefined
                  }
                />

                <ComposerCommandHintBar command={activeLeadingSlashCommand} />

                {/* Attachment Preview Strip */}
                {attachments.length > 0 && (
                  <div className="flex flex-wrap gap-2 px-1 pt-0.5">
                    {attachments.map((att) => (
                      <div
                        key={att.id}
                        className="relative group flex items-center gap-2 rounded-lg bg-slate-950 border border-slate-700/80 p-1.5 pr-7 max-w-[220px]"
                      >
                        {att.preview_url ? (
                          <img
                            src={att.preview_url}
                            alt={att.name}
                            className="w-9 h-9 rounded object-cover shrink-0 bg-slate-900"
                          />
                        ) : (
                          <div className="w-9 h-9 rounded bg-slate-900 flex items-center justify-center text-slate-400 shrink-0">
                            <Paperclip className="w-4 h-4" />
                          </div>
                        )}
                        <div className="min-w-0">
                          <div className="text-[11px] text-slate-200 truncate">{att.name}</div>
                          <div className="text-[10px] text-slate-500">{formatBytes(att.size)}</div>
                        </div>
                        <button
                          type="button"
                          onClick={() => removeAttachment(att.id)}
                          className="absolute top-1 right-1 p-0.5 rounded-full bg-slate-800 hover:bg-rose-600 text-slate-300 hover:text-white transition"
                          title="添付を削除"
                        >
                          <X className="w-3 h-3" />
                        </button>
                      </div>
                    ))}
                  </div>
                )}

                <textarea
                  ref={textareaRef}
                  data-testid="chat-composer-input"
                  rows={1}
                  enterKeyHint={isDesktopEnterToSend ? 'send' : 'enter'}
                  value={prompt}
                  onChange={(e) => {
                    setPrompt(e.target.value);
                    setCursorPos(e.target.selectionStart ?? e.target.value.length);
                    setDismissedAutocompleteKey('');
                  }}
                  onClick={(e) => {
                    setCursorPos(e.currentTarget.selectionStart ?? prompt.length);
                  }}
                  onKeyUp={(e) => {
                    setCursorPos(e.currentTarget.selectionStart ?? prompt.length);
                  }}
                  onSelect={(e) => {
                    setCursorPos(e.currentTarget.selectionStart ?? prompt.length);
                  }}
                  onPaste={handlePaste}
                  onKeyDown={handleComposerKeyDown}
                  placeholder={composerPlaceholder}
                  className="w-full max-h-36 overflow-y-auto bg-transparent px-2 py-1 text-base sm:text-sm text-slate-100 placeholder:text-slate-500 focus:outline-none resize-none leading-relaxed"
                />

                <div className="flex items-center justify-between gap-1.5 sm:gap-2 px-0.5 sm:px-1">
                  <div className="flex items-center gap-1.5 sm:gap-2 min-w-0 flex-1">
                    <input
                      ref={fileInputRef}
                      type="file"
                      multiple
                      className="hidden"
                      onChange={(e) => {
                        if (e.target.files) addFiles(e.target.files);
                        e.target.value = '';
                      }}
                    />
                    <button
                      type="button"
                      onClick={() => fileInputRef.current?.click()}
                      className="inline-flex items-center justify-center gap-1 p-1.5 sm:px-2 sm:py-1 rounded-lg bg-slate-950 hover:bg-slate-800 border border-slate-800 text-xs text-slate-300 hover:text-white transition shrink-0"
                      title="ファイル・画像を添付（貼り付けも可）"
                    >
                      <Paperclip className="w-3.5 h-3.5 text-slate-400" />
                      <ImageIcon className="w-3.5 h-3.5 text-slate-400 hidden sm:inline" />
                    </button>
                    {effectiveTriggers.length > 0 && (
                      <div className="inline-flex items-center gap-0.5 shrink-0">
                        {effectiveTriggers.includes('/') && (
                          <button
                            type="button"
                            onMouseDown={(e) => e.preventDefault()}
                            onClick={() => handleInsertTriggerButton('/')}
                            aria-label="スラッシュコマンドを挿入"
                            title={`${providerDisplayName(activeProvider)} コマンド (/)`}
                            className="inline-flex items-center justify-center w-6 h-6 sm:w-6.5 sm:h-6.5 rounded-lg bg-slate-950 hover:bg-slate-800 border border-slate-800 text-xs font-mono font-semibold text-indigo-300 hover:text-indigo-200 transition shrink-0"
                          >
                            /
                          </button>
                        )}
                        {effectiveTriggers.includes('$') && (
                          <button
                            type="button"
                            onMouseDown={(e) => e.preventDefault()}
                            onClick={() => handleInsertTriggerButton('$')}
                            aria-label="スキル ($) を挿入"
                            title={`${providerDisplayName(activeProvider)} スキル ($)`}
                            className="inline-flex items-center justify-center w-6 h-6 sm:w-6.5 sm:h-6.5 rounded-lg bg-slate-950 hover:bg-slate-800 border border-slate-800 text-xs font-mono font-semibold text-emerald-300 hover:text-emerald-200 transition shrink-0"
                          >
                            $
                          </button>
                        )}
                        {effectiveTriggers.includes('@') && (
                          <button
                            type="button"
                            onMouseDown={(e) => e.preventDefault()}
                            onClick={() => handleInsertTriggerButton('@')}
                            aria-label="ファイル・メンション (@) を挿入"
                            title="ファイル・メンション (@)"
                            className="inline-flex items-center justify-center w-6 h-6 sm:w-6.5 sm:h-6.5 rounded-lg bg-slate-950 hover:bg-slate-800 border border-slate-800 text-xs font-mono font-semibold text-sky-300 hover:text-sky-200 transition shrink-0"
                          >
                            @
                          </button>
                        )}
                      </div>
                    )}
                    {activeKanbanWorkspace && activeWorkspaceAllowedModels.length > 0 ? (
                      <select
                        aria-label="チャットに使用するモデル"
                        data-testid="workspace-chat-model-select"
                        value={selectedWorkspaceModelKey}
                        onChange={(e) => setSelectedWorkspaceModelKey(e.target.value)}
                        className="min-w-0 max-w-[220px] truncate bg-slate-950 border border-slate-800 rounded-lg px-2 py-1 text-[11px] font-mono text-indigo-200 focus:outline-none focus:border-indigo-500"
                      >
                        {activeWorkspaceAllowedModels.map((m) => (
                          <option key={choiceKey(m)} value={choiceKey(m)} className="bg-slate-900">
                            {formatModelChoiceLabel(m)}
                          </option>
                        ))}
                      </select>
                    ) : (
                      <ModelSelect
                        className="min-w-0 [&>div:first-child]:min-w-0"
                        provider={activeProvider}
                        agentId={activeModelAgentId}
                        value={model}
                        effort={reasoningEffort}
                        openTrigger={modelPickerOpenEpoch}
                        onOpenModelSettings={onOpenModelSettings}
                        onChange={(nextModel, nextEffort) => {
                          modelTouchedKeyRef.current = selectionKey || 'new';
                          setModel(nextModel);
                          setReasoningEffort(nextEffort);
                        }}
                      />
                    )}
                    {!isMobileViewport ? (
                      <>
                        <PermissionModeSelect
                          provider={activeProvider}
                          value={permissionMode}
                          onChange={setPermissionMode}
                        />
                        <ProviderQuotaBadge
                          provider={activeProvider}
                          agentId={activeModelAgentId}
                          model={model}
                          onRequestLogin={openProviderLogin}
                        />
                      </>
                    ) : (
                      <div ref={mobileSettingsRef} className="relative shrink-0">
                        <button
                          type="button"
                          data-testid="composer-settings-toggle"
                          aria-label="詳細設定"
                          aria-expanded={mobileSettingsOpen}
                          onClick={() => setMobileSettingsOpen((v) => !v)}
                          title="権限モード・残Quota"
                          className={`relative inline-flex items-center justify-center p-1.5 rounded-lg border text-xs transition ${
                            mobileSettingsOpen
                              ? 'bg-indigo-600/20 border-indigo-500/60 text-indigo-200'
                              : mobileSettingsAlertTone === 'rose'
                                ? 'bg-rose-500/10 border-rose-500/45 text-rose-200'
                                : mobileSettingsAlertTone === 'amber'
                                  ? 'bg-amber-500/10 border-amber-500/45 text-amber-200'
                                  : 'bg-slate-950 border-slate-800 text-slate-300 hover:bg-slate-800 hover:text-white'
                          }`}
                        >
                          <SlidersHorizontal className="w-3.5 h-3.5" />
                          {mobileSettingsAlertTone && (
                            <span
                              data-testid="composer-settings-alert-dot"
                              className={`absolute -top-0.5 -right-0.5 w-2 h-2 rounded-full ring-2 ring-slate-900 ${
                                mobileSettingsAlertTone === 'rose' ? 'bg-rose-500' : 'bg-amber-400'
                              }`}
                            />
                          )}
                        </button>

                        {mobileSettingsOpen && (
                          <div
                            data-testid="composer-settings-popover"
                            role="dialog"
                            aria-label="チャット設定"
                            className="fixed sm:absolute inset-x-3 bottom-[5.5rem] sm:inset-x-auto sm:bottom-full sm:right-0 sm:mb-2 z-40 rounded-2xl bg-slate-950 border border-slate-700/90 shadow-2xl p-3.5 space-y-3"
                          >
                            <div className="flex items-center justify-between gap-2">
                              <span className="text-xs font-semibold text-white">チャット設定</span>
                              <button
                                type="button"
                                onClick={() => setMobileSettingsOpen(false)}
                                className="p-1 rounded-lg hover:bg-slate-800 text-slate-400 hover:text-white transition"
                                aria-label="設定を閉じる"
                              >
                                <X className="w-3.5 h-3.5" />
                              </button>
                            </div>

                            <div className="space-y-1.5">
                              <div className="text-[11px] font-medium text-slate-400">権限モード</div>
                              <PermissionModeSelect
                                provider={activeProvider}
                                value={permissionMode}
                                onChange={setPermissionMode}
                                fullWidth
                              />
                            </div>

                            {mobileQuotaState.supported && activeModelAgentId && (
                              <div className="pt-1 border-t border-slate-800/80">
                                <ProviderQuotaDetails
                                  state={mobileQuotaState}
                                  onRequestLogin={(prov) => {
                                    setMobileSettingsOpen(false);
                                    openProviderLogin(prov);
                                  }}
                                />
                              </div>
                            )}
                          </div>
                        )}
                      </div>
                    )}
                  </div>

                  <button
                    type="submit"
                    data-testid="chat-send-btn"
                    disabled={!canSend}
                    title={
                      activeTargetBlockedReason ||
                      (isActiveDirCheckPending ? '対象マシンのディレクトリを確認中...' : undefined)
                    }
                    aria-label={composerQueueReason !== null ? 'キューに追加' : selection ? 'Send' : 'Start'}
                    className={`inline-flex items-center justify-center gap-1.5 px-2.5 sm:px-3.5 py-1.5 rounded-xl disabled:opacity-40 text-white text-xs font-medium transition shrink-0 ${
                      composerQueueReason !== null
                        ? 'bg-amber-600 hover:bg-amber-500'
                        : 'bg-indigo-600 hover:bg-indigo-500'
                    }`}
                  >
                    {busy ? (
                      <Loader2 className="w-3.5 h-3.5 animate-spin" />
                    ) : composerQueueReason !== null ? (
                      <ListPlus className="w-3.5 h-3.5" />
                    ) : (
                      <Send className="w-3.5 h-3.5" />
                    )}
                    {composerQueueReason !== null ? (
                      <>
                        <span className="sm:hidden">キュー</span>
                        <span className="hidden sm:inline">キューに追加</span>
                      </>
                    ) : (
                      <span className="hidden sm:inline">{selection ? 'Send' : 'Start'}</span>
                    )}
                  </button>
                </div>
              </form>
            </div>
          </div>
        )}
      </section>

      {/* WORKSPACE AUTOPILOT RIGHT SIDE PANEL (Desktop collapsible aside / Mobile slide-over drawer) */}
      {activeKanbanWorkspace && (
        <WorkspaceSidePanel
          workspace={activeKanbanWorkspace}
          projects={projects}
          agents={agents}
          tasks={tasks}
          open={isWorkspacePanelOpen}
          isDesktop={isDesktopWorkspacePanel}
          liveEvents={liveEvents}
          syncGeneration={syncGeneration}
          onClose={() => {
            if (isDesktopWorkspacePanel) {
              setWorkspacePanelDesktopOpen(false);
            } else {
              setWorkspacePanelMobileOpen(false);
            }
          }}
          onKanbanWorkspacesChange={(updater) => onKanbanWorkspacesChange?.(updater)}
          onSelectSession={(sid) => onSelect({ source: 'managed', id: sid })}
          onOpenKanban={(wsId, task) => onOpenKanban?.(wsId, task)}
          onOpenCreateWorkspace={() => {
            setEditingKanbanWorkspace(null);
            setShowWorkspaceModal(true);
          }}
          onOpenEditWorkspace={(ws) => {
            setEditingKanbanWorkspace(ws);
            setShowWorkspaceModal(true);
          }}
          onOpenModelSettings={onOpenModelSettings}
        />
      )}

      {/* PROJECT FILE EXPLORER DRAWER (Right side pane on desktop, slide-over drawer on mobile) */}
      <ChatFilesDrawer
        open={chatFilesOpen}
        visible={showAlwaysComposer}
        desktopRightPane={isDesktopRightShell}
        target={currentChatShellTarget}
        onClose={() => setChatFilesOpen(false)}
        onInsertMention={handleInsertFileMention}
      />

      {/* INTEGRATED CHAT SHELL PANE (Right split pane on desktop, bottom sheet on narrow/mobile; stays mounted while minimized) */}
      <ChatShellDrawer
        open={chatShellOpen}
        visible={showAlwaysComposer}
        desktopRightPane={isDesktopRightShell}
        tabs={chatShellTabs}
        activeTabId={activeChatShellTabId}
        currentTarget={currentChatShellTarget}
        syncGeneration={syncGeneration}
        onSelectTab={setActiveChatShellTabId}
        onOpenTarget={(target, opts) => openChatShell(target, opts)}
        onCloseTab={handleCloseChatShellTab}
        onMinimize={() => setChatShellOpen(false)}
        onRestore={() => setChatShellOpen(true)}
        onStatusChange={handleChatShellStatusChange}
        onTerminalIdChange={handleChatShellTerminalIdChange}
        onPopOutToShellPage={onOpenShellTab ? handlePopOutChatShellTab : undefined}
      />

      {/* Quick Create Project Modal */}
      {showNewProject && (
        <div
          className="fixed inset-0 z-50 bg-black/70 backdrop-blur-sm flex items-center justify-center p-4"
          onClick={() => setShowNewProject(false)}
        >
          <form
            onSubmit={handleCreateProject}
            onClick={(e) => e.stopPropagation()}
            className="w-full max-w-lg max-h-[90dvh] overflow-y-auto bg-slate-900 border border-slate-700 rounded-xl p-5 space-y-3"
          >
            <h3 className="text-base font-semibold text-white">Add Project</h3>
            <div>
              <label className="block text-xs text-slate-400 mb-1">Project Name</label>
              <input
                required
                value={projName}
                onChange={(e) => setProjName(e.target.value)}
                placeholder="vibe-planet"
                className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-sm text-slate-100"
              />
            </div>
            <LocalPathPicker
              label="Local Repo Path on Agent Host"
              value={projRepoPath}
              onChange={setProjRepoPath}
              onSelectFolderName={(name) => {
                if (!projName.trim()) setProjName(name);
              }}
              agents={agents}
              selectedAgentId={projAgentId}
            />
            <div>
              <label className="block text-xs text-slate-400 mb-1">Git Clone URL (optional fallback)</label>
              <input
                value={projRepoURL}
                onChange={(e) => setProjRepoURL(e.target.value)}
                placeholder="https://github.com/org/repo.git"
                className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-sm font-mono text-slate-100"
              />
            </div>
            <div className="grid grid-cols-2 gap-2">
              <div>
                <label className="block text-xs text-slate-400 mb-1">Default Agent</label>
                <select
                  value={projAgentId}
                  onChange={(e) => setProjAgentId(e.target.value)}
                  className="w-full bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-2 text-xs text-slate-200"
                >
                  <option value="">Auto online</option>
                  {agents
                    .filter((a) => a.status !== 'revoked')
                    .map((a) => (
                      <option key={a.id} value={a.id}>
                        {a.name} ({a.status})
                      </option>
                    ))}
                </select>
              </div>
              <div>
                <label className="block text-xs text-slate-400 mb-1">Default Provider</label>
                <select
                  value={projProvider}
                  onChange={(e) => setProjProvider(e.target.value)}
                  className="w-full bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-2 text-xs text-slate-200"
                >
                  {PROVIDERS.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.label}
                    </option>
                  ))}
                </select>
              </div>
            </div>
            <div className="flex justify-end gap-2 pt-2">
              <button
                type="button"
                onClick={() => setShowNewProject(false)}
                className="px-3 py-1.5 text-xs text-slate-400 hover:text-slate-200"
              >
                Cancel
              </button>
              <button
                type="submit"
                disabled={busy}
                className="px-4 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium"
              >
                Create Project
              </button>
            </div>
          </form>
        </div>
      )}

      {/* Git Worktree Action Modal (Compare / Local Merge / Push & PR / Manage) */}
      {worktreeModal && (
        <WorktreeActionModal
          open={Boolean(worktreeModal)}
          onClose={() => setWorktreeModal(null)}
          agentId={worktreeModal.agentId}
          workDir={worktreeModal.workDir}
          initialTab={worktreeModal.initialTab}
          defaultTitle={worktreeModal.defaultTitle}
          onWorktreeChanged={() => {
            setWorktreeRefreshEpoch((n) => n + 1);
            setReviewRefreshSignal((n) => n + 1);
            onRefreshAll();
          }}
          onSelectWorktree={(wt) => {
            setWorkDir(wt.path);
            setSelectedExistingWorktreePath(wt.path);
          }}
          onOpenShell={
            agentMap.get(worktreeModal.agentId)?.status === 'online'
              ? (wt) => {
                  const ag = agentMap.get(worktreeModal.agentId) || null;
                  const resolved = resolveConversationProject({
                    projects,
                    projectMap,
                    agentId: worktreeModal.agentId,
                    workDir: wt.path,
                  });
                  openChatShell(
                    resolveWorktreeShellTarget({
                      agent: ag,
                      agentId: worktreeModal.agentId,
                      worktree: wt,
                      projectName: resolved.isRegistered ? resolved.projectName : undefined,
                    })
                  );
                }
              : undefined
          }
          onOpenWorktreeSettings={onOpenWorktreeSettings}
        />
      )}

      {/* Auto-Discover & Import Local Projects Modal */}
      <ImportProjectsModal
        open={showImportProjects}
        onClose={() => setShowImportProjects(false)}
        onImported={(imported) => {
          if (imported.length > 0 && !selectedProjectId) {
            const first = imported[0];
            setSelectedProjectId(first.id);
            if (first.repo_path) setWorkDir(first.repo_path);
            if (selectedAgentId && first.agent_id && selectedAgentId !== first.agent_id) {
              setSelectedAgentId(first.agent_id);
            }
            if (first.default_provider) {
              setProvider(first.default_provider);
              setProviderTouched(true);
            }
          }
          onRefreshAll();
        }}
      />

      {/* Interactive Provider CLI Login Modal */}
      {loginModal && (() => {
        const matchingQueuedCount = promptQueue.filter((it) =>
          matchesLoginTarget(it, loginModal.agentId, loginModal.provider)
        ).length;
        return (
          <ProviderLoginModal
            open={Boolean(loginModal)}
            agentId={loginModal.agentId}
            agentName={loginModal.agentName}
            provider={loginModal.provider}
            workDir={loginModal.workDir}
            queuedCount={matchingQueuedCount}
            queueAutoSend={!queuePaused}
            onClose={() => setLoginModal(null)}
            onSuccess={() => {
              if (activeUnresolvedAuthError) {
                const sig = `${activeTargetKey}:${
                  activeUnresolvedAuthError.authEventId ??
                  activeUnresolvedAuthError.promptEventId ??
                  activeUnresolvedAuthError.message
                }`;
                clearedAuthSigsRef.current.add(sig);
                setAuthClearEpoch((n) => n + 1);
              }
              setPromptQueue((prev) =>
                prev.map((it) => {
                  if (!matchesLoginTarget(it, loginModal.agentId, loginModal.provider)) return it;
                  if (it.reason !== 'auth_required' && !it.lastError) return it;
                  return {
                    ...it,
                    reason: 'manual' as QueueReason,
                    reasonDetail: undefined,
                    lastError: undefined,
                  };
                })
              );
              setQueueNotice('');
              setErrMsg('');
              invalidateAgentQuota(loginModal.agentId, loginModal.provider);
              onRefreshAll();
              onRefreshLocal();
            }}
            retryLabel={
              matchingQueuedCount > 0 && queuePaused
                ? `キューの指示 (${matchingQueuedCount}件) を送信`
                : undefined
            }
            onRetryAfterLogin={
              matchingQueuedCount > 0 && queuePaused
                ? () => {
                    setQueuePaused(false);
                  }
                : matchingQueuedCount === 0 && loginModal.retrySessionId && loginModal.retryPrompt
                  ? handleRetryAfterLogin
                  : undefined
            }
          />
        );
      })()}
      {/* Workspace Create / Edit Modal */}
      <KanbanWorkspaceModal
        open={showWorkspaceModal}
        workspace={editingKanbanWorkspace}
        projects={projects}
        agents={agents}
        tasks={tasks}
        simpleDefaults
        busy={workspaceModalBusy}
        onClose={() => {
          setShowWorkspaceModal(false);
          setEditingKanbanWorkspace(null);
        }}
        onSave={handleSaveKanbanWorkspaceModal}
        onWorkspaceSynced={(updated) => {
          onKanbanWorkspacesChange?.((prev) => prev.map((w) => (w.id === updated.id ? updated : w)));
          setEditingKanbanWorkspace(updated);
        }}
        onDelete={handleDeleteKanbanWorkspaceModal}
        onOpenModelSettings={onOpenModelSettings}
      />
    </div>
  );
}
