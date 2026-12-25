package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/questions"
)

// Tool names.
const (
	ToolSubmitQuestions   = "submit_questions"
	ToolSubmitRequirement = "submit_requirement"
	ToolSubmitDecisions   = "submit_decisions"
	ToolSubmitPrototypes  = "submit_prototypes"
	ToolStartPreview      = "start_preview"
	ToolSubmitProof       = "submit_proof"
	ToolUploadArtifact    = "upload_artifact"
	ToolPushBranch        = "push_branch"
	ToolOpenPR            = "open_pr"
	ToolUpdatePR          = "update_pr"
	ToolCIStatus          = "ci_status"
	ToolCILogs            = "ci_logs"
	ToolGetIssue          = "get_issue"
	ToolComment           = "comment"
	ToolListPulls         = "list_pulls"
	ToolStageDone         = "stage_done"
	ToolGetTicket         = "get_ticket"
	ToolCreateIssue       = "create_issue"
	ToolNothingToFix      = "nothing_to_fix"
	ToolContinueLater     = "continue_later"

	// The Manager's tools.
	ToolBoard  = "board"
	ToolTicket = "ticket"
	ToolRunLog = "run_log"
	ToolSearch = "search"
	// ToolOpenFile copies one ticket file into the Manager's own clone.
	ToolOpenFile = "open_file"
	ToolNotify   = "notify"
	// ToolProposeTicket drafts a ticket in a Manager conversation; only the
	// user creates it (ADR 0010).
	ToolProposeTicket = "propose_ticket"
)

// ToolNames lists every tool a stage or job run gets. There is no merge
// tool.
var ToolNames = []string{
	ToolSubmitQuestions, ToolSubmitRequirement, ToolSubmitDecisions, ToolSubmitPrototypes,
	ToolStartPreview, ToolSubmitProof, ToolUploadArtifact, ToolPushBranch, ToolOpenPR,
	ToolUpdatePR, ToolCIStatus, ToolCILogs, ToolGetIssue, ToolComment, ToolListPulls,
	ToolGetTicket, ToolCreateIssue, ToolNothingToFix, ToolContinueLater, ToolStageDone,
}

// managerReadTools read the project's board and GitHub and change nothing.
var managerReadTools = []string{
	ToolBoard, ToolTicket, ToolRunLog, ToolSearch, ToolOpenFile, ToolCIStatus, ToolCILogs, ToolListPulls, ToolGetIssue,
}

// ManagerTools are the tools of a Manager conversation's run: the read
// tools, plus propose_ticket, which only shows the user a ticket draft
// (ADR 0010).
var ManagerTools = append(append([]string{}, managerReadTools...), ToolProposeTicket)

// CheckTools are the tools of a board check's run: the read tools, plus
// notify, which tells the user about a problem and changes nothing else. A
// board check cannot draft tickets.
var CheckTools = append(append([]string{}, managerReadTools...), ToolNotify)

// managerAllowed is every tool a Manager run may be registered with.
var managerAllowed = append(append([]string{}, managerReadTools...), ToolNotify, ToolProposeTicket)

// knownTools is every tool a run may be registered with.
var knownTools = append(append([]string{}, ToolNames...), ToolBoard, ToolTicket, ToolRunLog, ToolSearch, ToolOpenFile,
	ToolNotify, ToolProposeTicket)

// tools binds the tool handlers to one run.
type tools struct {
	host Host
	run  Run
}

// toolDef is one tool ready to add to a server.
type toolDef struct {
	tool *mcp.Tool
	add  func(*mcp.Server)
}

