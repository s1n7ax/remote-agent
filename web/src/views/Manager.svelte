<script lang="ts">
  import { onMount } from 'svelte';
  import ModelPicker from '../components/ModelPicker.svelte';
  import Conversation from '../components/Conversation.svelte';
  import DeleteConversationsSheet from '../components/DeleteConversationsSheet.svelte';
  import Icon from '../components/Icon.svelte';
  import { api, subscribe } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import { DESKTOP_QUERY, sendsOnKey } from '../lib/enterToSend';
  import { errorText, relative } from '../lib/format';
  import { dayGroups } from '../lib/manager';
  import { newConversations, newKey, newPlace, placeOf } from '../lib/outbox';
  import { outbox } from '../lib/outbox.svelte';
  import { href, router } from '../lib/router.svelte';
  import type { AgentKind, Conversation as Conv, ManagerView, Project } from '../lib/types';

  let { project, conversationId, conversationKey }: { project: Project; conversationId?: number; conversationKey?: string } = $props();

  const inConversation = $derived(conversationId !== undefined || conversationKey !== undefined);

  let view = $state<ManagerView | null>(null);
  let error = $state<string | null>(null);
  let text = $state('');
  let pick = $state<{ agent: AgentKind; model: string; effort: string }>({ agent: 'claude', model: '', effort: '' });
  let hours = $state(24);
  // What the delete confirmation would remove: one row's conversation, or
  // every listed one for "Delete all".
  let toDelete = $state<{ conversations: Conv[]; all: boolean }>({ conversations: [], all: false });
  let confirming = $state(false);

  function confirmDelete(conversations: Conv[], all: boolean) {
    toDelete = { conversations, all };
    confirming = true;
  }

  $effect(() => {
    pick = { agent: project.agent, model: project.model, effort: project.effort };
  });

  // Reloads can overlap (each new message starts one); only the newest one's
  // answer is shown.
  let loads = 0;
  async function load() {
    const n = ++loads;
    try {
      const v = await api.manager(project.id);
      if (n !== loads) return;
      v.conversations ??= [];
      view = v;
      hours = v.checks.hours;
      error = null;
    } catch (e) {
      if (n === loads) error = errorText(e);
    }
  }

  // Reload whenever the list is shown: on a project switch, and on coming
  // back from a conversation (it may have finished answering or been deleted).
  let loadedFor = 0;
  $effect(() => {
    const pid = project.id;
    if (inConversation) return;
    if (pid !== loadedFor) {
      view = null;
      loadedFor = pid;
    }
    load();
  });

  // The list reloads when a conversation changes, or when a listed one gets
  // a new message (its time and place move).
  onMount(() =>
    subscribe((ev) => {
      if (ev.projectId !== project.id || inConversation) return;
      if (ev.type === 'conversation') load();
      else if (ev.type === 'run_event' && (ev.data.kind === 'user' || ev.data.kind === 'text') && view?.conversations.some((c) => c.id === ev.ticketId)) load();
    }),
  );

  // Ticks once a minute so "just now" and the Today/Yesterday split move on
  // while the list stays open, past midnight too.
  let nowMs = $state(Date.now());
  onMount(() => {
    const t = setInterval(() => (nowMs = Date.now()), 60_000);
    return () => clearInterval(t);
  });
  const groups = $derived(view ? dayGroups(view.conversations, nowMs) : []);
  // Conversations whose first message has not reached the server.
  const unopened = $derived(newConversations(outbox.items, project.id, view?.conversations.map((c) => c.key) ?? []));

  /** Whether the conversation holds a message that was not sent, by its id or by the key it was opened with. */
  function unsent(c: Conv): boolean {
    return outbox.failedAt(placeOf({ kind: 'conversation', id: c.id })) || (!!c.key && outbox.failedAt(newPlace(c.key)));
  }

  /** Opens the conversation at once; the outbox sends its first message. */
  function start(e: SubmitEvent) {
    e.preventDefault();
    const t = text.trim();
    if (!t) return;
    text = '';
    const key = newKey();
    outbox.send(project.id, { kind: 'new', conversationKey: key, ...pick }, t);
    router.go({ name: 'manager', projectId: project.id, conversationKey: key });
  }

  async function setChecks(p: { managerChecks?: boolean; managerCheckHours?: number }) {
    const res = await app.attempt(() => api.updateProject(project.id, p), 'Saved');
    if (res) {
      Object.assign(project, res);
      load();
    }
  }
