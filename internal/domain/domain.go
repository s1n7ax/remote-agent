// Package domain holds the types shared by every part of Sprintmind. It does
// no I/O.
package domain

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Status is a ticket's board column.
type Status string

const (
	StatusBacklog    Status = "backlog"
	StatusNeedsInput Status = "needs_input"
	StatusReady      Status = "ready"
	StatusWorking    Status = "working"
	StatusWaiting    Status = "waiting"
	StatusInReview   Status = "in_review"
	StatusDone       Status = "done"
	StatusFailed     Status = "failed"
)

// Statuses lists every status in board order.
var Statuses = []Status{
	StatusBacklog, StatusNeedsInput, StatusReady, StatusWorking,
	StatusWaiting, StatusInReview, StatusDone, StatusFailed,
}

// Stage is the /ship step a ticket runs next.
type Stage string

const (
	StageExplore Stage = "explore"
	StageDesign  Stage = "design"
	StageBuild   Stage = "build"
	StageCI      Stage = "ci"
	StageFix     Stage = "fix"
	StageVerify  Stage = "verify"
	StageMerged  Stage = "merged"
	StageJob     Stage = "job"
	// StageManager is a Manager conversation; StageCheck the hidden
	// conversation a project's proactive board checks run in.
	StageManager Stage = "manager"
	StageCheck   Stage = "check"
)

// Kind tells a ticket from a scheduled job's run.
type Kind string

const (
	KindTicket Kind = "ticket"
	KindJob    Kind = "job"
	// KindManager is a Manager conversation (or a project's board-check
	// conversation): hidden from the board, with no issue, branch or /ship
	// stages.
	KindManager Kind = "manager"
)

// AgentKind names the harness that runs a ticket.
type AgentKind string

const (
	AgentClaude AgentKind = "claude"
	AgentPi     AgentKind = "pi"
	AgentFake   AgentKind = "fake"
)

// Platform is where a Pi run's model is served and paid for.
type Platform string

const (
	// PlatformChatGPT serves the model on a ChatGPT account's included
	// usage (Sign in with ChatGPT on pi's openai provider).
	PlatformChatGPT Platform = "chatgpt"
	// PlatformOpenRouter serves the model through OpenRouter, billed per
	// token.
	PlatformOpenRouter Platform = "openrouter"
)

// ChatGPTModelPrefix starts a Pi model value that runs on the ChatGPT plan:
// "chatgpt/gpt-6.2-sol" is OpenAI's "gpt-6.2-sol" on a ChatGPT account.
// Every other Pi model value is an OpenRouter model id, as it always was.
const ChatGPTModelPrefix = "chatgpt/"

// PiModel splits a Pi model value into its platform and the model id pi
// gets with --model.
func PiModel(model string) (Platform, string) {
	if id, ok := strings.CutPrefix(model, ChatGPTModelPrefix); ok {
		return PlatformChatGPT, id
	}
	return PlatformOpenRouter, model
}

// OnChatGPT reports whether a run of agent with model uses the ChatGPT plan.
func OnChatGPT(agent AgentKind, model string) bool {
	p, _ := PiModel(model)
	return agent == AgentPi && p == PlatformChatGPT
}

// Project is one GitHub repository.
type Project struct {
	ID            int64     `json:"id"`
	Name          string    `json:"name"`
	Repo          string    `json:"repo"` // owner/name
	DefaultBranch string    `json:"defaultBranch"`
	Agent         AgentKind `json:"agent"`
	Model         string    `json:"model"`
	Effort        string    `json:"effort"`
	// RunTimeoutMinutes stops a run that takes longer; 0 uses the server's
	// default.
	RunTimeoutMinutes int `json:"runTimeoutMinutes"`
	// ManagerChecks turns the Manager's proactive board checks on, every
	// ManagerCheckHours hours.
	ManagerChecks     bool `json:"managerChecks"`
	ManagerCheckHours int  `json:"managerCheckHours"`
	// CIWatch turns CI watch on: the app watches the project's chosen
	// GitHub Actions workflows on the default branch and opens a CI-failure
	// ticket when one fails.
	CIWatch   bool      `json:"ciWatch"`
	CreatedAt time.Time `json:"createdAt"`
}

// DefaultManagerCheckHours is how often a project's board is checked unless
// it sets its own interval.
const DefaultManagerCheckHours = 24

