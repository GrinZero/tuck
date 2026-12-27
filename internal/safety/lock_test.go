package safety

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/pocketlake/tuck/internal/brand"
)

func TestAcquireInstanceLockIsolationAndExclusion(t *testing.T) {
	externalLock := filepath.Join(t.TempDir(), "external-input-helper.lock")
	if _, err := AcquireInstanceLock(externalLock, externalLock); !errors.Is(err, ErrForbiddenLockPath) {
		t.Fatalf("expected ErrForbiddenLockPath for external conflict lock, got %v", err)
	}

	lockPath := filepath.Join(t.TempDir(), "toolkit-test.lock")
	first, err := AcquireInstanceLock(lockPath, externalLock)
	if err != nil {
		t.Fatalf("first AcquireInstanceLock failed: %v", err)
	}
	defer func() { _ = first.Release() }()

	if _, err := AcquireInstanceLock(lockPath, externalLock); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("expected ErrAlreadyRunning for second acquire, got %v", err)
	}

	if err := first.Release(); err != nil {
		t.Fatalf("Release failed: %v", err)
	}

	second, err := AcquireInstanceLock(lockPath, externalLock)
	if err != nil {
		t.Fatalf("re-acquire after Release failed: %v", err)
	}
	_ = second.Release()
}

func TestConflictLockPathsFromEnv(t *testing.T) {
	t.Setenv(brand.ConflictLocksEnv, " /tmp/a.lock , /tmp/b.lock, /tmp/a.lock ")
	paths := ConflictLockPathsFromEnv()
	if len(paths) != 2 || paths[0] != "/tmp/a.lock" || paths[1] != "/tmp/b.lock" {
		t.Fatalf("unexpected parsed conflict lock paths: %+v", paths)
	}
}

func TestDetectConflictDaemonReadOnly(t *testing.T) {
	fakeLock := filepath.Join(t.TempDir(), "other-daemon.lock")
	// Use parent PID (guaranteed alive and != current PID).
	ppid := os.Getppid()
	content := fmt.Sprintf("%d\n", ppid)
	if err := os.WriteFile(fakeLock, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	st := DetectConflictDaemon([]string{fakeLock})
	if !st.Detected || st.PID != ppid {
		t.Fatalf("expected live external daemon detection, got %+v", st)
	}

	// Verify file remained completely untouched.
	after, err := os.ReadFile(fakeLock)
	if err != nil || string(after) != content {
		t.Fatalf("conflict lock file modified or unreadable: err=%v content=%q", err, string(after))
	}
}
