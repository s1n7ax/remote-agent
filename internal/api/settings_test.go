package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/s1n7ax/remote-agent/internal/config"
	"github.com/s1n7ax/remote-agent/internal/orchestrator"
	"github.com/s1n7ax/remote-agent/internal/store"
)

// The parallel-run limit is set in Settings, says where it comes from, goes
// back to the server default, and a value out of range changes nothing.
func TestSettingsParallelLimit(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.MaxParallelRuns = 3
	o := orchestrator.New(orchestrator.Options{Config: cfg, Store: st})
	h := (&Server{Auth: &Auth{Token: "tok", Secret: []byte("s")}, Orch: o, Store: st}).Handler()
	do := func(method, body string) (int, string, Settings) {
		t.Helper()
		r := httptest.NewRequest(method, "/api/settings", bytes.NewReader([]byte(body)))
		r.Header.Set("X-Requested-With", "remote-agent")
		r.Header.Set("Authorization", "Bearer tok")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var s Settings
		if w.Code == http.StatusOK {
			if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil {
				t.Fatal(err)
			}
		}
		return w.Code, w.Body.String(), s
	}
	want := func(s Settings, n, def int, set bool) {
		t.Helper()
		if s.MaxParallelRuns != n || s.MaxParallelRunsDefault != def || s.MaxParallelRunsSet != set {
			t.Fatalf("settings = %+v, want limit %d (default %d, set %v)", s, n, def, set)
		}
	}

	_, _, s := do("GET", "")
	want(s, 3, 3, false)

	code, body, s := do("PUT", `{"maxParallelRuns":7}`)
	if code != http.StatusOK {
		t.Fatalf("PUT = %d %s", code, body)
	}
	want(s, 7, 3, true)

	for _, bad := range []string{`{"maxParallelRuns":21,"dailyCapUsd":9}`, `{"maxParallelRuns":-1,"dailyCapUsd":9}`} {
		code, body, _ := do("PUT", bad)
		if code != http.StatusBadRequest || !strings.Contains(body, "0 (the server default) to 20") {
			t.Fatalf("PUT %s = %d %s, want 400 with the allowed range", bad, code, body)
		}
	}
	_, _, s = do("GET", "")
	want(s, 7, 3, true)
	if s.DailyCapUSD != 0 {
		t.Fatalf("daily cap = %v; a refused request must change nothing", s.DailyCapUSD)
	}

	_, _, s = do("PUT", `{"maxParallelRuns":0}`)
	want(s, 3, 3, false)

	// The question lane: 1 by default, 0 turns it off, out of range refused.
	if s.QuestionLaneRuns != 1 {
		t.Fatalf("question lane = %d, want 1 by default", s.QuestionLaneRuns)
	}
	if _, _, s = do("PUT", `{"questionLaneRuns":0}`); s.QuestionLaneRuns != 0 {
		t.Fatalf("question lane = %d, want 0 after setting it off", s.QuestionLaneRuns)
	}
	for _, bad := range []string{`{"questionLaneRuns":6,"dailyCapUsd":9}`, `{"questionLaneRuns":-1,"dailyCapUsd":9}`} {
		code, body, _ := do("PUT", bad)
		if code != http.StatusBadRequest || !strings.Contains(body, "0 (no question lane) to 5") {
			t.Fatalf("PUT %s = %d %s, want 400 with the allowed range", bad, code, body)
		}
	}
	if _, _, s = do("PUT", `{"questionLaneRuns":3}`); s.QuestionLaneRuns != 3 || s.DailyCapUSD != 0 {
		t.Fatalf("settings = %+v, want lane 3 and the refused requests' cap unsaved", s)
	}
}