// define builds a tool whose input decodes into In and whose result is v
// rendered as text (strings as is, anything else as JSON).
func define[In any](name, description, schema string, readOnly bool, h func(context.Context, In) (any, error)) toolDef {
	tool := &mcp.Tool{
		Name:        name,
		Description: description,
		InputSchema: json.RawMessage(schema),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: readOnly},
	}
	return toolDef{tool: tool, add: func(s *mcp.Server) {
		mcp.AddTool(s, tool, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
			v, err := h(ctx, in)
			if err != nil {
				return nil, nil, err
			}
			text, ok := v.(string)
			if !ok {
				b, err := json.MarshalIndent(v, "", "  ")
				if err != nil {
					return nil, nil, fmt.Errorf("encode result: %w", err)
				}
				text = string(b)
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil, nil
		})
	}}
}

type (
	questionsIn struct {
		Purpose domain.Purpose      `json:"purpose"`
		Tree    domain.QuestionTree `json:"tree"`
		Files   []string            `json:"files"`
	}
	continueLaterIn struct {
		Reason     string     `json:"reason"`
		Done       *float64   `json:"done"`
		Total      *float64   `json:"total"`
		Unit       string     `json:"unit"`
		Handover   string     `json:"handover"`
		ContinueAt *time.Time `json:"continue_at"`
	}
	reasonIn struct {
		Reason string `json:"reason"`
	}
	markdownIn struct {
		Markdown string `json:"markdown"`
	}
	prototypesIn struct {
		Prototypes []domain.Prototype `json:"prototypes"`
	}
	previewIn struct {
		Branch  string `json:"branch"`
		Command string `json:"command"`
		Port    int    `json:"port"`
	}
	proofIn struct {
		Verdict string   `json:"verdict"`
		Report  string   `json:"report_markdown"`
		Files   []string `json:"files"`
	}
	pathIn struct {
		Path string `json:"path"`
	}
	openPRIn struct {
		Title string `json:"title"`
		Body  string `json:"body"`
		Draft *bool  `json:"draft"`
	}
	bodyIn struct {
		Body   string `json:"body"`
		Number int    `json:"number"`
	}
	checkIn struct {
		Check  string `json:"check"`
		Number int    `json:"number"`
	}
	numberIn struct {
		Number int `json:"number"`
	}
	issueIn struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}
	summaryIn struct {
		Summary string `json:"summary"`
	}
	ticketIn struct {
		ID int64 `json:"id"`
	}
	runLogIn struct {
		RunID  int64  `json:"run_id"`
		Offset int    `json:"offset"`
		Limit  int    `json:"limit"`
		Grep   string `json:"grep"`
	}
	openFileIn struct {
		Ticket int64  `json:"ticket"`
		File   string `json:"file"`
	}
	searchIn struct {
		Query string `json:"query"`
	}
	notifyIn struct {
		Title   string  `json:"title"`
		Body    string  `json:"body"`
		Tickets []int64 `json:"tickets"`
		Key     string  `json:"key"`
	}
	proposeIn struct {
		Title      string                `json:"title"`
		Idea       string                `json:"idea"`
		Agent      domain.AgentKind      `json:"agent"`
		Model      string                `json:"model"`
		Effort     string                `json:"effort"`
		Prototypes bool                  `json:"prototypes"`
		Replaces   int64                 `json:"replaces"`
		Links      []domain.NewDraftLink `json:"links"`
	}
	noIn struct{}
)

// agentPurposes are the purposes an agent may post; spend_cap rounds are
// the app's own.
var agentPurposes = []domain.Purpose{
	domain.PurposeRequirement, domain.PurposeDesign, domain.PurposeFollowUp, domain.PurposeVerify,
}

func required(field, v string) error {
	if strings.TrimSpace(v) == "" {
		return fmt.Errorf("%s is required", field)
	}
	return nil
}

