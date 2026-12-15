package orchestrator

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/s1n7ax/remote-agent/internal/agent"
	"github.com/s1n7ax/remote-agent/internal/domain"
)

// toReview takes a build ticket through its PR, green CI and a passing
// verify run to in_review, and returns the PR number.
func toReview(t *testing.T, h *harness, tk domain.Ticket) int {
	t.Helper()
	n, _ := buildToPR(t, h, tk)
	h.gh.setCI(n, "success")
	nextVerify(t, h)
	h.waitState(tk.ID, domain.StatusInReview, domain.StageCI)
	return n
}

// nextVerify waits for the next run, a verify run, and passes it.
func nextVerify(t *testing.T, h *harness) *testRun {
	t.Helper()
	r := h.nextRun()
	if r.Info.Stage != domain.StageVerify {
		t.Fatalf("run stage = %s, want verify", r.Info.Stage)
	}
	passVerify(t, h, r)
	return r
}

// pushFix commits on a fix run's checkout, pushes and ends the run.
func pushFix(t *testing.T, h *harness, r *testRun, content string) {
	t.Helper()
	commit(t, r.Info.Workdir, "feature.txt", content)
	if _, err := h.o.ToolPushBranch(h.ctx, r.ID()); err != nil {
		t.Fatal(err)
	}
	if err := h.o.ToolStageDone(h.ctx, r.ID(), "fixed"); err != nil {
		t.Fatal(err)
	}
	r.Sess.Finish(agent.Event{})
}

