<script lang="ts">
  import { disk, diskPercent, load, pct } from '../lib/system';
  import type { SystemSample } from '../lib/types';

  /** The server's load in the top bar: full on wide screens, label over value on phones. */
  let { sample }: { sample: SystemSample } = $props();
  const dp = $derived(diskPercent(sample));
  const full = $derived(disk(sample));
</script>

<div class="stats" role="group" aria-label="Server load">
  <span class="stat {load(sample.cpu)}" title="Server CPU use: {pct(sample.cpu)}">
    <span class="k">CPU</span><span class="v">{pct(sample.cpu)}</span>
  </span>
  <span class="stat {load(sample.ram)}" title="Server memory use: {pct(sample.ram)}">
    <span class="k">RAM</span><span class="v">{pct(sample.ram)}</span>
  </span>
  <span class="stat {load(dp)}" title="Server disk used: {full}">
    <span class="k">Disk</span><span class="v wide">{full}</span><span class="v narrow">{disk(sample, true)}</span>
  </span>
</div>

<style>
  .stats {
    display: flex;
    align-items: center;
    gap: 10px;
    flex: none;
    margin-left: auto;
    font-size: 0.78rem;
    font-variant-numeric: tabular-nums;
    color: var(--ink-2);
    white-space: nowrap;
  }
  /* Phones: a small label over each value. */
  .stat {
    display: inline-flex;
    flex-direction: column;
    align-items: center;
    line-height: 1.15;
  }
  .k {
    font-size: 0.62rem;
    font-weight: 600;
    letter-spacing: 0.03em;
    text-transform: uppercase;
  }
  .v {
    font-weight: 600;
    color: var(--ink);
  }
  .wide {
    display: none;
  }
  .warn .v {
    color: var(--attention-ink);
  }
  .high .v {
    color: var(--bad);
  }
  @media (min-width: 900px) {
    .stats {
      gap: 14px;
      font-size: 0.85rem;
    }
    .stat {
      flex-direction: row;
      align-items: baseline;
      gap: 5px;
    }
    .k {
      font-size: inherit;
      font-weight: 500;
      letter-spacing: 0;
      text-transform: none;
    }
    .wide {
      display: inline;
    }
    .narrow {
      display: none;
    }
  }
</style>
