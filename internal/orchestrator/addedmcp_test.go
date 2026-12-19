package orchestrator

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/s1n7ax/remote-agent/internal/addedmcp"
	"github.com/s1n7ax/remote-agent/internal/agent"
	"github.com/s1n7ax/remote-agent/internal/domain"
)

// withAddedMCP gives the harness the real added-server manager over its
// store, with a command, a remote and a signed-in server, each holding
// secrets.
func withAddedMCP(m **addedmcp.Manager) harnessOpt {
	return func(h *harness, o *Options) {
		*m = &addedmcp.Manager{St: h.st, Dir: filepath.Join(h.cfg.DataDir, "mcp"), PATH: h.cfg.SandboxPATH}
		o.AddedMCP = *m
	}
}

var addedSecrets = []string{"env-secret-value", "header-secret-value", "client-secret-value", "access-secret-value", "refresh-secret-value"}

func addServers(t *testing.T, h *harness, m *addedmcp.Manager) {
	t.Helper()
	s := func(v string) *string { return &v }
	for _, in := range []addedmcp.Input{
		{Name: "local-docs", Kind: domain.MCPCommand, Command: "npx", Args: []string{"-y", "docs-mcp"},
			Env: []addedmcp.Secret{{Name: "DOCS_KEY", Value: s("env-secret-value")}}},
		{Name: "sentry", Kind: domain.MCPRemote, URL: "https://sentry.example/mcp",
			Headers: []addedmcp.Secret{{Name: "Authorization", Value: s("Bearer header-secret-value")}}},
		{Name: "tracker", Kind: domain.MCPSignIn, URL: "https://tracker.example/mcp", ClientID: "cid", ClientSecret: s("client-secret-value")},
		{Name: "browser-tool", Kind: domain.MCPCommand, Command: "npx", Browser: true},
	} {
		if _, err := m.Add(h.ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	a, err := h.st.AddedMCP(h.ctx, "tracker")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.SetMCPSignIn(h.ctx, "tracker", a.Server.Version, &domain.MCPOAuth{ClientID: "cid", ClientSecret: "client-secret-value",
		TokenURL: "https://tracker.example/token", AccessToken: "access-secret-value", RefreshToken: "refresh-secret-value",
		Expiry: time.Now().Add(time.Hour)}, ""); err != nil {
		t.Fatal(err)
	}
}

// wantNoSecret fails when any added server's secret shows in s.
func wantNoSecret(t *testing.T, where, s string) {
	t.Helper()
	for _, secret := range addedSecrets {
		if strings.Contains(s, secret) {
			t.Fatalf("%s holds the MCP secret %q", where, secret)
		}
	}
}

// A run gets every added server of the three kinds as an endpoint of the
// app's MCP listener with its own token, and no secret of theirs appears in
// its MCP config, its environment or any file it can read. A browser
// server goes only to a run holding the browser slot.
func TestAddedServersReachRunsWithoutSecrets(t *testing.T) {
	var m *addedmcp.Manager
	h := newHarness(t, withAddedMCP(&m))
	addServers(t, h, m)

	h.newTicket(domain.Ticket{Title: "x", Status: domain.StatusReady, Stage: domain.StageBuild})
	r := h.nextRun()
	raw, err := os.ReadFile(r.Spec.MCPConfig)
	if err != nil {
		t.Fatal(err)
	}
	wantNoSecret(t, "mcp.json", string(raw))
	var cfg struct {
		MCPServers map[string]struct {
			Type    string            `json:"type"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	token := "tok-" + jsonInt(r.Info.RunID)
	for _, name := range []string{"local-docs", "sentry", "tracker"} {
		e, ok := cfg.MCPServers[name]
		if !ok || e.Type != "http" || e.URL != "http://"+h.cfg.MCPListen+"/mcp/added/"+name || e.Headers["Authorization"] != "Bearer "+token {
			t.Fatalf("mcp.json entry %s = %+v (%v)", name, e, ok)
		}
	}
	if _, ok := cfg.MCPServers["browser-tool"]; ok {
		t.Fatal("a run without the browser slot got a browser server")
	}
	for k, v := range r.Spec.Env {
		wantNoSecret(t, "the run's environment variable "+k, v)
	}
	wantNoSecret(t, "the prompt", r.Spec.Prompt+r.Spec.SystemPrompt)
	for _, dir := range []string{r.Spec.Home, r.Spec.Workdir} {
		_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				b, _ := os.ReadFile(p)
				wantNoSecret(t, p, string(b))
			}
			return nil
		})
	}
	r.Sess.Finish(agent.Event{})

	// A verify run holds the browser slot and gets the browser server.
	h.newTicket(domain.Ticket{Title: "y", Status: domain.StatusReady, Stage: domain.StageJob})
	r2 := h.nextRun()
	raw, _ = os.ReadFile(r2.Spec.MCPConfig)
	if !strings.Contains(string(raw), "/mcp/added/browser-tool") {
		t.Fatalf("the browser run lacks the browser server: %s", raw)
	}
	r2.Sess.Finish(agent.Event{})
}

func jsonInt(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// A Claude Manager reply gets the added servers too, declared among its
// allowed tools (ADR 0018).
func TestManagerGetsAddedServers(t *testing.T) {
	var m *addedmcp.Manager
	h := newHarness(t, withAddedMCP(&m))
	addServers(t, h, m)
	if _, err := h.st.CreateAccount(h.ctx, domain.Account{Label: "a"}, "token-a"); err != nil {
		t.Fatal(err)
	}
	c, err := h.o.StartConversation(h.ctx, h.project.ID, NewConversation{Text: "any new Sentry errors?", Agent: domain.AgentClaude})
	if err != nil {
		t.Fatal(err)
	}
	r := h.nextRun()
	want := []string{"Bash", "Read", "Grep", "Glob", "WebFetch", "WebSearch", "mcp__local-docs", "mcp__remote-agent", "mcp__sentry", "mcp__tracker"}
	if !slices.Equal(r.Spec.AllowedTools, want) {
		t.Fatalf("allowed tools = %q, want %q", r.Spec.AllowedTools, want)
	}
	raw, _ := os.ReadFile(r.Spec.MCPConfig)
	wantNoSecret(t, "the Manager's mcp.json", string(raw))
	if !strings.Contains(r.Spec.SystemPrompt, "only when the user asked for that change") {
		t.Fatal("the Manager is not told to change things through other servers only when asked")
	}
	r.Sess.Finish(agent.Event{})
	h.waitInactive(c.ID)
}
