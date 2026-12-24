// Package app wires Sprintmind's parts together and serves them.
package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"time"

	"github.com/s1n7ax/sprintmind/internal/addedmcp"
	"github.com/s1n7ax/sprintmind/internal/agent"
	"github.com/s1n7ax/sprintmind/internal/agent/claude"
	"github.com/s1n7ax/sprintmind/internal/agent/fake"
	"github.com/s1n7ax/sprintmind/internal/agent/pi"
	"github.com/s1n7ax/sprintmind/internal/api"
	"github.com/s1n7ax/sprintmind/internal/chatgpt"
	"github.com/s1n7ax/sprintmind/internal/config"
	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/mcpserver"
	"github.com/s1n7ax/sprintmind/internal/orchestrator"
	"github.com/s1n7ax/sprintmind/internal/sandbox"
	"github.com/s1n7ax/sprintmind/internal/skills"
	"github.com/s1n7ax/sprintmind/internal/store"
	"github.com/s1n7ax/sprintmind/internal/sysstat"
)

// Serve runs the app until ctx ends.
func Serve(ctx context.Context, cfg config.Config, spa fs.FS, version string, log *slog.Logger) error {
	if err := os.MkdirAll(cfg.DataDir, 0o750); err != nil {
		return err
	}
	// The file keeps the app's old name, on new servers too (ADR 0020).
	st, err := store.Open(cfg.Path("remote-agent.db"))
	if err != nil {
		return err
	}
	defer st.Close()

	subject := cfg.PublicURL
	if subject == "" {
		subject = "https://github.com/s1n7ax/sprintmind"
	}
	notifier, err := NewNotifier(ctx, st, subject, log)
	if err != nil {
		return err
	}
	gh := &Tokens{St: st, APIURL: cfg.GitHubAPIURL, GraphQLURL: cfg.GitHubGraphQLURL, GitURL: cfg.GitURL, Notifier: notifier, Log: log}
	if err := gh.Import(ctx, cfg.GitHubTokenFile); err != nil {
		return fmt.Errorf("githubTokenFile: %w", err)
	}
	go gh.Run(ctx)

	// Skills come from the agent config repo when one is set (ADR 0012); the old
	// server-local repo at cfg.Path("skills") is left on disk, unused.
	sk := skills.New(cfg.SkillsSeedDir, cfg.Path("skills-remote"), cfg.Path("skills-snapshots"), gh, st)
	sk.Notify = func(ctx context.Context, title, body string) {
		notifier.Notify(ctx, domain.NotifySkills, title, body, "/#/settings/skills")
	}
	sk.ImportRemote, sk.ImportDir = &ImportGit{T: gh}, cfg.Path("skill-imports")
	go sk.RunImportChecks(ctx, func(err error) { log.Warn("imported skills check", "err", err) })
	bench := skills.NewBench(sk, cfg.ClaudeBin, cfg.Path("benchmarks"), func(ctx context.Context) ([]string, error) {
		return benchEnv(ctx, st)
	})

	runners := map[domain.AgentKind]agent.Runner{
		domain.AgentClaude: &claude.Runner{Bin: cfg.ClaudeBin},
		domain.AgentPi:     &pi.Runner{Bin: cfg.PiBin},
		domain.AgentFake:   &fake.Runner{},
	}
	if cfg.FakeAgents {
		runners[domain.AgentClaude] = runners[domain.AgentFake]
		runners[domain.AgentPi] = runners[domain.AgentFake]
	}

	// ChatGPT accounts sign in and refresh here; runs only get their access
	// tokens (ADR 0017).
	cg := &chatgpt.Service{St: st, AuthURL: cfg.OpenAIAuthURL}

	// The header's CPU, RAM and disk readout: sampled once here, pushed to
	// every open device. The disk is read again after a cleanup freed space.
	bus := orchestrator.NewBus()
	sys := &sysstat.Sampler{Dir: cfg.DataDir, Log: log, Publish: func(s sysstat.Sample) {
		bus.Publish(orchestrator.Message{Type: "system", Data: s})
	}}

	host := &Host{St: st, GH: gh}
	mcp := mcpserver.New(host)
	added := newAddedMCP(cfg, st, log)
	opts := orchestrator.Options{
		Config: cfg, Store: st, GitHub: gh, Runners: runners, Notifier: notifier, Skills: sk, ChatGPT: cg, Log: log, Bus: bus,
		DiskFreed: sys.RefreshDisk,
		Register: func(ri orchestrator.RunInfo) (string, error) {
			// The agent may hand over any file in its project directory
			// (screenshots can land outside the ticket checkout).
			run := mcpserver.Run{ID: ri.RunID, TicketID: ri.TicketID, Stage: ri.Stage, Workdir: ri.Workdir, Root: ri.ProjectDir}
			if ri.Manager {
				// Read tools, plus propose_ticket in a conversation or notify in a
				// board check (ADR 0010).
				run.Manager, run.Tools = true, mcpserver.ManagerTools
				if ri.Stage == domain.StageCheck {
					run.Tools = mcpserver.CheckTools
				}
			}
			return mcp.Register(run)
		},
		Revoke:   mcp.Revoke,
		AddedMCP: added,
		CIPoll:   time.Duration(cfg.CIPollSeconds) * time.Second,
	}
	if cfg.Sandbox {
		opts.Sandbox = func(rw, ro []string, workdir string) func(argv, env []string) ([]string, []string) {
			return sandbox.Config{
				Bwrap: cfg.BwrapBin, ReadWrite: rw, Workdir: workdir,
				ReadOnly: append(append([]string{}, cfg.SandboxPaths...), ro...),
			}.Wrap()
		}
		bench.Sandbox = func(workdir string) func(argv, env []string) ([]string, []string) {
			return opts.Sandbox([]string{workdir}, nil, workdir)
		}
	}
	orch := orchestrator.New(opts)
	host.O = orch
	go loadPiImageModels(ctx, cfg, orch, log)
	go sys.Run(ctx)

	auth, err := loadAuth(ctx, st, cfg.LoginTokenFile)
	if err != nil {
		return err
	}
	log.Info("login token", "file", cfg.LoginTokenFile)

	srv := &api.Server{
		Auth: auth,
		Orch: orch, Store: st, GitHub: gh, Tokens: gh, Skills: sk, MCP: added, Bench: bench, Push: notifier, ChatGPT: cg, SPA: spa, Log: log, Version: version,
		OpenRouterConfigured: func() bool {
			k, err := config.ReadSecret(cfg.OpenRouterKeyFile)
			return err == nil && k != ""
		},
		RunTimeoutMinutes: func() int { return cfg.RunTimeoutMinutes },
		System:            sys.Latest,
	}

	servers := []*http.Server{
		{Addr: cfg.Listen, Handler: srv.Handler()},
		{Addr: cfg.MCPListen, Handler: mcpHandler(mcp, added)},
		{Addr: cfg.PreviewListen, Handler: http.HandlerFunc(orch.ServePreview)},
	}
	errc := make(chan error, len(servers)+1)
	for _, s := range servers {
		s.ReadHeaderTimeout = 10 * time.Second
		log.Info("listening", "addr", s.Addr)
		go func() {
			if err := s.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
				errc <- err
			}
		}()
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := orch.Run(runCtx); err != nil && !errors.Is(err, context.Canceled) {
			errc <- err
		}
	}()

	select {
	case err = <-errc:
	case <-ctx.Done():
	}
	cancel()
	<-done
	shutdown, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	for _, s := range servers {
		_ = s.Shutdown(shutdown)
	}
	return err
}

