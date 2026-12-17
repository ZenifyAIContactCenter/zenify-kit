package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/infra"
)

// deployFixture is fakeInfra plus a real workspace dir, a saved state, a cwd
// inside the shop-api worktree of slug "x", and recorders for what deploy
// builds and applies.
type deployFixture struct {
	d         infraDeps
	steps     *[]string
	ws, home  string
	manifests *[]string
}

// addWorktree makes <ws>/repos/<repo>/.worktrees/<slug> look like a git worktree.
func addWorktree(t *testing.T, ws, repo, slug string) string {
	t.Helper()
	dir := filepath.Join(ws, "repos", repo, ".worktrees", slug)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func fakeDeploy(t *testing.T) deployFixture {
	t.Helper()
	d, steps, _ := fakeInfra(t, true)
	home, err := d.home()
	if err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	if ws, err = filepath.EvalSymlinks(ws); err != nil {
		t.Fatal(err)
	}
	for _, repo := range []string{"ui-base", "shop-api", "shop-gateway", "shop-web", "demo-seed"} {
		if err := os.MkdirAll(filepath.Join(ws, "repos", repo), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	wt := addWorktree(t, ws, "shop-api", "x")
	if err := infra.SaveState(home, &infra.State{Domain: "zenify.test", Profile: infra.ProfileCore}); err != nil {
		t.Fatal(err)
	}
	rec := func(s string) { *steps = append(*steps, s) }
	manifests := &[]string{}
	d.workspace = func() (string, bool, error) { return ws, true, nil }
	d.cwd = func() (string, error) { return wt, nil }
	d.envMeta = func(_ context.Context, _ infra.Runner, slug string) (infra.EnvMeta, error) {
		rec("env-meta " + slug)
		return infra.EnvMeta{}, nil
	}
	d.buildWorktree = func(_ context.Context, _ infra.BuildRunner, _ string, tg infra.BuildTarget, dir string) (infra.BuildResult, error) {
		rec("build-worktree " + tg.Repo + " " + dir)
		return infra.BuildResult{Image: tg.Image, Tag: "wt-" + tg.Repo, Built: true}, nil
	}
	d.worktreeTree = func(context.Context, infra.BuildRunner, string) (string, error) { return "tree-fixed", nil }
	d.deployedTags = func(_ context.Context, _ infra.Runner, _ infra.Workspace, slug string) (map[string]string, error) {
		if slug == infra.BaseSlug {
			return map[string]string{"shop-api": "sha-base-api", "shop-gateway": "sha-base-gw", "shop-web": "sha-base-web"}, nil
		}
		return nil, nil
	}
	d.apply = func(_ context.Context, _ infra.Runner, m []byte) (bool, error) {
		*manifests = append(*manifests, string(m))
		rec("apply")
		return true, nil
	}
	return deployFixture{d: d, steps: steps, ws: ws, home: home, manifests: manifests}
}

// rendered is the part of a rendered root Application deploy tests read.
type rendered struct {
	Metadata struct {
		Name        string            `yaml:"name"`
		Annotations map[string]string `yaml:"annotations"`
	} `yaml:"metadata"`
	Spec struct {
		Source struct {
			Helm struct {
				Values map[string]any `yaml:"valuesObject"`
			} `yaml:"helm"`
		} `yaml:"source"`
	} `yaml:"spec"`
}

func parseRendered(t *testing.T, m string) rendered {
	t.Helper()
	var app rendered
	if err := yaml.Unmarshal([]byte(m), &app); err != nil {
		t.Fatal(err)
	}
	return app
}

// imageTags maps each enabled app key with an image.tag to that tag.
func (a rendered) imageTags() map[string]string {
	out := map[string]string{}
	for k, v := range a.Spec.Source.Helm.Values {
		entry, ok := v.(map[string]any)
		if !ok {
			continue
		}
		vals, _ := entry["values"].(map[string]any)
		img, _ := vals["image"].(map[string]any)
		if tag, ok := img["tag"].(string); ok {
			out[k] = tag
		}
	}
	return out
}

// lastPhase2 is the last applied manifest (phase 2 comes after phase 1).
func (f deployFixture) lastPhase2(t *testing.T) rendered {
	t.Helper()
	if len(*f.manifests) == 0 {
		t.Fatalf("nothing applied: %v", *f.steps)
	}
	return parseRendered(t, (*f.manifests)[len(*f.manifests)-1])
}

// Run from inside a worktree, deploy targets that worktree's env without a
// --slug, so a developer cannot deploy into someone else's env by accident.
func TestInfraDeploy_SlugFromWorktree(t *testing.T) {
	f := fakeDeploy(t)
	f.d.cwd = func() (string, error) {
		sub := filepath.Join(f.ws, "repos", "shop-api", ".worktrees", "x", "src")
		return sub, os.MkdirAll(sub, 0o755)
	}
	if _, _, err := runInfra(f.d, "deploy", "--local"); err != nil {
		t.Fatalf("err = %v steps = %v", err, *f.steps)
	}
	if got := f.lastPhase2(t).Metadata.Name; got != "env-x" {
		t.Errorf("applied %q, want env-x", got)
	}
	if indexOf(*f.steps, "env-ca x pem") < 0 {
		t.Errorf("CA not published into env-x: %v", *f.steps)
	}
	// FR-12.2: the env's OpenBao role exists before its pods log in with it; the
	// neutral fixture has no openbaoEnv app, so no placeholder KV is asked for
	if b, a := indexOf(*f.steps, "env-openbao x "), indexOf(*f.steps, "apply"); b < 0 || a < b {
		t.Errorf("openbao env not prepared before apply: %v", *f.steps)
	}
}

// Outside any worktree there is no env to guess: a bad argument, nothing touched.
func TestInfraDeploy_OutsideWorktreeNeedsSlug(t *testing.T) {
	f := fakeDeploy(t)
	f.d.cwd = func() (string, error) { return f.ws, nil }
	_, _, err := runInfra(f.d, "deploy", "--local")
	if exitcode.Code(err) != exitcode.BadArgs || !strings.Contains(err.Error(), "not in a worktree: pass --slug") {
		t.Fatalf("err = %v (code %d)", err, exitcode.Code(err))
	}
	if indexOf(*f.steps, "lock") >= 0 || len(*f.manifests) > 0 {
		t.Errorf("steps ran: %v", *f.steps)
	}
}

// SC-33: the base env belongs to up; deploy refuses it before applying anything.
func TestInfraDeploy_BaseRefused(t *testing.T) {
	f := fakeDeploy(t)
	_, _, err := runInfra(f.d, "deploy", "--local", "--slug", "base")
	if exitcode.Code(err) != exitcode.BadArgs || !strings.Contains(err.Error(), "zenify infra up --local") {
		t.Fatalf("err = %v (code %d)", err, exitcode.Code(err))
	}
	if len(*f.manifests) > 0 {
		t.Errorf("applied: %v", *f.steps)
	}
}

// FR-5.1: an invalid --slug is a usage error and builds or applies nothing.
func TestInfraDeploy_InvalidSlugIsBadArgs(t *testing.T) {
	f := fakeDeploy(t)
	_, _, err := runInfra(f.d, "deploy", "--local", "--slug", "Bad_Slug")
	if exitcode.Code(err) != exitcode.BadArgs {
		t.Fatalf("err = %v (code %d)", err, exitcode.Code(err))
	}
	for _, s := range *f.steps {
		if strings.HasPrefix(s, "build") || s == "apply" {
			t.Errorf("acted on bad slug: %q", s)
		}
	}
}

// SC-6: a devbox at maxEnvs refuses a new env before any build, naming the
// envs the user can remove.
func TestInfraDeploy_MaxEnvsRefusesNewEnv(t *testing.T) {
	f := fakeDeploy(t)
	f.d.envApps = func(context.Context, infra.Runner) ([]string, error) {
		return []string{"env-base", "env-feat-a", "env-feat-b", "env-feat-c"}, nil
	}
	_, errOut, err := runInfra(f.d, "deploy", "--local")
	if exitcode.Code(err) != exitcode.Fail {
		t.Fatalf("err = %v (code %d), want Fail", err, exitcode.Code(err))
	}
	for _, s := range []string{"feat-a", "feat-b", "feat-c"} {
		if !strings.Contains(err.Error()+errOut, s) {
			t.Errorf("output does not name env %s: %v\n%s", s, err, errOut)
		}
	}
	for _, s := range *f.steps {
		if strings.HasPrefix(s, "build") || s == "apply" {
			t.Errorf("built or applied at maxEnvs: %v", *f.steps)
			break
		}
	}
}

// An env that already exists is redeployed even when the devbox is at
// maxEnvs: the limit is on new envs only.
func TestInfraDeploy_ExistingEnvAllowedAtMax(t *testing.T) {
	f := fakeDeploy(t)
	f.d.envApps = func(context.Context, infra.Runner) ([]string, error) {
		return []string{"env-base", "env-x", "env-feat-b", "env-feat-c"}, nil
	}
	f.d.envMeta = func(context.Context, infra.Runner, string) (infra.EnvMeta, error) {
		return infra.EnvMeta{Exists: true, Profile: infra.ProfileCore}, nil
	}
	if _, _, err := runInfra(f.d, "deploy", "--local"); err != nil {
		t.Fatalf("err = %v steps = %v", err, *f.steps)
	}
	if len(*f.manifests) == 0 {
		t.Error("existing env not redeployed")
	}
}

// SC-32: a redeploy without --profile keeps the profile the env was created
// with, so a full env does not silently lose its extra apps.
func TestInfraDeploy_KeepsSavedProfile(t *testing.T) {
	f := fakeDeploy(t)
	f.d.envMeta = func(context.Context, infra.Runner, string) (infra.EnvMeta, error) {
		return infra.EnvMeta{Exists: true, Profile: infra.ProfileFull, ConfigRev: "rev-1"}, nil
	}
	if _, _, err := runInfra(f.d, "deploy", "--local"); err != nil {
		t.Fatalf("err = %v steps = %v", err, *f.steps)
	}
	if got := f.lastPhase2(t).Metadata.Annotations[infra.ProfileAnnotation]; got != infra.ProfileFull {
		t.Errorf("profile annotation = %q, want full", got)
	}
}

// Review Focus 1: deploying a worktree env never touches the base env or the
// devbox state that up owns.
func TestInfraDeploy_LeavesBaseUntouched(t *testing.T) {
	f := fakeDeploy(t)
	if _, _, err := runInfra(f.d, "deploy", "--local"); err != nil {
		t.Fatalf("err = %v steps = %v", err, *f.steps)
	}
	if indexOf(*f.steps, "save-state") >= 0 {
		t.Errorf("deploy wrote state.json: %v", *f.steps)
	}
	for _, m := range *f.manifests {
		if name := parseRendered(t, m).Metadata.Name; name != "env-x" {
			t.Errorf("applied %s", name)
		}
	}
	for _, s := range *f.steps {
		if strings.HasPrefix(s, "env-ca base") || strings.HasPrefix(s, "refresh env-base") || strings.HasSuffix(s, "-base-local") {
			t.Errorf("touched base: %s", s)
		}
	}
}

// One image failing stops the deploy before anything is applied, naming the
// image: a half-updated env would run a mix of old and new code.
func TestInfraDeploy_BuildFailureAppliesNothing(t *testing.T) {
	f := fakeDeploy(t)
	f.d.buildWorktree = func(context.Context, infra.BuildRunner, string, infra.BuildTarget, string) (infra.BuildResult, error) {
		return infra.BuildResult{}, errors.New("buildctl: exit 1\nnpm error code E401")
	}
	_, _, err := runInfra(f.d, "deploy", "--local")
	if exitcode.Code(err) != exitcode.Fail || !strings.Contains(err.Error(), "shop-api/api") {
		t.Fatalf("err = %v (code %d), want Fail naming shop-api/api", err, exitcode.Code(err))
	}
	if len(*f.manifests) > 0 || indexOf(*f.steps, "env-ca x pem") >= 0 {
		t.Errorf("applied after a failed build: %v", *f.steps)
	}
}

// SC-4: --json prints exactly one object on stdout, saying which repos run
// worktree code and which run base images.
func TestInfraDeploy_JSONSingleObject(t *testing.T) {
	f := fakeDeploy(t)
	addWorktree(t, f.ws, "shop-web", "x")
	f.d.worktreeTree = func(_ context.Context, _ infra.BuildRunner, dir string) (string, error) {
		return "tree-" + filepath.Base(filepath.Dir(filepath.Dir(dir))), nil
	}
	out, errOut, err := runInfra(f.d, "deploy", "--local", "--json")
	if err != nil {
		t.Fatalf("err = %v\n%s", err, errOut)
	}
	var rep deployReport
	dec := json.NewDecoder(strings.NewReader(out))
	if err := dec.Decode(&rep); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, out)
	}
	if dec.More() {
		t.Fatalf("more than one JSON value on stdout:\n%s", out)
	}
	if rep.Slug != "x" || rep.Namespace != "env-x" || rep.Status != "ready" || rep.Profile != infra.ProfileCore {
		t.Errorf("report = %+v", rep)
	}
	for repo, want := range map[string]deployImage{
		"shop-api":     {Tag: "wt-shop-api", Source: "worktree"},
		"shop-web":     {Tag: "wt-shop-web", Source: "worktree"},
		"shop-gateway": {Tag: "sha-base-gw", Source: "base"},
	} {
		if got := rep.Images[repo]; got != want {
			t.Errorf("images[%s] = %+v, want %+v", repo, got, want)
		}
	}
	if want := map[string]string{"shop-api": "tree-shop-api", "shop-web": "tree-shop-web"}; !reflect.DeepEqual(rep.Tree, want) {
		t.Errorf("tree = %v, want %v (worktree repos only, no key for source base)", rep.Tree, want)
	}
	if rep.URLs["web"] != "https://web-x.zenify.test" || rep.Login.Email != "admin@demo.example" || rep.Login.Domain != "demotenant" {
		t.Errorf("urls = %v login = %+v", rep.URLs, rep.Login)
	}
	if !strings.Contains(errOut, "env-phase-2") {
		t.Errorf("step table not on stderr:\n%s", errOut)
	}
}

// --json still prints one object when deploy fails, with status failed and a
// non-zero exit, so a script can read why.
func TestInfraDeploy_JSONReportsFailure(t *testing.T) {
	f := fakeDeploy(t)
	f.d.cwd = func() (string, error) { return f.ws, nil }
	out, _, err := runInfra(f.d, "deploy", "--local", "--json")
	if exitcode.Code(err) == 0 {
		t.Fatal("want non-zero exit")
	}
	var rep deployReport
	if jerr := json.Unmarshal([]byte(out), &rep); jerr != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", jerr, out)
	}
	if rep.Status != "failed" || !strings.Contains(rep.Error, "pass --slug") {
		t.Errorf("report = %+v", rep)
	}
}

