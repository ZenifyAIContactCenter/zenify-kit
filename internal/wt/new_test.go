package wt

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/gitx"
)

// gitStub records commands and returns canned results keyed by "dir|args".
type gitStub struct {
	out  map[string]string
	err  map[string]error
	seen []string
}

func (g *gitStub) Run(dir string, args ...string) ([]byte, error) {
	k := dir + "|" + strings.Join(args, " ")
	g.seen = append(g.seen, strings.Join(args, " "))
	if e, ok := g.err[k]; ok {
		return nil, e
	}
	return []byte(g.out[k]), nil
}

func baseOpts(root string, g *gitStub) NewOptions {
	return NewOptions{RepoRoot: root, Slug: "my-task", Type: "feat", Host: "h", Pid: 1, Now: 1, Runner: g, Stderr: io.Discard}
}

// seedCfg writes a minimal worktree.json so Config.Load succeeds.
func seedCfg(t *testing.T, root string) {
	t.Helper()
	writeWorktreeJSON(t, root, `{"abbrev":"ccbe","user":"namph","portRange":[3200,3249],"deps":"install"}`)
}

func TestRunNew_RejectsBadSlug(t *testing.T) {
	t.Setenv("WT_SESSION", "")
	root := t.TempDir()
	seedCfg(t, root)
	o := baseOpts(root, &gitStub{out: map[string]string{}, err: map[string]error{}})
	o.Slug = "Bad_Slug"
	if err := RunNew(o); err == nil {
		t.Fatal("uppercase/underscore slug must be rejected")
	}
}

func TestRunNew_ZenKeySlug(t *testing.T) {
	t.Setenv("WT_SESSION", "")
	root := t.TempDir()
	seedCfg(t, root)
	g := &gitStub{out: map[string]string{}, err: map[string]error{}}
	// A slug carrying a tracker key is valid: it reaches the branch-exists check
	// with the branch name namph/fix/zen-123-x.
	g.out[root+"|show-ref --verify --quiet refs/heads/namph/fix/zen-123-x"] = ""
	o := baseOpts(root, g)
	o.Slug = "zen-123-x"
	o.Type = "fix"
	err := RunNew(o)
	if err == nil || !strings.Contains(err.Error(), "namph/fix/zen-123-x") || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("zen-123-x must be accepted and map to branch namph/fix/zen-123-x, got %v", err)
	}
}

func TestRunNew_RejectsBadType(t *testing.T) {
	t.Setenv("WT_SESSION", "")
	root := t.TempDir()
	seedCfg(t, root)
	o := baseOpts(root, &gitStub{out: map[string]string{}, err: map[string]error{}})
	o.Type = "wip"
	if err := RunNew(o); err == nil {
		t.Fatal("type outside feat|fix|chore|hotfix must be rejected")
	}
}

func TestRunNew_RejectsExistingBranch(t *testing.T) {
	t.Setenv("WT_SESSION", "")
	root := t.TempDir()
	seedCfg(t, root)
	g := &gitStub{out: map[string]string{}, err: map[string]error{}}
	// show-ref --verify --quiet refs/heads/<branch> exits 0 → branch exists.
	g.out[root+"|show-ref --verify --quiet refs/heads/namph/feat/my-task"] = ""
	o := baseOpts(root, g)
	if err := RunNew(o); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("existing branch must be rejected, got %v", err)
	}
}

func TestRunNew_RejectsMissingBase(t *testing.T) {
	t.Setenv("WT_SESSION", "")
	root := t.TempDir()
	seedCfg(t, root)
	g := &gitStub{out: map[string]string{}, err: map[string]error{}}
	// branch does NOT exist (show-ref errors); base rev-parse errors → not found.
	g.err[root+"|show-ref --verify --quiet refs/heads/namph/feat/my-task"] = errors.New("no ref")
	g.err[root+"|rev-parse --verify --quiet origin/main"] = errors.New("bad rev")
	o := baseOpts(root, g)
	o.BaseOverride = "origin/main"
	if err := RunNew(o); err == nil || !strings.Contains(err.Error(), "base") {
		t.Fatalf("missing base ref must be rejected, got %v", err)
	}
}

