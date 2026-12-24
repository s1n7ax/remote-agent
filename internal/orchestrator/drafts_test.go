package orchestrator

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/s1n7ax/sprintmind/internal/agent"
	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/store"
)

// draftReply starts a conversation and returns its running reply.
func draftReply(t *testing.T, h *harness) (domain.Ticket, *testRun) {
	t.Helper()
	c, err := h.o.StartConversation(h.ctx, h.project.ID, NewConversation{ManagerMessage: ManagerMessage{Text: "make a ticket to fix the flaky e2e test"}})
	if err != nil {
		t.Fatal(err)
	}
	return c, h.nextRun()
}

func propose(t *testing.T, h *harness, r *testRun, in ProposedTicket) int64 {
	t.Helper()
	out, err := h.o.ToolProposeTicket(h.ctx, r.ID(), in)
	if err != nil {
		t.Fatal(err)
	}
	return out.(map[string]any)["draft"].(int64)
}

func boardCount(t *testing.T, h *harness) int {
	t.Helper()
	ts, err := h.st.ProjectTickets(h.ctx, h.project.ID)
	if err != nil {
		t.Fatal(err)
	}
	return len(ts)
}

// A draft creates nothing until the user creates it; then Create makes it one
// ticket in Backlog with its issue, however often either button is tapped,
// and the ticket records the conversation it came from.
func TestDraftCreatesOneTicketOnlyWhenCreated(t *testing.T) {
	h := newHarness(t)
	c, r := draftReply(t, h)
	if !strings.Contains(r.Spec.SystemPrompt, "propose_ticket") || !strings.Contains(r.Spec.SystemPrompt, "Draft only when the user asked") {
		t.Fatalf("system prompt does not tell the Manager how to draft:\n%s", r.Spec.SystemPrompt)
	}
	if strings.Contains(r.Spec.SystemPrompt, "Set start") || !strings.Contains(r.Spec.SystemPrompt, "tap Create & start") {
		t.Fatalf("the Manager is not told that the user's tap starts a ticket:\n%s", r.Spec.SystemPrompt)
	}
	id := propose(t, h, r, ProposedTicket{Title: "Fix the flaky e2e test", Idea: "The smoke test fails 1 run in 5."})
	if n := boardCount(t, h); n != 0 || len(h.gh.issues) != 0 {
		t.Fatalf("a draft created %d tickets and %d issues", n, len(h.gh.issues))
	}
	ds, err := h.st.Drafts(h.ctx, c.ID)
	if err != nil || len(ds) != 1 || ds[0].ID != id || ds[0].TicketID != 0 {
		t.Fatalf("drafts = %+v, %v", ds, err)
	}

	// Two devices tap Create at once.
	var wg sync.WaitGroup
	got := make([]domain.TicketDraft, 2)
	errs := make([]error, 2)
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i], errs[i] = h.o.CreateFromDraft(h.ctx, c.ID, id, false)
		}()
	}
	wg.Wait()
	for i := range got {
		if errs[i] != nil || got[i].TicketID == 0 || got[i].TicketID != got[0].TicketID {
			t.Fatalf("create %d = %+v, %v", i, got[i], errs[i])
		}
	}
	if n := boardCount(t, h); n != 1 || len(h.gh.issues) != 1 {
		t.Fatalf("board = %d tickets, %d issues; want one of each", n, len(h.gh.issues))
	}
	tk := h.ticket(got[0].TicketID)
	if tk.Status != domain.StatusBacklog || tk.Kind != domain.KindTicket || tk.Title != "Fix the flaky e2e test" ||
		tk.Idea != "The smoke test fails 1 run in 5." || tk.Issue == 0 || tk.Agent != h.project.Agent {
		t.Fatalf("ticket = %+v", tk)
	}
	// Tapping Create & start afterwards returns the same ticket, still in
	// Backlog.
	if again, err := h.o.CreateFromDraft(h.ctx, c.ID, id, true); err != nil || again.TicketID != tk.ID {
		t.Fatalf("third tap = %+v, %v", again, err)
	}
	if n := boardCount(t, h); n != 1 || h.ticket(tk.ID).Status != domain.StatusBacklog {
		t.Fatalf("Create & start after Create: %d tickets, status %s", n, h.ticket(tk.ID).Status)
	}
	if d, ok, err := h.st.DraftOf(h.ctx, tk.ID); err != nil || !ok || d.ConversationID != c.ID {
		t.Fatalf("origin = %+v %v %v", d, ok, err)
	}
	r.Sess.Finish(agent.Event{})
	h.waitInactive(c.ID)

	// A reply that cannot resume its session is told about the drafts.
	if err := h.o.Ask(h.ctx, c.ID, ManagerMessage{Text: "redo it"}); err != nil {
		t.Fatal(err)
	}
	r2 := h.nextRun()
	if want := "- draft 1: Fix the flaky e2e test (created as #"; !strings.Contains(r2.Spec.Prompt, want) {
		t.Fatalf("replayed prompt lacks %q:\n%s", want, r2.Spec.Prompt)
	}
	r2.Sess.Finish(agent.Event{})
	h.waitInactive(c.ID)

	// Deleting the conversation keeps the ticket and forgets its origin.
	if err := h.o.DeleteConversation(h.ctx, c.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := h.st.DraftOf(h.ctx, tk.ID); err != nil || ok {
		t.Fatalf("origin after delete: %v %v", ok, err)
	}
	if h.ticket(tk.ID).ID != tk.ID {
		t.Fatal("the ticket went with the conversation")
	}
}

