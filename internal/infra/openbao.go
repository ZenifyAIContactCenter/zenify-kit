package infra

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// baoSealedExit is the exit code of `bao status` for a sealed server: its
// JSON is still on stdout.
const baoSealedExit = 2

// openBaoMissingRoot is the error for an initialized OpenBao whose root token is gone.
var openBaoMissingRoot = fmt.Sprintf("openbao is initialized but secret %s/%s is missing; reset with zenify infra down --apply",
	PlatformNamespace, OpenBaoRootSecret)

// baoExec runs script with sh in the OpenBao pod. A non-empty token is sent
// on stdin and exported as BAO_TOKEN, so it never reaches argv.
func baoExec(ctx context.Context, r Runner, token []byte, script string) ([]byte, error) {
	var stdin io.Reader
	if len(token) > 0 {
		script = `read -r T; export BAO_TOKEN="$T"; ` + script
		stdin = bytes.NewReader(append(append([]byte{}, token...), '\n'))
	}
	return kubectl(ctx, r, stdin, "exec", "-i", "-n", PlatformNamespace, OpenBaoPod, "--", "sh", "-c", script)
}

type baoStatus struct {
	Initialized bool `json:"initialized"`
	Sealed      bool `json:"sealed"`
}

// baoStatusAttempts and baoStatusRetry bound how long readBaoStatus waits for
// a server that is still starting (about 30s; tests shorten the interval).
const baoStatusAttempts = 15

var baoStatusRetry = 2 * time.Second

// readBaoStatus reads `bao status`, retrying failures other than "sealed"
// (connection refused while the server starts) before giving up.
func readBaoStatus(ctx context.Context, r Runner) (baoStatus, error) {
	var out []byte
	var err error
	for i := range baoStatusAttempts {
		if out, err = baoExec(ctx, r, nil, "bao status -format=json"); err == nil || exitCode(err) == baoSealedExit {
			break
		}
		if i == baoStatusAttempts-1 {
			return baoStatus{}, fmt.Errorf("openbao status: %w", err)
		}
		report(ctx, "waiting openbao server: %v", err)
		select {
		case <-ctx.Done():
			return baoStatus{}, fmt.Errorf("openbao status: %w", errors.Join(err, ctx.Err()))
		case <-time.After(baoStatusRetry):
		}
	}
	var s baoStatus
	if jerr := json.Unmarshal(out, &s); jerr != nil {
		return baoStatus{}, fmt.Errorf("openbao status: parse: %w", jerr)
	}
	return s, nil
}

// EnsureOpenBao initializes the platform OpenBao once (root token and
// recovery key kept in Secret openbao-root), then enables the env/ KV v2
// mount and the kubernetes/ auth mount when they are missing.
func EnsureOpenBao(ctx context.Context, r Runner) (changed bool, err error) {
	report(ctx, "waiting pod %s Running", OpenBaoPod)
	if _, err := kubectl(ctx, r, nil, "-n", PlatformNamespace, "wait", "--for=jsonpath={.status.phase}=Running",
		"pod/"+OpenBaoPod, "--timeout=5m"); err != nil {
		return false, fmt.Errorf("openbao: wait pod %s: %w", OpenBaoPod, err)
	}
	st, err := readBaoStatus(ctx, r)
	if err != nil {
		return false, err
	}
	if !st.Initialized {
		report(ctx, "initializing openbao")
		if err := initOpenBao(ctx, r); err != nil {
			return true, err
		}
		changed = true
		if st, err = readBaoStatus(ctx, r); err != nil {
			return changed, err
		}
	}
	if st.Sealed {
		return changed, errors.New(`openbao is sealed although it uses seal "static": the unseal key in secret ` +
			PlatformNamespace + `/openbao-unseal is missing or does not match; reset with zenify infra down --apply`)
	}
	token, err := readRootToken(ctx, r)
	if err != nil {
		return changed, err
	}
	enabled, err := enableOpenBaoMounts(ctx, r, token)
	return changed || enabled, err
}