// SC-5: redeploying after a change in one repo changes only that repo's
// image; the other apps keep the tags the env already runs (app keys differ
// from repo names here, so the key → repo mapping is exercised).
func TestInfraDeploy_RedeployChangesOnlyRebuiltRepo(t *testing.T) {
	f := fakeDeploy(t)
	f.d.spec = func(string) (infra.Workspace, error) {
		w := testWorkspace(t)
		for i := range w.EnvApps {
			if w.EnvApps[i].Repo != "" {
				w.EnvApps[i].Key = "app-" + w.EnvApps[i].Key
			}
		}
		return w, nil
	}
	f.d.envMeta = func(context.Context, infra.Runner, string) (infra.EnvMeta, error) {
		return infra.EnvMeta{Exists: true, Profile: infra.ProfileCore, ConfigRev: "rev-1"}, nil
	}
	f.d.deployedTags = func(_ context.Context, _ infra.Runner, _ infra.Workspace, slug string) (map[string]string, error) {
		if slug == infra.BaseSlug {
			return map[string]string{"app-shop-api": "sha-base-api", "app-shop-gateway": "sha-base-gw", "app-shop-web": "sha-base-web"}, nil
		}
		return map[string]string{"app-shop-api": "wt-old-api", "app-shop-gateway": "sha-env-gw", "app-shop-web": "sha-env-web"}, nil
	}
	if _, _, err := runInfra(f.d, "deploy", "--local"); err != nil {
		t.Fatalf("err = %v steps = %v", err, *f.steps)
	}
	got := f.lastPhase2(t).imageTags()
	want := map[string]string{"app-shop-api": "wt-shop-api", "app-shop-gateway": "sha-env-gw", "app-shop-web": "sha-env-web"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("phase-2 %s tag = %q, want %q (all: %v)", k, got[k], v, got)
		}
	}
	for _, s := range *f.steps {
		if s == "build shop-gateway" || s == "build shop-web" {
			t.Errorf("rebuilt an unchanged repo: %s", s)
		}
	}
}

