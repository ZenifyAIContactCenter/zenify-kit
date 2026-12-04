package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/term"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/devenv"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/device"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/infra"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/reconcile"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/tui"
)

// remoteDeps are the boundaries `zenify infra up --remote` touches; tests replace them.
type remoteDeps struct {
	devicesPath string
	run         infra.Runner
	// interactive runs a command attached to the terminal and returns its exit code.
	interactive func(ctx context.Context, name string, args ...string) (int, error)
	in          io.Reader
	isTTY       func() bool
	version     string
	// laptop sets up this machine to reach the devbox env (hosts + CA); nil skips it.
	laptop func(ctx context.Context, r infra.Runner, home, name, ip, domain string, hosts []string, caPEM []byte, sudo func() error) (bool, error)
	goos   string
}

// runInteractive runs name with the terminal attached. A non-zero exit is
// returned as the code with a nil error; a command that cannot start gives -1.
func runInteractive(ctx context.Context, name string, args ...string) (int, error) {
	c := exec.CommandContext(ctx, name, args...) //nolint:gosec // G204 -- argv built from a validated device and fixed strings
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := c.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), nil
	}
	if err != nil {
		return -1, err
	}
	return 0, nil
}

func stdinIsTTY() bool { return term.IsTerminal(int(os.Stdin.Fd())) }

// pickBuildOnTTY asks with tui.PickBuild when stdin and stdout are a
// terminal; otherwise it answers nil, so every repo is built.
func pickBuildOnTTY(profile string, basic, all []string) ([]string, error) {
	if !stdinIsTTY() || !term.IsTerminal(int(os.Stdout.Fd())) {
		return nil, nil
	}
	return tui.PickBuild(profile, basic, all)
}

func badArgs(format string, a ...any) error {
	return exitcode.New(exitcode.BadArgs, fmt.Errorf(format, a...))
}

// selectDevice picks the saved device called name, the only saved device when
// name is empty, or asks for a new one on the terminal and saves it.
func (d infraDeps) selectDevice(name string, out io.Writer) (device.Device, error) {
	saved, err := device.Load(d.remote.devicesPath)
	if err != nil {
		return device.Device{}, err
	}
	validSaved := func(s device.Device) (device.Device, error) {
		if err := s.Validate(); err != nil {
			return device.Device{}, badArgs("%s: device %q: %w", d.remote.devicesPath, s.Name, err)
		}
		return s, nil
	}
	if name != "" {
		for _, s := range saved {
			if s.Name == name {
				return validSaved(s)
			}
		}
	} else if len(saved) == 1 {
		return validSaved(saved[0])
	} else if len(saved) > 1 {
		names := make([]string, len(saved))
		for i, s := range saved {
			names[i] = s.Name
		}
		return device.Device{}, badArgs("several devices saved (%s): pass one as `zenify infra up --remote <name>`", strings.Join(names, ", "))
	}

	if !d.remote.isTTY() {
		return device.Device{}, badArgs("a new device needs input from a terminal; run this command in an interactive shell")
	}
	r := bufio.NewReader(d.remote.in)
	ask := func(label, def string) (string, error) {
		if def != "" {
			fmt.Fprintf(out, "%s [%s]: ", label, def)
		} else {
			fmt.Fprintf(out, "%s: ", label)
		}
		line, err := r.ReadString('\n')
		if err != nil && (!errors.Is(err, io.EOF) || line == "") {
			return "", fmt.Errorf("read %s: %w", label, err)
		}
		if line = strings.TrimSpace(line); line == "" {
			return def, nil
		}
		return line, nil
	}

	dev := device.Device{Name: name}
	if name == "" {
		if dev.Name, err = ask("name", ""); err != nil {
			return device.Device{}, err
		}
	}
	if dev.Host, err = ask("host", ""); err != nil {
		return device.Device{}, err
	}
	if dev.User, err = ask("user", ""); err != nil {
		return device.Device{}, err
	}
	portStr, err := ask("port", "22")
	if err != nil {
		return device.Device{}, err
	}
	if dev.Port, err = strconv.Atoi(portStr); err != nil {
		return device.Device{}, badArgs("invalid port %q: want a number", portStr)
	}
	if dev.Key, err = ask("key (empty = ssh default)", ""); err != nil {
		return device.Device{}, err
	}
	if err := dev.Validate(); err != nil {
		return device.Device{}, exitcode.New(exitcode.BadArgs, err)
	}
	if err := device.Save(d.remote.devicesPath, dev); err != nil {
		return device.Device{}, err
	}
	return dev, nil
}

