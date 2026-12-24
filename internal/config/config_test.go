package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSandboxDefaultsOn(t *testing.T) {
	dir := t.TempDir()
	write := func(body string) string {
		p := filepath.Join(dir, "c.json")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	c, err := Load(write(`{"sandboxEnv":"/nix/store/x-env"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !c.Sandbox {
		t.Fatal("sandbox must default to on when the key is absent")
	}
	if c.SandboxPATH != "/nix/store/x-env/bin" {
		t.Fatalf("SandboxPATH = %q", c.SandboxPATH)
	}
	c, _ = Load(write(`{"sandbox":false}`))
	if c.Sandbox {
		t.Fatal("explicit false must disable the sandbox")
	}
}

func TestMaxParallelRunsDefaultsToFive(t *testing.T) {
	dir := t.TempDir()
	for _, body := range []string{`{}`, `{"maxParallelRuns":0}`} {
		p := filepath.Join(dir, "c.json")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := Load(p)
		if err != nil {
			t.Fatal(err)
		}
		if c.MaxParallelRuns != 5 {
			t.Fatalf("%s: MaxParallelRuns = %d, want 5", body, c.MaxParallelRuns)
		}
	}
	if c := Default(); c.MaxParallelRuns != 5 {
		t.Fatalf("Default().MaxParallelRuns = %d, want 5", c.MaxParallelRuns)
	}
}

// A server that sets no data folder keeps its data under the app's name.
func TestDataDirDefaultsToTheAppsName(t *testing.T) {
	c := Default()
	if c.DataDir != "/var/lib/sprintmind" || c.LoginTokenFile != "/var/lib/sprintmind/login-token" {
		t.Fatalf("DataDir = %q, LoginTokenFile = %q", c.DataDir, c.LoginTokenFile)
	}
}
