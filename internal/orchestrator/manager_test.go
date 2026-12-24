package orchestrator

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/s1n7ax/sprintmind/internal/agent"
	"github.com/s1n7ax/sprintmind/internal/agent/claude"
	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/store"
)

// A Manager reply starts at once with every run slot busy, works in its own
// clone of the default branch with read tools only, and leaves the board
// and the ticket runs alone.
func TestManagerAnswersOnTopOfTheRunLimit(t *testing.T) {
	h := newHarness(t)
	a := h.newTicket(domain.Ticket{Title: "Dark mode", Stage: domain.StageBuild})
	b := h.newTicket(domain.Ticket{Title: "Export CSV", Stage: domain.StageBuild})
	ra, rb := h.nextRun(), h.nextRun()
	if h.o.ActiveRuns() != h.cfg.MaxParallelRuns {
		t.Fatalf("active runs = %d, want every slot busy", h.o.ActiveRuns())
	}
	queued := h.newTicket(domain.Ticket{Title: "Waits for a slot", Stage: domain.StageBuild})

	// Asked from an API request, whose context ends when it returns.
	reqCtx, cancel := context.WithCancel(h.ctx)
	c, err := h.o.StartConversation(reqCtx, h.project.ID, NewConversation{ManagerMessage: ManagerMessage{Text: "what's on the board?"}})
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	r := h.nextRun()
	if r.Ctx.Err() != nil {
		t.Fatal("the reply runs on the request's context and dies with it")
	}
	if r.Info.TicketID != c.ID || !r.Info.Manager || r.Info.Stage != domain.StageManager {
		t.Fatalf("run = %+v, want the conversation's Manager run", r.Info)
	}
	if c.Kind != domain.KindManager || c.Title != "what's on the board?" || c.Issue != 0 {
		t.Fatalf("conversation = %+v", c)
	}
	if len(h.gh.issues) != 0 {
		t.Fatalf("issues = %d; a conversation must not open one", len(h.gh.issues))
	}
	if r.Spec.Prompt != "what's on the board?" || !strings.Contains(r.Spec.SystemPrompt, "acme/demo") ||
		!strings.Contains(r.Spec.SystemPrompt, "never change anything") ||
		!strings.Contains(r.Spec.SystemPrompt, "bare number the user gives you") {
		t.Fatalf("prompt = %q\nsystem = %q", r.Spec.Prompt, r.Spec.SystemPrompt)
	}
	if want := h.o.workDir(c); r.Spec.Workdir != want {
		t.Fatalf("workdir = %s, want the conversation's own clone %s", r.Spec.Workdir, want)
	}
	if br := mustGit(t, r.Spec.Workdir, "rev-parse", "--abbrev-ref", "HEAD"); br != "main" {
		t.Fatalf("the Manager's clone is on %q, want main", br)
	}
	if r.Spec.Env["PATH"] != h.cfg.SandboxPATH {
		t.Fatalf("PATH = %q, want the ticket runs' %q", r.Spec.Env["PATH"], h.cfg.SandboxPATH)
	}
	h.noRun(100 * time.Millisecond) // the queued ticket still waits for a slot
	if got := h.ticket(queued.ID).Status; got != domain.StatusReady {
		t.Fatalf("queued ticket = %s", got)
	}

	board, err := h.o.ToolBoard(h.ctx, r.ID())
	if err != nil {
		t.Fatal(err)
	}
	items := board.(map[string]any)["tickets"].([]BoardItem)
	if len(items) != 3 {
		t.Fatalf("board = %+v, want the 3 tickets and no conversation", items)
	}
	for _, it := range items {
		if it.Link != h.o.ticketLink(h.ticket(it.ID)) || !strings.HasPrefix(it.Link, "http://test/#/p/") {
			t.Fatalf("board item link = %q", it.Link)
		}
	}
	if _, err := h.o.ToolTicketInfo(h.ctx, r.ID(), c.ID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("ticket on a conversation: err = %v", err)
	}
	info, err := h.o.ToolTicketInfo(h.ctx, r.ID(), a.ID)
	if err != nil || info.(TicketInfo).Ticket.Title != "Dark mode" || len(info.(TicketInfo).Runs) != 1 {
		t.Fatalf("ticket = %+v, %v", info, err)
	}
	// Every tool that changes something refuses a Manager run.
	refused := map[string]error{}
	_, refused["submit_questions"] = h.o.ToolSubmitQuestions(h.ctx, r.ID(), requirementTree(), domain.PurposeFollowUp)
	refused["comment"] = h.o.ToolComment(h.ctx, r.ID(), "hi", 1)
	_, refused["push_branch"] = h.o.ToolPushBranch(h.ctx, r.ID())
	_, refused["open_pr"] = h.o.ToolOpenPR(h.ctx, r.ID(), "t", "b", true)
	refused["stage_done"] = h.o.ToolStageDone(h.ctx, r.ID(), "x")
	_, refused["create_issue"] = h.o.ToolWriteRepo(r.ID())
	_, refused["notify"] = h.o.ToolNotify(h.ctx, r.ID(), "t", "b", "k", nil)
	for tool, err := range refused {
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%s on a Manager run: err = %v, want a refusal", tool, err)
		}
	}

	r.Sess.Emit(agent.Event{Log: &domain.RunEvent{Kind: domain.EventText, Text: "Two tickets are working: #1 and #2."}})
	r.Sess.Finish(agent.Event{Summary: "listed"})
	h.waitState(c.ID, domain.StatusDone, domain.StageManager)
	h.waitInactive(c.ID)
	if ra.Sess.isEnded() || rb.Sess.isEnded() {
		t.Fatal("a ticket run was stopped by the Manager")
	}
	for _, tk := range []domain.Ticket{a, b} {
		if got := h.ticket(tk.ID).Status; got != domain.StatusWorking {
			t.Fatalf("ticket %d = %s", tk.ID, got)
		}
	}

	// The next message continues the conversation with what was said.
	if err := h.o.Ask(h.ctx, c.ID, ManagerMessage{Text: "and which one is oldest?"}); err != nil {
		t.Fatal(err)
	}
	r2 := h.nextRun()
	for _, want := range []string{"## Our conversation so far", "what's on the board?", "Two tickets are working", "and which one is oldest?"} {
		if !strings.Contains(r2.Spec.Prompt, want) {
			t.Fatalf("second prompt lacks %q:\n%s", want, r2.Spec.Prompt)
		}
	}
	// A message during the reply goes into it.
	if err := h.o.Ask(h.ctx, c.ID, ManagerMessage{Text: "also the newest"}); err != nil {
		t.Fatal(err)
	}
	if got := r2.Sess.sent; len(got) != 1 || got[0] != "also the newest" {
		t.Fatalf("sent = %v", got)
	}
	if err := h.o.Stop(h.ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	h.waitInactive(c.ID)
	if got := h.run(r2.ID()).Status; got != domain.RunStopped {
		t.Fatalf("stopped reply = %s", got)
	}
	evs, err := h.st.TicketEvents(h.ctx, c.ID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var users []string
	for _, ev := range evs {
		if ev.Kind == domain.EventUser {
			users = append(users, ev.Text)
		}
	}
	if len(users) != 2 || users[0] != "what's on the board?" || users[1] != "and which one is oldest?" {
		t.Fatalf("user messages in the conversation = %v", users)
	}
	ts, _ := h.st.ProjectTickets(h.ctx, h.project.ID)
	for _, tk := range ts {
		if tk.Kind == domain.KindManager {
			t.Fatal("a conversation is on the board")
		}
	}
}

// Claude conversations resume the previous reply's session; two
// conversations are kept apart, and a deleted one is gone with its clone.
func TestManagerConversationsResumeAndDelete(t *testing.T) {
	h := newHarness(t)
	if _, err := h.st.CreateAccount(h.ctx, domain.Account{Label: "a"}, "token-a"); err != nil {
		t.Fatal(err)
	}
	first, err := h.o.StartConversation(h.ctx, h.project.ID, NewConversation{ManagerMessage: ManagerMessage{Text: "hello"}, Agent: domain.AgentClaude})
	if err != nil {
		t.Fatal(err)
	}
	r := h.nextRun()
	wantManagerTools(t, r.Spec)
	r.Sess.Emit(agent.Event{SessionID: "sess-m1"})
	r.Sess.Finish(agent.Event{Summary: "hi"})
	h.waitInactive(first.ID)

	second, err := h.o.StartConversation(h.ctx, h.project.ID, NewConversation{ManagerMessage: ManagerMessage{Text: "another topic"}, Agent: domain.AgentClaude})
	if err != nil {
		t.Fatal(err)
	}
	r2 := h.nextRun()
	if r2.Spec.Resume != "" || r2.Spec.Prompt != "another topic" {
		t.Fatalf("a new conversation resumed %q with %q", r2.Spec.Resume, r2.Spec.Prompt)
	}
	r2.Sess.Finish(agent.Event{})
	h.waitInactive(second.ID)
	cs, err := h.st.Conversations(h.ctx, h.project.ID, domain.StageManager)
	if err != nil || len(cs) != 2 {
		t.Fatalf("conversations = %d, %v", len(cs), err)
	}

	if err := h.o.Ask(h.ctx, first.ID, ManagerMessage{Text: "go on"}); err != nil {
		t.Fatal(err)
	}
	r3 := h.nextRun()
	if r3.Spec.Resume != "sess-m1" || r3.Spec.Prompt != "go on" {
		t.Fatalf("resume = %q, prompt = %q; want the first conversation's session", r3.Spec.Resume, r3.Spec.Prompt)
	}
	wantManagerTools(t, r3.Spec) // a follow-up too
	work := r3.Spec.Workdir
	// Deleting stops the reply and removes the conversation and its clone.
	if err := h.o.DeleteConversation(h.ctx, first.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.Ticket(h.ctx, first.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("deleted conversation: err = %v", err)
	}
	if _, err := os.Stat(work); !os.IsNotExist(err) {
		t.Fatalf("clone left after delete: %v", err)
	}
	if cs, _ := h.st.Conversations(h.ctx, h.project.ID, domain.StageManager); len(cs) != 1 || cs[0].ID != second.ID {
		t.Fatalf("conversations after delete = %+v", cs)
	}
	if err := h.o.Ask(h.ctx, first.ID, ManagerMessage{Text: "still there?"}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("ask a deleted conversation: err = %v", err)
	}
}

// Deleting a notice's conversation keeps the notice remembered (the same
// unchanged problem stays quiet) unless the delete forgets it, and then the
// next check that still finds it notifies again in a new conversation.
func TestDeleteNoticeConversation(t *testing.T) {
	h := newHarness(t)
	notice := domain.Notice{ProjectID: h.project.ID, Key: "failed:#1", Title: "#1 failed", Body: "build failed"}
	report := func() bool {
		t.Helper()
		sent, err := h.o.notice(h.ctx, h.project, notice)
		if err != nil {
			t.Fatal(err)
		}
		return sent
	}
	holder := func() int64 {
		t.Helper()
		n, ok, err := h.st.Notice(h.ctx, h.project.ID, notice.Key)
		if err != nil || !ok {
			t.Fatalf("notice remembered = %v, %v", ok, err)
		}
		return n.ConversationID
	}
	if !report() {
		t.Fatal("a new problem was not notified")
	}

	// Unticked: the conversation goes, the notice stays, nothing is sent again.
	if err := h.o.DeleteConversation(h.ctx, holder(), false); err != nil {
		t.Fatal(err)
	}
	if report() || h.notes.count(domain.NotifyNotice) != 1 {
		t.Fatal("an unchanged problem notified again after its conversation was deleted")
	}
	if n, _, _ := h.st.Notice(h.ctx, h.project.ID, notice.Key); n.ConversationID != 0 {
		t.Fatalf("the remembered notice still names deleted conversation %d, whose id a new ticket may reuse", n.ConversationID)
	}
	if cs, _ := h.st.Conversations(h.ctx, h.project.ID, domain.StageManager); len(cs) != 0 {
		t.Fatalf("conversations = %+v, want none", cs)
	}

	// It changes: notified in a new conversation, as before.
	notice.Body = "build failed again"
	if !report() {
		t.Fatal("a changed problem was not notified")
	}
	newer := holder()

	// Ticked: forgotten, so the next report notifies again.
	if err := h.o.DeleteConversation(h.ctx, newer, true); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := h.st.Notice(h.ctx, h.project.ID, notice.Key); ok {
		t.Fatal("the notice is still remembered after forgetting it")
	}
	if !report() || h.notes.count(domain.NotifyNotice) != 3 {
		t.Fatal("a forgotten problem did not notify again")
	}
	if cs, _ := h.st.Conversations(h.ctx, h.project.ID, domain.StageManager); len(cs) != 1 || cs[0].ID != holder() {
		t.Fatalf("conversations = %+v, want the new notice's", cs)
	}

	// Forgetting with an older conversation of the same key keeps the
	// notice the newer conversation holds.
	notice.Body = "build failed a third time"
	older := holder()
	report()
	if err := h.o.DeleteConversation(h.ctx, older, true); err != nil {
		t.Fatal(err)
	}
	if report() {
		t.Fatal("deleting an older notice conversation forgot the newer one's notice")
	}
}

// "Delete all" deletes the confirmed conversations of one project, stopping
// a running reply first, forgetting the notices they hold when asked, and
// leaving other projects' conversations and created tickets alone.
func TestDeleteAllConversations(t *testing.T) {
	h := newHarness(t)
	other, err := h.st.CreateProject(h.ctx, domain.Project{Name: "other", Repo: "acme/other", DefaultBranch: "main", Agent: domain.AgentFake})
	if err != nil {
		t.Fatal(err)
	}
	idle, err := h.o.StartConversation(h.ctx, h.project.ID, NewConversation{ManagerMessage: ManagerMessage{Text: "hello"}})
	if err != nil {
		t.Fatal(err)
	}
	r := h.nextRun()
	r.Sess.Finish(agent.Event{})
	h.waitInactive(idle.ID)
	answering, err := h.o.StartConversation(h.ctx, h.project.ID, NewConversation{ManagerMessage: ManagerMessage{Text: "still going"}})
	if err != nil {
		t.Fatal(err)
	}
	ar := h.nextRun()
	if !h.o.IsActive(answering.ID) {
		t.Fatal("the reply is not running")
	}
	n := domain.Notice{ProjectID: h.project.ID, Key: "failed:#1", Title: "#1 failed", Body: "build failed"}
	if _, err := h.o.notice(h.ctx, h.project, n); err != nil {
		t.Fatal(err)
	}
	held, _, _ := h.st.Notice(h.ctx, h.project.ID, n.Key)
	elsewhere, err := h.o.StartConversation(h.ctx, other.ID, NewConversation{ManagerMessage: ManagerMessage{Text: "other project"}})
	if err != nil {
		t.Fatal(err)
	}
	er := h.nextRun()
	er.Sess.Finish(agent.Event{})
	h.waitInactive(elsewhere.ID)
	kept := h.newTicket(domain.Ticket{Title: "Stays on the board"})

	ids := []int64{idle.ID, answering.ID, held.ConversationID, elsewhere.ID, kept.ID, 9999}
	got, err := h.o.DeleteConversations(h.ctx, h.project.ID, ids, true)
	if err != nil || got != 3 {
		t.Fatalf("deleted = %d, %v; want 3", got, err)
	}
	if !ar.Sess.isEnded() {
		t.Fatal("the running reply was not stopped")
	}
	if cs, _ := h.st.Conversations(h.ctx, h.project.ID, domain.StageManager); len(cs) != 0 {
		t.Fatalf("conversations left = %+v", cs)
	}
	if cs, _ := h.st.Conversations(h.ctx, other.ID, domain.StageManager); len(cs) != 1 || cs[0].ID != elsewhere.ID {
		t.Fatalf("other project's conversations = %+v", cs)
	}
	if h.ticket(kept.ID).ID != kept.ID {
		t.Fatal("a board ticket was deleted")
	}
	if _, ok, _ := h.st.Notice(h.ctx, h.project.ID, n.Key); ok {
		t.Fatal("the notice was not forgotten")
	}
	if _, err := h.o.DeleteConversations(h.ctx, 9999, nil, false); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown project: err = %v", err)
	}
}

// With every Claude account at its limit the conversation says so, with
// the next reset, instead of waiting silently.
func TestManagerSaysWhenAccountsAreLimited(t *testing.T) {
	h := newHarness(t)
	reset := h.clock.Now().Add(3 * time.Hour)
	acc, err := h.st.CreateAccount(h.ctx, domain.Account{Label: "a"}, "token-a")
	if err != nil {
		t.Fatal(err)
	}
	acc.ExhaustedTill = &reset
	if err := h.st.UpdateAccount(h.ctx, acc); err != nil {
		t.Fatal(err)
	}
	c, err := h.o.StartConversation(h.ctx, h.project.ID, NewConversation{ManagerMessage: ManagerMessage{Text: "status?"}, Agent: domain.AgentClaude})
	if err != nil {
		t.Fatal(err)
	}
	h.noRun(100 * time.Millisecond)
	evs, _ := h.st.TicketEvents(h.ctx, c.ID, 0, 10)
	if len(evs) != 2 || evs[0].Kind != domain.EventUser || evs[1].Kind != domain.EventSystem ||
		!strings.Contains(evs[1].Text, "usage limit") || !strings.Contains(evs[1].Text, "resets "+reset.Add(time.Minute).Local().Format(time.RFC1123)) {
		t.Fatalf("events = %+v", evs)
	}
	if got := h.ticket(c.ID); got.Status != domain.StatusDone {
		t.Fatalf("conversation = %s", got.Status)
	}
	// Once an account is free the conversation continues.
	acc.ExhaustedTill = nil
	_ = h.st.UpdateAccount(h.ctx, acc)
	if err := h.o.Ask(h.ctx, c.ID, ManagerMessage{Text: "now?"}); err != nil {
		t.Fatal(err)
	}
	r := h.nextRun()
	if !strings.Contains(r.Spec.Prompt, "status?") || !strings.Contains(r.Spec.Prompt, "now?") {
		t.Fatalf("prompt = %q", r.Spec.Prompt)
	}
}

// Search finds a ticket by words from its log, not its title, with a link.
func TestManagerSearch(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Title: "Dark mode", Status: domain.StatusFailed, Requirement: "A toggle in the header"})
	run, err := h.st.CreateRun(h.ctx, domain.Run{TicketID: tk.ID, Stage: domain.StageBuild, Agent: domain.AgentFake, Status: domain.RunFailed, Error: "exit 1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.AddEvent(h.ctx, domain.RunEvent{RunID: run.ID, Kind: domain.EventToolResult, Text: "panic: assignment to entry in nil map"}); err != nil {
		t.Fatal(err)
	}
	h.newTicket(domain.Ticket{Title: "Export CSV", Status: domain.StatusBacklog})

	hits, err := h.o.search(h.ctx, h.project.ID, "Nil MAP assignment")
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].ID != tk.ID || hits[0].Link != h.o.ticketLink(tk) || hits[0].Fields[0] != "log" {
		t.Fatalf("hits = %+v", hits)
	}
	if hits, _ := h.o.search(h.ctx, h.project.ID, "toggle header"); len(hits) != 1 || hits[0].ID != tk.ID {
		t.Fatalf("requirement search = %+v", hits)
	}
	if hits, _ := h.o.search(h.ctx, h.project.ID, "toggle csv"); len(hits) != 0 {
		t.Fatalf("every word must match: %+v", hits)
	}
	if hits, _ := h.o.search(h.ctx, h.project.ID, "50%_off"); len(hits) != 0 {
		t.Fatalf("LIKE wildcards matched: %+v", hits)
	}
}

