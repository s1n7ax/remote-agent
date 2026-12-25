# Stage-run contract

What the orchestrator sends and prepares for every agent run of the `/ship` flow, and what it can expect back. The skills (`ship`, `requirement`, `implement`, `verify`, `questions`) are written against this contract; change both together.

## Before every run

The orchestrator prepares the run's world before it sends the first message:

1. **Checkout.** The run's working directory is the project's checkout for this ticket, on the goal branch (job runs: on the default branch), with `git fetch origin` done just before the run so `origin/<base>` and every PR branch are current. The same checkout is kept for every stage of the ticket and is never re-cloned mid-ticket. The goal branch is created locally from `origin/<base>` before the ticket's first run (explore never commits to it; design is the first stage that does).
2. **Goal directory.** In the checkout, `.ship/.gitignore` contains `*`, and `.ship/<goal>/` holds, freshly written from the database:

   | Path                                     | Content                                                                          | Present from |
   | ---------------------------------------- | -------------------------------------------------------------------------------- | ------------ |
   | `.ship/<goal>/requirement/requirement.md` | latest `submit_requirement` markdown                                             | design       |
   | `.ship/<goal>/decisions/decisions.md`    | latest `submit_decisions` markdown                                               | design       |
   | `.ship/<goal>/rounds/<n>.json`           | `{ "tree": <submitted tree>, "answers": { "<qid>": {optionIds, text} } }`, visible questions only | after round n is answered |
   | `.ship/<goal>/prototypes.json`           | the latest `submit_prototypes` list, plus `"picked": "<name>"` once answered     | design (prototypes) |
   | `.ship/<goal>/links/<ticketId>.md`       | one per dependency and related ticket: its issue, status, branch, and requirement (or idea before it has one) | when the ticket has links |
   | `.ship/<goal>/images/<n>.<ext>`          | the ticket's images as they are when the run starts (`jpg` `png` `gif` `webp`); the directory is emptied first, so a removed image is gone | when the ticket has images |

   Everything else under `.ship/<goal>/` (`code-review/`, `verification/`, `verify/`, `prototypes/<name>/` worktrees) is written by runs and must survive between runs.
