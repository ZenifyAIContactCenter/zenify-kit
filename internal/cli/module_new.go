package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/modules"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/profiles"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/ui"
)

var (
	moduleNewNameRE = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)
	githubRemoteRE  = regexp.MustCompile(`^(?:https://(?:[^@/\s]+@)?|ssh://git@|git@)github\.com[:/]([A-Za-z0-9._-]+/[A-Za-z0-9._-]+?)(?:\.git)?/?$`)
)

// lockTimeout bounds the lockfile command, the only step that needs the network.
const lockTimeout = 5 * time.Minute

type moduleNewOptions struct {
	repo, name, lang, runtime, goModule string
}

// newModuleNewCmd builds `zenify module new <path> --lang <l>`: it scaffolds a
// strict module at <path> and registers it in .github/modules.json.
func newModuleNewCmd() *cobra.Command {
	var o moduleNewOptions
	c := &cobra.Command{
		Use:   "new <path> --lang <python|typescript|go|shell>",
		Short: "tạo module strict mới: config, AGENTS.md, một test thật, lockfile, dòng đăng ký", //znf:allow-lang
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) != 1 {
				return inputErr(fmt.Errorf("module new takes exactly one <path>, got %d", len(args)))
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return runModuleNew(cmd, args[0], o)
		},
	}
	c.Flags().StringVar(&o.repo, "repo", "", "thư mục nằm trong repo (mặc định: thư mục hiện tại); <path> tính từ gốc git của repo")               //znf:allow-lang
	c.Flags().StringVar(&o.lang, "lang", "", "ngôn ngữ của module: python, typescript, go hoặc shell (bắt buộc)")                                  //znf:allow-lang
	c.Flags().StringVar(&o.name, "name", "", "tên module trong manifest (mặc định: tên thư mục cuối của <path>)")                                  //znf:allow-lang
	c.Flags().StringVar(&o.runtime, "runtime", "", "phiên bản runtime CI dựng cho module (mặc định theo profile)")                                 //znf:allow-lang
	c.Flags().StringVar(&o.goModule, "go-module", "", "import path của module Go (mặc định: github.com/<owner>/<repo>/<path> theo remote origin)") //znf:allow-lang
	return c
}

func runModuleNew(cmd *cobra.Command, arg string, o moduleNewOptions) error {
	repo, err := modulesRepo(o.repo)
	if err != nil {
		return err
	}
	rel, err := moduleNewPath(repo, arg)
	if err != nil {
		return inputErr(err)
	}
	mod, p, err := moduleNewModule(rel, o)
	if err != nil {
		return inputErr(err)
	}
	goModule := o.goModule
	if goModule == "" && p.Lang == "go" {
		goModule = defaultGoModule(repo, rel)
	}
	scaffold, err := profiles.Scaffold(p, mod, profiles.ScaffoldOptions{GoModule: goModule})
	if err != nil {
		return inputErr(err)
	}
	rendered, err := profiles.Render(p, mod)
	if err != nil {
		return inputErr(err)
	}
	files := moduleNewFiles(scaffold, rendered)

	// The snapshot of the manifest is taken before Load reads it, so a change in between is caught at write time.
	rb := newModuleNewRollback(repo, rel)
	// modules.Load looks at the manifest file only; a symlinked .github would send the write elsewhere.
	if fi, lerr := os.Lstat(filepath.Join(repo, filepath.Dir(filepath.FromSlash(modules.ManifestPath)))); lerr == nil && !fi.IsDir() {
		return inputErr(fmt.Errorf("%s is a symlink or a file, not a directory: replace it with the real directory before adding a module", path.Dir(modules.ManifestPath)))
	}
	m, err := modules.Load(repo)
	switch {
	case errors.Is(err, os.ErrNotExist):
		m = modules.Manifest{Version: modules.SchemaVersion}
	case err != nil:
		return inputErr(err)
	}
	if err := moduleNewConflicts(repo, rel, mod, files, m); err != nil {
		return inputErr(err)
	}
	// Files `modules check` cannot classify (AGENTS.md, package.json, go.mod) are
	// listed as non-code, so the new module passes the check once it is tracked.
	for _, name := range p.NonCodeFiles() {
		if g := rel + "/" + name; !matchesAnyGlob(m.NonCode, g) {
			m.NonCode = append(m.NonCode, g)
		}
	}
	m.Modules = append(m.Modules, mod)
	out, err := modules.Marshal(m)
	if err != nil {
		return err
	}

	for _, f := range files {
		if err := rb.write(f); err != nil {
			return rb.undo(err)
		}
	}
	if err := rb.writeManifest(out); err != nil {
		return rb.undo(err)
	}

	u := uiOut(cmd)
	for _, f := range files {
		u.Step(ui.StatusOK, "created", f.Path)
	}
	u.Step(ui.StatusOK, "registered module "+mod.Name, modules.ManifestPath+" ("+p.Name+"@"+p.Version+")")
	if lock := p.LockCommand(); lock != "" {
		if err := runLockCommand(cmd, filepath.Join(repo, filepath.FromSlash(rel)), lock); err != nil {
			return exitcode.New(exitcode.Fail, fmt.Errorf("the module is written but its lockfile is not: run `%s` in %s, commit the result, then run: zenify modules check\n%w", lock, rel, err))
		}
		lockPath := path.Join(rel, p.LockfileName())
		if _, err := os.Stat(filepath.Join(repo, filepath.FromSlash(lockPath))); err != nil {
			return exitcode.New(exitcode.Fail, fmt.Errorf("the module is written but %s was not created: `%s` succeeded without writing it, which happens when npm treats a directory above the module as the workspace root and writes its lockfile there (check `git status` at the repo root). Fix that, then run: zenify modules check", lockPath, lock))
		}
		u.Step(ui.StatusOK, "created", lockPath)
	}
	u.Note("next: zenify modules check")
	return nil
}

