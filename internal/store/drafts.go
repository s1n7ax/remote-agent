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
const DraftTicketDeleted = "The ticket created from this draft was deleted; creating it again makes a new one."

const draftCols = `id, conversation_id, title, idea, agent, model, effort, prototypes, ticket_id, replaced_by, error, created_at`

func scanDraft(r interface{ Scan(...any) error }) (domain.TicketDraft, error) {
	var d domain.TicketDraft
	err := r.Scan(&d.ID, &d.ConversationID, &d.Title, &d.Idea, &d.Agent, &d.Model, &d.Effort, &d.Prototypes,
		&d.TicketID, &d.ReplacedBy, &d.Error, &d.CreatedAt)
	return d, err
}

// DraftLinkRow is a stored link of a ticket draft, as the Manager wrote it:
// Kind is how the other end relates to the draft, which is ToTicket (with
// the title and issue it had when linked) or ToDraft.
type DraftLinkRow struct {
	DraftID   int64
	Kind      domain.LinkKind
	ToTicket  int64
	ToDraft   int64
	ToTitle   string
	ToIssue   int
	ToDeleted bool
}

// CreateDraft inserts d and returns it with its id.
func (s *Store) CreateDraft(ctx context.Context, d domain.TicketDraft) (domain.TicketDraft, error) {
	return s.ProposeDraft(ctx, d, nil, 0)
}

// ProposeDraft inserts d with its links and, when replaces is set, marks
// that draft replaced by it, all at once. It returns d with its id.
func (s *Store) ProposeDraft(ctx context.Context, d domain.TicketDraft, links []DraftLinkRow, replaces int64) (domain.TicketDraft, error) {
	d.CreatedAt = now()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return d, fmt.Errorf("create draft: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `INSERT INTO ticket_drafts(conversation_id, title, idea, agent, model, effort,
		prototypes, created_at) VALUES(?,?,?,?,?,?,?,?)`,
		d.ConversationID, d.Title, d.Idea, d.Agent, d.Model, d.Effort, d.Prototypes, d.CreatedAt)
	if err != nil {
		return d, fmt.Errorf("create draft: %w", err)
	}
	d.ID, _ = res.LastInsertId()
	for _, l := range links {
		if _, err := tx.ExecContext(ctx, `INSERT INTO ticket_draft_links(draft_id, kind, to_ticket, to_draft, to_title,
			to_issue) VALUES(?,?,?,?,?,?)`, d.ID, l.Kind, l.ToTicket, l.ToDraft, l.ToTitle, l.ToIssue); err != nil {
			return d, fmt.Errorf("create draft link: %w", err)
		}
	}
	if replaces != 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE ticket_drafts SET replaced_by = ? WHERE id = ?`, d.ID, replaces); err != nil {
			return d, fmt.Errorf("replace draft: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return d, fmt.Errorf("create draft: %w", err)
	}
	return d, nil
}

// DraftLinks lists the links of every draft of a conversation, in the
// order they were written.
func (s *Store) DraftLinks(ctx context.Context, conversationID int64) ([]DraftLinkRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT l.draft_id, l.kind, l.to_ticket, l.to_draft, l.to_title, l.to_issue,
		l.to_deleted FROM ticket_draft_links l JOIN ticket_drafts d ON d.id = l.draft_id
		WHERE d.conversation_id = ? ORDER BY l.id`, conversationID)
	if err != nil {
		return nil, fmt.Errorf("list draft links: %w", err)
	}
	defer rows.Close()
	var out []DraftLinkRow
	for rows.Next() {
		var l DraftLinkRow
		if err := rows.Scan(&l.DraftID, &l.Kind, &l.ToTicket, &l.ToDraft, &l.ToTitle, &l.ToIssue, &l.ToDeleted); err != nil {
			return nil, fmt.Errorf("scan draft link: %w", err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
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
