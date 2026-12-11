package agentseat

import (
	"path/filepath"
	"regexp"
	"strings"
)

// bashGuard blocks a Bash command that would (a) run a mutating git command with its effective repo dir outside
// the run's worktree, (b) push to a protected branch, (c) merge a PR, or (d) mention the repo's main checkout.
// It parses tokens (quotes, `cd x &&`, `git -C x`, `sh -c '...'`), it does not regex the whole string; what it
// cannot resolve (a $VAR dir) counts as outside. The sandbox and the deny rules stay as the other layers.
func bashGuard(cmd, cwd string, ri RunInfo) (string, bool) {
	if strings.TrimSpace(cmd) == "" {
		return "", false
	}
	if cwd == "" {
		cwd = ri.Worktree
	}
	if ri.MainCheckout != "" && mentionsPath(cmd, ri.MainCheckout) {
		return "zenify guard: the command touches the repo's main checkout " + ri.MainCheckout + "; work only in the worktree " + ri.Worktree, true
	}
	g := &bashChecker{ri: ri}
	g.run(cmd, cwd, 0)
	return g.msg, g.msg != ""
}

// mentionsPath reports whether s names path (not a longer sibling such as path+"-other").
func mentionsPath(s, path string) bool {
	path = strings.TrimRight(path, "/")
	for i := 0; ; {
		j := strings.Index(s[i:], path)
		if j < 0 {
			return false
		}
		end := i + j + len(path)
		if end >= len(s) || !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-", rune(s[end])) {
			return true
		}
		i = end
	}
}

type bashChecker struct {
	ri  RunInfo
	msg string
}

func (g *bashChecker) block(msg string) {
	if g.msg == "" {
		g.msg = "zenify guard: " + msg
	}
}

var subshellRE = regexp.MustCompile("\\$\\(([^()]*)\\)|`([^`]*)`")

// tokenize splits cmd into commands (separated by ; && || | & newline and parentheses), each a word list with
// quotes removed. An unterminated quote ends the word at the end of the text.
func tokenize(cmd string) [][]string {
	var segs [][]string
	var cur []string
	var w strings.Builder
	inWord := false
	endWord := func() {
		if inWord {
			cur = append(cur, w.String())
			w.Reset()
			inWord = false
		}
	}
	endSeg := func() {
		endWord()
		if len(cur) > 0 {
			segs = append(segs, cur)
			cur = nil
		}
	}
	rs := []rune(cmd)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case c == '\\' && i+1 < len(rs):
			i++
			if rs[i] != '\n' {
				w.WriteRune(rs[i])
				inWord = true
			}
		case c == '\'':
			inWord = true
			for i++; i < len(rs) && rs[i] != '\''; i++ {
				w.WriteRune(rs[i])
			}
		case c == '"':
			inWord = true
			for i++; i < len(rs) && rs[i] != '"'; i++ {
				if rs[i] == '\\' && i+1 < len(rs) && strings.ContainsRune("\"\\$`", rs[i+1]) {
					i++
				}
				w.WriteRune(rs[i])
			}
		case c == ';' || c == '|' || c == '&' || c == '\n' || c == '(' || c == ')':
			endSeg()
		case c == ' ' || c == '\t' || c == '\r':
			endWord()
		case c == '#' && !inWord:
			for i < len(rs) && rs[i] != '\n' {
				i++
			}
			i--
		default:
			w.WriteRune(c)
			inWord = true
		}
	}
	endSeg()
	return segs
}

var envAssignRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// skippable words that precede the real command.
var wrapperWords = map[string]bool{
	"sudo": true, "env": true, "command": true, "nohup": true, "time": true, "exec": true, "nice": true, "builtin": true,
	"then": true, "do": true, "else": true, "if": true, "while": true, "until": true, "{": true, "}": true, "!": true,
}

// run checks cmd starting in cwd; "" is an unknown directory. depth bounds the recursion into sh -c / $(...).
func (g *bashChecker) run(cmd, cwd string, depth int) {
	if depth > 4 {
		return
	}
	for _, m := range subshellRE.FindAllStringSubmatch(cmd, -1) {
		g.run(m[1]+m[2], cwd, depth+1)
	}
	for _, seg := range tokenize(cmd) {
		for len(seg) > 0 && (wrapperWords[seg[0]] || envAssignRE.MatchString(seg[0])) {
			seg = seg[1:]
		}
		if len(seg) == 0 {
			continue
		}
		switch base := filepath.Base(seg[0]); base {
		case "cd", "pushd":
			cwd = g.cd(cwd, seg[1:])
		case "sh", "bash", "zsh", "dash", "ksh":
			for i := 1; i+1 < len(seg); i++ {
				if strings.HasPrefix(seg[i], "-") && strings.Contains(seg[i], "c") && !strings.HasPrefix(seg[i], "--") {
					g.run(seg[i+1], cwd, depth+1)
					break
				}
			}
		case "git":
			g.git(seg[1:], cwd)
		case "gh":
			g.gh(seg[1:])
		}
	}
}

func (g *bashChecker) cd(cwd string, args []string) string {
	var dir string
	for _, a := range args {
		if !strings.HasPrefix(a, "-") || a == "-" {
			dir = a
			break
		}
	}
	return resolveDir(cwd, dir)
}