// A failed ticket is notified once; an unchanged board skips the check; a
// problem that is gone is forgotten and notifies again when it is back; and
// turning checks off stops them.
func TestBoardChecks(t *testing.T) {
	h := newHarness(t)
	old := h.clock.Now().Add(-25 * time.Hour)
	h.o.saveCheckState(h.ctx, h.project.ID, checkState{Last: old})
	failed := h.newTicket(domain.Ticket{Title: "Dark mode", Status: domain.StatusFailed, StatusNote: "build failed"})

	check := func() *testRun {
		t.Helper()
		r := h.nextRun()
		if r.Info.Stage != domain.StageCheck || !r.Info.Manager {
			t.Fatalf("run = %+v, want a board check", r.Info)
		}
		return r
	}
	r := check()
	for _, want := range []string{"notify", "failed for more than 24 hours", "## Already notified", "Nothing."} {
		if !strings.Contains(r.Spec.Prompt, want) {
			t.Fatalf("check prompt lacks %q:\n%s", want, r.Spec.Prompt)
		}
	}
	body := "[#1](http://test/#/p/1/t/1) failed: build failed."
	if msg, err := h.o.ToolNotify(h.ctx, r.ID(), "#1 failed", body, "failed:#1", []int64{failed.ID, 999}); err != nil || msg != "notified" {
		t.Fatalf("notify = %q, %v", msg, err)
	}
	if h.notes.count(domain.NotifyNotice) != 1 {
		t.Fatal("no push for the notice")
	}
	cs, _ := h.st.Conversations(h.ctx, h.project.ID, domain.StageManager)
	if len(cs) != 1 || cs[0].NoticeKey != "failed:#1" || cs[0].Title != "#1 failed" {
		t.Fatalf("notice conversations = %+v", cs)
	}
	h.notes.mu.Lock()
	url := h.notes.notes[len(h.notes.notes)-1].URL
	h.notes.mu.Unlock()
	if url != h.o.conversationLink(cs[0]) {
		t.Fatalf("push opens %q, want the conversation", url)
	}
	n, ok, _ := h.st.Notice(h.ctx, h.project.ID, "failed:#1")
	if !ok || len(n.Tickets) != 1 || n.Tickets[0] != failed.ID {
		t.Fatalf("notice = %+v (unknown ticket ids are dropped)", n)
	}
	r.Sess.Finish(agent.Event{Summary: "1 problem"})
	h.waitInactive(r.Info.TicketID)

	// The notice conversation takes a follow-up question with the notice in it.
	if err := h.o.Ask(h.ctx, cs[0].ID, ManagerMessage{Text: "why did it fail?"}); err != nil {
		t.Fatal(err)
	}
	fr := h.nextRun()
	if !strings.Contains(fr.Spec.Prompt, "build failed") || !strings.Contains(fr.Spec.Prompt, "why did it fail?") {
		t.Fatalf("follow-up prompt = %q", fr.Spec.Prompt)
	}
	fr.Sess.Finish(agent.Event{})
	h.waitInactive(cs[0].ID)

	// Not due yet: nothing starts.
	h.noRun(100 * time.Millisecond)
	// Due, but nothing on the board changed since: skipped without a run.
	st := h.o.checkState(h.ctx, h.project)
	h.o.saveCheckState(h.ctx, h.project.ID, checkState{Last: old, Fingerprint: st.Fingerprint})
	h.noRun(150 * time.Millisecond)
	if got := h.o.checkState(h.ctx, h.project); !got.Last.After(old) {
		t.Fatal("a skipped check did not count as a check")
	}

	// A day later the ticket is still failed: the check runs, reports the
	// same problem, and nothing is sent again.
	h.clock.Advance(25 * time.Hour)
	r = check()
	if !strings.Contains(r.Spec.Prompt, "key: failed:#1") || !strings.Contains(r.Spec.Prompt, body) {
		t.Fatalf("the check is not told what was notified:\n%s", r.Spec.Prompt)
	}
	if msg, err := h.o.ToolNotify(h.ctx, r.ID(), "#1 failed", body, "failed:#1", []int64{failed.ID}); err != nil || !strings.Contains(msg, "nothing sent") {
		t.Fatalf("repeat notify = %q, %v", msg, err)
	}
	r.Sess.Finish(agent.Event{})
	h.waitInactive(r.Info.TicketID)
	if h.notes.count(domain.NotifyNotice) != 1 {
		t.Fatal("an unchanged problem was notified again")
	}

	// Fixed: the next check does not report it, and it is forgotten.
	cur := h.ticket(failed.ID)
	cur.Status, cur.StatusNote = domain.StatusDone, ""
	_ = h.st.UpdateTicket(h.ctx, &cur)
	h.clock.Advance(25 * time.Hour)
	r = check()
	r.Sess.Finish(agent.Event{})
	h.waitInactive(r.Info.TicketID)
	if _, ok, _ := h.st.Notice(h.ctx, h.project.ID, "failed:#1"); ok {
		t.Fatal("a problem no check reports is still remembered")
	}

	// Checks off: none run; on again with a shorter interval: due sooner.
	p := h.project
	p.ManagerChecks = false
	_ = h.st.UpdateProject(h.ctx, p)
	if !h.o.NextCheck(h.ctx, p).IsZero() {
		t.Fatal("next check set while checks are off")
	}
	h.clock.Advance(25 * time.Hour)
	cur.Status = domain.StatusFailed
	_ = h.st.UpdateTicket(h.ctx, &cur)
	h.noRun(150 * time.Millisecond)
	p.ManagerChecks, p.ManagerCheckHours = true, 48
	_ = h.st.UpdateProject(h.ctx, p)
	last := h.o.checkState(h.ctx, p).Last
	if got := h.o.NextCheck(h.ctx, p); !got.Equal(last.Add(48 * time.Hour)) {
		t.Fatalf("next check = %v, want last + 48h", got)
	}
	h.noRun(100 * time.Millisecond) // 25h after the last check: not due at 48h
	h.clock.Advance(24 * time.Hour)
	r = check()
	r.Sess.Finish(agent.Event{})
}

