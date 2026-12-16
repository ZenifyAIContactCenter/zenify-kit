package wt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeWorktreeJSON(t *testing.T, root, body string) {
	t.Helper()
	dir := filepath.Join(root, ".claude")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "worktree.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoad_ArrayPortRangeAndDefaults(t *testing.T) {
	root := t.TempDir()
	writeWorktreeJSON(t, root, `{"abbrev":"cch","baseRef":"origin/staging","portRange":[3250,3299],"deps":"clone"}`)
	c, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if c.Abbrev != "cch" || c.BaseRef != "origin/staging" {
		t.Fatalf("scalar wrong: %+v", c)
	}
	if c.PortRange != [2]int{3250, 3299} {
		t.Fatalf("array portRange wrong: %v", c.PortRange)
	}
	// defaults for missing keys
	if c.WorktreeDir != ".worktrees/" || c.PortEnv != "PORT" || c.User != "" {
		t.Fatalf("defaults wrong: %+v", c)
	}
}

func TestLoad_StringPortRangeLegacy(t *testing.T) {
	root := t.TempDir()
	writeWorktreeJSON(t, root, `{"portRange":"3100 3999"}`)
	c, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if c.PortRange != [2]int{3100, 3999} {
		t.Fatalf("string portRange wrong: %v", c.PortRange)
	}
}

func TestLoad_MissingFile(t *testing.T) {
	if _, err := Load(t.TempDir()); err == nil {
		t.Fatal("want error for missing worktree.json")
	}
}

func TestLoad_NullPortRangeUsesDefault(t *testing.T) {
	root := t.TempDir()
	writeWorktreeJSON(t, root, `{"portRange":null}`)
	c, err := Load(root)
	if err != nil {
		t.Fatalf("explicit null portRange must fall back to default, got err: %v", err)
	}
	if c.PortRange != [2]int{3100, 3999} {
		t.Fatalf("null portRange wrong: %v", c.PortRange)
	}
}

func TestConfigGateHotfixStanza(t *testing.T) {
	dir := t.TempDir()
	body := `{
	  "abbrev":"lumi","baseRef":"origin/staging",
	  "hotfix":{"baseStrategy":"standalone"},
	  "gate":{"sharedStore":false}
	}`
	writeWorktreeJSON(t, dir, body)
	c, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.HotfixBaseStrategy != "standalone" {
		t.Fatalf("baseStrategy=%q, want standalone", c.HotfixBaseStrategy)
	}
	if c.GateSharedStore {
		t.Fatal("lumi-agent must have sharedStore=false")
	}
}

func TestConfigHotfixDefaultsStaging(t *testing.T) {
	dir := t.TempDir()
	writeWorktreeJSON(t, dir, `{"abbrev":"x"}`)
	c, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.HotfixBaseStrategy != "staging" {
		t.Fatalf("default baseStrategy=%q, want staging", c.HotfixBaseStrategy)
	}
}

func TestConfigDepsDirDefault(t *testing.T) {
	dir := t.TempDir()
	writeWorktreeJSON(t, dir, `{"abbrev":"x"}`) // depsDir not declared
	c, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.DepsDir != "node_modules" {
		t.Fatalf("DepsDir default = %q, want node_modules", c.DepsDir)
	}
}

func TestConfigDepsDirCustom(t *testing.T) {
	dir := t.TempDir()
	writeWorktreeJSON(t, dir, `{"abbrev":"x","depsDir":"vendor"}`)
	c, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.DepsDir != "vendor" {
		t.Fatalf("DepsDir = %q, want vendor", c.DepsDir)
	}
}

