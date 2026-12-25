// Package orchestrator moves tickets through the /ship stages: it queues and
// starts agent runs, reacts to their results, rotates Claude accounts on usage
// limits, enforces spend caps, waits for CI and fires schedules.
package orchestrator

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/s1n7ax/sprintmind/internal/agent"
	"github.com/s1n7ax/sprintmind/internal/config"
	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/store"
)

// Notifier delivers push notifications.
type Notifier interface {
	Notify(ctx context.Context, ev domain.NotifyEvent, title, body, url string)
}

// Skills provides the agent config snapshot a run mounts.
type Skills interface {
	// Snapshot returns a directory holding the agent config a starting run
	// uses (AGENTS.md, skills/, agents/ and commands/, each only when
	// present), which never changes, and a warning when it is not the
	// latest version.
	Snapshot(ctx context.Context) (dir, warning string, err error)
}

// Options wires an orchestrator.
type Options struct {
	Config   config.Config
	Store    *store.Store
	GitHub   GitHub
	Runners  map[domain.AgentKind]agent.Runner
	Notifier Notifier
	Skills   Skills
	// ChatGPT hands out ChatGPT accounts' access tokens; without it, Pi
	// runs on the ChatGPT plan cannot start.
	ChatGPT ChatGPT
	Bus     *Bus
	Log     *slog.Logger
	// Now is the clock; tests replace it.
	Now func() time.Time
	// Sandbox wraps a command so it sees only the read-write dirs rw, the
	// read-only dirs ro and system paths, starting in workdir. It confines
	// agent runs, previews and the git the app runs on agent-writable
	// clones; nil runs them unsandboxed (tests only).
	Sandbox func(rw, ro []string, workdir string) func(argv, env []string) ([]string, []string)
	// Register gives a starting run its MCP bearer token; Revoke ends it.
	Register func(RunInfo) (token string, err error)
	Revoke   func(token string)
	// AddedMCP gives runs the MCP servers added in Settings (ADR 0017);
	// nil means none.
	AddedMCP AddedMCP
	// Tick is the scheduler period (default 5s).
	Tick time.Duration
	// CIPoll is how often waiting PRs are polled (default 60s).
	CIPoll time.Duration
	// RunTimeout stops a run that takes longer, unless its project sets
	// its own (default: the config's runTimeoutMinutes).
	RunTimeout time.Duration
	// CleanupEvery is how often the disk cleanup runs after the one at
	// start-up (default 1h); negative turns it off (tests).
	CleanupEvery time.Duration
	// DiskFreed is called after a cleanup deleted something, so the disk
	// reading can be refreshed; may be nil.
	DiskFreed func()
	// CIWatchEvery is how often each project is checked for a new name of
	// its repository and, with CI watch on, for failed workflows (default 5
	// minutes); negative turns the loop off (tests).
	CIWatchEvery time.Duration
}

// AddedMCP passes runs' calls to the MCP servers added in Settings.
type AddedMCP interface {
	// Attach fixes the added servers the run with token gets, as they are
	// now, and returns their names; browser says whether it holds the
	// browser slot. logf writes to the run's log why a server was left out
	// or failed.
	Attach(ctx context.Context, token string, browser bool, logf func(string)) ([]string, error)
	// Detach ends the run's access to them and stops its local servers.
	Detach(token string)
}

// RunInfo describes a starting run to the MCP server.
type RunInfo struct {
	RunID      int64
	TicketID   int64
	Stage      domain.Stage
	Workdir    string
	ProjectDir string
	// Manager marks a Manager conversation's run (stage manager) or a board
	// check's (stage check): it gets only the read tools (ADR 0009).
	Manager bool
}

