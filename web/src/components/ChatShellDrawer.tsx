import { useCallback, useEffect, useRef, useState } from 'react';
import {
  ChevronDown,
  ChevronUp,
  ExternalLink,
  GitBranch,
  Maximize2,
  Minimize2,
  PanelRightClose,
  PanelRightOpen,
  Plus,
  Terminal as TerminalIcon,
  X,
} from 'lucide-react';
import { TerminalPane, TerminalStatus } from './TerminalPane';
import { ChatShellTarget, buildChatShellTargetKey } from '../utils/chatShell';
import { useMediaQuery } from '../utils/mediaQuery';

export interface ChatShellTab {
  id: string;
  targetKey: string;
  kind: 'agent' | 'workspace';
  agentId: string;
  workspaceId?: string;
  workDir: string;
  terminalId?: string;
  label: string;
  subtitle: string;
  isWorktree?: boolean;
  status: TerminalStatus;
}

interface Props {
  open: boolean;
  visible?: boolean;
  desktopRightPane?: boolean;
  tabs: ChatShellTab[];
  activeTabId: string;
  currentTarget: ChatShellTarget | null;
  syncGeneration: number;
  onSelectTab: (tabId: string) => void;
  onOpenTarget: (target: ChatShellTarget, opts?: { forceNew?: boolean }) => void;
  onCloseTab: (tabId: string) => void;
  onMinimize: () => void;
  onRestore: () => void;
  onStatusChange: (tabId: string, status: TerminalStatus) => void;
  onTerminalIdChange: (tabId: string, terminalId: string) => void;
  onPopOutToShellPage?: (tab: ChatShellTab) => void;
}

const MIN_RIGHT_WIDTH = 320;
const DEFAULT_RIGHT_WIDTH = 460;

function readInitialRightWidth(): number {
  if (typeof window === 'undefined') return DEFAULT_RIGHT_WIDTH;
  return Math.min(Math.max(Math.round(window.innerWidth * 0.36), 380), 560);
}

function statusDotClass(status: TerminalStatus): string {
  switch (status) {
    case 'connected':
      return 'bg-emerald-400';
    case 'connecting':
    case 'reconnecting':
      return 'bg-amber-400 animate-pulse';
    case 'detached':
      return 'bg-sky-400';
    default:
      return 'bg-rose-400';
  }
}

