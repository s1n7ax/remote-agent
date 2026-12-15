import { describe, expect, it } from 'vitest';
import { inReview, requestImages } from './changes';
import type { ChangeRequest, Status, TicketImage } from './types';

describe('inReview', () => {
  it('is true only for an In review ticket that is not closed', () => {
    expect(inReview({ status: 'in_review' })).toBe(true);
    for (const s of ['backlog', 'needs_input', 'ready', 'working', 'waiting', 'ready_for_testing', 'done', 'failed'] as Status[]) {
      expect(inReview({ status: s })).toBe(false);
    }
    expect(inReview({ status: 'in_review', wontDoAt: '2026-01-01T00:00:00Z' })).toBe(false);
  });
});

describe('requestImages', () => {
  const im = (n: number): TicketImage => ({ n, artifactId: `a${n}`, name: `${n}.png`, mime: 'image/png', size: 1, createdAt: '' });
  const cr = (images: number[]): ChangeRequest => ({ ticketId: 1, n: 1, note: 'x', images, createdAt: '' });
  it('maps numbers to the ticket images, skipping removed ones', () => {
    expect(requestImages(cr([3, 1, 2]), [im(1), im(3)]).map((i) => i.n)).toEqual([3, 1]);
    expect(requestImages(cr([]), [im(1)])).toEqual([]);
  });
});