// Ticket is one card on a project's board.
type Ticket struct {
	ID          int64      `json:"id"`
	ProjectID   int64      `json:"projectId"`
	Kind        Kind       `json:"kind"`
	Title       string     `json:"title"`
	Idea        string     `json:"idea"`
	Status      Status     `json:"status"`
	Stage       Stage      `json:"stage"`
	Agent       AgentKind  `json:"agent"`
	Model       string     `json:"model"`
	Effort      string     `json:"effort"`
	Prototypes  bool       `json:"prototypes"`
	Issue       int        `json:"issue,omitempty"`
	Branch      string     `json:"branch,omitempty"`
	PR          int        `json:"pr,omitempty"`
	VerifiedSHA string     `json:"verifiedSha,omitempty"`
	Requirement string     `json:"requirement,omitempty"`
	Decisions   string     `json:"decisions,omitempty"`
	StatusNote  string     `json:"statusNote,omitempty"`
	StartAt     *time.Time `json:"startAt,omitempty"`
	WaitUntil   *time.Time `json:"waitUntil,omitempty"`
	// PlannedWait is the last planned wait of the ticket's current stage,
	// whose handover note its next run gets; nil when the stage has none.
	PlannedWait *PlannedWait `json:"plannedWait,omitempty"`
	// InPlannedWait is set while the ticket waits for PlannedWait's time;
	// a ticket waiting for a usage limit or for CI does not have it.
	InPlannedWait bool `json:"inPlannedWait,omitempty"`
	// NoProgressRuns is how many continued runs in a row ended in a planned
	// wait whose done number was not higher than the one before.
	NoProgressRuns int `json:"noProgressRuns,omitempty"`
	// ScheduleID is the schedule that created a job; 0 for a ticket, and
	// for a job whose schedule was deleted.
	ScheduleID int64 `json:"scheduleId,omitempty"`
	FixRounds  int   `json:"fixRounds"`
	// FixTrigger says why the ticket went to fix: ci_failed | conflict |
	// verify_failed | change_request.
	FixTrigger string `json:"fixTrigger,omitempty"`
	// FixHeadSHA is the PR head the ticket's current fix started from: a
	// different head while it waits in fix is a push that is not the
	// agent's, and sends it back to CI.
	FixHeadSHA string `json:"fixHeadSha,omitempty"`
	// LoopStage, LoopHead and LoopRuns are the loop guard's count: how many
	// runs of LoopStage in a row ended with the PR head at LoopHead.
	LoopStage   Stage   `json:"loopStage,omitempty"`
	LoopHead    string  `json:"loopHead,omitempty"`
	LoopRuns    int     `json:"loopRuns,omitempty"`
	SpendUSD    float64 `json:"spendUsd"`
	SpendCapUSD float64 `json:"spendCapUsd"`
	JobPrompt   string  `json:"jobPrompt,omitempty"`
	// WontDoAt is set while the ticket is closed as won't do: its status is
	// done and its stage is where it left off, so Reopen can continue.
	WontDoAt     *time.Time `json:"wontDoAt,omitempty"`
	WontDoReason string     `json:"wontDoReason,omitempty"`
	// WontDoClosedIssue and WontDoClosedPR record what won't do closed on
	// GitHub, so Reopen reopens exactly that.
	WontDoClosedIssue bool `json:"wontDoClosedIssue,omitempty"`
	WontDoClosedPR    bool `json:"wontDoClosedPr,omitempty"`
	// NoticeKey is set on a Manager conversation opened by a notice: the
	// notice's key.
	NoticeKey string `json:"noticeKey,omitempty"`
	// Origin says what created the ticket: empty for the user (or a
	// draft), OriginCIWatch for a CI-failure ticket.
	Origin Origin `json:"origin,omitempty"`
	// CIWorkflowID is the GitHub Actions workflow a CI-failure ticket was
	// opened for.
	CIWorkflowID int64 `json:"ciWorkflowId,omitempty"`
	// QueuedAt is when the ticket entered Ready; nil outside Ready. The
	// store sets it, and the start queue is ordered by it.
	QueuedAt *time.Time `json:"queuedAt,omitempty"`
	// Wait is why a ticket in Ready has not started; never stored, the
	// scheduler works it out on every pass.
	Wait      *WaitReason `json:"wait,omitempty"`
	CreatedAt time.Time   `json:"createdAt"`
	UpdatedAt time.Time   `json:"updatedAt"`
}

