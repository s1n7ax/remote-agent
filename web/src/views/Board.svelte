<script lang="ts">
  // The board: one project's tickets and jobs, each ticket a track through the
  // /ship stages lit where it stands, grouped by who must act next. Look only:
  // a tap opens the ticket.
  import { onMount } from 'svelte';
  import NewTicketSheet from '../components/NewTicketSheet.svelte';
  import Icon from '../components/Icon.svelte';
  import { api, subscribe } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import { errorText } from '../lib/format';
  import { inQuestionLane, LANE_TITLE } from '../lib/lane';
  import { waitNote } from '../lib/queue';
  import { defaultTab, href } from '../lib/router.svelte';
  import { glance, glanceable, groupBoard, stateText, stopOf, STOPS, type Group } from '../lib/tracks';
  import type { Board, Project, Ticket } from '../lib/types';

  let { project }: { project: Project } = $props();

  let board = $state<Board | null>(null);
  let error = $state<string | null>(null);
  let creating = $state(false);
  /** Per run, its newest line worth a glance, logged while the board is open. */
  let lines = $state<Record<number, string>>({});
  let now = $state(Date.now());
  let reload: ReturnType<typeof setTimeout> | undefined;

  async function load() {
    const id = project.id;
    try {
      const b = await api.board(id);
      if (id !== project.id) return; // the user switched projects meanwhile
      board = b;
      error = null;
    } catch (e) {
      if (id === project.id) error = errorText(e);
    }
  }

  $effect(() => {
    void project.id;
    board = null;
    error = null;
    load();
  });

  onMount(() => {
    const unsubscribe = subscribe((ev) => {
      if (ev.projectId !== project.id) return;
      if (ev.type === 'run_event') {
        if (glanceable(ev.data.kind)) lines[ev.data.runId] = glance(ev.data.text);
      } else if (ev.type === 'board' || ev.type === 'ticket') {
        clearTimeout(reload);
        reload = setTimeout(load, 250);
      }
    });
    // Working times and "resumes in …" stay current.
    const tick = setInterval(() => (now = Date.now()), 1000);
    return () => {
      unsubscribe();
      clearInterval(tick);
      clearTimeout(reload);
    };
  });

  /** This project's working runs, by ticket. */
  const working = $derived(new Map((app.state?.working ?? []).filter((w) => w.projectId === project.id).map((w) => [w.ticketId, w])));
  const groups = $derived(groupBoard(board));

  const GROUPS: { id: Group; title: string; empty: string; folded?: boolean }[] = [
    { id: 'you', title: 'Stopped for you', empty: 'Nothing is waiting on you.' },
    { id: 'moving', title: 'Moving', empty: 'No agent is on the line.' },
    { id: 'backlog', title: 'Backlog', empty: 'The backlog is empty.', folded: true },
    { id: 'done', title: 'Arrived', empty: 'Nothing has arrived yet.', folded: true },
  ];
</script>

