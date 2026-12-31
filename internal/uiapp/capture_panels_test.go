package uiapp

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// Regression test for P1 #6:
// When the native sysbridge fails to load, CaptureWaitEvents returns an error and the
// event loop MUST exit immediately after 1 call instead of busy-spinning at 100% CPU.
func TestNativeCaptureEventLoopExitsOnBridgeErrorWithoutSpin(t *testing.T) {
	var waitCalls atomic.Int64
	done := make(chan struct{})

	stop := startNativeCaptureEventLoop(
		nil,
		func() string { return "" },
		func() string { return "" },
		func(int) (bool, error) {
			if waitCalls.Add(1) == 1 {
				defer close(done)
			}
			return false, errors.New("libtuck_sys.dylib failed to load")
		},
		func() {},
		func(nativeCaptureEvent) {},
		func(nativePinEvent) {},
	)
	defer stop()

	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timed out waiting for capture event loop error exit")
	}
	time.Sleep(80 * time.Millisecond)
	if got := waitCalls.Load(); got != 1 {
		t.Fatalf("capture event loop spun on bridge error: waitCalls=%d, want 1", got)
	}
}

// Defensive regression test for P1 #6:
// Even if a waiter unexpectedly returns (false, nil) repeatedly with empty queues,
// the 50ms backoff prevents a 100% CPU spin loop.
func TestNativeCaptureEventLoopBackoffOnSpuriousEmptyWake(t *testing.T) {
	var waitCalls atomic.Int64
	stop := startNativeCaptureEventLoop(
		nil,
		func() string { return "" },
		func() string { return "" },
		func(int) (bool, error) {
			waitCalls.Add(1)
			return false, nil
		},
		func() {},
		func(nativeCaptureEvent) {},
		func(nativePinEvent) {},
	)
	time.Sleep(90 * time.Millisecond)
	stop()

	if got := waitCalls.Load(); got > 4 {
		t.Fatalf("capture event loop spun on spurious empty wakeups: waitCalls=%d in 90ms (want <=4)", got)
	}
}
