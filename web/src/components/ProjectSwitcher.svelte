<script lang="ts">
  import { api } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import { errorText } from '../lib/format';
  import { tokenOwners } from '../lib/newProject';
  import { href, router } from '../lib/router.svelte';
  import type { AgentKind, GitHubRepoGroup, NewProjectResult, Project } from '../lib/types';
  import Chips from './Chips.svelte';
  import ModelPicker from './ModelPicker.svelte';
  import Segments from './Segments.svelte';
  import Sheet from './Sheet.svelte';
  import WaitingCounts from './WaitingCounts.svelte';

  let { open = $bindable(false), current }: { open?: boolean; current: Project | undefined } = $props();

  // Add project puts an existing repository on the board; New project
  // creates the repository first.
  let adding = $state(false);
  let creating = $state(false);
  let repo = $state('');
  let agent = $state<AgentKind>('claude');
  let model = $state('');
  let effort = $state('');
  let busy = $state(false);
  let filter = $state('');
  let groups = $state<GitHubRepoGroup[] | null>(null);
  const shown = $derived.by(() => {
    const q = filter.trim().toLowerCase();
    return (groups ?? [])
      .map((g) => ({ ...g, repos: g.repos.filter((r) => !q || r.repo.toLowerCase().includes(q)) }))
      .filter((g) => g.repos.length > 0);
  });

  /** The ticket defaults both forms start with: the first agent's first model, at its middle effort. */
  function defaults() {
    const a = app.agents[0];
    agent = a?.kind ?? 'claude';
    model = a?.models[0] ?? '';
    effort = a?.efforts[Math.floor((a?.efforts.length ?? 1) / 2)] ?? '';
  }

  export async function startAdd() {
    defaults();
    repo = '';
    filter = '';
    groups = null;
    creating = false;
    made = null;
    adding = true;
    groups = (await app.attempt(() => api.githubRepos())) ?? [];
  }

  // New project.
  let owners = $state<string[] | null>(null);
  let owner = $state('');
  let name = $state('');
  let visibility = $state<'private' | 'public'>('private');
  let description = $state('');
  let failed = $state('');
  let made = $state<NewProjectResult | null>(null);

  export async function startNew() {
    defaults();
    name = '';
    description = '';
    visibility = 'private';
    failed = '';
    owners = null;
    adding = false;
    made = null;
    creating = true;
    // The tokens as the server has them now: one added or rejected since the app loaded counts.
    const tokens = (await api.githubTokens().catch(() => null)) ?? app.state?.githubTokens;
    owners = tokenOwners(tokens);
    owner = owners.length === 1 ? owners[0] : owners.includes(owner) ? owner : '';
  }

  async function create(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    failed = '';
    try {
      const r = await api.newProject({ owner, name: name.trim(), description: description.trim(), private: visibility === 'private', agent, model, effort });
      made = r;
      creating = false;
      app.notify(`${r.project.repo} created`);
      await app.load();
    } catch (err) {
      failed = errorText(err);
    } finally {
      busy = false;
    }
  }

  function goToBoard() {
    if (!made) return;
    const id = made.project.id;
    made = null;
    open = false;
    router.go({ name: 'board', projectId: id });
  }

  async function add(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    const p = await app.attempt(() => api.createProject({ repo: repo.trim(), agent, model, effort }), 'Project added');
    busy = false;
    if (!p) return;
    await app.load();
    repo = '';
    adding = false;
    open = false;
    router.go({ name: 'board', projectId: p.id });
  }
</script>

