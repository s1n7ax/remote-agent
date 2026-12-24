<script lang="ts">
  import { app } from '../lib/app.svelte';
  import { clock, errorText } from '../lib/format';
  import type { Unsent } from '../lib/outbox';
  import { outbox } from '../lib/outbox.svelte';
  import Icon from './Icon.svelte';

  // The bubble of a message the server has not confirmed: on its way, or
  // failed with what can be done about it. Without onedit nobody is there to
  // read it, so it can only be copied or deleted.
  let { m, onedit, ondelete }: { m: Unsent; onedit?: (text: string) => void; ondelete?: () => void } = $props();

  const failed = $derived(m.state === 'failed');

  function edit() {
    outbox.forget(m.key);
    onedit?.(m.text);
  }

  function remove() {
    outbox.forget(m.key);
    ondelete?.();
  }

  async function copy() {
    try {
      await navigator.clipboard.writeText(m.text);
      app.notify('Message copied');
    } catch (e) {
      app.notify(`Could not copy: ${errorText(e)}`, 'error');
    }
  }
</script>

<div class={['unsent', { failed }]}>
  <p>{m.text}</p>
  {#if failed}
    <p class="why" role="alert">Not sent: {m.error}</p>
    <div class="actions">
      {#if onedit}
        <button class="btn small" type="button" onclick={() => outbox.retry(m.key)}><Icon name="retry" size={14} /> Retry</button>
        <button class="btn small" type="button" onclick={edit}><Icon name="pencil" size={14} /> Edit</button>
      {:else}
        <button class="btn small" type="button" onclick={copy}><Icon name="copy" size={14} /> Copy</button>
      {/if}
      <button class="btn small danger" type="button" onclick={remove}><Icon name="trash" size={14} /> Delete</button>
    </div>
  {:else if m.state === 'sent'}
    <time>{clock(new Date(m.at).toISOString())}</time>
  {:else}
    <span class="meta">Sending…</span>
  {/if}
</div>

<style>
  /* The same bubble as a logged message of the user's. */
  .unsent {
    justify-self: end;
    max-width: 85%;
    background: var(--primary);
    color: var(--primary-ink);
    padding: 8px 12px;
    border-radius: 14px 14px 4px 14px;
    display: grid;
    overflow-wrap: anywhere;
  }
  p {
    margin: 0;
    white-space: pre-wrap;
  }
  time,
  .meta {
    font-size: 0.72rem;
    opacity: 0.75;
    justify-self: end;
  }
  .failed {
    background: var(--bad-soft);
    color: var(--ink);
    border: 1px solid var(--bad);
    gap: 6px;
  }
  .why {
    color: var(--bad);
    font-size: 0.84rem;
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    justify-content: flex-end;
  }
</style>