// FR-5.4: an app that never gets healthy fails the deploy and names the app.
func TestInfraDeploy_WaitFailureNamesApp(t *testing.T) {
	f := fakeDeploy(t)
	f.d.waitApp = func(_ context.Context, _ infra.Runner, name string, timeout time.Duration) error {
		if name == "shop-web-x-local" {
			return fmt.Errorf("wait app %s: not ready within %s (context deadline exceeded):\n  Deployment shop-web: Progressing", name, timeout)
		}
		return nil
	}
	_, errOut, err := runInfra(f.d, "deploy", "--local")
	if exitcode.Code(err) == 0 || !strings.Contains(err.Error()+errOut, "shop-web-x-local") {
		t.Fatalf("err = %v\n%s", err, errOut)
	}
}

// Without the local infra up has set up, there is nothing to deploy onto: a
// clear failure pointing at up, nothing locked or built.
func TestInfraDeploy_NoStateFails(t *testing.T) {
	f := fakeDeploy(t)
	if err := infra.RemoveState(f.home); err != nil {
		t.Fatal(err)
	}
	_, _, err := runInfra(f.d, "deploy", "--local")
	if exitcode.Code(err) != exitcode.Fail || !strings.Contains(err.Error(), "run zenify infra up --local first") {
		t.Fatalf("err = %v (code %d)", err, exitcode.Code(err))
	}
	if indexOf(*f.steps, "lock") >= 0 || len(*f.manifests) > 0 {
		t.Errorf("steps ran: %v", *f.steps)
	}
}

