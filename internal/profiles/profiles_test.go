package profiles

import (
	"encoding/json"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	toml "github.com/pelletier/go-toml/v2"
	"gopkg.in/yaml.v3"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/modules"
)

func mustLookup(t *testing.T, name string) Profile {
	t.Helper()
	p, ok := Lookup(name)
	if !ok {
		t.Fatalf("profile %s is not in the catalog", name)
	}
	return p
}

func strictModule(lang string) modules.Module {
	m := modules.Module{
		Name:    "demo",
		Include: []string{"services/demo/**"},
		Lang:    lang,
		Profile: lang + "-strict",
	}
	switch lang {
	case "python":
		m.Runtime = "3.12"
	case "typescript":
		m.Runtime = "24"
	case "go":
		m.Runtime = "1.27"
	}
	return m
}

func TestCatalogHasTheV1Profiles(t *testing.T) {
	want := []string{
		"go-ratchet", "go-strict",
		"python-ratchet", "python-strict",
		"shell-ratchet", "shell-strict",
		"typescript-ratchet", "typescript-strict",
	}
	if got := Names(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Names() = %v, want %v", got, want)
	}
	for _, n := range want {
		p := mustLookup(t, n)
		if p.Name != n || p.Version == "" || p.Lang == "" {
			t.Errorf("%s: incomplete profile %+v", n, p)
		}
	}
	if _, ok := Lookup("rust-strict"); ok {
		t.Error("a language without a profile must not resolve")
	}
}

func TestEveryToolIsPinned(t *testing.T) {
	exact := regexp.MustCompile(`^[0-9]+(\.[0-9]+)*$`)
	for _, n := range Names() {
		sp := catalog()[n]
		for _, tl := range sp.Tools {
			if !exact.MatchString(tl.Version) {
				t.Errorf("%s: tool %s version %q is not an exact pin", n, tl.ID, tl.Version)
			}
		}
		for _, l := range sp.Local {
			if !exact.MatchString(l.Version) {
				t.Errorf("%s: local %s version %q is not an exact pin", n, l.ID, l.Version)
			}
		}
	}
}

func TestRatchetProfilesRenderNothingAndUseDeclaredCommands(t *testing.T) {
	p := mustLookup(t, "python-ratchet")
	m := modules.Module{
		Name: "app", Include: []string{"app/**"}, Lang: "python", Profile: "python-ratchet",
		Commands: map[string]string{"test": "pytest", "zeta": "echo z", "lint": "ruff check app", "alpha": "echo a", "type": "pyright"},
	}
	files, err := Render(p, m)
	if err != nil || len(files) != 0 {
		t.Fatalf("Render() = %v, %v; want nothing", files, err)
	}
	var got []string
	for _, s := range Commands(p, m) {
		if len(s.Tools) != 0 {
			t.Errorf("ratchet step %s must carry no tools, got %v", s.Name, s.Tools)
		}
		got = append(got, s.Name+"="+s.Run)
	}
	want := []string{"lint=ruff check app", "type=pyright", "test=pytest", "alpha=echo a", "zeta=echo z"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Commands() = %v, want %v", got, want)
	}
}

func TestRenderIsDeterministicAndOrderIndependent(t *testing.T) {
	exc := []modules.Exception{
		{Rule: "PLR0913", Reason: "wide signature", Expires: "2027-06-30"},
		{Rule: "reportAny", Reason: "json payload", Expires: "2027-01-31"},
		{Rule: "ANN401", Reason: "any in a boundary", Expires: "2027-03-31"},
	}
	p := mustLookup(t, "python-strict")
	m := strictModule("python")
	m.Exceptions = exc
	a, err := Render(p, m)
	if err != nil {
		t.Fatal(err)
	}
	m.Exceptions = []modules.Exception{exc[2], exc[0], exc[1]}
	b, err := Render(p, m)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatal("render depends on exception order or is not byte-stable")
	}
	for i := 0; i < 5; i++ {
		c, _ := Render(p, m)
		if !reflect.DeepEqual(a, c) {
			t.Fatal("render is not byte-stable across runs")
		}
	}
}

