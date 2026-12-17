// Board prototype helpers: load one or several projects' boards, keep them
// live, and remember what each working agent last did.

import { api, subscribe } from './api';
import { app } from './app.svelte';
import { errorText, workingMs } from './format';
import { STATUSES, type Board, type EventKind, type Stage, type Status, type Ticket, type WorkingRun } from './types';

/** Who must act next on a ticket in a status. */
export type Turn = 'you' | 'agents' | 'later' | 'done';
export const TURN: Record<Status, Turn> = {
  needs_input: 'you',
  in_review: 'you',
  failed: 'you',
  working: 'agents',
  ready: 'agents',
  waiting: 'agents',
  ready_for_testing: 'agents',
  backlog: 'later',
  done: 'done',
};

/** The /ship stops a ticket passes, in order. */
export const STOPS: Stage[] = ['explore', 'design', 'build', 'ci', 'fix', 'verify', 'merged'];

export interface LiveLine {
  kind: EventKind;
  text: string;
  at: number;
}

/** The one-tap step that unblocks a ticket, if the view offers one. */
export interface Step {
  label: string;
  /** Opens this tab of the ticket instead of calling the API. */
  tab?: string;
  run?: () => Promise<unknown>;
}

export function stepOf(t: Ticket, w: WorkingRun | undefined): Step | null {
  if (t.status === 'needs_input') return { label: 'Answer', tab: 'questions' };
  if (t.status === 'in_review') return { label: 'Review', tab: 'proof' };
  if (t.status === 'failed') return { label: 'Retry', run: () => app.attempt(() => api.retry(t.id), 'Retrying') };
  if (t.status === 'backlog' && !t.startAt) return { label: 'Start', run: () => app.attempt(() => api.start(t.id), 'Started') };
  if (w?.run.status === 'paused') return { label: 'Resume', run: () => app.attempt(() => api.resume(t.id), 'Resumed') };
  return null;
}

function firstLine(s: string): string {
  const l = s.split('\n').find((x) => x.trim()) ?? '';
  return l.length > 140 ? l.slice(0, 140) + '…' : l;
}

export class LiveBoards {
  boards = $state<Record<number, Board>>({});
  error = $state<string | null>(null);
  loaded = $state(false);
  /** Per ticket, the newest lines its runs logged while the view was open (newest last). */
  lines = $state<Record<number, LiveLine[]>>({});
  now = $state(Date.now());
  #ids: () => number[];
  #timer: ReturnType<typeof setTimeout> | undefined;

  constructor(ids: () => number[]) {
    this.#ids = ids;
  }

  load = async (): Promise<void> => {
    const ids = this.#ids();
    try {
      const bs = await Promise.all(ids.map((id) => api.board(id)));
      const next: Record<number, Board> = {};
      bs.forEach((b, i) => (next[ids[i]] = b));
      this.boards = next;
      this.error = null;
      this.loaded = true;
    } catch (e) {
      this.error = errorText(e);
    }
  };

  /** Keeps the boards, the live lines and the clock going; returns the stop function. */
  watch(): () => void {
    const unsub = subscribe((ev) => {
      if (ev.type === 'run_event') {
        const e = ev.data;
        if (e.kind === 'tool_result' || e.kind === 'user') return;
        const list = [...(this.lines[ev.ticketId] ?? []), { kind: e.kind, text: firstLine(e.text), at: Date.parse(e.createdAt) }];
        this.lines[ev.ticketId] = list.slice(-6);
      } else if ((ev.type === 'board' || ev.type === 'ticket') && this.#ids().includes(ev.projectId)) {
        clearTimeout(this.#timer);
        this.#timer = setTimeout(this.load, 250);
      }
    });
    const tick = setInterval(() => (this.now = Date.now()), 1000);
    return () => {
      unsub();
      clearInterval(tick);
      clearTimeout(this.#timer);
    };
  }

  /** Every ticket and job of the loaded boards, in the board's status order. */
  get all(): Ticket[] {
    return Object.values(this.boards).flatMap((b) => STATUSES.flatMap((s) => b.columns[s] ?? []));
  }

  run(t: Ticket): WorkingRun | undefined {
    return app.state?.working.find((w) => w.ticketId === t.id);
  }

  /** How long the ticket's working run has worked, in ms. */
  worked(t: Ticket): number | null {
    const w = this.run(t);
    return w ? (workingMs(w.run, this.now) ?? null) : null;
  }
}
