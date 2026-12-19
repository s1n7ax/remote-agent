package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/s1n7ax/remote-agent/internal/chatgpt"
	"github.com/s1n7ax/remote-agent/internal/config"
	"github.com/s1n7ax/remote-agent/internal/domain"
	"github.com/s1n7ax/remote-agent/internal/orchestrator"
	"github.com/s1n7ax/remote-agent/internal/store"
)

type apiFixture struct {
	t  *testing.T
	st *store.Store
	h  http.Handler
}

func newAPIFixture(t *testing.T) *apiFixture {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	// OpenAI's token endpoint: one code is good.
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.PostForm.Get("code") != "good" {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":"invalid_grant"}`)
			return
		}
		fmt.Fprint(w, `{"access_token":"eyJ.a","refresh_token":"r1","id_token":"i","expires_in":3600,"scope":"openid chatgpt.tokens.use.direct"}`)
	}))
	t.Cleanup(auth.Close)
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	o := orchestrator.New(orchestrator.Options{Config: cfg, Store: st})
	srv := &Server{Auth: &Auth{Token: "tok", Secret: []byte("s")}, Orch: o, Store: st,
		ChatGPT: &chatgpt.Service{St: st, AuthURL: auth.URL}}
	return &apiFixture{t: t, st: st, h: srv.Handler()}
}

func (f *apiFixture) do(method, path, body string, out any) (int, string) {
	f.t.Helper()
	r := httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
	r.Header.Set("X-Requested-With", "remote-agent")
	r.Header.Set("Authorization", "Bearer tok")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	if out != nil && w.Code < 300 {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			f.t.Fatal(err)
		}
	}
	return w.Code, w.Body.String()
}

// Pi's chips are the OpenRouter models, then the ChatGPT-plan models, each
// list replaceable through the settings API; the same model on both
// platforms is two chips.
func TestPiModelChipsNameTheirPlatform(t *testing.T) {
	f := newAPIFixture(t)
	var st struct {
		Models map[domain.AgentKind][]string `json:"models"`
	}
	f.do("GET", "/api/state", "", &st)
	pi := st.Models[domain.AgentPi]
	for _, m := range []string{"openai/gpt-5.5", "chatgpt/gpt-5.5", "chatgpt/gpt-6.2-sol"} {
		if !slices.Contains(pi, m) {
			t.Fatalf("pi chips %v lack %s", pi, m)
		}
	}
	if pi[0] != models[domain.AgentPi][0] {
		t.Fatalf("pi chips %v: an OpenRouter model must stay first", pi)
	}

	var s Settings
	if code, body := f.do("PUT", "/api/settings", `{"chatgptModels":["gpt-6.2-astra","chatgpt/o3"]}`, &s); code != http.StatusOK {
		t.Fatalf("PUT = %d %s", code, body)
	}
	if !slices.Equal(s.ChatGPTModels, []string{"gpt-6.2-astra", "o3"}) || s.PiModels != nil {
		t.Fatalf("settings = %+v", s)
	}
	f.do("GET", "/api/state", "", &st)
	want := append(slices.Clone(models[domain.AgentPi]), "chatgpt/gpt-6.2-astra", "chatgpt/o3")
	if !slices.Equal(st.Models[domain.AgentPi], want) {
		t.Fatalf("pi chips = %v, want %v", st.Models[domain.AgentPi], want)
	}
	f.do("PUT", "/api/settings", `{"chatgptModels":[]}`, &s)
	f.do("GET", "/api/state", "", &st)
	if !slices.Contains(st.Models[domain.AgentPi], "chatgpt/gpt-6.2-sol") {
		t.Fatalf("an empty list goes back to the app's own: %v", st.Models[domain.AgentPi])
	}
}

// A ChatGPT account is added from a link and the pasted address; a wrong
// one adds nothing and says what to do.
func TestChatGPTSignInEndpoints(t *testing.T) {
	f := newAPIFixture(t)
	var si chatgpt.SignIn
	if code, body := f.do("POST", "/api/accounts/chatgpt/signin", `{}`, &si); code != http.StatusOK || si.URL == "" {
		t.Fatalf("begin = %d %s", code, body)
	}
	u, _ := url.Parse(si.URL)
	state := u.Query().Get("state")
	address := func(code string) string {
		return chatgpt.RedirectURI + "?" + url.Values{"code": {code}, "state": {state}, "client_id": {"c"}}.Encode()
	}
	body, _ := json.Marshal(map[string]string{"address": address("bad"), "label": "Plus"})
	code, msg := f.do("POST", "/api/accounts/chatgpt/signin/"+si.ID, string(body), nil)
	if code != http.StatusBadRequest || !strings.Contains(msg, "Get a new sign-in link") {
		t.Fatalf("bad code = %d %s", code, msg)
	}
	if accs, _ := f.st.Accounts(t.Context()); len(accs) != 0 {
		t.Fatal("a refused sign-in added an account")
	}
	body, _ = json.Marshal(map[string]string{"address": address("good"), "label": "Plus"})
	var a domain.Account
	if code, msg := f.do("POST", "/api/accounts/chatgpt/signin/"+si.ID, string(body), &a); code != http.StatusOK {
		t.Fatalf("finish = %d %s", code, msg)
	}
	if a.Kind != domain.AccountChatGPT || a.Label != "Plus" {
		t.Fatalf("account = %+v", a)
	}
	var accs []domain.Account
	f.do("GET", "/api/accounts", "", &accs)
	if len(accs) != 1 || accs[0].Kind != domain.AccountChatGPT {
		t.Fatalf("accounts = %+v", accs)
	}
	// The secret stays on the server.
	_, list := f.do("GET", "/api/accounts", "", nil)
	if strings.Contains(list, "r1") || strings.Contains(list, "eyJ.a") {
		t.Fatalf("the account list leaks the credential: %s", list)
	}
	// A Claude account added by token is a Claude account.
	f.do("POST", "/api/accounts", `{"label":"Max","token":"sk-ant-oat01-x"}`, &a)
	if a.Kind != domain.AccountClaude {
		t.Fatalf("claude account = %+v", a)
	}
}