// A board check waits for a free run slot.
func TestBoardCheckWaitsForASlot(t *testing.T) {
	h := newHarness(t)
	a := h.newTicket(domain.Ticket{Title: "a"})
	b := h.newTicket(domain.Ticket{Title: "b"})
	ra, _ := h.nextRun(), h.nextRun()
	h.o.saveCheckState(h.ctx, h.project.ID, checkState{Last: h.clock.Now().Add(-25 * time.Hour)})
	h.noRun(150 * time.Millisecond)
	ra.Sess.Finish(agent.Event{Err: errors.New("boom")})
	h.waitInactive(a.ID)
	r := h.nextRun()
	if r.Info.Stage != domain.StageCheck {
		t.Fatalf("run = %+v, want the board check in the freed slot", r.Info)
	}
	_ = b
	if !strings.HasPrefix(r.Spec.Workdir, filepath.Join(h.cfg.DataDir, "projects")) {
		t.Fatalf("check workdir = %s", r.Spec.Workdir)
	}
}

// Text whose lowercase is longer than itself does not break search.
func TestManagerSearchLoweringChangesLength(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Title: "Odd", Status: domain.StatusBacklog, Idea: strings.Repeat("Ⱥ", 300) + " needle"})
	hits, err := h.o.search(h.ctx, h.project.ID, "needle")
	if err != nil || len(hits) != 1 || hits[0].ID != tk.ID || !strings.Contains(hits[0].Snippet, "needle") {
		t.Fatalf("hits = %+v, %v", hits, err)
	}
}

