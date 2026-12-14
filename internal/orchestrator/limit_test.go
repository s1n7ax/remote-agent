package orchestrator

import (
	"errors"
	"testing"
	"time"

	"github.com/s1n7ax/remote-agent/internal/domain"
)

// The parallel-run limit set in Settings applies at once, without a
// restart: a raise starts waiting tickets, a cut stops no working run, and
// clearing it brings the server config's value back.
func TestParallelLimitFromSettings(t *testing.T) {
	h := newHarness(t) // the server config allows 2
	for _, title := range []string{"One", "Two", "Three", "Four", "Five"} {
		h.newTicket(domain.Ticket{Title: title, Stage: domain.StageBuild}) // the question lane takes none
	}
	runs := []*testRun{h.nextRun(), h.nextRun()}
	h.noRun(100 * time.Millisecond)
	if l, err := h.o.MaxParallel(h.ctx); err != nil || l.Set != 0 || l.Effective() != 2 {
		t.Fatalf("limit = %+v, %v; want the server config's 2", l, err)
	}

	if err := h.o.SetMaxParallel(h.ctx, 4); err != nil {
		t.Fatal(err)
	}
	runs = append(runs, h.nextRun(), h.nextRun())
	h.noRun(100 * time.Millisecond)
	if got := h.o.ActiveRuns(); got != 4 {
		t.Fatalf("active runs = %d, want 4", got)
	}

	if err := h.o.SetMaxParallel(h.ctx, 1); err != nil {
		t.Fatal(err)
	}
	h.noRun(100 * time.Millisecond)
	for _, r := range runs {
		if r.Sess.isEnded() || r.Ctx.Err() != nil {
			t.Fatalf("run %d stopped when the limit was lowered", r.ID())
		}
	}
	if got := h.o.ActiveRuns(); got != 4 {
		t.Fatalf("active runs = %d, want the 4 still working", got)
	}

	for _, bad := range []int{-1, 21} {
		if err := h.o.SetMaxParallel(h.ctx, bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("SetMaxParallel(%d) = %v, want ErrInvalid", bad, err)
		}
	}
	if l, _ := h.o.MaxParallel(h.ctx); l.Set != 1 {
		t.Fatalf("limit = %+v after refused values, want 1 kept", l)
	}

	// A new orchestrator on the same store, as after a restart, keeps it.
	again := New(Options{Config: h.cfg, Store: h.st})
	if l, _ := again.MaxParallel(h.ctx); l.Effective() != 1 || l.Set != 1 || l.Default != 2 {
		t.Fatalf("limit after restart = %+v, want 1 from Settings", l)
	}

	if err := h.o.SetMaxParallel(h.ctx, 0); err != nil {
		t.Fatal(err)
	}
	if l, _ := h.o.MaxParallel(h.ctx); l.Set != 0 || l.Effective() != 2 {
		t.Fatalf("limit = %+v, want the server config's 2 back", l)
	}
	h.noRun(100 * time.Millisecond) // 4 working, limit 2

	if err := h.o.SetMaxParallel(h.ctx, 5); err != nil {
		t.Fatal(err)
	}
	h.nextRun()
	if got := h.o.ActiveRuns(); got != 5 {
		t.Fatalf("active runs = %d, want 5", got)
	}
}
