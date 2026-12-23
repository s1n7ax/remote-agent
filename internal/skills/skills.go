// Package skills provides the agent config runs use: the built-in agent
// config shipped with the app, with the latest commit of the agent config
// repo on GitHub laid over it when one is set (ADR 0012, 0013, 0016). Both
// have the usual agent config layout: AGENTS.md, skills/<name>/, agents/ and
// commands/. It lists and reads them for the Skills tab, read-only, and
// benchmarks the skills with ablation evals.
package skills

import (
	"archive/tar"
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// ErrInvalid is returned for a bad skill name or path, or an agent config
// repo that cannot be used.
var ErrInvalid = errors.New("invalid skill request")

// Required are the stage skills the /ship flow needs, each at
// skills/<name>/SKILL.md. They come from the agent config repo or the
// built-in skills, never from an import (ADR 0014, 0016).
var Required = []string{"ship", "requirement", "implement", "verify", "questions"}

// SettingRepo is the settings key of the agent config repo ("owner/name").
const SettingRepo = "skills_repo"

// settingState keeps the agent config repo's Status across restarts.
const settingState = "skills_repo_state"

// goodRef pins the last working commit in the clone, so a force push on
// GitHub cannot let git collect it while runs still use it. Like the refs that
// pin imports, it keeps the app's old name, which clones on disk already have
// (ADR 0020).
const goodRef = "refs/remote-agent/good"

// fetchTimeout bounds one fetch, so a hung GitHub holds a run start for
// half a minute at most.
const fetchTimeout = 30 * time.Second

var (
	validName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
	validRepo = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?/[A-Za-z0-9._-]+$`)
)

// The parts of the agent config layout, as they sit in a snapshot.
const (
	SkillsDir    = "skills"    // one directory per skill, with its SKILL.md
	AgentsDir    = "agents"    // subagent definitions
	CommandsDir  = "commands"  // slash commands
	Instructions = "AGENTS.md" // personal instructions
)

// Kind is what an entry of the Skills tab is.
type Kind string

// The kinds of Skills tab entries.
const (
	KindSkill        Kind = "skill"        // skills/<name>/
	KindInstructions Kind = "instructions" // AGENTS.md
	KindAgents       Kind = "agents"       // agents/
	KindCommands     Kind = "commands"     // commands/
)

// Skill is one entry of the Skills tab: a skill directory, AGENTS.md, the
// agents/ directory or the commands/ directory. Files is empty when the
// version has no such part.
type Skill struct {
	Kind        Kind     `json:"kind"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Files       []string `json:"files"`
	HasEvals    bool     `json:"hasEvals"`
	// Import, Source and Commit are set on an imported skill: the import's
	// ID, the URL it was added by, and the commit runs get.
	Import string `json:"import,omitempty"`
	Source string `json:"source,omitempty"`
	Commit string `json:"commit,omitempty"`
	// Origin says where a skill or AGENTS.md comes from; Origins says it per
	// file of agents/ and commands/. Neither is set on an imported skill.
	Origin  Origin            `json:"origin,omitempty"`
	Origins map[string]Origin `json:"origins,omitempty"`
}

// Origin is where a part of the version runs use comes from.
type Origin string

// The origins of a part of the version runs use.
const (
	OriginRepo    Origin = "repo"    // the agent config repo
	OriginBuiltin Origin = "builtin" // the built-in agent config
)

// Remote reaches the agent config repo on GitHub with the token of its owner;
// the token never leaves it (ADR 0002, 0009).
type Remote interface {
	// DefaultBranch returns the name of repo's default branch.
	DefaultBranch(ctx context.Context, repo string) (string, error)
	// Fetch fetches every branch of repo into refs/remotes/origin/* of the
	// clone in dir.
	Fetch(ctx context.Context, repo, dir string) error
}

// Settings stores the agent config repo and its status.
type Settings interface {
	Setting(ctx context.Context, key string) (string, bool, error)
	SetSetting(ctx context.Context, key, value string) error
}

// Status is the version runs use and how it was found.
type Status struct {
	// Repo is the agent config repo; empty means runs use the built-in skills.
	Repo string `json:"repo,omitempty"`
	// Commit is the working commit runs use; empty means the built-in
	// skills (no working commit was fetched yet).
	Commit string `json:"commit,omitempty"`
	// FetchedAt is when Commit was last fetched as the latest commit.
	FetchedAt *time.Time `json:"fetchedAt,omitempty"`
	// CheckedAt is when the app last looked for new commits.
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
	// Warning says why runs do not use the latest commit; empty when they do.
	Warning string `json:"warning,omitempty"`
}

// Manager provides the agent config runs use.
type Manager struct {
	builtin  string // the built-in agent config shipped with the app
	cloneDir string // the app's own clone of the agent config repo, never bound into a sandbox
	snapDir  string // read-only exports, one per commit

	remote   Remote   // fetches the agent config repo
	settings Settings // keeps the agent config repo and its status
	// Notify, when set, tells the user once when updates start failing.
	Notify func(ctx context.Context, title, body string)
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// ImportRemote fetches imported skills into the cache in ImportDir;
	// without both, there are no imports (ADR 0014).
	ImportRemote ImportRemote
	ImportDir    string

	fetchMu  sync.Mutex // one fetch, and one change of the repo, at a time
	mu       sync.Mutex // snapshot directories
	importMu sync.Mutex // one change of the list of imports at a time
	exportMu sync.Mutex // exports of imports
}

// New returns a manager using the built-in agent config in builtin, cloning
// the agent config repo into cloneDir and exporting snapshots under snapDir.
func New(builtin, cloneDir, snapDir string, remote Remote, settings Settings) *Manager {
	return &Manager{builtin: builtin, cloneDir: cloneDir, snapDir: snapDir, remote: remote, settings: settings}
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now().UTC()
	}
	return time.Now().UTC()
}

