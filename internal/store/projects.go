package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/s1n7ax/sprintmind/internal/domain"
)

const projectCols = `id, name, repo, default_branch, agent, model, effort, run_timeout_minutes, manager_checks, manager_check_hours, ci_watch, created_at`

func scanProject(r interface{ Scan(...any) error }) (domain.Project, error) {
	var p domain.Project
	err := r.Scan(&p.ID, &p.Name, &p.Repo, &p.DefaultBranch, &p.Agent, &p.Model, &p.Effort, &p.RunTimeoutMinutes, &p.ManagerChecks, &p.ManagerCheckHours, &p.CIWatch, &p.CreatedAt)
	return p, err
}

// CreateProject inserts p and returns it with its id.
func (s *Store) CreateProject(ctx context.Context, p domain.Project) (domain.Project, error) {
	p.CreatedAt = now()
	if p.ManagerCheckHours <= 0 {
		p.ManagerChecks, p.ManagerCheckHours = true, domain.DefaultManagerCheckHours
	}
	// The id comes after every id ever used, deleted ones included: a device
	// that saw a project deleted drops its id, so a new project must not get it.
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO projects(id, name, repo, default_branch, agent, model, effort, run_timeout_minutes, manager_checks,
		manager_check_hours, ci_watch, created_at) VALUES(
		MAX(COALESCE((SELECT MAX(id) FROM projects), 0),
			COALESCE((SELECT CAST(value AS INTEGER) FROM settings WHERE key = '`+lastProjectIDKey+`'), 0)) + 1,
		?,?,?,?,?,?,?,?,?,?,?)`,
		p.Name, p.Repo, p.DefaultBranch, p.Agent, p.Model, p.Effort, p.RunTimeoutMinutes, p.ManagerChecks,
		p.ManagerCheckHours, p.CIWatch, p.CreatedAt)
	if err != nil {
		return p, fmt.Errorf("create project: %w", err)
	}
	p.ID, _ = res.LastInsertId()
	return p, nil
}

// Project returns one project.
func (s *Store) Project(ctx context.Context, id int64) (domain.Project, error) {
	p, err := scanProject(s.db.QueryRowContext(ctx, `SELECT `+projectCols+` FROM projects WHERE id = ?`, id))
	if err != nil {
		return p, notFound(err, "project")
	}
	return p, nil
}

// Projects lists every project.
func (s *Store) Projects(ctx context.Context) ([]domain.Project, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+projectCols+` FROM projects ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	defer rows.Close()
	out := []domain.Project{}
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, fmt.Errorf("scan project: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// UpdateProject writes every mutable field of p.
func (s *Store) UpdateProject(ctx context.Context, p domain.Project) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE projects SET name=?, repo=?, default_branch=?, agent=?, model=?, effort=?, run_timeout_minutes=?,
		manager_checks=?, manager_check_hours=?, ci_watch=? WHERE id=?`,
		p.Name, p.Repo, p.DefaultBranch, p.Agent, p.Model, p.Effort, p.RunTimeoutMinutes, p.ManagerChecks,
		p.ManagerCheckHours, p.CIWatch, p.ID)
	if err != nil {
		return fmt.Errorf("update project: %w", err)
	}
	return nil
}

// RenameRepo moves a project from its repository's old name to its new one
// ("owner/name" both) and returns it. The project's own name follows while it
// still is the old repository's. It changes nothing when the project is no
// longer at old, and fails when another project already has the new name.
func (s *Store) RenameRepo(ctx context.Context, id int64, old, repo string) (domain.Project, error) {
	_, oldName, _ := strings.Cut(old, "/")
	_, name, _ := strings.Cut(repo, "/")
	_, err := s.db.ExecContext(ctx,
		`UPDATE projects SET repo = ?, name = CASE WHEN name = ? THEN ? ELSE name END WHERE id = ? AND repo = ?`,
		repo, oldName, name, id, old)
	if err != nil {
		return domain.Project{}, fmt.Errorf("rename the repository of project %d to %s: %w", id, repo, err)
	}
	return s.Project(ctx, id)
}

// lastProjectIDKey is the settings key holding the highest deleted project
// id, so CreateProject never reuses it.
const lastProjectIDKey = "last_project_id"

// DeleteProject removes a project and everything under it, and remembers its
// id so no later project gets it.
func (s *Store) DeleteProject(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("delete project: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM projects WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete project: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO settings(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = MAX(CAST(value AS INTEGER), CAST(excluded.value AS INTEGER))`,
		lastProjectIDKey, id); err != nil {
		return fmt.Errorf("delete project: remember id: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("delete project: %w", err)
	}
	return nil
}

// ProjectCounts is how much a project holds, for the delete confirmation.
type ProjectCounts struct {
	Tickets       int `json:"tickets"`
	Jobs          int `json:"jobs"`
	Schedules     int `json:"schedules"`
	Conversations int `json:"conversations"`
}

// CountProject counts a project's tickets, jobs, schedules and Manager
// conversations.
func (s *Store) CountProject(ctx context.Context, id int64) (ProjectCounts, error) {
	var c ProjectCounts
	rows, err := s.db.QueryContext(ctx, `SELECT kind, COUNT(*) FROM tickets WHERE project_id = ? GROUP BY kind`, id)
	if err != nil {
		return c, fmt.Errorf("count project tickets: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var kind domain.Kind
		var n int
		if err := rows.Scan(&kind, &n); err != nil {
			return c, fmt.Errorf("scan project ticket count: %w", err)
		}
		switch kind {
		case domain.KindTicket:
			c.Tickets = n
		case domain.KindJob:
			c.Jobs = n
		case domain.KindManager:
			c.Conversations = n
		}
	}
	if err := rows.Err(); err != nil {
		return c, fmt.Errorf("count project tickets: %w", err)
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schedules WHERE project_id = ?`, id).Scan(&c.Schedules); err != nil {
		return c, fmt.Errorf("count project schedules: %w", err)
	}
	return c, nil
}
