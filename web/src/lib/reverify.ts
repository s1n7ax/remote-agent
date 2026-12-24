import type { Artifact, Round, Ticket } from './types';

/**
 * Whether the ticket screen offers Re-verify: a ticket with a pull request
 * that is in fix (any status but done), or that failed at CI or verify. The
 * server checks the same.
 */
export function canReverify(t: Ticket): boolean {
  if (t.kind !== 'ticket' || t.wontDoAt || !t.pr) return false;
  if (t.stage === 'fix') return t.status !== 'done';
  return t.status === 'failed' && (t.stage === 'ci' || t.stage === 'verify');
}

/** One file an agent attached to a round, as a download link. */
export interface RoundFile {
  id: string;
  name: string;
  size?: number;
  href: string;
}

/**
 * The round's files as download links, named from their stored records; a
 * file whose record is gone keeps its id as its name.
 */
export function roundFiles(round: Round, records: Record<string, Artifact> | undefined, url: (id: string) => string): RoundFile[] {
  return (round.files ?? []).map((id) => {
    const a = records?.[id];
    const sep = url(id).includes('?') ? '&' : '?';
    return { id, name: a?.name ?? id, size: a?.size, href: `${url(id)}${sep}download=1` };
  });
}
