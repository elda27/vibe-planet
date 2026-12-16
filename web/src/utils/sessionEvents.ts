import { LocalHistoryEvent, SessionEvent } from '../api/client';

/**
 * Merges incoming session events into an existing event list for the SAME session,
 * deduplicating by event id and preserving chronological (ascending id) order.
 *
 * This guarantees that a slower non-incremental HTTP fetch can never overwrite
 * fresher real-time WebSocket events (such as a newly arrived permission_request).
 */
export function mergeSessionEvents(prev: SessionEvent[], incoming: SessionEvent[]): SessionEvent[] {
  if (incoming.length === 0) return prev;
  if (prev.length === 0) {
    return incoming.length > 1 ? [...incoming].sort((a, b) => a.id - b.id) : incoming;
  }

  const byId = new Map<number, SessionEvent>();
  for (const ev of prev) {
    byId.set(ev.id, ev);
  }
  let changed = false;
  for (const ev of incoming) {
    if (!byId.has(ev.id)) {
      byId.set(ev.id, ev);
      changed = true;
    }
  }
  if (!changed) return prev;

  return Array.from(byId.values()).sort((a, b) => a.id - b.id);
}

/**
 * Extracts the latest turn (from the last user_prompt onward) after merging
 * an HTTP snapshot with any live WebSocket events already received for the same session.
 */
export function mergeLatestTurnEvents(prev: SessionEvent[], incoming: SessionEvent[]): SessionEvent[] {
  const merged = mergeSessionEvents(prev, incoming);
  if (merged.length === 0) return merged;

  let lastUserIdx = -1;
  for (let i = merged.length - 1; i >= 0; i--) {
    if (merged[i].kind === 'user_prompt') {
      lastUserIdx = i;
      break;
    }
  }
  const turnEvents = lastUserIdx >= 0 ? merged.slice(lastUserIdx) : merged;
  if (
    prev.length === turnEvents.length &&
    prev[0]?.id === turnEvents[0]?.id &&
    prev[prev.length - 1]?.id === turnEvents[turnEvents.length - 1]?.id
  ) {
    return prev;
  }
  return turnEvents;
}

/**
 * Returns true if the event stream contains at least one permission_request
 * without a matching permission_response.
 */
export function hasPendingPermissionRequest(events: SessionEvent[]): boolean {
  const answered = new Set<string>();
  for (const ev of events) {
    if (ev.kind === 'permission_response' && typeof ev.payload?.request_id === 'string' && ev.payload.request_id) {
      answered.add(ev.payload.request_id);
    }
  }
  return events.some((ev) => {
    if (ev.kind !== 'permission_request') return false;
    const reqId = typeof ev.payload?.request_id === 'string' ? ev.payload.request_id : '';
    return !reqId || !answered.has(reqId);
  });
}

export interface CombinedTimelineEvent {
  id: number;
  kind: string;
  payload: Record<string, any>;
  created_at?: string;
}

const LOCAL_LIVE_CLOCK_SKEW_MS = 5_000;
const ATTACHMENT_NOTES_MARKER = '[Attached files saved on host:]';

function extractPromptText(payload?: Record<string, any>): string {
  if (!payload) return '';
  if (typeof payload.text === 'string') return payload.text;
  if (typeof payload.message === 'string') return payload.message;
  return '';
}

function normalizePromptForMatch(raw: string): string {
  const normalized = raw.replace(/\r\n/g, '\n').trim();
  const markerIdx = normalized.indexOf(ATTACHMENT_NOTES_MARKER);
  if (markerIdx !== -1) {
    return normalized.slice(0, markerIdx).trim();
  }
  return normalized;
}

function parseTimestampMs(ts?: string): number {
  if (!ts) return Number.NaN;
  return Date.parse(ts);
}

function turnHasAssistantMessage(
  events: ReadonlyArray<{ kind: string }>,
  userPromptIdx: number
): boolean {
  for (let i = userPromptIdx + 1; i < events.length; i++) {
    if (events[i].kind === 'user_prompt') break;
    if (events[i].kind === 'assistant_message') return true;
  }
  return false;
}

