package orchestrator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/s1n7ax/sprintmind/internal/agent"
	"github.com/s1n7ax/sprintmind/internal/chatgpt"
	"github.com/s1n7ax/sprintmind/internal/config"
	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/sandbox"
	"github.com/s1n7ax/sprintmind/internal/skills"
)

// activeRun is the orchestrator's view of one running agent.
type activeRun struct {
	mu      sync.Mutex
	run     domain.Run
	ticket  domain.Ticket
	project domain.Project
	sess    agent.Session
	token   string
	workdir string
	browser bool
	// ask is a Manager run's first message: the user's, or a board check's
	// instructions.
	ask userMessage
	// got holds the keys of the messages the agent was given while it runs.
	got map[string]bool
	// followUp, when set, runs once the run is no longer active: a Manager
	// reply cut off by a usage limit continues on another account.
	followUp func()
	// lane is set when the run works in the question lane, on top of the
	// parallel-run limit; it stays set until the run ends.
	lane bool
	// startSHA is the PR head (as GitHub reported it) that a verify run's
	// checkout was put at before the run started: the commit it tests, and
	// the only one a PASS may mark verified.
	startSHA string
	// skillsWarning says why the run's skills are not the latest commit of
	// the agent config repo; written at the top of its log.
	skillsWarning string
	// addedMCP names the added MCP servers the run got at its start.
	addedMCP []string

	// updated lists the dependency links whose merge the run's prompt asks
	// it to bring in; cleared once the run started.
	updated []int64

	// Set by MCP tool calls during the run.
	questions bool
	prOpened  bool
	pushed    bool
	proof     *domain.Proof
	stageDone bool
	summary   string
	// requirement: the run submitted the requirement.
	requirement bool
	// nothingToFix is the reason a fix run gave for ending without a push.
	nothingToFix string

	// Set by the orchestrator or the user.
	stopRequested bool
	shutdown      bool
	paused        bool
	capped        string // reason, when a spend cap ended the run
	limit         *agent.Limit
	timeout       *time.Timer
	deadline      time.Time     // when the timeout fires, while running
	left          time.Duration // time left on the timeout, while paused
	timedOut      time.Duration // the limit, when the run timed out

	// reverify is set when the user's Re-verify stopped the run: the ticket
	// is already on its way to CI, and settle leaves it there.
	reverify bool

	// settled is set, under tmu, once settle has decided the ticket's next
	// state: a rewind after that finds no run to stop.
	settled bool

	// chatgpt is set for a Pi run on the ChatGPT plan: the credential file
	// the app keeps its access token in.
	chatgpt *chatgptAuth
}

// markReverify tells settle that the ticket moved on to CI while the run
// was being stopped, so it is not parked in the backlog.
func (ar *activeRun) markReverify() {
	ar.mu.Lock()
	ar.reverify = true
	ar.mu.Unlock()
}

// usesBrowser reports whether a stage may drive a browser (and so takes the
// single browser slot and gets the browser MCP servers).
func usesBrowser(t domain.Ticket) bool {
	switch t.Stage {
	case domain.StageVerify, domain.StageJob:
		return true
	case domain.StageDesign:
		return t.Prototypes
	}
	return false
}

