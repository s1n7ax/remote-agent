import { describe, expect, it } from 'vitest';
import { accountProblems, count, nameMatches, SETTINGS_TABS, settingsTab } from './settings';
import { href, parse } from './routes';
import type { Account, GitHubToken } from './types';

describe('settings tabs', () => {
  it('has Accounts, Runs, Projects, Notifications and Appearance, in that order', () => {
    expect(SETTINGS_TABS.map((t) => t.label)).toEqual(['Accounts', 'Runs', 'Projects', 'Notifications', 'Appearance']);
  });
  it('opens the named tab, and Accounts for none or an unknown one', () => {
    expect(settingsTab('runs')).toBe('runs');
    expect(settingsTab('projects')).toBe('projects');
    expect(settingsTab('appearance')).toBe('appearance');
    expect(settingsTab(undefined)).toBe('accounts');
    expect(settingsTab('')).toBe('accounts');
    expect(settingsTab('nonsense')).toBe('accounts');
  });
  it('routes each tab to its own link', () => {
    expect(parse('#/settings')).toEqual({ name: 'settings' });
    expect(parse('#/settings/notifications')).toEqual({ name: 'settings', tab: 'notifications' });
    expect(href({ name: 'settings' })).toBe('#/settings');
    for (const t of SETTINGS_TABS) expect(href(parse(`#/settings/${t.id}`))).toBe(`#/settings/${t.id}`);
  });
});

describe('accountProblems', () => {
  const now = Date.parse('2026-12-04T12:00:00Z');
  const day = 86_400_000;
  const token = (o: Partial<GitHubToken>): GitHubToken => ({ id: 1, label: 't', owner: 'o', repos: [], broken: false, createdAt: '', ...o });
  const account = (o: Partial<Account>): Account => ({ id: 1, label: 'a', priority: 0, warning: false, utilization: 0, createdAt: '', ...o });
  const iso = (ms: number) => new Date(ms).toISOString();

  it('finds nothing when every token works and every account has quota', () => {
    expect(accountProblems([token({}), token({ expiresAt: iso(now + 30 * day) })], [account({}), account({ exhaustedTill: iso(now - 1000) })], now)).toEqual({ blocking: 0, warnings: 0 });
  });
  it('counts a rejected token and an account at its limit as blocking', () => {
    expect(accountProblems([token({ broken: true, expiresAt: iso(now + day) })], [account({ exhaustedTill: iso(now + 1000), warning: true })], now)).toEqual({ blocking: 2, warnings: 0 });
  });
  it('counts a token expiring within 7 days and an account nearing its limit as warnings', () => {
    expect(accountProblems([token({ expiresAt: iso(now + 6 * day) })], [account({ warning: true })], now)).toEqual({ blocking: 0, warnings: 2 });
  });
});

describe('nameMatches', () => {
  it('accepts the exact name, ignoring spaces at the ends', () => {
    expect(nameMatches('my-app', 'my-app')).toBe(true);
    expect(nameMatches('  my-app ', 'my-app')).toBe(true);
  });
  it('refuses a partial, different or differently cased name, and an empty one', () => {
    expect(nameMatches('my-ap', 'my-app')).toBe(false);
    expect(nameMatches('My-App', 'my-app')).toBe(false);
    expect(nameMatches('other', 'my-app')).toBe(false);
    expect(nameMatches('', 'my-app')).toBe(false);
    expect(nameMatches(' ', ' ')).toBe(false);
  });
});

describe('count', () => {
  it('names one and many', () => {
    expect(count(1, 'ticket')).toBe('1 ticket');
    expect(count(0, 'ticket')).toBe('0 tickets');
    expect(count(2, 'Manager conversation')).toBe('2 Manager conversations');
  });
});
