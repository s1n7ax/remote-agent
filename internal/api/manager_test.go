package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/s1n7ax/sprintmind/internal/config"
	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/orchestrator"
	"github.com/s1n7ax/sprintmind/internal/store"
)

func TestManagerListByLastMessage(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	o := orchestrator.New(orchestrator.Options{Config: cfg, Store: st, GitHub: issuesOnly{}})
	p, err := st.CreateProject(ctx, domain.Project{Name: "d", Repo: "a/d", DefaultBranch: "main", Agent: domain.AgentFake})
	if err != nil {
		t.Fatal(err)
	}
	h := (&Server{Auth: &Auth{Token: "tok", Secret: []byte("s")}, Orch: o, Store: st}).Handler()

	conv := func(title string) domain.Ticket {
		c, err := st.CreateTicket(ctx, domain.Ticket{ProjectID: p.ID, Kind: domain.KindManager, Title: title, Status: domain.StatusDone,
			Stage: domain.StageManager, Agent: domain.AgentFake})
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
		return c
	}
	say := func(c domain.Ticket, kind domain.EventKind) domain.RunEvent {
		r, err := st.CreateRun(ctx, domain.Run{TicketID: c.ID, Stage: c.Stage, Agent: domain.AgentFake, Status: domain.RunSucceeded})
		if err != nil {
			t.Fatal(err)
		}
		ev, err := st.AddEvent(ctx, domain.RunEvent{RunID: r.ID, Kind: kind, Text: "hi"})
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
		return ev
	}
	older, silent, newer := conv("older"), conv("silent"), conv("newer")
	olderAt := say(older, domain.EventUser)
	newerAt := say(newer, domain.EventText)
	// A model change moves updated_at, but not the conversation's place.
	older.Model = "other"
	if err := st.UpdateTicket(ctx, &older); err != nil {
		t.Fatal(err)
	}

	r := httptest.NewRequest("GET", fmt.Sprintf("/api/projects/%d/manager", p.ID), nil)
	r.Header.Set("X-Requested-With", "sprintmind")
	r.Header.Set("Authorization", "Bearer tok")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var out struct {
		Conversations []struct {
			Title         string    `json:"title"`
			LastMessageAt time.Time `json:"lastMessageAt"`
		} `json:"conversations"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 {
		t.Fatalf("status %d, body %s, err %v", w.Code, w.Body, err)
	}
	want := []struct {
		title string
		at    time.Time
	}{{"newer", newerAt.CreatedAt}, {"older", olderAt.CreatedAt}, {"silent", silent.CreatedAt}}
	if len(out.Conversations) != len(want) {
		t.Fatalf("conversations = %+v", out.Conversations)
	}
	for i, c := range out.Conversations {
		if c.Title != want[i].title || !c.LastMessageAt.Equal(want[i].at) {
			t.Fatalf("row %d = %s at %v, want %s at %v (all: %+v)", i, c.Title, c.LastMessageAt, want[i].title, want[i].at, out.Conversations)
		}
	}
}

// The draft's create endpoint takes the button the user tapped: Create &
// start sends {"start": true} and lands in Ready; Create (or an empty body)
// lands in Backlog.
func TestCreateFromDraftTakesTheTappedButton(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	o := orchestrator.New(orchestrator.Options{Config: cfg, Store: st, GitHub: issuesOnly{}})
	p, err := st.CreateProject(ctx, domain.Project{Name: "d", Repo: "a/d", DefaultBranch: "main", Agent: domain.AgentFake})
	if err != nil {
		t.Fatal(err)
	}
	h := (&Server{Auth: &Auth{Token: "tok", Secret: []byte("s")}, Orch: o, Store: st}).Handler()
	c, err := st.CreateTicket(ctx, domain.Ticket{ProjectID: p.ID, Kind: domain.KindManager, Title: "c", Status: domain.StatusDone,
		Stage: domain.StageManager, Agent: domain.AgentFake})
	if err != nil {
		t.Fatal(err)
	}
	create := func(body string) domain.Ticket {
		t.Helper()
		d, err := st.CreateDraft(ctx, domain.TicketDraft{ConversationID: c.ID, Title: "t " + body, Idea: "i"})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", fmt.Sprintf("/api/manager/%d/drafts/%d/create", c.ID, d.ID), strings.NewReader(body))
		r.Header.Set("X-Requested-With", "sprintmind")
		r.Header.Set("Authorization", "Bearer tok")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var out domain.TicketDraft
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 || out.TicketID == 0 {
			t.Fatalf("%q: status %d, body %s, err %v", body, w.Code, w.Body, err)
		}
		tk, err := st.Ticket(ctx, out.TicketID)
		if err != nil {
			t.Fatal(err)
		}
		return tk
	}
	for body, want := range map[string]domain.Status{
		`{"start":true}`:  domain.StatusReady,
		`{"start":false}`: domain.StatusBacklog,
		``:                domain.StatusBacklog,
	} {
		if tk := create(body); tk.Status != want {
			t.Errorf("%q: ticket status %s, want %s", body, tk.Status, want)
		}
	}
}

// A message to a run that is over is refused with a code the app knows, so
// it offers no Retry.
func TestMessageToAnEndedRun(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	o := orchestrator.New(orchestrator.Options{Config: cfg, Store: st, GitHub: issuesOnly{}})
	p, err := st.CreateProject(ctx, domain.Project{Name: "d", Repo: "a/d", DefaultBranch: "main", Agent: domain.AgentFake})
	if err != nil {
		t.Fatal(err)
	}
	tk, err := st.CreateTicket(ctx, domain.Ticket{ProjectID: p.ID, Kind: domain.KindTicket, Title: "x", Status: domain.StatusDone, Agent: domain.AgentFake})
	if err != nil {
		t.Fatal(err)
	}
	h := (&Server{Auth: &Auth{Token: "tok", Secret: []byte("s")}, Orch: o, Store: st}).Handler()
	r := httptest.NewRequest("POST", fmt.Sprintf("/api/tickets/%d/message", tk.ID), strings.NewReader(`{"text":"hi","runId":1,"key":"k"}`))
	r.Header.Set("Authorization", "Bearer tok")
	r.Header.Set("X-Requested-With", "sprintmind")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var body struct{ Error, Code string }
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if w.Code != 409 || body.Code != "run_ended" || !strings.Contains(body.Error, "has ended") {
		t.Fatalf("answer = %d %s", w.Code, w.Body)
	}
}
