package orchestrator

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/s1n7ax/sprintmind/internal/agent"
	"github.com/s1n7ax/sprintmind/internal/domain"
)

// songs is a planned wait with done of 2,000 songs, continuing after d
// (0: straight away).
func (h *harness) songs(done float64, d time.Duration) domain.PlannedWait {
	total := 2000.0
	w := domain.PlannedWait{Reason: "The daily quota is used up.", Done: done, Total: &total, Unit: "songs",
		Handover: "Results are in songs.json.\n\n## Next\n\nGo on with song 301."}
	if d > 0 {
		at := h.clock.Now().Add(d).Truncate(time.Second)
		w.ContinueAt = &at
	}
	return w
}

// plan asks for w in run r, which must be accepted, and ends the run.
func (h *harness) plan(r *testRun, w domain.PlannedWait) {
	h.t.Helper()
	if _, err := h.o.ToolContinueLater(h.ctx, r.ID(), w); err != nil {
		h.t.Fatalf("continue_later: %v", err)
	}
	r.Sess.Finish(agent.Event{Summary: "handed over"})
}

// inPlannedWait waits until the ticket is in a planned wait.
func (h *harness) inPlannedWait(id int64) domain.Ticket {
	h.t.Helper()
	return h.waitTicket(id, "in a planned wait", func(t domain.Ticket) bool { return t.Status == domain.StatusWaiting && t.InPlannedWait })
}

// Every stage and a job can be spread: the ticket waits without a slot, then
// the same stage runs in a new conversation with the note.
func TestPlannedWaitContinuesInANewConversation(t *testing.T) {
	for _, stage := range []domain.Stage{domain.StageExplore, domain.StageDesign, domain.StageBuild, domain.StageFix, domain.StageVerify, domain.StageJob} {
		t.Run(string(stage), func(t *testing.T) {
			h := newHarness(t)
			if _, err := h.st.CreateAccount(h.ctx, domain.Account{Label: "a", Priority: 1}, "token-a"); err != nil {
				t.Fatal(err)
			}
			in := domain.Ticket{Stage: stage, Agent: domain.AgentClaude}
			if stage == domain.StageJob {
				in.Kind, in.JobPrompt = domain.KindJob, "Check the songs"
			}
			tk := h.newTicket(in)
			r := h.nextRun()
			if !strings.Contains(r.Spec.Prompt, "- time limit: 120 minutes for this run") || strings.Contains(r.Spec.Prompt, "## Handover") {
				t.Fatalf("first prompt:\n%s", r.Spec.Prompt)
			}
			if !strings.Contains(r.Spec.SystemPrompt, "continue_later") {
				t.Fatal("the instructions do not mention continue_later")
			}
			r.Sess.Emit(agent.Event{SessionID: "sess-1"})
			writeFile(t, filepath.Join(r.Info.Workdir, "songs.json"), "[1]")
			w := h.songs(300, 20*time.Hour)
			h.plan(r, w)

			got := h.inPlannedWait(tk.ID)
			if got.Stage != stage || got.WaitUntil == nil || !got.WaitUntil.Equal(*w.ContinueAt) {
				t.Fatalf("waiting = %s until %v, want %s until %v", got.Stage, got.WaitUntil, stage, w.ContinueAt)
			}
			if p := got.PlannedWait; p.Progress() != "300 of 2,000 songs done" || p.Reason != w.Reason || p.Handover != w.Handover {
				t.Fatalf("planned wait = %+v", p)
			}
			if h.notes.count(domain.NotifyPlannedWait) != 1 || h.notes.count(domain.NotifyRunFailed) != 0 {
				t.Fatal("want one planned-wait notification and no failure")
			}
			h.waitInactive(tk.ID) // no slot, no browser
			h.clock.Advance(19 * time.Hour)
			h.noRun(50 * time.Millisecond)

			h.clock.Advance(time.Hour + time.Minute)
			r2 := h.nextRun()
			if r2.Info.Stage != stage || r2.Spec.Resume != "" {
				t.Fatalf("continued run = %s, resume %q; want %s in a new conversation", r2.Info.Stage, r2.Spec.Resume, stage)
			}
			for _, want := range []string{"## Handover", "300 of 2,000 songs done", w.Reason, "> Results are in songs.json.", "> ## Next", "resumed: planned wait"} {
				if !strings.Contains(r2.Spec.Prompt, want) {
					t.Errorf("continued prompt lacks %q:\n%s", want, r2.Spec.Prompt)
				}
			}
			if _, err := os.Stat(filepath.Join(r2.Info.Workdir, "songs.json")); err != nil {
				t.Errorf("the earlier run's file is gone: %v", err)
			}
			if got := h.ticket(tk.ID); got.InPlannedWait || got.PlannedWait == nil {
				t.Errorf("while continuing: in planned wait %v, note %v", got.InPlannedWait, got.PlannedWait)
			}
		})
	}
}

