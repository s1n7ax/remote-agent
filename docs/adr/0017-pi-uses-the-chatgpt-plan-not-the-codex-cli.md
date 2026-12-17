# Pi uses the ChatGPT plan through Sign in with ChatGPT, not the Codex CLI

To let runs use a ChatGPT plan, Pi gets the ChatGPT plan as a second platform through *Sign in with ChatGPT* on its `openai` provider, OpenAI's program for apps that use a ChatGPT plan, and the Codex CLI is not added as a third agent. Pi already has everything the board needs (RPC mode, live controls, skills, images), so this is the smaller change, and one agent can then reach the same model on either platform, the one the user picks with the model.

## Considered Options

- **The Codex CLI as a third agent.** It has OpenAI's own one-time-code sign-in, but it is a whole new agent to drive, and Pi would still reach OpenAI models only through OpenRouter.
- **Pi's legacy `openai-codex` provider.** It also has a one-time code, but it signs in as the Codex CLI's own OAuth client, and Pi marks it as superseded by Sign in with ChatGPT.

## Consequences

Adding a ChatGPT account means pasting back the `http://127.0.0.1:1455` address the browser lands on, because Sign in with ChatGPT has no one-time code. A ChatGPT plan's usage limit has no paid fallback: tickets wait for the reset.
