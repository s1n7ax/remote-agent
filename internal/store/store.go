// Package store persists Sprintmind's state in SQLite.
package store

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("not found")

// Store wraps the SQLite database.
type Store struct {
	db *sql.DB
}

// Open opens (and migrates) the database at path. Use ":memory:" in tests.
func Open(path string) (*Store, error) {
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_time_format=sqlite"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	// SQLite allows one writer; one connection keeps :memory: databases shared
	// and avoids SQLITE_BUSY under concurrent writes.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate db: %w", err)
	}
	added, err := addColumns(db)
	if err == nil && added["runs.paused_ms"] {
		err = backfillPausedMs(db)
	}
	if err == nil {
		err = foldReadyForTesting(db, added["tickets.queued_at"])
	}
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate db: %w", err)
	}
	return &Store{db: db}, nil
}

// addedColumns are columns added to a table after it was first created;
// CREATE TABLE IF NOT EXISTS does not add them to an existing database.
var addedColumns = []struct{ table, column, def string }{
	{"projects", "run_timeout_minutes", "INTEGER NOT NULL DEFAULT 0"},
	{"tickets", "fix_trigger", "TEXT NOT NULL DEFAULT ''"},
	{"tickets", "wont_do_at", "TIMESTAMP"},
	{"tickets", "wont_do_reason", "TEXT NOT NULL DEFAULT ''"},
	{"tickets", "wont_do_closed_issue", "INTEGER NOT NULL DEFAULT 0"},
	{"tickets", "wont_do_closed_pr", "INTEGER NOT NULL DEFAULT 0"},
	{"tickets", "notice_key", "TEXT NOT NULL DEFAULT ''"},
	{"projects", "manager_checks", "INTEGER NOT NULL DEFAULT 1"},
	{"projects", "manager_check_hours", "INTEGER NOT NULL DEFAULT 24"},
	{"runs", "paused_ms", "INTEGER NOT NULL DEFAULT 0"},
	{"runs", "paused_at", "TIMESTAMP"},
	{"tickets", "queued_at", "TIMESTAMP"},
	{"accounts", "kind", "TEXT NOT NULL DEFAULT 'claude'"},
	{"accounts", "needs_signin", "INTEGER NOT NULL DEFAULT 0"},
	{"projects", "ci_watch", "INTEGER NOT NULL DEFAULT 0"},
	{"tickets", "origin", "TEXT NOT NULL DEFAULT ''"},
	{"tickets", "ci_workflow_id", "INTEGER NOT NULL DEFAULT 0"},
	{"tickets", "fix_head_sha", "TEXT NOT NULL DEFAULT ''"},
	{"tickets", "loop_stage", "TEXT NOT NULL DEFAULT ''"},
	{"tickets", "loop_head", "TEXT NOT NULL DEFAULT ''"},
	{"tickets", "loop_runs", "INTEGER NOT NULL DEFAULT 0"},
	{"rounds", "files", "TEXT NOT NULL DEFAULT '[]'"},
	{"tickets", "planned_wait_id", "INTEGER NOT NULL DEFAULT 0"},
	{"tickets", "in_planned_wait", "INTEGER NOT NULL DEFAULT 0"},
	{"tickets", "no_progress_runs", "INTEGER NOT NULL DEFAULT 0"},
	{"tickets", "schedule_id", "INTEGER NOT NULL DEFAULT 0"},
}

// addColumns adds every column of addedColumns that its table lacks, and
// returns the ones it added as "table.column".
func addColumns(db *sql.DB) (map[string]bool, error) {
	added := map[string]bool{}
	for _, c := range addedColumns {
		var n int
		err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, c.table, c.column).Scan(&n)
		if err != nil {
			return nil, err
		}
		if n > 0 {
			continue
		}
		if _, err := db.Exec(`ALTER TABLE ` + c.table + ` ADD COLUMN ` + c.column + ` ` + c.def); err != nil {
			return nil, err
		}
		added[c.table+"."+c.column] = true
	}
	return added, nil
}

