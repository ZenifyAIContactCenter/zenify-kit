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
	if !reflect.DeepEqual(m.NonCode, []string{"docs/**", "tools/release/AGENTS.md"}) {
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
	before := moduleNewTree(t, repo)
	for _, tc := range cases {
		out, err := runModuleNewCmd(t, repo, tc.args...)
		if err == nil || exitcode.Code(err) != exitcode.BadArgs || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v (code %d), want BadArgs containing %q\n%s", tc.name, err, exitcode.Code(err), tc.want, out)
		}
	}
	if after := moduleNewTree(t, repo); !reflect.DeepEqual(before, after) {
		t.Errorf("a refused module new must write nothing:\nbefore %v\nafter  %v", before, after)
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

func runModulesCheck(t *testing.T, repo string) (string, error) {
	t.Helper()
	cmd := newModulesCheckCmd()
	var out, errb bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errb)
	cmd.SetArgs([]string{"--repo", repo})
	err := cmd.Execute()
	return out.String() + errb.String(), err
}

// The scaffold must pass the repo's own check once it is tracked: AGENTS.md,
// package.json and go.mod are files `modules check` cannot classify, so `module new`
// has to register them as non-code.
func TestModuleNewOutputPassesModulesCheckForEveryLanguage(t *testing.T) {
	for _, lang := range []string{"python", "typescript", "go", "shell"} {
		t.Run(lang, func(t *testing.T) {
			fakeNpm(t, `echo '{"lockfileVersion":3}' > package-lock.json`)
			repo := moduleNewRepo(t)
			args := []string{"services/demo", "--lang", lang}
			if lang == "go" {
				args = append(args, "--go-module", "github.com/acme/repo/services/demo")
			}
			if out, err := runModuleNewCmd(t, repo, args...); err != nil {
				t.Fatalf("module new: %v\n%s", err, out)
			}
			moduleNewGit(t, repo, "add", "-A")
			if out, err := runModulesCheck(t, repo); err != nil {
				t.Fatalf("modules check on a fresh module: %v\n%s", err, out)
			}
		})
	}
}

func TestModuleNewRefusesAFileInTheWay(t *testing.T) {
	repo := moduleNewRepo(t)
	moduleNewWriteFile(t, filepath.Join(repo, "blocked"), "x")
	for _, arg := range []string{"blocked", "blocked/sub"} {
		_, err := runModuleNewCmd(t, repo, arg, "--lang", "python")
		if err == nil || exitcode.Code(err) != exitcode.BadArgs || !strings.Contains(err.Error(), "cannot be used as a module directory") {
			t.Errorf("%s: err = %v (code %d), want BadArgs naming the file in the way", arg, err, exitcode.Code(err))
		}
	}
}

func TestModuleNewRefusesNamesAndRuntimesThatBreakTheScaffold(t *testing.T) {
	repo := moduleNewRepo(t)
	cases := [][]string{
		{"svc/os", "--lang", "python"},
		{"svc/class", "--lang", "python"},
		{"svc/func", "--lang", "go", "--go-module", "github.com/acme/repo/svc/func"},
		{"svc/ok", "--lang", "python", "--runtime", "24"},
		{"svc/ok", "--lang", "typescript", "--runtime", `24"; x`},
		{"svc/ok", "--lang", "shell", "--runtime", "5"},
		{"svc/ok", "--lang", "go", "--go-module", "github.com/acme//repo"},
	}
	for _, args := range cases {
		_, err := runModuleNewCmd(t, repo, args...)
		if err == nil || exitcode.Code(err) != exitcode.BadArgs {
			t.Errorf("%v: err = %v (code %d), want BadArgs", args, err, exitcode.Code(err))
		}
	}
	if _, err := os.Stat(filepath.Join(repo, "svc")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused module new must write nothing: %v", err)
	}
}

func TestModuleNewReportsAMissingLockfileEvenWhenNpmSucceeds(t *testing.T) {
	fakeNpm(t, "exit 0")
	repo := moduleNewRepo(t)
	_, err := runModuleNewCmd(t, repo, "web/api", "--lang", "typescript")
	if err == nil || exitcode.Code(err) != exitcode.Fail || !strings.Contains(err.Error(), "was not created") {
		t.Fatalf("err = %v, want exit 1 saying the lockfile was not created", err)
	}
}