func git(ctx context.Context, dir string, stdin io.Reader, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Stdin = stdin
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

// Repo returns the agent config repo, or "" when runs use the built-in
// skills.
func (m *Manager) Repo(ctx context.Context) (string, error) {
	repo, _, err := m.settings.Setting(ctx, SettingRepo)
	return repo, err
}

// Status returns the version runs use, without looking for new commits.
func (m *Manager) Status(ctx context.Context) (Status, error) {
	repo, err := m.Repo(ctx)
	if err != nil || repo == "" {
		return Status{}, err
	}
	st, err := m.loadState(ctx, repo)
	if err != nil {
		return Status{}, err
	}
	return st, nil
}

func (m *Manager) loadState(ctx context.Context, repo string) (Status, error) {
	raw, found, err := m.settings.Setting(ctx, settingState)
	if err != nil {
		return Status{}, err
	}
	var st Status
	if found && raw != "" {
		if err := json.Unmarshal([]byte(raw), &st); err != nil {
			return Status{}, fmt.Errorf("read agent config repo status: %w", err)
		}
	}
	if st.Repo != repo {
		st = Status{} // a status of a repo set before
	}
	st.Repo = repo
	return st, nil
}

func (m *Manager) saveState(ctx context.Context, st Status) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return m.settings.SetSetting(ctx, settingState, string(raw))
}

// SetRepo sets the agent config repo ("owner/name") after fetching its
// latest commit; an error wrapping ErrInvalid says why it cannot be used, and
// nothing changes. Any commit is used as it is: the built-in skills fill in
// what it leaves out (ADR 0016). An empty repo goes back to the built-in
// skills.
func (m *Manager) SetRepo(ctx context.Context, repo string) (Status, error) {
	repo = strings.TrimSuffix(strings.TrimSpace(repo), ".git")
	m.fetchMu.Lock()
	defer m.fetchMu.Unlock()
	if repo == "" {
		if err := m.settings.SetSetting(ctx, SettingRepo, ""); err != nil {
			return Status{}, err
		}
		if err := m.settings.SetSetting(ctx, settingState, ""); err != nil {
			return Status{}, err
		}
		return Status{}, os.RemoveAll(m.cloneDir)
	}
	if !validRepo.MatchString(repo) {
		return Status{}, fmt.Errorf("%w: %q is not a GitHub repository; write it as owner/name", ErrInvalid, repo)
	}
	tmp := m.cloneDir + ".new"
	_ = os.RemoveAll(tmp)
	defer os.RemoveAll(tmp)
	commit, err := m.fetch(ctx, repo, tmp)
	if err != nil {
		return Status{}, fmt.Errorf("%w: cannot fetch %s: %v", ErrInvalid, repo, err)
	}
	if err := os.RemoveAll(m.cloneDir); err != nil {
		return Status{}, err
	}
	if err := os.Rename(tmp, m.cloneDir); err != nil {
		return Status{}, err
	}
	if _, err := git(ctx, m.cloneDir, nil, "update-ref", goodRef, commit); err != nil {
		return Status{}, err
	}
	now := m.now()
	st := Status{Repo: repo, Commit: commit, FetchedAt: &now, CheckedAt: &now}
	if err := m.saveState(ctx, st); err != nil {
		return Status{}, err
	}
	return st, m.settings.SetSetting(ctx, SettingRepo, repo)
}

