package agentseat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func hook(tool, key, path, cwd string) *strings.Reader {
	return strings.NewReader(`{"tool_name":"` + tool + `","cwd":"` + cwd + `","tool_input":{"` + key + `":"` + path + `"}}`)
}

func TestGuard(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	wt := filepath.Join(root, "wt")
	wt2 := filepath.Join(root, "wt2")
	outside := filepath.Join(root, "outside")
	for _, d := range []string{wt, wt2, outside, filepath.Join(wt, "sub")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(wt, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "ghost"), filepath.Join(wt, "dangling")); err != nil {
		t.Fatal(err)
	}
	allowed := []string{wt}
	cases := []struct {
		name  string
		in    *strings.Reader
		block bool
	}{
		{"inside new file", hook("Write", "file_path", filepath.Join(wt, "sub", "new.go"), wt), false},
		{"inside deep nonexistent", hook("Edit", "file_path", filepath.Join(wt, "a", "b", "c.go"), wt), false},
		{"worktree itself", hook("Write", "file_path", wt, wt), false},
		{"outside", hook("Write", "file_path", filepath.Join(outside, "x"), wt), true},
		{"dotdot escape", hook("Write", "file_path", filepath.Join(wt, "..", "outside", "x"), wt), true},
		{"relative inside", hook("Edit", "file_path", "sub/x.go", wt), false},
		{"relative escape", hook("Edit", "file_path", "../outside/x", wt), true},
		{"symlink escape", hook("Write", "file_path", filepath.Join(wt, "link", "x"), wt), true},
		{"dangling symlink escape", hook("Write", "file_path", filepath.Join(wt, "dangling"), wt), true},
		{"sibling prefix", hook("Write", "file_path", filepath.Join(wt2, "x"), wt), true},
		{"notebook outside", hook("NotebookEdit", "notebook_path", filepath.Join(outside, "n.ipynb"), wt), true},
		{"notebook inside", hook("NotebookEdit", "notebook_path", filepath.Join(wt, "n.ipynb"), wt), false},
		{"no path", strings.NewReader(`{"tool_name":"Write","tool_input":{}}`), false},
		{"bad json fails closed", strings.NewReader(`nope`), true},
	}
	for _, c := range cases {
		msg, block := Guard(c.in, allowed)
		if block != c.block {
			t.Errorf("%s: block=%v msg=%q", c.name, block, msg)
		}
		if block && msg == "" {
			t.Errorf("%s: empty message", c.name)
		}
	}
}

func TestGuardSymlinkedAllowedRoot(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	real := filepath.Join(root, "real")
	_ = os.MkdirAll(real, 0o755)
	link := filepath.Join(root, "link")
	_ = os.Symlink(real, link)
	if _, block := Guard(hook("Write", "file_path", filepath.Join(real, "f"), real), []string{link}); block {
		t.Fatal("allowed root given via symlink must match its real path")
	}
}

func bashHook(t *testing.T, cwd, command string) *strings.Reader {
	t.Helper()
	b, err := json.Marshal(map[string]any{"tool_name": "Bash", "cwd": cwd, "tool_input": map[string]any{"command": command}})
	if err != nil {
		t.Fatal(err)
	}
	return strings.NewReader(string(b))
}