// initOpenBao runs `bao operator init` and stores its root token and recovery
// key in Secret openbao-root. Neither value appears in an error.
func initOpenBao(ctx context.Context, r Runner) error {
	out, err := baoExec(ctx, r, nil, "bao operator init -recovery-shares=1 -recovery-threshold=1 -format=json")
	if err != nil {
		return fmt.Errorf("openbao init: %w", err)
	}
	var res struct {
		RootToken    string   `json:"root_token"`
		RecoveryKeys []string `json:"recovery_keys_b64"`
	}
	// the output holds the secrets: never quote it
	if err := json.Unmarshal(out, &res); err != nil {
		return fmt.Errorf("openbao is initialized but its init output is not JSON (the token is lost; reset with zenify infra down --apply): %w", err)
	}
	if res.RootToken == "" || len(res.RecoveryKeys) == 0 {
		return errors.New("openbao is initialized but its init output has no root token or recovery key (the token is lost; reset with zenify infra down --apply)")
	}
	// a Ctrl-C now would leave OpenBao initialized with its token nowhere: save regardless
	if err := saveRootSecret(context.WithoutCancel(ctx), r, res.RootToken, res.RecoveryKeys[0]); err != nil {
		msg := strings.ReplaceAll(strings.ReplaceAll(err.Error(), res.RootToken, "***"), res.RecoveryKeys[0], "***")
		return fmt.Errorf("openbao is initialized but saving its root token to secret %s/%s failed (the token is lost; reset with zenify infra down --apply): %s",
			PlatformNamespace, OpenBaoRootSecret, msg)
	}
	return nil
}

// saveRootSecret applies Secret openbao-root through stdin. Server-side apply:
// client-side apply would copy stringData into the last-applied annotation.
func saveRootSecret(ctx context.Context, r Runner, rootToken, recoveryKey string) error {
	m, err := json.Marshal(map[string]any{
		"apiVersion": "v1",
		"kind":       "Secret",
		"type":       "Opaque",
		"metadata":   map[string]string{"name": OpenBaoRootSecret, "namespace": PlatformNamespace},
		"stringData": map[string]string{"root-token": rootToken, "recovery-key": recoveryKey},
	})
	if err != nil {
		return fmt.Errorf("render secret: %w", err)
	}
	if _, err := kubectl(ctx, r, bytes.NewReader(m), "apply", "--server-side", "--field-manager=zenify", "-f", "-"); err != nil {
		return fmt.Errorf("apply secret: %w", err)
	}
	return nil
}

// readRootToken reads the OpenBao root token from Secret openbao-root.
func readRootToken(ctx context.Context, r Runner) ([]byte, error) {
	out, err := kubectl(ctx, r, nil, "-n", PlatformNamespace, "get", "secret", OpenBaoRootSecret, "--ignore-not-found", "-o", "json")
	if err != nil {
		return nil, fmt.Errorf("openbao: read secret %s/%s: %w", PlatformNamespace, OpenBaoRootSecret, err)
	}
	if len(bytes.TrimSpace(out)) == 0 {
		return nil, errors.New(openBaoMissingRoot)
	}
	var s struct {
		Data map[string][]byte `json:"data"` // base64 in JSON, decoded by encoding/json
	}
	if err := json.Unmarshal(out, &s); err != nil {
		return nil, fmt.Errorf("openbao: parse secret %s/%s: %w", PlatformNamespace, OpenBaoRootSecret, err)
	}
	tok := s.Data["root-token"]
	if len(tok) == 0 {
		return nil, fmt.Errorf("%s (key root-token is empty)", openBaoMissingRoot)
	}
	return tok, nil
}

// enableOpenBaoMounts enables the env/ KV v2 secrets engine and the
// kubernetes/ auth method when missing, and points kubernetes auth at the
// in-cluster API server.
func enableOpenBaoMounts(ctx context.Context, r Runner, token []byte) (changed bool, err error) {
	has := func(script, mount string) (bool, error) {
		out, err := baoExec(ctx, r, token, script)
		if err != nil {
			return false, fmt.Errorf("openbao: %s: %w", script, err)
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal(out, &m); err != nil {
			return false, fmt.Errorf("openbao: %s: parse: %w", script, err)
		}
		_, ok := m[mount]
		return ok, nil
	}
	steps := []struct{ list, mount, enable string }{
		{"bao secrets list -format=json", "env/", "bao secrets enable -path=env kv-v2"},
		{"bao auth list -format=json", "kubernetes/", "bao auth enable kubernetes"},
	}
	for _, s := range steps {
		ok, err := has(s.list, s.mount)
		if err != nil {
			return changed, err
		}
		if ok {
			continue
		}
		report(ctx, "enabling openbao %s", s.mount)
		if _, err := baoExec(ctx, r, token, s.enable); err != nil {
			return changed, fmt.Errorf("openbao: %s: %w", s.enable, err)
		}
		changed = true
	}
	// written every run (idempotent): a run that failed after enabling the
	// mount still gets its config
	const cfg = `bao write auth/kubernetes/config kubernetes_host=https://$KUBERNETES_SERVICE_HOST:$KUBERNETES_SERVICE_PORT`
	if _, err := baoExec(ctx, r, token, cfg); err != nil {
		return changed, fmt.Errorf("openbao: write auth/kubernetes/config: %w", err)
	}
	return changed, nil
}
