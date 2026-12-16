package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/infra"
)

// envKeyRe is a valid .env key.
var envKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// envVarsOpts are the flags shared by `zenify infra env` subcommands.
type envVarsOpts struct {
	local bool
	app   string
	slug  string
}

func (o *envVarsOpts) bind(cmd *cobra.Command) {
	cmd.Flags().BoolVar(&o.local, "local", false, "target the local k3s devbox (required)")
	cmd.Flags().StringVar(&o.app, "app", "", "repo whose .env keys to manage, e.g. <repo> (required)")
	cmd.Flags().StringVar(&o.slug, "slug", "", "env slug (default: the worktree the current directory is in)")
}

func (d infraDeps) envCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "env",
		Short: "Đặt, xoá, liệt kê biến .env của một repo trong OpenBao của env", //znf:allow-lang
		Args:  cobra.NoArgs,
	}
	cmd.AddCommand(d.envSetCmd(), d.envUnsetCmd(), d.envLsCmd())
	return cmd
}

func (d infraDeps) envSetCmd() *cobra.Command {
	var o envVarsOpts
	cmd := &cobra.Command{
		Use:   "set KEY=VALUE [KEY=VALUE...]",
		Short: "Ghi biến vào OpenBao rồi restart các Deployment của repo", //znf:allow-lang
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return d.runEnvSet(cmd.Context(), cmd.OutOrStdout(), o, args)
		},
	}
	o.bind(cmd)
	return cmd
}

func (d infraDeps) envUnsetCmd() *cobra.Command {
	var o envVarsOpts
	cmd := &cobra.Command{
		Use:   "unset KEY [KEY...]",
		Short: "Xoá biến khỏi OpenBao rồi restart các Deployment của repo", //znf:allow-lang
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return d.runEnvUnset(cmd.Context(), cmd.OutOrStdout(), o, args)
		},
	}
	o.bind(cmd)
	return cmd
}

func (d infraDeps) envLsCmd() *cobra.Command {
	var (
		o              envVarsOpts
		asJSON, reveal bool
	)
	cmd := &cobra.Command{
		Use:   "ls",
		Short: "Liệt kê biến trong OpenBao (giá trị ẩn trừ khi --reveal)", //znf:allow-lang
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return d.runEnvLs(cmd.Context(), cmd.OutOrStdout(), o, asJSON, reveal)
		},
	}
	o.bind(cmd)
	cmd.Flags().BoolVar(&asJSON, "json", false, `print {"slug","app","keys"} as JSON`)
	cmd.Flags().BoolVar(&reveal, "reveal", false, "print the values instead of ***")
	return cmd
}

// checkEnvKey rejects a key that is not a valid .env name or that the kit owns.
func checkEnvKey(k string) error {
	// unset given KEY=VALUE by mistake: the error must not echo the value
	if name, _, ok := strings.Cut(k, "="); ok {
		return exitcode.New(exitcode.BadArgs, fmt.Errorf("invalid key %q: expected KEY, not KEY=VALUE", name))
	}
	if !envKeyRe.MatchString(k) {
		return exitcode.New(exitcode.BadArgs, fmt.Errorf("invalid key %q: must match %s", k, envKeyRe))
	}
	if k == infra.EnvKVPlaceholder {
		return exitcode.New(exitcode.BadArgs, fmt.Errorf("key %s belongs to the kit", k))
	}
	return nil
}

// envVarsTarget checks --local and --app (a repo some openbaoEnv app of the
// workspace runs), then returns the env slug (--slug, else the worktree the
// current directory is in) and the workspace.
func (d infraDeps) envVarsTarget(o envVarsOpts) (string, infra.Workspace, error) {
	if err := requireLocal(o.local); err != nil {
		return "", infra.Workspace{}, err
	}
	if o.app == "" {
		return "", infra.Workspace{}, exitcode.New(exitcode.BadArgs, errors.New("--app is required"))
	}
	ws, ok, err := d.workspace()
	if err != nil {
		return "", infra.Workspace{}, failStep("workspace", err)
	}
	if !ok {
		return "", infra.Workspace{}, failStep("workspace", errors.New("no zenify workspace found (run zenify up first)"))
	}
	w, err := d.spec(ws)
	if err != nil {
		return "", infra.Workspace{}, failStep("workspace", err)
	}
	if !slices.Contains(infra.InjectedRepos(w), o.app) {
		return "", infra.Workspace{}, exitcode.New(exitcode.BadArgs, fmt.Errorf("repo %s has no app with openbaoEnv in infra.json", o.app))
	}
	slug := o.slug
	if slug == "" {
		if slug, ok, err = d.cwdWorktreeSlug(ws); err != nil {
			return "", infra.Workspace{}, err
		}
		if !ok {
			return "", infra.Workspace{}, exitcode.New(exitcode.BadArgs, errors.New("not in a worktree: pass --slug"))
		}
	}
	if err := infra.ValidSlug(slug); err != nil {
		return "", infra.Workspace{}, exitcode.New(exitcode.BadArgs, err)
	}
	return slug, w, nil
}

// repoDeployments lists the Deployments of repo app in env slug.
func (d infraDeps) repoDeployments(ctx context.Context, w infra.Workspace, slug, app string) ([]string, error) {
	deps, err := infra.RepoDeployments(ctx, d.runner, w, slug, app)
	if err != nil {
		return nil, failStep("deployments", err)
	}
	return deps, nil
}

