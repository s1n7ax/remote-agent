<script lang="ts">
  import NewTicketButton from '../components/NewTicketButton.svelte';
  import TicketCard from '../components/TicketCard.svelte';
  import { liveBoard } from '../lib/liveBoard.svelte';
  import type { Project } from '../lib/types';

  let { project }: { project: Project } = $props();

  const live = liveBoard(() => project.id);
  const tickets = $derived(live.board?.columns.backlog ?? []);
</script>

<div class="backlog">
  <header>
    <h1>Backlog</h1>
    {#if live.board}<span class="muted">{tickets.length}</span>{/if}
  </header>
  {#if live.error}
    <div class="empty">
      <p>Could not load the backlog: {live.error}</p>
      <button class="btn" type="button" onclick={live.load}>Try again</button>
    </div>
  {:else if !live.board}
    <p class="muted">Loading…</p>
  {:else}
    <div class="cards">
      {#each tickets as t (t.id)}
        <TicketCard {t} />
      {:else}
        <p class="empty">The backlog is empty. A ticket you create without starting it waits here.</p>
      {/each}
    </div>
  {/if}
  <NewTicketButton {project} oncreated={live.load} />
</div>

<style>
  .backlog {
    --lamp: var(--lamp-backlog);
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 12px;
    /* room below the last card for the New ticket button */
    padding: 16px 16px calc(var(--nav-h) + var(--safe-b) + 84px);
  }
  header {
    display: flex;
    align-items: baseline;
    gap: 8px;
  }
  .cards {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 8px;
    align-items: start;
  }
  .cards .empty {
    grid-column: 1 / -1;
  }
  @media (min-width: 900px) {
    .cards {
      grid-template-columns: repeat(auto-fill, minmax(292px, 1fr));
      gap: 12px;
    }
  }
</style>
