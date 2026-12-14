package orchestrator

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/s1n7ax/remote-agent/internal/agent"
	"github.com/s1n7ax/remote-agent/internal/domain"
)

// busy fills every regular slot with build runs and returns them.
func (h *harness) busy() []*testRun {
	h.t.Helper()
	var runs []*testRun
	for i := 0; i < h.cfg.MaxParallelRuns; i++ {
		h.newTicket(domain.Ticket{Title: "Build", Stage: domain.StageBuild})
		runs = append(runs, h.nextRun())
	}
	return runs
}

// laneRun asserts r's ticket works in the question lane (or not), as the
// board shows it.
func (h *harness) laneRun(r *testRun, want bool) {
	h.t.Helper()
	t := h.ticket(r.Info.TicketID)
	if got := t.StatusNote == laneNote; got != want {
		h.t.Fatalf("ticket %d (%s) note = %q, want in the lane: %v", t.ID, t.Stage, t.StatusNote, want)
	}
	// The log line follows the ticket's save as working; give it a moment.
	logged := func() bool {
		evs, err := h.st.Events(h.ctx, r.ID(), 0, 100)
		if err != nil {
			h.t.Fatal(err)
		}
		for _, ev := range evs {
			if strings.Contains(ev.Text, "question lane") {
				return true
			}
		}
		return false
	}
	if want {
		eventually(h.t, "the run log to say it started in the question lane", logged)
	} else if time.Sleep(50 * time.Millisecond); logged() {
		h.t.Fatalf("run %d log mentions the question lane", r.ID())
	}
}

// With every slot busy with builds, an explore run starts in the question
// lane and gets its questions to the user while the builds still work.
func TestQuestionLaneStartsExploreWhileSlotsBusy(t *testing.T) {
	h := newHarness(t)
	builds := h.busy()
	tk := h.newTicket(domain.Ticket{Title: "New idea"})
	r := h.nextRun()
	if r.Info.TicketID != tk.ID || r.Info.Stage != domain.StageExplore {
		t.Fatalf("run = %+v, want the explore run", r.Info)
	}
	if got, want := h.o.ActiveRuns(), h.cfg.MaxParallelRuns+1; got != want {
		t.Fatalf("active runs = %d, want %d", got, want)
	}
	h.laneRun(r, true)
	for _, b := range builds {
		h.laneRun(b, false)
	}

	if _, err := h.o.ToolSubmitQuestions(h.ctx, r.ID(), requirementTree(), domain.PurposeRequirement); err != nil {
		t.Fatal(err)
	}
	r.Sess.Finish(agent.Event{Summary: "posted round 1"})
	if got := h.waitState(tk.ID, domain.StatusNeedsInput, domain.StageExplore); got.StatusNote != "" {
		t.Fatalf("note = %q in needs input; the lane ends with the run", got.StatusNote)
	}
	for _, b := range builds {
		if b.Sess.isEnded() || h.ticket(b.Info.TicketID).Status != domain.StatusWorking {
			t.Fatalf("build run %d stopped", b.ID())
		}
	}
}

// A design run takes the lane too; a follow-up rerun is a question stage
// the same way, since only the stage decides.
func TestQuestionLaneStartsDesign(t *testing.T) {
	h := newHarness(t)
	h.busy()
	tk := h.newTicket(domain.Ticket{Title: "Designed", Stage: domain.StageDesign})
	r := h.nextRun()
	if r.Info.TicketID != tk.ID || r.Info.Stage != domain.StageDesign {
		t.Fatalf("run = %+v, want the design run", r.Info)
	}
	h.laneRun(r, true)
}

// Builds, fixes and verifies never use the lane.
func TestQuestionLaneRefusesOtherStages(t *testing.T) {
	h := newHarness(t)
	builds := h.busy()
	waiting := []domain.Ticket{
		h.newTicket(domain.Ticket{Title: "Build", Stage: domain.StageBuild}),
		h.newTicket(domain.Ticket{Title: "Fix", Stage: domain.StageFix}),
		h.newTicket(domain.Ticket{Title: "Verify", Stage: domain.StageVerify, Status: domain.StatusReadyForTesting}),
	}
	h.noRun(150 * time.Millisecond)

	builds[0].Sess.Finish(agent.Event{Err: errors.New("boom")})
	r := h.nextRun()
	if r.Info.TicketID != waiting[0].ID {
		t.Fatalf("run = %+v, want the oldest waiting build", r.Info)
	}
	h.laneRun(r, false)
	h.noRun(150 * time.Millisecond)
}

