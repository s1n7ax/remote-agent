package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/questions"
)

// The first message and the goal directory follow skills/ship/STAGES.md; the
// skills key off its headings, so change both together.

// systemPrompt is appended to every run's system prompt.
const systemPrompt = `You are an unattended coding agent run by Sprintmind. Nobody watches this session live, and you cannot ask the user anything directly: every question goes through the sprintmind MCP tool submit_questions, and the user answers it later on the ticket.

The run ends when your turn ends. Do every step yourself in this session: never start subagents or background tasks, and never end a turn to wait for something. The app waits for CI and for the user, and starts the next run.

One exception to finishing your stage in this run: when a real outside limit stops the work (a daily quota, a rate limit, data that comes later), or the task is too big for one run's time limit, save the results in files in your working directory and call the sprintmind MCP tool continue_later with your progress, a handover note and the time to continue. The app then starts the same stage again by itself, in a new conversation that gets only the note and the files. Never use it to put off work you can do now, or to wait for CI or for the user.

You have no GitHub credentials and no gh CLI. Use the sprintmind MCP tools for every GitHub action. There is no way to merge a pull request, and you must never try: merging is the user's decision.

` + personalRules

// personalRules ends every run's system prompt (stage, job and Manager),
// after that prompt's own rules: the user's personal instructions (AGENTS.md
// of the agent config repo) apply, but the app's rules win where they clash
// (ADR 0013).
const personalRules = `Your personal instructions (the user's AGENTS.md, loaded as your user instructions) apply to this run, except where they clash with the app's rules above: among them, you have no GitHub credential and reach GitHub only through the sprintmind MCP tools, and you never merge. When they clash, the app's rules win; for example, ignore "ask me before committing" or "open PRs with gh".`

// goalName is the ticket's goal: its branch without the ra/<id>- prefix.
func goalName(t domain.Ticket) string {
	b := strings.TrimPrefix(t.Branch, "ra/")
	if i := strings.Index(b, "-"); i >= 0 && strings.HasPrefix(b, fmt.Sprint(t.ID)+"-") {
		b = b[i+1:]
	}
	return strings.ReplaceAll(b, "/", "-")
}

// writeGoalDir refreshes .ship/<goal>/ in the checkout from the database.
// The checkout is agent-writable, so every write goes through an os.Root at
// it and replaces what was there: a planted symlink is removed, not
// followed.
// The ticket's images are copied from artifactPath(id) to images/<n>.<ext>,
// after removing whatever that directory held, so a removed image is gone;
// rounds/ is rewritten the same way.
func writeGoalDir(workdir string, tc TicketContext, artifactPath func(id string) string) error {
	root, err := os.OpenRoot(workdir)
	if err != nil {
		return fmt.Errorf("open checkout: %w", err)
	}
	defer root.Close()
	dir := filepath.Join(".ship", goalName(tc.Ticket))
	write := func(rel, content string) error {
		return writeNew(root, filepath.Join(dir, rel), []byte(content))
	}
	if err := writeNew(root, filepath.Join(".ship", ".gitignore"), []byte("*\n")); err != nil {
		return fmt.Errorf("create goal dir: %w", err)
	}
	if tc.Ticket.Requirement != "" {
		if err := write("requirement/requirement.md", tc.Ticket.Requirement); err != nil {
			return err
		}
	}
	if tc.Ticket.Decisions != "" {
		if err := write("decisions/decisions.md", tc.Ticket.Decisions); err != nil {
			return err
		}
	}
	// Rounds are rewritten from scratch: a round a rewind deleted, or
	// reopened, must not linger with its old answers.
	if err := root.RemoveAll(filepath.Join(dir, "rounds")); err != nil {
		return fmt.Errorf("clear rounds: %w", err)
	}
	for _, rd := range tc.Rounds {
		if rd.CompletedAt == nil || rd.Purpose == domain.PurposeSpendCap {
			continue
		}
		visible := questions.Visible(rd.Tree, rd.Answers)
		answers := map[string]domain.Answer{}
		for _, q := range visible {
			answers[q.ID] = rd.Answers[q.ID]
		}
		tree := rd.Tree
		tree.Questions = visible
		raw, err := json.MarshalIndent(map[string]any{"tree": tree, "answers": answers}, "", "  ")
		if err != nil {
			return err
		}
		if err := write(fmt.Sprintf("rounds/%d.json", rd.N), string(raw)); err != nil {
			return err
		}
	}
	for id, doc := range tc.linkDocs {
		if err := write(fmt.Sprintf("links/%d.md", id), doc); err != nil {
			return err
		}
	}
	if err := ensureDir(root, dir); err != nil {
		return fmt.Errorf("create goal dir: %w", err)
	}
	if err := root.RemoveAll(filepath.Join(dir, "images")); err != nil {
		return fmt.Errorf("clear images: %w", err)
	}
	for _, im := range tc.Images {
		if err := copyImage(root, filepath.Join(dir, imageFile(im)), artifactPath(im.ArtifactID)); err != nil {
			return fmt.Errorf("image %d: %w", im.N, err)
		}
	}
	if len(tc.Prototypes) > 0 {
		raw, err := json.MarshalIndent(tc.Prototypes, "", "  ")
		if err != nil {
			return err
		}
		if err := write("prototypes.json", string(raw)); err != nil {
			return err
		}
	}
	return nil
}

