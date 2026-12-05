// The one-line summary of a ticket's tucked-away settings:
// agent · model · effort · links · images.

import { ticketRef } from './format';
import type { LinkKind, TicketLink } from './types';

const LINK_WORD: Record<LinkKind, string> = {
  depends_on: 'depends on',
  blocks: 'blocks',
  related: 'related to',
};

/** The summary's parts, in order; links and images are left out when there are none. */
export function summaryParts(agent: string, model: string, effort: string, links: TicketLink[], images: number): string[] {
  const parts = [agent, model, effort].filter(Boolean);
  for (const kind of ['depends_on', 'blocks', 'related'] as const) {
    const refs = links.filter((l) => l.kind === kind).map(ticketRef);
    if (refs.length) parts.push(`${LINK_WORD[kind]} ${refs.join(', ')}`);
  }
  if (images > 0) parts.push(`${images} image${images === 1 ? '' : 's'}`);
  return parts;
}
