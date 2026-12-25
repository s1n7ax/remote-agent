// Types mirroring internal/domain/domain.go JSON, plus the API envelopes the
// frontend relies on. Times are RFC 3339 strings.

export type Status =
  | 'backlog'
  | 'needs_input'
  | 'ready'
  | 'working'
  | 'waiting'
  | 'in_review'
  | 'done'
  | 'failed';

export const STATUSES: Status[] = [
  'backlog',
  'needs_input',
  'ready',
  'working',
  'waiting',
  'in_review',
  'done',
  'failed',
];

/** The board's columns: every status but backlog, whose tickets are on the Backlog tab. */
export const BOARD_STATUSES = STATUSES.filter((s) => s !== 'backlog');

export const STATUS_LABEL: Record<Status, string> = {
  backlog: 'Backlog',
  needs_input: 'Needs input',
  ready: 'Ready',
  working: 'Working',
  waiting: 'Waiting',
  in_review: 'In review',
  done: 'Done',
  failed: 'Failed',
};

/** The statuses where nothing moves until the user acts. */
export type WaitingStatus = 'needs_input' | 'in_review' | 'failed';
export const WAITING_STATUSES: WaitingStatus[] = ['needs_input', 'in_review', 'failed'];

export type Stage = 'explore' | 'design' | 'build' | 'ci' | 'fix' | 'verify' | 'merged' | 'job' | 'manager' | 'check';
/** `manager` is a Manager conversation: never on the board. */
export type Kind = 'ticket' | 'job' | 'manager';
export type AgentKind = 'claude' | 'pi' | 'fake';

export interface Project {
  id: number;
  name: string;
  repo: string;
  defaultBranch: string;
  agent: AgentKind;
  model: string;
  effort: string;
  /** Minutes a run may take; 0 uses the server default. */
  runTimeoutMinutes: number;
  /** The Manager's proactive board checks, every managerCheckHours hours. */
  managerChecks: boolean;
  managerCheckHours: number;
  /** CI watch: the app opens a CI-failure ticket when a watched workflow fails on the default branch. */
  ciWatch: boolean;
  createdAt: string;
}

export interface Ticket {
  id: number;
  projectId: number;
  kind: Kind;
  title: string;
  idea: string;
  status: Status;
  stage: Stage;
  agent: AgentKind;
  model: string;
  effort: string;
  prototypes: boolean;
  issue?: number;
  branch?: string;
  pr?: number;
  verifiedSha?: string;
  requirement?: string;
  decisions?: string;
  statusNote?: string;
  startAt?: string;
  waitUntil?: string;
  /** The last planned wait of the current stage, with the handover note; absent when it has none. */
  plannedWait?: PlannedWait;
  /** Set while the ticket waits for plannedWait's time, not for a usage limit or CI. */
  inPlannedWait?: boolean;
  /** When the ticket entered Ready; absent outside Ready. */
  queuedAt?: string;
  /** Why a ticket in Ready has not started yet; absent once its run starts. */
  wait?: WaitReason;
  fixRounds: number;
  spendUsd: number;
  spendCapUsd: number;
  jobPrompt?: string;
  /** Set while the ticket is closed as won't do (status done, stage kept). */
  wontDoAt?: string;
  wontDoReason?: string;
  wontDoClosedIssue?: boolean;
  wontDoClosedPr?: boolean;
  /** Set on a Manager conversation a notice opened. */
  noticeKey?: string;
  /** What created the ticket: `ci_watch` for a CI-failure ticket; absent for the user's. */
  origin?: 'ci_watch';
  /** The GitHub Actions workflow a CI-failure ticket was opened for. */
  ciWorkflowId?: number;
  /** The PR head the current fix started from. */
  fixHeadSha?: string;
  /** The loop guard's count: runs of loopStage in a row with the PR head at loopHead. */
  loopStage?: Stage;
  loopHead?: string;
  loopRuns?: number;
  createdAt: string;
  updatedAt: string;
}

