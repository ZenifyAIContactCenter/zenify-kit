package infra

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Business rule: the laptop's /etc/hosts gains one block per devbox, a rerun
// replaces that block instead of stacking a copy (even when an editor left
// \r or spaces on a marker), and lines the user wrote stay.
func TestHostsWithDevbox(t *testing.T) {
	cur := "127.0.0.1 localhost\n10.0.0.9 nas\n"
	got, err := HostsWithDevbox([]byte(cur), "devbox", "192.168.1.90", []string{"be.zenify.test", "web.zenify.test"})
	if err != nil {
		t.Fatal(err)
	}
	want := cur + "# BEGIN zenify devbox devbox\n192.168.1.90 be.zenify.test\n192.168.1.90 web.zenify.test\n# END zenify devbox devbox\n"
	if string(got) != want {
		t.Fatalf("first:\n%s\nwant:\n%s", got, want)
	}
	edited := strings.Replace(string(got), "# BEGIN zenify devbox devbox\n", "# BEGIN zenify devbox devbox \r\n", 1) + "10.0.0.7 printer\n"
	again, err := HostsWithDevbox([]byte(edited), "devbox", "192.168.1.91", []string{"hub.zenify.test"})
	if err != nil {
		t.Fatal(err)
	}
	want = cur + "10.0.0.7 printer\n# BEGIN zenify devbox devbox\n192.168.1.91 hub.zenify.test\n# END zenify devbox devbox\n"
	if string(again) != want {
		t.Fatalf("rerun:\n%s\nwant:\n%s", again, want)
	}
}

// Business rule: the user's hosts file is never damaged: a block missing its
// END marker is not "fixed" by dropping the lines after it, and a host or IP
// that is not well formed can never add a line of its own.
func TestHostsWithDevboxRefusesBadInput(t *testing.T) {
	unterminated := "127.0.0.1 localhost\n# BEGIN zenify devbox devbox\n1.2.3.4 a.test\n10.0.0.9 nas\n"
	if _, err := HostsWithDevbox([]byte(unterminated), "devbox", "192.168.1.90", []string{"be.zenify.test"}); err == nil {
		t.Error("unterminated block accepted")
	}
	if _, err := HostsWithDevbox(nil, "devbox", "192.168.1.90", []string{"be.zenify.test\n0.0.0.0 evil.test"}); err == nil {
		t.Error("host with a newline accepted")
	}
	if _, err := HostsWithDevbox(nil, "devbox", "devbox.lan", []string{"be.zenify.test"}); err == nil {
		t.Error("non-IP address accepted")
	}
}

// laptopFake runs SetupLaptop against fake files: tee/mv/chmod land in files,
// update-ca-trust regenerates the fake bundle from the anchors, sudoCalls
// counts the password prompts.
type laptopFake struct {
	files     map[string]string
	r         *fakeRunner
	sudoCalls int
}

func newLaptopFake(t *testing.T, tools ...string) *laptopFake {
	t.Helper()
	f := &laptopFake{files: map[string]string{hostsFile: "127.0.0.1 localhost\n"}}
	hf := writable(f.files)
	f.r = &fakeRunner{respond: func(c call) ([]byte, error) {
		if c.name == "sudo" && (c.args[0] == "update-ca-trust" || c.args[0] == "update-ca-certificates") {
			var all []string
			for p, v := range f.files {
				if strings.HasSuffix(p, ".crt") {
					all = append(all, v)
				}
			}
			return nil, os.WriteFile(caBundlePath, []byte(strings.Join(all, "")), 0o600)
		}
		return hf(c)
	}}
	oldLook, oldRead := laptopLookPath, laptopReadFile
	t.Cleanup(func() {
		laptopLookPath, laptopReadFile = oldLook, oldRead
		_ = os.WriteFile(caBundlePath, nil, 0o600)
	})
	laptopLookPath = func(name string) (string, error) {
		for _, tool := range tools {
			if tool == name {
				return "/usr/bin/" + name, nil
			}
		}
		return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
	}
	laptopReadFile = func(p string) ([]byte, error) {
		v, ok := f.files[p]
		if !ok {
			return nil, os.ErrNotExist
		}
		return []byte(v), nil
	}
	return f
}

func (f *laptopFake) setup(t *testing.T, name string, hosts []string) bool {
	t.Helper()
	changed, err := SetupLaptop(context.Background(), f.r, t.TempDir(), name, "192.168.1.90", "zenify.test", hosts, []byte(testPEM),
		func() error { f.sudoCalls++; return nil })
	if err != nil {
		t.Fatal(err)
	}
	return changed
}

