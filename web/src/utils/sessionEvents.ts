import { SessionEvent } from '../api/client';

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