/** A pause between two runs of a stage that the agent asked for, and what it left the next run. */
export interface PlannedWait {
  id: number;
  ticketId: number;
  runId: number;
  stage: Stage;
  reason: string;
  done: number;
  total?: number;
  /** What done and total count, e.g. songs. */
  unit?: string;
  /** The handover note, markdown. */
  handover: string;
  /** Absent when the ticket continued straight away. */
  continueAt?: string;
  createdAt: string;
}

/** The first thing stopping a queued ticket's run, and since when it has waited. */
export interface WaitReason {
  text: string;
  since: string;
}

/** How a linked ticket relates to the ticket it is seen from. */
export type LinkKind = 'depends_on' | 'blocks' | 'related';

export const LINK_LABEL: Record<LinkKind, string> = {
  depends_on: 'Depends on',
  blocks: 'Blocks',
  related: 'Related to',
};

/** One link as seen from one of its tickets; the fields describe the other ticket. */
export interface TicketLink {
  id: number;
  kind: LinkKind;
  ticketId: number;
  title: string;
  issue?: number;
  status?: Status; // absent once deleted
  statusNote?: string;
  deleted?: boolean;
  /** The other ticket is closed as won't do (done, but never merged). */
  wontDo?: boolean;
}

/** A Manager conversation (a hidden ticket of kind `manager`). */
export interface Conversation extends Ticket {
  /** A reply is running. */
  answering: boolean;
  /** It holds a Notice the board checks still remember; deleting it can forget the Notice. */
  holdsNotice?: boolean;
  /** When its last message was sent (see the glossary); only the Manager list sets it. */
  lastMessageAt?: string;
  /** What the device that opened it called it before it existed; only the Manager list sets it. */
  key?: string;
}

export interface ManagerView {
  conversations: Conversation[];
  checks: { on: boolean; hours: number; nextAt?: string };
}

export interface ConversationDetail {
  conversation: Conversation;
  /** Every log line of the conversation's runs, oldest first. */
  events: RunEvent[];
  /** The tickets the Manager drafted, oldest first. */
  drafts: TicketDraft[];
}

/** A ticket the Manager drafted; nothing exists until the user creates it. */
export interface TicketDraft {
  id: number;
  conversationId: number;
  title: string;
  idea: string;
  /** Empty: the project's default. */
  agent?: AgentKind;
  model?: string;
  effort?: string;
  prototypes: boolean;
  /** The ticket it became. */
  ticketId?: number;
  /** The draft the Manager redid it as; it can no longer be created. */
  replacedBy?: number;
  /** Why the last Create failed. */
  error?: string;
  createdAt: string;
  /** Its links as seen from it: its own and the ones other drafts have to it. */
  links?: DraftLink[];
}

/**
 * One link of a ticket draft; the fields describe the other end: a ticket
 * (ticketId), or a draft of the conversation that is not a ticket yet (draftId).
 */
export interface DraftLink {
  kind: LinkKind;
  ticketId?: number;
  draftId?: number;
  title: string;
  issue?: number;
  status?: Status;
  /** The linked ticket was deleted; creating the draft fails until the Manager redoes it. */
  deleted?: boolean;
}

export interface ConversationInput {
  text: string;
  /** The ticket on screen while asking. */
  ticketId?: number;
  agent: AgentKind;
  model: string;
  effort: string;
  /** The message's own key: sending it again is safe. */
  key: string;
  /** Names the conversation until it has an id: messages with the same one share a conversation. */
  conversationKey: string;
}

export type QuestionKind = 'single' | 'multi' | 'text' | 'confirm';

export interface Preview {
  markdown?: string;
  image?: string; // artifact id
  url?: string; // live preview link
}

export interface Option {
  id: string;
  label: string;
  description?: string;
  recommended?: boolean;
  preview?: Preview;
  /** `reverify` on a fix round's "Run verify again" option. */
  action?: 'reverify';
}

