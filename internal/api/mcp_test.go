package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/s1n7ax/remote-agent/internal/addedmcp"
	"github.com/s1n7ax/remote-agent/internal/domain"
	"github.com/s1n7ax/remote-agent/internal/store"
)

// Added MCP servers: saved secrets never come back from the API, names
// that belong to another server are refused with the reason, and the
// provider's sign-in redirect needs no session.
func TestMCPServersAPI(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m := &addedmcp.Manager{St: st, Dir: t.TempDir(), Configured: map[string]domain.ConfiguredMCPServer{"playwright": {Name: "playwright", Kind: domain.MCPCommand}}}
	h := (&Server{Auth: &Auth{Token: "tok", Secret: []byte("s")}, Store: st, MCP: m}).Handler()
	do := func(method, path, body string, signedIn bool) (int, string) {
		t.Helper()
		r := httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
		r.Header.Set("X-Requested-With", "remote-agent")
		if signedIn {
			r.Header.Set("Authorization", "Bearer tok")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}

	code, body := do("POST", "/api/mcp/servers", `{"name":"sentry","kind":"remote","url":"https://s.example/mcp","headers":[{"name":"Authorization","value":"Bearer header-secret"}]}`, true)
	if code != http.StatusCreated || strings.Contains(body, "header-secret") || !strings.Contains(body, `"headers":["Authorization"]`) {
		t.Fatalf("add = %d %s", code, body)
	}
	code, body = do("POST", "/api/mcp/servers", `{"name":"cmd","kind":"command","command":"npx","env":[{"name":"KEY","value":"env-secret"}]}`, true)
	if code != http.StatusCreated || strings.Contains(body, "env-secret") {
		t.Fatalf("add = %d %s", code, body)
	}
	code, body = do("PUT", "/api/mcp/servers/cmd", `{"kind":"command","command":"uvx","env":[{"name":"KEY"}]}`, true)
	if code != http.StatusOK || strings.Contains(body, "env-secret") || !strings.Contains(body, `"command":"uvx"`) {
		t.Fatalf("edit = %d %s", code, body)
	}
	code, body = do("GET", "/api/mcp/servers", "", true)
	if code != http.StatusOK || strings.Contains(body, "secret") || !strings.Contains(body, `"configured":[{"name":"playwright"`) {
		t.Fatalf("list = %d %s", code, body)
	}
	for _, name := range []string{"remote-agent", "playwright"} {
		code, body = do("POST", "/api/mcp/servers", `{"name":"`+name+`","kind":"remote","url":"https://x.example/mcp"}`, true)
		if code != http.StatusBadRequest || !strings.Contains(body, "pick another name") {
			t.Fatalf("add %s = %d %s", name, code, body)
		}
	}
	if code, _ = do("GET", "/api/mcp/servers", "", false); code != http.StatusUnauthorized {
		t.Fatalf("list without a session = %d", code)
	}
	// Reaches the handler (not the sign-in wall): a stale state says so.
	code, body = do("GET", addedmcp.CallbackPath+"?state=stale&code=x", "", false)
	if code != http.StatusBadRequest || !strings.Contains(body, "no longer waiting") {
		t.Fatalf("callback = %d %s", code, body)
	}
	if code, _ = do("DELETE", "/api/mcp/servers/cmd", "", true); code != http.StatusOK {
		t.Fatalf("delete = %d", code)
	}
}
