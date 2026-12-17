<script lang="ts">
  // Prototype "Tracks": one project; every ticket is a line through the /ship
  // stages, lit where it stands. Look only: a tap opens the ticket.
  import { onMount } from 'svelte';
  import NewTicketSheet from '../components/NewTicketSheet.svelte';
  import Icon from '../components/Icon.svelte';
  import { duration, relative } from '../lib/format';
  import { LiveBoards, STOPS, TURN, type Turn } from '../lib/live.svelte';
  import { defaultTab, href } from '../lib/router.svelte';
  import { STATUS_LABEL, type Project, type Ticket } from '../lib/types';

  let { project }: { project: Project } = $props();

  const live = new LiveBoards(() => [project.id]);
  let creating = $state(false);
  let open = $state<Record<string, boolean>>({ later: false, done: false });

  $effect(() => {
    void project.id;
    live.loaded = false;
    live.load();
  });
  onMount(() => live.watch());

  const GROUPS: { id: Turn; title: string; empty: string }[] = [
    { id: 'you', title: 'Stopped for you', empty: 'Nothing is waiting on you.' },
    { id: 'agents', title: 'Moving', empty: 'No agent is on the line.' },
    { id: 'later', title: 'Backlog', empty: 'The backlog is empty.' },
    { id: 'done', title: 'Arrived', empty: 'Nothing has arrived yet.' },
  ];
  const groups = $derived(Object.fromEntries(GROUPS.map((g) => [g.id, live.all.filter((t) => TURN[t.status] === g.id)])) as Record<Turn, Ticket[]>);
  const board = $derived(live.boards[project.id]);

  function at(t: Ticket): number {
    if (t.status === 'backlog') return -1;
    return STOPS.indexOf(t.stage);
  }

  function sub(t: Ticket): string {
    const ms = live.worked(t);
    if (ms !== null) return `${STATUS_LABEL[t.status]} · ${duration(ms)}`;
    if (t.waitUntil) return `${STATUS_LABEL[t.status]} · resumes ${relative(t.waitUntil, live.now)}`;
    if (t.startAt && t.status === 'backlog') return `Starts ${relative(t.startAt, live.now)}`;
    return STATUS_LABEL[t.status];
  }
</script>

