// Package chatgpt signs ChatGPT accounts in for Pi runs on the ChatGPT plan
// and keeps their access tokens fresh.
//
// The sign-in is the one pi-coding-agent 1.6.0 does for "Sign in with
// ChatGPT" on its openai provider (pi-ai src/auth/oauth/openai-chatgpt.ts):
// PKCE with the dynamic client, the same scope and resource, the redirect
// http://127.0.0.1:1455/auth/callback, an installation id as
// ext_agent_host_id and the agent name "Pi". pi cannot do it here, because
// `pi auth login` needs a terminal, and the redirect never reaches the
// server: the user pastes the address the browser landed on.
//
// The app keeps each account's refresh token; runs get only the short-lived
// access token (ADR 0017). OpenAI rotates the refresh token on every
// refresh, so refreshes of one account are serialised and the new
// credential is saved before its access token is used.
package chatgpt

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/s1n7ax/remote-agent/internal/domain"
	"github.com/s1n7ax/remote-agent/internal/store"
)

const (
	// DefaultAuthURL is OpenAI's sign-in server.
	DefaultAuthURL = "https://auth.openai.com"
	authorizePath  = "/api/accounts/authorize"
	tokenPath      = "/api/accounts/oauth/token"
	// resource is the API the access token is for.
	resource = "https://api.openai.com/v1"
	// RedirectURI is where ChatGPT sends the browser after approval. Nothing
	// listens there; the user copies the address back into the app.
	RedirectURI = "http://127.0.0.1:1455/auth/callback"
	// directScope lets the access token be sent to the API as a key.
	directScope = "chatgpt.tokens.use.direct"
	scope       = "openid profile email offline_access resource.invoke " + directScope
	// dynamicClientID registers a new client at every sign-in; OpenAI
	// returns the issued client id in the redirect.
	dynamicClientID = "dynamic_agent_client"
	// agentName is how ChatGPT's settings list the sign-in, where the user
	// can set its weekly limit.
	agentName = "Pi"

	// SignInTTL is how long a started sign-in waits for its pasted address.
	SignInTTL = 15 * time.Minute
	// RefreshBefore is how long before its expiry an access token is
	// replaced.
	RefreshBefore = 10 * time.Minute
	// refreshTimeout bounds one call to the token endpoint. A refresh is
	// never cancelled by its caller: OpenAI may already have rotated the
	// refresh token, and only saving the answer keeps the account working.
	refreshTimeout = 30 * time.Second

	// SettingHostID holds the installation's id (a UUID), sent with every
	// sign-in as ext_agent_host_id.
	SettingHostID = "chatgpt_host_id"
)

// ErrNeedsSignIn is returned for an account whose sign-in OpenAI rejected
// (revoked, or signed out in ChatGPT): runs skip it until the user signs in
// again.
var ErrNeedsSignIn = errors.New("the ChatGPT account needs a new sign-in: sign in again in Settings")

// ErrInvalid matches the errors of a sign-in the user can correct; their
// text says what to do.
var ErrInvalid = errors.New("invalid sign-in")

// invalidError is an ErrInvalid whose text is the sentence the user sees.
type invalidError string

func (e invalidError) Error() string        { return string(e) }
func (e invalidError) Is(target error) bool { return target == ErrInvalid }

func invalid(msg string) error { return invalidError(msg) }

// Credential is a ChatGPT account's sign-in, stored as JSON as the
// account's token. It never enters a sandbox: runs get only Access.
type Credential struct {
	Access   string    `json:"access"`
	Refresh  string    `json:"refresh"`
	ClientID string    `json:"clientId"`
	Issued   time.Time `json:"issued"`
	Expires  time.Time `json:"expires"`
}

// fresh reports whether the access token is good for long enough at now:
// RefreshBefore, or half its lifetime when it lives shorter than twice that.
func (c Credential) fresh(now time.Time) bool {
	if c.Access == "" {
		return false
	}
	margin := RefreshBefore
	if life := c.Expires.Sub(c.Issued); life > 0 && life/2 < margin {
		margin = life / 2
	}
	return c.Expires.Sub(now) > margin
}

// SignIn is a started sign-in: the user opens URL, approves in ChatGPT and
// pastes the address the browser lands on, before ExpiresAt.
type SignIn struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expiresAt"`
	// AccountID is the account the sign-in replaces the credential of; 0
	// adds a new account.
	AccountID int64 `json:"accountId,omitempty"`
}

