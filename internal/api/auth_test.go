package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A request that changes something must say that the app sent it. The old name
// counts too: a page that was open while the server moved from remote-agent to
// Sprintmind goes on sending it, and so does the deploy script that did it.
func TestChangesMustComeFromTheApp(t *testing.T) {
	h := securityHeaders(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	for _, c := range []struct {
		method, path, from string
		want               int
	}{
		{"POST", "/api/drain", "sprintmind", http.StatusTeapot},
		{"POST", "/api/drain", "remote-agent", http.StatusTeapot},
		{"POST", "/api/drain", "", http.StatusForbidden},
		{"PATCH", "/api/projects/1", "XMLHttpRequest", http.StatusForbidden},
		{"GET", "/api/state", "", http.StatusTeapot},
	} {
		r := httptest.NewRequest(c.method, c.path, nil)
		if c.from != "" {
			r.Header.Set("X-Requested-With", c.from)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("%s %s from %q = %d, want %d", c.method, c.path, c.from, w.Code, c.want)
		}
	}
}

// The sign-in screen says where the login token is, so the server tells it.
func TestRefusedRequestNamesTheLoginTokenFile(t *testing.T) {
	a := &Auth{Token: "tok", Secret: []byte("s"), TokenFile: "/var/lib/sprintmind/login-token"}
	w := httptest.NewRecorder()
	a.middleware(http.NotFoundHandler()).ServeHTTP(w, httptest.NewRequest("GET", "/api/state", nil))
	var got struct{ Error, LoginTokenFile string }
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusUnauthorized || got.Error == "" || got.LoginTokenFile != a.TokenFile {
		t.Fatalf("answer = %d %s, want 401 naming %s", w.Code, w.Body, a.TokenFile)
	}
}

func TestAuth(t *testing.T) {
	a := &Auth{Token: "tok", Secret: []byte("s")}
	s := &Server{Auth: a}
	inner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	h := securityHeaders(a.middleware(inner))
	do := func(method, path string, mod func(*http.Request)) int {
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("X-Requested-With", "sprintmind")
		if mod != nil {
			mod(r)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for _, c := range []struct {
		method, path string
		mod          func(*http.Request)
		want         int
	}{
		{"POST", "/api/projects/1/pulls/2/merge", nil, 401},
		{"GET", "/api/state", nil, 401},
		{"GET", "/api/artifacts/x", nil, 401},
		{"POST", "/api/drain", func(r *http.Request) { r.Header.Set("Authorization", "Bearer nope") }, 401},
		{"POST", "/api/drain", func(r *http.Request) { r.Header.Set("Authorization", "Bearer tok") }, 418},
		{"GET", "/api/state", func(r *http.Request) { r.AddCookie(&http.Cookie{Name: sessionCookie, Value: a.session()}) }, 418},
		{"GET", "/api/state", func(r *http.Request) { r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "forged"}) }, 401},
		{"GET", "/healthz", nil, 418},
		{"GET", "/api/idle", nil, 418},
		{"GET", "/", nil, 418},
		{"POST", "/api/login", nil, 418},
	} {
		if got := do(c.method, c.path, c.mod); got != c.want {
			t.Errorf("%s %s = %d, want %d", c.method, c.path, got, c.want)
		}
	}

	login := func(token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/login", strings.NewReader(`{"token":"`+token+`"}`))
		w := httptest.NewRecorder()
		if err := s.login(w, r); err != nil {
			s.writeError(w, r, err)
		}
		return w
	}
	rotated := &Auth{Token: "new", Secret: a.Secret}
	if rotated.session() == a.session() {
		t.Fatal("a new login token must invalidate old sessions")
	}
	if w := login("wrong"); w.Code != 401 || len(w.Result().Cookies()) != 0 {
		t.Fatalf("wrong token: %d %v", w.Code, w.Result().Cookies())
	}
	w := login("tok")
	cs := w.Result().Cookies()
	if w.Code != 200 || len(cs) != 1 || cs[0].Value != a.session() || !cs[0].HttpOnly || cs[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("login: %d %+v", w.Code, cs)
	}
}
