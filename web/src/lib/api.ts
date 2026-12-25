// Typed client for the Sprintmind HTTP API (docs/architecture.md).

import type {
  CIWorkflow,
  Account,
  Answer,
  AnswerResult,
  AppState,
  BenchmarkResult,
  Board,
  ChatGPTSignIn,
  Conversation,
  ConversationDetail,
  ConversationInput,
  DeleteSummary,
  GitHubRepoGroup,
  GitHubToken,
  GitHubView,
  ManagerView,
  AddedMcpServer,
  McpServerInput,
  McpServerList,
  NewProjectInput,
  NewProjectResult,
  NotificationPrefs,
  PreviewInfo,
  Project,
  ProjectInput,
  RunEvent,
  Schedule,
  ScheduleInput,
  ServerEvent,
  Settings,
  SettingsPatch,
  SkillImport,
  SkillKind,
  SkillSummary,
  SkillsStatus,
  Ticket,
  TicketDraft,
  TicketDetail,
  TicketImage,
  TicketInput,
  TicketLink,
  TicketPatch,
  LinkKind,
} from './types';

/** An HTTP error from the API; `message` is the server's `error` field when present. */
export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
    /** Where the login token is on the server, when the request was refused for want of a sign-in. */
    readonly loginTokenFile?: string,
    /** Names the kind of error where the app treats it specially: "run_ended" for a message to a run that is over. */
    readonly code?: string,
  ) {
    super(message);
    this.name = 'ApiError';
  }
}

/** Performs one request and returns the decoded JSON body (undefined for 204). */
export type Transport = (method: string, path: string, body?: unknown) => Promise<unknown>;

export const fetchTransport: Transport = async (method, path, body) => {
  const headers: Record<string, string> = {};
  // The server rejects state-changing /api requests without this header (CSRF guard).
  if (method !== 'GET' && method !== 'HEAD') headers['X-Requested-With'] = 'sprintmind';
  // FormData sets its own multipart Content-Type with the boundary.
  const form = body instanceof FormData;
  if (body !== undefined && !form) headers['Content-Type'] = 'application/json';
  const res = await fetch(path, {
    method,
    headers,
    body: body === undefined ? undefined : form ? body : JSON.stringify(body),
    credentials: 'same-origin',
  });
  if (!res.ok) {
    let msg = `${res.status} ${res.statusText}`;
    let loginTokenFile: string | undefined;
    let code: string | undefined;
    try {
      const j = (await res.json()) as { error?: string; loginTokenFile?: string; code?: string };
      if (j.error) msg = j.error;
      loginTokenFile = j.loginTokenFile;
      code = j.code;
    } catch {
      // body is not JSON; keep the status line
    }
    throw new ApiError(res.status, msg, loginTokenFile, code);
  }
  if (res.status === 204) return undefined;
  const text = await res.text();
  return text ? JSON.parse(text) : undefined;
};

let transport: Transport = fetchTransport;
let unauthorized: (e: ApiError) => void = () => {};

/** Registers what happens when the server asks the browser to sign in. */
export function onUnauthorized(f: (e: ApiError) => void): void {
  unauthorized = f;
}

/** Replaces the transport (mock mode, tests). */
export function setTransport(t: Transport): void {
  transport = t;
}

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  try {
    return (await rawCall(method, path, body)) as T;
  } catch (e) {
    if (e instanceof ApiError && e.status === 401 && path !== '/api/login') unauthorized(e);
    throw e;
  }
}

function rawCall<T>(method: string, path: string, body?: unknown): Promise<T> {
  return transport(method, path, body) as Promise<T>;
}

const e = encodeURIComponent;

/** Encodes a slash-separated path keeping the slashes. */
function encPath(p: string): string {
  return p.split('/').map(e).join('/');
}

type Done<K extends string> = Record<K, boolean>;

function imageForm(file: File): FormData {
  const f = new FormData();
  f.append('file', file, file.name);
  return f;
}

