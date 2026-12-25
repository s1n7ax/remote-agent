package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/orchestrator"
	"github.com/s1n7ax/sprintmind/internal/skills"
	"github.com/s1n7ax/sprintmind/internal/store"
	"github.com/s1n7ax/sprintmind/internal/sysstat"
)

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.Store.Ping(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "db unreachable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "version": s.Version})
}

func (s *Server) idle(w http.ResponseWriter, r *http.Request) error {
	return ok(w, map[string]any{"idle": s.Orch.Idle(), "activeRuns": s.Orch.ActiveRuns(), "draining": s.Orch.Draining()})
}

func (s *Server) drain(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Drain bool `json:"drain"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	s.Orch.Drain(in.Drain)
	return s.idle(w, r)
}

// Model choices shown as one-tap chips. The Pi chips here are OpenRouter
// ids; the ChatGPT-plan chips follow them (piModels).
var models = map[domain.AgentKind][]string{
	domain.AgentClaude: {"opus", "sonnet", "haiku", "fable"},
	domain.AgentPi:     {"anthropic/claude-sonnet-latest", "deepseek/deepseek-v4.1-flash", "openai/gpt-5.5", "google/gemini-3-pro"},
}

// chatgptModels are the default ChatGPT-plan chips: OpenAI model ids from
// pi's openai catalog (pi 1.6.0). gpt-5.5 is also an OpenRouter chip, so
// the two platforms show side by side.
var chatgptModels = []string{"gpt-6.2-sol", "gpt-6.2-astra", "gpt-5.5"}

var efforts = map[domain.AgentKind][]string{
	domain.AgentClaude: {"low", "medium", "high", "xhigh", "max"},
	domain.AgentPi:     {"off", "low", "medium", "high", "xhigh"},
}

// SettingPiModels holds a comma-separated override of the pi model chips
// on OpenRouter.
const SettingPiModels = "pi_models"

// SettingChatGPTModels holds a comma-separated override of the pi model
// chips on the ChatGPT plan, as OpenAI model ids.
const SettingChatGPTModels = "chatgpt_models"

// piModels are the Pi chips as model values (domain.PiModel): the
// OpenRouter ids, then the ChatGPT-plan models as "chatgpt/<id>". Each list
// is its setting when set, else the default.
func (s *Server) piModels(ctx context.Context) []string {
	list := func(key string, def []string) []string {
		if v, found, _ := s.Store.Setting(ctx, key); found && strings.TrimSpace(v) != "" {
			return splitList(v)
		}
		return def
	}
	out := slices.Clone(list(SettingPiModels, models[domain.AgentPi]))
	for _, id := range list(SettingChatGPTModels, chatgptModels) {
		out = append(out, domain.ChatGPTModelPrefix+id)
	}
	return out
}

func (s *Server) state(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	projects, err := s.Store.Projects(ctx)
	if err != nil {
		return err
	}
	accounts, err := s.Store.Accounts(ctx)
	if err != nil {
		return err
	}
	settings, err := s.settings(ctx)
	if err != nil {
		return err
	}
	tokens := []domain.GitHubToken{}
	if s.Tokens != nil {
		if tokens, err = s.Tokens.List(ctx); err != nil {
			return err
		}
	}
	m := map[domain.AgentKind][]string{domain.AgentClaude: models[domain.AgentClaude], domain.AgentPi: s.piModels(ctx)}
	waiting, err := waitingOnYou(ctx, s.Store)
	if err != nil {
		return err
	}
	vapid := ""
	if s.Push != nil {
		vapid = s.Push.PublicKey()
	}
	working, err := s.Orch.Working(ctx)
	if err != nil {
		return err
	}
	system := sysstat.Sample{}
	if s.System != nil {
		system = s.System()
	}
	return ok(w, map[string]any{
		"version": s.Version, "projects": projects, "accounts": accounts, "githubTokens": tokens, "settings": settings,
		"models": m, "efforts": efforts, "vapidPublicKey": vapid, "preview": s.Orch.Preview(),
		// Agents listed here see images only with the listed models; every
		// model of an agent not listed sees them.
		"imageModels": map[domain.AgentKind][]string{domain.AgentPi: s.Orch.PiImageModels()},
		"activeRuns":  s.Orch.ActiveRuns(), "draining": s.Orch.Draining(),
		"statuses": domain.Statuses, "notifyEvents": domain.NotifyEvents, "waiting": waiting,
		"system": system, "working": working,
	})
}

// waitingOnYou counts, per project and status, the tickets and jobs waiting
// on the user: the ones the board shows in Needs input, In review and Failed.
// A project or status with none is absent.
func waitingOnYou(ctx context.Context, st *store.Store) (map[int64]map[domain.Status]int, error) {
	ts, err := st.TicketsByStatus(ctx, domain.StatusNeedsInput, domain.StatusInReview, domain.StatusFailed)
	if err != nil {
		return nil, err
	}
	waiting := map[int64]map[domain.Status]int{}
	for _, t := range ts {
		if waiting[t.ProjectID] == nil {
			waiting[t.ProjectID] = map[domain.Status]int{}
		}
		waiting[t.ProjectID][t.Status]++
	}
	return waiting, nil
}

func splitList(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// events streams live updates as server-sent events.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	flusher, okf := w.(http.Flusher)
	if !okf {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	ch, unsub := s.Orch.Bus().Subscribe()
	defer unsub()
	fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case m, open := <-ch:
			if !open {
				return
			}
			raw, err := json.Marshal(m)
			if err != nil {
				continue
			}
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", m.Type, raw)
			flusher.Flush()
		}
	}
}

// --- projects ---

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) error {
	ps, err := s.Store.Projects(r.Context())
	if err != nil {
		return err
	}
	return ok(w, ps)
}

func (s *Server) createProject(w http.ResponseWriter, r *http.Request) error {
	var p domain.Project
	if err := decode(r, &p); err != nil {
		return err
	}
	p.Repo = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(p.Repo), "https://github.com/"), ".git")
	if parts := strings.Split(p.Repo, "/"); len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return badRequest("repo must be owner/name")
	}
	if p.Name == "" {
		p.Name = strings.Split(p.Repo, "/")[1]
	}
	if p.Agent == "" {
		p.Agent = domain.AgentClaude
	}
	if p.DefaultBranch == "" {
		branch, err := s.GitHub.DefaultBranch(r.Context(), p.Repo)
		if err != nil {
			return badRequest("cannot read the repository on GitHub: " + err.Error())
		}
		p.DefaultBranch = branch
	}
	p, err := s.Store.CreateProject(r.Context(), p)
	if err != nil {
		return err
	}
	return created(w, p)
}

// maxCheckHours caps the board check interval at a month.
const maxCheckHours = 31 * 24

// maxRunTimeoutMinutes caps a project's run time limit at a week.
const maxRunTimeoutMinutes = 7 * 24 * 60

func (s *Server) patchProject(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	p, err := s.Store.Project(r.Context(), id)
	if err != nil {
		return err
	}
	var in struct {
		Name          *string           `json:"name"`
		DefaultBranch *string           `json:"defaultBranch"`
		Agent         *domain.AgentKind `json:"agent"`
		Model         *string           `json:"model"`
		Effort        *string           `json:"effort"`
		RunTimeout    *int              `json:"runTimeoutMinutes"`
		ManagerChecks *bool             `json:"managerChecks"`
		CheckHours    *int              `json:"managerCheckHours"`
		CIWatch       *bool             `json:"ciWatch"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.RunTimeout != nil && (*in.RunTimeout < 0 || *in.RunTimeout > maxRunTimeoutMinutes) {
		return badRequest(fmt.Sprintf("runTimeoutMinutes must be 0 (the default) to %d", maxRunTimeoutMinutes))
	}
	if in.CheckHours != nil && (*in.CheckHours < 1 || *in.CheckHours > maxCheckHours) {
		return badRequest(fmt.Sprintf("managerCheckHours must be 1 to %d", maxCheckHours))
	}
	setIf(&p.ManagerChecks, in.ManagerChecks)
	setIf(&p.ManagerCheckHours, in.CheckHours)
	setIf(&p.RunTimeoutMinutes, in.RunTimeout)
	setIf(&p.Name, in.Name)
	setIf(&p.DefaultBranch, in.DefaultBranch)
	setIf(&p.Model, in.Model)
	setIf(&p.Effort, in.Effort)
	setIf(&p.Agent, in.Agent)
	setIf(&p.CIWatch, in.CIWatch)
	if err := s.Store.UpdateProject(r.Context(), p); err != nil {
		return err
	}
	if in.CIWatch != nil {
		s.Orch.CIWatchChanged(p.ID)
	}
	return ok(w, p)
}