// With the lane full, the next question stage waits for whichever frees
// first: a regular slot or the lane.
func TestQuestionLaneFullWaits(t *testing.T) {
	h := newHarness(t)
	builds := h.busy()
	h.newTicket(domain.Ticket{Title: "First"})
	lane := h.nextRun()
	h.laneRun(lane, true)

	second := h.newTicket(domain.Ticket{Title: "Second"})
	h.noRun(150 * time.Millisecond)
	if got := h.ticket(second.ID).Status; got != domain.StatusReady {
		t.Fatalf("second explore = %s, want ready", got)
	}

	// A regular slot frees: the second explore takes it, outside the lane.
	builds[0].Sess.Finish(agent.Event{Err: errors.New("boom")})
	r := h.nextRun()
	if r.Info.TicketID != second.ID {
		t.Fatalf("run = %+v, want the second explore", r.Info)
	}
	h.laneRun(r, false)

	// The lane frees: a third explore takes it.
	third := h.newTicket(domain.Ticket{Title: "Third"})
	h.noRun(150 * time.Millisecond)
	if _, err := h.o.ToolSubmitQuestions(h.ctx, lane.ID(), requirementTree(), domain.PurposeRequirement); err != nil {
		t.Fatal(err)
	}
	lane.Sess.Finish(agent.Event{Summary: "posted round 1"})
	r = h.nextRun()
	if r.Info.TicketID != third.ID {
		t.Fatalf("run = %+v, want the third explore", r.Info)
	}
	h.laneRun(r, true)
}

// When a regular slot is free, a newer question stage takes it ahead of an
// older build, and the lane stays empty.
func TestQuestionStagesGoFirst(t *testing.T) {
	h := newHarness(t)
	h.newTicket(domain.Ticket{Title: "Build 1", Stage: domain.StageBuild})
	h.nextRun()

	h.o.Drain(true)
	build := h.newTicket(domain.Ticket{Title: "Build 2", Stage: domain.StageBuild})
	time.Sleep(10 * time.Millisecond) // the build is the older one
	explore := h.newTicket(domain.Ticket{Title: "Explore"})
	h.o.Drain(false)

	r := h.nextRun()
	if r.Info.TicketID != explore.ID {
		t.Fatalf("run = %+v, want the explore first", r.Info)
	}
	h.laneRun(r, false)
	h.noRun(150 * time.Millisecond)
	if got := h.ticket(build.ID).Status; got != domain.StatusReady {
		t.Fatalf("build = %s, want it waiting in ready", got)
	}
}

// Lane size 0 turns the lane off.
func TestQuestionLaneOff(t *testing.T) {
	h := newHarness(t)
	if err := h.o.SetQuestionLane(h.ctx, 0); err != nil {
		t.Fatal(err)
	}
	h.busy()
	tk := h.newTicket(domain.Ticket{Title: "Explore"})
	h.noRun(150 * time.Millisecond)
	if got := h.ticket(tk.ID).Status; got != domain.StatusReady {
		t.Fatalf("explore = %s, want it waiting in ready", got)
	}
}

// The lane size set in Settings applies at once, is refused out of range,
// and a cut stops no working run.
func TestQuestionLaneFromSettings(t *testing.T) {
	h := newHarness(t)
	if n, err := h.o.QuestionLane(h.ctx); err != nil || n != 1 {
		t.Fatalf("lane = %d, %v; want 1 by default", n, err)
	}
	for _, bad := range []int{-1, QuestionLaneCap + 1} {
		if err := h.o.SetQuestionLane(h.ctx, bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("SetQuestionLane(%d) = %v, want ErrInvalid", bad, err)
		}
	}
	if n, _ := h.o.QuestionLane(h.ctx); n != 1 {
		t.Fatalf("lane = %d after refused values, want 1 kept", n)
	}

	h.busy()
	for _, title := range []string{"One", "Two", "Three"} {
		h.newTicket(domain.Ticket{Title: title})
	}
	lane := []*testRun{h.nextRun()}
	h.noRun(150 * time.Millisecond)

	if err := h.o.SetQuestionLane(h.ctx, 2); err != nil {
		t.Fatal(err)
	}
	lane = append(lane, h.nextRun())
	h.noRun(150 * time.Millisecond)

	if err := h.o.SetQuestionLane(h.ctx, 0); err != nil {
		t.Fatal(err)
	}
	h.noRun(150 * time.Millisecond)
	for _, r := range lane {
		if r.Sess.isEnded() || r.Ctx.Err() != nil {
			t.Fatalf("lane run %d stopped when the lane was cut", r.ID())
		}
		h.laneRun(r, true)
	}
	if got, want := h.o.ActiveRuns(), h.cfg.MaxParallelRuns+2; got != want {
		t.Fatalf("active runs = %d, want %d still working", got, want)
	}
}

// A held ticket stays held in the lane, and says what it waits on.
func TestQuestionLaneKeepsHolds(t *testing.T) {
	h := newHarness(t)
	h.busy()
	a := h.create("Add an export API", NewTicket{})
	b := h.create("Export button", NewTicket{DependsOn: []int64{a.ID}, Start: true})
	h.noRun(150 * time.Millisecond)
	if got := h.ticket(b.ID); got.Status != domain.StatusReady || !strings.HasPrefix(got.StatusNote, "waiting on #") {
		t.Fatalf("held ticket = %s %q, want ready and waiting on its dependency", got.Status, got.StatusNote)
	}
}

// While draining, nothing starts in the lane.
func TestQuestionLaneDraining(t *testing.T) {
	h := newHarness(t)
	h.busy()
	h.o.Drain(true)
	h.newTicket(domain.Ticket{Title: "Explore"})
	h.noRun(150 * time.Millisecond)
}