// A Pi run is spread the same way, and a verify in a planned wait leaves the
// browser to the next verify.
func TestPlannedWaitOnPiFreesTheBrowser(t *testing.T) {
	h := newHarness(t)
	a := h.newTicket(domain.Ticket{Title: "A", Stage: domain.StageVerify, Agent: domain.AgentPi})
	r := h.nextRun()
	b := h.newTicket(domain.Ticket{Title: "B", Stage: domain.StageVerify})
	h.noRun(50 * time.Millisecond)
	h.plan(r, h.songs(300, 20*time.Hour))
	h.inPlannedWait(a.ID)
	rb := h.nextRun()
	if rb.Info.TicketID != b.ID {
		t.Fatalf("run for ticket %d, want B's verify", rb.Info.TicketID)
	}
	rb.Sess.Finish(agent.Event{Err: errors.New("done with the browser")})
	h.waitState(b.ID, domain.StatusFailed, domain.StageVerify)
	h.clock.Advance(21 * time.Hour)
	if r := h.nextRun(); r.Info.TicketID != a.ID || !strings.Contains(r.Spec.Prompt, "## Handover") {
		t.Fatalf("ticket %d continued without its note:\n%s", r.Info.TicketID, r.Spec.Prompt)
	}
}

// Without a time the ticket goes straight back in the queue.
func TestPlannedWaitWithoutATime(t *testing.T) {
	h := newHarness(t)
	h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	h.plan(h.nextRun(), h.songs(300, 0))
	if r := h.nextRun(); !strings.Contains(r.Spec.Prompt, "## Handover") {
		t.Fatalf("no handover:\n%s", r.Spec.Prompt)
	}
}

func TestContinueLaterRefuses(t *testing.T) {
	h := newHarness(t)
	h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	r := h.nextRun()
	with := func(f func(*domain.PlannedWait)) domain.PlannedWait {
		w := h.songs(300, time.Hour)
		f(&w)
		return w
	}
	at := func(d time.Duration) func(*domain.PlannedWait) {
		return func(w *domain.PlannedWait) { v := h.clock.Now().Add(d); w.ContinueAt = &v }
	}
	few := 299.0
	for name, c := range map[string]struct {
		w    domain.PlannedWait
		want string
	}{
		"no reason":   {with(func(w *domain.PlannedWait) { w.Reason = " " }), "reason"},
		"no handover": {with(func(w *domain.PlannedWait) { w.Handover = "\n" }), "handover"},
		"negative":    {with(func(w *domain.PlannedWait) { w.Done = -1 }), "done"},
		"not a count": {with(func(w *domain.PlannedWait) { w.Done = math.NaN() }), "done"},
		"small total": {with(func(w *domain.PlannedWait) { w.Total = &few }), "total"},
		"past":        {with(at(-time.Minute)), "in the past"},
		"too far":     {with(at(31*24*time.Hour + time.Minute)), "31 days"},
	} {
		if _, err := h.o.ToolContinueLater(h.ctx, r.ID(), c.w); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want ErrInvalid naming %q", name, err, c.want)
		}
	}
	if _, err := h.o.ToolContinueLater(h.ctx, r.ID(), with(at(31*24*time.Hour))); err != nil {
		t.Fatalf("exactly 31 days: %v", err)
	}

	// Once accepted, the run can neither ask again nor deliver the stage.
	commit(t, r.Info.Workdir, "feature.txt", "v1\n")
	for name, f := range map[string]func() error{
		"continue_later": func() error { _, err := h.o.ToolContinueLater(h.ctx, r.ID(), h.songs(1, 0)); return err },
		"open_pr":        func() error { _, err := h.o.ToolOpenPR(h.ctx, r.ID(), "T", "B", true); return err },
		"submit_questions": func() error {
			_, err := h.o.ToolSubmitQuestions(h.ctx, r.ID(), requirementTree(), domain.PurposeFollowUp)
			return err
		},
	} {
		if err := f(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s after continue_later: err = %v, want ErrInvalid", name, err)
		}
	}
}

