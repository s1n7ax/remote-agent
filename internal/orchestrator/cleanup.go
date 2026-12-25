package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/store"
)

// Disk cleanup. A ticket's clone (work/<ticket>) and agent home
// (home/<ticket>) are deleted when the ticket no longer needs them: at the
// event (merged, won't do, job ended), and by a cleanup pass that runs at
// start-up and then every hour, which catches what the events missed (a
// failed delete, a PR merged or closed while nobody watched it, folders left
// from before this existed).
const (
	// defaultCleanupEvery is how often the cleanup pass runs.
	defaultCleanupEvery = time.Hour
	// asideMaxAge is how long a folder the app moved aside (.stale-,
	// .legacy-) is kept, for rescuing work that was never pushed.
	asideMaxAge = 14 * 24 * time.Hour
	// halfCloneMaxAge is how long a half-made clone (.<n>.new-*) is kept;
	// a clone that is still being made is minutes old.
	halfCloneMaxAge = 24 * time.Hour
)

var (
	ticketDirRe = regexp.MustCompile(`^[0-9]+$`)
	staleRe     = regexp.MustCompile(`^[0-9]+\.stale-([0-9]+)$`)
	halfCloneRe = regexp.MustCompile(`^\.[0-9]+\.new-`)
	legacyRe    = regexp.MustCompile(`^[0-9]+\.legacy-([0-9]{8}T[0-9]{6})$`)
	deletedRe   = regexp.MustCompile(`^([0-9]+)\.deleted-[0-9]+$`)
)

