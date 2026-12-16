package infra

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	fakeRootToken   = "fake-root-value"
	fakeRecoveryKey = "fake-recovery-value"
)

// openBaoFake simulates the openbao-0 pod and the openbao-root Secret.
type openBaoFake struct {
	initialized, sealed bool
	secret              bool   // Secret openbao-root exists
	mounts, auths       string // bao secrets/auth list JSON
	applyErr            error  // failure of the Secret apply
}

func (o *openBaoFake) respond(c call) ([]byte, error) {
	line := c.line()
	script := c.args[len(c.args)-1]
	switch {
	case strings.Contains(line, " wait "):
		return nil, nil
	case strings.Contains(line, " get secret "+OpenBaoRootSecret):
		if !o.secret {
			return nil, nil
		}
		enc := base64.StdEncoding.EncodeToString
		return []byte(`{"data":{"root-token":"` + enc([]byte(fakeRootToken)) + `","recovery-key":"` + enc([]byte(fakeRecoveryKey)) + `"}}`), nil
	case strings.Contains(line, " apply "):
		if o.applyErr != nil {
			return nil, o.applyErr
		}
		o.secret = true
		return nil, nil
	case strings.Contains(script, "bao status"):
		out := []byte(`{"initialized":` + boolJSON(o.initialized) + `,"sealed":` + boolJSON(o.sealed) + `}`)
		if o.sealed {
			return out, exitErr(2) // bao status exits 2 when sealed, JSON still on stdout
		}
		return out, nil
	case strings.Contains(script, "bao operator init"):
		o.initialized, o.sealed = true, false
		return []byte(`{"root_token":"` + fakeRootToken + `","recovery_keys_b64":["` + fakeRecoveryKey + `"]}`), nil
	case strings.Contains(script, "bao secrets list"):
		return []byte(o.mounts), nil
	case strings.Contains(script, "bao auth list"):
		return []byte(o.auths), nil
	}
	return nil, nil
}

