package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// fakeTokens creates the repository it is told to and records every call.
type fakeTokens struct {
	repo  domain.CreatedRepo
	err   error
	calls []string
}

func (f *fakeTokens) List(context.Context) ([]domain.GitHubToken, error) {
	f.calls = append(f.calls, "List")
	return nil, nil
}

func (f *fakeTokens) Add(context.Context, string, string) (domain.GitHubToken, error) {
	f.calls = append(f.calls, "Add")
	return domain.GitHubToken{}, nil
}

func (f *fakeTokens) Remove(context.Context, int64) error {
	f.calls = append(f.calls, "Remove")
	return nil
}

func (f *fakeTokens) Repos(context.Context) ([]domain.GitHubRepoGroup, error) {
	f.calls = append(f.calls, "Repos")
	return nil, nil
}

func (f *fakeTokens) CreateRepo(_ context.Context, owner, name, description string, private bool) (domain.CreatedRepo, error) {
	f.calls = append(f.calls, fmt.Sprintf("CreateRepo %s %s %q private=%v", owner, name, description, private))
	return f.repo, f.err
}

// offGitHub panics, failing the test, on any GitHub call.
type offGitHub struct{ orchestrator.GitHub }

type newProjectEnv struct {
	t      *testing.T
	st     *store.Store
	tokens *fakeTokens
	h      http.Handler
}

func newNewProjectEnv(t *testing.T) *newProjectEnv {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	o := orchestrator.New(orchestrator.Options{Config: cfg, Store: st, GitHub: offGitHub{}})
	tk := &fakeTokens{}
	srv := &Server{Auth: &Auth{Token: "tok", Secret: []byte("s")}, Orch: o, Store: st, Tokens: tk, GitHub: offGitHub{}}
	return &newProjectEnv{t: t, st: st, tokens: tk, h: srv.Handler()}
}

