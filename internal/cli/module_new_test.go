package cli

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/modules"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/profiles"
)

func moduleNewGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...) //nolint:gosec // G204 -- test fixture, fixed argv
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// moduleNewRepo is an empty git repo: `module new` resolves the repo root through git.
func moduleNewRepo(t *testing.T) string {
	t.Helper()
	isolateGit(t)
	dir := t.TempDir()
	moduleNewGit(t, dir, "init", "-q", "-b", "main")
	return dir
}

func runModuleNewCmd(t *testing.T, repo string, args ...string) (string, error) {
	t.Helper()
	cmd := newModuleNewCmd()
	var out, errb bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errb)
	cmd.SetArgs(append([]string{"--repo", repo}, args...))
	err := cmd.Execute()
	return out.String() + errb.String(), err
}

func moduleNewWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestModuleNewScaffoldsAndRegistersAPythonModule(t *testing.T) {
	repo := moduleNewRepo(t)
	out, err := runModuleNewCmd(t, repo, "services/demo", "--lang", "python")
	if err != nil {
		t.Fatalf("module new: %v\n%s", err, out)
	}
	m, err := modules.Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	want := modules.Module{
		Name: "demo", Include: []string{"services/demo/**"}, Lang: "python", Profile: "python-strict",
		Runtime: "3.12", Lockfile: "services/demo/requirements.txt",
	}
	if len(m.Modules) != 1 || !reflect.DeepEqual(m.Modules[0], want) {
		t.Fatalf("manifest modules = %+v, want [%+v]", m.Modules, want)
	}
	for _, rel := range []string{
		"services/demo/AGENTS.md", "services/demo/requirements.txt", "services/demo/src/demo/greeting.py",
		"services/demo/tests/test_greeting.py", "services/demo/ruff.toml", "services/demo/pyrightconfig.json", "services/demo/pytest.ini",
	} {
		if _, err := os.Stat(filepath.Join(repo, rel)); err != nil {
			t.Errorf("missing %s: %v", rel, err)
		}
	}
	// The anti-tamper compare of `modules check` is a fresh render against these bytes.
	p, _ := profiles.Lookup("python-strict")
	fresh, err := profiles.Render(p, m.Modules[0])
	if err != nil {
		t.Fatal(err)
	}
	for rel, body := range fresh {
		got, err := os.ReadFile(filepath.Join(repo, rel))
		if err != nil || !bytes.Equal(got, body) {
			t.Errorf("%s on disk differs from a fresh render (err %v)", rel, err)
		}
	}
	agents, _ := os.ReadFile(filepath.Join(repo, "services/demo/AGENTS.md"))
	if len(agents) == 0 || len(agents) > modules.MaxDocBytes {
		t.Errorf("AGENTS.md is %d bytes", len(agents))
	}
}

func TestModuleNewKeepsExistingModules(t *testing.T) {
	repo := moduleNewRepo(t)
	moduleNewWriteFile(t, filepath.Join(repo, ".github/modules.json"), `{"version":1,"nonCode":["docs/**"],"modules":[{"name":"app","include":["app/**"],"lang":"python","profile":"python-ratchet","lockfile":"requirements.txt","commands":{"lint":"ruff check app"}}]}`)
	if out, err := runModuleNewCmd(t, repo, "tools/release", "--lang", "shell"); err != nil {
		t.Fatalf("module new: %v\n%s", err, out)
	}
	m, err := modules.Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Modules) != 2 || m.Modules[0].Name != "app" || m.Modules[0].Commands["lint"] != "ruff check app" || m.Modules[1].Name != "release" {
		t.Fatalf("modules = %+v", m.Modules)
	}
	if !reflect.DeepEqual(m.NonCode, []string{"docs/**"}) {
		t.Errorf("nonCode = %v", m.NonCode)
	}
	if m.Modules[1].Lockfile != "" || m.Modules[1].Runtime != "" {
		t.Errorf("a shell module has no lockfile or runtime: %+v", m.Modules[1])
	}
	info, err := os.Stat(filepath.Join(repo, "tools/release/src/greet.sh"))
	if err != nil || info.Mode()&0o111 == 0 {
		t.Errorf("greet.sh must be executable: %v %v", info, err)
	}
}

