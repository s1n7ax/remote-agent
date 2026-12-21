package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/s1n7ax/remote-agent/internal/domain"
	"github.com/s1n7ax/remote-agent/internal/store"
)

// ChangeRequestInput is what the user sends with Request changes.
type ChangeRequestInput struct {
	Note string `json:"note"`
	// Images are upload ids (UploadImage), attached as the ticket's next
	// images.
	Images []string `json:"images"`
}

// RequestChanges sends an In review ticket back to work: the change request
// and its images are saved, the ticket goes to a fix run on its branch and
// PR with a fresh budget of fix rounds, and its verified commit is cleared,
// so it cannot merge until a new verify passes. The note is then posted on
// the PR; a GitHub failure does not undo the request.
func (o *Orchestrator) RequestChanges(ctx context.Context, ticketID int64, in ChangeRequestInput) (domain.Ticket, error) {
	note := strings.TrimSpace(in.Note)
	if note == "" {
		return domain.Ticket{}, invalid("the note is required: say what should change")
	}
	o.tmu.Lock()
	t, cr, err := o.requestChangesLocked(ctx, ticketID, note, in.Images)
	o.tmu.Unlock()
	if err != nil {
		return t, err
	}
	if problem := o.postChangeRequest(ctx, t, cr); problem != "" {
		t, err = o.update(ctx, ticketID, func(c *domain.Ticket) error {
			if c.Stage != domain.StageFix || c.Status == domain.StatusFailed {
				return errUnchanged // the fix is over; a later note says more
			}
			c.StatusNote = "changes requested; " + problem
			return nil
		})
		if errors.Is(err, errUnchanged) {
			t, err = o.st.Ticket(ctx, ticketID)
		}
		if err != nil {
			return t, err
		}
	}
	o.bus.Publish(Message{Type: "board", ProjectID: t.ProjectID})
	o.Kick()
	return t, nil
}

// requestChangesLocked checks and saves a change request; the caller holds
// tmu.
func (o *Orchestrator) requestChangesLocked(ctx context.Context, id int64, note string, uploads []string) (domain.Ticket, domain.ChangeRequest, error) {
	t, err := o.st.Ticket(ctx, id)
	if err != nil {
		return t, domain.ChangeRequest{}, err
	}
	if t.Kind != domain.KindTicket || t.Status != domain.StatusInReview || t.WontDo() {
		return t, domain.ChangeRequest{}, invalid("ticket is %s; changes can be requested only on a ticket in review", t.Status)
	}
	cur := t
	t.Stage, t.Status = domain.StageFix, domain.StatusReady
	t.FixTrigger = fixChangeRequest
	t.FixRounds = 0 // a fresh budget; this request's own fix run spends none
	// In review, the PR head is the verified commit.
	t.FixHeadSHA = t.VerifiedSHA
	t.VerifiedSHA = ""
	t.StartAt, t.WaitUntil = nil, nil
	t.StatusNote = "changes requested"
	cr, err := o.st.RequestChanges(ctx, &t, note, uploads)
	switch {
	case errors.Is(err, store.ErrTooManyImages):
		return cur, cr, invalid("%v; remove an image from the ticket first", err)
	case errors.Is(err, store.ErrNotFound):
		return cur, cr, invalid("an image upload is missing or expired; add the image again")
	case err != nil:
		return cur, cr, err
	}
	o.bus.Publish(Message{Type: "ticket", ProjectID: t.ProjectID, TicketID: t.ID, Data: t})
	return t, cr, nil
}

// postChangeRequest posts a change request's note on the ticket's PR (never
// its images, ADR 0008), and returns what went wrong, or "".
func (o *Orchestrator) postChangeRequest(ctx context.Context, t domain.Ticket, cr domain.ChangeRequest) string {
	if t.PR == 0 {
		return ""
	}
	p, err := o.st.Project(ctx, t.ProjectID)
	if err == nil {
		// An empty marker: every request is a new comment.
		err = o.gh.UpsertComment(ctx, p.Repo, t.PR, "", changeRequestComment(cr))
	}
	if err != nil {
		o.log.Warn("post change request", "ticket", t.ID, "err", err)
		return "could not post the note on the PR: " + err.Error()
	}
	return ""
}

// changeRequestComment is a change request as a PR comment: the note, and
// how many images stayed on the board.
func changeRequestComment(cr domain.ChangeRequest) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**Changes requested on remote-agent** (change request %d)\n\n%s\n", cr.N, quote(cr.Note))
	switch n := len(cr.Images); {
	case n == 1:
		b.WriteString("\n_1 image attached on the board._\n")
	case n > 1:
		fmt.Fprintf(&b, "\n_%d images attached on the board._\n", n)
	}
	return b.String()
}
