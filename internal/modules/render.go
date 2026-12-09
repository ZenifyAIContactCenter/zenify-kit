package modules

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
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
		if mod.Profile == "" || !p.Has(mod.Profile) || !renderable(mod) {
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
		rels := make([]string, 0, len(files))
		for rel := range files {
			rels = append(rels, rel)
		}
		sort.Strings(rels)
		for _, rel := range rels {
			content := files[rel]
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

// renderable reports whether a module is well-formed enough to hand to a
// profile: a real profile may index into Include or use the name in a path.
// An unreadable module is reported by ValidateManifest instead.
func renderable(mod Module) bool {
	if !moduleNameRE.MatchString(mod.Name) || len(mod.Include) == 0 {
		return false
	}
	for _, g := range mod.Include {
		if ValidateGlob(g) != nil {
			return false
		}
	}
	return true
}

// SafeRelPath rejects a rendered path that is absolute, empty, not in clean
// slash form, climbs out of the repo, or points into .git.
func SafeRelPath(p string) error {
	if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, `\`) {
		return fmt.Errorf("%q is not a repo-relative slash path", p)
	}
	if path.Clean(p) != p || p == "." || p == ".." || strings.HasPrefix(p, "../") {
		return fmt.Errorf("%q is not a clean path inside the repo", p)
	}
	for _, seg := range strings.Split(p, "/") {
		if strings.EqualFold(seg, ".git") {
			return fmt.Errorf("%q is inside .git", p)
		}
	}
	return nil
}

// checkWritable refuses to write rel under root through a symlink: the path
// may be lexically safe and still land outside the repo if any directory on
// it, or the file itself, is a link. A missing component is fine.
func checkWritable(root, rel string) error {
	if err := SafeRelPath(rel); err != nil {
		return err
	}
	cur := root
	for _, seg := range strings.Split(rel, "/") {
		cur = filepath.Join(cur, seg)
		info, err := os.Lstat(cur)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil
		case err != nil:
			return err
		case info.Mode()&os.ModeSymlink != 0:
			return fmt.Errorf("%s is a symlink: zenify never writes through one (replace it with a regular file or directory)", cur)
		}
	}
	return nil
}

// WriteFileSafe writes data to rel under root, creating directories, unless a
// symlink is on the way. It is the one write path for files the kit generates.
func WriteFileSafe(root, rel string, data []byte) error {
	if err := checkWritable(root, rel); err != nil {
		return err
	}
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil { //nolint:gosec // G301 -- generated config lives in the repo tree, like any tracked file
		return err
	}
	return os.WriteFile(full, data, 0o644) //nolint:gosec // G306 -- generated config is tracked in git, world-readable like any repo file
}

// WriteRendered writes each file under root, creating directories, and
// reports which paths changed. A file whose content already matches is left
// untouched. It refuses any path that goes through a symlink.
func WriteRendered(root string, files []RenderedFile) (written []string, err error) {
	for _, f := range files {
		if err := checkWritable(root, f.Path); err != nil {
			return written, err
		}
		full := filepath.Join(root, filepath.FromSlash(f.Path))
		if cur, rerr := os.ReadFile(full); rerr == nil && bytes.Equal(cur, f.Content) { //nolint:gosec // G304 -- path is validated by checkWritable and joined under the repo root
			continue
		}
		if err := WriteFileSafe(root, f.Path, f.Content); err != nil {
			return written, err
		}
		written = append(written, f.Path)
	}
	return written, nil
}
