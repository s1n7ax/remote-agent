<script lang="ts">
  import { onMount } from 'svelte';
  import AgentPickers from '../components/AgentPickers.svelte';
  import Conversation from '../components/Conversation.svelte';
  import Icon from '../components/Icon.svelte';
  import { api, subscribe } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import { errorText, relative } from '../lib/format';
  import { href, router } from '../lib/router.svelte';
  import type { AgentKind, ManagerView, Project } from '../lib/types';

  let { project, conversationId }: { project: Project; conversationId?: number } = $props();

  let view = $state<ManagerView | null>(null);
  let error = $state<string | null>(null);
  let text = $state('');
  let sending = $state(false);
  let pick = $state<{ agent: AgentKind; model: string; effort: string }>({ agent: 'claude', model: '', effort: '' });
  let hours = $state(24);

  $effect(() => {
    pick = { agent: project.agent, model: project.model, effort: project.effort };
  });

  async function load() {
    try {
      const v = await api.manager(project.id);
      v.conversations ??= [];
      view = v;
      hours = v.checks.hours;
      error = null;
    } catch (e) {
      error = errorText(e);
    }
  }

  // Reload whenever the list is shown: on a project switch, and on coming
  // back from a conversation (it may have finished answering or been deleted).
  let loadedFor = 0;
  $effect(() => {
    const pid = project.id;
    if (conversationId) return;
    if (pid !== loadedFor) {
      view = null;
      loadedFor = pid;
    }
    load();
  });

  onMount(() =>
    subscribe((ev) => {
      if (ev.type === 'conversation' && ev.projectId === project.id && !conversationId) load();
    }),
  );

  async function start(e: SubmitEvent) {
    e.preventDefault();
    const t = text.trim();
    if (!t) return;
    sending = true;
    const c = await app.attempt(() => api.startConversation(project.id, { text: t, ...pick }));
    sending = false;
    if (!c) return;
    text = '';
    router.go({ name: 'manager', projectId: project.id, conversationId: c.id });
  }

  async function setChecks(p: { managerChecks?: boolean; managerCheckHours?: number }) {
    const res = await app.attempt(() => api.updateProject(project.id, p), 'Saved');
    if (res) {
      Object.assign(project, res);
      load();
    }
  }
</script>

{#if conversationId}
  {#key conversationId}<Conversation {project} id={conversationId} />{/key}
{:else}
  <div class="page">
    <div class="row spread">
      <h1>Manager</h1>
    </div>
    <p class="muted small">Ask about this project's board, its tickets, or the environment its agents work in. The Manager looks and answers; it never changes anything.</p>

    <form class="panel ask" onsubmit={start}>
      <textarea
        bind:value={text}
        rows="3"
        placeholder="What's on the board? Why did #12 fail? Can we build this locally?"
        aria-label="Ask the Manager"
        onkeydown={(e) => {
          if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) (e.currentTarget.form as HTMLFormElement).requestSubmit();
        }}></textarea>
      <details>
        <summary class="muted small">{app.agent(pick.agent)?.label ?? pick.agent} · {app.modelLabel(pick.agent, pick.model)} · {pick.effort}</summary>
        <AgentPickers agent={pick.agent} model={pick.model} effort={pick.effort} onchange={(v) => (pick = v)} />
      </details>
      <button class="btn primary" type="submit" disabled={sending || !text.trim()}><Icon name="send" size={18} /> Ask</button>
    </form>

    {#if error}
      <div class="empty"><p>Could not load the Manager: {error}</p></div>
    {:else if !view}
      <p class="muted">Loading…</p>
    {:else}
      <h2>Conversations</h2>
      {#each view.conversations as c (c.id)}
        <a class="panel conv" href={href({ name: 'manager', projectId: project.id, conversationId: c.id })}>
          <span class="title">
            {#if c.noticeKey}<span class="notice" title="Notice from a board check"><Icon name="bell" size={14} /></span>{/if}
            <strong>{c.title}</strong>
          </span>
          <span class="muted small">
            {#if c.answering}answering…{:else}{relative(c.updatedAt)}{/if}
            · {app.modelLabel(c.agent, c.model)}
          </span>
        </a>
      {:else}
        <div class="empty"><p>No conversations yet.</p></div>
      {/each}

      <h2>Board checks</h2>
      <div class="panel checks">
        <label class="row">
          <input type="checkbox" checked={view.checks.on} onchange={(e) => setChecks({ managerChecks: e.currentTarget.checked })} />
          Check the board on its own and notify me when something looks wrong
        </label>
        <label class="row">
          Every
          <input type="number" min="1" max="744" bind:value={hours} disabled={!view.checks.on} aria-label="Hours between checks" />
          hours
          <button class="btn small" type="button" disabled={!view.checks.on || hours === view.checks.hours || hours < 1} onclick={() => setChecks({ managerCheckHours: hours })}>Save</button>
        </label>
        <p class="muted small">
          {#if view.checks.on && view.checks.nextAt}Next check {relative(view.checks.nextAt)}. A check is skipped when nothing on the board changed.{:else}Checks are off.{/if}
        </p>
      </div>
    {/if}
  </div>
{/if}

<style>
  .ask {
    display: grid;
    gap: 8px;
  }
  .ask textarea {
    width: 100%;
    resize: vertical;
  }
  .ask .btn {
    justify-self: end;
    gap: 6px;
  }
  summary {
    cursor: pointer;
  }
  h2 {
    font-size: 1rem;
    margin: 18px 0 8px;
  }
  .conv {
    display: grid;
    gap: 2px;
    text-decoration: none;
    color: inherit;
  }
  .title {
    display: flex;
    gap: 6px;
    align-items: center;
    min-width: 0;
  }
  .title strong {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .notice {
    color: var(--lamp-needs_input);
    display: inline-flex;
  }
  .checks {
    display: grid;
    gap: 8px;
  }
  .checks input[type='number'] {
    width: 5em;
  }
</style>