// PlannedWait is a pause between two runs of the same stage that the agent
// asked for, with what it leaves the next run (ADR 0021).
type PlannedWait struct {
	ID       int64 `json:"id"`
	TicketID int64 `json:"ticketId"`
	// RunID is the run that asked for it.
	RunID int64 `json:"runId"`
	Stage Stage `json:"stage"`
	// Reason is why the agent cannot go on now.
	Reason string `json:"reason"`
	// Done is how many Units are done, of Total when it is known.
	Done  float64  `json:"done"`
	Total *float64 `json:"total,omitempty"`
	Unit  string   `json:"unit,omitempty"`
	// Handover is the handover note, markdown.
	Handover string `json:"handover"`
	// ContinueAt is when the app continues the ticket; nil for straight away.
	ContinueAt *time.Time `json:"continueAt,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
}

// Progress says how much is done: "300 of 2,000 songs done".
func (w PlannedWait) Progress() string {
	s := groupDigits(w.Done)
	if w.Total != nil {
		s += " of " + groupDigits(*w.Total)
	}
	if w.Unit != "" {
		s += " " + w.Unit
	}
	return s + " done"
}

// groupDigits renders n with a comma between every three digits of its whole
// part: "2,000", "1,234.5".
func groupDigits(n float64) string {
	whole, frac, _ := strings.Cut(strconv.FormatFloat(n, 'f', -1, 64), ".")
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	if frac != "" {
		whole += "." + frac
	}
	return whole
}

// Origin says what created a ticket.
type Origin string

// OriginCIWatch marks a CI-failure ticket: CI watch created it, with no
// agent, for one failed workflow.
const OriginCIWatch Origin = "ci_watch"

// FromCIWatch reports whether the ticket is a CI-failure ticket, worked
// without the requirement and design rounds.
func (t Ticket) FromCIWatch() bool { return t.Origin == OriginCIWatch }

// WaitReason is the first thing that stops a queued ticket's run from
// starting, and since when the ticket has waited.
type WaitReason struct {
	Text  string    `json:"text"`
	Since time.Time `json:"since"`
}

// LinkKind is how a linked ticket relates to the ticket it is seen from.
type LinkKind string

const (
	// LinkDependsOn: this ticket runs no stage until the other is done.
	LinkDependsOn LinkKind = "depends_on"
	// LinkBlocks is a dependency seen from the ticket depended on.
	LinkBlocks LinkKind = "blocks"
	// LinkRelated is a two-way cross-reference that holds nothing back.
	LinkRelated LinkKind = "related"
)

// TicketLink is one link as seen from one of its two tickets; the fields
// describe the other ticket.
type TicketLink struct {
	ID         int64    `json:"id"`
	Kind       LinkKind `json:"kind"`
	TicketID   int64    `json:"ticketId"`
	Title      string   `json:"title"`
	Issue      int      `json:"issue,omitempty"`
	Status     Status   `json:"status,omitempty"` // empty once deleted
	StatusNote string   `json:"statusNote,omitempty"`
	Deleted    bool     `json:"deleted,omitempty"`
	// WontDo: the other ticket is closed as won't do; it sits in done but
	// its PR was never merged.
	WontDo bool `json:"wontDo,omitempty"`
	// NeedsUpdate marks a dependency added after the dependent's branch was
	// cut: the dependent's next run first merges the base branch.
	NeedsUpdate bool `json:"-"`
}

// Ref names a linked ticket the way the user sees it: its issue number, or
// its ticket id when it has no issue.
func (l TicketLink) Ref() string {
	if l.Issue != 0 {
		return fmt.Sprintf("#%d", l.Issue)
	}
	return fmt.Sprintf("ticket %d", l.TicketID)
}

// Finished reports whether a dependency no longer holds its dependent back.
func (l TicketLink) Finished() bool { return !l.Deleted && !l.WontDo && l.Status == StatusDone }

// WontDo reports whether the ticket is closed as won't do.
func (t Ticket) WontDo() bool { return t.WontDoAt != nil }

// QuestionKind is how a question is answered.
type QuestionKind string

const (
	QuestionSingle  QuestionKind = "single"
	QuestionMulti   QuestionKind = "multi"
	QuestionText    QuestionKind = "text"
	QuestionConfirm QuestionKind = "confirm"
)

// Preview is an optional artifact shown with an option.
type Preview struct {
	Markdown string `json:"markdown,omitempty"`
	Image    string `json:"image,omitempty"` // artifact id
	URL      string `json:"url,omitempty"`   // live preview link
}

// Option is one answer of a choice question.
type Option struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Description string   `json:"description,omitempty"`
	Recommended bool     `json:"recommended,omitempty"`
	Preview     *Preview `json:"preview,omitempty"`
	// Action is what choosing the option makes the app do instead of
	// resuming the round's stage: OptionReverify, or empty.
	Action string `json:"action,omitempty"`
}

// OptionReverify is the action of a fix round's "Run verify again" option:
// the ticket goes back through CI to verify instead of to another fix run.
const OptionReverify = "reverify"

// Condition decides whether a question is visible. Exactly one of the forms is
// set: Question+AnyOf, All, Any or Not.
type Condition struct {
	Question string       `json:"question,omitempty"`
	AnyOf    []string     `json:"anyOf,omitempty"`
	Answered bool         `json:"answered,omitempty"`
	All      []*Condition `json:"all,omitempty"`
	Any      []*Condition `json:"any,omitempty"`
	Not      *Condition   `json:"not,omitempty"`
}

// Question is one node of a question tree.
type Question struct {
	ID         string       `json:"id"`
	Kind       QuestionKind `json:"kind"`
	Title      string       `json:"title"`
	Context    string       `json:"context,omitempty"`
	Options    []Option     `json:"options,omitempty"`
	AllowOther *bool        `json:"allowOther,omitempty"`
	ShowIf     *Condition   `json:"showIf,omitempty"`
}

// OtherAllowed reports whether a free-text answer is accepted.
func (q Question) OtherAllowed() bool {
	if q.AllowOther != nil {
		return *q.AllowOther
	}
	return true
}

// Purpose says what a round's answers feed.
type Purpose string

const (
	PurposeRequirement Purpose = "requirement"
	PurposeDesign      Purpose = "design"
	PurposeFollowUp    Purpose = "follow_up"
	PurposeSpendCap    Purpose = "spend_cap"
	PurposeVerify      Purpose = "verify"
)

// QuestionTree is one round of questions on a ticket.
type QuestionTree struct {
	Purpose   Purpose    `json:"purpose,omitempty"`
	Title     string     `json:"title"`
	Intro     string     `json:"intro,omitempty"`
	Questions []Question `json:"questions"`
}

// Answer is the user's answer to one question.
type Answer struct {
	OptionIDs []string `json:"optionIds,omitempty"`
	Text      string   `json:"text,omitempty"`
}

// Empty reports whether the answer carries nothing.
func (a Answer) Empty() bool { return len(a.OptionIDs) == 0 && a.Text == "" }

// Round is a question tree posted on a ticket plus its answers.
type Round struct {
	TicketID int64             `json:"ticketId"`
	N        int               `json:"n"`
	Purpose  Purpose           `json:"purpose"`
	Stage    Stage             `json:"stage"` // stage to resume when complete
	Tree     QuestionTree      `json:"tree"`
	Answers  map[string]Answer `json:"answers"`
	// Files are artifact ids the agent attached to the round (a workflow
	// patch), shown as download links above its questions.
	Files       []string   `json:"files,omitempty"`
	CompletedAt *time.Time `json:"completedAt,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
}