// ciWorkflows lists the project's GitHub Actions workflows with their CI
// watch switches, read from GitHub now.
func (s *Server) ciWorkflows(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	ws, err := s.Orch.CIWorkflows(r.Context(), id)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"workflows": ws})
}

// setCIWorkflow sets one workflow's CI watch switch: {"watch": bool}.
func (s *Server) setCIWorkflow(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	wid, err := pathID(r, "wid")
	if err != nil {
		return err
	}
	var in struct {
		Watch *bool `json:"watch"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Watch == nil {
		return badRequest("watch is required")
	}
	if err := s.Orch.SetCIWorkflow(r.Context(), id, wid, *in.Watch); err != nil {
		return err
	}
	return ok(w, map[string]bool{"watch": *in.Watch})
}

func (s *Server) deleteProject(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	// Stopping the runs can take a while; a phone that drops the request
	// meanwhile must not leave the delete half done.
	if err := s.Orch.DeleteProject(context.WithoutCancel(r.Context()), id); err != nil {
		return err
	}
	return ok(w, map[string]bool{"deleted": true})
}

func (s *Server) deleteSummary(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	sum, err := s.Orch.DeleteSummary(r.Context(), id)
	if err != nil {
		return err
	}
	return ok(w, sum)
}

// boardDoneLimit is how many tickets, and how many jobs, Done shows on the
// board: the newest ones. Older ones are not sent; the Manager finds them.
const boardDoneLimit = 10

func (s *Server) board(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	ts, olderDone, err := s.Store.BoardTickets(r.Context(), id, boardDoneLimit)
	if err != nil {
		return err
	}
	s.Orch.AttachWaits(ts)
	cols := map[domain.Status][]domain.Ticket{}
	for _, st := range domain.Statuses {
		cols[st] = []domain.Ticket{}
	}
	for _, t := range ts {
		cols[t.Status] = append(cols[t.Status], t)
	}
	return ok(w, map[string]any{"projectId": id, "columns": cols, "doneLimit": boardDoneLimit, "olderDone": olderDone})
}

func (s *Server) createTicket(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in orchestrator.NewTicket
	if err := decode(r, &in); err != nil {
		return err
	}
	t, err := s.Orch.CreateTicket(r.Context(), id, in)
	if err != nil {
		return err
	}
	return created(w, t)
}

// --- tickets ---

func (s *Server) ticket(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	t, err := s.Store.Ticket(ctx, id)
	if err != nil {
		return err
	}
	t.Wait = s.Orch.WaitFor(t)
	rounds, err := s.Store.Rounds(ctx, id)
	if err != nil {
		return err
	}
	runs, err := s.Store.TicketRuns(ctx, id)
	if err != nil {
		return err
	}
	protos, err := s.Store.Prototypes(ctx, id)
	if err != nil {
		return err
	}
	links, err := s.Store.TicketLinks(ctx, id)
	if err != nil {
		return err
	}
	images, err := s.Store.TicketImages(ctx, id)
	if err != nil {
		return err
	}
	changes, err := s.Store.ChangeRequests(ctx, id)
	if err != nil {
		return err
	}
	// The files agents attached to rounds (a workflow patch), by id, so a
	// round can name its download links.
	roundFiles := map[string]domain.Artifact{}
	for _, rd := range rounds {
		for _, aid := range rd.Files {
			if a, err := s.Store.Artifact(ctx, aid); err == nil {
				roundFiles[aid] = a
			}
		}
	}
	out := map[string]any{"ticket": t, "rounds": rounds, "runs": runs, "prototypes": protos, "links": links, "images": images,
		"changeRequests": changes, "roundFiles": roundFiles}
	// Whether the title and idea can still be edited: the same check the
	// edit itself makes.
	switch err := s.Orch.EditRefusal(ctx, t); {
	case err == nil:
		out["editable"] = true
	case errors.Is(err, orchestrator.ErrStarted), errors.Is(err, orchestrator.ErrInvalid):
		out["editable"] = false
	default:
		return err
	}
	if d, found, err := s.Store.DraftOf(ctx, id); err != nil {
		return err
	} else if found {
		// The Manager conversation the ticket was drafted in.
		out["fromConversation"] = d.ConversationID
	}
	if proof, found, err := s.Store.LatestProof(ctx, id); err != nil {
		return err
	} else if found {
		// Proofs stored before report images were linked at submit still
		// point at checkout paths; match those to the proof's artifacts.
		arts := make([]domain.Artifact, 0, len(proof.Files))
		for _, id := range proof.Files {
			if a, err := s.Store.Artifact(ctx, id); err == nil {
				arts = append(arts, a)
			}
		}
		proof.Report = orchestrator.ResolveProofImages(proof.Report, arts)
		out["proof"] = proof
		// The Proof tab lists the files its report doesn't show by name.
		out["proofFiles"] = arts
	}
	if pv := s.Orch.Preview(); pv != nil && pv.TicketID == id {
		out["preview"] = pv
	}
	return ok(w, out)
}

func (s *Server) patchTicket(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var p orchestrator.TicketPatch
	if err := decode(r, &p); err != nil {
		return err
	}
	t, err := s.Orch.PatchTicket(r.Context(), id, p)
	if err != nil {
		return err
	}
	return ok(w, t)
}

func (s *Server) deleteTicket(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := s.Orch.DeleteTicket(r.Context(), id); err != nil {
		return err
	}
	return ok(w, map[string]bool{"deleted": true})
}

func (s *Server) ticketAction(action string) func(w http.ResponseWriter, r *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx := r.Context()
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		switch action {
		case "start":
			_, err = s.Orch.StartTicket(ctx, id)
		case "retry":
			_, err = s.Orch.RetryTicket(ctx, id)
		case "reverify":
			_, err = s.Orch.Reverify(ctx, id)
		case "pause":
			err = s.Orch.Pause(ctx, id)
		case "resume":
			err = s.Orch.Resume(ctx, id)
		case "stop":
			err = s.Orch.Stop(ctx, id)
		case "continue":
			_, err = s.Orch.ContinueNow(ctx, id)
		case "reopen":
			_, err = s.Orch.Reopen(ctx, id)
		}
		if err != nil {
			return err
		}
		t, err := s.Store.Ticket(ctx, id)
		if err != nil {
			return err
		}
		t.Wait = s.Orch.WaitFor(t)
		return ok(w, t)
	}
}

func (s *Server) addLink(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in orchestrator.NewLink
	if err := decode(r, &in); err != nil {
		return err
	}
	links, err := s.Orch.AddLink(r.Context(), id, in)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"links": links})
}

func (s *Server) removeLink(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	lid, err := pathID(r, "lid")
	if err != nil {
		return err
	}
	links, err := s.Orch.RemoveLink(r.Context(), id, lid)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"links": links})
}

func (s *Server) wontDo(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	t, err := s.Orch.WontDo(r.Context(), id, in.Reason)
	if err != nil {
		return err
	}
	return ok(w, t)
}

func (s *Server) requestChanges(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in orchestrator.ChangeRequestInput
	if err := decode(r, &in); err != nil {
		return err
	}
	t, err := s.Orch.RequestChanges(r.Context(), id, in)
	if err != nil {
		return err
	}
	return ok(w, t)
}

func (s *Server) message(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in orchestrator.TicketMessage
	if err := decode(r, &in); err != nil {
		return err
	}
	if strings.TrimSpace(in.Text) == "" {
		return badRequest("empty message")
	}
	if err := s.Orch.SendMessage(r.Context(), id, in); err != nil {
		return err
	}
	return ok(w, map[string]bool{"sent": true})
}

func (s *Server) answer(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		return badRequest("bad round")
	}
	var a domain.Answer
	if err := decode(r, &a); err != nil {
		return err
	}
	res, err := s.Orch.Answer(r.Context(), id, n, r.PathValue("qid"), a)
	if err != nil {
		return err
	}
	return ok(w, res)
}

func (s *Server) submitRound(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		return badRequest("bad round")
	}
	res, err := s.Orch.Submit(r.Context(), id, n)
	if err != nil {
		return err
	}
	return ok(w, res)
}

// rewindRound reopens a submitted round so its answers can be changed.
func (s *Server) rewindRound(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		return badRequest("bad round")
	}
	res, err := s.Orch.RewindRound(r.Context(), id, n)
	if err != nil {
		return err
	}
	return ok(w, res)
}

func (s *Server) runs(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	runs, err := s.Store.TicketRuns(r.Context(), id)
	if err != nil {
		return err
	}
	return ok(w, runs)
}

func (s *Server) runEvents(w http.ResponseWriter, r *http.Request) error {
	ticketID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	runID, err := pathID(r, "runId")
	if err != nil {
		return err
	}
	run, err := s.Store.Run(r.Context(), runID)
	if err != nil {
		return err
	}
	if run.TicketID != ticketID {
		return store.ErrNotFound
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	evs, err := s.Store.Events(r.Context(), runID, after, limit)
	if err != nil {
		return err
	}
	return ok(w, evs)
}

func (s *Server) startPreview(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Prototype string `json:"prototype"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	pv, err := s.Orch.StartPrototypePreview(r.Context(), id, in.Prototype)
	if err != nil {
		return err
	}
	return ok(w, pv)
}

func (s *Server) stopPreview(w http.ResponseWriter, r *http.Request) error {
	s.Orch.StopPreview()
	return ok(w, map[string]bool{"stopped": true})
}

func (s *Server) artifact(w http.ResponseWriter, r *http.Request) error {
	a, err := s.Store.Artifact(r.Context(), r.PathValue("aid"))
	if err != nil {
		return err
	}
	f, err := os.Open(s.Orch.ArtifactPath(a.ID))
	if err != nil {
		return store.ErrNotFound
	}
	defer f.Close()
	mt := a.MIME
	// Never let an uploaded HTML or SVG run script on the app's origin.
	if strings.HasPrefix(mt, "text/html") || strings.HasPrefix(mt, "image/svg") || mt == "" {
		mt = "text/plain; charset=utf-8"
	}
	w.Header().Set("Content-Type", mt)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; sandbox")
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	disposition := "inline"
	if r.URL.Query().Get("download") == "1" {
		disposition = "attachment" // a round's file, such as a workflow patch
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("%s; filename=%q", disposition, a.Name))
	http.ServeContent(w, r, a.Name, a.CreatedAt, f)
	return nil
}

// --- GitHub view ---

func (s *Server) projectGitHub(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	p, err := s.Store.Project(ctx, id)
	if err != nil {
		return err
	}
	pulls, err := s.GitHub.ListPulls(ctx, p.Repo)
	if err != nil {
		return fmt.Errorf("list pulls: %w", err)
	}
	sort.Slice(pulls, func(i, j int) bool { return pulls[i].Number > pulls[j].Number })
	return ok(w, map[string]any{"repo": p.Repo, "pulls": pulls})
}

func (s *Server) merge(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		return badRequest("bad PR number")
	}
	var in struct {
		Method string `json:"method"`
		// SHA is the head the user reviewed; a newer push makes the merge fail.
		SHA string `json:"sha"`
	}
	if r.ContentLength != 0 {
		if err := decode(r, &in); err != nil {
			return err
		}
	}
	if in.Method != "" && in.Method != "merge" && in.Method != "squash" && in.Method != "rebase" {
		return badRequest("method must be merge, squash or rebase")
	}
	if err := s.Orch.MergeAt(r.Context(), id, n, in.Method, in.SHA); err != nil {
		return err
	}
	return ok(w, map[string]bool{"merged": true})
}

