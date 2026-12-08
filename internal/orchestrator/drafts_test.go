package orchestrator

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/s1n7ax/remote-agent/internal/agent"
	"github.com/s1n7ax/remote-agent/internal/domain"
	"github.com/s1n7ax/remote-agent/internal/store"
)

// draftReply starts a conversation and returns its running reply.
func draftReply(t *testing.T, h *harness) (domain.Ticket, *testRun) {
	t.Helper()
	c, err := h.o.StartConversation(h.ctx, h.project.ID, NewConversation{Text: "make a ticket to fix the flaky e2e test"})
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
	if err := h.o.Ask(h.ctx, c.ID, "redo it"); err != nil {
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
	other, err := h.o.StartConversation(h.ctx, h.project.ID, NewConversation{Text: "another"})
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
