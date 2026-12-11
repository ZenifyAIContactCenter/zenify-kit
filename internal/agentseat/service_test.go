package agentseat

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	want, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("%s mismatch:\n%s", name, got)
	}
}

func TestUnitFileLinux(t *testing.T) {
	path, body := UnitFile("linux", "/usr/local/bin/zenify", "/home/u")
	if path != "/home/u/.config/systemd/user/zenify-agent.service" {
		t.Fatal(path)
	}
	golden(t, "zenify-agent.service.golden", body)
}

func TestUnitFileDarwin(t *testing.T) {
	path, body := UnitFile("darwin", "/usr/local/bin/zenify", "/Users/u")
	if path != "/Users/u/Library/LaunchAgents/vn.zenify.agent.plist" {
		t.Fatal(path)
	}
	golden(t, "vn.zenify.agent.plist.golden", body)
}

func TestUnitFileQuoting(t *testing.T) {
	_, b := UnitFile("linux", "/opt/my dir/zenify", "/h")
	if !strings.Contains(string(b), `ExecStart="/opt/my dir/zenify" agent serve`) {
		t.Fatalf("%s", b)
	}
	_, b = UnitFile("darwin", "/opt/a&b/zenify", "/h")
	if !strings.Contains(string(b), "/opt/a&amp;b/zenify") {
		t.Fatalf("%s", b)
	}
	if p, b := UnitFile("windows", "x", "/h"); p != "" || b != nil {
		t.Fatal("unsupported os must return empty")
	}
}

func TestInstallStopCmds(t *testing.T) {
	lp := "/home/u/.config/systemd/user/zenify-agent.service"
	if got := InstallCmds("linux", lp, 1000); !reflect.DeepEqual(got, [][]string{
		{"systemctl", "--user", "daemon-reload"},
		{"systemctl", "--user", "enable", "--now", "zenify-agent"},
	}) {
		t.Fatal(got)
	}
	if got := StopCmds("linux", lp, 1000); !reflect.DeepEqual(got, [][]string{
		{"systemctl", "--user", "disable", "--now", "zenify-agent"},
	}) {
		t.Fatal(got)
	}
	pp := "/Users/u/Library/LaunchAgents/vn.zenify.agent.plist"
	if got := InstallCmds("darwin", pp, 501); !reflect.DeepEqual(got, [][]string{
		{"launchctl", "bootstrap", "gui/501", pp},
	}) {
		t.Fatal(got)
	}
	if got := StopCmds("darwin", pp, 501); !reflect.DeepEqual(got, [][]string{
		{"launchctl", "bootout", "gui/501", pp},
	}) {
		t.Fatal(got)
	}
	if InstallCmds("windows", "x", 1) != nil || StopCmds("windows", "x", 1) != nil {
		t.Fatal("unsupported os must return nil")
	}
}

func TestUnitFileLinuxKeepsSessionsAcrossRestart(t *testing.T) {
	_, body := UnitFile("linux", "/usr/local/bin/zenify", "/home/u")
	if !strings.Contains(string(body), "\nKillMode=process\n") {
		t.Fatalf("%s", body)
	}
}

func TestPreInstallCmds(t *testing.T) {
	pp := "/Users/u/Library/LaunchAgents/vn.zenify.agent.plist"
	if got := PreInstallCmds("darwin", pp, 501); !reflect.DeepEqual(got, [][]string{{"launchctl", "bootout", "gui/501", pp}}) {
		t.Fatal(got)
	}
	if PreInstallCmds("linux", "x", 1) != nil {
		t.Fatal("linux needs no pre-install command")
	}
}
