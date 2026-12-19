# Added MCP servers run outside the run's sandbox, behind the app

An MCP secret must never reach an agent, the same rule as for GitHub tokens (ADR 0002). So the app passes every call to an added MCP server through its own MCP endpoint, and the run's MCP config holds only that endpoint and the run's own bearer token. For a remote server, the app forwards each call and adds the key, header or sign-in token on the way out. For a local command, the app starts the program for that run in a sandbox of its own, separate from the run's: the server has network access, its own cache and the secret in its environment, but it cannot see the ticket clone. The run's sandbox has its own PID namespace (`--unshare-all`), so the agent cannot read the server's process or environment either.

The cost is that a local server cannot see the ticket's files. A filesystem, git or code-index server added in Settings works on nothing, and each run starts one more sandboxed process per local server. The MCP servers set in the server config keep running inside the run's sandbox as before, because the person who deploys the app owns those servers and their secrets.

## Considered Options

- Writing the servers into the run's own MCP config, as the server-config servers are. Rejected: the agent can read that file, the environment of the processes it starts, and every header it sends.
- Running local servers inside the run's sandbox only when they hold no secret. Rejected: whether a server works on the ticket's files would then depend on whether it needs a key, and an agent could still change what the server runs by planting files in its working directory.
- One shared process per local server for all runs. Rejected: a stdio server serves one client, and a shared process would carry one ticket's state into another project's run.
