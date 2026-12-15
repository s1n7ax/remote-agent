// The working list: every run working right now, across all projects.

import { workingMs } from './format';
import type { WorkingRun } from './types';

/** The list longest-working first, as of nowMs; a paused run counts the time it worked. */
export function byWorkingTime(list: WorkingRun[], nowMs = Date.now()): WorkingRun[] {
  const ms = new Map(list.map((w) => [w, workingMs(w.run, nowMs) ?? 0]));
  return [...list].sort((a, b) => ms.get(b)! - ms.get(a)! || a.run.id - b.run.id);
}

/** What a row says the run does: its stage, or "job" for a job's run. */
export function workLabel(w: Pick<WorkingRun, 'kind' | 'run'>): string {
  return w.kind === 'job' ? 'job' : w.run.stage;
}
