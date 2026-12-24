import { describe, expect, it } from 'vitest';
import { defaultTab, href, parse } from './routes';
import { BOARD_STATUSES, STATUSES } from './types';

describe('ticket routes', () => {
  it('keeps a named tab', () => {
    expect(parse('#/p/1/t/5/log')).toEqual({ name: 'ticket', projectId: 1, ticketId: 5, tab: 'log' });
    expect(parse('#/p/1/t/5/proof')).toEqual({ name: 'ticket', projectId: 1, ticketId: 5, tab: 'proof' });
  });
  it('leaves the tab empty when the link names none', () => {
    expect(parse('#/p/1/t/5')).toEqual({ name: 'ticket', projectId: 1, ticketId: 5, tab: '' });
    expect(parse('#/p/1/t/5/')).toEqual({ name: 'ticket', projectId: 1, ticketId: 5, tab: '' });
  });
  it('builds a link without a tab for an empty tab, and round-trips both', () => {
    expect(href({ name: 'ticket', projectId: 1, ticketId: 5, tab: '' })).toBe('#/p/1/t/5');
    expect(href({ name: 'ticket', projectId: 1, ticketId: 5, tab: 'log' })).toBe('#/p/1/t/5/log');
    for (const h of ['#/p/1/t/5', '#/p/1/t/5/proof']) expect(href(parse(h))).toBe(h);
  });
});

describe('project pages', () => {
  it('gives the backlog its own link', () => {
    expect(parse('#/p/1/backlog')).toEqual({ name: 'backlog', projectId: 1 });
    expect(href({ name: 'backlog', projectId: 1 })).toBe('#/p/1/backlog');
  });
  it('opens the board for an old link to the GitHub tab', () => {
    expect(parse('#/p/1/github')).toEqual({ name: 'board', projectId: 1 });
  });
});

describe('Manager links', () => {
  it('opens a conversation by its id, or by its key before it has one', () => {
    expect(parse('#/p/1/manager/12')).toEqual({ name: 'manager', projectId: 1, conversationId: 12 });
    expect(parse('#/p/1/manager/new-0a1f')).toEqual({ name: 'manager', projectId: 1, conversationKey: '0a1f' });
    for (const h of ['#/p/1/manager', '#/p/1/manager/12', '#/p/1/manager/new-0a1f']) expect(href(parse(h))).toBe(h);
  });
});

describe('skills links', () => {
  it('opens the list, a skill and a file of a skill in Settings, from new and old links', () => {
    for (const base of ['#/settings/skills', '#/skills']) {
      expect(parse(base)).toEqual({ name: 'settings', tab: 'skills' });
      expect(parse(`${base}/verify`)).toEqual({ name: 'settings', tab: 'skills', skill: 'verify' });
      expect(parse(`${base}/verify/scripts/report.py`)).toEqual({ name: 'settings', tab: 'skills', skill: 'verify', file: 'scripts/report.py' });
    }
  });
  it('builds links inside Settings, and round-trips imported skills and odd file names', () => {
    expect(href({ name: 'settings', tab: 'skills' })).toBe('#/settings/skills');
    expect(href({ name: 'settings', tab: 'skills', skill: 'verify', file: 'scripts/report.py' })).toBe('#/settings/skills/verify/scripts/report.py');
    for (const r of [
      { name: 'settings', tab: 'skills', skill: '@a1:pdf', file: 'docs/a b#1.md' },
      { name: 'settings', tab: 'skills', skill: '~agents' },
    ] as const)
      expect(parse(href(r))).toEqual(r);
  });
});

describe('BOARD_STATUSES', () => {
  it('is every status but backlog, from Needs input to Failed', () => {
    expect(BOARD_STATUSES).toEqual(['needs_input', 'ready', 'working', 'waiting', 'in_review', 'done', 'failed']);
  });
});

describe('defaultTab', () => {
  it('opens Questions when the ticket needs input and Proof when it is in review', () => {
    expect(defaultTab('needs_input')).toBe('questions');
    expect(defaultTab('in_review')).toBe('proof');
  });
  it('opens Log for every other status, done included', () => {
    for (const s of STATUSES.filter((s) => s !== 'needs_input' && s !== 'in_review')) expect(defaultTab(s)).toBe('log');
  });
});
