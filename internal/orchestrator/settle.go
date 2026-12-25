package orchestrator

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/s1n7ax/sprintmind/internal/agent"
	"github.com/s1n7ax/sprintmind/internal/domain"
)

// maxFixRounds is how many CI/verify fix rounds a ticket gets before it fails.
const maxFixRounds = 2

// notifyFunc sends (or queues) a notification about a ticket.
type notifyFunc func(ev domain.NotifyEvent, t domain.Ticket, body string)

// settle records how a run ended and moves its ticket to the next state.
func (o *Orchestrator) settle(ctx context.Context, ar *activeRun, final agent.Event) {
	if isConversation(ar.ticket) {
		o.settleManager(ctx, ar, final)
		return
	}
	ar.mu.Lock()
	stop, shutdown, capped, limit, timedOut := ar.stopRequested, ar.shutdown, ar.capped, ar.limit, ar.timedOut
	questions, prOpened, proof, summary := ar.questions, ar.prOpened, ar.proof, ar.summary
	nothing, reverify, planned := ar.nothingToFix, ar.reverify, ar.planned
	missing := ar.missingOutcome()
	ar.mu.Unlock()
	if summary == "" {
		summary = final.Summary
	}
	ar.run.Summary = summary
	unfinished := unfinishedPrefix + missing

	// The run record and the GitHub calls come first, outside tmu. The
	// ticket's next state is then decided on, and saved over, its current
	// row under tmu: the user may have answered the run's round (or a tool
	// call saved the ticket) since the run started.
	var verify verifyResult
	askCap := false
	// A ChatGPT sign-in that stopped working moves the stage to another
	// account, as a usage limit does.
	signInLost := !shutdown && !stop && timedOut == 0 && limit == nil && o.signInLost(ctx, ar, final.Err)
	switch {
	case shutdown:
		o.finishRunRecord(ctx, ar, domain.RunFailed, interruptedPrefix+"a shutdown")
	case stop:
		o.finishRunRecord(ctx, ar, domain.RunStopped, "")
	case timedOut > 0:
		o.finishRunRecord(ctx, ar, domain.RunFailed, timedOutAfter(timedOut))
	case limit != nil:
		o.finishRunRecord(ctx, ar, domain.RunLimited, "usage limit")
	case signInLost:
		o.finishRunRecord(ctx, ar, domain.RunLimited, signInStopped)
	case capped != "":
		o.finishRunRecord(ctx, ar, domain.RunCapped, capped)
		askCap = planned == nil // else the next run asks, once the wait is over
	case final.Err != nil:
		o.finishRunRecord(ctx, ar, domain.RunFailed, final.Err.Error())
	case missing != "":
		o.finishRunRecord(ctx, ar, domain.RunFailed, unfinished)
	default:
		o.finishRunRecord(ctx, ar, domain.RunSucceeded, "")
		if !questions && ar.run.Stage == domain.StageVerify && proof != nil && proof.Verdict == "PASS" {
			verify = o.checkVerified(ctx, ar)
		}
	}
	// The loop guard counts the runs the agent ended; it needs the PR head
	// at the run's end, as does a fix run that ended without pushing.
	counted := planned == nil && !shutdown && !stop && limit == nil && !signInLost && capped == "" && loopWatched(ar.run.Stage)
	var head string
	headKnown := false
	if counted {
		head, headKnown = o.prHead(ctx, ar)
	}
	if askCap && !o.rewoundDuring(ctx, ar) {
		ar.mu.Lock()
		ar.settled = true
		ar.mu.Unlock()
		if err := o.askSpendCap(ctx, ar.ticket, capped); err != nil {
			o.log.Error("ask spend cap", "err", err)
		}
		return
	}

	var outbox []func()
	queue := func(ev domain.NotifyEvent, t domain.Ticket, body string) {
		outbox = append(outbox, func() { o.notify(ctx, ev, t, body) })
	}
	defer func() {
		for _, f := range outbox {
			f()
		}
	}()
	o.tmu.Lock()
	defer o.tmu.Unlock()
	defer func() {
		ar.mu.Lock()
		ar.settled = true
		ar.mu.Unlock()
	}()
	t, err := o.st.Ticket(ctx, ar.ticket.ID)
	if err != nil {
		o.log.Error("settle: load ticket", "err", err)
		return
	}
	if t.WontDo() || (t.Kind == domain.KindTicket && t.Status == domain.StatusDone) {
		// Closed as won't do (or found merged) while the run was going: it
		// stays in done, and a round the run posted meanwhile is cancelled
		// like the others.
		if err := o.cancelOpenRounds(ctx, t.ID); err != nil {
			o.log.Error("settle: cancel rounds of a won't-do ticket", "err", err)
		}
		o.bus.Publish(Message{Type: "ticket", ProjectID: t.ProjectID, TicketID: t.ID, Data: t})
		return
	}
	if t.Status == domain.StatusNeedsInput {
		// Only RewindRound puts a ticket with a run in needs_input: it stays
		// on the reopened round, and the run's work goes once it has exited.
		discard, err := o.settleRewound(ctx, &t)
		if err != nil {
			o.log.Error("settle: rewound ticket", "err", err)
		}
		if discard {
			rewound := t
			outbox = append(outbox, func() { o.discardWork(ctx, rewound) })
		}
		if err := o.save(ctx, &t); err != nil {
			o.log.Error("settle: save ticket", "err", err)
		}
		return
	}
	if t.StatusNote == laneNote {
		t.StatusNote = "" // the lane is a fact of the working run only
	}
	if stop && planned != nil {
		// The user's Stop cancels the wait; the handover note is kept for
		// when the ticket is started again.
		t.PlannedWait = planned
	}
	switch {
	case planned != nil && !stop:
		// However the run ended: cut off by a restart, a limit, its time or
		// an error, it had already handed over.
		o.startPlannedWait(&t, *planned, queue)
	case shutdown:
		t.Status = domain.StatusReady
		t.StatusNote = "will resume after the restart"
	case stop && reverify:
		// Re-verify stopped the run and moved the ticket on already; a
		// round the run posted meanwhile goes too.
		if t.Stage == domain.StageFix || t.Status == domain.StatusWorking {
			toReverify(&t, "re-verify: waiting for CI")
		}
		if err := o.cancelOpenRounds(ctx, t.ID); err != nil {
			o.log.Error("settle: cancel rounds after re-verify", "err", err)
		}
	case stop:
		t.Status = domain.StatusBacklog
		t.StatusNote = "stopped"
	case timedOut > 0:
		t.Status = domain.StatusFailed
		t.StatusNote = timedOutAfter(timedOut)
		queue(domain.NotifyRunFailed, t, "Run "+t.StatusNote)
	case limit != nil:
		o.afterLimit(ctx, &t, ar.run, "a usage limit", queue)
	case signInLost:
		o.afterLimit(ctx, &t, ar.run, "its sign-in stopped working", queue)
	case final.Err != nil:
		t.Status = domain.StatusFailed
		t.StatusNote = final.Err.Error()
		queue(domain.NotifyRunFailed, t, "Run failed: "+final.Err.Error())
	case missing != "" && ar.run.Stage == domain.StageFix && headKnown && o.pushedByUser(ctx, t, head):
		// The fix run ended without pushing, and someone else pushed: their
		// push is tested instead of continuing the run.
		if err := o.userPushed(ctx, &t, head); err != nil {
			o.log.Error("settle: cancel rounds after a push", "err", err)
		}
	case missing != "":
		// The agent stopped without its stage's outcome: continue its
		// conversation once, then give up and show where it stopped.
		if o.endedUnfinishedBefore(ctx, t) {
			t.Status = domain.StatusFailed
			t.StatusNote = unfinished + ", twice"
			if last := lastWords(final.Summary); last != "" {
				t.StatusNote += ". The agent's last message: " + last
			}
			queue(domain.NotifyRunFailed, t, t.StatusNote)
		} else {
			t.Status = domain.StatusReady
			t.StatusNote = "continuing: " + unfinished
		}
	default:
		o.advance(ctx, &t, questions, prOpened, proof, ar.startSHA, nothing, verify, queue)
	}
	if counted && headKnown {
		o.countLoop(ctx, &t, ar.run.Stage, head, queue)
	}
	if err := o.save(ctx, &t); err != nil {
		o.log.Error("settle: save ticket", "err", err)
	}
	if t.Stage == domain.StageCI && t.Status == domain.StatusWaiting {
		id := t.ID
		outbox = append(outbox, func() { o.RecheckCI(id) })
	}
}

