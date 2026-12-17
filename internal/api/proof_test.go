package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/s1n7ax/remote-agent/internal/config"
	"github.com/s1n7ax/remote-agent/internal/domain"
	"github.com/s1n7ax/remote-agent/internal/orchestrator"
	"github.com/s1n7ax/remote-agent/internal/store"
)

// The ticket detail names the proof's stored files, so the Proof tab can list
// the ones its report doesn't show; a file without a record is left out.
func TestTicketDetailNamesProofFiles(t *testing.T) {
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
	tk, err := st.CreateTicket(ctx, domain.Ticket{ProjectID: p.ID, Kind: domain.KindTicket, Title: "x", Status: domain.StatusInReview,
		Stage: domain.StageCI, Agent: domain.AgentFake})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []domain.Artifact{
		{ID: "html", TicketID: tk.ID, Name: "1-report.html", MIME: "text/html; charset=utf-8", Size: 1},
		{ID: "shot", TicketID: tk.ID, Name: "1-after.png", MIME: "image/png", Size: 1},
	} {
		if _, err := st.AddArtifact(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.AddProof(ctx, domain.Proof{TicketID: tk.ID, Verdict: "PASS", Report: "![s](/api/artifacts/shot)",
		Files: []string{"html", "shot", "gone"}}); err != nil {
		t.Fatal(err)
	}
	h := (&Server{Auth: &Auth{Token: "tok", Secret: []byte("s")}, Orch: o, Store: st}).Handler()
	r := httptest.NewRequest("GET", "/api/tickets/"+itoa(tk.ID), nil)
	r.Header.Set("Authorization", "Bearer tok")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var out struct {
		ProofFiles []domain.Artifact `json:"proofFiles"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); w.Code != http.StatusOK || err != nil {
		t.Fatalf("detail = %d %v %s", w.Code, err, w.Body)
	}
	if len(out.ProofFiles) != 2 || out.ProofFiles[0].ID != "html" || out.ProofFiles[0].Name != "1-report.html" ||
		out.ProofFiles[1].ID != "shot" || out.ProofFiles[1].Name != "1-after.png" {
		t.Fatalf("proofFiles = %+v", out.ProofFiles)
	}
}