// --- schedules ---

func (s *Server) listSchedules(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	scs, err := s.Store.Schedules(r.Context(), id)
	if err != nil {
		return err
	}
	holds, err := s.Store.ScheduleHolds(r.Context())
	if err != nil {
		return err
	}
	for i := range scs {
		if held, ok := holds[scs[i].ID]; ok {
			scs[i].HeldBy = &held
		}
	}
	return ok(w, scs)
}

func (s *Server) createSchedule(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var sc domain.Schedule
	if err := decode(r, &sc); err != nil {
		return err
	}
	sc.ProjectID = id
	if err := validSchedule(&sc); err != nil {
		return err
	}
	sc, err = s.Store.CreateSchedule(r.Context(), sc)
	if err != nil {
		return err
	}
	return created(w, sc)
}

func validSchedule(sc *domain.Schedule) error {
	if strings.TrimSpace(sc.Name) == "" || strings.TrimSpace(sc.Prompt) == "" {
		return badRequest("a schedule needs a name and a prompt")
	}
	next, err := orchestrator.NextRun(sc.Cron, time.Now())
	if err != nil {
		return badRequest(err.Error())
	}
	sc.NextRunAt = &next
	if sc.Agent == "" {
		sc.Agent = domain.AgentClaude
	}
	return nil
}

