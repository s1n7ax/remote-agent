<script lang="ts">
  import { api } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import { href, router } from '../lib/router.svelte';
  import type { AgentKind, GitHubRepoGroup, Project } from '../lib/types';
  import AgentPickers from './AgentPickers.svelte';
  import Sheet from './Sheet.svelte';
  import WaitingCounts from './WaitingCounts.svelte';

  let { open = $bindable(false), current }: { open?: boolean; current: Project | undefined } = $props();

  let adding = $state(false);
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

  async function startAdd() {
    const a = app.agents[0];
    agent = a?.kind ?? 'claude';
    model = a?.models[0]?.id ?? '';
    effort = a?.efforts[Math.floor((a?.efforts.length ?? 1) / 2)] ?? '';
    repo = '';
    filter = '';
    groups = null;
    adding = true;
    groups = (await app.attempt(() => api.githubRepos())) ?? [];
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
      <AgentPickers {agent} {model} {effort} onchange={(v) => ({ agent, model, effort } = v)} />
      <div class="row">
        <button class="btn" type="button" onclick={() => (adding = false)}>Cancel</button>
        <button class="btn primary grow" type="submit" disabled={busy || !repo}>Add project</button>
      </div>
    </form>
  {:else}
    <button class="btn" type="button" onclick={startAdd}>Add project</button>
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
</style>
