package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/devenv"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/device"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/infra"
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
		{match: "up --non-interactive --json", out: planJSON("OK")},
		{match: "up --non-interactive"},
		{match: ".local/bin/zenify", out: "/home/dev/.local/bin/zenify\n0.83.0\n"},
		{match: "gh auth status"},
		{match: "git@github.com", out: "Hi dev! You've successfully authenticated, but GitHub does not provide shell access.\n"},
		{match: wsProbeMatch, out: "/home/dev/zenify\n/home/dev/zenify\n"},
		{match: `cat "$s/.config/infra.json"`, out: noSecretsInfraJSON},
	}
}

// noSecretsInfraJSON is a devbox infra.json that declares no build secret.
const noSecretsInfraJSON = `{"helmRepoURL":"https://github.com/o/helm.git",
"builds":[{"repo":"seed","context":".","dockerfile":"Dockerfile","image":"seed"},{"repo":"hub","context":".","dockerfile":"Dockerfile","image":"hub"}],
"envApps":[{"key":"local-env","phase":1,"seed":true},{"key":"hub","phase":2,"repo":"hub","svc":"hub"}],
"seed":{"repo":"seed","tenant":"b","passwordHint":"seed README","accounts":[{"role":"admin","email":"a@b.c"}]}}`

// wsProbeMatch identifies the workspace probe; its output is the pointer's
// workspace (empty when none) then the devbox-expanded --remote-workspace.
const wsProbeMatch = `"$h/workspace"`

// planJSON is a `zenify up --json` dry-run plan with one repo per state.
func planJSON(states ...string) string {
	repos := make([]string, len(states))
	for i, s := range states {
		repos[i] = fmt.Sprintf(`{"name":"r%d","state":%q,"reason":"","path":"/home/dev/zenify/repos/r%d"}`, i, s, i)
	}
	return `{"schema_version":"1","data":{"account":"dev","logged_in":true,"repos":[` + strings.Join(repos, ",") + `]}}` + "\n"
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
	err := rr.d.runRemoteUp(context.Background(), &out, &errW, name, workspace, chartRef, profile, refs, nil, verbose)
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
		if strings.Contains(c, "apt-get") || strings.Contains(c, "install.sh") || strings.Contains(c, "--with-token") || strings.Contains(c, "--apply") {
			t.Errorf("a satisfied devbox got a change: %s", c)
		}
	}
}

// devboxInfraJSON declares a required secret, two optional ones and npm_token.
const devboxInfraJSON = `{"helmRepoURL":"https://github.com/o/helm.git",
"builds":[{"repo":"seed","context":".","dockerfile":"Dockerfile","image":"seed"},{"repo":"hub","context":".","dockerfile":"Dockerfile","image":"hub","secrets":["npm_token","api_key"],"optionalSecrets":["npm_taskforcesh_token"]}],
"envApps":[{"key":"local-env","phase":1,"seed":true},{"key":"hub","phase":2,"repo":"hub","svc":"hub"}],
"seed":{"repo":"seed","tenant":"b","passwordHint":"seed README","accounts":[{"role":"admin","email":"a@b.c"}]},
"scan":{"optionalSecrets":["npm_taskforcesh_token","sentry_token"]}}`