// startRun starts the agent for a ready ticket, or for a Manager
// conversation with its message ask; lane starts it in the question lane.
// started is false when the run must wait (no account with quota, browser
// slot taken).
func (o *Orchestrator) startRun(ctx context.Context, t domain.Ticket, ask userMessage, lane bool) (started bool, err error) {
	o.mu.Lock()
	if o.deleting[t.ProjectID] {
		o.mu.Unlock()
		return false, nil // the project is going; its ticket waits with it
	}
	if o.cleaning[t.ID] {
		o.mu.Unlock()
		return false, nil // its folders are being deleted; start on a later pass
	}
	o.launching[t.ProjectID]++
	o.opening[t.ID]++
	o.preparing[t.ID] = true
	o.mu.Unlock()
	defer func() {
		o.mu.Lock()
		if o.launching[t.ProjectID]--; o.launching[t.ProjectID] <= 0 {
			delete(o.launching, t.ProjectID)
		}
		if o.opening[t.ID]--; o.opening[t.ID] <= 0 {
			delete(o.opening, t.ID)
		}
		delete(o.preparing, t.ID)
		o.mu.Unlock()
		if !started && !isConversation(t) {
			// Closed as won't do while it was starting, and it did not
			// start: nothing else deletes its folders until the cleanup.
			if cur, err := o.st.Ticket(ctx, t.ID); err == nil && cur.WontDo() {
				o.freeWorkspace(ctx, cur)
			}
		}
	}()
	// The ticket was read before it was marked opening; an edit of its
	// title or idea saved meanwhile is in the row. Reading it under tmu
	// waits out an edit in flight; later edits are refused (EditRefusal).
	o.tmu.Lock()
	row, err := o.st.Ticket(ctx, t.ID)
	o.tmu.Unlock()
	if err != nil {
		return false, err
	}
	t.Title, t.Idea = row.Title, row.Idea
	p, err := o.st.Project(ctx, t.ProjectID)
	if err != nil {
		return false, err
	}
	kind := t.Agent
	if o.cfg.FakeAgents {
		kind = domain.AgentFake
	}
	runner, ok := o.runners[kind]
	if !ok {
		return false, fmt.Errorf("no runner for agent %q", kind)
	}

	if moved, err := o.pushedBeforeFix(ctx, p, t); err != nil || moved {
		return false, err
	}

	creds, ready, err := o.agentCredentials(ctx, t, kind)
	if err != nil || !ready {
		return false, err
	}
	account := creds.account

	browser := usesBrowser(t)
	if browser {
		select {
		case o.browser <- struct{}{}:
		default:
			return false, nil // another run holds the browser; try next pass
		}
	}
	releaseBrowser := func() {
		if browser {
			<-o.browser
		}
	}

	workdir, err := o.prepareWorkspace(ctx, p, &t)
	if err != nil {
		releaseBrowser()
		return false, err
	}
	var startSHA string
	if (t.Stage == domain.StageVerify || t.Stage == domain.StageFix) && t.PR != 0 {
		verify := t.Stage == domain.StageVerify
		head, atHead, err := o.checkoutPRHead(ctx, p, t, workdir, verify)
		if err == nil && verify && !atHead {
			err = fmt.Errorf("the ticket's checkout is not at the PR head %s", shortSHA(head))
		}
		if err != nil {
			releaseBrowser()
			return false, err
		}
		if verify {
			startSHA = head
		}
	}

	run, err := o.st.CreateRun(ctx, domain.Run{
		TicketID: t.ID, Stage: t.Stage, Agent: kind, Model: t.Model, Effort: t.Effort,
		AccountID: account.ID, Status: domain.RunRunning,
	})
	if err != nil {
		releaseBrowser()
		return false, err
	}
	ar := &activeRun{run: run, ticket: t, project: p, workdir: workdir, browser: browser, startSHA: startSHA, ask: ask, lane: lane}
	if o.register != nil {
		tok, err := o.register(RunInfo{RunID: run.ID, TicketID: t.ID, Stage: t.Stage, Workdir: workdir, ProjectDir: o.projectDir(p.ID),
			Manager: isConversation(t)})
		if err != nil {
			releaseBrowser()
			o.finishRunRecord(ctx, ar, domain.RunFailed, err.Error())
			return false, fmt.Errorf("register run with the MCP server: %w", err)
		}
		ar.token = tok
	}
	if o.added != nil && ar.token != "" {
		// A server that cannot be used never stops the run: it is left
		// out, and the run's log says why.
		logCtx := context.WithoutCancel(ctx)
		names, err := o.added.Attach(ctx, ar.token, browser, func(line string) { o.event(logCtx, ar, domain.EventSystem, line) })
		if err != nil {
			o.event(logCtx, ar, domain.EventSystem, "added MCP servers left out: "+err.Error())
		}
		ar.addedMCP = names
	}

	spec, err := o.buildSpec(ctx, ar, kind, creds)
	if err != nil {
		o.dropTools(ar)
		releaseBrowser()
		o.dropChatGPT(ar)
		o.finishRunRecord(ctx, ar, domain.RunFailed, err.Error())
		return false, err
	}

	// Register before starting so the agent's first MCP call finds its run.
	// A project delete that began meanwhile has already collected the
	// project's runs, so this one must not start.
	o.mu.Lock()
	if o.deleting[t.ProjectID] {
		o.mu.Unlock()
		o.dropTools(ar)
		releaseBrowser()
		o.dropChatGPT(ar)
		o.finishRunRecord(ctx, ar, domain.RunFailed, errProjectDeleting.Error())
		return false, nil
	}
	o.active[t.ID] = ar
	o.byRun[run.ID] = ar
	o.mu.Unlock()

	sess, err := runner.Start(ctx, spec)
	if err != nil {
		o.unregister(ar)
		releaseBrowser()
		o.dropChatGPT(ar)
		o.finishRunRecord(ctx, ar, domain.RunFailed, err.Error())
		return false, fmt.Errorf("start %s: %w", kind, err)
	}
	if isConversation(t) && t.Stage == domain.StageManager {
		// Only now: a message whose reply did not start was not received,
		// and its retry must not find it in the log.
		o.event(ctx, ar, domain.EventUser, ask.text, ask.logData())
	}
	if err := o.st.ClearLinkUpdates(ctx, ar.updated); err != nil {
		o.log.Error("clear link updates", "ticket", t.ID, "err", err)
	}
	limit := o.runTimeout(p)
	ar.mu.Lock()
	ar.sess = sess
	ar.deadline = time.Now().Add(limit)
	ar.timeout = time.AfterFunc(limit, func() { o.timeOut(context.WithoutCancel(ctx), ar, limit) })
	stopEarly := ar.stopRequested // Stop came before the session existed
	ar.mu.Unlock()

	startedAt := o.now()
	ar.run.StartedAt = &startedAt
	_ = o.st.UpdateRun(ctx, ar.run)
	// The agent is already running and may have saved the ticket through a
	// tool call, so update the current row rather than our copy. A ticket
	// closed as won't do, rewound to a round (RewindRound), or found merged
	// by the cleanup while the run was starting stays where that put it,
	// and the run is stopped.
	cur, err := o.update(ctx, t.ID, func(c *domain.Ticket) error {
		if c.WontDo() || (c.Kind == domain.KindTicket && (c.Status == domain.StatusNeedsInput || c.Status == domain.StatusDone)) {
			return errUnchanged
		}
		if c.Kind == domain.KindTicket && c.Stage != t.Stage {
			// Re-verify or a push moved it on while the run was starting.
			ar.markReverify()
			return errUnchanged
		}
		c.Status = domain.StatusWorking
		c.StatusNote = ""
		if lane {
			c.StatusNote = laneNote
		}
		c.Branch = t.Branch // set by prepareWorkspace
		return nil
	})
	switch {
	case errors.Is(err, errUnchanged):
		t = cur
		ar.mu.Lock()
		ar.stopRequested = true
		ar.mu.Unlock()
		stopEarly = true
	case err != nil:
		o.log.Error("save ticket", "err", err)
	default:
		t = cur
	}
	ar.ticket = t
	if stopEarly {
		_ = sess.Stop()
	}
	if isConversation(t) {
		o.event(ctx, ar, domain.EventSystem, strings.TrimSpace(fmt.Sprintf("answering with %s %s %s", kind, t.Model, t.Effort)))
	} else {
		o.event(ctx, ar, domain.EventSystem, fmt.Sprintf("started %s stage with %s %s %s", t.Stage, kind, t.Model, t.Effort))
	}
	if ar.chatgpt != nil {
		o.event(ctx, ar, domain.EventSystem, "on the ChatGPT plan with the account "+account.Label)
	}
	if lane {
		o.event(ctx, ar, domain.EventSystem, "started in the question lane: every run slot is busy")
	}
	if ar.skillsWarning != "" {
		o.event(ctx, ar, domain.EventSystem, "Agent config warning: "+ar.skillsWarning)
	}

	o.wg.Add(1)
	go func() {
		defer o.wg.Done()
		defer releaseBrowser()
		o.watch(context.WithoutCancel(ctx), ar)
	}()
	return true, nil
}

