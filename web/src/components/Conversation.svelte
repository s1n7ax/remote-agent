<script lang="ts">
  import { onMount, tick, untrack } from 'svelte';
  import { api, subscribe } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import { DESKTOP_QUERY, sendsOnKey } from '../lib/enterToSend';
  import { clock, errorText } from '../lib/format';
  import { chatItems, type ChatItem } from '../lib/manager';
  import { linkTickets } from '../lib/markdown';
  import { managerPanel, type Shown } from '../lib/managerPanel.svelte';
  import { editText, placeOf, type Choice, type Target } from '../lib/outbox';
  import { outbox } from '../lib/outbox.svelte';
  import type { Conversation, Project, RunEvent, TicketDraft } from '../lib/types';
  import ModelPicker from './ModelPicker.svelte';
  import DeleteConversationsSheet from './DeleteConversationsSheet.svelte';
  import DraftCard from './DraftCard.svelte';
  import Icon from './Icon.svelte';
  import Markdown from './Markdown.svelte';
  import OpenTicket, { type OnScreen } from './OpenTicket.svelte';
  import UnsentMessage from './UnsentMessage.svelte';

  // Opened by its id, or by its key while the server has not created it yet;
  // the id then joins the key without this conversation being remounted.
  let { project, conversationId, conversationKey, ticket }: { project: Project; ticket: OnScreen | null } & Shown = $props();
  const id = $derived(conversationId ?? (conversationKey === undefined ? undefined : outbox.created[conversationKey]));

  let msgs = $state<HTMLElement>();
  let conv = $state<Conversation | null>(null);
  let events = $state<RunEvent[]>([]);
  let drafts = $state<TicketDraft[]>([]);
  let error = $state<string | null>(null);
  let stick = true;
  let deleting = $state(false);
  let box = $state<HTMLTextAreaElement>();

  // What a conversation not created yet is opened with: as picked on the
  // Manager panel, kept when its first message is edited or deleted.
  let choice = $state.raw<Choice>(untrack(() => ({ agent: project.agent, model: project.model, effort: project.effort })));
  const to = $derived<Target>(id !== undefined ? { kind: 'conversation', id } : { kind: 'new', conversationKey: conversationKey ?? '', ...choice });
  const place = $derived(placeOf(to));
  const unsent = $derived(outbox.at(place, events));
  const first = untrack(() => unsent[0]?.to);
  if (first?.kind === 'new') choice = { agent: first.agent, model: first.model, effort: first.effort };

  $effect(() => outbox.show(place));
  $effect(() => outbox.settle(place, events));
  $effect(() => {
    void unsent;
    void tick().then(scrollEnd);
  });

  // The message box grows with its text (up to its CSS max-height, then it
  // scrolls) and shrinks back when the text is sent or deleted.
  $effect(() => {
    void managerPanel.texts[place];
    if (!box) return;
    box.style.height = 'auto';
    box.style.height = `${box.scrollHeight + box.offsetHeight - box.clientHeight}px`;
  });

  // The messages and the text box also show before the server has answered:
  // for a conversation not created yet, and for one with unsent messages.
  const byKey = untrack(() => conversationKey !== undefined);
  const opening = $derived(byKey || unsent.length > 0);

  const answering = $derived(conv?.status === 'working');

  const items = $derived(chatItems(events, drafts));

  function itemKey(it: ChatItem): string {
    if (it.kind === 'draft') return `d${it.draft.id}`;
    return `e${it.kind === 'tool' ? it.call.id : it.ev.id}`;
  }

  function putDraft(d: TicketDraft) {
    const i = drafts.findIndex((x) => x.id === d.id);
    if (i < 0) drafts.push(d);
    else drafts[i] = d;
  }

  async function createDraft(d: TicketDraft, start: boolean) {
    if (id === undefined) return;
    const cid = id;
    const res = await app.attempt(() => api.createFromDraft(cid, d.id, start), start ? 'Ticket created and started' : 'Ticket created in backlog');
    if (res) putDraft(res);
    else await load();
  }

  // The newest change heard since the last load began: its answer may be older.
  let heard: Partial<Conversation> | undefined;

  async function load() {
    if (id === undefined) return;
    heard = undefined;
    try {
      const d = await api.conversation(id);
      conv = Object.assign(d.conversation, heard);
      drafts = d.drafts ?? [];
      const last = d.events.at(-1)?.id ?? 0;
      events = d.events.concat(events.filter((x) => x.id > last));
      error = null;
      await tick();
      scrollEnd();
    } catch (e) {
      error = errorText(e);
    }
  }

  $effect(() => {
    if (id !== undefined) untrack(() => void load());
  });

  /** Opened by the key of a conversation not created yet, with none of its messages here: it exists by now, or never will. */
  async function findByKey(key: string) {
    const v = await app.attempt(() => api.manager(project.id));
    const c = v?.conversations?.find((x) => x.key === key);
    if (c) outbox.adopt(key, c.id);
    // Unless the user moved on meanwhile.
    else if (managerPanel.shown(project.id).conversationKey === key) leave();
  }

  function leave() {
    managerPanel.pick(project.id);
  }

  onMount(() => {
    if (id === undefined && conversationKey !== undefined && !unsent.length) void findByKey(conversationKey);
    return subscribe(async (ev) => {
      if (id === undefined || ev.ticketId !== id) return;
      if (ev.type === 'draft') {
        putDraft(ev.data);
        await tick();
        scrollEnd();
        return;
      }
      if (ev.type === 'conversation') {
        // No data: it was deleted, and the outbox takes it off the panel.
        if (ev.data) heard = ev.data;
        if (ev.data && conv) Object.assign(conv, ev.data);
        return;
      }
      if (ev.type !== 'run_event' || events.some((x) => x.id === ev.data.id)) return;
      events.push(ev.data);
      await tick();
      scrollEnd();
    });
  });

  function scrollEnd() {
    if (stick) msgs?.scrollTo(0, msgs.scrollHeight);
  }

  function onscroll() {
    if (msgs) stick = msgs.scrollHeight - msgs.scrollTop - msgs.clientHeight < 80;
  }

  function send(e: SubmitEvent) {
    e.preventDefault();
    const text = (managerPanel.texts[place] ?? '').trim();
    if (!text) return;
    managerPanel.texts[place] = '';
    stick = true;
    outbox.send(project.id, to, text, ticket?.id);
  }

  function editUnsent(text: string) {
    managerPanel.texts[place] = editText(text, managerPanel.texts[place] ?? '');
    box?.focus();
  }

  /** A conversation that never got a message is not one: back to the list. */
  function deletedUnsent() {
    if (id === undefined && !unsent.length) leave();
  }

  async function stop() {
    if (id === undefined) return;
    const cid = id;
    await app.attempt(() => api.stopManager(cid));
  }

  async function setAgent(v: Choice) {
    if (id === undefined) return;
    const cid = id;
    const res = await app.attempt(() => api.patchConversation(cid, v));
    if (res && conv) Object.assign(conv, { agent: res.agent, model: res.model, effort: res.effort });
  }

  function firstLine(s: string) {
    const i = s.indexOf('\n');
    return i < 0 ? s : s.slice(0, i) + ' …';
  }