// imageFile is an image's path in the goal directory.
func imageFile(im domain.TicketImage) string {
	ext := imageExt[im.MIME]
	if ext == "" {
		ext = "img"
	}
	return fmt.Sprintf("images/%d.%s", im.N, ext)
}

func copyImage(root *os.Root, rel, src string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	return copyNew(root, rel, f)
}

// skillsDirFor is where the agent finds its skills.
func skillsDirFor(kind domain.AgentKind) string {
	if kind == domain.AgentPi {
		return "~/.agents/skills"
	}
	return "~/.claude/skills"
}

// prompt builds a run's first message and system prompt, and refreshes the
// goal directory the message points at.
func (o *Orchestrator) prompt(ctx context.Context, ar *activeRun) (user, system string, err error) {
	tc, err := o.ticketContext(ctx, ar.ticket.ID)
	if err != nil {
		return "", "", err
	}
	t, p := tc.Ticket, tc.Project
	if t.Branch == "" {
		t.Branch = ar.ticket.Branch
		tc.Ticket.Branch = t.Branch
	}
	job := t.Kind == domain.KindJob
	var linked []domain.TicketLink
	if !job {
		linked = o.linkedTickets(ctx, &tc)
		if err := writeGoalDir(ar.workdir, tc, o.ArtifactPath); err != nil {
			return "", "", fmt.Errorf("write goal dir: %w", err)
		}
	}
	goal := goalName(t)
	var b strings.Builder
	line := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }

	line("You are running the `%s` stage of the /ship flow for one ticket on the Sprintmind board.", t.Stage)
	line("Read %s/ship/SKILL.md, then follow its \"Stage: %s\" section in full.", skillsDirFor(ar.run.Agent), t.Stage)
	line("You cannot reach the user except through the app's MCP tools. Report the stage's outcome with its tool, end the run with stage_done, and never end a turn to wait for anything: the run ends with your turn.")
	line("")
	line("## Run")
	line("")
	line("- ticket: %d — %s", t.ID, t.Title)
	line("- stage: %s", t.Stage)
	line("- project: %s", p.Repo)
	line("- base branch: %s", p.DefaultBranch)
	if !job {
		line("- goal: %s", goal)
		line("- goal branch: %s", t.Branch)
		line("- goal directory: .ship/%s/", goal)
		if t.Issue != 0 {
			line("- issue: #%d https://github.com/%s/issues/%d", t.Issue, p.Repo, t.Issue)
		}
		if t.PR != 0 {
			line("- pull request: #%d https://github.com/%s/pull/%d", t.PR, p.Repo, t.PR)
		} else {
			line("- pull request: none")
		}
		line("- next round: %d", len(tc.Rounds)+1)
		if t.Prototypes {
			line("- prototypes: yes, 2–3")
		} else {
			line("- prototypes: no")
		}
		line("- critical: no")
		line("- review effort: medium")
		if t.FromCIWatch() {
			line("- questions: only when stuck")
		}
		if refs := o.updateFromBase(ar, linked); len(refs) > 0 {
			line("- update from base: yes — %s merged after this branch was cut; merge origin/%s into the goal branch first",
				strings.Join(refs, ", "), p.DefaultBranch)
		}
	}
	line("- time limit: %d minutes for this run", int(math.Round(o.runTimeout(p).Minutes())))
	r, why := o.resumeReason(ctx, t)
	if r != "" {
		line("- resumed: %s", r)
	}
	if why != "" {
		line("")
		line("## Why the last run stopped")
		line("")
		line("Your previous run of this stage stopped before it finished: %s.", why)
		line("Continue the stage from where it stopped; do not redo work the checkout and .ship/%s/ already show.", goal)
	}

	if w := t.PlannedWait; w != nil && w.Stage == t.Stage {
		writeHandover(line, *w)
	}

	if t.FromCIWatch() {
		writeCIFailure(line, t)
	}
	if t.Stage == domain.StageExplore || t.Stage == domain.StageDesign {
		line("")
		line("## Idea")
		line("")
		line("%s", t.Idea)
	}
	if len(linked) > 0 {
		line("")
		line("## Linked tickets")
		line("")
		line("Set by the user; read each one's file. A dependency is merged before this ticket runs; a related ticket is context only.")
		line("")
		for _, l := range linked {
			kind := "depends on"
			if l.Kind == domain.LinkRelated {
				kind = "related to"
			}
			status := string(l.Status)
			if l.Deleted {
				status = "deleted"
			}
			line("- %s %s — %s (%s): .ship/%s/links/%d.md", kind, l.Ref(), l.Title, status, goal, l.TicketID)
		}
	}
	if !job && len(tc.Images) > 0 {
		line("")
		line("## Images")
		line("")
		if o.SeesImages(ar.run.Agent, ar.run.Model) {
			line("The ticket has %d image(s), numbered in the order the user added them; the idea and the answers may refer to them by number. Open every one with your file-reading tool before you start, and hand the paths to any subagent that needs them.", len(tc.Images))
		} else {
			line("The ticket has %d image(s), numbered in the order the user added them; the idea and the answers may refer to them by number. This run's model cannot look at images, so do not try to open them: work from the text, and say in your summary that you could not see them.", len(tc.Images))
		}
		line("")
		for _, im := range tc.Images {
			line("- image %d: .ship/%s/%s", im.N, goal, imageFile(im))
		}
	}
	if !job {
		var rounds []domain.Round
		for _, rd := range tc.Rounds {
			if rd.CompletedAt != nil && rd.Purpose != domain.PurposeSpendCap && answersFor(t.Stage, rd) {
				rounds = append(rounds, rd)
			}
		}
		if len(rounds) > 0 {
			line("")
			line("## Answers")
			for _, rd := range rounds {
				line("")
				line("Round %d (%s) — full tree and answers: .ship/%s/rounds/%d.json", rd.N, rd.Purpose, goal, rd.N)
				line("")
				for _, q := range questions.Visible(rd.Tree, rd.Answers) {
					line("- %s — %s: %s", q.ID, q.Title, answerLine(q, rd.Answers[q.ID]))
				}
			}
		}
	}
	if (t.Stage == domain.StageFix || t.Stage == domain.StageVerify) && tc.Ticket.Requirement != "" {
		line("")
		line("## Requirement")
		line("")
		line("%s", tc.Ticket.Requirement)
	}
	if t.Stage == domain.StageFix {
		line("")
		line("## Trigger")
		line("")
		kind := t.FixTrigger
		switch {
		case kind != "":
		case strings.Contains(t.StatusNote, "conflict"):
			kind = fixConflict
		case strings.Contains(t.StatusNote, "verification"):
			kind = fixVerifyFailed
		default:
			kind = fixCIFailed
		}
		line("- kind: %s", kind)
		if t.PR != 0 {
			if pr, err := o.gh.Pull(ctx, p.Repo, t.PR); err == nil {
				line("- head: %s", pr.HeadSHA)
				var failing []string
				for _, c := range pr.Checks {
					if c.Conclusion != "" && c.Conclusion != "success" && c.Conclusion != "skipped" && c.Conclusion != "neutral" {
						failing = append(failing, fmt.Sprintf("%s (%s)", c.Name, c.Conclusion))
					}
				}
				if len(failing) > 0 {
					line("- failing checks: %s", strings.Join(failing, ", "))
				}
			}
		}
		if kind != fixChangeRequest {
			line("- fix round: %d of %d", t.FixRounds, maxFixRounds)
		}
		if kind == fixVerifyFailed && tc.Proof != nil {
			line("")
			line("Last verification report (FAIL):")
			line("")
			line("%s", tc.Proof.Report)
		}
	}
	if (t.Stage == domain.StageFix || t.Stage == domain.StageVerify) && len(tc.ChangeRequests) > 0 {
		writeChangeRequests(line, t, goal, tc)
	}
	if job {
		line("")
		line("## Job")
		line("")
		line("%s", strings.SplitN(t.Title, " — ", 2)[0])
		line("")
		line("%s", t.JobPrompt)
	}
	return b.String(), systemPrompt, nil
}

