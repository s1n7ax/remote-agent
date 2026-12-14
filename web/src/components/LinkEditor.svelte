<script lang="ts">
  import { onMount } from 'svelte';
  import { ApiError, api } from '../lib/api';
  import { errorText, ticketRef } from '../lib/format';
  import { href } from '../lib/router.svelte';
  import { resolveLinkTarget } from '../lib/ticketId';
  import { LINK_LABEL, STATUSES, STATUS_LABEL, type LinkKind, type Ticket, type TicketLink } from '../lib/types';
  import Icon from './Icon.svelte';

  // Lists a ticket's links and adds or removes them. Candidates are the
  // project's other tickets (jobs excluded), picked from the drop-down or
  // by typing a ticket ID; the server refuses loops. The drop-down offers
  // what the board shows; a typed ID the board leaves out (an older Done
  // ticket) is looked up by itself.
  let {
    projectId,
    selfId,
    links,
    kinds,
    onadd,
    onremove,
  }: {
    projectId: number;
    selfId?: number;
    links: TicketLink[];
    kinds: LinkKind[];
    onadd: (to: Ticket, kind: LinkKind) => Promise<void> | void;
    onremove: (l: TicketLink) => Promise<void> | void;
  } = $props();

  /** Every ticket on the project's board, jobs included; Done holds only the newest. */
  let board = $state<Ticket[]>([]);
  let boardLoaded = $state(false);
  /** Tickets and jobs of this project that a typed ID found off the board. */
  let found = $state<Ticket[]>([]);
  /** Typed IDs that are no ticket or job of this project. */
  let absent = $state<number[]>([]);
  /** Why looking up a typed ID failed; typing again retries. */
  let lookupError = $state<{ id: number; message: string }>();
  // svelte-ignore state_referenced_locally
  let kind = $state<LinkKind>(kinds[0]);
  let to = $state('');
  /** A typed or pasted ticket ID; it takes over from the drop-down. */
  let idText = $state('');
  let busy = $state(false);

  onMount(async () => {
    try {
      const b = await api.board(projectId);
      board = STATUSES.flatMap((s) => b.columns[s] ?? []);
      boardLoaded = true;
    } catch {
      board = [];
    }
  });

  const candidates = $derived(board.filter((t) => t.kind !== 'job' && t.id !== selfId).sort((a, b) => (b.issue ?? b.id) - (a.issue ?? a.id)));
  const offered = $derived(candidates.filter((t) => !links.some((l) => !l.deleted && l.ticketId === t.id && l.kind === kind)));
  const resolved = $derived(
    !idText.trim() || boardLoaded
      ? resolveLinkTarget(idText, [...board, ...found], links, kind, selfId, absent)
      : { error: 'The board could not be loaded yet; try again in a moment.' },
  );
  const typed = $derived(resolved && 'lookup' in resolved && lookupError?.id === resolved.lookup ? { error: lookupError.message } : resolved);

  // Looks up a typed ID the board leaves out, once the typing pauses.
  $effect(() => {
    if (!resolved || !('lookup' in resolved)) return;
    const id = resolved.lookup;
    const timer = setTimeout(() => lookUp(id), 300);
    return () => clearTimeout(timer);
  });

  async function lookUp(id: number) {
    try {
      const { ticket } = await api.ticket(id);
      // A Manager conversation is a ticket only in the database.
      if (ticket.projectId === projectId && ticket.kind !== 'manager') found = [...found, ticket];
      else absent = [...absent, id];
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) absent = [...absent, id];
      else lookupError = { id, message: `Could not look up #${id}: ${errorText(e)}` };
    }
  }
  const pick = $derived(typed ? ('ticket' in typed ? typed.ticket : undefined) : candidates.find((c) => c.id === +to));

  /** A typed ID takes over from the drop-down, and typing again retries a failed lookup. */
  function typing() {
    to = '';
    lookupError = undefined;
  }

  async function add() {
    const t = pick;
    if (!t) return;
    busy = true;
    try {
      await onadd(t, kind);
      to = '';
      idText = '';
    } finally {
      busy = false;
    }
  }

  async function remove(l: TicketLink) {
    busy = true;
    try {
      await onremove(l);
    } finally {
      busy = false;
    }
  }
