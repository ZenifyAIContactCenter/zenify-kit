package agentseat

import (
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func baseOpts() SettingsOptions {
	return SettingsOptions{
		Worktree: "/w/wt", GitCommonDir: "/w/repo/.git", OutDir: "/w/out",
		Home: "/home/u", ExtraWrite: []string{"/home/u/.cache/go-build"},
		RunID: "run-1", Exe: "/usr/local/bin/zenify", Sandbox: true,
	}
}

func decode(t *testing.T, b []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, b)
	}
	return m
}

func TestSessionSettingsSandboxOn(t *testing.T) {
	b, err := SessionSettings(baseOpts())
	if err != nil {
		t.Fatal(err)
	}
	m := decode(t, b)
	sb := m["sandbox"].(map[string]any)
	if sb["enabled"] != true || sb["failIfUnavailable"] != true || sb["allowUnsandboxedCommands"] != false {
		t.Fatalf("sandbox flags: %v", sb)
	}
	var got []string
	for _, v := range sb["filesystem"].(map[string]any)["allowWrite"].([]any) {
		got = append(got, v.(string))
	}
	want := []string{"/w/wt", "/w/repo/.git", "/w/out", "/home/u/.zenify/await", "/home/u/.cache/go-build"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("allowWrite = %v, want %v", got, want)
	}
}

func TestSessionSettingsSandboxOff(t *testing.T) {
	o := baseOpts()
	o.Sandbox = false
	b, _ := SessionSettings(o)
	sb := decode(t, b)["sandbox"].(map[string]any)
	if sb["enabled"] != false {
		t.Fatalf("enabled = %v", sb["enabled"])
	}
	if _, ok := sb["filesystem"]; ok {
		t.Fatal("filesystem must be absent when sandbox off")
	}
}

func TestSessionSettingsDenyExact(t *testing.T) {
	b, _ := SessionSettings(baseOpts())
	perm := decode(t, b)["permissions"].(map[string]any)
	var got []string
	for _, v := range perm["deny"].([]any) {
		got = append(got, v.(string))
	}
	want := []string{"Bash(ssh:*)", "Bash(scp:*)", "Bash(git push * staging*)", "Bash(git push * main*)",
		"Bash(git push * develop*)", "Bash(gh pr merge:*)", "Bash(zenify data run * --write*)"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("deny = %v", got)
	}
}

func TestSessionSettingsHooks(t *testing.T) {
	b, _ := SessionSettings(baseOpts())
	hooks := decode(t, b)["hooks"].(map[string]any)
	pre := hooks["PreToolUse"].([]any)[0].(map[string]any)
	if pre["matcher"] != "Edit|Write|MultiEdit|NotebookEdit" {
		t.Fatalf("matcher %v", pre["matcher"])
	}
	cmd := pre["hooks"].([]any)[0].(map[string]any)["command"]
	if cmd != "/usr/local/bin/zenify agent guard --run run-1" {
		t.Fatalf("guard cmd %v", cmd)
	}
	stop := hooks["Stop"].([]any)[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)["command"]
	if stop != "/usr/local/bin/zenify agent report --run run-1" {
		t.Fatalf("stop cmd %v", stop)
	}
}

func TestHookCommandShellSafe(t *testing.T) {
	o := baseOpts()
	o.Exe = "/tmp/my dir/it's $x/zenify"
	o.RunID = "r;touch pwned"
	got := hookCommand(o.Exe, "guard", o.RunID)
	out, err := exec.Command("sh", "-c", "set -- "+strings.SplitN(got, " agent ", 2)[0]+"; printf %s \"$1\"").Output()
	if err != nil || string(out) != o.Exe {
		t.Fatalf("exe not preserved: %q %v (cmd %s)", out, err, got)
	}
	out, _ = exec.Command("sh", "-c", "set -- "+strings.SplitN(got, "--run ", 2)[1]+"; printf %s \"$1\"").Output()
	if string(out) != o.RunID {
		t.Fatalf("run id not preserved: %q", out)
	}
}

func TestSessionSettingsEscapesPaths(t *testing.T) {
	o := baseOpts()
	o.Worktree = `/w/we"ird\ path`
	b, _ := SessionSettings(o)
	m := decode(t, b)
	first := m["sandbox"].(map[string]any)["filesystem"].(map[string]any)["allowWrite"].([]any)[0]
	if first != o.Worktree {
		t.Fatalf("got %v", first)
	}
}

func TestSandboxAvailable(t *testing.T) {
	found := func(string) (string, error) { return "/usr/bin/x", nil }
	missing := func(n string) (string, error) {
		if n == "socat" {
			return "", errors.New("nf")
		}
		return "/usr/bin/x", nil
	}
	probe := func(v string) func(string) (string, error) {
		return func(string) (string, error) { return v, nil }
	}
	noFile := func(string) (string, error) { return "", errors.New("enoent") }
	cases := []struct {
		name  string
		goos  string
		probe func(string) (string, error)
		look  func(string) (string, error)
		ok    bool
		why   string
	}{
		{"darwin", "darwin", noFile, missing, true, ""},
		{"linux ok", "linux", probe("0\n"), found, true, ""},
		{"linux no sysctl", "linux", noFile, found, true, ""},
		{"linux missing", "linux", probe("0"), missing, false, "socat missing"},
		{"linux apparmor", "linux", probe("1\n"), found, false, "apparmor restricts user namespaces"},
		{"windows", "windows", noFile, found, false, "unsupported os"},
	}
	for _, c := range cases {
		ok, why := SandboxAvailable(c.goos, c.probe, c.look)
		if ok != c.ok || (!ok && why != c.why) {
			t.Errorf("%s: got %v %q", c.name, ok, why)
		}
	}
}

func TestSessionSettingsGuardsBash(t *testing.T) {
	b, _ := SessionSettings(baseOpts())
	pre := decode(t, b)["hooks"].(map[string]any)["PreToolUse"].([]any)
	g := pre[1].(map[string]any)
	if g["matcher"] != "Bash" {
		t.Fatalf("matcher %v", g["matcher"])
	}
	if cmd := g["hooks"].([]any)[0].(map[string]any)["command"]; cmd != "/usr/local/bin/zenify agent guard --run run-1" {
		t.Fatalf("guard cmd %v", cmd)
	}
}

func TestSessionSettingsAwaitDirOverridesHome(t *testing.T) {
	o := baseOpts()
	o.AwaitDir = "/zh/await"
	b, _ := SessionSettings(o)
	fs := decode(t, b)["sandbox"].(map[string]any)["filesystem"].(map[string]any)["allowWrite"].([]any)
	got := map[any]bool{}
	for _, p := range fs {
		got[p] = true
	}
	if !got["/zh/await"] || got["/home/u/.zenify/await"] {
		t.Fatalf("allowWrite %v", fs)
	}
}
