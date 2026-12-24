<script lang="ts" module>
  /** Where each project's board was left: the columns' sideways scroll and each column's own. */
  const left = new Map<number, { x: number; y: Record<string, number> }>();
</script>

<script lang="ts">
  import { tick } from 'svelte';
  import NewTicketButton from '../components/NewTicketButton.svelte';
  import TicketCard from '../components/TicketCard.svelte';
  import { liveBoard } from '../lib/liveBoard.svelte';
  import { href } from '../lib/router.svelte';
  import { BOARD_STATUSES, STATUS_LABEL, type Project, type Status } from '../lib/types';

  let { project }: { project: Project } = $props();

  const live = liveBoard(
    () => project.id,
    (b) => {
      if (shownFor === b.projectId) return;
      shownFor = b.projectId;
      const at = left.get(b.projectId);
      if (at) {
        tick().then(() => {
          if (!scroller) return;
          scroller.scrollTo({ left: at.x, behavior: 'instant' });
          for (const [s, y] of Object.entries(at.y)) listOf(s)?.scrollTo(0, y);
          onscroll();
          restored = b.projectId;
        });
        return;
      }
      restored = b.projectId;
      const first = BOARD_STATUSES.find((s) => b.columns[s]?.length) ?? BOARD_STATUSES[0];
      requestAnimationFrame(() => show(first, 'instant'));
    },
  );
  const board = $derived(live.board);
  let active = $state<Status>(BOARD_STATUSES[0]);
  let scroller = $state<HTMLElement>();
  let tabsEl = $state<HTMLElement>();
  // The project whose first column with tickets was scrolled into view.
  let shownFor: number | undefined;
  // The project whose position is back in place; before that a scroll is not the user's.
  let restored: number | undefined;
  const listOf = (s: string) => scroller?.querySelector<HTMLElement>(`[data-status="${s}"] .list`);
  function remember() {
    if (!scroller || restored !== project.id) return;
    const y: Record<string, number> = {};
    for (const s of BOARD_STATUSES) y[s] = listOf(s)?.scrollTop ?? 0;
    left.set(project.id, { x: scroller.scrollLeft, y });
  }

  function show(s: Status, behavior: ScrollBehavior = 'smooth') {
    const col = scroller?.querySelector<HTMLElement>(`[data-status="${s}"]`);
    if (!col || !scroller) return;
    scroller.scrollTo({ left: col.offsetLeft - scroller.offsetLeft - 16, behavior });
    active = s;
  }

  function onscroll() {
    if (!scroller) return;
    remember();
    const cols = [...scroller.querySelectorAll<HTMLElement>('[data-status]')];
    const x = scroller.scrollLeft + scroller.clientWidth * 0.35;
    let best = cols[0];
    for (const c of cols) if (c.offsetLeft - scroller.offsetLeft <= x) best = c;
    const s = best?.dataset.status as Status | undefined;
    if (s && s !== active) {
      active = s;
      tabsEl?.querySelector<HTMLElement>(`[data-tab="${s}"]`)?.scrollIntoView({ inline: 'nearest', block: 'nearest' });
    }
  }
</script>

<div class="board-page">
  <nav class="tabs" bind:this={tabsEl} aria-label="Columns">
    {#each BOARD_STATUSES as s (s)}
      {@const n = board?.columns[s]?.length ?? 0}
      <button class={{ on: active === s, hot: s === 'needs_input' && n > 0 }}
        type="button"
        data-tab={s}
        style:--lamp="var(--lamp-{s})"
        aria-current={active === s}
        onclick={() => show(s)}>
        <span class="lamp"></span>{STATUS_LABEL[s]}<span class="n">{n}</span>
      </button>
    {/each}
  </nav>

  {#if live.error}
    <div class="empty">
      <p>Could not load the board: {live.error}</p>
      <button class="btn" type="button" onclick={live.load}>Try again</button>
    </div>
  {:else}
    <div class="columns" bind:this={scroller} {onscroll}>
      {#each BOARD_STATUSES as s (s)}
        {@const list = board?.columns[s] ?? []}
        <section class="col" data-status={s} style:--lamp="var(--lamp-{s})" aria-label={STATUS_LABEL[s]}>
          <header><span class="lamp"></span><h2>{STATUS_LABEL[s]}</h2><span class="muted small">{list.length}</span></header>
          <div class="list" onscroll={remember}>
            {#each list as t (t.id)}
              <TicketCard {t} />
            {:else}
              <p class="none">{board ? 'Nothing here' : 'Loading…'}</p>
            {/each}
            {#if s === 'done' && board?.olderDone}
              <p class="older muted small">
                Done shows the latest {board.doneLimit} tickets and {board.doneLimit} jobs. Ask the
                <a href={href({ name: 'manager', projectId: project.id })}>Manager</a> about older ones.
              </p>
            {/if}
          </div>
        </section>
      {/each}
    </div>
  {/if}

  <NewTicketButton {project} oncreated={live.load} />
</div>

<style>
  .board-page {
    display: flex;
    flex-direction: column;
    height: calc(100dvh - var(--topbar-h));
  }
  .tabs {
    display: flex;
    gap: 4px;
    padding: 8px 16px;
    overflow-x: auto;
    scrollbar-width: none;
    flex: none;
    border-bottom: 1px solid var(--line);
    background: var(--bg);
  }
  .tabs::-webkit-scrollbar {
    display: none;
  }
  .tabs button {
    flex: none;
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 34px;
    padding: 0 12px;
    border: 0;
    border-radius: 999px;
    background: transparent;
    color: var(--ink-2);
    font-size: 0.86rem;
    font-weight: 500;
    cursor: pointer;
  }
  .tabs button.on {
    background: var(--surface);
    color: var(--ink);
    box-shadow: var(--shadow-card);
  }
  .tabs .n {
    color: var(--muted);
    font-size: 0.8rem;
  }
  .tabs button.hot .lamp {
    box-shadow: 0 0 0 3px color-mix(in srgb, var(--lamp) 30%, transparent);
  }
  .tabs button.hot .n {
    color: var(--attention-ink);
    font-weight: 600;
  }
  .columns {
    flex: 1;
    display: flex;
    gap: 12px;
    padding: 12px 16px calc(var(--nav-h) + var(--safe-b) + 76px);
    overflow-x: auto;
    scroll-snap-type: x mandatory;
    scroll-padding-inline: 16px;
    overscroll-behavior-x: contain;
    scrollbar-width: none;
  }
  .columns::-webkit-scrollbar {
    display: none;
  }
  .col {
    flex: none;
    width: calc(100% - 16px);
    max-width: 420px;
    scroll-snap-align: start;
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-height: 0;
  }
  .col header {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 0 4px;
  }
  .col h2 {
    font-size: 0.9rem;
    flex: 1;
  }
  .list {
    display: grid;
    gap: 8px;
    align-content: start;
    overflow-y: auto;
    padding: 1px;
  }
  .none {
    padding: 20px 8px;
    border: 1px dashed var(--line-strong);
    border-radius: var(--r-m);
    text-align: center;
    color: var(--muted);
    font-size: 0.86rem;
  }
  .older {
    margin: 0;
    padding: 4px 8px;
    text-align: center;
  }
  @media (min-width: 900px) {
    .tabs {
      display: none;
    }
    .columns {
      scroll-snap-type: none;
      padding-bottom: 24px;
    }
    .col {
      width: 292px;
    }
  }
</style>
