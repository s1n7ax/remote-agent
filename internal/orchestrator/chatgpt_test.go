package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/s1n7ax/sprintmind/internal/agent"
	"github.com/s1n7ax/sprintmind/internal/chatgpt"
	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/store"
)

// fakeChatGPT stands in for chatgpt.Service: each account's current access
// token, and the accounts whose sign-in OpenAI rejects.
type fakeChatGPT struct {
	st *store.Store

	mu      sync.Mutex
	tokens  map[int64]string
	expires time.Time
	revoked map[int64]bool
	calls   int
}

func (f *fakeChatGPT) Access(ctx context.Context, id int64) (string, time.Time, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.revoked[id] {
		if err := f.st.MarkAccountNeedsSignIn(ctx, id); err != nil {
			return "", time.Time{}, err
		}
		return "", time.Time{}, chatgpt.ErrNeedsSignIn
	}
	return f.tokens[id], f.expires, nil
}

func (f *fakeChatGPT) Recheck(ctx context.Context, id int64) error {
	_, _, err := f.Access(ctx, id)
	return err
}

func (f *fakeChatGPT) set(id int64, token string, expires time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tokens[id], f.expires = token, expires
}

// withChatGPT gives the harness a fake ChatGPT service.
func withChatGPT(f *fakeChatGPT) harnessOpt {
	return func(h *harness, o *Options) {
		f.st = h.st
		o.ChatGPT = f
	}
}

func newChatGPTHarness(t *testing.T, opts ...harnessOpt) (*harness, *fakeChatGPT) {
	t.Helper()
	f := &fakeChatGPT{tokens: map[int64]string{}, revoked: map[int64]bool{}}
	h := newHarness(t, append(opts, withChatGPT(f))...)
	f.expires = h.clock.Now().Add(time.Hour)
	return h, f
}

func (h *harness) chatgptAccount(f *fakeChatGPT, label string, prio int) domain.Account {
	h.t.Helper()
	a, err := h.st.CreateAccount(h.ctx, domain.Account{Kind: domain.AccountChatGPT, Label: label, Priority: prio}, `{"refresh":"r"}`)
	if err != nil {
		h.t.Fatal(err)
	}
	f.set(a.ID, "eyJ.access-"+label, f.expires)
	return a
}

// authKey reads the openai key in a run's auth.json, or "" when there is
// none.
func authKey(t *testing.T, r *testRun) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.Spec.ConfigDir, authFile))
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]struct{ Type, Key string }
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("auth.json = %s: %v", b, err)
	}
	if v["openai"].Type != "api_key" {
		t.Fatalf("auth.json = %s", b)
	}
	return v["openai"].Key
}

