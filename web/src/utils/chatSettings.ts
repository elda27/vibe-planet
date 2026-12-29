import { useEffect, useSyncExternalStore } from 'react';
import {
  ChatInitialScrollPosition,
  UserChatSettings,
  UserSettingsResponse,
  apiFetch,
} from '../api/client';

export const LAST_CHAT_SETTINGS_STORAGE_KEY = 'vp_chat_last_settings';

export interface PermissionModeOption {
  id: string;
  label: string;
  elevated?: boolean;
}

export const PROVIDER_PERMISSION_MODES: Record<string, PermissionModeOption[]> = {
  agy: [
    { id: 'default', label: 'Default' },
    { id: 'auto', label: 'Auto' },
    { id: 'accept-edits', label: 'Accept Edits' },
    { id: 'plan', label: 'Plan' },
    { id: 'bypass', label: 'Bypass Approvals', elevated: true },
  ],
  claude: [
    { id: 'default', label: 'Default' },
    { id: 'acceptEdits', label: 'Accept Edits' },
    { id: 'plan', label: 'Plan' },
    { id: 'auto', label: 'Auto' },
    { id: 'bypass', label: 'Bypass Permissions', elevated: true },
  ],
  codex: [
    { id: 'default', label: 'Default' },
    { id: 'approve-for-me', label: 'Approve for Me' },
    { id: 'workspace-write', label: 'Workspace Write' },
    { id: 'read-only', label: 'Read Only' },
    { id: 'bypass', label: 'Bypass Approvals & Sandbox', elevated: true },
  ],
  copilot: [
    { id: 'default', label: 'Default' },
    { id: 'plan', label: 'Plan' },
    { id: 'bypass', label: 'Bypass Approvals', elevated: true },
    { id: 'autopilot', label: 'Autopilot', elevated: true },
  ],
  opencode: [{ id: 'default', label: 'Default' }],
  shell: [
    { id: 'default', label: 'Immediate' },
    { id: 'ask', label: 'Ask before running' },
  ],
};

export const VALID_CHAT_PROVIDERS = new Set(['agy', 'claude', 'codex', 'opencode', 'copilot', 'shell']);

export interface LastChatSettings {
  agentId: string;
  projectId: string;
  workDir: string;
  provider: string;
  model: string;
  reasoningEffort: string;
  permissionMode: string;
}

export function normalizeChatProvider(provider?: string): string {
  const key = (provider || '').trim().toLowerCase();
  if (key === 'antigravity') return 'agy';
  if (key === 'claude-code') return 'claude';
  if (key === 'github-copilot') return 'copilot';
  return key;
}

export function getPermissionModes(provider?: string): PermissionModeOption[] {
  const key = normalizeChatProvider(provider) || 'shell';
  return PROVIDER_PERMISSION_MODES[key] || [{ id: 'default', label: 'Default' }];
}

export function sanitizePermissionMode(provider: string, mode?: string): string {
  const options = getPermissionModes(provider);
  const trimmed = (mode || '').trim();
  const match = options.find((opt) => opt.id === trimmed);
  return match ? match.id : options[0]?.id || 'default';
}

export function sanitizeLastChatSettings(raw: unknown): LastChatSettings | null {
  if (!raw || typeof raw !== 'object') return null;
  const obj = raw as Record<string, unknown>;
  const provider = normalizeChatProvider(typeof obj.provider === 'string' ? obj.provider : '');
  if (!VALID_CHAT_PROVIDERS.has(provider)) return null;

  const isShell = provider === 'shell';
  return {
    agentId: typeof obj.agentId === 'string' ? obj.agentId.trim() : '',
    projectId: typeof obj.projectId === 'string' ? obj.projectId.trim() : '',
    workDir: typeof obj.workDir === 'string' ? obj.workDir.trim() : '',
    provider,
    model: isShell ? '' : typeof obj.model === 'string' ? obj.model.trim() : '',
    reasoningEffort: isShell ? '' : typeof obj.reasoningEffort === 'string' ? obj.reasoningEffort.trim() : '',
    permissionMode: sanitizePermissionMode(provider, typeof obj.permissionMode === 'string' ? obj.permissionMode : ''),
  };
}

export function readLastChatSettings(): LastChatSettings | null {
  if (typeof window === 'undefined') return null;
  try {
    const raw = window.localStorage.getItem(LAST_CHAT_SETTINGS_STORAGE_KEY);
    if (!raw) return null;
    return sanitizeLastChatSettings(JSON.parse(raw));
  } catch {
    return null;
  }
}

