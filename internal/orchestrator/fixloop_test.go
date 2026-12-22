package orchestrator

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/s1n7ax/remote-agent/internal/agent"
	"github.com/s1n7ax/remote-agent/internal/domain"
)

// toFixRun builds a ticket's PR, makes its CI red and returns the PR number
// and the fix run that starts.
func toFixRun(t *testing.T, h *harness, tk domain.Ticket) (int, *testRun) {
	t.Helper()
	n, _ := buildToPR(t, h, tk)
	h.gh.setCI(n, "failure")
	r := h.nextRun()
	if r.Info.Stage != domain.StageFix {
		t.Fatalf("run after red CI = %s, want fix", r.Info.Stage)
	}
	return n, r
}

// userPush pushes a commit to the ticket's branch from elsewhere, as the
// user would, and makes it the PR's head with CI pending.
func userPush(t *testing.T, h *harness, n int, branch, name string) string {
	t.Helper()
	sha := externalPush(t, h, branch, name)
	h.gh.update(n, func(p *PullState) { p.HeadSHA, p.CI, p.Checks = sha, "pending", nil })
	return sha
}

// rerunCI makes CI on the PR's head pending again, as a rerun of its
// checks does: a head whose CI is still red goes straight back to fix.
func rerunCI(h *harness, n int) {
	h.gh.update(n, func(p *PullState) { p.CI, p.Checks = "pending", nil })
}

// reverifyTree is a fix round offering "Run verify again".
func reverifyTree() domain.QuestionTree {
	return domain.QuestionTree{Title: "Stuck", Questions: []domain.Question{{
		ID: "next", Kind: domain.QuestionSingle, Title: "What now?",
		Options: []domain.Option{
			{ID: "verify", Label: "Run verify again", Action: domain.OptionReverify, Recommended: true},
			{ID: "retry", Label: "Try another fix"},
		},
	}}}
}

// The #124 sequence: verify fails, the user pushes a fix themselves, and the
// fix run finds nothing left to do. The ticket goes through CI to a verify
// run on the user's head, not to another fix run.
func TestUserFixThenNothingToFixReachesVerify(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	n, _ := buildToPR(t, h, tk)
	branch := h.ticket(tk.ID).Branch
	h.gh.setCI(n, "success")
	v := h.nextRun()
	if v.Info.Stage != domain.StageVerify {
		t.Fatalf("stage = %s, want verify", v.Info.Stage)
	}
	tested := mustGit(t, v.Info.Workdir, "rev-parse", "HEAD")
	if _, err := h.o.ToolSubmitProof(h.ctx, v.ID(), "FAIL", "broken", nil); err != nil {
		t.Fatal(err)
	}
	v.Sess.Finish(agent.Event{})

	fix := h.nextRun()
	if fix.Info.Stage != domain.StageFix {
		t.Fatalf("stage after FAIL = %s, want fix", fix.Info.Stage)
	}
	if got := h.ticket(tk.ID); got.FixHeadSHA != tested || got.FixRounds != 1 {
		t.Fatalf("fix head %q rounds %d, want %q and 1", got.FixHeadSHA, got.FixRounds, tested)
	}
	mine := userPush(t, h, n, branch, "user-fix.txt")
	if err := h.o.ToolNothingToFix(h.ctx, fix.ID(), "the user's push already fixes it"); err != nil {
		t.Fatal(err)
	}
	if err := h.o.ToolStageDone(h.ctx, fix.ID(), "nothing to fix"); err != nil {
		t.Fatal(err)
	}
	fix.Sess.Finish(agent.Event{})
	h.waitState(tk.ID, domain.StatusWaiting, domain.StageCI)

	h.gh.setCI(n, "success")
	r := h.nextRun()
	if r.Info.Stage != domain.StageVerify {
		t.Fatalf("run after nothing to fix = %s, want verify", r.Info.Stage)
	}
	if head := mustGit(t, r.Info.Workdir, "rev-parse", "HEAD"); head != mine {
		t.Fatalf("verify at %s, want the user's head %s", head, mine)
	}
	if got := h.ticket(tk.ID); got.FixRounds != 1 {
		t.Fatalf("fix rounds = %d, want 1", got.FixRounds)
	}
}

