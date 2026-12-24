<script lang="ts">
  import { onMount } from 'svelte';
  import { api, subscribe } from '../lib/api';
  import { managerPanel } from '../lib/managerPanel.svelte';
  import type { Project, Ticket } from '../lib/types';
  import Conversation from './Conversation.svelte';
  import Icon from './Icon.svelte';
  import ManagerList from './ManagerList.svelte';

  // The Manager beside the page on a computer, or in a sheet over it on a
  // phone. ticketId is the ticket on screen, which messages carry.
  let { project, ticketId }: { project: Project; ticketId?: number } = $props();

  const shown = $derived(managerPanel.shown(project.id));

  let loaded = $state<Ticket | null>(null);
  // Not a ticket of this project, or gone: no message can be about it.
  let unknown = $state<number | null>(null);
  $effect(() => {
    const id = ticketId;
    const projectId = project.id;
    if (id === undefined) return;
    api.ticket(id).then(
      ({ ticket }) => {
        if (ticket.projectId === projectId) loaded = ticket;
        else unknown = id;
      },
      () => (unknown = id),
    );
  });
  onMount(() =>
    subscribe((ev) => {
      if (ev.type === 'ticket' && ev.ticketId === ticketId) loaded = ev.data;
    }),
  );
  // Known by its ID at once, so a message sent before its title loaded carries it too.
  const ticket = $derived(ticketId === undefined || ticketId === unknown ? null : loaded?.id === ticketId ? loaded : { id: ticketId });

  // How much of the page's bottom a phone's keyboard covers: it does not
  // resize the page, so the sheet has to move above it.
  let keyboard = $state(0);
  onMount(() => {
    const vv = window.visualViewport;
    if (!vv) return;
    const fit = () => {
      // Zoomed in, the smaller viewport says nothing about a keyboard.
      const covered = vv.scale > 1.01 ? 0 : document.documentElement.clientHeight - vv.height - vv.offsetTop;
      keyboard = Math.max(0, Math.round(covered));
    };
    vv.addEventListener('resize', fit);
    vv.addEventListener('scroll', fit);
    fit();
    return () => {
      vv.removeEventListener('resize', fit);
      vv.removeEventListener('scroll', fit);
    };
  });

  const close = () => managerPanel.set(false);
</script>

<div class="shade" aria-hidden="true" onclick={close}></div>
<aside class="manager-panel" style:--keyboard="{keyboard}px" aria-label="Manager">
  <header>
    <Icon name="chat" size={18} />
    <h2>Manager</h2>
    <button class="icon-btn" type="button" aria-label="Close the Manager" onclick={close}><Icon name="close" /></button>
  </header>
  {#key project.id}
    {#if shown.conversationId !== undefined || shown.conversationKey !== undefined}
      <!-- Known by its key for as long as it is shown, so getting an id does not remount it. -->
      {#key shown.conversationKey ?? shown.conversationId}<Conversation {project} {...shown} {ticket} />{/key}
    {:else}
      <ManagerList {project} {ticket} />
    {/if}
  {/key}
</aside>

<style>
  aside {
    position: fixed;
    z-index: 21;
    display: flex;
    flex-direction: column;
    background: var(--bg);
    /* Phones: a sheet over almost the whole screen; a strip of the page stays visible above it. */
    inset: 44px 0 var(--keyboard) 0;
    border-radius: var(--r-l) var(--r-l) 0 0;
    box-shadow: var(--shadow-sheet);
    animation: rise 0.2s ease-out;
  }
  .shade {
    position: fixed;
    inset: 0;
    z-index: 20;
    background: rgb(8 12 20 / 45%);
  }
  header {
    flex: none;
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 4px 6px 4px 16px;
  }
  h2 {
    flex: 1;
  }
  @keyframes rise {
    from {
      transform: translateY(40%);
      opacity: 0.4;
    }
  }
  @keyframes slide {
    from {
      transform: translateX(30%);
      opacity: 0.4;
    }
  }
  /* The page under the sheet stays where it was. */
  @media (max-width: 899.98px) {
    :global(:root:has(.manager-panel)) {
      overflow: hidden;
    }
  }
  /* Computers: a full-height sidebar; the page makes room for it. */
  :global(:root:has(.manager-panel)) {
    --manager-w: clamp(340px, 30vw, 440px);
  }
  @media (min-width: 900px) {
    .shade {
      display: none;
    }
    aside {
      inset: var(--topbar-h) 0 0 auto;
      width: var(--manager-w);
      z-index: 9;
      border-radius: 0;
      border-left: 1px solid var(--line);
      box-shadow: none;
      animation-name: slide;
    }
  }
</style>
