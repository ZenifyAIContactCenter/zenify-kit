package modules

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/gitx"
)

func TestValidateGlob_RejectsAmbiguousWildcards(t *testing.T) {
	for _, p := range []string{"src/**.py", "a**", "**/**/x.py", "a/**/**", "docs/[!_]*.md"} {
		if err := ValidateGlob(p); err == nil {
			t.Errorf("ValidateGlob(%q) = nil, want an error", p)
		}
	}
	if err := ValidateGlob("a//b"); err == nil || strings.Contains(err.Error(), "a//b/**") {
		t.Errorf("the hint must not suggest a glob that is invalid too: %v", err)
	}
	if err := ValidateGlob("app/"); err == nil || !strings.Contains(err.Error(), `"app/**"`) {
		t.Errorf("a trailing slash should suggest app/**: %v", err)
	}
}

func TestSafeRelPath(t *testing.T) {
	for _, p := range []string{"", "/x", `a\b`, "../x", "a/../b", "a//b", "./a", "a/", ".", "..", ".git/hooks/pre-commit", "a/.git/config", "A/.GIT/x"} {
		if SafeRelPath(p) == nil {
			t.Errorf("SafeRelPath(%q) = nil, want an error", p)
		}
	}
	for _, p := range []string{"a/b.cfg", ".github/x.yml", "ruff.toml", ".gitignore", ".github/workflows/ci.yml"} {
		if err := SafeRelPath(p); err != nil {
			t.Errorf("SafeRelPath(%q) = %v", p, err)
		}
	}
}

type pathsProvider struct {
	fakeProvider
	files map[string]map[string][]byte // module name to files
}

func (p pathsProvider) Render(profile string, m Module) (map[string][]byte, error) {
	return p.files[m.Name], nil
}

func TestRenderFiles_UnsafeAndConflictingPaths(t *testing.T) {
	m := baseManifest()
	p := pathsProvider{files: map[string]map[string][]byte{
		"app": {"../escape.cfg": []byte("x"), "shared.cfg": []byte("one")},
		"svc": {"shared.cfg": []byte("two")},
	}}
	files, vs := RenderFiles(m, p)
	if len(vs) != 2 {
		t.Fatalf("violations = %v, want an unsafe path and a conflict", vs)
	}
	if len(files) != 1 || files[0].Path != "shared.cfg" || string(files[0].Content) != "one" {
		t.Errorf("files = %+v, want the first module's shared.cfg", files)
	}
	p.files["svc"]["shared.cfg"] = []byte("one")
	if _, vs := RenderFiles(m, p); len(vs) != 1 {
		t.Errorf("identical content is not a conflict: %v", vs)
	}
}

func TestRenderFiles_ViolationsAreSorted(t *testing.T) {
	m := baseManifest()
	p := pathsProvider{files: map[string]map[string][]byte{
		"app": {"../z": nil, "../y": nil, "../x": nil, "../w": nil, "../v": nil},
	}}
	var first string
	for i := 0; i < 8; i++ {
		_, vs := RenderFiles(m, p)
		var msgs []string
		for _, v := range vs {
			msgs = append(msgs, v.Message)
		}
		got := strings.Join(msgs, "|")
		if i == 0 {
			first = got
		} else if got != first {
			t.Fatalf("violation order varies between calls:\n%s\n%s", first, got)
		}
	}
}

func TestWriteRendered(t *testing.T) {
	root := t.TempDir()
	files := []RenderedFile{{Path: "a/b/strict.cfg", Content: []byte("one")}}
	written, err := WriteRendered(root, files)
	if err != nil || len(written) != 1 {
		t.Fatalf("written = %v, err = %v", written, err)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "a", "b", "strict.cfg")); string(got) != "one" { //nolint:gosec // G304 -- test path under t.TempDir
		t.Errorf("content = %q", got)
	}
	if written, _ := WriteRendered(root, files); len(written) != 0 {
		t.Errorf("identical content must be left alone, wrote %v", written)
	}
}

// A committed symlink must not turn a render into a write outside the repo.
func TestWriteRendered_RefusesSymlinks(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	target := filepath.Join(outside, "victim.cfg")
	if err := os.WriteFile(target, []byte("keep"), 0o644); err != nil { //nolint:gosec // G306 -- test file
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, "strict.cfg")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	if _, err := WriteRendered(root, []RenderedFile{{Path: "strict.cfg", Content: []byte("changed")}}); err == nil {
		t.Error("a symlinked target must be refused")
	}
	if err := os.Symlink(outside, filepath.Join(root, "linkdir")); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteRendered(root, []RenderedFile{{Path: "linkdir/new.cfg", Content: []byte("x")}}); err == nil {
		t.Error("a symlinked parent directory must be refused")
	}
	if got, _ := os.ReadFile(target); string(got) != "keep" { //nolint:gosec // G304 -- test path under t.TempDir
		t.Errorf("a file outside the repo was written: %q", got)
	}
	if _, err := os.Stat(filepath.Join(outside, "new.cfg")); err == nil {
		t.Error("a file was created outside the repo")
	}
}

