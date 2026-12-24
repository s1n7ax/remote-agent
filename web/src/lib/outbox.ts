// The outbox: messages the user sent that the server has not confirmed yet
// (Unsent messages in the glossary). One queue for the Manager and the Log
// tab. Plain code, kept out of outbox.svelte.ts so it runs without the Svelte
// compiler.

import { ApiError } from './api';
import { errorText } from './format';
import type { AgentKind } from './types';

/** The agent, model and effort a new conversation is opened with. */
export interface Choice {
  agent: AgentKind;
  model: string;
  effort: string;
}

/** Where a message goes: a Manager conversation, one not created yet (known by its key), or a ticket's run. */
export type Target =
  | { kind: 'conversation'; id: number }
  | ({ kind: 'new'; conversationKey: string } & Choice)
  | { kind: 'run'; ticketId: number; runId: number };

/**
 * waiting: behind another message to the same place. sending: its request is
 * out. checking: left over from an earlier visit, being looked up on the
 * server. sent: the server has it, its log line has not been seen yet.
 */
export type UnsentState = 'waiting' | 'sending' | 'checking' | 'failed' | 'sent';

export interface Unsent {
  /** Made on this device; the server logs it with the message and so recognises a retry. */
  key: string;
  projectId: number;
  to: Target;
  text: string;
  /** The ticket that was open when a message to the Manager was written. */
  ticketId?: number;
  /** When it was sent or last retried (ms); messages go out in this order. */
  at: number;
  state: UnsentState;
  /** Why it failed. */
  error?: string;
  /** Its run is over: nobody is there to read it, so it cannot be retried. */
  ended?: boolean;
}

/** Names a message's place: messages to one place are sent one at a time. */
export function placeOf(to: Target): string {
  if (to.kind === 'conversation') return `c${to.id}`;
  if (to.kind === 'new') return newPlace(to.conversationKey);
  return `r${to.runId}`;
}

/** The place of a conversation not created yet. */
export function newPlace(conversationKey: string): string {
  return `n${conversationKey}`;
}

/** A random key. crypto.randomUUID is missing outside a secure context (plain http), getRandomValues is not. */
export function newKey(): string {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, '0')).join('');
}

/** The text box after Edit: the failed text before whatever is already typed. */
export function editText(failed: string, typed: string, gap = '\n\n'): string {
  return typed.trim() ? failed + gap + typed : failed;
}

/** Why a send failed, for its bubble: the server's error, or that it could not be reached. */
export function failure(e: unknown): Pick<Unsent, 'error' | 'ended'> {
  if (e instanceof ApiError) return { error: e.message, ended: e.code === 'run_ended' };
  // fetch rejects with a TypeError whose text differs by browser.
  if (e instanceof TypeError) return { error: 'Could not reach the server. Check your connection.' };
  return { error: errorText(e) };
}

/** The request did not answer in time. */
export class NoAnswerError extends Error {
  constructor() {
    super('The server did not answer.');
    this.name = 'NoAnswerError';
  }
}

/** The part of localStorage the outbox uses. */
export type Store = Pick<Storage, 'getItem' | 'setItem' | 'removeItem' | 'key' | 'length'>;

/** What the server knows about a message: whether it has it, and the conversation its conversation key became. */
export interface Found {
  received: boolean;
  conversationId?: number;
}

export interface OutboxOptions {
  /** Sends one message; resolves with the conversation's id when it opened one. */
  send: (m: Unsent) => Promise<{ conversationId?: number }>;
  /** Looks a message up on the server; undefined when its conversation or run is gone. */
  find: (m: Unsent) => Promise<Found | undefined>;
  /** Null when storage is unavailable: messages then live in memory only. */
  store: Store | null;
  /** Called after every change with the messages, oldest first. */
  changed: (items: Unsent[]) => void;
  /** Called when a message fails (not when an earlier failure is loaded again). */
  failed?: (m: Unsent) => void;
  /** Called when the server created the conversation of a conversation key. */
  created?: (conversationKey: string, id: number) => void;
  timeoutMs?: number;
}

