package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/s1n7ax/remote-agent/internal/domain"
	"github.com/s1n7ax/remote-agent/internal/store"
)

// boardFixture is a store and the board handler, with helpers to add tickets
// one after another (each updated later than the one before) and read the
// board's response.
type boardFixture struct {
	t   *testing.T
	ctx context.Context
	st  *store.Store
	srv *Server
}

func newBoardFixture(t *testing.T) *boardFixture {
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return &boardFixture{t: t, ctx: context.Background(), st: st, srv: &Server{Auth: &Auth{Token: "tok", Secret: []byte("s")}, Store: st}}
}

func (f *boardFixture) project(name string) int64 {
	f.t.Helper()
	p, err := f.st.CreateProject(f.ctx, domain.Project{Name: name, Repo: "o/" + name, DefaultBranch: "main"})
	if err != nil {
		f.t.Fatal(err)
	}
	return p.ID
}

func (f *boardFixture) add(project int64, kind domain.Kind, status domain.Status, title string) domain.Ticket {
	f.t.Helper()
	tk, err := f.st.CreateTicket(f.ctx, domain.Ticket{ProjectID: project, Kind: kind, Title: title, Status: status})
	if err != nil {
		f.t.Fatal(err)
	}
	f.settle()
	return tk
}

// update writes tk, so it becomes the most recently updated.
func (f *boardFixture) update(tk *domain.Ticket) {
	f.t.Helper()
	if err := f.st.UpdateTicket(f.ctx, tk); err != nil {
		f.t.Fatal(err)
	}
	f.settle()
}

// settle keeps the next write's updated_at strictly later.
func (f *boardFixture) settle() { time.Sleep(2 * time.Millisecond) }

type boardResponse struct {
	Columns   map[domain.Status][]domain.Ticket `json:"columns"`
	DoneLimit int                               `json:"doneLimit"`
	OlderDone bool                              `json:"olderDone"`
}

func (f *boardFixture) board(project int64) boardResponse {
	f.t.Helper()
	r := httptest.NewRequest("GET", fmt.Sprintf("/api/projects/%d/board", project), nil)
	r.Header.Set("Authorization", "Bearer tok")
	w := httptest.NewRecorder()
	f.srv.Handler().ServeHTTP(w, r)
	if w.Code != 200 {
		f.t.Fatalf("board: %d %s", w.Code, w.Body)
	}
	var out boardResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		f.t.Fatal(err)
	}
	return out
}

func titles(ts []domain.Ticket) []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.Title
	}
	return out
}

// numbered is prefix1..prefixN, listed from `from` down to `to`.
func numbered(prefix string, from, to int) []string {
	out := []string{}
	for i := from; i >= to; i-- {
		out = append(out, fmt.Sprintf("%s%d", prefix, i))
	}
	return out
}

