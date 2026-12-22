package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/s1n7ax/remote-agent/internal/domain"
)

// newProject is New project: it creates a GitHub repository and puts it on
// the board as a project, then says what is left to set up on GitHub.
func (s *Server) newProject(w http.ResponseWriter, r *http.Request) error {
	var in domain.NewProject
	if err := decode(r, &in); err != nil {
		return err
	}
	in.Owner, in.Name, in.Description = strings.TrimSpace(in.Owner), strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)
	if in.Owner == "" || strings.ContainsAny(in.Owner, "/ ") {
		return badRequest("pick the owner of the new repository")
	}
	if in.Name == "" {
		return badRequest("type a name for the new repository")
	}
	if in.Agent == "" {
		in.Agent = domain.AgentClaude
	}
	// Once GitHub has the repository it must reach the board, even when the
	// phone drops the request meanwhile.
	ctx := context.WithoutCancel(r.Context())
	private := in.Private == nil || *in.Private
	repo, err := s.Tokens.CreateRepo(ctx, in.Owner, in.Name, in.Description, private)
	if err != nil {
		return err
	}
	_, name, _ := strings.Cut(repo.Repo, "/")
	p, err := s.Store.CreateProject(ctx, domain.Project{Name: name, Repo: repo.Repo, DefaultBranch: repo.DefaultBranch,
		Agent: in.Agent, Model: in.Model, Effort: in.Effort})
	if err != nil {
		return fmt.Errorf("GitHub created %s, but the app could not put it on the board; add it with Add project: %w", repo.Repo, err)
	}
	return created(w, domain.NewProjectResult{Project: p, ToDo: setupSteps(repo)})
}

// setupSteps lists what is left to set up on GitHub for a repository New
// project created: the token's access when it does not reach it, and the
// settings docs/deploy.md asks of every project repository, except the ones
// GitHub already sets on a new repository. They are not read back: that
// would need the Administration permission, which New project does without.
func setupSteps(repo domain.CreatedRepo) []domain.SetupStep {
	site, page := githubSite(repo)
	var out []domain.SetupStep
	if !repo.Reaches {
		out = append(out, domain.SetupStep{
			Title: "Give the token access to the repository",
			Detail: fmt.Sprintf("The GitHub token “%s” does not reach %s, so this project's tickets cannot start yet. "+
				"On GitHub, add the repository to the token's repository access.", repo.Token, repo.Repo),
			URL: site + "/settings/personal-access-tokens",
		})
	}
	detail := "Require a pull request before merging, and do not let the Actions bot bypass the rule."
	if repo.Private {
		detail += " Protected branches on a private repository need GitHub Pro or Team."
	}
	out = append(out, domain.SetupStep{Title: "Protect the default branch", Detail: detail, URL: page + "/settings/branches"})
	// A repository in a personal account starts with a read-only Actions
	// token that cannot create or approve pull requests; one in an
	// organization takes the organization's setting.
	if repo.Org {
		out = append(out, domain.SetupStep{
			Title: "Check that the Actions token is read-only",
			Detail: "Under Workflow permissions, choose “Read repository contents”, and leave " +
				"“Allow GitHub Actions to create and approve pull requests” off. A new repository takes its organization's setting.",
			URL: page + "/settings/actions",
		})
	}
	return out
}

// githubSite is the GitHub site the repository is on, and the repository's
// page there, from the address GitHub gave for it.
func githubSite(repo domain.CreatedRepo) (site, page string) {
	if s, ok := strings.CutSuffix(repo.HTMLURL, "/"+repo.Repo); ok && s != "" {
		return s, repo.HTMLURL
	}
	return "https://github.com", "https://github.com/" + repo.Repo
}
