package infra

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorktreeSlug(t *testing.T) {
	ws := t.TempDir()
	cases := []struct {
		name string
		cwd  string
		slug string
		ok   bool
	}{
		{"worktree root", filepath.Join(ws, "repos/be/.worktrees/x"), "x", true},
		{"subdir of worktree", filepath.Join(ws, "repos/be/.worktrees/x/src/a"), "x", true},
		{"main checkout", filepath.Join(ws, "repos/be"), "", false},
		{"worktrees dir itself", filepath.Join(ws, "repos/be/.worktrees"), "", false},
		{"docs", filepath.Join(ws, "docs"), "", false},
		{"outside workspace", t.TempDir(), "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			slug, ok := WorktreeSlug(ws, c.cwd)
			if slug != c.slug || ok != c.ok {
				t.Fatalf("WorktreeSlug(%q) = %q,%v want %q,%v", c.cwd, slug, ok, c.slug, c.ok)
			}
		})
	}
}

func TestWorktreeSlug_HonoursConfiguredDir(t *testing.T) {
	ws := t.TempDir()
	repo := filepath.Join(ws, "repos/be")
	if err := os.MkdirAll(filepath.Join(repo, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".claude/worktree.json"), []byte(`{"worktreeDir":"wts/"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if slug, ok := WorktreeSlug(ws, filepath.Join(repo, "wts/z/pkg")); slug != "z" || !ok {
		t.Fatalf("got %q,%v want z,true", slug, ok)
	}
	if _, ok := WorktreeSlug(ws, filepath.Join(repo, ".worktrees/z")); ok {
		t.Fatal("default dir must not match when the repo configures another")
	}
}

func TestWorktreeRepos_OnlyThatSlug(t *testing.T) {
	ws := t.TempDir()
	mk := func(rel string, gitFile bool) {
		d := filepath.Join(ws, rel)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if gitFile {
			if err := os.WriteFile(filepath.Join(d, ".git"), []byte("gitdir: x\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	mk("repos/be/.worktrees/x", true)
	mk("repos/web/.worktrees/y", true)
	mk("repos/hub", false)
	mk("repos/plain/.worktrees/x", false) // not a git worktree (.git missing)

	got, err := WorktreeRepos(ws, "x")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got["be"] != filepath.Join(ws, "repos/be/.worktrees/x") {
		t.Fatalf("got %v, want only be", got)
	}
	none, err := WorktreeRepos(ws, "nope")
	if err != nil || len(none) != 0 {
		t.Fatalf("got %v,%v want empty,nil", none, err)
	}
}

func TestValidSlug(t *testing.T) {
	for _, s := range []string{"base", "fix-a1"} {
		if err := ValidSlug(s); err != nil {
			t.Errorf("ValidSlug(%q) = %v, want nil", s, err)
		}
	}
	for _, s := range []string{"A", "-x", "x-", "", strings.Repeat("a", 33)} {
		if err := ValidSlug(s); err == nil {
			t.Errorf("ValidSlug(%q) = nil, want error", s)
		}
	}
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	full := append([]string{"-C", dir, "-c", "commit.gpgsign=false", "-c", "user.name=t", "-c", "user.email=t@t"}, args...)
	cmd := exec.Command("git", full...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "init")
	return dir
}

var plainTarget = BuildTarget{Dir: ".", Dockerfile: "Dockerfile"}

// A clean worktree must resolve to the plain commit tag, so it reuses the image built from that commit.
func TestWorktreeTag_CleanIsShaTag(t *testing.T) {
	dir := newGitRepo(t)
	tag, err := WorktreeTag(context.Background(), ExecBuildRunner(), dir, plainTarget)
	if err != nil {
		t.Fatal(err)
	}
	if want := "sha-" + gitIn(t, dir, "rev-parse", "--short=7", "HEAD"); tag != want {
		t.Fatalf("tag = %q want %q", tag, want)
	}
}

// A new untracked file must change the tag, otherwise the deploy runs a stale image missing that file.
func TestWorktreeTag_UntrackedFileChangesTag(t *testing.T) {
	dir := newGitRepo(t)
	r := ExecBuildRunner()
	clean, err := WorktreeTag(context.Background(), r, dir, plainTarget)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dirty, err := WorktreeTag(context.Background(), r, dir, plainTarget)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(dirty, "-dirty-") || dirty == clean {
		t.Fatalf("dirty tag %q must differ from clean %q and contain -dirty-", dirty, clean)
	}
}

// The same content must give the same tag, so redeploying does not rebuild.
func TestWorktreeTag_SameDiffSameTag(t *testing.T) {
	dir := newGitRepo(t)
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := ExecBuildRunner()
	a, err := WorktreeTag(context.Background(), r, dir, plainTarget)
	if err != nil {
		t.Fatal(err)
	}
	b, err := WorktreeTag(context.Background(), r, dir, plainTarget)
	if err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Fatalf("tags differ: %q vs %q", a, b)
	}
}

// Computing the tag must not stage anything in the developer's own index.
func TestWorktreeTag_LeavesIndexUntouched(t *testing.T) {
	dir := newGitRepo(t)
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, dir, "diff", "--cached", "--name-only"); got != "" {
		t.Fatalf("staged before: %q", got)
	}
	if _, err := WorktreeTag(context.Background(), ExecBuildRunner(), dir, plainTarget); err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, dir, "diff", "--cached", "--name-only"); got != "" {
		t.Fatalf("staged after: %q", got)
	}
}

type failAddRunner struct{ BuildRunner }

func (f failAddRunner) RunEnv(ctx context.Context, env []string, name string, args ...string) ([]byte, error) {
	// args are: -C <dir> <subcommand> ...
	if name == "git" && len(args) > 2 && args[2] == "add" {
		return nil, errors.New("add failed")
	}
	return f.BuildRunner.RunEnv(ctx, env, name, args...)
}

// A failed git step must not leave temp index files piling up on the dev's disk.
func TestWorktreeTag_TempIndexRemovedOnError(t *testing.T) {
	dir := newGitRepo(t)
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	if _, err := WorktreeTag(context.Background(), failAddRunner{ExecBuildRunner()}, dir, plainTarget); err == nil {
		t.Fatal("want error")
	}
	left, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Fatalf("temp leftovers: %v", left)
	}
}

// An ignored file (node_modules, build output) must not change the tag, or every build churns the image.
func TestWorktreeTag_IgnoredFileKeepsTag(t *testing.T) {
	dir := newGitRepo(t)
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("out/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", ".gitignore")
	gitIn(t, dir, "commit", "-q", "-m", "ignore")
	r := ExecBuildRunner()
	clean, err := WorktreeTag(context.Background(), r, dir, plainTarget)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "out"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "out", "x.js"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := WorktreeTag(context.Background(), r, dir, plainTarget)
	if err != nil {
		t.Fatal(err)
	}
	if got != clean {
		t.Fatalf("ignored file changed tag: %q vs %q", got, clean)
	}
}

// rm --orphans must never remove base, and an env with a live worktree is not
// an orphan: only envs whose every worktree is gone qualify.
func TestOrphanEnvs_BaseNeverOrphan(t *testing.T) {
	ws := t.TempDir()
	d := filepath.Join(ws, "repos/web/.worktrees/y")
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, ".git"), []byte("gitdir: x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := OrphanEnvs(ws, []string{"base", "x", "y"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "x" {
		t.Fatalf("got %v, want [x]", got)
	}
}

// An invalid slug is an error, never silently an orphan to delete.
func TestOrphanEnvs_InvalidSlugIsError(t *testing.T) {
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, "repos"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := OrphanEnvs(ws, []string{"Bad_Slug"}); err == nil {
		t.Fatal("want error")
	}
}

// An unreadable worktree path is an unknown state, never "no worktree": an
// orphan sweep reading it as gone would delete an env still in use.
func TestWorktreeRepos_StatErrorIsReturned(t *testing.T) {
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, "repos/be/.worktrees"), 0o755); err != nil {
		t.Fatal(err)
	}
	// a file where the worktree dir should be makes Stat(<x>/.git) fail with ENOTDIR
	if err := os.WriteFile(filepath.Join(ws, "repos/be/.worktrees/x"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := WorktreeRepos(ws, "x"); err == nil {
		t.Fatal("err = nil, want the stat error")
	}
	if _, err := OrphanEnvs(ws, []string{"x"}); err == nil {
		t.Fatal("OrphanEnvs err = nil, want the stat error")
	}
}

// shipFP is the fingerprint pipeline ship computes in a worktree, run as the shell would.
func shipFP(t *testing.T, dir string) string {
	t.Helper()
	cmd := exec.Command("bash", "-c", "{ git rev-parse HEAD; git diff HEAD; git status --porcelain -uall; } | git hash-object --stdin | cut -c1-10")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("ship fp: %v: %s", err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestWorktreeTree_MatchesShipFP(t *testing.T) {
	dir := newGitRepo(t)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := WorktreeTree(context.Background(), ExecBuildRunner(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := shipFP(t, dir); got != want || len(got) != 10 {
		t.Fatalf("tree = %q want %q", got, want)
	}
}

func TestWorktreeTree_ChangesWithUntracked(t *testing.T) {
	dir := newGitRepo(t)
	r := ExecBuildRunner()
	clean, err := WorktreeTree(context.Background(), r, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dirty, err := WorktreeTree(context.Background(), r, dir)
	if err != nil {
		t.Fatal(err)
	}
	if clean == dirty {
		t.Fatalf("an untracked file must change the tree, both %q", clean)
	}
}

func TestWorktreeTree_NotARepoFails(t *testing.T) {
	if _, err := WorktreeTree(context.Background(), ExecBuildRunner(), t.TempDir()); err == nil {
		t.Fatal("want an error outside a git repo")
	}
}
