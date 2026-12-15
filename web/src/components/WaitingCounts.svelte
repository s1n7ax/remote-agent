<script lang="ts">
  import { STATUS_LABEL, WAITING_STATUSES } from '../lib/types';
  import type { StatusCounts } from '../lib/waiting';

  /** compact: number only (label kept for screen readers and the tooltip). */
  let { counts, compact = false }: { counts: StatusCounts; compact?: boolean } = $props();
  const shown = $derived(WAITING_STATUSES.filter((s) => (counts[s] ?? 0) > 0));
</script>

{#if shown.length}
  <span class={['waiting', { compact }]}>
    {#each shown as s (s)}
      <span class="pill" style:--lamp="var(--lamp-{s})" style:--on="var(--on-lamp-{s}, var(--on-lamp))" title="{counts[s]} {STATUS_LABEL[s]}">
        <span class="n">{counts[s]}</span><span class={{ sr: compact }}>{STATUS_LABEL[s]}</span>
      </span>
    {/each}
  </span>
{/if}

<style>
  .waiting {
    display: inline-flex;
    flex-wrap: wrap;
    gap: 4px;
  }
  .pill {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 22px;
    padding: 0 8px 0 3px;
    border-radius: 999px;
    font-size: 0.78rem;
    font-weight: 600;
    color: var(--ink);
    background: color-mix(in srgb, var(--lamp) 16%, transparent);
  }
  .n {
    min-width: 16px;
    height: 16px;
    padding: 0 4px;
    border-radius: 999px;
    display: inline-grid;
    place-items: center;
    background: var(--lamp);
    color: var(--on);
    font-size: 0.72rem;
    font-variant-numeric: tabular-nums;
  }
  /* The header: one line, however narrow; the project name gives way. */
  .compact {
    flex-wrap: nowrap;
  }
  .compact .pill {
    padding: 0;
    height: auto;
    background: none;
  }
  .compact .n {
    min-width: 18px;
    height: 18px;
  }
  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
  }
</style>
