package addedmcp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"github.com/s1n7ax/remote-agent/internal/domain"
	"golang.org/x/oauth2"
)

// CallbackPath is where the OAuth provider sends the user back to, on the
// app's own address.
const CallbackPath = "/api/mcp/oauth/callback"

// signInTimeout is how long a started sign-in waits for the provider's
// redirect.
const signInTimeout = 15 * time.Minute

// flow is a sign-in waiting for the provider's redirect.
type flow struct {
	name   string
	result chan flowResult
	done   chan error
}

type flowResult struct {
	res *auth.AuthorizationResult
	err error
}

// RedirectURL is the callback URL for an app opened at origin
// ("https://host[:port]").
func RedirectURL(origin string) string {
	return strings.TrimRight(origin, "/") + CallbackPath
}

// StartSignIn begins the browser sign-in of a sign-in server, with the
// provider sending the user back to the app at origin, and returns the
// provider's sign-in URL. It discovers the provider from the server
// (protected resource metadata), registers the app as a client unless a
// client ID is set, and uses PKCE. The login is stored when the provider
// redirects to CallbackPath.
func (m *Manager) StartSignIn(ctx context.Context, name, origin string) (string, error) {
	a, err := m.St.AddedMCP(ctx, name)
	if err != nil {
		return "", err
	}
	if a.Server.Kind != domain.MCPSignIn {
		return "", invalid("%s does not use a browser sign-in", name)
	}
	if origin == "" {
		return "", invalid("the app's address is unknown; open the app in the browser and try again")
	}
	redirect := RedirectURL(origin)

	// An unauthenticated request shows where the server's sign-in lives.
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"remote-agent","version":"1"}}}`
	probe, err := http.NewRequestWithContext(ctx, http.MethodPost, a.Server.URL, bytes.NewBufferString(body))
	if err != nil {
		return "", invalid("bad URL: %v", err)
	}
	probe.Header.Set("Content-Type", "application/json")
	probe.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := m.client().Do(probe)
	if err != nil {
		return "", invalid("cannot reach %s: %v", a.Server.URL, err)
	}

	f := &flow{name: name, result: make(chan flowResult, 1), done: make(chan error, 1)}
	urls := make(chan string, 1)
	var saved *domain.MCPOAuth
	cfg := &auth.AuthorizationCodeHandlerConfig{
		RedirectURL:           redirect,
		RequestRefreshToken:   true,
		AcceptUnadvertisedIss: true,
		Client:                m.client(),
		AuthorizationCodeFetcher: func(ctx context.Context, args *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
			urls <- args.URL
			select {
			case r := <-f.result:
				return r.res, r.err
			case <-ctx.Done():
				return nil, errors.New("the sign-in was not finished in time")
			}
		},
		NewTokenSource: func(ctx context.Context, c *oauth2.Config, t *oauth2.Token) (oauth2.TokenSource, error) {
			saved = &domain.MCPOAuth{
				ClientID: c.ClientID, ClientSecret: c.ClientSecret, AuthURL: c.Endpoint.AuthURL, TokenURL: c.Endpoint.TokenURL,
				AuthStyle: int(c.Endpoint.AuthStyle), Scopes: c.Scopes,
				AccessToken: t.AccessToken, RefreshToken: t.RefreshToken, TokenType: t.TokenType, Expiry: t.Expiry,
			}
			return oauth2.StaticTokenSource(t), nil
		},
	}
	if a.Server.ClientID != "" {
		cfg.PreregisteredClient = &oauthex.ClientCredentials{ClientID: a.Server.ClientID}
		if a.Secrets.ClientSecret != "" {
			cfg.PreregisteredClient.ClientSecretAuth = &oauthex.ClientSecretAuth{ClientSecret: a.Secrets.ClientSecret}
		}
	} else {
		cfg.DynamicClientRegistrationConfig = &auth.DynamicClientRegistrationConfig{Metadata: &oauthex.ClientRegistrationMetadata{
			RedirectURIs: []string{redirect}, ClientName: "remote-agent", TokenEndpointAuthMethod: "none",
			GrantTypes: []string{"authorization_code", "refresh_token"}, ResponseTypes: []string{"code"},
		}}
	}
	h, err := auth.NewAuthorizationCodeHandler(cfg)
	if err != nil {
		resp.Body.Close()
		return "", invalid("%v", err)
	}

	flowCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), signInTimeout)
	failed := make(chan error, 1)
	go func() {
		defer cancel()
		err := h.Authorize(flowCtx, probe, resp)
		if err == nil && saved == nil {
			err = errors.New("the provider gave no token")
		}
		if err == nil {
			var stored bool
			stored, err = m.St.SetMCPSignIn(context.WithoutCancel(ctx), name, a.Server.Version, saved, "")
			if err == nil && !stored {
				err = errors.New("the server was changed during the sign-in; sign in again")
			}
		}
		failed <- err
		f.done <- err
	}()
	select {
	case u := <-urls:
		pu, err := url.Parse(u)
		if err != nil || pu.Query().Get("state") == "" {
			cancel()
			return "", fmt.Errorf("sign-in URL without state: %q", u)
		}
		m.mu.Lock()
		if m.flows == nil {
			m.flows = map[string]*flow{}
		}
		state := pu.Query().Get("state")
		m.flows[state] = f
		m.mu.Unlock()
		go func() {
			<-flowCtx.Done()
			m.mu.Lock()
			delete(m.flows, state)
			m.mu.Unlock()
		}()
		return u, nil
	case err := <-failed:
		if err == nil {
			return "", invalid("the server needs no sign-in; add it as a remote server instead")
		}
		return "", invalid("the sign-in could not start: %v", err)
	case <-ctx.Done():
		cancel()
		return "", ctx.Err()
	}
}

// Callback finishes the sign-in the provider redirected back to with q,
// and returns the server's name.
func (m *Manager) Callback(ctx context.Context, q url.Values) (string, error) {
	state := q.Get("state")
	m.mu.Lock()
	f := m.flows[state]
	delete(m.flows, state)
	m.mu.Unlock()
	if state == "" || f == nil {
		return "", invalid("this sign-in is no longer waiting; start it again from Settings")
	}
	r := flowResult{res: &auth.AuthorizationResult{Code: q.Get("code"), State: state, Iss: q.Get("iss")}}
	if e := q.Get("error"); e != "" {
		r = flowResult{err: fmt.Errorf("the provider refused: %s %s", e, q.Get("error_description"))}
	}
	f.result <- r
	select {
	case err := <-f.done:
		if err != nil {
			return f.name, invalid("sign-in to %s failed: %v", f.name, err)
		}
		return f.name, nil
	case <-ctx.Done():
		return f.name, ctx.Err()
	}
}

// errSignIn says a sign-in server's login cannot be used.
func errSignIn(reason string) error {
	return fmt.Errorf("%s; sign in again in Settings", reason)
}

func (m *Manager) tokenLock(name string) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tokMu == nil {
		m.tokMu = map[string]*sync.Mutex{}
	}
	l := m.tokMu[name]
	if l == nil {
		l = &sync.Mutex{}
		m.tokMu[name] = l
	}
	return l
}

// accessToken returns a usable access token for a sign-in server as the
// run's snapshot has it, refreshing it when it is about to run out. While
// the stored server is the version the run started with, the stored login
// is used and a refresh is saved for every run; once it was edited or
// removed, the run refreshes its own copy.
func (m *Manager) accessToken(ctx context.Context, snap *snapshot) (string, error) {
	name := snap.server.Name
	l := m.tokenLock(name)
	l.Lock()
	defer l.Unlock()
	o, shared := snap.oauth, false
	if cur, err := m.St.AddedMCP(ctx, name); err == nil && cur.Server.Version == snap.server.Version {
		if cur.Server.SignInError != "" {
			return "", errSignIn("the sign-in has expired")
		}
		o, shared = cur.OAuth, true
	}
	if o == nil || o.AccessToken == "" {
		return "", errSignIn("it is not signed in")
	}
	if o.Expiry.IsZero() || o.Expiry.After(m.now().Add(time.Minute)) {
		snap.oauth = o
		return o.AccessToken, nil
	}
	if o.RefreshToken == "" {
		if shared {
			_ = m.St.SetMCPSignInError(ctx, name, snap.server.Version, "the sign-in expired and the provider gave no refresh token")
		}
		return "", errSignIn("the sign-in has expired")
	}
	c := &oauth2.Config{ClientID: o.ClientID, ClientSecret: o.ClientSecret, Scopes: o.Scopes,
		Endpoint: oauth2.Endpoint{AuthURL: o.AuthURL, TokenURL: o.TokenURL, AuthStyle: oauth2.AuthStyle(o.AuthStyle)}}
	hctx := context.WithValue(ctx, oauth2.HTTPClient, m.client())
	t, err := c.TokenSource(hctx, &oauth2.Token{RefreshToken: o.RefreshToken, Expiry: time.Unix(1, 0)}).Token()
	if err != nil {
		if shared {
			_ = m.St.SetMCPSignInError(ctx, name, snap.server.Version, "the sign-in could not be refreshed: "+err.Error())
		}
		return "", errSignIn("the sign-in could not be refreshed")
	}
	n := *o
	n.AccessToken, n.TokenType, n.Expiry = t.AccessToken, t.TokenType, t.Expiry
	if t.RefreshToken != "" {
		n.RefreshToken = t.RefreshToken
	}
	snap.oauth = &n
	if shared {
		if _, err := m.St.SetMCPSignIn(ctx, name, snap.server.Version, &n, ""); err != nil {
			m.log().Warn("save refreshed mcp sign-in", "server", name, "err", err)
		}
	}
	return n.AccessToken, nil
}

// signInRefused marks a sign-in server whose provider refused the token,
// so Settings asks for a new sign-in.
func (m *Manager) signInRefused(snap *snapshot, status int) {
	_ = m.St.SetMCPSignInError(context.Background(), snap.server.Name, snap.server.Version,
		fmt.Sprintf("the server refused the sign-in (HTTP %d)", status))
}