func TestModuleNewRefusals(t *testing.T) {
	repo := moduleNewRepo(t)
	moduleNewWriteFile(t, filepath.Join(repo, ".github/modules.json"), `{"version":1,"nonCode":[],"modules":[{"name":"app","include":["app/**"],"lang":"python","profile":"python-ratchet","lockfile":"requirements.txt","commands":{"lint":"x"}},{"name":"svc","include":["svc/sub/**"],"lang":"shell","profile":"shell-ratchet","commands":{"lint":"x"}}]}`)
	moduleNewWriteFile(t, filepath.Join(repo, "taken/file.txt"), "x")
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"no lang", []string{"x/a"}, "--lang is required"},
		{"unknown lang", []string{"x/a", "--lang", "rust"}, "no strict profile"},
		{"repo root", []string{".", "--lang", "python"}, "must be a directory inside the repo"},
		{"outside", []string{"../a", "--lang", "python"}, "must be a directory inside the repo"},
		{"glob chars", []string{"a*", "--lang", "python"}, "glob characters"},
		{"non-empty dir", []string{"taken", "--lang", "python"}, "already exists and is not empty"},
		{"inside a registered module", []string{"app/new", "--lang", "python"}, `claimed by module "app"`},
		{"swallows a registered module", []string{"svc", "--lang", "shell", "--name", "outer"}, `already lives under svc`},
		{"duplicate name", []string{"other/app", "--lang", "python"}, `module "app" is already registered`},
		{"bad name", []string{"x/Bad Dir", "--lang", "python"}, "must match"},
		{"go without a module path", []string{"x/g", "--lang", "go"}, "--go-module"},
	}
	for _, tc := range cases {
		out, err := runModuleNewCmd(t, repo, tc.args...)
		if err == nil || exitcode.Code(err) != exitcode.BadArgs || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v (code %d), want BadArgs containing %q\n%s", tc.name, err, exitcode.Code(err), tc.want, out)
		}
	}
	if _, err := os.Stat(filepath.Join(repo, "x")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused module new must write nothing, but x exists (%v)", err)
	}
	before, _ := os.ReadFile(filepath.Join(repo, ".github/modules.json"))
	if !strings.Contains(string(before), `"name":"app"`) {
		t.Errorf("a refused module new must not rewrite the manifest: %s", before)
	}
}

// fakeNpm puts an `npm` on PATH that either creates the lockfile or fails.
func fakeNpm(t *testing.T, script string) {
	t.Helper()
	bin := t.TempDir()
	moduleNewWriteFile(t, filepath.Join(bin, "npm"), "#!/bin/sh\n"+script+"\n")
	if err := os.Chmod(filepath.Join(bin, "npm"), 0o700); err != nil { //nolint:gosec // G302 -- a test stub that must be executable
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestModuleNewCreatesTheTypeScriptLockfile(t *testing.T) {
	fakeNpm(t, `echo '{"lockfileVersion":3}' > package-lock.json`)
	repo := moduleNewRepo(t)
	out, err := runModuleNewCmd(t, repo, "web/api", "--lang", "typescript")
	if err != nil {
		t.Fatalf("module new: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(repo, "web/api/package-lock.json")); err != nil {
		t.Errorf("lockfile missing: %v", err)
	}
	m, _ := modules.Load(repo)
	if m.Modules[0].Lockfile != "web/api/package-lock.json" || m.Modules[0].Runtime != "24" {
		t.Errorf("module = %+v", m.Modules[0])
	}
}

func TestModuleNewReportsALockfileFailureWithTheFix(t *testing.T) {
	fakeNpm(t, `echo boom >&2; exit 1`)
	repo := moduleNewRepo(t)
	_, err := runModuleNewCmd(t, repo, "web/api", "--lang", "typescript")
	if err == nil || exitcode.Code(err) != exitcode.Fail {
		t.Fatalf("err = %v, want exit 1", err)
	}
	for _, want := range []string{"lockfile is not", "npm install --package-lock-only", "web/api", "zenify modules check"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q: %v", want, err)
		}
	}
	if _, statErr := os.Stat(filepath.Join(repo, "web/api/package.json")); statErr != nil {
		t.Errorf("the written module must stay so the fix is one command: %v", statErr)
	}
}

func TestModuleNewGoModulePathDefaultsToTheGitHubOrigin(t *testing.T) {
	repo := moduleNewRepo(t)
	moduleNewGit(t, repo, "remote", "add", "origin", "git@github.com:acme/repo.git")
	if out, err := runModuleNewCmd(t, repo, "svc/ledger", "--lang", "go"); err != nil {
		t.Fatalf("module new: %v\n%s", err, out)
	}
	gomod, _ := os.ReadFile(filepath.Join(repo, "svc/ledger/go.mod"))
	if !strings.HasPrefix(string(gomod), "module github.com/acme/repo/svc/ledger\n") {
		t.Errorf("go.mod = %q", gomod)
	}
}

func TestModuleNewGoUsesTheGivenModulePath(t *testing.T) {
	repo := moduleNewRepo(t)
	if out, err := runModuleNewCmd(t, repo, "svc/ledger", "--lang", "go", "--go-module", "github.com/acme/repo/svc/ledger"); err != nil {
		t.Fatalf("module new: %v\n%s", err, out)
	}
	gomod, _ := os.ReadFile(filepath.Join(repo, "svc/ledger/go.mod"))
	if string(gomod) != "module github.com/acme/repo/svc/ledger\n\ngo 1.27\n" {
		t.Errorf("go.mod = %q", gomod)
	}
	m, _ := modules.Load(repo)
	if m.Modules[0].Lockfile != "svc/ledger/go.sum" {
		t.Errorf("lockfile = %q", m.Modules[0].Lockfile)
	}
}