func TestModuleNewRemovesWhatItWroteWhenTheManifestCannotBeWritten(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a read-only directory does not stop root")
	}
	repo := moduleNewRepo(t)
	gh := filepath.Join(repo, ".github")
	if err := os.Mkdir(gh, 0o500); err != nil { //nolint:gosec // G301 -- read-only on purpose: the manifest write must fail
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(gh, 0o700) }) //nolint:gosec // G302 -- restore so the temp dir can be removed
	_, err := runModuleNewCmd(t, repo, "svc/demo", "--lang", "shell")
	if err == nil || !strings.Contains(err.Error(), "were removed") {
		t.Fatalf("err = %v, want the failure with a note that the written files were removed", err)
	}
	if _, statErr := os.Stat(filepath.Join(repo, "svc")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("a failed module new must not leave the module directory: %v", statErr)
	}
}

func TestModuleNewResolvesTheRepoFromASubdirectory(t *testing.T) {
	repo := moduleNewRepo(t)
	sub := filepath.Join(repo, "docs")
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	if out, err := runModuleNewCmd(t, sub, "tools/x", "--lang", "shell"); err != nil {
		t.Fatalf("module new: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(repo, "tools/x/src/greet.sh")); err != nil {
		t.Errorf("<path> is relative to the git root, not to --repo: %v", err)
	}
}

func TestDefaultGoModuleOnlyTrustsAGitHubHost(t *testing.T) {
	cases := map[string]string{
		"git@github.com:acme/repo.git":                    "github.com/acme/repo/svc/x",
		"https://github.com/acme/repo":                    "github.com/acme/repo/svc/x",
		"https://github.com/acme/repo.git":                "github.com/acme/repo/svc/x",
		"ssh://git@github.com/acme/repo.git":              "github.com/acme/repo/svc/x",
		"https://gitlab.com/acme/github.com-repo.git":     "",
		"git@gitlab.com:acme/github.com.git":              "",
		"https://github.com.evil.example/acme/repo.git":   "",
		"https://example.com/github.com/acme/repo":        "",
		"/srv/git/github.com/acme/repo.git":               "",
		"git@github.com:acme/repo/extra/segments.git":     "",
		"https://user@github.com/acme/repo.git":           "github.com/acme/repo/svc/x",
		"https://x-access-token:tok@github.com/acme/repo": "github.com/acme/repo/svc/x",
		"https://user@evil.example/github.com/acme/repo":  "",
	}
	for remote, want := range cases {
		repo := moduleNewRepo(t)
		moduleNewGit(t, repo, "remote", "add", "origin", remote)
		if got := defaultGoModule(repo, "svc/x"); got != want {
			t.Errorf("defaultGoModule(origin=%q) = %q, want %q", remote, got, want)
		}
	}
	if got := defaultGoModule(moduleNewRepo(t), "svc/x"); got != "" {
		t.Errorf("no origin: got %q, want empty", got)
	}
}

// moduleNewTree lists every path below repo except .git, with file contents, to compare before and after.
func moduleNewTree(t *testing.T, repo string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(repo, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(repo, p)
		if rel == ".git" || strings.HasPrefix(rel, ".git"+string(os.PathSeparator)) {
			return filepath.SkipDir
		}
		if d.IsDir() {
			out[rel+"/"] = ""
			return nil
		}
		b, err := os.ReadFile(p) //nolint:gosec // G304 -- a path of the test's own temp repo
		out[rel] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestModuleNewRefusesAPathThroughASymlink(t *testing.T) {
	repo := moduleNewRepo(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(repo, "link")); err != nil {
		t.Fatal(err)
	}
	// Relative, the symlink is named; absolute, the path resolves outside the repo.
	for arg, want := range map[string]string{"link/x": "symlink", filepath.Join(repo, "link", "x"): "outside"} {
		_, err := runModuleNewCmd(t, repo, arg, "--lang", "shell")
		if err == nil || exitcode.Code(err) != exitcode.BadArgs || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v (code %d), want BadArgs containing %q", arg, err, exitcode.Code(err), want)
		}
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Errorf("nothing may be written outside the repo: %v %v", entries, err)
	}
}

func readOnlyGitHubDir(t *testing.T, repo string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("a read-only directory does not stop root")
	}
	gh := filepath.Join(repo, ".github")
	if err := os.MkdirAll(gh, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(gh, 0o500); err != nil { //nolint:gosec // G302 -- read-only on purpose: the manifest write must fail
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(gh, 0o700) }) //nolint:gosec // G302 -- restore so the temp dir can be removed
}

// The directories `module new` creates are removed whole; what was already there is not touched.
func TestModuleNewRollbackKeepsWhatWasAlreadyThere(t *testing.T) {
	repo := moduleNewRepo(t)
	moduleNewWriteFile(t, filepath.Join(repo, "svc/other/keep.txt"), "mine")
	readOnlyGitHubDir(t, repo)
	if _, err := runModuleNewCmd(t, repo, "svc/demo", "--lang", "shell"); err == nil || !strings.Contains(err.Error(), "were removed") {
		t.Fatalf("the manifest write must fail in a read-only .github and report the rollback, got %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(repo, "svc/other/keep.txt")); err != nil || string(b) != "mine" {
		t.Errorf("a sibling directory must survive the rollback: %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(repo, "svc/demo")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the module directory must be removed: %v", err)
	}
}

// An empty directory the user made stays; the files written into it are removed.
func TestModuleNewRollbackIntoAnExistingEmptyDirectory(t *testing.T) {
	repo := moduleNewRepo(t)
	if err := os.MkdirAll(filepath.Join(repo, "svc/demo"), 0o750); err != nil {
		t.Fatal(err)
	}
	readOnlyGitHubDir(t, repo)
	_, err := runModuleNewCmd(t, repo, "svc/demo", "--lang", "python")
	if err == nil || !strings.Contains(err.Error(), "were removed") {
		t.Fatalf("err = %v, want the failure with a note that the written files were removed", err)
	}
	entries, rerr := os.ReadDir(filepath.Join(repo, "svc/demo"))
	if rerr != nil || len(entries) != 0 {
		t.Errorf("the existing directory must be back to empty: %v %v", entries, rerr)
	}
}

// The manifest is replaced atomically: a failed write leaves the old one as it was.
func TestModuleNewLeavesTheManifestUntouchedWhenItCannotBeReplaced(t *testing.T) {
	repo := moduleNewRepo(t)
	const manifest = `{"version":1,"nonCode":[],"modules":[]}`
	moduleNewWriteFile(t, filepath.Join(repo, ".github/modules.json"), manifest)
	readOnlyGitHubDir(t, repo)
	if _, err := runModuleNewCmd(t, repo, "svc/demo", "--lang", "shell"); err == nil {
		t.Fatal("replacing the manifest in a read-only .github must fail")
	}
	if b, _ := os.ReadFile(filepath.Join(repo, ".github/modules.json")); string(b) != manifest {
		t.Errorf("the manifest must be untouched, got %q", b)
	}
	if entries, _ := os.ReadDir(filepath.Join(repo, ".github")); len(entries) != 1 {
		t.Errorf("no temp file may be left in .github: %v", entries)
	}
}

func TestModuleNewDoesNotDuplicateANonCodeGlobThatAlreadyCoversTheFile(t *testing.T) {
	repo := moduleNewRepo(t)
	moduleNewWriteFile(t, filepath.Join(repo, ".github/modules.json"), `{"version":1,"nonCode":["tools/**/AGENTS.md"],"modules":[]}`)
	if out, err := runModuleNewCmd(t, repo, "tools/release", "--lang", "shell"); err != nil {
		t.Fatalf("module new: %v\n%s", err, out)
	}
	m, err := modules.Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m.NonCode, []string{"tools/**/AGENTS.md"}) {
		t.Errorf("nonCode = %v, want the existing glob only", m.NonCode)
	}
}

func TestModuleNewRefusesADanglingSymlink(t *testing.T) {
	repo := moduleNewRepo(t)
	if err := os.Symlink(filepath.Join(t.TempDir(), "missing"), filepath.Join(repo, "link")); err != nil {
		t.Fatal(err)
	}
	_, err := runModuleNewCmd(t, repo, "link/x", "--lang", "shell")
	if err == nil || exitcode.Code(err) != exitcode.BadArgs || !strings.Contains(err.Error(), "cannot be resolved") {
		t.Errorf("err = %v (code %d), want BadArgs saying the path cannot be resolved", err, exitcode.Code(err))
	}
}

// modules.Load refuses a symlinked manifest, so `module new` writes nothing and never replaces the link.
func TestModuleNewRefusesASymlinkedManifest(t *testing.T) {
	repo := moduleNewRepo(t)
	moduleNewWriteFile(t, filepath.Join(repo, "tools/real-modules.json"), `{"version":1,"nonCode":[],"modules":[]}`)
	if err := os.MkdirAll(filepath.Join(repo, ".github"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../tools/real-modules.json", filepath.Join(repo, ".github/modules.json")); err != nil {
		t.Fatal(err)
	}
	_, err := runModuleNewCmd(t, repo, "svc/demo", "--lang", "shell")
	if err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("err = %v, want a refusal naming the symlink", err)
	}
	if fi, lerr := os.Lstat(filepath.Join(repo, ".github/modules.json")); lerr != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the symlink must stay a symlink: %v %v", fi, lerr)
	}
	if _, serr := os.Stat(filepath.Join(repo, "svc/demo")); !errors.Is(serr, os.ErrNotExist) {
		t.Errorf("the module directory must be removed: %v", serr)
	}
}