export const api = {
  state: () => call<AppState>('GET', '/api/state'),
  login: (token: string) => call<{ ok: boolean }>('POST', '/api/login', { token }),
  logout: () => call<{ ok: boolean }>('POST', '/api/logout'),

  // projects
  projects: () => call<Project[]>('GET', '/api/projects'),
  createProject: (p: ProjectInput) => call<Project>('POST', '/api/projects', p),
  updateProject: (id: number, p: Partial<ProjectInput>) => call<Project>('PATCH', `/api/projects/${id}`, p),
  deleteProject: (id: number) => call<Done<'deleted'>>('DELETE', `/api/projects/${id}`),
  deleteSummary: (id: number) => call<DeleteSummary>('GET', `/api/projects/${id}/delete-summary`),
  board: (projectId: number) => call<Board>('GET', `/api/projects/${projectId}/board`),
  ciWorkflows: (projectId: number) => call<{ workflows: CIWorkflow[] }>('GET', `/api/projects/${projectId}/ci-watch`),
  setCIWorkflow: (projectId: number, workflowId: number, watch: boolean) =>
    call<{ watch: boolean }>('PUT', `/api/projects/${projectId}/ci-watch/workflows/${workflowId}`, { watch }),

  // tickets
  createTicket: (projectId: number, t: TicketInput) => call<Ticket>('POST', `/api/projects/${projectId}/tickets`, t),
  ticket: (id: number) => call<TicketDetail>('GET', `/api/tickets/${id}`),
  patchTicket: (id: number, p: TicketPatch) => call<Ticket>('PATCH', `/api/tickets/${id}`, p),
  deleteTicket: (id: number) => call<Done<'deleted'>>('DELETE', `/api/tickets/${id}`),
  /** Stores an image for a ticket about to be created; pass the id in TicketInput.images. */
  uploadImage: (projectId: number, file: File) => call<{ id: string }>('POST', `/api/projects/${projectId}/uploads`, imageForm(file)),
  addImage: (ticketId: number, file: File) => call<TicketImage>('POST', `/api/tickets/${ticketId}/images`, imageForm(file)),
  removeImage: (ticketId: number, n: number) => call<Done<'removed'>>('DELETE', `/api/tickets/${ticketId}/images/${n}`),
  start: (id: number) => call<Ticket>('POST', `/api/tickets/${id}/start`),
  pause: (id: number) => call<Ticket>('POST', `/api/tickets/${id}/pause`),
  resume: (id: number) => call<Ticket>('POST', `/api/tickets/${id}/resume`),
  stop: (id: number) => call<Ticket>('POST', `/api/tickets/${id}/stop`),
  /** Ends a planned wait before its time. */
  continueNow: (id: number) => call<Ticket>('POST', `/api/tickets/${id}/continue`),
  retry: (id: number) => call<Ticket>('POST', `/api/tickets/${id}/retry`),
  reverify: (id: number) => call<Ticket>('POST', `/api/tickets/${id}/reverify`),
  wontDo: (id: number, reason: string) => call<Ticket>('POST', `/api/tickets/${id}/wont-do`, { reason }),
  /** Sends an In review ticket back to work; images are upload ids (uploadImage). */
  requestChanges: (id: number, note: string, images: string[]) =>
    call<Ticket>('POST', `/api/tickets/${id}/request-changes`, { note, images }),
  reopen: (id: number) => call<Ticket>('POST', `/api/tickets/${id}/reopen`),
  answer: (id: number, round: number, qid: string, a: Answer) =>
    call<AnswerResult>('PUT', `/api/tickets/${id}/rounds/${round}/answers/${e(qid)}`, a),
  addLink: (id: number, to: number, kind: LinkKind) =>
    call<{ links: TicketLink[] | null }>('POST', `/api/tickets/${id}/links`, { to, kind }),
  removeLink: (id: number, linkId: number) =>
    call<{ links: TicketLink[] | null }>('DELETE', `/api/tickets/${id}/links/${linkId}`),
  /** Rewinds the ticket to a submitted round: it reopens with its answers, later rounds and their work are discarded. */
  rewindRound: (id: number, round: number) => call<AnswerResult>('POST', `/api/tickets/${id}/rounds/${round}/rewind`),
  /** Completes a fully answered round: its answers lock and the next run starts. */
  submitRound: (id: number, round: number) => call<AnswerResult>('POST', `/api/tickets/${id}/rounds/${round}/submit`),
  /** Sends a message to run runId; key is the message's own, so sending it again is safe. */
  message: (id: number, runId: number, text: string, key: string) =>
    call<Done<'sent'>>('POST', `/api/tickets/${id}/message`, { runId, text, key }),
  /** Run log in ascending id order, `limit` events after event id `after`. */
  runEvents: (ticketId: number, runId: number, opts: { after?: number; limit?: number } = {}) => {
    const q = new URLSearchParams();
    if (opts.after) q.set('after', String(opts.after));
    q.set('limit', String(opts.limit ?? 500));
    return call<RunEvent[] | null>('GET', `/api/tickets/${ticketId}/runs/${runId}/events?${q}`);
  },
  startPreview: (ticketId: number, prototype: string) =>
    call<PreviewInfo>('POST', `/api/tickets/${ticketId}/preview`, { prototype }),
  stopPreview: () => call<Done<'stopped'>>('DELETE', '/api/preview'),

  // the Manager
  manager: (projectId: number) => call<ManagerView>('GET', `/api/projects/${projectId}/manager`),
  startConversation: (projectId: number, c: ConversationInput) => call<Ticket>('POST', `/api/projects/${projectId}/manager`, c),
  conversation: (id: number) => call<ConversationDetail>('GET', `/api/manager/${id}`),
  patchConversation: (id: number, p: Partial<Pick<ConversationInput, 'agent' | 'model' | 'effort'>>) => call<Conversation>('PATCH', `/api/manager/${id}`, p),
  deleteConversation: (id: number, forgetNotice = false) => call<Done<'deleted'>>('DELETE', `/api/manager/${id}${forgetNotice ? '?forgetNotice=true' : ''}`),
  deleteConversations: (projectId: number, ids: number[], forgetNotices: boolean) =>
    call<{ deleted: number }>('POST', `/api/projects/${projectId}/manager/delete`, { ids, forgetNotices }),
  askManager: (id: number, m: { text: string; key: string; ticketId?: number }) => call<Done<'sent'>>('POST', `/api/manager/${id}/messages`, m),
  stopManager: (id: number) => call<Done<'stopped'>>('POST', `/api/manager/${id}/stop`),
  /** Creates the draft's ticket, in Ready when start is set and in Backlog otherwise; again returns the same ticket. */
  createFromDraft: (id: number, draftId: number, start: boolean) =>
    call<TicketDraft>('POST', `/api/manager/${id}/drafts/${draftId}/create`, { start }),

  // github
  github: (projectId: number) => call<GitHubView>('GET', `/api/projects/${projectId}/github`),
  /** Merges with the repository's default method. */
  merge: (projectId: number, pr: number, sha?: string) =>
    call<Done<'merged'>>('POST', `/api/projects/${projectId}/pulls/${pr}/merge`, sha ? { sha } : {}),

  // schedules
  schedules: (projectId: number) => call<Schedule[]>('GET', `/api/projects/${projectId}/schedules`),
  createSchedule: (projectId: number, s: ScheduleInput) =>
    call<Schedule>('POST', `/api/projects/${projectId}/schedules`, s),
  updateSchedule: (id: number, s: Partial<ScheduleInput>) => call<Schedule>('PATCH', `/api/schedules/${id}`, s),
  deleteSchedule: (id: number) => call<Done<'deleted'>>('DELETE', `/api/schedules/${id}`),

  // accounts + settings
  accounts: () => call<Account[]>('GET', '/api/accounts'),
  addAccount: (label: string, token: string, priority = 0) =>
    call<Account>('POST', '/api/accounts', { label, token, priority }),
  patchAccount: (id: number, p: { label?: string; priority?: number; clearLimited?: boolean }) =>
    call<Account>('PATCH', `/api/accounts/${id}`, p),
  deleteAccount: (id: number) => call<Done<'deleted'>>('DELETE', `/api/accounts/${id}`),
  /** Starts adding a ChatGPT account, or (accountId) signing one in again. */
  chatgptSignIn: (accountId?: number) => call<ChatGPTSignIn>('POST', '/api/accounts/chatgpt/signin', accountId ? { accountId } : {}),
  /** Completes a ChatGPT sign-in with the address the browser landed on. */
  finishChatGPTSignIn: (id: string, address: string, label: string) =>
    call<Account>('POST', `/api/accounts/chatgpt/signin/${encodeURIComponent(id)}`, { address, label }),

  // GitHub tokens
  githubTokens: () => call<GitHubToken[]>('GET', '/api/github/tokens'),
  addGitHubToken: (token: string, label = '') => call<GitHubToken>('POST', '/api/github/tokens', { token, label }),
  deleteGitHubToken: (id: number) => call<Done<'deleted'>>('DELETE', `/api/github/tokens/${id}`),
  mcpServers: () => call<McpServerList>('GET', '/api/mcp/servers'),
  addMcpServer: (s: McpServerInput) => call<AddedMcpServer>('POST', '/api/mcp/servers', s),
  updateMcpServer: (name: string, s: McpServerInput) => call<AddedMcpServer>('PUT', `/api/mcp/servers/${encodeURIComponent(name)}`, s),
  deleteMcpServer: (name: string) => call<Done<'deleted'>>('DELETE', `/api/mcp/servers/${encodeURIComponent(name)}`),
  signInMcpServer: (name: string) => call<{ url: string; redirectUrl: string }>('POST', `/api/mcp/servers/${encodeURIComponent(name)}/sign-in`),
  githubRepos: () => call<GitHubRepoGroup[]>('GET', '/api/github/repos'),
  /** New project: creates the GitHub repository and puts it on the board. */
  newProject: (p: NewProjectInput) => call<NewProjectResult>('POST', '/api/github/repos', p),
  settings: () => call<Settings>('GET', '/api/settings'),
  updateSettings: (s: SettingsPatch) => call<Settings>('PUT', '/api/settings', s),

  // skills
  skills: () => call<SkillSummary[]>('GET', '/api/skills'),
  /** A file of a skill, of AGENTS.md, agents/ or commands/ when kind says so (name is then not used), or of an imported skill of the import id. */
  skillFile: (name: string, path: string, kind: SkillKind = 'skill', id = '') =>
    call<{ content: string }>(
      'GET',
      `/api/skills/${e(name)}/files/${encPath(path)}${kind === 'skill' ? '' : `?kind=${kind}`}${kind === 'imported' ? `&import=${e(id)}` : ''}`,
    ),
  skillsStatus: () => call<SkillsStatus>('GET', '/api/skills/status'),
  skillImports: () => call<SkillImport[]>('GET', '/api/skills/imports'),
  /** Fetches the URL and adds it; refused with the reason when it cannot be imported. */
  addSkillImport: (url: string) => call<SkillImport[]>('POST', '/api/skills/imports', { url }),
  /** Looks for newer commits (at most once a minute) and returns the imports. */
  checkSkillImports: () => call<SkillImport[]>('POST', '/api/skills/imports/check', {}),
  updateSkillImport: (id: string) => call<SkillImport[]>('POST', `/api/skills/imports/${e(id)}/update`, {}),
  removeSkillImport: (id: string) => call<SkillImport[]>('DELETE', `/api/skills/imports/${e(id)}`),
  /** Starts a background benchmark; poll benchmarkResults. */
  benchmark: (skills: string[] = []) => call<{ started: string[] }>('POST', '/api/skills/benchmark', { skills }),
  benchmarkResults: () => call<BenchmarkResult[] | null>('GET', '/api/skills/benchmark'),

  // notifications
  notifications: () => call<NotificationPrefs>('GET', '/api/notifications'),
  setNotifications: (prefs: Record<string, boolean>) => call<NotificationPrefs>('PUT', '/api/notifications', { prefs }),
  pushSubscribe: (sub: PushSubscriptionJSON) => call<Done<'subscribed'>>('POST', '/api/push/subscribe', sub),
  pushTest: () => call<Done<'sent'>>('POST', '/api/push/test', {}),
};