export interface Condition {
  question?: string;
  anyOf?: string[];
  answered?: boolean;
  all?: Condition[];
  any?: Condition[];
  not?: Condition;
}

export interface Question {
  id: string;
  kind: QuestionKind;
  title: string;
  context?: string;
  options?: Option[];
  allowOther?: boolean;
  showIf?: Condition;
}

export type Purpose = 'requirement' | 'design' | 'follow_up' | 'spend_cap' | 'verify';

export interface QuestionTree {
  purpose?: Purpose;
  title: string;
  intro?: string;
  questions: Question[];
}

export interface Answer {
  optionIds?: string[];
  text?: string;
}

export interface Round {
  ticketId: number;
  n: number;
  purpose: Purpose;
  stage: Stage;
  tree: QuestionTree;
  answers: Record<string, Answer>;
  /** Artifact ids the agent attached (a workflow patch), offered as downloads. */
  files?: string[];
  completedAt?: string;
  createdAt: string;
}

export type RunStatus =
  | 'queued'
  | 'running'
  | 'paused'
  | 'succeeded'
  | 'failed'
  | 'stopped'
  | 'limited'
  | 'capped';

export interface Run {
  id: number;
  ticketId: number;
  stage: Stage;
  agent: AgentKind;
  model: string;
  effort: string;
  accountId?: number;
  sessionId?: string;
  status: RunStatus;
  summary?: string;
  error?: string;
  costUsd: number;
  startedAt?: string;
  finishedAt?: string;
  createdAt: string;
  /** Time the run sat paused, in ms, not counting a pause still open. */
  pausedMs?: number;
  /** When the open pause began, while the run is paused. */
  pausedAt?: string;
}

export type EventKind = 'text' | 'thinking' | 'tool_call' | 'tool_result' | 'user' | 'system' | 'error';

export interface RunEvent {
  id: number;
  runId: number;
  kind: EventKind;
  text: string;
  data?: unknown;
  createdAt: string;
}

/** The data of a user message (domain.MessageData). */
export interface MessageData {
  key?: string;
  conversation?: string;
  /** The ticket that was open when it was sent to the Manager. */
  ticket?: number;
}

/** Which subscription an account logs in to: Claude runs use Claude accounts, Pi runs on the ChatGPT plan use ChatGPT accounts. */
export type AccountKind = 'claude' | 'chatgpt';

export interface Account {
  id: number;
  kind: AccountKind;
  label: string;
  priority: number;
  exhaustedTill?: string;
  warning: boolean;
  utilization: number;
  /** The provider rejected the account's sign-in (revoked, or signed out); runs skip it until the user signs in again. */
  needsSignIn: boolean;
  createdAt: string;
}

/** A GitHub token added in the app (never its secret). */
export interface GitHubToken {
  id: number;
  label: string;
  owner: string;
  /** Repositories (owner/name) it reaches. */
  repos: string[];
  /** Absent for a token that never expires. */
  expiresAt?: string;
  /** GitHub rejects it (revoked or expired); error says why. */
  broken: boolean;
  error?: string;
  checkedAt?: string;
  createdAt: string;
}

/** GET /api/github/repos: one owner's repositories. */
export interface GitHubRepoGroup {
  owner: string;
  repos: { repo: string; projectId?: number }[];
}

export interface Schedule {
  id: number;
  projectId: number;
  name: string;
  cron: string;
  prompt: string;
  agent: AgentKind;
  model: string;
  effort: string;
  enabled: boolean;
  lastRunAt?: string;
  nextRunAt?: string;
  createdAt: string;
  /** The unfinished job with a planned wait that makes the app skip this schedule's times. */
  heldBy?: { ticketId: number; title: string };
}

export interface Artifact {
  id: string;
  ticketId: number;
  runId: number;
  name: string;
  mime: string;
  size: number;
  createdAt: string;
}

