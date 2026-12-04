<script lang="ts">
  import { api } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import { canMerge, mergeBlock } from '../lib/merge';
  import type { PullRequest } from '../lib/types';
  import Sheet from './Sheet.svelte';

  // The Merge… button, why it is disabled, and its confirmation sheet; shared
  // by the PR panel and the Proof tab so the two always behave the same.
  let { pr, projectId, onmerged }: { pr: PullRequest; projectId: number; onmerged: () => void } = $props();

  let confirming = $state(false);
  let merging = $state(false);
  const why = $derived(mergeBlock(pr));

  async function merge() {
    merging = true;
    const res = await app.attempt(() => api.merge(projectId, pr.number, pr.headSha));
    merging = false;
    if (!res) return;
    confirming = false;
    app.notify(`Merged #${pr.number}`);
    onmerged();
  }
</script>

<button class="btn primary" type="button" disabled={!canMerge(pr)} onclick={() => (confirming = true)}>Merge…</button>
{#if why}<span class="muted small">{why}</span>{/if}

<Sheet bind:open={confirming} title="Merge #{pr.number}?">
  <p><strong>{pr.title}</strong></p>
  <p class="muted">Merges into the default branch using the repository’s merge method. Only you can merge; agents cannot.</p>
  {#if pr.ci !== 'success'}<p class="warn">CI is not green ({pr.ci}).</p>{/if}
  {#snippet footer()}
    <button class="btn grow" type="button" onclick={() => (confirming = false)}>Cancel</button>
    <button class="btn primary grow" type="button" disabled={merging} onclick={merge}>{merging ? 'Merging…' : 'Merge pull request'}</button>
  {/snippet}
</Sheet>

<style>
  .warn {
    color: var(--bad);
  }
</style>
