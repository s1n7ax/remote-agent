<script lang="ts">
  import type { Ticket } from '../lib/types';

  // The ticket on screen, which the next message to the Manager carries.
  let { ticket }: { ticket: Ticket | null } = $props();
</script>

{#if ticket}
  <p class="about" title="The Manager knows this ticket is open">
    <span class="lamp" style:--lamp="var(--lamp-{ticket.status})"></span>
    <span class="t">Looking at <strong>#{ticket.id}</strong> {ticket.title}</span>
  </p>
{/if}

<style>
  .about {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
    font-size: 0.8rem;
    color: var(--ink-2);
  }
  .t {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
</style>
