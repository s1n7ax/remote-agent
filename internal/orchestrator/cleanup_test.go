package orchestrator

import (
	"context"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/s1n7ax/sprintmind/internal/agent"
	"github.com/s1n7ax/sprintmind/internal/domain"
)

// plant gives a ticket id a clone and an agent home with a file in each.
func (h *harness) plant(id int64) {
	h.t.Helper()
	for _, sub := range []string{"work", "home"} {
		writeFile(h.t, filepath.Join(h.o.projectDir(h.project.ID), sub, fmt.Sprint(id), "f"), "x\n")
	}
}

// folders reports whether the ticket id's clone and agent home exist.
func (h *harness) folders(id int64) (work, home bool) {
	h.t.Helper()
	_, werr := os.Lstat(filepath.Join(h.o.projectDir(h.project.ID), "work", fmt.Sprint(id)))
	_, herr := os.Lstat(filepath.Join(h.o.projectDir(h.project.ID), "home", fmt.Sprint(id)))
	return werr == nil, herr == nil
}

func (h *harness) wantFolders(id int64, want bool, why string) {
	h.t.Helper()
	if w, hm := h.folders(id); w != want || hm != want {
		h.t.Fatalf("%s: ticket %d work=%v home=%v, want both %v", why, id, w, hm, want)
	}
}

// plantReadOnly gives a ticket id an agent home holding a Go module cache
// and a clone holding a folder copied out of the Nix store: directories
// without write permission, holding read-only files.
func (h *harness) plantReadOnly(id int64) {
	h.t.Helper()
	pdir := h.o.projectDir(h.project.ID)
	mod := filepath.Join(pdir, "home", fmt.Sprint(id), "go", "pkg", "mod")
	writeFile(h.t, filepath.Join(mod, "cache", "download", "golang.org", "x", "mod", "@v", "v0.20.0.zip"), "zip")
	writeFile(h.t, filepath.Join(mod, "golang.org", "x", "mod@v0.20.0", "module", "module.go"), "package module\n")
	readOnly(h.t, filepath.Join(mod, "golang.org", "x", "mod@v0.20.0"))
	result := filepath.Join(pdir, "work", fmt.Sprint(id), "result")
	writeFile(h.t, filepath.Join(result, "share", "doc", "README"), "x\n")
	readOnly(h.t, result)
}

// readOnly makes every directory under dir 0555 and every file 0444, as Go
// leaves a downloaded module and Nix a store path; symlinks are left alone.
// The test makes what is left writable again, so its temporary directories
// can be removed.
func readOnly(t *testing.T, dir string) {
	t.Helper()
	t.Cleanup(func() {
		_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				_ = os.Chmod(p, 0o755)
			}
			return nil
		})
	})
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.Type()&fs.ModeSymlink != 0:
			return nil
		case d.IsDir():
			return os.Chmod(p, 0o555)
		}
		return os.Chmod(p, 0o444)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// modes maps every path under dir to its mode.
