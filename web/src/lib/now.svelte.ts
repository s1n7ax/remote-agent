/** The current time, refreshed every 15 seconds: what live counts such as a queued ticket's time waited read. */
class Now {
  ms = $state(Date.now());
}

export const now = new Now();

setInterval(() => (now.ms = Date.now()), 15_000);