// A run that already delivered its stage has nothing to continue.
func TestContinueLaterRefusedAfterTheOutcome(t *testing.T) {
	h := newHarness(t)
	h.newTicket(domain.Ticket{Stage: domain.StageExplore})
	r := h.nextRun()
	if _, err := h.o.ToolSubmitQuestions(h.ctx, r.ID(), requirementTree(), domain.PurposeRequirement); err != nil {
		t.Fatal(err)
	}
	if _, err := h.o.ToolContinueLater(h.ctx, r.ID(), h.songs(1, 0)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("after a question round: %v", err)
	}

	b := newHarness(t)
	tk := b.newTicket(domain.Ticket{Stage: domain.StageBuild})
	r = b.nextRun()
	commit(t, r.Info.Workdir, "feature.txt", "v1\n")
	if _, err := b.o.ToolOpenPR(b.ctx, r.ID(), "T", "B", true); err != nil {
		t.Fatal(err)
	}
	if _, err := b.o.ToolContinueLater(b.ctx, r.ID(), b.songs(1, 0)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("after open_pr: %v", err)
	}
	r.Sess.Finish(agent.Event{})
	b.waitState(tk.ID, domain.StatusWaiting, domain.StageCI)
}

// However the run ends after asking, the planned wait happens.
func TestPlannedWaitSurvivesACutOffRun(t *testing.T) {
	for name, end := range map[string]func(h *harness, r *testRun){
		"error": func(_ *harness, r *testRun) { r.Sess.Finish(agent.Event{Err: errors.New("boom")}) },
		"usage limit": func(h *harness, r *testRun) {
			r.Sess.Emit(agent.Event{Limit: &agent.Limit{ResetsAt: h.clock.Now().Add(time.Hour)}})
		},
		"app stopping": func(h *harness, _ *testRun) { h.o.stopAll() },
		"time limit":   func(*harness, *testRun) {},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, func(_ *harness, o *Options) {
				if name == "time limit" {
					o.RunTimeout = time.Second
				}
			})
			if _, err := h.st.CreateAccount(h.ctx, domain.Account{Label: "a", Priority: 1}, "token-a"); err != nil {
				t.Fatal(err)
			}
			tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild, Agent: domain.AgentClaude})
			r := h.nextRun()
			w := h.songs(300, 20*time.Hour)
			if _, err := h.o.ToolContinueLater(h.ctx, r.ID(), w); err != nil {
				t.Fatal(err)
			}
			end(h, r)
			if got := h.inPlannedWait(tk.ID); !got.WaitUntil.Equal(*w.ContinueAt) {
				t.Fatalf("until %v, want %v", got.WaitUntil, w.ContinueAt)
			}
			if h.notes.count(domain.NotifyRunFailed) != 0 {
				t.Fatal("a failure notification")
			}
		})
	}
}

