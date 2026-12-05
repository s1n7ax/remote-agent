import { describe, expect, it } from 'vitest';
import { summaryParts } from './summary';
import type { TicketLink } from './types';

const link = (kind: TicketLink['kind'], ticketId: number, issue?: number): TicketLink => ({ id: ticketId, kind, ticketId, title: 't', issue });

describe('summaryParts', () => {
  it('names the agent, model and effort only when there are no links or images', () => {
    expect(summaryParts('Claude', 'Opus', 'medium', [], 0)).toEqual(['Claude', 'Opus', 'medium']);
  });

  it('groups the links by kind, in a fixed order, and counts the images', () => {
    const links = [link('related', 9, 9), link('depends_on', 12, 12), link('blocks', 14, 14), link('depends_on', 3)];
    expect(summaryParts('Claude', 'Opus', 'medium', links, 2)).toEqual([
      'Claude',
      'Opus',
      'medium',
      'depends on #12, ticket 3',
      'blocks #14',
      'related to #9',
      '2 images',
    ]);
  });

  it('says image for one', () => {
    expect(summaryParts('Pi', 'GPT', 'high', [], 1).at(-1)).toBe('1 image');
  });

  it('leaves out an empty effort', () => {
    expect(summaryParts('Pi', 'GPT', '', [], 0)).toEqual(['Pi', 'GPT']);
  });
});
