package agentseat

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/gitx"
)

// The script must hand claude each flag as one word and the prompt, read from its file, as the last word.
func TestLaunchScriptRunsClaudeWithPromptLast(t *testing.T) {
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args")
	stub := "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n' \"$a\" >> " + shQuote(argsFile) + "; done\nprintf 'ENV %s %s\\n' \"$ZNF_OUT\" \"$ZNF_TASK_ID\" >> " + shQuote(argsFile) + "\n"
	bin := filepath.Join(dir, "bin")
	_ = os.MkdirAll(bin, 0o755)
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(stub), 0o755); err != nil { //nolint:gosec // test stub
		t.Fatal(err)
	}
	prompt := filepath.Join(dir, "prompt with space.txt")
	body := "/znf:fix ZEN-1\n\"quoted\" $(touch pwned) 'x'\n"
	_ = os.WriteFile(prompt, []byte(body), 0o600)
	spec := LaunchSpec{
		Name: "zenie-x", Dir: dir, PromptFile: prompt, ScriptPath: filepath.Join(dir, "run.sh"),
		Args: []string{"--remote-control", "--settings", filepath.Join(dir, "set tings.json")},
		Env:  map[string]string{"ZNF_OUT": "/o ut/it's", "ZNF_TASK_ID": "r1"},
	}
	script := LaunchScript(spec)
	_ = os.WriteFile(spec.ScriptPath, []byte(script), 0o700) //nolint:gosec // test
	cmd := exec.Command("sh", spec.ScriptPath)
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s\n%s", err, out, script)
	}
	b, _ := os.ReadFile(argsFile)
	want := "--remote-control\n--settings\n" + filepath.Join(dir, "set tings.json") + "\n" + strings.TrimRight(body, "\n") + "\nENV /o ut/it's r1\n"
	if string(b) != want {
		t.Fatalf("claude got:\n%q\nwant:\n%q", b, want)
	}
	if _, err := os.Stat(filepath.Join(dir, "pwned")); err == nil {
		t.Fatal("the prompt was executed")
	}
}

func TestTmuxRunnerCommands(t *testing.T) {
	var got [][]string
	r := TmuxRunner{Run: func(a ...string) ([]byte, error) { got = append(got, a); return nil, nil }}
	dir := t.TempDir()
	s, err := r.Start(LaunchSpec{Name: "zenie-r1", Dir: "/w/t", PromptFile: "/p", ScriptPath: filepath.Join(dir, "run.sh")})
	if err != nil || s.Name != "zenie-r1" {
		t.Fatal(s, err)
	}
	_ = r.Inject(s, "-x\nmore")
	_ = r.Alive(s)
	r.Kill(s)
	want := []string{
		"new-session -d -s zenie-r1 -c /w/t " + filepath.Join(dir, "run.sh"),
		"send-keys -t zenie-r1 -l -- -x\nmore",
		"send-keys -t zenie-r1 Enter",
		"has-session -t =zenie-r1",
		"kill-session -t =zenie-r1",
	}
	if len(got) != len(want) {
		t.Fatalf("got %q", got)
	}
	for i := range want {
		if strings.Join(got[i], " ") != want[i] {
			t.Errorf("call %d = %q, want %q", i, strings.Join(got[i], " "), want[i])
		}
	}
}

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=t@t", "-c", "user.name=t", "-c", "protocol.file.allow=always"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// Real git: a new branch off origin/<ref>, and an existing origin branch checked out tracking.
func TestAddWorktreeAgainstRealGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	root := t.TempDir()
	origin := filepath.Join(root, "origin.git")
	gitRun(t, root, "init", "-q", "--bare", "-b", "staging", origin)
	repo := filepath.Join(root, "repo")
	gitRun(t, root, "clone", "-q", origin, repo)
	_ = os.WriteFile(filepath.Join(repo, "a"), []byte("1"), 0o600)
	gitRun(t, repo, "add", "a")
	gitRun(t, repo, "commit", "-q", "-m", "init")
	gitRun(t, repo, "push", "-q", "origin", "staging")
	gitRun(t, repo, "push", "-q", "origin", "staging:me/fix/zen-1-x")
	d := NewDaemon(Config{Home: root, Workspace: root, Git: gitx.ExecRunner()})
	wt1 := filepath.Join(root, "worktrees", "repo-zen-1-aaaa")
	if err := d.addWorktree(repo, wt1, "me/fix/zen-9-new", "staging"); err != nil {
		t.Fatal(err)
	}
	wt2 := filepath.Join(root, "worktrees", "repo-zen-1-bbbb")
	if err := d.addWorktree(repo, wt2, "me/fix/zen-1-x", "staging"); err != nil {
		t.Fatal(err)
	}
	for wt, br := range map[string]string{wt1: "me/fix/zen-9-new", wt2: "me/fix/zen-1-x"} {
		out, err := exec.Command("git", "-C", wt, "rev-parse", "--abbrev-ref", "HEAD").Output() //nolint:gosec // test
		if err != nil || strings.TrimSpace(string(out)) != br {
			t.Errorf("%s on %q (%v), want %s", wt, out, err, br)
		}
	}
	up, _ := exec.Command("git", "-C", wt2, "rev-parse", "--abbrev-ref", "@{u}").Output() //nolint:gosec // test
	if strings.TrimSpace(string(up)) != "origin/me/fix/zen-1-x" {
		t.Errorf("upstream = %q", up)
	}
	cd, err := d.cfg.Git.Run(wt1, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil || !strings.HasSuffix(strings.TrimSpace(string(cd)), "/repo/.git") {
		t.Errorf("common dir = %q %v", cd, err)
	}
}

// A HOME with a space and a `$` must not split or expand the script path the session runs.
func TestStartSurvivesAScriptPathWithSpacesAndDollar(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "my home $X")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	marker := filepath.Join(dir, "ran")
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0o755); err != nil { //nolint:gosec // test script
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	prompt := filepath.Join(dir, "prompt.txt")
	if err := os.WriteFile(prompt, []byte("p"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := TmuxRunner{Run: func(a ...string) ([]byte, error) {
		// tmux hands a single shell-command argument to `sh -c`.
		out, err := exec.Command("sh", "-c", a[len(a)-1]).CombinedOutput() //nolint:gosec // test
		if err != nil {
			err = fmt.Errorf("%w: %s", err, out)
		}
		return out, err
	}}
	if _, err := r.Start(LaunchSpec{Name: "zenie-r1", Dir: dir, PromptFile: prompt, ScriptPath: filepath.Join(dir, "run.sh")}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("the script did not run: %v", err)
	}
}