</script>

{#if inConversation}
  {#key outbox.screen({ name: 'manager', projectId: project.id, conversationId, conversationKey })}<Conversation {project} id={conversationId} {conversationKey} />{/key}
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
          if (!sendsOnKey(e, matchMedia(DESKTOP_QUERY).matches)) return;
          e.preventDefault();
          (e.currentTarget.form as HTMLFormElement).requestSubmit();
        }}></textarea>
      <details>
        <summary class="muted small">{app.agent(pick.agent)?.label ?? pick.agent} · {app.modelLabel(pick.agent, pick.model)} · {pick.effort}</summary>
        <ModelPicker agent={pick.agent} model={pick.model} effort={pick.effort} onchange={(v) => (pick = v)} />
      </details>
      <button class="btn primary" type="submit" disabled={!text.trim()}><Icon name="send" size={18} /> Ask</button>
    </form>

    {#if error}
      <div class="empty"><p>Could not load the Manager: {error}</p></div>
    {:else if !view}
      <p class="muted">Loading…</p>
    {:else}
      <div class="row spread list-head">
        <h2>Conversations</h2>
        {#if view.conversations.length}
          <button class="btn ghost small danger" type="button" onclick={() => confirmDelete([...view!.conversations], true)}>Delete all</button>
        {/if}
      </div>
      {#each unopened as c (c.key)}
        <div class="panel conv">
          <a class="open" href={href({ name: 'manager', projectId: project.id, conversationKey: c.key })}>
            <span class="title"><strong>{c.title}</strong></span>
            {#if c.failed}<span class="unsent small">Message not sent</span>{:else}<span class="muted small">Sending…</span>{/if}
          </a>
        </div>
      {/each}
      {#each groups as g (g.day)}
        <h3 class="day muted small">{g.day}</h3>
        {#each g.conversations as c (c.id)}
          <div class="panel conv">
            <a class="open" href={href({ name: 'manager', projectId: project.id, conversationId: c.id })}>
              <span class="title">
                {#if c.noticeKey}<span class="notice" title="Notice from a board check"><Icon name="bell" size={14} /></span>{/if}
                <strong>{c.title}</strong>
              </span>
              <span class="muted small">
                {#if c.answering}answering…{:else}{relative(c.lastMessageAt ?? c.updatedAt, nowMs)}{/if}
                · {app.modelLabel(c.agent, c.model)}
              </span>
              {#if unsent(c)}<span class="unsent small">Message not sent</span>{/if}
            </a>
            <button class="btn ghost small" type="button" onclick={() => confirmDelete([c], false)} aria-label="Delete “{c.title}”"><Icon name="trash" size={18} /></button>
          </div>
        {/each}
      {:else}
        {#if !unopened.length}<div class="empty"><p>No conversations yet.</p></div>{/if}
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
  <DeleteConversationsSheet bind:open={confirming} projectId={project.id} conversations={toDelete.conversations} all={toDelete.all} ondeleted={load} />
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
  .list-head {
    margin: 18px 0 8px;
  }
  .list-head h2 {
    margin: 0;
  }
  .day {
    margin: 8px 0 -8px;
  }
  .list-head + .day {
    margin-top: 0;
  }
  .conv {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .open {
    display: grid;
    gap: 2px;
    flex: 1;
    min-width: 0;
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
  .unsent {
    color: var(--bad);
    font-weight: 600;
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