func TestRunNew_GuardTier2BlocksSecondUnmergedTask(t *testing.T) {
	t.Setenv("WT_SESSION", "sess-x")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	seedCfg(t, root)
	g := &gitStub{out: map[string]string{}, err: map[string]error{}}
	g.err[root+"|show-ref --verify --quiet refs/heads/namph/feat/my-task"] = errors.New("no ref")
	// RepoOpenTasks: one existing unmerged namph worktree → tier-2 blocks.
	list := strings.Join([]string{
		"worktree " + root,
		"branch refs/heads/staging",
		"",
		"worktree " + root + "/.worktrees/existing",
		"branch refs/heads/namph/feat/existing",
		"",
	}, "\n")
	g.out[root+"|worktree list --porcelain"] = list
	g.out[root+"/.worktrees/existing|config --get wt.slug"] = "existing"
	g.err[root+"|merge-base --is-ancestor namph/feat/existing origin/main"] = errors.New("not ancestor")
	g.out[root+"|diff origin/main..namph/feat/existing"] = "diff y" // unmerged
	o := baseOpts(root, g)
	if err := RunNew(o); err == nil || !strings.Contains(err.Error(), "--another") {
		t.Fatalf("tier-2 guard must block a second unmerged task, got %v", err)
	}
}

// FR-3.1: after a successful fetch, wt new sweeps merged+clean worktrees in
// this repo before creating the new one. Uses a real dir for the merged task
// so the sweep's RunRm path runs; the stub answers the git calls.
func TestRunNew_AutoSweepsMergedTasksAfterFetch(t *testing.T) {
	t.Setenv("WT_SESSION", "")
	root := t.TempDir()
	seedCfg(t, root)
	done := filepath.Join(root, ".worktrees", "done")
	if err := os.MkdirAll(done, 0o750); err != nil {
		t.Fatal(err)
	}
	g := &gitStub{out: map[string]string{
		root + "|worktree list --porcelain":                                   "worktree " + root + "\n\nworktree " + done + "\n\n",
		done + "|config --get wt.slug":                                        "done",
		done + "|symbolic-ref --quiet --short HEAD":                           "namph/feat/done",
		done + "|config --get wt.port":                                        "3207",
		done + "|status --porcelain":                                          "",
		root + "|diff origin/main..namph/feat/done":                           "",
		root + "|reflog show --date=unix --format=%gd%x09%gs namph/feat/done": "namph/feat/done@{1}\tcommit: x\n",
	}, err: map[string]error{
		root + "|merge-base --is-ancestor namph/feat/done origin/main": errors.New("x"),
	}}
	var errb bytes.Buffer
	o := baseOpts(root, g)
	o.Stderr = &errb
	// The stub's default show-ref answer (nil error) reads as "branch already
	// exists", so RunNew stops at the duplicate-task check right after the
	// sweep — it never reaches `worktree add`. That's fine: this test only
	// needs to prove the sweep ran first.
	_ = RunNew(o)
	if !seenContains(g, "worktree remove --force "+done) {
		t.Fatalf("merged task must be swept before creating the new one; seen %v", g.seen)
	}
	if !strings.Contains(errb.String(), "wt: swept 1, left 0") {
		t.Fatalf("expected sweep summary on stderr, got %q", errb.String())
	}
}

// FR-3.1/SC-5: a failed fetch skips the sweep entirely.
func TestRunNew_FetchFailureSkipsAutoSweep(t *testing.T) {
	t.Setenv("WT_SESSION", "")
	root := t.TempDir()
	seedCfg(t, root)
	g := &gitStub{out: map[string]string{}, err: map[string]error{root + "|fetch origin --quiet": errors.New("offline")}}
	var errb bytes.Buffer
	o := baseOpts(root, g)
	o.Stderr = &errb
	_ = RunNew(o)
	if seenContains(g, "worktree list --porcelain") {
		t.Fatal("sweep must not run when fetch failed")
	}
	if !strings.Contains(errb.String(), "fetch failed") {
		t.Fatalf("expected fetch warning, got %q", errb.String())
	}
}

// seenContains reports whether the stub recorded a command whose joined args
// equal key. Note: seen stores only strings.Join(args, " ") — no dir prefix.
func seenContains(g *gitStub, key string) bool {
	for _, c := range g.seen {
		if c == key {
			return true
		}
	}
	return false
}