// loadAuth reads the login token, creating it on first start, and the
// session-signing secret.
func loadAuth(ctx context.Context, st *store.Store, tokenFile string) (*api.Auth, error) {
	tok, err := config.ReadSecret(tokenFile)
	if errors.Is(err, fs.ErrNotExist) {
		tok = randomHex(24)
		err = os.WriteFile(tokenFile, []byte(tok+"\n"), 0o600)
	}
	if err != nil {
		return nil, fmt.Errorf("login token: %w", err)
	}
	if tok == "" {
		return nil, fmt.Errorf("login token file %s is empty", tokenFile)
	}
	secret, found, err := st.Setting(ctx, "session_secret")
	if err != nil {
		return nil, err
	}
	if !found {
		secret = randomHex(32)
		if err := st.SetSetting(ctx, "session_secret", secret); err != nil {
			return nil, err
		}
	}
	return &api.Auth{Token: tok, Secret: []byte(secret), TokenFile: tokenFile}, nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// benchEnv gives a skill benchmark the first usable Claude account.
func benchEnv(ctx context.Context, st *store.Store) ([]string, error) {
	accounts, err := st.AccountsOf(ctx, domain.AccountClaude)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	for _, a := range accounts {
		if a.ExhaustedTill != nil && a.ExhaustedTill.After(now) {
			continue
		}
		tok, err := st.AccountToken(ctx, a.ID)
		if err != nil {
			return nil, err
		}
		return []string{"PATH=" + os.Getenv("PATH"), "CLAUDE_CODE_OAUTH_TOKEN=" + tok}, nil
	}
	return nil, errors.New("no Claude account is available; add one or wait for a usage reset")
}

// loadPiImageModels asks pi's offline model catalog, once, which pi models
// can look at images, in a sandbox without network when sandboxing is on.
// Until it answers (or when it fails) every pi model counts as unable to.
func loadPiImageModels(ctx context.Context, cfg config.Config, orch *orchestrator.Orchestrator, log *slog.Logger) {
	dir := cfg.Path("pi-catalog")
	_ = os.RemoveAll(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Warn("pi model catalog", "err", err)
		return
	}
	defer os.RemoveAll(dir)
	var wrap func(argv, env []string) ([]string, []string)
	if cfg.Sandbox {
		wrap = sandbox.Config{
			Bwrap: cfg.BwrapBin, Workdir: dir, ReadWrite: []string{dir},
			ReadOnly: cfg.SandboxPaths, NoNetwork: true,
		}.Wrap()
	}
	ms, err := pi.Runner{Bin: cfg.PiBin}.ImageModels(ctx, dir, wrap)
	if err != nil {
		log.Warn("pi model catalog; every pi model counts as unable to see images", "err", err)
		return
	}
	orch.SetPiImageModels(ms)
	log.Info("pi model catalog", "image_models", len(ms))
}

// newAddedMCP keeps the MCP servers added in Settings (ADR 0017). Each run
// starts its own copy of a local server in a sandbox of its own, which sees
// only the server's home under <dataDir>/mcp/ and the system paths: no
// ticket clone and no agent home.
func newAddedMCP(cfg config.Config, st *store.Store, log *slog.Logger) *addedmcp.Manager {
	configured := map[string]domain.ConfiguredMCPServer{}
	for name, s := range cfg.MCPServers {
		kind := domain.MCPCommand
		if s.URL != "" {
			kind = domain.MCPRemote
		}
		configured[name] = domain.ConfiguredMCPServer{Name: name, Kind: kind, Browser: slices.Contains(cfg.BrowserMCPServers, name)}
	}
	m := &addedmcp.Manager{St: st, Configured: configured, Dir: cfg.Path("mcp"), PATH: cfg.SandboxPATH, Log: log}
	if cfg.Sandbox {
		m.Wrap = func(home string) func(argv, env []string) ([]string, []string) {
			return sandbox.Config{Bwrap: cfg.BwrapBin, Workdir: home, ReadWrite: []string{home}, ReadOnly: cfg.SandboxPaths}.Wrap()
		}
	}
	return m
}

// mcpHandler serves the MCP listener: the added servers' relay under
// addedmcp.PathPrefix, the app's own MCP server everywhere else.
func mcpHandler(app http.Handler, added *addedmcp.Manager) http.Handler {
	mux := http.NewServeMux()
	mux.Handle(addedmcp.PathPrefix, added)
	mux.Handle("/", app)
	return mux
}