// maxLoopRuns is how many runs of one stage in a row may end with no new
// commit on the PR before the loop guard fails the ticket.
const maxLoopRuns = 4

// loopWatched reports whether the loop guard counts a stage's runs: the
// stages that work on the PR.
func loopWatched(s domain.Stage) bool {
	return s == domain.StageBuild || s == domain.StageFix || s == domain.StageVerify
}

// prHead reads the head of a ticket's PR at the end of its run; "" (and
// true) while it has no PR. ok is false when GitHub could not tell.
func (o *Orchestrator) prHead(ctx context.Context, ar *activeRun) (head string, ok bool) {
	t, err := o.st.Ticket(ctx, ar.ticket.ID)
	if err != nil {
		return "", false
	}
	if t.PR == 0 {
		return "", true
	}
	pr, err := o.gh.Pull(ctx, ar.project.Repo, t.PR)
	if err != nil {
		o.log.Warn("settle: read PR head", "ticket", t.ID, "err", err)
		return "", false
	}
	return pr.HeadSHA, true
}

// countLoop counts a run of stage that the agent ended with the PR head at
// head, and fails the ticket once maxLoopRuns runs in a row ended with no
// new commit while it stays at that stage. The count starts again when the
// head changes and when the ticket moves to another stage.
func (o *Orchestrator) countLoop(ctx context.Context, t *domain.Ticket, stage domain.Stage, head string, notify notifyFunc) {
	if t.Stage != stage {
		t.LoopStage, t.LoopHead, t.LoopRuns = "", "", 0
		return
	}
	if t.LoopStage == stage && t.LoopHead == head {
		t.LoopRuns++
	} else {
		t.LoopStage, t.LoopHead, t.LoopRuns = stage, head, 1
	}
	if t.LoopRuns < maxLoopRuns || t.Status == domain.StatusFailed || t.Status == domain.StatusDone {
		return
	}
	at := "no pull request yet"
	if head != "" {
		at = "head " + shortSHA(head)
	}
	t.Status = domain.StatusFailed
	t.StatusNote = fmt.Sprintf("%d %s runs in a row with no new commit on the PR (%s)", t.LoopRuns, stage, at)
	if err := o.cancelOpenRounds(ctx, t.ID); err != nil {
		o.log.Error("loop guard: cancel rounds", "ticket", t.ID, "err", err)
	}
	notify(domain.NotifyRunFailed, *t, "Stopped by the loop guard: "+t.StatusNote)
}

