// In-memory mock of the API for development and screenshots.
// Enabled by `?mock` in the URL or VITE_MOCK=1.

import { ApiError, setArtifactResolver, setEventSource, setTransport, type Transport } from './api';
import { MAX_IMAGE_MB, MAX_IMAGES } from './images';
import { inQuestionLane } from './lane';
import { progress } from './questions';
import type {
  Account,
  Artifact,
  CIWorkflow,
  Conversation,
  GitHubRepoGroup,
  GitHubToken,
  AgentKind,
  Answer,
  AppState,
  BenchmarkResult,
  ChangeRequest,
  EventKind,
  MessageData,
  NewProjectResult,
  NotifyEvent,
  PreviewInfo,
  Project,
  Proof,
  Prototype,
  PullRequest,
  Round,
  TicketImage,
  Run,
  RunEvent,
  Schedule,
  ServerEvent,
  SetupStep,
  SkillImport,
  SkillKind,
  SkillOrigin,
  SkillSummary,
  Status,
  SystemSample,
  Ticket,
  TicketDraft,
  TicketLink,
} from './types';
import { STATUSES } from './types';

/** Reports whether mock mode is requested. */
export function mockRequested(): boolean {
  if (import.meta.env.VITE_MOCK === '1') return true;
  return typeof location !== 'undefined' && new URLSearchParams(location.search).has('mock');
}

const now = Date.now();
const ago = (min: number) => new Date(now - min * 60_000).toISOString();
const ahead = (min: number) => new Date(now + min * 60_000).toISOString();
/** Tomorrow at a full hour, local time. */
const tomorrowAt = (hour: number) => {
  const d = new Date(now);
  d.setDate(d.getDate() + 1);
  d.setHours(hour, 0, 0, 0);
  return d.toISOString();
};

const models: Partial<Record<AgentKind, string[]>> = {
  claude: ['opus', 'sonnet', 'haiku', 'fable'],
  pi: [
    'anthropic/claude-sonnet-latest',
    'deepseek/deepseek-v4.1-flash',
    'openai/gpt-5.5',
    'google/gemini-3-pro',
    'chatgpt/gpt-6.2-sol',
    'chatgpt/gpt-6.2-astra',
    'chatgpt/gpt-5.5',
  ],
};
// google/gemini-3-pro is missing, as from pi's catalog: picking it warns.
const imageModels: Partial<Record<AgentKind, string[]>> = {
  pi: ['anthropic/claude-sonnet-latest', 'deepseek/deepseek-v4.1-flash', 'openai/gpt-5.5', 'chatgpt/gpt-6.2-sol', 'chatgpt/gpt-6.2-astra', 'chatgpt/gpt-5.5'],
};
const efforts: Partial<Record<AgentKind, string[]>> = {
  claude: ['low', 'medium', 'high', 'xhigh', 'max'],
  pi: ['off', 'low', 'medium', 'high', 'xhigh'],
};

const projects: Project[] = [
  {
    id: 1,
    name: 'sprintmind',
    repo: 's1n7ax/sprintmind',
    defaultBranch: 'main',
    agent: 'claude',
    model: 'opus',
    effort: 'high',
    runTimeoutMinutes: 0,
    managerChecks: true,
    managerCheckHours: 24,
    ciWatch: true,
    createdAt: ago(60 * 24 * 9),
  },
  {
    id: 2,
    name: 'nixos-config',
    repo: 's1n7ax/nixos-config',
    defaultBranch: 'main',
    agent: 'pi',
    model: 'deepseek/deepseek-v4.1-flash',
    effort: 'medium',
    runTimeoutMinutes: 240,
    managerChecks: false,
    managerCheckHours: 24,
    ciWatch: false,
    createdAt: ago(60 * 24 * 30),
  },
  {
    id: 3,
    name: 'dotfiles',
    repo: 's1n7ax/dotfiles',
    defaultBranch: 'main',
    agent: 'claude',
    model: 'sonnet',
    effort: 'medium',
    runTimeoutMinutes: 0,
    managerChecks: false,
    managerCheckHours: 24,
    ciWatch: false,
    createdAt: ago(60 * 24 * 40),
  },
];

const githubTokens: GitHubToken[] = [
  {
    id: 1,
    label: 's1n7ax',
    owner: 's1n7ax',
    repos: ['s1n7ax/sprintmind', 's1n7ax/nixos-config', 's1n7ax/dotfiles'],
    expiresAt: ahead(60 * 24 * 5),
    broken: false,
    checkedAt: ago(60),
    createdAt: ago(60 * 24 * 80),
  },
  {
    id: 2,
    label: 'Syntxio',
    owner: 'Syntxio',
    repos: ['Syntxio/riya-mandiya', 'Syntxio/website'],
    broken: false,
    checkedAt: ago(60),
    createdAt: ago(60 * 24 * 3),
  },
];

const accounts: Account[] = [
  { id: 1, kind: 'claude', label: 'Max — personal', priority: 0, warning: true, utilization: 0.82, needsSignIn: false, createdAt: ago(60 * 24 * 20) },
  {
    id: 2,
    kind: 'claude',
    label: 'Pro — spare',
    priority: 1,
    warning: false,
    utilization: 1,
    exhaustedTill: ahead(134),
    needsSignIn: false,
    createdAt: ago(60 * 24 * 12),
  },
  { id: 3, kind: 'chatgpt', label: 'Plus — personal', priority: 0, warning: false, utilization: 0, needsSignIn: false, createdAt: ago(60 * 24 * 2) },
  { id: 4, kind: 'chatgpt', label: 'Pro — work', priority: 1, warning: false, utilization: 0, needsSignIn: true, createdAt: ago(60 * 24 * 9) },
];

// ChatGPT sign-ins started in mock mode: any address with the right state is accepted.
const signIns = new Map<string, { state: string; accountId?: number }>();

const settings = {
  maxParallelRuns: 5,
  maxParallelRunsDefault: 5,
  maxParallelRunsSet: false,
  questionLaneRuns: 1,
  runTimeoutMinutes: 120,
  dailyCapUsd: 5,
  ticketCapUsd: 1.5,
  spentTodayUsd: 1.18,
  openrouterConfigured: true,
  piModels: null as string[] | null,
  chatgptModels: null as string[] | null,
  skillsRepo: 's1n7ax/agent-skills',
};

let preview: PreviewInfo | null = null;

/** Placeholder VAPID key: mock mode cannot really subscribe to push. */
const MOCK_VAPID = 'B' + 'A'.repeat(86);

function ticket(p: Partial<Ticket> & Pick<Ticket, 'id' | 'title' | 'status' | 'stage'>): Ticket {
  return {
    projectId: 1,
    kind: 'ticket',
    idea: p.title,
    agent: 'claude',
    model: 'opus',
    effort: 'high',
    prototypes: false,
    fixRounds: 0,
    spendUsd: 0,
    spendCapUsd: 1.5,
    createdAt: ago(600),
    updatedAt: ago(20),
    ...p,
  };
}

const tickets: Ticket[] = [
  ticket({
    id: 101,
    title: 'Swipeable board columns on phones',
    idea: 'The board is unusable at 360px — columns should swipe like tabs and show counts. Maybe try a couple of layouts first?',
    status: 'needs_input',
    stage: 'design',
    prototypes: true,
    issue: 41,
    branch: 'ra/101-swipe-board',
    requirement:
      '# Swipeable board columns\n\nOn phones (≤ 480px) the board shows **one column at a time**; the user swipes between columns or taps a tab.\n\n## Acceptance criteria\n\n- Tabs show each column’s ticket count.\n- The column with open questions is marked.\n- Desktop keeps side-by-side columns.',
    decisions:
      '- **CSS scroll-snap, no gesture library** — native momentum, zero JS on the hot path. Decided by: agent.\n- **Tabs sync from scroll position** via `IntersectionObserver`. Decided by: agent.',
  }),
  ticket({
    id: 102,
    title: 'Retry pushes when GitHub returns 502',
    status: 'working',
    stage: 'build',
    issue: 44,
    branch: 'ra/102-push-retry',
    effort: 'medium',
    model: 'sonnet',
    spendUsd: 0,
  }),
  ticket({
    id: 120,
    title: 'daily',
    idea: 'CI watch found that the GitHub Actions workflow **daily** (`.github/workflows/daily.yml`) failed on the default branch.\n\n- Run: https://github.com/s1n7ax/sprintmind/actions/runs/9001 (failure, started by schedule)\n- Failing jobs (1):\n  - flake-update (failure)\n\nFind the cause and fix it, so the workflow passes again.',
    status: 'ready',
    stage: 'design',
    issue: 52,
    origin: 'ci_watch',
    ciWorkflowId: 2,
    statusNote: 'CI watch: daily failed',
    queuedAt: ago(3),
  }),
  ticket({ id: 103, title: 'Account usage bar in settings', status: 'backlog', stage: 'explore', agent: 'pi', model: 'deepseek/deepseek-v4.1-flash', effort: 'medium' }),
  ticket({
    id: 104,
    title: 'Export run log as markdown',
    status: 'backlog',
    stage: 'explore',
    startAt: ahead(60 * 9),
  }),
  ticket({
    id: 105,
    title: 'Dark-mode contrast audit',
    status: 'ready',
    stage: 'explore',
    model: 'sonnet',
    effort: 'low',
    queuedAt: ago(12),
    wait: { text: 'waiting for a free run slot (3 of 3 busy; question lane full) · 1st in line', since: ago(12) },
  }),
  ticket({ id: 113, title: 'Show CI duration on the card', status: 'working', stage: 'explore', statusNote: 'in the question lane' }),
  ticket({
    id: 106,
    title: 'Rotate VAPID keys from settings',
    status: 'waiting',
    stage: 'build',
    issue: 39,
    waitUntil: ahead(134),
    statusNote: 'All Claude accounts are at their limit.',
  }),
  ticket({
    id: 107,
    title: 'Show CI check names on cards',
    status: 'in_review',
    stage: 'verify',
    issue: 36,
    pr: 52,
    branch: 'ra/107-ci-names',
    verifiedSha: 'a1b2c3d',
  }),
  ticket({
    id: 108,
    title: 'Fix flaky SSE reconnect test',
    status: 'failed',
    stage: 'fix',
    issue: 33,
    pr: 49,
    fixRounds: 2,
    statusNote: 'CI still red after 2 fix rounds: e2e/smoke.spec.ts › board loads timed out.',
  }),
  ticket({ id: 109, title: 'Initial board view', status: 'done', stage: 'merged', issue: 12, pr: 20 }),
  ticket({
    id: 112,
    title: 'Offline mode for the board',
    status: 'done',
    stage: 'design',
    issue: 13,
    wontDoAt: ago(60 * 26),
    wontDoReason: 'Superseded by the PWA cache work.',
    wontDoClosedIssue: true,
    statusNote: "won't do",
  }),
  ticket({
    id: 110,
    title: 'Nightly: resolve PR merge conflicts',
    kind: 'job',
    status: 'done',
    stage: 'job',
    jobPrompt: 'Rebase open PRs with conflicts.',
  }),
  ticket({
    id: 114,
    title: 'Tag every song with its year',
    kind: 'job',
    status: 'waiting',
    stage: 'job',
    jobPrompt: 'Look up the release year of every song.',
    waitUntil: tomorrowAt(9),
    inPlannedWait: true,
    statusNote: 'planned wait: The daily quota of the music API is used up.',
    plannedWait: {
      id: 1,
      ticketId: 114,
      runId: 0,
      stage: 'job',
      reason: 'The daily quota of the music API is used up.',
      done: 300,
      total: 2000,
      unit: 'songs',
      handover: '**Done:** songs 1 to 300, in `years.json`.\n\n**Next:** go on with song 301. The API allows 300 lookups a day and resets at midnight UTC.',
      continueAt: tomorrowAt(9),
      createdAt: ago(40),
    },
  }),
  ticket({
    id: 111,
    title: 'Pi spend cap reached on lint cleanup',
    status: 'needs_input',
    stage: 'build',
    agent: 'pi',
    model: 'openai/gpt-5.5',
    effort: 'low',
    spendUsd: 1.52,
    spendCapUsd: 1.5,
  }),
  ticket({ id: 202, projectId: 2, title: 'Enable zram swap on the laptop', status: 'needs_input', stage: 'explore', agent: 'pi', model: 'deepseek/deepseek-v4.1-flash', effort: 'medium' }),
  ticket({ id: 203, projectId: 2, title: 'Pin the kernel to 6.18 LTS', status: 'needs_input', stage: 'design', agent: 'pi', model: 'deepseek/deepseek-v4.1-flash', effort: 'medium' }),
  ticket({ id: 204, projectId: 2, title: 'Nightly flake update', kind: 'job', status: 'failed', stage: 'job', statusNote: 'run timed out' }),
  ticket({ id: 205, projectId: 2, title: 'Weekly: prune old generations', kind: 'job', status: 'working', stage: 'job', agent: 'pi', model: 'deepseek/deepseek-v4.1-flash', effort: 'medium', jobPrompt: 'Prune NixOS generations older than 30 days.' }),
  ticket({ id: 206, projectId: 2, title: 'Split the host config per machine', status: 'working', stage: 'fix', agent: 'pi', model: 'deepseek/deepseek-v4.1-flash', effort: 'medium', statusNote: 'Paused by you.' }),
  ticket({ id: 301, projectId: 3, title: 'Switch the terminal font to Iosevka', status: 'in_review', stage: 'merged', pr: 12 }),
  ticket({
    id: 201,
    projectId: 2,
    title: 'Move fish abbreviations into a module',
    status: 'backlog',
    stage: 'explore',
    agent: 'pi',
    model: 'deepseek/deepseek-v4.1-flash',
    effort: 'medium',
  }),
  // Older merged work: Done shows only the newest 10 tickets, so the two
  // oldest of these are left out and the board says so.
  ...[
    'Project settings page',
    'Pair a phone with a QR code',
    'Store tickets in SQLite',
    'Stream run logs to the ticket',
    'Push notifications for questions',
    'Dark theme',
    'Schedule jobs with cron',
    'Fake agent for the e2e tests',
    'Spend cap per ticket',
    'First board prototype',
  ].map((title, i) =>
    ticket({ id: 120 + i, title, status: 'done', stage: 'merged', issue: 2 + i, pr: 3 + i, updatedAt: ago(60 * 24 * (2 + i)) }),
  ),
];