// nothing_to_fix sends the ticket to CI on the current head with the reason
// on it and no extra fix round; it is refused outside a fix and next to a
// push or a round.
func TestNothingToFix(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	b := h.nextRun()
	if err := h.o.ToolNothingToFix(h.ctx, b.ID(), "x"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("nothing_to_fix in a build run: err = %v", err)
	}
	commit(t, b.Info.Workdir, "feature.txt", "v1\n")
	pr, err := h.o.ToolOpenPR(h.ctx, b.ID(), "Add dark mode", "body", true)
	if err != nil {
		t.Fatal(err)
	}
	b.Sess.Finish(agent.Event{})
	h.waitState(tk.ID, domain.StatusWaiting, domain.StageCI)
	h.gh.setCI(pr.Number, "failure")
	r := h.nextRun()
	head := h.ticket(tk.ID).FixHeadSHA
	if head == "" {
		t.Fatal("no fix head recorded")
	}

	if err := h.o.ToolNothingToFix(h.ctx, r.ID(), "  "); !errors.Is(err, ErrInvalid) {
		t.Fatalf("nothing_to_fix without a reason: err = %v", err)
	}
	if err := h.o.ToolNothingToFix(h.ctx, r.ID(), "the flaky test passed on rerun"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.o.ToolPushBranch(h.ctx, r.ID()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("push after nothing_to_fix: err = %v", err)
	}
	if _, err := h.o.ToolSubmitQuestions(h.ctx, r.ID(), reverifyTree(), domain.PurposeFollowUp); !errors.Is(err, ErrInvalid) {
		t.Fatalf("round after nothing_to_fix: err = %v", err)
	}
	rerunCI(h, pr.Number)
	r.Sess.Finish(agent.Event{}) // no stage_done: nothing_to_fix is the outcome
	got := h.waitState(tk.ID, domain.StatusWaiting, domain.StageCI)
	if got.StatusNote != "nothing to fix: the flaky test passed on rerun" {
		t.Fatalf("note = %q", got.StatusNote)
	}
	if got.FixRounds != 1 {
		t.Fatalf("fix rounds = %d, want 1", got.FixRounds)
	}
	if pr, _ := h.gh.Pull(h.ctx, "", pr.Number); pr.HeadSHA != head {
		t.Fatalf("head moved to %s", pr.HeadSHA)
	}
	if runs, _ := h.st.TicketRuns(h.ctx, tk.ID); runs[0].Status != domain.RunSucceeded {
		t.Fatalf("fix run = %s, want succeeded", runs[0].Status)
	}

	// After a push, nothing_to_fix is refused.
	h.gh.setCI(pr.Number, "failure")
	r2 := h.nextRun()
	commit(t, r2.Info.Workdir, "feature.txt", "v2\n")
	if _, err := h.o.ToolPushBranch(h.ctx, r2.ID()); err != nil {
		t.Fatal(err)
	}
	if err := h.o.ToolNothingToFix(h.ctx, r2.ID(), "x"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("nothing_to_fix after a push: err = %v", err)
	}
	r2.Sess.Finish(agent.Event{})
	h.waitState(tk.ID, domain.StatusWaiting, domain.StageCI)
}

// A push that is not the agent's while the ticket waits in fix (Ready, or
// on a round) sends it to CI on the new head, cancels the round and keeps
// the fix-round count.
func TestUserPushWhileWaitingInFix(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	n, r := toFixRun(t, h, tk)
	branch := h.ticket(tk.ID).Branch

	// Waiting on a fix round.
	if _, err := h.o.ToolSubmitQuestions(h.ctx, r.ID(), reverifyTree(), domain.PurposeFollowUp); err != nil {
		t.Fatal(err)
	}
	r.Sess.Finish(agent.Event{})
	h.waitState(tk.ID, domain.StatusNeedsInput, domain.StageFix)
	pushed := userPush(t, h, n, branch, "mine.txt")
	got := h.waitState(tk.ID, domain.StatusWaiting, domain.StageCI)
	if !strings.Contains(got.StatusNote, "you pushed "+shortSHA(pushed)) || got.FixRounds != 1 {
		t.Fatalf("note %q, fix rounds %d", got.StatusNote, got.FixRounds)
	}
	if rd, _ := h.o.OpenRound(h.ctx, tk.ID); rd != nil {
		t.Fatalf("round %d still open", rd.N)
	}

	// Ready in fix: no fix run starts on the old failure.
	h.o.Drain(true)
	h.gh.setCI(n, "failure")
	h.waitState(tk.ID, domain.StatusReady, domain.StageFix)
	userPush(t, h, n, branch, "mine2.txt")
	got = h.waitState(tk.ID, domain.StatusWaiting, domain.StageCI)
	if got.FixRounds != 2 {
		t.Fatalf("fix rounds = %d, want 2", got.FixRounds)
	}
	h.o.Drain(false)
	h.noRun(50 * time.Millisecond)
}

// A push between two polls is caught when the fix run is about to start.
func TestUserPushCaughtBeforeFixStarts(t *testing.T) {
	h := newHarness(t, withoutRun())
	sha := externalPush(t, h, "ra/1-x", "x.txt")
	n, _, err := h.gh.CreatePull(h.ctx, "", "ra/1-x", "main", "x", "", true)
	if err != nil {
		t.Fatal(err)
	}
	tk := h.newTicket(domain.Ticket{Stage: domain.StageFix, Status: domain.StatusReady, PR: n, Branch: "ra/1-x",
		FixHeadSHA: strings.Repeat("a", 40), FixRounds: 1})
	moved, err := h.o.pushedBeforeFix(h.ctx, h.project, tk)
	if err != nil || !moved {
		t.Fatalf("pushedBeforeFix = %v, %v", moved, err)
	}
	got := h.ticket(tk.ID)
	if got.Stage != domain.StageCI || got.Status != domain.StatusWaiting || got.FixRounds != 1 ||
		!strings.Contains(got.StatusNote, shortSHA(sha)) {
		t.Fatalf("ticket = %s/%s rounds %d note %q", got.Status, got.Stage, got.FixRounds, got.StatusNote)
	}
}

// Choosing "Run verify again" in a fix round sends the ticket to CI, not to
// another fix run; the action is refused outside a fix run's follow_up.
func TestRunVerifyAgainAnswer(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	b := h.nextRun()
	if _, err := h.o.ToolSubmitQuestions(h.ctx, b.ID(), reverifyTree(), domain.PurposeFollowUp); !errors.Is(err, ErrInvalid) {
		t.Fatalf("reverify action in a build round: err = %v", err)
	}
	commit(t, b.Info.Workdir, "feature.txt", "v1\n")
	pr, err := h.o.ToolOpenPR(h.ctx, b.ID(), "Add dark mode", "body", true)
	if err != nil {
		t.Fatal(err)
	}
	b.Sess.Finish(agent.Event{})
	h.waitState(tk.ID, domain.StatusWaiting, domain.StageCI)
	h.gh.setCI(pr.Number, "failure")
	r := h.nextRun()
	bad := reverifyTree()
	bad.Questions[0].Options[1].Action = "merge"
	if _, err := h.o.ToolSubmitQuestions(h.ctx, r.ID(), bad, domain.PurposeFollowUp); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown action: err = %v", err)
	}
	n, err := h.o.ToolSubmitQuestions(h.ctx, r.ID(), reverifyTree(), domain.PurposeFollowUp)
	if err != nil {
		t.Fatal(err)
	}
	r.Sess.Finish(agent.Event{})
	h.waitState(tk.ID, domain.StatusNeedsInput, domain.StageFix)
	rerunCI(h, pr.Number)
	res := h.answerAndSubmit(tk.ID, n, "next", domain.Answer{OptionIDs: []string{"verify"}})
	if res.Ticket.Stage != domain.StageCI || res.Ticket.Status != domain.StatusWaiting || res.Ticket.FixRounds != 1 {
		t.Fatalf("after Run verify again: %s/%s rounds %d", res.Ticket.Status, res.Ticket.Stage, res.Ticket.FixRounds)
	}
	h.noRun(50 * time.Millisecond)
	h.gh.setCI(pr.Number, "success")
	if v := h.nextRun(); v.Info.Stage != domain.StageVerify {
		t.Fatalf("run = %s, want verify", v.Info.Stage)
	}
}