// RunStatus is a run's lifecycle state.
type RunStatus string

const (
	RunQueued    RunStatus = "queued"
	RunRunning   RunStatus = "running"
	RunPaused    RunStatus = "paused"
	RunSucceeded RunStatus = "succeeded"
	RunFailed    RunStatus = "failed"
	RunStopped   RunStatus = "stopped"
	RunLimited   RunStatus = "limited" // ended by a usage limit; will be retried
	RunCapped    RunStatus = "capped"  // ended by a spend cap
)

// Run is one agent process working one stage of a ticket.
type Run struct {
	ID         int64      `json:"id"`
	TicketID   int64      `json:"ticketId"`
	Stage      Stage      `json:"stage"`
	Agent      AgentKind  `json:"agent"`
	Model      string     `json:"model"`
	Effort     string     `json:"effort"`
	AccountID  int64      `json:"accountId,omitempty"`
	SessionID  string     `json:"sessionId,omitempty"`
	Status     RunStatus  `json:"status"`
	Summary    string     `json:"summary,omitempty"`
	Error      string     `json:"error,omitempty"`
	CostUSD    float64    `json:"costUsd"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
	// PausedMs is the time the run sat paused, in milliseconds, not counting
	// a pause still open; PausedAt is when the open pause began. A run's
	// working time is from StartedAt to FinishedAt (or now) less both.
	PausedMs int64      `json:"pausedMs"`
	PausedAt *time.Time `json:"pausedAt,omitempty"`
}

// Pause opens a pause at at; a pause already open stays as it is.
func (r *Run) Pause(at time.Time) {
	if r.PausedAt == nil {
		r.PausedAt = &at
	}
}

// Unpause closes the open pause at at, adding its span to PausedMs.
func (r *Run) Unpause(at time.Time) {
	if r.PausedAt == nil {
		return
	}
	if d := at.Sub(*r.PausedAt); d > 0 {
		r.PausedMs += d.Milliseconds()
	}
	r.PausedAt = nil
}

// EventKind classifies a run log line.
type EventKind string

const (
	EventText       EventKind = "text"
	EventThinking   EventKind = "thinking"
	EventToolCall   EventKind = "tool_call"
	EventToolResult EventKind = "tool_result"
	EventUser       EventKind = "user"   // a message the user sent
	EventSystem     EventKind = "system" // app notes: started, limited, resumed…
	EventError      EventKind = "error"
)

// RunEvent is one line of a run's live log.
type RunEvent struct {
	ID        int64           `json:"id"`
	RunID     int64           `json:"runId"`
	Kind      EventKind       `json:"kind"`
	Text      string          `json:"text"`
	Data      json.RawMessage `json:"data,omitempty"`
	CreatedAt time.Time       `json:"createdAt"`
}

// MessageData is the Data of an EventUser line whose sender gave a key or had
// a ticket open.
type MessageData struct {
	// Key tells the message from every other, so a retry is recognised.
	Key string `json:"key,omitempty"`
	// Conversation is the key of the Manager conversation the message was
	// written to open.
	Conversation string `json:"conversation,omitempty"`
	// Ticket is the ID of the ticket on the user's screen when they sent the
	// Manager the message.
	Ticket int64 `json:"ticket,omitempty"`
}

// AccountKind says which subscription an account logs in to.
type AccountKind string

const (
	// AccountClaude is a Claude Pro/Max subscription, for Claude runs.
	AccountClaude AccountKind = "claude"
	// AccountChatGPT is a ChatGPT plan, for Pi runs on the ChatGPT plan.
	AccountChatGPT AccountKind = "chatgpt"
)

// Label is how the app names the kind to the user.
func (k AccountKind) Label() string {
	if k == AccountChatGPT {
		return "ChatGPT"
	}
	return "Claude"
}

// Account is a subscription login runs use and rotate between.
type Account struct {
	ID            int64       `json:"id"`
	Kind          AccountKind `json:"kind"`
	Label         string      `json:"label"`
	Priority      int         `json:"priority"`
	ExhaustedTill *time.Time  `json:"exhaustedTill,omitempty"`
	Warning       bool        `json:"warning"`
	Utilization   float64     `json:"utilization"`
	// NeedsSignIn is set when the provider rejected the account's sign-in
	// (revoked, or signed out); runs skip it until the user signs in again.
	NeedsSignIn bool      `json:"needsSignIn"`
	CreatedAt   time.Time `json:"createdAt"`
}

// GitHubToken is a GitHub token added in the app, without its secret. It
// reaches the repositories of one owner; the owner, repositories and expiry
// are read from GitHub.
type GitHubToken struct {
	ID    int64  `json:"id"`
	Label string `json:"label"`
	Owner string `json:"owner"`
	// Repos are the repositories ("owner/name") it reaches.
	Repos []string `json:"repos"`
	// ExpiresAt is nil for a token that never expires.
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	// Broken is set while GitHub rejects the token; Error says why.
	Broken    bool       `json:"broken"`
	Error     string     `json:"error,omitempty"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
	// ExpiryWarned is the expiry date a warning was already sent for.
	ExpiryWarned *time.Time `json:"-"`
	CreatedAt    time.Time  `json:"createdAt"`
}