export interface Prototype {
  name: string;
  branch: string;
  description: string;
  artifacts?: string[]; // screenshot artifact ids
  preview?: { command: string; port: number };
}

export interface Proof {
  ticketId: number;
  runId: number;
  verdict: 'PASS' | 'FAIL' | string;
  report: string;
  files: string[];
  createdAt: string;
}

export type NotifyEvent =
  | 'questions_waiting'
  | 'pr_ready'
  | 'run_failed'
  | 'run_paused'
  | 'usage_limited'
  | 'job_done'
  | 'merged'
  | 'manager_notice'
  | 'github_token'
  | 'skills_update'
  | 'ci_failure'
  | 'planned_wait';

export const NOTIFY_LABEL: Record<NotifyEvent, string> = {
  questions_waiting: 'Questions waiting for you',
  pr_ready: 'PR ready for review',
  run_failed: 'Run failed',
  run_paused: 'Run paused',
  usage_limited: 'Usage limit hit',
  job_done: 'Scheduled job finished',
  merged: 'PR merged',
  manager_notice: 'Manager notices a problem',
  github_token: 'GitHub token problems',
  skills_update: 'Agent config repo could not be updated',
  ci_failure: 'CI-failure ticket created',
  planned_wait: 'Agent will continue later (planned wait)',
};

/** What the "CI" badge of a CI-failure ticket says on hover. */
export const CI_BADGE_TITLE = 'CI-failure ticket: CI watch opened it because a workflow failed on the default branch';

/** One GitHub Actions workflow in a project's CI watch settings (GET /api/projects/{id}/ci-watch). */
export interface CIWorkflow {
  id: number;
  name: string;
  path: string;
  url?: string;
  /** GitHub has a scheduled run of it on the default branch. */
  scheduled: boolean;
  /** Its switch: the user's, or the default (on when scheduled). */
  watched: boolean;
  /** The user set the switch. */
  custom: boolean;
}

// ---- API envelopes (internal/api/handlers.go) ----

/** GET/PUT /api/settings. */
export interface Settings {
  /** The parallel-run limit that applies: the Settings value when set, else the server configuration's. */
  maxParallelRuns: number;
  /** The server configuration's parallel-run limit. */
  maxParallelRunsDefault: number;
  /** Whether a parallel-run limit is set in Settings. */
  maxParallelRunsSet: boolean;
  /** The question lane: how many explore and design runs may work on top of the parallel-run limit; 0 is off. */
  questionLaneRuns: number;
  /** Default minutes a run may take, from the server configuration. */
  runTimeoutMinutes: number;
  dailyCapUsd: number;
  ticketCapUsd: number;
  spentTodayUsd: number;
  openrouterConfigured: boolean;
  piModels: string[] | null;
  /** The ChatGPT-plan model chips (OpenAI model ids) set through the settings API; null when the app's own list is used. */
  chatgptModels: string[] | null;
  /** The Agent config repo ("owner/name"); empty when runs use the built-in skills. */
  skillsRepo: string;
}

/** A started ChatGPT sign-in: open `url`, approve in ChatGPT, and paste the address the browser lands on before `expiresAt`. */
export interface ChatGPTSignIn {
  id: string;
  url: string;
  expiresAt: string;
  /** The account whose sign-in it replaces; absent when it adds an account. */
  accountId?: number;
}

/** The running live prototype preview (one at a time). */
export interface PreviewInfo {
  ticketId: number;
  branch: string;
  url: string;
}

