import { describe, expect, it } from 'vitest';
import { waited, waitNote } from './queue';

const t0 = Date.parse('2026-12-19T10:00:00Z');
const ago = (min: number) => new Date(t0 - min * 60_000).toISOString();

describe('waited', () => {
  it('reads under a minute, then minutes', () => {
    expect(waited(ago(0), t0)).toBe('under a minute');
    expect(waited(ago(1), t0)).toBe('1 min');
    expect(waited(ago(59), t0)).toBe('59 min');
  });
  it('reads hours and minutes, then days and hours', () => {
    expect(waited(ago(60), t0)).toBe('1 h');
    expect(waited(ago(125), t0)).toBe('2 h 5 min');
    expect(waited(ago(24 * 60), t0)).toBe('1 d');
    expect(waited(ago(76 * 60 + 30), t0)).toBe('3 d 4 h');
  });
  it('never goes negative', () => {
    expect(waited(ago(-5), t0)).toBe('under a minute');
  });
});

describe('waitNote', () => {
  const wait = { text: 'waiting for the browser (#108 is verifying)', since: ago(12) };
  it('adds the time waited to the reason', () => {
    expect(waitNote({ status: 'ready', wait }, t0)).toBe('waiting for the browser (#108 is verifying) · 12 min');
  });
  it('counts up as time passes', () => {
    expect(waitNote({ status: 'ready', wait }, t0 + 3 * 60_000)).toBe('waiting for the browser (#108 is verifying) · 15 min');
  });
  it('shows nothing without a reason or outside Ready', () => {
    expect(waitNote({ status: 'ready' }, t0)).toBeUndefined();
    expect(waitNote({ status: 'working', wait }, t0)).toBeUndefined();
  });
});
