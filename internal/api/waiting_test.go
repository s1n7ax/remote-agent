package api

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/s1n7ax/remote-agent/internal/domain"
	"github.com/s1n7ax/remote-agent/internal/store"
)

// Waiting on you counts, per project, the tickets and jobs the board shows
// in Needs input, In review and Failed, each status on its own; Manager
// conversations and every other status are not counted.
func TestWaitingOnYou(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, err := st.CreateProject(ctx, domain.Project{Name: "a", Repo: "o/a", DefaultBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := st.CreateProject(ctx, domain.Project{Name: "b", Repo: "o/b", DefaultBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateProject(ctx, domain.Project{Name: "c", Repo: "o/c", DefaultBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	add := func(p int64, kind domain.Kind, status domain.Status) {
		t.Helper()
		if _, err := st.CreateTicket(ctx, domain.Ticket{ProjectID: p, Kind: kind, Title: "t", Status: status}); err != nil {
			t.Fatal(err)
		}
	}
	add(a.ID, domain.KindTicket, domain.StatusNeedsInput)
	add(a.ID, domain.KindTicket, domain.StatusNeedsInput)
	add(a.ID, domain.KindTicket, domain.StatusInReview)
	add(a.ID, domain.KindJob, domain.StatusFailed)
	add(a.ID, domain.KindTicket, domain.StatusWorking)
	add(a.ID, domain.KindTicket, domain.StatusDone)
	add(a.ID, domain.KindManager, domain.StatusNeedsInput)
	add(b.ID, domain.KindTicket, domain.StatusFailed)
	// c has nothing waiting.

	got, err := waitingOnYou(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	want := map[int64]map[domain.Status]int{
		a.ID: {domain.StatusNeedsInput: 2, domain.StatusInReview: 1, domain.StatusFailed: 1},
		b.ID: {domain.StatusFailed: 1},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("waiting = %v, want %v", got, want)
	}
}
