package mcpserver

// Tool descriptions and input schemas, written for the agent that calls them.

const descSubmitQuestions = `Post one round of questions to the user as a branching form on the ticket card.
The user is NOT watching live: they answer later, on their phone. Ask every question
you need in ONE tree (including follow-ups that only matter for some answers, using
showIf), then call stage_done and end your turn; a new run continues with the answers.

tree = {title, intro?, questions[]}. Each question:
- id: unique short id ("q1", "db", ...). Conditions may only reference EARLIER ids.
- kind: "single" (pick one option), "multi" (pick one or more), "text" (free text),
  "confirm" (user accepts with option id "yes" or types a correction; give no options).
- title: the question itself, one sentence. context: markdown on why it matters.
- options (single/multi only, at least one): {id, label, description?, recommended?,
  preview?: {markdown?, image? (artifact id from upload_artifact), url?}}. Mark at most
  one option recommended in a single question; put the recommended option first.
- allowOther: free-text answer allowed besides options (default true).
- showIf (optional): the question is shown only while the condition holds. Forms
  (exactly one per condition object):
    {"question": "q1", "anyOf": ["a", "b"]}   q1's answer includes option a or b
    {"question": "q1", "answered": true}      q1 has any answer (use for text questions)
    {"all": [cond, ...]}  {"any": [cond, ...]}  {"not": cond}
  A condition on a hidden question never holds (not even under "not"), so whole
  branches collapse when their parent is hidden.

Example: {"title":"Requirement","questions":[
 {"id":"db","kind":"single","title":"Which database?","options":[
   {"id":"pg","label":"Postgres","recommended":true},{"id":"sqlite","label":"SQLite"}]},
 {"id":"pool","kind":"text","title":"Max connections?","showIf":{"question":"db","anyOf":["pg"]}},
 {"id":"ok","kind":"confirm","title":"Ship behind a feature flag?"}]}

purpose: "requirement" (round 1), "design" (round 2: requirement confirmation + design),
"follow_up" (an extra round, the default) or "verify". Invalid trees are rejected with
every problem listed; fix them and call again.

Fix runs only: an option of a follow_up round may carry "action": "reverify" ("Run verify
again"). When the user picks it, the ticket goes back through CI to verify instead of to
another fix run.

files (optional): artifact ids from upload_artifact (a .github/ patch, say), shown as
download links on the round and listed with the ticket's files.`

const schemaSubmitQuestions = `{
  "type": "object",
  "required": ["tree"],
  "properties": {
    "purpose": {"type": "string", "enum": ["requirement", "design", "follow_up", "verify"],
      "description": "What the answers feed. Defaults to follow_up."},
    "files": {"type": "array", "items": {"type": "string"},
      "description": "Artifact ids (upload_artifact) to attach to the round as downloads."},
    "tree": {
      "type": "object",
      "required": ["title", "questions"],
      "properties": {
        "title": {"type": "string", "description": "Round heading shown on the card."},
        "intro": {"type": "string", "description": "Markdown shown above the questions."},
        "questions": {"type": "array", "minItems": 1, "items": {"$ref": "#/$defs/question"}}
      }
    }
  },
  "$defs": {
    "question": {
      "type": "object",
      "required": ["id", "kind", "title"],
      "properties": {
        "id": {"type": "string", "minLength": 1, "description": "Unique id; showIf may reference only earlier ids."},
        "kind": {"type": "string", "enum": ["single", "multi", "text", "confirm"]},
        "title": {"type": "string", "minLength": 1},
        "context": {"type": "string", "description": "Markdown: why this matters, trade-offs."},
        "options": {"type": "array", "items": {"$ref": "#/$defs/option"},
          "description": "Required (at least one) for single and multi; omit for text and confirm."},
        "allowOther": {"type": "boolean", "description": "Allow a free-text answer (default true)."},
        "showIf": {"$ref": "#/$defs/condition"}
      }
    },
    "option": {
      "type": "object",
      "required": ["id", "label"],
      "properties": {
        "id": {"type": "string", "minLength": 1},
        "label": {"type": "string", "minLength": 1},
        "description": {"type": "string"},
        "recommended": {"type": "boolean"},
        "action": {"type": "string", "enum": ["reverify"],
          "description": "Fix follow_up rounds only: picking this option sends the ticket back through CI to verify."},
        "preview": {
          "type": "object",
          "properties": {
            "markdown": {"type": "string"},
            "image": {"type": "string", "description": "Artifact id from upload_artifact."},
            "url": {"type": "string", "description": "Live preview URL from start_preview."}
          }
        }
      }
    },
    "condition": {
      "type": "object",
      "description": "Exactly one form: {question, anyOf} | {question, answered: true} | {all} | {any} | {not}.",
      "properties": {
        "question": {"type": "string", "description": "Id of an earlier question."},
        "anyOf": {"type": "array", "items": {"type": "string"}, "description": "Option ids of that question."},
        "answered": {"type": "boolean", "description": "True: holds when that question has any answer."},
        "all": {"type": "array", "items": {"$ref": "#/$defs/condition"}},
        "any": {"type": "array", "items": {"$ref": "#/$defs/condition"}},
        "not": {"$ref": "#/$defs/condition"}
      }
    }
  }
}`