func modes(t *testing.T, dir string) map[string]fs.FileMode {
	t.Helper()
	m := map[string]fs.FileMode{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		m[p] = fi.Mode()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func (h *harness) cleanDisk() {
	h.t.Helper()
	if err := h.o.cleanDisk(h.ctx); err != nil {
		h.t.Fatal(err)
	}
}

func withDiskFreed(f func()) harnessOpt {
	return func(_ *harness, o *Options) { o.DiskFreed = f }
}

func TestWontDoDeletesFolders(t *testing.T) {
	h := newHarness(t, withoutRun())
	tk := h.newTicket(domain.Ticket{Status: domain.StatusBacklog})
	h.plant(tk.ID)
	if _, err := h.o.WontDo(h.ctx, tk.ID, ""); err != nil {
		t.Fatal(err)
	}
	h.wantFolders(tk.ID, false, "after won't do")
}

// While its run is working, a won't-do ticket keeps its folders; they go
// once the run has ended.
func TestWontDoDuringRunDeletesAfterRunEnds(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{})
	r := h.nextRun()
	r.Sess.setStuck(true)
	if _, err := h.o.WontDo(h.ctx, tk.ID, ""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	h.wantFolders(tk.ID, true, "run still working")
	h.cleanDisk()
	h.wantFolders(tk.ID, true, "cleanup while the run works")
	r.Sess.Finish(agent.Event{Err: agent.ErrStopped})
	h.waitInactive(tk.ID)
	eventually(t, "folders deleted", func() bool { w, hm := h.folders(tk.ID); return !w && !hm })
}

// A reopened won't-do ticket whose folders were deleted starts from a fresh
// clone of its branch as last pushed.
func TestReopenAfterWontDoClonesPushedBranch(t *testing.T) {
	h := newHarness(t)
	h.o.Drain(true)
	tk := h.newTicket(domain.Ticket{Status: domain.StatusBacklog, Branch: "ra/1-x"})
	// The branch as pushed to GitHub.
	push := filepath.Join(t.TempDir(), "push")
	mustGit(t, "", "clone", "-q", h.gh.origin, push)
	mustGit(t, push, "checkout", "-q", "-b", "ra/1-x")
	commit(t, push, "pushed.txt", "pushed\n")
	mustGit(t, push, "push", "-q", "origin", "ra/1-x")
	h.plant(tk.ID)
	if _, err := h.o.WontDo(h.ctx, tk.ID, ""); err != nil {
		t.Fatal(err)
	}
	h.wantFolders(tk.ID, false, "after won't do")
	if _, err := h.o.Reopen(h.ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.o.StartTicket(h.ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	h.o.Drain(false)
	r := h.nextRun()
	if b, err := os.ReadFile(filepath.Join(r.Info.Workdir, "pushed.txt")); err != nil || string(b) != "pushed\n" {
		t.Fatalf("fresh clone lacks the pushed commit: %q %v", b, err)
	}
	if out := mustGit(t, r.Info.Workdir, "rev-parse", "--abbrev-ref", "HEAD"); strings.TrimSpace(out) != "ra/1-x" {
		t.Fatalf("clone on %q", out)
	}
	r.Sess.Finish(agent.Event{})
	h.waitInactive(tk.ID)
}

func TestCleanupDeletesFinishedTickets(t *testing.T) {
	var freed atomic.Int32
	h := newHarness(t, withoutRun(), withDiskFreed(func() { freed.Add(1) }))
	done := h.newTicket(domain.Ticket{Status: domain.StatusDone, Stage: domain.StageMerged})
	job := h.newTicket(domain.Ticket{Kind: domain.KindJob, Stage: domain.StageJob, Status: domain.StatusFailed})
	// Waiting for a usage limit to reset: it resumes its session.
	waitingJob := h.newTicket(domain.Ticket{Kind: domain.KindJob, Stage: domain.StageJob, Status: domain.StatusWaiting})
	failedNoPR := h.newTicket(domain.Ticket{Status: domain.StatusFailed, Stage: domain.StageBuild})
	open := h.gh.addPull(PullState{Branch: "ra/a"})
	failedOpen := h.newTicket(domain.Ticket{Status: domain.StatusFailed, Stage: domain.StageFix, PR: open})
	closed := h.gh.addPull(PullState{Branch: "ra/b", State: "closed"})
	failedClosed := h.newTicket(domain.Ticket{Status: domain.StatusFailed, Stage: domain.StageFix, PR: closed})
	backlogClosed := h.newTicket(domain.Ticket{Status: domain.StatusBacklog, Stage: domain.StageFix, PR: closed})
	conv := h.newTicket(domain.Ticket{Kind: domain.KindManager, Stage: domain.StageManager, Status: domain.StatusDone})
	working := h.newTicket(domain.Ticket{Status: domain.StatusDone})
	orphan := int64(9999)
	for _, id := range []int64{done.ID, job.ID, failedNoPR.ID, failedOpen.ID, failedClosed.ID, backlogClosed.ID, conv.ID, working.ID, orphan, waitingJob.ID} {
		h.plant(id)
	}
	repoFile := filepath.Join(h.o.repoDir(h.project.ID), "keep")
	writeFile(t, repoFile, "x\n")
	// A run (here faked) protects its ticket.
	h.o.mu.Lock()
	h.o.active[working.ID] = &activeRun{ticket: working}
	h.o.mu.Unlock()

	h.cleanDisk()
	for _, id := range []int64{done.ID, job.ID, failedClosed.ID, orphan} {
		h.wantFolders(id, false, "cleanup")
	}
	for _, id := range []int64{failedNoPR.ID, failedOpen.ID, backlogClosed.ID, conv.ID, working.ID, waitingJob.ID} {
		h.wantFolders(id, true, "cleanup")
	}
	if _, err := os.Stat(repoFile); err != nil {
		t.Fatalf("repo/ touched: %v", err)
	}
	if got := h.ticket(failedClosed.ID); got.Status != domain.StatusFailed {
		t.Fatalf("failed ticket with a closed PR moved to %s", got.Status)
	}
	if freed.Load() != 1 {
		t.Fatalf("disk refreshed %d times, want 1", freed.Load())
	}

	// Nothing left to delete: no refresh. The run ends: its folders go.
	h.cleanDisk()
	if freed.Load() != 1 {
		t.Fatalf("disk refreshed %d times after an empty cleanup, want 1", freed.Load())
	}
	h.o.mu.Lock()
	delete(h.o.active, working.ID)
	h.o.mu.Unlock()
	h.cleanDisk()
	h.wantFolders(working.ID, false, "after the run ended")
}

// A PR merged while the CI poller did not watch it (a failed ticket, a fix
// run waiting to start) moves the ticket to Done (merged) at the next
// cleanup and deletes its folders.
func TestCleanupFindsMergedPR(t *testing.T) {
	h := newHarness(t, withoutRun())
	var ids []int64
	for _, st := range []domain.Status{domain.StatusFailed, domain.StatusReady} {
		n := h.gh.addPull(PullState{Branch: "ra/x", State: "closed", Merged: true})
		tk := h.newTicket(domain.Ticket{Status: st, Stage: domain.StageFix, PR: n})
		h.plant(tk.ID)
		ids = append(ids, tk.ID)
	}
	h.cleanDisk()
	for _, id := range ids {
		if got := h.ticket(id); got.Status != domain.StatusDone || got.Stage != domain.StageMerged || got.StatusNote != "merged" {
			t.Fatalf("ticket %d = %s/%s %q", id, got.Status, got.Stage, got.StatusNote)
		}
		h.wantFolders(id, false, "merged")
	}
	if n := h.notes.count(domain.NotifyMerged); n != 2 {
		t.Fatalf("merged notifications = %d", n)
	}
}

// A run that starts for a ticket the cleanup found merged meanwhile is
// stopped, and the ticket stays in Done.
func TestRunStartingOnMergedTicketStops(t *testing.T) {
	h := newHarness(t)
	h.o.Drain(true)
	n := h.gh.addPull(PullState{Branch: "ra/x", State: "closed", Merged: true})
	tk := h.newTicket(domain.Ticket{Status: domain.StatusReady, Stage: domain.StageFix, PR: n, Branch: "ra/x"})
	stale := h.ticket(tk.ID)
	h.cleanDisk()
	// stale is a fix run with a PR: point it at a stage that does not read
	// the PR head, so the start reaches the ticket update.
	stale.Stage = domain.StageBuild
	if started, err := h.o.startRun(h.ctx, stale, userMessage{}, false); err != nil || !started {
		t.Fatalf("startRun = %v, %v", started, err)
	}
	r := <-h.runner.starts
	h.waitInactive(tk.ID)
	if !r.Sess.isEnded() {
		t.Fatal("the run of a merged ticket kept going")
	}
	if got := h.ticket(tk.ID); got.Status != domain.StatusDone || got.Stage != domain.StageMerged {
		t.Fatalf("ticket = %s/%s %q", got.Status, got.Stage, got.StatusNote)
	}
	eventually(t, "folders deleted", func() bool { w, hm := h.folders(tk.ID); return !w && !hm })
}

func TestCleanupDeletesOldMovedAsideFolders(t *testing.T) {
	h := newHarness(t, withoutRun())
	now := h.clock.Now()
	old, young := now.Add(-15*24*time.Hour), now.Add(-13*24*time.Hour)
	work := filepath.Join(h.o.projectDir(h.project.ID), "work")
	projects := h.cfg.Path("projects")
	paths := map[string]bool{ // path → kept
		filepath.Join(work, fmt.Sprintf("7.stale-%d", old.UnixNano())):       false,
		filepath.Join(work, fmt.Sprintf("8.stale-%d", young.UnixNano())):     true,
		filepath.Join(work, ".9.new-123"):                                    false,
		filepath.Join(work, ".10.new-456"):                                   true,
		filepath.Join(work, "notes"):                                         true,
		filepath.Join(projects, "5.legacy-"+old.Format("20060102T150405")):   false,
		filepath.Join(projects, "6.legacy-"+young.Format("20060102T150405")): true,
		filepath.Join(projects, "77.deleted-123"):                            false,
		filepath.Join(projects, "other"):                                     true,
	}
	for p := range paths {
		writeFile(t, filepath.Join(p, "f"), "x\n")
	}
	halfOld := now.Add(-25 * time.Hour)
	if err := os.Chtimes(filepath.Join(work, ".9.new-123"), halfOld, halfOld); err != nil {
		t.Fatal(err)
	}
	halfYoung := now.Add(-23 * time.Hour)
	if err := os.Chtimes(filepath.Join(work, ".10.new-456"), halfYoung, halfYoung); err != nil {
		t.Fatal(err)
	}
	h.cleanDisk()
	for p, kept := range paths {
		if _, err := os.Lstat(p); (err == nil) != kept {
			t.Errorf("%s: exists=%v, want %v", p, err == nil, kept)
		}
	}
}

// A symlink planted as a ticket folder is unlinked, not followed.
func TestCleanupDoesNotFollowSymlinks(t *testing.T) {
	h := newHarness(t, withoutRun())
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "precious"), "x\n")
	work := filepath.Join(h.o.projectDir(h.project.ID), "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(work, "4242")); err != nil {
		t.Fatal(err)
	}
	h.cleanDisk()
	if _, err := os.Lstat(filepath.Join(work, "4242")); err == nil {
		t.Fatal("symlink kept")
	}
	if _, err := os.Stat(filepath.Join(outside, "precious")); err != nil {
		t.Fatalf("followed the symlink: %v", err)
	}
}

// A finished ticket's folders holding read-only directories (Go's module
// cache, a copy out of the Nix store) are deleted completely by one pass. A
// failed ticket, an In review ticket and a Manager conversation keep theirs.
func TestCleanupDeletesReadOnlyFolders(t *testing.T) {
	h := newHarness(t, withoutRun())
	done := h.newTicket(domain.Ticket{Status: domain.StatusDone, Stage: domain.StageMerged})
	failed := h.newTicket(domain.Ticket{Status: domain.StatusFailed, Stage: domain.StageBuild})
	review := h.newTicket(domain.Ticket{Status: domain.StatusInReview, Stage: domain.StageCI, PR: h.gh.addPull(PullState{Branch: "ra/r"})})
	conv := h.newTicket(domain.Ticket{Kind: domain.KindManager, Stage: domain.StageManager, Status: domain.StatusDone})
	for _, id := range []int64{done.ID, failed.ID, review.ID, conv.ID} {
		h.plantReadOnly(id)
	}
	h.cleanDisk()
	h.wantFolders(done.ID, false, "Done ticket with read-only folders")
	pdir := h.o.projectDir(h.project.ID)
	for _, id := range []int64{failed.ID, review.ID, conv.ID} {
		h.wantFolders(id, true, "cleanup")
		for _, p := range []string{
			filepath.Join(pdir, "home", fmt.Sprint(id), "go", "pkg", "mod", "golang.org", "x", "mod@v0.20.0", "module", "module.go"),
			filepath.Join(pdir, "work", fmt.Sprint(id), "result", "share", "doc", "README"),
		} {
			if _, err := os.Stat(p); err != nil {
				t.Errorf("ticket %d lost %s: %v", id, p, err)
			}
		}
	}
}

// A link in a finished ticket's agent home to a read-only folder outside it
// is unlinked when the home is deleted; the folder and its permissions stay
// as they were.
func TestCleanupReadOnlyKeepsLinkedFolder(t *testing.T) {
	h := newHarness(t, withoutRun())
	tk := h.newTicket(domain.Ticket{Status: domain.StatusDone, Stage: domain.StageMerged})
	outside := filepath.Join(t.TempDir(), "outside")
	writeFile(t, filepath.Join(outside, "lib", "f"), "x\n")
	readOnly(t, outside)
	before := modes(t, outside)
	home := filepath.Join(h.o.projectDir(h.project.ID), "home", fmt.Sprint(tk.ID))
	mod := filepath.Join(home, "go", "pkg", "mod", "example.com", "m@v1.0.0")
	writeFile(t, filepath.Join(mod, "m.go"), "package m\n")
	// One link in a read-only folder, one beside it.
	for _, link := range []string{filepath.Join(mod, "outside"), filepath.Join(home, "outside")} {
		if err := os.Symlink(outside, link); err != nil {
			t.Fatal(err)
		}
	}
	readOnly(t, mod)
	h.cleanDisk()
	if _, err := os.Lstat(home); err == nil {
		t.Fatal("agent home kept")
	}
	if after := modes(t, outside); !maps.Equal(after, before) {
		t.Fatalf("the linked folder changed:\nbefore %v\nafter  %v", before, after)
	}
}

// A folder whose directories lack read and search permission is deleted
// too, the folder itself included.
func TestRemoveAllInUnreadableFolders(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "7", "a", "b", "f"), "x\n")
	for _, p := range []string{"7/a/b", "7/a", "7"} {
		if err := os.Chmod(filepath.Join(dir, p), 0); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, p := range []string{"7", "7/a", "7/a/b"} {
			_ = os.Chmod(filepath.Join(dir, p), 0o755)
		}
	})
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := removeAllIn(root, "7"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "7")); err == nil {
		t.Fatal("folder kept")
	}
}