// The branch's <username> must come from the dev running wt, never a
// hardcoded name: declared > user.name > user.email local part > $USER.
func TestBranchUser_Resolution(t *testing.T) {
	named := fakeRunner{out: map[string]string{
		"/r|config --get user.name":  "phuthuycoding\n",
		"/r|config --get user.email": "quyentm@zenify.vn\n",
	}}
	if got := BranchUser(named, "/r", ""); got != "phuthuycoding" {
		t.Errorf("want git user.name, got %q", got)
	}
	if got := BranchUser(fakeRunner{out: map[string]string{"/r|config --get user.name": "Ta Manh Quyen\n"}}, "/r", ""); got != "Ta-Manh-Quyen" {
		t.Errorf("want ref-safe user.name, got %q", got)
	}
	email := fakeRunner{out: map[string]string{"/r|config --get user.email": "quyentm@zenify.vn\n"}}
	if got := BranchUser(email, "/r", "lead"); got != "lead" {
		t.Errorf("declared user must win, got %q", got)
	}
	if got := BranchUser(email, "/r", ""); got != "quyentm" {
		t.Errorf("want email local part, got %q", got)
	}
	noEmail := fakeRunner{err: map[string]error{"/r|config --get user.email": errFake}}
	t.Setenv("USERNAME", "")
	t.Setenv("USER", "alice")
	if got := BranchUser(noEmail, "/r", ""); got != "alice" {
		t.Errorf("want $USER fallback, got %q", got)
	}
}

// Characters git rejects in a ref must not reach the branch name, and an
// unusable candidate falls through to the next source.
func TestBranchUser_SanitizesAndFallsThrough(t *testing.T) {
	t.Setenv("USER", "")
	t.Setenv("USERNAME", "Win User")
	cases := map[string]string{
		"a~b:c@x.com":    "a-b-c",
		".first..last@x": "first.last",
		"name.lock@x":    "name",
		"~~~@x":          "Win-User", // cleans to empty → $USERNAME (Windows)
	}
	for email, want := range cases {
		r := fakeRunner{out: map[string]string{"/r|config --get user.email": email}}
		if got := BranchUser(r, "/r", ""); got != want {
			t.Errorf("email %q: got %q, want %q", email, got, want)
		}
	}
}

