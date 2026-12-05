<script lang="ts">
  import { api } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import type { TicketImage } from '../lib/types';
  import Gallery from './Gallery.svelte';
  import Icon from './Icon.svelte';

  // Lists a ticket's images and removes them. Adding (the button, a paste
  // or a drop anywhere on the ticket) is the ticket screen's: it works
  // while this panel is tucked away.
  let {
    ticketId,
    images = $bindable(),
    adding,
    error,
    onadd,
  }: { ticketId: number; images: TicketImage[]; adding: boolean; error: string | null; onadd: (files: File[]) => void } = $props();

  let input = $state<HTMLInputElement>();

  async function remove(i: number) {
    const im = images[i];
    if (!confirm(`Remove image ${im.n}? Runs that start from now on won't see it.`)) return;
    const ok = await app.attempt(() => api.removeImage(ticketId, im.n), `Image ${im.n} removed`);
    if (ok) images = images.filter((x) => x.n !== im.n);
  }
</script>

<section class="panel images" aria-label="Images">
  <div class="row head">
    <h2>Images</h2>
    <button class="btn small" type="button" disabled={adding} onclick={() => input?.click()}>
      <Icon name="plus" size={16} />
      {adding ? 'Adding…' : 'Add'}
    </button>
    <input
      bind:this={input}
      type="file"
      accept="image/*"
      multiple
      hidden
      onchange={(e) => {
        onadd(Array.from(e.currentTarget.files ?? []));
        e.currentTarget.value = '';
      }} />
  </div>
  {#if images.length}
    <Gallery ids={images.map((im) => im.artifactId)} numbers={images.map((im) => im.n)} label="Image" aspect="1" min="76px" onremove={remove} />
  {:else}
    <p class="muted small">Screenshots or photos the agent should look at. Refer to them by number in your text. You can also paste or drop them anywhere on the ticket.</p>
  {/if}
  {#if error}<p class="error" role="alert">{error}</p>{/if}
</section>

<style>
  .images {
    gap: 10px;
  }
  .head {
    justify-content: space-between;
    align-items: center;
  }
  .head h2 {
    margin: 0;
  }
  .error {
    color: var(--bad);
    font-size: 0.88rem;
    margin: 0;
  }
</style>
