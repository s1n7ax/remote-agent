package store

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/s1n7ax/remote-agent/internal/domain"
)

// RequestChanges records a change request on ticket t and saves t, in one
// transaction: the uploads (of t's project) become the ticket's next images,
// the change request gets the next number, and t's row is written as the
// caller changed it. It returns ErrTooManyImages, and saves nothing, when
// the uploads would take the ticket past domain.MaxTicketImages, and
// ErrNotFound when an upload is missing.
func (s *Store) RequestChanges(ctx context.Context, t *domain.Ticket, note string, uploads []string) (domain.ChangeRequest, error) {
	cr := domain.ChangeRequest{TicketID: t.ID, Note: note, Images: []int{}, CreatedAt: now()}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return cr, fmt.Errorf("request changes: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var active, last int
	err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FILTER (WHERE removed_at IS NULL), COALESCE(MAX(n), 0)
		FROM ticket_images WHERE ticket_id = ?`, t.ID).Scan(&active, &last)
	if err != nil {
		return cr, fmt.Errorf("count images: %w", err)
	}
	if active+len(uploads) > domain.MaxTicketImages {
		return cr, ErrTooManyImages
	}
	for _, id := range uploads {
		var u Upload
		err := tx.QueryRowContext(ctx, `DELETE FROM uploads WHERE id = ? AND project_id = ? RETURNING name, mime, size`, id, t.ProjectID).
			Scan(&u.Name, &u.MIME, &u.Size)
		if err != nil {
			return cr, notFound(err, "upload "+id)
		}
		last++
		a := domain.Artifact{ID: id, TicketID: t.ID, Name: u.Name, MIME: u.MIME, Size: u.Size}
		if _, err := attachImage(ctx, tx, a, last); err != nil {
			return cr, err
		}
		cr.Images = append(cr.Images, last)
	}
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(n), 0) + 1 FROM change_requests WHERE ticket_id = ?`, t.ID).Scan(&cr.N); err != nil {
		return cr, fmt.Errorf("number change request: %w", err)
	}
	images, err := json.Marshal(cr.Images)
	if err != nil {
		return cr, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO change_requests(ticket_id, n, note, images, created_at) VALUES(?,?,?,?,?)`,
		t.ID, cr.N, cr.Note, string(images), cr.CreatedAt); err != nil {
		return cr, fmt.Errorf("add change request: %w", err)
	}
	if err := updateTicket(ctx, tx, t); err != nil {
		return cr, err
	}
	if err := tx.Commit(); err != nil {
		return cr, fmt.Errorf("request changes: %w", err)
	}
	return cr, nil
}

// ChangeRequests lists a ticket's change requests, oldest first.
func (s *Store) ChangeRequests(ctx context.Context, ticketID int64) ([]domain.ChangeRequest, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT n, note, images, created_at FROM change_requests WHERE ticket_id = ? ORDER BY n`, ticketID)
	if err != nil {
		return nil, fmt.Errorf("list change requests: %w", err)
	}
	defer rows.Close()
	out := []domain.ChangeRequest{}
	for rows.Next() {
		cr := domain.ChangeRequest{TicketID: ticketID}
		var images string
		if err := rows.Scan(&cr.N, &cr.Note, &images, &cr.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan change request: %w", err)
		}
		if err := json.Unmarshal([]byte(images), &cr.Images); err != nil {
			return nil, fmt.Errorf("change request %d images: %w", cr.N, err)
		}
		out = append(out, cr)
	}
	return out, rows.Err()
}
