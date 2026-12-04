import { describe, expect, it } from 'vitest';
import type { Project } from './types';
import { waitingElsewhere } from './waiting';

const p = (id: number) => ({ id, name: `p${id}` }) as Project;
const state = {
  projects: [p(1), p(2), p(3), p(4)],
  waiting: {
    1: { needs_input: 3 },
    2: { needs_input: 2, failed: 1 },
    3: { in_review: 1 },
    9: { failed: 5 }, // not a listed project
  },
};

describe('waitingElsewhere', () => {
  it('sums each status over the other projects, not the one on screen', () => {
    expect(waitingElsewhere(state, 1)).toEqual({ needs_input: 2, failed: 1, in_review: 1 });
  });
  it('counts every project when none is on screen', () => {
    expect(waitingElsewhere(state, undefined)).toEqual({ needs_input: 5, failed: 1, in_review: 1 });
  });
  it('leaves out statuses with nothing waiting', () => {
    expect(waitingElsewhere(state, 2)).toEqual({ needs_input: 3, in_review: 1 });
    expect(waitingElsewhere({ projects: [p(4)], waiting: {} }, 1)).toEqual({});
    expect(waitingElsewhere(null, 1)).toEqual({});
  });
});