// The app died after the agent asked: at the next start the ticket goes into
// its planned wait, and the wait itself outlives a restart too.
func TestPlannedWaitSurvivesACrash(t *testing.T) {
	h := newHarness(t, withoutRun())
	tk := h.newTicket(domain.Ticket{Status: domain.StatusWorking, Stage: domain.StageBuild})
	start := h.clock.Now()
	run, err := h.st.CreateRun(h.ctx, domain.Run{TicketID: tk.ID, Stage: domain.StageBuild, Agent: domain.AgentFake, Status: domain.RunRunning, StartedAt: &start})
	if err != nil {
		t.Fatal(err)
	}
	w := h.songs(300, 20*time.Hour)
	w.TicketID, w.RunID, w.Stage = tk.ID, run.ID, domain.StageBuild
	if _, err := h.st.AddPlannedWait(h.ctx, w); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := h.o.recover(h.ctx); err != nil {
			t.Fatal(err)
		}
		got := h.ticket(tk.ID)
		if !got.InPlannedWait || got.Status != domain.StatusWaiting || !got.WaitUntil.Equal(*w.ContinueAt) || got.PlannedWait.Handover != w.Handover {
			t.Fatalf("after recover: %+v", got)
		}
	}
	h.clock.Advance(21 * time.Hour) // down past the time: it continues at once
	if err := h.o.releaseTimers(h.ctx); err != nil {
		t.Fatal(err)
	}
	if got := h.ticket(tk.ID); got.Status != domain.StatusReady || got.PlannedWait == nil {
		t.Fatalf("after its time: %s, %v", got.Status, got.PlannedWait)
	}
}

func TestContinueNow(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	r := h.nextRun()
	if _, err := h.o.ContinueNow(h.ctx, tk.ID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("while working: %v", err)
	}
	h.plan(r, h.songs(300, 20*time.Hour))
	h.inPlannedWait(tk.ID)
	h.waitInactive(tk.ID)
	if _, err := h.o.ContinueNow(h.ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	if r := h.nextRun(); !strings.Contains(r.Spec.Prompt, "## Handover") {
		t.Fatal("no handover after Continue now")
	}
}

// Stop during the wait, and Stop during the run that asked for one, both put
// the ticket in the backlog; Start goes on with the note.
func TestStopPlannedWait(t *testing.T) {
	for name, waiting := range map[string]bool{"waiting": true, "running": false} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild})
			r := h.nextRun()
			if waiting {
				h.plan(r, h.songs(300, 20*time.Hour))
				h.inPlannedWait(tk.ID)
				h.waitInactive(tk.ID)
			} else if _, err := h.o.ToolContinueLater(h.ctx, r.ID(), h.songs(300, 20*time.Hour)); err != nil {
				t.Fatal(err)
			}
			if err := h.o.Stop(h.ctx, tk.ID); err != nil {
				t.Fatal(err)
			}
			got := h.waitState(tk.ID, domain.StatusBacklog, domain.StageBuild)
			if got.InPlannedWait || got.WaitUntil != nil || got.PlannedWait == nil {
				t.Fatalf("stopped ticket = %+v", got)
			}
			h.waitInactive(tk.ID)
			h.clock.Advance(21 * time.Hour)
			h.noRun(50 * time.Millisecond)
			if _, err := h.o.StartTicket(h.ctx, tk.ID); err != nil {
				t.Fatal(err)
			}
			if r := h.nextRun(); !strings.Contains(r.Spec.Prompt, "## Handover") || r.Spec.Resume != "" {
				t.Fatalf("Start did not go on with the note in a new conversation (resume %q):\n%s", r.Spec.Resume, r.Spec.Prompt)
			}
		})
	}
}

