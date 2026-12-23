package addedmcp

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/s1n7ax/sprintmind/internal/domain"
)

// PathPrefix is where the MCP listener serves the added servers: one
// endpoint per server, PathPrefix + name.
const PathPrefix = "/mcp/added/"

// refreshTimeout bounds a sign-in refresh while a run starts.
const refreshTimeout = 20 * time.Second

// attachment is the added servers one run got, fixed when it started.
type attachment struct {
	m    *Manager
	logf func(string)
	ctx  context.Context
	stop context.CancelFunc

	servers map[string]*snapshot

	mu     sync.Mutex
	failed map[string]bool
	local  map[string]*localProc
}

// snapshot is one server as it was when the run started.
type snapshot struct {
	server  domain.AddedMCPServer
	secrets domain.MCPSecrets
	// oauth is the run's own copy of the sign-in, used once the server was
	// edited or removed after the run started; guarded by the server's
	// token lock.
	oauth *domain.MCPOAuth
}

// Attach fixes the added servers the run with token gets, as they are now,
// and returns their names. A server that drives a browser is left out
// unless browser is set; a sign-in server whose login cannot be used is
// left out, and logf says why. Later edits change nothing for this run.
func (m *Manager) Attach(ctx context.Context, token string, browser bool, logf func(string)) ([]string, error) {
	all, err := m.St.AddedMCPs(ctx)
	if err != nil {
		return nil, err
	}
	actx, stop := context.WithCancel(context.WithoutCancel(ctx))
	a := &attachment{m: m, logf: logf, ctx: actx, stop: stop, servers: map[string]*snapshot{},
		failed: map[string]bool{}, local: map[string]*localProc{}}
	names := []string{}
	for _, s := range all {
		name := s.Server.Name
		if s.Server.Browser && !browser {
			continue
		}
		if name == domain.AppMCPServer || m.Configured[name].Name != "" {
			// The server config gained this name after it was added.
			logf(fmt.Sprintf("MCP server %s left out: a server of the server config has its name; remove it and add it again under another name", name))
			continue
		}
		snap := &snapshot{server: s.Server, secrets: s.Secrets, oauth: s.OAuth}
		if s.Server.Kind == domain.MCPSignIn {
			tctx, cancel := context.WithTimeout(ctx, refreshTimeout)
			_, err := m.accessToken(tctx, snap)
			cancel()
			if err != nil {
				logf(fmt.Sprintf("MCP server %s left out: %v", name, err))
				continue
			}
		}
		a.servers[s.Server.Name] = snap
		names = append(names, s.Server.Name)
	}
	m.mu.Lock()
	if m.runs == nil {
		m.runs = map[string]*attachment{}
	}
	if old := m.runs[token]; old != nil {
		old.close()
	}
	m.runs[token] = a
	m.mu.Unlock()
	return names, nil
}

// Detach ends the run's access to its added servers and stops its local
// servers.
func (m *Manager) Detach(token string) {
	m.mu.Lock()
	a := m.runs[token]
	delete(m.runs, token)
	m.mu.Unlock()
	if a != nil {
		a.close()
	}
}

func (a *attachment) close() {
	a.stop()
	a.mu.Lock()
	procs := a.local
	a.local = map[string]*localProc{}
	a.mu.Unlock()
	for _, p := range procs {
		p.close()
	}
}

// fail writes, once per server, why it failed to the run's log, with its
// secrets hidden.
func (a *attachment) fail(name, reason string) {
	reason = a.redact(name, reason)
	a.mu.Lock()
	first := !a.failed[name]
	a.failed[name] = true
	a.mu.Unlock()
	if first {
		a.logf(fmt.Sprintf("MCP server %s failed: %s", name, reason))
	}
}

// redact hides every secret value of server name in s, and its URL's query
// string (keys are often passed there): a server's error output or a
// transport error must not hand them to the agent.
func (a *attachment) redact(name, s string) string {
	snap := a.servers[name]
	if snap == nil {
		return s
	}
	var olds []string
	for _, v := range snap.secrets.Env {
		olds = append(olds, v)
	}
	for _, v := range snap.secrets.Headers {
		olds = append(olds, v)
		// "Bearer <key>": the key alone may show up too.
		if _, k, ok := strings.Cut(v, " "); ok {
			olds = append(olds, k)
		}
	}
	olds = append(olds, snap.secrets.ClientSecret)
	if o := snap.oauth; o != nil {
		olds = append(olds, o.AccessToken, o.RefreshToken, o.ClientSecret)
	}
	if u, err := url.Parse(snap.server.URL); err == nil && u.RawQuery != "" {
		olds = append(olds, u.RawQuery)
	}
	// Longest first, so a key inside a longer value goes with it.
	slices.SortFunc(olds, func(x, y string) int { return len(y) - len(x) })
	for _, v := range olds {
		if len(v) >= 4 {
			s = strings.ReplaceAll(s, v, "[secret]")
		}
	}
	return s
}

