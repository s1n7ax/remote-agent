package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/s1n7ax/remote-agent/internal/domain"
	"github.com/s1n7ax/remote-agent/internal/store"
)

// Ticket drafts (ADR 0010): the Manager writes a draft in a conversation;
// only the user's tap on Create or Create & start turns it into a ticket and
// its issue. A draft carries links to tickets of the project and to other
// drafts of the conversation (ADR 0014), created with its ticket.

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
	Links    []domain.NewDraftLink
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
	// Serialised with creating drafts, so the loop check sees every draft.
	o.draftMu.Lock()
	defer o.draftMu.Unlock()
	set, err := o.loadDrafts(ctx, ar.ticket.ID)
	if err != nil {
		return nil, err
	}
	if in.Replaces != 0 {
		old, ok := set.byID[in.Replaces]
		if !ok {
			return nil, invalid("there is no draft %d in this conversation", in.Replaces)
		}
		if old.TicketID != 0 {
			return nil, invalid("draft %d is already ticket #%d; propose the new one without replaces", old.ID, old.TicketID)
		}
	}
	rows, err := o.draftLinkRows(ctx, ar.ticket, set, in)
	if err != nil {
		return nil, err
	}
	if err := o.checkDraftLoop(ctx, ar.ticket.ProjectID, set, d, in.Replaces, rows); err != nil {
		return nil, err
	}
	d, err = o.st.ProposeDraft(ctx, d, rows, in.Replaces)
	if err != nil {
		return nil, err
	}
	o.publishDrafts(ctx, ar.ticket)
	return map[string]any{
		"draft": d.ID,
		"message": "The draft is shown to the user with Create and Create & start buttons; the user picks Backlog or Ready. Nothing exists yet: do not say the ticket " +
			"was created. To change it, call propose_ticket again with replaces set to this draft's id.",
	}, nil
}

// draftSet is a Manager conversation's drafts and their stored links.
type draftSet struct {
	byID  map[int64]domain.TicketDraft
	order []int64
	links []store.DraftLinkRow
}

func (o *Orchestrator) loadDrafts(ctx context.Context, convID int64) (draftSet, error) {
	drafts, err := o.st.Drafts(ctx, convID)
	if err != nil {
		return draftSet{}, err
	}
	links, err := o.st.DraftLinks(ctx, convID)
	if err != nil {
		return draftSet{}, err
	}
	set := draftSet{byID: map[int64]domain.TicketDraft{}, links: links}
	for _, d := range drafts {
		set.byID[d.ID] = d
		set.order = append(set.order, d.ID)
	}
	return set, nil
}

// newest follows a draft's replacements to the version that counts.
func (s draftSet) newest(id int64) domain.TicketDraft {
	d := s.byID[id]
	for range len(s.byID) {
		next, ok := s.byID[d.ReplacedBy]
		if d.ReplacedBy == 0 || !ok {
			break
		}
		d = next
	}
	return d
}

// linkEnd is one end of a draft link: a ticket, or a draft that is not a
// ticket yet.
type linkEnd struct{ ticket, draft int64 }

// end is where draft id stands now: the ticket its newest version became,
// or that version.
func (s draftSet) end(id int64) linkEnd {
	d := s.newest(id)
	if d.TicketID != 0 {
		return linkEnd{ticket: d.TicketID}
	}
	return linkEnd{draft: d.ID}
}

// draftEdge is a stored draft link with both ends resolved and blocks
// turned around: from depends on to, or the two are related.
type draftEdge struct {
	from, to linkEnd
	kind     domain.LinkKind // depends_on | related
	row      store.DraftLinkRow
}

// edges resolves the links of every draft that was not redone.
func (s draftSet) edges() []draftEdge {
	var out []draftEdge
	for _, r := range s.links {
		if d, ok := s.byID[r.DraftID]; !ok || d.ReplacedBy != 0 {
			continue
		}
		e := draftEdge{from: s.end(r.DraftID), to: linkEnd{ticket: r.ToTicket}, kind: r.Kind, row: r}
		if r.ToDraft != 0 {
			e.to = s.end(r.ToDraft)
		}
		if e.kind == domain.LinkBlocks {
			e.from, e.to, e.kind = e.to, e.from, domain.LinkDependsOn
		}
		out = append(out, e)
	}
	return out
}