func TestEveryRenderedFileCarriesTheHeader(t *testing.T) {
	for _, lang := range []string{"python", "typescript", "go", "shell"} {
		p := mustLookup(t, lang+"-strict")
		files, err := Render(p, strictModule(lang))
		if err != nil || len(files) == 0 {
			t.Fatalf("%s: Render() = %v, %v", lang, files, err)
		}
		for path, body := range files {
			first, _, _ := strings.Cut(string(body), "\n")
			wantSuffix := HeaderPrefix + p.Name + "@" + p.Version + " — edit .github/modules.json, not this file"
			if !strings.HasSuffix(first, wantSuffix) || (!strings.HasPrefix(first, "# ") && !strings.HasPrefix(first, "// ")) {
				t.Errorf("%s: first line %q is not the generated header", path, first)
			}
			if !strings.HasPrefix(path, "services/demo/") {
				t.Errorf("%s: not under the module directory", path)
			}
			if !strings.HasSuffix(string(body), "\n") || strings.HasSuffix(string(body), "\n\n") {
				t.Errorf("%s: must end with exactly one newline", path)
			}
		}
	}
}

// stripLineComments drops // comments so JSONC parses as JSON.
func stripLineComments(s string) string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "//") {
			continue
		}
		if i := strings.Index(line, " // "); i >= 0 {
			line = line[:i]
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func TestRenderedConfigParses(t *testing.T) {
	exc := func(rule string) []modules.Exception {
		return []modules.Exception{{Rule: rule, Reason: "legacy boundary", Expires: "2027-06-30"}}
	}
	cases := []struct {
		lang string
		rule string
	}{{"python", "PLR0913"}, {"typescript", "@typescript-eslint/no-explicit-any"}, {"go", "gosec"}, {"shell", "SC2086"}}
	for _, tc := range cases {
		for _, withExc := range []bool{false, true} {
			m := strictModule(tc.lang)
			if withExc {
				m.Exceptions = exc(tc.rule)
			}
			files, err := Render(mustLookup(t, tc.lang+"-strict"), m)
			if err != nil {
				t.Fatal(err)
			}
			for path, body := range files {
				var perr error
				switch {
				case strings.HasSuffix(path, ".toml"):
					perr = toml.Unmarshal(body, &map[string]any{})
				case strings.HasSuffix(path, ".yml"):
					perr = yaml.Unmarshal(body, &map[string]any{})
				case strings.HasSuffix(path, ".json"), strings.HasSuffix(path, ".jsonc"):
					perr = json.Unmarshal([]byte(stripLineComments(string(body))), &map[string]any{})
				}
				if perr != nil {
					t.Errorf("%s (exceptions=%v): %v\n%s", path, withExc, perr, body)
				}
			}
		}
	}
}

func TestExceptionsLandInTheRightConfig(t *testing.T) {
	p := mustLookup(t, "python-strict")
	m := strictModule("python")
	m.Exceptions = []modules.Exception{
		{Rule: "PLR0913", Reason: "wide signature", Expires: "2027-06-30"},
		{Rule: "reportAny", Reason: "json payload", Expires: "2027-01-31"},
	}
	files, err := Render(p, m)
	if err != nil {
		t.Fatal(err)
	}
	ruff := string(files["services/demo/ruff.toml"])
	pyright := string(files["services/demo/pyrightconfig.json"])
	if !strings.Contains(ruff, `"PLR0913", # exception: wide signature (expires 2027-06-30)`) || strings.Contains(ruff, "reportAny") {
		t.Errorf("ruff.toml:\n%s", ruff)
	}
	if !strings.Contains(pyright, `"reportAny": "none", // exception: json payload (expires 2027-01-31)`) || strings.Contains(pyright, "PLR0913") {
		t.Errorf("pyrightconfig.json:\n%s", pyright)
	}

	ts := strictModule("typescript")
	ts.Exceptions = []modules.Exception{{Rule: "@typescript-eslint/no-explicit-any", Reason: "vendor type", Expires: "2027-06-30"}}
	tsFiles, err := Render(mustLookup(t, "typescript-strict"), ts)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(tsFiles["services/demo/eslint.config.mjs"]), `"@typescript-eslint/no-explicit-any": "off"`) {
		t.Errorf("eslint config misses the exception:\n%s", tsFiles["services/demo/eslint.config.mjs"])
	}

	goM := strictModule("go")
	goM.Exceptions = []modules.Exception{{Rule: "gosec", Reason: "generated code", Expires: "2027-06-30"}}
	goFiles, err := Render(mustLookup(t, "go-strict"), goM)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(goFiles["services/demo/.golangci.yml"]), "    - gosec # exception: generated code (expires 2027-06-30)") {
		t.Errorf("golangci config misses the exception:\n%s", goFiles["services/demo/.golangci.yml"])
	}

	sh := strictModule("shell")
	sh.Exceptions = []modules.Exception{{Rule: "SC2086", Reason: "word splitting wanted", Expires: "2027-06-30"}}
	shFiles, err := Render(mustLookup(t, "shell-strict"), sh)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(shFiles["services/demo/.shellcheckrc"]), "# exception: word splitting wanted (expires 2027-06-30)\ndisable=SC2086") {
		t.Errorf("shellcheckrc misses the exception:\n%s", shFiles["services/demo/.shellcheckrc"])
	}
}

