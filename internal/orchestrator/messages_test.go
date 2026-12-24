package orchestrator

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/s1n7ax/sprintmind/internal/agent"
	"github.com/s1n7ax/sprintmind/internal/domain"
)

// userLines are the texts of the messages the user sent to a conversation.
func (h *harness) userLines(id int64) []string {
	h.t.Helper()
	evs, err := h.st.TicketEvents(h.ctx, id, 0, 1000)
	if err != nil {
		h.t.Fatal(err)
	}
	var out []string
	for _, ev := range evs {
		if ev.Kind == domain.EventUser {
			out = append(out, ev.Text)
		}
	}
	return out
}

// logSent logs what a session was sent, as the real ones do themselves.
func logSent(s *testSession) {
	s.mu.Lock()
	text, data := s.sent[len(s.sent)-1], s.sentData[len(s.sentData)-1]
	s.mu.Unlock()
	s.Emit(agent.Event{Log: &domain.RunEvent{Kind: domain.EventUser, Text: text, Data: data}})
}

// A retried first message finds the conversation it opened, and so does a
// second message written before the device knew the conversation's id.
func TestConversationOpensOnce(t *testing.T) {
	h := newHarness(t)
	first := NewConversation{Text: "hello", Key: "m1", ConversationKey: "c1"}
	release := h.runner.holdStarts()

	// The device gives up on the first attempt; the retry and a second
	// message come in while the reply is still starting.
	ids := make([]int64, 3)
	errs := make([]error, 3)
	var wg sync.WaitGroup
	send := func(i int, ctx context.Context, in NewConversation) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := h.o.StartConversation(ctx, h.project.ID, in)
			ids[i], errs[i] = c.ID, err
		}()
	}
	reqCtx, giveUp := context.WithCancel(h.ctx)
	send(0, reqCtx, first)
	eventually(t, "the conversation to be listed", func() bool {
		keys, err := h.o.ConversationKeys(h.ctx, h.project.ID)
		return err == nil && len(keys) == 1
	})
	giveUp()
	send(1, h.ctx, first)
	send(2, h.ctx, NewConversation{Text: "and this", Key: "m2", ConversationKey: "c1"})
	h.noRun(50 * time.Millisecond)
	release()
	wg.Wait()
	for i, err := range errs {
		if err != nil || ids[i] != ids[0] || ids[i] == 0 {
			t.Fatalf("attempt %d = conversation %d, %v; want conversation %d", i, ids[i], err, ids[0])
		}
	}
	r := h.nextRun()
	h.noRun(50 * time.Millisecond)
	if got := r.Sess.sent; !slices.Equal(got, []string{"and this"}) {
		t.Fatalf("sent into the reply = %v", got)
	}
	if got := h.userLines(ids[0]); !slices.Equal(got, []string{"hello"}) {
		t.Fatalf("logged messages = %v", got)
	}
	if cs, _ := h.st.Conversations(h.ctx, h.project.ID, domain.StageManager); len(cs) != 1 {
		t.Fatalf("conversations = %d, want 1", len(cs))
	}
	if keys, err := h.o.ConversationKeys(h.ctx, h.project.ID); err != nil || keys[ids[0]] != "c1" || len(keys) != 1 {
		t.Fatalf("conversation keys = %v, %v", keys, err)
	}
	if _, err := h.o.StartConversation(h.ctx, h.project.ID, NewConversation{Text: "x", Key: strings.Repeat("k", 101)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an oversized key: err = %v", err)
	}
}

