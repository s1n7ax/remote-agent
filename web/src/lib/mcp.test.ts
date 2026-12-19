import { describe, expect, it } from 'vitest';
import { mcpForm, mcpInput, mcpStatus, mcpSummary } from './mcp';
import type { AddedMcpServer } from './types';

const base: AddedMcpServer = {
  name: 'docs',
  kind: 'command',
  command: 'npx',
  args: ['-y', 'docs-mcp'],
  env: ['API_KEY'],
  headers: [],
  clientSecretSet: false,
  browser: false,
  version: 1,
  createdAt: '',
  updatedAt: '',
};

describe('MCP server form', () => {
  it('keeps a stored secret by name, sends a replaced or new one with its value, and drops a removed one', () => {
    const f = mcpForm({ ...base, env: ['API_KEY', 'OLD', 'SWAP'] });
    expect(f.args).toBe('-y\ndocs-mcp');
    f.env = f.env.filter((r) => r.name !== 'OLD');
    f.env[1].replace = true;
    f.env[1].value = 'new-swap';
    f.env.push({ name: 'NEW', value: 'v', stored: false, replace: false });
    expect(mcpInput(f).env).toEqual([{ name: 'API_KEY' }, { name: 'SWAP', value: 'new-swap' }, { name: 'NEW', value: 'v' }]);
    expect(mcpInput(f).args).toEqual(['-y', 'docs-mcp']);
  });

  it('sends only the fields of its kind', () => {
    const f = mcpForm(base);
    f.kind = 'remote';
    f.url = ' https://x.example/mcp ';
    f.headers = [{ name: 'Authorization', value: 'Bearer k', stored: false, replace: false }];
    const input = mcpInput(f);
    expect(input).toMatchObject({ kind: 'remote', url: 'https://x.example/mcp', command: '', env: [], headers: [{ name: 'Authorization', value: 'Bearer k' }] });
  });

  it('keeps, replaces or removes a sign-in client secret', () => {
    const f = mcpForm({ ...base, kind: 'sign_in', url: 'https://x', clientId: 'cid', clientSecretSet: true });
    expect('clientSecret' in mcpInput(f)).toBe(false);
    f.clientSecret = 'replace';
    f.clientSecretValue = 's2';
    expect(mcpInput(f).clientSecret).toBe('s2');
    f.clientSecret = 'remove';
    expect(mcpInput(f).clientSecret).toBe('');
    const fresh = mcpForm();
    fresh.kind = 'sign_in';
    fresh.clientSecretValue = 's1';
    expect(mcpInput(fresh).clientSecret).toBe('s1');
  });
});

describe('MCP server status', () => {
  it('says whether a sign-in server needs a sign-in', () => {
    expect(mcpStatus(base).label).toBe('Ready');
    expect(mcpStatus({ ...base, kind: 'sign_in', signIn: 'needs_sign_in' }).label).toBe('Needs sign-in');
    expect(mcpStatus({ ...base, kind: 'sign_in', signIn: 'signed_in' }).tone).toBe('ok');
    expect(mcpStatus({ ...base, kind: 'sign_in', signIn: 'sign_in_expired' })).toEqual({ label: 'Sign in again', tone: 'bad' });
  });
  it('summarises the command or the URL', () => {
    expect(mcpSummary(base)).toBe('npx -y docs-mcp');
    expect(mcpSummary({ ...base, kind: 'remote', url: 'https://x' })).toBe('https://x');
  });
});
