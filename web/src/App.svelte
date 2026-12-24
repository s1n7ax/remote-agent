<script lang="ts">
  import { onMount } from 'svelte';
  import Icon from './components/Icon.svelte';
  import MoreSheet, { type NavItem } from './components/MoreSheet.svelte';
  import ProjectSwitcher from './components/ProjectSwitcher.svelte';
  import ReadAloud from './components/ReadAloud.svelte';
  import SystemStats from './components/SystemStats.svelte';
  import WaitingCounts from './components/WaitingCounts.svelte';
  import WorkingNow from './components/WorkingNow.svelte';
  import { waitingElsewhere } from './lib/waiting';
  import { app } from './lib/app.svelte';
  import { outbox } from './lib/outbox.svelte';
  import { href, router } from './lib/router.svelte';
  import Backlog from './views/Backlog.svelte';
  import Board from './views/Board.svelte';
  import Manager from './views/Manager.svelte';
  import Schedules from './views/Schedules.svelte';
  import Settings from './views/Settings.svelte';
  import Ticket from './views/Ticket.svelte';
  import Login from './views/Login.svelte';

  const LAST = 'ra-project';
  let switching = $state(false);
  let switcher = $state<ReturnType<typeof ProjectSwitcher>>();

  /** Opens the Projects sheet on Add project's or New project's form. */
  function switchTo(form: 'add' | 'new') {
    switching = true;
    void (form === 'add' ? switcher?.startAdd() : switcher?.startNew());
  }
  const route = $derived(router.route);
  let lastProject = $state<number | null>(readLast());

  function readLast(): number | null {
    try {
      const v = localStorage.getItem(LAST);
      return v ? +v : null;
    } catch {
      return null;
    }
  }

  const projectId = $derived('projectId' in route ? route.projectId : lastProject);
  const project = $derived(projectId !== null ? app.project(projectId) : undefined);
  const fallback = $derived(project ?? app.state?.projects[0]);

  $effect(() => {
    if ('projectId' in route) {
      lastProject = route.projectId;
      try {
        localStorage.setItem(LAST, String(route.projectId));
      } catch {
        // storage unavailable
      }
    }
  });

  $effect(() => {
    if (route.name === 'home' && app.state) {
      if (fallback) router.go({ name: 'board', projectId: fallback.id }, true);
      else switching = true;
    }
  });

  onMount(() => {
    app.load();
  });

  $effect(() => {
    if (app.state) outbox.start();
  });

  // The project on screen was deleted (here or on another device): go to
  // another project's board, or the empty "add a project" state.
  $effect(() => {
    if ('projectId' in route && app.deleted.includes(route.projectId)) router.go({ name: 'home' }, true);
  });

  // A project added elsewhere (another device, the API) is not in the loaded
  // state yet: reload once per unknown id before showing "not found".
  let reloadedFor = -1;
  $effect(() => {
    if (app.state && projectId !== null && !project && reloadedFor !== projectId) {
      reloadedFor = projectId;
      app.load();
    }
  });

  // New screen starts at the top; switching tabs inside a ticket or Settings keeps the scroll position. A skill or file opened in Settings is a new screen; a conversation getting its id is not.
  const screenKey = $derived(
    route.name === 'ticket' ? `ticket/${route.ticketId}` : route.name === 'settings' ? href({ ...route, tab: undefined }) : route.name === 'manager' ? outbox.screen(route) : JSON.stringify(route),
  );
  $effect(() => {
    void screenKey;
    window.scrollTo(0, 0);
  });

  const nav = $derived(
    fallback
      ? [
          { name: 'board', label: 'Board', icon: 'board', link: href({ name: 'board', projectId: fallback.id }), on: route.name === 'board' || route.name === 'ticket' },
          { name: 'manager', label: 'Manager', icon: 'chat', link: href({ name: 'manager', projectId: fallback.id }), on: route.name === 'manager' },
          { name: 'backlog', label: 'Backlog', icon: 'backlog', link: href({ name: 'backlog', projectId: fallback.id }), on: route.name === 'backlog' },
          { name: 'schedules', label: 'Jobs', icon: 'clock', link: href({ name: 'schedules', projectId: fallback.id }), on: route.name === 'schedules' },
          { name: 'settings', label: 'Settings', icon: 'settings', link: href({ name: 'settings' }), on: route.name === 'settings' },
        ]
      : [],
  ) as NavItem[];
  // Phones: a floating pill with Board and Manager; the rest sit behind the dots.
  const primary = $derived(nav.filter((n) => n.name === 'board' || n.name === 'manager'));
  const secondary = $derived(nav.filter((n) => n.name !== 'board' && n.name !== 'manager'));
  let more = $state(false);

  // Waiting on you in every project but the one on screen: its board shows its own.
  const elsewhere = $derived(waitingElsewhere(app.state, fallback?.id));