export function saveLastChatSettings(settings: LastChatSettings): LastChatSettings | null {
  const normalized = sanitizeLastChatSettings(settings);
  if (!normalized) return null;
  if (typeof window !== 'undefined') {
    try {
      window.localStorage.setItem(LAST_CHAT_SETTINGS_STORAGE_KEY, JSON.stringify(normalized));
    } catch {
      // ignore storage errors
    }
  }
  return normalized;
}

// ============================================================================
// User Chat Display & Scroll Settings (synced via /api/v1/settings/user)
// ============================================================================

export function defaultUserChatSettings(): UserChatSettings {
  return {
    initial_scroll_position: 'latest_ai_top',
    auto_scroll_on_stream: false,
  };
}

export function normalizeUserChatSettings(raw?: Partial<UserChatSettings> | null): UserChatSettings {
  const def = defaultUserChatSettings();
  if (!raw || typeof raw !== 'object') return def;
  const pos: ChatInitialScrollPosition =
    raw.initial_scroll_position === 'bottom' ? 'bottom' : 'latest_ai_top';
  return {
    initial_scroll_position: pos,
    auto_scroll_on_stream: Boolean(raw.auto_scroll_on_stream),
  };
}

export interface UserChatSettingsState {
  settings: UserChatSettings;
  loaded: boolean;
}

let currentUserChatSettingsState: UserChatSettingsState = {
  settings: defaultUserChatSettings(),
  loaded: false,
};
let inFlightChatSettingsFetch: Promise<UserChatSettings> | null = null;
const chatSettingsListeners = new Set<() => void>();

function emitUserChatSettings() {
  for (const fn of chatSettingsListeners) {
    try {
      fn();
    } catch {
      // ignore listener errors
    }
  }
}

export function subscribeUserChatSettings(listener: () => void): () => void {
  chatSettingsListeners.add(listener);
  return () => {
    chatSettingsListeners.delete(listener);
  };
}

export function getUserChatSettingsStateSnapshot(): UserChatSettingsState {
  return currentUserChatSettingsState;
}

export function getUserChatSettingsSnapshot(): UserChatSettings {
  return currentUserChatSettingsState.settings;
}

export function setUserChatSettingsCache(next?: Partial<UserChatSettings> | null): void {
  currentUserChatSettingsState = {
    settings: normalizeUserChatSettings(next),
    loaded: true,
  };
  emitUserChatSettings();
}

export function resetUserChatSettingsCache(): void {
  currentUserChatSettingsState = {
    settings: defaultUserChatSettings(),
    loaded: false,
  };
  inFlightChatSettingsFetch = null;
  emitUserChatSettings();
}

export async function refreshUserChatSettings(): Promise<UserChatSettings> {
  if (inFlightChatSettingsFetch) {
    return inFlightChatSettingsFetch;
  }
  inFlightChatSettingsFetch = apiFetch<UserSettingsResponse>('/api/v1/settings/user')
    .then((res) => {
      const normalized = normalizeUserChatSettings(res?.chat);
      currentUserChatSettingsState = {
        settings: normalized,
        loaded: true,
      };
      emitUserChatSettings();
      return normalized;
    })
    .catch(() => {
      currentUserChatSettingsState = {
        settings: currentUserChatSettingsState.settings,
        loaded: true,
      };
      emitUserChatSettings();
      return currentUserChatSettingsState.settings;
    })
    .finally(() => {
      inFlightChatSettingsFetch = null;
    });
  return inFlightChatSettingsFetch;
}

export function ensureUserChatSettingsLoaded(): Promise<UserChatSettings> {
  if (currentUserChatSettingsState.loaded) {
    return Promise.resolve(currentUserChatSettingsState.settings);
  }
  return refreshUserChatSettings();
}

export function useUserChatSettingsState(): UserChatSettingsState {
  const snapshot = useSyncExternalStore(
    subscribeUserChatSettings,
    getUserChatSettingsStateSnapshot,
    getUserChatSettingsStateSnapshot
  );

  useEffect(() => {
    if (!currentUserChatSettingsState.loaded) {
      ensureUserChatSettingsLoaded().catch(() => {});
    }
  }, []);

  return snapshot;
}

export function useUserChatSettings(): UserChatSettings {
  return useUserChatSettingsState().settings;
}
