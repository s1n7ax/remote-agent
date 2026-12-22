package app

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/s1n7ax/remote-agent/internal/github"
	"github.com/s1n7ax/remote-agent/internal/orchestrator"
)

// New project creates the repository under the chosen owner, with that
// owner's token: the user's own account through POST /user/repos, an
// organization through POST /orgs/{org}/repos, never the other way round.
func TestCreateRepoUnderTheChosenOwner(t *testing.T) {
	f := newFakeGH(t)
	f.addRepo("personal-tok", "me", "notes")
	f.addRepo("org-tok", "Syntxio", "riya-mandiya")
	f.logins["org-tok"] = "me" // an organization's token acts for a person
	f.creators["personal-tok"], f.creators["org-tok"] = true, true
	tk, _ := newTokens(t, f)
	ctx := context.Background()
	for _, s := range []string{"personal-tok", "org-tok"} {
		if _, err := tk.Add(ctx, "", s); err != nil {
			t.Fatal(err)
		}
	}

	got, err := tk.CreateRepo(ctx, "me", "demo", "notes", true)
	if err != nil {
		t.Fatal(err)
	}
	if got.Repo != "me/demo" || got.DefaultBranch != "main" || !got.Private || got.Org || !got.Reaches || got.Token != "me" ||
		got.HTMLURL != "https://github.com/me/demo" {
		t.Errorf("created = %+v", got)
	}
	if !slices.Contains(f.usedBy("personal-tok"), `POST /user/repos demo "notes" private=true init=true`) {
		t.Errorf("personal token calls: %v", f.usedBy("personal-tok"))
	}

	got, err = tk.CreateRepo(ctx, "syntxio", "web", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if got.Repo != "Syntxio/web" || got.Private || !got.Org || !got.Reaches {
		t.Errorf("created = %+v", got)
	}
	if !slices.Contains(f.usedBy("org-tok"), `POST /orgs/syntxio/repos web "" private=false init=true`) {
		t.Errorf("organization token calls: %v", f.usedBy("org-tok"))
	}
	for _, u := range f.usedBy("personal-tok") {
		if strings.Contains(u, "web") {
			t.Errorf("the personal token was used for the organization's repository: %s", u)
		}
	}
	// The token's list was read again: it now holds the new repository.
	toks, err := tk.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, tok := range toks {
		if want := map[string]string{"me": "me/demo", "Syntxio": "Syntxio/web"}[tok.Owner]; !slices.Contains(tok.Repos, want) {
			t.Errorf("%s lists %v, want %s in it", tok.Label, tok.Repos, want)
		}
	}
}

// GitHub's refusals reach the user in GitHub's words, a missing permission
// by its name, and nothing is created.
func TestCreateRepoRefusals(t *testing.T) {
	f := newFakeGH(t)
	f.addRepo("weak-tok", "me", "notes")
	f.addRepo("org-tok", "Syntxio", "web")
	f.creators["org-tok"] = true
	tk, _ := newTokens(t, f)
	ctx := context.Background()
	for _, s := range []string{"weak-tok", "org-tok"} {
		if _, err := tk.Add(ctx, "", s); err != nil {
			t.Fatal(err)
		}
	}

	_, err := tk.CreateRepo(ctx, "nobody", "demo", "", true)
	if !errors.Is(err, orchestrator.ErrInvalid) || !strings.Contains(err.Error(), "no GitHub token reaches nobody — add one in Settings") {
		t.Errorf("no token: err = %v", err)
	}

	_, err = tk.CreateRepo(ctx, "me", "demo", "", true)
	if !errors.Is(err, orchestrator.ErrInvalid) || !strings.Contains(err.Error(), "the GitHub token “me” of me lacks the Repository creation permission") ||
		!strings.Contains(err.Error(), "Resource not accessible by personal access token") || !strings.Contains(err.Error(), "“me”") {
		t.Errorf("no permission: err = %v", err)
	}
	if f.repos["me"][len(f.repos["me"])-1] != "notes" {
		t.Errorf("a refused create made a repository: %v", f.repos["me"])
	}

	_, err = tk.CreateRepo(ctx, "Syntxio", "web", "", true)
	if !errors.Is(err, orchestrator.ErrInvalid) || !strings.Contains(err.Error(), "GitHub refused to create the repository: Repository creation failed. (name already exists on this account)") {
		t.Errorf("name taken: err = %v", err)
	}

	f.revoke("org-tok")
	_, err = tk.CreateRepo(ctx, "Syntxio", "next", "", true)
	if !errors.Is(err, orchestrator.ErrInvalid) || !strings.Contains(err.Error(), "GitHub rejects every token of Syntxio") {
		t.Errorf("revoked: err = %v", err)
	}
	toks, _ := tk.List(ctx)
	for _, tok := range toks {
		if tok.Owner == "Syntxio" && !tok.Broken {
			t.Error("the revoked token is not marked not working")
		}
	}
}

// A token of the owner without the permission is passed over for one with it.
func TestCreateRepoTriesTheOwnersNextToken(t *testing.T) {
	f := newFakeGH(t)
	f.addRepo("weak-tok", "me", "notes")
	f.owners["strong-tok"] = "me"
	f.creators["strong-tok"] = true
	tk, _ := newTokens(t, f)
	ctx := context.Background()
	for _, s := range []string{"weak-tok", "strong-tok"} {
		if _, err := tk.Add(ctx, s, s); err != nil {
			t.Fatal(err)
		}
	}
	got, err := tk.CreateRepo(ctx, "me", "demo", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if got.Repo != "me/demo" || got.Token != "strong-tok" {
		t.Errorf("created = %+v", got)
	}
	if len(f.usedBy("weak-tok")) == 0 {
		t.Error("the first token was never tried")
	}
}

// A token limited to selected repositories may not reach what it created:
// the repository is still created, and the app knows the token misses it.
func TestCreateRepoTokenDoesNotReachIt(t *testing.T) {
	f := newFakeGH(t)
	f.addRepo("sel-tok", "me", "notes")
	f.creators["sel-tok"], f.selected["sel-tok"] = true, true
	tk, _ := newTokens(t, f)
	ctx := context.Background()
	if _, err := tk.Add(ctx, "", "sel-tok"); err != nil {
		t.Fatal(err)
	}
	got, err := tk.CreateRepo(ctx, "me", "demo", "", true)
	if err != nil {
		t.Fatal(err)
	}
	if got.Repo != "me/demo" || got.Reaches {
		t.Errorf("created = %+v; want it created and not reached", got)
	}
}

// Only a refusal about the token's permissions counts as a missing
// permission; a rate limit does not, whatever headers it carries.
func TestLacksPermission(t *testing.T) {
	const accepted = "administration=write; repository_creation=write"
	for _, c := range []struct {
		err  error
		want bool
	}{
		{&github.APIError{StatusCode: http.StatusForbidden, Message: "Resource not accessible by personal access token", AcceptedPermissions: accepted}, true},
		{&github.APIError{StatusCode: http.StatusForbidden, Message: "Resource not accessible by integration"}, true},
		{&github.APIError{StatusCode: http.StatusForbidden, Message: "Forbidden", AcceptedPermissions: accepted}, true},
		{&github.APIError{StatusCode: http.StatusForbidden, Message: "API rate limit exceeded for user ID 1.", AcceptedPermissions: accepted}, false},
		{&github.APIError{StatusCode: http.StatusForbidden, Message: "You have exceeded a secondary rate limit.", AcceptedPermissions: accepted}, false},
		{&github.APIError{StatusCode: http.StatusUnprocessableEntity, Message: "Repository creation failed.", AcceptedPermissions: accepted}, false},
		{errors.New("connection reset"), false},
	} {
		if got := lacksPermission(c.err); got != c.want {
			t.Errorf("lacksPermission(%v) = %v, want %v", c.err, got, c.want)
		}
	}
}

// When GitHub's answer to the create is lost, the user learns that the
// repository may exist, and that Add project puts it on the board.
func TestCreateRepoLostAnswer(t *testing.T) {
	f := newFakeGH(t)
	f.addRepo("tok", "me", "notes")
	f.creators["tok"] = true
	tk, _ := newTokens(t, f)
	ctx := context.Background()
	if _, err := tk.Add(ctx, "", "tok"); err != nil {
		t.Fatal(err)
	}
	_, err := tk.CreateRepo(ctx, "me", "lost-answer", "", true)
	if err == nil || !strings.Contains(err.Error(), "GitHub did not answer whether it created the repository lost-answer") ||
		!strings.Contains(err.Error(), "add it with Add project") {
		t.Errorf("err = %v", err)
	}
}

// Several tokens of the owner without the permission are all named.
func TestCreateRepoNamesEveryTokenLackingIt(t *testing.T) {
	f := newFakeGH(t)
	f.addRepo("a-tok", "me", "notes")
	f.owners["b-tok"] = "me"
	tk, _ := newTokens(t, f)
	ctx := context.Background()
	for _, s := range []string{"a-tok", "b-tok"} {
		if _, err := tk.Add(ctx, s, s); err != nil {
			t.Fatal(err)
		}
	}
	_, err := tk.CreateRepo(ctx, "me", "demo", "", true)
	if err == nil || !strings.Contains(err.Error(), "the GitHub tokens “a-tok”, “b-tok” of me lack the Repository creation permission") {
		t.Errorf("err = %v", err)
	}
}
