package cli

import (
	"bytes"
	"os"
	"path/filepath"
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
