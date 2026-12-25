CREATE TABLE IF NOT EXISTS projects (
	id INTEGER PRIMARY KEY,
	name TEXT NOT NULL,
	repo TEXT NOT NULL UNIQUE,
	default_branch TEXT NOT NULL DEFAULT 'main',
	agent TEXT NOT NULL DEFAULT 'claude',
	model TEXT NOT NULL DEFAULT '',
	effort TEXT NOT NULL DEFAULT '',
	run_timeout_minutes INTEGER NOT NULL DEFAULT 0,
	manager_checks INTEGER NOT NULL DEFAULT 1,
	manager_check_hours INTEGER NOT NULL DEFAULT 24,
	ci_watch INTEGER NOT NULL DEFAULT 0,
	created_at TIMESTAMP NOT NULL
);

CREATE TABLE IF NOT EXISTS tickets (
	id INTEGER PRIMARY KEY,
	project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
	kind TEXT NOT NULL DEFAULT 'ticket',
	title TEXT NOT NULL,
	idea TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL,
	stage TEXT NOT NULL,
	agent TEXT NOT NULL,
	model TEXT NOT NULL DEFAULT '',
	effort TEXT NOT NULL DEFAULT '',
	prototypes INTEGER NOT NULL DEFAULT 0,
	issue INTEGER NOT NULL DEFAULT 0,
	branch TEXT NOT NULL DEFAULT '',
	pr INTEGER NOT NULL DEFAULT 0,
	verified_sha TEXT NOT NULL DEFAULT '',
	requirement TEXT NOT NULL DEFAULT '',
	decisions TEXT NOT NULL DEFAULT '',
	status_note TEXT NOT NULL DEFAULT '',
	start_at TIMESTAMP,
	wait_until TIMESTAMP,
	fix_rounds INTEGER NOT NULL DEFAULT 0,
	fix_trigger TEXT NOT NULL DEFAULT '',
	spend_usd REAL NOT NULL DEFAULT 0,
	spend_cap_usd REAL NOT NULL DEFAULT 0,
	job_prompt TEXT NOT NULL DEFAULT '',
	prototypes_json TEXT NOT NULL DEFAULT '[]',
	wont_do_at TIMESTAMP,
	wont_do_reason TEXT NOT NULL DEFAULT '',
	wont_do_closed_issue INTEGER NOT NULL DEFAULT 0,
	wont_do_closed_pr INTEGER NOT NULL DEFAULT 0,
	notice_key TEXT NOT NULL DEFAULT '',
	-- What created the ticket: '' (the user) or 'ci_watch'.
	origin TEXT NOT NULL DEFAULT '',
	ci_workflow_id INTEGER NOT NULL DEFAULT 0,
	-- When the ticket entered Ready; NULL outside Ready.
	queued_at TIMESTAMP,
	-- The PR head the current fix started from.
	fix_head_sha TEXT NOT NULL DEFAULT '',
	-- The loop guard: runs of loop_stage in a row with the PR head at loop_head.
	loop_stage TEXT NOT NULL DEFAULT '',
	loop_head TEXT NOT NULL DEFAULT '',
	loop_runs INTEGER NOT NULL DEFAULT 0,
	-- The last planned wait of the current stage (planned_waits.id, 0 for
	-- none), whether the ticket is in it now, and how many continued runs in
	-- a row made no progress.
	planned_wait_id INTEGER NOT NULL DEFAULT 0,
	in_planned_wait INTEGER NOT NULL DEFAULT 0,
	no_progress_runs INTEGER NOT NULL DEFAULT 0,
	-- The schedule that created a job; 0 once that schedule is deleted.
	schedule_id INTEGER NOT NULL DEFAULT 0,
	created_at TIMESTAMP NOT NULL,
	updated_at TIMESTAMP NOT NULL
);
CREATE INDEX IF NOT EXISTS tickets_project ON tickets(project_id, status);

