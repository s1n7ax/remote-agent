import { describe, expect, it } from 'vitest';
import { chatItems, dayGroups, deleteTitle } from './manager';
import { linkTickets } from './markdown';
import type { RunEvent, TicketDraft } from './types';

describe('linkTickets', () => {
  it('links bare ticket mentions to the ticket in the app', () => {
    expect(linkTickets('#12 failed; see #3.', 1)).toBe('[#12](#/p/1/t/12) failed; see [#3](#/p/1/t/3).');
  });
  it('leaves links, URLs, headings and code alone', () => {
    const md = '[#12](http://x/#/p/1/t/12) http://x/#/p/1 `#7` ```\n#8\n``` ## 9 a#5';
    expect(linkTickets(md, 1)).toBe(md);
  });
});

describe('chatItems', () => {
  const ev = (id: number, kind: RunEvent['kind'], at: number): RunEvent => ({ id, runId: 1, kind, text: `${kind} ${id}`, createdAt: new Date(at * 1000).toISOString() });
  const draft = (id: number, at: number): TicketDraft => ({ id, conversationId: 9, title: `d${id}`, idea: 'i', start: false, prototypes: false, createdAt: new Date(at * 1000).toISOString() });

  it('puts each draft after the tool call that made it, before the reply', () => {
    const items = chatItems([ev(1, 'user', 1), ev(2, 'tool_call', 2), ev(3, 'tool_result', 4), ev(4, 'text', 5)], [draft(7, 3)]);
    expect(items.map((it) => (it.kind === 'draft' ? `draft ${it.draft.id}` : it.kind === 'tool' ? `tool ${it.call.id}+${it.results.length}` : `line ${it.ev.id}`))).toEqual([
      'line 1',
      'tool 2+1',
      'draft 7',
      'line 4',
    ]);
  });
  it('keeps drafts newer than the log at the end, in order', () => {
    const items = chatItems([ev(1, 'user', 1)], [draft(8, 6), draft(7, 5)]);
    expect(items.map((it) => (it.kind === 'draft' ? it.draft.id : 0))).toEqual([0, 7, 8]);
  });
});

describe('deleteTitle', () => {
  it('names one conversation, or counts them for Delete all', () => {
    expect(deleteTitle([{ title: 'Why did #12 fail?' }], false)).toBe('Delete “Why did #12 fail?”?');
    expect(deleteTitle([{ title: 'a' }, { title: 'b' }, { title: 'c' }, { title: 'd' }, { title: 'e' }], true)).toBe('Delete all 5 conversations?');
    expect(deleteTitle([{ title: 'a' }], true)).toBe('Delete 1 conversation?');
  });
});

describe('dayGroups', () => {
  // Local times, so the split follows whatever time zone the tests run in.
  const now = new Date(2026, 11, 4, 15, 0).getTime();
  const at = (day: number, hour: number, minute = 0) => new Date(2026, 11, day, hour, minute).toISOString();
  const row = (title: string, lastMessageAt: string) => ({ title, lastMessageAt, updatedAt: at(4, 14, 59) });
  const shape = (gs: ReturnType<typeof dayGroups<ReturnType<typeof row>>>) => gs.map((g) => `${g.day}: ${g.conversations.map((c) => c.title).join(',')}`);

  it('splits by the local calendar day of the last message, keeping the order', () => {
    const cs = [row('3h', at(4, 12)), row('midnight', at(4, 0)), row('late', at(3, 23, 59)), row('y', at(3, 0)), row('2d', at(2, 23, 59)), row('old', at(1, 1))];
    expect(shape(dayGroups(cs, now))).toEqual(['Today: 3h,midnight', 'Yesterday: late,y', 'Older: 2d,old']);
  });
  it('leaves out the groups with no conversation', () => {
    expect(shape(dayGroups([row('a', at(4, 9)), row('b', at(4, 8))], now))).toEqual(['Today: a,b']);
    expect(shape(dayGroups([row('a', at(3, 9))], now))).toEqual(['Yesterday: a']);
    expect(shape(dayGroups([row('a', at(1, 9))], now))).toEqual(['Older: a']);
    expect(dayGroups([], now)).toEqual([]);
  });
  it('rolls over at local midnight and across a month start', () => {
    expect(shape(dayGroups([row('a', at(4, 23))], new Date(2026, 11, 5, 0, 1).getTime()))).toEqual(['Yesterday: a']);
    expect(shape(dayGroups([row('a', new Date(2026, 10, 30, 22).toISOString())], new Date(2026, 11, 1, 8).getTime()))).toEqual(['Yesterday: a']);
  });
});
