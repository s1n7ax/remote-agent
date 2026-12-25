// Package api serves Sprintmind's HTTP JSON API, the live event stream and
// the embedded SPA.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/s1n7ax/sprintmind/internal/addedmcp"
	"github.com/s1n7ax/sprintmind/internal/chatgpt"
	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/orchestrator"
	"github.com/s1n7ax/sprintmind/internal/skills"
	"github.com/s1n7ax/sprintmind/internal/store"
	"github.com/s1n7ax/sprintmind/internal/sysstat"
)

// Push is the push-notification side the API needs.
type Push interface {
	PublicKey() string
	Subscribe(ctx context.Context, subscription json.RawMessage) error
	Prefs(ctx context.Context) (map[string]bool, error)
	SetPrefs(ctx context.Context, prefs map[string]bool) error
	Test(ctx context.Context) error
}

// GitHubTokens manages the GitHub tokens; secrets never come back out.
type GitHubTokens interface {
	List(ctx context.Context) ([]domain.GitHubToken, error)
	// Add checks the token with GitHub and stores it.
	Add(ctx context.Context, label, token string) (domain.GitHubToken, error)
	Remove(ctx context.Context, id int64) error
	// Repos lists every repository any token reaches, grouped by owner.
	Repos(ctx context.Context) ([]domain.GitHubRepoGroup, error)
	// CreateRepo creates a repository, with a README commit, under owner
	// with a token of owner's (New project).
	CreateRepo(ctx context.Context, owner, name, description string, private bool) (domain.CreatedRepo, error)
}

// Server holds the API's dependencies.
type Server struct {
	Orch   *orchestrator.Orchestrator
	Store  *store.Store
	GitHub orchestrator.GitHub
	Tokens GitHubTokens
	Skills *skills.Manager
	// MCP keeps the MCP servers added in Settings.
	MCP   *addedmcp.Manager
	Bench *skills.Bench
	Push  Push
	// ChatGPT signs ChatGPT accounts in.
	ChatGPT *chatgpt.Service
	Auth    *Auth
	SPA     fs.FS // the built frontend (index.html at its root)
	Log     *slog.Logger
	Version string
	// OpenRouterConfigured reports whether an OpenRouter key is set.
	OpenRouterConfigured func() bool
	// RunTimeoutMinutes reads the default run time limit.
	RunTimeoutMinutes func() int
	// System reads the server's latest CPU, RAM and disk sample; nil means
	// every value is unavailable.
	System func() sysstat.Sample
}

