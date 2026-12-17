package infra

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

// baoSealedExit is the exit code of `bao status` for a sealed server: its
// JSON is still on stdout.
const baoSealedExit = 2

// openBaoMissingRoot is the error for an initialized OpenBao whose root token is gone.
var openBaoMissingRoot = fmt.Sprintf("openbao is initialized but secret %s/%s is missing; reset with zenify infra down --local --apply",
	PlatformNamespace, OpenBaoRootSecret)

// errNoRootSecret is readRootToken's error when Secret openbao-root does not exist.
var errNoRootSecret = errors.New(openBaoMissingRoot)

// openBaoNotReady is the error for an env step on a cluster whose OpenBao
// was never installed or initialized (kit upgraded without rerunning up).
var openBaoNotReady = fmt.Sprintf("openbao is not installed or not initialized on this cluster (pod %s/%s or secret %s/%s is missing); run zenify infra up --local",
	PlatformNamespace, OpenBaoPod, PlatformNamespace, OpenBaoRootSecret)

// baoExec runs script with sh in the OpenBao pod. A non-empty token is sent
// on stdin and exported as BAO_TOKEN, so it never reaches argv.
func baoExec(ctx context.Context, r Runner, token []byte, script string) ([]byte, error) {
	return baoExecInput(ctx, r, token, nil, script)
}