// aptPackages maps each tool `infra up --local` needs to the Debian package that ships it.
var aptPackages = []struct{ cmd, pkg string }{
	{"curl", "curl"},
	{"git", "git"},
	{"certutil", "libnss3-tools"},
	{"nft", "nftables"},
	{"resolvectl", "systemd-resolved"},
}

// ghInstall adds the official GitHub CLI apt repo and installs gh (cli/cli
// docs/install_linux.md, Debian, with curl instead of wget): distro gh builds can
// lack `gh auth token`, which the devbox preflight needs.
const ghInstall = `sudo mkdir -p -m 755 /etc/apt/keyrings && curl -fsSL https://cli.github.com/packages/githubcli-archive-keyring.gpg | sudo tee /etc/apt/keyrings/githubcli-archive-keyring.gpg >/dev/null && sudo chmod go+r /etc/apt/keyrings/githubcli-archive-keyring.gpg && sudo mkdir -p -m 755 /etc/apt/sources.list.d && echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/githubcli-archive-keyring.gpg] https://cli.github.com/packages stable main" | sudo tee /etc/apt/sources.list.d/github-cli.list >/dev/null && sudo apt-get update && sudo DEBIAN_FRONTEND=noninteractive apt-get install -y gh`

// toolsProbe prints each tool `infra up --local` needs that the devbox lacks.
// /usr/sbin holds nft and resolvectl but is off PATH in a Debian non-login
// shell. A gh without `gh auth token` (old distro build) counts as missing; it
// answers `gh auth token --help` with the auth help and exit 0, so the probe
// looks for the token usage line instead of the exit code.
const toolsProbe = `PATH="$PATH:/usr/sbin:/sbin"; for c in curl git certutil nft resolvectl gh; do command -v $c >/dev/null || echo $c; done; if command -v gh >/dev/null && ! gh auth token --help 2>&1 | grep -q 'gh auth token'; then echo gh; fi`

// zenifyHomeDir is the devbox zenify home as a shell expression, matching
// zenifyHome: $ZENIFY_HOME, else ~/.zenify.
const zenifyHomeDir = `${ZENIFY_HOME:-$HOME/.zenify}`

// infraJSONProbe exits 0 when the knowledge store `infra up --local` would use
// for workspace ws holds .config/infra.json. It follows resolveDocsStore:
// <zenify home>/knowledge when it is a directory, else the shallowest repo
// named docs in ws (workspace.Resolve: depth 1 or 2, hidden dirs and
// node_modules skipped, no descent into a repo), else ws/docs when it is a
// directory, else <zenify home>/knowledge.
func infraJSONProbe(ws string) string {
	return `zh=` + zenifyHomeDir + `; w=` + shellQuote(ws) + `; r() { [ -d "$1/.git" ] || [ -f "$1/.claude/worktree.json" ]; }; s=; ` +
		`if [ -d "$zh/knowledge" ]; then s="$zh/knowledge"; ` +
		`elif r "$w/docs"; then s="$w/docs"; ` +
		`else for p in "$w"/*/; do p=${p%/}; [ "${p##*/}" = node_modules ] && continue; if ! r "$p" && r "$p/docs"; then s="$p/docs"; break; fi; done; fi; ` +
		`if [ -z "$s" ]; then if [ -d "$w/docs" ]; then s="$w/docs"; else s="$zh/knowledge"; fi; fi; ` +
		`test -f "$s/.config/infra.json"`
}