func TestFfLocalBase_NoLocalBranch(t *testing.T) {
	root := t.TempDir()
	g := &gitStub{out: map[string]string{}, err: map[string]error{}}
	g.err[root+"|show-ref --verify --quiet refs/heads/main"] = errors.New("no ref")
	ffLocalBase(g, root, "main", io.Discard)
	for _, c := range g.seen {
		if strings.Contains(c, "merge --ff-only") || strings.Contains(c, "fetch origin main:main") {
			t.Fatalf("no local branch: must not advance anything, got %q", c)
		}
	}
}

func TestFfLocalBase_CurrentAndClean_MergesFfOnly(t *testing.T) {
	root := t.TempDir()
	g := &gitStub{out: map[string]string{}, err: map[string]error{}}
	g.out[root+"|symbolic-ref --quiet --short HEAD"] = "main\n"
	g.out[root+"|status --porcelain"] = ""
	ffLocalBase(g, root, "main", io.Discard)
	if !seenContains(g, "merge --ff-only origin/main") {
		t.Fatalf("clean+current: expected merge --ff-only origin/main, seen=%v", g.seen)
	}
}

func TestFfLocalBase_CurrentAndDirty_Skips(t *testing.T) {
	root := t.TempDir()
	g := &gitStub{out: map[string]string{}, err: map[string]error{}}
	g.out[root+"|symbolic-ref --quiet --short HEAD"] = "main\n"
	g.out[root+"|status --porcelain"] = " M internal/wt/new.go\n"
	ffLocalBase(g, root, "main", io.Discard)
	for _, c := range g.seen {
		if strings.Contains(c, "merge --ff-only") {
			t.Fatalf("dirty+current: must not merge, got %q", c)
		}
	}
}

func TestFfLocalBase_NotCurrent_FetchesRefspec(t *testing.T) {
	root := t.TempDir()
	g := &gitStub{out: map[string]string{}, err: map[string]error{}}
	g.out[root+"|symbolic-ref --quiet --short HEAD"] = "namph/feat/other\n"
	ffLocalBase(g, root, "main", io.Discard)
	if !seenContains(g, "fetch origin main:main") {
		t.Fatalf("not current: expected fetch origin main:main, seen=%v", g.seen)
	}
	for _, c := range g.seen {
		if strings.Contains(c, "merge --ff-only") {
			t.Fatalf("not current: must not merge, got %q", c)
		}
	}
}

func TestFfLocalBase_DetachedHead_FetchesRefspec(t *testing.T) {
	root := t.TempDir()
	g := &gitStub{out: map[string]string{}, err: map[string]error{}}
	// detached HEAD: symbolic-ref errors and yields empty output.
	g.err[root+"|symbolic-ref --quiet --short HEAD"] = errors.New("detached")
	ffLocalBase(g, root, "main", io.Discard)
	if !seenContains(g, "fetch origin main:main") {
		t.Fatalf("detached HEAD: expected fetch origin main:main, seen=%v", g.seen)
	}
	for _, c := range g.seen {
		if strings.Contains(c, "merge --ff-only") {
			t.Fatalf("detached HEAD: must not merge, got %q", c)
		}
	}
}

func TestRunNew_FetchesBeforeResolvingBase(t *testing.T) {
	t.Setenv("WT_SESSION", "")
	root := t.TempDir()
	seedCfg(t, root)
	g := &gitStub{out: map[string]string{}, err: map[string]error{}}
	g.err[root+"|rev-parse --verify --quiet origin/main"] = errors.New("bad rev")
	o := baseOpts(root, g)
	o.BaseOverride = "origin/main"
	_ = RunNew(o) // expected to error at the base-ref check; we only assert the fetch ran
	if !seenContains(g, "fetch origin --quiet") {
		t.Fatalf("expected auto-fetch before base resolution, seen=%v", g.seen)
	}
}

func TestTakenPorts_SkipsStaleEntries(t *testing.T) {
	root := t.TempDir()
	live := filepath.Join(root, ".worktrees", "live")
	if err := os.MkdirAll(live, 0o750); err != nil {
		t.Fatal(err)
	}
	st := &StateFile{Worktrees: []Worktree{
		{Slug: "live", Path: live, Ports: []int{3201}},
		{Slug: "gone", Path: filepath.Join(root, ".worktrees", "gone"), Ports: []int{3202}},
		{Slug: "nopath", Ports: []int{3203}}, // legacy entry without path: keep counting it
	}}
	got := takenPorts(st)
	if !got[3201] || got[3202] || !got[3203] {
		t.Fatalf("taken = %v, want 3201+3203 only", got)
	}
}

