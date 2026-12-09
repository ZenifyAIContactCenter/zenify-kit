package infra

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

const (
	fakeRootToken   = "s.fakeROOTtoken42"
	fakeRecoveryKey = "ZmFrZVJFQ09WRVJZa2V5"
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
	if err == nil || !strings.Contains(err.Error(), OpenBaoRootSecret) || !strings.Contains(err.Error(), "zenify infra down --apply") {
		t.Fatalf("err = %v", err)
	}
}

// Business rule: with the static seal a sealed OpenBao means the seal key is
// wrong or missing; the kit cannot unseal it and must not carry on.
func TestEnsureOpenBaoSealedAfterInit(t *testing.T) {
	o := &openBaoFake{initialized: true, sealed: true, secret: true, mounts: mountsWithEnv, auths: authsWithK8s}
	_, err := EnsureOpenBao(context.Background(), &fakeRunner{respond: o.respond})
	if err == nil || !strings.Contains(err.Error(), "static") {
		t.Fatalf("err = %v", err)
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
	if _, err := EnsureOpenBao(ctx, cancelAwareRunner{r}); err == nil {
		t.Fatal("want the cancel to surface after the save")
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
