package github

import (
	"net/http"
	"testing"
)

func TestWorkflows(t *testing.T) {
	f, c := newFake(t)
	f.json("GET /repos/o/r/actions/workflows", map[string]any{
		"total_count": 2,
		"workflows": []map[string]any{
			{"id": 1, "name": "ci", "path": ".github/workflows/ci.yml", "state": "active"},
			{"id": 2, "name": "daily", "path": ".github/workflows/daily.yml", "state": "disabled_manually"},
		},
	})
	ws, err := c.Workflows(ctx, "o/r")
	if err != nil {
		t.Fatal(err)
	}
	if len(ws) != 2 || ws[0].ID != 1 || ws[0].Name != "ci" || ws[1].State != "disabled_manually" {
		t.Errorf("Workflows = %+v", ws)
	}
}

func TestWorkflowRuns(t *testing.T) {
	f, c := newFake(t)
	f.on("GET /repos/o/r/actions/workflows/7/runs", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		for k, want := range map[string]string{"branch": "main", "status": "completed", "event": "schedule", "per_page": "5", "exclude_pull_requests": "true"} {
			if got := q.Get(k); got != want {
				t.Errorf("%s = %q, want %q", k, got, want)
			}
		}
		writeJSON(w, map[string]any{"total_count": 1, "workflow_runs": []map[string]any{
			{"id": 99, "event": "schedule", "status": "completed", "conclusion": "failure", "head_sha": "abc", "html_url": "https://x/99"},
		}})
	})
	runs, err := c.WorkflowRuns(ctx, "o/r", 7, "main", "schedule", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].ID != 99 || runs[0].Conclusion != "failure" || runs[0].HTMLURL != "https://x/99" {
		t.Errorf("WorkflowRuns = %+v", runs)
	}
	f.on("GET /repos/o/r/actions/workflows/8/runs", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := r.URL.Query()["event"]; ok {
			t.Errorf("event sent for any event: %s", r.URL.RawQuery)
		}
		writeJSON(w, map[string]any{"total_count": 0})
	})
	runs, err = c.WorkflowRuns(ctx, "o/r", 8, "main", "", 1)
	if err != nil || runs == nil || len(runs) != 0 {
		t.Errorf("WorkflowRuns with no runs = %v, %v", runs, err)
	}
}

func TestRunJobs(t *testing.T) {
	f, c := newFake(t)
	f.on("GET /repos/o/r/actions/runs/99/jobs", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("filter"); got != "latest" {
			t.Errorf("filter = %q", got)
		}
		writeJSON(w, map[string]any{"total_count": 2, "jobs": []map[string]any{
			{"id": 1, "name": "test", "status": "completed", "conclusion": "failure", "html_url": "https://x/j1"},
			{"id": 2, "name": "lint", "status": "completed", "conclusion": "success"},
		}})
	})
	jobs, err := c.RunJobs(ctx, "o/r", 99)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 2 || jobs[0].Conclusion != "failure" || jobs[0].HTMLURL != "https://x/j1" {
		t.Errorf("RunJobs = %+v", jobs)
	}
}
