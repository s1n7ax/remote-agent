package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/questions"
	"github.com/s1n7ax/sprintmind/internal/store"
)

// ErrInvalid wraps a request the user (or agent) got wrong.
var ErrInvalid = errors.New("invalid request")

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// NewTicket is what the user gives to create a ticket.
type NewTicket struct {
	Idea       string           `json:"idea"`
	Title      string           `json:"title"`
	Agent      domain.AgentKind `json:"agent"`
	Model      string           `json:"model"`
	Effort     string           `json:"effort"`
	Prototypes bool             `json:"prototypes"`
	Start      bool             `json:"start"`
	StartAt    *time.Time       `json:"startAt"`
	// Images are upload ids (UploadImage), attached as images 1..n.
	Images []string `json:"images"`
	// DependsOn, Related and Blocks are tickets of the same project to link
	// the new ticket to; a blocked ticket depends on the new one.
	DependsOn []int64 `json:"dependsOn"`
	Related   []int64 `json:"related"`
	Blocks    []int64 `json:"blocks"`
}

// links lists the new ticket's links.
func (in NewTicket) links() []NewLink {
	var out []NewLink
	for _, id := range in.DependsOn {
		out = append(out, NewLink{To: id, Kind: domain.LinkDependsOn})
	}
	for _, id := range in.Related {
		out = append(out, NewLink{To: id, Kind: domain.LinkRelated})
	}
	// Last: addNewLinks checks them for loops against the dependencies.
	for _, id := range in.Blocks {
		out = append(out, NewLink{To: id, Kind: domain.LinkBlocks})
	}
	return out
}

// checkNewLoop refuses a new ticket that would depend on a ticket that
// depends, directly or through others, on a ticket the new one blocks.
func (o *Orchestrator) checkNewLoop(ctx context.Context, projectID int64, in NewTicket) error {
	if len(in.Blocks) == 0 || len(in.DependsOn) == 0 {
		return nil
	}
	deps, err := o.st.Dependencies(ctx, projectID)
	if err != nil {
		return err
	}
	for _, d := range in.DependsOn {
		for _, b := range in.Blocks {
			path := depPath(deps, d, b)
			if path == nil {
				continue
			}
			names := o.ticketNames(ctx, path)
			if len(path) == 1 {
				return invalid("that would make a dependency loop: the new ticket cannot both depend on and block %s", names[0])
			}
			return invalid("that would make a dependency loop: %s, which would depend on the new ticket", loopText(names))
		}
	}
	return nil
}

// titleFrom derives a short title from the idea's first line.
func titleFrom(idea string) string {
	line := strings.TrimSpace(strings.SplitN(strings.TrimSpace(idea), "\n", 2)[0])
	if r := []rune(line); len(r) > 72 {
		line = strings.TrimSpace(string(r[:71])) + "…"
	}
	return line
}

