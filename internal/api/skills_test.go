package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/s1n7ax/remote-agent/internal/skills"
	"github.com/s1n7ax/remote-agent/internal/store"
)

// noGitHub is a skills remote no token reaches.
type noGitHub struct{}

func (noGitHub) DefaultBranch(_ context.Context, repo string) (string, error) {
	return "", errors.New("no GitHub token reaches " + strings.Split(repo, "/")[0] + " — add one in Settings")
}
func (noGitHub) Fetch(context.Context, string, string) error { return errors.New("unreachable") }

// The Skills API reads the version runs use and refuses every write; a
// skills repo that cannot be reached is refused in Settings.
func TestSkillsAPIIsReadOnly(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	builtin := t.TempDir()
	if err := os.MkdirAll(filepath.Join(builtin, "skills", "ship"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(builtin, "skills", "ship", "SKILL.md"), []byte("---\ndescription: Ship it\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(builtin, "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(builtin, "agents", "worker.md"), []byte("worker agent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	sk := skills.New(builtin, filepath.Join(root, "clone"), filepath.Join(root, "snaps"), noGitHub{}, st)
	h := (&Server{Auth: &Auth{Token: "tok", Secret: []byte("s")}, Store: st, Skills: sk}).Handler()
	do := func(method, path, body string) (int, string) {
		t.Helper()
		r := httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
		r.Header.Set("X-Requested-With", "remote-agent")
		r.Header.Set("Authorization", "Bearer tok")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}

	if code, body := do("GET", "/api/skills", ""); code != http.StatusOK || !strings.Contains(body, `"description":"Ship it"`) {
		t.Fatalf("list = %d %s", code, body)
	}
	if code, body := do("GET", "/api/skills/ship/files/SKILL.md", ""); code != http.StatusOK || !strings.Contains(body, "Ship it") {
		t.Fatalf("read = %d %s", code, body)
	}
	if code, body := do("GET", "/api/skills/Subagents/files/worker.md?kind=agents", ""); code != http.StatusOK || !strings.Contains(body, "worker agent") {
		t.Fatalf("read agents = %d %s", code, body)
	}
	if code, body := do("GET", "/api/skills/x/files/worker.md?kind=nope", ""); code != http.StatusBadRequest {
		t.Fatalf("read with a bad kind = %d %s", code, body)
	}
	if code, body := do("GET", "/api/skills/status", ""); code != http.StatusOK || strings.TrimSpace(body) != "{}" {
		t.Fatalf("status = %d %s", code, body)
	}
	writes := [][2]string{
		{"PUT", "/api/skills/ship/files/SKILL.md"},
		{"PUT", "/api/skills/new-one/files/SKILL.md"},
		{"DELETE", "/api/skills/ship"},
		{"POST", "/api/skills/ship/restore"},
	}
	for _, w := range writes {
		if code, body := do(w[0], w[1], `{"content":"x","commit":"abc1234"}`); code != http.StatusConflict || !strings.Contains(body, "built-in skills") {
			t.Fatalf("%s %s = %d %s", w[0], w[1], code, body)
		}
	}
	if got, _ := os.ReadFile(filepath.Join(builtin, "skills", "ship", "SKILL.md")); !strings.Contains(string(got), "Ship it") {
		t.Fatalf("a write changed the built-in skill: %q", got)
	}

	code, body := do("PUT", "/api/settings", `{"skillsRepo":"nobody/skills"}`)
	if code != http.StatusBadRequest || !strings.Contains(body, "no GitHub token reaches nobody") {
		t.Fatalf("save unreachable repo = %d %s", code, body)
	}
	var s Settings
	_, body = do("GET", "/api/settings", "")
	if err := json.Unmarshal([]byte(body), &s); err != nil || s.SkillsRepo != "" {
		t.Fatalf("settings = %s %v", body, err)
	}

	// With a repo set, writes name it.
	if err := st.SetSetting(context.Background(), skills.SettingRepo, "me/skills"); err != nil {
		t.Fatal(err)
	}
	if code, body := do("DELETE", "/api/skills/ship", ""); code != http.StatusConflict || !strings.Contains(body, "skills come from the Agent config repo me/skills; change them through a PR there") {
		t.Fatalf("delete with a repo = %d %s", code, body)
	}
	if _, body := do("GET", "/api/settings", ""); !strings.Contains(body, `"skillsRepo":"me/skills"`) {
		t.Fatalf("settings = %s", body)
	}
}

// unreachableImports is an import remote that reaches nothing.
type unreachableImports struct{}

func (unreachableImports) Refs(context.Context, string) (map[string]string, string, error) {
	return nil, "", errors.New("repository not found")
}
func (unreachableImports) FetchCommit(context.Context, string, string, string) error {
	return errors.New("repository not found")
}

// The imports API lists, refuses a URL that cannot be imported with its
// reason, and refuses unknown imports.
func TestSkillImportsAPI(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	root := t.TempDir()
	sk := skills.New(t.TempDir(), filepath.Join(root, "clone"), filepath.Join(root, "snaps"), noGitHub{}, st)
	sk.ImportRemote, sk.ImportDir = unreachableImports{}, filepath.Join(root, "imports")
	h := (&Server{Auth: &Auth{Token: "tok", Secret: []byte("s")}, Store: st, Skills: sk}).Handler()
	do := func(method, path, body string) (int, string) {
		t.Helper()
		r := httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
		r.Header.Set("X-Requested-With", "remote-agent")
		r.Header.Set("Authorization", "Bearer tok")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	if code, body := do("GET", "/api/skills/imports", ""); code != http.StatusOK || strings.TrimSpace(body) != "[]" {
		t.Fatalf("list = %d %s", code, body)
	}
	if code, body := do("POST", "/api/skills/imports", `{"url":"https://github.com/nobody/missing"}`); code != http.StatusBadRequest || !strings.Contains(body, "repository not found") {
		t.Fatalf("add unreachable = %d %s", code, body)
	}
	if code, body := do("POST", "/api/skills/imports", `{"url":"file:///etc"}`); code != http.StatusBadRequest || !strings.Contains(body, "not an https git URL") {
		t.Fatalf("add file URL = %d %s", code, body)
	}
	if code, body := do("POST", "/api/skills/imports/check", ""); code != http.StatusOK || strings.TrimSpace(body) != "[]" {
		t.Fatalf("check = %d %s", code, body)
	}
	if code, body := do("POST", "/api/skills/imports/nope/update", ""); code != http.StatusBadRequest {
		t.Fatalf("update unknown = %d %s", code, body)
	}
	if code, body := do("DELETE", "/api/skills/imports/nope", ""); code != http.StatusBadRequest {
		t.Fatalf("remove unknown = %d %s", code, body)
	}
	if code, body := do("GET", "/api/skills/x/files/SKILL.md?kind=imported&import=nope", ""); code != http.StatusBadRequest {
		t.Fatalf("read unknown = %d %s", code, body)
	}
}