</script>

<div class="links">
  {#each ['depends_on', 'blocks', 'related'] as const as k (k)}
    {@const list = links.filter((l) => l.kind === k)}
    {#if list.length}
      <div class="group">
        <h3>{LINK_LABEL[k]}</h3>
        <ul>
          {#each list as l (l.id)}
            <li style:--lamp="var(--lamp-{l.status ?? 'backlog'})">
              {#if l.deleted}
                <span class="target"><span class="ref">{ticketRef(l)}</span> <span class="title">{l.title}</span></span>
                <span class="badge">deleted</span>
              {:else}
                <a class="target" href={href({ name: 'ticket', projectId, ticketId: l.ticketId, tab: '' })}>
                  <span class="ref">{ticketRef(l)}</span> <span class="title">{l.title}</span>
                </a>
                <span class="badge status"><span class="lamp"></span>{l.wontDo ? "Won't do" : l.status ? STATUS_LABEL[l.status] : ''}</span>
              {/if}
              <button class="icon-btn" type="button" aria-label="Remove link to {ticketRef(l)}" disabled={busy} onclick={() => remove(l)}>
                <Icon name="x" size={18} />
              </button>
            </li>
          {/each}
        </ul>
      </div>
    {/if}
  {/each}
  {#if !links.length}<p class="muted small">No linked tickets.</p>{/if}
  <div class="add">
    <select bind:value={kind} aria-label="Link kind">
      {#each kinds as k (k)}<option value={k}>{LINK_LABEL[k]}</option>{/each}
    </select>
    <select bind:value={to} aria-label="Ticket to link" onchange={() => (idText = '')}>
      <option value="">Pick a ticket…</option>
      {#each offered as t (t.id)}<option value={String(t.id)}>{ticketRef(t)} {t.title} ({STATUS_LABEL[t.status]})</option>{/each}
    </select>
    <button class="btn" type="button" disabled={busy || !pick} onclick={add}>Add</button>
    <input class="by-id" type="text" inputmode="numeric" autocomplete="off" placeholder="…or a ticket ID, like #112" aria-label="Ticket ID to link" bind:value={idText} oninput={typing} />
    {#if typed}
      <p class={['resolved', 'small', { bad: 'error' in typed }]} role="status">
        {#if 'ticket' in typed}{ticketRef(typed.ticket)} {typed.ticket.title} ({STATUS_LABEL[typed.ticket.status]}){:else if 'error' in typed}{typed.error}{:else}Looking up #{typed.lookup}…{/if}
      </p>
    {/if}
  </div>
</div>

<style>
  /* One shrinkable column: a long title is cut short instead of
     widening the ticket page past a phone's screen. */
  .links,
  .group,
  ul {
    grid-template-columns: minmax(0, 1fr);
  }
  .links {
    display: grid;
    gap: 12px;
  }
  .group {
    display: grid;
    gap: 6px;
  }
  h3 {
    font-size: 0.82rem;
    font-weight: 600;
    color: var(--ink-2);
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 4px;
  }
  li {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 44px;
    padding-left: 10px;
    border-left: 3px solid var(--lamp);
    background: var(--raised);
    border-radius: var(--r-m);
  }
  .target {
    flex: 1;
    min-width: 0;
    color: inherit;
    text-decoration: none;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .ref {
    font-weight: 600;
  }
  .status {
    gap: 6px;
  }
  .lamp {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: var(--lamp);
  }
  .add {
    display: grid;
    grid-template-columns: minmax(0, 9rem) minmax(0, 1fr) auto;
    gap: 8px;
  }
  .by-id,
  .resolved {
    grid-column: 2 / -1;
  }
  .resolved {
    margin: 0;
    color: var(--ink-2);
    overflow-wrap: anywhere;
  }
  .resolved.bad {
    color: var(--bad);
  }
</style>