// CreateTicket creates a ticket and its GitHub issue.
func (o *Orchestrator) CreateTicket(ctx context.Context, projectID int64, in NewTicket) (domain.Ticket, error) {
	if strings.TrimSpace(in.Idea) == "" {
		return domain.Ticket{}, invalid("the idea is empty")
	}
	p, err := o.st.Project(ctx, projectID)
	if err != nil {
		return domain.Ticket{}, err
	}
	if o.isDeleting(p.ID) {
		return domain.Ticket{}, errProjectDeleting
	}
	// It is created in the backlog with no start time, so the scheduler
	// cannot start it before its links exist.
	t := domain.Ticket{
		ProjectID: p.ID, Kind: domain.KindTicket, Idea: strings.TrimSpace(in.Idea), Title: strings.TrimSpace(in.Title),
		Status: domain.StatusBacklog, Stage: domain.StageExplore,
		Agent: in.Agent, Model: in.Model, Effort: in.Effort, Prototypes: in.Prototypes,
		SpendCapUSD: o.DefaultTicketCap(ctx),
	}
	links := in.links()
	seen := map[NewLink]bool{}
	for _, l := range links {
		if seen[l] {
			return domain.Ticket{}, invalid("ticket %d is listed twice", l.To)
		}
		seen[l] = true
		if _, err := o.linkTarget(ctx, t, l); err != nil {
			return domain.Ticket{}, err
		}
	}
	if err := o.checkNewLoop(ctx, p.ID, in); err != nil {
		return domain.Ticket{}, err
	}
	if t.Title == "" {
		t.Title = titleFrom(t.Idea)
	}
	if t.Agent == "" {
		t.Agent, t.Model, t.Effort = p.Agent, p.Model, p.Effort
	}
	// The images go in with the ticket, so its first run never starts
	// without them.
	t, err = o.st.CreateTicketWithImages(ctx, t, in.Images)
	switch {
	case errors.Is(err, store.ErrTooManyImages):
		return domain.Ticket{}, invalid("%v", err)
	case errors.Is(err, store.ErrNotFound):
		return t, invalid("an image upload is missing or expired; add the image again")
	}
	if err != nil {
		return t, err
	}
	if err := o.addNewLinks(ctx, t, links); err != nil {
		return t, err
	}
	if n, err := o.gh.CreateIssue(ctx, p.Repo, t.Title, issueBody(t, len(in.Images))); err != nil {
		o.log.Warn("create issue", "ticket", t.ID, "err", err)
		t.StatusNote = "could not create the GitHub issue: " + err.Error()
	} else {
		t.Issue = n
	}
	issue, note := t.Issue, t.StatusNote
	if t, err = o.mutate(ctx, t.ID, func(c *domain.Ticket) {
		c.Issue = issue
		if note != "" {
			c.StatusNote = note
		}
		c.StartAt = in.StartAt
		if in.Start {
			c.Status = domain.StatusReady
		}
	}); err != nil {
		return t, err
	}
	if len(links) > 0 {
		ids := []int64{t.ID}
		for _, l := range links {
			ids = append(ids, l.To)
		}
		o.linksChanged(ctx, ids...)
	}
	o.bus.Publish(Message{Type: "board", ProjectID: p.ID})
	o.Kick()
	return t, nil
}

// TicketPatch holds the fields the user may change on a ticket. Title and
// Idea only while no run has ever started on it (EditRefusal).
type TicketPatch struct {
	Title      *string           `json:"title"`
	Idea       *string           `json:"idea"`
	Agent      *domain.AgentKind `json:"agent"`
	Model      *string           `json:"model"`
	Effort     *string           `json:"effort"`
	Prototypes *bool             `json:"prototypes"`
	StartAt    *time.Time        `json:"startAt"`
	ClearStart bool              `json:"clearStartAt"`
	SpendCap   *float64          `json:"spendCapUsd"`
}

// ErrStarted refuses an edit of the title or idea of a ticket a run has
// started on.
var ErrStarted = errors.New("the ticket has already started")

// issueSyncNote prefixes the status note left when an edit could not reach
// the GitHub issue.
const issueSyncNote = "could not update the GitHub issue: "

// EditRefusal says why the ticket's title and idea cannot be edited, or nil
// when they can: it is a ticket (not a job or a Manager conversation) and no
// run of it is starting, active, or ever reached its start.
func (o *Orchestrator) EditRefusal(ctx context.Context, t domain.Ticket) error {
	if t.Kind != domain.KindTicket {
		return invalid("only a ticket's title and idea can be edited")
	}
	o.mu.Lock()
	busy := o.active[t.ID] != nil || o.opening[t.ID] > 0
	o.mu.Unlock()
	if busy {
		return fmt.Errorf("%w: a run has started on it, so its title and idea can no longer be edited", ErrStarted)
	}
	started, err := o.st.EverStarted(ctx, t.ID)
	if err != nil {
		return err
	}
	if started {
		return fmt.Errorf("%w: its title and idea can no longer be edited", ErrStarted)
	}
	return nil
}

