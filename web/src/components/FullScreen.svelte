<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon from './Icon.svelte';

  // The full-screen frame both screenshot viewers share: an opaque modal
  // dialog, a caption and Close at the top, Previous and Next arrows on a
  // screen with a mouse, and the arrow keys. Esc closes it. The controls
  // (chrome) show again each time it opens; the viewer hides them on a tap.
  let {
    open,
    chrome = $bindable(true),
    caption,
    detail = '',
    at,
    count,
    ongo,
    onclose,
    children,
    foot,
  }: {
    open: boolean;
    chrome?: boolean;
    caption: string;
    /** Shown dimmer after the caption. */
    detail?: string;
    /** Which of `count` items is on screen, for the arrows. */
    at: number;
    count: number;
    ongo: (dir: 1 | -1) => void;
    onclose: () => void;
    children: Snippet;
    /** Controls along the bottom, shown with the rest of the chrome. */
    foot?: Snippet;
  } = $props();

  let dialog = $state<HTMLDialogElement>();

  $effect(() => {
    if (!dialog) return;
    if (open && !dialog.open) {
      chrome = true;
      dialog.showModal();
    } else if (!open && dialog.open) dialog.close();
  });

  function onkeydown(e: KeyboardEvent): void {
    if (e.key === 'ArrowRight') ongo(1);
    else if (e.key === 'ArrowLeft') ongo(-1);
  }
</script>

<dialog bind:this={dialog} {onclose} {onkeydown}>
  {#if open}
    {@render children()}
    {#if chrome}
      <div class="bar">
        <span class="cap">{caption}{#if detail}<span class="detail">{detail}</span>{/if}</span>
        <button class="icon-btn" type="button" aria-label="Close" onclick={onclose}><Icon name="close" /></button>
      </div>
      {@render foot?.()}
      {#if count > 1}
        <button class="nav prev" type="button" aria-label="Previous" disabled={at === 0} onclick={() => ongo(-1)}><Icon name="back" /></button>
        <button class="nav next" type="button" aria-label="Next" disabled={at === count - 1} onclick={() => ongo(1)}><Icon name="back" /></button>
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
    padding: 8px 8px 14px 14px;
    padding-top: calc(8px + env(safe-area-inset-top, 0px));
    background: linear-gradient(rgb(0 0 0 / 80%) 60%, transparent);
  }
  .cap {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-weight: 500;
  }
  .detail {
    opacity: 0.7;
    font-weight: 400;
  }
  .bar .icon-btn {
    color: #fff;
    background: rgb(255 255 255 / 12%);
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
  /* Phones swipe; a screen with a mouse gets arrows. */
  @media (hover: hover) and (pointer: fine) {
    .nav {
      display: grid;
    }
  }
</style>
