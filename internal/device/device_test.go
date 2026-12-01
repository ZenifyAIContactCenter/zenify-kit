package device

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSave_FileIs0600NoPassword(t *testing.T) {
	p := filepath.Join(t.TempDir(), FileName)
	if err := Save(p, Device{Name: "box", Host: "10.0.0.5", User: "dev", Port: 22}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("mode = %o, want 600", got)
	}
	data, _ := os.ReadFile(p)
	if strings.Contains(strings.ToLower(string(data)), "password") {
		t.Errorf("file mentions password: %s", data)
	}
}

func TestSave_ReplacesByName(t *testing.T) {
	p := filepath.Join(t.TempDir(), FileName)
	for _, port := range []int{22, 2222} {
		if err := Save(p, Device{Name: "box", Host: "10.0.0.5", User: "dev", Port: port}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Port != 2222 {
		t.Errorf("got %+v, want one device with port 2222", got)
	}
}

func TestSave_SortedByName(t *testing.T) {
	p := filepath.Join(t.TempDir(), FileName)
	for _, n := range []string{"zeta", "alpha"} {
		if err := Save(p, Device{Name: n, Host: "h", User: "u", Port: 22}); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := Load(p)
	if len(got) != 2 || got[0].Name != "alpha" || got[1].Name != "zeta" {
		t.Errorf("got %+v, want alpha then zeta", got)
	}
}

func TestLoad_Missing(t *testing.T) {
	got, err := Load(filepath.Join(t.TempDir(), FileName))
	if got != nil || err != nil {
		t.Errorf("got %v, %v; want nil, nil", got, err)
	}
}

func TestLoad_CorruptNamesPath(t *testing.T) {
	p := filepath.Join(t.TempDir(), FileName)
	if err := os.WriteFile(p, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load(p)
	if err == nil || !strings.Contains(err.Error(), p) {
		t.Errorf("err = %v, want it to name %s", err, p)
	}
}

func TestDeviceValidate(t *testing.T) {
	ok := Device{Name: "box", Host: "10.0.0.5", User: "dev", Port: 22, Key: "/home/u/.ssh/id"}
	cases := []struct {
		name    string
		mutate  func(*Device)
		wantErr bool
	}{
		{"valid", func(*Device) {}, false},
		{"valid without key", func(d *Device) { d.Key = "" }, false},
		{"user option injection", func(d *Device) { d.User = "-oProxyCommand=x" }, true},
		{"host with semicolon", func(d *Device) { d.Host = "a;b" }, true},
		{"port zero", func(d *Device) { d.Port = 0 }, true},
		{"port too big", func(d *Device) { d.Port = 65536 }, true},
		{"relative key", func(d *Device) { d.Key = "rel/key" }, true},
		{"empty name", func(d *Device) { d.Name = "" }, true},
	}
	for _, c := range cases {
		d := ok
		c.mutate(&d)
		if err := d.Validate(); (err != nil) != c.wantErr {
			t.Errorf("%s: err = %v, wantErr %v", c.name, err, c.wantErr)
		}
	}
}

func TestDeviceSSHArgs(t *testing.T) {
	d := Device{Name: "box", Host: "10.0.0.5", User: "dev", Port: 2222, Key: "/k/id"}
	want := []string{"-p", "2222", "-i", "/k/id", "-o", "StrictHostKeyChecking=accept-new", "-o", "ConnectTimeout=10", "-o", "ServerAliveInterval=15", "-o", "BatchMode=yes", "--", "dev@10.0.0.5"}
	if got := d.SSHArgs(false); !reflect.DeepEqual(got, want) {
		t.Errorf("tty=false: got %v, want %v", got, want)
	}
	tty := d.SSHArgs(true)
	has := func(s string) bool {
		for _, a := range tty {
			if a == s {
				return true
			}
		}
		return false
	}
	if !has("-t") || has("BatchMode=yes") {
		t.Errorf("tty=true: got %v, want -t and no BatchMode", tty)
	}
	if tty[len(tty)-2] != "--" || tty[len(tty)-1] != "dev@10.0.0.5" {
		t.Errorf("tty=true: tail = %v", tty[len(tty)-2:])
	}
}