// writeCIFailure writes a CI-failure ticket's "## CI failure" section. The
// instructions are inline, so an agent config repo with an older ship skill
// still works the ticket without the usual rounds.
func writeCIFailure(line func(string, ...any), t domain.Ticket) {
	line("")
	line("## CI failure")
	line("")
	line("CI watch opened this ticket, with no agent involved, because a GitHub Actions workflow failed on the base branch. Its idea (sent to the design run, and the body of the ticket's issue) holds the failed run, its failing jobs and the end of each one's log; later stages find them in the requirement. Work it through the /ship flow like any other ticket, except that the user is not asked the usual rounds:")
	line("")
	line("- Never submit a `requirement` or `design` round; the app refuses them. Decide every question yourself with your own recommended answer, and record it in the decisions as `Decided by: agent`.")
	line("- Submit a `follow_up` round only when you are truly stuck: when the fix needs a decision, a secret or a permission only the user has, or a change under `.github/`, which agents can never push.")
	switch t.Stage {
	case domain.StageDesign:
		line("- In this design run: write the requirement from the failure (the goal is that the workflow passes again), update the glossary and ADRs only if the fix needs it, then submit_requirement and submit_decisions (with no Pending section), and end with stage_done. Do not call submit_questions unless you are stuck. The build runs next.")
	case domain.StageBuild:
		line("- In this build run: there is no round 2. The requirement and the decisions are confirmed as they are; build them.")
	}
}

