package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/infra"
)

// kubectlExit is a failed command's exit code, as *exec.ExitError carries it.
type kubectlExit int

func (e kubectlExit) Error() string { return fmt.Sprintf("exit status %d", int(e)) }
func (e kubectlExit) ExitCode() int { return int(e) }

// envVarsCluster fakes kubectl against a cluster with OpenBao and env x:
// child Application contact-center-be-x-local owns Deployments api and
// be-worker; kv holds env/x/contact-center-be.
type envVarsCluster struct {
	kv      map[string]string
	envs    map[string][]string // container env names per Deployment
	calls   [][]string
	patches []string // stdin of each bao kv patch, token line removed

	notDeployed bool  // env x has no Application of the repo
	rolloutErr  error // failure of rollout status
}

func (c *envVarsCluster) Run(_ context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
	c.calls = append(c.calls, append([]string{name}, args...))
	line := strings.Join(args, " ")
	script := args[len(args)-1]
	var in string
	if stdin != nil {
		b, err := io.ReadAll(stdin)
		if err != nil {
			return nil, err
		}
		in = string(b)
	}
	body := in[strings.Index(in, "\n")+1:]
	switch {
	case strings.Contains(line, "get pod openbao-0"):
		return []byte("pod/openbao-0\n"), nil
	case strings.Contains(line, "get secret openbao-root"):
		return []byte(`{"data":{"root-token":"` + base64.StdEncoding.EncodeToString([]byte("s.root")) + `"}}`), nil
	case strings.Contains(script, "bao kv metadata get"), strings.Contains(script, "bao kv get"):
		if c.kv == nil {
			return nil, kubectlExit(3)
		}
		if strings.Contains(script, "metadata") {
			return []byte(`{}`), nil
		}
		return json.Marshal(c.kv)
	case strings.Contains(script, "bao kv patch"):
		c.patches = append(c.patches, body)
		var m map[string]*string // merge patch: null deletes the key
		if err := json.Unmarshal([]byte(body), &m); err != nil {
			return nil, err
		}
		for k, v := range m {
			if v == nil {
				delete(c.kv, k)
				continue
			}
			c.kv[k] = *v
		}
		return nil, nil
	case strings.Contains(line, "rollout status"):
		return nil, c.rolloutErr
	case strings.Contains(line, "get application contact-center-be-x-local") && !c.notDeployed:
		return []byte(`{"status":{"resources":[
			{"kind":"Service","namespace":"env-x","name":"api"},
			{"kind":"Deployment","namespace":"env-x","name":"api"},
			{"kind":"Deployment","namespace":"env-x","name":"be-worker"},
			{"kind":"Deployment","namespace":"other","name":"stray"}]}}`), nil
	case strings.Contains(line, "get application"):
		return nil, nil
	case strings.Contains(line, "get deploy "):
		for n, names := range c.envs {
			if strings.Contains(line, "get deploy "+n+" ") {
				var env []string
				for _, e := range names {
					env = append(env, `{"name":"`+e+`","value":"v"}`)
				}
				return []byte(`{"spec":{"template":{"spec":{"containers":[{"env":[` + strings.Join(env, ",") + `]}]}}}}`), nil
			}
		}
		return nil, kubectlExit(1)
	}
	return nil, nil
}

// has reports whether some call's argv contains every part, in any order.
func (c *envVarsCluster) has(parts ...string) bool {
	for _, call := range c.calls {
		line := strings.Join(call, " ")
		ok := true
		for _, p := range parts {
			ok = ok && strings.Contains(line, p)
		}
		if ok {
			return true
		}
	}
	return false
}

