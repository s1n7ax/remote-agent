<script lang="ts" module>
  import type { Ticket } from '../lib/types';

  /** The ticket on screen; only its ID until it has loaded. */
  export type OnScreen = Pick<Ticket, 'id'> & Partial<Pick<Ticket, 'title' | 'status'>>;
</script>

<script lang="ts">
  // Names the open ticket at a message box of the Manager: the next message carries it.
  let { ticket }: { ticket: OnScreen | null } = $props();
</script>

{#if ticket}
  <p title="Your message tells the Manager that this ticket is open">
    <span class="lamp" style:--lamp="var(--lamp-{ticket.status ?? 'backlog'})"></span>
    <span class="name">Looking at <strong>#{ticket.id}</strong> {ticket.title}</span>
  </p>
{/if}

<style>
  p {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
    margin: 0;
    font-size: 0.8rem;
    color: var(--ink-2);
  }
  .name {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
</style>
