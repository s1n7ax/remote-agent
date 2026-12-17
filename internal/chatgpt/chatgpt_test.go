package chatgpt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/s1n7ax/remote-agent/internal/domain"
	"github.com/s1n7ax/remote-agent/internal/store"
)

// fakeAuth is OpenAI's token endpoint: it hands out access tokens and
// rotates refresh tokens, accepting each refresh token once.
type fakeAuth struct {
	mu       sync.Mutex
	n        int
	valid    map[string]bool // refresh tokens not used yet
	scope    string
	lifetime int
	down     bool
	forms    []url.Values
	refreshs atomic.Int32
	delay    time.Duration
}

func (f *fakeAuth) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != tokenPath || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	_ = r.ParseForm()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.forms = append(f.forms, r.PostForm)
	if f.down {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		if r.PostForm.Get("code") != "good-code" || r.PostForm.Get("client_id") != "issued-client" {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":"invalid_grant"}`)
			return
		}
	case "refresh_token":
		f.refreshs.Add(1)
		time.Sleep(f.delay)
		if !f.valid[r.PostForm.Get("refresh_token")] {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":"invalid_grant","error_description":"refresh_token_invalidated"}`)
			return
		}
		delete(f.valid, r.PostForm.Get("refresh_token"))
	}
	f.n++
	refresh := fmt.Sprintf("refresh-%d", f.n)
	f.valid[refresh] = true
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token": fmt.Sprintf("access-%d", f.n), "refresh_token": refresh, "id_token": "id",
		"expires_in": f.lifetime, "scope": f.scope,
	})
}

type fixture struct {
	t    *testing.T
	ctx  context.Context
	st   *store.Store
	auth *fakeAuth
	svc  *Service
	now  time.Time
	mu   sync.Mutex
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f := &fixture{t: t, ctx: context.Background(), st: st, now: time.Now().UTC(),
		auth: &fakeAuth{valid: map[string]bool{}, scope: "openid offline_access " + directScope, lifetime: 3600}}
	srv := httptest.NewServer(f.auth)
	t.Cleanup(srv.Close)
	f.svc = &Service{St: st, AuthURL: srv.URL, Now: f.clock}
	return f
}

func (f *fixture) clock() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *fixture) advance(d time.Duration) {
	f.mu.Lock()
	f.now = f.now.Add(d)
	f.mu.Unlock()
}

// callback is the address the browser lands on after approving si.
func callback(t *testing.T, si SignIn, code string) string {
	t.Helper()
	u, err := url.Parse(si.URL)
	if err != nil {
		t.Fatal(err)
	}
	q := url.Values{"code": {code}, "state": {u.Query().Get("state")}, "client_id": {"issued-client"}}
	return RedirectURI + "?" + q.Encode()
}

// signIn adds a ChatGPT account through the phone flow.
func (f *fixture) signIn(label string) domain.Account {
	f.t.Helper()
	si, err := f.svc.Begin(f.ctx, 0)
	if err != nil {
		f.t.Fatal(err)
	}
	a, err := f.svc.Finish(f.ctx, si.ID, callback(f.t, si, "good-code"), label)
	if err != nil {
		f.t.Fatal(err)
	}
	return a
}

