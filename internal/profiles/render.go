package profiles

import (
	"bytes"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"
	"text/template"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/modules"
)

const (
	maxReasonRunes = 200
	dateLayout     = "2006-01-02"
)

var (
	pythonRuntime = regexp.MustCompile(`^3\.[0-9]{1,2}$`)
	goRuntime     = regexp.MustCompile(`^1\.[0-9]{1,2}(\.[0-9]+)?$`)
	goModulePath  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._~/-]*$`)
	moduleName    = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)
	safeRoot      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@+-]*(/[A-Za-z0-9][A-Za-z0-9._@+-]*)*$`)
)

// tmplCtx is what a profile template sees. Fields a template does not use stay
// empty, and a missing field is an error, not an empty string.
type tmplCtx struct {
	Name           string
	Root           string
	Runtime        string
	Profile        string
	ProfileVersion string
	PyTarget       string
	Pkg            string
	GoModule       string
	DevDeps        []devDep
	Steps          []Step
	Tools          []Tool
}

type devDep struct{ Name, Version string }

// Render returns the config files the profile generates for the module, as
// repo-relative path to content. A ratchet profile returns none. The module's
// exceptions are rendered into the config; an exception no tool of the profile
// recognises is an error, never silently dropped.
func Render(p Profile, m modules.Module) (map[string][]byte, error) {
	if !p.Strict {
		return nil, nil
	}
	if m.Lang != p.Lang {
		return nil, fmt.Errorf("module %q is %s but profile %s is for %s", m.Name, m.Lang, p.Name, p.Lang)
	}
	root, err := moduleRoot(m.Include)
	if err != nil {
		return nil, err
	}
	byTarget, err := routeExceptions(p.spec, m.Exceptions)
	if err != nil {
		return nil, err
	}
	c := tmplCtx{Name: m.Name, Root: root, Runtime: m.Runtime, Profile: p.Name, ProfileVersion: p.Version}
	if p.Lang == "python" {
		if !pythonRuntime.MatchString(m.Runtime) {
			return nil, fmt.Errorf("module %q: runtime %q must look like 3.12 for a python module", m.Name, m.Runtime)
		}
		c.PyTarget = "py" + strings.ReplaceAll(m.Runtime, ".", "")
	}
	out := map[string][]byte{}
	for _, f := range p.spec.Files {
		body, err := p.execFile(f.Template, c, byTarget)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Path, err)
		}
		out[joinRoot(root, f.Path)] = []byte(header(f.Comment, p) + body)
	}
	return out, nil
}

func header(comment string, p Profile) string {
	return comment + " " + HeaderPrefix + p.Name + "@" + p.Version + " — edit " + modules.ManifestPath + ", not this file\n"
}

func joinRoot(root, rel string) string {
	if root == "." {
		return rel
	}
	return root + "/" + rel
}

// moduleRoot derives the module directory from its include globs: the longest
// directory every glob starts with. A strict profile renders its config there,
// so a module spread over several top-level directories is an error.
func moduleRoot(include []string) (string, error) {
	if len(include) == 0 {
		return "", fmt.Errorf("the module has no include glob, so its directory is unknown")
	}
	var common []string
	for i, g := range include {
		dirs := literalDirs(g)
		if i == 0 {
			common = dirs
			continue
		}
		n := 0
		for n < len(common) && n < len(dirs) && common[n] == dirs[n] {
			n++
		}
		common = common[:n]
	}
	if len(common) == 0 {
		return "", fmt.Errorf("include %q has no single directory in common: a strict module lives in one directory (for example %q), because its config is rendered there", include, "services/name/**")
	}
	root := strings.Join(common, "/")
	if !safeRoot.MatchString(root) {
		return "", fmt.Errorf("module directory %q has characters a command line cannot carry safely: use letters, digits and . _ @ + -", root)
	}
	return root, nil
}

