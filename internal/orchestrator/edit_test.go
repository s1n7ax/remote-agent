package orchestrator

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/s1n7ax/sprintmind/internal/domain"
)

func ptr[T any](v T) *T { return &v }

func (h *harness) issueTitle(n int) string {
	h.gh.mu.Lock()
	defer h.gh.mu.Unlock()
	return h.gh.titles[n]
}

// A backlog ticket's title and idea can be edited until its first run
// starts; the issue follows, and the first run works from the edit.
func TestEditTicketBeforeFirstRun(t *testing.T) {
	h := newHarness(t)
	tk, err := h.o.CreateTicket(h.ctx, h.project.ID, NewTicket{Idea: "Add dark mode", Agent: domain.AgentFake})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.o.EditRefusal(h.ctx, tk); err != nil {
		t.Fatalf("a new backlog ticket is not editable: %v", err)
	}

	got, err := h.o.PatchTicket(h.ctx, tk.ID, TicketPatch{Title: ptr("Dark theme"), Idea: ptr("  Add a dark theme\nwith a toggle  ")})
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Dark theme" || got.Idea != "Add a dark theme\nwith a toggle" {
		t.Fatalf("edited ticket = %q / %q", got.Title, got.Idea)
	}
	if title, body := h.issueTitle(tk.Issue), h.issueBody(tk.Issue); title != "Dark theme" || !strings.Contains(body, "Add a dark theme\nwith a toggle") {
		t.Fatalf("issue = %q / %q, want the edited title and idea", title, body)
	}

	// An empty title is derived from the idea, as at creation.
	if got, err = h.o.PatchTicket(h.ctx, tk.ID, TicketPatch{Title: ptr("  "), Idea: ptr("Night mode for the board\nmore")}); err != nil {
		t.Fatal(err)
	}
	if got.Title != "Night mode for the board" || h.issueTitle(tk.Issue) != got.Title {
		t.Fatalf("title = %q, issue title = %q", got.Title, h.issueTitle(tk.Issue))
	}

	// An empty idea is refused and nothing changes.
	for _, idea := range []string{"", " \n\t"} {
		if _, err := h.o.PatchTicket(h.ctx, tk.ID, TicketPatch{Title: ptr("Other"), Idea: ptr(idea)}); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "the idea is empty") {
			t.Fatalf("empty idea %q: err = %v", idea, err)
		}
	}
	if cur := h.ticket(tk.ID); cur.Title != "Night mode for the board" || cur.Idea != "Night mode for the board\nmore" {
		t.Fatalf("a refused edit changed the ticket: %q / %q", cur.Title, cur.Idea)
	}

	if _, err := h.o.StartTicket(h.ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	r := h.nextRun()
	if !strings.Contains(r.Spec.Prompt, "Night mode for the board\nmore") {
		t.Fatalf("first run prompt lacks the edited idea:\n%s", r.Spec.Prompt)
	}

	// Started: refused while it runs, and after it stopped back in backlog.
	refused := func(when string) {
		t.Helper()
		before := h.ticket(tk.ID)
		_, err := h.o.PatchTicket(h.ctx, tk.ID, TicketPatch{Idea: ptr("changed")})
		if !errors.Is(err, ErrStarted) || !strings.Contains(err.Error(), "already started") {
			t.Fatalf("%s: edit err = %v", when, err)
		}
		if _, err := h.o.PatchTicket(h.ctx, tk.ID, TicketPatch{Title: ptr("changed")}); !errors.Is(err, ErrStarted) {
			t.Fatalf("%s: title edit err = %v", when, err)
		}
		if cur := h.ticket(tk.ID); cur.Title != before.Title || cur.Idea != before.Idea {
			t.Fatalf("%s: a refused edit changed the ticket", when)
		}
		if err := h.o.EditRefusal(h.ctx, h.ticket(tk.ID)); !errors.Is(err, ErrStarted) {
			t.Fatalf("%s: EditRefusal = %v", when, err)
		}
	}
	refused("running")
	if err := h.o.Stop(h.ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	h.waitInactive(tk.ID)
	refused("stopped")

	// Other fields stay patchable after the start.
	if got, err := h.o.PatchTicket(h.ctx, tk.ID, TicketPatch{Effort: ptr("high")}); err != nil || got.Effort != "high" {
		t.Fatalf("effort patch = %q, %v", got.Effort, err)
	}
}

// A ticket queued in Ready or scheduled to start, with no run yet, is
// editable; a run record that failed before its agent launched does not
// count as a start.
func TestEditTicketQueuedOrScheduled(t *testing.T) {
	h := newHarness(t)
	h.o.Drain(true)
	ready := h.newTicket(domain.Ticket{Status: domain.StatusReady})
	at := time.Now().Add(time.Hour)
	scheduled := h.newTicket(domain.Ticket{Status: domain.StatusBacklog, StartAt: &at})
	failed := h.newTicket(domain.Ticket{Status: domain.StatusFailed})
	if _, err := h.st.CreateRun(h.ctx, domain.Run{TicketID: failed.ID, Stage: domain.StageExplore, Status: domain.RunFailed}); err != nil {
		t.Fatal(err)
	}
	for _, tk := range []domain.Ticket{ready, scheduled, failed} {
		got, err := h.o.PatchTicket(h.ctx, tk.ID, TicketPatch{Title: ptr("Edited"), Idea: ptr("Edited idea")})
		if err != nil || got.Title != "Edited" || got.Idea != "Edited idea" {
			t.Fatalf("ticket in %s: %q / %q, %v", tk.Status, got.Title, got.Idea, err)
		}
	}
}

// A run that is starting when the edit arrives refuses it; an edit saved
// after the scheduler read the ticket still reaches the run's prompt.
func TestEditRacesRunStart(t *testing.T) {
	h := newHarness(t)
	h.o.Drain(true)
	tk := h.newTicket(domain.Ticket{Idea: "Old idea"})
	stale := h.ticket(tk.ID)

	h.o.mu.Lock()
	h.o.opening[tk.ID]++
	h.o.mu.Unlock()
	if _, err := h.o.PatchTicket(h.ctx, tk.ID, TicketPatch{Idea: ptr("New idea")}); !errors.Is(err, ErrStarted) || !strings.Contains(err.Error(), "a run has started") {
		t.Fatalf("edit during start: err = %v", err)
	}
	if got := h.ticket(tk.ID); got.Idea != "Old idea" {
		t.Fatalf("idea = %q after a refused edit", got.Idea)
	}
	h.o.mu.Lock()
	delete(h.o.opening, tk.ID)
	h.o.mu.Unlock()

	if _, err := h.o.PatchTicket(h.ctx, tk.ID, TicketPatch{Title: ptr("New title"), Idea: ptr("New idea")}); err != nil {
		t.Fatal(err)
	}
	started, err := h.o.startRun(h.ctx, stale, userMessage{}, false)
	if err != nil || !started {
		t.Fatalf("startRun = %v, %v", started, err)
	}
	r := <-h.runner.starts
	if !strings.Contains(r.Spec.Prompt, "New idea") || strings.Contains(r.Spec.Prompt, "Old idea") {
		t.Fatalf("run prompt does not hold the edit:\n%s", r.Spec.Prompt)
	}
	if !strings.Contains(r.Spec.Prompt, "New title") {
		t.Fatalf("run prompt lacks the edited title:\n%s", r.Spec.Prompt)
	}
}

// A GitHub failure keeps the edit and says so on the ticket; the next
// successful edit clears the note.
func TestEditKeepsTheEditWhenGitHubFails(t *testing.T) {
	h := newHarness(t)
	tk, err := h.o.CreateTicket(h.ctx, h.project.ID, NewTicket{Idea: "Add dark mode", Agent: domain.AgentFake})
	if err != nil {
		t.Fatal(err)
	}
	h.gh.mu.Lock()
	h.gh.failUpdate = errors.New("boom")
	h.gh.mu.Unlock()
	got, err := h.o.PatchTicket(h.ctx, tk.ID, TicketPatch{Idea: ptr("Add a dark theme")})
	if err != nil {
		t.Fatal(err)
	}
	if got.Idea != "Add a dark theme" || got.StatusNote != "could not update the GitHub issue: boom" {
		t.Fatalf("ticket = %q, note %q", got.Idea, got.StatusNote)
	}
	if cur := h.ticket(tk.ID); cur.Idea != "Add a dark theme" || cur.StatusNote != got.StatusNote {
		t.Fatalf("stored ticket = %q, note %q", cur.Idea, cur.StatusNote)
	}
	if strings.Contains(h.issueBody(tk.Issue), "dark theme") {
		t.Fatal("the issue changed although the update failed")
	}

	h.gh.mu.Lock()
	h.gh.failUpdate = nil
	h.gh.mu.Unlock()
	if got, err = h.o.PatchTicket(h.ctx, tk.ID, TicketPatch{Title: ptr("Dark theme")}); err != nil {
		t.Fatal(err)
	}
	if got.StatusNote != "" || h.issueTitle(tk.Issue) != "Dark theme" || !strings.Contains(h.issueBody(tk.Issue), "Add a dark theme") {
		t.Fatalf("after a good edit: note %q, issue %q / %q", got.StatusNote, h.issueTitle(tk.Issue), h.issueBody(tk.Issue))
	}
}

// Jobs and Manager conversations have no editable title or idea.
func TestEditRefusesJobsAndConversations(t *testing.T) {
	h := newHarness(t)
	h.o.Drain(true)
	for _, kind := range []domain.Kind{domain.KindJob, domain.KindManager} {
		tk := h.newTicket(domain.Ticket{Kind: kind, Status: domain.StatusBacklog, Title: "Nightly", Idea: "do it"})
		if _, err := h.o.PatchTicket(h.ctx, tk.ID, TicketPatch{Title: ptr("Other")}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s title edit err = %v", kind, err)
		}
		if got := h.ticket(tk.ID); got.Title != "Nightly" {
			t.Fatalf("%s title = %q", kind, got.Title)
		}
	}
}