// writeChangeRequests writes the prompt's "## Change requests" section:
// every change request oldest first, with what the stage does about them.
// The instructions are inline, so an agent config repo with an older ship
// skill still does the right thing.
func writeChangeRequests(line func(string, ...any), t domain.Ticket, goal string, tc TicketContext) {
	images := map[int]domain.TicketImage{}
	for _, im := range tc.Images {
		images[im.N] = im
	}
	latest := tc.ChangeRequests[len(tc.ChangeRequests)-1].N
	line("")
	line("## Change requests")
	line("")
	line("After review the user sent the ticket back with these change requests, typed in the app (oldest first). They add to the requirement; a later one never undoes an earlier one unless it says so.")
	switch {
	case t.Stage == domain.StageVerify:
		line("Check the latest change request as acceptance criteria alongside the requirement, and the earlier ones still hold: the proof reports on change request %d as well as the requirement.", latest)
	case t.FixTrigger == fixChangeRequest:
		line("Do change request %d now; the earlier ones are already done and must stay done. If it asks for something beyond the requirement, do not build it yet: push nothing, submit a `follow_up` round whose first question is a `confirm` holding the full updated requirement as its context, and end the run with stage_done. Once the user confirms it, submit_requirement the updated requirement, then do the change. A plain fix needs no questions: do it, run the gate, and push_branch.", latest)
	}
	for _, cr := range tc.ChangeRequests {
		line("")
		head := fmt.Sprintf("### Change request %d — %s", cr.N, cr.CreatedAt.UTC().Format("2006-01-02 15:04 UTC"))
		if cr.N == latest {
			head += " (latest)"
		}
		line("%s", head)
		line("")
		// Quoted, so a heading in the note cannot open a section of the
		// message.
		line("%s", quote(cr.Note))
		var refs []string
		for _, n := range cr.Images {
			if im, ok := images[n]; ok {
				refs = append(refs, fmt.Sprintf("image %d: .ship/%s/%s", n, goal, imageFile(im)))
			} else {
				refs = append(refs, fmt.Sprintf("image %d (removed by the user)", n))
			}
		}
		if len(refs) > 0 {
			line("")
			line("Images sent with it: %s", strings.Join(refs, "; "))
		}
	}
}