/** GET /api/state. */
export interface AppState {
  version: string;
  projects: Project[];
  accounts: Account[];
  githubTokens: GitHubToken[];
  settings: Settings;
  models: Partial<Record<AgentKind, string[]>>;
  efforts: Partial<Record<AgentKind, string[]>>;
  /** Agents listed here see images only with the listed models; every model of an unlisted agent sees them. */
  imageModels?: Partial<Record<AgentKind, string[] | null>>;
  vapidPublicKey: string;
  preview: PreviewInfo | null;
  activeRuns: number;
  draining: boolean;
  statuses: Status[];
  /** Waiting on you: per project id, the count of tickets and jobs in each waiting status (absent = 0). */
  waiting: Record<number, Partial<Record<WaitingStatus, number>>>;
  notifyEvents: Record<NotifyEvent, boolean>;
  /** The server's latest CPU, RAM and disk reading, shown in the header. */
  system: SystemSample;
  /** The working list: every run working right now (running or paused), across all projects. */
  working: WorkingRun[];
}

/** One run of the working list, with the ticket and project it works on. */
export interface WorkingRun {
  projectId: number;
  projectName: string;
  ticketId: number;
  title: string;
  kind: Kind;
  /** The run works in the question lane. */
  lane: boolean;
  run: Run;
}

/** One reading of the server's load; null when that value could not be read. */
export interface SystemSample {
  /** Whole-machine CPU use over the last interval, percent. */
  cpu: number | null;
  /** Memory in use (cache that can be dropped counts as free), percent. */
  ram: number | null;
  /** Bytes used and total on the file system holding the app's data. */
  diskUsed: number | null;
  diskTotal: number | null;
}

export type CIState = 'pending' | 'success' | 'failure' | 'none';

/** GET /api/projects/{id}/board. */
export interface Board {
  projectId: number;
  /** Done holds only the newest `doneLimit` tickets and the newest `doneLimit` jobs. */
  columns: Record<Status, Ticket[]>;
  doneLimit: number;
  /** Done left older tickets or jobs out; the Manager can find them. */
  olderDone: boolean;
}

export interface Check {
  name: string;
  status: 'queued' | 'in_progress' | 'completed' | string;
  conclusion: string; // success | failure | … ('' while running)
  url: string;
  id: number;
}

/** A pull request as the orchestrator sees it (orchestrator.PullState). */
export interface PullRequest {
  number: number;
  title: string;
  branch: string;
  url: string;
  state: 'open' | 'closed';
  merged: boolean;
  draft: boolean;
  mergeableState: string; // clean | dirty | blocked | unstable | unknown …
  headSha: string;
  ci: CIState;
  checks: Check[] | null;
}

/** GET /api/projects/{id}/github. */
export interface GitHubView {
  repo: string;
  pulls: PullRequest[];
}

/** An image attached to a ticket; `n` is its number on the ticket (never reused). */
export interface TicketImage {
  n: number;
  artifactId: string;
  name: string;
  mime: string;
  size: number;
  createdAt: string;
}

/** What the user asked to change on a ticket in review; `images` are ticket image numbers. */
export interface ChangeRequest {
  ticketId: number;
  n: number;
  note: string;
  images: number[];
  createdAt: string;
}

/** GET /api/tickets/{id}. */
export interface TicketDetail {
  ticket: Ticket;
  rounds: Round[];
  runs: Run[];
  prototypes: Prototype[];
  links: TicketLink[];
  images: TicketImage[];
  /** Oldest first. */
  changeRequests: ChangeRequest[];
  proof?: Proof;
  /** The stored records of the proof's files; a file whose record is gone is missing. */
  proofFiles?: Artifact[];
  /** The stored records of the rounds' files, by artifact id. */
  roundFiles?: Record<string, Artifact>;
  preview?: PreviewInfo;
  /** The Manager conversation the ticket was drafted in. */
  fromConversation?: number;
  /** Whether the title and idea can still be edited: a ticket no run has started on. */
  editable: boolean;
}

export interface AnswerResult {
  round: Round;
  completed: boolean;
  ticket: Ticket;
}

/** What a Skills tab entry is (skills.Kind): a skill under skills/, AGENTS.md, agents/, commands/ or an imported skill. */
export type SkillKind = 'skill' | 'instructions' | 'agents' | 'commands' | 'imported';

