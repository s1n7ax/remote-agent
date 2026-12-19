package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/s1n7ax/remote-agent/internal/domain"
)

// CIWorkflow is CI watch's record of one workflow of a project.
type CIWorkflow struct {
	WorkflowID int64
	// Watch is the user's switch for the workflow; nil follows the default.
	Watch *bool
	// RunID is the newest failed run that made a CI-failure ticket, and
	// TicketID that ticket; both 0 before the first.
	RunID    int64
	TicketID int64
}

// CIWorkflows returns a project's CI watch records by workflow id.
func (s *Store) CIWorkflows(ctx context.Context, projectID int64) (map[int64]CIWorkflow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT workflow_id, watch, run_id, ticket_id FROM ci_workflows WHERE project_id = ?`, projectID)
	if err != nil {
		return nil, fmt.Errorf("list CI workflows: %w", err)
	}
	defer rows.Close()
	out := map[int64]CIWorkflow{}
	for rows.Next() {
		var w CIWorkflow
		var watch sql.NullBool
		if err := rows.Scan(&w.WorkflowID, &watch, &w.RunID, &w.TicketID); err != nil {
			return nil, fmt.Errorf("scan CI workflow: %w", err)
		}
		if watch.Valid {
			w.Watch = &watch.Bool
		}
		out[w.WorkflowID] = w
	}
	return out, rows.Err()
}

// SetCIWorkflowWatch stores the user's switch for one workflow of a project.
func (s *Store) SetCIWorkflowWatch(ctx context.Context, projectID, workflowID int64, watch bool) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO ci_workflows(project_id, workflow_id, watch) VALUES(?, ?, ?)
		ON CONFLICT(project_id, workflow_id) DO UPDATE SET watch = excluded.watch`, projectID, workflowID, watch)
	if err != nil {
		return fmt.Errorf("set CI workflow switch: %w", err)
	}
	return nil
}

// CreateCITicket inserts a CI-failure ticket for the failed run runID of
// its workflow and records it as the workflow's ticket, in one transaction:
// a run is never ticketed twice, and a ticket never goes unrecorded.
func (s *Store) CreateCITicket(ctx context.Context, t domain.Ticket, runID int64) (domain.Ticket, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return t, fmt.Errorf("create CI-failure ticket: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	t, err = insertTicket(ctx, tx, t)
	if err != nil {
		return t, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO ci_workflows(project_id, workflow_id, run_id, ticket_id) VALUES(?, ?, ?, ?)
		ON CONFLICT(project_id, workflow_id) DO UPDATE SET run_id = excluded.run_id, ticket_id = excluded.ticket_id`,
		t.ProjectID, t.CIWorkflowID, runID, t.ID); err != nil {
		return t, fmt.Errorf("record CI-failure ticket: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return t, fmt.Errorf("create CI-failure ticket: %w", err)
	}
	return t, nil
}