// GitHubRepoGroup is one owner's repositories in the Add project list.
type GitHubRepoGroup struct {
	Owner string       `json:"owner"`
	Repos []GitHubRepo `json:"repos"`
}

// GitHubRepo is one repository a token reaches.
type GitHubRepo struct {
	Repo string `json:"repo"`
	// ProjectID is the project already on the board for it, if any.
	ProjectID int64 `json:"projectId,omitempty"`
}

// NewProject is the New project form: the GitHub repository to create, and
// the project's defaults for new tickets.
type NewProject struct {
	// Owner is the GitHub token owner (the user's account or an
	// organization) the repository is created under.
	Owner       string `json:"owner"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Private is true when left out: a repository is private unless the
	// user asks for a public one.
	Private *bool     `json:"private"`
	Agent   AgentKind `json:"agent"`
	Model   string    `json:"model"`
	Effort  string    `json:"effort"`
}

// CreatedRepo is a repository New project created, and what the app learned
// creating it.
type CreatedRepo struct {
	// Repo is "owner/name" as GitHub stored it (GitHub rewrites some names).
	Repo          string
	DefaultBranch string
	HTMLURL       string
	Private       bool
	// Org is set when the owner is an organization.
	Org bool
	// Token is the label of the GitHub token that created it; Reaches is
	// whether that token reaches it now (a token limited to selected
	// repositories may not).
	Token   string
	Reaches bool
}

// SetupStep is a repository setting left to do on GitHub after New project.
type SetupStep struct {
	Title  string `json:"title"`
	Detail string `json:"detail"`
	URL    string `json:"url"`
}

// NewProjectResult is the project New project put on the board, and what is
// still left to set up on GitHub.
type NewProjectResult struct {
	Project Project     `json:"project"`
	ToDo    []SetupStep `json:"todo"`
}

// Schedule is a recurring job on a project.
type Schedule struct {
	ID        int64      `json:"id"`
	ProjectID int64      `json:"projectId"`
	Name      string     `json:"name"`
	Cron      string     `json:"cron"`
	Prompt    string     `json:"prompt"`
	Agent     AgentKind  `json:"agent"`
	Model     string     `json:"model"`
	Effort    string     `json:"effort"`
	Enabled   bool       `json:"enabled"`
	LastRunAt *time.Time `json:"lastRunAt,omitempty"`
	NextRunAt *time.Time `json:"nextRunAt,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
	// HeldBy is the unfinished job with a planned wait that makes the app
	// skip the schedule's due times; never stored, worked out when listed.
	HeldBy *ScheduleHold `json:"heldBy,omitempty"`
}

