package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/s1n7ax/sprintmind/internal/domain"
)

const ticketCols = `id, project_id, kind, title, idea, status, stage, agent, model, effort, prototypes,
	issue, branch, pr, verified_sha, requirement, decisions, status_note, start_at, wait_until, fix_rounds,
	fix_trigger, spend_usd, spend_cap_usd, job_prompt, wont_do_at, wont_do_reason, wont_do_closed_issue,
	wont_do_closed_pr, notice_key, origin, ci_workflow_id, queued_at, fix_head_sha, loop_stage, loop_head, loop_runs,
	planned_wait_id, in_planned_wait, no_progress_runs, schedule_id, created_at, updated_at`

// scanTicket reads ticketCols. Of the ticket's planned wait it has only the
// id; attachPlannedWaits reads the rest.
func scanTicket(r interface{ Scan(...any) error }) (domain.Ticket, error) {
	var t domain.Ticket
	var plannedWait int64
	var startAt, waitUntil, wontDoAt, queuedAt sql.NullTime
	err := r.Scan(&t.ID, &t.ProjectID, &t.Kind, &t.Title, &t.Idea, &t.Status, &t.Stage, &t.Agent,
		&t.Model, &t.Effort, &t.Prototypes, &t.Issue, &t.Branch, &t.PR, &t.VerifiedSHA, &t.Requirement, &t.Decisions,
		&t.StatusNote, &startAt, &waitUntil, &t.FixRounds, &t.FixTrigger, &t.SpendUSD, &t.SpendCapUSD, &t.JobPrompt,
		&wontDoAt, &t.WontDoReason, &t.WontDoClosedIssue, &t.WontDoClosedPR, &t.NoticeKey, &t.Origin, &t.CIWorkflowID, &queuedAt,
		&t.FixHeadSHA, &t.LoopStage, &t.LoopHead, &t.LoopRuns, &plannedWait, &t.InPlannedWait, &t.NoProgressRuns,
		&t.ScheduleID, &t.CreatedAt, &t.UpdatedAt)
	if plannedWait != 0 {
		t.PlannedWait = &domain.PlannedWait{ID: plannedWait}
	}
	t.StartAt = timePtr(startAt)
	t.WontDoAt = timePtr(wontDoAt)
	t.WaitUntil = timePtr(waitUntil)
	t.QueuedAt = timePtr(queuedAt)
	return t, err
}

// CreateTicket inserts t and returns it with its id.
func (s *Store) CreateTicket(ctx context.Context, t domain.Ticket) (domain.Ticket, error) {
	return insertTicket(ctx, s.db, t)
}

