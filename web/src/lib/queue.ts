import type { Ticket } from './types';

/** How long something has waited since sinceIso, short: "under a minute", "12 min", "2 h 5 min", "3 d 4 h". */
export function waited(sinceIso: string, nowMs = Date.now()): string {
  const min = Math.max(0, Math.floor((nowMs - new Date(sinceIso).getTime()) / 60_000));
  if (min < 1) return 'under a minute';
  if (min < 60) return `${min} min`;
  const h = Math.floor(min / 60);
  if (h < 24) return min % 60 ? `${h} h ${min % 60} min` : `${h} h`;
  const d = Math.floor(h / 24);
  return h % 24 ? `${d} d ${h % 24} h` : `${d} d`;
}

/** A queued ticket's wait reason with its time waited, or undefined when it shows none: it is not in Ready or its run started. */
export function waitNote(t: Pick<Ticket, 'status' | 'wait'>, nowMs = Date.now()): string | undefined {
  if (t.status !== 'ready' || !t.wait) return undefined;
  return `${t.wait.text} · ${waited(t.wait.since, nowMs)}`;
}
