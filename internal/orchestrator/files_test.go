package orchestrator

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/s1n7ax/sprintmind/internal/agent"
	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/store"
)

// The Manager's ticket tool lists every file the board keeps for a ticket,
// with where it comes from, missing ones included; open_file copies a text
// or image file into the Manager's clone and refuses the rest, another
// ticket's files and conversations, changing nothing on the board.
func TestManagerSeesTicketFiles(t *testing.T) {
	h := newHarness(t)
	tk := h.newTicket(domain.Ticket{Title: "Dark mode", Status: domain.StatusDone, Stage: domain.StageVerify})
	other := h.newTicket(domain.Ticket{Title: "Other", Status: domain.StatusBacklog})
	if err := os.MkdirAll(h.cfg.Path("artifacts"), 0o700); err != nil {
		t.Fatal(err)
	}
	art := func(ticket int64, id, name, mt, body string, run int64) {
		t.Helper()
		if body != "" {
			writeFile(t, h.o.ArtifactPath(id), body)
		}
		if _, err := h.st.AddArtifact(h.ctx, domain.Artifact{ID: id, TicketID: ticket, RunID: run, Name: name, MIME: mt, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
	}
	art(tk.ID, "p1shot", "home.png", "image/png", "png-1", 11)
	art(tk.ID, "p2shot", "home.png", "image/png", "png-2", 12)
	art(tk.ID, "p2html", "report.html", "text/html; charset=utf-8", "<h1>Report</h1>\n", 12)
	art(tk.ID, "p2zip", "trace.zip", "application/zip", "PK..", 12)
	art(tk.ID, "gone", "gone.png", "image/png", "", 13) // row, no bytes
	art(tk.ID, "loose", "notes.txt", "text/plain; charset=utf-8", "hello\n", 13)
	art(tk.ID, "proto", "proto-a.png", "image/png", "png-p", 5)
	art(tk.ID, "prev", "option.png", "image/png", "png-o", 5)
	art(other.ID, "elsewhere", "secret.txt", "text/plain", "no", 20)
	for _, p := range []domain.Proof{
		{TicketID: tk.ID, RunID: 11, Verdict: "FAIL", Report: "![a](/api/artifacts/p1shot)", Files: []string{"p1shot"}},
		{TicketID: tk.ID, RunID: 12, Verdict: "PASS", Report: "![b](/api/artifacts/p2shot)\n![c](shots/broken.png)\n![c again](shots/broken.png)",
			Files: []string{"p2shot", "p2html", "p2zip", "nowhere"}},
	} {
		if _, err := h.st.AddProof(h.ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, h.o.ArtifactPath("upl"), "png-u")
	if err := h.st.AddUpload(h.ctx, store.Upload{ID: "upl", ProjectID: h.project.ID, Name: "bug.png", MIME: "image/png", Size: 5}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.RequestChanges(h.ctx, &tk, "the header is wrong", []string{"upl"}); err != nil {
		t.Fatal(err)
	}
	if err := h.st.SetPrototypes(h.ctx, tk.ID, []domain.Prototype{{Name: "a", Branch: "pa", Description: "A", Artifacts: []string{"proto"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.AddRound(h.ctx, domain.Round{TicketID: tk.ID, Purpose: domain.PurposeDesign, Stage: domain.StageBuild,
		Tree: domain.QuestionTree{Title: "Pick", Questions: []domain.Question{{ID: "pick", Kind: domain.QuestionSingle, Title: "Pick",
			Options: []domain.Option{{ID: "a", Label: "A", Preview: &domain.Preview{Image: "prev"}}}}}}}); err != nil {
		t.Fatal(err)
	}

	c, err := h.o.StartConversation(h.ctx, h.project.ID, NewConversation{ManagerMessage: ManagerMessage{Text: "which screenshot is broken on #1?"}})
	if err != nil {
		t.Fatal(err)
	}
	r := h.nextRun()
	if !strings.Contains(r.Spec.SystemPrompt, "open_file") || !strings.Contains(r.Spec.SystemPrompt, "give its link") {
		t.Fatalf("system prompt does not tell the Manager about files:\n%s", r.Spec.SystemPrompt)
	}
	before, _ := h.st.TicketArtifacts(h.ctx, tk.ID)
	info, err := h.o.ToolTicketInfo(h.ctx, r.ID(), tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	files := info.(TicketInfo).Files
	byID := map[string]TicketFile{}
	var brokenLink *TicketFile
	for i, f := range files {
		if f.ID != "" {
			byID[f.ID] = f
		} else if f.Name == "broken.png" {
			brokenLink = &files[i]
		}
	}
	link := "http://test/api/artifacts/"
	for id, want := range map[string]struct{ name, mime, from, missing string }{
		"p1shot":  {"home.png", "image/png", "proof 1 of 2 (verify run 11, FAIL", ""},
		"p2shot":  {"home.png", "image/png", "proof 2 of 2, the latest (verify run 12, PASS", ""},
		"p2html":  {"report.html", "text/html; charset=utf-8", "verify run 12", ""},
		"p2zip":   {"trace.zip", "application/zip", "verify run 12", ""},
		"nowhere": {"nowhere", "", "verify run 12", "no stored file"},
		"gone":    {"gone.png", "image/png", "uploaded by run 13, not attached to anything", "contents are gone"},
		"loose":   {"notes.txt", "text/plain; charset=utf-8", "uploaded by run 13, not attached to anything", ""},
		"upl":     {"bug.png", "image/png", "ticket image 1, sent with change request 1", ""},
		"proto":   {"proto-a.png", "image/png", `prototype "a", screenshot 1`, ""},
		"prev":    {"option.png", "image/png", `round 1 preview, question "pick", option "a"`, ""},
	} {
		f, ok := byID[id]
		if !ok {
			t.Errorf("file %s not listed: %+v", id, files)
			continue
		}
		if f.Name != want.name || f.MIME != want.mime || len(f.From) != 1 || !strings.Contains(f.From[0], want.from) {
			t.Errorf("file %s = %+v, want %+v", id, f, want)
		}
		if want.missing == "" && (f.Missing != "" || f.Link != link+id) {
			t.Errorf("file %s: missing %q, link %q", id, f.Missing, f.Link)
		}
		if want.missing != "" && (!strings.Contains(f.Missing, want.missing) || f.Link != "") {
			t.Errorf("file %s: missing %q, link %q; want missing", id, f.Missing, f.Link)
		}
	}
	if byID["p2html"].Size != int64(len("<h1>Report</h1>\n")) {
		t.Errorf("size = %d", byID["p2html"].Size)
	}
	if _, ok := byID["elsewhere"]; ok {
		t.Error("another ticket's file is listed")
	}
	broken := 0
	for _, f := range files {
		if f.Name == "broken.png" {
			broken++
		}
	}
	if broken != 1 {
		t.Errorf("the broken link is listed %d times, want once", broken)
	}
	if brokenLink == nil || !strings.Contains(brokenLink.Missing, "shots/broken.png") || !strings.Contains(brokenLink.From[0], "report of proof 2") {
		t.Errorf("the report's broken image link is not listed as missing: %+v", files)
	}

	// Opening files; a .ship/.gitignore already in the clone is kept.
	mine := "*\n# the project's own\n"
	writeFile(t, filepath.Join(r.Spec.Workdir, ".ship", ".gitignore"), mine)
	png, err := h.o.ToolOpenFile(h.ctx, r.ID(), tk.ID, "p2shot")
	if err != nil || png.Path == "" || !strings.HasPrefix(png.Path, r.Spec.Workdir) {
		t.Fatalf("open png = %+v, %v", png, err)
	}
	if b, _ := os.ReadFile(png.Path); string(b) != "png-2" {
		t.Fatalf("copied png = %q", b)
	}
	html, err := h.o.ToolOpenFile(h.ctx, r.ID(), tk.ID, "p2html")
	if err != nil || html.Path == "" || !strings.Contains(html.Note, "offset") {
		t.Fatalf("open html = %+v, %v", html, err)
	}
	if b, _ := os.ReadFile(html.Path); string(b) != "<h1>Report</h1>\n" {
		t.Fatalf("copied html = %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(r.Spec.Workdir, ".ship", ".gitignore")); string(b) != mine {
		t.Fatalf(".ship/.gitignore was replaced: %q", b)
	}
	if st := mustGit(t, r.Spec.Workdir, "status", "--porcelain"); st != "" {
		t.Fatalf("opened files show in the Manager's clone: %q", st)
	}
	for id, want := range map[string]string{"p2zip": "cannot be opened", "gone": "contents are gone", "nowhere": "no stored file"} {
		got, err := h.o.ToolOpenFile(h.ctx, r.ID(), tk.ID, id)
		if err != nil || got.Path != "" || !strings.Contains(got.Note, want) || got.File.ID != id {
			t.Errorf("open %s = %+v, %v; want not opened, %q", id, got, err, want)
		}
	}
	for _, call := range []struct {
		ticket int64
		file   string
	}{{tk.ID, "elsewhere"}, {other.ID, "p2shot"}, {c.ID, "p2shot"}, {999, "p2shot"}} {
		if _, err := h.o.ToolOpenFile(h.ctx, r.ID(), call.ticket, call.file); !errors.Is(err, ErrInvalid) {
			t.Errorf("open %d/%s: err = %v, want a refusal", call.ticket, call.file, err)
		}
	}
	if _, err := h.o.ToolOpenFile(h.ctx, r.ID(), c.ID, "p2shot"); err == nil || !strings.Contains(err.Error(), "there is no ticket") {
		t.Errorf("open on a conversation: err = %v", err)
	}
	after, _ := h.st.TicketArtifacts(h.ctx, tk.ID)
	proofs, _ := h.st.Proofs(h.ctx, tk.ID)
	if len(after) != len(before) || len(proofs) != 2 {
		t.Fatalf("files changed: %d -> %d artifacts, %d proofs", len(before), len(after), len(proofs))
	}
	r.Sess.Finish(agent.Event{Summary: "answered"})
	h.waitInactive(c.ID)
}
