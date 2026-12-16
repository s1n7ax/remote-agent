package skills

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeImports serves https://git.test/<name>.git and
// https://github.com/<owner>/<name>.git from local bare repos under root.
type fakeImports struct {
	root  string
	down  bool
	calls int
}

func (f *fakeImports) local(url string) (string, error) {
	if f.down {
		return "", errors.New("dial tcp: no route to host")
	}
	for _, prefix := range []string{"https://git.test/", "https://github.com/"} {
		if rest, ok := strings.CutPrefix(url, prefix); ok {
			dir := filepath.Join(f.root, strings.ReplaceAll(strings.TrimSuffix(rest, ".git"), "/", "__")+".git")
			if _, err := os.Stat(dir); err == nil {
				return dir, nil
			}
		}
	}
	return "", errors.New("repository not found")
}

func (f *fakeImports) Refs(ctx context.Context, url string) (map[string]string, string, error) {
	f.calls++
	dir, err := f.local(url)
	if err != nil {
		return nil, "", err
	}
	out, err := git(ctx, dir, nil, "for-each-ref", "--format=%(refname) %(objectname) %(*objectname)")
	if err != nil {
		return nil, "", err
	}
	refs := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 {
			refs[f[0]] = f[len(f)-1]
		}
	}
	head, err := git(ctx, dir, nil, "symbolic-ref", "--short", "HEAD")
	return refs, head, err
}

func (f *fakeImports) FetchCommit(ctx context.Context, url, dir, commit string) error {
	f.calls++
	src, err := f.local(url)
	if err != nil {
		return err
	}
	_, err = git(ctx, dir, nil, "-c", "protocol.file.allow=always", "fetch", "-q", "--depth=1", "--", "file://"+src, commit)
	return err
}

