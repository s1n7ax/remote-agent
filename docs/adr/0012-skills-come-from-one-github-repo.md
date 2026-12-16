---
status: accepted; its layout and name are amended by ADR-0013, its stage-skill rule superseded by ADR-0016
---

# Skills come from one GitHub repository, and the app never edits them

Runs take their skills and subagent definitions from one skills repo on GitHub, fetched at the latest commit of its default branch when each run starts, instead of from a server-local git repo edited in the Skills tab. Skills then get review, CI and history through normal tickets and PRs, and the server cannot drift from the source of truth. The Skills tab is read-only for the skills repo (benchmarks stay), because a local save would be overwritten by the next fetch. When GitHub cannot be reached, or a new commit lacks a stage skill the /ship flow needs, runs keep the last working version and the app warns, so a GitHub outage or a bad merge never stops tickets. The built-in skills in `skills/` of the installed app version remain the default when no skills repo is set, read-only as well, so the in-app editor goes away and every deploy brings the newest built-in skills.

## Considered Options

- Keep the in-app editor, with each save opening a PR on the skills repo. Rejected: a second way to make PRs next to tickets, for edits that should go through a ticket anyway.
- One skills repo per project. Rejected: the skills drive the /ship flow, which is the same for every project; each extra repo would need its own stage skills kept up to date.
- Pin a tag or commit, or update on a timer. Rejected: every improvement would need a manual step or wait; fetching at each run start costs about a second.