// pushedBeforeFix reads the PR head before a fix run starts: when someone
// else pushed since the fix began (between two CI polls), the ticket goes
// to CI on that head instead, and moved is true.
func (o *Orchestrator) pushedBeforeFix(ctx context.Context, p domain.Project, t domain.Ticket) (moved bool, err error) {
	if t.Stage != domain.StageFix || t.PR == 0 || t.FixHeadSHA == "" || isConversation(t) {
		return false, nil
	}
	pr, err := o.gh.Pull(ctx, p.Repo, t.PR)
	if err != nil {
		return false, fmt.Errorf("read PR #%d: %w", t.PR, err)
	}
	if !o.pushedByUser(ctx, t, pr.HeadSHA) {
		return false, nil
	}
	_, err = o.update(ctx, t.ID, func(c *domain.Ticket) error {
		if !fixWatched(*c) || !o.pushedByUser(ctx, *c, pr.HeadSHA) {
			return errUnchanged
		}
		return o.userPushed(ctx, c, pr.HeadSHA)
	})
	if errors.Is(err, errUnchanged) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	o.RecheckCI(t.ID)
	return true, nil
}

// runTimeout is how long a run of project p may take.
func (o *Orchestrator) runTimeout(p domain.Project) time.Duration {
	if p.RunTimeoutMinutes > 0 {
		return time.Duration(p.RunTimeoutMinutes) * time.Minute
	}
	return o.runLimit
}

// timeOut stops a run that reached its time limit. Time the user keeps a
// run paused does not count: pausing stops the timer and resuming restarts
// it with the time that was left (see pauseTimeout).
func (o *Orchestrator) timeOut(ctx context.Context, ar *activeRun, limit time.Duration) {
	ar.mu.Lock()
	if ar.paused {
		ar.mu.Unlock()
		return // fired as the run paused; resuming restarts it
	}
	ar.timedOut = limit
	ar.mu.Unlock()
	o.event(ctx, ar, domain.EventSystem, timedOutAfter(limit))
	_ = ar.sess.Stop()
}