/** Storage entries, one per message, so two open tabs never overwrite each other's messages. */
const PREFIX = 'ra-unsent/';
const TIMEOUT_MS = 120_000;
const CLOSED = 'The app was closed before this message was sent.';

export class Outbox {
  items: Unsent[] = [];
  #o: OutboxOptions;

  /** Loads the messages an earlier visit left; none of them is sent, see restore. */
  constructor(o: OutboxOptions) {
    this.#o = o;
    const left = this.#load();
    if (left.length) this.#set(left.map((m) => (m.state === 'failed' ? m : { ...m, state: 'checking' })));
  }

  /** Queues a message and sends it as soon as those before it to the same place are answered. */
  add(projectId: number, to: Target, text: string, ticketId?: number): Unsent {
    const m: Unsent = { key: newKey(), projectId, to, text, ticketId, at: this.#next(), state: 'waiting' };
    this.#set([...this.items, m]);
    this.#save(m);
    this.#pump(placeOf(to));
    return m;
  }

  /** Sends a failed message again, after those already waiting. */
  retry(key: string): void {
    const m = this.#get(key);
    if (m?.state !== 'failed' || m.ended) return;
    this.#patch(key, { state: 'waiting', at: this.#next(), error: undefined });
    this.#pump(placeOf(m.to));
  }

  /** Drops messages: deleted, taken back into the text box, or seen in the log. */
  forget(...keys: string[]): void {
    const gone = this.items.filter((m) => keys.includes(m.key));
    if (!gone.length) return;
    this.#set(this.items.filter((m) => !gone.includes(m)));
    for (const m of gone) this.#unsave(m.key);
    for (const place of new Set(gone.map((m) => placeOf(m.to)))) this.#pump(place);
  }

  /** The server has the message (it answered, or the message showed up in a log); ticketId is where it went. */
  received(key: string, ticketId?: number): void {
    const m = this.#get(key);
    if (!m) return;
    if (m.state !== 'sent') {
      this.#patch(key, { state: 'sent', error: undefined, ended: undefined });
      this.#unsave(key);
    }
    if (m.to.kind === 'new' && ticketId !== undefined) this.#created(m.to.conversationKey, ticketId);
    this.#pump(placeOf(this.#get(key)!.to));
  }

  /**
   * Looks the messages an earlier visit left up on the server: one it has is
   * sent, one that was on its way and is not there has failed.
   */
  async restore(): Promise<void> {
    // One at a time: messages to one new conversation resolve together.
    for (const { key } of this.items) await this.#check(key);
  }

  async #check(key: string): Promise<void> {
    const m = this.#get(key);
    if (!m) return;
    let f: Found | undefined;
    try {
      f = await this.#timed(this.#o.find(m));
    } catch {
      // Unknown: a Retry is safe either way.
      f = { received: false };
    }
    if (!f) return this.forget(key);
    if (f.received) return this.received(key, f.conversationId);
    if (m.to.kind === 'new' && f.conversationId !== undefined) this.#created(m.to.conversationKey, f.conversationId);
    if (this.#get(key)?.state === 'checking') this.#fail(key, { error: CLOSED });
  }

  /** Another tab changed a stored message (a storage event). */
  stored(storageKey: string | null, value: string | null): void {
    if (!storageKey?.startsWith(PREFIX)) return;
    const key = storageKey.slice(PREFIX.length);
    const mine = this.#get(key);
    if (value === null) {
      if (mine?.state === 'failed') this.#set(this.items.filter((m) => m.key !== key));
      return;
    }
    const m = decode(value);
    if (m?.state === 'failed' && (!mine || mine.state === 'failed')) this.#set([...this.items.filter((x) => x.key !== key), m]);
  }

  #get(key: string): Unsent | undefined {
    return this.items.find((m) => m.key === key);
  }