// FR-5.9: deploy shares the host lock with up/down; a held lock stops it
// before any build or apply.
func TestInfraDeploy_LockHeldStops(t *testing.T) {
	f := fakeDeploy(t)
	f.d.lock = func(string) (func() error, error) {
		return nil, errors.New("another zenify infra up/down is running (lock /h/.zenify/infra/infra.lock)")
	}
	_, _, err := runInfra(f.d, "deploy", "--local")
	if exitcode.Code(err) == 0 || !strings.Contains(err.Error(), "infra.lock") {
		t.Fatalf("err = %v", err)
	}
	for _, s := range *f.steps {
		if strings.HasPrefix(s, "build") || strings.HasPrefix(s, "env-meta") || s == "apply" {
			t.Errorf("ran %s under a held lock", s)
		}
	}
}

// envShow fakes `show` with the given envs ("slug:profile"); the worktree
// fixture only has a worktree for slug x.
func (f *deployFixture) envShow(envs ...string) {
	f.d.show = func(context.Context, infra.Runner, infra.Workspace, string, string, string) (infra.ShowReport, error) {
		rep := infra.ShowReport{Envs: []infra.ShowEnv{}}
		for _, e := range envs {
			slug, profile, _ := strings.Cut(e, ":")
			rep.Envs = append(rep.Envs, infra.ShowEnv{Slug: slug, Profile: profile, Sync: "Synced", Health: "Healthy",
				Apps: []infra.ShowApp{{Svc: "be", URL: "https://be-" + slug + ".zenify.test"}, {Svc: "web", URL: "https://web-" + slug + ".zenify.test"}}})
		}
		return rep, nil
	}
}

// ls shows each env's profile (base falls back to the saved one) and its web URL,
// and marks the env whose worktrees are all gone.
func TestInfraLs_JSONHasProfile(t *testing.T) {
	f := fakeDeploy(t)
	f.envShow("base:", "x:full", "y:core")
	out, _, err := runInfra(f.d, "ls", "--local", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		Slug, Profile, Sync, Health, URL string
		Orphan                           bool
	}
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	want := []struct {
		slug, profile, url string
		orphan             bool
	}{
		{"base", "core", "https://web-base.zenify.test", false},
		{"x", "full", "https://web-x.zenify.test", false},
		{"y", "core", "https://web-y.zenify.test", true},
	}
	if len(rows) != len(want) {
		t.Fatalf("rows = %+v", rows)
	}
	for i, w := range want {
		g := rows[i]
		if g.Slug != w.slug || g.Profile != w.profile || g.URL != w.url || g.Orphan != w.orphan || g.Sync != "Synced" || g.Health != "Healthy" {
			t.Errorf("row %d = %+v, want %+v", i, g, w)
		}
	}
}