const descSubmitRequirement = `Save the ticket's requirement as markdown (goal, behaviour, constraints,
acceptance criteria, out of scope). It becomes the GitHub issue body and the contract
later stages build and verify against. Call again to replace it.`

const descSubmitDecisions = `Save the ticket's design decisions as markdown (each decision, who decided,
rejected alternatives). Later stages read it. Call again to replace it.`

const schemaMarkdown = `{
  "type": "object",
  "required": ["markdown"],
  "properties": {"markdown": {"type": "string", "minLength": 1}}
}`

const descSubmitPrototypes = `Record 2–3 prototype options built on separate local branches, so the user
can pick one. Upload screenshots first with upload_artifact and pass their ids as
artifacts; give preview.command and preview.port so the app can serve the prototype
live (the command runs from the checkout root, e.g. "cd .ship/<goal>/prototypes/<name>
&& npm run dev -- --port 5173"). Then ask the user to pick with submit_questions (one
single question, one option per prototype, option ids equal to the prototype names).`

const schemaSubmitPrototypes = `{
  "type": "object",
  "required": ["prototypes"],
  "properties": {
    "prototypes": {
      "type": "array",
      "minItems": 1,
      "items": {
        "type": "object",
        "required": ["name", "branch", "description"],
        "properties": {
          "name": {"type": "string", "description": "Short unique kebab-case name, e.g. \"cards\"."},
          "branch": {"type": "string", "description": "Local branch holding this prototype."},
          "description": {"type": "string", "description": "One line: what sets it apart."},
          "artifacts": {"type": "array", "items": {"type": "string"}, "description": "Screenshot artifact ids from upload_artifact."},
          "preview": {
            "type": "object",
            "required": ["command", "port"],
            "properties": {
              "command": {"type": "string", "description": "Shell command, run from the checkout root, that serves this prototype."},
              "port": {"type": "integer", "minimum": 1, "maximum": 65535}
            }
          }
        }
      }
    }
  }
}`

const descStartPreview = `Start (or restart) a dev server in the working directory so the user can try
it from their phone. command must start a server listening on port (on localhost); the
app proxies it and returns the public URL to put in question previews or reports.
branch optionally names the prototype branch being previewed.`

const schemaStartPreview = `{
  "type": "object",
  "required": ["command", "port"],
  "properties": {
    "branch": {"type": "string", "description": "Optional branch the preview shows."},
    "command": {"type": "string", "minLength": 1, "description": "Shell command run in the working directory."},
    "port": {"type": "integer", "minimum": 1, "maximum": 65535}
  }
}`

const descSubmitProof = `Attach the final test evidence to the ticket card: verdict PASS or FAIL, a
markdown report of what was tested and how (commands, observed results), and files
(screenshots, logs) as paths inside the working directory, which are uploaded for you.
Report images whose path is one of the files show inline on the ticket's Proof tab; a
file that cannot be stored is listed in the result and never fails the proof. The PR
gets the report as text, with a link to the ticket's Proof tab instead of images.`

