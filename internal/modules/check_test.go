package modules

import (
	"strings"
	"testing"
)

// baseFiles is a clean repo: one python ratchet module, one go strict module.
func baseFiles() map[string]string {
	return map[string]string{
		".github/modules.json": "{}",
		"AGENTS.md":            "# repo\n",
		"app/main.py":          "print('x')\n",
		"tests/test_main.py":   "def test_x(): pass\n",
		"requirements.txt":     "requests==2.0\n",
		"svc/AGENTS.md":        "# svc\n",
		"svc/main.go":          "package main\n",
		"svc/go.sum":           "x\n",
		"svc/strict.cfg":       string(fakeRenderContent("go-strict", baseManifest().Modules[1])),
		"README.md":            "# readme\n",
		"docs/guide.md":        "# g\n",
		"assets/logo.png":      "png",
	}
}

func baseManifest() Manifest {
	return Manifest{
		Version: 1,
		NonCode: []string{"docs/**", "**/*.md"},
		Modules: []Module{
			{
				Name: "app", Include: []string{"app/**", "tests/**"}, Lang: "python",
				Profile: "python-ratchet", Runtime: "3.12", Lockfile: "requirements.txt",
				Commands: map[string]string{"lint": "ruff check ."},
			},
			{
				Name: "svc", Include: []string{"svc/**"}, Lang: "go",
				Profile: "go-strict", Lockfile: "svc/go.sum",
			},
		},
	}
}

func runCheck(t *testing.T, m Manifest, files map[string]string, p Provider) []Violation {
	t.Helper()
	dir, list := writeRepo(t, files)
	return Check(CheckInput{Repo: dir, Manifest: m, Files: list, Provider: p, Now: testNow})
}

func runCheckUntracked(t *testing.T, m Manifest, files map[string]string, untracked []string) []Violation {
	t.Helper()
	dir, list := writeRepo(t, files)
	return Check(CheckInput{Repo: dir, Manifest: m, Files: list, Untracked: untracked, Provider: fakeProvider{}, Now: testNow})
}

func TestCheck_CleanRepo(t *testing.T) {
	vs := runCheck(t, baseManifest(), baseFiles(), fakeProvider{})
	if len(vs) != 0 {
		t.Fatalf("clean repo reported %v", vs)
	}
}

func TestCheck_UnregisteredCodeFile(t *testing.T) {
	files := baseFiles()
	files["frontend/src/App.tsx"] = "export {}"
	files["frontend/src/main.ts"] = "export {}"
	files["frontend/package-lock.json"] = "{}"
	vs := runCheck(t, baseManifest(), files, fakeProvider{})
	var subjects []string
	for _, v := range vs {
		if v.Code == "unregistered" {
			subjects = append(subjects, v.Subject)
		}
	}
	if strings.Join(subjects, ",") != "frontend/src/App.tsx,frontend/src/main.ts" {
		t.Fatalf("unregistered files = %v (all: %v)", subjects, vs)
	}
	v := find(t, vs, "unregistered")
	want := "zenify module add frontend --include 'frontend/**' --lang typescript --profile typescript-strict --lockfile frontend/package-lock.json"
	if v.Fix != want {
		t.Errorf("fix = %q, want %q", v.Fix, want)
	}
}

// A directory with two languages must get two modules that do not overlap, so
// the fix for each is narrowed by extension and the names differ.
func TestCheck_UnregisteredMixedLanguageDirectory(t *testing.T) {
	files := baseFiles()
	files["web/src/a.ts"] = "export {}"
	files["web/src/b.tsx"] = "export {}"
	files["web/tools/seed.py"] = "x = 1\n"
	files["web/package-lock.json"] = "{}"
	fixes := map[string]string{}
	for _, v := range runCheck(t, baseManifest(), files, fakeProvider{}) {
		if v.Code == "unregistered" {
			fixes[v.Subject] = v.Fix
		}
	}
	ts := "zenify module add web-typescript --include 'web/**/*.ts' --include 'web/**/*.tsx' --lang typescript --profile typescript-strict --lockfile web/package-lock.json"
	py := "zenify module add web-python --include 'web/**/*.py' --lang python --profile python-strict --lockfile requirements.txt"
	if fixes["web/src/a.ts"] != ts || fixes["web/src/b.tsx"] != ts {
		t.Errorf("typescript fix = %q", fixes["web/src/a.ts"])
	}
	if fixes["web/tools/seed.py"] != py {
		t.Errorf("python fix = %q", fixes["web/tools/seed.py"])
	}
}

