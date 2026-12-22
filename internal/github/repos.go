package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// MergeMethod is how a pull request is merged.
type MergeMethod string

const (
	MergeSquash MergeMethod = "squash"
	MergeMerge  MergeMethod = "merge"
	MergeRebase MergeMethod = "rebase"
)

// Repo is the part of a repository the app needs.
type Repo struct {
	FullName         string `json:"full_name"`
	DefaultBranch    string `json:"default_branch"`
	Private          bool   `json:"private"`
	HTMLURL          string `json:"html_url"`
	AllowSquashMerge bool   `json:"allow_squash_merge"`
	AllowMergeCommit bool   `json:"allow_merge_commit"`
	AllowRebaseMerge bool   `json:"allow_rebase_merge"`
}

// MergeMethods lists the allowed merge methods, preferring squash, then
// merge, then rebase.
func (r Repo) MergeMethods() []MergeMethod {
	var out []MergeMethod
	if r.AllowSquashMerge {
		out = append(out, MergeSquash)
	}
	if r.AllowMergeCommit {
		out = append(out, MergeMerge)
	}
	if r.AllowRebaseMerge {
		out = append(out, MergeRebase)
	}
	return out
}

// GetRepo fetches repo ("owner/name").
func (c *Client) GetRepo(ctx context.Context, repo string) (Repo, error) {
	p, err := repoPath(repo)
	if err != nil {
		return Repo{}, err
	}
	var r Repo
	if _, err := c.do(ctx, http.MethodGet, p, nil, &r); err != nil {
		return Repo{}, fmt.Errorf("get repo %s: %w", repo, err)
	}
	return r, nil
}

// NewRepo is a repository to create.
type NewRepo struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Private     bool   `json:"private"`
	// AutoInit makes GitHub's first commit, a README, so the repository
	// has a default branch to branch from.
	AutoInit bool `json:"auto_init"`
}

// CreateRepo creates r under the token's own account (POST /user/repos),
// or under the organization org when it is not empty
// (POST /orgs/{org}/repos).
func (c *Client) CreateRepo(ctx context.Context, org string, r NewRepo) (Repo, error) {
	path := "/user/repos"
	if org != "" {
		if strings.Contains(org, "/") {
			return Repo{}, fmt.Errorf("github: organization %q is not a name", org)
		}
		path = "/orgs/" + url.PathEscape(org) + "/repos"
	}
	var out Repo
	if _, err := c.do(ctx, http.MethodPost, path, r, &out); err != nil {
		return Repo{}, fmt.Errorf("create repository %s: %w", r.Name, err)
	}
	return out, nil
}

// Login is the login of the account the token acts for (GET /user); a
// fine-grained token needs no permission for it.
func (c *Client) Login(ctx context.Context) (string, error) {
	var u struct {
		Login string `json:"login"`
	}
	if _, err := c.do(ctx, http.MethodGet, "/user", nil, &u); err != nil {
		return "", fmt.Errorf("read the token's account: %w", err)
	}
	return u.Login, nil
}

// TokenInfo is what GitHub tells about the token a client uses.
type TokenInfo struct {
	// Repos are the repositories ("owner/name") the token reaches.
	Repos []string
	// ExpiresAt is the token's expiry; nil when it never expires.
	ExpiresAt *time.Time
}

// expiryHeader carries a token's expiry on every response to it.
const expiryHeader = "GitHub-Authentication-Token-Expiration"

// parseExpiry reads expiryHeader ("2026-12-31 08:15:23 UTC"); ok is false
// when it is absent or unreadable.
func parseExpiry(v string) (time.Time, bool) {
	v = strings.TrimSpace(v)
	for _, layout := range []string{"2006-01-02 15:04:05 MST", "2006-01-02 15:04:05 -0700", time.RFC3339} {
		if t, err := time.Parse(layout, v); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// TokenInfo lists the repositories the client's token reaches (for a
// fine-grained token, exactly the ones it was granted) and its expiry.
func (c *Client) TokenInfo(ctx context.Context) (TokenInfo, error) {
	var info TokenInfo
	path := "/user/repos?per_page=100&sort=full_name"
	for i := 0; path != "" && i < maxPages; i++ {
		target, err := c.resolve(path)
		if err != nil {
			return info, err
		}
		req, err := c.newRequest(ctx, http.MethodGet, target, nil)
		if err != nil {
			return info, err
		}
		resp, err := c.send(req)
		if err != nil {
			return info, fmt.Errorf("list token repositories: %w", err)
		}
		if t, ok := parseExpiry(resp.Header.Get(expiryHeader)); ok && i == 0 {
			info.ExpiresAt = &t
		}
		var page []Repo
		err = json.NewDecoder(resp.Body).Decode(&page)
		_ = resp.Body.Close()
		if err != nil {
			return info, fmt.Errorf("github: decode GET /user/repos: %w", err)
		}
		for _, r := range page {
			info.Repos = append(info.Repos, r.FullName)
		}
		path = nextLink(resp.Header.Get("Link"))
	}
	return info, nil
}

// IsUnauthorized reports whether err is GitHub refusing the token itself
// (401: revoked, expired or malformed), from the REST API or from git.
func IsUnauthorized(err error) bool {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.StatusCode == http.StatusUnauthorized
	}
	if err == nil {
		return false
	}
	// git sees a 401, finds no other credentials, and gives up with one
	// of these.
	msg := err.Error()
	for _, s := range []string{"The requested URL returned error: 401", "Authentication failed", "could not read Username"} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}
