# Architecture

Sprintmind is one Go binary (`sprintmind`) with an embedded Svelte SPA and a SQLite database. It drives coding agents (the official `claude` CLI and the `pi` coding agent) inside bubblewrap sandboxes, one run per ticket stage, and talks to GitHub on their behalf.

```
 phone ──tailnet/HTTPS──> tailscale serve ──> 127.0.0.1:7700  sprintmind
                                                  │  HTTP API + SSE + SPA
                                                  │  orchestrator (queue, accounts, schedules, CI poller)
                                                  │  app MCP server (127.0.0.1:7701, per-run bearer token)
                                                  └─ bwrap ─> claude / pi  (one per run)
```

## Packages

| Package                 | Owns                                                                                  |
| ----------------------- | ------------------------------------------------------------------------------------- |
| `cmd/sprintmind`        | flags, config file, wiring, `serve` and `healthcheck` subcommands                     |
| `internal/config`       | the JSON config file (see Config)                                                     |
| `internal/store`        | SQLite schema, migrations, typed queries                                              |
| `internal/domain`       | shared types: Ticket, Stage, Run, QuestionTree, … (no I/O)                            |
| `internal/questions`    | question-tree validation, visibility (`showIf`) evaluation, completeness              |
| `internal/github`       | REST client (issues, PRs, checks, merge, comments, push via git over HTTPS)           |
| `internal/sandbox`      | bubblewrap command builder                                                            |
| `internal/agent`        | `Runner` interface; `claude`, `pi` and `fake` implementations                         |
| `internal/chatgpt`      | Sign in with ChatGPT for ChatGPT accounts; their refresh tokens and access tokens     |
| `internal/orchestrator` | ticket state machine, run queue, concurrency + browser semaphore, accounts, spend, CI |
| `internal/mcpserver`    | the app MCP server exposing stage tools to runs                                       |
| `internal/addedmcp`     | MCP servers added in Settings: their secrets, the browser sign-in, the per-run relay   |
| `internal/skills`       | agent config runs use (Agent config repo or built-in), read-only listing, benchmarks  |
| `internal/push`         | Web Push (VAPID) delivery and per-event preferences                                   |
| `internal/api`          | HTTP JSON API, SSE event stream, static SPA                                           |
| `web/`                  | Svelte 5 SPA (mobile-first PWA, service worker for push)                              |
| `skills/`, `agents/`    | built-in skills and subagents, used when no Agent config repo is set                  |
| `nix/`                  | package, NixOS module, VM test, DigitalOcean image, example host                      |
| `e2e/`                  | Playwright smoke test against the real binary with fake GitHub and fake agents        |

## Ticket lifecycle

A ticket's `status` is its board column (`backlog` tickets are on the Backlog tab instead); its `stage` says which `/ship` step runs next.

| Status        | Meaning                                                                    |
| ------------- | -------------------------------------------------------------------------- |
| `backlog`     | created, not started                                                       |
| `needs_input` | a question round (or prototype pick, or spend-cap question) is open        |
| `ready`       | queued for the next stage's run (verify, too, once CI is green); the card shows its wait reason |
| `working`     | a run is active                                                            |
| `waiting`     | waiting for a usage-limit reset (`waitUntil`) or for CI                    |
| `in_review`   | PR green and out of draft, proof attached; waiting for the user to merge or request changes |
| `done`        | PR merged (or job finished)                                                |
| `failed`      | a run failed after retries; the card shows why and offers retry            |

Stages, in order (a stage may post an extra round, which sends the ticket to `needs_input` and returns to the same stage once submitted):

1. `explore` — read the repo and the idea; post round 1 (requirement questions, full branching tree).
2. `design` — write the requirement (incl. glossary/ADR updates on the goal branch), explore the design; post round 2 (requirement confirmation + design tree). With prototypes requested: build 2–3 prototype branches, start previews, submit prototypes; the pick is a question in round 2.
3. `build` — implement, validate, review, fix, simplify, push, open draft PR, all in one session.
4. `ci` — no agent: the app polls CI until every check has finished. All green → `ready` at `verify`. Any failure or a conflict → `fix`.
5. `fix` — fix a CI failure, a merge conflict or a failed verify; review and simplify the fix; push; back to `ci` (max 2 rounds, then `failed`). A fix run with nothing left to fix calls `nothing_to_fix(reason)` instead of pushing, and the ticket goes back to `ci` on the PR's current head. The app records the head each fix started from (`fix_head_sha`, moved by the agent's own pushes); a different head while the ticket waits in fix (`ready`, or `needs_input` on a fix round) is the user's push: the CI poller, the scheduler before it starts the fix run, and settle when a fix run ends without pushing send the ticket to `ci` on that head, cancel its open rounds and keep the fix-round count. A fix round's option with `action: "reverify"`, and the ticket's Re-verify button (`POST /api/tickets/{id}/reverify`: a ticket with a PR in fix, or failed at `ci` or `verify`; it stops a working run first), do the same. The loop guard (`loop_stage`, `loop_head`, `loop_runs` on the ticket) fails a ticket after the 4th build, fix or verify run in a row that the agent ended with no new commit on the PR; runs ended by a usage limit, a restart, a Stop, the spend cap or in a planned wait do not count, and Retry, Re-verify, a new head or another stage start the count again.
6. `verify` — from `ready`, once CI is green: final validation + `/verify`, a PASS/FAIL verdict with proof; it never fixes. PASS → the app marks the PR ready, waits for CI once more → `in_review`. FAIL → `fix`.

