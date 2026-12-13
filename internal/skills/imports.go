package skills

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Imported skills (ADR 0014): skills from third-party git repositories the
// user adds by URL on the Skills tab. The app keeps the list in its settings,
// fetches each commit once into its own cache (never bound into a sandbox),
// and adds the skills to every run's snapshot, each held at one commit until
// the user presses Update.

// settingImports keeps the list of imports.
const settingImports = "skill_imports"

// KindImported is a Skills tab entry for an imported skill.
const KindImported Kind = "imported"

// ImportCheckEvery is how often the app looks for newer commits of the
// imports in the background.
const ImportCheckEvery = time.Hour

// ImportCheckFresh is how old a check may be before opening the Skills tab
// checks again.
const ImportCheckFresh = time.Minute

var (
	fullCommit = regexp.MustCompile(`^[0-9a-f]{40}$`)
	githubPath = regexp.MustCompile(`^/([A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)/([A-Za-z0-9._-]+?)(?:\.git)?(?:/(tree|blob)/(.+))?/?$`)
)

// ImportRemote reaches the third-party git repositories of imports; it
// decides which credential, if any, a URL gets, and never hands it out.
type ImportRemote interface {
	// Refs lists the branches and tags of the repository at url (full ref
	// names to commits, tags peeled) and the branch its HEAD points at.
	Refs(ctx context.Context, url string) (refs map[string]string, head string, err error)
	// FetchCommit fetches commit of the repository at url, shallowly, into
	// the bare repository in dir.
	FetchCommit(ctx context.Context, url, dir, commit string) error
}

// Import is one imported source: a skill folder, or a folder (or a whole
// repository) of skill folders, of a git repository, held at Commit.
type Import struct {
	// ID names the import in the API; it is derived from CloneURL and Path.
	ID string `json:"id"`
	// URL is what the user pasted.
	URL string `json:"url"`
	// CloneURL is the https URL git fetches.
	CloneURL string `json:"cloneUrl"`
	// Path is the folder in the repository; empty is its root.
	Path string `json:"path,omitempty"`
	// Branch is followed by Update and the newer-commit check.
	Branch string `json:"branch"`
	// Commit is the commit runs get.
	Commit string `json:"commit"`
	// Skills are the skills found at Commit.
	Skills []ImportedSkill `json:"skills"`
	// AddedAt is when the user added it; UpdatedAt when Commit last moved.
	AddedAt   time.Time `json:"addedAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	// Latest is Branch's tip at CheckedAt.
	Latest    string     `json:"latest,omitempty"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
	// Warning says why the last check failed; empty when it worked.
	Warning string `json:"warning,omitempty"`

	// Set when listed, not stored:

	// CompareURL links to GitHub's compare view from Commit to Latest when
	// they differ and the source is on GitHub.
	CompareURL string `json:"compareUrl,omitempty"`
	// Notes say which of its skills runs do not get, and why.
	Notes []string `json:"notes,omitempty"`
}

// ImportedSkill is one skill of an import.
type ImportedSkill struct {
	Name string `json:"name"`
	// Dir is the skill's folder in the repository.
	Dir string `json:"dir"`
}

// githubRepo returns "owner/name" when cloneURL is a GitHub repository.
func githubRepo(cloneURL string) (string, bool) {
	rest, ok := strings.CutPrefix(cloneURL, "https://github.com/")
	if !ok {
		return "", false
	}
	return strings.TrimSuffix(rest, ".git"), true
}

// source is a pasted URL, before its ref is resolved against the remote.
type source struct {
	cloneURL string
	// ref names a branch, tag or commit; for a GitHub tree/blob URL it is
	// the ref and the path together (branch names may hold slashes), to be
	// split by the remote's refs.
	ref     string
	refPath bool
	blob    bool
	path    string
}