// 300, 300, 300, 300 fails after the fourth run; Retry starts the count
// again, with the note.
func TestNoProgressFails(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	for i := range 4 {
		if i > 0 {
			h.inPlannedWait(tk.ID)
			h.waitInactive(tk.ID)
			h.clock.Advance(2 * time.Hour)
		}
		h.plan(h.nextRun(), h.songs(300, time.Hour))
	}
	got := h.waitState(tk.ID, domain.StatusFailed, domain.StageBuild)
	if !strings.Contains(got.StatusNote, "no progress in 3 runs") || h.notes.count(domain.NotifyRunFailed) != 1 {
		t.Fatalf("note %q, %d failure notifications", got.StatusNote, h.notes.count(domain.NotifyRunFailed))
	}
	h.waitInactive(tk.ID)
	if _, err := h.o.RetryTicket(h.ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	r := h.nextRun()
	if !strings.Contains(r.Spec.Prompt, "## Handover") {
		t.Fatal("Retry lost the note")
	}
	h.plan(r, h.songs(300, time.Hour))
	if got := h.inPlannedWait(tk.ID); got.NoProgressRuns != 1 {
		t.Fatalf("after Retry: %d runs without progress, want 1", got.NoProgressRuns)
	}
}

// A start on schedule counts as Start: the no-progress count starts again.
func TestScheduledStartResetsTheCount(t *testing.T) {
	h := newHarness(t, withoutRun())
	at := h.clock.Now().Add(-time.Minute)
	tk := h.newTicket(domain.Ticket{Status: domain.StatusBacklog, Stage: domain.StageBuild})
	run, err := h.st.CreateRun(h.ctx, domain.Run{TicketID: tk.ID, Stage: domain.StageBuild, Agent: domain.AgentFake, Status: domain.RunStopped})
	if err != nil {
		t.Fatal(err)
	}
	w := h.songs(300, 0)
	w.TicketID, w.RunID, w.Stage = tk.ID, run.ID, domain.StageBuild
	if w, err = h.st.AddPlannedWait(h.ctx, w); err != nil {
		t.Fatal(err)
	}
	if _, err := h.o.mutate(h.ctx, tk.ID, func(t *domain.Ticket) { t.PlannedWait, t.NoProgressRuns, t.StartAt = &w, 2, &at }); err != nil {
		t.Fatal(err)
	}
	if err := h.o.releaseTimers(h.ctx); err != nil {
		t.Fatal(err)
	}
	if got := h.ticket(tk.ID); got.Status != domain.StatusReady || got.NoProgressRuns != 0 || got.PlannedWait == nil {
		t.Fatalf("started = %s, %d runs without progress, note %v", got.Status, got.NoProgressRuns, got.PlannedWait)
	}
}

// 300, 300, 300, 301 keeps waiting, and Continue now also starts the count
// again.
func TestProgressResetsTheCount(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	for i, step := range []struct {
		done float64
		want int
	}{{300, 0}, {300, 1}, {300, 2}, {301, 0}, {301, 1}} {
		h.plan(h.nextRun(), h.songs(step.done, time.Hour))
		if got := h.inPlannedWait(tk.ID); got.NoProgressRuns != step.want {
			t.Fatalf("run %d: %d runs without progress, want %d", i+1, got.NoProgressRuns, step.want)
		}
		h.waitInactive(tk.ID)
		if i < 4 {
			h.clock.Advance(2 * time.Hour)
		}
	}
	if got, err := h.o.ContinueNow(h.ctx, tk.ID); err != nil || got.NoProgressRuns != 0 {
		t.Fatalf("Continue now: %d, %v", got.NoProgressRuns, err)
	}
}

// The loop guard fails a build after four runs with no new commit; planned
// waits do not count.
func TestLoopGuardIgnoresPlannedWaits(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	for i := range 6 {
		h.plan(h.nextRun(), h.songs(float64(100*(i+1)), time.Hour))
		if got := h.inPlannedWait(tk.ID); got.LoopRuns != 0 {
			t.Fatalf("run %d: the loop guard counts %d", i+1, got.LoopRuns)
		}
		h.waitInactive(tk.ID)
		h.clock.Advance(2 * time.Hour)
	}
	h.nextRun()
}

// A continued run that hits a usage limit waits for the reset as any other,
// not in a planned wait, and then resumes its own conversation.
func TestContinuedRunHitsAUsageLimit(t *testing.T) {
	h := newHarness(t)
	if _, err := h.st.CreateAccount(h.ctx, domain.Account{Label: "a", Priority: 1}, "token-a"); err != nil {
		t.Fatal(err)
	}
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild, Agent: domain.AgentClaude})
	h.plan(h.nextRun(), h.songs(300, 0))
	r := h.nextRun()
	r.Sess.Emit(agent.Event{SessionID: "sess-2"})
	writeFile(t, filepath.Join(r.Spec.ConfigDir, "projects", "proj", "sess-2.jsonl"), "{}\n")
	r.Sess.Emit(agent.Event{Limit: &agent.Limit{ResetsAt: h.clock.Now().Add(time.Hour)}})
	got := h.waitState(tk.ID, domain.StatusWaiting, domain.StageBuild)
	if got.InPlannedWait || !strings.Contains(got.StatusNote, "usage-limit reset") {
		t.Fatalf("in planned wait %v, note %q", got.InPlannedWait, got.StatusNote)
	}
	h.waitInactive(tk.ID)
	h.clock.Advance(2 * time.Hour)
	if r := h.nextRun(); r.Spec.Resume != "sess-2" || !strings.Contains(r.Spec.Prompt, "## Handover") {
		t.Fatalf("resume = %q, want sess-2 with the note", r.Spec.Resume)
	}
}