type pending struct {
	SignIn
	state, verifier string
}

// Service signs accounts in and hands out their access tokens.
type Service struct {
	St *store.Store
	// AuthURL is OpenAI's sign-in server; DefaultAuthURL when empty (tests
	// and e2e point it at a fake).
	AuthURL string
	// HTTP makes the token requests; http.DefaultClient when nil.
	HTTP *http.Client
	// Now is the clock; time.Now when nil.
	Now func() time.Time

	mu      sync.Mutex
	pending map[string]*pending   // by sign-in id
	locks   map[int64]*sync.Mutex // by account: one refresh at a time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) authURL() string {
	if s.AuthURL != "" {
		return strings.TrimRight(s.AuthURL, "/")
	}
	return DefaultAuthURL
}

// Begin starts a sign-in: for a new account, or (accountID set) to replace
// the credential of a ChatGPT account that needs a new sign-in.
func (s *Service) Begin(ctx context.Context, accountID int64) (SignIn, error) {
	if accountID != 0 {
		a, err := s.St.Account(ctx, accountID)
		if err != nil {
			return SignIn{}, err
		}
		if a.Kind != domain.AccountChatGPT {
			return SignIn{}, invalid(fmt.Sprintf("%s is not a ChatGPT account.", a.Label))
		}
	}
	host, err := s.hostID(ctx)
	if err != nil {
		return SignIn{}, err
	}
	verifier := random(32)
	sum := sha256.Sum256([]byte(verifier))
	p := &pending{state: random(32), verifier: verifier}
	p.ID = randomHex(12)
	p.AccountID = accountID
	p.ExpiresAt = s.now().Add(SignInTTL)
	q := url.Values{
		"client_id":             {dynamicClientID},
		"agent_name_hint":       {agentName},
		"ext_agent_host_id":     {"urn:uuid:" + host},
		"response_type":         {"code"},
		"redirect_uri":          {RedirectURI},
		"resource":              {resource},
		"scope":                 {scope},
		"state":                 {p.state},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
		"nonce":                 {random(32)},
	}
	p.URL = s.authURL() + authorizePath + "?" + q.Encode()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending == nil {
		s.pending = map[string]*pending{}
	}
	for id, old := range s.pending {
		if !s.now().Before(old.ExpiresAt) {
			delete(s.pending, id)
		}
	}
	s.pending[p.ID] = p
	return p.SignIn, nil
}

