// The app's one outbox, wired to the API, localStorage, the live events and
// the screens.

import { api, ApiError, subscribe } from './api';
import { app } from './app.svelte';
import { Outbox, placeOf, type Found, type Target, type Unsent } from './outbox';
import { router, type Route } from './router.svelte';
import type { MessageData, RunEvent } from './types';

/** The key a logged message was sent with, if any. */
export function messageKey(ev: RunEvent): string | undefined {
  return ev.kind === 'user' ? (ev.data as MessageData | null | undefined)?.key : undefined;
}

const PAGE = 1000;

async function send(m: Unsent): Promise<{ conversationId?: number }> {
  const { to, text, key } = m;
  if (to.kind === 'run') await api.message(to.ticketId, to.runId, text, key);
  else if (to.kind === 'conversation') await api.askManager(to.id, text, key);
  else {
    const { conversationKey, agent, model, effort } = to;
    return { conversationId: (await api.startConversation(m.projectId, { text, key, conversationKey, agent, model, effort })).id };
  }
  return {};
}

async function find(m: Unsent): Promise<Found | undefined> {
  const has = (evs: RunEvent[] | null) => !!evs?.some((ev) => messageKey(ev) === m.key);
  const { to } = m;
  try {
    if (to.kind === 'run') {
      for (let after = 0; ; ) {
        const evs = (await api.runEvents(to.ticketId, to.runId, { after, limit: PAGE })) ?? [];
        if (has(evs)) return { received: true };
        if (evs.length < PAGE) return { received: false };
        after = evs.at(-1)!.id;
      }
    }
    const id = to.kind === 'conversation' ? to.id : (await api.manager(m.projectId)).conversations?.find((c) => c.key === to.conversationKey)?.id;
    if (id === undefined) return { received: false };
    return { received: has((await api.conversation(id)).events), conversationId: id };
  } catch (e) {
    if (e instanceof ApiError && e.status === 404) return undefined;
    throw e;
  }
}

function storage(): Storage | null {
  try {
    // The mock knows none of the real messages and would drop them.
    return new URLSearchParams(location.search).has('mock') ? sessionStorage : localStorage;
  } catch {
    return null; // storage unavailable
  }
}

class AppOutbox {
  items = $state.raw<Unsent[]>([]);
  /** The ids of the conversations this visit created, by the key they were opened with. */
  created = $state.raw<Record<string, number>>({});
  /** The run whose failed message a notice opened; the Log tab shows it. */
  openRun = $state<number | null>(null);
  #shown = new Set<string>();
  #started = false;

  #box = new Outbox({
    send,
    find,
    store: storage(),
    changed: (items) => (this.items = items),
    failed: (m) => this.#notify(m),
    created: (key, id) => this.adopt(key, id),
  });

  /** Checks what an earlier visit left and follows the live events; call once signed in. */
  start(): void {
    if (this.#started) return;
    this.#started = true;
    subscribe((ev) => {
      if (ev.type === 'run_event') {
        const key = messageKey(ev.data);
        if (key) this.#box.received(key, ev.ticketId);
      } else if (ev.type === 'conversation' && !ev.data) this.forgetConversations([ev.ticketId]);
    });
    window.addEventListener('storage', (e) => this.#box.stored(e.key, e.newValue));
    void this.#box.restore();
  }

  send(projectId: number, to: Target, text: string): void {
    this.#box.add(projectId, to, text);
  }
  retry(key: string): void {
    this.#box.retry(key);
  }
  forget(...keys: string[]): void {
    this.#box.forget(...keys);
  }

  /** Drops the messages to deleted conversations: they have nowhere to go. */
  forgetConversations(ids: number[]): void {
    this.forget(...this.items.filter((m) => m.to.kind === 'conversation' && ids.includes(m.to.id)).map((m) => m.key));
  }

  /** The conversation written under a key exists: its screen, if open, moves to its real address. */
  adopt(key: string, id: number): void {
    this.created = { ...this.created, [key]: id };
    const r = router.route;
    if (r.name === 'manager' && r.conversationKey === key) router.go({ name: 'manager', projectId: r.projectId, conversationId: id }, true);
  }

  /** The messages to a place, oldest first, less those its log already shows. */
  at(place: string, log: RunEvent[] = []): Unsent[] {
    const here = this.items.filter((m) => placeOf(m.to) === place);
    if (!here.length) return here;
    const logged = new Set(log.map(messageKey));
    return here.filter((m) => !logged.has(m.key));
  }

  /** Drops the messages to a place that its log shows. */
  settle(place: string, log: RunEvent[]): void {
    const left = this.at(place, log);
    this.forget(...this.at(place).filter((m) => !left.includes(m)).map((m) => m.key));
  }

  /** Whether a place holds a message that failed. */
  failedAt(place: string): boolean {
    return this.at(place).some((m) => m.state === 'failed');
  }

  /** Marks a place as on screen until the returned function runs: its bubbles show a failure, so no notice does. */
  show(place: string): () => void {
    this.#shown.add(place);
    return () => this.#shown.delete(place);
  }

  /**
   * Names the screen of a Manager route. A conversation keeps its name when
   * its address changes from its key to its id, so its screen stays as it is.
   */
  screen(r: Extract<Route, { name: 'manager' }>): string {
    const key = r.conversationKey ?? Object.keys(this.created).find((k) => this.created[k] === r.conversationId);
    return `manager/${r.projectId}/${key ?? r.conversationId ?? ''}`;
  }

  #notify(m: Unsent): void {
    if (this.#shown.has(placeOf(m.to))) return;
    app.notify(`Message not sent: ${m.error}`, 'error', { label: 'Open', run: () => this.#open(m.key) });
  }

  #open(key: string): void {
    // Read again: its conversation may exist by now.
    const m = this.items.find((x) => x.key === key);
    if (!m) return;
    const { projectId, to } = m;
    if (to.kind === 'run') {
      this.openRun = to.runId;
      router.go({ name: 'ticket', projectId, ticketId: to.ticketId, tab: 'log' });
    } else if (to.kind === 'conversation') router.go({ name: 'manager', projectId, conversationId: to.id });
    else router.go({ name: 'manager', projectId, conversationKey: to.conversationKey });
  }
}

export const outbox = new AppOutbox();