// resolveDir joins dir onto cwd; "" when either is unknown or dir holds a shell expansion.
func resolveDir(cwd, dir string) string {
	if dir == "" || dir == "-" || cwd == "" || strings.ContainsAny(dir, "$`~*?[") {
		return ""
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(cwd, dir)
	}
	return filepath.Clean(dir)
}

func (g *bashChecker) inWorktree(dir string) bool {
	return dir != "" && g.ri.Worktree != "" && within(resolveReal(g.ri.Worktree), resolveReal(dir))
}

var mutatingGit = map[string]bool{
	"switch": true, "checkout": true, "stash": true, "reset": true, "clean": true, "restore": true, "commit": true,
	"merge": true, "rebase": true, "pull": true, "cherry-pick": true, "am": true,
}

// git checks one `git ...` command (args after "git").
func (g *bashChecker) git(args []string, cwd string) {
	dir := cwd
	workTreeGiven, gitDirGiven := false, false
	i := 0
	for ; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-C" && i+1 < len(args):
			i++
			dir = resolveDir(dir, args[i])
		case a == "-c" && i+1 < len(args):
			i++
		case a == "--git-dir" || a == "--work-tree" || a == "--namespace" || a == "--exec-path":
			if i+1 < len(args) {
				i++
				g.gitDirOpt(a, args[i], &dir, &workTreeGiven, &gitDirGiven)
			}
		case strings.HasPrefix(a, "--git-dir=") || strings.HasPrefix(a, "--work-tree="):
			k, v, _ := strings.Cut(a, "=")
			g.gitDirOpt(k, v, &dir, &workTreeGiven, &gitDirGiven)
		case strings.HasPrefix(a, "-"):
		default:
			goto sub
		}
	}
	return
sub:
	sub, rest := args[i], args[i+1:]
	if gitDirGiven && !workTreeGiven {
		dir = "" // a repo chosen by --git-dir alone cannot be tied to the worktree
	}
	mutating := mutatingGit[sub]
	switch sub {
	case "branch":
		for _, r := range rest {
			if r == "-d" || r == "-D" || r == "-m" || r == "-M" || r == "-c" || r == "-C" || r == "--delete" || r == "--move" || r == "--copy" || r == "--force" || r == "-f" {
				mutating = true
			}
		}
	case "worktree":
		if len(rest) > 0 && (rest[0] == "remove" || rest[0] == "prune" || rest[0] == "move") {
			mutating = true
		}
	case "push":
		if !g.inWorktree(dir) {
			g.block("git push from outside this run's worktree (" + dirOrUnknown(dir) + ") is blocked; work only in " + g.ri.Worktree)
			return
		}
		g.push(rest)
		return
	}
	if mutating && !g.inWorktree(dir) {
		g.block("git " + sub + " would run in " + dirOrUnknown(dir) + ", outside this run's worktree " + g.ri.Worktree + "; use `git -C " + g.ri.Worktree + " ...`")
	}
}

func dirOrUnknown(d string) string {
	if d == "" {
		return "an unresolvable directory"
	}
	return d
}

func (g *bashChecker) gitDirOpt(k, v string, dir *string, workTreeGiven, gitDirGiven *bool) {
	switch k {
	case "--work-tree":
		*workTreeGiven = true
		*dir = resolveDir(*dir, v)
	case "--git-dir":
		*gitDirGiven = true
	}
}

// protectedBranch: the deploy branches no run may push to.
func protectedBranch(name string) bool {
	name = strings.TrimPrefix(strings.TrimPrefix(name, "refs/heads/"), "heads/")
	return name == "staging" || name == "main" || name == "develop" || strings.HasPrefix(name, "release")
}

// push checks the arguments of `git push` (after "push").
func (g *bashChecker) push(args []string) {
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--all" || a == "--mirror" || a == "--branches":
			g.block("git push " + a + " would push protected branches; push the job branch by name")
			return
		case a == "-o" || a == "--push-option" || a == "--receive-pack" || a == "--exec" || a == "--repo":
			i++
		case a == "--":
			pos = append(pos, args[i+1:]...)
			i = len(args)
		case strings.HasPrefix(a, "-"):
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) > 0 {
		pos = pos[1:] // the remote
	}
	for _, spec := range pos {
		spec = strings.TrimPrefix(spec, "+")
		dst := spec
		if _, after, ok := strings.Cut(spec, ":"); ok {
			dst = after
		}
		if strings.ContainsAny(dst, "*?[") || protectedBranch(dst) {
			g.block("git push to " + dst + " is blocked: staging, main, develop and release* are changed only by a merged PR")
			return
		}
	}
}

// gh checks one `gh ...` command: merging a PR is the user's decision.
func (g *bashChecker) gh(args []string) {
	var pos []string
	for i := 0; i < len(args) && len(pos) < 2; i++ {
		switch a := args[i]; {
		case a == "-R" || a == "--repo":
			i++
		case strings.HasPrefix(a, "-"):
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) == 2 && pos[0] == "pr" && pos[1] == "merge" {
		g.block("gh pr merge is blocked: merging is the user's decision")
	}
}
