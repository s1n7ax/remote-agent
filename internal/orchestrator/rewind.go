package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/s1n7ax/sprintmind/internal/domain"
)

// RewindRound reopens a submitted round so the user can change its answers
// and submit it again (ADR 0011). Every later round goes; when the round
// resumes explore or design, so does the work made from its old answers: the
// requirement, the decisions, the prototypes and their preview, and the goal
// branch's commits. A run working on the ticket is stopped. Rounds can be
// rewound only until the ticket's first build run starts.
func (o *Orchestrator) RewindRound(ctx context.Context, ticketID int64, n int) (AnswerResult, error) {
	o.tmu.Lock()
	rw, err := o.rewindLocked(ctx, ticketID, n)
	o.tmu.Unlock()
	if err != nil {
		return AnswerResult{}, err
	}
	t := rw.res.Ticket
	if rw.live {
		// settle keeps the ticket in needs_input and discards the run's
		// work once it has exited, so git never races the agent.
		if err := o.Stop(ctx, ticketID); err != nil && !errors.Is(err, ErrNotActive) {
			o.log.Warn("rewind: stop run", "ticket", ticketID, "err", err)
		}
	} else if rw.discard {
		o.discardWork(ctx, t)
	}
	if rw.discard {
		if pv := o.Preview(); pv != nil && pv.TicketID == ticketID {
			o.StopPreview()
		}
	}
	o.withdrawRounds(ctx, t, n, rw.dropped)
	o.bus.Publish(Message{Type: "board", ProjectID: t.ProjectID})
	return rw.res, nil
}

// rewind is what rewindLocked did.
type rewind struct {
	res     AnswerResult
	dropped []domain.Round // the later rounds it deleted
	discard bool           // the stage's work from the old answers goes too
	live    bool           // a run was working on the ticket
}

// rewindLocked is RewindRound's database part; the caller holds tmu.
func (o *Orchestrator) rewindLocked(ctx context.Context, ticketID int64, n int) (rewind, error) {
	var rw rewind
	t, err := o.st.Ticket(ctx, ticketID)
	if err != nil {
		return rw, err
	}
	rd, err := o.st.Round(ctx, ticketID, n)
	if err != nil {
		return rw, err
	}
	if t.WontDo() {
		return rw, invalid("the ticket is closed as won't do; reopen it first")
	}
	if rd.Purpose == domain.PurposeSpendCap {
		return rw, invalid("a spend-cap round cannot be changed; it is asked again the next time the cap is hit")
	}
	if rd.CompletedAt == nil {
		return rw, invalid("round %d is still open; change its answers there", n)
	}
	started, err := o.buildStarted(ctx, t)
	if err != nil {
		return rw, err
	}
	if started {
		return rw, invalid("building has started, so the rounds of this ticket can no longer be changed")
	}
	rds, err := o.st.Rounds(ctx, ticketID)
	if err != nil {
		return rw, err
	}
	for _, x := range rds {
		if x.N > n {
			rw.dropped = append(rw.dropped, x)
		}
	}
	if err := o.st.ReopenRound(ctx, ticketID, n); err != nil {
		return rw, err
	}
	rd.CompletedAt = nil
	if rw.discard, err = o.dropStageWork(ctx, &t, rd); err != nil {
		return rw, err
	}
	t.Status = domain.StatusNeedsInput
	t.Stage = askedBy(rd)
	t.StatusNote = fmt.Sprintf("changing round %d", n)
	t.StartAt, t.WaitUntil = nil, nil
	t.PlannedWait = nil // its handover note rests on the old answers
	if err := o.save(ctx, &t); err != nil {
		return rw, err
	}
	if ar := o.activeFor(ticketID); ar != nil {
		ar.mu.Lock()
		rw.live = !ar.settled
		ar.mu.Unlock()
	}
	rw.res = AnswerResult{Round: rd, Ticket: t}
	return rw, nil
}

// buildStarted reports whether a build run of the ticket has started, in any
// state: from then on its rounds are fixed.
func (o *Orchestrator) buildStarted(ctx context.Context, t domain.Ticket) (bool, error) {
	if t.PR != 0 {
		return true, nil
	}
	runs, err := o.st.TicketRuns(ctx, t.ID)
	if err != nil {
		return false, err
	}
	for _, r := range runs {
		if r.Stage == domain.StageBuild {
			return true, nil
		}
	}
	return false, nil
}

// askedBy is the stage whose run posted rd: the ticket waits in it while the
// round is open. A follow-up round resumes the stage that asked it; the other
// rounds resume the stage after it (ToolSubmitQuestions).
func askedBy(rd domain.Round) domain.Stage {
	if rd.Purpose == domain.PurposeRequirement || rd.Purpose == domain.PurposeDesign {
		switch rd.Stage {
		case domain.StageDesign:
			return domain.StageExplore
		case domain.StageBuild:
			return domain.StageDesign
		}
	}
	return rd.Stage
}

// dropStageWork clears the ticket's requirement, decisions and prototypes
// when the reopened round rd resumes explore or design, whose work they are,
// and reports whether it did. The caller holds tmu and saves t.
func (o *Orchestrator) dropStageWork(ctx context.Context, t *domain.Ticket, rd domain.Round) (bool, error) {
	if rd.Stage != domain.StageExplore && rd.Stage != domain.StageDesign {
		return false, nil
	}
	t.Requirement, t.Decisions = "", ""
	return true, o.st.SetPrototypes(ctx, t.ID, []domain.Prototype{})
}