// timedOutPrefix starts the error of a run stopped at its time limit.
const timedOutPrefix = "timed out after "

// timedOutAfter is the error of a run stopped at time limit d, in whole
// minutes.
func timedOutAfter(d time.Duration) string {
	m := int(d.Round(time.Minute) / time.Minute)
	if m == 1 {
		return timedOutPrefix + "1 minute"
	}
	return fmt.Sprintf("%s%d minutes", timedOutPrefix, m)
}

// credentials are what a run signs in with.
type credentials struct {
	env     map[string]string
	account domain.Account
	// chatgpt is the access token a Pi run on the ChatGPT plan starts with,
	// good until expires.
	chatgpt string
	expires time.Time
}

// agentCredentials picks the account and secrets a run of kind needs. Not
// ready (with no error) means the ticket now waits: every account of the
// kind it needs is at its limit, or the spend cap asks the user first. A run
// gets only its own platform's credential: a Pi run on the ChatGPT plan gets
// no OpenRouter key, and one on OpenRouter no ChatGPT token.
func (o *Orchestrator) agentCredentials(ctx context.Context, t domain.Ticket, kind domain.AgentKind) (c credentials, ready bool, err error) {
	c.env = map[string]string{}
	switch {
	case kind == domain.AgentClaude:
		acc, ready, err := o.waitForAccount(ctx, t, domain.AccountClaude)
		if err != nil || !ready {
			return c, false, err
		}
		c.account = acc
		tok, err := o.st.AccountToken(ctx, acc.ID)
		if err != nil {
			return c, false, err
		}
		c.env["CLAUDE_CODE_OAUTH_TOKEN"] = tok
	case domain.OnChatGPT(kind, t.Model):
		if o.chatgpt == nil {
			return c, false, errors.New("ChatGPT sign-in is not available in this server")
		}
		// An account whose sign-in OpenAI now rejects is marked and passed
		// over; the next pick finds the next one.
		for range 50 {
			acc, ready, err := o.waitForAccount(ctx, t, domain.AccountChatGPT)
			if err != nil || !ready {
				return c, false, err
			}
			tok, exp, err := o.chatgpt.Access(ctx, acc.ID)
			if errors.Is(err, chatgpt.ErrNeedsSignIn) {
				o.log.Warn("ChatGPT account needs a new sign-in", "account", acc.ID)
				continue
			}
			if err != nil {
				return c, false, err
			}
			c.account, c.chatgpt, c.expires = acc, tok, exp
			return c, true, nil
		}
		return c, false, errors.New("no ChatGPT account could sign in")
	case kind == domain.AgentPi:
		key, err := config.ReadSecret(o.cfg.OpenRouterKeyFile)
		if err != nil {
			return c, false, err
		}
		if key == "" {
			return c, false, errors.New("no OpenRouter key configured")
		}
		if reason := o.overCap(ctx, t); reason != "" {
			if isConversation(t) {
				return c, false, errors.New(reason)
			}
			return c, false, o.askSpendCap(ctx, t, reason)
		}
		c.env["OPENROUTER_API_KEY"] = key
	}
	return c, true, nil
}

// waitForAccount picks the account of kind a run of t uses. When every one
// is at its limit, a ticket waits for the earliest reset (not ready, no
// error) and a conversation gets an error.
func (o *Orchestrator) waitForAccount(ctx context.Context, t domain.Ticket, kind domain.AccountKind) (domain.Account, bool, error) {
	acc, wait, err := o.pickAccount(ctx, kind)
	if err != nil {
		return domain.Account{}, false, err
	}
	if acc == nil && isConversation(t) {
		return domain.Account{}, false, fmt.Errorf("every %s account is at its usage limit", kind.Label())
	}
	if acc == nil {
		_, err := o.mutate(ctx, t.ID, func(c *domain.Ticket) {
			c.Status = domain.StatusWaiting
			c.WaitUntil = &wait
			c.StatusNote = fmt.Sprintf("all %s accounts are at their usage limit", kind.Label())
		})
		return domain.Account{}, false, err
	}
	return *acc, true, nil
}

// revokeTools ends the run's MCP access.
func (o *Orchestrator) revokeTools(ar *activeRun) {
	o.mu.Lock()
	delete(o.byRun, ar.run.ID)
	o.mu.Unlock()
	o.dropTools(ar)
}

func (o *Orchestrator) unregister(ar *activeRun) {
	o.mu.Lock()
	delete(o.active, ar.ticket.ID)
	delete(o.byRun, ar.run.ID)
	o.mu.Unlock()
	o.dropTools(ar)
}

// dropTools revokes the run's MCP token and its added MCP servers.
func (o *Orchestrator) dropTools(ar *activeRun) {
	if ar.token == "" {
		return
	}
	if o.revoke != nil {
		o.revoke(ar.token)
	}
	if o.added != nil {
		o.added.Detach(ar.token)
	}
}

