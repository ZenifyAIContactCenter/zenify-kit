package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/infra"
)

func TestVisualCmd_Registered(t *testing.T) {
	root := NewRootCmd()
	var found bool
	for _, c := range root.Commands() {
		if c.Name() == "visual" {
			found = true
		}
	}
	if !found {
		t.Fatal("`visual` command not registered on root")
	}
}

func TestVisualCheck_MismatchIsFail(t *testing.T) {
	// Runner simulates docker exit≠0 (mismatch).
	repo := t.TempDir()
	snap := filepath.Join(repo, ".znf", "visual")
	if err := os.MkdirAll(snap, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(snap, "routes.json"), []byte("[]"), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := func(string, []string) error { return errors.New("exit status 1") }
	err := runVisualCheck(visualOpts{
		runner: runner, goos: "darwin", repo: repo, port: 3201, update: false,
		out: &bytes.Buffer{},
	})
	if err == nil {
		t.Fatal("mismatch should return an error")
	}
	if exitcode.Code(err) != exitcode.Fail {
		t.Errorf("mismatch should map to Fail(1), got code %d", exitcode.Code(err))
	}
	if !strings.Contains(err.Error(), "__diff__") {
		t.Errorf("error should point at the diff image, got %q", err.Error())
	}
}

func TestDockerPreflight(t *testing.T) {
	okLook := func(string) (string, error) { return "/usr/bin/docker", nil }
	// missing binary → BadArgs
	if err := dockerPreflight(func(string) (string, error) { return "", errors.New("not found") },
		func() error { return nil }); exitcode.Code(err) != exitcode.BadArgs {
		t.Errorf("missing docker → BadArgs, got %v", err)
	}
	// daemon down → BadArgs
	if err := dockerPreflight(okLook, func() error { return errors.New("cannot connect") }); exitcode.Code(err) != exitcode.BadArgs {
		t.Errorf("daemon down → BadArgs, got %v", err)
	}
	// all ok → nil
	if err := dockerPreflight(okLook, func() error { return nil }); err != nil {
		t.Errorf("docker ready → nil, got %v", err)
	}
}

// visualRepo makes a repo dir with the routes.json visual check requires.
func visualRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	snap := filepath.Join(repo, ".znf", "visual")
	if err := os.MkdirAll(snap, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(snap, "routes.json"), []byte("[]"), 0o644); err != nil {
		t.Fatal(err)
	}
	return repo
}

// envVisualHome gives a HOME whose infra state.json records domain.
func envVisualHome(t *testing.T, domain string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir := filepath.Join(home, ".zenify", "infra")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(`{"domain":"`+domain+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

func runVisualCmd(t *testing.T, args ...string) error {
	t.Helper()
	root := NewRootCmd()
	root.SetArgs(append([]string{"visual", "check"}, args...))
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	return root.Execute()
}

func TestVisualCheck_NeedsExactlyOneOfPortOrBaseURL(t *testing.T) {
	envVisualHome(t, "zenify.test")
	repo := visualRepo(t)
	for _, args := range [][]string{
		{"--repo", repo},
		{"--repo", repo, "--port", "3000", "--base-url", "https://web-x.zenify.test"},
	} {
		if err := runVisualCmd(t, args...); exitcode.Code(err) != exitcode.BadArgs {
			t.Errorf("%v: want BadArgs, got %v", args, err)
		}
	}
}

func TestVisualCheck_EnvBaseURLRunsWithDNS(t *testing.T) {
	envVisualHome(t, "zenify.test")
	repo := visualRepo(t)
	accounts := filepath.Join(t.TempDir(), "accounts.json")
	if err := os.WriteFile(accounts, []byte(`{"agent":{"domain":"d.test","email":"agent@d.test","password":"pw-from-file"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZNF_E2E_ACCOUNTS_FILE", accounts)
	var gotArgs []string
	var gotEmail string
	err := execVisualCheck(t.Context(), visualCheckInput{
		repo: repo, baseURL: "https://web-x.zenify.test", role: "agent", goos: "linux",
		preflight: func() error { return nil },
		newRunner: func(lookup func(string) string) func(string, []string) error {
			gotEmail = lookup("E2E_EMAIL")
			return func(_ string, args []string) error {
				gotArgs = args
				return nil
			}
		},
		out: &bytes.Buffer{},
	})
	if err != nil {
		t.Fatalf("execVisualCheck: %v", err)
	}
	joined := strings.Join(gotArgs, " ")
	for _, want := range []string{"--dns " + infra.ClusterDNSIP, "BASE_URL=https://web-x.zenify.test", "ZNF_IGNORE_HTTPS_ERRORS=1"} {
		if !strings.Contains(joined, want) {
			t.Errorf("runner args missing %q: %q", want, joined)
		}
	}
	if gotEmail != "agent@d.test" {
		t.Errorf("E2E_EMAIL = %q, want the accounts-file email", gotEmail)
	}
}

// rejectVisual runs execVisualCheck with a preflight and runner that fail the test if reached,
// so a BadArgs can only come from the origin check running first.
func rejectVisual(t *testing.T, baseURL string) error {
	t.Helper()
	return execVisualCheck(t.Context(), visualCheckInput{
		repo: visualRepo(t), baseURL: baseURL, goos: "linux",
		preflight: func() error { t.Errorf("%s: preflight reached before the origin check", baseURL); return nil },
		newRunner: func(func(string) string) func(string, []string) error {
			t.Errorf("%s: runner reached for a rejected origin", baseURL)
			return func(string, []string) error { return nil }
		},
		out: &bytes.Buffer{},
	})
}

func TestVisualCheck_BadOriginNeverReachesPreflightOrRunner(t *testing.T) {
	envVisualHome(t, "zenify.test")
	for _, u := range []string{"http://localhost:3000", "https://evil.example", "http://web-x.zenify.test"} {
		if err := rejectVisual(t, u); exitcode.Code(err) != exitcode.BadArgs {
			t.Errorf("--base-url %s: want BadArgs, got %v", u, err)
		}
	}
	err := rejectVisual(t, "http://localhost:3000")
	if err == nil || !strings.Contains(err.Error(), "--base-url must be a local env URL (https://*.zenify.test); for a host dev server use --port") {
		t.Errorf("loopback --base-url must point at --port, got %v", err)
	}
}

func TestVisualCheck_BaseURLWithoutLocalInfra(t *testing.T) {
	home := t.TempDir() // no ~/.zenify/infra/state.json
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	err := rejectVisual(t, "https://web-x.zenify.test")
	if exitcode.Code(err) != exitcode.BadArgs {
		t.Fatalf("want BadArgs, got %v", err)
	}
	if !strings.Contains(err.Error(), "no ~/.zenify/infra/state.json on this machine") || strings.Contains(err.Error(), "*.") {
		t.Errorf("message must say there is no local infra, got %q", err)
	}
}
