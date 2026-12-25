package mcpserver

import (
	"context"
	"time"

	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/github"
)

// Run is the agent run a bearer token belongs to.
type Run struct {
	ID       int64
	TicketID int64
	Stage    domain.Stage
	// Workdir is the absolute directory the run works in; relative file
	// paths the agent passes resolve against it.
	Workdir string
	// Root is the directory those files must resolve (after symlinks)
	// inside; Workdir when empty.
	Root string
	// Tools limits the tools the run sees; empty means every tool of
	// ToolNames. Names are the Tool* constants.
	Tools []string
	// Manager marks a Manager run: it must list its tools, and only the
	// read tools, notify and propose_ticket may be among them (ADR 0010).
	Manager bool
	// Expires, when set, makes the token invalid afterwards.
	Expires time.Time
}

// Preview asks the host to serve a dev server for the user.
type Preview struct {
	Branch  string // optional: the branch the preview shows (prototypes)
	Command string // shell command that starts the server in Workdir
	Port    int    // port the command listens on
}

// Proof is a run's test evidence. Files are absolute paths inside Workdir.
type Proof struct {
	Verdict string // PASS | FAIL
	Report  string // markdown
	Files   []string
}

// NewPR is a pull request the agent asks to open from the ticket's branch.
type NewPR struct {
	Title string
	Body  string
	Draft bool
}

// Pushed reports a branch push.
type Pushed struct {
	Branch string `json:"branch"`
	SHA    string `json:"sha"`
}

// Notice is a problem a board check reports to the user.
type Notice struct {
	Title   string
	Body    string
	Tickets []int64
	// Key names the problem; the same problem keeps the same key.
	Key string
}

// TicketDraft is a ticket the Manager drafts for the user to create.
// Empty Agent, Model and Effort mean the project's defaults; Replaces is
// the draft it redoes; Links are its links to tickets and other drafts.
type TicketDraft struct {
	Title      string
	Idea       string
	Agent      domain.AgentKind
	Model      string
	Effort     string
	Prototypes bool
	Replaces   int64
	Links      []domain.NewDraftLink
}

// Host carries out tool calls; the orchestrator implements it. Inputs are
// validated before the host sees them. An error is shown to the agent as the
// tool's error text, so it should say what to do differently.
type Host interface {
	// SubmitQuestions posts a validated question round on the ticket, with
	// files (artifact ids) attached, and returns its round number.
	SubmitQuestions(ctx context.Context, run Run, purpose domain.Purpose, tree domain.QuestionTree, files []string) (round int, err error)
	// SubmitRequirement stores the ticket's requirement (markdown).
	SubmitRequirement(ctx context.Context, run Run, markdown string) error
	// SubmitDecisions stores the ticket's design decisions (markdown).
	SubmitDecisions(ctx context.Context, run Run, markdown string) error
	// SubmitPrototypes records prototype options for the user to pick from.
	SubmitPrototypes(ctx context.Context, run Run, prototypes []domain.Prototype) error
	// StartPreview starts (or restarts) a preview server and returns the URL
	// the user opens.
	StartPreview(ctx context.Context, run Run, p Preview) (url string, err error)
	// SubmitProof attaches test evidence to the ticket. A file that cannot
	// be stored does not fail it; skipped lists each such file and why.
	SubmitProof(ctx context.Context, run Run, p Proof) (skipped []string, err error)
	// UploadArtifact stores the file at path (absolute, inside Workdir).
	UploadArtifact(ctx context.Context, run Run, path string) (domain.Artifact, error)
	// PushBranch pushes the ticket's goal branch (never the default branch).
	PushBranch(ctx context.Context, run Run) (Pushed, error)
	// OpenPR opens the ticket's pull request from its goal branch.
	OpenPR(ctx context.Context, run Run, pr NewPR) (github.Pull, error)
	// UpdatePR replaces the ticket's pull request description.
	UpdatePR(ctx context.Context, run Run, number int, body string) (github.Pull, error)
	// CIStatus reports CI on the head of the ticket's pull request.
	CIStatus(ctx context.Context, run Run, number int) (github.Checks, error)
	// CILogs returns the failure log of the named check on that head.
	CILogs(ctx context.Context, run Run, number int, check string) (string, error)
	// GetIssue returns the ticket's GitHub issue.
	GetIssue(ctx context.Context, run Run, number int) (github.Issue, error)
	// Comment posts on the ticket's pull request, or its issue when there is
	// no pull request yet.
	Comment(ctx context.Context, run Run, number int, body string) (github.Comment, error)
	// ListPulls lists the project's open pull requests.
	ListPulls(ctx context.Context, run Run) ([]github.Pull, error)
	// GetTicket returns the run's ticket with its rounds, answers and proof.
	GetTicket(ctx context.Context, run Run) (any, error)
	// CreateIssue opens an issue in the project.
	CreateIssue(ctx context.Context, run Run, title, body string) (github.Issue, error)
	// NothingToFix ends a fix run without a push: the ticket goes back to
	// CI on the PR's current head.
	NothingToFix(ctx context.Context, run Run, reason string) error
	// ContinueLater records that the run's stage goes on in a new run at
	// w.ContinueAt (nil: straight away), with w's handover note and progress.
	ContinueLater(ctx context.Context, run Run, w domain.PlannedWait) (domain.PlannedWait, error)
	// StageDone ends the run's stage with a summary.
	StageDone(ctx context.Context, run Run, summary string) error

	// Board lists every ticket and job of the run's project.
	Board(ctx context.Context, run Run) (any, error)
	// TicketInfo returns everything on one ticket of the run's project.
	TicketInfo(ctx context.Context, run Run, id int64) (any, error)
	// RunLog returns log lines of one run of the project.
	RunLog(ctx context.Context, run Run, runID int64, offset, limit int, grep string) (any, error)
	// OpenFile copies one file of a ticket of the run's project into the
	// run's own workdir for the agent to read; it changes nothing.
	OpenFile(ctx context.Context, run Run, ticketID int64, fileID string) (any, error)
	// Search finds the project's tickets matching every word of query.
	Search(ctx context.Context, run Run, query string) (any, error)
	// Notify reports a problem the board check found.
	Notify(ctx context.Context, run Run, n Notice) (string, error)
	// ProposeTicket saves a ticket draft on the run's conversation; it
	// creates nothing.
	ProposeTicket(ctx context.Context, run Run, d TicketDraft) (any, error)
}
