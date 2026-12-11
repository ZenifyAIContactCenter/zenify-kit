package agentseat

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// bashGuard is a best-effort tripwire against mistakes and naive injected commands. It is NOT a security boundary:
// on Linux without Claude's sandbox a determined process can always get around a string parser (an interpreter,
// a compiled helper, a file written earlier). So whatever the parser cannot resolve with certainty FAILS CLOSED: the
// command is blocked and the message tells the agent to run the plain command form from inside the worktree. The
// guard does not try to enumerate every trick. The sandbox and the deny rules stay as the other layers.
//
// It blocks a Bash command that would (a) run a mutating git command with its effective repo dir outside the run's
// worktree, (b) push anywhere but the job's own branch, (c) merge a PR or move a ref through the GitHub API, (d) mention
// the repo's main checkout, (e) write the git hooks or config. It parses tokens (quotes, `cd x &&`, `git -C x`,
// `sh -c '...'`, script files), it does not regex the whole string.
func bashGuard(cmd, cwd string, ri RunInfo) (string, bool) {
	if strings.TrimSpace(cmd) == "" {
		return "", false
	}
	if cwd == "" {
		cwd = ri.workspaceRoot() // the session runs at the workspace root, not in the worktree
	}
	if ri.MainCheckout != "" && mentionsPath(cmd, ri.MainCheckout) {
		return "zenify guard: the command touches the repo's main checkout " + ri.MainCheckout + "; work only in the worktree " + ri.Worktree, true
	}
	g := &bashChecker{ri: ri}
	g.run(cmd, cwd, 0)
	return g.msg, g.msg != ""
}

// workspaceRoot is the workspace the session runs at: recorded, else the parent of the repos/ dir of the main checkout.
func (ri RunInfo) workspaceRoot() string {
	if ri.Workspace != "" {
		return ri.Workspace
	}
	if ri.MainCheckout != "" {
		if parent := filepath.Dir(ri.MainCheckout); filepath.Base(parent) == "repos" {
			return filepath.Dir(parent)
		}
	}
	return ""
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
	// gitEnv is set once any word in the command assigns GIT_DIR, GIT_WORK_TREE, GIT_CONFIG* or GIT_INDEX_FILE.
	gitEnv bool
}

func (g *bashChecker) block(msg string) {
	if g.msg == "" {
		g.msg = "zenify guard: " + msg
	}
}

// failClosed blocks what the guard cannot resolve with certainty.
func (g *bashChecker) failClosed(what string) {
	g.block(what + " cannot be inspected, so it is blocked; run the plain command form from inside the worktree " + g.ri.Worktree)
}

// unknown marks the place of a command substitution; a word holding it, `$` or a backtick cannot be resolved.
const unknown = "\x01"

func unknownWord(s string) bool { return strings.ContainsAny(s, "$`"+unknown) }

var subshellRE = regexp.MustCompile("\\$\\(([^()]*)\\)|`([^`]*)`")

const (
	openMark  = "\x00("
	closeMark = "\x00)"
)

// tokenize splits cmd into commands (separated by ; && || | & newline and parentheses), each a word list with
// quotes removed. A ( or ) is a segment of its own (openMark, closeMark) so a caller can scope `(cd x)`. An
// unterminated quote ends the word at the end of the text.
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
		case c == '(' || c == ')':
			endSeg()
			if c == '(' {
				segs = append(segs, []string{openMark})
			} else {
				segs = append(segs, []string{closeMark})
			}
		case c == ';' || c == '|' || c == '&' || c == '\n':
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
var gitEnvRE = regexp.MustCompile(`^(GIT_DIR|GIT_WORK_TREE|GIT_INDEX_FILE|GIT_CONFIG[A-Z_0-9]*)=`)

// skippable words that precede the real command.
var wrapperWords = map[string]bool{
	"sudo": true, "env": true, "command": true, "nohup": true, "time": true, "exec": true, "nice": true, "builtin": true,
	"then": true, "do": true, "else": true, "if": true, "while": true, "until": true, "{": true, "}": true, "!": true,
}

// wrapperCmds run the command that follows their own options.
var wrapperCmds = map[string]bool{"xargs": true, "timeout": true, "ionice": true, "setsid": true, "stdbuf": true, "watch": true, "chroot": true}

// harmless commands only print their words: `echo git push` is not a git command.
var harmless = map[string]bool{
	"echo": true, "printf": true, "cat": true, "ls": true, "grep": true, "egrep": true, "rg": true, "head": true,
	"tail": true, "wc": true, "man": true, "which": true, "type": true, "test": true, "true": true, "false": true,
	"sleep": true, "pwd": true, "date": true,
}

