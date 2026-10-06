package execx

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func TestFakeExec_RecordsCalls(t *testing.T) {
	f := &Fake{Paths: map[string]string{"docker": "/usr/bin/docker"}}
	var r Runner = f
	out, errOut, err := r.Run(Cmd{Name: "docker", Args: []string{"ps"}})
	if err != nil || len(out) != 0 || len(errOut) != 0 {
		t.Fatalf("nil Handler must succeed with empty output: %v %q %q", err, out, errOut)
	}
	if len(f.Calls) != 1 || f.Calls[0].Name != "docker" || f.Calls[0].Args[0] != "ps" {
		t.Fatalf("call not recorded: %+v", f.Calls)
	}
	if p, err := r.LookPath("docker"); err != nil || p != "/usr/bin/docker" {
		t.Fatalf("LookPath: %q %v", p, err)
	}
	if _, err := r.LookPath("nope"); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("want exec.ErrNotFound, got %v", err)
	}
	f.Handler = func(c Cmd) ([]byte, []byte, error) { return []byte("o"), []byte("e"), errors.New("boom") }
	out, errOut, err = r.Run(Cmd{Name: "x"})
	if string(out) != "o" || string(errOut) != "e" || err == nil {
		t.Fatalf("handler result not returned: %q %q %v", out, errOut, err)
	}
}

func TestFakeExec_Concurrent(t *testing.T) {
	f := &Fake{}
	done := make(chan struct{})
	for i := 0; i < 8; i++ {
		go func() { _, _, _ = f.Run(Cmd{Name: "a"}); done <- struct{}{} }()
	}
	for i := 0; i < 8; i++ {
		<-done
	}
	if len(f.Calls) != 8 {
		t.Fatalf("calls=%d", len(f.Calls))
	}
}

func TestReal_RunStdinEnvAppend(t *testing.T) {
	r := Real()
	out, _, err := r.Run(Cmd{Name: "sh", Args: []string{"-c", "cat; printf %s \"$KIT_X\""}, Env: []string{"KIT_X=v"}, Stdin: []byte("in-")})
	if err != nil || strings.TrimSpace(string(out)) != "in-v" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	if _, errOut, err := r.Run(Cmd{Name: "sh", Args: []string{"-c", "echo bad >&2; exit 3"}}); err == nil || !strings.Contains(string(errOut), "bad") {
		t.Fatalf("want error and stderr, got %q %v", errOut, err)
	}
	if _, err := r.LookPath("sh"); err != nil {
		t.Fatal(err)
	}
}
