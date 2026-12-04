import type { Proof, PullRequest } from './types';

/** Whether a PR can still be merged: open and not merged. */
export function isOpen(pr: PullRequest): boolean {
  return pr.state === 'open' && !pr.merged;
}

/** Why the Merge button is disabled (or the PR's end state), or '' when nothing stands in the way. */
export function mergeBlock(pr: PullRequest): string {
  if (pr.merged) return 'Merged';
  if (pr.state === 'closed') return 'Closed';
  if (pr.draft) return 'Draft: the agent marks it ready after verify';
  if (pr.mergeableState === 'dirty') return 'Has merge conflicts';
  if (pr.mergeableState === 'blocked') return 'GitHub reports it blocked (required reviews or checks)';
  return '';
}

/** Whether the Merge button is enabled. A "blocked" PR stays enabled, as before: GitHub may still let its owner merge. */
export function canMerge(pr: PullRequest): boolean {
  return isOpen(pr) && !pr.draft && pr.mergeableState !== 'dirty';
}

/** Whether a proof lets its ticket merge: there is one and it did not fail. */
export function proofAllowsMerge(proof: Proof | null | undefined): boolean {
  return !!proof && proof.verdict !== 'FAIL';
}

/** Whether the Proof tab offers Merge: the proof allows it, and the ticket's own PR is loaded and still open. */
export function proofOffersMerge(proof: Proof | null | undefined, prNumber: number | undefined, pr: PullRequest | null): boolean {
  return proofAllowsMerge(proof) && !!prNumber && pr?.number === prNumber && isOpen(pr);
}