func (t *tools) defs() []toolDef {
	return []toolDef{
		define(ToolSubmitQuestions, descSubmitQuestions, schemaSubmitQuestions, false, t.submitQuestions),
		define(ToolSubmitRequirement, descSubmitRequirement, schemaMarkdown, false, func(ctx context.Context, in markdownIn) (any, error) {
			if err := required("markdown", in.Markdown); err != nil {
				return nil, err
			}
			return "requirement saved", t.host.SubmitRequirement(ctx, t.run, in.Markdown)
		}),
		define(ToolSubmitDecisions, descSubmitDecisions, schemaMarkdown, false, func(ctx context.Context, in markdownIn) (any, error) {
			if err := required("markdown", in.Markdown); err != nil {
				return nil, err
			}
			return "decisions saved", t.host.SubmitDecisions(ctx, t.run, in.Markdown)
		}),
		define(ToolSubmitPrototypes, descSubmitPrototypes, schemaSubmitPrototypes, false, t.submitPrototypes),
		define(ToolStartPreview, descStartPreview, schemaStartPreview, false, func(ctx context.Context, in previewIn) (any, error) {
			if err := required("command", in.Command); err != nil {
				return nil, err
			}
			if in.Port < 1 || in.Port > 65535 {
				return nil, fmt.Errorf("port %d is not a TCP port", in.Port)
			}
			url, err := t.host.StartPreview(ctx, t.run, Preview(in))
			if err != nil {
				return nil, err
			}
			return map[string]string{"url": url}, nil
		}),
		define(ToolSubmitProof, descSubmitProof, schemaSubmitProof, false, t.submitProof),
		define(ToolUploadArtifact, descUploadArtifact, schemaPath, false, func(ctx context.Context, in pathIn) (any, error) {
			path, err := resolveFile(t.run.Workdir, t.run.Root, in.Path)
			if err != nil {
				return nil, err
			}
			a, err := t.host.UploadArtifact(ctx, t.run, path)
			if err != nil {
				return nil, err
			}
			return map[string]any{"id": a.ID, "name": a.Name, "mime": a.MIME, "size": a.Size}, nil
		}),
		define(ToolPushBranch, descPushBranch, schemaNone, false, func(ctx context.Context, _ noIn) (any, error) {
			return t.host.PushBranch(ctx, t.run)
		}),
		define(ToolOpenPR, descOpenPR, schemaOpenPR, false, func(ctx context.Context, in openPRIn) (any, error) {
			if err := errors.Join(required("title", in.Title), required("body", in.Body)); err != nil {
				return nil, err
			}
			draft := in.Draft == nil || *in.Draft
			return t.host.OpenPR(ctx, t.run, NewPR{Title: in.Title, Body: in.Body, Draft: draft})
		}),
		define(ToolUpdatePR, descUpdatePR, schemaBody, false, func(ctx context.Context, in bodyIn) (any, error) {
			if err := required("body", in.Body); err != nil {
				return nil, err
			}
			return t.host.UpdatePR(ctx, t.run, in.Number, in.Body)
		}),
		define(ToolCIStatus, descCIStatus, schemaNumber, true, func(ctx context.Context, in numberIn) (any, error) {
			return t.host.CIStatus(ctx, t.run, in.Number)
		}),
		define(ToolCILogs, descCILogs, schemaCILogs, true, func(ctx context.Context, in checkIn) (any, error) {
			if err := required("check", in.Check); err != nil {
				return nil, err
			}
			return t.host.CILogs(ctx, t.run, in.Number, in.Check)
		}),
		define(ToolGetIssue, descGetIssue, schemaNumber, true, func(ctx context.Context, in numberIn) (any, error) {
			return t.host.GetIssue(ctx, t.run, in.Number)
		}),
		define(ToolComment, descComment, schemaBody, false, func(ctx context.Context, in bodyIn) (any, error) {
			if err := required("body", in.Body); err != nil {
				return nil, err
			}
			return t.host.Comment(ctx, t.run, in.Number, in.Body)
		}),
		define(ToolListPulls, descListPulls, schemaNone, true, func(ctx context.Context, _ noIn) (any, error) {
			return t.host.ListPulls(ctx, t.run)
		}),
		define(ToolGetTicket, descGetTicket, schemaNone, true, func(ctx context.Context, _ noIn) (any, error) {
			return t.host.GetTicket(ctx, t.run)
		}),
		define(ToolCreateIssue, descCreateIssue, schemaCreateIssue, false, func(ctx context.Context, in issueIn) (any, error) {
			if err := errors.Join(required("title", in.Title), required("body", in.Body)); err != nil {
				return nil, err
			}
			return t.host.CreateIssue(ctx, t.run, in.Title, in.Body)
		}),
		define(ToolNothingToFix, descNothingToFix, schemaNothingToFix, false, func(ctx context.Context, in reasonIn) (any, error) {
			if err := required("reason", in.Reason); err != nil {
				return nil, err
			}
			if err := t.host.NothingToFix(ctx, t.run, strings.TrimSpace(in.Reason)); err != nil {
				return nil, err
			}
			return "recorded: nothing to fix. The ticket goes back to CI on the PR's current head, then to verify. Call stage_done and end your turn.", nil
		}),
		define(ToolContinueLater, descContinueLater, schemaContinueLater, false, func(ctx context.Context, in continueLaterIn) (any, error) {
			if err := errors.Join(required("reason", in.Reason), required("handover", in.Handover)); err != nil {
				return nil, err
			}
			if in.Done == nil {
				return nil, errors.New("done is required: how much is finished so far, 0 when nothing is")
			}
			w, err := t.host.ContinueLater(ctx, t.run, domain.PlannedWait{Reason: in.Reason, Done: *in.Done, Total: in.Total,
				Unit: in.Unit, Handover: in.Handover, ContinueAt: in.ContinueAt})
			if err != nil {
				return nil, err
			}
			at := "straight away"
			if w.ContinueAt != nil {
				at = "at " + w.ContinueAt.Format(time.RFC3339)
			}
			return "recorded (" + w.Progress() + "): once this run has ended, a new run continues this stage " + at +
				" with your handover note. Call stage_done and end your turn now.", nil
		}),
		define(ToolStageDone, descStageDone, schemaStageDone, false, func(ctx context.Context, in summaryIn) (any, error) {
			if err := required("summary", in.Summary); err != nil {
				return nil, err
			}
			return "stage done; end your turn now", t.host.StageDone(ctx, t.run, in.Summary)
		}),
		define(ToolBoard, descBoard, schemaNone, true, func(ctx context.Context, _ noIn) (any, error) {
			return t.host.Board(ctx, t.run)
		}),
		define(ToolTicket, descTicket, schemaTicket, true, func(ctx context.Context, in ticketIn) (any, error) {
			if in.ID <= 0 {
				return nil, errors.New("id (the ticket number) is required")
			}
			return t.host.TicketInfo(ctx, t.run, in.ID)
		}),
		define(ToolRunLog, descRunLog, schemaRunLog, true, func(ctx context.Context, in runLogIn) (any, error) {
			if in.RunID <= 0 {
				return nil, errors.New("run_id is required; ticket lists each run's id")
			}
			if in.Offset < 0 {
				in.Offset = 0
			}
			if in.Limit <= 0 || in.Limit > 500 {
				in.Limit = 200
			}
			return t.host.RunLog(ctx, t.run, in.RunID, in.Offset, in.Limit, in.Grep)
		}),
		define(ToolSearch, descSearch, schemaSearch, true, func(ctx context.Context, in searchIn) (any, error) {
			if err := required("query", in.Query); err != nil {
				return nil, err
			}
			return t.host.Search(ctx, t.run, in.Query)
		}),
		define(ToolOpenFile, descOpenFile, schemaOpenFile, true, func(ctx context.Context, in openFileIn) (any, error) {
			if in.Ticket <= 0 {
				return nil, errors.New("ticket (the ticket number) is required")
			}
			if err := required("file", in.File); err != nil {
				return nil, err
			}
			return t.host.OpenFile(ctx, t.run, in.Ticket, strings.TrimSpace(in.File))
		}),
		define(ToolNotify, descNotify, schemaNotify, false, func(ctx context.Context, in notifyIn) (any, error) {
			if err := errors.Join(required("title", in.Title), required("body", in.Body), required("key", in.Key)); err != nil {
				return nil, err
			}
			return t.host.Notify(ctx, t.run, Notice{Title: in.Title, Body: in.Body, Tickets: in.Tickets, Key: in.Key})
		}),
		define(ToolProposeTicket, descProposeTicket, schemaProposeTicket, false, func(ctx context.Context, in proposeIn) (any, error) {
			if err := errors.Join(required("title", in.Title), required("idea", in.Idea)); err != nil {
				return nil, err
			}
			return t.host.ProposeTicket(ctx, t.run, TicketDraft(in))
		}),
	}
}