func TestLanguageOfAndIsAsset(t *testing.T) {
	langs := map[string]string{
		"a.py": "python", "a.pyi": "python", "a.PY": "python",
		"a.ts": "typescript", "a.tsx": "typescript", "a.mts": "typescript", "a.cts": "typescript",
		"a.js": "typescript", "a.jsx": "typescript", "a.mjs": "typescript", "a.cjs": "typescript", "x.d.ts": "typescript",
		"a.go": "go", "a.sh": "shell", "a.bash": "shell", "a.rs": "rust",
		"a.kt": "kotlin", "a.kts": "kotlin", "a.swift": "swift", "a.java": "java",
		"a.md": "", "a.json": "", "Dockerfile": "", ".gitignore": "", ".env.example": "",
	}
	for f, want := range langs {
		if got := languageOf(f); got != want {
			t.Errorf("languageOf(%q) = %q, want %q", f, got, want)
		}
	}
	for _, f := range []string{"a.png", "a.JPG", "a.woff2", "a.pdf", "a.xlsx", "a.csv", "uv.lock", "package-lock.json", "pnpm-lock.yaml", "bun.lockb", "go.sum", ".gitignore", ".gitattributes", ".gitkeep", ".dockerignore", ".editorconfig", "LICENSE", "x/LICENSE"} {
		if !isAsset(f) {
			t.Errorf("isAsset(%q) = false", f)
		}
	}
	for _, f := range []string{"a.py", "a.ts", "a.go", "run.sh", "notes.txt"} {
		if isAsset(f) {
			t.Errorf("isAsset(%q) = true", f)
		}
	}
	// The two tables must never overlap: an asset wins over a language, so an
	// overlap would silently exempt that language from the gate.
	for ext := range languageByExt {
		if assetExt[ext] {
			t.Errorf("%s is both a code extension and an asset extension", ext)
		}
	}
	for name := range assetName {
		if languageOf(name) != "" {
			t.Errorf("asset name %q has a code extension", name)
		}
	}
}

func TestRepoRoot_SaysWhyGitFailed(t *testing.T) {
	_, err := RepoRoot(gitx.ExecRunner(), filepath.Join(t.TempDir(), "does-not-exist"))
	if err == nil {
		t.Fatal("want an error")
	}
	if strings.Contains(err.Error(), "not inside a git repository") && !strings.Contains(err.Error(), "cannot") {
		t.Errorf("a missing directory is not 'not a git repository': %v", err)
	}
}

func TestListFiles_SkipsSubmodulesAndNestedRepos(t *testing.T) {
	dir := newRepo(t)
	put(t, dir, "a.py", "x")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "base")
	sha := git(t, dir, "rev-parse", "HEAD")
	git(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+sha+",vendor/lib")
	nested := filepath.Join(dir, "sub")
	if err := os.MkdirAll(nested, 0o755); err != nil { //nolint:gosec // G301 -- test dir
		t.Fatal(err)
	}
	git(t, nested, "init", "-q", "-b", "main")
	put(t, dir, "sub/inner.py", "x")
	tracked, untracked, err := ListFiles(gitx.ExecRunner(), dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range append(append([]string{}, tracked...), untracked...) {
		if f == "vendor/lib" || strings.HasPrefix(f, "sub") {
			t.Errorf("%q must not be listed (tracked %v, untracked %v)", f, tracked, untracked)
		}
	}
}

func TestParse_VersionErrorComesFirst(t *testing.T) {
	_, err := Parse([]byte(`{"version":2,"future":true,"nonCode":[],"modules":[]}`))
	if err == nil || !strings.Contains(err.Error(), "version 2") {
		t.Errorf("err = %v, want the version error", err)
	}
}

func TestParse_ErrorsNameTheFix(t *testing.T) {
	for _, in := range []string{`{`, `{"version":1,"x":1}`, `{"version":3}`} {
		_, err := Parse([]byte(in))
		if err == nil || !strings.Contains(err.Error(), "zenify") {
			t.Errorf("Parse(%q) error %v should name a fix", in, err)
		}
	}
}

func TestMarshal_KeepsShellCharactersAndIndent(t *testing.T) {
	m := Manifest{Version: 1, Modules: []Module{{Name: "a", Include: []string{"a/**"}, Lang: "python", Profile: "python-ratchet", Commands: map[string]string{"lint": "ruff check . && pytest < in.txt"}}}}
	out, err := Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte("ruff check . && pytest < in.txt")) || bytes.Contains(out, []byte("\\"+"u0026")) {
		t.Errorf("shell characters were escaped:\n%s", out)
	}
	if !bytes.Contains(out, []byte("\n  \"modules\": [\n    {\n      \"name\": \"a\"")) {
		t.Errorf("two-space indent drifted:\n%s", out)
	}
}

func TestLoad_RefusesASymlinkedManifest(t *testing.T) {
	root := t.TempDir()
	put(t, root, "elsewhere.json", goodManifest)
	if err := os.MkdirAll(filepath.Join(root, ".github"), 0o755); err != nil { //nolint:gosec // G301 -- test dir
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "elsewhere.json"), filepath.Join(root, ManifestPath)); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	if _, err := Load(root); err == nil || os.IsNotExist(err) {
		t.Errorf("a symlinked manifest must be refused with its own error, got %v", err)
	}
}

// The plan JSON is what the CI job installs tools from: pin the literal tools
// entry, not only the empty list.
func TestPlan_JSONShapeWithTools(t *testing.T) {
	m := baseManifest()
	res, vs := Plan(m, fakeProvider{}, []string{"svc/main.go"}, testNow)
	if len(vs) != 0 {
		t.Fatal(vs)
	}
	got, _ := json.Marshal(res)
	want := `"steps":[{"name":"lint","run":"strict-lint svc","tools":[{"name":"linter","version":"1.2.3"}]}]`
	if !strings.Contains(string(got), want) {
		t.Errorf("plan JSON = %s, want it to contain %s", got, want)
	}
}