// ScheduleHold names the job that holds a schedule.
type ScheduleHold struct {
	TicketID int64  `json:"ticketId"`
	Title    string `json:"title"`
}

// Artifact is a file a run produced: a screenshot, a report.
type Artifact struct {
	ID        string    `json:"id"`
	TicketID  int64     `json:"ticketId"`
	RunID     int64     `json:"runId"`
	Name      string    `json:"name"`
	MIME      string    `json:"mime"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"createdAt"`
}

// TicketImage is an image the user attached to a ticket. N is its number on
// the ticket; numbers are never reused, so removing image 2 of 3 leaves 1
// and 3.
type TicketImage struct {
	N          int       `json:"n"`
	ArtifactID string    `json:"artifactId"`
	Name       string    `json:"name"`
	MIME       string    `json:"mime"`
	Size       int64     `json:"size"`
	CreatedAt  time.Time `json:"createdAt"`
}

// ChangeRequest is what the user asked to change on a ticket in review: a
// note, and the numbers of the ticket images sent with it. N counts a
// ticket's change requests from 1.
type ChangeRequest struct {
	TicketID  int64     `json:"ticketId"`
	N         int       `json:"n"`
	Note      string    `json:"note"`
	Images    []int     `json:"images"`
	CreatedAt time.Time `json:"createdAt"`
}

// MaxTicketImages is how many images a ticket may have at once, and
// MaxImageSize the largest image in bytes.
const (
	MaxTicketImages = 10
	MaxImageSize    = 20 << 20
)

// Prototype is one option the user picks from.
type Prototype struct {
	Name        string            `json:"name"`
	Branch      string            `json:"branch"`
	Description string            `json:"description"`
	Artifacts   []string          `json:"artifacts,omitempty"` // screenshot artifact ids
	Preview     *PrototypePreview `json:"preview,omitempty"`
}