// A suggested include must never match a file another module already owns:
// the fix has to leave the repo with no overlap.
func TestCheck_UnregisteredSuggestionNeverOverlapsAnOwnedFile(t *testing.T) {
	files := baseFiles()
	files["scripts/lib/util.py"] = "x = 1\n"
	files["scripts/run.sh"] = "echo hi\n"
	m := baseManifest()
	m.Modules = append(m.Modules, Module{Name: "scripts-py", Include: []string{"scripts/**/*.py"}, Lang: "python", Profile: "python-ratchet", Lockfile: "requirements.txt"})
	v := find(t, runCheck(t, m, files, fakeProvider{}), "unregistered")
	if want := "zenify module add scripts-shell --include 'scripts/**/*.sh' --lang shell --profile shell-strict"; v.Fix != want {
		t.Errorf("fix = %q, want %q", v.Fix, want)
	}

	// Narrowing by extension still overlaps a module on scripts/a/**: fall back
	// to the exact paths of the loose files.
	files = baseFiles()
	files["scripts/a/x.py"] = "x = 1\n"
	files["scripts/run.py"] = "y = 2\n"
	m = baseManifest()
	m.Modules = append(m.Modules, Module{Name: "scripts-a", Include: []string{"scripts/a/**"}, Lang: "python", Profile: "python-ratchet", Lockfile: "requirements.txt"})
	v = find(t, runCheck(t, m, files, fakeProvider{}), "unregistered")
	if v.Subject != "scripts/run.py" || !strings.Contains(v.Fix, "--include 'scripts/run.py'") || strings.Contains(v.Fix, "scripts/**") {
		t.Errorf("fix = %+v", v)
	}
}

// A language the kit has no profile for cannot be held by any module, even a
// module that happens to include the file.
func TestCheck_LanguageWithoutProfileInsideAModule(t *testing.T) {
	files := baseFiles()
	files["svc/extra.rs"] = "fn main() {}"
	v := find(t, runCheck(t, baseManifest(), files, fakeProvider{}), "no-profile")
	if v.Subject != "svc/extra.rs" || !strings.Contains(v.Fix, "PR to zenify-kit") {
		t.Errorf("no-profile = %+v", v)
	}
}

func TestCheck_NamelessModuleIsNamedByIndex(t *testing.T) {
	m := baseManifest()
	m.Modules = append(m.Modules, Module{Include: []string{"x/**"}, Lang: "python", Profile: "python-ratchet"})
	vs := runCheck(t, m, baseFiles(), fakeProvider{})
	var lock Violation
	for _, v := range vs {
		if v.Code == "lockfile" {
			lock = v
		}
	}
	if lock.Subject != "modules[2]" {
		t.Errorf("lockfile subject = %q, want modules[2]", lock.Subject)
	}
}

// A suggested name must not collide with a module already in the manifest.
func TestCheck_UnregisteredNameAvoidsExistingModule(t *testing.T) {
	files := baseFiles()
	files["svc2/run.py"] = "x = 1\n"
	m := baseManifest()
	m.Modules = append(m.Modules, Module{Name: "svc2", Include: []string{"nothing/**"}, Lang: "python", Profile: "python-ratchet", Lockfile: "requirements.txt"})
	v := find(t, runCheck(t, m, files, fakeProvider{}), "unregistered")
	if !strings.Contains(v.Fix, "module add svc2-2 ") {
		t.Errorf("fix = %q, want a name that is free", v.Fix)
	}
}

