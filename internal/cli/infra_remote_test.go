package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/device"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
)

func TestInfraUp_NeedsLocalOrRemote(t *testing.T) {
	d, _, _ := fakeInfra(t, true)
	_, _, err := runInfra(d, "up")
	if exitcode.Code(err) != exitcode.BadArgs || !strings.Contains(err.Error(), "want --local or --remote") {
		t.Fatalf("err = %v", err)
	}
}

func TestInfraUp_LocalRemoteExclusive(t *testing.T) {
	d, _, _ := fakeInfra(t, true)
	_, _, err := runInfra(d, "up", "--local", "--remote")
	if exitcode.Code(err) != exitcode.BadArgs || !strings.Contains(err.Error(), "exclusive") {
		t.Fatalf("err = %v", err)
	}
}

func TestInfraUp_NameWithoutRemote(t *testing.T) {
	d, _, _ := fakeInfra(t, true)
	_, _, err := runInfra(d, "up", "--local", "box")
	if exitcode.Code(err) != exitcode.BadArgs {
		t.Fatalf("err = %v", err)
	}
	_, _, err = runInfra(d, "up", "--local", "--remote-workspace", "/x")
	if exitcode.Code(err) != exitcode.BadArgs {
		t.Fatalf("workspace flag without --remote: err = %v", err)
	}
}

func remoteTestDeps(t *testing.T, input string, tty bool) (infraDeps, string) {
	t.Helper()
	d, _, _ := fakeInfra(t, true)
	path := filepath.Join(t.TempDir(), device.FileName)
	d.remote = remoteDeps{
		devicesPath: path,
		in:          strings.NewReader(input),
		isTTY:       func() bool { return tty },
	}
	return d, path
}