func TestInfraLs_MarksOrphan(t *testing.T) {
	f := fakeDeploy(t)
	f.envShow("base:core", "x:core", "y:core")
	out, _, err := runInfra(f.d, "ls", "--local")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if got := strings.HasSuffix(line, "orphan"); got != strings.HasPrefix(line, "y ") {
			t.Errorf("line %q orphan=%v", line, got)
		}
	}
}

// logsFixture records the argv logs streams and gives env x the core profile.
func logsFixture(t *testing.T, profile string) (deployFixture, *[]string) {
	f := fakeDeploy(t)
	var got []string
	f.d.stream = func(_ context.Context, name string, args ...string) error {
		got = append([]string{name}, args...)
		return nil
	}
	f.d.envMeta = func(_ context.Context, _ infra.Runner, slug string) (infra.EnvMeta, error) {
		return infra.EnvMeta{Exists: true, Profile: profile}, nil
	}
	return f, &got
}

func TestInfraLogs_StreamsChildOfWorktreeEnv(t *testing.T) {
	f, got := logsFixture(t, infra.ProfileCore)
	if _, _, err := runInfra(f.d, "logs", "be", "--local", "-f"); err != nil {
		t.Fatal(err)
	}
	line := strings.Join(*got, " ")
	if !strings.HasPrefix(line, "kubectl ") || !strings.Contains(line, "-n env-x -l app.kubernetes.io/instance=shop-api-x-local") || !strings.HasSuffix(line, " -f") {
		t.Errorf("argv = %s", line)
	}
}

// Outside a worktree there is no env of the dev's own: logs read env base.
func TestInfraLogs_OutsideWorktreeUsesBase(t *testing.T) {
	f, got := logsFixture(t, "")
	f.d.cwd = func() (string, error) { return f.ws, nil }
	if _, _, err := runInfra(f.d, "logs", "be", "--local"); err != nil {
		t.Fatal(err)
	}
	if line := strings.Join(*got, " "); !strings.Contains(line, "-n env-base -l app.kubernetes.io/instance=shop-api-base-local") {
		t.Errorf("argv = %s", line)
	}
}

func TestInfraLogs_UnknownSvcListsValid(t *testing.T) {
	f, got := logsFixture(t, infra.ProfileCore)
	_, _, err := runInfra(f.d, "logs", "nope", "--local")
	if exitcode.Code(err) != exitcode.BadArgs || !strings.Contains(err.Error(), "unknown svc nope (valid: ") {
		t.Fatalf("err = %v", err)
	}
	for _, s := range []string{"be", "hub", "web"} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("valid list lacks %s: %v", s, err)
		}
	}
	if len(*got) != 0 {
		t.Errorf("streamed: %v", *got)
	}
}

// A core env does not run full-only svcs, so asking for one must not be accepted.
func TestInfraLogs_CoreEnvRejectsFullOnlySvc(t *testing.T) {
	f, got := logsFixture(t, infra.ProfileCore)
	withFullOnly(t, &f.d)
	_, _, err := runInfra(f.d, "logs", "hub", "--local")
	if exitcode.Code(err) != exitcode.BadArgs || strings.Contains(strings.SplitN(err.Error(), "(valid:", 2)[1], "hub") {
		t.Fatalf("err = %v", err)
	}
	if len(*got) != 0 {
		t.Errorf("streamed: %v", *got)
	}
	f.d.envMeta = func(context.Context, infra.Runner, string) (infra.EnvMeta, error) {
		return infra.EnvMeta{Exists: true, Profile: infra.ProfileFull}, nil
	}
	if _, _, err := runInfra(f.d, "logs", "hub", "--local"); err != nil {
		t.Fatalf("full env: %v", err)
	}
}

// rmFixture lists the given env apps and gives worktree x only.
func rmFixture(t *testing.T, apps ...string) deployFixture {
	f := fakeDeploy(t)
	f.d.envApps = func(context.Context, infra.Runner) ([]string, error) { return apps, nil }
	return f
}

// SC-34: without --apply nothing is deleted, the command only says what it would do.
func TestInfraRm_PreviewDeletesNothing(t *testing.T) {
	f := rmFixture(t, "env-base", "env-x")
	out, _, err := runInfra(f.d, "rm", "x", "--local")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "would delete application env-x and namespace env-x (and its volumes) and its openbao policy, role and kv env/x/; rerun with --apply") {
		t.Errorf("out = %q", out)
	}
	for _, s := range *f.steps {
		if strings.HasPrefix(s, "delete") || strings.HasPrefix(s, "remove-env-bao") || s == "lock" {
			t.Errorf("preview ran %q", s)
		}
	}
}