// pushedByUser reports whether a ticket in fix has a PR head other than the
// one its fix started from (or the agent last pushed). A head that is an
// ancestor of that one in repo/ is GitHub still reporting the head from
// before the agent's own push, not a new push.
func (o *Orchestrator) pushedByUser(ctx context.Context, t domain.Ticket, head string) bool {
	if t.Stage != domain.StageFix || t.FixHeadSHA == "" || head == "" || head == t.FixHeadSHA {
		return false
	}
	return gitQuiet(ctx, o.repoDir(t.ProjectID), "merge-base", "--is-ancestor", head, t.FixHeadSHA) != nil
}

// userPushed drops a ticket's fix after a push that is not the agent's:
// its open rounds are cancelled and it waits for CI on the new head. The
// fix-round count is kept. The caller holds tmu.
func (o *Orchestrator) userPushed(ctx context.Context, t *domain.Ticket, head string) error {
	t.Stage, t.Status = domain.StageCI, domain.StatusWaiting
	t.StatusNote = fmt.Sprintf("you pushed %s; waiting for CI on it", shortSHA(head))
	t.FixHeadSHA = ""
	t.StartAt, t.WaitUntil = nil, nil
	return o.cancelOpenRounds(ctx, t.ID)
}

// rewoundDuring reports whether the ticket of a run that is ending was
// rewound to a round while it worked.
func (o *Orchestrator) rewoundDuring(ctx context.Context, ar *activeRun) bool {
	t, err := o.st.Ticket(ctx, ar.ticket.ID)
	return err == nil && !t.WontDo() && t.Status == domain.StatusNeedsInput
}

