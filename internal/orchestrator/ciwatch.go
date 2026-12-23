package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/store"
)

// CI watch: for each project with it on, the app itself (no agent) asks
// GitHub about every ciWatchEvery for the newest finished runs of the
// project's watched workflows on the default branch, and opens a CI-failure
// ticket when one failed. The app is reachable only over the tailnet (ADR
// 0006), so it polls instead of taking webhooks. The same pass lets every
// project, also with CI watch off, follow a renamed repository.

const (
	// defaultCIWatchEvery is how often each project is checked.
	defaultCIWatchEvery = 5 * time.Minute
	// ciRunsPerCheck is how many of a workflow's newest finished runs one
	// check reads, to look past cancelled and skipped runs.
	ciRunsPerCheck = 10
	// ciMaxJobs is how many failing jobs a ticket shows the log of, and
	// ciLogLines and ciLogBytes how much of each log's end.
	ciMaxJobs  = 5
	ciLogLines = 60
	ciLogBytes = 8 << 10
)

// conclusionFailed reports whether a run or job conclusion makes it a
// failure CI watch acts on.
func conclusionFailed(c string) bool { return c == "failure" || c == "timed_out" }

// decisiveRun returns the newest run that failed or succeeded; cancelled,
// skipped, neutral, startup_failure and the like change nothing.
func decisiveRun(runs []WorkflowRun) (WorkflowRun, bool) {
	for _, r := range runs {
		if r.Conclusion == "success" || conclusionFailed(r.Conclusion) {
			return r, true
		}
	}
	return WorkflowRun{}, false
}

// CIWorkflowView is one workflow in a project's CI watch settings.
type CIWorkflowView struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
	URL  string `json:"url,omitempty"`
	// Scheduled: GitHub has a scheduled run of it on the default branch.
	Scheduled bool `json:"scheduled"`
	// Watched is its switch: the user's, or the default (on when
	// scheduled). Custom says the user set it.
	Watched bool `json:"watched"`
	Custom  bool `json:"custom"`
}

// watched decides a workflow's switch: the user's when set, else on for a
// scheduled workflow.
func watched(rec store.CIWorkflow, scheduled bool) bool {
	if rec.Watch != nil {
		return *rec.Watch
	}
	return scheduled
}

