// The MCP servers section of Settings: labels, statuses and the add/edit form.

import type { AddedMcpServer, McpKind, McpSecretInput, McpServerInput } from './types';

export const MCP_KINDS: { value: McpKind; label: string }[] = [
  { value: 'command', label: 'Local command' },
  { value: 'remote', label: 'Remote, key or header' },
  { value: 'sign_in', label: 'Remote, browser sign-in' },
];

export function kindLabel(k: McpKind): string {
  return MCP_KINDS.find((x) => x.value === k)?.label ?? k;
}

/** What a server's badge says, and how it looks. */
export function mcpStatus(s: AddedMcpServer): { label: string; tone: 'ok' | 'warn' | 'bad' } {
  if (s.kind !== 'sign_in') return { label: 'Ready', tone: 'ok' };
  switch (s.signIn) {
    case 'signed_in':
      return { label: 'Signed in', tone: 'ok' };
    case 'sign_in_expired':
      return { label: 'Sign in again', tone: 'bad' };
    default:
      return { label: 'Needs sign-in', tone: 'warn' };
  }
}

/** One line describing what a server runs or reaches. */
export function mcpSummary(s: AddedMcpServer): string {
  return s.kind === 'command' ? [s.command, ...s.args].join(' ') : (s.url ?? '');
}

/**
 * One environment value or header in the form. A stored one shows only
 * that it is set: it is kept unless replaced (value typed) or removed (row
 * deleted).
 */
export interface SecretRow {
  name: string;
  value: string;
  stored: boolean;
  replace: boolean;
}

export interface McpForm {
  name: string;
  kind: McpKind;
  command: string;
  /** One argument per line. */
  args: string;
  url: string;
  env: SecretRow[];
  headers: SecretRow[];
  clientId: string;
  clientSecretSet: boolean;
  clientSecret: 'keep' | 'replace' | 'remove';
  clientSecretValue: string;
  browser: boolean;
}

/** The form for a new server, or for editing s. */
export function mcpForm(s?: AddedMcpServer): McpForm {
  const stored = (names: string[]) => names.map((name) => ({ name, value: '', stored: true, replace: false }));
  return {
    name: s?.name ?? '',
    kind: s?.kind ?? 'command',
    command: s?.command ?? '',
    args: (s?.args ?? []).join('\n'),
    url: s?.url ?? '',
    env: stored(s?.env ?? []),
    headers: stored(s?.headers ?? []),
    clientId: s?.clientId ?? '',
    clientSecretSet: s?.clientSecretSet ?? false,
    clientSecret: 'keep',
    clientSecretValue: '',
    browser: s?.browser ?? false,
  };
}

function secrets(rows: SecretRow[]): McpSecretInput[] {
  return rows
    .filter((r) => r.name.trim())
    .map((r) => (r.stored && !r.replace ? { name: r.name.trim() } : { name: r.name.trim(), value: r.value }));
}

/** What the form sends: only the fields of its kind, stored secrets kept by name. */
export function mcpInput(f: McpForm): McpServerInput {
  const input: McpServerInput = {
    name: f.name.trim(),
    kind: f.kind,
    command: '',
    args: [],
    url: '',
    env: [],
    headers: [],
    clientId: '',
    browser: f.browser,
  };
  if (f.kind === 'command') {
    input.command = f.command.trim();
    input.args = f.args.split('\n').filter((a) => a.trim() !== '');
    input.env = secrets(f.env);
  } else {
    input.url = f.url.trim();
  }
  if (f.kind === 'remote') input.headers = secrets(f.headers);
  if (f.kind === 'sign_in') {
    input.clientId = f.clientId.trim();
    if (f.clientSecret === 'replace' || (!f.clientSecretSet && f.clientSecretValue)) input.clientSecret = f.clientSecretValue;
    if (f.clientSecret === 'remove') input.clientSecret = '';
  }
  return input;
}