// unsupportedDistro names what the kit installs on Debian/Ubuntu, for a user on another distro.
const unsupportedDistro = "only Debian or Ubuntu (apt) is supported; on Debian/Ubuntu the kit installs curl, git, libnss3-tools, nftables, systemd-resolved and gh (from cli.github.com)"

// zenifyProbe prints the path and version of the devbox zenify, preferring
// ~/.local/bin (where install.sh puts it) over PATH; nothing when absent.
// `zenify version` prints on stderr (cobra Println), hence 2>&1.
const zenifyProbe = `for z in "$HOME/.local/bin/zenify" "$(command -v zenify)"; do if [ -n "$z" ] && [ -x "$z" ]; then echo "$z"; "$z" version 2>&1; exit 0; fi; done; true`

// parseZenifyProbe returns the path and version printed by zenifyProbe.
func parseZenifyProbe(out []byte) (path, ver string) {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	path = strings.TrimSpace(lines[0])
	if len(lines) > 1 {
		ver = strings.TrimSpace(lines[1])
	}
	return path, ver
}

// remoteDir turns a --remote-workspace value into a remote shell word; "~/" and
// the default expand on the devbox.
func remoteDir(dir string) string {
	switch {
	case dir == "":
		return `"$HOME"/zenify`
	case dir == "~":
		return `"$HOME"`
	case strings.HasPrefix(dir, "~/"):
		return `"$HOME"/` + shellQuote(strings.TrimPrefix(dir, "~/"))
	}
	return shellQuote(dir)
}

