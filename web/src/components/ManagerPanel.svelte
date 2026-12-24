<script lang="ts">
  import { onMount } from 'svelte';
  import { api, subscribe } from '../lib/api';
  import { managerPanel } from '../lib/managerPanel.svelte';
  import type { Project, Ticket } from '../lib/types';
  import Conversation from './Conversation.svelte';
  import Icon from './Icon.svelte';
  import ManagerList from './ManagerList.svelte';

  let { project, ticketId }: { project: Project; ticketId?: number } = $props();
  const conversationId = $derived(managerPanel.conversations[project.id]);

  let ticket = $state<Ticket | null>(null);
  $effect(() => {
    const id = ticketId;
    if (!id) {
      ticket = null;
      return;
    }
    api.ticket(id).then(
      (d) => {
        if (id === ticketId) ticket = d.ticket;
      },
      () => (ticket = null),
    );
  });
  onMount(() =>
    subscribe((ev) => {
      if (ev.type === 'ticket' && ev.ticketId === ticketId) ticket = ev.data;
    }),
  );

  // Keeps the panel above a phone's keyboard, which covers the page without resizing it.
  let kb = $state(0);
  onMount(() => {
    const vv = window.visualViewport;
    if (!vv) return;
    const fit = () => (kb = Math.max(0, Math.round(window.innerHeight - vv.height - vv.offsetTop)));
    vv.addEventListener('resize', fit);
    vv.addEventListener('scroll', fit);
    fit();
    return () => {
      vv.removeEventListener('resize', fit);
      vv.removeEventListener('scroll', fit);
    };
  });

  const close = () => managerPanel.set(false);
  /** A phone's sheet closes for any ticket link, also one to the ticket already under it. */
  function onclick(e: MouseEvent) {
    const a = (e.target as Element).closest('a');
    if (a?.hash.includes('/t/') && !matchMedia('(min-width: 900px)').matches) close();
  }
</script>

<button class="shade" type="button" aria-label="Close the Manager" onclick={close}></button>
<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
<aside style:--kb="{kb}px" aria-label="Manager" {onclick}>
  <header>
    <Icon name="chat" size={18} />
    <h2>Manager</h2>
    <button class="icon-btn" type="button" aria-label="Close the Manager" onclick={close}><Icon name="close" /></button>
  </header>
  {#if conversationId}
    {#key conversationId}<Conversation {project} id={conversationId} {ticket} />{/key}
  {:else}
    {#key project.id}<ManagerList {project} {ticket} />{/key}
  {/if}
</aside>

<style>
  aside {
    position: fixed;
    z-index: 21;
    display: flex;
    flex-direction: column;
    background: var(--bg);
    /* Phones: a sheet over almost the whole screen; a strip of the page stays visible above it. */
    inset: 44px 0 var(--kb) 0;
    border-radius: var(--r-l) var(--r-l) 0 0;
    box-shadow: var(--shadow-sheet);
    animation: rise 0.2s ease-out;
  }
  .shade {
    position: fixed;
    inset: 0;
    z-index: 20;
    border: 0;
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
  /* Computers: a full-height sidebar; the page makes room for it. */
  :global(:root:has(aside[aria-label='Manager'])) {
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
