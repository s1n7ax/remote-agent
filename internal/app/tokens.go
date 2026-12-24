package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/s1n7ax/sprintmind/internal/config"
	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/github"
	"github.com/s1n7ax/sprintmind/internal/orchestrator"
	"github.com/s1n7ax/sprintmind/internal/store"
)

// expiryWarning is how long before a token expires the user is warned.
const expiryWarning = 7 * 24 * time.Hour

// checkEvery is how often every token is checked against GitHub.
const checkEvery = 24 * time.Hour

// missRefreshEvery bounds how often a repository no token reaches makes
// every token's repository list refresh.
const missRefreshEvery = time.Minute

// NoTokenError is returned for a repository no GitHub token reaches.
type NoTokenError struct{ Owner string }

func (e *NoTokenError) Error() string {
	return fmt.Sprintf("no GitHub token reaches %s — add one in Settings", e.Owner)
}

// Tokens holds the GitHub tokens (ADR 0009) and routes every GitHub call
// to the token that reaches the call's repository. Tokens never leave it:
// not to the API, not to a run.
type Tokens struct {
	St                         *store.Store
	APIURL, GraphQLURL, GitURL string
	Notifier                   orchestrator.Notifier
	Log                        *slog.Logger
	// Now is the clock; nil means time.Now.
	Now func() time.Time

	refreshMu sync.Mutex // one refresh of the token list at a time
	mu        sync.Mutex
	lastMiss  time.Time
}

var _ orchestrator.GitHub = (*Tokens)(nil)

func (t *Tokens) now() time.Time {
	if t.Now != nil {
		return t.Now().UTC()
	}
	return time.Now().UTC()
}

func (t *Tokens) client(secret string) *GitHub {
	c := github.New(t.APIURL, secret)
	c.GraphQLURL = t.GraphQLURL
	return &GitHub{C: c, G: &github.Git{BaseURL: t.GitURL, Token: secret}}
}

func ownerOf(repo string) string {
	owner, _, _ := strings.Cut(repo, "/")
	return owner
}

// reaches reports whether tok lists repo, or is the token of repo's owner.
func reaches(tok domain.GitHubToken, repo string) (listed, owner bool) {
	o := ownerOf(repo)
	for _, r := range tok.Repos {
		if strings.EqualFold(r, repo) {
			return true, true
		}
		if strings.EqualFold(ownerOf(r), o) {
			owner = true
		}
	}
	return false, owner || strings.EqualFold(tok.Owner, o)
}

// candidates orders the tokens that may reach repo, best first: working
// tokens that list it, working tokens of its owner (repositories granted
// after the last check), tokens never checked yet, then tokens GitHub
// rejected, in case they work again.
func (t *Tokens) candidates(ctx context.Context, repo string) ([]domain.GitHubToken, error) {
	toks, err := t.St.GitHubTokens(ctx)
	if err != nil {
		return nil, err
	}
	tiers := make([][]domain.GitHubToken, 5)
	for _, tok := range toks {
		listed, owner := reaches(tok, repo)
		switch {
		case tok.Broken && listed:
			tiers[3] = append(tiers[3], tok)
		case tok.Broken && owner:
			tiers[4] = append(tiers[4], tok)
		case tok.Broken:
		case listed:
			tiers[0] = append(tiers[0], tok)
		case owner:
			tiers[1] = append(tiers[1], tok)
		case tok.CheckedAt == nil:
			tiers[2] = append(tiers[2], tok)
		}
	}
	var out []domain.GitHubToken
	for _, tier := range tiers {
		out = append(out, tier...)
	}
	return out, nil
}

// Do runs f with the GitHub client of the token that reaches repo. A token
// GitHub rejects is marked not working and the next candidate is tried.
func (t *Tokens) Do(ctx context.Context, repo string, f func(*GitHub) error) error {
	cands, err := t.candidates(ctx, repo)
	if err != nil {
		return err
	}
	if len(cands) > 1 {
		// No token lists repo: the one that reaches it may list it under a
		// new name its owner gave it.
		if listed, _ := reaches(cands[0], repo); !listed {
			if name, err := t.RepoName(ctx, repo); err == nil && name != repo {
				return t.Do(ctx, name, f)
			}
		}
	}
	if len(cands) == 0 && t.missRefresh() {
		t.RefreshAll(ctx)
		if cands, err = t.candidates(ctx, repo); err != nil {
			return err
		}
	}
	if len(cands) == 0 {
		return &NoTokenError{Owner: ownerOf(repo)}
	}
	var last error
	for _, tok := range cands {
		secret, err := t.St.GitHubTokenSecret(ctx, tok.ID)
		if errors.Is(err, store.ErrNotFound) {
			continue // removed meanwhile
		}
		if err != nil {
			return err
		}
		err = f(t.client(secret))
		if !github.IsUnauthorized(err) {
			if err == nil && tok.Broken {
				t.markWorking(ctx, tok.ID)
			}
			return err
		}
		t.markBroken(ctx, tok.ID, err)
		last = err
	}
	if last == nil {
		return &NoTokenError{Owner: ownerOf(repo)}
	}
	return fmt.Errorf("GitHub rejects every token that reaches %s — add a new one in Settings: %w", ownerOf(repo), last)
}