// Handler returns the HTTP handler.
func (s *Server) Handler() http.Handler {
	if s.Log == nil {
		s.Log = slog.Default()
	}
	mux := http.NewServeMux()
	h := func(pattern string, f func(w http.ResponseWriter, r *http.Request) error) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if err := f(w, r); err != nil {
				s.writeError(w, r, err)
			}
		})
	}

	mux.HandleFunc("GET /healthz", s.health)
	h("POST /api/login", s.login)
	h("POST /api/logout", s.logout)
	h("GET /api/idle", s.idle)
	h("POST /api/drain", s.drain)
	h("GET /api/state", s.state)
	mux.HandleFunc("GET /api/events", s.events)

	h("GET /api/projects", s.listProjects)
	h("POST /api/projects", s.createProject)
	h("PATCH /api/projects/{id}", s.patchProject)
	h("DELETE /api/projects/{id}", s.deleteProject)
	h("GET /api/projects/{id}/delete-summary", s.deleteSummary)
	h("GET /api/projects/{id}/board", s.board)
	h("POST /api/projects/{id}/tickets", s.createTicket)
	h("POST /api/projects/{id}/uploads", s.uploadImage)
	h("GET /api/projects/{id}/github", s.projectGitHub)
	h("GET /api/projects/{id}/ci-watch", s.ciWorkflows)
	h("PUT /api/projects/{id}/ci-watch/workflows/{wid}", s.setCIWorkflow)
	h("POST /api/projects/{id}/pulls/{n}/merge", s.merge)
	h("GET /api/projects/{id}/schedules", s.listSchedules)
	h("POST /api/projects/{id}/schedules", s.createSchedule)
	h("PATCH /api/schedules/{sid}", s.patchSchedule)
	h("DELETE /api/schedules/{sid}", s.deleteSchedule)

	h("GET /api/projects/{id}/manager", s.manager)
	h("POST /api/projects/{id}/manager", s.startConversation)
	h("POST /api/projects/{id}/manager/delete", s.deleteConversations)
	h("GET /api/manager/{cid}", s.conversation)
	h("PATCH /api/manager/{cid}", s.patchConversation)
	h("DELETE /api/manager/{cid}", s.deleteConversation)
	h("POST /api/manager/{cid}/messages", s.askManager)
	h("POST /api/manager/{cid}/stop", s.stopManager)
	h("POST /api/manager/{cid}/drafts/{did}/create", s.createFromDraft)

	h("GET /api/tickets/{id}", s.ticket)
	h("PATCH /api/tickets/{id}", s.patchTicket)
	h("DELETE /api/tickets/{id}", s.deleteTicket)
	h("POST /api/tickets/{id}/images", s.addImage)
	h("DELETE /api/tickets/{id}/images/{n}", s.removeImage)
	h("POST /api/tickets/{id}/start", s.ticketAction("start"))
	h("POST /api/tickets/{id}/retry", s.ticketAction("retry"))
	h("POST /api/tickets/{id}/reverify", s.ticketAction("reverify"))
	h("POST /api/tickets/{id}/pause", s.ticketAction("pause"))
	h("POST /api/tickets/{id}/resume", s.ticketAction("resume"))
	h("POST /api/tickets/{id}/stop", s.ticketAction("stop"))
	h("POST /api/tickets/{id}/continue", s.ticketAction("continue"))
	h("POST /api/tickets/{id}/wont-do", s.wontDo)
	h("POST /api/tickets/{id}/request-changes", s.requestChanges)
	h("POST /api/tickets/{id}/reopen", s.ticketAction("reopen"))
	h("POST /api/tickets/{id}/message", s.message)
	h("POST /api/tickets/{id}/links", s.addLink)
	h("DELETE /api/tickets/{id}/links/{lid}", s.removeLink)
	h("PUT /api/tickets/{id}/rounds/{n}/answers/{qid}", s.answer)
	h("POST /api/tickets/{id}/rounds/{n}/submit", s.submitRound)
	h("POST /api/tickets/{id}/rounds/{n}/rewind", s.rewindRound)
	h("GET /api/tickets/{id}/runs", s.runs)
	h("GET /api/tickets/{id}/runs/{runId}/events", s.runEvents)
	h("POST /api/tickets/{id}/preview", s.startPreview)
	h("DELETE /api/preview", s.stopPreview)
	h("GET /api/artifacts/{aid}", s.artifact)

	h("GET /api/accounts", s.listAccounts)
	h("POST /api/accounts", s.createAccount)
	h("PATCH /api/accounts/{aid}", s.patchAccount)
	h("DELETE /api/accounts/{aid}", s.deleteAccount)
	h("POST /api/accounts/chatgpt/signin", s.beginChatGPTSignIn)
	h("POST /api/accounts/chatgpt/signin/{sid}", s.finishChatGPTSignIn)
	h("GET /api/github/tokens", s.listGitHubTokens)
	h("POST /api/github/tokens", s.addGitHubToken)
	h("DELETE /api/github/tokens/{tid}", s.deleteGitHubToken)
	h("GET /api/github/repos", s.githubRepos)
	h("POST /api/github/repos", s.newProject)
	h("GET /api/mcp/servers", s.listMCPServers)
	h("POST /api/mcp/servers", s.addMCPServer)
	h("PUT /api/mcp/servers/{name}", s.updateMCPServer)
	h("DELETE /api/mcp/servers/{name}", s.deleteMCPServer)
	h("POST /api/mcp/servers/{name}/sign-in", s.signInMCPServer)
	h("GET "+addedmcp.CallbackPath, s.mcpOAuthCallback)
	h("GET /api/settings", s.getSettings)
	h("PUT /api/settings", s.putSettings)

	h("GET /api/skills", s.listSkills)
	h("GET /api/skills/status", s.skillsStatus)
	h("GET /api/skills/{name}/files/{file...}", s.readSkillFile)
	h("PUT /api/skills/{name}/files/{file...}", s.skillsReadOnly)
	h("DELETE /api/skills/{name}", s.skillsReadOnly)
	h("POST /api/skills/{name}/restore", s.skillsReadOnly)
	h("GET /api/skills/imports", s.listImports)
	h("POST /api/skills/imports", s.addImport)
	h("POST /api/skills/imports/check", s.checkImports)
	h("POST /api/skills/imports/{id}/update", s.updateImport)
	h("DELETE /api/skills/imports/{id}", s.removeImport)
	h("GET /api/skills/benchmark", s.benchResults)
	h("POST /api/skills/benchmark", s.startBench)

	h("GET /api/notifications", s.getNotifications)
	h("PUT /api/notifications", s.putNotifications)
	h("POST /api/push/subscribe", s.subscribe)
	h("POST /api/push/test", s.pushTest)

	mux.Handle("/", s.spa())
	return securityHeaders(s.Auth.middleware(mux))
}