// A scratch file that git has not seen (a sentinel, a notes file) must not make
// the check fail on a developer's machine and pass in CI, but a new code file
// outside every module must fail before it is even staged.
func TestCheck_UntrackedFilesAreCheckedOnlyWhenTheyAreCode(t *testing.T) {
	files := baseFiles()
	files[".wt-keep"] = ""
	files["notes.txt"] = "scratch"
	files["new/tool.py"] = "x = 1\n"
	vs := runCheckUntracked(t, baseManifest(), files, []string{".wt-keep", "notes.txt", "new/tool.py"})
	if len(vs) != 1 || vs[0].Code != "unregistered" || vs[0].Subject != "new/tool.py" {
		t.Fatalf("violations = %+v, want only new/tool.py unregistered", vs)
	}
	// The same files, tracked, are all reported.
	if got := len(runCheck(t, baseManifest(), files, fakeProvider{})); got != 3 {
		t.Errorf("tracked: %d violations, want 3", got)
	}
}

func TestCheck_UnregisteredRootFile(t *testing.T) {
	files := baseFiles()
	files["tool.py"] = "x = 1\n"
	v := find(t, runCheck(t, baseManifest(), files, fakeProvider{}), "unregistered")
	if !strings.Contains(v.Fix, "module add tool --include 'tool.py' --lang python --profile python-strict") {
		t.Errorf("fix = %q", v.Fix)
	}
}

func TestCheck_UnregisteredLanguageWithoutProfile(t *testing.T) {
	files := baseFiles()
	files["native/lib.rs"] = "fn main() {}"
	v := find(t, runCheck(t, baseManifest(), files, fakeProvider{}), "unregistered")
	if !strings.Contains(v.Fix, "PR to zenify-kit") || !strings.Contains(v.Fix, "rust") {
		t.Errorf("a language without a profile must point at a kit PR, got %q", v.Fix)
	}
}

func TestCheck_FileInTwoModules(t *testing.T) {
	m := baseManifest()
	m.Modules[1].Include = []string{"svc/**", "app/**"}
	v := find(t, runCheck(t, m, baseFiles(), fakeProvider{}), "overlap")
	if v.Subject != "app/main.py" || !strings.Contains(v.Message, "app, svc") {
		t.Errorf("overlap violation = %+v", v)
	}
}

func TestCheck_UnknownExtension(t *testing.T) {
	files := baseFiles()
	files["config/settings.yml"] = "a: 1"
	files["Dockerfile"] = "FROM x"
	vs := runCheck(t, baseManifest(), files, fakeProvider{})
	var yml, docker Violation
	for _, v := range vs {
		if v.Code != "unknown-extension" {
			continue
		}
		switch v.Subject {
		case "config/settings.yml":
			yml = v
		case "Dockerfile":
			docker = v
		}
	}
	if !strings.Contains(yml.Fix, `"**/*.yml"`) || !strings.Contains(yml.Fix, "nonCode") {
		t.Errorf("yml fix = %q", yml.Fix)
	}
	if !strings.Contains(docker.Fix, `"**/Dockerfile"`) {
		t.Errorf("extensionless fix = %q", docker.Fix)
	}
	m := baseManifest()
	m.NonCode = append(m.NonCode, "**/*.yml", "**/Dockerfile")
	if vs := runCheck(t, m, files, fakeProvider{}); len(vs) != 0 {
		t.Errorf("nonCode globs did not clear the violations: %v", vs)
	}
}

func TestCheck_BuiltInAssetsAndDeclaredLockfilesNeedNoRegistration(t *testing.T) {
	files := baseFiles()
	for _, p := range []string{"a/x.png", "a/y.JPG", "a/f.woff2", "a/d.pdf", "a/r.xlsx", "a/t.csv", "package-lock.json", "uv.lock", ".gitignore", "LICENSE", "poetry.lock", "go.sum"} {
		files[p] = "x"
	}
	if vs := runCheck(t, baseManifest(), files, fakeProvider{}); len(vs) != 0 {
		t.Fatalf("built-in assets were flagged: %v", vs)
	}
	// requirements.txt is only exempt because a module declares it as lockfile.
	m := baseManifest()
	m.Modules[0].Lockfile = ""
	vs := runCheck(t, m, baseFiles(), fakeProvider{})
	if !has(vs, "unknown-extension") || !has(vs, "lockfile") {
		t.Errorf("undeclared requirements.txt should be unknown and the module lockfile-less: %v", codes(vs))
	}
}

