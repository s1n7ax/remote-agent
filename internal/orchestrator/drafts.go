package orchestrator

import (
	"context"
	"strings"

	"github.com/s1n7ax/remote-agent/internal/domain"
)

// Ticket drafts (ADR 0010): the Manager writes a draft in a conversation;
// only the user's tap on Create or Create & start turns it into a ticket and
// its issue.

// ProposedTicket is what the Manager's propose_ticket tool gives.
type ProposedTicket struct {
	Title      string
	Idea       string
	Agent      domain.AgentKind
	Model      string
	Effort     string
	Prototypes bool
	// Replaces is the draft this one redoes; 0 for a new draft.
	Replaces int64
}

// ToolProposeTicket saves a ticket draft on the Manager conversation of run
// runID. It writes nothing on the board or GitHub. Board checks cannot
// draft.
func (o *Orchestrator) ToolProposeTicket(ctx context.Context, runID int64, in ProposedTicket) (any, error) {
	ar, err := o.managerRun(runID)
	if err != nil {
		return nil, err
	}
	if ar.ticket.Stage != domain.StageManager {
		return nil, invalid("a board check only reports problems; it cannot draft tickets")
	}
	d := domain.TicketDraft{
		ConversationID: ar.ticket.ID, Title: strings.TrimSpace(in.Title), Idea: strings.TrimSpace(in.Idea),
		Agent: in.Agent, Model: strings.TrimSpace(in.Model), Effort: strings.TrimSpace(in.Effort),
		Prototypes: in.Prototypes,
	}
	if d.Title == "" || d.Idea == "" {
		return nil, invalid("title and idea are required")
	}
	switch d.Agent {
	case "", domain.AgentClaude, domain.AgentPi:
	default:
		return nil, invalid("agent %q is not claude or pi; leave it empty for the project's default", d.Agent)
	}
	var old domain.TicketDraft
	if in.Replaces != 0 {
		old, err = o.st.Draft(ctx, in.Replaces)
		if err != nil || old.ConversationID != ar.ticket.ID {
			return nil, invalid("there is no draft %d in this conversation", in.Replaces)
		}
		if old.TicketID != 0 {
			return nil, invalid("draft %d is already ticket #%d; propose the new one without replaces", old.ID, old.TicketID)
		}
	}
	d, err = o.st.CreateDraft(ctx, d)
	if err != nil {
		return nil, err
	}
	if old.ID != 0 {
		if err := o.st.ReplaceDraft(ctx, old.ID, d.ID); err != nil {
			return nil, err
		}
		old.ReplacedBy = d.ID
		o.publishDraft(ar.ticket, old)
	}
	o.publishDraft(ar.ticket, d)
	return map[string]any{
		"draft": d.ID,
		"message": "The draft is shown to the user with Create and Create & start buttons; the user picks Backlog or Ready. Nothing exists yet: do not say the ticket " +
			"was created. To change it, call propose_ticket again with replaces set to this draft's id.",
	}, nil
}

func (o *Orchestrator) publishDraft(conv domain.Ticket, d domain.TicketDraft) {
	o.bus.Publish(Message{Type: "draft", ProjectID: conv.ProjectID, TicketID: conv.ID, Data: d})
}

// CreateFromDraft creates the ticket (and its GitHub issue) that draft
// draftID of conversation convID describes, in Ready when start is set (the
// user tapped Create & start) and in Backlog otherwise. Creating a draft again
// returns the ticket it already became, whatever start says. A failure is
// recorded on the draft, which stays creatable.
func (o *Orchestrator) CreateFromDraft(ctx context.Context, convID, draftID int64, start bool) (domain.TicketDraft, error) {
	conv, err := o.conversation(ctx, convID)
	if err != nil {
		return domain.TicketDraft{}, err
	}
	o.draftMu.Lock()
	defer o.draftMu.Unlock()
	d, err := o.st.Draft(ctx, draftID)
	if err != nil || d.ConversationID != conv.ID {
		return domain.TicketDraft{}, invalid("there is no draft %d in this conversation", draftID)
	}
	if d.TicketID != 0 {
		return d, nil
	}
	if d.ReplacedBy != 0 {
		return d, invalid("this draft was redone; create the newer one")
	}
	in := NewTicket{Title: d.Title, Idea: d.Idea, Start: start, Agent: d.Agent, Model: d.Model, Effort: d.Effort,
		Prototypes: d.Prototypes}
	if in.Agent == "" && (in.Model != "" || in.Effort != "") {
		p, err := o.st.Project(ctx, conv.ProjectID)
		if err != nil {
			return d, err
		}
		in.Agent = p.Agent
		if in.Model == "" {
			in.Model = p.Model
		}
		if in.Effort == "" {
			in.Effort = p.Effort
		}
	}
	t, cerr := o.CreateTicket(ctx, conv.ProjectID, in)
	d.TicketID, d.Error = t.ID, ""
	if cerr != nil && t.ID == 0 {
		d.Error = "could not create the ticket: " + strings.TrimPrefix(cerr.Error(), ErrInvalid.Error()+": ")
	}
	if err := o.st.SetDraftResult(ctx, d.ID, d.TicketID, d.Error); err != nil {
		return d, err
	}
	o.publishDraft(conv, d)
	if d.Error != "" {
		return d, cerr
	}
	return d, nil
}
