package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/store"
)

// projectStopTimeout is how long a project delete waits for the project's
// stopped runs to end; tests shorten it.
var projectStopTimeout = 60 * time.Second

// errProjectDeleting refuses work for a project that is being deleted.
var errProjectDeleting = fmt.Errorf("%w: the project is being deleted", ErrBusy)

// DeleteSummary is what deleting a project loses, shown before the user
// confirms.
type DeleteSummary struct {
	store.ProjectCounts
	// WorkingRuns counts the project's runs working right now (Manager
	// replies and board checks included); a delete stops them.
	WorkingRuns int `json:"workingRuns"`
}

// DeleteSummary counts what deleting the project would remove.
func (o *Orchestrator) DeleteSummary(ctx context.Context, projectID int64) (DeleteSummary, error) {
	if _, err := o.st.Project(ctx, projectID); err != nil {
		return DeleteSummary{}, err
	}
	c, err := o.st.CountProject(ctx, projectID)
	if err != nil {
		return DeleteSummary{}, err
	}
	return DeleteSummary{ProjectCounts: c, WorkingRuns: len(o.projectRuns(projectID))}, nil
}

// followRename lets p take the name its repository has on GitHub now, tells
// the open pages, and returns the project as it then is. When GitHub or the
// store fails, it returns p, and the project's next check tries again: until
// then GitHub redirects the old name. Runs that started under the old name
// use it to their end.
func (o *Orchestrator) followRename(ctx context.Context, p domain.Project) domain.Project {
	repo, err := o.gh.RepoName(ctx, p.Repo)
	if err != nil {
		o.log.Warn("read the repository's name", "project", p.ID, "repo", p.Repo, "err", err)
		return p
	}
	if repo == p.Repo {
		return p
	}
	renamed, err := o.st.RenameRepo(ctx, p.ID, p.Repo, repo)
	if err != nil {
		o.log.Warn("follow the renamed repository", "project", p.ID, "repo", p.Repo, "err", err)
		return p
	}
	o.log.Info("the project follows its renamed repository", "project", p.ID, "old", p.Repo, "repo", renamed.Repo)
	o.bus.Publish(Message{Type: "board", ProjectID: p.ID})
	return renamed
}

// projectRuns returns the project's active runs.
func (o *Orchestrator) projectRuns(projectID int64) []*activeRun {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.projectRunsLocked(projectID)
}

func (o *Orchestrator) projectRunsLocked(projectID int64) []*activeRun {
	var out []*activeRun
	for _, ar := range o.active {
		if ar.ticket.ProjectID == projectID {
			out = append(out, ar)
		}
	}
	return out
}

// launchingFor counts the project's runs inside startRun.
func (o *Orchestrator) launchingFor(projectID int64) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.launching[projectID]
}

// isDeleting reports whether the project is being deleted.
func (o *Orchestrator) isDeleting(projectID int64) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.deleting[projectID]
}

// DeleteProject deletes a project and everything under it: it stops the
// project's working runs (and waits for them to end), stops a preview of
// one of its tickets, deletes its rows, its files and its projects/<id>/
// folder (clone, ticket checkouts, agent homes). Nothing on GitHub changes.
// While it runs nothing new starts for the project. When a run does not end
// in time nothing is deleted.
func (o *Orchestrator) DeleteProject(ctx context.Context, id int64) error {
	if _, err := o.st.Project(ctx, id); err != nil {
		return err
	}
	o.mu.Lock()
	if o.deleting[id] {
		o.mu.Unlock()
		return errProjectDeleting
	}
	o.deleting[id] = true
	// Under the same lock as the mark: a run registered after this sees
	// the mark and does not start (startRun).
	runs := o.projectRunsLocked(id)
	o.mu.Unlock()
	defer func() {
		o.mu.Lock()
		delete(o.deleting, id)
		o.mu.Unlock()
	}()

	for _, ar := range runs {
		// No tool call (push, PR, comment) from a run that is going away.
		o.revokeTools(ar)
		if err := o.Stop(ctx, ar.ticket.ID); err != nil && !errors.Is(err, ErrNotActive) {
			return fmt.Errorf("stop the run of #%d: %w; nothing was deleted", ar.ticket.ID, err)
		}
	}
	deadline := time.Now().Add(projectStopTimeout)
	// A run still starting writes into the folder; once it is through it
	// is either among runs (stopped above) or gave up on seeing the mark.
	if !pollUntil(deadline, func() bool { return o.launchingFor(id) == 0 }) {
		return fmt.Errorf("%w: a run of the project is still starting; nothing was deleted, try again", ErrBusy)
	}
	for _, ar := range runs {
		if !o.waitStopped(ar.ticket.ID, deadline) {
			return fmt.Errorf("%w: the run of #%d did not stop within %s; nothing was deleted, try again",
				ErrBusy, ar.ticket.ID, projectStopTimeout)
		}
	}

	if pv := o.Preview(); pv != nil {
		if t, err := o.st.Ticket(ctx, pv.TicketID); err == nil && t.ProjectID == id {
			o.StopPreview()
		}
	}

	files, err := o.st.ProjectFiles(ctx, id)
	if err != nil {
		return err
	}
	// The folder is moved aside first, in one rename, so a new project
	// that gets this id back (ids are reused) never finds this one's clone.
	unlock := o.lockRepo(id)
	defer unlock()
	dir := o.projectDir(id)
	aside := fmt.Sprintf("%d.deleted-%d", id, o.now().UnixNano())
	moved := true
	if err := os.Rename(dir, o.cfg.Path("projects", aside)); errors.Is(err, os.ErrNotExist) {
		moved = false
	} else if err != nil {
		return fmt.Errorf("move the project folder aside: %w; nothing was deleted", err)
	}
	if err := o.st.DeleteProject(ctx, id); err != nil {
		if moved {
			if rerr := os.Rename(o.cfg.Path("projects", aside), dir); rerr != nil {
				o.log.Error("put the project folder back", "project", id, "err", rerr)
			}
		}
		return err
	}
	// The rows cascade; the files (images, uploads, run artifacts) and the
	// board check's state (a setting) do not.
	o.RemoveArtifactFiles(files...)
	if err := o.st.DeleteSetting(ctx, checkKey(id)); err != nil {
		o.log.Warn("forget the board check state", "project", id, "err", err)
	}
	if moved {
		o.removeProjectFolder(aside)
	}
	o.bus.Publish(Message{Type: "projects", ProjectID: id})
	return nil
}

// removeProjectFolder deletes projects/<name>, which the agents could write
// into, through an os.Root on projects/: a planted symlink is unlinked, not
// followed, and read-only folders in it are deleted too.
func (o *Orchestrator) removeProjectFolder(name string) {
	root, err := os.OpenRoot(o.cfg.Path("projects"))
	if err == nil {
		err = removeAllIn(root, name)
		_ = root.Close()
	}
	if err != nil {
		o.log.Warn("remove the deleted project's folder", "folder", name, "err", err)
	}
}