export function ChatShellDrawer({
  open,
  visible = true,
  desktopRightPane,
  tabs,
  activeTabId,
  currentTarget,
  syncGeneration,
  onSelectTab,
  onOpenTarget,
  onCloseTab,
  onMinimize,
  onRestore,
  onStatusChange,
  onTerminalIdChange,
  onPopOutToShellPage,
}: Props) {
  const detectedDesktopRight = useMediaQuery('(min-width: 1024px)');
  const isRightPane = desktopRightPane ?? detectedDesktopRight;

  const [rightWidth, setRightWidth] = useState<number>(readInitialRightWidth);
  const [expanded, setExpanded] = useState(false);
  const [mobileSheetHeight, setMobileSheetHeight] = useState<number | null>(null);
  const [softKeyboardOpen, setSoftKeyboardOpen] = useState(false);
  const dragStateRef = useRef<{ startX: number; startWidth: number } | null>(null);

  const activeTab = tabs.find((t) => t.id === activeTabId) || tabs[0] || null;
  const currentTargetKey = currentTarget ? buildChatShellTargetKey(currentTarget) : '';
  const showQuickOpenCurrentTarget = Boolean(
    currentTarget &&
      currentTarget.agentOnline &&
      activeTab &&
      currentTargetKey !== activeTab.targetKey &&
      !tabs.some((t) => t.targetKey === currentTargetKey)
  );

  // Track mobile virtual keyboard height so the bottom sheet stays docked right above it
  useEffect(() => {
    if (isRightPane || !open || !visible) {
      setMobileSheetHeight(null);
      setSoftKeyboardOpen(false);
      return;
    }
    const vv = window.visualViewport;
    if (!vv) return;
    const syncViewport = () => {
      const kbOpen = vv.height < window.innerHeight - 80;
      setSoftKeyboardOpen(kbOpen);
      if (kbOpen) {
        setMobileSheetHeight(Math.max(220, Math.floor(vv.height - 12)));
      } else {
        setMobileSheetHeight(null);
      }
    };
    syncViewport();
    vv.addEventListener('resize', syncViewport);
    vv.addEventListener('scroll', syncViewport);
    return () => {
      vv.removeEventListener('resize', syncViewport);
      vv.removeEventListener('scroll', syncViewport);
    };
  }, [isRightPane, open, visible]);

  // Desktop left-edge horizontal drag resize handle
  const handleResizePointerDown = useCallback(
    (e: React.PointerEvent<HTMLDivElement>) => {
      if (!isRightPane) return;
      e.preventDefault();
      setExpanded(false);
      dragStateRef.current = { startX: e.clientX, startWidth: rightWidth };
      const maxW = Math.max(420, Math.floor(window.innerWidth - 360));
      const onMove = (ev: PointerEvent) => {
        if (!dragStateRef.current) return;
        const delta = dragStateRef.current.startX - ev.clientX;
        const next = Math.max(MIN_RIGHT_WIDTH, Math.min(maxW, dragStateRef.current.startWidth + delta));
        setRightWidth(next);
      };
      const onUp = () => {
        dragStateRef.current = null;
        window.removeEventListener('pointermove', onMove);
        window.removeEventListener('pointerup', onUp);
      };
      window.addEventListener('pointermove', onMove);
      window.addEventListener('pointerup', onUp);
    },
    [isRightPane, rightWidth]
  );

  if (tabs.length === 0) {
    return null;
  }

  const isDrawerShown = visible && open;
  const isMinimizedBarShown = visible && !open;

  const handleOpenAnotherTab = () => {
    if (currentTarget?.agentOnline) {
      onOpenTarget(currentTarget, { forceNew: true });
      return;
    }
    if (activeTab) {
      onOpenTarget(
        {
          kind: activeTab.kind,
          agentId: activeTab.agentId,
          workspaceId: activeTab.workspaceId,
          workDir: activeTab.workDir,
          label: activeTab.label,
          subtitle: activeTab.subtitle,
          isWorktree: activeTab.isWorktree,
          agentOnline: true,
        },
        { forceNew: true }
      );
    }
  };

  return (
    <>
      {/* Minimized trigger: slim right-edge rail on desktop, 1-line bottom bar on narrow/mobile */}
      {isMinimizedBarShown && activeTab && (
        isRightPane ? (
          <aside
            data-testid="chat-shell-minimized-bar"
            aria-label="最小化中の Shell"
            className="shrink-0 w-11 h-full border-l border-slate-800 bg-slate-950/95 flex flex-col items-center justify-between py-2.5 gap-2"
          >
            <div className="flex flex-col items-center gap-2 min-h-0">
              <button
                type="button"
                onClick={onRestore}
                className="relative p-2 rounded-lg bg-indigo-600/20 hover:bg-indigo-600/35 border border-indigo-500/40 text-indigo-200 transition"
                title={`Shell を開く (${activeTab.label})`}
                aria-label={`Shell を開く (${activeTab.label})`}
              >
                <PanelRightOpen className="w-4 h-4" />
                <span
                  className={`absolute -top-0.5 -right-0.5 w-2 h-2 rounded-full ring-2 ring-slate-950 ${statusDotClass(activeTab.status)}`}
                />
              </button>
              {tabs.length > 1 && (
                <span className="px-1.5 py-0.2 rounded-full bg-slate-800 border border-slate-700 text-slate-300 text-[10px] font-mono">
                  {tabs.length}
                </span>
              )}
              <button
                type="button"
                onClick={onRestore}
                title={activeTab.subtitle || activeTab.label}
                className="flex-1 min-h-0 py-1 px-1 flex items-center justify-center text-[11px] font-mono text-slate-400 hover:text-slate-100 transition overflow-hidden"
              >
                <span className="[writing-mode:vertical-rl] truncate max-h-48">
                  {activeTab.label}
                </span>
              </button>
            </div>

            <div className="flex flex-col items-center gap-1.5 shrink-0">
              {onPopOutToShellPage && (
                <button
                  type="button"
                  onClick={() => onPopOutToShellPage(activeTab)}
                  className="p-1.5 rounded-lg bg-slate-900 hover:bg-slate-800 border border-slate-800 text-slate-400 hover:text-white transition"
                  title="Shell タブで開く"
                  aria-label="Shell タブで開く"
                >
                  <ExternalLink className="w-3.5 h-3.5" />
                </button>
              )}
              <button
                type="button"
                onClick={() => onCloseTab(activeTab.id)}
                className="p-1.5 rounded-lg hover:bg-rose-500/15 text-slate-500 hover:text-rose-300 transition"
                title="このシェルを終了"
                aria-label="このシェルを終了"
              >
                <X className="w-3.5 h-3.5" />
              </button>
            </div>
          </aside>
        ) : (
          <div
            data-testid="chat-shell-minimized-bar"
            className="shrink-0 border-t border-slate-800/90 bg-slate-900/90 px-2.5 sm:px-4 py-1.5"
          >
            <div className="max-w-4xl mx-auto flex items-center justify-between gap-2">
              <button
                type="button"
                onClick={onRestore}
                className="flex-1 min-w-0 flex items-center gap-2 text-left text-xs text-slate-200 hover:text-white transition"
                title="Shell パネルを再表示"
              >
                <span className={`w-2 h-2 rounded-full shrink-0 ${statusDotClass(activeTab.status)}`} />
                {activeTab.isWorktree || activeTab.kind === 'workspace' ? (
                  <GitBranch className="w-3.5 h-3.5 text-indigo-400 shrink-0" />
                ) : (
                  <TerminalIcon className="w-3.5 h-3.5 text-indigo-400 shrink-0" />
                )}
                <span className="font-mono font-medium truncate">{activeTab.label}</span>
                {tabs.length > 1 && (
                  <span className="px-1.5 py-0.2 rounded-full bg-indigo-500/20 border border-indigo-500/35 text-indigo-200 text-[10px] font-mono shrink-0">
                    {tabs.length}
                  </span>
                )}
                {activeTab.subtitle && (
                  <span className="hidden sm:inline font-mono text-[11px] text-slate-500 truncate">
                    {activeTab.subtitle}
                  </span>
                )}
              </button>
              <div className="flex items-center gap-1 shrink-0">
                {onPopOutToShellPage && (
                  <button
                    type="button"
                    onClick={() => onPopOutToShellPage(activeTab)}
                    className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-slate-800 hover:bg-slate-700 border border-slate-700 text-[11px] text-slate-300 hover:text-white transition"
                    title="Shell タブで開く"
                  >
                    <ExternalLink className="w-3 h-3" />
                    <span className="hidden sm:inline">Shellタブ</span>
                  </button>
                )}
                <button
                  type="button"
                  onClick={onRestore}
                  className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-indigo-600/20 hover:bg-indigo-600/35 border border-indigo-500/40 text-indigo-200 text-[11px] font-medium transition"
                  title="Shell を開く"
                >
                  <ChevronUp className="w-3.5 h-3.5" />
                  <span>開く</span>
                </button>
                <button
                  type="button"
                  onClick={() => onCloseTab(activeTab.id)}
                  className="p-1 rounded-md hover:bg-rose-500/15 text-slate-400 hover:text-rose-300 transition"
                  title="このシェルを終了"
                  aria-label="このシェルを終了"
                >
                  <X className="w-3.5 h-3.5" />
                </button>
              </div>
            </div>
          </div>
        )
      )}

      {/* Mobile / narrow backdrop (tapping minimizes without killing the running PTY) */}
      {isDrawerShown && !isRightPane && (
        <div
          className="fixed inset-0 z-40 bg-black/65 backdrop-blur-[2px]"
          onClick={onMinimize}
          aria-hidden="true"
        />
      )}

      {/* Single persistent container for TerminalPanes so minimizing/resizing never drops PTY connections */}
      <div
        data-testid="chat-shell-drawer"
        data-layout={isRightPane ? 'right' : 'sheet'}
        role={isDrawerShown && !isRightPane ? 'dialog' : undefined}
        aria-modal={isDrawerShown && !isRightPane ? true : undefined}
        aria-label="チャット Shell"
        style={
          !isDrawerShown
            ? undefined
            : isRightPane
              ? { width: expanded ? 'min(54vw, calc(100% - 360px))' : `${rightWidth}px` }
              : mobileSheetHeight !== null
                ? { height: `${mobileSheetHeight}px` }
                : { height: '78dvh' }
        }
        className={
          !isDrawerShown
            ? 'hidden'
            : isRightPane
              ? 'shrink-0 h-full flex flex-row border-l border-slate-800 bg-slate-950 overflow-hidden'
              : 'fixed inset-x-0 bottom-0 z-50 flex flex-col rounded-t-2xl bg-slate-950 border-t border-slate-700/90 shadow-2xl overflow-hidden'
        }
      >
        {/* Desktop left-edge drag-to-resize handle */}
        {isRightPane && (
          <div
            onPointerDown={handleResizePointerDown}
            onDoubleClick={() => setExpanded((v) => !v)}
            title="ドラッグして幅を調整（ダブルクリックで拡大/復元）"
            className="w-1.5 h-full cursor-col-resize bg-slate-900/90 hover:bg-indigo-500/50 transition-colors flex items-center justify-center shrink-0 group"
          >
            <span className="h-10 w-0.5 rounded-full bg-slate-700 group-hover:bg-indigo-300 transition-colors" />
          </div>
        )}

        <div className="flex-1 flex flex-col min-w-0 min-h-0 overflow-hidden">
          {/* Mobile grab handle */}
          {!isRightPane && (
            <div className="pt-1.5 pb-0.5 flex justify-center shrink-0 bg-slate-950">
              <span className="w-10 h-1 rounded-full bg-slate-700" />
            </div>
          )}

          {/* Slim Drawer Tab Bar & Controls */}
          <div className="flex items-center justify-between gap-1.5 px-2 py-1.5 bg-slate-950 border-b border-slate-800/90 shrink-0">
            <div className="flex items-center gap-1 overflow-x-auto no-scrollbar flex-1 min-w-0">
              {tabs.map((tab) => {
                const isActive = tab.id === activeTab?.id;
                return (
                  <div
                    key={tab.id}
                    onClick={() => onSelectTab(tab.id)}
                    title={tab.subtitle || tab.label}
                    className={`group inline-flex items-center gap-1.5 pl-2 pr-1 py-1 rounded-lg border text-xs cursor-pointer transition shrink-0 max-w-[175px] xl:max-w-[210px] ${
                      isActive
                        ? 'bg-slate-900 border-indigo-500/60 text-white shadow-sm'
                        : 'bg-slate-900/40 border-slate-800/80 text-slate-400 hover:text-slate-200 hover:border-slate-700'
                    }`}
                  >
                    <span className={`w-1.5 h-1.5 rounded-full shrink-0 ${statusDotClass(tab.status)}`} />
                    {tab.isWorktree || tab.kind === 'workspace' ? (
                      <GitBranch className="w-3 h-3 text-indigo-400 shrink-0" />
                    ) : (
                      <TerminalIcon className="w-3 h-3 text-indigo-400 shrink-0" />
                    )}
                    <span className="font-mono text-[11px] truncate">{tab.label}</span>
                    <button
                      type="button"
                      data-testid="chat-shell-close-tab"
                      onClick={(e) => {
                        e.stopPropagation();
                        onCloseTab(tab.id);
                      }}
                      className="p-0.5 rounded hover:bg-slate-800 text-slate-500 hover:text-rose-300 shrink-0"
                      title="シェルを終了して閉じる"
                      aria-label="シェルを終了して閉じる"
                    >
                      <X className="w-3 h-3" />
                    </button>
                  </div>
                );
              })}

              {showQuickOpenCurrentTarget && currentTarget && (
                <button
                  type="button"
                  data-testid="chat-shell-open-current-target"
                  onClick={() => onOpenTarget(currentTarget)}
                  className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-emerald-600/15 hover:bg-emerald-600/30 border border-emerald-500/40 text-emerald-200 text-[11px] font-medium shrink-0 transition"
                  title={`開いているディレクトリで Shell を開く: ${currentTarget.subtitle}`}
                >
                  <Plus className="w-3 h-3" />
                  <span className="truncate max-w-[120px]">{currentTarget.label}</span>
                </button>
              )}

              <button
                type="button"
                data-testid="chat-shell-new-tab"
                onClick={handleOpenAnotherTab}
                className="inline-flex items-center justify-center p-1 rounded-lg bg-indigo-600/20 hover:bg-indigo-600/35 border border-indigo-500/40 text-indigo-200 shrink-0 transition"
                title="新しいシェルタブを開く"
                aria-label="新しいシェルタブを開く"
              >
                <Plus className="w-3.5 h-3.5" />
              </button>
            </div>

            <div className="flex items-center gap-1 shrink-0">
              {onPopOutToShellPage && activeTab && (
                <button
                  type="button"
                  data-testid="chat-shell-popout"
                  onClick={() => onPopOutToShellPage(activeTab)}
                  className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-slate-900 hover:bg-slate-800 border border-slate-800 text-slate-300 hover:text-white text-[11px] transition"
                  title="現在のシェル接続を維持したまま Shell タブで開く"
                >
                  <ExternalLink className="w-3 h-3 text-indigo-400" />
                  <span className="hidden xl:inline">Shellタブで開く</span>
                </button>
              )}
              {isRightPane && (
                <button
                  type="button"
                  onClick={() => setExpanded((v) => !v)}
                  className="p-1.5 rounded-lg bg-slate-900 hover:bg-slate-800 border border-slate-800 text-slate-400 hover:text-white transition"
                  title={expanded ? '元の幅に戻す' : 'パネルを広く表示'}
                  aria-label={expanded ? '元の幅に戻す' : 'パネルを広く表示'}
                >
                  {expanded ? <Minimize2 className="w-3.5 h-3.5" /> : <Maximize2 className="w-3.5 h-3.5" />}
                </button>
              )}
              <button
                type="button"
                data-testid="chat-shell-minimize"
                onClick={onMinimize}
                className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-slate-900 hover:bg-slate-800 border border-slate-800 text-slate-300 hover:text-white text-[11px] transition"
                title={isRightPane ? 'シェルを維持したまま右端へ折りたたむ' : 'シェルを維持したまま折りたたむ'}
                aria-label="シェルを維持したまま折りたたむ"
              >
                {isRightPane ? (
                  <PanelRightClose className="w-3.5 h-3.5" />
                ) : (
                  <ChevronDown className="w-3.5 h-3.5" />
                )}
                <span className="hidden xl:inline">最小化</span>
              </button>
            </div>
          </div>

          {/* Live Terminal Stack */}
          <div className="flex-1 flex flex-col min-h-0 overflow-hidden p-1 sm:p-1.5">
            {tabs.map((tab) => {
              const isActive = tab.id === activeTab?.id;
              return (
                <div
                  key={tab.id}
                  className={isActive ? 'flex-1 flex flex-col min-h-0' : 'hidden'}
                >
                  <TerminalPane
                    workspaceId={tab.kind === 'workspace' ? tab.workspaceId : undefined}
                    agentId={tab.kind === 'agent' ? tab.agentId : undefined}
                    workDir={tab.workDir || undefined}
                    terminalId={tab.terminalId}
                    persist
                    syncGeneration={syncGeneration}
                    title={tab.label}
                    subtitle={tab.subtitle}
                    active={isDrawerShown && isActive}
                    softKeyboardOpen={softKeyboardOpen}
                    onStatusChange={(st) => onStatusChange(tab.id, st)}
                    onTerminalIdChange={(tid) => onTerminalIdChange(tab.id, tid)}
                  />
                </div>
              );
            })}
          </div>
        </div>
      </div>
    </>
  );
}
