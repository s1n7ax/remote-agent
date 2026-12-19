package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/s1n7ax/remote-agent/internal/config"
	"github.com/s1n7ax/remote-agent/internal/domain"
	"github.com/s1n7ax/remote-agent/internal/orchestrator"
	"github.com/s1n7ax/remote-agent/internal/store"
)

// The ticket detail says whether the title and idea are editable, and a
// PATCH of them on a started ticket is refused with 409.
func TestEditTicketEndpoint(t *testing.T) {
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
	a := &Auth{Token: "tok", Secret: []byte("s")}
	h := (&Server{Auth: a, Orch: o, Store: st}).Handler()
	do := func(method, path string, in any) (int, map[string]any) {
		t.Helper()
		b, _ := json.Marshal(in)
		r := httptest.NewRequest(method, path, bytes.NewReader(b))
		r.Header.Set("X-Requested-With", "remote-agent")
		r.Header.Set("Authorization", "Bearer tok")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		out := map[string]any{}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}

	code, out := do("POST", "/api/projects/"+itoa(p.ID)+"/tickets", map[string]any{"idea": "fix it", "agent": "fake"})
	if code != http.StatusCreated {
		t.Fatalf("create ticket = %d %v", code, out)
	}
	tid := int64(out["id"].(float64))
	if code, out = do("GET", "/api/tickets/"+itoa(tid), nil); code != http.StatusOK || out["editable"] != true {
		t.Fatalf("new ticket detail = %d editable=%v", code, out["editable"])
	}
	if code, out = do("PATCH", "/api/tickets/"+itoa(tid), map[string]any{"title": "", "idea": "Fix the header\nplease"}); code != http.StatusOK || out["title"] != "Fix the header" {
		t.Fatalf("edit = %d %v", code, out)
	}
	if code, out = do("PATCH", "/api/tickets/"+itoa(tid), map[string]any{"idea": "  "}); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "the idea is empty") {
		t.Fatalf("empty idea = %d %v", code, out)
	}

	now := time.Now()
	if _, err := st.CreateRun(ctx, domain.Run{TicketID: tid, Stage: domain.StageExplore, Status: domain.RunStopped, StartedAt: &now}); err != nil {
		t.Fatal(err)
	}
	if code, out = do("GET", "/api/tickets/"+itoa(tid), nil); code != http.StatusOK || out["editable"] != false {
		t.Fatalf("started ticket detail = %d editable=%v", code, out["editable"])
	}
	code, out = do("PATCH", "/api/tickets/"+itoa(tid), map[string]any{"title": "Other"})
	if code != http.StatusConflict || !strings.Contains(out["error"].(string), "already started") {
		t.Fatalf("edit of a started ticket = %d %v", code, out)
	}
}
