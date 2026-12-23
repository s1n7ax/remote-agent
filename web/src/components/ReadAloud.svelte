<script lang="ts">
  // Read-aloud for any selected text in the app: Alt+O (Option+O on macOS),
  // or the floating control shown while text is selected. Esc stops it.
  // On a computer the control sits next to the selected text, and stays where
  // it is while reading; on a touch screen its place is fixed (see the styles).
  import { onMount, tick } from 'svelte';
  import { MediaQuery } from 'svelte/reactivity';
  import { app } from '../lib/app.svelte';
  import { DESKTOP_QUERY } from '../lib/enterToSend';
  import { clampSpot, placeBeside, visibleBox, type Spot } from '../lib/place';
  import { currentSelection, visibility } from '../lib/selected';
  import { Reader, type Outcome } from '../lib/speech';
  import Icon from './Icon.svelte';

  const desktop = new MediaQuery(DESKTOP_QUERY);
  let speaking = $state(false);
  let selected = $state(false);
  let home = $state<HTMLDivElement>();
  let control = $state<HTMLButtonElement>();
  /** Where the control is on a computer; null while there is no visible text to put it next to. */
  let spot = $state.raw<Spot | null>(null);
  /** The width of "Read aloud", which Stop keeps so it stays under the cursor. */
  let width = $state(0);
  /** A mouse button is down, so the selection may still change. */
  let pressing = $state(false);

  /** Where the mouse was released; null once the keyboard is used. */
  let mouse: { x: number; y: number } | null = null;
  /** The selection the control is next to: `dx` is how far the control's middle is from the text's left edge. */
  let anchor: { text: string; dx: number } | null = null;

  const reader = new Reader(
    typeof speechSynthesis !== 'undefined' ? speechSynthesis : undefined,
    typeof SpeechSynthesisUtterance !== 'undefined' ? (t) => new SpeechSynthesisUtterance(t) : undefined,
    (s) => (speaking = s),
  );

  /** The selected text: inside a text field when the focus is in one, else on the page as rendered. */
  function selection(): string {
    return currentSelection()?.text ?? '';
  }

  /** The selected text and where it is; keeps `anchor` up to date with it. */
  function track() {
    const now = currentSelection();
    const rects = now?.rects() ?? [];
    if (!now || !rects.length) return (anchor = null);
    if (anchor?.text !== now.text) {
      const x = mouse?.x ?? (now.backward ? rects[0].left : rects[rects.length - 1].right);
      anchor = { text: now.text, dx: x - rects[0].left };
    }
    return { now, rects, x: rects[0].left + anchor.dx };
  }

  /** Moves the control next to the selected text; `anyway` also when that text is scrolled out of view. */
  function place(anyway = false): void {
    if (!control || !desktop.current) return;
    const at = track();
    if (!at) {
      if (!speaking) spot = null;
      return;
    }
    const { now, rects, x } = at;
    const cover = modal();
    const { area, bars } = visibility(now.within);
    const shown = cover && !cover.contains(now.within) ? null : visibleBox(rects, area, bars);
    const box = shown ?? (anyway ? rects[now.backward ? 0 : rects.length - 1] : null);
    if (!speaking) width = control.offsetWidth;
    const size = { width: Math.max(width, control.offsetWidth), height: control.offsetHeight };
    spot = box && placeBeside(box, x, now.backward, size, view());
  }

  function view() {
    return { width: document.documentElement.clientWidth, height: window.innerHeight };
  }

  /** The open sheet or viewer on top, which blocks every click outside it. */
  function modal(): Element | undefined {
    return [...document.querySelectorAll('dialog:modal')].at(-1);
  }

  /** Puts the control inside the open sheet, where it can be clicked, or back on the page. */
  function rehost(): void {
    if (!control || !home) return;
    const top = modal();
    const host = top && (speaking || top.contains(currentSelection()?.within ?? null)) ? top : home;
    if (control.parentElement !== host) host.append(control);
  }

  let frame = 0;
  /** Places the control again in the next frame, unless it is reading and so stays put. */
  function follow(): void {
    if (frame) return;
    frame = requestAnimationFrame(() => {
      frame = 0;
      rehost();
      if (speaking) track();
      else place();
    });
  }

  /** Reports what was done; a new reading fixes the control next to its text, or where it was clicked. */
  async function report(o: Outcome, clicked = false): Promise<void> {
    if (o === 'unsupported') app.notify("This browser can't read aloud", 'error');
    if (o !== 'read') return;
    await tick();
    rehost();
    // The text may have moved without a scroll: Stop still belongs under the cursor.
    if (!clicked || !spot) place(true);
  }

  function onkeydown(e: KeyboardEvent): void {
    mouse = null;
    if (e.code === 'KeyO' && e.altKey && !e.ctrlKey && !e.metaKey && !e.shiftKey) {
      if (e.repeat) return e.preventDefault();
      const text = selection();
      // With nothing to read or stop, the key does nothing here (macOS still types "ø").
      if (!text.trim() && !reader.speaking) return;
      e.preventDefault(); // keeps Option+O from typing "ø" over the selection
      void report(reader.toggle(text));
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
    else void report(reader.read(text), true);
  }

  onMount(() => {
    const update = () => {
      selected = selection().trim() !== '';
      if (pressing) anchor = null;
      else follow();
    };
    const down = (e: PointerEvent) => {
      if (e.button === 0 && !control?.contains(e.target as Node)) pressing = true;
    };
    const up = (e: PointerEvent) => {
      if (!pressing) return;
      pressing = false;
      mouse = e.type === 'pointerup' ? { x: e.clientX, y: e.clientY } : null;
      // Hidden until placed again: this press may have cleared the text it was next to.
      if (!speaking) spot = null;
      follow();
    };
    const resize = () => {
      if (speaking && spot && control) spot = clampSpot(spot, { width: control.offsetWidth, height: control.offsetHeight }, view());
      else follow();
    };
    // A sheet that opens, closes or goes away takes or gives back the control.
    const sheets = new MutationObserver(rehost);
    sheets.observe(document.body, { subtree: true, childList: true, attributeFilter: ['open'] });
    const stop = new AbortController();
    const on = { capture: true, passive: true, signal: stop.signal };
    document.addEventListener('selectionchange', update, on);
    window.addEventListener('pointerdown', down, on);
    window.addEventListener('pointerup', up, on);
    window.addEventListener('pointercancel', up, on);
    window.addEventListener('scroll', follow, on);
    window.addEventListener('resize', resize, on);
    return () => {
      stop.abort();
      sheets.disconnect();
      cancelAnimationFrame(frame);
    };
  });

  // The control was just shown, or the reading ended: put it next to the text before it is drawn.
  $effect(() => {
    if (!control || speaking || pressing) return;
    follow();
  });
</script>

<svelte:window {onkeydown} />

<div bind:this={home}>
  {#if speaking || selected}
    <button
      bind:this={control}
      class={['read-aloud', { beside: desktop.current && spot }]}
      type="button"
      style:left={desktop.current && spot ? `${spot.left}px` : undefined}
      style:top={desktop.current && spot ? `${spot.top}px` : undefined}
      style:min-width={desktop.current && speaking && width ? `${width}px` : undefined}
      style:visibility={desktop.current && !speaking && (pressing || !spot) ? 'hidden' : undefined}
      {onpointerdown}
      {onclick}
    >
      <Icon name={speaking ? 'stop' : 'speaker'} size={18} />
      {#if speaking}Stop{:else}Read aloud<span class="hint" aria-hidden="true"> · Alt+O</span>{/if}
    </button>
  {/if}
</div>

<style>
  .read-aloud {
    position: fixed;
    left: 50%;
    transform: translateX(-50%);
    bottom: calc(var(--nav-h) + var(--safe-b) + 80px);
    z-index: 40;
    display: inline-flex;
    align-items: center;
    justify-content: center;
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
  /* Next to the selected text: left and top come from the script. */
  .read-aloud.beside {
    bottom: auto;
    transform: none;
  }
</style>
