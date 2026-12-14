const rtf = new Intl.RelativeTimeFormat(undefined, { numeric: 'auto' });

/** "in 2 h", "5 min ago". */
export function relative(iso: string | undefined, nowMs = Date.now()): string {
  if (!iso) return '';
  const diff = (new Date(iso).getTime() - nowMs) / 1000;
  const abs = Math.abs(diff);
  if (abs < 45) return diff >= 0 ? 'in a moment' : 'just now';
  if (abs < 3600) return rtf.format(Math.round(diff / 60), 'minute');
  if (abs < 86400) return rtf.format(Math.round(diff / 3600), 'hour');
  return rtf.format(Math.round(diff / 86400), 'day');
}

/** Short local time, with the date when not today. */
export function clock(iso: string | undefined): string {
  if (!iso) return '';
  const d = new Date(iso);
  const today = new Date().toDateString() === d.toDateString();
  return d.toLocaleString(undefined, today ? { hour: '2-digit', minute: '2-digit' } : { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' });
}

/** Value for <input type="datetime-local"> from an ISO string. */
export function toLocalInput(iso: string | undefined): string {
  const d = iso ? new Date(iso) : new Date(Date.now() + 3600_000);
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/** A run's working time, short: "42s", "3m 12s", "1h 05m". */
export function duration(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000));
  const pad = (n: number) => String(n).padStart(2, '0');
  if (s < 60) return `${s}s`;
  if (s < 3600) return `${Math.floor(s / 60)}m ${pad(s % 60)}s`;
  return `${Math.floor(s / 3600)}h ${pad(Math.floor((s % 3600) / 60))}m`;
}

/**
 * A run's working time in ms: from its start to its end (or nowMs while it is
 * live), less the time it sat paused, a pause still open included. Undefined
 * for a run that has not started.
 */
export function workingMs(
  r: { startedAt?: string; finishedAt?: string; pausedMs?: number; pausedAt?: string },
  nowMs = Date.now(),
): number | undefined {
  if (!r.startedAt) return undefined;
  const end = r.finishedAt ? new Date(r.finishedAt).getTime() : nowMs;
  const open = r.pausedAt && !r.finishedAt ? Math.max(0, end - new Date(r.pausedAt).getTime()) : 0;
  return Math.max(0, end - new Date(r.startedAt).getTime() - (r.pausedMs ?? 0) - open);
}

export function usd(n: number): string {
  return `$${n.toFixed(2)}`;
}

export function errorText(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}

/**
 * Names a ticket the way the user sees it: "#12" by its issue, or "ticket 5"
 * by its id when it has no issue. Takes a ticket or a link (whose `ticketId`
 * is the linked ticket's id).
 */
export function ticketRef(x: { issue?: number; id?: number; ticketId?: number }): string {
  return x.issue ? `#${x.issue}` : `ticket ${x.ticketId ?? x.id}`;
}
