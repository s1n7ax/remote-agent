<script lang="ts">
  import { onMount } from 'svelte';
  import ModelPicker from '../components/ModelPicker.svelte';
  import CiBadge from '../components/CiBadge.svelte';
  import Icon from '../components/Icon.svelte';
  import ImagesPanel from '../components/ImagesPanel.svelte';
  import LinkEditor from '../components/LinkEditor.svelte';
  import LogTab from '../components/LogTab.svelte';
  import Markdown from '../components/Markdown.svelte';
  import MarkdownField from '../components/MarkdownField.svelte';
  import MergeButton from '../components/MergeButton.svelte';
  import PrPanel from '../components/PrPanel.svelte';
  import ProofTab from '../components/ProofTab.svelte';
  import Prototypes from '../components/Prototypes.svelte';
  import QuestionsTab from '../components/QuestionsTab.svelte';
  import RequestChangesButton from '../components/RequestChangesButton.svelte';
  import Gallery from '../components/Gallery.svelte';
  import Sheet from '../components/Sheet.svelte';
  import { api, subscribe } from '../lib/api';
  import { inReview, requestImages } from '../lib/changes';
  import { linkTickets } from '../lib/markdown';
  import { app } from '../lib/app.svelte';
  import { now } from '../lib/now.svelte';
  import { plannedNote, progressText } from '../lib/plannedWait';
  import { waitNote } from '../lib/queue';
  import { clock, errorText, relative, ticketRef, toLocalInput, usd } from '../lib/format';
  import { blindWarning, confirmStart, filesOf, pastedFiles, prepareImage, refusal, seesImages } from '../lib/images';
  import { proofAllowsMerge, proofOffersMerge } from '../lib/merge';
  import { canReverify } from '../lib/reverify';
  import { summaryParts } from '../lib/summary';
  import { progress } from '../lib/questions';
  import { copyText } from '../lib/ticketId';
  import { defaultTab, href, router } from '../lib/router.svelte';
  import { CI_BADGE_TITLE, STATUS_LABEL, type LinkKind, type Project, type PullRequest, type Round, type Ticket, type TicketDetail, type TicketLink } from '../lib/types';

  let { project, ticketId, tab }: { project: Project; ticketId: number; tab: string } = $props();

  let detail = $state<TicketDetail | null>(null);
  let error = $state<string | null>(null);
  let busy = $state(false);
  let scheduling = $state(false);
  let when = $state('');
  let closing = $state(false);
  let reason = $state('');
  let editing = $state(false);
  let editTitle = $state('');
  let editIdea = $state('');

  async function load() {
    try {
      const d = await api.ticket(ticketId);
      // Go encodes empty slices as null.
      d.rounds ??= [];
      d.runs ??= [];
      d.prototypes ??= [];
      d.links ??= [];
      d.images ??= [];
      d.changeRequests ??= [];
      detail = d;
      error = null;
    } catch (e) {
      error = errorText(e);
    }
  }

  // Fresh data for every tab. What is on screen stays until it arrives: the
  // tabs read detail, and break when it is taken away under them.
  $effect(() => {
    void tab;
    load();
  });

  onMount(() =>
    subscribe((ev) => {
      if (ev.type === 'ticket' && ev.ticketId === ticketId && detail) {
        const changed = ev.data.status !== detail.ticket.status || ev.data.stage !== detail.ticket.stage || ev.data.pr !== detail.ticket.pr;
        detail.ticket = ev.data;
        if (changed) load();
      }
      // A run paused, resumed or ended: its working time freezes or goes on.
      if (ev.type === 'run' && ev.ticketId === ticketId && detail) {
        const i = detail.runs.findIndex((r) => r.id === ev.data.id);
        if (i >= 0) detail.runs[i] = ev.data;
      }
      // A linked ticket changed: its title, status or the links themselves.
      if (detail && ((ev.type === 'links' && ev.ticketId === ticketId) || (ev.type === 'ticket' && detail.links.some((l) => l.ticketId === ev.ticketId)))) {
        refreshLinks();
      }
    }),
  );

  async function refreshLinks() {
    try {
      const d = await api.ticket(ticketId);
      if (detail) detail.links = d.links ?? [];
    } catch {
      // the next event or reload tries again
    }
  }

  async function addLink(to: Ticket, kind: LinkKind) {
    const res = await app.attempt(() => api.addLink(ticketId, to.id, kind), 'Link added');
    if (res && detail) detail.links = res.links ?? [];
  }

  async function removeLink(l: TicketLink) {
    const res = await app.attempt(() => api.removeLink(ticketId, l.id), 'Link removed');
    if (res && detail) detail.links = res.links ?? [];
  }

  const t = $derived(detail?.ticket);
  // A queued ticket's wait reason shows above its status note.
  const wait = $derived(t && waitNote(t, now.ms));
  const planned = $derived(t && plannedNote(t, now.ms));

  // Adding images: the panel's button, or a paste or drop anywhere on the
  // ticket, even while the panel is tucked away.
  let adding = $state(false);
  let imageError = $state<string | null>(null);
  async function addImages(files: File[]) {
    if (!files.length || adding || !detail || t?.kind === 'job') return;
    // The ticket may change under a slow upload; only its own screen shows the result.
    const id = ticketId;
    adding = true;
    imageError = null;
    for (const f of files) {
      try {
        const file = await prepareImage(f);
        if (detail?.ticket.id !== id) break;
        const why = refusal(file, detail.images.length);
        if (why) throw new Error(why);
        const im = await api.addImage(id, file);
        if (detail?.ticket.id === id) detail.images = [...detail.images, im];
      } catch (e) {
        imageError = `${f.name}: ${errorText(e)}`;
        if (!open) app.notify(imageError, 'error');
        break;
      }
    }
    adding = false;
  }
  function onpaste(e: ClipboardEvent) {
    const files = pastedFiles(e.clipboardData);
    if (!files.length || t?.kind === 'job') return;
    e.preventDefault();
    addImages(files);
  }

  /** Whether the tucked-away settings are open; closed every time a ticket opens. */
  let open = $state(false);
  $effect(() => {
    void ticketId;
    open = false;
    editing = false;
  });

  const summary = $derived(
    t && detail
      ? summaryParts(app.agent(t.agent)?.label ?? t.agent, app.modelLabel(t.agent, t.model), t.effort, detail.links.filter((l) => !l.deleted), detail.images.length)
      : [],
  );
  const blind = $derived(!!t && !!detail && detail.images.length > 0 && !seesImages(app.state, t.agent, t.model));

  const unmerged = $derived(detail?.links.filter((l) => l.kind === 'depends_on' && (l.deleted || l.wontDo || l.status !== 'done')) ?? []);

  const live = $derived(detail?.runs.filter((r) => ['queued', 'running', 'paused'].includes(r.status)).at(-1));
  const running = $derived(!!live || detail?.ticket.status === 'working');
  const openRound = $derived(detail?.rounds.find((r) => !r.completedAt));
  const openProg = $derived(openRound ? progress(openRound.tree, openRound.answers) : null);

  const tabs = $derived([
    { id: 'questions', label: 'Questions', count: openProg ? openProg.total - openProg.answered : 0 },
    { id: 'log', label: 'Log', count: 0 },
    { id: 'proof', label: 'Proof', count: 0 },
    { id: 'requirement', label: 'Requirement', count: 0 },
    { id: 'pr', label: 'PR', count: 0 },
  ]);

  // The ticket detail carries only the PR number; CI and mergeability come from the project's GitHub view.
  let pr = $state<PullRequest | null>(null);
  let prError = $state<string | null>(null);
  async function loadPr() {
    const n = detail?.ticket.pr;
    if (!n) return;
    try {
      const gh = await api.github(project.id);
      pr = gh.pulls.find((p) => p.number === n) ?? null;
      prError = pr ? null : `PR #${n} is not open on GitHub any more.`;
    } catch (e) {
      prError = errorText(e);
    }
  }
  // The Proof tab offers Merge… too, so it needs the PR unless the proof failed.
  $effect(() => {
    if ((tab === 'pr' || (tab === 'proof' && proofAllowsMerge(detail?.proof))) && detail?.ticket.pr) loadPr();
  });
  const proofMerge = $derived(proofOffersMerge(detail?.proof, detail?.ticket.pr, pr));
  // Merge and Request changes are offered only while the ticket is In review.
  const reviewing = $derived(!!t && inReview(t));
  const onmerged = () => (load(), loadPr());

  // The ID badge says "Copied" for a moment after a copy.
  let copied = $state(false);
  let copiedTimer: ReturnType<typeof setTimeout> | undefined;
  async function copyId(id: number) {
    try {
      await navigator.clipboard.writeText(copyText(id));
    } catch {
      app.notify(`Could not copy the ticket ID. It is ${copyText(id)}: copy it by hand.`, 'error');
      return;
    }
    copied = true;
    clearTimeout(copiedTimer);
    copiedTimer = setTimeout(() => (copied = false), 1500);
  }

  // The page that lists this ticket: where the back link and deleting it go.
  const list = $derived(t?.status === 'backlog' ? 'backlog' : 'board');

  async function remove() {
    if (!confirm('Delete this ticket? Its run stops and its worktree is removed; the GitHub issue and branch stay.')) return;
    const to = list;
    const ok = await app.attempt(() => api.deleteTicket(ticketId), 'Ticket deleted');
    if (ok) router.go({ name: to, projectId: project.id });
  }

  // A link without a tab opens the ticket's default tab, once its status is known.
  $effect(() => {
    if (tab === '') {
      if (t) router.go({ name: 'ticket', projectId: project.id, ticketId, tab: defaultTab(t.status) }, true);
    } else if (!tabs.some((x) => x.id === tab)) router.go({ name: 'ticket', projectId: project.id, ticketId, tab: 'questions' }, true);
  });

  async function act(fn: () => Promise<Ticket>, ok: string) {
    busy = true;
    const res = await app.attempt(fn, ok);
    busy = false;
    if (res && detail) {
      detail.ticket = res;
      load();
    }
  }

  function changesSent(res: Ticket) {
    if (!detail) return;
    detail.ticket = res;
    load();
  }

  async function patch(v: { agent: Ticket['agent']; model: string; effort: string }) {
    if (!detail) return;
    const prev = detail.ticket;
    detail.ticket = { ...prev, ...v };
    const res = await app.attempt(() => api.patchTicket(ticketId, v));
    if (detail) detail.ticket = res ?? prev;
  }

  // Starting a ticket whose model cannot see its images needs a confirm.
  function start() {
    if (!t || !detail) return;
    if (!confirmStart(app.state, t.agent, t.model, detail.images.length)) return;
    act(() => api.start(ticketId), 'Started');
  }

  function openSchedule() {
    when = toLocalInput(t?.startAt);
    scheduling = true;
  }

  async function schedule(clear = false) {
    const startAt = new Date(when).toISOString();
    await act(
      () => api.patchTicket(ticketId, clear ? { clearStartAt: true } : { startAt }),
      clear ? 'Schedule cleared' : `Starts ${relative(startAt)}`,
    );
    scheduling = false;
  }

  function openEdit() {
    if (!t) return;
    editTitle = t.title;
    editIdea = t.idea;
    editing = true;
  }

  async function saveEdit() {
    if (!editIdea.trim()) return;
    busy = true;
    const res = await app.attempt(() => api.patchTicket(ticketId, { title: editTitle.trim(), idea: editIdea.trim() }), 'Title and idea saved');
    busy = false;
    if (res) {
      if (detail) detail.ticket = res;
      editing = false;
      return;
    }
    // A refusal (a run started meanwhile) hides the editor once the page knows.
    await load();
    if (!detail?.editable) editing = false;
  }

  function openWontDo() {
    reason = '';
    closing = true;
  }

  async function wontDo() {
    await act(() => api.wontDo(ticketId, reason), "Closed as won't do");
    closing = false;
  }

  function onsaved(r: Round, tk: Ticket) {
    if (!detail) return;
    const i = detail.rounds.findIndex((x) => x.n === r.n);
    if (i >= 0) detail.rounds[i] = r;
    detail.ticket = tk;
  }
