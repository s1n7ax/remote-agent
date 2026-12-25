# Sprintmind

A self-hosted board where coding agents work tickets through the /ship flow while the user answers their questions and reviews their pull requests from a phone.

## Work

**Project**:
A GitHub repository registered on the board, with its own kanban and its own clone of the repository on the server, from which every ticket clone is made.
_Avoid_: repo (when meaning the board entry), workspace

**Add project**:
Putting a repository that already exists on GitHub, and that a GitHub token reaches, on the board as a project.
_Avoid_: import, create project (see New project)

**New project**:
Starting a project from nothing: the app creates a new GitHub repository for one of the GitHub tokens' owners and puts it on the board as a project.
_Avoid_: create repo, empty project, blank project

**Ticket**:
One unit of work on a project's board, anchored to a GitHub issue, carrying its idea, requirement, decisions, rounds, runs and proof.
_Avoid_: card, task, job (see Job)

**Idea**:
The text the user writes when creating a ticket, in markdown, saying what should change; it never changes after the ticket is created and is copied into the ticket's GitHub issue.
_Avoid_: description, body, prompt (a job's and a schedule's text)

**Ticket ID**:
The app's own number for a ticket or job, unique across every project, written `#<id>`; the Manager and the Links section name tickets by it, and it is usually not the ticket's GitHub issue number.
_Avoid_: ticket number, issue number (that is the GitHub issue's own `#N`)

**Job**:
A ticket created by a schedule that runs one prompt once, without the /ship stages.
_Avoid_: cron, scheduled task

**Schedule**:
A cron expression and prompt that creates a job each time it fires.

**CI watch**:
A project's setting under which the app itself, with no agent, keeps an eye on chosen GitHub Actions workflows on the default branch (by default the scheduled ones) and opens a CI-failure ticket when one fails.
_Avoid_: CI monitor, CI job watcher, job (see Job)

**CI-failure ticket**:
A ticket CI watch created for one failed workflow, marked with a "CI" badge, that starts on its own and is worked without the usual question rounds.
_Avoid_: CI ticket, alert ticket, auto ticket

**Ticket image**:
An image the user attached to a ticket, numbered in the order it was added, that every later run of the ticket can look at. It stays on the board and never goes to GitHub.
_Avoid_: attachment, screenshot (screenshots are files a run uploads)

**Ticket file**:
Any file the board keeps for a ticket: its ticket images, the files of each of its proofs, its prototype screenshots, its rounds' preview images, and files its runs uploaded without attaching them to anything.
_Avoid_: attachment, artifact (the code's name for the stored file)

**Stage**:
The /ship step a ticket is in: explore, design, build, ci, fix, verify, merged or job.
_Avoid_: phase, step

**Status**:
Where a ticket stands: backlog, needs input, ready, working, waiting, in review, done or failed. The board has a column for each one except backlog, whose tickets are on the Backlog tab.
_Avoid_: column, state

**Backlog**:
A project's tickets that nothing works on until the user starts them or their start time comes: new ones not started yet, and ones the user stopped or reopened. They are on their own tab, not on the board.
_Avoid_: backlog column, icebox, to-do list

**Waiting on you**:
A ticket or job in needs input, in review or failed: the statuses where nothing moves until the user acts. Each project's count of them is kept per status and shown in that status's color.
_Avoid_: blocked (a dependency blocks), attention needed, unread

**Wait reason**:
The note a ticket or job in Ready shows while its run has not started: the first thing stopping it (a restart, a dependency, a free run slot, the browser), with how long it has waited since it was queued.
_Avoid_: hold note, blocker, queue status

**Planned wait**:
A pause between two runs of the same stage that the agent asked for, because of an outside limit or a task too big for one run; the app continues the ticket or job by itself at the time the agent gave, in a new conversation.
_Avoid_: pause (a run the user paused), usage-limit wait (an account's quota), sleep, snooze, schedule

**Handover note**:
What an agent writes for the next run when it asks for a planned wait: what is done, what is left, how to continue and what it learned.
_Avoid_: summary (every run's closing words), checkpoint, progress file

**Dependency**:
A link saying one ticket may not run any stage until another ticket of the same project is done (its PR merged); "B depends on A", "A blocks B".
_Avoid_: blocker, prerequisite, parent

**Related ticket**:
A two-way link between two tickets of the same project that is only a cross-reference and never holds either back.
_Avoid_: linked issue, see-also

**Ticket clone**:
A ticket's own copy of its project's repository on the server, which its runs work in; the app deletes it once the ticket no longer needs it, and only what was pushed to GitHub outlives it.
_Avoid_: worktree, workspace, checkout (when meaning the folder on the server)

**Agent home**:
The home folder a ticket's runs get on the server, holding their caches, installed packages and agent transcripts; it is deleted together with the ticket clone.
_Avoid_: home dir, sandbox home

**Won't do**:
A ticket the user closed from the board without building it; it sits in Done, labelled won't do, until it is reopened.
_Avoid_: cancelled, rejected, wontfix, abandoned

## Questions

**Round**:
One question tree posted on a ticket at once, with the user's answers; it completes, and the ticket advances, only when the user submits it with every visible question answered.
_Avoid_: question batch, survey

**Question tree**:
The questions of a round, where a question can be shown only when an earlier answer matches.
_Avoid_: form, questionnaire

**Purpose**:
What a round is for: requirement, design, follow-up or spend cap.

**Rewind**:
Changing the answers of a round the user already submitted, which takes the ticket back to that round: every later round, and the work built on the old answers, is thrown away. Only possible until the ticket's build starts.
_Avoid_: reopen (a won't-do ticket is reopened), edit answers, undo

## Agents

**Run**:
One agent process working one stage of one ticket.
_Avoid_: session, execution

**Working time**:
How long a run worked: from the moment it started until it ended, or until now while it is live, leaving out the time it sat paused; it is the clock a run's time limit counts, and the duration the Log tab shows for each run and, summed, for the ticket.
_Avoid_: duration (alone), elapsed time, wall-clock time, runtime

**Working list**:
The one list, opened from the header's “N working” count, of every run working right now (running or paused) in any project, Manager replies left out; it is for looking only, and each row leads to its ticket.
_Avoid_: activity feed, run list, agents page, dashboard

**Account**:
A subscription login the app runs agents on and rotates between when one hits its usage limit: a Claude account (a Claude Pro/Max subscription) for Claude runs, or a ChatGPT account (a ChatGPT plan) for Pi runs on the ChatGPT plan.
_Avoid_: profile, credential, login

**Usage limit**:
The point where an account's subscription quota, or a limit the user set on it, is exhausted until it resets.
_Avoid_: rate limit (for the subscription quota), throttle

**Parallel-run limit**:
The most runs the app lets work at once across every project; Manager replies and runs in the question lane are outside it. The server config sets its default, and a value set in Settings replaces that default.
_Avoid_: max runs, concurrency, slots (a slot is one place under the limit)

**Question stage**:
A stage that ends by asking the user a round: explore or design.
_Avoid_: requirement stage, early stage

**Question lane**:
Extra places on top of the parallel-run limit, one by default, that only question stages may use, and only while every slot under the limit is busy.
_Avoid_: VIP slot, VIP agent, requirement lane, reserved slot

**Spend cap**:
The daily or per-ticket USD limit on OpenRouter cost for Pi runs.
_Avoid_: budget

**Platform**:
Where a Pi run's model is served and paid for: the ChatGPT plan, on a ChatGPT account's included usage, or OpenRouter, billed per token. Every Pi model the user picks names its platform.
_Avoid_: provider (Pi's word), backend, route

**Model picker**:
The one control, used everywhere a run's model is chosen (a new ticket, a ticket, a project's defaults, a schedule, a Manager conversation), that picks the agent, the platform, the model and the effort together: a "Runs on" switch between Claude, the ChatGPT plan and OpenRouter, then that platform's models, then the effort, so each platform is named once.
_Avoid_: model chips, model selector, provider selector, agent pickers

**Manager**:
A project's own agent that the user chats with about that project's board, tickets and environment; it looks, answers and drafts tickets on request, and never changes anything on the board or GitHub itself.
_Avoid_: assistant, chatbot, supervisor

**Manager panel**:
The place where the user talks to the Manager, opened over or beside whatever screen they are on, so that screen stays where it was.
_Avoid_: Manager tab, Manager page, Manager screen, chat window

**Open ticket**:
The ticket on screen when the user sends the Manager a message; the message carries it, so "this ticket" means that one.
_Avoid_: current ticket, active ticket, context

**Ticket draft**:
A ticket the Manager proposed in a conversation, a title, an idea and its links (to tickets of the project or to other drafts of the conversation), that becomes a ticket only when the user taps Create (to Backlog) or Create & start (to Ready), together with its links; it cannot be edited, only redone by the Manager.
_Avoid_: suggestion, proposal, pending ticket

**Conversation**:
One kept thread of messages between the user and a project's Manager, which the user can reopen and continue.
_Avoid_: chat, thread, session

**Last message**:
The newest message in a conversation, one the user sent or one the Manager sent (a reply or a Notice); changing the conversation's agent, model or effort is not a message.
_Avoid_: last activity, last update

**Unsent message**:
A message the user sent, to the Manager or to a run, that the server has not confirmed: it is on its way or it failed. It is kept only on the device it was written on, a failed one until the user retries, edits or deletes it, and it does not count as a conversation's last message.
_Avoid_: draft (see Ticket draft), pending message, queued message

**Notice**:
A problem on the board the Manager found on its own and sent to the user as a push notification, opening in a conversation.
_Avoid_: alert, warning

**Agent config repo**:
The one GitHub repository, set in Settings, whose default branch holds what every run gets, in the usual agent config layout: personal instructions in `AGENTS.md`, skills in `skills/<name>/`, subagents in `agents/` and slash commands in `commands/`.
_Avoid_: skills repo, skills project (the board entry for it), skills source, skills remote

**Personal instructions**:
The `AGENTS.md` at the root of the agent config repo, given to every run as the user's own instructions across projects; the app's rules win when they clash.
_Avoid_: global instructions, user CLAUDE.md, system prompt

**Imported skill**:
A skill from a third-party git repository that the user added by URL on the Skills tab of Settings, kept in the app and held at one commit until the user updates it; every run gets it next to the agent config repo's own skills (or the built-in skills), which win when the names clash.
_Avoid_: external skill, third-party skill, vendored skill, remote skill

**Built-in skills**:
The skills and subagents that ship with the app, in this repository's `skills/` and `agents/` folders; runs get every one of them that neither the agent config repo nor an imported skill replaces by name.
_Avoid_: seed skills, default skills, local skills

**Browser**:
The one browser the app shares across every project, which a verify run, a job's run or a design run with prototypes holds while it works, paused or not.
_Avoid_: browser slot, Playwright (the tool that drives it)

**MCP server**:
A program or URL that gives runs extra tools; every run gets the app's own `sprintmind` server, the servers set in the server config, and the added MCP servers.
_Avoid_: MCP, tool server, plugin, integration

**Added MCP server**:
An MCP server the user added in Settings: a local command, a remote URL with a key or header, or a remote URL with a sign-in. It reaches every run and Manager of every project.
_Avoid_: custom MCP, user MCP, extra server

**MCP secret**:
A key, header value, environment value or sign-in token of an added MCP server; only the app holds it, and no agent ever sees it.
_Avoid_: MCP credential, MCP token (the run's token for the app's own server)

**Sandbox**:
The bubblewrap jail one run executes in, seeing only its project directory.
_Avoid_: container, VM

## Review

**Proof**:
A run's test evidence (verdict, report and screenshots), shown in full on the ticket's Proof tab; the PR gets the report as text with a link to that tab, never the screenshots.
_Avoid_: test report, evidence bundle

**Test**:
One behavior a proof checked: its title, its verdict (PASS, FAIL or NOT RUN), its steps, and its Before and After screenshots.
_Avoid_: test case, check, scenario

**Steps**:
The numbered actions a test took to check its behavior; hidden on the Proof tab until you open the test.
_Avoid_: test steps, instructions

**Screenshot viewer**:
The full-screen view that opens when you tap any screenshot or ticket image, where you zoom, move around and go to the next or previous one.
_Avoid_: lightbox, zoom, image zoom

**Prototype**:
One of 2–3 alternative designs built on its own branch for the user to pick from.
_Avoid_: mockup, variant

**Preview**:
A dev server for a ticket or prototype, proxied to the user over the tailnet.
_Avoid_: demo, staging

**Request changes**:
The user's action on an In review ticket that sends it back to work: a fix run changes the same branch and PR, and the ticket returns to In review through CI and testing with new proof.
_Avoid_: send back, reject, reopen (a won't-do ticket is reopened)

**Change request**:
What the user sends with Request changes: a required note and optional ticket images, kept on the ticket in order with every earlier one; the note's text is also posted on the PR.
_Avoid_: feedback, review comment (comments on GitHub are never read), revision

**Verified SHA**:
The PR head commit that passed final validation; only that commit may reach in review.

**Fix round**:
One trip of a ticket through the fix stage, counted when the app sends the ticket to fix; a ticket gets 2 before it fails, and Retry or a change request gives it 2 again.
_Avoid_: fix attempt, retry (Retry is the user's button)

**Nothing to fix**:
How a fix run ends when the branch already does what is needed: it gives a reason instead of pushing, and the ticket goes back through CI to verify.
_Avoid_: no-op fix, empty push

**Re-verify**:
The user's way to send a ticket in fix back through CI to verify on the PR's current head, from a round answer or the ticket's button, without another fix run.
_Avoid_: rerun verify, recheck, retry (Retry reruns the failed stage)

**Loop guard**:
The app's rule that fails a ticket after 4 runs of one of build, fix or verify in a row with no new commit on the PR.
_Avoid_: run limit, retry limit (a run ending unfinished twice is its own rule)

**Workflow patch**:
A patch file under `.github/` that an agent may not push, which it attaches to a round so the user can download it and apply it themselves.
_Avoid_: workflow change (alone), handoff file

## GitHub

**GitHub token**:
A fine-grained GitHub personal access token added in the app; it reaches the repositories of one owner, the user or one organization, and the app uses it for every project of that owner.
_Avoid_: PAT, credential, key

**Owner**:
The GitHub user or organization a repository belongs to, the part before the slash in `owner/name`; it decides which GitHub token a project uses.
_Avoid_: org (when it may be the user), account (see Account)

## Server

**Sprintmind**:
This app: the board, the tools it gives to agents, and the service that runs both on the server. It is written `sprintmind` where only lowercase letters work, such as in commands.
_Avoid_: remote-agent (the old name, kept only where stored data depends on it), Agents

**App version**:
One build of the app and its server setup that a deploy installed on the server; the server can be rolled back only to an app version it still keeps.
_Avoid_: generation (Nix's word for it), release, build, deployment