  /** The time now, but always after every message there is, so the order holds within one millisecond. */
  #next(): number {
    return Math.max(Date.now(), ...this.items.map((m) => m.at + 1));
  }

  #set(items: Unsent[]): void {
    this.items = items.sort((a, b) => a.at - b.at);
    this.#o.changed(this.items);
  }

  #patch(key: string, p: Partial<Unsent>): void {
    this.#set(this.items.map((m) => (m.key === key ? { ...m, ...p } : m)));
    this.#save(this.#get(key)!);
  }

  #pump(place: string): void {
    const queue = this.items.filter((m) => placeOf(m.to) === place);
    const next = queue.find((m) => m.state === 'waiting');
    if (!next || queue.some((m) => m.state === 'sending')) return;
    this.#patch(next.key, { state: 'sending' });
    void this.#send(this.#get(next.key)!);
  }

  async #send(m: Unsent): Promise<void> {
    const answer = this.#o.send(m);
    // Also when the answer comes after the timeout: the message did arrive.
    answer.then(
      (r) => this.received(m.key, r.conversationId),
      () => {},
    );
    try {
      await this.#timed(answer);
    } catch (e) {
      // Not when it showed up in the log meanwhile.
      if (this.#get(m.key)?.state === 'sending') this.#fail(m.key, failure(e));
    }
  }

  #fail(key: string, why: ReturnType<typeof failure>): void {
    this.#patch(key, { state: 'failed', ...why });
    const m = this.#get(key)!;
    this.#o.failed?.(m);
    this.#pump(placeOf(m.to));
  }

  /** The conversation of a key exists: every message written for it goes there from now on. */
  #created(conversationKey: string, id: number): void {
    const moved = this.items.filter((m) => m.to.kind === 'new' && m.to.conversationKey === conversationKey);
    this.#set(this.items.map((m) => (moved.includes(m) ? { ...m, to: { kind: 'conversation', id } } : m)));
    for (const { key } of moved) this.#save(this.#get(key)!);
    this.#o.created?.(conversationKey, id);
  }

  #timed<T>(p: Promise<T>): Promise<T> {
    let t: ReturnType<typeof setTimeout>;
    const late = new Promise<never>((_, reject) => {
      t = setTimeout(() => reject(new NoAnswerError()), this.#o.timeoutMs ?? TIMEOUT_MS);
    });
    return Promise.race([p, late]).finally(() => clearTimeout(t));
  }

  #save(m: Unsent): void {
    if (m.state === 'sent') return;
    try {
      this.#o.store?.setItem(PREFIX + m.key, JSON.stringify(m));
    } catch {
      // storage unavailable or full: the message lives in memory
    }
  }

  #unsave(key: string): void {
    try {
      this.#o.store?.removeItem(PREFIX + key);
    } catch {
      // storage unavailable
    }
  }

  #load(): Unsent[] {
    const out: Unsent[] = [];
    try {
      const s = this.#o.store;
      for (let i = 0; s && i < s.length; i++) {
        const k = s.key(i);
        const m = k?.startsWith(PREFIX) ? decode(s.getItem(k)) : undefined;
        if (m) out.push(m);
      }
    } catch {
      // storage unavailable
    }
    return out;
  }
}

/** A conversation the server has not created yet, as the Manager's list shows it. */
export interface NewConversation {
  key: string;
  title: string;
  failed: boolean;
}

/** The project's conversations that exist only on this device, newest first; listed are the keys of those the server has. */
export function newConversations(items: Unsent[], projectId: number, listed: (string | undefined)[]): NewConversation[] {
  const out: NewConversation[] = [];
  for (const m of items) {
    if (m.projectId !== projectId || m.to.kind !== 'new' || listed.includes(m.to.conversationKey)) continue;
    const key = m.to.conversationKey;
    let c = out.find((x) => x.key === key);
    if (!c) out.unshift((c = { key, title: m.text.split('\n')[0], failed: false }));
    if (m.state === 'failed') c.failed = true;
  }
  return out;
}

function decode(raw: string | null): Unsent | undefined {
  try {
    const m = JSON.parse(raw ?? '') as Unsent;
    return m.key && m.to && m.text ? m : undefined;
  } catch {
    return undefined; // not a message
  }
}