// missRefresh reports whether a miss may refresh the token lists now.
func (t *Tokens) missRefresh() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if now := t.now(); now.Sub(t.lastMiss) >= missRefreshEvery {
		t.lastMiss = now
		return true
	}
	return false
}

// rejected is the reason shown for a token GitHub refuses.
func rejected(err error) string {
	var ae *github.APIError
	if errors.As(err, &ae) && ae.Message != "" {
		return "GitHub rejected the token: " + ae.Message
	}
	return "GitHub rejected the token (revoked or expired)"
}

func (t *Tokens) markBroken(ctx context.Context, id int64, cause error) {
	tok, err := t.St.GitHubToken(ctx, id)
	if err != nil {
		return
	}
	was := tok.Broken
	now := t.now()
	tok.Broken, tok.Error, tok.CheckedAt = true, rejected(cause), &now
	if err := t.St.UpdateGitHubToken(ctx, tok); err != nil {
		t.Log.Warn("github token", "id", id, "err", err)
		return
	}
	if !was {
		t.Log.Warn("github token not working", "label", tok.Label, "owner", tok.Owner)
		t.notify(ctx, tok, "GitHub token not working",
			fmt.Sprintf("%s is rejected by GitHub (revoked or expired). Add a new token in Settings.", tokenName(tok)))
	}
}

func (t *Tokens) markWorking(ctx context.Context, id int64) {
	tok, err := t.St.GitHubToken(ctx, id)
	if err != nil || !tok.Broken {
		return
	}
	tok.Broken, tok.Error = false, ""
	_ = t.St.UpdateGitHubToken(ctx, tok)
}

func tokenName(tok domain.GitHubToken) string {
	if tok.Owner == "" || strings.EqualFold(tok.Label, tok.Owner) {
		return "The GitHub token “" + tok.Label + "”"
	}
	return "The GitHub token “" + tok.Label + "” (" + tok.Owner + ")"
}

// notify links to Settings; the token's id in the link keeps one token's
// notification from replacing another's on the device (the tag is the URL).
func (t *Tokens) notify(ctx context.Context, tok domain.GitHubToken, title, body string) {
	if t.Notifier != nil {
		t.Notifier.Notify(ctx, domain.NotifyToken, title, body, fmt.Sprintf("/#/settings/%d", tok.ID))
	}
}

// mainOwner is the owner most of repos belong to (a fine-grained token has
// exactly one).
func mainOwner(repos []string) string {
	n := map[string]int{}
	best := ""
	for _, r := range repos {
		o := ownerOf(r)
		n[o]++
		if best == "" || n[o] > n[best] || (n[o] == n[best] && o < best) {
			best = o
		}
	}
	return best
}

// refresh asks GitHub about one token and records the answer, then warns
// when it expires soon. It returns the token as recorded.
func (t *Tokens) refresh(ctx context.Context, tok domain.GitHubToken) (domain.GitHubToken, error) {
	secret, err := t.St.GitHubTokenSecret(ctx, tok.ID)
	if err != nil {
		return tok, err
	}
	info, err := t.client(secret).C.TokenInfo(ctx)
	if github.IsUnauthorized(err) {
		t.markBroken(ctx, tok.ID, err)
		return tok, err
	}
	if err != nil {
		return tok, err
	}
	t.record(&tok, info)
	t.warnExpiry(ctx, &tok)
	return tok, t.St.UpdateGitHubToken(ctx, tok)
}

// record copies what GitHub said into tok, marking it working.
func (t *Tokens) record(tok *domain.GitHubToken, info github.TokenInfo) {
	now := t.now()
	tok.Repos, tok.Owner, tok.ExpiresAt = info.Repos, mainOwner(info.Repos), info.ExpiresAt
	tok.Broken, tok.Error, tok.CheckedAt = false, "", &now
	if tok.Repos == nil {
		tok.Repos = []string{}
	}
}

