package infra

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
)

// EnvKVPlaceholder is the key EnsureEnvBao writes into every env KV; it
// belongs to the kit, not to the app.
const EnvKVPlaceholder = "ZNF_ENV"

// EnvKVPath is the OpenBao KV path of repo's .env keys in env slug.
func EnvKVPath(slug, repo string) string { return "env/" + slug + "/" + repo }

// envKVMissing is the error for an env whose KV was never created.
func envKVMissing(slug, repo string) error {
	return fmt.Errorf("openbao kv %s does not exist: deploy env %s first (zenify infra deploy --local, or zenify infra up --local for base)",
		EnvKVPath(slug, repo), slug)
}

// readEnvKV reads the data of KV path; ok is false when the KV does not exist.
// Errors never quote the output: it holds the values.
func readEnvKV(ctx context.Context, r Runner, token []byte, path string) (map[string]string, bool, error) {
	out, err := baoExec(ctx, r, token, baoOrAbsent("bao kv get -format=json -field=data "+shQuote(path)))
	if exitCode(err) == baoAbsentExit {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("openbao: read %s: %w", path, err)
	}
	var data map[string]string
	if err := json.Unmarshal(out, &data); err != nil {
		return nil, false, fmt.Errorf("openbao: read %s: output is not a JSON map of strings", path)
	}
	return data, true, nil
}

// ReadEnvKV returns the keys and values of KV env/<slug>/<repo>.
func ReadEnvKV(ctx context.Context, r Runner, slug, repo string) (map[string]string, error) {
	token, err := envBaoToken(ctx, r)
	if err != nil {
		return nil, err
	}
	data, ok, err := readEnvKV(ctx, r, token, EnvKVPath(slug, repo))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, envKVMissing(slug, repo)
	}
	return data, nil
}

// PatchEnvKV writes vals into KV env/<slug>/<repo> with `bao kv patch`, so
// keys not in vals stay. The values go on stdin as JSON, never in argv.
func PatchEnvKV(ctx context.Context, r Runner, slug, repo string, vals map[string]string) error {
	token, err := envBaoToken(ctx, r)
	if err != nil {
		return err
	}
	path := EnvKVPath(slug, repo)
	if _, err := baoExec(ctx, r, token, baoOrAbsent("bao kv metadata get -format=json "+shQuote(path))); err != nil {
		if exitCode(err) == baoAbsentExit {
			return envKVMissing(slug, repo)
		}
		return fmt.Errorf("openbao: read %s: %w", path, err)
	}
	b, err := json.Marshal(vals)
	if err != nil {
		return fmt.Errorf("openbao: encode values: %w", err)
	}
	if _, err := baoExecInput(ctx, r, token, b, "bao kv patch "+shQuote(path)+" - >/dev/null"); err != nil {
		return fmt.Errorf("openbao: patch %s: %w", path, err)
	}
	return nil
}

// UnsetEnvKV removes keys from KV env/<slug>/<repo> with a merge patch (null
// deletes a key), so a key set at the same time is never written over. It
// returns the keys it removed; keys not in the KV are not an error, and when
// none is there nothing is written.
func UnsetEnvKV(ctx context.Context, r Runner, slug, repo string, keys []string) ([]string, error) {
	token, err := envBaoToken(ctx, r)
	if err != nil {
		return nil, err
	}
	path := EnvKVPath(slug, repo)
	data, ok, err := readEnvKV(ctx, r, token, path)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, envKVMissing(slug, repo)
	}
	var removed []string
	patch := map[string]any{}
	for _, k := range keys {
		if _, has := data[k]; has && !slices.Contains(removed, k) {
			patch[k] = nil
			removed = append(removed, k)
		}
	}
	if len(removed) == 0 {
		return nil, nil
	}
	b, err := json.Marshal(patch)
	if err != nil {
		return nil, fmt.Errorf("openbao: encode keys: %w", err)
	}
	if _, err := baoExecInput(ctx, r, token, b, "bao kv patch "+shQuote(path)+" - >/dev/null"); err != nil {
		return nil, fmt.Errorf("openbao: patch %s: %w", path, err)
	}
	return removed, nil
}