func TestBadExceptionsAreErrorsNotSilentDrops(t *testing.T) {
	good := modules.Exception{Rule: "PLR0913", Reason: "wide", Expires: "2027-06-30"}
	cases := map[string][]modules.Exception{
		"no tool owns the rule": {{Rule: "not a rule!", Reason: "x", Expires: "2027-06-30"}},
		"duplicate":             {good, good},
		"empty reason":          {{Rule: "PLR0913", Reason: "  ", Expires: "2027-06-30"}},
		"multi-line reason":     {{Rule: "PLR0913", Reason: "a\nb", Expires: "2027-06-30"}},
		"long reason":           {{Rule: "PLR0913", Reason: strings.Repeat("x", 201), Expires: "2027-06-30"}},
		"bad date":              {{Rule: "PLR0913", Reason: "x", Expires: "June 2027"}},
		"no date":               {{Rule: "PLR0913", Reason: "x"}},
	}
	p := mustLookup(t, "python-strict")
	for name, exc := range cases {
		m := strictModule("python")
		m.Exceptions = exc
		if files, err := Render(p, m); err == nil {
			t.Errorf("%s: Render succeeded with %d files, want an error", name, len(files))
		}
	}
}

func TestRenderRejectsAnUnusableModule(t *testing.T) {
	p := mustLookup(t, "python-strict")
	cases := map[string]func(*modules.Module){
		"wrong language":              func(m *modules.Module) { m.Lang = "go" },
		"two directories":             func(m *modules.Module) { m.Include = []string{"app/**", "tests/**"} },
		"no include":                  func(m *modules.Module) { m.Include = nil },
		"module at the repo root":     func(m *modules.Module) { m.Include = []string{"**"} },
		"directory with a shell char": func(m *modules.Module) { m.Include = []string{"a b/**"} },
		"no runtime":                  func(m *modules.Module) { m.Runtime = "" },
		"runtime not a python":        func(m *modules.Module) { m.Runtime = "24" },
	}
	for name, mutate := range cases {
		m := strictModule("python")
		mutate(&m)
		if _, err := Render(p, m); err == nil {
			t.Errorf("%s: want an error", name)
		}
		if name == "wrong language" || name == "no runtime" || name == "runtime not a python" {
			continue // Commands does not depend on language or runtime
		}
		steps := Commands(p, m)
		if len(steps) != 1 || steps[0].Name != "invalid-module" || !strings.Contains(steps[0].Run, "exit 1") {
			t.Errorf("%s: Commands() must fail closed, got %v", name, steps)
		}
	}
}

func TestModuleRootAcceptsSeveralGlobsInOneDirectory(t *testing.T) {
	got, err := moduleRoot([]string{"services/demo/src/**", "services/demo/tests/**", "services/demo/main.go"})
	if err != nil || got != "services/demo" {
		t.Errorf("moduleRoot = %q, %v; want services/demo", got, err)
	}
}

func TestCommandsRunFromTheModuleDirectoryWithPinnedTools(t *testing.T) {
	steps := Commands(mustLookup(t, "python-strict"), strictModule("python"))
	var names []string
	for _, s := range steps {
		names = append(names, s.Name)
		if !strings.HasPrefix(s.Run, "cd services/demo && ") {
			t.Errorf("step %s does not cd into the module: %s", s.Name, s.Run)
		}
		if strings.Contains(s.Run, "{{") {
			t.Errorf("step %s has an unexpanded template: %s", s.Name, s.Run)
		}
	}
	if want := []string{"lint", "type", "test", "complexity", "duplication"}; !reflect.DeepEqual(names, want) {
		t.Errorf("step names = %v, want %v", names, want)
	}
	lint := steps[0]
	if len(lint.Tools) != 1 || lint.Tools[0] != (Tool{Name: "pip:ruff", Version: "0.17.6"}) {
		t.Errorf("lint tools = %v", lint.Tools)
	}
	if !strings.Contains(lint.Run, "ruff check --config ruff.toml") {
		t.Errorf("lint run = %s", lint.Run)
	}
}