// The devbox store held a stale taskforce token and builds failed with 401
// (2026-12-03): the value set where `--remote` runs must reach the devbox up.
func TestRemoteUp_ForwardsBuildSecretsOffArgv(t *testing.T) {
	t.Setenv("NPM_TASKFORCESH_TOKEN", "tf_SECRET")
	t.Setenv("API_KEY", "it's_SECRET")
	t.Setenv("SENTRY_TOKEN", "")
	t.Setenv("NPM_TOKEN", "npm_LOCAL")
	rr := newRemoteRun(t, "dev", "",
		remoteRule{match: `cat "$s/.config/infra.json"`, out: devboxInfraJSON},
		remoteRule{match: "mktemp", out: "/tmp/tmp.abc\n"},
	)
	out, errOut, err := rr.up("box", "", "", "", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	var upload *remoteCall
	for i, c := range rr.runner.calls {
		j := strings.Join(c.argv, " ")
		if strings.Contains(j, "SECRET") || strings.Contains(j, "npm_LOCAL") {
			t.Errorf("secret in argv: %s", j)
		}
		if strings.Contains(j, "mktemp") {
			upload = &rr.runner.calls[i]
		}
	}
	if upload == nil {
		t.Fatalf("no upload call:\n%s", strings.Join(rr.runner.joined(), "\n"))
	}
	if !strings.Contains(upload.argv[len(upload.argv)-1], "umask 077") {
		t.Errorf("upload file not private: %s", upload.argv[len(upload.argv)-1])
	}
	want := "API_KEY='it'\\''s_SECRET'\nNPM_TASKFORCESH_TOKEN=tf_SECRET\n"
	if upload.stdin != want {
		t.Errorf("upload stdin = %q, want %q (npm_token stays with the devbox gh)", upload.stdin, want)
	}
	up := rr.upCommand(t)
	if strings.Contains(up, "SECRET") {
		t.Errorf("secret in up argv: %s", up)
	}
	if !strings.Contains(up, ". /tmp/tmp.abc; rm -f /tmp/tmp.abc; set +a; ") || !strings.HasSuffix(up, "/home/dev/.local/bin/zenify infra up --local") {
		t.Errorf("up does not source then remove the secrets file: %s", up)
	}
	if strings.Contains(out+errOut, "SECRET") {
		t.Fatal("secret printed")
	}
	if !strings.Contains(out, "SENTRY_TOKEN") || !strings.Contains(out, "build-secrets forwarded API_KEY, NPM_TASKFORCESH_TOKEN\n") {
		t.Errorf("out does not name forwarded and missing keys:\n%s", out)
	}
}

// A multi-line value is not forwarded (a sourced file holds one line per key)
// and the store of this machine's workspace fills a key its env lacks.
func TestRemoteUp_BuildSecretsFromStoreSkipMultiline(t *testing.T) {
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, ".zenify"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(devenv.Path(ws), []byte("NPM_TASKFORCESH_TOKEN=store_SECRET\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NPM_TASKFORCESH_TOKEN", "")
	t.Setenv("API_KEY", "line1\nline2")
	rr := newRemoteRun(t, "dev", "",
		remoteRule{match: `cat "$s/.config/infra.json"`, out: devboxInfraJSON},
		remoteRule{match: "mktemp", out: "/tmp/tmp.abc\n"},
	)
	rr.d.workspace = func() (string, bool, error) { return ws, true, nil }
	out, _, err := rr.up("box", "", "", "", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	var stdin string
	for _, c := range rr.runner.calls {
		if strings.Contains(strings.Join(c.argv, " "), "mktemp") {
			stdin = c.stdin
		}
	}
	if stdin != "NPM_TASKFORCESH_TOKEN=store_SECRET\n" {
		t.Errorf("upload stdin = %q", stdin)
	}
	if !strings.Contains(out, "API_KEY") || strings.Contains(out, "line1") {
		t.Errorf("multi-line key not named, or its value printed:\n%s", out)
	}
}

// A secrets file the up script never ran on must not stay on the devbox.
func TestRemoteUp_BuildSecretsRemovedWhenUpCannotStart(t *testing.T) {
	t.Setenv("NPM_TASKFORCESH_TOKEN", "tf_SECRET")
	rr := newRemoteRun(t, "dev", "",
		remoteRule{match: `cat "$s/.config/infra.json"`, out: devboxInfraJSON},
		remoteRule{match: "mktemp", out: "/tmp/tmp.abc\n"},
	)
	for _, fail := range []struct {
		code int
		err  error
	}{{-1, errors.New("ssh: connection reset")}, {255, nil}} {
		rr.d.remote.interactive = func(context.Context, string, ...string) (int, error) { return fail.code, fail.err }
		rr.runner.calls = nil
		if _, _, err := rr.up("box", "", "", "", nil, false); err == nil {
			t.Fatalf("%d/%v: want the up error", fail.code, fail.err)
		}
		var removed bool
		for _, c := range rr.runner.joined() {
			removed = removed || strings.HasSuffix(c, "rm -f /tmp/tmp.abc")
		}
		if !removed {
			t.Errorf("%d/%v: secrets file not removed", fail.code, fail.err)
		}
	}
}

// A devbox infra.json this kit version cannot parse leaves the devbox its own secrets.
func TestRemoteUp_BuildSecretsSkipUnparsableSpec(t *testing.T) {
	t.Setenv("NPM_TASKFORCESH_TOKEN", "tf_SECRET")
	rr := newRemoteRun(t, "dev", "", remoteRule{match: `cat "$s/.config/infra.json"`, out: `{"newField":1}`})
	out, _, err := rr.up("box", "", "", "", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "build-secrets skip (") || strings.Contains(rr.upCommand(t), ". ") {
		t.Errorf("out = %s, up = %s", out, rr.upCommand(t))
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
	rr := newRemoteRun(t, "dev", "", remoteRule{match: wsProbeMatch, out: "\n/home/dev/zenify\n"})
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
	rr := newRemoteRun(t, "dev", "", remoteRule{match: wsProbeMatch, out: "/home/dev/zenify\n/srv/ws\n"})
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
// fails with claudeErr; after onboarding the workspace probe answers found and
// the dry-run plan lists one repo in planState.
func onboardFailingRun(t *testing.T, found bool, infraJSON error, planState string) (*remoteRun, error) {
	t.Helper()
	claudeErr := errors.New(`exit status 1: exec: "claude": executable file not found in $PATH`)
	rr := newRemoteRun(t, "dev", "")
	inner := rr.runner
	probes := 0
	rr.d.remote.run = runnerFunc(func(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "up --non-interactive --json"):
			_, _ = inner.Run(ctx, stdin, name, args...)
			return []byte(planJSON(planState)), nil
		case strings.Contains(joined, "up --non-interactive"):
			_, _ = inner.Run(ctx, stdin, name, args...)
			return []byte("cloned 11 repos\n"), claudeErr
		case strings.Contains(joined, wsProbeMatch):
			_, _ = inner.Run(ctx, stdin, name, args...)
			probes++
			if probes == 1 || !found {
				return []byte("\n/home/dev/zenify\n"), nil
			}
			return []byte("/home/dev/zenify\n/home/dev/zenify\n"), nil
		case strings.Contains(joined, "infra.json") && !strings.Contains(joined, `cat "$s/.config/infra.json"`):
			_, _ = inner.Run(ctx, stdin, name, args...)
			return nil, infraJSON
		}
		return inner.Run(ctx, stdin, name, args...)
	})
	return rr, claudeErr
}

func TestRemoteUp_WorkspaceOnboardFailsButWorkspaceReady(t *testing.T) {
	rr, claudeErr := onboardFailingRun(t, true, nil, "OK")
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
	rr, claudeErr := onboardFailingRun(t, true, errors.New("exit status 1"), "OK")
	out, _, err := rr.up("box", "", "", "", nil, false)
	if err == nil || !strings.Contains(err.Error(), claudeErr.Error()) {
		t.Fatalf("err = %v, want the onboarding error", err)
	}
	if strings.Contains(out, "workspace changed") || len(rr.interactive) != 0 {
		t.Fatalf("out = %s, interactive = %v", out, rr.interactive)
	}
}

// A clone that failed (network) leaves the pointer and infra.json behind; the
// repos still to clone mean the workspace is not ready for `infra up --local`.
func TestRemoteUp_WorkspaceOnboardFailsReposMissing(t *testing.T) {
	rr, claudeErr := onboardFailingRun(t, true, nil, "CLONE")
	out, _, err := rr.up("box", "", "", "", nil, false)
	if exitcode.Code(err) == 0 || !strings.Contains(err.Error(), claudeErr.Error()) {
		t.Fatalf("err = %v, want the onboarding error", err)
	}
	if strings.Contains(out, "workspace changed") || len(rr.interactive) != 0 {
		t.Fatalf("out = %s, interactive = %v", out, rr.interactive)
	}
}

// A pointer left by an earlier failed clone must not skip onboarding forever.
func TestRemoteUp_WorkspacePointerButReposMissingReonboards(t *testing.T) {
	rr := newRemoteRun(t, "dev", "", remoteRule{match: "up --non-interactive --json", out: planJSON("OK", "CLONE")})
	out, _, err := rr.up("box", "", "", "", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	var apply bool
	for _, c := range rr.runner.joined() {
		if strings.Contains(c, "up --non-interactive --apply --workspace /home/dev/zenify") {
			apply = true
		}
	}
	if !apply || !strings.Contains(out, "workspace changed\n") {
		t.Fatalf("out = %s, calls:\n%s", out, strings.Join(rr.runner.joined(), "\n"))
	}
}

// Every devbox path under the zenify home honours ZENIFY_HOME.
func TestRemoteUp_ProbesHonourZenifyHome(t *testing.T) {
	rr, _ := onboardFailingRun(t, true, nil, "OK")
	if _, _, err := rr.up("box", "", "", "", nil, false); err != nil {
		t.Fatal(err)
	}
	var pointer, infraJSON bool
	for _, c := range rr.runner.joined() {
		if strings.Contains(c, "$HOME/.zenify/") {
			t.Errorf("probe ignores ZENIFY_HOME: %s", c)
		}
		if strings.Contains(c, "h=${ZENIFY_HOME:-$HOME/.zenify}") && strings.Contains(c, `"$h/workspace"`) {
			pointer = true
		}
		if strings.Contains(c, "zh=${ZENIFY_HOME:-$HOME/.zenify}") && strings.Contains(c, `s="$zh/knowledge"`) && strings.Contains(c, `s="$w/docs"`) {
			infraJSON = true
		}
	}
	if !pointer || !infraJSON {
		t.Fatalf("pointer probe %v, infra.json probe %v; calls:\n%s", pointer, infraJSON, strings.Join(rr.runner.joined(), "\n"))
	}
}

// --remote-workspace '~/zenify' names the same directory as the pointer's
// /home/dev/zenify once expanded on the devbox: no warning.
func TestRemoteUp_WorkspaceFlagSameDirNoWarning(t *testing.T) {
	rr := newRemoteRun(t, "dev", "")
	_, errOut, err := rr.up("box", "~/zenify", "", "", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(errOut, "ignored") {
		t.Fatalf("errW = %s", errOut)
	}
	for _, c := range rr.runner.joined() {
		if strings.Contains(c, wsProbeMatch) && !strings.HasSuffix(c, `"$HOME"/zenify`) {
			t.Errorf("workspace probe does not expand the flag on the devbox: %s", c)
		}
	}
}

func TestSelectDevice_InvalidSaved(t *testing.T) {
	d, path := remoteTestDeps(t, "", false)
	bad := `{"devices":[{"name":"box","host":"-oProxyCommand=x","user":"u","port":22}]}`
	if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := d.selectDevice("box", &bytes.Buffer{})
	if exitcode.Code(err) != exitcode.BadArgs || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), `"box"`) {
		t.Fatalf("err = %v", err)
	}
}

// runToolsProbe runs the tools probe in sh with stub commands first on PATH;
// ghHelp is what the stub gh prints for any arguments.
func runToolsProbe(t *testing.T, ghHelp string) string {
	t.Helper()
	dir := t.TempDir()
	for _, c := range []string{"curl", "git", "certutil", "nft", "resolvectl"} {
		if err := os.WriteFile(filepath.Join(dir, c), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil { //nolint:gosec // G306 -- test stub must be executable
			t.Fatal(err)
		}
	}
	gh := "#!/bin/sh\nprintf '%s\\n' " + shellQuote(ghHelp) + "\n"
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(gh), 0o755); err != nil { //nolint:gosec // G306 -- test stub must be executable
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", toolsProbe)
	cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin"}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	return strings.TrimSpace(string(out))
}

// A distro gh without `gh auth token` counts as missing so the official build
// replaces it. An old gh answers `gh auth token --help` with the auth help and
// exit 0 (cobra), so the probe reads the usage line, not the exit code.
func TestToolsProbe_OldGhIsMissing(t *testing.T) {
	if got := runToolsProbe(t, "USAGE\n  gh auth <command> [flags]"); got != "gh" {
		t.Fatalf("old gh: missing = %q, want gh", got)
	}
	if got := runToolsProbe(t, "USAGE\n  gh auth token [flags]"); got != "" {
		t.Fatalf("current gh: missing = %q, want none", got)
	}
}

// nft and resolvectl live in /usr/sbin, which a Debian non-login shell lacks.
func TestToolsProbe_SearchesSbin(t *testing.T) {
	if !strings.HasPrefix(toolsProbe, `PATH="$PATH:/usr/sbin:/sbin"; `) {
		t.Fatalf("tools probe = %s", toolsProbe)
	}
}

// loggedOutPlan is the dry-run plan of a devbox whose gh is not logged in:
// buildPlan returns no repos at all, so "no CLONE" proves nothing.
const loggedOutPlan = `{"schema_version":"1","data":{"account":"","logged_in":false,"repos":[]}}` + "\n"

// applied reports whether the onboarding apply ran.
func (rr *remoteRun) applied() bool {
	for _, c := range rr.runner.joined() {
		if strings.Contains(c, "up --non-interactive --apply") {
			return true
		}
	}
	return false
}

func TestRemoteUp_WorkspaceLoggedOutPlanReonboards(t *testing.T) {
	rr := newRemoteRun(t, "dev", "", remoteRule{match: "up --non-interactive --json", out: loggedOutPlan})
	out, _, err := rr.up("box", "", "", "", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if !rr.applied() || !strings.Contains(out, "workspace changed\n") {
		t.Fatalf("out = %s, calls:\n%s", out, strings.Join(rr.runner.joined(), "\n"))
	}
}

func TestRemoteUp_WorkspaceOnboardFailsLoggedOut(t *testing.T) {
	rr, claudeErr := onboardFailingRun(t, true, nil, "OK")
	inner := rr.d.remote.run
	rr.d.remote.run = runnerFunc(func(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
		if strings.Contains(strings.Join(args, " "), "up --non-interactive --json") {
			_, _ = inner.Run(ctx, stdin, name, args...)
			return []byte(loggedOutPlan), nil
		}
		return inner.Run(ctx, stdin, name, args...)
	})
	out, _, err := rr.up("box", "", "", "", nil, false)
	if exitcode.Code(err) == 0 || !strings.Contains(err.Error(), claudeErr.Error()) || !strings.Contains(err.Error(), "gh is not logged in") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(out, "workspace changed") || len(rr.interactive) != 0 {
		t.Fatalf("out = %s, interactive = %v", out, rr.interactive)
	}
}

// Before any apply, a plan that fails or prints no JSON only means onboarding must run.
func TestRemoteUp_WorkspaceFirstPlanFailureReonboards(t *testing.T) {
	for name, rule := range map[string]remoteRule{
		"error":   {match: "up --non-interactive --json", err: exitErr{1}},
		"no json": {match: "up --non-interactive --json", out: "not json\n"},
	} {
		t.Run(name, func(t *testing.T) {
			rr := newRemoteRun(t, "dev", "", rule)
			out, _, err := rr.up("box", "", "", "", nil, false)
			if err != nil {
				t.Fatal(err)
			}
			if !rr.applied() || !strings.Contains(out, "workspace changed\n") {
				t.Fatalf("out = %s, calls:\n%s", out, strings.Join(rr.runner.joined(), "\n"))
			}
		})
	}
}

// infraJSONProbe must find the store where `infra up --local` does
// (resolveDocsStore): <zenify home>/knowledge when it is a directory, else the
// shallowest repo named docs in the workspace (depth 1 or 2, hidden dirs
// skipped), else <ws>/docs when it is a directory.
func TestInfraJSONProbe_FollowsDocsStoreRule(t *testing.T) {
	cases := []struct {
		name   string
		layout map[string]string // dir (relative to the temp root) -> "repo" | "dir"; a trailing "+" adds .config/infra.json
		want   bool
	}{
		{"knowledge store", map[string]string{"zh/knowledge": "repo+"}, true},
		{"knowledge wins over ws docs", map[string]string{"zh/knowledge": "repo", "my ws/docs": "repo+"}, false},
		{"ws docs repo", map[string]string{"my ws/docs": "repo+"}, true},
		{"ws repos/docs repo", map[string]string{"my ws/repos/docs": "repo+"}, true},
		{"shallowest docs wins", map[string]string{"my ws/docs": "repo", "my ws/repos/docs": "repo+"}, false},
		{"ws docs plain dir", map[string]string{"my ws/docs": "dir+"}, true},
		{"hidden dir skipped", map[string]string{"my ws/.cache/docs": "repo+"}, false},
		{"nothing", map[string]string{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			ws := filepath.Join(root, "my ws")
			if err := os.MkdirAll(ws, 0o750); err != nil {
				t.Fatal(err)
			}
			for dir, kind := range tc.layout {
				p := filepath.Join(root, dir)
				if err := os.MkdirAll(p, 0o750); err != nil {
					t.Fatal(err)
				}
				if strings.HasPrefix(kind, "repo") {
					if err := os.MkdirAll(filepath.Join(p, ".git"), 0o750); err != nil {
						t.Fatal(err)
					}
				}
				if strings.HasSuffix(kind, "+") {
					if err := os.MkdirAll(filepath.Join(p, ".config"), 0o750); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(p, ".config", "infra.json"), []byte("{}"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			cmd := exec.Command("sh", "-c", infraJSONProbe(ws))
			cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + root, "ZENIFY_HOME=" + filepath.Join(root, "zh")}
			out, err := cmd.CombinedOutput()
			if got := err == nil; got != tc.want {
				t.Fatalf("found = %v, want %v (err %v, out %s)", got, tc.want, err, out)
			}
		})
	}
}

// Business rule: after up, the laptop maps every app host of the devbox env to
// the devbox IP and trusts its CA, so a browser on the laptop opens the env;
// it runs after a partial up too, and the up's exit code still wins.
func TestRemoteUp_SetsUpLaptop(t *testing.T) {
	show := `{"domain":"zenify.test","ca":"/home/dev/.zenify/infra/ca.crt","envs":[{"slug":"base","apps":[` +
		`{"svc":"be","url":"https://be.zenify.test","tag":"sha-1"},{"svc":"web","url":"https://web.zenify.test","tag":"sha-2"},` +
		`{"svc":"auth","url":"https://be.zenify.test","tag":"sha-1"},{"svc":"hub","url":"https://hub.zenify.test"}]}]}`
	for _, code := range []int{0, 1} {
		rr := newRemoteRun(t, "dev", "",
			remoteRule{match: "infra show --local --json", out: show},
			remoteRule{match: "cat -- /home/dev/.zenify/infra/ca.crt", out: "PEM"})
		rr.code = code
		var gotIP, gotCA string
		var gotHosts []string
		rr.d.remote.goos = "linux"
		upCode := rr.d.remote.interactive
		rr.d.remote.interactive = func(ctx context.Context, name string, args ...string) (int, error) {
			if name == "sudo" { // the laptop's sudo -v succeeds whatever the up exits
				rr.interactive = append(rr.interactive, append([]string{name}, args...))
				return 0, nil
			}
			return upCode(ctx, name, args...)
		}
		rr.d.remote.laptop = func(_ context.Context, _ infra.Runner, _, _, ip, domain string, hosts []string, ca []byte, sudo func() error) (bool, error) {
			gotIP, gotHosts, gotCA = ip, hosts, string(ca)
			if domain != "zenify.test" {
				t.Errorf("domain = %q", domain)
			}
			if err := sudo(); err != nil { // hosts write
				return false, err
			}
			return true, sudo() // CA write: the password was already asked
		}
		out, _, err := rr.up("box", "", "", "", nil, false)
		if exitcode.Code(err) != code {
			t.Fatalf("code %d: err = %v", code, err)
		}
		// hub has no tag (never deployed): no ingress, so no hosts line
		if gotIP != "10.0.0.5" || gotCA != "PEM" || strings.Join(gotHosts, ",") != "be.zenify.test,web.zenify.test" {
			t.Fatalf("code %d: ip=%q hosts=%v ca=%q", code, gotIP, gotHosts, gotCA)
		}
		n := 0
		for _, c := range rr.interactive {
			if strings.Join(c, " ") == "sudo -v" {
				n++
			}
		}
		if n != 1 {
			t.Errorf("code %d: sudo -v ran %d times, want once: %v", code, n, rr.interactive)
		}
		if code == 0 && !strings.Contains(out, "laptop changed") {
			t.Errorf("out lacks the laptop step:\n%s", out)
		}
	}
}

// Business rule: off Linux the laptop is not touched; the hosts lines to add
// by hand are printed instead.
func TestRemoteUp_LaptopNonLinuxPrintsHosts(t *testing.T) {
	rr := newRemoteRun(t, "dev", "",
		remoteRule{match: "infra show --local --json", out: `{"ca":"/c.crt","envs":[{"apps":[{"svc":"web","url":"https://web.zenify.test","tag":"t"}]}]}`})
	rr.d.remote.goos = "darwin"
	called := false
	rr.d.remote.laptop = func(context.Context, infra.Runner, string, string, string, string, []string, []byte, func() error) (bool, error) {
		called = true
		return true, nil
	}
	out, _, err := rr.up("box", "", "", "", nil, false)
	if err != nil || called {
		t.Fatalf("err=%v laptop called=%v", err, called)
	}
	if !strings.Contains(out, "10.0.0.5 web.zenify.test") {
		t.Errorf("out lacks the hosts line:\n%s", out)
	}
}
