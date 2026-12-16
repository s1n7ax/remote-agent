package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/s1n7ax/remote-agent/internal/skills"
)

// The skills repo is fetched with the token of its owner, never another; a
// repo no token reaches cannot be saved, and the save says why.
func TestSkillsRepoUsesItsOwnersToken(t *testing.T) {
	f := newFakeGH(t)
	f.addRepo("personal-tok", "me", "notes")
	f.addRepo("org-tok", "Syntxio", "skills")
	work := t.TempDir()
	git(t, work, "clone", "-q", filepath.Join(f.root, "Syntxio/skills.git"), ".")
	for _, name := range skills.Required {
		p := filepath.Join(work, "skills", name, "SKILL.md")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("---\nname: "+name+"\n---\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git(t, work, "add", "-A")
	git(t, work, "commit", "-qm", "skills")
	git(t, work, "push", "-q", "origin", "HEAD:main")
	want := git(t, work, "rev-parse", "HEAD")

	tokens, _ := newTokens(t, f)
	ctx := context.Background()
	for _, secret := range []string{"personal-tok", "org-tok"} {
		if _, err := tokens.Add(ctx, "", secret); err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	m := skills.New("", filepath.Join(root, "clone"), filepath.Join(root, "snaps"), tokens, tokens.St)
	f.mu.Lock()
	f.used = nil
	f.mu.Unlock()
	st, err := m.SetRepo(ctx, "Syntxio/skills")
	if err != nil || st.Commit != want {
		t.Fatalf("set = %+v, %v", st, err)
	}
	dir, warn, err := m.Snapshot(ctx)
	if err != nil || warn != "" || !strings.HasPrefix(filepath.Base(dir), "merged-"+want+"-") {
		t.Fatalf("snapshot = %q %q %v", dir, warn, err)
	}
	f.mu.Lock()
	used := append([]string{}, f.used...)
	f.mu.Unlock()
	if len(used) == 0 {
		t.Fatal("GitHub was not called")
	}
	for _, u := range used {
		if !strings.HasPrefix(u, "org-tok ") {
			t.Fatalf("calls %q: want every call with the owner's token", used)
		}
	}

	_, err = m.SetRepo(ctx, "nobody/skills")
	if !errors.Is(err, skills.ErrInvalid) || !strings.Contains(err.Error(), "no GitHub token reaches nobody — add one in Settings") {
		t.Fatalf("no token: %v", err)
	}
	if repo, _ := m.Repo(ctx); repo != "Syntxio/skills" {
		t.Fatalf("a refused save replaced the repo with %q", repo)
	}
}
