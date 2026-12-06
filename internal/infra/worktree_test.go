package infra

import (
	"os"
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