// Orchestrator is the scheduler and state machine.
type Orchestrator struct {
	cfg      config.Config
	st       *store.Store
	gh       GitHub
	runners  map[domain.AgentKind]agent.Runner
	notifier Notifier
	skills   Skills
	chatgpt  ChatGPT
	bus      *Bus
	log      *slog.Logger
	now      func() time.Time
	tick     time.Duration
	ciPoll   time.Duration
	runLimit time.Duration
	sandbox  func(rw, ro []string, workdir string) func(argv, env []string) ([]string, []string)
	register func(RunInfo) (string, error)
	revoke   func(string)
	added    AddedMCP
	prev     preview

	cleanupEvery time.Duration
	diskFreed    func()
	ciWatchEvery time.Duration
	// ciKick wakes the CI watch loop after a project's settings changed.
	ciKick chan struct{}

	kick    chan struct{}
	browser chan struct{} // one slot: runs that drive a browser

	// tmu serialises mutate's read-modify-write of ticket rows, which
	// the run watcher, MCP tool calls and the API make concurrently.
	tmu sync.Mutex
	// claimMu serialises job runs claiming a new branch.
	claimMu sync.Mutex
	// draftMu serialises creating tickets from drafts, so a double tap
	// creates one ticket.
	draftMu sync.Mutex
	// linkMu serialises adding links, so a loop check sees every link.
	linkMu sync.Mutex
	// editMu serialises edits of a ticket's title and idea, so they reach
	// its GitHub issue in the order they were saved.
	editMu sync.Mutex

	mu     sync.Mutex
	active map[int64]*activeRun // by ticket id
	byRun  map[int64]*activeRun
	// taking holds the places a message is being taken for (see enter);
	// the channel closes when the place is free again.
	taking map[string]chan struct{}
	// opened holds the keys of conversations StartConversation is opening,
	// by ticket id, until their first message is logged with the key.
	opened   map[int64]string
	deleting map[int64]bool // projects being deleted: nothing new starts
	// preparing marks tickets inside startRun, before they are active.
	preparing map[int64]bool
	// cleaning marks tickets whose folders freeWorkspace is deleting:
	// no run or preview of them starts meanwhile.
	cleaning map[int64]bool
	// launching counts, by project, the runs inside startRun: they write
	// into the project's folder before they are active.
	launching map[int64]int
	// opening counts, by ticket, the runs inside startRun: the ticket's
	// title and idea cannot be edited meanwhile (EditRefusal).
	opening  map[int64]int
	draining bool
	// waits holds, by ticket id, the wait reason the last scheduler pass
	// found for each ready ticket that did not start.
	waits map[int64]string
	// runCtx is Run's context: runs the API starts (Manager replies) live
	// on it, not on the request that asked.
	runCtx context.Context
	lastCI map[int64]time.Time
	// lastWatch holds, by project id, when the CI watch loop last checked it.
	lastWatch map[int64]time.Time
	// piImages holds the pi models that can look at images.
	piImages        map[string]bool
	lastUploadSweep time.Time
	repoMu          map[int64]*sync.Mutex // serialises writes to a project's repo/
	wg              sync.WaitGroup
}