let artifactResolver = (id: string) => `/api/artifacts/${e(id)}`;

/** Replaces how artifact ids become URLs (mock mode). */
export function setArtifactResolver(f: (id: string) => string): void {
  artifactResolver = f;
}

/** URL of an artifact's bytes. */
export function artifactUrl(id: string): string {
  return artifactResolver(id);
}

export type EventSourceFactory = (onEvent: (ev: ServerEvent) => void) => () => void;

// Every named event the server sends: EventSource drops a name it has no
// listener for, so a kind missing here never reaches the app. The Record makes
// the compiler flag a ServerEvent kind left out.
const eventKinds = Object.keys({
  ticket: true,
  run: true,
  run_event: true,
  board: true,
  links: true,
  conversation: true,
  draft: true,
  projects: true,
  system: true,
} satisfies Record<ServerEvent['type'], true>) as ServerEvent['type'][];

/** Subscribes to /api/events; returns an unsubscribe function. EventSource reconnects by itself. */
export const sseEvents: EventSourceFactory = (onEvent) => {
  let es: EventSource;
  let retry: ReturnType<typeof setTimeout> | undefined;
  let closed = false;
  const handler = (type: ServerEvent['type']) => (m: MessageEvent<string>) => {
    try {
      onEvent({ ...JSON.parse(m.data), type } as ServerEvent);
    } catch {
      // ignore malformed events
    }
  };
  const open = () => {
    es = new EventSource('/api/events');
    for (const k of eventKinds) es.addEventListener(k, handler(k));
    // EventSource retries network errors itself but gives up on an HTTP error
    // (e.g. 401 before signing in); try again a little later.
    es.onerror = () => {
      if (es.readyState === EventSource.CLOSED && !closed) retry = setTimeout(open, 5000);
    };
  };
  open();
  return () => {
    closed = true;
    clearTimeout(retry);
    es.close();
  };
};

let events: EventSourceFactory = sseEvents;
const listeners = new Set<(ev: ServerEvent) => void>();
let close: (() => void) | null = null;

/** Replaces the live-event source (mock mode, tests). */
export function setEventSource(f: EventSourceFactory): void {
  close?.();
  close = null;
  events = f;
  if (listeners.size) close = events(dispatch);
}

function dispatch(ev: ServerEvent): void {
  for (const l of listeners) l(ev);
}

/** Subscribes to live server events over one shared connection; returns an unsubscribe function. */
export function subscribe(onEvent: (ev: ServerEvent) => void): () => void {
  listeners.add(onEvent);
  if (!close) close = events(dispatch);
  return () => {
    listeners.delete(onEvent);
    if (!listeners.size && close) {
      close();
      close = null;
    }
  };
}
