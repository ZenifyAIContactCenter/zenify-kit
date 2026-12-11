package agentseat

import (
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
