package infra

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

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
		fi, err := os.Stat(filepath.Join(p, ".git"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil { // unknown state is not "no worktree": an orphan sweep must not act on it
			return nil, fmt.Errorf("worktree repos: %s: %w", e.Name(), err)
		}
		if fi.Mode().IsRegular() {
			out[e.Name()] = p
		}
	}
	return out, nil
}

// WorktreeTag is the image tag of the worktree at dir: the HEAD commit plus
// everything changed since, untracked files included (not ignored ones). The
// diff is computed in a throwaway index, so the developer's own index is never
// touched; the temp dir is removed on every path.
func WorktreeTag(ctx context.Context, r BuildRunner, dir string, t BuildTarget) (tag string, err error) {
	out, err := r.Run(ctx, nil, "git", "-C", dir, "rev-parse", "HEAD")
	if err != nil {
		return "", fmt.Errorf("worktree tag %s: rev-parse: %w", dir, err)
	}
	sha := strings.TrimSpace(string(out))
	tmp, err := os.MkdirTemp("", "zenify-index-")
	if err != nil {
		return "", fmt.Errorf("worktree tag %s: %w", dir, err)
	}
	defer func() {
		if rerr := os.RemoveAll(tmp); rerr != nil {
			err = errors.Join(err, fmt.Errorf("worktree tag %s: remove temp index: %w", dir, rerr))
		}
	}()
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(tmp, "index")}
	for _, args := range [][]string{{"read-tree", "HEAD"}, {"add", "-A"}} {
		if _, err := r.RunEnv(ctx, env, "git", append([]string{"-C", dir}, args...)...); err != nil {
			return "", fmt.Errorf("worktree tag %s: git %s: %w", dir, args[0], err)
		}
	}
	diff, err := r.RunEnv(ctx, env, "git", "-C", dir, "diff", "--cached", "--binary", "HEAD")
	if err != nil {
		return "", fmt.Errorf("worktree tag %s: git diff: %w", dir, err)
	}
	return VariantTag(ImageTag(sha, diff), t), nil
}

// WorktreeTree is the fingerprint of the worktree at dir: the first 10 hex
// characters of the hash of HEAD, the diff against HEAD and the porcelain
// status (untracked files included). It equals what ship computes with
// `{ git rev-parse HEAD; git diff HEAD; git status --porcelain -uall; } | git hash-object --stdin | cut -c1-10`.
func WorktreeTree(ctx context.Context, r BuildRunner, dir string) (string, error) {
	var buf bytes.Buffer
	for _, args := range [][]string{{"rev-parse", "HEAD"}, {"diff", "HEAD"}, {"status", "--porcelain", "-uall"}} {
		out, err := r.Run(ctx, nil, "git", append([]string{"-C", dir}, args...)...)
		if err != nil {
			return "", fmt.Errorf("worktree tree %s: git %s: %w", dir, args[0], err)
		}
		buf.Write(out)
	}
	out, err := r.Run(ctx, &buf, "git", "-C", dir, "hash-object", "--stdin")
	if err != nil {
		return "", fmt.Errorf("worktree tree %s: git hash-object: %w", dir, err)
	}
	fp := strings.TrimSpace(string(out))
	if len(fp) < 10 {
		return "", fmt.Errorf("worktree tree %s: unexpected hash-object output %q", dir, fp)
	}
	return fp[:10], nil
}

// BuildFromWorktree builds t from the worktree at dir, dirty and untracked
// files included. An existing tag is not rebuilt (Built=false).
func BuildFromWorktree(ctx context.Context, r BuildRunner, ws string, t BuildTarget, dir string) (BuildResult, error) {
	start := time.Now()
	tag, err := WorktreeTag(ctx, r, dir, t)
	if err != nil {
		return BuildResult{}, err
	}
	t.Dir = filepath.Join(dir, t.Dir)
	built, err := Build(ctx, r, ws, t, tag)
	return BuildResult{Image: t.Image, Tag: tag, Built: built, Duration: time.Since(start)}, err
}

// OrphanEnvs returns the slugs (never base) that have no worktree in any repo
// of ws. An invalid slug is an error, never an orphan.
func OrphanEnvs(ws string, slugs []string) ([]string, error) {
	var out []string
	for _, s := range slugs {
		if s == BaseSlug {
			continue
		}
		if err := ValidSlug(s); err != nil {
			return nil, fmt.Errorf("orphan envs: %w", err)
		}
		repos, err := WorktreeRepos(ws, s)
		if err != nil {
			return nil, err
		}
		if len(repos) == 0 {
			out = append(out, s)
		}
	}
	return out, nil
}
