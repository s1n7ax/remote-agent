package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/s1n7ax/sprintmind/internal/domain"
)

const noticeCols = `project_id, key, title, body, tickets, conversation_id, check_run_id, created_at`

func scanNotice(r interface{ Scan(...any) error }) (domain.Notice, error) {
	var n domain.Notice
	var tickets string
	if err := r.Scan(&n.ProjectID, &n.Key, &n.Title, &n.Body, &tickets, &n.ConversationID, &n.CheckRunID, &n.CreatedAt); err != nil {
		return n, err
	}
	if err := json.Unmarshal([]byte(tickets), &n.Tickets); err != nil {
		return n, fmt.Errorf("decode notice tickets: %w", err)
	}
	return n, nil
}

// Notice returns the notice of a project with key; ok is false when none.
func (s *Store) Notice(ctx context.Context, projectID int64, key string) (n domain.Notice, ok bool, err error) {
	n, err = scanNotice(s.db.QueryRowContext(ctx, `SELECT `+noticeCols+` FROM manager_notices WHERE project_id = ? AND key = ?`, projectID, key))
	if errors.Is(err, sql.ErrNoRows) {
		return n, false, nil
	}
	if err != nil {
		return n, false, fmt.Errorf("read notice: %w", err)
	}
	return n, true, nil
}

// Notices lists a project's current notices, oldest first.
func (s *Store) Notices(ctx context.Context, projectID int64) ([]domain.Notice, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+noticeCols+` FROM manager_notices WHERE project_id = ? ORDER BY created_at, key`, projectID)
	if err != nil {
		return nil, fmt.Errorf("list notices: %w", err)
	}
	defer rows.Close()
	out := []domain.Notice{}
	for rows.Next() {
		n, err := scanNotice(rows)
		if err != nil {
			return nil, fmt.Errorf("scan notice: %w", err)
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// PutNotice inserts or replaces a notice.
func (s *Store) PutNotice(ctx context.Context, n domain.Notice) error {
	if n.Tickets == nil {
		n.Tickets = []int64{}
	}
	tickets, err := json.Marshal(n.Tickets)
	if err != nil {
		return fmt.Errorf("encode notice tickets: %w", err)
	}
	if n.CreatedAt.IsZero() {
		n.CreatedAt = now()
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO manager_notices(project_id, key, title, body, tickets, conversation_id,
		check_run_id, created_at) VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(project_id, key) DO UPDATE SET title = excluded.title, body = excluded.body, tickets = excluded.tickets,
		conversation_id = excluded.conversation_id, check_run_id = excluded.check_run_id, created_at = excluded.created_at`,
		n.ProjectID, n.Key, n.Title, n.Body, string(tickets), n.ConversationID, n.CheckRunID, n.CreatedAt)
	if err != nil {
		return fmt.Errorf("store notice: %w", err)
	}
	return nil
}

// SeeNotice records that check run checkRunID reported the notice again.
func (s *Store) SeeNotice(ctx context.Context, projectID int64, key string, checkRunID int64) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE manager_notices SET check_run_id = ? WHERE project_id = ? AND key = ?`,
		checkRunID, projectID, key); err != nil {
		return fmt.Errorf("update notice: %w", err)
	}
	return nil
}

// ForgetNotices deletes the project's notices check run checkRunID did not
// report, so each of those problems notifies again if it comes back.
func (s *Store) ForgetNotices(ctx context.Context, projectID, checkRunID int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM manager_notices WHERE project_id = ? AND check_run_id != ?`,
		projectID, checkRunID); err != nil {
		return fmt.Errorf("forget notices: %w", err)
	}
	return nil
}

// ForgetNoticeOf deletes the project's notice held by Manager conversation
// conversationID, if any, so the next check that reports it notifies again.
func (s *Store) ForgetNoticeOf(ctx context.Context, projectID, conversationID int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM manager_notices WHERE project_id = ? AND conversation_id = ?`,
		projectID, conversationID); err != nil {
		return fmt.Errorf("forget notice: %w", err)
	}
	return nil
}

// ReleaseNoticeOf keeps the project's notice held by Manager conversation
// conversationID remembered but held by no conversation, so a later ticket
// that reuses the id is not taken for its holder.
func (s *Store) ReleaseNoticeOf(ctx context.Context, projectID, conversationID int64) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE manager_notices SET conversation_id = 0 WHERE project_id = ? AND conversation_id = ?`,
		projectID, conversationID); err != nil {
		return fmt.Errorf("release notice: %w", err)
	}
	return nil
}

// TicketEvents returns up to limit log lines of every run of a ticket, in
// order, with id greater than after.
func (s *Store) TicketEvents(ctx context.Context, ticketID, after int64, limit int) ([]domain.RunEvent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT e.id, e.run_id, e.kind, e.text, e.data, e.created_at FROM run_events e
		JOIN runs r ON r.id = e.run_id WHERE r.ticket_id = ? AND e.id > ? ORDER BY e.id LIMIT ?`, ticketID, after, limit)
	if err != nil {
		return nil, fmt.Errorf("list events: %w", err)
	}
	return scanEvents(rows)
}