func (e *newProjectEnv) do(method, path, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	r := httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
	r.Header.Set("X-Requested-With", "remote-agent")
	r.Header.Set("Authorization", "Bearer tok")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func (e *newProjectEnv) projects() []domain.Project {
	e.t.Helper()
	ps, err := e.st.Projects(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	return ps
}

// New project under the user's own account: one create request with the
// form's answers, then the project is on the board with the default branch
// GitHub returned and the chosen agent, model and effort, and the only thing
// left is protecting the default branch.
func TestNewProjectPutsTheRepositoryOnTheBoard(t *testing.T) {
	e := newNewProjectEnv(t)
	e.tokens.repo = domain.CreatedRepo{Repo: "me/demo", DefaultBranch: "trunk", HTMLURL: "https://github.com/me/demo",
		Private: true, Token: "me", Reaches: true}
	w := e.do("POST", "/api/github/repos", `{"owner":" me ","name":" demo ","description":" notes ","private":true,"agent":"pi","model":"m1","effort":"high"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("POST = %d %s", w.Code, w.Body)
	}
	if got := strings.Join(e.tokens.calls, "\n"); got != `CreateRepo me demo "notes" private=true` {
		t.Errorf("token calls = %s", got)
	}
	var res domain.NewProjectResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	p := res.Project
	if p.ID == 0 || p.Name != "demo" || p.Repo != "me/demo" || p.DefaultBranch != "trunk" || p.Agent != "pi" || p.Model != "m1" || p.Effort != "high" {
		t.Errorf("project = %+v", p)
	}
	if ps := e.projects(); len(ps) != 1 || ps[0].Repo != "me/demo" {
		t.Errorf("board = %+v", ps)
	}
	if len(res.ToDo) != 1 || res.ToDo[0].Title != "Protect the default branch" || res.ToDo[0].URL != "https://github.com/me/demo/settings/branches" ||
		!strings.Contains(res.ToDo[0].Detail, "GitHub Pro or Team") {
		t.Errorf("to do = %+v", res.ToDo)
	}
}

// Under an organization, public, with a token that does not reach the new
// repository: the project is still on the board, and the list says to give
// the token access and to check the Actions token, each with its link.
func TestNewProjectListsWhatIsLeft(t *testing.T) {
	e := newNewProjectEnv(t)
	e.tokens.repo = domain.CreatedRepo{Repo: "Syntxio/web", DefaultBranch: "main", HTMLURL: "https://github.com/Syntxio/web",
		Org: true, Token: "Syntxio", Reaches: false}
	w := e.do("POST", "/api/github/repos", `{"owner":"Syntxio","name":"web","private":false}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("POST = %d %s", w.Code, w.Body)
	}
	var res domain.NewProjectResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Project.Repo != "Syntxio/web" || res.Project.Agent != domain.AgentClaude {
		t.Errorf("project = %+v", res.Project)
	}
	if got := strings.Join(e.tokens.calls, "\n"); got != `CreateRepo Syntxio web "" private=false` {
		t.Errorf("token calls = %s", got)
	}
	var urls, titles []string
	for _, s := range res.ToDo {
		urls, titles = append(urls, s.URL), append(titles, s.Title)
	}
	wantURLs := []string{"https://github.com/settings/personal-access-tokens", "https://github.com/Syntxio/web/settings/branches", "https://github.com/Syntxio/web/settings/actions"}
	if strings.Join(urls, " ") != strings.Join(wantURLs, " ") {
		t.Errorf("links = %v, want %v (titles %v)", urls, wantURLs, titles)
	}
	if !strings.Contains(res.ToDo[0].Detail, "“Syntxio” does not reach Syntxio/web") {
		t.Errorf("access step = %+v", res.ToDo[0])
	}
	if strings.Contains(res.ToDo[1].Detail, "Pro") {
		t.Errorf("a public repository's branch step mentions the paid plans: %q", res.ToDo[1].Detail)
	}
}

// A request that leaves the visibility out creates a private repository.
func TestNewProjectIsPrivateByDefault(t *testing.T) {
	e := newNewProjectEnv(t)
	e.tokens.repo = domain.CreatedRepo{Repo: "me/demo", DefaultBranch: "main", Private: true, Reaches: true}
	if w := e.do("POST", "/api/github/repos", `{"owner":"me","name":"demo"}`); w.Code != http.StatusCreated {
		t.Fatalf("POST = %d %s", w.Code, w.Body)
	}
	if got := strings.Join(e.tokens.calls, "\n"); got != `CreateRepo me demo "" private=true` {
		t.Errorf("token calls = %s", got)
	}
}

// When GitHub refuses, the user reads why, and nothing reaches the board.
func TestNewProjectRefused(t *testing.T) {
	e := newNewProjectEnv(t)
	e.tokens.err = fmt.Errorf("%w: GitHub refused to create the repository: Repository creation failed. (name already exists on this account)", orchestrator.ErrInvalid)
	w := e.do("POST", "/api/github/repos", `{"owner":"me","name":"demo"}`)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "name already exists on this account") {
		t.Errorf("POST = %d %s", w.Code, w.Body)
	}
	if ps := e.projects(); len(ps) != 0 {
		t.Errorf("a refused repository reached the board: %+v", ps)
	}

	for _, body := range []string{`{"name":"demo"}`, `{"owner":"me","name":"  "}`, `{"owner":"a/b","name":"demo"}`} {
		e.tokens.calls = nil
		if w := e.do("POST", "/api/github/repos", body); w.Code != http.StatusBadRequest {
			t.Errorf("POST %s = %d %s, want 400", body, w.Code, w.Body)
		}
		if len(e.tokens.calls) != 0 {
			t.Errorf("POST %s asked GitHub: %v", body, e.tokens.calls)
		}
	}
}

// Deleting a project made with New project only takes it off the board: no
// request reaches GitHub (offGitHub would panic on any).
func TestNewProjectDeleteLeavesTheRepository(t *testing.T) {
	e := newNewProjectEnv(t)
	e.tokens.repo = domain.CreatedRepo{Repo: "me/demo", DefaultBranch: "main", Reaches: true}
	w := e.do("POST", "/api/github/repos", `{"owner":"me","name":"demo"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("POST = %d %s", w.Code, w.Body)
	}
	var res domain.NewProjectResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	e.tokens.calls = nil
	if w := e.do("DELETE", fmt.Sprintf("/api/projects/%d", res.Project.ID), ""); w.Code != http.StatusOK {
		t.Fatalf("DELETE = %d %s", w.Code, w.Body)
	}
	if len(e.tokens.calls) != 0 {
		t.Errorf("deleting the project used the GitHub tokens: %v", e.tokens.calls)
	}
	if _, err := e.st.Project(context.Background(), res.Project.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("project still there: %v", err)
	}
}

// A link that GitHub's address does not explain falls back to github.com.
func TestSetupStepsWithoutGitHubsAddress(t *testing.T) {
	steps := setupSteps(domain.CreatedRepo{Repo: "me/demo", Reaches: true})
	if len(steps) != 1 || steps[0].URL != "https://github.com/me/demo/settings/branches" {
		t.Errorf("steps = %+v", steps)
	}
}