func boolJSON(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func (f *fakeRunner) count(substr string) int {
	n := 0
	for _, c := range f.calls {
		if strings.Contains(c.line(), substr) {
			n++
		}
	}
	return n
}

const (
	mountsWithEnv  = `{"cubbyhole/":{"type":"cubbyhole"},"env/":{"type":"kv"}}`
	authsWithK8s   = `{"token/":{"type":"token"},"kubernetes/":{"type":"kubernetes"}}`
	mountsBare     = `{"cubbyhole/":{"type":"cubbyhole"}}`
	authsTokenOnly = `{"token/":{"type":"token"}}`
)

// Business rule: the first up initializes OpenBao exactly once, keeps the root
// token and recovery key in a Secret, and prepares the env KV and kubernetes
// auth; neither secret value ever reaches argv.
func TestEnsureOpenBaoFirstRunInitializes(t *testing.T) {
	o := &openBaoFake{sealed: true, mounts: mountsBare, auths: authsTokenOnly}
	r := &fakeRunner{respond: o.respond}
	changed, err := EnsureOpenBao(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Error("changed = false after init")
	}
	if n := r.count("bao operator init"); n != 1 {
		t.Errorf("init ran %d times", n)
	}
	saved := false
	for _, c := range r.calls {
		for _, a := range append([]string{c.name}, c.args...) {
			if strings.Contains(a, fakeRootToken) || strings.Contains(a, fakeRecoveryKey) {
				t.Fatalf("secret in argv: %s", c.line())
			}
		}
		if strings.Contains(c.line(), " apply ") && strings.Contains(c.stdin, OpenBaoRootSecret) &&
			strings.Contains(c.stdin, fakeRootToken) && strings.Contains(c.stdin, fakeRecoveryKey) {
			saved = true
		}
	}
	if !saved {
		t.Errorf("Secret %s not applied with both values: %v", OpenBaoRootSecret, r.calls)
	}
	if r.count("bao secrets enable -path=env kv-v2") != 1 || r.count("bao auth enable kubernetes") != 1 {
		t.Errorf("mounts not enabled: %v", r.calls)
	}
	if r.count("auth/kubernetes/config kubernetes_host=https://$KUBERNETES_SERVICE_HOST:$KUBERNETES_SERVICE_PORT") != 1 {
		t.Errorf("kubernetes auth not configured: %v", r.calls)
	}
}

// Business rule: a rerun on a ready OpenBao changes nothing (up is idempotent).
func TestEnsureOpenBaoReadyIsUnchanged(t *testing.T) {
	o := &openBaoFake{initialized: true, secret: true, mounts: mountsWithEnv, auths: authsWithK8s}
	r := &fakeRunner{respond: o.respond}
	changed, err := EnsureOpenBao(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Error("changed = true on a ready OpenBao")
	}
	if r.count("bao operator init") != 0 || r.count(" enable ") != 0 {
		t.Errorf("init or enable ran: %v", r.calls)
	}
}

// Business rule: a lost root token cannot be recovered; say how to reset.
func TestEnsureOpenBaoInitializedWithoutSecret(t *testing.T) {
	o := &openBaoFake{initialized: true, mounts: mountsWithEnv, auths: authsWithK8s}
	_, err := EnsureOpenBao(context.Background(), &fakeRunner{respond: o.respond})
	if err == nil || !strings.Contains(err.Error(), OpenBaoRootSecret) || !strings.Contains(err.Error(), "zenify infra down --local --apply") {
		t.Fatalf("err = %v", err)
	}
}

// Business rule: with the static seal a sealed OpenBao means the seal key is
// wrong or missing; the kit cannot unseal it and must not carry on.
func TestEnsureOpenBaoSealedAfterInit(t *testing.T) {
	old := baoStatusRetry
	baoStatusRetry = time.Millisecond
	defer func() { baoStatusRetry = old }()
	o := &openBaoFake{initialized: true, sealed: true, secret: true, mounts: mountsWithEnv, auths: authsWithK8s}
	_, err := EnsureOpenBao(context.Background(), &fakeRunner{respond: o.respond})
	if err == nil || !strings.Contains(err.Error(), "static") {
		t.Fatalf("err = %v", err)
	}
}

// Business rule: right after a start the static seal is still unsealing; up
// waits for it instead of telling the developer to reset the cluster.
func TestEnsureOpenBaoWaitsForUnseal(t *testing.T) {
	old := baoStatusRetry
	baoStatusRetry = time.Millisecond
	defer func() { baoStatusRetry = old }()
	o := &openBaoFake{initialized: true, sealed: true, secret: true, mounts: mountsWithEnv, auths: authsWithK8s}
	polls := 0
	r := &fakeRunner{respond: func(c call) ([]byte, error) {
		if strings.Contains(c.args[len(c.args)-1], "bao status") {
			polls++
			o.sealed = polls < 3
		}
		return o.respond(c)
	}}
	if _, err := EnsureOpenBao(context.Background(), r); err != nil {
		t.Fatal(err)
	}
}

// Business rule: init succeeded but the token was not saved — say so loudly,
// without the token in the error.
func TestEnsureOpenBaoSaveFailsAfterInit(t *testing.T) {
	o := &openBaoFake{sealed: true, mounts: mountsBare, auths: authsTokenOnly,
		applyErr: errors.New("admission denied: root-token " + fakeRootToken)}
	_, err := EnsureOpenBao(context.Background(), &fakeRunner{respond: o.respond})
	if err == nil || !strings.Contains(err.Error(), "initialized") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), fakeRootToken) {
		t.Fatalf("token in error: %v", err)
	}
}