A run never waits on anything: it ends with the agent's turn. Claude runs get `CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=1` and no subagent tool. A stage is finished by its outcome tool (`open_pr`, `push_branch`, `submit_proof`, `submit_questions`; `stage_done` for explore and job). A run that ends without it is continued once in the same conversation (`--resume`, with the reason in the prompt); a second such end fails the ticket with the agent's last message, and Retry resumes the conversation. Each run has a time limit: the project's `runTimeoutMinutes`, else the config's (default 120); a run that reaches it is stopped and the ticket fails.

Planned waits (ADR 0021, `internal/orchestrator/plannedwait.go`): in any stage and in a job, an agent that hits an outside limit, or whose task is too big for one run, calls `continue_later(reason, done, total, unit, handover, continue_at)` and ends its run. The call saves a row in `planned_waits`, so the wait happens however the run ends: normally, by a restart, a usage limit, an error or the time limit; only the user's Stop overrides it. The ticket goes to `waiting` with `in_planned_wait` set, without a slot, until `continue_at` (at most 31 days ahead; without it, straight back to `ready`), and then to `ready` in the same stage. The next run always starts a new conversation, with the note and the progress under `## Handover`; its files are still in the ticket's clone. The ticket keeps the note until it leaves the stage or is done, so Start after a Stop, and Retry, go on from it. After 3 continued runs in a row whose `done` is not higher than the one before, the ticket fails; progress, Retry, Start and Continue now start that count again. Continue now (`POST /api/tickets/{id}/continue`) queues the ticket before its time.
7. merged (polled) → `done`.

Request changes: from `in_review` only, the user sends a note (required) and optional images. The change request is saved (`change_requests`; its images become ticket images), posted on the PR as a comment (text only), and the ticket goes to `ready(fix)` with trigger `change_request`, its verified commit cleared (Merge waits for a new verify) and a fresh budget of 2 fix rounds. Fix and verify runs list every change request under `## Change requests`; nothing is read from the PR's comments (ADR 0015). There is no limit on how often a ticket is sent back.

Starting: `backlog` → `ready(explore)` by the Start button or a ticket schedule (`startAt`). Answers save as they are given; tapping Submit on a round whose every visible question is answered moves `needs_input` → `ready`.

Links (`ticket_links`, set only by the user): a ticket may **depend on** other tickets of its project and be **related** to them. A `ready` ticket with a dependency that is not `done` (merged) is held: the scheduler skips it without taking a run slot and sets its note to "waiting on #A …" (saying why when A failed, was deleted or had its PR closed). The first pass after its last dependency is done starts it. A dependency added after the ticket's branch was cut makes its next run merge the base branch first (`update from base` in the first message). Runs get their dependencies and related tickets under `## Linked tickets`, with each one's requirement in `.ship/<goal>/links/<id>.md`; each linked issue carries one comment listing the links. Loops, self-links, other projects and jobs are refused.

Jobs (scheduled per project, cron) create a ticket of `kind: job` that goes straight to `ready(job)`, runs its prompt once (over several runs when it uses planned waits), and ends `done`. A job keeps its schedule's ID. While a job that used a planned wait is not done, failed or stopped, its schedule skips its due times, and the Schedules page names the job that holds it.

CI watch (`projects.ci_watch`, off until the user turns it on in Settings → Project): the app itself, with no agent, polls each such project's GitHub Actions about every 5 minutes (`internal/orchestrator/ciwatch.go`, its own loop beside the scheduler). It lists the active workflows; a workflow with a scheduled run on the default branch counts as scheduled and is watched by default, the others are not, and the user's switch per workflow (`ci_workflows.watch`) overrides that. A scheduled workflow is judged by its scheduled runs only; a non-scheduled one the user switched on by every run on the default branch. The newest finished run that failed, timed out or succeeded decides (cancelled, skipped, neutral, startup failure change nothing). A failure opens a CI-failure ticket: `kind: ticket`, `origin: ci_watch`, the workflow's id, its name as the title, the run link, failing jobs and the last 60 lines of up to 5 jobs' logs as the idea (and so the issue body), the project's default agent, model and effort, straight to `ready(design)`, and a `ci_failure` push. `ci_workflows` records the run and ticket: no new ticket while that ticket is open (not done, not won't do; failed counts as open), and afterwards only for a run with a higher id. A success at or after the recorded run closes the open ticket as won't do ("the workflow passed again: <run>") when it has no run yet and is not in Backlog (where only the user's Reopen or Stop puts it); a started ticket carries on. `submit_requirement` keeps a CI-failure ticket's title, the workflow's name. GitHub errors are logged and retried on the next pass; they never open a ticket or a notice. CI-failure tickets skip explore; every run gets `- questions: only when stuck` and a `## CI failure` section; `submit_questions` refuses `requirement` and `design` rounds on them; their design run ends with `submit_requirement` and `stage_done` and goes to build; their design does not use the question lane.