// buildSpec prepares config dirs, MCP config and the prompt. home/ is
// agent-writable, so every
// file operation there goes through an os.Root at home/: a planted symlink
// cannot make the app delete, write or read outside it.
func (o *Orchestrator) buildSpec(ctx context.Context, ar *activeRun, kind domain.AgentKind, creds credentials) (agent.Spec, error) {
	acc, env := creds.account, creds.env
	home := o.homeDir(ar.ticket)
	hroot, err := os.OpenRoot(home)
	if err != nil {
		return agent.Spec{}, fmt.Errorf("open home: %w", err)
	}
	defer hroot.Close()
	var cfgRel string
	switch kind {
	case domain.AgentClaude:
		cfgRel = filepath.Join(".claude-accounts", fmt.Sprint(acc.ID))
	case domain.AgentPi:
		cfgRel = piAgentDir
	default:
		cfgRel = ".fake"
	}
	cfgDir := filepath.Join(home, cfgRel)
	if err := ensureDir(hroot, cfgRel); err != nil {
		return agent.Spec{}, fmt.Errorf("create config dir: %w", err)
	}

	var skillsDir string
	if o.skills != nil {
		dir, warning, err := o.skills.Snapshot(ctx)
		if err != nil {
			return agent.Spec{}, fmt.Errorf("skills snapshot: %w", err)
		}
		skillsDir, ar.skillsWarning = dir, warning
		for link, part := range configLinks(kind, cfgRel) {
			if err := linkPart(hroot, link, filepath.Join(dir, part)); err != nil {
				return agent.Spec{}, err
			}
		}
	}

	mcpURL := "http://" + o.cfg.MCPListen + "/mcp"
	servers := map[string]any{}
	for name, s := range o.cfg.MCPServers {
		if !ar.browser && contains(o.cfg.BrowserMCPServers, name) {
			continue
		}
		entry := map[string]any{}
		if s.URL != "" {
			entry["type"] = "http"
			entry["url"] = s.URL
		} else {
			entry["command"] = s.Command
			entry["args"] = s.Args
			if len(s.Env) > 0 {
				entry["env"] = s.Env
			}
		}
		if kind == domain.AgentPi {
			entry["exposure"] = "direct"
		}
		servers[name] = entry
	}
	app := map[string]any{"type": "http", "url": mcpURL, "headers": map[string]string{"Authorization": "Bearer " + ar.token}}
	if kind == domain.AgentPi {
		app["exposure"] = "direct"
	}
	// Added servers go through the app's MCP listener with the run's own
	// token, so no secret of theirs is written here (ADR 0017).
	for _, name := range ar.addedMCP {
		entry := map[string]any{"type": "http", "url": mcpURL + "/added/" + name, "headers": map[string]string{"Authorization": "Bearer " + ar.token}}
		if kind == domain.AgentPi {
			entry["exposure"] = "direct"
		}
		servers[name] = entry
	}
	servers[domain.AppMCPServer] = app
	mcpJSON, err := json.MarshalIndent(map[string]any{"mcpServers": servers}, "", "  ")
	if err != nil {
		return agent.Spec{}, err
	}
	mcpPath := filepath.Join(cfgDir, "mcp.json")
	if err := writeNew(hroot, filepath.Join(cfgRel, "mcp.json"), mcpJSON); err != nil {
		return agent.Spec{}, fmt.Errorf("write mcp config: %w", err)
	}

	resume := o.resumeSession(ctx, ar, hroot, cfgRel)
	var prompt, system string
	if isConversation(ar.ticket) {
		prompt, system, err = o.managerPrompt(ctx, ar, resume != "")
		// Claude keeps its own credential out of the commands it runs.
		env["CLAUDE_CODE_SUBPROCESS_ENV_SCRUB"] = "1"
	} else {
		prompt, system, err = o.prompt(ctx, ar)
	}
	if err != nil {
		return agent.Spec{}, err
	}

	env["SPRINTMIND_MCP_URL"] = mcpURL
	env["SPRINTMIND_MCP_TOKEN"] = ar.token
	env["SPRINTMIND_STAGE"] = string(ar.ticket.Stage)
	env["SPRINTMIND_TICKET"] = fmt.Sprint(ar.ticket.ID)
	env["PATH"] = o.cfg.SandboxPATH
	env["GIT_AUTHOR_NAME"] = "Sprintmind"
	env["GIT_AUTHOR_EMAIL"] = "sprintmind@localhost"
	env["GIT_COMMITTER_NAME"] = "Sprintmind"
	env["GIT_COMMITTER_EMAIL"] = "sprintmind@localhost"
	if o.cfg.FakeAgents {
		for _, k := range []string{"FAKE_AGENT_SCRIPT", "FAKE_AGENT_SCRIPT_DIR"} {
			if v := os.Getenv(k); v != "" {
				env[k] = v
			}
		}
	}

	spec := agent.Spec{
		Agent: kind, Model: ar.ticket.Model, Effort: ar.ticket.Effort,
		Prompt: prompt, SystemPrompt: system,
		Workdir: ar.workdir, Home: home, ConfigDir: cfgDir, MCPConfig: mcpPath, Env: env,
	}
	spec.Resume = resume
	if kind == domain.AgentPi {
		// The ChatGPT plan's access token goes where pi reads it for every
		// request, and is renewed there while the run lives; a run on
		// OpenRouter finds none.
		if err := o.startChatGPT(ar, hroot, cfgRel, creds); err != nil {
			return agent.Spec{}, fmt.Errorf("write the ChatGPT sign-in: %w", err)
		}
	}
	if isConversation(ar.ticket) && kind == domain.AgentClaude {
		// The scrub makes the CLI refuse to skip permissions, so the
		// Manager's tools are declared instead.
		spec.AllowedTools = managerTools(servers)
	}
	if o.sandbox != nil {
		ro := []string{}
		if skillsDir != "" {
			ro = append(ro, skillsDir)
		}
		// Read-write: the ticket's own clone and $HOME only; not repo/, not
		// other tickets' clones.
		spec.Wrap = o.sandbox([]string{ar.workdir, home}, ro, ar.workdir)
	}
	return spec, nil
}

