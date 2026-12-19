<script lang="ts">
  import { onMount, tick } from 'svelte';
  import Chips from './Chips.svelte';
  import Icon from './Icon.svelte';
  import Sheet from './Sheet.svelte';
  import { api } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import { errorText } from '../lib/format';
  import { kindLabel, MCP_KINDS, mcpForm, mcpInput, mcpStatus, mcpSummary, type McpForm, type SecretRow } from '../lib/mcp';
  import type { AddedMcpServer, McpKind, McpServerList } from '../lib/types';

  let list = $state<McpServerList | null>(null);
  let open = $state(false);
  // The server being edited; null while adding a new one.
  let editing = $state<AddedMcpServer | null>(null);
  let form = $state<McpForm>(mcpForm());
  let busy = $state(false);
  // Why the last save was refused. The sheet is a modal dialog that covers the
  // app's toasts, so the reason is shown inside the sheet instead.
  let failed = $state('');
  let failedEl = $state<HTMLElement>();
  let signingIn = $state('');

  const redirectURL = `${location.origin}/api/mcp/oauth/callback`;
  const badgeClass = { ok: 'ok', warn: 'attention', bad: 'bad' } as const;

  async function load() {
    try {
      list = await api.mcpServers();
    } catch (e) {
      app.notify(errorText(e), 'error');
    }
  }
  onMount(load);

  function openAdd() {
    editing = null;
    form = mcpForm();
    failed = '';
    open = true;
  }

  function openEdit(s: AddedMcpServer) {
    editing = s;
    form = mcpForm(s);
    failed = '';
    open = true;
  }

  async function save(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    failed = '';
    const input = mcpInput(form);
    const was = editing;
    try {
      await (was ? api.updateMcpServer(was.name, input) : api.addMcpServer(input));
    } catch (err) {
      failed = errorText(err);
      // A long form may be scrolled away from the reason; bring it into view.
      await tick();
      failedEl?.scrollIntoView({ block: 'nearest' });
      return;
    } finally {
      busy = false;
    }
    app.notify(was ? `${was.name} saved; runs that start now get the change` : `${input.name} added; runs that start now get it`);
    open = false;
    await load();
  }

  async function remove(s: AddedMcpServer) {
    if (!confirm(`Remove the MCP server “${s.name}”? Its saved secrets are deleted. Runs already working keep it until they end.`)) return;
    const ok = await app.attempt(() => api.deleteMcpServer(s.name), `${s.name} removed`);
    if (ok) await load();
  }

  async function signIn(s: AddedMcpServer) {
    signingIn = s.name;
    const res = await app.attempt(() => api.signInMcpServer(s.name));
    signingIn = '';
    // The provider sends the browser back to Settings when the sign-in is done.
    if (res) location.assign(res.url);
  }

  function addRow(rows: SecretRow[]) {
    rows.push({ name: '', value: '', stored: false, replace: false });
  }

  function removeRow(rows: SecretRow[], i: number) {
    rows.splice(i, 1);
  }
</script>

