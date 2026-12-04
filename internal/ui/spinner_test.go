package ui

import (
	"bytes"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func TestSpinner_NonTTY_NoStdoutFrames(t *testing.T) {
	SetNoColor(false)
	var errBuf bytes.Buffer // non-TTY
	sp := NewSpinner(&errBuf, "Cloning")
	sp.Start()
	sp.Success("done")
	out := errBuf.String()
	if strings.Contains(out, "\r") {
		t.Fatalf("non-TTY spinner must not emit \\r frames: %q", out)
	}
	if !strings.Contains(out, "done") {
		t.Fatalf("Success line missing: %q", out)
	}
}

func TestSpinner_NonTTY_NeverPanicsOnStop(t *testing.T) {
	var errBuf bytes.Buffer
	sp := NewSpinner(&errBuf, "x")
	sp.Start()
	sp.Stop() // must be safe with no Success/Fail
}

// TestSpinner_StyledPath_FailWithoutStart_NoPanic exercises styled==true without a
// real TTY by constructing the struct directly (package-internal test). It covers
// the CRITICAL bug: calling Fail/Stop before Start must not panic on a nil channel,
// and the erase sequence must still precede the final line.
func TestSpinner_StyledPath_FailWithoutStart_NoPanic(t *testing.T) {
	var buf bytes.Buffer
	s := &Spinner{w: &buf, label: "x", styled: true}

	s.Fail("boom") // no prior Start() — must not panic

	out := buf.String()
	eraseIdx := strings.Index(out, "\r\033[K")
	if eraseIdx == -1 {
		t.Fatalf("expected erase sequence in output: %q", out)
	}
	finalIdx := strings.Index(out, "✗ boom")
	if finalIdx == -1 {
		t.Fatalf("expected final Fail line in output: %q", out)
	}
	if finalIdx < eraseIdx {
		t.Fatalf("expected erase sequence before final line: %q", out)
	}

	// A second Stop() with nothing running must also be a safe no-op.
	s2 := &Spinner{w: &buf, label: "y", styled: true}
	s2.Stop()
}

// TestSpinner_DoubleStartStop_NoPanicFramesStop covers the MEDIUM leak: a second
// Start() while already running must not spawn a second goroutine or replace the
// live channels, and a single Stop() must cleanly end the run with no further
// frames written afterward.
func TestSpinner_DoubleStartStop_NoPanicFramesStop(t *testing.T) {
	var buf bytes.Buffer
	s := &Spinner{w: &buf, label: "y", styled: true}

	s.Start()
	s.Start() // must no-op: already running, must not leak a second goroutine

	time.Sleep(150 * time.Millisecond) // allow at least one 90ms tick

	s.Stop() // blocks until the goroutine has actually exited
	n := buf.Len()
	if n == 0 {
		t.Fatalf("expected at least one frame to have been written before Stop")
	}

	// Safe to read buf now: Stop() only returns after <-done, which happens after
	// the goroutine's last write, so there is no concurrent access here.
	time.Sleep(150 * time.Millisecond)
	if buf.Len() != n {
		t.Fatalf("frames continued writing after Stop: before=%d after=%d", n, buf.Len())
	}

	s.Stop() // idempotent: must not panic when called again after already stopped
}

// A spinner label that changes while it runs (sub-action, elapsed time) is
// re-read every frame, and each frame clears the rest of the line so a shorter
// label leaves no tail of the previous one.
func TestSpinnerFunc_StyledReReadsLabel(t *testing.T) {
	var buf safeBuffer
	n := 0
	var mu sync.Mutex
	s := &Spinner{w: &buf, styled: true, labelFn: func() string {
		mu.Lock()
		defer mu.Unlock()
		n++
		if n == 1 {
			return "1/2 k3s  waiting node Ready 1s"
		}
		return "1/2 k3s  2s"
	}}
	s.Start()
	time.Sleep(300 * time.Millisecond)
	s.Stop()
	out := buf.String()
	if !strings.Contains(out, "waiting node Ready 1s\033[K") || !strings.Contains(out, "1/2 k3s  2s\033[K") || !strings.HasSuffix(out, "\r\033[K") {
		t.Fatalf("frames = %q", out)
	}
}

// safeBuffer is a bytes.Buffer safe for the spinner goroutine and the test.
type safeBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *safeBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// Business rule: the spinner stays one line however long the label is (a
// long scan warning or log tail): a frame wider than the terminal wraps and
// every redraw prints a new row, flooding the screen.
func TestSpinnerFunc_FrameFitsTerminalWidth(t *testing.T) {
	var buf safeBuffer
	long := "9/19 buildctl  scan: skipping cicd: " + strings.Repeat("no .claude/worktree.json baseRef ", 10) + "\n* branch x"
	s := &Spinner{w: &buf, styled: true, cols: func() int { return 80 }, labelFn: func() string { return long }}
	s.Start()
	time.Sleep(200 * time.Millisecond)
	s.Stop()
	if strings.Contains(buf.String(), "\n") {
		t.Fatalf("a line break in the label reached the terminal: %q", buf.String())
	}
	for _, frame := range strings.Split(buf.String(), "\r") {
		frame = strings.TrimSuffix(frame, "\033[K")
		if w := ansi.StringWidth(frame); w >= 80 {
			t.Fatalf("frame is %d columns wide on an 80-column terminal: %q", w, frame)
		}
	}
	if !strings.Contains(buf.String(), "9/19 buildctl  scan: skipping cicd") || !strings.Contains(buf.String(), "…") {
		t.Fatalf("label start or ellipsis missing: %q", buf.String())
	}
}

// Business rule: a pane narrowed below the prefix width still shows one row,
// not the whole label wrapping on every frame.
func TestSpinnerFunc_TinyTerminalDropsLabel(t *testing.T) {
	var buf safeBuffer
	s := &Spinner{w: &buf, styled: true, cols: func() int { return 5 }, labelFn: func() string { return "planning onboarding" }}
	s.Start()
	time.Sleep(200 * time.Millisecond)
	s.Stop()
	if strings.Contains(buf.String(), "planning") {
		t.Fatalf("label drawn on a 5-column terminal: %q", buf.String())
	}
}
