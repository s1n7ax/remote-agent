package api

import (
	"bytes"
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

// workflowsOnly answers CI watch's GitHub calls: one scheduled workflow and
// one without a schedule.
type workflowsOnly struct{ orchestrator.GitHub }

func (workflowsOnly) Workflows(context.Context, string) ([]orchestrator.Workflow, error) {
	return []orchestrator.Workflow{{ID: 1, Name: "daily", Path: ".github/workflows/daily.yml", State: "active"},
		{ID: 2, Name: "ci", Path: ".github/workflows/ci.yml", State: "active"}}, nil
}

func (workflowsOnly) WorkflowRuns(_ context.Context, _ string, id int64, _, event string, _ int) ([]orchestrator.WorkflowRun, error) {
	if id == 1 && event == "schedule" {
		return []orchestrator.WorkflowRun{{ID: 9, Event: "schedule", Conclusion: "success"}}, nil
	}
	return nil, nil
}

// CI watch is switched on per project, and each workflow has its own
// switch: scheduled ones start on.
func TestCIWatchSettings(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	o := orchestrator.New(orchestrator.Options{Config: cfg, Store: st, GitHub: workflowsOnly{}})
	h := (&Server{Auth: &Auth{Token: "tok", Secret: []byte("s")}, Orch: o, Store: st}).Handler()
	p, err := st.CreateProject(context.Background(), domain.Project{Name: "demo", Repo: "o/demo", DefaultBranch: "main", Agent: domain.AgentClaude})
	if err != nil {
		t.Fatal(err)
	}
	do := func(method, path, body string, out any) int {
		t.Helper()
		r := httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
		r.Header.Set("X-Requested-With", "remote-agent")
		r.Header.Set("Authorization", "Bearer tok")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if out != nil && w.Code == http.StatusOK {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
		return w.Code
	}
	base := "/api/projects/" + itoa(p.ID)

	var got domain.Project
	if code := do("PATCH", base, `{"ciWatch":true}`, &got); code != http.StatusOK || !got.CIWatch {
		t.Fatalf("PATCH ciWatch = %d %+v", code, got)
	}
	var list struct {
		Workflows []orchestrator.CIWorkflowView `json:"workflows"`
	}
	if code := do("GET", base+"/ci-watch", "", &list); code != http.StatusOK {
		t.Fatalf("GET ci-watch = %d", code)
	}
	if len(list.Workflows) != 2 || !list.Workflows[0].Scheduled || !list.Workflows[0].Watched || list.Workflows[1].Watched {
		t.Fatalf("workflows = %+v", list.Workflows)
	}
	if code := do("PUT", base+"/ci-watch/workflows/2", `{"watch":true}`, nil); code != http.StatusOK {
		t.Fatalf("PUT switch = %d", code)
	}
	if code := do("PUT", base+"/ci-watch/workflows/1", `{"watch":false}`, nil); code != http.StatusOK {
		t.Fatalf("PUT switch = %d", code)
	}
	if code := do("PUT", base+"/ci-watch/workflows/1", `{}`, nil); code != http.StatusBadRequest {
		t.Fatalf("PUT without watch = %d, want 400", code)
	}
	do("GET", base+"/ci-watch", "", &list)
	if list.Workflows[0].Watched || !list.Workflows[0].Custom || !list.Workflows[1].Watched {
		t.Fatalf("workflows after the switches = %+v", list.Workflows)
	}
	if code := do("PUT", "/api/projects/999/ci-watch/workflows/1", `{"watch":true}`, nil); code != http.StatusNotFound {
		t.Fatalf("PUT for a missing project = %d, want 404", code)
	}
}
