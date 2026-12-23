package orchestrator

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/store"
)

// writes is every change the fake GitHub has seen, to prove none happened.
func (g *fakeGitHub) writes() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return fmt.Sprint(g.next, g.issues, g.issueState, len(g.pulls), g.bodies, g.comments, g.merges, g.markReady, g.pushes)
}

// rename gives the harness's repository a new name on GitHub.
func (h *harness) rename(to string) {
	h.gh.mu.Lock()
	defer h.gh.mu.Unlock()
	h.gh.renamed[h.project.Repo] = to
}

// setFailName makes the next RepoName calls fail with err (nil: succeed).
func (g *fakeGitHub) setFailName(err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.failName = err
}

// A project takes the new name of its repository also with CI watch off:
// open pages are told, and runs from then on use it.
func TestProjectFollowsARenamedRepository(t *testing.T) {
	h := newHarness(t)
	if h.project.CIWatch || h.project.Repo != "acme/demo" || h.project.Name != "demo" {
		t.Fatalf("the harness's project: %+v", h.project)
	}
	events, unsub := h.o.Bus().Subscribe()
	defer unsub()
	check := func(want string) {
		t.Helper()
		if err := h.o.watchDue(h.ctx); err != nil {
			t.Fatal(err)
		}
		p, err := h.st.Project(h.ctx, h.project.ID)
		if err != nil {
			t.Fatal(err)
		}
		if p.Repo != "acme/"+want || p.Name != want {
			t.Fatalf("project = %s (%s), want %s", p.Name, p.Repo, want)
		}
	}
	check("demo")
	select {
	case m := <-events:
		t.Fatalf("nothing changed, and the pages were told %+v", m)
	default:
	}

	// A check that fails changes nothing; the next one follows.
	h.rename("acme/sprint")
	h.gh.setFailName(errors.New("github: 502 bad gateway"))
	check("demo")
	h.gh.setFailName(nil)
	check("sprint")
	select {
	case m := <-events:
		if m.Type != "board" || m.ProjectID != h.project.ID {
			t.Fatalf("message = %+v", m)
		}
	default:
		t.Fatal("the open pages were not told")
	}

	h.newTicket(domain.Ticket{})
	r := h.nextRun()
	if !strings.Contains(r.Spec.Prompt, "- project: acme/sprint") {
		t.Errorf("the run's prompt lacks the new name:\n%s", r.Spec.Prompt)
	}
	h.gh.mu.Lock()
	defer h.gh.mu.Unlock()
	if n := len(h.gh.fetches); n == 0 || h.gh.fetches[n-1] != "acme/sprint" {
		t.Errorf("cloned or fetched %v, want the new name last", h.gh.fetches)
	}
}

// The loop itself checks a project with CI watch off.
func TestWatchLoopFollowsARenamedRepository(t *testing.T) {
	h := newHarness(t, func(_ *harness, o *Options) { o.CIWatchEvery = 10 * time.Millisecond })
	h.rename("acme/sprint")
	eventually(t, "the project to take the new name", func() bool {
		p, err := h.st.Project(h.ctx, h.project.ID)
		return err == nil && p.Repo == "acme/sprint"
	})
}

// A new name that another project has already is not taken.
func TestRenamedRepositoryOfAnotherProject(t *testing.T) {
	h := newHarness(t)
	other, err := h.st.CreateProject(h.ctx, domain.Project{Name: "sprint", Repo: "acme/sprint", DefaultBranch: "main", Agent: domain.AgentClaude})
	if err != nil {
		t.Fatal(err)
	}
	h.rename("acme/sprint")
	if err := h.o.watchDue(h.ctx); err != nil {
		t.Fatal(err)
	}
	for _, want := range []domain.Project{h.project, other} {
		if p, err := h.st.Project(h.ctx, want.ID); err != nil || p.Repo != want.Repo || p.Name != want.Name {
			t.Errorf("project = %+v, %v; want %s", p, err, want.Repo)
		}
	}
}

