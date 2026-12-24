import { beforeEach, describe, expect, it, vi } from 'vitest';
import { boardPosition, rememberBoard } from './boardPosition';

describe('boardPosition', () => {
  const kept = new Map<string, string>();
  beforeEach(() => {
    kept.clear();
    vi.stubGlobal('sessionStorage', { getItem: (k: string) => kept.get(k) ?? null, setItem: (k: string, v: string) => kept.set(k, v) });
  });

  it('keeps each project its own place', () => {
    rememberBoard(1, { x: 640, y: { in_review: 90 } });
    rememberBoard(2, { x: 0, y: {} });
    expect(boardPosition(1)).toEqual({ x: 640, y: { in_review: 90 } });
    expect(boardPosition(2)).toEqual({ x: 0, y: {} });
    expect(boardPosition(3)).toBeUndefined();
  });
  it('has none when the storage is broken or unavailable', () => {
    kept.set('ra-board/1', '{broken');
    expect(boardPosition(1)).toBeUndefined();
    vi.stubGlobal('sessionStorage', undefined);
    rememberBoard(1, { x: 1, y: {} });
    expect(boardPosition(1)).toBeUndefined();
  });
});
