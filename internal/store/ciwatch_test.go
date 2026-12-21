package store

import (
	"context"
	"testing"

	"github.com/s1n7ax/remote-agent/internal/domain"
)

func TestCIWorkflows(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	p, err := s.CreateProject(ctx, domain.Project{Name: "demo", Repo: "o/demo", DefaultBranch: "main", Agent: domain.AgentClaude})
	if err != nil {
		t.Fatal(err)
	}
	if p.CIWatch {
		t.Fatal("a new project has CI watch on")
	}
	p.CIWatch = true
	if err := s.UpdateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Project(ctx, p.ID); !got.CIWatch {
		t.Fatal("CI watch was not saved")
	}

	if err := s.SetCIWorkflowWatch(ctx, p.ID, 7, false); err != nil {
		t.Fatal(err)
	}
	tk, err := s.CreateCITicket(ctx, domain.Ticket{ProjectID: p.ID, Kind: domain.KindTicket, Title: "daily", Status: domain.StatusBacklog,
		Stage: domain.StageDesign, Agent: domain.AgentClaude, Origin: domain.OriginCIWatch, CIWorkflowID: 7}, 99)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Ticket(ctx, tk.ID)
	if err != nil || got.Origin != domain.OriginCIWatch || got.CIWorkflowID != 7 || !got.FromCIWatch() {
		t.Fatalf("ticket = %+v, %v", got, err)
	}
	ws, err := s.CIWorkflows(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	w := ws[7]
	if w.Watch == nil || *w.Watch || w.RunID != 99 || w.TicketID != tk.ID {
		t.Fatalf("record = %+v (the ticket must not reset the switch)", w)
	}
	if err := s.SetCIWorkflowWatch(ctx, p.ID, 7, true); err != nil {
		t.Fatal(err)
	}
	ws, _ = s.CIWorkflows(ctx, p.ID)
	if w := ws[7]; w.Watch == nil || !*w.Watch || w.RunID != 99 {
		t.Fatalf("after switching on = %+v (the switch must not reset the record)", w)
	}
	if _, ok := ws[8]; ok {
		t.Fatal("a workflow with no record has one")
	}
}