func (d infraDeps) restart(ctx context.Context, out io.Writer, slug, app string, deps []string) error {
	fmt.Fprintf(out, "restarting %s in %s\n", strings.Join(deps, ", "), infra.EnvNamespace(slug))
	if err := infra.RestartDeployments(ctx, d.runner, slug, deps); err != nil {
		return failStep("rollout", fmt.Errorf("the values are already written to openbao %s, only the restart is pending (kubectl --kubeconfig %s -n %s rollout restart deploy %s): %w",
			infra.EnvKVPath(slug, app), infra.K3sKubeconfig, infra.EnvNamespace(slug), strings.Join(deps, " "), err))
	}
	fmt.Fprintln(out, "rolled out")
	return nil
}

func (d infraDeps) runEnvSet(ctx context.Context, out io.Writer, o envVarsOpts, args []string) error {
	vals := map[string]string{}
	var keys []string
	for i, a := range args {
		k, v, ok := strings.Cut(a, "=")
		if !ok {
			return exitcode.New(exitcode.BadArgs, fmt.Errorf("argument %d: expected KEY=VALUE", i+1))
		}
		if err := checkEnvKey(k); err != nil {
			return err
		}
		// the injector renders one KEY=value line per key
		if strings.ContainsAny(v, "\r\n") {
			return exitcode.New(exitcode.BadArgs, fmt.Errorf("%s: the value contains a newline", k))
		}
		// the .env line is KEY='value': these are what dotenv would still change
		if v != strings.TrimSpace(v) || (strings.Contains(v, "'") && strings.Contains(v, "#")) {
			return exitcode.New(exitcode.BadArgs, fmt.Errorf("%s: dotenv cannot read back a value with outer spaces, or with both ' and #", k))
		}
		if _, dup := vals[k]; !dup {
			keys = append(keys, k)
		}
		vals[k] = v
	}
	slug, w, err := d.envVarsTarget(o)
	if err != nil {
		return err
	}
	deps, err := d.repoDeployments(ctx, w, slug, o.app)
	if err != nil {
		return err
	}
	var owned []string
	for _, dep := range deps {
		names, err := infra.DeploymentEnvNames(ctx, d.runner, slug, dep)
		if err != nil {
			return failStep("deployments", err)
		}
		for _, k := range keys {
			if slices.Contains(names, k) {
				owned = append(owned, k+" (deployment "+dep+")")
			}
		}
	}
	if len(owned) > 0 {
		return exitcode.New(exitcode.BadArgs, fmt.Errorf("set by the chart, not openbao: %s; change it in envs/local/%s.yaml of the helm repo",
			strings.Join(owned, ", "), o.app))
	}
	if err := infra.PatchEnvKV(ctx, d.runner, slug, o.app, vals); err != nil {
		return failStep("kv", err)
	}
	fmt.Fprintf(out, "set %s in openbao %s\n", strings.Join(keys, ", "), infra.EnvKVPath(slug, o.app))
	return d.restart(ctx, out, slug, o.app, deps)
}

func (d infraDeps) runEnvUnset(ctx context.Context, out io.Writer, o envVarsOpts, keys []string) error {
	for _, k := range keys {
		if err := checkEnvKey(k); err != nil {
			return err
		}
	}
	slug, w, err := d.envVarsTarget(o)
	if err != nil {
		return err
	}
	removed, err := infra.UnsetEnvKV(ctx, d.runner, slug, o.app, keys)
	if err != nil {
		return failStep("kv", err)
	}
	path := infra.EnvKVPath(slug, o.app)
	for _, k := range keys {
		if !slices.Contains(removed, k) {
			fmt.Fprintf(out, "%s is not set in openbao %s\n", k, path)
		}
	}
	if len(removed) == 0 {
		return nil
	}
	fmt.Fprintf(out, "unset %s in openbao %s\n", strings.Join(removed, ", "), path)
	deps, err := infra.RepoDeployments(ctx, d.runner, w, slug, o.app)
	if errors.Is(err, infra.ErrNoDeployments) {
		fmt.Fprintf(out, "restart skipped: %v\n", err)
		return nil
	}
	if err != nil {
		return failStep("deployments", err)
	}
	return d.restart(ctx, out, slug, o.app, deps)
}

func (d infraDeps) runEnvLs(ctx context.Context, out io.Writer, o envVarsOpts, asJSON, reveal bool) error {
	slug, _, err := d.envVarsTarget(o)
	if err != nil {
		return err
	}
	data, err := infra.ReadEnvKV(ctx, d.runner, slug, o.app)
	if err != nil {
		return failStep("kv", err)
	}
	delete(data, infra.EnvKVPlaceholder)
	shown := make(map[string]string, len(data))
	for k, v := range data {
		if !reveal {
			v = "***"
		}
		shown[k] = v
	}
	if asJSON {
		b, err := json.MarshalIndent(map[string]any{"slug": slug, "app": o.app, "keys": shown}, "", "  ")
		if err != nil {
			return failStep("report", err)
		}
		fmt.Fprintln(out, string(b))
		return nil
	}
	keys := make([]string, 0, len(shown))
	for k := range shown {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(out, "%s=%s\n", k, shown[k])
	}
	return nil
}
