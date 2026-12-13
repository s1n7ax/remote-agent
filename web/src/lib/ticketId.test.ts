import { describe, expect, it } from 'vitest';
import { copyText, parseTicketId, resolveLinkTarget } from './ticketId';
import type { Ticket, TicketLink } from './types';

const t = (id: number, kind: Ticket['kind'] = 'ticket') => ({ id, kind, title: `T${id}`, issue: id + 100 }) as Ticket;
const board = [t(112), t(7), t(9, 'job')];

describe('copyText', () => {
  it('names the ticket as #<id>', () => {
    expect(copyText(112)).toBe('#112');
  });
});

describe('parseTicketId', () => {
  it('takes the ID with or without its #', () => {
    expect(parseTicketId('#112')).toBe(112);
    expect(parseTicketId('112')).toBe(112);
    expect(parseTicketId('  # 112 ')).toBe(112);
  });
  it('refuses anything else', () => {
    for (const s of ['', '#', 'abc', '12a', '-3', '1.5', '0', '#0']) expect(parseTicketId(s)).toBeUndefined();
  });
});

describe('resolveLinkTarget', () => {
  const none: TicketLink[] = [];
  it('is undefined while nothing is typed', () => {
    expect(resolveLinkTarget('  ', board, none, 'related', 1)).toBeUndefined();
  });
  it('resolves #112 and 112 to ticket 112', () => {
    expect(resolveLinkTarget('#112', board, none, 'depends_on', 1)).toEqual({ ticket: board[0] });
    expect(resolveLinkTarget('112', board, none, 'depends_on', 1)).toEqual({ ticket: board[0] });
  });
  it('refuses with a reason', () => {
    const err = (text: string, links = none, self = 1) => {
      const r = resolveLinkTarget(text, board, links, 'related', self);
      return r && 'error' in r ? r.error : '';
    };
    expect(err('hello')).toMatch(/is a number/);
    expect(err('#7', none, 7)).toMatch(/itself/);
    expect(err('#9')).toMatch(/job/);
    expect(err('#7', [{ id: 1, kind: 'related', ticketId: 7, title: 'T7' }])).toMatch(/Already linked as “Related to”/);
  });
  it('asks to look up an ID the board leaves out, then resolves it', () => {
    expect(resolveLinkTarget('#555', board, none, 'related', 1)).toEqual({ lookup: 555 });
    const older = t(555);
    expect(resolveLinkTarget('#555', [...board, older], none, 'related', 1)).toEqual({ ticket: older });
    const r = resolveLinkTarget('#555', board, none, 'related', 1, [555]);
    expect(r && 'error' in r ? r.error : '').toMatch(/not in this project/);
  });
  it('still refuses a looked-up job', () => {
    const r = resolveLinkTarget('#556', [...board, t(556, 'job')], none, 'related', 1);
    expect(r && 'error' in r ? r.error : '').toMatch(/job/);
  });
  it('allows another kind of link to the same ticket', () => {
    expect(resolveLinkTarget('#7', board, [{ id: 1, kind: 'blocks', ticketId: 7, title: 'T7' }], 'related', 1)).toEqual({ ticket: board[1] });
  });
});