// hostID returns the installation's id, creating it on first use.
func (s *Service) hostID(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, found, err := s.St.Setting(ctx, SettingHostID)
	if err != nil {
		return "", err
	}
	if found && id != "" {
		return id, nil
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = b[6]&0x0f | 0x40 // version 4
	b[8] = b[8]&0x3f | 0x80 // RFC 4122 variant
	h := hex.EncodeToString(b)
	id = h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
	return id, s.St.SetSetting(ctx, SettingHostID, id)
}

// Finish completes sign-in id with the address the browser landed on: a new
// ChatGPT account labelled label (last in the order), or the new credential
// of the account the sign-in was started for. A wrong, expired or foreign
// address is refused with what to do, and changes nothing; the sign-in
// stays open until it expires, so the user can paste again.
func (s *Service) Finish(ctx context.Context, id, address, label string) (domain.Account, error) {
	s.mu.Lock()
	p := s.pending[id]
	if p != nil && !s.now().Before(p.ExpiresAt) {
		delete(s.pending, id)
		p = nil
	}
	s.mu.Unlock()
	if p == nil {
		return domain.Account{}, invalid("This sign-in expired. Get a new sign-in link, approve it in ChatGPT, and paste the address within 15 minutes.")
	}
	code, clientID, err := parseCallback(address, p.state)
	if err != nil {
		return domain.Account{}, err
	}
	cred, err := s.exchange(ctx, code, p.verifier, clientID)
	if err != nil {
		return domain.Account{}, err
	}
	raw, err := json.Marshal(cred)
	if err != nil {
		return domain.Account{}, err
	}
	s.mu.Lock()
	if s.pending[id] != p {
		s.mu.Unlock()
		return domain.Account{}, invalid("This sign-in was already used. Get a new sign-in link to add another account.")
	}
	delete(s.pending, id)
	s.mu.Unlock()
	if p.AccountID != 0 {
		if err := s.St.SetAccountToken(ctx, p.AccountID, string(raw)); err != nil {
			return domain.Account{}, err
		}
		return s.St.Account(ctx, p.AccountID)
	}
	accs, err := s.St.AccountsOf(ctx, domain.AccountChatGPT)
	if err != nil {
		return domain.Account{}, err
	}
	prio := 0
	for _, a := range accs {
		prio = max(prio, a.Priority+1)
	}
	if label = strings.TrimSpace(label); label == "" {
		label = fmt.Sprintf("ChatGPT %d", len(accs)+1)
	}
	return s.St.CreateAccount(ctx, domain.Account{Kind: domain.AccountChatGPT, Label: label, Priority: prio}, string(raw))
}

// parseCallback reads the code and the issued client id from the pasted
// address, checking it belongs to the sign-in with state.
func parseCallback(address, state string) (code, clientID string, err error) {
	address = strings.TrimSpace(address)
	u, perr := url.Parse(address)
	want, _ := url.Parse(RedirectURI)
	if perr != nil || u.Scheme != want.Scheme || u.Host != want.Host || u.Path != want.Path {
		return "", "", invalid("Paste the whole address your browser landed on after you approved in ChatGPT; it starts with " + RedirectURI + ".")
	}
	q := u.Query()
	if e := q.Get("error"); e != "" {
		return "", "", invalid(fmt.Sprintf("ChatGPT did not approve the sign-in (%s). Get a new sign-in link and approve it in ChatGPT.", e))
	}
	if q.Get("state") != state {
		return "", "", invalid("This address is from another sign-in. Open the sign-in link shown here, approve it, and paste the address you land on.")
	}
	code, clientID = q.Get("code"), strings.TrimSpace(q.Get("client_id"))
	if code == "" || clientID == "" {
		return "", "", invalid("The address is incomplete. Copy the whole address from your browser's address bar and paste it again.")
	}
	return code, clientID, nil
}

// tokenResponse is the token endpoint's answer.
type tokenResponse struct {
	AccessToken  string  `json:"access_token"`
	RefreshToken string  `json:"refresh_token"`
	ExpiresIn    float64 `json:"expires_in"`
	IDToken      string  `json:"id_token"`
	Scope        string  `json:"scope"`
}

// statusError is a token request OpenAI answered with an error status.
type statusError struct {
	status int
	body   string
}

func (e *statusError) Error() string {
	return fmt.Sprintf("OpenAI sign-in server answered %d: %s", e.status, e.body)
}

// rejected reports whether OpenAI refused the grant itself (a used, expired
// or revoked code or refresh token), as opposed to failing to answer.
func rejected(err error) bool {
	var se *statusError
	return errors.As(err, &se) && se.status >= 400 && se.status < 500 && se.status != http.StatusTooManyRequests
}

func (s *Service) exchange(ctx context.Context, code, verifier, clientID string) (Credential, error) {
	tr, err := s.token(ctx, url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"code":          {code},
		"code_verifier": {verifier},
		"redirect_uri":  {RedirectURI},
		"resource":      {resource},
	})
	if rejected(err) {
		return Credential{}, invalid("ChatGPT refused this sign-in; it may be used already or too old. Get a new sign-in link and try again.")
	}
	if err != nil {
		return Credential{}, err
	}
	if tr.IDToken == "" {
		return Credential{}, errors.New("OpenAI's sign-in answer has no ID token")
	}
	cred, err := s.credential(tr, clientID)
	if errors.Is(err, errNoDirectScope) {
		return Credential{}, invalid("ChatGPT did not let Pi use your plan. Get a new sign-in link and approve every permission it asks for.")
	}
	return cred, err
}

var errNoDirectScope = errors.New("the ChatGPT sign-in does not grant " + directScope)

func (s *Service) credential(tr tokenResponse, clientID string) (Credential, error) {
	if tr.AccessToken == "" || tr.RefreshToken == "" || tr.ExpiresIn <= 0 {
		return Credential{}, errors.New("OpenAI's sign-in answer lacks a token or its lifetime")
	}
	if !slices.Contains(strings.Fields(tr.Scope), directScope) {
		return Credential{}, errNoDirectScope
	}
	now := s.now()
	return Credential{
		Access: tr.AccessToken, Refresh: tr.RefreshToken, ClientID: clientID,
		Issued: now, Expires: now.Add(time.Duration(tr.ExpiresIn * float64(time.Second))),
	}, nil
}