3. **Agent config.** The Agent config repo's working commit (or the built-in skills) is mounted read-only: `skills/` at `~/.claude/skills` (Claude) and `~/.agents/skills` (pi); `agents/*.md` as the run's subagents (`~/.claude/agents` and `<config dir>/agents`; `~/.pi/agent/agents`); `commands/` as Claude's `<config dir>/commands` and pi's `~/.pi/agent/prompts`; `AGENTS.md` as the personal instructions (Claude's `<config dir>/CLAUDE.md`, pi's `~/.pi/agent/AGENTS.md`). A part the commit lacks is not mounted. The system prompt says the app's rules win over `AGENTS.md`.
4. **MCP.** The app MCP server (with this run's bearer token) plus the configured servers (Playwright for browser runs).

## The first user message

Every run gets one message built from this template. Lines in `[…]` are included only when they apply; `<…>` are variables (see the table below). Keep the wording; the skills key off the headings.

```markdown
You are running the `<stage>` stage of the /ship flow for one ticket on the Sprintmind board.
Read <skillsDir>/ship/SKILL.md, then follow its "Stage: <stage>" section in full.
You cannot reach the user except through the app's MCP tools. Report the stage's outcome with its tool, end the run with stage_done, and never end a turn to wait for anything: the run ends with your turn.

## Run

- ticket: <ticketId> — <ticketTitle>
- stage: <stage>
- project: <owner>/<repo>
- base branch: <baseBranch>
- goal: <goal>
- goal branch: <goalBranch>
- goal directory: .ship/<goal>/
- issue: #<issueNumber> <issueURL>
- pull request: #<prNumber> <prURL>        [or: none]
- next round: <nextRound>
- prototypes: no                            [or: yes, <count|2–3>]
- critical: no                              [or: yes]
- review effort: medium                     [or the ticket's level]
[- questions: only when stuck               (CI-failure tickets)]
[- update from base: yes — <#A, …> merged after this branch was cut; merge origin/<baseBranch> into the goal branch first]
- time limit: <N> minutes for this run
[- resumed: <reason: follow_up answered | retry after failure | account switch | user resume | planned wait>]

[## Why the last run stopped

Your previous run of this stage stopped before it finished: <the run's error>.
Continue the stage from where it stopped; do not redo work the checkout and .ship/<goal>/ already show.]

[## Handover

This stage is spread over several runs. An earlier run of it ended with continue_later and left this … Go on from it, and do not redo finished work.

- written: <date>
- progress: <done> of <total> <unit> done
- why it stopped: <reason>

> <the handover note, quoted>

If you must call continue_later again, count the same thing in done. …]

[## CI failure

CI watch opened this ticket, with no agent involved, because a GitHub Actions workflow failed on the base branch. … Never submit a `requirement` or `design` round; the app refuses them. … Submit a `follow_up` round only when you are truly stuck …
<design: write the requirement from the failure, submit_requirement and submit_decisions (no Pending section), end with stage_done>
<build: there is no round 2; the requirement and the decisions are confirmed as they are>]

[## Linked tickets

Set by the user; read each one's file. A dependency is merged before this ticket runs; a related ticket is context only.

- depends on <#A> — <title> (<status>): .ship/<goal>/links/<ticketId>.md
- related to <#C> — <title> (<status>): .ship/<goal>/links/<ticketId>.md]

[## Idea

<idea>]

[## Images

The ticket has <count> image(s), numbered in the order the user added them; the idea and the answers may refer to them by number. Open every one with your file-reading tool before you start, and hand the paths to any subagent that needs them.
                                            [or, when the run's model cannot look at images: … This run's model cannot look at images, so do not try to open them: work from the text, and say in your summary that you could not see them.]

- image <n>: .ship/<goal>/images/<n>.<ext>
- …]

[## Answers

Round <n> (<purpose>) — full tree and answers: .ship/<goal>/rounds/<n>.json

- <qid> — <question title>: <selected option labels, comma-separated> [— "<text>"]
- …]

[## Requirement

<the ticket's requirement, verbatim>]

[## Trigger

- kind: ci_failed | conflict | verify_failed | change_request
- head: <sha>
- failing checks: <name> (<conclusion>), …
- fix round: <1|2> of 2                     [not for change_request]
[Last verification report (FAIL):

<the proof's report>]]

[## Change requests

After review the user sent the ticket back with these change requests, typed in the app (oldest first). They add to the requirement; a later one never undoes an earlier one unless it says so.
<fix, kind change_request: do the latest now; beyond the requirement → follow_up round with the updated requirement as a confirm, push nothing>
<verify: check the latest as acceptance criteria alongside the requirement>

### Change request <n> — <date> [(latest)]

> <note, quoted>

Images sent with it: image <n>: .ship/<goal>/images/<n>.<ext>; …]

[## Job

<job name> (<cron>)

<job prompt, verbatim>]
```

### Sections per stage

| Stage     | Idea | Answers                                           | Trigger | Job | Notes                                                      |
| --------- | ---- | ------------------------------------------------- | ------- | --- | ---------------------------------------------------------- |
| `explore` | yes  | only when resumed after a `follow_up` round       | —       | —   | `next round` is 1 (or the next free number)                |
| `design`  | yes  | round 1, plus every `follow_up` round since       | —       | —   | `next round` is 2 (or the next free number)                |
| `build`   | —    | round 2, plus every `follow_up` round since       | —       | —   | `pull request` is set when a resumed build already opened it |
| `fix`     | —    | only `follow_up` rounds since the last build      | yes     | —   | `pull request` always set; `Requirement` included          |
| `verify`  | —    | only `follow_up` rounds raised by verify          | —       | —   | `pull request` always set; `Requirement` included          |
| `job`     | —    | —                                                 | —       | yes | `goal`, `goal branch`, `issue`, `pull request`, `next round`, `prototypes`, `critical` are omitted |

Answers list visible questions only, in tree order; a hidden question's answer is never sent.

`## Linked tickets` is sent to every non-job stage when the ticket has dependencies or related tickets. A ticket runs no stage while a dependency is not merged, so every listed dependency is `done`. `update from base` is set on the first run after a dependency that was added once the goal branch existed has merged, in any stage.

`## Change requests` is sent to `fix` and `verify` runs of a ticket the user sent back from In review with Request changes, listing every one of them. They come only from the app, never from comments on the PR (ADR 0015). A change request's fix run gets the kind `change_request` and a fresh budget of 2 fix rounds for the red CI or failed verify that may follow it.

`## CI failure` and the `questions: only when stuck` line are sent to every stage of a CI-failure ticket: a ticket CI watch opened for a failed workflow, with the failed run, its failing jobs and the end of each one's log as its idea. It starts at `design` (no explore run), its runs may post only `follow_up` rounds (`submit_questions` refuses `requirement` and `design`), and its design run ends with `stage_done` after `submit_requirement`, which moves it to `ready(build)`. The instructions are in the section itself, so an Agent config repo with an older `ship` skill still works it.

`## Images` is sent to every stage of a ticket that has images, never to a job. Numbers are never reused: after image 2 of 3 is removed the list is 1 and 3. An image added while a run is working reaches the next run only.

### Variables

| Variable       | Source                                                                                         |
| -------------- | ---------------------------------------------------------------------------------------------- |
| `stage`        | ticket's current stage: `explore` `design` `build` `fix` `verify` `job`                        |
| `skillsDir`    | `~/.claude/skills` for Claude runs, `~/.agents/skills` for pi runs                             |
| `ticketId`, `ticketTitle` | ticket                                                                              |
| `owner/repo`, `baseBranch` | project (base = the repo's default branch unless the project overrides it)         |
| `goal`         | ticket slug: short kebab-case from the title, fixed at creation, unique per project            |
| `goalBranch`   | branch the ticket ships on (e.g. `ra/<ticketId>-<goal>`); fixed at creation                    |
| `issueNumber`, `issueURL` | the ticket's GitHub issue, created with the ticket                                 |
| `prNumber`, `prURL` | the PR `open_pr` created, once it exists                                                  |
| `nextRound`    | 1 + the highest round number on the ticket                                                     |
| `prototypes`   | ticket flag from creation (`{ prototypes }`), with the count if the user gave one              |
| `critical`     | ticket flag (default no): adds the implementation check in build                               |
| `idea`         | the user's text from ticket creation, verbatim                                                 |
| answers        | per round: the stored tree and answers                                                         |
| trigger        | the CI poller's result for the PR head: failing check runs, or `mergeable: false`              |
| job            | the schedule's name, cron and prompt                                                           |

## What each run hands back, and where the ticket goes

A run ends with its turn: the app starts Claude runs with background tasks disabled and without the subagent tool, so nothing outlives the turn. The stage is finished by its **outcome tool** (`open_pr`, `push_branch` or `nothing_to_fix`, `submit_proof`, `submit_questions`), or by `stage_done(summary)` for explore and job; the summary (or, without it, the agent's last message) goes on the card. The ticket's next state depends on what the run submitted:

| Stage     | Expected calls before `stage_done`                                                      | Next                                                                                 |
| --------- | --------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------ |
| `explore` | `submit_questions` (`purpose: requirement`), or none                                     | questions → `needs_input`, then `ready(design)`; none → `ready(design)`              |
| `design`  | `submit_requirement`, `submit_decisions`, `submit_questions` (`purpose: design`); with prototypes also `upload_artifact`, `submit_prototypes`, `start_preview` | `needs_input`, then `ready(build)` |
| `design` (CI-failure ticket) | `submit_requirement`, `submit_decisions`, `stage_done`; no round        | `ready(build)`                                                                        |
| `build`   | `push_branch`, `open_pr(draft: true)` (or `update_pr` when resumed)                     | `waiting` (CI, stage `ci`)                                                           |
| `ci`      | no run: the app polls until every check finished                                         | any check failed → `ready(fix)`; all green → `ready(verify)`                         |
| `fix`     | `push_branch`, or `nothing_to_fix(reason)` when nothing is left to fix                   | `waiting` (CI on the PR's current head, then verify); after 2 fix rounds still red → `failed` |
| `verify`  | `submit_proof(verdict)`, `update_pr` on PASS                                             | PASS: app marks the PR ready, waits for CI once more → `in_review`; FAIL → `ready(fix)` |
| `in_review` | no run: the user merges, or taps Request changes                                      | Request changes → `ready(fix)` with kind `change_request`; the verified commit is cleared |
| `job`     | anything the job needs                                                                  | `done`                                                                               |

- **A `follow_up` round** (`submit_questions` with `purpose: follow_up`) from any stage → `needs_input`, then `ready(<same stage>)` with `resumed: follow_up answered`.
- **"Run verify again"** — an option of a fix run's `follow_up` round with `"action": "reverify"`. When the user picks it, the ticket goes to `waiting` (CI on the PR's current head) and then to verify, instead of `ready(fix)`. The fix-round count is kept. The user's **Re-verify** button does the same when no round is open.
- **A push that is not the agent's** while the ticket is in fix (`ready`, or `needs_input` on a fix round) → the open round is cancelled and the ticket goes to `waiting` (CI on the new head). The fix-round count is kept.
- **Planned wait** (`continue_later`) from any stage or job → `waiting` until `continue_at` (none: straight away), then `ready(<same stage>)` in a new conversation with `## Handover` and `resumed: planned wait`. It happens however the run ends after the call; only the user's Stop overrides it (→ `backlog`; Start goes on with the note). The user's **Continue now** ends the wait early. After 3 continued runs in a row without a higher `done` → `failed`; Retry, Start and Continue now start that count again.
- **Loop guard** → the 4th run of build, fix or verify in a row that the agent ended with no new commit on the PR fails the ticket (`4 <stage> runs in a row with no new commit on the PR`). Runs ended by a usage limit, a restart, a Stop, the spend cap or in a planned wait do not count. Retry, Re-verify, a new PR head and a stage change start the count again.
- **No outcome** (a build that ends without a PR, a verify without a verdict, with no `follow_up` round) → the run failed: the app continues it once — the next Claude run resumes the same session, with `## Why the last run stopped` — and a second such end fails the ticket with the agent's last message. Retry resumes the session again.
- **Crash, kill, usage limit** → the run did not finish: re-queue the same stage with `resumed: …`; the skills resume from the checkout's state.
- **Time limit** → each run has one (the project's `runTimeoutMinutes`, else the server's `runTimeoutMinutes`, default 120; time paused does not count). A run that reaches it is stopped, and the ticket fails with `timed out after N minutes`.
- **`submit_questions` more than once in a run** → reject the second call with an error; the skills never do it.

## Contract points the app MCP must honour

The skills rely on these; they go beyond the tool list in `docs/architecture.md`.

1. **`purpose` on the question tree**: `"requirement" | "design" | "follow_up"`, top-level next to `round`. It decides the transition above. Default when absent: `follow_up`.
2. **`push_branch()` pushes the currently checked-out branch** to `origin` (no force) and refuses the default branch. Stage runs may push only the ticket's goal branch; job runs use it on PR branches, but never on a ticket's `ra/<id>-*` goal branch.
3. **`open_pr` opens from the goal branch into the base branch**; `update_pr`, `ci_status`, `ci_logs`, `get_issue` and `comment` target the ticket's PR or issue. Job runs have no ticket PR/issue, so for jobs these tools need an optional `number` argument (PR or issue number). `ci_status` in a job reads the checked-out branch's head.
4. **`start_preview(command, port)`** runs `command` from the checkout root in the ticket's sandbox, keeps it running after the run ends, and stops the previous preview. `submit_prototypes(list)` items carry `{ name, branch, description, artifacts: [ids], preview: { command, port } }` so the app can switch the preview when the user asks.
5. **`submit_proof(verdict, report_markdown, files)`**: `files` are paths relative to the checkout; image links in the markdown use the same relative paths (`.ship/<goal>/verify/<n>/<file>.png`), which the app rewrites to its artifact URLs.
6. **`nothing_to_fix(reason)`** is a fix run's outcome when there is nothing left to fix. It is refused outside fix runs, after `push_branch`, and in a run that posted a round; `push_branch` and `submit_questions` are refused after it.
7. **`submit_questions(tree, purpose, files)`**: `files` are artifact ids of the ticket (from `upload_artifact`), shown on the round as download links and listed with the ticket's files. An option's `action: "reverify"` is accepted only in a fix run's `follow_up` round.
8. **The `.github/` guard** refuses a push only when the agent's own commits change a file under `.github/`: a protected file that differs between the branch's head on GitHub and the pushed commit, unless it came in with a merge of the default branch (ADR 0019).
9. **`continue_later`** is refused with a time in the past or more than 31 days ahead, without a reason or note, twice in a run, and after a question round or the stage's outcome. After it the app refuses `submit_questions` and the stage's outcome tools; `stage_done` is still allowed.
10. **No merge tool**, and no tool that returns the GitHub token.

## Example — the first message of a design run

```markdown
You are running the `design` stage of the /ship flow for one ticket on the Sprintmind board.
Read ~/.claude/skills/ship/SKILL.md, then follow its "Stage: design" section in full.
You cannot reach the user except through the app's MCP tools. End the run with stage_done.

## Run

- ticket: 42 — Export a board
- stage: design
- project: s1n7ax/sprintmind
- base branch: main
- goal: board-export
- goal branch: ra/42-board-export
- goal directory: .ship/board-export/
- issue: #17 https://github.com/s1n7ax/sprintmind/issues/17
- pull request: none
- next round: 2
- prototypes: yes, 2–3
- critical: no
- review effort: medium
- time limit: 120 minutes for this run

## Idea

let me export a board

## Answers

Round 1 (requirement) — full tree and answers: .ship/board-export/rounds/1.json

- export-who — Who needs to export a board?: Only you, the owner
- export-trigger — Does an export happen only when you ask for it, or also on a schedule?: Only when I tap Export
- export-done-tickets — Should tickets in Done be in the export?: Yes, everything on the board — "but mark them as done"
```