// PatchTicket applies a patch; agent/model/effort take effect on the next
// run. A new title or idea also goes to the ticket's GitHub issue.
func (o *Orchestrator) PatchTicket(ctx context.Context, id int64, p TicketPatch) (domain.Ticket, error) {
	edit := p.Title != nil || p.Idea != nil
	if p.Idea != nil && strings.TrimSpace(*p.Idea) == "" {
		return domain.Ticket{}, invalid("the idea is empty")
	}
	if edit {
		// Edits reach the issue in the order they were saved.
		o.editMu.Lock()
		defer o.editMu.Unlock()
	}
	t, err := o.update(ctx, id, func(t *domain.Ticket) error {
		if edit {
			// Under tmu: startRun reads the title and idea under it
			// after marking the ticket opening, so a run either sees
			// this edit or refuses it.
			if err := o.EditRefusal(ctx, *t); err != nil {
				return err
			}
			if p.Idea != nil {
				t.Idea = strings.TrimSpace(*p.Idea)
			}
			if p.Title != nil {
				t.Title = strings.TrimSpace(*p.Title)
			}
			if t.Title == "" {
				t.Title = titleFrom(t.Idea)
			}
		}
		if p.Agent != nil {
			t.Agent = *p.Agent
		}
		if p.Model != nil {
			t.Model = *p.Model
		}
		if p.Effort != nil {
			t.Effort = *p.Effort
		}
		if p.Prototypes != nil {
			t.Prototypes = *p.Prototypes
		}
		if p.StartAt != nil {
			t.StartAt = p.StartAt
		}
		if p.ClearStart {
			t.StartAt = nil
		}
		if p.SpendCap != nil {
			t.SpendCapUSD = *p.SpendCap
		}
		return nil
	})
	if err != nil {
		return t, err
	}
	if edit {
		t = o.syncEditedIssue(ctx, t)
	}
	o.Kick()
	return t, nil
}

// syncEditedIssue sets the issue's title and body to the edited ticket's.
// The edit stays saved either way; a failure is left in the status note,
// which the next successful edit (or the first run) clears.
func (o *Orchestrator) syncEditedIssue(ctx context.Context, t domain.Ticket) domain.Ticket {
	if t.Issue == 0 {
		return t
	}
	repo, body, err := o.issueContent(ctx, t)
	if err == nil {
		err = o.gh.UpdateIssue(ctx, repo, t.Issue, t.Title, body)
	}
	if err != nil {
		o.log.Warn("update issue", "ticket", t.ID, "err", err)
	}
	cur, uerr := o.update(ctx, t.ID, func(c *domain.Ticket) error {
		switch {
		case err != nil:
			c.StatusNote = issueSyncNote + err.Error()
		case strings.HasPrefix(c.StatusNote, issueSyncNote):
			c.StatusNote = ""
		default:
			return errUnchanged
		}
		return nil
	})
	if uerr != nil {
		if !errors.Is(uerr, errUnchanged) {
			o.log.Error("save ticket", "ticket", t.ID, "err", uerr)
		}
		return t
	}
	return cur
}

// StartTicket queues a backlog (or failed) ticket's next stage now.
func (o *Orchestrator) StartTicket(ctx context.Context, id int64) (domain.Ticket, error) {
	t, err := o.update(ctx, id, func(t *domain.Ticket) error {
		if t.Status != domain.StatusBacklog && t.Status != domain.StatusFailed {
			return invalid("ticket is %s; only backlog or failed tickets can be started", t.Status)
		}
		t.StartAt = nil
		t.StatusNote = ""
		t.NoProgressRuns = 0
		queueStart(t)
		return nil
	})
	if err != nil {
		return t, err
	}
	if t.Status == domain.StatusWaiting {
		o.RecheckCI(t.ID)
	}
	o.Kick()
	return t, nil
}

// queueStart moves a ticket that is being started to ready, or to waiting
// for CI when it has a PR and stopped at CI or verify (a reopened ticket,
// say): CI then sends it to testing or review. A verify with a handover note
// goes on with its verify.
func queueStart(t *domain.Ticket) {
	if t.PR != 0 && t.PlannedWait == nil && (t.Stage == domain.StageCI || t.Stage == domain.StageVerify) {
		t.Stage, t.Status = domain.StageCI, domain.StatusWaiting
		t.StatusNote = "waiting for CI"
		return
	}
	t.Status = domain.StatusReady
}

// RetryTicket re-runs a failed ticket's stage (resetting fix rounds when it
// failed on them).
func (o *Orchestrator) RetryTicket(ctx context.Context, id int64) (domain.Ticket, error) {
	t, err := o.update(ctx, id, func(t *domain.Ticket) error {
		if t.Status != domain.StatusFailed {
			return invalid("only failed tickets can be retried")
		}
		if t.Stage == domain.StageFix || t.Stage == domain.StageCI {
			t.FixRounds = 0
		}
		t.LoopRuns, t.NoProgressRuns = 0, 0
		if t.Stage == domain.StageCI {
			t.Status = domain.StatusWaiting
		} else {
			t.Status = domain.StatusReady
		}
		t.StatusNote = "retrying"
		return nil
	})
	if err != nil {
		return t, err
	}
	if t.Stage == domain.StageCI {
		o.RecheckCI(t.ID)
	}
	o.Kick()
	return t, nil
}

