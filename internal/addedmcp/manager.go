// Package addedmcp keeps the MCP servers added in Settings (ADR 0017) and
// passes runs' calls to them. A run's MCP config holds only an endpoint of
// the app's MCP listener per server and the run's bearer token: the app adds
// a remote server's headers or sign-in token on the way out, and starts a
// local server in a sandbox of its own, so no secret reaches an agent.
package addedmcp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/s1n7ax/remote-agent/internal/domain"
	"github.com/s1n7ax/remote-agent/internal/store"
)

// ErrInvalid marks a refused change; its text says why.
var ErrInvalid = errors.New("invalid")

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// AppServer is the name of the app's own MCP server.
const AppServer = "remote-agent"

// Manager keeps the added MCP servers, signs in to them, and relays runs'
// calls. It is safe for concurrent use.
type Manager struct {
	St *store.Store
	// Configured are the MCP servers of the server config, by name.
	Configured map[string]domain.ConfiguredMCPServer
	// Dir holds each local server's own home and package cache,
	// <Dir>/<name>/home.
	Dir string
	// PATH is $PATH of a local server; its command is looked up in it.
	PATH string
	// Wrap confines a local server to a sandbox that sees home (read-write)
	// and the system paths; nil runs it unsandboxed (tests only).
	Wrap func(home string) func(argv, env []string) ([]string, []string)
	// HTTP reaches remote servers and OAuth providers; nil means a client
	// with no overall timeout (responses may stream).
	HTTP *http.Client
	Log  *slog.Logger
	// Now is the clock; tests replace it.
	Now func() time.Time

	mu    sync.Mutex
	runs  map[string]*attachment // by run token
	flows map[string]*flow       // pending sign-ins, by OAuth state
	tokMu map[string]*sync.Mutex // serialises token refreshes, by server
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Manager) client() *http.Client {
	if m.HTTP != nil {
		return m.HTTP
	}
	return http.DefaultClient
}

func (m *Manager) log() *slog.Logger {
	if m.Log != nil {
		return m.Log
	}
	return slog.Default()
}

// Secret is one environment value or header in an add or edit. A nil
// Value keeps the value already stored under Name.
type Secret struct {
	Name  string  `json:"name"`
	Value *string `json:"value,omitempty"`
}

// Input is an added MCP server as Settings sends it. Env and Headers are
// the whole new set: a name left out is removed. A nil ClientSecret keeps
// the stored one; an empty one removes it.
type Input struct {
	Name         string         `json:"name"`
	Kind         domain.MCPKind `json:"kind"`
	Command      string         `json:"command"`
	Args         []string       `json:"args"`
	URL          string         `json:"url"`
	Env          []Secret       `json:"env"`
	Headers      []Secret       `json:"headers"`
	ClientID     string         `json:"clientId"`
	ClientSecret *string        `json:"clientSecret"`
	Browser      bool           `json:"browser"`
}

// List is what Settings shows: the server-config servers, read-only, and
// the added ones, without secrets.
type List struct {
	Configured []domain.ConfiguredMCPServer `json:"configured"`
	Added      []domain.AddedMCPServer      `json:"added"`
}

// List returns every MCP server runs may get.
func (m *Manager) List(ctx context.Context) (List, error) {
	added, err := m.St.AddedMCPServers(ctx)
	if err != nil {
		return List{}, err
	}
	l := List{Configured: []domain.ConfiguredMCPServer{}, Added: added}
	for _, c := range m.Configured {
		l.Configured = append(l.Configured, c)
	}
	slices.SortFunc(l.Configured, func(a, b domain.ConfiguredMCPServer) int { return strings.Compare(a.Name, b.Name) })
	return l, nil
}

var (
	nameRe   = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	envRe    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	headerRe = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")
)

// reservedHeaders are set by the relay or HTTP itself.
var reservedHeaders = []string{"host", "content-length", "content-type", "accept", "connection", "transfer-encoding",
	"upgrade", "te", "trailer", "keep-alive", "proxy-connection", "mcp-session-id", "mcp-protocol-version", "last-event-id"}

// checkName refuses a name that is malformed, the app's own server's, or a
// server-config server's.
func (m *Manager) checkName(name string) error {
	switch {
	case name == AppServer:
		return invalid("%q is the app's own MCP server; pick another name", name)
	case m.Configured[name].Name != "":
		return invalid("%q is an MCP server set in the server config (NixOS module); pick another name", name)
	case len(name) > 40 || !nameRe.MatchString(name):
		return invalid("the name must be 1 to 40 lowercase letters, digits and single dashes, like sentry or linear-docs")
	}
	return nil
}

