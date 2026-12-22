package analyze

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var tickNameRe = regexp.MustCompile("`([a-z0-9][a-z0-9-]*)`")

// RepoSkills returns the skills a repo routes to: a directory under
// <repoDir>/.claude/skills that the repo's CLAUDE.md names (backticked) in a
// markdown table row. Both are required, so a name only typed into the table
// (never created) stays an unknown-skill. Missing files give nil.
func RepoSkills(repoDir string) []string {
	claude, err := os.ReadFile(filepath.Join(repoDir, "CLAUDE.md")) //nolint:gosec // G304 -- repoDir comes from the invoking user's --repo flag or their plan path
	if err != nil {
		return nil
	}
	entries, err := os.ReadDir(filepath.Join(repoDir, ".claude", "skills"))
	if err != nil {
		return nil
	}
	have := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() {
			have[e.Name()] = true
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, ln := range strings.Split(string(claude), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(ln), "|") {
			continue
		}
		for _, m := range tickNameRe.FindAllStringSubmatch(ln, -1) {
			if have[m[1]] && !seen[m[1]] {
				seen[m[1]] = true
				out = append(out, m[1])
			}
		}
	}
	return out
}

// RepoDirFromPath infers <workspace>/repos/<repo> from a spec or plan path of
// the form <workspace>/docs/{specs,plans}/<repo>/<file> (or relative docs/...); "" when it does not fit.
func RepoDirFromPath(p string) string {
	p = filepath.ToSlash(p)
	if !strings.HasPrefix(p, "/") && !strings.HasPrefix(p, ".") {
		p = "./" + p // relative docs/plans/<repo>/x.md: workspace = cwd
	}
	for _, kind := range []string{"/docs/plans/", "/docs/specs/"} {
		i := strings.Index(p, kind)
		if i < 0 {
			continue
		}
		rest := p[i+len(kind):]
		repo, _, ok := strings.Cut(rest, "/")
		if !ok || repo == "" || repo == "_cross" {
			return ""
		}
		return filepath.FromSlash(p[:i] + "/repos/" + repo)
	}
	return ""
}