// warnExpiry sends one notification per expiry date once a token expires
// within expiryWarning; the caller stores tok.
func (t *Tokens) warnExpiry(ctx context.Context, tok *domain.GitHubToken) {
	exp := tok.ExpiresAt
	now := t.now()
	if exp == nil || exp.Before(now) || exp.Sub(now) > expiryWarning {
		return
	}
	if tok.ExpiryWarned != nil && tok.ExpiryWarned.Equal(*exp) {
		return
	}
	warned := *exp
	tok.ExpiryWarned = &warned
	t.notify(ctx, *tok, "GitHub token expires soon",
		fmt.Sprintf("%s expires on %s. Create a new one and add it in Settings.", tokenName(*tok), exp.Format("2006-01-02")))
}

// RefreshAll checks every token against GitHub; failures are logged.
func (t *Tokens) RefreshAll(ctx context.Context) {
	t.refreshMu.Lock()
	defer t.refreshMu.Unlock()
	toks, err := t.St.GitHubTokens(ctx)
	if err != nil {
		t.Log.Warn("github tokens", "err", err)
		return
	}
	for _, tok := range toks {
		if _, err := t.refresh(ctx, tok); err != nil && !github.IsUnauthorized(err) {
			t.Log.Warn("github token check", "label", tok.Label, "err", err)
		}
	}
}

// Run checks every token now and then daily, until ctx ends.
func (t *Tokens) Run(ctx context.Context) {
	tick := time.NewTicker(checkEvery)
	defer tick.Stop()
	for {
		t.RefreshAll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Import stores the token of the githubTokenFile setting, once, so
// deployments from before tokens lived in the app keep working.
func (t *Tokens) Import(ctx context.Context, path string) error {
	secret, err := config.ReadSecret(path)
	if errors.Is(err, fs.ErrNotExist) {
		t.Log.Warn("githubTokenFile is missing; add GitHub tokens in Settings", "file", path)
		return nil
	}
	if err != nil || secret == "" {
		return err
	}
	// A token removed in Settings after its import stays removed.
	hash := store.TokenHash(secret)
	if done, _, err := t.St.Setting(ctx, settingImported); err != nil || done == hash {
		return err
	}
	_, err = t.St.CreateGitHubToken(ctx, domain.GitHubToken{Label: "githubTokenFile"}, secret)
	if err != nil && !errors.Is(err, store.ErrDuplicate) {
		return err
	}
	if err == nil {
		t.Log.Info("imported the githubTokenFile token")
	}
	return t.St.SetSetting(ctx, settingImported, hash)
}

// settingImported holds the hash of the githubTokenFile token last imported.
const settingImported = "github_token_file_imported"

// List implements api.GitHubTokens.
func (t *Tokens) List(ctx context.Context) ([]domain.GitHubToken, error) {
	return t.St.GitHubTokens(ctx)
}

// Add implements api.GitHubTokens: the token is checked against GitHub and
// stored only when GitHub accepts it and it reaches a repository.
func (t *Tokens) Add(ctx context.Context, label, secret string) (domain.GitHubToken, error) {
	secret, label = strings.TrimSpace(secret), strings.TrimSpace(label)
	if secret == "" {
		return domain.GitHubToken{}, fmt.Errorf("%w: paste a fine-grained GitHub token", orchestrator.ErrInvalid)
	}
	info, err := t.client(secret).C.TokenInfo(ctx)
	if github.IsUnauthorized(err) {
		return domain.GitHubToken{}, fmt.Errorf("%w: %s; nothing was stored", orchestrator.ErrInvalid, rejected(err))
	}
	if err != nil {
		return domain.GitHubToken{}, fmt.Errorf("cannot check the token with GitHub: %w", err)
	}
	if len(info.Repos) == 0 {
		return domain.GitHubToken{}, fmt.Errorf("%w: the token reaches no repositories; give it access to them on GitHub", orchestrator.ErrInvalid)
	}
	tok := domain.GitHubToken{Label: label}
	t.record(&tok, info)
	if tok.Label == "" {
		tok.Label = tok.Owner
	}
	tok, err = t.St.CreateGitHubToken(ctx, tok, secret)
	if errors.Is(err, store.ErrDuplicate) {
		return tok, fmt.Errorf("%w: this token is already added", orchestrator.ErrInvalid)
	}
	if err != nil {
		return tok, err
	}
	t.warnExpiry(ctx, &tok)
	if tok.ExpiryWarned != nil {
		err = t.St.UpdateGitHubToken(ctx, tok)
	}
	return tok, err
}

// Remove implements api.GitHubTokens.
func (t *Tokens) Remove(ctx context.Context, id int64) error {
	if _, err := t.St.GitHubToken(ctx, id); err != nil {
		return err
	}
	return t.St.DeleteGitHubToken(ctx, id)
}

// Repos implements api.GitHubTokens: every repository any token reaches,
// freshly read from GitHub, grouped by owner, with the ones already on the
// board marked.
func (t *Tokens) Repos(ctx context.Context) ([]domain.GitHubRepoGroup, error) {
	t.RefreshAll(ctx)
	toks, err := t.St.GitHubTokens(ctx)
	if err != nil {
		return nil, err
	}
	projects, err := t.St.Projects(ctx)
	if err != nil {
		return nil, err
	}
	onBoard := map[string]int64{}
	for _, p := range projects {
		onBoard[strings.ToLower(p.Repo)] = p.ID
	}
	seen := map[string]bool{}
	groups := map[string]*domain.GitHubRepoGroup{}
	for _, tok := range toks {
		if tok.Broken {
			continue
		}
		for _, r := range tok.Repos {
			key := strings.ToLower(r)
			if seen[key] {
				continue
			}
			seen[key] = true
			o := ownerOf(r)
			g := groups[strings.ToLower(o)]
			if g == nil {
				g = &domain.GitHubRepoGroup{Owner: o}
				groups[strings.ToLower(o)] = g
			}
			g.Repos = append(g.Repos, domain.GitHubRepo{Repo: r, ProjectID: onBoard[key]})
		}
	}
	out := make([]domain.GitHubRepoGroup, 0, len(groups))
	for _, g := range groups {
		sort.Slice(g.Repos, func(i, j int) bool { return strings.ToLower(g.Repos[i].Repo) < strings.ToLower(g.Repos[j].Repo) })
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Owner) < strings.ToLower(out[j].Owner) })
	return out, nil
}