// The note belongs to its stage: the next stage starts without it.
func TestHandoverEndsWithItsStage(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	h.plan(h.nextRun(), h.songs(300, 0))
	r := h.nextRun()
	commit(t, r.Info.Workdir, "feature.txt", "v1\n")
	if _, err := h.o.ToolOpenPR(h.ctx, r.ID(), "T", "B", true); err != nil {
		t.Fatal(err)
	}
	r.Sess.Finish(agent.Event{})
	if got := h.waitState(tk.ID, domain.StatusWaiting, domain.StageCI); got.PlannedWait != nil {
		t.Fatalf("CI still has the build's note: %+v", got.PlannedWait)
	}
}

// Start on a stopped verify with a note goes on verifying, not back to CI.
func TestStartContinuesAStoppedVerify(t *testing.T) {
	tk := domain.Ticket{Stage: domain.StageVerify, Status: domain.StatusBacklog, PR: 7, PlannedWait: &domain.PlannedWait{Stage: domain.StageVerify}}
	if queueStart(&tk); tk.Stage != domain.StageVerify || tk.Status != domain.StatusReady {
		t.Fatalf("started = %s/%s, want verify/ready", tk.Stage, tk.Status)
	}
}

// A failed job with a note keeps its files until it is done.
func TestFailedJobKeepsItsFiles(t *testing.T) {
	note := &domain.PlannedWait{}
	for _, c := range []struct {
		t    domain.Ticket
		want bool
	}{
		{domain.Ticket{Kind: domain.KindJob, Status: domain.StatusFailed}, true},
		{domain.Ticket{Kind: domain.KindJob, Status: domain.StatusFailed, PlannedWait: note}, false},
		{domain.Ticket{Kind: domain.KindJob, Status: domain.StatusDone, PlannedWait: note}, true},
	} {
		if got := finished(c.t); got != c.want {
			t.Errorf("finished(%s, note %v) = %v", c.t.Status, c.t.PlannedWait != nil, got)
		}
	}

	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Kind: domain.KindJob, Stage: domain.StageJob, JobPrompt: "songs"})
	r := h.nextRun()
	writeFile(t, filepath.Join(r.Info.Workdir, "songs.json"), "[1]")
	h.plan(r, h.songs(300, 0))
	h.nextRun().Sess.Finish(agent.Event{Err: errors.New("boom")})
	h.waitState(tk.ID, domain.StatusFailed, domain.StageJob)
	h.waitInactive(tk.ID)
	h.cleanDisk()
	if _, err := h.o.RetryTicket(h.ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	r = h.nextRun()
	if _, err := os.Stat(filepath.Join(r.Info.Workdir, "songs.json")); err != nil {
		t.Fatalf("Retry lost the results: %v", err)
	}
	if !strings.Contains(r.Spec.Prompt, "## Handover") {
		t.Fatal("Retry lost the note")
	}
}