const round1: Round = {
  ticketId: 101,
  n: 1,
  purpose: 'requirement',
  stage: 'design',
  createdAt: ago(300),
  completedAt: ago(180),
  tree: {
    title: 'Requirement',
    intro: 'I read `web/src/views/Board.svelte`. Columns are fixed at 300px and overflow, so phones see 1.2 columns.',
    questions: [
      {
        id: 'r1',
        kind: 'single',
        title: 'Which screens must the swipe work on?',
        options: [
          { id: 'phone', label: 'Phones only', recommended: true },
          { id: 'tablet', label: 'Phones and tablets' },
        ],
      },
      {
        id: 'r2',
        kind: 'multi',
        title: 'What must a column tab show?',
        options: [
          { id: 'count', label: 'Ticket count' },
          { id: 'attention', label: 'Attention mark for open questions' },
          { id: 'color', label: 'Status color' },
        ],
      },
      { id: 'r3', kind: 'text', title: 'Anything that must not change?' },
    ],
  },
  answers: {
    r1: { optionIds: ['phone'] },
    r2: { optionIds: ['count', 'attention'] },
    r3: { text: 'Desktop layout stays as is.' },
  },
};

const round2: Round = {
  ticketId: 101,
  n: 2,
  purpose: 'design',
  stage: 'build',
  createdAt: ago(25),
  tree: {
    title: 'Design decisions',
    intro:
      'The requirement is on the **Requirement** tab. I built two prototypes — both previews run one at a time on the preview port.',
    questions: [
      {
        id: 'confirm',
        kind: 'confirm',
        title: 'Is the requirement right?',
        context: 'One column at a time below 480px, tabs with counts and an attention mark, desktop unchanged.',
      },
      {
        id: 'proto',
        kind: 'single',
        title: 'Which prototype ships?',
        context: 'Open a preview to try it on your phone.',
        options: [
          {
            id: 'a',
            label: 'A — Tabs on top',
            description: 'Scrollable tab strip under the top bar; swipe the column body.',
            recommended: true,
            preview: { image: 'proto-a', url: 'https://agent.tailnet.ts.net:8443/?p=a' },
          },
          {
            id: 'b',
            label: 'B — Bottom dock',
            description: 'Column switcher docked above the bottom nav, within thumb reach.',
            preview: {
              image: 'proto-b',
              url: 'https://agent.tailnet.ts.net:8443/?p=b',
              markdown: 'Needs the bottom nav to shrink to icons only.',
            },
          },
        ],
      },
      {
        id: 'snap',
        kind: 'single',
        title: 'How should a swipe settle?',
        options: [
          { id: 'snap', label: 'Snap to the next column', description: 'CSS scroll-snap, native momentum.', recommended: true },
          { id: 'free', label: 'Free scroll', description: 'No snapping; columns can sit half-visible.' },
        ],
      },
      {
        id: 'marks',
        kind: 'multi',
        title: 'Which marks go on the tabs?',
        showIf: { question: 'snap', anyOf: ['snap'] },
        options: [
          { id: 'count', label: 'Count', recommended: true },
          { id: 'dot', label: 'Status dot' },
          { id: 'pulse', label: 'Pulse when questions are waiting' },
        ],
      },
      {
        id: 'pulse',
        kind: 'single',
        title: 'How long should the pulse run?',
        showIf: { question: 'marks', anyOf: ['pulse'] },
        allowOther: false,
        options: [
          { id: 'once', label: 'Once, on arrival', recommended: true },
          { id: 'loop', label: 'Until the tab is opened' },
        ],
      },
      {
        id: 'free-why',
        kind: 'text',
        title: 'What should free scroll make easier?',
        showIf: { all: [{ question: 'snap', anyOf: ['free'] }, { not: { question: 'proto', anyOf: ['b'] } }] },
      },
      {
        id: 'dock-size',
        kind: 'single',
        title: 'Dock height',
        showIf: { any: [{ question: 'proto', anyOf: ['b'] }, { question: 'pulse', answered: true }] },
        options: [
          { id: 'compact', label: 'Compact (44px)' },
          { id: 'roomy', label: 'Roomy (56px)', recommended: true },
        ],
      },
    ],
  },
  answers: { snap: { optionIds: ['snap'] } },
};

const round111: Round = {
  ticketId: 111,
  n: 1,
  purpose: 'spend_cap',
  stage: 'build',
  createdAt: ago(8),
  tree: {
    title: 'Spend cap reached',
    intro: 'The run spent **$1.52** of its **$1.50** cap and was paused.',
    questions: [
      {
        id: 'cap',
        kind: 'single',
        title: 'How should this ticket continue?',
        allowOther: false,
        options: [
          { id: 'raise', label: 'Raise the cap by $1 and continue', recommended: true },
          { id: 'claude', label: 'Switch to Claude and continue' },
          { id: 'stop', label: 'Stop here' },
        ],
      },
    ],
  },
  answers: {},
};

// A fix round that hands the user a .github/ patch and offers Run verify again.
const round206: Round = {
  ticketId: 206,
  n: 1,
  purpose: 'follow_up',
  stage: 'fix',
  createdAt: ago(20),
  files: ['patch-206'],
  tree: {
    title: 'A workflow change is needed',
    intro: 'CI needs `NIX_CONFIG` in `.github/workflows/ci.yml`, which agents may not push. The change is in the patch below: apply it with `git am`, push, and choose **Run verify again**.',
    questions: [
      {
        id: 'next',
        kind: 'single',
        title: 'What should happen next?',
        options: [
          { id: 'verify', label: 'Run verify again', description: 'After you applied and pushed the patch.', recommended: true, action: 'reverify' },
          { id: 'fix', label: 'Try another fix without the workflow change' },
        ],
      },
    ],
  },
  answers: {},
};

const roundFileRecords: Record<string, Artifact> = {
  'patch-206': { id: 'patch-206', ticketId: 206, runId: 913, name: '0001-ci-set-NIX_CONFIG.patch', mime: 'text/x-diff', size: 612, createdAt: ago(20) },
};

const rounds: Round[] = [round1, round2, round111, round206];

const runs: Run[] = [
  { id: 900, ticketId: 101, stage: 'explore', agent: 'claude', model: 'opus', effort: 'high', status: 'succeeded', costUsd: 0, startedAt: ago(320), finishedAt: ago(300), createdAt: ago(320), summary: 'Posted round 1.' },
  { id: 901, ticketId: 101, stage: 'design', agent: 'claude', model: 'opus', effort: 'high', status: 'succeeded', costUsd: 0, startedAt: ago(170), finishedAt: ago(25), createdAt: ago(170), pausedMs: 60 * 60_000, summary: 'Posted round 2 with 2 prototypes.' },
  { id: 910, ticketId: 102, stage: 'build', agent: 'claude', model: 'sonnet', effort: 'medium', status: 'running', costUsd: 0, accountId: 1, startedAt: ago(14), createdAt: ago(14) },
  { id: 911, ticketId: 113, stage: 'explore', agent: 'claude', model: 'opus', effort: 'high', status: 'running', costUsd: 0, accountId: 1, startedAt: ago(3), createdAt: ago(3) },
  { id: 912, ticketId: 205, stage: 'job', agent: 'pi', model: 'deepseek/deepseek-v4.1-flash', effort: 'medium', status: 'running', costUsd: 0, startedAt: ago(41), createdAt: ago(41) },
  { id: 913, ticketId: 206, stage: 'fix', agent: 'pi', model: 'deepseek/deepseek-v4.1-flash', effort: 'medium', status: 'paused', costUsd: 0, startedAt: ago(26), createdAt: ago(26), pausedMs: 0, pausedAt: ago(8) },
  { id: 920, ticketId: 108, stage: 'fix', agent: 'claude', model: 'opus', effort: 'high', status: 'failed', costUsd: 0, startedAt: ago(90), finishedAt: ago(70), createdAt: ago(90), error: 'CI still red after 2 fix rounds' },
  { id: 930, ticketId: 107, stage: 'verify', agent: 'claude', model: 'opus', effort: 'high', status: 'succeeded', costUsd: 0, startedAt: ago(60), finishedAt: ago(40), createdAt: ago(60) },
];

let eventId = 5000;
const runEvents = new Map<number, RunEvent[]>();
function ev(runId: number, kind: EventKind, text: string, minAgo: number, data?: unknown): RunEvent {
  return { id: ++eventId, runId, kind, text, data, createdAt: ago(minAgo) };
}
runEvents.set(910, []);
for (let i = 1; i <= 6; i++) runEvents.get(910)!.push(ev(910, 'system', `Earlier log line ${i}`, 21 - i));
runEvents.get(910)!.push(
  ev(910, 'system', 'Run started on account “Max — personal” (sonnet, medium).', 14),
  ev(910, 'thinking', 'The push helper wraps git over HTTPS. 502s from GitHub are transient — retry with backoff, but never on 4xx.', 13.8),
  ev(910, 'tool_call', 'Read internal/github/push.go', 13.6, { name: 'Read', input: { file_path: 'internal/github/push.go' } }),
  ev(910, 'tool_result', 'package github\n\nfunc (c *Client) Push(ctx context.Context, dir, branch string) error {\n\treturn c.git(ctx, dir, "push", "origin", branch)\n}', 13.5),
  ev(910, 'text', 'Push has no retry. I will add a bounded exponential backoff (3 attempts) for 5xx and network errors.', 13),
  ev(910, 'tool_call', 'Edit internal/github/push.go', 12, { name: 'Edit' }),
  ev(910, 'tool_result', 'ok', 11.9),
  ev(910, 'user', 'Keep the max wait under 10s please.', 9),
  ev(910, 'text', 'Understood — capping backoff at 1s, 2s, 4s (7s total).', 8.8),
  ev(910, 'tool_call', 'Bash go test ./internal/github/...', 6, { name: 'Bash', input: { command: 'go test ./internal/github/...' } }),
  ev(910, 'error', 'FAIL TestPushRetry (0.01s): expected 3 attempts, got 1', 5.5),
  ev(910, 'text', 'The fake transport returned 502 as a non-error status. Fixing the test double.', 5),
);
runEvents.set(901, [
  ev(901, 'system', 'Run started (opus, high).', 170),
  ev(901, 'text', 'Building prototype A on ra/101-proto-a and B on ra/101-proto-b.', 160),
  ev(901, 'tool_call', 'start_preview pnpm dev --port 5173', 60, { name: 'mcp__app__start_preview' }),
  ev(901, 'system', 'Round 2 posted. Run finished.', 25),
]);
runEvents.forEach((list) => list.sort((a, b) => a.id - b.id));