var shells = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true}

// writers are commands whose arguments may be written to.
var writers = map[string]bool{
	"tee": true, "cp": true, "mv": true, "install": true, "ln": true, "rm": true, "dd": true, "touch": true,
	"chmod": true, "truncate": true, "rsync": true, "sed": true, "unlink": true, "mkdir": true,
}

// flatten replaces every command substitution by the unknown marker (its text is checked on its own).
func flatten(cmd string) string {
	for i := 0; i < 8; i++ {
		n := subshellRE.ReplaceAllString(cmd, unknown)
		if n == cmd {
			break
		}
		cmd = n
	}
	return cmd
}

// run checks cmd starting in cwd; "" is an unknown directory. depth bounds the recursion into sh -c, $(...) and scripts.
func (g *bashChecker) run(cmd, cwd string, depth int) {
	if depth > 4 {
		g.failClosed("a command nested this deep")
		return
	}
	for _, m := range subshellRE.FindAllStringSubmatch(cmd, -1) {
		g.run(m[1]+m[2], cwd, depth+1)
	}
	var stack []string // the cwd to return to at each ")": a (...) group does not leak its cd
	for _, seg := range tokenize(flatten(cmd)) {
		switch {
		case len(seg) == 1 && seg[0] == openMark:
			stack = append(stack, cwd)
		case len(seg) == 1 && seg[0] == closeMark:
			if n := len(stack); n > 0 {
				cwd, stack = stack[n-1], stack[:n-1]
			}
		default:
			cwd = g.segment(seg, cwd, depth)
		}
	}
}

// segment checks one command and returns the cwd after it.
func (g *bashChecker) segment(seg []string, cwd string, depth int) string {
	for _, t := range seg {
		if gitEnvRE.MatchString(t) {
			g.gitEnv = true
		}
	}
	g.writes(seg, cwd)
	g.mentionsMain(seg, cwd)
	rest := seg
	for len(rest) > 0 && (wrapperWords[rest[0]] || envAssignRE.MatchString(rest[0])) {
		rest = rest[1:]
	}
	if len(rest) == 0 {
		return cwd
	}
	head := filepath.Base(rest[0])
	if head == "cd" || head == "pushd" {
		return g.cd(cwd, rest[1:])
	}
	if harmless[head] {
		return cwd
	}
	// Where a nested command may sit: right after the wrappers, or anywhere when a wrapper command runs it.
	from := len(seg) - len(rest)
	to := from + 1
	if wrapperCmds[head] || wrapperWords[filepath.Base(seg[0])] {
		to = len(seg)
	}
	for k := from; k < to; k++ {
		name := filepath.Base(seg[k])
		switch {
		case name == "eval":
			g.failClosed("eval")
			return cwd
		case name == "source" || name == ".":
			if k+1 < len(seg) {
				g.inspectFile(seg[k+1], cwd, depth)
			}
			return cwd
		case shells[name]:
			g.shell(seg[k+1:], cwd, depth)
			return cwd
		}
	}
	if strings.Contains(rest[0], "/") && head != "git" && head != "gh" {
		g.execFile(rest[0], cwd, depth)
	}
	// A git or gh word anywhere starts that command, whatever precedes it (nice -n 0 git, env -u X git, xargs git).
	for k, t := range seg {
		switch filepath.Base(t) {
		case "git":
			g.git(seg[k+1:], cwd)
			return cwd
		case "gh":
			g.gh(seg[k+1:])
			return cwd
		}
	}
	return cwd
}

// shell checks the arguments of sh/bash/zsh: -c text is checked as a command, a script file is read, stdin is refused.
func (g *bashChecker) shell(args []string, cwd string, depth int) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-o" || a == "+o" || a == "--rcfile" || a == "--init-file":
			i++
		case strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.Contains(a, "c"):
			if i+1 >= len(args) {
				return
			}
			if unknownWord(args[i+1]) {
				g.failClosed("a shell -c command built from a substitution or variable")
				return
			}
			g.run(args[i+1], cwd, depth+1)
			return
		case strings.HasPrefix(a, "-") || strings.HasPrefix(a, "+"):
		default:
			g.inspectFile(a, cwd, depth)
			return
		}
	}
	g.failClosed("a shell reading its commands from stdin")
}

// inspectFile reads a script that is about to run and checks its text as a command; unreadable means blocked.
func (g *bashChecker) inspectFile(path, cwd string, depth int) {
	text, ok := g.readScript(path, cwd)
	if !ok {
		return
	}
	g.run(text, cwd, depth+1)
}