// managerTools are the Claude tools a Manager run uses without asking: its
// commands and file reads in its own sandboxed clone, the web, and every MCP
// server it was given. No tool that edits files is among them.
func managerTools(servers map[string]any) []string {
	tools := []string{"Bash", "Read", "Grep", "Glob", "WebFetch", "WebSearch"}
	names := make([]string, 0, len(servers))
	for name := range servers {
		names = append(names, "mcp__"+mcpToolName.ReplaceAllString(name, "_"))
	}
	slices.Sort(names)
	return append(tools, names...)
}

// mcpToolName matches what Claude replaces in an MCP server's name to form
// its tools' names.
var mcpToolName = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

// configLinks maps where the agent kind looks for each part of the agent
// config (relative to home/) to the part in the snapshot (ADR 0013): skills
// and subagents in both agents' usual places, and the slash commands and the
// personal instructions in the config dir of the agent that reads them —
// Claude Code reads AGENTS.md as its user CLAUDE.md, pi reads the commands as
// prompt templates.
func configLinks(kind domain.AgentKind, cfgRel string) map[string]string {
	links := map[string]string{
		filepath.Join(cfgRel, "skills"):         skills.SkillsDir,
		filepath.Join(cfgRel, "agents"):         skills.AgentsDir,
		filepath.Join(".agents", "skills"):      skills.SkillsDir,
		filepath.Join(".claude", "skills"):      skills.SkillsDir,
		filepath.Join(".claude", "agents"):      skills.AgentsDir,
		filepath.Join(".pi", "agent", "agents"): skills.AgentsDir,
	}
	switch kind {
	case domain.AgentClaude:
		links[filepath.Join(cfgRel, "commands")] = skills.CommandsDir
		links[filepath.Join(cfgRel, "CLAUDE.md")] = skills.Instructions
	case domain.AgentPi:
		links[filepath.Join(cfgRel, "prompts")] = skills.CommandsDir
		links[filepath.Join(cfgRel, "AGENTS.md")] = skills.Instructions
	}
	return links
}

// linkPart points link at target, a part of the snapshot; when the snapshot
// has no such part, whatever is at link (a link from an earlier run) is
// removed, so the run does not get it.
func linkPart(root *os.Root, link, target string) error {
	if _, err := os.Stat(target); err == nil {
		return relink(root, link, target)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := ensureDir(root, filepath.Dir(link)); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(link), err)
	}
	if err := root.RemoveAll(link); err != nil {
		return fmt.Errorf("remove %s: %w", link, err)
	}
	return nil
}

// relink points link (relative to root) at target, replacing whatever was
// there.
func relink(root *os.Root, link, target string) error {
	if cur, err := root.Readlink(link); err == nil && cur == target {
		return nil
	}
	if err := ensureDir(root, filepath.Dir(link)); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(link), err)
	}
	// RemoveAll unlinks a symlink, never its target.
	if err := root.RemoveAll(link); err != nil {
		return fmt.Errorf("replace %s: %w", link, err)
	}
	if err := root.Symlink(target, link); err != nil {
		return fmt.Errorf("link %s: %w", link, err)
	}
	return nil
}

