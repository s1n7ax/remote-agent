import { beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError } from './api';
import { editText, failure, newConversations, newKey, Outbox, placeOf, type Found, type OutboxOptions, type Target, type Unsent } from './outbox';

const chat: Target = { kind: 'conversation', id: 5 };
const run: Target = { kind: 'run', ticketId: 1, runId: 9 };
const fresh: Target = { kind: 'new', conversationKey: 'aa', agent: 'claude', model: 'opus', effort: 'high' };

/** localStorage in memory. */
class MemStore {
  map = new Map<string, string>();
  get length() {
    return this.map.size;
  }
  key(i: number) {
    return [...this.map.keys()][i] ?? null;
  }
  getItem(k: string) {
    return this.map.get(k) ?? null;
  }
  setItem(k: string, v: string) {
    this.map.set(k, v);
  }
  removeItem(k: string) {
    this.map.delete(k);
  }
}

/** The requests an outbox made, answered by hand. */
interface Request {
  m: Unsent;
  ok: (r?: { conversationId?: number }) => Promise<void>;
  fail: (e: unknown) => Promise<void>;
}

const settle = async () => {
  for (let i = 0; i < 10; i++) await Promise.resolve();
};

let store: MemStore;
let requests: Request[];
let failed: string[];
let created: [string, number][];

function open(o: Partial<OutboxOptions> = {}): Outbox {
  return new Outbox({
    send: (m) =>
      new Promise((resolve, reject) => {
        requests.push({
          m,
          ok: (r = {}) => (resolve(r), settle()),
          fail: (e) => (reject(e), settle()),
        });
      }),
    find: async () => ({ received: false }),
    store,
    changed: () => {},
    failed: (m) => failed.push(m.text),
    created: (key, id) => created.push([key, id]),
    ...o,
  });
}

const states = (b: Outbox) => b.items.map((m) => `${m.text}:${m.state}`);
const sent = () => requests.map((r) => r.m.text);

beforeEach(() => {
  store = new MemStore();
  requests = [];
  failed = [];
  created = [];
});

describe('sending', () => {
  it('sends one message at a time to a place, in order, and other places at once', async () => {
    const b = open();
    b.add(1, chat, 'a');
    b.add(1, chat, 'b');
    b.add(1, run, 'r');
    expect(states(b)).toEqual(['a:sending', 'b:waiting', 'r:sending']);
    await requests[0].ok();
    expect(sent()).toEqual(['a', 'r', 'b']);
    expect(states(b)).toEqual(['a:sent', 'b:sending', 'r:sending']);
  });

  it('sends the next message when one fails', async () => {
    const b = open();
    b.add(1, chat, 'a');
    b.add(1, chat, 'b');
    await requests[0].fail(new ApiError(503, 'the app is about to restart'));
    expect(states(b)).toEqual(['a:failed', 'b:sending']);
    expect(b.items[0].error).toBe('the app is about to restart');
    expect(failed).toEqual(['a']);
  });

  it('retries only when told, with the same key, after the messages already waiting', async () => {
    const b = open();
    const a = b.add(1, chat, 'a');
    await requests[0].fail(new TypeError('Failed to fetch'));
    expect(requests).toHaveLength(1);
    b.add(1, chat, 'b');
    b.retry(a.key);
    expect(states(b)).toEqual(['b:sending', 'a:waiting']);
    expect(b.items[1].error).toBeUndefined();
    await requests[1].ok();
    expect(requests[2].m.key).toBe(a.key);
  });

  it('retries with the ticket that was open when the message was written, also after a reload', async () => {
    open().add(1, chat, 'why did this fail?', 12);
    expect(requests[0].m.ticketId).toBe(12);
    await requests[0].fail(new ApiError(503, 'the app is about to restart'));
    const b = open();
    b.retry(b.items[0].key);
    expect(requests[1].m.ticketId).toBe(12);
  });

  it('does not retry a message whose run ended', async () => {
    const b = open();
    const m = b.add(1, run, 'late');
    await requests[0].fail(new ApiError(409, 'this run has ended', undefined, 'run_ended'));
    expect(b.items[0]).toMatchObject({ state: 'failed', ended: true });
    b.retry(m.key);
    expect(requests).toHaveLength(1);
  });

  it('fails a message without an answer, and takes a late one', async () => {
    vi.useFakeTimers();
    try {
      const b = open({ timeoutMs: 1000 });
      b.add(1, chat, 'a');
      await vi.advanceTimersByTimeAsync(1001);
      expect(b.items[0]).toMatchObject({ state: 'failed', error: 'The server did not answer.' });
      await requests[0].ok();
      expect(states(b)).toEqual(['a:sent']);
      expect(store.length).toBe(0);
    } finally {
      vi.useRealTimers();
    }
  });

  it('takes a message seen in the log as sent, whatever its request answers later', async () => {
    const b = open();
    const a = b.add(1, chat, 'a');
    b.received(a.key, 5);
    await requests[0].fail(new TypeError('Failed to fetch'));
    expect(states(b)).toEqual(['a:sent']);
    expect(failed).toEqual([]);
  });

  it('goes on after a message is dropped while it is sent', () => {
    const b = open();
    const a = b.add(1, chat, 'a');
    b.add(1, chat, 'b');
    b.forget(a.key);
    expect(states(b)).toEqual(['b:sending']);
  });
});