const proofs: Record<number, Proof> = {
  107: {
    ticketId: 107,
    runId: 930,
    verdict: 'PASS',
    createdAt: ago(40),
    files: ['report-html', 'shot-desk-before', 'shot-desk-after', 'shot-board', 'shot-phone-after', 'shot-card'],
    report: "# Verification 3 \u2014 manager-drafts\n\n- **Before:** `main` (6dc91f0) at http://localhost:3001\n- **After:** `ra/107-manager-drafts` (9be21aa) at http://localhost:3002\n- **Date:** 2026-12-18\n\n**Result:** 1 PASS \u00b7 1 FAIL \u00b7 1 NOT RUN\n\n| # | Test | Verdict |\n| - | ---- | ------- |\n| 1 | Asking the Manager for a ticket shows a draft and creates nothing yet | \u2705 PASS |\n| 2 | The draft card reads well on a phone | \u274c FAIL |\n| 3 | A real model drafts only when asked | \u23f8\ufe0f NOT RUN |\n\n## 1. Asking the Manager for a ticket shows a draft and creates nothing yet \u2014 \u2705 PASS\n\n1. Open Manager\n2. Ask `Make a ticket to fix the flaky e2e test`\n3. Check the reply shows a draft with a title, the idea, 'Goes to Backlog' and Create\n4. Check the board has no new ticket\n\n| Before | After |\n| ------ | ----- |\n| ![screenshot](/api/artifacts/shot-desk-before)<br>Reply failed: unknown tool propose_ticket. | ![screenshot](/api/artifacts/shot-desk-after)<br>Draft card with Create. |\n\n**After (text):**\n\n~~~~\nManager\nDraft: Fix the flaky e2e test\nGoes to Backlog\n[Create]\n~~~~\n\n## 2. The draft card reads well on a phone \u2014 \u274c FAIL\n\n**What happened:** The Create button is cut off at 390 px wide.\n\n1. Resize to 390 x 844\n2. Open Manager and ask for a ticket\n3. Check the whole draft card is visible\n\n| Before | After |\n| ------ | ----- |\n| ![screenshot](/api/artifacts/shot-board) | ![screenshot](/api/artifacts/shot-phone-after)<br>![screenshot](/api/artifacts/shot-card)<br>Upright and sideways. |\n\n## 3. A real model drafts only when asked \u2014 \u23f8\ufe0f NOT RUN\n\n**Why:** Needs a live model account.\n\n1. Sign in with a model account\n2. Chat without asking for a ticket\n3. Check no draft appears\n\n| Before | After |\n| ------ | ----- |\n| _n/a: did not exist before the change._ | _No screenshot._ |\n",
  },
};

// The proofs' stored files; an older proof still carries its HTML report.
const proofFileNames: Record<string, [string, string]> = {
  'report-html': ['1-report.html', 'text/html; charset=utf-8'],
  'shot-desk-before': ['1-before.png', 'image/png'],
  'shot-desk-after': ['1-after.png', 'image/png'],
  'shot-phone-after': ['1-after-phone.png', 'image/png'],
  'shot-board': ['2-before.png', 'image/png'],
  'shot-card': ['2-after.png', 'image/png'],
};
const proofFilesOf = (p: Proof): Artifact[] =>
  p.files.flatMap((id) => {
    const f = proofFileNames[id];
    return f ? [{ id, ticketId: p.ticketId, runId: p.runId, name: f[0], mime: f[1], size: 1, createdAt: p.createdAt }] : [];
  });

const prototypes: Record<number, Prototype[]> = {
  101: [
    { name: 'A — Tabs on top', branch: 'ra/101-proto-a', description: 'Tab strip under the top bar.', artifacts: ['proto-a'], preview: { command: 'npm run dev -- --port 5173', port: 5173 } },
    { name: 'B — Bottom dock', branch: 'ra/101-proto-b', description: 'Switcher docked above the nav.', artifacts: ['proto-b'], preview: { command: 'npm run dev -- --port 5174', port: 5174 } },
  ],
};

const check = (id: number, name: string, status: string, conclusion = '') => ({ id, name, status, conclusion, url: '#' });
const pulls: PullRequest[] = [
  {
    number: 53,
    title: 'build(deps): bump vite from 8.3.7 to 8.3.8',
    url: 'https://github.com/s1n7ax/sprintmind/pull/53',
    state: 'open',
    merged: false,
    draft: false,
    branch: 'deps/vite',
    mergeableState: 'unstable',
    headSha: 'c0ffee1',
    ci: 'pending',
    checks: [check(1, 'go / test', 'completed', 'success'), check(2, 'web / check + build', 'in_progress')],
  },
  {
    number: 52,
    title: 'Show CI check names on cards',
    url: 'https://github.com/s1n7ax/sprintmind/pull/52',
    state: 'open',
    merged: false,
    draft: false,
    branch: 'ra/107-ci-names',
    mergeableState: 'clean',
    headSha: 'a1b2c3d',
    ci: 'success',
    checks: [
      check(3, 'go / test', 'completed', 'success'),
      check(4, 'web / check + build', 'completed', 'success'),
      check(5, 'nix flake check', 'completed', 'success'),
      check(6, 'e2e smoke', 'completed', 'success'),
    ],
  },
  {
    number: 49,
    title: 'Fix flaky SSE reconnect test',
    url: 'https://github.com/s1n7ax/sprintmind/pull/49',
    state: 'open',
    merged: false,
    draft: true,
    branch: 'ra/108-sse-flake',
    mergeableState: 'dirty',
    headSha: 'deadbee',
    ci: 'failure',
    checks: [check(7, 'go / test', 'completed', 'success'), check(8, 'e2e smoke', 'completed', 'failure')],
  },
];

let scheduleId = 3;
const schedules: Schedule[] = [
  { id: 1, projectId: 1, name: 'Fix merge conflicts', cron: '0 9 * * *', prompt: 'Rebase every open PR that has merge conflicts onto main and push.', agent: 'claude', model: 'sonnet', effort: 'medium', enabled: true, lastRunAt: ago(60 * 5), nextRunAt: ahead(60 * 19), createdAt: ago(60 * 24 * 7) },
  { id: 2, projectId: 1, name: 'Weekly dependency notes', cron: '0 8 * * 1', prompt: 'Summarise open dependency PRs and their CI status as an issue comment.', agent: 'pi', model: 'deepseek/deepseek-v4.1-flash', effort: 'low', enabled: false, createdAt: ago(60 * 24 * 7) },
  { id: 3, projectId: 1, name: 'Tag songs', cron: '0 3 * * *', prompt: 'Look up the release year of every song.', agent: 'claude', model: 'sonnet', effort: 'medium', enabled: true, lastRunAt: ago(60 * 24), nextRunAt: ahead(60 * 10), createdAt: ago(60 * 24 * 7), heldBy: { ticketId: 114, title: 'Tag every song with its year' } },
];

const skillFiles: Record<string, Record<string, string>> = {
  questions: {
    'SKILL.md': '---\nname: questions\ndescription: Ask batched, branching question trees.\n---\n\n# Questions\n\nPost every question of a round at once with `submit_questions`.\nUse `showIf` for follow-ups instead of asking later.\n',
    'evals/evals.json': '[\n  { "prompt": "Add dark mode", "expect": "asks about default theme" }\n]\n',
  },
  ship: {
    'SKILL.md': '---\nname: ship\ndescription: Event-driven /ship stages.\n---\n\n# Ship\n\nEach stage is a separate run. Call `stage_done` when finished.\n',
  },
  verify: { 'SKILL.md': '---\nname: verify\ndescription: Prove a change works.\n---\n\n# Verify\n' },
};
// AGENTS.md, agents/ and commands/ of the agent config (this one has no commands/).
const configParts: { kind: SkillKind; name: string; description: string; files: Record<string, string> }[] = [
  { kind: 'instructions', name: 'AGENTS.md', description: 'Personal instructions', files: { 'AGENTS.md': '# Personal instructions\n\n- Keep commits small.\n- Write tests first.\n' } },
  { kind: 'agents', name: 'Subagents', description: 'Subagent definitions', files: { 'worker.md': '---\nname: worker\ndescription: Does one task.\n---\n\nDo the task.\n', 'code-reviewer.md': '---\nname: code-reviewer\ndescription: Reviews a diff.\n---\n\nReview it.\n' } },
  { kind: 'commands', name: 'Commands', description: 'Slash commands', files: {} },
];
// With an Agent config repo set, it has AGENTS.md, the questions skill and the
// worker subagent; the built-in skills fill in the rest.
const fromRepo = new Set(['instructions', 'questions', 'agents/worker.md']);
const originOf = (part: string): SkillOrigin => (settings.skillsRepo && fromRepo.has(part) ? 'repo' : 'builtin');
const skillMeta: Record<string, { description: string; hasEvals: boolean }> = {
  questions: { description: 'Ask batched, branching question trees.', hasEvals: true },
  ship: { description: 'Event-driven /ship stages run by separate agents.', hasEvals: false },
  verify: { description: 'Final validation with a screenshot report.', hasEvals: true },
};

const notify: Record<string, boolean> = {
  questions_waiting: true,
  pr_ready: true,
  run_failed: true,
  run_paused: true,
  usage_limited: false,
  job_done: false,
  merged: false,
  github_token: true,
  skills_update: true,
  ci_failure: true,
  planned_wait: false,
};

// ---------- event bus ----------

const sinks = new Set<(e: ServerEvent) => void>();
function emit(e: ServerEvent) {
  sinks.forEach((s) => s(e));
}

function touch(t: Ticket) {
  t.updatedAt = new Date().toISOString();
  emit({ type: 'ticket', projectId: t.projectId, ticketId: t.id, data: t });
}

const liveLines: [EventKind, string][] = [
  ['tool_call', 'Bash go test ./internal/github/...'],
  ['tool_result', 'ok  github.com/s1n7ax/sprintmind/internal/github 0.41s'],
  ['thinking', 'Tests pass. Next: run the race detector before pushing.'],
  ['tool_call', 'Bash go test -race ./...'],
  ['tool_result', 'ok  (14 packages)'],
  ['text', 'All green. Pushing the branch and opening a draft PR.'],
  ['tool_call', 'mcp__app__push_branch'],
  ['system', 'Pushed ra/102-push-retry.'],
];

// ---------- routing ----------

function find<T>(xs: T[], pred: (x: T) => boolean, what: string): T {
  const x = xs.find(pred);
  if (!x) throw new ApiError(404, `${what} not found`);
  return x;
}

// Stored links: `from` depends on `to`, or the two are related.
type MockLink = { id: number; from: number; to: number; kind: 'depends_on' | 'related' };
const links: MockLink[] = [];
let nextLink = 1;

function linksOf(id: number): TicketLink[] {
  return links
    .filter((l) => l.from === id || l.to === id)
    .map((l) => {
      const otherId = l.from === id ? l.to : l.from;
      const o = tickets.find((x) => x.id === otherId);
      const kind = l.from === id || l.kind === 'related' ? l.kind : 'blocks';
      return o
        ? { id: l.id, kind, ticketId: o.id, title: o.title, issue: o.issue, status: o.status, statusNote: o.statusNote }
        : { id: l.id, kind, ticketId: otherId, title: `ticket ${otherId}`, deleted: true };
    });
}

