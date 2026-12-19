package orchestrator

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/s1n7ax/remote-agent/internal/domain"
	"github.com/s1n7ax/remote-agent/internal/store"
)

// WorkingRun is one entry of the working list: a run working right now, with
// the ticket and project it works on.
type WorkingRun struct {
	ProjectID   int64       `json:"projectId"`
	ProjectName string      `json:"projectName"`
	TicketID    int64       `json:"ticketId"`
	Title       string      `json:"title"`
	Kind        domain.Kind `json:"kind"`
	// Lane is set when the run works in the question lane.
	Lane bool       `json:"lane"`
	Run  domain.Run `json:"run"`
	// LastLine is the first line of the run's newest log line that is
	// neither a tool's output nor the user's message, cut to lineRunes;
	// empty while it logged none.
	LastLine string `json:"lastLine,omitempty"`
}

// lineRunes is how much of a log line the working list carries: a glance,
// not the log.
const lineRunes = 140

// Working returns the working list: every run of a ticket or job, across all
// projects, that has started and is running or paused, oldest run first. A
// run leaves it as soon as its record says it ended, even while the
// orchestrator is still settling it. Manager conversations (replies and board
// checks) are not in it.
func (o *Orchestrator) Working(ctx context.Context) ([]WorkingRun, error) {
	type ref struct {
		ticketID, runID int64
		lane            bool
	}
	// Only fields fixed when the run was created are read under o.mu; the
	// rest comes from the store, which the run's goroutine keeps current.
	o.mu.Lock()
	refs := make([]ref, 0, len(o.active))
	for ticketID, ar := range o.active {
		refs = append(refs, ref{ticketID: ticketID, runID: ar.run.ID, lane: ar.lane})
	}
	o.mu.Unlock()
	sort.Slice(refs, func(i, j int) bool { return refs[i].runID < refs[j].runID })

	out := []WorkingRun{}
	names := map[int64]string{}
	for _, r := range refs {
		run, err := o.st.Run(ctx, r.runID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if run.StartedAt == nil || (run.Status != domain.RunRunning && run.Status != domain.RunPaused) {
			continue
		}
		t, err := o.st.Ticket(ctx, r.ticketID)
		if errors.Is(err, store.ErrNotFound) {
			continue // deleted with its project
		}
		if err != nil {
			return nil, err
		}
		if isConversation(t) {
			continue
		}
		name, ok := names[t.ProjectID]
		if !ok {
			p, err := o.st.Project(ctx, t.ProjectID)
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			name = p.Name
			names[t.ProjectID] = name
		}
		line, err := o.st.LastLine(ctx, run.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, WorkingRun{ProjectID: t.ProjectID, ProjectName: name, TicketID: t.ID, Title: t.Title, Kind: t.Kind,
			Lane: r.lane, Run: run, LastLine: glance(line)})
	}
	return out, nil
}

// glance returns the first non-blank line of text, trimmed and cut to
// lineRunes runes, with an ellipsis when it was cut.
func glance(text string) string {
	for l := range strings.Lines(text) {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if r := []rune(l); len(r) > lineRunes {
			return string(r[:lineRunes]) + "…"
		}
		return l
	}
	return ""
}
