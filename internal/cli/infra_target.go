package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/infra"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/manifest"
)

// targetResult tells znf:run where to verify: the local env or a host dev server.
type targetResult struct {
	Use    string `json:"use"`
	Reason string `json:"reason,omitempty"`
	Domain string `json:"domain,omitempty"`
	Slug   string `json:"slug,omitempty"`
}

func (d infraDeps) targetCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "target",
		Short: "Chọn nơi agent verify: env local hay dev server trên host", //znf:allow-lang
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			return d.runTarget(ctx, cmd.OutOrStdout(), asJSON)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return cmd
}

// runTarget checks, in order, autonomous mode, feature infra, the local state
// and the platform health, and stops at the first that decides. An unhealthy
// platform is an error, never a fallback to the host.
func (d infraDeps) runTarget(ctx context.Context, out io.Writer, asJSON bool) error {
	res, err := d.decideTarget(ctx)
	if err != nil {
		return err
	}
	if asJSON {
		b, err := json.Marshal(res)
		if err != nil {
			return failStep("target", err)
		}
		fmt.Fprintln(out, string(b))
		return nil
	}
	if res.Use == "host" {
		fmt.Fprintf(out, "host (%s)\n", res.Reason)
		return nil
	}
	line := "infra " + res.Domain
	if res.Slug != "" {
		line += " " + res.Slug
	}
	fmt.Fprintln(out, line)
	return nil
}

// targetStatusTimeout bounds the platform probe: znf:run calls target before
// every verification, so a hung cluster API must fail it rather than hang it.
var targetStatusTimeout = 20 * time.Second

func (d infraDeps) decideTarget(ctx context.Context) (targetResult, error) {
	if d.getenv("ZNF_AUTONOMOUS") == "1" {
		return targetResult{Use: "host", Reason: "autonomous"}, nil
	}
	ws, ok, err := d.workspace()
	if err != nil {
		return targetResult{}, failStep("workspace", err)
	}
	if !ok {
		// No workspace means no overlay, so the feature cannot be on.
		return targetResult{Use: "host", Reason: "feature off"}, nil
	}
	features, err := manifest.ReadFeatures(filepath.Join(ws, ".zenify-overlay.yaml"))
	if err != nil {
		return targetResult{}, failStep("feature", err)
	}
	if !features["infra"] {
		return targetResult{Use: "host", Reason: "feature off"}, nil
	}
	home, err := d.home()
	if err != nil {
		return targetResult{}, failStep("state", fmt.Errorf("home dir: %w", err))
	}
	st, err := infra.LoadState(home)
	if err != nil {
		return targetResult{}, failStep("state", err)
	}
	if st == nil {
		return targetResult{Use: "host", Reason: "no local infra on this machine"}, nil
	}
	w, err := d.spec(ws)
	if err != nil {
		return targetResult{}, failStep("workspace", err)
	}
	profile, err := savedProfile(st)
	if err != nil {
		return targetResult{}, err
	}
	sctx, cancel := context.WithTimeout(ctx, targetStatusTimeout)
	defer cancel()
	rep, err := d.status(sctx, d.runner, w.ForProfile(profile), home, st.Domain)
	if err != nil {
		return targetResult{}, unhealthy(err.Error())
	}
	if bad := unhealthyParts(rep); len(bad) > 0 {
		return targetResult{}, unhealthy(strings.Join(bad, ", "))
	}
	slug, _, err := d.cwdWorktreeSlug(ws)
	if err != nil {
		return targetResult{}, err
	}
	return targetResult{Use: "infra", Domain: st.Domain, Slug: slug}, nil
}

// unhealthyParts names each status component that is not ready, as name=value.
func unhealthyParts(rep infra.Report) []string {
	var bad []string
	if rep.K3s == infra.NotInstalled {
		bad = append(bad, "k3s="+rep.K3s)
	}
	if rep.ArgoCD == infra.NotInstalled {
		bad = append(bad, "argocd="+rep.ArgoCD)
	}
	if rep.Platform.Sync != "Synced" || rep.Platform.Health != "Healthy" {
		bad = append(bad, fmt.Sprintf("platform=%s/%s", rep.Platform.Sync, rep.Platform.Health))
	}
	if !rep.DNS.Resolves {
		bad = append(bad, fmt.Sprintf("dns=%s does not resolve", rep.DNS.Host))
	}
	return bad
}

func unhealthy(detail string) error {
	return exitcode.New(exitcode.Fail, errors.New("local infra unhealthy: "+detail+"; run /znf:doctor --infra"))
}