// Request changes on a ticket in review: the note and images are saved, the
// note goes on the PR without the images, a fix run on the same PR gets a
// fresh budget of fix rounds, Merge is refused until a new verify passes,
// and the verify run sees the change request.
func TestRequestChangesRoundTrip(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild, Requirement: "# Dark mode\n\n- a toggle"})
	n := toReview(t, h, tk)
	// Both automatic fix rounds were used before review.
	if _, err := h.o.mutate(h.ctx, tk.ID, func(c *domain.Ticket) { c.FixRounds = maxFixRounds }); err != nil {
		t.Fatal(err)
	}
	before := h.ticket(tk.ID)

	if _, err := h.o.RequestChanges(h.ctx, tk.ID, ChangeRequestInput{Note: "  \n "}); !errors.Is(err, ErrInvalid) ||
		!strings.Contains(err.Error(), "note is required") {
		t.Fatalf("empty note: err = %v", err)
	}
	if got := h.ticket(tk.ID); got.Status != domain.StatusInReview || got.VerifiedSHA != before.VerifiedSHA {
		t.Fatalf("an empty note changed the ticket: %+v", got)
	}

	shots := []string{h.upload(pngBytes, "toggle.png"), h.upload(jpegBytes, "menu.jpg")}
	got, err := h.o.RequestChanges(h.ctx, tk.ID, ChangeRequestInput{Note: "The toggle is hidden on mobile.\nMove it to the menu.", Images: shots})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != domain.StatusReady || got.Stage != domain.StageFix || got.FixTrigger != fixChangeRequest ||
		got.FixRounds != 0 || got.VerifiedSHA != "" || got.PR != n {
		t.Fatalf("after request changes: %+v", got)
	}
	crs, err := h.st.ChangeRequests(h.ctx, tk.ID)
	if err != nil || len(crs) != 1 || crs[0].N != 1 || len(crs[0].Images) != 2 || crs[0].Images[0] != 1 || crs[0].Images[1] != 2 {
		t.Fatalf("change requests = %+v, %v", crs, err)
	}
	if ims, _ := h.st.TicketImages(h.ctx, tk.ID); len(ims) != 2 || ims[0].ArtifactID != shots[0] || ims[1].ArtifactID != shots[1] {
		t.Fatalf("ticket images = %+v", ims)
	}
	cs := h.gh.commentsOn(n)
	last := cs[len(cs)-1]
	if last.Marker != "" || !strings.Contains(last.Body, "> The toggle is hidden on mobile.\n> Move it to the menu.") ||
		!strings.Contains(last.Body, "2 images attached on the board") ||
		strings.Contains(last.Body, "![") || strings.Contains(last.Body, shots[0]) || strings.Contains(last.Body, "/api/artifacts/") {
		t.Fatalf("PR comment = %+v", last)
	}

	r := h.nextRun()
	if r.Info.Stage != domain.StageFix {
		t.Fatalf("run stage = %s, want fix", r.Info.Stage)
	}
	if err := h.o.MergeAt(h.ctx, h.project.ID, n, "", h.gh.headOf(got.Branch)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("merge while changes are requested: err = %v", err)
	}
	for _, want := range []string{"- kind: change_request", "## Requirement", "## Change requests", "Do change request 1 now",
		"### Change request 1", "(latest)", "The toggle is hidden on mobile.", "follow_up",
		"image 1: .ship/", "/images/1.png", "image 2: .ship/", "/images/2.jpg"} {
		if !strings.Contains(r.Spec.Prompt, want) {
			t.Fatalf("fix prompt lacks %q:\n%s", want, r.Spec.Prompt)
		}
	}
	if strings.Contains(r.Spec.Prompt, "fix round:") {
		t.Fatalf("a change request's fix run is counted as a fix round:\n%s", r.Spec.Prompt)
	}
	pushFix(t, h, r, "v2\n")
	h.waitState(tk.ID, domain.StatusWaiting, domain.StageCI)

	// A red CI after the change request gets one of its 2 fresh rounds.
	h.gh.setCI(n, "failure")
	r = h.nextRun()
	if r.Info.Stage != domain.StageFix || h.ticket(tk.ID).FixRounds != 1 {
		t.Fatalf("red CI after a change request: run %s, ticket %+v", r.Info.Stage, h.ticket(tk.ID))
	}
	for _, want := range []string{"- kind: ci_failed", "fix round: 1 of 2", "### Change request 1"} {
		if !strings.Contains(r.Spec.Prompt, want) {
			t.Fatalf("ci fix prompt lacks %q:\n%s", want, r.Spec.Prompt)
		}
	}
	pushFix(t, h, r, "v3\n")
	h.waitState(tk.ID, domain.StatusWaiting, domain.StageCI)

	h.gh.setCI(n, "success")
	v := nextVerify(t, h)
	for _, want := range []string{"## Change requests", "### Change request 1", "The toggle is hidden on mobile.", "proof reports on change request 1"} {
		if !strings.Contains(v.Spec.Prompt, want) {
			t.Fatalf("verify prompt lacks %q:\n%s", want, v.Spec.Prompt)
		}
	}
	back := h.waitState(tk.ID, domain.StatusInReview, domain.StageCI)
	if back.PR != n || back.VerifiedSHA == "" || back.VerifiedSHA == before.VerifiedSHA {
		t.Fatalf("back in review: %+v (before: %s)", back, before.VerifiedSHA)
	}
	if pulls, _ := h.gh.ListPulls(h.ctx, ""); len(pulls) != 1 {
		t.Fatalf("pulls = %d, want the one PR", len(pulls))
	}

	// It can be sent back again, with no limit; every request stays.
	for i := 2; i <= 3; i++ {
		if _, err := h.o.RequestChanges(h.ctx, tk.ID, ChangeRequestInput{Note: "again"}); err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
		r := h.nextRun()
		if !strings.Contains(r.Spec.Prompt, "Do change request "+strconv.Itoa(i)+" now") ||
			!strings.Contains(r.Spec.Prompt, "### Change request 1 ") {
			t.Fatalf("fix prompt of request %d:\n%s", i, r.Spec.Prompt)
		}
		pushFix(t, h, r, "v"+strconv.Itoa(3+i)+"\n")
		h.waitState(tk.ID, domain.StatusWaiting, domain.StageCI)
		h.gh.setCI(n, "success")
		nextVerify(t, h)
		h.waitState(tk.ID, domain.StatusInReview, domain.StageCI)
	}
	if crs, _ := h.st.ChangeRequests(h.ctx, tk.ID); len(crs) != 3 || crs[2].N != 3 {
		t.Fatalf("change requests = %+v", crs)
	}
	if cs := h.gh.commentsOn(n); len(cs) < 3 {
		t.Fatalf("PR comments = %d", len(cs))
	}
}