// RepoName implements orchestrator.GitHub. It asks with every token that may
// reach repo until one does: once the lists were read after a rename, none
// has the old name. In a list from before it, the new name takes the old
// one's place, so the token that reaches the repository serves both names.
func (t *Tokens) RepoName(ctx context.Context, repo string) (string, error) {
	cands, err := t.candidates(ctx, repo)
	if err != nil {
		return "", err
	}
	err = &NoTokenError{Owner: ownerOf(repo)}
	for _, tok := range cands {
		var secret, name string
		if secret, err = t.St.GitHubTokenSecret(ctx, tok.ID); err != nil {
			continue
		}
		if name, err = t.client(secret).RepoName(ctx, repo); err == nil {
			return name, t.relist(ctx, repo, name)
		}
	}
	return "", err
}

// relist puts a repository's new name in the place of its old one in the
// tokens' lists.
func (t *Tokens) relist(ctx context.Context, old, name string) error {
	if name == old {
		return nil
	}
	toks, err := t.St.GitHubTokens(ctx)
	if err != nil {
		return err
	}
	for _, tok := range toks {
		i := slices.IndexFunc(tok.Repos, func(r string) bool { return strings.EqualFold(r, old) })
		if i < 0 {
			continue
		}
		tok.Repos[i] = name
		if err := t.St.UpdateGitHubToken(ctx, tok); err != nil {
			return err
		}
	}
	return nil
}

// The orchestrator.GitHub methods, each with the token of its repository.

// DefaultBranch implements orchestrator.GitHub.
func (t *Tokens) DefaultBranch(ctx context.Context, repo string) (b string, err error) {
	err = t.Do(ctx, repo, func(g *GitHub) (err error) { b, err = g.DefaultBranch(ctx, repo); return })
	return
}

// CreateIssue implements orchestrator.GitHub.
func (t *Tokens) CreateIssue(ctx context.Context, repo, title, body string) (n int, err error) {
	err = t.Do(ctx, repo, func(g *GitHub) (err error) { n, err = g.CreateIssue(ctx, repo, title, body); return })
	return
}

// UpdateIssueBody implements orchestrator.GitHub.
func (t *Tokens) UpdateIssueBody(ctx context.Context, repo string, number int, body string) error {
	return t.Do(ctx, repo, func(g *GitHub) error { return g.UpdateIssueBody(ctx, repo, number, body) })
}

// UpdateIssue implements orchestrator.GitHub.
func (t *Tokens) UpdateIssue(ctx context.Context, repo string, number int, title, body string) error {
	return t.Do(ctx, repo, func(g *GitHub) error { return g.UpdateIssue(ctx, repo, number, title, body) })
}

// SetIssueState implements orchestrator.GitHub.
func (t *Tokens) SetIssueState(ctx context.Context, repo string, number int, state, reason string) error {
	return t.Do(ctx, repo, func(g *GitHub) error { return g.SetIssueState(ctx, repo, number, state, reason) })
}