func insertTicket(ctx context.Context, db execer, t domain.Ticket) (domain.Ticket, error) {
	t.CreatedAt = now()
	t.UpdatedAt = t.CreatedAt
	t.QueuedAt = nil
	if t.Status == domain.StatusReady {
		t.QueuedAt = &t.CreatedAt
	}
	res, err := db.ExecContext(ctx, `INSERT INTO tickets(project_id, kind, title, idea, status, stage,
		agent, model, effort, prototypes, issue, branch, pr, verified_sha, requirement, decisions, status_note, start_at,
		wait_until, fix_rounds, fix_trigger, spend_usd, spend_cap_usd, job_prompt, notice_key, origin, ci_workflow_id,
		queued_at, fix_head_sha, loop_stage, loop_head, loop_runs, schedule_id, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		t.ProjectID, t.Kind, t.Title, t.Idea, t.Status, t.Stage, t.Agent, t.Model, t.Effort, t.Prototypes,
		t.Issue, t.Branch, t.PR, t.VerifiedSHA, t.Requirement, t.Decisions, t.StatusNote, nullTime(t.StartAt),
		nullTime(t.WaitUntil), t.FixRounds, t.FixTrigger, t.SpendUSD, t.SpendCapUSD, t.JobPrompt, t.NoticeKey,
		t.Origin, t.CIWorkflowID, nullTime(t.QueuedAt), t.FixHeadSHA, t.LoopStage, t.LoopHead, t.LoopRuns,
		t.ScheduleID, t.CreatedAt, t.UpdatedAt)
	if err != nil {
		return t, fmt.Errorf("create ticket: %w", err)
	}
	t.ID, _ = res.LastInsertId()
	return t, nil
}

// Ticket returns one ticket.
func (s *Store) Ticket(ctx context.Context, id int64) (domain.Ticket, error) {
	t, err := scanTicket(s.db.QueryRowContext(ctx, `SELECT `+ticketCols+` FROM tickets WHERE id = ?`, id))
	if err != nil {
		return t, notFound(err, "ticket")
	}
	one := []domain.Ticket{t}
	err = s.attachPlannedWaits(ctx, one)
	return one[0], err
}

func (s *Store) tickets(ctx context.Context, where string, args ...any) ([]domain.Ticket, error) {
	return s.queryTickets(ctx, `SELECT `+ticketCols+` FROM tickets WHERE `+where, args...)
}

// queryTickets runs a query that selects ticketCols.
func (s *Store) queryTickets(ctx context.Context, query string, args ...any) ([]domain.Ticket, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list tickets: %w", err)
	}
	defer rows.Close()
	out := []domain.Ticket{}
	for rows.Next() {
		t, err := scanTicket(rows)
		if err != nil {
			return nil, fmt.Errorf("scan ticket: %w", err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// The next query needs the database's one connection.
	rows.Close()
	return out, s.attachPlannedWaits(ctx, out)
}

// onBoard leaves out Manager conversations, which are tickets only in the
// database: no query that feeds the board, the scheduler or GitHub sees them.
const onBoard = `kind != '` + string(domain.KindManager) + `'`

// ProjectTickets lists a project's tickets and jobs (not its Manager
// conversations), most recently updated first.
func (s *Store) ProjectTickets(ctx context.Context, projectID int64) ([]domain.Ticket, error) {
	return s.tickets(ctx, onBoard+` AND project_id = ? ORDER BY updated_at DESC`, projectID)
}

// BoardTickets lists what a project's board shows, most recently updated
// first: every ticket and job outside Done, and in Done only the newest
// doneLimit tickets and, counted on their own, the newest doneLimit jobs.
// older reports whether Done holds more tickets or jobs than that.
func (s *Store) BoardTickets(ctx context.Context, projectID int64, doneLimit int) (ts []domain.Ticket, older bool, err error) {
	// One statement, so a ticket that reaches Done meanwhile is not read twice.
	// Each kind's Done fetches one more row than it shows, to tell whether
	// older ones were left out.
	done := `SELECT * FROM (SELECT ` + ticketCols + ` FROM tickets
		WHERE kind = ? AND project_id = ? AND status = ? ORDER BY updated_at DESC, id DESC LIMIT ?)`
	all, err := s.queryTickets(ctx, `SELECT `+ticketCols+` FROM tickets WHERE `+onBoard+` AND project_id = ? AND status != ?
		UNION ALL `+done+` UNION ALL `+done+` ORDER BY updated_at DESC, id DESC`,
		projectID, domain.StatusDone,
		domain.KindTicket, projectID, domain.StatusDone, doneLimit+1,
		domain.KindJob, projectID, domain.StatusDone, doneLimit+1)
	if err != nil {
		return nil, false, err
	}
	ts = all[:0]
	shown := map[domain.Kind]int{}
	for _, t := range all {
		if t.Status == domain.StatusDone {
			if shown[t.Kind] == doneLimit {
				older = true
				continue
			}
			shown[t.Kind]++
		}
		ts = append(ts, t)
	}
	return ts, older, nil
}

// Conversations lists a project's Manager conversations of a stage
// (manager, or check for the board-check conversation), most recently
// updated first.
func (s *Store) Conversations(ctx context.Context, projectID int64, stage domain.Stage) ([]domain.Ticket, error) {
	return s.tickets(ctx, `kind = ? AND project_id = ? AND stage = ? ORDER BY updated_at DESC`,
		domain.KindManager, projectID, stage)
}

// LastMessages returns when the last message of each of a project's Manager
// conversations of a stage was sent, by conversation id: the newest message
// the user sent or reply the Manager wrote (a Notice is logged as a reply).
// A conversation with no message yet has no entry.
func (s *Store) LastMessages(ctx context.Context, projectID int64, stage domain.Stage) (map[int64]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT t.id, e.created_at FROM tickets t JOIN run_events e ON e.id = (
		SELECT e2.id FROM run_events e2 JOIN runs r ON r.id = e2.run_id
		WHERE r.ticket_id = t.id AND e2.kind IN (?, ?) ORDER BY e2.id DESC LIMIT 1)
		WHERE t.kind = ? AND t.project_id = ? AND t.stage = ?`,
		domain.EventUser, domain.EventText, domain.KindManager, projectID, stage)
	if err != nil {
		return nil, fmt.Errorf("list last messages: %w", err)
	}
	defer rows.Close()
	out := map[int64]time.Time{}
	for rows.Next() {
		var id int64
		var at time.Time
		if err := rows.Scan(&id, &at); err != nil {
			return nil, fmt.Errorf("scan last message: %w", err)
		}
		out[id] = at
	}
	return out, rows.Err()
}

// TicketsByStatus lists tickets and jobs (not Manager conversations) in any
// of the given statuses, oldest update first.
func (s *Store) TicketsByStatus(ctx context.Context, statuses ...domain.Status) ([]domain.Ticket, error) {
	if len(statuses) == 0 {
		return nil, nil
	}
	where := onBoard + ` AND status IN (?`
	args := []any{statuses[0]}
	for _, st := range statuses[1:] {
		where += `,?`
		args = append(args, st)
	}
	return s.tickets(ctx, where+`) ORDER BY updated_at`, args...)
}

// QueuedTickets lists the tickets and jobs in Ready, of every project, in
// the order they were queued: the longest waiting first.
func (s *Store) QueuedTickets(ctx context.Context) ([]domain.Ticket, error) {
	return s.tickets(ctx, onBoard+` AND status = ? ORDER BY queued_at, id`, domain.StatusReady)
}

