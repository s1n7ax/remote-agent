<script lang="ts" module>
  /** A screenshot pair to open the viewer at: the test's place in the report, and the screenshot's place on its side. */
  export interface At {
    test: number;
    k: number;
  }
</script>

<script lang="ts">
  import { untrack } from 'svelte';
  import { artifactUrl } from '../lib/api';
  import type { ProofTest } from '../lib/proofTests';
  import Icon from './Icon.svelte';
  import ZoomStage, { type Rel } from './ZoomStage.svelte';

  // The proof's screenshot viewer: Before and After on screen together
  // (stacked on a screen taller than wide, side by side otherwise), zoomed and
  // moved as one. Before | Both | After shows one of them big, at the same
  // zoom. Swiping (not zoomed in) or the arrow keys move to the next pair,
  // across tests. `open` null keeps it closed.
  let { tests, open = $bindable(null) }: { tests: ProofTest[]; open?: At | null } = $props();
  let dialog = $state<HTMLDialogElement>();
  let chrome = $state(true);
  let mode = $state<'Before' | 'Both' | 'After'>('Both');
  let view = $state<Rel | null>(null);
  let top = $state<ZoomStage>();
  let bottom = $state<ZoomStage>();
  let wide = $state(false);

  /** One screen of the viewer: a test and the k-th screenshot of each of its sides. */
  interface Pair {
    test: ProofTest;
    /** The test's place in the report. */
    t: number;
    k: number;
  }
  const pairs = $derived(
    tests.flatMap((test, t) => {
      const n = Math.max(test.before?.ids.length ?? 0, test.after.ids.length);
      return Array.from({ length: n }, (_, k): Pair => ({ test, t, k }));
    }),
  );
  let at = $state(0);
  // Opening starts at the tapped screenshot's pair, both sides fitted. A
  // refreshed proof (new pairs) does not move the viewer.
  $effect(() => {
    const o = open;
    if (!o) return;
    untrack(() => {
      at = Math.max(
        0,
        pairs.findIndex((p) => p.t === o.test && p.k === o.k),
      );
      mode = 'Both';
      view = null;
      chrome = true;
    });
  });
  // A refreshed proof can have fewer pairs than the one the viewer opened on.
  const idx = $derived(Math.min(at, pairs.length - 1));
  const pair = $derived(open && idx >= 0 ? pairs[idx] : null);
  /** The k-th screenshot of a side, or its last one when the side has fewer. */
  const pick = (ids: string[] | undefined, k: number) => (ids?.length ? ids[Math.min(k, ids.length - 1)] : null);
  const before = $derived(pair && pick(pair.test.before?.ids, pair.k));
  const after = $derived(pair && pick(pair.test.after.ids, pair.k));
  const showBefore = $derived(!!before && (mode !== 'After' || !after));
  const showAfter = $derived(!!after && (mode !== 'Before' || !before));
  const many = $derived(pair ? Math.max(pair.test.before?.ids.length ?? 0, pair.test.after.ids.length) : 0);

  $effect(() => {
    if (!dialog) return;
    if (pair && !dialog.open) dialog.showModal();
    else if (!pair && dialog.open) dialog.close();
  });

  $effect(() => {
    const mq = matchMedia('(min-aspect-ratio: 1/1)');
    wide = mq.matches;
    const on = () => (wide = mq.matches);
    mq.addEventListener('change', on);
    return () => mq.removeEventListener('change', on);
  });

  function go(dir: 1 | -1): void {
    const next = idx + dir;
    if (next < 0 || next >= pairs.length) return;
    at = next;
    view = null;
  }

  /** One half was zoomed or moved: the other follows. */
  function sync(from: 'top' | 'bottom', r: Rel): void {
    view = r;
    (from === 'top' ? bottom : top)?.set(r);
  }

  function onkeydown(e: KeyboardEvent): void {
    if (e.key === 'ArrowRight') go(1);
    else if (e.key === 'ArrowLeft') go(-1);
  }
</script>

