// The question lane: explore and design runs working on top of the
// parallel-run limit (GLOSSARY.md, docs/adr/0014).

import type { Ticket } from './types';

/** The status note the server gives a ticket whose run works in the question lane. */
export const LANE_NOTE = 'in the question lane';

/** Whether the ticket's run is working in the question lane. */
export function inQuestionLane(t: Pick<Ticket, 'status' | 'statusNote'>): boolean {
  return t.status === 'working' && t.statusNote === LANE_NOTE;
}

/** The tooltip of a run's "question lane" mark. */
export const LANE_TITLE = 'Working on top of the parallel-run limit, so its questions reach you sooner';