// A conversation whose first message cannot be sent is not left behind.
func TestStartConversationWhileDraining(t *testing.T) {
	h := newHarness(t)
	h.o.Drain(true)
	if _, err := h.o.StartConversation(h.ctx, h.project.ID, NewConversation{ManagerMessage: ManagerMessage{Text: "hi"}}); !errors.Is(err, ErrDraining) {
		t.Fatalf("err = %v, want ErrDraining", err)
	}
	if cs, _ := h.st.Conversations(h.ctx, h.project.ID, domain.StageManager); len(cs) != 0 {
		t.Fatalf("conversations = %+v", cs)
	}
	h.noRun(100 * time.Millisecond)
}

// wantManagerTools fails unless spec is a Claude Manager run that keeps its
// Claude token from its commands and declares its read tools instead of
// skipping permission checks, which the CLI refuses with the scrub set.
func wantManagerTools(t *testing.T, spec agent.Spec) {
	t.Helper()
	if spec.Env["CLAUDE_CODE_SUBPROCESS_ENV_SCRUB"] != "1" {
		t.Fatal("the Manager's commands may see its Claude token")
	}
	want := []string{"Bash", "Read", "Grep", "Glob", "WebFetch", "WebSearch", "mcp__sprintmind"}
	if !slices.Equal(spec.AllowedTools, want) {
		t.Fatalf("allowed tools = %q, want %q", spec.AllowedTools, want)
	}
	args := claude.Args(spec)
	if slices.Contains(args, "--dangerously-skip-permissions") {
		t.Fatalf("args = %q: the CLI forces the default mode with the scrub set", args)
	}
}