func TestRunNew_HotfixRejectsRetiredReleaseLatest(t *testing.T) {
	t.Setenv("WT_SESSION", "")
	root := t.TempDir()
	writeWorktreeJSON(t, root, `{"abbrev":"ccbe","user":"namph","portRange":[3200,3249],"deps":"install","hotfix":{"baseStrategy":"release-latest"}}`)
	g := &gitStub{out: map[string]string{}, err: map[string]error{}}
	o := baseOpts(root, g)
	o.Type = "hotfix"
	if err := RunNew(o); err == nil || !strings.Contains(err.Error(), "release-latest") {
		t.Fatalf("hotfix with release-latest must fail instead of branching from baseRef, got %v", err)
	}
}

// A hotfix with no hotfixBaseRef falls back to baseRef and says so on stderr,
// so the user sees which ref production is being patched from.
func TestRunNew_HotfixWithoutRefWarns(t *testing.T) {
	t.Setenv("WT_SESSION", "")
	root := t.TempDir()
	writeWorktreeJSON(t, root, `{"abbrev":"ccbe","user":"namph","baseRef":"origin/staging","portRange":[3200,3249],"deps":"install","hotfix":{"baseStrategy":"staging"}}`)
	g := &gitStub{out: map[string]string{}, err: map[string]error{}}
	var errb bytes.Buffer
	o := baseOpts(root, g)
	o.Type = "hotfix"
	o.Stderr = &errb
	_ = RunNew(o)
	if !strings.Contains(errb.String(), "no hotfixBaseRef declared — branching this hotfix from origin/staging") {
		t.Fatalf("expected fallback warning on stderr, got %q", errb.String())
	}
}

// gitT runs real git in dir and fails the test on error.
func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	full := append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "init.defaultBranch=main"}, args...)
	out, err := exec.Command("git", full...).CombinedOutput() //nolint:gosec // test helper
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// pushRepo builds a repo with one commit on main. With withOrigin it also has a
// local bare repo as origin, so tests never touch a real remote.
func pushRepo(t *testing.T, withOrigin bool) (root, bare string) {
	t.Helper()
	t.Setenv("WT_SESSION", "")
	root = t.TempDir()
	gitT(t, root, "init", "-q")
	writeWorktreeJSON(t, root, `{"abbrev":"ccbe","user":"namph","portRange":[3200,3249],"deps":"none"}`)
	// wt new writes .env into the worktree; ignored, so a fresh worktree is clean.
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte(".env\n.worktrees/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitT(t, root, "add", "-A")
	gitT(t, root, "commit", "-q", "-m", "init")
	gitT(t, root, "branch", "-M", "main")
	if withOrigin {
		bare = t.TempDir()
		gitT(t, bare, "init", "-q", "--bare")
		gitT(t, root, "remote", "add", "origin", bare)
		gitT(t, root, "push", "-q", "origin", "main")
		gitT(t, root, "fetch", "-q", "origin")
	}
	return root, bare
}

func realOpts(root string) (NewOptions, *bytes.Buffer) {
	var errb bytes.Buffer
	return NewOptions{RepoRoot: root, Slug: "my-task", Type: "feat", Host: "h", Pid: 1, Now: 1,
		Runner: gitx.ExecRunner(), Stderr: &errb, BaseOverride: "origin/main"}, &errb
}

// FR-B7.1: the fresh branch lands on origin and the tail line says so.
func TestRunNew_PushesBranchToOrigin(t *testing.T) {
	root, bare := pushRepo(t, true)
	o, errb := realOpts(root)
	if err := RunNew(o); err != nil {
		t.Fatalf("RunNew: %v\n%s", err, errb)
	}
	if got := gitT(t, bare, "branch", "--list", "namph/feat/my-task"); !strings.Contains(got, "namph/feat/my-task") {
		t.Fatalf("branch not on origin, bare has %q", got)
	}
	if !strings.Contains(errb.String(), ", pushed to origin") {
		t.Fatalf("expected 'pushed to origin' in %q", errb.String())
	}
}

// FR-B7.1: a failing push warns but RunNew still succeeds (fail-open).
func TestRunNew_PushFailureWarnsAndSucceeds(t *testing.T) {
	root, bare := pushRepo(t, true)
	hook := filepath.Join(bare, "hooks", "pre-receive")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho hook-says-no >&2\nexit 1\n"), 0o700); err != nil { //nolint:gosec // test hook must be executable
		t.Fatal(err)
	}
	o, errb := realOpts(root)
	if err := RunNew(o); err != nil {
		t.Fatalf("push failure must not abort: %v", err)
	}
	if !strings.Contains(errb.String(), "wt: could not push namph/feat/my-task to origin (") ||
		!strings.Contains(errb.String(), "push it yourself when online") {
		t.Fatalf("expected push warning, got %q", errb.String())
	}
	if !strings.Contains(errb.String(), "hook-says-no") {
		t.Fatalf("warning must carry git stderr detail, got %q", errb.String())
	}
	if strings.Contains(errb.String(), "pushed to origin") {
		t.Fatalf("must not claim pushed, got %q", errb.String())
	}
}

