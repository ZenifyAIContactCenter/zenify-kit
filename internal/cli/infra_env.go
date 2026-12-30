package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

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
	// Tree is the worktree fingerprint of each repo whose image comes from its worktree.
	Tree   map[string]string `json:"tree"`
	Login  deployLogin       `json:"login"`
	Status string            `json:"status"`
	Error  string            `json:"error,omitempty"`
	// AccountsFile is the per-role E2E accounts file (ZNF_E2E_ACCOUNTS_FILE format).
	AccountsFile string `json:"accountsFile,omitempty"`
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
	cmd.Flags().BoolVar(&o.refreshBase, "refresh-base", false, "drop this env's kept tags: repos without a worktree take env base's current tag again, slug-dependent images are rebuilt from origin/<baseRef>")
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

// cwdWorktreeSlug is the slug of the worktree the current directory is in.
func (d infraDeps) cwdWorktreeSlug(ws string) (string, bool, error) {
	cwd, err := d.cwd()
	if err != nil {
		return "", false, failStep("slug", fmt.Errorf("current directory: %w", err))
	}
	if cwd, err = filepath.EvalSymlinks(cwd); err != nil {
		return "", false, failStep("slug", err)
	}
	if ws, err = filepath.EvalSymlinks(ws); err != nil {
		return "", false, failStep("slug", err)
	}
	slug, ok := infra.WorktreeSlug(ws, cwd)
	return slug, ok, nil
}