func TestHotfixBase(t *testing.T) {
	cases := []struct {
		name, body, want, errHas string
	}{
		{"custom ref", `{"abbrev":"x","baseRef":"origin/staging","hotfixBaseRef":"origin/main","hotfix":{"baseStrategy":"custom"}}`, "origin/main", ""},
		{"custom without ref", `{"abbrev":"x","hotfix":{"baseStrategy":"custom"}}`, "", "hotfixBaseRef"},
		{"release-latest retired", `{"abbrev":"x","hotfix":{"baseStrategy":"release-latest"}}`, "", "custom"},
		{"no stanza follows baseRef", `{"abbrev":"x","baseRef":"origin/main"}`, "origin/main", ""},
		{"staging follows baseRef", `{"abbrev":"x","baseRef":"origin/develop","hotfix":{"baseStrategy":"staging"}}`, "origin/develop", ""},
		{"hotfixBaseRef wins without custom", `{"abbrev":"x","baseRef":"origin/staging","hotfixBaseRef":"origin/main"}`, "origin/main", ""},
		{"unknown strategy", `{"abbrev":"x","hotfix":{"baseStrategy":"latest"}}`, "", "baseStrategy"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeWorktreeJSON(t, dir, tc.body)
			c, err := Load(dir)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			got, err := HotfixBase(c)
			if tc.errHas != "" {
				if err == nil || !strings.Contains(err.Error(), tc.errHas) {
					t.Fatalf("want error containing %q, got %q, %v", tc.errHas, got, err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestLoad_PlaneStanza(t *testing.T) {
	root := t.TempDir()
	writeWorktreeJSON(t, root, `{"plane":{"project":"ai","labels":{"product":"lumi"}}}`)
	c, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if c.Plane == nil || c.Plane.Project != "AI" {
		t.Fatalf("plane = %+v, want project AI", c.Plane)
	}
	if got := c.PlaneLabels(); len(got) != 1 || got[0] != "product/lumi" {
		t.Errorf("labels = %v", got)
	}
}

func TestLoad_PlaneAbsentOrEmpty(t *testing.T) {
	for _, body := range []string{`{}`, `{"plane":{}}`, `{"plane":{"project":" "}}`, `{"plane":null}`} {
		root := t.TempDir()
		writeWorktreeJSON(t, root, body)
		c, err := Load(root)
		if err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		if c.Plane != nil || c.PlaneLabels() != nil {
			t.Errorf("%s: plane = %+v, want undeclared", body, c.Plane)
		}
	}
}

func TestLoad_PlaneInvalid(t *testing.T) {
	// A bad stanza never breaks Load (wt new must keep working); it is ignored and reported in PlaneErr.
	for _, body := range []string{
		`{"plane":{"project":"A I"}}`,
		`{"plane":{"project":"1AI"}}`,
		`{"plane":{"project":"AI","labels":{"product":"a/b"}}}`,
		`{"plane":{"project":"AI","labels":{"":"x"}}}`,
		`{"plane":{"project":"AI","labels":{"product":""}}}`,
		`{"plane":{"project":123}}`,
		`{"plane":"AI"}`,
		`{"plane":{"project":"AI","labels":["a"]}}`,
	} {
		root := t.TempDir()
		writeWorktreeJSON(t, root, body)
		c, err := Load(root)
		if err != nil {
			t.Errorf("%s: Load failed: %v", body, err)
			continue
		}
		if c.Plane != nil || c.PlaneErr == "" {
			t.Errorf("%s: plane=%+v err=%q, want ignored with PlaneErr", body, c.Plane, c.PlaneErr)
		}
	}
}

func writeCfg(t *testing.T, body string) *Config {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".claude", "worktree.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return c
}

func TestLoad_Checks(t *testing.T) {
	c := writeCfg(t, `{"checks":[{"name":"lint","run":"ruff check .","paths":["**/*.py"]},{"name":"test","run":"pytest tests/unit"}]}`)
	if c.ChecksErr != "" || len(c.Checks) != 2 || c.Checks[0].Run != "ruff check ." {
		t.Fatalf("checks = %+v err %q", c.Checks, c.ChecksErr)
	}
	for _, body := range []string{`{}`, `{"checks":null}`, `{"checks":[]}`} {
		if c := writeCfg(t, body); c.Checks != nil || c.ChecksErr != "" {
			t.Errorf("%s: want undeclared, got %+v %q", body, c.Checks, c.ChecksErr)
		}
	}
}

func TestLoad_ChecksInvalid(t *testing.T) {
	for _, body := range []string{
		`{"checks":"ruff"}`,
		`{"checks":[{"name":"Lint","run":"x"}]}`,
		`{"checks":[{"name":"lint","run":" "}]}`,
		`{"checks":[{"name":"a","run":"x"},{"name":"a","run":"y"}]}`,
		`{"checks":[{"name":"a","run":"x","paths":[""]}]}`,
		`{"checks":[{"name":"a","run":"x\ny"}]}`,
		`{"checks":[{"name":"a","run":"go\ttest"}]}`,
	} {
		if c := writeCfg(t, body); c.Checks != nil || c.ChecksErr == "" {
			t.Errorf("%s: want ignored with ChecksErr, got %+v %q", body, c.Checks, c.ChecksErr)
		}
	}
}

func TestCheckApplies(t *testing.T) {
	cases := []struct {
		glob, file string
		want       bool
	}{
		{"**/*.py", "a.py", true},
		{"**/*.py", "x/y/a.py", true},
		{"**/*.py", "a.pyc", false},
		{"src/**", "src/a/b.py", true},
		{"src/*.py", "src/a/b.py", false},
		{"src/", "src/a/b.py", true},
		{"t\u00e0i/**", "t\u00e0i/a.md", true}, // non-ASCII path
		{"pyproject.toml", "pyproject.toml", true},
		{"a?.py", "ab.py", true},
		{"a.py", "xa.py", false},
	}
	for _, c := range cases {
		if got := (Check{Name: "x", Run: "x", Paths: []string{c.glob}}).Applies([]string{c.file}); got != c.want {
			t.Errorf("%q vs %q = %v, want %v", c.glob, c.file, got, c.want)
		}
	}
}