// literalDirs returns the leading directory segments of a glob that hold no
// wildcard. The last segment of a glob without wildcards is a file name.
func literalDirs(glob string) []string {
	segs := strings.Split(glob, "/")
	var out []string
	for i, s := range segs {
		if strings.ContainsAny(s, `*?[{\`) || i == len(segs)-1 {
			break
		}
		out = append(out, s)
	}
	return out
}

// routeExceptions validates the module's exceptions and groups them by the
// tool that owns the rule, each group sorted by rule. The result is only ever
// looked up by target, never ranged over, so the output stays deterministic.
func routeExceptions(sp *spec, in []modules.Exception) (map[string][]modules.Exception, error) {
	out := map[string][]modules.Exception{}
	seen := map[string]bool{}
	for _, e := range in {
		target := ""
		for _, r := range sp.Exceptions {
			if r.re.MatchString(e.Rule) {
				target = r.Target
				break
			}
		}
		switch {
		case target == "":
			return nil, fmt.Errorf("exception rule %q matches no tool of profile %s: %s", e.Rule, sp.Name, describeRoutes(sp))
		case seen[e.Rule]:
			return nil, fmt.Errorf("exception rule %q is listed twice", e.Rule)
		case strings.TrimSpace(e.Reason) == "":
			return nil, fmt.Errorf("exception %q has no reason", e.Rule)
		case utf8.RuneCountInString(e.Reason) > maxReasonRunes || strings.IndexFunc(e.Reason, unicode.IsControl) >= 0:
			return nil, fmt.Errorf("exception %q: the reason must be one line of at most %d characters", e.Rule, maxReasonRunes)
		}
		if _, err := time.Parse(dateLayout, e.Expires); err != nil {
			return nil, fmt.Errorf("exception %q: expires %q is not a date like 2027-06-30", e.Rule, e.Expires)
		}
		seen[e.Rule] = true
		out[target] = append(out[target], e)
	}
	for _, list := range out {
		sort.Slice(list, func(i, j int) bool { return list[i].Rule < list[j].Rule })
	}
	return out, nil
}

func describeRoutes(sp *spec) string {
	var parts []string
	for _, r := range sp.Exceptions {
		parts = append(parts, fmt.Sprintf("%s rules look like %s", r.Target, r.Pattern))
	}
	return strings.Join(parts, "; ")
}

func (p Profile) execFile(name string, c tmplCtx, byTarget map[string][]modules.Exception) (string, error) {
	funcs := funcsFor(p.spec)
	funcs["exc"] = func(target string) []modules.Exception { return byTarget[target] }
	raw, err := fs.ReadFile(dataFS, "data/"+p.Name+"/"+name)
	if err != nil {
		return "", err
	}
	t, err := template.New(name).Funcs(funcs).Option("missingkey=error").Parse(string(raw))
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, c); err != nil {
		return "", err
	}
	body := strings.TrimRight(buf.String(), "\n")
	if body == "" {
		return "", nil
	}
	return body + "\n", nil
}

// execString expands the template functions in a short string (a step's Run, a
// scaffold path). data may be nil.
func execString(name, text string, sp *spec, data any) (string, error) {
	t, err := template.New(name).Funcs(funcsFor(sp)).Option("missingkey=error").Parse(text)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// funcsFor are the template functions every profile file may use.
//
//	v "<tool id>"  the pinned version of a tool or local dependency
//	pins           name@version of every local dependency, sorted, for `npm ls`
func funcsFor(sp *spec) template.FuncMap {
	return template.FuncMap{
		"v": func(id string) (string, error) {
			for _, t := range sp.Tools {
				if t.ID == id {
					return t.Version, nil
				}
			}
			for _, l := range sp.Local {
				if l.ID == id {
					return l.Version, nil
				}
			}
			return "", fmt.Errorf("profile %s pins no tool %q", sp.Name, id)
		},
		"pins": func() string {
			parts := make([]string, 0, len(sp.Local))
			for _, l := range sp.Local {
				parts = append(parts, l.ID+"@"+l.Version)
			}
			sort.Strings(parts)
			return strings.Join(parts, " ")
		},
		"exc": func(string) []modules.Exception { return nil },
	}
}

func stubFuncs() template.FuncMap { return funcsFor(&spec{}) }

// File is one file `zenify module new` writes.
type File struct {
	Path    string // repo-relative, slash-separated
	Content []byte
	Exec    bool
}

// ScaffoldOptions carries the inputs a scaffold needs beyond the module itself.
type ScaffoldOptions struct {
	// GoModule is the import path of a new Go module (go.mod's module line).
	GoModule string
}

// Scaffold returns the files of a new strict module other than the rendered
// config (see Render): an AGENTS.md, one real passing test and its code, and
// the lockfile when the profile ships one itself.
func Scaffold(p Profile, m modules.Module, o ScaffoldOptions) ([]File, error) {
	if !p.Strict {
		return nil, fmt.Errorf("profile %s is a ratchet profile: only strict profiles scaffold a module", p.Name)
	}
	if !moduleName.MatchString(m.Name) {
		return nil, fmt.Errorf("module name %q must match %s", m.Name, moduleName)
	}
	root, err := moduleRoot(m.Include)
	if err != nil {
		return nil, err
	}
	c, err := p.scaffoldCtx(m, root, o)
	if err != nil {
		return nil, err
	}
	var out []File
	for _, f := range p.spec.Scaffold {
		rel, err := execString(f.Path, f.Path, p.spec, c)
		if err != nil {
			return nil, err
		}
		body, err := p.execFile(f.Template, c, nil)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", rel, err)
		}
		if path.Base(rel) == "AGENTS.md" && len(body) > modules.MaxDocBytes {
			return nil, fmt.Errorf("AGENTS.md is %d bytes, over the %d byte limit", len(body), modules.MaxDocBytes)
		}
		out = append(out, File{Path: joinRoot(root, rel), Content: []byte(body), Exec: f.Exec})
	}
	return out, nil
}

func (p Profile) scaffoldCtx(m modules.Module, root string, o ScaffoldOptions) (tmplCtx, error) {
	c := tmplCtx{Name: m.Name, Root: root, Runtime: m.Runtime, Profile: p.Name, ProfileVersion: p.Version}
	switch p.Lang {
	case "python":
		if !pythonRuntime.MatchString(m.Runtime) {
			return c, fmt.Errorf("runtime %q must look like 3.12 for a python module", m.Runtime)
		}
		c.Pkg = strings.ReplaceAll(m.Name, "-", "_")
	case "go":
		if !goRuntime.MatchString(m.Runtime) {
			return c, fmt.Errorf("runtime %q must look like 1.27 for a go module", m.Runtime)
		}
		if !goModulePath.MatchString(o.GoModule) {
			return c, fmt.Errorf("go module path %q is not valid: pass --go-module, for example github.com/org/repo/%s", o.GoModule, m.Name)
		}
		c.GoModule = o.GoModule
		c.Pkg = strings.NewReplacer("-", "", "_", "").Replace(m.Name)
	}
	for _, l := range p.spec.Local {
		c.DevDeps = append(c.DevDeps, devDep{Name: l.ID, Version: l.Version})
	}
	sort.Slice(c.DevDeps, func(i, j int) bool { return c.DevDeps[i].Name < c.DevDeps[j].Name })
	steps, err := p.steps(root, false)
	if err != nil {
		return c, err
	}
	c.Steps = steps
	seen := map[string]bool{}
	for _, s := range steps {
		for _, t := range s.Tools {
			if !seen[t.Name] {
				seen[t.Name] = true
				c.Tools = append(c.Tools, t)
			}
		}
	}
	return c, nil
}