func TestCheck_ModuleProfile(t *testing.T) {
	m := baseManifest()
	m.Modules[0].Profile = "python-bogus"
	v := find(t, runCheck(t, m, baseFiles(), fakeProvider{}), "bad-profile")
	if !strings.Contains(v.Message, "python-ratchet") || !strings.Contains(v.Message, "python-strict") {
		t.Errorf("message should list the profiles for the language: %q", v.Message)
	}

	m = baseManifest()
	m.Modules[0].Lang = "rust"
	m.Modules[0].Profile = "rust-strict"
	v = find(t, runCheck(t, m, baseFiles(), fakeProvider{}), "no-profile")
	if !strings.Contains(v.Fix, "PR to zenify-kit") {
		t.Errorf("fix should point at a kit PR: %q", v.Fix)
	}

	m = baseManifest()
	m.Modules[0].Profile = "go-strict" // language python, profile for go
	if !has(runCheck(t, m, baseFiles(), fakeProvider{}), "bad-profile") {
		t.Error("a profile for another language must be rejected")
	}
}

func TestCheck_CommandsOnlyOnRatchet(t *testing.T) {
	m := baseManifest()
	m.Modules[1].Commands = map[string]string{"lint": "true"}
	v := find(t, runCheck(t, m, baseFiles(), fakeProvider{}), "commands-on-strict")
	if v.Subject != "svc" {
		t.Errorf("subject = %q", v.Subject)
	}
	m = baseManifest()
	m.Modules[0].Commands["format"] = "black ."
	if !has(runCheck(t, m, baseFiles(), fakeProvider{}), "commands-invalid") {
		t.Error("an unknown command key must be rejected")
	}
	m = baseManifest()
	m.Modules[0].Commands["test"] = "  "
	if !has(runCheck(t, m, baseFiles(), fakeProvider{}), "commands-invalid") {
		t.Error("an empty command must be rejected")
	}
}

func TestCheck_ExceptionsOnlyOnStrictAndExpire(t *testing.T) {
	m := baseManifest()
	m.Modules[0].Exceptions = []Exception{{Rule: "PLR0913", Reason: "r", Expires: "2027-01-01"}}
	if !has(runCheck(t, m, baseFiles(), fakeProvider{}), "exceptions-on-ratchet") {
		t.Error("exceptions on a ratchet module must be rejected")
	}

	files := baseFiles()
	m = baseManifest()
	m.Modules[1].Exceptions = []Exception{{Rule: "gocognit", Reason: "legacy", Expires: "2026-12-09"}}
	files["svc/strict.cfg"] = string(fakeRenderContent("go-strict", m.Modules[1]))
	if vs := runCheck(t, m, files, fakeProvider{}); len(vs) != 0 {
		t.Errorf("an exception expiring today is still valid: %v", vs)
	}
	m.Modules[1].Exceptions[0].Expires = "2026-12-08"
	files["svc/strict.cfg"] = string(fakeRenderContent("go-strict", m.Modules[1]))
	v := find(t, runCheck(t, m, files, fakeProvider{}), "exception-expired")
	if !strings.Contains(v.Message, "gocognit") || !strings.Contains(v.Message, "2026-12-08") {
		t.Errorf("expired message = %q", v.Message)
	}

	for name, e := range map[string]Exception{
		"no rule":    {Reason: "r", Expires: "2027-01-01"},
		"no reason":  {Rule: "x", Expires: "2027-01-01"},
		"no expires": {Rule: "x", Reason: "r"},
		"bad date":   {Rule: "x", Reason: "r", Expires: "31/12/2027"},
	} {
		m = baseManifest()
		m.Modules[1].Exceptions = []Exception{e}
		if !has(runCheck(t, m, files, fakeProvider{}), "exception-invalid") {
			t.Errorf("%s: exception-invalid not reported", name)
		}
	}
}