// AnswerResult says what saving an answer, or submitting a round, did.
type AnswerResult struct {
	Round     domain.Round  `json:"round"`
	Completed bool          `json:"completed"`
	Ticket    domain.Ticket `json:"ticket"`
}

// Answer saves one answer to an open round. It never completes the round;
// Submit does.
func (o *Orchestrator) Answer(ctx context.Context, ticketID int64, n int, qid string, a domain.Answer) (AnswerResult, error) {
	// The round's answers map is read-modify-written under tmu, so
	// concurrent answers do not drop each other and none lands after Submit.
	o.tmu.Lock()
	defer o.tmu.Unlock()
	var res AnswerResult
	rd, err := o.st.Round(ctx, ticketID, n)
	if err != nil {
		return res, err
	}
	t, err := o.st.Ticket(ctx, ticketID)
	if err != nil {
		return res, err
	}
	if t.WontDo() {
		return res, invalid("the ticket is closed as won't do; reopen it first")
	}
	if rd.CompletedAt != nil {
		return res, invalid("round %d is already complete", n)
	}
	var q *domain.Question
	for i := range rd.Tree.Questions {
		if rd.Tree.Questions[i].ID == qid {
			q = &rd.Tree.Questions[i]
		}
	}
	if q == nil {
		return res, invalid("round %d has no question %q", n, qid)
	}
	if err := checkAnswer(*q, a); err != nil {
		return res, err
	}
	if a.Empty() {
		delete(rd.Answers, qid)
	} else {
		rd.Answers[qid] = a
	}
	if err := o.st.SaveRound(ctx, rd); err != nil {
		return res, err
	}
	res.Round, res.Ticket = rd, t
	return res, nil
}

// Submit completes an open round whose every visible question is answered:
// its answers lock, the ticket moves to ready and the next run is queued.
func (o *Orchestrator) Submit(ctx context.Context, ticketID int64, n int) (AnswerResult, error) {
	// Under tmu, only one submit completes the round, no answer lands after
	// it, and settle sees either the open round or the resumed ticket.
	o.tmu.Lock()
	res, err := o.submitLocked(ctx, ticketID, n)
	o.tmu.Unlock()
	if err != nil {
		return res, err
	}
	if res.Ticket.Stage == domain.StageCI && res.Ticket.Status == domain.StatusWaiting {
		o.RecheckCI(ticketID) // "Run verify again" was chosen
	}
	o.postRoundSummary(ctx, res.Ticket, res.Round)
	// The pick is made: a prototype preview of this ticket has done its job.
	if pv := o.Preview(); pv != nil && pv.TicketID == res.Ticket.ID {
		o.StopPreview()
	}
	o.Kick()
	return res, nil
}

// submitLocked is Submit's read-modify-write; the caller holds tmu.
func (o *Orchestrator) submitLocked(ctx context.Context, ticketID int64, n int) (AnswerResult, error) {
	var res AnswerResult
	rd, err := o.st.Round(ctx, ticketID, n)
	if err != nil {
		return res, err
	}
	if rd.CompletedAt != nil {
		return res, invalid("round %d is already complete", n)
	}
	if !questions.Complete(rd.Tree, rd.Answers) {
		return res, invalid("round %d has unanswered questions", n)
	}
	t, err := o.st.Ticket(ctx, ticketID)
	if err != nil {
		return res, err
	}
	if t.WontDo() {
		return res, invalid("the ticket is closed as won't do; reopen it first")
	}
	now := o.now()
	rd.CompletedAt = &now
	if err := o.st.SaveRound(ctx, rd); err != nil {
		return res, err
	}
	if err := o.roundCompleted(ctx, &t, rd); err != nil {
		return res, err
	}
	res.Round, res.Completed, res.Ticket = rd, true, t
	return res, nil
}

