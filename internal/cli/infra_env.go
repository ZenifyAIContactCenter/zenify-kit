package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/infra"
)

// deployOpts are the flags of `zenify infra deploy`.
type deployOpts struct {
	slug, profile, chartRef      string
	refreshBase, asJSON, verbose bool
}

// deployReport is the one JSON object `deploy --json` prints.
type deployReport struct {
	Slug      string                 `json:"slug"`
	Namespace string                 `json:"namespace"`
	Profile   string                 `json:"profile"`
	URLs      map[string]string      `json:"urls"`
	Images    map[string]deployImage `json:"images"`
	Login     deployLogin            `json:"login"`
	Status    string                 `json:"status"`
	Error     string                 `json:"error,omitempty"`
}

// deployImage is the tag a repo runs in the env and where it comes from.
type deployImage struct {
	Tag    string `json:"tag"`
	Source string `json:"source"`
}

// deployLogin is the seed login of the env (the password is shown by show).
type deployLogin struct {
	Email  string `json:"email"`
	Domain string `json:"domain"`
}

func (d infraDeps) deployCmd() *cobra.Command {
	var (
		local bool
		o     deployOpts
	)
	cmd := &cobra.Command{
		Use:   "deploy",
		Short: "Deploy worktree hiện tại lên env riêng (env-<slug>)", //znf:allow-lang
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := requireLocal(local); err != nil {
				return err
			}
			return d.runDeploy(cmd.Context(), cmd.OutOrStdout(), cmd.ErrOrStderr(), o)
		},
	}
	cmd.Flags().BoolVar(&local, "local", false, "target the local k3s devbox (required)")
	cmd.Flags().StringVar(&o.slug, "slug", "", "env slug (default: the worktree the current directory is in)")
	cmd.Flags().StringVar(&o.profile, "profile", "", "app set: core or full (default: the env's saved profile, else core)")
	cmd.Flags().BoolVar(&o.refreshBase, "refresh-base", false, "rebuild repos without a worktree from their latest base ref instead of reusing deployed tags")
	cmd.Flags().StringVar(&o.chartRef, "chart-ref", "", "helm repo ref for the env chart (default: config, else the deployed platform's, else main)")
	cmd.Flags().BoolVar(&o.asJSON, "json", false, "print one JSON report on stdout (steps go to stderr)")
	cmd.Flags().BoolVar(&o.verbose, "verbose", false, "print every build log line (always saved to the run log)")
	return cmd
}

// runDeploy runs deploy; with --json the steps and text go to errW and stdout
// gets exactly one deployReport, also when the deploy fails.
func (d infraDeps) runDeploy(ctx context.Context, out, errW io.Writer, o deployOpts) error {
	rep := deployReport{Status: "ready"}
	text := out
	if o.asJSON {
		text = errW
	}
	err := d.deploy(ctx, text, errW, o, &rep)
	if !o.asJSON {
		return err
	}
	if err != nil {
		rep.Status, rep.Error = "failed", err.Error()
	}
	b, merr := json.MarshalIndent(rep, "", "  ")
	if merr != nil {
		return errors.Join(err, failStep("report", merr))
	}
	fmt.Fprintln(out, string(b))
	return err
}

// deploySlug is --slug, else the slug of the worktree the current directory is in.
func (d infraDeps) deploySlug(ws, flagSlug string) (string, error) {
	slug := flagSlug
	if slug == "" {
		cwd, err := d.cwd()
		if err != nil {
			return "", failStep("slug", fmt.Errorf("current directory: %w", err))
		}
		if cwd, err = filepath.EvalSymlinks(cwd); err != nil {
			return "", failStep("slug", err)
		}
		if ws, err = filepath.EvalSymlinks(ws); err != nil {
			return "", failStep("slug", err)
		}
		var ok bool
		if slug, ok = infra.WorktreeSlug(ws, cwd); !ok {
			return "", exitcode.New(exitcode.BadArgs, errors.New("not in a worktree: pass --slug"))
		}
	}
	if err := infra.ValidSlug(slug); err != nil {
		return "", exitcode.New(exitcode.BadArgs, err)
	}
	if slug == infra.BaseSlug {
		return "", exitcode.New(exitcode.BadArgs, errors.New("env base is rebuilt by zenify infra up --local"))
	}
	return slug, nil
}

// deployResume is the command that reruns this deploy.
func deployResume(slug string, o deployOpts) string {
	cmd := "zenify infra deploy --local --slug " + shellQuote(slug)
	if o.profile != "" {
		cmd += " --profile " + shellQuote(o.profile)
	}
	if o.chartRef != "" {
		cmd += " --chart-ref " + shellQuote(o.chartRef)
	}
	if o.refreshBase {
		cmd += " --refresh-base"
	}
	return cmd
}

