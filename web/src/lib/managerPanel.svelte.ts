// The Manager panel: open or closed, the conversation each project shows, and
// half-typed messages. It lives outside the routes, so moving between screens
// never touches it.

import { newPlace, placeOf } from './outbox';
import { href, router, type Route } from './router.svelte';

const OPEN = 'ra-manager-open';
const SHOWN = 'ra-manager-shown';

/** The width from which the panel is a sidebar; below it, it is a sheet over the page. Same as the CSS. */
const isWide = () => matchMedia('(min-width: 900px)').matches;

/** The conversation a panel shows, by its id or by its key while the server has not created it; neither is the list. */
export interface Shown {
  conversationId?: number;
  conversationKey?: string;
}

function read(storage: () => Storage, key: string): string | null {
  try {
    return storage().getItem(key);
  } catch {
    return null; // storage unavailable
  }
}

function write(storage: () => Storage, key: string, value: string): void {
  try {
    storage().setItem(key, value);
  } catch {
    // storage unavailable
  }
}

function readShown(): Record<number, Shown> {
  try {
    return JSON.parse(read(() => sessionStorage, SHOWN) ?? '{}');
  } catch {
    return {};
  }
}

/** Whether the current history entry is the one an open sheet added, which the back gesture takes away. */
const onSheetEntry = () => !!history.state?.managerSheet;

class ManagerPanel {
  /** A computer remembers it across reloads; a phone starts with the page, not covered by the sheet. */
  open = $state(isWide() && read(() => localStorage, OPEN) === '1');
  #shown = $state.raw(readShown());
  /** Half-typed messages, by the place they are for: see `placeOf`, and `p<project>` for a new conversation. */
  texts = $state<Record<string, string>>({});

  constructor() {
    // Any step through the history away from the sheet's own entry closes it: the back gesture, or a link.
    window.addEventListener('popstate', () => {
      if (!isWide() && !onSheetEntry()) this.open = false;
    });
  }

  set(open: boolean): void {
    this.open = open;
    if (isWide()) write(() => localStorage, OPEN, open ? '1' : '0');
    if (!open && onSheetEntry()) history.back();
    else if (open && !isWide() && !onSheetEntry()) history.pushState({ managerSheet: true }, '');
  }

  shown(projectId: number): Shown {
    return this.#shown[projectId] ?? {};
  }

  /** Moves the project's panel to a conversation, or to its list; a closed panel stays closed. */
  pick(projectId: number, { conversationId, conversationKey }: Shown = {}): void {
    this.#setShown({ ...this.#shown, [projectId]: { conversationId, conversationKey } });
  }

  /** Opens the panel on a conversation of the project, or on its list. */
  show(projectId: number, shown?: Shown): void {
    this.pick(projectId, shown);
    if (!this.open) this.set(true);
  }

  /** The conversation written under a key exists: its panel stays on it, and its half-typed message moves along. */
  adopt(key: string, id: number): void {
    const of = (s: Shown) => (s.conversationKey === key ? { ...s, conversationId: id } : s);
    this.#setShown(Object.fromEntries(Object.entries(this.#shown).map(([p, s]) => [p, of(s)])));
    const [from, to] = [newPlace(key), placeOf({ kind: 'conversation', id })];
    if (this.texts[from]) this.texts[to] = this.texts[from];
    delete this.texts[from];
  }

  /** Deleted conversations give way to the list. */
  forget(ids: number[]): void {
    this.#setShown(Object.fromEntries(Object.entries(this.#shown).filter(([, s]) => s.conversationId === undefined || !ids.includes(s.conversationId))));
    for (const id of ids) delete this.texts[placeOf({ kind: 'conversation', id })];
  }

  /** Whether the open panel covers the page, so following a link must close it. */
  get covers(): boolean {
    return this.open && !isWide();
  }

  /** Closes the sheet and goes to a screen, which takes the place of the sheet's history entry. */
  leaveTo(r: Route): void {
    const here = router.route;
    const already = r.name === 'ticket' && here.name === 'ticket' && here.ticketId === r.ticketId && !r.tab;
    if (already || href(r) === href(here)) return this.set(false);
    this.open = false;
    const replace = onSheetEntry();
    if (replace) history.replaceState(null, ''); // no longer the sheet's
    router.go(r, replace);
  }

  #setShown(shown: Record<number, Shown>): void {
    this.#shown = shown;
    write(() => sessionStorage, SHOWN, JSON.stringify(shown));
  }
}

export const managerPanel = new ManagerPanel();
