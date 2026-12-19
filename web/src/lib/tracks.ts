// The board's tracks: every ticket is a line through the /ship stages, lit
// where it stands, and the board groups tickets by who must act next.

import { duration, relative, workingMs } from './format';
import { STATUS_LABEL, STATUSES, type Board, type EventKind, type Stage, type Status, type Ticket, type WorkingRun } from './types';

/** The board's groups, in the order it shows them. */
export type Group = 'you' | 'moving' | 'backlog' | 'done';

/** Who must act next on a ticket in each status. */
export const GROUP_OF: Record<Status, Group> = {
  needs_input: 'you',
  in_review: 'you',
  failed: 'you',
  ready: 'moving',
  working: 'moving',
  waiting: 'moving',
  ready_for_testing: 'moving',
  backlog: 'backlog',
  done: 'done',
};

/** The /ship stages a ticket's track passes, in order. */
export const STOPS: Stage[] = ['explore', 'design', 'build', 'ci', 'fix', 'verify', 'merged'];

/** Where a ticket stands on its track: an index into STOPS, or -1 before it starts (Backlog) or off the track. */
export function stopOf(t: Pick<Ticket, 'status' | 'stage'>): number {
  return t.status === 'backlog' ? -1 : STOPS.indexOf(t.stage);
}

/** Each group's tickets and jobs, in the board's status order. */
export function groupBoard(b: Board | null): Record<Group, Ticket[]> {
  const out: Record<Group, Ticket[]> = { you: [], moving: [], backlog: [], done: [] };
  for (const s of STATUSES) out[GROUP_OF[s]].push(...(b?.columns[s] ?? []));
  return out;
}

/** Log lines worth a glance on the board: not a tool's output or the user's own message. */
export function glanceable(kind: EventKind): boolean {
  return kind !== 'tool_result' && kind !== 'user';
}

/** Number of characters of a log line the board shows (the server cuts the working list's lines alike). */
const GLANCE_CHARS = 140;

/** The first non-blank line of a log line, trimmed and cut to GLANCE_CHARS characters. */
export function glance(text: string): string {
  const line = text.split('\n').find((l) => l.trim())?.trim() ?? '';
  const chars = [...line];
  return chars.length > GLANCE_CHARS ? chars.slice(0, GLANCE_CHARS).join('') + '…' : line;
}

/**
 * What a ticket's row says about where it is: its exact status, plus how
 * long its run has worked (and that it is paused), when it resumes after a
 * usage limit, or when a scheduled start is due.
 */
export function stateText(t: Ticket, w: WorkingRun | undefined, nowMs = Date.now()): string {
  const label = STATUS_LABEL[t.status];
  const ms = w ? workingMs(w.run, nowMs) : undefined;
  if (ms !== undefined) return [label, w!.run.status === 'paused' && 'paused', duration(ms)].filter(Boolean).join(' · ');
  if (t.waitUntil) return `${label} · resumes ${relative(t.waitUntil, nowMs)}`;
  if (t.startAt && t.status === 'backlog') return `${label} · starts ${relative(t.startAt, nowMs)}`;
  return label;
}
