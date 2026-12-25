package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/s1n7ax/sprintmind/internal/domain"
)

// A planned wait (ADR 0021) is the agent's own way to spread a task over
// several runs: continue_later stores it while the run works, and once the
// run has ended, however it ended, the ticket waits until the time the agent
// gave. The next run of the stage starts a new conversation with the
// handover note.

// maxPlannedWait is the longest one planned wait may last.
const maxPlannedWait = 31 * 24 * time.Hour

// maxNoProgressRuns is how many continued runs in a row may end in a planned
// wait without a higher done number before the ticket fails.
const maxNoProgressRuns = 3

// errPlanned refuses what a run may not do after continue_later.
var errPlanned = invalid("this run already asked for a planned wait with continue_later; call stage_done and end your turn, and the next run goes on")

// checkPlannedWait trims what an agent gave continue_later and returns an
// ErrInvalid error saying what the agent must change.
func checkPlannedWait(in *domain.PlannedWait, now time.Time) error {
	in.Reason, in.Unit, in.Handover = strings.Join(strings.Fields(in.Reason), " "), strings.TrimSpace(in.Unit), strings.TrimSpace(in.Handover)
	// Written so that NaN is refused too.
	count := func(n float64) bool { return n >= 0 && !math.IsInf(n, 0) }
	switch {
	case in.Reason == "":
		return invalid("say why the work cannot go on now (reason)")
	case in.Handover == "":
		return invalid("write the handover note: the next run knows nothing else of this one")
	case !count(in.Done):
		return invalid("done must be a number, 0 or more")
	case in.Total != nil && (!count(*in.Total) || *in.Total < in.Done):
		return invalid("total must be a number, not less than done; leave it out when it is not known")
	case in.ContinueAt == nil:
		return nil
	case in.ContinueAt.Before(now):
		return invalid("continue_at %s is in the past; it is %s now. Give a later time, or leave continue_at out to continue straight away",
			in.ContinueAt.Format(time.RFC3339), now.Format(time.RFC3339))
	case in.ContinueAt.After(now.Add(maxPlannedWait)):
		return invalid("continue_at %s is more than 31 days ahead; it is %s now. Give a time before %s; the run that starts then can wait again",
			in.ContinueAt.Format(time.RFC3339), now.Format(time.RFC3339), now.Add(maxPlannedWait).Format(time.RFC3339))
	}
	return nil
}

// ToolContinueLater records the planned wait the run ends in: w holds the
// agent's reason, progress, note and time. It is stored at once, so it
// happens even when the run is cut off before it ends.
func (o *Orchestrator) ToolContinueLater(ctx context.Context, runID int64, w domain.PlannedWait) (domain.PlannedWait, error) {
	ar, err := o.stageRun(runID)
	if err != nil {
		return w, err
	}
	if err := checkPlannedWait(&w, o.now()); err != nil {
		return w, err
	}
	w.TicketID, w.RunID, w.Stage = ar.ticket.ID, ar.run.ID, ar.run.Stage
	// Held while storing it, so two calls cannot both get past the checks.
	ar.mu.Lock()
	switch {
	case ar.planned != nil:
		err = errPlanned
	case ar.questions:
		err = invalid("this run already posted a question round; the user's answers start the next run")
	case ar.missingOutcome() == "":
		err = invalid("this run already finished its %s stage; there is nothing left to continue", ar.run.Stage)
	default:
		if w, err = o.st.AddPlannedWait(ctx, w); err == nil {
			ar.planned = &w
		}
	}
	ar.mu.Unlock()
	if err != nil {
		return w, err
	}
	o.event(ctx, ar, domain.EventSystem, "planned wait: "+o.plannedText(w))
	return w, nil
}

// plannedText is a planned wait in one line: progress, time and reason.
func (o *Orchestrator) plannedText(w domain.PlannedWait) string {
	at := "straight away"
	if w.ContinueAt != nil {
		at = w.ContinueAt.Local().Format(time.RFC1123)
	}
	return fmt.Sprintf("%s, continues %s: %s", w.Progress(), at, w.Reason)
}

// refusePlanned returns an ErrInvalid error when the run asked for a planned
// wait: it cannot also deliver its stage's outcome.
func (ar *activeRun) refusePlanned() error {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	if ar.planned != nil {
		return errPlanned
	}
	return nil
}