{#snippet track(t: Ticket)}
  {@const i = at(t)}
  {#if t.kind === 'job'}
    <div class="track job"><span class="pill">job · {sub(t)}</span></div>
  {:else}
    <ol class="track" aria-label="Stage {t.stage}">
      {#each STOPS as st, k (st)}
        <li class={{ past: k < i, now: k === i, live: k === i && live.worked(t) !== null }}>
          <span class="seg"></span><span class="stop"></span>
          {#if k === i}<span class="here">{st}</span>{/if}
          {#if k === i}<span class="pill">{sub(t)}</span>{/if}
        </li>
      {/each}
    </ol>
  {/if}
{/snippet}

<div class="tracks">
  <header class="legend" aria-hidden="true">
    <span class="h">Ticket</span>
    {#each STOPS as st (st)}<span>{st}</span>{/each}
  </header>

  {#if live.error}
    <div class="empty">
      <p>Could not load the board: {live.error}</p>
      <button class="btn" type="button" onclick={live.load}>Try again</button>
    </div>
  {:else if !live.loaded}
    <p class="muted pad">Loading…</p>
  {:else}
    {#each GROUPS as g (g.id)}
      {@const list = groups[g.id]}
      {@const folds = g.id === 'later' || g.id === 'done'}
      <section class={['group', g.id]}>
        <h2>
          {#if folds}
            <button type="button" aria-expanded={open[g.id]} onclick={() => (open[g.id] = !open[g.id])}
              ><Icon name={open[g.id] ? 'down' : 'chevron'} size={16} />{g.title} <span class="n">{list.length}</span></button>
          {:else}
            {g.title} <span class="n">{list.length}</span>
          {/if}
        </h2>
        {#if !folds || open[g.id]}
          {#each list as t (t.id)}
            {@const line = live.lines[t.id]?.at(-1)}
            <a class="line" href={href({ name: 'ticket', projectId: t.projectId, ticketId: t.id, tab: defaultTab(t.status) })} style:--lamp="var(--lamp-{t.status})">
              <span class="name">
                <span class="title">{t.title}</span>
                <span class="state">{t.kind === 'job' ? 'job · ' : ''}{sub(t)}</span>
                <span class="meta">
                  #{t.id}{#if t.pr} · PR #{t.pr}{/if}{#if t.wontDoAt} · won't do{/if}
                </span>
                {#if line}<span class="said">{line.text}</span>
                {:else if t.status === 'failed' && t.statusNote}<span class="said bad">{t.statusNote}</span>{/if}
              </span>
              {@render track(t)}
            </a>
          {:else}
            <p class="none">{g.empty}</p>
          {/each}
          {#if g.id === 'done' && board?.olderDone}
            <p class="none">Done shows the newest {board.doneLimit} tickets and {board.doneLimit} jobs. Ask the <a href={href({ name: 'manager', projectId: project.id })}>Manager</a> about older ones.</p>
          {/if}
        {/if}
      </section>
    {/each}
  {/if}

  <button class="fab" type="button" onclick={() => (creating = true)}><Icon name="plus" /> New ticket</button>
  <NewTicketSheet bind:open={creating} {project} oncreated={live.load} />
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
  h2 button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    border: 0;
    background: none;
    padding: 0;
    font: inherit;
    color: inherit;
    cursor: pointer;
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
  }
  .title {
    font-weight: 600;
    font-size: 1rem;
    line-height: 1.3;
  }
  .state {
    order: -1;
    font-size: 0.78rem;
    font-weight: 600;
    color: color-mix(in srgb, var(--lamp) 70%, var(--ink));
  }
  .meta {
    font-size: 0.76rem;
    color: var(--muted);
  }
  .said {
    font-family: var(--mono);
    font-size: 0.74rem;
    color: var(--ink-2);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .said.bad {
    font-family: inherit;
    color: var(--bad);
  }
  /* The line: one cell per stage, a segment leading into each stop. */
  .track {
    list-style: none;
    margin: 0;
    padding: 0 0 30px;
    display: grid;
    grid-template-columns: repeat(7, 1fr);
    position: relative;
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
    height: 4px;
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
  .here {
    position: absolute;
    top: 24px;
    left: 50%;
    transform: translateX(-50%);
    font-size: 0.72rem;
    font-weight: 600;
  }
  .pill {
    position: absolute;
    top: 24px;
    white-space: nowrap;
    font-size: 0.72rem;
    font-weight: 600;
    color: var(--ink-2);
    display: none;
  }
  /* Phones: the stage name sits under the lamp; status and time go under the title. */
  .track li:first-child .here {
    left: 0;
    transform: none;
  }
  .track li:last-child .here {
    left: auto;
    right: 0;
    transform: none;
  }
  .track.job {
    display: block;
    padding: 0;
  }
  .track.job .pill {
    position: static;
    display: inline-block;
    padding: 3px 10px;
    border-radius: 999px;
    background: color-mix(in srgb, var(--lamp) 16%, transparent);
    color: var(--ink);
  }
  .none,
  .pad {
    margin: 0 16px;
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
  }
  /* Desktop: one row per ticket across a shared stage header. */
  @media (min-width: 900px) {
    .tracks {
      max-width: 1320px;
      margin: 0 auto;
      padding: 0 24px 96px;
    }
    .legend {
      position: sticky;
      top: var(--topbar-h);
      z-index: 2;
      display: grid;
      grid-template-columns: 360px repeat(7, 1fr);
      column-gap: 0;
      padding: 14px 14px 10px;
      background: var(--bg);
      border-bottom: 1px solid var(--line);
      font-size: 0.78rem;
      font-weight: 600;
      color: var(--ink-2);
      text-align: center;
    }
    .legend .h {
      text-align: left;
      margin-right: 10px;
    }
    h2 {
      padding: 0 2px 8px;
    }
    .line {
      margin: 0 0 6px;
      grid-template-columns: 360px 1fr;
      align-items: center;
      padding: 12px 14px;
      border-radius: var(--r-m);
    }
    .track {
      padding: 0;
      height: 44px;
      align-items: center;
    }
    .track li {
      height: 44px;
    }
    .seg {
      top: 19px;
    }
    .stop {
      top: 15px;
    }
    .now .stop {
      top: 10px;
    }
    .here,
    .state {
      display: none;
    }
    .pill {
      display: block;
      z-index: 1;
      top: 11px;
      left: calc(50% + 18px);
      padding: 2px 8px;
      border-radius: 999px;
      background: color-mix(in srgb, var(--lamp) 14%, var(--raised));
      color: var(--ink);
    }
    .track.job {
      padding-left: 8px;
    }
    .fab {
      bottom: 24px;
      right: 24px;
    }
  }
</style>