// Deleting a project with a working run stops the run, then removes the
// project's rows, files and folder; GitHub sees no change, every device is
// told, and the same repository added again starts empty.
func TestDeleteProject(t *testing.T) {
	h := newHarness(t)
	working := h.newTicket(domain.Ticket{})
	r := h.nextRun()
	backlog := h.newTicket(domain.Ticket{Status: domain.StatusBacklog, Title: "Later"})
	im := h.addImage(backlog.ID, pngBytes, "shot.png")
	upload := h.upload(pngBytes, "loose.png")
	h.newTicket(domain.Ticket{Kind: domain.KindManager, Stage: domain.StageManager, Status: domain.StatusDone})
	h.newTicket(domain.Ticket{Kind: domain.KindJob, Stage: domain.StageJob, Status: domain.StatusDone})
	if _, err := h.st.CreateSchedule(h.ctx, domain.Schedule{ProjectID: h.project.ID, Name: "nightly", Cron: "0 3 * * *", Prompt: "check"}); err != nil {
		t.Fatal(err)
	}
	if err := h.st.SetSetting(h.ctx, checkKey(h.project.ID), `{}`); err != nil {
		t.Fatal(err)
	}
	// An agent may plant a symlink out of its folder; deleting unlinks it.
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "keep"), "x")
	dir := h.o.projectDir(h.project.ID)
	if err := os.Symlink(outside, filepath.Join(dir, "home", "escape")); err != nil {
		t.Fatal(err)
	}
	// Read-only folders (Go's module cache) are deleted too.
	h.plantReadOnly(backlog.ID)

	sum, err := h.o.DeleteSummary(h.ctx, h.project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := (DeleteSummary{ProjectCounts: store.ProjectCounts{Tickets: 2, Jobs: 1, Schedules: 1, Conversations: 1}, WorkingRuns: 1}); sum != want {
		t.Fatalf("summary = %+v, want %+v", sum, want)
	}

	events, unsub := h.o.Bus().Subscribe()
	defer unsub()
	before := h.gh.writes()
	if err := h.o.DeleteProject(h.ctx, h.project.ID); err != nil {
		t.Fatal(err)
	}
	if !r.Sess.isEnded() || h.o.isActive(working.ID) {
		t.Fatal("the working run was not stopped")
	}
	if got := h.gh.writes(); got != before {
		t.Fatalf("GitHub changed while deleting:\nbefore %s\nafter  %s", before, got)
	}
	if _, err := h.st.Project(h.ctx, h.project.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("project: err = %v", err)
	}
	for _, id := range []int64{working.ID, backlog.ID} {
		if _, err := h.st.Ticket(h.ctx, id); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("ticket %d: err = %v", id, err)
		}
	}
	if _, err := h.st.Run(h.ctx, r.ID()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("run: err = %v", err)
	}
	if scs, _ := h.st.Schedules(h.ctx, h.project.ID); len(scs) != 0 {
		t.Fatalf("schedules left: %+v", scs)
	}
	if _, ok, _ := h.st.Setting(h.ctx, checkKey(h.project.ID)); ok {
		t.Fatal("board check state left")
	}
	for _, id := range []string{im.ArtifactID, upload} {
		if _, err := os.Stat(h.o.ArtifactPath(id)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("file %s left: %v", id, err)
		}
	}
	entries, _ := os.ReadDir(h.cfg.Path("projects"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), fmt.Sprint(h.project.ID)) {
			t.Fatalf("project folder left: %s", e.Name())
		}
	}
	if _, err := os.Stat(filepath.Join(outside, "keep")); err != nil {
		t.Fatalf("a file outside the project folder was removed: %v", err)
	}
	told := false
	for len(events) > 0 && !told {
		m := <-events
		told = m.Type == "projects" && m.ProjectID == h.project.ID
	}
	if !told {
		t.Fatal("no projects event published")
	}

	// The same repository again: a new, empty project, cloned afresh.
	p, err := h.st.CreateProject(h.ctx, domain.Project{Name: "demo", Repo: "acme/demo", DefaultBranch: "main", Agent: domain.AgentFake})
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := h.st.CountProject(h.ctx, p.ID); c != (store.ProjectCounts{}) {
		t.Fatalf("re-added project holds %+v", c)
	}
	if _, err := os.Stat(h.o.projectDir(p.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("re-added project finds a folder: %v", err)
	}
}