// backfillPausedMs gives every run that predates paused_ms its paused time,
// from the "paused" and "resumed" lines of its log. A pause still open when
// a run ended closes at its end; one still open on a live run (left by the
// restart that upgraded the app) becomes its paused_at, which recovery
// closes.
func backfillPausedMs(db *sql.DB) error {
	rows, err := db.Query(`SELECT e.run_id, e.text, e.created_at, r.finished_at FROM run_events e
		JOIN runs r ON r.id = e.run_id
		WHERE e.kind = 'system' AND e.text IN ('paused', 'resumed')
		ORDER BY e.run_id, e.id`)
	if err != nil {
		return fmt.Errorf("read pauses: %w", err)
	}
	type pauses struct {
		ms   int64
		open *time.Time
		end  *time.Time // the run's end; nil while it is live
	}
	runs := map[int64]*pauses{}
	closeOpen := func(p *pauses, at time.Time) {
		if p.open != nil && at.After(*p.open) {
			p.ms += at.Sub(*p.open).Milliseconds()
		}
		p.open = nil
	}
	for rows.Next() {
		var id int64
		var text string
		var at time.Time
		var fin sql.NullTime
		if err := rows.Scan(&id, &text, &at, &fin); err != nil {
			rows.Close()
			return fmt.Errorf("scan pause: %w", err)
		}
		p := runs[id]
		if p == nil {
			p = &pauses{end: timePtr(fin)}
			runs[id] = p
		}
		switch {
		case text == "paused" && p.open == nil:
			p.open = &at
		case text == "resumed":
			closeOpen(p, at)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return fmt.Errorf("read pauses: %w", err)
	}
	for id, p := range runs {
		if p.end != nil {
			closeOpen(p, *p.end)
		}
		if _, err := db.Exec(`UPDATE runs SET paused_ms = ?, paused_at = ? WHERE id = ?`, p.ms, nullTime(p.open), id); err != nil {
			return fmt.Errorf("backfill paused time of run %d: %w", id, err)
		}
	}
	return nil
}

// foldReadyForTesting moves every ticket still in the old Ready for testing
// status to Ready (ADR 0017). When queued_at was just added, every queued
// ticket gets its last change as the time it was queued, the best guess an
// older database holds.
func foldReadyForTesting(db *sql.DB, backfill bool) error {
	if backfill {
		if _, err := db.Exec(`UPDATE tickets SET queued_at = updated_at
			WHERE status IN ('ready', 'ready_for_testing') AND queued_at IS NULL`); err != nil {
			return fmt.Errorf("backfill queued time: %w", err)
		}
	}
	if _, err := db.Exec(`UPDATE tickets SET status = 'ready', queued_at = COALESCE(queued_at, updated_at)
		WHERE status = 'ready_for_testing'`); err != nil {
		return fmt.Errorf("fold ready for testing into ready: %w", err)
	}
	return nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Ping checks the database is reachable.
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

func now() time.Time { return time.Now().UTC() }

func nullTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC()
}

func timePtr(nt sql.NullTime) *time.Time {
	if !nt.Valid {
		return nil
	}
	t := nt.Time.UTC()
	return &t
}

func notFound(err error, what string) error {
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%s: %w", what, ErrNotFound)
	}
	return err
}

// Setting reads a settings value; ok is false when unset.
func (s *Store) Setting(ctx context.Context, key string) (value string, ok bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("read setting %s: %w", key, err)
	}
	return value, true, nil
}

// SetSetting writes a settings value.
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO settings(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		key, value)
	if err != nil {
		return fmt.Errorf("write setting %s: %w", key, err)
	}
	return nil
}

// DeleteSetting removes a settings value; removing an unset key is not an error.
func (s *Store) DeleteSetting(ctx context.Context, key string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, key); err != nil {
		return fmt.Errorf("delete setting %s: %w", key, err)
	}
	return nil
}

// AddSpend adds usd to today's spend and returns the new total for today.
func (s *Store) AddSpend(ctx context.Context, day string, usd float64) (float64, error) {
	var total float64
	err := s.db.QueryRowContext(ctx,
		`INSERT INTO spend(day, usd) VALUES(?, ?) ON CONFLICT(day) DO UPDATE SET usd = usd + excluded.usd RETURNING usd`,
		day, usd).Scan(&total)
	if err != nil {
		return 0, fmt.Errorf("add spend: %w", err)
	}
	return total, nil
}

// Spend returns the spend recorded for day.
func (s *Store) Spend(ctx context.Context, day string) (float64, error) {
	var total float64
	err := s.db.QueryRowContext(ctx, `SELECT usd FROM spend WHERE day = ?`, day).Scan(&total)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read spend: %w", err)
	}
	return total, nil
}
