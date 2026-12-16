---
status: accepted
---

# Built-in skills fill in whatever the agent config repo leaves out

The agent config repo no longer has to hold the stage skills: any commit is used as it is, and runs get every built-in skill and subagent the repo does not replace by name, so a repo holding only `AGENTS.md` gives runs the user's instructions on top of the built-in /ship flow. A repo skill replaces the built-in skill of the same name as a whole folder (a folder without `SKILL.md` does not count), a repo subagent file replaces the built-in file of the same name, and an imported skill replaces a built-in helper but never a stage skill (ADR 0014); the built-in skills are the last fallback. This supersedes the rule of ADR 0012 and ADR 0013 that a commit without the stage skills is not used: a commit missing one is no longer a bad merge, and there is no warning about it; runs still keep the last fetched commit when GitHub cannot be reached.

## Considered Options

- Fill in only the five stage skills, and take helpers and subagents only from the repo. Rejected by the user: an `AGENTS.md`-only repo would silently lose review, simplify and the commit conventions in build runs.
- Keep refusing repos without the stage skills. Rejected: it forces every user to copy and maintain the app's stage skills just to add personal instructions.
- Mix a repo skill's files into the built-in folder of the same name. Rejected: a half-replaced skill would read files its author never wrote.

## Consequences

- A built-in skill can be replaced but never removed by the repo.
- A mistaken deletion of a stage skill in the repo goes unnoticed: runs quietly use the built-in one.