function addMockLink(id: number, to: number, kind: string) {
  const t = find(tickets, (x) => x.id === id, 'ticket');
  const o = tickets.find((x) => x.id === to);
  if (!o) throw new ApiError(400, `invalid request: ticket ${to} does not exist`);
  if (to === id) throw new ApiError(400, 'invalid request: a ticket cannot depend on itself');
  if (o.projectId !== t.projectId) throw new ApiError(400, 'invalid request: links are only between tickets of the same project');
  if (o.kind === 'job' || t.kind === 'job') throw new ApiError(400, 'invalid request: jobs (scheduled runs) cannot have links');
  if (kind === 'related') {
    links.push({ id: nextLink++, from: id, to, kind: 'related' });
    return;
  }
  const [from, dep] = kind === 'blocks' ? [to, id] : [id, to];
  const reach = (a: number, seen = new Set<number>()): boolean =>
    a === from || links.some((l) => l.kind === 'depends_on' && l.from === a && !seen.has(l.to) && (seen.add(l.to), reach(l.to, seen)));
  if (reach(dep)) throw new ApiError(400, 'invalid request: that would make a dependency loop');
  links.push({ id: nextLink++, from, to: dep, kind: 'depends_on' });
}

/** Whether a ticket's title and idea can be edited: no run of it ever started. */
function editable(t: Ticket) {
  return t.kind === 'ticket' && !runs.some((r) => r.ticketId === t.id && (r.startedAt || r.status !== 'failed'));
}

function detail(id: number) {
  const t = find(tickets, (x) => x.id === id, 'ticket');
  const out: Record<string, unknown> = {
    ticket: t,
    rounds: rounds.filter((r) => r.ticketId === id).sort((a, b) => a.n - b.n),
    runs: runs.filter((r) => r.ticketId === id),
    prototypes: prototypes[id] ?? [],
    links: linksOf(id),
    images: (images[id] ?? []).filter((im) => !im.removed).map(({ removed: _, ...im }) => im),
    changeRequests: changeRequests[id] ?? [],
    editable: editable(t),
    roundFiles: Object.fromEntries(
      rounds.flatMap((r) => (r.ticketId === id ? (r.files ?? []) : [])).flatMap((f) => (roundFileRecords[f] ? [[f, roundFileRecords[f]]] : [])),
    ),
  };
  if (proofs[id]) {
    out.proof = proofs[id];
    out.proofFiles = proofFilesOf(proofs[id]);
  }
  if (preview?.ticketId === id) out.preview = preview;
  const from = drafts.find((d) => d.ticketId === id);
  if (from) out.fromConversation = from.conversationId;
  return out;
}

// ---------- change requests ----------

const changeRequests: Record<number, ChangeRequest[]> = {};

// ---------- images ----------

const images: Record<number, (TicketImage & { removed?: boolean })[]> = {};
const uploads: Record<string, TicketImage> = {};
let imageSeq = 0;

/** Stores an uploaded file the way the server does (type and size checked) and returns its artifact id. */
function storeImage(body: unknown): TicketImage {
  const file = body instanceof FormData ? body.get('file') : null;
  if (!(file instanceof File)) throw new ApiError(400, 'no image in the request (form field "file")');
  if (!['image/jpeg', 'image/png', 'image/webp', 'image/gif'].includes(file.type))
    throw new ApiError(400, 'invalid request: only images (JPEG, PNG, WebP, GIF) can be attached');
  if (file.size > MAX_IMAGE_MB << 20) throw new ApiError(400, `invalid request: each image can be at most ${MAX_IMAGE_MB} MB`);
  const id = `img-${++imageSeq}`;
  artifacts[id] = URL.createObjectURL(file);
  return { n: 0, artifactId: id, name: file.name, mime: file.type, size: file.size, createdAt: new Date().toISOString() };
}

function attach(ticketId: number, im: TicketImage): TicketImage {
  const list = (images[ticketId] ??= []);
  if (list.filter((x) => !x.removed).length >= MAX_IMAGES) throw new ApiError(400, `invalid request: a ticket can have at most ${MAX_IMAGES} images`);
  const out = { ...im, n: (list.at(-1)?.n ?? 0) + 1 };
  list.push(out);
  return out;
}

function activeRun(id: number): Run | undefined {
  return runs.filter((r) => r.ticketId === id && ['queued', 'running', 'paused'].includes(r.status)).at(-1);
}

type Handler = (m: RegExpMatchArray, body: any, query: URLSearchParams) => unknown;
const routes: [string, RegExp, Handler][] = [];
const on = (method: string, re: string, h: Handler) => routes.push([method, new RegExp(`^${re}$`), h]);

// Made-up server load, moving a little every 10 s like the real sampler.
let system: SystemSample = { cpu: 12, ram: 64, diskUsed: 16.2 * 1024 ** 3, diskTotal: 24.5 * 1024 ** 3 };
function nextSystem(): SystemSample {
  const drift = (v: number) => Math.max(0, Math.min(100, Math.round(v + (Math.random() - 0.5) * 12)));
  system = { ...system, cpu: drift(system.cpu ?? 12), ram: drift(system.ram ?? 64) };
  return system;
}

/** The working list: started ticket and job runs that are running or paused, as the server builds it. */
function workingList(): AppState['working'] {
  return runs.flatMap((run) => {
    const t = tickets.find((x) => x.id === run.ticketId);
    const p = t && projects.find((x) => x.id === t.projectId);
    if (!t || !p || t.kind === 'manager' || !run.startedAt || (run.status !== 'running' && run.status !== 'paused')) return [];
    return [{ projectId: p.id, projectName: p.name, ticketId: t.id, title: t.title, kind: t.kind, lane: inQuestionLane(t), run: { ...run } }];
  });
}

on('GET', '/api/state', (): AppState => ({
  version: 'mock',
  projects,
  accounts: [...accounts].sort((a, b) => a.priority - b.priority),
  githubTokens,
  settings,
  models,
  efforts,
  imageModels,
  vapidPublicKey: MOCK_VAPID,
  preview,
  activeRuns: runs.filter((r) => r.status === 'running').length,
  draining: false,
  statuses: [...STATUSES],
  waiting: tickets.reduce<AppState['waiting']>((w, t) => {
    if (t.status === 'needs_input' || t.status === 'in_review' || t.status === 'failed') {
      const c = (w[t.projectId] ??= {});
      c[t.status] = (c[t.status] ?? 0) + 1;
    }
    return w;
  }, {}),
  notifyEvents: { questions_waiting: true, pr_ready: true, run_failed: true, run_paused: true, usage_limited: false, job_done: false, merged: false, manager_notice: true, github_token: true, skills_update: true, ci_failure: true, planned_wait: false },
  system,
  working: workingList(),
}));
on('GET', '/api/projects', () => projects);
function addProject(repo: string, b: Record<string, any>): Project {
  const p: Project = {
    id: Math.max(...projects.map((x) => x.id)) + 1,
    name: b.name || repo.split('/')[1],
    repo,
    defaultBranch: 'main',
    agent: b.agent || 'claude',
    model: b.model,
    effort: b.effort,
    runTimeoutMinutes: 0,
    managerChecks: true,
    managerCheckHours: 24,
    ciWatch: false,
    createdAt: new Date().toISOString(),
  };
  projects.push(p);
  return p;
}
on('POST', '/api/projects', (_m, b) => {
  const repo = String(b.repo).trim();
  if (!/^[^/]+\/[^/]+$/.test(repo)) throw new ApiError(400, 'repo must be owner/name');
  return addProject(repo, b);
});
on('PATCH', '/api/projects/(\\d+)', (m, b) => Object.assign(find(projects, (p) => p.id === +m[1], 'project'), b));
on('DELETE', '/api/projects/(\\d+)', (m) => {
  projects.splice(projects.findIndex((p) => p.id === +m[1]), 1);
  return { deleted: true };
});
/** As the server: Done holds the newest 10 tickets and, on their own, the newest 10 jobs. */
const DONE_LIMIT = 10;
on('GET', '/api/projects/(\\d+)/board', (m) => {
  const projectId = +m[1];
  const columns = Object.fromEntries(STATUSES.map((s) => [s, [] as Ticket[]])) as Record<Status, Ticket[]>;
  const done: Partial<Record<Ticket['kind'], number>> = {};
  let olderDone = false;
  tickets
    .filter((t) => t.projectId === projectId)
    .sort((a, b) => b.updatedAt.localeCompare(a.updatedAt))
    .forEach((t) => {
      if (t.status === 'done') {
        const n = done[t.kind] ?? 0;
        if (n === DONE_LIMIT) {
          olderDone = true;
          return;
        }
        done[t.kind] = n + 1;
      }
      columns[t.status].push(t);
    });
  return { projectId, columns, doneLimit: DONE_LIMIT, olderDone };
});
on('POST', '/api/projects/(\\d+)/tickets', (m, b) => {
  if (!String(b.idea ?? '').trim()) throw new ApiError(400, 'invalid request: an idea is required');
  const t = ticket({
    id: Math.max(...tickets.map((x) => x.id)) + 1,
    projectId: +m[1],
    title: b.title || String(b.idea).split('\n')[0].slice(0, 72),
    idea: b.idea,
    status: b.start ? 'ready' : 'backlog',
    stage: 'explore',
    agent: b.agent,
    model: b.model,
    effort: b.effort,
    prototypes: b.prototypes,
    startAt: b.startAt,
    createdAt: new Date().toISOString(),
  });
  const ups: string[] = b.images ?? [];
  if (ups.some((id) => !uploads[id])) throw new ApiError(400, 'invalid request: an image upload is missing or expired; add the image again');
  tickets.push(t);
  for (const id of ups) {
    attach(t.id, uploads[id]);
    delete uploads[id];
  }
  for (const to of b.dependsOn ?? []) addMockLink(t.id, to, 'depends_on');
  for (const to of b.related ?? []) addMockLink(t.id, to, 'related');
  emit({ type: 'board', projectId: t.projectId });
  return t;
});
on('POST', '/api/tickets/(\\d+)/links', (m, b) => {
  addMockLink(+m[1], +b.to, b.kind);
  return { links: linksOf(+m[1]) };
});
on('DELETE', '/api/tickets/(\\d+)/links/(\\d+)', (m) => {
  const i = links.findIndex((l) => l.id === +m[2]);
  if (i < 0) throw new ApiError(404, 'link not found');
  links.splice(i, 1);
  return { links: linksOf(+m[1]) };
});
on('POST', '/api/projects/(\\d+)/uploads', (_m, b) => {
  const im = storeImage(b);
  uploads[im.artifactId] = im;
  return { id: im.artifactId };
});
on('POST', '/api/tickets/(\\d+)/images', (m, b) => attach(find(tickets, (x) => x.id === +m[1], 'ticket').id, storeImage(b)));
on('DELETE', '/api/tickets/(\\d+)/images/(\\d+)', (m) => {
  const im = (images[+m[1]] ?? []).find((x) => x.n === +m[2] && !x.removed);
  if (!im) throw new ApiError(404, `image ${m[2]}: not found`);
  im.removed = true;
  return { removed: true };
});
on('GET', '/api/tickets/(\\d+)', (m) => detail(+m[1]));
on('PATCH', '/api/tickets/(\\d+)', (m, b) => {
  const t = find(tickets, (x) => x.id === +m[1], 'ticket');
  const { clearStartAt, ...rest } = b;
  if (rest.title !== undefined || rest.idea !== undefined) {
    if (!editable(t)) throw new ApiError(409, 'the ticket has already started: its title and idea can no longer be edited');
    if (rest.idea !== undefined && !rest.idea.trim()) throw new ApiError(400, 'invalid request: the idea is empty');
    const idea = (rest.idea ?? t.idea).trim();
    rest.title = (rest.title ?? t.title).trim() || idea.split('\n')[0].trim().slice(0, 72);
    rest.idea = idea;
  }
  Object.assign(t, rest);
  if (clearStartAt) delete t.startAt;
  touch(t);
  return t;
});
on('DELETE', '/api/tickets/(\\d+)', (m) => {
  const i = tickets.findIndex((x) => x.id === +m[1]);
  const [t] = tickets.splice(i, 1);
  emit({ type: 'board', projectId: t.projectId });
  return { deleted: true };
});
/** Closes a run's open pause, adding it to the time it sat paused. */
function unpause(run: Run) {
  if (run.pausedAt) run.pausedMs = (run.pausedMs ?? 0) + Date.now() - new Date(run.pausedAt).getTime();
  delete run.pausedAt;
}

