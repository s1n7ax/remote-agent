<script lang="ts">
  import type { Project } from '../lib/types';
  import Icon from './Icon.svelte';
  import NewTicketSheet from './NewTicketSheet.svelte';

  // The floating New ticket button of the Board and Backlog tabs, with its form.
  let { project, oncreated }: { project: Project; oncreated: () => void } = $props();
  let open = $state(false);
</script>

<button class="fab" type="button" onclick={() => (open = true)}><Icon name="plus" /> New ticket</button>
<NewTicketSheet bind:open {project} {oncreated} />

<style>
  .fab {
    position: fixed;
    right: 16px;
    bottom: calc(var(--nav-h) + var(--safe-b) + 16px);
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 52px;
    padding: 0 20px 0 16px;
    border-radius: 26px;
    border: 0;
    background: var(--primary);
    color: var(--primary-ink);
    font-weight: 600;
    box-shadow: 0 6px 20px color-mix(in srgb, var(--primary) 40%, transparent);
    cursor: pointer;
    z-index: 5;
  }
  @media (min-width: 900px) {
    .fab {
      bottom: 24px;
      right: calc(24px + var(--manager-w, 0px));
      transition: right 0.18s ease-out;
    }
  }
</style>