</script>

<header class="topbar">
  <button class="switcher" type="button" onclick={() => (switching = true)} aria-haspopup="dialog">
    <span class="mark" aria-hidden="true"></span>
    <span class="pname">{fallback?.name ?? 'Sprintmind'}</span>
    <Icon name="chevron" size={16} />
    <span class="elsewhere" title="Waiting on you in other projects"><WaitingCounts counts={elsewhere} compact /></span>
  </button>
  {#if app.state}<SystemStats sample={app.state.system} /><WorkingNow working={app.state.working} />{/if}
  <nav class="topnav" aria-label="Main">
    {#each nav as n (n.name)}
      <a class={{ on: n.on }} href={n.link} aria-current={n.on ? 'page' : undefined}>{n.label}</a>
    {/each}
  </nav>
</header>

<main>
  {#if app.needsLogin}
    <Login />
  {:else if app.error && !app.state}
    <div class="page">
      <div class="empty">
        <p>Could not reach the server: {app.error}</p>
        <button class="btn" type="button" onclick={() => app.load()}>Try again</button>
      </div>
    </div>
  {:else if !app.state}
    <div class="page"><p class="muted">Loading…</p></div>
  {:else if route.name === 'settings'}
    <Settings tab={route.tab} project={fallback} skill={route.skill} file={route.file} />
  {:else if 'projectId' in route && !project}
    <div class="page"><div class="empty"><p>Project not found.</p><button class="btn" type="button" onclick={() => (switching = true)}>Pick a project</button></div></div>
  {:else if project && route.name === 'board'}
    <Board {project} />
  {:else if project && route.name === 'backlog'}
    <Backlog {project} />
  {:else if project && route.name === 'ticket'}
    {#key route.ticketId}<Ticket {project} ticketId={route.ticketId} tab={route.tab} />{/key}
  {:else if project && route.name === 'schedules'}
    <Schedules {project} />
  {:else if project && route.name === 'manager'}
    <Manager {project} conversationId={route.conversationId} conversationKey={route.conversationKey} />
  {:else if !app.state.projects.length}
    <div class="page">
      <div class="empty">
        <p>No projects yet.</p>
        <div class="row">
          <button class="btn" type="button" onclick={() => switchTo('add')}>Add project</button>
          <button class="btn primary" type="button" onclick={() => switchTo('new')}>New project</button>
        </div>
      </div>
    </div>
  {/if}
</main>

{#if nav.length}
  {@const cur = secondary.find((n) => n.on)}
  <nav class="bottomnav" aria-label="Main">
    {#each primary as n (n.name)}
      <a class={{ on: n.on }} href={n.link} aria-current={n.on ? 'page' : undefined}><Icon name={n.icon} size={22} /><span>{n.label}</span></a>
    {/each}
    <button class={['dots', { on: !!cur }]} type="button" onclick={() => (more = true)} aria-haspopup="dialog" aria-label={cur ? `More (${cur.label})` : 'More'}
      ><Icon name={cur?.icon ?? 'more'} size={22} /></button>
  </nav>
{/if}
<MoreSheet bind:open={more} items={secondary} />

{#if app.state}<ProjectSwitcher bind:this={switcher} bind:open={switching} current={fallback} />{/if}

<ReadAloud />

{#if app.toast}
  <div class="toast {app.toast.kind}" role={app.toast.kind === 'error' ? 'alert' : 'status'}>
    {app.toast.text}
    {#if app.toast.action}
      <button
        class="toast-action"
        type="button"
        onclick={() => {
          // Take the action before clearing the toast it belongs to.
          const run = app.toast?.action?.run;
          app.toast = null;
          run?.();
        }}>{app.toast.action.label}</button>
    {/if}
  </div>
{/if}

<style>
  .topbar {
    position: sticky;
    top: 0;
    z-index: 10;
    height: var(--topbar-h);
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 0 8px;
    background: var(--surface);
    border-bottom: 1px solid var(--line);
  }
  .switcher {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    height: 40px;
    padding: 0 10px;
    border: 0;
    border-radius: var(--r-m);
    background: transparent;
    font-weight: 600;
    font-size: 1rem;
    cursor: pointer;
    min-width: 0;
    /* Phones: the project name gives way to the server load. */
    flex: 0 1 auto;
  }
  .switcher > :global(svg) {
    flex: none;
  }
  .elsewhere {
    display: inline-flex;
    margin-left: 2px;
  }
  .pname {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .mark {
    width: 18px;
    height: 18px;
    border-radius: 5px;
    flex: none;
    background:
      linear-gradient(90deg, var(--lamp-needs_input) 0 33%, var(--lamp-working) 33% 66%, var(--lamp-in_review) 66%) bottom / 100% 5px no-repeat,
      var(--ink);
  }
  .topnav {
    display: none;
    gap: 4px;
  }
  .topnav a {
    padding: 8px 12px;
    border-radius: var(--r-m);
    color: var(--ink-2);
    text-decoration: none;
    font-weight: 500;
  }
  .topnav a.on {
    background: var(--sunken);
    color: var(--ink);
  }
  .bottomnav {
    position: fixed;
    /* centred, and never wider than the screen */
    left: 0;
    right: 0;
    bottom: calc(10px + var(--safe-b));
    width: max-content;
    max-width: calc(100% - 16px);
    margin: 0 auto;
    z-index: 10;
    display: flex;
    gap: 4px;
    padding: 5px;
    border-radius: 999px;
    background: var(--surface);
    border: 1px solid var(--line);
    box-shadow: 0 6px 24px rgb(10 16 26 / 22%);
  }
  .bottomnav a,
  .bottomnav button {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 8px;
    height: 48px;
    padding: 0 20px;
    margin: 0;
    border: 0;
    border-radius: 999px;
    background: none;
    color: var(--ink-2);
    text-decoration: none;
    font: inherit;
    font-size: 0.9rem; /* ~16px on phones */
    font-weight: 500;
    cursor: pointer;
  }
  .bottomnav .dots {
    width: 48px;
    padding: 0;
  }
  .bottomnav .on {
    background: var(--primary);
    color: var(--primary-ink);
    font-weight: 600;
  }
  .toast {
    position: fixed;
    left: 16px;
    right: 16px;
    bottom: calc(var(--nav-h) + var(--safe-b) + 80px);
    z-index: 50;
    max-width: 480px;
    margin: 0 auto;
    padding: 12px 16px;
    border-radius: var(--r-m);
    background: var(--ink);
    color: var(--bg);
    font-size: 0.9rem;
    box-shadow: var(--shadow-sheet);
  }
  .toast-action {
    margin-left: 12px;
    background: none;
    border: 0;
    color: inherit;
    font: inherit;
    font-weight: 600;
    text-decoration: underline;
    cursor: pointer;
    pointer-events: auto;
  }
  .toast.error {
    background: var(--bad);
    color: #fff;
  }
  @media (min-width: 900px) {
    .topbar {
      gap: 16px;
      padding: 0 16px;
    }
    .topnav {
      display: flex;
    }
    .bottomnav {
      display: none;
    }
    .toast {
      bottom: 24px;
    }
  }
</style>
