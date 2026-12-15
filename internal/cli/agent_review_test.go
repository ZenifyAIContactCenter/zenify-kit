package cli

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/agentseat"
)

func swapAgentExec(t *testing.T, goos string, f func(argv []string, w io.Writer) error) {
	t.Helper()
	savedExec, savedOS, savedExe, savedUID := agentExec, agentGOOS, agentExe, agentUID
	agentExec, agentGOOS, agentUID = f, goos, func() int { return 501 }
	agentExe = func() (string, error) { return "/opt/zenify", nil }
	t.Cleanup(func() { agentExec, agentGOOS, agentExe, agentUID = savedExec, savedOS, savedExe, savedUID })
}

func TestAgentInstallPassesPathManifestAndOverlayToTheUnit(t *testing.T) {
	home := agentHomeFor(t)
	var ran [][]string
	swapAgentExec(t, "linux", func(argv []string, _ io.Writer) error { ran = append(ran, argv); return nil })
	t.Setenv("PATH", "/home/u/.local/bin:/usr/bin")
	if _, _, err := execCmd(newAgentCmd(), "install", "--manifest", "m.yaml", "--overlay", "/abs/o.yaml"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(home, ".config", "systemd", "user", "zenify-agent.service"))
	if err != nil {
		t.Fatal(err)
	}
	abs, _ := filepath.Abs("m.yaml")
	for _, want := range []string{"agent serve --manifest " + abs + " --overlay /abs/o.yaml", "Environment=PATH=/home/u/.local/bin:/usr/bin"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("unit lacks %q:\n%s", want, b)
		}
	}
}

func TestAgentStopReturnsABootoutErrorThatIsNotNotLoaded(t *testing.T) {
	home := agentHomeFor(t)
	swapAgentExec(t, "darwin", func(argv []string, w io.Writer) error {
		_, _ = io.WriteString(w, "Boot-out failed: 1: Operation not permitted\n")
		return errors.New("exit status 1")
	})
	plist := filepath.Join(home, "Library", "LaunchAgents", "vn.zenify.agent.plist")
	if err := os.MkdirAll(filepath.Dir(plist), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plist, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, _, err := execCmd(newAgentCmd(), "stop")
	if err == nil || strings.Contains(out, "stopped") {
		t.Fatalf("a real bootout failure must fail without 'stopped': out=%q err=%v", out, err)
	}
	// "No such process" is the normal answer for a service that was never loaded.
	swapAgentExec(t, "darwin", func(argv []string, w io.Writer) error {
		_, _ = io.WriteString(w, "Boot-out failed: 3: No such process\n")
		return errors.New("exit status 3")
	})
	if _, _, err := execCmd(newAgentCmd(), "stop"); err != nil {
		t.Fatalf("not loaded must be fine: %v", err)
	}
}

func TestAgentRegisterUnregistersTheSeatWhenTheCredentialCannotBeSaved(t *testing.T) {
	home := agentHomeFor(t)
	dir := agentseat.Dir(home)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	mp, calls := seatServer(t, map[string]string{
		"seat_register":   mcpResult(`{"machine_id":"m_ab","machine_secret":"topsecret"}`, false),
		"seat_unregister": mcpResult(`{"ok":true}`, false),
	})
	_, _, err := execCmd(newAgentCmd(), "register", "--manifest", mp)
	if err == nil {
		t.Fatal("a credential that cannot be saved must fail the register")
	}
	if strings.Contains(err.Error(), "topsecret") {
		t.Fatalf("secret in the error: %v", err)
	}
	if len(*calls) != 2 || (*calls)[1]["tool"] != "seat_unregister" {
		t.Fatalf("calls = %v", *calls)
	}
	if args, _ := (*calls)[1]["args"].(map[string]any); args["machine_id"] != "m_ab" || args["machine_secret"] != "topsecret" {
		t.Fatalf("unregister args = %v", args)
	}
}