// A directory the command made half-way (MkdirAll failed after creating its parent) is walked past
// by the rollback instead of stopping it, so the parent does not stay behind.
func TestModuleNewRollbackWalksPastADirectoryThatNeverGotCreated(t *testing.T) {
	repo := moduleNewRepo(t)
	root := filepath.Join(repo, "svc/demo")
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o750); err != nil {
		t.Fatal(err)
	}
	rb := &moduleNewRollback{repo: repo, rel: "svc/demo"}
	rb.written = []string{filepath.Join(root, "src", "demo", "x.txt")} // src/demo was never created
	if err := rb.undo(errors.New("boom")); err == nil || !strings.Contains(err.Error(), "were removed") {
		t.Fatalf("undo = %v", err)
	}
	if entries, rerr := os.ReadDir(root); rerr != nil || len(entries) != 0 {
		t.Errorf("the parent the command created must go too: %v %v", entries, rerr)
	}
}

// A .github that is a symlink would send the manifest write outside the repo: refused before anything is written.
func TestModuleNewRefusesASymlinkedGitHubDirectory(t *testing.T) {
	repo := moduleNewRepo(t)
	outside := t.TempDir()
	moduleNewWriteFile(t, filepath.Join(outside, "modules.json"), `{"version":1,"nonCode":[],"modules":[]}`)
	if err := os.Symlink(outside, filepath.Join(repo, ".github")); err != nil {
		t.Fatal(err)
	}
	_, err := runModuleNewCmd(t, repo, "svc/demo", "--lang", "shell")
	if err == nil || exitcode.Code(err) != exitcode.BadArgs || !strings.Contains(err.Error(), ".github") {
		t.Fatalf("err = %v (code %d), want BadArgs naming .github", err, exitcode.Code(err))
	}
	if b, _ := os.ReadFile(filepath.Join(outside, "modules.json")); string(b) != `{"version":1,"nonCode":[],"modules":[]}` {
		t.Errorf("the file behind the symlink must not change: %q", b)
	}
	if _, serr := os.Stat(filepath.Join(repo, "svc")); !errors.Is(serr, os.ErrNotExist) {
		t.Errorf("nothing may be written: %v", serr)
	}
}

