<script lang="ts">
  import { artifactUrl } from '../lib/api';
  import Icon from './Icon.svelte';
  import ZoomStage from './ZoomStage.svelte';

  // The screenshot viewer: full screen, one of `items` at a time. Pinch, double
  // tap or the mouse wheel zoom, dragging moves while zoomed in, and a swipe
  // (not zoomed in) or the arrow keys move between the items. index null keeps
  // it closed.
  let {
    items,
    index = $bindable(null),
    label = 'Screenshot',
  }: {
    items: { id: string; caption?: string }[];
    index?: number | null;
    label?: string;
  } = $props();

  let dialog = $state<HTMLDialogElement>();
  let chrome = $state(true);
  const item = $derived(index === null ? null : items[index]);

  $effect(() => {
    if (!dialog) return;
    if (item && !dialog.open) {
      chrome = true;
      dialog.showModal();
    }
    else if (!item && dialog.open) dialog.close();
  });

  function go(dir: 1 | -1): void {
    if (index === null) return;
    const next = index + dir;
    if (next >= 0 && next < items.length) index = next;
  }

  function onkeydown(e: KeyboardEvent): void {
    if (e.key === 'ArrowRight') go(1);
    else if (e.key === 'ArrowLeft') go(-1);
  }
</script>

<dialog bind:this={dialog} onclose={() => (index = null)} {onkeydown}>
  {#if item && index !== null}
    <ZoomStage src={artifactUrl(item.id)} alt="{item.caption ?? label} enlarged" onswipe={go} ontap={() => (chrome = !chrome)} />
    {#if chrome}
      <div class="bar">
        <span class="cap">{item.caption ?? label}{#if items.length > 1}<span class="count"> · {index + 1} / {items.length}</span>{/if}</span>
        <button class="icon-btn" type="button" aria-label="Close" onclick={() => (index = null)}><Icon name="close" /></button>
      </div>
      {#if items.length > 1}
        <button class="nav prev" type="button" aria-label="Previous" disabled={index === 0} onclick={() => go(-1)}><Icon name="back" /></button>
        <button class="nav next" type="button" aria-label="Next" disabled={index === items.length - 1} onclick={() => go(1)}><Icon name="back" /></button>
      {/if}
    {/if}
  {/if}
</dialog>

<style>
  dialog {
    border: 0;
    padding: 0;
    background: rgb(5 8 12);
    max-width: 100vw;
    max-height: 100dvh;
    width: 100vw;
    height: 100dvh;
    overflow: hidden;
    color: #fff;
  }
  dialog::backdrop {
    background: rgb(5 8 12 / 88%);
  }
  .bar {
    position: fixed;
    inset: 0 0 auto 0;
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 8px 8px 16px;
    padding-top: calc(8px + env(safe-area-inset-top, 0px));
    background: linear-gradient(rgb(0 0 0 / 70%), transparent);
  }
  .cap {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-weight: 500;
  }
  .count {
    opacity: 0.7;
    font-weight: 400;
  }
  .bar .icon-btn {
    color: #fff;
    background: rgb(0 0 0 / 40%);
  }
  .nav {
    display: none;
    position: fixed;
    top: 50%;
    width: 44px;
    height: 44px;
    margin-top: -22px;
    border: 0;
    border-radius: 22px;
    background: rgb(0 0 0 / 50%);
    color: #fff;
    place-items: center;
    cursor: pointer;
  }
  .nav:disabled {
    opacity: 0.3;
    cursor: default;
  }
  .prev {
    left: 12px;
  }
  .next {
    right: 12px;
    transform: scaleX(-1);
  }
  @media (hover: hover) and (pointer: fine) {
    .nav {
      display: grid;
    }
  }
</style>
