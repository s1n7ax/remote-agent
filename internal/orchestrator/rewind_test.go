package orchestrator

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/s1n7ax/sprintmind/internal/agent"
	"github.com/s1n7ax/sprintmind/internal/domain"
)

func confirmTree(title string) domain.QuestionTree {
	return domain.QuestionTree{Title: title, Questions: []domain.Question{
		{ID: "pick", Kind: domain.QuestionSingle, Title: "Which one?",
			Options: []domain.Option{{ID: "a", Label: "A"}, {ID: "b", Label: "B"}}},
	}}
}

var pickA, pickB = domain.Answer{OptionIDs: []string{"a"}}, domain.Answer{OptionIDs: []string{"b"}}

// addRound stores a round straight in the database, completed with answers
// when given.
func (h *harness) addRound(ticketID int64, purpose domain.Purpose, stage domain.Stage, answers map[string]domain.Answer) domain.Round {
	h.t.Helper()
	rd, err := h.st.AddRound(h.ctx, domain.Round{TicketID: ticketID, Purpose: purpose, Stage: stage, Tree: confirmTree(string(purpose))})
	if err != nil {
		h.t.Fatal(err)
	}
	if answers != nil {
		now := h.clock.Now()
		rd.Answers, rd.CompletedAt = answers, &now
		if err := h.st.SaveRound(h.ctx, rd); err != nil {
			h.t.Fatal(err)
		}
	}
	return rd
}

