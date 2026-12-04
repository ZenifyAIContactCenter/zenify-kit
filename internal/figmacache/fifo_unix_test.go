//go:build !windows

package figmacache

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A FIFO source with no writer must be rejected, not opened: opening it would
// block forever, so the check has to happen before root.Open.
func TestRecord_RejectsFIFO(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "source")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := Record(t.TempDir(), testNode, PartMetadata, fifo, "", time.Now())
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("want error for FIFO source")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Record blocked on a FIFO source")
	}
}
