package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/s1n7ax/remote-agent/internal/domain"
	"github.com/s1n7ax/remote-agent/internal/orchestrator"
	"github.com/s1n7ax/remote-agent/internal/store"
)

// fakeGH is a GitHub where each token reaches one owner's repositories,
// over REST (/api) and git smart HTTP (/git). It records which token served
// each call.
type fakeGH struct {
	t      *testing.T
	srv    *httptest.Server
	root   string
	mu     sync.Mutex
	owners map[string]string // token → owner
	repos  map[string][]string
	expiry map[string]string // token → expiry header
	used   []string          // "<token> <what>"
	// New project: the account a token acts for (its owner when unset),
	// the tokens with the Repository creation permission, and the ones
	// limited to selected repositories, which do not reach what they create.
	logins   map[string]string
	creators map[string]bool
	selected map[string]bool
}

func newFakeGH(t *testing.T) *fakeGH {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	f := &fakeGH{t: t, root: t.TempDir(), owners: map[string]string{}, repos: map[string][]string{}, expiry: map[string]string{},
		logins: map[string]string{}, creators: map[string]bool{}, selected: map[string]bool{}}
	gitBin, _ := exec.LookPath("git")
	backend := &cgi.Handler{Path: gitBin, Args: []string{"http-backend"}, Root: "/git",
		Env: []string{"GIT_PROJECT_ROOT=" + f.root, "GIT_HTTP_EXPORT_ALL=1"}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rest, ok := strings.CutPrefix(r.URL.Path, "/git/"); ok {
			tok := ""
			if u, p, ok := r.BasicAuth(); ok && u == "x-access-token" {
				tok = p
			}
			repo := strings.Join(strings.SplitN(rest, "/", 3)[:2], "/")
			repo = strings.TrimSuffix(repo, ".git")
			if !f.allowed(w, tok, repo, "git") {
				return
			}
			backend.ServeHTTP(w, r)
			return
		}
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		f.mu.Lock()
		owner, known := f.owners[tok]
		f.mu.Unlock()
		if !known {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"message":"Bad credentials"}`)
			return
		}
		if e := f.expiry[tok]; e != "" {
			w.Header().Set("GitHub-Authentication-Token-Expiration", e)
		}
		path := strings.TrimPrefix(r.URL.Path, "/api")
		if f.createRepo(w, r, tok, owner, path) {
			return
		}
		if path == "/user/repos" {
			out := []map[string]any{}
			for _, name := range f.repos[owner] {
				out = append(out, map[string]any{"full_name": owner + "/" + name})
			}
			f.record(tok, "list")
			_ = json.NewEncoder(w).Encode(out)
			return
		}
		parts := strings.SplitN(strings.TrimPrefix(path, "/repos/"), "/", 3)
		if len(parts) < 2 || !f.allowed(w, tok, parts[0]+"/"+parts[1], r.Method+" "+path) {
			return
		}
		switch {
		case len(parts) == 2:
			_ = json.NewEncoder(w).Encode(map[string]any{"full_name": parts[0] + "/" + parts[1], "default_branch": "main"})
		case parts[2] == "issues" && r.Method == http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"number": 7}`)
		case parts[2] == "issues":
			_, _ = io.WriteString(w, `[]`)
		case r.Method == http.MethodPatch && (strings.HasPrefix(parts[2], "issues/") || strings.HasPrefix(parts[2], "pulls/")):
			_, _ = io.WriteString(w, `{"number": 7, "state": "closed"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"message":"Not Found"}`)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// createRepo serves GET /user and the two create-repository endpoints, like
// GitHub: a token creates only under its own owner, and only with the
// Repository creation permission. It reports whether it served r.
func (f *fakeGH) createRepo(w http.ResponseWriter, r *http.Request, tok, owner, path string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	login := f.logins[tok]
	if login == "" {
		login = owner
	}
	if path == "/user" {
		_ = json.NewEncoder(w).Encode(map[string]any{"login": login})
		return true
	}
	under := ""
	switch {
	case r.Method == http.MethodPost && path == "/user/repos":
		under = login
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/orgs/") && strings.HasSuffix(path, "/repos"):
		under = strings.TrimSuffix(strings.TrimPrefix(path, "/orgs/"), "/repos")
	default:
		return false
	}
	var in struct {
		Name, Description string
		Private           bool
		AutoInit          bool `json:"auto_init"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	f.used = append(f.used, fmt.Sprintf("%s POST %s %s %q private=%v init=%v", tok, path, in.Name, in.Description, in.Private, in.AutoInit))
	if !strings.EqualFold(under, owner) || !f.creators[tok] {
		w.Header().Set("X-Accepted-GitHub-Permissions", "administration=write; repository_creation=write")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"message":"Resource not accessible by personal access token"}`)
		return true
	}
	for _, n := range f.repos[owner] {
		if strings.EqualFold(n, in.Name) {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = io.WriteString(w, `{"message":"Repository creation failed.","errors":[{"resource":"Repository","code":"custom","field":"name","message":"name already exists on this account"}]}`)
			return true
		}
	}
	if !f.selected[tok] {
		f.repos[owner] = append(f.repos[owner], in.Name)
	}
	if in.Name == "lost-answer" {
		// GitHub created it, but its answer never arrives.
		if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
			_ = conn.Close()
		}
		return true
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{"full_name": owner + "/" + in.Name, "default_branch": "main",
		"private": in.Private, "html_url": "https://github.com/" + owner + "/" + in.Name})
	return true
}

