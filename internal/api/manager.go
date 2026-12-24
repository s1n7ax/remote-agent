package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/orchestrator"
)

// conversationView is one Manager conversation in the Manager screen's list.
type conversationView struct {
	domain.Ticket
	// Answering is set while a reply is running.
	Answering bool `json:"answering"`
	// HoldsNotice is set when the conversation holds a notice the board
	// checks still remember; deleting it can forget that notice.
	HoldsNotice bool `json:"holdsNotice"`
	// LastMessageAt is when its last message was sent: the newest message
	// of the user or reply of the Manager, or its creation without one. Only
	// the Manager screen's list sets it.
	LastMessageAt *time.Time `json:"lastMessageAt,omitempty"`
	// Key is what the device that opened the conversation called it before
	// it existed. Only the Manager screen's list sets it.
	Key string `json:"key,omitempty"`
}

// noticeHolders returns the ids of the project's conversations that hold a
// remembered notice.
func (s *Server) noticeHolders(ctx context.Context, projectID int64) (map[int64]bool, error) {
	ns, err := s.Store.Notices(ctx, projectID)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]bool, len(ns))
	for _, n := range ns {
		if n.ConversationID != 0 {
			out[n.ConversationID] = true
		}
	}
	return out, nil
}

// managerChecks is a project's proactive board check settings.
type managerChecks struct {
	On     bool       `json:"on"`
	Hours  int        `json:"hours"`
	NextAt *time.Time `json:"nextAt,omitempty"`
}

func (s *Server) manager(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	p, err := s.Store.Project(ctx, id)
	if err != nil {
		return err
	}
	cs, err := s.Store.Conversations(ctx, id, domain.StageManager)
	if err != nil {
		return err
	}
	holders, err := s.noticeHolders(ctx, id)
	if err != nil {
		return err
	}
	last, err := s.Store.LastMessages(ctx, id, domain.StageManager)
	if err != nil {
		return err
	}
	keys, err := s.Orch.ConversationKeys(ctx, id)
	if err != nil {
		return err
	}
	out := make([]conversationView, 0, len(cs))
	for _, c := range cs {
		at, ok := last[c.ID]
		if !ok {
			at = c.CreatedAt
		}
		out = append(out, conversationView{Ticket: c, Answering: s.Orch.IsActive(c.ID), HoldsNotice: holders[c.ID], LastMessageAt: &at, Key: keys[c.ID]})
	}
	// Newest last message first, so the order matches the time each row shows.
	sort.SliceStable(out, func(i, j int) bool { return out[i].LastMessageAt.After(*out[j].LastMessageAt) })
	checks := managerChecks{On: p.ManagerChecks, Hours: p.ManagerCheckHours}
	if next := s.Orch.NextCheck(ctx, p); !next.IsZero() {
		checks.NextAt = &next
	}
	return ok(w, map[string]any{"conversations": out, "checks": checks})
}

func (s *Server) startConversation(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in orchestrator.NewConversation
	if err := decode(r, &in); err != nil {
		return err
	}
	t, err := s.Orch.StartConversation(r.Context(), id, in)
	if err != nil {
		return err
	}
	return created(w, t)
}

// maxConversationEvents is how many of a conversation's latest log lines
// its view loads.
const maxConversationEvents = 3000

func (s *Server) conversation(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	id, err := pathID(r, "cid")
	if err != nil {
		return err
	}
	t, err := s.Orch.Conversation(ctx, id)
	if err != nil {
		return err
	}
	evs, err := s.Store.LatestTicketEvents(ctx, id, maxConversationEvents)
	if err != nil {
		return err
	}
	drafts, err := s.Orch.Drafts(ctx, id)
	if err != nil {
		return err
	}
	holders, err := s.noticeHolders(ctx, t.ProjectID)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{
		"conversation": conversationView{Ticket: t, Answering: s.Orch.IsActive(id), HoldsNotice: holders[id]},
		"events":       evs,
		"drafts":       drafts,
	})
}

func (s *Server) askManager(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "cid")
	if err != nil {
		return err
	}
	var in struct {
		Text string `json:"text"`
		Key  string `json:"key"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if strings.TrimSpace(in.Text) == "" {
		return badRequest("empty message")
	}
	if err := s.Orch.Ask(r.Context(), id, in.Text, in.Key); err != nil {
		return err
	}
	return ok(w, map[string]bool{"sent": true})
}

func (s *Server) stopManager(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "cid")
	if err != nil {
		return err
	}
	if _, err := s.Orch.Conversation(r.Context(), id); err != nil {
		return err
	}
	if err := s.Orch.Stop(r.Context(), id); err != nil {
		return err
	}
	return ok(w, map[string]bool{"stopped": true})
}

func (s *Server) patchConversation(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "cid")
	if err != nil {
		return err
	}
	if _, err := s.Orch.Conversation(r.Context(), id); err != nil {
		return err
	}
	var in struct {
		Agent  *domain.AgentKind `json:"agent"`
		Model  *string           `json:"model"`
		Effort *string           `json:"effort"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	t, err := s.Orch.PatchTicket(r.Context(), id, orchestrator.TicketPatch{Agent: in.Agent, Model: in.Model, Effort: in.Effort})
	if err != nil {
		return err
	}
	return ok(w, t)
}

func (s *Server) deleteConversation(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "cid")
	if err != nil {
		return err
	}
	forget := r.URL.Query().Get("forgetNotice") == "true"
	if err := s.Orch.DeleteConversation(r.Context(), id, forget); err != nil {
		return err
	}
	return ok(w, map[string]bool{"deleted": true})
}

// deleteConversations deletes the project's Manager conversations the user
// confirmed ("Delete all").
func (s *Server) deleteConversations(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		IDs           []int64 `json:"ids"`
		ForgetNotices bool    `json:"forgetNotices"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	n, err := s.Orch.DeleteConversations(r.Context(), id, in.IDs, in.ForgetNotices)
	if err != nil {
		return err
	}
	return ok(w, map[string]int{"deleted": n})
}

// createFromDraft creates the ticket a draft describes, in Ready when the
// body says {"start": true} (Create & start) and in Backlog otherwise;
// tapping it again returns the same ticket. An empty body means Backlog.
func (s *Server) createFromDraft(w http.ResponseWriter, r *http.Request) error {
	cid, err := pathID(r, "cid")
	if err != nil {
		return err
	}
	did, err := pathID(r, "did")
	if err != nil {
		return err
	}
	var in struct {
		Start bool `json:"start"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4<<10)).Decode(&in); err != nil && !errors.Is(err, io.EOF) {
		return badRequest("invalid JSON body: " + err.Error())
	}
	d, err := s.Orch.CreateFromDraft(r.Context(), cid, did, in.Start)
	if err != nil {
		return err
	}
	return ok(w, d)
}