-- A link from one ticket to another: from depends on to, or the two are
-- related (stored once, read from both ends). Deleting the from ticket
-- removes the row; deleting the to ticket of a dependency keeps it as
-- deleted, with a snapshot of its title and issue, so the dependent keeps
-- waiting until the user removes the link.
CREATE TABLE IF NOT EXISTS ticket_links (
	id INTEGER PRIMARY KEY,
	from_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
	to_id INTEGER NOT NULL,
	kind TEXT NOT NULL,
	deleted INTEGER NOT NULL DEFAULT 0,
	to_title TEXT NOT NULL DEFAULT '',
	to_issue INTEGER NOT NULL DEFAULT 0,
	needs_update INTEGER NOT NULL DEFAULT 0,
	created_at TIMESTAMP NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS ticket_links_pair ON ticket_links(from_id, to_id, kind) WHERE deleted = 0;
CREATE INDEX IF NOT EXISTS ticket_links_to ON ticket_links(to_id);

CREATE TABLE IF NOT EXISTS rounds (
	ticket_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
	n INTEGER NOT NULL,
	purpose TEXT NOT NULL,
	stage TEXT NOT NULL,
	tree TEXT NOT NULL,
	answers TEXT NOT NULL DEFAULT '{}',
	-- Artifact ids attached to the round, as a JSON array.
	files TEXT NOT NULL DEFAULT '[]',
	completed_at TIMESTAMP,
	created_at TIMESTAMP NOT NULL,
	PRIMARY KEY (ticket_id, n)
);

CREATE TABLE IF NOT EXISTS runs (
	id INTEGER PRIMARY KEY,
	ticket_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
	stage TEXT NOT NULL,
	agent TEXT NOT NULL,
	model TEXT NOT NULL DEFAULT '',
	effort TEXT NOT NULL DEFAULT '',
	account_id INTEGER NOT NULL DEFAULT 0,
	session_id TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL,
	summary TEXT NOT NULL DEFAULT '',
	error TEXT NOT NULL DEFAULT '',
	cost_usd REAL NOT NULL DEFAULT 0,
	started_at TIMESTAMP,
	finished_at TIMESTAMP,
	created_at TIMESTAMP NOT NULL,
	paused_ms INTEGER NOT NULL DEFAULT 0,
	paused_at TIMESTAMP
);
CREATE INDEX IF NOT EXISTS runs_ticket ON runs(ticket_id);

-- Planned waits (ADR 0021), written when the agent asks for one, so that it
-- survives a restart before its run has ended. continue_at is NULL when the
-- ticket continues straight away.
CREATE TABLE IF NOT EXISTS planned_waits (
	id INTEGER PRIMARY KEY,
	ticket_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
	run_id INTEGER NOT NULL UNIQUE,
	stage TEXT NOT NULL,
	reason TEXT NOT NULL,
	done REAL NOT NULL,
	total REAL,
	unit TEXT NOT NULL DEFAULT '',
	handover TEXT NOT NULL,
	continue_at TIMESTAMP,
	created_at TIMESTAMP NOT NULL
);
CREATE INDEX IF NOT EXISTS planned_waits_ticket ON planned_waits(ticket_id);

CREATE TABLE IF NOT EXISTS run_events (
	id INTEGER PRIMARY KEY,
	run_id INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
	kind TEXT NOT NULL,
	text TEXT NOT NULL,
	data TEXT,
	created_at TIMESTAMP NOT NULL
);
CREATE INDEX IF NOT EXISTS run_events_run ON run_events(run_id, id);

CREATE TABLE IF NOT EXISTS accounts (
	id INTEGER PRIMARY KEY,
	label TEXT NOT NULL,
	token TEXT NOT NULL,
	priority INTEGER NOT NULL DEFAULT 0,
	exhausted_till TIMESTAMP,
	warning INTEGER NOT NULL DEFAULT 0,
	utilization REAL NOT NULL DEFAULT 0,
	created_at TIMESTAMP NOT NULL,
	-- claude | chatgpt. A chatgpt account's token is its Sign in with
	-- ChatGPT credential as JSON (store.ChatGPTCredential).
	kind TEXT NOT NULL DEFAULT 'claude',
	needs_signin INTEGER NOT NULL DEFAULT 0
);

-- GitHub tokens (ADR 0009). token_hash finds a token already stored.
CREATE TABLE IF NOT EXISTS github_tokens (
	id INTEGER PRIMARY KEY,
	label TEXT NOT NULL,
	token TEXT NOT NULL,
	token_hash TEXT NOT NULL UNIQUE,
	owner TEXT NOT NULL DEFAULT '',
	repos TEXT NOT NULL DEFAULT '[]',
	expires_at TIMESTAMP,
	broken INTEGER NOT NULL DEFAULT 0,
	error TEXT NOT NULL DEFAULT '',
	checked_at TIMESTAMP,
	expiry_warned TIMESTAMP,
	created_at TIMESTAMP NOT NULL
);

CREATE TABLE IF NOT EXISTS schedules (
	id INTEGER PRIMARY KEY,
	project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
	name TEXT NOT NULL,
	cron TEXT NOT NULL,
	prompt TEXT NOT NULL,
	agent TEXT NOT NULL,
	model TEXT NOT NULL DEFAULT '',
	effort TEXT NOT NULL DEFAULT '',
	enabled INTEGER NOT NULL DEFAULT 1,
	last_run_at TIMESTAMP,
	next_run_at TIMESTAMP,
	created_at TIMESTAMP NOT NULL
);

CREATE TABLE IF NOT EXISTS artifacts (
	id TEXT PRIMARY KEY,
	ticket_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
	run_id INTEGER NOT NULL DEFAULT 0,
	name TEXT NOT NULL,
	mime TEXT NOT NULL,
	size INTEGER NOT NULL,
	created_at TIMESTAMP NOT NULL
);

CREATE TABLE IF NOT EXISTS proofs (
	id INTEGER PRIMARY KEY,
	ticket_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
	run_id INTEGER NOT NULL,
	verdict TEXT NOT NULL,
	report TEXT NOT NULL,
	files TEXT NOT NULL DEFAULT '[]',
	created_at TIMESTAMP NOT NULL
);

CREATE TABLE IF NOT EXISTS spend (
	day TEXT PRIMARY KEY,
	usd REAL NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS push_subscriptions (
	endpoint TEXT PRIMARY KEY,
	subscription TEXT NOT NULL,
	created_at TIMESTAMP NOT NULL
);

-- Images the user uploaded in the New ticket sheet before the ticket exists.
-- Creating the ticket moves them into artifacts and ticket_images; the rest
-- are deleted after a day. The bytes live in <dataDir>/artifacts/<id>.
CREATE TABLE IF NOT EXISTS uploads (
	id TEXT PRIMARY KEY,
	project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
	name TEXT NOT NULL,
	mime TEXT NOT NULL,
	size INTEGER NOT NULL,
	created_at TIMESTAMP NOT NULL
);

-- A ticket's images, numbered in the order they were added. A removed image
-- keeps its row (removed_at set) so its number is never reused.
CREATE TABLE IF NOT EXISTS ticket_images (
	ticket_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
	n INTEGER NOT NULL,
	artifact_id TEXT NOT NULL,
	removed_at TIMESTAMP,
	created_at TIMESTAMP NOT NULL,
	PRIMARY KEY (ticket_id, n)
);

-- What the user asked to change on a ticket in review, oldest first. images
-- holds the numbers of the ticket images sent with it (a JSON array).
CREATE TABLE IF NOT EXISTS change_requests (
	ticket_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
	n INTEGER NOT NULL,
	note TEXT NOT NULL,
	images TEXT NOT NULL DEFAULT '[]',
	created_at TIMESTAMP NOT NULL,
	PRIMARY KEY (ticket_id, n)
);

-- Problems the Manager's board checks reported, one row per problem key.
-- A key a check no longer reports is deleted, so the problem notifies again
-- if it comes back.
CREATE TABLE IF NOT EXISTS manager_notices (
	project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
	key TEXT NOT NULL,
	title TEXT NOT NULL,
	body TEXT NOT NULL,
	tickets TEXT NOT NULL DEFAULT '[]',
	conversation_id INTEGER NOT NULL DEFAULT 0,
	check_run_id INTEGER NOT NULL DEFAULT 0,
	created_at TIMESTAMP NOT NULL,
	PRIMARY KEY (project_id, key)
);

-- Tickets the Manager drafted in a conversation (ADR 0010). ticket_id is the
-- ticket the user created from it, which also records where that ticket
-- came from; replaced_by is the draft the Manager redid it as. start is no longer
-- used: the user's tap picks Backlog or Ready.
CREATE TABLE IF NOT EXISTS ticket_drafts (
	id INTEGER PRIMARY KEY,
	conversation_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
	title TEXT NOT NULL,
	idea TEXT NOT NULL,
	start INTEGER NOT NULL DEFAULT 0,
	agent TEXT NOT NULL DEFAULT '',
	model TEXT NOT NULL DEFAULT '',
	effort TEXT NOT NULL DEFAULT '',
	prototypes INTEGER NOT NULL DEFAULT 0,
	ticket_id INTEGER NOT NULL DEFAULT 0,
	replaced_by INTEGER NOT NULL DEFAULT 0,
	error TEXT NOT NULL DEFAULT '',
	created_at TIMESTAMP NOT NULL
);
CREATE INDEX IF NOT EXISTS ticket_drafts_conversation ON ticket_drafts(conversation_id, id);
CREATE INDEX IF NOT EXISTS ticket_drafts_ticket ON ticket_drafts(ticket_id);

-- A ticket draft's links (ADR 0014), as the Manager wrote them: kind is how
-- the other end relates to the draft, which is to_ticket (a ticket, with
-- its title and issue when linked, kept once it is deleted) or to_draft
-- (another draft of the conversation, read through replaced_by).
CREATE TABLE IF NOT EXISTS ticket_draft_links (
	id INTEGER PRIMARY KEY,
	draft_id INTEGER NOT NULL REFERENCES ticket_drafts(id) ON DELETE CASCADE,
	kind TEXT NOT NULL,
	to_ticket INTEGER NOT NULL DEFAULT 0,
	to_draft INTEGER NOT NULL DEFAULT 0,
	to_title TEXT NOT NULL DEFAULT '',
	to_issue INTEGER NOT NULL DEFAULT 0,
	to_deleted INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS ticket_draft_links_draft ON ticket_draft_links(draft_id);
CREATE INDEX IF NOT EXISTS ticket_draft_links_ticket ON ticket_draft_links(to_ticket);

-- MCP servers added in Settings (ADR 0017). config holds what Settings
-- shows; secrets and oauth hold MCP secrets, which no API returns. version
-- goes up on every edit, not on a token refresh.
CREATE TABLE IF NOT EXISTS mcp_servers (
	name TEXT PRIMARY KEY,
	kind TEXT NOT NULL,
	config TEXT NOT NULL,
	secrets TEXT NOT NULL DEFAULT '{}',
	oauth TEXT NOT NULL DEFAULT '',
	sign_in_error TEXT NOT NULL DEFAULT '',
	version INTEGER NOT NULL DEFAULT 1,
	created_at TIMESTAMP NOT NULL,
	updated_at TIMESTAMP NOT NULL
);

-- CI watch's record of one GitHub Actions workflow of a project. watch is
-- the user's switch for it: NULL follows the default (on for a workflow
-- with scheduled runs), 0 is off, 1 is on. run_id is the newest failed run
-- that made a CI-failure ticket, and ticket_id that ticket: no new ticket
-- while it is open, and after it only for a newer failed run.
CREATE TABLE IF NOT EXISTS ci_workflows (
	project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
	workflow_id INTEGER NOT NULL,
	watch INTEGER,
	run_id INTEGER NOT NULL DEFAULT 0,
	ticket_id INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (project_id, workflow_id)
);