const schemaSubmitProof = `{
  "type": "object",
  "required": ["verdict", "report_markdown"],
  "properties": {
    "verdict": {"type": "string", "enum": ["PASS", "FAIL"]},
    "report_markdown": {"type": "string", "minLength": 1},
    "files": {"type": "array", "items": {"type": "string"},
      "description": "Paths (relative to, or inside, the working directory)."}
  }
}`

const descUploadArtifact = `Upload one file from the working directory (e.g. a screenshot) and get its
artifact id, for question option previews, prototype screenshots or reports.`

const schemaPath = `{
  "type": "object",
  "required": ["path"],
  "properties": {"path": {"type": "string", "minLength": 1,
    "description": "Path relative to, or inside, the working directory."}}
}`

const descPushBranch = `Push the ticket's goal branch (commit first) to GitHub. Never force-pushes, so
do not rewrite already-pushed history; the default branch is never pushed. A ticket run
pushes only its own goal branch; a job run any branch except the default one and the
tickets' ra/<id>-* goal branches. Returns the branch and pushed commit.`

const schemaNone = `{"type": "object", "properties": {}}`

const descOpenPR = `Open the ticket's pull request from its goal branch into the default branch
(push_branch first). draft defaults to true; the app marks it ready after verification.
You cannot merge: only the user merges, after review.`

const schemaOpenPR = `{
  "type": "object",
  "required": ["title", "body"],
  "properties": {
    "title": {"type": "string", "minLength": 1, "description": "Conventional-commit style title."},
    "body": {"type": "string", "minLength": 1, "description": "Markdown description."},
    "draft": {"type": "boolean", "description": "Open as draft (default true)."}
  }
}`

const descUpdatePR = `Replace the description (body) of the ticket's pull request.`

const schemaBody = `{
  "type": "object",
  "required": ["body"],
  "properties": {
    "body": {"type": "string", "minLength": 1, "description": "Markdown."},
    "number": {"type": "integer", "minimum": 1, "description": "Scheduled jobs only: the PR or issue number to act on. Ticket runs omit it."}
  }
}`

const schemaNumber = `{
  "type": "object",
  "properties": {"number": {"type": "integer", "minimum": 1, "description": "Scheduled jobs only: the PR or issue number to act on. Ticket runs omit it."}}
}`

const descGetTicket = `The ticket this run works on: title, idea, requirement, decisions, every question
round with the user's answers, prototypes and the latest proof.`

const descCreateIssue = `Open a GitHub issue in the project (e.g. for a TODO you leave in the code).
Returns its number and URL.`

const schemaCreateIssue = `{
  "type": "object",
  "required": ["title", "body"],
  "properties": {
    "title": {"type": "string", "minLength": 1},
    "body": {"type": "string", "minLength": 1, "description": "Markdown."}
  }
}`

const descCIStatus = `CI on the head commit of the ticket's pull request: overall state
(pending | success | failure) and every check with name, status, conclusion and URL.
Do not poll in a loop: the app waits for CI itself and starts a fix run when it fails.`

const descCILogs = `The failing part (up to 200 lines leading to the error) of one CI check's log,
by check name as listed by ci_status.`

const schemaCILogs = `{
  "type": "object",
  "required": ["check"],
  "properties": {
    "check": {"type": "string", "minLength": 1, "description": "Check name from ci_status."},
    "number": {"type": "integer", "minimum": 1, "description": "Scheduled jobs only: the PR or issue number to act on. Ticket runs omit it."}
  }
}`

const descGetIssue = `The ticket's GitHub issue: number, title, body (the requirement), state, labels.`

const descComment = `Post a markdown comment on the ticket's pull request (or its issue while there
is no pull request). Use sparingly for things reviewers should see on GitHub.`

const descListPulls = `List the project's open pull requests (number, title, branch, head sha, draft).`

const descNothingToFix = `Fix runs only: end the fix without a push, because there is nothing left to fix
(the failure is already fixed on the PR's head, say by the user's own push). reason says why,
in a sentence the user reads on the ticket. The ticket goes back to CI on the PR's current
head and then to a fresh verify; it never skips them, so a wrong call fails verify again
and spends a fix round. Not allowed after push_branch or submit_questions in the same run.
Call stage_done after it.`