func checkAnswer(q domain.Question, a domain.Answer) error {
	ids := map[string]bool{}
	for _, opt := range q.Options {
		ids[opt.ID] = true
	}
	if q.Kind == domain.QuestionConfirm {
		ids["yes"] = true
	}
	for _, id := range a.OptionIDs {
		if !ids[id] {
			return invalid("question %q has no option %q", q.ID, id)
		}
	}
	if (q.Kind == domain.QuestionSingle || q.Kind == domain.QuestionConfirm) && len(a.OptionIDs) > 1 {
		return invalid("question %q takes one option", q.ID)
	}
	if a.Text != "" && q.Kind != domain.QuestionText && q.Kind != domain.QuestionConfirm && !q.OtherAllowed() {
		return invalid("question %q does not take a free-text answer", q.ID)
	}
	return nil
}

// roundCompleted resumes a ticket whose open round was just submitted.
// The caller holds tmu and passes the ticket's current row.
func (o *Orchestrator) roundCompleted(ctx context.Context, t *domain.Ticket, rd domain.Round) error {
	t.StatusNote = ""
	t.Stage = rd.Stage
	t.Status = domain.StatusReady
	if rd.Stage == domain.StageFix && t.PR != 0 && chosenAction(rd) == domain.OptionReverify {
		toReverify(t, "you chose to run verify again; waiting for CI")
		return o.save(ctx, t)
	}
	if rd.Purpose == domain.PurposeSpendCap {
		cont, err := o.applySpendAnswer(ctx, t, rd.Answers["cap"])
		if err != nil {
			return err
		}
		if !cont {
			t.Status = domain.StatusBacklog
			t.StatusNote = "stopped at the spend cap"
		}
	}
	return o.save(ctx, t)
}

// chosenAction returns the action of an option the round's answers chose
// on a visible question, or "".
func chosenAction(rd domain.Round) string {
	for _, q := range questions.Visible(rd.Tree, rd.Answers) {
		for _, opt := range q.Options {
			if opt.Action != "" && slices.Contains(rd.Answers[q.ID].OptionIDs, opt.ID) {
				return opt.Action
			}
		}
	}
	return ""
}

// toReverify sends a ticket back through CI on its PR's current head to a
// fresh verify. The fix-round count is kept; the loop guard's starts again.
func toReverify(t *domain.Ticket, note string) {
	t.Stage, t.Status = domain.StageCI, domain.StatusWaiting
	t.StatusNote = note
	t.FixHeadSHA = ""
	t.VerifiedSHA = ""
	t.StartAt, t.WaitUntil = nil, nil
	t.LoopRuns = 0
}

// canReverify reports why a ticket cannot be sent back to verify, or "".
func canReverify(t domain.Ticket) string {
	switch {
	case t.Kind != domain.KindTicket || t.WontDo():
		return "only an open ticket can be verified again"
	case t.PR == 0:
		return "the ticket has no pull request to verify yet"
	case t.Stage == domain.StageFix && t.Status != domain.StatusDone:
		return ""
	case t.Status == domain.StatusFailed && (t.Stage == domain.StageCI || t.Stage == domain.StageVerify):
		return ""
	}
	return fmt.Sprintf("ticket is %s at %s; Re-verify is for a ticket in fix, or one that failed at CI or verify", t.Status, t.Stage)
}

// Reverify sends a ticket in fix (or failed at CI or verify) back through CI
// on its PR's current head to a fresh verify: open rounds are cancelled, a
// working run is stopped (what it pushed stays), the fix-round count is
// kept and the loop guard's starts again.
func (o *Orchestrator) Reverify(ctx context.Context, id int64) (domain.Ticket, error) {
	ar := o.activeFor(id)
	t, err := o.update(ctx, id, func(t *domain.Ticket) error {
		if why := canReverify(*t); why != "" {
			return invalid("%s", why)
		}
		if ar != nil {
			ar.markReverify() // settle leaves the ticket where this puts it
		}
		toReverify(t, "re-verify: waiting for CI")
		return o.cancelOpenRounds(ctx, t.ID)
	})
	if err != nil {
		return t, err
	}
	if ar == nil {
		// A run that was starting meanwhile: startRun leaves a ticket that
		// moved stage alone and stops the run; settle keeps it at CI.
		if ar = o.activeFor(id); ar != nil {
			ar.markReverify()
		}
	}
	if ar != nil {
		if err := o.Stop(ctx, id); err != nil && !errors.Is(err, ErrNotActive) {
			o.log.Warn("re-verify: stop run", "ticket", id, "err", err)
		}
	}
	o.RecheckCI(id)
	o.bus.Publish(Message{Type: "board", ProjectID: t.ProjectID})
	return t, nil
}

