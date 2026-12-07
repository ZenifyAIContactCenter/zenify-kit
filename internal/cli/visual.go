package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/e2e"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/infra"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/visual"
	"github.com/spf13/cobra"
)

type visualOpts struct {
	runner func(name string, args []string) error
	goos   string
	repo   string
	port   int
	// baseURL, dns, ignoreHTTPSErrors point the run at a local env URL instead of a host port.
	baseURL           string
	dns               string
	ignoreHTTPSErrors bool
	getenv            func(string) string // credential lookup; nil → os.Getenv
	update            bool
	out               io.Writer
}

// runVisualCheck writes the harness to tmp, builds a RunConfig, calls visual.Check, maps the error.
func runVisualCheck(o visualOpts) error {
	snap := filepath.Join(o.repo, ".znf", "visual")
	if _, err := os.Stat(filepath.Join(snap, "routes.json")); err != nil {
		return exitcode.New(exitcode.BadArgs,
			fmt.Errorf("%s not found — repo has no visual config", filepath.Join(snap, "routes.json")))
	}
	harnessDir, err := os.MkdirTemp("", "znf-visual-*")
	if err != nil {
		return exitcode.New(exitcode.Fail, err)
	}
	defer func() { _ = os.RemoveAll(harnessDir) }()
	if err := visual.WriteHarness(harnessDir); err != nil {
		return exitcode.New(exitcode.Fail, err)
	}
	getenv := o.getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	vo := visual.Options{Runner: o.runner, Getenv: getenv, GOOS: o.goos, Stdout: o.out}
	cfg := visual.RunConfig{HarnessDir: harnessDir, SnapshotsDir: snap, Port: o.port, Update: o.update,
		BaseURL: o.baseURL, DNS: o.dns, IgnoreHTTPSErrors: o.ignoreHTTPSErrors}
	if err := visual.Check(vo, cfg); err != nil {
		if o.update {
			return exitcode.New(exitcode.Fail, err)
		}
		diff := filepath.Join(snap, "__diff__")
		return exitcode.New(exitcode.Fail,
			fmt.Errorf("visual mismatch — see diff image at %s: %w", diff, err))
	}
	return nil
}

// dockerPreflight checks docker is ready BEFORE running the container (FR-5.5): a missing
// binary or a daemon that isn't running → report clearly instead of an infra error
// disguised as "visual mismatch".
func dockerPreflight(lookPath func(string) (string, error), info func() error) error {
	if _, err := lookPath("docker"); err != nil {
		return exitcode.New(exitcode.BadArgs,
			fmt.Errorf("docker not installed — install Docker then run `zenify doctor` to check"))
	}
	if err := info(); err != nil {
		return exitcode.New(exitcode.BadArgs,
			fmt.Errorf("docker daemon not running — start Docker Desktop then try again"))
	}
	return nil
}

// visualCheckInput is everything execVisualCheck needs; preflight and newRunner are test seams.
type visualCheckInput struct {
	repo, baseURL, role, goos string
	port                      int
	update                    bool
	preflight                 func() error
	// newRunner builds the docker runner from the credential lookup; nil = run the real docker.
	newRunner func(lookup func(string) string) func(name string, args []string) error
	out       io.Writer
}

// execVisualCheck validates the target (--port xor --base-url), then resolves credentials and runs.
// The origin is checked before docker and before any broker call.
func execVisualCheck(ctx context.Context, in visualCheckInput) error {
	if (in.port == 0) == (in.baseURL == "") {
		return exitcode.New(exitcode.BadArgs, fmt.Errorf("need exactly one of --port <host dev-server port> or --base-url <local env URL>"))
	}
	o := visualOpts{goos: in.goos, repo: in.repo, port: in.port, update: in.update, out: in.out}
	if in.baseURL != "" {
		domain, err := localInfraDomain()
		if err != nil {
			return err
		}
		if domain == "" {
			return exitcode.New(exitcode.BadArgs, errors.New(
				"--base-url needs a local env (no ~/.zenify/infra/state.json on this machine); for a host dev server use --port"))
		}
		if err := e2e.CheckLocalURL(in.baseURL, domain); err != nil {
			return err
		}
		if !e2e.IsLocalEnvURL(in.baseURL, domain) {
			return exitcode.New(exitcode.BadArgs, fmt.Errorf(
				"--base-url must be a local env URL (https://*.%s); for a host dev server use --port", domain))
		}
		o.baseURL, o.dns, o.ignoreHTTPSErrors = in.baseURL, infra.DNSClusterIP, true
	}
	resolve, err := e2eLocalResolver(ctx, in.role)
	if err != nil {
		return err
	}
	if err := in.preflight(); err != nil {
		return err
	}
	lookup, err := resolve()
	if err != nil {
		return err
	}
	o.getenv = lookup
	if in.newRunner != nil {
		o.runner = in.newRunner(lookup)
	} else {
		o.runner = func(name string, args []string) error {
			c := childCmd(name, args, nil, lookup)
			c.Stdout = in.out
			c.Stderr = os.Stderr
			return execChild(c)
		}
	}
	return runVisualCheck(o)
}

func newVisualCmd() *cobra.Command {
	var repo string
	var port int
	var update bool
	var role, baseURL string
	c := &cobra.Command{
		Use:   "visual",
		Short: "Visual-regression golden-diff (Playwright chạy trong Docker, đã ghim phiên bản)", //znf:allow-lang
	}
	check := &cobra.Command{
		Use:   "check",
		Short: "So từng route với baseline; --update để chụp lại baseline", //znf:allow-lang
		RunE: func(cmd *cobra.Command, _ []string) error {
			if repo == "" {
				repo, _ = os.Getwd()
			}
			return execVisualCheck(cmd.Context(), visualCheckInput{
				repo: repo, port: port, baseURL: baseURL, role: role, update: update,
				goos: runtime.GOOS, preflight: preflightDocker, out: cmd.OutOrStdout(),
			})
		},
	}
	check.Flags().StringVar(&repo, "repo", "", "target repo path (mặc định cwd)")                                     //znf:allow-lang
	check.Flags().IntVar(&port, "port", 0, "port dev-server trên host")                                               //znf:allow-lang
	check.Flags().BoolVar(&update, "update", false, "chụp lại baseline thay vì so")                                   //znf:allow-lang
	check.Flags().StringVar(&baseURL, "base-url", "", "URL app trên env local (https://*.<domain>), thay cho --port") //znf:allow-lang
	check.Flags().StringVar(&role, "role", "", "role tài khoản E2E lấy từ broker (cần broker)")                       //znf:allow-lang
	c.AddCommand(check)
	return c
}
