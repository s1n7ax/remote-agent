package orchestrator

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/s1n7ax/remote-agent/internal/agent"
	"github.com/s1n7ax/remote-agent/internal/domain"
)

const (
	wfDaily  = int64(10) // scheduled
	wfCI     = int64(20) // push only
	wfOff    = int64(30) // disabled on GitHub
	runURL   = "https://github.test/acme/demo/actions/runs/"
	runEvent = "schedule"
)

// ciHarness is a harness whose project has CI watch on, with a scheduled
// workflow, a push-only one and a disabled one. Runs are drained unless
// run is set, so tickets stay in Ready.
func ciHarness(t *testing.T, run bool) *harness {
	t.Helper()
	h := newHarness(t)
	if !run {
		h.o.Drain(true)
	}
	h.project.CIWatch = true
	h.project.Model, h.project.Effort = "model-x", "high"
	if err := h.st.UpdateProject(h.ctx, h.project); err != nil {
		t.Fatal(err)
	}
	h.gh.mu.Lock()
	h.gh.workflows = []Workflow{
		{ID: wfDaily, Name: "daily", Path: ".github/workflows/daily.yml", State: "active"},
		{ID: wfCI, Name: "ci", Path: ".github/workflows/ci.yml", State: "active"},
		{ID: wfOff, Name: "old", Path: ".github/workflows/old.yml", State: "disabled_manually"},
	}
	h.gh.mu.Unlock()
	return h
}

// addRun puts a finished run of a workflow at the front of its runs.
func (h *harness) addRun(wf, id int64, event, conclusion string, jobs ...WorkflowJob) {
	h.gh.mu.Lock()
	defer h.gh.mu.Unlock()
	r := WorkflowRun{ID: id, Event: event, Conclusion: conclusion, HeadSHA: "sha" + itoa(id), URL: runURL + itoa(id)}
	h.gh.runs[wf] = append([]WorkflowRun{r}, h.gh.runs[wf]...)
	h.gh.jobs[id] = jobs
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// actionCount is how many GitHub Actions calls the fake answered.
func (g *fakeGitHub) actionCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.actionCalls
}

// watch runs one CI watch check of the harness's project.
func (h *harness) watch() {
	h.t.Helper()
	p, err := h.st.Project(h.ctx, h.project.ID)
	if err != nil {
		h.t.Fatal(err)
	}
	h.o.watchProject(h.ctx, p)
}

// ciTickets lists the project's CI-failure tickets, newest first.
func (h *harness) ciTickets() []domain.Ticket {
	h.t.Helper()
	ts, err := h.st.ProjectTickets(h.ctx, h.project.ID)
	if err != nil {
		h.t.Fatal(err)
	}
	var out []domain.Ticket
	for _, t := range ts {
		if t.FromCIWatch() {
			out = append(out, t)
		}
	}
	return out
}

func failedJob(id int64, name string) WorkflowJob {
	return WorkflowJob{ID: id, Name: name, Conclusion: "failure", URL: "https://github.test/job/" + name}
}

func TestCIWatchOffCreatesNothing(t *testing.T) {
	h := ciHarness(t, false)
	h.project.CIWatch = false
	if err := h.st.UpdateProject(h.ctx, h.project); err != nil {
		t.Fatal(err)
	}
	h.addRun(wfDaily, 5, runEvent, "failure", failedJob(1, "test"))
	if err := h.o.watchCI(h.ctx); err != nil {
		t.Fatal(err)
	}
	if n := len(h.ciTickets()); n != 0 {
		t.Fatalf("%d CI-failure tickets with CI watch off", n)
	}
	if calls := h.gh.actionCount(); calls != 0 {
		t.Fatalf("%d GitHub Actions calls with CI watch off", calls)
	}
}