func TestCheck_Lockfile(t *testing.T) {
	m := baseManifest()
	m.Modules[0].Lockfile = "missing.txt"
	v := find(t, runCheck(t, m, baseFiles(), fakeProvider{}), "lockfile")
	if !strings.Contains(v.Message, "missing.txt") {
		t.Errorf("message = %q", v.Message)
	}
	m = baseManifest()
	m.Modules[0].Lockfile = ""
	if !has(runCheck(t, m, baseFiles(), fakeProvider{}), "lockfile") {
		t.Error("a module with no lockfile must fail")
	}
	// A shell module has no dependency manifest, so no lockfile is required.
	files := baseFiles()
	files["scripts/run.sh"] = "echo hi"
	files["scripts/AGENTS.md"] = "# s"
	m = baseManifest()
	m.Modules = append(m.Modules, Module{Name: "scripts", Include: []string{"scripts/**"}, Lang: "shell", Profile: "shell-ratchet", Commands: map[string]string{"lint": "shellcheck scripts/*.sh"}})
	if vs := runCheck(t, m, files, fakeProvider{}); len(vs) != 0 {
		t.Errorf("shell module without lockfile flagged: %v", vs)
	}
}

func TestCheck_AgentsDoc(t *testing.T) {
	// A ratchet module may rely on the nearest parent's file.
	files := baseFiles()
	delete(files, "AGENTS.md")
	v := find(t, runCheck(t, baseManifest(), files, fakeProvider{}), "agents-missing")
	if v.Subject != "app" && v.Subject != "svc" {
		t.Errorf("subject = %q", v.Subject)
	}

	files = baseFiles()
	files["CLAUDE.md"] = files["AGENTS.md"]
	delete(files, "AGENTS.md")
	if has(runCheck(t, baseManifest(), files, fakeProvider{}), "agents-missing") {
		t.Error("CLAUDE.md must satisfy the rule as well as AGENTS.md")
	}

	// A strict module needs its own file, a parent's does not count.
	files = baseFiles()
	delete(files, "svc/AGENTS.md")
	v = find(t, runCheck(t, baseManifest(), files, fakeProvider{}), "agents-own")
	if v.Subject != "svc" || !strings.Contains(v.Fix, "svc/AGENTS.md") {
		t.Errorf("agents-own = %+v", v)
	}
}

func TestCheck_AgentsDocSize(t *testing.T) {
	files := baseFiles()
	files["svc/AGENTS.md"] = strings.Repeat("a", MaxDocBytes)
	if has(runCheck(t, baseManifest(), files, fakeProvider{}), "agents-size") {
		t.Error("exactly 8 KiB is allowed")
	}
	files["svc/AGENTS.md"] = strings.Repeat("a", MaxDocBytes+1)
	v := find(t, runCheck(t, baseManifest(), files, fakeProvider{}), "agents-size")
	if v.Subject != "svc/AGENTS.md" || !strings.Contains(v.Message, "8193") {
		t.Errorf("agents-size = %+v", v)
	}
}

func TestCheck_AntiTamper(t *testing.T) {
	files := baseFiles()
	files["svc/strict.cfg"] = string(fakeRenderContent("go-strict", baseManifest().Modules[1])) + "extra-rule=off\n"
	v := find(t, runCheck(t, baseManifest(), files, fakeProvider{}), "tampered")
	if v.Subject != "svc/strict.cfg" || v.Fix != "zenify modules render" {
		t.Errorf("tampered = %+v", v)
	}

	delete(files, "svc/strict.cfg")
	v = find(t, runCheck(t, baseManifest(), files, fakeProvider{}), "render-missing")
	if v.Fix != "zenify modules render" {
		t.Errorf("render-missing = %+v", v)
	}

	// A ratchet module renders nothing, so there is nothing to tamper with.
	if has(runCheck(t, baseManifest(), baseFiles(), fakeProvider{}), "tampered") {
		t.Error("clean render flagged")
	}

	vs := runCheck(t, baseManifest(), baseFiles(), fakeProvider{renderErr: errFake})
	if !has(vs, "render-error") {
		t.Errorf("render error not reported: %v", codes(vs))
	}
}

func TestCheck_RenderedFilesAreNotUnknownExtensions(t *testing.T) {
	// strict.cfg has an extension the kit does not know; it is covered by the
	// byte comparison, so it must not also need a nonCode entry.
	if vs := runCheck(t, baseManifest(), baseFiles(), fakeProvider{}); len(vs) != 0 {
		t.Fatalf("rendered file flagged: %v", vs)
	}
}