// PrototypePreview is how to run a prototype for the live preview.
type PrototypePreview struct {
	Command string `json:"command"`
	Port    int    `json:"port"`
}

// Proof is the test evidence attached to a ticket.
type Proof struct {
	TicketID  int64     `json:"ticketId"`
	RunID     int64     `json:"runId"`
	Verdict   string    `json:"verdict"` // PASS | FAIL
	Report    string    `json:"report"`  // markdown, may reference artifact ids
	Files     []string  `json:"files"`   // artifact ids
	CreatedAt time.Time `json:"createdAt"`
}

// NotifyEvent is a kind of push notification.
type NotifyEvent string

const (
	NotifyQuestions NotifyEvent = "questions_waiting"
	NotifyPRReady   NotifyEvent = "pr_ready"
	NotifyRunFailed NotifyEvent = "run_failed"
	NotifyPaused    NotifyEvent = "run_paused"
	NotifyLimited   NotifyEvent = "usage_limited"
	NotifyJobDone   NotifyEvent = "job_done"
	NotifyMerged    NotifyEvent = "merged"
	NotifyNotice    NotifyEvent = "manager_notice"
	NotifyToken     NotifyEvent = "github_token"
	NotifySkills    NotifyEvent = "skills_update"
	NotifyCIFailure NotifyEvent = "ci_failure"
	// NotifyPlannedWait: a run ended in a planned wait.
	NotifyPlannedWait NotifyEvent = "planned_wait"
)

// NotifyEvents lists every notification kind with its default.
var NotifyEvents = map[NotifyEvent]bool{
	NotifyQuestions: true,
	NotifyPRReady:   true,
	NotifyRunFailed: true,
	NotifyPaused:    true,
	NotifyLimited:   false,
	NotifyJobDone:   false,
	NotifyMerged:    false,
	NotifyNotice:    true,
	NotifyToken:     true,
	NotifySkills:    true,
	NotifyCIFailure: true,

	NotifyPlannedWait: false,
}

// Notice is a problem a board check reported. Key identifies the problem
// (the same problem keeps its key); Body is what the user was told.
type Notice struct {
	ProjectID      int64     `json:"projectId"`
	Key            string    `json:"key"`
	Title          string    `json:"title"`
	Body           string    `json:"body"`
	Tickets        []int64   `json:"tickets"`
	ConversationID int64     `json:"conversationId"`
	CheckRunID     int64     `json:"checkRunId"` // the last check that reported it
	CreatedAt      time.Time `json:"createdAt"`
}

