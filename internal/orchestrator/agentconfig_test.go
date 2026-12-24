package orchestrator

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/skills"
)

// agentConfig writes an agent config snapshot: the ship skill, plus
// AGENTS.md, a subagent and a command when full.
func agentConfig(t *testing.T, full bool) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "skills", "ship", "SKILL.md"), "ship skill\n")
	if full {
		writeFile(t, filepath.Join(dir, "AGENTS.md"), "personal instructions\n")
		writeFile(t, filepath.Join(dir, "agents", "worker.md"), "worker agent\n")
		writeFile(t, filepath.Join(dir, "commands", "review.md"), "review command\n")
	}
	writeFile(t, filepath.Join(dir, "README.md"), "not used\n")
	return dir
}

// wantFiles checks each file under base reads as its content; "" means the
// file must not exist.
func wantFiles(t *testing.T, base string, files map[string]string) {
	t.Helper()
	for rel, want := range files {
		got, err := os.ReadFile(filepath.Join(base, rel))
		if want == "" {
			if err == nil {
				t.Errorf("%s exists with %q; want none", rel, got)
			}
			continue
		}
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", rel, got, err, want)
		}
	}
}

func withConfig(dir string) harnessOpt {
	return func(_ *harness, o *Options) { o.Skills = skillsStub{dir: dir} }
}

const rulesWin = "When they clash, the app's rules win"

// A Claude Code run gets AGENTS.md as its user CLAUDE.md, and the skills,
// subagents and commands in its config dir; the app's rules win in its
// system prompt.
func TestClaudeRunGetsTheAgentConfig(t *testing.T) {
	h := newHarness(t, withConfig(agentConfig(t, true)))
	if _, err := h.st.CreateAccount(h.ctx, domain.Account{Label: "a"}, "token-a"); err != nil {
		t.Fatal(err)
	}
	h.newTicket(domain.Ticket{Agent: domain.AgentClaude})
	r := h.nextRun()
	defer r.Sess.Stop()
	wantFiles(t, r.Spec.ConfigDir, map[string]string{
		"CLAUDE.md":            "personal instructions\n",
		"skills/ship/SKILL.md": "ship skill\n",
		"agents/worker.md":     "worker agent\n",
		"commands/review.md":   "review command\n",
		"README.md":            "",
	})
	wantFiles(t, r.Spec.Home, map[string]string{".claude/skills/ship/SKILL.md": "ship skill\n", ".claude/agents/worker.md": "worker agent\n"})
	if !strings.Contains(r.Spec.SystemPrompt, rulesWin) {
		t.Fatalf("system prompt lacks the rules: %s", r.Spec.SystemPrompt)
	}
}

// A pi run gets AGENTS.md in its agent dir, and the commands as prompt
// templates.
func TestPiRunGetsTheAgentConfig(t *testing.T) {
	h := newHarness(t, withConfig(agentConfig(t, true)))
	h.newTicket(domain.Ticket{Agent: domain.AgentPi})
	r := h.nextRun()
	defer r.Sess.Stop()
	if r.Spec.ConfigDir != filepath.Join(r.Spec.Home, ".pi", "agent") {
		t.Fatalf("pi config dir %s", r.Spec.ConfigDir)
	}
	wantFiles(t, r.Spec.ConfigDir, map[string]string{
		"AGENTS.md":            "personal instructions\n",
		"skills/ship/SKILL.md": "ship skill\n",
		"agents/worker.md":     "worker agent\n",
		"prompts/review.md":    "review command\n",
	})
	wantFiles(t, r.Spec.Home, map[string]string{".agents/skills/ship/SKILL.md": "ship skill\n"})
	if !strings.Contains(r.Spec.SystemPrompt, rulesWin) {
		t.Fatalf("system prompt lacks the rules: %s", r.Spec.SystemPrompt)
	}
}

// A Manager conversation gets the same agent config as a stage run.
func TestManagerRunGetsTheAgentConfig(t *testing.T) {
	h := newHarness(t, withConfig(agentConfig(t, true)))
	if _, err := h.st.CreateAccount(h.ctx, domain.Account{Label: "a"}, "token-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.o.StartConversation(h.ctx, h.project.ID, NewConversation{ManagerMessage: ManagerMessage{Text: "hello"}, Agent: domain.AgentClaude}); err != nil {
		t.Fatal(err)
	}
	r := h.nextRun()
	defer r.Sess.Stop()
	wantFiles(t, r.Spec.ConfigDir, map[string]string{
		"CLAUDE.md":            "personal instructions\n",
		"skills/ship/SKILL.md": "ship skill\n",
		"agents/worker.md":     "worker agent\n",
		"commands/review.md":   "review command\n",
	})
	if !strings.Contains(r.Spec.SystemPrompt, rulesWin) {
		t.Fatalf("Manager system prompt lacks the rules: %s", r.Spec.SystemPrompt)
	}
}