func TestCheck_ManifestShape(t *testing.T) {
	m := baseManifest()
	m.Modules = append(m.Modules, Module{Name: "app", Include: []string{"x/**"}, Lang: "python", Profile: "python-ratchet", Lockfile: "requirements.txt"})
	if !has(runCheck(t, m, baseFiles(), fakeProvider{}), "module-invalid") {
		t.Error("duplicate module name must be reported")
	}
	for name, mod := range map[string]Module{
		"bad name":      {Name: "Bad Name", Include: []string{"x/**"}, Lang: "python", Profile: "python-ratchet", Lockfile: "requirements.txt"},
		"no include":    {Name: "n", Lang: "python", Profile: "python-ratchet", Lockfile: "requirements.txt"},
		"bad glob":      {Name: "n", Include: []string{"x/"}, Lang: "python", Profile: "python-ratchet", Lockfile: "requirements.txt"},
		"no lang":       {Name: "n", Include: []string{"x/**"}, Profile: "python-ratchet", Lockfile: "requirements.txt"},
		"no profile":    {Name: "n", Include: []string{"x/**"}, Lang: "python", Lockfile: "requirements.txt"},
		"escaping glob": {Name: "n", Include: []string{"../x/**"}, Lang: "python", Profile: "python-ratchet", Lockfile: "requirements.txt"},
	} {
		m = baseManifest()
		m.Modules = append(m.Modules, mod)
		if !has(runCheck(t, m, baseFiles(), fakeProvider{}), "module-invalid") {
			t.Errorf("%s: module-invalid not reported", name)
		}
	}
	m = baseManifest()
	m.NonCode = append(m.NonCode, "bad/")
	if !has(runCheck(t, m, baseFiles(), fakeProvider{}), "module-invalid") {
		t.Error("an invalid nonCode glob must be reported")
	}
}

func TestCheck_EveryViolationHasAFix(t *testing.T) {
	m := baseManifest()
	m.Modules[0].Profile = "python-bogus"
	m.Modules[1].Commands = map[string]string{"lint": "x"}
	m.Modules[1].Exceptions = []Exception{{Rule: "r", Reason: "r", Expires: "2020-01-01"}}
	files := baseFiles()
	files["frontend/a.ts"] = "x"
	files["x.yml"] = "x"
	delete(files, "svc/AGENTS.md")
	delete(files, "svc/strict.cfg")
	vs := runCheck(t, m, files, fakeProvider{})
	if len(vs) < 6 {
		t.Fatalf("expected a pile of violations, got %v", vs)
	}
	for _, v := range vs {
		if strings.TrimSpace(v.Fix) == "" || strings.TrimSpace(v.Message) == "" || v.Code == "" {
			t.Errorf("incomplete violation: %+v", v)
		}
	}
}

func TestCheck_OutputIsDeterministic(t *testing.T) {
	files := baseFiles()
	files["z/a.ts"] = "x"
	files["b/a.ts"] = "x"
	first := runCheck(t, baseManifest(), files, fakeProvider{})
	for i := 0; i < 5; i++ {
		again := runCheck(t, baseManifest(), files, fakeProvider{})
		if len(again) != len(first) {
			t.Fatal("violation count changed between runs")
		}
		for j := range first {
			if first[j] != again[j] {
				t.Fatalf("order changed at %d: %+v vs %+v", j, first[j], again[j])
			}
		}
	}
}

func TestGroupViolations(t *testing.T) {
	vs := []Violation{
		{Code: "unregistered", Subject: "frontend/a.ts", Message: "m", Fix: "f1"},
		{Code: "unregistered", Subject: "frontend/b.ts", Message: "m", Fix: "f1"},
		{Code: "unregistered", Subject: "tool/c.py", Message: "m", Fix: "f2"},
		{Code: "lockfile", Subject: "app", Message: "l", Fix: "f3"},
	}
	g := GroupViolations(vs)
	if len(g) != 3 {
		t.Fatalf("groups = %+v", g)
	}
	if g[0].Fix != "f1" || len(g[0].Subjects) != 2 || g[0].Subjects[1] != "frontend/b.ts" {
		t.Errorf("first group = %+v", g[0])
	}
}

