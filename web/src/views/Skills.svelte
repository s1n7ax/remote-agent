<script lang="ts">
  import { onMount } from 'svelte';
  import Icon from '../components/Icon.svelte';
  import { api } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import { errorText, relative } from '../lib/format';
  import { href } from '../lib/router.svelte';
  import type { BenchmarkResult, SkillImport, SkillOrigin, SkillSummary, SkillsStatus } from '../lib/types';

  let { skill, file }: { skill?: string; file?: string } = $props();

  let skills = $state<SkillSummary[] | null>(null);
  let status = $state<SkillsStatus>({});
  let error = $state<string | null>(null);
  let bench = $state<BenchmarkResult[]>([]);
  let poll: ReturnType<typeof setTimeout> | undefined;
  let benching = $state(false);

  let content = $state('');
  let loadingFile = $state(false);

  let imports = $state<SkillImport[]>([]);
  let importUrl = $state('');
  let adding = $state(false);
  let busy = $state<string | null>(null);

  // A skill is routed by its name; AGENTS.md, Subagents and Commands by
  // ~<kind>, and an imported skill by @<import id>:<name>, which no skill
  // name can be.
  const key = (s: SkillSummary) => (s.kind === 'skill' ? s.name : s.kind === 'imported' ? `@${s.import}:${s.name}` : `~${s.kind}`);
  const current = $derived(skills?.find((s) => key(s) === skill));
  const path = $derived(file ?? (current?.files.includes('SKILL.md') ? 'SKILL.md' : current?.files[0]));
  const parts = $derived(skills?.filter((s) => s.kind !== 'skill' && s.kind !== 'imported') ?? []);
  const skillList = $derived(skills?.filter((s) => s.kind === 'skill') ?? []);
  const importedOf = (id: string) => skills?.filter((s) => s.kind === 'imported' && s.import === id) ?? [];
  const short = (c: string) => c.slice(0, 7);

  // Where an entry comes from: its own origin, or that of its files when
  // they all agree; mixed when agents/ or commands/ has files of both.
  const originOf = (s: SkillSummary): SkillOrigin | 'mixed' | undefined => {
    if (s.origin) return s.origin;
    const all = new Set(Object.values(s.origins ?? {}));
    return all.size > 1 ? 'mixed' : [...all][0];
  };
  const originText = { repo: 'your repo', builtin: 'built-in', mixed: 'your repo + built-in' } as const;

  // The agent config is read-only here: it comes from the Agent config repo
  // (changed through PRs on it) or is the built-in skills of this app
  // version. Only the list of imported skills is edited on this tab.
  async function load() {
    try {
      [skills, status, imports] = await Promise.all([
        api.skills().then((l) => l ?? []),
        api.skillsStatus(),
        api.skillImports().then((l) => l ?? []),
      ]);
      error = null;
    } catch (e) {
      error = errorText(e);
    }
  }

  $effect(() => {
    load();
  });

  // Opening the tab looks for newer commits of the imports.
  onMount(() => {
    api
      .checkSkillImports()
      .then((l) => (imports = l ?? []))
      .catch(() => {});
  });

  async function addImport(ev: SubmitEvent) {
    ev.preventDefault();
    const url = importUrl.trim();
    if (!url) return;
    adding = true;
    const res = await app.attempt(() => api.addSkillImport(url), 'Imported. Runs that start from now on get it.');
    adding = false;
    if (res) {
      importUrl = '';
      await load();
    }
  }

  async function updateImport(imp: SkillImport) {
    busy = imp.id;
    const res = await app.attempt(() => api.updateSkillImport(imp.id), `Updated to ${short(imp.latest ?? '')}. Runs that start from now on get it.`);
    busy = null;
    if (res) await load();
  }

  async function removeImport(imp: SkillImport) {
    if (!confirm(`Remove the import ${imp.url}? Runs that start from now on won't get its skills.`)) return;
    busy = imp.id;
    const res = await app.attempt(() => api.removeSkillImport(imp.id), 'Import removed.');
    busy = null;
    if (res) await load();
  }

  $effect(() => {
    if (!current || !path) return;
    const { name, kind } = current;
    const id = current.import ?? '';
    const p = path;
    loadingFile = true;
    api
      .skillFile(name, p, kind, id)
      .then((f) => (content = f.content))
      .catch((e) => app.notify(errorText(e), 'error'))
      .finally(() => (loadingFile = false));
  });

  const running = $derived(bench.some((r) => r.status === 'running'));

  async function loadBench() {
    clearTimeout(poll);
    try {
      bench = (await api.benchmarkResults()) ?? [];
    } catch {
      // results are optional on this page
    }
    if (bench.some((r) => r.status === 'running')) poll = setTimeout(loadBench, 5000);
  }

  onMount(() => {
    loadBench();
    return () => clearTimeout(poll);
  });

  async function runBench() {
    benching = true;
    const res = await app.attempt(() => api.benchmark());
    benching = false;
    if (res) {
      app.notify(`Benchmark started: ${res.started.join(', ')}`);
      loadBench();
    }
  }

  const pct = (n: number) => `${Math.round(n * 100)}%`;
  const signed = (n: number) => `${n > 0 ? '+' : n < 0 ? '−' : '±'}${Math.abs(Math.round(n * 100))}`;
