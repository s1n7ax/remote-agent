# The Manager gets the added MCP servers, including tools that change things

A project's Manager gets every added MCP server, the same as ticket and job runs, at the user's request. The Manager still has no tool that changes the board or GitHub (ADR 0010), but a third-party server's tools can change things outside the app, such as creating a Linear issue or writing to a database, and the app cannot tell which of those tools only read. The user accepted that cost so that the Manager can answer questions with those servers, for example by looking up an error in Sentry. The Manager is told to use a tool that changes something only when the user asks for that change.

## Considered Options

- Giving added servers to ticket and job runs only. Rejected by the user: it would keep the Manager strictly read-only, but the Manager could not look anything up through those servers.
- Letting the user mark each server as safe for the Manager. Rejected: it adds a choice for every server, and the user wanted one list for everything.