// failed502 answers the agent's call with why server name failed, its
// secrets hidden.
func (a *attachment) failed502(w http.ResponseWriter, name, reason string) {
	http.Error(w, "MCP server "+name+" failed: "+a.redact(name, reason), http.StatusBadGateway)
}

// ServeHTTP relays one MCP request of a run to an added server. The run is
// known by its bearer token; a server it did not get at its start is 404.
func (m *Manager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name, ok := strings.CutPrefix(r.URL.Path, PathPrefix)
	if !ok || name == "" {
		http.NotFound(w, r)
		return
	}
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	m.mu.Lock()
	a := m.runs[token]
	m.mu.Unlock()
	if token == "" || a == nil {
		http.Error(w, "unknown run token", http.StatusUnauthorized)
		return
	}
	snap := a.servers[name]
	if snap == nil {
		http.Error(w, fmt.Sprintf("this run has no MCP server %q", name), http.StatusNotFound)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<20)
	switch snap.server.Kind {
	case domain.MCPCommand:
		a.serveLocal(w, r, snap)
	default:
		a.serveRemote(w, r, snap)
	}
}

// relayedHeaders are the request headers passed on to a remote server; the
// run's own Authorization (its app token) never is.
var relayedHeaders = []string{"Accept", "Content-Type", "Mcp-Session-Id", "Mcp-Protocol-Version", "Last-Event-Id", "User-Agent"}

// serveRemote passes the request to the remote server with the stored
// headers, or the sign-in's access token, added on the way out. Streamed
// responses are flushed as they arrive.
func (a *attachment) serveRemote(w http.ResponseWriter, r *http.Request, snap *snapshot) {
	name := snap.server.Name
	target, err := url.Parse(snap.server.URL)
	if err != nil {
		a.fail(name, "bad URL: "+err.Error())
		a.failed502(w, name, "bad URL")
		return
	}
	var bearer string
	if snap.server.Kind == domain.MCPSignIn {
		bearer, err = a.m.accessToken(r.Context(), snap)
		if err != nil {
			a.fail(name, err.Error())
			a.failed502(w, name, err.Error())
			return
		}
	}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			u := *target
			pr.Out.URL = &u
			pr.Out.Host = ""
			in := pr.Out.Header
			pr.Out.Header = http.Header{}
			for _, k := range relayedHeaders {
				if v := in.Values(k); len(v) > 0 {
					pr.Out.Header[http.CanonicalHeaderKey(k)] = v
				}
			}
			for k, v := range snap.secrets.Headers {
				pr.Out.Header.Set(k, v)
			}
			if bearer != "" {
				pr.Out.Header.Set("Authorization", "Bearer "+bearer)
			}
		},
		FlushInterval: -1,
		Transport:     a.m.client().Transport,
		ModifyResponse: func(resp *http.Response) error {
			resp.Header.Del("Set-Cookie")
			switch {
			case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
				if snap.server.Kind == domain.MCPSignIn {
					a.m.signInRefused(snap, resp.StatusCode)
				}
				return fmt.Errorf("the server refused the stored credentials (HTTP %d)", resp.StatusCode)
			case resp.StatusCode >= 500:
				a.fail(name, fmt.Sprintf("the server answered HTTP %d", resp.StatusCode))
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, context.Canceled) && r.Context().Err() != nil {
				return // the agent hung up
			}
			a.fail(name, err.Error())
			a.failed502(w, name, err.Error())
		},
	}
	rp.ServeHTTP(w, r)
}

// localProc is one local server process of one run, relayed as a
// streamable HTTP endpoint.
type localProc struct {
	once      sync.Once
	err       error
	transport *mcp.StreamableServerTransport
	stderr    *tail

	mu     sync.Mutex
	closed bool // the run ended
	server mcp.Connection
	cmd    mcp.Connection
}