// signInStopped is the error of a run whose ChatGPT sign-in stopped working.
const signInStopped = "the ChatGPT sign-in stopped working"

// afterLimit re-queues a ticket whose run's account cannot go on (why: a
// usage limit, a sign-in that stopped working) on another account of the
// kind the run used, or parks it until the earliest reset.
func (o *Orchestrator) afterLimit(ctx context.Context, t *domain.Ticket, run domain.Run, why string, notify notifyFunc) {
	kind := runAccountKind(run)
	acc, wait, err := o.pickAccount(ctx, kind)
	if err != nil || acc != nil {
		t.Status = domain.StatusReady
		t.StatusNote = fmt.Sprintf("switching %s account after %s", kind.Label(), why)
		return
	}
	t.Status = domain.StatusWaiting
	t.WaitUntil = &wait
	t.StatusNote = "waiting until " + wait.Local().Format(time.RFC1123) + " for a usage-limit reset"
	notify(domain.NotifyLimited, *t, t.StatusNote)
}

// advance moves a ticket past a stage that succeeded. startSHA and verify
// are the commit a verify run tested and what GitHub said at its end.
func (o *Orchestrator) advance(ctx context.Context, t *domain.Ticket, questions, prOpened bool, proof *domain.Proof,
	startSHA, nothing string, verify verifyResult, notify notifyFunc) {
	if questions {
		// The run posted a round. If the user already answered it while the
		// run was finishing, roundCompleted has queued the next stage: keep
		// that instead of parking the ticket with no open round.
		if rd, err := o.OpenRound(ctx, t.ID); err != nil || rd != nil {
			t.Status = domain.StatusNeedsInput
		}
		return
	}
	t.StatusNote = ""
	switch t.Stage {
	case domain.StageExplore:
		t.Stage, t.Status = domain.StageDesign, domain.StatusReady
	case domain.StageDesign:
		t.Stage, t.Status = domain.StageBuild, domain.StatusReady
	case domain.StageBuild, domain.StageFix:
		if t.PR == 0 && !prOpened {
			t.Status = domain.StatusFailed
			t.StatusNote = "the run ended without opening a pull request"
			return
		}
		t.Stage, t.Status = domain.StageCI, domain.StatusWaiting
		t.StatusNote = "waiting for CI"
		if nothing != "" {
			// No push: CI and verify run again on the PR's current head.
			t.StatusNote = "nothing to fix: " + nothing
		}
	case domain.StageVerify:
		switch {
		case proof == nil:
			t.Status = domain.StatusFailed
			t.StatusNote = "the verify run ended without submitting proof"
		case proof.Verdict == "PASS":
			markReady(t, startSHA, verify, notify)
		default:
			toFix(t, fixVerifyFailed, "verification failed", startSHA, notify)
		}
	case domain.StageJob:
		t.Status = domain.StatusDone
		notify(domain.NotifyJobDone, *t, "Job finished")
	default:
		t.Status = domain.StatusFailed
		t.StatusNote = fmt.Sprintf("no transition after stage %q", t.Stage)
	}
}

// Fix triggers: why a ticket went to fix, kept for the fix run's prompt.
const (
	fixCIFailed     = "ci_failed"
	fixConflict     = "conflict"
	fixVerifyFailed = "verify_failed"
	// fixChangeRequest: the user sent an In review ticket back with a
	// change request.
	fixChangeRequest = "change_request"
)

// toFix sends a ticket to a fix run, or fails it when it is out of rounds.
// head is the PR head the fix starts from.
func toFix(t *domain.Ticket, trigger, why, head string, notify notifyFunc) {
	if t.FixRounds >= maxFixRounds {
		t.Status = domain.StatusFailed
		t.StatusNote = fmt.Sprintf("%s after %d fix rounds", why, t.FixRounds)
		notify(domain.NotifyRunFailed, *t, t.StatusNote)
		return
	}
	t.FixRounds++
	t.FixTrigger = trigger
	t.FixHeadSHA = head
	t.Stage, t.Status = domain.StageFix, domain.StatusReady
	t.StatusNote = why
}

// verifyResult is GitHub's view of a PR at the end of a passing verify run.
type verifyResult struct {
	checked bool
	pr      PullState
	err     error
}

