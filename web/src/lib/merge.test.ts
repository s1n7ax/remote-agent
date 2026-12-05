import { describe, expect, it } from 'vitest';
import { canMerge, mergeBlock, proofOffersMerge } from './merge';
import type { Proof, PullRequest } from './types';

const pr = (over: Partial<PullRequest> = {}): PullRequest => ({
  number: 7,
  title: 'Add a greeting',
  branch: 'ra/7-greeting',
  url: 'https://github.com/o/r/pull/7',
  state: 'open',
  merged: false,
  draft: false,
  mergeableState: 'clean',
  headSha: 'abc',
  ci: 'success',
  checks: null,
  ...over,
});

const proof = (verdict: string): Proof => ({ ticketId: 1, runId: 1, verdict, report: '', files: [], createdAt: '' });

describe('mergeBlock and canMerge', () => {
  it('lets a ready, clean PR merge with no reason shown', () => {
    expect(mergeBlock(pr())).toBe('');
    expect(canMerge(pr())).toBe(true);
  });
  it('disables a draft or a conflicted PR and says why', () => {
    expect(canMerge(pr({ draft: true }))).toBe(false);
    expect(mergeBlock(pr({ draft: true }))).toBe('Draft: the agent marks it ready after verify');
    expect(canMerge(pr({ mergeableState: 'dirty' }))).toBe(false);
    expect(mergeBlock(pr({ mergeableState: 'dirty' }))).toBe('Has merge conflicts');
  });
  it('explains a blocked PR', () => {
    expect(mergeBlock(pr({ mergeableState: 'blocked' }))).toBe('GitHub reports it blocked (required reviews or checks)');
  });
  it('never merges a closed or merged PR', () => {
    expect(canMerge(pr({ state: 'closed' }))).toBe(false);
    expect(canMerge(pr({ state: 'closed', merged: true }))).toBe(false);
    expect(mergeBlock(pr({ state: 'closed', merged: true }))).toBe('Merged');
  });
});

describe('proofOffersMerge', () => {
  it('offers Merge for a passed proof and the ticket’s open PR', () => {
    expect(proofOffersMerge(proof('PASS'), 7, pr())).toBe(true);
  });
  it('never offers Merge for a failed proof', () => {
    expect(proofOffersMerge(proof('FAIL'), 7, pr())).toBe(false);
  });
  it('offers nothing without a proof, a PR, or an open PR', () => {
    expect(proofOffersMerge(null, 7, pr())).toBe(false);
    expect(proofOffersMerge(proof('PASS'), undefined, pr())).toBe(false);
    expect(proofOffersMerge(proof('PASS'), 7, null)).toBe(false);
    expect(proofOffersMerge(proof('PASS'), 7, pr({ state: 'closed', merged: true }))).toBe(false);
    expect(proofOffersMerge(proof('PASS'), 7, pr({ state: 'closed' }))).toBe(false);
  });
  it('ignores a PR loaded for another ticket', () => {
    expect(proofOffersMerge(proof('PASS'), 8, pr())).toBe(false);
  });
});
