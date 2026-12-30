import { useCallback, useEffect, useState } from 'react';

export const PWA_INSTALL_PROMPT_DISMISSED_KEY = 'vp:pwa-install-prompt-dismissed:v1';

export function isPwaInstallPromptDismissed(): boolean {
  if (typeof window === 'undefined') return false;
  try {
    return window.localStorage.getItem(PWA_INSTALL_PROMPT_DISMISSED_KEY) === '1';
  } catch {
    return false;
  }
}

export function markPwaInstallPromptDismissed(): void {
  if (typeof window === 'undefined') return;
  try {
    window.localStorage.setItem(PWA_INSTALL_PROMPT_DISMISSED_KEY, '1');
  } catch {
    // ignore storage errors in private/restricted modes
  }
}

export interface BeforeInstallPromptEvent extends Event {
  readonly platforms: string[];
  readonly userChoice: Promise<{ outcome: 'accepted' | 'dismissed'; platform: string }>;
  prompt(): Promise<void>;
}

export interface PwaInstallState {
  isInstalled: boolean;
  canInstall: boolean;
  isIos: boolean;
}

type Listener = () => void;

let initialized = false;
let deferredPrompt: BeforeInstallPromptEvent | null = null;
let installedOverride = false;
const listeners = new Set<Listener>();

function emitChange(): void {
  for (const fn of Array.from(listeners)) {
    fn();
  }
}

export function isStandalonePwa(): boolean {
  if (typeof window === 'undefined') return false;
  if (installedOverride) return true;
  try {
    if (typeof window.matchMedia === 'function') {
      if (window.matchMedia('(display-mode: standalone)').matches) return true;
      if (window.matchMedia('(display-mode: minimal-ui)').matches) return true;
    }
  } catch {
    // ignore matchMedia errors
  }
  const nav = window.navigator as Navigator & { standalone?: boolean };
  return nav?.standalone === true;
}

export function isIosDevice(): boolean {
  if (typeof navigator === 'undefined') return false;
  const ua = navigator.userAgent || '';
  return /iPhone|iPad|iPod/i.test(ua);
}

function getSnapshot(): PwaInstallState {
  const isInstalled = isStandalonePwa();
  return {
    isInstalled,
    canInstall: !isInstalled && deferredPrompt !== null,
    isIos: isIosDevice(),
  };
}

export async function registerPwaServiceWorker(): Promise<void> {
  if (typeof navigator === 'undefined' || !('serviceWorker' in navigator)) return;
  try {
    const existing = await navigator.serviceWorker.getRegistration('/');
    if (!existing) {
      await navigator.serviceWorker.register('/sw.js', { scope: '/' });
    } else if (typeof existing.update === 'function') {
      existing.update().catch(() => {});
    }
  } catch {
    // Ignore SW registration errors in unsupported/private contexts
  }
}

export function initPwaSupport(): void {
  if (typeof window === 'undefined' || initialized) return;
  initialized = true;

  window.addEventListener('beforeinstallprompt', (event) => {
    const bip = event as BeforeInstallPromptEvent;
    if (typeof bip.prompt !== 'function') return;
    event.preventDefault();
    deferredPrompt = bip;
    emitChange();
  });

  window.addEventListener('appinstalled', () => {
    deferredPrompt = null;
    installedOverride = true;
    emitChange();
  });

  try {
    const mq = window.matchMedia?.('(display-mode: standalone)');
    if (mq && typeof mq.addEventListener === 'function') {
      mq.addEventListener('change', emitChange);
    }
  } catch {
    // ignore
  }

  void registerPwaServiceWorker();
}

export async function promptPwaInstall(): Promise<'accepted' | 'dismissed' | 'unavailable'> {
  if (!deferredPrompt) return 'unavailable';
  const promptEvent = deferredPrompt;
  deferredPrompt = null;
  emitChange();
  try {
    await promptEvent.prompt();
    const choice = await promptEvent.userChoice;
    if (choice?.outcome === 'accepted') {
      return 'accepted';
    }
    return 'dismissed';
  } catch {
    return 'dismissed';
  }
}

export function usePwaInstall(): PwaInstallState & {
  installing: boolean;
  promptInstall: () => Promise<'accepted' | 'dismissed' | 'unavailable'>;
} {
  const [state, setState] = useState<PwaInstallState>(() => getSnapshot());
  const [installing, setInstalling] = useState(false);

  useEffect(() => {
    initPwaSupport();
    const sync = () => setState(getSnapshot());
    listeners.add(sync);
    sync();
    return () => {
      listeners.delete(sync);
    };
  }, []);

  const promptInstall = useCallback(async () => {
    setInstalling(true);
    try {
      return await promptPwaInstall();
    } finally {
      setInstalling(false);
    }
  }, []);

  return {
    ...state,
    installing,
    promptInstall,
  };
}
