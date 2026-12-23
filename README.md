# Sprintmind

A lightweight, self-hosted, mobile-first board for coding agents. You file an idea as a ticket. Agents (Claude Code on your Pro/Max subscriptions, or Pi on your ChatGPT plan or through OpenRouter) work it through the `/ship` flow:

https://github.com/user-attachments/assets/fb9f5ded-ba3d-4c05-843d-5589b313c9e3

1. Explore the idea.
2. Ask you every question at once, as a branching tree on the ticket.
3. Design, build and test.
4. Open a pull request.
5. Wait for CI, fix it if it's red, and attach proof with screenshots.

You answer from your phone, watch runs live, and merge when you are satisfied. **Agents can never merge.**

## Features

- **Projects and kanban:** add a GitHub repository as a project, or start one from nothing with New project, which creates the repository for you. Tickets not started yet wait on the project's Backlog tab; the rest are on its board (needs input → ready → working → waiting → in review → done). A ticket's PR tab shows its pull request and CI, with a merge button. When you rename a repository on GitHub, its project takes the new name by itself.
- **Async `/ship`:**
  - Answers to a question round save as you go; the round finishes, and the ticket advances, when you tap Submit.
  - Up to 5 agents run in parallel by default; change it in Settings.
  - Cron schedules create jobs.
  - CI watch (per project, off by default) opens a CI-failure ticket, marked CI, when a scheduled GitHub Actions workflow fails on the default branch; an agent works it to review without asking the usual questions.
  - Prototype picking comes with live previews.
- **Claude accounts:**
  - Add several subscription accounts.
  - On a usage limit, the run moves to the next account, or waits for the reset.
  - Runs use only the official `claude` CLI ([ADR 0001](docs/adr/0001-drive-the-official-claude-cli.md)).
- **Pi on your ChatGPT plan or OpenRouter:**
  - Pick the model and effort with one tap; every Pi model names its platform, the ChatGPT plan or OpenRouter.
  - ChatGPT accounts are added from your phone in Settings and rotate like Claude accounts; at their usage limit the ticket waits for the reset ([ADR 0017](docs/adr/0017-pi-uses-the-chatgpt-plan-not-the-codex-cli.md)).
  - Per-ticket and daily spend caps for OpenRouter.
- **Live runs:** stream the log, send a message, pause, resume, stop.
- **Skills:**
  - Taken from one GitHub repo you set in Settings (the Agent config repo), at the latest commit of its default branch, checked at every run start ([ADR 0012](docs/adr/0012-skills-come-from-one-github-repo.md)).
  - It has the usual agent config layout ([ADR 0013](docs/adr/0013-agent-config-repo-uses-the-usual-layout.md)): `AGENTS.md` (personal instructions), `skills/<name>/`, `agents/` (subagents) and `commands/`; every Claude Code and pi run gets all four.
  - The repo needs only what you want to change: the built-in skills and subagents fill in whatever it doesn't have, so a repo holding only `AGENTS.md` works; a repo skill replaces the built-in one of its name as a whole folder ([ADR 0016](docs/adr/0016-built-in-skills-fill-in-the-agent-config-repo.md)).
  - Change them through tickets and PRs on that repo; the Skills tab of Settings shows the version runs use, read-only, with each skill and subagent marked as from your repo or built-in.
  - Without an Agent config repo, runs use the built-in [`skills/`](skills/) and [`agents/`](agents/).
  - Import third-party skills (e.g. Anthropic's `frontend-design`) by pasting a git URL on the Skills tab of Settings; every run gets them next to your own skills, each held at one commit until you press Update, with a link to GitHub's compare view when upstream moves on ([ADR 0014](docs/adr/0014-imported-skills-are-pinned-and-kept-in-the-app.md)).
  - Run with/without benchmarks via `claude plugin eval`.
- **MCP servers:**
  - Configured in the NixOS module, including Playwright.
  - Add, change and remove more in Settings, with no redeploy: a local command (like `npx some-mcp` or `uvx …`), a remote URL with an API key or any header, or a remote server with a browser sign-in (OAuth) the app keeps fresh. Every run and every project's Manager gets them; their keys and sign-ins stay in the app, which passes the calls through ([ADR 0017](docs/adr/0017-added-mcp-servers-run-outside-the-agent-sandbox.md), [ADR 0018](docs/adr/0018-the-manager-gets-the-added-mcp-servers.md)).
  - The app's own MCP server holds the GitHub tokens, so agents never do ([ADR 0002](docs/adr/0002-agents-hold-no-github-credential.md)).
- **Isolation:** one bubblewrap sandbox per run ([ADR 0003](docs/adr/0003-bubblewrap-per-run.md)).
- **Push notifications:** choose which events notify you.
- **Tailscale only:** never exposed publicly ([ADR 0006](docs/adr/0006-tailscale-only.md)).

## Deploy

NixOS on a 2 GB DigitalOcean droplet, from a prebuilt image, with idle-safe auto-deploy and rollback. See [docs/deploy.md](docs/deploy.md).

## Develop

```sh
nix develop
go test ./...
(cd web && npm ci && npm run build)
go run ./cmd/sprintmind serve --config dev.json
```

Read these too:

- [docs/architecture.md](docs/architecture.md): how the pieces fit.
- [GLOSSARY.md](GLOSSARY.md): the project's terms.
- [docs/adr/](docs/adr/): the decisions behind the design.

## License

GPL-3.0-or-later. See [LICENSE](LICENSE).