func TestSignInLinkMatchesPi(t *testing.T) {
	f := newFixture(t)
	si, err := f.svc.Begin(f.ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(si.URL)
	q := u.Query()
	host, _, _ := f.st.Setting(f.ctx, SettingHostID)
	for k, want := range map[string]string{
		"client_id": "dynamic_agent_client", "agent_name_hint": "Pi", "ext_agent_host_id": "urn:uuid:" + host,
		"response_type": "code", "redirect_uri": RedirectURI, "resource": "https://api.openai.com/v1",
		"scope": "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct", "code_challenge_method": "S256",
	} {
		if got := q.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if u.Path != authorizePath || q.Get("state") == "" || q.Get("code_challenge") == "" || q.Get("nonce") == "" {
		t.Errorf("link = %s", si.URL)
	}
	if len(host) != 36 {
		t.Errorf("installation id %q is not a UUID", host)
	}
	// One installation id for every sign-in.
	si2, _ := f.svc.Begin(f.ctx, 0)
	u2, _ := url.Parse(si2.URL)
	if u2.Query().Get("ext_agent_host_id") != q.Get("ext_agent_host_id") || u2.Query().Get("state") == q.Get("state") {
		t.Error("a second sign-in must keep the installation id and get its own state")
	}
}

func TestFinishAddsAccount(t *testing.T) {
	f := newFixture(t)
	a := f.signIn("Plus — me")
	if a.Kind != domain.AccountChatGPT || a.Label != "Plus — me" || a.Priority != 0 {
		t.Fatalf("account = %+v", a)
	}
	form := f.auth.forms[0]
	if form.Get("code_verifier") == "" || form.Get("redirect_uri") != RedirectURI || form.Get("client_id") != "issued-client" {
		t.Errorf("exchange form = %v", form)
	}
	raw, _ := f.st.AccountToken(f.ctx, a.ID)
	var c Credential
	if err := json.Unmarshal([]byte(raw), &c); err != nil || c.Refresh != "refresh-1" || c.ClientID != "issued-client" {
		t.Fatalf("stored credential = %s", raw)
	}
	b := f.signIn("")
	if b.Priority != 1 || b.Label != "ChatGPT 2" {
		t.Fatalf("second account = %+v", b)
	}
}

func TestFinishRejectsBadAddresses(t *testing.T) {
	f := newFixture(t)
	si, err := f.svc.Begin(f.ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	other, _ := f.svc.Begin(f.ctx, 0)
	good := callback(t, si, "good-code")
	for name, tc := range map[string]struct{ id, address, want string }{
		"not a url":       {si.ID, "hello", "Paste the whole address"},
		"other page":      {si.ID, "https://chatgpt.com/?code=x", "Paste the whole address"},
		"denied":          {si.ID, RedirectURI + "?error=access_denied&state=x", "did not approve"},
		"other sign-in":   {si.ID, callback(t, other, "good-code"), "from another sign-in"},
		"no code":         {si.ID, strings.Replace(good, "code=good-code", "code=", 1), "incomplete"},
		"used code":       {si.ID, callback(t, si, "used-code"), "refused this sign-in"},
		"unknown sign-in": {"nope", good, "expired"},
	} {
		_, err := f.svc.Finish(f.ctx, tc.id, tc.address, "x")
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want an ErrInvalid saying %q", name, err, tc.want)
		}
	}
	if accs, _ := f.st.Accounts(f.ctx); len(accs) != 0 {
		t.Fatalf("a refused address added %d accounts", len(accs))
	}
	// The sign-in stays open after a wrong paste…
	if _, err := f.svc.Finish(f.ctx, si.ID, good, "x"); err != nil {
		t.Fatalf("the right address after wrong ones: %v", err)
	}
	// …and is used once.
	if _, err := f.svc.Finish(f.ctx, si.ID, good, "x"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("second finish: %v", err)
	}
	// After 15 minutes it has expired.
	late, _ := f.svc.Begin(f.ctx, 0)
	f.advance(SignInTTL + time.Second)
	if _, err := f.svc.Finish(f.ctx, late.ID, callback(t, late, "good-code"), "x"); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("expired sign-in: %v", err)
	}
}

func TestFinishRequiresDirectScope(t *testing.T) {
	f := newFixture(t)
	f.auth.scope = "openid offline_access"
	si, _ := f.svc.Begin(f.ctx, 0)
	if _, err := f.svc.Finish(f.ctx, si.ID, callback(t, si, "good-code"), "x"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a grant without %s: %v", directScope, err)
	}
}

func TestAccessRefreshesAndRotates(t *testing.T) {
	f := newFixture(t)
	a := f.signIn("a")
	tok, exp, err := f.svc.Access(f.ctx, a.ID)
	if err != nil || tok != "access-1" {
		t.Fatalf("fresh token = %q, %v", tok, err)
	}
	if !exp.Equal(f.clock().Add(time.Hour)) {
		t.Fatalf("expires %v", exp)
	}
	// Within ten minutes of its expiry the token is replaced, and the
	// rotated refresh token is saved.
	f.advance(51 * time.Minute)
	tok, _, err = f.svc.Access(f.ctx, a.ID)
	if err != nil || tok != "access-2" {
		t.Fatalf("refreshed token = %q, %v", tok, err)
	}
	raw, _ := f.st.AccountToken(f.ctx, a.ID)
	if !strings.Contains(raw, `"refresh-2"`) {
		t.Fatalf("rotated refresh token not saved: %s", raw)
	}
	f.advance(55 * time.Minute)
	if tok, _, err = f.svc.Access(f.ctx, a.ID); err != nil || tok != "access-3" {
		t.Fatalf("second refresh = %q, %v", tok, err)
	}
}

// Runs on one account at the same time refresh it once; the account still
// works afterwards.
func TestAccessSerialisesRefreshes(t *testing.T) {
	f := newFixture(t)
	a := f.signIn("a")
	f.advance(55 * time.Minute)
	f.auth.delay = 20 * time.Millisecond
	var wg sync.WaitGroup
	toks := make([]string, 5)
	for i := range toks {
		wg.Go(func() {
			tok, _, err := f.svc.Access(f.ctx, a.ID)
			if err != nil {
				t.Error(err)
			}
			toks[i] = tok
		})
	}
	wg.Wait()
	if n := f.auth.refreshs.Load(); n != 1 {
		t.Fatalf("%d refreshes, want 1", n)
	}
	for _, tok := range toks {
		if tok != "access-2" {
			t.Fatalf("tokens = %v", toks)
		}
	}
	f.advance(55 * time.Minute)
	if _, _, err := f.svc.Access(f.ctx, a.ID); err != nil {
		t.Fatalf("the account broke after parallel use: %v", err)
	}
}

func TestRevokedSignInNeedsNewSignIn(t *testing.T) {
	f := newFixture(t)
	a := f.signIn("a")
	f.advance(55 * time.Minute)
	// A network failure marks nothing.
	f.auth.down = true
	if _, _, err := f.svc.Access(f.ctx, a.ID); err == nil || errors.Is(err, ErrNeedsSignIn) {
		t.Fatalf("outage: %v", err)
	}
	if acc, _ := f.st.Account(f.ctx, a.ID); acc.NeedsSignIn {
		t.Fatal("an outage marked the account")
	}
	f.auth.down = false
	// Signed out in ChatGPT: the refresh token stops working.
	f.auth.mu.Lock()
	f.auth.valid = map[string]bool{}
	f.auth.mu.Unlock()
	if _, _, err := f.svc.Access(f.ctx, a.ID); !errors.Is(err, ErrNeedsSignIn) {
		t.Fatalf("revoked: %v", err)
	}
	if acc, _ := f.st.Account(f.ctx, a.ID); !acc.NeedsSignIn {
		t.Fatal("a revoked account is not marked")
	}
	n := f.auth.refreshs.Load()
	if _, _, err := f.svc.Access(f.ctx, a.ID); !errors.Is(err, ErrNeedsSignIn) || f.auth.refreshs.Load() != n {
		t.Fatalf("a marked account is tried again: %v", err)
	}

	// Signing in again on the account replaces its credential.
	si, err := f.svc.Begin(f.ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	again, err := f.svc.Finish(f.ctx, si.ID, callback(t, si, "good-code"), "ignored")
	if err != nil || again.ID != a.ID || again.NeedsSignIn || again.Label != "a" {
		t.Fatalf("sign in again = %+v, %v", again, err)
	}
	if tok, _, err := f.svc.Access(f.ctx, a.ID); err != nil || tok == "" {
		t.Fatalf("after signing in again: %q, %v", tok, err)
	}
	if accs, _ := f.st.Accounts(f.ctx); len(accs) != 1 {
		t.Fatalf("signing in again added an account: %d", len(accs))
	}
}

func TestBeginRefusesClaudeAccount(t *testing.T) {
	f := newFixture(t)
	c, _ := f.st.CreateAccount(f.ctx, domain.Account{Label: "max"}, "sk-ant-oat")
	if _, err := f.svc.Begin(f.ctx, c.ID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("sign in a Claude account: %v", err)
	}
	if _, _, err := f.svc.Access(f.ctx, c.ID); err == nil {
		t.Fatal("a Claude account handed out a ChatGPT token")
	}
}

// Recheck refreshes a token that is still fresh: a sign-in that stopped
// working is found and marked at once, a working one gets a new token.
func TestRecheck(t *testing.T) {
	f := newFixture(t)
	a := f.signIn("a")
	if err := f.svc.Recheck(f.ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if tok, _, _ := f.svc.Access(f.ctx, a.ID); tok != "access-2" {
		t.Fatalf("after a recheck the token is %q, want the refreshed one", tok)
	}
	f.auth.mu.Lock()
	f.auth.valid = map[string]bool{}
	f.auth.mu.Unlock()
	if err := f.svc.Recheck(f.ctx, a.ID); !errors.Is(err, ErrNeedsSignIn) {
		t.Fatalf("recheck of a revoked sign-in: %v", err)
	}
	if acc, _ := f.st.Account(f.ctx, a.ID); !acc.NeedsSignIn {
		t.Fatal("not marked")
	}
}
