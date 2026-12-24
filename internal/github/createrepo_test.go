package github

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

// New project creates the repository under the token's own account or under
// an organization, private or public, with a README commit.
func TestCreateRepo(t *testing.T) {
	f, c := newFake(t)
	var got []string
	create := func(owner string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			m := decode(t, r)
			got = append(got, r.URL.Path)
			if m["auto_init"] != true {
				t.Errorf("%s: auto_init = %v; a new repository needs a first commit", r.URL.Path, m["auto_init"])
			}
			w.WriteHeader(http.StatusCreated)
			writeJSON(w, map[string]any{"full_name": owner + "/" + m["name"].(string), "default_branch": "main",
				"private": m["private"], "html_url": "https://github.com/" + owner + "/" + m["name"].(string)})
		}
	}
	f.on("POST /user/repos", create("me"))
	f.on("POST /orgs/Syntxio/repos", create("Syntxio"))

	repo, err := c.CreateRepo(ctx, "", NewRepo{Name: "demo", Description: "d", Private: true, AutoInit: true})
	if err != nil {
		t.Fatal(err)
	}
	if repo.FullName != "me/demo" || repo.DefaultBranch != "main" || !repo.Private || repo.HTMLURL != "https://github.com/me/demo" {
		t.Errorf("repo = %+v", repo)
	}
	repo, err = c.CreateRepo(ctx, "Syntxio", NewRepo{Name: "web", AutoInit: true})
	if err != nil {
		t.Fatal(err)
	}
	if repo.FullName != "Syntxio/web" || repo.Private {
		t.Errorf("org repo = %+v", repo)
	}
	if strings.Join(got, " ") != "/user/repos /orgs/Syntxio/repos" {
		t.Errorf("created at %v", got)
	}
	if _, err := c.CreateRepo(ctx, "a/b", NewRepo{Name: "x"}); err == nil {
		t.Error("an organization with a slash was accepted")
	}
}

// The body GitHub gets: the name, the description, private, auto_init.
func TestCreateRepoBody(t *testing.T) {
	f, c := newFake(t)
	f.on("POST /user/repos", func(w http.ResponseWriter, r *http.Request) {
		m := decode(t, r)
		if m["name"] != "demo" || m["description"] != "notes" || m["private"] != true || m["auto_init"] != true {
			t.Errorf("body = %v", m)
		}
		w.WriteHeader(http.StatusCreated)
		writeJSON(w, map[string]any{"full_name": "me/demo"})
	})
	if _, err := c.CreateRepo(ctx, "", NewRepo{Name: "demo", Description: "notes", Private: true, AutoInit: true}); err != nil {
		t.Fatal(err)
	}
	f.on("POST /user/repos", func(w http.ResponseWriter, r *http.Request) {
		if m := decode(t, r); m["private"] != false {
			t.Errorf("public: private = %v", m["private"])
		}
		w.WriteHeader(http.StatusCreated)
		writeJSON(w, map[string]any{"full_name": "me/pub"})
	})
	if _, err := c.CreateRepo(ctx, "", NewRepo{Name: "pub", AutoInit: true}); err != nil {
		t.Fatal(err)
	}
}

// GitHub's refusals keep what they were about: the "errors" details of a
// validation failure, and the permissions a fine-grained token needs.
func TestAPIErrorDetailsAndPermissions(t *testing.T) {
	f, c := newFake(t)
	f.on("POST /user/repos", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = io.WriteString(w, `{"message":"Repository creation failed.","errors":[{"resource":"Repository","code":"custom","field":"name","message":"name already exists on this account"},"plain",{"field":"name","code":"invalid"}]}`)
	})
	_, err := c.CreateRepo(ctx, "", NewRepo{Name: "demo"})
	var ae *APIError
	if !errors.As(err, &ae) {
		t.Fatalf("err = %v", err)
	}
	if want := "Repository creation failed. (name already exists on this account; plain; name invalid)"; ae.Reason() != want {
		t.Errorf("reason = %q, want %q", ae.Reason(), want)
	}
	if !strings.Contains(err.Error(), "name already exists on this account") {
		t.Errorf("error = %q", err)
	}

	f.on("POST /orgs/o/repos", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Accepted-GitHub-Permissions", "administration=write; repository_creation=write")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"message":"Resource not accessible by personal access token"}`)
	})
	_, err = c.CreateRepo(ctx, "o", NewRepo{Name: "demo"})
	if !errors.As(err, &ae) || ae.StatusCode != http.StatusForbidden || ae.AcceptedPermissions != "administration=write; repository_creation=write" {
		t.Fatalf("err = %#v", err)
	}
	if ae.Reason() != "Resource not accessible by personal access token" {
		t.Errorf("reason = %q", ae.Reason())
	}
}

func TestLogin(t *testing.T) {
	f, c := newFake(t)
	f.json("GET /user", map[string]any{"login": "me", "type": "User"})
	login, err := c.Login(ctx)
	if err != nil || login != "me" {
		t.Fatalf("login = %q, %v", login, err)
	}
}
