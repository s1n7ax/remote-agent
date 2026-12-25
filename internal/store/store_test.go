package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/s1n7ax/sprintmind/internal/domain"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir() + "/db.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestTicketRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	p, err := s.CreateProject(ctx, domain.Project{Name: "demo", Repo: "o/demo", DefaultBranch: "main", Agent: domain.AgentClaude})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	tk, err := s.CreateTicket(ctx, domain.Ticket{ProjectID: p.ID, Kind: domain.KindTicket, Title: "t", Status: domain.StatusBacklog,
		Stage: domain.StageExplore, Agent: domain.AgentClaude, StartAt: &at})
	if err != nil {
		t.Fatal(err)
	}
	tk.Status = domain.StatusReady
	if err := s.UpdateTicket(ctx, &tk); err != nil {
		t.Fatal(err)
	}
	got, err := s.Ticket(ctx, tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != domain.StatusReady || got.StartAt == nil || !got.StartAt.Equal(at) {
		t.Fatalf("got %+v", got)
	}
	ready, err := s.TicketsByStatus(ctx, domain.StatusReady, domain.StatusWaiting)
	if err != nil || len(ready) != 1 {
		t.Fatalf("ready = %v, %v", ready, err)
	}
	if _, err := s.Ticket(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestRoundsNumberAndAnswers(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	p, _ := s.CreateProject(ctx, domain.Project{Name: "d", Repo: "o/d"})
	tk, _ := s.CreateTicket(ctx, domain.Ticket{ProjectID: p.ID, Title: "t", Status: domain.StatusBacklog, Stage: domain.StageExplore, Agent: domain.AgentFake})
	tree := domain.QuestionTree{Title: "R", Questions: []domain.Question{{ID: "q1", Kind: domain.QuestionText, Title: "?"}}}
	r1, err := s.AddRound(ctx, domain.Round{TicketID: tk.ID, Purpose: domain.PurposeRequirement, Stage: domain.StageDesign, Tree: tree})
	if err != nil {
		t.Fatal(err)
	}
	r2, _ := s.AddRound(ctx, domain.Round{TicketID: tk.ID, Purpose: domain.PurposeDesign, Stage: domain.StageBuild, Tree: tree})
	if r1.N != 1 || r2.N != 2 {
		t.Fatalf("round numbers %d %d", r1.N, r2.N)
	}
	r1.Answers["q1"] = domain.Answer{Text: "hello"}
	if err := s.SaveRound(ctx, r1); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Round(ctx, tk.ID, 1)
	if got.Answers["q1"].Text != "hello" || got.Tree.Questions[0].ID != "q1" {
		t.Fatalf("got %+v", got)
	}
}

func TestSpendAccumulates(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	if _, err := s.AddSpend(ctx, "2026-11-25", 0.5); err != nil {
		t.Fatal(err)
	}
	total, err := s.AddSpend(ctx, "2026-11-25", 0.25)
	if err != nil || total != 0.75 {
		t.Fatalf("total %v %v", total, err)
	}
}

func TestEventsPaging(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	p, _ := s.CreateProject(ctx, domain.Project{Name: "d", Repo: "o/d"})
	tk, _ := s.CreateTicket(ctx, domain.Ticket{ProjectID: p.ID, Title: "t", Status: domain.StatusWorking, Stage: domain.StageBuild, Agent: domain.AgentFake})
	run, _ := s.CreateRun(ctx, domain.Run{TicketID: tk.ID, Stage: domain.StageBuild, Agent: domain.AgentFake, Status: domain.RunRunning})
	for i := 0; i < 5; i++ {
		if _, err := s.AddEvent(ctx, domain.RunEvent{RunID: run.ID, Kind: domain.EventText, Text: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	page, _ := s.Events(ctx, run.ID, 0, 3)
	rest, _ := s.Events(ctx, run.ID, page[2].ID, 10)
	if len(page) != 3 || len(rest) != 2 {
		t.Fatalf("pages %d %d", len(page), len(rest))
	}
}

// A database created before a column existed gets it when opened.
func TestOpenAddsNewColumns(t *testing.T) {
	path := t.TempDir() + "/db.sqlite"
	old, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`CREATE TABLE projects (
		id INTEGER PRIMARY KEY, name TEXT NOT NULL, repo TEXT NOT NULL UNIQUE,
		default_branch TEXT NOT NULL DEFAULT 'main', agent TEXT NOT NULL DEFAULT 'claude',
		model TEXT NOT NULL DEFAULT '', effort TEXT NOT NULL DEFAULT '', created_at TIMESTAMP NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	old.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	p, err := s.CreateProject(ctx, domain.Project{Name: "demo", Repo: "o/demo", RunTimeoutMinutes: 300})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Project(ctx, p.ID)
	if err != nil || got.RunTimeoutMinutes != 300 {
		t.Fatalf("project = %+v, %v", got, err)
	}
}

// A project follows its repository to a new name, with its own name only
// while that is the repository's; nothing else of it changes.
func TestRenameRepo(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	add := func(name, repo string) domain.Project {
		t.Helper()
		p, err := s.CreateProject(ctx, domain.Project{Name: name, Repo: repo, DefaultBranch: "main", Agent: domain.AgentClaude, CIWatch: true, RunTimeoutMinutes: 90})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	check := func(what string, got domain.Project, err error, want domain.Project) {
		t.Helper()
		got.CreatedAt = want.CreatedAt
		if err != nil || got != want {
			t.Errorf("%s:\n got %+v, %v\nwant %+v", what, got, err, want)
		}
	}
	same, own, taken := add("demo", "o/demo"), add("My board", "o/own"), add("taken", "o/taken")

	got, err := s.RenameRepo(ctx, same.ID, "o/demo", "o/sprint")
	same.Repo, same.Name = "o/sprint", "sprint"
	check("a project named after its repository", got, err, same)

	got, err = s.RenameRepo(ctx, own.ID, "o/own", "o/other")
	own.Repo = "o/other"
	check("a project with a name of its own", got, err, own)

	got, err = s.RenameRepo(ctx, same.ID, "o/demo", "o/late")
	check("a project that left the old name already", got, err, same)

	if _, err = s.RenameRepo(ctx, same.ID, "o/sprint", "o/taken"); err == nil {
		t.Error("two projects took the same repository")
	}
	for _, want := range []domain.Project{same, own, taken} {
		got, err := s.Project(ctx, want.ID)
		check("after all of it", got, err, want)
	}
}

func TestLatestTicketEvents(t *testing.T) {
	ctx := context.Background()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p, _ := s.CreateProject(ctx, domain.Project{Name: "p", Repo: "o/p"})
	tk, _ := s.CreateTicket(ctx, domain.Ticket{ProjectID: p.ID, Kind: domain.KindManager, Title: "c", Status: domain.StatusDone, Stage: domain.StageManager, Agent: domain.AgentFake})
	if p.ManagerCheckHours != domain.DefaultManagerCheckHours || !p.ManagerChecks {
		t.Fatalf("new project checks = %v every %d h", p.ManagerChecks, p.ManagerCheckHours)
	}
	for i := 0; i < 2; i++ {
		r, _ := s.CreateRun(ctx, domain.Run{TicketID: tk.ID, Stage: domain.StageManager, Agent: domain.AgentFake, Status: domain.RunSucceeded})
		for j := 0; j < 3; j++ {
			if _, err := s.AddEvent(ctx, domain.RunEvent{RunID: r.ID, Kind: domain.EventText, Text: fmt.Sprint(i, j)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	evs, err := s.LatestTicketEvents(ctx, tk.ID, 4)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range evs {
		got = append(got, e.Text)
	}
	if strings.Join(got, ",") != "0 2,1 0,1 1,1 2" {
		t.Fatalf("latest events = %v", got)
	}
	if ts, _ := s.ProjectTickets(ctx, p.ID); len(ts) != 0 {
		t.Fatalf("a conversation is among the project's tickets: %+v", ts)
	}
	if cs, _ := s.Conversations(ctx, p.ID, domain.StageManager); len(cs) != 1 {
		t.Fatalf("conversations = %+v", cs)
	}
}

func TestLastMessages(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	p, _ := s.CreateProject(ctx, domain.Project{Name: "p", Repo: "o/p"})
	conv := func(stage domain.Stage) domain.Ticket {
		c, err := s.CreateTicket(ctx, domain.Ticket{ProjectID: p.ID, Kind: domain.KindManager, Title: "c", Status: domain.StatusDone, Stage: stage, Agent: domain.AgentFake})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	add := func(c domain.Ticket, kinds ...domain.EventKind) domain.RunEvent {
		r, err := s.CreateRun(ctx, domain.Run{TicketID: c.ID, Stage: c.Stage, Agent: domain.AgentFake, Status: domain.RunSucceeded})
		if err != nil {
			t.Fatal(err)
		}
		var last domain.RunEvent
		for _, k := range kinds {
			ev, err := s.AddEvent(ctx, domain.RunEvent{RunID: r.ID, Kind: k, Text: string(k)})
			if err != nil {
				t.Fatal(err)
			}
			if k == domain.EventUser || k == domain.EventText {
				last = ev
			}
		}
		return last
	}
	chat, notice, silent, check := conv(domain.StageManager), conv(domain.StageManager), conv(domain.StageManager), conv(domain.StageCheck)
	add(chat, domain.EventUser, domain.EventText)
	want := add(chat, domain.EventUser, domain.EventToolCall, domain.EventToolResult, domain.EventText, domain.EventThinking, domain.EventSystem, domain.EventError)
	noticeAt := add(notice, domain.EventText)
	add(silent, domain.EventSystem)
	add(check, domain.EventText)

	got, err := s.LastMessages(ctx, p.ID, domain.StageManager)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !got[chat.ID].Equal(want.CreatedAt) || !got[notice.ID].Equal(noticeAt.CreatedAt) {
		t.Fatalf("last messages = %v, want %d at %v and %d at %v", got, chat.ID, want.CreatedAt, notice.ID, noticeAt.CreatedAt)
	}
}

func TestGitHubTokens(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	exp := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Second)
	tok, err := s.CreateGitHubToken(ctx, domain.GitHubToken{Label: "org", Owner: "Syntxio", Repos: []string{"Syntxio/a"}, ExpiresAt: &exp}, "secret-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateGitHubToken(ctx, domain.GitHubToken{Label: "again"}, "secret-1"); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("second copy of a token: err = %v, want ErrDuplicate", err)
	}
	tok.Broken, tok.Error, tok.ExpiryWarned = true, "Bad credentials", &exp
	if err := s.UpdateGitHubToken(ctx, tok); err != nil {
		t.Fatal(err)
	}
	all, err := s.GitHubTokens(ctx)
	if err != nil || len(all) != 1 {
		t.Fatalf("tokens = %+v, err = %v", all, err)
	}
	got := all[0]
	if got.Owner != "Syntxio" || len(got.Repos) != 1 || !got.Broken || got.Error != "Bad credentials" ||
		got.ExpiresAt == nil || !got.ExpiresAt.Equal(exp) || got.ExpiryWarned == nil {
		t.Errorf("round trip = %+v", got)
	}
	if sec, err := s.GitHubTokenSecret(ctx, tok.ID); err != nil || sec != "secret-1" {
		t.Errorf("secret = %q, %v", sec, err)
	}
	if err := s.DeleteGitHubToken(ctx, tok.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GitHubToken(ctx, tok.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted token: err = %v", err)
	}
}

// A run's paused time and open pause survive a save and a read.
func TestRunPausedTimeRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	p, _ := s.CreateProject(ctx, domain.Project{Name: "d", Repo: "o/d"})
	tk, _ := s.CreateTicket(ctx, domain.Ticket{ProjectID: p.ID, Title: "t", Status: domain.StatusWorking, Stage: domain.StageBuild, Agent: domain.AgentFake})
	run, err := s.CreateRun(ctx, domain.Run{TicketID: tk.ID, Stage: domain.StageBuild, Agent: domain.AgentFake, Status: domain.RunRunning})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	run.PausedMs = 1500
	run.Pause(at)
	if err := s.UpdateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	got, err := s.Run(ctx, run.ID)
	if err != nil || got.PausedMs != 1500 || got.PausedAt == nil || !got.PausedAt.Equal(at) {
		t.Fatalf("run = %+v, %v", got, err)
	}
	got.Unpause(at.Add(2 * time.Second))
	if err := s.UpdateRun(ctx, got); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Run(ctx, run.ID)
	if got.PausedMs != 3500 || got.PausedAt != nil {
		t.Fatalf("after unpause: %+v", got)
	}
}

// A database from before paused_ms gets each finished run's paused time
// from its log's "paused" and "resumed" lines.
func TestOpenBackfillsPausedTime(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir() + "/db.sqlite"
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := s.CreateProject(ctx, domain.Project{Name: "d", Repo: "o/d"})
	tk, _ := s.CreateTicket(ctx, domain.Ticket{ProjectID: p.ID, Title: "t", Status: domain.StatusWorking, Stage: domain.StageBuild, Agent: domain.AgentFake})
	t0 := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	at := func(min int) time.Time { return t0.Add(time.Duration(min) * time.Minute) }
	newRun := func(st domain.RunStatus, fin *time.Time, lines ...any) int64 {
		start := at(0)
		run, err := s.CreateRun(ctx, domain.Run{TicketID: tk.ID, Stage: domain.StageBuild, Agent: domain.AgentFake,
			Status: st, StartedAt: &start, FinishedAt: fin})
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < len(lines); i += 2 {
			ev, err := s.AddEvent(ctx, domain.RunEvent{RunID: run.ID, Kind: domain.EventSystem, Text: lines[i].(string)})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec(`UPDATE run_events SET created_at = ? WHERE id = ?`, at(lines[i+1].(int)), ev.ID); err != nil {
				t.Fatal(err)
			}
		}
		return run.ID
	}
	end := at(135)
	twice := newRun(domain.RunSucceeded, &end, "started", 0, "paused", 10, "resumed", 70, "paused", 80, "resumed", 130)
	stopped := newRun(domain.RunStopped, &end, "paused", 75)                       // closed at its end
	live := newRun(domain.RunPaused, nil, "paused", 5, "resumed", 8, "paused", 20) // live: its open pause stays open
	plain := newRun(domain.RunSucceeded, &end, "started", 0, "paused soon?", 10)   // no pause lines
	for _, col := range []string{"paused_ms", "paused_at"} {
		if _, err := s.db.Exec(`ALTER TABLE runs DROP COLUMN ` + col); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()

	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for id, want := range map[int64]int64{twice: 110 * 60_000, stopped: 60 * 60_000, live: 3 * 60_000, plain: 0} {
		got, err := s.Run(ctx, id)
		if err != nil || got.PausedMs != want {
			t.Errorf("run %d paused ms = %d (%v), want %d", id, got.PausedMs, err, want)
		}
		if open := id == live; (got.PausedAt != nil) != open || (open && !got.PausedAt.Equal(at(20))) {
			t.Errorf("run %d open pause = %v", id, got.PausedAt)
		}
	}
}

func TestLastEventAt(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	p, _ := s.CreateProject(ctx, domain.Project{Name: "d", Repo: "o/d"})
	tk, _ := s.CreateTicket(ctx, domain.Ticket{ProjectID: p.ID, Title: "t", Status: domain.StatusWorking, Stage: domain.StageBuild, Agent: domain.AgentFake})
	run, _ := s.CreateRun(ctx, domain.Run{TicketID: tk.ID, Stage: domain.StageBuild, Agent: domain.AgentFake, Status: domain.RunRunning})
	if _, ok, err := s.LastEventAt(ctx, run.ID); ok || err != nil {
		t.Fatalf("no lines: ok = %v, err = %v", ok, err)
	}
	ev, _ := s.AddEvent(ctx, domain.RunEvent{RunID: run.ID, Kind: domain.EventText, Text: "x"})
	got, ok, err := s.LastEventAt(ctx, run.ID)
	if err != nil || !ok || !got.Equal(ev.CreatedAt) {
		t.Fatalf("last = %v, %v, %v; want %v", got, ok, err, ev.CreatedAt)
	}
}

// A deleted project's id is never handed out again, even when it was the
// highest: devices that saw the delete drop that id.
func TestDeletedProjectIDNotReused(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	create := func(repo string) domain.Project {
		t.Helper()
		p, err := s.CreateProject(ctx, domain.Project{Name: repo, Repo: repo, DefaultBranch: "main", Agent: domain.AgentClaude})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	a, b := create("o/a"), create("o/b")
	if err := s.DeleteProject(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if c := create("o/b"); c.ID <= b.ID {
		t.Fatalf("new project got id %d, want above deleted %d", c.ID, b.ID)
	}
	// Deleting a lower id later keeps the higher mark.
	if err := s.DeleteProject(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if d := create("o/d"); d.ID != b.ID+2 {
		t.Fatalf("new project got id %d, want %d", d.ID, b.ID+2)
	}
}

// A ticket's queued time is set when it enters Ready, kept while it stays
// there however often the row is written, and cleared when it leaves; the
// queue lists Ready in that order.
func TestQueuedAt(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	p, _ := s.CreateProject(ctx, domain.Project{Name: "d", Repo: "o/d"})
	newTicket := func(st domain.Status) domain.Ticket {
		tk, err := s.CreateTicket(ctx, domain.Ticket{ProjectID: p.ID, Kind: domain.KindTicket, Title: "t", Status: st,
			Stage: domain.StageBuild, Agent: domain.AgentFake})
		if err != nil {
			t.Fatal(err)
		}
		return tk
	}
	first := newTicket(domain.StatusReady)
	if first.QueuedAt == nil || !first.QueuedAt.Equal(first.CreatedAt) {
		t.Fatalf("created in Ready: queued %v, want %v", first.QueuedAt, first.CreatedAt)
	}
	later := newTicket(domain.StatusBacklog)
	if later.QueuedAt != nil {
		t.Fatalf("created in Backlog: queued %v", later.QueuedAt)
	}
	time.Sleep(2 * time.Millisecond)
	later.Status = domain.StatusReady
	if err := s.UpdateTicket(ctx, &later); err != nil {
		t.Fatal(err)
	}
	queued := later.QueuedAt
	if queued == nil || !queued.Equal(later.UpdatedAt) {
		t.Fatalf("entered Ready: queued %v, want %v", queued, later.UpdatedAt)
	}

	// Notes and edits move updated_at, never queued_at or the order.
	time.Sleep(2 * time.Millisecond)
	first.StatusNote, first.Title = "a note", "edited"
	if err := s.UpdateTicket(ctx, &first); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Ticket(ctx, first.ID)
	if got.QueuedAt == nil || !got.QueuedAt.Equal(first.CreatedAt) || !got.UpdatedAt.After(*got.QueuedAt) {
		t.Fatalf("after an edit: queued %v updated %v, want queued %v", got.QueuedAt, got.UpdatedAt, first.CreatedAt)
	}
	q, err := s.QueuedTickets(ctx)
	if err != nil || len(q) != 2 || q[0].ID != first.ID || q[1].ID != later.ID {
		t.Fatalf("queue = %+v, %v; want first, later", q, err)
	}

	got.Status = domain.StatusWorking
	if err := s.UpdateTicket(ctx, &got); err != nil {
		t.Fatal(err)
	}
	if got.QueuedAt != nil {
		t.Fatalf("left Ready: queued %v", got.QueuedAt)
	}
	got.Status = domain.StatusReady
	if err := s.UpdateTicket(ctx, &got); err != nil {
		t.Fatal(err)
	}
	if got.QueuedAt == nil || !got.QueuedAt.After(*queued) {
		t.Fatalf("queued again: %v, want after %v", got.QueuedAt, queued)
	}
	if q, _ := s.QueuedTickets(ctx); len(q) != 2 || q[0].ID != later.ID {
		t.Fatalf("queue = %+v, want the requeued ticket last", q)
	}
}

// Opening a database from before queued_at moves Ready for testing into
// Ready and gives every queued ticket its last change as its queued time.
func TestOpenFoldsReadyForTesting(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir() + "/db.sqlite"
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := s.CreateProject(ctx, domain.Project{Name: "d", Repo: "o/d"})
	ids := map[domain.Status]int64{}
	for _, st := range []domain.Status{domain.StatusReady, domain.StatusBacklog, "ready_for_testing"} {
		tk, err := s.CreateTicket(ctx, domain.Ticket{ProjectID: p.ID, Kind: domain.KindTicket, Title: string(st), Status: st,
			Stage: domain.StageVerify, Agent: domain.AgentFake})
		if err != nil {
			t.Fatal(err)
		}
		ids[st] = tk.ID
	}
	updated := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	if _, err := s.db.Exec(`UPDATE tickets SET updated_at = ?`, updated); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`ALTER TABLE tickets DROP COLUMN queued_at`); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for st, id := range ids {
		got, err := s.Ticket(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		wantQueued := st != domain.StatusBacklog
		if wantQueued != (got.Status == domain.StatusReady) {
			t.Errorf("%s: status %s", st, got.Status)
		}
		if wantQueued != (got.QueuedAt != nil && got.QueuedAt.Equal(updated)) {
			t.Errorf("%s: queued %v, want %v: %v", st, got.QueuedAt, updated, wantQueued)
		}
	}
}

// Writing a ticket that was deleted meanwhile writes nothing and is no error.
func TestUpdateDeletedTicket(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	p, _ := s.CreateProject(ctx, domain.Project{Name: "d", Repo: "o/d"})
	tk, _ := s.CreateTicket(ctx, domain.Ticket{ProjectID: p.ID, Kind: domain.KindTicket, Title: "t", Status: domain.StatusReady,
		Stage: domain.StageBuild, Agent: domain.AgentFake})
	if err := s.DeleteTicket(ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	tk.Title = "edited"
	if err := s.UpdateTicket(ctx, &tk); err != nil {
		t.Fatalf("update a deleted ticket: %v", err)
	}
}

// Accounts from before ChatGPT accounts stay Claude accounts, with their
// tokens, and lists by kind keep them apart.
func TestAccountsBeforeKinds(t *testing.T) {
	path := t.TempDir() + "/db.sqlite"
	old, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`CREATE TABLE accounts (
		id INTEGER PRIMARY KEY, label TEXT NOT NULL, token TEXT NOT NULL, priority INTEGER NOT NULL DEFAULT 0,
		exhausted_till TIMESTAMP, warning INTEGER NOT NULL DEFAULT 0, utilization REAL NOT NULL DEFAULT 0,
		created_at TIMESTAMP NOT NULL);
		INSERT INTO accounts(label, token, created_at) VALUES('max', 'sk-ant-oat01-old', '2026-01-01 00:00:00')`); err != nil {
		t.Fatal(err)
	}
	old.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	c, err := s.AccountsOf(ctx, domain.AccountClaude)
	if err != nil || len(c) != 1 || c[0].Kind != domain.AccountClaude || c[0].NeedsSignIn {
		t.Fatalf("claude accounts = %+v, %v", c, err)
	}
	if tok, _ := s.AccountToken(ctx, c[0].ID); tok != "sk-ant-oat01-old" {
		t.Fatalf("token = %q", tok)
	}
	g, err := s.CreateAccount(ctx, domain.Account{Kind: domain.AccountChatGPT, Label: "plus"}, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := s.AccountsOf(ctx, domain.AccountChatGPT); len(got) != 1 || got[0].ID != g.ID {
		t.Fatalf("chatgpt accounts = %+v", got)
	}
	if err := s.MarkAccountNeedsSignIn(ctx, g.ID); err != nil {
		t.Fatal(err)
	}
	// Updating the usage state leaves the mark; a new credential clears it.
	g.Label = "plus 2"
	if err := s.UpdateAccount(ctx, g); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Account(ctx, g.ID); !got.NeedsSignIn || got.Label != "plus 2" {
		t.Fatalf("after update = %+v", got)
	}
	if err := s.SetAccountToken(ctx, g.ID, `{"refresh":"new"}`); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Account(ctx, g.ID); got.NeedsSignIn {
		t.Fatal("a new credential did not clear the mark")
	}
}

// Deleting a schedule frees its jobs: SQLite may give the next schedule the
// same id, which the old job must not hold.
func TestDeletedScheduleFreesItsJobs(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	p, err := s.CreateProject(ctx, domain.Project{Name: "demo", Repo: "o/demo"})
	if err != nil {
		t.Fatal(err)
	}
	sc, err := s.CreateSchedule(ctx, domain.Schedule{ProjectID: p.ID, Name: "a", Cron: "0 9 * * *", Prompt: "x"})
	if err != nil {
		t.Fatal(err)
	}
	job, err := s.CreateTicket(ctx, domain.Ticket{ProjectID: p.ID, Kind: domain.KindJob, Title: "job", Status: domain.StatusWaiting, ScheduleID: sc.ID})
	if err != nil {
		t.Fatal(err)
	}
	run, err := s.CreateRun(ctx, domain.Run{TicketID: job.ID, Stage: domain.StageJob, Status: domain.RunSucceeded})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddPlannedWait(ctx, domain.PlannedWait{TicketID: job.ID, RunID: run.ID, Stage: domain.StageJob, Reason: "r", Handover: "h"}); err != nil {
		t.Fatal(err)
	}
	if holds, err := s.ScheduleHolds(ctx); err != nil || holds[sc.ID].TicketID != job.ID {
		t.Fatalf("holds = %+v, %v", holds, err)
	}
	if err := s.DeleteSchedule(ctx, sc.ID); err != nil {
		t.Fatal(err)
	}
	if holds, err := s.ScheduleHolds(ctx); err != nil || len(holds) != 0 {
		t.Fatalf("holds after the delete = %+v, %v", holds, err)
	}
	if got, err := s.Ticket(ctx, job.ID); err != nil || got.ScheduleID != 0 {
		t.Fatalf("job = %+v, %v", got, err)
	}
}
