import { describe, expect, it } from 'vitest';
import { canReverify, roundFiles } from './reverify';
import type { Round, Ticket } from './types';

const ticket = (extra: Partial<Ticket>): Ticket =>
  ({ id: 1, projectId: 1, kind: 'ticket', title: 't', idea: 'i', status: 'ready', stage: 'fix', agent: 'claude', model: '', effort: '', prototypes: false, fixRounds: 1, spendUsd: 0, spendCapUsd: 0, pr: 7, createdAt: '', updatedAt: '', ...extra }) as Ticket;

describe('canReverify', () => {
  it('offers Re-verify on a ticket in fix with a PR, in any status but done', () => {
    for (const status of ['ready', 'working', 'needs_input', 'waiting', 'backlog', 'failed'] as const) {
      expect(canReverify(ticket({ status }))).toBe(true);
    }
    expect(canReverify(ticket({ status: 'done' }))).toBe(false);
  });
  it('offers it on a ticket that failed at CI or verify', () => {
    expect(canReverify(ticket({ stage: 'ci', status: 'failed' }))).toBe(true);
    expect(canReverify(ticket({ stage: 'verify', status: 'failed' }))).toBe(true);
    expect(canReverify(ticket({ stage: 'ci', status: 'waiting' }))).toBe(false);
    expect(canReverify(ticket({ stage: 'build', status: 'failed' }))).toBe(false);
  });
  it('needs a PR, an open ticket and a ticket (not a job)', () => {
    expect(canReverify(ticket({ pr: undefined }))).toBe(false);
    expect(canReverify(ticket({ wontDoAt: '2026-12-01T00:00:00Z' }))).toBe(false);
    expect(canReverify(ticket({ kind: 'job' }))).toBe(false);
  });
});

describe('roundFiles', () => {
  const round = { ticketId: 1, n: 3, purpose: 'follow_up', stage: 'fix', tree: { title: 'x', questions: [] }, answers: {}, createdAt: '', files: ['p1', 'gone'] } as Round;
  it('names each file from its record and links it as a download', () => {
    const files = roundFiles(round, { p1: { id: 'p1', ticketId: 1, runId: 2, name: '0001-ci.patch', mime: 'text/x-diff', size: 120, createdAt: '' } }, (id) => `/api/artifacts/${id}`);
    expect(files).toEqual([
      { id: 'p1', name: '0001-ci.patch', size: 120, href: '/api/artifacts/p1?download=1' },
      { id: 'gone', name: 'gone', size: undefined, href: '/api/artifacts/gone?download=1' },
    ]);
  });
  it('lists nothing for a round without files', () => {
    expect(roundFiles({ ...round, files: undefined }, undefined, (id) => id)).toEqual([]);
  });
});