// New returns an orchestrator; call Run to start it.
func New(o Options) *Orchestrator {
	if o.Now == nil {
		o.Now = func() time.Time { return time.Now().UTC() }
	}
	if o.Tick == 0 {
		o.Tick = 5 * time.Second
	}
	if o.CIPoll == 0 {
		o.CIPoll = 60 * time.Second
	}
	if o.RunTimeout == 0 {
		o.RunTimeout = time.Duration(o.Config.RunTimeoutMinutes) * time.Minute
	}
	if o.RunTimeout <= 0 {
		o.RunTimeout = 120 * time.Minute
	}
	if o.CleanupEvery == 0 {
		o.CleanupEvery = defaultCleanupEvery
	}
	if o.CIWatchEvery == 0 {
		o.CIWatchEvery = defaultCIWatchEvery
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Bus == nil {
		o.Bus = NewBus()
	}
	return &Orchestrator{
		cfg: o.Config, st: o.Store, gh: o.GitHub, runners: o.Runners, notifier: o.Notifier,
		skills: o.Skills, chatgpt: o.ChatGPT, bus: o.Bus, log: o.Log, now: o.Now, tick: o.Tick, ciPoll: o.CIPoll, runLimit: o.RunTimeout,
		sandbox: o.Sandbox, register: o.Register, revoke: o.Revoke, added: o.AddedMCP,
		cleanupEvery: o.CleanupEvery, diskFreed: o.DiskFreed, ciWatchEvery: o.CIWatchEvery,
		ciKick:    make(chan struct{}, 1),
		lastWatch: map[int64]time.Time{},
		kick:      make(chan struct{}, 1),
		browser:   make(chan struct{}, 1),
		active:    map[int64]*activeRun{},
		byRun:     map[int64]*activeRun{},
		taking:    map[string]chan struct{}{},
		opened:    map[int64]string{},
		deleting:  map[int64]bool{},
		preparing: map[int64]bool{},
		cleaning:  map[int64]bool{},
		launching: map[int64]int{},
		opening:   map[int64]int{},
		waits:     map[int64]string{},
		lastCI:    map[int64]time.Time{},
		repoMu:    map[int64]*sync.Mutex{},
	}
}

// Bus returns the live-update bus.
func (o *Orchestrator) Bus() *Bus { return o.bus }

// Kick wakes the scheduler loop early.
func (o *Orchestrator) Kick() {
	select {
	case o.kick <- struct{}{}:
	default:
	}
}

// Run drives the scheduler until ctx ends, then stops every active run.
func (o *Orchestrator) Run(ctx context.Context) error {
	for _, f := range []func(context.Context) error{o.migrateLayout, o.recover} {
		if err := f(ctx); err != nil {
			if ctx.Err() != nil {
				return nil // stopped while starting
			}
			return err
		}
	}
	o.mu.Lock()
	o.runCtx = ctx
	o.mu.Unlock()
	if o.cleanupEvery > 0 {
		o.wg.Add(1)
		go func() {
			defer o.wg.Done()
			o.cleanLoop(ctx)
		}()
	}
	if o.ciWatchEvery > 0 {
		o.wg.Add(1)
		go func() {
			defer o.wg.Done()
			o.watchLoop(ctx)
		}()
	}
	t := time.NewTicker(o.tick)
	defer t.Stop()
	for {
		o.step(ctx)
		select {
		case <-ctx.Done():
			o.stopAll()
			o.wg.Wait()
			return nil
		case <-t.C:
		case <-o.kick:
		}
	}
}

// recover puts tickets whose run died with the process back in the queue.
func (o *Orchestrator) recover(ctx context.Context) error {
	runs, err := o.st.RunsByStatus(ctx, domain.RunRunning)
	if err != nil {
		return err
	}
	paused, err := o.st.RunsByStatus(ctx, domain.RunPaused)
	if err != nil {
		return err
	}
	for _, run := range append(runs, paused...) {
		run.Status = domain.RunFailed
		run.Error = interruptedPrefix + "a restart"
		fin, err := o.cutOffAt(ctx, run)
		if err != nil {
			return err
		}
		run.FinishedAt = &fin
		run.Unpause(fin)
		if err := o.st.UpdateRun(ctx, run); err != nil {
			return err
		}
		if domain.OnChatGPT(run.Agent, run.Model) {
			o.dropStaleChatGPT(ctx, run)
		}
		switch planned, err := o.recoverPlannedWait(ctx, run); {
		case err != nil && !errors.Is(err, store.ErrNotFound):
			return err
		case planned:
			continue
		}
		_, err = o.update(ctx, run.TicketID, func(t *domain.Ticket) error {
			if t.Status != domain.StatusWorking {
				return errUnchanged
			}
			if isConversation(*t) {
				// Nobody waits for a half-written reply after a restart.
				t.Status = domain.StatusDone
				t.StatusNote = "the reply was cut off by a restart"
				return nil
			}
			t.Status = domain.StatusReady
			t.StatusNote = "resumed after a restart"
			return nil
		})
		if err != nil && !errors.Is(err, errUnchanged) && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	return nil
}

// cutOffAt is when a run that died with the process ended: its last log
// line, so the downtime until the restart is not counted as working time,
// or the restart when it logged nothing. It is never before the run started
// or before an open pause began.
func (o *Orchestrator) cutOffAt(ctx context.Context, run domain.Run) (time.Time, error) {
	last, ok, err := o.st.LastEventAt(ctx, run.ID)
	if err != nil || !ok {
		return o.now(), err
	}
	for _, floor := range []*time.Time{run.StartedAt, run.PausedAt} {
		if floor != nil && last.Before(*floor) {
			last = *floor
		}
	}
	return last, nil
}

// step runs one scheduler pass. Errors are logged; the next pass retries.
func (o *Orchestrator) step(ctx context.Context) {
	for name, f := range map[string]func(context.Context) error{
		"schedules": o.fireSchedules,
		"timers":    o.releaseTimers,
		"ci":        o.pollCI,
		"uploads":   o.cleanUploads,
	} {
		if err := f(ctx); err != nil {
			o.log.Error("scheduler step failed", "step", name, "err", err)
		}
	}
	if err := o.startReady(ctx); err != nil {
		o.log.Error("start ready tickets", "err", err)
	}
	// After the tickets: a board check takes only a slot they left free.
	if err := o.runChecks(ctx); err != nil {
		o.log.Error("board checks", "err", err)
	}
}

// releaseTimers moves scheduled backlog tickets and expired waits to ready.
func (o *Orchestrator) releaseTimers(ctx context.Context) error {
	ts, err := o.st.TicketsByStatus(ctx, domain.StatusBacklog, domain.StatusWaiting)
	if err != nil {
		return err
	}
	now := o.now()
	for _, polled := range ts {
		// Decided on the current row: the user may have changed the ticket
		// since the list was read.
		t, err := o.update(ctx, polled.ID, func(t *domain.Ticket) error {
			switch {
			case t.Status == domain.StatusBacklog && t.StartAt != nil && !t.StartAt.After(now):
				t.StartAt = nil
				t.NoProgressRuns = 0
				queueStart(t)
				if t.Status == domain.StatusReady {
					t.StatusNote = "started on schedule"
				}
			case t.Status == domain.StatusWaiting && t.Stage != domain.StageCI && t.WaitUntil != nil && !t.WaitUntil.After(now):
				t.WaitUntil = nil
				t.StatusNote = "usage limit reset"
				if t.InPlannedWait {
					t.StatusNote = "the planned wait is over"
				}
				t.Status = domain.StatusReady
			default:
				return errUnchanged
			}
			return nil
		})
		if err != nil && !errors.Is(err, errUnchanged) {
			return err
		}
		if err == nil && t.Status == domain.StatusWaiting {
			o.RecheckCI(t.ID)
		}
	}
	return nil
}

// startReady starts runs for ready tickets while slots are free. Question
// stages (explore, design) go before the other stages, each group in the
// order it was queued; a question stage takes a regular slot when one is
// free and the question lane only when every regular slot is busy. Every
// ready ticket that does not start gets its wait reason, found in the same
// order: the restart drain, a dependency, a free run slot, the browser.
func (o *Orchestrator) startReady(ctx context.Context) error {
	limit := o.parallelLimit(ctx)
	laneSize := o.questionLane(ctx)
	o.mu.Lock()
	draining := o.draining
	regular, lane := o.slotsUsedLocked()
	o.mu.Unlock()
	ready, err := o.st.QueuedTickets(ctx)
	if err != nil {
		return err
	}
	slices.SortStableFunc(ready, func(a, b domain.Ticket) int {
		switch qa := isQuestionStage(a); {
		case qa == isQuestionStage(b):
			return 0
		case qa:
			return -1
		}
		return 1
	})
	waits := map[int64]string{}
	defer func() { o.setWaits(ctx, waits) }()
	// waitBrowser gives t the browser reason when its stage needs the
	// browser and another run holds it.
	waitBrowser := func(t domain.Ticket) bool {
		if !usesBrowser(t) {
			return false
		}
		held, h := o.browserHeld()
		if held {
			waits[t.ID] = browserNote(t, h)
		}
		return held
	}
	inLine := 0
	for _, t := range ready {
		if o.isActive(t.ID) || o.isDeleting(t.ProjectID) {
			continue
		}
		if draining {
			waits[t.ID] = drainNote
			continue
		}
		// Every ready ticket's hold is checked, slot or not, so a held card
		// says what it waits on even while all slots are busy.
		hold, err := o.held(ctx, t)
		if err != nil {
			o.log.Error("check dependencies", "ticket", t.ID, "err", err)
			continue
		}
		if hold != "" {
			waits[t.ID] = hold
			continue
		}
		inLane := false
		switch {
		case regular < limit:
		case lane < laneSize && isQuestionStage(t):
			inLane = true
		default:
			inLine++
			waits[t.ID] = slotNote(regular, limit, laneSize > 0 && isQuestionStage(t), inLine)
			continue
		}
		if waitBrowser(t) {
			continue
		}
		started, err := o.startRun(ctx, t, userMessage{}, inLane)
		if err != nil {
			o.log.Error("start run", "ticket", t.ID, "err", err)
			msg := err.Error()
			cur, uerr := o.update(ctx, t.ID, func(c *domain.Ticket) error {
				if c.Status != t.Status {
					return errUnchanged // the user moved it meanwhile
				}
				c.Status = domain.StatusFailed
				c.StatusNote = msg
				return nil
			})
			if uerr == nil {
				o.notify(ctx, domain.NotifyRunFailed, cur, "Run failed to start: "+msg)
			}
			continue
		}
		switch {
		case !started:
			waitBrowser(t) // another run may have taken it since the check above
		case inLane:
			lane++
		default:
			regular++
		}
	}
	return nil
}

// slotsUsedLocked counts the active runs that take a regular run slot and
// those working in the question lane. A Manager conversation's reply takes
// neither. Callers hold o.mu.
func (o *Orchestrator) slotsUsedLocked() (regular, lane int) {
	for _, ar := range o.active {
		switch {
		case ar.ticket.Stage == domain.StageManager:
		case ar.lane:
			lane++
		default:
			regular++
		}
	}
	return regular, lane
}

func (o *Orchestrator) isActive(ticketID int64) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	_, ok := o.active[ticketID]
	return ok
}

// Idle reports whether no run is active.
func (o *Orchestrator) Idle() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.active) == 0
}