// The other answer resumes the fix as before.
func TestFixRoundOtherAnswerResumesFix(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	_, r := toFixRun(t, h, tk)
	n, err := h.o.ToolSubmitQuestions(h.ctx, r.ID(), reverifyTree(), domain.PurposeFollowUp)
	if err != nil {
		t.Fatal(err)
	}
	r.Sess.Finish(agent.Event{})
	h.waitState(tk.ID, domain.StatusNeedsInput, domain.StageFix)
	h.answerAndSubmit(tk.ID, n, "next", domain.Answer{OptionIDs: []string{"retry"}})
	if r2 := h.nextRun(); r2.Info.Stage != domain.StageFix {
		t.Fatalf("run = %s, want fix", r2.Info.Stage)
	}
}

// Re-verify sends a ticket in fix to CI on its current head: an open round
// is cancelled, a working run is stopped (not parked in the backlog), and
// the fix-round count stays. It is refused where it does not apply.
func TestReverify(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	b := h.nextRun()
	if _, err := h.o.Reverify(h.ctx, tk.ID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("re-verify of a build without a PR: err = %v", err)
	}
	commit(t, b.Info.Workdir, "feature.txt", "v1\n")
	pr, err := h.o.ToolOpenPR(h.ctx, b.ID(), "Add dark mode", "body", true)
	if err != nil {
		t.Fatal(err)
	}
	b.Sess.Finish(agent.Event{})
	h.waitState(tk.ID, domain.StatusWaiting, domain.StageCI)
	if _, err := h.o.Reverify(h.ctx, tk.ID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("re-verify while waiting for CI: err = %v", err)
	}

	// A working fix run.
	h.gh.setCI(pr.Number, "failure")
	r := h.nextRun()
	rerunCI(h, pr.Number)
	got, err := h.o.Reverify(h.ctx, tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Stage != domain.StageCI || got.Status != domain.StatusWaiting {
		t.Fatalf("after re-verify: %s/%s", got.Status, got.Stage)
	}
	if !r.Sess.isEnded() {
		t.Fatal("the working run was not stopped")
	}
	h.waitInactive(tk.ID)
	got = h.ticket(tk.ID)
	if got.Stage != domain.StageCI || got.Status != domain.StatusWaiting || got.FixRounds != 1 {
		t.Fatalf("after the stopped run settled: %s/%s rounds %d", got.Status, got.Stage, got.FixRounds)
	}

	// A fix waiting on a round.
	h.gh.setCI(pr.Number, "failure")
	r2 := h.nextRun()
	if _, err := h.o.ToolSubmitQuestions(h.ctx, r2.ID(), reverifyTree(), domain.PurposeFollowUp); err != nil {
		t.Fatal(err)
	}
	r2.Sess.Finish(agent.Event{})
	h.waitState(tk.ID, domain.StatusNeedsInput, domain.StageFix)
	rerunCI(h, pr.Number)
	if _, err := h.o.Reverify(h.ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	if rd, _ := h.o.OpenRound(h.ctx, tk.ID); rd != nil {
		t.Fatalf("round %d still open", rd.N)
	}
	h.gh.setCI(pr.Number, "success")
	if v := h.nextRun(); v.Info.Stage != domain.StageVerify {
		t.Fatalf("run = %s, want verify", v.Info.Stage)
	}
	if got := h.ticket(tk.ID); got.FixRounds != 2 {
		t.Fatalf("fix rounds = %d, want 2", got.FixRounds)
	}
}

// The loop guard fails a ticket on the 4th run of one stage with no new
// commit on the PR, with a note naming the stage and the count, and sends a
// notification.
func TestLoopGuard(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	n, r := toFixRun(t, h, tk)
	head, _ := h.gh.Pull(h.ctx, "", n)
	for i := 1; i <= maxLoopRuns; i++ {
		rd, err := h.o.ToolSubmitQuestions(h.ctx, r.ID(), reverifyTree(), domain.PurposeFollowUp)
		if err != nil {
			t.Fatal(err)
		}
		r.Sess.Finish(agent.Event{})
		if i == maxLoopRuns {
			break
		}
		h.waitState(tk.ID, domain.StatusNeedsInput, domain.StageFix)
		if got := h.ticket(tk.ID); got.LoopRuns != i {
			t.Fatalf("after run %d: loop runs %d", i, got.LoopRuns)
		}
		h.answerAndSubmit(tk.ID, rd, "next", domain.Answer{OptionIDs: []string{"retry"}})
		r = h.nextRun()
	}
	got := h.waitTicket(tk.ID, "failed", func(t domain.Ticket) bool { return t.Status == domain.StatusFailed })
	want := "4 fix runs in a row with no new commit on the PR (head " + shortSHA(head.HeadSHA) + ")"
	if got.Stage != domain.StageFix || got.StatusNote != want {
		t.Fatalf("ticket %s note %q, want %q", got.Stage, got.StatusNote, want)
	}
	if rd, _ := h.o.OpenRound(h.ctx, tk.ID); rd != nil {
		t.Fatalf("round %d still open", rd.N)
	}
	if c := h.notes.count(domain.NotifyRunFailed); c != 1 {
		t.Fatalf("run_failed notifications = %d, want 1", c)
	}
	// Retry starts the count again.
	if _, err := h.o.RetryTicket(h.ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	if got := h.ticket(tk.ID); got.LoopRuns != 0 {
		t.Fatalf("loop runs after retry = %d", got.LoopRuns)
	}
}

// A stopped run does not count, and a new commit starts the count again.
func TestLoopGuardCountsOnlyAgentEndsWithoutCommits(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	_, r := toFixRun(t, h, tk)
	if _, err := h.o.ToolSubmitQuestions(h.ctx, r.ID(), reverifyTree(), domain.PurposeFollowUp); err != nil {
		t.Fatal(err)
	}
	r.Sess.Finish(agent.Event{})
	h.waitState(tk.ID, domain.StatusNeedsInput, domain.StageFix)
	if got := h.ticket(tk.ID); got.LoopRuns != 1 || got.LoopStage != domain.StageFix {
		t.Fatalf("loop = %s %d", got.LoopStage, got.LoopRuns)
	}
	h.answerAndSubmit(tk.ID, 1, "next", domain.Answer{OptionIDs: []string{"retry"}})
	r = h.nextRun()
	if err := h.o.Stop(h.ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	got := h.waitState(tk.ID, domain.StatusBacklog, domain.StageFix)
	if got.LoopRuns != 1 {
		t.Fatalf("loop runs after a stop = %d, want 1", got.LoopRuns)
	}
	if _, err := h.o.StartTicket(h.ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	r = h.nextRun()
	commit(t, r.Info.Workdir, "feature.txt", "fixed\n")
	if _, err := h.o.ToolPushBranch(h.ctx, r.ID()); err != nil {
		t.Fatal(err)
	}
	r.Sess.Finish(agent.Event{})
	got = h.waitState(tk.ID, domain.StatusWaiting, domain.StageCI)
	if got.LoopRuns != 0 || got.LoopStage != "" {
		t.Fatalf("loop after moving to CI = %s %d", got.LoopStage, got.LoopRuns)
	}
}

// An agent may push a branch whose only .github/ changes are the user's
// commits on it, and may merge the default branch's; it may not change,
// add, delete or revert a file under .github/ itself.
func TestPushJudgesOnlyTheAgentsWorkflowChanges(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	r := h.nextRun()
	wd := r.Info.Workdir
	branch, err := currentBranch(h.ctx, wd)
	if err != nil {
		t.Fatal(err)
	}
	commit(t, wd, "feature.txt", "v1\n")
	if _, err := h.o.ToolPushBranch(h.ctx, r.ID()); err != nil {
		t.Fatal(err)
	}
	// The user's own workflow commit on the branch, pulled into the clone.
	user := externalPush(t, h, branch, ".github/workflows/user.yml")
	pull := func(ref string) {
		t.Helper()
		mustGit(t, wd, "fetch", "-q", h.gh.origin, ref)
	}
	pull(branch)
	mustGit(t, wd, "merge", "-q", "--ff-only", "FETCH_HEAD")
	commit(t, wd, "feature.txt", "v2\n")
	if _, err := h.o.ToolPushBranch(h.ctx, r.ID()); err != nil {
		t.Fatalf("push over the user's workflow commit: %v", err)
	}
	good := mustGit(t, wd, "rev-parse", "HEAD")

	refused := map[string]func(){
		"edit": func() { commit(t, wd, ".github/workflows/user.yml", "on: push\n") },
		"add":  func() { commit(t, wd, ".github/workflows/new.yml", "on: push\n") },
		"delete": func() {
			mustGit(t, wd, "rm", "-q", ".github/workflows/user.yml")
			mustGit(t, wd, "commit", "-q", "-m", "drop")
		},
		"revert": func() { mustGit(t, wd, "revert", "--no-edit", user) },
	}
	for name, change := range refused {
		change()
		if _, err := h.o.ToolPushBranch(h.ctx, r.ID()); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), ".github/") {
			t.Errorf("%s of a workflow: err = %v", name, err)
		}
		mustGit(t, wd, "reset", "-q", "--hard", good)
	}

	// A workflow change on main, merged into the branch, is not the agent's.
	h.o.Drain(true)
	externalPush(t, h, "main", ".github/workflows/main.yml")
	pull("main")
	mustGit(t, wd, "merge", "-q", "--no-edit", "FETCH_HEAD")
	if _, err := h.o.ToolPushBranch(h.ctx, r.ID()); err != nil {
		t.Fatalf("push of a merge of main: %v", err)
	}
	h.o.Drain(false)
	_ = tk
}

// A fix round can carry a patch file: the round lists it, the ticket's files
// name it, and only the ticket's own artifacts are accepted.
func TestRoundCarriesAPatch(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	_, r := toFixRun(t, h, tk)
	writeFile(t, filepath.Join(r.Info.Workdir, ".ship", "g", "0001-ci.patch"), "From 1 Mon\nSubject: ci\n")
	id, err := h.o.ToolUploadArtifact(h.ctx, r.ID(), ".ship/g/0001-ci.patch")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.o.ToolSubmitQuestions(h.ctx, r.ID(), reverifyTree(), domain.PurposeFollowUp, "nope"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown file: err = %v", err)
	}
	n, err := h.o.ToolSubmitQuestions(h.ctx, r.ID(), reverifyTree(), domain.PurposeFollowUp, id)
	if err != nil {
		t.Fatal(err)
	}
	rd, err := h.st.Round(h.ctx, tk.ID, n)
	if err != nil || len(rd.Files) != 1 || rd.Files[0] != id {
		t.Fatalf("round files = %v, %v", rd.Files, err)
	}
	tc, err := h.o.ticketContext(h.ctx, tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	files, err := h.o.ticketFiles(h.ctx, tc)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range files {
		if f.ID == id {
			found = f.Name == "0001-ci.patch" && strings.Join(f.From, ";") == "round 1" && f.Link != ""
		}
	}
	if !found {
		t.Fatalf("the patch is not among the ticket's files: %+v", files)
	}
	r.Sess.Finish(agent.Event{})
}

// Right after the agent's own push, GitHub may still report the head from
// before it: that is not a push by the user, and the fix round stays open.
func TestStaleHeadAfterAgentPushIsNotAUserPush(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	n, r := toFixRun(t, h, tk)
	before, _ := h.gh.Pull(h.ctx, "", n)
	commit(t, r.Info.Workdir, "feature.txt", "fix\n")
	if _, err := h.o.ToolPushBranch(h.ctx, r.ID()); err != nil {
		t.Fatal(err)
	}
	if _, err := h.o.ToolSubmitQuestions(h.ctx, r.ID(), reverifyTree(), domain.PurposeFollowUp); err != nil {
		t.Fatal(err)
	}
	h.gh.update(n, func(p *PullState) { p.HeadSHA = before.HeadSHA }) // GitHub lags
	r.Sess.Finish(agent.Event{})
	h.waitState(tk.ID, domain.StatusNeedsInput, domain.StageFix)
	time.Sleep(100 * time.Millisecond) // many CI polls
	if got := h.ticket(tk.ID); got.Status != domain.StatusNeedsInput || got.Stage != domain.StageFix {
		t.Fatalf("after a stale head: %s/%s note %q", got.Status, got.Stage, got.StatusNote)
	}
	if rd, _ := h.o.OpenRound(h.ctx, tk.ID); rd == nil {
		t.Fatal("the fix round was cancelled")
	}
}
