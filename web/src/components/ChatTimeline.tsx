import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import {
  Bot,
  Brain,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Copy,
  HelpCircle,
  KeyRound,
  Layers,
  ListPlus,
  LogIn,
  Paperclip,
  Send,
  ShieldAlert,
  Sparkles,
  Terminal,
  User as UserIcon,
  Wrench,
  XCircle,
} from 'lucide-react';
import { ChatInitialScrollPosition } from '../api/client';
import { useUserChatSettingsState } from '../utils/chatSettings';
import { isProviderAuthErrorText, providerDisplayName, supportsProviderLogin } from '../utils/providerAuth';
import { ScrollDirection, ScrollDirectionTracker } from '../utils/scrollDirection';
import { MarkdownContent } from './MarkdownContent';

export interface TimelineItem {
  id: number;
  kind: string;
  payload: Record<string, any>;
  created_at?: string;
}

export interface ElicitationOption {
  value: string;
  label: string;
}

export interface ElicitationQuestion {
  key: string;
  question: string;
  description?: string;
  multi_select?: boolean;
  options?: ElicitationOption[];
  allow_other?: boolean;
  other_key?: string;
}

interface Props {
  events: TimelineItem[];
  conversationKey?: string;
  provider?: string;
  isRunning?: boolean;
  initialScrollPosition?: ChatInitialScrollPosition;
  autoScrollOnStream?: boolean;
  onStop?: () => void;
  onRespondPermission?: (
    requestId: string,
    approved: boolean,
    decision?: 'allow_once' | 'allow_always' | 'deny',
    optionId?: string,
    answers?: Record<string, string | string[]>
  ) => void;
  onRequestLogin?: (provider: string) => void;
  onQueueFailedPrompt?: (provider: string) => void;
  hasQueuedPrompt?: boolean;
  onScrollDirection?: (dir: ScrollDirection) => void;
  emptyMessage?: string;
  scrollTestId?: string;
}

interface SingleEntry {
  kind: string;
  key: string;
  text?: string;
  payload: Record<string, any>;
  createdAt?: string;
}

type RenderBlock =
  | { type: 'message'; entry: SingleEntry }
  | { type: 'activity_group'; key: string; items: SingleEntry[] };

const ACTIVITY_KINDS = new Set(['thinking', 'tool_call', 'tool_result', 'system']);

const WORKSPACE_ACTIONS_FENCE_RE = /```\s*(?:vp-workspace-actions|vp-actions)\s*\r?\n[\s\S]*?\r?\n```/g;
const WORKSPACE_ACTIONS_FENCE_TEST_RE = /```\s*(?:vp-workspace-actions|vp-actions)\s*\r?\n[\s\S]*?\r?\n```/;

function stripWorkspaceActionsBlock(text?: string): string {
  if (!text) return '';
  return text.replace(WORKSPACE_ACTIONS_FENCE_RE, '').trim();
}

function isHiddenWorkspaceActionsOnlyMessage(text?: string): boolean {
  if (!text) return false;
  return !stripWorkspaceActionsBlock(text) && WORKSPACE_ACTIONS_FENCE_TEST_RE.test(text);
}

function formatClock(ts?: string): string {
  if (!ts) return '';
  const d = new Date(ts);
  if (Number.isNaN(d.getTime())) return '';
  return d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
}

function formatBytes(n?: number): string {
  if (!n || n <= 0) return '';
  if (n < 1024) return `${n}B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)}KB`;
  return `${(n / (1024 * 1024)).toFixed(1)}MB`;
}

function CollapsibleBlock({
  icon,
  label,
  preview,
  body,
  tone = 'slate',
}: {
  icon: React.ReactNode;
  label: string;
  preview?: string;
  body: string;
  tone?: 'slate' | 'violet' | 'emerald' | 'rose';
}) {
  const [open, setOpen] = useState(false);
  const borderClass =
    tone === 'violet'
      ? 'border-violet-500/25 bg-violet-950/20'
      : tone === 'emerald'
        ? 'border-emerald-500/25 bg-emerald-950/15'
        : tone === 'rose'
          ? 'border-rose-500/30 bg-rose-950/25'
          : 'border-slate-800 bg-slate-900/60';

  return (
    <div className={`rounded-lg border ${borderClass} overflow-hidden text-xs`}>
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="w-full px-2.5 py-1.5 flex items-center gap-2 text-left hover:bg-white/[0.03] transition"
      >
        {open ? (
          <ChevronDown className="w-3.5 h-3.5 text-slate-400 shrink-0" />
        ) : (
          <ChevronRight className="w-3.5 h-3.5 text-slate-400 shrink-0" />
        )}
        <span className="shrink-0">{icon}</span>
        <span className="font-medium text-slate-300 shrink-0">{label}</span>
        {preview && !open && (
          <span className="text-slate-500 font-mono truncate text-[11px] flex-1">{preview}</span>
        )}
      </button>
      {open && (
        <pre className="px-3 py-2 border-t border-slate-800/80 text-[11px] font-mono text-slate-300 whitespace-pre-wrap break-words overflow-x-auto max-h-72 overflow-y-auto bg-slate-950/50">
          {body}
        </pre>
      )}
    </div>
  );
}

