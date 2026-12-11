package agentseat

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMachineRoundTripPerms(t *testing.T) {
	home := t.TempDir()
	if _, ok, err := Load(home); ok || err != nil {
		t.Fatalf("empty home: ok=%v err=%v", ok, err)
	}
	want := Machine{ID: "m_1", Secret: "s3cret", Name: "box"}
	if err := Save(home, want); err != nil {
		t.Fatal(err)
	}
	got, ok, err := Load(home)
	if err != nil || !ok || got != want {
		t.Fatalf("got=%+v ok=%v err=%v", got, ok, err)
	}
	fi, _ := os.Stat(filepath.Join(Dir(home), "machine.json"))
	di, _ := os.Stat(Dir(home))
	if fi.Mode().Perm() != 0o600 || di.Mode().Perm() != 0o700 {
		t.Fatalf("file %v dir %v", fi.Mode().Perm(), di.Mode().Perm())
	}
	if err := Remove(home); err != nil {
		t.Fatal(err)
	}
	if err := Remove(home); err != nil {
		t.Fatalf("second remove: %v", err)
	}
	if _, ok, _ := Load(home); ok {
		t.Fatal("still there")
	}
}

func TestStateRoundTrip(t *testing.T) {
	home := t.TempDir()
	if _, ok, err := LoadState(home); ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	want := State{Polling: true, Sandbox: "on", RunID: "r1", Tmux: "zenie-r1", Worktree: "/w", UpdatedAt: time.Unix(100, 0).UTC()}
	if err := SaveState(home, want); err != nil {
		t.Fatal(err)
	}
	got, ok, err := LoadState(home)
	if err != nil || !ok || got != want {
		t.Fatalf("got=%+v ok=%v err=%v", got, ok, err)
	}
}
