<script lang="ts">
  import { api } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import { errorText } from '../lib/format';
  import { count, nameMatches } from '../lib/settings';
  import type { DeleteSummary, Project } from '../lib/types';
  import Sheet from './Sheet.svelte';

  // The confirmation for deleting a project: it says what goes, and Delete
  // stays off until the project's name is typed.
  let {
    open = $bindable(false),
    project,
    ondeleted,
  }: {
    open?: boolean;
    project: Project;
    /** Called once the project is deleted. */
    ondeleted?: () => void;
  } = $props();

  let typed = $state('');
  let summary = $state<DeleteSummary | null>(null);
  let loadError = $state('');
  let deleting = $state(false);
  let failed = $state('');

  // Every opening starts empty and fetches the counts as they are now.
  $effect(() => {
    if (!open) return;
    typed = '';
    summary = null;
    loadError = '';
    failed = '';
    const id = project.id;
    api
      .deleteSummary(id)
      .then((s) => {
        if (open && project.id === id) summary = s;
      })
      .catch((e) => (loadError = errorText(e)));
  });

  const matches = $derived(nameMatches(typed, project.name));

  async function remove() {
    deleting = true;
    failed = '';
    try {
      await api.deleteProject(project.id);
    } catch (e) {
      // Nothing was deleted; say why and keep the sheet open.
      failed = errorText(e);
      return;
    } finally {
      deleting = false;
    }
    open = false;
    app.notify(`${project.name} deleted`);
    ondeleted?.();
  }
</script>

<Sheet bind:open title="Delete {project.name}?">
  <p><strong>This can't be undone.</strong> Deleting removes from this app:</p>
  {#if summary}
    <ul class="lose">
      <li>{count(summary.tickets, 'ticket')}, {count(summary.jobs, 'job')}, {count(summary.schedules, 'schedule')} and {count(summary.conversations, 'Manager conversation')}</li>
      {#if summary.workingRuns}
        <li class="bad">{count(summary.workingRuns, 'run is', 'runs are')} working right now; {summary.workingRuns === 1 ? 'it is' : 'they are'} stopped first</li>
      {:else}
        <li>No run is working right now</li>
      {/if}
      <li>The server copy: the clone and every ticket's checkout. <strong>Work that was never pushed is lost.</strong></li>
    </ul>
  {:else if loadError}
    <p class="bad small">Could not count what the project holds: {loadError}</p>
  {:else}
    <p class="muted small">Counting what the project holds…</p>
  {/if}
  <p class="muted">GitHub is not touched: the repository <strong>{project.repo}</strong>, its issues, pull requests and branches stay as they are.</p>
  <label class="field">
    <span>Type <strong class="name">{project.name}</strong> to confirm</span>
    <input type="text" bind:value={typed} autocomplete="off" autocapitalize="off" autocorrect="off" spellcheck="false" disabled={deleting} />
  </label>
  {#if failed}<p class="bad small" role="alert">Not deleted: {failed}</p>{/if}
  {#snippet footer()}
    <button class="btn grow" type="button" disabled={deleting} onclick={() => (open = false)}>Cancel</button>
    <button class="btn danger solid grow" type="button" disabled={deleting || !matches} onclick={remove}>{deleting ? 'Deleting…' : 'Delete project'}</button>
  {/snippet}
</Sheet>

<style>
  p {
    margin: 0;
  }
  .lose {
    margin: 0;
    padding-left: 20px;
    display: grid;
    gap: 6px;
  }
  .bad {
    color: var(--bad);
  }
  .name {
    user-select: all;
  }
</style>
