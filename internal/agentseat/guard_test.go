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

func TestGuardBashFailClosed(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	wt := filepath.Join(root, "worktrees", "be-zen-1")
	main := filepath.Join(root, "repos", "be")
	common := filepath.Join(root, "gitdir")
	for _, d := range []string{filepath.Join(wt, "sub"), main, filepath.Join(common, "hooks"), filepath.Join(common, "info"), filepath.Join(root, "repos", "be-other")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		"push.sh":     "git push origin HEAD:main\n",
		"shebang.sh":  "#!/bin/sh\ngit config core.hooksPath /x\n",
		"benign.sh":   "echo hi\n",
		"p2.sh":       "#!/bin/sh\necho hi\n",
		"subdir/x.sh": "ls\n",
	}
	for n, body := range files {
		p := filepath.Join(wt, n)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	branch := "sonvt/fix/zen-1"
	ri := RunInfo{Worktree: wt, MainCheckout: main, GitCommonDir: common, Workspace: root, Branch: branch, Allowed: []string{wt}}
	cases := []struct {
		name, cwd, cmd string
		block          bool
	}{
		// 1. git anywhere, eval, shells, scripts
		{"nice git", root, "nice -n 0 git commit -m x", true},
		{"env -u git", root, "env -u X git commit -m x", true},
		{"timeout git", root, "timeout 9 git commit -m x", true},
		{"xargs git", root, "echo a | xargs git commit -m", true},
		{"command git", root, "command git commit -m x", true},
		{"exec git", root, "exec git commit -m x", true},
		{"nice git in worktree ok", wt, "nice -n 0 git commit -m x", false},
		{"eval", wt, `eval "git status"`, true},
		{"eval var", wt, "eval $X", true},
		{"bash -c var", wt, `bash -c "$CMD"`, true},
		{"sh -c backtick", wt, "sh -c 'echo `date`'", true},
		{"sh -c literal ok", wt, "sh -c 'echo hi'", false},
		{"sh script with push", wt, "sh push.sh", true},
		{"bash script with push", wt, "bash ./push.sh", true},
		{"exec script with config", wt, "./shebang.sh", true},
		{"source script", wt, "source push.sh", true},
		{"dot script", wt, ". ./push.sh", true},
		{"missing script", wt, "sh nope.sh", true},
		{"script written in the same command", wt, "echo 'git push origin HEAD:main' > w.sh && sh w.sh", true},
		{"benign script ok", wt, "sh benign.sh", false},
		{"benign exec ok", wt, "./p2.sh", false},
		{"sh stdin", wt, "echo git push | sh", true},
		{"env bash -c", wt, `env -u X bash -c 'git push origin HEAD:main'`, true},
		{"binary by path ok", wt, "/bin/ls", false},
		// 2. global git options and env
		{"-c commit", wt, "git -c core.hooksPath=/x commit -m x", true},
		{"-c log ok", wt, "git -c color.ui=never log", false},
		{"--git-dir commit", wt, "git --git-dir=/x commit -m x", true},
		{"--git-dir status ok", wt, "git --git-dir=/x status", false},
		{"--work-tree", wt, "git --work-tree=/x checkout .", true},
		{"--config-env", wt, "git --config-env=a=B commit -m x", true},
		{"--namespace push", wt, "git --namespace=x push origin HEAD", true},
		{"GIT_DIR commit", wt, "GIT_DIR=/x git commit -m x", true},
		{"GIT_DIR log ok", wt, "GIT_DIR=/x git log", false},
		{"export GIT_INDEX_FILE", wt, "export GIT_INDEX_FILE=/x; git add .", true},
		{"env GIT_CONFIG_COUNT", wt, "env GIT_CONFIG_COUNT=1 git commit -m x", true},
		// 3. push destinations
		{"push var", wt, "git push origin $B", true},
		{"push subst", wt, `git push origin "$(echo main)"`, true},
		{"push HEAD:var", wt, "git push origin HEAD:$X", true},
		{"push backtick", wt, "git push origin `x`", true},
		{"push glob", wt, "git push origin 'feat*'", true},
		{"push redirect glued", wt, "git push origin HEAD>x", true},
		{"push brace", wt, "git push origin HEAD:{main,x}", true},
		{"push no refspec", wt, "git push", true},
		{"push only remote", wt, "git push origin", true},
		{"push -u only remote", wt, "git push -u origin", true},
		{"push tags", wt, "git push --tags origin x", true},
		{"push --delete other", wt, "git push origin --delete foo", true},
		{"push :branch", wt, "git push origin :foo", true},
		{"push -d", wt, "git push -d origin foo", true},
		{"push own branch", wt, "git push origin " + branch, false},
		{"push -u HEAD:own", wt, "git push -u origin HEAD:" + branch, false},
		{"push HEAD", wt, "git push origin HEAD", false},
		{"push other branch", wt, "git push origin other-branch", true},
		{"push other remote", wt, "git push upstream HEAD", true},
		// 4. mutating list
		{"config set", wt, "git config user.name x", true},
		{"config add", wt, "git config --add a b", true},
		{"config global", wt, "git config --global a b", true},
		{"config unset", wt, "git config --unset a", true},
		{"config get ok", wt, "git config --get user.name", false},
		{"config list ok", wt, "git config --list", false},
		{"update-ref", wt, "git update-ref refs/heads/x HEAD", true},
		{"symbolic-ref write", wt, "git symbolic-ref HEAD refs/heads/x", true},
		{"symbolic-ref read ok", wt, "git symbolic-ref --short HEAD", false},
		{"revert outside", root, "git revert HEAD", true},
		{"revert inside ok", wt, "git revert HEAD", false},
		{"rm outside", root, "git rm x", true},
		{"mv outside", root, "git mv a b", true},
		{"tag outside", root, "git tag v1", true},
		{"tag inside ok", wt, "git tag v1", false},
		{"tag list ok", root, "git tag -l", false},
		{"notes outside", root, "git notes add -m x", true},
		{"replace", wt, "git replace a b", true},
		{"filter-branch", wt, "git filter-branch --all", true},
		{"gc prune outside", root, "git gc --prune=now", true},
		{"remote add", wt, "git remote add x y", true},
		{"remote set-url", wt, "git remote set-url origin y", true},
		{"remote -v ok", wt, "git remote -v", false},
		{"submodule", wt, "git submodule update --init", true},
		{"worktree add outside", root, "git worktree add /x y", true},
		{"add outside", root, "git add .", true},
		// 5. main checkout, relative
		{"repos/be from root", root, "ls repos/be", true},
		{"repos/be file from root", root, "cat repos/be/README.md", true},
		{"cd repos then bare name", root, "cd repos && ls be", true},
		{"bare repo name from root", root, "ls be", true},
		{"relative from worktree", wt, "cat ../../repos/be/x", true},
		{"empty cwd means workspace root", "", "ls repos/be", true},
		{"sibling ok", root, "ls repos/be-other", false},
		{"inside worktree ok", wt, "cat sub/x", false},
		{"plain words in worktree ok", wt, "echo be", false},
		// 6. gh api
		{"gh api -X PUT merge", wt, "gh api -X PUT repos/o/r/pulls/1/merge", true},
		{"gh api --method POST refs", wt, "gh api --method POST repos/o/r/git/refs -f ref=x", true},
		{"gh api glued -XPUT", wt, "gh api repos/o/r/pulls/1/merge -XPUT", true},
		{"gh api --method=DELETE", wt, "gh api --method=DELETE repos/o/r/git/refs/heads/x", true},
		{"gh api implicit post", wt, "gh api repos/o/r/pulls/1/merge -f a=b", true},
		{"env gh pr merge", wt, "env gh pr merge 1", true},
		{"gh api read ok", wt, "gh api repos/o/r/pulls/1", false},
		{"gh api explicit GET ok", wt, "gh api -X GET repos/o/r/git/refs/heads/x", false},
		// 7. hooks and config writes
		{"redirect hook", root, "echo x > " + common + "/hooks/pre-commit", true},
		{"append config", root, "echo x >> " + common + "/config", true},
		{"tee hook", root, "echo x | tee " + common + "/hooks/x", true},
		{"cp hook", root, "cp x " + common + "/hooks/", true},
		{"mv config", root, "mv x " + common + "/config", true},
		{"install hook", root, "install x " + common + "/hooks/y", true},
		{"ln hook", root, "ln -s x " + common + "/hooks/y", true},
		{"relative hook", root, "echo x > gitdir/hooks/pre-commit", true},
		{"subst target", root, "echo x > $(git rev-parse --git-common-dir)/hooks/pre-push", true},
		{"var target with hooks", root, "echo x > $G/hooks/pre-push", true},
		{"cp --target-directory", root, "cp --target-directory=" + common + "/hooks x", true},
		{"info exclude ok", root, "echo x > gitdir/info/exclude", false},
		{"plain redirect ok", wt, "echo hi > out.txt", false},
		{"read hook ok", root, "cat " + common + "/hooks/pre-commit", false},
		{"redirect to dev null ok", wt, "go test ./... > /dev/null 2>&1", false},
		// 8. subshell cwd scoping
		{"subshell cd does not leak out", wt, "(cd /elsewhere); git commit -m x", false},
		{"subshell cd into worktree does not leak", root, "(cd " + wt + "); git commit -m x", true},
		{"subshell cd to main", wt, "(cd " + main + " && git commit -m x)", true},
		// legit
		{"status", wt, "git status", false},
		{"diff", wt, "git diff HEAD~1", false},
		{"log", wt, "git log --oneline -5", false},
		{"add commit", wt, `git add -A && git commit -m "fix: x"`, false},
		{"go test", wt, "go test ./...", false},
		{"npm test", wt, "npm test", false},
		{"zenify await", wt, "zenify await --kind question", false},
		{"gh pr create", wt, "gh pr create --fill", false},
		{"gh pr view", wt, "gh pr view 12", false},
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

func TestGuardFileToolsFoldCaseOnDarwin(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	wt, common := filepath.Join(root, "wt"), filepath.Join(root, "repo", ".git")
	for _, d := range []string{wt, filepath.Join(common, "hooks")} {
		_ = os.MkdirAll(d, 0o755)
	}
	ri := RunInfo{Worktree: wt, GitCommonDir: common, Allowed: []string{wt, common}}
	upper := filepath.Join(root, "repo", ".git", "HOOKS", "pre-commit")
	upperCfg := filepath.Join(root, "repo", ".git", "CONFIG")
	old := foldCase
	t.Cleanup(func() { foldCase = old })
	foldCase = false
	if _, b := GuardRun(hook("Write", "file_path", upper, wt), ri); b {
		t.Fatal("case-sensitive: HOOKS is another directory")
	}
	foldCase = true
	for _, p := range []string{upper, upperCfg} {
		if _, b := GuardRun(hook("Write", "file_path", p, wt), ri); !b {
			t.Errorf("darwin: %s must be blocked", p)
		}
	}
}