func (s *Server) patchSchedule(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "sid")
	if err != nil {
		return err
	}
	sc, err := s.Store.Schedule(r.Context(), id)
	if err != nil {
		return err
	}
	var in struct {
		Name    *string           `json:"name"`
		Cron    *string           `json:"cron"`
		Prompt  *string           `json:"prompt"`
		Agent   *domain.AgentKind `json:"agent"`
		Model   *string           `json:"model"`
		Effort  *string           `json:"effort"`
		Enabled *bool             `json:"enabled"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	setIf(&sc.Name, in.Name)
	setIf(&sc.Cron, in.Cron)
	setIf(&sc.Prompt, in.Prompt)
	setIf(&sc.Agent, in.Agent)
	setIf(&sc.Model, in.Model)
	setIf(&sc.Effort, in.Effort)
	setIf(&sc.Enabled, in.Enabled)
	if err := validSchedule(&sc); err != nil {
		return err
	}
	if err := s.Store.UpdateSchedule(r.Context(), sc); err != nil {
		return err
	}
	return ok(w, sc)
}

func (s *Server) deleteSchedule(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "sid")
	if err != nil {
		return err
	}
	if err := s.Store.DeleteSchedule(r.Context(), id); err != nil {
		return err
	}
	return ok(w, map[string]bool{"deleted": true})
}

// --- accounts & settings ---

func (s *Server) listAccounts(w http.ResponseWriter, r *http.Request) error {
	accs, err := s.Store.Accounts(r.Context())
	if err != nil {
		return err
	}
	return ok(w, accs)
}

func (s *Server) createAccount(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Label    string `json:"label"`
		Token    string `json:"token"`
		Priority int    `json:"priority"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	in.Token = strings.TrimSpace(in.Token)
	if in.Label == "" || in.Token == "" {
		return badRequest("an account needs a label and the token from `claude setup-token`")
	}
	if strings.HasPrefix(in.Token, "sk-ant-api") {
		return badRequest("that is an API key; paste the subscription token from `claude setup-token`")
	}
	a, err := s.Store.CreateAccount(r.Context(), domain.Account{Kind: domain.AccountClaude, Label: in.Label, Priority: in.Priority}, in.Token)
	if err != nil {
		return err
	}
	s.Orch.Kick()
	return created(w, a)
}