func (t *tools) submitQuestions(ctx context.Context, in questionsIn) (any, error) {
	if in.Purpose == "" {
		in.Purpose = domain.PurposeFollowUp
	}
	ok := false
	for _, p := range agentPurposes {
		ok = ok || p == in.Purpose
	}
	if !ok {
		return nil, fmt.Errorf("purpose %q is not one of requirement, design, follow_up, verify", in.Purpose)
	}
	if err := questions.Validate(in.Tree); err != nil {
		return nil, fmt.Errorf("fix the question tree and call submit_questions again: %w", err)
	}
	round, err := t.host.SubmitQuestions(ctx, t.run, in.Purpose, in.Tree, in.Files)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"round":   round,
		"message": "Questions posted. The user answers asynchronously; call stage_done now and end your turn. A later run continues with the answers.",
	}, nil
}

func (t *tools) submitPrototypes(ctx context.Context, in prototypesIn) (any, error) {
	if len(in.Prototypes) == 0 {
		return nil, errors.New("at least one prototype is required")
	}
	var errs []error
	names := map[string]bool{}
	for i, p := range in.Prototypes {
		if strings.TrimSpace(p.Name) == "" {
			errs = append(errs, fmt.Errorf("prototypes[%d]: name is required", i))
		} else if names[p.Name] {
			errs = append(errs, fmt.Errorf("prototypes[%d]: duplicate name %q", i, p.Name))
		}
		names[p.Name] = true
		if strings.TrimSpace(p.Branch) == "" {
			errs = append(errs, fmt.Errorf("prototypes[%d]: branch is required", i))
		}
		if strings.TrimSpace(p.Description) == "" {
			errs = append(errs, fmt.Errorf("prototypes[%d]: description is required", i))
		}
		if pv := p.Preview; pv != nil && (pv.Port <= 0 || pv.Port > 65535 || strings.TrimSpace(pv.Command) == "") {
			errs = append(errs, fmt.Errorf("prototypes[%d]: preview needs a command and a port", i))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return "prototypes saved", t.host.SubmitPrototypes(ctx, t.run, in.Prototypes)
}

func (t *tools) submitProof(ctx context.Context, in proofIn) (any, error) {
	if in.Verdict != "PASS" && in.Verdict != "FAIL" {
		return nil, fmt.Errorf("verdict must be PASS or FAIL, got %q", in.Verdict)
	}
	if err := required("report_markdown", in.Report); err != nil {
		return nil, err
	}
	// A file that cannot be read never blocks the proof: it is reported back
	// and its image shows as unavailable on the ticket.
	files := make([]string, 0, len(in.Files))
	var skipped []string
	for _, f := range in.Files {
		path, err := resolveFile(t.run.Workdir, t.run.Root, f)
		if err != nil {
			skipped = append(skipped, err.Error())
			continue
		}
		files = append(files, path)
	}
	notStored, err := t.host.SubmitProof(ctx, t.run, Proof{Verdict: in.Verdict, Report: in.Report, Files: files})
	if err != nil {
		return nil, err
	}
	if skipped = append(skipped, notStored...); len(skipped) > 0 {
		return "proof attached; these files were not stored:\n" + strings.Join(skipped, "\n"), nil
	}
	return "proof attached", nil
}