// Drain stops (or resumes) starting new runs; active runs continue.
func (o *Orchestrator) Drain(on bool) {
	o.mu.Lock()
	o.draining = on
	o.mu.Unlock()
	o.Kick()
}

// Draining reports whether new runs are held back.
func (o *Orchestrator) Draining() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.draining
}

// ActiveRuns returns the number of runs in progress.
func (o *Orchestrator) ActiveRuns() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.active)
}

func (o *Orchestrator) stopAll() {
	o.mu.Lock()
	runs := make([]*activeRun, 0, len(o.active))
	for _, r := range o.active {
		runs = append(runs, r)
	}
	o.mu.Unlock()
	for _, r := range runs {
		r.mu.Lock()
		r.shutdown = true
		r.mu.Unlock()
		_ = r.sess.Stop()
	}
}

// save writes a ticket and tells the UI.
func (o *Orchestrator) save(ctx context.Context, t *domain.Ticket) error {
	tidyPlannedWait(t)
	if err := o.st.UpdateTicket(ctx, t); err != nil {
		return err
	}
	t.Wait = o.WaitFor(*t)
	typ := "ticket"
	if isConversation(*t) {
		typ = "conversation"
	}
	o.bus.Publish(Message{Type: typ, ProjectID: t.ProjectID, TicketID: t.ID, Data: t})
	return nil
}

