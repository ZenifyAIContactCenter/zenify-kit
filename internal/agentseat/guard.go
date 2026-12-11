package agentseat

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type guardInput struct {
	ToolName  string `json:"tool_name"`
	Cwd       string `json:"cwd"`
	ToolInput struct {
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"`
		Command      string `json:"command"`
	} `json:"tool_input"`
}

// Guard reads a PreToolUse hook payload and blocks edits whose target (symlinks resolved)
// is outside every allowed directory. A payload without a path is allowed; an unreadable one is blocked.
func Guard(in io.Reader, allowed []string) (blockMsg string, block bool) {
	return GuardRun(in, RunInfo{Allowed: allowed})
}

// GuardRun is Guard for a whole run: file tools are checked against ri.Allowed (and never reach the
// git-common-dir's hooks/ or config), Bash commands against the worktree, the main checkout and the
// protected branches (see bashGuard).
func GuardRun(in io.Reader, ri RunInfo) (blockMsg string, block bool) {
	var p guardInput
	if err := json.NewDecoder(in).Decode(&p); err != nil {
		return "zenify guard: unreadable hook input, blocking the write", true
	}
	if p.ToolName == "Bash" {
		return bashGuard(p.ToolInput.Command, p.Cwd, ri)
	}
	allowed := ri.Allowed
	target := p.ToolInput.FilePath
	if target == "" {
		target = p.ToolInput.NotebookPath
	}
	if target == "" {
		return "", false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(p.Cwd, target)
	}
	real := resolveReal(target)
	if ri.GitCommonDir != "" {
		common := resolveReal(ri.GitCommonDir)
		if within(filepath.Join(common, "hooks"), real) || samePath(real, filepath.Join(common, "config")) {
			return "zenify guard: " + target + " is a git hook or config of the repository; write is blocked", true
		}
	}
	for _, a := range allowed {
		if a != "" && within(resolveReal(a), real) {
			return "", false
		}
	}
	return "zenify guard: " + target + " is outside this run's worktree and allowed directories; write is blocked", true
}

// resolveReal cleans p and resolves symlinks on its longest existing ancestor,
// re-appending the not-yet-existing tail.
func resolveReal(p string) string { return resolveRealHops(p, 0) }

// maxSymlinkHops bounds how many dangling symlinks resolveReal follows by hand (a loop would never end).
const maxSymlinkHops = 40

// symlinkLoopPath is what a path that needs more hops resolves to: it lies inside no directory, so every check
// that asks "is this inside an allowed directory" fails and the write is blocked.
const symlinkLoopPath = "/\x00zenify-symlink-loop"

func resolveRealHops(p string, hops int) string {
	p = filepath.Clean(p)
	var tail []string
	for cur := p; ; {
		if r, err := filepath.EvalSymlinks(cur); err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				r = filepath.Join(r, tail[i])
			}
			return r
		}
		if fi, err := os.Lstat(cur); err == nil && fi.Mode()&os.ModeSymlink != 0 { // dangling symlink: follow it by hand
			if dest, err := os.Readlink(cur); err == nil {
				if !filepath.IsAbs(dest) {
					dest = filepath.Join(filepath.Dir(cur), dest)
				}
				if hops >= maxSymlinkHops {
					return symlinkLoopPath
				}
				return resolveRealHops(dest, hops+1)
			}
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

// foldCase makes path comparison case-insensitive: the default file systems of macOS are.
var foldCase = runtime.GOOS == "darwin"

func samePath(a, b string) bool {
	if foldCase {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func within(root, p string) bool {
	if foldCase {
		root, p = strings.ToLower(root), strings.ToLower(p)
	}
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
