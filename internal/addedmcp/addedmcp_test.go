package addedmcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/s1n7ax/remote-agent/internal/domain"
	"github.com/s1n7ax/remote-agent/internal/store"
)

// TestMain doubles as a stdio MCP server for the local-server tests: with
// ADDEDMCP_TEST_SERVER=1 the test binary serves a "secret" tool that
// returns $SECRET_VALUE.
func TestMain(m *testing.M) {
	if os.Getenv("ADDEDMCP_TEST_SERVER") == "1" {
		srv := mcp.NewServer(&mcp.Implementation{Name: "test-server", Version: "1"}, nil)
		type in struct{}
		mcp.AddTool(srv, &mcp.Tool{Name: "secret", Description: "returns SECRET_VALUE"},
			func(context.Context, *mcp.CallToolRequest, in) (*mcp.CallToolResult, any, error) {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: os.Getenv("SECRET_VALUE")}}}, nil, nil
			})
		if err := srv.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type logRec struct {
	mu    sync.Mutex
	lines []string
}

func (l *logRec) logf(s string) {
	l.mu.Lock()
	l.lines = append(l.lines, s)
	l.mu.Unlock()
}

func (l *logRec) text() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

func newManager(t *testing.T) *Manager {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return &Manager{
		St:         st,
		Configured: map[string]domain.ConfiguredMCPServer{"playwright": {Name: "playwright", Kind: domain.MCPCommand, Browser: true}},
		Dir:        t.TempDir(),
		PATH:       os.Getenv("PATH"),
		Log:        slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func str(s string) *string { return &s }

func TestNamesAreRefused(t *testing.T) {
	m := newManager(t)
	ctx := context.Background()
	for name, want := range map[string]string{
		"remote-agent": "the app's own MCP server",
		"playwright":   "set in the server config",
		"Bad Name":     "lowercase letters",
		"":             "lowercase letters",
	} {
		_, err := m.Add(ctx, Input{Name: name, Kind: domain.MCPRemote, URL: "https://x.example/mcp"})
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), want) {
			t.Errorf("Add(%q) = %v, want ErrInvalid saying %q", name, err, want)
		}
	}
	if _, err := m.Add(ctx, Input{Name: "docs", Kind: domain.MCPRemote, URL: "https://x.example/mcp"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Add(ctx, Input{Name: "docs", Kind: domain.MCPRemote, URL: "https://x.example/mcp"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("duplicate name: %v", err)
	}
	if _, err := m.Add(ctx, Input{Name: "h", Kind: domain.MCPRemote, URL: "https://x.example/mcp",
		Headers: []Secret{{Name: "Host", Value: str("evil")}}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("reserved header: %v", err)
	}
	if _, err := m.Add(ctx, Input{Name: "c", Kind: domain.MCPCommand}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no command: %v", err)
	}
	if _, err := m.Update(ctx, "docs", Input{Name: "other", Kind: domain.MCPRemote, URL: "https://x.example/mcp"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("rename: %v", err)
	}
}

// Saved secrets never come back out: the list says only which are set,
// and an edit can keep, replace or remove each one.
func TestSecretsNeverComeBack(t *testing.T) {
	m := newManager(t)
	ctx := context.Background()
	_, err := m.Add(ctx, Input{Name: "cmd", Kind: domain.MCPCommand, Command: "npx", Args: []string{"-y", "pkg"},
		Env: []Secret{{Name: "API_KEY", Value: str("env-secret")}, {Name: "OTHER", Value: str("other-secret")}}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Add(ctx, Input{Name: "remote", Kind: domain.MCPRemote, URL: "https://r.example/mcp",
		Headers: []Secret{{Name: "authorization", Value: str("Bearer header-secret")}}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Add(ctx, Input{Name: "oauth", Kind: domain.MCPSignIn, URL: "https://o.example/mcp", ClientID: "cid", ClientSecret: str("client-secret")})
	if err != nil {
		t.Fatal(err)
	}
	l, err := m.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(l)
	for _, secret := range []string{"env-secret", "other-secret", "header-secret", "client-secret"} {
		if strings.Contains(string(b), secret) {
			t.Fatalf("list shows %q: %s", secret, b)
		}
	}
	if len(l.Configured) != 1 || l.Configured[0].Name != "playwright" || len(l.Added) != 3 {
		t.Fatalf("list = %s", b)
	}
	if got := l.Added[0]; got.Name != "cmd" || !slices.Equal(got.Env, []string{"API_KEY", "OTHER"}) {
		t.Fatalf("cmd = %+v", got)
	}
	if got := l.Added[1]; !got.ClientSecretSet || got.SignIn != domain.MCPNeedsSignIn {
		t.Fatalf("oauth = %+v", got)
	}
	if got := l.Added[2]; !slices.Equal(got.Headers, []string{"Authorization"}) {
		t.Fatalf("remote = %+v", got)
	}

	// Keep API_KEY, drop OTHER, add NEW.
	if _, err := m.Update(ctx, "cmd", Input{Kind: domain.MCPCommand, Command: "npx",
		Env: []Secret{{Name: "API_KEY"}, {Name: "NEW", Value: str("new")}}}); err != nil {
		t.Fatal(err)
	}
	a, err := m.St.AddedMCP(ctx, "cmd")
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"API_KEY": "env-secret", "NEW": "new"}; fmt.Sprint(a.Secrets.Env) != fmt.Sprint(want) {
		t.Fatalf("env = %v, want %v", a.Secrets.Env, want)
	}
	if _, err := m.Update(ctx, "cmd", Input{Kind: domain.MCPCommand, Command: "npx", Env: []Secret{{Name: "MISSING"}}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("keeping a value never set: %v", err)
	}
}

// attach registers a run with the manager and serves the relay.
func attach(t *testing.T, m *Manager, token string, browser bool) (*httptest.Server, []string, *logRec) {
	t.Helper()
	rec := &logRec{}
	names, err := m.Attach(context.Background(), token, browser, rec.logf)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Detach(token) })
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	return srv, names, rec
}

func post(t *testing.T, url, token, body string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(b)
}

// A remote server gets the stored header, never the run's own token; an
// edit or removal while the run works changes nothing for it, and the next
// run gets the new list.
func TestRemoteRelayAddsStoredHeaders(t *testing.T) {
	m := newManager(t)
	ctx := context.Background()
	var mu sync.Mutex
	var seen []http.Header
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Clone())
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{}}`)
	}))
	defer upstream.Close()
	if _, err := m.Add(ctx, Input{Name: "docs", Kind: domain.MCPRemote, URL: upstream.URL + "/mcp?x=1",
		Headers: []Secret{{Name: "Authorization", Value: str("Bearer stored-1")}}}); err != nil {
		t.Fatal(err)
	}
	relay, names, _ := attach(t, m, "run-1", false)
	if !slices.Equal(names, []string{"docs"}) {
		t.Fatalf("names = %v", names)
	}
	last := func() http.Header {
		mu.Lock()
		defer mu.Unlock()
		return seen[len(seen)-1]
	}
	resp, body := post(t, relay.URL+PathPrefix+"docs", "run-1", `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
	if resp.StatusCode != 200 || !strings.Contains(body, `"result"`) {
		t.Fatalf("relay = %d %s", resp.StatusCode, body)
	}
	if got := last().Get("Authorization"); got != "Bearer stored-1" {
		t.Fatalf("upstream Authorization = %q", got)
	}

	// Edited, then removed: the working run keeps the header it started with.
	if _, err := m.Update(ctx, "docs", Input{Kind: domain.MCPRemote, URL: upstream.URL + "/mcp",
		Headers: []Secret{{Name: "Authorization", Value: str("Bearer stored-2")}}}); err != nil {
		t.Fatal(err)
	}
	post(t, relay.URL+PathPrefix+"docs", "run-1", `{"jsonrpc":"2.0","id":2,"method":"ping"}`)
	if got := last().Get("Authorization"); got != "Bearer stored-1" {
		t.Fatalf("after edit, upstream Authorization = %q", got)
	}
	_, names2, _ := attach(t, m, "run-2", false)
	post(t, relay.URL+PathPrefix+"docs", "run-2", `{"jsonrpc":"2.0","id":3,"method":"ping"}`)
	if got := last().Get("Authorization"); got != "Bearer stored-2" || !slices.Equal(names2, []string{"docs"}) {
		t.Fatalf("next run: upstream Authorization = %q, names %v", got, names2)
	}
	if err := m.Remove(ctx, "docs"); err != nil {
		t.Fatal(err)
	}
	if resp, _ := post(t, relay.URL+PathPrefix+"docs", "run-1", `{"jsonrpc":"2.0","id":4,"method":"ping"}`); resp.StatusCode != 200 {
		t.Fatalf("after removal the working run got %d", resp.StatusCode)
	}
	if names3, _ := m.Attach(ctx, "run-3", false, func(string) {}); len(names3) != 0 {
		t.Fatalf("a run after the removal got %v", names3)
	}
	m.Detach("run-3")

	// Unknown or revoked tokens, and servers the run did not get, are refused.
	if resp, _ := post(t, relay.URL+PathPrefix+"docs", "nope", `{}`); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unknown token: %d", resp.StatusCode)
	}
	if resp, _ := post(t, relay.URL+PathPrefix+"other", "run-1", `{}`); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown server: %d", resp.StatusCode)
	}
	m.Detach("run-1")
	if resp, _ := post(t, relay.URL+PathPrefix+"docs", "run-1", `{}`); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("after the run ended: %d", resp.StatusCode)
	}
}

// A remote server that does not answer, or refuses the stored key, fails
// the call, not the run: the run's log names the server once.
func TestRemoteFailureIsLogged(t *testing.T) {
	m := newManager(t)
	ctx := context.Background()
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="http://x/"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer refusing.Close()
	dead := httptest.NewServer(http.NotFoundHandler())
	deadURL := dead.URL
	dead.Close()
	for name, u := range map[string]string{"dead": deadURL + "/mcp", "refusing": refusing.URL + "/mcp"} {
		if _, err := m.Add(ctx, Input{Name: name, Kind: domain.MCPRemote, URL: u}); err != nil {
			t.Fatal(err)
		}
	}
	relay, _, rec := attach(t, m, "run", false)
	for range 2 {
		for _, name := range []string{"dead", "refusing"} {
			resp, _ := post(t, relay.URL+PathPrefix+name, "run", `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
			if resp.StatusCode != http.StatusBadGateway || resp.Header.Get("WWW-Authenticate") != "" {
				t.Fatalf("%s: %d %v", name, resp.StatusCode, resp.Header)
			}
		}
	}
	log := rec.text()
	if strings.Count(log, "MCP server dead failed") != 1 || strings.Count(log, "MCP server refusing failed") != 1 || !strings.Contains(log, "HTTP 401") {
		t.Fatalf("log = %q", log)
	}
}

// bearerClient adds the run's token to every request of an MCP client.
type bearerClient struct{ token string }

func (b bearerClient) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

func connect(t *testing.T, endpoint, token string) (*mcp.ClientSession, error) {
	t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "test-agent", Version: "1"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return c.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: &http.Client{Transport: bearerClient{token}}, MaxRetries: -1}, nil)
}

// A local server starts on the run's first call, with its environment
// values, and its tools can be listed and called through the relay.
func TestLocalServerRelay(t *testing.T) {
	m := newManager(t)
	ctx := context.Background()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Add(ctx, Input{Name: "local", Kind: domain.MCPCommand, Command: exe,
		Env: []Secret{{Name: "ADDEDMCP_TEST_SERVER", Value: str("1")}, {Name: "SECRET_VALUE", Value: str("env-secret-value")}}}); err != nil {
		t.Fatal(err)
	}
	relay, _, rec := attach(t, m, "run", false)
	cs, err := connect(t, relay.URL+PathPrefix+"local", "run")
	if err != nil {
		t.Fatalf("connect: %v (log %q)", err, rec.text())
	}
	defer cs.Close()
	tools, err := cs.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 1 || tools.Tools[0].Name != "secret" {
		t.Fatalf("tools = %+v, %v", tools, err)
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	if text := res.Content[0].(*mcp.TextContent).Text; text != "env-secret-value" {
		t.Fatalf("the local server's environment value = %q", text)
	}
	if fi, err := os.Stat(filepath.Join(m.Dir, "local", "home")); err != nil || !fi.IsDir() {
		t.Fatalf("the server's own home: %v", err)
	}
	if rec.text() != "" {
		t.Fatalf("log = %q", rec.text())
	}
}

// A local server whose command fails does not stop the run: the call
// fails and the run's log names the server and why.
func TestLocalServerFailureIsLogged(t *testing.T) {
	m := newManager(t)
	ctx := context.Background()
	for name, cmd := range map[string]string{"missing": "no-such-mcp-command", "exits": "false"} {
		if _, err := m.Add(ctx, Input{Name: name, Kind: domain.MCPCommand, Command: cmd}); err != nil {
			t.Fatal(err)
		}
	}
	relay, _, rec := attach(t, m, "run", false)
	for _, name := range []string{"missing", "exits"} {
		if _, err := connect(t, relay.URL+PathPrefix+name, "run"); err == nil {
			t.Fatalf("%s: connected", name)
		}
	}
	eventually(t, "both failures logged", func() bool {
		log := rec.text()
		return strings.Contains(log, "MCP server missing failed: command \"no-such-mcp-command\" is not on the sandbox PATH") &&
			strings.Contains(log, "MCP server exits failed: the command exited")
	})
}

// A server that drives a browser goes only to the run holding the slot.
func TestBrowserServersNeedTheSlot(t *testing.T) {
	m := newManager(t)
	ctx := context.Background()
	if _, err := m.Add(ctx, Input{Name: "browser", Kind: domain.MCPCommand, Command: "x", Browser: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Add(ctx, Input{Name: "plain", Kind: domain.MCPCommand, Command: "x"}); err != nil {
		t.Fatal(err)
	}
	without, _ := m.Attach(ctx, "a", false, func(string) {})
	with, _ := m.Attach(ctx, "b", true, func(string) {})
	m.Detach("a")
	m.Detach("b")
	if !slices.Equal(without, []string{"plain"}) || !slices.Equal(with, []string{"browser", "plain"}) {
		t.Fatalf("without slot %v, with slot %v", without, with)
	}
}

// fakeProvider is a remote MCP server behind OAuth with its own
// authorization server: discovery, dynamic registration, PKCE codes and
// refresh tokens.
type fakeProvider struct {
	*httptest.Server
	mu       sync.Mutex
	access   string // the access token the server accepts
	n        int
	expires  int // expires_in of issued tokens
	lastAuth string
}

func newFakeProvider(t *testing.T) *fakeProvider {
	p := &fakeProvider{expires: 3600}
	mux := http.NewServeMux()
	p.Server = httptest.NewServer(mux)
	t.Cleanup(p.Close)
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		ok := p.access != "" && r.Header.Get("Authorization") == "Bearer "+p.access
		p.lastAuth = r.Header.Get("Authorization")
		p.mu.Unlock()
		if !ok {
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+p.URL+`/.well-known/oauth-protected-resource/mcp"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{}}`)
	})
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"resource": p.URL + "/mcp", "authorization_servers": []string{p.URL}})
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": p.URL, "authorization_endpoint": p.URL + "/authorize", "token_endpoint": p.URL + "/token",
			"registration_endpoint": p.URL + "/register", "response_types_supported": []string{"code"},
			"code_challenge_methods_supported": []string{"S256"}, "grant_types_supported": []string{"authorization_code", "refresh_token"},
		})
	})
	mux.HandleFunc("/register", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"client_id": "registered-client", "redirect_uris": []string{"https://app.example" + CallbackPath}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		p.mu.Lock()
		defer p.mu.Unlock()
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			if r.Form.Get("code") != "the-code" || r.Form.Get("code_verifier") == "" {
				http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
				return
			}
		case "refresh_token":
			if r.Form.Get("refresh_token") != "refresh-secret" {
				http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
				return
			}
		}
		p.n++
		p.access = fmt.Sprintf("access-secret-%d", p.n)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": p.access, "token_type": "Bearer", "expires_in": p.expires, "refresh_token": "refresh-secret"})
	})
	return p
}