</script>

{#snippet source()}
  <section class="panel source" aria-label="Where the skills come from">
    {#if status.repo && status.commit}
      <p class="small">
        From the Agent config repo <a href="https://github.com/{status.repo}" target="_blank" rel="noreferrer"><strong>{status.repo}</strong></a> at
        <a class="mono" href="https://github.com/{status.repo}/commit/{status.commit}" target="_blank" rel="noreferrer">{status.commit.slice(0, 7)}</a>,
        fetched <time datetime={status.fetchedAt} title={status.fetchedAt}>{relative(status.fetchedAt)}</time>.
      </p>
      <p class="muted small">
        Read-only. Change them through a ticket or PR on {status.repo}; every run that starts after a merge gets it. The built-in skills fill in whatever the repo
        doesn’t have.
      </p>
    {:else if status.repo}
      <p class="small">The Agent config repo is <strong>{status.repo}</strong>, but no commit of it was fetched yet, so runs use the built-in skills.</p>
    {:else}
      <p class="small">The built-in skills of this app version.</p>
      <p class="muted small">Read-only. To change them through PRs, set an Agent config repo on the <a href={href({ name: 'settings', tab: 'runs' })}>Runs</a> tab.</p>
    {/if}
    {#if status.warning}
      <p class="warning small" role="alert">{status.warning}</p>
    {/if}
  </section>
{/snippet}

{#snippet originBadge(s: SkillSummary)}
  {@const from = originOf(s)}
  {#if from}<span class={['badge', { primary: from !== 'builtin' }]}>{originText[from]}</span>{/if}
{/snippet}

<div class="skills">
  {#if error}
    <div class="empty"><p>Could not load skills: {error}</p></div>
  {:else if !skills}
    <p class="muted">Loading…</p>
  {:else if skill && current}
    <a class="back" href={href({ name: 'settings', tab: 'skills' })}><Icon name="back" size={18} /> Skills</a>
    <h2>{current.name}</h2>
    {#if current.kind === 'imported'}
      <p class="muted small source-line">
        Imported from <span class="mono">{current.source}</span> at <span class="mono">{short(current.commit ?? '')}</span>. Read-only.
      </p>
    {:else if current.origin}
      <p class="muted small source-line">{current.origin === 'repo' ? `From your Agent config repo ${status.repo ?? ''}.` : 'Built-in skill of this app version.'}</p>
    {/if}
    {#if current.files.length}
      <nav class="files" aria-label="Files">
        {#each current.files as f (f)}
          {@const from = current.origins?.[f]}
          <a class={['mono', { on: f === path }]} href={href({ name: 'settings', tab: 'skills', skill: key(current), file: f })}
            >{f}{#if from}<span class="origin">{originText[from]}</span>{/if}</a
          >
        {/each}
      </nav>
      <pre class="viewer mono" aria-label="Contents of {path}" aria-busy={loadingFile}>{content}</pre>
    {:else}
      <p class="muted">None in this version.</p>
    {/if}
  {:else if skill}
    <div class="empty"><p>No skill named “{skill}”.</p><a class="btn" href={href({ name: 'settings', tab: 'skills' })}>All skills</a></div>
  {:else}
    <div class="row spread">
      <h2>Skills</h2>
      <button class="btn small" type="button" disabled={benching || running} onclick={runBench}>{running ? 'Benchmark running…' : 'Run benchmark'}</button>
    </div>
    {@render source()}
    {#if bench.length}
      <section class="panel">
        <h2>With vs. without skill</h2>
        <table>
          <thead><tr><th>Skill</th><th>With</th><th>Without</th><th>Δ</th></tr></thead>
          <tbody>
            {#each bench as r (r.skill)}
              <tr>
                <td>
                  {r.skill}
                  {#if r.status === 'running'}<span class="badge pending">running</span>{:else if r.status === 'failed'}<span class="badge bad" title={r.error}>failed</span>{:else if r.verdict}<span class="muted small">{r.verdict}</span>{/if}
                </td>
                {#if r.status === 'done'}
                  <td>{pct(r.with)}</td>
                  <td>{pct(r.without)}</td>
                  <td class={{ up: r.delta > 0.005, down: r.delta < -0.005 }}>{signed(r.delta)}</td>
                {:else}
                  <td class="muted" colspan="3">{r.status === 'failed' ? (r.error ?? 'failed') : '…'}</td>
                {/if}
              </tr>
            {/each}
          </tbody>
        </table>
        <p class="muted small">Pass rate of each skill’s evals with the skill loaded and with it removed. Δ in percentage points.</p>
      </section>
    {/if}
    <ul class="list" aria-label="Personal instructions, subagents and commands">
      {#each parts as s (s.kind)}
        <li>
          {#if s.files.length}
            <a href={href({ name: 'settings', tab: 'skills', skill: key(s) })} class="grow">
              <strong>{s.name}</strong>
              <span class="muted small">{s.description}</span>
            </a>
            {@render originBadge(s)}
          {:else}
            <div class="grow none">
              <strong>{s.name}</strong>
              <span class="muted small">None in this version</span>
            </div>
          {/if}
        </li>
      {/each}
    </ul>
    <ul class="list" aria-label="Skills">
      {#each skillList as s (s.name)}
        <li>
          <a href={href({ name: 'settings', tab: 'skills', skill: s.name })} class="grow">
            <strong>{s.name}</strong>
            <span class="muted small">{s.description}</span>
          </a>
          {#if s.hasEvals}<span class="badge">evals</span>{/if}
          {@render originBadge(s)}
        </li>
      {:else}
        <li class="muted">No skills in this version.</li>
      {/each}
    </ul>
    <section class="panel imports" aria-label="Imported skills">
      <h2>Imported skills</h2>
      <p class="muted small">
        Skills from other git repositories, for every run of every project. Each stays at the commit it was added at until you press Update.
      </p>
      <form class="add" onsubmit={addImport}>
        <input
          type="url"
          bind:value={importUrl}
          placeholder="https://github.com/anthropics/skills/tree/main/skills/frontend-design"
          aria-label="Git URL of a skill or a folder of skills"
          disabled={adding}
          required
        />
        <button class="btn small" type="submit" disabled={adding || !importUrl.trim()}>{adding ? 'Adding…' : 'Add'}</button>
      </form>
      <p class="muted small">
        Paste a GitHub folder, SKILL.md or repository URL. Other hosts: <span class="mono">https://host/repo.git#branch:folder</span>.
      </p>
      {#each imports as imp (imp.id)}
        <article class="import" aria-label="Import {imp.url}">
          <div class="row spread">
            <a class="mono small url" href={imp.cloneUrl.replace(/\.git$/, '')} target="_blank" rel="noreferrer">{imp.url}</a>
            <button class="btn small ghost" type="button" disabled={busy === imp.id} onclick={() => removeImport(imp)}>Remove</button>
          </div>
          <p class="muted small">
            Commit <span class="mono">{short(imp.commit)}</span> of {imp.branch}{#if imp.checkedAt}, checked <time datetime={imp.checkedAt} title={imp.checkedAt}>{relative(imp.checkedAt)}</time>{/if}.
          </p>
          {#if imp.latest && imp.latest !== imp.commit}
            <p class="newer small">
              A newer commit is available on {imp.branch}:
              {#if imp.compareUrl}
                <a href={imp.compareUrl} target="_blank" rel="noreferrer">see the changes on GitHub</a>
              {:else}
                <span class="mono">{short(imp.commit)}</span> → <span class="mono">{short(imp.latest)}</span>
              {/if}
              <button class="btn small" type="button" disabled={busy === imp.id} onclick={() => updateImport(imp)}>{busy === imp.id ? 'Updating…' : 'Update'}</button>
            </p>
          {/if}
          {#if imp.warning}<p class="warning small" role="alert">{imp.warning}</p>{/if}
          {#each imp.notes ?? [] as note (note)}<p class="warning small" role="alert">{note}</p>{/each}
          <ul class="list" aria-label="Skills of {imp.url}">
            {#each importedOf(imp.id) as s (s.name)}
              <li>
                <a href={href({ name: 'settings', tab: 'skills', skill: key(s) })} class="grow">
                  <strong>{s.name}</strong>
                  <span class="muted small">{s.description}</span>
                </a>
              </li>
            {/each}
          </ul>
        </article>
      {:else}
        <p class="muted small">No imported skills.</p>
      {/each}
    </section>
  {/if}
</div>

<style>
  .skills {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 16px;
  }
  .back {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    color: var(--ink-2);
    text-decoration: none;
    font-size: 0.88rem;
  }
  .files {
    display: flex;
    gap: 6px;
    overflow-x: auto;
    scrollbar-width: none;
  }
  .files a {
    flex: none;
    padding: 6px 10px;
    border-radius: var(--r-s);
    border: 1px solid var(--line);
    background: var(--surface);
    color: var(--ink-2);
    text-decoration: none;
  }
  .files a.on {
    border-color: var(--ink);
    color: var(--ink);
  }
  .files .origin {
    margin-left: 6px;
    font-family: var(--font);
    font-size: 0.75rem;
    color: var(--muted);
  }
  .viewer {
    margin: 0;
    min-height: 52dvh;
    padding: 12px;
    font-size: 14px;
    line-height: 1.5;
    tab-size: 2;
    background: var(--surface);
    border: 1px solid var(--line);
    border-radius: var(--r-m);
    /* Skills are prose; wrap so nothing runs off a phone screen. */
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .source {
    display: grid;
    gap: 6px;
  }
  .source p {
    margin: 0;
  }
  .source-line {
    margin: 0;
    overflow-wrap: anywhere;
  }
  .imports {
    display: grid;
    gap: 8px;
  }
  .imports h2,
  .imports p {
    margin: 0;
  }
  .add {
    display: flex;
    gap: 8px;
  }
  .add input {
    flex: 1;
    min-width: 0;
  }
  .import {
    display: grid;
    gap: 6px;
    padding-top: 10px;
    border-top: 1px solid var(--line);
  }
  .import .url {
    overflow-wrap: anywhere;
    color: var(--ink);
  }
  .newer {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }
  .warning {
    padding: 8px 10px;
    border-radius: var(--r-s);
    background: var(--bad-soft);
    color: var(--bad);
    overflow-wrap: anywhere;
  }
  table {
    width: 100%;
    border-collapse: collapse;
    font-size: 0.9rem;
  }
  th,
  td {
    text-align: right;
    padding: 8px 4px;
    border-bottom: 1px solid var(--line);
  }
  th:first-child,
  td:first-child {
    text-align: left;
  }
  th {
    font-weight: 500;
    color: var(--muted);
    font-size: 0.8rem;
  }
  td.up {
    color: var(--ok);
    font-weight: 600;
  }
  td.down {
    color: var(--bad);
    font-weight: 600;
  }
  .list {
    list-style: none;
    margin: 0;
    padding: 0;
    background: var(--surface);
    border: 1px solid var(--line);
    border-radius: var(--r-l);
  }
  .list li {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 14px;
    border-bottom: 1px solid var(--line);
  }
  .list li:last-child {
    border-bottom: 0;
  }
  .list a,
  .list .none {
    display: grid;
    gap: 2px;
    padding: 6px 0;
    color: var(--ink);
    text-decoration: none;
  }
</style>