// beginChatGPTSignIn starts adding a ChatGPT account, or signing an account
// that needs it in again: the link the user opens on their phone.
func (s *Server) beginChatGPTSignIn(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		AccountID int64 `json:"accountId"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	si, err := s.ChatGPT.Begin(r.Context(), in.AccountID)
	if err != nil {
		return err
	}
	return ok(w, si)
}

// finishChatGPTSignIn completes a sign-in with the address the browser
// landed on; a wrong, expired or foreign address adds nothing and says what
// to do.
func (s *Server) finishChatGPTSignIn(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Address string `json:"address"`
		Label   string `json:"label"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	a, err := s.ChatGPT.Finish(r.Context(), r.PathValue("sid"), in.Address, in.Label)
	if err != nil {
		return err
	}
	s.Orch.Kick()
	return ok(w, a)
}

func (s *Server) patchAccount(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "aid")
	if err != nil {
		return err
	}
	a, err := s.Store.Account(r.Context(), id)
	if err != nil {
		return err
	}
	var in struct {
		Label        *string `json:"label"`
		Priority     *int    `json:"priority"`
		ClearLimited bool    `json:"clearLimited"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	setIf(&a.Label, in.Label)
	setIf(&a.Priority, in.Priority)
	if in.ClearLimited {
		a.ExhaustedTill, a.Warning = nil, false
	}
	if err := s.Store.UpdateAccount(r.Context(), a); err != nil {
		return err
	}
	s.Orch.Kick()
	return ok(w, a)
}

func (s *Server) deleteAccount(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "aid")
	if err != nil {
		return err
	}
	if err := s.Store.DeleteAccount(r.Context(), id); err != nil {
		return err
	}
	return ok(w, map[string]bool{"deleted": true})
}

// --- GitHub tokens ---

func (s *Server) listGitHubTokens(w http.ResponseWriter, r *http.Request) error {
	ts, err := s.Tokens.List(r.Context())
	if err != nil {
		return err
	}
	return ok(w, ts)
}

func (s *Server) addGitHubToken(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Label string `json:"label"`
		Token string `json:"token"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	t, err := s.Tokens.Add(r.Context(), in.Label, in.Token)
	if err != nil {
		return err
	}
	s.Orch.Kick()
	return created(w, t)
}