func TestSelectDevice_PromptsAndSaves(t *testing.T) {
	d, path := remoteTestDeps(t, "box\n10.0.0.5\ndev\n\n\n", true)
	got, err := d.selectDevice("", &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "box" || got.Host != "10.0.0.5" || got.User != "dev" || got.Port != 22 || got.Key != "" {
		t.Fatalf("device = %+v", got)
	}
	saved, err := device.Load(path)
	if err != nil || len(saved) != 1 || saved[0].Name != "box" {
		t.Fatalf("saved = %+v, err = %v", saved, err)
	}
}

func TestSelectDevice_SingleSaved(t *testing.T) {
	d, path := remoteTestDeps(t, "", false)
	if err := device.Save(path, device.Device{Name: "box", Host: "h", User: "u", Port: 22}); err != nil {
		t.Fatal(err)
	}
	got, err := d.selectDevice("", &bytes.Buffer{})
	if err != nil || got.Name != "box" {
		t.Fatalf("got = %+v, err = %v", got, err)
	}
}

func TestSelectDevice_NamedSaved(t *testing.T) {
	d, path := remoteTestDeps(t, "", false)
	for _, n := range []string{"a", "b"} {
		if err := device.Save(path, device.Device{Name: n, Host: "h", User: "u", Port: 22}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := d.selectDevice("b", &bytes.Buffer{})
	if err != nil || got.Name != "b" {
		t.Fatalf("got = %+v, err = %v", got, err)
	}
}

func TestSelectDevice_ManySaved(t *testing.T) {
	d, path := remoteTestDeps(t, "", true)
	for _, n := range []string{"a", "b"} {
		if err := device.Save(path, device.Device{Name: n, Host: "h", User: "u", Port: 22}); err != nil {
			t.Fatal(err)
		}
	}
	_, err := d.selectDevice("", &bytes.Buffer{})
	if exitcode.Code(err) != exitcode.BadArgs || !strings.Contains(err.Error(), "a") || !strings.Contains(err.Error(), "b") {
		t.Fatalf("err = %v", err)
	}
}

func TestSelectDevice_NoTTY(t *testing.T) {
	d, _ := remoteTestDeps(t, "box\n", false)
	_, err := d.selectDevice("", &bytes.Buffer{})
	if exitcode.Code(err) != exitcode.BadArgs || !strings.Contains(err.Error(), "terminal") {
		t.Fatalf("err = %v", err)
	}
}

func TestSelectDevice_InvalidUser(t *testing.T) {
	d, path := remoteTestDeps(t, "box\nh\n-oX\n\n\n", true)
	_, err := d.selectDevice("", &bytes.Buffer{})
	if exitcode.Code(err) != exitcode.BadArgs {
		t.Fatalf("err = %v", err)
	}
	if _, statErr := os.Stat(path); statErr == nil {
		t.Fatal("devices file written for an invalid device")
	}
}

// remoteCall is one command the fake runner saw.
type remoteCall struct {
	argv  []string
	stdin string
}

// remoteRule answers every command whose joined argv contains match.
type remoteRule struct {
	match string
	out   string
	err   error
}

// fakeRemote answers commands by the first matching rule; unmatched commands succeed with no output.
type fakeRemote struct {
	rules []remoteRule
	calls []remoteCall
}

func (f *fakeRemote) Run(_ context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
	c := remoteCall{argv: append([]string{name}, args...)}
	if stdin != nil {
		b, err := io.ReadAll(stdin)
		if err != nil {
			return nil, err
		}
		c.stdin = string(b)
	}
	f.calls = append(f.calls, c)
	joined := strings.Join(c.argv, " ")
	for _, r := range f.rules {
		if strings.Contains(joined, r.match) {
			return []byte(r.out), r.err
		}
	}
	return nil, nil
}

// joined returns the joined argv of every call.
func (f *fakeRemote) joined() []string {
	out := make([]string, len(f.calls))
	for i, c := range f.calls {
		out[i] = strings.Join(c.argv, " ")
	}
	return out
}

type exitErr struct{ code int }

func (e exitErr) Error() string { return fmt.Sprintf("exit status %d", e.code) }
func (e exitErr) ExitCode() int { return e.code }

// satisfiedDevbox is a devbox where every check passes.
func satisfiedDevbox() []remoteRule {
	return []remoteRule{
		{match: "os-release", out: "NAME=\"Ubuntu\"\nID=ubuntu\nID_LIKE=debian\nZENIFY_SYSTEMD=1\nZENIFY_ARCH=x86_64\n"},
		{match: "sudo -n true"},
		{match: "command -v $c"},
		{match: "up --non-interactive"},
		{match: ".local/bin/zenify", out: "/home/dev/.local/bin/zenify\n0.83.0\n"},
		{match: "gh auth status"},
		{match: "git@github.com", out: "Hi dev! You've successfully authenticated, but GitHub does not provide shell access.\n"},
		{match: ".zenify/workspace", out: "/home/dev/zenify\n"},
	}
}

type remoteRun struct {
	d           infraDeps
	runner      *fakeRemote
	interactive [][]string
	code        int
}

// newRemoteRun builds deps for a saved device "box" with the given user; overrides
// take precedence over the satisfied devbox rules.
func newRemoteRun(t *testing.T, user, input string, overrides ...remoteRule) *remoteRun {
	t.Helper()
	d, path := remoteTestDeps(t, input, true)
	if err := device.Save(path, device.Device{Name: "box", Host: "10.0.0.5", User: user, Port: 22}); err != nil {
		t.Fatal(err)
	}
	rr := &remoteRun{runner: &fakeRemote{rules: append(overrides, satisfiedDevbox()...)}}
	d.remote.run = rr.runner
	d.remote.version = "0.83.0"
	d.remote.interactive = func(_ context.Context, name string, args ...string) (int, error) {
		rr.interactive = append(rr.interactive, append([]string{name}, args...))
		return rr.code, nil
	}
	rr.d = d
	return rr
}

func (rr *remoteRun) up(name, workspace, chartRef, profile string, refs map[string]string, verbose bool) (string, string, error) {
	var out, errW bytes.Buffer
	err := rr.d.runRemoteUp(context.Background(), &out, &errW, name, workspace, chartRef, profile, refs, verbose)
	return out.String(), errW.String(), err
}

// upCommand is the remote shell string of the final `infra up --local` step.
func (rr *remoteRun) upCommand(t *testing.T) string {
	t.Helper()
	if len(rr.interactive) == 0 {
		t.Fatal("up step did not run")
	}
	last := rr.interactive[len(rr.interactive)-1]
	return last[len(last)-1]
}

func TestRemoteUp_AllSatisfiedSkips(t *testing.T) {
	rr := newRemoteRun(t, "dev", "")
	out, _, err := rr.up("box", "", "", "", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"connect ok", "os ok", "sudo skip", "tools skip", "zenify skip", "gh-auth skip", "github-ssh ok", "workspace skip"} {
		if !strings.Contains(out, want+"\n") {
			t.Errorf("out lacks %q:\n%s", want, out)
		}
	}
	if len(rr.interactive) != 1 {
		t.Fatalf("interactive calls = %v, want only the up step", rr.interactive)
	}
	for _, c := range rr.runner.joined() {
		if strings.Contains(c, "apt-get") || strings.Contains(c, "install.sh") || strings.Contains(c, "--with-token") || strings.Contains(c, "up --non-interactive") {
			t.Errorf("a satisfied devbox got a change: %s", c)
		}
	}
}

func TestRemoteUp_InstallsOnlyMissing(t *testing.T) {
	rr := newRemoteRun(t, "dev", "", remoteRule{match: "command -v $c", out: "certutil\ngh\n"})
	out, _, err := rr.up("box", "", "", "", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	var apt, ghRepo int
	for _, c := range rr.runner.joined() {
		if strings.Contains(c, "apt-get install -y libnss3-tools") {
			apt++
			if !strings.Contains(c, "sudo DEBIAN_FRONTEND=noninteractive apt-get install") {
				t.Errorf("apt install may prompt over a tty-less ssh: %s", c)
			}
			if strings.HasSuffix(c, " gh") || strings.Contains(c, " gh ") {
				t.Errorf("distro apt install carries gh: %s", c)
			}
			if strings.Contains(c, "curl") || strings.Contains(c, "nftables") {
				t.Errorf("apt install carries a present tool: %s", c)
			}
		}
		if strings.Contains(c, "cli.github.com/packages") {
			ghRepo++
			if !strings.Contains(c, "sudo DEBIAN_FRONTEND=noninteractive apt-get install -y gh") {
				t.Errorf("gh install may prompt over a tty-less ssh: %s", c)
			}
		}
	}
	if apt != 1 || ghRepo != 1 {
		t.Fatalf("apt installs = %d, gh repo installs = %d; calls:\n%s", apt, ghRepo, strings.Join(rr.runner.joined(), "\n"))
	}
	if !strings.Contains(out, "tools changed\n") {
		t.Fatalf("out = %s", out)
	}
}

func TestRemoteUp_TokenOnlyOnStdin(t *testing.T) {
	rr := newRemoteRun(t, "dev", "",
		remoteRule{match: "gh auth status", err: errors.New("exit status 1: You are not logged into any GitHub hosts")},
		remoteRule{match: "gh auth token", out: "ghp_SECRET\n"},
	)
	out, errOut, err := rr.up("box", "", "", "", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	var login int
	for _, c := range rr.runner.calls {
		j := strings.Join(c.argv, " ")
		if strings.Contains(j, "ghp_SECRET") {
			t.Errorf("token in argv: %s", j)
		}
		if strings.Contains(j, "gh auth login --with-token") {
			login++
			if c.argv[0] != "ssh" || strings.TrimSpace(c.stdin) != "ghp_SECRET" {
				t.Errorf("login call = %v, stdin %q", c.argv, c.stdin)
			}
		}
	}
	for _, a := range rr.interactive {
		if strings.Contains(strings.Join(a, " "), "ghp_SECRET") {
			t.Errorf("token in interactive argv: %v", a)
		}
	}
	if login != 1 {
		t.Fatalf("login calls = %d", login)
	}
	if strings.Contains(out+errOut, "ghp_SECRET") {
		t.Fatal("token printed")
	}
	if !strings.Contains(out, "gh-auth changed\n") {
		t.Fatalf("out = %s", out)
	}
}

func TestRemoteUp_SudoDeclined(t *testing.T) {
	rr := newRemoteRun(t, "dev", "n\n", remoteRule{match: "sudo -n true", err: errors.New("exit status 1: sudo: a password is required")})
	_, _, err := rr.up("box", "", "", "", nil, false)
	if exitcode.Code(err) == 0 {
		t.Fatal("want a non-zero exit")
	}
	if !strings.Contains(err.Error(), "rerun: zenify infra up --remote box") {
		t.Errorf("err lacks the rerun line: %v", err)
	}
	calls := rr.runner.joined()
	for i, c := range calls {
		if strings.Contains(c, "sudo -n true") {
			for _, later := range calls[i+1:] {
				if strings.Contains(later, "sudo") {
					t.Errorf("sudo ran after the decline: %s", later)
				}
			}
			break
		}
	}
	if len(rr.interactive) != 0 {
		t.Fatalf("interactive ran: %v", rr.interactive)
	}
}

func TestRemoteUp_FedoraStops(t *testing.T) {
	rr := newRemoteRun(t, "dev", "", remoteRule{match: "os-release", out: "ID=fedora\nZENIFY_SYSTEMD=1\nZENIFY_ARCH=x86_64\n"})
	_, _, err := rr.up("box", "", "", "", nil, false)
	if err == nil || !strings.Contains(err.Error(), "libnss3-tools") {
		t.Fatalf("err = %v", err)
	}
	for _, c := range rr.runner.joined() {
		if strings.Contains(c, "sudo") {
			t.Errorf("sudo ran on fedora: %s", c)
		}
	}
	if len(rr.interactive) != 0 {
		t.Fatalf("interactive ran: %v", rr.interactive)
	}
}

func TestRemoteUp_RefQuoted(t *testing.T) {
	rr := newRemoteRun(t, "dev", "")
	if _, _, err := rr.up("box", "", "", "", map[string]string{"contact-center-be": "feat/a b"}, false); err != nil {
		t.Fatal(err)
	}
	if got := rr.upCommand(t); !strings.Contains(got, "--ref 'contact-center-be=feat/a b'") {
		t.Fatalf("up command = %s", got)
	}
}

func TestRemoteUp_ExitCodePassthrough(t *testing.T) {
	rr := newRemoteRun(t, "dev", "")
	rr.code = 1
	_, _, err := rr.up("box", "", "", "full", nil, false)
	if exitcode.Code(err) != 1 {
		t.Fatalf("code = %d, err = %v", exitcode.Code(err), err)
	}
	if !strings.Contains(err.Error(), "rerun: zenify infra up --remote box --profile full") {
		t.Fatalf("err = %v", err)
	}
	rr = newRemoteRun(t, "dev", "")
	rr.code = 7
	_, _, err = rr.up("box", "", "", "", nil, false)
	if exitcode.Code(err) != 7 {
		t.Fatalf("code = %d, want 7", exitcode.Code(err))
	}
}

func TestRemoteUp_GithubSSHByOutput(t *testing.T) {
	rr := newRemoteRun(t, "dev", "", remoteRule{match: "git@github.com", out: "Hi x! You've successfully authenticated, but GitHub does not provide shell access.\n", err: exitErr{1}})
	if _, _, err := rr.up("box", "", "", "", nil, false); err != nil {
		t.Fatalf("authenticated output must pass: %v", err)
	}
	rr = newRemoteRun(t, "dev", "", remoteRule{match: "git@github.com", out: "git@github.com: Permission denied (publickey).\n"})
	_, _, err := rr.up("box", "", "", "", nil, false)
	if err == nil || !strings.Contains(err.Error(), "gh ssh-key add") || !strings.Contains(err.Error(), "ssh-keygen -t ed25519") ||
		!strings.Contains(err.Error(), "admin:public_key") || !strings.Contains(err.Error(), "github.com/settings/keys") {
		t.Fatalf("err = %v", err)
	}
	if len(rr.interactive) != 0 {
		t.Fatal("up ran after github-ssh failed")
	}
}

func TestRemoteUp_ConnectErrorKeepsStderr(t *testing.T) {
	rr := newRemoteRun(t, "dev", "")
	rr.runner.rules = append([]remoteRule{{match: "10.0.0.5 true", err: errors.New("exit status 255: dev@10.0.0.5: Permission denied (publickey)")}}, rr.runner.rules...)
	_, _, err := rr.up("box", "", "", "", nil, false)
	if err == nil || !strings.Contains(err.Error(), "Permission denied (publickey)") || !strings.Contains(err.Error(), "ssh-agent") {
		t.Fatalf("err = %v", err)
	}
	if len(rr.runner.calls) != 1 {
		t.Fatalf("calls after connect failed: %v", rr.runner.joined())
	}
}

func TestRemoteUp_SudoersFileName(t *testing.T) {
	rr := newRemoteRun(t, "john.doe", "y\n")
	// the first sudo -n true fails, the check after writing the file passes
	fails := true
	rr.d.remote.run = runnerFunc(func(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
		if strings.HasSuffix(strings.Join(args, " "), "sudo -n true") && fails {
			fails = false
			_, _ = rr.runner.Run(ctx, stdin, name, args...)
			return nil, errors.New("exit status 1: sudo: a password is required")
		}
		return rr.runner.Run(ctx, stdin, name, args...)
	})
	out, _, err := rr.up("box", "", "", "", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(rr.interactive) != 2 {
		t.Fatalf("interactive = %v, want sudoers + up", rr.interactive)
	}
	script := rr.interactive[0][len(rr.interactive[0])-1]
	if !strings.Contains(script, "/etc/sudoers.d/zenify-john_doe") || strings.Contains(script, "sudoers.d/john.doe") || strings.Contains(script, "sudoers.d/zenify-john.doe") {
		t.Fatalf("script = %s", script)
	}
	if !strings.Contains(script, "john.doe ALL=(ALL) NOPASSWD:ALL") || !strings.Contains(script, "visudo -cf") || !strings.Contains(script, "install -m 0440") {
		t.Fatalf("script = %s", script)
	}
	if !slices.Contains(rr.interactive[0], "-t") {
		t.Fatalf("sudoers session without a tty: %v", rr.interactive[0])
	}
	if !strings.Contains(out, "sudo changed\n") {
		t.Fatalf("out = %s", out)
	}
}

type runnerFunc func(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error)

func (f runnerFunc) Run(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
	return f(ctx, stdin, name, args...)
}

func TestRemoteUp_UpCommandShape(t *testing.T) {
	rr := newRemoteRun(t, "dev", "")
	if _, _, err := rr.up("box", "", "", "", nil, false); err != nil {
		t.Fatal(err)
	}
	if got := rr.upCommand(t); got != "/home/dev/.local/bin/zenify infra up --local" {
		t.Fatalf("up command = %q", got)
	}
	if !slices.Contains(rr.interactive[0], "-t") {
		t.Fatalf("up without a tty: %v", rr.interactive[0])
	}
	rr = newRemoteRun(t, "dev", "")
	if _, _, err := rr.up("box", "", "", "full", nil, true); err != nil {
		t.Fatal(err)
	}
	if got := rr.upCommand(t); got != "/home/dev/.local/bin/zenify infra up --local --profile full --verbose" {
		t.Fatalf("up command = %q", got)
	}
}

func TestRemoteUp_DevVersionNoInstall(t *testing.T) {
	rr := newRemoteRun(t, "dev", "", remoteRule{match: ".local/bin/zenify", out: ""})
	rr.d.remote.version = "dev"
	_, _, err := rr.up("box", "", "", "", nil, false)
	if err == nil || !strings.Contains(err.Error(), "release") {
		t.Fatalf("err = %v", err)
	}
	for _, c := range rr.runner.joined() {
		if strings.Contains(c, "install.sh") {
			t.Errorf("dev build installed zenify: %s", c)
		}
	}
}

func TestRemoteUp_InstallsPinnedVersion(t *testing.T) {
	rr := newRemoteRun(t, "dev", "")
	installed := false
	rr.d.remote.run = runnerFunc(func(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
		j := strings.Join(args, " ")
		if strings.Contains(j, "install.sh") {
			installed = true
		}
		if strings.Contains(j, ".local/bin/zenify") && !strings.Contains(j, " up --") {
			_, _ = rr.runner.Run(ctx, stdin, name, args...)
			if installed {
				return []byte("/home/dev/.local/bin/zenify\n0.83.0\n"), nil
			}
			return []byte("/usr/bin/zenify\n0.80.0\n"), nil
		}
		return rr.runner.Run(ctx, stdin, name, args...)
	})
	out, _, err := rr.up("box", "", "", "", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, c := range rr.runner.joined() {
		if strings.Contains(c, "raw.githubusercontent.com/ZenifyAIContactCenter/zenify-kit/v0.83.0/scripts/install.sh") && strings.Contains(c, "ZENIFY_VERSION=v0.83.0") {
			found = true
		}
	}
	if !found || !strings.Contains(out, "zenify changed\n") {
		t.Fatalf("out = %s, calls:\n%s", out, strings.Join(rr.runner.joined(), "\n"))
	}
	if got := rr.upCommand(t); !strings.HasPrefix(got, "/home/dev/.local/bin/zenify ") {
		t.Fatalf("up command = %q", got)
	}
}

func TestRemoteUp_WorkspaceOnboard(t *testing.T) {
	rr := newRemoteRun(t, "dev", "", remoteRule{match: ".zenify/workspace", out: ""})
	out, _, err := rr.up("box", "", "", "", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, c := range rr.runner.joined() {
		if strings.Contains(c, "up --non-interactive --apply --workspace \"$HOME\"/zenify") {
			found = true
		}
	}
	if !found || !strings.Contains(out, "workspace changed\n") {
		t.Fatalf("out = %s, calls:\n%s", out, strings.Join(rr.runner.joined(), "\n"))
	}
}

func TestRemoteUp_WorkspaceFlagIgnoredWhenPresent(t *testing.T) {
	rr := newRemoteRun(t, "dev", "")
	out, errOut, err := rr.up("box", "/srv/ws", "", "", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "workspace skip\n") || !strings.Contains(errOut, "/home/dev/zenify") {
		t.Fatalf("out = %s, errW = %s", out, errOut)
	}
}

// The device prompts and the sudo y/N read one stream: a "y" typed after the
// device answers must reach the sudo prompt.
func TestRemoteUp_NewDeviceThenSudoAnswer(t *testing.T) {
	rr := newRemoteRun(t, "dev", "box\n10.0.0.5\ndev\n\n\ny\n")
	rr.d.remote.devicesPath = filepath.Join(t.TempDir(), device.FileName)
	fails := true
	rr.d.remote.run = runnerFunc(func(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
		if strings.HasSuffix(strings.Join(args, " "), "sudo -n true") && fails {
			fails = false
			return nil, errors.New("exit status 1: sudo: a password is required")
		}
		return rr.runner.Run(ctx, stdin, name, args...)
	})
	if _, _, err := rr.up("", "", "", "", nil, false); err != nil {
		t.Fatal(err)
	}
	if len(rr.interactive) != 2 {
		t.Fatalf("interactive = %v, want sudoers + up", rr.interactive)
	}
}

// `zenify version` prints on stderr; a probe reading only stdout would see no
// version and reinstall on every run.
func TestRemoteUp_ZenifyProbeMergesVersionStderr(t *testing.T) {
	rr := newRemoteRun(t, "dev", "")
	if _, _, err := rr.up("box", "", "", "", nil, false); err != nil {
		t.Fatal(err)
	}
	var probes int
	for _, c := range rr.runner.joined() {
		if strings.Contains(c, ".local/bin/zenify") && !strings.Contains(c, " up --") {
			probes++
			if !strings.Contains(c, "version 2>&1") {
				t.Errorf("probe drops the version's stderr: %s", c)
			}
		}
	}
	if probes == 0 {
		t.Fatal("no zenify probe ran")
	}
}

func TestRemoteUp_SudoNeedsTTY(t *testing.T) {
	rr := newRemoteRun(t, "dev", "y\n", remoteRule{match: "sudo -n true", err: errors.New("exit status 1: sudo: a password is required")})
	rr.d.remote.isTTY = func() bool { return false }
	_, _, err := rr.up("box", "", "", "", nil, false)
	if exitcode.Code(err) == 0 || !strings.Contains(err.Error(), "/etc/sudoers.d/zenify-dev") {
		t.Fatalf("err = %v", err)
	}
	calls := rr.runner.joined()
	if last := calls[len(calls)-1]; !strings.HasSuffix(last, "sudo -n true") {
		t.Errorf("a command ran after sudo stopped: %s", last)
	}
	if len(rr.interactive) != 0 {
		t.Fatalf("interactive ran without a tty: %v", rr.interactive)
	}
}

func TestRemoteUp_OSChecksStopBeforeSudo(t *testing.T) {
	for name, osRelease := range map[string]string{
		"systemd": "ID=ubuntu\nZENIFY_ARCH=x86_64\n",
		"arch":    "ID=debian\nZENIFY_SYSTEMD=1\nZENIFY_ARCH=riscv64\n",
	} {
		t.Run(name, func(t *testing.T) {
			rr := newRemoteRun(t, "dev", "", remoteRule{match: "os-release", out: osRelease})
			_, _, err := rr.up("box", "", "", "", nil, false)
			if exitcode.Code(err) == 0 || !strings.Contains(err.Error(), name) {
				t.Fatalf("err = %v", err)
			}
			for _, c := range rr.runner.joined() {
				if strings.Contains(c, "sudo") {
					t.Errorf("sudo ran: %s", c)
				}
			}
		})
	}
}

// onboardFailingRun is a devbox with no workspace yet whose onboarding command
// fails with claudeErr; the workspace probe answers found after onboarding.
func onboardFailingRun(t *testing.T, found bool, infraJSON error) (*remoteRun, error) {
	t.Helper()
	claudeErr := errors.New(`exit status 1: exec: "claude": executable file not found in $PATH`)
	rr := newRemoteRun(t, "dev", "")
	inner := rr.runner
	probes := 0
	rr.d.remote.run = runnerFunc(func(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "up --non-interactive"):
			_, _ = inner.Run(ctx, stdin, name, args...)
			return []byte("cloned 11 repos\n"), claudeErr
		case strings.Contains(joined, ".zenify/workspace"):
			probes++
			if probes == 1 || !found {
				return nil, nil
			}
			return []byte("/home/dev/zenify\n"), nil
		case strings.Contains(joined, "infra.json"):
			return nil, infraJSON
		}
		return inner.Run(ctx, stdin, name, args...)
	})
	return rr, claudeErr
}

func TestRemoteUp_WorkspaceOnboardFailsButWorkspaceReady(t *testing.T) {
	rr, claudeErr := onboardFailingRun(t, true, nil)
	out, errOut, err := rr.up("box", "", "", "", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "workspace changed\n") || !strings.Contains(errOut, claudeErr.Error()) {
		t.Fatalf("out = %s, errW = %s", out, errOut)
	}
	if len(rr.interactive) != 1 {
		t.Fatalf("interactive = %v, want the up step", rr.interactive)
	}
}

func TestRemoteUp_WorkspaceOnboardFailsNoInfraJSON(t *testing.T) {
	rr, claudeErr := onboardFailingRun(t, true, errors.New("exit status 1"))
	out, _, err := rr.up("box", "", "", "", nil, false)
	if err == nil || !strings.Contains(err.Error(), claudeErr.Error()) {
		t.Fatalf("err = %v, want the onboarding error", err)
	}
	if strings.Contains(out, "workspace changed") || len(rr.interactive) != 0 {
		t.Fatalf("out = %s, interactive = %v", out, rr.interactive)
	}
}