/** GET /api/skills (skills.Skill): one Skills tab entry. files is empty when the version has no such part. */
export interface SkillSummary {
  kind: SkillKind;
  name: string;
  description: string;
  files: string[];
  hasEvals: boolean;
  /** On an imported skill: the import's id, the URL it was added by, and the commit runs get. */
  import?: string;
  source?: string;
  commit?: string;
  /** Where a skill or AGENTS.md comes from; origins says it per file of agents/ and commands/. */
  origin?: SkillOrigin;
  origins?: Record<string, SkillOrigin>;
}

/** Where a part of the agent config runs use comes from (skills.Origin): the Agent config repo or the built-in skills. */
export type SkillOrigin = 'repo' | 'builtin';

/** GET /api/skills/imports (skills.Import): one source of imported skills, held at commit until Update. */
export interface SkillImport {
  id: string;
  /** What the user pasted. */
  url: string;
  cloneUrl: string;
  path?: string;
  /** The branch Update moves to. */
  branch: string;
  /** The commit runs get. */
  commit: string;
  skills: { name: string; dir: string }[];
  addedAt: string;
  updatedAt: string;
  /** The branch's tip at the last check; differs from commit when a newer commit is available. */
  latest?: string;
  checkedAt?: string;
  /** Why the last check failed. */
  warning?: string;
  /** GitHub's compare view from commit to latest, when they differ. */
  compareUrl?: string;
  /** Which of its skills runs do not get, and why. */
  notes?: string[];
}

/** GET /api/skills/status (skills.Status): the version runs use. Empty when they use the built-in skills. */
export interface SkillsStatus {
  repo?: string;
  /** The working commit runs use; absent means the built-in skills. */
  commit?: string;
  fetchedAt?: string;
  checkedAt?: string;
  /** Why runs do not use the latest commit. */
  warning?: string;
}

/** One skill's latest ablation benchmark (skills.Result). */
export interface BenchmarkResult {
  skill: string;
  status: 'running' | 'done' | 'failed';
  error?: string;
  with: number;
  without: number;
  delta: number;
  costUsd: number;
  cases: unknown[] | null;
  verdict?: string;
  startedAt: string;
  endedAt?: string;
}

/** GET/PUT /api/notifications. */
export interface NotificationPrefs {
  prefs: Record<string, boolean>;
  vapidPublicKey: string;
}

export interface ProjectInput {
  repo: string;
  name?: string;
  defaultBranch?: string;
  agent: AgentKind;
  model: string;
  effort: string;
  runTimeoutMinutes?: number;
  managerChecks?: boolean;
  managerCheckHours?: number;
  ciWatch?: boolean;
}

/** POST /api/github/repos (New project): the repository to create and the defaults for new tickets. */
export interface NewProjectInput {
  /** One of the GitHub tokens' owners: the user's account or an organization. */
  owner: string;
  name: string;
  description: string;
  private: boolean;
  agent: AgentKind;
  model: string;
  effort: string;
}

/** A repository setting still to do on GitHub after New project. */
export interface SetupStep {
  title: string;
  detail: string;
  url: string;
}

/** POST /api/github/repos: the project now on the board, and what is left to set up on GitHub. */
export interface NewProjectResult {
  project: Project;
  todo: SetupStep[] | null;
}

export interface TicketInput {
  idea: string;
  title?: string;
  agent: AgentKind;
  model: string;
  effort: string;
  prototypes: boolean;
  start?: boolean;
  startAt?: string;
  dependsOn?: number[];
  related?: number[];
  /** Upload ids (api.uploadImage), attached as images 1..n. */
  images?: string[];
}

export interface TicketPatch {
  /** Only while the ticket has never started (TicketDetail.editable); empty takes it from the idea. */
  title?: string;
  /** Only while the ticket has never started (TicketDetail.editable). */
  idea?: string;
  agent?: AgentKind;
  model?: string;
  effort?: string;
  prototypes?: boolean;
  startAt?: string;
  clearStartAt?: boolean;
  spendCapUsd?: number;
}

