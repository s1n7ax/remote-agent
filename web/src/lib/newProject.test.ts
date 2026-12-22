import { describe, expect, it } from 'vitest';
import { tokenOwners } from './newProject';
import type { GitHubToken } from './types';

const token = (o: Partial<GitHubToken>): GitHubToken => ({ id: 1, label: 't', owner: 'o', repos: [], broken: false, createdAt: '', ...o });

describe('tokenOwners', () => {
  it('lists the owner of every working token once, in alphabetical order', () => {
    const tokens = [token({ owner: 'Syntxio' }), token({ owner: 's1n7ax' }), token({ owner: 'syntxio' }), token({ owner: 'acme' })];
    expect(tokenOwners(tokens)).toEqual(['acme', 's1n7ax', 'Syntxio']);
  });
  it('leaves out tokens GitHub rejects and tokens without an owner', () => {
    expect(tokenOwners([token({ owner: 'gone', broken: true }), token({ owner: '' }), token({ owner: 'me' })])).toEqual(['me']);
  });
  it('is empty with no tokens', () => {
    expect(tokenOwners([])).toEqual([]);
    expect(tokenOwners(undefined)).toEqual([]);
    expect(tokenOwners(null)).toEqual([]);
  });
});
