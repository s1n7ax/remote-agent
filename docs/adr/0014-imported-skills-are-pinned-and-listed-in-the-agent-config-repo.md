# Imported skills are listed in the agent config repo and held at one commit

Runs can get skills from third-party git repositories (e.g. Anthropic's `frontend-design`) without copying them into the agent config repo: the agent config repo holds a list of their URLs, and every run of every project gets them next to its own skills. Unlike the agent config repo itself, which runs take at its latest commit (ADR 0012), each imported skill stays at one commit until the user updates it, because it is code someone else writes that runs unattended with full permissions in the user's projects; when upstream moves on, the Skills tab links to GitHub's compare view so the user reads the change before taking it. The list lives in the agent config repo, so it gets review and history and the app still never edits config; with no agent config repo there are no imports. The agent config repo's own skills win a name clash, and the stage skills can never be replaced by an import.

## Considered Options

- Follow each import's latest commit at every run start, like the agent config repo. Rejected: an upstream change, or a malicious one, would reach unattended runs unseen.
- Keep the list in the app's Settings. Rejected: no review or history, and a second place holding agent config next to the repo.
- Choose per project which imports a project gets. Rejected: the agent config is one set for every project, and a skill that does not apply simply does not trigger.
- Claude Code plugins and marketplaces. Rejected: they reach Claude Code runs only, not pi runs.