export type ScheduleInput = Pick<Schedule, 'name' | 'cron' | 'prompt' | 'agent' | 'model' | 'effort' | 'enabled'>;

export interface SettingsPatch {
  dailyCapUsd?: number;
  ticketCapUsd?: number;
  piModels?: string[];
  /** Replaces the ChatGPT-plan model chips (OpenAI model ids); [] goes back to the app's own list. */
  chatgptModels?: string[];
  /** Sets the Agent config repo; "" goes back to the built-in skills. */
  skillsRepo?: string;
  /** Sets the parallel-run limit (1–20); 0 goes back to the server configuration's. */
  maxParallelRuns?: number;
  /** Sets the question lane's size (0–5); 0 turns it off. */
  questionLaneRuns?: number;
}

/** Server-sent events on /api/events: `event: <type>`, data = orchestrator.Message. */
export type ServerEvent =
  | { type: 'ticket'; projectId: number; ticketId: number; data: Ticket }
  /** A run's record changed: it paused, resumed or ended. */
  | { type: 'run'; projectId: number; ticketId: number; data: Run }
  | { type: 'run_event'; projectId: number; ticketId: number; data: RunEvent }
  | { type: 'board'; projectId: number; ticketId?: number; data?: unknown }
  | { type: 'links'; projectId: number; ticketId: number }
  /** A Manager conversation changed; no data when it was deleted. */
  | { type: 'conversation'; projectId: number; ticketId: number; data?: Ticket }
  /** A ticket draft of conversation ticketId was added or changed. */
  | { type: 'draft'; projectId: number; ticketId: number; data: TicketDraft }
  /** A project was deleted: every device drops it. */
  | { type: 'projects'; projectId: number; ticketId?: undefined; data?: undefined }
  /** A new server load reading, about every 10 s; not tied to a project. */
  | { type: 'system'; projectId?: undefined; ticketId?: undefined; data: SystemSample };

/** GET /api/projects/{id}/delete-summary: what deleting the project removes. */
export interface DeleteSummary {
  tickets: number;
  jobs: number;
  schedules: number;
  conversations: number;
  /** Runs working right now (Manager replies included); deleting stops them. */
  workingRuns: number;
}

/** How the app reaches an added MCP server. */
export type McpKind = 'command' | 'remote' | 'sign_in';

/** Where a sign-in server's login stands. */
export type McpSignIn = 'needs_sign_in' | 'signed_in' | 'sign_in_expired';

/** An MCP server added in Settings. Never its secrets: env and headers name only the values set. */
export interface AddedMcpServer {
  name: string;
  kind: McpKind;
  command?: string;
  args: string[];
  url?: string;
  env: string[];
  headers: string[];
  clientId?: string;
  clientSecretSet: boolean;
  browser: boolean;
  signIn?: McpSignIn;
  signInError?: string;
  version: number;
  createdAt: string;
  updatedAt: string;
}

/** An MCP server of the server config (NixOS module), shown read-only. */
export interface ConfiguredMcpServer {
  name: string;
  kind: McpKind;
  browser: boolean;
}

/** GET /api/mcp/servers. */
export interface McpServerList {
  configured: ConfiguredMcpServer[];
  added: AddedMcpServer[];
}

/** One environment value or header in an add or edit; no value keeps the stored one. */
export interface McpSecretInput {
  name: string;
  value?: string;
}

/** POST /api/mcp/servers, PUT /api/mcp/servers/{name}. env and headers are the whole new set. */
export interface McpServerInput {
  name: string;
  kind: McpKind;
  command: string;
  args: string[];
  url: string;
  env: McpSecretInput[];
  headers: McpSecretInput[];
  clientId: string;
  /** Absent keeps the stored client secret; empty removes it. */
  clientSecret?: string;
  browser: boolean;
}