// runRemoteUp prepares the selected devbox over ssh and runs `up --local` there.
func (d infraDeps) runRemoteUp(ctx context.Context, out, errW io.Writer, name, workspace, chartRef, profile string, refs map[string]string, only []string, verbose bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	// one buffered reader for the whole run: selectDevice and the sudo prompt
	// read the same stream (bufio.NewReader in selectDevice reuses it)
	in := bufio.NewReader(d.remote.in)
	d.remote.in = in
	dev, err := d.selectDevice(name, out)
	if err != nil {
		return err
	}

	// upArgs is upResume without its leading "zenify": the devbox binary goes first
	upArgs := strings.TrimPrefix(upResume(chartRef, profile, refs, only), "zenify")
	if verbose {
		upArgs += " --verbose"
	}
	rerunFlags := strings.TrimPrefix(upArgs, " infra up --local")
	if workspace != "" {
		rerunFlags += " --remote-workspace " + shellQuote(workspace)
	}
	rerun := "zenify infra up --remote " + dev.Name + rerunFlags
	fail := func(step string, err error) error {
		return exitcode.New(exitcode.Fail, fmt.Errorf("%s: %w\nrerun: %s", step, err, rerun))
	}
	done := func(step, status string) { fmt.Fprintf(out, "%s %s\n", step, status) }
	remote := func(stdin io.Reader, script string) ([]byte, error) {
		return d.remote.run.Run(ctx, stdin, "ssh", append(dev.SSHArgs(false), script)...)
	}
	interactive := func(script string) (int, error) {
		return d.remote.interactive(ctx, "ssh", append(dev.SSHArgs(true), script)...)
	}

	// connect
	if _, err := remote(nil, "true"); err != nil {
		return fail("connect", fmt.Errorf("%w\nthe devbox must accept ssh login with a key (password login is not supported); a key with a passphrase must be loaded into ssh-agent", err))
	}
	done("connect", "ok")

	// os
	osOut, err := remote(nil, `cat /etc/os-release; if test -d /run/systemd/system; then echo ZENIFY_SYSTEMD=1; fi; echo ZENIFY_ARCH=$(uname -m)`)
	if err != nil {
		return fail("os", err)
	}
	if err := checkRemoteOS(osOut); err != nil {
		return fail("os", err)
	}
	done("os", "ok")

	// sudo
	if _, err := remote(nil, "sudo -n true"); err == nil {
		done("sudo", "skip")
	} else {
		file := "/etc/sudoers.d/zenify-" + strings.ReplaceAll(dev.User, ".", "_")
		content := dev.User + " ALL=(ALL) NOPASSWD:ALL"
		script := `tmp=$(mktemp) && printf '%s\n' ` + shellQuote(content) + ` > "$tmp" && sudo visudo -cf "$tmp" && sudo install -m 0440 "$tmp" ` + file + `; rc=$?; rm -f "$tmp"; exit $rc`
		manual := fmt.Errorf("zenify infra up --local needs passwordless sudo; write %s yourself on the devbox:\n  %s", file, script)
		if !d.remote.isTTY() {
			return fail("sudo", manual)
		}
		fmt.Fprintf(out, "sudo -n true failed on %s (%v)\nwrite %s with:\n  %s\nsudo asks for your password once on this terminal. Write it? [y/N]: ", dev.Name, err, file, content)
		answer, rerr := in.ReadString('\n')
		if rerr != nil && !errors.Is(rerr, io.EOF) {
			return fail("sudo", fmt.Errorf("read answer: %w", rerr))
		}
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
			return fail("sudo", manual)
		}
		code, err := interactive(script)
		if err != nil {
			return fail("sudo", err)
		}
		if code != 0 {
			return fail("sudo", fmt.Errorf("writing %s failed (exit %d)", file, code))
		}
		if _, err := remote(nil, "sudo -n true"); err != nil {
			return fail("sudo", fmt.Errorf("%s written but sudo -n true still fails: %w", file, err))
		}
		done("sudo", "changed")
	}

	// tools
	missingOut, err := remote(nil, toolsProbe)
	if err != nil {
		return fail("tools", err)
	}
	missing := strings.Fields(string(missingOut))
	var pkgs []string
	for _, p := range aptPackages {
		if slices.Contains(missing, p.cmd) {
			pkgs = append(pkgs, p.pkg)
		}
	}
	if len(pkgs) > 0 {
		if _, err := remote(nil, "sudo apt-get update && sudo DEBIAN_FRONTEND=noninteractive apt-get install -y "+strings.Join(pkgs, " ")); err != nil {
			return fail("tools", err)
		}
	}
	if slices.Contains(missing, "gh") {
		if _, err := remote(nil, ghInstall); err != nil {
			return fail("tools", fmt.Errorf("install gh: %w", err))
		}
	}
	if len(missing) == 0 {
		done("tools", "skip")
	} else {
		done("tools", "changed")
	}

	// zenify
	probe, err := remote(nil, zenifyProbe)
	if err != nil {
		return fail("zenify", err)
	}
	zen, have := parseZenifyProbe(probe)
	want := d.remote.version
	switch {
	case zen != "" && have == want:
		done("zenify", "skip")
	case want == "dev":
		if zen == "" {
			return fail("zenify", errors.New("the devbox has no zenify and this one is a dev build: run a release build of zenify here to install the same version there"))
		}
		fmt.Fprintf(errW, "warning: this zenify is a dev build; the devbox keeps %s %s\n", zen, have)
		done("zenify", "skip")
	default:
		tag := shellQuote("v" + want)
		if _, err := remote(nil, "curl -fsSL https://raw.githubusercontent.com/ZenifyAIContactCenter/zenify-kit/"+tag+"/scripts/install.sh | ZENIFY_VERSION="+tag+" sh"); err != nil {
			return fail("zenify", err)
		}
		if probe, err = remote(nil, zenifyProbe); err != nil {
			return fail("zenify", err)
		}
		// install.sh writes ~/.local/bin/zenify, which the probe prefers
		if zen, have = parseZenifyProbe(probe); zen == "" || have != want {
			return fail("zenify", fmt.Errorf("after install.sh the devbox zenify is %q version %q, want %s", zen, have, want))
		}
		done("zenify", "changed")
	}

	// gh-auth
	if _, err := remote(nil, "gh auth status"); err == nil {
		done("gh-auth", "skip")
	} else {
		tok, terr := d.remote.run.Run(ctx, nil, "gh", "auth", "token")
		token := strings.TrimSpace(string(tok))
		if terr != nil || token == "" {
			return fail("gh-auth", fmt.Errorf("the devbox is not logged in to gh and this machine has no gh token (%v): run `gh auth login` here", terr))
		}
		if _, err := remote(strings.NewReader(token), "gh auth login --with-token"); err != nil {
			return fail("gh-auth", err)
		}
		done("gh-auth", "changed")
	}

	// github-ssh: ssh -T always exits 1, so judge by the output
	ghOut, err := remote(nil, "ssh -T -o StrictHostKeyChecking=accept-new git@github.com 2>&1; true")
	if !strings.Contains(string(ghOut), "successfully authenticated") {
		detail := strings.TrimSpace(string(ghOut))
		if err != nil {
			detail = strings.TrimSpace(detail + " " + err.Error())
		}
		return fail("github-ssh", fmt.Errorf("the devbox cannot clone from GitHub over ssh (%s); on the devbox run:\n  1. ssh-keygen -t ed25519\n  2. add ~/.ssh/id_ed25519.pub to GitHub: gh auth refresh -h github.com -s admin:public_key && gh ssh-key add ~/.ssh/id_ed25519.pub (or paste it at https://github.com/settings/keys)\n  3. %s", detail, rerun))
	}
	done("github-ssh", "ok")

	// workspace: complete = the pointer names a workspace with a manifest, the
	// knowledge store has infra.json and the dry-run plan has no repo left to
	// clone (a failed clone leaves the pointer behind)
	probeWorkspace := func() (ws, flagDir string, err error) {
		// line 1: the pointer's workspace or empty; line 2: --remote-workspace expanded on the devbox
		probe, err := remote(nil, `h=`+zenifyHomeDir+`; p=$(cat "$h/workspace" 2>/dev/null); test -f "$p/.zenify/manifest.json" || p=; printf '%s\n' "$p"; printf '%s\n' `+remoteDir(workspace))
		if err != nil {
			return "", "", err
		}
		lines := strings.Split(string(probe), "\n")
		ws = strings.TrimSpace(lines[0])
		if len(lines) > 1 {
			flagDir = strings.TrimSpace(lines[1])
		}
		return ws, flagDir, nil
	}
	// complete reports whether ws is complete; when it is not, a non-nil error
	// says why the check could not tell (plan failed, gh logged out)
	complete := func(ws string) (bool, error) {
		if ws == "" {
			return false, nil
		}
		if _, err := remote(nil, infraJSONProbe(ws)); err != nil {
			return false, nil
		}
		planOut, err := remote(nil, shellQuote(zen)+" up --non-interactive --json --workspace "+shellQuote(ws))
		if err != nil {
			return false, fmt.Errorf("plan %s: %w", ws, err)
		}
		var plan struct {
			Data planData `json:"data"`
		}
		if err := json.Unmarshal(planOut, &plan); err != nil {
			return false, fmt.Errorf("parse the plan of %s: %w", ws, err)
		}
		// a logged-out gh gives a plan with no repos at all
		if !plan.Data.LoggedIn {
			return false, errors.New("the devbox gh is not logged in, so its plan lists no repos: run `gh auth login` on the devbox")
		}
		for _, r := range plan.Data.Repos {
			if r.State == reconcile.Clone {
				return false, nil
			}
		}
		return true, nil
	}
	ws, flagDir, err := probeWorkspace()
	if err != nil {
		return fail("workspace", err)
	}
	if ws != "" && workspace != "" && flagDir != ws {
		fmt.Fprintf(errW, "warning: the devbox already has workspace %s; --remote-workspace %s is ignored\n", ws, workspace)
	}
	// before any apply, a check that cannot tell only means onboarding runs
	ok, cerr := complete(ws)
	if cerr != nil {
		fmt.Fprintf(errW, "warning: workspace check: %v; running the onboarding\n", cerr)
	}
	if ok {
		done("workspace", "skip")
	} else {
		target := remoteDir(workspace)
		if ws != "" {
			target = shellQuote(ws)
		}
		upOut, err := remote(nil, shellQuote(zen)+" up --non-interactive --apply --workspace "+target)
		_, _ = out.Write(upOut)
		if err != nil {
			// onboarding can exit non-zero after cloning everything (typically no
			// Claude Code on the devbox); a complete workspace is all the up step needs
			ready, cerr := false, error(nil)
			if again, _, perr := probeWorkspace(); perr != nil {
				cerr = perr
			} else {
				ready, cerr = complete(again)
			}
			if !ready {
				code := exitcode.Fail
				var ec interface{ ExitCode() int }
				if errors.As(err, &ec) && ec.ExitCode() > 0 {
					code = ec.ExitCode()
				}
				if cerr != nil {
					err = fmt.Errorf("%w (completeness check: %v)", err, cerr)
				}
				return exitcode.New(code, fmt.Errorf("workspace: %w\nrerun: %s", err, rerun))
			}
			fmt.Fprintf(errW, "warning: workspace onboarding exited non-zero but the workspace is complete (manifest, infra.json, every repo cloned); continuing: %v\n%s", err, upOut)
		}
		done("workspace", "changed")
	}

	// build-secrets: the devbox store may hold a stale value (2026-12-03, npm 401)
	if ws, flagDir, err = probeWorkspace(); err != nil {
		return fail("build-secrets", err)
	}
	if ws == "" {
		ws = flagDir // the workspace onboarding just created
	}
	secretsFile, err := d.forwardBuildSecrets(out, remote, ws)
	if err != nil {
		return fail("build-secrets", err)
	}

	// up
	upScript := shellQuote(zen) + upArgs
	if secretsFile != "" {
		// process env wins over the devbox store in `up --local`; the file goes before up runs
		f := shellQuote(secretsFile)
		upScript = "set -a; . " + f + "; rm -f " + f + "; set +a; " + upScript
	}
	code, err := interactive(upScript)
	if secretsFile != "" && (err != nil || code != 0) {
		// ssh may have failed before the script that removes it ran (exit 255 is a code, not an error)
		_, _ = remote(nil, "rm -f "+shellQuote(secretsFile))
	}
	if err != nil {
		return fail("up", err)
	}
	// laptop: also after a partial up, whose deployed apps are worth reaching
	lerr := d.setupLaptop(ctx, out, dev, zen, remote)
	if code != 0 {
		if lerr != nil {
			fmt.Fprintf(errW, "warning: laptop: %v\n", lerr)
		}
		return exitcode.New(code, fmt.Errorf("up: zenify infra up --local on %s exited %d\nrerun: %s", dev.Name, code, rerun))
	}
	if lerr != nil {
		return fail("laptop", lerr)
	}
	return nil
}