// Snapshot looks for a new commit on the agent config repo's default branch
// and returns a read-only directory holding the version this run uses (the
// agent config layout: AGENTS.md, skills/, agents/ and commands/, each only
// when present) with the imported skills added under skills/, and a warning
// when that is not the latest commit or an import is left out. The directory
// never changes, so a run keeps the version it started with.
func (m *Manager) Snapshot(ctx context.Context) (dir, warning string, err error) {
	v, warning, err := m.base(ctx)
	if err != nil {
		return "", "", err
	}
	dir, warnings, err := m.withImports(ctx, v)
	if err != nil {
		// A broken import never stops a run: it starts without imports.
		dir, warnings = v.dir, []string{fmt.Sprintf("Imported skills are not used: %v", err)}
	}
	if warning != "" {
		warnings = append([]string{warning}, warnings...)
	}
	return dir, strings.Join(warnings, "\n"), nil
}

// version is an agent config version runs use, before imports.
type version struct {
	// dir holds it: the built-in agent config with the repo's commit laid
	// over it.
	dir string
	// repo holds the repo's commit alone; empty when runs use the built-in
	// skills only.
	repo string
}

// base returns the agent config version a starting run uses, before imports,
// and a warning when that is not the agent config repo's latest commit.
func (m *Manager) base(ctx context.Context) (version, string, error) {
	m.fetchMu.Lock()
	defer m.fetchMu.Unlock()
	repo, err := m.Repo(ctx)
	if err != nil {
		return version{}, "", err
	}
	if repo == "" {
		return m.versionOf(ctx, Status{})
	}
	st, err := m.loadState(ctx, repo)
	if err != nil {
		return version{}, "", err
	}
	was := st.Warning
	st = m.update(ctx, st)
	if err := m.saveState(ctx, st); err != nil {
		return version{}, "", err
	}
	if st.Warning != "" && was == "" && m.Notify != nil {
		m.Notify(ctx, "Agent config repo could not be updated", st.Warning)
	}
	return m.versionOf(ctx, st)
}

// update fetches the agent config repo and moves st to its latest commit;
// when that fails, st keeps its commit and gets a warning saying why.
func (m *Manager) update(ctx context.Context, st Status) Status {
	now := m.now()
	st.CheckedAt = &now
	commit, err := m.fetch(ctx, st.Repo, m.cloneDir)
	if err != nil {
		st.Warning = fmt.Sprintf("Could not update from the Agent config repo %s: %v. %s", st.Repo, err, using(st))
		return st
	}
	if commit == st.Commit {
		st.FetchedAt, st.Warning = &now, ""
		return st
	}
	if _, err := git(ctx, m.cloneDir, nil, "update-ref", goodRef, commit); err != nil {
		st.Warning = fmt.Sprintf("%v. %s", err, using(st))
		return st
	}
	st.Commit, st.FetchedAt, st.Warning = commit, &now, ""
	return st
}

// using says which version runs use while the latest cannot be.
func using(st Status) string {
	if st.Commit == "" {
		return "Runs use the built-in skills until a working commit is fetched."
	}
	return fmt.Sprintf("Runs keep using commit %s, fetched %s.", short(st.Commit), st.FetchedAt.Format("2006-01-02 15:04 UTC"))
}

func short(commit string) string {
	if len(commit) > 7 {
		return commit[:7]
	}
	return commit
}

