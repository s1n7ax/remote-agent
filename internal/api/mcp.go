package api

import (
	"context"
	"html"
	"net/http"
	"time"

	"github.com/s1n7ax/remote-agent/internal/addedmcp"
)

// --- MCP servers added in Settings (ADR 0017) ---

func (s *Server) listMCPServers(w http.ResponseWriter, r *http.Request) error {
	l, err := s.MCP.List(r.Context())
	if err != nil {
		return err
	}
	return ok(w, l)
}

func (s *Server) addMCPServer(w http.ResponseWriter, r *http.Request) error {
	var in addedmcp.Input
	if err := decode(r, &in); err != nil {
		return err
	}
	srv, err := s.MCP.Add(r.Context(), in)
	if err != nil {
		return err
	}
	return created(w, srv)
}

func (s *Server) updateMCPServer(w http.ResponseWriter, r *http.Request) error {
	var in addedmcp.Input
	if err := decode(r, &in); err != nil {
		return err
	}
	srv, err := s.MCP.Update(r.Context(), r.PathValue("name"), in)
	if err != nil {
		return err
	}
	return ok(w, srv)
}

func (s *Server) deleteMCPServer(w http.ResponseWriter, r *http.Request) error {
	if err := s.MCP.Remove(r.Context(), r.PathValue("name")); err != nil {
		return err
	}
	return ok(w, map[string]bool{"deleted": true})
}

// appOrigin is the address the user opened the app at: the browser's
// Origin header, else the request's own host.
func appOrigin(r *http.Request) string {
	if o := r.Header.Get("Origin"); o != "" && o != "null" {
		return o
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// signInMCPServer starts a sign-in server's browser sign-in and returns the
// provider's URL for the app to open, plus the redirect URL it registered.
func (s *Server) signInMCPServer(w http.ResponseWriter, r *http.Request) error {
	origin := appOrigin(r)
	u, err := s.MCP.StartSignIn(r.Context(), r.PathValue("name"), origin)
	if err != nil {
		return err
	}
	return ok(w, map[string]string{"url": u, "redirectUrl": addedmcp.RedirectURL(origin)})
}

// mcpOAuthCallback is where the provider sends the browser back after the
// sign-in. It needs no session (the provider's redirect carries no
// SameSite=Strict cookie); the OAuth state of a sign-in the app started is
// the credential.
func (s *Server) mcpOAuthCallback(w http.ResponseWriter, r *http.Request) error {
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	_, err := s.MCP.Callback(ctx, r.URL.Query())
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`<!doctype html><meta name="viewport" content="width=device-width"><title>Sign-in failed</title>` +
			`<p>` + html.EscapeString(err.Error()) + `</p><p><a href="/#/settings/runs">Back to Settings</a></p>`))
		return nil
	}
	http.Redirect(w, r, "/#/settings/runs", http.StatusSeeOther)
	return nil
}
