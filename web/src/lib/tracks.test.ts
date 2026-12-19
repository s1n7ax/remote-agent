import { describe, expect, it } from 'vitest';
import { glance, glanceable, GROUP_OF, groupBoard, stateText, stopOf, STOPS } from './tracks';
import { STATUSES, WAITING_STATUSES, type Board, type Run, type Status, type Ticket, type WorkingRun } from './types';

const now = Date.parse('2026-12-15T12:00:00Z');
const at = (min: number) => new Date(now + min * 60_000).toISOString();
const t = (id: number, status: Status, more: Partial<Ticket> = {}): Ticket => ({
  id,
  projectId: 1,
  kind: 'ticket',
  title: `t${id}`,
  idea: '',
  status,
  stage: 'build',
  agent: 'claude',
  model: 'opus',
  effort: 'high',
  prototypes: false,
  fixRounds: 0,
  spendUsd: 0,
  spendCapUsd: 0,
  createdAt: at(-60),
  updatedAt: at(-60),
  ...more,
});
const w = (run: Partial<Run>): WorkingRun => ({
  projectId: 1,
  projectName: 'p',
  ticketId: 1,
  title: 't1',
  kind: 'ticket',
  lane: false,
  run: { id: 9, ticketId: 1, stage: 'build', agent: 'claude', model: 'opus', effort: 'high', status: 'running', costUsd: 0, createdAt: at(-60), ...run },
});

describe('groupBoard', () => {
  it('puts every ticket and job of every status in exactly one group, by who acts next', () => {
    const columns = Object.fromEntries(STATUSES.map((s, i) => [s, [t(i + 1, s), t(i + 100, s, { kind: 'job' })]])) as Board['columns'];
    const g = groupBoard({ projectId: 1, columns, doneLimit: 10, olderDone: false });
    const status = (list: Ticket[]) => [...new Set(list.map((x) => x.status))];
    expect(status(g.you)).toEqual(['needs_input', 'in_review', 'failed']);
    expect(status(g.moving)).toEqual(['ready', 'working', 'waiting', 'ready_for_testing']);
    expect(status(g.backlog)).toEqual(['backlog']);
    expect(status(g.done)).toEqual(['done']);
    const all = [...g.you, ...g.moving, ...g.backlog, ...g.done].map((x) => x.id).sort((a, b) => a - b);
    expect(all).toEqual(Object.values(columns).flat().map((x) => x.id).sort((a, b) => a - b));
  });
  it('stops for you exactly the statuses the waiting counts count', () => {
    expect(STATUSES.filter((s) => GROUP_OF[s] === 'you').sort()).toEqual([...WAITING_STATUSES].sort());
  });
  it('takes a missing column or board as empty', () => {
    expect(groupBoard(null)).toEqual({ you: [], moving: [], backlog: [], done: [] });
    const g = groupBoard({ projectId: 1, columns: { failed: [t(1, 'failed')] } as Board['columns'], doneLimit: 10, olderDone: false });
    expect(g.you.map((x) => x.id)).toEqual([1]);
  });
});

describe('stopOf', () => {
  it('lights the stage the ticket stands at', () => {
    expect(STOPS.map((stage) => stopOf({ status: 'working', stage }))).toEqual([0, 1, 2, 3, 4, 5, 6]);
  });
  it('lights nothing in Backlog, or for a stage off the track', () => {
    expect(stopOf({ status: 'backlog', stage: 'explore' })).toBe(-1);
    expect(stopOf({ status: 'done', stage: 'job' })).toBe(-1);
  });
});

describe('stateText', () => {
  it('says the exact status', () => {
    expect(stateText(t(1, 'ready_for_testing'), undefined, now)).toBe('Ready for testing');
    expect(stateText(t(1, 'needs_input'), undefined, now)).toBe('Needs input');
  });
  it('adds how long the run has worked, and that it is paused', () => {
    expect(stateText(t(1, 'working'), w({ startedAt: at(-14) }), now)).toBe('Working · 14m 00s');
    expect(stateText(t(1, 'working'), w({ startedAt: at(-30), status: 'paused', pausedAt: at(-10) }), now)).toBe('Working · paused · 20m 00s');
  });
  it('adds when a waiting ticket resumes and when a scheduled start is due', () => {
    expect(stateText(t(1, 'waiting', { waitUntil: at(120) }), undefined, now)).toBe('Waiting · resumes in 2 hours');
    expect(stateText(t(1, 'backlog', { startAt: at(9 * 60) }), undefined, now)).toBe('Backlog · starts in 9 hours');
  });
});

describe('glance', () => {
  it('takes the first non-blank line, trimmed', () => {
    expect(glance('\n   \n  Running the tests  \nthen the build')).toBe('Running the tests');
    expect(glance('')).toBe('');
  });
  it('cuts a long line by characters, not UTF-16 units', () => {
    expect(glance('é'.repeat(140))).toBe('é'.repeat(140));
    expect(glance('😀'.repeat(141))).toBe('😀'.repeat(140) + '…');
  });
});

describe('glanceable', () => {
  it("leaves out tool output and the user's own messages", () => {
    expect(['text', 'thinking', 'tool_call', 'system', 'error'].every((k) => glanceable(k as never))).toBe(true);
    expect(glanceable('tool_result')).toBe(false);
    expect(glanceable('user')).toBe(false);
  });
});