// baoExecInput is baoExec with input sent on stdin after the token line, for
// a script that reads it (e.g. `bao kv patch <path> -`): secret values given
// this way never reach argv either.
func baoExecInput(ctx context.Context, r Runner, token, input []byte, script string) ([]byte, error) {
	var stdin io.Reader
	if len(token) > 0 {
		script = `read -r T; export BAO_TOKEN="$T"; ` + script
		stdin = bytes.NewReader(append(append(append([]byte{}, token...), '\n'), input...))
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

// waitUnsealed polls the status of an initialized, sealed OpenBao (the static
// seal unseals it shortly after start or init) within the same budget as
// readBaoStatus; it returns the last status, sealed or not.
func waitUnsealed(ctx context.Context, r Runner, st baoStatus) (baoStatus, error) {
	for i := 0; st.Initialized && st.Sealed && i < baoStatusAttempts; i++ {
		report(ctx, "waiting openbao unsealed")
		select {
		case <-ctx.Done():
			return st, fmt.Errorf("openbao status: %w", ctx.Err())
		case <-time.After(baoStatusRetry):
		}
		var err error
		if st, err = readBaoStatus(ctx, r); err != nil {
			return st, err
		}
	}
	return st, nil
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
	if st, err = waitUnsealed(ctx, r, st); err != nil {
		return changed, err
	}
	if st.Sealed {
		return changed, errors.New(`openbao is still sealed although it uses seal "static": rerun zenify infra up --local, ` +
			`it may still be unsealing; if it stays sealed the unseal key in secret ` +
			PlatformNamespace + `/openbao-unseal is missing or does not match; reset with zenify infra down --local --apply`)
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
	// a Ctrl-C during init would leave OpenBao initialized with its token nowhere
	out, err := baoExec(context.WithoutCancel(ctx), r, nil, "bao operator init -recovery-shares=1 -recovery-threshold=1 -format=json")
	if err != nil {
		return fmt.Errorf("openbao init: %w", err)
	}
	var res struct {
		RootToken    string   `json:"root_token"`
		RecoveryKeys []string `json:"recovery_keys_b64"`
	}
	// the output holds the secrets: never quote it
	if err := json.Unmarshal(out, &res); err != nil {
		return fmt.Errorf("openbao is initialized but its init output is not JSON (the token is lost; reset with zenify infra down --local --apply): %w", err)
	}
	if res.RootToken == "" || len(res.RecoveryKeys) == 0 {
		return errors.New("openbao is initialized but its init output has no root token or recovery key (the token is lost; reset with zenify infra down --local --apply)")
	}
	// a Ctrl-C now would leave OpenBao initialized with its token nowhere: save regardless
	if err := saveRootSecret(context.WithoutCancel(ctx), r, res.RootToken, res.RecoveryKeys[0]); err != nil {
		msg := strings.ReplaceAll(strings.ReplaceAll(err.Error(), res.RootToken, "***"), res.RecoveryKeys[0], "***")
		return fmt.Errorf("openbao is initialized but saving its root token to secret %s/%s failed (the token is lost; reset with zenify infra down --local --apply): %s",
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
		return nil, errNoRootSecret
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

// InjectedRepos are the repos of the apps of w with openbaoEnv, whose pods
// get their .env from OpenBao (env/<slug>/<repo>), once each in app order.
func InjectedRepos(w Workspace) []string {
	var out []string
	for _, a := range w.EnvApps {
		if a.OpenbaoEnv && a.Repo != "" && !slices.Contains(out, a.Repo) {
			out = append(out, a.Repo)
		}
	}
	return out
}

// openBaoPodExists reports whether pod openbao-0 exists in PlatformNamespace.
func openBaoPodExists(ctx context.Context, r Runner) (bool, error) {
	out, err := kubectl(ctx, r, nil, "-n", PlatformNamespace, "get", "pod", OpenBaoPod, "--ignore-not-found", "-o", "name")
	if err != nil {
		return false, fmt.Errorf("openbao: get pod %s: %w", OpenBaoPod, err)
	}
	return len(bytes.TrimSpace(out)) > 0, nil
}

// OpenBaoAddr is the in-cluster address of the platform OpenBao.
const OpenBaoAddr = "http://openbao." + PlatformNamespace + ".svc:8200"

// baoAbsentExit is the exit code a baoOrAbsent script gives a missing path.
const baoAbsentExit = 3

// baoOrAbsent wraps a bao command so that "No value found" (a missing path,
// which bao reports with exit 2 like any other failure) exits baoAbsentExit;
// stdout passes through, other failures keep their stderr and exit code.
func baoOrAbsent(cmd string) string {
	return fmt.Sprintf(`{ e=$(%s 2>&1 1>&3 3>&-); rc=$?; } 3>&1; [ "$rc" -eq 0 ] && exit 0; `+
		`case "$e" in *'No value found'*) exit %d;; esac; printf '%%s\n' "$e" >&2; exit "$rc"`, cmd, baoAbsentExit)
}

// envPolicy is policy env-<slug>: read only the env's own KV subtree.
func envPolicy(slug string) string {
	return fmt.Sprintf(`path "env/data/%s/*" { capabilities = ["read"] }`, slug)
}

// EnsureEnvBao writes policy and kubernetes role env-<slug> (any service
// account of namespace env-<slug>), and for each repo a placeholder KV
// env/<slug>/<repo> holding ZNF_ENV=<slug> when that KV does not exist yet;
// an existing KV is never written, so values set by hand survive.
func EnsureEnvBao(ctx context.Context, r Runner, slug string, repos []string) error {
	if err := ValidSlug(slug); err != nil {
		return fmt.Errorf("openbao env: %w", err)
	}
	if len(repos) == 0 {
		return nil // no app reads OpenBao: up and deploy must not need it
	}
	// without OpenBao the app would start without its .env keys: stop, never skip
	token, err := envBaoToken(ctx, r)
	if err != nil {
		return err
	}
	name := EnvAppName(slug)
	writes := []string{
		fmt.Sprintf(`printf '%%s\n' '%s' | bao policy write %s -`, envPolicy(slug), name),
		fmt.Sprintf(`bao write auth/kubernetes/role/%s bound_service_account_names='*' bound_service_account_namespaces=%s policies=%s ttl=1h`,
			name, EnvNamespace(slug), name),
	}
	for _, s := range writes {
		if _, err := baoExec(ctx, r, token, s); err != nil {
			return fmt.Errorf("openbao env %s: %s: %w", slug, s, err)
		}
	}
	for _, repo := range repos {
		path := EnvKVPath(slug, repo)
		_, err := baoExec(ctx, r, token, baoOrAbsent("bao kv metadata get -format=json "+shQuote(path)))
		if err == nil {
			continue
		}
		if exitCode(err) != baoAbsentExit {
			return fmt.Errorf("openbao env %s: read %s: %w", slug, path, err)
		}
		report(ctx, "creating openbao kv %s", path)
		// -cas=0 writes only a KV that does not exist: one created meanwhile is kept
		_, err = baoExec(ctx, r, token, "bao kv put -cas=0 "+shQuote(path)+" "+EnvKVPlaceholder+"="+slug)
		if err != nil && !strings.Contains(err.Error(), casMismatch) {
			return fmt.Errorf("openbao env %s: put %s: %w", slug, path, err)
		}
	}
	return nil
}

// casMismatch is what bao reports when -cas does not match the KV's version.
const casMismatch = "check-and-set parameter did not match"

// shQuote single-quotes s for a `sh -c` script.
func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// envBaoToken is the root token of an installed, initialized OpenBao, else
// the error that says to run zenify infra up --local.
func envBaoToken(ctx context.Context, r Runner) ([]byte, error) {
	ok, err := openBaoPodExists(ctx, r)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New(openBaoNotReady)
	}
	token, err := readRootToken(ctx, r)
	if errors.Is(err, errNoRootSecret) {
		return nil, errors.New(openBaoNotReady)
	}
	return token, err
}

// RemoveEnvBao deletes every KV under env/<slug>/ (all versions and
// metadata), then role and policy env-<slug>. Anything already gone is not
// an error (bao deletes are idempotent), nor is a cluster without OpenBao
// or with an OpenBao never initialized. An OpenBao that is only unreachable
// is one: its storage would hand the old values to the next env of that slug.
func RemoveEnvBao(ctx context.Context, r Runner, slug string) error {
	if err := ValidSlug(slug); err != nil {
		return fmt.Errorf("openbao env: %w", err)
	}
	ok, err := openBaoPodExists(ctx, r)
	if err != nil {
		return fmt.Errorf("openbao env %s: %w", slug, err)
	}
	if !ok {
		out, err := kubectl(ctx, r, nil, "-n", PlatformNamespace, "get", "statefulset", "openbao", "--ignore-not-found", "-o", "name")
		if err != nil {
			return fmt.Errorf("openbao env %s: get statefulset openbao: %w", slug, err)
		}
		if len(bytes.TrimSpace(out)) > 0 {
			return fmt.Errorf("openbao env %s: pod %s/%s is not there but openbao is installed; wait for it and rerun", slug, PlatformNamespace, OpenBaoPod)
		}
		report(ctx, "openbao not installed, nothing to remove for env %s", slug)
		return nil
	}
	token, err := readRootToken(ctx, r)
	if errors.Is(err, errNoRootSecret) {
		st, serr := readBaoStatus(ctx, r)
		if serr != nil {
			return fmt.Errorf("openbao env %s: %w", slug, serr)
		}
		if !st.Initialized {
			report(ctx, "openbao not initialized; nothing to clean for env %s", slug)
			return nil
		}
	}
	if err != nil {
		return fmt.Errorf("openbao env %s: %w", slug, err)
	}
	if err := removeKVTree(ctx, r, token, "env/"+slug+"/"); err != nil {
		return fmt.Errorf("openbao env %s: %w", slug, err)
	}
	name := EnvAppName(slug)
	for _, s := range []string{"bao delete auth/kubernetes/role/" + name, "bao policy delete " + name} {
		if _, err := baoExec(ctx, r, token, s); err != nil {
			return fmt.Errorf("openbao env %s: %s: %w", slug, s, err)
		}
	}
	return nil
}

// removeKVTree deletes every KV under folder (ending in "/"), descending into
// sub-folders: deleting a folder's own metadata would leave its children.
// A missing folder is not an error.
func removeKVTree(ctx context.Context, r Runner, token []byte, folder string) error {
	out, err := baoExec(ctx, r, token, baoOrAbsent("bao kv list "+shQuote(folder)))
	if exitCode(err) == baoAbsentExit {
		return nil
	}
	if err != nil {
		return fmt.Errorf("list %s: %w", folder, err)
	}
	for _, k := range kvListKeys(out) {
		if strings.HasSuffix(k, "/") {
			if err := removeKVTree(ctx, r, token, folder+k); err != nil {
				return err
			}
			continue
		}
		s := "bao kv metadata delete " + shQuote(folder+k)
		if _, err := baoExec(ctx, r, token, s); err != nil {
			return fmt.Errorf("%s: %w", s, err)
		}
	}
	return nil
}

// kvListKeys parses the table `bao kv list` prints: a "Keys" header, a
// dashed rule, then one key per line.
func kvListKeys(out []byte) []string {
	var keys []string
	rule := false
	for _, l := range strings.Split(string(out), "\n") {
		l = strings.TrimSpace(l)
		switch {
		case !rule:
			rule = strings.HasPrefix(l, "---")
		case l != "":
			keys = append(keys, l)
		}
	}
	return keys
}
