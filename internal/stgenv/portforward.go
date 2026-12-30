package stgenv

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/manifest"
)

// startFunc launches a background command writing to stdout and stderr. done
// yields the exit status once, after all output has been written; stop kills
// the process and waits for it.
type startFunc func(ctx context.Context, name string, args []string, stdout, stderr io.Writer) (done <-chan error, stop func() error, err error)

// pipeGrace bounds the wait for output pipes a kubectl credential plugin may
// keep open after kubectl itself is gone.
const pipeGrace = 2 * time.Second

func execStart(ctx context.Context, name string, args []string, stdout, stderr io.Writer) (<-chan error, func() error, error) {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // G204 -- fixed command name, no secrets in args
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.WaitDelay = pipeGrace
	if err := cmd.Start(); err != nil {
		return nil, nil, fmt.Errorf("start %s: %w", name, err)
	}
	done := make(chan error, 1)
	exited := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(exited)
		done <- waitErr
	}()
	stop := func() error {
		select {
		case <-exited: // exited on its own before stop
			if waitErr != nil {
				return fmt.Errorf("%s exited early: %w", name, waitErr)
			}
			return nil
		default:
		}
		if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			return fmt.Errorf("stop %s: %w", name, err)
		}
		<-exited // killed: its exit status is the kill, not a failure
		return nil
	}
	return done, stop, nil
}

// outputTail bounds the output kept from a long-running port-forward, which
// logs a line per connection.
const outputTail = 4000

type tailBuffer struct {
	mu   sync.Mutex
	data []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.data = append(b.data, p...)
	if n := len(b.data) - outputTail; n > 0 {
		b.data = append(b.data[:0], b.data[n:]...)
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(string(b.data))
}

// the trailing space proves the port number was written in full
var forwardingRe = regexp.MustCompile(`Forwarding from 127\.0\.0\.1:(\d+) `)

// probeEvery is the pause between readiness checks.
const probeEvery = 100 * time.Millisecond

// OpenForward port-forwards the OpenBao service and returns its local base URL
// once kubectl is listening and probe succeeds, within wait. localPort 0 lets
// kubectl pick a free port. done yields an error if kubectl exits; the caller
// must call stop when finished.
func OpenForward(ctx context.Context, k Kube, ob manifest.OpenBao, localPort int, probe func(url string) error, wait time.Duration) (base string, done <-chan error, stop func() error, err error) {
	local := ""
	if localPort != 0 {
		local = strconv.Itoa(localPort)
	}
	args, err := k.args([]string{"-n", ob.Namespace, "port-forward", "svc/" + ob.Service, local + ":" + strconv.Itoa(ob.Port)})
	if err != nil {
		return "", nil, nil, err
	}
	start := k.startFn
	if start == nil {
		start = execStart
	}
	stdout, stderr := &tailBuffer{}, &tailBuffer{}
	// kubectl prints the listening line first; keep it apart from the tail
	listening := &portWatcher{next: stdout, port: make(chan string, 1)}
	procDone, procStop, err := start(ctx, "kubectl", args, listening, stderr)
	if err != nil {
		return "", nil, nil, exitcode.New(exitcode.Fail, fmt.Errorf("port-forward OpenBao: %w", err))
	}

	// fan the single exit status out to this function and to the caller
	exited := make(chan struct{})
	out := make(chan error, 1)
	var exitErr error
	go func() {
		e := <-procDone
		msg := stderr.String()
		if e == nil {
			e = errors.New("exit status 0")
		}
		exitErr = fmt.Errorf("kubectl port-forward exited: %w", e)
		if msg != "" {
			exitErr = fmt.Errorf("%w: %s", exitErr, msg)
		}
		close(exited)
		out <- exitErr
	}()

	fail := func(cause error) (string, <-chan error, func() error, error) {
		select {
		case <-exited: // already gone, its error is in cause
		default:
			if stopErr := procStop(); stopErr != nil {
				cause = errors.Join(cause, stopErr)
			}
		}
		return "", nil, nil, exitcode.New(exitcode.Fail, fmt.Errorf("port-forward OpenBao: %w", cause))
	}

	timer := time.NewTimer(wait)
	defer timer.Stop()
	var lastProbe error
	timedOut := func() error {
		e := fmt.Errorf("not ready after %s", wait)
		if lastProbe != nil {
			e = fmt.Errorf("%w: %w", e, lastProbe)
		}
		if msg := stderr.String(); msg != "" {
			e = fmt.Errorf("%w: %s", e, msg)
		}
		return e
	}

	select {
	case port := <-listening.port:
		base = "http://127.0.0.1:" + port
	case <-exited:
		return fail(exitErr)
	case <-ctx.Done():
		return fail(ctx.Err())
	case <-timer.C:
		return fail(timedOut())
	}

	for {
		result := make(chan error, 1) // buffered: an abandoned probe never blocks
		go func(u string) { result <- probe(u) }(base)
		select {
		case lastProbe = <-result:
		case <-exited:
			return fail(exitErr)
		case <-ctx.Done():
			return fail(ctx.Err())
		case <-timer.C:
			return fail(timedOut())
		}
		if lastProbe == nil {
			// a probe can be answered by another process on the port
			select {
			case <-exited:
				return fail(exitErr)
			default:
				return base, out, procStop, nil
			}
		}
		select {
		case <-time.After(probeEvery):
		case <-exited:
			return fail(exitErr)
		case <-ctx.Done():
			return fail(ctx.Err())
		case <-timer.C:
			return fail(timedOut())
		}
	}
}

// portWatcher sends the local port of the first listening line to port.
type portWatcher struct {
	next  *tailBuffer
	port  chan string
	found bool
}

// Write is called from one goroutine at a time (exec copies each stream in one).
func (w *portWatcher) Write(p []byte) (int, error) {
	n, err := w.next.Write(p)
	if !w.found {
		if m := forwardingRe.FindStringSubmatch(w.next.String()); m != nil {
			w.found = true
			w.port <- m[1]
		}
	}
	return n, err
}