// ensureDir makes every component of rel under root a real directory,
// replacing a symlink or file the agent put in its place.
func ensureDir(root *os.Root, rel string) error {
	if rel == "." || rel == "" {
		return nil
	}
	p := ""
	for _, c := range strings.Split(filepath.Clean(rel), string(filepath.Separator)) {
		p = filepath.Join(p, c)
		fi, err := root.Lstat(p)
		if err == nil && fi.IsDir() {
			continue
		}
		if err == nil {
			if err := root.RemoveAll(p); err != nil {
				return err
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := root.Mkdir(p, 0o700); err != nil {
			return err
		}
	}
	return nil
}

// writeNew replaces rel under root with a new file holding data: whatever
// was there (a symlink included) is removed, and the file is created
// exclusively so a link planted meanwhile is not followed.
func writeNew(root *os.Root, rel string, data []byte) error {
	return copyNew(root, rel, bytes.NewReader(data))
}

// copyNew is writeNew with the content read from src.
func copyNew(root *os.Root, rel string, src io.Reader) error {
	if err := ensureDir(root, filepath.Dir(rel)); err != nil {
		return err
	}
	if err := root.RemoveAll(rel); err != nil {
		return err
	}
	f, err := root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, src); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// watch consumes a session's events until it ends, then settles the ticket.
func (o *Orchestrator) watch(ctx context.Context, ar *activeRun) {
	var final agent.Event
	stopRenew := o.renewChatGPT(ctx, ar)
	for ev := range ar.sess.Events() {
		switch {
		case ev.Log != nil:
			o.event(ctx, ar, ev.Log.Kind, ev.Log.Text, ev.Log.Data)
		case ev.SessionID != "":
			ar.run.SessionID = ev.SessionID
			_ = o.st.UpdateRun(ctx, ar.run)
		case ev.Usage != nil:
			o.recordUsage(ctx, ar.run.AccountID, *ev.Usage)
		case ev.Limit != nil:
			ar.mu.Lock()
			ar.limit = ev.Limit
			ar.mu.Unlock()
			till := o.markExhausted(ctx, ar.run.AccountID, ev.Limit.ResetsAt)
			o.event(ctx, ar, domain.EventSystem, "usage limit reached; resets "+till.Local().Format(time.RFC1123))
			_ = ar.sess.Stop()
		}
		// The ChatGPT plan bills nothing, whatever cost pi reports.
		if ev.Cost > 0 && !ev.Done && ar.chatgpt == nil {
			o.addCost(ctx, ar, ev.Cost)
		}
		if ev.Done {
			final = ev
		}
	}
	stopRenew()
	o.dropChatGPT(ar)
	ar.mu.Lock()
	if ar.timeout != nil {
		ar.timeout.Stop()
	}
	ar.mu.Unlock()
	if final.Cost > 0 && ar.run.Agent != domain.AgentPi {
		// claude reports a run total at the end.
		ar.run.CostUSD = final.Cost
	}
	// Tool calls end before settle decides; the ticket stays active (user
	// actions get ErrBusy) until settle has saved, so a Start right after
	// Stop is not overwritten.
	o.revokeTools(ar)
	o.settle(ctx, ar, final)
	o.mu.Lock()
	delete(o.active, ar.ticket.ID)
	o.mu.Unlock()
	if ar.followUp != nil {
		ar.followUp()
	}
	if t, err := o.st.Ticket(ctx, ar.ticket.ID); err == nil {
		// Every job firing gets a fresh clone: drop it once the job ended.
		// A ticket closed as won't do during the run loses its folders now
		// that the run no longer writes there.
		jobEnded := t.Kind == domain.KindJob && (t.Status == domain.StatusDone || t.Status == domain.StatusFailed)
		if jobEnded || (t.Kind == domain.KindTicket && t.Status == domain.StatusDone) {
			o.freeWorkspace(ctx, t)
		}
	}
	o.Kick()
}

// event stores and publishes a run log line.
func (o *Orchestrator) event(ctx context.Context, ar *activeRun, kind domain.EventKind, text string, data ...json.RawMessage) {
	ev := domain.RunEvent{RunID: ar.run.ID, Kind: kind, Text: text}
	if len(data) > 0 {
		ev.Data = data[0]
	}
	saved, err := o.st.AddEvent(ctx, ev)
	if err != nil {
		o.log.Error("store run event", "err", err)
		return
	}
	o.bus.Publish(Message{Type: "run_event", ProjectID: ar.ticket.ProjectID, TicketID: ar.ticket.ID, Data: saved})
}

func (o *Orchestrator) finishRunRecord(ctx context.Context, ar *activeRun, st domain.RunStatus, msg string) {
	fin := o.now()
	ar.run.Status = st
	ar.run.Error = msg
	ar.run.FinishedAt = &fin
	ar.run.Unpause(fin) // a run never counts time it sat paused
	if err := o.saveRun(ctx, ar); err != nil {
		o.log.Error("update run", "err", err)
	}
}

// TicketMessage is a message the user sends to a ticket's run.
type TicketMessage struct {
	Text string `json:"text"`
	// RunID is the run it was written for; 0 means the active one.
	RunID int64 `json:"runId"`
	// Key makes a retry safe; see userMessage.
	Key string `json:"key"`
}

// SendMessage delivers a user message to a ticket's run. A message the
// ticket already has is not delivered again. It returns ErrRunEnded when the
// run it was written for is over.
func (o *Orchestrator) SendMessage(ctx context.Context, ticketID int64, in TicketMessage) error {
	if err := checkKeys(in.Key); err != nil {
		return err
	}
	// A device that gave up waiting must not cut the delivery short.
	ctx = context.WithoutCancel(ctx)
	defer o.enter(ticketPlace(ticketID))()
	if done, err := o.delivered(ctx, ticketID, in.Key); err != nil || done {
		return err
	}
	ar := o.activeFor(ticketID)
	if ar == nil || (in.RunID != 0 && ar.run.ID != in.RunID) {
		return ErrRunEnded
	}
	err := ar.send(ctx, userMessage{text: in.Text, key: in.Key})
	if errors.Is(err, agent.ErrEnded) {
		return ErrRunEnded
	}
	return err
}

// Pause freezes a ticket's run: no tokens are spent while paused. SIGSTOP
// goes to the run's process group and, since an agent can leave that group
// (setsid), to every process in its sandbox's PID namespace and below it.
func (o *Orchestrator) Pause(ctx context.Context, ticketID int64) error {
	return o.signal(ctx, ticketID, syscall.SIGSTOP, true)
}

// Resume continues a paused run.
func (o *Orchestrator) Resume(ctx context.Context, ticketID int64) error {
	return o.signal(ctx, ticketID, syscall.SIGCONT, false)
}

func (o *Orchestrator) signal(ctx context.Context, ticketID int64, sig syscall.Signal, pause bool) error {
	ar := o.activeFor(ticketID)
	if ar == nil {
		return ErrNotActive
	}
	pid := ar.sess.PID()
	if pid <= 0 {
		return ErrNotActive
	}
	// Runners start agents in their own process group; sandbox.Signal also
	// reaches processes that left it.
	if _, err := sandbox.Signal(pid, sig); err != nil {
		return fmt.Errorf("signal run: %w", err)
	}
	ar.mu.Lock()
	if ar.paused != pause {
		ar.pauseTimeout(pause)
	}
	ar.paused = pause
	ar.mu.Unlock()
	if pause {
		ar.run.Status = domain.RunPaused
		ar.run.Pause(o.now())
		o.event(ctx, ar, domain.EventSystem, "paused")
		o.notify(ctx, domain.NotifyPaused, ar.ticket, "Run paused")
	} else {
		ar.run.Status = domain.RunRunning
		ar.run.Unpause(o.now())
		o.event(ctx, ar, domain.EventSystem, "resumed")
	}
	if ar.browser {
		o.Kick() // the browser's waiters say whether its run is paused
	}
	return o.saveRun(ctx, ar)
}

// saveRun writes the run's record and tells the UI, so its working time
// freezes and resumes as it pauses, resumes and ends.
func (o *Orchestrator) saveRun(ctx context.Context, ar *activeRun) error {
	if err := o.st.UpdateRun(ctx, ar.run); err != nil {
		return err
	}
	o.bus.Publish(Message{Type: "run", ProjectID: ar.ticket.ProjectID, TicketID: ar.ticket.ID, Data: ar.run})
	return nil
}

// pauseTimeout stops the run's timeout when it pauses and restarts it with
// the time that was left when it resumes. Callers hold ar.mu.
func (ar *activeRun) pauseTimeout(pause bool) {
	if ar.timeout == nil {
		return
	}
	if pause {
		ar.left = 0
		if ar.timeout.Stop() {
			ar.left = time.Until(ar.deadline)
		}
		return
	}
	ar.deadline = time.Now().Add(ar.left)
	ar.timeout.Reset(ar.left)
}

// Stop ends a ticket's run; the ticket returns to the backlog.
func (o *Orchestrator) Stop(ctx context.Context, ticketID int64) error {
	ar := o.activeFor(ticketID)
	if ar == nil {
		return ErrNotActive
	}
	ar.mu.Lock()
	ar.stopRequested = true
	paused, sess := ar.paused, ar.sess
	ar.mu.Unlock()
	if sess == nil {
		return nil // still starting: startRun stops it once it has started
	}
	if paused {
		_ = o.Resume(ctx, ticketID)
	}
	o.event(ctx, ar, domain.EventSystem, "stop requested")
	return sess.Stop()
}

func (o *Orchestrator) activeFor(ticketID int64) *activeRun {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.active[ticketID]
}
