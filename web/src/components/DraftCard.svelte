<script lang="ts">
  import { app } from '../lib/app.svelte';
  import { linkTickets } from '../lib/markdown';
  import { href } from '../lib/router.svelte';
  import type { Project, TicketDraft } from '../lib/types';
  import Markdown from './Markdown.svelte';

  let { project, draft, oncreate }: { project: Project; draft: TicketDraft; oncreate: (start: boolean) => Promise<void> } = $props();

  /** The button being created with: Create & start (true) or Create (false); null when idle. */
  let busy = $state<boolean | null>(null);

  /** The settings the Manager set that differ from the project's defaults. */
  const settings = $derived(
    [
      draft.agent && draft.agent !== project.agent ? (app.agent(draft.agent)?.label ?? draft.agent) : '',
      draft.model && draft.model !== project.model ? app.modelLabel(draft.agent || project.agent, draft.model) : '',
      draft.effort && draft.effort !== project.effort ? `effort ${draft.effort}` : '',
      draft.prototypes ? 'prototypes' : '',
    ].filter(Boolean),
  );

  async function create(start: boolean) {
    busy = start;
    try {
      await oncreate(start);
    } finally {
      busy = null;
    }
  }
</script>

<article class={['draft', { replaced: !!draft.replacedBy && !draft.ticketId }]} aria-label="Ticket draft">
  <p class="kicker">Ticket draft</p>
  <h2>{draft.title}</h2>
  <div class="idea"><Markdown src={linkTickets(draft.idea, project.id)} /></div>
  {#if settings.length}
    <div class="row wrap meta">
      {#each settings as s (s)}<span class="badge">{s}</span>{/each}
    </div>
  {/if}
  {#if draft.ticketId}
    <p class="done">Created <a href={href({ name: 'ticket', projectId: project.id, ticketId: draft.ticketId, tab: '' })}>#{draft.ticketId}</a></p>
  {:else if draft.replacedBy}
    <p class="muted small">Replaced by a newer draft below; this one can no longer be created.</p>
  {:else}
    {#if draft.error}<p class="error">{draft.error}</p>{/if}
    <div class="row wrap actions">
      <button class="btn" type="button" disabled={busy !== null} onclick={() => create(false)}>{busy === false ? 'Creating…' : 'Create'}</button>
      <button class="btn primary" type="button" disabled={busy !== null} onclick={() => create(true)}>{busy === true ? 'Creating…' : 'Create & start'}</button>
    </div>
  {/if}
</article>

<style>
  .draft {
    border: 1px solid var(--primary);
    border-radius: 14px;
    padding: 10px 12px;
    background: var(--surface);
    display: grid;
    gap: 6px;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .draft.replaced {
    border-color: var(--line);
    opacity: 0.6;
  }
  .kicker {
    margin: 0;
    font-size: 0.72rem;
    text-transform: uppercase;
    letter-spacing: 0.04em;
    color: var(--muted);
  }
  h2 {
    margin: 0;
    font-size: 1rem;
  }
  .meta {
    gap: 6px;
  }
  .done {
    margin: 0;
    font-weight: 600;
  }
  .error {
    margin: 0;
    background: var(--bad-soft);
    color: var(--bad);
    padding: 6px 8px;
    border-radius: var(--r-s);
    font-size: 0.84rem;
  }
  .actions {
    gap: 8px;
    justify-self: start;
  }
</style>
