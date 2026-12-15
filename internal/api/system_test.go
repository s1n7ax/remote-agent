package api

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/s1n7ax/remote-agent/internal/config"
	"github.com/s1n7ax/remote-agent/internal/orchestrator"
	"github.com/s1n7ax/remote-agent/internal/store"
	"github.com/s1n7ax/remote-agent/internal/sysstat"
)

// /api/state carries the latest CPU, RAM and disk sample, with null for a
// value that could not be read.
func TestStateSystem(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	o := orchestrator.New(orchestrator.Options{Config: cfg, Store: st})
	ram, used, total := 64, uint64(16<<30), uint64(25<<30)
	srv := &Server{Auth: &Auth{Token: "tok", Secret: []byte("s")}, Orch: o, Store: st,
		System: func() sysstat.Sample { return sysstat.Sample{RAM: &ram, DiskUsed: &used, DiskTotal: &total} }}
	get := func() string {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/state", nil)
		r.Header.Set("Authorization", "Bearer tok")
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("GET /api/state = %d %s", w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	if want := `"system":{"cpu":null,"ram":64,"diskUsed":17179869184,"diskTotal":26843545600}`; !strings.Contains(get(), want) {
		t.Fatalf("state lacks %s", want)
	}
	// Nothing works: the working list is empty, not null.
	if want := `"working":[]`; !strings.Contains(get(), want) {
		t.Fatalf("state lacks %s", want)
	}
	srv.System = nil
	if want := `"system":{"cpu":null,"ram":null,"diskUsed":null,"diskTotal":null}`; !strings.Contains(get(), want) {
		t.Fatalf("state lacks %s", want)
	}
}
