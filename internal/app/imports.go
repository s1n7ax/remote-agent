package app

import (
	"context"
	"strings"

	"github.com/s1n7ax/remote-agent/internal/github"
	"github.com/s1n7ax/remote-agent/internal/skills"
)

// githubURL is the host imported skills on GitHub come from; tokens are
// sent to it only.
const githubURL = "https://github.com"

// ImportGit reaches the repositories of imported skills (ADR 0014): a
// GitHub repository with the token of its owner when the app has one, and
// anonymously otherwise; any other host always anonymously. The token
// travels as a header scoped to github.com and never leaves the app.
type ImportGit struct{ T *Tokens }

var _ skills.ImportRemote = (*ImportGit)(nil)

// Refs implements skills.ImportRemote.
func (r *ImportGit) Refs(ctx context.Context, url string) (refs map[string]string, head string, err error) {
	err = r.with(ctx, url, func(g *github.Git) error {
		var err error
		refs, head, err = g.Refs(ctx, url)
		return err
	})
	return refs, head, err
}

// FetchCommit implements skills.ImportRemote.
func (r *ImportGit) FetchCommit(ctx context.Context, url, dir, commit string) error {
	return r.with(ctx, url, func(g *github.Git) error { return g.FetchCommit(ctx, url, dir, commit) })
}

// with runs f with each token that may reach url's GitHub repository, then
// without a token; the first success wins, otherwise the anonymous error is
// returned.
func (r *ImportGit) with(ctx context.Context, url string, f func(*github.Git) error) error {
	if rest, ok := strings.CutPrefix(url, githubURL+"/"); ok && r.T != nil {
		repo := strings.TrimSuffix(rest, ".git")
		if cands, err := r.T.candidates(ctx, repo); err == nil {
			for _, tok := range cands {
				if tok.Broken {
					continue
				}
				secret, err := r.T.St.GitHubTokenSecret(ctx, tok.ID)
				if err != nil {
					continue
				}
				if f(&github.Git{BaseURL: githubURL, Token: secret}) == nil {
					return nil
				}
			}
		}
	}
	return f(&github.Git{BaseURL: githubURL})
}