// A run that does not stop in time fails the delete, and nothing is deleted.
func TestDeleteProjectRunWontStop(t *testing.T) {
	defer func(d time.Duration) { projectStopTimeout = d }(projectStopTimeout)
	projectStopTimeout = 200 * time.Millisecond
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{})
	r := h.nextRun()
	r.Sess.setStuck(true)

	err := h.o.DeleteProject(h.ctx, h.project.ID)
	if !errors.Is(err, ErrBusy) || !strings.Contains(err.Error(), "nothing was deleted") {
		t.Fatalf("err = %v, want ErrBusy saying nothing was deleted", err)
	}
	if _, err := h.st.Ticket(h.ctx, tk.ID); err != nil {
		t.Fatalf("ticket deleted: %v", err)
	}
	if _, err := os.Stat(h.o.projectDir(h.project.ID)); err != nil {
		t.Fatalf("project folder gone: %v", err)
	}
	if h.o.isDeleting(h.project.ID) {
		t.Fatal("the project is still marked as being deleted")
	}
	r.Sess.setStuck(false)
	_ = r.Sess.Stop()
	h.waitInactive(tk.ID)
	if err := h.o.DeleteProject(h.ctx, h.project.ID); err != nil {
		t.Fatalf("retry: %v", err)
	}
}

// While a project is being deleted nothing new starts for it.
func TestDeletingProjectStartsNothing(t *testing.T) {
	h := newHarness(t)
	h.o.mu.Lock()
	h.o.deleting[h.project.ID] = true
	h.o.mu.Unlock()
	tk := h.newTicket(domain.Ticket{})
	h.noRun(200 * time.Millisecond)
	if _, err := h.o.CreateTicket(h.ctx, h.project.ID, NewTicket{Idea: "more"}); !errors.Is(err, ErrBusy) {
		t.Fatalf("create ticket: err = %v", err)
	}
	if got := h.ticket(tk.ID); got.Status != domain.StatusReady {
		t.Fatalf("held ticket = %s %q", got.Status, got.StatusNote)
	}
	h.o.mu.Lock()
	delete(h.o.deleting, h.project.ID)
	h.o.mu.Unlock()
	h.o.Kick()
	h.nextRun()
}

// A run still starting (cloning into the project's folder) holds the delete
// back until it is through, so it cannot recreate the folder afterwards.
func TestDeleteProjectWaitsForStartingRun(t *testing.T) {
	h := newHarness(t)
	h.newTicket(domain.Ticket{})
	h.nextRun()
	h.o.mu.Lock()
	h.o.launching[h.project.ID]++ // a second run inside startRun
	h.o.mu.Unlock()
	done := make(chan error, 1)
	go func() { done <- h.o.DeleteProject(h.ctx, h.project.ID) }()
	select {
	case err := <-done:
		t.Fatalf("delete finished while a run was starting: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if _, err := os.Stat(h.o.projectDir(h.project.ID)); err != nil {
		t.Fatalf("folder moved while a run was starting: %v", err)
	}
	h.o.mu.Lock()
	delete(h.o.launching, h.project.ID)
	h.o.mu.Unlock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(waitFor):
		t.Fatal("delete never finished")
	}
	if _, err := os.Stat(h.o.projectDir(h.project.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("folder left: %v", err)
	}
}