// A Claude board check declares the Manager's tools, notify's MCP server
// among them.
func TestBoardCheckDeclaresItsTools(t *testing.T) {
	h := newHarness(t)
	if _, err := h.st.CreateAccount(h.ctx, domain.Account{Label: "a"}, "token-a"); err != nil {
		t.Fatal(err)
	}
	p := h.project
	p.Agent = domain.AgentClaude
	if err := h.st.UpdateProject(h.ctx, p); err != nil {
		t.Fatal(err)
	}
	h.newTicket(domain.Ticket{Title: "Dark mode", Status: domain.StatusFailed})
	h.o.saveCheckState(h.ctx, h.project.ID, checkState{Last: h.clock.Now().Add(-25 * time.Hour)})
	r := h.nextRun()
	if r.Info.Stage != domain.StageCheck {
		t.Fatalf("run = %+v, want a board check", r.Info)
	}
	wantManagerTools(t, r.Spec)
}

// MCP servers become tool prefixes the way Claude names them.
func TestManagerToolsNameMCPServers(t *testing.T) {
	got := managerTools(map[string]any{"sprintmind": nil, "my.docs server": nil})
	want := []string{"Bash", "Read", "Grep", "Glob", "WebFetch", "WebSearch", "mcp__my_docs_server", "mcp__sprintmind"}
	if !slices.Equal(got, want) {
		t.Fatalf("tools = %q, want %q", got, want)
	}
}
