---
status: accepted; amended by ADR-0016 (built-in skills fill in what the agent config repo leaves out)
---

# Imported skills are added in the app and held at one commit

Runs can get skills from third-party git repositories (e.g. Anthropic's `frontend-design`) without copying them into the agent config repo: the user pastes their URLs on the Skills tab, the app keeps the list in its own database, and every run of every project gets them next to the agent config repo's own skills (or the built-in skills when no agent config repo is set). Unlike the agent config repo itself, which runs take at its latest commit (ADR 0012), each imported skill stays at one commit until the user presses Update, because it is code someone else writes that runs unattended with full permissions in the user's projects; when upstream moves on, the Skills tab links to GitHub's compare view so the user reads the change before taking it. The app fetches each commit once into its own cache, outside every sandbox, so run starts do no network work for imports and a repository that disappears keeps working. The agent config repo's own skills win a name clash, and the stage skills can never be replaced by an import. This amends ADR 0012 only in that the Skills tab is no longer wholly read-only: the list of imports is edited there; the agent config repo is still never edited by the app.

## Considered Options

- Follow each import's latest commit at every run start, like the agent config repo. Rejected: an upstream change, or a malicious one, would reach unattended runs unseen.
- Keep the list as a file in the agent config repo, changed by commits or PRs. Rejected by the user: imports must be added from the web app.
- Keep the list in the agent config repo, written by the app. Rejected: it overturns "the app never edits the agent config repo" and needs an agent config repo; the cost is that the list has no git history or review.
- Choose per project which imports a project gets. Rejected: the agent config is one set for every project, and a skill that does not apply simply does not trigger.
- Claude Code plugins and marketplaces. Rejected: they reach Claude Code runs only, not pi runs.
