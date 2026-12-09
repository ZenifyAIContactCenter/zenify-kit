package modules

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// RenderedFile is one config file a module's profile generates.
type RenderedFile struct {
	Path    string // repo-relative, slash-separated
	Content []byte
	Module  string
}

// RenderFiles asks the provider to render every module whose profile exists,
// and returns the files sorted by path. Violations report a render error, a
// path that escapes the repo, or two modules rendering one path differently.
func RenderFiles(m Manifest, p Provider) ([]RenderedFile, []Violation) {
	var vs []Violation
	byPath := map[string]RenderedFile{}
	for _, mod := range m.Modules {
		if mod.Profile == "" || !p.Has(mod.Profile) {
			continue
		}
		files, err := p.Render(mod.Profile, mod)
		if err != nil {
			vs = append(vs, Violation{
				Code: "render-error", Subject: mod.Name,
				Message: fmt.Sprintf("profile %s failed to render for module %q: %v", mod.Profile, mod.Name, err),
				Fix:     "fix the module in " + ManifestPath + " (a bad exception or field is the usual cause), then run: zenify modules render",
			})
			continue
		}
		for rel, content := range files {
			if err := SafeRelPath(rel); err != nil {
				vs = append(vs, Violation{
					Code: "render-error", Subject: mod.Name,
					Message: fmt.Sprintf("profile %s renders an unsafe path for module %q: %v", mod.Profile, mod.Name, err),
					Fix:     "this is a bug in the " + mod.Profile + " profile: report it to zenify-kit",
				})
				continue
			}
			if prev, dup := byPath[rel]; dup {
				if !bytes.Equal(prev.Content, content) {
					vs = append(vs, Violation{
						Code: "render-error", Subject: rel,
						Message: fmt.Sprintf("modules %q and %q both render %s, with different content", prev.Module, mod.Name, rel),
						Fix:     "give the two modules separate directories in " + ManifestPath,
					})
				}
				continue
			}
			byPath[rel] = RenderedFile{Path: rel, Content: content, Module: mod.Name}
		}
	}
	out := make([]RenderedFile, 0, len(byPath))
	for _, f := range byPath {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, vs
}

// SafeRelPath rejects a rendered path that is absolute, empty, not in clean
// slash form, or climbs out of the repo.
func SafeRelPath(p string) error {
	if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, `\`) {
		return fmt.Errorf("%q is not a repo-relative slash path", p)
	}
	if path.Clean(p) != p || p == "." || p == ".." || strings.HasPrefix(p, "../") {
		return fmt.Errorf("%q is not a clean path inside the repo", p)
	}
	return nil
}

// WriteRendered writes each file under root, creating directories, and
// reports which paths changed. A file whose content already matches is left
// untouched.
func WriteRendered(root string, files []RenderedFile) (written []string, err error) {
	for _, f := range files {
		full := filepath.Join(root, filepath.FromSlash(f.Path))
		if cur, rerr := os.ReadFile(full); rerr == nil && bytes.Equal(cur, f.Content) { //nolint:gosec // G304 -- path is validated by SafeRelPath and joined under the repo root
			continue
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil { //nolint:gosec // G301 -- generated config lives in the repo tree, like any tracked file
			return written, err
		}
		if err := os.WriteFile(full, f.Content, 0o644); err != nil { //nolint:gosec // G306 -- generated config is tracked in git, world-readable like any repo file
			return written, err
		}
		written = append(written, f.Path)
	}
	return written, nil
}
