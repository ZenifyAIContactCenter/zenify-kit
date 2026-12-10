package modules

import (
	"encoding/json"
	"strings"
	"testing"
)

func planFor(t *testing.T, changed ...string) PlanResult {
	t.Helper()
	res, vs := Plan(baseManifest(), fakeProvider{}, changed, testNow)
	if len(vs) != 0 {
		t.Fatalf("Plan reported violations: %v", vs)
	}
	return res
}

func names(res PlanResult) []string {
	out := []string{}
	for _, m := range res.Modules {
		out = append(out, m.Name)
	}
	return out
}

func TestPlan_TouchesOnlyModulesWithChangedFiles(t *testing.T) {
	res := planFor(t, "app/main.py", "README.md")
	if got := strings.Join(names(res), ","); got != "app" {
		t.Fatalf("touched = %q, want app", got)
	}
	m := res.Modules[0]
	if m.Reason != "files" || res.All {
		t.Errorf("reason = %q all = %v", m.Reason, res.All)
	}
	if len(m.Steps) != 1 || m.Steps[0].Name != "lint" || m.Steps[0].Run != "ruff check ." {
		t.Errorf("steps = %+v", m.Steps)
	}
	if m.Lang != "python" || m.Profile != "python-ratchet" || m.Runtime != "3.12" || m.Lockfile != "requirements.txt" {
		t.Errorf("module fields = %+v", m)
	}
}

func TestPlan_StrictStepsComeFromTheProfile(t *testing.T) {
	res := planFor(t, "svc/main.go")
	if got := strings.Join(names(res), ","); got != "svc" {
		t.Fatalf("touched = %q", got)
	}
	st := res.Modules[0].Steps
	if len(st) != 1 || st[0].Run != "strict-lint svc" || len(st[0].Tools) != 1 || st[0].Tools[0].Version != "1.2.3" {
		t.Errorf("steps = %+v", st)
	}
}

func TestPlan_LockfileChangeTouchesItsModule(t *testing.T) {
	res := planFor(t, "requirements.txt")
	if got := strings.Join(names(res), ","); got != "app" || res.Modules[0].Reason != "lockfile" {
		t.Errorf("touched = %v reason = %q", names(res), res.Modules[0].Reason)
	}
}

func TestPlan_NoCodeChangeTouchesNothing(t *testing.T) {
	res := planFor(t, "docs/guide.md", "README.md")
	if res.Modules == nil || len(res.Modules) != 0 || res.All {
		t.Errorf("result = %+v", res)
	}
}

func TestPlan_ManifestChangeTouchesEverything(t *testing.T) {
	res := planFor(t, ManifestPath)
	if !res.All || res.AllReason != "manifest" {
		t.Errorf("all = %v reason = %q", res.All, res.AllReason)
	}
	if got := strings.Join(names(res), ","); got != "app,svc" {
		t.Errorf("touched = %q, want app,svc in manifest order", got)
	}
	for _, m := range res.Modules {
		if m.Reason != "all" {
			t.Errorf("%s reason = %q", m.Name, m.Reason)
		}
	}
}

func TestPlan_ProfileConfigChangeTouchesEverything(t *testing.T) {
	res := planFor(t, "svc/strict.cfg")
	if !res.All || res.AllReason != "profile-config" || len(res.Modules) != 2 {
		t.Errorf("result = %+v", res)
	}
}

func TestPlan_RefusesAnInvalidManifest(t *testing.T) {
	m := baseManifest()
	m.Modules[0].Profile = "python-bogus"
	res, vs := Plan(m, fakeProvider{}, []string{"app/main.py"}, testNow)
	if len(vs) == 0 || len(res.Modules) != 0 {
		t.Fatalf("plan must refuse: res=%+v vs=%v", res, vs)
	}
	_, vs = Plan(baseManifest(), fakeProvider{renderErr: errFake}, nil, testNow)
	if !has(vs, "render-error") {
		t.Errorf("a render failure must fail the plan: %v", vs)
	}
}

// The JSON shape is the contract the CI job matrix is built from: change it
// and the CI job breaks. Lists are [] never null, field names and order are fixed.
func TestPlan_JSONShape(t *testing.T) {
	res := planFor(t, "app/main.py")
	res.Base = "origin/main"
	got, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"version":1,"base":"origin/main","all":false,"allReason":"","modules":[` +
		`{"name":"app","lang":"python","profile":"python-ratchet","runtime":"3.12","lockfile":"requirements.txt",` +
		`"include":["app/**","tests/**"],"reason":"files",` +
		`"steps":[{"name":"lint","run":"ruff check .","tools":[]}]}]}`
	if string(got) != want {
		t.Errorf("plan JSON drifted:\n got %s\nwant %s", got, want)
	}
	empty, _ := json.Marshal(planFor(t, "README.md"))
	if !strings.Contains(string(empty), `"modules":[]`) {
		t.Errorf("no touched modules must marshal [], got %s", empty)
	}
}
