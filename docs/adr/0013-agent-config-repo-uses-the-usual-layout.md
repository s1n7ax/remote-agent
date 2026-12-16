---
status: accepted; amended by ADR-0016 (built-in skills fill in what the agent config repo leaves out)
---

# The agent config repo uses the usual agent config layout, and only that layout

The repo of ADR 0012, renamed the agent config repo, follows the layout personal agent configs already use: `AGENTS.md` at the root, skills in `skills/<name>/`, subagents in `agents/` and slash commands in `commands/`, so one repo serves both the app and the user's own Claude Code and pi setup. Every run (stage, job and Manager) gets all four, with `AGENTS.md` as its personal instructions; the app's rules (ADR 0002, never merge, questions only on the card) win when `AGENTS.md` clashes with them. Only the new layout is accepted: a commit without the stage skills under `skills/` is not used, even if it was the working commit before the change, and runs fall back to the built-in skills until the repo is moved. The built-in skills in this repository use the same layout (`skills/`, `agents/`), and anything else at the root of the repo is ignored.

## Considered Options

- Accept both layouts, using root skill folders when there is no `skills/`. Rejected: two layouts to support and explain, possibly for good, for a one-time move of one repo.
- Keep `AGENTS.md` out of unattended runs. Rejected: the point is that runs behave like the user's own agent; the app's rules still take precedence where it matters.
