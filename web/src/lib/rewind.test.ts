import { describe, expect, it } from 'vitest';
import { canRewind, rewindLoss } from './rewind';
import type { Round, Run, Ticket, TicketDetail } from './types';

const round = (n: number, extra: Partial<Round> = {}): Round => ({
  ticketId: 1,
  n,
  purpose: n === 1 ? 'requirement' : 'design',
  stage: n === 1 ? 'design' : 'build',
  tree: { title: `Title ${n}`, questions: [] },
  answers: {},
  completedAt: '2026-12-01T00:00:00Z',
  createdAt: '2026-12-01T00:00:00Z',
  ...extra,
});

const run = (stage: Run['stage'], status: Run['status']): Run => ({ id: 1, ticketId: 1, stage, agent: 'claude', model: '', effort: '', status, costUsd: 0, createdAt: '2026-12-01T00:00:00Z' });

const detail = (extra: { ticket?: Partial<Ticket>; rounds?: Round[]; runs?: Run[]; prototypes?: number } = {}): TicketDetail => ({
  ticket: { id: 1, projectId: 1, kind: 'ticket', title: 't', idea: 'i', status: 'needs_input', stage: 'design', agent: 'claude', model: '', effort: '', prototypes: false, ...extra.ticket } as Ticket,
  rounds: extra.rounds ?? [round(1), round(2, { completedAt: undefined })],
  runs: extra.runs ?? [run('explore', 'succeeded'), run('design', 'succeeded')],
  prototypes: Array.from({ length: extra.prototypes ?? 0 }, (_, i) => ({ name: `p${i}`, branch: `b${i}`, description: '' })) as TicketDetail['prototypes'],
  links: [],
  images: [],
  changeRequests: [],
  editable: false,
});

describe('canRewind', () => {
  it('allows submitted rounds before the build', () => {
    const d = detail();
    expect(canRewind(d, d.rounds[0])).toBe(true);
    expect(canRewind(d, d.rounds[1])).toBe(false); // still open
  });

  it('refuses once a build run exists in any state, or a PR does', () => {
    expect(canRewind(detail({ runs: [run('build', 'stopped')] }), round(1))).toBe(false);
    expect(canRewind(detail({ ticket: { pr: 4 } }), round(1))).toBe(false);
  });

  it('refuses spend-cap rounds and won’t-do tickets', () => {
    expect(canRewind(detail(), round(2, { purpose: 'spend_cap' }))).toBe(false);
    expect(canRewind(detail({ ticket: { wontDoAt: '2026-12-02T00:00:00Z' } }), round(1))).toBe(false);
  });
});

describe('rewindLoss', () => {
  it('names later rounds, the design work and a running run', () => {
    const d = detail({
      ticket: { requirement: 'r', decisions: 'd' },
      rounds: [round(1), round(2), round(3, { purpose: 'spend_cap', completedAt: undefined })],
      runs: [run('design', 'running')],
      prototypes: 2,
    });
    expect(rewindLoss(d, d.rounds[0])).toEqual([
      'Round 2 · Title 2 and its answers',
      'Round 3 · Title 3',
      'The requirement draft',
      'The design decisions',
      '2 prototypes and their preview',
      'The design run that is working now (it is stopped)',
    ]);
  });

  it('keeps the design work when the round resumes the build', () => {
    const d = detail({ ticket: { requirement: 'r', decisions: 'd' }, rounds: [round(1), round(2)], prototypes: 2 });
    expect(rewindLoss(d, d.rounds[1])).toEqual([]);
  });
});