// settleRewound finishes a run whose ticket was rewound while it worked (or
// started): the ticket stays in needs_input on its reopened round, and what
// the run added after the rewind (a round, a requirement) goes too. It
// reports whether the stage's work must be discarded from the checkout. The
// caller holds tmu and saves t.
func (o *Orchestrator) settleRewound(ctx context.Context, t *domain.Ticket) (bool, error) {
	rd, err := o.firstOpenRound(ctx, t.ID)
	if err != nil || rd == nil {
		return false, err
	}
	if err := o.st.ReopenRound(ctx, t.ID, rd.N); err != nil {
		return false, err
	}
	return o.dropStageWork(ctx, t, *rd)
}

// firstOpenRound returns the ticket's earliest open round, if any.
func (o *Orchestrator) firstOpenRound(ctx context.Context, ticketID int64) (*domain.Round, error) {
	rds, err := o.st.Rounds(ctx, ticketID)
	if err != nil {
		return nil, err
	}
	for i := range rds {
		if rds[i].CompletedAt == nil {
			return &rds[i], nil
		}
	}
	return nil, nil
}

// discardWork puts the ticket's checkout back where its first run found it:
// the goal branch at the base branch, no goal directory, no prototype or
// spike worktrees or branches. Nothing is pushed before the build, so
// nothing on GitHub needs undoing. Git in the clone runs sandboxed; no run
// of the ticket is active.
func (o *Orchestrator) discardWork(ctx context.Context, t domain.Ticket) {
	if t.Branch == "" {
		return
	}
	work := o.workDir(t)
	parent, err := os.OpenRoot(filepath.Dir(work))
	if err != nil {
		return
	}
	clone := isClone(parent, filepath.Base(work))
	_ = parent.Close()
	if !clone {
		return
	}
	p, err := o.st.Project(ctx, t.ProjectID)
	if err != nil {
		o.log.Warn("rewind: load project", "ticket", t.ID, "err", err)
		return
	}
	if err := o.resetCheckout(ctx, p, t, work); err != nil {
		o.log.Warn("rewind: reset the ticket's checkout", "ticket", t.ID, "err", err)
	}
}

// resetCheckout is discardWork's git part.
func (o *Orchestrator) resetCheckout(ctx context.Context, p domain.Project, t domain.Ticket, work string) error {
	sgit := func(args ...string) (string, error) {
		return o.gitSandboxedOutput(ctx, []string{work}, nil, work, args...)
	}
	if err := o.refreshClone(ctx, p.ID, work); err != nil {
		o.log.Warn("rewind: refresh the ticket's clone", "ticket", t.ID, "err", err)
	}
	if _, err := sgit("checkout", "-q", "-f", "--no-track", "-B", t.Branch, "refs/remotes/origin/"+p.DefaultBranch); err != nil {
		return err
	}
	root, err := os.OpenRoot(work)
	if err != nil {
		return err
	}
	goal := goalName(t)
	// Root.RemoveAll unlinks symlinks rather than following them.
	err = root.RemoveAll(filepath.Join(".ship", goal))
	_ = root.Close()
	if err != nil {
		return fmt.Errorf("remove the goal directory: %w", err)
	}
	if _, err := sgit("worktree", "prune"); err != nil {
		return err
	}
	prefixes := []string{goal + "_prototype_", goal + "_spike_"}
	out, err := sgit("for-each-ref", "--format=%(refname)", "refs/heads/"+prefixes[0]+"*", "refs/heads/"+prefixes[1]+"*")
	if err != nil {
		return err
	}
	for _, ref := range strings.Fields(out) {
		b := strings.TrimPrefix(ref, "refs/heads/")
		if !strings.HasPrefix(b, prefixes[0]) && !strings.HasPrefix(b, prefixes[1]) || checkBranchName(ctx, b) != nil {
			continue // git's output comes from the agent's clone
		}
		if _, err := sgit("branch", "-q", "-D", b); err != nil {
			return err
		}
	}
	return nil
}

// withdrawRounds marks the issue comments of rounds a rewind to round n
// discarded as withdrawn, so their old answers no longer show. The redone
// round of that number writes over its comment.
func (o *Orchestrator) withdrawRounds(ctx context.Context, t domain.Ticket, n int, dropped []domain.Round) {
	if t.Issue == 0 {
		return
	}
	var p *domain.Project
	for _, rd := range dropped {
		if rd.Purpose == domain.PurposeSpendCap || rd.CompletedAt == nil {
			continue // never summarised on the issue
		}
		if p == nil {
			pr, err := o.st.Project(ctx, t.ProjectID)
			if err != nil {
				return
			}
			p = &pr
		}
		marker := roundMarker(rd.N)
		body := fmt.Sprintf("%s\nRound %d was withdrawn: round %d's answers were changed.", marker, rd.N, n)
		if err := o.gh.UpsertComment(ctx, p.Repo, t.Issue, marker, body); err != nil {
			o.log.Warn("rewind: withdraw round comment", "ticket", t.ID, "round", rd.N, "err", err)
		}
	}
}

// roundMarker marks a round's summary comment on the issue.
func roundMarker(n int) string {
	return fmt.Sprintf(markPrefix+"round:%d -->", n)
}
