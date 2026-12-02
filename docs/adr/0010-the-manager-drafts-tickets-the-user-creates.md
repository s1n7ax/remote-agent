# The Manager drafts tickets; only the user's tap creates them

Supersedes ADR 0009. The Manager may now turn a request into a ticket draft (title and idea) in the conversation, but the draft changes nothing on the board or GitHub: the ticket and its issue are created only when the user taps Create. The Manager still reads logs other agents wrote and stays the agent most exposed to prompt injection, so drafting is the only new power, it is offered only in conversations (board checks stay report-only), only when the user asked for a ticket, and a hijacked Manager can at worst show a draft the user declines. Every other action (start, move, answer, comment, push, merge) stays out of its reach.

## Considered Options

- Create the ticket right away and reply with a link. Rejected: a misread request or injected text would create a real ticket and a public GitHub issue before the user sees it.
- Editable drafts. Rejected by the user: a wrong draft is redone by asking the Manager, keeping the screen simple.