</script>

<div class="chat">
  <div class="row head">
    <button class="btn ghost small" type="button" onclick={leave} aria-label="Back to conversations"><Icon name="back" size={18} /></button>
    <h3 class="grow">{conv?.title ?? (unsent.length ? firstLine(unsent[0].text) : 'Conversation')}</h3>
    <button class="btn ghost small" type="button" disabled={!conv} onclick={() => (deleting = true)} aria-label="Delete conversation"><Icon name="trash" size={18} /></button>
  </div>
  {#if conv}
    <details class="pickers">
      <summary class="muted small">{app.agent(conv.agent)?.label ?? conv.agent} · {app.modelLabel(conv.agent, conv.model)} · {conv.effort}</summary>
      <ModelPicker agent={conv.agent} model={conv.model} effort={conv.effort} disabled={answering} onchange={setAgent} />
    </details>
  {:else if id === undefined}
    <p class="muted small">{app.agent(choice.agent)?.label ?? choice.agent} · {app.modelLabel(choice.agent, choice.model)} · {choice.effort}</p>
  {/if}

  {#if error}
    <div class="empty"><p>Could not load the conversation: {error}</p></div>
  {:else if !conv && !opening}
    <p class="muted">Loading…</p>
  {/if}
  {#if conv || opening}
    <div class="msgs" bind:this={msgs} {onscroll} aria-live="polite">
      {#each items as it (itemKey(it))}
        {#if it.kind === 'draft'}
          <DraftCard {project} draft={it.draft} oncreate={(start) => createDraft(it.draft, start)} />
        {:else if it.kind === 'tool'}
          <details class="tool">
            <summary><span class="arrow" aria-hidden="true">▸</span><span class="mono">{firstLine(it.call.text)}</span></summary>
            <pre>{it.call.text}</pre>
            {#each it.results as r (r.id)}<pre class="out">{r.text || '(no output)'}</pre>{/each}
          </details>
        {:else if it.ev.kind === 'user'}
          <div class="user"><p>{it.ev.text}</p><time>{clock(it.ev.createdAt)}</time></div>
        {:else if it.ev.kind === 'text'}
          <div class="text"><Markdown src={linkTickets(it.ev.text, project.id)} /></div>
        {:else if it.ev.kind === 'error'}
          <p class="error">{it.ev.text}</p>
        {:else if !it.ev.text.startsWith('answering with ')}
          <p class="system">{it.ev.text}</p>
        {/if}
      {:else}
        {#if !unsent.length}<p class="system">No messages yet.</p>{/if}
      {/each}
      {#each unsent as m (m.key)}
        <UnsentMessage {m} onedit={editUnsent} ondelete={deletedUnsent} />
      {/each}
      {#if answering}<div class="working" aria-label="The Manager is answering"><span></span><span></span><span></span></div>{/if}
    </div>

    <div class="about"><OpenTicket {ticket} /></div>
    <form class="send" onsubmit={send}>
      <textarea
        bind:this={box}
        bind:value={managerPanel.texts[place]}
        rows="1"
        placeholder={answering ? 'Add to the question' : 'Ask a follow-up'}
        aria-label="Message the Manager"
        onkeydown={(e) => {
          if (!sendsOnKey(e, matchMedia(DESKTOP_QUERY).matches)) return;
          e.preventDefault();
          (e.currentTarget.form as HTMLFormElement).requestSubmit();
        }}></textarea>
      {#if answering}
        <button class="btn" type="button" onclick={stop} aria-label="Stop"><Icon name="stop" size={18} /></button>
      {/if}
      <button class="btn primary" type="submit" disabled={!managerPanel.texts[place]?.trim()} aria-label="Send"><Icon name="send" size={18} /></button>
    </form>
  {/if}
</div>

{#if conv}
  <DeleteConversationsSheet
    bind:open={deleting}
    projectId={project.id}
    conversations={[conv]} />
{/if}

<style>
  .head {
    gap: 6px;
    align-items: center;
    padding: 0 8px;
  }
  .head h3 {
    font-size: 1.1rem;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    margin: 0;
  }
  .pickers summary {
    cursor: pointer;
  }
  .chat {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
  }
  .pickers {
    padding: 0 16px 6px;
  }
  .about {
    padding: 6px 16px 0;
  }
  .msgs {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 6px;
    align-content: start;
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    overscroll-behavior: contain;
    padding: 8px 16px;
    font-size: 0.92rem;
  }
  .user {
    justify-self: end;
    max-width: 85%;
    background: var(--primary);
    color: var(--primary-ink);
    padding: 8px 12px;
    border-radius: 14px 14px 4px 14px;
    display: grid;
    overflow-wrap: anywhere;
  }
  .user p {
    white-space: pre-wrap;
  }
  .user time {
    font-size: 0.72rem;
    opacity: 0.75;
    justify-self: end;
  }
  .text {
    background: var(--surface);
    border: 1px solid var(--line);
    border-radius: 14px 14px 14px 4px;
    padding: 8px 12px;
    max-width: 100%;
    overflow-wrap: anywhere;
    min-width: 0;
  }
  .tool {
    color: var(--ink-2);
    font-size: 0.84rem;
    min-width: 0;
  }
  .tool summary {
    cursor: pointer;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .arrow {
    color: var(--primary);
    margin-right: 6px;
  }
  pre {
    margin: 6px 0 0;
    padding: 8px;
    background: var(--sunken);
    border-radius: var(--r-s);
    font-family: var(--mono);
    font-size: 0.78rem;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    max-height: 320px;
    overflow-y: auto;
  }
  pre.out {
    color: var(--muted);
  }
  .system {
    color: var(--muted);
    font-size: 0.8rem;
    text-align: center;
  }
  .error {
    background: var(--bad-soft);
    color: var(--bad);
    padding: 6px 8px;
    border-radius: var(--r-s);
    font-size: 0.84rem;
  }
  .working {
    display: flex;
    gap: 4px;
    padding: 8px 6px;
  }
  .working span {
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: var(--lamp-working);
    animation: blink 1.2s infinite ease-in-out;
  }
  .working span:nth-child(2) {
    animation-delay: 0.2s;
  }
  .working span:nth-child(3) {
    animation-delay: 0.4s;
  }
  @keyframes blink {
    50% {
      opacity: 0.2;
    }
  }
  .send {
    display: flex;
    align-items: flex-end;
    gap: 8px;
    padding: 8px 16px calc(10px + var(--safe-b));
  }
  .send textarea {
    flex: 1;
    min-width: 0;
    /* one line high to start (overrides the global multi-line textarea size); grows to about 6 lines */
    min-height: 44px;
    max-height: calc(6 * 1.45em + 22px);
    resize: none;
    overflow-y: auto;
  }
  .send .btn {
    width: 48px;
    padding: 0;
    flex: none;
  }
</style>
