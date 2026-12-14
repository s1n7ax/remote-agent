<script lang="ts">
  import { api } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import { filesOf, pastedFiles } from '../lib/images';
  import type { Ticket } from '../lib/types';
  import Sheet from './Sheet.svelte';
  import UploadQueue, { type Queued } from './UploadQueue.svelte';

  // Request changes… and its sheet: a required note and optional images. The
  // ticket goes back to a fix run on its PR.
  let {
    ticket,
    images: existing,
    onsent,
  }: {
    ticket: Ticket;
    /** How many images the ticket already has (the limit counts them). */
    images: number;
    onsent: (t: Ticket) => void;
  } = $props();

  let open = $state(false);
  let note = $state('');
  let busy = $state(false);
  let queued = $state<Queued[]>([]);
  let picker = $state<UploadQueue>();
  const uploading = $derived(queued.some((q) => !q.id && !q.error));
  const failed = $derived(queued.some((q) => q.error));
  const empty = $derived(!note.trim());

  function onpaste(e: ClipboardEvent) {
    const files = pastedFiles(e.clipboardData);
    if (!files.length) return;
    e.preventDefault();
    picker?.add(files);
  }

  async function send() {
    if (empty || uploading || failed) return;
    busy = true;
    const res = await app.attempt(
      () =>
        api.requestChanges(
          ticket.id,
          note.trim(),
          queued.map((q) => q.id!),
        ),
      'Changes requested',
    );
    busy = false;
    if (!res) return;
    note = '';
    picker?.clear();
    open = false;
    onsent(res);
  }
</script>

<button class="btn" type="button" onclick={() => (open = true)}>Request changes…</button>

<Sheet bind:open title="Request changes">
  <div
    class="drop"
    role="group"
    aria-label="Request changes"
    ondragover={(e) => e.preventDefault()}
    ondrop={(e) => {
      e.preventDefault();
      picker?.add(filesOf(e.dataTransfer));
    }}>
    <p class="small muted">
      The ticket goes back to work on the same branch{ticket.pr ? ` and PR #${ticket.pr}` : ''}: a fix run makes the change, then CI and testing run again and it
      comes back to In review. The note is posted on the PR; images stay on the board.
    </p>
    <label class="field">
      What should change? (required)
      <textarea bind:value={note} rows="5" {onpaste} placeholder="What is wrong, and what you expect instead."></textarea>
    </label>
    {#if empty}<p class="small muted" aria-live="polite">A note is required.</p>{/if}
    <UploadQueue bind:this={picker} projectId={ticket.projectId} {existing} bind:queued />
  </div>
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (open = false)}>Cancel</button>
    <button class="btn primary grow" type="button" disabled={busy || empty || uploading || failed} onclick={send}>{busy ? 'Sending…' : 'Send back to work'}</button>
  {/snippet}
</Sheet>

<style>
  .drop {
    display: grid;
    gap: 10px;
  }
  p {
    margin: 0;
  }
</style>
