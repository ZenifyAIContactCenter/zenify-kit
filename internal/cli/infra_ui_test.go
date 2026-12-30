package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/manifest"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/stgenv"
)

// uiFake fakes the held port-forward and the browser.
type uiFake struct {
	*stgFixture
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan error
	ports   []int
	targets []manifest.OpenBao
	opened  []string
	openErr error
	onHold  func()
}

func newUIFake(t *testing.T) *uiFake {
	t.Helper()
	f := &uiFake{stgFixture: newStgFixture(t), done: make(chan error, 1)}
	f.ctx, f.cancel = context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(f.cancel)
	f.onHold = func() {}
	f.d.stg.hold = func(_ context.Context, _ stgenv.Kube, ob manifest.OpenBao, port int) (string, <-chan error, func() error, error) {
		f.ports, f.targets = append(f.ports, port), append(f.targets, ob)
		f.onHold()
		// what stop reports once the canceled context has killed kubectl
		stop := func() error { *f.stops++; return errors.New("signal: killed") }
		return fmt.Sprintf("http://127.0.0.1:%d", port), f.done, stop, nil
	}
	f.d.stg.open = func(url string) error {
		f.opened = append(f.opened, url)
		f.cancel()
		return f.openErr
	}
	return f
}

func (f *uiFake) run(args ...string) (string, string, error) {
	cmd := newInfraCmdWith(f.d)
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs(append([]string{"ui"}, args...))
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	err := cmd.ExecuteContext(f.ctx)
	return out.String(), errOut.String(), err
}

func TestInfraUI_LocalTargetRefused(t *testing.T) {
	f := newUIFake(t)
	_, _, err := f.run("--local")
	if exitcode.Code(err) != exitcode.BadArgs || !strings.Contains(err.Error(), "ui is only available in the staging context") {
		t.Fatalf("err = %v", err)
	}
	if len(f.ports) != 0 {
		t.Error("port-forward opened for the local target")
	}
}

// Ctrl-C is the normal way out: the forward is closed and the exit is clean.
func TestInfraUI_PrintsHowToLogInUntilCanceled(t *testing.T) {
	f := newUIFake(t)
	f.onHold = f.cancel
	out, errOut, err := f.run("--stg", "--no-open")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"http://127.0.0.1:8200/ui", "Userpass", "user dev", "ssh -L 8200:127.0.0.1:8200 <host>"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q: %q", want, out)
		}
	}
	if !strings.Contains(errOut, "context: staging") {
		t.Errorf("stderr = %q", errOut)
	}
	if len(f.opened) != 0 {
		t.Error("browser opened despite --no-open")
	}
	if len(f.targets) != 1 || f.targets[0].Namespace != "openbao" || f.targets[0].Service != "openbao" || f.ports[0] != 8200 {
		t.Errorf("forwarded %+v on local ports %v", f.targets, f.ports)
	}
	if *f.stops != 1 {
		t.Errorf("port-forward stopped %d times", *f.stops)
	}
}

func TestInfraUI_PortFlagMovesTheLocalPort(t *testing.T) {
	f := newUIFake(t)
	out, _, err := f.run("--port", "9300")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.opened) != 1 || f.opened[0] != "http://127.0.0.1:9300/ui" || !strings.Contains(out, "ssh -L 9300:127.0.0.1:9300") {
		t.Errorf("opened = %v, out = %q", f.opened, out)
	}
}

func TestInfraUI_KubectlExitingFails(t *testing.T) {
	f := newUIFake(t)
	f.done <- errors.New("kubectl port-forward exited: exit status 1: lost connection")
	_, _, err := f.run("--no-open")
	if exitcode.Code(err) != exitcode.Fail || !strings.Contains(err.Error(), "lost connection") {
		t.Fatalf("err = %v", err)
	}
	if *f.stops != 1 {
		t.Errorf("port-forward stopped %d times", *f.stops)
	}
}

// A terminal Ctrl-C reaches kubectl too, so its exit can be seen before the
// context is canceled.
func TestInfraUI_KubectlDyingWithCtrlCIsClean(t *testing.T) {
	f := newUIFake(t)
	f.done <- errors.New("kubectl port-forward exited: signal: interrupt")
	f.onHold = func() { time.AfterFunc(20*time.Millisecond, f.cancel) }
	if _, _, err := f.run("--no-open"); err != nil {
		t.Fatal(err)
	}
}

func TestInfraUI_BrowserFailureOnlyWarns(t *testing.T) {
	f := newUIFake(t)
	f.openErr = errors.New("no display")
	_, errOut, err := f.run()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errOut, "warning") || !strings.Contains(errOut, "no display") {
		t.Errorf("stderr = %q", errOut)
	}
}