func (p *localProc) close() {
	p.mu.Lock()
	p.closed = true
	server, cmd := p.server, p.cmd
	p.mu.Unlock()
	if server != nil {
		_ = server.Close()
	}
	if cmd != nil {
		_ = cmd.Close()
	}
}

// serveLocal starts the run's copy of the local server on its first
// request and relays the request to it.
func (a *attachment) serveLocal(w http.ResponseWriter, r *http.Request, snap *snapshot) {
	name := snap.server.Name
	if r.Method == http.MethodDelete {
		w.WriteHeader(http.StatusNoContent) // the session ends with the run
		return
	}
	a.mu.Lock()
	if a.ctx.Err() != nil {
		a.mu.Unlock()
		http.Error(w, "the run has ended", http.StatusGone)
		return
	}
	p := a.local[name]
	if p == nil {
		p = &localProc{}
		a.local[name] = p
	}
	a.mu.Unlock()
	p.once.Do(func() { p.err = a.start(p, snap) })
	if p.err != nil {
		a.fail(name, p.err.Error())
		a.failed502(w, name, p.err.Error())
		return
	}
	a.mu.Lock()
	failed := a.failed[name]
	a.mu.Unlock()
	if failed {
		a.failed502(w, name, "it has stopped")
		return
	}
	p.transport.ServeHTTP(w, r)
}

// start runs the local server in its own sandbox, with its own home under
// m.Dir (which keeps its package cache across runs), the sandbox PATH and
// its environment values, and pumps its messages to and from p.transport.
func (a *attachment) start(p *localProc, snap *snapshot) error {
	m, name := a.m, snap.server.Name
	home := filepath.Join(m.Dir, name, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		return fmt.Errorf("create its home: %w", err)
	}
	bin, err := lookPath(snap.server.Command, m.PATH)
	if err != nil {
		return err
	}
	argv := append([]string{bin}, snap.server.Args...)
	env := []string{"PATH=" + m.PATH, "HOME=" + home, "TMPDIR=/tmp", "LANG=C.UTF-8"}
	for _, k := range slices.Sorted(maps.Keys(snap.secrets.Env)) {
		env = append(env, k+"="+snap.secrets.Env[k])
	}
	if m.Wrap != nil {
		argv, env = m.Wrap(home)(argv, env)
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env, cmd.Dir = env, home
	p.stderr = &tail{max: 2048}
	cmd.Stderr = p.stderr
	cconn, err := (&mcp.CommandTransport{Command: cmd}).Connect(a.ctx)
	if err != nil {
		return fmt.Errorf("start %s: %w", snap.server.Command, err)
	}
	p.transport = &mcp.StreamableServerTransport{SessionID: rand.Text()}
	sconn, err := p.transport.Connect(a.ctx)
	if err != nil {
		_ = cconn.Close()
		return err
	}
	p.mu.Lock()
	if p.closed {
		// The run ended while the server was starting.
		p.mu.Unlock()
		_ = sconn.Close()
		_ = cconn.Close()
		return errors.New("the run has ended")
	}
	p.server, p.cmd = sconn, cconn
	p.mu.Unlock()
	go func() {
		for {
			msg, err := sconn.Read(a.ctx)
			if err != nil {
				return
			}
			if err := cconn.Write(a.ctx, msg); err != nil {
				return
			}
		}
	}()
	go func() {
		for {
			msg, err := cconn.Read(a.ctx)
			if err != nil {
				// Closing waits for the process, so its stderr is all read.
				_ = cconn.Close()
				if a.ctx.Err() == nil {
					reason := "the command exited"
					if s := strings.TrimSpace(p.stderr.String()); s != "" {
						reason += ": " + s
					}
					a.fail(name, reason)
				}
				_ = sconn.Close()
				return
			}
			_ = sconn.Write(a.ctx, msg)
		}
	}()
	return nil
}

// lookPath finds command in the PATH a local server gets (not the app's),
// so the sandbox runs the same program.
func lookPath(command, path string) (string, error) {
	if strings.Contains(command, "/") {
		return command, nil
	}
	for _, dir := range filepath.SplitList(path) {
		if dir == "" {
			continue
		}
		p := filepath.Join(dir, command)
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			return p, nil
		}
	}
	return "", fmt.Errorf("command %q is not on the sandbox PATH", command)
}

// tail keeps the last max bytes written to it.
type tail struct {
	mu  sync.Mutex
	max int
	b   []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > t.max {
		t.b = t.b[len(t.b)-t.max:]
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
}
