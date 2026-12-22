package modules

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/gitx"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func put(t *testing.T, dir, rel, content string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	return dir
}

func TestRepoRoot(t *testing.T) {
	dir := newRepo(t)
	put(t, dir, "a/b/c.txt", "x")
	got, err := RepoRoot(gitx.ExecRunner(), filepath.Join(dir, "a", "b"))
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(dir)
	gotReal, _ := filepath.EvalSymlinks(got)
	if gotReal != want {
		t.Errorf("RepoRoot = %q, want %q", gotReal, want)
	}
	if _, err := RepoRoot(gitx.ExecRunner(), t.TempDir()); err == nil {
		t.Error("a directory outside any repo must be an error")
	}
}

// Non-ASCII file names, spelled with escapes: langgate flags a literal
// diacritic in Go source. The test needs them because git quotes such names
// unless asked for NUL-separated output.
const (
	accentedDir  = "\u00fcn\u00ef/c\u00f6d\u00e9.py"
	accentedFile = "\u00fcn\u00ef.py"
)

func TestListFiles(t *testing.T) {
	dir := newRepo(t)
	put(t, dir, ".gitignore", "ignored/\n")
	put(t, dir, "tracked.py", "x")
	put(t, dir, "gone.py", "x")
	put(t, dir, accentedDir, "x")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "base")
	put(t, dir, "new/untracked.py", "x")
	put(t, dir, "ignored/skip.py", "x")
	if err := os.Remove(filepath.Join(dir, "gone.py")); err != nil {
		t.Fatal(err)
	}
	tracked, untracked, err := ListFiles(gitx.ExecRunner(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := ".gitignore,tracked.py," + accentedDir; strings.Join(tracked, ",") != want {
		t.Errorf("tracked = %v, want %s", tracked, want)
	}
	if want := "new/untracked.py"; strings.Join(untracked, ",") != want {
		t.Errorf("untracked = %v, want %s (ignored and deleted files must not appear)", untracked, want)
	}
}

func TestChangedFiles(t *testing.T) {
	dir := newRepo(t)
	put(t, dir, "keep.py", "x")
	put(t, dir, "old/name.py", "x")
	put(t, dir, "del.py", "x")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "base")
	git(t, dir, "branch", "base")
	git(t, dir, "checkout", "-q", "-b", "feature")
	put(t, dir, "keep.py", "changed")
	git(t, dir, "mv", "old/name.py", "new_name.py")
	git(t, dir, "rm", "-q", "del.py")
	put(t, dir, accentedFile, "x")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "work")
	// A commit on the base after the branch point must not show up.
	git(t, dir, "checkout", "-q", "base")
	put(t, dir, "later.py", "x")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "later")
	git(t, dir, "checkout", "-q", "feature")

	got, err := ChangedFiles(gitx.ExecRunner(), dir, "base")
	if err != nil {
		t.Fatal(err)
	}
	want := "del.py,keep.py,new_name.py,old/name.py," + accentedFile
	if strings.Join(got, ",") != want {
		t.Errorf("ChangedFiles = %v, want %s", got, want)
	}
}

func TestChangedFiles_BadBase(t *testing.T) {
	dir := newRepo(t)
	put(t, dir, "a.py", "x")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "base")
	for _, base := range []string{"no-such-ref", "--output=/tmp/x", ""} {
		_, err := ChangedFiles(gitx.ExecRunner(), dir, base)
		if err == nil {
			t.Errorf("base %q must be an error", base)
		}
	}
	_, err := ChangedFiles(gitx.ExecRunner(), dir, "no-such-ref")
	if err == nil || !strings.Contains(err.Error(), "git fetch") {
		t.Errorf("the error must name the fix (fetch the base): %v", err)
	}
}