func TestShellCommandsRunFromTheirDirectory(t *testing.T) {
	m := strictModule("shell")
	m.Include = []string{"tools/**"}
	for _, s := range Commands(mustLookup(t, "shell-strict"), m) {
		if !strings.HasPrefix(s.Run, "cd tools && ") {
			t.Errorf("%s: %s", s.Name, s.Run)
		}
	}
}

func TestTypeScriptPinsStepNamesEveryLocalDependency(t *testing.T) {
	steps := Commands(mustLookup(t, "typescript-strict"), strictModule("typescript"))
	pins := steps[0]
	if pins.Name != "pins" {
		t.Fatalf("first step = %s, want pins", pins.Name)
	}
	want := "cd services/demo && npm ls --depth=0 @eslint/js@10.0.1 @vitest/coverage-v8@5.1.2 eslint@10.16.0 knip@6.54.0 typescript-eslint@8.75.0 typescript@6.0.3 vitest@5.1.2"
	// npm ls takes the arguments in any order; the profile sorts them as strings.
	got := strings.Fields(pins.Run)
	sort.Strings(got)
	wantF := strings.Fields(want)
	sort.Strings(wantF)
	if !reflect.DeepEqual(got, wantF) {
		t.Errorf("pins run = %s\nwant %s", pins.Run, want)
	}
	for _, s := range steps {
		for _, tl := range s.Tools {
			if strings.HasPrefix(tl.Name, "npm-dev:") {
				t.Errorf("step %s lists a local dependency as a tool: %v", s.Name, tl)
			}
		}
	}
}

func TestScaffoldWritesARealModuleForEveryStrictProfile(t *testing.T) {
	cases := []struct {
		lang  string
		files []string
	}{
		{"python", []string{"AGENTS.md", ".gitignore", "requirements.txt", "src/demo/__init__.py", "src/demo/greeting.py", "tests/test_greeting.py"}},
		{"typescript", []string{"AGENTS.md", ".gitignore", "package.json", "src/index.ts", "tests/index.test.ts"}},
		{"go", []string{"AGENTS.md", ".gitignore", "go.mod", "go.sum", "demo.go", "demo_test.go"}},
		{"shell", []string{"AGENTS.md", "src/greet.sh", "tests/greet_test.sh"}},
	}
	for _, tc := range cases {
		p := mustLookup(t, tc.lang+"-strict")
		files, err := Scaffold(p, strictModule(tc.lang), ScaffoldOptions{GoModule: "github.com/acme/repo/services/demo"})
		if err != nil {
			t.Fatalf("%s: %v", tc.lang, err)
		}
		got := map[string]File{}
		for _, f := range files {
			got[f.Path] = f
		}
		for _, rel := range tc.files {
			f, ok := got["services/demo/"+rel]
			if !ok {
				t.Errorf("%s: missing %s (have %v)", tc.lang, rel, keys(got))
				continue
			}
			if rel != "go.sum" && len(f.Content) == 0 {
				t.Errorf("%s: %s is empty", tc.lang, rel)
			}
		}
		if len(got) != len(tc.files) {
			t.Errorf("%s: wrote %d files, want %d: %v", tc.lang, len(got), len(tc.files), keys(got))
		}
		agents := got["services/demo/AGENTS.md"].Content
		if len(agents) > modules.MaxDocBytes {
			t.Errorf("%s: AGENTS.md is %d bytes", tc.lang, len(agents))
		}
		for _, step := range Commands(p, strictModule(tc.lang)) {
			name := "`" + step.Name + "`"
			if !strings.Contains(string(agents), name) {
				t.Errorf("%s: AGENTS.md does not list the %s step", tc.lang, step.Name)
			}
		}
	}
}