function isSameUserPromptTurn(
  localEvents: LocalHistoryEvent[],
  localUserIdx: number,
  liveEvents: SessionEvent[],
  liveUserIdx: number
): boolean {
  const localEv = localEvents[localUserIdx];
  const liveEv = liveEvents[liveUserIdx];
  const localRaw = extractPromptText(localEv.payload);
  const liveRaw = extractPromptText(liveEv.payload);
  const localNorm = normalizePromptForMatch(localRaw);
  const liveNorm = normalizePromptForMatch(liveRaw);

  if (localNorm !== liveNorm) {
    return false;
  }

  // Attachment-only prompt (empty text): require attachment evidence on both sides
  if (localNorm === '') {
    const liveAtts = Array.isArray(liveEv.payload?.attachments)
      ? (liveEv.payload.attachments as { name?: string }[])
      : [];
    if (liveAtts.length === 0 || !localRaw.includes(ATTACHMENT_NOTES_MARKER)) {
      return false;
    }
    const namedAtts = liveAtts
      .map((a) => (typeof a?.name === 'string' ? a.name.trim() : ''))
      .filter(Boolean);
    if (namedAtts.length > 0 && !namedAtts.some((name) => localRaw.includes(name))) {
      return false;
    }
  }

  const localMs = parseTimestampMs(localEv.created_at);
  const liveMs = parseTimestampMs(liveEv.created_at);
  const localTurnHasAssistant = turnHasAssistantMessage(localEvents, localUserIdx);
  const liveTurnHasAssistant = turnHasAssistantMessage(liveEvents, liveUserIdx);

  if (!Number.isNaN(localMs) && !Number.isNaN(liveMs)) {
    // Disk transcripts record USER_INPUT after Hub persists the live user_prompt
    // (allow minor NTP clock skew between host and hub).
    if (localMs < liveMs - LOCAL_LIVE_CLOCK_SKEW_MS) {
      return false;
    }
    // Rapid-fire identical prompt: if the disk turn started earlier and already has
    // an assistant reply while the live turn does not, keep the earlier completed turn.
    if (localMs < liveMs && localTurnHasAssistant && !liveTurnHasAssistant) {
      return false;
    }
    return true;
  }

  if (localTurnHasAssistant && !liveTurnHasAssistant) {
    return false;
  }
  return true;
}

/**
 * Combines disk-backed local CLI history events with live Vibe Planet session events
 * for the active turn, trimming any overlapping trailing turn from localEvents so
 * providers that flush transcripts in real time (e.g. agy) do not render the in-flight
 * turn twice.
 */
export function combineLocalAndLiveEvents(
  localEvents: LocalHistoryEvent[],
  localLiveEvents: SessionEvent[]
): CombinedTimelineEvent[] {
  let effectiveLocal = localEvents;

  if (localEvents.length > 0 && localLiveEvents.length > 0) {
    let liveFirstUserIdx = -1;
    let liveUserCount = 0;
    for (let i = 0; i < localLiveEvents.length; i++) {
      if (localLiveEvents[i].kind === 'user_prompt') {
        if (liveFirstUserIdx === -1) liveFirstUserIdx = i;
        liveUserCount++;
      }
    }

    if (liveFirstUserIdx !== -1) {
      let checkedLocalUsers = 0;
      for (let i = localEvents.length - 1; i >= 0 && checkedLocalUsers < liveUserCount; i--) {
        if (localEvents[i].kind !== 'user_prompt') continue;
        checkedLocalUsers++;
        if (isSameUserPromptTurn(localEvents, i, localLiveEvents, liveFirstUserIdx)) {
          effectiveLocal = localEvents.slice(0, i);
          break;
        }
      }
    }
  }

  const base: CombinedTimelineEvent[] = effectiveLocal.map((e) => ({
    id: e.id,
    kind: e.kind,
    payload: e.payload,
    created_at: e.created_at,
  }));
  const live: CombinedTimelineEvent[] = localLiveEvents.map((e) => ({
    id: 1_000_000 + e.id,
    kind: e.kind,
    payload: e.payload,
    created_at: e.created_at,
  }));
  return [...base, ...live];
}
