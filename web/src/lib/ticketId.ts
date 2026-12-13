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
 * linked. `known` is every ticket of the project known so far, jobs
 * included: the board's, which leaves older Done tickets out, plus those
 * looked up by ID. `absent` are IDs looked up that are no ticket or job of
 * this project. An ID in neither comes back as `{ lookup: id }`: look it up
 * and resolve again. `selfId` is the ticket being edited (absent for a new
 * ticket). Undefined while the text is empty.
 */
export function resolveLinkTarget(
  text: string,
  known: Ticket[],
  links: TicketLink[],
  kind: LinkKind,
  selfId?: number,
  absent: number[] = [],
): { ticket: Ticket } | { error: string } | { lookup: number } | undefined {
  if (!text.trim()) return undefined;
  const id = parseTicketId(text);
  if (id === undefined) return { error: 'A ticket ID is a number, like #112.' };
  if (id === selfId) return { error: 'That is this ticket; a ticket cannot link to itself.' };
  const t = known.find((b) => b.id === id);
  if (!t) return absent.includes(id) ? { error: `Ticket ${id} is not in this project.` } : { lookup: id };
  if (t.kind === 'job') return { error: `#${id} is a job; jobs cannot have links.` };
  if (links.some((l) => !l.deleted && l.ticketId === id && l.kind === kind)) return { error: `Already linked as “${LINK_LABEL[kind]}”.` };
  return { ticket: t };
}