{#snippet row(t: Ticket)}
  {@const w = working.get(t.id)}
  {@const said = w && (lines[w.run.id] ?? w.lastLine)}
  {@const at = stopOf(t)}
  {@const state = stateText(t, w, now)}
  {@const wait = waitNote(t, now)}
  <a class={['line', { off: t.kind === 'job' || at < 0 }]}
    href={href({ name: 'ticket', projectId: t.projectId, ticketId: t.id, tab: defaultTab(t.status) })}
    style:--lamp="var(--lamp-{t.status})">
    <span class="name">
      <span class="head">
        <span class="state">{state}</span>
        <span class="meta">
          {#if t.kind === 'job'}<span class="tag job">job</span>{/if}
          {#if t.wontDoAt}<span class="tag">won't do</span>{/if}
          {#if inQuestionLane(t)}<span class="tag" title={LANE_TITLE}>question lane</span>{/if}
          <span>#{t.id}{t.pr ? ` · PR #${t.pr}` : ''}</span>
        </span>
      </span>
      <span class="title">{t.title}</span>
      {#if said}
        <span class="said">{said}</span>
      {:else if wait}
        <span class="note">{wait}</span>
      {:else if t.status === 'failed' && t.statusNote}
        <span class="note bad">{t.statusNote}</span>
      {/if}
    </span>
    {#if t.kind !== 'job'}
      <ol class="track" aria-label="Stage: {t.stage}">
        {#each STOPS as stop, k (stop)}
          <li class={{ past: k < at, now: k === at, live: k === at && w?.run.status === 'running', late: k >= 4 }}>
            <span class="seg"></span><span class="stop"></span>
            {#if k === at}<span class="here">{stop}</span><span class="pill">{state}</span>{/if}
          </li>
        {/each}
      </ol>
    {/if}
  </a>
{/snippet}

{#snippet rows(id: Group, empty: string, list: Ticket[])}
  {#each list as t (t.id)}
    {@render row(t)}
  {:else}
    <p class="none">{empty}</p>
  {/each}
  {#if id === 'done' && board?.olderDone}
    <p class="none">
      Done shows the newest {board.doneLimit} tickets and {board.doneLimit} jobs. Ask the
      <a href={href({ name: 'manager', projectId: project.id })}>Manager</a> about older ones.
    </p>
  {/if}
{/snippet}

<div class="tracks">
  <div class="legend" aria-hidden="true">
    <span>Ticket</span>
    <span class="stops">{#each STOPS as stop (stop)}<span>{stop}</span>{/each}</span>
  </div>

  {#if error}
    <div class="empty">
      <p>Could not load the board: {error}</p>
      <button class="btn" type="button" onclick={load}>Try again</button>
    </div>
  {:else if !board}
    <p class="none">Loading…</p>
  {:else}
    {#each GROUPS as g (g.id)}
      {@const list = groups[g.id]}
      {#if g.folded}
        <details class={['group', g.id]}>
          <summary><h2><Icon name="chevron" size={16} />{g.title} <span class="n">{list.length}</span></h2></summary>
          {@render rows(g.id, g.empty, list)}
        </details>
      {:else}
        <section class={['group', g.id]} aria-label={g.title}>
          <h2>{g.title} <span class="n">{list.length}</span></h2>
          {@render rows(g.id, g.empty, list)}
        </section>
      {/if}
    {/each}
  {/if}

  <button class="fab" type="button" onclick={() => (creating = true)}><Icon name="plus" /> New ticket</button>
  <NewTicketSheet bind:open={creating} {project} oncreated={load} />
</div>

<style>
  .tracks {
    --track: var(--line-strong);
    padding: 8px 0 calc(var(--nav-h) + var(--safe-b) + 84px);
  }
  .legend {
    display: none;
  }
  .group {
    margin-top: 18px;
  }
  h2 {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 0 16px 8px;
    font-size: 0.8rem;
    font-weight: 600;
    color: var(--ink-2);
    letter-spacing: 0.02em;
  }
  .group.you h2 {
    color: var(--attention-ink);
    font-size: 1.05rem;
  }
  summary {
    list-style: none;
    cursor: pointer;
  }
  summary::-webkit-details-marker {
    display: none;
  }
  summary h2 :global(svg) {
    transform: rotate(-90deg);
    transition: transform 0.15s;
  }
  details[open] summary h2 :global(svg) {
    transform: none;
  }
  .n {
    color: var(--muted);
    font-weight: 500;
  }
  .line {
    display: grid;
    gap: 10px;
    margin: 0 12px 8px;
    padding: 12px 14px 14px;
    border-radius: var(--r-l);
    background: var(--raised);
    box-shadow: var(--shadow-card);
    color: inherit;
    text-decoration: none;
    overflow-x: clip;
  }
  .group.you .line {
    box-shadow:
      inset 0 0 0 2px color-mix(in srgb, var(--lamp) 55%, transparent),
      var(--shadow-card);
  }
  .name {
    display: grid;
    gap: 2px;
    min-width: 0;
    overflow-wrap: anywhere; /* a long unbroken title or note wraps instead of running off the row */
  }
  .title {
    font-weight: 600;
    font-size: 1rem;
    line-height: 1.3;
  }
  .head {
    order: -1;
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 2px 10px;
  }
  .state {
    font-size: 0.78rem;
    font-weight: 600;
    color: color-mix(in srgb, var(--lamp) 70%, var(--ink));
  }
  .meta {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0 6px;
    font-size: 0.76rem;
    color: var(--muted);
  }
  .tag {
    padding: 0 7px;
    border-radius: 999px;
    background: var(--sunken);
    color: var(--ink-2);
    font-size: 0.72rem;
    font-weight: 600;
    line-height: 18px;
    white-space: nowrap;
  }
  .said {
    font-family: var(--mono);
    font-size: 0.74rem;
    color: var(--ink-2);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .note {
    font-size: 0.78rem;
    color: var(--ink-2);
  }
  .note.bad {
    color: var(--bad);
    display: -webkit-box;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }
  /* The track: one cell per stage, a segment leading into each stop. */
  .track {
    list-style: none;
    margin: 0;
    padding: 0 0 26px;
    display: grid;
    grid-template-columns: repeat(7, 1fr);
  }
  .track li {
    position: relative;
    height: 18px;
  }
  .seg {
    position: absolute;
    top: 7px;
    left: 0;
    right: 0;
    border-top: 4px dotted var(--track);
  }
  .past .seg,
  .now .seg {
    border-top: 4px solid var(--ink-2);
  }
  .now .seg {
    right: 50%;
    border-top-color: var(--lamp);
  }
  /* The rest of the lamp's cell is still ahead. */
  .now::after {
    content: '';
    position: absolute;
    top: 7px;
    left: calc(50% + 13px);
    right: 0;
    border-top: 4px dotted var(--track);
  }
  .now:last-child::after {
    display: none;
  }
  .stop {
    position: absolute;
    top: 3px;
    left: 50%;
    width: 12px;
    height: 12px;
    margin-left: -6px;
    border-radius: 50%;
    background: var(--raised);
    border: 3px solid var(--track);
  }
  .past .stop {
    border-color: var(--ink-2);
    background: var(--ink-2);
  }
  .now .stop {
    top: -2px;
    width: 22px;
    height: 22px;
    margin-left: -11px;
    border: 0;
    background: var(--lamp);
    box-shadow: 0 0 0 4px color-mix(in srgb, var(--lamp) 25%, transparent);
  }
  .live .stop {
    animation: beacon 1.6s ease-in-out infinite;
  }
  /* Phones: the stage's name sits under its lamp; the status sits above the title. */
  .here {
    position: absolute;
    top: 24px;
    left: 50%;
    transform: translateX(-50%);
    font-size: 0.72rem;
    font-weight: 600;
  }
  .track li:first-child .here {
    left: 0;
    transform: none;
  }
  .track li:last-child .here {
    left: auto;
    right: 0;
    transform: none;
  }
  .pill {
    display: none;
  }
  .tag.job {
    background: color-mix(in srgb, var(--lamp) 18%, var(--raised));
    color: var(--ink);
  }
  /* No lamp, no stage name under it. */
  .off .track {
    padding-bottom: 0;
  }
  .none {
    margin: 0 16px 8px;
    font-size: 0.86rem;
    color: var(--muted);
  }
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
  @keyframes beacon {
    50% {
      box-shadow: 0 0 0 9px color-mix(in srgb, var(--lamp) 0%, transparent);
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .live .stop {
      animation: none;
    }
    summary h2 :global(svg) {
      transition: none;
    }
  }
  /* Desktop: one row per ticket under a shared stage header; the status rides next to the lamp. */
  @media (min-width: 900px) {
    .tracks {
      max-width: 1320px;
      margin: 0 auto;
      padding: 0 24px 96px;
    }
    .legend,
    .line {
      grid-template-columns: 360px 1fr;
      column-gap: 16px;
    }
    .legend {
      position: sticky;
      top: var(--topbar-h);
      z-index: 2;
      display: grid;
      padding: 14px 14px 10px;
      background: var(--bg);
      border-bottom: 1px solid var(--line);
      font-size: 0.78rem;
      font-weight: 600;
      color: var(--ink-2);
    }
    .stops {
      display: grid;
      grid-template-columns: repeat(7, 1fr);
      text-align: center;
    }
    h2 {
      padding: 0 2px 8px;
    }
    .none {
      margin: 0 2px 8px;
    }
    .line {
      margin: 0 0 6px;
      align-items: center;
      padding: 12px 14px;
      border-radius: var(--r-m);
    }
    .line:not(.off) .state,
    .here {
      display: none;
    }
    .line:not(.off) .head {
      order: 1;
    }
    .said,
    .note {
      order: 2;
    }
    .track {
      padding: 0;
      align-items: center;
    }
    .track li {
      height: 44px;
    }
    .seg,
    .now::after {
      top: 19px;
    }
    .stop {
      top: 15px;
    }
    .now .stop {
      top: 10px;
    }
    .pill {
      display: block;
      position: absolute;
      z-index: 1;
      top: 11px;
      left: calc(50% + 18px);
      padding: 2px 8px;
      border-radius: 999px;
      background: color-mix(in srgb, var(--lamp) 14%, var(--raised));
      color: var(--ink);
      font-size: 0.72rem;
      font-weight: 600;
      white-space: nowrap;
    }
    /* Near the end of the track the status rides on the lamp's left, so it stays on the card. */
    .late .pill {
      left: auto;
      right: calc(50% + 18px);
    }
    .head {
      order: 0;
      justify-content: flex-start;
    }
    .fab {
      bottom: 24px;
      right: 24px;
    }
  }
</style>