// A python module whose include swallows a .ts or .go file must not own it:
// the language's gates run per module, so the file would never be checked.
func TestCheck_ModuleOwnsOnlyFilesOfItsLanguage(t *testing.T) {
	files := baseFiles()
	files["app/web/index.ts"] = "export {}"
	files["app/tools/gen.go"] = "package main"
	files["app/web/package-lock.json"] = "{}"
	vs := runCheck(t, baseManifest(), files, fakeProvider{})
	got := map[string]Violation{}
	for _, v := range vs {
		if v.Code == "wrong-language" {
			got[v.Subject] = v
		}
		if v.Code == "unregistered" || v.Code == "overlap" {
			t.Errorf("unexpected %s on %s", v.Code, v.Subject)
		}
	}
	ts, ok := got["app/web/index.ts"]
	if !ok || len(got) != 2 {
		t.Fatalf("want wrong-language for the .ts and .go file, got %v", codes(vs))
	}
	if !strings.Contains(ts.Message, "app (python)") {
		t.Errorf("message must name the python module: %q", ts.Message)
	}
	if !strings.Contains(ts.Fix, `narrow "include" of app (python) in `+ManifestPath) || !strings.Contains(ts.Fix, "zenify module add app-typescript --include 'app/**/*.ts' --lang typescript --profile typescript-strict") {
		t.Errorf("fix must narrow the python module and carry a runnable module add: %q", ts.Fix)
	}
}

// A file with a module of its own language is owned by that module even when
// a module of another language also matches it only by glob.
func TestCheck_FileOwnedByMatchingLanguageModuleIsClean(t *testing.T) {
	files := baseFiles()
	files["app/web/index.ts"] = "export {}"
	files["app/web/package-lock.json"] = "{}"
	m := baseManifest()
	m.Modules = append(m.Modules, Module{Name: "web", Include: []string{"app/web/**/*.ts"}, Lang: "typescript", Profile: "typescript-ratchet", Lockfile: "app/web/package-lock.json", Commands: map[string]string{"lint": "eslint ."}})
	for _, v := range runCheck(t, m, files, fakeProvider{}) {
		if v.Code == "wrong-language" || v.Code == "unregistered" {
			t.Errorf("unexpected %s on %s", v.Code, v.Subject)
		}
	}
}

// One fix covers a whole directory and language, so a loose file next to a
// wrong-language one must carry the same narrowing step: the suggested include
// would otherwise also match the file the python module swallowed.
func TestCheck_UnregisteredFileInGroupWithWrongLanguageFileNamesTheModule(t *testing.T) {
	files := baseFiles()
	files["lib/a.ts"] = "export {}"
	files["lib/b.ts"] = "export {}"
	files["lib/package-lock.json"] = "{}"
	m := baseManifest()
	m.Modules = append(m.Modules, Module{Name: "lib-py", Include: []string{"lib/a.*"}, Lang: "python", Profile: "python-ratchet", Lockfile: "requirements.txt", Commands: map[string]string{"lint": "ruff check ."}})
	byFile := map[string]Violation{}
	for _, v := range runCheck(t, m, files, fakeProvider{}) {
		byFile[v.Subject] = v
	}
	if byFile["lib/a.ts"].Code != "wrong-language" || byFile["lib/b.ts"].Code != "unregistered" {
		t.Fatalf("codes = %+v", byFile)
	}
	for _, f := range []string{"lib/a.ts", "lib/b.ts"} {
		if !strings.Contains(byFile[f].Fix, `narrow "include" of lib-py (python)`) {
			t.Errorf("%s fix must name lib-py: %q", f, byFile[f].Fix)
		}
	}
}

func staticManifest() Manifest {
	m := baseManifest()
	m.StaticAssets = []string{"web/static/**"}
	return m
}

func TestCheck_StaticAssetFilesPass(t *testing.T) {
	files := baseFiles()
	files["web/static/app.js"] = "console.log(1)\n"
	files["web/static/app.css"] = "a{}\n"
	files["web/static/index.html"] = "<p>x</p>\n"
	if vs := runCheck(t, staticManifest(), files, fakeProvider{}); len(vs) != 0 {
		t.Fatalf("static assets reported %v", vs)
	}
}