<dialog bind:this={dialog} onclose={() => (open = null)} {onkeydown}>
  {#if pair}
    <div class={['halves', { wide, one: !(showBefore && showAfter) }]}>
      {#if showBefore && before}
        <div class="half">
          <ZoomStage bind:this={top} src={artifactUrl(before)} alt="Before screenshot" initial={view} onswipe={go} ontap={() => (chrome = !chrome)} onview={(r) => sync('top', r)} />
          <span class="lbl">Before</span>
        </div>
      {/if}
      {#if showAfter && after}
        <div class="half">
          <ZoomStage bind:this={bottom} src={artifactUrl(after)} alt="After screenshot" initial={view} onswipe={go} ontap={() => (chrome = !chrome)} onview={(r) => sync('bottom', r)} />
          <span class="lbl after">After</span>
        </div>
      {/if}
    </div>
    {#if chrome}
      <div class="bar">
        <span class="cap">{pair.test.n}. {pair.test.title}</span>
        <button class="icon-btn" type="button" aria-label="Close" onclick={() => (open = null)}><Icon name="close" /></button>
      </div>
      <div class="foot">
        {#if before && after}
          <div class="seg">
            {#each ['Before', 'Both', 'After'] as const as m (m)}
              <button type="button" class:on={mode === m} aria-pressed={mode === m} onclick={() => (mode = m)}>{m}</button>
            {/each}
          </div>
        {/if}
        <span class="count">{many > 1 ? `Pair ${pair.k + 1} of ${many} · ` : ''}{idx + 1} / {pairs.length}</span>
      </div>
      <button class="nav prev" type="button" aria-label="Previous" disabled={idx === 0} onclick={() => go(-1)}><Icon name="back" /></button>
      <button class="nav next" type="button" aria-label="Next" disabled={idx === pairs.length - 1} onclick={() => go(1)}><Icon name="back" /></button>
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
  .halves {
    position: absolute;
    inset: 0;
    display: grid;
    grid-template-rows: 1fr 1fr;
    gap: 2px;
    background: #000;
  }
  .halves.wide {
    grid-template-rows: none;
    grid-template-columns: 1fr 1fr;
  }
  .halves.one {
    grid-template-rows: 1fr;
    grid-template-columns: 1fr;
  }
  .half {
    position: relative;
    min-height: 0;
    min-width: 0;
    background: rgb(5 8 12);
  }
  .lbl {
    position: absolute;
    left: 8px;
    bottom: 8px;
    padding: 2px 10px;
    border-radius: 999px;
    font-size: 0.78rem;
    font-weight: 700;
    background: rgb(0 0 0 / 70%);
    pointer-events: none;
  }
  .lbl.after {
    background: var(--primary);
  }
  /* The second half's label sits at its top, clear of the bottom controls. */
  .half + .half .lbl,
  .halves.one .lbl {
    bottom: auto;
    top: 8px;
  }
  .halves.one .lbl,
  .halves.wide .half + .half .lbl {
    top: calc(64px + env(safe-area-inset-top, 0px));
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
  .bar .icon-btn {
    color: #fff;
    background: rgb(255 255 255 / 12%);
  }
  .foot {
    position: fixed;
    inset: auto 0 0 0;
    display: grid;
    justify-items: center;
    gap: 6px;
    padding: 16px 12px calc(10px + env(safe-area-inset-bottom, 0px));
    background: linear-gradient(transparent, rgb(0 0 0 / 80%) 40%);
  }
  .seg {
    display: grid;
    grid-template-columns: repeat(3, 1fr);
    width: min(100%, 320px);
    padding: 3px;
    border-radius: 12px;
    background: rgb(255 255 255 / 14%);
  }
  .seg button {
    height: 38px;
    border: 0;
    border-radius: 9px;
    background: none;
    color: #fff;
    font: inherit;
    font-weight: 600;
    cursor: pointer;
  }
  .seg button.on {
    background: #fff;
    color: #111;
  }
  .count {
    font-size: 0.8rem;
    opacity: 0.75;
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
