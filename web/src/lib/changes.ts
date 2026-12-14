import type { ChangeRequest, Ticket, TicketImage } from './types';

/** Whether a ticket offers Request changes (and Merge): only while it is In review. */
export function inReview(t: Pick<Ticket, 'status' | 'wontDoAt'>): boolean {
  return t.status === 'in_review' && !t.wontDoAt;
}

/** The ticket images sent with a change request that are still on the ticket, in its order. */
export function requestImages(cr: ChangeRequest, images: TicketImage[]): TicketImage[] {
  return cr.images.map((n) => images.find((im) => im.n === n)).filter((im): im is TicketImage => !!im);
}