</script>

<svelte:document {onpaste} />

{#snippet requestChanges()}
  {#if reviewing && detail}
    <RequestChangesButton ticket={detail.ticket} images={detail.images.length} onsent={changesSent} />
  {/if}
{/snippet}

{#snippet notMerged()}
  <p class="note bad">Not merged yet: {unmerged.map(ticketRef).join(', ')}, which this ticket depends on. Merging is still your call.</p>
{/snippet}

{#if error}
  <div class="page"><div class="empty"><p>Could not load ticket #{ticketId}: {error}</p><button class="btn" type="button" onclick={load}>Try again</button></div></div>
{:else if !t || !detail}
  <div class="page"><p class="muted">Loading…</p></div>
{:else}
  <div
    class="page ticket"
    style:--lamp="var(--lamp-{t.status})"
    role="presentation"
    ondragover={(e) => {
      if (e.dataTransfer?.types.includes('Files')) e.preventDefault();
    }}
    ondrop={(e) => {
      // Only files: dragged text still drops into the text fields.
      const files = filesOf(e.dataTransfer);
      if (!files.length) return;
      e.preventDefault();
      addImages(files);
    }}>
    <header class="head">
      <a class="back" href={href({ name: list, projectId: project.id })}><Icon name="back" size={18} /> {list === 'backlog' ? 'Backlog' : 'Board'}</a>
      <div class="title">
        <h1>{t.title}</h1>
        {#if detail.editable}
          <button class="btn ghost" type="button" disabled={busy} onclick={openEdit}><Icon name="pencil" size={16} /> Edit</button>
        {/if}
      </div>
      <div class="row wrap status">
        <span class="pill"><span class="lamp"></span>{STATUS_LABEL[t.status]}</span>
        {#if t.origin === 'ci_watch'}<span class="badge ci" title={CI_BADGE_TITLE}>CI</span>{/if}
        {#if t.wontDoAt}<span class="badge wontdo">won't do</span>{/if}
        <span class="badge">{t.kind === 'job' ? 'job' : `stage: ${t.stage}`}</span>
        <button class="badge copy-id" type="button" aria-label={copied ? 'Copied' : `Copy ticket ID ${copyText(t.id)}`} onclick={() => copyId(t.id)}>
          <Icon name={copied ? 'check' : 'copy'} size={14} />{copied ? 'Copied' : `ID ${t.id}`}
        </button>
        {#if t.issue}<a class="badge" href="https://github.com/{project.repo}/issues/{t.issue}" target="_blank" rel="noopener noreferrer">issue #{t.issue}</a>{/if}
        {#if t.agent === 'pi'}<span class="badge">{usd(t.spendUsd)}{t.spendCapUsd > 0 ? ` of ${usd(t.spendCapUsd)}` : ' spent'}</span>{/if}
      </div>
      {#if planned}
        <p class="note">{planned}</p>
        <p class="note">{t.plannedWait?.reason}</p>
      {:else if t.waitUntil}
        <p class="note">Waiting until {clock(t.waitUntil)} ({relative(t.waitUntil)}). It resumes by itself.</p>
      {:else if t.startAt && t.status === 'backlog'}
        <p class="note">Scheduled to start {clock(t.startAt)} ({relative(t.startAt)}).</p>
      {/if}
      {#if t.wontDoAt}
        <p class="note">Closed as won't do {relative(t.wontDoAt)}{t.wontDoReason ? ':' : '.'}</p>
        {#if t.wontDoReason}<p class="reason">{t.wontDoReason}</p>{/if}
      {/if}
      {#if detail.fromConversation}
        <p class="note"><a href={href({ name: 'manager', projectId: project.id, conversationId: detail.fromConversation })}>From a Manager conversation</a></p>
      {/if}
      {#if wait}<p class="note">{wait}</p>{/if}
      {#if t.statusNote && !planned && !(t.wontDoAt && t.statusNote === "won't do")}<p class={['note', { bad: t.status === 'failed' }]}>{t.statusNote}</p>{/if}
    </header>

    <div class="controls">
      <button class="summary" type="button" aria-haspopup="dialog" onclick={() => (open = true)}>
        <Icon name="settings" size={16} />
        <span class="parts">{#each summary as part, i (i)}<span>{part}</span>{/each}</span>
      </button>
      {#if blind}<p class="warn-box" role="status">{blindWarning(detail.images.length)}</p>{/if}
      <div class="actions">
        {#if t.status === 'backlog'}
          <button class="btn primary" type="button" disabled={busy} onclick={start}><Icon name="play" size={16} /> Start</button>
          <button class="btn" type="button" disabled={busy} onclick={openSchedule}><Icon name="calendar" size={16} /> {t.startAt ? 'Reschedule' : 'Schedule'}</button>
        {/if}
        {#if live?.status === 'running'}
          <button class="btn" type="button" disabled={busy} onclick={() => act(() => api.pause(ticketId), 'Paused')}><Icon name="pause" size={16} /> Pause</button>
        {/if}
        {#if live?.status === 'paused'}
          <button class="btn primary" type="button" disabled={busy} onclick={() => act(() => api.resume(ticketId), 'Resumed')}><Icon name="play" size={16} /> Resume</button>
        {/if}
        {#if t.inPlannedWait}
          <button class="btn primary" type="button" disabled={busy} onclick={() => act(() => api.continueNow(ticketId), 'Continuing')}><Icon name="play" size={16} /> Continue now</button>
        {/if}
        {#if live || ['ready', 'working', 'waiting'].includes(t.status)}
          <button class="btn danger" type="button" disabled={busy} onclick={() => act(() => api.stop(ticketId), 'Stopped')}><Icon name="stop" size={16} /> Stop</button>
        {/if}
        {#if ['backlog', 'done', 'failed'].includes(t.status)}
          <button class="btn ghost danger" type="button" disabled={busy} onclick={remove}>Delete</button>
        {/if}
        {#if t.status === 'failed'}
          <button class="btn primary" type="button" disabled={busy} onclick={() => act(() => api.retry(ticketId), 'Retrying')}><Icon name="retry" size={16} /> Retry</button>
        {/if}
        {#if canReverify(t)}
          <button class="btn" type="button" disabled={busy} title="Test the PR's current head again: CI, then verify" onclick={() => act(() => api.reverify(ticketId), 'Waiting for CI, then verify')}><Icon name="check" size={16} /> Re-verify</button>
        {/if}
        {#if t.status !== 'done'}
          <button class="btn danger" type="button" disabled={busy} onclick={openWontDo}><Icon name="x" size={16} /> Won't do</button>
        {/if}
        {#if t.wontDoAt}
          <button class="btn primary" type="button" disabled={busy} onclick={() => act(() => api.reopen(ticketId), 'Reopened')}><Icon name="retry" size={16} /> Reopen</button>
        {/if}
      </div>
    </div>

    {#if t.plannedWait}
      <details class="panel handover" open={t.inPlannedWait}>
        <summary><h2>Handover note</h2> <span class="small muted">{progressText(t.plannedWait)} · written {clock(t.plannedWait.createdAt)}</span></summary>
        <Markdown src={t.plannedWait.handover} />
      </details>
    {/if}

    <nav class="tabs" aria-label="Ticket sections">
      {#each tabs as x (x.id)}
        <a class={{ on: tab === x.id }} href={href({ name: 'ticket', projectId: project.id, ticketId, tab: x.id })} aria-current={tab === x.id ? 'page' : undefined}>
          {x.label}{#if x.count}<span class="count">{x.count}</span>{/if}
        </a>
      {/each}
    </nav>

    {#if tab === 'questions'}
      {#if detail.prototypes?.length}
        <Prototypes {ticketId} prototypes={detail.prototypes} preview={detail.preview} onchange={load} />
      {/if}
      <QuestionsTab rounds={detail.rounds} {detail} {onsaved} onrewound={load} />
    {:else if tab === 'log'}
      <LogTab projectId={project.id} {ticketId} runs={detail.runs} />
    {:else if tab === 'proof'}
      <ProofTab proof={detail.proof} files={detail.proofFiles}>
        {#if reviewing}
          <section class="panel merge-bar" aria-label="Merge">
            {#if proofMerge && pr && unmerged.length}{@render notMerged()}{/if}
            <div class="row wrap">
              {#if proofMerge && pr}
                <CiBadge pr={pr.number} ci={pr.ci} />
                <MergeButton {pr} projectId={project.id} {onmerged} />
              {/if}
              {@render requestChanges()}
            </div>
          </section>
        {/if}
      </ProofTab>
    {:else if tab === 'requirement'}
      <section class="panel">
        <h2>Idea</h2>
        <Markdown src={linkTickets(t.idea, t.projectId)} breaks />
      </section>
      <section class="panel">
        <h2>Requirement</h2>
        {#if t.requirement}<Markdown src={t.requirement} />{:else}<p class="muted">Written after round 1 is answered.</p>{/if}
      </section>
      <section class="panel">
        <h2>Decisions</h2>
        {#if t.decisions}<Markdown src={t.decisions} />{:else}<p class="muted">Written during the design stage.</p>{/if}
      </section>
      {#if detail.changeRequests.length}
        <section class="panel" aria-label="Change requests">
          <h2>Change requests</h2>
          <ol class="changes">
            {#each detail.changeRequests as cr (cr.n)}
              {@const ims = requestImages(cr, detail.images)}
              <li>
                <p class="small muted">Change request {cr.n} · sent {clock(cr.createdAt)}</p>
                <Markdown src={cr.note} />
                {#if ims.length}
                  <Gallery ids={ims.map((im) => im.artifactId)} numbers={ims.map((im) => im.n)} label="Image" aspect="1" min="84px" />
                {/if}
              </li>
            {/each}
          </ol>
        </section>
      {/if}
    {:else if tab === 'pr'}
      {#if !t.pr}
        <div class="empty"><p>No pull request yet.</p><p class="small">The build stage opens a draft PR.</p></div>
      {:else if pr}
        {#if unmerged.length}{@render notMerged()}{/if}
        <PrPanel {pr} projectId={project.id} {onmerged} merge={reviewing}>
          {#snippet actions()}{@render requestChanges()}{/snippet}
        </PrPanel>
      {:else if prError}
        <div class="empty">
          <p>{prError}</p>
          <a class="btn" href="https://github.com/{project.repo}/pull/{t.pr}" target="_blank" rel="noopener noreferrer">Open PR #{t.pr} on GitHub</a>
        </div>
      {:else}
        <p class="muted">Loading PR #{t.pr}…</p>
      {/if}
    {/if}
  </div>

  <Sheet bind:open title={t?.kind === 'job' ? 'Agent' : 'Agent, links and images'}>
    {#if t && detail}
      <div class="settings">
        <ModelPicker agent={t.agent} model={t.model} effort={t.effort} images={detail.images.length} warn={false} onchange={patch} />
        {#if t.kind !== 'job'}
          <section class="sub" aria-label="Linked tickets">
            <h2>Links</h2>
            <LinkEditor projectId={project.id} selfId={t.id} links={detail.links} kinds={['depends_on', 'blocks', 'related']} onadd={addLink} onremove={removeLink} />
          </section>
          <ImagesPanel {ticketId} bind:images={detail.images} {adding} error={imageError} onadd={addImages} />
        {/if}
      </div>
    {/if}
  </Sheet>

  <Sheet bind:open={scheduling} title="Schedule start">
    <label class="field">Start at <input type="datetime-local" bind:value={when} /></label>
    {#snippet footer()}
      {#if t?.startAt}<button class="btn" type="button" onclick={() => schedule(true)}>Clear</button>{/if}
      <button class="btn primary grow" type="button" disabled={!when || busy} onclick={() => schedule()}>Schedule</button>
    {/snippet}
  </Sheet>

  <Sheet bind:open={editing} title="Edit title and idea">
    <p class="small muted">You can change these until the first run starts. The GitHub issue is updated too.</p>
    <label class="field">Title <input type="text" bind:value={editTitle} placeholder="Left empty, it is taken from the idea's first line" /></label>
    <div class="field">
      Idea
      <MarkdownField bind:value={editIdea} label="Idea" rows={8} />
    </div>
    {#if !editIdea.trim()}<p class="small warn">The idea cannot be empty.</p>{/if}
    {#snippet footer()}
      <button class="btn" type="button" onclick={() => (editing = false)}>Cancel</button>
      <button class="btn primary grow" type="button" disabled={busy || !editIdea.trim()} onclick={saveEdit}>Save</button>
    {/snippet}
  </Sheet>

  <Sheet bind:open={closing} title="Close as won't do">
    <p class="small">
      The ticket moves to Done, marked won't do. Its GitHub issue closes as not planned{t?.pr ? `, PR #${t.pr} closes without merging` : ''} and open
      questions are dropped. Reopen brings it back where it left off.
    </p>
    {#if running}<p class="warn">A run is active on this ticket. It will be stopped.</p>{/if}
    <label class="field">Reason (optional) <textarea bind:value={reason} rows="3" placeholder="Shown on the ticket and posted to the issue"></textarea></label>
    {#snippet footer()}
      <button class="btn" type="button" onclick={() => (closing = false)}>Cancel</button>
      <button class="btn danger grow" type="button" disabled={busy} onclick={wontDo}>{running ? 'Stop the run and close' : "Close as won't do"}</button>
    {/snippet}
  </Sheet>
{/if}

<style>
  .head {
    display: grid;
    gap: 8px;
  }
  .title {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 8px;
  }
  .title h1 {
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .title .btn {
    flex: none;
  }
  .field {
    display: grid;
    gap: 6px;
    font-size: 0.86rem;
    color: var(--ink-2);
    font-weight: 500;
  }
  .back {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    color: var(--ink-2);
    text-decoration: none;
    font-size: 0.88rem;
    justify-self: start;
    min-height: 32px;
  }
  .pill {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 26px;
    padding: 0 10px;
    border-radius: 999px;
    background: color-mix(in srgb, var(--lamp) 16%, var(--surface));
    color: var(--ink);
    font-weight: 600;
    font-size: 0.82rem;
  }
  a.badge {
    text-decoration: none;
  }
  .copy-id {
    border: 0;
    font: inherit;
    font-size: 0.76rem;
    cursor: pointer;
  }
  .note {
    font-size: 0.9rem;
    color: var(--ink-2);
    overflow-wrap: anywhere; /* an error's long URL wraps instead of widening the page */
  }
  .note.bad {
    color: var(--bad);
  }
  .reason {
    white-space: pre-wrap;
    padding-left: 10px;
    border-left: 3px solid var(--line);
  }
  .badge.wontdo {
    font-weight: 600;
  }
  .warn {
    color: var(--bad);
    font-weight: 500;
  }
  .controls {
    display: grid;
    gap: 10px;
  }
  .summary {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    width: 100%;
    min-height: 36px;
    padding: 8px 12px;
    border: 1px solid var(--line);
    border-radius: var(--r-m);
    background: var(--surface);
    color: var(--ink-2);
    font: inherit;
    font-size: 0.86rem;
    text-align: left;
    cursor: pointer;
  }
  .summary > :global(svg) {
    flex: none;
    margin-top: 2px;
  }
  .parts {
    display: flex;
    flex-wrap: wrap;
    gap: 2px 6px;
    min-width: 0;
  }
  .parts > span + span::before {
    content: '·';
    margin-right: 6px;
    color: var(--muted);
  }
  .settings {
    display: grid;
    gap: 18px;
  }
  .settings :global(.panel) {
    padding: 0;
    border: 0;
    background: none;
    box-shadow: none;
  }
  .warn-box {
    margin: 0;
    padding: 8px 10px;
    border-radius: var(--r-m);
    background: var(--attention-soft);
    color: var(--attention-ink);
    font-size: 0.86rem;
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .handover summary {
    cursor: pointer;
  }
  .handover h2 {
    display: inline;
  }
  .actions:empty {
    display: none;
  }
  .tabs {
    display: flex;
    gap: 2px;
    overflow-x: auto;
    scrollbar-width: none;
    border-bottom: 1px solid var(--line);
    position: sticky;
    top: var(--topbar-h);
    background: var(--bg);
    z-index: 3;
    margin: 0 -16px;
    padding: 0 12px;
  }
  .tabs a {
    flex: none;
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 44px;
    padding: 0 10px;
    color: var(--ink-2);
    text-decoration: none;
    font-weight: 500;
    font-size: 0.9rem;
    border-bottom: 2px solid transparent;
    margin-bottom: -1px;
  }
  .tabs a.on {
    color: var(--ink);
    border-bottom-color: var(--ink);
  }
  .count {
    min-width: 20px;
    height: 20px;
    padding: 0 6px;
    border-radius: 10px;
    background: var(--attention);
    color: #1d1400;
    font-size: 0.74rem;
    font-weight: 600;
    display: inline-grid;
    place-items: center;
  }
  /* The Proof tab's Merge… and Request changes… stay on screen: pinned just
     above the floating nav (--nav-h is 0 on wide screens) while the report
     scrolls under them, and settled after the report's end when scrolled there,
     so they never cover its last line. */
  .merge-bar {
    position: sticky;
    bottom: calc(var(--nav-h) + var(--safe-b) + 8px);
    z-index: 2;
    box-shadow: 0 -4px 16px rgb(10 16 26 / 12%);
  }
  .changes {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 16px;
  }
  .changes li {
    display: grid;
    gap: 8px;
  }
  .changes li + li {
    padding-top: 16px;
    border-top: 1px solid var(--line);
  }
  /* Wide screens: the whole ticket page grows, capped and centred. */
  @media (min-width: 900px) {
    .page.ticket {
      max-width: 1440px;
      padding-inline: 32px;
    }
    .tabs {
      margin: 0 -32px;
      padding: 0 28px;
    }
  }
</style>