// The rollback removes what this command wrote, never a directory another process filled.
func TestModuleNewRollbackKeepsADirectoryAnotherProcessFilled(t *testing.T) {
	repo := moduleNewRepo(t)
	moduleNewWriteFile(t, filepath.Join(repo, "svc/a/x.txt"), "ours")
	moduleNewWriteFile(t, filepath.Join(repo, "svc/b/y.txt"), "someone else's module")
	rb := &moduleNewRollback{repo: repo, rel: "svc/a", top: "svc", written: []string{filepath.Join(repo, "svc/a/x.txt")}}
	if err := rb.undo(errors.New("boom")); err == nil || !strings.Contains(err.Error(), "were removed") {
		t.Fatalf("undo = %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, "svc/a")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("our directory must go: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(repo, "svc/b/y.txt")); err != nil || string(b) != "someone else's module" {
		t.Errorf("the other module must survive: %q %v", b, err)
	}
}

// A manifest another command replaced while the scaffold was being written is not overwritten.
func TestModuleNewDoesNotOverwriteAManifestThatChangedMeanwhile(t *testing.T) {
	repo := moduleNewRepo(t)
	const first = `{"version":1,"nonCode":[],"modules":[]}`
	const second = `{"version":1,"nonCode":["a/**"],"modules":[]}`
	moduleNewWriteFile(t, filepath.Join(repo, ".github/modules.json"), first)
	rb := newModuleNewRollback(repo, "svc/demo")
	moduleNewWriteFile(t, filepath.Join(repo, ".github/modules.json"), second)
	if err := rb.writeManifest([]byte(`{"version":1,"nonCode":[],"modules":[{}]}`)); err == nil || !strings.Contains(err.Error(), "changed while") {
		t.Fatalf("err = %v, want the refusal that names the concurrent change", err)
	}
	if b, _ := os.ReadFile(filepath.Join(repo, ".github/modules.json")); string(b) != second {
		t.Errorf("the other command's manifest must stay: %q", b)
	}
	// Absent at the start and present at the end is the same race.
	repo2 := moduleNewRepo(t)
	rb2 := newModuleNewRollback(repo2, "svc/demo")
	moduleNewWriteFile(t, filepath.Join(repo2, ".github/modules.json"), second)
	if err := rb2.writeManifest([]byte(first)); err == nil || !strings.Contains(err.Error(), "changed while") {
		t.Fatalf("err = %v, want the refusal for a manifest that appeared meanwhile", err)
	}
}
