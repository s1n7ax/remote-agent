import type { GitHubToken } from './types';

/**
 * The owners New project offers: the owner of every working GitHub token,
 * once each (GitHub logins ignore case), in alphabetical order.
 */
export function tokenOwners(tokens: GitHubToken[] | null | undefined): string[] {
  const seen = new Map<string, string>();
  for (const t of tokens ?? []) {
    if (t.broken || !t.owner) continue;
    const key = t.owner.toLowerCase();
    if (!seen.has(key)) seen.set(key, t.owner);
  }
  return [...seen.values()].sort((a, b) => a.toLowerCase().localeCompare(b.toLowerCase()));
}