// CIWorkflows lists a project's active workflows with their switches,
// reading them from GitHub now.
func (o *Orchestrator) CIWorkflows(ctx context.Context, projectID int64) ([]CIWorkflowView, error) {
	p, err := o.st.Project(ctx, projectID)
	if err != nil {
		return nil, err
	}
	wfs, err := o.gh.Workflows(ctx, p.Repo)
	if err != nil {
		return nil, fmt.Errorf("could not read the workflows from GitHub: %w", err)
	}
	recs, err := o.st.CIWorkflows(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	out := []CIWorkflowView{}
	for _, wf := range wfs {
		if wf.State != "active" {
			continue
		}
		sched, err := o.gh.WorkflowRuns(ctx, p.Repo, wf.ID, p.DefaultBranch, "schedule", 1)
		if err != nil {
			return nil, fmt.Errorf("could not read the runs of %s from GitHub: %w", workflowName(wf), err)
		}
		rec := recs[wf.ID]
		out = append(out, CIWorkflowView{ID: wf.ID, Name: workflowName(wf), Path: wf.Path, URL: wf.URL,
			Scheduled: len(sched) > 0, Watched: watched(rec, len(sched) > 0), Custom: rec.Watch != nil})
	}
	return out, nil
}

// SetCIWorkflow stores the user's switch for one workflow and checks the
// project again soon.
func (o *Orchestrator) SetCIWorkflow(ctx context.Context, projectID, workflowID int64, watch bool) error {
	if _, err := o.st.Project(ctx, projectID); err != nil {
		return err
	}
	if workflowID <= 0 {
		return invalid("bad workflow id")
	}
	if err := o.st.SetCIWorkflowWatch(ctx, projectID, workflowID, watch); err != nil {
		return err
	}
	o.CIWatchChanged(projectID)
	return nil
}

// CIWatchChanged makes the CI watch loop check a project on its next pass,
// after its settings changed.
func (o *Orchestrator) CIWatchChanged(projectID int64) {
	o.mu.Lock()
	delete(o.lastWatch, projectID)
	o.mu.Unlock()
	select {
	case o.ciKick <- struct{}{}:
	default:
	}
}

// watchLoop runs CI watch until ctx ends: a pass every minute and whenever
// a project's settings changed; each pass checks the projects that are due.
func (o *Orchestrator) watchLoop(ctx context.Context) {
	t := time.NewTicker(min(time.Minute, o.ciWatchEvery))
	defer t.Stop()
	for {
		if err := o.watchDue(ctx); err != nil && ctx.Err() == nil {
			o.log.Warn("CI watch pass failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-o.ciKick:
		}
	}
}

// watchDue checks every project that is due: whether its repository has a
// new name and, with CI watch on, its workflows.
func (o *Orchestrator) watchDue(ctx context.Context) error {
	ps, err := o.st.Projects(ctx)
	if err != nil {
		return err
	}
	now := o.now()
	for _, p := range ps {
		if o.isDeleting(p.ID) {
			continue
		}
		o.mu.Lock()
		due := now.Sub(o.lastWatch[p.ID]) >= o.ciWatchEvery
		if due {
			o.lastWatch[p.ID] = now
		}
		o.mu.Unlock()
		if due {
			if p = o.followRename(ctx, p); p.CIWatch {
				o.watchProject(ctx, p)
			}
		}
		if ctx.Err() != nil {
			return nil
		}
	}
	return nil
}

// watchProject checks a project's watched workflows once. A GitHub call
// that fails is logged and the workflow is checked again on the next pass:
// errors never open a ticket or tell the user.
func (o *Orchestrator) watchProject(ctx context.Context, p domain.Project) {
	wfs, err := o.gh.Workflows(ctx, p.Repo)
	if err != nil {
		o.log.Warn("CI watch: list workflows", "project", p.ID, "err", err)
		return
	}
	recs, err := o.st.CIWorkflows(ctx, p.ID)
	if err != nil {
		o.log.Error("CI watch: read records", "project", p.ID, "err", err)
		return
	}
	for _, wf := range wfs {
		if wf.State != "active" {
			continue
		}
		runs, err := o.gh.WorkflowRuns(ctx, p.Repo, wf.ID, p.DefaultBranch, "schedule", ciRunsPerCheck)
		if err != nil {
			o.log.Warn("CI watch: list scheduled runs", "project", p.ID, "workflow", wf.ID, "err", err)
			continue
		}
		scheduled := len(runs) > 0
		rec := recs[wf.ID]
		if !watched(rec, scheduled) {
			continue
		}
		if !scheduled {
			// A workflow with no schedule that the user switched on: every
			// run on the default branch counts, whatever started it.
			if runs, err = o.gh.WorkflowRuns(ctx, p.Repo, wf.ID, p.DefaultBranch, "", ciRunsPerCheck); err != nil {
				o.log.Warn("CI watch: list runs", "project", p.ID, "workflow", wf.ID, "err", err)
				continue
			}
		}
		if err := o.watchWorkflow(ctx, p, wf, rec, runs); err != nil {
			o.log.Warn("CI watch: workflow", "project", p.ID, "workflow", wf.ID, "err", err)
		}
	}
}

// watchWorkflow acts on a watched workflow's newest finished runs: a newer
// failure opens a ticket unless the workflow's last one is still open, and
// a success closes that ticket when no agent has started it.
func (o *Orchestrator) watchWorkflow(ctx context.Context, p domain.Project, wf Workflow, rec store.CIWorkflow, runs []WorkflowRun) error {
	run, ok := decisiveRun(runs)
	if !ok {
		return nil
	}
	open, err := o.openCITicket(ctx, rec)
	if err != nil {
		return err
	}
	if run.Conclusion == "success" {
		// The same run id counts: a failed run re-run green passed.
		if open != nil && run.ID >= rec.RunID {
			return o.closePassed(ctx, *open, run)
		}
		return nil
	}
	if open != nil || run.ID <= rec.RunID {
		return nil // one open ticket per workflow; a run is ticketed once
	}
	return o.openCIFailure(ctx, p, wf, run)
}

// openCITicket returns the workflow's last CI-failure ticket while it is
// open: not done (merged) and not closed as won't do. A failed ticket is
// open; a deleted one is not.
func (o *Orchestrator) openCITicket(ctx context.Context, rec store.CIWorkflow) (*domain.Ticket, error) {
	if rec.TicketID == 0 {
		return nil, nil
	}
	t, err := o.st.Ticket(ctx, rec.TicketID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if t.Status == domain.StatusDone {
		return nil, nil
	}
	return &t, nil
}

// errKeep refuses to close a CI-failure ticket an agent has started or the
// user moved.
var errKeep = errors.New("the ticket stays open")

// closePassed closes a CI-failure ticket as won't do after its workflow
// passed again, unless an agent has started it (then the user decides) or
// it is in Backlog: a ticket with no run gets there only by the user's
// Reopen or Stop, and the user's choice stands.
func (o *Orchestrator) closePassed(ctx context.Context, t domain.Ticket, run WorkflowRun) error {
	reason := "the workflow passed again: " + run.URL
	_, err := o.wontDo(ctx, t.ID, reason, func(c *domain.Ticket) error {
		if c.Status == domain.StatusBacklog {
			return errKeep
		}
		o.mu.Lock()
		busy := o.busyLocked(c.ID)
		o.mu.Unlock()
		if busy {
			return errKeep
		}
		runs, err := o.st.TicketRuns(ctx, c.ID)
		if err != nil {
			return err
		}
		if len(runs) > 0 {
			return errKeep
		}
		return nil
	})
	if errors.Is(err, errKeep) {
		return nil
	}
	if err == nil {
		o.log.Info("CI watch: closed a CI-failure ticket, its workflow passed again", "ticket", t.ID, "run", run.ID)
	}
	return err
}

// openCIFailure creates the CI-failure ticket for a failed run: in Ready at
// design (it has no requirement round to ask), with the project's agent,
// model and effort, a GitHub issue, and a push notification. Everything it
// needs from GitHub is read first, so a GitHub error opens nothing.
func (o *Orchestrator) openCIFailure(ctx context.Context, p domain.Project, wf Workflow, run WorkflowRun) error {
	jobs, err := o.gh.RunJobs(ctx, p.Repo, run.ID)
	if err != nil {
		return fmt.Errorf("list jobs of run %d: %w", run.ID, err)
	}
	var failing []WorkflowJob
	for _, j := range jobs {
		if conclusionFailed(j.Conclusion) {
			failing = append(failing, j)
		}
	}
	logs := map[int64]string{}
	for i, j := range failing {
		if i == ciMaxJobs {
			break
		}
		log, err := o.gh.FailedLogs(ctx, p.Repo, Check{ID: j.ID, Name: j.Name, URL: j.URL})
		if err != nil {
			return fmt.Errorf("log of job %d: %w", j.ID, err)
		}
		logs[j.ID] = logEnd(log)
	}
	if o.isDeleting(p.ID) {
		return nil
	}
	t, err := o.st.CreateCITicket(ctx, domain.Ticket{
		ProjectID: p.ID, Kind: domain.KindTicket, Title: titleFrom(workflowName(wf)),
		Idea:   ciIdea(wf, run, failing, logs),
		Status: domain.StatusBacklog, Stage: domain.StageDesign,
		Agent: p.Agent, Model: p.Model, Effort: p.Effort, SpendCapUSD: o.DefaultTicketCap(ctx),
		Origin: domain.OriginCIWatch, CIWorkflowID: wf.ID,
	}, run.ID)
	if err != nil {
		return err
	}
	// Created in the backlog and queued once its issue exists, as
	// CreateTicket does, so its first run always has the issue.
	note := "CI watch: " + workflowName(wf) + " failed"
	if n, err := o.gh.CreateIssue(ctx, p.Repo, t.Title, issueBody(t, 0)); err != nil {
		o.log.Warn("CI watch: create issue", "ticket", t.ID, "err", err)
		note = "could not create the GitHub issue: " + err.Error()
	} else {
		t.Issue = n
	}
	issue := t.Issue
	t, err = o.update(ctx, t.ID, func(c *domain.Ticket) error {
		if c.Status != domain.StatusBacklog || c.WontDo() {
			return errUnchanged // the user moved it meanwhile
		}
		c.Issue = issue
		c.StatusNote = note
		c.Status = domain.StatusReady
		return nil
	})
	if err != nil && !errors.Is(err, errUnchanged) {
		return err
	}
	o.log.Info("CI watch: opened a CI-failure ticket", "ticket", t.ID, "workflow", wf.ID, "run", run.ID)
	o.notify(ctx, domain.NotifyCIFailure, t, workflowName(wf)+" failed on "+p.DefaultBranch+"; a CI-failure ticket was created")
	o.bus.Publish(Message{Type: "board", ProjectID: p.ID})
	o.Kick()
	return nil
}

// workflowName is how a workflow is named to the user: its name, or its
// file when it has none.
func workflowName(wf Workflow) string {
	if s := strings.TrimSpace(wf.Name); s != "" {
		return s
	}
	return wf.Path
}

// logEnd keeps the last ciLogLines lines of a job log, at most ciLogBytes.
func logEnd(log string) string {
	lines := strings.Split(strings.TrimRight(log, "\n"), "\n")
	out := strings.Join(lines[max(0, len(lines)-ciLogLines):], "\n")
	if len(out) > ciLogBytes {
		out = out[len(out)-ciLogBytes:]
		if i := strings.IndexByte(out, '\n'); i >= 0 {
			out = out[i+1:]
		}
	}
	return out
}

// ciIdea is a CI-failure ticket's idea: the failed run, its failing jobs,
// and the end of each one's log. It is also the issue's body, which stays
// well under GitHub's size limit (ciMaxJobs logs of ciLogBytes).
func ciIdea(wf Workflow, run WorkflowRun, failing []WorkflowJob, logs map[int64]string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "CI watch found that the GitHub Actions workflow **%s** (`%s`) failed on the default branch.\n\n", workflowName(wf), wf.Path)
	fmt.Fprintf(&b, "- Run: %s (%s, started by %s)\n", run.URL, run.Conclusion, run.Event)
	if run.HeadSHA != "" {
		fmt.Fprintf(&b, "- Commit: %s\n", run.HeadSHA)
	}
	if len(failing) == 0 {
		b.WriteString("- Failing jobs: GitHub listed none; open the run for details.\n")
	} else {
		fmt.Fprintf(&b, "- Failing jobs (%d):\n", len(failing))
		for _, j := range failing {
			fmt.Fprintf(&b, "  - %s (%s) %s\n", j.Name, j.Conclusion, j.URL)
		}
	}
	b.WriteString("\nFind the cause and fix it, so the workflow passes again.\n")
	for i, j := range failing {
		if i == ciMaxJobs {
			fmt.Fprintf(&b, "\n_%d more failing jobs; their logs are on the run's page._\n", len(failing)-ciMaxJobs)
			break
		}
		fmt.Fprintf(&b, "\n### End of the log of %s\n\n", j.Name)
		fence := "```"
		for strings.Contains(logs[j.ID], fence) {
			fence += "`"
		}
		fmt.Fprintf(&b, "%stext\n%s\n%s\n", fence, logs[j.ID], fence)
	}
	return strings.TrimRight(b.String(), "\n")
}
