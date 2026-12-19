package orchestrator

import (
	"errors"
	"testing"
	"time"

	"github.com/s1n7ax/remote-agent/internal/agent"
	"github.com/s1n7ax/remote-agent/internal/domain"
)

func (h *harness) waitReason(id int64, want string) domain.Ticket {
	h.t.Helper()
	return h.waitTicket(id, "waiting: "+want, func(t domain.Ticket) bool {
		return t.Status == domain.StatusReady && waitText(t) == want
	})
}

func TestOrdinal(t *testing.T) {
	for n, want := range map[int]string{1: "1st", 2: "2nd", 3: "3rd", 4: "4th", 11: "11th", 12: "12th", 13: "13th", 21: "21st", 22: "22nd", 101: "101st", 111: "111th"} {
		if got := ordinal(n); got != want {
			t.Errorf("ordinal(%d) = %q, want %q", n, got, want)
		}
	}
}

// With every slot busy, each queued ticket says how many are busy and its
// place in line, question stages first; the one past a full question lane
// says so. The notes never move the ticket's updated time.
func TestWaitReasonFreeSlot(t *testing.T) {
	h := newHarness(t)
	h.busy()
	build := h.newTicket(domain.Ticket{Title: "Build", Stage: domain.StageBuild})
	h.newTicket(domain.Ticket{Title: "Explore 1", Stage: domain.StageExplore})
	h.laneRun(h.nextRun(), true)
	explore := h.newTicket(domain.Ticket{Title: "Explore 2", Stage: domain.StageExplore})

	got := h.waitReason(explore.ID, "waiting for a free run slot (2 of 2 busy; question lane full) · 1st in line")
	if got.QueuedAt == nil || !got.Wait.Since.Equal(*got.QueuedAt) {
		t.Fatalf("since = %v, want the queued time %v", got.Wait.Since, got.QueuedAt)
	}
	b := h.waitReason(build.ID, "waiting for a free run slot (2 of 2 busy) · 2nd in line")
	if !b.UpdatedAt.Equal(build.UpdatedAt) || !b.QueuedAt.Equal(*build.QueuedAt) {
		t.Fatalf("updated %v queued %v, want both unchanged from %v", b.UpdatedAt, b.QueuedAt, build.UpdatedAt)
	}
}

// A ticket waiting for the browser names the run that holds it; its note
// goes once its own run starts.
func TestWaitReasonBrowser(t *testing.T) {
	h := newHarness(t)
	a := h.newTicket(domain.Ticket{Title: "A", Stage: domain.StageVerify, Issue: 108})
	h.nextRun()
	b := h.newTicket(domain.Ticket{Title: "B", Stage: domain.StageVerify, Issue: 109})
	h.waitReason(b.ID, "waiting for the browser (#108 is verifying)")

	if err := h.o.Stop(h.ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	r := h.nextRun()
	if r.Info.TicketID != b.ID {
		t.Fatalf("run = %+v, want B's", r.Info)
	}
	if w := h.o.WaitFor(h.ticket(b.ID)); w != nil {
		t.Fatalf("started ticket still waits: %+v", w)
	}
	eventually(t, "B's wait reason is dropped", func() bool {
		h.o.mu.Lock()
		defer h.o.mu.Unlock()
		_, ok := h.o.waits[b.ID]
		return !ok
	})
}

// The browser's holder in another project is named with its project; a job
// is called a job, and a paused run says it is paused.
func TestWaitReasonBrowserHolder(t *testing.T) {
	h := newHarness(t)
	other, err := h.st.CreateProject(h.ctx, domain.Project{Name: "other", Repo: "acme/other", DefaultBranch: "main", Agent: domain.AgentFake})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.CreateTicket(h.ctx, domain.Ticket{ProjectID: other.ID, Kind: domain.KindTicket, Title: "Theirs", Idea: "Theirs",
		Status: domain.StatusReady, Stage: domain.StageVerify, Agent: domain.AgentFake, Issue: 5}); err != nil {
		t.Fatal(err)
	}
	h.o.Kick()
	held := h.nextRun()
	b := h.newTicket(domain.Ticket{Title: "B", Stage: domain.StageVerify, Issue: 9})
	h.waitReason(b.ID, "waiting for the browser (#5 in other is verifying)")

	if err := h.o.Stop(h.ctx, held.Info.TicketID); err != nil {
		t.Fatal(err)
	}
	h.waitInactive(held.Info.TicketID)
	// B takes the browser as it frees; let its run end, then queue it behind
	// a job.
	r := h.nextRun()
	if err := h.o.Stop(h.ctx, r.Info.TicketID); err != nil {
		t.Fatal(err)
	}
	h.waitInactive(r.Info.TicketID)

	job := h.newTicket(domain.Ticket{Kind: domain.KindJob, Title: "Nightly", Stage: domain.StageJob})
	h.nextRun()
	c := h.newTicket(domain.Ticket{Title: "C", Stage: domain.StageVerify, Issue: 10})
	h.waitReason(c.ID, `waiting for the browser (the job "Nightly" is running)`)

	ar := h.o.activeFor(job.ID)
	ar.mu.Lock()
	ar.paused = true
	ar.mu.Unlock()
	h.o.Kick()
	h.waitReason(c.ID, `waiting for the browser (the job "Nightly" is running, paused)`)
}

// While the server drains, every queued ticket, held or not, will start
// after the restart.
func TestWaitReasonDrain(t *testing.T) {
	h := newHarness(t)
	h.o.Drain(true)
	a := h.create("Add an export API", NewTicket{})
	b := h.create("Export button", NewTicket{DependsOn: []int64{a.ID}, Start: true})
	h.waitReason(b.ID, drainNote)
	h.o.Drain(false)
	h.waitReason(b.ID, "waiting on #1 (Add an export API)")
}

// Two tickets queued one after the other start in that order, however often
// their notes and rows changed meanwhile.
func TestQueueOrderSurvivesChanges(t *testing.T) {
	h := newHarness(t)
	builds := h.busy()
	first := h.newTicket(domain.Ticket{Title: "First", Stage: domain.StageBuild})
	second := h.newTicket(domain.Ticket{Title: "Second", Stage: domain.StageBuild})
	h.waitReason(second.ID, "waiting for a free run slot (2 of 2 busy) · 2nd in line")
	for i := 0; i < 3; i++ {
		h.o.Drain(true)
		h.waitReason(first.ID, drainNote)
		h.o.Drain(false)
		h.waitReason(first.ID, "waiting for a free run slot (2 of 2 busy) · 1st in line")
		// A write to the row (a title edit) used to move it to the back.
		time.Sleep(2 * time.Millisecond)
		if _, err := h.o.mutate(h.ctx, first.ID, func(t *domain.Ticket) { t.Title += "!" }); err != nil {
			t.Fatal(err)
		}
	}
	builds[0].Sess.Finish(agent.Event{Err: errors.New("boom")})
	if r := h.nextRun(); r.Info.TicketID != first.ID {
		t.Fatalf("run = %+v, want the first queued ticket", r.Info)
	}
}
