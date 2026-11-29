---
status: superseded by ADR-0010
---

# The Manager only reads; it has no tool that changes anything

A project's Manager can see every ticket, log, PR and proof of the project and run commands in its own sandbox, but its MCP token offers only read tools: it cannot create, move, start, stop or answer tickets, comment, push, open or update PRs, and (like every agent, ADR 0002) never merge. The Manager reads run logs that agents wrote, so it is the agent most exposed to prompt injection across tickets; keeping it read-only means a misread request or a poisoned log can cost an answer, never a change on the board or GitHub. Rejected: letting it act on explicit request ("start ticket 7", "comment on the PR"), which would be convenient but needs per-action confirmation and widens what a hijacked Manager could do.