// Without AGENTS.md, agents/ or commands/, a run still starts and gets none
// of them, even where an earlier run left links.
func TestRunWithoutOptionalParts(t *testing.T) {
	h := newHarness(t, withConfig(agentConfig(t, false)))
	if _, err := h.st.CreateAccount(h.ctx, domain.Account{Label: "a"}, "token-a"); err != nil {
		t.Fatal(err)
	}
	stale := agentConfig(t, true)
	home := h.o.homeDir(domain.Ticket{ID: 1, ProjectID: h.project.ID}) // the ticket created below
	cfg := filepath.Join(home, ".claude-accounts", "1")
	if err := os.MkdirAll(cfg, 0o700); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{"CLAUDE.md": "AGENTS.md", "agents": "agents", "commands": "commands"} {
		if err := os.Symlink(filepath.Join(stale, target), filepath.Join(cfg, link)); err != nil {
			t.Fatal(err)
		}
	}
	h.newTicket(domain.Ticket{Agent: domain.AgentClaude})
	r := h.nextRun()
	defer r.Sess.Stop()
	if r.Spec.ConfigDir != cfg {
		t.Fatalf("config dir %s, want %s", r.Spec.ConfigDir, cfg)
	}
	wantFiles(t, cfg, map[string]string{
		"skills/ship/SKILL.md": "ship skill\n",
		"CLAUDE.md":            "",
		"agents/worker.md":     "",
		"commands/review.md":   "",
	})
}

// localRemote serves an agent config repo from a local bare repository.
type localRemote struct{ bare string }

func (localRemote) DefaultBranch(context.Context, string) (string, error) { return "main", nil }

func (l localRemote) Fetch(ctx context.Context, _, dir string) error {
	return exec.CommandContext(ctx, "git", "-C", dir, "fetch", "-q", "--", l.bare, "+refs/heads/*:refs/remotes/origin/*").Run()
}

type memSettings map[string]string

func (s memSettings) Setting(_ context.Context, key string) (string, bool, error) {
	v, ok := s[key]
	return v, ok, nil
}

func (s memSettings) SetSetting(_ context.Context, key, value string) error {
	s[key] = value
	return nil
}

// An agent config repo holding only AGENTS.md gives Claude Code and pi runs
// its AGENTS.md as their personal instructions, on top of every built-in
// skill and subagent (ADR 0016).
func TestInstructionsOnlyRepoReachesRuns(t *testing.T) {
	builtin := t.TempDir()
	writeFile(t, filepath.Join(builtin, "skills", "ship", "SKILL.md"), "ship skill\n")
	writeFile(t, filepath.Join(builtin, "agents", "worker.md"), "worker agent\n")
	work, bare := t.TempDir(), filepath.Join(t.TempDir(), "agent-config.git")
	mustGit(t, work, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(work, "AGENTS.md"), "personal instructions\n")
	writeFile(t, filepath.Join(work, "CLAUDE.md"), "never read\n")
	mustGit(t, work, "add", "-A")
	mustGit(t, work, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "instructions")
	mustGit(t, work, "clone", "-q", "--bare", work, bare)
	state := t.TempDir()
	m := skills.New(builtin, filepath.Join(state, "clone"), filepath.Join(state, "snaps"), localRemote{bare}, memSettings{})
	if _, err := m.SetRepo(context.Background(), "me/agent-config"); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, func(_ *harness, o *Options) { o.Skills = m })
	if _, err := h.st.CreateAccount(h.ctx, domain.Account{Label: "a"}, "token-a"); err != nil {
		t.Fatal(err)
	}
	h.newTicket(domain.Ticket{Agent: domain.AgentClaude})
	r := h.nextRun()
	defer r.Sess.Stop()
	wantFiles(t, r.Spec.ConfigDir, map[string]string{
		"CLAUDE.md":            "personal instructions\n",
		"skills/ship/SKILL.md": "ship skill\n",
		"agents/worker.md":     "worker agent\n",
	})

	h.newTicket(domain.Ticket{Agent: domain.AgentPi})
	p := h.nextRun()
	defer p.Sess.Stop()
	wantFiles(t, p.Spec.ConfigDir, map[string]string{
		"AGENTS.md":            "personal instructions\n",
		"skills/ship/SKILL.md": "ship skill\n",
		"agents/worker.md":     "worker agent\n",
	})
}
