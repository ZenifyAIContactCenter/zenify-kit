package modules

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/gitx"
)

// RepoRoot is the top-level directory of the git work tree containing dir.
func RepoRoot(r gitx.Runner, dir string) (string, error) {
	out, err := r.Run(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", fmt.Errorf("cannot run git: it is not installed or not on PATH")
		}
		return "", fmt.Errorf("cannot use %s as a git work tree: %s (run from the repo or pass --repo <dir>)", dir, gitErr(err))
	}
	return strings.TrimSuffix(string(out), "\n"), nil
}

// ListFiles returns the files a commit of the work tree would contain, split
// into tracked and untracked-but-not-ignored, each sorted. Files deleted from
// disk and directories (submodules, nested repos) are left out. Paths are
// repo-relative with forward slashes. It reads NUL-separated output so a
// non-ASCII name is never quoted.
func ListFiles(r gitx.Runner, root string) (tracked, untracked []string, err error) {
	read := func(args ...string) ([]string, error) {
		out, err := r.Run(root, append([]string{"ls-files", "-z"}, args...)...)
		if err != nil {
			return nil, fmt.Errorf("git ls-files failed in %s: %s", root, gitErr(err))
		}
		var files []string
		for _, f := range strings.Split(string(out), "\x00") {
			if f == "" {
				continue
			}
			info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(f)))
			switch {
			case errors.Is(err, fs.ErrNotExist):
				continue // deleted from disk, not yet staged
			case err != nil:
				return nil, fmt.Errorf("cannot read %s: %v", f, err)
			case info.IsDir():
				continue // submodule or nested repo
			}
			files = append(files, f)
		}
		sort.Strings(files)
		return files, nil
	}
	if tracked, err = read("--cached"); err != nil {
		return nil, nil, err
	}
	if untracked, err = read("--others", "--exclude-standard"); err != nil {
		return nil, nil, err
	}
	return tracked, untracked, nil
}

// ChangedFiles lists the files that differ between the merge base of base and
// HEAD and HEAD, as git diff --name-only <base>...HEAD does. Renames are
// listed as a delete plus an add, so a file leaving a module touches it.
func ChangedFiles(r gitx.Runner, root, base string) ([]string, error) {
	if base == "" || strings.HasPrefix(base, "-") {
		return nil, fmt.Errorf("--base %q is not a git ref", base)
	}
	out, err := r.Run(root, "diff", "--name-only", "-z", "--no-renames", base+"...HEAD", "--")
	if err != nil {
		return nil, fmt.Errorf("git diff %s...HEAD failed: %s; run `git fetch origin` so the base exists locally, and in CI check out with fetch-depth: 0 so a merge base can be found", base, gitErr(err))
	}
	var files []string
	for _, f := range strings.Split(string(out), "\x00") {
		if f != "" {
			files = append(files, f)
		}
	}
	sort.Strings(files)
	return files, nil
}

// gitErr is the first line git wrote to stderr, falling back to the error.
func gitErr(err error) string {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if line, _, _ := strings.Cut(strings.TrimSpace(string(ee.Stderr)), "\n"); line != "" {
			return line
		}
	}
	return err.Error()
}