// setupLaptop points this machine's /etc/hosts at the devbox env and trusts
// the devbox CA, from what `zenify infra show --local --json` reports there.
// Only Linux is set up; elsewhere it prints what to do by hand.
func (d infraDeps) setupLaptop(ctx context.Context, out io.Writer, dev device.Device, zen string, remote func(io.Reader, string) ([]byte, error)) error {
	if d.remote.laptop == nil {
		return nil
	}
	showOut, err := remote(nil, shellQuote(zen)+" infra show --local --json")
	if err != nil {
		return fmt.Errorf("read the env on %s: %w", dev.Name, err)
	}
	var rep infra.ShowReport
	if err := json.Unmarshal(showOut, &rep); err != nil {
		return fmt.Errorf("parse the env on %s: %w", dev.Name, err)
	}
	var hosts []string
	for _, e := range rep.Envs {
		for _, a := range e.Apps {
			if a.Tag == "" { // no child Application yet (never deployed): no ingress to reach
				continue
			}
			u, err := url.Parse(a.URL)
			if err != nil || u.Hostname() == "" {
				return fmt.Errorf("app %s: bad url %q", a.Svc, a.URL)
			}
			if !slices.Contains(hosts, u.Hostname()) {
				hosts = append(hosts, u.Hostname())
			}
		}
	}
	if len(hosts) == 0 {
		fmt.Fprintln(out, "laptop skip (no app URL yet)")
		return nil
	}
	ip, err := devboxIP(dev.Host)
	if err != nil {
		return err
	}
	if d.remote.goos != "linux" {
		fmt.Fprintf(out, "laptop skip (%s): add to /etc/hosts and trust the CA at %s on %s by hand:\n", d.remote.goos, rep.CA, dev.Name)
		for _, h := range hosts {
			fmt.Fprintf(out, "  %s %s\n", ip, h)
		}
		return nil
	}
	if !strings.HasPrefix(rep.CA, "/") {
		return fmt.Errorf("the env on %s reports CA path %q, want an absolute path", dev.Name, rep.CA)
	}
	caPEM, err := remote(nil, "cat -- "+shellQuote(rep.CA))
	if err != nil {
		return fmt.Errorf("read the CA on %s: %w", dev.Name, err)
	}
	// /etc/hosts and the CA need root here: the password is asked once, and
	// only when something has to change
	asked := false
	sudo := func() error {
		if asked {
			return nil
		}
		code, err := d.remote.interactive(ctx, "sudo", "-v")
		if err != nil {
			return fmt.Errorf("sudo on this machine: %w", err)
		}
		if code != 0 {
			return fmt.Errorf("sudo on this machine exited %d", code)
		}
		asked = true
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("home: %w", err)
	}
	changed, err := d.remote.laptop(ctx, d.remote.run, home, dev.Name, ip, rep.Domain, hosts, caPEM, sudo)
	if err != nil {
		return err
	}
	word := "skip"
	if changed {
		word = "changed"
	}
	fmt.Fprintf(out, "laptop %s (%s → %s, CA trusted)\n", word, strings.Join(hosts, " "), ip)
	return nil
}

