package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/s1n7ax/remote-agent/internal/domain"
)

// DraftTicketDeleted is a draft's error once the ticket created from it was
// deleted.
const DraftTicketDeleted = "The ticket created from this draft was deleted; Create makes a new one."

const draftCols = `id, conversation_id, title, idea, start, agent, model, effort, prototypes, ticket_id, replaced_by, error, created_at`

func scanDraft(r interface{ Scan(...any) error }) (domain.TicketDraft, error) {
	var d domain.TicketDraft
	err := r.Scan(&d.ID, &d.ConversationID, &d.Title, &d.Idea, &d.Start, &d.Agent, &d.Model, &d.Effort, &d.Prototypes,
		&d.TicketID, &d.ReplacedBy, &d.Error, &d.CreatedAt)
	return d, err
}

// CreateDraft inserts d and returns it with its id.
func (s *Store) CreateDraft(ctx context.Context, d domain.TicketDraft) (domain.TicketDraft, error) {
	d.CreatedAt = now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO ticket_drafts(conversation_id, title, idea, start, agent, model, effort,
		prototypes, created_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		d.ConversationID, d.Title, d.Idea, d.Start, d.Agent, d.Model, d.Effort, d.Prototypes, d.CreatedAt)
	if err != nil {
		return d, fmt.Errorf("create draft: %w", err)
	}
	d.ID, _ = res.LastInsertId()
	return d, nil
}

// Draft returns one ticket draft.
func (s *Store) Draft(ctx context.Context, id int64) (domain.TicketDraft, error) {
	d, err := scanDraft(s.db.QueryRowContext(ctx, `SELECT `+draftCols+` FROM ticket_drafts WHERE id = ?`, id))
	if err != nil {
		return d, notFound(err, "draft")
	}
	return d, nil
}

// Drafts lists a conversation's ticket drafts, oldest first.
func (s *Store) Drafts(ctx context.Context, conversationID int64) ([]domain.TicketDraft, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+draftCols+` FROM ticket_drafts WHERE conversation_id = ? ORDER BY id`, conversationID)
	if err != nil {
		return nil, fmt.Errorf("list drafts: %w", err)
	}
	defer rows.Close()
	out := []domain.TicketDraft{}
	for rows.Next() {
		d, err := scanDraft(rows)
		if err != nil {
			return nil, fmt.Errorf("scan draft: %w", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ReplaceDraft marks draft id replaced by draft by.
func (s *Store) ReplaceDraft(ctx context.Context, id, by int64) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE ticket_drafts SET replaced_by = ? WHERE id = ?`, by, id); err != nil {
		return fmt.Errorf("replace draft: %w", err)
	}
	return nil
}

// SetDraftResult records what creating draft id gave: the ticket, or why it
// failed.
func (s *Store) SetDraftResult(ctx context.Context, id, ticketID int64, errText string) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE ticket_drafts SET ticket_id = ?, error = ? WHERE id = ?`, ticketID, errText, id); err != nil {
		return fmt.Errorf("update draft: %w", err)
	}
	return nil
}

// DraftOf returns the draft ticket ticketID was created from; ok is false
// when it was not created from one (or that conversation is deleted).
func (s *Store) DraftOf(ctx context.Context, ticketID int64) (d domain.TicketDraft, ok bool, err error) {
	d, err = scanDraft(s.db.QueryRowContext(ctx, `SELECT `+draftCols+` FROM ticket_drafts WHERE ticket_id = ?`, ticketID))
	if errors.Is(err, sql.ErrNoRows) {
		return d, false, nil
	}
	if err != nil {
		return d, false, fmt.Errorf("read draft: %w", err)
	}
	return d, true, nil
}