// draftLinkRows checks the links the Manager gave a new draft of
// conversation conv and returns them ready to store.
func (o *Orchestrator) draftLinkRows(ctx context.Context, conv domain.Ticket, set draftSet, in ProposedTicket) ([]store.DraftLinkRow, error) {
	var rows []store.DraftLinkRow
	seen := map[domain.NewDraftLink]bool{}
	for _, l := range in.Links {
		switch l.Kind {
		case domain.LinkDependsOn, domain.LinkBlocks, domain.LinkRelated:
		default:
			return nil, invalid("unknown link kind %q; use depends_on, blocks or related", l.Kind)
		}
		if (l.Ticket == 0) == (l.Draft == 0) {
			return nil, invalid("each link names exactly one of ticket and draft")
		}
		if seen[l] {
			return nil, invalid("a link is listed twice")
		}
		seen[l] = true
		row := store.DraftLinkRow{Kind: l.Kind, ToTicket: l.Ticket, ToDraft: l.Draft}
		if l.Ticket != 0 {
			// The draft stands for a new ticket of this project.
			t, err := o.linkTarget(ctx, domain.Ticket{ProjectID: conv.ProjectID, Kind: domain.KindTicket},
				NewLink{To: l.Ticket, Kind: l.Kind})
			if err != nil {
				return nil, err
			}
			row.ToTitle, row.ToIssue = t.Title, t.Issue
		} else {
			if _, ok := set.byID[l.Draft]; !ok {
				return nil, invalid("there is no draft %d in this conversation", l.Draft)
			}
			if in.Replaces != 0 && set.newest(l.Draft).ID == set.newest(in.Replaces).ID {
				return nil, invalid("draft %d is the draft this one redoes; a draft cannot link to itself", l.Draft)
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// checkDraftLoop refuses new draft d (redoing draft replaces, when set) when
// its links would close a dependency loop over the board's dependencies and
// the conversation's drafts.
func (o *Orchestrator) checkDraftLoop(ctx context.Context, projectID int64, set draftSet, d domain.TicketDraft,
	replaces int64, rows []store.DraftLinkRow) error {
	// The new draft joins the set as draft -1, in place of the one it redoes.
	const self = -1
	d.ID = self
	set.byID = maps.Clone(set.byID)
	set.byID[self] = d
	if replaces != 0 {
		old := set.byID[replaces]
		old.ReplacedBy = self
		set.byID[replaces] = old
	}
	set.links = slices.Clone(set.links)
	for _, r := range rows {
		r.DraftID = self
		set.links = append(set.links, r)
	}
	board, err := o.st.Dependencies(ctx, projectID)
	if err != nil {
		return err
	}
	deps := map[linkEnd][]linkEnd{}
	for from, tos := range board {
		for _, to := range tos {
			deps[linkEnd{ticket: from}] = append(deps[linkEnd{ticket: from}], linkEnd{ticket: to})
		}
	}
	for _, e := range set.edges() {
		// A deleted ticket's id may be another ticket's now.
		if e.kind == domain.LinkDependsOn && !e.row.ToDeleted {
			deps[e.from] = append(deps[e.from], e.to)
		}
	}
	me := linkEnd{draft: self}
	for _, next := range deps[me] {
		path := depPath(deps, next, me)
		if path == nil {
			continue
		}
		names := make([]string, len(path))
		for i, n := range path {
			names[i] = o.endName(ctx, set, n)
		}
		if len(names) == 1 {
			return invalid("a draft cannot depend on itself")
		}
		return invalid("that would make a dependency loop: %s", loopText(names))
	}
	return nil
}

// endName names a link end the way the user sees it.
func (o *Orchestrator) endName(ctx context.Context, set draftSet, e linkEnd) string {
	switch {
	case e.draft < 0:
		return "this draft"
	case e.draft != 0:
		return fmt.Sprintf("draft %q", set.byID[e.draft].Title)
	}
	return o.ticketNames(ctx, []int64{e.ticket})[0]
}

// Drafts lists a conversation's ticket drafts, oldest first, each with its
// links.
func (o *Orchestrator) Drafts(ctx context.Context, convID int64) ([]domain.TicketDraft, error) {
	set, err := o.loadDrafts(ctx, convID)
	if err != nil {
		return nil, err
	}
	return o.resolveDrafts(ctx, set), nil
}

// resolveDrafts returns every draft of set with its links as seen from it:
// its own and the ones other drafts have to it, each once.
func (o *Orchestrator) resolveDrafts(ctx context.Context, set draftSet) []domain.TicketDraft {
	tickets := map[int64]*domain.Ticket{}
	ticket := func(id int64) *domain.Ticket {
		t, ok := tickets[id]
		if !ok {
			if got, err := o.st.Ticket(ctx, id); err == nil {
				t = &got
			}
			tickets[id] = t
		}
		return t
	}
	edges := set.edges()
	out := make([]domain.TicketDraft, 0, len(set.order))
	for _, id := range set.order {
		d := set.byID[id]
		me := set.end(id)
		type key struct {
			end  linkEnd
			kind domain.LinkKind
		}
		seen := map[key]bool{}
		for _, e := range edges {
			other, kind := e.to, e.kind
			switch me {
			case e.from:
			case e.to:
				other = e.from
				if kind == domain.LinkDependsOn {
					kind = domain.LinkBlocks
				}
			default:
				continue
			}
			if seen[key{other, kind}] {
				continue
			}
			seen[key{other, kind}] = true
			l := domain.DraftLink{Kind: kind, DraftID: other.draft, TicketID: other.ticket}
			if other.draft != 0 {
				l.Title = set.byID[other.draft].Title
			} else if t := ticket(other.ticket); t != nil && !(e.row.ToTicket == other.ticket && e.row.ToDeleted) {
				l.Title, l.Issue, l.Status = t.Title, t.Issue, t.Status
			} else {
				// Gone: name it as it was when linked.
				l.Deleted, l.Title, l.Issue = true, e.row.ToTitle, e.row.ToIssue
			}
			d.Links = append(d.Links, l)
		}
		out = append(out, d)
	}
	return out
}

// publishDrafts sends every draft of conversation conv to its view, as a
// change to one draft can change how the others' links read.
func (o *Orchestrator) publishDrafts(ctx context.Context, conv domain.Ticket) {
	drafts, err := o.Drafts(ctx, conv.ID)
	if err != nil {
		o.log.Warn("read drafts", "conversation", conv.ID, "err", err)
		return
	}
	for _, d := range drafts {
		o.bus.Publish(Message{Type: "draft", ProjectID: conv.ProjectID, TicketID: conv.ID, Data: d})
	}
}

// CreateFromDraft creates the ticket (and its GitHub issue) that draft
// draftID of conversation convID describes, with the draft's links, in
// Ready when start is set (the user tapped Create & start) and in Backlog
// otherwise. Creating a draft again returns the ticket it already became,
// whatever start says. A draft that depends on a draft that is not a ticket
// yet is refused; a draft linked to a deleted ticket creates nothing and
// says so. A failure is recorded on the draft, which stays creatable.
func (o *Orchestrator) CreateFromDraft(ctx context.Context, convID, draftID int64, start bool) (domain.TicketDraft, error) {
	conv, err := o.conversation(ctx, convID)
	if err != nil {
		return domain.TicketDraft{}, err
	}
	o.draftMu.Lock()
	defer o.draftMu.Unlock()
	d, err := o.draft(ctx, conv.ID, draftID)
	if errors.Is(err, store.ErrNotFound) {
		return d, invalid("there is no draft %d in this conversation", draftID)
	}
	if err != nil {
		return d, err
	}
	if d.TicketID != 0 {
		return d, nil
	}
	if d.ReplacedBy != 0 {
		return d, invalid("this draft was redone; create the newer one")
	}
	in := NewTicket{Title: d.Title, Idea: d.Idea, Start: start, Agent: d.Agent, Model: d.Model, Effort: d.Effort,
		Prototypes: d.Prototypes}
	var gone, first []string
	for _, l := range d.Links {
		switch {
		case l.Deleted:
			gone = append(gone, fmt.Sprintf("%s (%s)", l.Ref(), l.Title))
		case l.DraftID != 0:
			// Not a ticket yet: it creates the link when it becomes one.
			if l.Kind == domain.LinkDependsOn {
				first = append(first, fmt.Sprintf("%q", l.Title))
			}
		case l.Kind == domain.LinkDependsOn:
			in.DependsOn = append(in.DependsOn, l.TicketID)
		case l.Kind == domain.LinkBlocks:
			in.Blocks = append(in.Blocks, l.TicketID)
		default:
			in.Related = append(in.Related, l.TicketID)
		}
	}
	if len(first) > 0 {
		return d, invalid("create %s first: this draft depends on it", strings.Join(first, " and "))
	}
	if len(gone) > 0 {
		d.Error = fmt.Sprintf("Nothing was created: this draft links to %s, which was deleted. Ask the Manager to redo the draft.",
			strings.Join(gone, " and "))
		if err := o.st.SetDraftResult(ctx, d.ID, 0, d.Error); err != nil {
			return d, err
		}
		o.publishDrafts(ctx, conv)
		return d, invalid("%s", d.Error)
	}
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
	o.publishDrafts(ctx, conv)
	if d.Error != "" {
		return d, cerr
	}
	return o.draft(ctx, conv.ID, d.ID)
}

// draft returns draft id of conversation convID with its links.
func (o *Orchestrator) draft(ctx context.Context, convID, id int64) (domain.TicketDraft, error) {
	drafts, err := o.Drafts(ctx, convID)
	if err != nil {
		return domain.TicketDraft{}, err
	}
	for _, d := range drafts {
		if d.ID == id {
			return d, nil
		}
	}
	return domain.TicketDraft{}, fmt.Errorf("draft %d: %w", id, store.ErrNotFound)
}
