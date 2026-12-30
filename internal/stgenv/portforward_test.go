package stgenv

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/manifest"
)

var testBao = manifest.OpenBao{Namespace: "openbao", Service: "openbao", Port: 8200}

const forwardingLine = "Forwarding from 127.0.0.1:41234 -> 8200\n"

type fakeProc struct {
	argv    []string
	stopped bool
	done    chan error
}

// start fakes a kubectl that writes out/errOut and, when exit is non-nil, dies at once.
func (p *fakeProc) start(out, errOut string, exit error) startFunc {
	p.done = make(chan error, 1)
	return func(_ context.Context, name string, args []string, stdout, stderr io.Writer) (<-chan error, func() error, error) {
		p.argv = append([]string{name}, args...)
		_, _ = io.WriteString(stdout, out)
		_, _ = io.WriteString(stderr, errOut)
		if exit != nil {
			p.done <- exit
		}
		return p.done, func() error { p.stopped = true; return nil }, nil
	}
}

func TestOpenForwardReady(t *testing.T) {
	p := &fakeProc{}
	k := Kube{Kubeconfig: "/f", startFn: p.start(forwardingLine, "", nil)}
	var probed []string
	probe := func(u string) error {
		probed = append(probed, u)
		if len(probed) < 2 {
			return errors.New("not yet")
		}
		return nil
	}
	base, _, stop, err := OpenForward(context.Background(), k, testBao, 0, probe, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if base != "http://127.0.0.1:41234" || len(probed) != 2 || probed[1] != base {
		t.Fatalf("base = %q, probed = %q", base, probed)
	}
	want := []string{"kubectl", "--kubeconfig", "/f", "-n", "openbao", "port-forward", "svc/openbao", ":8200"}
	if !slices.Equal(p.argv, want) {
		t.Fatalf("argv = %q, want %q", p.argv, want)
	}
	if p.stopped {
		t.Fatal("stopped before the caller asked")
	}
	if err := stop(); err != nil || !p.stopped {
		t.Fatalf("stop: err = %v, stopped = %v", err, p.stopped)
	}
}

func TestOpenForwardKubectlExits(t *testing.T) {
	// something else answering the probe must not hide a dead kubectl
	for name, out := range map[string]string{"before listening": "", "after listening": forwardingLine} {
		t.Run(name, func(t *testing.T) {
			p := &fakeProc{}
			k := Kube{Kubeconfig: "/f", startFn: p.start(out, "Error: forbidden\n", errors.New("exit status 1"))}
			// the probe answers only after the exit has had time to be observed
			probe := func(string) error { time.Sleep(50 * time.Millisecond); return nil }
			_, _, _, err := OpenForward(context.Background(), k, testBao, 8200, probe, 5*time.Second)
			if err == nil || !strings.Contains(err.Error(), "forbidden") {
				t.Fatalf("got %v, want kubectl stderr", err)
			}
		})
	}
}

func TestOpenForwardTimeout(t *testing.T) {
	for name, probe := range map[string]func(string) error{
		"probe fails": func(string) error { return errors.New("refused") },
		"probe hangs": func(string) error { time.Sleep(time.Second); return nil },
	} {
		t.Run(name, func(t *testing.T) {
			p := &fakeProc{}
			k := Kube{Kubeconfig: "/f", startFn: p.start(forwardingLine, "", nil)}
			_, _, _, err := OpenForward(context.Background(), k, testBao, 0, probe, 50*time.Millisecond)
			if err == nil || !strings.Contains(err.Error(), "not ready after 50ms") {
				t.Fatalf("got %v, want timeout", err)
			}
			if !p.stopped {
				t.Fatal("kubectl left running")
			}
		})
	}
}

// The default starter against a stand-in kubectl: output is read and stop kills the child.
func TestOpenForwardRealProcess(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\necho 'Forwarding from 127.0.0.1:41234 -> 8200'\nexec sleep 30\n"
	if err := os.WriteFile(filepath.Join(dir, "kubectl"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	base, done, stop, err := OpenForward(context.Background(), Kube{Kubeconfig: "/f"}, testBao, 0,
		func(string) error { return nil }, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if base != "http://127.0.0.1:41234" {
		t.Fatalf("base = %q", base)
	}
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("child still running after stop")
	}
}