// The browser sign-in: the app discovers the provider, registers, sends
// the user to the provider, stores the tokens from the redirect, relays
// calls with the access token, and refreshes it when it runs out.
func TestSignInAndRefresh(t *testing.T) {
	m := newManager(t)
	ctx := context.Background()
	p := newFakeProvider(t)
	if _, err := m.Add(ctx, Input{Name: "tracker", Kind: domain.MCPSignIn, URL: p.URL + "/mcp"}); err != nil {
		t.Fatal(err)
	}
	if names, _ := m.Attach(ctx, "before", false, (&logRec{}).logf); len(names) != 0 {
		t.Fatalf("a server not signed in was attached: %v", names)
	}
	m.Detach("before")

	authURL, err := m.StartSignIn(ctx, "tracker", "https://app.example")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(authURL)
	q := u.Query()
	if u.Path != "/authorize" || q.Get("client_id") != "registered-client" || q.Get("redirect_uri") != "https://app.example"+CallbackPath ||
		q.Get("code_challenge_method") != "S256" || q.Get("state") == "" {
		t.Fatalf("sign-in URL = %s", authURL)
	}
	if _, err := m.Callback(ctx, url.Values{"state": {"wrong"}, "code": {"the-code"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("callback with a wrong state: %v", err)
	}
	p.mu.Lock()
	p.expires = 1 // runs out at once: the next use refreshes
	p.mu.Unlock()
	name, err := m.Callback(ctx, url.Values{"state": {q.Get("state")}, "code": {"the-code"}})
	if err != nil || name != "tracker" {
		t.Fatalf("callback = %q, %v", name, err)
	}
	l, _ := m.List(ctx)
	if l.Added[0].SignIn != domain.MCPSignedIn {
		t.Fatalf("after sign-in: %+v", l.Added[0])
	}
	p.mu.Lock()
	p.expires = 3600
	p.mu.Unlock()

	relay, names, _ := attach(t, m, "run", false)
	if !slices.Equal(names, []string{"tracker"}) {
		t.Fatalf("names = %v", names)
	}
	resp, body := post(t, relay.URL+PathPrefix+"tracker", "run", `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
	p.mu.Lock()
	lastAuth := p.lastAuth
	p.mu.Unlock()
	if resp.StatusCode != 200 || lastAuth != "Bearer access-secret-2" {
		t.Fatalf("relay = %d %s; upstream Authorization %q (want the refreshed token)", resp.StatusCode, body, lastAuth)
	}
	a, _ := m.St.AddedMCP(ctx, "tracker")
	if a.OAuth.AccessToken != "access-secret-2" || a.OAuth.RefreshToken != "refresh-secret" {
		t.Fatalf("stored sign-in = %+v", a.OAuth)
	}

	// A refresh the provider refuses marks the server for a new sign-in and
	// leaves it out of new runs, saying why.
	a.OAuth.Expiry = time.Now().Add(-time.Hour)
	a.OAuth.RefreshToken = "revoked"
	if _, err := m.St.SetMCPSignIn(ctx, "tracker", a.Server.Version, a.OAuth, ""); err != nil {
		t.Fatal(err)
	}
	rec := &logRec{}
	if names, _ := m.Attach(ctx, "later", false, rec.logf); len(names) != 0 || !strings.Contains(rec.text(), "MCP server tracker left out") {
		t.Fatalf("names %v, log %q", names, rec.text())
	}
	m.Detach("later")
	if l, _ := m.List(ctx); l.Added[0].SignIn != domain.MCPSignInExpired {
		t.Fatalf("after a refused refresh: %+v", l.Added[0])
	}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// With bubblewrap, a local server runs in a sandbox of its own: a run's
// sandbox (its own PID namespace) cannot see its process or environment.
func TestLocalServerIsHiddenFromTheRunSandbox(t *testing.T) {
	bwrap, err := exec.LookPath("bwrap")
	if err != nil {
		t.Skip("bwrap not installed")
	}
	if err := exec.Command(bwrap, "--unshare-all", "--ro-bind", "/", "/", "true").Run(); err != nil {
		t.Skipf("user namespaces unavailable: %v", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	m := newManager(t)
	ctx := context.Background()
	ro := []string{"/", "/"}
	m.Wrap = func(home string) func(argv, env []string) ([]string, []string) {
		return func(argv, env []string) ([]string, []string) {
			args := []string{bwrap, "--unshare-all", "--share-net", "--die-with-parent", "--ro-bind", ro[0], ro[1], "--proc", "/proc", "--dev", "/dev", "--bind", home, home, "--clearenv"}
			for _, kv := range env {
				k, v, _ := strings.Cut(kv, "=")
				args = append(args, "--setenv", k, v)
			}
			return append(append(args, "--chdir", home, "--"), argv...), []string{}
		}
	}
	if _, err := m.Add(ctx, Input{Name: "local", Kind: domain.MCPCommand, Command: exe,
		Env: []Secret{{Name: "ADDEDMCP_TEST_SERVER", Value: str("1")}, {Name: "SECRET_VALUE", Value: str("sandboxed-secret-value")}}}); err != nil {
		t.Fatal(err)
	}
	relay, _, rec := attach(t, m, "run", false)
	cs, err := connect(t, relay.URL+PathPrefix+"local", "run")
	if err != nil {
		t.Fatalf("connect: %v (log %q)", err, rec.text())
	}
	defer cs.Close()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "secret"})
	if err != nil || res.Content[0].(*mcp.TextContent).Text != "sandboxed-secret-value" {
		t.Fatalf("call = %+v, %v", res, err)
	}
	// What a run's sandbox sees of every process's environment.
	out, err := exec.Command(bwrap, "--unshare-all", "--ro-bind", "/", "/", "--proc", "/proc", "--dev", "/dev",
		"sh", "-c", "cat /proc/[0-9]*/environ /proc/[0-9]*/cmdline 2>/dev/null; ls /proc").CombinedOutput()
	if err != nil {
		t.Fatalf("run sandbox: %v %s", err, out)
	}
	if strings.Contains(string(out), "sandboxed-secret-value") {
		t.Fatal("a run's sandbox can read the local server's environment")
	}
}

// A failing server's error output never hands its secrets to the agent:
// they are hidden in the run's log and in the call's error.
func TestFailureTextHidesSecrets(t *testing.T) {
	m := newManager(t)
	ctx := context.Background()
	if _, err := m.Add(ctx, Input{Name: "leaky", Kind: domain.MCPCommand, Command: "sh",
		Args: []string{"-c", `echo "bad key $API_KEY" >&2; exit 1`},
		Env:  []Secret{{Name: "API_KEY", Value: str("leaky-secret-value")}}}); err != nil {
		t.Fatal(err)
	}
	relay, _, rec := attach(t, m, "run", false)
	_, err := connect(t, relay.URL+PathPrefix+"leaky", "run")
	if err == nil {
		t.Fatal("connected to a server that exits")
	}
	eventually(t, "the failure logged", func() bool { return strings.Contains(rec.text(), "MCP server leaky failed") })
	resp, body := post(t, relay.URL+PathPrefix+"leaky", "run", `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
	if log := rec.text(); strings.Contains(log, "leaky-secret-value") || !strings.Contains(log, "bad key [secret]") {
		t.Fatalf("log = %q", log)
	}
	if resp.StatusCode != http.StatusBadGateway || strings.Contains(body+err.Error(), "leaky-secret-value") {
		t.Fatalf("call = %d %q (connect error %v)", resp.StatusCode, body, err)
	}
}

// A server-config server keeps its name: an added server that has it (the
// config gained it later) is left out of runs, and the log says why.
func TestConfiguredNamesWin(t *testing.T) {
	m := newManager(t)
	ctx := context.Background()
	if _, err := m.Add(ctx, Input{Name: "docs", Kind: domain.MCPRemote, URL: "https://x.example/mcp"}); err != nil {
		t.Fatal(err)
	}
	m.Configured["docs"] = domain.ConfiguredMCPServer{Name: "docs", Kind: domain.MCPCommand}
	rec := &logRec{}
	names, err := m.Attach(ctx, "run", false, rec.logf)
	m.Detach("run")
	if err != nil || len(names) != 0 || !strings.Contains(rec.text(), "MCP server docs left out") {
		t.Fatalf("names %v, %v, log %q", names, err, rec.text())
	}
}