describe('a new conversation', () => {
  it('moves every message to the conversation once it exists', async () => {
    const b = open();
    b.add(1, fresh, 'a');
    b.add(1, fresh, 'b');
    await requests[0].ok({ conversationId: 7 });
    expect(created).toEqual([['aa', 7]]);
    expect(b.items.map((m) => m.to)).toEqual([
      { kind: 'conversation', id: 7 },
      { kind: 'conversation', id: 7 },
    ]);
    expect(requests[1].m.to).toEqual({ kind: 'conversation', id: 7 });
  });

  it('opens with the second message when the first fails, which then goes there too', async () => {
    const b = open();
    const a = b.add(1, fresh, 'a');
    b.add(1, fresh, 'b');
    await requests[0].fail(new ApiError(500, 'boom'));
    expect(requests[1].m.to).toEqual(fresh);
    await requests[1].ok({ conversationId: 7 });
    b.retry(a.key);
    expect(requests[2].m).toMatchObject({ text: 'a', to: { kind: 'conversation', id: 7 } });
  });

  it('is listed until the server lists it', async () => {
    const b = open();
    b.add(1, fresh, 'first line\nmore');
    b.add(1, fresh, 'b');
    b.add(2, { ...fresh, conversationKey: 'bb' }, 'other project');
    await requests[0].fail(new ApiError(500, 'boom'));
    expect(newConversations(b.items, 1, [undefined])).toEqual([{ key: 'aa', title: 'first line', failed: true }]);
    expect(newConversations(b.items, 1, ['aa'])).toEqual([]);
  });
});

describe('storage', () => {
  it('keeps a failed message, and sends nothing on its own after a restart', async () => {
    const b = open();
    b.add(1, chat, 'a');
    await requests[0].fail(new ApiError(500, 'boom'));
    failed = [];

    const again = open();
    expect(states(again)).toEqual(['a:failed']);
    await again.restore();
    expect(states(again)).toEqual(['a:failed']);
    expect(again.items[0].error).toBe('boom');
    expect(requests).toHaveLength(1);
    expect(failed).toEqual([]); // nothing new to tell
  });

  it('looks up a message that was on its way', async () => {
    const b = open();
    b.add(1, chat, 'arrived');
    b.add(1, chat, 'lost');
    b.add(1, run, 'gone');
    const answers: Record<string, Found | undefined> = { arrived: { received: true }, lost: { received: false }, gone: undefined };

    const again = open({ find: async (m) => answers[m.text] });
    expect(states(again)).toEqual(['arrived:checking', 'lost:checking', 'gone:checking']);
    await again.restore();
    expect(states(again)).toEqual(['arrived:sent', 'lost:failed']);
    expect(again.items[1].error).toBe('The app was closed before this message was sent.');
    expect(store.length).toBe(1);
    expect(failed).toEqual(['lost']);
    expect(requests.map((r) => r.m.text)).toEqual(['arrived', 'gone']); // the first visit's
  });

  it('finds the conversation a lost answer was about', async () => {
    open().add(1, fresh, 'a');
    const again = open({ find: async () => ({ received: true, conversationId: 7 }) });
    await again.restore();
    expect(created).toEqual([['aa', 7]]);
    expect(states(again)).toEqual(['a:sent']);
  });

  it('fails a message it cannot look up', async () => {
    open().add(1, chat, 'a');
    const again = open({ find: () => Promise.reject(new TypeError('Failed to fetch')) });
    await again.restore();
    expect(states(again)).toEqual(['a:failed']);
  });

  it('forgets a message that was sent or deleted', async () => {
    const b = open();
    b.add(1, chat, 'a');
    const r = b.add(1, run, 'r');
    expect(store.length).toBe(2);
    await requests[0].ok();
    b.forget(r.key);
    expect(store.length).toBe(0);
  });

  it('works without storage, and ignores what is not a message', async () => {
    const b = open({ store: null });
    b.add(1, chat, 'a');
    await requests[0].ok();
    expect(states(b)).toEqual(['a:sent']);
    store.setItem('ra-unsent/x', '{broken');
    store.setItem('ra-project', '1');
    expect(open().items).toEqual([]);
  });

  it('follows another tab', async () => {
    const b = open();
    const other: Unsent = { key: 'k', projectId: 1, to: chat, text: 'x', at: 1, state: 'failed', error: 'e' };
    b.stored('ra-unsent/k', JSON.stringify(other));
    expect(states(b)).toEqual(['x:failed']);
    b.stored('ra-unsent/k', null);
    expect(b.items).toEqual([]);
    const mine = b.add(1, chat, 'mine');
    b.stored(`ra-unsent/${mine.key}`, null);
    expect(states(b)).toEqual(['mine:sending']);
  });
});

it('names places apart', () => {
  expect(new Set([placeOf(chat), placeOf(run), placeOf(fresh), placeOf({ kind: 'run', ticketId: 1, runId: 5 })]).size).toBe(4);
});

it('makes a different key each time', () => {
  expect(newKey()).toMatch(/^[0-9a-f]{32}$/);
  expect(newKey()).not.toBe(newKey());
});

it('puts an edited message before the text already typed', () => {
  expect(editText('failed', '')).toBe('failed');
  expect(editText('failed', 'typed ')).toBe('failed\n\ntyped ');
  expect(editText('failed', 'typed', ' ')).toBe('failed typed');
});

it('says why a send failed', () => {
  expect(failure(new ApiError(409, 'busy'))).toEqual({ error: 'busy', ended: false });
  expect(failure(new TypeError('Load failed')).error).toMatch(/Could not reach the server/);
});