// parseImportURL reads a URL as pasted from the browser: a GitHub
// repository, tree or blob URL, or any https clone URL with an optional
// #<ref>[:<path>]. Only https is accepted, so an import can never make the
// app read local files or run a transport command.
func parseImportURL(raw string) (source, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Opaque != "" {
		return source{}, fmt.Errorf("%w: %q is not an https git URL", ErrInvalid, raw)
	}
	if u.User != nil {
		return source{}, fmt.Errorf("%w: a URL with a user name or password is not accepted; the app uses its GitHub tokens itself", ErrInvalid)
	}
	if u.RawQuery != "" {
		return source{}, fmt.Errorf("%w: %q has a query string, which a git URL never has", ErrInvalid, raw)
	}
	frag := u.Fragment
	u.Fragment, u.RawFragment = "", ""
	if strings.EqualFold(u.Host, "github.com") && frag == "" {
		m := githubPath.FindStringSubmatch(u.Path)
		if m == nil {
			return source{}, fmt.Errorf("%w: %q is not a GitHub repository, folder or SKILL.md URL", ErrInvalid, raw)
		}
		s := source{cloneURL: "https://github.com/" + m[1] + "/" + m[2] + ".git"}
		if m[3] != "" {
			s.ref, s.refPath, s.blob = m[4], true, m[3] == "blob"
		}
		return s, nil
	}
	s := source{cloneURL: u.String()}
	if strings.EqualFold(u.Host, "github.com") {
		m := githubPath.FindStringSubmatch(u.Path)
		if m == nil || m[3] != "" {
			return source{}, fmt.Errorf("%w: write a GitHub repository with a #<ref>:<path> as https://github.com/<owner>/<repo>#<ref>:<path>", ErrInvalid)
		}
		s.cloneURL = "https://github.com/" + m[1] + "/" + m[2] + ".git"
	}
	s.ref, s.path, _ = strings.Cut(frag, ":")
	return s, nil
}

// cleanPath normalizes a folder in the repository, refusing escapes.
func cleanPath(p string) (string, error) {
	p = strings.Trim(p, "/")
	if p == "" {
		return "", nil
	}
	c := pathpkg.Clean(p)
	if c != p || c == ".." || strings.HasPrefix(c, "../") || strings.HasPrefix(c, ".git") || strings.Contains(c, "/.git") {
		return "", fmt.Errorf("%w: bad folder %q", ErrInvalid, p)
	}
	return c, nil
}

// resolve finds the commit, the branch to follow and the folder of s, given
// the remote's refs and the branch its HEAD points at. A commit or a tag
// pins that commit and follows the default branch.
func resolve(s source, refs map[string]string, head string) (commit, branch, folder string, err error) {
	ref, rest := s.ref, s.path
	if s.refPath {
		segs := strings.Split(s.ref, "/")
		found := false
		if fullCommit.MatchString(segs[0]) {
			ref, rest, found = segs[0], strings.Join(segs[1:], "/"), true
		}
		for i := len(segs); i > 0 && !found; i-- {
			name := strings.Join(segs[:i], "/")
			_, isBranch := refs["refs/heads/"+name]
			_, isTag := refs["refs/tags/"+name]
			if isBranch || isTag {
				ref, rest, found = name, strings.Join(segs[i:], "/"), true
			}
		}
		if !found {
			return "", "", "", fmt.Errorf("%w: no branch, tag or commit of %s starts %q", ErrInvalid, s.cloneURL, s.ref)
		}
	}
	switch {
	case ref == "":
		if head == "" || refs["refs/heads/"+head] == "" {
			return "", "", "", fmt.Errorf("%w: %s has no default branch", ErrInvalid, s.cloneURL)
		}
		commit, branch = refs["refs/heads/"+head], head
	case fullCommit.MatchString(ref):
		commit, branch = ref, head
	case refs["refs/heads/"+ref] != "":
		commit, branch = refs["refs/heads/"+ref], ref
	case refs["refs/tags/"+ref] != "":
		commit, branch = refs["refs/tags/"+ref], head
	default:
		return "", "", "", fmt.Errorf("%w: %s has no branch or tag %q (a commit must be written in full)", ErrInvalid, s.cloneURL, ref)
	}
	if branch == "" {
		return "", "", "", fmt.Errorf("%w: %s has no default branch to follow", ErrInvalid, s.cloneURL)
	}
	if s.blob {
		if pathpkg.Base(rest) != "SKILL.md" {
			return "", "", "", fmt.Errorf("%w: the URL points at the file %q; paste the skill's folder or its SKILL.md", ErrInvalid, rest)
		}
		rest = pathpkg.Dir(rest)
		if rest == "." {
			rest = ""
		}
	}
	folder, err = cleanPath(rest)
	return commit, branch, folder, err
}

