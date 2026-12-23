import type { Account, AccountKind, GitHubToken } from './types';

/** The Settings page's tabs, in order; the first one opens when the link names none. */
export const SETTINGS_TABS = [
  { id: 'accounts', label: 'Accounts', hint: 'Claude, ChatGPT, GitHub, OpenRouter' },
  { id: 'runs', label: 'Runs', hint: 'Agent config repo, MCP servers, limits' },
  { id: 'skills', label: 'Skills', hint: 'What runs get, imports, benchmark' },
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

/** The accounts of one kind, in the order runs use them. */
export const accountsOf = (accounts: Account[], kind: AccountKind) => accounts.filter((a) => (a.kind ?? 'claude') === kind).sort((a, b) => a.priority - b.priority);

/** The account is at its limit right now. */
export const atLimit = (a: Account, nowMs = Date.now()): a is Account & { exhaustedTill: string } => !!a.exhaustedTill && new Date(a.exhaustedTill).getTime() > nowMs;

/**
 * Problems on the Accounts tab that stop runs: `blocking` already do (a token
 * GitHub rejects, an account at its limit or needing a new sign-in),
 * `warnings` soon will (a token expiring within 7 days, an account nearing
 * its limit).
 */
export function accountProblems(tokens: GitHubToken[], accounts: Account[], nowMs = Date.now()) {
  return {
    blocking: tokens.filter((t) => t.broken).length + accounts.filter((a) => a.needsSignIn || atLimit(a, nowMs)).length,
    warnings:
      tokens.filter((t) => !t.broken && expiresSoon(t, nowMs)).length + accounts.filter((a) => !a.needsSignIn && !atLimit(a, nowMs) && a.warning).length,
  };
}

/** The delete confirmation's typed name matches the project's: exact and case-sensitive, spaces at the ends ignored. */
export const nameMatches = (typed: string, name: string) => typed.trim() === name.trim() && name.trim() !== '';

/** "1 ticket", "3 tickets": a count with its noun. */
export const count = (n: number, one: string, many = one + 's') => `${n} ${n === 1 ? one : many}`;
