<script lang="ts" module>
  /** An image picked before what it belongs to exists; `id` is its upload id once stored. */
  export type Queued = { key: number; file: File; url: string; id?: string; error?: string };
</script>

<script lang="ts">
  import { untrack } from 'svelte';
  import { api } from '../lib/api';
  import { errorText } from '../lib/format';
  import { prepareImage, refusal } from '../lib/images';
  import Icon from './Icon.svelte';

  // Images upload to the project as soon as they are added; the caller sends
  // the ids of the ones that made it. A failed one stays with a Retry.
  let {
    projectId,
    queued = $bindable([]),
    existing = 0,
  }: {
    projectId: number;
    queued?: Queued[];
    /** Images already on the ticket, counted against the limit. */
    existing?: number;
  } = $props();

  let refused = $state<string | null>(null);
  let input = $state<HTMLInputElement>();
  let nextKey = 0;

  async function upload(q: Queued) {
    q.error = undefined;
    try {
      q.id = (await api.uploadImage(projectId, q.file)).id;
    } catch (e) {
      q.error = errorText(e);
    }
  }

  /** Queues and uploads files; a refused one is reported and skipped. */
  export async function add(files: File[]) {
    refused = null;
    for (const f of files) {
      let file: File;
      try {
        file = await prepareImage(f);
      } catch (e) {
        refused = `${f.name}: ${errorText(e)}`;
        continue;
      }
      const why = refusal(file, existing + queued.length);
      if (why) {
        refused = `${f.name}: ${why}`;
        continue;
      }
      queued.push({ key: nextKey++, file, url: URL.createObjectURL(file) });
      upload(queued[queued.length - 1]);
    }
    if (input) input.value = '';
  }

  /** Drops every queued image. */
  export function clear() {
    for (const q of queued) URL.revokeObjectURL(q.url);
    queued = [];
    refused = null;
  }

  function unqueue(key: number) {
    const q = queued.find((x) => x.key === key);
    if (q) URL.revokeObjectURL(q.url);
    queued = queued.filter((x) => x.key !== key);
  }

  // Uploads belong to the project they were made in; the queue outlives a
  // project switch, so drop them then.
  let queuedFor: number | null = null;
  $effect(() => {
    const id = projectId;
    if (queuedFor !== null && id !== queuedFor) untrack(clear);
    queuedFor = id;
  });
</script>

<div class="images">
  {#if queued.length}
    <ul class="queue" aria-label="Images">
      {#each queued as q, i (q.key)}
        <li class={{ failed: q.error }}>
          <img src={q.url} alt="Image {i + 1}" />
          <span class="num" aria-hidden="true">{i + 1}</span>
          <button type="button" class="remove" aria-label="Remove image {i + 1}" onclick={() => unqueue(q.key)}><Icon name="close" size={14} /></button>
          {#if q.error}
            <button type="button" class="state retry" onclick={() => upload(q)} title={q.error}>Retry</button>
          {:else if !q.id}
            <span class="state">Uploading…</span>
          {/if}
        </li>
      {/each}
    </ul>
  {/if}
  <button class="btn small" type="button" onclick={() => input?.click()}><Icon name="plus" size={16} /> Add images</button>
  <input bind:this={input} type="file" accept="image/*" multiple hidden onchange={(e) => add(Array.from(e.currentTarget.files ?? []))} />
  {#each queued.filter((q) => q.error) as q (q.key)}
    <p class="error" role="alert">Image {queued.indexOf(q) + 1} did not upload: {q.error}</p>
  {/each}
  {#if refused}<p class="error" role="alert">{refused}</p>{/if}
</div>

<style>
  .images {
    display: grid;
    gap: 10px;
  }
  .images > .btn {
    justify-self: start;
  }
  .queue {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(84px, 1fr));
    gap: 8px;
  }
  .queue li {
    position: relative;
    aspect-ratio: 1;
    border: 1px solid var(--line);
    border-radius: var(--r-m);
    overflow: hidden;
    background: var(--sunken);
  }
  .queue li.failed {
    border-color: var(--bad);
  }
  .queue img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }
  .num,
  .remove,
  .state {
    position: absolute;
    background: rgb(0 0 0 / 62%);
    color: #fff;
    border: 0;
    font-size: 0.76rem;
    font-weight: 600;
  }
  .num {
    top: 4px;
    left: 4px;
    min-width: 20px;
    height: 20px;
    border-radius: 10px;
    display: grid;
    place-items: center;
    padding: 0 5px;
  }
  .remove {
    top: 2px;
    right: 2px;
    width: 28px;
    height: 28px;
    border-radius: 14px;
    display: grid;
    place-items: center;
    cursor: pointer;
  }
  .state {
    left: 0;
    right: 0;
    bottom: 0;
    padding: 4px;
    text-align: center;
  }
  .retry {
    background: var(--bad);
    cursor: pointer;
  }
  .error {
    color: var(--bad);
    font-size: 0.88rem;
    margin: 0;
  }
</style>
