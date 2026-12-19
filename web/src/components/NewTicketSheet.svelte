<script lang="ts">
  import { api } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import { confirmStart, filesOf, pastedFiles } from '../lib/images';
  import { linkTickets } from '../lib/markdown';
  import { router } from '../lib/router.svelte';
  import type { AgentKind, LinkKind, Project, Ticket, TicketLink } from '../lib/types';
  import ModelPicker from './ModelPicker.svelte';
  import LinkEditor from './LinkEditor.svelte';
  import MarkdownField from './MarkdownField.svelte';
  import Sheet from './Sheet.svelte';
  import UploadQueue, { type Queued } from './UploadQueue.svelte';

  let { open = $bindable(false), project, oncreated }: { open?: boolean; project: Project; oncreated: () => void } = $props();

  let idea = $state('');
  // Project defaults, overridable by the pickers.
  let agent = $derived<AgentKind>(project.agent);
  let model = $derived(project.model);
  let effort = $derived(project.effort);
  let prototypes = $state(false);
  let busy = $state(false);
  // Links to add with the ticket; ids are local only.
  let links = $state<TicketLink[]>([]);
  let nextLinkId = 1;

  function addLink(t: Ticket, kind: LinkKind) {
    links.push({ id: nextLinkId++, kind, ticketId: t.id, title: t.title, issue: t.issue, status: t.status });
  }

  function removeLink(l: TicketLink) {
    links = links.filter((x) => x !== l);
  }

  let queued = $state<Queued[]>([]);
  let picker = $state<UploadQueue>();
  const uploading = $derived(queued.some((q) => !q.id && !q.error));
  const failed = $derived(queued.some((q) => q.error));

  function onpaste(e: ClipboardEvent) {
    const files = pastedFiles(e.clipboardData);
    if (!files.length) return;
    e.preventDefault();
    picker?.add(files);
  }

  async function create(start: boolean) {
    if (!idea.trim() || uploading || failed) return;
    if (start && !confirmStart(app.state, agent, model, queued.length)) return;
    busy = true;
    const images = queued.map((q) => q.id!);
    const t = await app.attempt(
      () =>
        api.createTicket(project.id, {
          idea: idea.trim(),
          agent,
          model,
          effort,
          prototypes,
          start,
          images,
          dependsOn: links.filter((l) => l.kind === 'depends_on').map((l) => l.ticketId),
          related: links.filter((l) => l.kind === 'related').map((l) => l.ticketId),
        }),
      start ? 'Ticket created and started' : 'Ticket created in backlog',
    );
    busy = false;
    if (!t) return;
    idea = '';
    picker?.clear();
    prototypes = false;
    links = [];
    ({ agent, model, effort } = project);
    open = false;
    oncreated();
    if (start) router.go({ name: 'ticket', projectId: project.id, ticketId: t.id, tab: 'log' });
  }
</script>

<Sheet bind:open title="New ticket">
  <div
    class="drop"
    role="group"
    aria-label="New ticket"
    ondragover={(e) => e.preventDefault()}
    ondrop={(e) => {
      e.preventDefault();
      picker?.add(filesOf(e.dataTransfer));
    }}>
    <div class="field">
      Rough idea
      <MarkdownField
        bind:value={idea}
        label="Rough idea"
        rows={5}
        {onpaste}
        preview={(s) => linkTickets(s, project.id)}
        placeholder="What should change, and why? The agent will ask what it needs. Markdown works." />
    </div>
    <UploadQueue bind:this={picker} projectId={project.id} bind:queued />
  </div>
  <ModelPicker {agent} {model} {effort} images={queued.length} onchange={(v) => ({ agent, model, effort } = v)} />
  <label class="toggle">
    <input type="checkbox" bind:checked={prototypes} />
    <span>
      <strong>Prototypes</strong>
      <span class="muted small">Build 2–3 options with screenshots and a live preview to pick from.</span>
    </span>
  </label>
  {#if open}
    <div class="field">
      Links
      <LinkEditor projectId={project.id} {links} kinds={['depends_on', 'related']} onadd={addLink} onremove={removeLink} />
    </div>
  {/if}
  {#snippet footer()}
    <button class="btn grow" type="button" disabled={busy || uploading || failed || !idea.trim()} onclick={() => create(false)}>Create</button>
    <button class="btn primary grow" type="button" disabled={busy || uploading || failed || !idea.trim()} onclick={() => create(true)}>Create &amp; start</button>
  {/snippet}
</Sheet>

<style>
  .field {
    display: grid;
    gap: 6px;
    font-size: 0.86rem;
    color: var(--ink-2);
    font-weight: 500;
  }
  .drop {
    display: grid;
    gap: 10px;
  }
  .toggle {
    display: flex;
    gap: 12px;
    align-items: flex-start;
    padding: 12px;
    border: 1px solid var(--line);
    border-radius: var(--r-m);
    cursor: pointer;
  }
  .toggle input {
    width: 20px;
    height: 20px;
    margin: 2px 0 0;
    accent-color: var(--primary);
  }
  .toggle > span {
    display: grid;
    gap: 2px;
  }
</style>