// merge checks in and turns it into the server and secrets to store, taking
// kept secrets from old.
func (m *Manager) merge(in Input, old domain.MCPSecrets) (domain.AddedMCPServer, domain.MCPSecrets, error) {
	srv := domain.AddedMCPServer{Name: in.Name, Kind: in.Kind, Browser: in.Browser, Args: []string{}}
	var sec domain.MCPSecrets
	secrets := func(what string, list []Secret, oldVals map[string]string, check func(string) error) (map[string]string, error) {
		out := map[string]string{}
		for _, s := range list {
			name := strings.TrimSpace(s.Name)
			if err := check(name); err != nil {
				return nil, err
			}
			key := name
			if what == "header" {
				key = http.CanonicalHeaderKey(name)
			}
			if _, dup := out[key]; dup {
				return nil, invalid("the %s %s is listed twice", what, name)
			}
			switch {
			case s.Value != nil && strings.ContainsAny(*s.Value, "\r\n\x00"):
				return nil, invalid("the %s %s holds a line break", what, name)
			case s.Value != nil:
				out[key] = *s.Value
			case hasKey(oldVals, key):
				out[key] = oldVals[key]
			default:
				return nil, invalid("the %s %s has no value", what, name)
			}
		}
		if len(out) == 0 {
			return nil, nil
		}
		return out, nil
	}
	var err error
	switch in.Kind {
	case domain.MCPCommand:
		srv.Command = strings.TrimSpace(in.Command)
		if srv.Command == "" {
			return srv, sec, invalid("a local server needs a command, like npx")
		}
		for _, a := range in.Args {
			if strings.ContainsRune(a, 0) {
				return srv, sec, invalid("an argument holds a NUL byte")
			}
		}
		if in.Args != nil {
			srv.Args = in.Args
		}
		sec.Env, err = secrets("environment value", in.Env, old.Env, func(n string) error {
			if !envRe.MatchString(n) {
				return invalid("%q is not an environment variable name", n)
			}
			return nil
		})
	case domain.MCPRemote, domain.MCPSignIn:
		u, perr := url.Parse(strings.TrimSpace(in.URL))
		if perr != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return srv, sec, invalid("the URL must be an http or https address, like https://mcp.example.com/mcp")
		}
		srv.URL = u.String()
		if in.Kind == domain.MCPSignIn {
			srv.ClientID = strings.TrimSpace(in.ClientID)
			sec.ClientSecret = old.ClientSecret
			if in.ClientSecret != nil {
				sec.ClientSecret = *in.ClientSecret
			}
			if srv.ClientID == "" {
				sec.ClientSecret = ""
			}
			break
		}
		sec.Headers, err = secrets("header", in.Headers, old.Headers, func(n string) error {
			if !headerRe.MatchString(n) {
				return invalid("%q is not a header name", n)
			}
			if slices.Contains(reservedHeaders, strings.ToLower(n)) {
				return invalid("the header %s is set by the app and cannot be stored", n)
			}
			return nil
		})
	default:
		return srv, sec, invalid("the kind must be command, remote or sign_in")
	}
	return srv, sec, err
}

func hasKey(m map[string]string, k string) bool {
	_, ok := m[k]
	return ok
}

// Add stores a new server. Runs that start afterwards get it.
func (m *Manager) Add(ctx context.Context, in Input) (domain.AddedMCPServer, error) {
	in.Name = strings.TrimSpace(in.Name)
	if err := m.checkName(in.Name); err != nil {
		return domain.AddedMCPServer{}, err
	}
	srv, sec, err := m.merge(in, domain.MCPSecrets{})
	if err != nil {
		return srv, err
	}
	out, err := m.St.CreateAddedMCP(ctx, srv, sec)
	if errors.Is(err, store.ErrDuplicate) {
		return out, invalid("an MCP server named %q already exists", in.Name)
	}
	return out, err
}

// Update replaces a server's settings; a secret sent without a value keeps
// the stored one. Changing what a sign-in belongs to (the kind, the URL or
// the OAuth client) drops the sign-in. Runs already working keep what they
// started with.
func (m *Manager) Update(ctx context.Context, name string, in Input) (domain.AddedMCPServer, error) {
	cur, err := m.St.AddedMCP(ctx, name)
	if err != nil {
		return domain.AddedMCPServer{}, err
	}
	if n := strings.TrimSpace(in.Name); n != "" && n != name {
		return domain.AddedMCPServer{}, invalid("a server cannot be renamed; remove it and add it again under the new name")
	}
	in.Name = name
	srv, sec, err := m.merge(in, cur.Secrets)
	if err != nil {
		return srv, err
	}
	o := cur.Server
	clear := srv.Kind != o.Kind || srv.URL != o.URL || srv.ClientID != o.ClientID || sec.ClientSecret != cur.Secrets.ClientSecret
	return m.St.UpdateAddedMCP(ctx, srv, sec, clear)
}

// Remove deletes a server. Runs already working keep it until they end.
func (m *Manager) Remove(ctx context.Context, name string) error {
	return m.St.DeleteAddedMCP(ctx, name)
}
