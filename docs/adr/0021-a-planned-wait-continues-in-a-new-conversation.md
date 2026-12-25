# A planned wait continues in a new conversation

An agent may spread a task over many days by asking the app for a planned wait. The run after it starts a new conversation and gets only the agent's handover note and the files in the ticket clone, although the app can resume a Claude conversation and does so after a usage limit. Resuming would load every earlier day again, so each day would cost more than the one before. The price is that whatever the agent leaves out of the note and the files is lost.

## Considered Options

- Resume the earlier conversation, as after a usage limit. Rejected: the cost of a day would grow with the number of days.
- One ticket per day. Rejected by the user: the work is one task, with one review and one merge.
- Let the app judge progress by changed files. Rejected by the user: any small edit would count, so a stuck ticket could go unnoticed. The app trusts the "done" number the agent reports, and fails the ticket after 3 continued runs in a row in which it did not go up.