func envVarsInfra(t *testing.T) (infraDeps, *envVarsCluster) {
	t.Helper()
	d, _, _ := fakeInfra(t, true)
	c := &envVarsCluster{
		kv:   map[string]string{"ZNF_ENV": "x"},
		envs: map[string][]string{"api": {"NODE_ENV", "APP_ENV"}, "be-worker": {"NODE_ENV"}},
	}
	d.runner = c
	d.spec = func(string) (infra.Workspace, error) {
		return infra.Workspace{EnvApps: []infra.WorkspaceApp{
			{Key: "mongo", Phase: 1},
			{Key: "contact-center-be", Phase: 2, Repo: "contact-center-be", Svc: "be", OpenbaoEnv: true},
			{Key: "contact-center-web", Phase: 2, Repo: "contact-center-web", Svc: "web"},
		}}, nil
	}
	return d, c
}

func TestInfraEnvSet_PatchesKVOnStdinAndRestartsRepoDeployments(t *testing.T) {
	d, c := envVarsInfra(t)
	if _, _, err := runInfra(d, "env", "set", "FEATURE_X=true", "--local", "--app", "contact-center-be", "--slug", "x"); err != nil {
		t.Fatal(err)
	}
	if len(c.patches) != 1 || c.patches[0] != `{"FEATURE_X":"true"}` {
		t.Fatalf("patches = %q", c.patches)
	}
	if !c.has("bao kv patch 'env/x/contact-center-be' -") {
		t.Fatalf("no kv patch of env/x/contact-center-be: %v", c.calls)
	}
	for _, call := range c.calls {
		if strings.Contains(strings.Join(call, " "), "FEATURE_X") {
			t.Fatalf("key or value in argv: %v", call)
		}
	}
	for _, dep := range []string{"deploy/api", "deploy/be-worker"} {
		if !c.has("-n env-x rollout restart "+dep) || !c.has("-n env-x rollout status "+dep, "--timeout=5m") {
			t.Fatalf("%s not restarted and awaited: %v", dep, c.calls)
		}
	}
	if c.has("deploy/stray") {
		t.Fatal("restarted a Deployment outside env-x")
	}
	if c.kv["ZNF_ENV"] != "x" {
		t.Fatalf("patch dropped other keys: %v", c.kv)
	}
}

func TestInfraEnvSet_KeyOwnedByChartStopsBeforeKV(t *testing.T) {
	d, c := envVarsInfra(t)
	_, _, err := runInfra(d, "env", "set", "NODE_ENV=x", "--local", "--app", "contact-center-be", "--slug", "x")
	if exitcode.Code(err) == 0 || !strings.Contains(err.Error(), "envs/local/contact-center-be.yaml") {
		t.Fatalf("err = %v", err)
	}
	if c.has("bao kv") {
		t.Fatalf("kv touched although the key belongs to the chart: %v", c.calls)
	}
}

func TestInfraEnvSet_BadKeysAreBadArgs(t *testing.T) {
	for _, arg := range []string{"1BAD=s3cret", "ZNF_ENV=s3cret", "s3cret!", "K=s3cret\nB=1", "K= s3cret", "K=it's s3cret # x"} {
		d, c := envVarsInfra(t)
		_, _, err := runInfra(d, "env", "set", arg, "--local", "--app", "contact-center-be", "--slug", "x")
		if exitcode.Code(err) != exitcode.BadArgs {
			t.Fatalf("%s: err = %v", arg, err)
		}
		if strings.Contains(err.Error(), "s3cret") {
			t.Fatalf("value in the error: %v", err)
		}
		if len(c.calls) != 0 {
			t.Fatalf("%s: ran %v", arg, c.calls)
		}
	}
}