func TestGuardBash(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	wt := filepath.Join(root, "worktrees", "be-zen-1")
	main := filepath.Join(root, "repos", "be")
	other := filepath.Join(root, "repos", "be-other")
	for _, d := range []string{filepath.Join(wt, "sub"), main, other, root} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	ri := RunInfo{Worktree: wt, MainCheckout: main, GitCommonDir: filepath.Join(main, ".git"), Allowed: []string{wt}}
	cases := []struct {
		name, cwd, cmd string
		block          bool
	}{
		{"status anywhere", root, "git status", false},
		{"log in main", main, "git log --oneline", false},
		{"commit in worktree", wt, "git commit -m x", false},
		{"commit in worktree subdir", filepath.Join(wt, "sub"), `git commit -am "x y"`, false},
		{"commit from workspace root", root, "git commit -m x", true},
		{"commit in main checkout", main, "git commit -m x", true},
		{"switch in main via cd", wt, "cd " + main + " && git switch y", true},
		{"cd to worktree then commit", root, "cd " + wt + " && git commit -m x", false},
		{"cd relative back out", wt, "cd .. && git checkout -b y", true},
		{"git -C worktree from root", root, "git -C " + wt + " commit -m x", false},
		{"git -C main from worktree", wt, "git -C " + main + " reset --hard", true},
		{"git -C relative outside", wt, "git -C ../../repos/be stash", true},
		{"quoted dir", root, `git -C "` + main + `" switch y`, true},
		{"unknown cd var", wt, `cd "$X" && git switch y`, true},
		{"env prefix", root, "FOO=1 git reset --hard", true},
		{"bash -c wrapper", root, `bash -c 'git switch y'`, true},
		{"subshell", root, "(git clean -fd)", true},
		{"after semicolon", wt, "ls; git -C " + main + " restore .", true},
		{"branch delete in main", main, "git branch -D old", true},
		{"branch list in main", main, "git branch --list", false},
		{"worktree remove outside", root, "git worktree remove " + wt, true},
		{"worktree add ok", root, "git worktree list", false},
		{"cherry-pick in other", wt, "git -C " + other + " cherry-pick abc", true},
		{"main path in text", wt, "cat " + main + "/README.md", true},
		{"main path prefix sibling ok", wt, "cat " + main + "-other/README.md", false},
		{"push own branch", wt, "git push -u origin sonvt/fix/zen-1", false},
		{"push HEAD own", wt, "git push origin HEAD", false},
		{"push HEAD:main", wt, "git push origin HEAD:main", true},
		{"push -C HEAD:main", wt, "git -C ../x push origin HEAD:main", true},
		{"push plus refs staging", wt, "git push origin +HEAD:refs/heads/staging", true},
		{"push force main", wt, "git push --force origin main", true},
		{"push -f staging", wt, "git push -f origin staging", true},
		{"push force-with-lease develop", wt, "git push --force-with-lease origin HEAD:develop", true},
		{"push release branch", wt, "git push origin HEAD:release12", true},
		{"push release slash", wt, "git push origin HEAD:refs/heads/release/12", true},
		{"push quoted", wt, `git push origin "HEAD:main"`, true},
		{"push other remote", wt, "git push upstream HEAD:main", true},
		{"push delete main", wt, "git push --delete origin main", true},
		{"push delete refspec", wt, "git push origin :staging", true},
		{"push all", wt, "git push --all origin", true},
		{"push mirror", wt, "git push --mirror", true},
		{"push glob", wt, "git push origin 'refs/heads/*:refs/heads/*'", true},
		{"push in chain", wt, "git add . && git commit -m x && git push origin HEAD:main", true},
		{"push via bash -c", wt, `sh -c "git push origin HEAD:staging"`, true},
		{"push in command substitution", wt, `echo "$(git push origin HEAD:main)"`, true},
		{"push from outside worktree", root, "git push origin sonvt/fix/zen-1", true},
		{"push tag", wt, "git push origin v1.0.0", false},
		{"gh pr merge", wt, "gh pr merge 12 --squash", true},
		{"gh pr merge with repo", wt, "gh -R org/x pr merge 12", true},
		{"gh pr view", wt, "gh pr view 12", false},
		{"gh pr create", wt, "gh pr create --fill", false},
		{"not git", root, "echo git push origin HEAD:main > /dev/null", false},
	}
	for _, c := range cases {
		msg, block := GuardRun(bashHook(t, c.cwd, c.cmd), ri)
		if block != c.block {
			t.Errorf("%s: %q in %s: block=%v msg=%q", c.name, c.cmd, c.cwd, block, msg)
		}
		if block && msg == "" {
			t.Errorf("%s: empty message", c.name)
		}
	}
}

func TestGuardRunBlocksGitHooksAndConfig(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	wt := filepath.Join(root, "wt")
	common := filepath.Join(root, "repo", ".git")
	for _, d := range []string{wt, filepath.Join(common, "hooks"), filepath.Join(common, "worktrees")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	ri := RunInfo{Worktree: wt, GitCommonDir: common, Allowed: []string{wt, common}}
	for path, block := range map[string]bool{
		filepath.Join(common, "hooks", "pre-commit"):    true,
		filepath.Join(common, "hooks", "sub", "x"):      true,
		filepath.Join(common, "config"):                 true,
		filepath.Join(common, "info", "exclude"):        false,
		filepath.Join(common, "worktrees", "x", "HEAD"): false,
		filepath.Join(wt, "a.go"):                       false,
	} {
		if _, got := GuardRun(hook("Write", "file_path", path, wt), ri); got != block {
			t.Errorf("%s: block=%v want %v", path, got, block)
		}
	}
}