// Create & start lands in Ready and starts; named settings are kept; a
// later Create returns the same ticket.
func TestDraftCreateAndStart(t *testing.T) {
	h := newHarness(t)
	c, r := draftReply(t, h)
	id := propose(t, h, r, ProposedTicket{Title: "Dark mode", Idea: "Add dark mode.", Model: "haiku", Prototypes: true})
	r.Sess.Finish(agent.Event{})
	h.waitInactive(c.ID)
	d, err := h.o.CreateFromDraft(h.ctx, c.ID, id, true)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := h.o.CreateFromDraft(h.ctx, c.ID, id, false); err != nil || again.TicketID != d.TicketID || boardCount(t, h) != 1 {
		t.Fatalf("Create after Create & start = %+v, %v; %d tickets", again, err, boardCount(t, h))
	}
	run := h.nextRun()
	if run.Info.TicketID != d.TicketID || run.Info.Stage != domain.StageExplore {
		t.Fatalf("run = %+v, want the new ticket's explore", run.Info)
	}
	tk := h.ticket(d.TicketID)
	if tk.Agent != h.project.Agent || tk.Model != "haiku" || tk.Effort != h.project.Effort || !tk.Prototypes {
		t.Fatalf("ticket settings = %s/%s/%s prototypes %t", tk.Agent, tk.Model, tk.Effort, tk.Prototypes)
	}
}

