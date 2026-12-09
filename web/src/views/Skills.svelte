<script lang="ts">
  import { onMount } from 'svelte';
  import Icon from '../components/Icon.svelte';
  import { api } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import { errorText, relative } from '../lib/format';
  import { href } from '../lib/router.svelte';
  import type { BenchmarkResult, SkillSummary, SkillsStatus } from '../lib/types';

  let { skill, file }: { skill?: string; file?: string } = $props();

  let skills = $state<SkillSummary[] | null>(null);
  let status = $state<SkillsStatus>({});
  let error = $state<string | null>(null);
  let bench = $state<BenchmarkResult[]>([]);
  let poll: ReturnType<typeof setTimeout> | undefined;
  let benching = $state(false);

  let content = $state('');
  let loadingFile = $state(false);

  // A skill is routed by its name; AGENTS.md, Subagents and Commands by
  // ~<kind>, which no skill name can be.
  const key = (s: SkillSummary) => (s.kind === 'skill' ? s.name : `~${s.kind}`);
  const current = $derived(skills?.find((s) => key(s) === skill));
  const path = $derived(file ?? (current?.files.includes('SKILL.md') ? 'SKILL.md' : current?.files[0]));
  const parts = $derived(skills?.filter((s) => s.kind !== 'skill') ?? []);
  const skillList = $derived(skills?.filter((s) => s.kind === 'skill') ?? []);

  // Everything here is read-only: it comes from the Agent config repo
  // (changed through PRs on it) or is the built-in skills of this app version.
  async function load() {
    try {
      [skills, status] = await Promise.all([api.skills().then((l) => l ?? []), api.skillsStatus()]);
      error = null;
    } catch (e) {
      error = errorText(e);
    }
  }

  $effect(() => {
    load();
  });

  $effect(() => {
    if (!current || !path) return;
    const { name, kind } = current;
    const p = path;
    loadingFile = true;
    api
      .skillFile(name, p, kind)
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
      <p class="muted small">Read-only. Change them through a ticket or PR on {status.repo}; every run that starts after a merge gets it.</p>
    {:else if status.repo}
      <p class="small">The Agent config repo is <strong>{status.repo}</strong>, but no working commit was fetched yet, so runs use the built-in skills.</p>
    {:else}
      <p class="small">The built-in skills of this app version.</p>
      <p class="muted small">Read-only. To change them through PRs, set an Agent config repo in <a href={href({ name: 'settings' })}>Settings</a>.</p>
    {/if}
    {#if status.warning}
      <p class="warning small" role="alert">{status.warning}</p>
    {/if}
  </section>
{/snippet}

<div class="page">
  {#if error}
    <div class="empty"><p>Could not load skills: {error}</p></div>
  {:else if !skills}
    <p class="muted">Loading…</p>
  {:else if skill && current}
    <a class="back" href={href({ name: 'skills' })}><Icon name="back" size={18} /> Skills</a>
    <h1>{current.name}</h1>
    {#if current.files.length}
      <nav class="files" aria-label="Files">
        {#each current.files as f (f)}
          <a class={['mono', { on: f === path }]} href={href({ name: 'skills', skill: key(current), file: f })}>{f}</a>
        {/each}
      </nav>
      <pre class="viewer mono" aria-label="Contents of {path}" aria-busy={loadingFile}>{content}</pre>
    {:else}
      <p class="muted">None in this version.</p>
    {/if}
  {:else if skill}
    <div class="empty"><p>No skill named “{skill}”.</p><a class="btn" href={href({ name: 'skills' })}>All skills</a></div>
  {:else}
    <div class="row spread">
      <h1>Skills</h1>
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
            <a href={href({ name: 'skills', skill: key(s) })} class="grow">
              <strong>{s.name}</strong>
              <span class="muted small">{s.description}</span>
            </a>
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
          <a href={href({ name: 'skills', skill: s.name })} class="grow">
            <strong>{s.name}</strong>
            <span class="muted small">{s.description}</span>
          </a>
          {#if s.hasEvals}<span class="badge">evals</span>{/if}
        </li>
      {:else}
        <li class="muted">No skills in this version.</li>
      {/each}
    </ul>
  {/if}
</div>


<style>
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
