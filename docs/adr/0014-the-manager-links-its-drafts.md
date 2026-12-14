# The Manager links its ticket drafts, of any kind, on its own judgment

Extends ADR 0010. A ticket draft carries links (depends on, blocks, related) to tickets of the project or to other drafts of the same conversation, and the Manager adds them whenever it judges they belong, not only when the user asks: the user wants drafts that already fit the board, and sees every link on the card before tapping. The links are still created only by the user's tap, with the ticket. A link from a draft to a draft that is not yet a ticket is created when the second of the two is created; a draft that depends on an uncreated draft cannot be created until that draft is, so one tap never creates two tickets and a dependent never starts first.

## Considered Options

- Only dependencies, only when the user asks for them. Rejected by the user: the Manager should link tickets as necessary, with every kind of link.
- Tapping a dependent draft also creates the draft it depends on. Rejected by the user: every ticket comes from its own tap.

## Consequences

- A draft that blocks an existing ticket holds that ticket back once created, as a link added by hand would; a hijacked Manager can at worst show such a link, which the user sees and declines.
