package infra

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/wt"
)

// ValidSlug reports whether slug is a legal env slug.
func ValidSlug(slug string) error {
	if !slugRe.MatchString(slug) {
		return fmt.Errorf("invalid slug %q", slug)
	}
	return nil
}

// worktreeDirParts is the repo's worktree directory (default ".worktrees/")
// split into path elements. A repo without .claude/worktree.json uses the
// default; any other read error is returned.
func worktreeDirParts(repoRoot string) ([]string, error) {
	dir := ".worktrees"
	cfg, err := wt.Load(repoRoot)
	switch {
	case err == nil:
		dir = cfg.WorktreeDir
	case !errors.Is(err, os.ErrNotExist):
		return nil, err
	}
	return strings.Split(filepath.ToSlash(filepath.Clean(dir)), "/"), nil
}

// WorktreeSlug returns the worktree slug when cwd (symlinks already
// resolved) is inside <ws>/repos/<repo>/<WorktreeDir>/<slug>.
func WorktreeSlug(ws, cwd string) (string, bool) {
	rel, err := filepath.Rel(filepath.Join(ws, "repos"), cwd)
	if err != nil {
		return "", false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) < 2 || parts[0] == ".." {
		return "", false
	}
	dir, err := worktreeDirParts(filepath.Join(ws, "repos", parts[0]))
	if err != nil || len(parts) < len(dir)+2 {
		return "", false
	}
	for i, d := range dir {
		if parts[1+i] != d {
			return "", false
		}
	}
	return parts[1+len(dir)], true
}

// WorktreeRepos maps each repo that has a git worktree for slug to its
// absolute path. No such repo yields an empty map.
func WorktreeRepos(ws, slug string) (map[string]string, error) {
	entries, err := os.ReadDir(filepath.Join(ws, "repos"))
	if err != nil {
		return nil, fmt.Errorf("worktree repos: %w", err)
	}
	out := map[string]string{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		root := filepath.Join(ws, "repos", e.Name())
		dir, err := worktreeDirParts(root)
		if err != nil {
			return nil, fmt.Errorf("worktree repos: %s: %w", e.Name(), err)
		}
		p := filepath.Join(append(append([]string{root}, dir...), slug)...)
		if fi, err := os.Stat(filepath.Join(p, ".git")); err == nil && fi.Mode().IsRegular() {
			out[e.Name()] = p
		}
	}
	return out, nil
}