// deploySlug is --slug, else the slug of the worktree the current directory is in.
func (d infraDeps) deploySlug(ws, flagSlug string) (string, error) {
	slug := flagSlug
	if slug == "" {
		var ok bool
		var err error
		if slug, ok, err = d.cwdWorktreeSlug(ws); err != nil {
			return "", err
		}
		if !ok {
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
	// SIGTERM (timeout, a killed agent) cancels too, so build temp dirs are removed
	ctx, stopSignals := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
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
	steps := []string{"target", "env", "scan", "ca", "env-ca", "env-openbao", "env-phase-1", "env-phase-2"}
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
				envs := infra.EnvSlugs(apps)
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
	tree := map[string]string{}
	if err := v.run(ctx, "scan", func(ctx context.Context) (stepOutcome, error) {
		sw := scanWorkspace(w)
		ts, err := d.scanTargets(ctx, r, sw, ws, tg.domain, slug, nil)
		if err != nil {
			return stepOutcome{}, err
		}
		if err := checkAppRepos(w, ts); err != nil {
			return stepOutcome{}, err
		}
		bts, err := d.scanTargets(ctx, r, sw, ws, tg.domain, infra.BaseSlug, nil)
		if err != nil {
			return stepOutcome{}, err
		}
		ts, bts = envTargets(w, ts), envTargets(w, bts)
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
		for _, p := range picks {
			if p.Source != infra.SourceWorktree {
				continue
			}
			if tree[p.Repo], err = d.worktreeTree(ctx, d.builder, p.Dir); err != nil {
				return stepOutcome{}, err
			}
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

	rep.Tree = tree
	rep.Images = map[string]deployImage{}
	for _, p := range picks {
		rep.Images[p.Repo] = deployImage{Tag: images[p.Repo], Source: string(p.Source)}
	}
	rep.URLs = map[string]string{}
	for _, a := range w.EnvApps {
		if a.Svc != "" {
			rep.URLs[a.Svc] = "https://" + infra.Host(a.Svc, slug, tg.domain)
		}
	}
	rep.Login = deployLogin{Email: w.Seed.Accounts[0].Email, Domain: w.Seed.Tenant}
	fmt.Fprintf(out, "\nready: %s\n", strings.Join(infra.EnvURLs(w, slug, tg.domain), " "))
	pw := w.Seed.Password
	if pw == "" {
		pw = w.Seed.PasswordHint
	}
	fmt.Fprintf(out, "seed login: email %s, domain %s, password %s\n", rep.Login.Email, rep.Login.Domain, pw)
	return writeEnvAccounts(out, errW, home, slug, w, rep)
}

// writeEnvAccounts writes the env's accounts file from seed.accounts and
// seed.password, warning about the E2E roles the seed has no account for. No
// seed password, no file.
func writeEnvAccounts(out, errW io.Writer, home, slug string, w infra.Workspace, rep *deployReport) error {
	if w.Seed.Password == "" {
		fmt.Fprintln(errW, "accounts: seed.password is not set, no accounts file")
		return nil
	}
	accounts, missing := envAccounts(w)
	if len(missing) > 0 {
		fmt.Fprintf(errW, "accounts: seed.accounts has no %s\n", strings.Join(missing, ", "))
	}
	b, err := json.MarshalIndent(accounts, "", "  ") //nolint:gosec // G117 -- the accounts file exists to hold these passwords (0600)
	if err != nil {
		return failStep("accounts", err)
	}
	path, err := infra.SaveEnvAccounts(home, slug, append(b, '\n'))
	if err != nil {
		return failStep("accounts", err)
	}
	rep.AccountsFile = path
	fmt.Fprintf(out, "accounts: %s\n", path)
	return nil
}

// envTargets keeps the targets the env runs: bases and the seed (built
// whatever the selection, as in up) and the repos the profile's apps use.
// scanWorkspace keeps only the builds this deploy can use (fixed-tag bases,
// the seed, the profile's repos), so a repo outside the profile need not be
// checked out; the dropped repos stay out of the scan too.
func scanWorkspace(w infra.Workspace) infra.Workspace {
	used := profileRepos(w)
	sw := w
	sw.Builds = nil
	sw.Scan.Exclude = slices.Clone(w.Scan.Exclude)
	for _, b := range w.Builds {
		if b.Tag != "" || b.Repo == w.Seed.Repo || used[b.Repo] {
			sw.Builds = append(sw.Builds, b)
		} else {
			sw.Scan.Exclude = append(sw.Scan.Exclude, b.Repo)
		}
	}
	return sw
}

func envTargets(w infra.Workspace, ts []infra.BuildTarget) []infra.BuildTarget {
	used := profileRepos(w)
	return slices.DeleteFunc(slices.Clone(ts), func(t infra.BuildTarget) bool {
		return !buildsAlways(w, t) && !used[t.Repo]
	})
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

// streamCommand runs name with stdout and stderr wired to this process; a
// cancelled ctx (Ctrl-C while following) is a normal end, not an error.
func streamCommand(ctx context.Context, name string, args ...string) error {
	c := exec.CommandContext(ctx, name, args...) //nolint:gosec // G204 -- argv built from validated slug/app names and fixed strings
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	err := c.Run()
	if err != nil && ctx.Err() != nil {
		return nil
	}
	return err
}

// lsRow is one env of `infra ls`.
type lsRow struct {
	Slug    string `json:"slug"`
	Profile string `json:"profile"`
	Sync    string `json:"sync"`
	Health  string `json:"health"`
	URL     string `json:"url"`
	Orphan  bool   `json:"orphan"`
}

func (d infraDeps) lsCmd() *cobra.Command {
	var local, asJSON bool
	cmd := &cobra.Command{
		Use:   "ls",
		Short: "Liệt kê các env: profile, trạng thái, URL web, env mồ côi", //znf:allow-lang
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := requireLocal(local); err != nil {
				return err
			}
			rows, err := d.lsRows(cmd.Context())
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				b, err := json.MarshalIndent(rows, "", "  ")
				if err != nil {
					return failStep("ls", err)
				}
				fmt.Fprintln(out, string(b))
				return nil
			}
			for _, r := range rows {
				line := fmt.Sprintf("%s  %s  %s/%s  %s", r.Slug, r.Profile, r.Sync, r.Health, r.URL)
				if r.Orphan {
					line += "  orphan"
				}
				fmt.Fprintln(out, line)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&local, "local", false, "target the local k3s devbox (required)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print a JSON array")
	return cmd
}

func (d infraDeps) lsRows(ctx context.Context) ([]lsRow, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	home, cfg, err := d.loadConfig()
	if err != nil {
		return nil, failStep("config", err)
	}
	ws, ok, err := d.workspace()
	if err != nil {
		return nil, failStep("workspace", err)
	}
	if !ok {
		return nil, failStep("workspace", errors.New("no zenify workspace found (run zenify up first)"))
	}
	tg, err := d.resolveTarget(ctx, home, cfg, "")
	if err != nil {
		return nil, failStep("target", err)
	}
	w, err := d.spec(ws)
	if err != nil {
		return nil, failStep("workspace", err)
	}
	baseProfile, err := savedProfile(tg.state)
	if err != nil {
		return nil, err
	}
	rep, err := d.show(ctx, d.runner, w.ForProfile(baseProfile), home, tg.domain, "")
	if err != nil {
		return nil, exitcode.New(exitcode.Fail, err) // already prefixed "show:"
	}
	slugs := make([]string, len(rep.Envs))
	for i, e := range rep.Envs {
		slugs[i] = e.Slug
	}
	orphans, err := infra.OrphanEnvs(ws, slugs)
	if err != nil {
		return nil, failStep("ls", err)
	}
	rows := make([]lsRow, 0, len(rep.Envs))
	for _, e := range rep.Envs {
		r := lsRow{Slug: e.Slug, Profile: e.Profile, Sync: e.Sync, Health: e.Health, Orphan: slices.Contains(orphans, e.Slug)}
		if r.Profile == "" {
			r.Profile = baseProfile
		}
		for _, a := range e.Apps {
			if a.Svc == "web" {
				r.URL = a.URL
			}
		}
		rows = append(rows, r)
	}
	return rows, nil
}

func (d infraDeps) logsCmd() *cobra.Command {
	var (
		local, stg, follow bool
		slug, kubeconfig   string
	)
	cmd := &cobra.Command{
		Use:   "logs <svc>",
		Short: "Xem log của một svc trong env (mặc định env của worktree hiện tại, ngoài worktree là base)", //znf:allow-lang
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			target, err := d.targetFor(cmd, local, stg, "kubeconfig")
			if err != nil {
				return err
			}
			if target == targetStaging {
				return d.runLogsStg(cmd.Context(), args[0], kubeconfig, follow)
			}
			return d.runLogs(cmd.Context(), args[0], slug, follow)
		},
	}
	cmd.Flags().BoolVar(&local, "local", false, "target the local k3s devbox (default unless the context is staging)")
	cmd.Flags().BoolVar(&stg, "stg", false, "target staging; <svc> is then the app name")
	cmd.Flags().StringVar(&kubeconfig, "kubeconfig", "", "staging kubeconfig (default: $"+stagingKubeconfigEnv+", else <zenify home>/staging.kubeconfig)")
	cmd.Flags().StringVar(&slug, "slug", "", "env slug (default: the worktree the current directory is in, else base)")
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "follow the log")
	return cmd
}

func (d infraDeps) runLogs(ctx context.Context, svc, flagSlug string, follow bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, stopSignals := signal.NotifyContext(ctx, os.Interrupt)
	defer stopSignals()
	home, _, err := d.loadConfig()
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
	slug := flagSlug
	if slug == "" {
		var inWorktree bool
		if slug, inWorktree, err = d.cwdWorktreeSlug(ws); err != nil {
			return err
		}
		if !inWorktree {
			slug = infra.BaseSlug
		}
	}
	if err := infra.ValidSlug(slug); err != nil {
		return exitcode.New(exitcode.BadArgs, err)
	}
	st, err := infra.LoadState(home)
	if err != nil {
		return failStep("state", err)
	}
	meta, err := d.envMeta(ctx, d.runner, slug)
	if err != nil {
		return failStep("env", err)
	}
	if !meta.Exists {
		return failStep("env", fmt.Errorf("no env %s (zenify infra ls --local lists them)", slug))
	}
	profile := meta.Profile
	if profile == "" {
		if profile, err = savedProfile(st); err != nil {
			return err
		}
	}
	if !infra.ValidProfile(profile) {
		return exitcode.New(exitcode.BadArgs, fmt.Errorf("env %s: saved profile %q is not %s or %s", slug, profile, infra.ProfileCore, infra.ProfileFull))
	}
	w, err := d.spec(ws)
	if err != nil {
		return failStep("workspace", err)
	}
	w = w.ForProfile(profile)
	var valid []string
	for _, a := range w.EnvApps {
		if a.Svc == "" {
			continue
		}
		if a.Svc == svc {
			if err := d.stream(ctx, "kubectl", infra.LogsArgs(slug, a.Key, follow)...); err != nil {
				return failStep("logs", err)
			}
			return nil
		}
		valid = append(valid, a.Svc)
	}
	return exitcode.New(exitcode.BadArgs, fmt.Errorf("unknown svc %s (valid: %s)", svc, strings.Join(valid, ", ")))
}

func (d infraDeps) rmCmd() *cobra.Command {
	var local, apply, orphans bool
	cmd := &cobra.Command{
		Use:   "rm [slug]",
		Short: "Xoá env (application + namespace + volume + secret OpenBao); --orphans xoá các env không còn worktree", //znf:allow-lang
		Args: func(cmd *cobra.Command, args []string) error {
			check := cobra.ExactArgs(1)
			if orphans {
				check = cobra.NoArgs
			}
			if err := check(cmd, args); err != nil {
				return exitcode.New(exitcode.BadArgs, err)
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireLocal(local); err != nil {
				return err
			}
			if orphans {
				return d.runRm(cmd.Context(), cmd.OutOrStdout(), "", true, apply)
			}
			return d.runRm(cmd.Context(), cmd.OutOrStdout(), args[0], false, apply)
		},
	}
	cmd.Flags().BoolVar(&local, "local", false, "target the local k3s devbox (required)")
	cmd.Flags().BoolVar(&apply, "apply", false, "delete for real (default: preview only)")
	cmd.Flags().BoolVar(&orphans, "orphans", false, "remove every env that no longer has a worktree")
	return cmd
}

// runRm previews, or with apply deletes under the infra lock, env slug or every orphan env.
func (d infraDeps) runRm(ctx context.Context, out io.Writer, slug string, orphans, apply bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if !orphans {
		if err := infra.ValidSlug(slug); err != nil {
			return exitcode.New(exitcode.BadArgs, err)
		}
		if slug == infra.BaseSlug {
			return exitcode.New(exitcode.BadArgs, errors.New("remove env base with zenify infra down --local"))
		}
	}
	ctx, stopSignals := signal.NotifyContext(ctx, os.Interrupt)
	defer stopSignals()
	home, _, err := d.loadConfig()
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
	if apply {
		unlock, err := d.lock(home)
		if err != nil {
			return failStep("lock", err)
		}
		defer func() {
			if uerr := unlock(); uerr != nil {
				fmt.Fprintf(out, "warning: release infra lock: %v\n", uerr)
			}
		}()
	}
	apps, err := d.envApps(ctx, d.runner)
	if err != nil {
		return failStep("env", err)
	}
	targets := []string{slug}
	if orphans {
		if targets, err = infra.OrphanEnvs(ws, infra.EnvSlugs(apps)); err != nil {
			return failStep("orphans", err)
		}
		if len(targets) == 0 {
			fmt.Fprintln(out, "no orphan env")
			return nil
		}
	}
	for _, s := range targets {
		name, ns := infra.EnvAppName(s), infra.EnvNamespace(s)
		hasApp := slices.Contains(apps, name)
		switch {
		case !apply && !hasApp:
			fmt.Fprintf(out, "no env %s\n", s)
		case !apply:
			fmt.Fprintf(out, "would delete application %s and namespace %s (and its volumes) and its openbao policy, role and kv env/%s/; rerun with --apply\n", name, ns, s)
		default:
			// First: if it fails the application is still there, so a rerun
			// (also --orphans, which lists applications) finds the env again.
			if err := d.removeEnvBao(ctx, d.runner, s); err != nil {
				return failStep("rm "+s, err)
			}
			if hasApp {
				if err := d.deleteApp(ctx, d.runner, name, true); err != nil {
					return failStep("rm "+s, err)
				}
			}
			// Also clears a namespace left behind by an earlier rm that stopped half way.
			if err := d.deleteNamespace(ctx, d.runner, ns); err != nil {
				return failStep("rm "+s, err)
			}
			if err := infra.RemoveEnvAccounts(home, s); err != nil {
				return failStep("rm "+s, err)
			}
			if hasApp {
				fmt.Fprintf(out, "removed env %s\n", s)
			} else {
				fmt.Fprintf(out, "no env %s\n", s)
			}
		}
	}
	return nil
}
