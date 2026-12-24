<script lang="ts">
  import { onMount, untrack } from 'svelte';
  import Chips from '../components/Chips.svelte';
  import DeleteProjectSheet from '../components/DeleteProjectSheet.svelte';
  import Icon from '../components/Icon.svelte';
  import McpServers from '../components/McpServers.svelte';
  import Skills from './Skills.svelte';
  import { api } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import { clock, errorText, relative, usd } from '../lib/format';
  import { href, router } from '../lib/router.svelte';
  import { accountProblems, accountsOf, atLimit, expiresSoon, SETTINGS_TABS, settingsTab } from '../lib/settings';
  import { enablePush, pushEnabled, pushSupported } from '../lib/push';
  import { applyTheme, getTheme, type Theme } from '../lib/theme';
  import {
    NOTIFY_LABEL,
    type Account,
    type CIWorkflow,
    type ChatGPTSignIn,
    type GitHubToken,
    type NotificationPrefs,
    type NotifyEvent,
    type Project,
    type SettingsPatch,
  } from '../lib/types';

  // project: the project open in the app; the Project tab manages only that one.
  // skill and file: what the Skills tab shows.
  let { tab, project, skill, file }: { tab?: string; project?: Project; skill?: string; file?: string } = $props();

  const s = $derived(app.state!);
  // Writable deriveds: follow the server state, overridable by local edits.
  let accounts = $derived(accountsOf(s.accounts, 'claude'));
  let chatgptAccounts = $derived(accountsOf(s.accounts, 'chatgpt'));
  let label = $state('');
  let token = $state('');
  // A ChatGPT sign-in in progress: the link to open and the address to paste back.
  let signIn = $state<ChatGPTSignIn | null>(null);
  let signInLabel = $state('');
  let signInAddress = $state('');
  let signInBusy = $state(false);
  // The account a sign-in in progress signs in again; none when it adds one.
  const signInAgain = $derived(signIn?.accountId ? chatgptAccounts.find((a) => a.id === signIn?.accountId) : undefined);
  let ghToken = $state('');
  let ghLabel = $state('');
  let ghBusy = $state(false);
  let dailyCap = $derived(s.settings.dailyCapUsd);
  let ticketCap = $derived(s.settings.ticketCapUsd);
  let parallel = $derived(s.settings.maxParallelRuns);
  let lane = $derived(s.settings.questionLaneRuns);
  let skillsRepo = $derived(s.settings.skillsRepo ?? '');
  let skillsBusy = $state(false);
  let testing = $state(false);
  let prefs = $state<NotificationPrefs | null>(null);
  let device = $state<'unknown' | 'on' | 'off' | 'unsupported'>('unknown');
  let deviceBusy = $state(false);
  let theme = $state<Theme>(getTheme());
  // Per-project run time limits in minutes; 0 uses the server default.
  let timeouts = $derived(Object.fromEntries(s.projects.map((p) => [p.id, p.runTimeoutMinutes])) as Record<number, number>);
  // CI watch of the project open in the Project tab: its switch, and its
  // workflows as GitHub lists them (null while loading).
  let ciOn = $derived(project?.ciWatch ?? false);
  let workflows = $state<CIWorkflow[] | null>(null);
  let workflowsError = $state('');
  // The project whose delete confirmation is open.
  let toDelete = $state<Project | null>(null);
  let deleteOpen = $state(false);

  function askDelete(p: Project) {
    toDelete = p;
    deleteOpen = true;
  }

  // The project is gone: land on another project's board, or the empty
  // "add a project" state when it was the last one.
  function deleted(p: Project) {
    app.dropProject(p.id);
    router.go({ name: 'home' });
  }

  onMount(() => {
    // Token status (not working, owner, repositories) changes on the server
    // between visits; show what it is now, not what it was at page load.
    app.load();
    api
      .notifications()
      .then((p) => (prefs = p))
      .catch((e) => app.notify(errorText(e), 'error'));
    if (!pushSupported()) device = 'unsupported';
    else pushEnabled().then((on) => (device = on ? 'on' : 'off'));
  });

  async function addAccount(e: SubmitEvent) {
    e.preventDefault();
    const last = accounts.at(-1);
    const a = await app.attempt(() => api.addAccount(label.trim(), token.trim(), last ? last.priority + 1 : 0), 'Account added');
    if (!a) return;
    label = '';
    token = '';
    await app.load();
  }

  async function addGitHubToken(e: SubmitEvent) {
    e.preventDefault();
    ghBusy = true;
    const t = await app.attempt(() => api.addGitHubToken(ghToken.trim(), ghLabel.trim()), 'GitHub token added');
    ghBusy = false;
    if (!t) return;
    ghToken = '';
    ghLabel = '';
    await app.load();
  }

  async function removeGitHubToken(t: GitHubToken) {
    if (!confirm(`Remove the GitHub token “${t.label}”? Projects of ${t.owner || 'its owner'} stop working until another token reaches them.`)) return;
    const ok = await app.attempt(() => api.deleteGitHubToken(t.id), 'GitHub token removed');
    if (ok) await app.load();
  }

  function expiry(t: GitHubToken) {
    if (!t.expiresAt) return 'Never expires';
    const d = new Date(t.expiresAt);
    const day = d.toLocaleDateString(undefined, { year: 'numeric', month: 'short', day: 'numeric' });
    return `${d.getTime() < Date.now() ? 'Expired' : 'Expires'} ${day} (${relative(t.expiresAt)})`;
  }

  async function removeAccount(a: Account) {
    if (!confirm(`Remove “${a.label}”? Its token is deleted from the server.`)) return;
    const ok = await app.attempt(() => api.deleteAccount(a.id), 'Account removed');
    if (ok) await app.load();
  }

  // Each kind has its own order; runs of one kind pick only among its accounts.
  async function move(list: Account[], i: number, d: -1 | 1) {
    const next = [...list];
    [next[i], next[i + d]] = [next[i + d], next[i]];
    const chatgpt = list[i].kind === 'chatgpt';
    if (chatgpt) chatgptAccounts = next;
    else accounts = next;
    // Priorities are dense 0..n-1 in list order; only changed ones are sent.
    const res = await app.attempt(() =>
      Promise.all(next.flatMap((a, p) => (a.priority === p ? [] : [api.patchAccount(a.id, { priority: p })]))),
    );
    await app.load();
    if (!res) {
      if (chatgpt) chatgptAccounts = accountsOf(s.accounts, 'chatgpt');
      else accounts = accountsOf(s.accounts, 'claude');
    }
  }

  // Adding a ChatGPT account, or signing one in again (a): the app makes the
  // link, the user approves on their phone and pastes back where it landed.
  async function startSignIn(a?: Account) {
    signInBusy = true;
    const res = await app.attempt(() => api.chatgptSignIn(a?.id));
    signInBusy = false;
    if (!res) return;
    signIn = res;
    signInAddress = '';
  }

  function cancelSignIn() {
    signIn = null;
    signInAddress = '';
    signInLabel = '';
  }

  async function finishSignIn(e: SubmitEvent) {
    e.preventDefault();
    if (!signIn) return;
    const { id } = signIn;
    signInBusy = true;
    const res = await app.attempt(
      () => api.finishChatGPTSignIn(id, signInAddress.trim(), signInLabel.trim()),
      signInAgain ? `${signInAgain.label} signed in again` : 'ChatGPT account added',
    );
    signInBusy = false;
    if (!res) return;
    cancelSignIn();
    await app.load();
  }

  function chatgptState(a: Account) {
    if (a.needsSignIn) return 'Needs a new sign-in. Runs skip it until you sign in again.';
    if (atLimit(a)) return `At its usage limit until ${clock(a.exhaustedTill)} (${relative(a.exhaustedTill)})`;
    return 'Ready';
  }

  async function clearLimit(a: Account) {
    const res = await app.attempt(() => api.patchAccount(a.id, { clearLimited: true }), `${a.label} marked available`);
    if (res) await app.load();
  }

  async function sendTest() {
    testing = true;
    await app.attempt(() => api.pushTest(), 'Test notification sent');
    testing = false;
  }

  async function saveLimits(e: SubmitEvent) {
    e.preventDefault();
    // The parallel-run limit is sent only when edited, so saving the caps
    // never pins the server default as a Settings value.
    const patch: SettingsPatch = { dailyCapUsd: dailyCap, ticketCapUsd: ticketCap };
    if (parallel !== s.settings.maxParallelRuns) patch.maxParallelRuns = parallel;
    if (lane !== s.settings.questionLaneRuns) patch.questionLaneRuns = lane;
    const res = await app.attempt(() => api.updateSettings(patch), 'Limits saved');
    if (res && app.state) app.state.settings = res;
  }

  async function useDefaultParallel() {
    const res = await app.attempt(
      () => api.updateSettings({ maxParallelRuns: 0 }),
      `Parallel runs back to the server default of ${s.settings.maxParallelRunsDefault}`,
    );
    if (res && app.state) app.state.settings = res;
  }

  // Saving checks the Agent config repo right away (a token reaches it and
  // its default branch has a commit); a refusal says why and changes nothing.
  async function saveSkillsRepo(repo: string) {
    skillsBusy = true;
    const res = await app.attempt(
      () => api.updateSettings({ skillsRepo: repo }),
      repo ? `Runs now use the Agent config repo ${repo}` : 'Runs now use the built-in skills',
    );
    skillsBusy = false;
    if (res && app.state) app.state.settings = res;
  }

  function submitSkillsRepo(e: SubmitEvent) {
    e.preventDefault();
    saveSkillsRepo(skillsRepo.trim());
  }

  async function saveTimeout(e: SubmitEvent, p: Project) {
    e.preventDefault();
    const minutes = Math.max(0, Math.round(timeouts[p.id] || 0));
    const res = await app.attempt(() => api.updateProject(p.id, { runTimeoutMinutes: minutes }), `Time limit saved for ${p.name}`);
    if (res) await app.load();
  }

  async function loadWorkflows(id: number) {
    workflows = null;
    workflowsError = '';
    try {
      const res = await api.ciWorkflows(id);
      if (project?.id === id) workflows = res.workflows;
    } catch (e) {
      if (project?.id === id) workflowsError = errorText(e);
    }
  }

  // The workflow list is read from GitHub while the Project tab shows a
  // project with CI watch on. The id is a derived number, so a reload of
  // the app state (a new project object, same id) does not read it again.
  const projectId = $derived(project?.id);
  $effect(() => {
    const id = projectId;
    if (current === 'project' && id && ciOn) untrack(() => loadWorkflows(id));
  });

  async function toggleCIWatch(p: Project) {
    const next = !ciOn;
    ciOn = next;
    const res = await app.attempt(() => api.updateProject(p.id, { ciWatch: next }), next ? `CI watch is on for ${p.name}` : `CI watch is off for ${p.name}`);
    if (res) await app.load();
    else ciOn = !next;
  }

  async function toggleWorkflow(p: Project, w: CIWorkflow) {
    const next = !w.watched;
    w.watched = next;
    const res = await app.attempt(() => api.setCIWorkflow(p.id, w.id, next));
    if (res) w.custom = true;
    else w.watched = !next;
  }

  const isOn = (ev: NotifyEvent) => prefs?.prefs?.[ev] ?? s.notifyEvents?.[ev] ?? false;

  async function toggle(ev: NotifyEvent) {
    if (!prefs) return;
    const next = { ...(prefs.prefs ?? {}), [ev]: !isOn(ev) };
    prefs.prefs = next;
    const res = await app.attempt(() => api.setNotifications(next));
    if (res) prefs = res;
  }

  async function enableDevice() {
    deviceBusy = true;
    try {
      await enablePush(prefs?.vapidPublicKey || s.vapidPublicKey);
      device = 'on';
      app.notify('Notifications enabled on this device');
    } catch (e) {
      app.notify(errorText(e), 'error');
    } finally {
      deviceBusy = false;
    }
  }

  function usage(a: Account) {
    if (atLimit(a)) return `At limit until ${clock(a.exhaustedTill)} (${relative(a.exhaustedTill)})`;
    return `${Math.round(a.utilization * 100)}% used${a.warning ? ' — nearing limit' : ''}`;
  }

  // Problems that stop runs mark the Accounts tab, so they show from any tab.
  const problems = $derived(accountProblems(s.githubTokens ?? [], s.accounts));
  const accountsMark = $derived({ count: problems.blocking + problems.warnings, bad: problems.blocking > 0 });
  const current = $derived(settingsTab(tab));
  // Plain #/settings, or a tab that does not exist, becomes the Accounts link (replaced, so Back skips it).
  $effect(() => {
    if (tab !== current) router.go({ name: 'settings', tab: current }, true);
  });
