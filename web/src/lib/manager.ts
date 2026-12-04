import type { Conversation, RunEvent, TicketDraft } from './types';

/** One entry of a Manager conversation: a tool call with the results that followed it, a log line, or a ticket draft. */
export type ChatItem = { kind: 'tool'; call: RunEvent; results: RunEvent[] } | { kind: 'line'; ev: RunEvent } | { kind: 'draft'; draft: TicketDraft };

/** Groups a conversation's log into chat items, each draft placed where the Manager wrote it. */
export function chatItems(events: RunEvent[], drafts: TicketDraft[]): ChatItem[] {
  const out: ChatItem[] = [];
  const pending = [...drafts].sort((a, b) => a.id - b.id);
  for (const ev of events) {
    if (ev.kind === 'thinking') continue;
    const last = out.at(-1);
    if (ev.kind === 'tool_result' && last?.kind === 'tool') {
      last.results.push(ev);
      continue;
    }
    while (pending.length && Date.parse(pending[0].createdAt) < Date.parse(ev.createdAt)) out.push({ kind: 'draft', draft: pending.shift()! });
    if (ev.kind === 'tool_call') out.push({ kind: 'tool', call: ev, results: [] });
    else out.push({ kind: 'line', ev });
  }
  for (const draft of pending) out.push({ kind: 'draft', draft });
  return out;
}

/** The title of the confirmation that deletes conversations: one by name, or "Delete all" with its count. */
export function deleteTitle(cs: Pick<Conversation, 'title'>[], all: boolean): string {
  if (!all && cs.length === 1) return `Delete “${cs[0].title}”?`;
  if (cs.length === 1) return 'Delete 1 conversation?';
  return `Delete all ${cs.length} conversations?`;
}
