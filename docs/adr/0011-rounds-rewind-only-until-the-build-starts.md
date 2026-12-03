# Rounds can be rewound only until the build starts

The user may change the answers of any submitted round, but only until the ticket's first build run starts. A rewind throws away every later round and everything the stages after that round made from the old answers (requirement, decisions, prototypes, the goal branch's unpushed commits), and the stage starts over. Before the build nothing is pushed and no PR or CI exists, so a rewind is cheap and local; after it, a rewind would mean discarding pushed code, a PR and its CI history, so changes then go through the PR review or a new ticket instead.

## Considered Options

- Only the latest round. Rejected by the user: a mistake in round 1 is often noticed only while answering round 2.
- Any round until the PR is merged. Rejected by the user: redoing code and a PR from scratch is the costliest rewind.
- Keep a history of earlier answers. Rejected: old answers are overwritten; the redone stage must never build on them.