// checkVerified reads the PR after a passing verify run and, when its head
// is still the commit the run tested, takes it out of draft. It compares
// GitHub's head with the head the run started on; it reads nothing from the
// agent's clone.
func (o *Orchestrator) checkVerified(ctx context.Context, ar *activeRun) verifyResult {
	v := verifyResult{checked: true}
	t, err := o.st.Ticket(ctx, ar.ticket.ID)
	if err == nil {
		v.pr, err = o.gh.Pull(ctx, ar.project.Repo, t.PR)
	}
	if err != nil {
		v.err = err
		return v
	}
	if ar.startSHA == "" || v.pr.HeadSHA != ar.startSHA {
		return v
	}
	if v.pr.Draft {
		v.err = o.gh.MarkReady(ctx, ar.project.Repo, t.PR)
	}
	return v
}

// markReady records the commit a passing verify run tested as verified; the
// final CI wait then moves the ticket to in_review. When the PR head moved
// during the run, the ticket waits for CI on the new head, which is tested
// once it is green.
func markReady(t *domain.Ticket, tested string, v verifyResult, _ notifyFunc) {
	t.VerifiedSHA = ""
	switch {
	case !v.checked:
		t.Status = domain.StatusFailed
		t.StatusNote = "could not check the PR after verification"
	case v.err != nil:
		t.Status = domain.StatusFailed
		t.StatusNote = "could not mark the PR ready: " + v.err.Error()
	case tested != "" && v.pr.HeadSHA == tested:
		t.Stage, t.Status = domain.StageCI, domain.StatusWaiting
		t.StatusNote = "verified; waiting for the final CI run"
		t.VerifiedSHA = tested
	default:
		t.Stage, t.Status = domain.StageCI, domain.StatusWaiting
		t.StatusNote = fmt.Sprintf("the PR head moved during verification (tested %s, head is %s); waiting for CI on it",
			shortSHA(tested), shortSHA(v.pr.HeadSHA))
	}
}

// unfinishedPrefix starts the error of a run that ended without its stage's
// outcome.
const unfinishedPrefix = "the run ended without "

// interruptedPrefix starts the error of a run cut off by a shutdown or a
// restart.
const interruptedPrefix = "interrupted by "

// missingOutcome names the tool calls the run still owes its stage, or ""
// when it delivered: a question round, a planned wait, or its stage's outcome tool —
// stage_done for explore and job, which have no other. Callers hold ar.mu.
func (ar *activeRun) missingOutcome() string {
	if ar.questions || ar.planned != nil {
		return ""
	}
	switch ar.run.Stage {
	case domain.StageBuild:
		if ar.prOpened || (ar.pushed && ar.ticket.PR != 0) {
			return ""
		}
		return "opening the pull request (push_branch, then open_pr)"
	case domain.StageFix:
		if ar.pushed || ar.nothingToFix != "" {
			return ""
		}
		return "pushing the fix (push_branch), or nothing_to_fix with a reason"
	case domain.StageVerify:
		if ar.proof != nil {
			return ""
		}
		return "a verdict (submit_proof)"
	case domain.StageDesign:
		if !ar.ticket.FromCIWatch() {
			return "the design round (submit_questions)"
		}
		// A CI-failure ticket's design asks nothing: it submits the
		// requirement and ends, and the build follows.
		if !ar.requirement && ar.ticket.Requirement == "" {
			return "the requirement (submit_requirement, then stage_done)"
		}
	}
	if ar.stageDone {
		return ""
	}
	return "stage_done"
}

// lastWords shortens an agent's last message for a status note.
func lastWords(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300]) + "…"
	}
	return s
}

// endedUnfinishedBefore reports whether the run before the latest one of the
// ticket's stage also ended without its stage's outcome.
func (o *Orchestrator) endedUnfinishedBefore(ctx context.Context, t domain.Ticket) bool {
	runs, err := o.st.TicketRuns(ctx, t.ID)
	if err != nil || len(runs) < 2 {
		return false
	}
	prev := runs[1]
	return prev.Stage == t.Stage && prev.Status == domain.RunFailed && strings.HasPrefix(prev.Error, unfinishedPrefix)
}