func TestCheck_JSWithoutStaticAssetStillFails(t *testing.T) {
	files := baseFiles()
	files["web/static/app.js"] = "console.log(1)\n"
	vs := runCheck(t, baseManifest(), files, fakeProvider{})
	if len(vs) == 0 {
		t.Fatal("a .js file in no module and no class passed silently")
	}
}

func TestCheck_StaticGlobNeverExemptsRealCode(t *testing.T) {
	files := baseFiles()
	files["web/static/tool.py"] = "x = 1\n"
	files["web/static/b.ts"] = "export {}\n"
	vs := runCheck(t, staticManifest(), files, fakeProvider{})
	n := 0
	for _, v := range vs {
		if v.Code == "static-not-static" {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("want 2 static-not-static violations, got %v", vs)
	}
}

func TestCheck_StaticAssetOverlapWithModuleFails(t *testing.T) {
	files := baseFiles()
	files["app/static/x.js"] = "1\n"
	m := baseManifest()
	m.Modules = append(m.Modules, Module{Name: "ui", Include: []string{"app/static/**"}, Lang: "typescript", Profile: "typescript-ratchet", Lockfile: "requirements.txt", Commands: map[string]string{"lint": "x"}})
	m.StaticAssets = []string{"app/static/**"}
	if vs := runCheck(t, m, files, fakeProvider{}); !has(vs, "overlap") {
		t.Fatalf("want overlap, got %v", vs)
	}
}

func TestValidateManifest_BadStaticGlob(t *testing.T) {
	m := baseManifest()
	m.StaticAssets = []string{"../x/**"}
	if vs := ValidateManifest(m, fakeProvider{}, testNow); !has(vs, "module-invalid") {
		t.Fatalf("want module-invalid, got %v", vs)
	}
}

func TestMarshal_OmitsEmptyStaticAssets(t *testing.T) {
	b, _ := Marshal(baseManifest())
	if strings.Contains(string(b), "staticAssets") {
		t.Fatalf("empty staticAssets must not be written: %s", b)
	}
}

func TestCheck_UntrackedNonCodeUnderStaticGlobIgnored(t *testing.T) {
	files := baseFiles()
	files["web/static/notes.txt"] = "scratch\n"
	m := staticManifest()
	dir, list := writeRepo(t, files)
	vs := Check(CheckInput{Repo: dir, Manifest: m, Files: list, Untracked: []string{"web/static/notes.txt"}, Provider: fakeProvider{}, Now: testNow})
	if len(vs) != 0 {
		t.Fatalf("untracked scratch file reported %v", vs)
	}
}

func TestCheck_ModuleAddFixAvoidsStaticAssets(t *testing.T) {
	files := baseFiles()
	files["web/a.ts"] = "export {}\n"
	files["web/static/app.js"] = "1\n"
	m := baseManifest()
	m.StaticAssets = []string{"web/static/**"}
	v := find(t, runCheck(t, m, files, fakeProvider{}), "unregistered")
	if strings.Contains(v.Fix, "'web/**'") || strings.Contains(v.Fix, "web/**") && !strings.Contains(v.Fix, "web/a.ts") && !strings.Contains(v.Fix, "*.ts") {
		t.Fatalf("fix would swallow the static asset: %s", v.Fix)
	}
}

func TestCheck_UntrackedWebFileOverlapStillReported(t *testing.T) {
	files := baseFiles()
	files["app/static/index.html"] = "<p/>\n"
	m := baseManifest()
	m.StaticAssets = []string{"app/static/**"}
	m.Modules[0].Include = append(m.Modules[0].Include, "app/static/**")
	dir, list := writeRepo(t, files)
	vs := Check(CheckInput{Repo: dir, Manifest: m, Files: list, Untracked: []string{"app/static/index.html"}, Provider: fakeProvider{}, Now: testNow})
	if !has(vs, "overlap") {
		t.Fatalf("want overlap for untracked web file, got %v", vs)
	}
}
