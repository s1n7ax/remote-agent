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
	for _, name := range Required {
		r.write("skills/"+name+"/SKILL.md", "---\nname: "+name+"\ndescription: The "+name+" skill\n---\n")
	}
	r.write("agents/worker.md", "---\nname: worker\n---\n")
	r.write("skills/questions/evals/case1/prompt.md", "x")
	r.commit("seed")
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
	if err != nil || warn != "" || filepath.Base(dir1) != first {
		t.Fatalf("snapshot = %q %q %v", dir1, warn, err)
	}
	if got := read(t, filepath.Join(dir1, "agents", "worker.md")); got != "---\nname: worker\n---\n" {
		t.Fatalf("agents = %q", got)
	}

	r.write("skills/ship/SKILL.md", "---\nname: ship\ndescription: v2\n---\n")
	second := r.commit("ship v2")
	dir2, warn, err := m.Snapshot(ctx)
	if err != nil || warn != "" || filepath.Base(dir2) != second {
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

// A commit missing a stage skill is not used: runs keep the last working one,
// and the warning names the skill and the commit.
func TestCommitMissingAStageSkillIsNotUsed(t *testing.T) {
	ctx := context.Background()
	m, f, _ := newManager(t, seed(t))
	r := newSkillsRepo(t, f, "me/skills")
	good := r.commit("good")
	if _, err := m.SetRepo(ctx, "me/skills"); err != nil {
		t.Fatal(err)
	}
	notes := 0
	m.Notify = func(context.Context, string, string) { notes++ }
	if err := os.RemoveAll(filepath.Join(r.work, "skills", "verify")); err != nil {
		t.Fatal(err)
	}
	bad := r.commit("drop verify")
	dir, warn, err := m.Snapshot(ctx)
	if err != nil || filepath.Base(dir) != good {
		t.Fatalf("snapshot = %q %v", dir, err)
	}
	if !strings.Contains(warn, "Commit "+bad[:7]+" of the Agent config repo me/skills is missing skills/verify/SKILL.md") || !strings.Contains(warn, good[:7]) {
		t.Fatalf("warning %q", warn)
	}
	if _, w, _ := m.Snapshot(ctx); w != warn || notes != 1 {
		t.Fatalf("second run: warning %q, %d notifications", w, notes)
	}
	if st, _ := m.Status(ctx); st.Warning != warn || st.Commit != good {
		t.Fatalf("status %+v", st)
	}
	r.write("skills/verify/SKILL.md", "---\nname: verify\n---\n")
	fixed := r.commit("bring verify back")
	if dir, warn, _ := m.Snapshot(ctx); filepath.Base(dir) != fixed || warn != "" {
		t.Fatalf("after the fix: %q %q", dir, warn)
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
		if err != nil || filepath.Base(dir) != good {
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
	if dir, _, err := m2.Snapshot(ctx); err != nil || filepath.Base(dir) != good {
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
	other := newSkillsRepo(t, f, "me/broken")
	if err := os.RemoveAll(filepath.Join(other.work, "skills", "ship")); err != nil {
		t.Fatal(err)
	}
	other.commit("no ship")
	if _, err := m.SetRepo(ctx, "me/broken"); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "missing skills/ship/SKILL.md") {
		t.Fatalf("invalid repo: %v", err)
	}
	if st[SettingRepo] != "" {
		t.Fatalf("a refused save was stored: %q", st[SettingRepo])
	}
	if _, err := m.SetRepo(ctx, "me/skills.git"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetRepo(ctx, "me/broken"); err == nil {
		t.Fatal("broken repo accepted")
	}
	if s, _ := m.Status(ctx); s.Repo != "me/skills" || s.Commit != good {
		t.Fatalf("a refused change replaced the repo: %+v", s)
	}
	if dir, _, err := m.Snapshot(ctx); err != nil || filepath.Base(dir) != good {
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

// A force push that drops the working commit from GitHub does not take it
// from runs: the clone pins it.
func TestWorkingCommitSurvivesAForcePush(t *testing.T) {
	ctx := context.Background()
	m, f, _ := newManager(t, seed(t))
	r := newSkillsRepo(t, f, "me/skills")
	good := r.commit("good")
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
	// The first run after the rewrite fetches it; then git collects what
	// nothing references, and the next run must still get the working commit.
	if _, _, err := m.Snapshot(ctx); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(m.snapDir, good)); err != nil {
		t.Fatal(err)
	}
	if _, err := git(ctx, m.cloneDir, nil, "gc", "-q", "--prune=now"); err != nil {
		t.Fatal(err)
	}
	if dir, _, err := m.Snapshot(ctx); err != nil || filepath.Base(dir) != good {
		t.Fatalf("snapshot %q %v", dir, err)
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

// A repo whose latest commit has the skill folders at the root is refused,
// naming the skills/<name>/SKILL.md paths it lacks.
func TestSetRepoRefusesTheOldLayout(t *testing.T) {
	ctx := context.Background()
	m, f, st := newManager(t, seed(t))
	r := newSkillsRepo(t, f, "me/old")
	r.oldLayout()
	_, err := m.SetRepo(ctx, "me/old")
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "skills/ship/SKILL.md, skills/requirement/SKILL.md, skills/implement/SKILL.md, skills/verify/SKILL.md, skills/questions/SKILL.md") ||
		!strings.Contains(err.Error(), "under skills/") {
		t.Fatalf("old layout: %v", err)
	}
	if st[SettingRepo] != "" {
		t.Fatalf("a refused save was stored: %q", st[SettingRepo])
	}
}

// When the latest commit drops to the old layout, runs use the built-in
// skills with a warning, until the repo is moved back.
func TestLatestCommitInTheOldLayoutUsesBuiltin(t *testing.T) {
	ctx := context.Background()
	builtin := seed(t)
	m, f, _ := newManager(t, builtin)
	r := newSkillsRepo(t, f, "me/skills")
	if _, err := m.SetRepo(ctx, "me/skills"); err != nil {
		t.Fatal(err)
	}
	r.oldLayout()
	dir, warn, err := m.Snapshot(ctx)
	if err != nil || dir != builtin || !strings.Contains(warn, "under skills/") || !strings.Contains(warn, "built-in skills") {
		t.Fatalf("snapshot = %q %q %v", dir, warn, err)
	}
	if st, _ := m.Status(ctx); st.Commit != "" || st.Warning != warn {
		t.Fatalf("status %+v", st)
	}
	if _, err := git(ctx, r.work, nil, "mv", "ship", "requirement", "implement", "verify", "questions", "skills/"); err != nil {
		t.Fatal(err)
	}
	moved := r.commit("move back")
	if dir, warn, _ := m.Snapshot(ctx); filepath.Base(dir) != moved || warn != "" {
		t.Fatalf("after moving back: %q %q", dir, warn)
	}
}

// A working commit stored before the update, in the old layout, is dropped:
// the Skills tab and runs say so, and runs use the built-in skills.
func TestStoredOldLayoutCommitIsDropped(t *testing.T) {
	ctx := context.Background()
	builtin := seed(t)
	m, f, st := newManager(t, builtin)
	r := newSkillsRepo(t, f, "me/skills")
	old := r.oldLayout()
	// The state an app version before ADR 0013 left behind.
	if _, err := m.fetch(ctx, "me/skills", m.cloneDir); err != nil {
		t.Fatal(err)
	}
	if _, err := git(ctx, m.cloneDir, nil, "update-ref", goodRef, old); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := m.saveState(ctx, Status{Repo: "me/skills", Commit: old, FetchedAt: &now, CheckedAt: &now}); err != nil {
		t.Fatal(err)
	}
	st[SettingRepo] = "me/skills"

	s, err := m.Status(ctx)
	if err != nil || s.Commit != "" || !strings.Contains(s.Warning, "under skills/") || !strings.Contains(s.Warning, "built-in skills") {
		t.Fatalf("status %+v %v", s, err)
	}
	if list, _ := m.List(ctx); len(list) != 4 || list[3].Name != "questions" {
		t.Fatalf("the Skills tab lists %+v, not the built-in skills", list)
	}
	notes := 0
	m.Notify = func(context.Context, string, string) { notes++ }
	dir, warn, err := m.Snapshot(ctx)
	if err != nil || dir != builtin || !strings.Contains(warn, "under skills/") || notes != 1 {
		t.Fatalf("snapshot = %q %q %v, %d notifications", dir, warn, err, notes)
	}
}
