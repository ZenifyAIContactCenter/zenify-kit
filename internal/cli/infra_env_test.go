package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
	if rep.URLs["shop-web"] != "https://web-x.zenify.test" || rep.Login.Email != "admin@demo.example" || rep.Login.Domain != "demotenant" {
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