</script>

<div class="page settings">
  <h1>Settings</h1>

  <div class="layout">
    <nav class="tabs" aria-label="Settings sections">
      {#each SETTINGS_TABS as x (x.id)}
        {@const mark = x.id === 'accounts' ? accountsMark : undefined}
        <a class={{ on: current === x.id }} href={href({ name: 'settings', tab: x.id })} aria-current={current === x.id ? 'page' : undefined}>
          <span class="label">{x.label}<span class="hint">{x.hint}</span></span>{#if mark?.count}<span class={['mark', { bad: mark.bad }]} role="img" aria-label="{mark.count} {mark.count === 1 ? 'problem' : 'problems'}"></span>{/if}
        </a>
      {/each}
    </nav>

    <div class="panes">
      {#if current === 'accounts'}
        <section class="panel">
          <h2>Claude accounts</h2>
          <p class="muted small">Runs use the first account with quota. When one hits its limit the run moves to the next.</p>
          <ol class="accounts">
            {#each accounts as a, i (a.id)}
              {@const exhausted = atLimit(a)}
              <li>
                <span class="prio">{i + 1}</span>
                <div class="grow">
                  <strong>{a.label}</strong>
                  <p class={['small', { bad: exhausted, warn: !exhausted && a.warning }]}>
                    {usage(a)}
                    {#if exhausted || a.warning}<button class="link" type="button" onclick={() => clearLimit(a)}>Mark available</button>{/if}
                  </p>
                  <span class="meter"><span class={{ bad: exhausted, warn: a.warning }} style:width="{Math.min(100, a.utilization * 100)}%"></span></span>
                </div>
                <div class="ops">
                  <button class="icon-btn" type="button" aria-label="Move {a.label} up" disabled={i === 0} onclick={() => move(accounts, i, -1)}><Icon name="up" size={18} /></button>
                  <button class="icon-btn" type="button" aria-label="Move {a.label} down" disabled={i === accounts.length - 1} onclick={() => move(accounts, i, 1)}><Icon name="down" size={18} /></button>
                  <button class="icon-btn" type="button" aria-label="Remove {a.label}" onclick={() => removeAccount(a)}><Icon name="trash" size={18} /></button>
                </div>
              </li>
            {:else}
              <li class="muted">No accounts yet. Claude tickets wait until one is added.</li>
            {/each}
          </ol>
          <form class="add" onsubmit={addAccount}>
            <label class="field">Label <input type="text" bind:value={label} placeholder="Max — personal" /></label>
            <label class="field">
              Token
              <input type="password" bind:value={token} autocomplete="off" placeholder="sk-ant-oat01-…" />
              <span class="muted small">Run <code>claude setup-token</code> on any machine and paste the token.</span>
            </label>
            <button class="btn" type="submit" disabled={!label.trim() || !token.trim()}>Add account</button>
          </form>
        </section>

        <section class="panel">
          <h2>ChatGPT accounts</h2>
          <p class="muted small">
            Pi models marked <em>ChatGPT plan</em> run on these accounts’ included usage, in this order. When one hits its usage limit the run moves to the next; when all of them have, the ticket waits for the reset.
          </p>
          <ol class="accounts">
            {#each chatgptAccounts as a, i (a.id)}
              {@const exhausted = atLimit(a)}
              <li>
                <span class="prio">{i + 1}</span>
                <div class="grow">
                  <strong>{a.label}</strong>
                  <p class={['small', { bad: exhausted || a.needsSignIn }]}>
                    {chatgptState(a)}
                    {#if a.needsSignIn}
                      <button class="link" type="button" disabled={signInBusy} onclick={() => startSignIn(a)}>Sign in again</button>
                    {:else if exhausted}
                      <button class="link" type="button" onclick={() => clearLimit(a)}>Mark available</button>
                    {/if}
                  </p>
                </div>
                <div class="ops">
                  <button class="icon-btn" type="button" aria-label="Move {a.label} up" disabled={i === 0} onclick={() => move(chatgptAccounts, i, -1)}><Icon name="up" size={18} /></button>
                  <button class="icon-btn" type="button" aria-label="Move {a.label} down" disabled={i === chatgptAccounts.length - 1} onclick={() => move(chatgptAccounts, i, 1)}><Icon name="down" size={18} /></button>
                  <button class="icon-btn" type="button" aria-label="Remove {a.label}" onclick={() => removeAccount(a)}><Icon name="trash" size={18} /></button>
                </div>
              </li>
            {:else}
              <li class="muted">No ChatGPT accounts yet. Pi tickets on the ChatGPT plan cannot start until one is added.</li>
            {/each}
          </ol>
          {#if signIn}
            <form class="add" onsubmit={finishSignIn}>
              {#if signInAgain}<p class="small"><strong>Signing in {signInAgain.label} again</strong></p>{/if}
              <ol class="steps small">
                <li><a href={signIn.url} target="_blank" rel="noopener noreferrer">Open the sign-in link</a> and approve in ChatGPT.</li>
                <li>Your browser then lands on an address starting with <code>http://127.0.0.1:1455</code> that does not load. Copy that whole address.</li>
                <li>Paste it below within 15 minutes.</li>
              </ol>
              {#if !signInAgain}<label class="field">Label <input type="text" bind:value={signInLabel} placeholder="Plus — personal" /></label>{/if}
              <label class="field">
                Address
                <input type="text" inputmode="url" bind:value={signInAddress} autocomplete="off" autocapitalize="off" spellcheck="false" placeholder="http://127.0.0.1:1455/auth/callback?code=…" />
              </label>
              <div class="row wrap">
                <button class="btn" type="submit" disabled={signInBusy || !signInAddress.trim()}>{signInAgain ? 'Sign in again' : 'Add account'}</button>
                <button class="btn" type="button" onclick={cancelSignIn}>Cancel</button>
              </div>
            </form>
          {:else}
            <div class="add">
              <button class="btn" type="button" disabled={signInBusy} onclick={() => startSignIn()}>Add a ChatGPT account</button>
              <span class="muted small">ChatGPT’s settings list the sign-in as Pi, where you can set a weekly limit for it.</span>
            </div>
          {/if}
        </section>

        <section class="panel">
          <h2>GitHub tokens</h2>
          <p class="muted small">One fine-grained token per owner — you, or an organization. Each project uses the token that reaches its repository.</p>
          <ul class="tokens">
            {#each s.githubTokens ?? [] as t (t.id)}
              <li>
                <div class="grow">
                  <strong>{t.label}</strong>
                  {#if t.owner && t.owner !== t.label}<span class="muted small">{t.owner}</span>{/if}
                  {#if t.broken}<span class="badge bad">Not working</span>{/if}
                  <p class={['small', { bad: t.broken, warn: !t.broken && expiresSoon(t) }]}>
                    {#if t.broken}{t.error || 'GitHub rejects this token.'}{' · '}{/if}{expiry(t)}
                  </p>
                  <details>
                    <summary class="small">{t.repos.length} {t.repos.length === 1 ? 'repository' : 'repositories'}</summary>
                    <ul class="repos small">
                      {#each t.repos as r (r)}<li>{r}</li>{/each}
                    </ul>
                  </details>
                </div>
                <div class="ops">
                  <button class="icon-btn" type="button" aria-label="Remove GitHub token {t.label}" onclick={() => removeGitHubToken(t)}><Icon name="trash" size={18} /></button>
                </div>
              </li>
            {:else}
              <li class="muted">No GitHub tokens yet. Projects cannot reach GitHub until one is added.</li>
            {/each}
          </ul>
          <form class="add" onsubmit={addGitHubToken}>
            <label class="field">
              GitHub token
              <input type="password" bind:value={ghToken} autocomplete="off" placeholder="github_pat_…" />
              <span class="muted small">On GitHub: Settings → Developer settings → Fine-grained tokens. Pick the owner and its repositories; the permissions are in docs/deploy.md.</span>
            </label>
            <label class="field">Label (optional) <input type="text" bind:value={ghLabel} placeholder="The owner's name" /></label>
            <button class="btn" type="submit" disabled={ghBusy || !ghToken.trim()}>Add GitHub token</button>
          </form>
        </section>

        <section class="panel">
          <h2>OpenRouter (Pi)</h2>
          <p class="small row wrap">
            {#if s.settings.openrouterConfigured}<span class="badge ok">Key configured</span>{:else}<span class="badge bad">No key</span>{/if}
            <span class="muted">Spent today: {usd(s.settings.spentTodayUsd)}{#if s.settings.dailyCapUsd > 0} of {usd(s.settings.dailyCapUsd)}{/if}</span>
          </p>
          <p class="muted small">The key is read from the file set in the server configuration (<code>openrouterKeyFile</code>).</p>
        </section>
      {:else if current === 'runs'}
        <form class="panel" onsubmit={submitSkillsRepo}>
          <h2>Agent config repo</h2>
          <p class="muted small">
            Every run takes its personal instructions (<code>AGENTS.md</code>), skills (<code>skills/&lt;name&gt;/</code>), subagents (<code>agents/</code>) and commands (<code>commands/</code>) from the latest commit on this GitHub repository’s default branch, fetched with the token that reaches its owner. The built-in skills and subagents fill in whatever it doesn’t have, so a repo with only <code>AGENTS.md</code> works.
            {#if s.settings.skillsRepo}Runs now use <strong>{s.settings.skillsRepo}</strong>.{:else}None is set, so runs use the built-in skills of this app version.{/if}
          </p>
          <label class="field">
            Repository
            <input type="text" bind:value={skillsRepo} placeholder="owner/name" autocomplete="off" autocapitalize="off" spellcheck="false" />
          </label>
          <div class="row wrap">
            <button class="btn" type="submit" disabled={skillsBusy || !skillsRepo.trim() || skillsRepo.trim() === s.settings.skillsRepo}>{skillsBusy ? 'Checking…' : 'Save'}</button>
            {#if s.settings.skillsRepo}
              <button class="btn" type="button" disabled={skillsBusy} onclick={() => saveSkillsRepo('')}>Use the built-in skills</button>
            {/if}
          </div>
        </form>

        <McpServers />

        <form class="panel" onsubmit={saveLimits}>
          <h2>Limits</h2>
          <div class="grid3">
            <label class="field">Parallel runs <input type="number" min="1" max="20" step="1" required bind:value={parallel} /></label>
            <label class="field">Question lane <input type="number" min="0" max="5" step="1" required bind:value={lane} /></label>
            <label class="field">Daily spend cap ($) <input type="number" min="0" step="0.5" bind:value={dailyCap} /></label>
            <label class="field">Per-ticket cap ($) <input type="number" min="0" step="0.5" bind:value={ticketCap} /></label>
          </div>
          <p class="muted small">
            {#if s.settings.maxParallelRunsSet}
              Parallel runs: {s.settings.maxParallelRuns}, set here; the server default is {s.settings.maxParallelRunsDefault}.
            {:else}
              Parallel runs: {s.settings.maxParallelRuns}, from the server configuration.
            {/if}
            Lowering it stops no working run; new runs wait for a free slot. Manager replies do not count.
          </p>
          <p class="muted small">
            Question lane: {s.settings.questionLaneRuns === 0 ? 'off' : s.settings.questionLaneRuns}. Explore and design runs may work this many on top of the parallel runs when
            every slot is busy, so new questions reach you without waiting for builds. 0 turns it off; lowering it stops no working run.
          </p>
          <p class="muted small">Spend caps apply to Pi on OpenRouter; reaching one pauses the run and asks on the card. Runs on the ChatGPT plan add nothing and ignore them. 0 means no cap. The per-ticket cap is the default for new tickets.</p>
          <div class="row wrap">
            <button class="btn" type="submit">Save limits</button>
            {#if s.settings.maxParallelRunsSet}
              <button class="btn" type="button" onclick={useDefaultParallel}>Use the server default</button>
            {/if}
          </div>
        </form>
      {:else if current === 'skills'}
        <Skills {skill} {file} />
      {:else if current === 'project'}
        {#if project}
          {@const p = project}
          <section class="panel">
            <h2>{p.name}</h2>
            <p class="muted small">{p.repo} · the project open now; switch projects at the top to manage another.</p>
            <form class="timeout" onsubmit={(e) => saveTimeout(e, p)}>
              <label class="field">Run time limit (minutes) <input type="number" min="0" max="10080" step="1" bind:value={timeouts[p.id]} /></label>
              <button class="btn" type="submit">Save</button>
            </form>
            <p class="muted small">A run that takes longer is stopped, and its ticket fails with the reason; Retry continues it. 0 uses the default of {s.settings.runTimeoutMinutes} minutes, set in the server configuration.</p>
            <div class="row wrap">
              <button class="btn danger" type="button" onclick={() => askDelete(p)}><Icon name="trash" size={18} /> Delete project</button>
            </div>
          </section>
          <section class="panel">
            <h2>CI watch</h2>
            <ul class="toggles">
              <li>
                <label>
                  <span class="grow">Open a ticket when a workflow fails on {p.defaultBranch}</span>
                  <input type="checkbox" checked={ciOn} onchange={() => toggleCIWatch(p)} />
                </label>
              </li>
            </ul>
            <p class="muted small">
              The app checks GitHub Actions every few minutes, with no agent. When a watched workflow's newest finished run on {p.defaultBranch} failed or timed out, it opens a ticket marked <span class="badge ci">CI</span>, which an agent works without asking you the usual questions. Cancelled and skipped runs change nothing.
            </p>
            {#if ciOn}
              <h3>Workflows</h3>
              {#if workflowsError}
                <p class="note bad">{workflowsError}</p>
                <button class="btn small" type="button" onclick={() => loadWorkflows(p.id)}>Try again</button>
              {:else if workflows === null}
                <p class="muted small">Reading the workflows from GitHub…</p>
              {:else if workflows.length === 0}
                <p class="muted small">{p.repo} has no active GitHub Actions workflows.</p>
              {:else}
                <ul class="toggles">
                  {#each workflows as w (w.id)}
                    <li>
                      <label>
                        <span class="grow">
                          {w.name}
                          {#if w.scheduled}<span class="badge">scheduled</span>{/if}
                          <span class="muted small wf-path">{w.path}</span>
                        </span>
                        <input type="checkbox" checked={w.watched} onchange={() => toggleWorkflow(p, w)} />
                      </label>
                    </li>
                  {/each}
                </ul>
                <p class="muted small">Scheduled workflows start switched on, and the others off. A workflow you switch on that has no schedule is watched for every run on {p.defaultBranch}.</p>
              {/if}
            {/if}
          </section>
        {:else}
          <section class="panel"><p class="muted small">No projects yet.</p></section>
        {/if}
      {:else if current === 'notifications'}
        <section class="panel">
          <h2>Notifications</h2>
          <div class="row wrap">
            {#if device === 'on'}
              <span class="badge ok">On for this device</span>
            {:else if device === 'unsupported'}
              <span class="muted small">This browser has no Web Push. On iOS, add the app to your home screen first.</span>
            {:else}
              <button class="btn primary" type="button" disabled={deviceBusy} onclick={enableDevice}><Icon name="bell" size={18} /> Enable on this device</button>
            {/if}
            {#if device === 'on'}<button class="btn small" type="button" disabled={testing} onclick={sendTest}>Send a test</button>{/if}
          </div>
          {#if prefs}
            <ul class="toggles">
              {#each Object.keys(NOTIFY_LABEL) as NotifyEvent[] as ev (ev)}
                <li>
                  <label>
                    <span class="grow">{NOTIFY_LABEL[ev]}</span>
                    <input type="checkbox" checked={isOn(ev)} onchange={() => toggle(ev)} />
                  </label>
                </li>
              {/each}
            </ul>
          {/if}
        </section>
      {:else}
        <section class="panel">
          <h2>Appearance</h2>
          <Chips
            label="Theme"
            options={[
              { value: 'system', label: 'System' },
              { value: 'light', label: 'Light' },
              { value: 'dark', label: 'Dark' },
            ]}
            value={theme}
            onchange={(t) => {
              theme = t;
              applyTheme(t);
            }} />
        </section>
      {/if}
    </div>
  </div>
</div>

{#if toDelete}
  {@const p = toDelete}
  <DeleteProjectSheet bind:open={deleteOpen} project={p} ondeleted={() => deleted(p)} />
{/if}

<style>
  .tabs {
    display: flex;
    gap: 0;
    overflow-x: auto;
    scrollbar-width: none;
    border-bottom: 1px solid var(--line);
    position: sticky;
    top: var(--topbar-h);
    background: var(--bg);
    z-index: 3;
    margin: -8px -16px 0;
    padding: 0 4px;
  }
  .tabs a {
    flex: none;
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 44px;
    padding: 0 6px;
    color: var(--ink-2);
    text-decoration: none;
    font-weight: 500;
    font-size: 0.9rem;
    border-bottom: 2px solid transparent;
    margin-bottom: -1px;
  }
  .tabs a.on {
    color: var(--ink);
    border-bottom-color: var(--ink);
  }
  .panes {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 16px;
    margin-top: 16px;
  }
  .hint {
    display: none;
  }
  /* Phones: tight enough that the last tab shows at the edge of a 360px screen, so the row is seen to scroll. */
  @media (max-width: 599px) {
    .tabs a {
      padding: 0 5px;
      font-size: 0.86rem;
    }
  }
  @media (min-width: 600px) {
    .tabs {
      padding: 0 10px;
    }
  }
  /* Wide screens: the tabs become a list on the left, the open tab on the right. */
  @media (min-width: 900px) {
    .page.settings {
      max-width: 1080px;
      padding-inline: 32px;
    }
    .layout {
      display: grid;
      grid-template-columns: 220px minmax(0, 1fr);
      gap: 24px;
      align-items: start;
    }
    .panes {
      margin-top: 0;
    }
    .tabs {
      flex-direction: column;
      gap: 2px;
      margin: 0;
      padding: 0;
      border-bottom: 0;
      top: calc(var(--topbar-h) + 16px);
      background: none;
    }
    .tabs a {
      height: auto;
      padding: 10px 12px;
      border-bottom: 0;
      margin: 0;
      border-radius: var(--r-m);
      justify-content: space-between;
    }
    .tabs a.on {
      background: var(--surface);
      box-shadow: var(--shadow-card);
    }
    .label {
      display: grid;
      gap: 2px;
    }
    .hint {
      display: block;
      font-weight: 400;
      font-size: 0.78rem;
      color: var(--muted);
    }
  }
  .mark {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: var(--attention);
  }
  .mark.bad {
    background: var(--bad);
  }
  .tokens {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 2px;
  }
  .tokens > li {
    display: flex;
    align-items: flex-start;
    gap: 10px;
    padding: 8px 0;
    border-bottom: 1px solid var(--line);
  }
  .tokens .badge {
    margin-left: 6px;
  }
  .repos {
    margin: 4px 0 0;
    padding-left: 18px;
  }
  .accounts {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 2px;
  }
  .accounts li {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 0;
    border-bottom: 1px solid var(--line);
  }
  .prio {
    width: 24px;
    height: 24px;
    border-radius: 50%;
    background: var(--sunken);
    display: grid;
    place-items: center;
    font-size: 0.78rem;
    font-weight: 600;
    flex: none;
  }
  .ops {
    display: flex;
  }
  .ops .icon-btn {
    width: 36px;
  }
  .ops .icon-btn:disabled {
    opacity: 0.3;
  }
  .meter {
    display: block;
    height: 4px;
    border-radius: 2px;
    background: var(--sunken);
    margin-top: 4px;
    overflow: hidden;
  }
  .meter span {
    display: block;
    height: 100%;
    background: var(--ok);
  }
  .meter span.warn {
    background: var(--attention);
  }
  .meter span.bad {
    background: var(--bad);
  }
  p.bad {
    color: var(--bad);
  }
  p.warn {
    color: var(--attention-ink);
  }
  .add {
    display: grid;
    gap: 10px;
    padding-top: 6px;
  }
  .add .btn {
    justify-self: start;
  }
  form.panel > .btn {
    justify-self: start;
  }
  .steps {
    margin: 0;
    padding-left: 1.2em;
    display: grid;
    gap: 4px;
  }
  .link {
    border: 0;
    background: none;
    padding: 0 0 0 6px;
    color: var(--primary);
    font-size: inherit;
    cursor: pointer;
    text-decoration: underline;
  }
  .grid3 {
    display: grid;
    gap: 10px;
  }
  .timeout {
    display: flex;
    align-items: end;
    gap: 10px;
    margin-bottom: 10px;
  }
  .timeout .field {
    flex: 1;
    min-width: 0;
  }
  @media (min-width: 600px) {
    .link {
    border: 0;
    background: none;
    padding: 0 0 0 6px;
    color: var(--primary);
    font-size: inherit;
    cursor: pointer;
    text-decoration: underline;
  }
  .grid3 {
      grid-template-columns: repeat(2, 1fr);
    }
  }
  .toggles {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .toggles label {
    display: flex;
    align-items: center;
    gap: 10px;
    min-height: 48px;
    border-bottom: 1px solid var(--line);
    cursor: pointer;
  }
  .wf-path {
    display: block;
    overflow-wrap: anywhere;
  }
  .toggles li:last-child label {
    border-bottom: 0;
  }
  .toggles input {
    width: 22px;
    height: 22px;
    accent-color: var(--primary);
  }
</style>