/**
 * Collapses consecutive thinking / tool_call / tool_result / system steps
 * into a single compact expandable group (collapsed by default) so long tool
 * traces don't flood the conversation timeline.
 */
function ActivityGroupCard({ items }: { items: SingleEntry[] }) {
  const [expanded, setExpanded] = useState(false);

  const summary = useMemo(() => {
    const tools: string[] = [];
    let thinkCount = 0;
    let toolCount = 0;
    for (const it of items) {
      if (it.kind === 'thinking') thinkCount++;
      if (it.kind === 'tool_call') {
        toolCount++;
        const name = String(it.payload?.tool || 'tool');
        if (!tools.includes(name)) tools.push(name);
      }
    }
    const parts: string[] = [];
    if (toolCount > 0) parts.push(`ツール ${toolCount}回`);
    if (thinkCount > 0) parts.push(`思考 ${thinkCount}回`);
    if (parts.length === 0) parts.push(`システム ${items.length}件`);
    const toolPreview = tools.length > 0 ? tools.slice(0, 3).join(', ') + (tools.length > 3 ? '…' : '') : '';
    return { headline: parts.join('・'), toolPreview };
  }, [items]);

  return (
    <div className="pl-0 sm:pl-9">
      <div className="rounded-xl border border-slate-800/90 bg-slate-900/40 overflow-hidden">
        <button
          type="button"
          onClick={() => setExpanded((v) => !v)}
          className="w-full px-3 py-2 flex items-center gap-2 text-left text-xs hover:bg-slate-900/80 transition"
        >
          {expanded ? (
            <ChevronDown className="w-3.5 h-3.5 text-slate-400 shrink-0" />
          ) : (
            <ChevronRight className="w-3.5 h-3.5 text-slate-400 shrink-0" />
          )}
          <Layers className="w-3.5 h-3.5 text-slate-400 shrink-0" />
          <span className="font-medium text-slate-300 shrink-0">{summary.headline}</span>
          <span className="text-[11px] text-slate-500 font-mono truncate flex-1">
            {summary.toolPreview || `${items.length} steps`}
          </span>
          <span className="text-[10px] px-1.5 py-0.5 rounded bg-slate-800/90 text-slate-400 shrink-0">
            {expanded ? '閉じる' : `${items.length}件`}
          </span>
        </button>

        {expanded && (
          <div className="p-2.5 pt-1.5 border-t border-slate-800/70 space-y-1.5 bg-slate-950/40">
            {items.map((item) => {
              if (item.kind === 'thinking') {
                return (
                  <CollapsibleBlock
                    key={item.key}
                    icon={<Brain className="w-3.5 h-3.5 text-violet-400" />}
                    label="Thinking"
                    preview={(item.text || '').split('\n')[0]}
                    body={item.text || ''}
                    tone="violet"
                  />
                );
              }
              if (item.kind === 'tool_call') {
                const toolName = item.payload?.tool || 'tool';
                const cmd = item.payload?.command || JSON.stringify(item.payload);
                return (
                  <CollapsibleBlock
                    key={item.key}
                    icon={<Wrench className="w-3.5 h-3.5 text-sky-400" />}
                    label={`Tool: ${toolName}`}
                    preview={String(cmd).split('\n')[0]}
                    body={String(cmd)}
                    tone="slate"
                  />
                );
              }
              if (item.kind === 'tool_result') {
                return (
                  <CollapsibleBlock
                    key={item.key}
                    icon={<Terminal className="w-3.5 h-3.5 text-emerald-400" />}
                    label="Tool Result"
                    preview={(item.text || '').split('\n')[0]}
                    body={item.text || ''}
                    tone="emerald"
                  />
                );
              }
              return (
                <div
                  key={item.key}
                  className="px-2.5 py-1 rounded-md bg-slate-900/70 border border-slate-800/70 text-[11px] text-slate-400 flex items-center justify-between gap-2"
                >
                  <span className="break-words">{item.text || JSON.stringify(item.payload)}</span>
                  {item.createdAt && <span className="text-slate-600 shrink-0">{formatClock(item.createdAt)}</span>}
                </div>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}

function ElicitationQuestionCard({
  requestId,
  title,
  prompt,
  tool,
  questions,
  onRespond,
}: {
  requestId: string;
  title: string;
  prompt?: string;
  tool?: string;
  questions: ElicitationQuestion[];
  onRespond?: Props['onRespondPermission'];
}) {
  const [singleValues, setSingleValues] = useState<Record<string, string>>({});
  const [multiValues, setMultiValues] = useState<Record<string, string[]>>({});
  const [otherValues, setOtherValues] = useState<Record<string, string>>({});
  const [submitting, setSubmitting] = useState(false);

  const toggleMulti = (qKey: string, val: string) => {
    setMultiValues((prev) => {
      const cur = prev[qKey] || [];
      const exists = cur.includes(val);
      return {
        ...prev,
        [qKey]: exists ? cur.filter((v) => v !== val) : [...cur, val],
      };
    });
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!onRespond || submitting) return;
    setSubmitting(true);
    const answers: Record<string, string | string[]> = {};
    for (const q of questions) {
      if (q.multi_select) {
        const picked = multiValues[q.key] || [];
        if (picked.length > 0) {
          answers[q.key] = picked;
        }
      } else if ((q.options?.length || 0) > 0) {
        const picked = (singleValues[q.key] || '').trim();
        if (picked) {
          answers[q.key] = picked;
        }
      } else {
        const freeText = (otherValues[q.key] || '').trim();
        if (freeText) {
          answers[q.key] = freeText;
        }
      }
      if (q.other_key) {
        const extra = (otherValues[q.other_key] || '').trim();
        if (extra) {
          answers[q.other_key] = extra;
        }
      }
    }
    try {
      await Promise.resolve(onRespond(requestId, true, 'allow_once', undefined, answers));
    } finally {
      setSubmitting(false);
    }
  };

  const handleSkip = async () => {
    if (!onRespond || submitting) return;
    setSubmitting(true);
    try {
      await Promise.resolve(onRespond(requestId, false, 'deny'));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="pl-0 sm:pl-9">
      <form
        onSubmit={handleSubmit}
        className="p-3.5 rounded-xl bg-sky-500/10 border border-sky-500/40 space-y-3"
      >
        <div className="flex items-center justify-between gap-2 text-sky-200 text-xs font-semibold">
          <span className="inline-flex items-center gap-2 min-w-0">
            <HelpCircle className="w-4 h-4 text-sky-400 shrink-0" />
            <span className="truncate">{title}</span>
          </span>
          {tool && (
            <span className="text-[10px] font-mono px-1.5 py-0.5 rounded bg-sky-500/15 border border-sky-500/30 text-sky-200 shrink-0">
              {tool}
            </span>
          )}
        </div>
        {prompt && questions.length === 0 && (
          <div className="text-xs text-slate-200 whitespace-pre-wrap break-words">{prompt}</div>
        )}
        <div className="space-y-3">
          {questions.map((q, idx) => {
            const opts = Array.isArray(q.options) ? q.options : [];
            const otherFieldKey = q.other_key || q.key;
            return (
              <fieldset
                key={q.key}
                className="rounded-lg bg-slate-950/65 border border-slate-800/90 p-3 space-y-2"
              >
                <legend className="text-xs font-medium text-slate-100 leading-relaxed px-1">
                  {questions.length > 1 ? `${idx + 1}. ` : ''}
                  {q.question}
                  {q.multi_select && (
                    <span className="ml-1.5 text-[10px] font-normal text-sky-300/80">（複数選択可）</span>
                  )}
                </legend>
                {q.description && (
                  <p className="text-[11px] text-slate-400 leading-relaxed">{q.description}</p>
                )}
                {opts.length > 0 && (
                  <div className="space-y-1.5">
                    {opts.map((opt) => {
                      const checked = q.multi_select
                        ? (multiValues[q.key] || []).includes(opt.value)
                        : singleValues[q.key] === opt.value;
                      return (
                        <label
                          key={opt.value}
                          className={`flex items-start gap-2.5 px-2.5 py-2 rounded-lg border text-xs cursor-pointer transition ${
                            checked
                              ? 'bg-sky-500/20 border-sky-400/60 text-sky-50'
                              : 'bg-slate-900/70 border-slate-800 text-slate-200 hover:border-slate-700'
                          }`}
                        >
                          <input
                            type={q.multi_select ? 'checkbox' : 'radio'}
                            name={`elicit-${requestId}-${q.key}`}
                            value={opt.value}
                            checked={checked}
                            onChange={() => {
                              if (q.multi_select) {
                                toggleMulti(q.key, opt.value);
                              } else {
                                setSingleValues((prev) => ({ ...prev, [q.key]: opt.value }));
                              }
                            }}
                            className="mt-0.5 accent-sky-500 shrink-0"
                          />
                          <span className="leading-snug break-words">{opt.label}</span>
                        </label>
                      );
                    })}
                  </div>
                )}
                {(q.allow_other || opts.length === 0) && (
                  <input
                    type="text"
                    value={otherValues[otherFieldKey] || ''}
                    onChange={(e) =>
                      setOtherValues((prev) => ({ ...prev, [otherFieldKey]: e.target.value }))
                    }
                    placeholder={opts.length > 0 ? 'その他（自由入力・任意）' : '回答を入力...'}
                    className="w-full rounded-lg bg-slate-900/90 border border-slate-700/80 px-2.5 py-1.5 text-xs text-slate-100 placeholder:text-slate-500 focus:outline-none focus:border-sky-500"
                  />
                )}
              </fieldset>
            );
          })}
        </div>
        {onRespond && (
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="submit"
              disabled={submitting}
              className="inline-flex items-center gap-1.5 px-3.5 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 disabled:opacity-50 text-white text-xs font-medium transition"
            >
              <Send className="w-3.5 h-3.5" />
              回答を送信
            </button>
            <button
              type="button"
              disabled={submitting}
              onClick={handleSkip}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 disabled:opacity-50 text-slate-300 text-xs font-medium transition"
            >
              <XCircle className="w-3.5 h-3.5" />
              スキップ
            </button>
          </div>
        )}
      </form>
    </div>
  );
}

export function ChatTimeline({
  events,
  conversationKey,
  provider,
  isRunning,
  initialScrollPosition,
  autoScrollOnStream,
  onRespondPermission,
  onRequestLogin,
  onQueueFailedPrompt,
  hasQueuedPrompt,
  onScrollDirection,
  emptyMessage,
  scrollTestId = 'chat-timeline-scroll',
}: Props) {
  const { settings: userChatSettings, loaded: chatSettingsLoaded } = useUserChatSettingsState();
  const resolvedInitialPos = initialScrollPosition ?? userChatSettings.initial_scroll_position;
  const resolvedAutoScroll = autoScrollOnStream ?? userChatSettings.auto_scroll_on_stream;

  const scrollRef = useRef<HTMLDivElement | null>(null);
  const latestAssistantRef = useRef<HTMLDivElement | null>(null);
  const scrollTrackerRef = useRef<ScrollDirectionTracker>(new ScrollDirectionTracker());
  const userScrollingRef = useRef(false);
  const userScrolledRef = useRef(false);
  const isNearBottomRef = useRef(true);
  const initialScrollDoneRef = useRef(false);
  const appliedSettingsLoadedRef = useRef(chatSettingsLoaded);
  const prevConversationKeyRef = useRef<string | undefined>(conversationKey);
  const prevEventsLenRef = useRef(0);
  const [copiedKey, setCopiedKey] = useState<string | null>(null);

  // Detect unresolved permission requests
  const answeredPermIds = useMemo(
    () =>
      new Set(
        events
          .filter((e) => e.kind === 'permission_response')
          .map((e) => e.payload?.request_id)
          .filter((id): id is string => typeof id === 'string' && id.length > 0)
      ),
    [events]
  );

  // Step 1: Merge consecutive stdout/stderr lines
  // Step 2: Collapse consecutive tool/thinking/system activity entries into a single ActivityGroup
  const blocks = useMemo(() => {
    const entries: SingleEntry[] = [];
    for (const ev of events) {
      if (ev.kind === 'permission_response') continue;
      if (
        ev.kind === 'permission_request' &&
        typeof ev.payload?.request_id === 'string' &&
        ev.payload.request_id.length > 0 &&
        answeredPermIds.has(ev.payload.request_id)
      ) {
        continue;
      }
      const text =
        typeof ev.payload?.text === 'string'
          ? ev.payload.text
          : typeof ev.payload?.message === 'string'
            ? ev.payload.message
            : '';

      const prev = entries[entries.length - 1];
      const isDelta = Boolean(ev.payload?.delta);
      if (
        prev &&
        (ev.kind === 'assistant_message' || ev.kind === 'stderr' || (ev.kind === 'thinking' && isDelta)) &&
        prev.kind === ev.kind &&
        typeof prev.text === 'string'
      ) {
        prev.text = isDelta ? prev.text + text : prev.text + '\n' + text;
        if (ev.created_at) prev.createdAt = ev.created_at;
        continue;
      }

      entries.push({
        key: `${ev.id}-${ev.kind}`,
        kind: ev.kind,
        text,
        payload: ev.payload || {},
        createdAt: ev.created_at,
      });
    }

    const out: RenderBlock[] = [];
    for (const entry of entries) {
      if (ACTIVITY_KINDS.has(entry.kind)) {
        const last = out[out.length - 1];
        if (last && last.type === 'activity_group') {
          last.items.push(entry);
        } else {
          out.push({ type: 'activity_group', key: `grp-${entry.key}`, items: [entry] });
        }
      } else {
        out.push({ type: 'message', entry });
      }
    }
    return out;
  }, [events, answeredPermIds]);

  const latestAssistantKey = useMemo(() => {
    for (let i = blocks.length - 1; i >= 0; i--) {
      const b = blocks[i];
      if (b.type === 'message' && b.entry.kind === 'assistant_message') {
        if (!isHiddenWorkspaceActionsOnlyMessage(b.entry.text)) {
          return b.entry.key;
        }
      }
    }
    return null;
  }, [blocks]);

  useLayoutEffect(() => {
    const prevLen = prevEventsLenRef.current;
    prevEventsLenRef.current = events.length;

    const conversationChanged =
      conversationKey !== undefined
        ? conversationKey !== prevConversationKeyRef.current
        : events.length < prevLen;
    if (conversationChanged) {
      prevConversationKeyRef.current = conversationKey;
      initialScrollDoneRef.current = false;
      userScrolledRef.current = false;
      isNearBottomRef.current = true;
      scrollTrackerRef.current.reset();
    }

    // If user settings finish loading after initial render and the user has not
    // scrolled manually yet, re-apply the initial scroll position with their preference.
    if (chatSettingsLoaded && !appliedSettingsLoadedRef.current) {
      appliedSettingsLoadedRef.current = true;
      if (!userScrolledRef.current) {
        initialScrollDoneRef.current = false;
      }
    }

    const el = scrollRef.current;
    if (!el) return;

    if (!initialScrollDoneRef.current) {
      if (blocks.length === 0) return;
      if (resolvedInitialPos === 'latest_ai_top' && latestAssistantRef.current) {
        const containerRect = el.getBoundingClientRect();
        const targetRect = latestAssistantRef.current.getBoundingClientRect();
        const paddingTop = parseFloat(window.getComputedStyle(el).paddingTop) || 0;
        const nextTop = Math.max(0, el.scrollTop + (targetRect.top - containerRect.top) - paddingTop);
        el.scrollTop = nextTop;
      } else {
        el.scrollTop = el.scrollHeight;
      }
      initialScrollDoneRef.current = true;
      const distanceFromBottom = el.scrollHeight - el.scrollTop - el.clientHeight;
      isNearBottomRef.current = distanceFromBottom < 120;
      scrollTrackerRef.current.sync(el);
      return;
    }

    if (resolvedAutoScroll && isNearBottomRef.current) {
      // Follow the reply in this pane before paint. A smooth scroll can still be
      // in flight when the next chunk arrives and look like a manual scroll.
      el.scrollTop = el.scrollHeight;
    }
    scrollTrackerRef.current.sync(el);
  }, [
    conversationKey,
    events,
    blocks.length,
    latestAssistantKey,
    isRunning,
    resolvedInitialPos,
    resolvedAutoScroll,
    chatSettingsLoaded,
  ]);

  const beginUserScroll = () => {
    userScrollingRef.current = true;
    userScrolledRef.current = true;
  };

  const handleScroll = () => {
    const el = scrollRef.current;
    if (!el) return;
    const distanceFromBottom = el.scrollHeight - el.scrollTop - el.clientHeight;
    isNearBottomRef.current = distanceFromBottom < 120;
    if (!onScrollDirection) return;
    // Scroll anchoring and focus changes also fire scroll events. Only a user
    // gesture should move the app bar and the conversation heading below it.
    if (!userScrollingRef.current) {
      scrollTrackerRef.current.sync(el);
      return;
    }
    const dir = scrollTrackerRef.current.update(el);
    if (dir) {
      onScrollDirection(dir);
    }
  };

  const handleCopy = (key: string, text: string) => {
    navigator.clipboard?.writeText(text).then(() => {
      setCopiedKey(key);
      setTimeout(() => setCopiedKey((cur) => (cur === key ? null : cur)), 1500);
    });
  };

  if (blocks.length === 0 && !isRunning) {
    return (
      <div className="flex-1 flex items-center justify-center p-8 text-center text-slate-500 text-sm">
        {emptyMessage || 'メッセージはまだありません。下の入力欄から送信できます。'}
      </div>
    );
  }

  return (
    <div
      ref={scrollRef}
      data-testid={scrollTestId}
      onWheel={beginUserScroll}
      onTouchMove={beginUserScroll}
      onPointerDown={beginUserScroll}
      onKeyDown={beginUserScroll}
      onScroll={handleScroll}
      onScrollEnd={() => { userScrollingRef.current = false; }}
      className="flex-1 overflow-y-auto overflow-x-hidden px-3 sm:px-6 py-4 space-y-3.5"
    >
      <div className="max-w-4xl mx-auto space-y-3.5">
        {blocks.map((block) => {
          if (block.type === 'activity_group') {
            return <ActivityGroupCard key={block.key} items={block.items} />;
          }

          const item = block.entry;
          if (item.kind === 'user_prompt') {
            const atts = Array.isArray(item.payload?.attachments)
              ? (item.payload.attachments as {
                  name: string;
                  mime_type?: string;
                  size?: number;
                  preview_url?: string;
                }[])
              : [];

            return (
              <div key={item.key} className="flex justify-end">
                <div className="max-w-[92%] sm:max-w-[85%] flex items-start gap-2 min-w-0">
                  <div className="min-w-0 rounded-2xl rounded-tr-sm bg-indigo-600/25 border border-indigo-500/40 px-3.5 py-2.5 text-sm text-indigo-50 shadow-sm space-y-2">
                    {atts.length > 0 && (
                      <div className="flex flex-wrap gap-2">
                        {atts.map((a, idx) =>
                          a.preview_url ? (
                            <div
                              key={idx}
                              className="rounded-lg overflow-hidden border border-indigo-400/30 bg-slate-950/60 max-w-[200px]"
                            >
                              <img
                                src={a.preview_url}
                                alt={a.name}
                                className="max-h-36 object-contain w-full bg-slate-950"
                              />
                              <div className="px-2 py-0.5 text-[10px] text-indigo-200 truncate">{a.name}</div>
                            </div>
                          ) : (
                            <span
                              key={idx}
                              className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-indigo-950/60 border border-indigo-400/30 text-[11px] text-indigo-100"
                            >
                              <Paperclip className="w-3 h-3 shrink-0" />
                              <span className="truncate max-w-[160px]">{a.name}</span>
                              {a.size ? <span className="text-indigo-300/70">({formatBytes(a.size)})</span> : null}
                            </span>
                          )
                        )}
                      </div>
                    )}
                    <div className="whitespace-pre-wrap break-words leading-relaxed">{item.text}</div>
                    {item.createdAt && (
                      <div className="text-[10px] text-indigo-300/60 text-right">
                        {formatClock(item.createdAt)}
                      </div>
                    )}
                  </div>
                  <div className="hidden sm:flex w-7 h-7 rounded-full bg-indigo-600/30 border border-indigo-500/40 items-center justify-center text-indigo-300 shrink-0 mt-0.5">
                    <UserIcon className="w-3.5 h-3.5" />
                  </div>
                </div>
              </div>
            );
          }

          if (item.kind === 'assistant_message') {
            if (isHiddenWorkspaceActionsOnlyMessage(item.text)) {
              return null;
            }
            const cleanedText = stripWorkspaceActionsBlock(item.text);
            const displayText = cleanedText || item.text || '';
            const isLatestAssistant = item.key === latestAssistantKey;
            const hasExplicitAuth = blocks.some(
              (b) => b.type === 'message' && b.entry.kind === 'auth_required'
            );
            const showFallbackLogin =
              !hasExplicitAuth &&
              Boolean(onRequestLogin) &&
              Boolean(provider) &&
              isProviderAuthErrorText(provider, displayText);

            return (
              <div
                key={item.key}
                ref={isLatestAssistant ? latestAssistantRef : undefined}
                data-latest-assistant={isLatestAssistant ? 'true' : undefined}
                className="space-y-2"
              >
                <div className="flex items-start gap-2 sm:gap-2.5 group min-w-0">
                  <div className="hidden sm:flex w-7 h-7 rounded-full bg-slate-800 border border-slate-700 items-center justify-center text-emerald-400 shrink-0 mt-0.5">
                    <Bot className="w-3.5 h-3.5" />
                  </div>
                  <div className="min-w-0 flex-1 rounded-2xl rounded-tl-sm bg-slate-900/90 border border-slate-800 px-3.5 sm:px-4 py-2.5 sm:py-3 text-sm text-slate-100">
                    <div className="flex items-center justify-between gap-2 mb-1.5">
                      <span className="text-[11px] font-medium text-slate-400">
                        {provider ? provider : 'Agent'}
                        {item.createdAt && (
                          <span className="ml-2 text-slate-500 font-normal">{formatClock(item.createdAt)}</span>
                        )}
                      </span>
                      <button
                        type="button"
                        onClick={() => handleCopy(item.key, displayText)}
                        className="sm:opacity-0 sm:group-hover:opacity-100 transition inline-flex items-center gap-1 text-[11px] text-slate-400 hover:text-slate-200"
                        title="Copy response"
                      >
                        {copiedKey === item.key ? (
                          <>
                            <Check className="w-3 h-3 text-emerald-400" /> Copied
                          </>
                        ) : (
                          <>
                            <Copy className="w-3 h-3" /> Copy
                          </>
                        )}
                      </button>
                    </div>
                    {provider === 'shell' ? (
                      <div className="whitespace-pre-wrap break-words leading-relaxed font-mono text-xs text-slate-100">
                        {displayText}
                      </div>
                    ) : (
                      <MarkdownContent content={displayText} />
                    )}
                  </div>
                </div>
                {showFallbackLogin && provider && (
                  <div className="pl-0 sm:pl-9">
                    <div className="p-3 rounded-xl bg-amber-500/10 border border-amber-500/35 flex flex-col sm:flex-row sm:items-center justify-between gap-2.5">
                      <div className="flex items-center gap-2 text-xs text-amber-200">
                        <KeyRound className="w-4 h-4 text-amber-400 shrink-0" />
                        <span>ログインエラーを検出しました。UIから認証をやり直せます。</span>
                      </div>
                      <button
                        type="button"
                        onClick={() => onRequestLogin?.(provider)}
                        className="inline-flex items-center justify-center gap-1.5 px-3 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium transition shrink-0"
                      >
                        <LogIn className="w-3.5 h-3.5" />
                        {providerDisplayName(provider)} にログイン
                      </button>
                    </div>
                  </div>
                )}
              </div>
            );
          }

          if (item.kind === 'permission_request') {
            const rawQuestions = Array.isArray(item.payload?.questions)
              ? (item.payload.questions as ElicitationQuestion[])
              : [];
            if (item.payload?.request_kind === 'question' || rawQuestions.length > 0) {
              return (
                <ElicitationQuestionCard
                  key={item.key}
                  requestId={String(item.payload?.request_id || '')}
                  title={String(item.payload?.title || 'エージェントからの確認質問')}
                  prompt={typeof item.payload?.prompt === 'string' ? item.payload.prompt : undefined}
                  tool={typeof item.payload?.tool === 'string' ? item.payload.tool : undefined}
                  questions={rawQuestions}
                  onRespond={onRespondPermission}
                />
              );
            }

            const rawOpts = Array.isArray(item.payload?.options)
              ? (item.payload.options as { id: string; label: string; kind: 'allow_once' | 'allow_always' | 'deny' }[])
              : [];
            const title = item.payload?.title || `Permission Required (${item.payload?.tool || 'agent'})`;
            const body = item.payload?.prompt || item.payload?.command || '';

            return (
              <div key={item.key} className="pl-0 sm:pl-9">
                <div className="p-3.5 rounded-xl bg-amber-500/10 border border-amber-500/40 space-y-2.5">
                  <div className="flex items-center justify-between gap-2 text-amber-300 text-xs font-semibold">
                    <span className="inline-flex items-center gap-2 min-w-0">
                      <ShieldAlert className="w-4 h-4 shrink-0" />
                      <span className="truncate">{title}</span>
                    </span>
                    {item.payload?.tool && (
                      <span className="text-[10px] font-mono px-1.5 py-0.5 rounded bg-amber-500/15 border border-amber-500/30 text-amber-200 shrink-0">
                        {item.payload.tool}
                      </span>
                    )}
                  </div>
                  {item.payload?.work_dir && (
                    <div className="text-[11px] font-mono text-amber-200/70 truncate" title={item.payload.work_dir}>
                      {item.payload.work_dir}
                    </div>
                  )}
                  {body && (
                    <pre className="text-xs font-mono bg-slate-950/80 p-2.5 rounded-lg text-amber-100 overflow-x-auto whitespace-pre-wrap break-words max-h-60 overflow-y-auto">
                      {body}
                    </pre>
                  )}
                  {onRespondPermission && (
                    <div className="flex flex-wrap gap-2">
                      {rawOpts.length > 0 ? (
                        rawOpts.map((opt) => {
                          const approved = opt.kind !== 'deny';
                          const btnClass =
                            opt.kind === 'allow_once'
                              ? 'bg-emerald-600 hover:bg-emerald-500 text-white'
                              : opt.kind === 'allow_always'
                                ? 'bg-indigo-600 hover:bg-indigo-500 text-white'
                                : 'bg-rose-600 hover:bg-rose-500 text-white';
                          return (
                            <button
                              key={opt.id}
                              type="button"
                              onClick={() => onRespondPermission(item.payload.request_id, approved, opt.kind, opt.id)}
                              className={`inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-medium transition ${btnClass}`}
                            >
                              {approved ? <CheckCircle2 className="w-3.5 h-3.5" /> : <XCircle className="w-3.5 h-3.5" />}
                              {opt.label}
                            </button>
                          );
                        })
                      ) : (
                        <>
                          <button
                            type="button"
                            onClick={() => onRespondPermission(item.payload.request_id, true, 'allow_once')}
                            className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-medium transition"
                          >
                            <CheckCircle2 className="w-3.5 h-3.5" /> 許可 (1回)
                          </button>
                          <button
                            type="button"
                            onClick={() => onRespondPermission(item.payload.request_id, true, 'allow_always')}
                            className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium transition"
                          >
                            <CheckCircle2 className="w-3.5 h-3.5" /> セッション中許可
                          </button>
                          <button
                            type="button"
                            onClick={() => onRespondPermission(item.payload.request_id, false, 'deny')}
                            className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-rose-600 hover:bg-rose-500 text-white text-xs font-medium transition"
                          >
                            <XCircle className="w-3.5 h-3.5" /> 拒否
                          </button>
                        </>
                      )}
                    </div>
                  )}
                </div>
              </div>
            );
          }

          if (item.kind === 'auth_required') {
            const authProvider = String(item.payload?.provider || provider || '');
            const canLogin = Boolean(onRequestLogin && supportsProviderLogin(authProvider));
            return (
              <div key={item.key} className="pl-0 sm:pl-9">
                <div className="p-3.5 rounded-xl bg-amber-500/10 border border-amber-500/40 space-y-2.5">
                  <div className="flex items-center gap-2 text-amber-200 text-xs font-semibold">
                    <KeyRound className="w-4 h-4 text-amber-400 shrink-0" />
                    <span>{providerDisplayName(authProvider)} のログインが必要です</span>
                  </div>
                  {item.text && (
                    <div className="text-xs text-amber-100/85 leading-relaxed">{item.text}</div>
                  )}
                  {canLogin && (
                    <div className="flex flex-wrap items-center gap-2 pt-0.5">
                      <button
                        type="button"
                        onClick={() => onRequestLogin?.(authProvider)}
                        className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium transition shadow-sm"
                      >
                        <LogIn className="w-3.5 h-3.5" />
                        UIから {providerDisplayName(authProvider)} にログイン
                      </button>
                      {onQueueFailedPrompt && !hasQueuedPrompt && (
                        <button
                          type="button"
                          onClick={() => onQueueFailedPrompt(authProvider)}
                          className="inline-flex items-center gap-1.5 px-3 py-2 rounded-lg bg-slate-800 hover:bg-slate-700 border border-slate-700 text-slate-200 text-xs font-medium transition"
                        >
                          <ListPlus className="w-3.5 h-3.5 text-amber-400" />
                          失敗した指示をキューに追加
                        </button>
                      )}
                      {hasQueuedPrompt && (
                        <span className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-amber-500/15 border border-amber-500/35 text-amber-200 text-[11px]">
                          <Check className="w-3 h-3 text-amber-400" />
                          キュー保存済み（ログイン後に送信）
                        </span>
                      )}
                    </div>
                  )}
                </div>
              </div>
            );
          }

          if (item.kind === 'workspace_actions') {
            const results = Array.isArray(item.payload?.results)
              ? (item.payload.results as Array<{ type?: string; status?: string; summary?: string; detail?: string }>)
              : [];
            if (results.length === 0) return null;
            return (
              <div key={item.key} className="pl-0 sm:pl-9">
                <div
                  data-testid="workspace-actions-card"
                  className="p-3 rounded-xl bg-indigo-500/10 border border-indigo-500/35 space-y-2 text-xs"
                >
                  <div className="flex items-center gap-1.5 text-indigo-200 font-semibold">
                    <Sparkles className="w-3.5 h-3.5 text-indigo-400 shrink-0" />
                    <span>自動化設定を反映しました</span>
                  </div>
                  <div className="space-y-1.5">
                    {results.map((r, idx) => {
                      const status = r.status || 'applied';
                      return (
                        <div
                          key={idx}
                          className="flex items-start gap-2 px-2.5 py-1.5 rounded-lg bg-slate-950/70 border border-slate-800/80"
                        >
                          {status === 'applied' ? (
                            <CheckCircle2 className="w-3.5 h-3.5 text-emerald-400 shrink-0 mt-0.5" />
                          ) : status === 'rejected' ? (
                            <ShieldAlert className="w-3.5 h-3.5 text-amber-400 shrink-0 mt-0.5" />
                          ) : (
                            <XCircle className="w-3.5 h-3.5 text-rose-400 shrink-0 mt-0.5" />
                          )}
                          <div className="min-w-0 flex-1">
                            <div className="text-slate-100 break-words">{r.summary || r.type}</div>
                            {r.detail && (
                              <div className="text-[11px] text-slate-400 break-words mt-0.5">{r.detail}</div>
                            )}
                          </div>
                        </div>
                      );
                    })}
                  </div>
                </div>
              </div>
            );
          }

          if (item.kind === 'stderr') {
            const hasExplicitAuth = blocks.some(
              (b) => b.type === 'message' && b.entry.kind === 'auth_required'
            );
            const showFallbackLogin =
              !hasExplicitAuth &&
              Boolean(onRequestLogin) &&
              Boolean(provider) &&
              isProviderAuthErrorText(provider, item.text);

            return (
              <div key={item.key} className="pl-0 sm:pl-9 space-y-2">
                <div className="rounded-xl bg-rose-950/50 border border-rose-500/35 px-3.5 py-2.5 text-xs font-mono text-rose-200 whitespace-pre-wrap break-words">
                  {item.text}
                </div>
                {showFallbackLogin && provider && (
                  <div className="p-3 rounded-xl bg-amber-500/10 border border-amber-500/35 flex flex-col sm:flex-row sm:items-center justify-between gap-2.5">
                    <div className="flex items-center gap-2 text-xs text-amber-200">
                      <KeyRound className="w-4 h-4 text-amber-400 shrink-0" />
                      <span>ログインエラーを検出しました。UIから認証をやり直せます。</span>
                    </div>
                    <button
                      type="button"
                      onClick={() => onRequestLogin?.(provider)}
                      className="inline-flex items-center justify-center gap-1.5 px-3 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium transition shrink-0"
                    >
                      <LogIn className="w-3.5 h-3.5" />
                      {providerDisplayName(provider)} にログイン
                    </button>
                  </div>
                )}
              </div>
            );
          }

          return null;
        })}
      </div>
    </div>
  );
}
