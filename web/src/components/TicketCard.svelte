<script lang="ts">
  import { app } from '../lib/app.svelte';
  import { clock, relative } from '../lib/format';
  import { inQuestionLane, LANE_TITLE } from '../lib/lane';
  import { now } from '../lib/now.svelte';
  import { plannedNote } from '../lib/plannedWait';
  import { waitNote } from '../lib/queue';
  import { defaultTab, href } from '../lib/router.svelte';
  import { CI_BADGE_TITLE, type Ticket } from '../lib/types';

  let { t }: { t: Ticket } = $props();
  const attention = $derived(t.status === 'needs_input');
  const wait = $derived(waitNote(t, now.ms));
  const planned = $derived(plannedNote(t, now.ms));
</script>

<a class={['card', { attention }]} data-ticket={t.id} href={href({ name: 'ticket', projectId: t.projectId, ticketId: t.id, tab: defaultTab(t.status) })}>
  {#if attention}
    <div class="ask">
      <span>Waiting for your answers</span>
    </div>
  {/if}
  <h3>{t.title}</h3>
  <div class="meta">
    {#if t.origin === 'ci_watch'}<span class="badge ci" title={CI_BADGE_TITLE}>CI</span>{/if}
    {#if t.wontDoAt}<span class="badge wontdo">won't do</span>{/if}
    <span class="badge">{t.kind === 'job' ? 'job' : t.stage}</span>
    {#if inQuestionLane(t)}<span class="badge lane" title={LANE_TITLE}>question lane</span>{/if}
    <span class="badge">{app.modelLabel(t.agent, t.model)} · {t.effort}</span>
    {#if t.agent !== 'claude'}<span class="badge">{app.agent(t.agent)?.label ?? t.agent}</span>{/if}
    {#if t.pr}<span class="badge">PR #{t.pr}</span>{/if}
    {#if t.agent === 'pi' && t.spendUsd > 0}<span class="badge">${t.spendUsd.toFixed(2)}</span>{/if}
  </div>
  {#if wait}
    <p class="note">{wait}</p>
  {:else if planned}
    <p class="note">{planned}</p>
    <p class="note why">{t.plannedWait?.reason}</p>
  {:else if t.waitUntil}
    <p class="note">Resumes {relative(t.waitUntil)} <span class="muted">({clock(t.waitUntil)})</span></p>
  {:else if t.startAt && t.status === 'backlog'}
    <p class="note">Starts {relative(t.startAt)} <span class="muted">({clock(t.startAt)})</span></p>
  {:else if t.statusNote && t.status === 'failed'}
    <p class="note bad">{t.statusNote}</p>
  {/if}
</a>

<style>
  .card {
    display: grid;
    grid-template-columns: minmax(0, 1fr); /* a long unbroken title wraps inside the card */
    gap: 8px;
    padding: 12px;
    background: var(--raised);
    border-radius: var(--r-m);
    box-shadow: var(--shadow-card);
    color: inherit;
    text-decoration: none;
    border-left: 3px solid var(--lamp);
  }
  .card.attention {
    background: color-mix(in srgb, var(--attention-soft) 70%, var(--raised));
    box-shadow:
      0 0 0 1px color-mix(in srgb, var(--attention) 55%, transparent),
      var(--shadow-card);
  }
  .ask {
    display: flex;
    justify-content: space-between;
    font-size: 0.78rem;
    font-weight: 600;
    color: var(--attention-ink);
  }
  h3 {
    font-size: 0.95rem;
    font-weight: 500;
    line-height: 1.3;
  }
  .meta {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
  }
  .badge.wontdo,
  .badge.lane {
    font-weight: 600;
  }
  .note {
    font-size: 0.82rem;
    color: var(--ink-2);
  }
  .note.bad {
    color: var(--bad);
  }
  .note.bad,
  .note.why {
    display: -webkit-box;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }
</style>
