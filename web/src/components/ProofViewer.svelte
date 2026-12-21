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
  import FullScreen from './FullScreen.svelte';
  import ZoomStage, { type Rel } from './ZoomStage.svelte';

  // The proof's screenshot viewer: Before and After on screen together
  // (stacked on a screen taller than wide, side by side otherwise), zoomed and
  // moved as one. Before | Both | After shows one of them big, at the same
  // zoom. Swiping (not zoomed in) or the arrow keys move to the next pair,
  // across tests. `open` null keeps it closed.
  let { tests, open = $bindable(null) }: { tests: ProofTest[]; open?: At | null } = $props();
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
</script>

<FullScreen open={!!pair} bind:chrome caption={pair ? `${pair.test.n}. ${pair.test.title}` : ''} at={idx} count={pairs.length} ongo={go} onclose={() => (open = null)}>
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
  {/if}
  {#snippet foot()}
    {#if pair}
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
    {/if}
  {/snippet}
</FullScreen>

<style>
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
  /* Before is a white pill and After a blue one, both solid, so each reads
     over any screenshot. */
  .lbl {
    position: absolute;
    left: 8px;
    bottom: 8px;
    padding: 2px 10px;
    border-radius: 999px;
    font-size: 0.78rem;
    font-weight: 700;
    background: #fff;
    color: #111;
    box-shadow: 0 1px 4px rgb(0 0 0 / 50%);
    pointer-events: none;
  }
  .lbl.after {
    background: var(--primary);
    color: #fff;
  }
  /* Stacked, the labels meet in the middle of the screen: Before at the
     bottom of the top half, After at the top of the bottom half. */
  .half + .half .lbl {
    bottom: auto;
    top: 8px;
  }
  /* Side by side (or one alone), each half runs under both bars, so every
     label sits at the top, just below the caption bar. These selectors
     outrank the stacked rule above. */
  .halves.one .half .lbl,
  .halves.wide .half .lbl {
    bottom: auto;
    top: calc(64px + env(safe-area-inset-top, 0px));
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
</style>
