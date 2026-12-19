package store

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/s1n7ax/remote-agent/internal/domain"
)

// mcpConfig is the part of an added MCP server Settings shows.
type mcpConfig struct {
	Command  string   `json:"command,omitempty"`
	Args     []string `json:"args,omitempty"`
	URL      string   `json:"url,omitempty"`
	ClientID string   `json:"clientId,omitempty"`
	Browser  bool     `json:"browser,omitempty"`
}

// AddedMCP is an added MCP server with its secrets, for the app only.
type AddedMCP struct {
	Server  domain.AddedMCPServer
	Secrets domain.MCPSecrets
	// OAuth is nil until a sign-in server is signed in.
	OAuth *domain.MCPOAuth
}

const mcpCols = `name, kind, config, secrets, oauth, sign_in_error, version, created_at, updated_at`

func scanAddedMCP(r interface{ Scan(...any) error }) (AddedMCP, error) {
	var a AddedMCP
	var cfgJSON, secJSON, oauthJSON string
	s := &a.Server
	if err := r.Scan(&s.Name, &s.Kind, &cfgJSON, &secJSON, &oauthJSON, &s.SignInError, &s.Version, &s.CreatedAt, &s.UpdatedAt); err != nil {
		return a, err
	}
	var c mcpConfig
	if err := json.Unmarshal([]byte(cfgJSON), &c); err != nil {
		return a, fmt.Errorf("mcp server %s config: %w", s.Name, err)
	}
	if err := json.Unmarshal([]byte(secJSON), &a.Secrets); err != nil {
		return a, fmt.Errorf("mcp server %s secrets: %w", s.Name, err)
	}
	if oauthJSON != "" {
		a.OAuth = &domain.MCPOAuth{}
		if err := json.Unmarshal([]byte(oauthJSON), a.OAuth); err != nil {
			return a, fmt.Errorf("mcp server %s sign-in: %w", s.Name, err)
		}
	}
	s.Command, s.Args, s.URL, s.ClientID, s.Browser = c.Command, c.Args, c.URL, c.ClientID, c.Browser
	if s.Args == nil {
		s.Args = []string{}
	}
	s.Env = slices.Sorted(maps.Keys(a.Secrets.Env))
	s.Headers = slices.Sorted(maps.Keys(a.Secrets.Headers))
	s.ClientSecretSet = a.Secrets.ClientSecret != ""
	if s.Kind == domain.MCPSignIn {
		s.SignIn = signInStatus(a.OAuth, s.SignInError, now())
	}
	return a, nil
}

// signInStatus is where a sign-in server's login stands at t: expired
// when the last refresh failed, or the access token ran out with no
// refresh token to renew it.
func signInStatus(o *domain.MCPOAuth, signInError string, t time.Time) domain.MCPSignInStatus {
	switch {
	case o == nil || o.AccessToken == "":
		if signInError != "" {
			return domain.MCPSignInExpired
		}
		return domain.MCPNeedsSignIn
	case signInError != "":
		return domain.MCPSignInExpired
	case !o.Expiry.IsZero() && t.After(o.Expiry) && o.RefreshToken == "":
		return domain.MCPSignInExpired
	}
	return domain.MCPSignedIn
}

func mcpJSON(s domain.AddedMCPServer, sec domain.MCPSecrets) (cfg, secrets string, err error) {
	c, err := json.Marshal(mcpConfig{Command: s.Command, Args: s.Args, URL: s.URL, ClientID: s.ClientID, Browser: s.Browser})
	if err != nil {
		return "", "", err
	}
	x, err := json.Marshal(sec)
	if err != nil {
		return "", "", err
	}
	return string(c), string(x), nil
}

// AddedMCPServers lists the added MCP servers by name, without secrets.
func (s *Store) AddedMCPServers(ctx context.Context) ([]domain.AddedMCPServer, error) {
	all, err := s.AddedMCPs(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]domain.AddedMCPServer, len(all))
	for i, a := range all {
		out[i] = a.Server
	}
	return out, nil
}