// moduleNewPath turns the <path> argument into a clean repo-relative slash
// path of a directory that can hold a module.
func moduleNewPath(repo, arg string) (string, error) {
	repoReal, err := filepath.EvalSymlinks(repo)
	if err != nil {
		return "", err
	}
	p := arg
	if filepath.IsAbs(p) {
		resolved, err := resolveExisting(p)
		if err != nil {
			return "", fmt.Errorf("<path> %q cannot be resolved: %w", arg, err)
		}
		r, err := filepath.Rel(repoReal, resolved)
		if err != nil {
			return "", err
		}
		p = r
	}
	rel := path.Clean(filepath.ToSlash(p))
	switch {
	case rel == "." || rel == ".." || strings.HasPrefix(rel, "../"):
		return "", fmt.Errorf("<path> %q must be a directory inside the repo, not the repo itself or outside it", arg)
	case strings.ContainsAny(rel, `*?[{\`):
		return "", fmt.Errorf("<path> %q must not contain glob characters", arg)
	}
	// Files are written below the repo root by path; a symlink in <path> would send them elsewhere.
	want := filepath.Join(repoReal, filepath.FromSlash(rel))
	real, err := resolveExisting(want)
	switch {
	case err != nil:
		return "", fmt.Errorf("<path> %q cannot be resolved (a dangling or looping symlink?): %w", arg, err)
	case real != want:
		return "", fmt.Errorf("<path> %q passes through a symlink (it resolves to %s): give the real directory", arg, real)
	}
	entries, err := os.ReadDir(filepath.Join(repo, filepath.FromSlash(rel)))
	switch {
	case err == nil && len(entries) > 0:
		return "", fmt.Errorf("%s already exists and is not empty: `module new` only creates a new module; to register code that exists, run `zenify module add`", rel)
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return "", fmt.Errorf("%s cannot be used as a module directory (a file is in the way, or it cannot be read): %w", rel, err)
	}
	return rel, nil
}

// resolveExisting resolves the symlinks in the longest prefix of p that exists
// and appends the rest, so a path is compared by where it really points. A
// prefix that exists but cannot be resolved (a dangling or looping symlink) is
// an error.
func resolveExisting(p string) (string, error) {
	rest := ""
	for cur := p; ; {
		if _, err := os.Lstat(cur); err == nil {
			real, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return "", err
			}
			return filepath.Join(real, rest), nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p, nil
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

func moduleNewModule(rel string, o moduleNewOptions) (modules.Module, profiles.Profile, error) {
	var zero profiles.Profile
	if o.lang == "" {
		return modules.Module{}, zero, fmt.Errorf("--lang is required, one of: %s", strings.Join(strictLangs(), ", "))
	}
	p, ok := profiles.Lookup(o.lang + "-strict")
	if !ok {
		return modules.Module{}, zero, fmt.Errorf("there is no strict profile for %q (have: %s); a new language needs a PR to zenify-kit that adds its profile", o.lang, strings.Join(strictLangs(), ", "))
	}
	name := o.name
	if name == "" {
		name = path.Base(rel)
	}
	if !moduleNewNameRE.MatchString(name) {
		return modules.Module{}, zero, fmt.Errorf("module name %q must match %s: pass --name", name, moduleNewNameRE)
	}
	runtime := o.runtime
	if runtime == "" {
		runtime = p.DefaultRuntime()
	}
	mod := modules.Module{
		Name:    name,
		Include: []string{rel + "/**"},
		Lang:    p.Lang,
		Profile: p.Name,
		Runtime: runtime,
	}
	if lock := p.LockfileName(); lock != "" {
		mod.Lockfile = rel + "/" + lock
	}
	return mod, p, nil
}

func strictLangs() []string {
	var out []string
	for _, n := range profiles.Names() {
		if p, ok := profiles.Lookup(n); ok && p.Strict {
			out = append(out, p.Lang)
		}
	}
	return out
}

// moduleNewFiles merges the scaffold with the rendered config, scaffold first.
func moduleNewFiles(scaffold []profiles.File, rendered map[string][]byte) []profiles.File {
	files := append([]profiles.File(nil), scaffold...)
	var paths []string
	for p := range rendered {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		files = append(files, profiles.File{Path: p, Content: rendered[p]})
	}
	return files
}

// moduleNewConflicts refuses a module whose name or files another module
// already claims, so the manifest never has a file in two modules.
func moduleNewConflicts(repo, rel string, mod modules.Module, files []profiles.File, m modules.Manifest) error {
	for _, existing := range m.Modules {
		if existing.Name == mod.Name {
			return fmt.Errorf("module %q is already registered in %s: pick another --name", mod.Name, modules.ManifestPath)
		}
		for _, g := range existing.Include {
			for _, f := range files {
				if modules.MatchGlob(g, f.Path) {
					return fmt.Errorf("%s is already claimed by module %q (include %q): choose a path outside it", f.Path, existing.Name, g)
				}
			}
			if dir := globDir(g); dir != "" && strings.HasPrefix(dir+"/", rel+"/") {
				return fmt.Errorf("module %q (include %q) already lives under %s: choose another path", existing.Name, g, rel)
			}
		}
	}
	for _, f := range files {
		if _, err := os.Lstat(filepath.Join(repo, filepath.FromSlash(f.Path))); err == nil {
			return fmt.Errorf("%s already exists: `module new` does not overwrite", f.Path)
		}
	}
	return nil
}

// globDir is the wildcard-free directory a glob starts with ("" if none).
func globDir(g string) string {
	segs := strings.Split(g, "/")
	var dirs []string
	for i, s := range segs {
		if strings.ContainsAny(s, `*?[{\`) || i == len(segs)-1 {
			break
		}
		dirs = append(dirs, s)
	}
	return strings.Join(dirs, "/")
}

func moduleNewWrite(repo string, f profiles.File) error {
	full := filepath.Join(repo, filepath.FromSlash(f.Path))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil { //nolint:gosec // G301 -- repo directories are world-readable like any tracked path
		return err
	}
	mode := os.FileMode(0o644)
	if f.Exec {
		mode = 0o755
	}
	return os.WriteFile(full, f.Content, mode) //nolint:gosec // G306 -- tracked repo files are world-readable; scripts need the exec bit
}

// matchesAnyGlob reports whether file matches one of the globs.
func matchesAnyGlob(globs []string, file string) bool {
	for _, g := range globs {
		if modules.MatchGlob(g, file) {
			return true
		}
	}
	return false
}

// moduleNewRollback records what `module new` writes so a failed write leaves
// nothing behind: the directories it creates are removed whole, and when the
// module directory already existed (empty) only the files it wrote are.
type moduleNewRollback struct {
	repo, rel string
	top       string   // the shallowest part of rel that did not exist, "" when rel existed
	written   []string // absolute paths of the files written so far
	ghDir     string   // the manifest's directory, when this command created it
	manifest  []byte   // the manifest as it was when the command started, nil when absent
}

func newModuleNewRollback(repo, rel string) *moduleNewRollback {
	rb := &moduleNewRollback{repo: repo, rel: rel}
	rb.manifest, _ = os.ReadFile(filepath.Join(repo, filepath.FromSlash(modules.ManifestPath))) //nolint:gosec // G304 -- fixed manifest path under the resolved repo root
	parts := strings.Split(rel, "/")
	for i := range parts {
		p := strings.Join(parts[:i+1], "/")
		if _, err := os.Lstat(filepath.Join(repo, filepath.FromSlash(p))); errors.Is(err, os.ErrNotExist) {
			rb.top = p
			break
		}
	}
	return rb
}

func (r *moduleNewRollback) write(f profiles.File) error {
	r.written = append(r.written, filepath.Join(r.repo, filepath.FromSlash(f.Path)))
	return moduleNewWrite(r.repo, f)
}

// writeManifest replaces the manifest atomically: a failure leaves the old file as it was.
func (r *moduleNewRollback) writeManifest(content []byte) error {
	full := filepath.Join(r.repo, filepath.FromSlash(modules.ManifestPath))
	dir := filepath.Dir(full)
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		r.ghDir = dir
	}
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // G301 -- repo directories are world-readable like any tracked path
		return err
	}
	// Another `zenify module new` or `module add` may have replaced the manifest while the
	// scaffold was written; replacing it now would drop that registration.
	if cur, rerr := os.ReadFile(full); (rerr != nil && !errors.Is(rerr, os.ErrNotExist)) || !bytes.Equal(cur, r.manifest) { //nolint:gosec // G304 -- fixed manifest path under the resolved repo root
		return fmt.Errorf("%s changed while the module was being written (another zenify command?): run `zenify module new` again", modules.ManifestPath)
	}
	tmp, err := os.CreateTemp(dir, ".modules-*.json")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(content)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr, os.Chmod(tmp.Name(), 0o644)); err != nil { //nolint:gosec // G302 -- a tracked repo file is world-readable
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), full); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

// undo removes what was written and returns cause, saying so.
func (r *moduleNewRollback) undo(cause error) error {
	if r.ghDir != "" {
		_ = os.Remove(r.ghDir) // only succeeds when empty
	}
	// Only what this command wrote goes: its files, then each directory above them that is now
	// empty, up to (and including) the shallowest directory it created. A directory another
	// process put something into is left alone.
	root := filepath.Join(r.repo, filepath.FromSlash(r.rel))
	if r.top != "" {
		root = filepath.Dir(filepath.Join(r.repo, filepath.FromSlash(r.top)))
	}
	var failed []string
	for _, f := range r.written {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			failed = append(failed, f)
			continue
		}
		for d := filepath.Dir(f); d != root && strings.HasPrefix(d, root); d = filepath.Dir(d) {
			if err := os.Remove(d); err != nil && !errors.Is(err, os.ErrNotExist) { // not empty
				break
			}
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("%w (these files could not be removed: %s)", cause, strings.Join(failed, ", "))
	}
	return fmt.Errorf("%w (the files this command wrote were removed)", cause)
}

// defaultGoModule is github.com/<owner>/<repo>/<rel> from the origin remote, or
// "" when origin is missing or is not on GitHub (the caller then asks for the flag).
func defaultGoModule(repo, rel string) string {
	out, err := exec.Command("git", "-C", repo, "remote", "get-url", "origin").Output() //nolint:gosec // G204 -- fixed git subcommand, repo is a resolved directory
	if err != nil {
		return ""
	}
	m := githubRemoteRE.FindStringSubmatch(strings.TrimSpace(string(out)))
	if m == nil {
		return ""
	}
	return "github.com/" + m[1] + "/" + rel
}

func runLockCommand(cmd *cobra.Command, dir, lock string) error {
	parent := cmd.Context()
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, lockTimeout)
	defer cancel()
	c := exec.CommandContext(ctx, "sh", "-c", lock) //nolint:gosec // G204 -- the command is a constant of the embedded profile
	c.Dir = dir
	c.Stdout = cmd.ErrOrStderr()
	c.Stderr = cmd.ErrOrStderr()
	c.WaitDelay = 5 * time.Second // a child of sh that outlives the kill must not hold Wait open
	return c.Run()
}