// FR-B7.1: no origin remote means no push attempt and no warning.
func TestRunNew_NoOriginNoPush(t *testing.T) {
	root, _ := pushRepo(t, false)
	o, errb := realOpts(root)
	o.BaseOverride = "main" // origin/main cannot resolve without an origin
	if err := RunNew(o); err != nil {
		t.Fatalf("RunNew: %v\n%s", err, errb)
	}
	if strings.Contains(errb.String(), "could not push") || strings.Contains(errb.String(), "pushed to origin") {
		t.Fatalf("must not attempt a push without origin, got %q", errb.String())
	}
}

// FR-B7.3: hotfix is never pushed (no ticket attached).
func TestRunNew_HotfixDoesNotPush(t *testing.T) {
	root, bare := pushRepo(t, true)
	o, errb := realOpts(root)
	o.Type = "hotfix"
	if err := RunNew(o); err != nil {
		t.Fatalf("RunNew: %v\n%s", err, errb)
	}
	if got := strings.TrimSpace(gitT(t, bare, "branch", "--list", "namph/hotfix/my-task")); got != "" {
		t.Fatalf("hotfix must not be pushed, bare has %q", got)
	}
}

// Review Focus 5 (FR-B7.3): RunNew auto-sweeps the untouched worktree of task A
// (an empty branch reads as merged once older than freshWindow) but must NOT delete A's remote branch.
func TestRunNew_AutoSweepKeepsRemoteBranch(t *testing.T) {
	root, bare := pushRepo(t, true)
	a, errb := realOpts(root)
	a.Slug = "task-a"
	if err := RunNew(a); err != nil {
		t.Fatalf("RunNew A: %v\n%s", err, errb)
	}
	rec := &recRunner{inner: gitx.ExecRunner()}
	b, errb := realOpts(root)
	b.Slug, b.Runner, b.Another = "task-b", rec, true
	b.Now = time.Now().Add(48 * time.Hour).Unix() // A's empty branch is past the freshWindow
	if err := RunNew(b); err != nil {
		t.Fatalf("RunNew B: %v\n%s", err, errb)
	}
	if _, err := os.Stat(filepath.Join(root, ".worktrees", "task-a")); err == nil {
		t.Fatal("precondition: auto-sweep should have removed worktree A")
	}
	if rec.deleted() {
		t.Fatalf("auto-sweep must not delete a remote branch; calls %v", rec.calls)
	}
	if !bareHas(t, bare, "namph/feat/task-a") {
		t.Fatal("remote branch of A must survive auto-sweep")
	}
}

// Offline (the fetch failed): no push call, the "push it yourself" hint instead.
func TestRunNew_FetchFailureSkipsPush(t *testing.T) {
	root, bare := pushRepo(t, true)
	o, errb := realOpts(root)
	fr := &failRunner{recRunner: recRunner{inner: gitx.ExecRunner()}, failOn: "fetch origin --quiet"}
	o.Runner = fr
	if err := RunNew(o); err != nil {
		t.Fatalf("RunNew: %v\n%s", err, errb)
	}
	for _, c := range fr.calls {
		if strings.HasPrefix(c, "push") {
			t.Fatalf("must not push after a failed fetch, calls %v", fr.calls)
		}
	}
	if !strings.Contains(errb.String(), "push it yourself when online") || bareHas(t, bare, "namph/feat/my-task") {
		t.Fatalf("expected hint and no remote branch, got %q", errb.String())
	}
}

