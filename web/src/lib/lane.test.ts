import { describe, expect, it } from 'vitest';
import { inQuestionLane, LANE_NOTE } from './lane';

describe('inQuestionLane', () => {
  it('is true for a working ticket with the lane note', () => {
    expect(inQuestionLane({ status: 'working', statusNote: LANE_NOTE })).toBe(true);
  });
  it('is false for a run in a regular slot', () => {
    expect(inQuestionLane({ status: 'working' })).toBe(false);
    expect(inQuestionLane({ status: 'working', statusNote: 'usage limit reset' })).toBe(false);
  });
  it('is false once the ticket stopped working', () => {
    expect(inQuestionLane({ status: 'needs_input', statusNote: LANE_NOTE })).toBe(false);
  });
});
