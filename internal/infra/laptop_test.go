package infra

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
	// a host named only in a comment is no conflicting mapping
	if _, err := HostsWithDevbox([]byte("127.0.0.1 localhost # be.zenify.test\n# 10.0.0.1 be.zenify.test\n"), "devbox", "192.168.1.90", []string{"be.zenify.test"}); err != nil {
		t.Errorf("comment read as a mapping: %v", err)
	}
}

// laptopFake runs SetupLaptop against fake files: tee/mv/chmod land in files,
// the store tool regenerates that store's fake bundle from its anchors,
// sudoCalls counts the password prompts. tools are the commands installed.
type laptopFake struct {
	files     map[string]string
	r         *fakeRunner
	sudoCalls int
	nss       map[string]string // NSS DB ("sql:<dir>") → PEM under our nickname
}

func newLaptopFake(t *testing.T, tools ...string) *laptopFake {
	t.Helper()
	dir := t.TempDir()
	stores := []laptopTrustStore{
		{"Arch", "update-ca-trust", "/arch/anchors", filepath.Join(dir, "arch-bundle.pem"), true},
		{"Debian", "update-ca-certificates", "/deb/anchors", filepath.Join(dir, "deb-bundle.pem"), false},
	}
	f := &laptopFake{files: map[string]string{hostsFile: "127.0.0.1 localhost\n"}, nss: map[string]string{}}
	inner := writable(f.files)
	f.r = &fakeRunner{respond: func(c call) ([]byte, error) {
		for _, st := range stores {
			if c.name == "sudo" && c.args[0] == st.tool {
				var all []string
				for p, v := range f.files {
					if strings.HasPrefix(p, st.dir+"/") {
						all = append(all, v)
					}
				}
				return nil, os.WriteFile(st.bundle, []byte(strings.Join(all, "")), 0o600)
			}
		}
		if c.name == "certutil" {
			db := c.args[2]
			switch c.args[0] {
			case "-L":
				if f.nss[db] == "" {
					return nil, codedErr{"certutil: Could not find cert", 255}
				}
				return []byte(f.nss[db]), nil
			case "-A":
				f.nss[db] = c.stdin
			}
			return nil, nil
		}
		return inner(c)
	}}
	oldStores, oldLook, oldRead, oldIsDir := laptopTrustStores, laptopLookPath, laptopReadFile, laptopIsDir
	t.Cleanup(func() {
		laptopTrustStores, laptopLookPath, laptopReadFile, laptopIsDir = oldStores, oldLook, oldRead, oldIsDir
	})
	laptopTrustStores = stores
	laptopIsDir = func(string) bool { return true }
	laptopLookPath = func(name string) (string, error) {
		if slices.Contains(tools, name) {
			return "/usr/bin/" + name, nil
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
	anchor := "/arch/anchors/zenify-devbox-devbox.crt"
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
	if err := os.WriteFile(laptopTrustStores[0].bundle, nil, 0o600); err != nil { // the update failed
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
	f := newLaptopFake(t, "update-ca-trust")
	if _, err := SetupLaptop(context.Background(), f.r, t.TempDir(), "a", "192.168.1.90", "a.test", []string{"be.a.test"}, []byte(testPEM), func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := SetupLaptop(context.Background(), f.r, t.TempDir(), "b", "192.168.1.91", "b.test", []string{"be.b.test"}, []byte(testPEM), func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"a", "b"} {
		if f.files["/arch/anchors/zenify-devbox-"+n+".crt"] != testPEM || !strings.Contains(f.files[hostsFile], "# BEGIN zenify devbox "+n) {
			t.Errorf("devbox %s lost its CA or hosts block: %v", n, f.files)
		}
	}
}

// Business rule: two devboxes on the same domain never leave one host name
// pointing at two addresses (the first would win and the second devbox would
// look broken): the second setup stops and says how to fix it.
func TestSetupLaptopRefusesHostOfAnotherDevbox(t *testing.T) {
	f := newLaptopFake(t, "update-ca-trust")
	f.setup(t, "a", []string{"be.zenify.test"})
	before := f.files[hostsFile]
	_, err := SetupLaptop(context.Background(), f.r, t.TempDir(), "b", "192.168.1.91", "zenify.test", []string{"be.zenify.test"}, []byte(testPEM), func() error { return nil })
	if err == nil || !strings.Contains(err.Error(), "--domain") || f.files[hostsFile] != before {
		t.Fatalf("err=%v hosts changed=%v", err, f.files[hostsFile] != before)
	}
}

// Business rule: on Debian/Ubuntu, Chrome and Firefox read only their NSS
// store, so without certutil the step fails before changing anything instead
// of reporting the CA trusted; with certutil the CA lands in NSS too.
func TestSetupLaptopDebianNeedsCertutil(t *testing.T) {
	f := newLaptopFake(t, "update-ca-certificates")
	_, err := InstallLaptopCA(context.Background(), f.r, t.TempDir(), "devbox", []byte(testPEM), func() error { return nil })
	if err == nil || !strings.Contains(err.Error(), "libnss3-tools") || len(f.r.calls) != 0 {
		t.Fatalf("err=%v calls=%v", err, f.r.calls)
	}
	f = newLaptopFake(t, "update-ca-certificates", "certutil")
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".pki", "nssdb"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".pki", "nssdb", "cert9.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallLaptopCA(context.Background(), f.r, home, "devbox", []byte(testPEM), func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if f.files["/deb/anchors/zenify-devbox-devbox.crt"] != testPEM || f.nss["sql:"+filepath.Join(home, ".pki", "nssdb")] != testPEM {
		t.Fatalf("anchor=%q nss=%v", f.files["/deb/anchors/zenify-devbox-devbox.crt"], f.nss)
	}
}

// Business rule: a long but valid env domain still gets its hosts: the
// prefix room kept for domains does not apply to a full host name.
func TestHostsWithDevboxAcceptsLongHost(t *testing.T) {
	domain := strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + "." + strings.Repeat("c", 55) + ".test"
	if _, err := HostsWithDevbox(nil, "devbox", "192.168.1.90", []string{"be." + domain}); err != nil {
		t.Fatal(err)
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

// Business rule: Firefox keeps its own NSS store per profile, so on a laptop
// with certutil every Firefox profile trusts the devbox CA, not only Chrome.
func TestSetupLaptopTrustsFirefoxProfiles(t *testing.T) {
	f := newLaptopFake(t, "update-ca-certificates", "certutil")
	home := t.TempDir()
	prof := filepath.Join(home, ".mozilla", "firefox", "abc.default-release")
	if err := os.MkdirAll(prof, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(prof, "cert9.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallLaptopCA(context.Background(), f.r, home, "devbox", []byte(testPEM), func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if !f.r.ran("certutil -A -d sql:"+prof) || !f.r.ran("certutil -A -d sql:"+filepath.Join(home, ".pki", "nssdb")) {
		t.Fatalf("Firefox profile or shared NSS DB not updated: %v", f.r.calls)
	}
}

// Business rule: a laptop whose CA step would be refused (Debian without
// certutil) is left untouched: /etc/hosts never points at a devbox whose
// HTTPS the browsers would reject.
func TestSetupLaptopRefusesBeforeTouchingHosts(t *testing.T) {
	f := newLaptopFake(t, "update-ca-certificates")
	before := f.files[hostsFile]
	asked := false
	_, err := SetupLaptop(context.Background(), f.r, t.TempDir(), "devbox", "192.168.1.90", "zenify.test", []string{"be.zenify.test"}, []byte(testPEM),
		func() error { asked = true; return nil })
	if err == nil || asked || f.files[hostsFile] != before || len(f.r.calls) != 0 {
		t.Fatalf("err=%v sudo=%v hosts changed=%v calls=%v", err, asked, f.files[hostsFile] != before, f.r.calls)
	}
}

// Business rule: host names match case-insensitively, so an upper-case line
// pointing the same name elsewhere is still caught as a conflict.
func TestHostsWithDevboxConflictIgnoresCase(t *testing.T) {
	if _, err := HostsWithDevbox([]byte("192.168.1.91 BE.ZENIFY.TEST\n"), "devbox", "192.168.1.90", []string{"be.zenify.test"}); err == nil {
		t.Fatal("upper-case conflicting mapping not caught")
	}
}