/** Ends a planned wait; the handover note stays for the next run. */
function endPlannedWait(t: Ticket) {
  if (!t.inPlannedWait) return;
  delete t.inPlannedWait;
  delete t.waitUntil;
}

on('POST', '/api/tickets/(\\d+)/(start|pause|resume|stop|continue|retry|reverify)', (m) => {
  const t = find(tickets, (x) => x.id === +m[1], 'ticket');
  const run = activeRun(t.id);
  switch (m[2]) {
    case 'start':
      t.status = 'ready';
      delete t.startAt;
      break;
    case 'pause':
      if (!run) throw new ApiError(409, 'no active run');
      run.status = 'paused';
      run.pausedAt ??= new Date().toISOString();
      t.statusNote = 'Paused by you.';
      emit({ type: 'run', projectId: t.projectId, ticketId: t.id, data: { ...run } });
      break;
    case 'resume':
      if (!run) throw new ApiError(409, 'no active run');
      run.status = 'running';
      unpause(run);
      delete t.statusNote;
      emit({ type: 'run', projectId: t.projectId, ticketId: t.id, data: { ...run } });
      break;
    case 'stop':
      if (run) {
        run.status = 'stopped';
        run.finishedAt = new Date().toISOString();
        unpause(run);
      }
      t.status = 'backlog';
      t.statusNote = 'Stopped by you.';
      endPlannedWait(t);
      break;
    case 'continue':
      if (!t.inPlannedWait) throw new ApiError(400, 'only a ticket in a planned wait can be continued now');
      t.status = 'ready';
      t.statusNote = 'continued before its time';
      endPlannedWait(t);
      break;
    case 'retry':
      t.status = 'ready';
      t.fixRounds = 0;
      delete t.statusNote;
      break;
    case 'reverify':
      if (run) {
        run.status = 'stopped';
        run.finishedAt = new Date().toISOString();
        unpause(run);
      }
      t.stage = 'ci';
      t.status = 'waiting';
      t.statusNote = 're-verify: waiting for CI';
      break;
  }
  touch(t);
  return t;
});
on('POST', '/api/tickets/(\\d+)/wont-do', (m, b: { reason?: string }) => {
  const t = find(tickets, (x) => x.id === +m[1], 'ticket');
  if (t.status === 'done') throw new ApiError(400, 'invalid request: ticket is done');
  const run = activeRun(t.id);
  if (run) run.status = 'stopped';
  for (const r of rounds) if (r.ticketId === t.id && !r.completedAt) r.completedAt = new Date().toISOString();
  t.status = 'done';
  t.wontDoAt = new Date().toISOString();
  t.wontDoReason = b?.reason?.trim() || undefined;
  t.wontDoClosedIssue = !!t.issue;
  t.wontDoClosedPr = !!t.pr;
  t.statusNote = "won't do";
  touch(t);
  return t;
});
on('POST', '/api/tickets/(\\d+)/request-changes', (m, b: { note?: string; images?: string[] }) => {
  const t = find(tickets, (x) => x.id === +m[1], 'ticket');
  const note = b?.note?.trim() ?? '';
  if (!note) throw new ApiError(400, 'invalid request: the note is required: say what should change');
  if (t.status !== 'in_review' || t.wontDoAt) throw new ApiError(400, `invalid request: ticket is ${t.status}; changes can be requested only on a ticket in review`);
  const ups = b.images ?? [];
  if (ups.some((id) => !uploads[id])) throw new ApiError(400, 'invalid request: an image upload is missing or expired; add the image again');
  if ((images[t.id] ?? []).filter((x) => !x.removed).length + ups.length > MAX_IMAGES)
    throw new ApiError(400, `invalid request: a ticket can have at most ${MAX_IMAGES} images; remove an image from the ticket first`);
  const nums = ups.map((id) => {
    const im = attach(t.id, uploads[id]);
    delete uploads[id];
    return im.n;
  });
  const list = (changeRequests[t.id] ??= []);
  list.push({ ticketId: t.id, n: list.length + 1, note, images: nums, createdAt: new Date().toISOString() });
  t.status = 'ready';
  t.stage = 'fix';
  t.fixRounds = 0;
  delete t.verifiedSha;
  t.statusNote = 'changes requested';
  touch(t);
  emit({ type: 'board', projectId: t.projectId });
  return t;
});
on('POST', '/api/tickets/(\\d+)/reopen', (m) => {
  const t = find(tickets, (x) => x.id === +m[1], 'ticket');
  if (!t.wontDoAt) throw new ApiError(400, "invalid request: only a won't-do ticket can be reopened");
  t.status = 'backlog';
  delete t.wontDoAt;
  delete t.wontDoReason;
  delete t.wontDoClosedIssue;
  delete t.wontDoClosedPr;
  t.statusNote = 'reopened';
  touch(t);
  return t;
});
on('PUT', '/api/tickets/(\\d+)/rounds/(\\d+)/answers/([^/]+)', (m, b: Answer) => {
  const t = find(tickets, (x) => x.id === +m[1], 'ticket');
  if (t.wontDoAt) throw new ApiError(400, "invalid request: the ticket is closed as won't do; reopen it first");
  const r = find(rounds, (x) => x.ticketId === t.id && x.n === +m[2], 'round');
  if (r.completedAt) throw new ApiError(400, `invalid request: round ${r.n} is already complete`);
  const qid = decodeURIComponent(m[3]);
  if (!r.tree.questions.some((q) => q.id === qid)) throw new ApiError(404, 'question not found');
  if (!b.optionIds?.length && !b.text) delete r.answers[qid];
  else r.answers[qid] = b;
  return { round: r, completed: false, ticket: t };
});
on('POST', '/api/tickets/(\\d+)/rounds/(\\d+)/submit', (m) => {
  const t = find(tickets, (x) => x.id === +m[1], 'ticket');
  const r = find(rounds, (x) => x.ticketId === t.id && x.n === +m[2], 'round');
  if (r.completedAt) throw new ApiError(400, `invalid request: round ${r.n} is already complete`);
  if (!progress(r.tree, r.answers).complete) throw new ApiError(400, `invalid request: round ${r.n} has unanswered questions`);
  r.completedAt = new Date().toISOString();
  t.status = 'ready';
  t.stage = r.stage;
  touch(t);
  return { round: r, completed: true, ticket: t };
});
on('POST', '/api/tickets/(\\d+)/rounds/(\\d+)/rewind', (m) => {
  const t = find(tickets, (x) => x.id === +m[1], 'ticket');
  if (t.wontDoAt) throw new ApiError(400, "invalid request: the ticket is closed as won't do; reopen it first");
  if (runs.some((r) => r.ticketId === t.id && r.stage === 'build')) throw new ApiError(400, 'invalid request: building has started; rounds can no longer be changed');
  const r = find(rounds, (x) => x.ticketId === t.id && x.n === +m[2], 'round');
  if (r.purpose === 'spend_cap') throw new ApiError(400, 'invalid request: a spend-cap round cannot be changed');
  if (!r.completedAt) throw new ApiError(400, `invalid request: round ${r.n} is still open`);
  const run = activeRun(t.id);
  if (run) run.status = 'stopped';
  for (let i = rounds.length - 1; i >= 0; i--) if (rounds[i].ticketId === t.id && rounds[i].n > r.n) rounds.splice(i, 1);
  delete r.completedAt;
  if (r.stage === 'explore' || r.stage === 'design') {
    delete t.requirement;
    delete t.decisions;
    delete prototypes[t.id];
  }
  t.status = 'needs_input';
  // The stage that asked the round, as the server does.
  t.stage = r.purpose === 'requirement' ? 'explore' : r.purpose === 'design' ? 'design' : r.stage;
  t.statusNote = `changing round ${r.n}`;
  touch(t);
  return { round: r, completed: false, ticket: t };
});
on('POST', '/api/tickets/(\\d+)/message', (m, b) => {
  const run = activeRun(+m[1]);
  if (!run || run.id !== b.runId) throw new ApiError(409, 'this run has ended, so no agent is there to read the message', undefined, 'run_ended');
  const e: RunEvent = { ...ev(run.id, 'user', b.text, 0), data: { key: b.key } };
  runEvents.get(run.id)?.push(e);
  emit({ type: 'run_event', projectId: 1, ticketId: +m[1], data: e });
  return { sent: true };
});
on('GET', '/api/tickets/(\\d+)/runs', (m) => runs.filter((r) => r.ticketId === +m[1]));
on('GET', '/api/tickets/(\\d+)/runs/(\\d+)/events', (m, _b, q) => {
  const list = runEvents.get(+m[2]) ?? [];
  const after = +(q.get('after') ?? 0);
  const limit = +(q.get('limit') ?? 500);
  return list.filter((e) => e.id > after).slice(0, limit);
});
on('POST', '/api/tickets/(\\d+)/preview', (m, b) => {
  const p = (prototypes[+m[1]] ?? []).find((x) => x.name === b.prototype);
  if (!p) throw new ApiError(404, 'prototype not found');
  preview = { ticketId: +m[1], branch: p.branch, url: 'https://agent.tailnet.ts.net:8443/' };
  return preview;
});
on('DELETE', '/api/preview', () => {
  preview = null;
  return { stopped: true };
});
const ciWorkflows: Record<number, CIWorkflow[]> = {
  1: [
    { id: 1, name: 'ci', path: '.github/workflows/ci.yml', scheduled: false, watched: false, custom: false },
    { id: 2, name: 'daily', path: '.github/workflows/daily.yml', scheduled: true, watched: true, custom: false },
  ],
};
on('GET', '/api/projects/(\\d+)/ci-watch', (m) => ({ workflows: ciWorkflows[+m[1]] ?? [] }));
on('PUT', '/api/projects/(\\d+)/ci-watch/workflows/(\\d+)', (m, b) => {
  const w = find(ciWorkflows[+m[1]] ?? [], (x) => x.id === +m[2], 'workflow');
  w.watched = !!b.watch;
  w.custom = true;
  return { watch: w.watched };
});
on('GET', '/api/projects/(\\d+)/github', (m) => {
  const p = find(projects, (x) => x.id === +m[1], 'project');
  return +m[1] === 1 ? { repo: p.repo, pulls } : { repo: p.repo, pulls: [] };
});
on('POST', '/api/projects/(\\d+)/pulls/(\\d+)/merge', (m) => {
  const pr = find(pulls, (p) => p.number === +m[2], 'pull request');
  if (pr.draft) throw new ApiError(500, 'merge #' + pr.number + ': Pull Request is still a draft');
  pr.state = 'closed';
  pr.merged = true;
  const t = tickets.find((x) => x.pr === pr.number);
  if (t) {
    t.status = 'done';
    t.stage = 'merged';
    touch(t);
  }
  return { merged: true };
});
on('GET', '/api/projects/(\\d+)/schedules', (m) => schedules.filter((s) => s.projectId === +m[1]));
on('POST', '/api/projects/(\\d+)/schedules', (m, b) => {
  const s: Schedule = { ...b, id: ++scheduleId, projectId: +m[1], createdAt: new Date().toISOString(), nextRunAt: ahead(60) };
  schedules.push(s);
  return s;
});
on('PATCH', '/api/schedules/(\\d+)', (m, b) => Object.assign(find(schedules, (s) => s.id === +m[1], 'schedule'), b));
on('DELETE', '/api/schedules/(\\d+)', (m) => {
  schedules.splice(schedules.findIndex((s) => s.id === +m[1]), 1);
  return { deleted: true };
});
on('GET', '/api/accounts', () => [...accounts].sort((a, b) => a.priority - b.priority));
on('POST', '/api/accounts', (_m, b) => {
  if (!b.label || !b.token) throw new ApiError(400, 'an account needs a label and the token from `claude setup-token`');
  const a: Account = {
    id: Math.max(0, ...accounts.map((x) => x.id)) + 1,
    kind: 'claude',
    label: b.label,
    priority: b.priority ?? 0,
    warning: false,
    utilization: 0,
    needsSignIn: false,
    createdAt: new Date().toISOString(),
  };
  accounts.push(a);
  return a;
});
on('POST', '/api/accounts/chatgpt/signin', (_m, b) => {
  const id = Math.random().toString(16).slice(2);
  const state = Math.random().toString(36).slice(2);
  signIns.set(id, { state, accountId: b.accountId });
  const url = `https://auth.openai.com/api/accounts/authorize?client_id=dynamic_agent_client&agent_name_hint=Pi&state=${state}`;
  return { id, url, expiresAt: ahead(15), accountId: b.accountId };
});
on('POST', '/api/accounts/chatgpt/signin/(\\w+)', (m, b) => {
  const si = signIns.get(m[1]);
  if (!si) throw new ApiError(400, 'This sign-in expired. Get a new sign-in link, approve it in ChatGPT, and paste the address within 15 minutes.');
  let u: URL | null = null;
  try {
    u = new URL(String(b.address ?? '').trim());
  } catch {
    u = null;
  }
  if (!u || u.origin !== 'http://127.0.0.1:1455' || u.pathname !== '/auth/callback')
    throw new ApiError(400, 'Paste the whole address your browser landed on after you approved in ChatGPT; it starts with http://127.0.0.1:1455/auth/callback.');
  if (u.searchParams.get('state') !== si.state)
    throw new ApiError(400, 'This address is from another sign-in. Open the sign-in link shown here, approve it, and paste the address you land on.');
  signIns.delete(m[1]);
  if (si.accountId) {
    const a = find(accounts, (x) => x.id === si.accountId, 'account');
    a.needsSignIn = false;
    return a;
  }
  const mine = accounts.filter((x) => x.kind === 'chatgpt');
  const a: Account = {
    id: Math.max(0, ...accounts.map((x) => x.id)) + 1,
    kind: 'chatgpt',
    label: String(b.label ?? '').trim() || `ChatGPT ${mine.length + 1}`,
    priority: Math.max(-1, ...mine.map((x) => x.priority)) + 1,
    warning: false,
    utilization: 0,
    needsSignIn: false,
    createdAt: new Date().toISOString(),
  };
  accounts.push(a);
  return a;
});
on('PATCH', '/api/accounts/(\\d+)', (m, b) => {
  const a = find(accounts, (x) => x.id === +m[1], 'account');
  if (b.label !== undefined) a.label = b.label;
  if (b.priority !== undefined) a.priority = b.priority;
  if (b.clearLimited) {
    delete a.exhaustedTill;
    a.warning = false;
  }
  return a;
});
on('DELETE', '/api/accounts/(\\d+)', (m) => {
  accounts.splice(accounts.findIndex((a) => a.id === +m[1]), 1);
  return { deleted: true };
});
on('GET', '/api/github/tokens', () => githubTokens);
on('POST', '/api/github/tokens', (_m, b) => {
  const tok = String(b.token ?? '').trim();
  if (!tok.startsWith('github_pat_')) throw new ApiError(400, 'invalid request: GitHub rejected the token: Bad credentials; nothing was stored');
  const id = Math.max(0, ...githubTokens.map((x) => x.id)) + 1;
  const owner = `org${id}`;
  const t: GitHubToken = { id, label: b.label || owner, owner, repos: [`${owner}/app`, `${owner}/api`], broken: false, checkedAt: new Date().toISOString(), createdAt: new Date().toISOString() };
  githubTokens.push(t);
  return t;
});
on('DELETE', '/api/github/tokens/(\\d+)', (m) => {
  githubTokens.splice(githubTokens.findIndex((t) => t.id === +m[1]), 1);
  return { deleted: true };
});
on('GET', '/api/github/repos', (): GitHubRepoGroup[] => {
  const groups = new Map<string, GitHubRepoGroup>();
  for (const t of githubTokens) {
    if (t.broken) continue;
    for (const repo of t.repos) {
      const owner = repo.split('/')[0];
      const g = groups.get(owner) ?? { owner, repos: [] };
      groups.set(owner, g);
      if (!g.repos.some((r) => r.repo === repo)) g.repos.push({ repo, projectId: projects.find((p) => p.repo === repo)?.id });
    }
  }
  return [...groups.values()].sort((a, b) => a.owner.localeCompare(b.owner));
});
// New project. The mock's own account is s1n7ax; its Syntxio token is
// limited to selected repositories, so it does not reach what it creates.
on('POST', '/api/github/repos', (_m, b): NewProjectResult => {
  const owner = String(b.owner ?? '').trim();
  const name = String(b.name ?? '').trim().replace(/[^A-Za-z0-9._-]+/g, '-');
  if (!owner) throw new ApiError(400, 'pick the owner of the new repository');
  if (!name) throw new ApiError(400, 'type a name for the new repository');
  const tok = githubTokens.find((t) => !t.broken && t.owner.toLowerCase() === owner.toLowerCase());
  if (!tok) throw new ApiError(400, `no GitHub token reaches ${owner} — add one in Settings`);
  const repo = `${tok.owner}/${name}`;
  if (tok.repos.some((r) => r.toLowerCase() === repo.toLowerCase()))
    throw new ApiError(400, 'GitHub refused to create the repository: Repository creation failed. (name already exists on this account)');
  const org = tok.owner !== 's1n7ax';
  if (!org) tok.repos.push(repo);
  const p = addProject(repo, { agent: b.agent, model: b.model, effort: b.effort });
  const page = `https://github.com/${repo}`;
  const todo: SetupStep[] = [];
  if (org)
    todo.push({
      title: 'Give the token access to the repository',
      detail: `The GitHub token “${tok.label}” does not reach ${repo}, so this project's tickets cannot start yet. On GitHub, add the repository to the token's repository access.`,
      url: 'https://github.com/settings/personal-access-tokens',
    });
  todo.push({
    title: 'Protect the default branch',
    detail: 'Require a pull request before merging, and do not let the Actions bot bypass the rule.' + (b.private !== false ? ' Protected branches on a private repository need GitHub Pro or Team.' : ''),
    url: `${page}/settings/branches`,
  });
  if (org)
    todo.push({
      title: 'Check that the Actions token is read-only',
      detail:
        'Under Workflow permissions, choose “Read repository contents”, and leave “Allow GitHub Actions to create and approve pull requests” off. A new repository takes its organization\'s setting.',
      url: `${page}/settings/actions`,
    });
  return { project: p, todo };
});
on('GET', '/api/settings', () => settings);
on('PUT', '/api/settings', (_m, b) => {
  if (b.maxParallelRuns !== undefined) {
    const n = b.maxParallelRuns;
    if (!Number.isInteger(n) || n < 0 || n > 20) throw new ApiError(400, 'maxParallelRuns must be 0 (the server default) to 20');
  }
  if (b.questionLaneRuns !== undefined) {
    const n = b.questionLaneRuns;
    if (!Number.isInteger(n) || n < 0 || n > 5) throw new ApiError(400, 'questionLaneRuns must be 0 (no question lane) to 5');
  }
  if (b.dailyCapUsd !== undefined) settings.dailyCapUsd = b.dailyCapUsd;
  if (b.ticketCapUsd !== undefined) settings.ticketCapUsd = b.ticketCapUsd;
  if (b.piModels !== undefined) settings.piModels = b.piModels;
  if (b.skillsRepo !== undefined) {
    if (b.skillsRepo && !/^[\w.-]+\/[\w.-]+$/.test(b.skillsRepo)) throw new ApiError(400, `invalid skill request: "${b.skillsRepo}" is not a GitHub repository; write it as owner/name`);
    settings.skillsRepo = b.skillsRepo;
  }
  if (b.maxParallelRuns !== undefined) {
    settings.maxParallelRunsSet = b.maxParallelRuns > 0;
    settings.maxParallelRuns = b.maxParallelRuns || settings.maxParallelRunsDefault;
  }
  if (b.questionLaneRuns !== undefined) settings.questionLaneRuns = b.questionLaneRuns;
  return settings;
});
on('GET', '/api/skills/status', () =>
  settings.skillsRepo
    ? {
        repo: settings.skillsRepo,
        commit: '3f9c2a1d8e7b6c5a4f3e2d1c0b9a8f7e6d5c4b3a',
        fetchedAt: ago(42),
        checkedAt: ago(3),
        warning: `Could not update from the Agent config repo ${settings.skillsRepo}: dial tcp: i/o timeout. Runs keep using commit 3f9c2a1.`,
      }
    : {},
);
// Imported skills (skills.Import); the first has a newer commit upstream.
const importedFiles: Record<string, Record<string, string>> = {
  'frontend-design': { 'SKILL.md': '---\nname: frontend-design\ndescription: Create distinctive, production-grade frontend interfaces.\n---\n\n# Frontend design\n' },
};
let imports: SkillImport[] = [
  {
    id: 'a1b2c3d4e5f6',
    url: 'https://github.com/anthropics/skills/tree/main/skills/frontend-design',
    cloneUrl: 'https://github.com/anthropics/skills.git',
    path: 'skills/frontend-design',
    branch: 'main',
    commit: '0f1e2d3c4b5a69788796a5b4c3d2e1f00f1e2d3c',
    skills: [{ name: 'frontend-design', dir: 'skills/frontend-design' }],
    addedAt: ago(60 * 24 * 3),
    updatedAt: ago(60 * 24 * 3),
    latest: 'c82f95bc9d46711013adb11f692bcd915f559ce0',
    checkedAt: ago(2),
    compareUrl: 'https://github.com/anthropics/skills/compare/0f1e2d3c4b5a69788796a5b4c3d2e1f00f1e2d3c...c82f95bc9d46711013adb11f692bcd915f559ce0',
  },
];
on('GET', '/api/skills', (): SkillSummary[] => [
  ...configParts.map((p) => {
    const files = Object.keys(p.files);
    if (p.kind === 'instructions') return { kind: p.kind, name: p.name, description: p.description, files, hasEvals: false, origin: files.length ? originOf(p.kind) : undefined };
    return { kind: p.kind, name: p.name, description: p.description, files, hasEvals: false, origins: Object.fromEntries(files.map((f) => [f, originOf(`${p.kind}/${f}`)])) };
  }),
  ...Object.keys(skillFiles).map((name) => ({ kind: 'skill' as const, name, ...skillMeta[name], files: Object.keys(skillFiles[name]), origin: originOf(name) })),
  ...imports.flatMap((imp) =>
    imp.skills.map((sk) => ({
      kind: 'imported' as const,
      name: sk.name,
      description: 'Create distinctive, production-grade frontend interfaces.',
      files: Object.keys(importedFiles[sk.name] ?? { 'SKILL.md': '' }),
      hasEvals: false,
      import: imp.id,
      source: imp.url,
      commit: imp.commit,
    })),
  ),
]);
on('GET', '/api/skills/imports', () => imports);
on('POST', '/api/skills/imports/check', () => imports);
on('POST', '/api/skills/imports', (_m, b: { url: string }) => {
  if (!/^https:\/\//.test(b.url)) throw new ApiError(400, `invalid skill request: "${b.url}" is not an https git URL`);
  const name = b.url.replace(/\/+$/, '').split('/').pop() ?? 'skill';
  const commit = 'c82f95bc9d46711013adb11f692bcd915f559ce0';
  imports = [
    ...imports,
    { id: Math.random().toString(16).slice(2, 14), url: b.url, cloneUrl: b.url, branch: 'main', commit, latest: commit, skills: [{ name, dir: name }], addedAt: ago(0), updatedAt: ago(0), checkedAt: ago(0) },
  ];
  return imports;
});
on('POST', '/api/skills/imports/([^/]+)/update', (m) => {
  imports = imports.map((i) => (i.id === m[1] ? { ...i, commit: i.latest ?? i.commit, compareUrl: undefined, updatedAt: ago(0) } : i));
  return imports;
});
on('DELETE', '/api/skills/imports/([^/]+)', (m) => {
  imports = imports.filter((i) => i.id !== m[1]);
  return imports;
});
on('GET', '/api/skills/([^/]+)/files/(.+)', (m, _b, q) => {
  const name = decodeURIComponent(m[1]);
  const path = m[2].split('/').map(decodeURIComponent).join('/');
  const kind = q.get('kind');
  const content =
    kind === 'imported' ? (importedFiles[name]?.[path] ?? '') : kind ? configParts.find((p) => p.kind === kind)?.files[path] : skillFiles[name]?.[path];
  if (content === undefined) throw new ApiError(404, 'not found');
  return { content };
});
let bench: BenchmarkResult[] = [];
const benchDone = (skill: string, w: number, wo: number): BenchmarkResult => ({
  skill,
  status: 'done',
  with: w,
  without: wo,
  delta: w - wo,
  costUsd: 0,
  cases: [],
  verdict: w - wo > 0.1 ? 'keep' : w >= 0.7 && wo >= 0.7 ? 'remove?' : 'investigate',
  startedAt: ago(30),
  endedAt: ago(20),
});
on('GET', '/api/skills/benchmark', () => bench);
on('POST', '/api/skills/benchmark', () => {
  if (bench.some((r) => r.status === 'running')) throw new ApiError(400, 'invalid: a benchmark is already running');
  const started = Object.keys(skillMeta).filter((n) => skillMeta[n].hasEvals && skillFiles[n]);
  bench = started.map((skill) => ({ skill, status: 'running', with: 0, without: 0, delta: 0, costUsd: 0, cases: null, startedAt: new Date().toISOString() }));
  setTimeout(() => {
    bench = [benchDone('questions', 0.92, 0.41), benchDone('verify', 0.78, 0.74)].filter((r) => started.includes(r.skill));
  }, 6000);
  return { started };
});
on('GET', '/api/notifications', () => ({ prefs: notify, vapidPublicKey: MOCK_VAPID }));
on('PUT', '/api/notifications', (_m, b) => {
  Object.assign(notify, b.prefs);
  return { prefs: notify, vapidPublicKey: MOCK_VAPID };
});
on('POST', '/api/push/subscribe', () => ({ subscribed: true }));
on('POST', '/api/push/test', () => ({ sent: true }));

// ---------- the Manager ----------

const conversations: Conversation[] = [
  {
    ...ticket({ id: 501, title: "What's on the board?", status: 'done', stage: 'manager', kind: 'manager', updatedAt: ago(35) }),
    answering: false,
  },
  {
    ...ticket({ id: 502, title: '#104 failed more than a day ago', status: 'done', stage: 'manager', kind: 'manager', noticeKey: 'failed:#104', updatedAt: ago(26 * 60) }),
    answering: false,
    holdsNotice: true,
  },
  {
    ...ticket({ id: 503, title: 'Make a ticket to fix the flaky e2e test', status: 'done', stage: 'manager', kind: 'manager', updatedAt: ago(12) }),
    answering: false,
  },
  {
    // Long title, long tool calls and a code block: must still fit a phone's width.
    ...ticket({ id: 504, title: 'On this project we have a daily security check. When is it configured?', status: 'done', stage: 'manager', kind: 'manager', updatedAt: ago(3 * 1440) }),
    answering: false,
  },
];
const drafts: TicketDraft[] = [
  {
    id: 1,
    conversationId: 503,
    title: 'Fix the flaky e2e smoke test',
    idea: 'The Playwright smoke test fails about one run in five on CI.',
    prototypes: false,
    replacedBy: 2,
    createdAt: ago(15),
  },
  {
    id: 2,
    conversationId: 503,
    title: 'Fix the flaky e2e smoke test',
    idea: 'The Playwright smoke test fails about one run in five on CI: the board sometimes renders before the fake GitHub answers.\n\n- Make the test wait for the board to load\n- Run it 20 times in a row to prove it',
    model: 'sonnet',
    prototypes: false,
    createdAt: ago(12),
  },
  {
    id: 3,
    conversationId: 503,
    title: 'Retry the smoke test once on CI',
    idea: 'Until the flake is fixed, retry the smoke test once so CI stays green.',
    prototypes: false,
    createdAt: ago(11),
    links: [
      { kind: 'blocks', draftId: 4, title: 'Drop the smoke test retry' },
      { kind: 'related', ticketId: 102, title: 'Retry pushes when GitHub returns 502', issue: 44, status: 'working' },
    ],
  },
  {
    id: 4,
    conversationId: 503,
    title: 'Drop the smoke test retry',
    idea: 'Once the flake is fixed, remove the retry again.',
    prototypes: false,
    createdAt: ago(11),
    links: [
      { kind: 'depends_on', draftId: 3, title: 'Retry the smoke test once on CI' },
      { kind: 'depends_on', ticketId: 104, title: 'Export run log as markdown', status: 'backlog' },
    ],
  },
];
const convEvents: Record<number, RunEvent[]> = {
  501: [
    { id: 9001, runId: 951, kind: 'user', text: "What's on the board?", createdAt: ago(36) },
    { id: 9002, runId: 951, kind: 'tool_call', text: 'board', createdAt: ago(36) },
    { id: 9003, runId: 951, kind: 'tool_result', text: '{"tickets": [ … 5 tickets … ]}', createdAt: ago(36) },
    {
      id: 9004,
      runId: 951,
      kind: 'text',
      text: '**Needs input**\n- #101 Swipeable board columns on phones — design round waiting\n\n**Working**\n- #102 Show CI check names on cards\n\n**In review**\n- #103 Retry button on failed runs\n\n**Failed**\n- #104 — failed a day ago: the build run ended without opening a pull request.',
      createdAt: ago(35),
    },
  ],
  503: [
    { id: 9201, runId: 953, kind: 'user', text: 'Make a ticket to fix the flaky e2e test', createdAt: ago(16) },
    { id: 9202, runId: 953, kind: 'tool_call', text: 'search: flaky e2e', createdAt: ago(16) },
    { id: 9203, runId: 953, kind: 'tool_result', text: '[]', createdAt: ago(16) },
    { id: 9204, runId: 953, kind: 'text', text: 'No ticket on the board covers it. Here is a draft:', createdAt: ago(15) },
    { id: 9205, runId: 954, kind: 'user', text: 'Use sonnet for it', createdAt: ago(13) },
    { id: 9206, runId: 954, kind: 'text', text: 'Redone: it now runs on sonnet.', createdAt: ago(12) },
  ],
  502: [
    {
      id: 9101,
      runId: 952,
      kind: 'text',
      text: '**#104 failed more than a day ago**\n\n#104 failed 26 hours ago: the build run ended without opening a pull request. Retry it from the ticket, or ask me why it stopped.',
      createdAt: ago(26 * 60),
    },
  ],
  504: [
    { id: 9301, runId: 955, kind: 'user', text: 'On this project we have a daily security check. When is it configured?', createdAt: ago(3 * 1440 + 1) },
    { id: 9302, runId: 955, kind: 'tool_call', text: 'Grep {"pattern":"schedule|cron","path":"/var/lib/sprintmind/projects/2/work/19/.github/workflows","output_mode":"content"}', createdAt: ago(3 * 1440 + 1) },
    { id: 9303, runId: 955, kind: 'tool_result', text: '/var/lib/sprintmind/projects/2/work/19/.github/workflows/daily.yml:5:    - cron: "17 4 * * *"', createdAt: ago(3 * 1440 + 1) },
    { id: 9304, runId: 955, kind: 'tool_call', text: 'Read {"file_path":"/var/lib/sprintmind/projects/2/work/19/.github/workflows/daily.yml"}', createdAt: ago(3 * 1440 + 1) },
    {
      id: 9305,
      runId: 955,
      kind: 'text',
      text: 'It runs **every day at 04:17 UTC**. It is set in `.github/workflows/daily.yml:4-6`:\n\n```yaml\non:\n  schedule:\n    - cron: "17 4 * * *"  # govulncheck, npm-audit, closure-vulns and update-flake-lock run from /var/lib/sprintmind/projects/2/work/19\n  workflow_dispatch:\n```',
      createdAt: ago(3 * 1440),
    },
  ],
};

// Like the server: the newest message of the user or reply of the Manager, or the creation time.
const lastMessageAt = (c: Conversation) => convEvents[c.id]?.filter((e) => e.kind === 'user' || e.kind === 'text').at(-1)?.createdAt ?? c.createdAt;
on('GET', '/api/projects/(\\d+)/manager', (m) => ({
  conversations: conversations
    .filter((c) => c.projectId === +m[1])
    .map((c) => ({ ...c, lastMessageAt: lastMessageAt(c), key: (convEvents[c.id]?.find((e) => e.kind === 'user')?.data as MessageData | undefined)?.conversation }))
    .sort((a, b) => b.lastMessageAt.localeCompare(a.lastMessageAt)),
  checks: { on: find(projects, (p) => p.id === +m[1], 'project').managerChecks, hours: find(projects, (p) => p.id === +m[1], 'project').managerCheckHours, nextAt: new Date(Date.now() + 6 * 3600e3).toISOString() },
}));
function mockReply(c: Conversation, text: string, data: MessageData) {
  const about = tickets.find((t) => t.id === data.ticket);
  const user: RunEvent = { id: ++eventId, runId: 990, kind: 'user', text, data, createdAt: new Date().toISOString() };
  (convEvents[c.id] ??= []).push(user);
  c.status = 'working';
  c.answering = true;
  emit({ type: 'run_event', projectId: c.projectId, ticketId: c.id, data: user });
  emit({ type: 'conversation', projectId: c.projectId, ticketId: c.id, data: c });
  setTimeout(() => {
    const steps: [EventKind, string][] = [
      ['tool_call', 'Bash: which go node npm && go version'],
      ['tool_result', '/usr/bin/go\n/usr/bin/node\n/usr/bin/npm\ngo version go1.27.3 linux/amd64'],
      ['text', about ? `You have #${about.id} open, **${about.title}**. It is in **${about.status.replace('_', ' ')}**, at the ${about.stage} stage.` : 'Yes — `go`, `node` and `npm` are on PATH (go 1.27.3). See #102 for the last build that used them.'],
    ];
    for (const [kind, t] of steps) {
      const e: RunEvent = { id: ++eventId, runId: 990, kind, text: t, createdAt: new Date().toISOString() };
      convEvents[c.id].push(e);
      emit({ type: 'run_event', projectId: c.projectId, ticketId: c.id, data: e });
    }
    c.status = 'done';
    c.answering = false;
    c.updatedAt = new Date().toISOString();
    emit({ type: 'conversation', projectId: c.projectId, ticketId: c.id, data: c });
  }, 1500);
}
on('POST', '/api/projects/(\\d+)/manager', (m, b) => {
  const c: Conversation = {
    ...ticket({ id: Math.max(...conversations.map((x) => x.id)) + 1, projectId: +m[1], title: String(b.text).split('\n')[0].slice(0, 72), status: 'done', stage: 'manager', kind: 'manager', agent: b.agent, model: b.model, effort: b.effort }),
    answering: false,
  };
  conversations.push(c);
  mockReply(c, b.text, { key: b.key, conversation: b.conversationKey, ticket: b.ticketId });
  return c;
});
on('GET', '/api/manager/(\\d+)', (m) => ({
  conversation: find(conversations, (c) => c.id === +m[1], 'conversation'),
  events: convEvents[+m[1]] ?? [],
  drafts: drafts.filter((d) => d.conversationId === +m[1]),
}));
on('POST', '/api/manager/(\\d+)/drafts/(\\d+)/create', (m, b) => {
  const d = find(drafts, (x) => x.id === +m[2] && x.conversationId === +m[1], 'draft');
  if (d.ticketId) return d;
  if (d.replacedBy) throw new ApiError(400, 'invalid request: this draft was redone; create the newer one');
  const first = (d.links ?? []).filter((l) => l.kind === 'depends_on' && l.draftId);
  if (first.length) throw new ApiError(400, `invalid request: create "${first[0].title}" first: this draft depends on it`);
  const c = find(conversations, (x) => x.id === d.conversationId, 'conversation');
  const p = find(projects, (x) => x.id === c.projectId, 'project');
  const t = ticket({
    id: Math.max(...tickets.map((x) => x.id)) + 1,
    projectId: p.id,
    title: d.title,
    idea: d.idea,
    status: b?.start ? 'ready' : 'backlog',
    stage: 'explore',
    agent: d.agent || p.agent,
    model: d.model || p.model,
    effort: d.effort || p.effort,
    prototypes: d.prototypes,
    createdAt: new Date().toISOString(),
  });
  tickets.push(t);
  d.ticketId = t.id;
  emit({ type: 'board', projectId: t.projectId });
  emit({ type: 'draft', projectId: t.projectId, ticketId: c.id, data: d });
  // Drafts linked to it now link to its ticket.
  for (const o of drafts) {
    const ls = (o.links ?? []).filter((l) => l.draftId === d.id);
    for (const l of ls) Object.assign(l, { draftId: undefined, ticketId: t.id, status: t.status });
    if (ls.length) emit({ type: 'draft', projectId: t.projectId, ticketId: c.id, data: o });
  }
  return d;
});
on('PATCH', '/api/manager/(\\d+)', (m, b) => Object.assign(find(conversations, (c) => c.id === +m[1], 'conversation'), b));
on('DELETE', '/api/manager/(\\d+)', (m) => {
  const c = find(conversations, (x) => x.id === +m[1], 'conversation');
  conversations.splice(conversations.indexOf(c), 1);
  emit({ type: 'conversation', projectId: c.projectId, ticketId: c.id });
  return { deleted: true };
});
on('POST', '/api/projects/(\\d+)/manager/delete', (m, b) => {
  const ids = new Set<number>(b.ids);
  const gone = conversations.filter((c) => c.projectId === +m[1] && ids.has(c.id));
  for (const c of gone) {
    conversations.splice(conversations.indexOf(c), 1);
    emit({ type: 'conversation', projectId: c.projectId, ticketId: c.id });
  }
  return { deleted: gone.length };
});
on('POST', '/api/manager/(\\d+)/messages', (m, b) => {
  mockReply(find(conversations, (c) => c.id === +m[1], 'conversation'), b.text, { key: b.key, ticket: b.ticketId });
  return { sent: true };
});
on('POST', '/api/manager/(\\d+)/stop', () => ({ stopped: true }));

/** Answers requests from in-memory data. */
export const mockTransport: Transport = async (method, path, body) => {
  await new Promise((r) => setTimeout(r, 80));
  const [p, qs] = path.split('?');
  for (const [m, re, h] of routes) {
    if (m !== method) continue;
    const match = p.match(re);
    if (match) {
      const arg = body === undefined || body instanceof FormData ? body : structuredClone(body);
      const out = await h(match, arg, new URLSearchParams(qs));
      return out === undefined ? undefined : structuredClone(out);
    }
  }
  throw new ApiError(404, `mock: no route for ${method} ${p}`);
};

// ---------- artifacts ----------

function shot(title: string, hue: number, layout: 'top' | 'dock' | 'board' | 'card'): string {
  const cols = [0, 1, 2]
    .map(
      (i) =>
        `<rect x="${18 + i * 6}" y="${(layout === 'top' ? 118 : 70) + i * 92}" width="${354 - i * 12}" height="80" rx="10" fill="hsl(${hue} 30% ${96 - i * 3}%)" stroke="hsl(${hue} 30% 80%)"/>` +
        `<rect x="${32 + i * 6}" y="${(layout === 'top' ? 134 : 86) + i * 92}" width="${180 - i * 20}" height="10" rx="5" fill="hsl(${hue} 20% 40%)"/>` +
        `<rect x="${32 + i * 6}" y="${(layout === 'top' ? 154 : 106) + i * 92}" width="60" height="16" rx="8" fill="hsl(${hue} 70% 85%)"/>`,
    )
    .join('');
  const tabs =
    layout === 'top'
      ? [0, 1, 2, 3].map((i) => `<rect x="${16 + i * 92}" y="72" width="84" height="28" rx="14" fill="${i === 1 ? `hsl(${hue} 70% 45%)` : `hsl(${hue} 20% 88%)`}"/>`).join('')
      : layout === 'dock'
        ? `<rect x="0" y="700" width="390" height="56" fill="hsl(${hue} 30% 92%)"/>` +
          [0, 1, 2, 3].map((i) => `<rect x="${16 + i * 92}" y="712" width="84" height="32" rx="16" fill="${i === 0 ? `hsl(${hue} 70% 45%)` : '#fff'}"/>`).join('')
        : '';
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="390" height="844" viewBox="0 0 390 844"><rect width="390" height="844" fill="hsl(${hue} 25% 98%)"/><rect width="390" height="56" fill="hsl(${hue} 40% 22%)"/><text x="18" y="35" font-family="sans-serif" font-size="17" fill="#fff">${title}</text>${tabs}${cols}<rect y="772" width="390" height="72" fill="hsl(${hue} 20% 94%)"/></svg>`;
  return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`;
}

// Readable screenshots for the proof mock: a Manager chat before the change
// (an error) and after it (a draft ticket card), on desktop and on a phone.
const svgUrl = (w: number, h: number, body: string): string =>
  `data:image/svg+xml;charset=utf-8,${encodeURIComponent(`<svg xmlns="http://www.w3.org/2000/svg" width="${w}" height="${h}" viewBox="0 0 ${w} ${h}" font-family="sans-serif">${body}</svg>`)}`;

function managerDesktop(state: 'error' | 'draft'): string {
  const reply =
    state === 'error'
      ? `<rect x="60" y="330" width="900" height="120" rx="18" fill="#fde2e2" stroke="#d04848" stroke-width="3"/><text x="100" y="404" font-size="36" fill="#a02020">⚠ Reply failed: unknown tool propose_ticket</text>`
      : `<rect x="60" y="330" width="900" height="440" rx="22" fill="#fff" stroke="#b8c2d8" stroke-width="3"/>` +
        `<text x="100" y="390" font-size="24" letter-spacing="3" fill="#6b7590">DRAFT TICKET</text>` +
        `<text x="100" y="456" font-size="48" font-weight="bold" fill="#1b2235">Fix the flaky e2e test</text>` +
        `<text x="100" y="520" font-size="30" fill="#3a4258">The board drag test fails about one run</text>` +
        `<text x="100" y="562" font-size="30" fill="#3a4258">in five. Make it wait for the drop.</text>` +
        `<rect x="100" y="612" width="250" height="52" rx="26" fill="#dff3e4"/><text x="225" y="647" text-anchor="middle" font-size="26" fill="#1d6b35">Goes to Backlog</text>` +
        `<rect x="700" y="680" width="220" height="70" rx="14" fill="#2f5bd3"/><text x="810" y="726" text-anchor="middle" font-size="34" font-weight="bold" fill="#fff">Create</text>`;
  return svgUrl(
    1440,
    900,
    `<rect width="1440" height="900" fill="#f4f6fb"/><rect width="1440" height="76" fill="#1f2a44"/>` +
      `<text x="40" y="50" font-size="30" font-weight="bold" fill="#fff">Sprintmind</text>` +
      `<text x="1120" y="50" font-size="28" fill="#aab4cc">Board</text><text x="1240" y="50" font-size="28" font-weight="bold" fill="#fff">Manager</text>` +
      `<text x="60" y="160" font-size="48" font-weight="bold" fill="#1b2235">Manager</text>` +
      `<rect x="760" y="200" width="620" height="90" rx="24" fill="#2f5bd3"/><text x="790" y="256" font-size="30" fill="#fff">Make a ticket to fix the flaky e2e test</text>` +
      reply +
      `<rect x="60" y="810" width="1320" height="64" rx="16" fill="#fff" stroke="#c8d0e0" stroke-width="2"/><text x="90" y="852" font-size="26" fill="#9aa3b8">Ask the Manager…</text>`,
  );
}

function managerPhone(state: 'error' | 'draft' | 'sideways'): string {
  const wide = state === 'sideways';
  const [w, h] = wide ? [844, 390] : [390, 844];
  const card = (x: number, y: number, width: number) =>
    `<rect x="${x}" y="${y}" width="${width}" height="250" rx="16" fill="#fff" stroke="#b8c2d8" stroke-width="2"/>` +
    `<text x="${x + 18}" y="${y + 34}" font-size="14" letter-spacing="2" fill="#6b7590">DRAFT TICKET</text>` +
    `<text x="${x + 18}" y="${y + 72}" font-size="26" font-weight="bold" fill="#1b2235">Fix the flaky e2e test</text>` +
    `<text x="${x + 18}" y="${y + 110}" font-size="18" fill="#3a4258">The board drag test fails about</text>` +
    `<text x="${x + 18}" y="${y + 136}" font-size="18" fill="#3a4258">one run in five.</text>` +
    `<rect x="${x + 18}" y="${y + 168}" width="160" height="36" rx="18" fill="#dff3e4"/><text x="${x + 98}" y="${y + 192}" text-anchor="middle" font-size="16" fill="#1d6b35">Goes to Backlog</text>` +
    `<rect x="${x + width - 150}" y="${y + 160}" width="130" height="52" rx="12" fill="#2f5bd3"/><text x="${x + width - 85}" y="${y + 194}" text-anchor="middle" font-size="22" font-weight="bold" fill="#fff">Create</text>`;
  const bubble = (x: number, y: number) =>
    `<rect x="${x}" y="${y}" width="284" height="76" rx="18" fill="#2f5bd3"/><text x="${x + 18}" y="${y + 32}" font-size="18" fill="#fff">Make a ticket to fix</text><text x="${x + 18}" y="${y + 58}" font-size="18" fill="#fff">the flaky e2e test</text>`;
  const top =
    `<rect width="${w}" height="${h}" fill="#f4f6fb"/><rect width="${w}" height="52" fill="#1f2a44"/>` +
    `<text x="16" y="34" font-size="20" font-weight="bold" fill="#fff">Sprintmind</text>`;
  if (wide) return svgUrl(w, h, top + bubble(540, 66) + card(16, 120, 500));
  const reply =
    state === 'error'
      ? `<rect x="16" y="236" width="358" height="96" rx="14" fill="#fde2e2" stroke="#d04848" stroke-width="2"/><text x="36" y="276" font-size="20" fill="#a02020">⚠ Reply failed:</text><text x="36" y="306" font-size="20" fill="#a02020">unknown tool propose_ticket</text>`
      : card(16, 236, 470);
  return svgUrl(
    w,
    h,
    top +
      `<text x="16" y="100" font-size="30" font-weight="bold" fill="#1b2235">Manager</text>` +
      bubble(90, 130) +
      reply +
      `<rect x="12" y="770" width="366" height="56" rx="14" fill="#fff" stroke="#c8d0e0" stroke-width="2"/><text x="32" y="805" font-size="18" fill="#9aa3b8">Ask the Manager…</text>`,
  );
}

const artifacts: Record<string, string> = {
  'shot-desk-before': managerDesktop('error'),
  'shot-desk-after': managerDesktop('draft'),
  'shot-phone-after': managerPhone('draft'),
  'proto-a': shot('Prototype A — tabs on top', 222, 'top'),
  'proto-b': shot('Prototype B — bottom dock', 160, 'dock'),
  'shot-board': managerPhone('error'),
  'shot-card': managerPhone('sideways'),
};

/** Installs the mock transport, event source and artifact URLs. */
export function installMock(): void {
  setTransport(mockTransport);
  setArtifactResolver((id) => artifacts[id] ?? shot(id, 0, 'board'));
  let i = 0;
  setEventSource((onEvent) => {
    sinks.add(onEvent);
    const timer = setInterval(() => {
      const run = runs.find((r) => r.id === 910);
      if (!run || run.status !== 'running') return;
      const [kind, text] = liveLines[i++ % liveLines.length];
      const e: RunEvent = { id: ++eventId, runId: 910, kind, text, createdAt: new Date().toISOString() };
      runEvents.get(910)!.push(e);
      emit({ type: 'run_event', projectId: 1, ticketId: 102, data: e });
    }, 3000);
    const load = setInterval(() => emit({ type: 'system', data: nextSystem() }), 10_000);
    return () => {
      clearInterval(timer);
      clearInterval(load);
      sinks.delete(onEvent);
    };
  });
}