// ErrNoDeployments is RepoDeployments' error for an env that runs no
// Deployment of the repo (not deployed yet, or its app is not in the profile).
var ErrNoDeployments = errors.New("no deployment")

// RepoDeployments lists the Deployments (namespace env-<slug>) that ArgoCD
// manages for every child Application of env slug whose openbaoEnv app runs
// repo. An app with no Application (not in the env's profile) adds nothing.
func RepoDeployments(ctx context.Context, r Runner, w Workspace, slug, repo string) ([]string, error) {
	ns := EnvNamespace(slug)
	var out []string
	for _, a := range w.EnvApps {
		if a.Repo != repo || !a.OpenbaoEnv {
			continue
		}
		name := ChildAppName(a.Key, slug)
		b, err := kubectl(ctx, r, nil, "-n", argoNS, "get", "application", name, "--ignore-not-found", "-o", "json")
		if err != nil {
			return nil, fmt.Errorf("read application %s: %w", name, err)
		}
		if len(bytes.TrimSpace(b)) == 0 {
			continue
		}
		var app struct {
			Status struct {
				Resources []struct {
					Kind      string `json:"kind"`
					Namespace string `json:"namespace"`
					Name      string `json:"name"`
				} `json:"resources"`
			} `json:"status"`
		}
		if err := json.Unmarshal(b, &app); err != nil {
			return nil, fmt.Errorf("parse application %s: %w", name, err)
		}
		for _, res := range app.Status.Resources {
			if res.Kind == "Deployment" && res.Namespace == ns {
				out = append(out, res.Name)
			}
		}
	}
	if len(out) == 0 {
		hint := "zenify infra deploy --local --slug " + slug
		if slug == BaseSlug {
			hint = "zenify infra up --local"
		}
		return nil, fmt.Errorf("%w: env %s runs no Deployment of %s; deploy it with %s", ErrNoDeployments, slug, repo, hint)
	}
	return out, nil
}

// DeploymentEnvNames lists the env names of every container of Deployment
// name in env slug.
func DeploymentEnvNames(ctx context.Context, r Runner, slug, name string) ([]string, error) {
	b, err := kubectl(ctx, r, nil, "-n", EnvNamespace(slug), "get", "deploy", name, "-o", "json")
	if err != nil {
		return nil, fmt.Errorf("read deployment %s: %w", name, err)
	}
	var d struct {
		Spec struct {
			Template struct {
				Spec struct {
					Containers []struct {
						Env []struct {
							Name string `json:"name"`
						} `json:"env"`
					} `json:"containers"`
				} `json:"spec"`
			} `json:"template"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, fmt.Errorf("parse deployment %s: %w", name, err)
	}
	var names []string
	for _, c := range d.Spec.Template.Spec.Containers {
		for _, e := range c.Env {
			names = append(names, e.Name)
		}
	}
	return names, nil
}

// rolloutWait bounds the wait for all rollouts of one RestartDeployments.
const rolloutWait = 5 * time.Minute

// RestartDeployments restarts every Deployment in names (env slug), then
// waits for their rollouts, all within one 5-minute deadline.
func RestartDeployments(ctx context.Context, r Runner, slug string, names []string) error {
	ns := EnvNamespace(slug)
	for _, n := range names {
		if _, err := kubectl(ctx, r, nil, "-n", ns, "rollout", "restart", "deploy/"+n); err != nil {
			return fmt.Errorf("restart deployment %s: %w", n, err)
		}
	}
	wctx, cancel := context.WithTimeout(ctx, rolloutWait)
	defer cancel()
	for _, n := range names {
		if _, err := kubectl(wctx, r, nil, "-n", ns, "rollout", "status", "deploy/"+n, "--timeout=5m"); err != nil {
			if werr := wctx.Err(); errors.Is(werr, context.DeadlineExceeded) {
				err = errors.Join(err, fmt.Errorf("rollouts not done within %s: %w", rolloutWait, werr))
			}
			return fmt.Errorf("rollout deployment %s: %w", n, err)
		}
	}
	return nil
}