func TestCIWatchOpensOneTicketPerFailure(t *testing.T) {
	h := ciHarness(t, false)
	h.addRun(wfDaily, 5, runEvent, "failure",
		failedJob(1, "test"), failedJob(2, "lint"),
		WorkflowJob{ID: 3, Name: "build", Conclusion: "timed_out", URL: "https://github.test/job/build"},
		WorkflowJob{ID: 4, Name: "docs", Conclusion: "success"})
	// watchCI checks a project with CI watch on that is due.
	if err := h.o.watchCI(h.ctx); err != nil {
		t.Fatal(err)
	}
	ts := h.ciTickets()
	if len(ts) != 1 {
		t.Fatalf("%d CI-failure tickets, want 1", len(ts))
	}
	tk := ts[0]
	if tk.Title != "daily" || tk.Status != domain.StatusReady || tk.Stage != domain.StageDesign || tk.CIWorkflowID != wfDaily {
		t.Fatalf("ticket = %+v", tk)
	}
	if tk.Agent != h.project.Agent || tk.Model != "model-x" || tk.Effort != "high" {
		t.Fatalf("ticket settings = %s %s %s, want the project's", tk.Agent, tk.Model, tk.Effort)
	}
	for _, want := range []string{runURL + "5", "test", "lint", "build", "log of test", "log of lint", "log of build"} {
		if !strings.Contains(tk.Idea, want) {
			t.Errorf("idea lacks %q:\n%s", want, tk.Idea)
		}
	}
	if strings.Contains(tk.Idea, "docs") {
		t.Errorf("idea lists a passing job:\n%s", tk.Idea)
	}
	if tk.Issue == 0 || !strings.Contains(h.gh.issues[tk.Issue], runURL+"5") || !strings.Contains(h.gh.issues[tk.Issue], "log of lint") {
		t.Fatalf("issue %d body = %q", tk.Issue, h.gh.issues[tk.Issue])
	}
	if n := h.notes.count(domain.NotifyCIFailure); n != 1 {
		t.Fatalf("%d CI-failure notifications, want 1", n)
	}

	// The same run, and a newer failure while the ticket is open, make no
	// second ticket; a failed ticket still counts as open.
	h.watch()
	h.addRun(wfDaily, 6, runEvent, "failure", failedJob(5, "test"))
	h.watch()
	if _, err := h.o.update(h.ctx, tk.ID, func(c *domain.Ticket) error { c.Status = domain.StatusFailed; return nil }); err != nil {
		t.Fatal(err)
	}
	h.addRun(wfDaily, 7, runEvent, "timed_out", failedJob(6, "test"))
	h.watch()
	if n := len(h.ciTickets()); n != 1 {
		t.Fatalf("%d CI-failure tickets while one is open, want 1", n)
	}
}