func (f *fakeGH) record(tok, what string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.used = append(f.used, tok+" "+what)
}

// allowed answers like GitHub: 401 for an unknown token, 404 for a repo it
// does not reach.
func (f *fakeGH) allowed(w http.ResponseWriter, tok, repo, what string) bool {
	f.mu.Lock()
	owner, known := f.owners[tok]
	f.mu.Unlock()
	if !known {
		w.Header().Set("WWW-Authenticate", `Basic realm="GitHub"`)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"message":"Bad credentials"}`)
		return false
	}
	if !strings.EqualFold(ownerOf(repo), owner) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"message":"Not Found"}`)
		return false
	}
	f.record(tok, what)
	return true
}

// addRepo creates owner/name with one commit and makes token reach it.
func (f *fakeGH) addRepo(token, owner, name string) {
	f.mu.Lock()
	f.owners[token] = owner
	f.repos[owner] = append(f.repos[owner], name)
	f.mu.Unlock()
	bare(f.t, f.root, owner+"/"+name, name)
	git(f.t, filepath.Join(f.root, owner+"/"+name+".git"), "config", "http.receivepack", "true")
}

func (f *fakeGH) revoke(token string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.owners, token)
}

func (f *fakeGH) usedBy(token string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, u := range f.used {
		if tok, what, _ := strings.Cut(u, " "); tok == token {
			out = append(out, what)
		}
	}
	return out
}

type note struct{ title, body string }

type notes struct {
	mu  sync.Mutex
	got []note
}

func (n *notes) Notify(_ context.Context, ev domain.NotifyEvent, title, body, _ string) {
	if ev != domain.NotifyToken {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.got = append(n.got, note{title, body})
}

func (n *notes) all() []note {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]note{}, n.got...)
}

func newTokens(t *testing.T, f *fakeGH) (*Tokens, *notes) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	n := &notes{}
	return &Tokens{St: st, APIURL: f.srv.URL + "/api", GraphQLURL: f.srv.URL + "/api/graphql", GitURL: f.srv.URL + "/git",
		Notifier: n, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}, n
}