// Business rule: the token reaches bao on stdin only; no token, no BAO_TOKEN.
func TestBaoExecTokenOnStdin(t *testing.T) {
	r := &fakeRunner{}
	if _, err := baoExec(context.Background(), r, []byte(fakeRootToken), "bao secrets list"); err != nil {
		t.Fatal(err)
	}
	c := r.calls[0]
	if strings.Contains(c.line(), fakeRootToken) || c.stdin != fakeRootToken+"\n" || !strings.Contains(c.line(), "BAO_TOKEN") {
		t.Fatalf("call = %q stdin = %q", c.line(), c.stdin)
	}
	if !strings.HasPrefix(c.line(), "kubectl --kubeconfig "+K3sKubeconfig+" exec -i -n "+PlatformNamespace+" "+OpenBaoPod+" -- sh -c") {
		t.Fatalf("call = %q", c.line())
	}
	r = &fakeRunner{}
	if _, err := baoExec(context.Background(), r, nil, "bao status"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(r.calls[0].line(), "BAO_TOKEN") {
		t.Fatalf("BAO_TOKEN set without a token: %q", r.calls[0].line())
	}
}

// cancelAwareRunner fails a call whose ctx is done, as exec.CommandContext does.
type cancelAwareRunner struct{ *fakeRunner }

func (c cancelAwareRunner) Run(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return c.fakeRunner.Run(ctx, stdin, name, args...)
}

// Business rule: a Ctrl-C right after init must not lose the root token —
// the Secret save runs even though the run was canceled.
func TestEnsureOpenBaoCanceledAfterInitStillSavesSecret(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	o := &openBaoFake{sealed: true, mounts: mountsBare, auths: authsTokenOnly}
	r := &fakeRunner{respond: func(c call) ([]byte, error) {
		if strings.Contains(c.args[len(c.args)-1], "bao operator init") {
			cancel() // Ctrl-C lands while init returns
		}
		return o.respond(c)
	}}
	if _, err := EnsureOpenBao(ctx, cancelAwareRunner{r}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want the cancel to surface after the save", err)
	}
	if !o.secret {
		t.Fatalf("Secret %s not saved after cancel: %v", OpenBaoRootSecret, r.calls)
	}
}

// Business rule: the server may still be starting (connection refused) when
// the pod is Running; status is retried before up fails.
func TestEnsureOpenBaoStatusRetriesWhileStarting(t *testing.T) {
	old := baoStatusRetry
	baoStatusRetry = time.Millisecond
	defer func() { baoStatusRetry = old }()
	o := &openBaoFake{initialized: true, secret: true, mounts: mountsWithEnv, auths: authsWithK8s}
	fails := 0
	r := &fakeRunner{respond: func(c call) ([]byte, error) {
		if strings.Contains(c.args[len(c.args)-1], "bao status") && fails < 2 {
			fails++
			return nil, exitErr(1)
		}
		return o.respond(c)
	}}
	if _, err := EnsureOpenBao(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if n := r.count("bao status"); n != 3 {
		t.Errorf("status ran %d times, want 3", n)
	}
}

// Business rule: a server that never answers fails up with the last error.
func TestEnsureOpenBaoStatusGivesUp(t *testing.T) {
	old := baoStatusRetry
	baoStatusRetry = time.Millisecond
	defer func() { baoStatusRetry = old }()
	r := &fakeRunner{respond: func(c call) ([]byte, error) {
		if strings.Contains(c.args[len(c.args)-1], "bao status") {
			return nil, exitErr(1)
		}
		return nil, nil
	}}
	_, err := EnsureOpenBao(context.Background(), r)
	if err == nil || !strings.Contains(err.Error(), "openbao status") {
		t.Fatalf("err = %v", err)
	}
	if n := r.count("bao status"); n != baoStatusAttempts {
		t.Errorf("status ran %d times, want %d", n, baoStatusAttempts)
	}
}

// envBaoFake simulates the OpenBao state of one env: its KV keys, role and
// policy. A missing path answers exit 3, the code baoOrAbsent maps
// bao's "No value found" to.
type envBaoFake struct {
	noPod, noSecret bool
	installed       bool // StatefulSet openbao exists although noPod
	initialized     bool // bao status, read only when the root Secret is missing
	keys            []string            // KV keys under env/<slug>/
	folders         map[string][]string // KV keys under a nested folder path, e.g. env/x/foo/
	role, policy    bool
	readErr         error // failure of kv metadata get / kv list other than absent
	putErr          error // failure of kv put
}

func (o *envBaoFake) respond(c call) ([]byte, error) {
	line := c.line()
	script := c.args[len(c.args)-1]
	switch {
	case strings.Contains(line, " get pod "+OpenBaoPod):
		if o.noPod {
			return nil, nil
		}
		return []byte("pod/" + OpenBaoPod + "\n"), nil
	case strings.Contains(line, " get statefulset openbao"):
		if o.installed {
			return []byte("statefulset.apps/openbao\n"), nil
		}
		return nil, nil
	case strings.Contains(script, "bao status"):
		return []byte(`{"initialized":` + boolJSON(o.initialized) + `,"sealed":false}`), nil
	case strings.Contains(line, " get secret "+OpenBaoRootSecret):
		if o.noSecret {
			return nil, nil
		}
		enc := base64.StdEncoding.EncodeToString
		return []byte(`{"data":{"root-token":"` + enc([]byte(fakeRootToken)) + `"}}`), nil
	case strings.Contains(script, "bao kv metadata get"), strings.Contains(script, "bao kv list"):
		if o.readErr != nil {
			return nil, o.readErr
		}
		if strings.Contains(script, "bao kv list") {
			var keys []string // a folder the test did not declare is absent
			if strings.Contains(script, "bao kv list 'env/x/' ") {
				keys = o.keys
			}
			for f, sub := range o.folders {
				if strings.Contains(script, "bao kv list '"+f+"' ") {
					keys = sub
				}
			}
			if len(keys) == 0 {
				return nil, exitErr(3)
			}
			return []byte("Keys\n----\n" + strings.Join(keys, "\n") + "\n"), nil
		}
		for _, k := range o.keys {
			if strings.Contains(script, "/"+k+"' ") {
				return []byte("{}"), nil
			}
		}
		return nil, exitErr(3)
	case strings.Contains(script, "bao kv put"):
		if o.putErr != nil {
			return nil, o.putErr
		}
		o.keys = append(o.keys, "put")
	case strings.Contains(script, "bao kv metadata delete"):
		if len(o.keys) > 0 {
			o.keys = o.keys[1:]
		}
	case strings.Contains(script, "bao policy write"):
		o.policy = true
	case strings.Contains(script, "bao write auth/kubernetes/role/"):
		o.role = true
	case strings.Contains(script, "bao delete auth/kubernetes/role/"):
		o.role = false // bao deletes are idempotent: a missing role is a success
	case strings.Contains(script, "bao policy delete"):
		o.policy = false
	}
	return nil, nil
}

func noTokenInArgv(t *testing.T, r *fakeRunner) {
	t.Helper()
	for _, c := range r.calls {
		if strings.Contains(c.line(), fakeRootToken) {
			t.Fatalf("token in argv: %s", c.line())
		}
	}
}

// Business rule (FR-12.2, SC-27): env x gets a policy reading only its own
// KV subtree, a role bound to namespace env-x, and a placeholder KV per
// injected repo so the injector has something to render.
func TestEnsureEnvBaoCreatesPolicyRoleAndPlaceholder(t *testing.T) {
	o := &envBaoFake{}
	r := &fakeRunner{respond: o.respond}
	if err := EnsureEnvBao(context.Background(), r, "x", []string{"contact-center-be"}); err != nil {
		t.Fatal(err)
	}
	noTokenInArgv(t, r)
	if r.count(`path "env/data/x/*" { capabilities = ["read"] }`) != 1 || r.count("bao policy write env-x -") != 1 {
		t.Errorf("policy not written: %v", r.calls)
	}
	if r.count("bao write auth/kubernetes/role/env-x bound_service_account_names='*' bound_service_account_namespaces=env-x policies=env-x ttl=1h") != 1 {
		t.Errorf("role not written: %v", r.calls)
	}
	if n := r.count("bao kv put -cas=0 'env/x/contact-center-be' ZNF_ENV=x"); n != 1 {
		t.Errorf("placeholder put %d times: %v", n, r.calls)
	}
}

// Business rule (SC-42): values a developer put in the env KV survive every
// later up/deploy: an existing KV is never written.
func TestEnsureEnvBaoKeepsExistingKV(t *testing.T) {
	o := &envBaoFake{keys: []string{"contact-center-be"}}
	r := &fakeRunner{respond: o.respond}
	if err := EnsureEnvBao(context.Background(), r, "x", []string{"contact-center-be"}); err != nil {
		t.Fatal(err)
	}
	if n := r.count("bao kv put"); n != 0 {
		t.Errorf("kv put ran %d times on an existing KV: %v", n, r.calls)
	}
}

// Business rule (SC-42): a KV read that fails for another reason than
// "absent" must stop, never fall through to a put over real values.
func TestEnsureEnvBaoReadErrorNeverPuts(t *testing.T) {
	o := &envBaoFake{readErr: exitErr(2)}
	r := &fakeRunner{respond: o.respond}
	if err := EnsureEnvBao(context.Background(), r, "x", []string{"contact-center-be"}); err == nil {
		t.Fatal("want the read error")
	}
	if n := r.count("bao kv put"); n != 0 {
		t.Errorf("kv put ran after a read error: %v", r.calls)
	}
}

// Business rule (FR-12.7): rm leaves nothing of the env in OpenBao.
func TestRemoveEnvBaoDeletesEverything(t *testing.T) {
	o := &envBaoFake{keys: []string{"contact-center-be", "other-repo"}, role: true, policy: true}
	r := &fakeRunner{respond: o.respond}
	if err := RemoveEnvBao(context.Background(), r, "x"); err != nil {
		t.Fatal(err)
	}
	noTokenInArgv(t, r)
	for _, want := range []string{"bao kv metadata delete 'env/x/contact-center-be'", "bao kv metadata delete 'env/x/other-repo'",
		"bao delete auth/kubernetes/role/env-x", "bao policy delete env-x"} {
		if r.count(want) != 1 {
			t.Errorf("missing %q: %v", want, r.calls)
		}
	}
	if o.role || o.policy || len(o.keys) != 0 {
		t.Errorf("left behind: %+v", o)
	}
}

// Business rule: rm reruns after a half-done rm; what is already gone is not an error.
func TestRemoveEnvBaoAlreadyGoneIsOK(t *testing.T) {
	o := &envBaoFake{}
	r := &fakeRunner{respond: o.respond}
	if err := RemoveEnvBao(context.Background(), r, "x"); err != nil {
		t.Fatal(err)
	}
	if r.count("bao kv metadata delete") != 0 {
		t.Errorf("deleted a KV that is not there: %v", r.calls)
	}
}

// Business rule: a cluster without OpenBao (set up by an older kit) has no
// env secrets to remove; rm still works.
func TestRemoveEnvBaoWithoutOpenBaoIsOK(t *testing.T) {
	o := &envBaoFake{noPod: true}
	r := &fakeRunner{respond: o.respond}
	if err := RemoveEnvBao(context.Background(), r, "x"); err != nil {
		t.Fatal(err)
	}
	if r.count(" exec ") != 0 {
		t.Errorf("exec without an OpenBao pod: %v", r.calls)
	}
}

// Business rule: a list failure other than "absent" stops rm loudly.
func TestRemoveEnvBaoListErrorFails(t *testing.T) {
	o := &envBaoFake{readErr: exitErr(2)}
	if err := RemoveEnvBao(context.Background(), &fakeRunner{respond: o.respond}, "x"); err == nil {
		t.Fatal("want the list error")
	}
}

// Business rule: a user-made folder under env/<slug>/ is emptied too; a
// metadata delete of the folder itself would leave its children behind.
func TestRemoveEnvBaoRecursesIntoFolders(t *testing.T) {
	o := &envBaoFake{keys: []string{"foo/", "bar"}, folders: map[string][]string{"env/x/foo/": {"baz"}}}
	r := &fakeRunner{respond: o.respond}
	if err := RemoveEnvBao(context.Background(), r, "x"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"bao kv metadata delete 'env/x/foo/baz'", "bao kv metadata delete 'env/x/bar'"} {
		if r.count(want) != 1 {
			t.Errorf("missing %q: %v", want, r.calls)
		}
	}
	for _, c := range r.calls {
		if strings.HasSuffix(c.line(), "bao kv metadata delete 'env/x/foo/'") {
			t.Errorf("deleted the folder itself: %s", c.line())
		}
	}
}

// Business rule: deploy/up on a cluster whose OpenBao is not set up (kit
// upgraded without rerunning up) stops with the command that fixes it,
// rather than starting be without its .env keys.
func TestEnsureEnvBaoWithoutOpenBaoSaysRunUp(t *testing.T) {
	for name, o := range map[string]*envBaoFake{"pod absent": {noPod: true}, "secret absent": {noSecret: true}} {
		r := &fakeRunner{respond: o.respond}
		err := EnsureEnvBao(context.Background(), r, "x", []string{"contact-center-be"})
		if err == nil || !strings.Contains(err.Error(), "zenify infra up --local") {
			t.Errorf("%s: err = %v", name, err)
		}
		if r.count("bao policy write") != 0 {
			t.Errorf("%s: wrote to OpenBao: %v", name, r.calls)
		}
	}
}

// Business rule: a KV created between the read and the put holds a
// developer's values; losing that race is not an error and overwrites nothing.
func TestEnsureEnvBaoKVCreatedMeanwhileIsKept(t *testing.T) {
	o := &envBaoFake{putErr: errors.New("exit status 2: * check-and-set parameter did not match the current version")}
	if err := EnsureEnvBao(context.Background(), &fakeRunner{respond: o.respond}, "x", []string{"shop-api"}); err != nil {
		t.Fatal(err)
	}
	o.putErr = errors.New("exit status 2: permission denied")
	if err := EnsureEnvBao(context.Background(), &fakeRunner{respond: o.respond}, "x", []string{"shop-api"}); err == nil {
		t.Fatal("a put that failed for another reason passed")
	}
}

// Business rule: a workspace where no app reads OpenBao deploys on a cluster
// without it.
func TestEnsureEnvBaoNoRepoNeedsNoOpenBao(t *testing.T) {
	o := &envBaoFake{noPod: true}
	r := &fakeRunner{respond: o.respond}
	if err := EnsureEnvBao(context.Background(), r, "x", nil); err != nil || len(r.calls) != 0 {
		t.Fatalf("err = %v, calls = %v", err, r.calls)
	}
}

// Business rule: rm must finish on an OpenBao that was never initialized;
// otherwise every rerun fails after the namespace is already gone.
func TestRemoveEnvBaoNotInitializedIsOK(t *testing.T) {
	o := &envBaoFake{noSecret: true}
	r := &fakeRunner{respond: o.respond}
	if err := RemoveEnvBao(context.Background(), r, "x"); err != nil {
		t.Fatal(err)
	}
	if r.count("bao kv") != 0 {
		t.Errorf("kv touched without a root token: %v", r.calls)
	}
}

// Business rule: an OpenBao that is only away keeps the KV of the env on its
// volume; rm must fail, or the next env of that slug inherits the old values.
func TestRemoveEnvBaoUnreachableFails(t *testing.T) {
	for name, o := range map[string]*envBaoFake{
		"pod being recreated": {noPod: true, installed: true},
		"root token lost":     {noSecret: true, initialized: true},
	} {
		if err := RemoveEnvBao(context.Background(), &fakeRunner{respond: o.respond}, "x"); err == nil {
			t.Errorf("%s: rm reported success", name)
		}
	}
}

// Business rule (SC-42): only "No value found" means the KV is absent. The
// real script runs in sh with a stub bao: taking another failure for absent
// would overwrite a developer's values, and losing stdout would lose the KV.
func TestBaoOrAbsentScript(t *testing.T) {
	for name, tc := range map[string]struct {
		stub           string
		code           int
		stdout, stderr string
	}{
		"absent":        {`echo "No value found at env/metadata/x" >&2; exit 2`, baoAbsentExit, "", ""},
		"other failure": {`echo "permission denied" >&2; exit 2`, 2, "", "permission denied\n"},
		"success":       {`echo "a warning" >&2; echo '{"K":"v"}'`, 0, "{\"K\":\"v\"}\n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			bin := t.TempDir()
			if err := os.WriteFile(filepath.Join(bin, "bao"), []byte("#!/bin/sh\n"+tc.stub+"\n"), 0o755); err != nil { //nolint:gosec // G306 -- the stub must be executable
				t.Fatal(err)
			}
			cmd := exec.Command("sh", "-c", baoOrAbsent("bao kv get "+shQuote("env/x/it's $(a) repo"))) //nolint:gosec // G204 -- fixed test script
			cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
			var out, errb strings.Builder
			cmd.Stdout, cmd.Stderr = &out, &errb
			err := cmd.Run()
			var ee *exec.ExitError
			if err != nil && !errors.As(err, &ee) {
				t.Fatal(err)
			}
			if got := cmd.ProcessState.ExitCode(); got != tc.code || out.String() != tc.stdout || errb.String() != tc.stderr {
				t.Errorf("exit %d stdout %q stderr %q", got, out.String(), errb.String())
			}
		})
	}
}