// securityHeaders sets conservative headers on every response.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Frame-Options", "DENY")
		// State-changing requests must come from the app itself: a page on
		// another origin cannot set this header without a CORS preflight,
		// which this server never grants.
		if r.Method != http.MethodGet && r.Method != http.MethodHead && strings.HasPrefix(r.URL.Path, "/api/") && !fromApp(r) {
			http.Error(w, `{"error":"missing X-Requested-With header"}`, http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// fromApp reports whether r says that the app's own page or a host script sent
// it. Both the app's name and its old one count: a page that was open while the
// app was updated from the old name still sends that one, and so does the old
// version's auto-deploy script when it lets runs start again after the update.
func fromApp(r *http.Request) bool {
	from := r.Header.Get("X-Requested-With")
	return from == "sprintmind" || from == "remote-agent"
}

// spa serves the frontend, falling back to index.html for client routes.
func (s *Server) spa() http.Handler {
	if s.SPA == nil {
		return http.NotFoundHandler()
	}
	files := http.FileServerFS(s.SPA)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p == "" {
			p = "index.html"
		}
		if _, err := fs.Stat(s.SPA, p); err != nil {
			r.URL.Path = "/"
		}
		if p == "sw.js" || p == "index.html" || r.URL.Path == "/" {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
}

type httpError struct {
	code int
	msg  string
}

func (e httpError) Error() string { return e.msg }

func badRequest(msg string) error { return httpError{http.StatusBadRequest, msg} }

func (s *Server) writeError(w http.ResponseWriter, r *http.Request, err error) {
	code := http.StatusInternalServerError
	var he httpError
	switch {
	case errors.As(err, &he):
		code = he.code
	case errors.Is(err, store.ErrNotFound):
		code = http.StatusNotFound
	case errors.Is(err, orchestrator.ErrInvalid), errors.Is(err, skills.ErrInvalid), errors.Is(err, addedmcp.ErrInvalid), errors.Is(err, chatgpt.ErrInvalid):
		code = http.StatusBadRequest
	case errors.Is(err, orchestrator.ErrNotActive), errors.Is(err, orchestrator.ErrRunEnded), errors.Is(err, orchestrator.ErrNotDelivered), errors.Is(err, orchestrator.ErrBusy), errors.Is(err, orchestrator.ErrStarted):
		code = http.StatusConflict
	case errors.Is(err, orchestrator.ErrDraining):
		code = http.StatusServiceUnavailable
	}
	if code == http.StatusInternalServerError {
		s.Log.Error("api error", "method", r.Method, "path", r.URL.Path, "err", err)
	}
	body := map[string]string{"error": err.Error()}
	if errors.Is(err, orchestrator.ErrRunEnded) {
		body["code"] = "run_ended" // the app offers no Retry for it
	}
	writeJSON(w, code, body)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func ok(w http.ResponseWriter, v any) error {
	writeJSON(w, http.StatusOK, v)
	return nil
}

func created(w http.ResponseWriter, v any) error {
	writeJSON(w, http.StatusCreated, v)
	return nil
}

// setIf sets *dst to *v when a PATCH body carried the field.
func setIf[T any](dst, v *T) {
	if v != nil {
		*dst = *v
	}
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4<<20))
	if err := dec.Decode(v); err != nil {
		return badRequest("invalid JSON body: " + err.Error())
	}
	return nil
}

func pathID(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil {
		return 0, badRequest("bad " + name)
	}
	return id, nil
}
