package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/infra"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/manifest"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/stgenv"
)

// stgDeps are the staging boundaries of `infra env` and `infra logs`; tests
// replace them.
type stgDeps struct {
	// openbao returns the openbao section of the kit manifest, nil if it has
	// none; ws is the workspace whose overlay applies, "" for none.
	openbao func(ws string) (*manifest.OpenBao, error)
	stat    func(path string) error
	kube    func(kubeconfig string) stgenv.Kube
	// forward port-forwards OpenBao and returns its base URL and a stop func.
	forward func(ctx context.Context, k stgenv.Kube, ob manifest.OpenBao) (string, func() error, error)
	// hold port-forwards OpenBao on localPort until stopped; done yields an
	// error if kubectl exits.
	hold func(ctx context.Context, k stgenv.Kube, ob manifest.OpenBao, localPort int) (string, <-chan error, func() error, error)
	open func(url string) error // a page in a browser
	http *http.Client           // nil means the Bao default
}

func defaultStgDeps() stgDeps {
	return stgDeps{
		openbao: func(ws string) (*manifest.OpenBao, error) {
			overlay := ""
			if ws != "" {
				overlay = filepath.Join(ws, ".zenify-overlay.yaml")
			}
			m, _, err := loadKitManifest("", overlay)
			if err != nil {
				return nil, err
			}
			return m.OpenBao, nil
		},
		stat: func(p string) error { _, err := os.Stat(p); return err },
		kube: func(kc string) stgenv.Kube {
			return stgenv.Kube{R: infra.ExecBuildRunner(), Kubeconfig: kc}
		},
		forward: forwardOpenBao,
		hold:    holdOpenBao,
		open:    openBrowser,
	}
}

const (
	forwardWait  = 20 * time.Second
	probeTimeout = 2 * time.Second
	// stagingKubeconfigEnv names the staging kubeconfig when no flag does.
	stagingKubeconfigEnv = "ZENIFY_STAGING_KUBECONFIG"
	baoTokenFile         = "openbao-staging.token"
)

func forwardOpenBao(ctx context.Context, k stgenv.Kube, ob manifest.OpenBao) (string, func() error, error) {
	base, _, stop, err := holdOpenBao(ctx, k, ob, 0)
	return base, stop, err
}

func holdOpenBao(ctx context.Context, k stgenv.Kube, ob manifest.OpenBao, localPort int) (string, <-chan error, func() error, error) {
	client := &http.Client{Timeout: probeTimeout}
	probe := func(base string) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/sys/health", nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		// any answer means the port-forward reaches OpenBao
		return resp.Body.Close()
	}
	return stgenv.OpenForward(ctx, k, ob, localPort, probe, forwardWait)
}

// stgNameRe is a valid --app or --kv: it goes into a label selector and a KV path.
var stgNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// stgOnlyFlags are the flags only the staging target takes.
var stgOnlyFlags = []string{"kubeconfig", "yes", "no-restart", "field", "kv", "timeout"}

// checkStgOpts validates the staging flags of `infra env <op>`; --kv defaults
// to --app.
func checkStgOpts(o *envVarsOpts, op string) error {
	if o.app == "" {
		return exitcode.New(exitcode.BadArgs, errors.New("--app is required"))
	}
	if o.kv == "" {
		o.kv = o.app
	}
	for _, f := range []struct{ name, v string }{{"app", o.app}, {"kv", o.kv}} {
		if !stgNameRe.MatchString(f.v) {
			return exitcode.New(exitcode.BadArgs, fmt.Errorf("invalid --%s %q: must match %s", f.name, f.v, stgNameRe))
		}
	}
	if o.field == "" {
		return exitcode.New(exitcode.BadArgs, errors.New("--field must not be empty"))
	}
	if op != "ls" && o.timeout <= 0 {
		return exitcode.New(exitcode.BadArgs, errors.New("--timeout must be positive"))
	}
	return nil
}

// stgSetup finds the openbao section, the staging kubeconfig and kubectl,
// without reaching the cluster.
func (d infraDeps) stgSetup(kubeconfig string) (manifest.OpenBao, stgenv.Kube, error) {
	ws, ok, err := d.workspace()
	if err != nil {
		return manifest.OpenBao{}, stgenv.Kube{}, failStep("workspace", err)
	}
	if !ok {
		ws = ""
	}
	ob, err := d.stg.openbao(ws)
	if err != nil {
		return manifest.OpenBao{}, stgenv.Kube{}, failStep("manifest", err)
	}
	if ob == nil {
		return manifest.OpenBao{}, stgenv.Kube{}, exitcode.New(exitcode.BadArgs, errors.New("the manifest declares no openbao section"))
	}
	kc, err := stgenv.ResolveKubeconfig(kubeconfig, d.getenv(stagingKubeconfigEnv), d.zenifyDir(), d.stg.stat)
	if err != nil {
		return manifest.OpenBao{}, stgenv.Kube{}, err
	}
	k := d.stg.kube(kc)
	if err := k.Check(); err != nil {
		return manifest.OpenBao{}, stgenv.Kube{}, err
	}
	return *ob, k, nil
}