// UpsertComment implements orchestrator.GitHub.
func (t *Tokens) UpsertComment(ctx context.Context, repo string, number int, marker, body string) error {
	return t.Do(ctx, repo, func(g *GitHub) error { return g.UpsertComment(ctx, repo, number, marker, body) })
}

// CreatePull implements orchestrator.GitHub.
func (t *Tokens) CreatePull(ctx context.Context, repo, head, base, title, body string, draft bool) (n int, url string, err error) {
	err = t.Do(ctx, repo, func(g *GitHub) (err error) {
		n, url, err = g.CreatePull(ctx, repo, head, base, title, body, draft)
		return
	})
	return
}

// UpdatePullBody implements orchestrator.GitHub.
func (t *Tokens) UpdatePullBody(ctx context.Context, repo string, number int, body string) error {
	return t.Do(ctx, repo, func(g *GitHub) error { return g.UpdatePullBody(ctx, repo, number, body) })
}

// MarkReady implements orchestrator.GitHub.
func (t *Tokens) MarkReady(ctx context.Context, repo string, number int) error {
	return t.Do(ctx, repo, func(g *GitHub) error { return g.MarkReady(ctx, repo, number) })
}

// SetPullState implements orchestrator.GitHub.
func (t *Tokens) SetPullState(ctx context.Context, repo string, number int, state string) error {
	return t.Do(ctx, repo, func(g *GitHub) error { return g.SetPullState(ctx, repo, number, state) })
}

// MergePull implements orchestrator.GitHub.
func (t *Tokens) MergePull(ctx context.Context, repo string, number int, method, headSHA string) error {
	return t.Do(ctx, repo, func(g *GitHub) error { return g.MergePull(ctx, repo, number, method, headSHA) })
}

// ListPulls implements orchestrator.GitHub.
func (t *Tokens) ListPulls(ctx context.Context, repo string) (ps []orchestrator.PullState, err error) {
	err = t.Do(ctx, repo, func(g *GitHub) (err error) { ps, err = g.ListPulls(ctx, repo); return })
	return
}

// Pull implements orchestrator.GitHub.
func (t *Tokens) Pull(ctx context.Context, repo string, number int) (p orchestrator.PullState, err error) {
	err = t.Do(ctx, repo, func(g *GitHub) (err error) { p, err = g.Pull(ctx, repo, number); return })
	return
}

// FailedLogs implements orchestrator.GitHub.
func (t *Tokens) FailedLogs(ctx context.Context, repo string, c orchestrator.Check) (s string, err error) {
	err = t.Do(ctx, repo, func(g *GitHub) (err error) { s, err = g.FailedLogs(ctx, repo, c); return })
	return
}

// Workflows implements orchestrator.GitHub.
func (t *Tokens) Workflows(ctx context.Context, repo string) (ws []orchestrator.Workflow, err error) {
	err = t.Do(ctx, repo, func(g *GitHub) (err error) { ws, err = g.Workflows(ctx, repo); return })
	return
}

// WorkflowRuns implements orchestrator.GitHub.
func (t *Tokens) WorkflowRuns(ctx context.Context, repo string, workflowID int64, branch, event string, n int) (rs []orchestrator.WorkflowRun, err error) {
	err = t.Do(ctx, repo, func(g *GitHub) (err error) { rs, err = g.WorkflowRuns(ctx, repo, workflowID, branch, event, n); return })
	return
}

// RunJobs implements orchestrator.GitHub.
func (t *Tokens) RunJobs(ctx context.Context, repo string, runID int64) (js []orchestrator.WorkflowJob, err error) {
	err = t.Do(ctx, repo, func(g *GitHub) (err error) { js, err = g.RunJobs(ctx, repo, runID); return })
	return
}

// Clone implements orchestrator.GitHub.
func (t *Tokens) Clone(ctx context.Context, repo, dir string) error {
	return t.Do(ctx, repo, func(g *GitHub) error { return g.Clone(ctx, repo, dir) })
}

// Fetch implements orchestrator.GitHub.
func (t *Tokens) Fetch(ctx context.Context, repo, dir string) error {
	return t.Do(ctx, repo, func(g *GitHub) error { return g.Fetch(ctx, repo, dir) })
}

// Push implements orchestrator.GitHub.
func (t *Tokens) Push(ctx context.Context, repo, dir, branch string) error {
	return t.Do(ctx, repo, func(g *GitHub) error { return g.Push(ctx, repo, dir, branch) })
}