// UpdateTicket writes every mutable field of t. The row's queued time is
// the store's: it is set when the row enters Ready, kept while it stays
// there and cleared when it leaves, and t gets the stored value.
func (s *Store) UpdateTicket(ctx context.Context, t *domain.Ticket) error {
	return updateTicket(ctx, s.db, t)
}

// querier runs a statement that returns rows, on the database or a
// transaction.
type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func updateTicket(ctx context.Context, db querier, t *domain.Ticket) error {
	t.UpdatedAt = now()
	var plannedWait int64
	if t.PlannedWait != nil {
		plannedWait = t.PlannedWait.ID
	}
	// The CASE reads the row as it was before this update.
	var queuedAt sql.NullTime
	err := db.QueryRowContext(ctx, `UPDATE tickets SET title=?, idea=?, status=?, stage=?, agent=?, model=?,
		effort=?, prototypes=?, issue=?, branch=?, pr=?, verified_sha=?, requirement=?, decisions=?, status_note=?, start_at=?,
		wait_until=?, fix_rounds=?, fix_trigger=?, spend_usd=?, spend_cap_usd=?, job_prompt=?, wont_do_at=?,
		wont_do_reason=?, wont_do_closed_issue=?, wont_do_closed_pr=?, fix_head_sha=?, loop_stage=?, loop_head=?,
		loop_runs=?, planned_wait_id=?, in_planned_wait=?, no_progress_runs=?, queued_at = CASE WHEN ? != ? THEN NULL WHEN status = ? AND queued_at IS NOT NULL THEN queued_at ELSE ? END,
		updated_at=? WHERE id=? RETURNING queued_at`,
		t.Title, t.Idea, t.Status, t.Stage, t.Agent, t.Model, t.Effort, t.Prototypes, t.Issue, t.Branch,
		t.PR, t.VerifiedSHA, t.Requirement, t.Decisions, t.StatusNote, nullTime(t.StartAt), nullTime(t.WaitUntil),
		t.FixRounds, t.FixTrigger, t.SpendUSD, t.SpendCapUSD, t.JobPrompt, nullTime(t.WontDoAt), t.WontDoReason,
		t.WontDoClosedIssue, t.WontDoClosedPR, t.FixHeadSHA, t.LoopStage, t.LoopHead, t.LoopRuns,
		plannedWait, t.InPlannedWait, t.NoProgressRuns, t.Status, domain.StatusReady, domain.StatusReady, t.UpdatedAt,
		t.UpdatedAt, t.ID).Scan(&queuedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // deleted meanwhile: like any UPDATE, nothing to write
	}
	if err != nil {
		return fmt.Errorf("update ticket: %w", err)
	}
	t.QueuedAt = timePtr(queuedAt)
	return nil
}

// DeleteTicket removes a ticket and its own links. A dependency of another
// ticket on it stays, marked deleted with the ticket's title and issue, so
// that ticket keeps waiting; a related link to it goes. A draft it was
// created from forgets it (SQLite may give its id to the next ticket) and
// says so, and a draft's link to it is marked deleted.
func (s *Store) DeleteTicket(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("delete ticket: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	steps := []struct {
		q    string
		args []any
	}{
		{`UPDATE ticket_drafts SET ticket_id = 0, error = ? WHERE ticket_id = ?`, []any{DraftTicketDeleted, id}},
		{`UPDATE ticket_draft_links SET to_deleted = 1 WHERE to_ticket = ? AND to_deleted = 0`, []any{id}},
		{`UPDATE ticket_links SET deleted = 1,
			to_title = (SELECT title FROM tickets WHERE id = ?), to_issue = (SELECT issue FROM tickets WHERE id = ?)
			WHERE to_id = ? AND deleted = 0 AND kind = ?`, []any{id, id, id, domain.LinkDependsOn}},
		{`DELETE FROM ticket_links WHERE to_id = ? AND deleted = 0 AND kind = ?`, []any{id, domain.LinkRelated}},
		{`DELETE FROM tickets WHERE id = ?`, []any{id}},
	}
	for _, st := range steps {
		if _, err := tx.ExecContext(ctx, st.q, st.args...); err != nil {
			return fmt.Errorf("delete ticket: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("delete ticket: %w", err)
	}
	return nil
}

// Prototypes returns the prototypes a ticket's design stage submitted.
func (s *Store) Prototypes(ctx context.Context, ticketID int64) ([]domain.Prototype, error) {
	var raw string
	if err := s.db.QueryRowContext(ctx, `SELECT prototypes_json FROM tickets WHERE id = ?`, ticketID).Scan(&raw); err != nil {
		return nil, notFound(err, "ticket")
	}
	out := []domain.Prototype{}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, fmt.Errorf("decode prototypes: %w", err)
	}
	return out, nil
}

// SetPrototypes stores a ticket's prototypes.
func (s *Store) SetPrototypes(ctx context.Context, ticketID int64, ps []domain.Prototype) error {
	raw, err := json.Marshal(ps)
	if err != nil {
		return fmt.Errorf("encode prototypes: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE tickets SET prototypes_json = ? WHERE id = ?`, string(raw), ticketID); err != nil {
		return fmt.Errorf("store prototypes: %w", err)
	}
	return nil
}