// runEnvSetStg checks everything that needs no cluster before a value is
// prompted for or read from stdin, then sets the values on staging.
func (d infraDeps) runEnvSetStg(ctx context.Context, out, errOut io.Writer, o envVarsOpts, args []string) error {
	if _, err := checkSetArgs(args, d.valueInput); err != nil {
		return err
	}
	if err := checkStgOpts(&o, "set"); err != nil {
		return err
	}
	// stdin carries the value, so it cannot carry the answer to the question
	for _, a := range args {
		if k, v, _ := strings.Cut(a, "="); v == "-" && !o.yes {
			return exitcode.New(exitcode.BadArgs, fmt.Errorf("%s=- reads stdin, which the confirmation needs: pass --yes", k))
		}
	}
	if _, _, err := d.stgSetup(o.kubeconfig); err != nil {
		return err
	}
	keys, vals, err := parseSetArgs(args, d.valueInput)
	if err != nil {
		return err
	}
	return d.runEnvStg(ctx, out, errOut, "set", o, keys, vals)
}

// runEnvStg lists (ls), sets or unsets the variables of an app in the staging
// OpenBao, then restarts the app's Deployments. vals holds the values of set.
func (d infraDeps) runEnvStg(ctx context.Context, out, errOut io.Writer, op string, o envVarsOpts, keys []string, vals map[string]string) (err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := checkStgOpts(&o, op); err != nil {
		return err
	}
	ob, k, err := d.stgSetup(o.kubeconfig)
	if err != nil {
		return err
	}
	var deps []string
	if op != "ls" {
		// before any question, so a wrong app costs nothing
		if deps, err = stgenv.Deployments(ctx, k, ob, o.app); err != nil {
			return err
		}
	}
	base, stop, err := d.stg.forward(ctx, k, ob)
	if err != nil {
		return err
	}
	stopped := false
	closeForward := func() error {
		if stopped {
			return nil
		}
		stopped = true
		if e := stop(); e != nil {
			return failStep("port-forward", e)
		}
		return nil
	}
	defer func() { err = errors.Join(err, closeForward()) }()

	bao := &stgenv.Bao{
		Base: base, HTTP: d.stg.http, TokenFile: filepath.Join(d.zenifyDir(), baoTokenFile),
		User: ob.UIUser, AskPassword: d.valueInput.ask, IsTTY: d.valueInput.isTTY,
	}
	mount, kvPath := ob.KVMount, ob.KVPrefix+"/"+o.kv
	shown := mount + "/" + kvPath
	data, version, err := bao.Read(ctx, mount, kvPath)
	if err != nil {
		if errors.Is(err, stgenv.ErrNotFound) {
			return exitcode.New(exitcode.BadArgs, fmt.Errorf("the kit never creates a staging path: %w", err))
		}
		return err
	}
	kind := stgenv.Classify(data, o.field, func(k string) bool { return checkEnvKey(k) == nil })
	if op == "ls" {
		return printStgLs(out, o, shown, kind, data)
	}

	var set map[string]string
	var unset []string
	if op == "set" {
		set = vals
	} else {
		unset = keys
	}
	var next map[string]string
	var changes []stgenv.Change
	switch kind {
	case stgenv.KindConfig:
		return exitcode.New(exitcode.BadArgs, fmt.Errorf("%s holds config files, not variables: edit it in zenify infra ui", shown))
	case stgenv.KindDotenv:
		text, ch, err := stgenv.ApplyDotenv(data[o.field], set, unset)
		if err != nil {
			return err
		}
		next = maps.Clone(data)
		next[o.field], changes = text, ch
	default:
		next, changes = stgenv.ApplyPerKey(data, set, unset)
	}

	fmt.Fprintf(out, "app: %s\npath: %s\n", o.app, shown)
	if kind == stgenv.KindDotenv {
		fmt.Fprintf(out, "field: %s\n", o.field)
	} else {
		fmt.Fprintln(out, "kind: per-key")
	}
	changed := false
	for _, c := range changes {
		line := "  " + c.Op + " " + c.Key
		if c.Op == "add" || c.Op == "change" {
			line += " = ***"
		}
		fmt.Fprintln(out, line)
		changed = changed || c.Op != "unchanged"
	}
	if !changed {
		fmt.Fprintln(out, "nothing to change")
		return nil
	}
	if o.noRestart {
		fmt.Fprintf(out, "restart: skipped (--no-restart), Deployments %s\n", strings.Join(deps, ", "))
	} else {
		fmt.Fprintf(out, "restart: %s\n", strings.Join(deps, ", "))
	}
	if ok, err := d.confirmStaging(errOut, o.yes); err != nil || !ok {
		if err == nil {
			fmt.Fprintln(out, "cancelled, nothing written")
		}
		return err
	}
	if err := bao.Write(ctx, mount, kvPath, next, version); err != nil {
		if errors.Is(err, stgenv.ErrCAS) {
			return exitcode.New(exitcode.Fail, fmt.Errorf("%s changed since it was read; run the command again", shown))
		}
		return err
	}
	fmt.Fprintf(out, "written to %s\n", shown)
	stopErr := closeForward()
	if o.noRestart {
		return stopErr
	}
	return errors.Join(stgRestart(ctx, out, k, ob, deps, o.timeout, shown), stopErr)
}