// AddedMCPs lists the added MCP servers by name, with their secrets.
func (s *Store) AddedMCPs(ctx context.Context) ([]AddedMCP, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+mcpCols+` FROM mcp_servers ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list mcp servers: %w", err)
	}
	defer rows.Close()
	out := []AddedMCP{}
	for rows.Next() {
		a, err := scanAddedMCP(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AddedMCP returns one added MCP server with its secrets.
func (s *Store) AddedMCP(ctx context.Context, name string) (AddedMCP, error) {
	a, err := scanAddedMCP(s.db.QueryRowContext(ctx, `SELECT `+mcpCols+` FROM mcp_servers WHERE name = ?`, name))
	if err != nil {
		return a, notFound(err, "mcp server")
	}
	return a, nil
}

// CreateAddedMCP stores a new added MCP server; ErrDuplicate when the name
// is taken.
func (s *Store) CreateAddedMCP(ctx context.Context, srv domain.AddedMCPServer, sec domain.MCPSecrets) (domain.AddedMCPServer, error) {
	cfg, secrets, err := mcpJSON(srv, sec)
	if err != nil {
		return srv, err
	}
	t := now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO mcp_servers(name, kind, config, secrets, version, created_at, updated_at)
		VALUES(?,?,?,?,1,?,?) ON CONFLICT(name) DO NOTHING`, srv.Name, srv.Kind, cfg, secrets, t, t)
	if err != nil {
		return srv, fmt.Errorf("create mcp server: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return srv, fmt.Errorf("mcp server %q: %w", srv.Name, ErrDuplicate)
	}
	a, err := s.AddedMCP(ctx, srv.Name)
	return a.Server, err
}

// UpdateAddedMCP replaces an added MCP server's settings and secrets and
// raises its version; clearSignIn drops its OAuth login too.
func (s *Store) UpdateAddedMCP(ctx context.Context, srv domain.AddedMCPServer, sec domain.MCPSecrets, clearSignIn bool) (domain.AddedMCPServer, error) {
	cfg, secrets, err := mcpJSON(srv, sec)
	if err != nil {
		return srv, err
	}
	q := `UPDATE mcp_servers SET kind=?, config=?, secrets=?, version=version+1, updated_at=? WHERE name=?`
	if clearSignIn {
		q = `UPDATE mcp_servers SET kind=?, config=?, secrets=?, oauth='', sign_in_error='', version=version+1, updated_at=? WHERE name=?`
	}
	res, err := s.db.ExecContext(ctx, q, srv.Kind, cfg, secrets, now(), srv.Name)
	if err != nil {
		return srv, fmt.Errorf("update mcp server: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return srv, fmt.Errorf("mcp server %q: %w", srv.Name, ErrNotFound)
	}
	a, err := s.AddedMCP(ctx, srv.Name)
	return a.Server, err
}

// SetMCPSignIn stores a sign-in server's OAuth state and the reason its
// last sign-in or refresh failed (empty when it worked), only while the
// server is still at version: an edit in between wins. It reports whether
// it stored them.
func (s *Store) SetMCPSignIn(ctx context.Context, name string, version int64, o *domain.MCPOAuth, signInError string) (bool, error) {
	oauth := ""
	if o != nil {
		b, err := json.Marshal(o)
		if err != nil {
			return false, err
		}
		oauth = string(b)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE mcp_servers SET oauth=?, sign_in_error=? WHERE name=? AND version=?`, oauth, signInError, name, version)
	if err != nil {
		return false, fmt.Errorf("save mcp sign-in: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// SetMCPSignInError records why a sign-in server's login no longer works,
// keeping its tokens, while the server is still at version.
func (s *Store) SetMCPSignInError(ctx context.Context, name string, version int64, signInError string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE mcp_servers SET sign_in_error=? WHERE name=? AND version=?`, signInError, name, version)
	if err != nil {
		return fmt.Errorf("save mcp sign-in error: %w", err)
	}
	return nil
}

// DeleteAddedMCP removes an added MCP server.
func (s *Store) DeleteAddedMCP(ctx context.Context, name string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM mcp_servers WHERE name = ?`, name)
	if err != nil {
		return fmt.Errorf("delete mcp server: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("mcp server %q: %w", name, ErrNotFound)
	}
	return nil
}
