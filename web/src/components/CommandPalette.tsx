import { useEffect, useState } from 'react';
import {
  Bot,
  CalendarClock,
  Command,
  Cpu,
  FolderGit2,
  FolderKanban,
  HardDrive,
  KeyRound,
  MessageSquare,
  Search,
  Server,
  Settings,
  Shield,
  Sparkles,
  Terminal,
  Zap,
} from 'lucide-react';
import { AgentSession, LocalHistorySession, Project, Task } from '../api/client';
import { ChatSelection } from '../pages/ChatPage';
import { formatRepoURLDisplay, matchesProjectQuery } from '../utils/projects';
import {
  UnreadConversationMap,
  isLocalSessionUnread,
  isManagedSessionUnread,
} from '../utils/unreadConversations';
import {
  collectAutomatedExternalKeys,
  getAutomatedOriginMeta,
  isAutomatedSession,
  makeSessionExtKey,
} from '../utils/conversationOrigin';

interface Props {
  open: boolean;
  onClose: () => void;
  onNavigate: (view: string) => void;
  projects?: Project[];
  onSelectProject?: (project: Project) => void;
  tasks: Task[];
  onSelectTask: (task: Task) => void;
  sessions?: AgentSession[];
  localSessions?: LocalHistorySession[];
  unreadConversations?: UnreadConversationMap;
  onSelectChat?: (sel: ChatSelection) => void;
}