// fetch brings the clone in dir (created bare when missing) up to date with
// repo and returns the commit at the tip of repo's default branch.
func (m *Manager) fetch(ctx context.Context, repo, dir string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); err != nil {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
		if _, err := git(ctx, dir, nil, "init", "-q", "--bare"); err != nil {
			return "", err
		}
	}
	branch, err := m.remote.DefaultBranch(ctx, repo)
	if err != nil {
		return "", err
	}
	if err := m.remote.Fetch(ctx, repo, dir); err != nil {
		return "", err
	}
	commit, err := git(ctx, dir, nil, "rev-parse", "--verify", "--end-of-options", "refs/remotes/origin/"+branch+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("default branch %q has no commit: %w", branch, err)
	}
	return commit, nil
}

// versionOf returns st's version and its warning: the built-in skills alone
// when st has no commit, otherwise the built-in skills with the export of
// its commit laid over them.
func (m *Manager) versionOf(ctx context.Context, st Status) (version, string, error) {
	builtin, err := m.builtinDir()
	if err != nil || st.Commit == "" {
		return version{dir: builtin}, st.Warning, err
	}
	repo, err := m.export(ctx, st.Commit)
	if err != nil {
		return version{}, "", err
	}
	dir, err := m.merge(st.Commit, builtin, repo)
	return version{dir: dir, repo: repo}, st.Warning, err
}

// current returns the version runs use now, without looking for new
// commits.
func (m *Manager) current(ctx context.Context) (version, error) {
	st, err := m.Status(ctx)
	if err != nil {
		return version{}, err
	}
	v, _, err := m.versionOf(ctx, st)
	return v, err
}

// merge returns a read-only directory, reused per commit and built-in
// version, holding the built-in agent config in builtin with the agent
// config repo's commit in repo laid over it (ADR 0016): AGENTS.md from the
// repo; each repo skill (a skills/<name>/ with a SKILL.md) replacing the
// built-in skill of that name as a whole folder; each file under the repo's
// agents/ and commands/ replacing the built-in file of that name. Anything
// else in the repo, like skill folders at its root, is left out.
func (m *Manager) merge(commit, builtin, repo string) (string, error) {
	name := "merged-" + commit + "-" + hash(builtin, stamp(m.snapDir, builtin))[:12]
	m.mu.Lock()
	defer m.mu.Unlock()
	dst := filepath.Join(m.snapDir, name)
	if _, err := os.Stat(dst); err == nil {
		now := time.Now()
		_ = os.Chtimes(dst, now, now)
		return dst, nil
	}
	tmp := dst + ".tmp"
	_ = os.RemoveAll(tmp)
	defer os.RemoveAll(tmp)
	if err := copyTree(builtin, tmp); err != nil {
		return "", fmt.Errorf("copy built-in agent config: %w", err)
	}
	if err := overlay(repo, tmp); err != nil {
		return "", fmt.Errorf("lay the Agent config repo over the built-in skills: %w", err)
	}
	if err := os.Rename(tmp, dst); err != nil {
		return "", err
	}
	m.prune(name)
	return dst, nil
}

// overlay lays the agent config in repo over the one in dst, as merge says.
func overlay(repo, dst string) error {
	if fi, err := os.Lstat(filepath.Join(repo, Instructions)); err == nil && fi.Mode().IsRegular() {
		if err := copyTree(filepath.Join(repo, Instructions), filepath.Join(dst, Instructions)); err != nil {
			return err
		}
	}
	own, err := list(repo)
	if err != nil {
		return err
	}
	for _, s := range own {
		target := filepath.Join(dst, SkillsDir, s.Name)
		if err := os.RemoveAll(target); err != nil {
			return err
		}
		if err := copyTree(filepath.Join(repo, SkillsDir, s.Name), target); err != nil {
			return err
		}
	}
	for _, part := range []string{AgentsDir, CommandsDir} {
		src := filepath.Join(repo, part)
		if fi, err := os.Lstat(src); err != nil || !fi.IsDir() {
			continue
		}
		if err := copyTree(src, filepath.Join(dst, part)); err != nil {
			return err
		}
	}
	return nil
}