// confirmStaging asks on errOut and reads one line from stdin; only y or yes
// applies. --yes skips the question; without a terminal it is required.
func (d infraDeps) confirmStaging(errOut io.Writer, yes bool) (bool, error) {
	if yes {
		return true, nil
	}
	if !d.valueInput.isTTY() {
		return false, exitcode.New(exitcode.BadArgs, errors.New("no terminal to confirm on: pass --yes to apply to staging"))
	}
	fmt.Fprint(errOut, "Apply to staging? [y/N] ")
	line, err := bufio.NewReader(d.valueInput.stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, failStep("confirm", err)
	}
	a := strings.ToLower(strings.TrimSpace(line))
	return a == "y" || a == "yes", nil
}

// stgRestart restarts deps and reports one line each; a failure names what is
// already written and the manual restart.
func stgRestart(ctx context.Context, out io.Writer, k stgenv.Kube, ob manifest.OpenBao, deps []string, timeout time.Duration, shown string) error {
	var failed []string
	for _, r := range stgenv.Restart(ctx, k, ob, deps, timeout) {
		if r.Err != nil {
			fmt.Fprintf(out, "  %s failed: %v\n", r.Name, r.Err)
			failed = append(failed, "deploy/"+r.Name)
			continue
		}
		fmt.Fprintf(out, "  %s rolled out\n", r.Name)
	}
	if len(failed) == 0 {
		return nil
	}
	return exitcode.New(exitcode.Fail, fmt.Errorf("the values are written to %s, but %d Deployment(s) did not roll out; restart by hand: kubectl --kubeconfig %s -n %s rollout restart %s",
		shown, len(failed), k.Kubeconfig, ob.AppNamespace, strings.Join(failed, " ")))
}

var kindNames = map[stgenv.Kind]string{stgenv.KindDotenv: "dotenv", stgenv.KindPerKey: "per-key", stgenv.KindConfig: "config"}

// printStgLs prints the variables of data, values masked unless --reveal; a
// config path lists its field names.
func printStgLs(out io.Writer, o envVarsOpts, shown string, kind stgenv.Kind, data map[string]string) error {
	var keys []string
	vals := data
	switch kind {
	case stgenv.KindDotenv:
		var err error
		if keys, vals, err = stgenv.DotenvValues(data[o.field]); err != nil {
			return err
		}
	case stgenv.KindPerKey:
		for _, k := range slices.Sorted(maps.Keys(data)) {
			if checkEnvKey(k) == nil {
				keys = append(keys, k)
			}
		}
	default:
		keys = slices.Sorted(maps.Keys(data))
	}
	masked := make(map[string]string, len(keys))
	for _, k := range keys {
		masked[k] = "***"
		if o.reveal {
			masked[k] = vals[k]
		}
	}
	if o.asJSON {
		b, err := json.MarshalIndent(map[string]any{"context": targetStaging, "app": o.app, "path": shown, "kind": kindNames[kind], "keys": masked}, "", "  ")
		if err != nil {
			return failStep("report", err)
		}
		fmt.Fprintln(out, string(b))
		return nil
	}
	for _, k := range keys {
		if kind == stgenv.KindConfig {
			fmt.Fprintln(out, k)
			continue
		}
		fmt.Fprintf(out, "%s=%s\n", k, masked[k])
	}
	return nil
}

// runLogsStg tails every pod of app on staging.
func (d infraDeps) runLogsStg(ctx context.Context, app, kubeconfig string, follow bool) error {
	if !stgNameRe.MatchString(app) {
		return exitcode.New(exitcode.BadArgs, fmt.Errorf("invalid app %q: must match %s", app, stgNameRe))
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, stopSignals := signal.NotifyContext(ctx, os.Interrupt)
	defer stopSignals()
	ob, k, err := d.stgSetup(kubeconfig)
	if err != nil {
		return err
	}
	// no Deployment: name the apps there are instead of an empty tail
	if _, err := stgenv.Deployments(ctx, k, ob, app); err != nil {
		return err
	}
	args := append([]string{"--kubeconfig", k.Kubeconfig}, stgenv.LogsArgs(ob, app, follow)...)
	if err := d.stream(ctx, "kubectl", args...); err != nil {
		return failStep("logs", err)
	}
	return nil
}
