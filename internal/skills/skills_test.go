package skills

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func seed(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(dir, "skills", "questions", "evals", "case1"), 0o755))
	must(os.WriteFile(filepath.Join(dir, "skills", "questions", "SKILL.md"), []byte("---\nname: questions\ndescription: Ask good questions\n---\nbody\n"), 0o644))
	must(os.WriteFile(filepath.Join(dir, "skills", "questions", "evals", "case1", "prompt.md"), []byte("x"), 0o644))
	must(os.MkdirAll(filepath.Join(dir, "agents"), 0o755))
	must(os.WriteFile(filepath.Join(dir, "agents", "worker.md"), []byte("---\nname: worker\n---\n"), 0o644))
	return dir
}

// fakeRemote serves repositories from local bare repos under root, as
// owner/name.git; down makes every call fail like an unreachable GitHub.
type fakeRemote struct {
	root   string
	branch string
	down   bool
	calls  int
}

func (f *fakeRemote) DefaultBranch(_ context.Context, repo string) (string, error) {
	f.calls++
	if f.down {
		return "", errors.New("dial tcp: github.com: no route to host")
	}
	if _, err := os.Stat(filepath.Join(f.root, repo+".git")); err != nil {
		return "", errors.New("no GitHub token reaches " + strings.Split(repo, "/")[0] + " — add one in Settings")
	}
	return f.branch, nil
}

func (f *fakeRemote) Fetch(ctx context.Context, repo, dir string) error {
	if f.down {
		return errors.New("dial tcp: github.com: no route to host")
	}
	_, err := git(ctx, dir, nil, "fetch", "-q", "--prune", "--", filepath.Join(f.root, repo+".git"), "+refs/heads/*:refs/remotes/origin/*")
	return err
}

type memSettings map[string]string

func (s memSettings) Setting(_ context.Context, key string) (string, bool, error) {
	v, ok := s[key]
	return v, ok, nil
}

func (s memSettings) SetSetting(_ context.Context, key, value string) error {
	s[key] = value
	return nil
}

// skillsRepo is a work tree pushing to a bare repo the fakeRemote serves.
type skillsRepo struct {
	t    *testing.T
	work string
}

func newSkillsRepo(t *testing.T, f *fakeRemote, repo string) *skillsRepo {
	t.Helper()
	r := newEmptyRepo(t, f, repo)
	for _, name := range Required {
		r.write("skills/"+name+"/SKILL.md", "---\nname: "+name+"\ndescription: The "+name+" skill\n---\n")
	}
	r.write("agents/worker.md", "---\nname: worker\n---\n")
	r.write("skills/questions/evals/case1/prompt.md", "x")
	r.commit("seed")
	return r
}

