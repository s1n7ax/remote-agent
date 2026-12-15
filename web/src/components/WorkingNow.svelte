<script lang="ts">
  import { app } from '../lib/app.svelte';
  import { duration, workingMs } from '../lib/format';
  import { href } from '../lib/router.svelte';
  import type { WorkingRun } from '../lib/types';
  import { byWorkingTime, workLabel } from '../lib/working';
  import Sheet from './Sheet.svelte';

  /** The header's “N working” count and the working list it opens. Look only: rows open the ticket's log. */
  let { working }: { working: WorkingRun[] } = $props();
  let open = $state(false);

  // The working time ticks while the list is open.
  let now = $state(Date.now());
  $effect(() => {
    if (!open) return;
    now = Date.now();
    const id = setInterval(() => (now = Date.now()), 1000);
    return () => clearInterval(id);
  });
  const rows = $derived(byWorkingTime(working, now));
</script>

{#if working.length}
  <button class="count" type="button" onclick={() => (open = true)} aria-haspopup="dialog" title="Runs working right now, in every project">
    <span class="n">{working.length}</span> working
  </button>
{/if}

<Sheet bind:open title="Working now">
  {#if rows.length}
    <ul class="list">
      {#each rows as w (w.run.id)}
        <li>
          <a class="row" href={href({ name: 'ticket', projectId: w.projectId, ticketId: w.ticketId, tab: 'log' })} onclick={() => (open = false)}>
            <span class="top">
              <span class="where">{w.projectName} · #{w.ticketId}</span>
              <span class={['time', { paused: w.run.status === 'paused' }]}>{duration(workingMs(w.run, now) ?? 0)}</span>
            </span>
            <span class="title">{w.title}</span>
            <span class="meta">
              <span class="badge">{workLabel(w)}</span>
              {#if w.lane}<span class="badge strong" title="Working on top of the parallel-run limit, so its questions reach you sooner">question lane</span>{/if}
              {#if w.run.status === 'paused'}<span class="badge strong">paused</span>{/if}
              <span class="badge">{[app.agent(w.run.agent)?.label ?? w.run.agent, w.run.model && app.modelLabel(w.run.agent, w.run.model), w.run.effort].filter(Boolean).join(' · ')}</span>
            </span>
          </a>
        </li>
      {/each}
    </ul>
  {:else}
    <p class="muted">Nothing is working right now.</p>
  {/if}
</Sheet>

<style>
  .count {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    flex: none;
    height: 28px;
    padding: 0 10px 0 4px;
    border: 0;
    border-radius: 999px;
    background: color-mix(in srgb, var(--lamp-working) 14%, transparent);
    color: var(--ink);
    font: inherit;
    font-size: 0.78rem;
    font-weight: 600;
    white-space: nowrap;
    cursor: pointer;
  }
  .n {
    min-width: 20px;
    height: 20px;
    padding: 0 5px;
    border-radius: 999px;
    display: inline-grid;
    place-items: center;
    background: var(--lamp-working);
    color: var(--on-lamp-working, var(--on-lamp));
    font-variant-numeric: tabular-nums;
  }
  .list {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 8px;
  }
  .row {
    display: grid;
    gap: 6px;
    padding: 10px 12px;
    border-radius: var(--r-m);
    background: var(--raised);
    box-shadow: var(--shadow-card);
    border-left: 3px solid var(--lamp-working);
    color: inherit;
    text-decoration: none;
  }
  .top {
    display: flex;
    justify-content: space-between;
    gap: 8px;
    font-size: 0.78rem;
    color: var(--ink-2);
  }
  .where {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .time {
    flex: none;
    font-weight: 600;
    color: var(--ink);
    font-variant-numeric: tabular-nums;
  }
  .time.paused {
    color: var(--ink-2);
  }
  .title {
    font-size: 0.95rem;
    font-weight: 500;
    line-height: 1.3;
  }
  .meta {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
  }
  .badge.strong {
    font-weight: 600;
  }
  @media (min-width: 900px) {
    .count {
      font-size: 0.85rem;
    }
  }
</style>
