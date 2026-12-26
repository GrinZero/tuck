package safety

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"macos-toolkit/internal/brand"
)

func TestAcquireInstanceLockIsolationAndExclusion(t *testing.T) {
	// Must refuse to ever touch legacy helper lock file.
	if _, err := AcquireInstanceLock(brand.LegacyHelperLockPath); !errors.Is(err, ErrForbiddenLockPath) {
		t.Fatalf("expected ErrForbiddenLockPath for legacy lock, got %v", err)
	}

	lockPath := filepath.Join(t.TempDir(), "toolkit-test.lock")
	first, err := AcquireInstanceLock(lockPath)
	if err != nil {
		t.Fatalf("first AcquireInstanceLock failed: %v", err)
	}
	defer func() { _ = first.Release() }()

	if _, err := AcquireInstanceLock(lockPath); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("expected ErrAlreadyRunning for second acquire, got %v", err)
	}

	if err := first.Release(); err != nil {
		t.Fatalf("Release failed: %v", err)
	}

	second, err := AcquireInstanceLock(lockPath)
	if err != nil {
		t.Fatalf("re-acquire after Release failed: %v", err)
	}
	_ = second.Release()
}

func TestDetectLegacyHelperReadOnly(t *testing.T) {
	fakeLock := filepath.Join(t.TempDir(), "legacy-sim.lock")
	content := fmt.Sprintf("%d\n", os.Getpid())
	if err := os.WriteFile(fakeLock, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	st := detectLegacyHelperAt(fakeLock)
	if !st.Detected || st.PID != os.Getpid() {
		t.Fatalf("expected live PID detection, got %+v", st)
	}

	// Verify file remained completely untouched.
	after, err := os.ReadFile(fakeLock)
	if err != nil || string(after) != content {
		t.Fatalf("legacy lock file modified or unreadable: err=%v content=%q", err, string(after))
	}
}
