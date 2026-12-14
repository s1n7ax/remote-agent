# Question stages run in a lane above the parallel-run limit

The user is the bottleneck: when every slot is taken by builds, fixes and verifies (up to two hours each), a newly started ticket used to sit in Ready and reach Needs input only after the user had stopped checking. So explore and design runs may use a question lane on top of the parallel-run limit (one run by default, 0 turns it off), taken only when every slot is busy, and they also go ahead of other stages when a slot frees. The parallel-run limit is therefore not the most runs that can work at once: that is the limit plus the lane size.

## Considered Options

- Reserve one of the existing slots for question stages. Rejected by the user: builds lose a slot even when no ticket needs questions.
- Only let question stages jump the queue. Rejected: the ticket still waits for some run to finish, which can take two hours.
- Pause a running build to make room. Rejected: a running run is never interrupted.
