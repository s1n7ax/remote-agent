import { describe, expect, it } from 'vitest';
import { dayTime, plannedNote, progressText } from './plannedWait';
import type { PlannedWait } from './types';

const wait: PlannedWait = { id: 1, ticketId: 1, runId: 1, stage: 'build', reason: 'quota', done: 300, total: 2000, unit: 'songs', handover: '', createdAt: '' };
// Local times, so the test does not depend on the machine's time zone.
const now = new Date(2026, 1, 28, 15, 0).getTime();
const at = (month: number, day: number, h: number) => new Date(2026, month, day, h, 0).toISOString();
const nine = new Date(2026, 1, 1, 9, 0).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' });

describe('progressText', () => {
  it('names what is counted, of the total', () => {
    expect(progressText(wait)).toBe('300 of 2,000 songs done');
  });
  it('leaves out an unknown total and unit', () => {
    expect(progressText({ done: 0 })).toBe('0 done');
    expect(progressText({ done: 1234.5, unit: 'MB' })).toBe('1,234.5 MB done');
  });
});

describe('dayTime', () => {
  it('says today and tomorrow, also across a month', () => {
    expect(dayTime(at(1, 28, 9), now)).toBe(`today ${nine}`);
    expect(dayTime(at(2, 1, 9), now)).toBe(`tomorrow ${nine}`);
  });
  it('gives the date after tomorrow', () => {
    expect(dayTime(at(2, 2, 9), now)).not.toMatch(/today|tomorrow/);
  });
});

describe('plannedNote', () => {
  it('gives the progress and the time', () => {
    expect(plannedNote({ inPlannedWait: true, plannedWait: wait, waitUntil: at(2, 1, 9) }, now)).toBe(`300 of 2,000 songs done, continues tomorrow ${nine}`);
  });
  it('is absent for a usage-limit wait, even with a note from an earlier run', () => {
    expect(plannedNote({ plannedWait: wait, waitUntil: at(2, 1, 9) }, now)).toBeUndefined();
  });
});
