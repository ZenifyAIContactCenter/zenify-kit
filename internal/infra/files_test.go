package infra

import (
	"os"
	"path/filepath"
	"testing"
)

// The accounts file holds passwords: only its owner may read it or list its directory.
func TestSaveEnvAccounts_OwnerOnlyAndReadsBack(t *testing.T) {
	home := t.TempDir()
	data := []byte(`{"sale":{"domain":"d","email":"e","password":"p"}}`)
	path, err := SaveEnvAccounts(home, "x", data)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, ".zenify", "infra", "envs", "x", "accounts.json"); path != want {
		t.Errorf("path = %s, want %s", path, want)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("file mode = %o, want 600", fi.Mode().Perm())
	}
	di, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if di.Mode().Perm() != 0o700 {
		t.Errorf("dir mode = %o, want 700", di.Mode().Perm())
	}
	got, err := os.ReadFile(path) //nolint:gosec // G304 -- test temp path
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(data) {
		t.Errorf("content = %s", got)
	}
}

// rm of an env that never wrote an accounts file must not fail.
func TestRemoveEnvAccounts_MissingIsOK(t *testing.T) {
	if err := RemoveEnvAccounts(t.TempDir(), "x"); err != nil {
		t.Fatal(err)
	}
}

func TestRemoveEnvAccounts_RemovesEnvDir(t *testing.T) {
	home := t.TempDir()
	path, err := SaveEnvAccounts(home, "x", []byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	if err := RemoveEnvAccounts(home, "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Errorf("env dir still there: %v", err)
	}
}
