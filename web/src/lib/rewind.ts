import type { Round, TicketDetail } from './types';

/** Reports whether the ticket's build has started (a build run in any state, or a PR): its rounds are then fixed. */
export function buildStarted(d: TicketDetail): boolean {
  return !!d.ticket.pr || d.runs.some((run) => run.stage === 'build');
}

/** Reports whether a submitted round can still be rewound to, so its answers can change. */
export function canRewind(d: TicketDetail, r: Round): boolean {
  if (!r.completedAt || r.purpose === 'spend_cap' || d.ticket.wontDoAt) return false;
  return !buildStarted(d);
}

/** Lists, in the user's words, what rewinding to round r throws away. */
export function rewindLoss(d: TicketDetail, r: Round): string[] {
  const out: string[] = [];
  for (const x of d.rounds.filter((x) => x.n > r.n)) out.push(`Round ${x.n} · ${x.tree.title}${x.completedAt ? ' and its answers' : ''}`);
  if (r.stage === 'explore' || r.stage === 'design') {
    if (d.ticket.requirement) out.push('The requirement draft');
    if (d.ticket.decisions) out.push('The design decisions');
    if (d.prototypes.length) out.push(`${d.prototypes.length} prototypes and their preview`);
  }
  const live = d.runs.find((x) => ['queued', 'running', 'paused'].includes(x.status));
  if (live) out.push(`The ${live.stage} run that is working now (it is stopped)`);
  return out;
}
