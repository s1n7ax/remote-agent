package orchestrator

import (
	"maps"
	"strings"
	"testing"

	"github.com/s1n7ax/remote-agent/internal/agent"
	"github.com/s1n7ax/remote-agent/internal/domain"
)

// The working list holds every started ticket and job run of every project,
// running or paused, with its question-lane mark; queued tickets and Manager
// replies are not in it, and a run leaves it as soon as it ends.
func TestWorking(t *testing.T) {
	h := newHarness(t)
	h.runner.withProcess = true // pause signals a real process
	other, err := h.st.CreateProject(h.ctx, domain.Project{Name: "other", Repo: "acme/other", DefaultBranch: "main", Agent: domain.AgentFake})
	if err != nil {
		t.Fatal(err)
	}
	build := h.newTicket(domain.Ticket{Title: "Dark mode", Stage: domain.StageBuild})
	rb := h.nextRun()
	job, err := h.st.CreateTicket(h.ctx, domain.Ticket{ProjectID: other.ID, Kind: domain.KindJob, Title: "Nightly", Idea: "Nightly",
		Agent: domain.AgentFake, Status: domain.StatusReady, Stage: domain.StageJob})
	if err != nil {
		t.Fatal(err)
	}
	h.o.Kick()
	rj := h.nextRun()
	// Every slot is busy: an explore run takes the question lane, a build waits.
	lane := h.newTicket(domain.Ticket{Title: "New idea"})
	rl := h.nextRun()
	queued := h.newTicket(domain.Ticket{Title: "Waits", Stage: domain.StageBuild})
	c, err := h.o.StartConversation(h.ctx, h.project.ID, NewConversation{Text: "what's on the board?"})
	if err != nil {
		t.Fatal(err)
	}
	rm := h.nextRun()
	if err := h.o.Pause(h.ctx, build.ID); err != nil {
		t.Fatal(err)
	}

	type row struct {
		project string
		ticket  int64
		kind    domain.Kind
		stage   domain.Stage
		lane    bool
		status  domain.RunStatus
	}
	list := func() []row {
		t.Helper()
		ws, err := h.o.Working(h.ctx)
		if err != nil {
			t.Fatal(err)
		}
		var out []row
		for _, w := range ws {
			if w.Run.StartedAt == nil || w.Title != h.ticket(w.TicketID).Title {
				t.Fatalf("entry %+v lacks its start or title", w)
			}
			out = append(out, row{w.ProjectName, w.TicketID, w.Kind, w.Run.Stage, w.Lane, w.Run.Status})
		}
		return out
	}
	want := []row{
		{"demo", build.ID, domain.KindTicket, domain.StageBuild, false, domain.RunPaused},
		{"other", job.ID, domain.KindJob, domain.StageJob, false, domain.RunRunning},
		{"demo", lane.ID, domain.KindTicket, domain.StageExplore, true, domain.RunRunning},
	}
	got := list()
	if len(got) != len(want) {
		t.Fatalf("working = %+v, want %+v (queued %d, conversation %d left out)", got, want, queued.ID, c.ID)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("working[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}

	// Each entry carries a glance at its run's log: the first line of its
	// newest line that is neither a tool's output nor the user's message.
	eventually(t, "the lane run's start lines", func() bool {
		l, err := h.st.LastLine(h.ctx, rl.ID())
		return err == nil && l == "started in the question lane: every run slot is busy"
	})
	for _, ev := range []domain.RunEvent{
		{RunID: rb.ID(), Kind: domain.EventText, Text: "\n  Running the tests  \nthen the build"},
		{RunID: rb.ID(), Kind: domain.EventToolResult, Text: "ok"},
		{RunID: rb.ID(), Kind: domain.EventUser, Text: "hurry up"},
		{RunID: rj.ID(), Kind: domain.EventThinking, Text: strings.Repeat("é", lineRunes+1)},
	} {
		if _, err := h.st.AddEvent(h.ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := h.o.Working(h.ctx)
	if err != nil {
		t.Fatal(err)
	}
	lines := map[int64]string{}
	for _, w := range ws {
		lines[w.TicketID] = w.LastLine
	}
	if want := map[int64]string{
		build.ID: "Running the tests",
		job.ID:   strings.Repeat("é", lineRunes) + "…",
		lane.ID:  "started in the question lane: every run slot is busy",
	}; !maps.Equal(lines, want) {
		t.Fatalf("last lines = %v, want %v", lines, want)
	}

	// A run that ended is gone at once; the queued build takes its slot.
	rj.Sess.Finish(agent.Event{Summary: "done"})
	h.waitInactive(job.ID)
	if rq := h.nextRun(); rq.Info.TicketID != queued.ID {
		t.Fatalf("run %+v started, want the queued build", rq.Info)
	}
	got = list()
	if len(got) != 3 || got[0].ticket != build.ID || got[1].ticket != lane.ID || got[2].ticket != queued.ID {
		t.Fatalf("after the job ended: %+v", got)
	}
	if rj.Info.Stage != domain.StageJob || rm.Info.TicketID != c.ID {
		t.Fatalf("runs = %+v, %+v", rj.Info, rm.Info)
	}
}