// builtinDir returns the built-in agent config, or an empty one when the app
// was configured without it.
func (m *Manager) builtinDir() (string, error) {
	if m.builtin != "" {
		return m.builtin, nil
	}
	dir := filepath.Join(m.snapDir, "none")
	return dir, os.MkdirAll(filepath.Join(dir, SkillsDir), 0o755)
}

// List returns the Skills tab's entries for the version runs use: AGENTS.md,
// the subagents and the commands (each with no files when the version has
// none), every skill under skills/, then every imported skill.
func (m *Manager) List(ctx context.Context) ([]Skill, error) {
	v, err := m.current(ctx)
	if err != nil {
		return nil, err
	}
	root := v.dir
	// from says where path, relative to the version, comes from.
	from := func(path string) Origin {
		if v.repo != "" {
			if _, err := os.Stat(filepath.Join(v.repo, path)); err == nil {
				return OriginRepo
			}
		}
		return OriginBuiltin
	}
	out := []Skill{{Kind: KindInstructions, Name: Instructions, Description: "Personal instructions", Files: []string{}}}
	if fi, err := os.Stat(filepath.Join(root, Instructions)); err == nil && fi.Mode().IsRegular() {
		out[0].Files, out[0].Origin = []string{Instructions}, from(Instructions)
	}
	for _, part := range []struct {
		kind       Kind
		dir, title string
		desc       string
	}{{KindAgents, AgentsDir, "Subagents", "Subagent definitions"}, {KindCommands, CommandsDir, "Commands", "Slash commands"}} {
		// A missing part has no files: listFiles still returns its empty list.
		files, err := listFiles(filepath.Join(root, part.dir))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		s := Skill{Kind: part.kind, Name: part.title, Description: part.desc, Files: files}
		if len(files) > 0 {
			s.Origins = map[string]Origin{}
			for _, f := range files {
				s.Origins[f] = from(filepath.Join(part.dir, f))
			}
		}
		out = append(out, s)
	}
	skills, err := list(root)
	if err != nil {
		return nil, err
	}
	for i := range skills {
		skills[i].Origin = from(filepath.Join(SkillsDir, skills[i].Name, "SKILL.md"))
	}
	imported, err := m.importedEntries(ctx)
	if err != nil {
		return nil, err
	}
	return append(append(out, skills...), imported...), nil
}

// list returns the skills under root's skills/ directory.
func list(root string) ([]Skill, error) {
	base := filepath.Join(root, SkillsDir)
	entries, err := os.ReadDir(base)
	if errors.Is(err, fs.ErrNotExist) {
		return []Skill{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list skills: %w", err)
	}
	out := []Skill{}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		dir := filepath.Join(base, e.Name())
		if _, err := os.Stat(filepath.Join(dir, "SKILL.md")); err != nil {
			continue
		}
		files, err := listFiles(dir)
		if err != nil {
			return nil, err
		}
		s := Skill{Kind: KindSkill, Name: e.Name(), Files: files, Description: description(filepath.Join(dir, "SKILL.md"))}
		if fi, err := os.Stat(filepath.Join(dir, "evals")); err == nil && fi.IsDir() {
			s.HasEvals = true
		}
		out = append(out, s)
	}
	return out, nil
}

func listFiles(dir string) ([]string, error) {
	files := []string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "results" {
			return filepath.SkipDir // eval results are not part of the skill
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			files = append(files, rel)
		}
		return nil
	})
	sort.Strings(files)
	return files, err
}

// description reads the description field of a SKILL.md front matter.
func description(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	inFront := false
	for sc.Scan() {
		line := sc.Text()
		if strings.TrimSpace(line) == "---" {
			if inFront {
				return ""
			}
			inFront = true
			continue
		}
		if inFront && strings.HasPrefix(line, "description:") {
			return strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "description:")), `"'`)
		}
	}
	return ""
}

