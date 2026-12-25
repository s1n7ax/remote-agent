package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/s1n7ax/sprintmind/internal/domain"
)

const plannedWaitCols = `id, ticket_id, run_id, stage, reason, done, total, unit, handover, continue_at, created_at`

func scanPlannedWait(r interface{ Scan(...any) error }) (domain.PlannedWait, error) {
	var w domain.PlannedWait
	var at sql.NullTime
	err := r.Scan(&w.ID, &w.TicketID, &w.RunID, &w.Stage, &w.Reason, &w.Done, &w.Total, &w.Unit, &w.Handover, &at, &w.CreatedAt)
	w.ContinueAt = timePtr(at)
	return w, err
}

// AddPlannedWait stores the planned wait a run asked for and returns it with
// its id. The ticket is not changed.
func (s *Store) AddPlannedWait(ctx context.Context, w domain.PlannedWait) (domain.PlannedWait, error) {
	w.CreatedAt = now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO planned_waits(ticket_id, run_id, stage, reason, done, total, unit,
		handover, continue_at, created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
		w.TicketID, w.RunID, w.Stage, w.Reason, w.Done, w.Total, w.Unit, w.Handover, nullTime(w.ContinueAt), w.CreatedAt)
	if err != nil {
		return w, fmt.Errorf("add planned wait: %w", err)
	}
	w.ID, _ = res.LastInsertId()
	return w, nil
}

// PlannedWaitOf returns the planned wait run runID asked for; nil when it
// asked for none.
func (s *Store) PlannedWaitOf(ctx context.Context, runID int64) (*domain.PlannedWait, error) {
	w, err := scanPlannedWait(s.db.QueryRowContext(ctx, `SELECT `+plannedWaitCols+` FROM planned_waits WHERE run_id = ?`, runID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read planned wait: %w", err)
	}
	return &w, nil
}

// attachPlannedWaits fills in the planned wait of every ticket that has one.
func (s *Store) attachPlannedWaits(ctx context.Context, ts []domain.Ticket) error {
	at := map[int64]int{}
	var ids []any
	for i, t := range ts {
		if t.PlannedWait != nil {
			at[t.PlannedWait.ID] = i
			ids = append(ids, t.PlannedWait.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+plannedWaitCols+` FROM planned_waits WHERE id IN (?`+
		strings.Repeat(`,?`, len(ids)-1)+`)`, ids...)
	if err != nil {
		return fmt.Errorf("list planned waits: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		w, err := scanPlannedWait(rows)
		if err != nil {
			return fmt.Errorf("scan planned wait: %w", err)
		}
		ts[at[w.ID]].PlannedWait = &w
	}
	return rows.Err()
}

// ScheduleHolds returns, by schedule id, the job that holds each schedule: a
// job it created that used a planned wait and is not finished. A job in the
// Backlog was stopped and holds nothing.
func (s *Store) ScheduleHolds(ctx context.Context) (map[int64]domain.ScheduleHold, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT schedule_id, id, title FROM tickets
		WHERE schedule_id != 0 AND status NOT IN (?,?,?)
		AND EXISTS (SELECT 1 FROM planned_waits w WHERE w.ticket_id = tickets.id) ORDER BY id`,
		domain.StatusDone, domain.StatusFailed, domain.StatusBacklog)
	if err != nil {
		return nil, fmt.Errorf("list held schedules: %w", err)
	}
	defer rows.Close()
	out := map[int64]domain.ScheduleHold{}
	for rows.Next() {
		var id int64
		var h domain.ScheduleHold
		if err := rows.Scan(&id, &h.TicketID, &h.Title); err != nil {
			return nil, fmt.Errorf("scan held schedule: %w", err)
		}
		out[id] = h
	}
	return out, rows.Err()
}