const schemaNothingToFix = `{
  "type": "object",
  "required": ["reason"],
  "properties": {"reason": {"type": "string", "minLength": 1, "description": "Why there is nothing to fix."}}
}`

const descContinueLater = `Spread this stage over several runs: end this run now and let the app start
the same stage again at continue_at, as often as needed. Use it only when a real outside
limit stops the work (a daily quota, a rate limit, data that comes later) or the task is too
big for one run's time limit (the "time limit" line of your run instructions; stop well
before it). Never use it to put off work you can do now, to wait for CI, or to wait for the
user (submit_questions does that).

The next run is a NEW conversation: it gets your handover note, your progress and the files
in your working directory, and nothing else you know. So first save every result in files
there, then write in handover what is done, what is left, where the results are, how to go
on, and what you learned that the next run must not find out again.

done, total and unit are the progress the user sees ("300 of 2,000 songs done"). Count the
same thing every time: after 3 continued runs in a row in which done did not go up, the
ticket fails. One call per run, and not after submit_questions or the stage's outcome tool.
Then call stage_done and end your turn.`

const schemaContinueLater = `{
  "type": "object",
  "required": ["reason", "done", "handover"],
  "properties": {
    "reason": {"type": "string", "minLength": 1, "description": "One short sentence the user reads: why the work cannot go on now."},
    "done": {"type": "number", "minimum": 0, "description": "How much is finished so far, over all runs."},
    "total": {"type": "number", "minimum": 0, "description": "How much there is in all; leave out when it is not known."},
    "unit": {"type": "string", "description": "What done and total count, in the plural, e.g. songs."},
    "handover": {"type": "string", "minLength": 1, "description": "Markdown note for the next run."},
    "continue_at": {"type": "string", "format": "date-time", "description": "When to continue: RFC 3339 with an offset, e.g. 2026-03-02T09:00:00+01:00; at most 31 days ahead. Leave out to continue straight away, when only this run's time is the limit."}
  }
}`

const descStageDone = `Record this run's summary. summary (markdown) tells the user and the next stage
what was done, what is left, and anything surprising. The stage's outcome tool (open_pr,
push_branch, nothing_to_fix, submit_proof, submit_questions) is what finishes it, or continue_later
when the stage goes on in a later run; call this last, then end your turn.`

const schemaStageDone = `{
  "type": "object",
  "required": ["summary"],
  "properties": {"summary": {"type": "string", "minLength": 1}}
}`

const descBoard = `Every ticket and job on this project's board: id, kind, title, status, stage,
issue and PR numbers, status note, fix rounds, last update and the link that opens it
in the app. plannedWait (reason, progress, continuesAt) is there only on a ticket whose
agent chose to continue later: it waits on purpose and starts by itself. Start here for "what's on the board?" questions.`

const descTicket = `Everything on one ticket or job of this project: idea, requirement, decisions,
every question round with the user's answers, its runs (id, stage, status, summary,
error, times), prototypes, the latest proof report, its PR number and its link. files
lists every file the board keeps for it: id, name, type, size, where it comes from
(which proof and verify run, ticket image, prototype, round preview, or an upload
attached to nothing), missing with the reason when the board cannot find it, and the
link that opens it in the app. Open one with open_file, read a run's log with run_log
and its PR's CI with ci_status.`

const descOpenFile = `Open one file of a ticket or job of this project: give the ticket number and the
file's id from the ticket tool's files. Text and HTML files (read as text, never
rendered) and images are copied into your own working directory; the result gives
the copy's path: read it with your file-reading tool, a page at a time (offset and
limit) when it is long. A missing file, one that is neither text nor an image (a zip,
a video), or an image when your model cannot look at images is not copied, and the
result says why. Changes nothing on the board.`

const schemaOpenFile = `{
  "type": "object",
  "required": ["ticket", "file"],
  "properties": {
    "ticket": {"type": "integer", "description": "Ticket number (#id)."},
    "file": {"type": "string", "description": "The file's id, from the ticket tool's files."}
  }
}`