<Sheet bind:open title="Projects">
  <ul class="list">
    {#each app.state?.projects ?? [] as p (p.id)}
      <li>
        <a class={{ on: p.id === current?.id }} href={href({ name: 'board', projectId: p.id })} onclick={() => (open = false)}>
          <span class="head"><strong>{p.name}</strong><WaitingCounts counts={app.waiting(p.id)} /></span>
          <span class="muted small">{[p.repo, p.model && app.modelLabel(p.agent, p.model), p.effort].filter(Boolean).join(' · ')}</span>
        </a>
      </li>
    {/each}
  </ul>
  {#if adding}
    <form class="add" onsubmit={add}>
      <label class="field">
        GitHub repository
        <input type="search" bind:value={filter} placeholder="Filter repositories" autocapitalize="off" spellcheck="false" />
      </label>
      <div class="repos" role="radiogroup" aria-label="GitHub repository">
        {#if groups === null}
          <p class="muted small">Loading repositories…</p>
        {:else if groups.length === 0}
          <p class="muted small">No repositories yet. Add a GitHub token in <a href={href({ name: 'settings' })} onclick={() => (open = false)}>Settings</a>.</p>
        {:else if shown.length === 0}
          <p class="muted small">No repository matches “{filter}”.</p>
        {/if}
        {#each shown as g (g.owner)}
          <p class="owner small">{g.owner}</p>
          {#each g.repos as r (r.repo)}
            <label class={['repo', { on: repo === r.repo, added: !!r.projectId }]}>
              <input type="radio" name="repo" value={r.repo} bind:group={repo} disabled={!!r.projectId} />
              <span class="grow">{r.repo.slice(g.owner.length + 1)}</span>
              {#if r.projectId}<span class="muted small">added</span>{/if}
            </label>
          {/each}
        {/each}
      </div>
      <p class="muted small">Defaults for new tickets</p>
      <ModelPicker {agent} {model} {effort} onchange={(v) => ({ agent, model, effort } = v)} />
      <div class="row">
        <button class="btn" type="button" onclick={() => (adding = false)}>Cancel</button>
        <button class="btn primary grow" type="submit" disabled={busy || !repo}>Add project</button>
      </div>
    </form>
  {:else if creating}
    <form class="add" onsubmit={create}>
      {#if owners === null}
        <p class="muted small">Loading GitHub tokens…</p>
      {:else if owners.length === 0}
        <p class="muted small">New project creates the repository with a GitHub token. Add one in <a href={href({ name: 'settings' })} onclick={() => (open = false)}>Settings</a> first.</p>
      {:else}
        <div class="field">
          <span aria-hidden="true">Owner</span>
          <Chips label="Owner" options={owners.map((o) => ({ value: o, label: o }))} value={owner || undefined} onchange={(o) => (owner = o)} disabled={busy} />
        </div>
        <label class="field">
          Repository name
          <input bind:value={name} required placeholder="my-project" autocapitalize="off" autocomplete="off" spellcheck="false" disabled={busy} />
        </label>
        <div class="field">
          <span aria-hidden="true">Visibility</span>
          <Segments label="Visibility" options={[{ value: 'private', label: 'Private' }, { value: 'public', label: 'Public' }]} value={visibility} onchange={(v) => (visibility = v)} disabled={busy} />
        </div>
        <label class="field">
          Description (optional)
          <input bind:value={description} placeholder="What it is for" disabled={busy} />
        </label>
        <p class="muted small">Defaults for new tickets</p>
        <ModelPicker {agent} {model} {effort} disabled={busy} onchange={(v) => ({ agent, model, effort } = v)} />
        <p class="muted small">GitHub creates the repository with a README, so tickets have a branch to start from.</p>
      {/if}
      {#if failed}<p class="bad small" role="alert">{failed}</p>{/if}
      <div class="row">
        <button class="btn" type="button" onclick={() => (creating = false)} disabled={busy}>Cancel</button>
        {#if owners?.length}
          <button class="btn primary grow" type="submit" disabled={busy || !owner || !name.trim()}>{busy ? 'Creating…' : 'Create repository'}</button>
        {/if}
      </div>
    </form>
  {:else if made}
    <section class="add" aria-label="New project">
      <p class="done"><strong>{made.project.repo}</strong> is on the board.</p>
      {#if made.todo?.length}
        <p class="muted small">Left to set up on GitHub</p>
        <ol class="todo">
          {#each made.todo as step (step.title)}
            <li>
              <strong>{step.title}</strong>
              <span class="muted small">{step.detail}</span>
              <a class="small" href={step.url} target="_blank" rel="noopener noreferrer">Open on GitHub</a>
            </li>
          {/each}
        </ol>
      {/if}
      <button class="btn primary" type="button" onclick={goToBoard}>Go to board</button>
    </section>
  {:else}
    <div class="row">
      <button class="btn grow" type="button" onclick={startAdd}>Add project</button>
      <button class="btn grow" type="button" onclick={startNew}>New project</button>
    </div>
  {/if}
</Sheet>

<style>
  .list {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 6px;
  }
  .list a {
    display: grid;
    gap: 2px;
    padding: 12px 14px;
    border-radius: var(--r-m);
    border: 1px solid var(--line);
    color: var(--ink);
    text-decoration: none;
  }
  .head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 6px 10px;
  }
  .list a.on {
    border-color: var(--primary);
    box-shadow: inset 0 0 0 1px var(--primary);
  }
  .repos {
    max-height: 40vh;
    overflow-y: auto;
    display: grid;
    gap: 2px;
  }
  .owner {
    margin: 8px 0 2px;
    font-weight: 600;
    color: var(--muted, inherit);
  }
  .repo {
    display: flex;
    align-items: center;
    gap: 10px;
    min-height: 44px;
    padding: 0 10px;
    border-radius: var(--r-m);
    border: 1px solid var(--line);
    cursor: pointer;
  }
  .repo.on {
    border-color: var(--primary);
    box-shadow: inset 0 0 0 1px var(--primary);
  }
  .repo.added {
    cursor: default;
    opacity: 0.6;
  }
  .repo input {
    accent-color: var(--primary);
  }
  .add {
    display: grid;
    gap: 12px;
    padding-top: 4px;
    border-top: 1px solid var(--line);
  }
  .field {
    display: grid;
    gap: 6px;
    font-size: 0.86rem;
    color: var(--ink-2);
    font-weight: 500;
  }
  .bad {
    color: var(--bad);
    overflow-wrap: anywhere;
  }
  .done {
    margin: 8px 0 0;
  }
  .todo {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 12px;
  }
  .todo li {
    display: grid;
    gap: 2px;
  }
  .todo a {
    justify-self: start;
    min-height: 32px;
    display: inline-flex;
    align-items: center;
  }
</style>
