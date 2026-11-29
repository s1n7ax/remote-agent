<script lang="ts">
  // Read-aloud for any selected text in the app: Alt+O (Option+O on macOS),
  // or the floating control shown while text is selected. Esc stops it.
  import { onMount } from 'svelte';
  import { app } from '../lib/app.svelte';
  import { Reader, type Outcome } from '../lib/speech';
  import Icon from './Icon.svelte';

  let speaking = $state(false);
  let selected = $state(false);
  const reader = new Reader(
    typeof speechSynthesis !== 'undefined' ? speechSynthesis : undefined,
    typeof SpeechSynthesisUtterance !== 'undefined' ? (t) => new SpeechSynthesisUtterance(t) : undefined,
    (s) => (speaking = s),
  );

  /** The selected text: inside a text field when the focus is in one, else on the page as rendered. */
  function selection(): string {
    const el = document.activeElement;
    if ((el instanceof HTMLTextAreaElement || el instanceof HTMLInputElement) && el.selectionStart !== null && el.selectionEnd !== null && el.selectionStart !== el.selectionEnd) {
      return el.value.slice(el.selectionStart, el.selectionEnd);
    }
    return window.getSelection()?.toString() ?? '';
  }

  function report(o: Outcome): void {
    if (o === 'unsupported') app.notify("This browser can't read aloud", 'error');
  }

  function onkeydown(e: KeyboardEvent): void {
    if (e.code === 'KeyO' && e.altKey && !e.ctrlKey && !e.metaKey && !e.shiftKey) {
      if (e.repeat) return e.preventDefault();
      const text = selection();
      // With nothing to read or stop, the key does nothing here (macOS still types "ø").
      if (!text.trim() && !reader.speaking) return;
      e.preventDefault(); // keeps Option+O from typing "ø" over the selection
      report(reader.toggle(text));
    } else if (e.key === 'Escape' && reader.speaking) {
      reader.stop(); // not consumed: Esc still closes an open sheet
    }
  }

  // The selection as it was when the control was pressed: on a phone the tap may clear it before the click.
  let pressed: string | null = null;

  function onpointerdown(e: PointerEvent): void {
    e.preventDefault(); // keep the selection (and the focus in a text field)
    pressed = selection();
  }

  function onclick(): void {
    const text = pressed ?? selection();
    pressed = null;
    if (reader.speaking) reader.stop();
    else report(reader.read(text));
  }

  onMount(() => {
    const update = () => (selected = selection().trim() !== '');
    document.addEventListener('selectionchange', update, true);
    return () => document.removeEventListener('selectionchange', update, true);
  });
</script>

<svelte:window {onkeydown} />

{#if speaking || selected}
  <button class="read-aloud" type="button" {onpointerdown} {onclick}>
    <Icon name={speaking ? 'stop' : 'speaker'} size={18} />
    {#if speaking}Stop{:else}Read aloud<span class="hint" aria-hidden="true"> · Alt+O</span>{/if}
  </button>
{/if}

<style>
  .read-aloud {
    position: fixed;
    left: 50%;
    transform: translateX(-50%);
    bottom: calc(var(--nav-h) + var(--safe-b) + 80px);
    z-index: 40;
    display: inline-flex;
    align-items: center;
    gap: 8px;
    height: 44px;
    padding: 0 18px 0 14px;
    border: 0;
    border-radius: 22px;
    background: var(--ink);
    color: var(--bg);
    font: inherit;
    font-weight: 600;
    white-space: nowrap;
    box-shadow: var(--shadow-sheet);
    cursor: pointer;
    user-select: none;
    -webkit-user-select: none;
  }
  .hint {
    display: none;
    font-weight: 400;
    opacity: 0.7;
  }
  @media (hover: hover) and (pointer: fine) {
    .hint {
      display: inline;
    }
  }
  @media (min-width: 900px) {
    .read-aloud {
      left: 24px;
      transform: none;
      bottom: 24px;
    }
  }
</style>
