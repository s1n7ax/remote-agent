import { LINK_LABEL, type LinkKind, type Ticket, type TicketLink } from './types';

/** What the ticket page's copy button puts on the clipboard: "#112". */
export function copyText(id: number): string {
  return `#${id}`;
}

/**
 * Reads a typed or pasted ticket ID, with or without its "#": "#112",
 * " 112 ". Undefined for anything else.
 */
export function parseTicketId(text: string): number | undefined {
  const m = /^#?\s*(\d+)$/.exec(text.trim());
  if (!m) return undefined;
  const id = Number(m[1]);
  return id > 0 && Number.isSafeInteger(id) ? id : undefined;
}

/**
 * Resolves a typed ticket ID to the ticket to link, or says why it cannot be
 * linked. `board` is every ticket on the project's board, jobs included;
 * `selfId` is the ticket being edited (absent for a new ticket). Undefined
 * while the text is empty.
 */
export function resolveLinkTarget(
  text: string,
  board: Ticket[],
  links: TicketLink[],
  kind: LinkKind,
  selfId?: number,
): { ticket: Ticket } | { error: string } | undefined {
  if (!text.trim()) return undefined;
  const id = parseTicketId(text);
  if (id === undefined) return { error: 'A ticket ID is a number, like #112.' };
  if (id === selfId) return { error: 'That is this ticket; a ticket cannot link to itself.' };
  const t = board.find((b) => b.id === id);
  if (!t) return { error: `Ticket ${id} is not on this project's board.` };
  if (t.kind === 'job') return { error: `#${id} is a job; jobs cannot have links.` };
  if (links.some((l) => !l.deleted && l.ticketId === id && l.kind === kind)) return { error: `Already linked as “${LINK_LABEL[kind]}”.` };
  return { ticket: t };
}