// Round 1 is changed while the design round is open: round 2, the
// requirement, the decisions, the prototypes and the design run's commits go,
// and the redone design run sees only the new answers.
func TestRewindRoundOneDiscardsDesignWork(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Issue: 80})
	r1 := h.nextRun()
	if _, err := h.o.ToolSubmitQuestions(h.ctx, r1.ID(), confirmTree("Requirement"), domain.PurposeRequirement); err != nil {
		t.Fatal(err)
	}
	r1.Sess.Finish(agent.Event{Summary: "round 1"})
	h.waitState(tk.ID, domain.StatusNeedsInput, domain.StageExplore)
	h.waitInactive(tk.ID)
	h.answerAndSubmit(tk.ID, 1, "pick", pickA)

	r2 := h.nextRun()
	work := r2.Info.Workdir
	cur := h.ticket(tk.ID)
	goal := goalName(cur)
	base := mustGit(t, work, "rev-parse", "refs/remotes/origin/main")
	commit(t, work, "GLOSSARY.md", "old term\n")
	proto := filepath.Join(work, ".ship", goal, "prototypes", "sheet")
	mustGit(t, work, "worktree", "add", "-q", "-b", goal+"_prototype_sheet", proto)
	for _, err := range []error{
		h.o.ToolSubmitRequirement(h.ctx, r2.ID(), "# Old requirement\n"),
		h.o.ToolSubmitDecisions(h.ctx, r2.ID(), "# Old decisions\n"),
		h.o.ToolSubmitPrototypes(h.ctx, r2.ID(), []domain.Prototype{{Name: "sheet", Branch: goal + "_prototype_sheet"}, {Name: "list", Branch: goal + "_prototype_list"}}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.o.ToolSubmitQuestions(h.ctx, r2.ID(), confirmTree("Design"), domain.PurposeDesign); err != nil {
		t.Fatal(err)
	}
	r2.Sess.Finish(agent.Event{Summary: "round 2"})
	h.waitState(tk.ID, domain.StatusNeedsInput, domain.StageDesign)
	h.waitInactive(tk.ID)

	res, err := h.o.RewindRound(h.ctx, tk.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	got := h.ticket(tk.ID)
	if got.Status != domain.StatusNeedsInput || got.Stage != domain.StageExplore || got.StatusNote != "changing round 1" {
		t.Fatalf("after rewind: %s/%s %q", got.Status, got.Stage, got.StatusNote)
	}
	if res.Round.N != 1 || res.Round.CompletedAt != nil || res.Completed {
		t.Fatalf("rewind result round = %+v", res.Round)
	}
	if got.Requirement != "" || got.Decisions != "" {
		t.Fatalf("requirement %q / decisions %q kept", got.Requirement, got.Decisions)
	}
	if ps, _ := h.st.Prototypes(h.ctx, tk.ID); len(ps) != 0 {
		t.Fatalf("prototypes kept: %+v", ps)
	}
	rds, _ := h.st.Rounds(h.ctx, tk.ID)
	if len(rds) != 1 || rds[0].CompletedAt != nil || rds[0].Answers["pick"].OptionIDs[0] != "a" {
		t.Fatalf("rounds after rewind = %+v", rds)
	}
	if head := mustGit(t, work, "rev-parse", "HEAD"); head != base {
		t.Fatalf("goal branch at %s, want the base %s", head, base)
	}
	if br := mustGit(t, work, "rev-parse", "--abbrev-ref", "HEAD"); br != cur.Branch {
		t.Fatalf("checked out %q, want %q", br, cur.Branch)
	}
	if out := mustGit(t, work, "branch", "--list", goal+"_prototype_*"); out != "" {
		t.Fatalf("prototype branches kept: %q", out)
	}
	if _, err := os.Stat(filepath.Join(work, ".ship", goal)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("goal dir kept: %v", err)
	}
	if out := mustGit(t, work, "worktree", "list", "--porcelain"); strings.Contains(out, "prototype") {
		t.Fatalf("prototype worktree kept:\n%s", out)
	}
	h.noRun(50 * time.Millisecond)

	res = h.answerAndSubmit(tk.ID, 1, "pick", pickB)
	if res.Ticket.Status != domain.StatusReady || res.Ticket.Stage != domain.StageDesign {
		t.Fatalf("resubmit: %s/%s", res.Ticket.Status, res.Ticket.Stage)
	}
	cs := h.gh.commentsOn(80)
	if last := cs[len(cs)-1]; last.Marker != roundMarker(1) || !strings.Contains(last.Body, "B") {
		t.Fatalf("round 1 comment after resubmit = %+v", last)
	}
	r3 := h.nextRun()
	if r3.Info.Stage != domain.StageDesign {
		t.Fatalf("redone run = %s", r3.Info.Stage)
	}
	if !strings.Contains(r3.Spec.Prompt, "- next round: 2") || !strings.Contains(r3.Spec.Prompt, "pick — Which one?: B") ||
		strings.Contains(r3.Spec.Prompt, "Which one?: A") {
		t.Fatalf("redone prompt:\n%s", r3.Spec.Prompt)
	}
	if _, err := os.Stat(filepath.Join(work, ".ship", goal, "rounds", "2.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rounds/2.json: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(work, ".ship", goal, "rounds", "1.json"))
	if err != nil || !strings.Contains(string(raw), `"b"`) {
		t.Fatalf("rounds/1.json = %s, %v", raw, err)
	}
	r3.Sess.Finish(agent.Event{Err: errors.New("done with the test")})
	h.waitInactive(tk.ID)
}

// Round 2 is changed while the ticket waits for its build: only its answers
// change. Changing round 1 then withdraws round 2's issue comment. Once a
// build run exists, no round can be changed.
func TestRewindBeforeBuildAndAfter(t *testing.T) {
	h := newHarness(t)
	h.o.Drain(true)
	tk := h.newTicket(domain.Ticket{Status: domain.StatusReady, Stage: domain.StageBuild, Issue: 90, Requirement: "req", Decisions: "dec"})
	h.addRound(tk.ID, domain.PurposeRequirement, domain.StageDesign, map[string]domain.Answer{"pick": pickA})
	h.addRound(tk.ID, domain.PurposeDesign, domain.StageBuild, map[string]domain.Answer{"pick": pickA})

	res, err := h.o.RewindRound(h.ctx, tk.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	if res.Ticket.Status != domain.StatusNeedsInput || res.Ticket.Stage != domain.StageDesign ||
		res.Ticket.Requirement != "req" || res.Ticket.Decisions != "dec" {
		t.Fatalf("after rewinding round 2: %+v", res.Ticket)
	}
	if rd, _ := h.st.Round(h.ctx, tk.ID, 1); rd.CompletedAt == nil {
		t.Fatal("rewinding round 2 reopened round 1")
	}
	if len(h.gh.commentsOn(90)) != 0 {
		t.Fatal("rewinding round 2 touched the issue")
	}
	if _, err := h.o.RewindRound(h.ctx, tk.ID, 2); !errors.Is(err, ErrInvalid) {
		t.Fatalf("rewinding an open round: err = %v", err)
	}
	res = h.answerAndSubmit(tk.ID, 2, "pick", pickB)
	if res.Ticket.Status != domain.StatusReady || res.Ticket.Stage != domain.StageBuild {
		t.Fatalf("resubmit round 2: %s/%s", res.Ticket.Status, res.Ticket.Stage)
	}

	if _, err := h.o.RewindRound(h.ctx, tk.ID, 1); err != nil {
		t.Fatal(err)
	}
	if rds, _ := h.st.Rounds(h.ctx, tk.ID); len(rds) != 1 {
		t.Fatalf("rounds after rewinding round 1 = %d, want 1", len(rds))
	}
	if got := h.ticket(tk.ID); got.Requirement != "" || got.Decisions != "" || got.Stage != domain.StageExplore {
		t.Fatalf("after rewinding round 1: %+v", got)
	}
	cs := h.gh.commentsOn(90)
	last := cs[len(cs)-1]
	if last.Marker != roundMarker(2) || !strings.Contains(last.Body, "Round 2 was withdrawn") || strings.Contains(last.Body, "Which one?") {
		t.Fatalf("round 2 comment = %+v", last)
	}
	h.answerAndSubmit(tk.ID, 1, "pick", pickB)

	if _, err := h.st.CreateRun(h.ctx, domain.Run{TicketID: tk.ID, Stage: domain.StageBuild, Agent: domain.AgentFake, Status: domain.RunFailed}); err != nil {
		t.Fatal(err)
	}
	_, err = h.o.RewindRound(h.ctx, tk.ID, 1)
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "building has started") {
		t.Fatalf("rewind after a build run: err = %v", err)
	}
}

// Spend-cap rounds and won't-do tickets cannot be rewound.
func TestRewindRefusals(t *testing.T) {
	h := newHarness(t)
	h.o.Drain(true)
	tk := h.newTicket(domain.Ticket{Status: domain.StatusBacklog, Stage: domain.StageDesign})
	h.addRound(tk.ID, domain.PurposeRequirement, domain.StageDesign, map[string]domain.Answer{"pick": pickA})
	h.addRound(tk.ID, domain.PurposeSpendCap, domain.StageDesign, map[string]domain.Answer{"pick": pickA})

	if _, err := h.o.RewindRound(h.ctx, tk.ID, 2); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "spend-cap") {
		t.Fatalf("rewind a spend-cap round: err = %v", err)
	}
	if _, err := h.o.RewindRound(h.ctx, tk.ID, 3); err == nil {
		t.Fatal("rewound a round that does not exist")
	}
	if _, err := h.o.WontDo(h.ctx, tk.ID, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := h.o.RewindRound(h.ctx, tk.ID, 1); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "reopen it first") {
		t.Fatalf("rewind on a won't-do ticket: err = %v", err)
	}
	if _, err := h.o.Reopen(h.ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.o.RewindRound(h.ctx, tk.ID, 1); err != nil {
		t.Fatalf("rewind after reopen: %v", err)
	}
}

// Rewinding while the design run works stops it; the ticket ends in
// needs_input on the reopened round, not in the backlog, and what the run
// submitted after the rewind is dropped.
func TestRewindStopsActiveRun(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Status: domain.StatusReady, Stage: domain.StageDesign})
	h.addRound(tk.ID, domain.PurposeRequirement, domain.StageDesign, map[string]domain.Answer{"pick": pickA})
	r := h.nextRun()
	if err := h.o.ToolSubmitRequirement(h.ctx, r.ID(), "# Old\n"); err != nil {
		t.Fatal(err)
	}

	if _, err := h.o.RewindRound(h.ctx, tk.ID, 1); err != nil {
		t.Fatal(err)
	}
	h.waitInactive(tk.ID)
	if st := h.run(r.ID()).Status; st != domain.RunStopped {
		t.Fatalf("run status = %s", st)
	}
	got := h.ticket(tk.ID)
	if got.Status != domain.StatusNeedsInput || got.Stage != domain.StageExplore || got.Requirement != "" {
		t.Fatalf("after rewind of a running ticket: %s/%s %q req=%q", got.Status, got.Stage, got.StatusNote, got.Requirement)
	}
	if rd, _ := h.o.OpenRound(h.ctx, tk.ID); rd == nil || rd.N != 1 {
		t.Fatalf("open round = %+v", rd)
	}
	h.noRun(50 * time.Millisecond)
}

// A rewind that lands while a run is starting stops it, and the ticket stays
// on the reopened round.
func TestRewindWhileRunStarts(t *testing.T) {
	h := newHarness(t)
	h.o.Drain(true)
	tk := h.newTicket(domain.Ticket{Status: domain.StatusReady, Stage: domain.StageDesign})
	h.addRound(tk.ID, domain.PurposeRequirement, domain.StageDesign, map[string]domain.Answer{"pick": pickA})
	stale := h.ticket(tk.ID)
	if _, err := h.o.RewindRound(h.ctx, tk.ID, 1); err != nil {
		t.Fatal(err)
	}
	if started, err := h.o.startRun(h.ctx, stale, userMessage{}, false); err != nil || !started {
		t.Fatalf("startRun = %v, %v", started, err)
	}
	r := <-h.runner.starts
	h.waitInactive(tk.ID)
	if !r.Sess.isEnded() {
		t.Fatal("the run of a rewound ticket kept going")
	}
	if got := h.ticket(tk.ID); got.Status != domain.StatusNeedsInput {
		t.Fatalf("ticket = %s %q", got.Status, got.StatusNote)
	}
}

// writeGoalDir rewrites rounds/, so a round that no longer exists, or is
// open again, leaves no file behind.
func TestGoalDirDropsStaleRounds(t *testing.T) {
	h := newHarness(t, withoutRun())
	tk := h.newTicket(domain.Ticket{Branch: "ra/1-x"})
	h.addRound(tk.ID, domain.PurposeRequirement, domain.StageDesign, map[string]domain.Answer{"pick": pickA})
	work := t.TempDir()
	stale := filepath.Join(work, ".ship", "x", "rounds", "2.json")
	writeFile(t, stale, "{}")
	tc, err := h.o.ticketContext(h.ctx, tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeGoalDir(work, tc, h.o.ArtifactPath); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale round file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(work, ".ship", "x", "rounds", "1.json")); err != nil {
		t.Fatal(err)
	}
}