// The application goes first so ArgoCD cascades its workloads, then the namespace and its volumes.
func TestInfraRm_ApplyDeletesAppThenNamespace(t *testing.T) {
	f := rmFixture(t, "env-base", "env-x")
	if _, _, err := runInfra(f.d, "rm", "x", "--local", "--apply"); err != nil {
		t.Fatal(err)
	}
	a, n := indexOf(*f.steps, "delete-app env-x"), indexOf(*f.steps, "delete-ns env-x")
	if l := indexOf(*f.steps, "lock"); a < 0 || n < a || l < 0 || l > a {
		t.Errorf("steps = %v", *f.steps)
	}
	// FR-12.7: the env's OpenBao policy, role and KV go with it
	if indexOf(*f.steps, "remove-env-bao x") < 0 {
		t.Errorf("openbao not cleaned: %v", *f.steps)
	}
}

// rm --orphans finds envs by their Application: a failed OpenBao cleanup must
// leave it, or the env's values stay behind with nothing left to list them.
func TestInfraRm_OpenBaoFailureKeepsTheApplication(t *testing.T) {
	f := rmFixture(t, "env-base", "env-x")
	f.d.removeEnvBao = func(context.Context, infra.Runner, string) error { return errors.New("openbao away") }
	if _, _, err := runInfra(f.d, "rm", "x", "--local", "--apply"); exitcode.Code(err) == 0 {
		t.Fatal("rm reported success")
	}
	if indexOf(*f.steps, "delete-app env-x") >= 0 || indexOf(*f.steps, "delete-ns env-x") >= 0 {
		t.Errorf("env deleted although its openbao data is still there: %v", *f.steps)
	}
}

// FR-5.1: a slug that is not a valid k8s name segment is a usage error, before any delete.
func TestInfraRm_InvalidSlugIsBadArgs(t *testing.T) {
	f := rmFixture(t, "env-base")
	_, _, err := runInfra(f.d, "rm", "Bad_Slug", "--local", "--apply")
	if exitcode.Code(err) != exitcode.BadArgs {
		t.Fatalf("err = %v (code %d)", err, exitcode.Code(err))
	}
	for _, s := range *f.steps {
		if strings.HasPrefix(s, "delete") {
			t.Errorf("deleted on bad slug: %q", s)
		}
	}
}

// SC-33: base belongs to `down`; rm refuses it and deletes nothing.
func TestInfraRm_BaseRefused(t *testing.T) {
	f := rmFixture(t, "env-base")
	_, _, err := runInfra(f.d, "rm", "base", "--local", "--apply")
	if exitcode.Code(err) != exitcode.BadArgs || !strings.Contains(err.Error(), "zenify infra down --local") {
		t.Fatalf("err = %v", err)
	}
	if indexOf(*f.steps, "delete-app env-base") >= 0 || indexOf(*f.steps, "delete-ns env-base") >= 0 {
		t.Errorf("steps = %v", *f.steps)
	}
}

// Removing an env twice is fine: the second run reports it is gone and exits 0.
func TestInfraRm_MissingEnvIsOK(t *testing.T) {
	f := rmFixture(t, "env-base")
	out, _, err := runInfra(f.d, "rm", "x", "--local", "--apply")
	if err != nil || !strings.Contains(out, "no env x") {
		t.Fatalf("err = %v out = %q", err, out)
	}
	if indexOf(*f.steps, "delete-app env-x") >= 0 {
		t.Errorf("deleted a missing app: %v", *f.steps)
	}
	// a half-done rm left OpenBao entries: the rerun still clears them
	if indexOf(*f.steps, "remove-env-bao x") < 0 {
		t.Errorf("openbao not cleaned on rerun: %v", *f.steps)
	}
}

// An OpenBao cleanup failure fails rm (never reported as removed).
func TestInfraRm_OpenBaoFailureFails(t *testing.T) {
	f := rmFixture(t, "env-base", "env-x")
	f.d.removeEnvBao = func(context.Context, infra.Runner, string) error { return errors.New("permission denied") }
	out, _, err := runInfra(f.d, "rm", "x", "--local", "--apply")
	if err == nil || !strings.Contains(err.Error(), "permission denied") || strings.Contains(out, "removed env x") {
		t.Fatalf("err = %v out = %q", err, out)
	}
}

// FR-5.9: another infra command holds the lock, so rm deletes nothing.
func TestInfraRm_LockHeldStops(t *testing.T) {
	f := rmFixture(t, "env-base", "env-x")
	f.d.lock = func(string) (func() error, error) { return nil, errors.New("held by another zenify infra") }
	_, _, err := runInfra(f.d, "rm", "x", "--local", "--apply")
	if exitcode.Code(err) != exitcode.Fail || !strings.Contains(err.Error(), "lock") {
		t.Fatalf("err = %v", err)
	}
	for _, s := range *f.steps {
		if strings.HasPrefix(s, "delete") {
			t.Errorf("deleted under a held lock: %v", *f.steps)
		}
	}
}