// A Pi run on the ChatGPT plan gets a ChatGPT account's access token and no
// OpenRouter key, books no spend and starts past a reached spend cap; the
// token is gone when the run ends.
func TestChatGPTRunUsesAccountNotOpenRouter(t *testing.T) {
	h, f := newChatGPTHarness(t)
	h.o.Drain(true)
	if _, err := h.st.CreateAccount(h.ctx, domain.Account{Label: "claude"}, "claude-token"); err != nil {
		t.Fatal(err)
	}
	a := h.chatgptAccount(f, "a", 0)
	h.chatgptAccount(f, "b", 1)
	if err := h.st.SetSetting(h.ctx, SettingDailyCap, "1"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.AddSpend(h.ctx, h.o.today(), 1.5); err != nil {
		t.Fatal(err)
	}
	tk := h.newTicket(domain.Ticket{Agent: domain.AgentPi, Model: "chatgpt/gpt-6.2-sol", SpendCapUSD: 1, SpendUSD: 2})
	h.o.Drain(false)

	r := h.nextRun()
	if _, ok := r.Spec.Env["OPENROUTER_API_KEY"]; ok {
		t.Fatal("a ChatGPT-plan run got the OpenRouter key")
	}
	if _, ok := r.Spec.Env["CLAUDE_CODE_OAUTH_TOKEN"]; ok {
		t.Fatal("a ChatGPT-plan run got a Claude token")
	}
	if r.Spec.Model != "chatgpt/gpt-6.2-sol" {
		t.Fatalf("model = %q", r.Spec.Model)
	}
	if got := authKey(t, r); got != "eyJ.access-a" {
		t.Fatalf("auth.json key = %q, want account a's token", got)
	}
	if got := h.run(r.ID()).AccountID; got != a.ID {
		t.Fatalf("run account = %d, want %d", got, a.ID)
	}

	r.Sess.Emit(agent.Event{Cost: 0.75})
	r.Sess.Emit(agent.Event{Log: &domain.RunEvent{Kind: domain.EventText, Text: "after the cost"}})
	waitFor := time.Now().Add(waitFor)
	for {
		evs, _ := h.st.Events(h.ctx, r.ID(), 0, 100)
		if len(evs) > 0 && evs[len(evs)-1].Text == "after the cost" {
			break
		}
		if time.Now().After(waitFor) {
			t.Fatal("the run's log did not arrive")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := h.ticket(tk.ID); got.SpendUSD != 2 || got.Status != domain.StatusWorking {
		t.Fatalf("ticket spend %v status %s", got.SpendUSD, got.Status)
	}
	if spent, _ := h.st.Spend(h.ctx, h.o.today()); spent != 1.5 {
		t.Fatalf("daily spend = %v", spent)
	}
	r.Sess.Finish(agent.Event{Summary: "done"})
	h.waitInactive(tk.ID)
	if _, err := os.Stat(filepath.Join(r.Spec.ConfigDir, authFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the access token outlived the run: %v", err)
	}
	if run := h.run(r.ID()); run.CostUSD != 0 {
		t.Fatalf("run cost = %v", run.CostUSD)
	}
}

// A Pi model from before the ChatGPT plan still runs on OpenRouter, and
// finds no ChatGPT token an earlier run of the ticket left.
func TestOpenRouterPiRunUnchanged(t *testing.T) {
	h, f := newChatGPTHarness(t)
	h.chatgptAccount(f, "a", 0)
	h.o.Drain(true)
	tk := h.newTicket(domain.Ticket{Agent: domain.AgentPi, Model: "openai/gpt-5.5"})
	stale := filepath.Join(h.o.homeDir(tk), ".pi", "agent", authFile)
	writeFile(t, stale, `{"openai":{"type":"api_key","key":"left over"}}`)
	h.o.Drain(false)

	r := h.nextRun()
	if r.Spec.Env["OPENROUTER_API_KEY"] != "or-key" || r.Spec.Model != "openai/gpt-5.5" {
		t.Fatalf("env key %q model %q", r.Spec.Env["OPENROUTER_API_KEY"], r.Spec.Model)
	}
	if got := authKey(t, r); got != "" {
		t.Fatalf("an OpenRouter run got a ChatGPT token %q", got)
	}
	if got := h.run(r.ID()).AccountID; got != 0 {
		t.Fatalf("an OpenRouter run used account %d", got)
	}
	f.mu.Lock()
	calls := f.calls
	f.mu.Unlock()
	if calls != 0 {
		t.Fatal("an OpenRouter run asked for a ChatGPT token")
	}
	r.Sess.Emit(agent.Event{Cost: 0.5})
	r.Sess.Finish(agent.Event{Summary: "done"})
	h.waitInactive(tk.ID)
	if got := h.ticket(tk.ID); got.SpendUSD != 0.5 {
		t.Fatalf("OpenRouter spend = %v", got.SpendUSD)
	}
}

// With two accounts, a usage limit marks the first and the stage continues
// on the second; with both at their limit the ticket waits for the reset
// and never goes to OpenRouter.
func TestChatGPTLimitSwitchesAccountThenWaits(t *testing.T) {
	h, f := newChatGPTHarness(t)
	a := h.chatgptAccount(f, "a", 0)
	b := h.chatgptAccount(f, "b", 1)
	tk := h.newTicket(domain.Ticket{Agent: domain.AgentPi, Model: "chatgpt/gpt-6.2-sol"})

	r1 := h.nextRun()
	if got := h.run(r1.ID()).AccountID; got != a.ID {
		t.Fatalf("first run account = %d", got)
	}
	r1.Sess.Emit(agent.Event{Limit: &agent.Limit{Type: "chatgpt"}})

	r2 := h.nextRun()
	if got := h.run(r1.ID()).Status; got != domain.RunLimited {
		t.Fatalf("limited run status = %s", got)
	}
	accA, _ := h.st.Account(h.ctx, a.ID)
	if accA.ExhaustedTill == nil || accA.ExhaustedTill.Sub(h.clock.Now()) < 59*time.Minute {
		t.Fatalf("account a at its limit until %v, want about an hour from now", accA.ExhaustedTill)
	}
	if got := h.run(r2.ID()).AccountID; got != b.ID || r2.Info.Stage != domain.StageExplore {
		t.Fatalf("second run account %d stage %s", got, r2.Info.Stage)
	}
	if got := authKey(t, r2); got != "eyJ.access-b" {
		t.Fatalf("second run key = %q", got)
	}
	if !strings.Contains(r2.Spec.Prompt, "resumed: account switch") {
		t.Fatalf("prompt lacks the reason:\n%s", r2.Spec.Prompt)
	}

	resetB := h.clock.Now().Add(2 * time.Hour).Truncate(time.Second)
	r2.Sess.Emit(agent.Event{Limit: &agent.Limit{ResetsAt: resetB}})
	w := h.waitTicket(tk.ID, "waiting", func(t domain.Ticket) bool { return t.Status == domain.StatusWaiting })
	if !strings.Contains(w.StatusNote, "usage-limit reset") {
		t.Fatalf("note = %q", w.StatusNote)
	}
	h.noRun(50 * time.Millisecond)

	// Account a resets first; the ticket starts again by itself, on it.
	h.clock.Advance(time.Hour + 2*time.Minute)
	r3 := h.nextRun()
	if got := h.run(r3.ID()).AccountID; got != a.ID {
		t.Fatalf("third run account = %d", got)
	}
	for _, r := range []*testRun{r1, r2, r3} {
		if _, ok := r.Spec.Env["OPENROUTER_API_KEY"]; ok || r.Spec.Model != "chatgpt/gpt-6.2-sol" {
			t.Fatal("a ChatGPT-plan ticket reached OpenRouter")
		}
	}
}

// Without a ChatGPT account the ticket fails with what to do; a Claude
// account does not count.
func TestChatGPTTicketWithoutAccountFails(t *testing.T) {
	h, _ := newChatGPTHarness(t)
	if _, err := h.st.CreateAccount(h.ctx, domain.Account{Label: "claude"}, "claude-token"); err != nil {
		t.Fatal(err)
	}
	tk := h.newTicket(domain.Ticket{Agent: domain.AgentPi, Model: "chatgpt/gpt-6.2-sol"})
	got := h.waitTicket(tk.ID, "failed", func(t domain.Ticket) bool { return t.Status == domain.StatusFailed })
	if got.StatusNote != "no ChatGPT account configured: add one in Settings" {
		t.Fatalf("note = %q", got.StatusNote)
	}
}

// An account whose sign-in stopped working is marked and skipped; with no
// other account the ticket fails saying to sign in again.
func TestChatGPTAccountNeedingSignInIsSkipped(t *testing.T) {
	h, f := newChatGPTHarness(t)
	h.o.Drain(true)
	a := h.chatgptAccount(f, "a", 0)
	b := h.chatgptAccount(f, "b", 1)
	f.revoked[a.ID] = true
	tk := h.newTicket(domain.Ticket{Agent: domain.AgentPi, Model: "chatgpt/gpt-6.2-sol"})
	h.o.Drain(false)

	r := h.nextRun()
	if got := h.run(r.ID()).AccountID; got != b.ID {
		t.Fatalf("run account = %d, want b", got)
	}
	if acc, _ := h.st.Account(h.ctx, a.ID); !acc.NeedsSignIn {
		t.Fatal("the account is not marked as needing a new sign-in")
	}
	r.Sess.Finish(agent.Event{Summary: "done"})
	h.waitInactive(tk.ID)

	f.mu.Lock()
	f.revoked[b.ID] = true
	f.mu.Unlock()
	tk2 := h.newTicket(domain.Ticket{Agent: domain.AgentPi, Model: "chatgpt/gpt-6.2-sol"})
	got := h.waitTicket(tk2.ID, "failed", func(t domain.Ticket) bool { return t.Status == domain.StatusFailed })
	if !strings.Contains(got.StatusNote, "needs a new sign-in") {
		t.Fatalf("note = %q", got.StatusNote)
	}
}

// The run's file gets a fresh token shortly before its own expires.
func TestChatGPTTokenRenewedWhileRunning(t *testing.T) {
	h, f := newChatGPTHarness(t)
	a := h.chatgptAccount(f, "a", 0)
	tk := h.newTicket(domain.Ticket{Agent: domain.AgentPi, Model: "chatgpt/gpt-6.2-sol"})
	r := h.nextRun()
	ar := h.o.activeFor(tk.ID)
	if ar == nil || ar.chatgpt == nil {
		t.Fatal("no ChatGPT credential on the run")
	}
	// Not due yet: nothing changes.
	f.set(a.ID, "eyJ.second", h.clock.Now().Add(2*time.Hour))
	if err := h.o.renewOnce(h.ctx, ar.chatgpt); err != nil {
		t.Fatal(err)
	}
	if got := authKey(t, r); got != "eyJ.access-a" {
		t.Fatalf("renewed too early: %q", got)
	}
	h.clock.Advance(52 * time.Minute)
	if err := h.o.renewOnce(h.ctx, ar.chatgpt); err != nil {
		t.Fatal(err)
	}
	if got := authKey(t, r); got != "eyJ.second" {
		t.Fatalf("after renewal: %q", got)
	}
	r.Sess.Finish(agent.Event{Summary: "done"})
	h.waitInactive(tk.ID)
	// A renewal racing the end of the run writes nothing.
	f.set(a.ID, "eyJ.third", h.clock.Now())
	if err := h.o.renewOnce(h.ctx, ar.chatgpt); err != nil {
		t.Fatal(err)
	}
	if got := authKey(t, r); got != "" {
		t.Fatalf("a renewal after the end wrote %q", got)
	}
}

// A Manager message on the ChatGPT plan with every ChatGPT account at its
// limit gets a reply saying so.
func TestManagerOnChatGPTSaysWhenAccountsAreLimited(t *testing.T) {
	h, f := newChatGPTHarness(t)
	a := h.chatgptAccount(f, "a", 0)
	reset := h.clock.Now().Add(3 * time.Hour)
	a.ExhaustedTill = &reset
	if err := h.st.UpdateAccount(h.ctx, a); err != nil {
		t.Fatal(err)
	}
	c, err := h.o.StartConversation(h.ctx, h.project.ID, NewConversation{ManagerMessage: ManagerMessage{Text: "status?"}, Agent: domain.AgentPi, Model: "chatgpt/gpt-6.2-sol"})
	if err != nil {
		t.Fatal(err)
	}
	h.noRun(100 * time.Millisecond)
	evs, _ := h.st.TicketEvents(h.ctx, c.ID, 0, 10)
	want := fmt.Sprintf("Every ChatGPT account is at its usage limit; the next one resets %s", reset.Add(time.Minute).Local().Format(time.RFC1123))
	if len(evs) != 2 || !strings.Contains(evs[1].Text, want) {
		t.Fatalf("events = %+v", evs)
	}
	runs, _ := h.st.TicketRuns(h.ctx, c.ID)
	if len(runs) != 1 || runs[0].Status != domain.RunLimited {
		t.Fatalf("runs = %+v", runs)
	}
}

// A ChatGPT-plan run cut off by a restart leaves no access token behind.
func TestRecoverRemovesChatGPTToken(t *testing.T) {
	// The scheduler stays stopped: its own recover at start-up would race
	// this one and could fail the run before its token file is written.
	h, _ := newChatGPTHarness(t, withoutRun())
	tk := h.newTicket(domain.Ticket{Agent: domain.AgentPi, Model: "chatgpt/gpt-6.2-sol", Status: domain.StatusWorking})
	if _, err := h.st.CreateRun(h.ctx, domain.Run{TicketID: tk.ID, Stage: tk.Stage, Agent: domain.AgentPi,
		Model: tk.Model, Status: domain.RunRunning}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(h.o.homeDir(tk), piAgentDir, authFile)
	writeFile(t, file, `{"openai":{"type":"api_key","key":"eyJ.old"}}`)
	if err := h.o.recover(h.ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the interrupted run's token is still there: %v", err)
	}
}

// A run whose token OpenAI refuses because the account was signed out
// marks the account and continues its stage on the next one; with none
// left the ticket fails saying to sign in again. Any other refusal fails
// the run as before.
func TestChatGPTSignInLostSwitchesAccount(t *testing.T) {
	h, f := newChatGPTHarness(t)
	a := h.chatgptAccount(f, "a", 0)
	b := h.chatgptAccount(f, "b", 1)
	tk := h.newTicket(domain.Ticket{Agent: domain.AgentPi, Model: "chatgpt/gpt-6.2-sol"})

	r1 := h.nextRun()
	f.mu.Lock()
	f.revoked[a.ID] = true
	f.mu.Unlock()
	r1.Sess.Finish(agent.Event{Err: errors.New(`pi: OpenAI API error (401): {"error":{"code":"token_revoked"}}`)})
	r2 := h.nextRun()
	if got := h.run(r1.ID()); got.Status != domain.RunLimited || got.Error != signInStopped {
		t.Fatalf("first run = %s %q", got.Status, got.Error)
	}
	if acc, _ := h.st.Account(h.ctx, a.ID); !acc.NeedsSignIn {
		t.Fatal("the signed-out account is not marked")
	}
	if got := h.run(r2.ID()).AccountID; got != b.ID {
		t.Fatalf("second run account = %d, want b", got)
	}

	// A refusal while the sign-in still works is the run's own failure.
	r2.Sess.Finish(agent.Event{Err: errors.New("pi: OpenAI API error (401): model not allowed")})
	got := h.waitTicket(tk.ID, "failed", func(t domain.Ticket) bool { return t.Status == domain.StatusFailed })
	if !strings.Contains(got.StatusNote, "model not allowed") {
		t.Fatalf("note = %q", got.StatusNote)
	}
	if acc, _ := h.st.Account(h.ctx, b.ID); acc.NeedsSignIn {
		t.Fatal("a working account was marked")
	}

	// The last account signed out too: the ticket says to sign in again.
	if _, err := h.o.RetryTicket(h.ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	r3 := h.nextRun()
	f.mu.Lock()
	f.revoked[b.ID] = true
	f.mu.Unlock()
	r3.Sess.Finish(agent.Event{Err: errors.New("pi: OpenAI API error (401): signed out")})
	h.waitTicket(tk.ID, "failed again", func(t domain.Ticket) bool {
		return t.Status == domain.StatusFailed && strings.Contains(t.StatusNote, "needs a new sign-in")
	})
	h.noRun(50 * time.Millisecond)
}
