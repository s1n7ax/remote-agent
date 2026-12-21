<script lang="ts">
  import { artifactUrl } from '../lib/api';
  import { roundFiles } from '../lib/reverify';
  import type { Artifact, Round } from '../lib/types';
  import Icon from './Icon.svelte';

  // The files an agent attached to a round (a workflow patch it may not
  // push), as download links above its questions.
  let { round, records }: { round: Round; records?: Record<string, Artifact> } = $props();
  const files = $derived(roundFiles(round, records, artifactUrl));

  function kb(n: number | undefined): string {
    if (n === undefined) return '';
    return n < 1024 ? `${n} B` : `${(n / 1024).toFixed(1)} KB`;
  }
</script>

{#if files.length}
  <ul class="files" aria-label="Files attached to round {round.n}">
    {#each files as f (f.id)}
      <li>
        <a class="btn" href={f.href} download={f.name}><Icon name="down" size={16} /> {f.name}</a>
        {#if f.size !== undefined}<span class="muted small">{kb(f.size)}</span>{/if}
      </li>
    {/each}
  </ul>
{/if}

<style>
  .files {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 6px;
  }
  .files li {
    display: flex;
    gap: 8px;
    align-items: center;
    flex-wrap: wrap;
  }
  .files a {
    max-width: 100%;
    overflow-wrap: anywhere;
  }
</style>