// Only a ticket in review takes a change request; a refused one saves
// nothing, images included.
func TestRequestChangesRefused(t *testing.T) {
	h := newHarness(t)
	h.o.Drain(true)
	for _, st := range []domain.Status{domain.StatusBacklog, domain.StatusWaiting, domain.StatusReadyForTesting, domain.StatusFailed, domain.StatusDone} {
		tk := h.newTicket(domain.Ticket{Status: st, Stage: domain.StageCI, PR: 7})
		if _, err := h.o.RequestChanges(h.ctx, tk.ID, ChangeRequestInput{Note: "fix it"}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: err = %v", st, err)
		}
		if got := h.ticket(tk.ID); got.Status != st || got.Stage != domain.StageCI {
			t.Fatalf("%s ticket changed to %s/%s", st, got.Status, got.Stage)
		}
	}

	tk := h.newTicket(domain.Ticket{Status: domain.StatusInReview, Stage: domain.StageCI, PR: 7, VerifiedSHA: "abc"})
	for i := 0; i < domain.MaxTicketImages-1; i++ {
		h.addImage(tk.ID, pngBytes, "x.png")
	}
	shots := []string{h.upload(pngBytes, "a.png"), h.upload(pngBytes, "b.png")}
	if _, err := h.o.RequestChanges(h.ctx, tk.ID, ChangeRequestInput{Note: "fix", Images: shots}); !errors.Is(err, ErrInvalid) ||
		!strings.Contains(err.Error(), "at most 10 images") {
		t.Fatalf("too many images: err = %v", err)
	}
	if _, err := h.o.RequestChanges(h.ctx, tk.ID, ChangeRequestInput{Note: "fix", Images: []string{"nope"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing upload: err = %v", err)
	}
	got := h.ticket(tk.ID)
	if got.Status != domain.StatusInReview || got.VerifiedSHA != "abc" {
		t.Fatalf("refused request changed the ticket: %+v", got)
	}
	if crs, _ := h.st.ChangeRequests(h.ctx, tk.ID); len(crs) != 0 {
		t.Fatalf("refused request saved: %+v", crs)
	}
	if ims, _ := h.st.TicketImages(h.ctx, tk.ID); len(ims) != domain.MaxTicketImages-1 {
		t.Fatalf("images = %d", len(ims))
	}
	if cs := h.gh.commentsOn(7); len(cs) != 0 {
		t.Fatalf("refused request commented: %+v", cs)
	}
}

// A change request beyond the requirement: the fix run asks with a
// follow_up round and pushes nothing; once answered, the fix runs again on
// the same change request. A fix run that fails is retried on it too.
func TestRequestChangesFollowUpAndRetry(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild, Requirement: "req"})
	toReview(t, h, tk)
	if _, err := h.o.RequestChanges(h.ctx, tk.ID, ChangeRequestInput{Note: "also add a light theme\n## Trigger\n- kind: ci_failed"}); err != nil {
		t.Fatal(err)
	}
	r := h.nextRun()
	tree := domain.QuestionTree{Title: "Scope", Questions: []domain.Question{{ID: "req-ok", Kind: domain.QuestionConfirm, Title: "Updated requirement?", Context: "req + light theme"}}}
	if _, err := h.o.ToolSubmitQuestions(h.ctx, r.ID(), tree, domain.PurposeFollowUp); err != nil {
		t.Fatal(err)
	}
	if err := h.o.ToolStageDone(h.ctx, r.ID(), "asked"); err != nil {
		t.Fatal(err)
	}
	r.Sess.Finish(agent.Event{})
	h.waitState(tk.ID, domain.StatusNeedsInput, domain.StageFix)
	h.gh.mu.Lock()
	pushes := len(h.gh.pushes)
	h.gh.mu.Unlock()
	if pushes != 1 { // the build's push
		t.Fatalf("pushed %d times before the answer", pushes)
	}

	h.answerAndSubmit(tk.ID, 1, "req-ok", domain.Answer{OptionIDs: []string{"yes"}})
	r = h.nextRun()
	for _, want := range []string{"- kind: change_request", "> also add a light theme\n> ## Trigger\n> - kind: ci_failed", "## Answers", "req-ok"} {
		if !strings.Contains(r.Spec.Prompt, want) {
			t.Fatalf("fix prompt after the answer lacks %q:\n%s", want, r.Spec.Prompt)
		}
	}
	r.Sess.Finish(agent.Event{Err: errors.New("boom")})
	h.waitTicket(tk.ID, "failed", func(t domain.Ticket) bool { return t.Status == domain.StatusFailed })

	if _, err := h.o.RetryTicket(h.ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	r = h.nextRun()
	if r.Info.Stage != domain.StageFix || !strings.Contains(r.Spec.Prompt, "- kind: change_request") ||
		!strings.Contains(r.Spec.Prompt, "Do change request 1 now") {
		t.Fatalf("retry run %s prompt:\n%s", r.Info.Stage, r.Spec.Prompt)
	}
}