// LatestTicketEvents returns the last limit log lines of every run of a
// ticket, oldest first.
func (s *Store) LatestTicketEvents(ctx context.Context, ticketID int64, limit int) ([]domain.RunEvent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, run_id, kind, text, data, created_at FROM (
		SELECT e.id, e.run_id, e.kind, e.text, e.data, e.created_at FROM run_events e JOIN runs r ON r.id = e.run_id
		WHERE r.ticket_id = ? ORDER BY e.id DESC LIMIT ?) ORDER BY id`, ticketID, limit)
	if err != nil {
		return nil, fmt.Errorf("list events: %w", err)
	}
	return scanEvents(rows)
}

// HasMessage reports whether the ticket (or conversation) has the user's
// message with key in the log of one of its runs.
func (s *Store) HasMessage(ctx context.Context, ticketID int64, key string) (bool, error) {
	var has bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM run_events e JOIN runs r ON r.id = e.run_id
		WHERE r.ticket_id = ? AND CASE WHEN e.kind = ? THEN json_extract(e.data, '$.key') END = ?)`,
		ticketID, domain.EventUser, key).Scan(&has)
	if err != nil {
		return false, fmt.Errorf("find message: %w", err)
	}
	return has, nil
}

// ConversationKeys returns the key each of a project's Manager
// conversations was opened with, by conversation id. One opened without a
// key has no entry.
func (s *Store) ConversationKeys(ctx context.Context, projectID int64) (map[int64]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, key FROM (SELECT t.id AS id, (
		SELECT json_extract(e.data, '$.conversation') FROM run_events e JOIN runs r ON r.id = e.run_id
		WHERE r.ticket_id = t.id AND e.kind = ? ORDER BY e.id LIMIT 1) AS key
		FROM tickets t WHERE t.kind = ? AND t.project_id = ? AND t.stage = ?) WHERE key IS NOT NULL`,
		domain.EventUser, domain.KindManager, projectID, domain.StageManager)
	if err != nil {
		return nil, fmt.Errorf("list conversation keys: %w", err)
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var key string
		if err := rows.Scan(&id, &key); err != nil {
			return nil, fmt.Errorf("scan conversation key: %w", err)
		}
		out[id] = key
	}
	return out, rows.Err()
}

// LogMatches returns the ids of the given tickets with a run log line that
// contains term (case-insensitive for ASCII letters).
func (s *Store) LogMatches(ctx context.Context, ticketIDs []int64, term string) (map[int64]bool, error) {
	out := map[int64]bool{}
	if len(ticketIDs) == 0 || term == "" {
		return out, nil
	}
	args := []any{likePattern(term)}
	marks := make([]string, len(ticketIDs))
	for i, id := range ticketIDs {
		marks[i] = "?"
		args = append(args, id)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT r.ticket_id FROM run_events e JOIN runs r ON r.id = e.run_id
		WHERE e.text LIKE ? ESCAPE '\' AND r.ticket_id IN (`+strings.Join(marks, ",")+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("search logs: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan log match: %w", err)
		}
		out[id] = true
	}
	return out, rows.Err()
}

// RunEventsMatching returns up to limit log lines of a run from the offset-th
// line on, keeping only lines that contain grep when it is set.
func (s *Store) RunEventsMatching(ctx context.Context, runID int64, offset, limit int, grep string) ([]domain.RunEvent, error) {
	where, args := `run_id = ?`, []any{runID}
	if grep != "" {
		where += ` AND text LIKE ? ESCAPE '\'`
		args = append(args, likePattern(grep))
	}
	args = append(args, limit, offset)
	rows, err := s.db.QueryContext(ctx, `SELECT id, run_id, kind, text, data, created_at FROM run_events
		WHERE `+where+` ORDER BY id LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, fmt.Errorf("list events: %w", err)
	}
	return scanEvents(rows)
}

// likePattern matches s anywhere, with LIKE's wildcards in s escaped.
func likePattern(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(s) + "%"
}

func scanEvents(rows *sql.Rows) ([]domain.RunEvent, error) {
	defer rows.Close()
	out := []domain.RunEvent{}
	for rows.Next() {
		var ev domain.RunEvent
		var data sql.NullString
		if err := rows.Scan(&ev.ID, &ev.RunID, &ev.Kind, &ev.Text, &data, &ev.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan event: %w", err)
		}
		if data.Valid {
			ev.Data = []byte(data.String)
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}