// Orphans (no worktree left) are previewed first; --apply removes only them,
// never the env whose worktree still exists nor base.
func TestInfraRm_OrphansPreviewThenApply(t *testing.T) {
	f := rmFixture(t, "env-base", "env-x", "env-y")
	out, _, err := runInfra(f.d, "rm", "--orphans", "--local")
	if err != nil || !strings.Contains(out, "env-y") || strings.Contains(out, "env-x") {
		t.Fatalf("err = %v out = %q", err, out)
	}
	for _, s := range *f.steps {
		if strings.HasPrefix(s, "delete") {
			t.Fatalf("preview ran %q", s)
		}
	}
	if _, _, err := runInfra(f.d, "rm", "--orphans", "--local", "--apply"); err != nil {
		t.Fatal(err)
	}
	var del []string
	for _, s := range *f.steps {
		if strings.HasPrefix(s, "delete") {
			del = append(del, s)
		}
	}
	if strings.Join(del, ",") != "delete-app env-y,delete-ns env-y" {
		t.Errorf("deleted %v", del)
	}
	if indexOf(*f.steps, "remove-env-bao y") < 0 || indexOf(*f.steps, "remove-env-bao x") >= 0 {
		t.Errorf("openbao cleanup = %v, want env y only", *f.steps)
	}
}

func TestInfraRm_NoOrphansIsOK(t *testing.T) {
	f := rmFixture(t, "env-base", "env-x")
	out, _, err := runInfra(f.d, "rm", "--orphans", "--local", "--apply")
	if err != nil || !strings.Contains(out, "no orphan env") {
		t.Fatalf("err = %v out = %q", err, out)
	}
}

func TestInfraRm_OrphansWithSlugIsBadArgs(t *testing.T) {
	f := rmFixture(t, "env-base", "env-y")
	_, _, err := runInfra(f.d, "rm", "y", "--orphans", "--local", "--apply")
	if exitcode.Code(err) != exitcode.BadArgs {
		t.Fatalf("err = %v", err)
	}
	for _, s := range *f.steps {
		if strings.HasPrefix(s, "delete") {
			t.Errorf("deleted: %v", *f.steps)
		}
	}
}

// A build repo only profile full uses need not be checked out for a core
// deploy: the scan never sees it, so it cannot stop the deploy.
func TestInfraDeploy_ScanSkipsReposOutsideProfile(t *testing.T) {
	f := fakeDeploy(t)
	withFullOnly(t, &f.d)
	var scanned [][]string
	scan := f.d.scanTargets
	f.d.scanTargets = func(ctx context.Context, r infra.Runner, w infra.Workspace, ws, domain, slug string, refs map[string]string) ([]infra.BuildTarget, error) {
		scanned = append(scanned, w.Repos())
		if !slices.Contains(w.Scan.Exclude, "shop-gateway") {
			t.Errorf("shop-gateway not excluded from the scan: %v", w.Scan.Exclude)
		}
		return scan(ctx, r, w, ws, domain, slug, refs)
	}
	if _, _, err := runInfra(f.d, "deploy", "--local"); err != nil {
		t.Fatalf("err = %v steps = %v", err, *f.steps)
	}
	if len(scanned) == 0 {
		t.Fatal("scan never ran")
	}
	for _, repos := range scanned {
		if slices.Contains(repos, "shop-gateway") {
			t.Errorf("scan got shop-gateway (profile full only): %v", repos)
		}
		if !slices.Contains(repos, "shop-api") || !slices.Contains(repos, "demo-seed") || !slices.Contains(repos, "ui-base") {
			t.Errorf("scan lost a needed build: %v", repos)
		}
	}
}

// A deploy builds only what the env runs: a scanned repo no app of the
// profile uses is never built (a heavy one OOMs the devbox and the env is
// never applied), while the seed and a fixed-tag base image still build.
func TestInfraDeploy_BuildsOnlyProfileRepos(t *testing.T) {
	f := fakeDeploy(t) // fakeInfra's scanTargets adds scan-tool, which no app uses
	f.d.deployedTags = func(context.Context, infra.Runner, infra.Workspace, string) (map[string]string, error) {
		return nil, nil
	}
	if _, _, err := runInfra(f.d, "deploy", "--local"); err != nil {
		t.Fatalf("err = %v steps = %v", err, *f.steps)
	}
	if indexOf(*f.steps, "build scan-tool") >= 0 {
		t.Errorf("built scan-tool, which no app of profile core uses: %v", *f.steps)
	}
	for _, want := range []string{"build demo-seed", "build ui-base", "build shop-gateway"} {
		if indexOf(*f.steps, want) < 0 {
			t.Errorf("missing %q: %v", want, *f.steps)
		}
	}
}

// A worktree whose tree cannot be computed fails the deploy as a whole: the
// report must not claim a fingerprint it does not have.
func TestInfraDeploy_TreeErrorFailsDeploy(t *testing.T) {
	f := fakeDeploy(t)
	f.d.worktreeTree = func(context.Context, infra.BuildRunner, string) (string, error) {
		return "", errors.New("git boom")
	}
	out, _, err := runInfra(f.d, "deploy", "--local", "--json")
	if exitcode.Code(err) != exitcode.Fail {
		t.Fatalf("err = %v, want Fail", err)
	}
	var rep deployReport
	if jerr := json.Unmarshal([]byte(out), &rep); jerr != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", jerr, out)
	}
	if rep.Status != "failed" || !strings.Contains(rep.Error, "git boom") {
		t.Errorf("report = %+v", rep)
	}
}