export function CommandPalette({
  open,
  onClose,
  onNavigate,
  projects = [],
  onSelectProject,
  tasks,
  onSelectTask,
  sessions = [],
  localSessions = [],
  unreadConversations = {},
  onSelectChat,
}: Props) {
  const [query, setQuery] = useState('');

  useEffect(() => {
    if (!open) setQuery('');
  }, [open]);

  if (!open) return null;

  const q = query.trim().toLowerCase();
  const navItems = [
    { id: 'chat', label: 'Chat & Workspace — Conversation History & AI Autopilot', icon: MessageSquare },
    { id: 'shell', label: 'Shell — Interactive Mobile-Friendly Terminal', icon: Terminal },
    { id: 'kanban', label: 'Kanban Board & Tasks', icon: FolderKanban },
    { id: 'projects', label: 'Projects — Repositories & Defaults', icon: FolderGit2 },
    { id: 'agents', label: 'mTLS Agent Fleet & Certificates', icon: Cpu },
    { id: 'settings:account', label: 'Settings: Account & Profile', icon: Settings },
    { id: 'settings:chat', label: 'Settings: Chat Scroll & Display (チャット表示設定)', icon: MessageSquare },
    { id: 'settings:models', label: 'Settings: Model Visibility & Filtering (表示モデル設定)', icon: Sparkles },
    { id: 'settings:security', label: 'Settings: Security (Passkeys, PATs, Sessions, Audit Log)', icon: Shield },
    { id: 'settings:mcp', label: 'Settings: MCP Server (JSON-RPC 2.0)', icon: Zap },
    { id: 'settings:auth', label: 'Settings: OIDC / SSO & Cloudflare Access', icon: KeyRound },
    { id: 'settings:system', label: 'Settings: System & Post-Quantum PKI Info', icon: Server },
  ].filter((n) => !q || n.label.toLowerCase().includes(q));

  const automatedExtKeys = collectAutomatedExternalKeys(sessions);

  const matchedSessions = sessions
    .filter((s) => (q ? true : !isAutomatedSession(s)))
    .filter(
      (s) =>
        !q ||
        (s.title || s.prompt).toLowerCase().includes(q) ||
        s.provider.toLowerCase().includes(q) ||
        (getAutomatedOriginMeta(s)?.badgeLabel || '').toLowerCase().includes(q)
    )
    .slice(0, 4);

  const matchedLocal = localSessions
    .filter((s) => {
      const ek = makeSessionExtKey(s.agent_id, s.external_session_id);
      return q ? true : !(ek && automatedExtKeys.has(ek));
    })
    .filter(
      (s) =>
        !q ||
        s.title.toLowerCase().includes(q) ||
        s.provider.toLowerCase().includes(q) ||
        (s.cwd || '').toLowerCase().includes(q) ||
        s.agent_name.toLowerCase().includes(q)
    )
    .slice(0, 4);

  const matchedTasks = tasks
    .filter((t) => !q || t.title.toLowerCase().includes(q) || t.description.toLowerCase().includes(q))
    .slice(0, 5);

  const matchedProjects = projects
    .filter((p) => matchesProjectQuery(p, query))
    .slice(0, 5);

  return (
    <div
      className="fixed inset-0 z-50 bg-black/70 backdrop-blur-sm flex items-start justify-center pt-20 p-4"
      onClick={onClose}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-label="Command Palette"
        className="w-full max-w-xl bg-slate-900 border border-slate-700 rounded-xl shadow-2xl overflow-hidden"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center gap-2 px-4 py-3 border-b border-slate-800">
          <Search className="w-4 h-4 text-slate-400" />
          <input
            autoFocus
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Jump to view, task, or command..."
            className="flex-1 bg-transparent text-sm text-slate-100 focus:outline-none"
          />
          <kbd className="text-[10px] px-1.5 py-0.5 rounded bg-slate-800 text-slate-400">ESC</kbd>
        </div>
        <div className="max-h-96 overflow-y-auto p-2 space-y-3">
          <div>
            <div className="px-2 py-1 text-[10px] uppercase tracking-wider text-slate-500">Navigation</div>
            {navItems.map((item) => (
              <button
                key={item.id}
                onClick={() => {
                  onNavigate(item.id);
                  onClose();
                }}
                className="w-full flex items-center gap-2.5 px-3 py-2 rounded-lg text-sm text-slate-200 hover:bg-indigo-600/25 hover:text-white"
              >
                <item.icon className="w-4 h-4 text-indigo-400" />
                {item.label}
              </button>
            ))}
          </div>
          {(matchedSessions.length > 0 || matchedLocal.length > 0) && onSelectChat && (
            <div>
              <div className="px-2 py-1 text-[10px] uppercase tracking-wider text-slate-500">Conversations</div>
              {matchedSessions.map((s) => {
                const unread = isManagedSessionUnread(unreadConversations, s);
                const autoMeta = getAutomatedOriginMeta(s);
                const AutoIcon =
                  autoMeta?.kind === 'schedule'
                    ? CalendarClock
                    : autoMeta?.kind === 'hook'
                      ? Zap
                      : Bot;
                return (
                  <button
                    key={s.id}
                    onClick={() => {
                      onSelectChat({ source: 'managed', id: s.id });
                      onClose();
                    }}
                    className="w-full flex items-center justify-between px-3 py-2 rounded-lg text-sm text-slate-200 hover:bg-indigo-600/25"
                  >
                    <span className="truncate inline-flex items-center gap-2">
                      {autoMeta ? (
                        <AutoIcon className="w-3.5 h-3.5 text-amber-400 shrink-0" />
                      ) : (
                        <MessageSquare className="w-3.5 h-3.5 text-indigo-400 shrink-0" />
                      )}
                      <span className={`truncate ${unread ? 'font-semibold text-white' : ''}`}>
                        {s.title || s.prompt}
                      </span>
                    </span>
                    <span className="inline-flex items-center gap-1.5 ml-2 shrink-0">
                      {autoMeta && (
                        <span className="text-[10px] px-1.5 py-0.5 rounded bg-amber-500/15 border border-amber-500/35 text-amber-300">
                          {autoMeta.badgeLabel}
                        </span>
                      )}
                      {unread && (
                        <span
                          className="w-2 h-2 rounded-full bg-sky-400"
                          title="処理完了（未読）"
                          aria-label="未読"
                        />
                      )}
                      <span className="text-[10px] px-1.5 py-0.5 rounded bg-slate-800 text-slate-400">
                        {s.provider}
                      </span>
                    </span>
                  </button>
                );
              })}
              {matchedLocal.map((ls) => {
                const unread = isLocalSessionUnread(unreadConversations, ls);
                return (
                  <button
                    key={`${ls.agent_id}:${ls.id}`}
                    onClick={() => {
                      onSelectChat({ source: 'local', agentId: ls.agent_id, id: ls.id });
                      onClose();
                    }}
                    className="w-full flex items-center justify-between px-3 py-2 rounded-lg text-sm text-slate-200 hover:bg-indigo-600/25"
                  >
                    <span className="truncate inline-flex items-center gap-2">
                      <HardDrive className="w-3.5 h-3.5 text-slate-400 shrink-0" />
                      <span className={`truncate ${unread ? 'font-semibold text-white' : ''}`}>
                        {ls.title}
                      </span>
                    </span>
                    <span className="inline-flex items-center gap-1.5 ml-2 shrink-0">
                      {unread && (
                        <span
                          className="w-2 h-2 rounded-full bg-sky-400"
                          title="処理完了（未読）"
                          aria-label="未読"
                        />
                      )}
                      <span className="text-[10px] px-1.5 py-0.5 rounded bg-slate-800 text-slate-400">
                        Local · {ls.provider}
                      </span>
                    </span>
                  </button>
                );
              })}
            </div>
          )}
          {matchedProjects.length > 0 && onSelectProject && (
            <div>
              <div className="px-2 py-1 text-[10px] uppercase tracking-wider text-slate-500">Projects</div>
              {matchedProjects.map((p) => (
                <button
                  key={p.id}
                  type="button"
                  data-testid={`command-palette-project-${p.id}`}
                  onClick={() => {
                    onSelectProject(p);
                    onClose();
                  }}
                  className="w-full flex items-center justify-between gap-2 px-3 py-2 rounded-lg text-sm text-slate-200 hover:bg-indigo-600/25"
                >
                  <span className="truncate inline-flex items-center gap-2 min-w-0">
                    <FolderGit2 className="w-3.5 h-3.5 text-indigo-400 shrink-0" />
                    <span className="truncate font-medium">{p.name}</span>
                    {(p.repo_url || p.repo_path) && (
                      <span className="text-[11px] font-mono text-slate-400 truncate">
                        {formatRepoURLDisplay(p.repo_url) || p.repo_path}
                      </span>
                    )}
                  </span>
                  {p.default_provider && (
                    <span className="text-[10px] px-1.5 py-0.5 rounded bg-slate-800 text-slate-400 shrink-0">
                      {p.default_provider}
                    </span>
                  )}
                </button>
              ))}
            </div>
          )}
          {matchedTasks.length > 0 && (
            <div>
              <div className="px-2 py-1 text-[10px] uppercase tracking-wider text-slate-500">Tasks</div>
              {matchedTasks.map((t) => (
                <button
                  key={t.id}
                  onClick={() => {
                    onSelectTask(t);
                    onClose();
                  }}
                  className="w-full flex items-center justify-between px-3 py-2 rounded-lg text-sm text-slate-200 hover:bg-indigo-600/25"
                >
                  <span className="truncate">{t.title}</span>
                  <span className="text-[10px] px-1.5 py-0.5 rounded bg-slate-800 text-slate-400 ml-2">{t.status}</span>
                </button>
              ))}
            </div>
          )}
        </div>
        <div className="px-4 py-2 bg-slate-950/60 border-t border-slate-800 flex items-center justify-between text-[11px] text-slate-500">
          <span className="inline-flex items-center gap-1">
            <Command className="w-3 h-3" /> Vibe Planet Command Center
          </span>
          <span>Strictly scoped to your isolated tenant</span>
        </div>
      </div>
    </div>
  );
}
