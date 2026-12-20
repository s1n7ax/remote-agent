package github

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// Workflow is one GitHub Actions workflow of a repository.
type Workflow struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
	// State is active, or why it is not: deleted, disabled_fork,
	// disabled_inactivity, disabled_manually.
	State   string `json:"state"`
	HTMLURL string `json:"html_url"`
}

// WorkflowRun is one run of a workflow.
type WorkflowRun struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Event      string `json:"event"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	HeadBranch string `json:"head_branch"`
	HeadSHA    string `json:"head_sha"`
	HTMLURL    string `json:"html_url"`
	RunNumber  int    `json:"run_number"`
	RunAttempt int    `json:"run_attempt"`
}

// Job is one job of a workflow run.
type Job struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	HTMLURL    string `json:"html_url"`
}

// Workflows lists a repository's GitHub Actions workflows.
func (c *Client) Workflows(ctx context.Context, repo string) ([]Workflow, error) {
	p, err := repoPath(repo)
	if err != nil {
		return nil, err
	}
	out := []Workflow{}
	path := p + "/actions/workflows?per_page=100"
	for i := 0; path != "" && i < maxPages; i++ {
		var page struct {
			Workflows []Workflow `json:"workflows"`
		}
		next, err := c.do(ctx, http.MethodGet, path, nil, &page)
		if err != nil {
			return nil, fmt.Errorf("workflows of %s: %w", repo, err)
		}
		out = append(out, page.Workflows...)
		path = next
	}
	return out, nil
}

// WorkflowRuns lists up to n of a workflow's finished runs on branch, the
// newest first. A non-empty event keeps only runs it started (schedule,
// push, …).
func (c *Client) WorkflowRuns(ctx context.Context, repo string, workflowID int64, branch, event string, n int) ([]WorkflowRun, error) {
	p, err := repoPath(repo)
	if err != nil {
		return nil, err
	}
	q := url.Values{}
	q.Set("branch", branch)
	q.Set("status", "completed")
	q.Set("exclude_pull_requests", "true")
	q.Set("per_page", strconv.Itoa(min(max(n, 1), 100)))
	if event != "" {
		q.Set("event", event)
	}
	var page struct {
		WorkflowRuns []WorkflowRun `json:"workflow_runs"`
	}
	path := fmt.Sprintf("%s/actions/workflows/%d/runs?%s", p, workflowID, q.Encode())
	if _, err := c.do(ctx, http.MethodGet, path, nil, &page); err != nil {
		return nil, fmt.Errorf("runs of workflow %d in %s: %w", workflowID, repo, err)
	}
	if page.WorkflowRuns == nil {
		page.WorkflowRuns = []WorkflowRun{}
	}
	return page.WorkflowRuns, nil
}

// RunJobs lists the jobs of a workflow run's latest attempt.
func (c *Client) RunJobs(ctx context.Context, repo string, runID int64) ([]Job, error) {
	p, err := repoPath(repo)
	if err != nil {
		return nil, err
	}
	out := []Job{}
	path := fmt.Sprintf("%s/actions/runs/%d/jobs?filter=latest&per_page=100", p, runID)
	for i := 0; path != "" && i < maxPages; i++ {
		var page struct {
			Jobs []Job `json:"jobs"`
		}
		next, err := c.do(ctx, http.MethodGet, path, nil, &page)
		if err != nil {
			return nil, fmt.Errorf("jobs of run %d in %s: %w", runID, repo, err)
		}
		out = append(out, page.Jobs...)
		path = next
	}
	return out, nil
}