// cleanLoop runs the cleanup pass at once and then every o.cleanupEvery,
// until ctx ends. It has its own goroutine: deleting gigabytes must not hold
// up the scheduler.
func (o *Orchestrator) cleanLoop(ctx context.Context) {
	t := time.NewTicker(o.cleanupEvery)
	defer t.Stop()
	for {
		if err := o.cleanDisk(ctx); err != nil && ctx.Err() == nil {
			o.log.Error("disk cleanup failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// cleanDisk is one cleanup pass. A delete that fails is logged and tried
// again by the next pass. When anything was deleted, the disk reading is
// refreshed.
func (o *Orchestrator) cleanDisk(ctx context.Context) error {
	freed, err := o.settleUnwatchedPulls(ctx)
	if err != nil {
		return err
	}
	ps, err := o.st.Projects(ctx)
	if err != nil {
		return err
	}
	for _, p := range ps {
		if ctx.Err() != nil {
			return nil
		}
		if o.isDeleting(p.ID) {
			continue
		}
		if o.cleanProject(ctx, p.ID) {
			freed = true
		}
	}
	if o.cleanAside(ctx) {
		freed = true
	}
	if freed && o.diskFreed != nil {
		o.diskFreed()
	}
	return nil
}

// settleUnwatchedPulls reads, once per pass, the PR of every ticket that is
// not done and that the CI poller does not watch (it watches only Waiting at
// CI and In review). A merged PR moves the ticket to Done (merged) and
// deletes its folders; a PR closed without merging deletes a failed ticket's
// folders, and the ticket stays failed. A ticket a run is working on is left
// for the next pass.
func (o *Orchestrator) settleUnwatchedPulls(ctx context.Context) (freed bool, err error) {
	ts, err := o.st.TicketsByStatus(ctx, domain.StatusBacklog, domain.StatusNeedsInput, domain.StatusReady,
		domain.StatusWorking, domain.StatusWaiting, domain.StatusFailed)
	if err != nil {
		return false, err
	}
	for _, t := range ts {
		if ctx.Err() != nil {
			return freed, nil
		}
		if t.Kind != domain.KindTicket || t.PR == 0 || ciWatched(t) || o.inUse(t.ID) {
			continue
		}
		p, err := o.st.Project(ctx, t.ProjectID)
		if err != nil {
			return freed, err
		}
		pr, err := o.gh.Pull(ctx, p.Repo, t.PR)
		if err != nil {
			o.log.Warn("cleanup: read PR", "ticket", t.ID, "pr", t.PR, "err", err)
			continue
		}
		switch {
		case pr.Merged:
			cur, err := o.update(ctx, t.ID, func(c *domain.Ticket) error {
				// Decided on the current row: the PR was read over the network.
				if c.PR != t.PR || c.Status == domain.StatusDone || ciWatched(*c) || o.inUse(c.ID) {
					return errUnchanged
				}
				c.Status, c.Stage = domain.StatusDone, domain.StageMerged
				c.StatusNote = "merged"
				c.StartAt, c.WaitUntil = nil, nil
				return nil
			})
			if errors.Is(err, errUnchanged) || errors.Is(err, store.ErrNotFound) {
				continue
			}
			if err != nil {
				return freed, err
			}
			o.notify(ctx, domain.NotifyMerged, cur, "PR merged")
			if o.freeWorkspace(ctx, cur) {
				freed = true
			}
		case pr.State == "closed" && t.Status == domain.StatusFailed:
			// Still failed, or a Retry since the list was read keeps them.
			cur, err := o.st.Ticket(ctx, t.ID)
			if err == nil && cur.Status == domain.StatusFailed && cur.PR == t.PR && o.freeWorkspace(ctx, cur) {
				freed = true
			}
		}
	}
	return freed, nil
}

// ciWatched reports whether the CI poller watches t's PR.
func ciWatched(t domain.Ticket) bool {
	return (t.Status == domain.StatusWaiting && t.Stage == domain.StageCI) || t.Status == domain.StatusInReview
}

// cleanProject deletes, under one project's work/ and home/, the folders of
// tickets that no longer need them, moved-aside clones older than
// asideMaxAge, and half-made clones older than halfCloneMaxAge. Anything
// else there is left alone: the app did not make it.
func (o *Orchestrator) cleanProject(ctx context.Context, projectID int64) (freed bool) {
	pdir := o.projectDir(projectID)
	now := o.now()
	ids := map[int64]bool{}
	for _, sub := range []string{"work", "home"} {
		dir := filepath.Join(pdir, sub)
		entries, err := os.ReadDir(dir)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				o.log.Warn("cleanup: list folders", "dir", dir, "err", err)
			}
			continue
		}
		for _, e := range entries {
			name := e.Name()
			switch {
			case ticketDirRe.MatchString(name):
				if id, err := strconv.ParseInt(name, 10, 64); err == nil {
					ids[id] = true
				}
			case sub == "work" && staleRe.MatchString(name):
				ns, err := strconv.ParseInt(staleRe.FindStringSubmatch(name)[1], 10, 64)
				if err == nil && now.Sub(time.Unix(0, ns)) > asideMaxAge && o.removeIn(dir, name) {
					freed = true
				}
			case sub == "work" && halfCloneRe.MatchString(name):
				fi, err := e.Info()
				if err == nil && now.Sub(fi.ModTime()) > halfCloneMaxAge && o.removeIn(dir, name) {
					freed = true
				}
			}
		}
	}
	for id := range ids {
		if ctx.Err() != nil {
			return freed
		}
		t, err := o.st.Ticket(ctx, id)
		switch {
		case errors.Is(err, store.ErrNotFound) || (err == nil && t.ProjectID != projectID):
			// The ticket no longer exists (or the id now belongs to another
			// project's ticket): the folders belong to nobody.
			t = domain.Ticket{ID: id, ProjectID: projectID, Kind: domain.KindTicket}
		case err != nil:
			o.log.Warn("cleanup: read ticket", "ticket", id, "err", err)
			continue
		case !finished(t):
			continue
		}
		if o.freeWorkspace(ctx, t) {
			freed = true
		}
	}
	return freed
}

// finished reports whether t no longer needs its folders: a ticket in Done,
// or a job that ended (done or failed). A failed job with a handover note
// keeps them, so that Retry goes on from its files. A job waiting for a usage
// limit to reset still resumes its session from its agent home, and a Manager
// conversation can always be continued, so both keep them.
func finished(t domain.Ticket) bool {
	switch t.Kind {
	case domain.KindTicket:
		return t.Status == domain.StatusDone
	case domain.KindJob:
		return t.Status == domain.StatusDone || (t.Status == domain.StatusFailed && t.PlannedWait == nil)
	}
	return false
}

// cleanAside deletes, under projects/, the project folders the layout
// migration moved aside once they are older than asideMaxAge, and the
// folders of deleted projects whose delete failed.
func (o *Orchestrator) cleanAside(ctx context.Context) (freed bool) {
	dir := o.cfg.Path("projects")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			o.log.Warn("cleanup: list folders", "dir", dir, "err", err)
		}
		return false
	}
	now := o.now()
	for _, e := range entries {
		if ctx.Err() != nil {
			return freed
		}
		name := e.Name()
		if m := legacyRe.FindStringSubmatch(name); m != nil {
			at, err := time.ParseInLocation("20060102T150405", m[1], time.UTC)
			if err == nil && now.Sub(at) > asideMaxAge && o.removeIn(dir, name) {
				freed = true
			}
			continue
		}
		if m := deletedRe.FindStringSubmatch(name); m != nil {
			// DeleteProject may still put it back if deleting the rows fails.
			if id, err := strconv.ParseInt(m[1], 10, 64); err == nil && !o.isDeleting(id) && o.removeIn(dir, name) {
				freed = true
			}
		}
	}
	return freed
}

