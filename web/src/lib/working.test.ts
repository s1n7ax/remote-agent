import { describe, expect, it } from 'vitest';
import type { Run, WorkingRun } from './types';
import { byWorkingTime, workLabel } from './working';

const now = Date.parse('2026-12-15T12:00:00Z');
const at = (min: number) => new Date(now - min * 60_000).toISOString();
const w = (id: number, run: Partial<Run>, kind: WorkingRun['kind'] = 'ticket'): WorkingRun => ({
  projectId: 1,
  projectName: 'p',
  ticketId: id,
  title: `t${id}`,
  kind,
  lane: false,
  run: { id, ticketId: id, stage: 'build', agent: 'claude', model: 'opus', effort: 'high', status: 'running', costUsd: 0, createdAt: at(60), ...run },
});

describe('byWorkingTime', () => {
  it('puts the longest-working run first, paused time left out', () => {
    const short = w(1, { startedAt: at(5) });
    const long = w(2, { startedAt: at(30) });
    // Started first, but sat paused for 20 of its 40 minutes.
    const paused = w(3, { startedAt: at(40), status: 'paused', pausedMs: 10 * 60_000, pausedAt: at(10) });
    expect(byWorkingTime([short, paused, long], now).map((x) => x.ticketId)).toEqual([2, 3, 1]);
  });
  it('keeps run order for equal times and does not change the list it got', () => {
    const list = [w(2, { startedAt: at(5) }), w(1, { startedAt: at(5) })];
    expect(byWorkingTime(list, now).map((x) => x.ticketId)).toEqual([1, 2]);
    expect(list.map((x) => x.ticketId)).toEqual([2, 1]);
  });
});

describe('workLabel', () => {
  it('names the stage, or "job" for a job', () => {
    expect(workLabel(w(1, { stage: 'verify' }))).toBe('verify');
    expect(workLabel(w(1, { stage: 'job' }, 'job'))).toBe('job');
  });
});