// newEmptyRepo is a skills repo with no commit yet.
func newEmptyRepo(t *testing.T, f *fakeRemote, repo string) *skillsRepo {
	t.Helper()
	ctx := context.Background()
	bare := filepath.Join(f.root, repo+".git")
	if err := os.MkdirAll(bare, 0o755); err != nil {
		t.Fatal(err)
	}
	r := &skillsRepo{t: t, work: t.TempDir()}
	for _, c := range [][]string{{bare, "init", "-q", "--bare", "-b", f.branch}, {r.work, "init", "-q", "-b", f.branch}, {r.work, "remote", "add", "origin", bare}} {
		if _, err := git(ctx, c[0], nil, c[1:]...); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func (r *skillsRepo) write(file, content string) {
	p := filepath.Join(r.work, file)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// commit commits everything and pushes; it returns the commit.
func (r *skillsRepo) commit(msg string) string {
	ctx := context.Background()
	for _, args := range [][]string{{"add", "-A"},
		{"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", msg},
		{"push", "-q", "origin", "HEAD"}} {
		if _, err := git(ctx, r.work, nil, args...); err != nil {
			r.t.Fatal(err)
		}
	}
	sha, err := git(ctx, r.work, nil, "rev-parse", "HEAD")
	if err != nil {
		r.t.Fatal(err)
	}
	return sha
}

func newManager(t *testing.T, builtin string) (*Manager, *fakeRemote, memSettings) {
	t.Helper()
	root := t.TempDir()
	f := &fakeRemote{root: t.TempDir(), branch: "trunk"}
	st := memSettings{}
	return New(builtin, filepath.Join(root, "clone"), filepath.Join(root, "snaps"), f, st), f, st
}

// isMerged reports whether dir is the snapshot of commit laid over the
// built-in skills.
func isMerged(dir, commit string) bool {
	return strings.HasPrefix(filepath.Base(dir), "merged-"+commit+"-")
}

func read(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// With no skills repo, runs and the Skills tab use the built-in skills.
func TestBuiltinWithoutRepo(t *testing.T) {
	ctx := context.Background()
	builtin := seed(t)
	m, f, _ := newManager(t, builtin)
	dir, warn, err := m.Snapshot(ctx)
	if err != nil || dir != builtin || warn != "" || f.calls != 0 {
		t.Fatalf("snapshot = %q %q %v, %d GitHub calls", dir, warn, err, f.calls)
	}
	list, err := m.List(ctx)
	if err != nil || len(list) != 4 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if got, err := m.Read(ctx, KindSkill, "questions", "SKILL.md"); err != nil || !strings.Contains(got, "Ask good questions") {
		t.Fatalf("read = %q %v", got, err)
	}
}

// Every run start looks for a new commit; a run keeps the files it started with.
func TestRunsFollowTheDefaultBranch(t *testing.T) {
	ctx := context.Background()
	m, f, _ := newManager(t, seed(t))
	r := newSkillsRepo(t, f, "me/skills")
	first := r.commit("one more")
	st, err := m.SetRepo(ctx, "me/skills")
	if err != nil || st.Commit != first || st.Repo != "me/skills" || st.FetchedAt == nil {
		t.Fatalf("set = %+v, %v", st, err)
	}
	dir1, warn, err := m.Snapshot(ctx)
	if err != nil || warn != "" || !isMerged(dir1, first) {
		t.Fatalf("snapshot = %q %q %v", dir1, warn, err)
	}
	if got := read(t, filepath.Join(dir1, "agents", "worker.md")); got != "---\nname: worker\n---\n" {
		t.Fatalf("agents = %q", got)
	}

	r.write("skills/ship/SKILL.md", "---\nname: ship\ndescription: v2\n---\n")
	second := r.commit("ship v2")
	dir2, warn, err := m.Snapshot(ctx)
	if err != nil || warn != "" || !isMerged(dir2, second) {
		t.Fatalf("after a new commit: %q %q %v", dir2, warn, err)
	}
	if got := read(t, filepath.Join(dir2, "skills", "ship", "SKILL.md")); !strings.Contains(got, "v2") {
		t.Fatalf("new snapshot %q", got)
	}
	if got := read(t, filepath.Join(dir1, "skills", "ship", "SKILL.md")); strings.Contains(got, "v2") {
		t.Fatal("the running version changed")
	}
	if got, _ := m.Read(ctx, KindSkill, "ship", "SKILL.md"); !strings.Contains(got, "v2") {
		t.Fatalf("the Skills tab shows %q", got)
	}
	if st, _ := m.Status(ctx); st.Commit != second || st.Warning != "" {
		t.Fatalf("status %+v", st)
	}
}

// A commit missing a stage skill is used as it is: the built-in stage skill
// fills in, with no warning.
func TestCommitMissingAStageSkillUsesTheBuiltinOne(t *testing.T) {
	ctx := context.Background()
	m, f, _ := newManager(t, builtinWithStageSkills(t))
	r := newSkillsRepo(t, f, "me/skills")
	if _, err := m.SetRepo(ctx, "me/skills"); err != nil {
		t.Fatal(err)
	}
	notes := 0
	m.Notify = func(context.Context, string, string) { notes++ }
	if err := os.RemoveAll(filepath.Join(r.work, "skills", "verify")); err != nil {
		t.Fatal(err)
	}
	dropped := r.commit("drop verify")
	dir, warn, err := m.Snapshot(ctx)
	if err != nil || !isMerged(dir, dropped) || warn != "" || notes != 0 {
		t.Fatalf("snapshot = %q %q %v, %d notifications", dir, warn, err, notes)
	}
	if got := read(t, filepath.Join(dir, "skills", "verify", "SKILL.md")); !strings.Contains(got, "builtin") {
		t.Fatalf("verify = %q, want the built-in one", got)
	}
	if got := read(t, filepath.Join(dir, "skills", "ship", "SKILL.md")); !strings.Contains(got, "The ship skill") {
		t.Fatalf("ship = %q, want the repo's", got)
	}
	if st, _ := m.Status(ctx); st.Warning != "" || st.Commit != dropped {
		t.Fatalf("status %+v", st)
	}
}

// With GitHub unreachable a run starts with the last fetched version and a
// warning; the user is notified once, not per run.
func TestGitHubDownKeepsTheLastVersion(t *testing.T) {
	ctx := context.Background()
	m, f, st := newManager(t, seed(t))
	r := newSkillsRepo(t, f, "me/skills")
	good := r.commit("good")
	if _, err := m.SetRepo(ctx, "me/skills"); err != nil {
		t.Fatal(err)
	}
	var notes []string
	m.Notify = func(_ context.Context, title, body string) { notes = append(notes, title+": "+body) }
	f.down = true
	for range 2 {
		dir, warn, err := m.Snapshot(ctx)
		if err != nil || !isMerged(dir, good) {
			t.Fatalf("snapshot = %q %v", dir, err)
		}
		if !strings.Contains(warn, "Could not update from the Agent config repo me/skills") || !strings.Contains(warn, "Runs keep using commit "+good[:7]) {
			t.Fatalf("warning %q", warn)
		}
	}
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "Agent config repo could not be updated: ") {
		t.Fatalf("notifications %q", notes)
	}
	// A restart keeps the last working version.
	m2 := New(m.builtin, m.cloneDir, m.snapDir, f, st)
	if dir, _, err := m2.Snapshot(ctx); err != nil || !isMerged(dir, good) {
		t.Fatalf("after restart %q %v", dir, err)
	}
	f.down = false
	if _, warn, _ := m.Snapshot(ctx); warn != "" {
		t.Fatalf("warning stays after GitHub is back: %q", warn)
	}
}

// With no working version yet, runs use the built-in skills and are told so.
func TestNoWorkingVersionYetUsesBuiltin(t *testing.T) {
	ctx := context.Background()
	builtin := seed(t)
	m, f, st := newManager(t, builtin)
	st[SettingRepo] = "me/skills" // set, but never fetched
	f.down = true
	dir, warn, err := m.Snapshot(ctx)
	if err != nil || dir != builtin || !strings.Contains(warn, "built-in skills") {
		t.Fatalf("snapshot = %q %q %v", dir, warn, err)
	}
}

// Saving a skills repo checks it right away; a refused save changes nothing.
func TestSetRepoRefusals(t *testing.T) {
	ctx := context.Background()
	m, f, st := newManager(t, seed(t))
	r := newSkillsRepo(t, f, "me/skills")
	good := r.commit("good")
	if _, err := m.SetRepo(ctx, "https://example.com/x"); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "owner/name") {
		t.Fatalf("bad name: %v", err)
	}
	if _, err := m.SetRepo(ctx, "someone/skills"); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "no GitHub token reaches someone") {
		t.Fatalf("no token: %v", err)
	}
	if st[SettingRepo] != "" {
		t.Fatalf("a refused save was stored: %q", st[SettingRepo])
	}
	if _, err := m.SetRepo(ctx, "me/skills.git"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetRepo(ctx, "someone/skills"); err == nil {
		t.Fatal("unreachable repo accepted")
	}
	if s, _ := m.Status(ctx); s.Repo != "me/skills" || s.Commit != good {
		t.Fatalf("a refused change replaced the repo: %+v", s)
	}
	if dir, _, err := m.Snapshot(ctx); err != nil || !isMerged(dir, good) {
		t.Fatalf("after a refused change %q %v", dir, err)
	}
	// Clearing goes back to the built-in skills.
	if _, err := m.SetRepo(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if dir, _, _ := m.Snapshot(ctx); dir != m.builtin {
		t.Fatalf("after clearing %q", dir)
	}
}

// A force push to a commit without the stage skills is followed; the
// built-in ones fill in, and the commit runs use stays pinned in the clone.
func TestForcePushIsFollowed(t *testing.T) {
	ctx := context.Background()
	m, f, _ := newManager(t, builtinWithStageSkills(t))
	r := newSkillsRepo(t, f, "me/skills")
	if _, err := m.SetRepo(ctx, "me/skills"); err != nil {
		t.Fatal(err)
	}
	// Rewrite the branch with an unrelated commit that lacks ship/.
	for _, args := range [][]string{{"checkout", "-q", "--orphan", "rewrite"}, {"rm", "-rq", "--cached", "skills/ship"}} {
		if _, err := git(ctx, r.work, nil, args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.RemoveAll(filepath.Join(r.work, "skills", "ship")); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "rewrite"},
		{"push", "-q", "-f", "origin", "HEAD:trunk"}} {
		if _, err := git(ctx, r.work, nil, args...); err != nil {
			t.Fatal(err)
		}
	}
	rewrite, err := git(ctx, r.work, nil, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	dir, warn, err := m.Snapshot(ctx)
	if err != nil || !isMerged(dir, rewrite) || warn != "" {
		t.Fatalf("snapshot %q %q %v", dir, warn, err)
	}
	if got := read(t, filepath.Join(dir, "skills", "ship", "SKILL.md")); !strings.Contains(got, "builtin") {
		t.Fatalf("ship = %q, want the built-in one", got)
	}
	// With GitHub gone, a collected clone still exports the commit runs use.
	f.down = true
	if err := os.RemoveAll(filepath.Join(m.snapDir, rewrite)); err != nil {
		t.Fatal(err)
	}
	if _, err := git(ctx, m.cloneDir, nil, "gc", "-q", "--prune=now"); err != nil {
		t.Fatal(err)
	}
	if v, err := m.current(ctx); err != nil || v.repo != filepath.Join(m.snapDir, rewrite) {
		t.Fatalf("current %+v %v", v, err)
	}
}

func TestPathEscapesRejected(t *testing.T) {
	root := t.TempDir()
	for _, c := range []struct {
		kind       Kind
		name, file string
	}{{KindSkill, "../x", "SKILL.md"}, {KindSkill, "ok", ".git/config"}, {KindSkill, "ok", ""},
		{KindInstructions, "", "../skills/ship/SKILL.md"}, {KindAgents, "", ""}, {"nope", "ok", "SKILL.md"}} {
		if _, err := path(root, c.kind, c.name, c.file); !errors.Is(err, ErrInvalid) {
			t.Errorf("path(%q,%q,%q) = %v, want ErrInvalid", c.kind, c.name, c.file, err)
		}
	}
	p, err := path(root, KindSkill, "ok", "../../etc/passwd")
	if err != nil || !strings.HasPrefix(p, filepath.Join(root, "skills", "ok")+"/") {
		t.Fatalf("traversal not contained: %s %v", p, err)
	}
	p, err = path(root, KindCommands, "", "../../etc/passwd")
	if err != nil || !strings.HasPrefix(p, filepath.Join(root, "commands")+"/") {
		t.Fatalf("traversal not contained: %s %v", p, err)
	}
}

func TestParseEval(t *testing.T) {
	raw := []byte(`{"costUsd":0.5,"cases":[{"name":"a","aggregates":{"score":0.8,"scoreWithout":0.4,"delta":0.4}},{"name":"b","aggregates":{"score":1,"scoreWithout":0.6,"delta":0.4}}]}`)
	r, err := ParseEval(raw)
	if err != nil {
		t.Fatal(err)
	}
	if r.With != 0.9 || r.Without != 0.5 || r.Verdict != "keep" || len(r.Cases) != 2 {
		t.Fatalf("got %+v", r)
	}
	r, _ = ParseEval([]byte(`{"cases":[{"name":"a","aggregates":{"score":0.95,"scoreWithout":0.9}}]}`))
	if r.Verdict != "remove" {
		t.Fatalf("verdict %s", r.Verdict)
	}
}

func TestReadResultRefusesEscapesAndFIFOs(t *testing.T) {
	work, outside := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("token"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret"), filepath.Join(work, "link.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := readResult(work, "link.json"); err == nil {
		t.Fatal("followed a symlink out of the work dir")
	}
	if err := syscall.Mkfifo(filepath.Join(work, "fifo.json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readResult(work, "fifo.json"); err == nil {
		t.Fatal("read a FIFO")
	}
	if err := os.WriteFile(filepath.Join(work, "ok.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if raw, err := readResult(work, "ok.json"); err != nil || string(raw) != "{}" {
		t.Fatalf("regular file: %q %v", raw, err)
	}
}

// A snapshot a run may still use is never pruned, however many newer
// commits arrive; old unused ones go.
func TestPruneKeepsSnapshotsRunsMayUse(t *testing.T) {
	m, _, _ := newManager(t, "")
	mk := func(name string, age time.Duration) {
		dir := filepath.Join(m.snapDir, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		if err := os.Chtimes(dir, at, at); err != nil {
			t.Fatal(err)
		}
	}
	for i, name := range []string{"a", "b", "c", "d", "e", "f"} {
		mk(name, time.Duration(i)*time.Hour) // all handed out within a day
	}
	mk("stale", 9*24*time.Hour)
	m.prune("new")
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		if _, err := os.Stat(filepath.Join(m.snapDir, name)); err != nil {
			t.Fatalf("pruned %s, which a run may still use", name)
		}
	}
	if _, err := os.Stat(filepath.Join(m.snapDir, "stale")); err == nil {
		t.Fatal("kept a snapshot unused for 9 days")
	}
}

// oldLayout moves the repo's skill folders to its root, as the agent config
// repo had them before ADR 0013, and commits it.
func (r *skillsRepo) oldLayout() string {
	r.t.Helper()
	ctx := context.Background()
	if _, err := git(ctx, r.work, nil, "mv", "skills/ship", "skills/requirement", "skills/implement", "skills/verify", "skills/questions", "."); err != nil {
		r.t.Fatal(err)
	}
	return r.commit("old layout")
}

// The Skills tab lists AGENTS.md, the subagents and the commands before the
// skills under skills/, and reads each by its kind; a skill folder at the
// root of the repo is not listed.
func TestListShowsEveryPart(t *testing.T) {
	ctx := context.Background()
	m, f, _ := newManager(t, seed(t))
	r := newSkillsRepo(t, f, "me/skills")
	r.write("AGENTS.md", "Be terse.\n")
	r.write("commands/review.md", "---\ndescription: Review\n---\nReview $ARGUMENTS\n")
	r.write("stray/SKILL.md", "---\nname: stray\n---\n")
	r.commit("everything")
	if _, err := m.SetRepo(ctx, "me/skills"); err != nil {
		t.Fatal(err)
	}
	list, err := m.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range list {
		got = append(got, fmt.Sprintf("%s:%s:%s", s.Kind, s.Name, strings.Join(s.Files, ",")))
	}
	want := []string{"instructions:AGENTS.md:AGENTS.md", "agents:Subagents:worker.md", "commands:Commands:review.md",
		"skill:implement:SKILL.md", "skill:questions:SKILL.md,evals/case1/prompt.md", "skill:requirement:SKILL.md",
		"skill:ship:SKILL.md", "skill:verify:SKILL.md"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("list =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, c := range []struct {
		kind       Kind
		name, file string
		want       string
	}{{KindInstructions, "", "AGENTS.md", "Be terse."}, {KindAgents, "", "worker.md", "name: worker"},
		{KindCommands, "", "review.md", "$ARGUMENTS"}, {KindSkill, "agents", "worker.md", ""}} {
		got, err := m.Read(ctx, c.kind, c.name, c.file)
		if c.want == "" {
			if err == nil {
				t.Errorf("read %s %s/%s = %q; a skill named agents is not agents/", c.kind, c.name, c.file, got)
			}
			continue
		}
		if err != nil || !strings.Contains(got, c.want) {
			t.Errorf("read %s %s = %q %v", c.kind, c.file, got, err)
		}
	}
}

// A version without AGENTS.md, agents/ or commands/ still lists them, with
// no files.
func TestListWithoutOptionalParts(t *testing.T) {
	ctx := context.Background()
	builtin := t.TempDir()
	if err := os.MkdirAll(filepath.Join(builtin, "skills", "ship"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(builtin, "skills", "ship", "SKILL.md"), []byte("---\nname: ship\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m, _, _ := newManager(t, builtin)
	list, err := m.List(ctx)
	if err != nil || len(list) != 4 {
		t.Fatalf("list = %+v %v", list, err)
	}
	for _, s := range list[:3] {
		if s.Files == nil || len(s.Files) != 0 {
			t.Fatalf("%s has files %v", s.Name, s.Files)
		}
	}
}

// A repo in the old layout (skill folders at the root) is accepted: its root
// folders are left out, and the built-in skills fill in.
func TestOldLayoutRepoIsAccepted(t *testing.T) {
	ctx := context.Background()
	builtin := builtinWithStageSkills(t)
	m, f, st := newManager(t, builtin)
	r := newSkillsRepo(t, f, "me/old")
	old := r.oldLayout()
	s, err := m.SetRepo(ctx, "me/old")
	if err != nil || s.Commit != old || s.Warning != "" || st[SettingRepo] != "me/old" {
		t.Fatalf("set = %+v %v", s, err)
	}
	dir, warn, err := m.Snapshot(ctx)
	if err != nil || !isMerged(dir, old) || warn != "" {
		t.Fatalf("snapshot = %q %q %v", dir, warn, err)
	}
	for _, name := range Required {
		if got := read(t, filepath.Join(dir, "skills", name, "SKILL.md")); got != read(t, filepath.Join(builtin, "skills", name, "SKILL.md")) {
			t.Errorf("%s = %q, want the built-in one", name, got)
		}
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			t.Errorf("the root folder %s reached the snapshot", name)
		}
	}
}

// A stored status left by an app version that refused a commit (no commit,
// a warning) moves to the latest commit at the next run.
func TestStoredRefusedStatusMovesToTheLatestCommit(t *testing.T) {
	ctx := context.Background()
	m, f, st := newManager(t, builtinWithStageSkills(t))
	r := newSkillsRepo(t, f, "me/skills")
	old := r.oldLayout()
	now := time.Now().UTC()
	if err := m.saveState(ctx, Status{Repo: "me/skills", CheckedAt: &now, Warning: "Commit x is missing skills/ship/SKILL.md"}); err != nil {
		t.Fatal(err)
	}
	st[SettingRepo] = "me/skills"
	dir, warn, err := m.Snapshot(ctx)
	if err != nil || !isMerged(dir, old) || warn != "" {
		t.Fatalf("snapshot = %q %q %v", dir, warn, err)
	}
	if s, _ := m.Status(ctx); s.Commit != old || s.Warning != "" {
		t.Fatalf("status %+v", s)
	}
}

// A repo holding only AGENTS.md is accepted with no warning; runs get it
// with every built-in skill and subagent.
func TestInstructionsOnlyRepo(t *testing.T) {
	ctx := context.Background()
	builtin := builtinWithStageSkills(t)
	m, f, _ := newManager(t, builtin)
	r := newEmptyRepo(t, f, "me/agent-config")
	r.write("AGENTS.md", "Be terse.\n")
	commit := r.commit("instructions")
	s, err := m.SetRepo(ctx, "me/agent-config")
	if err != nil || s.Commit != commit || s.Warning != "" {
		t.Fatalf("set = %+v %v", s, err)
	}
	dir, warn, err := m.Snapshot(ctx)
	if err != nil || !isMerged(dir, commit) || warn != "" {
		t.Fatalf("snapshot = %q %q %v", dir, warn, err)
	}
	if got := read(t, filepath.Join(dir, "AGENTS.md")); got != "Be terse.\n" {
		t.Fatalf("AGENTS.md = %q", got)
	}
	for _, rel := range []string{"skills/ship/SKILL.md", "skills/verify/SKILL.md", "skills/questions/evals/case1/prompt.md", "agents/worker.md"} {
		if read(t, filepath.Join(builtin, rel)) != read(t, filepath.Join(dir, rel)) {
			t.Errorf("%s is not the built-in one", rel)
		}
	}
	if st, _ := m.Status(ctx); st.Warning != "" || st.Commit != commit {
		t.Fatalf("status %+v", st)
	}
}

// A repo skill replaces the built-in skill as a whole folder; a folder
// without SKILL.md does not count; a repo subagent replaces the built-in
// file of its name only. The Skills tab says where each comes from.
func TestRepoOverridesTheBuiltinSkills(t *testing.T) {
	ctx := context.Background()
	builtin := builtinWithStageSkills(t)
	if err := os.WriteFile(filepath.Join(builtin, "agents", "code-reviewer.md"), []byte("reviewer\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m, f, _ := newManager(t, builtin)
	r := newEmptyRepo(t, f, "me/agent-config")
	r.write("skills/questions/SKILL.md", "---\nname: questions\ndescription: Mine\n---\nmine\n")
	r.write("skills/questions/extra.md", "extra")
	r.write("skills/ship/notes.md", "no SKILL.md here")
	r.write("agents/worker.md", "my worker\n")
	r.write("commands/review.md", "review\n")
	commit := r.commit("overrides")
	if _, err := m.SetRepo(ctx, "me/agent-config"); err != nil {
		t.Fatal(err)
	}
	dir, _, err := m.Snapshot(ctx)
	if err != nil || !isMerged(dir, commit) {
		t.Fatalf("snapshot %q %v", dir, err)
	}
	files, err := listFiles(filepath.Join(dir, "skills", "questions"))
	if err != nil || strings.Join(files, ",") != "SKILL.md,extra.md" {
		t.Fatalf("questions holds %v %v; want only the repo's files", files, err)
	}
	if files, _ := listFiles(filepath.Join(dir, "skills", "ship")); strings.Join(files, ",") != "SKILL.md" {
		t.Fatalf("ship holds %v; want the built-in skill alone", files)
	}
	if got := read(t, filepath.Join(dir, "agents", "worker.md")); got != "my worker\n" {
		t.Fatalf("worker = %q", got)
	}
	if got := read(t, filepath.Join(dir, "agents", "code-reviewer.md")); got != "reviewer\n" {
		t.Fatalf("code-reviewer = %q", got)
	}

	list, err := m.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range list {
		got = append(got, fmt.Sprintf("%s:%s:%s:%v", s.Kind, s.Name, s.Origin, s.Origins))
	}
	want := []string{"instructions:AGENTS.md::map[]",
		"agents:Subagents::map[code-reviewer.md:builtin worker.md:repo]", "commands:Commands::map[review.md:repo]",
		"skill:implement:builtin:map[]", "skill:questions:repo:map[]", "skill:requirement:builtin:map[]",
		"skill:ship:builtin:map[]", "skill:verify:builtin:map[]"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("list =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if got, err := m.Read(ctx, KindSkill, "questions", "extra.md"); err != nil || got != "extra" {
		t.Fatalf("read = %q %v", got, err)
	}
	// Without a repo, everything is built-in.
	if _, err := m.SetRepo(ctx, ""); err != nil {
		t.Fatal(err)
	}
	list, _ = m.List(ctx)
	if list[1].Origins["worker.md"] != OriginBuiltin || list[3].Origin != OriginBuiltin {
		t.Fatalf("list without a repo = %+v", list)
	}
}
