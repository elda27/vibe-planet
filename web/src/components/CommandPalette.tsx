import { useEffect, useState } from 'react';
import {
  Command,
  Cpu,
  FolderKanban,
  HardDrive,
  KeyRound,
  MessageSquare,
  Search,
  Server,
  Settings,
  Shield,
  Terminal,
  Zap,
} from 'lucide-react';
import { AgentSession, LocalHistorySession, Task } from '../api/client';
import { ChatSelection } from '../pages/ChatPage';

interface Props {
  open: boolean;
  onClose: () => void;
  onNavigate: (view: string) => void;
  tasks: Task[];
  onSelectTask: (task: Task) => void;
  sessions?: AgentSession[];
  localSessions?: LocalHistorySession[];
  onSelectChat?: (sel: ChatSelection) => void;
}

export function CommandPalette({
  open,
  onClose,
  onNavigate,
  tasks,
  onSelectTask,
  sessions = [],
  localSessions = [],
  onSelectChat,
}: Props) {
  const [query, setQuery] = useState('');

  useEffect(() => {
    if (!open) setQuery('');
  }, [open]);

  if (!open) return null;

  const q = query.trim().toLowerCase();
  const navItems = [
    { id: 'chat', label: 'Chat & Conversation History (Paseo)', icon: MessageSquare },
    { id: 'shell', label: 'Shell — Interactive Mobile-Friendly Terminal', icon: Terminal },
    { id: 'kanban', label: 'Kanban Board & Tasks', icon: FolderKanban },
    { id: 'agents', label: 'mTLS Agent Fleet & Certificates', icon: Cpu },
    { id: 'settings:account', label: 'Settings: Account & Profile', icon: Settings },
    { id: 'settings:security', label: 'Settings: Security (Passkeys, PATs, Sessions, Audit Log)', icon: Shield },
    { id: 'settings:mcp', label: 'Settings: MCP Server (JSON-RPC 2.0)', icon: Zap },
    { id: 'settings:auth', label: 'Settings: OIDC / SSO & Cloudflare Access', icon: KeyRound },
    { id: 'settings:system', label: 'Settings: System & Post-Quantum PKI Info', icon: Server },
  ].filter((n) => !q || n.label.toLowerCase().includes(q));

  const matchedSessions = sessions
    .filter((s) => !q || (s.title || s.prompt).toLowerCase().includes(q) || s.provider.toLowerCase().includes(q))
    .slice(0, 4);

  const matchedLocal = localSessions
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

  return (
    <div
      className="fixed inset-0 z-50 bg-black/70 backdrop-blur-sm flex items-start justify-center pt-20 p-4"
      onClick={onClose}
    >
      <div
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
              {matchedSessions.map((s) => (
                <button
                  key={s.id}
                  onClick={() => {
                    onNavigate('chat');
                    onSelectChat({ source: 'managed', id: s.id });
                    onClose();
                  }}
                  className="w-full flex items-center justify-between px-3 py-2 rounded-lg text-sm text-slate-200 hover:bg-indigo-600/25"
                >
                  <span className="truncate inline-flex items-center gap-2">
                    <MessageSquare className="w-3.5 h-3.5 text-indigo-400 shrink-0" />
                    <span className="truncate">{s.title || s.prompt}</span>
                  </span>
                  <span className="text-[10px] px-1.5 py-0.5 rounded bg-slate-800 text-slate-400 ml-2 shrink-0">
                    {s.provider}
                  </span>
                </button>
              ))}
              {matchedLocal.map((ls) => (
                <button
                  key={`${ls.agent_id}:${ls.id}`}
                  onClick={() => {
                    onNavigate('chat');
                    onSelectChat({ source: 'local', agentId: ls.agent_id, id: ls.id });
                    onClose();
                  }}
                  className="w-full flex items-center justify-between px-3 py-2 rounded-lg text-sm text-slate-200 hover:bg-indigo-600/25"
                >
                  <span className="truncate inline-flex items-center gap-2">
                    <HardDrive className="w-3.5 h-3.5 text-slate-400 shrink-0" />
                    <span className="truncate">{ls.title}</span>
                  </span>
                  <span className="text-[10px] px-1.5 py-0.5 rounded bg-slate-800 text-slate-400 ml-2 shrink-0">
                    Local · {ls.provider}
                  </span>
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
                    onNavigate('kanban');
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
