// Global app state loaded from /api/state.

import { api, onUnauthorized, subscribe } from './api';
import { dropPairing } from './pairing';
import { errorText } from './format';
import { NO_SAMPLE } from './system';
import { agentModelLabel } from './models';
import type { AgentKind, AppState, Project } from './types';
import type { StatusCounts } from './waiting';

/** One agent harness the user can pick, with its models and effort levels. */
export interface AgentInfo {
  kind: AgentKind;
  label: string;
  /** Model values; the Model picker groups and labels them. */
  models: string[];
  efforts: string[];
}

const AGENT_LABEL: Record<string, string> = { claude: 'Claude', pi: 'Pi', fake: 'Fake' };

class App {
  state = $state<AppState | null>(null);
  error = $state<string | null>(null);
  /** The server wants this browser to sign in with the login token. */
  needsLogin = $state(false);
  /** Where the login token is on the server, for the sign-in screen. */
  loginTokenFile = $state('');

  constructor() {
    onUnauthorized((e) => {
      this.needsLogin = true;
      this.loginTokenFile = e.loginTokenFile ?? '';
    });
  }

  async login(token: string): Promise<void> {
    await api.login(token);
    this.needsLogin = false;
    await this.load();
  }
  /** The ticket Create & start just made, for the board to show once; the board clears it. */
  startedTicket: number | undefined;
  toast = $state<{ text: string; kind: 'ok' | 'error'; action?: { label: string; run: () => void } } | null>(null);
  #toastTimer: ReturnType<typeof setTimeout> | undefined;

  async load(): Promise<void> {
    try {
      const st = await api.state();
      // Go encodes empty slices as null.
      st.projects ??= [];
      st.accounts ??= [];
      st.models ??= {};
      st.efforts ??= {};
      st.waiting ??= {};
      st.system ??= NO_SAMPLE;
      st.working ??= [];
      this.state = st;
      this.error = null;
      dropPairing(); // signed in already: a pairing token is not needed
      // Only once signed in: a stream opened before is refused, and the
      // shared connection waits seconds to retry, losing the events between.
      this.watch();
    } catch (e) {
      if (!this.needsLogin) this.error = errorText(e);
    }
  }

  #watching = false;
  #reload: ReturnType<typeof setTimeout> | undefined;
  #refreshes = 0;
  /**
   * Keeps the waiting counts, the working list and the server load live:
   * refetches the counts and the list when any board changes or a run
   * pauses, resumes or ends, takes each new load reading as it comes, and
   * refetches all three when the app comes back to the screen (events sent
   * while a phone slept are lost). With them comes the name of each project
   * and its repository, which follows a rename on GitHub. Only these are
   * replaced, so forms derived from the rest of the state (Settings) keep
   * what the user is typing.
   */
  watch(): void {
    if (this.#watching) return;
    this.#watching = true;
    const soon = () => {
      clearTimeout(this.#reload);
      this.#reload = setTimeout(() => void this.#refreshWaiting(), 400);
    };
    subscribe((ev) => {
      if (ev.type === 'board' || ev.type === 'ticket' || ev.type === 'run') soon();
      else if (ev.type === 'system' && this.state) this.state.system = ev.data;
      else if (ev.type === 'projects') this.dropProject(ev.projectId);
    });
    document.addEventListener('visibilitychange', () => {
      if (document.visibilityState === 'visible') soon();
    });
  }

  async #refreshWaiting(): Promise<void> {
    const n = ++this.#refreshes;
    try {
      const st = await api.state();
      // A later refresh started meanwhile: its answer is the newer one.
      if (n === this.#refreshes && this.state) {
        this.state.waiting = st.waiting ?? {};
        this.state.working = st.working ?? [];
        this.state.system = st.system ?? NO_SAMPLE;
        for (const { id, name, repo } of st.projects ?? []) {
          const p = this.project(id);
          if (p) Object.assign(p, { name, repo });
        }
      }
    } catch {
      // The next change or load tries again; the counts stay as they were.
    }
  }

  /** A project's waiting-on-you counts. */
  waiting(projectId: number): StatusCounts {
    return this.state?.waiting[projectId] ?? {};
  }

  /** Projects deleted while the app was open; a screen showing one leaves it. */
  deleted = $state<number[]>([]);

  /** Forgets a deleted project (this device deleted it, or another one did). */
  dropProject(id: number): void {
    if (!this.deleted.includes(id)) this.deleted.push(id);
    if (!this.state) return;
    this.state.projects = this.state.projects.filter((p) => p.id !== id);
    delete this.state.waiting[id];
    this.state.working = this.state.working.filter((w) => w.projectId !== id);
  }

  project(id: number): Project | undefined {
    return this.state?.projects.find((p) => p.id === id);
  }

  agents = $derived.by((): AgentInfo[] => {
    const st = this.state;
    if (!st) return [];
    return (Object.keys(st.models) as AgentKind[]).map((kind) => ({
      kind,
      label: AGENT_LABEL[kind] ?? kind,
      models: st.models[kind] ?? [],
      efforts: st.efforts[kind] ?? [],
    }));
  });

  agent(kind: AgentKind): AgentInfo | undefined {
    return this.agents.find((a) => a.kind === kind);
  }

  modelLabel(kind: AgentKind, model: string): string {
    return agentModelLabel(kind, model);
  }

  notify(text: string, kind: 'ok' | 'error' = 'ok', action?: { label: string; run: () => void }): void {
    this.toast = { text, kind, action };
    clearTimeout(this.#toastTimer);
    this.#toastTimer = setTimeout(() => (this.toast = null), action ? 8000 : kind === 'error' ? 6000 : 2600);
  }

  /** Runs an action, toasting its error. Returns undefined on failure. */
  async attempt<T>(fn: () => Promise<T>, ok?: string): Promise<T | undefined> {
    try {
      const r = await fn();
      if (ok) this.notify(ok);
      return r;
    } catch (e) {
      this.notify(errorText(e), 'error');
      return undefined;
    }
  }
}

export const app = new App();