// Done shows only the newest 10 tickets and, counted on their own, the
// newest 10 jobs: older ones are not in the response at all, and jobs
// finishing after the tickets do not push them off. Every other column
// shows everything, and the Manager's tools (which read ProjectTickets)
// still see every ticket.
func TestBoardShowsTheLatestTenTicketsAndJobsInDone(t *testing.T) {
	f := newBoardFixture(t)
	p, other := f.project("p"), f.project("other")
	for i := 1; i <= 15; i++ {
		f.add(p, domain.KindTicket, domain.StatusBacklog, fmt.Sprintf("b%d", i))
	}
	for i := 1; i <= 12; i++ {
		f.add(p, domain.KindTicket, domain.StatusDone, fmt.Sprintf("t%d", i))
	}
	for i := 1; i <= 15; i++ {
		f.add(p, domain.KindJob, domain.StatusDone, fmt.Sprintf("j%d", i))
	}
	f.add(p, domain.KindManager, domain.StatusDone, "conversation")
	f.add(other, domain.KindTicket, domain.StatusDone, "other's")

	b := f.board(p)
	if got := titles(b.Columns[domain.StatusBacklog]); len(got) != 15 {
		t.Fatalf("backlog = %v, want all 15", got)
	}
	want := append(numbered("j", 15, 6), numbered("t", 12, 3)...)
	if got := titles(b.Columns[domain.StatusDone]); !reflect.DeepEqual(got, want) {
		t.Fatalf("done = %v, want %v", got, want)
	}
	if b.DoneLimit != 10 || !b.OlderDone {
		t.Fatalf("doneLimit = %d, olderDone = %v; want 10, true", b.DoneLimit, b.OlderDone)
	}

	all, err := f.st.ProjectTickets(f.ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 15+12+15 {
		t.Fatalf("ProjectTickets = %d tickets, want every one of the 42", len(all))
	}

	// One more ticket reaches Done: it goes on top and the oldest of the 10
	// tickets drops off; the jobs stay.
	b1 := b.Columns[domain.StatusBacklog][0]
	b1.Status = domain.StatusDone
	f.update(&b1)
	want = append([]string{b1.Title}, append(numbered("j", 15, 6), numbered("t", 12, 4)...)...)
	if got := titles(f.board(p).Columns[domain.StatusDone]); !reflect.DeepEqual(got, want) {
		t.Fatalf("after one more done: %v, want %v", got, want)
	}
}

// 12 tickets and 12 jobs in Done: the 2 oldest of each are left out,
// newest first across both kinds.
func TestBoardDoneInterleavesTicketsAndJobs(t *testing.T) {
	f := newBoardFixture(t)
	p := f.project("p")
	want := []string{}
	for i := 1; i <= 12; i++ {
		f.add(p, domain.KindTicket, domain.StatusDone, fmt.Sprintf("t%d", i))
		f.add(p, domain.KindJob, domain.StatusDone, fmt.Sprintf("j%d", i))
	}
	for i := 12; i >= 3; i-- {
		want = append(want, fmt.Sprintf("j%d", i), fmt.Sprintf("t%d", i))
	}
	b := f.board(p)
	if got := titles(b.Columns[domain.StatusDone]); !reflect.DeepEqual(got, want) {
		t.Fatalf("done = %v, want %v", got, want)
	}
	if !b.OlderDone {
		t.Fatal("olderDone = false, want true")
	}
}

// A won't-do ticket sits in Done, so it counts toward the 10 tickets.
func TestBoardWontDoCountsTowardDone(t *testing.T) {
	f := newBoardFixture(t)
	p := f.project("p")
	for i := 1; i <= 10; i++ {
		f.add(p, domain.KindTicket, domain.StatusDone, fmt.Sprintf("m%d", i))
	}
	w := f.add(p, domain.KindTicket, domain.StatusBacklog, "wont")
	at := time.Now().UTC()
	w.Status, w.WontDoAt, w.WontDoReason = domain.StatusDone, &at, "not needed"
	f.update(&w)

	b := f.board(p)
	want := append([]string{"wont"}, numbered("m", 10, 2)...)
	if got := titles(b.Columns[domain.StatusDone]); !reflect.DeepEqual(got, want) {
		t.Fatalf("done = %v, want %v", got, want)
	}
	if !b.OlderDone {
		t.Fatal("olderDone = false, want true")
	}
}

// With at most 10 tickets and 10 jobs in Done, nothing is left out: all 20
// show and there is no note.
func TestBoardDoneWithNothingOlder(t *testing.T) {
	f := newBoardFixture(t)
	p := f.project("p")
	for i := 1; i <= 10; i++ {
		f.add(p, domain.KindTicket, domain.StatusDone, fmt.Sprintf("t%d", i))
		f.add(p, domain.KindJob, domain.StatusDone, fmt.Sprintf("j%d", i))
	}
	b := f.board(p)
	if n := len(b.Columns[domain.StatusDone]); n != 20 {
		t.Fatalf("done has %d cards, want 20", n)
	}
	if b.OlderDone {
		t.Fatal("olderDone = true, want false")
	}
}