// A message whose reply did not start was not received: it is not in the
// log, and its retry starts the reply.
func TestRetryAfterAReplyDidNotStart(t *testing.T) {
	h := newHarness(t)
	in := NewConversation{Text: "hello", Key: "m1", ConversationKey: "c1"}
	h.runner.failNext(errors.New("no such program"))
	if _, err := h.o.StartConversation(h.ctx, h.project.ID, in); err == nil || !strings.Contains(err.Error(), "no such program") {
		t.Fatalf("err = %v", err)
	}
	if cs, _ := h.st.Conversations(h.ctx, h.project.ID, domain.StageManager); len(cs) != 0 {
		t.Fatalf("an empty conversation was left: %+v", cs)
	}
	c, err := h.o.StartConversation(h.ctx, h.project.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	h.nextRun().Sess.Finish(agent.Event{Summary: "hi"})
	h.waitInactive(c.ID)

	h.runner.failNext(errors.New("no such program"))
	if err := h.o.Ask(h.ctx, c.ID, "go on", "m2"); err == nil {
		t.Fatal("a reply that did not start was reported as sent")
	}
	if got := h.userLines(c.ID); !slices.Equal(got, []string{"hello"}) {
		t.Fatalf("logged messages = %v", got)
	}
	// startRun can also decline without an error of its own.
	h.o.mu.Lock()
	h.o.cleaning[c.ID] = true
	h.o.mu.Unlock()
	if err := h.o.Ask(h.ctx, c.ID, "go on", "m2"); !errors.Is(err, ErrNotDelivered) {
		t.Fatalf("a declined start: err = %v, want ErrNotDelivered", err)
	}
	h.o.mu.Lock()
	delete(h.o.cleaning, c.ID)
	h.o.mu.Unlock()

	for range 2 { // the second is a retry whose answer was lost
		if err := h.o.Ask(h.ctx, c.ID, "go on", "m2"); err != nil {
			t.Fatal(err)
		}
	}
	r := h.nextRun()
	h.noRun(50 * time.Millisecond)
	if len(r.Sess.sent) != 0 {
		t.Fatalf("the retry was sent again: %v", r.Sess.sent)
	}
	r.Sess.Finish(agent.Event{})
	h.waitInactive(c.ID)
	if err := h.o.Ask(h.ctx, c.ID, "go on", "m2"); err != nil { // after the reply too
		t.Fatal(err)
	}
	h.noRun(50 * time.Millisecond)
	if got := h.userLines(c.ID); !slices.Equal(got, []string{"hello", "go on"}) {
		t.Fatalf("logged messages = %v", got)
	}
}

// Messages sent while a reply starts wait for it and arrive in order; one
// that meets a reply just ending starts the next one.
func TestAskWaitsForTheReply(t *testing.T) {
	h := newHarness(t)
	c, err := h.o.StartConversation(h.ctx, h.project.ID, NewConversation{Text: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	r := h.nextRun()

	// The session is over, but the run has not settled: its events are held
	// back by a lock settle needs.
	h.o.tmu.Lock()
	r.Sess.Finish(agent.Event{Summary: "hi"})
	done := make(chan error, 1)
	go func() { done <- h.o.Ask(h.ctx, c.ID, "one more", "m2") }()
	select {
	case err := <-done:
		h.o.tmu.Unlock()
		t.Fatalf("answered before the reply settled: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	release := h.runner.holdStarts()
	h.o.tmu.Unlock()
	eventually(t, "the next reply to start", func() bool { return h.o.activeFor(c.ID) != nil && h.o.activeFor(c.ID).run.ID != r.ID() })
	second := make(chan error, 1)
	go func() { second <- h.o.Ask(h.ctx, c.ID, "and another", "m3") }()
	select {
	case err := <-second:
		release()
		t.Fatalf("a message sent while the reply starts was answered early: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	release()
	if err := errors.Join(<-done, <-second); err != nil {
		t.Fatal(err)
	}
	r2 := h.nextRun()
	if !strings.Contains(r2.Spec.Prompt, "one more") || !slices.Equal(r2.Sess.sent, []string{"and another"}) {
		t.Fatalf("prompt = %q, sent = %v", r2.Spec.Prompt, r2.Sess.sent)
	}
}

// A reply that continues on another account takes a message sent meanwhile.
func TestAskWhileTheReplySwitchesAccount(t *testing.T) {
	h := newHarness(t)
	for _, tok := range []string{"token-a", "token-b"} {
		if _, err := h.st.CreateAccount(h.ctx, domain.Account{Label: tok}, tok); err != nil {
			t.Fatal(err)
		}
	}
	c, err := h.o.StartConversation(h.ctx, h.project.ID, NewConversation{Text: "hello", Agent: domain.AgentClaude})
	if err != nil {
		t.Fatal(err)
	}
	r := h.nextRun()
	release := h.runner.holdStarts()
	r.Sess.Emit(agent.Event{Limit: &agent.Limit{ResetsAt: h.clock.Now().Add(time.Hour), Type: "five_hour"}})
	eventually(t, "the reply to continue", func() bool { ar := h.o.activeFor(c.ID); return ar != nil && ar.run.ID != r.ID() })
	done := make(chan error, 1)
	go func() { done <- h.o.Ask(h.ctx, c.ID, "also this", "m2") }()
	time.Sleep(20 * time.Millisecond)
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := h.nextRun().Sess.sent; !slices.Equal(got, []string{"also this"}) {
		t.Fatalf("sent = %v", got)
	}
	h.noRun(50 * time.Millisecond)
}

// A message to a run is delivered once, only to the run it was written for.
func TestMessageToARun(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	r := h.nextRun()
	msg := TicketMessage{Text: "use tabs", RunID: r.ID(), Key: "m1"}
	for range 2 { // before the agent's log line is stored
		if err := h.o.SendMessage(h.ctx, tk.ID, msg); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(r.Sess.sent, []string{"use tabs"}) {
		t.Fatalf("sent = %v", r.Sess.sent)
	}
	logSent(r.Sess)
	eventually(t, "the message to be logged", func() bool { return len(h.userLines(tk.ID)) == 1 })
	if err := h.o.SendMessage(h.ctx, tk.ID, TicketMessage{Text: "old", RunID: r.ID() + 100, Key: "m2"}); !errors.Is(err, ErrRunEnded) {
		t.Fatalf("a message for another run: err = %v", err)
	}
	r.Sess.Finish(agent.Event{Err: errors.New("boom")})
	h.waitInactive(tk.ID)
	// It arrived, so its retry succeeds even now.
	if err := h.o.SendMessage(h.ctx, tk.ID, msg); err != nil {
		t.Fatal(err)
	}
	if err := h.o.SendMessage(h.ctx, tk.ID, TicketMessage{Text: "late", RunID: r.ID(), Key: "m3"}); !errors.Is(err, ErrRunEnded) {
		t.Fatalf("a late message: err = %v", err)
	}
	if len(r.Sess.sent) != 1 {
		t.Fatalf("sent = %v", r.Sess.sent)
	}
}

// While the agent is still starting there is no session to give a message.
func TestMessageWhileTheRunStarts(t *testing.T) {
	h := newHarness(t)
	release := h.runner.holdStarts()
	tk := h.newTicket(domain.Ticket{Stage: domain.StageBuild})
	eventually(t, "the run to be active", func() bool { return h.o.activeFor(tk.ID) != nil })
	err := h.o.SendMessage(h.ctx, tk.ID, TicketMessage{Text: "early", Key: "m1"})
	release()
	if !errors.Is(err, ErrNotDelivered) {
		t.Fatalf("err = %v, want ErrNotDelivered", err)
	}
	h.nextRun()
	if err := h.o.SendMessage(h.ctx, tk.ID, TicketMessage{Text: "early", Key: "m1"}); err != nil {
		t.Fatal(err)
	}
}
