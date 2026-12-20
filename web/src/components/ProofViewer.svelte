<script lang="ts">
  import { artifactUrl } from '../lib/api';
  import type { ProofTest, Shot } from '../lib/proofTests';
  import Icon from './Icon.svelte';
  import ZoomStage, { type Rel } from './ZoomStage.svelte';

  // Prototype C — split: Before and After on screen together (stacked on a
  // phone held upright, side by side otherwise), zoomed and moved as one.
  // Before | Both | After shows one of them big, still at the same zoom.
  let { shots, index = $bindable(null) }: { shots: Shot[]; index?: number | null } = $props();
  let dialog = $state<HTMLDialogElement>();
  let chrome = $state(true);
  let mode = $state<'Before' | 'Both' | 'After'>('Both');
  let view = $state<Rel | null>(null);
  let top = $state<ZoomStage>();
  let bottom = $state<ZoomStage>();
  let wide = $state(false);

  /** One screen of the viewer: a test and which of its screenshot pairs. */
  interface Pair {
    test: ProofTest;
    k: number;
  }
  const pairs = $derived(
    [...new Set(shots.map((s) => s.test))].flatMap((test) => {
      const n = Math.max(test.before?.ids.length ?? 0, test.after.ids.length);
      return Array.from({ length: n }, (_, k) => ({ test, k }) as Pair);
    }),
  );
  let at = $state(0);
  // Opening from a screenshot starts at its pair.
  $effect(() => {
    if (index === null) return;
    const s = shots[index];
    const ids = s.side === 'Before' ? (s.test.before?.ids ?? []) : s.test.after.ids;
    const k = ids.indexOf(s.id);
    at = Math.max(0, pairs.findIndex((p) => p.test === s.test && p.k === k));
    mode = 'Both';
    view = null;
  });
  const pair = $derived(index === null ? null : pairs[at]);
  const before = $derived(pair?.test.before?.ids.length ? pair.test.before.ids[Math.min(pair.k, pair.test.before.ids.length - 1)] : null);
  const after = $derived(pair?.test.after.ids.length ? pair.test.after.ids[Math.min(pair.k, pair.test.after.ids.length - 1)] : null);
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
    const next = at + dir;
    if (next < 0 || next >= pairs.length) return;
    at = next;
    view = null;
  }

  function sync(from: 'top' | 'bottom', r: Rel): void {
    view = r;
    (from === 'top' ? bottom : top)?.set(r);
  }

  function onkeydown(e: KeyboardEvent): void {
    if (e.key === 'ArrowRight') go(1);
    else if (e.key === 'ArrowLeft') go(-1);
  }
</script>

<dialog bind:this={dialog} onclose={() => (index = null)} {onkeydown}>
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
        <button class="icon-btn" type="button" aria-label="Close" onclick={() => (index = null)}><Icon name="close" /></button>
      </div>
      <div class="foot">
        {#if before && after}
          <div class="seg">
            {#each ['Before', 'Both', 'After'] as const as m (m)}
              <button type="button" class:on={mode === m} onclick={() => (mode = m)}>{m}</button>
            {/each}
          </div>
        {/if}
        <span class="count">{#if many > 1}Pair {pair.k + 1} of {many} · {/if}{at + 1} / {pairs.length}</span>
      </div>
      <button class="nav prev" type="button" aria-label="Previous" disabled={at === 0} onclick={() => go(-1)}><Icon name="back" /></button>
      <button class="nav next" type="button" aria-label="Next" disabled={at === pairs.length - 1} onclick={() => go(1)}><Icon name="back" /></button>
    {/if}
  {/if}
</dialog>

<style>
  dialog {
    border: 0;
    padding: 0;
    background: rgb(5 8 12 / 96%);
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