A renamed repository: the same loop asks GitHub for the current name of every project's repository, also with CI watch off, right before it checks the workflows. GitHub redirects the old name, and its answer has the new one. The project takes it, and its own name with it while that was still the repository's (`store.RenameRepo`); a `board` event brings both to the open pages. Until then, and to the end of a run that started before, every call uses the old name and is redirected. The tokens' repository lists take the new name in the old one's place, and a call under a name that none of an owner's several tokens lists is routed by the name the repository has now. A new name that another project already has is logged and not taken. A repository that moved to another owner is not followed: a token belongs to one owner ([ADR 0009](adr/0009-github-tokens-live-in-the-app.md)).

## Accounts and platforms

An account (`accounts`) has a kind: `claude` (a Claude Pro/Max subscription token, for Claude runs) or `chatgpt` (a ChatGPT plan, for Pi runs on the ChatGPT plan). Each kind has its own order, and a run picks only among accounts of its kind: the first with quota, preferring one not near its limit. A usage limit marks the account until its reset (an hour when the agent does not say) and the stage runs again on the next account; with every account of the kind at its limit the ticket waits until the earliest reset, and a Manager message says so.

A Pi model value names its platform ([ADR 0017](adr/0017-pi-uses-the-chatgpt-plan-not-the-codex-cli.md)): `chatgpt/<id>` runs OpenAI's `<id>` on the ChatGPT plan (`pi --provider openai --model <id>`); every other value is an OpenRouter id (`--provider openrouter`), so Pi models stored before the ChatGPT plan keep running on OpenRouter. The Model picker (`web/src/components/ModelPicker.svelte`) lists them under their platform: the ChatGPT-plan models (`chatgpt_models`, OpenAI ids) and the OpenRouter models (`pi_models`), each list replaceable through `PUT /api/settings`. Which models see images comes from `pi --list-models` for both providers.