// Business rule: an Arch/Omarchy laptop trusts the devbox CA through
// update-ca-trust; a rerun with nothing to change asks for no sudo password;
// /etc/hosts stays world-readable.
func TestSetupLaptopArch(t *testing.T) {
	f := newLaptopFake(t, "update-ca-trust")
	if !f.setup(t, "devbox", []string{"be.zenify.test"}) {
		t.Fatal("first run reported no change")
	}
	anchor := "/etc/ca-certificates/trust-source/anchors/zenify-devbox-devbox.crt"
	if f.files[anchor] != testPEM || !f.r.ran("sudo update-ca-trust") || f.r.ran("sudo update-ca-certificates") {
		t.Fatalf("files=%v calls=%v", f.files, f.r.calls)
	}
	if !strings.Contains(f.files[hostsFile], "192.168.1.90 be.zenify.test") || !f.r.ran("sudo chmod 0644 "+hostsFile) {
		t.Fatalf("hosts=%q calls=%v", f.files[hostsFile], f.r.calls)
	}
	if f.sudoCalls == 0 {
		t.Error("files changed without asking for sudo first")
	}
	f.r.calls, f.sudoCalls = nil, 0
	if f.setup(t, "devbox", []string{"be.zenify.test"}) || f.sudoCalls != 0 || len(f.r.calls) != 0 {
		t.Fatalf("rerun changed something or asked sudo: sudo=%d calls=%v", f.sudoCalls, f.r.calls)
	}
}

// Business rule: a CA whose earlier update-ca-trust failed (anchor written,
// bundle stale) is trusted on the next run instead of being reported as done.
func TestSetupLaptopRetriesStaleBundle(t *testing.T) {
	f := newLaptopFake(t, "update-ca-trust")
	f.setup(t, "devbox", []string{"be.zenify.test"})
	if err := os.WriteFile(caBundlePath, nil, 0o600); err != nil { // the update failed
		t.Fatal(err)
	}
	f.r.calls = nil
	if !f.setup(t, "devbox", []string{"be.zenify.test"}) || !f.r.ran("sudo update-ca-trust") {
		t.Fatalf("stale bundle not repaired: %v", f.r.calls)
	}
}

// Business rule: each devbox keeps its own CA on the laptop, so setting up a
// second devbox never stops the first one's HTTPS from being trusted.
func TestSetupLaptopPerDeviceCA(t *testing.T) {
	f := newLaptopFake(t, "update-ca-certificates")
	f.setup(t, "a", []string{"be.zenify.test"})
	f.setup(t, "b", []string{"web.zenify.test"})
	for _, n := range []string{"a", "b"} {
		if f.files["/usr/local/share/ca-certificates/zenify-devbox-"+n+".crt"] != testPEM {
			t.Errorf("CA of devbox %s missing: %v", n, f.files)
		}
	}
	if !strings.Contains(f.files[hostsFile], "# BEGIN zenify devbox a") || !strings.Contains(f.files[hostsFile], "# BEGIN zenify devbox b") {
		t.Errorf("hosts lost a block:\n%s", f.files[hostsFile])
	}
}

// Business rule: the devbox may only point names of its own env domain at
// itself; any other name (a bank, GitHub) never reaches /etc/hosts.
func TestSetupLaptopRejectsHostOutsideDomain(t *testing.T) {
	f := newLaptopFake(t, "update-ca-trust")
	_, err := SetupLaptop(context.Background(), f.r, t.TempDir(), "devbox", "192.168.1.90", "zenify.test",
		[]string{"be.zenify.test", "github.com"}, []byte(testPEM), func() error { return nil })
	if err == nil || len(f.r.calls) != 0 {
		t.Fatalf("err=%v calls=%v", err, f.r.calls)
	}
	// a devbox reporting a real domain as its own cannot claim it either
	_, err = SetupLaptop(context.Background(), f.r, t.TempDir(), "devbox", "192.168.1.90", "github.com",
		[]string{"github.com"}, []byte(testPEM), func() error { return nil })
	if err == nil || len(f.r.calls) != 0 {
		t.Fatalf("non-.test domain: err=%v calls=%v", err, f.r.calls)
	}
}

// Business rule: a CA that is not one well-formed certificate never reaches
// the laptop's trust store.
func TestInstallLaptopCARejectsBadPEM(t *testing.T) {
	f := newLaptopFake(t, "update-ca-trust")
	_, err := InstallLaptopCA(context.Background(), f.r, t.TempDir(), "devbox", []byte("not a cert"), func() error { return nil })
	if err == nil || len(f.r.calls) != 0 {
		t.Fatalf("err=%v calls=%v", err, f.r.calls)
	}
}
