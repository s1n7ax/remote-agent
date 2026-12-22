package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/s1n7ax/remote-agent/internal/domain"
	"github.com/s1n7ax/remote-agent/internal/github"
	"github.com/s1n7ax/remote-agent/internal/orchestrator"
	"github.com/s1n7ax/remote-agent/internal/store"
)

// tokenSettingsURL is GitHub's page of the user's fine-grained tokens.
const tokenSettingsURL = "https://github.com/settings/personal-access-tokens"

// ownerTokens orders the tokens of owner for creating a repository there:
// working ones first, then the ones GitHub rejected, in case they work again.
// A token of another owner can never create under this one.
func (t *Tokens) ownerTokens(ctx context.Context, owner string) ([]domain.GitHubToken, error) {
	toks, err := t.St.GitHubTokens(ctx)
	if err != nil {
		return nil, err
	}
	var working, broken []domain.GitHubToken
	for _, tok := range toks {
		switch {
		case !strings.EqualFold(tok.Owner, owner):
		case tok.Broken:
			broken = append(broken, tok)
		default:
			working = append(working, tok)
		}
	}
	return append(working, broken...), nil
}

// lacksPermission reports whether GitHub refused the request because the
// token lacks a permission: a 403 that says the resource is not accessible
// to the token, or that lists the permissions the endpoint takes. A 403 for
// a rate limit is not one, whatever headers it carries.
func lacksPermission(err error) bool {
	var ae *github.APIError
	if !errors.As(err, &ae) || ae.StatusCode != http.StatusForbidden {
		return false
	}
	msg := strings.ToLower(ae.Message)
	if strings.Contains(msg, "rate limit") {
		return false
	}
	return ae.AcceptedPermissions != "" || strings.Contains(msg, "not accessible by")
}

// reason is GitHub's own words for a refusal.
func reason(err error) string {
	var ae *github.APIError
	if errors.As(err, &ae) && ae.Reason() != "" {
		return ae.Reason()
	}
	return err.Error()
}

// CreateRepo implements api.GitHubTokens: it creates a repository under
// owner, with a README commit, using a token of owner's. A token that lacks
// the permission is passed over for the next one; any other refusal (a
// taken name) stops. Afterwards the token's repository list is read again,
// which says whether the token reaches the new repository.
func (t *Tokens) CreateRepo(ctx context.Context, owner, name, description string, private bool) (domain.CreatedRepo, error) {
	cands, err := t.ownerTokens(ctx, owner)
	if err != nil {
		return domain.CreatedRepo{}, err
	}
	if len(cands) == 0 {
		return domain.CreatedRepo{}, fmt.Errorf("%w: %w", orchestrator.ErrInvalid, &NoTokenError{Owner: owner})
	}
	var lacking []string
	var last error
	for _, tok := range cands {
		secret, err := t.St.GitHubTokenSecret(ctx, tok.ID)
		if errors.Is(err, store.ErrNotFound) {
			continue // removed meanwhile
		}
		if err != nil {
			return domain.CreatedRepo{}, err
		}
		c := t.client(secret).C
		// POST /user/repos creates under the account the token acts for, so
		// that account is the owner or the owner is an organization.
		login, err := c.Login(ctx)
		var repo github.Repo
		org := ""
		if err == nil {
			if !strings.EqualFold(login, owner) {
				org = owner
			}
			repo, err = c.CreateRepo(ctx, org, github.NewRepo{Name: name, Description: description, Private: private, AutoInit: true})
			var ae *github.APIError
			if err != nil && !errors.As(err, &ae) {
				// No answer: GitHub may have created it all the same.
				return domain.CreatedRepo{}, fmt.Errorf("GitHub did not answer whether it created the repository %s (%w). "+
					"If it is on GitHub now, add it with Add project; if not, try again", name, err)
			}
		}
		switch {
		case github.IsUnauthorized(err):
			t.markBroken(ctx, tok.ID, err)
			last = err
			continue
		case lacksPermission(err):
			lacking = append(lacking, "“"+tok.Label+"”")
			last = err
			continue
		case err != nil:
			var ae *github.APIError
			if errors.As(err, &ae) {
				return domain.CreatedRepo{}, fmt.Errorf("%w: GitHub refused to create the repository: %s", orchestrator.ErrInvalid, reason(err))
			}
			return domain.CreatedRepo{}, fmt.Errorf("cannot create the repository on GitHub: %w", err)
		}
		return t.created(ctx, tok, repo, org != ""), nil
	}
	switch {
	case len(lacking) > 0:
		who := "the GitHub token " + lacking[0] + " of " + owner + " lacks"
		if len(lacking) > 1 {
			who = "the GitHub tokens " + strings.Join(lacking, ", ") + " of " + owner + " lack"
		}
		return domain.CreatedRepo{}, fmt.Errorf("%w: GitHub refused to create the repository: %s the Repository creation permission. "+
			"Give it Repository creation (read and write) on GitHub, %s; an organization's owner must approve it. GitHub says: %s",
			orchestrator.ErrInvalid, who, tokenSettingsURL, reason(last))
	case last != nil:
		return domain.CreatedRepo{}, fmt.Errorf("%w: GitHub rejects every token of %s — add a new one in Settings: %s", orchestrator.ErrInvalid, owner, reason(last))
	}
	return domain.CreatedRepo{}, fmt.Errorf("%w: %w", orchestrator.ErrInvalid, &NoTokenError{Owner: owner})
}

// created reads tok's repository list again, so the app's routing and the
// Add project list know the new repository, and reports what it learned.
func (t *Tokens) created(ctx context.Context, tok domain.GitHubToken, repo github.Repo, org bool) domain.CreatedRepo {
	out := domain.CreatedRepo{Repo: repo.FullName, DefaultBranch: repo.DefaultBranch, HTMLURL: repo.HTMLURL,
		Private: repo.Private, Org: org, Token: tok.Label}
	if cur, err := t.St.GitHubToken(ctx, tok.ID); err == nil {
		tok = cur
	}
	if err := t.refresh(ctx, tok); err != nil {
		t.Log.Warn("github token check after creating a repository", "label", tok.Label, "repo", repo.FullName, "err", err)
		return out
	}
	cur, err := t.St.GitHubToken(ctx, tok.ID)
	if err != nil {
		return out
	}
	listed, _ := reaches(cur, repo.FullName)
	out.Reaches = listed
	return out
}
