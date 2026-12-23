import type { ChatSelection } from '../pages/ChatPage';
import { SettingsTab, VALID_SETTINGS_TABS } from '../pages/SettingsPage';

export type View = 'chat' | 'shell' | 'kanban' | 'projects' | 'agents' | 'settings';
export type ChatSubView = 'chat' | 'diff' | 'terminal' | 'files';

export interface RouteState {
  view: View;
  chatSelection: ChatSelection;
  chatSubView?: ChatSubView;
  settingsTab?: SettingsTab;
  workspaceId?: string;
  workspaceSessionId?: string;
  kanbanWorkspaceId?: string;
  kanbanTaskId?: string;
  kanbanSchedulesOpen?: boolean;
  commandPalette?: boolean;
  historyDrawer?: boolean;
  appHistoryIndex?: number;
}

export const VALID_VIEWS = new Set<View>(['chat', 'shell', 'kanban', 'projects', 'agents', 'settings']);
export const VALID_CHAT_SUBVIEWS = new Set<ChatSubView>(['chat', 'diff', 'terminal', 'files']);

export function sameChatSelection(a: ChatSelection, b: ChatSelection): boolean {
  if (a === b) return true;
  if (!a || !b || a.source !== b.source) return false;
  if (a.source === 'managed' && b.source === 'managed') return a.id === b.id;
  if (a.source === 'local' && b.source === 'local') return a.agentId === b.agentId && a.id === b.id;
  return false;
}

export function normalizeChatSubView(sub?: ChatSubView): ChatSubView {
  return sub && VALID_CHAT_SUBVIEWS.has(sub) ? sub : 'chat';
}

export function parseRouteHash(hash: string): RouteState {
  const cleaned = (hash || '').replace(/^#\/?/, '');
  if (!cleaned) return { view: 'chat', chatSelection: null };
  const parts = cleaned.split('/');
  const rawFirst = parts[0];

  // Backward compatibility for legacy #automation, #security, and #workspace links
  if (rawFirst === 'automation') {
    return { view: 'settings', chatSelection: null, settingsTab: 'mcp' };
  }
  if (rawFirst === 'security') {
    return { view: 'settings', chatSelection: null, settingsTab: 'security' };
  }
  if (rawFirst === 'workspace') {
    const wsId = parts[1] ? decodeURIComponent(parts[1]) : undefined;
    const sessId = parts[2] === 's' && parts[3] ? decodeURIComponent(parts[3]) : undefined;
    if (sessId) {
      return {
        view: 'chat',
        chatSelection: { source: 'managed', id: sessId },
        chatSubView: 'chat',
        workspaceId: wsId,
        workspaceSessionId: sessId,
      };
    }
    return {
      view: 'chat',
      chatSelection: null,
      workspaceId: wsId || '__first__',
    };
  }

  const first = rawFirst as View;
  if (!VALID_VIEWS.has(first)) {
    return { view: 'chat', chatSelection: null };
  }

  if (first === 'chat') {
    if (parts[1] === 's' && parts[2]) {
      const subRaw = parts[3] as ChatSubView | undefined;
      const chatSubView = subRaw && VALID_CHAT_SUBVIEWS.has(subRaw) ? subRaw : 'chat';
      return {
        view: 'chat',
        chatSelection: { source: 'managed', id: decodeURIComponent(parts[2]) },
        chatSubView,
      };
    }
    if (parts[1] === 'l' && parts[2] && parts[3]) {
      return {
        view: 'chat',
        chatSelection: {
          source: 'local',
          agentId: decodeURIComponent(parts[2]),
          id: decodeURIComponent(parts.slice(3).join('/')),
        },
      };
    }
    return { view: 'chat', chatSelection: null };
  }

  if (first === 'kanban') {
    if (parts[1] === 'w' && parts[2]) {
      const kanbanWorkspaceId = decodeURIComponent(parts[2]);
      if (parts[3] === 't' && parts[4]) {
        return {
          view: 'kanban',
          chatSelection: null,
          kanbanWorkspaceId,
          kanbanTaskId: decodeURIComponent(parts[4]),
        };
      }
      if (parts[3] === 'schedules') {
        return {
          view: 'kanban',
          chatSelection: null,
          kanbanWorkspaceId,
          kanbanSchedulesOpen: true,
        };
      }
      return {
        view: 'kanban',
        chatSelection: null,
        kanbanWorkspaceId,
      };
    }
    const taskId = parts[1] === 't' && parts[2] ? decodeURIComponent(parts[2]) : undefined;
    return {
      view: 'kanban',
      chatSelection: null,
      kanbanTaskId: taskId,
    };
  }

  if (first === 'settings') {
    const sub = parts[1] as SettingsTab;
    return {
      view: 'settings',
      chatSelection: null,
      settingsTab: VALID_SETTINGS_TABS.has(sub) ? sub : 'account',
    };
  }

  return { view: first, chatSelection: null };
}

export function buildRouteHash(route: RouteState): string {
  const { view, chatSelection } = route;
  if (view === 'chat') {
    if (chatSelection?.source === 'managed') {
      const sub = normalizeChatSubView(route.chatSubView);
      const base = `#chat/s/${encodeURIComponent(chatSelection.id)}`;
      return sub !== 'chat' ? `${base}/${sub}` : base;
    }
    if (chatSelection?.source === 'local') {
      return `#chat/l/${encodeURIComponent(chatSelection.agentId)}/${encodeURIComponent(chatSelection.id)}`;
    }
    return '#chat';
  }
  if (view === 'kanban') {
    if (route.kanbanWorkspaceId) {
      const base = `#kanban/w/${encodeURIComponent(route.kanbanWorkspaceId)}`;
      if (route.kanbanTaskId) {
        return `${base}/t/${encodeURIComponent(route.kanbanTaskId)}`;
      }
      if (route.kanbanSchedulesOpen) {
        return `${base}/schedules`;
      }
      return base;
    }
    if (route.kanbanTaskId) {
      return `#kanban/t/${encodeURIComponent(route.kanbanTaskId)}`;
    }
    return '#kanban';
  }
  if (view === 'settings') {
    return route.settingsTab && route.settingsTab !== 'account' ? `#settings/${route.settingsTab}` : '#settings';
  }
  return `#${view}`;
}

export function isSameRoute(a: RouteState, b: RouteState): boolean {
  if (a.view !== b.view) return false;
  if (a.view === 'chat') {
    if (!sameChatSelection(a.chatSelection, b.chatSelection)) return false;
    if (a.chatSelection?.source === 'managed') {
      return normalizeChatSubView(a.chatSubView) === normalizeChatSubView(b.chatSubView);
    }
    return true;
  }
  if (a.view === 'settings') {
    return (a.settingsTab || 'account') === (b.settingsTab || 'account');
  }
  if (a.view === 'kanban') {
    return (
      (a.kanbanWorkspaceId || '') === (b.kanbanWorkspaceId || '') &&
      (a.kanbanTaskId || '') === (b.kanbanTaskId || '') &&
      Boolean(a.kanbanSchedulesOpen) === Boolean(b.kanbanSchedulesOpen)
    );
  }
  return true;
}
