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

	"github.com/s1n7ax/remote-agent/internal/config"
	"github.com/s1n7ax/remote-agent/internal/domain"
	"github.com/s1n7ax/remote-agent/internal/orchestrator"
	"github.com/s1n7ax/remote-agent/internal/store"
)

func TestRequestChangesEndpoint(t *testing.T) {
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
	review, err := st.CreateTicket(ctx, domain.Ticket{ProjectID: p.ID, Kind: domain.KindTicket, Title: "x", Status: domain.StatusInReview,
		Stage: domain.StageCI, Agent: domain.AgentFake, VerifiedSHA: "abc"})
	if err != nil {
		t.Fatal(err)
	}
	backlog, err := st.CreateTicket(ctx, domain.Ticket{ProjectID: p.ID, Kind: domain.KindTicket, Title: "y", Status: domain.StatusBacklog,
		Stage: domain.StageExplore, Agent: domain.AgentFake})
	if err != nil {
		t.Fatal(err)
	}
	h := (&Server{Auth: &Auth{Token: "tok", Secret: []byte("s")}, Orch: o, Store: st}).Handler()
	do := func(method, path string, in any) (int, map[string]any) {
		t.Helper()
		body, _ := json.Marshal(in)
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		r.Header.Set("X-Requested-With", "remote-agent")
		r.Header.Set("Authorization", "Bearer tok")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		out := map[string]any{}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}

	path := "/api/tickets/" + itoa(review.ID) + "/request-changes"
	if code, out := do("POST", path, map[string]any{"note": " "}); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "note is required") {
		t.Fatalf("empty note = %d %v", code, out)
	}
	if code, out := do("POST", "/api/tickets/"+itoa(backlog.ID)+"/request-changes", map[string]any{"note": "fix"}); code != http.StatusBadRequest {
		t.Fatalf("backlog ticket = %d %v", code, out)
	}
	code, out := do("POST", path, map[string]any{"note": "the button is too small"})
	if code != http.StatusOK || out["status"] != "ready" || out["stage"] != "fix" {
		t.Fatalf("request changes = %d %v", code, out)
	}
	code, out = do("GET", "/api/tickets/"+itoa(review.ID), nil)
	crs, _ := out["changeRequests"].([]any)
	if code != http.StatusOK || len(crs) != 1 || crs[0].(map[string]any)["note"] != "the button is too small" {
		t.Fatalf("ticket detail = %d %v", code, out["changeRequests"])
	}
}
