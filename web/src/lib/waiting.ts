// Waiting on you: the tickets and jobs in Needs input, In review and Failed.

import { WAITING_STATUSES, type AppState, type WaitingStatus } from './types';

export type WaitingCounts = Partial<Record<WaitingStatus, number>>;

/**
 * Sums each waiting status over every listed project except `exceptId` (the
 * one on screen, whose board shows its own). A status with none is absent.
 */
export function waitingElsewhere(state: Pick<AppState, 'projects' | 'waiting'> | null, exceptId: number | undefined): WaitingCounts {
  const sum: WaitingCounts = {};
  for (const p of state?.projects ?? []) {
    if (p.id === exceptId) continue;
    const c = state?.waiting[p.id] ?? {};
    for (const s of WAITING_STATUSES) if (c[s]) sum[s] = (sum[s] ?? 0) + c[s];
  }
  return sum;
}