// postRoundSummary mirrors a completed round on the ticket's issue.
func (o *Orchestrator) postRoundSummary(ctx context.Context, t domain.Ticket, rd domain.Round) {
	if rd.Purpose == domain.PurposeSpendCap || t.Issue == 0 {
		return
	}
	p, err := o.st.Project(ctx, t.ProjectID)
	if err != nil {
		return
	}
	marker := roundMarker(rd.N)
	if err := o.gh.UpsertComment(ctx, p.Repo, t.Issue, marker, marker+"\n"+questions.Summary(rd)); err != nil {
		o.log.Warn("post round summary", "ticket", t.ID, "err", err)
	}
}

// OpenRound returns the ticket's open round, if any.
func (o *Orchestrator) OpenRound(ctx context.Context, ticketID int64) (*domain.Round, error) {
	rds, err := o.st.Rounds(ctx, ticketID)
	if err != nil {
		return nil, err
	}
	for i := len(rds) - 1; i >= 0; i-- {
		if rds[i].CompletedAt == nil {
			return &rds[i], nil
		}
	}
	return nil, nil
}

// MergeAt merges a ticket's (or any project's) PR. Only the user's explicit
// merge button reaches this; agents have no path to it. A ticket's PR merges only
// when the commit its verify run tested, the PR's head and the head the user
// reviewed (seenSHA) are one commit; any other PR merges at seenSHA, or at
// its current head when seenSHA is empty.
func (o *Orchestrator) MergeAt(ctx context.Context, projectID int64, number int, method, seenSHA string) error {
	p, err := o.st.Project(ctx, projectID)
	if err != nil {
		return err
	}
	ts, err := o.st.ProjectTickets(ctx, projectID)
	if err != nil {
		return err
	}
	head := seenSHA
	for _, t := range ts {
		if t.PR != number || t.Kind != domain.KindTicket {
			continue
		}
		if t.VerifiedSHA == "" {
			return invalid("PR #%d has no verified commit yet; it can be merged once its ticket is verified", number)
		}
		pr, err := o.gh.Pull(ctx, p.Repo, number)
		if err != nil {
			return err
		}
		if pr.HeadSHA != t.VerifiedSHA {
			o.RecheckCI(t.ID)
			return invalid("PR #%d head %s is not the verified commit %s; it must be verified again before merging",
				number, shortSHA(pr.HeadSHA), shortSHA(t.VerifiedSHA))
		}
		if seenSHA == "" || seenSHA != t.VerifiedSHA {
			return invalid("the PR changed since you looked; review it again (you saw %s, the verified head is %s)",
				shortSHA(seenSHA), shortSHA(t.VerifiedSHA))
		}
		head = t.VerifiedSHA
		break
	}
	if err := o.gh.MergePull(ctx, p.Repo, number, method, head); err != nil {
		return err
	}
	for _, t := range ts {
		if t.PR == number {
			o.RecheckCI(t.ID)
		}
	}
	return nil
}

func shortSHA(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

// DeleteTicket stops a ticket's run, removes its worktree and deletes it.
// The GitHub issue and branch stay.
func (o *Orchestrator) DeleteTicket(ctx context.Context, id int64) error {
	t, err := o.st.Ticket(ctx, id)
	if err != nil {
		return err
	}
	if ar := o.activeFor(id); ar != nil {
		return fmt.Errorf("%w: stop it first", ErrBusy)
	}
	links, err := o.st.TicketLinks(ctx, id)
	if err != nil {
		return err
	}
	o.removeWorkspace(ctx, t)
	o.removeImageFiles(ctx, id)
	// Under linkMu, so no link to the ticket is added while it goes.
	o.linkMu.Lock()
	err = o.st.DeleteTicket(ctx, id)
	o.linkMu.Unlock()
	if err != nil {
		return err
	}
	o.bus.Publish(Message{Type: "board", ProjectID: t.ProjectID})
	// The linked tickets' issues and cards now show it as deleted or gone.
	ids := []int64{}
	for _, l := range links {
		if !l.Deleted {
			ids = append(ids, l.TicketID)
		}
	}
	o.linksChanged(ctx, ids...)
	return nil
}