func TestInfraEnvLs_MasksValuesUnlessReveal(t *testing.T) {
	d, c := envVarsInfra(t)
	c.kv["FEATURE_X"] = "true"
	out, _, err := runInfra(d, "env", "ls", "--local", "--app", "contact-center-be", "--slug", "x")
	if err != nil {
		t.Fatal(err)
	}
	if out != "FEATURE_X=***\n" {
		t.Fatalf("out = %q", out)
	}
	out, _, err = runInfra(d, "env", "ls", "--local", "--app", "contact-center-be", "--slug", "x", "--reveal")
	if err != nil {
		t.Fatal(err)
	}
	if out != "FEATURE_X=true\n" {
		t.Fatalf("out = %q", out)
	}
	out, _, err = runInfra(d, "env", "ls", "--local", "--app", "contact-center-be", "--slug", "x", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var rep struct {
		Slug, App string
		Keys      map[string]string
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Slug != "x" || rep.App != "contact-center-be" || len(rep.Keys) != 1 || rep.Keys["FEATURE_X"] != "***" {
		t.Fatalf("json = %s", out)
	}
}

func TestInfraEnvUnset_RemovesPresentKeysOnly(t *testing.T) {
	d, c := envVarsInfra(t)
	c.kv["FEATURE_X"] = "true"
	out, _, err := runInfra(d, "env", "unset", "FEATURE_X", "GONE", "--local", "--app", "contact-center-be", "--slug", "x")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.kv) != 1 || c.kv["ZNF_ENV"] != "x" {
		t.Fatalf("kv = %v", c.kv)
	}
	// a full rewrite would drop a key another set adds between our read and write
	if len(c.patches) != 1 || c.patches[0] != `{"FEATURE_X":null}` {
		t.Fatalf("patches = %q", c.patches)
	}
	if !strings.Contains(out, "GONE") || !c.has("rollout restart deploy/api") {
		t.Fatalf("out = %q calls = %v", out, c.calls)
	}

	d, c = envVarsInfra(t)
	if _, _, err := runInfra(d, "env", "unset", "GONE", "--local", "--app", "contact-center-be", "--slug", "x"); err != nil {
		t.Fatal(err)
	}
	if len(c.patches) != 0 || c.has("rollout") {
		t.Fatalf("nothing to remove, yet wrote or restarted: %v", c.calls)
	}
}

func TestInfraEnv_RepoWithoutOpenbaoEnvAppIsBadArgs(t *testing.T) {
	d, _ := envVarsInfra(t)
	_, _, err := runInfra(d, "env", "ls", "--local", "--app", "chatting", "--slug", "x")
	if exitcode.Code(err) != exitcode.BadArgs || !strings.Contains(err.Error(), "repo chatting has no app with openbaoEnv in infra.json") {
		t.Fatalf("err = %v", err)
	}
}

// The KV is written before the restart: a rollout that fails must not read as
// "nothing was saved", or the developer sets the values again.
func TestInfraEnvSet_RolloutFailureSaysValuesAreWritten(t *testing.T) {
	d, c := envVarsInfra(t)
	c.rolloutErr = kubectlExit(1)
	_, _, err := runInfra(d, "env", "set", "FEATURE_X=s3cret", "--local", "--app", "contact-center-be", "--slug", "x")
	if exitcode.Code(err) == 0 || !strings.Contains(err.Error(), "already written to openbao env/x/contact-center-be") || strings.Contains(err.Error(), "s3cret") ||
		!strings.Contains(err.Error(), "-n env-x rollout restart deploy api be-worker") {
		t.Fatalf("err = %v", err)
	}
}

// An env that runs none of the repo's Deployments: set stops before the KV and
// names the deploy command; unset still removes the key and skips the restart.
func TestInfraEnv_NoDeployment(t *testing.T) {
	d, c := envVarsInfra(t)
	c.notDeployed = true
	_, _, err := runInfra(d, "env", "set", "A=1", "--local", "--app", "contact-center-be", "--slug", "x")
	if exitcode.Code(err) == 0 || !strings.Contains(err.Error(), "zenify infra deploy --local --slug x") || len(c.patches) != 0 {
		t.Fatalf("err = %v patches = %v", err, c.patches)
	}
	c.kv["FEATURE_X"] = "true"
	out, _, err := runInfra(d, "env", "unset", "FEATURE_X", "--local", "--app", "contact-center-be", "--slug", "x")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := c.kv["FEATURE_X"]; ok || !strings.Contains(out, "restart skipped") || c.has("rollout restart") {
		t.Fatalf("kv = %v out = %q", c.kv, out)
	}
}

// openbaoWorkspace is the fixture with shop-api reading OpenBao, plus an
// openbaoEnv app that only profile full runs.
func openbaoWorkspace(t *testing.T) infra.Workspace {
	t.Helper()
	w := testWorkspace(t)
	for i := range w.EnvApps {
		if w.EnvApps[i].Repo == "shop-api" {
			w.EnvApps[i].OpenbaoEnv = true
		}
	}
	w.EnvApps = append(w.EnvApps, infra.WorkspaceApp{Key: "full-only", Phase: 2, Repo: "scan-tool", OpenbaoEnv: true, Profiles: []string{"full"}})
	return w
}

// FR-12.2: up and deploy prepare the KV of every injected repo of the profile
// (its pods cannot start without it), and none for an app the profile leaves out.
func TestInfraEnvOpenbao_OnlyReposOfTheProfile(t *testing.T) {
	d, steps, _ := fakeInfra(t, true)
	d.spec = func(string) (infra.Workspace, error) { return openbaoWorkspace(t), nil }
	if _, _, err := runInfra(d, "up", "--local"); err != nil {
		t.Fatal(err)
	}
	if indexOf(*steps, "env-openbao base shop-api") < 0 {
		t.Errorf("up: %v", *steps)
	}
	f := fakeDeploy(t)
	f.d.spec = func(string) (infra.Workspace, error) { return openbaoWorkspace(t), nil }
	if _, _, err := runInfra(f.d, "deploy", "--local", "--slug", "x"); err != nil {
		t.Fatal(err)
	}
	if indexOf(*f.steps, "env-openbao x shop-api") < 0 {
		t.Errorf("deploy: %v", *f.steps)
	}
}

// A value pasted into unset must neither reach the terminal nor the cluster.
func TestInfraEnvUnset_KeyValueIsBadArgsWithoutTheValue(t *testing.T) {
	d, c := envVarsInfra(t)
	out, _, err := runInfra(d, "env", "unset", "FOO=s3cret", "--local", "--app", "contact-center-be", "--slug", "x")
	if exitcode.Code(err) != exitcode.BadArgs || strings.Contains(out+err.Error(), "s3cret") || len(c.calls) != 0 {
		t.Fatalf("err = %v out = %q calls = %v", err, out, c.calls)
	}
}

// A value read from stdin reaches the KV on stdin only, never an argv or the output.
func TestInfraEnvSet_StdinValueNeverInArgv(t *testing.T) {
	d, c := envVarsInfra(t)
	d.valueInput.stdin = strings.NewReader("s3cret\n")
	out, errOut, err := runInfra(d, "env", "set", "PASS=-", "--local", "--app", "contact-center-be", "--slug", "x")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.patches) != 1 || c.patches[0] != `{"PASS":"s3cret"}` {
		t.Fatalf("patches = %q", c.patches)
	}
	for _, call := range c.calls {
		if strings.Contains(strings.Join(call, " "), "s3cret") {
			t.Fatalf("value in argv: %v", call)
		}
	}
	if strings.Contains(out+errOut, "s3cret") {
		t.Fatalf("value in the output: %q %q", out, errOut)
	}
}

// Nobody types a secret into a command that then fails on its flags.
func TestInfraEnvSet_NoPromptBeforeTargetChecks(t *testing.T) {
	d, c := envVarsInfra(t)
	in, prompts := fakeValueInput("", "s3cret", "s3cret")
	d.valueInput = in
	_, _, err := runInfra(d, "env", "set", "PASS", "--local", "--slug", "x")
	if exitcode.Code(err) != exitcode.BadArgs || !strings.Contains(err.Error(), "--app is required") {
		t.Fatalf("err = %v", err)
	}
	if len(*prompts) != 0 || len(c.calls) != 0 {
		t.Fatalf("prompts = %q calls = %v", *prompts, c.calls)
	}
}