// path resolves file of the entry kind (and name, for a skill) inside root,
// refusing escapes.
func path(root string, kind Kind, name, file string) (string, error) {
	clean := filepath.Clean("/" + file)[1:]
	if clean == "" || strings.HasPrefix(clean, ".git") {
		return "", fmt.Errorf("%w: bad file %q", ErrInvalid, file)
	}
	switch kind {
	case KindSkill, "":
		if !validName.MatchString(name) {
			return "", fmt.Errorf("%w: bad skill name %q", ErrInvalid, name)
		}
		return filepath.Join(root, SkillsDir, name, clean), nil
	case KindInstructions:
		if clean != Instructions {
			return "", fmt.Errorf("%w: bad file %q", ErrInvalid, file)
		}
		return filepath.Join(root, Instructions), nil
	case KindAgents:
		return filepath.Join(root, AgentsDir, clean), nil
	case KindCommands:
		return filepath.Join(root, CommandsDir, clean), nil
	}
	return "", fmt.Errorf("%w: bad kind %q", ErrInvalid, kind)
}

// Read returns one file of an entry of the version runs use: of the skill
// name when kind is KindSkill (or empty), otherwise of AGENTS.md, agents/ or
// commands/, where name is not used.
func (m *Manager) Read(ctx context.Context, kind Kind, name, file string) (string, error) {
	v, err := m.current(ctx)
	if err != nil {
		return "", err
	}
	p, err := path(v.dir, kind, name, file)
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return "", fmt.Errorf("read %s/%s: %w", name, file, err)
	}
	return string(raw), nil
}

// export writes commit of the clone to a read-only directory, reused per
// commit, so a run sees one version until it ends.
func (m *Manager) export(ctx context.Context, commit string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	dst := filepath.Join(m.snapDir, commit)
	if _, err := os.Stat(dst); err == nil {
		// Its time is when it was last handed out, which prune goes by.
		now := time.Now()
		_ = os.Chtimes(dst, now, now)
		return dst, nil
	}
	tmp := dst + ".tmp"
	_ = os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return "", err
	}
	if err := archive(ctx, m.cloneDir, tmp, commit); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return "", err
	}
	m.prune(commit)
	return dst, nil
}

// archive writes the files of commit of the repository in dir, only those
// under paths when any are given, into dst.
func archive(ctx context.Context, dir, dst, commit string, paths ...string) error {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir, "archive", "--format=tar", commit, "--"}, paths...)...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("git archive: %w", err)
	}
	if err := untar(out, dst); err != nil {
		_ = cmd.Wait()
		return err
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("git archive: %w", err)
	}
	return nil
}

// snapshotKeep is how long a snapshot stays after it was last handed out:
// longer than the longest run time limit (7 days), so a running agent,
// which holds its snapshot by path, never loses its files.
const snapshotKeep = 8 * 24 * time.Hour

// prune removes snapshots beyond the newest few that no run has been given
// for snapshotKeep.
func (m *Manager) prune(keep string) {
	entries, err := os.ReadDir(m.snapDir)
	if err != nil {
		return
	}
	type snap struct {
		name string
		mod  int64
	}
	var snaps []snap
	for _, e := range entries {
		if info, err := e.Info(); err == nil && e.Name() != keep {
			snaps = append(snaps, snap{e.Name(), info.ModTime().UnixNano()})
		}
	}
	sort.Slice(snaps, func(i, j int) bool { return snaps[i].mod > snaps[j].mod })
	old := time.Now().Add(-snapshotKeep).UnixNano()
	for i, s := range snaps {
		if i >= 4 && s.mod < old {
			_ = os.RemoveAll(filepath.Join(m.snapDir, s.name))
		}
	}
}

func untar(r io.Reader, dst string) error {
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read archive: %w", err)
		}
		p := filepath.Join(dst, filepath.Clean("/" + h.Name)[1:])
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(p, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(0o644)
			if h.Mode&0o111 != 0 {
				mode = 0o755
			}
			f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			if _, err := io.Copy(f, tr); err != nil {
				f.Close()
				return err
			}
			if err := f.Close(); err != nil {
				return err
			}
		}
	}
}

// copyTree copies the files under src into dst, replacing what dst has in
// their place.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		// What dst has in target's place is replaced when its type differs.
		if fi, err := os.Lstat(target); err == nil && fi.IsDir() != d.IsDir() {
			if err := os.RemoveAll(target); err != nil {
				return err
			}
		}
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		mode := os.FileMode(0o644)
		if info.Mode()&0o111 != 0 {
			mode = 0o755
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			out.Close()
			return err
		}
		return out.Close()
	})
}
