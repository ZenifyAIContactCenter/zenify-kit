package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
)

func TestInfraContext_SetPrintAndRefuse(t *testing.T) {
	d, _, _ := fakeInfra(t, true)
	home, _ := d.home()
	out, _, err := runInfra(d, "context")
	if err != nil || out != "local\n" {
		t.Fatalf("no file: out = %q, err = %v", out, err)
	}
	if _, _, err := runInfra(d, "context", "staging"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(home, ".zenify", infraContextFile))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("context file: %v, %v", fi, err)
	}
	if out, _, err := runInfra(d, "context"); err != nil || out != "staging\n" {
		t.Fatalf("out = %q, err = %v", out, err)
	}
	if _, _, err := runInfra(d, "context", "prd"); exitcode.Code(err) != exitcode.BadArgs {
		t.Fatalf("prd: err = %v", err)
	}
}

func TestInfraContext_UnknownFileValueNamesTheFile(t *testing.T) {
	f := newStgFixture(t)
	path := filepath.Join(f.home, ".zenify", infraContextFile)
	if err := os.WriteFile(path, []byte("prd\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := runInfra(f.d, "env", "ls", "--app", "x")
	if err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("err = %v", err)
	}
}

// With context staging, --local still runs the devbox flow; no flag runs staging.
func TestInfraContext_FlagWinsOverContext(t *testing.T) {
	f := newStgFixture(t)
	local, c := envVarsInfra(t)
	f.d.runner, f.d.spec = local.runner, local.spec
	if _, _, err := runInfra(f.d, "env", "ls", "--local", "--app", "contact-center-be", "--slug", "x"); err != nil {
		t.Fatal(err)
	}
	if *f.forwards != 0 || !c.has("bao kv get") {
		t.Fatalf("--local did not run the local flow: forwards = %d, calls = %v", *f.forwards, c.calls)
	}
	if _, _, err := runInfra(f.d, "env", "ls", "--app", "x"); err != nil {
		t.Fatal(err)
	}
	if *f.forwards != 1 {
		t.Errorf("no flag did not run the staging flow")
	}
	if _, _, err := runInfra(f.d, "env", "ls", "--local", "--stg", "--app", "x"); exitcode.Code(err) != exitcode.BadArgs {
		t.Errorf("--local --stg: err = %v", err)
	}
}

// Without a context file, no flag means the devbox (no --local needed any more).
func TestInfraContext_NoFileMeansLocal(t *testing.T) {
	d, c := envVarsInfra(t)
	if _, _, err := runInfra(d, "env", "ls", "--app", "contact-center-be", "--slug", "x"); err != nil {
		t.Fatal(err)
	}
	if !c.has("bao kv get") {
		t.Fatalf("local flow not run: %v", c.calls)
	}
}

func TestInfraContext_FlagsOfTheOtherTarget(t *testing.T) {
	d, _ := envVarsInfra(t)
	_, _, err := runInfra(d, "env", "set", "--app", "contact-center-be", "--slug", "x", "--yes", "A=1")
	if exitcode.Code(err) != exitcode.BadArgs || !strings.Contains(err.Error(), "--yes needs the staging context") {
		t.Errorf("local --yes: err = %v", err)
	}
	_, _, err = runInfra(d, "logs", "be", "--local", "--kubeconfig", "/k")
	if exitcode.Code(err) != exitcode.BadArgs || !strings.Contains(err.Error(), "--kubeconfig needs the staging context") {
		t.Errorf("local logs --kubeconfig: err = %v", err)
	}
	f := newStgFixture(t)
	_, _, err = runInfra(f.d, "env", "ls", "--app", "x", "--slug", "s")
	if exitcode.Code(err) != exitcode.BadArgs || !strings.Contains(err.Error(), "--slug is local only") {
		t.Errorf("staging --slug: err = %v", err)
	}
}

// Other infra commands never read the context.
func TestInfraContext_OtherCommandsIgnoreIt(t *testing.T) {
	tf := newTargetFixture(t)
	before, _, err := runInfra(tf.d, "target", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := runInfra(tf.d, "context", "staging"); err != nil {
		t.Fatal(err)
	}
	after, _, err := runInfra(tf.d, "target", "--json")
	if err != nil || after != before {
		t.Errorf("target --json changed with the context: %q -> %q (%v)", before, after, err)
	}
	if _, _, err := runInfra(tf.d, "up"); err == nil || !strings.Contains(err.Error(), "want --local or --remote") {
		t.Errorf("up: err = %v", err)
	}
}
