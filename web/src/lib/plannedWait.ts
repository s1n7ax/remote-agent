import type { PlannedWait, Ticket } from './types';

const number = new Intl.NumberFormat('en-US', { maximumFractionDigits: 6 });

/** How much is done: "300 of 2,000 songs done". */
export function progressText(w: Pick<PlannedWait, 'done' | 'total' | 'unit'>): string {
  const total = w.total === undefined ? '' : ` of ${number.format(w.total)}`;
  return `${number.format(w.done)}${total}${w.unit ? ` ${w.unit}` : ''} done`;
}

/** A local time with its day in words when near: "today 17:00", "tomorrow 09:00", "Mar 4, 09:00". */
export function dayTime(iso: string, nowMs = Date.now()): string {
  const d = new Date(iso);
  const time: Intl.DateTimeFormatOptions = { hour: '2-digit', minute: '2-digit' };
  const day = new Date(nowMs);
  for (const name of ['today', 'tomorrow']) {
    if (d.toDateString() === day.toDateString()) return `${name} ${d.toLocaleTimeString(undefined, time)}`;
    day.setDate(day.getDate() + 1);
  }
  return d.toLocaleString(undefined, { month: 'short', day: 'numeric', ...time });
}

/** What a ticket in a planned wait shows, "300 of 2,000 songs done, continues tomorrow 09:00"; undefined when it is in none. */
export function plannedNote(t: Pick<Ticket, 'inPlannedWait' | 'plannedWait' | 'waitUntil'>, nowMs = Date.now()): string | undefined {
  if (!t.inPlannedWait || !t.plannedWait || !t.waitUntil) return undefined;
  return `${progressText(t.plannedWait)}, continues ${dayTime(t.waitUntil, nowMs)}`;
}