func TestCIWatchAfterTicketClosed(t *testing.T) {
	h := ciHarness(t, false)
	h.addRun(wfDaily, 5, runEvent, "failure", failedJob(1, "test"))
	h.watch()
	tk := h.ciTickets()[0]
	if _, err := h.o.WontDo(h.ctx, tk.ID, "not now"); err != nil {
		t.Fatal(err)
	}
	// The same failed run never makes another ticket.
	h.watch()
	if n := len(h.ciTickets()); n != 1 {
		t.Fatalf("%d tickets after won't do with no newer run, want 1", n)
	}
	// A newer failed run does.
	h.addRun(wfDaily, 8, runEvent, "failure", failedJob(2, "test"))
	h.watch()
	ts := h.ciTickets()
	if len(ts) != 2 || !strings.Contains(ts[0].Idea, runURL+"8") {
		t.Fatalf("tickets = %d, newest idea %q", len(ts), ts[0].Idea)
	}
	// A merged (done) ticket is closed too.
	if _, err := h.o.update(h.ctx, ts[0].ID, func(c *domain.Ticket) error {
		c.Status, c.Stage = domain.StatusDone, domain.StageMerged
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	h.watch()
	h.addRun(wfDaily, 9, runEvent, "failure", failedJob(3, "test"))
	h.watch()
	if n := len(h.ciTickets()); n != 3 {
		t.Fatalf("%d tickets after a merge and a newer failure, want 3", n)
	}
}

func TestCIWatchIgnoresCancelledAndSkipped(t *testing.T) {
	h := ciHarness(t, false)
	h.addRun(wfDaily, 3, runEvent, "cancelled")
	h.addRun(wfDaily, 4, runEvent, "skipped")
	h.addRun(wfDaily, 5, runEvent, "startup_failure")
	h.watch()
	if n := len(h.ciTickets()); n != 0 {
		t.Fatalf("%d tickets from cancelled and skipped runs", n)
	}
	// A cancelled run does not hide the success before it either.
	h.addRun(wfDaily, 6, runEvent, "success")
	h.addRun(wfDaily, 7, runEvent, "cancelled")
	h.watch()
	if n := len(h.ciTickets()); n != 0 {
		t.Fatalf("%d tickets", n)
	}
}

func TestCIWatchSwitches(t *testing.T) {
	h := ciHarness(t, false)
	// The push-only workflow is off by default; the disabled one is never
	// watched.
	h.addRun(wfCI, 5, "push", "failure", failedJob(1, "go"))
	h.addRun(wfOff, 6, runEvent, "failure", failedJob(2, "old"))
	h.watch()
	if n := len(h.ciTickets()); n != 0 {
		t.Fatalf("%d tickets from a switched-off workflow", n)
	}
	views, err := h.o.CIWorkflows(h.ctx, h.project.ID)
	if err != nil {
		t.Fatal(err)
	}
	// daily has no scheduled run yet, so it reads as not scheduled.
	if len(views) != 2 || views[0].ID != wfDaily || views[0].Scheduled || views[0].Watched || views[0].Custom ||
		views[1].ID != wfCI || views[1].Scheduled || views[1].Watched {
		t.Fatalf("views = %+v", views)
	}

	// Switched on, any failed run of it on the default branch counts.
	if err := h.o.SetCIWorkflow(h.ctx, h.project.ID, wfCI, true); err != nil {
		t.Fatal(err)
	}
	h.watch()
	ts := h.ciTickets()
	if len(ts) != 1 || ts[0].Title != "ci" {
		t.Fatalf("tickets = %+v", ts)
	}

	// A scheduled workflow switched off makes no ticket.
	if err := h.o.SetCIWorkflow(h.ctx, h.project.ID, wfDaily, false); err != nil {
		t.Fatal(err)
	}
	h.addRun(wfDaily, 7, runEvent, "failure", failedJob(3, "test"))
	h.watch()
	if n := len(h.ciTickets()); n != 1 {
		t.Fatalf("%d tickets after switching the scheduled workflow off, want 1", n)
	}
	views, err = h.o.CIWorkflows(h.ctx, h.project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !views[0].Scheduled || views[0].Watched || !views[0].Custom || !views[1].Watched || !views[1].Custom {
		t.Fatalf("views = %+v", views)
	}
}

func TestCIWatchScheduledWatchesOnlyScheduledRuns(t *testing.T) {
	h := ciHarness(t, false)
	h.addRun(wfDaily, 4, runEvent, "success")
	h.addRun(wfDaily, 5, "push", "failure", failedJob(1, "test"))
	h.watch()
	if n := len(h.ciTickets()); n != 0 {
		t.Fatalf("%d tickets from a push run of a scheduled workflow", n)
	}
}

func TestCIWatchClosesTicketWhenWorkflowPassesAgain(t *testing.T) {
	h := ciHarness(t, false)
	h.addRun(wfDaily, 5, runEvent, "failure", failedJob(1, "test"))
	h.watch()
	tk := h.ciTickets()[0]
	h.addRun(wfDaily, 6, runEvent, "success")
	h.watch()
	got := h.ticket(tk.ID)
	if !got.WontDo() || got.Status != domain.StatusDone || !strings.Contains(got.WontDoReason, "passed again") ||
		!strings.Contains(got.WontDoReason, runURL+"6") {
		t.Fatalf("ticket = status %s, won't do %v, reason %q", got.Status, got.WontDo(), got.WontDoReason)
	}
	if st := h.gh.issueStateOf(tk.Issue); st != "closed:not_planned" {
		t.Fatalf("issue state = %q", st)
	}
}

func TestCIWatchRerunGreenClosesTicket(t *testing.T) {
	h := ciHarness(t, false)
	h.addRun(wfDaily, 5, runEvent, "failure", failedJob(1, "test"))
	h.watch()
	tk := h.ciTickets()[0]
	h.gh.mu.Lock()
	h.gh.runs[wfDaily][0].Conclusion = "success" // re-run of run 5 passed
	h.gh.mu.Unlock()
	h.watch()
	if got := h.ticket(tk.ID); !got.WontDo() {
		t.Fatalf("ticket not closed after its run was re-run green: %+v", got)
	}
}

func TestCIWatchLeavesReopenedTicket(t *testing.T) {
	h := ciHarness(t, false)
	h.addRun(wfDaily, 5, runEvent, "failure", failedJob(1, "test"))
	h.watch()
	tk := h.ciTickets()[0]
	h.addRun(wfDaily, 6, runEvent, "success")
	h.watch()
	if !h.ticket(tk.ID).WontDo() {
		t.Fatal("ticket not closed after the workflow passed")
	}
	if _, err := h.o.Reopen(h.ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	h.watch()
	if got := h.ticket(tk.ID); got.WontDo() || got.Status != domain.StatusBacklog {
		t.Fatalf("a reopened ticket was closed again: status %s, won't do %v", got.Status, got.WontDo())
	}
}

func TestCIWatchKeepsStartedTicketWhenWorkflowPasses(t *testing.T) {
	h := ciHarness(t, false)
	h.addRun(wfDaily, 5, runEvent, "failure", failedJob(1, "test"))
	h.watch()
	tk := h.ciTickets()[0]
	if _, err := h.st.CreateRun(h.ctx, domain.Run{TicketID: tk.ID, Stage: domain.StageDesign, Agent: domain.AgentFake,
		Status: domain.RunSucceeded}); err != nil {
		t.Fatal(err)
	}
	h.addRun(wfDaily, 6, runEvent, "success")
	h.watch()
	if got := h.ticket(tk.ID); got.WontDo() || got.Status == domain.StatusDone {
		t.Fatalf("a started ticket was closed: %+v", got)
	}
}

func TestCIWatchGitHubErrorsCreateNothing(t *testing.T) {
	h := ciHarness(t, false)
	h.addRun(wfDaily, 5, runEvent, "failure", failedJob(1, "test"))
	h.gh.mu.Lock()
	h.gh.failActions = errors.New("github: 502 bad gateway")
	h.gh.mu.Unlock()
	h.watch()
	h.watch()
	if n := len(h.ciTickets()); n != 0 {
		t.Fatalf("%d tickets while GitHub fails", n)
	}
	ts, _ := h.st.ProjectTickets(h.ctx, h.project.ID)
	if len(ts) != 0 || h.notes.count(domain.NotifyCIFailure) != 0 {
		t.Fatalf("GitHub errors made %d tickets or a notification", len(ts))
	}
	h.gh.mu.Lock()
	h.gh.failActions = nil
	h.gh.mu.Unlock()
	h.watch()
	if n := len(h.ciTickets()); n != 1 {
		t.Fatalf("%d tickets once GitHub answers again, want 1", n)
	}
}

func TestCIWatchDueAndChanged(t *testing.T) {
	h := ciHarness(t, false)
	// The loop is off in tests (it started with a negative interval), so
	// nothing else reads this.
	h.o.ciWatchEvery = time.Hour
	h.addRun(wfDaily, 5, runEvent, "cancelled")
	if err := h.o.watchCI(h.ctx); err != nil {
		t.Fatal(err)
	}
	first := h.gh.actionCount()
	if err := h.o.watchCI(h.ctx); err != nil {
		t.Fatal(err)
	}
	second := h.gh.actionCount()
	if first == 0 || second != first {
		t.Fatalf("calls %d then %d: a project is checked once per interval", first, second)
	}
	h.o.CIWatchChanged(h.project.ID)
	if err := h.o.watchCI(h.ctx); err != nil {
		t.Fatal(err)
	}
	third := h.gh.actionCount()
	if third == second {
		t.Fatal("a changed project was not checked again")
	}
}

// A CI-failure ticket's design run gets the CI failure section, may not
// post requirement or design rounds, and goes to build after it submits
// the requirement.
func TestCIFailureTicketSkipsRounds(t *testing.T) {
	h := ciHarness(t, true)
	h.addRun(wfDaily, 5, runEvent, "failure", failedJob(1, "test"))
	h.watch()
	r := h.nextRun()
	tk := h.ticket(r.Info.TicketID)
	if !tk.FromCIWatch() || r.Info.Stage != domain.StageDesign {
		t.Fatalf("first run: ticket %+v stage %s", tk, r.Info.Stage)
	}
	for _, want := range []string{"- questions: only when stuck", "## CI failure", "## Idea", runURL + "5"} {
		if !strings.Contains(r.Spec.Prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, r.Spec.Prompt)
		}
	}
	tree := domain.QuestionTree{Title: "R", Questions: []domain.Question{{ID: "q", Kind: domain.QuestionText, Title: "Q?"}}}
	for _, p := range []domain.Purpose{domain.PurposeRequirement, domain.PurposeDesign} {
		if _, err := h.o.ToolSubmitQuestions(h.ctx, r.ID(), tree, p); !errors.Is(err, ErrInvalid) {
			t.Fatalf("submit_questions(%s) = %v, want refused", p, err)
		}
	}
	if err := h.o.ToolSubmitRequirement(h.ctx, r.ID(), "# Fix the daily workflow\n\n## Goal\n\nIt passes."); err != nil {
		t.Fatal(err)
	}
	if err := h.o.ToolStageDone(h.ctx, r.ID(), "requirement written"); err != nil {
		t.Fatal(err)
	}
	r.Sess.Finish(agent.Event{})
	b := h.nextRun()
	if b.Info.TicketID != tk.ID || b.Info.Stage != domain.StageBuild {
		t.Fatalf("next run = ticket %d stage %s, want build of %d", b.Info.TicketID, b.Info.Stage, tk.ID)
	}
	if !strings.Contains(b.Spec.Prompt, "there is no round 2") {
		t.Errorf("build prompt lacks the no-round-2 line:\n%s", b.Spec.Prompt)
	}
	if got := h.ticket(tk.ID); got.Title != "daily" {
		t.Errorf("title = %q, want the workflow's name kept", got.Title)
	}
	rds, err := h.st.Rounds(h.ctx, tk.ID)
	if err != nil || len(rds) != 0 {
		t.Fatalf("rounds = %d, %v; want none", len(rds), err)
	}
}

// A CI-failure design run that ends without the requirement is unfinished;
// a follow_up round is allowed.
func TestCIFailureDesignNeedsRequirement(t *testing.T) {
	h := ciHarness(t, true)
	h.addRun(wfDaily, 5, runEvent, "failure", failedJob(1, "test"))
	h.watch()
	r := h.nextRun()
	if err := h.o.ToolStageDone(h.ctx, r.ID(), "nothing"); err != nil {
		t.Fatal(err)
	}
	r.Sess.Finish(agent.Event{})
	again := h.nextRun()
	if !strings.Contains(again.Spec.Prompt, "submit_requirement") {
		t.Fatalf("continued run's prompt does not say what is missing:\n%s", again.Spec.Prompt)
	}
	tree := domain.QuestionTree{Title: "Stuck", Questions: []domain.Question{{ID: "q", Kind: domain.QuestionText, Title: "Which secret?"}}}
	if _, err := h.o.ToolSubmitQuestions(h.ctx, again.ID(), tree, domain.PurposeFollowUp); err != nil {
		t.Fatalf("follow_up refused: %v", err)
	}
	again.Sess.Finish(agent.Event{})
	h.waitState(again.Info.TicketID, domain.StatusNeedsInput, domain.StageDesign)
}