func (s *Server) deleteGitHubToken(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "tid")
	if err != nil {
		return err
	}
	if err := s.Tokens.Remove(r.Context(), id); err != nil {
		return err
	}
	return ok(w, map[string]bool{"deleted": true})
}

func (s *Server) githubRepos(w http.ResponseWriter, r *http.Request) error {
	gs, err := s.Tokens.Repos(r.Context())
	if err != nil {
		return err
	}
	return ok(w, gs)
}

// Settings is the user-editable settings document.
type Settings struct {
	// MaxParallelRuns is the parallel-run limit that applies: the value set
	// in Settings when MaxParallelRunsSet, else MaxParallelRunsDefault.
	MaxParallelRuns int `json:"maxParallelRuns"`
	// MaxParallelRunsDefault is the server config's limit.
	MaxParallelRunsDefault int      `json:"maxParallelRunsDefault"`
	MaxParallelRunsSet     bool     `json:"maxParallelRunsSet"`
	RunTimeoutMinutes      int      `json:"runTimeoutMinutes"`
	DailyCapUSD            float64  `json:"dailyCapUsd"`
	TicketCapUSD           float64  `json:"ticketCapUsd"`
	SpentTodayUSD          float64  `json:"spentTodayUsd"`
	OpenRouterConfigured   bool     `json:"openrouterConfigured"`
	PiModels               []string `json:"piModels"`
	// ChatGPTModels overrides the ChatGPT-plan chips (OpenAI model ids);
	// null when the app's own list is used.
	ChatGPTModels []string `json:"chatgptModels"`
	// QuestionLaneRuns is how many explore and design runs may work on top
	// of the parallel-run limit; 0 means the question lane is off.
	QuestionLaneRuns int `json:"questionLaneRuns"`
	// SkillsRepo is the agent config repo ("owner/name"); empty means runs use
	// the built-in skills.
	SkillsRepo string `json:"skillsRepo"`
}