func (g *bashChecker) readScript(path, cwd string) (string, bool) {
	if unknownWord(path) {
		g.failClosed("a script whose path is built from a substitution or variable")
		return "", false
	}
	p := path
	if !filepath.IsAbs(p) {
		p = resolveDir(cwd, p)
	}
	if p == "" {
		g.failClosed("the script " + path)
		return "", false
	}
	b, err := os.ReadFile(p) //nolint:gosec // G304 -- reading the script the agent is about to run, to inspect it
	if err != nil || len(b) > 256<<10 {
		g.failClosed("the script " + path + " (missing, unreadable or large)")
		return "", false
	}
	return string(b), true
}

// execFile checks a path run as a command: a shell script is inspected, another file is left alone, a missing one
// blocked (the same command line may be about to write it).
func (g *bashChecker) execFile(path, cwd string, depth int) {
	if unknownWord(path) {
		g.failClosed("a command whose path is built from a substitution or variable")
		return
	}
	p := path
	if !filepath.IsAbs(p) {
		p = resolveDir(cwd, p)
	}
	if p == "" {
		g.failClosed("the command " + path)
		return
	}
	fi, err := os.Stat(p)
	if err != nil {
		if os.IsNotExist(err) {
			g.failClosed("the command " + path + " (it does not exist yet)")
		}
		return
	}
	if !fi.Mode().IsRegular() || fi.Size() > 256<<10 {
		return // a binary or a big file: not read
	}
	b, err := os.ReadFile(p) //nolint:gosec // G304 -- the file the agent is about to run, read to inspect it
	if err != nil {
		return
	}
	first, _, _ := strings.Cut(string(b), "\n")
	if strings.HasPrefix(first, "#!") && strings.Contains(first, "sh") {
		g.run(string(b), cwd, depth+1)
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
	if dir == "" || dir == "-" || cwd == "" || strings.ContainsAny(dir, "$`~*?[\x01") {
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

// mentionsMain blocks a word that names the repo's main checkout: absolute, relative to the cwd, or relative to the
// workspace (`repos/<repo>`, or `<repo>` from the workspace root).
func (g *bashChecker) mentionsMain(seg []string, cwd string) {
	if g.ri.MainCheckout == "" {
		return
	}
	main := resolveReal(g.ri.MainCheckout)
	wt := ""
	if g.ri.Worktree != "" {
		wt = resolveReal(g.ri.Worktree)
	}
	ws := g.ri.workspaceRoot()
	for _, tok := range seg {
		if len(tok) > 2000 || strings.Contains(tok, unknown) {
			continue
		}
		parts := []string{tok}
		if _, v, ok := strings.Cut(tok, "="); ok {
			parts = append(parts, v)
		}
		for _, p := range parts {
			if p == "" || strings.HasPrefix(p, "-") {
				continue
			}
			var cands []string
			switch {
			case filepath.IsAbs(p):
				cands = []string{p}
			default:
				if cwd != "" && (strings.Contains(p, "/") || p == ".." || (ws != "" && (cwd == ws || cwd == filepath.Join(ws, "repos")))) { // a bare word is a path only where repos live
					cands = append(cands, filepath.Join(cwd, p))
				}
				if ws != "" && (cwd == "" || cwd == ws) {
					cands = append(cands, filepath.Join(ws, p), filepath.Join(ws, "repos", p))
				}
			}
			for _, c := range cands {
				rc := resolveReal(c)
				if within(main, rc) && !(wt != "" && within(wt, rc)) {
					g.block("the command touches the repo's main checkout " + g.ri.MainCheckout + "; work only in the worktree " + g.ri.Worktree)
					return
				}
			}
		}
	}
}

var redirRE = regexp.MustCompile(`^(?:[0-9]*|&)>>?\|?(.*)$`)

// writes blocks a redirection or a writing command aimed at the git hooks or config of the repository.
func (g *bashChecker) writes(seg []string, cwd string) {
	rest := seg
	for len(rest) > 0 && (wrapperWords[rest[0]] || envAssignRE.MatchString(rest[0])) {
		rest = rest[1:]
	}
	writer := len(rest) > 0 && writers[filepath.Base(rest[0])]
	headIdx := len(seg) - len(rest)
	for i, t := range seg {
		if m := redirRE.FindStringSubmatch(t); m != nil {
			target := m[1]
			if target == "" && i+1 < len(seg) {
				target = seg[i+1]
			}
			g.writeTarget(target, cwd)
		} else if writer && i > headIdx {
			if _, v, ok := strings.Cut(t, "="); ok {
				g.writeTarget(v, cwd)
			}
			if !strings.HasPrefix(t, "-") {
				g.writeTarget(t, cwd)
			}
		}
	}
}

func (g *bashChecker) writeTarget(t, cwd string) {
	if t == "" || strings.HasPrefix(t, "&") {
		return
	}
	lower := strings.ToLower(t)
	if strings.Contains(t, unknown) || strings.Contains(t, "`") || (strings.Contains(t, "$") && (strings.Contains(lower, "hooks") || strings.Contains(lower, "config"))) {
		g.failClosed("a write target built from a substitution (it may be the git hooks or config)")
		return
	}
	if strings.Contains(t, "$") {
		return
	}
	p := t
	if !filepath.IsAbs(p) {
		if cwd == "" {
			return
		}
		p = filepath.Join(cwd, p)
	}
	real := resolveReal(p)
	slashed := filepath.ToSlash(real)
	if strings.Contains(slashed, "/.git/hooks/") || strings.HasSuffix(slashed, "/.git/hooks") || strings.HasSuffix(slashed, "/.git/config") {
		g.block("writing " + t + " (a git hook or config of the repository) is blocked")
		return
	}
	if g.ri.GitCommonDir != "" {
		common := resolveReal(g.ri.GitCommonDir)
		if within(filepath.Join(common, "hooks"), real) || samePath(real, filepath.Join(common, "config")) {
			g.block("writing " + t + " (a git hook or config of the repository) is blocked")
		}
	}
}

// mutatingGit changes the repository it runs in: only allowed with its effective dir inside the worktree.
var mutatingGit = map[string]bool{
	"switch": true, "checkout": true, "stash": true, "reset": true, "clean": true, "restore": true, "commit": true,
	"merge": true, "rebase": true, "pull": true, "cherry-pick": true, "am": true,
	"add": true, "revert": true, "rm": true, "mv": true, "notes": true,
}

// sharedGit changes the shared repository state (refs, config, remotes, submodules) whatever the dir: never allowed.
var sharedGit = map[string]bool{"update-ref": true, "filter-branch": true, "replace": true, "submodule": true}

// readOnlyGit may run with global options such as -c or --git-dir.
var readOnlyGit = map[string]bool{
	"log": true, "status": true, "diff": true, "show": true, "rev-parse": true, "ls-files": true, "ls-tree": true,
	"cat-file": true, "blame": true, "describe": true, "rev-list": true, "grep": true, "shortlog": true, "show-ref": true,
	"diff-tree": true, "diff-index": true, "merge-base": true, "name-rev": true, "for-each-ref": true,
}

// git checks one `git ...` command (args after "git").
func (g *bashChecker) git(args []string, cwd string) {
	dir := cwd
	workTreeGiven, gitDirGiven, globalOpt := false, false, g.gitEnv
	i := 0
	for ; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-C" && i+1 < len(args):
			i++
			dir = resolveDir(dir, args[i])
		case a == "-c":
			globalOpt = true
			i++
		case strings.HasPrefix(a, "-c") && !strings.HasPrefix(a, "--") && len(a) > 2:
			globalOpt = true
		case a == "--config-env" || a == "--exec-path" || a == "--namespace" || a == "--git-dir" || a == "--work-tree":
			globalOpt = true
			if i+1 < len(args) {
				i++
				g.gitDirOpt(a, args[i], &dir, &workTreeGiven, &gitDirGiven)
			}
		case strings.HasPrefix(a, "--config-env=") || strings.HasPrefix(a, "--exec-path=") || strings.HasPrefix(a, "--namespace="):
			globalOpt = true
		case strings.HasPrefix(a, "--git-dir=") || strings.HasPrefix(a, "--work-tree="):
			globalOpt = true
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
	if globalOpt && !readOnlyGit[sub] {
		g.block("git " + sub + " with -c, --config-env, --git-dir, --work-tree, --namespace or a GIT_* variable could change the repository's config or location, so it is blocked; run the plain command form from inside the worktree " + g.ri.Worktree)
		return
	}
	if sharedGit[sub] {
		g.block("git " + sub + " changes the shared repository state and is blocked")
		return
	}
	mutating := mutatingGit[sub]
	switch sub {
	case "config":
		if !configReadOnly(rest) {
			g.block("git config writes the repository's shared config and is blocked")
			return
		}
	case "symbolic-ref":
		if symbolicRefWrites(rest) {
			g.block("git symbolic-ref changes a ref and is blocked")
			return
		}
	case "remote":
		if len(rest) > 0 && rest[0] != "-v" && rest[0] != "show" && rest[0] != "get-url" && !strings.HasPrefix(rest[0], "-") {
			g.block("git remote " + rest[0] + " changes the remotes and is blocked")
			return
		}
	case "branch":
		for _, r := range rest {
			if r == "-d" || r == "-D" || r == "-m" || r == "-M" || r == "-c" || r == "-C" || r == "--delete" || r == "--move" || r == "--copy" || r == "--force" || r == "-f" {
				mutating = true
			}
		}
	case "worktree":
		if len(rest) > 0 && rest[0] != "list" {
			mutating = true
		}
	case "tag":
		mutating = tagWrites(rest)
	case "gc":
		for _, r := range rest {
			if strings.HasPrefix(r, "--prune") {
				mutating = true
			}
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

func configReadOnly(args []string) bool {
	for _, a := range args {
		switch a {
		case "--get", "--get-all", "--get-regexp", "--get-urlmatch", "--list", "-l":
			return true
		}
	}
	return false
}

func symbolicRefWrites(args []string) bool {
	n := 0
	for _, a := range args {
		switch {
		case a == "-d" || a == "--delete":
			return true
		case !strings.HasPrefix(a, "-"):
			n++
		}
	}
	return n > 1
}

func tagWrites(args []string) bool {
	pos := 0
	for _, a := range args {
		switch {
		case a == "-l" || a == "--list":
			return false
		case a == "-d" || a == "--delete" || a == "-a" || a == "-s" || a == "-f" || a == "-m":
			return true
		case !strings.HasPrefix(a, "-"):
			pos++
		}
	}
	return pos > 0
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

// push checks the arguments of `git push` (after "push"): an explicit `<remote> <branch>` is required, and when the
// job's branch is known that is the only branch it may name.
func (g *bashChecker) push(args []string) {
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--all" || a == "--mirror" || a == "--branches" || a == "--tags" || a == "--delete" || a == "-d" || a == "--prune" || strings.HasPrefix(a, "--delete=") || strings.HasPrefix(a, "--repo="):
			g.block("git push " + a + " is blocked; push the job branch by name: git push origin <branch>")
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
	for _, p := range pos {
		if unknownWord(p) || strings.ContainsAny(p, "*?[{<>") {
			g.failClosed("a git push destination with a variable, substitution, glob or redirection")
			return
		}
	}
	if len(pos) < 2 {
		g.block("git push needs an explicit remote and branch (git push origin " + g.branchOrPlaceholder() + ")")
		return
	}
	if g.ri.Branch != "" && pos[0] != "origin" {
		g.block("git push to " + pos[0] + " is blocked; push to origin")
		return
	}
	for _, spec := range pos[1:] {
		spec = strings.TrimPrefix(spec, "+")
		src, dst := spec, spec
		if before, after, ok := strings.Cut(spec, ":"); ok {
			src, dst = before, after
			if src == "" {
				g.block("git push :" + dst + " deletes a branch and is blocked")
				return
			}
			if dst == "" {
				dst = src
			}
		}
		if protectedBranch(dst) {
			g.block("git push to " + dst + " is blocked: staging, main, develop and release* are changed only by a merged PR")
			return
		}
		if g.ri.Branch != "" && spec != "HEAD" {
			if strings.TrimPrefix(dst, "refs/heads/") != g.ri.Branch {
				g.block("git push to " + dst + " is blocked: this run pushes only its own branch " + g.ri.Branch)
				return
			}
		}
	}
}

func (g *bashChecker) branchOrPlaceholder() string {
	if g.ri.Branch != "" {
		return g.ri.Branch
	}
	return "<branch>"
}

// gh checks one `gh ...` command: merging a PR, or a merge/ref write through the API, is the user's decision.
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
		return
	}
	if len(pos) > 0 && pos[0] == "api" {
		g.ghAPI(args)
	}
}

// ghAPI blocks a `gh api` call that is not an explicit GET and reaches a merge or the git refs.
func (g *bashChecker) ghAPI(args []string) {
	method := ""
	danger := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case (a == "-X" || a == "--method") && i+1 < len(args):
			i++
			method = strings.ToUpper(args[i])
		case strings.HasPrefix(a, "--method="):
			method = strings.ToUpper(strings.TrimPrefix(a, "--method="))
		case strings.HasPrefix(a, "-X") && len(a) > 2:
			method = strings.ToUpper(a[2:])
		case strings.Contains(a, "/merge") || strings.Contains(a, "/git/refs") || strings.Contains(a, "mergePullRequest"):
			danger = true
		case strings.Contains(a, unknown) || strings.Contains(a, "`"):
			danger = true
		}
	}
	if danger && method != "GET" {
		g.block("gh api to a merge or git refs path (or a path built from a substitution) is blocked: merging and ref changes are the user's decision")
	}
}