// startPlannedWait moves a ticket whose run ended in planned wait w to
// waiting, or to ready when it continues straight away. A ticket that made
// no progress for maxNoProgressRuns continued runs fails instead. The caller
// holds tmu and saves t.
func (o *Orchestrator) startPlannedWait(t *domain.Ticket, w domain.PlannedWait, notify notifyFunc) {
	if prev := t.PlannedWait; prev != nil && prev.Stage == w.Stage {
		if w.Done > prev.Done {
			t.NoProgressRuns = 0
		} else {
			t.NoProgressRuns++
		}
	}
	t.PlannedWait = &w
	t.StartAt, t.WaitUntil = nil, nil
	if t.NoProgressRuns >= maxNoProgressRuns {
		t.Status = domain.StatusFailed
		t.StatusNote = fmt.Sprintf("no progress in %d runs in a row: still %s. Last reason to wait: %s", t.NoProgressRuns, w.Progress(), w.Reason)
		notify(domain.NotifyRunFailed, *t, t.StatusNote)
		return
	}
	if w.ContinueAt == nil || !w.ContinueAt.After(o.now()) {
		t.Status = domain.StatusReady
		t.StatusNote = "continuing: " + w.Reason
	} else {
		t.Status, t.InPlannedWait = domain.StatusWaiting, true
		t.WaitUntil = w.ContinueAt
		t.StatusNote = "planned wait: " + w.Reason
	}
	notify(domain.NotifyPlannedWait, *t, o.plannedText(w))
}

// tidyPlannedWait keeps a ticket's planned-wait fields true to its state:
// the handover note goes once the ticket leaves the note's stage or is done
// (or closed as won't do), and only a waiting ticket is in a planned wait.
func tidyPlannedWait(t *domain.Ticket) {
	if w := t.PlannedWait; w == nil || w.Stage != t.Stage || t.Status == domain.StatusDone || t.WontDo() {
		t.PlannedWait, t.NoProgressRuns = nil, 0
	}
	if t.PlannedWait == nil || t.Status != domain.StatusWaiting {
		t.InPlannedWait = false
	}
}

// ContinueNow queues a ticket in a planned wait without waiting for its
// time. It returns an ErrInvalid error for any other ticket.
func (o *Orchestrator) ContinueNow(ctx context.Context, id int64) (domain.Ticket, error) {
	t, err := o.update(ctx, id, func(t *domain.Ticket) error {
		if !t.InPlannedWait {
			return invalid("ticket is %s; only a ticket in a planned wait can be continued now", t.Status)
		}
		t.Status = domain.StatusReady
		t.StatusNote = "continued before its time"
		t.WaitUntil = nil
		t.NoProgressRuns = 0
		return nil
	})
	if err == nil {
		o.Kick()
	}
	return t, err
}

// stopPlannedWait moves a ticket in a planned wait to the backlog, with its
// handover note; ErrNotActive when it is in none.
func (o *Orchestrator) stopPlannedWait(ctx context.Context, id int64) error {
	_, err := o.update(ctx, id, func(t *domain.Ticket) error {
		if !t.InPlannedWait {
			return ErrNotActive
		}
		t.Status = domain.StatusBacklog
		t.StatusNote = "stopped"
		t.WaitUntil = nil
		return nil
	})
	return err
}

// recoverPlannedWait gives the ticket of a run that died with the process
// the planned wait the run had asked for; done is false when it had not.
func (o *Orchestrator) recoverPlannedWait(ctx context.Context, run domain.Run) (done bool, err error) {
	w, err := o.st.PlannedWaitOf(ctx, run.ID)
	if err != nil || w == nil {
		return false, err
	}
	var outbox []func()
	_, err = o.update(ctx, run.TicketID, func(t *domain.Ticket) error {
		if t.Status != domain.StatusWorking {
			return errUnchanged
		}
		o.startPlannedWait(t, *w, func(ev domain.NotifyEvent, t domain.Ticket, body string) {
			outbox = append(outbox, func() { o.notify(ctx, ev, t, body) })
		})
		return nil
	})
	if errors.Is(err, errUnchanged) {
		return true, nil
	}
	for _, f := range outbox {
		f()
	}
	return true, err
}

// writeHandover writes the prompt's "## Handover" section: what the last
// planned wait of the ticket's stage left for this run. The instructions are
// inline, so an agent config repo with an older ship skill still works.
func writeHandover(line func(string, ...any), w domain.PlannedWait) {
	line("")
	line("## Handover")
	line("")
	line("This stage is spread over several runs. An earlier run of it ended with continue_later and left this for the runs after it, which do not have its conversation; its results are in the files of this checkout. Go on from it, and do not redo finished work.")
	line("")
	line("- written: %s", w.CreatedAt.UTC().Format("2006-01-02 15:04 UTC"))
	line("- progress: %s", w.Progress())
	line("- why it stopped: %s", w.Reason)
	line("")
	// Quoted, so a heading in the note cannot open a section of the message.
	line("%s", quote(w.Handover))
	line("")
	line("If you must call continue_later again, count the same thing in done. After %d continued runs in a row in which done did not go up, the ticket fails.", maxNoProgressRuns)
}