const schemaTicket = `{
  "type": "object",
  "required": ["id"],
  "properties": {"id": {"type": "integer", "description": "Ticket number (#id)."}}
}`

const descRunLog = `Log lines of one run of this project (the agent's text, tool calls and their
results, errors, app notes), in order. Page with offset; grep keeps only lines that
contain the text (case-insensitive). Returns at most limit lines (default 200, max 500).`

const schemaRunLog = `{
  "type": "object",
  "required": ["run_id"],
  "properties": {
    "run_id": {"type": "integer", "description": "Run id, from ticket."},
    "offset": {"type": "integer", "description": "Skip this many lines first."},
    "limit": {"type": "integer", "description": "Lines to return (default 200, max 500)."},
    "grep": {"type": "string", "description": "Only lines containing this text."}
  }
}`

const descSearch = `Find this project's tickets and jobs from words the user gave you: a rough
description, a name, an error message. A ticket matches when every word appears
(case-insensitive) somewhere in its title, idea, requirement, decisions, status note,
question rounds and answers, PR number, run summaries and errors, proof or run logs.
Results are ranked by how many of those fields matched, each with the fields, a snippet
and its link. Try again with other or fewer words when nothing matches.`

const schemaSearch = `{
  "type": "object",
  "required": ["query"],
  "properties": {"query": {"type": "string", "description": "Words to look for."}}
}`

const descNotify = `Tell the user about one problem you found on the board: it becomes a push
notification and a Manager conversation they can open. title is one short line; body
(markdown) says what is wrong and why, naming each ticket as #id with its link; tickets
lists the ticket ids it is about; key names the problem and must stay the same for the
same problem across checks (e.g. "failed:#7", "fix-loop:#12", "red-ci:#9",
"duplicate:#4,#9", "accounts-limited"). The app only notifies a key it has not notified
yet, or whose body changed, so reuse the exact body of an unchanged problem.`

const schemaNotify = `{
  "type": "object",
  "required": ["title", "body", "key"],
  "properties": {
    "title": {"type": "string"},
    "body": {"type": "string", "description": "Markdown."},
    "tickets": {"type": "array", "items": {"type": "integer"}},
    "key": {"type": "string", "description": "Stable id of the problem."}
  }
}`

const descProposeTicket = `Draft a ticket for the user, only when they asked you for one. The app shows
the draft in the conversation with Create and Create & start buttons; nothing is
created on the board or GitHub until the user taps one, so never say the ticket exists.
The user's tap decides Backlog or Ready. title is one short line; idea (markdown) is
what the ticket is for, in the user's terms. agent, model,
effort and prototypes only when the user named them; leave them out for the project's
defaults. replaces: the id of an earlier draft this one redoes (it can then no longer be
created); drafts linked to it follow the new one. Call once per ticket; several times for
several tickets.

links: how this ticket relates to tickets on the board (ticket: its #id) and to other
drafts of this conversation (draft: the id propose_ticket returned). Add them yourself
whenever they belong, not only when asked: depends_on when this ticket needs the other's
work merged first (it waits until that one is done; "B after A" means B depends_on A),
blocks when the other needs this one's work first, related when they touch the same
thing but neither waits. A draft that depends on another draft can only be created
after that one is; a dependency loop is refused. The user sees every link on the draft
and creates them with the ticket.`

const schemaProposeTicket = `{
  "type": "object",
  "required": ["title", "idea"],
  "properties": {
    "title": {"type": "string", "minLength": 1},
    "idea": {"type": "string", "minLength": 1, "description": "Markdown."},
    "agent": {"type": "string", "enum": ["claude", "pi"]},
    "model": {"type": "string"},
    "effort": {"type": "string"},
    "prototypes": {"type": "boolean"},
    "replaces": {"type": "integer", "description": "Id of the draft this one redoes."},
    "links": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["kind"],
        "properties": {
          "kind": {"type": "string", "enum": ["depends_on", "blocks", "related"], "description": "How the other ticket or draft relates to this one."},
          "ticket": {"type": "integer", "description": "Ticket #id on the board."},
          "draft": {"type": "integer", "description": "Draft id in this conversation."}
        }
      }
    }
  }
}`