// mutate applies f to the ticket's current row and saves it, so concurrent
// writers of different fields do not overwrite each other. Every write of a
// ticket row goes through mutate, update or a path holding tmu; nothing
// called with tmu held may call them.
func (o *Orchestrator) mutate(ctx context.Context, id int64, f func(*domain.Ticket)) (domain.Ticket, error) {
	return o.update(ctx, id, func(t *domain.Ticket) error { f(t); return nil })
}

// errUnchanged, returned by an update func, leaves the row as it is.
var errUnchanged = errors.New("ticket unchanged")

// update is mutate with a func that may refuse the change: when f returns
// an error the row is not saved and update returns that error.
func (o *Orchestrator) update(ctx context.Context, id int64, f func(*domain.Ticket) error) (domain.Ticket, error) {
	o.tmu.Lock()
	defer o.tmu.Unlock()
	t, err := o.st.Ticket(ctx, id)
	if err != nil {
		return t, err
	}
	if err := f(&t); err != nil {
		return t, err
	}
	return t, o.save(ctx, &t)
}

func (o *Orchestrator) notify(ctx context.Context, ev domain.NotifyEvent, t domain.Ticket, body string) {
	if o.notifier == nil {
		return
	}
	o.notifier.Notify(ctx, ev, t.Title, body, o.ticketLink(t))
}

// ErrBusy is returned when an action needs no active run but one is active.
var ErrBusy = errors.New("a run is active on this ticket")

// ErrNotActive is returned when an action needs an active run.
var ErrNotActive = errors.New("no active run on this ticket")