- **Sign-in.** `pi auth login` needs a terminal, so the app runs Pi 1.6.0's Sign in with ChatGPT itself (`internal/chatgpt`): PKCE with the dynamic client, Pi's scope and resource, `agent_name_hint` Pi and an `ext_agent_host_id` from one installation UUID (`chatgpt_host_id` setting). The user opens the link on the phone, approves, and pastes the `http://127.0.0.1:1455/auth/callback?…` address the browser lands on; the app checks its state against the sign-in it started (open 15 minutes), exchanges the code at `openaiAuthUrl`, and requires the `chatgpt.tokens.use.direct` scope. Signing in again on an account replaces its credential.
- **Tokens.** The refresh token is stored with the account and never enters a sandbox. The app refreshes an account under a per-account lock when its access token has less than 10 minutes left, saves the rotated refresh token before using the new access token, and never cancels a refresh halfway. A refresh OpenAI rejects (4xx) marks the account as needing a new sign-in: runs skip it and the Accounts tab counts it as a problem. A network error marks nothing. A ChatGPT-plan run that fails with OpenAI's 401 makes the app refresh the account at once; when that is rejected too, the stage continues on the next account as after a usage limit.
- **Runs.** A ChatGPT-plan run gets the access token in its `~/.pi/agent/auth.json` as the `openai` provider's `api_key` (pi reads the file for every request and takes a non-`sk-` key sent to `api.openai.com` for a ChatGPT sign-in); the app rewrites the file with a fresh token shortly before it expires and removes it when the run ends. It gets no OpenRouter key, and an OpenRouter run gets no ChatGPT token. Pi's `subscription_sharing_usage_limit_exceeded` (or the Business plan's per-user variant) is the usage limit. ChatGPT-plan runs book no spend and ignore the spend caps.

## The Manager

Each project's Manager is an agent the user chats with in the Manager panel: a sidebar beside the page on a computer, a sheet over it on a phone. The panel is not a route, so moving between screens leaves it as it is (`web/src/lib/managerPanel.svelte.ts`); `#/p/{id}/manager[/{conversation}]`, which notifications link to, opens it over the screen on show and gives the address back to that screen. A conversation is a ticket of `kind: manager`, stage `manager`, that no board, scheduler, CI or GitHub query sees: it has no issue, no branch and no /ship stages. It is `done` while idle and `working` while a reply runs.

- Each message starts one run (outside `maxParallelRuns`; a ticket never waits for it), in the conversation's own clone `work/<conversation>/` of the default branch, refreshed from `repo/` at each message, with the ticket runs' sandbox, PATH and time limit and no browser MCP servers. A message sent while a reply runs goes into it, and one sent while a reply is starting waits for that. Draining refuses new replies.
- The open ticket: a message carries the ID of the ticket on screen (`ticketId`), which must be one of the conversation's project. The agent gets a line with its ID and title ahead of the text; the log keeps the text as typed and the ID in the message's `run_events.data`, so a reply rebuilt from the log still knows it.
- Unsent messages: the web app shows a message as sent at once and keeps it in an outbox (`web/src/lib/outbox.ts`, stored per device in `localStorage`) until the server has it; the Log tab's messages use the same outbox. It sends one message at a time per conversation or run, oldest first; a failed one stays as a red bubble and is sent again only by Retry. Each message carries a key made on the device, which the server logs in the message's `run_events.data`, so a retry of a message that did arrive is answered with success and not delivered again. A message is logged only once its reply has started, so one whose reply did not start can be retried. A new conversation also has a key: until the server has created it, the panel knows it by that key, and a retry or a second message with that key goes to the conversation already opened.
- Claude replies resume the previous reply's session (copying the transcript across accounts as limited runs do); Pi replies, and any reply without a session to resume, get the conversation so far in the prompt. A reply cut off by a usage limit continues on another account; with none left, the conversation says when the next resets. Pi spend on OpenRouter counts against the daily cap, and a capped Pi reply says so instead of asking a spend-cap round.
- The Manager's MCP token offers only `board`, `ticket(id)`, `run_log(run_id, offset, limit, grep)`, `search(query)`, `open_file(ticket, file)` (copies one of a ticket's files into the Manager's own clone under `.ship/ticket-files/` for its file reader; it changes nothing on the board), `ci_status(number)`, `ci_logs(check, number)`, `list_pulls()` and `get_issue(number)`, plus `propose_ticket` in a conversation and `notify` in a board check; registering a Manager run with any other tool fails (ADR 0010), and the orchestrator refuses its runs on every tool that changes something. Claude replies run with `CLAUDE_CODE_SUBPROCESS_ENV_SCRUB=1`, which keeps the Claude token out of the commands they run. With it set, the CLI will not skip permission checks (it falls back to its default mode and says so), so Manager replies and board checks do not pass `--dangerously-skip-permissions`: they get their tools through `--allowedTools` instead: `Bash`, `Read`, `Grep`, `Glob`, `WebFetch`, `WebSearch` and `mcp__<server>` for each MCP server in the run's config, `sprintmind` (the app's own) and the added servers included (ADR 0018; the system prompt says to use a tool of theirs that changes something outside the app only when the user asked for that change). No file-editing tool is on the list. Ticket stage runs still skip permission checks.
- Ticket drafts (ADR 0010): when the user asks for a ticket, `propose_ticket(title, idea, agent, model, effort, prototypes, replaces)` saves a row in `ticket_drafts` on the conversation and nothing else; the conversation shows it as a card with Create and Create & start buttons, like the New ticket sheet (a `draft` SSE event updates it). The user's tap, not the Manager, picks Backlog or Ready: `POST /api/manager/{cid}/drafts/{did}/create` takes `{"start": bool}` and makes the ticket through the same path as the New ticket sheet (Ready when `start`, Backlog otherwise or with an empty body; empty settings are the project's defaults) and records its id on the draft under one lock, so a second tap, on either button, returns the same ticket. The old `ticket_drafts.start` column is no longer used. `replaces` marks the earlier draft replaced, and a replaced draft is refused. A failure is kept on the draft, which stays creatable. The ticket's view gets `fromConversation` from its draft; deleting the conversation deletes its drafts and so that link. Board checks have no `propose_ticket`.
- Board checks: every `managerCheckHours` hours (default 24) per project, when `managerChecks` is on, the project's hidden check conversation (stage `check`) runs once a slot is free. `board` shows the planned wait of each ticket that is in one, and the check is told not to report those as stuck. A check is skipped without a run when the board's fingerprint (every ticket's state and whole days unchanged, and which Claude accounts are limited) is the one the last check saw. The check reports each problem with `notify(title, body, tickets, key)`; the app keeps one row per key in `manager_notices` and, only for a new key or a changed body, opens a conversation holding the notice (its `noticeKey` set) and sends a `manager_notice` push that opens it. Keys a successful check does not report again are forgotten, so a problem that comes back notifies again.

## Question tree

```jsonc
{
  "round": 1,
  "title": "Requirement",
  "intro": "markdown shown above the questions",
  "questions": [
    {
      "id": "q1",
      "kind": "single",            // single | multi | text | confirm
      "title": "Which droplet size must the app fit on?",
      "context": "markdown: why it matters",
      "options": [
        { "id": "a", "label": "4 GB", "description": "…", "recommended": true,
          "preview": { "markdown": "…", "image": "artifact id" } }
      ],
      "allowOther": true,          // free-text answer allowed (default true for single/multi)
      "showIf": { "question": "q0", "anyOf": ["b"] }   // optional; also "all": [cond…], "any": [cond…]
    }
  ]
}
```

An answer is `{ "optionIds": [...], "text": "..." }`. A question is visible when its `showIf` holds against current answers; hidden questions' answers are ignored. A round can be submitted when every visible question has an answer (a `confirm` needs `optionIds: ["yes"]` or a text correction); it completes on submit, and its answers lock.

## HTTP API (JSON, under `/api`)

| Method & path                                  | Purpose                                               |
| ---------------------------------------------- | ----------------------------------------------------- |
| `GET /api/state`                               | bootstrap: projects, accounts summary, settings, models |
| `GET/POST /api/projects`, `PATCH/DELETE /api/projects/{id}` | projects (repo `owner/name`, defaults)    |
| `POST /api/github/repos`                       | New project: create a GitHub repository (with a README commit) from `{ owner, name, description, private, agent, model, effort }` with a token of that owner's, put it on the board, and return `{ project, todo }`, the repository settings left to do on GitHub with their links |
| `GET /api/projects/{id}/board`                 | tickets and jobs grouped by status; Done holds only the newest `doneLimit` (10) tickets and, on their own, the newest 10 jobs, and `olderDone` says whether older ones were left out (the Manager's tools still see every ticket) |
| `POST /api/projects/{id}/uploads`              | store one image (multipart `file`) for a ticket about to be created; returns its id |
| `POST /api/projects/{id}/tickets`              | create from `{ idea, agent, model, effort, prototypes, images: [upload ids] }` |
| `GET/PATCH /api/tickets/{id}`                  | ticket detail (with `editable`); patch agent/model/effort/startAt, and title/idea only while no run has ever started (409 after); the edit updates the GitHub issue's title and body |
| `POST /api/tickets/{id}/images`, `DELETE /api/tickets/{id}/images/{n}` | add (multipart `file`) / remove a ticket image |
| `POST /api/tickets/{id}/start`                 | backlog → ready                                       |
| `PUT /api/tickets/{id}/rounds/{n}/answers/{qid}` | save one answer to an open round; never completes it |
| `POST /api/tickets/{id}/rounds/{n}/submit` | complete a fully answered round; the ticket moves to `ready` |
| `POST /api/tickets/{id}/rounds/{n}/rewind` | reopen a submitted round with its answers (until the first build run); later rounds and, for explore/design, the requirement, decisions, prototypes and goal-branch commits are discarded; an active run is stopped |
| `POST /api/tickets/{id}/message`               | send `{ text, runId, key }` to the run; 409 with `code: run_ended` when that run is over |
| `POST /api/tickets/{id}/links` / `DELETE …/links/{lid}` | add (`{to, kind: depends_on\|blocks\|related}`) or remove a link; returns the ticket's links |
| `POST /api/tickets/{id}/pause` / `resume` / `stop` / `retry` | run control                     |
| `POST /api/tickets/{id}/continue`              | end a planned wait before its time: waiting → ready   |
| `GET /api/tickets/{id}/runs/{runId}/events`    | run log (paged)                                       |
| `GET/POST /api/projects/{id}/manager`          | the Manager's conversations and board check settings; start a conversation from `{ text, agent, model, effort, key, conversationKey, ticketId }` |
| `GET/PATCH/DELETE /api/manager/{cid}`          | one conversation with its log; change its agent; delete it |
| `POST /api/manager/{cid}/messages` / `stop`    | ask with `{ text, key, ticketId }` (a new reply, or into the running one); stop the reply |
| `POST /api/manager/{cid}/drafts/{did}/create`  | create the ticket a draft describes; again returns the same ticket |
| `GET /api/projects/{id}/github`                | the project's PRs with their CI status, for a ticket's PR and Proof tabs |
| `GET /api/projects/{id}/ci-watch`              | the repo's active workflows with their CI watch switches, read from GitHub now |
| `PUT /api/projects/{id}/ci-watch/workflows/{wid}` | set one workflow's switch: `{watch: bool}`; CI watch itself is `ciWatch` on `PATCH /api/projects/{id}` |
| `POST /api/projects/{id}/pulls/{n}/merge`      | merge (user only; method from repo settings)          |
| `GET/POST/PATCH/DELETE /api/projects/{id}/schedules` | cron jobs                                       |
| `GET/POST/DELETE /api/accounts`, `PATCH /api/accounts/{id}` | accounts of both kinds; add a Claude account (token); priority, label, mark available |
| `POST /api/accounts/chatgpt/signin`            | start a ChatGPT sign-in (`{accountId}` to sign an account in again): the link to open |
| `POST /api/accounts/chatgpt/signin/{id}`       | finish it with `{address, label}`, the address the browser landed on |
| `GET/POST /api/mcp/servers`, `PUT/DELETE /api/mcp/servers/{name}` | MCP servers: the server-config ones (read-only) and the added ones; secrets go in, only their names come out |
| `POST /api/mcp/servers/{name}/sign-in`, `GET /api/mcp/oauth/callback` | start a sign-in server's browser sign-in; the provider's redirect back (needs no session: the OAuth state is the credential) |
| `GET /api/skills`, `GET /api/skills/status`, `GET /api/skills/{name}/files/...` (`?kind=` for AGENTS.md, agents/, commands/), `POST /api/skills/benchmark` | Settings → Skills: skills, AGENTS.md, subagents and commands (read-only: writes answer 409) + benchmarks |
| `GET/PUT /api/notifications`, `POST /api/push/subscribe` | push prefs + subscription                   |
| `GET /api/artifacts/{id}`                      | screenshots / reports                                 |
| `GET /api/events` (SSE)                        | live updates: `ticket`, `run_event`, `board`, `conversation` |
| `GET /healthz`                                 | health check (DB reachable, orchestrator alive)       |
| `GET /api/idle`, `POST /api/drain`             | used by the auto-deploy timer                          |

## Workspaces and the sandbox boundary

The app runs as the same uid as the agents, outside their sandboxes, and holds the GitHub tokens and the database. It must stay safe when an agent is fully malicious inside its sandbox, so everything a sandbox can write is treated as hostile.

```
<dataDir>/projects/<id>/
  repo/            the app's clone of GitHub. No sandbox ever sees it; the only clone git runs in with the token.
  work/<ticket>/   the ticket's (or job's) own clone of repo/: objects copied, no hardlinks, no alternates;
                   origin = the GitHub URL without credentials
  home/            the sandbox $HOME: Claude/Pi config dirs, skill symlinks, mcp.json
```

`<dataDir>/mcp/<name>/home/` is an added local MCP server's own `$HOME` and package cache; no run's sandbox sees it.

- A run's (and a preview's) sandbox binds read-write only its own `work/<ticket>/` and `home/`; the skills snapshot is read-only. `repo/` and other tickets' clones are not visible.
- A ticket clone is built in a hidden `work/.<ticket>.new-*` directory (fetch from `repo/`, checkout) and renamed into place, so nothing agent-controlled exists while the app runs git in it. A path in `work/` that is not a real clone is moved aside (`<ticket>.stale-*`). A ticket clone and its agent home (`home/<ticket>`) are deleted when the ticket no longer needs them: a job's when the job ends (a failed job with a handover note keeps them until it is done or deleted), a ticket's when its PR merges or it is closed as won't do (after its run has ended). A cleanup at start-up and every hour catches the rest and retries failed deletes: Done tickets, ended jobs and deleted tickets lose their folders, a PR merged while the CI poller did not watch it moves its ticket to Done (merged), a failed ticket whose PR was closed loses its folders, moved-aside folders (`.stale-`, `.legacy-`) go after 14 days and half-made clones after a day. Nothing is deleted while a run or the preview uses the ticket, nor a Manager conversation's folders or `repo/`. These deletes go through an `os.Root`, so a symlink is unlinked, never followed. When a delete fails, because a folder holds directories without write permission (Go's module cache, files copied out of the Nix store), the folder's directories are made writable by their owner through an `os.Root` on the folder itself, and the delete runs again; deleting a project's folder does the same.
- Git the app runs never reads an agent's config outside a sandbox: `push_branch` fetches the branch into `repo/` with `upload-pack` running in a sandbox that sees only that clone (read-only), then pushes from `repo/`; refreshing a clone's `origin/*` from `repo/` runs `git fetch` in a sandbox that sees the clone (read-write) and `repo/` (read-only). The current branch is read from `.git/HEAD`, not with git. Every git command in an agent clone runs sandboxed with a time limit (2 min per command).
- What may be pushed: a ticket pushes only its own branch; a job pushes only a branch that exists nowhere yet (it is then stored as the job's). The branch is imported into a temporary ref in `repo/`, after a fetch, and compared with the branch's head on GitHub ([ADR 0019](adr/0019-the-github-folder-guard-judges-only-the-agents-commits.md)): a file under `.github/` that differs there is refused, unless the pushed commit takes it as the default branch has it after the default branch changed it (a merge). A branch not on GitHub yet is diffed against its merge base with the default branch, and any change under `.github/` is refused. CI configuration changes go through the user, as a patch a fix run attaches to a round (`rounds.files`, served with `?download=1` as an attachment).
- Verify and fix runs start on the PR head GitHub reports: it is checked against `repo/`'s `origin/<branch>` and checked out in the clone with sandboxed git. The verified SHA is that head; a head that moves afterwards sends the ticket back to verify. Merge requires the SHA the user reviewed to equal both the verified SHA and the PR head.
- Pause signals the run's process group and every process in the sandbox's PID namespace, so `setsid` does not escape it.
- API: every `/api` call needs the session cookie (a browser paired once with the login token in the data dir) or the token as a bearer; only `/healthz`, `GET /api/idle` and `POST /api/login` are open. The refusal (401) names the file that holds the login token, for the sign-in screen. A call that changes something also needs the header `X-Requested-With: sprintmind`, which a page of another site cannot send; the old name's value still counts, for pages that were open during the update. Every git the app runs also gets `core.hooksPath=/dev/null`, `core.fsmonitor=false`, no submodules (and git on local clones only the file transport), `GIT_CONFIG_NOSYSTEM=1` and `GIT_CONFIG_GLOBAL=/dev/null` (so no filter or credential driver is configured).
- Fetch from GitHub uses the project's stored `owner/name`, never a remote URL read from a clone.
- File operations the app does under `home/` or a clone (skill symlinks, config dirs, `mcp.json`, copying a transcript to another account on resume, reading an artifact) go through an `os.Root` at that directory, so a planted symlink cannot lead outside it (absolute symlinks are refused). Files are created exclusively after removing what was there; artifacts are opened once and read from that handle, and must lie in the run's clone or `home/`.
- Skill benchmarks (`claude plugin eval`, which uses tools) run in the same sandbox with only their temporary work dir writable.
- Added MCP servers ([ADR 0017](adr/0017-added-mcp-servers-run-outside-the-agent-sandbox.md)): the `mcp_servers` table holds each server added in Settings with its secrets (environment values, header values, an OAuth client secret, and a sign-in's access and refresh tokens); the API returns only which are set. At run start `Attach` fixes the run's list as it is then (a server marked as driving a browser only for the run holding the browser; a sign-in server whose login cannot be refreshed is left out with a line in the run's log), and the run's `mcp.json` gets one entry per server: `http://<mcpListen>/mcp/added/<name>` with the run's own bearer token, nothing else. The relay there drops the run's token and passes a remote server's call on with the stored headers (or `Authorization: Bearer <access token>`, refreshed a minute before it runs out and saved for every run), streaming the answer; a 401 or 403 from the server becomes a 502, so the agent never starts an OAuth flow of its own. A local server starts on the run's first call, as its own bwrap sandbox (`--unshare-all --share-net`) that sees the system paths and only `<dataDir>/mcp/<name>/home/` (its `$HOME`, which keeps its `npx`/`uvx` package cache between runs), with the sandbox `PATH` and its environment values; the app relays its stdio as streamable HTTP and stops it when the run ends. An edit raises the server's version; a run keeps the settings it started with, and its own copy of the sign-in once the stored one changed. A server that fails to start or answer fails the call, not the run, and the run's log names it once. The browser sign-in uses the Go SDK's authorization code flow (resource metadata discovery, dynamic client registration unless a client ID is set, PKCE, refresh tokens), with the redirect to `<the address the app was opened at>/api/mcp/oauth/callback`.
- Agent config ([ADR 0012](adr/0012-skills-come-from-one-github-repo.md), [ADR 0013](adr/0013-agent-config-repo-uses-the-usual-layout.md), [ADR 0016](adr/0016-built-in-skills-fill-in-the-agent-config-repo.md)): with an Agent config repo set in Settings, the app keeps its own bare clone at `<dataDir>/skills-remote/` (never bound into a sandbox) and fetches it with the token of the repo's owner at every run start (30-second limit, one fetch at a time). Every commit is used as it is: the latest one is pinned in the clone (`refs/remote-agent/good`), stored in the `settings` table, and exported once per commit to `<dataDir>/skills-snapshots/<commit>/`. The run binds read-only `<dataDir>/skills-snapshots/merged-<commit>-<hash>/`, built once per commit and built-in version: a copy of the built-in agent config with the export laid over it — `AGENTS.md` from the repo, each repo `skills/<name>/` that has a `SKILL.md` replacing the built-in folder of that name whole, each file under the repo's `agents/` and `commands/` replacing the built-in file of that name; anything else in the repo (like skill folders at its root) is left out. When the fetch fails, runs keep the last fetched commit (or the built-in skills when there is none) and the warning shows on the Skills tab and in the run's log. The Skills tab marks each skill, `AGENTS.md` and each subagent and command file as from the repo or built-in. `buildSpec` links each part of the snapshot into `home/` where the agent reads it: `skills/` and `agents/` for both agents, `commands/` as Claude's `<config dir>/commands` and pi's `.pi/agent/prompts`, `AGENTS.md` as Claude's `<config dir>/CLAUDE.md` and pi's `.pi/agent/AGENTS.md`; a part the snapshot lacks gets no link. Without an Agent config repo, runs bind the built-in agent config of the installed app (`share/sprintmind/agent-config/`, holding `skills/` and `agents/`). The old server-local repo at `<dataDir>/skills/` is no longer used.
- Imported skills ([ADR 0014](adr/0014-imported-skills-are-pinned-and-kept-in-the-app.md)): the list is the `skill_imports` row of the `settings` table, edited on the Skills tab of Settings (`/api/skills/imports`). Adding a URL (https only: a GitHub repository, `tree/` or `blob/…/SKILL.md` URL, or `<clone URL>#<ref>[:<folder>]`) lists the remote's refs, resolves the commit and the branch Update follows, shallow-fetches exactly that commit into an app-owned bare clone at `<dataDir>/skill-imports/repos/<hash>/` (pinned under `refs/remote-agent/imports/`), and exports its skill folders to `<dataDir>/skill-imports/exports/<id>-<commit>/`; a URL that cannot be fetched or holds no `SKILL.md` is refused. GitHub URLs use the token of their owner when the app has one, as a header scoped to `https://github.com`; other hosts are fetched anonymously. At run start `Snapshot` copies the agent config version and each imported skill into one read-only `<dataDir>/skills-snapshots/with-imports-<hash>/`, reused per version and set of imports, with no network work unless an export is missing; the stage skills and the Agent config repo's own skills win name clashes, then the import added first, and an import replaces a built-in helper skill of its name as a whole folder. A background check (hourly, and when the Skills tab opens) records each import's branch tip for the newer-commit notice and the compare link; a failed check, or an imported skill left out, is a warning on the Skills tab and in the run's log, and the run still starts.
- The workspace layout is versioned in the `workspace_layout` setting. Project directories from before version 2, when the whole project directory was writable from the sandbox, are moved aside once to `projects/<id>.legacy-<time>` and rebuilt from GitHub; unpushed work there is left for the operator for 14 days.

## App MCP tools (per run)

`submit_questions(tree)`, `submit_requirement(markdown)`, `submit_decisions(markdown)`, `submit_prototypes(list)`, `start_preview(command, port)`, `submit_proof(verdict, report_markdown, files)`, `upload_artifact(path)`, `push_branch()`, `continue_later(reason, done, total, unit, handover, continue_at)`, `open_pr(title, body, draft)`, `update_pr(body)`, `ci_status()`, `ci_logs(check)`, `get_issue()`, `comment(body)`, `list_pulls()`, `request_wait_ci()`, `stage_done(summary)`. There is deliberately no merge tool. Manager runs get only the tools listed under [The Manager](#the-manager).

## Config

`config.json` in the data folder (generated by the NixOS module; secrets read from files named in it). The data folder is `/var/lib/sprintmind`, or what `services.sprintmind.dataDir` says: a server from before the app was renamed keeps `/var/lib/remote-agent` ([ADR 0020](adr/0020-the-old-name-stays-where-stored-data-depends-on-it.md)).

```jsonc
{
  "listen": "127.0.0.1:7700",
  "mcpListen": "127.0.0.1:7701",
  "dataDir": "/var/lib/sprintmind",
  "maxParallelRuns": 5,         // the default parallel-run limit; a value set in Settings overrides it
  "githubTokenFile": "/run/secrets/github-token", // optional: imported once; tokens live in the app
  "openrouterKeyFile": "/run/secrets/openrouter",
  "openaiAuthUrl": "https://auth.openai.com",          // ChatGPT sign-in and refresh; fakes in tests
  "claudeBin": "/nix/store/…/bin/claude",
  "piBin": "/nix/store/…/bin/pi",
  "bwrapBin": "/nix/store/…/bin/bwrap",
  "sandboxPaths": ["/nix/store", "/run/current-system/sw"],
  "mcpServers": { "playwright": { "command": "…", "args": ["--headless"] } },
  "browserMcpServers": ["playwright"],
  "skillsSeedDir": "/nix/store/…/share/sprintmind/agent-config",
  "publicURL": "https://agent.tailnet.ts.net",
  "previewURL": "https://agent.tailnet.ts.net:8443",
  "previewListen": "127.0.0.1:7702",
  "sandboxEnv": "/nix/store/…-sprintmind-sandbox-env", // its bin/ is the sandbox PATH
  "sandboxPath": "",            // overrides sandboxEnv/bin
  "sandbox": true,              // false runs agents without bubblewrap (dev/tests)
  "ciPollSeconds": 60,
  "runTimeoutMinutes": 120,     // a run's time limit; a project may set its own
  "githubApiUrl": "https://api.github.com",          // fakes in e2e
  "githubGraphqlUrl": "https://api.github.com/graphql",
  "gitUrl": "https://github.com",
  "fakeAgents": false           // every run uses the scripted fake agent (e2e)
}
```
