import type { Account, GitHubToken } from './types';

/** The Settings page's tabs, in order; the first one opens when the link names none. */
export const SETTINGS_TABS = [
  { id: 'accounts', label: 'Accounts', hint: 'Claude, GitHub, OpenRouter' },
  { id: 'runs', label: 'Runs', hint: 'Agent config repo, MCP servers, limits' },
  { id: 'project', label: 'Project', hint: 'Time limit, delete' },
  { id: 'notifications', label: 'Notifications', hint: 'Push to this device' },
  { id: 'appearance', label: 'Appearance', hint: 'Theme' },
] as const;

export type SettingsTab = (typeof SETTINGS_TABS)[number]['id'];

/** The tab a link opens: the one it names, or Accounts when it names none or one that does not exist. */
export function settingsTab(tab: string | undefined): SettingsTab {
  return SETTINGS_TABS.find((t) => t.id === tab)?.id ?? 'accounts';
}

/** A token GitHub rejects, or one that expires within 7 days (or already has). */
export const expiresSoon = (t: GitHubToken, nowMs = Date.now()) => !!t.expiresAt && new Date(t.expiresAt).getTime() - nowMs < 7 * 86_400_000;

/** The account is at its limit right now. */
export const atLimit = (a: Account, nowMs = Date.now()): a is Account & { exhaustedTill: string } => !!a.exhaustedTill && new Date(a.exhaustedTill).getTime() > nowMs;

/**
 * Problems on the Accounts tab that stop runs: `blocking` already do (a token
 * GitHub rejects, an account at its limit), `warnings` soon will (a token
 * expiring within 7 days, an account nearing its limit).
 */
export function accountProblems(tokens: GitHubToken[], accounts: Account[], nowMs = Date.now()) {
  return {
    blocking: tokens.filter((t) => t.broken).length + accounts.filter((a) => atLimit(a, nowMs)).length,
    warnings: tokens.filter((t) => !t.broken && expiresSoon(t, nowMs)).length + accounts.filter((a) => !atLimit(a, nowMs) && a.warning).length,
  };
}

/** The delete confirmation's typed name matches the project's: exact and case-sensitive, spaces at the ends ignored. */
export const nameMatches = (typed: string, name: string) => typed.trim() === name.trim() && name.trim() !== '';

/** "1 ticket", "3 tickets": a count with its noun. */
export const count = (n: number, one: string, many = one + 's') => `${n} ${n === 1 ? one : many}`;