// A redone draft can no longer be created; drafts of a split stay apart; a
// failed create says why and can be tapped again.
func TestDraftRedoSplitAndFailure(t *testing.T) {
	h := newHarness(t)
	c, r := draftReply(t, h)
	first := propose(t, h, r, ProposedTicket{Title: "One", Idea: "first"})
	second := propose(t, h, r, ProposedTicket{Title: "One, better", Idea: "second", Replaces: first})
	if _, err := h.o.CreateFromDraft(h.ctx, c.ID, first, false); !errors.Is(err, ErrInvalid) {
		t.Fatalf("create replaced draft: err = %v", err)
	}
	if d, _ := h.st.Draft(h.ctx, first); d.ReplacedBy != second {
		t.Fatalf("first draft = %+v", d)
	}
	if _, err := h.o.ToolProposeTicket(h.ctx, r.ID(), ProposedTicket{Title: "x", Idea: "y", Agent: "gpt"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown agent: err = %v", err)
	}
	a := propose(t, h, r, ProposedTicket{Title: "Split A", Idea: "a"})
	b := propose(t, h, r, ProposedTicket{Title: "Split B", Idea: "b"})
	created, err := h.o.CreateFromDraft(h.ctx, c.ID, a, false)
	if err != nil {
		t.Fatal(err)
	}
	// Deleting the ticket frees the draft: its id may be the next ticket's.
	if err := h.st.DeleteTicket(h.ctx, created.TicketID); err != nil {
		t.Fatal(err)
	}
	if d, _ := h.st.Draft(h.ctx, a); d.TicketID != 0 || d.Error != store.DraftTicketDeleted {
		t.Fatalf("draft of a deleted ticket = %+v", d)
	}
	if d, _ := h.st.Draft(h.ctx, b); d.TicketID != 0 || d.ReplacedBy != 0 {
		t.Fatalf("creating A touched B: %+v", d)
	}

	// The issue cannot be created: the ticket still is, with the usual note.
	h.gh.mu.Lock()
	h.gh.failIssue = errors.New("github is down")
	h.gh.mu.Unlock()
	d, err := h.o.CreateFromDraft(h.ctx, c.ID, b, false)
	if err != nil || d.TicketID == 0 || !strings.Contains(h.ticket(d.TicketID).StatusNote, "could not create the GitHub issue") {
		t.Fatalf("create with GitHub down = %+v, %v", d, err)
	}

	// The ticket itself cannot be created: the draft says why and stays.
	other, err := h.o.StartConversation(h.ctx, h.project.ID, NewConversation{ManagerMessage: ManagerMessage{Text: "another"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.o.CreateFromDraft(h.ctx, other.ID, second, false); !errors.Is(err, ErrInvalid) {
		t.Fatalf("draft of another conversation: err = %v", err)
	}
	blank, err := h.st.CreateDraft(h.ctx, domain.TicketDraft{ConversationID: c.ID, Title: "t", Idea: "  "})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.o.CreateFromDraft(h.ctx, c.ID, blank.ID, true); err == nil {
		t.Fatal("an empty idea was created")
	}
	if d, _ := h.st.Draft(h.ctx, blank.ID); d.Error == "" || d.TicketID != 0 {
		t.Fatalf("failed draft = %+v", d)
	}
}

// A board check cannot draft, and its prompt does not mention drafts.
func TestBoardCheckCannotDraft(t *testing.T) {
	h := newHarness(t)
	h.newTicket(domain.Ticket{Title: "Dark mode", Status: domain.StatusFailed})
	h.o.saveCheckState(h.ctx, h.project.ID, checkState{Last: h.clock.Now().Add(-25 * time.Hour)})
	r := h.nextRun()
	if r.Info.Stage != domain.StageCheck {
		t.Fatalf("run = %+v, want a board check", r.Info)
	}
	if strings.Contains(r.Spec.SystemPrompt, "propose_ticket") {
		t.Fatal("the board check is told about propose_ticket")
	}
	if _, err := h.o.ToolProposeTicket(h.ctx, r.ID(), ProposedTicket{Title: "t", Idea: "i"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("propose_ticket on a check: err = %v", err)
	}
	h.newTicket(domain.Ticket{Title: "Export CSV"})
	stage := h.nextRun()
	if _, err := h.o.ToolProposeTicket(h.ctx, stage.ID(), ProposedTicket{Title: "t", Idea: "i"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("propose_ticket on a ticket run: err = %v", err)
	}
}

// linkOf returns draft id's link of kind to the given draft or ticket.
func linkOf(t *testing.T, h *harness, convID, id int64, kind domain.LinkKind) domain.DraftLink {
	t.Helper()
	d, err := h.o.draft(h.ctx, convID, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range d.Links {
		if l.Kind == kind {
			return l
		}
	}
	t.Fatalf("draft %d has no %s link: %+v", id, kind, d.Links)
	return domain.DraftLink{}
}

// "B after A": B shows it depends on draft A, A that it blocks B; B cannot
// be created first; once A is a ticket B links to it, and B created with
// Create & start waits for A's ticket.
func TestDraftDependsOnDraft(t *testing.T) {
	h := newHarness(t)
	c, r := draftReply(t, h)
	a := propose(t, h, r, ProposedTicket{Title: "Export API", Idea: "a"})
	b := propose(t, h, r, ProposedTicket{Title: "Export button", Idea: "b",
		Links: []domain.NewDraftLink{{Kind: domain.LinkDependsOn, Draft: a}}})
	r.Sess.Finish(agent.Event{})
	h.waitInactive(c.ID)
	if l := linkOf(t, h, c.ID, b, domain.LinkDependsOn); l.DraftID != a || l.Title != "Export API" {
		t.Fatalf("B's link = %+v", l)
	}
	if l := linkOf(t, h, c.ID, a, domain.LinkBlocks); l.DraftID != b || l.Title != "Export button" {
		t.Fatalf("A's link = %+v", l)
	}
	if _, err := h.o.CreateFromDraft(h.ctx, c.ID, b, true); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), `create "Export API" first`) {
		t.Fatalf("create B first: err = %v", err)
	}
	if n := boardCount(t, h); n != 0 || len(h.gh.issues) != 0 {
		t.Fatalf("drafts created %d tickets, %d issues", n, len(h.gh.issues))
	}
	ca, err := h.o.CreateFromDraft(h.ctx, c.ID, a, false)
	if err != nil {
		t.Fatal(err)
	}
	if l := linkOf(t, h, c.ID, b, domain.LinkDependsOn); l.DraftID != 0 || l.TicketID != ca.TicketID || l.Status != domain.StatusBacklog {
		t.Fatalf("B's link after A was created = %+v", l)
	}
	if links, _ := h.o.Links(h.ctx, ca.TicketID); len(links) != 0 {
		t.Fatalf("A's ticket has links before B exists: %+v", links)
	}
	cb, err := h.o.CreateFromDraft(h.ctx, c.ID, b, true)
	if err != nil {
		t.Fatal(err)
	}
	links, err := h.o.Links(h.ctx, cb.TicketID)
	if err != nil || len(links) != 1 || links[0].Kind != domain.LinkDependsOn || links[0].TicketID != ca.TicketID {
		t.Fatalf("B's ticket links = %+v, %v", links, err)
	}
	h.waitTicket(cb.TicketID, "held", func(t domain.Ticket) bool {
		return t.Status == domain.StatusReady && strings.HasPrefix(waitText(t), "waiting on #")
	})
	h.noRun(100 * time.Millisecond)
	ib := h.ticket(cb.TicketID).Issue
	var listed bool
	for _, cm := range h.gh.commentsOn(ib) {
		listed = listed || strings.Contains(cm.Body, "Depends on #")
	}
	if !listed {
		t.Fatalf("B's issue has no links comment: %+v", h.gh.commentsOn(ib))
	}
}

// A blocks link is turned around, a related link to an uncreated draft
// holds nothing back and is made by the second draft, and links to board
// tickets are created with the ticket.
func TestDraftBlocksAndRelatedLinks(t *testing.T) {
	h := newHarness(t)
	dep := h.newTicket(domain.Ticket{Title: "Schema", Status: domain.StatusBacklog})
	blocked := h.newTicket(domain.Ticket{Title: "Report", Status: domain.StatusBacklog})
	c, r := draftReply(t, h)
	a := propose(t, h, r, ProposedTicket{Title: "Core", Idea: "a", Links: []domain.NewDraftLink{
		{Kind: domain.LinkDependsOn, Ticket: dep.ID}, {Kind: domain.LinkBlocks, Ticket: blocked.ID},
	}})
	b := propose(t, h, r, ProposedTicket{Title: "Docs", Idea: "b", Links: []domain.NewDraftLink{
		{Kind: domain.LinkRelated, Draft: a},
	}})
	front := propose(t, h, r, ProposedTicket{Title: "Frontend", Idea: "f", Links: []domain.NewDraftLink{
		{Kind: domain.LinkBlocks, Draft: a},
	}})
	r.Sess.Finish(agent.Event{})
	h.waitInactive(c.ID)
	if l := linkOf(t, h, c.ID, a, domain.LinkDependsOn); l.TicketID != dep.ID || l.Title != "Schema" || l.Status != domain.StatusBacklog {
		t.Fatalf("A's dependency = %+v", l)
	}
	// Frontend blocks A: A waits for it.
	if _, err := h.o.CreateFromDraft(h.ctx, c.ID, a, false); err == nil || !strings.Contains(err.Error(), `create "Frontend" first`) {
		t.Fatalf("create A before Frontend: err = %v", err)
	}
	// Docs is only related: it goes first.
	cb, err := h.o.CreateFromDraft(h.ctx, c.ID, b, false)
	if err != nil {
		t.Fatal(err)
	}
	if links, _ := h.o.Links(h.ctx, cb.TicketID); len(links) != 0 {
		t.Fatalf("Docs has links before Core exists: %+v", links)
	}
	cf, err := h.o.CreateFromDraft(h.ctx, c.ID, front, false)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := h.o.CreateFromDraft(h.ctx, c.ID, a, false)
	if err != nil {
		t.Fatal(err)
	}
	got := map[domain.LinkKind][]int64{}
	links, _ := h.o.Links(h.ctx, ca.TicketID)
	for _, l := range links {
		got[l.Kind] = append(got[l.Kind], l.TicketID)
	}
	want := map[domain.LinkKind][]int64{
		domain.LinkDependsOn: {dep.ID, cf.TicketID}, domain.LinkBlocks: {blocked.ID}, domain.LinkRelated: {cb.TicketID},
	}
	for k, ids := range want {
		slices.Sort(got[k])
		slices.Sort(ids)
		if !slices.Equal(got[k], ids) {
			t.Fatalf("Core's links = %+v, want %+v", got, want)
		}
	}
	if bl, _ := h.o.Links(h.ctx, blocked.ID); len(bl) != 1 || bl[0].Kind != domain.LinkDependsOn || bl[0].TicketID != ca.TicketID {
		t.Fatalf("the blocked ticket's links = %+v", bl)
	}
}

// Loops are refused when proposed, naming the loop; a redone draft's
// links follow the new version.
func TestDraftLoopsAndRedo(t *testing.T) {
	h := newHarness(t)
	x := h.newTicket(domain.Ticket{Title: "X", Status: domain.StatusBacklog})
	y := h.newTicket(domain.Ticket{Title: "Y", Status: domain.StatusBacklog})
	if _, err := h.o.AddLink(h.ctx, x.ID, NewLink{To: y.ID, Kind: domain.LinkDependsOn}); err != nil {
		t.Fatal(err)
	}
	c, r := draftReply(t, h)
	// Depending on X while blocking Y: Y would wait on X's wait on Y.
	_, err := h.o.ToolProposeTicket(h.ctx, r.ID(), ProposedTicket{Title: "Loop", Idea: "l", Links: []domain.NewDraftLink{
		{Kind: domain.LinkDependsOn, Ticket: x.ID}, {Kind: domain.LinkBlocks, Ticket: y.ID},
	}})
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "dependency loop") || !strings.Contains(err.Error(), "this draft") {
		t.Fatalf("loop through the board: err = %v", err)
	}
	a := propose(t, h, r, ProposedTicket{Title: "A", Idea: "a"})
	b := propose(t, h, r, ProposedTicket{Title: "B", Idea: "b", Links: []domain.NewDraftLink{{Kind: domain.LinkDependsOn, Draft: a}}})
	_, err = h.o.ToolProposeTicket(h.ctx, r.ID(), ProposedTicket{Title: "A2", Idea: "a", Replaces: a,
		Links: []domain.NewDraftLink{{Kind: domain.LinkDependsOn, Draft: b}}})
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), `draft "B" already depends on this draft`) {
		t.Fatalf("loop between drafts: err = %v", err)
	}
	if _, err := h.o.ToolProposeTicket(h.ctx, r.ID(), ProposedTicket{Title: "A3", Idea: "a", Replaces: a,
		Links: []domain.NewDraftLink{{Kind: domain.LinkRelated, Draft: a}}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("link to the draft it redoes: err = %v", err)
	}
	for _, bad := range []domain.NewDraftLink{
		{Kind: domain.LinkDependsOn},
		{Kind: domain.LinkDependsOn, Ticket: x.ID, Draft: a},
		{Kind: "parent", Ticket: x.ID},
		{Kind: domain.LinkDependsOn, Ticket: 9999},
		{Kind: domain.LinkDependsOn, Draft: 9999},
		{Kind: domain.LinkDependsOn, Ticket: c.ID},
	} {
		if _, err := h.o.ToolProposeTicket(h.ctx, r.ID(), ProposedTicket{Title: "bad", Idea: "i",
			Links: []domain.NewDraftLink{bad}}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("link %+v: err = %v", bad, err)
		}
	}
	ds, _ := h.st.Drafts(h.ctx, c.ID)
	if len(ds) != 2 {
		t.Fatalf("refused drafts were saved: %+v", ds)
	}
	a2 := propose(t, h, r, ProposedTicket{Title: "A, redone", Idea: "a", Replaces: a})
	if l := linkOf(t, h, c.ID, b, domain.LinkDependsOn); l.DraftID != a2 || l.Title != "A, redone" {
		t.Fatalf("B's link after A was redone = %+v", l)
	}
	if l := linkOf(t, h, c.ID, a2, domain.LinkBlocks); l.DraftID != b {
		t.Fatalf("A2's link = %+v", l)
	}
	r.Sess.Finish(agent.Event{})
	h.waitInactive(c.ID)

	// The replayed conversation tells the Manager the links.
	if err := h.o.Ask(h.ctx, c.ID, ManagerMessage{Text: "and now?"}); err != nil {
		t.Fatal(err)
	}
	r2 := h.nextRun()
	if want := fmt.Sprintf("- draft %d: B (not created yet; depends on draft %d)", b, a2); !strings.Contains(r2.Spec.Prompt, want) {
		t.Fatalf("replayed prompt lacks %q:\n%s", want, r2.Spec.Prompt)
	}
}

// A draft linked to a ticket that was deleted creates nothing and says
// which link is gone.
func TestDraftLinkedToDeletedTicket(t *testing.T) {
	h := newHarness(t)
	gone := h.newTicket(domain.Ticket{Title: "Old work", Status: domain.StatusBacklog})
	c, r := draftReply(t, h)
	d := propose(t, h, r, ProposedTicket{Title: "New", Idea: "n", Links: []domain.NewDraftLink{{Kind: domain.LinkRelated, Ticket: gone.ID}}})
	r.Sess.Finish(agent.Event{})
	h.waitInactive(c.ID)
	if err := h.o.DeleteTicket(h.ctx, gone.ID); err != nil {
		t.Fatal(err)
	}
	// SQLite may hand the deleted ticket's id to the next one.
	h.newTicket(domain.Ticket{Title: "Unrelated", Status: domain.StatusBacklog})
	before := boardCount(t, h)
	got, err := h.o.CreateFromDraft(h.ctx, c.ID, d, false)
	if !errors.Is(err, ErrInvalid) || got.TicketID != 0 || boardCount(t, h) != before {
		t.Fatalf("create = %+v, %v; %d tickets, want %d", got, err, boardCount(t, h), before)
	}
	if !strings.Contains(got.Error, "Old work") || !strings.Contains(got.Error, "deleted") {
		t.Fatalf("draft error = %q", got.Error)
	}
	if l := linkOf(t, h, c.ID, d, domain.LinkRelated); !l.Deleted || l.Title != "Old work" {
		t.Fatalf("link = %+v", l)
	}
}