func (s *Server) settings(ctx context.Context) (Settings, error) {
	st := Settings{
		DailyCapUSD:  floatSetting(ctx, s.Store, orchestrator.SettingDailyCap),
		TicketCapUSD: floatSetting(ctx, s.Store, orchestrator.SettingTicketCap),
	}
	if s.Orch != nil {
		l, err := s.Orch.MaxParallel(ctx)
		if err != nil {
			return st, err
		}
		st.MaxParallelRuns, st.MaxParallelRunsDefault, st.MaxParallelRunsSet = l.Effective(), l.Default, l.Set > 0
		if st.QuestionLaneRuns, err = s.Orch.QuestionLane(ctx); err != nil {
			return st, err
		}
	}
	if s.RunTimeoutMinutes != nil {
		st.RunTimeoutMinutes = s.RunTimeoutMinutes()
	}
	if s.OpenRouterConfigured != nil {
		st.OpenRouterConfigured = s.OpenRouterConfigured()
	}
	spent, err := s.Store.Spend(ctx, time.Now().UTC().Format("2006-01-02"))
	if err != nil {
		return st, err
	}
	st.SpentTodayUSD = spent
	if v, found, _ := s.Store.Setting(ctx, SettingPiModels); found {
		st.PiModels = splitList(v)
	}
	if v, found, _ := s.Store.Setting(ctx, SettingChatGPTModels); found {
		st.ChatGPTModels = splitList(v)
	}
	st.SkillsRepo, _, err = s.Store.Setting(ctx, skills.SettingRepo)
	return st, err
}

