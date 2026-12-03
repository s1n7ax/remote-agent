import { describe, expect, it } from 'vitest';
import { defaultTab, href, parse } from './routes';
import { STATUSES } from './types';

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

describe('defaultTab', () => {
  it('opens Questions when the ticket needs input and Proof when it is in review', () => {
    expect(defaultTab('needs_input')).toBe('questions');
    expect(defaultTab('in_review')).toBe('proof');
  });
  it('opens Log for every other status, done included', () => {
    for (const s of STATUSES.filter((s) => s !== 'needs_input' && s !== 'in_review')) expect(defaultTab(s)).toBe('log');
  });
});