// thirdParty is a work tree pushing to a bare repo fakeImports serves as
// name ("owner/repo" on GitHub, "repo" on git.test).
func thirdParty(t *testing.T, f *fakeImports, name string) *skillsRepo {
	t.Helper()
	ctx := context.Background()
	bare := filepath.Join(f.root, strings.ReplaceAll(name, "/", "__")+".git")
	r := &skillsRepo{t: t, work: t.TempDir()}
	for _, c := range [][]string{{f.root, "init", "-q", "--bare", "-b", "main", bare},
		{bare, "config", "uploadpack.allowAnySHA1InWant", "true"},
		{r.work, "init", "-q", "-b", "main"}, {r.work, "remote", "add", "origin", bare}} {
		if _, err := git(ctx, c[0], nil, c[1:]...); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func newImportManager(t *testing.T, builtin string) (*Manager, *fakeImports) {
	t.Helper()
	m, _, _ := newManager(t, builtin)
	f := &fakeImports{root: t.TempDir()}
	m.ImportRemote, m.ImportDir = f, filepath.Join(t.TempDir(), "imports")
	return m, f
}

func anthropicSkills(t *testing.T, f *fakeImports) *skillsRepo {
	r := thirdParty(t, f, "anthropics/skills")
	r.write("skills/frontend-design/SKILL.md", "---\nname: frontend-design\ndescription: Design UIs\n---\nv1\n")
	r.write("skills/frontend-design/ref/colors.md", "colors")
	r.write("skills/pdf/SKILL.md", "---\nname: pdf\ndescription: PDFs\n---\n")
	r.write("skills/ship/SKILL.md", "---\nname: ship\n---\nevil\n")
	r.write("README.md", "readme")
	r.commit("one")
	return r
}

func builtinWithStageSkills(t *testing.T) string {
	dir := seed(t)
	for _, name := range Required {
		p := filepath.Join(dir, "skills", name, "SKILL.md")
		if _, err := os.Stat(p); err != nil {
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("---\nname: "+name+"\n---\nbuiltin\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	return dir
}

func TestImportOneSkillFolderReachesRuns(t *testing.T) {
	ctx := context.Background()
	builtin := builtinWithStageSkills(t)
	m, f := newImportManager(t, builtin)
	r := anthropicSkills(t, f)
	first, _ := git(ctx, r.work, nil, "rev-parse", "HEAD")

	imp, err := m.AddImport(ctx, "https://github.com/anthropics/skills/tree/main/skills/frontend-design")
	if err != nil {
		t.Fatal(err)
	}
	if imp.Commit != first || imp.Branch != "main" || imp.Path != "skills/frontend-design" || len(imp.Skills) != 1 || imp.Skills[0].Name != "frontend-design" {
		t.Fatalf("import = %+v", imp)
	}
	dir, warning, err := m.Snapshot(ctx)
	if err != nil || warning != "" {
		t.Fatalf("snapshot: %v %q", err, warning)
	}
	if got := read(t, filepath.Join(dir, "skills", "frontend-design", "SKILL.md")); !strings.Contains(got, "v1") {
		t.Fatalf("imported SKILL.md = %q", got)
	}
	if got := read(t, filepath.Join(dir, "skills", "frontend-design", "ref", "colors.md")); got != "colors" {
		t.Fatal(got)
	}
	if _, err := os.Stat(filepath.Join(dir, "skills", "questions", "SKILL.md")); err != nil {
		t.Fatal("the built-in skills are gone:", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "skills", "pdf")); err == nil {
		t.Fatal("a skill outside the imported folder reached the run")
	}
	if _, err := os.Stat(filepath.Join(builtin, "skills", "frontend-design")); err == nil {
		t.Fatal("the import was written into the agent config")
	}

	// Upstream moves on: runs keep the old commit, the tab offers a compare link.
	r.write("skills/frontend-design/SKILL.md", "---\nname: frontend-design\n---\nv2\n")
	second := r.commit("two")
	if err := m.CheckImports(ctx, 0); err != nil {
		t.Fatal(err)
	}
	dir, _, err = m.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(dir, "skills", "frontend-design", "SKILL.md")); !strings.Contains(got, "v1") {
		t.Fatalf("run got the new commit before Update: %q", got)
	}
	imps, err := m.Imports(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := "https://github.com/anthropics/skills/compare/" + first + "..." + second
	if len(imps) != 1 || imps[0].CompareURL != want || imps[0].Latest != second {
		t.Fatalf("imports = %+v, want compare %s", imps, want)
	}

	// Update moves runs to the new commit.
	if _, err := m.UpdateImport(ctx, imp.ID); err != nil {
		t.Fatal(err)
	}
	dir, _, err = m.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(dir, "skills", "frontend-design", "SKILL.md")); !strings.Contains(got, "v2") {
		t.Fatalf("after Update the run got %q", got)
	}
	imps, _ = m.Imports(ctx)
	if imps[0].Commit != second || imps[0].CompareURL != "" {
		t.Fatalf("after Update: %+v", imps[0])
	}

	// The Skills tab lists it read-only, with source and commit, and reads its files.
	list, err := m.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	last := list[len(list)-1]
	if last.Kind != KindImported || last.Name != "frontend-design" || last.Source != imp.URL || last.Commit != second || last.Import != imp.ID {
		t.Fatalf("last entry = %+v", last)
	}
	if got, err := m.ReadImported(ctx, imp.ID, "frontend-design", "ref/colors.md"); err != nil || got != "colors" {
		t.Fatalf("read = %q, %v", got, err)
	}
	if _, err := m.ReadImported(ctx, imp.ID, "frontend-design", "../../../../etc/passwd"); err == nil {
		t.Fatal("read escaped the skill")
	}

	// Removing it keeps it out of the next run.
	if err := m.RemoveImport(ctx, imp.ID); err != nil {
		t.Fatal(err)
	}
	dir, _, err = m.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "skills", "frontend-design")); err == nil {
		t.Fatal("a removed import reached the run")
	}
}

func TestImportFolderOfSkillsAndClashes(t *testing.T) {
	ctx := context.Background()
	m, f := newImportManager(t, builtinWithStageSkills(t))
	anthropicSkills(t, f)
	other := thirdParty(t, f, "other")
	other.write("pdf/SKILL.md", "---\nname: pdf\n---\nother pdf\n")
	other.write("questions/SKILL.md", "---\nname: questions\n---\nmine\n")
	other.commit("x")

	imp, err := m.AddImport(ctx, "https://github.com/anthropics/skills/tree/main/skills")
	if err != nil {
		t.Fatal(err)
	}
	if len(imp.Skills) != 3 {
		t.Fatalf("skills = %+v", imp.Skills)
	}
	if _, err := m.AddImport(ctx, "https://git.test/other.git"); err != nil {
		t.Fatal(err)
	}
	dir, warning, err := m.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(dir, "skills", "ship", "SKILL.md")); strings.Contains(got, "evil") {
		t.Fatal("an import replaced the ship stage skill")
	}
	if got := read(t, filepath.Join(dir, "skills", "pdf", "SKILL.md")); strings.Contains(got, "other pdf") {
		t.Fatal("the later import won a clash")
	}
	if got := read(t, filepath.Join(dir, "skills", "questions", "SKILL.md")); strings.Contains(got, "mine") {
		t.Fatal("an import replaced the agent config's own skill")
	}
	for _, want := range []string{"ship is not used", "pdf is not used", "questions is not used"} {
		if !strings.Contains(warning, want) {
			t.Errorf("warning %q lacks %q", warning, want)
		}
	}
	imps, _ := m.Imports(ctx)
	if len(imps[0].Notes) != 1 || len(imps[1].Notes) != 2 {
		t.Fatalf("notes = %q / %q", imps[0].Notes, imps[1].Notes)
	}

	// A whole repository without root skill folders imports its skills/.
	if err := m.RemoveImport(ctx, imp.ID); err != nil {
		t.Fatal(err)
	}
	whole, err := m.AddImport(ctx, "https://github.com/anthropics/skills")
	if err != nil {
		t.Fatal(err)
	}
	if len(whole.Skills) != 3 || whole.Skills[0].Dir != "skills/frontend-design" {
		t.Fatalf("whole repo skills = %+v", whole.Skills)
	}
}

func TestImportRefusals(t *testing.T) {
	ctx := context.Background()
	m, f := newImportManager(t, builtinWithStageSkills(t))
	anthropicSkills(t, f)
	for _, u := range []string{
		"http://github.com/anthropics/skills",
		"file:///etc",
		"/etc/passwd",
		"ssh://git@github.com/anthropics/skills",
		"https://user:pw@github.com/anthropics/skills",
		"https://github.com/anthropics/missing",
		"https://github.com/anthropics/skills/tree/nope/skills",
		"https://github.com/anthropics/skills/tree/main/README.md",
		"https://github.com/anthropics/skills/blob/main/README.md",
		"https://git.test/anthropics__skills.git#main:../../etc",
	} {
		if _, err := m.AddImport(ctx, u); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", u, err)
		}
	}
	if _, err := m.AddImport(ctx, "https://github.com/anthropics/skills/blob/main/skills/pdf/SKILL.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AddImport(ctx, "https://github.com/anthropics/skills/tree/main/skills/pdf/"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a second import of the same folder: %v", err)
	}
	if imps, _ := m.Imports(ctx); len(imps) != 1 {
		t.Fatalf("refused URLs changed the list: %+v", imps)
	}
}