func keys(m map[string]File) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestScaffoldDetails(t *testing.T) {
	ts, err := Scaffold(mustLookup(t, "typescript-strict"), strictModule("typescript"), ScaffoldOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var pkg struct {
		DevDependencies map[string]string `json:"devDependencies"`
	}
	for _, f := range ts {
		if f.Path == "services/demo/package.json" {
			if err := json.Unmarshal(f.Content, &pkg); err != nil {
				t.Fatalf("package.json: %v\n%s", err, f.Content)
			}
		}
	}
	if pkg.DevDependencies["typescript"] != "6.0.3" || pkg.DevDependencies["typescript-eslint"] != "8.75.0" || len(pkg.DevDependencies) != 7 {
		t.Errorf("devDependencies = %v", pkg.DevDependencies)
	}

	goFiles, err := Scaffold(mustLookup(t, "go-strict"), strictModule("go"), ScaffoldOptions{GoModule: "github.com/acme/repo/services/demo"})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range goFiles {
		switch f.Path {
		case "services/demo/go.mod":
			if string(f.Content) != "module github.com/acme/repo/services/demo\n\ngo 1.27\n" {
				t.Errorf("go.mod = %q", f.Content)
			}
		case "services/demo/go.sum":
			if len(f.Content) != 0 {
				t.Errorf("go.sum must be empty, got %q", f.Content)
			}
		}
	}

	shFiles, err := Scaffold(mustLookup(t, "shell-strict"), strictModule("shell"), ScaffoldOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range shFiles {
		if strings.HasSuffix(f.Path, ".sh") != f.Exec {
			t.Errorf("%s: Exec = %v", f.Path, f.Exec)
		}
	}
}

func TestScaffoldRejectsBadInput(t *testing.T) {
	if _, err := Scaffold(mustLookup(t, "python-ratchet"), strictModule("python"), ScaffoldOptions{}); err == nil {
		t.Error("a ratchet profile must not scaffold")
	}
	m := strictModule("go")
	if _, err := Scaffold(mustLookup(t, "go-strict"), m, ScaffoldOptions{}); err == nil {
		t.Error("a go module needs a module path")
	}
	m = strictModule("python")
	m.Name = "Bad Name"
	if _, err := Scaffold(mustLookup(t, "python-strict"), m, ScaffoldOptions{}); err == nil {
		t.Error("a bad module name must be refused")
	}
}

func TestThresholdsAreInTheRenderedConfig(t *testing.T) {
	py, _ := Render(mustLookup(t, "python-strict"), strictModule("python"))
	ruff, pyright, pytest := string(py["services/demo/ruff.toml"]), string(py["services/demo/pyrightconfig.json"]), string(py["services/demo/pytest.ini"])
	for _, want := range []string{`select = ["ALL"]`, "max-complexity = 10", "max-args = 6", "max-branches = 10", "max-statements = 50", `target-version = "py312"`} {
		if !strings.Contains(ruff, want) {
			t.Errorf("ruff.toml lacks %q", want)
		}
	}
	for _, want := range []string{`"typeCheckingMode": "all"`, `"failOnWarnings": true`, `"reportIgnoreCommentWithoutRule": "error"`, `"reportUnnecessaryTypeIgnoreComment": "error"`, `"pythonVersion": "3.12"`} {
		if !strings.Contains(pyright, want) {
			t.Errorf("pyrightconfig.json lacks %q", want)
		}
	}
	for _, want := range []string{"--strict-markers", "--cov-fail-under=80", "xfail_strict = true"} {
		if !strings.Contains(pytest, want) {
			t.Errorf("pytest.ini lacks %q", want)
		}
	}

	ts, _ := Render(mustLookup(t, "typescript-strict"), strictModule("typescript"))
	tsconfig, eslint := string(ts["services/demo/tsconfig.json"]), string(ts["services/demo/eslint.config.mjs"])
	for _, want := range []string{`"strict": true`, `"noUncheckedIndexedAccess": true`} {
		if !strings.Contains(tsconfig, want) {
			t.Errorf("tsconfig.json lacks %q", want)
		}
	}
	for _, want := range []string{"strictTypeChecked", `"ts-ignore": true`, `reportUnusedDisableDirectives: "error"`} {
		if !strings.Contains(eslint, want) {
			t.Errorf("eslint.config.mjs lacks %q", want)
		}
	}
	if !strings.Contains(string(ts["services/demo/vitest.config.ts"]), "lines: 80") {
		t.Error("vitest.config.ts lacks the 80% coverage threshold")
	}

	g, _ := Render(mustLookup(t, "go-strict"), strictModule("go"))
	golangci := string(g["services/demo/.golangci.yml"])
	for _, want := range []string{"default: all", "min-complexity: 15", "require-explanation: true", "require-specific: true", "allow-unused: false"} {
		if !strings.Contains(golangci, want) {
			t.Errorf(".golangci.yml lacks %q", want)
		}
	}

	s, _ := Render(mustLookup(t, "shell-strict"), strictModule("shell"))
	if !strings.Contains(string(s["services/demo/.shellcheckrc"]), "severity=style") {
		t.Error(".shellcheckrc lacks severity=style")
	}
}
