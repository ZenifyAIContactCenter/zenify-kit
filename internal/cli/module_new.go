package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/gitx"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/modules"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/profiles"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/ui"
)

var moduleNewNameRE = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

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
				return moduleNewInputErr(fmt.Errorf("module new takes exactly one <path>, got %d", len(args)))
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return runModuleNew(cmd, args[0], o)
		},
	}
	c.Flags().StringVar(&o.repo, "repo", ".", "thư mục repo; <path> tính từ đây")                                                                  //znf:allow-lang
	c.Flags().StringVar(&o.lang, "lang", "", "ngôn ngữ của module: python, typescript, go hoặc shell (bắt buộc)")                                  //znf:allow-lang
	c.Flags().StringVar(&o.name, "name", "", "tên module trong manifest (mặc định: tên thư mục cuối của <path>)")                                  //znf:allow-lang
	c.Flags().StringVar(&o.runtime, "runtime", "", "phiên bản runtime CI dựng cho module (mặc định theo profile)")                                 //znf:allow-lang
	c.Flags().StringVar(&o.goModule, "go-module", "", "import path của module Go (mặc định: github.com/<owner>/<repo>/<path> theo remote origin)") //znf:allow-lang
	return c
}

func moduleNewInputErr(err error) error { return exitcode.New(exitcode.BadArgs, err) }

func runModuleNew(cmd *cobra.Command, arg string, o moduleNewOptions) error {
	repo, err := filepath.Abs(o.repo)
	if err != nil {
		return moduleNewInputErr(err)
	}
	if fi, err := os.Stat(repo); err != nil || !fi.IsDir() {
		return moduleNewInputErr(fmt.Errorf("--repo %s is not a directory", o.repo))
	}
	rel, err := moduleNewPath(repo, arg)
	if err != nil {
		return moduleNewInputErr(err)
	}
	mod, p, err := moduleNewModule(rel, o)
	if err != nil {
		return moduleNewInputErr(err)
	}
	goModule := o.goModule
	if goModule == "" && p.Lang == "go" {
		goModule = defaultGoModule(repo, rel)
	}
	scaffold, err := profiles.Scaffold(p, mod, profiles.ScaffoldOptions{GoModule: goModule})
	if err != nil {
		return moduleNewInputErr(err)
	}
	rendered, err := profiles.Render(p, mod)
	if err != nil {
		return moduleNewInputErr(err)
	}
	files := moduleNewFiles(scaffold, rendered)

	m, err := modules.Load(repo)
	switch {
	case errors.Is(err, os.ErrNotExist):
		m = modules.Manifest{Version: modules.SchemaVersion}
	case err != nil:
		return moduleNewInputErr(err)
	}
	if err := moduleNewConflicts(repo, rel, mod, files, m); err != nil {
		return moduleNewInputErr(err)
	}

	for _, f := range files {
		if err := moduleNewWrite(repo, f); err != nil {
			return err
		}
	}
	m.Modules = append(m.Modules, mod)
	out, err := modules.Marshal(m)
	if err != nil {
		return err
	}
	if err := moduleNewWrite(repo, profiles.File{Path: modules.ManifestPath, Content: out}); err != nil {
		return err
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
		u.Step(ui.StatusOK, "created", path.Join(rel, p.LockfileName()))
	}
	u.Note("next: zenify modules check")
	return nil
}

// moduleNewPath turns the <path> argument into a clean repo-relative slash
// path of a directory that can hold a module.
func moduleNewPath(repo, arg string) (string, error) {
	p := arg
	if filepath.IsAbs(p) {
		r, err := filepath.Rel(repo, p)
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
	if entries, err := os.ReadDir(filepath.Join(repo, filepath.FromSlash(rel))); err == nil && len(entries) > 0 {
		return "", fmt.Errorf("%s already exists and is not empty: `module new` only creates a new module; to register code that exists, run `zenify module add`", rel)
	}
	return rel, nil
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

// defaultGoModule is github.com/<owner>/<repo>/<rel> from the origin remote, or
// "" when origin is missing or is not on GitHub (the caller then asks for the flag).
func defaultGoModule(repo, rel string) string {
	out, err := exec.Command("git", "-C", repo, "remote", "get-url", "origin").Output() //nolint:gosec // G204 -- fixed git subcommand, repo is a resolved directory
	if err != nil || !strings.Contains(string(out), "github.com") {
		return ""
	}
	return "github.com/" + gitx.NormalizeRemote(string(out), nil) + "/" + rel
}

func runLockCommand(cmd *cobra.Command, dir, lock string) error {
	c := exec.Command("sh", "-c", lock) //nolint:gosec // G204 -- the command is a constant of the embedded profile
	c.Dir = dir
	c.Stdout = cmd.ErrOrStderr()
	c.Stderr = cmd.ErrOrStderr()
	return c.Run()
}
