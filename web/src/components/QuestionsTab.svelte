<script lang="ts">
  import { api } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import { visibility } from '../lib/questions';
  import { buildStarted, canRewind, rewindLoss } from '../lib/rewind';
  import type { Round, Ticket, TicketDetail } from '../lib/types';
  import QuestionField from './QuestionField.svelte';
  import RoundFiles from './RoundFiles.svelte';
  import RoundForm from './RoundForm.svelte';
  import Sheet from './Sheet.svelte';

  let {
    rounds,
    detail,
    onsaved,
    onrewound,
  }: { rounds: Round[]; detail: TicketDetail; onsaved: (r: Round, t: Ticket, completed: boolean) => void; onrewound: () => void } = $props();

  // Rounds completed while this tab is open keep their form, showing the success state, until a later round
  // arrives; then they join the past rounds, where their answers can be changed.
  let justCompleted = $state<number[]>([]);
  const isOpen = (r: Round) => !r.completedAt || (justCompleted.includes(r.n) && !rounds.some((x) => x.n > r.n));
  const open = $derived(rounds.filter(isOpen));
  const past = $derived([...rounds.filter((r) => !isOpen(r))].reverse());
  const building = $derived(buildStarted(detail));

  function saved(r: Round, t: Ticket, completed: boolean) {
    if (completed && !justCompleted.includes(r.n)) justCompleted.push(r.n);
    onsaved(r, t, completed);
  }

  let target = $state<Round | null>(null);
  let confirming = $state(false);
  let busy = $state(false);
  const loss = $derived(target ? rewindLoss(detail, target) : []);

  function ask(r: Round) {
    target = r;
    confirming = true;
  }

  async function rewind() {
    if (!target) return;
    busy = true;
    const n = target.n;
    const res = await app.attempt(() => api.rewindRound(detail.ticket.id, n), `Round ${n} is open again`);
    busy = false;
    confirming = false;
    if (res) {
      justCompleted = justCompleted.filter((x) => x !== n);
      onrewound();
    }
  }
</script>

<div class="qtab">
  {#each open as r (r.n)}
    <RoundForm round={r} files={detail.roundFiles} onsaved={saved} />
  {/each}

  {#if !rounds.length}
    <div class="empty">
      <p>No questions yet.</p>
      <p class="small">The agent posts round 1 after it explores the repo.</p>
    </div>
  {/if}

  {#each past as r (r.n)}
    {@const vis = visibility(r.tree, r.answers)}
    <details class="past">
      <summary>
        <span class="grow">Round {r.n} · {r.tree.title}</span>
        <span class="badge ok">Complete</span>
      </summary>
      <div class="past-body">
        <RoundFiles round={r} records={detail.roundFiles} />
        {#each r.tree.questions.filter((q) => vis.get(q.id)) as q (q.id)}
          <QuestionField {q} answer={r.answers[q.id]} readonly onanswer={() => {}} />
        {/each}
        {#if canRewind(detail, r)}
          <button class="btn block" type="button" onclick={() => ask(r)}>Change answers</button>
        {:else if building && r.purpose !== 'spend_cap'}
          <p class="small muted lock">Building has started, so these answers can no longer change.</p>
        {/if}
      </div>
    </details>
  {/each}
</div>

<Sheet bind:open={confirming} title={target ? `Change round ${target.n}?` : 'Change answers?'}>
  {#if target}
    <p>Round {target.n} opens again with your answers filled in. Change what you want and submit it; the {target.stage} stage then runs on the new answers alone.</p>
    {#if loss.length}
      <p class="lose-head">This throws away:</p>
      <ul class="lose">
        {#each loss as l (l)}<li>{l}</li>{/each}
      </ul>
    {:else}
      <p class="muted">Nothing else is thrown away.</p>
    {/if}
  {/if}
  {#snippet footer()}
    <button class="btn ghost" type="button" onclick={() => (confirming = false)}>Keep answers</button>
    <button class="btn primary" type="button" disabled={busy} onclick={rewind}>Change round {target?.n}</button>
  {/snippet}
</Sheet>

<style>
  .qtab {
    display: grid;
    gap: 16px;
  }
  .past {
    border: 1px solid var(--line);
    border-radius: var(--r-l);
    background: var(--surface);
  }
  summary {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 14px;
    cursor: pointer;
    font-weight: 500;
  }
  .past-body {
    display: grid;
    gap: 10px;
    padding: 0 10px 10px;
  }
  .lock {
    margin: 0;
    padding: 4px;
  }
  .lose-head {
    margin-bottom: 4px;
    font-weight: 500;
  }
  .lose {
    margin-top: 0;
    padding-left: 20px;
    color: var(--danger, #c0392b);
  }
</style>