// accountsDeploy is fakeDeploy with a seed password and, besides the
// fixture's administrator and agent, seed accounts for extra roles.
func accountsDeploy(t *testing.T, extra ...infra.SeedAccount) deployFixture {
	t.Helper()
	f := fakeDeploy(t)
	f.d.spec = func(string) (infra.Workspace, error) {
		w := testWorkspace(t)
		w.Seed.Password = "Seed-pass1!"
		w.Seed.Accounts = append(w.Seed.Accounts, extra...)
		return w, nil
	}
	return f
}

// FR-10.4: deploy leaves an accounts file that e2e's ZNF_E2E_ACCOUNTS_FILE
// reader takes as is, and the password shows nowhere in the JSON report.
func TestInfraDeploy_WritesAccountsFile(t *testing.T) {
	f := accountsDeploy(t,
		infra.SeedAccount{Role: "supervisor", Email: "sup@demo.example"},
		infra.SeedAccount{Role: "team_leader", Email: "tl@demo.example"},
		infra.SeedAccount{Role: "sale", Email: "sale@demo.example"},
		infra.SeedAccount{Role: "sale_team_leader", Email: "stl@demo.example"})
	out, errOut, err := runInfra(f.d, "deploy", "--local", "--json")
	if err != nil {
		t.Fatalf("err = %v\n%s", err, errOut)
	}
	var rep deployReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, out)
	}
	if want := filepath.Join(f.home, ".zenify", "infra", "envs", "x", "accounts.json"); rep.AccountsFile != want {
		t.Fatalf("accountsFile = %q, want %q", rep.AccountsFile, want)
	}
	lookup, err := fileLookup(rep.AccountsFile, "sale")
	if err != nil {
		t.Fatal(err)
	}
	if lookup("E2E_EMAIL") != "sale@demo.example" || lookup("E2E_DOMAIN") != "demotenant" || lookup("E2E_PASSWORD") != "Seed-pass1!" {
		t.Errorf("sale account: email %s domain %s", lookup("E2E_EMAIL"), lookup("E2E_DOMAIN"))
	}
	if !strings.Contains(errOut, "accounts: "+rep.AccountsFile) {
		t.Errorf("no accounts line on stderr:\n%s", errOut)
	}
	if strings.Contains(errOut, "seed.accounts has no") {
		t.Errorf("warning with every role present:\n%s", errOut)
	}
	if strings.Contains(out, "Seed-pass1!") {
		t.Error("password in the JSON report")
	}
}

// Roles the seed lacks are named in one warning, in api.E2ERoles order, and
// the file still holds the roles the seed has.
func TestInfraDeploy_MissingRolesWarned(t *testing.T) {
	f := accountsDeploy(t)
	out, errOut, err := runInfra(f.d, "deploy", "--local", "--json")
	if err != nil {
		t.Fatalf("err = %v\n%s", err, errOut)
	}
	var rep deployReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(rep.AccountsFile)
	if err != nil {
		t.Fatal(err)
	}
	var accounts map[string]json.RawMessage
	if err := json.Unmarshal(b, &accounts); err != nil {
		t.Fatal(err)
	}
	if len(accounts) != 2 || accounts["administrator"] == nil || accounts["agent"] == nil {
		t.Errorf("roles = %d, want administrator and agent", len(accounts))
	}
	if !strings.Contains(errOut, "accounts: seed.accounts has no supervisor, team_leader, sale, sale_team_leader\n") {
		t.Errorf("no warning on stderr:\n%s", errOut)
	}
}

// A file that cannot be written fails deploy (status failed), naming the step.
func TestInfraDeploy_AccountsWriteErrorFails(t *testing.T) {
	f := accountsDeploy(t)
	infraDir := filepath.Join(f.home, ".zenify", "infra")
	if err := os.MkdirAll(infraDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// a file where the envs directory should be
	if err := os.WriteFile(filepath.Join(infraDir, "envs"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	out, _, err := runInfra(f.d, "deploy", "--local", "--json")
	if exitcode.Code(err) == 0 {
		t.Fatal("want non-zero exit")
	}
	var rep deployReport
	if jerr := json.Unmarshal([]byte(out), &rep); jerr != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", jerr, out)
	}
	if rep.Status != "failed" || !strings.HasPrefix(rep.Error, "accounts: ") || rep.AccountsFile != "" {
		t.Errorf("report = %+v", rep)
	}
}

// Without a seed password no account can be written: deploy warns and goes on.
func TestInfraDeploy_NoSeedPasswordSkipsAccounts(t *testing.T) {
	f := fakeDeploy(t)
	out, errOut, err := runInfra(f.d, "deploy", "--local", "--json")
	if err != nil {
		t.Fatalf("err = %v\n%s", err, errOut)
	}
	var rep deployReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.AccountsFile != "" || !strings.Contains(errOut, "accounts: seed.password is not set, no accounts file") {
		t.Errorf("accountsFile = %q, stderr:\n%s", rep.AccountsFile, errOut)
	}
}

// rm --apply also drops the env's accounts file.
func TestInfraRm_ApplyRemovesAccountsFile(t *testing.T) {
	f := rmFixture(t, "env-base", "env-x")
	if _, err := infra.SaveEnvAccounts(f.home, "x", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runInfra(f.d, "rm", "x", "--local", "--apply"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(f.home, ".zenify", "infra", "envs", "x")); !os.IsNotExist(err) {
		t.Errorf("envs/x still there: %v", err)
	}
}