func floatSetting(ctx context.Context, st *store.Store, key string) float64 {
	v, found, err := st.Setting(ctx, key)
	if err != nil || !found {
		return 0
	}
	f, _ := strconv.ParseFloat(v, 64)
	return f
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) error {
	st, err := s.settings(r.Context())
	if err != nil {
		return err
	}
	return ok(w, st)
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	var in struct {
		DailyCapUSD  *float64 `json:"dailyCapUsd"`
		TicketCapUSD *float64 `json:"ticketCapUsd"`
		PiModels     []string `json:"piModels"`
		// ChatGPTModels replaces the ChatGPT-plan chips: OpenAI model ids,
		// with or without the "chatgpt/" of a model value; [] goes back to
		// the app's own list.
		ChatGPTModels []string `json:"chatgptModels"`
		SkillsRepo    *string  `json:"skillsRepo"`
		// MaxParallelRuns sets the parallel-run limit; 0 goes back to the
		// server config's value.
		MaxParallelRuns *int `json:"maxParallelRuns"`
		// QuestionLaneRuns sets the question lane's size; 0 turns it off.
		QuestionLaneRuns *int `json:"questionLaneRuns"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	// Checked before anything is saved, so a refused request changes nothing.
	if in.MaxParallelRuns != nil {
		if err := orchestrator.CheckMaxParallel(*in.MaxParallelRuns); err != nil {
			return err
		}
	}
	if in.QuestionLaneRuns != nil {
		if err := orchestrator.CheckQuestionLane(*in.QuestionLaneRuns); err != nil {
			return err
		}
	}
	// First, so an agent config repo that cannot be used changes nothing.
	if in.SkillsRepo != nil {
		if _, err := s.Skills.SetRepo(ctx, *in.SkillsRepo); err != nil {
			return err
		}
	}
	for key, v := range map[string]*float64{orchestrator.SettingDailyCap: in.DailyCapUSD, orchestrator.SettingTicketCap: in.TicketCapUSD} {
		if v == nil {
			continue
		}
		if *v < 0 {
			return badRequest("caps cannot be negative")
		}
		if err := s.Store.SetSetting(ctx, key, strconv.FormatFloat(*v, 'f', 2, 64)); err != nil {
			return err
		}
	}
	if in.PiModels != nil {
		if err := s.Store.SetSetting(ctx, SettingPiModels, strings.Join(in.PiModels, ",")); err != nil {
			return err
		}
	}
	if in.ChatGPTModels != nil {
		ids := make([]string, 0, len(in.ChatGPTModels))
		for _, m := range in.ChatGPTModels {
			ids = append(ids, strings.TrimPrefix(strings.TrimSpace(m), domain.ChatGPTModelPrefix))
		}
		if err := s.Store.SetSetting(ctx, SettingChatGPTModels, strings.Join(ids, ",")); err != nil {
			return err
		}
	}
	if in.MaxParallelRuns != nil {
		if err := s.Orch.SetMaxParallel(ctx, *in.MaxParallelRuns); err != nil {
			return err
		}
	}
	if in.QuestionLaneRuns != nil {
		if err := s.Orch.SetQuestionLane(ctx, *in.QuestionLaneRuns); err != nil {
			return err
		}
	}
	return s.getSettings(w, r)
}

// --- skills ---

func (s *Server) listSkills(w http.ResponseWriter, r *http.Request) error {
	list, err := s.Skills.List(r.Context())
	if err != nil {
		return err
	}
	return ok(w, list)
}

func (s *Server) skillsStatus(w http.ResponseWriter, r *http.Request) error {
	st, err := s.Skills.Status(r.Context())
	if err != nil {
		return err
	}
	return ok(w, st)
}

func (s *Server) readSkillFile(w http.ResponseWriter, r *http.Request) error {
	// ?kind= reads AGENTS.md, agents/ or commands/ instead of a skill, or
	// with ?import= an imported skill.
	kind := skills.Kind(r.URL.Query().Get("kind"))
	var content string
	var err error
	if kind == skills.KindImported {
		content, err = s.Skills.ReadImported(r.Context(), r.URL.Query().Get("import"), r.PathValue("name"), r.PathValue("file"))
	} else {
		content, err = s.Skills.Read(r.Context(), kind, r.PathValue("name"), r.PathValue("file"))
	}
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return store.ErrNotFound
		}
		return err
	}
	return ok(w, map[string]string{"content": content})
}

// listImports returns the imported skills (ADR 0014).
func (s *Server) listImports(w http.ResponseWriter, r *http.Request) error {
	list, err := s.Skills.Imports(r.Context())
	if err != nil {
		return err
	}
	return ok(w, list)
}

// addImport fetches a pasted URL and adds it to the imports; a URL that
// cannot be imported is refused with the reason.
func (s *Server) addImport(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		URL string `json:"url"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if _, err := s.Skills.AddImport(r.Context(), in.URL); err != nil {
		return err
	}
	return s.listImports(w, r)
}

// checkImports looks for newer commits of the imports, unless that was done
// in the last minute, and returns them.
func (s *Server) checkImports(w http.ResponseWriter, r *http.Request) error {
	if err := s.Skills.CheckImports(r.Context(), skills.ImportCheckFresh); err != nil {
		return err
	}
	return s.listImports(w, r)
}

// updateImport moves an import to its branch's tip.
func (s *Server) updateImport(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.Skills.UpdateImport(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	return s.listImports(w, r)
}

// removeImport removes an import.
func (s *Server) removeImport(w http.ResponseWriter, r *http.Request) error {
	if err := s.Skills.RemoveImport(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	return s.listImports(w, r)
}

// skillsReadOnly refuses creating, editing, deleting and restoring skills:
// they change through PRs on the agent config repo (ADR 0012).
func (s *Server) skillsReadOnly(w http.ResponseWriter, r *http.Request) error {
	repo, err := s.Skills.Repo(r.Context())
	if err != nil {
		return err
	}
	if repo == "" {
		return httpError{http.StatusConflict, "the built-in skills ship with the app and cannot be changed here; set an Agent config repo in Settings to change skills through PRs"}
	}
	return httpError{http.StatusConflict, fmt.Sprintf("skills come from the Agent config repo %s; change them through a PR there", repo)}
}

func (s *Server) benchResults(w http.ResponseWriter, r *http.Request) error {
	res, err := s.Bench.Results()
	if err != nil {
		return err
	}
	return ok(w, res)
}

func (s *Server) startBench(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Skills []string `json:"skills"`
	}
	if r.ContentLength != 0 {
		if err := decode(r, &in); err != nil {
			return err
		}
	}
	started, err := s.Bench.Start(r.Context(), in.Skills)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"started": started})
	return nil
}

// --- notifications ---

func (s *Server) getNotifications(w http.ResponseWriter, r *http.Request) error {
	prefs, err := s.Push.Prefs(r.Context())
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"prefs": prefs, "vapidPublicKey": s.Push.PublicKey()})
}

func (s *Server) putNotifications(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Prefs map[string]bool `json:"prefs"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := s.Push.SetPrefs(r.Context(), in.Prefs); err != nil {
		return err
	}
	return s.getNotifications(w, r)
}

func (s *Server) subscribe(w http.ResponseWriter, r *http.Request) error {
	var sub json.RawMessage
	if err := decode(r, &sub); err != nil {
		return err
	}
	if err := s.Push.Subscribe(r.Context(), sub); err != nil {
		return err
	}
	return ok(w, map[string]bool{"subscribed": true})
}

func (s *Server) pushTest(w http.ResponseWriter, r *http.Request) error {
	if err := s.Push.Test(r.Context()); err != nil {
		return err
	}
	return ok(w, map[string]bool{"sent": true})
}