// inUse reports whether a run, a starting run, a delete or the preview is
// using the ticket's folders.
func (o *Orchestrator) inUse(ticketID int64) bool {
	o.mu.Lock()
	busy := o.busyLocked(ticketID)
	o.mu.Unlock()
	return busy || o.previewing(ticketID)
}

// busyLocked reports whether a run (running, paused or starting) or a
// delete holds the ticket's folders. Callers hold o.mu.
func (o *Orchestrator) busyLocked(ticketID int64) bool {
	return o.active[ticketID] != nil || o.preparing[ticketID] || o.cleaning[ticketID]
}

// previewing reports whether the preview serves the ticket.
func (o *Orchestrator) previewing(ticketID int64) bool {
	pv := o.Preview()
	return pv != nil && pv.TicketID == ticketID
}

// freeWorkspace deletes a ticket's clone and agent home unless something
// uses them: a run (running, paused or starting) or the preview. A Manager
// conversation keeps them; only deleting it removes them. While it deletes,
// no run of the ticket starts and no preview of it starts. It reports
// whether it deleted anything.
func (o *Orchestrator) freeWorkspace(ctx context.Context, t domain.Ticket) bool {
	if isConversation(t) {
		return false
	}
	o.mu.Lock()
	if o.busyLocked(t.ID) {
		o.mu.Unlock()
		return false
	}
	o.cleaning[t.ID] = true
	o.mu.Unlock()
	defer func() {
		o.mu.Lock()
		delete(o.cleaning, t.ID)
		o.mu.Unlock()
	}()
	// Checked after marking: a preview that starts from now on is refused.
	if o.previewing(t.ID) {
		return false
	}
	return o.removeWorkspace(ctx, t)
}

// isCleaning reports whether freeWorkspace is deleting the ticket's folders.
func (o *Orchestrator) isCleaning(ticketID int64) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.cleaning[ticketID]
}

// removeIn deletes dir/name through an os.Root on dir, so a symlink is
// unlinked rather than followed. A failure is logged; the next cleanup pass
// tries again. It reports whether name existed and is gone.
func (o *Orchestrator) removeIn(dir, name string) bool {
	root, err := os.OpenRoot(dir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			o.log.Warn("delete folder", "dir", dir, "name", name, "err", err)
		}
		return false
	}
	defer root.Close()
	if _, err := root.Lstat(name); err != nil {
		return false
	}
	if err := removeAllIn(root, name); err != nil {
		o.log.Warn("delete folder", "dir", dir, "name", name, "err", err)
		return false
	}
	o.log.Info("deleted folder", "dir", dir, "name", name)
	return true
}

// removeAllIn deletes name in root and everything under it; a symlink is
// unlinked, never followed. A directory without write permission cannot be
// emptied (Go's module cache and files copied out of the Nix store are
// read-only), so when the delete fails, every directory under name is made
// writable by its owner and the delete is tried again. Files keep their
// mode: unlinking a file needs write permission on its directory only.
func removeAllIn(root *os.Root, name string) error {
	err := root.RemoveAll(name)
	if err == nil {
		return nil
	}
	if werr := makeDirsWritable(root, name); werr != nil {
		return fmt.Errorf("%w (making its folders writable: %v)", err, werr)
	}
	return root.RemoveAll(name)
}

// makeDirsWritable adds owner rwx to every directory under name in root,
// name included. It walks an os.Root opened on name itself: the walk never
// follows a symlink, and a mode change cannot reach outside name.
func makeDirsWritable(root *os.Root, name string) error {
	fi, err := root.Lstat(name)
	if err != nil || !fi.IsDir() {
		return err
	}
	// Opening name needs its read permission.
	if perm := fi.Mode().Perm(); perm&0o700 != 0o700 {
		if err := root.Chmod(name, perm|0o700); err != nil {
			return err
		}
	}
	sub, err := root.OpenRoot(name)
	if err != nil {
		return err
	}
	defer sub.Close()
	// WalkDir calls this for a directory before it reads the directory, so
	// a directory without read or search permission gets it in time.
	return fs.WalkDir(sub.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if perm := info.Mode().Perm(); perm&0o700 != 0o700 {
			return sub.Chmod(p, perm|0o700)
		}
		return nil
	})
}

// removeWorkspace deletes a ticket's clone and agent home without checking
// whether anything uses them (see freeWorkspace); the branch stays on GitHub
// and in repo/. It reports whether it deleted anything.
func (o *Orchestrator) removeWorkspace(_ context.Context, t domain.Ticket) bool {
	pdir := o.projectDir(t.ProjectID)
	name := fmt.Sprint(t.ID)
	work := o.removeIn(filepath.Join(pdir, "work"), name)
	home := o.removeIn(filepath.Join(pdir, "home"), name)
	return work || home
}
