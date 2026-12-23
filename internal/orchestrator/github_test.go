package orchestrator

import (
	"strings"
	"testing"

	"github.com/s1n7ax/sprintmind/internal/domain"
)

// The texts the app writes on GitHub carry its name. (The proof and won't-do
// comments are checked where they are posted.)
func TestGitHubTextsNameTheApp(t *testing.T) {
	for what, text := range map[string]string{
		"issue":          issueBody(domain.Ticket{ID: 7, Idea: "Add dark mode"}, 0),
		"links":          linkComment(nil),
		"change request": changeRequestComment(domain.ChangeRequest{N: 1, Note: "Move it."}),
	} {
		if !strings.Contains(text, "Sprintmind") {
			t.Errorf("%s text does not name the app: %q", what, text)
		}
	}
}

// The hidden marks keep the old name, or the app would no longer find the
// comments it posted before the rename and would post each a second time
// (ADR 0020).
func TestCommentMarksKeepTheOldName(t *testing.T) {
	for got, want := range map[string]string{
		linkMarker:     "<!-- remote-agent:links -->",
		proofMarker:    "<!-- remote-agent:proof -->",
		wontDoMarker:   "<!-- remote-agent:wont-do -->",
		roundMarker(2): "<!-- remote-agent:round:2 -->",
	} {
		if got != want {
			t.Errorf("mark = %q, want %q", got, want)
		}
	}
}