// A schedule skips its due times while its job with a planned wait is
// unfinished, and creates one job at the first due time after it ended.
func TestScheduleSkipsWhileItsJobGoesOn(t *testing.T) {
	h := newHarness(t, withoutRun())
	sc, err := h.st.CreateSchedule(h.ctx, domain.Schedule{ProjectID: h.project.ID, Name: "Songs", Cron: "0 9 * * *", Prompt: "songs", Agent: domain.AgentFake, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	jobs := func() []domain.Ticket {
		t.Helper()
		if err := h.o.fireSchedules(h.ctx); err != nil {
			t.Fatal(err)
		}
		ts, err := h.st.ProjectTickets(h.ctx, h.project.ID)
		if err != nil {
			t.Fatal(err)
		}
		var out []domain.Ticket
		for _, tk := range ts {
			if tk.Kind == domain.KindJob {
				out = append(out, tk)
			}
		}
		return out
	}
	set := func(id int64, st domain.Status) {
		t.Helper()
		if _, err := h.o.mutate(h.ctx, id, func(t *domain.Ticket) { t.Status = st }); err != nil {
			t.Fatal(err)
		}
	}
	jobs() // sets the next run
	h.clock.Advance(24 * time.Hour)
	js := jobs()
	if len(js) != 1 || js[0].ScheduleID != sc.ID {
		t.Fatalf("jobs = %+v", js)
	}
	first := js[0]

	// Without a planned wait an unfinished job skips nothing, as ever.
	h.clock.Advance(24 * time.Hour)
	if js = jobs(); len(js) != 2 {
		t.Fatalf("%d jobs, want 2", len(js))
	}
	for _, j := range js {
		if j.ID != first.ID {
			set(j.ID, domain.StatusDone)
		}
	}

	run, err := h.st.CreateRun(h.ctx, domain.Run{TicketID: first.ID, Stage: domain.StageJob, Agent: domain.AgentFake, Status: domain.RunSucceeded})
	if err != nil {
		t.Fatal(err)
	}
	w := h.songs(300, 48*time.Hour)
	w.TicketID, w.RunID, w.Stage = first.ID, run.ID, domain.StageJob
	if _, err := h.st.AddPlannedWait(h.ctx, w); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		h.clock.Advance(24 * time.Hour)
		if js = jobs(); len(js) != 2 {
			t.Fatalf("%d jobs while the first goes on, want 2", len(js))
		}
	}
	scs, err := h.st.Schedules(h.ctx, h.project.ID)
	if err != nil || scs[0].NextRunAt == nil || !scs[0].NextRunAt.After(h.clock.Now()) {
		t.Fatalf("next run = %v, %v; want a later time", scs[0].NextRunAt, err)
	}
	set(first.ID, domain.StatusDone)
	if js = jobs(); len(js) != 2 {
		t.Fatalf("%d jobs right after it ended, want 2: a skipped time is not made up", len(js))
	}
	h.clock.Advance(24 * time.Hour)
	if js = jobs(); len(js) != 3 {
		t.Fatalf("%d jobs at the next time, want 3", len(js))
	}
}

// The board check sees which tickets are in a planned wait, is told they are
// not stuck, and a ticket sitting in one does not wake it.
func TestBoardShowsPlannedWaits(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	w := h.songs(300, 72*time.Hour)
	h.plan(h.nextRun(), w)
	h.inPlannedWait(tk.ID)
	h.waitInactive(tk.ID)
	other := h.newTicket(domain.Ticket{Status: domain.StatusDone})
	if _, err := h.o.StartConversation(h.ctx, h.project.ID, NewConversation{ManagerMessage: ManagerMessage{Text: "what waits?"}}); err != nil {
		t.Fatal(err)
	}
	board, err := h.o.ToolBoard(h.ctx, h.nextRun().ID())
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range board.(map[string]any)["tickets"].([]BoardItem) {
		switch it.ID {
		case tk.ID:
			if it.PlannedWait == nil || it.PlannedWait.Progress != "300 of 2,000 songs done" || !it.PlannedWait.ContinuesAt.Equal(*w.ContinueAt) {
				t.Errorf("planned wait = %+v", it.PlannedWait)
			}
		case other.ID:
			if it.PlannedWait != nil {
				t.Errorf("a done ticket shows %+v", it.PlannedWait)
			}
		}
	}
	if !strings.Contains(checkInstructions, "planned wait") {
		t.Error("the board check is not told about planned waits")
	}

	before, err := h.o.fingerprint(h.ctx, h.project.ID)
	if err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(48 * time.Hour)
	if after, err := h.o.fingerprint(h.ctx, h.project.ID); err != nil || after != before {
		t.Fatalf("sitting in a planned wait changed the board's fingerprint (%v)", err)
	}
}
