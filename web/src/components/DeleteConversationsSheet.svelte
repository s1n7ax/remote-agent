<script lang="ts">
  import { api } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import { deleteTitle } from '../lib/manager';
  import { outbox } from '../lib/outbox.svelte';
  import type { Conversation } from '../lib/types';
  import Sheet from './Sheet.svelte';

  // The one confirmation for every Manager conversation delete: a single
  // conversation (from its row or from inside it), or "Delete all" of the
  // project's conversations. It deletes exactly the conversations it shows.
  let {
    open = $bindable(false),
    projectId,
    conversations,
    all = false,
    ondeleted,
  }: {
    open?: boolean;
    projectId: number;
    conversations: Conversation[];
    all?: boolean;
    /** Called after a delete that removed at least one conversation. */
    ondeleted?: () => void;
  } = $props();

  let forget = $state(false);
  let deleting = $state(false);

  const notices = $derived(conversations.filter((c) => c.holdsNotice).length);
  const answering = $derived(conversations.some((c) => c.answering || c.status === 'working'));

  // Unticked every time it opens.
  $effect(() => {
    if (open) forget = false;
  });

  async function remove() {
    const ids = conversations.map((c) => c.id);
    deleting = true;
    const ok = await app.attempt<unknown>(
      () => (!all && ids.length === 1 ? api.deleteConversation(ids[0], forget) : api.deleteConversations(projectId, ids, forget)),
      ids.length === 1 ? 'Conversation deleted' : 'Conversations deleted',
    );
    deleting = false;
    open = false;
    if (!ok) return;
    outbox.forgetConversations(ids);
    ondeleted?.();
  }
</script>

<Sheet bind:open title={deleteTitle(conversations, all)}>
  <p>This can't be undone. Tickets you created from {conversations.length === 1 ? 'its' : 'their'} drafts stay on the board.</p>
  {#if answering}<p class="muted">A reply that is still answering is stopped first.</p>{/if}
  {#if notices}
    <label class="tick">
      <input type="checkbox" bind:checked={forget} />
      <span>
        Also forget the {notices === 1 ? 'Notice' : `${notices} Notices`}
        <span class="muted small">The next board check notifies you again if the problem is still there. Unticked, you hear about it again only if it changes.</span>
      </span>
    </label>
  {/if}
  {#snippet footer()}
    <button class="btn grow" type="button" onclick={() => (open = false)}>Cancel</button>
    <button class="btn danger solid grow" type="button" disabled={deleting || !conversations.length} onclick={remove}>{deleting ? 'Deleting…' : 'Delete'}</button>
  {/snippet}
</Sheet>

<style>
  p {
    margin: 0;
  }
  .tick {
    display: flex;
    gap: 10px;
    align-items: flex-start;
  }
  .tick input {
    margin-top: 4px;
  }
  .tick > span {
    display: grid;
    gap: 2px;
  }
</style>