func hash(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// importID names an import by its source.
func importID(cloneURL, folder string) string { return hash(cloneURL, folder)[:12] }

func (m *Manager) repoDir(cloneURL string) string {
	return filepath.Join(m.ImportDir, "repos", hash(cloneURL)[:16])
}

func (m *Manager) exportDir(imp Import) string {
	return filepath.Join(m.ImportDir, "exports", imp.ID+"-"+imp.Commit)
}

// Imports returns the imports in the order they were added, each with its
// compare link and notes on the skills runs do not get.
func (m *Manager) Imports(ctx context.Context) ([]Import, error) {
	imps, err := m.loadImports(ctx)
	if err != nil {
		return nil, err
	}
	base, err := m.current(ctx)
	if err != nil {
		return nil, err
	}
	_, notes := m.pick(base, imps)
	for i := range imps {
		imps[i].Notes = notes[imps[i].ID]
		if repo, ok := githubRepo(imps[i].CloneURL); ok && imps[i].Latest != "" && imps[i].Latest != imps[i].Commit {
			imps[i].CompareURL = fmt.Sprintf("https://github.com/%s/compare/%s...%s", repo, imps[i].Commit, imps[i].Latest)
		}
	}
	return imps, nil
}

func (m *Manager) loadImports(ctx context.Context) ([]Import, error) {
	raw, found, err := m.settings.Setting(ctx, settingImports)
	if err != nil || !found || raw == "" {
		return []Import{}, err
	}
	var imps []Import
	if err := json.Unmarshal([]byte(raw), &imps); err != nil {
		return nil, fmt.Errorf("read imported skills: %w", err)
	}
	return imps, nil
}

func (m *Manager) saveImports(ctx context.Context, imps []Import) error {
	for i := range imps {
		imps[i].CompareURL, imps[i].Notes = "", nil
	}
	raw, err := json.Marshal(imps)
	if err != nil {
		return err
	}
	return m.settings.SetSetting(ctx, settingImports, string(raw))
}

func (m *Manager) importsOn() error {
	if m.ImportRemote == nil || m.ImportDir == "" {
		return fmt.Errorf("%w: this app was set up without imported skills", ErrInvalid)
	}
	return nil
}

// AddImport fetches the source rawURL names and adds it to the imports, held
// at the commit the URL names or its branch's tip now. An error wrapping
// ErrInvalid says why it cannot be imported (not an https URL, cannot be
// fetched, holds no skill, imported already), and nothing changes.
func (m *Manager) AddImport(ctx context.Context, rawURL string) (Import, error) {
	if err := m.importsOn(); err != nil {
		return Import{}, err
	}
	s, err := parseImportURL(rawURL)
	if err != nil {
		return Import{}, err
	}
	if s.path, err = cleanPath(s.path); err != nil {
		return Import{}, err
	}
	refs, head, err := m.refs(ctx, s.cloneURL)
	if err != nil {
		return Import{}, fmt.Errorf("%w: cannot reach %s: %v", ErrInvalid, s.cloneURL, err)
	}
	commit, branch, folder, err := resolve(s, refs, head)
	if err != nil {
		return Import{}, err
	}
	m.importMu.Lock()
	defer m.importMu.Unlock()
	imps, err := m.loadImports(ctx)
	if err != nil {
		return Import{}, err
	}
	id := importID(s.cloneURL, folder)
	if slices.ContainsFunc(imps, func(i Import) bool { return i.ID == id }) {
		return Import{}, fmt.Errorf("%w: %s is imported already; use Update to move it to a newer commit", ErrInvalid, rawURL)
	}
	now := m.now()
	imp := Import{ID: id, URL: strings.TrimSpace(rawURL), CloneURL: s.cloneURL, Path: folder, Branch: branch, Commit: commit,
		AddedAt: now, UpdatedAt: now, Latest: refs["refs/heads/"+branch], CheckedAt: &now}
	if imp.Skills, err = m.fetchSkills(ctx, imp); err != nil {
		return Import{}, err
	}
	if err := m.saveImports(ctx, append(imps, imp)); err != nil {
		return Import{}, err
	}
	return imp, nil
}

// UpdateImport moves the import id to its branch's tip, which runs get from
// then on. An error wrapping ErrInvalid says why it cannot, and nothing
// changes.
func (m *Manager) UpdateImport(ctx context.Context, id string) (Import, error) {
	if err := m.importsOn(); err != nil {
		return Import{}, err
	}
	imps, err := m.loadImports(ctx)
	if err != nil {
		return Import{}, err
	}
	i := slices.IndexFunc(imps, func(i Import) bool { return i.ID == id })
	if i < 0 {
		return Import{}, fmt.Errorf("%w: no imported skill %q", ErrInvalid, id)
	}
	cur := imps[i]
	refs, _, err := m.refs(ctx, cur.CloneURL)
	if err != nil {
		return Import{}, fmt.Errorf("%w: cannot reach %s: %v", ErrInvalid, cur.CloneURL, err)
	}
	tip := refs["refs/heads/"+cur.Branch]
	if tip == "" {
		return Import{}, fmt.Errorf("%w: %s has no branch %q any more; remove the import and add it again", ErrInvalid, cur.CloneURL, cur.Branch)
	}
	next := cur
	now := m.now()
	next.Commit, next.Latest, next.CheckedAt, next.Warning = tip, tip, &now, ""
	if tip != cur.Commit {
		next.UpdatedAt = now
		if next.Skills, err = m.fetchSkills(ctx, next); err != nil {
			return Import{}, err
		}
	}
	m.importMu.Lock()
	defer m.importMu.Unlock()
	imps, err = m.loadImports(ctx)
	if err != nil {
		return Import{}, err
	}
	i = slices.IndexFunc(imps, func(i Import) bool { return i.ID == id })
	if i < 0 {
		if tip != cur.Commit {
			_ = os.RemoveAll(m.exportDir(next)) // removed while it was fetched
		}
		return Import{}, fmt.Errorf("%w: no imported skill %q", ErrInvalid, id)
	}
	imps[i] = next
	if err := m.saveImports(ctx, imps); err != nil {
		return Import{}, err
	}
	if tip != cur.Commit {
		_ = os.RemoveAll(m.exportDir(cur))
	}
	return next, nil
}

// RemoveImport removes the import id; runs that start afterwards do not get
// its skills.
func (m *Manager) RemoveImport(ctx context.Context, id string) error {
	m.importMu.Lock()
	defer m.importMu.Unlock()
	imps, err := m.loadImports(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(imps, func(i Import) bool { return i.ID == id })
	if i < 0 {
		return fmt.Errorf("%w: no imported skill %q", ErrInvalid, id)
	}
	gone := imps[i]
	imps = slices.Delete(imps, i, i+1)
	if err := m.saveImports(ctx, imps); err != nil {
		return err
	}
	if m.ImportDir != "" {
		_ = os.RemoveAll(m.exportDir(gone))
		if !slices.ContainsFunc(imps, func(i Import) bool { return i.CloneURL == gone.CloneURL }) {
			_ = os.RemoveAll(m.repoDir(gone.CloneURL))
		}
	}
	return nil
}

// CheckImports looks for newer commits of every import's branch, unless the
// last check is younger than maxAge, and notes on an import why it could not
// be checked. Runs keep the commit in use either way.
func (m *Manager) CheckImports(ctx context.Context, maxAge time.Duration) error {
	if m.importsOn() != nil {
		return nil
	}
	imps, err := m.loadImports(ctx)
	if err != nil || len(imps) == 0 {
		return err
	}
	now := m.now()
	if maxAge > 0 && !slices.ContainsFunc(imps, func(i Import) bool { return i.CheckedAt == nil || now.Sub(*i.CheckedAt) >= maxAge }) {
		return nil
	}
	type result struct{ latest, warning string }
	results := map[string]result{}
	for _, imp := range imps {
		refs, _, err := m.refs(ctx, imp.CloneURL)
		var r result
		switch {
		case err != nil:
			r.warning = fmt.Sprintf("Could not check %s for newer commits: %v. Runs keep using commit %s.", imp.URL, err, short(imp.Commit))
		case refs["refs/heads/"+imp.Branch] == "":
			r.warning = fmt.Sprintf("%s has no branch %q any more. Runs keep using commit %s.", imp.CloneURL, imp.Branch, short(imp.Commit))
		default:
			r.latest = refs["refs/heads/"+imp.Branch]
		}
		results[imp.ID] = r
	}
	m.importMu.Lock()
	defer m.importMu.Unlock()
	if imps, err = m.loadImports(ctx); err != nil {
		return err
	}
	failing, was := []string{}, false
	for i := range imps {
		r, ok := results[imps[i].ID]
		if !ok {
			continue // added meanwhile
		}
		was = was || imps[i].Warning != ""
		imps[i].CheckedAt, imps[i].Warning = &now, r.warning
		if r.latest != "" {
			imps[i].Latest = r.latest
		}
		if r.warning != "" {
			failing = append(failing, r.warning)
		}
	}
	if err := m.saveImports(ctx, imps); err != nil {
		return err
	}
	if len(failing) > 0 && !was && m.Notify != nil {
		m.Notify(ctx, "Imported skills could not be checked", strings.Join(failing, "\n"))
	}
	return nil
}

// RunImportChecks checks the imports every ImportCheckEvery until ctx ends.
func (m *Manager) RunImportChecks(ctx context.Context, log func(error)) {
	t := time.NewTicker(ImportCheckEvery)
	defer t.Stop()
	for {
		if err := m.CheckImports(ctx, ImportCheckEvery/2); err != nil && log != nil {
			log(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (m *Manager) refs(ctx context.Context, cloneURL string) (map[string]string, string, error) {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	return m.ImportRemote.Refs(ctx, cloneURL)
}

// fetchSkills fetches imp's commit when the cache lacks it, finds its
// skills and exports them; an error wrapping ErrInvalid says why imp cannot
// be used.
func (m *Manager) fetchSkills(ctx context.Context, imp Import) ([]ImportedSkill, error) {
	if err := m.ensureCommit(ctx, imp); err != nil {
		return nil, fmt.Errorf("%w: cannot fetch commit %s of %s: %v", ErrInvalid, short(imp.Commit), imp.CloneURL, err)
	}
	found, err := m.findSkills(ctx, imp)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		where := "the root of the repository"
		if imp.Path != "" {
			where = imp.Path + "/"
		}
		return nil, fmt.Errorf("%w: commit %s of %s has no SKILL.md in %s or in its folders", ErrInvalid, short(imp.Commit), imp.CloneURL, where)
	}
	imp.Skills = found
	if _, err := m.exportImport(ctx, imp); err != nil {
		return nil, err
	}
	return found, nil
}

// ensureCommit fetches imp's commit into the cache unless it is there; a
// commit fetched once is pinned, so it stays even when the source goes away.
func (m *Manager) ensureCommit(ctx context.Context, imp Import) error {
	dir := m.repoDir(imp.CloneURL)
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); err != nil {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if _, err := git(ctx, dir, nil, "init", "-q", "--bare"); err != nil {
			return err
		}
	}
	if m.hasCommit(ctx, dir, imp.Commit) {
		return nil
	}
	fctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	if err := m.ImportRemote.FetchCommit(fctx, imp.CloneURL, dir, imp.Commit); err != nil {
		return err
	}
	if !m.hasCommit(ctx, dir, imp.Commit) {
		return errors.New("the fetch did not bring the commit")
	}
	_, err := git(ctx, dir, nil, "update-ref", "refs/remote-agent/imports/"+imp.Commit, imp.Commit)
	return err
}

func (m *Manager) hasCommit(ctx context.Context, dir, commit string) bool {
	_, err := git(ctx, dir, nil, "cat-file", "-e", commit+"^{commit}")
	return err == nil
}

// findSkills lists the skills of imp at its commit: its folder when that
// holds a SKILL.md, otherwise every direct subfolder with one, and for a
// whole repository with none, every folder of its skills/.
func (m *Manager) findSkills(ctx context.Context, imp Import) ([]ImportedSkill, error) {
	dir := m.repoDir(imp.CloneURL)
	types, err := objectTypes(ctx, dir, imp.Commit, []string{pathpkg.Join(imp.Path, "SKILL.md")})
	if err != nil {
		return nil, err
	}
	if types[0] == "blob" {
		name := pathpkg.Base(imp.Path)
		if imp.Path == "" {
			name = strings.TrimSuffix(pathpkg.Base(imp.CloneURL), ".git")
		}
		name = strings.ToLower(name)
		if !validName.MatchString(name) {
			return nil, fmt.Errorf("%w: %q is not a usable skill name", ErrInvalid, name)
		}
		return []ImportedSkill{{Name: name, Dir: imp.Path}}, nil
	}
	found, err := subSkills(ctx, dir, imp.Commit, imp.Path)
	if err == nil && len(found) == 0 && imp.Path == "" {
		found, err = subSkills(ctx, dir, imp.Commit, SkillsDir)
	}
	return found, err
}

// subSkills lists the direct subfolders of folder at commit that hold a
// SKILL.md and have a usable skill name.
func subSkills(ctx context.Context, dir, commit, folder string) ([]ImportedSkill, error) {
	tree := commit + "^{tree}"
	if folder != "" {
		tree = commit + ":" + folder
	}
	if t, err := objectTypes(ctx, dir, commit, []string{folder}); err != nil || (folder != "" && t[0] != "tree") {
		return []ImportedSkill{}, err
	}
	out, err := git(ctx, dir, nil, "ls-tree", "-z", "--end-of-options", tree)
	if err != nil {
		return nil, err
	}
	var names, files []string
	for _, entry := range strings.Split(out, "\x00") {
		meta, name, ok := strings.Cut(entry, "\t")
		if !ok || !strings.Contains(meta, " tree ") || !validName.MatchString(name) {
			continue
		}
		names = append(names, name)
		files = append(files, pathpkg.Join(folder, name, "SKILL.md"))
	}
	found := []ImportedSkill{}
	if len(names) == 0 {
		return found, nil
	}
	types, err := objectTypes(ctx, dir, commit, files)
	if err != nil {
		return nil, err
	}
	for i, name := range names {
		if types[i] == "blob" {
			found = append(found, ImportedSkill{Name: name, Dir: pathpkg.Join(folder, name)})
		}
	}
	return found, nil
}

// objectTypes returns the type of each path at commit ("blob", "tree", or
// "missing"); an empty path is the commit's root tree.
func objectTypes(ctx context.Context, dir, commit string, paths []string) ([]string, error) {
	var in strings.Builder
	for _, p := range paths {
		fmt.Fprintf(&in, "%s:%s\n", commit, p)
	}
	out, err := git(ctx, dir, strings.NewReader(in.String()), "cat-file", "--batch-check=%(objecttype)")
	if err != nil {
		return nil, err
	}
	lines := strings.Split(out, "\n")
	types := make([]string, len(paths))
	for i := range paths {
		types[i] = "missing"
		if i < len(lines) && (lines[i] == "blob" || lines[i] == "tree") {
			types[i] = lines[i]
		}
	}
	return types, nil
}

// exportImport writes imp's skill folders at its commit to a directory, once
// per commit, and returns it.
func (m *Manager) exportImport(ctx context.Context, imp Import) (string, error) {
	m.exportMu.Lock()
	defer m.exportMu.Unlock()
	dst := m.exportDir(imp)
	if _, err := os.Stat(dst); err == nil {
		return dst, nil
	}
	if err := m.ensureCommit(ctx, imp); err != nil {
		return "", fmt.Errorf("cannot fetch commit %s of %s: %w", short(imp.Commit), imp.CloneURL, err)
	}
	tmp := dst + ".tmp"
	_ = os.RemoveAll(tmp)
	defer os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return "", err
	}
	args := []string{"-C", m.repoDir(imp.CloneURL), "archive", "--format=tar", imp.Commit, "--"}
	for _, s := range imp.Skills {
		if s.Dir == "" {
			args = args[:len(args)-1] // the whole repository is the skill
			break
		}
		args = append(args, s.Dir)
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("git archive: %w", err)
	}
	if err := untar(out, tmp); err != nil {
		_ = cmd.Wait()
		return "", err
	}
	if err := cmd.Wait(); err != nil {
		return "", fmt.Errorf("git archive: %w", err)
	}
	return dst, os.Rename(tmp, dst)
}

// chosen is an imported skill a run gets.
type chosen struct {
	imp   Import
	skill ImportedSkill
}

// pick decides which imported skills join the version in base: a stage
// skill name is never imported, base's own skills win a name clash, and
// between two imports the one added first wins. notes says, per import, why
// a skill of it is left out.
func (m *Manager) pick(base string, imps []Import) ([]chosen, map[string][]string) {
	own := map[string]bool{}
	if list, err := list(base); err == nil {
		for _, s := range list {
			own[s.Name] = true
		}
	}
	taken := map[string]string{}
	notes := map[string][]string{}
	var out []chosen
	for _, imp := range imps {
		for _, s := range imp.Skills {
			var why string
			switch {
			case slices.Contains(Required, s.Name):
				why = fmt.Sprintf("%s is not used: %s is a stage skill of the /ship flow and cannot be replaced by an import.", s.Name, s.Name)
			case own[s.Name]:
				why = fmt.Sprintf("%s is not used: the agent config has its own %s, which wins.", s.Name, s.Name)
			case taken[s.Name] != "":
				why = fmt.Sprintf("%s is not used: %s, added earlier, imports a skill of the same name.", s.Name, taken[s.Name])
			}
			if why != "" {
				notes[imp.ID] = append(notes[imp.ID], why)
				continue
			}
			taken[s.Name] = imp.URL
			out = append(out, chosen{imp, s})
		}
	}
	return out, notes
}

// withImports returns a read-only directory holding base plus the imported
// skills runs get, one per version and set of imports, and the warnings
// about imports: skills left out, imports that could not be checked or
// read. Without imports it is base itself.
func (m *Manager) withImports(ctx context.Context, base string) (string, []string, error) {
	if m.ImportDir == "" {
		return base, nil, nil
	}
	imps, err := m.loadImports(ctx)
	if err != nil || len(imps) == 0 {
		return base, nil, err
	}
	picks, notes := m.pick(base, imps)
	var warnings []string
	for _, imp := range imps {
		if imp.Warning != "" {
			warnings = append(warnings, imp.Warning)
		}
		warnings = append(warnings, notes[imp.ID]...)
	}
	type part struct{ src, name string }
	var parts []part
	keys := []string{base, stamp(m.snapDir, base)}
	for _, c := range picks {
		dir, err := m.exportImport(ctx, c.imp)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s from %s is not used: %v", c.skill.Name, c.imp.URL, err))
			continue
		}
		parts = append(parts, part{filepath.Join(dir, filepath.FromSlash(c.skill.Dir)), c.skill.Name})
		keys = append(keys, c.imp.ID, c.imp.Commit, c.skill.Dir, c.skill.Name)
	}
	if len(parts) == 0 {
		return base, warnings, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	name := "with-imports-" + hash(keys...)[:16]
	dst := filepath.Join(m.snapDir, name)
	if _, err := os.Stat(dst); err == nil {
		now := time.Now()
		_ = os.Chtimes(dst, now, now)
		return dst, warnings, nil
	}
	tmp := dst + ".tmp"
	_ = os.RemoveAll(tmp)
	defer os.RemoveAll(tmp)
	if err := copyTree(base, tmp); err != nil {
		return "", nil, fmt.Errorf("copy agent config: %w", err)
	}
	for _, p := range parts {
		if err := copyTree(p.src, filepath.Join(tmp, SkillsDir, p.name)); err != nil {
			return "", nil, fmt.Errorf("copy imported skill %s: %w", p.name, err)
		}
	}
	if err := os.Rename(tmp, dst); err != nil {
		return "", nil, err
	}
	m.prune(name)
	return dst, warnings, nil
}

// stamp identifies the contents of base when it may change in place: the
// built-in agent config outside the Nix store. Snapshots under snapDir never
// change, so they need none.
func stamp(snapDir, base string) string {
	if strings.HasPrefix(base, snapDir+string(filepath.Separator)) || strings.HasPrefix(base, "/nix/store/") {
		return ""
	}
	var b strings.Builder
	_ = filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if info, err := d.Info(); err == nil && !d.IsDir() {
			fmt.Fprintf(&b, "%s %d %d\n", p, info.Size(), info.ModTime().UnixNano())
		}
		return nil
	})
	return hash(b.String())
}

// importedEntries returns the Skills tab entries of the imported skills.
func (m *Manager) importedEntries(ctx context.Context) ([]Skill, error) {
	if m.ImportDir == "" {
		return nil, nil
	}
	imps, err := m.loadImports(ctx)
	if err != nil {
		return nil, err
	}
	var out []Skill
	for _, imp := range imps {
		root := m.exportDir(imp)
		for _, s := range imp.Skills {
			dir := filepath.Join(root, filepath.FromSlash(s.Dir))
			files, err := listFiles(dir)
			if err != nil {
				files = []string{}
			}
			out = append(out, Skill{Kind: KindImported, Name: s.Name, Import: imp.ID, Source: imp.URL, Commit: imp.Commit,
				Files: files, Description: description(filepath.Join(dir, "SKILL.md"))})
		}
	}
	return out, nil
}

// ReadImported returns file of the skill name of the import id.
func (m *Manager) ReadImported(ctx context.Context, id, name, file string) (string, error) {
	if m.ImportDir == "" {
		return "", fmt.Errorf("%w: no imported skill %q", ErrInvalid, id)
	}
	imps, err := m.loadImports(ctx)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(imps, func(i Import) bool { return i.ID == id })
	if i < 0 {
		return "", fmt.Errorf("%w: no imported skill %q", ErrInvalid, id)
	}
	j := slices.IndexFunc(imps[i].Skills, func(s ImportedSkill) bool { return s.Name == name })
	if j < 0 {
		return "", fmt.Errorf("%w: %s imports no skill %q", ErrInvalid, imps[i].URL, name)
	}
	clean := filepath.Clean("/" + file)[1:]
	if clean == "" || strings.HasPrefix(clean, ".git") {
		return "", fmt.Errorf("%w: bad file %q", ErrInvalid, file)
	}
	p := filepath.Join(m.exportDir(imps[i]), filepath.FromSlash(imps[i].Skills[j].Dir), clean)
	raw, err := os.ReadFile(p)
	if err != nil {
		return "", fmt.Errorf("read %s/%s: %w", name, file, err)
	}
	return string(raw), nil
}
