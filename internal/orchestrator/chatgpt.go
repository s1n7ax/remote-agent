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
	"time"

	"github.com/s1n7ax/remote-agent/internal/chatgpt"
	"github.com/s1n7ax/remote-agent/internal/domain"
)

// ChatGPT hands out the access tokens of ChatGPT accounts (chatgpt.Service):
// one that is good for at least chatgpt.RefreshBefore, refreshed first when
// needed, and when it expires. An account whose sign-in OpenAI rejects
// gives chatgpt.ErrNeedsSignIn and is marked so runs skip it.
type ChatGPT interface {
	Access(ctx context.Context, accountID int64) (token string, expires time.Time, err error)
	// Recheck refreshes the account's sign-in now: chatgpt.ErrNeedsSignIn
	// (and the account marked) when OpenAI rejects it.
	Recheck(ctx context.Context, accountID int64) error
}

// chatgptRenewEvery is how often a live ChatGPT-plan run's access token is
// checked; it is renewed once it has less than chatgpt.RefreshBefore left.
const chatgptRenewEvery = time.Minute

// authFile is pi's credential file in its agent dir.
const authFile = "auth.json"

// piAgentDir is pi's agent dir (PI_CODING_AGENT_DIR) under a run's home.
var piAgentDir = filepath.Join(".pi", "agent")

// usableKey reports whether token can be pi's key as it is: pi runs a key
// starting with "!" as a command, and whitespace or control characters
// would change what it reads.
func usableKey(token string) bool {
	if token == "" || token[0] == '!' {
		return false
	}
	for _, r := range token {
		if r <= ' ' || r == 0x7f {
			return false
		}
	}
	return true
}

// chatgptAuth is a ChatGPT-plan run's credential file: pi's auth.json in the
// run's agent dir, holding the account's current access token as the
// openai provider's key. The refresh token never leaves the app.
type chatgptAuth struct {
	account int64
	home    string // the run's $HOME
	rel     string // auth.json under home

	mu      sync.Mutex
	token   string
	expires time.Time
	done    bool // the run ended and the file is gone
}

// startChatGPT writes the run's credential file: the access token for a run
// on the ChatGPT plan, and none for any other Pi run (a file an earlier run
// of the ticket left behind is removed).
func (o *Orchestrator) startChatGPT(ar *activeRun, root *os.Root, cfgRel string, c credentials) error {
	rel := filepath.Join(cfgRel, authFile)
	if c.chatgpt == "" {
		return root.RemoveAll(rel)
	}
	if err := writeAuth(root, rel, c.chatgpt); err != nil {
		return err
	}
	ar.chatgpt = &chatgptAuth{account: c.account.ID, home: o.homeDir(ar.ticket), rel: rel, token: c.chatgpt, expires: c.expires}
	return nil
}

// writeAuth replaces pi's auth.json at rel under root with one holding token
// as the openai provider's key; pi takes a key without an API key's "sk-"
// sent to api.openai.com for a Sign in with ChatGPT token. The file is
// written aside and renamed into place: pi reads it for every request and
// must never find it missing or half written.
func writeAuth(root *os.Root, rel, token string) error {
	if !usableKey(token) {
		return errors.New("the ChatGPT access token has an unexpected form")
	}
	data, err := json.Marshal(map[string]any{"openai": map[string]string{"type": "api_key", "key": token}})
	if err != nil {
		return err
	}
	tmp := rel + ".new"
	if err := writeNew(root, tmp, data); err != nil {
		return err
	}
	return root.Rename(tmp, rel)
}

// renewChatGPT keeps a ChatGPT-plan run's access token fresh while the run
// lives: shortly before it expires, the app gets the account's current
// token (refreshing the account once for every run on it) and rewrites the
// run's file. The returned func stops it.
func (o *Orchestrator) renewChatGPT(ctx context.Context, ar *activeRun) (stop func()) {
	a := ar.chatgpt
	if a == nil || o.chatgpt == nil {
		return func() {}
	}
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(chatgptRenewEvery)
		defer t.Stop()
		warned := false
		for {
			select {
			case <-done:
				return
			case <-t.C:
			}
			if err := o.renewOnce(ctx, a); err != nil {
				if !warned {
					o.event(ctx, ar, domain.EventError, "could not renew the ChatGPT sign-in: "+err.Error())
				}
				warned = true
				continue
			}
			warned = false
		}
	}()
	return func() { close(done) }
}

// renewOnce rewrites a's file with a fresh token when its own is about to
// expire.
func (o *Orchestrator) renewOnce(ctx context.Context, a *chatgptAuth) error {
	a.mu.Lock()
	due := !a.done && a.expires.Sub(o.now()) < chatgpt.RefreshBefore
	a.mu.Unlock()
	if !due {
		return nil
	}
	tok, exp, err := o.chatgpt.Access(ctx, a.account)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.done || tok == a.token {
		if exp.After(a.expires) {
			a.expires = exp
		}
		return nil
	}
	root, err := os.OpenRoot(a.home)
	if err != nil {
		return fmt.Errorf("open home: %w", err)
	}
	defer root.Close()
	if err := writeAuth(root, a.rel, tok); err != nil {
		return err
	}
	a.token, a.expires = tok, exp
	return nil
}

// dropChatGPT removes a ChatGPT-plan run's credential file once the run has
// ended (or did not start), before the ticket's next run can begin.
func (o *Orchestrator) dropChatGPT(ar *activeRun) {
	a := ar.chatgpt
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.done {
		return
	}
	a.done = true
	root, err := os.OpenRoot(a.home)
	if err == nil {
		err = root.RemoveAll(a.rel)
		root.Close()
	}
	if err != nil {
		o.log.Warn("remove the ChatGPT sign-in of a run", "run", ar.run.ID, "err", err)
	}
}

// dropStaleChatGPT removes the credential file of a ChatGPT-plan run that
// died with the process, so its access token does not outlive the run.
func (o *Orchestrator) dropStaleChatGPT(ctx context.Context, run domain.Run) {
	t, err := o.st.Ticket(ctx, run.TicketID)
	if err != nil {
		return
	}
	root, err := os.OpenRoot(o.homeDir(t))
	if err != nil {
		return
	}
	defer root.Close()
	if err := root.RemoveAll(filepath.Join(piAgentDir, authFile)); err != nil {
		o.log.Warn("remove the ChatGPT sign-in of an interrupted run", "run", run.ID, "err", err)
	}
}

// signInLost reports whether a ChatGPT-plan run failed because its account's
// sign-in stopped working: OpenAI refused the access token (401) and a
// refresh is refused too, which marks the account as needing a new sign-in.
// Such a run continues its stage on another account, like a usage limit.
func (o *Orchestrator) signInLost(ctx context.Context, ar *activeRun, runErr error) bool {
	if ar.chatgpt == nil || o.chatgpt == nil || runErr == nil || !strings.Contains(runErr.Error(), "(401)") {
		return false
	}
	if !errors.Is(o.chatgpt.Recheck(ctx, ar.chatgpt.account), chatgpt.ErrNeedsSignIn) {
		return false
	}
	o.event(ctx, ar, domain.EventSystem, "the account's ChatGPT sign-in stopped working; it needs a new sign-in in Settings")
	return true
}