// devboxIP is host itself when it is an IP, else its first IPv4 address here:
// Traefik's host ports listen on IPv4.
func devboxIP(host string) (string, error) {
	if ip := net.ParseIP(host); ip != nil {
		if ip.To4() == nil {
			return "", fmt.Errorf("%s is IPv6; Traefik's host ports are reached over IPv4: save the devbox by its IPv4 address", host)
		}
		return host, nil
	}
	ips, err := net.LookupIP(host)
	if err != nil {
		return "", fmt.Errorf("resolve %s for /etc/hosts (an ssh config alias does not resolve: save the devbox by IP): %w", host, err)
	}
	for _, ip := range ips {
		if ip.To4() != nil {
			return ip.String(), nil
		}
	}
	return "", fmt.Errorf("%s has no IPv4 address for /etc/hosts: save the devbox by IP", host)
}

// envNameRe is a shell variable name; a sourced line with any other key runs as a command.
var envNameRe = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

// forwardBuildSecrets copies the build secrets the devbox infra.json declares,
// as set on this machine (env, then this workspace's kit env store), into a
// 0600 file on the devbox through ssh stdin, never argv, and returns its path;
// "" when none is set here. npm_token is left out: the devbox falls back to its
// own gh. A secret not set here (or not one line) is named and the devbox keeps
// its own value; an unreadable devbox infra.json skips the step the same way.
func (d infraDeps) forwardBuildSecrets(out io.Writer, remote func(io.Reader, string) ([]byte, error), ws string) (string, error) {
	if ws == "" {
		return "", errors.New("the devbox has no workspace to read infra.json from")
	}
	b, err := remote(nil, infraJSONProbe(ws)+` && cat "$s/.config/infra.json"`)
	if err != nil {
		return "", fmt.Errorf("read the devbox infra.json: %w", err)
	}
	// a devbox on another kit version may hold fields this one rejects: its own secrets still work
	spec, err := infra.ParseWorkspace(b, "the devbox infra.json")
	if err != nil {
		fmt.Fprintf(out, "build-secrets skip (%v)\n", err)
		return "", nil
	}
	// the local store is read only for a key the env lacks, as `up --local` does
	var store *devenv.File
	storeRead := false
	lookup := func(key string) (string, error) {
		if v := os.Getenv(key); v != "" {
			return v, nil
		}
		if !storeRead && d.workspace != nil {
			storeRead = true
			if local, ok, werr := d.workspace(); werr == nil && ok {
				f, lerr := devenv.Load(devenv.Path(local))
				if lerr != nil {
					return "", fmt.Errorf("read the local kit env store: %w", lerr)
				}
				store = f
			}
		}
		return devenv.Lookup(func(string) string { return "" }, store)(key), nil
	}
	var lines, sent, missing []string
	for _, id := range spec.SecretIDs() {
		if id == "npm_token" {
			continue
		}
		key := strings.ToUpper(id)
		if !envNameRe.MatchString(key) {
			missing = append(missing, key)
			continue
		}
		v, err := lookup(key)
		if err != nil {
			return "", err
		}
		// a sourced KEY='value' file holds one line per key
		if v == "" || strings.ContainsAny(v, "\r\n") {
			missing = append(missing, key)
			continue
		}
		lines = append(lines, key+"="+shellQuote(v))
		sent = append(sent, key)
	}
	if len(missing) > 0 {
		fmt.Fprintf(out, "build-secrets: not set here (or not one line), the devbox uses its own: %s\n", strings.Join(missing, ", "))
	}
	if len(lines) == 0 {
		fmt.Fprintln(out, "build-secrets skip")
		return "", nil
	}
	p, err := remote(strings.NewReader(strings.Join(lines, "\n")+"\n"), `umask 077 && f=$(mktemp) && { cat > "$f" && printf '%s\n' "$f" || { rm -f "$f"; exit 1; }; }`)
	if err != nil {
		return "", fmt.Errorf("upload: %w", err)
	}
	path := strings.TrimSpace(string(p))
	if path == "" {
		return "", errors.New("upload: the devbox printed no file path")
	}
	fmt.Fprintf(out, "build-secrets forwarded %s\n", strings.Join(sent, ", "))
	return path, nil
}

// checkRemoteOS checks the os step output: /etc/os-release plus the
// ZENIFY_SYSTEMD and ZENIFY_ARCH markers.
func checkRemoteOS(out []byte) error {
	vals := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			vals[k] = strings.Trim(v, `"'`)
		}
	}
	ids := strings.Fields(vals["ID"] + " " + vals["ID_LIKE"])
	if !slices.Contains(ids, "debian") && !slices.Contains(ids, "ubuntu") {
		return fmt.Errorf("unsupported distro %q: %s", vals["ID"], unsupportedDistro)
	}
	if vals["ZENIFY_SYSTEMD"] != "1" {
		return errors.New("the devbox does not run systemd")
	}
	switch arch := vals["ZENIFY_ARCH"]; arch {
	case "x86_64", "amd64", "aarch64", "arm64":
	default:
		return fmt.Errorf("unsupported architecture %q: want x86_64 or arm64", arch)
	}
	return nil
}