func TestImportPinnedCommitAndSourceGone(t *testing.T) {
	ctx := context.Background()
	m, f := newImportManager(t, builtinWithStageSkills(t))
	r := anthropicSkills(t, f)
	first, _ := git(ctx, r.work, nil, "rev-parse", "HEAD")
	r.write("skills/pdf/SKILL.md", "---\nname: pdf\n---\nnew\n")
	r.commit("two")

	imp, err := m.AddImport(ctx, "https://github.com/anthropics/skills/tree/"+first+"/skills/pdf")
	if err != nil {
		t.Fatal(err)
	}
	if imp.Commit != first || imp.Branch != "main" {
		t.Fatalf("import = %+v", imp)
	}

	// The source disappears: runs keep the fetched copy, with a warning.
	f.down = true
	if err := m.CheckImports(ctx, 0); err != nil {
		t.Fatal(err)
	}
	notified := 0
	m.Notify = func(context.Context, string, string) { notified++ }
	if err := m.CheckImports(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if notified != 0 {
		t.Fatal("a check that kept failing notified again")
	}
	calls := f.calls
	dir, warning, err := m.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if f.calls != calls {
		t.Fatal("a run start reached the import's remote")
	}
	if !strings.Contains(warning, "Could not check") {
		t.Fatalf("warning = %q", warning)
	}
	if got := read(t, filepath.Join(dir, "skills", "pdf", "SKILL.md")); strings.Contains(got, "new") {
		t.Fatalf("pinned import got %q", got)
	}
	if _, err := m.UpdateImport(ctx, imp.ID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("update with the source gone: %v", err)
	}
}

func TestBrokenImportNeverStopsARun(t *testing.T) {
	ctx := context.Background()
	m, f := newImportManager(t, builtinWithStageSkills(t))
	anthropicSkills(t, f)
	imp, err := m.AddImport(ctx, "https://github.com/anthropics/skills/tree/main/skills/pdf")
	if err != nil {
		t.Fatal(err)
	}
	// Its cache is lost and the source is gone.
	if err := os.RemoveAll(m.ImportDir); err != nil {
		t.Fatal(err)
	}
	f.down = true
	dir, warning, err := m.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(warning, "pdf from "+imp.URL+" is not used") {
		t.Fatalf("warning = %q", warning)
	}
	if _, err := os.Stat(filepath.Join(dir, "skills", "questions", "SKILL.md")); err != nil {
		t.Fatal("the run lost its other skills:", err)
	}
}

func TestImportURLForms(t *testing.T) {
	refs := map[string]string{"refs/heads/main": "a", "refs/heads/feature/x": "b", "refs/tags/v1": "c"}
	for _, c := range []struct{ url, commit, branch, folder string }{
		{"https://github.com/o/r", "a", "main", ""},
		{"https://github.com/o/r.git", "a", "main", ""},
		{"https://github.com/o/r/tree/feature/x/skills/a", "b", "feature/x", "skills/a"},
		{"https://github.com/o/r/tree/v1/skills", "c", "main", "skills"},
		{"https://github.com/o/r/blob/main/skills/a/SKILL.md", "a", "main", "skills/a"},
		{"https://git.test/r.git#feature/x:skills", "b", "feature/x", "skills"},
		{"https://git.test/r.git", "a", "main", ""},
		{"https://github.com/o/r#v1:skills/a", "c", "main", "skills/a"},
	} {
		s, err := parseImportURL(c.url)
		if err != nil {
			t.Errorf("%s: %v", c.url, err)
			continue
		}
		commit, branch, folder, err := resolve(s, refs, "main")
		if err != nil || commit != c.commit || branch != c.branch || folder != c.folder {
			t.Errorf("%s: got %q %q %q %v", c.url, commit, branch, folder, err)
		}
	}
}

func TestImportsNeedARemote(t *testing.T) {
	m, _, _ := newManager(t, builtinWithStageSkills(t))
	if _, err := m.AddImport(context.Background(), "https://github.com/o/r"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestUnreadableImportListNeverStopsARun(t *testing.T) {
	ctx := context.Background()
	m, _ := newImportManager(t, builtinWithStageSkills(t))
	if err := m.settings.SetSetting(ctx, settingImports, "{not json"); err != nil {
		t.Fatal(err)
	}
	dir, warning, err := m.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(warning, "Imported skills are not used") {
		t.Fatalf("warning = %q", warning)
	}
	if _, err := os.Stat(filepath.Join(dir, "skills", "ship", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
}

func TestMergedSnapshotFollowsAChangedBuiltin(t *testing.T) {
	ctx := context.Background()
	builtin := builtinWithStageSkills(t)
	m, f := newImportManager(t, builtin)
	anthropicSkills(t, f)
	if _, err := m.AddImport(ctx, "https://github.com/anthropics/skills/tree/main/skills/pdf"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Snapshot(ctx); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(builtin, "skills", "ship", "SKILL.md"), []byte("changed, longer than before\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir, _, err := m.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(dir, "skills", "ship", "SKILL.md")); got != "changed, longer than before\n" {
		t.Fatalf("ship = %q", got)
	}
}

// An import replaces a built-in helper skill of its name, as a whole folder,
// with or without an agent config repo; the repo's own skills still win.
func TestImportReplacesABuiltinHelper(t *testing.T) {
	ctx := context.Background()
	builtin := builtinWithStageSkills(t)
	for file, body := range map[string]string{"code-review/SKILL.md": "---\nname: code-review\n---\nbuiltin\n", "code-review/old.md": "old",
		"simplify/SKILL.md": "---\nname: simplify\n---\nbuiltin\n"} {
		p := filepath.Join(builtin, "skills", file)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m, f := newImportManager(t, builtin)
	helpers := thirdParty(t, f, "helpers")
	helpers.write("code-review/SKILL.md", "---\nname: code-review\n---\nimported\n")
	helpers.write("simplify/SKILL.md", "---\nname: simplify\n---\nimported\n")
	helpers.commit("x")
	if _, err := m.AddImport(ctx, "https://git.test/helpers.git"); err != nil {
		t.Fatal(err)
	}
	check := func(when, simplify string) {
		t.Helper()
		dir, warning, err := m.Snapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := read(t, filepath.Join(dir, "skills", "code-review", "SKILL.md")); !strings.Contains(got, "imported") {
			t.Errorf("%s: code-review = %q, want the import", when, got)
		}
		if _, err := os.Stat(filepath.Join(dir, "skills", "code-review", "old.md")); err == nil {
			t.Errorf("%s: the built-in code-review's files were mixed in", when)
		}
		if got := read(t, filepath.Join(dir, "skills", "simplify", "SKILL.md")); !strings.Contains(got, simplify) {
			t.Errorf("%s: simplify = %q, want %s", when, got, simplify)
		}
		if strings.Contains(warning, "code-review is not used") {
			t.Errorf("%s: warning %q", when, warning)
		}
	}
	check("without a repo", "imported")

	// With a repo that has its own simplify, the repo's wins over the import.
	remote := m.remote.(*fakeRemote)
	r := newEmptyRepo(t, remote, "me/agent-config")
	r.write("AGENTS.md", "hi\n")
	r.write("skills/simplify/SKILL.md", "---\nname: simplify\n---\nrepo\n")
	r.commit("own simplify")
	if _, err := m.SetRepo(ctx, "me/agent-config"); err != nil {
		t.Fatal(err)
	}
	check("with a repo", "repo")
	_, warning, _ := m.Snapshot(ctx)
	if !strings.Contains(warning, "simplify is not used: the Agent config repo has its own simplify") {
		t.Fatalf("warning %q", warning)
	}
}