// Every GitHub action of a project uses the token of the project's owner.
func TestTokensRouteByOwner(t *testing.T) {
	f := newFakeGH(t)
	f.addRepo("personal-tok", "me", "notes")
	f.addRepo("org-tok", "Syntxio", "riya-mandiya")
	tk, _ := newTokens(t, f)
	ctx := context.Background()
	for _, s := range []string{"personal-tok", "org-tok"} {
		if _, err := tk.Add(ctx, "", s); err != nil {
			t.Fatal(err)
		}
	}

	for repo, want := range map[string]string{"Syntxio/riya-mandiya": "org-tok", "me/notes": "personal-tok"} {
		other := map[string]string{"org-tok": "personal-tok", "personal-tok": "org-tok"}[want]
		before := len(f.usedBy(other))
		if b, err := tk.DefaultBranch(ctx, repo); err != nil || b != "main" {
			t.Fatalf("%s: default branch = %q, %v", repo, b, err)
		}
		if n, err := tk.CreateIssue(ctx, repo, "t", "b"); err != nil || n != 7 {
			t.Fatalf("%s: create issue = %d, %v", repo, n, err)
		}
		if _, err := tk.ListIssues(ctx, repo); err != nil {
			t.Fatalf("%s: list issues: %v", repo, err)
		}
		if err := tk.SetIssueState(ctx, repo, 7, "closed", "not_planned"); err != nil {
			t.Fatalf("%s: close issue: %v", repo, err)
		}
		if err := tk.SetPullState(ctx, repo, 7, "closed"); err != nil {
			t.Fatalf("%s: close pull: %v", repo, err)
		}
		dir := filepath.Join(t.TempDir(), "clone")
		if err := tk.Clone(ctx, repo, dir); err != nil {
			t.Fatalf("%s: clone: %v", repo, err)
		}
		if err := tk.Fetch(ctx, repo, dir); err != nil {
			t.Fatalf("%s: fetch: %v", repo, err)
		}
		git(t, dir, "checkout", "-q", "-b", "ticket")
		if err := os.WriteFile(filepath.Join(dir, "g"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		git(t, dir, "add", "g")
		git(t, dir, "commit", "-qm", "g")
		if err := tk.Push(ctx, repo, dir, "ticket"); err != nil {
			t.Fatalf("%s: push: %v", repo, err)
		}
		if len(f.usedBy(other)) != before {
			t.Errorf("%s: the %s token was used: %v", repo, other, f.usedBy(other)[before:])
		}
		got := strings.Join(f.usedBy(want), "\n")
		for _, call := range []string{"GET /repos/" + repo, "POST /repos/" + repo + "/issues", "PATCH /repos/" + repo + "/issues/7", "PATCH /repos/" + repo + "/pulls/7", "git"} {
			if !strings.Contains(got, call) {
				t.Errorf("%s: %q was not made with %s; calls: %s", repo, call, want, got)
			}
		}
	}
}

func TestTokensNoTokenNamesOwner(t *testing.T) {
	f := newFakeGH(t)
	f.addRepo("org-tok", "Syntxio", "riya-mandiya")
	tk, _ := newTokens(t, f)
	ctx := context.Background()
	tok, err := tk.Add(ctx, "", "org-tok")
	if err != nil {
		t.Fatal(err)
	}
	if tok.Owner != "Syntxio" || tok.Label != "Syntxio" || len(tok.Repos) != 1 || tok.ExpiresAt != nil {
		t.Errorf("added token = %+v", tok)
	}
	if err := tk.Remove(ctx, tok.ID); err != nil {
		t.Fatal(err)
	}
	_, err = tk.DefaultBranch(ctx, "Syntxio/riya-mandiya")
	var nt *NoTokenError
	if !errors.As(err, &nt) || err.Error() != "no GitHub token reaches Syntxio — add one in Settings" {
		t.Fatalf("err = %v; want the owner named", err)
	}
	err = tk.Clone(ctx, "Syntxio/riya-mandiya", filepath.Join(t.TempDir(), "c"))
	if !errors.As(err, &nt) {
		t.Errorf("clone err = %v", err)
	}
}

func TestTokensAddRefusesRejectedToken(t *testing.T) {
	f := newFakeGH(t)
	tk, _ := newTokens(t, f)
	ctx := context.Background()
	_, err := tk.Add(ctx, "x", "revoked")
	if !errors.Is(err, orchestrator.ErrInvalid) || !strings.Contains(err.Error(), "GitHub rejected the token") {
		t.Fatalf("err = %v", err)
	}
	if all, _ := tk.List(ctx); len(all) != 0 {
		t.Errorf("a rejected token was stored: %+v", all)
	}
	f.mu.Lock()
	f.owners["empty"] = "nobody"
	f.mu.Unlock()
	if _, err := tk.Add(ctx, "", "empty"); !errors.Is(err, orchestrator.ErrInvalid) {
		t.Errorf("a token that reaches nothing: err = %v", err)
	}
}

// A token GitHub starts rejecting is marked, notified once, and the other
// token that sees the same repository takes over.
func TestTokensRejectedTokenFallsBack(t *testing.T) {
	f := newFakeGH(t)
	f.addRepo("old", "Syntxio", "riya-mandiya")
	tk, n := newTokens(t, f)
	ctx := context.Background()
	if _, err := tk.Add(ctx, "first", "old"); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.owners["new"] = "Syntxio"
	f.mu.Unlock()
	if _, err := tk.Add(ctx, "second", "new"); err != nil {
		t.Fatal(err)
	}
	f.revoke("old")
	for range 2 {
		if b, err := tk.DefaultBranch(ctx, "Syntxio/riya-mandiya"); err != nil || b != "main" {
			t.Fatalf("default branch = %q, %v", b, err)
		}
	}
	tk.RefreshAll(ctx)
	all, _ := tk.List(ctx)
	if !all[0].Broken || all[0].Error == "" || all[1].Broken {
		t.Errorf("tokens = %+v", all)
	}
	got := n.all()
	if len(got) != 1 || !strings.Contains(got[0].body, "first") {
		t.Errorf("notifications = %+v; want one naming the token", got)
	}
}

func TestTokensExpiryWarnedOnce(t *testing.T) {
	f := newFakeGH(t)
	f.addRepo("soon", "me", "notes")
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	f.expiry["soon"] = "2026-12-20 00:00:00 UTC"
	tk, n := newTokens(t, f)
	tk.Now = func() time.Time { return now }
	ctx := context.Background()
	tok, err := tk.Add(ctx, "mine", "soon")
	if err != nil {
		t.Fatal(err)
	}
	if tok.ExpiresAt == nil || tok.ExpiresAt.Format("2006-01-02") != "2026-12-20" {
		t.Fatalf("expiry = %v", tok.ExpiresAt)
	}
	tk.RefreshAll(ctx)
	if len(n.all()) != 0 {
		t.Fatalf("warned 19 days ahead: %+v", n.all())
	}
	now = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	tk.RefreshAll(ctx)
	tk.RefreshAll(ctx)
	got := n.all()
	if len(got) != 1 || !strings.Contains(got[0].body, "mine") || !strings.Contains(got[0].body, "2026-12-20") {
		t.Fatalf("notifications = %+v; want one naming the token and date", got)
	}
}

func TestTokensImportOnce(t *testing.T) {
	f := newFakeGH(t)
	f.addRepo("file-tok", "me", "notes")
	tk, _ := newTokens(t, f)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "github-token")
	if err := os.WriteFile(path, []byte("file-tok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := tk.Import(ctx, path); err != nil {
			t.Fatal(err)
		}
	}
	if err := tk.Import(ctx, filepath.Join(t.TempDir(), "missing")); err != nil {
		t.Errorf("missing file: %v", err)
	}
	if err := tk.Import(ctx, ""); err != nil {
		t.Errorf("no file: %v", err)
	}
	all, _ := tk.List(ctx)
	if len(all) != 1 {
		t.Fatalf("tokens = %+v; want the file's token once", all)
	}
	// Not checked yet, it still serves the projects it always served.
	if b, err := tk.DefaultBranch(ctx, "me/notes"); err != nil || b != "main" {
		t.Errorf("default branch = %q, %v", b, err)
	}
	tk.RefreshAll(ctx)
	if all, _ = tk.List(ctx); all[0].Owner != "me" {
		t.Errorf("after the check: %+v", all[0])
	}
	// Removed in Settings, it is not imported again on the next start.
	if err := tk.Remove(ctx, all[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := tk.Import(ctx, path); err != nil {
		t.Fatal(err)
	}
	if all, _ = tk.List(ctx); len(all) != 0 {
		t.Errorf("a removed token came back: %+v", all)
	}
}

func TestTokensReposGrouped(t *testing.T) {
	f := newFakeGH(t)
	f.addRepo("p", "me", "notes")
	f.addRepo("o", "Syntxio", "riya-mandiya")
	f.addRepo("o", "Syntxio", "api")
	tk, _ := newTokens(t, f)
	ctx := context.Background()
	for _, s := range []string{"p", "o"} {
		if _, err := tk.Add(ctx, "", s); err != nil {
			t.Fatal(err)
		}
	}
	p, err := tk.St.CreateProject(ctx, domain.Project{Name: "notes", Repo: "me/notes", DefaultBranch: "main", Agent: domain.AgentClaude})
	if err != nil {
		t.Fatal(err)
	}
	f.addRepo("o", "Syntxio", "later") // granted after the token was added
	gs, err := tk.Repos(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(gs)
	want := `[{"owner":"me","repos":[{"repo":"me/notes","projectId":` + jsonInt(p.ID) + `}]},` +
		`{"owner":"Syntxio","repos":[{"repo":"Syntxio/api"},{"repo":"Syntxio/later"},{"repo":"Syntxio/riya-mandiya"}]}]`
	if string(b) != want {
		t.Errorf("repos = %s\nwant    %s", b, want)
	}
}

func jsonInt(n int64) string { b, _ := json.Marshal(n); return string(b) }

// git's view of a rejected token counts too: the token is marked.
func TestTokensGitRejectionMarksToken(t *testing.T) {
	f := newFakeGH(t)
	f.addRepo("tok", "me", "notes")
	tk, n := newTokens(t, f)
	ctx := context.Background()
	if _, err := tk.Add(ctx, "mine", "tok"); err != nil {
		t.Fatal(err)
	}
	f.revoke("tok")
	err := tk.Clone(ctx, "me/notes", filepath.Join(t.TempDir(), "c"))
	if err == nil || !strings.Contains(err.Error(), "GitHub rejects every token that reaches me") {
		t.Fatalf("clone err = %v", err)
	}
	if all, _ := tk.List(ctx); !all[0].Broken {
		t.Errorf("token not marked: %+v", all[0])
	}
	if len(n.all()) != 1 {
		t.Errorf("notifications = %+v", n.all())
	}
}