// Origin already holds the branch with other commits: the warning says so.
func TestRunNew_PushRejectedSaysBranchExists(t *testing.T) {
	root, _ := pushRepo(t, true)
	gitT(t, root, "checkout", "-q", "-b", "namph/feat/my-task")
	gitT(t, root, "commit", "-q", "--allow-empty", "-m", "someone else")
	gitT(t, root, "push", "-q", "origin", "namph/feat/my-task")
	gitT(t, root, "checkout", "-q", "main")
	gitT(t, root, "branch", "-q", "-D", "namph/feat/my-task")
	o, errb := realOpts(root)
	if err := RunNew(o); err != nil {
		t.Fatalf("RunNew: %v\n%s", err, errb)
	}
	if !strings.Contains(errb.String(), "already has this branch with other commits") {
		t.Fatalf("expected exists hint, got %q", errb.String())
	}
}

// FR-09.2: a warning from OnStart is printed and never fails RunNew; the hook
// runs only once the worktree exists.
func TestRunNew_OnStartWarningDoesNotFail(t *testing.T) {
	root, _ := pushRepo(t, true)
	o, errb := realOpts(root)
	var sawSlug string
	var existed bool
	o.OnStart = func(slug string) string {
		sawSlug = slug
		_, err := os.Stat(filepath.Join(root, ".worktrees", "my-task"))
		existed = err == nil
		return "plane said no"
	}
	if err := RunNew(o); err != nil {
		t.Fatalf("RunNew: %v\n%s", err, errb)
	}
	if sawSlug != "my-task" || !existed {
		t.Fatalf("OnStart slug=%q worktree-existed=%v", sawSlug, existed)
	}
	if _, err := os.Stat(filepath.Join(root, ".worktrees", "my-task")); err != nil {
		t.Fatalf("worktree missing: %v", err)
	}
	if !strings.Contains(errb.String(), "plane said no") {
		t.Fatalf("warning not printed: %q", errb.String())
	}
}

// Measured incident: wt new from one agent swept another agent's just-created
// worktree (no commits yet). A fresh commit-less worktree must survive it, as
// must an older one that has uncommitted work.
func TestRunNew_AutoSweepKeepsInProgressWorktrees(t *testing.T) {
	// The base commit is years old: a branch cut from it is still new, so its age
	// must come from the reflog entry, not from the commit date.
	t.Setenv("GIT_COMMITTER_DATE", "2001-01-01T00:00:00Z")
	t.Setenv("GIT_AUTHOR_DATE", "2001-01-01T00:00:00Z")
	root, _ := pushRepo(t, true)
	if err := os.Unsetenv("GIT_COMMITTER_DATE"); err != nil {
		t.Fatal(err)
	}
	for _, slug := range []string{"fresh", "dirty"} {
		a, errb := realOpts(root)
		a.Slug = slug
		if err := RunNew(a); err != nil {
			t.Fatalf("RunNew %s: %v\n%s", slug, err, errb)
		}
	}
	if err := os.WriteFile(filepath.Join(root, ".worktrees", "dirty", "wip.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	b, errb := realOpts(root)
	b.Slug, b.Another = "other", true
	b.Now = time.Now().Add(48 * time.Hour).Unix() // past the window: only the dirty one is protected by content
	if err := RunNew(b); err != nil {
		t.Fatalf("RunNew other: %v\n%s", err, errb)
	}
	if _, err := os.Stat(filepath.Join(root, ".worktrees", "dirty", "wip.txt")); err != nil {
		t.Fatalf("dirty worktree was swept: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".worktrees", "fresh")); err == nil {
		t.Fatal("old clean commit-less worktree should be swept")
	}
	c, errb := realOpts(root)
	c.Slug, c.Another = "third", true
	c.Now = time.Now().Unix()
	if err := RunNew(c); err != nil {
		t.Fatalf("RunNew third: %v\n%s", err, errb)
	}
	if _, err := os.Stat(filepath.Join(root, ".worktrees", "other")); err != nil {
		t.Fatalf("fresh commit-less worktree was swept: %v", err)
	}
}
