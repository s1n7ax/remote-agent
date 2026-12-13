import { describe, expect, it } from 'vitest';
import { duration, workingMs } from './format';

describe('duration', () => {
  it('reads seconds under a minute', () => {
    expect(duration(0)).toBe('0s');
    expect(duration(42_900)).toBe('42s');
    expect(duration(59_999)).toBe('59s');
  });
  it('reads minutes and two-digit seconds under an hour', () => {
    expect(duration(60_000)).toBe('1m 00s');
    expect(duration(192_000)).toBe('3m 12s');
    expect(duration(15 * 60_000)).toBe('15m 00s');
    expect(duration(3_599_000)).toBe('59m 59s');
  });
  it('reads hours and two-digit minutes from an hour up', () => {
    expect(duration(3_600_000)).toBe('1h 00m');
    expect(duration(65 * 60_000 + 30_000)).toBe('1h 05m');
    expect(duration(26 * 3_600_000)).toBe('26h 00m');
  });
  it('never goes negative', () => {
    expect(duration(-5_000)).toBe('0s');
  });
});

describe('workingMs', () => {
  const t0 = Date.parse('2026-12-13T10:00:00Z');
  const at = (min: number) => new Date(t0 + min * 60_000).toISOString();

  it('has none for a run that has not started', () => {
    expect(workingMs({}, t0)).toBeUndefined();
    expect(workingMs({ finishedAt: at(1) }, t0)).toBeUndefined();
  });
  it('is start to end for a finished run', () => {
    expect(workingMs({ startedAt: at(0), finishedAt: at(4) }, t0 + 99e6)).toBe(4 * 60_000);
  });
  it('leaves out paused time: 10 min, 2 h paused, 5 min reads 15m 00s', () => {
    const ms = workingMs({ startedAt: at(0), finishedAt: at(135), pausedMs: 120 * 60_000 }, t0);
    expect(duration(ms!)).toBe('15m 00s');
  });
  it('counts up while running', () => {
    const r = { startedAt: at(0) };
    expect(workingMs(r, t0 + 1000)! - workingMs(r, t0)!).toBe(1000);
  });
  it('stands still while paused', () => {
    const r = { startedAt: at(0), pausedMs: 0, pausedAt: at(10) };
    expect(workingMs(r, t0 + 11 * 60_000)).toBe(10 * 60_000);
    expect(workingMs(r, t0 + 200 * 60_000)).toBe(10 * 60_000);
  });
  it('never goes negative when the clock is behind the server', () => {
    expect(workingMs({ startedAt: at(1) }, t0)).toBe(0);
  });
});