// TicketDraft is a ticket the Manager wrote in a conversation for the user
// to create with one tap (ADR 0010). It changes nothing on the board or
// GitHub until the user creates it. Empty Agent, Model and Effort mean the
// project's defaults.
type TicketDraft struct {
	ID             int64     `json:"id"`
	ConversationID int64     `json:"conversationId"`
	Title          string    `json:"title"`
	Idea           string    `json:"idea"`
	Agent          AgentKind `json:"agent,omitempty"`
	Model          string    `json:"model,omitempty"`
	Effort         string    `json:"effort,omitempty"`
	Prototypes     bool      `json:"prototypes"`
	// TicketID is the ticket created from the draft; 0 until then.
	TicketID int64 `json:"ticketId,omitempty"`
	// ReplacedBy is the draft the Manager redid this one as; a replaced
	// draft can no longer be created.
	ReplacedBy int64 `json:"replacedBy,omitempty"`
	// Error is why the last Create failed.
	Error     string    `json:"error,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	// Links are the draft's links as seen from it: its own, and those other
	// drafts of the conversation have to it (ADR 0014).
	Links []DraftLink `json:"links,omitempty"`
}

// DraftLink is one link of a ticket draft as seen from it; the fields
// describe the other end: a ticket of the project (TicketID), or another
// draft of the conversation that is not a ticket yet (DraftID, its newest
// version). A draft that became a ticket reads as that ticket.
type DraftLink struct {
	Kind     LinkKind `json:"kind"`
	TicketID int64    `json:"ticketId,omitempty"`
	DraftID  int64    `json:"draftId,omitempty"`
	Title    string   `json:"title"`
	Issue    int      `json:"issue,omitempty"`
	Status   Status   `json:"status,omitempty"`
	// Deleted: the linked ticket was deleted; the draft cannot be created
	// until the Manager redoes it.
	Deleted bool `json:"deleted,omitempty"`
}

// Ref names the other end the way the user sees it.
func (l DraftLink) Ref() string {
	if l.DraftID != 0 {
		return fmt.Sprintf("draft %q", l.Title)
	}
	return TicketLink{TicketID: l.TicketID, Issue: l.Issue}.Ref()
}

// NewDraftLink is a link the Manager gives a draft: Kind is how the other
// end relates to the draft, and exactly one of Ticket (a ticket id) and
// Draft (a draft id of the same conversation) is set.
type NewDraftLink struct {
	Kind   LinkKind `json:"kind"`
	Ticket int64    `json:"ticket,omitempty"`
	Draft  int64    `json:"draft,omitempty"`
}

// AppMCPServer is the name of the app's own MCP server, which agents see in
// every tool call (mcp__sprintmind__<tool>). No other server may take it.
const AppMCPServer = "sprintmind"

// MCPKind is how the app reaches an added MCP server.
type MCPKind string

const (
	// MCPCommand is a local program the app starts for each run.
	MCPCommand MCPKind = "command"
	// MCPRemote is a remote server reached by URL, with stored headers.
	MCPRemote MCPKind = "remote"
	// MCPSignIn is a remote server that needs a browser sign-in (OAuth).
	MCPSignIn MCPKind = "sign_in"
)

// MCPSignInStatus is where a sign-in server's login stands.
type MCPSignInStatus string

const (
	MCPNeedsSignIn   MCPSignInStatus = "needs_sign_in"
	MCPSignedIn      MCPSignInStatus = "signed_in"
	MCPSignInExpired MCPSignInStatus = "sign_in_expired"
)

// AddedMCPServer is an MCP server added in Settings (ADR 0017). It never
// carries a secret: Env and Headers list only the names of the values set.
type AddedMCPServer struct {
	Name    string   `json:"name"`
	Kind    MCPKind  `json:"kind"`
	Command string   `json:"command,omitempty"`
	Args    []string `json:"args"`
	URL     string   `json:"url,omitempty"`
	// Env and Headers name the environment values and headers set; their
	// values are MCP secrets.
	Env     []string `json:"env"`
	Headers []string `json:"headers"`
	// ClientID and ClientSecretSet describe a pre-registered OAuth client
	// of a sign-in server; empty means dynamic client registration.
	ClientID        string `json:"clientId,omitempty"`
	ClientSecretSet bool   `json:"clientSecretSet"`
	// Browser marks a server that drives a browser: only the run holding
	// the browser slot gets it.
	Browser bool `json:"browser"`
	// SignIn is a sign-in server's login state; SignInError says why the
	// last sign-in or refresh failed.
	SignIn      MCPSignInStatus `json:"signIn,omitempty"`
	SignInError string          `json:"signInError,omitempty"`
	// Version goes up on every edit; a running run keeps the version it
	// started with.
	Version   int64     `json:"version"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// MCPSecrets are an added server's secret values. They never leave the app:
// no API returns them and no run sees them.
type MCPSecrets struct {
	Env          map[string]string `json:"env,omitempty"`
	Headers      map[string]string `json:"headers,omitempty"`
	ClientSecret string            `json:"clientSecret,omitempty"`
}

// MCPOAuth is a sign-in server's OAuth client and tokens, all MCP secrets.
type MCPOAuth struct {
	ClientID     string    `json:"clientId"`
	ClientSecret string    `json:"clientSecret,omitempty"`
	AuthURL      string    `json:"authUrl"`
	TokenURL     string    `json:"tokenUrl"`
	AuthStyle    int       `json:"authStyle"`
	Scopes       []string  `json:"scopes,omitempty"`
	AccessToken  string    `json:"accessToken"`
	RefreshToken string    `json:"refreshToken,omitempty"`
	TokenType    string    `json:"tokenType,omitempty"`
	Expiry       time.Time `json:"expiry"`
}

// ConfiguredMCPServer is an MCP server set in the server config (the NixOS
// module), shown read-only next to the added ones.
type ConfiguredMCPServer struct {
	Name    string  `json:"name"`
	Kind    MCPKind `json:"kind"`
	Browser bool    `json:"browser"`
}
