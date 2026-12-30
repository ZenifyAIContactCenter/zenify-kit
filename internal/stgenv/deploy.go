package stgenv

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/manifest"
)

// instanceLabel identifies an app's Deployments; their names differ from the
// app name.
const instanceLabel = "app.kubernetes.io/instance"

func appSelector(ob manifest.OpenBao, app string) string {
	return instanceLabel + "=" + app + ob.InstanceSuffix
}

// Deployments returns the names of the Deployments of app. None found is an
// error naming the apps that do exist.
func Deployments(ctx context.Context, k Kube, ob manifest.OpenBao, app string) ([]string, error) {
	out, err := k.Run(ctx, nil, "get", "deploy", "-n", ob.AppNamespace, "-l", appSelector(ob, app),
		"-o", `jsonpath={range .items[*]}{.metadata.name}{"\n"}{end}`)
	if err != nil {
		return nil, err
	}
	if names := strings.Fields(string(out)); len(names) > 0 {
		return names, nil
	}
	apps, err := Apps(ctx, k, ob)
	if err != nil {
		return nil, fmt.Errorf("no Deployment for app %q in namespace %s, and listing apps failed: %w", app, ob.AppNamespace, err)
	}
	if len(apps) == 0 {
		apps = []string{"none"}
	}
	return nil, exitcode.New(exitcode.BadArgs, fmt.Errorf("no Deployment for app %q in namespace %s; available apps: %s",
		app, ob.AppNamespace, strings.Join(apps, ", ")))
}

// Apps returns the sorted app names found on the Deployments of the app
// namespace.
func Apps(ctx context.Context, k Kube, ob manifest.OpenBao) ([]string, error) {
	out, err := k.Run(ctx, nil, "get", "deploy", "-n", ob.AppNamespace, "-o", "json")
	if err != nil {
		return nil, err
	}
	var list struct {
		Items []struct {
			Metadata struct {
				Labels map[string]string `json:"labels"`
			} `json:"metadata"`
		} `json:"items"`
	}
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, exitcode.New(exitcode.Fail, fmt.Errorf("decode Deployment list: %w", err))
	}
	var apps []string
	for _, item := range list.Items {
		v := item.Metadata.Labels[instanceLabel]
		if app, ok := strings.CutSuffix(v, ob.InstanceSuffix); ok && app != "" {
			apps = append(apps, app)
		}
	}
	slices.Sort(apps)
	return slices.Compact(apps), nil
}

// RolloutResult is the outcome of restarting one Deployment.
type RolloutResult struct {
	Name string
	Err  error
}

// Restart restarts every named Deployment, then waits up to timeout for each
// rollout in turn. A failure is recorded on its result and the rest continue.
func Restart(ctx context.Context, k Kube, ob manifest.OpenBao, names []string, timeout time.Duration) []RolloutResult {
	results := make([]RolloutResult, len(names))
	for i, n := range names {
		results[i].Name = n
		_, results[i].Err = k.Run(ctx, nil, "rollout", "restart", "deploy/"+n, "-n", ob.AppNamespace)
	}
	for i, n := range names {
		if results[i].Err != nil {
			continue
		}
		_, results[i].Err = k.Run(ctx, nil, "rollout", "status", "deploy/"+n, "-n", ob.AppNamespace, "--timeout", timeout.String())
	}
	return results
}

// LogsArgs builds the kubectl arguments tailing every pod of app; run them
// through Kube so the kubeconfig is prefixed.
func LogsArgs(ob manifest.OpenBao, app string, follow bool) []string {
	args := []string{"logs", "-n", ob.AppNamespace, "-l", appSelector(ob, app), "--all-containers", "--prefix", "--tail=200"}
	if follow {
		args = append(args, "-f", "--max-log-requests=50")
	}
	return args
}