func (s *Service) token(ctx context.Context, form url.Values) (tokenResponse, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), refreshTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.authURL()+tokenPath, strings.NewReader(form.Encode()))
	if err != nil {
		return tokenResponse{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	hc := s.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return tokenResponse{}, fmt.Errorf("reach OpenAI's sign-in server: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return tokenResponse{}, fmt.Errorf("read OpenAI's sign-in answer: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return tokenResponse{}, &statusError{status: resp.StatusCode, body: truncate(strings.TrimSpace(string(body)), 300)}
	}
	var tr tokenResponse
	if err := json.Unmarshal(body, &tr); err != nil {
		return tokenResponse{}, fmt.Errorf("read OpenAI's sign-in answer: %w", err)
	}
	return tr, nil
}

// Access returns an access token of ChatGPT account id that is good for at
// least RefreshBefore, refreshing it first when needed, and when it expires.
// Refreshes of one account are serialised, and the rotated credential is
// saved before the token is returned. An account whose sign-in OpenAI
// rejects is marked as needing a new sign-in and gives ErrNeedsSignIn; a
// network error marks nothing.
func (s *Service) Access(ctx context.Context, id int64) (string, time.Time, error) {
	return s.access(ctx, id, false)
}

// Recheck refreshes account id's sign-in now, however fresh its access
// token is. After OpenAI refused a run's token it tells a sign-in that
// stopped working (ErrNeedsSignIn, and the account is marked) from a
// passing failure (nil).
func (s *Service) Recheck(ctx context.Context, id int64) error {
	_, _, err := s.access(ctx, id, true)
	return err
}

func (s *Service) access(ctx context.Context, id int64, force bool) (string, time.Time, error) {
	lock := s.lock(id)
	lock.Lock()
	defer lock.Unlock()
	a, err := s.St.Account(ctx, id)
	if err != nil {
		return "", time.Time{}, err
	}
	if a.Kind != domain.AccountChatGPT {
		return "", time.Time{}, fmt.Errorf("account %d is not a ChatGPT account", id)
	}
	if a.NeedsSignIn {
		return "", time.Time{}, ErrNeedsSignIn
	}
	raw, err := s.St.AccountToken(ctx, id)
	if err != nil {
		return "", time.Time{}, err
	}
	var cred Credential
	if err := json.Unmarshal([]byte(raw), &cred); err != nil || cred.Refresh == "" || cred.ClientID == "" {
		return "", time.Time{}, s.needsSignIn(ctx, id)
	}
	if !force && cred.fresh(s.now()) {
		return cred.Access, cred.Expires, nil
	}
	tr, err := s.token(ctx, url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {cred.ClientID},
		"refresh_token": {cred.Refresh},
		"resource":      {resource},
	})
	if rejected(err) {
		return "", time.Time{}, s.needsSignIn(ctx, id)
	}
	if err != nil {
		return "", time.Time{}, fmt.Errorf("refresh the ChatGPT sign-in of %s: %w", a.Label, err)
	}
	next, err := s.credential(tr, cred.ClientID)
	if errors.Is(err, errNoDirectScope) {
		return "", time.Time{}, s.needsSignIn(ctx, id)
	}
	if err != nil {
		return "", time.Time{}, fmt.Errorf("refresh the ChatGPT sign-in of %s: %w", a.Label, err)
	}
	b, err := json.Marshal(next)
	if err != nil {
		return "", time.Time{}, err
	}
	if err := s.St.SetAccountToken(context.WithoutCancel(ctx), id, string(b)); err != nil {
		return "", time.Time{}, err
	}
	return next.Access, next.Expires, nil
}

func (s *Service) needsSignIn(ctx context.Context, id int64) error {
	if err := s.St.MarkAccountNeedsSignIn(context.WithoutCancel(ctx), id); err != nil {
		return err
	}
	return ErrNeedsSignIn
}

func (s *Service) lock(id int64) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.locks == nil {
		s.locks = map[int64]*sync.Mutex{}
	}
	l := s.locks[id]
	if l == nil {
		l = &sync.Mutex{}
		s.locks[id] = l
	}
	return l
}

func random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