// answersFor reports whether a completed round belongs in a stage's prompt.
func answersFor(stage domain.Stage, rd domain.Round) bool {
	switch stage {
	case domain.StageDesign:
		return rd.Purpose == domain.PurposeRequirement || rd.Purpose == domain.PurposeFollowUp
	case domain.StageBuild:
		return rd.Purpose == domain.PurposeDesign || rd.Purpose == domain.PurposeFollowUp
	default:
		return rd.Purpose == domain.PurposeFollowUp && rd.Stage == stage
	}
}

func answerLine(q domain.Question, a domain.Answer) string {
	var labels []string
	for _, id := range a.OptionIDs {
		label := id
		for _, opt := range q.Options {
			if opt.ID == id {
				label = opt.Label
			}
		}
		if q.Kind == domain.QuestionConfirm && id == "yes" {
			label = "Yes"
		}
		labels = append(labels, label)
	}
	out := strings.Join(labels, ", ")
	if a.Text != "" {
		if out != "" {
			out += " — "
		}
		out += fmt.Sprintf("%q", a.Text)
	}
	return out
}

// resumeReason says why this run repeats a stage ("" for a first run) and,
// when the run before it failed, what stopped it.
func (o *Orchestrator) resumeReason(ctx context.Context, t domain.Ticket) (reason, why string) {
	runs, err := o.st.TicketRuns(ctx, t.ID)
	if err != nil || len(runs) < 2 {
		return "", ""
	}
	prev := runs[1] // runs[0] is this run
	if prev.Stage != t.Stage {
		return "", ""
	}
	if w, err := o.st.PlannedWaitOf(ctx, prev.ID); err == nil && w != nil {
		return "planned wait", ""
	}
	switch prev.Status {
	case domain.RunLimited:
		return "account switch", ""
	case domain.RunFailed:
		return "retry after failure", prev.Error
	case domain.RunStopped, domain.RunCapped:
		return "user resume", ""
	case domain.RunSucceeded:
		return "follow_up answered", ""
	}
	return "", ""
}

// linkedTickets returns the ticket's dependencies and related tickets, and
// fills tc.linkDocs with each one's file: its issue, status and requirement
// (or its idea, before it has one).
func (o *Orchestrator) linkedTickets(ctx context.Context, tc *TicketContext) []domain.TicketLink {
	var out []domain.TicketLink
	tc.linkDocs = map[int64]string{}
	for _, l := range tc.Links {
		if l.Kind == domain.LinkBlocks {
			continue
		}
		out = append(out, l)
		var b strings.Builder
		fmt.Fprintf(&b, "# %s — %s\n\n", l.Ref(), l.Title)
		if l.Issue != 0 {
			fmt.Fprintf(&b, "- issue: #%d https://github.com/%s/issues/%d\n", l.Issue, tc.Project.Repo, l.Issue)
		}
		lt, err := o.st.Ticket(ctx, l.TicketID)
		if l.Deleted || err != nil {
			b.WriteString("- status: deleted\n")
			tc.linkDocs[l.TicketID] = b.String()
			continue
		}
		fmt.Fprintf(&b, "- status: %s\n", lt.Status)
		if lt.Branch != "" {
			fmt.Fprintf(&b, "- branch: %s\n", lt.Branch)
		}
		if lt.Requirement != "" {
			b.WriteString("\n## Requirement\n\n" + lt.Requirement + "\n")
		} else {
			b.WriteString("\n## Idea (no requirement yet)\n\n" + lt.Idea + "\n")
		}
		tc.linkDocs[l.TicketID] = b.String()
	}
	return out
}

// updateFromBase returns the dependencies that merged after the run's branch
// was cut, and records them on the run so they are cleared once it starts.
func (o *Orchestrator) updateFromBase(ar *activeRun, linked []domain.TicketLink) []string {
	var refs []string
	for _, l := range linked {
		if l.Kind == domain.LinkDependsOn && l.NeedsUpdate && l.Finished() {
			refs = append(refs, l.Ref())
			ar.updated = append(ar.updated, l.ID)
		}
	}
	return refs
}
