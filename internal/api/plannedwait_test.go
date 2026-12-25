package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/s1n7ax/sprintmind/internal/config"
	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/orchestrator"
	"github.com/s1n7ax/sprintmind/internal/store"
)

// The schedules list names the job that holds a schedule, and Continue now
// queues that job; it is refused when the job is in no planned wait.
func TestPlannedWaitEndpoints(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	o := orchestrator.New(orchestrator.Options{Config: cfg, Store: st, GitHub: issuesOnly{}})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	p, err := st.CreateProject(ctx, domain.Project{Name: "d", Repo: "a/d", DefaultBranch: "main", Agent: domain.AgentFake})
	must(err)
	sc, err := st.CreateSchedule(ctx, domain.Schedule{ProjectID: p.ID, Name: "Songs", Cron: "0 9 * * *", Prompt: "x", Agent: domain.AgentFake})
	must(err)
	_, err = st.CreateSchedule(ctx, domain.Schedule{ProjectID: p.ID, Name: "Other", Cron: "0 9 * * *", Prompt: "x", Agent: domain.AgentFake})
	must(err)
	job, err := st.CreateTicket(ctx, domain.Ticket{ProjectID: p.ID, Kind: domain.KindJob, Title: "Songs today", Status: domain.StatusWaiting, Stage: domain.StageJob, ScheduleID: sc.ID})
	must(err)
	run, err := st.CreateRun(ctx, domain.Run{TicketID: job.ID, Stage: domain.StageJob, Status: domain.RunSucceeded})
	must(err)
	at := time.Now().Add(time.Hour)
	w, err := st.AddPlannedWait(ctx, domain.PlannedWait{TicketID: job.ID, RunID: run.ID, Stage: domain.StageJob, Reason: "quota", Handover: "note", ContinueAt: &at})
	must(err)
	job.PlannedWait, job.InPlannedWait, job.WaitUntil = &w, true, &at
	must(st.UpdateTicket(ctx, &job))

	h := (&Server{Auth: &Auth{Token: "tok", Secret: []byte("s")}, Orch: o, Store: st}).Handler()
	do := func(method, path string, out any) int {
		t.Helper()
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("X-Requested-With", "sprintmind")
		r.Header.Set("Authorization", "Bearer tok")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		_ = json.Unmarshal(rec.Body.Bytes(), out)
		return rec.Code
	}

	var scs []domain.Schedule
	if code := do("GET", "/api/projects/"+itoa(p.ID)+"/schedules", &scs); code != http.StatusOK || len(scs) != 2 {
		t.Fatalf("schedules = %d %+v", code, scs)
	}
	for _, s := range scs {
		if held := s.HeldBy != nil; held != (s.ID == sc.ID) || held && (s.HeldBy.TicketID != job.ID || s.HeldBy.Title != "Songs today") {
			t.Errorf("schedule %q held by %+v", s.Name, s.HeldBy)
		}
	}

	var got domain.Ticket
	if code := do("POST", "/api/tickets/"+itoa(job.ID)+"/continue", &got); code != http.StatusOK || got.Status != domain.StatusReady || got.InPlannedWait || got.PlannedWait == nil {
		t.Fatalf("continue = %d %+v", code, got)
	}
	if code := do("POST", "/api/tickets/"+itoa(job.ID)+"/continue", &struct{}{}); code != http.StatusBadRequest {
		t.Fatalf("continue twice = %d, want 400", code)
	}
}