// deploy builds the images of env slug (worktree repos from the worktree, the
// rest reused or built from base) and applies the env. Any failed image stops
// it before anything is applied. It never writes state.json or touches env base.
func (d infraDeps) deploy(ctx context.Context, out, errW io.Writer, o deployOpts, rep *deployReport) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, stopSignals := signal.NotifyContext(ctx, os.Interrupt)
	defer stopSignals()
	home, cfg, err := d.loadConfig()
	if err != nil {
		return failStep("config", err)
	}
	ws, ok, err := d.workspace()
	if err != nil {
		return failStep("workspace", err)
	}
	if !ok {
		return failStep("workspace", errors.New("no zenify workspace found (run zenify up first)"))
	}
	w, err := d.spec(ws)
	if err != nil {
		return failStep("workspace", err)
	}
	slug, err := d.deploySlug(ws, o.slug)
	if err != nil {
		return err
	}
	rep.Slug, rep.Namespace = slug, infra.EnvNamespace(slug)
	if o.profile != "" && !infra.ValidProfile(o.profile) {
		return exitcode.New(exitcode.BadArgs, fmt.Errorf("--profile %q: want %s or %s", o.profile, infra.ProfileCore, infra.ProfileFull))
	}
	st, err := infra.LoadState(home)
	if err != nil {
		return failStep("state", err)
	}
	if st == nil {
		return failStep("state", errors.New("no local infra on this machine: run zenify infra up --local first"))
	}
	ctx = infra.WithGhTokenCache(ctx)
	logFile, logPath, err := openRunLog(home, "deploy")
	if err != nil {
		return failStep("log", err)
	}
	defer func() {
		if cerr := logFile.Close(); cerr != nil {
			fmt.Fprintf(errW, "warning: close run log: %v\n", cerr)
		}
	}()
	steps := []string{"target", "env", "scan", "ca", "env-ca", "env-phase-1", "env-phase-2"}
	v := newStepView(out, "zenify infra deploy", deployResume(slug, o), steps, o.verbose, logFile, logPath)

	var unlock func() error
	defer func() {
		if unlock == nil {
			return
		}
		if uerr := unlock(); uerr != nil {
			fmt.Fprintf(errW, "warning: release infra lock: %v\n", uerr)
		}
	}()
	var tg infraTarget
	if err := v.run(ctx, "target", func(ctx context.Context) (stepOutcome, error) {
		var err error
		if tg, err = d.resolveTarget(ctx, home, cfg, o.chartRef); err != nil {
			return stepOutcome{}, err
		}
		if unlock, err = d.lock(home); err != nil {
			return stepOutcome{}, fmt.Errorf("lock: %w", err)
		}
		return stepOutcome{detail: fmt.Sprintf("domain %s (%s), chart ref %s (%s)", tg.domain, tg.domainFrom, tg.chartRef, tg.refFrom)}, nil
	}); err != nil {
		return err
	}
	r := d.runner

	var meta infra.EnvMeta
	var profileErr error
	profile := o.profile
	if err := v.run(ctx, "env", func(ctx context.Context) (stepOutcome, error) {
		var err error
		if meta, err = d.envMeta(ctx, r, slug); err != nil {
			return stepOutcome{}, err
		}
		state := "exists"
		if !meta.Exists {
			state = "new"
			apps, err := d.envApps(ctx, r)
			if err != nil {
				return stepOutcome{}, err
			}
			if n := infra.CountEnvs(apps); n >= cfg.MaxEnvs {
				var envs []string
				for _, a := range apps {
					if strings.HasPrefix(a, "env-") && a != infra.EnvAppName(infra.BaseSlug) {
						envs = append(envs, strings.TrimPrefix(a, "env-"))
					}
				}
				return stepOutcome{}, fmt.Errorf("%d env(s) already run, maxEnvs is %d (%s): remove one, or raise the limit with zenify infra config --local --max-envs <n>",
					n, cfg.MaxEnvs, strings.Join(envs, ", "))
			}
		}
		if profile == "" {
			profile = meta.Profile
		}
		if profile == "" {
			profile = infra.ProfileCore
		}
		if !infra.ValidProfile(profile) {
			profileErr = fmt.Errorf("env %s: saved profile %q is not %s or %s; pass --profile", slug, profile, infra.ProfileCore, infra.ProfileFull)
			return stepOutcome{}, profileErr
		}
		return stepOutcome{detail: fmt.Sprintf("%s, profile %s", state, profile)}, nil
	}); err != nil {
		if profileErr != nil {
			return exitcode.New(exitcode.BadArgs, profileErr)
		}
		return err
	}
	rep.Profile = profile
	w = w.ForProfile(profile)

	var picks []infra.ImagePick
	if err := v.run(ctx, "scan", func(ctx context.Context) (stepOutcome, error) {
		ts, err := d.scanTargets(ctx, r, w, ws, tg.domain, slug, nil)
		if err != nil {
			return stepOutcome{}, err
		}
		if err := checkAppRepos(w, ts); err != nil {
			return stepOutcome{}, err
		}
		bts, err := d.scanTargets(ctx, r, w, ws, tg.domain, infra.BaseSlug, nil)
		if err != nil {
			return stepOutcome{}, err
		}
		wts, err := infra.WorktreeRepos(ws, slug)
		if err != nil {
			return stepOutcome{}, err
		}
		envTags := map[string]string{}
		if meta.Exists {
			tags, err := d.deployedTags(ctx, r, w, slug)
			if err != nil {
				return stepOutcome{}, err
			}
			envTags = repoTags(w, tags)
		}
		tags, err := d.deployedTags(ctx, r, w, infra.BaseSlug)
		if err != nil {
			return stepOutcome{}, err
		}
		picks, err = infra.PickImages(infra.PickInput{Targets: ts, BaseTargets: bts, Worktrees: wts,
			EnvTags: envTags, BaseTags: repoTags(w, tags), Refresh: o.refreshBase})
		if err != nil {
			return stepOutcome{}, err
		}
		return stepOutcome{detail: fmt.Sprintf("%d image(s), %d worktree repo(s)", len(picks), len(wts))}, nil
	}); err != nil {
		return err
	}

	names := make([]string, len(picks))
	for i, p := range picks {
		names[i] = "build " + p.Target.Image
	}
	v.addSteps("ca", names)
	images := map[string]string{}
	for i, p := range picks {
		if err := v.run(ctx, names[i], func(ctx context.Context) (stepOutcome, error) {
			if !p.Build {
				images[p.Repo] = p.Tag
				return stepOutcome{detail: fmt.Sprintf("%s reused (%s)", p.Tag, p.Source), skipped: true}, nil
			}
			var res infra.BuildResult
			var err error
			if p.Source == infra.SourceWorktree {
				res, err = d.buildWorktree(ctx, d.builder, ws, p.Target, p.Dir)
			} else {
				res, err = d.build(ctx, d.builder, ws, p.Target, nil)
			}
			if err != nil {
				v.logf("%s: %v", names[i], err)
				return stepOutcome{}, errors.New(buildReason(err))
			}
			images[p.Repo] = res.Tag
			if !res.Built {
				return stepOutcome{detail: fmt.Sprintf("%s unchanged (%s, tag exists)", res.Tag, p.Source), skipped: true}, nil
			}
			return stepOutcome{detail: fmt.Sprintf("%s built (%s)", res.Tag, p.Source)}, nil
		}); err != nil {
			return exitcode.New(exitcode.Fail, fmt.Errorf("%w; nothing was applied", err))
		}
	}

	var pem []byte
	if err := v.run(ctx, "ca", func(ctx context.Context) (stepOutcome, error) {
		var err error
		pem, err = d.fetchCA(ctx, r)
		return stepOutcome{detail: "fetched"}, err
	}); err != nil {
		return err
	}
	if _, err := d.applyEnv(ctx, v, w, slug, tg.domain, tg.chartRef, profile, images, nil, nil, pem, meta.ConfigRev); err != nil {
		return err
	}
	v.close("ready")

	rep.Images = map[string]deployImage{}
	for _, p := range picks {
		rep.Images[p.Repo] = deployImage{Tag: images[p.Repo], Source: string(p.Source)}
	}
	rep.URLs = map[string]string{}
	for _, a := range w.EnvApps {
		if a.Svc != "" {
			rep.URLs[a.Key] = "https://" + infra.Host(a.Svc, slug, tg.domain)
		}
	}
	rep.Login = deployLogin{Email: w.Seed.Accounts[0].Email, Domain: w.Seed.Tenant}
	fmt.Fprintf(out, "\nready: %s\n", strings.Join(infra.EnvURLs(w, slug, tg.domain), " "))
	pw := w.Seed.Password
	if pw == "" {
		pw = w.Seed.PasswordHint
	}
	fmt.Fprintf(out, "seed login: email %s, domain %s, password %s\n", rep.Login.Email, rep.Login.Domain, pw)
	return nil
}

// repoTags turns DeployedTags' app key → tag into repo → tag.
func repoTags(w infra.Workspace, tags map[string]string) map[string]string {
	out := map[string]string{}
	for _, a := range w.AllApps() {
		if t, ok := tags[a.Key]; ok && a.Repo != "" {
			out[a.Repo] = t
		}
	}
	return out
}