// The cleanup runs when the orchestrator starts.
func TestCleanupRunsAtStart(t *testing.T) {
	var freed atomic.Int32
	h := newHarness(t, withoutRun(), withDiskFreed(func() { freed.Add(1) }), func(_ *harness, o *Options) { o.CleanupEvery = time.Hour })
	tk := h.newTicket(domain.Ticket{Status: domain.StatusDone})
	h.plant(tk.ID)
	ctx, cancel := context.WithCancel(h.ctx)
	done := make(chan error, 1)
	go func() { done <- h.o.Run(ctx) }()
	eventually(t, "folders deleted at start", func() bool { w, hm := h.folders(tk.ID); return !w && !hm })
	eventually(t, "disk refreshed", func() bool { return freed.Load() == 1 })
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// No preview starts while a ticket's folders are being deleted, and a
// running preview protects them.
func TestCleanupAndPreview(t *testing.T) {
	h := newHarness(t, withoutRun())
	tk := h.newTicket(domain.Ticket{Status: domain.StatusDone})
	h.plant(tk.ID)
	h.o.mu.Lock()
	h.o.cleaning[tk.ID] = true
	h.o.mu.Unlock()
	if _, err := h.o.startPreview(h.ctx, tk.ID, "b", "sleep 30", 1); err == nil {
		t.Fatal("preview started while deleting")
	}
	h.o.mu.Lock()
	delete(h.o.cleaning, tk.ID)
	h.o.mu.Unlock()
	if _, err := h.o.startPreview(h.ctx, tk.ID, "b", "sleep 30", 1); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.o.StopPreview)
	h.cleanDisk()
	h.wantFolders(tk.ID, true, "while previewed")
	h.o.StopPreview()
	h.cleanDisk()
	h.wantFolders(tk.ID, false, "after the preview stopped")
}