{#snippet secretRows(rows: SecretRow[], what: string, namePlaceholder: string, valuePlaceholder: string)}
  <div class="secrets">
    {#each rows as row, i (i)}
      <div class="secret">
        {#if row.stored}
          <code class="grow">{row.name}</code>
          {#if row.replace}
            <input type="password" bind:value={row.value} autocomplete="off" placeholder="New value" aria-label="New value of {row.name}" />
          {:else}
            <span class="badge ok">set</span>
            <button class="btn small" type="button" onclick={() => (row.replace = true)}>Replace</button>
          {/if}
        {:else}
          <input type="text" bind:value={row.name} placeholder={namePlaceholder} autocomplete="off" autocapitalize="off" spellcheck="false" aria-label="{what} name" />
          <input type="password" bind:value={row.value} autocomplete="off" placeholder={valuePlaceholder} aria-label="{what} value" />
        {/if}
        <button class="icon-btn" type="button" aria-label="Remove {row.name || what}" onclick={() => removeRow(rows, i)}><Icon name="trash" size={18} /></button>
      </div>
    {/each}
    <button class="btn small" type="button" onclick={() => addRow(rows)}><Icon name="plus" size={16} /> Add {what}</button>
  </div>
{/snippet}

<section class="panel">
  <h2>MCP servers</h2>
  <p class="muted small">
    Every run in every project, and every project's Manager, gets these servers. Saved keys, headers, environment values and sign-ins stay in the app: runs reach the servers
    through the app and never see them, and this screen never shows them again. A change applies to runs that start after it.
  </p>
  {#if !list}
    <p class="muted small">Loading…</p>
  {:else}
    <ul class="servers">
      {#each list.configured as c (c.name)}
        <li>
          <div class="grow">
            <strong>{c.name}</strong>
            <span class="badge">Server config</span>
            {#if c.browser}<span class="badge">Browser</span>{/if}
            <p class="muted small">{kindLabel(c.kind)} · set in the NixOS module; change it there.</p>
          </div>
        </li>
      {/each}
      {#each list.added as s (s.name)}
        {@const st = mcpStatus(s)}
        <li>
          <div class="grow">
            <strong>{s.name}</strong>
            <span class={['badge', badgeClass[st.tone]]}>{st.label}</span>
            {#if s.browser}<span class="badge">Browser</span>{/if}
            <p class="muted small summary">{kindLabel(s.kind)} · <code>{mcpSummary(s)}</code></p>
            {#if s.signInError}<p class="small bad">{s.signInError}</p>{/if}
            {#if s.kind === 'sign_in'}
              <button class="btn small" type="button" disabled={signingIn === s.name} onclick={() => signIn(s)}>
                {signingIn === s.name ? 'Opening…' : s.signIn === 'signed_in' ? 'Sign in again' : 'Sign in'}
              </button>
            {/if}
          </div>
          <div class="ops">
            <button class="icon-btn" type="button" aria-label="Edit {s.name}" onclick={() => openEdit(s)}><Icon name="settings" size={18} /></button>
            <button class="icon-btn" type="button" aria-label="Remove {s.name}" onclick={() => remove(s)}><Icon name="trash" size={18} /></button>
          </div>
        </li>
      {:else}
        <li class="muted small">No servers added yet.</li>
      {/each}
    </ul>
    <div class="row wrap">
      <button class="btn" type="button" onclick={openAdd}><Icon name="plus" size={18} /> Add MCP server</button>
    </div>
  {/if}
</section>

<Sheet bind:open title={editing ? `Edit ${editing.name}` : 'Add MCP server'}>
  <form id="mcp-form" class="form" onsubmit={save}>
    <label class="field">
      Name
      <input type="text" bind:value={form.name} disabled={!!editing} required placeholder="sentry" autocomplete="off" autocapitalize="off" spellcheck="false" />
      <span class="muted small">Lowercase letters, digits and dashes. Tools show up as mcp__{form.name || 'name'}__tool.{#if editing}{' '}To rename, remove it and add it again.{/if}</span>
    </label>
    <Chips label="Kind" options={MCP_KINDS} value={form.kind} onchange={(k: McpKind) => (form.kind = k)} />

    {#if form.kind === 'command'}
      <label class="field">
        Command
        <input type="text" bind:value={form.command} required placeholder="npx" autocomplete="off" autocapitalize="off" spellcheck="false" />
        <span class="muted small">Looked up on the sandbox PATH (Node’s npx and uv’s uvx are there). It may download its package when a run starts; the package cache is kept between runs.</span>
      </label>
      <label class="field">
        Arguments, one per line
        <textarea rows="3" bind:value={form.args} placeholder={'-y\n@sentry/mcp-server'} autocapitalize="off" spellcheck="false"></textarea>
      </label>
      <div class="field">
        Environment values
        {@render secretRows(form.env, 'environment value', 'API_KEY', 'Value')}
      </div>
      <p class="muted small">The app starts it for each run in a sandbox of its own: it has the network, but not the ticket’s files.</p>
    {:else}
      <label class="field">
        URL
        <input type="url" bind:value={form.url} required placeholder="https://mcp.example.com/mcp" autocomplete="off" autocapitalize="off" spellcheck="false" />
      </label>
    {/if}

    {#if form.kind === 'remote'}
      <div class="field">
        Headers
        {@render secretRows(form.headers, 'header', 'Authorization', 'Bearer …')}
      </div>
    {/if}

    {#if form.kind === 'sign_in'}
      <p class="muted small">After saving, tap Sign in. Most providers register the app on their own; for one that does not, register an OAuth client with the redirect URL <code>{redirectURL}</code> and enter it here.</p>
      <label class="field">
        Client ID (optional)
        <input type="text" bind:value={form.clientId} autocomplete="off" autocapitalize="off" spellcheck="false" />
      </label>
      {#if form.clientId.trim()}
        <div class="field">
          Client secret (optional)
          {#if form.clientSecretSet && form.clientSecret === 'keep'}
            <div class="secret">
              <span class="badge ok grow">set</span>
              <button class="btn small" type="button" onclick={() => (form.clientSecret = 'replace')}>Replace</button>
              <button class="btn small" type="button" onclick={() => (form.clientSecret = 'remove')}>Remove</button>
            </div>
          {:else if form.clientSecret === 'remove'}
            <p class="muted small">Removed when you save. <button class="btn small" type="button" onclick={() => (form.clientSecret = 'keep')}>Undo</button></p>
          {:else}
            <input type="password" bind:value={form.clientSecretValue} autocomplete="off" />
          {/if}
        </div>
      {/if}
      {#if editing}<p class="muted small">Changing the URL or the client signs the server out.</p>{/if}
    {/if}

    <label class="toggle">
      <input type="checkbox" bind:checked={form.browser} />
      <span>Drives a browser. Only the run holding the browser (verify, jobs, prototypes) gets it.</span>
    </label>
  </form>
  {#if failed}<p class="bad small" role="alert" bind:this={failedEl}>Not saved: {failed}</p>{/if}
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (open = false)}>Cancel</button>
    <button class="btn primary" type="submit" form="mcp-form" disabled={busy}>{busy ? 'Saving…' : editing ? 'Save' : 'Add'}</button>
  {/snippet}
</Sheet>

<style>
  .servers {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 2px;
  }
  .servers > li {
    display: flex;
    align-items: flex-start;
    gap: 10px;
    padding: 8px 0;
    border-bottom: 1px solid var(--line);
  }
  .servers .badge {
    margin-left: 6px;
  }
  .summary code {
    word-break: break-all;
  }
  .bad {
    color: var(--bad);
  }
  .ops {
    display: flex;
  }
  .ops .icon-btn {
    width: 36px;
  }
  .form {
    display: grid;
    gap: 14px;
  }
  .secrets {
    display: grid;
    gap: 8px;
    margin-top: 4px;
  }
  .secret {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .secret input {
    flex: 1;
    min-width: 0;
  }
  .secret .badge {
    justify-self: start;
    flex: none;
  }
  .toggle {
    display: flex;
    gap: 10px;
    align-items: flex-start;
  }
</style>
